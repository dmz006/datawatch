package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/audit"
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

// Source: docs/howto/pause-new-work.md, "Only the operator can resume", and the interim safeguard alert: a script or CLI resume that clears a pause through the route raises one alert and one audit record naming the caller.
func TestPauseResumeRouteClearsAndRaisesTheSafeguardAlert(t *testing.T) {
	h, ps := startedPauseServer(t)
	al, err := audit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = al.Close() })
	as, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.api.auditLog = al
	h.api.alertStore = as
	if _, err := ps.Pause(pause.ScopeGlobal, "", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}

	rr := pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"scope":"global","actor":"cli","note":"freeze is over"}`, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", rr.Code, rr.Body.String())
	}
	var out pause.SetOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || out.Cleared != 1 {
		t.Fatalf("resume = %d %q, want one pause cleared", rr.Code, rr.Body.String())
	}
	if _, blocked := ps.Blocked("/x"); blocked {
		t.Fatal("the resume must take effect")
	}
	got := as.List()
	if len(got) != 1 {
		t.Fatalf("a script resume raised %d alerts, want 1: %+v", len(got), got)
	}
	text := alertTitle(got[0]) + "\n" + alertBody(got[0])
	for _, want := range []string{"cli", "resume", "global", "freeze is over"} {
		if !strings.Contains(text, want) {
			t.Errorf("alert text lacks %q:\n%s", want, text)
		}
	}
	entries := safeguardEntries(t, al)
	if len(entries) != 1 {
		t.Fatalf("a script resume wrote %d safeguard entries, want 1", len(entries))
	}
	d := entries[0].Details
	if d["action"] != "pause_resume" || d["claimed_actor"] != "cli" || d["alert_raised"] != true {
		t.Errorf("audit details = %+v", d)
	}
}

// Source: docs/howto/pause-new-work.md, "Multiple daemons": a resume goes to the named peers or, with all_peers, to every enabled peer, and the answer carries each peer's own state.
func TestPauseResumeRouteForwardsToThePeersItNames(t *testing.T) {
	h, ps := startedPauseServer(t)
	if _, err := ps.Pause(pause.ScopeGlobal, "", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	fp := &fakePeer{state: pauseResponse{}}
	ts := httptest.NewServer(fp.handler())
	defer ts.Close()
	h.api.cfg.Servers = []config.RemoteServerConfig{{Name: "laptop", URL: ts.URL, Token: "peer-token", Enabled: true}}

	rr := pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"scope":"global","actor":"cli","peers":["laptop"]}`, nil)
	var out pause.SetOutput
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK || out.Cleared != 1 {
		t.Fatalf("resume to the named peer = %d %q", rr.Code, rr.Body.String())
	}
	if p := out.Peers["laptop"]; !p.OK || p.Error != "" {
		t.Fatalf("the named peer must be resumed: %+v", out.Peers)
	}

	// all_peers reaches the same enabled peer when no list is named.
	rr = pauseRoute(h, http.MethodPost, "/api/pause/resume", `{"all":true,"actor":"cli","all_peers":true}`, nil)
	out = pause.SetOutput{}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("resume all to every peer = %d %q", rr.Code, rr.Body.String())
	}
	if p := out.Peers["laptop"]; !p.OK || p.Error != "" {
		t.Fatalf("all_peers must reach the enabled peer: %+v", out.Peers)
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if len(fp.calls) != 2 {
		t.Fatalf("peer calls = %v, want one resume for the named peer and one for all_peers", fp.calls)
	}
	for i, c := range fp.calls {
		if !strings.HasPrefix(c, "POST /api/pause/resume ") {
			t.Errorf("peer call %d = %q", i, c)
		}
	}
	if !strings.Contains(fp.calls[0], `"scope":"global"`) {
		t.Errorf("the named-peer resume must carry the local scope: %q", fp.calls[0])
	}
	if !strings.Contains(fp.calls[1], `"all":true`) {
		t.Errorf("the all_peers resume must carry all: %q", fp.calls[1])
	}
}
