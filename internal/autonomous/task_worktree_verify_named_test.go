package autonomous

import (
	"os"
	"path/filepath"
	"strings"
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
