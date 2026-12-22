package autonomous

import (
	"context"
	"strings"
	"testing"
)

// docs/datawatch-definitions.md, "PRD git worktree": a base that is not a branch name
// is refused; a reported one is not taken as the Automaton's branch.

func branchInputPRD(t *testing.T) (*Manager, string, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, err := m.CreatePRD("spec", "", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	return m, dir, prd.ID
}

func TestBranchInputSetPRDGitRefusesANameThatIsNotABranch(t *testing.T) {
	m, _, id := branchInputPRD(t)
	if _, err := m.SetPRDGit(id, true, "develop"); err != nil {
		t.Fatalf("SetPRDGit: %v", err)
	}
	for _, bad := range []string{"--x", "-x", "a..b", "a b", "HEAD", " "} {
		if _, err := m.SetPRDGit(id, false, bad); err == nil || !strings.Contains(err.Error(), "branch name") {
			t.Errorf("%q: err = %v; want it refused as not a branch name", bad, err)
		}
		if got, _ := m.Store().GetPRD(id); got.Git.BaseBranch != "develop" || !got.Git.AutoPR {
			t.Errorf("%q: git = %+v; want nothing changed", bad, got.Git)
		}
	}
}

func TestBranchInputSetPRDGitAcceptsBranchNamesAndEmpty(t *testing.T) {
	m, _, id := branchInputPRD(t)
	for _, good := range []string{"release/10", "origin/main", ""} {
		got, err := m.SetPRDGit(id, false, good)
		if err != nil || got.Git.BaseBranch != good {
			t.Errorf("%q: err = %v", good, err)
		}
	}
}

func TestBranchInputStoredBadBaseLoadsAndCanBeCleared(t *testing.T) {
	m, dir, id := branchInputPRD(t)
	prd, _ := m.Store().GetPRD(id)
	m.store.WithLock(func() { prd.Git.BaseBranch = "--x" })
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	again, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	stored, ok := again.Store().GetPRD(id)
	if !ok || stored.Git.BaseBranch != "--x" {
		t.Fatalf("stored = %+v", stored)
	}
	if got, err := again.SetPRDGit(id, false, ""); err != nil || got.Git.BaseBranch != "" {
		t.Errorf("clearing: %v", err)
	}
}

func TestBranchInputCompareRefusesABadBaseBeforeAnyGitCall(t *testing.T) {
	git := &fakeMergeGit{out: map[string]string{}}
	got := CompareBranchToMain(context.Background(), git, "repo", "feat", "-x")
	if got.State != MergeStateUnknown || !strings.Contains(got.Error, `"-x"`) {
		t.Errorf("state = %q error = %q; want unknown naming the base", got.State, got.Error)
	}
	if len(git.calls) != 0 {
		t.Errorf("git was called: %v", git.calls)
	}
}

// An empty base is compared as before.
func TestBranchInputCompareKeepsAnEmptyBase(t *testing.T) {
	git := &fakeMergeGit{out: map[string]string{}}
	CompareBranchToMain(context.Background(), git, "repo", "feat", "")
	if len(git.calls) == 0 || git.calls[0] != "rev-list --count ..feat" {
		t.Errorf("git calls = %v", git.calls)
	}
}
