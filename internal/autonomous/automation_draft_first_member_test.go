package autonomous

import "testing"

// docs/howto/automation-chains.md section 10: an Automation blocked before any member started (an entry the gate refused) goes back to draft; inputs/OPERATOR-ANSWERS.md Q-A3: it starts the member once approved.
func TestActivatingAnAutomationWhoseFirstMemberIsADraftDoesNotStickBlocked(t *testing.T) {
	blockedOnDraft := func(t *testing.T) (*coordHarness, *Automation) {
		t.Helper()
		h := newCoordHarness(t, 2)
		h.c.Start()
		t.Cleanup(h.c.Stop)
		h.setStatus(0, PRDDraft)
		a := h.buildEntry("m0", []AutomationMember{{ID: "m0", PRDID: h.prdID(0), OnComplete: "m1"}, {ID: "m1", PRDID: h.prdID(1)}}, nil)
		got, err := h.m.ActivateAutomation(a.ID, "alice", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != AutomationBlocked || got.CurrentMemberID != "m0" {
			t.Fatalf("setup: status=%s cursor=%q, want blocked on m0", got.Status, got.CurrentMemberID)
		}
		return h, got
	}

	t.Run("starts the member once it is approved", func(t *testing.T) {
		h, a := blockedOnDraft(t)
		h.setStatus(0, PRDApproved)
		h.c.onMemberTerminal(LifecycleEvent{
			Level: LevelPRD, Kind: PRDStatusKind(PRDApproved), PRDID: h.prdID(0), NewStatus: string(PRDApproved),
			Decision: &Decision{Kind: "approve"},
		})
		got := h.get(a)
		if got.Status != AutomationActive || got.IdleSince != nil {
			t.Fatalf("status=%s idle=%v, want active after the first member was approved", got.Status, got.IdleSince)
		}
		if m := h.member(got, "m0"); m.Status != MemberRunning || m.StartedAt == nil {
			t.Fatalf("first member = %+v, want running", m)
		}
		if runs, _ := h.fake.counts(); len(runs) != 1 || runs[0] != h.prdID(0) {
			t.Fatalf("starter runs = %v, want [%s] once", runs, h.prdID(0))
		}
	})

	t.Run("returns to draft cleanly", func(t *testing.T) {
		h, a := blockedOnDraft(t)
		got, err := h.m.ReturnAutomationToDraft(a.ID, "alice", a.Version)
		if err != nil {
			t.Fatalf("return to draft: %v", err)
		}
		if got.Status != AutomationDraft || got.CurrentMemberID != "" || len(got.ActiveCursors) != 0 {
			t.Fatalf("status=%s cursor=%q cursors=%v, want draft with no cursor", got.Status, got.CurrentMemberID, got.ActiveCursors)
		}
	})
}
