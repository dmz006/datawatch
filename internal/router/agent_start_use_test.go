package router

import (
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

// A chat `new:` sent on a session's behalf needs the task use; the operator's
// own `new:` does not.
func TestHandleNew_AgentNeedsTaskUse(t *testing.T) {
	m, err := session.NewManager("testhost", t.TempDir(), "echo", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m.WithFakeTmux()
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(m.WaitBackground)
	checks := 0
	m.SetUseCheck(func(_, _, use string) error {
		checks++
		return inference.CheckUse(nil, "opencode", inference.Use(use))
	})
	r := NewRouter("testhost", "g", &captureBackend{capture: func(string) {}}, m, 20, nil)
	out := strings.Join(r.HandleAttributedTestMessage("new: child work", ConfigureAttribution{Caller: "session:testhost-abcd"}), "\n")
	if !strings.Contains(out, "model use refused: ") || len(m.ListSessions()) != 0 {
		t.Fatalf("agent new: sessions=%d reply=%q", len(m.ListSessions()), out)
	}
	r.HandleAttributedTestMessage("new: my own work", ConfigureAttribution{})
	if checks != 1 {
		t.Fatalf("checks = %d, want only the agent's", checks)
	}
}
