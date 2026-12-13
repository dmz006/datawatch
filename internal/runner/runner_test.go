// Source: runner design (design piece 67): one way to run a command in a work folder.

package runner

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/proclimit"
	"github.com/dmz006/datawatch/internal/workarea"
)

func here(dir string) workarea.Place {
	return workarea.Place{Machine: workarea.MachineLocal, Path: dir}
}

func needSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
}

func sh(dir, script string) Command {
	return Command{In: here(dir), Argv: []string{"sh", "-c", script}, Kind: KindCheck}
}

func TestLocalRunsACheckInItsPlace(t *testing.T) {
	needSh(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Local{}.Run(context.Background(), sh(dir, "ls"))
	if err != nil || res.ExitCode != 0 || res.Output != "marker\n" || res.Killed || res.Writes {
		t.Fatalf("res=%+v err=%v", res, err)
	}

	c := sh(dir, "echo bad; exit 3")
	c.Writes = true
	res, err = Local{}.Run(context.Background(), c)
	if _, same := err.(*exec.ExitError); !same {
		t.Fatalf("err is %T %v, want the *exec.ExitError exec gives", err, err)
	}
	if res.ExitCode != 3 || res.Output != "bad\n" || res.Killed || !res.Writes {
		t.Fatalf("res=%+v", res)
	}

	c = sh(dir, "exec sleep 30")
	c.Timeout = 100 * time.Millisecond
	res, err = Local{}.Run(context.Background(), c)
	if err == nil || !res.Killed || res.Duration <= 0 {
		t.Fatalf("a timed out command: res=%+v err=%v", res, err)
	}
}

func TestLocalRefusesAnotherMachine(t *testing.T) {
	needSh(t)
	dir := t.TempDir()
	for _, machine := range []string{"elsewhere", ""} {
		c := sh(dir, "touch ran")
		c.In.Machine = machine
		if _, err := (Local{}).Run(context.Background(), c); err == nil {
			t.Errorf("machine %q was accepted", machine)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Errorf("the command ran: %v", err)
	}
}

func TestLocalLimitRequiredOrWhereHad(t *testing.T) {
	needSh(t)
	none := errors.New("no limit here")
	ctx := proclimit.With(context.Background(), proclimit.None(none), nil)
	c := sh(t.TempDir(), "echo ran")
	if res, err := (Local{}).Run(ctx, c); err != nil || res.Output != "ran\n" {
		t.Fatalf("where had: res=%+v err=%v", res, err)
	}
	for _, strict := range []func(*Command){
		func(c *Command) { c.LimitRequired = true },
		func(c *Command) { c.Contained = true },
	} {
		cmd := c
		strict(&cmd)
		if res, err := (Local{}).Run(ctx, cmd); !errors.Is(err, none) || res.Output != "" {
			t.Fatalf("limit required: res=%+v err=%v", res, err)
		}
	}
}

func TestLocalContainedStopsWhatTheCommandStarted(t *testing.T) {
	needSh(t)
	dir, logs := t.TempDir(), t.TempDir()
	c := sh(dir, "sleep 60 & echo $! > pid; echo done")
	c.Contained, c.LogDir = true, logs
	started := time.Now()
	res, err := Local{}.Run(context.Background(), c)
	if err != nil || res.Output != "done\n" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Fatalf("waited %s for the process left behind", took)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		t.Fatalf("pid %q: %v", raw, err)
	}
	// A stopped process can still be listed until its new parent collects it.
	deadline := time.Now().Add(10 * time.Second)
	for exec.Command("sh", "-c", `kill -0 "$0" 2>/dev/null`, strconv.Itoa(pid)).Run() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("the sleeper %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if left, err := os.ReadDir(logs); err != nil || len(left) != 0 {
		t.Errorf("log folder holds %d files, err=%v", len(left), err)
	}

	c = sh(dir, "head -c 2097152 /dev/zero; echo end")
	c.Contained, c.LogDir = true, logs
	res, err = Local{}.Run(context.Background(), c)
	if err != nil || len(res.Output) != 1<<20 || !strings.HasSuffix(res.Output, "end\n") {
		t.Fatalf("kept %d bytes, err=%v", len(res.Output), err)
	}
}

func TestLocalKeepsStderrApartWhenAsked(t *testing.T) {
	needSh(t)
	c := sh(t.TempDir(), "echo out; echo err >&2")
	res, err := Local{}.Run(context.Background(), c)
	if err != nil || res.Output != "out\nerr\n" || res.Stderr != "" {
		t.Fatalf("together: res=%+v err=%v", res, err)
	}
	c.SplitStderr = true
	res, err = Local{}.Run(context.Background(), c)
	if err != nil || res.Output != "out\n" || res.Stderr != "err\n" {
		t.Fatalf("apart: res=%+v err=%v", res, err)
	}
	c.Contained = true
	if _, err = (Local{}).Run(context.Background(), c); err == nil {
		t.Fatal("a contained run has one log, so it cannot keep stderr apart")
	}
}

type recorder struct{ got Command }

func (r *recorder) Run(_ context.Context, c Command) (Result, error) {
	r.got = c
	return Result{}, nil
}

// The old one is the engine's runGitInCtx.
func TestGitHelperAnswersLikeTheOldOne(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if out, err := Git(ctx, Local{}, here(dir), "init", "--quiet"); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	out, err := Git(ctx, Local{}, here(dir), "rev-parse", "--is-inside-work-tree")
	if err != nil || out != "true\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	out, err = Git(ctx, Local{}, here(dir), "rev-parse", "--verify", "nothing")
	if _, same := err.(*exec.ExitError); !same || !strings.Contains(out, "fatal:") {
		t.Fatalf("out=%q err=%T %v", out, err, err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	_, err = Git(ended, Local{}, here(dir), "rev-parse", "HEAD")
	if !errors.Is(err, context.Canceled) || err.Error() != "git rev-parse: context canceled" {
		t.Fatalf("ended context: %v", err)
	}

	rec := &recorder{}
	if _, err := Git(ctx, rec, here(dir), "status"); err != nil {
		t.Fatal(err)
	}
	c := rec.got
	if c.WaitDelay != 2*time.Second || c.LimitRequired || c.SplitStderr || c.Contained ||
		c.GitContextLimit || c.Env != nil || c.Kind != KindGit || strings.Join(c.Argv, " ") != "git status" {
		t.Fatalf("command %+v", c)
	}

	limited := git.WithProcessLimit(ctx, git.ShadowProcessLimit)
	c = Command{In: here(dir), Argv: []string{"git", "rev-parse", "--is-inside-work-tree"}, GitContextLimit: true}
	res, err := Local{}.Run(limited, c)
	if err != nil || res.Output != "true\n" {
		t.Fatalf("under the context's git limit: res=%+v err=%v", res, err)
	}
	c.Argv = []string{"sh", "-c", "true"}
	if _, err := (Local{}).Run(limited, c); err == nil {
		t.Fatal("the git limit was accepted for a command that is not git")
	}
}

func TestGitSubcommandsThatOnlyRead(t *testing.T) {
	reading := strings.Fields("cat-file cherry diff for-each-ref log ls-files ls-remote ls-tree " +
		"merge-base name-rev rev-list rev-parse show show-ref status")
	for _, sub := range reading {
		for _, args := range [][]string{{sub}, {"-c", "a.b=c", "-C", "x", "-c", "d.e=f", sub, "--x"}} {
			if gitWrites(args) {
				t.Errorf("git %v counts as writing", args)
			}
		}
	}
	for _, line := range []string{"commit", "branch", "config", "tag", "worktree list", "remote",
		"symbolic-ref HEAD", "push", "merge", "-C log commit", "-c log commit", "-c", ""} {
		if !gitWrites(strings.Fields(line)) {
			t.Errorf("git %q counts as reading", line)
		}
	}

	// The runner decides for git, whatever the caller said.
	res, _ := Local{}.Run(context.Background(), Command{In: here(t.TempDir()), Argv: []string{"git", "status"}, Writes: true})
	if res.Writes {
		t.Error("git status was reported as writing")
	}
	res, _ = Local{}.Run(context.Background(), Command{In: here(t.TempDir()), Argv: []string{"git", "init", "--quiet"}})
	if !res.Writes {
		t.Error("git init was reported as reading")
	}
}

func TestRunnerImports(t *testing.T) {
	allowed := map[string]bool{
		"github.com/dmz006/datawatch/internal/proclimit": true,
		"github.com/dmz006/datawatch/internal/git":       true,
		"github.com/dmz006/datawatch/internal/workarea":  true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		read++
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(path, "github.com/dmz006/datawatch/") && !allowed[path] {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	if read == 0 {
		t.Fatal("no source file was read")
	}
}

// Design piece 67: the process gets the environment, wait delay and log folder its command names.
func TestLocalGivesTheProcessWhatTheCommandAsks(t *testing.T) {
	needSh(t)
	t.Setenv("DW_CALLER_ONLY", "leaked")
	c := sh(t.TempDir(), `echo "$DW_ASKED/$DW_CALLER_ONLY"`)
	c.Env = []string{"DW_ASKED=yes"}
	res, err := Local{}.Run(context.Background(), c)
	if err != nil || res.Output != "yes/\n" {
		t.Fatalf("environment: res=%+v err=%v", res, err)
	}

	dir := t.TempDir()
	c = sh(dir, "sleep 20 & echo $! > pid")
	c.WaitDelay = 100 * time.Millisecond
	_, err = Local{}.Run(context.Background(), c)
	if raw, rerr := os.ReadFile(filepath.Join(dir, "pid")); rerr == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && pid > 1 {
			if p, ferr := os.FindProcess(pid); ferr == nil {
				_ = p.Kill()
			}
		}
	}
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("a child holding the output: err=%v, want the wait delay to end the wait", err)
	}

	logs := t.TempDir()
	c = Command{In: here(t.TempDir()), Argv: []string{"sh", "-c", `ls "$0"`, logs}, Contained: true, LogDir: logs}
	res, err = Local{}.Run(context.Background(), c)
	if err != nil || !strings.HasPrefix(res.Output, "dw-merge-check-") {
		t.Fatalf("the log is not in the folder asked for: res=%+v err=%v", res, err)
	}
}

// overLimit stands in for a process limit that fails each command and finds processes left behind.
type overLimit struct {
	why  string
	left int
}

func (overLimit) Available(context.Context) error { return nil }

func (o overLimit) Prepare(*exec.Cmd, time.Duration) (func() proclimit.Result, error) {
	return func() proclimit.Result { return proclimit.Result{Failed: o.why, Left: o.left} }, nil
}

func (overLimit) Describe() string { return "a stand-in limit" }

// Design piece 67: a caller can tell that a command was stopped, and why.
func TestLocalReportsAStoppedCommand(t *testing.T) {
	needSh(t)
	res, err := Local{}.Run(context.Background(), sh(t.TempDir(), "kill -KILL $$"))
	if err == nil || !res.Killed || res.ExitCode != -1 || res.LimitReason != "" {
		t.Fatalf("ended by a signal: res=%+v err=%v", res, err)
	}

	for _, contained := range []bool{false, true} {
		left := &proclimit.Tally{}
		ctx := proclimit.With(context.Background(), overLimit{why: "over the memory limit", left: 2}, left)
		c := sh(t.TempDir(), "true")
		c.Contained, c.LogDir = contained, t.TempDir()
		res, err := Local{}.Run(ctx, c)
		var over *proclimit.LimitError
		if !errors.As(err, &over) || res.LimitReason != "over the memory limit" || !res.Killed || res.ExitCode != 0 {
			t.Fatalf("contained=%v: a command the limit failed: res=%+v err=%v", contained, res, err)
		}
		if contained && left.Count() != 2 {
			t.Errorf("counted %d processes left behind, want 2", left.Count())
		}
	}
}

// Design piece 67: a git command that asks for it runs under the context's git limit.
func TestLocalHoldsGitToTheContextsLimit(t *testing.T) {
	needSh(t)
	ctx := git.WithProcessLimit(context.Background(), git.ProcessLimit{MemoryBytes: 2 << 30, Time: 500 * time.Millisecond})
	c := Command{In: here(t.TempDir()), Argv: []string{"git", "-c", "alias.nap=!sleep 20", "nap"}, GitContextLimit: true}
	res, err := Local{}.Run(ctx, c)
	if err == nil || res.Duration >= 15*time.Second {
		t.Fatalf("the limit's time did not stop git: res=%+v err=%v", res, err)
	}
}
