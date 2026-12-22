package gitguard

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: docs/operations.md "Ownership ledger": a guard that cannot make its folder returns an error and no guard.
func TestNewCommitGuardFailsWhenTempFolderIsNotWritable(t *testing.T) {
	// A file in place of the temp folder makes MkdirTemp fail.
	notDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", notDir)

	g, err := NewCommitGuard("guard-dir-x1")
	if err == nil || g != nil {
		t.Fatalf("guard = %v, err = %v; want no guard and an error", g, err)
	}
}
