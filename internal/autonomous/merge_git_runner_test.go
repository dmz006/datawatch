package autonomous

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

type recordingRunner struct{ got []runner.Command }

func (r *recordingRunner) Run(_ context.Context, c runner.Command) (runner.Result, error) {
	r.got = append(r.got, c)
	return runner.Result{Output: "from the runner"}, nil
}

// Design piece 67: the merge decisions' git commands run through the runner, on this machine.
func TestShellMergeGitRunsThroughTheRunner(t *testing.T) {
	rec := &recordingRunner{}
	dir := t.TempDir()
	out, err := shellMergeGit{r: rec}.Run(context.Background(), dir, "status", "--porcelain")
	if err != nil || out != "from the runner" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if len(rec.got) != 1 {
		t.Fatalf("runner calls = %d, want 1", len(rec.got))
	}
	got := rec.got[0]
	if got.In != (workarea.Place{Machine: workarea.MachineLocal, Path: dir}) {
		t.Fatalf("place = %+v", got.In)
	}
	want := []string{"git", "-c", showUntrackedOverride, "status", "--porcelain"}
	if !slices.Equal(got.Argv, want) {
		t.Fatalf("argv = %q, want %q", got.Argv, want)
	}
}

// Design piece 67: the merge decisions' callers see the same output and errors from the runner.
func TestShellMergeGitAnswersAreUnchanged(t *testing.T) {
	repo := newTestRepo(t)
	git := NewMergeGitRunner()
	ctx := context.Background()

	out, err := git.Run(ctx, repo, "log", "-1", "--format=%s")
	if err != nil || out != "gitignore\n" {
		t.Fatalf("good command: out=%q err=%v", out, err)
	}

	out, err = git.Run(ctx, repo, "rev-parse", "--verify", "no-such-branch")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 {
		t.Fatalf("failing command: err=%v", err)
	}
	if !strings.HasPrefix(out, "fatal: ") {
		t.Fatalf("failing command: git's own message is not in the output: %q", out)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	out, err = git.Run(cancelled, repo, "rev-parse", "HEAD")
	if !errors.Is(err, context.Canceled) || err.Error() != "git rev-parse: context canceled" || out != "" {
		t.Fatalf("cancelled context: out=%q err=%v", out, err)
	}

	gitRun(t, repo, "config", "status.showUntrackedFiles", "no")
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = git.Run(ctx, repo, "status", "--porcelain")
	if err != nil || out != "?? untracked.txt\n" {
		t.Fatalf("status must show the untracked file: out=%q err=%v", out, err)
	}
}
