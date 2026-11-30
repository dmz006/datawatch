package main

import "testing"

// A guardrail judge and a council run wait at their own priority, so a change
// of the Automaton's priority must leave them alone.
func TestJudgeAndCouncilRequestsKeepOwnPriority(t *testing.T) {
	if r := judgeAdmitRequest("unit", "prd", []string{"host"}, "", "m", 0); !r.OwnPriority {
		t.Errorf("judge request: OwnPriority = false: %+v", r)
	}
	if r := councilAdmitRequest("run-p", "prd", []string{"host"}, "", "m", 6); !r.OwnPriority {
		t.Errorf("council request: OwnPriority = false: %+v", r)
	}
}
