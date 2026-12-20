package planrecords

import (
	"strings"
	"testing"
)

// Source: docs/howto/plan-records.md (the roll-up rule): built work is
// neither next nor done.
func TestPlanRecordsNewStatus(t *testing.T) {
	for _, st := range []string{"built_awaiting_proof", "completed_awaiting_merge"} {
		got := RunClass(st)
		if got == RunNext || got == RunCompleted {
			t.Fatalf("RunClass(%q) = %q: built work is neither next nor done", st, got)
		}
		if got != RunBuilt {
			t.Fatalf("RunClass(%q) = %q, want %q", st, got, RunBuilt)
		}
	}

	if to, _ := DerivePlanStatus([]string{"completed", "built_awaiting_proof"}); to != StateOpen {
		t.Fatalf("one finished and one built: plan reads %q, want open", to)
	}
	if to, _ := DerivePlanStatus([]string{"built_awaiting_proof"}); to == StateDone || to == StateShipped {
		t.Fatalf("only built work: plan reads %q, not done", to)
	}

	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := rollupPlan(t, s, "built", "built_awaiting_proof", "pending")
	d, autos, _, err := s.PlanAutomataPage(p.ID, Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if d.Done != 0 {
		t.Fatalf("done = %d, a built Automaton does not count done", d.Done)
	}
	if d.Next == nil || d.Next.ID != "built-a1" {
		t.Fatalf("next = %+v, want the waiting Automaton and never the built one", d.Next)
	}
	if autos[0].ID != "built-a0" || autos[0].Run != RunBuilt {
		t.Fatalf("built Automaton reads %+v, want first in run order with run %q", autos[0], RunBuilt)
	}
}

// Source: docs/howto/plan-records.md (GET /api/plans/{ref}/automata): the run
// order is completed, built, running, then next.
func TestPlanAutomataRunOrderPutsBuiltAfterCompleted(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := rollupPlan(t, s, "ord", "pending", "running", "built_awaiting_proof", "completed")
	_, autos, _, err := s.PlanAutomataPage(p.ID, Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range autos {
		got = append(got, a.Run)
	}
	want := []string{RunCompleted, RunBuilt, RunRunning, RunNext}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("run order %v, want %v", got, want)
	}
}

// Source: docs/howto/plan-records.md (the roll-up rule): linked work decides,
// a hand value stays as a note, and a hold stays a hold.
func TestLinkedWorkBeatsHandStatus(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	linked := rollupPlan(t, s, "linked", "running")
	done := StateDone
	if _, err := s.Update(linked.ID, Patch{State: &done}); err != nil {
		t.Fatal(err)
	}
	ch, err := s.RollupPlan(linked.ID, false)
	if err != nil || ch == nil {
		t.Fatalf("RollupPlan = %+v, %v", ch, err)
	}
	if ch.SetByHandKept || ch.To != StateOpen {
		t.Fatalf("change %+v: linked work (running) must decide open", ch)
	}
	r, _ := s.Get(linked.ID)
	if r.State != StateOpen || r.SetByHand || r.HandState != StateDone {
		t.Fatalf("plan %s set_by_hand %v note %q, want open, false, done", r.State, r.SetByHand, r.HandState)
	}
	if r.ClosedAt != "" {
		t.Fatalf("a plan the work reopened keeps closed_at %q", r.ClosedAt)
	}

	none, err := s.Create(Record{Kind: KindPlan, Project: "proj", Title: "alone"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(none.ID, Patch{State: &done}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.RollupPlan(none.ID, false); err != nil || c != nil {
		t.Fatalf("a plan with nothing linked changed: %+v, %v", c, err)
	}
	if r, _ := s.Get(none.ID); r.State != StateDone || !r.SetByHand || r.HandState != "" {
		t.Fatalf("unlinked plan %s set_by_hand %v note %q, want done, true, none", r.State, r.SetByHand, r.HandState)
	}

	held := rollupPlan(t, s, "held", "completed")
	if _, err := s.HoldPlan(held.ID, "wait for the review", "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RollupPlan(held.ID, false); err != nil {
		t.Fatal(err)
	}
	r, _ = s.Get(held.ID)
	if r.State != StateDeferred || r.Hold == nil {
		t.Fatalf("held plan reads %s hold %+v after the roll-up, want deferred and held", r.State, r.Hold)
	}
	if _, err := s.ReleasePlanHold(held.ID, "reviewed", "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RollupPlan(held.ID, false); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Get(held.ID); r.State != StateDone {
		t.Fatalf("released plan reads %s, want done from its linked work", r.State)
	}
}
