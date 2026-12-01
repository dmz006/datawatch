// When Claude Code exits non-zero the launch command prints a failure line in
// place of the completion line. The typing guard knows the agent left by it,
// and a claude-code session ends failed, never complete.

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	failLine7  = "DATAWATCH_CLAUDE_FAILED: claude exited with status 7"
	failScreen = "made-up agent error\n" + failLine7 + "\nuser@host:~/made-up$ "
	// the typed command as the pane echoes it, whole and wrapped
	typedLine = `$ cd '/made-up' && NO_COLOR=1 claude --add-dir '/made-up'; _dw_rc=$?; [ "$_dw_rc" = 0 ] || { echo "DATAWATCH_CLAUDE_FAILED: claude exited with status $_dw_rc"; false; } && echo 'DATAWATCH_COMPLETE: claude done'`
	wrappedAt = `DATAWATCH_CLAUDE_FAILED: claude exited with status $_dw_rc"; false; } && echo`
)

// The failure line alone must stop the typing: here the process table cannot
// tell (unreadable, or a wrapper script still in the foreground).
func TestTypingGuardKnowsTheFailureLine(t *testing.T) {
	for name, procs := range map[string][]paneProc{"unreadable process table": nil, "wrapper still in front": paneWrapper} {
		t.Run(name, func(t *testing.T) {
			mgr, fake, sess := guardFixture(t, failScreen, procs)
			snap := mgr.store.Snapshot(sess)
			if err := mgr.refuseTypingWithoutAgent(&snap); !errors.Is(err, ErrAgentLeft) {
				t.Fatalf("refuseTypingWithoutAgent = %v, want ErrAgentLeft", err)
			}
			if err := mgr.SendInput(sess.FullID, markerTask, "schedule"); err == nil {
				t.Fatal("automated input was accepted into the bare shell")
			}
			if typedContains(fake, markerLine) {
				t.Fatalf("datawatch typed into the shell: %q", typed(fake))
			}
		})
	}
}

func TestTypedCommandIsNotTheFailureLine(t *testing.T) {
	for _, l := range []string{typedLine, wrappedAt, `status $_dw_rc"; false; } && echo 'DATAWATCH_COMPLETE: claude done'`,
		"DATAWATCH_CLAUDE_FAILED: claude exited with status ", "the line DATAWATCH_CLAUDE_FAILED: claude exited with status 7"} {
		if isAgentExitLine(l) {
			t.Errorf("read as the exit line: %q", l)
		}
	}
	for _, l := range []string{failLine7, "  " + failLine7 + "  ", "\x1b[0m" + failLine7} {
		if !isAgentExitLine(l) {
			t.Errorf("not read as the exit line: %q", l)
		}
	}
}

func claudeLogLine(l *launch, line string) {
	var lastOutput, lastPrompt time.Time
	var pending []string
	l.mgr.processOutputLine(context.Background(), l.sess, nil, line, &lastOutput, &pending, &lastPrompt, func() *Tracker { return nil })
}

