package acceptance

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitListsTheWholeChangeOrRefuses(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(cleanEnv(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() Subject {
		run("add", "-A")
		run("commit", "-q", "--allow-empty", "-m", "c")
		return Subject{Repo: dir, Commit: run("rev-parse", "HEAD")}
	}
	run("init", "-q")
	write("old.txt", "going away\n")
	write("same.txt", "unchanged\n")
	start := commit()
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	write("new.txt", "the new line\n")
	// A program the repository names for diffs must not run.
	marker := filepath.Join(t.TempDir(), "ran")
	run("config", "diff.external", "touch "+marker)
	run("config", "diff.x.textconv", "touch "+marker)
	write(".gitattributes", "*.txt diff=x\n")
	after := commit()

	files, diff, err := Git{}.Changes(ctx, start, after, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = string(f.Content)
		if f.Deleted {
			got[f.Path] = "deleted"
		}
	}
	if got["new.txt"] != "the new line\n" || got["old.txt"] != "deleted" || len(got) != 3 || !strings.Contains(diff, "+the new line") || !strings.Contains(diff, "-going away") {
		t.Fatalf("%v\n%s", got, diff)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a program named by the repository ran")
	}
	if _, _, err := (Git{}).Changes(ctx, start, after, 20); err == nil {
		t.Fatal("a change over the limit was handed over")
	}
	if files, _, err := (Git{}).Changes(ctx, after, after, 10_000); err != nil || len(files) != 0 {
		t.Fatalf("no change: %v %v", files, err)
	}
	if err := os.Symlink("new.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (Git{}).Changes(ctx, after, commit(), 10_000); err == nil {
		t.Fatal("a link was handed over as a file")
	}
	if _, _, err := (Git{}).Changes(ctx, Subject{Repo: t.TempDir(), Commit: start.Commit}, after, 10_000); err == nil {
		t.Fatal("two repositories")
	}
}
