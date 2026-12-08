package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Source: docs/howto/scan-fix-loop.md, the scan settings: a value written through PUT /api/config is in force at once.
func TestConfigWriteTurnsScanSettingsOffAtOnce(t *testing.T) {
	s, mgr := newAutomationRESTServer(t, t.TempDir())
	s.cfgPath = filepath.Join(t.TempDir(), "config.yaml")
	put := func(body string) {
		t.Helper()
		rr := httptest.NewRecorder()
		s.handlePutConfig(rr, httptest.NewRequest(http.MethodPut, "/api/config", strings.NewReader(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", body, rr.Code, rr.Body.String())
		}
	}
	put(`{"autonomous.scan.enabled":true,"autonomous.scan.fix_loop_enabled":true,"autonomous.scan.max_findings":7}`)
	if got := mgr.Config().Scan; !got.Enabled || !got.FixLoopEnabled || got.MaxFindings != 7 {
		t.Fatalf("setup: live scan = %+v", got)
	}
	put(`{"autonomous.scan.enabled":false,"autonomous.scan.fix_loop_enabled":false,"autonomous.scan.max_findings":0}`)
	if got := mgr.Config().Scan; got.Enabled || got.FixLoopEnabled || got.MaxFindings != 0 {
		t.Fatalf("live scan after writing false and 0 = %+v", got)
	}
}
