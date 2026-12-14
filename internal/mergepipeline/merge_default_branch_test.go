package mergepipeline

// Source: docs/operations.md "Merge pipeline", which branch a merge goes into.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/mergeshadow"
)

func defaultBranchGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestMergeDefaultBranchOrderRecordThenOriginHeadThenMain(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	defaultBranchGit(t, repo, "init", "-q", "-b", "work")
	defaultBranchGit(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	if got := MainBranchFor(ctx, repo, ""); got != "main" {
		t.Errorf("no record, no origin/HEAD, work checked out: %q, want main", got)
	}
	defaultBranchGit(t, repo, "update-ref", "refs/remotes/origin/master", "HEAD")
	defaultBranchGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	if got := MainBranchFor(ctx, repo, ""); got != "master" {
		t.Errorf("origin/HEAD names master: %q", got)
	}
	if got := MainBranchFor(ctx, repo, "trunk"); got != "trunk" {
		t.Errorf("a recorded default branch wins: %q", got)
	}
	if got := MainBranchFor(ctx, t.TempDir(), ""); got != "main" {
		t.Errorf("not a repository: %q, want main", got)
	}
}

func TestMergeDefaultBranchShadowCopyUsesTheStoredName(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	defaultBranchGit(t, repo, "init", "-q", "-b", "master")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defaultBranchGit(t, repo, "add", "-A")
	defaultBranchGit(t, repo, "commit", "-q", "-m", "base")
	base := defaultBranchGit(t, repo, "rev-parse", "HEAD")
	defaultBranchGit(t, repo, "checkout", "-q", "-b", "work")
	defaultBranchGit(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
	tip := defaultBranchGit(t, repo, "rev-parse", "HEAD")

	rec := &mergeshadow.Replay{Branch: "work", DefaultBranch: "master", Hand: mergeshadow.HandMerge{Base: base, Tip: tip, Commit: tip}}
	c, err := makeShadowCopy(ctx, &Merger{Dir: repo}, t.TempDir(), rec)
	if err != nil {
		t.Fatal(err)
	}
	for dir, refs := range map[string][]string{
		c.dir:  {"refs/heads/master", "refs/remotes/origin/master"},
		c.bare: {"refs/heads/master"},
	} {
		for _, ref := range refs {
			if got := defaultBranchGit(t, dir, "rev-parse", ref); got != base {
				t.Errorf("%s in %s = %s, want the base", ref, filepath.Base(dir), got)
			}
		}
		if got := defaultBranchGit(t, dir, "symbolic-ref", "HEAD"); got != "refs/heads/master" {
			t.Errorf("HEAD of %s = %s", filepath.Base(dir), got)
		}
	}
}
