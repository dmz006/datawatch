package autonomous

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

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

// Same section: nothing is revived on a stopped Automation or behind a join that already fired.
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

func lastReopenedNote(a *Automation) string {
	note := ""
	for _, d := range a.Decisions {
		if d.Kind == decisionReopened {
			note = d.Note
		}
	}
	return note
}

// docs/howto/automation-merged-member.md section 6: a branch run again under another block is followed,
// the block stays, and after the resume the branch still counts toward its join.
func TestReopenWaitingJoinFollowsABranchBlockedForAnotherCause(t *testing.T) {
	for _, tc := range []struct {
		name         string
		whileBlocked bool
	}{{"completes after the resume", false}, {"completes while still blocked", true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGateHarness(t, 6, nil)
			h := g.coordHarness
			h.c.SetReady()
			end := func(slot int, s PRDStatus) {
				h.setStatus(slot, s)
				h.event(slot, s)
			}
			a := g.activateRunning(g.createMembers(claudeLifetime(10), []AutomationMember{
				{ID: "e0", PRDID: h.prdID(0), OnComplete: "f1"},
				{ID: "f1", Kind: MemberKindFork, ForkMembers: []string{"a1", "b1"}},
				{ID: "a1", PRDID: h.prdID(1), OnComplete: "a2"},
				{ID: "a2", PRDID: h.prdID(2)},
				{ID: "b1", PRDID: h.prdID(3), OnComplete: "b2"},
				{ID: "b2", PRDID: h.prdID(4)},
				{ID: "j1", Kind: MemberKindJoin, JoinMembers: []string{"a2", "b2"}, OnBranchFailure: BranchAllMustSucceed, OnComplete: "p1"},
				{ID: "p1", PRDID: h.prdID(5)},
			}, "e0"))
			end(0, PRDCompleted)
			end(1, PRDFailed)
			g.overCeiling(20)
			end(3, PRDCompleted)
			before := h.get(a)
			if before.Status != AutomationBlocked || !budgetEpisodeOpen(before) || before.IdleSince == nil ||
				h.member(a, "j1").Status != MemberRunning || h.member(a, "a2").Status != MemberSkipped {
				t.Fatalf("setup: %+v, want a budget block, a2 skipped and the join waiting", before)
			}

			end(1, PRDRunning)
			got := h.get(a)
			if h.member(a, "a1").Status != MemberRunning || !containsID(got.ActiveCursors, "a1") {
				t.Fatalf("a1=%s cursors=%v, want a1 followed", h.member(a, "a1").Status, got.ActiveCursors)
			}
			if m := h.member(a, "a2"); m.Status != MemberPending || m.Outcome != "" || m.FinishedAt != nil {
				t.Fatalf("a2 = %+v, want it waiting for its turn again", m)
			}
			if got.Status != AutomationBlocked || !reflect.DeepEqual(got.BudgetState, before.BudgetState) ||
				got.IdleSince == nil || !got.IdleSince.Equal(*before.IdleSince) {
				t.Fatalf("status=%s budget=%+v idle=%v, want the budget block as it was", got.Status, got.BudgetState, got.IdleSince)
			}
			if n := countCoordDecisions(got.Decisions, decisionReopened); n != 1 {
				t.Fatalf("%d reopened decisions, want 1", n)
			}
			if note := lastReopenedNote(got); !strings.Contains(note, "stays blocked") || strings.Contains(note, "resumed") {
				t.Fatalf("note = %q, want it to say the Automation stays blocked", note)
			}
			g.noStartOf(h.prdID(2), h.prdID(4))

			if tc.whileBlocked {
				end(1, PRDCompleted)
				if got := h.get(a); got.Status != AutomationBlocked || h.member(a, "a1").Status != MemberRunning {
					t.Fatalf("status=%s a1=%s, want nothing to move before the resume", got.Status, h.member(a, "a1").Status)
				}
			}
			g.f.entries = nil
			if _, err := g.m.ResumeAutomation(a.ID, "operator", h.get(a).Version); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if !tc.whileBlocked {
				end(1, PRDCompleted)
			}
			if a1, a2 := h.member(a, "a1"), h.member(a, "a2"); a1.Status != MemberCompleted || a2.Status != MemberRunning {
				t.Fatalf("a1=%s a2=%s, want a1 counted and a2 running", a1.Status, a2.Status)
			}
			end(2, PRDCompleted)
			if join := h.member(a, "j1"); join.Status != MemberRunning {
				t.Fatalf("join=%s, want it waiting for b2", join.Status)
			}
			end(4, PRDCompleted)
			if join, next := h.member(a, "j1"), h.member(a, "p1"); join.Status != MemberCompleted || next.Status != MemberRunning {
				t.Fatalf("join=%s p1=%s, want the join satisfied and p1 running", join.Status, next.Status)
			}
		})
	}
}

func (g *gateHarness) noStartOf(prdIDs ...string) {
	g.t.Helper()
	runs, resumes := g.fake.counts()
	for _, id := range prdIDs {
		if countOf(runs, id) != 0 || len(resumes) != 0 {
			g.t.Fatalf("started under the block: runs=%v resumes=%v", runs, resumes)
		}
	}
}

// docs/howto/automation-merged-member.md section 6: without another cause the Automation is active after the branch is run again.
func TestReopenWaitingJoinResumesWithoutAnotherCause(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed []int
	}{{"blocked on its own join", []int{1, 2}}, {"still active", []int{1}}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCoordHarness(t, 4)
			h.c.SetReady()
			a := h.activateEntry(h.build(h.forkMembers(BranchAllMustSucceed, "p1"), newBranchStarter()))
			h.startFork(a)
			for _, slot := range tc.failed {
				h.setStatus(slot, PRDFailed)
				h.event(slot, PRDFailed)
			}
			h.forceState(a, func(a *Automation) {
				idle := time.Now()
				a.IdleSince = &idle
			})

			h.setStatus(1, PRDRunning)
			h.event(1, PRDRunning)
			got := h.get(a)
			if got.Status != AutomationActive || got.IdleSince != nil {
				t.Fatalf("status=%s idle=%v, want active and not idle", got.Status, got.IdleSince)
			}
			if note := lastReopenedNote(got); !strings.Contains(note, "the chain resumed") {
				t.Fatalf("note = %q, want it to say the chain resumed", note)
			}
		})
	}
}
