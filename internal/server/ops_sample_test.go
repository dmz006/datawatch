// Source: the operation definition design (piece 58) and its done check: one definition appears on the web API route.
// Stand-in: the test's own opsRoute mount, not the Server.New mux; pause_group_ops_test.go runs the pause routes on New().

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/ops/opstest"
)

func TestSampleOperationOnWebAPI(t *testing.T) {
	s, _, _ := pauseServer(t)
	reg, err := opstest.Registry()
	if err != nil {
		t.Fatal(err)
	}
	def := opstest.Definition()
	route := s.opsRoute(reg, def.Names.REST.Path, http.NotFound)
	send := func(method, body string, caps []string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, def.Names.REST.Path, strings.NewReader(body))
		if caps != nil {
			req = req.WithContext(context.WithValue(req.Context(), sessionCapsKey, caps))
		}
		rr := httptest.NewRecorder()
		route(rr, req)
		return rr
	}

	rr := send(def.Names.REST.Method, `{"text":"hello","loud":true,"tags":["a","b"]}`, nil)
	if want := `{"echo":"HELLO","tags":["a","b"]}`; rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != want {
		t.Fatalf("POST %s: %d %q, want %s", def.Names.REST.Path, rr.Code, rr.Body, want)
	}
	if rr := send(def.Names.REST.Method, `{"loud":true}`, nil); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"text" is required`) {
		t.Fatalf("missing required input: %d %q", rr.Code, rr.Body)
	}
	if rr := send(def.Names.REST.Method, `{"text":"hello"}`, []string{"pause:read"}); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), def.Permission) {
		t.Fatalf("caller without %s: %d %q", def.Permission, rr.Code, rr.Body)
	}
	if rr := send(def.Names.REST.Method, `{"text":"hello"}`, []string{def.Permission}); rr.Code != http.StatusOK {
		t.Fatalf("caller with %s: %d %q", def.Permission, rr.Code, rr.Body)
	}
	if rr := send(http.MethodGet, "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("GET has no definition, so it goes to the old handler: %d", rr.Code)
	}
}
