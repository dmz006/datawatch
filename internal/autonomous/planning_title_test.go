package autonomous

// Planning and re-planning never replace a title a person typed (at creation
// or by editing it). A title planning named may be replaced on re-plan. The
// kind survives save and reload. Real manager over a temp store; no LLM.

import (
	"encoding/json"
	"testing"
)

func newPlanningTitleManager(t *testing.T) (*Manager, string, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, err := m.CreatePRD("spec", t.TempDir(), "", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	return m, dir, prd.ID
}

func planTitleStories() []Story {
	return []Story{{ID: "s1", Title: "Story", Tasks: []Task{{ID: "t1", Title: "Task"}}}}
}

// replan runs the shared planning tail with the given planner title, as a
// decompose or re-plan would.
func replan(t *testing.T, m *Manager, id, title string) {
	t.Helper()
	if err := m.Store().SetStories(id, planTitleStories()); err != nil {
		t.Fatalf("SetStories: %v", err)
	}
	prd, ok := m.Store().GetPRD(id)
	if !ok {
		t.Fatalf("PRD %s not found", id)
	}
	if _, err := m.finalizeDecomposedPlan(prd, id, "", "", "{}", title, planTitleStories(), nil, 0); err != nil {
		t.Fatalf("finalizeDecomposedPlan: %v", err)
	}
}

func storedTitle(t *testing.T, m *Manager, id string) string {
	t.Helper()
	prd, ok := m.Store().GetPRD(id)
	if !ok {
		t.Fatalf("PRD %s not found", id)
	}
	return prd.Title
}

func TestPlanningKeepsTypedTitle(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	if _, err := m.EditPRDFields(id, "Operator typed name", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields: %v", err)
	}
	replan(t, m, id, "Planner name")
	if got := storedTitle(t, m, id); got != "Operator typed name" {
		t.Errorf("title after planning = %q, want the typed title kept", got)
	}
}

func TestPlanningNamesUntitledAndRenamesPlanned(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	replan(t, m, id, "First plan name")
	if got := storedTitle(t, m, id); got != "First plan name" {
		t.Fatalf("untitled PRD after first plan = %q, want planner name", got)
	}
	replan(t, m, id, "Second plan name")
	if got := storedTitle(t, m, id); got != "Second plan name" {
		t.Errorf("planned title after re-plan = %q, want it replaced", got)
	}
}

func TestOldTitleWithoutKindIsReplannedAsToday(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	// A title set without any kind is what a record saved before the field
	// existed looks like: re-planning replaces it, as it always did.
	if _, err := m.Store().UpdatePRDFields(id, "Old record title", ""); err != nil {
		t.Fatalf("UpdatePRDFields: %v", err)
	}
	replan(t, m, id, "Re-planned name")
	if got := storedTitle(t, m, id); got != "Re-planned name" {
		t.Errorf("old-record title after re-plan = %q, want planner name", got)
	}
}

func TestEditedTitleKeptAcrossReplan(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	replan(t, m, id, "Planner A")
	if _, err := m.EditPRDFields(id, "Operator edit", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields: %v", err)
	}
	replan(t, m, id, "Planner B")
	if got := storedTitle(t, m, id); got != "Operator edit" {
		t.Errorf("edited title after re-plan = %q, want the edit kept", got)
	}
}

func TestTitleKindSurvivesReload(t *testing.T) {
	m, dir, id := newPlanningTitleManager(t)
	if _, err := m.EditPRDFields(id, "Typed kept", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields: %v", err)
	}
	m2, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	prd, ok := m2.Store().GetPRD(id)
	if !ok {
		t.Fatalf("PRD %s not found after reload", id)
	}
	if prd.Title != "Typed kept" {
		t.Errorf("title after reload = %q, want %q", prd.Title, "Typed kept")
	}
	b, err := json.Marshal(prd)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var kind map[string]any
	if err := json.Unmarshal(b, &kind); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if kind["title_kind"] != "typed" {
		t.Errorf("title_kind after reload = %v, want typed", kind["title_kind"])
	}
	replan(t, m2, id, "Planner after reload")
	if got := storedTitle(t, m2, id); got != "Typed kept" {
		t.Errorf("typed title after reload and re-plan = %q, want kept", got)
	}
}

// A title resent unchanged with a spec-only edit (the web Save sends both
// every time) must not mark a planned title as typed: a later re-plan may
// still rename it.
func TestResentPlannedTitleStaysReplannable(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	replan(t, m, id, "Planner A")
	if _, err := m.EditPRDFields(id, "Planner A", "reworded spec", "operator"); err != nil {
		t.Fatalf("EditPRDFields: %v", err)
	}
	replan(t, m, id, "Planner B")
	if got := storedTitle(t, m, id); got != "Planner B" {
		t.Errorf("title after resent-title edit and re-plan = %q, want planner name Planner B", got)
	}
}

// A title made only of spaces after a typed title must not stay typed: the
// Automaton is untitled again and planning can name it.
func TestBlankTitleAfterTypedLetsPlanningName(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	if _, err := m.EditPRDFields(id, "Operator typed name", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields typed: %v", err)
	}
	if _, err := m.EditPRDFields(id, "   ", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields blank: %v", err)
	}
	replan(t, m, id, "Planner name")
	if got := storedTitle(t, m, id); got != "Planner name" {
		t.Errorf("title after blank edit and re-plan = %q, want planner name", got)
	}
}

// A title datawatch writes itself (defect batch) is not marked typed, and a
// typed mark it replaces is cleared, so planning can name it.
func TestDatawatchTitleIsNotTyped(t *testing.T) {
	m, _, id := newPlanningTitleManager(t)
	if _, err := m.EditPRDFields(id, "Operator typed name", "", "operator"); err != nil {
		t.Fatalf("EditPRDFields: %v", err)
	}
	if _, err := m.Store().UpdatePRDFieldsDatawatch(id, "Defect batch title", ""); err != nil {
		t.Fatalf("UpdatePRDFieldsDatawatch: %v", err)
	}
	prd, _ := m.Store().GetPRD(id)
	if prd.TitleKind == TitleKindTyped {
		t.Fatalf("title kind after datawatch write = typed, want not typed")
	}
	replan(t, m, id, "Planner name")
	if got := storedTitle(t, m, id); got != "Planner name" {
		t.Errorf("title after datawatch write and re-plan = %q, want planner name", got)
	}
}
