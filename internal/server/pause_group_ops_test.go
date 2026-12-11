package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/pause"
)

// Source: operation definition design (piece 58) task 7: status and resume are produced from definitions like set.
func TestPauseGroupIsProducedFromDefinitions(t *testing.T) {
	cfg := &config.Config{}
	h := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	var seen []string
	var statusIn pause.StatusInput
	for _, def := range pause.Operations() {
		if err := h.operations.Register(def); err != nil {
			t.Fatal(err)
		}
		id := def.ID
		if err := h.operations.Bind(id, func(_ context.Context, _ ops.Call, in any) (any, error) {
			seen = append(seen, id)
			if got, ok := in.(pause.StatusInput); ok {
				statusIn = got
			}
			return pause.SetOutput{Cleared: 7}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ method, path, body, id string }{
		{http.MethodGet, "/api/pause?peers=1", "", "pause.status"},
		{http.MethodPost, "/api/pause/resume", `{"all":true}`, "pause.resume"},
	} {
		rr := httptest.NewRecorder()
		h.Handler().ServeHTTP(rr, httptest.NewRequest(c.method, c.path, strings.NewReader(c.body)))
		var out pause.SetOutput
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK || out.Cleared != 7 {
			t.Errorf("%s %s = %d %q, want the registry handler's answer", c.method, c.path, rr.Code, rr.Body)
		}
		if len(seen) == 0 || seen[len(seen)-1] != c.id {
			t.Errorf("%s %s reached %v, want %s", c.method, c.path, seen, c.id)
		}
	}
	if !statusIn.Peers {
		t.Error("the query value peers=1 did not reach the status input")
	}
}

// Source: internal/federation/mcp_tool_caps.go: each definition names the capability its tool needs.
func TestPauseStatusAndResumeNameTheirCapabilities(t *testing.T) {
	want := map[string]string{"pause.status": federation.CapPauseRead, "pause.resume": federation.CapPauseWrite}
	for _, def := range pause.Operations() {
		if need, ok := want[def.ID]; ok {
			if def.Permission != need || federation.MCPToolCap[def.Names.MCP] != need {
				t.Errorf("%s: definition %q, tool table %q, want %q", def.ID, def.Permission, federation.MCPToolCap[def.Names.MCP], need)
			}
			delete(want, def.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("not declared: %v", want)
	}
}

func pauseRoute(h *HTTPServer, method, path, body string, sessionCaps []string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if sessionCaps != nil {
		req = req.WithContext(context.WithValue(req.Context(), sessionCapsKey, sessionCaps))
	}
	rr := httptest.NewRecorder()
	h.Handler().ServeHTTP(rr, req)
	return rr
}

// Source: docs/howto/pause-new-work.md, "Pause and resume": GET /api/pause answers the state, or 503 when no store is wired.
func TestPauseStatusRouteReadsTheStateThroughTheDefinition(t *testing.T) {
	cfg := &config.Config{}
	bare := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	if rr := pauseRoute(bare, http.MethodGet, "/api/pause", "", nil); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: %d %q, want 503", rr.Code, rr.Body)
	}
	h, ps := startedPauseServer(t)
	if _, err := ps.Pause(pause.ScopeGlobal, "", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	rr := pauseRoute(h, http.MethodGet, "/api/pause?peers=true", "", nil)
	var out pause.SetOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK || !out.Paused || out.Global == nil || out.Global.Reason != "release freeze" {
		t.Fatalf("status = %d %q", rr.Code, rr.Body)
	}
	if rr := pauseRoute(h, http.MethodGet, "/api/pause", "", []string{federation.CapPauseWrite}); rr.Code != http.StatusForbidden {
		t.Errorf("a credential without pause:read got %d, want 403", rr.Code)
	}
}

// Source: docs/howto/pause-new-work.md, "Only the operator can resume": the store's refusal keeps its status through the definition.
func TestPauseResumeRouteKeepsTheStoreRules(t *testing.T) {
	h, ps := startedPauseServer(t)
	if _, err := ps.Pause(pause.ScopeGlobal, "", "freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	if rr := pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"scope":"global"}`, []string{federation.CapPauseWrite}); rr.Code != http.StatusForbidden || !ps.Snapshot().Paused {
		t.Fatalf("a session resumed: %d %q, paused=%v", rr.Code, rr.Body, ps.Snapshot().Paused)
	}
	if rr := pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"scope":"planet"}`, nil); rr.Code != http.StatusBadRequest {
		t.Errorf("unknown scope = %d %q, want 400", rr.Code, rr.Body)
	}
	rr := pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"scope":"global","actor":"cli","note":"over"}`, nil)
	var out pause.SetOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK || out.Paused || out.Cleared != 1 {
		t.Fatalf("operator resume = %d %q", rr.Code, rr.Body)
	}
}
