// The approval notice promises a start only when the Automation can still make
// it. Every state here is reached through ActivateAutomation and the control
// operations, never by writing an Automation record, and is then driven until
// the promised start happens or every way to it is refused.

package autonomous

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

const (
	promiseText   = "the Automation starts it when it releases this member"
	wontStartText = "the Automation is blocked and will not start it"
)

type releaseRig struct {
	*approveRig
	c    *Coordinator
	gate chan struct{} // when set, sessions wait for it to close
}

func newReleaseRig(t *testing.T) *releaseRig {
	t.Helper()
	r := &releaseRig{approveRig: newApproveRig(t)}
	spawn := r.api.spawnFn
	r.api.spawnFn = func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		r.mu.Lock()
		gate := r.gate
		r.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
			}
		}
		return spawn(ctx, req)
	}
	r.c = NewCoordinator(r.m, r.api)
	r.c.Start()
	t.Cleanup(r.c.Stop)
	r.c.SetReady()
	return r
}

// approvedPRD is a never-run Automaton that an Automation can start.
func (r *releaseRig) approvedPRD(t *testing.T) *PRD {
	t.Helper()
	p := plannedPRD(t, r.m, "first")
	r.setStatus(t, p.ID, PRDApproved)
	return p
}

func (r *releaseRig) setStatus(t *testing.T, id string, s PRDStatus) {
	t.Helper()
	p, _ := r.m.Store().GetPRD(id)
	r.m.Store().WithLock(func() { p.Status = s })
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
}

