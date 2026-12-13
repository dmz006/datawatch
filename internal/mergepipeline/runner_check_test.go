//go:build unix

package mergepipeline

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

// Design piece 67 done-when: landing checks run through the runner.
func TestACheckRunsThroughTheRunner(t *testing.T) {
	dir, logs := t.TempDir(), t.TempDir()
	rec := &recordingRunner{}
	env := []string{"PATH=/usr/bin", "DW_CHECK_ENV=1"}
	m := &Merger{Dir: dir, Commands: rec, CheckEnv: func() []string { return env }, checkLogDir: logs}

	res, err := m.runCheck(context.Background(), dir, "sh", "-c", "make test")
	if err != nil || res.Out != "from the runner" || res.Code != 0 {
		t.Fatalf("runCheck = %+v, %v; want the runner's answer", res, err)
	}
	if len(rec.ran) != 1 {
		t.Fatalf("the runner got %d commands, want 1", len(rec.ran))
	}
	c := rec.ran[0]
	here := workarea.Place{Machine: workarea.MachineLocal, Path: dir}
	if c.In != here || !slices.Equal(c.Argv, []string{"sh", "-c", "make test"}) {
		t.Errorf("ran %q in %+v, want the check in %+v", c.Argv, c.In, here)
	}
	if !slices.Equal(c.Env, env) {
		t.Errorf("env = %q, want the check environment %q", c.Env, env)
	}
	if !c.Contained || c.LogDir != logs || c.GitContextLimit || c.Kind == runner.KindGit {
		t.Errorf("Contained=%v LogDir=%q GitContextLimit=%v Kind=%q; want a contained check logging in %q",
			c.Contained, c.LogDir, c.GitContextLimit, c.Kind, logs)
	}
}

// Design piece 67: nothing a check starts outlives the check, now that the runner holds it.
func TestACheckLeavesNothingRunning(t *testing.T) {
	dir, logs := t.TempDir(), t.TempDir()
	note := dir + "/child"
	m := &Merger{Dir: dir, CheckEnv: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }, checkLogDir: logs}

	start := time.Now()
	res, err := m.runCheck(context.Background(), dir, "sh", "-c", "sleep 40 & echo $! > '"+note+"'; echo done")
	if err != nil || res.Code != 0 || !strings.Contains(res.Out, "done") {
		t.Fatalf("runCheck = %+v, %v", res, err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("the check waited %s for its background process", d)
	}
	b, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		// A killed child nobody has reaped yet is not running.
		if st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(st), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the check's background process is still running")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
