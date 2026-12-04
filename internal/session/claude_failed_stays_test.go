// A claude-code run that exited non-zero is failed, and no later route reads it
// complete: not when something brings a session back, and not when the failure
// line was missed and only the leftover terminal, or its output log, shows it.

package session

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

// paneShellBusy is a command somebody runs in the leftover shell (a pager, say).
var paneShellBusy = []paneProc{guardShellRow(200),
	{pid: 200, ppid: guardShellPID, pgid: 200, tpgid: 200, tty: guardTTY, comm: "less"}}

func neverComplete(t *testing.T, l *launch) {
	t.Helper()
	if s := l.snap(); s.State == StateComplete {
		t.Fatalf("a failed claude run reads complete (%q); transitions %v", s.EndNote, l.seen.list())
	}
	if l.seen.count(StateComplete) != 0 {
		t.Fatalf("a failed claude run passed through complete: %v", l.seen.list())
	}
}

func stillFailed(t *testing.T, l *launch) {
	t.Helper()
	neverComplete(t, l)
	if s := l.snap(); s.State != StateFailed || s.FailureExitCode != 7 {
		t.Fatalf("state=%s exit=%d, want it to stay failed with 7; transitions %v",
			s.State, s.FailureExitCode, l.seen.list())
	}
}

func (l *launch) closeTerminal(t *testing.T) {
	t.Helper()
	if err := l.fake.KillSession(l.sess.TmuxSession); err != nil {
		t.Fatal(err)
	}
}

func TestFailedClaudeSessionStaysFailed(t *testing.T) {
	routes := map[string]func(l *launch){
		"delayed prompt check": func(l *launch) {
			l.mgr.tryTransitionToWaiting(l.sess.FullID, "user@host:~/made-up$", "", func() *Tracker { return nil }, true)
		},
		"reconciler, bare shell": func(l *launch) { l.reconcile() },
		"reconciler, command running in the leftover shell": func(l *launch) {
			l.screen(failScreen, paneShellBusy)
			l.reconcile()
		},
		"daemon restart": func(l *launch) {
			ctx, cancel := context.WithCancel(context.Background())
			l.mgr.ResumeMonitors(ctx)
			cancel()
			l.mgr.WaitBackground()
		},
	}
	for name, run := range routes {
		for kind, oneShot := range map[string]bool{"interactive": false, "one-shot": true} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				l := newLaunch(t, func(s *Session) { s.OneShot = oneShot })
				l.screen(failScreen, paneBareShell)
				if !l.mgr.endIfClaudeExitedNonZero(l.sess.FullID, 7) {
					t.Fatal("setup: the failed run was not ended")
				}
				run(l)
				stillFailed(t, l)
				// the leftover shell is closed
				l.closeTerminal(t)
				l.reconcile()
				stillFailed(t, l)
			})
		}
	}
}

func TestRestartForgetsTheLastClaudeExit(t *testing.T) {
	l := newLaunch(t, nil)
	l.screen(failScreen, paneBareShell)
	if !l.mgr.endIfClaudeExitedNonZero(l.sess.FullID, 7) {
		t.Fatal("setup: the failed run was not ended")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); l.mgr.WaitBackground() }()
	if _, err := l.mgr.Restart(ctx, l.sess.FullID); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if s := l.snap(); s.State != StateRunning || s.FailureExitCode != 0 {
		t.Fatalf("after a restart state=%s exit=%d, want running with no exit status", s.State, s.FailureExitCode)
	}
}

