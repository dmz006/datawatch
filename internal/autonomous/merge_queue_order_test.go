package autonomous

import (
	"slices"
	"testing"
)

// planStandIn plays the plan record lookup that the web server wires in.
func planStandIn(places map[string]MergeQueuePlanPlace) MergeQueuePlanLookup {
	return func(kind, id string) (MergeQueuePlanPlace, bool) {
		p, ok := places[kind+":"+id]
		return p, ok
	}
}

func queuedAutomata(items []MergeQueueItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Entry.AutomatonID)
	}
	return out
}

func landTarget(t *testing.T, m *Manager, p *PRD) {
	t.Helper()
	p.Git.Branch = "automaton/" + p.ID
	p.Status = PRDCompleted
	p.Landing = &Landing{State: LandingLanded}
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
}

func awaitLanding(t *testing.T, m *Manager, p *PRD) {
	t.Helper()
	p.Git.Branch = "automaton/" + p.ID
	p.Status = PRDCompleted
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
}

func chain(t *testing.T, m *Manager, prds ...*PRD) *Automation {
	t.Helper()
	ids := []string{"m1", "m2", "m3", "m4"}
	var members []AutomationMember
	for i, p := range prds {
		mem := AutomationMember{ID: ids[i], PRDID: p.ID}
		if i+1 < len(prds) {
			mem.OnComplete = ids[i+1]
		}
		members = append(members, mem)
	}
	a, err := m.CreateAutomation(AutomationInput{Name: "chain " + prds[0].ID, Members: members}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Source: landing queue design section 1 "How plan order decides the next entry": plan order, not id text.
func TestQueueOrderFollowsThePlan(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	places := map[string]MergeQueuePlanPlace{
		"prd:aaa": {Plan: "later-plan", Rank: 2, Position: 1},
		"prd:bbb": {Plan: "first-plan", Rank: 1, Position: 2},
		"prd:ccc": {Plan: "first-plan", Rank: 1, Position: 1},
	}
	entries := []MergeQueueEntry{queueEntry("aaa", "t1"), queueEntry("bbb", "t2"), queueEntry("ccc", "t3")}

	got := m.OrderMergeQueue(entries, planStandIn(places))

	if want := []string{"ccc", "bbb", "aaa"}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready = %v, want %v", queuedAutomata(got.Ready), want)
	}
	if got.Ready[0].Place.Plan != "first-plan" || got.Ready[0].Place.Position != 1 {
		t.Errorf("head place = %+v", got.Ready[0].Place)
	}
	if len(got.Waiting) != 0 || len(got.NotOrdered) != 0 {
		t.Errorf("waiting %v, not ordered %v; want none", got.Waiting, got.NotOrdered)
	}
}

// Source: same design section: an entry whose predecessor has not landed waits and does not block the rest.
func TestUnlandedPredecessorWaitsWithoutBlockingTheRest(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 4)
	first, second, third, loose := prds[0], prds[1], prds[2], prds[3]
	a := chain(t, m, first, second, third)
	awaitLanding(t, m, first)
	awaitLanding(t, m, second)
	awaitLanding(t, m, third)
	lookup := planStandIn(map[string]MergeQueuePlanPlace{
		"automation:" + a.ID: {Plan: "p", Rank: 1, Position: 1},
		"prd:" + loose.ID:    {Plan: "p", Rank: 1, Position: 2},
	})
	entries := []MergeQueueEntry{
		queueEntry(loose.ID, "t4"), queueEntry(third.ID, "t3"), queueEntry(second.ID, "t2"),
	}

	got := m.OrderMergeQueue(entries, lookup)

	if want := []string{loose.ID}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready = %v, want %v", queuedAutomata(got.Ready), want)
	}
	if want := []string{second.ID, third.ID}; !slices.Equal(queuedAutomata(got.Waiting), want) {
		t.Fatalf("waiting = %v, want %v", queuedAutomata(got.Waiting), want)
	}
	if want := []string{first.ID}; !slices.Equal(got.Waiting[0].WaitsFor, want) {
		t.Errorf("second waits for %v, want %v", got.Waiting[0].WaitsFor, want)
	}

	landTarget(t, m, first)
	got = m.OrderMergeQueue(entries, lookup)

	if want := []string{second.ID, loose.ID}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready after the first landed = %v, want %v", queuedAutomata(got.Ready), want)
	}
	if want := []string{third.ID}; !slices.Equal(queuedAutomata(got.Waiting), want) {
		t.Errorf("waiting after the first landed = %v, want %v", queuedAutomata(got.Waiting), want)
	}
}

