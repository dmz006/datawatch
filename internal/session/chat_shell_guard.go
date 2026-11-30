package session

import "errors"

// ErrNoChatRoute is returned when a chat backend's message has no model
// conversation to go to and is not typed into the pane.
var ErrNoChatRoute = errors.New("not typed: no model conversation takes input for this session, so its terminal's shell would run the text; start a new session in chat mode")

// IsChatBackend reports whether a session of this backend family takes its
// messages through a model conversation, never through its terminal.
func IsChatBackend(family string) bool {
	return family == "ollama" || family == "openwebui"
}

// refuseChatTextIntoShell closes the pane fallback of an Ollama or OpenWebUI
// message: the daemon starts no program in their panes, and what is seen on
// the pane's terminal does not show who will read typed text, so the text is
// never typed. A terminal that has no way to list its processes is left as it
// is.
func (m *Manager) refuseChatTextIntoShell(snap *Session) error {
	if !IsChatBackend(snap.BackendFamily) {
		return nil
	}
	if _, canList := m.tmux.(PanePIDer); !canList && m.paneProcsFn == nil {
		return nil
	}
	return ErrNoChatRoute
}
