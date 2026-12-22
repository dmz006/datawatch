package autonomous

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// 06-F061: a per-task worktree has the verification script library (lib.sh).
func TestATaskWorktreeHasTheVerifyFolderAndLibSh(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	verifyDir := filepath.Join(repo, ".datawatch", "verify")
	writeRestoreTestScript(t, verifyDir, "lib.sh", "have_lib() { return 0; }\n")
	writeRestoreTestScript(t, savedVerifyScriptsDir(wtDir, prd.ID), "task1.sh", ". \"$(dirname \"$0\")/lib.sh\"\nhave_lib\n")

	task := &Task{ID: "t1", Title: "Do the thing", VerificationScript: ".datawatch/verify/task1.sh"}
	path, _, err := EnsureTaskWorktree(prd, task, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lib.sh", "task1.sh"} {
		if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", name)); err != nil {
			t.Fatalf("%s not in the task worktree: %v", name, err)
		}
	}
	script := filepath.Join(path, ".datawatch", "verify", "task1.sh")
	if out, err := exec.Command("sh", script).CombinedOutput(); err != nil {
		t.Fatalf("task1.sh failed in the task worktree: %v\n%s", err, out)
	}

	changed := []byte("have_lib() { return 0; } # worker edit\n")
	libPath := filepath.Join(path, ".datawatch", "verify", "lib.sh")
	if err := os.WriteFile(libPath, changed, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTaskWorktree(prd, task, repo, wtDir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(libPath); string(got) != string(changed) {
		t.Fatalf("a second call overwrote the worker's lib.sh: %q", got)
	}
	if out := gitOut(t, path, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("the copy must not be staged, got %q", out)
	}
}

// docs/howto/automaton-worktree-cleanup.md, "Task worktrees and task branches": a verification script
// that still has an identical copy does not keep a finished task's worktree.
func TestATaskWorktreeWithTheCopiedVerifyFolderIsStillCleanedUp(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, filepath.Join(repo, ".datawatch", "verify"), "lib.sh", "have_lib() { return 0; }\n")
	m := newTaskWorktreeManager(t, repo, wtDir, true)
	task := &Task{ID: "t1", Title: "x", Status: TaskCompleted}
	if err := m.ensureTaskWorktreeFor(prd, task); err != nil {
		t.Fatal(err)
	}
	prd.Story = []Story{{Tasks: []Task{*task}}}
	prd.Status = PRDCompleted
	if n := m.CleanupTaskWorktrees(context.Background(), prd); n != 1 {
		t.Fatalf("removed %d task worktrees, want 1: %+v", n, prd.TaskWorktreeCleanup)
	}
}

// docs/howto/automaton-parallel-tasks.md, "A new task worktree also gets every file directly in the .datawatch/verify/ folder ... so a verification script can use a helper beside it":
// a task with no script of its own still gets the rest of that folder.
func TestATaskWorktreeForATaskWithNoScriptStillGetsTheHelpers(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, savedVerifyScriptsDir(wtDir, prd.ID), "lib.sh", "#!/bin/bash\necho helper\n")
	path, _, err := EnsureTaskWorktree(prd, &Task{ID: "t1", Title: "No script"}, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", "lib.sh")); err != nil {
		t.Errorf("lib.sh missing from the task worktree: %v", err)
	}
}

// docs/howto/automaton-worktree-cleanup.md "Task worktrees and task branches": a verification
// script that still has an identical copy does not keep a task worktree.
func TestCancelRemovesATaskWorktreeWithAVerifyFileFromTheMainCheckout(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, filepath.Join(repo, ".datawatch", "verify"), "lib.sh", "have_lib() { return 0; }\n")
	m, _ := buildManager(t, repo, config.CleanupModeOn, 0)
	on := true
	m.mu.Lock()
	m.cfg.WorktreeDir = wtDir
	m.cfg.Parallel.WorktreePerTask = &on
	m.mu.Unlock()
	prd.Status = PRDRunning
	prd.Story = []Story{{ID: "s1", PRDID: prd.ID, Title: "story", Tasks: []Task{
		{ID: "task0001", StoryID: "s1", PRDID: prd.ID, Title: "do it", Status: TaskCompleted},
	}}}
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	task := &prd.Story[0].Tasks[0]
	if err := m.ensureTaskWorktreeFor(prd, task); err != nil {
		t.Fatal(err)
	}
	path := task.WorktreePath
	if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", "lib.sh")); err != nil {
		t.Fatalf("lib.sh not in the task worktree: %v", err)
	}
	if err := NewAPI(m).Cancel(prd.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("task worktree kept although its only extra file is the daemon's copy (stat err=%v)", err)
	}
}
