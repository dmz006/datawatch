package autonomous

import (
	"context"
	"os/exec"
	"testing"
)

// Source: docs/howto/automation-tab.md: "When a task finishes, its work is merged into the Automaton branch before the next task starts"
func TestResetTaskOfBlockedOrCancelledAutomatonFoldsItsWork(t *testing.T) {
	for _, row := range []struct {
		name   string
		status PRDStatus
		reason string
	}{
		{"blocked", PRDBlocked, "task t1 needs operator review"},
		{"cancelled", PRDCancelled, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			for name, paused := range map[string]bool{"running project": false, "paused project": true} {
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					f := newMergeFixture(t, "", nil)
					f.addTask("t1", nil, "a.txt", "first\n")
					f.prd.Status, f.prd.BlockedReason = row.status, row.reason
					f.seal()
					f.m.store.WithLock(func() { f.task("t1").Status = TaskFailed })
					if err := f.m.store.SaveTask(f.task("t1")); err != nil {
						t.Fatal(err)
					}

					prd, err := f.m.ResetTask(f.prd.ID, "t1", "operator", false)
					if err != nil {
						t.Fatalf("reset: %v", err)
					}
					var task *Task
					f.m.store.WithLock(func() { task, _ = findTaskInPRD(prd, "t1") })
					if task == nil {
						t.Fatal("task t1 missing after reset")
					}

					writeMergeFile(t, task.WorktreePath, "b.txt", "second\n")
					gitRun(t, task.WorktreePath, "add", "b.txt")
					gitRun(t, task.WorktreePath, "commit", "-q", "-m", "work after reset")
					f.m.store.WithLock(func() { task.Status = TaskCompleted })
					if err := f.m.store.SaveTask(task); err != nil {
						t.Fatal(err)
					}
					if paused {
						f.m.SetPauseGate(mePause{})
					}

					f.m.foldFinishedTask(ctx, prd, task)

					var state, commit string
					f.m.store.WithLock(func() { state, commit = task.MergeState, task.MergeCommit })
					head := gitOut(t, prd.ProjectDir, "rev-parse", "HEAD")
					onBranch := exec.Command("git", "-C", prd.ProjectDir, "merge-base", "--is-ancestor", task.WorktreeBranch, "HEAD").Run() == nil
					b, readErr := exec.Command("git", "-C", prd.ProjectDir, "show", "HEAD:b.txt").Output()
					if state != MergeStateMerged || commit != head || !onBranch || readErr != nil || string(b) != "second\n" {
						t.Fatalf("work done after the reset did not reach the Automaton branch: merge_state %q, merge_commit %q, head %q, on branch %v, b.txt %q (%v)",
							state, commit, head, onBranch, b, readErr)
					}

					writeMergeFile(t, prd.ProjectDir, "c.txt", "later\n")
					gitRun(t, prd.ProjectDir, "add", "c.txt")
					gitRun(t, prd.ProjectDir, "commit", "-q", "-m", "later work on the branch")
					f.m.foldFinishedTask(ctx, prd, task)
					f.m.store.WithLock(func() { commit = task.MergeCommit })
					if commit != head {
						t.Fatalf("a second fold moved merge_commit from %q to %q", head, commit)
					}
				})
			}
		})
	}
}
