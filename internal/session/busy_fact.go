package session

// PaneBusy lets the session facts, put together outside this package, use the one busy probe.
func (m *Manager) PaneBusy(id string) bool {
	sess, ok := m.GetSession(id)
	return ok && m.paneBusy(sess)
}
