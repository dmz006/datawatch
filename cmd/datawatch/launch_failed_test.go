package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
)

const madeUpLaunchFailure = `launch failed: the agent exited at the start-up dialog "Settings Error" that datawatch declined (sent Esc); no task was delivered`

// An Automaton worker whose session records a failed launch takes the launch
// failure path whatever its delivery record or output say.
func TestWorkerLaunchFailureIsALaunchFailure(t *testing.T) {
	if err := workerLaunchFailure(&session.Session{State: session.StateFailed}); err != nil {
		t.Errorf("an ordinary failure became a launch failure: %v", err)
	}
	if err := workerLaunchFailure(nil); err != nil {
		t.Errorf("no session: %v", err)
	}
	err := workerLaunchFailure(&session.Session{FullID: "h-1", BackendFamily: "claude-code",
		State: session.StateFailed, LaunchFailure: madeUpLaunchFailure, CompletionSummary: "claude done"})
	if !errors.Is(err, autonomouspkg.ErrSessionKilledBeforeDelivery) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "Settings Error") || !strings.Contains(err.Error(), autonomouspkg.LaunchFailureReason) {
		t.Errorf("err does not say why: %v", err)
	}
}

func TestStateAlertSaysWhyALaunchFailed(t *testing.T) {
	failed := &session.Session{Task: "the task", State: session.StateFailed, LaunchFailure: madeUpLaunchFailure}
	body, line := stateAlertText(failed, session.StateWaitingInput, "waiting_input → failed")
	if body != madeUpLaunchFailure || line != "waiting_input → failed: "+madeUpLaunchFailure {
		t.Errorf("body %q line %q", body, line)
	}
	body, line = stateAlertText(&session.Session{Task: "the task", State: session.StateFailed}, session.StateRunning, "running → failed")
	if body != "the task" || line != "running → failed" {
		t.Errorf("ordinary failure: body %q line %q", body, line)
	}
}

// Owner restart rule, howto/restart-with-work-running.md "A worker a restart cut off" and "A worker
// whose terminal was lost": which session records pause an Automaton task, and which are run again.
func TestWhichLostWorkersPauseAnAutomatonTask(t *testing.T) {
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	claimed := time.Now()
	for i, tc := range []struct {
		name string
		s    session.Session
		want error
	}{
		{"terminal lost while running", session.Session{State: session.StateFailed, TerminalLost: true}, autonomouspkg.ErrWorkerTerminalLost},
		{"found by the finaliser", session.Session{State: session.StateKilled, TerminalLost: true}, autonomouspkg.ErrWorkerTerminalLost},
		{"gone at daemon start", session.Session{State: session.StateFailed, LostInRestart: true}, autonomouspkg.ErrWorkerTerminalLost},
		{"task typed, then lost", session.Session{State: session.StateFailed, TerminalLost: true, BackendFamily: "claude-code", DaemonDeliversTask: true, TaskDeliveredAt: &claimed}, autonomouspkg.ErrWorkerTerminalLost},
		{"task never typed", session.Session{State: session.StateFailed, TerminalLost: true, BackendFamily: "claude-code", DaemonDeliversTask: true}, autonomouspkg.ErrSessionKilledBeforeDelivery},
		{"ended by the shutdown", session.Session{State: session.StateKilled, LostInRestart: true, EndNote: "killed by daemon.shutdown: kill_sessions_on_exit is set"}, autonomouspkg.ErrWorkerTerminalLost},
		{"ended by the shutdown before the task was typed", session.Session{State: session.StateKilled, LostInRestart: true, BackendFamily: "claude-code", DaemonDeliversTask: true}, autonomouspkg.ErrSessionKilledBeforeDelivery},
		{"finished", session.Session{State: session.StateComplete}, nil},
		{"printed its completion line, then gone at start", session.Session{State: session.StateFailed, LostInRestart: true}, nil},
		{"failed on its own", session.Session{State: session.StateFailed}, nil},
	} {
		s := tc.s
		s.ID = fmt.Sprintf("bb%02d", i)
		s.FullID, s.Hostname, s.TmuxSession, s.UpdatedAt = "testhost-"+s.ID, "testhost", "cs-"+s.ID, time.Now()
		if err := mgr.SaveSession(&s); err != nil {
			t.Fatal(err)
		}
		done := strings.HasPrefix(tc.name, "printed its completion line")
		if done {
			s.LogFile = filepath.Join(t.TempDir(), "output.log")
			if err := os.WriteFile(s.LogFile, []byte("made-up work\nDATAWATCH_COMPLETE: made-up\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := mgr.SaveSession(&s); err != nil {
				t.Fatal(err)
			}
		}
		isDone, got := lostWorker(mgr, &s)
		if isDone != done {
			t.Errorf("%s: done = %v, want %v", tc.name, isDone, done)
		}
		if tc.want == nil && got != nil || tc.want != nil && !errors.Is(got, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, got, tc.want)
		}
		if tc.want == autonomouspkg.ErrSessionKilledBeforeDelivery && !strings.Contains(got.Error(), "nothing was done") {
			t.Errorf("%s: does not say why it runs again: %v", tc.name, got)
		}
		// Operator decision 2026-12-02 (restart cut-off): a restart's cut-off carries what is known
		// to the question; a terminal lost while datawatch runs is not one.
		var cut *autonomouspkg.RestartCutOff
		wantCut := s.LostInRestart && tc.want == autonomouspkg.ErrWorkerTerminalLost
		if errors.As(got, &cut) != wantCut {
			t.Errorf("%s: restart cut-off = %v, want %v", tc.name, !wantCut, wantCut)
		}
		if cut != nil && (!strings.Contains(cut.Records, "nothing it left shows it finished") || !strings.Contains(cut.Records, s.EndNote)) {
			t.Errorf("%s: records = %q", tc.name, cut.Records)
		}
	}
	if _, err := lostWorker(mgr, nil); err != nil {
		t.Errorf("no session: %v", err)
	}
}
