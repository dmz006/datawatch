package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/planrecords"
)

// Source: docs/howto/automata-timeline.md, release plans filter.

type timelineReleaseBody struct {
	Plans []autonomous.TimelineReleasePlan `json:"release_plans"`
}

func (x *releaseRows) chart(query string) (map[string]json.RawMessage, []autonomous.TimelineReleasePlan) {
	x.t.Helper()
	rec := httptest.NewRecorder()
	x.s.handleAutonomousTimeline(rec, httptest.NewRequest(http.MethodGet, "/api/autonomous/timeline"+query, nil))
	if rec.Code != http.StatusOK {
		x.t.Fatalf("chart %q = %d %s", query, rec.Code, rec.Body.String())
	}
	var keys map[string]json.RawMessage
	var body timelineReleaseBody
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil {
		x.t.Fatal(err)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		x.t.Fatal(err)
	}
	return keys, body.Plans
}

func (x *releaseRows) wantPlan(got []autonomous.TimelineReleasePlan, ids ...string) {
	x.t.Helper()
	if len(got) != 1 {
		x.t.Fatalf("release plans = %+v, want one", got)
	}
	p := got[0]
	if p.ID != x.plan.ID || p.Title != "Release ten" || p.Release != "10.0" || p.State == "" {
		x.t.Errorf("plan = %+v", p)
	}
	have := slices.Clone(p.AutomatonIDs)
	if sortedIDs(have...) != sortedIDs(ids...) {
		x.t.Errorf("plan Automata = %v, want %v", p.AutomatonIDs, ids)
	}
}

func TestTimelineReleaseOffReadsNoPlanData(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	reads := 0
	x.s.timelineReleasePlans = func(res autonomous.TimelineResult) []autonomous.TimelineReleasePlan {
		reads++
		return x.s.releasePlansInChart(res)
	}
	off, _ := x.chart("")
	no, _ := x.chart("?release_plans=false")
	if reads != 0 {
		t.Fatalf("filter off read plan data %d times", reads)
	}
	on, _ := x.chart("?release_plans=true")
	if reads != 1 {
		t.Fatalf("filter on read plan data %d times, want 1", reads)
	}
	for name, body := range map[string]map[string]json.RawMessage{"no parameter": off, "false": no} {
		if _, has := body["release_plans"]; has || len(body) != 3 {
			t.Errorf("%s: body keys changed: %v", name, body)
		}
		for _, k := range []string{"projects", "counts"} {
			if string(body[k]) != string(on[k]) {
				t.Errorf("%s: %s differs from the filtered answer", name, k)
			}
		}
	}
}

func TestTimelineReleaseListsAutomataHeldThroughAnAutomationOrDirectly(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	_, plans := x.chart("?release_plans=true")
	x.wantPlan(plans, x.started, x.never)

	if _, err := x.st.AttachAutomaton(x.plan.ID, x.loose, planrecords.LinkInfo{Title: "stored", State: "completed"}); err != nil {
		t.Fatal(err)
	}
	_, plans = x.chart("?release_plans=true")
	x.wantPlan(plans, x.started, x.never, x.loose)
}

func TestTimelineReleaseOtherFiltersNarrowThePlans(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	_, plans := x.chart("?release_plans=true&automaton=" + x.started)
	x.wantPlan(plans, x.started)

	keys, _ := x.chart("?release_plans=true&automaton=" + x.loose)
	if got := string(keys["release_plans"]); got != "[]" {
		t.Errorf("a plan with none in the chart must not be listed: %q", got)
	}
}

func TestTimelineReleaseArchivedPlanAndRecordsOffAddNothing(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	if _, err := x.st.Archive(x.plan.ID, "done with it", "operator"); err != nil {
		t.Fatal(err)
	}
	keys, _ := x.chart("?release_plans=true")
	if got := string(keys["release_plans"]); got != "[]" {
		t.Errorf("an archived plan is listed: %q", got)
	}

	off := false
	x.s.cfg.Autonomous.PlanRecords.Enabled = &off
	keys, _ = x.chart("?release_plans=true")
	if got, has := keys["release_plans"]; has {
		t.Errorf("plan records off added %q", got)
	}
}
