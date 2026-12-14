package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/planrecords"
)

// An Automation chain under a release plan, and one Automaton nothing holds.
type releaseRows struct {
	t    *testing.T
	s    *Server
	mgr  *autonomous.Manager
	st   *planrecords.Store
	mux  *http.ServeMux
	plan planrecords.Record

	chain                 string
	started, never, loose string
	start, end            time.Time
}

func newReleaseRows(t *testing.T) *releaseRows {
	t.Helper()
	r := newPlanRecordsRig(t)
	_, mgr := newAutomationRESTServer(t, t.TempDir())
	r.s.autonomousMgr = newTestAPI(mgr)
	x := &releaseRows{t: t, s: r.s, mgr: mgr, st: r.store, mux: http.NewServeMux(),
		start: time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)}
	x.end = x.start.Add(3 * time.Hour)
	mk := func(started bool) string {
		p, err := mgr.Store().CreatePRD("spec", r.dir, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		task := autonomous.Task{ID: p.ID + "-k", Title: "task", Status: autonomous.TaskCompleted}
		if started {
			task.StartedAt, task.CompletedAt = &x.start, &x.end
		}
		p.Status = autonomous.PRDCompleted
		p.Story = []autonomous.Story{{ID: p.ID + "-s", Tasks: []autonomous.Task{task}}}
		if err := mgr.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	x.started, x.never, x.loose = mk(true), mk(false), mk(false)
	a, err := mgr.CreateAutomation(autonomous.AutomationInput{Name: "Held chain",
		Members: []autonomous.AutomationMember{{PRDID: x.started}, {PRDID: x.never}}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	x.chain = a.ID
	x.plan, err = r.store.Create(planrecords.Record{Kind: planrecords.KindPlan, Project: "datawatch", Title: "Release ten",
		PlanKind: planrecords.PlanKindRelease, Release: "10.0", Order: 1})
	if err != nil {
		t.Fatal(err)
	}
	x.mux.HandleFunc("GET /api/projects/{name}/timeline", r.s.handleProjectTimeline)
	x.mux.HandleFunc("GET /api/projects/{name}/rollup", r.s.handleProjectRollup)
	x.mux.HandleFunc("GET /api/plans/unattributed", r.s.handlePlansUnattributed)
	return x
}

func (x *releaseRows) holdChain() {
	x.t.Helper()
	if _, err := x.st.AttachAutomation(x.plan.ID, x.chain, planrecords.LinkInfo{Title: "stored", State: "completed"}); err != nil {
		x.t.Fatal(err)
	}
}

func (x *releaseRows) get(path string, out any) int {
	x.t.Helper()
	rec := httptest.NewRecorder()
	x.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			x.t.Fatal(err)
		}
	}
	return rec.Code
}

func (x *releaseRows) timeline(query string) projectTimeline {
	x.t.Helper()
	var out projectTimeline
	if code := x.get("/api/projects/datawatch/timeline"+query, &out); code != http.StatusOK {
		x.t.Fatalf("timeline %q = %d", query, code)
	}
	return out
}

func sortedIDs(ids ...string) string {
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

// The four places that say which Automata no release plan holds.
func (x *releaseRows) withoutAPlan(want ...string) {
	x.t.Helper()
	var group []string
	for _, row := range x.timeline("?level=automata&parent=none").Rows {
		group = append(group, row.ID)
	}
	if got := sortedIDs(group...); got != sortedIDs(want...) {
		x.t.Errorf("Automata with no plan = %q, want %q", got, sortedIDs(want...))
	}
	count := 0
	for _, row := range x.timeline("").Rows {
		if row.Kind == timelineKindUnassigned {
			count = row.ChildrenCount
		}
	}
	if count != len(want) {
		x.t.Errorf("the no-plan row counts %d, want %d", count, len(want))
	}
	var list struct {
		Automata []struct {
			ID string `json:"id"`
		} `json:"automata"`
	}
	if code := x.get("/api/plans/unattributed?project=datawatch", &list); code != http.StatusOK {
		x.t.Fatalf("unattributed = %d", code)
	}
	var listed []string
	for _, row := range list.Automata {
		listed = append(listed, row.ID)
	}
	if got := sortedIDs(listed...); got != sortedIDs(want...) {
		x.t.Errorf("unattributed list = %q, want %q", got, sortedIDs(want...))
	}
	if n, ok := x.s.unattributedAutomata("datawatch"); !ok || n != len(want) {
		x.t.Errorf("unattributed count = %d %v, want %d", n, ok, len(want))
	}
	var rollup struct {
		Unassigned struct {
			Automata []struct {
				ID string `json:"id"`
			} `json:"automata"`
		} `json:"unassigned"`
	}
	if code := x.get("/api/projects/datawatch/rollup", &rollup); code != http.StatusOK {
		x.t.Fatalf("rollup = %d", code)
	}
	var rolled []string
	for _, row := range rollup.Unassigned.Automata {
		rolled = append(rolled, row.ID)
	}
	if got := sortedIDs(rolled...); got != sortedIDs(want...) {
		x.t.Errorf("rollup unassigned = %q, want %q", got, sortedIDs(want...))
	}
}

// Source: docs/datawatch-definitions.md, Unattributed Automaton: held directly or through an Automation the plan holds.
func TestReleaseRowsAutomatonHeldThroughAnAutomationListsOnce(t *testing.T) {
	x := newReleaseRows(t)
	x.withoutAPlan(x.started, x.never, x.loose)
	x.holdChain()
	x.withoutAPlan(x.loose)

	items := x.timeline("?level=automata&parent=" + x.plan.ID).Rows
	if len(items) != 1 || items[0].ID != x.chain || items[0].ChildrenCount != 2 {
		t.Fatalf("plan items = %+v, want the Automation with both Automata", items)
	}
}

// Source: docs/datawatch-definitions.md, Project membership: the Automaton's own Automation link, else the member list.
func TestReleaseRowsAutomationMembershipIsTheTimelinesRule(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	// One member is known only by the member list, one Automaton only by its own link.
	byList, ok := x.mgr.Store().GetPRD(x.started)
	if !ok {
		t.Fatal("no record")
	}
	byList.AutomationID = ""
	if err := x.mgr.Store().SavePRD(byList); err != nil {
		t.Fatal(err)
	}
	byLink, ok := x.mgr.Store().GetPRD(x.loose)
	if !ok {
		t.Fatal("no record")
	}
	byLink.AutomationID = x.chain
	if err := x.mgr.Store().SavePRD(byLink); err != nil {
		t.Fatal(err)
	}
	x.withoutAPlan()
}

// Source: ruling on card B1-01: the plan holding an Automaton is its own release plan first, else its Automation's.
func TestReleaseRowsOwnLinkComesBeforeTheAutomations(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	holder := func() string {
		ref, ok := x.s.releaseHolderFunc()(x.never)
		if !ok {
			return ""
		}
		return ref.ID
	}
	ordinary := mustPlan(t, x.st, "Ordinary", 2, "")
	attach(t, x.st, ordinary.ID, x.never, planrecords.LinkInfo{})
	if got := holder(); got != x.plan.ID {
		t.Errorf("linked to an ordinary plan, held by %q, want the Automation's release plan", got)
	}
	own, err := x.st.Create(planrecords.Record{Kind: planrecords.KindPlan, Project: "datawatch", Title: "Release eleven",
		PlanKind: planrecords.PlanKindRelease, Release: "11.0", Order: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.st.DetachAutomaton(x.never); err != nil {
		t.Fatal(err)
	}
	attach(t, x.st, own.ID, x.never, planrecords.LinkInfo{})
	if got := holder(); got != own.ID {
		t.Errorf("held by %q, want its own release plan %q", got, own.ID)
	}
}

// Source: ruling on card B1-01: an archived release plan holds nothing.
func TestReleaseRowsArchivedPlanDoesNotHoldThroughAnAutomation(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	x.withoutAPlan(x.loose)
	if _, err := x.st.Archive(x.plan.ID, "done with it", "operator"); err != nil {
		t.Fatal(err)
	}
	x.withoutAPlan(x.started, x.never, x.loose)
}

// Source: design 2026-11-27 B: items with no start date are listed without a bar.
func TestReleaseRowsNeverStartedHasNoBarWhenTheAutomationIsAlsoAPlan(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	x.s.cfg.Projects["datawatch"] = config.ProjectConfigEntry{Dir: x.s.cfg.Projects["datawatch"].Dir,
		Arcs: []config.ProjectArc{{AutomationID: x.chain}}}
	bars := func(query string) (map[string]timelineRow, int) {
		out := x.timeline(query)
		rows := map[string]timelineRow{}
		for _, row := range out.Rows {
			rows[row.ID] = row
		}
		if len(rows) != 2 {
			t.Fatalf("%q rows = %+v", query, out.Rows)
		}
		return rows, len(out.Edges)
	}
	noBar := func(row timelineRow) bool {
		return row.Start == nil && row.End == nil && row.First == nil && row.Last == nil && !row.Running
	}

	outside, _ := bars("?level=automata&parent=" + x.chain)
	if outside[x.never].Start == nil || outside[x.never].End == nil {
		t.Errorf("outside a release plan the row keeps its created time: %+v", outside[x.never])
	}
	inside, edges := bars("?level=automata&parent=" + x.chain + "&release_plan=" + x.plan.ID)
	if !noBar(inside[x.never]) {
		t.Errorf("never started inside a release plan has a bar: %+v", inside[x.never])
	}
	if s := inside[x.started]; s.Start == nil || !s.Start.Equal(x.start) || s.End == nil || !s.End.Equal(x.end) {
		t.Errorf("started item = %+v", s)
	}
	if edges != 1 {
		t.Errorf("%d chain edges, want 1", edges)
	}
}

// Source: docs/datawatch-definitions.md, Project timeline: release_plan says which release plan the Automation was opened in.
func TestReleaseRowsReleasePlanMustHoldTheAutomation(t *testing.T) {
	x := newReleaseRows(t)
	x.holdChain()
	other, err := x.st.Create(planrecords.Record{Kind: planrecords.KindPlan, Project: "datawatch", Title: "Release eleven",
		PlanKind: planrecords.PlanKindRelease, Release: "11.0", Order: 2})
	if err != nil {
		t.Fatal(err)
	}
	x.s.cfg.Projects["datawatch"] = config.ProjectConfigEntry{Dir: x.s.cfg.Projects["datawatch"].Dir,
		Arcs: []config.ProjectArc{{AutomationID: x.chain}}}
	var out projectTimeline
	for _, id := range []string{"nope", other.ID} {
		path := "/api/projects/datawatch/timeline?level=automata&parent=" + x.chain + "&release_plan=" + id
		if code := x.get(path, &out); code != http.StatusNotFound {
			t.Errorf("release_plan=%s = %d, want 404", id, code)
		}
	}
}
