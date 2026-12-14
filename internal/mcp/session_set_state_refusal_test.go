package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Source: docs/api/sessions.md, the refusal of killed and failed for a live session.
// Stand-in: an HTTP server for the daemon (no auth, no real handler); no run of the tool against a real daemon yet.
func TestSetStateLiveRefusalReachesTheCaller(t *testing.T) {
	const refusal = "session is running: use the kill action (POST /api/sessions/kill)"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, refusal, http.StatusBadRequest)
	}))
	defer srv.Close()
	port, err := strconv.Atoi(srv.URL[strings.LastIndex(srv.URL, ":")+1:])
	if err != nil {
		t.Fatalf("port: %v", err)
	}
	s := &Server{webPort: port}

	res, err := s.handleSessionSetState(context.Background(), call(map[string]any{"id": "h-aa", "state": "killed"}))
	if text := resultText(t, res, err); !res.IsError || !strings.Contains(text, refusal) {
		t.Fatalf("IsError = %v, text %q, want the daemon's message as an error", res.IsError, text)
	}
}

// Source: docs/api/sessions.md, the MCP tool is told to use kill_session.
func TestSetStateLiveRefusalToolSaysWhatToUse(t *testing.T) {
	tool := (&Server{}).toolSessionSetState()
	for _, want := range []string{"refused for a live session", "kill_session"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("description %q does not say %q", tool.Description, want)
		}
	}
}
