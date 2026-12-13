package main

import (
	"context"
	"os"
	"path/filepath"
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

// Design piece 66: the task wait reads the finish signal from the state fact, and only the written signal file marks a worker finished.
func TestTaskWaitAsksTheFactForTheFinishSignal(t *testing.T) {
	mgr, _ := adapterManager(t)
	a := &daemonSessions{mgr: mgr}
	ctx := context.Background()

	rec := adapterRecord(t, mgr, "fs03", "working\n", session.Session{
		State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-fs03", OneShot: true})
	if workerSignalledFinish(ctx, a, rec.FullID) {
		t.Error("a session without the signal file reads as signalled")
	}
	path := mgr.FinishSignalPath(rec)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("done"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !workerSignalledFinish(ctx, a, rec.FullID) {
		t.Error("a session with the signal file does not read as signalled")
	}
	if workerSignalledFinish(ctx, a, "unknown-fs98") {
		t.Error("an unknown session reads as signalled")
	}
}
