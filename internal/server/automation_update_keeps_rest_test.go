package server

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Source: docs/api/openapi.yaml, PUT /api/automations/{id}: "Changes only the keys sent".

type restSettings struct {
	Goal, Description, ProjectDir, Backend, Model string
	Effort                                        autonomous.Effort
	PlanningBackend, PlanningModel                string
	VerificationBackend, VerificationModel        string
	VerificationEffort                            autonomous.Effort
	BudgetPolicy                                  *autonomous.BudgetPolicy
}

func restSettingsOf(t *testing.T, mgr *autonomous.Manager, id string) restSettings {
	t.Helper()
	a, ok := mgr.GetAutomation(id)
	if !ok {
		t.Fatalf("automation %s not found", id)
	}
	return restSettings{
		Goal: a.Goal, Description: a.Description, ProjectDir: a.ProjectDir, Backend: a.Backend, Model: a.Model, Effort: a.Effort,
		PlanningBackend: a.PlanningBackend, PlanningModel: a.PlanningModel,
		VerificationBackend: a.VerificationBackend, VerificationModel: a.VerificationModel,
		VerificationEffort: a.VerificationEffort, BudgetPolicy: a.BudgetPolicy,
	}
}

func newFullRESTAutomation(t *testing.T) (*Server, *autonomous.Manager, string) {
	t.Helper()
	s, mgr := newAutomationRESTServer(t, t.TempDir())
	a, err := mgr.CreateAutomation(autonomous.AutomationInput{
		Name: "full", Description: "d", Members: []autonomous.AutomationMember{{PRDID: makeMemberPRD(t, mgr)}},
		BudgetPolicy: &autonomous.BudgetPolicy{CeilingType: "dollar", CeilingValue: 5, Window: "week", Pacing: "even", OnBreach: "block"},
		ProjectDir:   "/p", Backend: "claude-code", Model: "sonnet", Effort: autonomous.Effort("high"),
		PlanningBackend: "ollama", PlanningModel: "llama3",
		VerificationBackend: "claude-code", VerificationModel: "haiku", VerificationEffort: autonomous.Effort("low"),
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	return s, mgr, a.ID
}

// Source: internal/server/autonomous.go handleAutomations PUT: a body that does not decode is a 400.
func TestAutomationUpdateRefusesNonObjectBody(t *testing.T) {
	for name, body := range map[string]any{"array": []int{1}, "string": "x"} {
		t.Run(name, func(t *testing.T) {
			s, mgr, id := newFullRESTAutomation(t)
			want := restSettingsOf(t, mgr, id)
			doAutomation(t, s, http.MethodPut, "/api/automations/"+id, body, http.StatusBadRequest)
			if got := restSettingsOf(t, mgr, id); !reflect.DeepEqual(got, want) {
				t.Errorf("refused PUT changed the settings:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestAutomationUpdateKeepsOverREST(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  map[string]any
		clear func(*restSettings)
	}{
		{"goal only", map[string]any{"goal": "ship"}, func(r *restSettings) { r.Goal = "ship" }},
		{"description given", map[string]any{"description": "new"}, func(r *restSettings) { r.Description = "new" }},
		{"null string keeps", map[string]any{"backend": nil}, func(*restSettings) {}},
		{"backend and budget", map[string]any{"backend": "", "budget_policy": nil},
			func(r *restSettings) { r.Backend, r.BudgetPolicy = "", nil }},
		{"budget given", map[string]any{"budget_policy": map[string]any{"ceiling_type": "dollar", "ceiling_value": 9, "window": "day", "pacing": "none", "on_breach": "block"}},
			func(r *restSettings) {
				r.BudgetPolicy = &autonomous.BudgetPolicy{CeilingType: "dollar", CeilingValue: 9, Window: "day", Pacing: "none", OnBreach: "block"}
			}},
		{"description", map[string]any{"description": ""}, func(r *restSettings) { r.Description = "" }},
		{"project_dir", map[string]any{"project_dir": ""}, func(r *restSettings) { r.ProjectDir = "" }},
		{"model", map[string]any{"model": ""}, func(r *restSettings) { r.Model = "" }},
		{"effort", map[string]any{"effort": ""}, func(r *restSettings) { r.Effort = "" }},
		{"verification_backend", map[string]any{"verification_backend": ""}, func(r *restSettings) { r.VerificationBackend = "" }},
		{"verification_model", map[string]any{"verification_model": ""}, func(r *restSettings) { r.VerificationModel = "" }},
		{"verification_effort", map[string]any{"verification_effort": ""}, func(r *restSettings) { r.VerificationEffort = "" }},
		{"key in another case", map[string]any{"Backend": ""}, func(r *restSettings) { r.Backend = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, mgr, id := newFullRESTAutomation(t)
			want := restSettingsOf(t, mgr, id)
			tc.clear(&want)
			tc.body["actor"] = "operator"
			doAutomation(t, s, http.MethodPut, "/api/automations/"+id, tc.body, http.StatusOK)
			if got := restSettingsOf(t, mgr, id); !reflect.DeepEqual(got, want) {
				t.Errorf("PUT %v:\n got %+v\nwant %+v", tc.body, got, want)
			}
		})
	}
}
