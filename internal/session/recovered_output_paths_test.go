package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A hard kill can lose a session record that was not flushed yet. The record is
// then rebuilt from session.json, which is written before the session has its
// log file. The rebuilt record must still name the session folder and its
// output.log, so the output is piped there again and can be read.
func TestRecoveredSessionRecordKeepsItsOutput(t *testing.T) {
	data := t.TempDir()
	// What a session start leaves on disk before its record is first flushed:
	// the folder and session.json from NewTracker, and the piped output.
	sess := &Session{ID: "aa01", FullID: "testhost-aa01", TmuxSession: "cs-aa01",
		Hostname: "testhost", State: StateRunning, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	tracker, err := NewTracker(data, sess)
	if err != nil {
		t.Fatalf("NewTracker: %v", err)
	}
	line := "DATAWATCH_COMPLETE: pi done\n"
	if err := os.WriteFile(tracker.OutputLogPath(), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager("testhost", data, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	allowTestTemp(mgr)
	fake := mgr.WithFakeTmux()
	_ = fake.NewSessionWithSize("cs-aa01", 80, 24)

	got, ok := mgr.GetSession("testhost-aa01")
	if !ok {
		t.Fatal("the lost record was not rebuilt")
	}
	wantLog := filepath.Join(data, "sessions", "testhost-aa01", "output.log")
	if got.LogFile != wantLog || got.TrackingDir != filepath.Dir(wantLog) {
		t.Errorf("rebuilt record log_file=%q tracking_dir=%q, want %q and its folder", got.LogFile, got.TrackingDir, wantLog)
	}
	out, err := mgr.TailOutput("testhost-aa01", 500)
	if err != nil || !strings.Contains(out, "DATAWATCH_COMPLETE: pi done") {
		t.Errorf("TailOutput = %q, %v; want the recorded completion line", out, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.ResumeMonitors(ctx)
	piped := ""
	for _, c := range fake.Calls {
		if c.Op == "repipe" {
			piped = strings.Join(c.Args, " ")
		}
	}
	if !strings.Contains(piped, wantLog) {
		t.Errorf("output re-piped with %q, want %q", piped, wantLog)
	}
}

// `datawatch session import` names the session folder and its output.log only
// for a folder in this daemon's own session storage. A folder from outside it
// is added with the paths its session.json states, here none. A session folder
// that is itself a link is not storage, wherever the link leads.
func TestImportSessionDirKeepsItsOutput(t *testing.T) {
	for _, tc := range []struct {
		name           string
		inside, linked bool
	}{
		{name: "outside session storage"},
		{name: "inside session storage", inside: true},
		{name: "session folder is a link to outside", linked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			root := t.TempDir()
			if tc.inside {
				root = mgr.DataDir()
			}
			sess := &Session{ID: "bb02", FullID: "testhost-bb02", Hostname: "testhost",
				State: StateComplete, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			tracker, err := NewTracker(root, sess)
			if err != nil {
				t.Fatalf("NewTracker: %v", err)
			}
			if err := os.WriteFile(tracker.OutputLogPath(), []byte("out\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			dir := tracker.SessionDir()
			if tc.linked {
				own := filepath.Join(mgr.DataDir(), "sessions", sess.FullID)
				if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dir, own); err != nil {
					t.Fatal(err)
				}
				dir = own
			}
			got, imported, err := mgr.ImportSessionDir(dir)
			if err != nil || !imported {
				t.Fatalf("ImportSessionDir: imported=%v err=%v", imported, err)
			}
			wantLog, wantDir := "", ""
			if tc.inside {
				wantLog, wantDir = tracker.OutputLogPath(), tracker.SessionDir()
			}
			if got.LogFile != wantLog || got.TrackingDir != wantDir {
				t.Errorf("imported record log_file=%q tracking_dir=%q, want %q and %q", got.LogFile, got.TrackingDir, wantLog, wantDir)
			}
		})
	}
}

// A finished one-shot session never waits for input. After a restart, the
// leftover shell prompt must not undo the completion the recovery capture read
// from the pane: the Automaton's checks wait for that state.
func TestFinishedOneShotIsNotPutBackToWaitingByAShellPrompt(t *testing.T) {
	for _, state := range []State{StateComplete, StateFailed, StateKilled} {
		mgr, _ := newTestManagerWithFake(t)
		_ = mgr.SaveSession(&Session{ID: "cc03", FullID: "testhost-cc03", TmuxSession: "cs-cc03",
			Hostname: "testhost", State: state, OneShot: true, UpdatedAt: time.Now()})
		moved := mgr.tryTransitionToWaiting("testhost-cc03", "user@host:~/p$", "", nil, true)
		got, _ := mgr.GetSession("testhost-cc03")
		if moved || got.State != state {
			t.Errorf("%s: moved=%v state=%s; a finished one-shot session must keep its state", state, moved, got.State)
		}
	}
}
