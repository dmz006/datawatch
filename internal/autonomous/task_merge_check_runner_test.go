// Source: runner design (design piece 67): the check of a resolved merge conflict runs through the runner.
package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

func TestMergeCheckAnswersAreUnchanged(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"pass.sh": "test -f pass.sh\n",
		"fail.sh": "echo out\necho err >&2\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ script, want string }{
		{"", "task has no verification script to check the resolution"},
		{"/abs/check.sh", `verification script path "/abs/check.sh" is outside the worktree`},
		{"../check.sh", `verification script path "../check.sh" is outside the worktree`},
		{"pass.sh", ""},
		{"fail.sh", "exit status 1: out\nerr"},
	} {
		got := ""
		if err := scriptMergeVerify(context.Background(), &PRD{}, &Task{VerificationScript: c.script}, dir); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("script %q: answer %q, want %q", c.script, got, c.want)
		}
	}
}

type recordingMergeCheckRunner struct{ ran []runner.Command }

func (r *recordingMergeCheckRunner) Run(_ context.Context, c runner.Command) (runner.Result, error) {
	r.ran = append(r.ran, c)
	return runner.Result{}, nil
}

func TestMergeCheckRunsThroughTheRunner(t *testing.T) {
	fake := &recordingMergeCheckRunner{}
	old := mergeCheckRunner
	mergeCheckRunner = fake
	t.Cleanup(func() { mergeCheckRunner = old })

	dir := t.TempDir()
	if err := scriptMergeVerify(context.Background(), &PRD{}, &Task{VerificationScript: "v/check.sh"}, dir); err != nil {
		t.Fatal(err)
	}
	want := []runner.Command{{
		In:   workarea.Place{Machine: workarea.MachineLocal, Path: dir},
		Argv: []string{"sh", filepath.Join(dir, "v/check.sh")},
		Kind: runner.KindCheck,
	}}
	if !reflect.DeepEqual(fake.ran, want) {
		t.Errorf("runner was given %+v, want %+v", fake.ran, want)
	}
}
