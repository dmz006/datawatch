package autonomous

import (
	"context"
	"fmt"
	"time"

	"github.com/dmz006/datawatch/internal/sessionfacts"
)

// adoptedWaitPollInterval is how often WaitAdopted re-reads the session when
// no Pause hook is wired.
const adoptedWaitPollInterval = 3 * time.Second

// AdoptedWaitPorts are the reads and actions WaitAdopted uses. The daemon
// supplies them from its session adapter; tests supply fakes and a fake clock.
type AdoptedWaitPorts struct {
	NudgeAfter time.Duration // idle window before the one completion nudge
	StallAfter time.Duration // silence window after the nudge before a stall

	// Facts reads the session's handle and facts. ok=false: the session is gone.
	Facts func(sessionID string) (h sessionfacts.Handle, f sessionfacts.Facts, ok bool)
	// Nudge returns the idle-nudge hooks for the session.
	Nudge func(sessionID string) WorkerNudgeHooks

	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// Pause blocks between polls and returns ctx.Err() when the context ends
	// first; nil waits adoptedWaitPollInterval.
	Pause func(ctx context.Context) error
}

// WaitAdopted blocks until an adopted worker finishes. It polls the session,
// returns nil when it completes, and returns an error when it fails or is
// killed. While the worker is idle it runs the same nudge decision as a fresh
// worker (StepWorkerNudge), seeded from w.NudgedAt. A stall returns an error
// wrapping ErrWorkerStalled. Output after the nudge ends nudge tracking but not
// the wait: the worker is still running until it completes.
func WaitAdopted(ctx context.Context, w AdoptedWait, p AdoptedWaitPorts) error {
	now := p.Now
	if now == nil {
		now = time.Now
	}
	pause := p.Pause
	if pause == nil {
		pause = func(ctx context.Context) error {
			tick := time.NewTimer(adoptedWaitPollInterval)
			defer tick.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
				return nil
			}
		}
	}
	tr := NewWorkerNudgeTracker(p.NudgeAfter, p.StallAfter)
	tr.SeedNudgedAt(w.NudgedAt)
	label := w.PRDID + "/" + w.TaskID
	// finish closes nudge tracking when the wait ends on completion.
	finish := func() {
		if tr.Nudged() {
			CloseNudgeWait(tr, p.Nudge(w.SessionID), w.SessionID, label)
		}
	}
	for {
		h, facts, ok := p.Facts(w.SessionID)
		if !ok {
			return fmt.Errorf("adopted session %s no longer exists", w.SessionID)
		}
		switch verdict, _ := sessionfacts.Done(facts, now()); verdict {
		case sessionfacts.EndedWell:
			finish()
			return nil
		case sessionfacts.EndedBadly:
			// Alive is read before the state word: an end in between has no lost reason until the next read.
			if facts.Alive.Alive {
				if err := pause(ctx); err != nil {
					return err
				}
				continue
			}
			if facts.State.Lost.Reason != nil {
				return facts.State.Lost.Reason
			}
			return fmt.Errorf("adopted session %s ended %s", w.SessionID, facts.State.Word)
		}
		if w.decision.hold() {
			// The worker waits for the operator: no nudge and no stall, and the
			// idle clock starts again once the decision is delivered.
			if tr.Nudged() {
				closeNudgeForQuestion(tr, p.Nudge(w.SessionID), w.SessionID, label)
			}
			tr = NewWorkerNudgeTracker(p.NudgeAfter, p.StallAfter)
		} else if err := StepWorkerNudge(tr, now(), h.BackendFamily, w.SessionID, label, p.Nudge(w.SessionID)); err != nil {
			return err
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
}
