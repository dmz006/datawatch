package delivery

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Source: status plan row "delivery check rule"; built work waits to be merged and is not done.
func TestDeliveryCheckKnowsNewStatus(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	built := string(autonomous.PRDBuiltAwaitingProof)

	if !StatusRuled(built) {
		t.Fatalf("%s has no rule", built)
	}
	list := func(f AutomatonFact) []Candidate {
		return AutomatonCandidates([]AutomatonFact{f}, now, testInterval)
	}
	cs := list(AutomatonFact{ID: "a1", Status: built, Since: now, LandingPending: true})
	c, ok := candidateFor(cs, KindAutomaton, "a1")
	if !ok || len(cs) != 1 || c.Reason != "not_on_main" || c.Limit != LimitWaiting || c.Problem != "" {
		t.Errorf("not on main: %+v, want one entry waiting for the merge", cs)
	}
	cs = list(AutomatonFact{ID: "a1", Status: built, Since: now, OnMain: true})
	if c, ok := candidateFor(cs, KindAutomaton, "a1"); !ok || c.Reason != built {
		t.Errorf("on main and not completed: %+v, want listed as %s", cs, built)
	}

	bug := AutomatonFact{ID: "b1", Status: built, Since: now, CreatedAt: now, IsBug: true}
	if c, ok := candidateFor(list(bug), KindBug, "b1"); !ok || c.Reason != "parked_"+built {
		t.Errorf("bug in built work not on main: %+v ok=%v, want open", c, ok)
	}
	bug.OnMain = true
	if c, ok := candidateFor(list(bug), KindBug, "b1"); ok {
		t.Errorf("bug whose work is on main: %+v, want closed", c)
	}

	owed := []*autonomous.PRD{{ID: "a1", Status: autonomous.PRDBuiltAwaitingProof, UpdatedAt: now,
		Story: []autonomous.Story{{Tasks: []autonomous.Task{{ID: "x", Status: autonomous.TaskCompleted,
			OwedDecisions: []autonomous.OwedDecision{{QuestionID: "q1"}}}}}}}}
	if got := AnswerCandidates(owed, nil, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("answers owed to a run that ended: %+v", got)
	}
}
