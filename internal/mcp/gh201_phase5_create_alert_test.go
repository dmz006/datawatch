// GH#201 Phase 5 — create_alert MCP tool.

package mcp

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

func gh201Phase5MCPServer(t *testing.T) *Server {
	t.Helper()
	store, err := alerts.NewStore(t.TempDir() + "/alerts.json")
	if err != nil {
		t.Fatal(err)
	}
	return &Server{alertStore: store}
}

func TestGH201Phase5_ToolCreateAlert_Name(t *testing.T) {
	s := &Server{}
	if got := s.toolCreateAlert().Name; got != "create_alert" {
		t.Errorf("tool name = %q, want create_alert", got)
	}
}

func TestGH201Phase5_HandleCreateAlert_DefaultsToInfo(t *testing.T) {
	s := gh201Phase5MCPServer(t)
	res, err := s.handleCreateAlert(context.Background(), call(map[string]any{"title": "disk space low"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := resultText(t, res, nil)
	if !strings.Contains(text, "created") {
		t.Errorf("result = %q, want it to confirm creation", text)
	}
	all := s.alertStore.List()
	if len(all) != 1 {
		t.Fatalf("expected 1 alert in the store, got %d", len(all))
	}
	if all[0].Level != alerts.LevelInfo {
		t.Errorf("level = %q, want info (default)", all[0].Level)
	}
	if all[0].Code != "external" || !reflect.DeepEqual(all[0].Args, []string{"disk space low", ""}) {
		t.Errorf("code %q args %v, want external with the title and an empty body", all[0].Code, all[0].Args)
	}
}

func TestGH201Phase5_HandleCreateAlert_RequiresTitle(t *testing.T) {
	s := gh201Phase5MCPServer(t)
	res, err := s.handleCreateAlert(context.Background(), call(map[string]any{}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := resultText(t, res, nil)
	if !strings.Contains(strings.ToLower(text), "title required") {
		t.Errorf("result = %q, want a title-required error", text)
	}
}

func TestGH201Phase5_HandleCreateAlert_RejectsUnknownLevel(t *testing.T) {
	s := gh201Phase5MCPServer(t)
	res, err := s.handleCreateAlert(context.Background(), call(map[string]any{"title": "x", "level": "critical"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := resultText(t, res, nil)
	if !strings.Contains(strings.ToLower(text), "error") {
		t.Errorf("result = %q, want an error for an unrecognized level", text)
	}
	if len(s.alertStore.List()) != 0 {
		t.Error("an invalid level must not create an alert")
	}
}

func TestGH201Phase5_HandleCreateAlert_NoStoreConfigured(t *testing.T) {
	s := &Server{}
	res, err := s.handleCreateAlert(context.Background(), call(map[string]any{"title": "x"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := resultText(t, res, nil)
	if !strings.Contains(strings.ToLower(text), "not available") {
		t.Errorf("result = %q, want a not-available message", text)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestHandleCreateAlert_StoresTheExternalCodeWithTheCallersTitleAndBody(t *testing.T) {
	s := gh201Phase5MCPServer(t)
	res, err := s.handleCreateAlert(context.Background(), call(map[string]any{"title": "Disk full", "body": "on /data", "level": "warn"}))
	if err != nil {
		t.Fatal(err)
	}
	all := s.alertStore.List()
	if len(all) != 1 {
		t.Fatalf("stored %d alerts", len(all))
	}
	a := all[0]
	if a.Code != "external" || len(a.Args) != 2 || a.Args[0] != "Disk full" || a.Args[1] != "on /data" || a.Level != alerts.LevelWarn || a.Source != "system" {
		t.Errorf("stored alert = %+v", a)
	}
	if got, want := resultText(t, res, nil), "Alert "+a.ID+" created."; got != want {
		t.Errorf("answer = %q, want %q", got, want)
	}
}
