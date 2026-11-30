// The finish signal: a one-shot Claude Code or pi worker says it believes it is
// finished by writing the file named in DATAWATCH_FINISH_FILE. It ends the
// session the way a read completion line does, so the checks start; it says
// nothing about whether the work is done.

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func startSignalSession(t *testing.T, backend, task string, opts *StartOptions) (*Manager, *FakeTmux, *Session, *int) {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	mgr.SetLLMBackend(backend, func(_ context.Context, _, tmuxSession, _, _ string) error {
		return fake.NewSessionWithSize(tmuxSession, 80, 24)
	})
	completions := new(int)
	mgr.SetStateChangeHandler(func(s *Session, _ State) {
		if s.State == StateComplete {
			*completions++
		}
	})
	opts.Backend = backend
	sess, err := mgr.Start(context.Background(), task, "", t.TempDir(), opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(mgr.WaitBackground)
	return mgr, fake, sess, completions
}

// writeSignal writes the session's finish file, dated age ago.
func writeSignal(t *testing.T, mgr *Manager, sess *Session, text string, age time.Duration) {
	t.Helper()
	path := mgr.FinishSignalPath(sess)
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		t.Fatalf("write finish signal: %v", err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func stateOf(t *testing.T, mgr *Manager, sess *Session) State {
	t.Helper()
	got, ok := mgr.GetSession(sess.FullID)
	if !ok {
		t.Fatalf("session %s gone", sess.FullID)
	}
	return got.State
}

func envWasSet(fake *FakeTmux, tmuxSession, name string) bool {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, c := range fake.Calls {
		if c.Op != "set-env" || c.Session != tmuxSession {
			continue
		}
		for _, a := range c.Args {
			if a == name {
				return true
			}
		}
	}
	return false
}

func TestFinishSignalIsOfferedOnlyToOneShotClaudeAndPi(t *testing.T) {
	for _, tc := range []struct {
		backend string
		oneShot bool
		want    bool
	}{
		{"claude-code", true, true},
		{"pi", true, true},
		{"pi-prompt", true, true},
		{"claude-code", false, false},
		{"pi", false, false},
		{"test", true, false},
	} {
		opts := &StartOptions{OneShot: tc.oneShot, Model: "haiku"}
		mgr, fake, sess, _ := startSignalSession(t, tc.backend, "do it", opts)
		if tc.backend == "pi-prompt" {
			tc.want, tc.oneShot = true, true
		}
		if got := envWasSet(fake, sess.TmuxSession, FinishSignalEnv); got != tc.want {
			t.Errorf("%s one-shot=%v: %s set=%v, want %v", tc.backend, tc.oneShot, FinishSignalEnv, got, tc.want)
		}
		if tc.want {
			if fi, err := os.Stat(filepath.Dir(mgr.FinishSignalPath(sess))); err != nil || !fi.IsDir() {
				t.Errorf("%s: the finish file's folder is not there: %v", tc.backend, err)
			}
		}
	}
}

func TestFinishSignalEndsTheSessionAfterTheGraceNotBefore(t *testing.T) {
	mgr, fake, sess, completions := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateRunning {
		t.Fatalf("no signal: state = %s, want running", got)
	}
	writeSignal(t, mgr, sess, "added the flag", time.Second)
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateRunning {
		t.Fatalf("a signal 1s old: state = %s, want running (the worker is still writing its last message)", got)
	}
	if !mgr.FinishSignalled(sess.FullID) {
		t.Fatal("FinishSignalled = false as soon as the file is there, want true")
	}
	// An Automaton task names its worker by the short ID.
	if !mgr.FinishSignalled(sess.ID) {
		t.Fatalf("FinishSignalled(%q) = false for the short ID, want true", sess.ID)
	}
	writeSignal(t, mgr, sess, "added the flag", finishSignalGrace+time.Second)
	if got := mgr.ApplyFinishSignals(); len(got) != 1 || got[0] != sess.FullID {
		t.Fatalf("ApplyFinishSignals = %v, want [%s]", got, sess.FullID)
	}
	if got := stateOf(t, mgr, sess); got != StateComplete {
		t.Fatalf("state = %s, want complete", got)
	}
	mgr.ApplyFinishSignals()
	if *completions != 1 {
		t.Fatalf("completions = %d, want 1", *completions)
	}
	if fake.Count("kill") == 0 {
		t.Error("an ad-hoc one-shot's pane stays open after its finish signal")
	}
}

func TestFinishSignalLeavesATaskOwnedPaneToItsExecutor(t *testing.T) {
	mgr, fake, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true, PRDID: "prd1", TaskID: "t1"})
	before := fake.Count("kill")
	writeSignal(t, mgr, sess, "done", finishSignalGrace+time.Second)
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateComplete {
		t.Fatalf("state = %s, want complete so the checks start", got)
	}
	if fake.Count("kill") != before {
		t.Error("the signal closed a task-owned pane; its executor reads it after the session ends")
	}
}

func TestStopHookAfterTheSignalEndsAtOnceAndNeverAlone(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "claude-code", "do it", &StartOptions{OneShot: true, Model: "haiku", PRDID: "prd1", TaskID: "t1"})

	mgr.NoteHookBoardEvent(sess.FullID, "Stop")
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateRunning {
		t.Fatalf("Stop hook with no signal: state = %s, want running", got)
	}
	// A Stop that fired before the signal says nothing about the signal.
	writeSignal(t, mgr, sess, "done", 0)
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(mgr.FinishSignalPath(sess), later, later); err != nil {
		t.Fatal(err)
	}
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateRunning {
		t.Fatalf("Stop before the signal: state = %s, want running", got)
	}
	writeSignal(t, mgr, sess, "done", time.Second)
	mgr.NoteHookBoardEvent(sess.FullID, "Stop")
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateComplete {
		t.Fatalf("Stop after the signal: state = %s, want complete", got)
	}
}

