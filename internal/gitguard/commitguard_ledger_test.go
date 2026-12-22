package gitguard

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a guard folder's row ends and is removed when the guard is cleaned up.
func TestCommitGuardCleanupRemovesItsLedgerRow(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })

	g, err := NewCommitGuard("guard-ledger-x1")
	if err != nil {
		t.Fatal(err)
	}
	dir := g.Dir()
	if got := l.Named(ownership.KindFolder, "", filepath.Clean(dir)); len(got) != 1 {
		t.Fatalf("guard folder rows = %d, want 1", len(got))
	}

	if err := g.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("guard folder still there: %v", err)
	}
	rows := l.Under(ownership.LevelSession, "guard-ledger-x1")
	if len(rows) != 1 || rows[0].State != ownership.StateRemoved {
		t.Fatalf("rows after cleanup = %+v, want one removed row", rows)
	}
}

// Source: docs/operations.md "Ownership ledger": a guard with no session id records no folder row.
func TestCommitGuardWithoutSessionRecordsNoRow(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	g, err := NewCommitGuard("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Cleanup() })
	if got := l.Named(ownership.KindFolder, "", filepath.Clean(g.Dir())); len(got) != 0 {
		t.Fatalf("guard folder rows = %d, want none without a session id", len(got))
	}
	if logged.Len() != 0 {
		t.Fatalf("log = %q, want no ledger error when there is no session id", logged.String())
	}
}
