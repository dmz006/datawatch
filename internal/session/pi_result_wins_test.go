// A line pi prints is not the run's result while pi still runs: the exit status
// the launch reports afterwards wins.

package session

import (
	"context"
	"testing"
	"time"
)

const (
	piMadeUpDone   = "DATAWATCH_COMPLETE: pi done"
	piMadeUpReport = "DATAWATCH_COMPLETE: made-up report"
)

// piPane is a one-shot pi session whose terminal shows screen, with procs on it.
func piPane(t *testing.T, family, screen, log string, procs []paneProc) (*Manager, *Session) {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	sess := closedPiRun(t, mgr, family, true, log)
	if err := fake.NewSessionWithSize(sess.TmuxSession, 120, 40); err != nil {
		t.Fatal(err)
	}
	fake.Pane[sess.TmuxSession] = screen
	mgr.paneProcsFn = func(string) (int, string, []paneProc, bool) { return guardShellPID, guardTTY, procs, true }
	return mgr, sess
}

func piPrintedLineRoutes() map[string]func(t *testing.T, m *Manager, s *Session, line string) {
	return map[string]func(*testing.T, *Manager, *Session, string){
		"reaper": func(_ *testing.T, m *Manager, _ *Session, _ string) { m.ReapFinishedOneShots() },
		"log line": func(_ *testing.T, m *Manager, s *Session, line string) {
			var at, prompted time.Time
			var pending []string
			m.processOutputLine(context.Background(), s, NewProjectGit(s.ProjectDir), line+"\n",
				&at, &pending, &prompted, func() *Tracker { return nil })
		},
		"screen capture": func(t *testing.T, m *Manager, s *Session, _ string) {
			stop := startCapture(t, m, s)
			defer stop()
			time.Sleep(time.Second)
		},
	}
}

func TestAPrintedLineDoesNotCompleteARunningPi(t *testing.T) {
	cases := map[string]struct{ family, line string }{
		"pi prints the launch's own line":        {"pi", piMadeUpDone},
		"pi-prompt prints the launch's own line": {"pi-prompt", piMadeUpDone},
		"pi-prompt prints a report":              {"pi-prompt", piMadeUpReport},
	}
	for name, tc := range cases {
		for routeName, route := range piPrintedLineRoutes() {
			t.Run(name+"/"+routeName, func(t *testing.T) {
				mgr, sess := piPane(t, tc.family, "made-up output\n"+tc.line+"\n", tc.line+"\r\n", paneAgent)
				route(t, mgr, sess, tc.line)
				if got := mgr.store.Snapshot(sess); got.State != StateRunning {
					t.Fatalf("state=%s while pi runs, want running", got.State)
				}
			})
		}
	}
}

// Once pi has returned and the shell is back, its printed line counts.
func TestAPrintedLineCompletesAPiThatReturned(t *testing.T) {
	for _, family := range []string{"pi", "pi-prompt"} {
		for routeName, route := range piPrintedLineRoutes() {
			t.Run(family+"/"+routeName, func(t *testing.T) {
				mgr, sess := piPane(t, family, "made-up output\n"+piMadeUpDone+"\n", piMadeUpDone+"\r\n", paneBareShell)
				route(t, mgr, sess, piMadeUpDone)
				if got := mgr.store.Snapshot(sess); got.State != StateComplete {
					t.Fatalf("state=%s, want complete", got.State)
				}
			})
		}
	}
}

// Interactive pi stays open after a turn, so its worker's report still counts.
func TestAnInteractivePiReportStillCompletes(t *testing.T) {
	mgr, sess := piPane(t, "pi", "made-up output\n"+piMadeUpReport+"\n", piMadeUpReport+"\r\n", paneAgent)
	mgr.ReapFinishedOneShots()
	if got := mgr.store.Snapshot(sess); got.State != StateComplete {
		t.Fatalf("state=%s, want complete", got.State)
	}
}

func TestAReturnedPiThatFailedIsNotCompletedByItsReport(t *testing.T) {
	for _, family := range []string{"pi", "pi-prompt"} {
		for routeName, route := range piPrintedLineRoutes() {
			t.Run(family+"/"+routeName, func(t *testing.T) {
				screen := piMadeUpReport + "\n" + piFailOut + "\n"
				mgr, sess := piPane(t, family, screen, piMadeUpReport+"\r\n"+piFailOut+"\r\n", paneBareShell)
				route(t, mgr, sess, piMadeUpReport)
				if got := mgr.store.Snapshot(sess); got.State == StateComplete {
					t.Fatalf("state=%s, a run that exited 4 reads complete", got.State)
				}
			})
		}
	}
}
