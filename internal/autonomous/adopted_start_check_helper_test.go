package autonomous

import (
	"context"
	"errors"
	"testing"
	"time"
)

type paneStartCheck struct {
	sessionID string
	pane      func(sessionID string) (string, error)
	tracker   *StartTracker
}

// paneCheck stands in for the daemon's check, so these tests can give the wait a screen;
// the real glue it copies is covered by TestStartCheckJudgesTheScreen in cmd/datawatch/session_start_check_test.go.
func paneCheck(pane func(sessionID string) (string, error)) NewStartCheckFn {
	return func(sessionID string, limit time.Duration, launchedAt, lastLife time.Time) StartCheck {
		return &paneStartCheck{sessionID: sessionID, pane: pane, tracker: NewAdoptedStartTracker(limit, launchedAt, lastLife)}
	}
}

func (c *paneStartCheck) Observe(now time.Time, state string) (SessionStartObservation, bool) {
	in := StartInput{Now: now, State: state}
	if state == sessionStateWaitingInput {
		pane, err := c.pane(c.sessionID)
		if err != nil || pane == "" {
			return SessionStartObservation{}, false
		}
		in.Pane = pane
	}
	return c.tracker.Observe(in), true
}

func (c *paneStartCheck) FailureTail() []string { return c.tracker.FailureTail() }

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
