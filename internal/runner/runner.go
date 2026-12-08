// Package runner runs a command (git, a check, a release step) in a work folder, for core code only.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/proclimit"
	"github.com/dmz006/datawatch/internal/workarea"
)

type Kind string

const (
	KindGit     Kind = "git"
	KindCheck   Kind = "check"
	KindRelease Kind = "release"
)

type Command struct {
	In   workarea.Place
	Argv []string
	// Env is the whole environment; nil is what exec does.
	Env       []string
	Timeout   time.Duration // 0: none beyond the context
	WaitDelay time.Duration
	Kind      Kind
	Writes    bool // for a git command the runner decides
	// Contained stops whatever the command starts. Its output passes through a file in LogDir,
	// and it always requires the context's limit, being meant for a project's own commands.
	Contained bool
	LogDir    string
	// LimitRequired refuses to run where the context's limit cannot be had.
	LimitRequired   bool
	GitContextLimit bool // also hold git to the process limit the context carries
	SplitStderr     bool
}

type Result struct {
	ExitCode int // -1: ended by a signal, or never started
	Output   string
	Stderr   string // only when split
	Duration time.Duration
	Killed   bool
	// LimitReason is set when the limit failed the command, whose ExitCode may still be 0.
	LimitReason string
	Writes      bool
}

type Runner interface {
	// Run returns the underlying run's error unchanged, so each caller maps it its own way.
	Run(ctx context.Context, c Command) (Result, error)
}

// Local runs commands on this machine.
type Local struct{}

func (Local) Run(ctx context.Context, c Command) (Result, error) {
	res := Result{ExitCode: -1, Writes: c.Writes}
	if len(c.Argv) == 0 {
		return res, errors.New("runner: no command")
	}
	isGit := c.Argv[0] == "git"
	if isGit {
		res.Writes = gitWrites(c.Argv[1:])
	}
	if c.In.Machine != workarea.MachineLocal {
		return res, fmt.Errorf("runner: cannot run on machine %q", c.In.Machine)
	}
	// The git limit and containment each set how the process is stopped; one would undo the other.
	if c.GitContextLimit && (!isGit || c.Contained) {
		return res, errors.New("runner: the git limit is only for a git command that is not contained")
	}
	if c.Contained && c.SplitStderr {
		return res, errors.New("runner: a contained command cannot keep stderr apart")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}

	var cmd *exec.Cmd
	if c.GitContextLimit {
		limited, done := git.Command(ctx, c.Argv[1:]...)
		defer done()
		cmd = limited
	} else {
		cmd = exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...) // #nosec G204 -- core code builds the arguments
	}
	cmd.Dir = c.In.Path
	if c.Env != nil {
		cmd.Env = c.Env
	}
	if c.WaitDelay > 0 {
		cmd.WaitDelay = c.WaitDelay
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if c.SplitStderr {
		cmd.Stderr = &errOut
	}

	started := time.Now()
	var err error
	switch {
	case c.Contained:
		err = runContained(ctx, cmd, &out, c.LogDir)
	case c.LimitRequired:
		err = proclimit.Run(ctx, cmd)
	default:
		err = proclimit.RunWhereHad(ctx, cmd)
	}

	res.Duration = time.Since(started)
	res.Output, res.Stderr = out.String(), errOut.String()
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	var over *proclimit.LimitError
	if errors.As(err, &over) && ctx.Err() == nil {
		res.LimitReason = over.Why
	}
	res.Killed = err != nil && cmd.ProcessState != nil &&
		(ctx.Err() != nil || res.LimitReason != "" || res.ExitCode < 0)
	return res, err
}

const gitWaitDelay = 2 * time.Second

// Git answers as the engine's own git helper does, so that a caller can move onto it unchanged.
func Git(ctx context.Context, r Runner, in workarea.Place, args ...string) (string, error) {
	res, err := r.Run(ctx, Command{In: in, Argv: append([]string{"git"}, args...), Kind: KindGit, WaitDelay: gitWaitDelay})
	if cerr := ctx.Err(); cerr != nil && err != nil && len(args) > 0 {
		return res.Output, fmt.Errorf("git %s: %w", args[0], cerr)
	}
	return res.Output, err
}

// Subcommands with a reading and a writing form are left out, so they count as writing.
var gitReads = map[string]bool{
	"cat-file": true, "cherry": true, "diff": true, "for-each-ref": true, "log": true,
	"ls-files": true, "ls-remote": true, "ls-tree": true, "merge-base": true, "name-rev": true,
	"rev-list": true, "rev-parse": true, "show": true, "show-ref": true, "status": true,
}

func gitWrites(args []string) bool {
	for len(args) >= 2 && (args[0] == "-c" || args[0] == "-C") {
		args = args[2:]
	}
	return len(args) == 0 || !gitReads[args[0]]
}