// Source: docs/howto/automation-chains.md: a member can be skipped, and a nested Automation runs as one step of its parent.
func TestQueueOrderLooksThroughSkippedAndNestedMembers(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 3)
	before, inner, skipped := prds[0], prds[1], prds[2]
	child := chain(t, m, inner)
	parent, err := m.CreateAutomation(AutomationInput{Name: "parent", Members: []AutomationMember{
		{ID: "m1", PRDID: before.ID, OnComplete: "m2"},
		{ID: "m2", PRDID: skipped.ID, OnComplete: "m3"},
		{ID: "m3", Kind: MemberKindAutomation, AutomationID: child.ID},
	}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.automations.Update(parent.ID, parent.Version, func(a *Automation) error {
		a.Members[1].Status = MemberSkipped
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	awaitLanding(t, m, before)
	awaitLanding(t, m, inner)
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"automation:" + parent.ID: {Plan: "p", Rank: 1, Position: 1}})
	entries := []MergeQueueEntry{queueEntry(inner.ID, "t2"), queueEntry(before.ID, "t1")}

	got := m.OrderMergeQueue(entries, lookup)

	if want := []string{before.ID}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready = %v, want %v", queuedAutomata(got.Ready), want)
	}
	if len(got.Waiting) != 1 || !slices.Equal(got.Waiting[0].WaitsFor, []string{before.ID}) {
		t.Fatalf("waiting = %+v, want the nested Automaton waiting for %s only", got.Waiting, before.ID)
	}
}

// Source: rules-and-recipes rule 2: only work in an approved plan starts, off-plan work is held.
func TestNoPlanPositionIsNotOrdered(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"prd:planned": {Plan: "p", Rank: 1, Position: 1}})
	entries := []MergeQueueEntry{queueEntry("adrift", "t1"), queueEntry("planned", "t2")}

	got := m.OrderMergeQueue(entries, lookup)

	if want := []string{"planned"}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready = %v, want %v", queuedAutomata(got.Ready), want)
	}
	if len(got.NotOrdered) != 1 || got.NotOrdered[0].AutomatonID != "adrift" {
		t.Fatalf("not ordered = %+v, want adrift", got.NotOrdered)
	}
	if none := m.OrderMergeQueue(entries, nil); len(none.Ready) != 0 || len(none.NotOrdered) != 2 {
		t.Errorf("with no plan records: %+v, want both not ordered", none)
	}
}

// Source: docs/howto/automation-chains.md: a blocked member keeps holding what is later until you resume or skip it.
func TestBlockedPredecessorStillHoldsTheEntry(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 2)
	a := chain(t, m, prds[0], prds[1])
	if _, err := m.automations.Update(a.ID, a.Version, func(x *Automation) error {
		x.Members[0].Status = MemberBlocked
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	awaitLanding(t, m, prds[1])
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"automation:" + a.ID: {Plan: "p", Rank: 1, Position: 1}})

	got := m.OrderMergeQueue([]MergeQueueEntry{queueEntry(prds[1].ID, "t")}, lookup)

	if len(got.Waiting) != 1 || !slices.Equal(got.Waiting[0].WaitsFor, []string{prds[0].ID}) {
		t.Fatalf("ready %v, waiting %v; want the second waiting for the blocked first", queuedAutomata(got.Ready), queuedAutomata(got.Waiting))
	}
}

