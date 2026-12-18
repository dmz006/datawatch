//go:build !windows

package main

// Behaviour under test: docs/howto/plan-records.md, "The warning for an Automaton with no plan".

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	planrecordspkg "github.com/dmz006/datawatch/internal/planrecords"
)

type planLinkStack struct {
	t      *testing.T
	amgr   *autonomouspkg.Manager
	st     *planrecordspkg.Store
	alerts []string
}

// openPlanLinkStack is one daemon run over dir: real stores, wired as main does.
func openPlanLinkStack(t *testing.T, dir, repo string, cfg *config.Config) *planLinkStack {
	t.Helper()
	st, err := planrecordspkg.Open(dir, nil, planrecordspkg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	amgr, err := autonomouspkg.NewManager(dir, autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	amgr.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		return map[string]autonomouspkg.ProjectLinkProject{"proj": {Dir: repo}}
	})
	s := &planLinkStack{t: t, amgr: amgr, st: st}
	amgr.SetAlertSink(func(n alertspkg.Notice) string {
		title, _ := n.Text()
		s.alerts = append(s.alerts, title)
		return "a"
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	select {
	case <-wirePlanLinkWarning(ctx, cfg, amgr, st):
	case <-time.After(30 * time.Second):
		t.Fatal("the first pass did not finish")
	}
	return s
}

func (s *planLinkStack) findings() []planrecordspkg.Record {
	recs, _ := s.st.List(planrecordspkg.Filter{Kind: planrecordspkg.KindFinding})
	return recs
}

func (s *planLinkStack) only(state planrecordspkg.State, id string) planrecordspkg.Record {
	s.t.Helper()
	recs := s.findings()
	if len(recs) != 1 {
		s.t.Fatalf("findings = %d, want 1: %+v", len(recs), recs)
	}
	f := recs[0]
	if f.State != state || f.AttachKind != planrecordspkg.AttachAutomaton || f.AttachRef != id || f.Project != "proj" {
		s.t.Fatalf("finding = %+v, want %s attached to %s", f, state, id)
	}
	return f
}

func (s *planLinkStack) pass() {
	s.t.Helper()
	if err := s.amgr.CheckPlanLinks(); err != nil {
		s.t.Fatal(err)
	}
}

func TestPlanLinkWarningWireKeepsOneAttachedFindingAcrossAReopen(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	s.only(planrecordspkg.StateOpen, p.ID)
	if len(s.alerts) != 1 {
		t.Fatalf("alerts = %q", s.alerts)
	}

	again := openPlanLinkStack(t, dir, repo, cfg)
	again.only(planrecordspkg.StateOpen, p.ID)
	if len(again.alerts) != 0 {
		t.Fatalf("alerts after a restart = %q", again.alerts)
	}

	plan, err := again.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindPlan, Project: "proj", Title: "Some plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.st.AttachAutomaton(plan.ID, p.ID, planrecordspkg.LinkInfo{}); err != nil {
		t.Fatal(err)
	}
	again.pass()
	again.only(planrecordspkg.StateFixed, p.ID)
	if _, err := again.st.DetachAutomaton(p.ID); err != nil {
		t.Fatal(err)
	}
	again.pass()
	f := again.only(planrecordspkg.StateOpen, p.ID)

	// A renamed finding keeps its old title as an alias and is still the one.
	renamed := "Loose work, look later"
	if _, err := again.st.Update(f.UID, planrecordspkg.Patch{Title: &renamed}); err != nil {
		t.Fatal(err)
	}
	wontfix := planrecordspkg.StateWontfix
	if _, err := again.st.Update(f.UID, planrecordspkg.Patch{State: &wontfix}); err != nil {
		t.Fatal(err)
	}
	again.pass()
	again.only(planrecordspkg.StateWontfix, p.ID)
	if _, err := again.st.AttachAutomaton(plan.ID, p.ID, planrecordspkg.LinkInfo{}); err != nil {
		t.Fatal(err)
	}
	again.pass()
	again.only(planrecordspkg.StateWontfix, p.ID)
	if len(again.alerts) != 0 {
		t.Fatalf("alerts = %q", again.alerts)
	}
}

func TestPlanLinkWarningWireRaisesNothingWithPlanRecordsOff(t *testing.T) {
	off := false
	cfg := &config.Config{}
	cfg.Autonomous.PlanRecords.Enabled = &off
	dir, repo := t.TempDir(), t.TempDir()
	s := openPlanLinkStack(t, dir, repo, cfg)
	if _, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	if len(s.findings()) != 0 || len(s.alerts) != 0 {
		t.Fatalf("findings = %d, alerts = %q", len(s.findings()), s.alerts)
	}
	if _, err := os.Stat(filepath.Join(dir, "autonomous", "plan_link_warning.done")); !os.IsNotExist(err) {
		t.Fatalf("marker written while off: %v", err)
	}
}

func TestPlanLinkWarningWireFindsOnlyTheExactTitle(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	f := s.only(planrecordspkg.StateOpen, p.ID)

	// The same title in a second project is ambiguous to the store, not a reason to raise again.
	if _, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindFinding, Project: "other", Title: f.Title}); err != nil {
		t.Fatal(err)
	}
	s.pass()
	if n := len(s.findings()); n != 2 {
		t.Fatalf("findings = %d, want the two there were", n)
	}

	longer := f.Title + " yet"
	q, err := s.amgr.Store().CreatePRD("more work", "", "", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	longer = strings.Replace(longer, p.ID, q.ID, 1)
	if _, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindFinding, Project: "other", Title: longer}); err != nil {
		t.Fatal(err)
	}
	s.amgr.Store().WithLock(func() { q.ProjectDir = repo })
	s.pass()
	if n := len(s.findings()); n != 4 {
		t.Fatalf("findings = %d, want one more for %s beside the longer title", n, q.ID)
	}
}

