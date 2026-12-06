package autonomous

import "testing"

// Decision 2026-11-30 (work controls): every level fits the plan above it, so the Automation holds a goal and the task a requirement.
func TestAutomationGoalIsSavedAndKeptOverReload(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p1 := makeAutomationMemberPRDs(t, m, 1)[0]
	goal := "ship the role list"
	a, err := m.CreateAutomation(AutomationInput{
		Name:    "goal arc",
		Goal:    &goal,
		Members: []AutomationMember{{PRDID: p1.ID}},
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if a.Goal != goal {
		t.Fatalf("goal after create = %q, want %q", a.Goal, goal)
	}
	m2, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := m2.GetAutomation(a.ID)
	if !ok || got.Goal != goal {
		t.Fatalf("goal after restart: got %+v, ok=%v, want %q", got, ok, goal)
	}
}

// Decision 2026-11-30 (work controls): every level fits the plan above it, so the Automation holds a goal and the task a requirement.
func TestAutomationUpdateWithoutGoalKeepsIt(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p1 := makeAutomationMemberPRDs(t, m, 1)[0]
	goal := "keep me"
	a, err := m.CreateAutomation(AutomationInput{
		Name:    "keeps goal",
		Goal:    &goal,
		Members: []AutomationMember{{PRDID: p1.ID}},
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := m.UpdateAutomation(a.ID, a.Version, AutomationInput{Name: "keeps goal 2"}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Goal != goal {
		t.Fatalf("goal after an update that omits it = %q, want %q", updated.Goal, goal)
	}
}

// Decision 2026-11-30 (work controls): every level fits the plan above it, so the Automation holds a goal and the task a requirement.
func TestAutomationUpdateWithEmptyGoalClearsIt(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p1 := makeAutomationMemberPRDs(t, m, 1)[0]
	goal := "clear me"
	a, err := m.CreateAutomation(AutomationInput{
		Name:    "clears goal",
		Goal:    &goal,
		Members: []AutomationMember{{PRDID: p1.ID}},
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	empty := ""
	updated, err := m.UpdateAutomation(a.ID, a.Version, AutomationInput{Name: "clears goal", Goal: &empty}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Goal != "" {
		t.Fatalf("goal after an update with an empty goal = %q, want empty", updated.Goal)
	}
}

// Decision 2026-11-30 (work controls): every level fits the plan above it, so the Automation holds a goal and the task a requirement.
func TestTaskRequirementIsSavedAndKeptOverReload(t *testing.T) {
	dir := t.TempDir()
	s1, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := s1.CreatePRD("spec", "/p", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	story, err := s1.AddStory(prd.ID, "story", "desc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.AddTask(prd.ID, story.ID, "task", "do it", nil); err != nil {
		t.Fatal(err)
	}
	cur, _ := s1.GetPRD(prd.ID)
	stories := cur.Story
	stories[0].Tasks[0].Requirement = "the plan says the role list is core's"
	if err := s1.SetStories(prd.ID, stories); err != nil {
		t.Fatal(err)
	}
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.GetPRD(prd.ID)
	if !ok || len(got.Story) != 1 || len(got.Story[0].Tasks) != 1 {
		t.Fatalf("prd after reload: %+v, ok=%v", got, ok)
	}
	if r := got.Story[0].Tasks[0].Requirement; r != "the plan says the role list is core's" {
		t.Fatalf("requirement after reload = %q", r)
	}
}
