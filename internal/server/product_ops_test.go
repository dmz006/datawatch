package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/planrecords"
)

type productRig struct {
	h      *HTTPServer
	cfg    *config.Config
	store  *planrecords.Store
	mu     sync.Mutex
	actors []string
}

// startedProductServer is a server as the daemon's start function leaves it, with two registered projects and a plan store.
func startedProductServer(t *testing.T) *productRig {
	t.Helper()
	cfg := &config.Config{}
	cfg.Projects = map[string]config.ProjectConfigEntry{"datawatch": {}, "datawatch-app": {}, "hacs": {}}
	h := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	rig := &productRig{h: h, cfg: cfg}
	store, err := planrecords.Open(t.TempDir(), nil, planrecords.Options{
		Audit: func(_, _ string, d map[string]any) {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			rig.actors = append(rig.actors, d["actor"].(string))
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rig.store = store
	ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.SetPlanRecords(store)
	h.SetPause(ps)
	return rig
}

func (r *productRig) send(method, path, body string, caps ...string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if len(caps) > 0 {
		req = req.WithContext(context.WithValue(req.Context(), sessionCapsKey, caps))
	}
	r.h.Handler().ServeHTTP(rr, req)
	return rr
}

func (r *productRig) product(t *testing.T, rr *httptest.ResponseRecorder) planrecords.ProductView {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	var out planrecords.ProductView
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("answer %q: %v", rr.Body, err)
	}
	return out
}

// Source: docs/howto/plan-records.md, "Products", and the operation definition design (piece 58): one definition, every surface.
func TestProductOperationsOnEverySurface(t *testing.T) {
	rig := startedProductServer(t)
	defs := planrecords.ProductOperations()
	wantIDs := []string{"product.archive", "product.create", "product.get", "product.list", "product.update"}
	var ids []string
	for _, def := range defs {
		ids = append(ids, def.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("definitions = %v, want %v", ids, wantIDs)
	}
	files := map[string]map[string]map[string]string{}
	for _, rel := range apiDescriptions {
		files[rel] = operationNodes(t, rel)
	}
	for _, def := range defs {
		if _, ok := rig.h.operations.Get(def.ID); !ok {
			t.Errorf("%s is not in the server's registry after start", def.ID)
		}
		if !def.Surfaces.REST.Offered || !def.Surfaces.MCP.Offered || !strings.HasPrefix(def.Names.MCP, "product_") {
			t.Errorf("%s: REST and the tool must be offered: %+v", def.ID, def.Surfaces)
		}
		if def.Surfaces.CLI.Offered || def.Surfaces.Chat.Offered || len(def.Names.CLI.Words) > 0 || def.Names.Chat.Verb != "" ||
			!strings.Contains(def.Surfaces.CLI.Reason, "not yet carried by the produced adapters") || def.Surfaces.CLI.Reason != def.Surfaces.Chat.Reason {
			t.Errorf("%s: the command line and chat must be declared not offered with the produced-adapters reason: %+v", def.ID, def.Surfaces)
		}
		if def.Surfaces.WebApp.Screen != "" || !strings.Contains(def.Surfaces.WebApp.Reason, "operator decision O-7") {
			t.Errorf("%s: the web app must say no screen yet (O-7): %+v", def.ID, def.Surfaces.WebApp)
		}
		if got := federation.MCPToolCap[def.Names.MCP]; got != def.Permission {
			t.Errorf("%s: definition permission %q, tool table %q", def.ID, def.Permission, got)
		}
		if !federation.IsNonConfigWriteTool(def.Names.MCP) {
			t.Errorf("%s is not classed as a tool that never writes configuration", def.Names.MCP)
		}
		for _, rel := range apiDescriptions {
			if _, ok := files[rel][def.Names.REST.Path][strings.ToLower(def.Names.REST.Method)]; !ok {
				t.Errorf("%s %s is missing from %s", def.Names.REST.Method, def.Names.REST.Path, rel)
			}
		}
	}

	made := rig.product(t, rig.send(http.MethodPost, "/api/products",
		`{"title":"datawatch","goal":"One product","projects":["datawatch","datawatch-app"],"relations":[{"from_project":"datawatch-app","to_project":"datawatch","kind":"parity"}]}`))
	if made.ID != "datawatch" || made.Goal != "One product" || len(made.Projects) != 2 || len(made.Relations) != 1 || made.Archived {
		t.Fatalf("created = %+v", made)
	}
	got := rig.product(t, rig.send(http.MethodGet, "/api/products/get?ref=datawatch", ""))
	if got.UID != made.UID {
		t.Fatalf("get = %+v, want %s", got, made.UID)
	}
	updated := rig.product(t, rig.send(http.MethodPost, "/api/products/update", `{"ref":"datawatch","goal":"Four repositories","projects":["datawatch","datawatch-app","hacs"]}`))
	if updated.Goal != "Four repositories" || len(updated.Projects) != 3 || len(updated.Relations) != 1 {
		t.Fatalf("updated = %+v: a field the call left out must keep its value", updated)
	}
	var list struct{ Products []planrecords.ProductView }
	if rr := rig.send(http.MethodGet, "/api/products", ""); json.Unmarshal(rr.Body.Bytes(), &list) != nil || len(list.Products) != 1 {
		t.Fatalf("list = %d %s", rr.Code, rr.Body)
	}
	archived := rig.product(t, rig.send(http.MethodPost, "/api/products/archive", `{"ref":"datawatch","reason":"merged into another"}`))
	if !archived.Archived || archived.ArchiveReason != "merged into another" {
		t.Fatalf("archived = %+v", archived)
	}
	for query, want := range map[string]int{"": 0, "?include_archived=1": 1, "?archived_only=1": 1} {
		list.Products = nil
		rr := rig.send(http.MethodGet, "/api/products"+query, "")
		if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil || len(list.Products) != want {
			t.Errorf("list%s = %d products (%v), want %d", query, len(list.Products), err, want)
		}
	}
}

// Source: docs/howto/plan-records.md, "Products": a product has no stored status, and the answer says none.
func TestProductAnswerCarriesNoStatus(t *testing.T) {
	rig := startedProductServer(t)
	rr := rig.send(http.MethodPost, "/api/products", `{"title":"hacs product"}`)
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	for _, key := range []string{"status", "state", "project"} {
		if _, present := raw[key]; present {
			t.Errorf("the answer carries %q: %s", key, rr.Body)
		}
	}
	for _, key := range []string{"projects", "relations"} {
		if list, ok := raw[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %v, want an empty list", key, raw[key])
		}
	}
}

// Source: docs/howto/plan-records.md, "Products": every project of a product must be a registered project.
func TestProductRefusesUnregisteredAndHeldProjects(t *testing.T) {
	rig := startedProductServer(t)
	rig.product(t, rig.send(http.MethodPost, "/api/products", `{"title":"first","projects":["hacs"]}`))
	for _, c := range []struct {
		name, path, body string
		status           int
		text             string
	}{
		{"unregistered project", "/api/products", `{"title":"second","projects":["nowhere"]}`, http.StatusBadRequest, `"nowhere" is not a registered project`},
		{"project held elsewhere", "/api/products", `{"title":"second","projects":["hacs"]}`, http.StatusConflict, `project "hacs" already belongs to product "first"`},
		{"same title", "/api/products", `{"title":"First"}`, http.StatusConflict, `a product titled "First" already exists`},
		{"no title", "/api/products", `{}`, http.StatusBadRequest, `"title" is required`},
		{"unknown product", "/api/products/update", `{"ref":"ghost","goal":"x"}`, http.StatusNotFound, "no product"},
		{"update names no product", "/api/products/update", `{"goal":"x"}`, http.StatusBadRequest, `"ref" is required`},
		{"archive of an unknown product", "/api/products/archive", `{"ref":"ghost"}`, http.StatusNotFound, "no product"},
		{"relation kind the store refuses", "/api/products/update", `{"ref":"first","relations":[{"from_project":"hacs","to_project":"datawatch","kind":"bogus"}]}`, http.StatusBadRequest, "relation kind must be"},
	} {
		rr := rig.send(http.MethodPost, c.path, c.body)
		if rr.Code != c.status || !strings.Contains(rr.Body.String(), c.text) {
			t.Errorf("%s: %d %q, want %d holding %q", c.name, rr.Code, rr.Body, c.status, c.text)
		}
	}
	if rr := rig.send(http.MethodGet, "/api/products/get?ref=ghost", ""); rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), "no product") {
		t.Errorf("get of an unknown product = %d %s, want 404", rr.Code, rr.Body)
	}
	if n := len(rig.store.ListProducts(planrecords.ArchiveScope{IncludeArchived: true})); n != 1 {
		t.Fatalf("a refused call stored a product: %d products", n)
	}
	rr := rig.send(http.MethodPost, "/api/products/update", `{"ref":"first","goal":"kept","projects":["nowhere"]}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update with an unregistered project = %d %s", rr.Code, rr.Body)
	}
	if got, _ := rig.store.GetProduct("first"); got.Goal != "" {
		t.Fatalf("a refused update stored the goal: %+v", got)
	}
}

// Source: docs/howto/plan-records.md, "Products": a project that was unregistered later stays in its product until the product's project list is edited.
func TestProductKeepsAProjectUnregisteredLater(t *testing.T) {
	rig := startedProductServer(t)
	rig.product(t, rig.send(http.MethodPost, "/api/products", `{"title":"first","projects":["hacs"]}`))
	delete(rig.cfg.Projects, "hacs")
	kept := rig.product(t, rig.send(http.MethodPost, "/api/products/update", `{"ref":"first","goal":"x","projects":["hacs"]}`))
	if len(kept.Projects) != 1 || kept.Projects[0] != "hacs" {
		t.Fatalf("update kept projects %v, want [hacs]", kept.Projects)
	}
	rr := rig.send(http.MethodPost, "/api/products/update", `{"ref":"first","projects":["hacs","nowhere"]}`)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"nowhere" is not a registered project`) {
		t.Fatalf("update with an unregistered project = %d %s", rr.Code, rr.Body)
	}
}

// Source: operation definition design (piece 58): the capability check sits in front of the handler, reads need autonomous:read and changes autonomous:write.
func TestProductRoutesNeedTheAutonomousCapabilities(t *testing.T) {
	rig := startedProductServer(t)
	rig.product(t, rig.send(http.MethodPost, "/api/products", `{"title":"first"}`))
	read := []string{federation.CapAutonomousRead}
	if rr := rig.send(http.MethodGet, "/api/products", "", read...); rr.Code != http.StatusOK {
		t.Errorf("list with autonomous:read = %d %s", rr.Code, rr.Body)
	}
	if rr := rig.send(http.MethodGet, "/api/products/get?ref=first", "", read...); rr.Code != http.StatusOK {
		t.Errorf("get with autonomous:read = %d %s", rr.Code, rr.Body)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/products", `{"title":"second"}`},
		{"/api/products/update", `{"ref":"first","goal":"x"}`},
		{"/api/products/archive", `{"ref":"first"}`},
	} {
		if rr := rig.send(http.MethodPost, c.path, c.body, read...); rr.Code != http.StatusForbidden {
			t.Errorf("POST %s with autonomous:read = %d %s, want 403", c.path, rr.Code, rr.Body)
		}
	}
	if rr := rig.send(http.MethodGet, "/api/products", "", federation.CapPauseRead); rr.Code != http.StatusForbidden {
		t.Errorf("list with no autonomous capability = %d, want 403", rr.Code)
	}
	if got, _ := rig.store.GetProduct("first"); got.Goal != "" || got.Archived {
		t.Fatalf("a refused call changed the product: %+v", got)
	}
}

// Source: docs/howto/plan-records.md, "Products": a change is recorded under the observed caller, never the name the body gave.
func TestProductChangeIsRecordedUnderTheObservedCaller(t *testing.T) {
	rig := startedProductServer(t)
	rig.product(t, rig.send(http.MethodPost, "/api/products", `{"title":"first","actor":"someone-else"}`))
	rig.product(t, rig.send(http.MethodPost, "/api/products/update", `{"ref":"first","goal":"x"}`))
	rig.product(t, rig.send(http.MethodPost, "/api/products/archive", `{"ref":"first"}`))
	rig.mu.Lock()
	defer rig.mu.Unlock()
	want := []string{"admin-token", "admin-token", "admin-token"}
	if !slices.Equal(rig.actors, want) {
		t.Fatalf("recorded actors = %v, want %v", rig.actors, want)
	}
}

// Source: operation definition design (piece 58): a route with no store behind it answers that it is unavailable.
func TestProductRoutesAnswerUnavailableWithoutAStore(t *testing.T) {
	cfg := &config.Config{}
	h := New(&cfg.Server, cfg, "", t.TempDir(), nil, "test", nil)
	ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.SetPause(ps)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/products"}, {http.MethodGet, "/api/products/get?ref=" + url.QueryEscape("x")},
	} {
		rr := httptest.NewRecorder()
		h.Handler().ServeHTTP(rr, httptest.NewRequest(c.method, c.path, nil))
		if rr.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s = %d %s, want 503", c.method, c.path, rr.Code, rr.Body)
		}
	}
}
