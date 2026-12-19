package autonomous

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// 06-F061: the main checkout supplies shared helpers (lib.sh) to a task worktree, never a
// script this Automaton names: a same-named file there is another Automaton's old one.
func TestATaskWorktreeTakesNoNamedVerifyScriptFromTheMainCheckout(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	verifyDir := filepath.Join(repo, ".datawatch", "verify")
	named := []string{"task.sh", "sibling.sh", "story.sh", "gate.sh"}
	for _, name := range append([]string{"lib.sh"}, named...) {
		writeRestoreTestScript(t, verifyDir, name, "#!/bin/sh\nexit 0\n")
	}
	const dir = ".datawatch/verify/"
	prd.Story = []Story{
		{ID: "s1", VerificationScript: dir + "story.sh", Tasks: []Task{
			{ID: "t1", Title: "first", VerificationScript: dir + "task.sh"},
			{ID: "t2", Title: "second", VerificationScript: "./" + dir + "sibling.sh"},
		}},
		{ID: "s2", Tasks: []Task{{ID: "t3", Title: "gate", Kind: TaskKindFinalGate, VerificationScript: dir + "gate.sh"}}},
		{ID: "s3", Tasks: []Task{{ID: "t4", Title: "other", VerificationScript: "scripts/lib.sh"}}},
	}

	path, _, err := EnsureTaskWorktree(prd, &prd.Story[0].Tasks[0], repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, dir, "lib.sh")); err != nil {
		t.Fatalf("lib.sh not in the task worktree: %v", err)
	}
	for _, name := range named {
		res := CheckVerifierPrestart(path, dir+name)
		if res.Outcome != PrestartProblem || !strings.Contains(res.Reason, "does not exist") {
			t.Errorf("%s: want the missing report, got %s %q", name, res.Outcome, res.Reason)
		}
	}
}

// 06-F061: a main checkout holding only the script a task names gives its new worktree nothing.
func TestATaskWorktreeTakesNothingFromAMainCheckoutHoldingOnlyItsScript(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, filepath.Join(repo, ".datawatch", "verify"), "task.sh", "#!/bin/sh\nexit 0\n")

	task := &Task{ID: "t1", Title: "first", VerificationScript: ".datawatch/verify/task.sh"}
	path, _, err := EnsureTaskWorktree(prd, task, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	res := CheckVerifierPrestart(path, task.VerificationScript)
	if res.Outcome != PrestartProblem || !strings.Contains(res.Reason, "does not exist") {
		t.Errorf("want the missing report, got %s %q", res.Outcome, res.Reason)
	}
}

// Source: docs/datawatch-definitions.md, Worktree per task: tasks that run alongside each other each get a worktree.
// Red under -race without the m.store.WithLock around the t.WorktreePath write in ensureTaskWorktreeFor: the sibling's save encodes it.
func TestSiblingTaskWorktreesAreSetUpRaceFree(t *testing.T) {
	for i := 0; i < 5; i++ {
		repo, wtDir, prd := prdWorktreeFixture(t)
		m := newTaskWorktreeManager(t, repo, wtDir, true)
		prd.Story = []Story{{ID: "s1", Tasks: []Task{{ID: "t1", PRDID: prd.ID, Title: "one"}, {ID: "t2", PRDID: prd.ID, Title: "two"}}}}
		if err := m.Store().SavePRD(prd); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for j := range prd.Story[0].Tasks {
			wg.Add(1)
			go func(tk *Task) {
				defer wg.Done()
				if err := m.ensureTaskWorktreeFor(prd, tk); err != nil {
					t.Error(err)
				}
			}(&prd.Story[0].Tasks[j])
		}
		wg.Wait()
		for _, tk := range prd.Story[0].Tasks {
			if tk.WorktreePath == "" {
				t.Errorf("task %s has no worktree path", tk.ID)
			}
		}
	}
}

// Source: docs/howto/automaton-parallel-tasks.md: "For each file name the first copy found is used".
func TestATaskWorktreePrefersTheAutomatonsOwnHelper(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	writeRestoreTestScript(t, filepath.Join(repo, ".datawatch", "verify"), "lib.sh", "# main checkout\n")
	writeRestoreTestScript(t, savedVerifyScriptsDir(wtDir, prd.ID), "lib.sh", "# own\n")
	path, _, err := EnsureTaskWorktree(prd, &Task{ID: "t1", Title: "first"}, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(path, ".datawatch", "verify", "lib.sh")); string(got) != "# own\n" {
		t.Fatalf("lib.sh = %q, want the Automaton's own", got)
	}
}
