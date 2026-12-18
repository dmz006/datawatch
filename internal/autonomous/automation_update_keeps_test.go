package autonomous

import (
	"reflect"
	"testing"
)

// Source: docs/howto/automation-chains.md, "every other setting stays as it is".

type keptSettings struct {
	Description, ProjectDir, Backend, Model string
	Effort                                  Effort
	PlanningBackend, PlanningModel          string
	VerificationBackend, VerificationModel  string
	VerificationEffort                      Effort
	BudgetPolicy                            *BudgetPolicy
}

func keptSettingsOf(a *Automation) keptSettings {
	return keptSettings{
		Description: a.Description, ProjectDir: a.ProjectDir, Backend: a.Backend, Model: a.Model, Effort: a.Effort,
		PlanningBackend: a.PlanningBackend, PlanningModel: a.PlanningModel,
		VerificationBackend: a.VerificationBackend, VerificationModel: a.VerificationModel,
		VerificationEffort: a.VerificationEffort, BudgetPolicy: a.BudgetPolicy,
	}
}

func newFullAutomation(t *testing.T) (*Manager, *Automation) {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := makeAutomationMemberPRDs(t, m, 1)[0]
	a, err := m.CreateAutomation(AutomationInput{
		Name: "full", Description: "d", Members: []AutomationMember{{PRDID: p.ID}},
		BudgetPolicy: &BudgetPolicy{CeilingType: "dollar", CeilingValue: 5, Window: "week", Pacing: "even", OnBreach: "block"},
		ProjectDir:   "/p", Backend: "claude-code", Model: "sonnet", Effort: Effort("high"),
		PlanningBackend: "ollama", PlanningModel: "llama3",
		VerificationBackend: "claude-code", VerificationModel: "haiku", VerificationEffort: Effort("low"),
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	return m, a
}

func TestAutomationUpdateKeepsFieldsNotGiven(t *testing.T) {
	m, a := newFullAutomation(t)
	want := keptSettingsOf(a)
	goal := "ship the report"
	upd, err := m.UpdateAutomation(a.ID, a.Version, AutomationInput{Goal: &goal}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if upd.Goal != goal {
		t.Errorf("goal = %q, want %q", upd.Goal, goal)
	}
	if got := keptSettingsOf(upd); !reflect.DeepEqual(got, want) {
		t.Errorf("a goal-only update changed the settings:\n got %+v\nwant %+v", got, want)
	}
}

func TestAutomationUpdateKeepsAllButTheNamedClear(t *testing.T) {
	for name, clear := range map[string]func(*keptSettings){
		"description":          func(k *keptSettings) { k.Description = "" },
		"project_dir":          func(k *keptSettings) { k.ProjectDir = "" },
		"backend":              func(k *keptSettings) { k.Backend = "" },
		"model":                func(k *keptSettings) { k.Model = "" },
		"effort":               func(k *keptSettings) { k.Effort = "" },
		"planning_backend":     func(k *keptSettings) { k.PlanningBackend = "" },
		"planning_model":       func(k *keptSettings) { k.PlanningModel = "" },
		"verification_backend": func(k *keptSettings) { k.VerificationBackend = "" },
		"verification_model":   func(k *keptSettings) { k.VerificationModel = "" },
		"verification_effort":  func(k *keptSettings) { k.VerificationEffort = "" },
		"budget_policy":        func(k *keptSettings) { k.BudgetPolicy = nil },
	} {
		t.Run(name, func(t *testing.T) {
			m, a := newFullAutomation(t)
			want := keptSettingsOf(a)
			clear(&want)
			upd, err := m.UpdateAutomation(a.ID, a.Version, AutomationInput{Clear: []string{name}}, "operator")
			if err != nil {
				t.Fatal(err)
			}
			if got := keptSettingsOf(upd); !reflect.DeepEqual(got, want) {
				t.Errorf("clearing %s:\n got %+v\nwant %+v", name, got, want)
			}
		})
	}
}

// Source: docs/howto/automation-chains.md, an update changes the fields it is given.
func TestAutomationUpdateAppliesGivenValues(t *testing.T) {
	m, a := newFullAutomation(t)
	want := keptSettingsOf(a)
	want.Description, want.Backend = "new", "ollama"
	want.BudgetPolicy = &BudgetPolicy{CeilingType: "dollar", CeilingValue: 9, Window: "week", Pacing: "even", OnBreach: "block"}
	upd, err := m.UpdateAutomation(a.ID, a.Version, AutomationInput{
		Description: "new", Backend: "ollama", BudgetPolicy: want.BudgetPolicy,
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if got := keptSettingsOf(upd); !reflect.DeepEqual(got, want) {
		t.Errorf("given values not applied:\n got %+v\nwant %+v", got, want)
	}
}