// docs/howto/plan-records.md, the unlinked warning: without plan records nothing is raised.
func TestPlanLinkWarningWireRaisesNothingWithoutAStore(t *testing.T) {
	dir := t.TempDir()
	amgr, err := autonomouspkg.NewManager(dir, autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var alerts []string
	amgr.SetAlertSink(func(n alertspkg.Notice) string {
		title, _ := n.Text()
		alerts = append(alerts, title)
		return "a"
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	<-wirePlanLinkWarning(ctx, &config.Config{}, amgr, nil)
	if _, err := amgr.CreatePRD("wire work", t.TempDir(), "", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "autonomous", "plan_link_warning.done")); !os.IsNotExist(err) || len(alerts) != 0 {
		t.Fatalf("marker err = %v, alerts = %q", err, alerts)
	}
}

// docs/howto/plan-records.md, the unlinked warning: a finding closed as duplicate is left alone.
func TestPlanLinkWarningWireLeavesADuplicateFinding(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	f := s.only(planrecordspkg.StateOpen, p.ID)
	dup := planrecordspkg.StateDuplicate
	if _, err := s.st.Update(f.UID, planrecordspkg.Patch{State: &dup}); err != nil {
		t.Fatal(err)
	}
	plan, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindPlan, Project: "proj", Title: "Some plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AttachAutomaton(plan.ID, p.ID, planrecordspkg.LinkInfo{}); err != nil {
		t.Fatal(err)
	}
	s.pass()
	s.only(planrecordspkg.StateDuplicate, p.ID)
}

// docs/howto/plan-records.md, the unlinked warning: the finding is attached to the Automaton.
func TestPlanLinkWarningWireAttachesAFindingLeftUnattached(t *testing.T) {
	s := openPlanLinkStack(t, t.TempDir(), t.TempDir(), &config.Config{})
	p, err := s.amgr.Store().CreatePRD("loose work", "", "", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindFinding, Project: "proj",
		Title: "Automaton " + p.ID + " is not linked to a plan"}); err != nil {
		t.Fatal(err)
	}
	s.pass()
	s.only(planrecordspkg.StateOpen, p.ID)
}

// docs/howto/plan-records.md, the unlinked warning: an Automaton that cannot hold a finding is still counted.
func TestPlanLinkWarningWireCountsAProjectNameTheStoreRefuses(t *testing.T) {
	dir, repo := t.TempDir(), t.TempDir()
	amgr, err := autonomouspkg.NewManager(dir, autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	amgr.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		return map[string]autonomouspkg.ProjectLinkProject{"My App": {Dir: repo}}
	})
	var alerts []string
	amgr.SetAlertSink(func(n alertspkg.Notice) string {
		title, _ := n.Text()
		alerts = append(alerts, title)
		return "a"
	})
	st, err := planrecordspkg.Open(dir, nil, planrecordspkg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	<-wirePlanLinkWarning(ctx, &config.Config{}, amgr, st)
	if len(alerts) != 1 || alerts[0] != "Automata not linked to a plan" {
		t.Fatalf("alerts = %q, want the one summary", alerts)
	}
}

