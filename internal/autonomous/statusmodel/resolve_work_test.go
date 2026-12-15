package statusmodel_test

import (
	"reflect"
	"strings"
	"testing"

	sm "github.com/dmz006/datawatch/internal/autonomous/statusmodel"
)

func factCause(v string) sm.Cause { return sm.Cause{Set: sm.CauseFact, Value: v} }
func landingCause(v string) sm.Cause {
	return sm.Cause{Set: sm.CauseLanding, Value: v}
}
func waitCause(v string) sm.Cause { return sm.Cause{Set: sm.CauseWait, Value: v} }

func automaton(status string, causes ...sm.Cause) sm.Detail {
	return sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: status, Causes: causes}})
}

func claimsCompleted(d sm.Detail) bool {
	return strings.HasPrefix(d.Code, "completed") && d.Kind == sm.KindEnded ||
		strings.HasPrefix(d.Text, "Completed")
}

// Source: plan v7 section 0 point 2: a task's status follows it to the end of its path.
func TestStoryAndTaskNotCompletedBeforeAutomaton(t *testing.T) {
	work := func(parent sm.Detail, causes ...sm.Cause) map[string]sm.Detail {
		f := sm.Facts{Status: "completed", Causes: causes, Words: sm.Words{Next: "landing", Last: "Built"}}
		return map[string]sm.Detail{
			"story": sm.ResolveStory(sm.StoryFacts{Facts: f, Automaton: parent}),
			"task":  sm.ResolveTask(sm.TaskFacts{Facts: f, Automaton: parent}),
		}
	}
	check := factCause(sm.FactCheckPassed)
	// A caller's say-so is not proof.
	delivered := factCause(sm.FactDeliveryRecorded)

	unproven := map[string]sm.Detail{
		"running":         automaton("running"),
		"built":           automaton("built_awaiting_proof"),
		"landing pending": automaton("completed", landingCause("pending")),
		"dropped":         automaton("completed", landingCause("dropped")),
		"cannot tell":     automaton("completed", factCause(sm.FactUnreadable)),
		"not given":       {},
	}
	for name, parent := range unproven {
		for level, d := range work(parent, check, delivered) {
			if d.Code != "verified_awaiting_next" || claimsCompleted(d) {
				t.Errorf("%s under %s: %s %q, want verified_awaiting_next", level, name, d.Code, d.Text)
			}
			if d.Text != "Verified, awaiting landing" {
				t.Errorf("%s under %s: text %q", level, name, d.Text)
			}
		}
	}
	for name, parent := range map[string]sm.Detail{
		"landed":      automaton("completed", landingCause("landed")),
		"branch kept": automaton("completed", landingCause("kept")),
	} {
		for level, d := range work(parent, check) {
			if d.Code != "completed" || d.Kind != sm.KindEnded {
				t.Errorf("%s under %s: %s %q, want completed", level, name, d.Code, d.Text)
			}
		}
		for level, d := range work(parent, check, factCause(sm.FactUsedRedoneResult)) {
			if d.Code != "awaiting_recheck" || claimsCompleted(d) {
				t.Errorf("%s redone under %s: %s %q", level, name, d.Code, d.Text)
			}
		}
		if d := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "completed",
			Causes: []sm.Cause{factCause(sm.FactBuiltAwaitingProof)}},
			Automaton: parent}); d.Code != "completed" || d.Kind != sm.KindEnded {
			t.Errorf("%s claimed as unlanded: %s %q", name, d.Code, d.Text)
		}
	}
	if d := sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: "built_awaiting_proof",
		Causes: []sm.Cause{factCause(sm.FactUsedRedoneResult)}}}); d.Code != "awaiting_recheck" {
		t.Errorf("recheck over an unlanded build: %s %q", d.Code, d.Text)
	}
	for level, d := range work(automaton("running")) {
		if d.Code != "finished_awaiting_next" || d.Text != "Built, awaiting landing" {
			t.Errorf("%s unchecked: %s %q", level, d.Code, d.Text)
		}
	}
	for _, parent := range []sm.Detail{unproven["built"], unproven["landing pending"]} {
		for level, d := range work(parent) {
			if d.Code != "built_awaiting_proof" || d.Text != "Built, awaiting proof" {
				t.Errorf("%s unchecked under %s: %s %q", level, parent.Code, d.Code, d.Text)
			}
		}
	}
	if d := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "completed",
		Causes: []sm.Cause{factCause(sm.FactBuiltAwaitingProof)}, Words: sm.Words{Next: "landing", Last: "Built"}},
		Automaton: automaton("running")}); d.Code != "finished_awaiting_next" || d.Text != "Built, awaiting landing" {
		t.Errorf("a caller's claim over an unlanded parent: %s %q", d.Code, d.Text)
	}
}

