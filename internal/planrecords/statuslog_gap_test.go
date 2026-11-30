package planrecords

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// TestPlanStateChangeLogged proves that a plan whose state changes gets one
// status entry in the attached history log, with the old and new state as
// its values. Removing that append from recordSaved makes this test fail.
func TestPlanStateChangeLogged(t *testing.T) {
	st, lg := openHistoryStore(t)

	rec, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "moving"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	before := len(historyOf(t, lg, rec.ID))

	next := StateInProgress
	if rec.State == next {
		next = StateDone
	}
	if _, err := st.Update(rec.ID, Patch{State: &next}); err != nil {
		t.Fatalf("Update state: %v", err)
	}

	entries := historyOf(t, lg, rec.ID)
	if len(entries) != before+1 {
		t.Fatalf("state change added %d history entries, want exactly 1", len(entries)-before)
	}
	last := entries[len(entries)-1]
	if last.Type != statuslog.TypeStatus || last.Level != statuslog.LevelPlan || last.ObjectID != rec.ID {
		t.Fatalf("state change entry = %+v, want a plan status entry for %q", last, rec.ID)
	}
	if last.OldValue != string(rec.State) || last.NewValue != string(next) {
		t.Fatalf("state change entry = %q -> %q, want %q -> %q", last.OldValue, last.NewValue, rec.State, next)
	}
}

// TestThemeItemOrderChangeLogged proves that reordering the items of one kind
// inside a release plan's theme appends one order entry whose list is
// "theme_items". Removing that branch from recordSaved makes this test fail.
func TestThemeItemOrderChangeLogged(t *testing.T) {
	st, lg := openHistoryStore(t)

	r, err := st.Create(Record{Kind: KindPlan, Project: "demo", PlanKind: PlanKindRelease, Release: "v9.121", Title: "release"})
	if err != nil {
		t.Fatalf("Create release: %v", err)
	}
	for _, id := range []string{"aaaa0001", "aaaa0002"} {
		if _, err := st.AttachAutomaton(r.ID, id, LinkInfo{Title: "Auto " + id, State: "running"}); err != nil {
			t.Fatalf("AttachAutomaton %s: %v", id, err)
		}
	}
	plan, th, err := st.CreateTheme(r.ID, "core")
	if err != nil {
		t.Fatalf("CreateTheme: %v", err)
	}
	if _, err := st.PlaceInTheme(plan.ID, th.ID, ItemAutomaton, "aaaa0001"); err != nil {
		t.Fatalf("PlaceInTheme 0001: %v", err)
	}
	if _, err := st.PlaceInTheme(plan.ID, th.ID, ItemAutomaton, "aaaa0002"); err != nil {
		t.Fatalf("PlaceInTheme 0002: %v", err)
	}

	countTheme := func() int {
		n := 0
		for _, e := range historyOf(t, lg, r.ID) {
			if e.Type == statuslog.TypeOrder && string(e.Detail) != "" && strings.Contains(string(e.Detail), `"list":"theme_items"`) {
				n++
			}
		}
		return n
	}
	before := countTheme()

	if _, err := st.ReorderThemeItems(r.ID, th.ID, ItemAutomaton, []string{"aaaa0002", "aaaa0001"}); err != nil {
		t.Fatalf("ReorderThemeItems: %v", err)
	}
	if got := countTheme(); got != before+1 {
		t.Fatalf("reordering theme items added %d theme_items order entries, want exactly 1", got-before)
	}
}
