package scratch

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/gitguard"
	"github.com/dmz006/datawatch/internal/ownership"
)

func openLedger(t *testing.T, dir string) *ownership.Ledger {
	t.Helper()
	l, err := ownership.Open(dir, nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	return l
}

// A restart loses the in-memory record and reads the ledger again from the data folder.
func restart(t *testing.T, dir string) *ownership.Ledger {
	t.Helper()
	mu.Lock()
	clear(byPath)
	clear(bySess)
	clear(endedAt)
	mu.Unlock()
	return openLedger(t, dir)
}

func launchPaths(t *testing.T, session string) []string {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "datawatch-launch-"+session)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "datawatch-pi-task-"+session+".txt")
	if err := os.WriteFile(file, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordPath(session, folder)
	RecordPath(session, file)
	paths := []string{folder, file}
	slices.Sort(paths)
	return paths
}

// Source: docs/operations.md "Ownership ledger", the record on disk of what datawatch creates.
func TestRecordedPathsSurviveARestart(t *testing.T) {
	data := t.TempDir()
	openLedger(t, data)
	want := launchPaths(t, "cs-host-aa01")

	l := restart(t, data)

	if got := Paths("cs-host-aa01"); !slices.Equal(got, want) {
		t.Fatalf("paths after restart = %v, want %v", got, want)
	}
	rows := l.Under(ownership.LevelSession, "cs-host-aa01")
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Kind != ownership.KindFolder || r.State != ownership.StateAlive {
			t.Errorf("row %s: kind %s state %s, want folder alive", r.Name, r.Kind, r.State)
		}
	}
}

func states(l *ownership.Ledger, session string) []ownership.State {
	var out []ownership.State
	for _, r := range l.Under(ownership.LevelSession, session) {
		out = append(out, r.State)
	}
	return out
}

// Source: docs/operations.md "The modes" of cleanup_mode: report records what it would remove, off removes nothing.
func TestAfterRestartReleaseRemovesOnlyWhenCleanupIsOn(t *testing.T) {
	mode := ""
	SetCleanupMode(func() string { return mode })
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { SetCleanupMode(nil); log.SetOutput(os.Stderr) })

	for i, m := range []string{config.CleanupModeOff, config.CleanupModeReport, config.CleanupModeOn} {
		mode = m
		session := "cs-host-bb0" + string(rune('1'+i))
		data := t.TempDir()
		openLedger(t, data)
		paths := launchPaths(t, session)
		l := restart(t, data)
		logged.Reset()

		removed, errs := ReleaseSession(session)

		if len(errs) != 0 {
			t.Fatalf("%s: errors %v", m, errs)
		}
		wantRemoved, wantState := 0, ownership.StateEnded
		if m == config.CleanupModeOn {
			wantRemoved, wantState = 2, ownership.StateRemoved
		}
		if removed != wantRemoved {
			t.Errorf("%s: removed %d, want %d", m, removed, wantRemoved)
		}
		for _, p := range paths {
			_, err := os.Lstat(p)
			if gone := os.IsNotExist(err); gone != (m == config.CleanupModeOn) {
				t.Errorf("%s: %s gone = %v", m, p, gone)
			}
			listed := strings.Contains(logged.String(), "would remove "+p)
			if listed != (m == config.CleanupModeReport) {
				t.Errorf("%s: %s listed as would remove = %v", m, p, listed)
			}
		}
		if got := states(l, session); !slices.Equal(got, []ownership.State{wantState, wantState}) {
			t.Errorf("%s: row states %v, want %s", m, got, wantState)
		}
	}
}

// Source: docs/operations.md "Two passes": a session's scratch files are removed when the session ends.
func TestReleaseOfThisRunsPathsDoesNotWaitForCleanupMode(t *testing.T) {
	SetCleanupMode(func() string { return config.CleanupModeReport })
	t.Cleanup(func() { SetCleanupMode(nil) })
	l := openLedger(t, t.TempDir())
	paths := launchPaths(t, "cs-host-cc01")

	removed, errs := ReleaseSession("cs-host-cc01")

	if removed != 2 || len(errs) != 0 {
		t.Fatalf("removed %d, errors %v; want 2 and none", removed, errs)
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there", p)
		}
	}
	want := []ownership.State{ownership.StateRemoved, ownership.StateRemoved}
	if got := states(l, "cs-host-cc01"); !slices.Equal(got, want) {
		t.Errorf("row states %v, want removed", got)
	}
}

// Source: docs/operations.md "Ownership ledger"; the guard folder keeps its own owner file.
func TestCommitGuardFolderHasARowAndKeepsItsOwnerFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	data := t.TempDir()
	openLedger(t, data)
	g, err := gitguard.NewOwnedRepoCommitGuard("daemon-1", "host-dd01", "")
	if err != nil {
		t.Fatal(err)
	}
	l := restart(t, data)

	rows := l.Under(ownership.LevelSession, "host-dd01")
	if len(rows) != 1 || rows[0].Name != g.Dir() || rows[0].Kind != ownership.KindFolder {
		t.Fatalf("rows = %+v, want one folder row for %s", rows, g.Dir())
	}
	if _, err := os.Stat(filepath.Join(g.Dir(), "datawatch-owner.json")); err != nil {
		t.Fatalf("owner file: %v", err)
	}
	if n, errs := ReleaseSession("host-dd01"); n != 0 || len(errs) != 0 {
		t.Fatalf("the session release took the guard folder: %d %v", n, errs)
	}
	if _, err := os.Stat(g.Dir()); err != nil {
		t.Fatalf("guard folder: %v", err)
	}
	if err := g.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if got := states(l, "host-dd01"); !slices.Equal(got, []ownership.State{ownership.StateRemoved}) {
		t.Errorf("row states %v, want removed", got)
	}
}

// Source: docs/operations.md "Ownership ledger": one entry for each thing datawatch creates, with its owner and state.
func TestRecordPathTwiceMakesOneRow(t *testing.T) {
	openLedger(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "datawatch-again")
	RecordPath("cs-host-dd01", path)
	RecordPath("cs-host-dd01", path)
	if n := len(sessionRows("cs-host-dd01")); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if got := Paths("cs-host-dd01"); len(got) != 1 {
		t.Fatalf("paths = %v, want one", got)
	}
}
