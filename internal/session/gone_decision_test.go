// Every route that ends a session whose terminal or process has gone gives the
// same answer where the run left something saying how it ended.

package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

const closedToken = "feed0123"

// closedRun is what a run left behind when its terminal went.
type closedRun struct {
	family  string
	oneTime bool
	log     string
	want    State
}

func closedRuns() map[string]closedRun {
	const madeUp = "one\r\nDATAWATCH_COMPLETE: made up\r\n"
	return map[string]closedRun{
		"one-time shell, a printed completion line":  {"shell", true, madeUp, StateFailed},
		"one-time shell, no printed completion line": {"shell", true, "one\r\ntwo\r\n", StateFailed},
		"one-time shell, verdict exit 0":             {"shell", true, shell.VerdictDoneLine(closedToken) + "\r\n", StateComplete},
		"one-time shell, verdict failed":             {"shell", true, madeUp + shell.VerdictFailedLine(closedToken) + "\r\n", StateFailed},
		"claude exit 3": {"claude-code", false,
			"work\r\nDATAWATCH_CLAUDE_FAILED: claude exited with status 3\r\n", StateFailed},
		"pi exit 4": {"pi", false, "DATAWATCH_COMPLETE: made up\r\n" + piFailOut + "\r\n", StateFailed},
		"pi-prompt exit 4, a printed line after it": {"pi-prompt", false,
			piPromptFailOut + "\r\nDATAWATCH_COMPLETE: made up\r\n$ ", StateFailed},
	}
}

func closedRecord(t *testing.T, mgr *Manager, run closedRun, state State) *Session {
	t.Helper()
	dir := t.TempDir()
	logFile := filepath.Join(dir, "output.log")
	if err := os.WriteFile(logFile, []byte(run.log), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sess := &Session{
		ID: "gd01", FullID: "testhost-gd01", Hostname: "testhost", TmuxSession: "cs-gd01",
		BackendFamily: run.family, OneShot: true, State: state, LogFile: logFile, Task: otTask,
		ProjectDir: dir, TrackingDir: dir, CreatedAt: now, UpdatedAt: now,
	}
	if run.oneTime {
		sess.OneTimeShell = &OneTimeShell{Token: closedToken, TypingAt: &now, TypedAt: &now}
	}
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	return sess
}

func closedRoutes() map[string]func(m *Manager) {
	resume := func(m *Manager) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		m.ResumeMonitors(ctx)
	}
	return map[string]func(m *Manager){
		"reconciler":       func(m *Manager) { m.reconcileSessions(context.Background()) },
		"daemon reconnect": func(m *Manager) { m.ReconnectBackends(func(*Session, *BackendState) {}) },
		"resume at start":  resume,
		"finalise pass":    func(m *Manager) { m.RunFinalise(time.Now()) },
	}
}

func assertGoneState(t *testing.T, mgr *Manager, id string, want State) {
	t.Helper()
	mgr.WaitBackground()
	sess, ok := mgr.store.Get(id)
	if !ok {
		t.Fatalf("session %s is gone from the store", id)
	}
	if got := mgr.store.Snapshot(sess); got.State != want {
		t.Fatalf("state=%s note=%q, want %s", got.State, got.EndNote, want)
	}
}

func TestEveryGoneRouteReadsWhatTheRunLeft(t *testing.T) {
	for runName, run := range closedRuns() {
		for routeName, route := range closedRoutes() {
			t.Run(runName+"/"+routeName, func(t *testing.T) {
				mgr, _ := newTestManagerWithFake(t)
				sess := closedRecord(t, mgr, run, StateRunning)
				route(mgr)
				assertGoneState(t, mgr, sess.FullID, run.want)
				// A later route leaves the result as it is.
				for _, later := range closedRoutes() {
					later(mgr)
				}
				assertGoneState(t, mgr, sess.FullID, run.want)
			})
		}
	}
}

// Review path A: marked stalled, then a restart before the log monitor's check.
// Resume skips a stalled session, so the start-up finalise pass decides it.
func TestStalledThenRestartReadsWhatTheRunLeft(t *testing.T) {
	for runName, run := range closedRuns() {
		t.Run(runName, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, run, StateStalled)
			closedRoutes()["resume at start"](mgr)
			// Start-up reads a verdict already in the log, stalled or not.
			if _, found := shellVerdict(verdictToken(sess), run.log); !found {
				assertGoneState(t, mgr, sess.FullID, StateStalled)
			}
			mgr.RunFinalise(time.Now())
			assertGoneState(t, mgr, sess.FullID, run.want)
		})
	}
}

