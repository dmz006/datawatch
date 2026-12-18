package autonomous

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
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
	f.m.SetAlertSink(func(n alertspkg.Notice) string {
		title, _ := n.Text()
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

// Source: docs/howto/automation-tab.md "A blocked merge on the card"; one alert per cause, a block already recorded is kept.
func TestMergeFailedBlockAlertsOnAChangedCauseAndKeepsARecordedBlock(t *testing.T) {
	f := dsmFixture(t, dsmBaseRules)
	alerts := 0
	f.m.SetAlertSink(func(n alertspkg.Notice) string { alerts++; return "" })
	f.m.recordMergeFailure(f.task, errors.New("task merge: cause one"), time.Now())
	if got := f.task.MergeBlock.Reason; got != "cause one" {
		t.Fatalf("reason = %q, want the error text without the internal prefix", got)
	}
	time.Sleep(time.Millisecond)
	f.m.recordMergeFailure(f.task, errors.New("task merge: cause two"), time.Now())
	if alerts != 2 {
		t.Fatalf("a changed cause: alerts = %d, want 2", alerts)
	}
	since := time.Now()
	f.task.MergeBlock = &MergeBlock{Kind: MergeBlockKindDirtyWorktree, LastRetryAt: time.Now()}
	f.m.recordMergeFailure(f.task, errors.New("task merge: cause three"), since)
	if f.task.MergeBlock.Kind != MergeBlockKindDirtyWorktree {
		t.Fatalf("a block saved since the attempt started was replaced by %q", f.task.MergeBlock.Kind)
	}
}
