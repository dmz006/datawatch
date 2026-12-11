package main

import (
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
)

// The screen is judged here, in the daemon, so the engine never receives its text.
type sessionStartCheck struct {
	sessionID string
	capture   func(sessionID string) (string, error)
	tracker   *autonomouspkg.StartTracker
}

func (d *daemonSessions) startCheck(sessionID string, limit time.Duration, launchedAt, lastLife time.Time) autonomouspkg.StartCheck {
	return &sessionStartCheck{
		sessionID: sessionID,
		capture:   d.mgr.CapturePaneVisible,
		tracker:   autonomouspkg.NewAdoptedStartTracker(limit, launchedAt, lastLife),
	}
}

func (c *sessionStartCheck) Observe(now time.Time, state string) (autonomouspkg.SessionStartObservation, bool) {
	in := autonomouspkg.StartInput{Now: now, State: state}
	if state == string(session.StateWaitingInput) {
		pane, err := c.capture(c.sessionID)
		if err != nil || pane == "" {
			// No evidence either way this tick; the window keeps running.
			return autonomouspkg.SessionStartObservation{}, false
		}
		in.Pane = pane
	}
	return c.tracker.Observe(in), true
}

func (c *sessionStartCheck) FailureTail() []string { return c.tracker.FailureTail() }
