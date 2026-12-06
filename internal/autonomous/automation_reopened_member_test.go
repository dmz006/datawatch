package autonomous

import "testing"

// docs/plans/2026-10-14-automation-orchestration-design.md 'Active cursor set and advance rule':
// the chain follows its cursor member. No how-to says it for a member that ended blocked.
func TestBlockedAutomationFollowsAReopenedMember(t *testing.T) {
	for _, ended := range []PRDStatus{PRDBlocked, PRDApproved} {
		t.Run("member ended "+string(ended), func(t *testing.T) {
			h := newCoordHarness(t, 2)
			h.c.SetReady()
			a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
			h.setStatus(0, ended)
			h.event(0, ended)
			if got := h.get(a); got.Status != AutomationBlocked || got.Members[0].Status != MemberBlocked {
				t.Fatalf("setup: status=%s member=%s, want blocked on m0", got.Status, got.Members[0].Status)
			}
			h.setStatus(0, PRDRunning)
			h.event(0, PRDRunning)
			h.setStatus(0, PRDCompleted)
			h.event(0, PRDCompleted)

			got := h.get(a)
			if got.Status != AutomationActive && got.Status != AutomationCompleted {
				t.Fatalf("status = %s, want active or completed", got.Status)
			}
			if got.Members[0].Status != MemberCompleted || got.CurrentMemberID != "m1" {
				t.Fatalf("member 0 = %s cursor = %q, want completed and the cursor on m1", got.Members[0].Status, got.CurrentMemberID)
			}
			if !hasCoordDecision(got.Decisions, decisionReopened) {
				t.Fatalf("no reopened decision: %+v", got.Decisions)
			}
			if runs, _ := h.fake.counts(); len(runs) != 1 || runs[0] != h.prds[1].ID {
				t.Fatalf("starter runs = %v, want [%s]", runs, h.prds[1].ID)
			}
		})
	}
}

// An Automation blocked for another reason is not unblocked by a member that completes.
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
