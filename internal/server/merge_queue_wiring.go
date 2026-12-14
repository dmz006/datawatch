package server

import (
	"slices"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/planrecords"
)

// Plan ranks are read once, so one ordering sees one priority order.
// An archived plan is not in that list and gives no place.
//
//nolint:unused // the queue runner that calls it lands in the next change
func mergeQueuePlanLookup(st *planrecords.Store) autonomous.MergeQueuePlanLookup {
	if st == nil {
		return nil
	}
	rank := map[string]int{}
	for i, p := range st.Plans("") {
		rank[p.UID] = i + 1
	}
	return func(kind, id string) (autonomous.MergeQueuePlanPlace, bool) {
		var none autonomous.MergeQueuePlanPlace
		planOf := st.PlanOf
		if kind == autonomous.MemberKindAutomation {
			planOf = st.PlanOfAutomation
		}
		ref, ok := planOf(id)
		if !ok || rank[ref.UID] == 0 {
			return none, false
		}
		plan, err := st.Get(ref.UID)
		if err != nil {
			return none, false
		}
		held := plan.Automata
		if kind == autonomous.MemberKindAutomation {
			held = plan.Automations
		}
		return autonomous.MergeQueuePlanPlace{Plan: ref.ID, Rank: rank[ref.UID], Position: slices.Index(held, id) + 1}, true
	}
}
