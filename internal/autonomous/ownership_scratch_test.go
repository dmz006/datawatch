package autonomous

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": what datawatch creates, who owns it and when it ends.
func TestAutomatonScratchHasARow(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	dataDir := t.TempDir()

	var dir string
	for range 2 {
		if dir, err = ScratchDir(dataDir, "a1"); err != nil {
			t.Fatalf("scratch dir: %v", err)
		}
	}
	rows := l.Under(ownership.LevelAutomaton, "a1")
	if len(rows) != 1 {
		t.Fatalf("rows owned by the Automaton after two calls = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Kind != ownership.KindFolder || r.Name != dir || r.State != ownership.StateAlive || r.EndsWhen.Rule != ownership.EndsWithOwner {
		t.Errorf("row = %s %q %s %s, want an alive folder row for %q that ends with its owner", r.Kind, r.Name, r.State, r.EndsWhen.Rule, dir)
	}

	for _, name := range []string{"supervisor-loop", "acceptance-review"} {
		if _, err := ScratchDir(dataDir, name); err != nil {
			t.Fatalf("scratch dir %s: %v", name, err)
		}
		if got := l.Under(ownership.LevelAutomaton, name); len(got) != 0 {
			t.Errorf("%s is recorded as an Automaton's folder", name)
		}
		if got := l.Under(ownership.LevelProduct, name); len(got) != 1 || got[0].EndsWhen.Rule != ownership.EndsOnRelease {
			t.Errorf("%s: product rows = %+v, want one kept until released", name, got)
		}
	}
}

// Source: docs/operations.md "Ownership ledger": a folder that could not be made is recorded as never made, not left alive.
func TestScratchDirThatCannotBeMadeIsRecordedNeverMade(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	dataDir := t.TempDir()
	// A file where the PRD's folder should be makes MkdirAll fail.
	root := filepath.Join(dataDir, "autonomous", "scratch")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a2"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ScratchDir(dataDir, "a2"); err == nil {
		t.Fatal("ScratchDir over a file: want an error")
	}
	rows := l.Under(ownership.LevelAutomaton, "a2")
	if len(rows) != 1 || rows[0].State != ownership.StateRemoved || rows[0].Evidence.Reason != "never made" {
		t.Fatalf("rows = %+v, want one removed row with reason never made", rows)
	}
}
