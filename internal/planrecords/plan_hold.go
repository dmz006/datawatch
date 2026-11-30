package planrecords

import "strings"

// Audit actions for holding, dropping and releasing a plan's hold mark.
const (
	AuditPlanHeld     = "plan_record_held"
	AuditPlanDropped  = "plan_record_dropped"
	AuditPlanReleased = "plan_record_released"
)

// checkHoldReason trims and checks the reason that holding, dropping and
// releasing all require: not empty once trimmed, and at most MaxReasonRunes
// characters.
func checkHoldReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", invalid("holding, dropping or releasing a plan needs a reason")
	}
	if runesOver(reason, MaxReasonRunes) {
		return "", invalid("hold reason longer than %d characters", MaxReasonRunes)
	}
	return reason, nil
}

// HoldPlan holds the plan ref resolves to, with a saved reason. The plan
// then reads as StateDeferred and is marked set by hand, so the roll-up
// keeps it instead of moving it. The kind (held), the reason, the actor
// and the time, together with the state and set-by-hand mark the plan had
// before, are saved on the record, so ReleasePlanHold restores both.
//
// Refusals write nothing: a reference that is not a plan; a plan in a
// closed state (shipped, done, or cancelled — what a dropped plan reads
// as); a plan that is already held. One audit line (AuditPlanHeld) is
// written, with from, to and reason.
func (s *Store) HoldPlan(ref, reason, actor string) (Record, error) {
	reason, err := checkHoldReason(reason)
	if err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.planLocked(ref)
	if err != nil {
		return Record{}, err
	}
	if IsClosed(KindPlan, cur.State) {
		return Record{}, invalid("plan %q is %s, a closed state; it cannot be held", cur.ID, cur.State)
	}
	if cur.Hold != nil {
		return Record{}, invalid("plan %q is already held; release the hold first", cur.ID)
	}
	next := cur.clone()
	s.touch(&next)
	next.State = StateDeferred
	next.SetByHand = true
	next.Hold = &PlanHold{
		Kind:           HoldKindHeld,
		Reason:         reason,
		Actor:          actor,
		At:             next.UpdatedAt,
		PriorState:     cur.State,
		PriorSetByHand: cur.SetByHand,
	}
	if err := next.validate(); err != nil {
		return Record{}, err
	}
	if err := s.commit(next); err != nil {
		return Record{}, err
	}
	s.audit(AuditPlanHeld, next, map[string]any{
		"from":   string(cur.State),
		"to":     string(next.State),
		"reason": reason,
	}, actor)
	return next.clone(), nil
}

// DropPlan drops the plan ref resolves to, with a saved reason. The plan
// then reads as StateCancelled, a closed state, and is marked set by hand.
// When the plan was held, the state recorded is the one from before the
// hold. A dropped plan is closed and is not released.
//
// Refusals write nothing: a reference that is not a plan; a plan in a
// closed state (a dropped plan reads cancelled, so it is closed). A held
// plan can be dropped. One audit line (AuditPlanDropped) is written, with
// from, to and reason.
func (s *Store) DropPlan(ref, reason, actor string) (Record, error) {
	reason, err := checkHoldReason(reason)
	if err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.planLocked(ref)
	if err != nil {
		return Record{}, err
	}
	if IsClosed(KindPlan, cur.State) {
		return Record{}, invalid("plan %q is %s, a closed state; it cannot be dropped", cur.ID, cur.State)
	}
	prior, priorHand := cur.State, cur.SetByHand
	if cur.Hold != nil {
		// The plan was held: the earlier state is the one recorded when
		// the hold began, not the deferred state the plan carried.
		prior, priorHand = cur.Hold.PriorState, cur.Hold.PriorSetByHand
	}
	next := cur.clone()
	s.touch(&next)
	next.State = StateCancelled
	next.SetByHand = true
	next.ClosedAt = next.UpdatedAt
	next.Hold = &PlanHold{
		Kind:           HoldKindDropped,
		Reason:         reason,
		Actor:          actor,
		At:             next.UpdatedAt,
		PriorState:     prior,
		PriorSetByHand: priorHand,
	}
	if err := next.validate(); err != nil {
		return Record{}, err
	}
	if err := s.commit(next); err != nil {
		return Record{}, err
	}
	s.audit(AuditPlanDropped, next, map[string]any{
		"from":   string(prior),
		"to":     string(next.State),
		"reason": reason,
	}, actor)
	return next.clone(), nil
}

// ReleasePlanHold ends the hold of the held plan ref resolves to, with a
// saved release reason: it restores the state and set-by-hand mark the plan
// had before the hold began and clears the mark from the record. Without it
// a hold could never end.
//
// It is allowed only for a held plan; a dropped plan or one without a mark is
// refused, and a refusal writes nothing. One audit line
// (AuditPlanReleased) is written; it keeps the release reason.
func (s *Store) ReleasePlanHold(ref, reason, actor string) (Record, error) {
	reason, err := checkHoldReason(reason)
	if err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.planLocked(ref)
	if err != nil {
		return Record{}, err
	}
	if cur.Hold == nil || cur.Hold.Kind != HoldKindHeld {
		return Record{}, invalid("plan %q is not held; there is no hold to release", cur.ID)
	}
	next := cur.clone()
	s.touch(&next)
	next.State = cur.Hold.PriorState
	next.SetByHand = cur.Hold.PriorSetByHand
	next.Hold = nil
	if !IsClosed(KindPlan, next.State) {
		next.ClosedAt = ""
	}
	if err := next.validate(); err != nil {
		return Record{}, err
	}
	if err := s.commit(next); err != nil {
		return Record{}, err
	}
	s.audit(AuditPlanReleased, next, map[string]any{
		"from":   string(cur.State),
		"to":     string(next.State),
		"reason": reason,
	}, actor)
	return next.clone(), nil
}
