package autonomous

import (
	"errors"
	"testing"
)

// operator 2026-12-06, Q-A2 in the deep-review answers: follow any member that is run again,
// whatever blocked the Automation.

func blockOn(t *testing.T, ended PRDStatus) (*coordHarness, *Automation) {
	t.Helper()
	h := newCoordHarness(t, 2)
	h.c.SetReady()
	a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
	h.setStatus(0, ended)
	h.event(0, ended)
	if got := h.get(a); got.Status != AutomationBlocked || got.CurrentMemberID != "m0" {
		t.Fatalf("setup: status=%s cursor=%q, want blocked on m0", got.Status, got.CurrentMemberID)
	}
	return h, a
}

func countCoordDecisions(ds []Decision, kind string) int {
	n := 0
	for _, d := range ds {
		if d.Kind == kind {
			n++
		}
	}
	return n
}

func TestBlockedAutomationFollowsAMemberThatIsRunAgain(t *testing.T) {
	for _, ended := range []PRDStatus{PRDBlocked, PRDApproved, PRDFailed} {
		t.Run("member ended "+string(ended), func(t *testing.T) {
			h, a := blockOn(t, ended)
			h.setStatus(0, PRDRunning)
			h.event(0, PRDRunning)

			got := h.get(a)
			if got.Status != AutomationActive || got.Members[0].Status != MemberRunning {
				t.Fatalf("status=%s member=%s, want active with the member running", got.Status, got.Members[0].Status)
			}
			if n := countCoordDecisions(got.Decisions, decisionReopened); n != 1 {
				t.Fatalf("%d reopened decisions, want 1: %+v", n, got.Decisions)
			}
			if runs, resumes := h.fake.counts(); len(runs) != 0 || len(resumes) != 0 {
				t.Fatalf("reopen started members: runs=%v resumes=%v, want none", runs, resumes)
			}

			h.event(0, PRDRunning)
			if n := countCoordDecisions(h.get(a).Decisions, decisionReopened); n != 1 {
				t.Fatalf("%d reopened decisions after a repeated event, want 1", n)
			}
		})
	}
}

func TestBlockedAutomationCarriesOnWhenAReopenedMemberCompletes(t *testing.T) {
	for _, ended := range []PRDStatus{PRDBlocked, PRDApproved, PRDFailed} {
		t.Run("member ended "+string(ended), func(t *testing.T) {
			h, a := blockOn(t, ended)
			h.setStatus(0, PRDRunning)
			h.event(0, PRDRunning)
			h.setStatus(0, PRDCompleted)
			h.event(0, PRDCompleted)

			got := h.get(a)
			if got.Members[0].Status != MemberCompleted || got.CurrentMemberID != "m1" {
				t.Fatalf("member 0 = %s cursor = %q, want completed and the cursor on m1", got.Members[0].Status, got.CurrentMemberID)
			}
			if runs, _ := h.fake.counts(); len(runs) != 1 || runs[0] != h.prds[1].ID {
				t.Fatalf("starter runs = %v, want [%s]", runs, h.prds[1].ID)
			}
		})
	}
}

func TestAutomationThatIsNotBlockedIsNotRestartedByAMemberRunAgain(t *testing.T) {
	for _, ended := range []PRDStatus{PRDBlocked, PRDFailed} {
		for _, status := range []AutomationStatus{AutomationCancelled, AutomationCompleted, AutomationPaused} {
			t.Run(string(status)+" after member ended "+string(ended), func(t *testing.T) {
				h, a := blockOn(t, ended)
				h.forceState(a, func(a *Automation) { a.Status = status })
				before := h.get(a)
				h.setStatus(0, PRDRunning)
				h.event(0, PRDRunning)

				got := h.get(a)
				if got.Status != status || got.Version != before.Version || got.Members[0].Status != before.Members[0].Status {
					t.Fatalf("status=%s version %d -> %d member=%s, want it left as it was", got.Status, before.Version, got.Version, got.Members[0].Status)
				}
				if hasCoordDecision(got.Decisions, decisionReopened) || h.hasAudit("automation_reopened") {
					t.Fatalf("reopened on a %s Automation: %+v", status, got.Decisions)
				}
			})
		}
	}
}

// docs/howto/automation-merged-member.md section 6: a block for another reason stays.
func TestBlockedAutomationKeepsItsOtherBlockWhenAMemberCompletes(t *testing.T) {
	h := newCoordHarness(t, 2)
	a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
	h.forceState(a, func(a *Automation) { a.Status = AutomationBlocked })
	before := h.get(a)
	h.setStatus(0, PRDCompleted)
	h.event(0, PRDCompleted)
	got := h.get(a)
	if got.Status != AutomationBlocked || got.Version != before.Version {
		t.Fatalf("status=%s version %d -> %d, want the block and the record untouched", got.Status, before.Version, got.Version)
	}
}