func (r *releaseRig) activate(t *testing.T, policy *BudgetPolicy, members ...AutomationMember) string {
	t.Helper()
	a, err := r.m.CreateAutomation(AutomationInput{Name: "c", Members: members, BudgetPolicy: policy}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.ActivateAutomation(a.ID, "operator", 0); err != nil {
		t.Fatalf("ActivateAutomation: %v", err)
	}
	r.api.execWG.Wait()
	return a.ID
}

func (r *releaseRig) automation(t *testing.T, id string) *Automation {
	t.Helper()
	a, ok := r.m.automations.Get(id)
	if !ok {
		t.Fatalf("automation %s is gone", id)
	}
	return a
}

// waitCursor waits until the Automation has status and its cursor is on member.
func (r *releaseRig) waitCursor(t *testing.T, autoID string, status AutomationStatus, member string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		a := r.automation(t, autoID)
		if a.Status == status && isLiveCursor(a, member) {
			r.api.execWG.Wait()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("automation = %s, cursor on %s = %v; want %s; decisions %+v", a.Status, member, isLiveCursor(a, member), status, a.Decisions)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// approveBy approves through one route and requires nothing to start, then
// returns the one record of that.
func (r *releaseRig) approveBy(t *testing.T, route, id string) string {
	t.Helper()
	before := r.spawned.Load()
	if err := approveRoutes[route](r.approveRig, id); err != nil {
		t.Fatalf("approve: %v", err)
	}
	r.api.execWG.Wait()
	if n := r.spawned.Load(); n != before {
		t.Fatalf("approval spawned %d sessions, want 0", n-before)
	}
	notes := notStartedRecords(r.approveRig, id)
	if len(notes) != 1 {
		t.Fatalf("approve_not_started records = %q, want one", notes)
	}
	return notes[0]
}

func (r *releaseRig) assertPromise(t *testing.T, id, note string) {
	t.Helper()
	if !strings.HasSuffix(note, promiseText) {
		t.Errorf("record = %q, want it to promise the start", note)
	}
	if !r.alerted("Automaton " + id + ": " + note) {
		t.Errorf("no alert carries the record; alerts: %q", r.alerts)
	}
}

func (r *releaseRig) assertWontStart(t *testing.T, id, note string) {
	t.Helper()
	if !strings.HasSuffix(note, wontStartText) || strings.Contains(note, "run the Automaton") || strings.Contains(note, promiseText) {
		t.Errorf("record = %q, want only that the blocked Automation will not start it", note)
	}
	if !r.alerted("Automaton " + id + ": " + note) {
		t.Errorf("no alert carries the record; alerts: %q", r.alerts)
	}
}

// assertStarts waits for the member's run, which only the Automation can have
// started, and for the Automation to complete on it.
func (r *releaseRig) assertStarts(t *testing.T, autoID, id string, before int32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	// The completion alert comes after the coordinator's last record write.
	for !r.alerted("Automation completed") || r.automation(t, autoID).Status != AutomationCompleted {
		if time.Now().After(deadline) {
			t.Fatalf("promised start did not happen: automation %+v", r.automation(t, autoID))
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.api.execWG.Wait()
	p, _ := r.m.Store().SnapshotPRD(id)
	if r.spawned.Load() <= before || p.Status != PRDCompleted {
		t.Fatalf("promised start did not happen: spawned %d (before %d), status %s", r.spawned.Load(), before, p.Status)
	}
}

// assertNeverStarts tries every way the Automation has to start a member.
func (r *releaseRig) assertNeverStarts(t *testing.T, autoID, id string, before int32) {
	t.Helper()
	version := func() int64 { return r.automation(t, autoID).Version }
	if _, err := r.m.ResumeAutomation(autoID, "operator", version()); err == nil {
		t.Error("resume was accepted")
	}
	if _, err := r.m.ActivateAutomation(autoID, "operator", version()); err == nil {
		t.Error("activate was accepted")
	}
	if _, err := r.m.ReturnAutomationToDraft(autoID, "operator", version()); err == nil {
		t.Error("return to draft was accepted")
	}
	if _, err := r.m.SkipMember(autoID, "", "", "operator", version()); err == nil {
		t.Error("skip was accepted")
	}
	r.c.checkBudget()
	r.c.reconcile()
	r.api.execWG.Wait()
	if a := r.automation(t, autoID); a.Status != AutomationBlocked {
		t.Errorf("automation = %s, want still blocked", a.Status)
	}
	r.assertNotStartedSince(t, id, before)
}

func (r *releaseRig) assertNotStartedSince(t *testing.T, id string, before int32) {
	t.Helper()
	if p, _ := r.m.Store().SnapshotPRD(id); p.Status != PRDApproved || r.spawned.Load() != before {
		t.Errorf("status = %s, spawned %d (before %d), want approved and no start", p.Status, r.spawned.Load(), before)
	}
}

func (r *releaseRig) resume(t *testing.T, autoID string) {
	t.Helper()
	if _, err := r.m.ResumeAutomation(autoID, "operator", r.automation(t, autoID).Version); err != nil {
		t.Fatalf("ResumeAutomation: %v", err)
	}
}

// forEachApproval runs fn for both approval routes, on a plan that never ran
// and on one that did.
func forEachApproval(t *testing.T, fn func(t *testing.T, r *releaseRig, p *PRD, route string)) {
	for route := range approveRoutes {
		for plan, ran := range map[string]bool{"never ran": false, "ran before": true} {
			t.Run(route+", plan "+plan, func(t *testing.T) {
				r := newReleaseRig(t)
				var p *PRD
				if ran {
					p = runEndedPRD(t, r.m)
				} else {
					p = plannedPRD(t, r.m, "a")
				}
				fn(t, r, p, route)
			})
		}
	}
}

// The normal case: the Automation reaches a member that needs approval and
// blocks. Nothing can release it.
func TestApproveReleaseBlockedAtEntry(t *testing.T) {
	forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
		autoID := r.activate(t, nil, AutomationMember{ID: "m1", PRDID: p.ID})
		r.waitCursor(t, autoID, AutomationBlocked, "m1")
		before := r.spawned.Load()
		r.assertWontStart(t, p.ID, r.approveBy(t, route, p.ID))
		r.assertNeverStarts(t, autoID, p.ID, before)
	})
}

func TestApproveReleaseBlockedMidChain(t *testing.T) {
	forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
		first := r.approvedPRD(t)
		autoID := r.activate(t, nil,
			AutomationMember{ID: "m0", PRDID: first.ID, OnComplete: "m1"}, AutomationMember{ID: "m1", PRDID: p.ID})
		r.waitCursor(t, autoID, AutomationBlocked, "m1")
		before := r.spawned.Load()
		r.assertWontStart(t, p.ID, r.approveBy(t, route, p.ID))
		r.assertNeverStarts(t, autoID, p.ID, before)
	})
}

// pausedOnSecond pauses the Automation while its first member runs, so the
// cursor reaches p without a start.
func (r *releaseRig) pausedOnSecond(t *testing.T, p *PRD) string {
	t.Helper()
	first := r.approvedPRD(t)
	gate := make(chan struct{})
	r.mu.Lock()
	r.gate = gate
	r.mu.Unlock()
	a, err := r.m.CreateAutomation(AutomationInput{Name: "c", Members: []AutomationMember{
		{ID: "m0", PRDID: first.ID, OnComplete: "m1"}, {ID: "m1", PRDID: p.ID}}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.ActivateAutomation(a.ID, "operator", 0); err != nil {
		t.Fatalf("ActivateAutomation: %v", err)
	}
	if _, err := r.m.PauseAutomation(a.ID, "operator", r.automation(t, a.ID).Version); err != nil {
		t.Fatalf("PauseAutomation: %v", err)
	}
	r.mu.Lock()
	r.gate = nil
	r.mu.Unlock()
	close(gate)
	r.waitCursor(t, a.ID, AutomationPaused, "m1")
	return a.ID
}

func TestApproveReleasePaused(t *testing.T) {
	forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
		autoID := r.pausedOnSecond(t, p)
		r.assertPromise(t, p.ID, r.approveBy(t, route, p.ID))
		before := r.spawned.Load()
		r.resume(t, autoID)
		r.assertStarts(t, autoID, p.ID, before)
	})
}

// Resuming a pause before the approval blocks the Automation for good.
func TestApproveReleaseResumedBeforeApproval(t *testing.T) {
	forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
		autoID := r.pausedOnSecond(t, p)
		r.resume(t, autoID)
		r.waitCursor(t, autoID, AutomationBlocked, "m1")
		before := r.spawned.Load()
		r.assertWontStart(t, p.ID, r.approveBy(t, route, p.ID))
		r.assertNeverStarts(t, autoID, p.ID, before)
	})
}

