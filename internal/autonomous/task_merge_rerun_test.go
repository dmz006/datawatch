package autonomous

import (
	"context"
	"os/exec"
	"testing"
)

// docs/howto/automation-tab.md: "When a task finishes, its work is merged into the Automaton branch before the next task starts"; a requeued task finishes again.
func TestRequeuedMergedTaskWorkReachesAutomatonBranch(t *testing.T) {
	ctx := context.Background()
	f := newMergeFixture(t, "", nil)
	f.addTask("t1", nil, "a.txt", "first\n")
	f.prd.Status = PRDRunning
	f.seal()
	if out, err := f.m.MergeTaskBranch(ctx, f.prd, f.task("t1")); err != nil || out != MergeOutcomeMerged {
		t.Fatalf("first merge: outcome %s err %v", out, err)
	}
	if st := f.task("t1").MergeState; st != MergeStateMerged {
		t.Fatalf("merge_state after the first merge = %q", st)
	}

	prd, err := f.m.ResetTask(f.prd.ID, "t1", "operator", true)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	var task *Task
	f.m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == "t1" {
					task = &prd.Story[si].Tasks[ti]
				}
			}
		}
	})
	if task == nil {
		t.Fatal("task t1 missing after reset")
	}

	writeMergeFile(t, task.WorktreePath, "b.txt", "second\n")
	gitRun(t, task.WorktreePath, "add", "b.txt")
	gitRun(t, task.WorktreePath, "commit", "-q", "-m", "re-run work of t1")
	f.m.store.WithLock(func() { task.Status = TaskCompleted })
	if err := f.m.store.SaveTask(task); err != nil {
		t.Fatal(err)
	}

	f.m.foldFinishedTask(ctx, prd, task)

	var state, commit string
	f.m.store.WithLock(func() { state, commit = task.MergeState, task.MergeCommit })
	head := gitOut(t, prd.ProjectDir, "rev-parse", "HEAD")
	onBranch := exec.Command("git", "-C", prd.ProjectDir, "merge-base", "--is-ancestor", task.WorktreeBranch, "HEAD").Run() == nil
	b, readErr := exec.Command("git", "-C", prd.ProjectDir, "show", "HEAD:b.txt").Output()
	if readErr != nil || string(b) != "second\n" || !onBranch || commit != head {
		t.Fatalf("work of the re-run task never reached the Automaton branch: merge_state %q, merge_commit %q, b.txt missing", state, commit)
	}
}
