package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/inference"
)

// A start made with a session's own credential needs the task use; the same
// start by the operator does not.
func TestAgentStartHeldToTaskUse(t *testing.T) {
	srv := claudeRowServer(t, &inference.LLM{Name: "claude-code", Kind: inference.KindClaudeCode, Model: "haiku", Uses: []string{"check", "helper"}})
	srv.manager.SetUseCheck(func(chosen, launches, use string) error {
		return inference.CheckStartUse(srv.inferenceReg, chosen, launches, inference.Use(use))
	})
	asAgent := func(r *http.Request) *http.Request {
		return r.WithContext(context.WithValue(r.Context(), sessionCapsKey, []string{federation.CapSessionsWrite, federation.CapSessionsInput}))
	}
	post := func(h http.HandlerFunc, path string, body map[string]any, mod func(*http.Request) *http.Request) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		if mod != nil {
			req = mod(req)
		}
		w := httptest.NewRecorder()
		h(w, req)
		return w
	}
	start := func() map[string]any {
		return map[string]any{"task": "hi", "backend": "claude-code", "model": "haiku", "project_dir": t.TempDir()}
	}
	for name, mod := range map[string]func(*http.Request) *http.Request{
		"session credential": asAgent,
		"daemon call for an agent": func(r *http.Request) *http.Request {
			r.Header.Set(federation.HeaderAgentStart, "1")
			return r
		},
		"agent naming another use": func(r *http.Request) *http.Request {
			r.Header.Set(InternalModelUseHeader, "helper")
			return asAgent(r)
		},
	} {
		w := post(srv.handleStartSession, "/api/sessions/start", start(), mod)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "model use refused: ") {
			t.Fatalf("%s: status %d body %s", name, w.Code, w.Body.String())
		}
	}
	w := post(srv.handleCommand, "/api/command", map[string]any{"text": "new: child work"}, asAgent)
	if !strings.Contains(w.Body.String(), "model use refused: ") {
		t.Fatalf("agent command new: %d %s", w.Code, w.Body.String())
	}
	if n := len(srv.manager.ListSessions()); n != 0 {
		t.Fatalf("%d sessions started by refused agent starts", n)
	}
	if w := post(srv.handleStartSession, "/api/sessions/start", start(), nil); w.Code != http.StatusOK {
		t.Fatalf("operator start: status %d body %s", w.Code, w.Body.String())
	} else {
		cleanupStartedSession(t, srv, w)
	}
}
