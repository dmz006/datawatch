package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mcp"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: docs/howto/mcp-tools.md, the live tool catalogue at /api/mcp/docs.
func TestMCPDocsRouteListsEveryRegisteredTool(t *testing.T) {
	dir := t.TempDir()
	mgr, err := session.NewManager("testhost", dir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	mgr.AllowProjectRoot(os.TempDir())
	mgr.WithFakeTmux()
	t.Cleanup(mgr.WaitBackground)
	t.Cleanup(func() { _ = mgr.Close() })
	m := mcp.New("testhost", mgr, &config.MCPConfig{Enabled: true}, dir, mcp.Options{Version: "test"})
	web := server.New(&config.ServerConfig{}, &config.Config{}, "", dir, mgr, "testhost", nil)
	web.SetMCPDocsFunc(func() interface{} {
		raw, err := json.Marshal(m.ToolDocs())
		if err != nil {
			t.Fatal(err)
		}
		var out []interface{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	})
	golden, err := os.ReadFile("../mcp/testdata/registered_tool_names.golden")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(golden))

	get := func(accept string) string {
		req := httptest.NewRequest(http.MethodGet, "/api/mcp/docs", nil)
		req.Header.Set("Accept", accept)
		rr := httptest.NewRecorder()
		web.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}

	var served []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(get("application/json")), &served); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, d := range served {
		listed[d.Name] = true
	}
	for _, name := range names {
		if !listed[name] {
			t.Errorf("%s is missing from the served catalogue", name)
		}
	}

	page := get("text/html")
	if want := fmt.Sprintf("<p>%d tools available", len(names)); !strings.Contains(page, want) {
		t.Errorf("page does not say %q", want)
	}
	if got := strings.Count(page, `class="tool-name"`); got != len(names) {
		t.Errorf("page shows %d entries, %d tools are registered", got, len(names))
	}
}
