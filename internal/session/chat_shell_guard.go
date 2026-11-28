package session

import "errors"

// ErrNoChatRoute is returned when a chat backend's message has no model
// conversation to go to and is not typed into the pane.
var ErrNoChatRoute = errors.New("not typed: no model conversation takes input for this session, so its terminal's shell would run the text; start a new session in chat mode")

// refuseChatTextIntoShell holds the pane fallback of an Ollama or OpenWebUI
// message. The daemon starts no program in their panes, so the text is typed
// only when something other than the pane's own shell is seen to read the
// keyboard: a program a person started there. An unreadable process list or
// an unrecognised pane shell refuses. A terminal that has no way to list its
// processes is left as it is.
func (m *Manager) refuseChatTextIntoShell(snap *Session) error {
	if snap.BackendFamily != "ollama" && snap.BackendFamily != "openwebui" {
		return nil
	}
	if _, canList := m.tmux.(PanePIDer); !canList && m.paneProcsFn == nil {
		return nil
	}
	shellPID, tty, procs, listed := m.paneProcesses(snap.TmuxSession)
	if !listed {
		return ErrNoChatRoute
	}
	shell, found := paneShellRow(shellPID, tty, procs)
	if !found || shell.tpgid <= 0 || shellReadsKeyboard(shellPID, tty, procs) {
		return ErrNoChatRoute
	}
	return nil
}
