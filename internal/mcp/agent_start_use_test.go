package mcp

import (
	"context"
	"net/http"
	"testing"

	"github.com/dmz006/datawatch/internal/federation"
)

// start_session called with a session's credential marks the daemon's own
// loopback start as an agent's; the operator's call does not.
func TestStartSession_AgentCallIsMarked(t *testing.T) {
	var marks []string
	s := capacityTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		marks = append(marks, r.Header.Get(federation.HeaderAgentStart))
		_, _ = w.Write([]byte(`{"id":"ab12"}`))
	})
	args := map[string]any{"task": "t", "chrome": true}
	for _, ctx := range []context.Context{federation.WithCallerSessionID(context.Background(), "h-abcd"), context.Background()} {
		if _, err := s.handleStartSession(ctx, callReq(args)); err != nil {
			t.Fatal(err)
		}
	}
	if len(marks) != 2 || marks[0] != "1" || marks[1] != "" {
		t.Fatalf("agent-start marks = %q, want [1 \"\"]", marks)
	}
}
