package mergepipeline

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

type recordingRunner struct{ ran []runner.Command }

func (r *recordingRunner) Run(_ context.Context, c runner.Command) (runner.Result, error) {
	r.ran = append(r.ran, c)
	return runner.Result{Output: "from the runner"}, nil
}

// Design piece 67 done-when: landing checks run through the runner.
func TestPipelineGitRunsThroughTheRunner(t *testing.T) {
	t.Setenv("TMUX", "/nowhere/tmux,1,0")
	dir := t.TempDir()
	rec := &recordingRunner{}
	m := &Merger{Dir: dir, Commands: rec}

	res, err := m.git(context.Background(), dir, "rev-parse", "HEAD")
	if err != nil || res.Out != "from the runner" || res.Code != 0 {
		t.Fatalf("git = %+v, %v; want the runner's answer", res, err)
	}
	if _, err := m.run(context.Background(), dir, "sh", "-c", "true"); err != nil {
		t.Fatal(err)
	}
	if len(rec.ran) != 2 {
		t.Fatalf("the runner got %d commands, want 2", len(rec.ran))
	}

	here := workarea.Place{Machine: workarea.MachineLocal, Path: dir}
	wants := [][]string{
		{"git", "-c", "merge.conflictStyle=diff3", "rev-parse", "HEAD"},
		{"sh", "-c", "true"},
	}
	for i, c := range rec.ran {
		isGit := i == 0
		if c.In != here || !slices.Equal(c.Argv, wants[i]) {
			t.Errorf("command %d ran %q in %+v, want %q in %+v", i, c.Argv, c.In, wants[i], here)
		}
		if !slices.Equal(c.Env, scrubbedEnv()) {
			t.Errorf("command %d did not get the scrubbed environment", i)
		}
		if !c.LimitRequired || c.Contained || c.GitContextLimit != isGit {
			t.Errorf("command %d: LimitRequired=%v Contained=%v GitContextLimit=%v", i, c.LimitRequired, c.Contained, c.GitContextLimit)
		}
	}
}

// Design piece 67: moving the landing pipeline onto the runner changes no result a caller reads.
func TestPipelinePlainCommandResultsAreUnchanged(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	m := &Merger{Dir: dir}
	ctx := context.Background()

	for _, code := range []int{0, 3} {
		script := map[int]string{0: "echo out; echo err >&2", 3: "echo out; echo err >&2; exit 3"}[code]
		res, err := m.run(ctx, dir, "sh", "-c", script)
		if err != nil || res != (cmdResult{Out: "out\nerr\n", Code: code}) {
			t.Errorf("exit %d: got %+v, %v", code, res, err)
		}
	}

	res, err := m.run(ctx, dir, "dw-no-such-binary")
	if !errors.Is(err, exec.ErrNotFound) || res != (cmdResult{}) {
		t.Errorf("missing binary: got %+v, %v", res, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	res, err = m.run(cancelled, dir, "sh", "-c", "true")
	if err != context.Canceled || res != (cmdResult{}) {
		t.Errorf("cancelled context: got %+v, %v", res, err)
	}
}

// Design piece 67: the runner runs in whatever folder it is given, so the pipeline still refuses.
func TestPipelineStillRefusesOutsideItsProject(t *testing.T) {
	project, elsewhere := t.TempDir(), t.TempDir()
	rec := &recordingRunner{}
	ctx := context.Background()

	m := &Merger{Dir: project, Commands: rec}
	if _, err := m.git(ctx, elsewhere, "rev-parse", "HEAD"); err == nil {
		t.Error("git outside the project was not refused")
	}
	if _, err := m.run(ctx, elsewhere, "sh", "-c", "true"); err == nil {
		t.Error("a command outside the project was not refused")
	}
	none := &Merger{Commands: rec}
	if _, err := none.git(ctx, project, "rev-parse", "HEAD"); err == nil {
		t.Error("a Merger with no project directory ran git")
	}
	if len(rec.ran) != 0 {
		t.Errorf("the runner got %d refused commands", len(rec.ran))
	}
}
