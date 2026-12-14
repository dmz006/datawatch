package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Source: operator decision 2026-12-13 removing the cache sweep setting; a write naming it is an unknown setting.
func TestRemovedCacheSweepSettingOnTheRoutes(t *testing.T) {
	const key = "autonomous.automation.cleanup_shared_cache_sweep"
	s, mgr, _ := newMaxConcurrentTasksServer(t)
	automation := func() string { return string(getAutonomousConfigMap(t, s)["automation"]) }
	read := func() string {
		t.Helper()
		rr := httptest.NewRecorder()
		s.handleAutonomousConfig(rr, httptest.NewRequest(http.MethodGet, "/api/autonomous/config", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/autonomous/config: %d %s", rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}
	for _, got := range []struct{ route, body, control string }{
		{"/api/config", automation(), "disk_alert_percent"},
		{"/api/autonomous/config", read(), "idle_alert_minutes"},
	} {
		if !strings.Contains(got.body, got.control) || strings.Contains(got.body, "cleanup_shared_cache_sweep") {
			t.Errorf("GET %s = %s, want the automation settings without the removed key", got.route, got.body)
		}
	}

	b, err := json.Marshal(map[string]any{key: true, "autonomous.automation.cleanup_mode": "report"})
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	s.handlePutConfig(rr, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(b)))
	var resp struct {
		Unknown []string `json:"unknown_keys"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, rr.Body.String())
	}
	if rr.Code != http.StatusBadRequest || !slices.Equal(resp.Unknown, []string{key}) {
		t.Errorf("PUT /api/config = %d %s, want 400 naming %s as unknown", rr.Code, rr.Body.String(), key)
	}
	if mgr.Config().Automation.CleanupMode != "report" {
		t.Errorf("cleanup_mode = %q, want the other key of the request stored", mgr.Config().Automation.CleanupMode)
	}

	putJSON(t, s.handleAutonomousConfig, "/api/autonomous/config", map[string]any{
		"enabled":    mgr.Config().Enabled,
		"automation": map[string]any{"cleanup_shared_cache_sweep": true},
	})
	if body := read(); strings.Contains(body, "cleanup_shared_cache_sweep") {
		t.Errorf("PUT /api/autonomous/config stored the removed key: %s", body)
	}
}
