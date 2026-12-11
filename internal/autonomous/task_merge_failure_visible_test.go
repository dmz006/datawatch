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

// One alert the first time (recorded decision, docs/plans/README.md:654); it clears when the
// merge lands (docs/howto/automation-tab.md:326); the block is the "Merge blocked" record (docs/datawatch-definitions.md).
func TestMergeFailedBlockAlertsOnceSurvivesRetryAndClearsOnMerge(t *testing.T) {
	f := dsmFixture(t, dsmBaseRules)
	f.commit(DefaultRulesFile, dsmBaseRules+dsmDaemon)
	dsmWrite(t, f.path, DefaultRulesFile, dsmBaseRules+"a real edit not yet committed\n")
	var alerts []string
	f.m.SetAlertSink(func(level, title, body string) string {
		alerts = append(alerts, title)
		return ""
	})
	ctx := context.Background()

	f.m.foldFinishedTask(ctx, f.prd, f.task)
	f.m.foldFinishedTask(ctx, f.prd, f.task)
	if _, err := f.m.MergeTaskBranch(ctx, f.prd, f.task); err == nil {
		t.Fatal("the retry merged a branch that still has an uncommitted rules-file edit")
	}
	blk := f.task.MergeBlock
	if blk == nil || blk.Kind != MergeBlockKindMergeFailed || blk.Attempts != 2 {
		t.Fatalf("the failing retry did not keep the block: %+v", blk)
	}
	if len(alerts) != 1 || alerts[0] != "Automaton merge blocked" {
		t.Fatalf("alerts after the same failure twice = %v, want one", alerts)
	}

	gitRun(t, f.path, "add", DefaultRulesFile)
	gitRun(t, f.path, "commit", "-q", "-m", "work: the edit")
	out, err := f.m.MergeTaskBranch(ctx, f.prd, f.task)
	if err != nil || out != MergeOutcomeMerged || f.task.MergeBlock != nil {
		t.Fatalf("after the edit was committed: %s %v block %+v", out, err, f.task.MergeBlock)
	}
}
