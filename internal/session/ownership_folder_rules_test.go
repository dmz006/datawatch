package session

import (
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a session folder with no retention set ends after the default days.
func TestSessionFolderRowUsesTheDefaultRetentionWhenUnset(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	prev := rowRetentionDays.Load()
	rowRetentionDays.Store(0)
	t.Cleanup(func() { rowRetentionDays.Store(prev) })

	sess := newTrackerTestSession("0d4e")
	if _, err := NewTracker(t.TempDir(), sess); err != nil {
		t.Fatal(err)
	}

	rows := l.Under(ownership.LevelSession, sess.FullID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	want := ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: defaultSessionRetentionDays}
	if rows[0].EndsWhen != want {
		t.Fatalf("ends when = %+v, want %+v", rows[0].EndsWhen, want)
	}
}

// Source: docs/operations.md "Ownership ledger": a folder already recorded is not recorded a second time.
func TestRegisterSessionFolderRecordsAFolderOnce(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })

	sess := newTrackerTestSession("0e5f")
	dir := t.TempDir()
	if id := registerSessionFolder(dir, sess); id == "" {
		t.Fatal("first registration returned no row id")
	}
	if id := registerSessionFolder(dir, sess); id != "" {
		t.Fatalf("second registration returned row id %q, want none", id)
	}
	if got := l.Under(ownership.LevelSession, sess.FullID); len(got) != 1 {
		t.Fatalf("rows = %d, want 1", len(got))
	}
}
