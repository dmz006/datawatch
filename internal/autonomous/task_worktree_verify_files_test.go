package autonomous

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: docs/howto/automaton-parallel-tasks.md, "A new task worktree also gets every file directly in the Automaton's .datawatch/verify/ folder".
func TestTaskWorktreeGetsEveryVerificationFileNotOnlyItsOwnScript(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	saved := savedVerifyScriptsDir(wtDir, prd.ID)
	writeRestoreTestScript(t, saved, "t1.sh", "#!/bin/bash\nsource \"$(dirname \"$0\")/lib.sh\"\n")
	writeRestoreTestScript(t, saved, "lib.sh", "#!/bin/bash\necho helper\n")
	task := &Task{ID: "t1", Title: "Do the thing", VerificationScript: ".datawatch/verify/t1.sh"}
	path, _, err := EnsureTaskWorktree(prd, task, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"t1.sh", "lib.sh"} {
		if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", name)); err != nil {
			t.Errorf("%s missing from task worktree: %v", name, err)
		}
	}
}

// Source: docs/howto/automaton-parallel-tasks.md, "A new task worktree also gets every file directly in the Automaton's .datawatch/verify/ folder".
func TestTaskWorktreeWithNoScriptStillGetsTheVerificationHelpers(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, savedVerifyScriptsDir(wtDir, prd.ID), "lib.sh", "#!/bin/bash\necho helper\n")
	path, _, err := EnsureTaskWorktree(prd, &Task{ID: "t1", Title: "No script"}, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", "lib.sh")); err != nil {
		t.Errorf("lib.sh missing from task worktree: %v", err)
	}
}
