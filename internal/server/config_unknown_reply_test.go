package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// docs/api/openapi.yaml, PUT /api/config: a 400 for an unknown key does not claim a skipped key was stored.
func TestConfigPut_UnknownKeyReplyNamesSkippedKeys(t *testing.T) {
	s := &Server{cfg: config.DefaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.yaml")}
	const unknown = "autonomous.scan.no_such_setting"

	code, resp := putConfigDecoded(t, s, map[string]any{unknown: true, "mcp.token": "x"})
	if code != http.StatusBadRequest || resp["skipped"] == nil {
		t.Fatalf("status %d, skipped %s", code, resp["skipped"])
	}
	if !strings.Contains(string(resp["error"]), "except those listed under skipped") {
		t.Fatalf("error claims every other key was stored: %s", resp["error"])
	}
	_, resp = putConfigDecoded(t, s, map[string]any{unknown: true})
	if strings.Contains(string(resp["error"]), "skipped") {
		t.Fatalf("nothing was skipped, error says: %s", resp["error"])
	}
}

// docs/api/openapi.yaml and docs/operations.md (a key that is not a setting), PUT /api/config: the two key groups that do not follow the unknown_keys rule.
func TestConfigPut_UnknownKeyGroupsAsDocumented(t *testing.T) {
	s := &Server{cfg: config.DefaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.yaml")}
	for _, key := range []string{"delivery.no_such_setting", "tracing.backends.no_such_setting"} {
		code, resp := putConfigDecoded(t, s, map[string]any{key: true})
		if code != http.StatusOK || !slices.Contains(appliedKeys(t, resp), key) {
			t.Fatalf("%s: status %d, applied %s", key, code, resp["applied"])
		}
	}
	for _, key := range []string{"projects_defaults.no_such_setting", "autonomous.tags.placement.no_such_setting", "autonomous.requirements.min_ollama.no_such_setting"} {
		b, _ := json.Marshal(map[string]any{key: true})
		rr := httptest.NewRecorder()
		s.handlePutConfig(rr, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(b)))
		if rr.Code != http.StatusBadRequest || json.Valid(rr.Body.Bytes()) {
			t.Fatalf("%s: status %d, body %s", key, rr.Code, rr.Body.String())
		}
	}
}
