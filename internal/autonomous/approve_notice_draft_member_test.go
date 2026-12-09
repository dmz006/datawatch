package autonomous

import (
	"strings"
	"testing"
	"time"
)

// docs/howto/automation-chains.md section 10 and inputs/OPERATOR-ANSWERS.md Q-A3: an Automation blocked on a draft first member starts it once approved, so the approval notice must not say it will not.
func TestApprovingADraftFirstMemberDoesNotSayTheAutomationWillNotStartIt(t *testing.T) {
	blockedOnDraft := func(t *testing.T) (*approveRig, *Automation, *PRD) {
		t.Helper()
		r := newApproveRig(t)
		p := plannedPRD(t, r.m, "a")
		r.m.Store().WithLock(func() { p.Status = PRDDraft })
		if err := r.m.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		a, err := r.m.CreateAutomation(AutomationInput{Name: "c", Members: []AutomationMember{{ID: "m0", PRDID: p.ID}}}, "operator")
		if err != nil {
			t.Fatal(err)
		}
		c := NewCoordinator(r.m, r.api)
		c.Start()
		t.Cleanup(c.Stop)
		c.SetReady()
		got, err := r.m.ActivateAutomation(a.ID, "operator", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != AutomationBlocked || got.CurrentMemberID != "m0" {
			t.Fatalf("setup: status=%s cursor=%q, want blocked on m0", got.Status, got.CurrentMemberID)
		}
		r.m.Store().WithLock(func() { p.Status = PRDNeedsReview })
		if err := r.m.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return r, got, p
	}

	t.Run("the Automation starts it and the notice does not deny that", func(t *testing.T) {
		r, a, p := blockedOnDraft(t)
		if _, err := r.api.Approve(p.ID, "operator", ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if got, _ := r.m.automations.Get(a.ID); got.Status != AutomationBlocked && !memberUnstarted(&got.Members[0]) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		r.api.execWG.Wait()
		got, _ := r.m.automations.Get(a.ID)
		if got.Status == AutomationBlocked {
			t.Fatalf("automation still blocked; decisions %+v", got.Decisions)
		}
		if m := got.Members[0]; memberUnstarted(&m) || m.StartedAt == nil {
			t.Errorf("first member = %+v, want started", m)
		}
		cur, _ := r.m.Store().SnapshotPRD(p.ID)
		for _, d := range cur.Decisions {
			if strings.Contains(d.Note, "will not start it") {
				t.Errorf("decision %s says %q for a member the Automation starts", d.Kind, d.Note)
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, al := range r.alerts {
			if strings.Contains(al, "will not start it") {
				t.Errorf("alert %q says the Automation will not start a member it starts", al)
			}
		}
	})
	t.Run("a blocked Automation that is not waiting on the member keeps the old notice", func(t *testing.T) {
		r, a, p := blockedOnDraft(t)
		// A refusal that is not a draft member is not followed by an approval.
		if _, err := r.m.automations.Update(a.ID, 0, func(cur *Automation) error {
			cur.Decisions = append(cur.Decisions, Decision{At: time.Now(), Kind: "blocked", Actor: "automation", Note: "next member " + p.ID + " is cancelled"})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.api.Approve(p.ID, "operator", ""); err != nil {
			t.Fatalf("approve: %v", err)
		}
		notes := notStartedRecords(r, p.ID)
		if len(notes) != 1 || !strings.Contains(notes[0], "the Automation is blocked and will not start it") {
			t.Errorf("approve_not_started records = %q, want the blocked-and-will-not-start notice", notes)
		}
	})
}
