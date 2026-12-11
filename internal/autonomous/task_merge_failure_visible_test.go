package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// docs/datawatch-definitions.md "Merge blocked": a finished task whose branch cannot merge yet
// shows its reason and next action on the task card, not only in a log line.
func TestFoldFinishedTaskRecordsBlockWhenRulesFileHasUncommittedEdit(t *testing.T) {
	f := dsmFixture(t, dsmBaseRules)
	f.commit(DefaultRulesFile, dsmBaseRules+dsmDaemon)
	edited := dsmBaseRules + "a real edit not yet committed\n"
	dsmWrite(t, f.path, DefaultRulesFile, edited)

	ctx := context.Background()

	f.m.foldFinishedTask(ctx, f.prd, f.task)
	blk := f.task.MergeBlock
	if blk == nil || !strings.Contains(blk.Reason, DefaultRulesFile) || !strings.Contains(blk.Reason, "uncommitted") || blk.Action == "" {
		t.Fatalf("task t1 completed but its branch was never merged: the merge failed with an uncommitted edit in the task worktree and nothing was recorded (block %+v)", blk)
	}
	if got := f.branchFile(DefaultRulesFile); got != dsmBaseRules+dsmDaemon {
		t.Fatalf("the committed rules file on the task branch changed: %q", got)
	}
	work, err := os.ReadFile(filepath.Join(f.path, DefaultRulesFile))
	if err != nil || string(work) != edited {
		t.Fatalf("the uncommitted edit in the task worktree was touched: %q %v", work, err)
	}
}
