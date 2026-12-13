package autonomous

import (
	"encoding/json"
	"testing"
)

type doerNoteWriter interface {
	AppendDoerActionNote(prdID, taskID, actor, findingKey, action, reason, questionID string) (string, error)
	SetDoerActionOutcome(prdID, noteID, outcome string) error
}

// decisionFields reads the decision log the way a read surface sees it: as JSON.
func decisionFields(t *testing.T, p *PRD) []map[string]any {
	t.Helper()
	raw, err := json.Marshal(p.Decisions)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// 02-F017 / design piece 19: a doer's action is a decision note on what it touched.
func TestADecisionNoteRecordsActorFindingActionReasonAndOutcome(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w, ok := any(m).(doerNoteWriter)
	if !ok {
		t.Fatal("Manager has no function that appends a doer action note and fills its outcome")
	}
	prd, err := m.Store().CreatePRD("spec", t.TempDir(), "pi-prompt", "ollama/qwen3.8:27b", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "x"}}}}); err != nil {
		t.Fatal(err)
	}
	fresh, _ := m.Store().GetPRD(prd.ID)
	taskID := fresh.Story[0].Tasks[0].ID

	onAutomaton, err := w.AppendDoerActionNote(prd.ID, "", "doer", "gate-failed", "reset the task", "the gate failed once", "q-1")
	if err != nil {
		t.Fatalf("note on the Automaton: %v", err)
	}
	onTask, err := w.AppendDoerActionNote(prd.ID, taskID, "watcher", "stuck-session", "ended the session", "no output for an hour", "")
	if err != nil {
		t.Fatalf("note on the task: %v", err)
	}
	if onAutomaton == "" || onAutomaton == onTask {
		t.Fatalf("note ids %q and %q: want two different non-empty ids", onAutomaton, onTask)
	}
	if err := w.SetDoerActionOutcome(prd.ID, onAutomaton, "the retry passed"); err != nil {
		t.Fatalf("outcome: %v", err)
	}
	if err := w.SetDoerActionOutcome(prd.ID, "no-such-note", "x"); err == nil {
		t.Fatal("an outcome for a note that does not exist must be refused")
	}

	check := func(label string, p *PRD) {
		t.Helper()
		var a, b map[string]any
		for _, row := range decisionFields(t, p) {
			switch row["note_id"] {
			case onAutomaton:
				a = row
			case onTask:
				b = row
			}
		}
		want := func(row map[string]any, key, val string) {
			t.Helper()
			if row[key] != val {
				t.Errorf("%s: %s = %v, want %q (row %v)", label, key, row[key], val, row)
			}
		}
		if a == nil || b == nil {
			t.Fatalf("%s: notes missing from the decision log: %v", label, decisionFields(t, p))
		}
		want(a, "actor", "doer")
		want(a, "finding_key", "gate-failed")
		want(a, "action", "reset the task")
		want(a, "note", "the gate failed once")
		want(a, "question_id", "q-1")
		want(a, "outcome", "the retry passed")
		if _, has := a["task_id"]; has {
			t.Errorf("%s: a note on the Automaton carries a task id: %v", label, a)
		}
		want(b, "actor", "watcher")
		want(b, "task_id", taskID)
		want(b, "finding_key", "stuck-session")
		if _, has := b["outcome"]; has {
			t.Errorf("%s: the outcome filled in for one note leaked into the other: %v", label, b)
		}
	}
	live, _ := m.Store().GetPRD(prd.ID)
	check("live", live)

	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, ok := reloaded.GetPRD(prd.ID)
	if !ok {
		t.Fatal("Automaton missing after reload")
	}
	check("after reload", again)
}

// 02-F017 / design piece 19: a note that names no known Automaton or task, no actor or no action is refused, and an outcome needs a note id.
func TestADoerActionNoteIsRefusedWhenItCannotBeRecorded(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.Store().CreatePRD("spec", t.TempDir(), "pi-prompt", "ollama/qwen3.8:27b", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "x"}}}}); err != nil {
		t.Fatal(err)
	}
	// An entry with no note id: an empty id must not match it.
	prd.Decisions = append(prd.Decisions, Decision{Kind: DecisionDoerAction})
	beforeN := len(prd.Decisions)
	if _, err := m.AppendDoerActionNote("no-such-automaton", "", "doer", "f", "act", "", ""); err == nil {
		t.Error("a note on an Automaton that does not exist must be refused")
	}
	if err := m.SetDoerActionOutcome("no-such-automaton", "n-1", "x"); err == nil {
		t.Error("an outcome on an Automaton that does not exist must be refused")
	}
	if _, err := m.AppendDoerActionNote(prd.ID, "no-such-task", "doer", "f", "act", "", ""); err == nil {
		t.Error("a note on a task the Automaton does not have must be refused")
	}
	if _, err := m.AppendDoerActionNote(prd.ID, "", " ", "f", "act", "", ""); err == nil {
		t.Error("a note with no actor must be refused")
	}
	if _, err := m.AppendDoerActionNote(prd.ID, "", "doer", "f", " ", "", ""); err == nil {
		t.Error("a note with no action must be refused")
	}
	if err := m.SetDoerActionOutcome(prd.ID, "", "x"); err == nil {
		t.Error("an outcome with no note id must be refused")
	}
	if after, _ := m.Store().GetPRD(prd.ID); len(after.Decisions) != beforeN {
		t.Errorf("refused notes were recorded: %v", decisionFields(t, after))
	}
}
