package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/pause"
)

// startedPauseServer is a server as the daemon's start function leaves it: built, then given its pause store.
func startedPauseServer(t *testing.T) (*HTTPServer, *pause.Store) {
	t.Helper()
	cfg := &config.Config{}
	h := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.SetPause(ps)
	return h, ps
}

func postPause(h *HTTPServer, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/pause", strings.NewReader(body)))
	return rr
}

// Source: operation definition design (piece 58), "a definition is two parts, the description and the handler".
func TestEveryDefinitionHasAHandlerAfterStart(t *testing.T) {
	h, _ := startedPauseServer(t)
	defs := pause.Operations()
	if len(defs) == 0 {
		t.Fatal("no pause definitions")
	}
	for _, def := range defs {
		if _, ok := h.operations.Get(def.ID); !ok {
			t.Errorf("%s is not in the server's registry", def.ID)
			continue
		}
		_, err := h.operations.Call(context.Background(), def.ID, ops.Call{}, []byte(`{}`))
		if errors.Is(err, ops.ErrNoHandler) || errors.Is(err, ops.ErrUnknownOperation) {
			t.Errorf("%s has no handler after start: %v", def.ID, err)
		}
	}
	for _, def := range h.operations.All() {
		if !slices.ContainsFunc(defs, func(d ops.Definition) bool { return d.ID == def.ID }) {
			t.Errorf("the registry holds %s, which no package declares", def.ID)
		}
	}
}

// Source: docs/howto/pause-new-work.md, "Pause and resume": the REST row is POST /api/pause with the same body as before.
func TestPauseSetRouteStillPausesAndKeepsTheClaimedActor(t *testing.T) {
	h, ps := startedPauseServer(t)
	rr := postPause(h, `{"scope":"global","reason":"release freeze","actor":"cli","undeclared":1}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rr.Code, rr.Body)
	}
	var out pause.SetOutput
	dec := json.NewDecoder(bytes.NewReader(rr.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("answer %q does not fit the declared output: %v", rr.Body, err)
	}
	if !out.Paused || out.Global == nil || out.Global.Reason != "release freeze" || out.Global.By != "cli" {
		t.Fatalf("answer = %+v", out)
	}
	if got := ps.Snapshot().Global; got == nil || got.By != "cli" {
		t.Fatalf("stored pause = %+v, want actor cli", got)
	}
}

// Source: docs/howto/pause-new-work.md, "Only the operator can resume": a label in the body is accepted from the operator only.
func TestPauseSetRouteTreatsAnActorLikeTheOldHandler(t *testing.T) {
	h, ps := startedPauseServer(t)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/pause", strings.NewReader(`{"scope":"global","reason":"x","actor":"cli"}`))
	req = req.WithContext(context.WithValue(req.Context(), sessionCapsKey, []string{federation.CapPauseWrite}))
	h.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rr.Code, rr.Body)
	}
	if got := ps.Snapshot().Global; got == nil || !strings.HasPrefix(got.By, "session") {
		t.Fatalf("stored pause = %+v, a session credential must be named as a session", got)
	}
}

// Source: internal/pause/store.go: the refusal rules stay in the store, so each keeps its status and its words.
func TestPauseSetRouteKeepsTheStoreRefusals(t *testing.T) {
	h, ps := startedPauseServer(t)
	for _, c := range []struct{ name, body, text string }{
		{"empty reason", `{"scope":"global"}`, "reason"},
		{"project pause with no project", `{"scope":"project","reason":"x"}`, pause.ErrProjectRequired.Error()},
		{"unknown scope", `{"scope":"planet","reason":"x"}`, pause.ErrBadScope.Error()},
		{"unreadable body", `not json`, "bad request: "},
	} {
		rr := postPause(h, c.body)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), c.text) {
			t.Errorf("%s: %d %q, want 400 holding %q", c.name, rr.Code, rr.Body, c.text)
		}
	}
	if ps.Snapshot().Paused {
		t.Fatal("a refused call paused work")
	}
}

// Source: decision of 2026-12-11 on card B3-45: the input is scope, reason, project, all_peers and peers; a body actor is read but not offered.
func TestPauseSetInputOffersOnlyTheFiveFields(t *testing.T) {
	def := pause.SetDefinition()
	var names []string
	for _, f := range reflect.VisibleFields(def.Input) {
		if f.IsExported() {
			names = append(names, strings.Split(f.Tag.Get("json"), ",")[0])
		}
	}
	want := []string{"scope", "reason", "project", "all_peers", "peers"}
	if !slices.Equal(names, want) {
		t.Fatalf("offered input fields = %v, want %v", names, want)
	}
	if def.Record != (ops.Record{}) {
		t.Fatalf("record = %+v: the pause store writes its own audit line", def.Record)
	}
}

// Source: internal/federation/mcp_tool_caps.go: the definition and the tool table name one capability.
func TestPauseSetDefinitionNamesTheCapabilityOfTheRoute(t *testing.T) {
	def := pause.SetDefinition()
	if def.Permission != federation.CapPauseWrite || federation.MCPToolCap[def.Names.MCP] != def.Permission {
		t.Fatalf("definition %q, constant %q, tool table %q", def.Permission, federation.CapPauseWrite, federation.MCPToolCap[def.Names.MCP])
	}
	if def.Names.REST.Method != http.MethodPost || def.Names.REST.Path != "/api/pause" || def.Names.MCP != "pause_set" {
		t.Fatalf("names = %+v", def.Names)
	}
}
