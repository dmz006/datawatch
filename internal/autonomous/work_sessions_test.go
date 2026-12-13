package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/sessionfacts"
)

type stubSessions struct{ sessionfacts.Sessions }

// Design piece 66, phase one: the engine keeps the session adapter it is given, and sessions() returns it.
func TestSetSessionsKeepsTheAdapter(t *testing.T) {
	m := &Manager{}
	stub := stubSessions{}
	m.SetSessions(stub)
	if got := m.sessions(); got != sessionfacts.Sessions(stub) {
		t.Errorf("sessions() = %v, want the adapter that SetSessions was given", got)
	}
}
