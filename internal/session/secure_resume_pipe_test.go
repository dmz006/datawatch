//go:build !windows

// With encrypted logs, a run still going when datawatch comes back has its
// output recorded again, and its result is read as usual.

package session

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
)

const earlierMadeUp = "earlier made-up output"

func secureManager(t *testing.T, dir string, key []byte, fake *FakeTmux) *Manager {
	t.Helper()
	mgr, err := NewManager("testhost", dir, "/bin/echo", 0, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mgr.WaitBackground()
		_ = mgr.Close()
	})
	allowTestTemp(mgr)
	mgr.tmux = fake
	return mgr
}

func stopMonitors(m *Manager) {
	m.mu.Lock()
	for id, cancel := range m.monitors {
		cancel()
		delete(m.monitors, id)
	}
	m.mu.Unlock()
	m.bg.Wait()
}

func paneCat(t *testing.T, path, line string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	return f
}

func waitEncrypted(m *Manager, logFile, want string) bool {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if data, _ := m.encryptedLog(logFile); bytes.Contains(data, []byte(want)) {
			return true
		}
	}
	return false
}

func securePiRun(t *testing.T, oneShot bool) (mgr *Manager, dir string, key []byte, fake *FakeTmux, sess *Session, cat *os.File) {
	t.Helper()
	dir, key, fake = t.TempDir(), bytes.Repeat([]byte{7}, 32), NewFakeTmux()
	mgr = secureManager(t, dir, key, fake)
	sess, err := mgr.Start(context.Background(), "made-up task", "", t.TempDir(), &StartOptions{
		Backend: "pi", OneShot: oneShot,
		LaunchFn: func(_ context.Context, _, tmuxSession, _, _ string) error {
			return fake.NewSessionWithSize(tmuxSession, 80, 24)
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopMonitors(mgr)
	mgr.store.Mutate(func() { sess.State = StateRunning })
	cat = paneCat(t, sess.LogFile+".pipe", earlierMadeUp)
	time.Sleep(300 * time.Millisecond)
	return mgr, dir, key, fake, sess, cat
}

func TestStoppingDatawatchKeepsEarlierEncryptedOutput(t *testing.T) {
	mgr, _, _, _, sess, cat := securePiRun(t, false)
	defer cat.Close() //nolint:errcheck
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	if data, _ := mgr.encryptedLog(sess.LogFile); !bytes.Contains(data, []byte(earlierMadeUp)) {
		t.Fatalf("encrypted log after stop = %q, want the output printed before it", data)
	}
}

func TestARunStillGoingAfterARestartRecordsItsEncryptedOutputAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		oneShot bool
		state   State
		result  func(mark string) string
		want    State
		note    string
	}{
		"interactive exit 0": {false, StateRunning,
			func(mark string) string { return "DATAWATCH_COMPLETE: pi session ended" + mark }, StateComplete, "pi exited with status 0"},
		"one-shot exit 0": {true, StateRunning,
			func(mark string) string { return "DATAWATCH_COMPLETE: pi session ended" + mark }, StateComplete, "pi exited with status 0"},
		"interactive exit 4": {false, StateRunning,
			func(string) string { return "DATAWATCH_PI_FAILED: pi exited with status 4" }, StateFailed, "pi exited with status 4"},
		"waiting for input": {false, StateWaitingInput,
			func(mark string) string { return "DATAWATCH_COMPLETE: pi session ended" + mark }, StateComplete, "pi exited with status 0"},
		"stalled": {false, StateStalled,
			func(mark string) string { return "DATAWATCH_COMPLETE: pi session ended" + mark }, StateComplete, "pi exited with status 0"},
		"no success line": {false, StateRunning,
			func(string) string { return "DATAWATCH_COMPLETE: made up" }, StateFailed, "ended before it reported a result"},
	} {
		t.Run(name, func(t *testing.T) {
			first, dir, key, fake, sess, cat := securePiRun(t, tc.oneShot)
			first.store.Mutate(func() { sess.State = tc.state })
			if err := first.store.Save(sess); err != nil {
				t.Fatal(err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			_ = cat.Close()
			first.mu.Lock()
			old := first.encFIFOs[sess.FullID]
			delete(first.encFIFOs, sess.FullID)
			first.mu.Unlock()
			_ = old.Close()

			second := secureManager(t, dir, key, fake)
			ctx, cancel := context.WithCancel(context.Background())
			second.ResumeMonitors(ctx)
			cancel()
			stopMonitors(second)
			resumed, ok := second.store.Get(sess.FullID)
			if !ok {
				t.Fatal("run not loaded")
			}
			live := second.store.Snapshot(resumed)
			line := tc.result(llm.RunMark(live.RunToken))
			// With no new pipe the pane's output goes nowhere.
			if call := fake.LastCall("repipe"); len(call.Args) == 1 {
				if call.Args[0] != live.LogFile+".pipe" {
					t.Errorf("pane piped to %q, want the encrypting pipe", call.Args[0])
				} else {
					_ = paneCat(t, call.Args[0], line).Close()
					waitEncrypted(second, live.LogFile, line)
				}
			}
			if err := fake.KillSession(live.TmuxSession); err != nil {
				t.Fatal(err)
			}
			second.endProofRunIfGone(live.FullID)
			got := second.store.Snapshot(resumed)
			if got.State != tc.want || !strings.Contains(got.EndNote, tc.note) {
				t.Errorf("state=%s note=%q, want %s %q", got.State, got.EndNote, tc.want, tc.note)
			}
			out, err := second.TailOutput(live.FullID, 50)
			if err != nil || !strings.Contains(out, earlierMadeUp) || !strings.Contains(out, line) {
				t.Errorf("output=%q err=%v, want earlier and later output", out, err)
			}
			if plain, _ := os.ReadFile(live.LogFile); len(plain) != 0 {
				t.Errorf("plain log holds %q with encrypted logs on", plain)
			}
		})
	}
}

// A pipe that cannot be set up leaves the run alone: never a plain one.
func TestAFailedEncryptedRepipeNeverFallsBackToPlain(t *testing.T) {
	first, dir, key, fake, sess, cat := securePiRun(t, false)
	if err := first.store.Save(sess); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	_ = cat.Close()
	second := secureManager(t, dir, key, fake)
	fake.FailNextOp = map[string]int{"repipe": 1}
	ctx, cancel := context.WithCancel(context.Background())
	second.ResumeMonitors(ctx)
	cancel()
	stopMonitors(second)
	for _, call := range fake.CallsSnapshot() {
		if call.Op == "repipe" && call.Args[0] != sess.LogFile+".pipe" {
			t.Errorf("pane piped to %q", call.Args[0])
		}
	}
	second.mu.Lock()
	_, kept := second.encFIFOs[sess.FullID]
	second.mu.Unlock()
	if kept {
		t.Error("a pipe tmux refused is kept")
	}
}
