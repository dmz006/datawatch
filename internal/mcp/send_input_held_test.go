package mcp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// send_input into a session whose input box datawatch cannot tell is empty
// answers that the message is held, not that it was sent.
func TestSendInput_AHeldMessageIsReportedAsHeld(t *testing.T) {
	s := bl91Server(t)
	store, err := session.NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.manager.SetScheduleStore(store)
	s.manager.WithFakeTmux()
	if err := s.manager.SaveSession(&session.Session{ID: "ab12", FullID: "testhost-ab12", TmuxSession: "cs-ab12",
		BackendFamily: "shell", State: session.StateRunning, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	text := invoke(t, s.handleSendInput, map[string]any{"session_id": "testhost-ab12", "text": "hello"})
	pending := store.List(session.SchedPending)
	if len(pending) != 1 || !strings.Contains(text, "Held, not yet typed") || !strings.Contains(text, pending[0].ID) ||
		strings.Contains(text, "Input sent") {
		t.Fatalf("answer %q, pending %d", text, len(pending))
	}
}
