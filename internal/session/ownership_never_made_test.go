package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a session folder that could not be made is recorded as never made.
func TestSessionFolderThatCannotBeMadeIsRecordedNeverMade(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })

	dataDir := t.TempDir()
	// A file where the sessions folder should be makes MkdirAll fail.
	if err := os.WriteFile(filepath.Join(dataDir, "sessions"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newTrackerTestSession("0c3d")
	if _, err := NewTracker(dataDir, sess); err == nil {
		t.Fatal("NewTracker over a file: want an error")
	}
	rows := l.Under(ownership.LevelSession, sess.FullID)
	if len(rows) != 1 || rows[0].State != ownership.StateRemoved || rows[0].Evidence.Reason != "never made" {
		t.Fatalf("rows = %+v, want one removed row with reason never made", rows)
	}
}
