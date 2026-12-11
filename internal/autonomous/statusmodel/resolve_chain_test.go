package statusmodel

import (
	"reflect"
	"strings"
	"testing"
)

func memberBlock(status string, causes ...Cause) Detail {
	return ResolveMember(Facts{Status: status, Causes: causes})
}

// plan-v7.md row F-T5 and card B4-72: an Automation reads completed only when every member has finished.
func TestAutomationNotCompletedBeforeMembers(t *testing.T) {
	finished := memberBlock("completed")
	skipped := memberBlock("skipped")
	running := memberBlock("running", Cause{Set: CauseMemberAutomaton, Value: "running"})
	awaitingMerge := memberBlock("completed", Cause{Set: CauseLanding, Value: "pending"})
	if finished.Kind != KindEnded || running.Kind != KindDoing || awaitingMerge.Kind != KindWaiting {
		t.Fatalf("member blocks are not what the cases need: %q %q %q", finished.Code, running.Code, awaitingMerge.Code)
	}

	for _, c := range []struct {
		name    string
		status  string
		members []Detail
		want    string
	}{
		{"every member finished", "completed", []Detail{finished, skipped}, "completed"},
		{"one member still running", "completed", []Detail{finished, running}, "cannot_tell"},
		{"one member awaiting its merge", "completed", []Detail{finished, awaitingMerge}, "cannot_tell"},
		{"no member facts at all", "completed", nil, "cannot_tell"},
		{"running with a running member", "active", []Detail{finished, running}, "running"},
	} {
		d := ResolveAutomation(Facts{Status: c.status, Parts: c.members})
		if d.Code != c.want {
			t.Errorf("%s: code %q, want %q", c.name, d.Code, c.want)
		}
		if c.want == "cannot_tell" && d.Kind != KindStopped {
			t.Errorf("%s: kind %q, want a stop that offers no action", c.name, d.Kind)
		}
	}

	d := ResolveAutomation(Facts{Status: "active", Parts: []Detail{finished, running}})
	if len(d.ParentLine) != 1 || d.ParentLine[0].Part != LineAction || d.ParentLine[0].Count != 1 {
		t.Errorf("parent line of a running Automation = %+v, want one action part counting the running member", d.ParentLine)
	}

	unreadable := ResolveAutomation(Facts{Status: "completed", Causes: []Cause{fact(FactUnreadable)}, Parts: []Detail{running}})
	if unreadable.Code != codeCannotTell || !strings.Contains(unreadable.Text, "the stored facts could not be read") {
		t.Errorf("an unreadable Automation = %q (%q), want cannot_tell with the unreadable reason", unreadable.Code, unreadable.Text)
	}
	if d := ResolveAutomation(Facts{Status: "completed", Parts: []Detail{finished, running}}); !strings.Contains(d.Text, "have not all finished") {
		t.Errorf("a stored completed with a running member reads %q, want the members reason", d.Text)
	}
	if d := ResolveAutomation(Facts{Status: "active", Causes: []Cause{budget("held")}, Words: Words{Reason: "daily cap"}}); d.Code != "running_budget_held" {
		t.Errorf("an active Automation held by its budget = %q, want running_budget_held", d.Code)
	}
}

// plan-v7.md row F-T6 and card B4-72: a session ending says nothing about its work.
func TestSessionEndNeverReadsWorkDone(t *testing.T) {
	claims := []Cause{
		fact(FactDeliveryRecorded), fact(FactCheckPassed), fact(FactBuiltAwaitingProof),
		{Set: CauseLanding, Value: "landed"}, {Set: CauseOutcome, Value: "delivered"},
	}
	for _, status := range []string{"complete", "killed", "failed", "running", "waiting_input"} {
		d := ResolveSession(Facts{Status: status, Causes: claims, Words: Words{Who: "alice", Last: "Wrote the page"}})
		if d.Code == codeCannotTell {
			t.Errorf("%s with work claims: cannot tell, want the session's own row", status)
		}
		for _, word := range []string{"completed", "delivered", "built", "proof"} {
			if strings.Contains(strings.ToLower(d.Code+" "+d.Text), word) {
				t.Errorf("%s with work claims reads %q (%q), which speaks of the work", status, d.Code, d.Text)
			}
		}
	}
	if d := ResolveSession(Facts{Status: "complete", Causes: claims}); d.Code != "ended" || d.Kind != KindEnded || d.Text != "Session ended" {
		t.Errorf("an ended session = %+v, want the plain session-ended row", d)
	}
	if d := ResolveSession(Facts{Status: "complete", Causes: []Cause{fact(FactUnreadable)}}); d.Code != codeCannotTell {
		t.Errorf("an unreadable session = %q, want cannot_tell", d.Code)
	}
	if d := ResolveSession(Facts{Status: "somewhere_else"}); d.Code != codeCannotTell {
		t.Errorf("an unknown session status = %q, want cannot_tell", d.Code)
	}
}

