package autonomous

import (
	"testing"
	"time"
)

// blockedOnDraftFirstMember activates a two-member chain whose first member is a draft.
func blockedOnDraftFirstMember(t *testing.T) (*coordHarness, *Automation) {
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

// docs/howto/automation-chains.md section 10: an Automation blocked before any member started (an entry the gate refused) goes back to draft; inputs/OPERATOR-ANSWERS.md Q-A3: it starts the member once approved.
func TestActivatingAnAutomationWhoseFirstMemberIsADraftDoesNotStickBlocked(t *testing.T) {
	t.Run("starts the member once it is approved", func(t *testing.T) {
		h, a := blockedOnDraftFirstMember(t)
		t.Cleanup(h.m.lifecycleBus().Close)
		h.setStatus(0, PRDNeedsReview)
		if _, err := NewAPI(h.m).Approve(h.prdID(0), "alice", ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		got := h.get(a)
		// The coordinator writes "active" before it starts the member, so wait for the start too.
		for time.Now().Before(deadline) {
			runs, _ := h.fake.counts()
			if got.Status == AutomationActive && h.member(got, "m0").Status == MemberRunning && len(runs) == 1 {
				break
			}
			time.Sleep(20 * time.Millisecond)
			got = h.get(a)
		}
		if got.Status != AutomationActive || got.IdleSince != nil {
			t.Fatalf("status=%s idle=%v, want active after the first member was approved", got.Status, got.IdleSince)
		}
		if m := h.member(got, "m0"); m.Status != MemberRunning || m.StartedAt == nil {
			t.Fatalf("first member = %+v, want running", m)
		}
		prd, _ := h.m.store.GetPRD(h.prdID(0))
		for _, d := range prd.Decisions {
			if d.Kind == decisionApproveNotStarted {
				t.Errorf("approval says the member will not start: %q", d.Note)
			}
		}
		if runs, _ := h.fake.counts(); len(runs) != 1 || runs[0] != h.prdID(0) {
			t.Fatalf("starter runs = %v, want [%s] once", runs, h.prdID(0))
		}
	})

	t.Run("returns to draft cleanly", func(t *testing.T) {
		h, a := blockedOnDraftFirstMember(t)
		got, err := h.m.ReturnAutomationToDraft(a.ID, "alice", a.Version)
		if err != nil {
			t.Fatalf("return to draft: %v", err)
		}
		if got.Status != AutomationDraft || got.CurrentMemberID != "" || len(got.ActiveCursors) != 0 {
			t.Fatalf("status=%s cursor=%q cursors=%v, want draft with no cursor", got.Status, got.CurrentMemberID, got.ActiveCursors)
		}
	})
}

// inputs/OPERATOR-ANSWERS.md Q-A3: only an Automation that has started no member waits on its draft first member and starts it on approval.
func TestApprovalReleasesOnlyADraftFirstMemberOfABlockedAutomation(t *testing.T) {
	// approve goes through the API, then evaluates the coordinator's handler on this goroutine so "stays blocked" is not a race.
	approve := func(t *testing.T, h *coordHarness, a *Automation, i int) *Automation {
		t.Helper()
		t.Cleanup(h.m.lifecycleBus().Close)
		h.setStatus(i, PRDNeedsReview)
		if _, err := NewAPI(h.m).Approve(h.prdID(i), "alice", ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		h.c.onMemberApproved(a.ID, h.prdID(i))
		return h.get(a)
	}

	t.Run("a later draft member stays blocked", func(t *testing.T) {
		h := newCoordHarness(t, 2)
		h.c.Start()
		t.Cleanup(h.c.Stop)
		a := h.buildEntry("m0", []AutomationMember{{ID: "m0", PRDID: h.prdID(0), OnComplete: "m1"}, {ID: "m1", PRDID: h.prdID(1)}}, nil)
		if _, err := h.m.ActivateAutomation(a.ID, "alice", 0); err != nil {
			t.Fatal(err)
		}
		h.setStatus(1, PRDDraft)
		h.setStatus(0, PRDCompleted)
		h.event(0, PRDCompleted)
		if got := h.get(a); got.Status != AutomationBlocked || got.CurrentMemberID != "m1" {
			t.Fatalf("setup: status=%s cursor=%q, want blocked on m1", got.Status, got.CurrentMemberID)
		}
		got := approve(t, h, a, 1)
		if m := h.member(got, "m1"); got.Status != AutomationBlocked || m.StartedAt != nil {
			t.Fatalf("status=%s member=%+v, want still blocked with m1 not started", got.Status, m)
		}
	})

	t.Run("a member off the cursor changes nothing", func(t *testing.T) {
		h, a := blockedOnDraftFirstMember(t)
		got := approve(t, h, a, 1)
		if m := h.member(got, "m1"); got.Status != AutomationBlocked || got.CurrentMemberID != "m0" || m.StartedAt != nil {
			t.Fatalf("status=%s cursor=%q member=%+v, want still blocked on m0", got.Status, got.CurrentMemberID, m)
		}
	})
}

// docs/howto/automation-chains.md sections 5 and 6: a paused or budget-stopped Automation is not released by an approval.
func TestApprovalDoesNotReleaseAPausedOrBudgetStoppedAutomation(t *testing.T) {
	h, a := blockedOnDraftFirstMember(t)
	for _, tc := range []struct {
		name   string
		change func(*Automation)
		want   bool
	}{
		{"blocked on the draft member", func(*Automation) {}, true},
		{"paused", func(a *Automation) { a.Status = AutomationPaused }, false},
		{"budget episode", func(a *Automation) { a.BudgetState = &BudgetState{Action: BudgetActionBlocked} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur := h.get(a)
			tc.change(cur)
			if got := waitsOnUnstartedMember(cur, memberByPRD(cur, h.prdID(0))); got != tc.want {
				t.Fatalf("waitsOnUnstartedMember = %v, want %v", got, tc.want)
			}
		})
	}
}

// docs/howto/automation-chains.md section 10 and Q-A3: an approval that the Automation follows raises no "will not start" notice on either route.
func TestManagerApproveOfAFollowedDraftMemberRaisesNoNotStartedNotice(t *testing.T) {
	h, _ := blockedOnDraftFirstMember(t)
	t.Cleanup(h.m.lifecycleBus().Close)
	h.setStatus(0, PRDNeedsReview)
	if _, err := h.m.Approve(h.prdID(0), "alice", ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	prd, _ := h.m.store.GetPRD(h.prdID(0))
	for _, d := range prd.Decisions {
		if d.Kind == decisionApproveNotStarted {
			t.Errorf("approval says the member will not start: %q", d.Note)
		}
	}
}
