// A worker whose task waits for its input box is not a worker that never
// started: neither a restart nor the delivery wait may let it be ended.

package session

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestHeld_ARestartKeepsAWorkerWithAHeldTaskAndTypesItOnce(t *testing.T) {
	b, fake, sess := rddSetup(t, uiPane(t, "claude-nocolor-typed"), "")
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	b.SetScheduleStore(store)
	if err := b.holdInput(sess.FullID, rddTask, heldTaskSource, reasonBoxHoldsText); !errors.Is(err, ErrInputHeld) {
		t.Fatalf("not held: %v", err)
	}
	rddResume(t, b)

	// Boot adoption of the executor asks this before it keeps the worker.
	if !b.AgentStarted(sess.FullID) || !b.AgentStarted(sess.ID) {
		t.Error("a worker with a held task reads as never started: boot adoption would end it")
	}
	if !b.TaskWaitsForBox(sess.ID) {
		t.Error("the held task is not reported as waiting")
	}
	if n := rddTyped(fake); n != 0 {
		t.Fatalf("task typed %d times over the unsent text", n)
	}
	tdrSetPane(fake, sess.TmuxSession, uiPane(t, "claude-nocolor-empty"))
	b.processScheduledItems(t.Context())
	b.processScheduledItems(t.Context())
	if n := rddTyped(fake); n != 1 {
		t.Fatalf("task typed %d times once the box was free, want 1", n)
	}
	if b.TaskWaitsForBox(sess.ID) || !b.AgentStarted(sess.FullID) {
		t.Error("after typing: want no wait left and the worker started")
	}
	if cur, _ := b.GetSession(sess.FullID); cur.State.IsTerminal() {
		t.Fatalf("session ended: state %s", cur.State)
	}
}

// The task is held only after the last delivery attempt, which is later than
// the executor's start bound, so the wait before it counts too.
func TestHeld_TheDeliveryWaitOnABusyBoxIsReportedBeforeTheHold(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-typed")
	tdrInstallFakeClock(t, r.mgr, time.Now())
	clockSleep := r.mgr.sleepFn
	var during []bool
	r.mgr.sleepFn = func(d time.Duration) {
		during = append(during, r.mgr.TaskWaitsForBox(r.sess.ID))
		clockSleep(d)
	}
	if !r.mgr.ClaimTaskDelivery(r.sess.FullID) {
		t.Fatal("claim lost")
	}
	if err := r.mgr.DeliverOneShotTask(r.sess.FullID, tdTask, 2, 3*time.Second, time.Second); !errors.Is(err, ErrInputHeld) {
		t.Fatalf("task not held: %v", err)
	}
	if len(during) < 3 || !during[len(during)-1] || !during[len(during)/2] {
		t.Errorf("waiting reported during the delivery wait: %v", during)
	}
	r.store.CancelBySession(r.sess.FullID)
	if r.mgr.TaskWaitsForBox(r.sess.ID) {
		t.Error("still reported as waiting after the held task was cancelled")
	}
}

// A screen with no box (a dialog) is not a box in use: the start bound keeps
// judging such a worker.
func TestHeld_AScreenWithNoBoxIsNotAWaitForTheBox(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-bang-mode")
	tdrSetPane(r.fake, r.sess.TmuxSession, "made-up output, no box")
	tdrInstallFakeClock(t, r.mgr, time.Now())
	clockSleep := r.mgr.sleepFn
	waited := false
	r.mgr.sleepFn = func(d time.Duration) {
		waited = waited || r.mgr.TaskWaitsForBox(r.sess.ID)
		clockSleep(d)
	}
	r.mgr.ClaimTaskDelivery(r.sess.FullID)
	_ = r.mgr.DeliverOneShotTask(r.sess.FullID, tdTask, 1, 3*time.Second, time.Second)
	if waited {
		t.Error("a missing box reads as a wait for the box")
	}
}

// A reminder or a typed request asks first whether it could be typed. A box in
// use must answer no, or each pass saves a send and takes it back.
func TestHeld_RequestReadinessSeesABoxInUse(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-typed")
	r.mgr.paneProcsFn = func(string) (int, string, []paneProc, bool) { return guardShellPID, guardTTY, paneAgent, true }
	for name, can := range map[string]func(string) error{"reminder": r.mgr.CanTypeRequestNotice, "request": r.mgr.CanTypeRequest} {
		if err := can(r.sess.FullID); !errors.Is(err, ErrNothingTyped) {
			t.Errorf("%s over unsent text: readiness %v", name, err)
		}
	}
	r.show(t, "claude-nocolor-empty")
	for name, can := range map[string]func(string) error{"reminder": r.mgr.CanTypeRequestNotice, "request": r.mgr.CanTypeRequest} {
		if err := can(r.sess.FullID); err != nil {
			t.Errorf("%s on a free box: %v", name, err)
		}
	}
}