// wireBudget gates on a fixed spend of $20.
func (r *releaseRig) wireBudget() {
	b := NewAutomationBudget(r.m, nil)
	b.Spend = func(*Automation, *AutomationMember, time.Time, string) float64 { return 20 }
	b.Resets = b.ResetFor
	r.m.SetAutomationBudget(b)
}

func (r *releaseRig) raiseBudget(t *testing.T, autoID string, p BudgetPolicy) {
	t.Helper()
	if _, err := r.m.SetAutomationBudgetPolicy(autoID, BudgetSetRequest{
		CeilingType: p.CeilingType, CeilingValue: 1000, Window: p.Window, OnBreach: p.OnBreach,
	}, "operator", r.automation(t, autoID).Version); err != nil {
		t.Fatalf("raise the budget: %v", err)
	}
}

// A budget stop is resumable: the resume is refused while still over budget and
// starts the approved member once the ceiling is raised.
func TestApproveReleaseBudgetStop(t *testing.T) {
	for name, c := range map[string]struct {
		window, onBreach string
		want             AutomationStatus
	}{
		"blocked": {"automation", "block", AutomationBlocked},
		"paused":  {"day", "pause", AutomationPaused},
	} {
		t.Run(name, func(t *testing.T) {
			forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
				r.wireBudget()
				policy := BudgetPolicy{CeilingType: "dollar", CeilingValue: 10, Window: c.window, OnBreach: c.onBreach}
				autoID := r.activate(t, &policy, AutomationMember{ID: "m1", PRDID: p.ID})
				r.waitCursor(t, autoID, c.want, "m1")
				r.assertPromise(t, p.ID, r.approveBy(t, route, p.ID))
				before := r.spawned.Load()
				if _, err := r.m.ResumeAutomation(autoID, "operator", r.automation(t, autoID).Version); err == nil {
					t.Fatal("resume was accepted while still over budget")
				}
				r.assertNotStartedSince(t, p.ID, before)
				r.raiseBudget(t, autoID, policy)
				r.resume(t, autoID)
				r.assertStarts(t, autoID, p.ID, before)
			})
		})
	}
}

// An active Automation that holds the member back (even pacing here) starts
// it by itself on a later tick.
func TestApproveReleaseActiveBudgetHold(t *testing.T) {
	forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
		b := NewAutomationBudget(r.m, nil)
		b.Spend = func(*Automation, *AutomationMember, time.Time, string) float64 { return 20 }
		var hour atomic.Int32 // the clock: early in the day, then late
		b.Clock = func() time.Time { return time.Date(2026, 3, 10, int(hour.Load()), 30, 0, 0, time.Local) }
		r.m.SetAutomationBudget(b)
		policy := BudgetPolicy{CeilingType: "dollar", CeilingValue: 100, Window: "day", Pacing: "even"}
		autoID := r.activate(t, &policy, AutomationMember{ID: "m1", PRDID: p.ID})
		r.waitCursor(t, autoID, AutomationActive, "m1")
		r.assertPromise(t, p.ID, r.approveBy(t, route, p.ID))
		before := r.spawned.Load()
		hour.Store(23)
		r.c.checkBudget()
		r.assertStarts(t, autoID, p.ID, before)
	})
}