// Q-A2 above, on a fork: the join waits again for the branch that is run again.
func TestBlockedJoinWaitsAgainForABranchThatIsRunAgain(t *testing.T) {
	for _, ended := range []string{string(PRDFailed), string(PRDBlocked), string(PRDCancelled), "start-error"} {
		t.Run("branch ended "+ended, func(t *testing.T) {
			h := newCoordHarness(t, 4)
			h.c.SetReady()
			st := newBranchStarter()
			if ended == "start-error" {
				st.failRun[h.prdID(1)] = errors.New("no worker")
			}
			a := h.activateEntry(h.build(h.forkMembers(BranchAllMustSucceed, "p1"), st))
			h.startFork(a)
			if ended != "start-error" {
				h.setStatus(1, PRDStatus(ended))
				h.event(1, PRDStatus(ended))
			}
			h.setStatus(2, PRDCompleted)
			h.event(2, PRDCompleted)
			if got := h.get(a); got.Status != AutomationBlocked {
				t.Fatalf("setup: status=%s, want blocked on the join", got.Status)
			}

			h.setStatus(1, PRDRunning)
			h.event(1, PRDRunning)
			h.setStatus(1, PRDCompleted)
			h.event(1, PRDCompleted)

			got, join, next := h.get(a), h.member(a, "j1"), h.member(a, "p1")
			if got.Status != AutomationActive || join.Status != MemberCompleted || next.Status != MemberRunning {
				t.Fatalf("status=%s join=%s p1=%s, want active, the join fired and p1 running", got.Status, join.Status, next.Status)
			}
		})
	}
}

// Q-A2 above: this join already fired, so the old branch is not what blocked the Automation.
func TestBlockedAutomationKeepsItsBlockWhenAnOldBranchIsRunAgain(t *testing.T) {
	h := newCoordHarness(t, 4)
	h.c.SetReady()
	a := h.activateEntry(h.build(h.forkMembers(BranchContinueAnyway, "p1"), newBranchStarter()))
	h.startFork(a)
	for i, ended := range []PRDStatus{PRDFailed, PRDCompleted, PRDFailed} {
		h.setStatus(i+1, ended)
		h.event(i+1, ended)
	}
	before := h.get(a)
	if before.Status != AutomationBlocked {
		t.Fatalf("setup: status=%s, want blocked on p1", before.Status)
	}

	for _, now := range []PRDStatus{PRDRunning, PRDCompleted} {
		h.setStatus(1, now)
		h.event(1, now)
		got := h.get(a)
		if got.Status != AutomationBlocked || got.Version != before.Version {
			t.Fatalf("after b1 %s: status=%s version %d -> %d, want p1's block untouched", now, got.Status, before.Version, got.Version)
		}
	}
}

// Q-A2 above: this member's failed edge was already followed, so it is not what blocks the Automation.
func TestBlockedAutomationKeepsItsBlockWhenAPassedMemberIsRunAgain(t *testing.T) {
	h := newCoordHarness(t, 4)
	h.c.SetReady()
	members := h.forkMembers(BranchAllMustSucceed, "p1")
	members[0].OnComplete, members[0].OnFailed = "", "f1"
	a := h.activateEntry(h.build(members, newBranchStarter()))
	for i, ended := range []PRDStatus{PRDFailed, PRDFailed, PRDCompleted} {
		h.setStatus(i, ended)
		h.event(i, ended)
	}
	before := h.get(a)
	if before.Status != AutomationBlocked {
		t.Fatalf("setup: status=%s, want blocked on the join", before.Status)
	}

	h.setStatus(0, PRDRunning)
	h.event(0, PRDRunning)
	if got := h.get(a); got.Status != AutomationBlocked || got.Version != before.Version {
		t.Fatalf("status=%s version %d -> %d, want the join's block untouched", got.Status, before.Version, got.Version)
	}
}

// docs/howto/automation-merged-member.md section 6: the members skipped behind the branch member run in turn.
func TestBlockedJoinRunsTheSkippedChainAfterItsHeadIsRunAgain(t *testing.T) {
	h := newBranchChainHarness(t)
	a := h.activateEntry(h.build(h.chainGraph(BranchAllMustSucceed), newBranchStarter()))
	h.startFork(a)
	h.endMember("b1", PRDFailed)
	for _, id := range []string{"a1", "a2", "c1", "c2"} {
		h.endMember(id, PRDCompleted)
	}

	h.endMember("b1", PRDRunning)
	got := h.get(a)
	if got.Status != AutomationActive {
		t.Fatalf("status=%s, want active after b1 is run again", got.Status)
	}
	if b2, b3 := h.member(a, "b2"), h.member(a, "b3"); b2.Status != MemberPending || b3.Status != MemberPending {
		t.Fatalf("b2=%s b3=%s, want both waiting for their turn again", b2.Status, b3.Status)
	}
	for _, m := range got.Members {
		if m.kind() == MemberKindJoin && (m.Outcome != "" || m.FinishedAt != nil) {
			t.Fatalf("waiting join keeps outcome %q and finish time %v", m.Outcome, m.FinishedAt)
		}
	}

	for _, id := range []string{"b1", "b2", "b3"} {
		h.endMember(id, PRDCompleted)
	}
	if b3 := h.member(a, "b3"); b3.Status != MemberCompleted {
		t.Fatalf("b3=%s, want completed", b3.Status)
	}
	if got := h.get(a); !containsID(got.ActiveCursors, "p1") {
		t.Fatalf("status=%s cursors=%v, want the join fired and p1 live", got.Status, got.ActiveCursors)
	}
}
