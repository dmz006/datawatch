// A session start the daemon marks with a model use is held to the entry's
// allowed uses, on the backend the start finally resolves to. An unmarked
// (operator) start is not.
package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
)

func startForUse(t *testing.T, srv *Server, body map[string]any, launch, use string) *httptest.ResponseRecorder {
	t.Helper()
	body["task"], body["project_dir"] = "hello", t.TempDir()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/start", bytes.NewReader(raw))
	if launch != "" {
		req.Header.Set(InternalLaunchHeader, launch)
	}
	if use != "" {
		req.Header.Set(InternalModelUseHeader, use)
	}
	w := httptest.NewRecorder()
	srv.handleStartSession(w, req)
	cleanupStartedSession(t, srv, w)
	return w
}

func TestStartSession_ModelUse_RefusesAutomatedStart(t *testing.T) {
	srv := newLLMServer(t)
	srv.manager.WithFakeTmux()
	if err := srv.inferenceReg.Add(&inference.LLM{Name: "coder", Kind: inference.KindOpenCode}); err != nil {
		t.Fatal(err)
	}
	worker := InternalLaunchValue(capacity.ClassWorker)
	before := len(srv.manager.ListSessions())
	for name, body := range map[string]map[string]any{
		"backend names a blocked entry": {"backend": "coder"},
		"llm names a blocked entry":     {"llm": "coder"},
		"bare blocked kind":             {"backend": "opencode-acp"},
	} {
		w := startForUse(t, srv, body, worker, string(inference.UseTask))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "model use refused") {
			t.Errorf("%s: status %d body %s, want 403 with the refusal", name, w.Code, w.Body.String())
		}
	}
	if got := len(srv.manager.ListSessions()); got != before {
		t.Fatalf("a refused start created a session (%d -> %d)", before, got)
	}
}

// A routing rule fills an empty backend inside the start: the check sees the
// backend that would really run.
func TestStartSession_ModelUse_ChecksResolvedBackend(t *testing.T) {
	srv := newLLMServer(t)
	srv.manager.WithFakeTmux()
	if srv.cfg == nil {
		srv.cfg = &config.Config{}
	}
	srv.cfg.Session.RoutingRules = []config.RoutingRule{{Pattern: "hello", Backend: "opencode"}}
	w := startForUse(t, srv, map[string]any{}, InternalLaunchValue(capacity.ClassWorker), string(inference.UseTask))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s, want 403", w.Code, w.Body.String())
	}
}

func TestStartSession_ModelUse_AllowsApprovedAndOperator(t *testing.T) {
	srv := newLLMServer(t)
	srv.manager.WithFakeTmux()
	worker := InternalLaunchValue(capacity.ClassWorker)
	if w := startForUse(t, srv, map[string]any{"backend": "shell"}, "", ""); w.Code != http.StatusOK {
		t.Fatalf("operator start on a blocked kind: status %d body %s, want 200", w.Code, w.Body.String())
	}
	if err := srv.inferenceReg.Add(&inference.LLM{Name: "sh", Kind: inference.KindShell, Uses: []string{"task"}}); err != nil {
		t.Fatal(err)
	}
	if w := startForUse(t, srv, map[string]any{"backend": "sh"}, worker, string(inference.UseTask)); w.Code != http.StatusOK {
		t.Fatalf("entry that allows task work: status %d body %s, want 200", w.Code, w.Body.String())
	}
}

func TestLLMUsesRESTRoundTrip(t *testing.T) {
	srv := newLLMServer(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		srv.handleLLMs(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	if w := do(http.MethodPost, "/api/llms", `{"name":"u","kind":"ollama","uses":["plan"]}`); w.Code != http.StatusOK {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	stored := func() []string {
		l, err := srv.inferenceReg.Get("u")
		if err != nil {
			t.Fatal(err)
		}
		return l.Uses
	}
	if w := do(http.MethodPut, "/api/llms/u", `{"tags":["x"]}`); w.Code != http.StatusOK || len(stored()) != 1 {
		t.Fatalf("update without uses must keep it: %d %v", w.Code, stored())
	}
	if w := do(http.MethodPut, "/api/llms/u", `{"uses":[]}`); w.Code != http.StatusOK || len(stored()) != 0 {
		t.Fatalf("empty list must restore the default: %d %v", w.Code, stored())
	}
	if w := do(http.MethodPut, "/api/llms/u", `{"uses":["planning"]}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad use accepted: %d", w.Code)
	}
}

// A marked start records the use on the session, so a later rate-limit move is
// held to it. An operator's start records none.
func TestStartSession_ModelUse_RecordsTheUseOnTheSession(t *testing.T) {
	srv := newLLMServer(t)
	srv.manager.WithFakeTmux()
	if err := srv.inferenceReg.Add(&inference.LLM{Name: "sh", Kind: inference.KindShell, Uses: []string{"check"}}); err != nil {
		t.Fatal(err)
	}
	for _, use := range []string{string(inference.UseCheck), ""} {
		launch, backend := "", "shell"
		if use != "" {
			backend = "sh"
			launch = InternalLaunchValue(capacity.ClassWorker)
		}
		w := startForUse(t, srv, map[string]any{"backend": backend}, launch, use)
		if w.Code != http.StatusOK {
			t.Fatalf("use %q: status %d %s", use, w.Code, w.Body.String())
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		sess, ok := srv.manager.GetSession(out.ID)
		if !ok {
			t.Fatalf("use %q: session %q not found", use, out.ID)
		}
		if sess.ModelUse != use {
			t.Errorf("session use = %q, want %q", sess.ModelUse, use)
		}
	}
}
