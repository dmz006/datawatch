package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": what datawatch creates, who owns it and when it ends.
func TestSessionFolderHasARow(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })

	m := newTestManager(t)
	m.dataDir = t.TempDir()
	m.cfg = &config.Config{}
	m.cfg.Session.SessionRetentionDays = 90
	m.PruneSessionFolders(time.Now())

	sess := newTrackerTestSession("0a1b")
	sess.PRDID, sess.TaskID = "a1", "t1"
	tr, err := NewTracker(m.dataDir, sess)
	if err != nil {
		t.Fatalf("new tracker: %v", err)
	}

	rows := l.Under(ownership.LevelSession, sess.FullID)
	if len(rows) != 1 {
		t.Fatalf("rows owned by the session = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Kind != ownership.KindFolder || r.Name != tr.SessionDir() || r.State != ownership.StateAlive {
		t.Errorf("row = %s %q %s, want an alive folder row for %q", r.Kind, r.Name, r.State, tr.SessionDir())
	}
	if want := (ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: 90}); r.EndsWhen != want {
		t.Errorf("ends when = %+v, want %+v", r.EndsWhen, want)
	}
	if got := l.Under(ownership.LevelAutomaton, "a1"); len(got) != 1 || got[0].ID != r.ID {
		t.Errorf("rows under the Automaton = %d, want the session folder", len(got))
	}
	if got := l.Under(ownership.LevelTask, "t1"); len(got) != 1 {
		t.Errorf("rows under the task = %d, want 1", len(got))
	}

	sess.State, sess.UpdatedAt = StateComplete, time.Now().Add(-365*24*time.Hour)
	if err := m.store.Save(sess); err != nil {
		t.Fatalf("save: %v", err)
	}
	m.pruneRemoveAll = func(string) error { return os.ErrPermission }
	m.PruneSessionFolders(time.Now())
	if got := l.Under(ownership.LevelSession, sess.FullID); got[0].State != ownership.StateAlive {
		t.Errorf("state after a failed removal = %s, want %s", got[0].State, ownership.StateAlive)
	}
	m.pruneRemoveAll = nil
	if removed := m.PruneSessionFolders(time.Now()); len(removed) != 1 {
		t.Fatalf("pruned = %v, want the one session", removed)
	}
	if _, err := os.Stat(filepath.Join(m.dataDir, "sessions", sess.FullID)); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
	r = l.Under(ownership.LevelSession, sess.FullID)[0]
	if r.State != ownership.StateRemoved || r.RemovedAt == nil || r.Evidence.Bytes <= 0 {
		t.Errorf("row after pruning = %s, %d bytes, want removed with its size", r.State, r.Evidence.Bytes)
	}
}

// Source: docs/config-reference.yaml: session_retention_days: 30, the value used when the setting is unset.
func TestSessionFolderRowUsesTheDefaultRetention(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	prev := rowRetentionDays.Load()
	rowRetentionDays.Store(0)
	t.Cleanup(func() { ownership.SetDefault(nil); rowRetentionDays.Store(prev) })

	sess := newTrackerTestSession("0a1c")
	if _, err := NewTracker(t.TempDir(), sess); err != nil {
		t.Fatal(err)
	}
	rows := l.Under(ownership.LevelSession, sess.FullID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if want := (ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: defaultSessionRetentionDays}); rows[0].EndsWhen != want {
		t.Errorf("ends when = %+v, want %+v", rows[0].EndsWhen, want)
	}
}

// Source: docs/operations.md "Ownership ledger": a removed session folder's row keeps the evidence of what the folder held.
func TestFolderBytesCountsFilesNotFolders(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.txt"), make([]byte, 50), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := folderBytes(dir); got != 150 {
		t.Fatalf("folder bytes = %d, want 150 (the two files, no folder entries)", got)
	}
}
