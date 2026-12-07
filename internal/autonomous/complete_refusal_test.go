package autonomous

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// unlandedAutomaton is the roll-up fixture on a real repository: every task is
// finished and the work branch holds a commit the default branch does not.
func unlandedAutomaton(t *testing.T, m *Manager) *uncommittedRollupRig {
	t.Helper()
	worktree, branch, _ := gitCompletionFixture(t)
	git := func(args ...string) ([]byte, error) {
		return exec.Command("git", append([]string{"-C", worktree, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	}
	if err := os.WriteFile(filepath.Join(worktree, "work.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "work.txt"}, {"commit", "-q", "-m", "work"}} {
		if out, err := git(args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if _, err := git("merge-base", "--is-ancestor", "HEAD", "origin/main"); err == nil {
		t.Fatal("fixture: the work commit is already on the default branch")
	}

	r := attachUncommittedRollup(t, m, "Unlanded Automaton", config.UncommittedWorkPolicyHold, nil)
	m.driftGit = nil
	m.store.WithLock(func() {
		r.prd.ProjectDir = worktree
		r.prd.Git = GitWorkflow{Branch: branch}
	})
	if err := m.Store().SavePRD(r.prd); err != nil {
		t.Fatal(err)
	}
	return r
}

// rollUpUnlanded fails on a blocked or failed roll-up, which would otherwise
// read as a refusal while really being a broken fixture.
func rollUpUnlanded(t *testing.T, r *uncommittedRollupRig) *PRD {
	t.Helper()
	got := r.run(t)
	if got.Status == PRDBlocked || got.Status == PRDFailed {
		t.Fatalf("fixture: the roll-up ended %s: %s", got.Status, got.BlockedReason)
	}
	return got
}

// Source: operator decision 2026-11-26, completed means the work is proven landed on the default branch.
func TestCompletedRefusedWithoutLandingAutomaton(t *testing.T) {
	t.Skip("not built yet: the roll-up writes completed without checking that the work is on the default branch")
	m, _ := newFailureEscalationFixture(t, t.TempDir())
	r := unlandedAutomaton(t, m)

	if got := rollUpUnlanded(t, r); got.Status == PRDCompleted {
		t.Fatalf("the Automaton reads %s while its work commit is not on the default branch", got.Status)
	}
}

// Source: operator decision 2026-11-26, completed means the work is proven landed on the default branch.
func TestCompletedRefusedWithoutLandingAutomation(t *testing.T) {
	t.Skip("not built yet: an Automation reads completed when a member Automaton does, before the member work has landed")
	h := newCoordHarness(t, 1)
	r := unlandedAutomaton(t, h.m)
	h.prds[0] = r.prd
	a := h.force(h.makeAuto(nil, 1))

	h.event(0, rollUpUnlanded(t, r).Status)

	got := h.get(a)
	if got.Status == AutomationBlocked || got.Status == AutomationCancelled {
		t.Fatalf("fixture: the Automation ended %s", got.Status)
	}
	if got.Status == AutomationCompleted {
		t.Fatalf("the Automation reads %s while its only member's work commit is not on the default branch", got.Status)
	}
}
