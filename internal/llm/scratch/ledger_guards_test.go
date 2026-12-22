package scratch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a session's rows are the folders datawatch recorded for it, not other rows.
func TestSessionRowsLeavesOutOtherRowsAndRemovedOnes(t *testing.T) {
	l := openLedger(t, t.TempDir())
	const sid = "cs-host-ee01"
	recorded := filepath.Join(t.TempDir(), "datawatch-kept-"+sid)
	RecordPath(sid, recorded)

	owner := ownership.Ref{Level: ownership.LevelSession, ID: sid}
	foreign := ownership.Row{
		Kind: ownership.KindFolder, Name: "/elsewhere/foreign", Owner: owner,
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "other.place", Actor: "system"},
	}
	if _, err := l.Register(foreign); err != nil {
		t.Fatal(err)
	}
	gone := foreign
	gone.Name = "/elsewhere/gone"
	gone.CreatedBy.Place = rowPlace
	made, err := l.Register(gone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.End(made.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Remove(made.ID, ownership.Evidence{}); err != nil {
		t.Fatal(err)
	}

	got := sessionRows(sid)
	if len(got) != 1 || got[0].Name != recorded {
		var names []string
		for _, r := range got {
			names = append(names, r.Name)
		}
		t.Fatalf("session rows = %v, want only %s", names, recorded)
	}
}

// Source: docs/operations.md "The modes": a recorded path that could not be removed is reported once, not twice.
func TestRecordedPathThatStaysIsReportedOnce(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	openLedger(t, t.TempDir())
	const sid = "cs-host-ff01"

	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(locked, "datawatch-stuck-"+sid)
	if err := os.WriteFile(stuck, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordPath(sid, stuck)
	// A directory without write permission keeps its files: the removal fails.
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	_, errs := ReleaseSession(sid)

	if len(errs) != 1 {
		t.Fatalf("errors = %v, want exactly one", errs)
	}
}
