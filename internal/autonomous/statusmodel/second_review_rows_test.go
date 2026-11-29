package statusmodel_test

// The rows and wording the second review asked for.

import (
	"os"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	sm "github.com/dmz006/datawatch/internal/autonomous/statusmodel"
)

// Queued work under an operator pause does not read ready.
func TestPausedQueueRows(t *testing.T) {
	checkRows(t, []wantRow{
		fromFact(sm.LevelTask, "pending", sm.FactOperatorPause, "pending_paused_by_operator", stopped),
		fromFact(sm.LevelTask, "queued", sm.FactOperatorPause, "queued_paused_by_operator", stopped),
	})
}

// A member whose Automaton's branch was kept or dropped does not just read
// completed (software path).
func TestMemberBranchDecisionRows(t *testing.T) {
	checkRows(t, []wantRow{
		{sm.LevelMember, "completed", sm.CauseLanding, string(autonomous.LandingKept), "completed_branch_kept", ended},
		{sm.LevelMember, "completed", sm.CauseLanding, string(autonomous.LandingDropped), "completed_branch_dropped", ended},
	})
}

// Dropped and superseded work says why. The reason is the saved one: the text
// holds no other words, so one that was never saved stays blank.
func TestDroppedAndSupersededSayWhy(t *testing.T) {
	landing := func(v autonomous.LandingState) sm.Cause { return sm.Cause{Set: sm.CauseLanding, Value: string(v)} }
	saved := func(v string) sm.Cause { return sm.Cause{Set: sm.CauseOutcome, Value: v} }
	for _, w := range []struct {
		level  sm.Level
		engine string
		cause  sm.Cause
		text   string
	}{
		{sm.LevelAutomaton, "completed", landing(autonomous.LandingDropped), "Dropped: {reason}"},
		{sm.LevelMember, "completed", landing(autonomous.LandingDropped), "Dropped: {reason}"},
		{sm.LevelMember, "completed", landing(autonomous.LandingKept), "Completed: branch kept unmerged by decision, {reason}"},
		{sm.LevelAutomaton, "archived", saved(autonomous.OutcomeDropped), "Dropped: {reason}"},
		{sm.LevelAutomaton, "archived", saved(autonomous.OutcomeSuperseded), "Superseded: {reason}"},
	} {
		if e := one(t, w.level, w.engine, w.cause); e.Kind != ended || e.Text != w.text {
			t.Errorf("%s %s %+v = %s %q, want ended %q", w.level, w.engine, w.cause, e.Kind, e.Text, w.text)
		}
	}
}

// A saved completion with nothing to prove it reads closed before proof was
// required whatever became of its branch: the no-proof fact is asked before
// any landing row. Every level with landing rows has the no-proof row, and the
// table's lookup rules say which comes first.
func TestNoProofBeatsEveryLandingRow(t *testing.T) {
	levels := map[sm.Level]bool{}
	for _, e := range sm.Table() {
		if e.Cause.Set == sm.CauseLanding {
			levels[e.Level] = true
		}
	}
	if !levels[sm.LevelAutomaton] || !levels[sm.LevelMember] {
		t.Fatalf("landing rows at %v, want the Automaton and the member", levels)
	}
	for level := range levels {
		e := one(t, level, "completed", sm.Cause{Set: sm.CauseFact, Value: sm.FactNoProof})
		if e.Code != "closed_before_proof" || e.Kind != ended {
			t.Errorf("%s with no proof = %s %s", level, e.Kind, e.Code)
		}
	}
	if !documented(t, "FactNoProof is asked before any CauseLanding row") {
		t.Error("the lookup rules do not say that no proof beats any landing row")
	}
}

// Before a queue cause, a not-started task is asked about an operator pause.
func TestPauseIsAskedBeforeTheQueueCause(t *testing.T) {
	if !documented(t, "FactOperatorPause is asked before its queue cause") {
		t.Error("the lookup rules do not say that a pause comes before the queue cause")
	}
}

// documented reports whether the lookup rules in types.go say rule, line
// breaks apart.
func documented(t *testing.T, rule string) bool {
	t.Helper()
	src, err := os.ReadFile("types.go")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(string(src), "//", " ")), " "), rule)
}
