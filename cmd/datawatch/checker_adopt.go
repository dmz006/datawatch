// Reuse of a checker session (AI verifier or guardrail judge) found by name.
// After a restart it is reused only if its agent started: a session the daemon
// was killed in the middle of starting is a bare shell that checks nothing.

package main

import (
	"fmt"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
)

// checkerLookup backs verifierLiveSession and judgeLiveSession. daemonUp is
// when this daemon started wiring.
func checkerLookup(mgr *session.Manager, daemonUp time.Time) func(sessionName string) string {
	return func(sessionName string) string {
		return reusableChecker(mgr.ListSessions(), sessionName, daemonUp,
			func(id string) bool { return sessionRunning(mgr, id) },
			autonomous.StableAgentStarted(mgr.AgentStarted),
			func(id string) {
				if err := endVerifierSession(mgr, id, "left by a daemon restart and its agent never started: a new checker is started"); err != nil {
					fmt.Printf("[%s] end session %s whose agent never started: %v\n", sessionName, id, err)
				}
			})
	}
}

// reusableChecker returns the newest unfinished session named exactly name
// that may be reused, or "". A session created before daemonUp is reusable
// only if its agent started; one that did not is ended. A session this daemon
// created may still be starting and is reused as it is.
func reusableChecker(sessions []*session.Session, name string, daemonUp time.Time, running, started func(id string) bool, end func(id string)) string {
	var bestID string
	var bestAt time.Time
	for _, s := range sessions {
		if s.Name != name || !running(s.FullID) {
			continue
		}
		if s.CreatedAt.Before(daemonUp) && !started(s.FullID) {
			end(s.FullID)
			continue
		}
		if bestID == "" || s.CreatedAt.After(bestAt) {
			bestID, bestAt = s.FullID, s.CreatedAt
		}
	}
	return bestID
}
