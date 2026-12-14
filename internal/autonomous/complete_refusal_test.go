package autonomous

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func unlandedAutomaton(t *testing.T, m *Manager) *uncommittedRollupRig {
	t.Helper()
	worktree, branch, _ := gitCompletionFixture(t)
	if err := os.WriteFile(filepath.Join(worktree, "work.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapTestGit(t, worktree, "add", "work.txt")
	snapTestGit(t, worktree, "commit", "-q", "-m", "work")
	if exec.Command("git", "-C", worktree, "merge-base", "--is-ancestor", "HEAD", "origin/main").Run() == nil {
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

// Source: deep-review 02-design.md, one status model (operator 11-28): completed once proven on main.
func TestCompletedRefusedWithoutLandingAutomaton(t *testing.T) {
	t.Skip("not built yet: the roll-up writes completed without checking that the work is on the default branch")
	m, _ := newFailureEscalationFixture(t, t.TempDir())
	r := unlandedAutomaton(t, m)

	if got := rollUpUnlanded(t, r); got.Status == PRDCompleted {
		t.Fatalf("the Automaton reads %s while its work commit is not on the default branch", got.Status)
	}
}

// Source: deep-review 02-design.md, one status model (operator 11-28): completed once proven on main.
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