// The daemon's own start wires the warning: a created Automaton raises the alert.
func TestPlanLinkWarningDaemonStartWiresTheAlert(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemon(t, "")
	d.release()
	d.waitFor("a health answer", d.healthy)
	d.waitFor("the first pass marker", func() bool {
		_, err := os.Stat(filepath.Join(d.data, "autonomous", "plan_link_warning.done"))
		return err == nil
	})
	// The daemon takes a project only under its allowed roots.
	project := filepath.Join(filepath.Dir(d.data), "home", "workspace", "proj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	d.say(http.MethodPost, "/api/autonomous/prds", fmt.Sprintf(`{"spec":"daemon work","project_dir":%q}`, project))
	d.waitFor("the alert", func() bool {
		return strings.Contains(d.say(http.MethodGet, "/api/alerts", ""), "Automaton not linked to a plan")
	})
}

// docs/howto/plan-records.md, the unlinked warning: a deleted Automaton's finding.
func TestPlanLinkGoneFindingIsClosedByTheDailyPass(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	create := func(projectDir string) string {
		p, err := s.amgr.CreatePRD("wire work", projectDir, "", "", autonomouspkg.EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	living, gone, triaged, fixed, loose := create(repo), create(repo), create(repo), create(repo), create("")
	ref := func(id string) string {
		f, found, err := planLinkFind(s.st, "Automaton "+id+" is not linked to a plan")
		if err != nil || !found {
			t.Fatalf("no finding for %s: %v", id, err)
		}
		return f.UID
	}
	setState := func(id string, state planrecordspkg.State) {
		if _, err := s.st.Update(ref(id), planrecordspkg.Patch{State: &state}); err != nil {
			t.Fatal(err)
		}
	}
	setState(triaged, planrecordspkg.StateTriaged)
	setState(fixed, planrecordspkg.StateFixed)

	// A person's finding with the exact title and their own text.
	mine, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindFinding, Project: "proj",
		Actor: "operator", Title: "Automaton " + loose + " is not linked to a plan", Body: "ask who owns this"})
	if err != nil {
		t.Fatal(err)
	}
	// Only findings are closed, whatever another record says.
	other := create("")
	row, err := s.st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindRegistryRow, Project: "proj",
		Title: "Automaton " + other + " is not linked to a plan",
		Body:  "(" + other + ") is not linked to a plan.\n\nAttach it with: datawatch plan attach <plan> --automaton " + other})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{gone, triaged, fixed, loose, other} {
		if err := s.amgr.DeletePRD(id); err != nil {
			t.Fatal(err)
		}
	}

	again := openPlanLinkStack(t, dir, repo, cfg)
	states := func() map[string]planrecordspkg.State {
		out := map[string]planrecordspkg.State{}
		for _, f := range again.findings() {
			out[f.UID] = f.State
		}
		return out
	}
	want := map[string]planrecordspkg.State{
		ref(living): planrecordspkg.StateOpen, ref(gone): planrecordspkg.StateWontfix,
		ref(triaged): planrecordspkg.StateWontfix, ref(fixed): planrecordspkg.StateFixed,
		mine.UID: planrecordspkg.StateOpen,
	}
	if got := states(); !maps.Equal(got, want) {
		t.Fatalf("states = %v, want %v", got, want)
	}
	again.pass()
	if got := states(); !maps.Equal(got, want) {
		t.Fatalf("states after a second pass = %v, want %v", got, want)
	}
	if got, err := again.st.Get(row.UID); err != nil || got.State != row.State {
		t.Fatalf("registry row = %s %v, want %s", got.State, err, row.State)
	}
}

