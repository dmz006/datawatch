package delivery

import (
	"reflect"
	"testing"
	"time"
)

func TestRulesCheckTurnsRedAndGreenForEachPlantedFault(t *testing.T) {
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	rulesCheckWant := func(id, code string) Candidate {
		return Candidate{
			Kind:      KindSession,
			ID:        id,
			State:     code,
			Invariant: InvRulesVersion,
			Problem:   code,
			Since:     since,
			WaitsOn:   WaitsOnOperator,
		}
	}

	rulesCheckCases := []struct {
		name  string
		facts []RulesFact
		want  []Candidate
	}{
		{
			name:  "cannot_tell_planted",
			facts: []RulesFact{{SessionID: "s1", Since: since, Given: "v1", Current: "", Requested: ""}},
			want:  []Candidate{rulesCheckWant("s1", RulesCannotTell)},
		},
		{
			name:  "cannot_tell_removed",
			facts: []RulesFact{{SessionID: "s1", Since: since, Given: "v1", Current: "v1", Requested: ""}},
			want:  nil,
		},
		{
			name:  "version_missing_planted",
			facts: []RulesFact{{SessionID: "s2", Since: since, Given: "", Current: "v2", Requested: ""}},
			want:  []Candidate{rulesCheckWant("s2", RulesVersionMissing)},
		},
		{
			name:  "version_missing_removed",
			facts: []RulesFact{{SessionID: "s2", Since: since, Given: "v2", Current: "v2", Requested: ""}},
			want:  nil,
		},
		{
			name:  "request_missing_planted",
			facts: []RulesFact{{SessionID: "s3", Since: since, Given: "v1", Current: "v2", Requested: "v1"}},
			want:  []Candidate{rulesCheckWant("s3", RulesRequestMissing)},
		},
		{
			name:  "request_missing_removed",
			facts: []RulesFact{{SessionID: "s3", Since: since, Given: "v1", Current: "v2", Requested: "v2"}},
			want:  nil,
		},
		{
			name:  "given_old_requested_current",
			facts: []RulesFact{{SessionID: "s4", Since: since, Given: "v1", Current: "v2", Requested: "v2"}},
			want:  nil,
		},
		{
			name:  "requested_other_old_version",
			facts: []RulesFact{{SessionID: "s5", Since: since, Given: "v2", Current: "v3", Requested: "v1"}},
			want:  []Candidate{rulesCheckWant("s5", RulesRequestMissing)},
		},
		{
			name:  "cannot_tell_wins_over_missing",
			facts: []RulesFact{{SessionID: "s6", Since: since, Given: "", Current: "", Requested: ""}},
			want:  []Candidate{rulesCheckWant("s6", RulesCannotTell)},
		},
		{
			name:  "no_facts",
			facts: nil,
			want:  nil,
		},
	}

	for _, tc := range rulesCheckCases {
		t.Run(tc.name, func(t *testing.T) {
			got := RulesVersionCandidates(tc.facts)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("RulesVersionCandidates() = %#v, want %#v", got, tc.want)
			}
		})
	}

	t.Run("ordered_and_input_unchanged", func(t *testing.T) {
		rulesCheckShuffled := []RulesFact{
			{SessionID: "c", Since: since, Given: "", Current: "v", Requested: ""},
			{SessionID: "a", Since: since, Given: "x", Current: "y", Requested: "x"},
			{SessionID: "b", Since: since, Given: "", Current: "", Requested: ""},
		}
		rulesCheckSnapshot := append([]RulesFact(nil), rulesCheckShuffled...)

		rulesCheckGot := RulesVersionCandidates(rulesCheckShuffled)

		if !reflect.DeepEqual(rulesCheckShuffled, rulesCheckSnapshot) {
			t.Fatalf("input changed: %#v", rulesCheckShuffled)
		}
		rulesCheckExpected := []Candidate{
			rulesCheckWant("a", RulesRequestMissing),
			rulesCheckWant("b", RulesCannotTell),
			rulesCheckWant("c", RulesVersionMissing),
		}
		if !reflect.DeepEqual(rulesCheckGot, rulesCheckExpected) {
			t.Fatalf("got %#v, want %#v", rulesCheckGot, rulesCheckExpected)
		}
	})

	t.Run("a never-given session whose request names current is still missing its version", func(t *testing.T) {
		got := RulesVersionCandidates([]RulesFact{{SessionID: "s7", Since: since, Given: "", Current: "v2", Requested: "v2"}})
		if want := []Candidate{rulesCheckWant("s7", RulesVersionMissing)}; !reflect.DeepEqual(got, want) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	})

	t.Run("the invariant is I14", func(t *testing.T) {
		got := RulesVersionCandidates([]RulesFact{{SessionID: "s8", Since: since, Given: "", Current: "v2"}})
		if len(got) != 1 || got[0].Invariant != "I14" {
			t.Fatalf("got %#v, want one candidate with invariant I14", got)
		}
	})
}
