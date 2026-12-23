package autonomous

import (
	"context"
	"time"
)

type ScriptStepClass string

const (
	ScriptStepDone        ScriptStepClass = "done"
	ScriptStepModelMayFix ScriptStepClass = "model_may_fix"
	ScriptStepCouldNotRun ScriptStepClass = "could_not_run"
)

type ScriptStepResult struct {
	Class       ScriptStepClass
	ExitCode    int
	Report      string
	Reason      string
	Interrupted bool
}

func (m *Manager) runScriptStep(ctx context.Context, dir string, check GateCheck, timeout time.Duration) (ScriptStepResult, error) {
	return runScriptStepWith(ctx, m.waitDirUnpaused, dir, check, timeout)
}

func runScriptStepWith(ctx context.Context, wait func(ctx context.Context, dir string) error, dir string, check GateCheck, timeout time.Duration) (ScriptStepResult, error) {
	if err := wait(ctx, dir); err != nil {
		return ScriptStepResult{}, err
	}
	gate := RunScriptGate(ctx, check, dir, timeout)
	class := ScriptStepCouldNotRun
	switch {
	case gate.Passed:
		class = ScriptStepDone
	case gate.ExitCode == 1:
		class = ScriptStepModelMayFix
	}
	return ScriptStepResult{
		Class:       class,
		ExitCode:    gate.ExitCode,
		Report:      gate.Output,
		Reason:      gate.Reason,
		Interrupted: gate.Interrupted,
	}, nil
}
