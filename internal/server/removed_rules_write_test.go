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

// Source: operator decision 2026-12-13 removing rtk.write_rules_files; a write naming it is an unknown setting.
func TestRemovedRulesWriteSettingOnTheRoutes(t *testing.T) {
	const key = "rtk.write_rules_files"
	s, _, _ := newMaxConcurrentTasksServer(t)
	rr := httptest.NewRecorder()
	s.handleGetConfig(rr, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	var got struct {
		RTK map[string]any `json:"rtk"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got.RTK["show_savings"]; !ok {
		t.Fatalf("GET /api/config rtk block = %v, want its settings", got.RTK)
	}
	if _, ok := got.RTK["write_rules_files"]; ok {
		t.Error("GET /api/config still shows rtk.write_rules_files")
	}

	was := s.cfg.RTK.ShowSavings
	b, err := json.Marshal(map[string]any{key: true, "rtk.show_savings": !was})
	if err != nil {
		t.Fatal(err)
	}
	put := httptest.NewRecorder()
	s.handlePutConfig(put, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(b)))
	var resp struct {
		Unknown []string `json:"unknown_keys"`
	}
	if err := json.Unmarshal(put.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, put.Body.String())
	}
	if put.Code != http.StatusBadRequest || !slices.Equal(resp.Unknown, []string{key}) || !strings.Contains(put.Body.String(), "no such setting") {
		t.Errorf("PUT /api/config = %d %s, want 400 naming %s as unknown", put.Code, put.Body.String(), key)
	}
	if s.cfg.RTK.ShowSavings == was {
		t.Error("the other key of the request was not stored")
	}
}
