package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Source: operator decision 2026-12-13 removing the cache sweep setting; autonomous_config_set no longer takes it.
// Stand-in: a recording HTTP server for the daemon; TestRemovedCacheSweepSettingOnTheRoutes runs the real handler, no run against a real daemon yet.
func TestRemovedCacheSweepToolArgument(t *testing.T) {
	s, rec := activateServer(t, http.StatusOK, `{}`)
	if strings.Contains(configSetArgNames(), "automation_cleanup_shared_cache_sweep") {
		t.Error("autonomous_config_set still declares automation_cleanup_shared_cache_sweep")
	}
	if _, err := s.handleAutonomousConfigSet(context.Background(), callReq(map[string]any{
		"automation_cleanup_shared_cache_sweep": true,
		"automation_cleanup_mode":               "report",
	})); err != nil {
		t.Fatalf("config set: %v", err)
	}
	auto, _ := rec.body["automation"].(map[string]any)
	if auto["cleanup_mode"] != "report" {
		t.Fatalf("automation = %v, want the other argument forwarded", rec.body["automation"])
	}
	if _, ok := auto["cleanup_shared_cache_sweep"]; ok {
		t.Errorf("automation = %v, want nothing sent for the removed argument", auto)
	}
}
