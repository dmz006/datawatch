package session

import (
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// TestDetachingStatusLogClearsRememberedStates proves that detaching the
// session history log (SetStatusLog(nil)) forgets every remembered last
// state, as its doc comment promises, so a later attach starts fresh. Removing
// the clear from SetStatusLog makes this test fail.
func TestDetachingStatusLogClearsRememberedStates(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "sessions.json"), WithFlushInterval(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	log, err := statuslog.Open(filepath.Join(dir, "session-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })

	store.SetStatusLog(log)
	if err := store.Save(&Session{ID: "d1", FullID: "host-d1", State: StateRunning, Task: "seed"}); err != nil {
		t.Fatalf("save while attached: %v", err)
	}
	if _, ok := store.lastState["host-d1"]; !ok {
		t.Fatal("attached store should remember the saved session's state")
	}

	store.SetStatusLog(nil)
	if n := len(store.lastState); n != 0 {
		t.Fatalf("after detach, %d remembered states are left, want 0: %v", n, store.lastState)
	}
}
