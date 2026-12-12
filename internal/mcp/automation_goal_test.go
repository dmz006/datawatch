package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// docs/mcp.md: automation_create and automation_update take goal; the REST server is a stand-in
// here, and the release smoke run covers the stored goal.
func TestAutomationGoalMCP(t *testing.T) {
	var got map[string]any
	s := capacityTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = nil
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		_, _ = w.Write([]byte(`{"id":"a1"}`))
	})
	for _, tool := range []struct {
		name  string
		props map[string]any
	}{
		{"automation_create", s.toolAutomationCreate().InputSchema.Properties},
		{"automation_update", s.toolAutomationUpdate().InputSchema.Properties},
	} {
		if _, ok := tool.props["goal"]; !ok {
			t.Errorf("%s has no goal argument", tool.name)
		}
	}
	if _, err := s.handleAutomationCreate(context.Background(), callReq(map[string]any{"name": "arc", "goal": "ship it"})); err != nil {
		t.Fatal(err)
	}
	if got["goal"] != "ship it" {
		t.Fatalf("goal not forwarded on create: %v", got)
	}
	if _, err := s.handleAutomationUpdate(context.Background(), callReq(map[string]any{"id": "a1", "name": "arc"})); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["goal"]; ok {
		t.Fatalf("omitted goal must not be sent: %v", got)
	}
	if _, err := s.handleAutomationUpdate(context.Background(), callReq(map[string]any{"id": "a1", "goal": "new goal"})); err != nil {
		t.Fatal(err)
	}
	if got["goal"] != "new goal" {
		t.Fatalf("goal not forwarded on update: %v", got)
	}
	if _, err := s.handleAutomationUpdate(context.Background(), callReq(map[string]any{"id": "a1", "goal": ""})); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["goal"]; ok {
		t.Fatalf("empty goal must not be sent: %v", got)
	}
}
