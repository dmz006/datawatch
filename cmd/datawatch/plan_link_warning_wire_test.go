//go:build !windows

package main

// Behaviour under test: docs/howto/plan-records.md, "The warning for an Automaton with no plan".

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	amgr.SetAlertSink(func(_, title, _ string) string {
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
	amgr.SetAlertSink(func(_, title, _ string) string { alerts = append(alerts, title); return "a" })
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
	amgr.SetAlertSink(func(_, title, _ string) string { alerts = append(alerts, title); return "a" })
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
