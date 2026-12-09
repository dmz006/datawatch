package server

import (
	"net/http"
	"testing"
)

// Source: work controls design, goal field: an Automation's goal is set and read over /api/automations.
func TestAutomationGoalOverREST(t *testing.T) {
	s, mgr := newAutomationRESTServer(t, t.TempDir())
	members := memberWire(makeMemberPRD(t, mgr))
	doAutomation(t, s, http.MethodPost, "/api/automations", map[string]any{
		"name": "arc", "actor": "operator", "members": members, "goal": "ship the report",
	}, http.StatusCreated)
	list := mgr.ListAutomations()
	if len(list) != 1 || list[0].Goal != "ship the report" {
		t.Fatalf("create did not store the goal: %+v", list)
	}
	id := list[0].ID
	for _, step := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"omitted keeps", map[string]any{"name": "arc"}, "ship the report"},
		{"new value", map[string]any{"goal": "ship the summary"}, "ship the summary"},
		{"empty clears", map[string]any{"goal": ""}, ""},
	} {
		step.body["actor"] = "operator"
		doAutomation(t, s, http.MethodPut, "/api/automations/"+id, step.body, http.StatusOK)
		a, ok := mgr.GetAutomation(id)
		if !ok || a.Goal != step.want {
			t.Fatalf("%s: goal = %+v, want %q", step.name, a, step.want)
		}
	}
}
