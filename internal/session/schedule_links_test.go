package session

import (
	"encoding/json"
	"reflect"
	"testing"
)

type schedLinksFake struct {
	all      bool
	projects map[string]bool
	autos    map[string]bool
	automata map[string]bool

	askedAll      bool
	askedProjects []string
	askedAutos    []string
	askedAutomata []string
}

func (f *schedLinksFake) AllPaused() bool {
	f.askedAll = true
	return f.all
}

func (f *schedLinksFake) ProjectPaused(project string) bool {
	f.askedProjects = append(f.askedProjects, project)
	return f.projects[project]
}

func (f *schedLinksFake) AutomationPaused(id string) bool {
	f.askedAutos = append(f.askedAutos, id)
	return f.autos[id]
}

func (f *schedLinksFake) AutomatonHeld(id string) bool {
	f.askedAutomata = append(f.askedAutomata, id)
	return f.automata[id]
}

type schedLinksExpect struct {
	all      bool
	projects []string
	autos    []string
	automata []string
}

func TestScheduleLinksReportEveryPausedLevel(t *testing.T) {
	cases := map[string]struct {
		links   ScheduleLinks
		fake    schedLinksFake
		want    []ScheduleHeldLevel
		wantAsk schedLinksExpect
	}{
		"nothing paused with links": {
			links:   ScheduleLinks{Project: "p1", PlanID: "plan1", Automation: "a1", Automaton: "m1", TaskID: "t1"},
			want:    nil,
			wantAsk: schedLinksExpect{all: true, projects: []string{"p1"}, autos: []string{"a1"}, automata: []string{"m1"}},
		},
		"global pause with no links": {
			fake:    schedLinksFake{all: true},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelAll}},
			wantAsk: schedLinksExpect{all: true},
		},
		"project alone": {
			links:   ScheduleLinks{Project: "p1"},
			fake:    schedLinksFake{projects: map[string]bool{"p1": true}},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelProject, ID: "p1"}},
			wantAsk: schedLinksExpect{all: true, projects: []string{"p1"}},
		},
		"automation alone": {
			links:   ScheduleLinks{Automation: "a1"},
			fake:    schedLinksFake{autos: map[string]bool{"a1": true}},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelAutomation, ID: "a1"}},
			wantAsk: schedLinksExpect{all: true, autos: []string{"a1"}},
		},
		"automaton alone": {
			links:   ScheduleLinks{Automaton: "m1"},
			fake:    schedLinksFake{automata: map[string]bool{"m1": true}},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelAutomaton, ID: "m1", Hold: true}},
			wantAsk: schedLinksExpect{all: true, automata: []string{"m1"}},
		},
		"all four levels together in order": {
			links:   ScheduleLinks{Project: "p1", PlanID: "plan1", Automation: "a1", Automaton: "m1", TaskID: "t1"},
			fake:    schedLinksFake{all: true, projects: map[string]bool{"p1": true}, autos: map[string]bool{"a1": true}, automata: map[string]bool{"m1": true}},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelAll}, {Level: ScheduleLevelProject, ID: "p1"}, {Level: ScheduleLevelAutomation, ID: "a1"}, {Level: ScheduleLevelAutomaton, ID: "m1", Hold: true}},
			wantAsk: schedLinksExpect{all: true, projects: []string{"p1"}, autos: []string{"a1"}, automata: []string{"m1"}},
		},
		"only the automaton is a hold": {
			links:   ScheduleLinks{Project: "p1", Automation: "a1", Automaton: "m1"},
			fake:    schedLinksFake{projects: map[string]bool{"p1": true}, autos: map[string]bool{"a1": true}, automata: map[string]bool{"m1": true}},
			want:    []ScheduleHeldLevel{{Level: ScheduleLevelProject, ID: "p1"}, {Level: ScheduleLevelAutomation, ID: "a1"}, {Level: ScheduleLevelAutomaton, ID: "m1", Hold: true}},
			wantAsk: schedLinksExpect{all: true, projects: []string{"p1"}, autos: []string{"a1"}, automata: []string{"m1"}},
		},
		"paused levels without saved links are never asked": {
			fake:    schedLinksFake{projects: map[string]bool{"px": true}, autos: map[string]bool{"ax": true}, automata: map[string]bool{"mx": true}},
			wantAsk: schedLinksExpect{all: true},
		},
		"plan and task links with everything else clear": {
			links:   ScheduleLinks{PlanID: "plan1", TaskID: "t1"},
			wantAsk: schedLinksExpect{all: true},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.links.HeldLevels(&tc.fake)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("HeldLevels = %#v, want %#v", got, tc.want)
			}
			if tc.fake.askedAll != tc.wantAsk.all {
				t.Fatalf("AllPaused asked = %v, want %v", tc.fake.askedAll, tc.wantAsk.all)
			}
			if !reflect.DeepEqual(tc.fake.askedProjects, tc.wantAsk.projects) {
				t.Fatalf("ProjectPaused asked = %#v, want %#v", tc.fake.askedProjects, tc.wantAsk.projects)
			}
			if !reflect.DeepEqual(tc.fake.askedAutos, tc.wantAsk.autos) {
				t.Fatalf("AutomationPaused asked = %#v, want %#v", tc.fake.askedAutos, tc.wantAsk.autos)
			}
			if !reflect.DeepEqual(tc.fake.askedAutomata, tc.wantAsk.automata) {
				t.Fatalf("AutomatonHeld asked = %#v, want %#v", tc.fake.askedAutomata, tc.wantAsk.automata)
			}
		})
	}

	partial := ScheduleLinks{Project: "proj-1"}
	encoded, err := json.Marshal(partial)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &keys); err != nil {
		t.Fatalf("unmarshal keys: %v", err)
	}
	if _, found := keys["project"]; !found {
		t.Fatalf("marshaled %s, want the project field", encoded)
	}
	for _, key := range []string{"plan_id", "automation_id", "automaton_id", "task_id"} {
		if _, found := keys[key]; found {
			t.Fatalf("marshaled %s, want the empty %s field omitted", encoded, key)
		}
	}
	var roundTrip ScheduleLinks
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(roundTrip, partial) {
		t.Fatalf("round trip = %#v, want %#v", roundTrip, partial)
	}

	full := ScheduleLinks{Project: "p1", PlanID: "plan1", Automation: "a1", Automaton: "m1", TaskID: "t1"}
	fullEncoded, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal full: %v", err)
	}
	var fullBack ScheduleLinks
	if err := json.Unmarshal(fullEncoded, &fullBack); err != nil {
		t.Fatalf("unmarshal full: %v", err)
	}
	if !reflect.DeepEqual(fullBack, full) {
		t.Fatalf("full round trip = %#v, want %#v", fullBack, full)
	}
}
