package mergepipeline

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/ownership"
)

func rowsOfRun(t *testing.T, l *ownership.Ledger, runID string) (alive, removed []string) {
	t.Helper()
	for _, r := range l.Under(levelMergeRun, runID) {
		if r.Owner != (ownership.Ref{Level: levelMergeRun, ID: runID}) {
			t.Errorf("%s %s is owned by %+v", r.Kind, r.Name, r.Owner)
		}
		line := string(r.Kind) + " " + r.Name
		if r.State == ownership.StateRemoved {
			removed = append(removed, line)
		} else {
			alive = append(alive, line)
		}
	}
	slices.Sort(alive)
	slices.Sort(removed)
	return alive, removed
}

// docs/operations.md "Ownership ledger": what datawatch creates is recorded with its owner and state.
func TestMergeRunRowsShareOneOwner(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldLedger, oldList, oldStart := ownership.Default(), runProcesses, processStarted
	ownership.SetDefault(l)
	t.Cleanup(func() {
		ownership.SetDefault(oldLedger)
		runProcesses, processStarted = oldList, oldStart
	})
	// Stand-ins for what a check leaves running, so no tmux server is started.
	// 6666 has ended by the second time it is asked about.
	runProcesses = func(runID string) ([]int, bool) {
		if runID == "run-dead00" {
			return []int{4242}, true
		}
		return []int{5555, 6666}, true
	}
	asked := 0
	processStarted = func(pid int) (string, bool) {
		if pid == 6666 {
			asked++
			return "777", asked == 1
		}
		return "777", true
	}

	s := newSandbox(t)
	// main moves past the branch point, so the run rebases a copy in a worktree of its own.
	putFile(t, s.dir, "later.txt", "later\n")
	runGit(t, s.dir, "add", "-A")
	runGit(t, s.dir, "commit", "-q", "-m", "later work")
	runGit(t, s.dir, "push", "-q", "origin", "main")

	killed := &runState{base: context.Background(), r: s.runner(t, noTagSteps()), m: &Merger{},
		run: autonomous.MergePipelineRun{ID: "run-dead00"}}
	if err := killed.openIsolation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if alive, removed := rowsOfRun(t, l, "run-dead00"); len(alive) != 4 || len(removed) != 0 {
		t.Fatalf("an open run: alive=%v removed=%v, want its two folders, work tree and branch alive", alive, removed)
	}

	r := s.runner(t, noTagSteps(check("where", `pwd -P > `+s.note("tree")+
		`; dirname "$HOME" > `+s.note("root")+`; printf %s "$TMUX_TMPDIR" > `+s.note("tmux"))))
	res, err := mergeFeature(t, r)
	if err != nil {
		t.Fatalf("run: %v %+v", err, res.Run.Steps)
	}
	id := res.Run.ID
	root, tree, tmux := s.read("root"), s.read("tree"), s.read("tmux")

	alive, removed := rowsOfRun(t, l, id)
	if !slices.Equal(alive, []string{"process 5555 777"}) {
		t.Errorf("alive after the run = %v, want the process still running", alive)
	}
	want := []string{
		"branch datawatch-merge/" + id,
		"branch datawatch-merge/" + id + "-b1",
		"folder " + root,
		"folder " + tmux,
		"process 6666 777",
		"worktree " + root + "/rebase",
		"worktree " + tree,
	}
	slices.Sort(want)
	if !slices.Equal(removed, want) {
		t.Errorf("removed after the run =\n%s\nwant\n%s", strings.Join(removed, "\n"), strings.Join(want, "\n"))
	}
	for _, dir := range []string{root, tmux} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", dir, err)
		}
	}

	alive, removed = rowsOfRun(t, l, "run-dead00")
	if !slices.Equal(alive, []string{"process 4242 777"}) || len(removed) != 4 {
		t.Errorf("the killed run after the next run's sweep: alive=%v removed=%v", alive, removed)
	}
}
