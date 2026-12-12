package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/planrecords"
)

// Source: design 2026-11-27 B: a release plan is a group you open to see its themes and items, loaded when opened.
func TestProjectTimeline_AutomationItemOfAReleasePlanOpens(t *testing.T) {
	r := newPlanRecordsRig(t)
	_, mgr := newAutomationRESTServer(t, t.TempDir())
	r.s.autonomousMgr = newTestAPI(mgr)
	start := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	mk := func(task autonomous.Task) string {
		p, err := mgr.Store().CreatePRD("spec", r.dir, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		p.Status = autonomous.PRDCompleted
		p.Story = []autonomous.Story{{ID: p.ID + "-s", Tasks: []autonomous.Task{task}}}
		if err := mgr.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	started := mk(autonomous.Task{ID: "k1", Title: "task", Status: autonomous.TaskCompleted, StartedAt: &start, CompletedAt: &end})
	never := mk(autonomous.Task{ID: "k2", Title: "task", Status: autonomous.TaskCompleted})
	a, err := mgr.CreateAutomation(autonomous.AutomationInput{Name: "Held chain",
		Members: []autonomous.AutomationMember{{PRDID: started}, {PRDID: never}}}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	st, err := planrecords.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := st.Create(planrecords.Record{Kind: planrecords.KindPlan, Project: "datawatch", Title: "Release ten",
		PlanKind: planrecords.PlanKindRelease, Release: "10.0", Order: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttachAutomation(plan.ID, a.ID, planrecords.LinkInfo{Title: "stored", State: "completed"}); err != nil {
		t.Fatal(err)
	}
	r.s.SetPlanRecords(st)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects/{name}/timeline", r.s.handleProjectTimeline)
	get := func(query string) projectTimeline {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/datawatch/timeline"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %q = %d: %s", query, rec.Code, rec.Body.String())
		}
		var out projectTimeline
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	spanned := func(row timelineRow) bool {
		return row.Start != nil && row.Start.Equal(start) && row.End != nil && row.End.Equal(end)
	}

	items := get("?level=automata&parent=" + plan.ID)
	if len(items.Rows) != 1 {
		t.Fatalf("plan items = %+v", items.Rows)
	}
	held := items.Rows[0]
	if held.Kind != "automation" || held.ID != a.ID || held.Title != "Held chain" || held.State != "completed" ||
		!held.HasChildren || held.ChildrenCount != 2 || held.Status != tlStatusCompleted || !spanned(held) {
		t.Fatalf("Automation item = %+v", held)
	}

	members := func() map[string]timelineRow {
		out := map[string]timelineRow{}
		for _, row := range get("?level=automata&parent=" + a.ID).Rows {
			out[row.ID] = row
		}
		if len(out) != 2 {
			t.Fatalf("members = %+v", out)
		}
		return out
	}
	m := members()
	if !spanned(m[started]) || m[never].Start != nil || m[never].End != nil || m[never].First != nil || m[never].Last != nil {
		t.Fatalf("Automation members = %+v", m)
	}
	if edges := get("?level=automata&parent=" + a.ID).Edges; len(edges) != 1 {
		t.Fatalf("chain edges between the members = %+v", edges)
	}

}

// Source: project_timeline.go membership rule: PRD.AutomationID, else the Automation whose members include it.
func TestProjectTimeline_ReleasePlanAutomationListsMembersByItsMemberList(t *testing.T) {
	out := tlBuild(t, timelineInput{
		Level: "automata", Parent: "r10",
		Entries:     []autonomous.SummaryEntry{{ID: "a1", Title: "Alpha", Status: autonomous.PRDCompleted}},
		Automations: []*autonomous.Automation{{ID: "c1", Name: "Chain", Members: []autonomous.AutomationMember{{PRDID: "a1"}}}},
		Releases:    []planrecords.Summary{{UID: "u10", ID: "r10", Title: "10.0"}},
		PlanItems: func(string) (planrecords.ThemesView, error) {
			return planrecords.ThemesView{Unplaced: []planrecords.ThemeItem{{Kind: planrecords.ItemAutomation, ID: "c1"}}}, nil
		},
	})
	if len(out.Rows) != 1 || out.Rows[0].ChildrenCount != 1 {
		t.Fatalf("Automation item = %+v, want one Automaton under it", out.Rows)
	}
}

// Source: design 2026-11-27 B: a release plan is a group with its own state, holding its items and the chain between them.
func TestProjectTimeline_ReleasePlanStateTemplatesAndChainEdges(t *testing.T) {
	in := timelineInput{
		Entries: []autonomous.SummaryEntry{
			{ID: "a1", Status: autonomous.PRDDraft}, {ID: "a2", Status: autonomous.PRDDraft},
			{ID: "tpl", Status: autonomous.PRDDraft, IsTemplate: true},
		},
		Automations: []*autonomous.Automation{{ID: "c1", Members: []autonomous.AutomationMember{
			{ID: "m1", PRDID: "a1", OnComplete: "m2"}, {ID: "m2", PRDID: "a2"}}}},
		Releases: []planrecords.Summary{
			{UID: "u1", ID: "shipped", Title: "10.0", State: planrecords.StateShipped},
			{UID: "u2", ID: "dropped", Title: "10.1", State: planrecords.StateCancelled},
		},
		PlanItems: func(string) (planrecords.ThemesView, error) {
			return planrecords.ThemesView{Unplaced: []planrecords.ThemeItem{
				{Kind: planrecords.ItemAutomaton, ID: "a1"}, {Kind: planrecords.ItemAutomaton, ID: "a2"},
				{Kind: planrecords.ItemAutomaton, ID: "tpl"}}}, nil
		},
	}
	top := tlBuild(t, in).Rows
	if r := tlRow(t, top, "shipped"); r.Status != tlStatusCompleted || r.ChildrenCount != 2 {
		t.Fatalf("shipped plan row = %+v, want completed over 2 items", r)
	}
	if r := tlRow(t, top, "dropped"); r.Status != tlStatusCancelled {
		t.Fatalf("cancelled plan row = %+v", r)
	}
	in.Level, in.Parent = "automata", "shipped"
	out := tlBuild(t, in)
	if len(out.Rows) != 2 || len(out.Edges) != 1 {
		t.Fatalf("items = %+v edges = %+v, want the two items and the chain between them", out.Rows, out.Edges)
	}
}
