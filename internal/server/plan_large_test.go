package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/planrecords"
)

const largePlanID = "release-ten-large"

func writeLargePlan(t *testing.T, dir string, ids []string, themes int) *planrecords.Store {
	t.Helper()
	rec := planrecords.Record{ID: largePlanID, UID: "11111111-2222-3333-4444-555555555555", Kind: planrecords.KindPlan,
		Project: "datawatch", State: planrecords.StateInProgress, Title: "Release ten", PlanKind: planrecords.PlanKindRelease,
		Release: "10.0", Order: 1, CreatedAt: "2026-11-01T00:00:00Z", UpdatedAt: "2026-11-01T00:00:00Z",
		Automata: ids, LinkInfo: map[string]planrecords.LinkInfo{}}
	for _, id := range ids {
		rec.LinkInfo["automaton:"+id] = planrecords.LinkInfo{Title: "stored title of " + id, State: "completed"}
	}
	placed := len(ids) - len(ids)/10
	per := (placed + themes - 1) / themes
	for i := 0; i < themes; i++ {
		lo, hi := min(i*per, placed), min((i+1)*per, placed)
		rec.Themes = append(rec.Themes, planrecords.Theme{ID: fmt.Sprintf("theme-%d", i), Name: fmt.Sprintf("Theme %d", i),
			Order: i + 1, Automata: ids[lo:hi]})
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	planDir := filepath.Join(dir, "plan-records", "plan")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planDir, rec.UID+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := planrecords.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if skipped := st.Skipped(); len(skipped) > 0 {
		t.Fatalf("the store refused the %d-item plan: %v", len(ids), skipped)
	}
	return st
}

// Source: design 2026-11-27 A, plans hold 2000 items and the timeline loads one level at a time.
func TestPlanHolds2000AndTimelineLoadsByLevel(t *testing.T) {
	t.Run("limit", testPlanHolds2000)
	t.Run("timeline", testTimelineLoadsReleasePlanByLevel)
}

func testPlanHolds2000(t *testing.T) {
	dir := t.TempDir()
	st, err := planrecords.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan := mustPlan(t, st, "Big release", 1, "")
	for i := 0; i < 2000; i++ {
		if _, err := st.AttachAutomaton(plan.ID, fmt.Sprintf("a-%04d", i), planrecords.LinkInfo{}); err != nil {
			t.Fatalf("item %d of 2000 refused: %v", i+1, err)
		}
	}
	_, err = st.AttachAutomaton(plan.ID, "a-2000", planrecords.LinkInfo{})
	if err == nil || !strings.Contains(err.Error(), "too many automata (max 2000)") {
		t.Fatalf("item 2001: err = %v, want a refusal at 2000", err)
	}
	again, err := planrecords.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := again.Get(plan.ID)
	if err != nil || len(got.Automata) != 2000 {
		t.Fatalf("after reopen: %d items, err %v", len(got.Automata), err)
	}
}

func testTimelineLoadsReleasePlanByLevel(t *testing.T) {
	r := newPlanRecordsRig(t)
	_, mgr := newAutomationRESTServer(t, t.TempDir())
	r.s.autonomousMgr = newTestAPI(mgr)
	start := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	mk := func(dir string, status autonomous.PRDStatus, task autonomous.Task) string {
		p, err := mgr.Store().CreatePRD("spec", dir, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		p.Status = status
		p.Story = []autonomous.Story{{ID: p.ID + "-s", Tasks: []autonomous.Task{task}}}
		if err := mgr.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	started := mk(r.dir, autonomous.PRDCompleted, autonomous.Task{ID: "k1", Title: "task", Status: autonomous.TaskCompleted, StartedAt: &start, CompletedAt: &end})
	// Another folder: the release plan, not the folder, puts it in this timeline.
	elsewhere := mk("/srv/elsewhere", autonomous.PRDCompleted, autonomous.Task{ID: "k2", Title: "task", Status: autonomous.TaskCompleted})
	ids := []string{started, elsewhere}
	for i := len(ids); i < 2000; i++ {
		ids = append(ids, fmt.Sprintf("gone-%04d", i))
	}
	data := t.TempDir()
	st := writeLargePlan(t, data, ids, 4)
	r.s.SetPlanRecords(st)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects/{name}/timeline", r.s.handleProjectTimeline)
	get := func(query string, want int) (projectTimeline, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/datawatch/timeline"+query, nil))
		if rec.Code != want {
			t.Fatalf("GET %q = %d, want %d: %s", query, rec.Code, want, rec.Body.String())
		}
		var out projectTimeline
		if want == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out, rec.Body.String()
	}
	reads := mgr.Store().RecordReadCalls()

	top, raw := get("", http.StatusOK)
	if len(top.Rows) != 1 {
		t.Fatalf("top level rows = %+v, want the release plan alone", top.Rows)
	}
	g := top.Rows[0]
	if g.Kind != "release_plan" || g.ID != largePlanID || g.Title != "Release ten" || g.Release != "10.0" ||
		!g.HasChildren || g.ChildrenCount != 2000 {
		t.Fatalf("release plan row = %+v", g)
	}
	if g.Start == nil || !g.Start.Equal(start) || g.End == nil || !g.End.Equal(end) {
		t.Fatalf("release plan span = %v to %v, want the started item's only", g.Start, g.End)
	}
	if strings.Contains(raw, started) || strings.Contains(raw, "gone-") || strings.Contains(raw, "theme-0") || len(raw) > 2000 {
		t.Fatalf("top level carries items or themes (%d bytes): %.600s", len(raw), raw)
	}

	var got []string
	query := "?level=automata&parent=" + largePlanID + "&limit=200"
	for page, cursor := 0, ""; ; page++ {
		if page > 10 {
			t.Fatal("paging does not end")
		}
		out, _ := get(query+cursor, http.StatusOK)
		if out.Total != 2000 || len(out.Rows) != 200 {
			t.Fatalf("page %d: total %d, rows %d", page, out.Total, len(out.Rows))
		}
		if len(out.Themes) != 4 || out.Themes[0] != (timelineTheme{ID: "theme-0", Name: "Theme 0", Items: 450}) {
			t.Fatalf("themes = %+v", out.Themes)
		}
		for _, row := range out.Rows {
			got = append(got, row.ID)
		}
		if page == 0 {
			a, b, c := out.Rows[0], out.Rows[1], out.Rows[2]
			if a.ID != started || a.Theme != "theme-0" || a.Start == nil || a.End == nil || !a.HasChildren {
				t.Fatalf("started item = %+v", a)
			}
			if b.ID != elsewhere || b.Start != nil || b.End != nil || b.First != nil || b.Last != nil || b.Running || b.Status != tlStatusCompleted {
				t.Fatalf("item with no start date must have no bar: %+v", b)
			}
			if c.Kind != timelineKindAutomaton || c.Title != "stored title of gone-0002" || c.Status != tlStatusCompleted || c.Start != nil || c.HasChildren {
				t.Fatalf("item with no Automaton record = %+v", c)
			}
		}
		if !out.HasMore {
			if last := out.Rows[len(out.Rows)-1]; last.Theme != "" {
				t.Fatalf("items in no theme come last, got %+v", last)
			}
			break
		}
		cursor = "&cursor=" + out.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(ids, ",") {
		t.Fatalf("pages returned %d items, not the plan's 2000 in theme order", len(got))
	}
	if n := mgr.Store().RecordReadCalls() - reads; n != 0 {
		t.Fatalf("the release plan levels loaded %d item records, want 0", n)
	}

	if tasks, _ := get("?level=tasks&automaton="+elsewhere, http.StatusOK); len(tasks.Rows) != 1 {
		t.Fatalf("tasks of a plan item = %+v", tasks.Rows)
	}

	if _, err := st.Archive(largePlanID, "done with it", "operator"); err != nil {
		t.Fatal(err)
	}
	if out, _ := get("", http.StatusOK); len(out.Rows) != 1 || out.Rows[0].Kind != timelineKindUnassigned {
		t.Fatalf("an archived release plan is not a group: %+v", out.Rows)
	}
	get("?level=automata&parent="+largePlanID, http.StatusNotFound)
	get("?level=tasks&automaton="+elsewhere, http.StatusNotFound)
	if _, err := st.Restore(largePlanID, "operator"); err != nil {
		t.Fatal(err)
	}

	off := false
	r.s.cfg.Autonomous.PlanRecords.Enabled = &off
	if out, _ := get("", http.StatusOK); len(out.Rows) != 1 || out.Rows[0].Kind != timelineKindUnassigned {
		t.Fatalf("plan records off: rows = %+v", out.Rows)
	}
	get("?level=automata&parent="+largePlanID, http.StatusNotFound)
}

// Source: design 2026-11-27 A, "load by level": the top-level read at real size, as a figure with no limit.
func TestPlanTimelineTopLevelReadAtRealSize(t *testing.T) {
	const records, planned, chains, perChain = 1200, 900, 10, 10
	r := newPlanRecordsRig(t)
	_, mgr := newAutomationRESTServer(t, t.TempDir())
	r.s.autonomousMgr = newTestAPI(mgr)
	start := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	ids := make([]string, records)
	for i := range ids {
		p, err := mgr.Store().CreatePRD("spec", r.dir, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		p.Status = autonomous.PRDCompleted
		p.Story = []autonomous.Story{{ID: p.ID + "-s", Tasks: []autonomous.Task{
			{ID: p.ID + "-k", Title: "task", Status: autonomous.TaskCompleted, StartedAt: &start, CompletedAt: &end}}}}
		if err := mgr.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		ids[i] = p.ID
	}
	direct := planned - chains*perChain
	st := writeLargePlan(t, t.TempDir(), ids[:direct], 4)
	for c := 0; c < chains; c++ {
		var members []autonomous.AutomationMember
		for _, id := range ids[direct+c*perChain : direct+(c+1)*perChain] {
			members = append(members, autonomous.AutomationMember{PRDID: id})
		}
		a, err := mgr.CreateAutomation(autonomous.AutomationInput{Name: fmt.Sprintf("Chain %d", c), Members: members}, "operator")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AttachAutomation(largePlanID, a.ID, planrecords.LinkInfo{}); err != nil {
			t.Fatal(err)
		}
	}
	r.s.SetPlanRecords(st)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects/{name}/timeline", r.s.handleProjectTimeline)
	var out projectTimeline
	var took time.Duration
	var size int
	for range 3 {
		rec := httptest.NewRecorder()
		began := time.Now()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/datawatch/timeline", nil))
		took, size = time.Since(began), rec.Body.Len()
		if rec.Code != http.StatusOK {
			t.Fatalf("top level = %d: %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		t.Logf("top-level read: %d Automata, a release plan of %d Automata and %d Automations: %s, %d rows, %d bytes",
			records, direct, chains, took.Round(time.Millisecond), len(out.Rows), size)
	}
	if len(out.Rows) != 2 || out.Rows[0].ChildrenCount != direct+chains || out.Rows[1].ChildrenCount != records-planned {
		t.Fatalf("rows = %+v", out.Rows)
	}
}
