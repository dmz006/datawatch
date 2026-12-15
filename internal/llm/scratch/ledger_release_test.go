package scratch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "The modes": with cleanup_mode on, a path a removal cannot delete stays recorded and is reported as an error.
func TestEarlierPathThatCannotBeRemovedStaysRecorded(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	l := openLedger(t, t.TempDir())
	const sid = "cs-host-ee02"

	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(locked, "datawatch-earlier-"+sid)
	if err := os.WriteFile(stuck, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	row := ownership.Row{
		Kind: ownership.KindFolder, Name: stuck,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: sid},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: rowPlace, Actor: "system"},
	}
	if _, err := l.Register(row); err != nil {
		t.Fatal(err)
	}

	removed, errs := ReleaseSession(sid)

	if len(errs) != 1 || removed != 0 {
		t.Fatalf("removed = %d, errs = %v; want 0 removed and one error", removed, errs)
	}
	if got := sessionRows(sid); len(got) != 1 || got[0].Name != stuck {
		t.Fatalf("session rows after the failed removal = %d, want the stuck path still recorded", len(got))
	}
}

// Source: docs/operations.md "The modes": an earlier path that is already gone is forgotten and not counted as removed.
func TestEarlierPathAlreadyGoneIsNotCountedRemoved(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	l := openLedger(t, t.TempDir())
	const sid = "cs-host-ee03"
	gone := filepath.Join(t.TempDir(), "datawatch-gone-"+sid)
	row := ownership.Row{
		Kind: ownership.KindFolder, Name: gone,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: sid},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: rowPlace, Actor: "system"},
	}
	if _, err := l.Register(row); err != nil {
		t.Fatal(err)
	}

	removed, errs := ReleaseSession(sid)

	if len(errs) != 0 || removed != 0 {
		t.Fatalf("removed = %d, errs = %v; want nothing removed and no error", removed, errs)
	}
}
