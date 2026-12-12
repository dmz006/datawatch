package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"testing"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

const proxyTableChild = "PROXY_TABLE_CHILD"

// Source: settings table design, task 12b: the tool reads the table with today's names.
func TestProxyToolAndCommandUseTheTableKeys(t *testing.T) {
	// A declaration cannot be removed and the other tests expect the real table, so add the probe in a child.
	if os.Getenv(proxyTableChild) == "" {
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
