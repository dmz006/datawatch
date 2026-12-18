// A run that needs proof and has no terminal at daemon start is saved as lost to
// the restart, so the Automaton that owns it pauses instead of failing.

package session

import (
	"strings"
	"testing"
)

func TestProofRunWithNoTerminalAtStartIsLostInRestart(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  closedRun
	}{
		{"one-time shell, no result", closedRun{"shell", true, "one\r\ntwo\r\n", StateFailed}},
		{"pi, no result", closedRun{"pi", false, "working\r\n", StateFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, tc.run, StateRunning)
			ends := 0
			mgr.SetOnSessionEnd(func(*Session) { ends++ })
			n := watchNotices(t, mgr)

			closedRoutes()["resume at start"](mgr)
			closedRoutes()["resume at start"](mgr)
			mgr.ReportBootEnded()
			mgr.ReportBootEnded()

			assertGoneState(t, mgr, sess.FullID, StateFailed)
			snap := mgr.store.Snapshot(sess)
			if !snap.LostInRestart {
				t.Errorf("lost_in_restart unset, note=%q", snap.EndNote)
			}
			if !strings.Contains(snap.EndNote, "restart") {
				t.Errorf("end note %q does not say the restart cut it off", snap.EndNote)
			}
			if lost, done := mgr.RestartOutcome(sess.FullID); !lost || done {
				t.Errorf("RestartOutcome = lost %v, done %v; want lost, not done", lost, done)
			}
			if ends != 1 {
				t.Errorf("end events = %d, want 1", ends)
			}
			if len(n.got) != 1 || !strings.Contains(n.got[0], "found dead at daemon start") {
				t.Errorf("notices = %q, want the one found-dead notice", n.got)
			}
		})
	}
}

// A run that printed its own result was not cut off by the restart.
func TestProofRunWithItsOwnResultIsNotLostInRestart(t *testing.T) {
	runs := closedRuns()
	for _, name := range []string{"one-time shell, verdict exit 0", "one-time shell, verdict failed",
		"claude exit 3", "pi exit 4", "pi-prompt exit 4, a printed line after it"} {
		run := runs[name]
		t.Run(name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, run, StateRunning)
			closedRoutes()["resume at start"](mgr)
			assertGoneState(t, mgr, sess.FullID, run.want)
			if mgr.store.Snapshot(sess).LostInRestart {
				t.Error("lost_in_restart set on a run that reported its own result")
			}
		})
	}
}
