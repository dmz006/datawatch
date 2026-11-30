package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// TestSessionStatusLoggedAfterReload covers the restart case (uw-14): a
// session saved by a store with no log attached has no recorded last
// state. A second store opened on the same file — the way a daemon
// restart loads the sessions from disk and then sets the log — must still
// record that session's first post-attach state change, with the old
// state it loaded and the new state the save writes.
func TestSessionStatusLoggedAfterReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.json")

	first, err := NewStore(path, WithFlushInterval(0))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{ID: "h2", FullID: "host-h2", State: StateRunning, Task: "seed"}
	if err := first.Save(sess); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first store: %v", err)
	}

	reloaded, err := NewStore(path, WithFlushInterval(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reloaded.Close() })

	log, err := statuslog.Open(filepath.Join(dir, "session-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	reloaded.SetStatusLog(log)

	got, ok := reloaded.Get(sess.FullID)
	if !ok {
		t.Fatal("reloaded store does not hold the session")
	}
	got.State = StateWaitingInput
	if err := reloaded.Save(got); err != nil {
		t.Fatalf("state-change save after reload: %v", err)
	}

	es, err := log.History(statuslog.LevelSession, sess.FullID, 0, 0)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(es) != 1 {
		t.Fatalf("post-reload state change should append exactly one entry, got %d: %+v", len(es), es)
	}
	if es[0].OldValue != string(StateRunning) || es[0].NewValue != string(StateWaitingInput) {
		t.Fatalf("entry should be %q -> %q, got %q -> %q",
			StateRunning, StateWaitingInput, es[0].OldValue, es[0].NewValue)
	}
}

// TestSessionStatusLogged covers the optional session state history (uw-14):
// with a history log attached to the store (SetStatusLog), a state change
// that Save made succeed appends exactly one entry; saving the same state
// appends none; stall and recovery appends one each; a failed save appends
// none and leaves the recorded state untouched, so the next save records
// the transition again.
func TestSessionStatusLogged(t *testing.T) {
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

	sess := &Session{ID: "h1", FullID: "host-h1", State: StateRunning, Task: "seed"}

	entries := func() []statuslog.Entry {
		es, err := log.History(statuslog.LevelSession, sess.FullID, 0, 0)
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		return es
	}

	// A brand-new session has no last saved state, so the first save has
	// nothing it could have changed and records nothing.
	if err := store.Save(sess); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if got := entries(); len(got) != 0 {
		t.Fatalf("first save should record nothing, got %d entries: %+v", len(got), got)
	}

	// Same state again, other fields changed: a real write, still no entry.
	sess.Task = "still running"
	if err := store.Save(sess); err != nil {
		t.Fatalf("same-state save: %v", err)
	}
	if got := entries(); len(got) != 0 {
		t.Fatalf("same-state save should record nothing, got %d entries: %+v", len(got), got)
	}

	// A state change appends exactly one entry, old and new state as values.
	sess.State = StateWaitingInput
	if err := store.Save(sess); err != nil {
		t.Fatalf("state-change save: %v", err)
	}
	got := entries()
	if len(got) != 1 {
		t.Fatalf("state change should append one entry, got %d: %+v", len(got), got)
	}
	if got[0].OldValue != string(StateRunning) || got[0].NewValue != string(StateWaitingInput) {
		t.Fatalf("first entry should be %q -> %q, got %q -> %q",
			StateRunning, StateWaitingInput, got[0].OldValue, got[0].NewValue)
	}

	// Going stalled appends one, and coming back appends one.
	sess.State = StateStalled
	if err := store.Save(sess); err != nil {
		t.Fatalf("stall save: %v", err)
	}
	if got := entries(); len(got) != 2 {
		t.Fatalf("stall should append one entry, got %d total", len(got))
	}
	sess.State = StateRunning
	if err := store.Save(sess); err != nil {
		t.Fatalf("recovery save: %v", err)
	}
	if got := entries(); len(got) != 3 {
		t.Fatalf("recovery should append one entry, got %d total", len(got))
	}

	// A failed save appends nothing and leaves the recorded state alone.
	blk := blockRecordWrite(t, store, sess.FullID)
	sess.State = StateFailed
	if err := store.Save(sess); err == nil {
		blk()
		t.Fatal("save was expected to fail")
	}
	blk()
	if got := entries(); len(got) != 3 {
		t.Fatalf("failed save should append nothing, got %d entries: %+v", len(got), got)
	}

	// Nothing moved, so the same transition is recorded when the save lands.
	if err := store.Save(sess); err != nil {
		t.Fatalf("retry save: %v", err)
	}
	got = entries()
	if len(got) != 4 {
		t.Fatalf("retry should record the transition, got %d total: %+v", len(got), got)
	}
	if got[3].OldValue != string(StateRunning) || got[3].NewValue != string(StateFailed) {
		t.Fatalf("retry entry should be %q -> %q, got %q -> %q",
			StateRunning, StateFailed, got[3].OldValue, got[3].NewValue)
	}
}

// blockRecordWrite makes the store's next write of the session's record
// file (or its file in the legacy layout) fail, whether the test runs as
// root or as a regular user: it replaces the target with a non-empty
// directory, and the atomic rename onto it is refused. It returns a
// function that restores the layout.
func blockRecordWrite(t *testing.T, s *Store, fullID string) func() {
	t.Helper()
	var target string
	if s.records {
		target = s.recordPath(fullID)
	} else {
		target = s.path
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove %s: %v", target, err)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", target, err)
	}
	if err := os.WriteFile(filepath.Join(target, "block"), []byte("uw-14"), 0o600); err != nil {
		t.Fatalf("fill block dir: %v", err)
	}
	return func() { _ = os.RemoveAll(target) }
}