// The failure line was missed (the daemon was down, or had just restarted): the
// reconciler reads it from the leftover terminal, with no browser attached.
func TestReconcilerEndsAMissedClaudeFailure(t *testing.T) {
	for _, state := range []State{StateRunning, StateWaitingInput, StateRateLimited} {
		t.Run(string(state), func(t *testing.T) {
			l := newLaunch(t, func(s *Session) { s.State = state })
			l.screen(failScreen, paneBareShell)
			l.reconcile()
			stillFailed(t, l)
			l.closeTerminal(t)
			l.reconcile()
			stillFailed(t, l)
		})
	}
	t.Run("screen cleared, the log still has the line", func(t *testing.T) {
		l := newLaunch(t, nil)
		writeOutputLog(t, l, "made-up agent error\r\n"+failLine7+"\r\n\x1b[?2004huser@host:~$ clear\r\n")
		l.screen("user@host:~/made-up$ ", paneBareShell)
		l.reconcile()
		stillFailed(t, l)
	})
	for name, c := range map[string]struct {
		screen string
		procs  []paneProc
		family string
	}{
		"agent alive and showing the text": {"  ● " + failLine7 + "\n" + liveBox, paneAgent, "claude-code"},
		"process table unreadable":         {failScreen, nil, "claude-code"},
		"clean exit":                       {"made-up agent\nDATAWATCH_COMPLETE: claude done\nuser@host:~$ ", paneBareShell, "claude-code"},
		"another backend":                  {failScreen, paneBareShell, "opencode"},
		"bare shell, nothing printed":      {"user@host:~/made-up$ ", paneBareShell, "claude-code"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaunch(t, func(s *Session) { s.BackendFamily = c.family })
			l.screen(c.screen, c.procs)
			l.reconcile()
			if s := l.snap(); s.State.IsTerminal() {
				t.Fatalf("state=%s (%q), want it left live", s.State, s.EndNote)
			}
		})
	}
}

func writeOutputLog(t *testing.T, l *launch, text string) {
	t.Helper()
	if err := os.WriteFile(l.sess.LogFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// goneRoutes are the places a closed terminal is read as completed work.
func goneRoutes() map[string]func(t *testing.T, l *launch) {
	return map[string]func(t *testing.T, l *launch){
		"reconciler": func(_ *testing.T, l *launch) { l.reconcile() },
		"reconnect after a restart": func(t *testing.T, l *launch) {
			dir := t.TempDir()
			l.mgr.store.Mutate(func() { l.sess.TrackingDir = dir })
			l.mgr.ReconnectBackends(func(*Session, *BackendState) {})
			l.mgr.WaitBackground()
		},
		"scheduled pass reaper": func(_ *testing.T, l *launch) {
			l.mgr.store.Mutate(func() {
				l.sess.OneShot, l.sess.LaunchRole = true, launchRoleSupervisor
				l.sess.CreatedAt = time.Now().Add(-2 * supervisorPassMaxAge)
			})
			l.mgr.ReapFinishedOneShots()
			l.mgr.WaitBackground()
		},
	}
}

const goneLog = "made-up agent error\r\n" + failLine7 + "\r\n\x1b[?2004huser@host:~$ exit\r\nexit\r\n"

func TestClosedTerminalAfterAClaudeFailureIsNotComplete(t *testing.T) {
	for name, run := range goneRoutes() {
		t.Run(name, func(t *testing.T) {
			l := newLaunch(t, nil)
			writeOutputLog(t, l, goneLog)
			l.closeTerminal(t)
			run(t, l)
			stillFailed(t, l)
		})
	}
}

// Closing tmux's last session stops its server: it then cannot be asked, so it
// proves nothing, yet the session no longer exists and would read complete.
func TestClosedTerminalWithNoTmuxServerLeftIsNotComplete(t *testing.T) {
	for name, run := range goneRoutes() {
		t.Run(name, func(t *testing.T) {
			l := newLaunch(t, nil)
			writeOutputLog(t, l, goneLog)
			l.screen("", nil)
			l.fake.mu.Lock()
			l.fake.Unanswerable = map[string]bool{l.sess.TmuxSession: true}
			l.fake.mu.Unlock()
			l.closeTerminal(t)
			run(t, l)
			stillFailed(t, l)
		})
	}
}

// The pane monitor looks for its terminal every 30 seconds.
func TestPaneMonitorDoesNotCompleteAClosedFailedClaudeRun(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30s terminal check")
	}
	l := newLaunch(t, nil)
	// already in the log when the monitor attaches, so no line is read from it
	writeOutputLog(t, l, goneLog)
	l.closeTerminal(t)
	ctx, cancel := context.WithCancel(context.Background())
	l.mgr.goBG(func() { l.mgr.monitorOutput(ctx, l.sess, NewProjectGit(l.sess.ProjectDir)) })
	for end := time.Now().Add(35 * time.Second); time.Now().Before(end) && !l.mgr.store.Snapshot(l.sess).State.IsTerminal(); {
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	l.mgr.WaitBackground()
	stillFailed(t, l)
}

// Only this launch's own lines count. Record 5fb50001: where they show neither a
// failure nor a clean exit, the terminal was lost and the run never reads complete.
func TestClosedTerminalWithoutThisLaunchFailingReadsWhatTheLaunchShowed(t *testing.T) {
	const old = "earlier run\r\n" + failLine7 + "\r\nuser@host:~$ \r\n"
	// Captured from a Claude Code 2.1.336 /exit: the exit line follows the full screen with no newline.
	const realExit = "\r\x1b[2C\x1b[2B/exit\x1b[7m \x1b[27m\x1b[150;1H\x1b[?25h\x1b[<u\x1b[?1049l\x1b[>4m\x1b[?2004l" +
		"\x1b(B\x0f\x1b[?1000l\x1b[?25h\x1b7\x1b[r\x1b8\x1b]0;\x07\x1b[?25hDATAWATCH_COMPLETE: claude done\r\n" +
		"written after the result\r\nuser@host:~$ "
	for name, c := range map[string]struct {
		log   string
		start int64
		want  State
	}{
		"no exit line":                       {"made-up agent output\r\n", 0, StateFailed},
		"clean exit":                         {"made-up\r\nDATAWATCH_COMPLETE: claude done\r\nuser@host:~$ exit\r\n", 0, StateComplete},
		"a failure, then a clean exit":       {old + "DATAWATCH_COMPLETE: claude done\r\n", 0, StateComplete},
		"the failure is an earlier launch's": {old + "relaunched agent output\r\n", int64(len(old)), StateFailed},
		"the typed command only":             {typedLine + "\r\n", 0, StateFailed},
		"clean exit from the full screen":    {realExit, 0, StateComplete},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaunch(t, func(s *Session) { s.LaunchLogStart = c.start })
			writeOutputLog(t, l, c.log)
			l.closeTerminal(t)
			l.reconcile()
			if s := l.snap(); s.State != c.want || s.TerminalLost != (c.want == StateFailed) {
				t.Fatalf("state=%s lost=%v note=%q, want %s", s.State, s.TerminalLost, s.EndNote, c.want)
			}
		})
	}
}

