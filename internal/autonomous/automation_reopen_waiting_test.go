package autonomous

import "testing"

// docs/howto/automation-merged-member.md section 6: two failed branches are run again one after the
// other. coordHarness and newBranchStarter stand in for the daemon; the real member start is not run.
func TestReopenWaitingJoinFollowsBothFailedBranches(t *testing.T) {
	h := newCoordHarness(t, 4)
	h.c.SetReady()
	a := h.activateEntry(h.build(h.forkMembers(BranchAllMustSucceed, "p1"), newBranchStarter()))
	h.startFork(a)
	for _, slot := range []int{1, 2} {
		h.setStatus(slot, PRDFailed)
		h.event(slot, PRDFailed)
	}
	if got := h.get(a); got.Status != AutomationBlocked {
		t.Fatalf("setup: status=%s, want blocked on the join", got.Status)
	}

	for _, slot := range []int{1, 2} {
		h.setStatus(slot, PRDRunning)
		h.event(slot, PRDRunning)
	}
	got, b1, b2 := h.get(a), h.member(a, "b1"), h.member(a, "b2")
	if got.Status != AutomationActive || b1.Status != MemberRunning || b2.Status != MemberRunning {
		t.Fatalf("status=%s b1=%s b2=%s, want both branches followed", got.Status, b1.Status, b2.Status)
	}
	if n := countCoordDecisions(got.Decisions, decisionReopened); n != 2 {
		t.Fatalf("%d reopened decisions, want one for each branch", n)
	}

	for _, slot := range []int{1, 2} {
		h.setStatus(slot, PRDCompleted)
		h.event(slot, PRDCompleted)
	}
	if join, next := h.member(a, "j1"), h.member(a, "p1"); join.Status != MemberCompleted || next.Status != MemberRunning {
		t.Fatalf("join=%s p1=%s, want the join fired and p1 running", join.Status, next.Status)
	}
}

// Same section: the branch is followed while the other one still runs, under each join rule.
func TestReopenWaitingJoinFollowsABranchWhileTheOtherRuns(t *testing.T) {
	for _, rule := range []string{BranchAllMustSucceed, BranchAnyOneIsEnough, BranchContinueAnyway} {
		t.Run(rule, func(t *testing.T) {
			h := newCoordHarness(t, 4)
			h.c.SetReady()
			a := h.activateEntry(h.build(h.forkMembers(rule, "p1"), newBranchStarter()))
			h.startFork(a)
			h.setStatus(1, PRDBlocked)
			h.event(1, PRDBlocked)

			h.setStatus(1, PRDRunning)
			h.event(1, PRDRunning)
			got := h.get(a)
			if got.Status != AutomationActive || h.member(a, "b1").Status != MemberRunning || !containsID(got.ActiveCursors, "b1") {
				t.Fatalf("status=%s b1=%s cursors=%v, want b1 followed", got.Status, h.member(a, "b1").Status, got.ActiveCursors)
			}
			if join := h.member(a, "j1"); join.Status != MemberRunning {
				t.Fatalf("join=%s, want it still waiting", join.Status)
			}
		})
	}
}

// Same section: the chain members skipped behind the branch member run when their turn comes.
func TestReopenWaitingJoinRunsTheChainBehindEachBranch(t *testing.T) {
	h := newBranchChainHarness(t)
	a := h.activateEntry(h.build(h.chainGraph(BranchAllMustSucceed), newBranchStarter()))
	h.startFork(a)
	h.endMember("b1", PRDFailed)

	h.endMember("b1", PRDRunning)
	for _, id := range []string{"b2", "b3"} {
		if m := h.member(a, id); m.Status != MemberPending || m.Outcome != "" || m.FinishedAt != nil {
			t.Fatalf("%s = %+v, want it waiting for its turn again", id, m)
		}
	}
	if n := countCoordDecisions(h.get(a).Decisions, decisionReopened); n != 1 {
		t.Fatalf("%d reopened decisions, want 1", n)
	}
	for _, id := range []string{"b1", "b2", "b3", "a1", "a2", "c1", "c2"} {
		h.endMember(id, PRDCompleted)
	}
	if got := h.get(a); !containsID(got.ActiveCursors, "p1") {
		t.Fatalf("status=%s cursors=%v, want the join fired and p1 live", got.Status, got.ActiveCursors)
	}
}

// Same section: nothing is revived on a stopped Automation, on a block with another cause, or
// behind a join that already fired.
func TestReopenWaitingJoinLeavesTheRestAlone(t *testing.T) {
	cases := []struct {
		name   string
		rule   string
		status AutomationStatus
		both   bool
	}{
		{"paused", BranchAllMustSucceed, AutomationPaused, false},
		{"cancelled", BranchAllMustSucceed, AutomationCancelled, false},
		{"completed", BranchAllMustSucceed, AutomationCompleted, false},
		{"paused after the join blocked", BranchAllMustSucceed, AutomationPaused, true},
		{"cancelled after the join blocked", BranchAllMustSucceed, AutomationCancelled, true},
		{"blocked for another cause", BranchAllMustSucceed, AutomationBlocked, false},
		{"join already fired", BranchAnyOneIsEnough, AutomationActive, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCoordHarness(t, 4)
			h.c.SetReady()
			a := h.activateEntry(h.build(h.forkMembers(tc.rule, "p1"), newBranchStarter()))
			h.startFork(a)
			h.setStatus(1, PRDFailed)
			h.event(1, PRDFailed)
			if tc.both {
				h.setStatus(2, PRDFailed)
				h.event(2, PRDFailed)
			}
			if tc.rule == BranchAnyOneIsEnough {
				h.setStatus(2, PRDCompleted)
				h.event(2, PRDCompleted)
				if join := h.member(a, "j1"); join.Status != MemberCompleted {
					t.Fatalf("setup: join=%s, want fired", join.Status)
				}
			}
			h.forceState(a, func(a *Automation) { a.Status = tc.status })
			before := h.get(a)

			h.setStatus(1, PRDRunning)
			h.event(1, PRDRunning)
			got := h.get(a)
			if got.Status != tc.status || got.Version != before.Version {
				t.Fatalf("status=%s version %d -> %d, want the record untouched", got.Status, before.Version, got.Version)
			}
		})
	}
}
