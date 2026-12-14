package autonomous

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/pipeline"
)

// Decision 2026-11-30 (work controls): lower work carries the goals above it.
func TestLevelsAboveBlockIsEmptyWithoutGoalAndRequirement(t *testing.T) {
	if got := levelsAboveBlock(nil, nil); got != "" {
		t.Fatalf("nil automation and task: %q", got)
	}
	if got := levelsAboveBlock(&Automation{}, &Task{}); got != "" {
		t.Fatalf("empty goal and requirement: %q", got)
	}
}

// Decision 2026-11-30 (work controls): lower work carries the goals above it.
func TestLevelsAboveBlockHasGoalAndRequirement(t *testing.T) {
	auto := &Automation{Goal: "ship the role list"}
	task := &Task{Requirement: "roles can be listed"}
	want := "--- Goals above this work ---\nAutomation goal: ship the role list\nThis task serves: roles can be listed"
	if got := levelsAboveBlock(auto, task); got != want {
		t.Fatalf("block = %q, want %q", got, want)
	}
	if got := levelsAboveBlock(auto, nil); got != "--- Goals above this work ---\nAutomation goal: ship the role list" {
		t.Fatalf("goal only: %q", got)
	}
	if got := levelsAboveBlock(nil, task); got != "--- Goals above this work ---\nThis task serves: roles can be listed" {
		t.Fatalf("requirement only: %q", got)
	}
}

// Decision 2026-11-30 (work controls): lower work carries the goals above it.
func TestWorkerPromptCarriesTheGoalOfItsAutomation(t *testing.T) {
	dir := injProject(t)
	injMode(t, "", 0)
	m := &Manager{cfg: Config{}}
	auto := &Automation{Goal: "ship the role list"}
	task := &Task{Requirement: "roles can be listed"}
	got := m.withRulesContextBlockFor("task spec", dir, "claude-code", auto, task)
	base := m.withRulesContextBlock("task spec", dir, "claude-code")
	if !strings.HasPrefix(got, base) {
		t.Fatalf("worker prompt must keep the old text first: %q", got)
	}
	if !strings.HasSuffix(got, "\n\n"+levelsAboveBlock(auto, task)) {
		t.Fatalf("worker prompt must end with the goals block: %q", got)
	}
	if again := m.withRulesContextBlockFor(got, dir, "claude-code", auto, task); again != got {
		t.Fatalf("a prompt that holds the block got a second copy: %q", again)
	}
}

// Decision 2026-11-30 (work controls): the live worker spec, not only the rules text, carries the goals above it.
func TestLiveWorkerSpecCarriesTheGoalOfItsAutomation(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, _ := m.Store().CreatePRD("spec", t.TempDir(), "", "", "")
	goal := "ship the role list"
	if _, err := m.CreateAutomation(AutomationInput{
		Name:    "goal arc",
		Goal:    &goal,
		Members: []AutomationMember{{PRDID: prd.ID}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	_ = m.Store().SetStories(prd.ID, []Story{
		{Title: "story", Tasks: []Task{
			{Title: "task", Status: TaskPending, Requirement: "roles can be listed"},
		}},
	})
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDRunning
	_ = m.Store().SavePRD(prd)
	prd, _ = m.Store().GetPRD(prd.ID)

	var spec string
	spawnFn := func(_ context.Context, req SpawnRequest) (SpawnResult, error) {
		spec = req.Spec
		return SpawnResult{SessionID: "new-sess"}, nil
	}
	verifyFn := func(_ context.Context, _ *PRD, _ *Task) (VerificationResult, error) {
		return VerificationResult{OK: true}, nil
	}
	task := &prd.Story[0].Tasks[0]
	_ = m.executeOne(context.Background(), prd, task, spawnFn, verifyFn, 0, pipeline.QualityGateConfig{}, nil)
	if !strings.Contains(spec, "--- Goals above this work ---\nAutomation goal: "+goal) {
		t.Fatalf("worker spec lacks the automation goal: %q", spec)
	}
	if !strings.Contains(spec, "This task serves: roles can be listed") {
		t.Fatalf("worker spec lacks the task requirement: %q", spec)
	}
}

// Decision 2026-11-30 (work controls): lower work carries the goals above it.
func TestPlanningPromptCarriesTheGoalOfItsAutomation(t *testing.T) {
	var prompt string
	m, err := NewManager(t.TempDir(), DefaultConfig(), func(req DecomposeRequest) (string, error) {
		prompt = req.Spec
		return "", errors.New("stub: no LLM in test")
	})
	if err != nil {
		t.Fatal(err)
	}
	prd := makeAutomationMemberPRDs(t, m, 1)[0]
	goal := "ship the role list"
	if _, err := m.CreateAutomation(AutomationInput{
		Name:    "goal arc",
		Goal:    &goal,
		Members: []AutomationMember{{PRDID: prd.ID}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Decompose(prd.ID); err == nil {
		t.Fatal("stub decompose should fail")
	}
	if !strings.Contains(prompt, "--- Goals above this work ---\nAutomation goal: "+goal) {
		t.Fatalf("planning prompt lacks the goal: %q", prompt)
	}
	if strings.Count(prompt, levelsAboveHeader) != 1 {
		t.Fatalf("goals block count = %d", strings.Count(prompt, levelsAboveHeader))
	}
}

// Decision 2026-11-30 (work controls): lower work carries the goals above it.
func TestPromptWithoutGoalIsUnchanged(t *testing.T) {
	dir := injProject(t)
	injMode(t, "", 0)
	m := &Manager{cfg: Config{}}
	want := m.withRulesContextBlock("task spec", dir, "claude-code")
	if got := m.withRulesContextBlockFor("task spec", dir, "claude-code", &Automation{}, &Task{}); got != want {
		t.Fatalf("worker prompt changed without a goal: %q vs %q", got, want)
	}
	if got := appendLevelsAbove("planning prompt", nil, nil); got != "planning prompt" {
		t.Fatalf("planning prompt changed without a goal: %q", got)
	}
}
