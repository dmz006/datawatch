package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mcp"
	"github.com/dmz006/datawatch/internal/settings"
)

const proxyCommandChild = "PROXY_COMMAND_CHILD"

// Source: settings table design, task 12b: config-set and the generated config file read the table.
func TestProxyCommandAndConfigFileReadTheTable(t *testing.T) {
	// A declaration cannot be removed and the other tests expect the real table, so add the probe in a child.
	if os.Getenv(proxyCommandChild) == "" {
		child := exec.Command(os.Args[0], "-test.run=^TestProxyCommandAndConfigFileReadTheTable$")
		child.Env = append(os.Environ(), proxyCommandChild+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	mcp.ProxySettings()
	if err := settings.Declare(settings.Setting{
		Key: "proxy.table_only_probe", Type: settings.Type{Kind: settings.Int}, Default: 7,
		Levels: []settings.Level{settings.LevelAll}, Description: "Probe",
		Field: func(c *config.Config) any { return &c.Proxy.HealthInterval },
	}); err != nil {
		t.Fatal(err)
	}

	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	serverURL = srv.URL
	cmd := newProxyConfigSetCmd()
	cmd.SetArgs([]string{"--enabled=false", "--request-timeout", "12", "--table-only-probe", "9"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"proxy.enabled": false, "proxy.request_timeout": 12.0, "proxy.table_only_probe": 9.0}
	if !maps.Equal(sent, want) {
		t.Errorf("config-set sent %v, want %v", sent, want)
	}

	cfg := config.DefaultConfig()
	cfg.Proxy.RequestTimeout = 12
	out := config.GenerateAnnotatedConfig(cfg)
	for _, line := range []string{"# Seconds per remote request (default 10)\n  request_timeout: 12\n", "# Probe (default 7)\n  table_only_probe: "} {
		if !strings.Contains(out, line) {
			t.Errorf("generated config lacks %q", line)
		}
	}
}
