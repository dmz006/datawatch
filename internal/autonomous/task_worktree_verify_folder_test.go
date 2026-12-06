package autonomous

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 06-F061: a per-task worktree has the verification script library (lib.sh).
func TestATaskWorktreeHasTheVerifyFolderAndLibSh(t *testing.T) {
	repo, wtDir, prd := prdWorktreeFixture(t)
	verifyDir := filepath.Join(repo, ".datawatch", "verify")
	writeRestoreTestScript(t, verifyDir, "lib.sh", "have_lib() { return 0; }\n")
	writeRestoreTestScript(t, verifyDir, "task1.sh", ". \"$(dirname \"$0\")/lib.sh\"\nhave_lib\n")

	task := &Task{ID: "t1", Title: "Do the thing", VerificationScript: ".datawatch/verify/task1.sh"}
	path, _, err := EnsureTaskWorktree(prd, task, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lib.sh", "task1.sh"} {
		if _, err := os.Stat(filepath.Join(path, ".datawatch", "verify", name)); err != nil {
			t.Fatalf("%s not in the task worktree: %v", name, err)
		}
	}
	script := filepath.Join(path, ".datawatch", "verify", "task1.sh")
	if out, err := exec.Command("sh", script).CombinedOutput(); err != nil {
		t.Fatalf("task1.sh failed in the task worktree: %v\n%s", err, out)
	}

	changed := []byte("have_lib() { return 0; } # worker edit\n")
	libPath := filepath.Join(path, ".datawatch", "verify", "lib.sh")
	if err := os.WriteFile(libPath, changed, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTaskWorktree(prd, task, repo, wtDir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(libPath); string(got) != string(changed) {
		t.Fatalf("a second call overwrote the worker's lib.sh: %q", got)
	}
	if out := gitOut(t, path, "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("the copy must not be staged, got %q", out)
	}
}