// Source: plan v7 sections 1 and 3.1: unreadable facts and unknown values read cannot tell.
func TestUnreadableFactReadsCannotTell(t *testing.T) {
	proven := automaton("completed", landingCause("landed"))
	cases := map[string]sm.Facts{
		"unreadable completed": {Status: "completed", Causes: []sm.Cause{factCause(sm.FactCheckPassed), factCause(sm.FactUnreadable)}},
		"unknown status":       {Status: "nonsense"},
		"missing status":       {},
		"unknown landing":      {Status: "completed", Causes: []sm.Cause{landingCause("nonsense")}},
		"unknown lane fill": {Status: "completed", Causes: []sm.Cause{
			{Set: sm.CauseLaneFill, Value: "work_closed"}, {Set: sm.CauseLaneFill, Value: "nonsense"}}},
		"unknown wait reason": {Status: "pending", Causes: []sm.Cause{waitCause("")}},
		"wait of no capacity": {Status: "waiting_capacity"},
	}
	for name, f := range cases {
		f.AllowedActions = []string{"delete"}
		got := map[string]sm.Detail{
			"automaton": sm.ResolveAutomaton(sm.AutomatonFacts{Facts: f}),
			"story":     sm.ResolveStory(sm.StoryFacts{Facts: f, Automaton: proven}),
			"task":      sm.ResolveTask(sm.TaskFacts{Facts: f, Automaton: proven}),
		}
		for level, d := range got {
			if d.Code != "cannot_tell" || d.Kind != sm.KindStopped || !strings.HasPrefix(d.Text, "Cannot tell: ") ||
				len(d.Text) == len("Cannot tell: ") {
				t.Errorf("%s %s: %s %s %q", name, level, d.Code, d.Kind, d.Text)
			}
			if len(d.AllowedActions) != 0 {
				t.Errorf("%s %s: offers %v", name, level, d.AllowedActions)
			}
			if want := "status." + level + ".cannot_tell"; d.WordingKey != want {
				t.Errorf("%s %s: key %q", name, level, d.WordingKey)
			}
		}
	}
	if got := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "completed",
		Causes: []sm.Cause{factCause(sm.FactUnreadable)}, Words: sm.Words{What: "my words"}}, Automaton: proven}); got.Text != "Cannot tell: my words" {
		t.Errorf("a stored what: %q", got.Text)
	}
	// The decision gate's own sentence is not an unknown wait.
	d := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "waiting_decision", Causes: []sm.Cause{waitCause("")}}})
	if d.Code != "awaiting_decision" {
		t.Errorf("waiting_decision with its own sentence: %s", d.Code)
	}
}

// Source: rules-and-recipes.md rule 2, "Only work in an approved plan starts. Off-plan work is held and asked about." and the operator's answer of 2026-12-14: only an approved Automaton in no approved plan reads Held.
func TestUnplannedAutomatonReadsHeld(t *testing.T) {
	resolve := func(status string, unplanned bool) sm.Detail {
		return sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: status}, Unplanned: unplanned})
	}
	d := resolve("approved", true)
	if d.Code != "held_unplanned" || d.Kind != sm.KindStopped ||
		!strings.HasPrefix(d.Text, "Held: not under an approved plan; way out: ") {
		t.Errorf("approved unplanned: %s %s %q", d.Code, d.Kind, d.Text)
	}
	if got := resolve("approved", false); got.Code == "held_unplanned" {
		t.Errorf("approved planned: %q", got.Text)
	}
	for _, status := range []string{"draft", "needs_review", "revisions_asked"} {
		got, planned := resolve(status, true), resolve(status, false)
		if got.Code == "held_unplanned" || got.Code != planned.Code || got.Text != planned.Text {
			t.Errorf("%s unplanned: %s %q, planned: %s %q", status, got.Code, got.Text, planned.Code, planned.Text)
		}
	}
	for _, status := range []string{"planning", "running", "completed", "cancelled", "failed", "blocked", "paused"} {
		if d := resolve(status, true); d.Code != resolve(status, false).Code {
			t.Errorf("%s unplanned: %s %q", status, d.Code, d.Text)
		}
	}
	if d := resolve("held", true); d.Code != "held" {
		t.Errorf("held and unplanned: %s", d.Code)
	}
	if d := sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: "approved",
		Causes: []sm.Cause{factCause(sm.FactUnreadable)}}, Unplanned: true}); d.Code != "cannot_tell" {
		t.Errorf("an unreadable approved: %s %q", d.Code, d.Text)
	}
}

