package autonomous

import (
	"context"
	"testing"
)

// TestReopenedTaskIsNotFinishedFromOldMergeCommit: an Automaton with a task
// that has not ended is never finished because an old merge commit is in main.
// A failed or cancelled task has ended.
func TestReopenedTaskIsNotFinishedFromOldMergeCommit(t *testing.T) {
	for _, st := range []TaskStatus{TaskPending, TaskInProgress, TaskVerifying, TaskBlocked, TaskReviewNeeded} {
		t.Run(string(st), func(t *testing.T) {
			r := mergedFinishFixture(t, "abc123", &mergedFinishGit{inMain: true})
			r.prd.Story[0].Tasks[0].Status = st
			if r.m.finishIfMerged(r.prd) {
				t.Fatal("finished from the old merge commit with an open task")
			}
			if got := r.status(t); got.Status != PRDRunning || got.Story[0].Tasks[0].Status != st {
				t.Fatalf("record changed: status %s, task %s", got.Status, got.Story[0].Tasks[0].Status)
			}
		})
	}
	for _, st := range []TaskStatus{TaskCompleted, TaskFailed, TaskCancelled} {
		t.Run("ended "+string(st), func(t *testing.T) {
			r := mergedFinishFixture(t, "abc123", &mergedFinishGit{inMain: true})
			r.prd.Story[0].Tasks[0].Status = st
			if !r.m.finishIfMerged(r.prd) {
				t.Fatal("every task has ended and the merge commit is in main, but not finished")
			}
		})
	}
	// Through the operator's own reset, which reopens the task.
	t.Run("reset task", func(t *testing.T) {
		r := mergedFinishFixture(t, "abc123", &mergedFinishGit{inMain: true})
		if _, err := r.m.ResetTask(r.prd.ID, r.prd.Story[0].Tasks[0].ID, "operator", true); err != nil {
			t.Fatal(err)
		}
		p, _ := r.m.Store().GetPRD(r.prd.ID)
		if r.m.finishIfMerged(p) {
			t.Fatal("the reset task was finished from the old merge commit")
		}
	})
	// Reopened while git was being read: the write itself checks again.
	t.Run("reopened during the git check", func(t *testing.T) {
		git := &mergedFinishGit{inMain: true}
		r := mergedFinishFixture(t, "abc123", git)
		r.m.mergedFinishGit = gitRunFunc(func(ctx context.Context, dir string, args ...string) (string, error) {
			r.m.Store().WithLock(func() { r.prd.Story[0].Tasks[0].Status = TaskPending })
			return git.Run(ctx, dir, args...)
		})
		if r.m.finishIfMerged(r.prd) {
			t.Fatal("finished although a task was reopened during the git check")
		}
	})
}

type gitRunFunc func(ctx context.Context, dir string, args ...string) (string, error)

func (f gitRunFunc) Run(ctx context.Context, dir string, args ...string) (string, error) {
	return f(ctx, dir, args...)
}
