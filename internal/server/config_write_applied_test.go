// A settings write either takes effect and persists, or is refused with an
// error that names the key (feature 16-F001; design piece 59, one settings
// table). The fault: autonomous.scan.rules_grader_enabled was dropped by
// applyConfigPatch and still listed as applied.

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func putConfigDecoded(t *testing.T, s *Server, body map[string]any) (int, map[string]json.RawMessage) {
	t.Helper()
	b, _ := json.Marshal(body)
	rr := httptest.NewRecorder()
	s.handlePutConfig(rr, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(b)))
	var resp map[string]json.RawMessage
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("PUT %s: reply is not JSON (%d): %s", b, rr.Code, rr.Body.String())
	}
	return rr.Code, resp
}

func appliedKeys(t *testing.T, resp map[string]json.RawMessage) []string {
	t.Helper()
	var applied []string
	if raw, ok := resp["applied"]; ok {
		if err := json.Unmarshal(raw, &applied); err != nil {
			t.Fatalf("decode applied %s: %v", raw, err)
		}
	}
	return applied
}

func TestConfigPut_AcceptedKeyTakesEffectAndPersists(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	s := &Server{cfg: config.DefaultConfig(), cfgPath: cfgPath}
	const key = "autonomous.scan.rules_grader_enabled"

	code, resp := putConfigDecoded(t, s, map[string]any{key: true})
	if code != http.StatusOK {
		t.Fatalf("PUT %s: status %d, want 200: %v", key, code, resp)
	}
	if !s.cfg.Autonomous.Scan.RulesGraderEnabled {
		t.Fatalf("PUT %s answered 200 but the in-memory config still reads false", key)
	}
	if !slices.Contains(appliedKeys(t, resp), key) {
		t.Fatalf("applied = %v, want it to name %s", appliedKeys(t, resp), key)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.yaml: %v", err)
	}
	if !strings.Contains(string(raw), "rules_grader_enabled: true") {
		t.Fatalf("config.yaml does not hold the write:\n%s", raw)
	}
}

func TestConfigPut_UnknownKeyIsNamedNotApplied(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	s := &Server{cfg: config.DefaultConfig(), cfgPath: cfgPath}
	const known, unknown = "autonomous.scan.rules_grader_enabled", "autonomous.scan.no_such_setting"

	code, resp := putConfigDecoded(t, s, map[string]any{unknown: true})
	if code != http.StatusBadRequest {
		t.Fatalf("PUT of an unknown key: status %d, want 400: %v", code, resp)
	}
	if !strings.Contains(string(resp["error"]), unknown) {
		t.Fatalf("the error does not name %s: %s", unknown, resp["error"])
	}
	if slices.Contains(appliedKeys(t, resp), unknown) {
		t.Fatalf("applied lists the dropped key %s", unknown)
	}

	// A known key in the same request is still stored, and only it is applied.
	code, resp = putConfigDecoded(t, s, map[string]any{known: true, unknown: true})
	if code != http.StatusBadRequest || !strings.Contains(string(resp["error"]), unknown) {
		t.Fatalf("mixed PUT: status %d, error %s", code, resp["error"])
	}
	if applied := appliedKeys(t, resp); !slices.Equal(applied, []string{known}) {
		t.Fatalf("applied = %v, want only %s", applied, known)
	}
	if !s.cfg.Autonomous.Scan.RulesGraderEnabled {
		t.Fatalf("the known key of a mixed PUT was not stored")
	}
}
