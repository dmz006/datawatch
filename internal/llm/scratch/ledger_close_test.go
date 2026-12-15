package scratch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "The modes": closing a path's rows ends only the rows the scratch package made.
func TestCloseRowsLeavesFolderRowsOfOtherPlaces(t *testing.T) {
	l := openLedger(t, t.TempDir())
	dir := filepath.Join(t.TempDir(), "shared")
	foreign := ownership.Row{
		Kind: ownership.KindFolder, Name: dir,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: "cs-host-ee04"},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "other.place", Actor: "system"},
	}
	if _, err := l.Register(foreign); err != nil {
		t.Fatal(err)
	}

	closeRows(dir)

	got := l.Under(ownership.LevelSession, "cs-host-ee04")
	if len(got) != 1 || got[0].State != ownership.StateAlive {
		t.Fatalf("rows = %d, want one row of another place left alive", len(got))
	}
}

// Source: docs/operations.md "The modes": a path that is already gone counts as released, and a missing path is not an error.
func TestRemovePathOfMissingPathIsNotAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "datawatch-missing")
	if err := removePath(missing); err != nil {
		t.Fatalf("removePath(missing) = %v, want nil", err)
	}
}

// Source: docs/operations.md "The modes": a path whose parent is a file cannot be checked, and the error is returned.
func TestRemovePathUnderAFileReturnsTheError(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removePath(filepath.Join(parent, "datawatch-child")); err == nil {
		t.Fatal("removePath under a file: want an error")
	}
}
