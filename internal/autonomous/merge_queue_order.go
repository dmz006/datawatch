package autonomous

import (
	"cmp"
	"slices"
	"strings"
)

// Rank is the plan's place in priority order and Position the holder's place in its list, both from 1.
type MergeQueuePlanPlace struct {
	Plan     string
	Rank     int
	Position int
}

// MergeQueuePlanLookup answers for kind MemberKindPRD or MemberKindAutomation.
// It is passed in because this package does not read the plan records.
type MergeQueuePlanLookup func(kind, id string) (MergeQueuePlanPlace, bool)

type MergeQueueItem struct {
	Entry    MergeQueueEntry
	Place    MergeQueuePlanPlace
	WaitsFor []string

	members []int
}

// MergeQueueOrder holds Ready and Waiting each in plan order, so a waiting entry blocks none.
type MergeQueueOrder struct {
	Ready      []MergeQueueItem
	Waiting    []MergeQueueItem
	NotOrdered []MergeQueueEntry
}

type automationTree struct {
	byID   map[string]*Automation
	parent map[string]*Automation
}

func (m *Manager) automationTree() automationTree {
	t := automationTree{byID: map[string]*Automation{}, parent: map[string]*Automation{}}
	for _, a := range m.ListAutomations() {
		t.byID[a.ID] = a
		if a.Status == AutomationCancelled {
			continue
		}
		for _, mem := range a.Members {
			if mem.kind() != MemberKindAutomation {
				continue
			}
			// A finished parent gives way to the one the child is nested in now.
			if cur := t.parent[mem.AutomationID]; cur == nil || cur.Status == AutomationCompleted {
				t.parent[mem.AutomationID] = a
			}
		}
	}
	return t
}

func (m *Manager) OrderMergeQueue(entries []MergeQueueEntry, lookup MergeQueuePlanLookup) MergeQueueOrder {
	var out MergeQueueOrder
	tree := m.automationTree()
	var items []MergeQueueItem
	for _, e := range entries {
		it, ok := m.queueItem(e, tree, lookup)
		if !ok {
			out.NotOrdered = append(out.NotOrdered, e)
			continue
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(a, b MergeQueueItem) int {
		return cmp.Or(
			cmp.Compare(a.Place.Rank, b.Place.Rank),
			cmp.Compare(a.Place.Position, b.Place.Position),
			slices.Compare(a.members, b.members),
			a.Entry.EnteredAt.Compare(b.Entry.EnteredAt),
		)
	})
	for _, it := range items {
		if len(it.WaitsFor) > 0 {
			out.Waiting = append(out.Waiting, it)
		} else {
			out.Ready = append(out.Ready, it)
		}
	}
	return out
}

// queueItem climbs from the Automaton's Automation to its parents: the nearest one a plan
// holds gives the place, and every level can hold the entry back.
func (m *Manager) queueItem(e MergeQueueEntry, tree automationTree, lookup MergeQueuePlanLookup) (MergeQueueItem, bool) {
	it := MergeQueueItem{Entry: e}
	if lookup == nil {
		return it, false
	}
	var a *Automation
	if p, ok := m.store.GetPRD(e.AutomatonID); ok {
		a = m.AutomationForPRD(p)
	}
	isChild := func(mem AutomationMember) bool {
		return mem.kind() == MemberKindPRD && mem.PRDID == e.AutomatonID
	}
	placed := false
	seen := map[string]bool{}
	for ; a != nil && !seen[a.ID]; a = tree.parent[a.ID] {
		seen[a.ID] = true
		i := slices.IndexFunc(a.Members, isChild)
		if i < 0 {
			break
		}
		it.WaitsFor = append(it.WaitsFor, m.unlandedBefore(a, i, tree)...)
		if !placed {
			it.members = append([]int{i}, it.members...)
			it.Place, placed = lookup(MemberKindAutomation, a.ID)
		}
		child := a.ID
		isChild = func(mem AutomationMember) bool {
			return mem.kind() == MemberKindAutomation && mem.AutomationID == child
		}
	}
	if !placed {
		it.Place, placed = lookup(MemberKindPRD, e.AutomatonID)
		it.members = []int{0}
	}
	slices.Sort(it.WaitsFor)
	it.WaitsFor = slices.Compact(it.WaitsFor)
	return it, placed
}

func memberNotStarted(s MemberStatus) bool { return s == "" || s == MemberPending }

func (m *Manager) unlandedBefore(a *Automation, at int, tree automationTree) []string {
	started := !memberNotStarted(a.Members[at].Status)
	next := []AutomationMember{a.Members[at]}
	seen := map[string]bool{a.Members[at].ID: true}
	succ := automationSuccessors(a)
	var out []string
	for len(next) > 0 {
		target := next[0]
		next = next[1:]
		for _, prev := range a.Members {
			if !slices.Contains(succ[prev.ID], target.ID) || seen[prev.ID] {
				continue
			}
			seen[prev.ID] = true
			next = append(next, prev)
			out = append(out, m.unlandedIn(prev, started, tree)...)
		}
	}
	return out
}

// A blocked member can still be resumed, so it is waited for until the Automation goes past it.
// Failed, cancelled, skipped and untaken members have nothing to land.
func (m *Manager) unlandedIn(mem AutomationMember, passed bool, tree automationTree) []string {
	switch mem.Status {
	case MemberFailed, MemberCancelled, MemberSkipped:
		return nil
	case MemberBlocked:
		if passed {
			return nil
		}
	}
	if passed && memberNotStarted(mem.Status) {
		return nil
	}
	switch mem.kind() {
	case MemberKindPRD:
		if mem.PRDID != "" && !m.queueWorkLanded(mem.PRDID) {
			return []string{mem.PRDID}
		}
	case MemberKindAutomation:
		var out []string
		if child := tree.byID[mem.AutomationID]; child != nil {
			for _, c := range child.Members {
				out = append(out, m.unlandedIn(c, !memberNotStarted(mem.Status) && mem.Status != MemberBlocked, tree)...)
			}
		}
		return out
	}
	return nil
}

// A completed Automaton with no branch has nothing to land; kept or dropped work has not landed.
func (m *Manager) queueWorkLanded(id string) bool {
	p, ok := m.store.GetPRD(id)
	if !ok {
		return false
	}
	var landed bool
	m.readLocked(func() {
		landed = landingLanded(p) || hasShippedRecord(p) ||
			(strings.TrimSpace(p.Git.Branch) == "" && (p.Status == PRDCompleted || prdReadsDone(p, false)))
	})
	return landed
}
