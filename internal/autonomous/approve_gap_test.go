// Pins the two approve/reconcile gates that the boot-reconcile and start
// paths each enforce: a member that started and whose PRD is back at approved
// is an errored run, and Approve starts a live member only while its
// Automation is active.

package autonomous

import (
	"strings"
	"testing"
	"time"
)

// The reconcile guard must not hide an errored run behind an earlier approve:
// a run after the approval is the member's own failed attempt, so the member
// routes as "member run errored" instead of waiting for a run.
func TestApproveGap_ReconcileGuardCountsRunAfterApprove(t *testing.T) {
	h, rs := newReconcileHarness(t, 1)
	a := h.force(h.makeAuto(nil, 1)) // m0 marked running, StartedAt set, PRD approved
	started := h.get(a).Members[0].StartedAt
	if started == nil {
		t.Fatal("fixture: member has no start time")
	}
	// Run, then an operator approval after the member's start, then the
	// member's own failed run.
	addDecision(t, h, 0, "run")
	addDecision(t, h, 0, "approve")
	addDecision(t, h, 0, "run")

	h.c.reconcile()

	got := h.get(a)
	if got.Status != AutomationBlocked || got.Members[0].Status != MemberBlocked {
		t.Fatalf("a run after the approval is the errored attempt: status=%s member=%+v", got.Status, got.Members[0])
	}
	if last := got.Decisions[len(got.Decisions)-1]; last.Kind != "blocked" || last.Note != "member run errored" {
		t.Fatalf("decision = %+v, want blocked %q", last, "member run errored")
	}
	if h.alertCount("warn|") != 1 {
		t.Fatalf("alerts = %v, want one warn", h.alerts)
	}
	if !h.hasAudit("automation_blocked") {
		t.Fatalf("audits = %v, want automation_blocked", h.audits)
	}
	if runs, _ := rs.counts(); len(runs) != 0 {
		t.Fatalf("started %v for an errored member", runs)
	}
}

// The reconcile guard must count the member's start time: an approval that
// landed before the member was started does not make a back-at-approved PRD
// a run waiting to happen.
func TestApproveGap_ReconcileGuardCountsStartTime(t *testing.T) {
	h, rs := newReconcileHarness(t, 1)
	addDecision(t, h, 0, "approve") // the operator approved before the member was started
	a := h.force(h.makeAuto(nil, 1))
	if started := h.get(a).Members[0].StartedAt; started == nil {
		t.Fatal("fixture: member has no start time")
	}

	h.c.reconcile()

	got := h.get(a)
	if got.Status != AutomationBlocked || got.Members[0].Status != MemberBlocked {
		t.Fatalf("an approval before the start is not a pending run: status=%s member=%+v", got.Status, got.Members[0])
	}
	if last := got.Decisions[len(got.Decisions)-1]; last.Kind != "blocked" || last.Note != "member run errored" {
		t.Fatalf("decision = %+v, want blocked %q", last, "member run errored")
	}
	if !h.hasAudit("automation_blocked") {
		t.Fatalf("audits = %v, want automation_blocked", h.audits)
	}
	if runs, _ := rs.counts(); len(runs) != 0 {
		t.Fatalf("started %v for an errored member", runs)
	}
}

// appendDecision records a decision on member i, in call order.
func addDecision(t *testing.T, h *coordHarness, i int, kind string) {
	t.Helper()
	p, ok := h.m.store.GetPRD(h.prds[i].ID)
	if !ok {
		t.Fatalf("prd %d missing", i)
	}
	h.m.store.WithLock(func() { p.Decisions = append(p.Decisions, Decision{At: time.Now(), Kind: kind, Actor: "operator"}) })
	if err := h.m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
}

// Approve's start gate keeps every non-active Automation refused, not only
// the paused one: a blocked, completed or cancelled Automation must not start
// its member on an approval.
func TestApproveGap_StartGateRefusesNonActiveAutomation(t *testing.T) {
	for _, status := range []AutomationStatus{AutomationBlocked, AutomationCompleted, AutomationCancelled} {
		t.Run(string(status), func(t *testing.T) {
			r := newApproveRig(t)
			p := runEndedPRD(t, r.m)
			a, _ := memberRig(t, r, p, status, true) // live member on the cursor
			out := r.approve(t, p.ID)
			r.assertNotStarted(t, p.ID)
			note, ok := approveReason(out, "approve_not_started")
			if !ok {
				t.Fatalf("no approve_not_started decision: %+v", out.Decisions)
			}
			if !strings.Contains(note, "is "+string(status)) {
				t.Fatalf("reason = %q, want the Automation named as %s", note, status)
			}
			if !r.alerted(p.ID) {
				t.Fatalf("no alert names the member; alerts: %q", r.alerts)
			}
			if cur, _ := r.m.automations.Get(a.ID); cur.Status != status {
				t.Errorf("automation = %s, want %s", cur.Status, status)
			}
		})
	}
}
