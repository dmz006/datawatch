package autonomous

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Ownership ledger design (results/B5-01), "Work to keep returns to ended when the work lands or the operator rules."
func TestUnlandedTaskBranchStaysKept(t *testing.T) {
	repo, _ := fixtureRepo(t)
	l, _ := testOwnershipLedger(t, nil)
	m, wtDir := ownedManager(t, repo, config.CleanupModeReport)
	prd, task := ownedAutomaton(t, m, repo, wtDir, "probe", PRDCompleted)
	if err := os.WriteFile(filepath.Join(task.WorktreePath, "work.txt"), []byte("unsaved"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.ReleaseAutomatonWorktree(prd)
	row := func(when string) ownership.Row {
		r := ownedRow(t, l, ownership.LevelTask, task.ID, ownership.KindBranch)
		t.Logf("%s: task branch row state=%s reason=%q", when, r.State, r.Evidence.Reason)
		return r
	}
	row("with unsaved files")
	gitCmd(t, task.WorktreePath, "add", "work.txt")
	gitCmd(t, task.WorktreePath, "commit", "-q", "-m", "not landed")
	m.ReleaseAutomatonWorktree(prd)
	if r := row("after committing them"); r.State != ownership.StateKeep {
		t.Errorf("task branch holds a commit that is not on the default branch, but its row is %s", r.State)
	}
	if w := ownedRow(t, l, ownership.LevelTask, task.ID, ownership.KindWorktree); w.State != ownership.StateEnded {
		t.Errorf("the worktree holds no unsaved file any more, but its row is %s", w.State)
	}
}