// exitReaders are the two places a claude-code session's exit is read.
var exitReaders = map[string]func(l *launch, line string, procs []paneProc){
	"log line": func(l *launch, line string, procs []paneProc) {
		l.screen("made-up agent error\n"+line+"\nuser@host:~$ ", procs)
		claudeLogLine(l, line)
	},
	"screen watcher": func(l *launch, line string, procs []paneProc) {
		l.screen("made-up agent error\n"+line+"\nuser@host:~$ ", procs)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		l.mgr.StartScreenCapture(ctx, l.sess.FullID, 20)
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && l.snap().State != StateFailed; {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		cancel()
		l.mgr.bg.Wait()
	},
}

func TestClaudeFailureLineEndsSessionFailed(t *testing.T) {
	for reader, read := range exitReaders {
		for kind, mutate := range map[string]func(*Session){
			"interactive": func(s *Session) {},
			"one-shot":    func(s *Session) { s.OneShot = true },
		} {
			t.Run(reader+" "+kind, func(t *testing.T) {
				l := newLaunch(t, mutate)
				read(l, failLine7, paneBareShell)
				if s := l.snap(); s.State != StateFailed || s.FailureExitCode != 7 {
					t.Fatalf("state=%s exit=%d, want failed with 7", s.State, s.FailureExitCode)
				}
				if l.seen.count(StateComplete) != 0 || l.seen.count(StateFailed) != 1 {
					t.Fatalf("state changes = %v, want one failed and no complete", l.seen.list())
				}
			})
		}
	}
}

// A live agent can show the same text (a file or a log it prints). A session
// ends only once the agent is proven gone.
func TestFailureTextDoesNotEndALiveAgent(t *testing.T) {
	for reader, read := range exitReaders {
		for name, procs := range map[string][]paneProc{"agent in front": paneAgent, "process table unreadable": nil} {
			t.Run(reader+" "+name, func(t *testing.T) {
				l := newLaunch(t, nil)
				read(l, "  ● "+failLine7, procs)
				if s := l.snap(); s.State.IsTerminal() {
					t.Fatalf("a live session was ended: state=%s", s.State)
				}
			})
		}
	}
}

// Only claude-code prints this line; in any other session it is just text.
func TestFailureLineIgnoredForOtherBackends(t *testing.T) {
	for reader, read := range exitReaders {
		t.Run(reader, func(t *testing.T) {
			l := newLaunch(t, func(s *Session) { s.BackendFamily = "opencode" })
			read(l, failLine7, paneBareShell)
			if s := l.snap(); s.State.IsTerminal() {
				t.Fatalf("state=%s", s.State)
			}
		})
	}
}

// The reaper must not complete a failed one-shot because an earlier line of
// the pane carried the completion marker.
func TestReaperDoesNotCompleteAFailedClaudeOneShot(t *testing.T) {
	l := newLaunch(t, func(s *Session) { s.OneShot = true })
	l.screen("● DATAWATCH_COMPLETE: made-up summary\n"+
		"DATAWATCH_COMPLETE: made-up summary\n"+failScreen, paneBareShell)
	if got := l.mgr.ReapFinishedOneShots(); len(got) != 0 {
		t.Fatalf("reaped as complete: %v", got)
	}
	if s := l.snap(); s.State == StateComplete {
		t.Fatal("a failed run reads complete")
	}
	// A clean exit is still reaped.
	l.screen("made-up agent\nDATAWATCH_COMPLETE: claude done\nuser@host:~$ ", paneBareShell)
	if got := l.mgr.ReapFinishedOneShots(); len(got) != 1 {
		t.Fatalf("a clean exit was not reaped: %v", got)
	}
}

// A start-up dialog datawatch declined, followed by a non-zero exit, is still
// recorded as a failed launch with its reason.
func TestDeclinedDialogWithFailureLineIsALaunchFailure(t *testing.T) {
	l := newLaunch(t, nil)
	l.decline(t, settingsErrorPane)
	l.screen(settingsErrorPane+"\n"+failLine7+"\nuser@host:~$", paneBareShell)
	claudeLogLine(l, failLine7)
	if s := l.snap(); s.State != StateFailed || !strings.HasPrefix(s.LaunchFailure, launchFailedPrefix) {
		t.Fatalf("state=%s launch failure=%q", s.State, s.LaunchFailure)
	}
}

// The frame that shows why the run failed still reaches the web terminal.
func TestFailureFrameStillReachesTheTerminal(t *testing.T) {
	l := newLaunch(t, nil)
	var mu sync.Mutex
	var frames []string
	l.mgr.SetScreenCaptureHandler(func(_ *Session, lines []string) {
		mu.Lock()
		defer mu.Unlock()
		frames = append(frames, strings.Join(lines, "\n"))
	})
	exitReaders["screen watcher"](l, failLine7, paneBareShell)
	mu.Lock()
	defer mu.Unlock()
	if len(frames) == 0 || !strings.Contains(frames[len(frames)-1], failLine7) {
		t.Fatalf("the last frame sent does not show the failure line: %q", frames)
	}
}
