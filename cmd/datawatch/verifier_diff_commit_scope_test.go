package main

import (
	"context"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"
)

func scopeEvRepo(t *testing.T) (parent, child, base string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	parent, child = scopeEvNewRepo(t)
	scopeEvCommit(t, parent, "outside.txt", "base\n")
	scopeEvCommit(t, parent, "child/f.txt", "base\n")
	return parent, child, gitHead(t, parent)
}

func scopeEvWantPatch(t *testing.T, diff []byte, in, out []string) {
	t.Helper()
	for _, want := range in {
		if !strings.Contains(string(diff), want) {
			t.Errorf("patch lacks %q: %q", want, diff)
		}
	}
	for _, unwanted := range out {
		if strings.Contains(string(diff), unwanted) {
			t.Errorf("patch carries %q from outside the folder: %q", unwanted, diff)
		}
	}
}

func scopeEvSorted(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}

func TestCommittedTaskDiffStaysInTaskFolder(t *testing.T) {
	ctx := context.Background()

	t.Run("a commit outside the folder is not proof", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvCommit(t, parent, "outside.txt", "base\noutside committed\n")

		diff, names, err := committedTaskDiff(ctx, child, base)
		if err != nil {
			t.Fatal(err)
		}
		if len(diff) != 0 {
			t.Errorf("patch must be empty, got %q", diff)
		}
		scopeEvWantNames(t, names)
	})

	t.Run("only the folder's own part of a mixed commit counts", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvEdit(t, parent, "outside.txt", "base\noutside committed\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\ninside committed\n")

		diff, names, err := committedTaskDiff(ctx, child, base)
		if err != nil {
			t.Fatal(err)
		}
		scopeEvWantNames(t, names, "f.txt")
		scopeEvWantPatch(t, diff, []string{"inside committed"}, []string{"outside committed"})
	})

	t.Run("the repository top sees everything", func(t *testing.T) {
		parent, _, base := scopeEvRepo(t)
		scopeEvEdit(t, parent, "outside.txt", "base\ntop committed\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\nfolder committed\n")

		diff, names, err := committedTaskDiff(ctx, parent, base)
		if err != nil {
			t.Fatal(err)
		}
		scopeEvWantNames(t, scopeEvSorted(names), "child/f.txt", "outside.txt")
		scopeEvWantPatch(t, diff, []string{"top committed", "folder committed"}, nil)
	})

	t.Run("non-ASCII names are listed as they are", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvCommit(t, parent, "child/café ñ.txt", "accent committed\n")

		_, names, err := committedTaskDiff(ctx, child, base)
		if err != nil {
			t.Fatal(err)
		}
		scopeEvWantNames(t, names, "café ñ.txt")
	})

	t.Run("an unknown base commit is an error", func(t *testing.T) {
		_, child, _ := scopeEvRepo(t)
		if _, _, err := committedTaskDiff(ctx, child, strings.Repeat("0", 40)); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestPriorAttemptWorkStaysInTaskFolder(t *testing.T) {
	ctx := context.Background()

	t.Run("an earlier commit outside the folder did not land", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvCommit(t, parent, "outside.txt", "base\noutside attempt\n")

		diff, names, ok := priorAttemptWorkLanded(ctx, child, base, []string{gitHead(t, parent)})
		if ok || len(diff) != 0 {
			t.Errorf("ok = %v, patch = %q; want nothing landed", ok, diff)
		}
		scopeEvWantNames(t, names)
	})

	t.Run("only the folder's own part counts", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvCommit(t, parent, "outside.txt", "base\noutside attempt\n")
		first := gitHead(t, parent)
		scopeEvEdit(t, parent, "outside.txt", "base\noutside second\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\ninside attempt\n")

		diff, names, ok := priorAttemptWorkLanded(ctx, child, base, []string{first, gitHead(t, parent)})
		if !ok {
			t.Fatal("the folder's own work did not count")
		}
		scopeEvWantNames(t, names, "f.txt")
		scopeEvWantPatch(t, diff, []string{"inside attempt"}, []string{"outside attempt", "outside second"})
	})

	t.Run("non-ASCII names are listed as they are", func(t *testing.T) {
		parent, child, base := scopeEvRepo(t)
		scopeEvCommit(t, parent, "child/日本.txt", "accent attempt\n")

		_, names, ok := priorAttemptWorkLanded(ctx, child, base, []string{gitHead(t, parent)})
		if !ok {
			t.Fatal("did not land")
		}
		scopeEvWantNames(t, names, "日本.txt")
	})
}

func TestWorkingDiffCountsNonASCIINames(t *testing.T) {
	for _, name := range []string{"café.txt", "日本.txt"} {
		t.Run(name, func(t *testing.T) {
			parent, child, _ := scopeEvRepo(t)
			scopeEvCommit(t, parent, "child/"+name, "base\n")
			since := time.Now()
			time.Sleep(20 * time.Millisecond)
			scopeEvEdit(t, parent, "child/"+name, "base\nreal edit\n")

			diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
			if err != nil {
				t.Fatal(err)
			}
			scopeEvWantNames(t, names, name)
			scopeEvWantPatch(t, diff, []string{"real edit"}, nil)
		})
	}
}

func TestPreTaskUntrackedNamesMatchPlannedNames(t *testing.T) {
	parent, child, _ := scopeEvRepo(t)
	for _, name := range []string{"plain.txt", "café.txt", "日本.txt"} {
		scopeEvEdit(t, parent, "child/"+name, "x\n")
	}
	// The same listing the daemon saves before a task starts.
	out, err := exec.Command("git", "-C", child, "ls-files", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}

	set := preTaskUntrackedSet(strings.Split(strings.TrimSpace(string(out)), "\n"))

	for _, planned := range []string{"plain.txt", "café.txt", "日本.txt"} {
		if _, ok := set[planned]; !ok {
			t.Errorf("planned file %q is not found among %q", planned, out)
		}
	}
}

// The verifier is a closure inside runStart, so its wiring is read from the source.
func TestVerifierReadsCommittedWorkThroughTheScopedDiff(t *testing.T) {
	src := readMainGo(t)
	if !strings.Contains(src, "committedTaskDiff(ctx, taskDir, task.PreTaskSHA)") {
		t.Error("main.go does not take the committed diff from committedTaskDiff")
	}
	if !strings.Contains(src, "preUntracked := preTaskUntrackedSet(task.PreTaskUntrackedFiles)") {
		t.Error("main.go does not read the saved untracked names through preTaskUntrackedSet")
	}
	if strings.Contains(src, `task.PreTaskSHA+"..HEAD"`) {
		t.Error("main.go runs its own commit range diff, which covers the whole repository")
	}
}
