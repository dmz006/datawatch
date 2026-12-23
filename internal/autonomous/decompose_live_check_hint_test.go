package autonomous

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const wantLiveCheckHint = "Start any sandbox daemon detached with its output redirected to a file, so the check cannot hang on an open pipe; stop the daemon when the check ends."

func liveCheckHintPlan(t *testing.T, title, kind, spec string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"title": "plan",
		"stories": []any{map[string]any{
			"title": "story",
			"tasks": []any{map[string]any{"title": title, "kind": kind, "spec": spec}},
		}},
	})
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	return string(raw)
}

func liveCheckHintParse(t *testing.T, raw string) Task {
	t.Helper()
	_, stories, err := ParsePlanning(raw)
	if err != nil {
		t.Fatalf("ParsePlanning: %v", err)
	}
	return stories[0].Tasks[0]
}

// Source: docs/howto/autonomous-planning.md, "Declaring files for write tasks": the spec of a live-test task carries the line that says to start sandbox daemons detached
func TestPlannedTaskLiveCheckHint(t *testing.T) {
	const spec = "Restart it and check the answer."
	hinted := spec + "\n\n" + wantLiveCheckHint
	for _, tc := range []struct {
		name, title, kind, want string
	}{
		{"smoke kind", "Check the restart", "smoke", hinted},
		{"smoke kind in capitals", "Check the restart", "Smoke", hinted},
		{"live check title", "Live check of the restart", "", hinted},
		{"hyphenated title", "Restart live-check", "", hinted},
		{"underscored title", "restart live_check", "", hinted},
		{"ordinary task", "Add the retry setting", "", spec},
		{"final gate", "Verify the feature end to end", "final_gate", spec},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := liveCheckHintParse(t, liveCheckHintPlan(t, tc.title, tc.kind, spec))
			if got.Spec != tc.want {
				t.Errorf("spec = %q, want %q", got.Spec, tc.want)
			}
			if got.Title != tc.title || got.Kind != tc.kind {
				t.Errorf("title, kind = %q, %q, want %q, %q", got.Title, got.Kind, tc.title, tc.kind)
			}
		})
	}
}

// Source: docs/howto/autonomous-planning.md, "Declaring files for write tasks": the line is added once
func TestPlannedTaskLiveCheckHintAddedOnce(t *testing.T) {
	first := liveCheckHintParse(t, liveCheckHintPlan(t, "Check the restart", "smoke", "Restart it."))
	second := liveCheckHintParse(t, liveCheckHintPlan(t, first.Title, first.Kind, first.Spec))
	if n := strings.Count(second.Spec, wantLiveCheckHint); n != 1 {
		t.Errorf("hint count = %d, want 1 in %q", n, second.Spec)
	}
}

// Source: docs/howto/autonomous-planning.md, "Declaring files for write tasks": the spec of a live-test task carries the line that says to start sandbox daemons detached
func TestApplyLiveCheckHintToEmptySpec(t *testing.T) {
	task := Task{Kind: "smoke"}
	applyLiveCheckHint(&task)
	if task.Spec != wantLiveCheckHint {
		t.Errorf("spec = %q, want only the hint", task.Spec)
	}
}

// Source: docs/howto/autonomous-planning.md, "Declaring files for write tasks": the planner is told that a live-test task starts its sandbox daemons detached
func TestPlanningPromptsCarryLiveCheckHintRule(t *testing.T) {
	const rule = "A live smoke-test task is told to start any sandbox daemon detached."
	for name, prompt := range map[string]string{
		"direct":  fmt.Sprintf(PlanningPrompt, "spec"),
		"session": fmt.Sprintf(PlanningPromptSession, "scope", "out.json", "spec"),
	} {
		if !strings.Contains(prompt, rule) {
			t.Errorf("%s prompt is missing %q", name, rule)
		}
	}
}