// An Automation blocked on a pending item that now has its Automaton attached
// is resumable, whether the attach tried the resume itself or not.
func TestApproveReleasePendingItemHold(t *testing.T) {
	for name, autoResume := range map[string]bool{"auto-resume on": true, "auto-resume off": false} {
		t.Run(name, func(t *testing.T) {
			forEachApproval(t, func(t *testing.T, r *releaseRig, p *PRD, route string) {
				r.m.mu.Lock()
				r.m.cfg.Automation.PendingItemAutoResume = &autoResume
				r.m.mu.Unlock()
				item, err := r.m.CreatePendingItem("later work", "ref", "operator")
				if err != nil {
					t.Fatal(err)
				}
				autoID := r.activate(t, nil, AutomationMember{ID: "m1", Kind: MemberKindPending, PendingItemID: item.ID})
				r.waitCursor(t, autoID, AutomationBlocked, "m1")
				if _, err := r.m.AttachPendingItem(item.ID, p.ID, "operator"); err != nil {
					t.Fatalf("AttachPendingItem: %v", err)
				}
				r.waitCursor(t, autoID, AutomationBlocked, "m1")
				r.assertPromise(t, p.ID, r.approveBy(t, route, p.ID))
				before := r.spawned.Load()
				r.resume(t, autoID)
				r.assertStarts(t, autoID, p.ID, before)
			})
		})
	}
}

// A start the Automation tried and was refused blocks it for good.
func TestApproveReleaseBlockedByRefusedStart(t *testing.T) {
	r := newReleaseRig(t)
	p := runEndedPRD(t, r.m)
	r.setStatus(t, p.ID, PRDApproved)
	ps := pausedManager(t, r.m)
	if _, err := ps.Pause(pause.ScopeProject, p.ProjectDir, "freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	autoID := r.activate(t, nil, AutomationMember{ID: "m1", PRDID: p.ID})
	if a := r.automation(t, autoID); a.Status != AutomationBlocked || !memberUnstarted(&a.Members[0]) {
		t.Fatalf("automation = %+v; want blocked with the member not started", a)
	}
	r.setStatus(t, p.ID, PRDNeedsReview)
	before := r.spawned.Load()
	r.assertWontStart(t, p.ID, r.approveBy(t, "approve command", p.ID))
	r.assertNeverStarts(t, autoID, p.ID, before)
}

// The held answer's own text must not send the operator to Run when the
// Automation is blocked.
func TestApproveReleaseHeldAnswerTextOnBlockedMember(t *testing.T) {
	for name, member := range map[string]bool{"blocked member": true, "standalone": false} {
		t.Run(name, func(t *testing.T) {
			h := newAnswerHarness(t, 1)
			h.revisionsAsked(0, "too thin")
			id := h.prds[0].ID
			if member {
				api := NewAPI(h.m)
				drainOnCleanup(t, h.m, api)
				c := NewCoordinator(h.m, api)
				c.Start()
				t.Cleanup(c.Stop)
				c.SetReady()
				a, err := h.m.CreateAutomation(AutomationInput{Name: "c", Members: []AutomationMember{{ID: "m1", PRDID: id}}}, "operator")
				if err != nil {
					t.Fatal(err)
				}
				got, err := h.m.ActivateAutomation(a.ID, "operator", 0)
				if err != nil || got.Status != AutomationBlocked {
					t.Fatalf("ActivateAutomation = %+v, %v; want blocked", got, err)
				}
			}
			h.setMode("on")
			h.c.heldQuestionPass()
			q, an := h.answerHeld(t, h.oneHeld(t, HeldOptionResume).ID, HeldOptionResume, "")
			h.heldAnswerOutcome(t, q, an, heldResultApplied)
			detail := h.heldAnswerDetail(t, q, an)
			if got := strings.Contains(detail, "run the Automaton"); got == member {
				t.Errorf("mentions Run = %v, member = %v; text %q", got, member, detail)
			}
			if member && !strings.Contains(detail, "its Automation is blocked") {
				t.Errorf("answer text = %q, want it to say the Automation is blocked", detail)
			}
		})
	}
}
