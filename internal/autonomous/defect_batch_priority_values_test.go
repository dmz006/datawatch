package autonomous

import (
	"encoding/json"
	"strings"
	"testing"
)

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (a batch pins only from the defects given a priority).
func TestBatchPriorityEveryShape(t *testing.T) {
	given := func(n int) QueueDefect { return QueueDefect{ID: "g", Priority: n} }
	omitted := QueueDefect{ID: "o", Priority: 99, NoPriority: true}
	for _, tc := range []struct {
		name     string
		rule     string
		defects  []QueueDefect
		want     int
		explicit bool
	}{
		{"empty", "highest_member", nil, 0, false},
		{"only omitted", "first_member", []QueueDefect{omitted, omitted}, 0, false},
		{"one given zero", "highest_member", []QueueDefect{omitted, given(0)}, 0, true},
		{"highest last", "highest_member", []QueueDefect{given(1), omitted, given(3)}, 3, true},
		{"highest first", "highest_member", []QueueDefect{given(3), given(1)}, 3, true},
		{"highest in the middle", "highest_member", []QueueDefect{given(1), given(9), given(3)}, 9, true},
		{"first given", "first_member", []QueueDefect{omitted, given(2), given(8)}, 2, true},
	} {
		b := DefectBatch{PriorityRule: tc.rule, Defects: tc.defects, Priority: 77}
		b.RecomputePriority()
		if b.Priority != tc.want || b.HasExplicitPriority() != tc.explicit {
			t.Errorf("%s: %d explicit %v, want %d %v", tc.name, b.Priority, b.HasExplicitPriority(), tc.want, tc.explicit)
		}
	}
}

func TestDefectPriorityFactTravelsWithEachDefect(t *testing.T) {
	for _, omitted := range []bool{true, false} {
		in := IntakeDefect{ID: "d", Priority: 4, NoPriority: omitted, Project: "p"}
		d := in.asDefect()
		if d.NoPriority != omitted || d.Priority != 4 {
			t.Fatalf("queued defect = %+v, want omitted %v", d, omitted)
		}
		plan := BuildBatchPlan(DefectBatch{ID: "b", Defects: []QueueDefect{d}})
		if plan.Stories[0].Story.DefectNoPriority != omitted {
			t.Fatalf("story says omitted %v, want %v", plan.Stories[0].Story.DefectNoPriority, omitted)
		}
	}
}

func TestDefectPrioritySavedFieldNames(t *testing.T) {
	for _, tc := range []struct {
		name     string
		set, not any
		key      string
	}{
		{"queued defect", QueueDefect{NoPriority: true}, QueueDefect{}, `"no_priority":true`},
		{"story", Story{DefectNoPriority: true}, Story{}, `"defect_no_priority":true`},
		{"automaton", PRD{PriorityFromIntake: true}, PRD{}, `"priority_from_intake":true`},
	} {
		with, err := json.Marshal(tc.set)
		if err != nil {
			t.Fatal(err)
		}
		without, err := json.Marshal(tc.not)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(with), tc.key) {
			t.Errorf("%s saved as %s, want %s", tc.name, with, tc.key)
		}
		if name := strings.SplitN(tc.key, ":", 2)[0]; strings.Contains(string(without), name) {
			t.Errorf("%s writes %s when unset: %s", tc.name, name, without)
		}
	}
	var old QueueDefect
	if err := json.Unmarshal([]byte(`{"id":"d","title":"t","priority":0,"project":"p"}`), &old); err != nil || old.NoPriority {
		t.Fatalf("an old record must read as given: %+v %v", old, err)
	}
}

func TestOperatorPriorityClearsTheIntakeMark(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("x", t.TempDir(), "", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	m.Store().MutatePRD(prd.ID, func(p *PRD) bool { p.PriorityFromIntake = true; return true })
	if err := m.SetPRDPriority(prd.ID, 3, "operator"); err != nil {
		t.Fatal(err)
	}
	again, err := NewManager(dir, Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := again.Store().GetPRD(prd.ID)
	if !ok || p.PriorityFromIntake || p.Priority != 3 || p.PrioritySource != "explicit" {
		t.Fatalf("saved = %+v", p)
	}
}