// plan-v7.md row F-T7b and section 3.1: linked work decides a plan's status; a hold or a drop keeps its own reason.
func TestPlanFollowsLinkedWork(t *testing.T) {
	automaton := func(status string) Detail { return ResolveAutomaton(AutomatonFacts{Facts: Facts{Status: status}}) }
	done, running := automaton("completed"), automaton("running")
	blocked, held := automaton("blocked"), automaton("held")
	failed, cancelled, approved := automaton("failed"), automaton("cancelled"), automaton("approved")

	for _, c := range []struct {
		name   string
		stored string
		linked []Detail
		want   string
	}{
		{"hand value done, linked work running", "done", []Detail{done, running}, "in_progress"},
		{"hand value open, all linked work completed", "open", []Detail{done, done}, "completed"},
		{"stored shipped, all linked work completed", "shipped", []Detail{done}, "completed_shipped"},
		{"hand value done, one linked item blocked", "done", []Detail{done, blocked}, "blocked"},
		{"blocked beats running", "open", []Detail{running, blocked}, "blocked"},
		{"linked work held reads open", "done", []Detail{done, held}, "open"},
		{"linked failed work reads blocked", "done", []Detail{done, failed}, "blocked"},
		{"completed and cancelled links do not read done", "done", []Detail{done, cancelled}, "open"},
		{"linked waiting work does not read in progress", "done", []Detail{done, approved}, "open"},
		{"nothing linked keeps the stored value", "planned", nil, "planned"},
		{"deferred stays deferred over running work", "deferred", []Detail{running}, "deferred"},
		{"cancelled stays cancelled over finished work", "cancelled", []Detail{done}, "cancelled"},
	} {
		d := ResolvePlan(Facts{Status: c.stored, Parts: c.linked, Words: Words{Reason: "waiting for a decision", WayOut: "decide"}})
		if d.Code != c.want {
			t.Errorf("%s: code %q, want %q", c.name, d.Code, c.want)
		}
	}

	if d := ResolvePlan(Facts{Status: "open", Parts: []Detail{done, running}}); len(d.ParentLine) != 1 || d.ParentLine[0].Part != LineAction {
		t.Errorf("parent line of a plan with running work = %+v, want one action part", d.ParentLine)
	}
	d := ResolvePlan(Facts{Status: "deferred", Parts: []Detail{running}, Words: Words{Reason: "waiting for a decision", WayOut: "decide"}})
	if !strings.Contains(d.Text, "waiting for a decision") {
		t.Errorf("a deferred plan reads %q, want its reason", d.Text)
	}
	if d := ResolvePlan(Facts{Status: "done", Parts: []Detail{done}, Causes: []Cause{fact(FactUnreadable)}}); d.Code != codeCannotTell {
		t.Errorf("an unreadable plan = %q, want cannot_tell", d.Code)
	}
	unreadable := ResolveAutomaton(AutomatonFacts{Facts: Facts{Status: "completed", Causes: []Cause{fact(FactUnreadable)}}})
	if d := ResolvePlan(Facts{Status: "done", Parts: []Detail{done, unreadable}}); d.Code != codeCannotTell || !strings.Contains(d.Text, "linked work cannot be told") {
		t.Errorf("a plan with linked work that cannot be told = %q (%q), want cannot_tell with its reason, never done", d.Code, d.Text)
	}
}

// plan-v7.md section 3.1: the resolvers are pure, so they leave the facts they were given as they were.
func TestChainResolversLeaveFactsAlone(t *testing.T) {
	members := []Detail{memberBlock("completed"), memberBlock("running", Cause{Set: CauseMemberAutomaton, Value: "running"})}
	f := Facts{Status: "completed", Causes: []Cause{fact(FactDeliveryRecorded), fact(FactCheckPassed)}, Parts: members, Links: []string{"a"}, AllowedActions: []string{"cancel"}}
	before := Facts{Status: f.Status, Causes: append([]Cause(nil), f.Causes...), Parts: append([]Detail(nil), f.Parts...), Links: []string{"a"}, AllowedActions: []string{"cancel"}}
	for name, resolve := range map[string]func(Facts) Detail{
		"automation": ResolveAutomation, "member": ResolveMember, "plan": ResolvePlan, "session": ResolveSession,
	} {
		first, second := resolve(f), resolve(f)
		if !reflect.DeepEqual(first, second) {
			t.Errorf("%s: two reads of the same facts differ: %+v and %+v", name, first, second)
		}
		if !reflect.DeepEqual(f, before) {
			t.Errorf("%s: the facts were changed: %+v, want %+v", name, f, before)
		}
	}
}
