// A pi run that exited non-zero closes its own terminal. A closed terminal is
// read as complete, so the exit line in this launch's output log must be asked
// for first: with a failure line there, the run ends failed and stays failed.

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	piFailOut       = "DATAWATCH_PI_FAILED: pi exited with status 4"
	piPromptFailOut = "DATAWATCH_PI_FAILED: pi exited with status 4 (model made-up/made-up-model)"
	piNoOutputOut   = "DATAWATCH_PI_FAILED: pi produced no output"
	piOKOut         = "DATAWATCH_COMPLETE: pi session ended"
)

// closedPiRun is a live record whose terminal is gone, with log as its output.
func closedPiRun(t *testing.T, mgr *Manager, family string, oneShot bool, log string) *Session {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "output.log")
	if err := os.WriteFile(logFile, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := &Session{
		ID: "pf01", FullID: "testhost-pf01", Hostname: "testhost", TmuxSession: "cs-pf01",
		BackendFamily: family, OneShot: oneShot, State: StateRunning, LogFile: logFile,
		ProjectDir: t.TempDir(), CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	return sess
}

func piRoutes() map[string]func(m *Manager, id string) {
	return map[string]func(m *Manager, id string){
		"reconciler": func(m *Manager, _ string) { m.reconcileSessions(context.Background()); m.WaitBackground() },
		"daemon reconnect": func(m *Manager, _ string) {
			m.ReconnectBackends(func(*Session, *BackendState) {})
		},
		"one-shot reaper check": func(m *Manager, id string) { m.endIfClaudeRunFailed(id) },
	}
}

func TestClosedPiRunThatFailedEndsFailed(t *testing.T) {
	runs := map[string]struct {
		family, log string
		code        int
	}{
		"pi":                  {"pi", "working\r\n\r\n" + piFailOut + "\r\n", 4},
		"pi-prompt":           {"pi-prompt", "working\r\n" + piPromptFailOut + "\r\n", 4},
		"pi-prompt no output": {"pi-prompt", piNoOutputOut + "\r\n", 1},
		"escape codes around": {"pi", "\x1b[?2004l\r" + piFailOut + "\r\n\x1b]3008;end=x\x1b\\", 4},
	}
	for name, run := range runs {
		for route, ask := range piRoutes() {
			for kind, oneShot := range map[string]bool{"interactive": false, "one-shot": true} {
				t.Run(name+"/"+route+"/"+kind, func(t *testing.T) {
					mgr, _ := newTestManagerWithFake(t)
					sess := closedPiRun(t, mgr, run.family, oneShot, run.log)
					var seen []State
					mgr.SetStateChangeHandler(func(s *Session, _ State) { seen = append(seen, s.State) })
					ask(mgr, sess.FullID)
					// Every later route leaves it failed.
					mgr.reconcileSessions(context.Background())
					ctx, cancel := context.WithCancel(context.Background())
					mgr.ResumeMonitors(ctx)
					mgr.ReconnectBackends(func(*Session, *BackendState) {})
					mgr.ReapFinishedOneShots()
					cancel()
					mgr.WaitBackground()
					got := mgr.store.Snapshot(sess)
					if got.State != StateFailed || got.FailureExitCode != run.code || got.EndedAt == nil {
						t.Fatalf("state=%s exit=%d ended=%v, want failed with %d; changes %v",
							got.State, got.FailureExitCode, got.EndedAt, run.code, seen)
					}
					if len(seen) != 1 || seen[0] != StateFailed {
						t.Fatalf("state changes %v, want failed once", seen)
					}
				})
			}
		}
	}
}

// Only the last exit line counts, and only a whole line: what pi printed on the
// way, and the typed command, are not the verdict.
func TestClosedPiRunWithoutAFailureStaysComplete(t *testing.T) {
	logs := map[string]string{
		"exit 0":                      "working\r\n" + piOKOut + "\r\n",
		"quoted a failure, then ok":   piFailOut + "\r\nmore work\r\n" + piOKOut + "\r\n",
		"pi-prompt done":              piNoOutputOut + "\r\nDATAWATCH_COMPLETE: pi done\r\n",
		"failure text in a sentence":  "it prints " + piFailOut + "\r\n" + piOKOut + "\r\n",
		"the typed pi-prompt command": "$ cd x; echo 'DATAWATCH_PI_FAILED: pi produced no output'; exit 1\r\n" + piOKOut + "\r\n",
		"a wrapped typed row":         piOKOut + "\r\nDATAWATCH_PI_FAILED: pi produced no output'; exit 1; fi\r\n",
	}
	for name, log := range logs {
		t.Run(name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedPiRun(t, mgr, "pi", false, log)
			mgr.reconcileSessions(context.Background())
			mgr.WaitBackground()
			if got := mgr.store.Snapshot(sess); got.State != StateComplete {
				t.Fatalf("state=%s exit=%d, want complete", got.State, got.FailureExitCode)
			}
		})
	}
}