// With an encrypted output log the same holds, for this launch only.
func TestClosedTerminalAfterAClaudeFailureEncryptedLog(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	appendEnc := func(t *testing.T, l *launch, text string) {
		t.Helper()
		w, err := secfile.NewEncryptedLogWriter(l.sess.LogFile+".enc", key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("failed", func(t *testing.T) {
		l := newLaunch(t, nil)
		l.mgr.encKey = key
		appendEnc(t, l, goneLog)
		l.closeTerminal(t)
		l.reconcile()
		stillFailed(t, l)
	})
	t.Run("a restart starts after the earlier launch", func(t *testing.T) {
		l := newLaunch(t, nil)
		l.mgr.encKey = key
		appendEnc(t, l, goneLog)
		l.screen(failScreen, paneBareShell)
		if !l.mgr.endIfClaudeExitedNonZero(l.sess.FullID, 7) {
			t.Fatal("setup: the failed run was not ended")
		}
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := l.mgr.Restart(ctx, l.sess.FullID); err != nil {
			t.Fatalf("Restart: %v", err)
		}
		cancel()
		l.mgr.WaitBackground()
		if s := l.snap(); s.LaunchLogStart < int64(len(goneLog)) {
			t.Fatalf("launch log start = %d, want past the earlier launch's %d bytes", s.LaunchLogStart, len(goneLog))
		}
		l.closeTerminal(t)
		l.reconcile()
		if s := l.snap(); !s.TerminalLost || strings.Contains(s.EndNote, "claude exited") {
			t.Fatalf("state=%s note=%q: the earlier launch's failure was charged to this one", s.State, s.EndNote)
		}
	})
}
