package autonomous

import "github.com/dmz006/datawatch/internal/sessionfacts"

func (m *Manager) SetSessions(s sessionfacts.Sessions) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.workSessions = s
}

//nolint:unused // read by the cards that move the engine's checks and waits onto the interface
func (m *Manager) sessions() sessionfacts.Sessions {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workSessions
}
