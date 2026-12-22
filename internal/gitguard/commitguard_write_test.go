package gitguard

import (
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a guard whose hook cannot be written leaves no folder and its row is recorded as never made.
func TestCommitGuardHookWriteFailureLeavesNoFolderAndRecordsNeverMade(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	// A row file fits under the limit; the hook script, which is larger, does not.
	const limit = 900
	if n := len(hookScript("t", "")); n <= limit {
		t.Fatalf("hook script is %d bytes, the test needs more than %d", n, limit)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skipf("cannot read the file size limit: %v", err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: old.Max}); err != nil {
		signal.Reset(syscall.SIGXFSZ)
		t.Skipf("cannot lower the file size limit: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old)
		signal.Reset(syscall.SIGXFSZ)
	})

	g, err := NewCommitGuard("guard-write-x1")
	if err == nil || g != nil {
		t.Fatalf("guard = %v, err = %v; want no guard and an error", g, err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
		t.Fatalf("folders left after the failed write: %v", left)
	}
	rows := l.Under(ownership.LevelSession, "guard-write-x1")
	if len(rows) != 1 || rows[0].State != ownership.StateRemoved || rows[0].Evidence.Reason != "never made" {
		t.Fatalf("rows = %+v, want one removed row with reason never made", rows)
	}
}
