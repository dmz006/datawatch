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

// Source: docs/operations.md, "Ownership ledger": nothing else is removed because of the ledger.
func TestReleaseLeavesOtherPlacesRowsAlone(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	l := openLedger(t, t.TempDir())
	sid := "cs-host-ff10"

	ownDir := t.TempDir()
	own := filepath.Join(ownDir, "datawatch-pi-task-ff10.txt")
	if err := os.WriteFile(own, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordPath(sid, own)

	foreignDir := t.TempDir()
	foreign := filepath.Join(foreignDir, "datawatch-session-ff10")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Register(ownership.Row{
		Kind:      ownership.KindFolder,
		Name:      foreign,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: sid},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "session.Tracker"},
	}); err != nil {
		t.Fatal(err)
	}

	removed, errs := ReleaseSession(sid)
	if removed != 1 || len(errs) != 0 {
		t.Fatalf("ReleaseSession = %d removed, %v; want only the session's own path", removed, errs)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Errorf("the session's own path survived: %v", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("the other place's folder was removed by the session release: %v", err)
	}
	rows := l.Under(ownership.LevelSession, sid)
	for _, r := range rows {
		if r.Name == foreign && r.State != ownership.StateAlive {
			t.Errorf("the other place's row moved to %s", r.State)
		}
	}
}

// Source: docs/operations.md, "Ownership ledger": a row's state is alive, ended, removed or work to keep; release acts on rows the ledger still lists.
func TestReleaseSkipsRowsAlreadyRemoved(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	openLedger(t, t.TempDir())
	sid := "cs-host-ff11"

	dir := t.TempDir()
	p := filepath.Join(dir, "datawatch-pi-task-ff11.txt")
	if err := os.WriteFile(p, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordPath(sid, p)
	ForgetPath(p)

	removed, errs := ReleaseSession(sid)
	if removed != 0 || len(errs) != 0 {
		t.Fatalf("ReleaseSession = %d removed, %v; want none: the row is already removed", removed, errs)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("the leftover of an already-removed row was removed: %v", err)
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, the sweep paragraph: a path the file system refuses is left in place and counted as skipped, not as a failure — the release pass must not retry it in the same pass.
func TestReleaseCountsARefusedPathOnce(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeOn })
	t.Cleanup(func() { SetCleanupMode(nil) })
	openLedger(t, t.TempDir())
	sid := "cs-host-ff12"

	dir := t.TempDir()
	ok := filepath.Join(dir, "datawatch-pi-task-ff12.txt")
	if err := os.WriteFile(ok, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := "/does/not/matter/\x00bad" // Lstat hard error: a deterministic refusal

	RecordPath(sid, ok)
	RecordPath(sid, refused)

	removed, errs := ReleaseSession(sid)
	if removed != 1 || len(errs) != 1 {
		t.Fatalf("ReleaseSession = %d removed, %d refusals; want 1 removed, the refused path counted once", removed, len(errs))
	}
}