func TestFinishSignalLeavesEndedAndUnfinishedRecordsAlone(t *testing.T) {
	for _, state := range []State{StateFailed, StateKilled, StateRateLimited} {
		mgr, _, sess, completions := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
		writeSignal(t, mgr, sess, "done", finishSignalGrace+time.Second)
		if err := mgr.SetState(sess.FullID, state); err != nil {
			t.Fatal(err)
		}
		mgr.ApplyFinishSignals()
		if got := stateOf(t, mgr, sess); got != state || *completions != 0 {
			t.Errorf("%s: state = %s, completions %d; want it unchanged", state, got, *completions)
		}
		if mgr.FinishSignalled(sess.FullID) {
			t.Errorf("%s: FinishSignalled = true", state)
		}
	}
}

// A second launch under the same record must not be ended by the first one's
// signal.
func TestFinishSignalFromAnEarlierLaunchIsRemoved(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	writeSignal(t, mgr, sess, "old", time.Hour)
	mgr.armFinishSignal(sess)
	if _, err := os.Stat(mgr.FinishSignalPath(sess)); !os.IsNotExist(err) {
		t.Fatalf("the earlier launch's finish file is still there: %v", err)
	}
}

// The completion line is often printed right after the signal. Only one of the
// two may finish the session.
func TestFinishSignalAndCompletionLineFinishOnce(t *testing.T) {
	mgr, _, sess, completions := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	writeSignal(t, mgr, sess, "done", finishSignalGrace+time.Second)
	release, ok := mgr.claimCompletion(sess.FullID)
	if !ok {
		t.Fatal("claim refused on an unclaimed session")
	}
	mgr.ApplyFinishSignals()
	completeOneShot(t, mgr, sess, "DATAWATCH_COMPLETE: done")
	if *completions != 0 || stateOf(t, mgr, sess) != StateRunning {
		t.Fatalf("a second finisher ran while one held the session: completions %d", *completions)
	}
	release()
	mgr.ApplyFinishSignals()
	completeOneShot(t, mgr, sess, "DATAWATCH_COMPLETE: done")
	if *completions != 1 {
		t.Fatalf("completions = %d, want 1", *completions)
	}
}

func TestFinishSignalTextIsTheCommitSummaryWhenNoLineWasRead(t *testing.T) {
	dir := t.TempDir()
	gitRunT(t, dir, "init", "-q", "-b", "main")
	gitRunT(t, dir, "config", "user.email", "test@example.com")
	gitRunT(t, dir, "config", "user.name", "Test")
	gitRunT(t, dir, "commit", "--allow-empty", "-q", "-m", "initial")
	mgr, fake := newTestManagerWithFake(t)
	mgr.SetLLMBackend("pi", func(_ context.Context, _, tmuxSession, projectDir, _ string) error {
		if err := os.WriteFile(filepath.Join(projectDir, "hello.txt"), []byte("hi\n"), 0o644); err != nil {
			t.Error(err)
		}
		return fake.NewSessionWithSize(tmuxSession, 80, 24)
	})
	sess, err := mgr.Start(context.Background(), "say hello", "", dir, &StartOptions{Backend: "pi", OneShot: true, Git: true, ValidateCommands: []string{"true"}})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(mgr.WaitBackground)
	writeSignal(t, mgr, sess, "wrote the greeting file", finishSignalGrace+time.Second)
	mgr.ApplyFinishSignals()
	got, _ := mgr.GetSession(sess.FullID)
	if got.CompletionSummary != "wrote the greeting file" {
		t.Fatalf("CompletionSummary = %q (commit %q), want the signal's text", got.CompletionSummary, got.CommitSHA)
	}
}

// A signal written while the daemon is down is still there when it is back.
func TestFinishSignalSurvivesADaemonRestart(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true, PRDID: "prd1", TaskID: "t1"})
	writeSignal(t, mgr, sess, "done", finishSignalGrace+time.Second)
	if err := mgr.store.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := NewManager("testhost", mgr.dataDir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	next.WithFakeTmux()
	if got := next.ApplyFinishSignals(); len(got) != 1 {
		t.Fatalf("after a restart ApplyFinishSignals = %v, want the signalled session", got)
	}
}