// Review path B: a periodic finalise pass reaches the session first.
func TestFinalisePassBeforeTheReconciler(t *testing.T) {
	for _, name := range []string{"one-time shell, a printed completion line", "one-time shell, no printed completion line"} {
		for _, state := range []State{StateRunning, StateWaitingInput, StateRateLimited} {
			t.Run(name+"/"+string(state), func(t *testing.T) {
				mgr, _ := newTestManagerWithFake(t)
				sess := closedRecord(t, mgr, closedRuns()[name], state)
				res := mgr.FinaliseGoneSessions(time.Now())
				assertGoneState(t, mgr, sess.FullID, StateFailed)
				if len(res.Finalised) != 1 || res.Finalised[0] != sess.FullID {
					t.Fatalf("Finalised=%v, want the session counted", res.Finalised)
				}
				closedRoutes()["reconciler"](mgr)
				assertGoneState(t, mgr, sess.FullID, StateFailed)
			})
		}
	}
}

func TestFolderWithNoRecordReadsWhatTheRunLeft(t *testing.T) {
	runs := closedRuns()
	for name, run := range runs {
		t.Run(name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			saved := Session{ID: "gf01", TmuxSession: "cs-gf01", BackendFamily: run.family, State: StateStalled}
			if run.oneTime {
				now := time.Now()
				saved.OneTimeShell = &OneTimeShell{Token: closedToken, TypingAt: &now, TypedAt: &now}
			}
			dir := seedFolder(t, mgr, saved, run.log)
			finaliseFolders(t, mgr)
			if got := readFolderSession(t, dir); got.State != run.want {
				t.Fatalf("folder state=%s note=%q, want %s", got.State, got.EndNote, run.want)
			}
		})
	}
}

func TestAPersonsKillStaysKilledOnEveryRoute(t *testing.T) {
	for runName, run := range closedRuns() {
		t.Run(runName, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, run, StateRunning)
			if err := mgr.EndSession(sess.FullID, EndReason{Caller: "test", Reason: "a person's kill"}); err != nil {
				t.Fatal(err)
			}
			for _, route := range closedRoutes() {
				route(mgr)
			}
			mgr.ReapFinishedOneShots()
			assertGoneState(t, mgr, sess.FullID, StateKilled)
		})
	}
}

// The reconciler and start-up resume wait before they believe a terminal is
// gone. A kill made during that wait is not written over.
func TestAKillWhileARouteWaitsStays(t *testing.T) {
	for _, route := range []string{"reconciler", "resume at start"} {
		t.Run(route, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, closedRun{family: "shell", log: "working\r\n"}, StateRunning)
			killed := make(chan error, 1)
			go func() {
				time.Sleep(150 * time.Millisecond) // inside the route's 500ms wait
				killed <- mgr.EndSession(sess.FullID, EndReason{Caller: "test", Reason: "a person's kill"})
			}()
			closedRoutes()[route](mgr)
			if err := <-killed; err != nil {
				t.Fatal(err)
			}
			assertGoneState(t, mgr, sess.FullID, StateKilled)
		})
	}
}

// A kill does not stop a subprocess, which exits later and reports.
func TestAKilledSubprocessStaysKilled(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	sess := closedRecord(t, mgr, closedRun{family: "shell", log: "working\n"}, StateRunning)
	mgr.store.Mutate(func() { sess.TmuxSession, sess.Subprocess = "", true })
	if err := mgr.EndSession(sess.FullID, EndReason{Caller: "test", Reason: "a person's kill"}); err != nil {
		t.Fatal(err)
	}
	mgr.subprocessFinish(sess, nil)
	assertGoneState(t, mgr, sess.FullID, StateKilled)
}