// Source: landing queue design section 1: only a predecessor with work still to land holds an entry.
func TestArchivedPredecessorWithNothingToLandDoesNotHold(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 2)
	a := chain(t, m, prds[0], prds[1])
	prds[0].Status = PRDCompleted
	if err := m.store.SavePRD(prds[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ArchiveWithOutcome(prds[0].ID, "operator", OutcomeInput{Outcome: OutcomeDelivered, Note: "nothing to merge"}); err != nil {
		t.Fatal(err)
	}
	awaitLanding(t, m, prds[1])
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"automation:" + a.ID: {Plan: "p", Rank: 1, Position: 1}})

	got := m.OrderMergeQueue([]MergeQueueEntry{queueEntry(prds[1].ID, "t")}, lookup)

	if want := []string{prds[1].ID}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready = %v, waiting %v; want %v ready", queuedAutomata(got.Ready), queuedAutomata(got.Waiting), want)
	}
}

// Source: landing queue design section 1: an entry whose predecessor in its Automation has not landed waits.
// planStandIn replaces the plan records and statuses are set directly; real run: the first queue pass over a nested chain.
func TestRunningNestedAutomationStillHoldsTheEntry(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 2)
	child := chain(t, m, prds[0])
	parent, err := m.CreateAutomation(AutomationInput{Name: "parent", Members: []AutomationMember{
		{ID: "m1", Kind: MemberKindAutomation, AutomationID: child.ID, OnComplete: "m2"},
		{ID: "m2", PRDID: prds[1].ID},
	}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.automations.Update(parent.ID, parent.Version, func(a *Automation) error {
		a.Members[0].Status = MemberRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	awaitLanding(t, m, prds[1])
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"automation:" + parent.ID: {Plan: "p", Rank: 1, Position: 1}})

	got := m.OrderMergeQueue([]MergeQueueEntry{queueEntry(prds[1].ID, "t")}, lookup)

	if len(got.Waiting) != 1 || !slices.Equal(got.Waiting[0].WaitsFor, []string{prds[0].ID}) {
		t.Fatalf("ready %v, waiting %v; want the second waiting for the nested first", queuedAutomata(got.Ready), queuedAutomata(got.Waiting))
	}
}

// Source: landing queue design section 1: only unlanded work holds a later entry; an untaken member has none.
func TestCompletedNestedAutomationDoesNotHoldForAMemberItNeverStarted(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	prds := makeAutomationMemberPRDs(t, m, 3)
	child := chain(t, m, prds[0], prds[2])
	prds[0].Status = PRDCompleted
	if err := m.store.SavePRD(prds[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := m.automations.Update(child.ID, child.Version, func(a *Automation) error {
		a.Members[0].Status = MemberCompleted
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	parent, err := m.CreateAutomation(AutomationInput{Name: "parent", Members: []AutomationMember{
		{ID: "m1", Kind: MemberKindAutomation, AutomationID: child.ID, OnComplete: "m2"},
		{ID: "m2", PRDID: prds[1].ID},
	}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.automations.Update(parent.ID, parent.Version, func(a *Automation) error {
		a.Members[0].Status = MemberCompleted
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	awaitLanding(t, m, prds[1])
	lookup := planStandIn(map[string]MergeQueuePlanPlace{"automation:" + parent.ID: {Plan: "p", Rank: 1, Position: 1}})

	got := m.OrderMergeQueue([]MergeQueueEntry{queueEntry(prds[1].ID, "t")}, lookup)

	if want := []string{prds[1].ID}; !slices.Equal(queuedAutomata(got.Ready), want) {
		t.Fatalf("ready %v, waiting %v; want %v ready", queuedAutomata(got.Ready), queuedAutomata(got.Waiting), want)
	}
}