// A failure line from an earlier launch says nothing about this one, and a
// terminal that is still open is not judged from the log.
func TestPiFailureNeedsThisLaunchAndAClosedTerminal(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	earlier := piFailOut + "\r\n"
	sess := closedPiRun(t, mgr, "pi", false, earlier+piOKOut+"\r\n")
	mgr.store.Mutate(func() { sess.LaunchLogStart = int64(len(earlier) + len(piOKOut) + 2) })
	if mgr.endIfClaudeRunFailed(sess.FullID) {
		t.Fatal("an earlier launch's line ended this one")
	}

	mgr, fake := newTestManagerWithFake(t)
	sess = closedPiRun(t, mgr, "pi", false, piFailOut+"\r\n")
	if err := fake.NewSessionWithSize(sess.TmuxSession, 80, 24); err != nil {
		t.Fatal(err)
	}
	if mgr.endIfClaudeRunFailed(sess.FullID) {
		t.Fatal("ended while its terminal is open")
	}
}

// The watcher can mark a run stalled before its exit is read. A route about to
// read it complete still gets the failure.
func TestStalledPiRunWithAFailureLine(t *testing.T) {
	for _, family := range []string{"pi", "pi-prompt"} {
		t.Run(family, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedPiRun(t, mgr, family, family == "pi-prompt", piFailOut+"\r\n")
			mgr.store.Mutate(func() { sess.State = StateStalled })
			mgr.endIfClaudeRunFailed(sess.FullID)
			if got := mgr.store.Snapshot(sess); got.State != StateFailed {
				t.Fatalf("state=%s, want failed", got.State)
			}
		})
	}
}

// The reconciler waits before it believes a terminal is gone. A session marked
// stalled during that wait must not then be completed.
func TestPiPromptStalledWhileTheReconcilerWaits(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	sess := closedPiRun(t, mgr, "pi-prompt", true, piPromptFailOut+"\r\n")
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(150 * time.Millisecond) // inside the reconciler's 500ms wait
		mgr.store.Mutate(func() { sess.State = StateStalled })
	}()
	mgr.reconcileSessions(context.Background())
	<-done
	mgr.WaitBackground()
	if got := mgr.store.Snapshot(sess); got.State != StateFailed || got.FailureExitCode != 4 {
		t.Fatalf("state=%s exit=%d, want failed with 4", got.State, got.FailureExitCode)
	}
}

// The log monitor's terminal check completes only a running or waiting session,
// so a stalled pi-prompt session is left as it is. This waits for its 30s tick.
func TestMonitorTickLeavesAStalledPiPrompt(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30s terminal check")
	}
	mgr, _ := newTestManagerWithFake(t)
	sess := closedPiRun(t, mgr, "pi-prompt", true, piPromptFailOut+"\r\n")
	mgr.store.Mutate(func() { sess.State = StateStalled })
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	mgr.monitorOutput(ctx, sess, NewProjectGit(sess.ProjectDir))
	if ctx.Err() != nil {
		t.Fatal("the terminal check never ran")
	}
	if got := mgr.store.Snapshot(sess); got.State != StateStalled {
		t.Fatalf("state=%s, want it left stalled", got.State)
	}
}
