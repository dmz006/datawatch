package autonomous

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Stand-in: the test's screen, not the daemon's pane capture, which TestStartCheckJudgesTheScreen runs on a fake tmux.
// Later real run: the live check of an adopted worker after a daemon restart, still pending.
func paneCheck(pane func(sessionID string) (string, error)) NewStartCheckFn {
	return func(sessionID string, limit time.Duration, launchedAt, lastLife time.Time) StartCheck {
		return NewScreenStartCheck(sessionID, pane, limit, launchedAt, lastLife)
	}
}

type noEvidenceCheck struct{ ticks int }

// The observation reads as past the limit, so only the judged flag can stop the wait acting on it.
func (c *noEvidenceCheck) Observe(time.Time, string) (SessionStartObservation, bool) {
	c.ticks++
	return SessionStartObservation{State: sessionStateWaitingInput, Limit: time.Second, WaitingFor: time.Hour}, false
}

func (c *noEvidenceCheck) FailureTail() []string { return nil }

// docs/howto/autonomous-recovery.md, "Only silence longer than the bound ends a session":
// a tick that saw nothing is not silence.
func TestAdoptedStartTickWithoutEvidenceEndsNothing(t *testing.T) {
	check := &noEvidenceCheck{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	probes := 0
	var killed []string
	sc := &adoptedStartWatch{
		newCheck: func(string, time.Duration, time.Time, time.Time) StartCheck { return check },
		stateFn: func(string) string {
			probes++
			if probes == 5 {
				cancel()
			}
			return sessionStateWaitingInput
		},
		killFn:   func(id, _, _ string) error { killed = append(killed, id); return nil },
		limit:    adoptedTestLimit,
		interval: time.Millisecond,
	}
	err := waitForAdoptedSession(ctx, blockUntilCancelled, nil, AdoptedWait{SessionID: "sess-none"}, sc)
	if !errors.Is(err, context.Canceled) || len(killed) != 0 || check.ticks == 0 {
		t.Fatalf("err=%v killed=%v ticks=%d", err, killed, check.ticks)
	}
}
