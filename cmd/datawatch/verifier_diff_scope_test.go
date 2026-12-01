package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func scopeEvNewRepo(t *testing.T) (parent, child string) {
	t.Helper()
	parent = t.TempDir()
	child = filepath.Join(parent, "child")
	gitInit(t, parent)
	return parent, child
}

func scopeEvCommit(t *testing.T, repoTop, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(repoTop, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	commitFile(t, repoTop, name, content)
}

func scopeEvEdit(t *testing.T, repoTop, name, content string) {
	t.Helper()
	p := filepath.Join(repoTop, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scopeEvWantNames(t *testing.T, names []string, want ...string) {
	t.Helper()
	if len(names) != len(want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("names = %v, want %v", names, want)
		}
	}
}

func TestWorkingDiffEvidenceStaysInTaskFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	t.Run("Edit inside a subfolder counts", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "child/f.txt", "base\ninside line one\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		scopeEvWantNames(t, names, "f.txt")
		if !strings.Contains(string(diff), "inside line one") {
			t.Fatalf("diff does not contain the new line: %q", diff)
		}
	})

	t.Run("Nested path is named from the folder", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "child/sub/g.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "child/sub/g.txt", "base\nnested line\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		scopeEvWantNames(t, names, "sub/g.txt")
		if !strings.Contains(string(diff), "nested line") {
			t.Fatalf("diff does not contain the new line: %q", diff)
		}
	})

	t.Run("Edit outside the folder is not proof", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "outside.txt", "base\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "outside.txt", "base\noutside line\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		if len(diff) != 0 {
			t.Fatalf("diff for an edit outside the folder must be empty, got %q", diff)
		}
		if len(names) != 0 {
			t.Fatalf("names for an edit outside the folder must be empty, got %v", names)
		}
	})

	t.Run("Same name outside is not proof", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "x.txt", "outer base\n")
		scopeEvCommit(t, parent, "child/x.txt", "inner base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "x.txt", "outer edited\n")
		// Rewriting with the committed content gives the inside file a fresh
		// mtime without any real change: only the scope check may exclude it.
		scopeEvEdit(t, parent, "child/x.txt", "inner base\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		if len(diff) != 0 {
			t.Fatalf("diff must be empty for an unchanged file inside the folder, got %q", diff)
		}
		if len(names) != 0 {
			t.Fatalf("names must be empty for an unchanged file inside the folder, got %v", names)
		}
	})

	t.Run("Mixed", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "outside.txt", "base\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "outside.txt", "base\noutside mixed\n")
		scopeEvEdit(t, parent, "child/f.txt", "base\ninside mixed\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		scopeEvWantNames(t, names, "f.txt")
		if !strings.Contains(string(diff), "inside mixed") {
			t.Fatalf("diff must contain the inside line: %q", diff)
		}
		if strings.Contains(string(diff), "outside mixed") {
			t.Fatalf("diff must not contain the outside line: %q", diff)
		}
	})

	t.Run("Repository top is unchanged", func(t *testing.T) {
		parent, _ := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "top.txt", "base\n")
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "top.txt", "base\ntop line\n")
		scopeEvEdit(t, parent, "child/f.txt", "base\nfolder line\n")

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), parent, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		sorted := append([]string(nil), names...)
		sort.Strings(sorted)
		scopeEvWantNames(t, sorted, "child/f.txt", "top.txt")
		if !strings.Contains(string(diff), "top line") || !strings.Contains(string(diff), "folder line") {
			t.Fatalf("diff must contain both new lines: %q", diff)
		}
	})

	t.Run("An edit made before the start is still excluded", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		scopeEvEdit(t, parent, "child/f.txt", "base\nearly edit\n")
		time.Sleep(20 * time.Millisecond)
		since := time.Now()

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		if len(diff) != 0 {
			t.Fatalf("diff for an edit before the start must be empty, got %q", diff)
		}
		if len(names) != 0 {
			t.Fatalf("names for an edit before the start must be empty, got %v", names)
		}
	})

	t.Run("A deleted file is still skipped", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		if err := os.Remove(filepath.Join(parent, "child", "f.txt")); err != nil {
			t.Fatal(err)
		}

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err != nil {
			t.Fatalf("gitWorkingTreeDiffSince: %v", err)
		}
		if len(diff) != 0 {
			t.Fatalf("diff must be empty for a deleted file, got %q", diff)
		}
		if len(names) != 0 {
			t.Fatalf("names must be empty for a deleted file, got %v", names)
		}
	})

	t.Run("Error: names cannot be listed", func(t *testing.T) {
		dir := t.TempDir()
		// Stop git from discovering an ancestor repository above the test dir,
		// so the name listing genuinely has no repository to run in.
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))

		diff, names, err := gitWorkingTreeDiffSince(context.Background(), dir, time.Now())
		if err == nil {
			t.Fatal("expected an error listing names with no repository, got nil")
		}
		if diff != nil {
			t.Fatalf("diff must be nil on error, got %q", diff)
		}
		if names != nil {
			t.Fatalf("names must be nil on error, got %v", names)
		}
	})

	t.Run("Error: the patch command fails", func(t *testing.T) {
		parent, child := scopeEvNewRepo(t)
		scopeEvCommit(t, parent, "child/f.txt", "base\n")
		// diff.external routes the patch command through an external tool; "false"
		// is a command that exits 1, so the patch fails while --name-only still works.
		if out, err := exec.Command("git", "-C", parent, "config", "diff.external", "false").CombinedOutput(); err != nil {
			t.Fatalf("config diff.external: %v: %s", err, out)
		}
		since := time.Now()
		time.Sleep(20 * time.Millisecond)
		scopeEvEdit(t, parent, "child/f.txt", "base\npatch line\n")

		_, names, err := gitWorkingTreeDiffSince(context.Background(), child, since)
		if err == nil {
			t.Fatal("expected the patch command to fail, got nil error")
		}
		scopeEvWantNames(t, names, "f.txt")
	})
}
