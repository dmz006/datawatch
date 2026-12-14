// Model uses for starts nobody typed: a schedule, a pipeline task or an
// agent's own start. The daemon wires the check; a start that sets no
// RequireUse (an operator's own) is never asked.

package session

import (
	"errors"

	"github.com/dmz006/datawatch/internal/llm"
)

// UseTaskWork is the model use a start needs when it does automated work.
const UseTaskWork = "task"

// ErrStartingUp refuses a checked start before the daemon has loaded its model
// list. It is a wait (IsStartWait), never a schedule failure.
var ErrStartingUp = errors.New("daemon is still starting: the model list is not loaded yet")

// StartUseCheck refuses a start whose model entry does not allow use. chosen is
// the entry or kind the caller named ("" for none); launches is the backend the
// start runs.
type StartUseCheck func(chosen, launches, use string) error

// SetUseCheck wires the model-use check. Nil (the default) checks nothing.
func (m *Manager) SetUseCheck(fn StartUseCheck) {
	m.mu.Lock()
	m.useCheck = fn
	m.mu.Unlock()
}

// launchBackend is the backend a start with opt runs: the named one when it can
// be launched, else the manager default.
func (m *Manager) launchBackend(opt *StartOptions) string {
	if opt != nil && opt.Backend != "" {
		if opt.LaunchFn != nil {
			return opt.Backend
		}
		if _, err := llm.Get(opt.Backend); err == nil {
			return opt.Backend
		}
	}
	if name := m.ActiveBackend(); name != "" {
		return name
	}
	return "claude-code"
}

// runsModel reports whether a start with opt runs a model: a subprocess and the
// shell backend run only a command.
func (m *Manager) runsModel(opt *StartOptions) bool {
	return (opt == nil || !opt.Subprocess) && m.launchBackend(opt) != "shell"
}

// CheckRequiredUse refuses a start that sets RequireUse and whose model entry
// does not allow it. Start calls it before anything of the session exists.
func (m *Manager) CheckRequiredUse(opt *StartOptions) error {
	if opt == nil || opt.RequireUse == "" || opt.Subprocess {
		return nil
	}
	m.mu.Lock()
	check := m.useCheck
	m.mu.Unlock()
	if check == nil {
		return nil
	}
	chosen := opt.LLMRef
	if chosen == "" {
		chosen = opt.UseRef
	}
	if chosen == "" {
		chosen = opt.Backend
	}
	return check(chosen, m.launchBackend(opt), opt.RequireUse)
}