// Source: plan v7 section 1.1: the order of rules for old records, first match wins.
func TestOldRecordLabelOrder(t *testing.T) {
	cases := []struct {
		name, status, researched, want string
		proof                          bool
	}{
		{"research wins over the saved status", "archived", "cancelled", "cancelled", false},
		{"researched completion that passes the proof", "archived", "completed", "completed", true},
		{"researched completion with no proof", "archived", "completed", "closed_before_proof", false},
		{"unproved research falls to the saved status", "failed", "completed", "failed", false},
		{"saved status says what happened", "rejected", "", "rejected", false},
		{"saved status cannot tell", "archived", "", "closed_before_proof", false},
		{"saved completed without proof", "completed", "", "closed_before_proof", false},
		{"research names an unknown status", "archived", "nonsense", "cannot_tell", false},
	}
	for _, c := range cases {
		d := sm.ResolveAutomaton(sm.AutomatonFacts{
			Facts: sm.Facts{Status: c.status},
			Old:   &sm.OldRecord{Researched: c.researched, ProofPassed: c.proof},
		})
		if d.Code != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, d.Code, d.Text, c.want)
		}
	}
	old := sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: "completed"}, Old: &sm.OldRecord{}})
	task := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "completed"}, Automaton: old})
	if task.Code != "closed_before_proof" {
		t.Errorf("task of an old record: %s %q", task.Code, task.Text)
	}
	if d := sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: "archived",
		Causes: []sm.Cause{factCause(sm.FactUnreadable)}}, Old: &sm.OldRecord{Researched: "cancelled"}}); d.Code != "cannot_tell" || d.Kind != sm.KindStopped {
		t.Errorf("an unreadable old record: %s %q", d.Code, d.Text)
	}
}

// Source: plan v7 section 1 (when two are true: ended; the object's own stop; pause (only when nothing is still doing); doing; waiting) and types.go Entry (the table's own definition): which cause is asked first.
func TestCauseOrderDoesNotDependOnTheReader(t *testing.T) {
	task := func(status string, causes ...sm.Cause) sm.Detail {
		return sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: status, Causes: causes}})
	}
	for want, got := range map[string]sm.Detail{
		"pending_paused_by_operator": task("pending", waitCause("next_in_line"), factCause(sm.FactOperatorPause)),
		"resume_awaiting_slot": task("waiting_capacity", waitCause("await_decision"),
			factCause(sm.FactResumeAwaitingSlot)),
		"closed_before_proof": automaton("completed", landingCause("landed"), factCause(sm.FactNoProof)),
		"completed_awaiting_merge": automaton("completed",
			sm.Cause{Set: sm.CauseLaneFill, Value: "work_closed"}, landingCause("pending")),
		"running_operator_paused": automaton("active", factCause(sm.FactOperatorPause)),
	} {
		if got.Code != want {
			t.Errorf("%s: got %s %q", want, got.Code, got.Text)
		}
	}

	d := sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: "failed", AllowedActions: []string{"retry"},
		Words: sm.Words{Reason: "tests {way_out} red", WayOut: "retry it"}}})
	if d.Text != "Failed: tests {way_out} red; way out: retry it" || d.Values["reason"] != "tests {way_out} red" {
		t.Errorf("filled text %q values %v", d.Text, d.Values)
	}
	if !reflect.DeepEqual(d.AllowedActions, []string{"retry"}) {
		t.Errorf("actions %v", d.AllowedActions)
	}
	if got := task("pending"); got.Text != "Awaiting pickup" {
		t.Errorf("Nothing done yet: %q", got.Text)
	}
}

// Source: plan v7 section 1 "Parent line": action, then problems, then why; own stop first.
func TestParentLineOrderAndCounts(t *testing.T) {
	task := func(status string, w sm.Words) sm.Detail {
		return sm.ResolveTask(sm.TaskFacts{Facts: sm.Facts{Status: status, Words: w}})
	}
	parts := []sm.Detail{
		task("pending", sm.Words{Last: "Planned"}),
		task("failed", sm.Words{Reason: "first"}),
		task("cancelled", sm.Words{}),
		task("in_progress", sm.Words{Activity: sm.SoftwarePathActivity}),
		task("blocked", sm.Words{Reason: "second"}),
	}
	line := func(status string, parts []sm.Detail) []string {
		var out []string
		d := sm.ResolveAutomaton(sm.AutomatonFacts{Facts: sm.Facts{Status: status, Parts: parts}})
		for _, p := range d.ParentLine {
			out = append(out, p.Part+":"+p.Code+":"+strings.Repeat("+", p.Count))
		}
		return out
	}
	rest := []string{"action:in_progress:+", "problem:failed:++", "why:awaiting_pickup:+"}
	if got := line("running", parts); !reflect.DeepEqual(got, rest) {
		t.Errorf("line = %v, want %v", got, rest)
	}
	if got := line("paused", parts); !reflect.DeepEqual(got, append([]string{"own:paused:+"}, rest...)) {
		t.Errorf("a stopped parent's line = %v", got)
	}
	if got := line("running", parts[:1]); !reflect.DeepEqual(got, rest[2:]) {
		t.Errorf("an empty part is shown: %v", got)
	}
	if got := line("paused", nil); got != nil {
		t.Errorf("a line with nothing under it: %v", got)
	}
	if got := line("cancelled", parts); got != nil {
		t.Errorf("an ended parent's line = %v", got)
	}
	if got := task("in_progress", sm.Words{}); got.Text != sm.SoftwarePathActivity {
		t.Errorf("in_progress without a word: %q", got.Text)
	}
	if got := task("blocked", sm.Words{}); len(got.Values) > 0 {
		t.Errorf("values stored with none given: %v", got.Values)
	}
}
