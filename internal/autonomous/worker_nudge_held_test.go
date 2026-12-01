package autonomous

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// A nudge that could not be typed because the input box is in use is not a
// nudge: it is not recorded, no stall follows from it, and it is sent later.
func TestStepWorkerNudge_ANudgeThatCannotBeTypedIsNotCounted(t *testing.T) {
	w := &fakeNudgeWorker{obs: nudgeObs(time.Hour), delivered: true, task: "build the thing"}
	tr := NewWorkerNudgeTracker(nudgeTestWindow, nudgeTestStall)
	inUse := true
	hooks := w.hooks()
	send := hooks.SendInput
	hooks.SendInput = func(text, source string) error {
		if inUse {
			return &session.HeldInputError{Reason: "the input box holds unsent text"}
		}
		return send(text, source)
	}
	step := func(at time.Time) {
		t.Helper()
		if err := StepWorkerNudge(tr, at, WorkerNudgeFamily, "sess", "prd/task", hooks); err != nil {
			t.Fatalf("step at %s: %v", at, err)
		}
	}
	step(nudgeT0)
	step(nudgeT0.Add(nudgeTestWindow))
	step(nudgeT0.Add(nudgeTestWindow + 10*nudgeTestStall))
	if len(w.recorded) != 0 || len(w.ended) != 0 || tr.Nudged() {
		t.Fatalf("recorded=%d ended=%d nudged=%v, want nothing: the session and its typed text stay", len(w.recorded), len(w.ended), tr.Nudged())
	}
	inUse = false
	step(nudgeT0.Add(nudgeTestWindow + 11*nudgeTestStall))
	if len(w.sent) != 1 || len(w.recorded) != 1 {
		t.Fatalf("sent=%d recorded=%d, want the nudge once the box is free", len(w.sent), len(w.recorded))
	}
}