// docs/howto/plan-records.md, the unlinked warning: the daily pass reads every open finding, not the newest 50.
func TestPlanLinkGoneFindingIsClosedBehindFiftyNewerOpen(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	create := func() string {
		p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	gone := create()
	// updated_at has one-second resolution: the newer findings must sort after the old one.
	time.Sleep(1100 * time.Millisecond)
	for range 51 {
		create()
	}
	if err := s.amgr.DeletePRD(gone); err != nil {
		t.Fatal(err)
	}
	again := openPlanLinkStack(t, dir, repo, cfg)
	again.pass()
	recs, total := again.st.List(planrecordspkg.Filter{Kind: planrecordspkg.KindFinding, Limit: planrecordspkg.MaxLimit})
	goneTitle := "Automaton " + gone + " is not linked to a plan"
	var goneState planrecordspkg.State
	for _, r := range recs {
		if r.Title == goneTitle {
			goneState = r.State
		}
	}
	if total < 51 {
		t.Fatalf("fixture: %d findings, want more than 50", total)
	}
	if goneState != planrecordspkg.StateWontfix {
		t.Fatalf("deleted Automaton's finding = %q, want wontfix", goneState)
	}
}

// docs/howto/plan-records.md, the unlinked warning: the daily pass reads every open finding, not the newest 50.
func TestPlanLinkGoneFindingIsClosedPastOnePage(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	create := func() string {
		p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	gone := create()
	// updated_at has one-second resolution: the newer findings must sort after the old one.
	time.Sleep(1100 * time.Millisecond)
	for range planrecordspkg.MaxLimit + 1 {
		create()
	}
	if err := s.amgr.DeletePRD(gone); err != nil {
		t.Fatal(err)
	}
	again := openPlanLinkStack(t, dir, repo, cfg)
	again.pass()
	goneTitle := "Automaton " + gone + " is not linked to a plan"
	var goneState planrecordspkg.State
	f := planrecordspkg.Filter{Kind: planrecordspkg.KindFinding, Limit: planrecordspkg.MaxLimit}
	for {
		recs, total := again.st.List(f)
		for _, r := range recs {
			if r.Title == goneTitle {
				goneState = r.State
			}
		}
		f.Offset += len(recs)
		if len(recs) == 0 || f.Offset >= total {
			break
		}
	}
	if goneState != planrecordspkg.StateWontfix {
		t.Fatalf("deleted Automaton's finding past the first page = %q, want wontfix", goneState)
	}
}

// docs/howto/plan-records.md, the unlinked warning: nothing is closed on a store that did not load whole.
func TestPlanLinkGoneLeavesAFindingWhoseRecordDoesNotLoad(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	var ids []string
	for range 2 {
		p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	record := filepath.Join(dir, "autonomous", "prds", ids[0]+".json")
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if err := os.WriteFile(record, []byte("{cut off"), 0o600); err != nil {
		t.Fatal(err)
	}

	again := openPlanLinkStack(t, dir, repo, cfg)
	if _, ok := again.amgr.Store().GetPRD(ids[0]); ok {
		t.Fatal("fixture: the broken record loaded")
	}
	for _, f := range again.findings() {
		if f.State != planrecordspkg.StateOpen {
			t.Fatalf("finding = %s %q", f.State, f.Title)
		}
	}
}

// docs/howto/plan-records.md, the unlinked warning: the pass closes the finding; its actor is read from the audit event.
func TestPlanLinkGoneCloseIsAuditedUnderThePassActor(t *testing.T) {
	dir, repo, cfg := t.TempDir(), t.TempDir(), &config.Config{}
	s := openPlanLinkStack(t, dir, repo, cfg)
	var ids []string
	for range 2 {
		p, err := s.amgr.CreatePRD("wire work", repo, "", "", autonomouspkg.EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	if err := s.amgr.DeletePRD(ids[0]); err != nil {
		t.Fatal(err)
	}
	var closedBy []string
	st, err := planrecordspkg.Open(dir, nil, planrecordspkg.Options{
		Audit: func(_, _ string, d map[string]any) { closedBy = append(closedBy, fmt.Sprint(d["actor"])) }})
	if err != nil {
		t.Fatal(err)
	}
	s.amgr.SetPlanLinkWarning(planLinkWarningHooks(cfg, st))
	s.pass()
	if !slices.Equal(closedBy, []string{planLinkActor}) {
		t.Fatalf("audit actors = %q", closedBy)
	}
}
