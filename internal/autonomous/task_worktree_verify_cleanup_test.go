package autonomous

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// A verification file the daemon copied into a task worktree from the main
// checkout is not the task's own work, so it does not keep the worktree. An
// edited copy does.
func TestCancelRemovesTaskWorktreeWithVerifyFileCopiedFromMainCheckout(t *testing.T) {
	for _, tc := range []struct {
		name, edit string
		kept       bool
	}{
		{"untouched copy", "", false},
		{"edited copy", "the only copy\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const rel = ".datawatch/verify/lib.sh"
			repo, wtDir, prd := prdWorktreeFixture(t)
			keepWrite(t, repo, rel, "x() { :; }\n")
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
			if _, err := os.Stat(filepath.Join(path, rel)); err != nil {
				t.Fatalf("the main checkout's file was not copied: %v", err)
			}
			if tc.edit != "" {
				keepWrite(t, path, rel, tc.edit)
			}
			if err := NewAPI(m).Cancel(prd.ID); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(path)
			if tc.kept && err != nil {
				t.Fatalf("task worktree with an edited verification file was removed: %v", err)
			}
			if !tc.kept && !os.IsNotExist(err) {
				t.Fatalf("task worktree kept although its only extra file is the daemon's copy (stat: %v)", err)
			}
		})
	}
}
