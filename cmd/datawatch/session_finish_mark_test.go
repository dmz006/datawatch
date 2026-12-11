package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
)

// Design piece 66: the finish signal reaches the state fact by the full and the short id; a session
// without the signal file, and an unknown id, have no mark.
func TestFinishSignalReachesTheStateFact(t *testing.T) {
	mgr, _ := adapterManager(t)
	a := &daemonSessions{mgr: mgr}
	ctx := context.Background()

	signalled := adapterRecord(t, mgr, "fs01", "working\n", session.Session{
		State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-fs01", OneShot: true})
	path := mgr.FinishSignalPath(signalled)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("done"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{signalled.FullID, signalled.ID} {
		f, err := a.Facts(ctx, sessionfacts.Handle{ID: id})
		if err != nil {
			t.Fatalf("signalled session by %q: %v", id, err)
		}
		if !f.State.FinishSignalled.Set {
			t.Errorf("signalled session by %q has no finish mark", id)
		}
	}

	quiet := adapterRecord(t, mgr, "fs02", "working\n", session.Session{
		State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-fs02", OneShot: true})
	for _, id := range []string{quiet.FullID, quiet.ID} {
		f, err := a.Facts(ctx, sessionfacts.Handle{ID: id})
		if err != nil {
			t.Fatalf("session without a signal by %q: %v", id, err)
		}
		if f.State.FinishSignalled.Set {
			t.Errorf("session without a signal by %q has a finish mark", id)
		}
	}

	if _, err := a.Facts(ctx, sessionfacts.Handle{ID: "unknown-fs99"}); err == nil {
		t.Error("an unknown session has facts, want an error that the wait reads as not signalled")
	}
}

// The task wait reads the finish signal from the state fact, not from the session manager.
func TestTaskWaitAsksTheFactForTheFinishSignal(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "mgr.FinishSignalled(") {
		t.Error("main.go still calls FinishSignalled on the session manager")
	}
	if !strings.Contains(string(src), "engineSessions.Facts(") {
		t.Error("main.go does not ask the state fact for the finish signal")
	}
}