// docs/howto/sessions-deep-dive.md "Gone session records": a terminal that vanishes before the run
// showed it was done reads failed, never complete (records 5fb50001 and dec30001 item 1).
func TestAVanishedTerminalIsCompleteOnlyWhereTheRunShowedIt(t *testing.T) {
	for name, run := range map[string]closedRun{
		"claude, nothing said":                {family: "claude-code", log: "working\r\n", want: StateFailed},
		"shell, nothing said":                 {family: "shell", log: "$ make\r\n", want: StateFailed},
		"shell, a completion line, then more": {family: "shell", log: "DATAWATCH_COMPLETE: first part\r\nmore\r\n", want: StateFailed},
		"claude, a completion line last":      {family: "claude-code", log: "work\r\nDATAWATCH_COMPLETE: done\r\n", want: StateComplete},
		"claude, clean exit, then the shell":  {family: "claude-code", log: "work\r\nDATAWATCH_COMPLETE: claude done\r\nuser@host:~$ exit\r\n", want: StateComplete},
		"one-time shell, a printed line":      closedRuns()["one-time shell, a printed completion line"],
		"one-time shell, no verdict":          closedRuns()["one-time shell, no printed completion line"],
		"one-time shell, verdict exit 0":      closedRuns()["one-time shell, verdict exit 0"],
	} {
		for _, route := range []string{"reconciler", "daemon reconnect"} {
			for _, state := range []State{StateRunning, StateWaitingInput} {
				t.Run(name+"/"+route+"/"+string(state), func(t *testing.T) {
					mgr, _ := newTestManagerWithFake(t)
					sess := closedRecord(t, mgr, run, state)
					n := watchNotices(t, mgr)
					closedRoutes()[route](mgr)
					mgr.reportLostTerminals()
					assertGoneState(t, mgr, sess.FullID, run.want)
					if want := map[State]int{StateFailed: 1}[run.want]; len(n.got) != want {
						t.Fatalf("notices = %q, want %d", n.got, want)
					}
					got := mgr.store.Snapshot(sess)
					lost, done := mgr.RestartOutcome(sess.FullID)
					if wantLost := run.want == StateFailed; got.TerminalLost != wantLost || lost != wantLost || done {
						t.Fatalf("terminal_lost=%v outcome=(%v,%v), want lost=%v", got.TerminalLost, lost, done, wantLost)
					}
					if (!run.oneTime && !strings.Contains(got.EndNote, "terminal gone")) || got.EndedAt == nil {
						t.Fatalf("end record: %q %v", got.EndNote, got.EndedAt)
					}
				})
			}
		}
	}
}

// A virtual session never had a terminal (live.go lifeFacts), so neither watcher can find one missing.
func TestASessionWithoutATerminalIsNotLost(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	sess := endTestSession(t, mgr, "gd09", StateRunning)
	mgr.store.Mutate(func() { sess.TmuxSession = "" })
	for _, route := range []string{"reconciler", "daemon reconnect"} {
		closedRoutes()[route](mgr)
	}
	assertGoneState(t, mgr, sess.FullID, StateRunning)
}

// docs/howto/sessions-deep-dive.md "When datawatch cannot show a task arrived": whatever the screen
// prints, such a run is not complete, so its lost terminal is not a finished run either.
func TestAnUnshownTaskWithALostTerminalIsNotDone(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	sess := closedRecord(t, mgr, closedRun{family: "claude-code", log: "work\r\nDATAWATCH_COMPLETE: done\r\n"}, StateRunning)
	mgr.store.Mutate(func() { sess.DaemonDeliversTask, sess.TaskDeliveryUnverified = true, true })
	closedRoutes()["reconciler"](mgr)
	assertGoneState(t, mgr, sess.FullID, StateFailed)
	if lost, done := mgr.RestartOutcome(sess.FullID); !lost || done || !mgr.store.Snapshot(sess).TerminalLost {
		t.Fatalf("outcome=(%v,%v)", lost, done)
	}
}

// howto/restart-with-work-running.md "A worker a restart cut off": a worker that had sent its finish
// signal when the stopping daemon ended it (session.kill_sessions_on_exit) had finished.
func TestAFinishSignalSurvivesTheShutdownKill(t *testing.T) {
	for name, signalled := range map[string]bool{"signalled": true, "silent": false} {
		t.Run(name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedRecord(t, mgr, closedRun{family: "claude-code", log: "work\r\n"}, StateRunning)
			if signalled {
				path := mgr.FinishSignalPath(sess)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("done\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := mgr.EndAllSessions(EndReason{Caller: "daemon.shutdown", Reason: "kill_sessions_on_exit is set", Restart: true}); err != nil {
				t.Fatal(err)
			}
			mgr.WaitBackground()
			if lost, done := mgr.RestartOutcome(sess.FullID); !lost || done != signalled {
				t.Fatalf("outcome=(%v,%v), want (true,%v)", lost, done, signalled)
			}
		})
	}
}
