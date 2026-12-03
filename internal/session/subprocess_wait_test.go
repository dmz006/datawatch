package session

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// WaitBackground's contract, broken in the 9.188.0 release trial: nothing of a finished
// subprocess session still writes under the data folder after it returns.
func TestWaitBackgroundCoversTheCloseOutOfASubprocessSession(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	release := make(chan struct{})
	mgr.SetStateChangeHandler(func(s *Session, _ State) {
		if s.State == StateComplete {
			<-release
		}
	})
	var closedOut atomic.Bool
	mgr.SetOnSessionEnd(func(*Session) { closedOut.Store(true) })
	sess, err := mgr.Start(context.Background(), "exit 0", "", t.TempDir(), &StartOptions{Subprocess: true, OneShot: true})
	if err != nil {
		t.Fatal(err)
	}
	otWait(t, "the subprocess to end", func() bool {
		s, ok := mgr.GetSession(sess.FullID)
		return ok && mgr.store.Snapshot(s).State == StateComplete
	})
	returned := make(chan struct{})
	go func() {
		mgr.WaitBackground()
		close(returned)
	}()
	select {
	case <-returned:
		close(release)
		t.Fatal("WaitBackground returned while the finished session was still being closed out")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	<-returned
	if !closedOut.Load() {
		t.Fatal("WaitBackground returned before the session end was delivered")
	}
}

// docs/datawatch-definitions.md "Runner registry" and the rule that a restart never
// impacts work: a stop neither waits for a running subprocess nor changes its record.
func TestAStopDoesNotWaitForARunningSubprocess(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	dir := t.TempDir()
	finish := func() { _ = os.WriteFile(filepath.Join(dir, "finish"), nil, 0o600) }
	t.Cleanup(finish)
	sess, err := mgr.Start(context.Background(), "until [ -e finish ]; do sleep 0.05; done", "", dir,
		&StartOptions{Subprocess: true, OneShot: true})
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan error, 1)
	go func() {
		mgr.WaitBackground()
		returned <- mgr.Close()
	}()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stop waited for the running subprocess")
	}
	s, ok := mgr.GetSession(sess.FullID)
	if !ok {
		t.Fatal("session gone")
	}
	if got := mgr.store.Snapshot(s); got.State != StateRunning || got.EndedAt != nil {
		t.Fatalf("record after the stop: state=%s ended=%v", got.State, got.EndedAt)
	}
	finish()
	otWait(t, "the subprocess to end", func() bool {
		s, ok := mgr.GetSession(sess.FullID)
		return ok && mgr.store.Snapshot(s).State == StateComplete
	})
	mgr.WaitBackground()
}
