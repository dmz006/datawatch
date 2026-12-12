package autonomous

import (
	"strings"
	"testing"
)

// docs/howto/automation-chains.md section 10: only a draft entry qualifies; the refusal of any other must not claim it started.
func TestReturnToDraftRefusalDoesNotClaimAStartThatNeverHappened(t *testing.T) {
	for name, a := range map[string]*Automation{
		"cursor":         {ID: "a1", CurrentMemberID: "m0"},
		"active cursors": {ID: "a1", ActiveCursors: []string{"m0"}},
	} {
		err := checkReturnable(a)
		if err == nil || strings.Contains(err.Error(), "so it was started") || !strings.Contains(err.Error(), "not waiting on a draft member") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// docs/howto/automation-chains.md section 10: the 409 names the reason; an entry still in review never started.
func TestReturnToDraftRefusalOfAnEntryInReview(t *testing.T) {
	h := newCoordHarness(t, 2)
	h.c.Start()
	t.Cleanup(h.c.Stop)
	h.setStatus(0, PRDNeedsReview)
	a := h.buildEntry("m0", []AutomationMember{{ID: "m0", PRDID: h.prdID(0), OnComplete: "m1"}, {ID: "m1", PRDID: h.prdID(1)}}, nil)
	b, err := h.m.ActivateAutomation(a.ID, "alice", 0)
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != AutomationBlocked || b.CurrentMemberID != "m0" || h.member(b, "m0").StartedAt != nil {
		t.Fatalf("setup: status=%s cursor=%q, want blocked on an unstarted m0", b.Status, b.CurrentMemberID)
	}
	_, err = h.m.ReturnAutomationToDraft(b.ID, "alice", b.Version)
	wantRefusal(t, err, "entry in review", "cursor on member m0", "not waiting on a draft member")
	if strings.Contains(err.Error(), "was started") {
		t.Fatalf("claims a start: %v", err)
	}
}
