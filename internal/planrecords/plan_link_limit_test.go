package planrecords

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Source: 02-design.md order of work, row 4, "the plan limit raised to 2000"; ledger 07-F069.
func TestPlanTakes2000LinkedItemsAndRefuses2001(t *testing.T) {
	plan := func(n int) *Record {
		r := &Record{ID: "big-plan", Kind: KindPlan, Project: "p", State: StatePlanned, Title: "Big plan"}
		for i := 0; i < n; i++ {
			r.Automata = append(r.Automata, fmt.Sprintf("a-%04d", i))
		}
		return r
	}
	if err := plan(2000).validate(); err != nil {
		t.Fatalf("a plan of 2000 Automata is refused: %v", err)
	}
	err := plan(2001).validate()
	if err == nil || !strings.Contains(err.Error(), "too many automata") {
		t.Fatalf("a plan of 2001 Automata: got %v, want a 'too many automata' refusal", err)
	}

	f := loadPlansFixture(t)
	s := writeLargeStore(t, f, 1, 2000, 0, 0)
	start := time.Now()
	_, page, total, perr := s.PlanAutomataPage("plan-0001", Page{Limit: 50, Offset: 1950})
	t.Logf("PlanAutomataPage on a 2000-item plan took %v", time.Since(start))
	if perr != nil || total != 2000 || len(page) != 50 {
		t.Fatalf("last page of a 2000-item plan: %v total %d len %d", perr, total, len(page))
	}
}
