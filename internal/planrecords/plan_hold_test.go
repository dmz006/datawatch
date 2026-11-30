package planrecords

import (
	"strings"
	"testing"
)

func planWithState(title string, st State) Record {
	r := plan(title)
	r.State = st
	return r
}

func mustGet(t *testing.T, s *Store, id string) Record {
	t.Helper()
	r, err := s.Get(id)
	if err != nil {
		t.Fatalf("no record %q: %v", id, err)
	}
	return r
}

func TestHoldPlanSavesMarkAndAuditLine(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.HoldPlan(p.ID, "  waiting on the 9.188 freeze  ", "alice"); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, s, p.ID)
	if got.State != StateDeferred || !got.SetByHand {
		t.Fatalf("hold: state = %q, set_by_hand = %v, want deferred and true", got.State, got.SetByHand)
	}
	h := got.Hold
	if h == nil {
		t.Fatal("hold: the saved mark is missing")
	}
	if h.Kind != HoldKindHeld || h.Reason != "waiting on the 9.188 freeze" || h.Actor != "alice" || h.At == "" {
		t.Fatalf("mark = %+v", h)
	}
	if h.PriorState != StateOpen || h.PriorSetByHand {
		t.Fatalf("prior = %q set_by_hand %v, want the open, unmarked state", h.PriorState, h.PriorSetByHand)
	}
	ev := lastAudit(t, evs, AuditPlanHeld)
	if ev.details["from"] != string(StateOpen) || ev.details["to"] != string(StateDeferred) || ev.details["reason"] != "waiting on the 9.188 freeze" {
		t.Fatalf("audit = %+v", ev)
	}
}
func TestReleasePlanHoldRestoresStateAndMark(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.HoldPlan(p.ID, "operator hold", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleasePlanHold(p.ID, "the freeze is lifted", "bob"); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, s, p.ID)
	if got.State != StateOpen || got.SetByHand || got.Hold != nil {
		t.Fatalf("after release: state = %q, set_by_hand = %v, mark = %v, want open, unmarked, cleared", got.State, got.SetByHand, got.Hold)
	}
	if got.ClosedAt != "" {
		t.Fatal("a released plan is not closed")
	}
	ev := lastAudit(t, evs, AuditPlanReleased)
	if ev.details["from"] != string(StateDeferred) || ev.details["to"] != string(StateOpen) || ev.details["reason"] != "the freeze is lifted" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestReleasePlanHoldNeedsReasonAndAMark(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.ReleasePlanHold(p.ID, "no mark to release", "op"); err == nil {
		t.Fatal("releasing a plan without a mark must be refused")
	}
	if _, err := s.HoldPlan(p.ID, "operator hold", "op"); err != nil {
		t.Fatal(err)
	}
	base := len(*evs)
	if _, err := s.ReleasePlanHold(p.ID, "   ", "op"); err == nil {
		t.Fatal("releasing without a reason must be refused")
	}
	if len(*evs) != base {
		t.Fatal("a refused release must not audit")
	}
	got := mustGet(t, s, p.ID)
	if got.State != StateDeferred || got.Hold == nil {
		t.Fatalf("a refused release must write nothing: state %q, mark %v", got.State, got.Hold)
	}
}

func TestDropPlanNeedsReason(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	base := len(*evs)
	if _, err := s.DropPlan(p.ID, "", "op"); err == nil {
		t.Fatal("dropping without a reason must be refused")
	}
	if _, err := s.DropPlan(p.ID, "   ", "op"); err == nil {
		t.Fatal("dropping with a blank reason must be refused")
	}
	if _, err := s.DropPlan(p.ID, strings.Repeat("x", MaxReasonRunes+1), "op"); err == nil {
		t.Fatal("dropping with an over-long reason must be refused")
	}
	if len(*evs) != base {
		t.Fatal("refused drops must not audit")
	}
	got := mustGet(t, s, p.ID)
	if got.State != StateOpen || got.SetByHand || got.Hold != nil {
		t.Fatalf("a refused drop must write nothing: state %q, set_by_hand %v, mark %v", got.State, got.SetByHand, got.Hold)
	}

	if _, err := s.DropPlan(p.ID, "not going anywhere in this plan", "op"); err != nil {
		t.Fatal(err)
	}
	got = mustGet(t, s, p.ID)
	if got.State != StateCancelled || !got.SetByHand {
		t.Fatalf("drop: state = %q, set_by_hand = %v, want cancelled and true", got.State, got.SetByHand)
	}
	h := got.Hold
	if h == nil || h.Kind != HoldKindDropped || h.Reason != "not going anywhere in this plan" || h.Actor != "op" || h.At == "" {
		t.Fatalf("mark = %+v", h)
	}
	if h.PriorState != StateOpen || h.PriorSetByHand {
		t.Fatalf("prior = %q set_by_hand %v, want the open, unmarked state", h.PriorState, h.PriorSetByHand)
	}
	if got.ClosedAt == "" {
		t.Fatal("a dropped plan reads cancelled, a closed state, and must carry closed_at")
	}
	ev := lastAudit(t, evs, AuditPlanDropped)
	if ev.details["from"] != string(StateOpen) || ev.details["to"] != string(StateCancelled) || ev.details["reason"] != "not going anywhere in this plan" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestHeldPlanCanBeDroppedAndADroppedPlanIsNotReleased(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.HoldPlan(p.ID, "operator hold", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DropPlan(p.ID, "superseded by the new plan", "bob"); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, s, p.ID)
	h := got.Hold
	if got.State != StateCancelled || h == nil || h.Kind != HoldKindDropped {
		t.Fatalf("drop of a held plan: state %q, mark %v", got.State, h)
	}
	// The state recorded on the drop is the one from before the hold.
	if h.PriorState != StateOpen || h.PriorSetByHand {
		t.Fatalf("prior = %q set_by_hand %v, want the pre-hold state: open, unmarked", h.PriorState, h.PriorSetByHand)
	}
	ev := lastAudit(t, evs, AuditPlanDropped)
	if ev.details["from"] != string(StateOpen) {
		t.Fatalf("drop audit from = %v, want the pre-hold state open", ev.details["from"])
	}
	// A dropped plan is not held: releasing it is refused and changes nothing.
	if _, err := s.ReleasePlanHold(p.ID, "reversed in review", "carol"); err == nil {
		t.Fatal("release of a dropped plan must be refused")
	}
	got = mustGet(t, s, p.ID)
	if got.State != StateCancelled || got.Hold == nil || got.Hold.Kind != HoldKindDropped {
		t.Fatalf("after the refused release: state %q, mark %v", got.State, got.Hold)
	}
}

func TestHoldDropRefusalsWriteNothing(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	mustCreate(t, s, row("A registry row"))

	// Not a plan.
	base0 := len(*evs)
	if _, err := s.HoldPlan("A registry row", "a reason", "op"); err == nil {
		t.Fatal("holding a registry row must be refused")
	}
	if _, err := s.DropPlan("A registry row", "a reason", "op"); err == nil {
		t.Fatal("dropping a registry row must be refused")
	}
	if len(*evs) != base0 {
		t.Fatalf("refusals must not audit, got %d new lines", len(*evs)-base0)
	}

	// Already closed: a done plan.
	done := mustCreate(t, s, planWithState("Done plan", StateDone))
	if _, err := s.HoldPlan(done.ID, "a reason", "op"); err == nil {
		t.Fatal("holding a done plan must be refused")
	}
	if _, err := s.DropPlan(done.ID, "a reason", "op"); err == nil {
		t.Fatal("dropping a done plan must be refused")
	}

	// A second hold on a held plan.
	held := mustCreate(t, s, plan("Held plan"))
	if _, err := s.HoldPlan(held.ID, "the first hold", "op"); err != nil {
		t.Fatal(err)
	}
	base := len(*evs)
	if _, err := s.HoldPlan(held.ID, "a second hold", "op"); err == nil {
		t.Fatal("a second hold on a held plan must be refused")
	}
	if len(*evs) != base {
		t.Fatal("the refused second hold must not audit")
	}
	if got := mustGet(t, s, held.ID); got.Hold == nil || got.Hold.Reason != "the first hold" || got.State != StateDeferred {
		t.Fatalf("the refused second hold must write nothing: state %q, mark %v", got.State, got.Hold)
	}

	// A dropped plan reads cancelled, so it is closed.
	dropped := mustCreate(t, s, plan("Dropped plan"))
	if _, err := s.DropPlan(dropped.ID, "drop it", "op"); err != nil {
		t.Fatal(err)
	}
	base = len(*evs)
	if _, err := s.DropPlan(dropped.ID, "drop it again", "op"); err == nil {
		t.Fatal("dropping a dropped plan must be refused: cancelled is closed")
	}
	if _, err := s.HoldPlan(dropped.ID, "hold it", "op"); err == nil {
		t.Fatal("holding a dropped plan must be refused: cancelled is closed")
	}
	if len(*evs) != base {
		t.Fatal("the refused hold and second drop must not audit")
	}
}

func TestUpdateCannotMoveOrClearAHeldPlan(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.HoldPlan(p.ID, "operator hold", "op"); err != nil {
		t.Fatal(err)
	}

	st := StateInProgress
	_, err := s.Update(p.ID, Patch{State: &st, Actor: "op"})
	if err == nil || !strings.Contains(err.Error(), "release the hold") {
		t.Fatalf("an update that moves a held plan must be refused and point at the release; got %v", err)
	}

	f := false
	_, err = s.Update(p.ID, Patch{SetByHand: &f, Actor: "op"})
	if err == nil || !strings.Contains(err.Error(), "release the hold") {
		t.Fatalf("an update that clears the set-by-hand mark of a held plan must be refused; got %v", err)
	}

	got := mustGet(t, s, p.ID)
	if got.State != StateDeferred || !got.SetByHand || got.Hold == nil || got.Hold.Reason != "operator hold" || got.Body != "" {
		t.Fatalf("refused updates must leave the held plan as it was: %+v", got)
	}

	// Other fields of a held plan can still be edited; the hold stands.
	body := "edited while held"
	got, err = s.Update(p.ID, Patch{Body: &body, Actor: "op"})
	if err != nil {
		t.Fatalf("editing the body of a held plan must stay possible: %v", err)
	}
	if got.State != StateDeferred || !got.SetByHand || got.Hold == nil || got.Body != body {
		t.Fatalf("the body edit must not move the hold: %+v", got)
	}
}

func TestRollupKeepsAHeldPlanHeld(t *testing.T) {
	s, _, evs, _ := newTestStore(t, nil)
	p := mustCreate(t, s, plan("Alpha"))
	if _, err := s.HoldPlan(p.ID, "the operator holds it", "op"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttachAutomaton(p.ID, "aut-1", LinkInfo{Title: "the work", State: "shipped"}); err != nil {
		t.Fatal(err)
	}
	base := len(*evs)
	ch, err := s.RollupPlan(p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch == nil || !ch.SetByHandKept || ch.From != StateDeferred || ch.To != StateShipped {
		t.Fatalf("roll-up = %+v, want the hand-set deferred kept with the shipped status derived", ch)
	}
	if len(*evs) != base {
		t.Fatal("the roll-up must not audit a kept set-by-hand status")
	}
	got := mustGet(t, s, p.ID)
	if got.State != StateDeferred || !got.SetByHand || got.Hold == nil {
		t.Fatalf("the roll-up overwrote a held plan: state %q, set_by_hand %v, mark %v", got.State, got.SetByHand, got.Hold)
	}
}

func TestHoldMarksSurviveReopenSealedAndPlain(t *testing.T) {
	key := make([]byte, 32)
	sealed, err := KeySealer(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, caseSealer := range []Sealer{sealed, nil} {
		name := "plain"
		if caseSealer != nil {
			name = "sealed"
		}
		t.Run(name, func(t *testing.T) {
			s, dir, _, _ := newTestStore(t, caseSealer)
			held := mustCreate(t, s, plan("Held plan"))
			if _, err := s.HoldPlan(held.ID, "the freeze lasts", "alice"); err != nil {
				t.Fatal(err)
			}
			dropped := mustCreate(t, s, plan("Dropped plan"))
			if _, err := s.DropPlan(dropped.ID, "superseded", "bob"); err != nil {
				t.Fatal(err)
			}
			before := mustGet(t, s, held.ID).Hold
			beforeD := mustGet(t, s, dropped.ID).Hold
			if before == nil || beforeD == nil {
				t.Fatal("both marks must be there before the reopen")
			}

			s2, err := Open(dir, caseSealer)
			if err != nil {
				t.Fatal(err)
			}
			if got := mustGet(t, s2, held.ID); got.State != StateDeferred || !got.SetByHand {
				t.Fatalf("after reopen: state %q, set_by_hand %v", got.State, got.SetByHand)
			}
			after := mustGet(t, s2, held.ID).Hold
			if after == nil || *before != *after {
				t.Fatalf("the held mark did not survive the reopen: %v vs %v", before, after)
			}
			afterD := mustGet(t, s2, dropped.ID).Hold
			if afterD == nil || *beforeD != *afterD {
				t.Fatalf("the dropped mark did not survive the reopen: %v vs %v", beforeD, afterD)
			}
		})
	}
}

func TestValidateRefusesHandMadeHoldMarks(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)

	onRow := row("A registry row")
	onRow.Hold = &PlanHold{Kind: HoldKindHeld, Reason: "a reason", PriorState: StateOpen}
	if _, err := s.Create(onRow); err == nil {
		t.Fatal("a hold mark on a registry row must be refused")
	}

	wrongState := plan("Held but not")
	wrongState.State = StateInProgress
	wrongState.SetByHand = true
	wrongState.Hold = &PlanHold{Kind: HoldKindHeld, Reason: "a reason", PriorState: StateOpen}
	if _, err := s.Create(wrongState); err == nil {
		t.Fatal("a held mark on a non-deferred plan must be refused")
	}

	wrongState2 := plan("Dropped but not")
	wrongState2.State = StateDeferred
	wrongState2.SetByHand = true
	wrongState2.Hold = &PlanHold{Kind: HoldKindDropped, Reason: "a reason", PriorState: StateOpen}
	if _, err := s.Create(wrongState2); err == nil {
		t.Fatal("a dropped mark on a non-cancelled plan must be refused")
	}

	noMark := plan("Held, not set by hand")
	noMark.State = StateDeferred
	noMark.SetByHand = false
	noMark.Hold = &PlanHold{Kind: HoldKindHeld, Reason: "a reason", PriorState: StateOpen}
	if _, err := s.Create(noMark); err == nil {
		t.Fatal("a hold mark on a plan that is not set by hand must be refused")
	}

	noReason := plan("Held without a reason")
	noReason.State = StateDeferred
	noReason.SetByHand = true
	noReason.Hold = &PlanHold{Kind: HoldKindHeld, PriorState: StateOpen}
	if _, err := s.Create(noReason); err == nil {
		t.Fatal("a hold mark without a reason must be refused")
	}
}
