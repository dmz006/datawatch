package mcp

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

const proxyTableChild = "PROXY_TABLE_CHILD"

// Source: settings table design, task 12b: the tool and the command read the table with today's names.
func TestProxyToolAndCommandUseTheTableKeys(t *testing.T) {
	// A declaration cannot be removed and the other tests expect the real table, so add the probe in a child.
	if os.Getenv(proxyTableChild) == "" {
		checkProxyCommandSource(t)
		checkProxyToolParameters(t, "circuit_breaker_reset", "circuit_breaker_threshold", "enabled",
			"health_interval", "offline_queue_size", "request_timeout")
		child := exec.Command(os.Args[0], "-test.run=^TestProxyToolAndCommandUseTheTableKeys$")
		child.Env = append(os.Environ(), proxyTableChild+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	checkProxyToolFollowsTheTable(t)
}

func checkProxyToolParameters(t *testing.T, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys((&Server{}).toolProxyConfigSet().InputSchema.Properties))
	if !slices.Equal(got, want) {
		t.Errorf("proxy_config_set parameters = %v, want %v", got, want)
	}
}

func checkProxyToolFollowsTheTable(t *testing.T) {
	(&Server{}).toolProxyConfigSet()
	if err := settings.Declare(settings.Setting{
		Key: "proxy.table_only_probe", Type: settings.Type{Kind: settings.Int}, Default: 7,
		Levels: []settings.Level{settings.LevelAll}, Description: "Probe",
		Field: func(c *config.Config) any { return &c.Proxy.HealthInterval },
	}); err != nil {
		t.Fatal(err)
	}
	checkProxyToolParameters(t, "circuit_breaker_reset", "circuit_breaker_threshold", "enabled",
		"health_interval", "offline_queue_size", "request_timeout", "table_only_probe")

	var sent map[string]any
	daemon := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
	}))
	defer daemon.Close()
	s := &Server{webPort: bl427Port(t, daemon), cfg: &config.MCPConfig{AllowSelfConfig: config.BoolPtr(true)}}
	req := mcpsdk.CallToolRequest{}
	req.Params.Arguments = map[string]any{"enabled": false, "request_timeout": 12.0, "table_only_probe": 9.0}
	if _, err := s.handleProxyConfigSet(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"proxy.enabled": false, "proxy.request_timeout": 12.0, "proxy.table_only_probe": 9.0}
	if !maps.Equal(sent, want) {
		t.Errorf("proxy_config_set sent %v, want %v", sent, want)
	}
}

// The command is in package main, which no other package can call, so its source is read.
func checkProxyCommandSource(t *testing.T) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../../cmd/datawatch/cli_bl220.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	readsTable, found := false, false
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "newProxyConfigSetCmd" {
			continue
		}
		found = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				readsTable = readsTable || x.Sel.Name == "ProxySettings"
			case *ast.BasicLit:
				if text, err := strconv.Unquote(x.Value); err == nil && strings.HasPrefix(text, "proxy.") && text != "proxy." {
					t.Errorf("proxy config-set writes the key %q by hand", text)
				}
			}
			return true
		})
	}
	if !found || !readsTable {
		t.Errorf("newProxyConfigSetCmd found=%v, reads the table=%v, want both", found, readsTable)
	}
}
