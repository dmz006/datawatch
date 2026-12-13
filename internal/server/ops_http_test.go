// Source: the operation definition design (piece 58), part A, "the web API adapter".

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/ops"
)

type opsStandInInput struct {
	Reason string `json:"reason"`
}

type opsStandInError struct{}

func (opsStandInError) Error() string   { return "pause is not available" }
func (opsStandInError) HTTPStatus() int { return http.StatusServiceUnavailable }

// opsStandIn defines POST /api/pause, the stand-in for the pause-set definition that has not moved yet.
func opsStandIn(t *testing.T, handler ops.Handler) *ops.Registry {
	t.Helper()
	reg := &ops.Registry{}
	out := ops.Offer{Reason: "stand-in"}
	if err := reg.Register(ops.Definition{
		ID:         "pause.set",
		Input:      reflect.TypeOf(opsStandInInput{}),
		Output:     reflect.TypeOf(map[string]string{}),
		Names:      ops.Names{REST: ops.RESTName{Method: http.MethodPost, Path: "/api/pause"}},
		Permission: federation.CapPauseWrite,
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: ops.Offer{Offered: true}, MCP: out, CLI: out, Chat: out, OpenAPI: out,
			WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Bind("pause.set", handler); err != nil {
		t.Fatal(err)
	}
	return reg
}

func opsDo(h http.HandlerFunc, method, body string, sessionCaps []string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/pause", strings.NewReader(body))
	if sessionCaps != nil {
		req = req.WithContext(context.WithValue(req.Context(), sessionCapsKey, sessionCaps))
	}
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

// "A method with no definition falls back to the existing hand-written handler, so one method moves at a time."
func TestMethodWithoutDefinitionReachesTheOldHandler(t *testing.T) {
	s, ps, _ := pauseServer(t)
	ran := 0
	route := s.opsRoute(opsStandIn(t, func(context.Context, ops.Call, any) (any, error) {
		ran++
		return map[string]string{"from": "definition"}, nil
	}), "/api/pause", s.handlePause)

	if rr := opsDo(route, http.MethodGet, "", nil); rr.Code != http.StatusOK || pauseSnap(t, rr).Paused || ran != 0 {
		t.Fatalf("GET has no definition: %d %q, definition ran %d times", rr.Code, rr.Body, ran)
	}
	if rr := opsDo(route, http.MethodDelete, "", nil); rr.Code != http.StatusMethodNotAllowed || ran != 0 {
		t.Fatalf("DELETE has no definition: %d %q", rr.Code, rr.Body)
	}
	rr := opsDo(route, http.MethodPost, `{"scope":"global","reason":"x"}`, nil)
	if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != `{"from":"definition"}` || ran != 1 {
		t.Fatalf("POST has a definition: %d %q, ran %d times", rr.Code, rr.Body, ran)
	}
	if ps.Snapshot().Paused {
		t.Fatal("the old handler ran as well as the definition")
	}

	empty := s.opsRoute(&ops.Registry{}, "/api/pause", s.handlePause)
	if rr := opsDo(empty, http.MethodPost, `{"scope":"global","reason":"x"}`, nil); rr.Code != http.StatusOK || !ps.Snapshot().Paused {
		t.Fatalf("POST with no definitions: %d %q", rr.Code, rr.Body)
	}
}

// docs/howto/pause-new-work.md: "Setting or clearing needs pause:write". Moving a method keeps the refusal.
func TestOperationRouteRefusesAsTheOldHandlerDoes(t *testing.T) {
	s, _, _ := pauseServer(t)
	ran := 0
	route := s.opsRoute(opsStandIn(t, func(context.Context, ops.Call, any) (any, error) {
		ran++
		return map[string]string{}, nil
	}), "/api/pause", s.handlePause)
	caps := []string{federation.CapPauseRead}
	body := `{"scope":"global","reason":"x"}`

	want := opsDo(s.handlePause, http.MethodPost, body, caps)
	got := opsDo(route, http.MethodPost, body, caps)
	if got.Code != http.StatusForbidden || got.Code != want.Code || got.Body.String() != want.Body.String() || ran != 0 {
		t.Fatalf("got %d %q (ran %d), the old handler gives %d %q", got.Code, got.Body, ran, want.Code, want.Body)
	}
}

// Design part A: a handler's refusal keeps the status and text its hand-written route gave.
func TestOperationRouteKeepsTheStatusOfAFailure(t *testing.T) {
	s, _, _ := pauseServer(t)
	var fail error
	route := s.opsRoute(opsStandIn(t, func(context.Context, ops.Call, any) (any, error) {
		return nil, fail
	}), "/api/pause", s.handlePause)

	for _, c := range []struct {
		name, body, text string
		fail             error
		status           int
	}{
		{"unreadable body", `{`, "bad request: ", nil, http.StatusBadRequest},
		{"handler states a status", `{}`, "pause is not available", fmt.Errorf("%w", opsStandInError{}), http.StatusServiceUnavailable},
		{"handler states none", `{}`, "disk full", errors.New("disk full"), http.StatusInternalServerError},
	} {
		fail = c.fail
		if rr := opsDo(route, http.MethodPost, c.body, nil); rr.Code != c.status || !strings.HasPrefix(rr.Body.String(), c.text) {
			t.Errorf("%s: %d %q, want %d %q", c.name, rr.Code, rr.Body, c.status, c.text)
		}
	}
}

// docs/howto/pause-new-work.md: the pause state is read at GET /api/pause; the mounted route keeps that.
func TestMountedPauseRouteStillServesTheReadHandler(t *testing.T) {
	cfg := &config.Config{}
	h := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	rr := deliveryCall(h.Handler(), http.MethodGet, "/api/pause", "", "", nil)
	if rr.Code == http.StatusMethodNotAllowed || rr.Code == http.StatusNotFound {
		t.Fatalf("GET /api/pause: %d %q", rr.Code, rr.Body)
	}
}

// AGENT.md Federation-Parity Rule: "Read-only GET cases still need" a capability.
func TestOperationRouteFallbackRefusesAReadWithoutTheCapability(t *testing.T) {
	s, _, _ := pauseServer(t)
	route := s.opsRoute(&ops.Registry{}, "/api/pause", s.handlePause)
	if rr := opsDo(route, http.MethodGet, "", []string{}); rr.Code != http.StatusForbidden {
		t.Fatalf("GET without pause:read: %d %q", rr.Code, rr.Body)
	}
}

// Design part A: the web adapter passes who called and bounds the body it reads before the gate.
func TestOperationRoutePassesTheCallerAndBoundsTheBody(t *testing.T) {
	s, _, _ := pauseServer(t)
	var got ops.Call
	ran := 0
	route := s.opsRoute(opsStandIn(t, func(_ context.Context, c ops.Call, _ any) (any, error) {
		got, ran = c, ran+1
		return map[string]string{}, nil
	}), "/api/pause", s.handlePause)
	opsDo(route, http.MethodPost, `{}`, []string{federation.CapPauseWrite})
	if got.Caller.Kind == "" || ran != 1 {
		t.Fatalf("caller %+v, ran %d", got.Caller, ran)
	}
	big := `{"reason":"` + strings.Repeat("x", requestMaxBody) + `"}`
	if rr := opsDo(route, http.MethodPost, big, nil); rr.Code != http.StatusBadRequest || ran != 1 {
		t.Fatalf("oversized body: %d, ran %d", rr.Code, ran)
	}
}
