package autonomous

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type noticeCatcher struct {
	mu  sync.Mutex
	got []alerts.Notice
}

func (c *noticeCatcher) sink(n alerts.Notice) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, n)
	return "a1"
}

func (c *noticeCatcher) take() []alerts.Notice {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]alerts.Notice(nil), c.got...)
}

func requireExternalNotice(t *testing.T, n alerts.Notice, level alerts.Level, title, body string) {
	t.Helper()
	if n.Code() != "external" || n.Level() != level || !reflect.DeepEqual(n.Args(), []string{title, body}) {
		t.Fatalf("notice = code %q level %q args %q, want external %q [%q %q]", n.Code(), n.Level(), n.Args(), level, title, body)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("Text() = %q, %q, want %q, %q", gt, gb, title, body)
	}
}

func requireCodedNotice(t *testing.T, n alerts.Notice, code string, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want %q %q %q", n.Code(), n.Level(), n.Args(), code, level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("Text() = %q, %q, want %q, %q", gt, gb, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeHeldDeliveryKeepsLevelTitleAndBody(t *testing.T) {
	for _, lv := range []alerts.Level{alerts.LevelInfo, alerts.LevelWarn, alerts.LevelError} {
		m := cmFixture(t)
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		m.deliveryAlert(alerts.ExternalNotice(lv, "Held title", "Held body"))
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("%s: sink took %d notices, want 1", lv, len(got))
		}
		requireExternalNotice(t, got[0], lv, "Held title", "Held body")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLandingMigrationRaisesWarnThroughTheAlertFn(t *testing.T) {
	m := cmFixture(t)
	p, err := m.store.CreatePRD("spec", "/p", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p.Status = PRDArchived
	p.Git.Branch = "automaton/unmerged"
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	var got []alerts.Notice
	m.SetAlertFn(func(n alerts.Notice) { got = append(got, n) })
	if n, err := m.RunLandingMigrationOnce(context.Background(), LandingMigrationOpts{Repo: "/repo", Git: newCMGit()}); err != nil || n != 1 {
		t.Fatalf("migration = %d, %v; want 1, nil", n, err)
	}
	if len(got) != 1 {
		t.Fatalf("alertFn took %d notices, want 1", len(got))
	}
	requireCodedNotice(t, got[0], "automaton_landing_migration_pending", alerts.LevelWarn, []string{"1"}, "Archived Automata with unlanded branches",
		"The landing migration marked 1 archived Automata pending: their branch is not on the default branch. Merge each branch, or record keep or drop for its landing.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeHostLoadAlertIsWarn(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	load := 7.0
	var got []alerts.Notice
	check := &HostLoadCheck{
		Config:    func() HostLoadConfig { return HostLoadConfig{} },
		Now:       func() time.Time { return now },
		Load:      func() (float64, error) { return load, nil },
		Cores:     func() int { return 4 },
		Sessions:  func() []HostLoadSession { return nil },
		Alert:     func(n alerts.Notice) { got = append(got, n) },
		Reaper:    &OrphanReaper{Grace: time.Second},
		TopGroups: 100000,
	}
	check.Check()
	now = now.Add(11 * time.Minute)
	if r := check.Check(); !r.Alerted {
		t.Fatalf("no alert after a sustained breach: %+v", r)
	}
	if len(got) != 1 {
		t.Fatalf("host load notices = %d, want 1", len(got))
	}
	if c := got[0].Code(); (c != "host_load_high" && c != "host_load_high_groups") || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("notice = %q %q, want a host_load_high code at warn", c, got[0].Level())
	}
	if args := got[0].Args(); !reflect.DeepEqual(args[:5], []string{"7.00", "6.00", "1.5", "11", "alert"}) {
		t.Fatalf("args = %q", args)
	}
	if title, _ := got[0].Text(); title != "Host load high: Automata may be slowed" {
		t.Fatalf("title = %q", title)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeUnlandedAlertIsWarnWithItsTitle(t *testing.T) {
	f := newUnlandedAlertFixture(t, alertDay1)
	f.branches = pendingBranches(alertDay1, 5)
	var got []alerts.Notice
	a := f.alerter()
	res := a.check(context.Background(), true, 3, f.list, func(n alerts.Notice) { got = append(got, n) })
	if res.Outcome != UnlandedAlertRaised || len(got) != 1 {
		t.Fatalf("outcome %q, notices %d", res.Outcome, len(got))
	}
	if got[0].Code() != "unlanded_branches_over_threshold_oldest" || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("notice = %q %q", got[0].Code(), got[0].Level())
	}
	if title, _ := got[0].Text(); title != "Pending Automaton branches above threshold" {
		t.Fatalf("title = %q", title)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLaneFillAlertGoesThroughTheCoordinatorSinkAsWarn(t *testing.T) {
	h, _, _ := newLaneFillAlertHarness(t)
	c := &noticeCatcher{}
	h.c.alertFn = c.sink
	h.poll()
	h.advancePoll(29 * time.Minute)
	h.advancePoll(time.Minute)
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("coordinator sink took %d notices, want 1", len(got))
	}
	if got[0].Code() != "external" || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("notice = %q %q", got[0].Code(), got[0].Level())
	}
	if title, body := got[0].Text(); title == "" || body == "" || !reflect.DeepEqual(got[0].Args(), []string{title, body}) {
		t.Fatalf("args %q do not carry the title %q and body %q", got[0].Args(), title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeModelNotServedLevelFollowsTheRoutingMode(t *testing.T) {
	for mode, want := range map[string]alerts.Level{
		config.ModelRoutingRefusalWarn: alerts.LevelWarn,
		"refuse":                       alerts.LevelError,
	} {
		m := cmFixture(t)
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		m.raiseModelNotServedAlert("prd-1", "unit-a", mode, "no node serves it")
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("%s: sink took %d notices, want 1", mode, len(got))
		}
		wantCode := "automaton_model_not_served_refused"
		if mode == config.ModelRoutingRefusalWarn {
			wantCode = "automaton_model_not_served_applied"
		}
		if got[0].Code() != wantCode || got[0].Level() != want {
			t.Fatalf("%s: notice = %q %q, want %s %q", mode, got[0].Code(), got[0].Level(), wantCode, want)
		}
		if title, _ := got[0].Text(); title != "Automaton model not served by any node" {
			t.Fatalf("%s: title = %q", mode, title)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeWakeAlertReachesTheSubscriberSinkUnchanged(t *testing.T) {
	m := cmFixture(t)
	c := &noticeCatcher{}
	m.SetAlertSink(c.sink)
	RaiseWakeAlert(m, alerts.ExternalNotice(alerts.LevelError, "Wake title", "Wake body"))
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("sink took %d notices, want 1", len(got))
	}
	requireExternalNotice(t, got[0], alerts.LevelError, "Wake title", "Wake body")

	var direct []alerts.Notice
	SupervisorWakeConfig{Alert: func(n alerts.Notice) { direct = append(direct, n) }}.alert(alerts.ExternalNotice(alerts.LevelWarn, "A", "B"))
	if len(direct) != 1 {
		t.Fatalf("config Alert took %d notices, want 1", len(direct))
	}
	requireExternalNotice(t, direct[0], alerts.LevelWarn, "A", "B")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeSupervisorLoopRecoveryAlertKeepsItsWarnLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "j.json")
	var deploys int32
	h, steps, _ := restartDeployRig(t, path, &deploys, true)
	if _, err := h.m.RecordPRDShipped(h.prds[0].ID, "v1.2.3", time.Now(), "abc", ShippedSourceBackfill); err != nil {
		t.Fatal(err)
	}
	steps.RunPass(supervisorloop.WithPass(context.Background(), ""))

	h2, steps2, _ := restartDeployRig(t, path, &deploys, false)
	c := &noticeCatcher{}
	h2.m.SetAlertSink(c.sink)
	if err := steps2.Recover(); err != nil {
		t.Fatal(err)
	}
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("recovery raised %d notices, want 1", len(got))
	}
	if got[0].Code() != "external" || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("notice = %q %q, want external warn", got[0].Code(), got[0].Level())
	}
	if title, _ := got[0].Text(); title != "Supervisor loop: review needed" {
		t.Fatalf("title = %q", title)
	}
}

func requireOneNotice(t *testing.T, c *noticeCatcher, level alerts.Level, titlePrefix string) {
	t.Helper()
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("sink took %d notices, want 1", len(got))
	}
	title, _ := got[0].Text()
	if got[0].Level() != level || !strings.HasPrefix(title, titlePrefix) {
		t.Fatalf("notice level %q title %q, want level %q title starting %q", got[0].Level(), title, level, titlePrefix)
	}
}

func levelFixture(t *testing.T) (*Manager, *noticeCatcher) {
	t.Helper()
	m := cmFixture(t)
	c := &noticeCatcher{}
	m.SetAlertSink(c.sink)
	return m, c
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheManagerHoldAndStartAlerts(t *testing.T) {
	m, c := levelFixture(t)
	prd := &PRD{ID: "p1", Title: "Plan"}
	task := &Task{ID: "t1", Title: "Task"}
	cases := []struct {
		name  string
		raise func()
		level alerts.Level
		title string
	}{
		{"attempt cap", func() { m.raiseAttemptCapAlert(prd, task, 5, 4, nil) }, alerts.LevelError, "Automaton task reached its attempt cap"},
		{"attempt cap seed", func() { m.raiseAttemptCapSeedAlert(prd, []seedHeldTask{{id: "t1", title: "Task", total: 5}}) }, alerts.LevelError, "Automaton tasks held at the attempt cap"},
		{"decision hold", func() { m.raiseDecisionHoldAlert(prd, task, "an answer") }, alerts.LevelWarn, "Automaton task waiting for a decision"},
		{"infra hold", func() { m.raiseInfraHoldAlert(prd, task, "spawn_error", "no disk", 3) }, alerts.LevelError, "Automaton task held after infrastructure retries"},
		{"verifier fault", func() { m.raiseVerifierFaultAlert(prd, task, "no verdict", 2) }, alerts.LevelError, "Automaton task held: no verdict from the verifier"},
		{"cleanup disk", func() { m.alertCleanupDisk(CleanupStatus{}) }, alerts.LevelWarn, "Disk almost full (Automaton cleanup)"},
		{"merge blocked", func() { m.alertMergeBlocked(task, &MergeBlock{Kind: MergeBlockKindMergeFailed, Reason: "conflict"}) }, alerts.LevelWarn, "Automaton merge blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.raise()
			requireOneNotice(t, c, tc.level, tc.title)
			c.mu.Lock()
			c.got = nil
			c.mu.Unlock()
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfStartPlanningAndReleaseAlerts(t *testing.T) {
	t.Run("start problem", func(t *testing.T) {
		m, c := levelFixture(t)
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		m.noteStartProblem(prd.ID, "run_failed", "no worker")
		requireOneNotice(t, c, alerts.LevelWarn, "Automaton not running")
	})
	t.Run("planning kept failing", func(t *testing.T) {
		m, c := levelFixture(t)
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = m.holdForPlanningLoop(prd, 3)
		requireOneNotice(t, c, alerts.LevelError, "Automaton held: planning kept failing")
	})
	t.Run("planning failure terminal", func(t *testing.T) {
		f := newPFFixture(t, "Plan with a bad path /usr/local/bin/tool here.")
		c := &noticeCatcher{}
		f.m.SetAlertSink(c.sink)
		f.m.retryDecomposeFailure(f.prd, "scope", "x", "boom")
		f.m.onPlanningFailureTerminal(f.prd)
		requireOneNotice(t, c, alerts.LevelWarn, "Automaton could not be planned: ")
	})
	t.Run("release ci red", func(t *testing.T) {
		fx := newReleaseCIFallbackFixture(t)
		c := &noticeCatcher{}
		fx.m.SetAlertSink(c.sink)
		rec := fx.release(ReleaseCIRed, "minor")
		if !fx.m.applyReleaseCIFallback(rec, fx.pushed.Add(10*time.Minute), 30) {
			t.Fatal("fall-back did not fire")
		}
		requireOneNotice(t, c, alerts.LevelError, "Release CI red: ")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfBootBudgetAndOutcomeAlerts(t *testing.T) {
	var fnGot []alerts.Notice
	t.Run("back-off restored", func(t *testing.T) {
		m := cmFixture(t)
		m.SetAlertFn(func(n alerts.Notice) { fnGot = append(fnGot, n) })
		m.RecordBackoffRestored([]Entry{{Backend: "opencode", Until: time.Now().Add(time.Hour)}})
		if len(fnGot) != 1 || fnGot[0].Level() != alerts.LevelWarn {
			t.Fatalf("notices = %v, want one warn", fnGot)
		}
	})
	t.Run("parked at boot resume", func(t *testing.T) {
		fnGot = nil
		m := cmFixture(t)
		m.SetAlertFn(func(n alerts.Notice) { fnGot = append(fnGot, n) })
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := m.parkPRDForBootResume(prd, PRDRunning, "it was running"); err != nil {
			t.Fatal(err)
		}
		if len(fnGot) != 1 || fnGot[0].Level() != alerts.LevelWarn {
			t.Fatalf("notices = %v, want one warn", fnGot)
		}
	})
	t.Run("budget resumed without a coordinator", func(t *testing.T) {
		m, c := levelFixture(t)
		m.budgetResumed(nil, &Automation{ID: "a1", Name: "Auto"}, &BudgetState{Action: "paused", Window: "day"}, budgetActor)
		requireOneNotice(t, c, alerts.LevelInfo, "Automation resumed: budget available")
	})
	t.Run("closed work finding", func(t *testing.T) {
		m, c := levelFixture(t)
		m.alertOutcomeFindings(OutcomeCheckReport{Findings: []OutcomeFinding{{Automaton: "p1", Kind: "never_shipped", Detail: "nothing landed"}}})
		requireOneNotice(t, c, alerts.LevelWarn, "Closed work check: never shipped")
	})
}

func hasAlertLine(lines []string, level alerts.Level, titlePrefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, string(level)+"|"+titlePrefix) {
			return true
		}
	}
	return false
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheCoordinatorAlerts(t *testing.T) {
	t.Run("disk almost full", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		h.m.cleanupStatus.stat = fixedStatser{Blocks: 100000, Bavail: 15000}
		h.c.triagePass()
		if !hasAlertLine(h.alerts, alerts.LevelWarn, "Disk almost full (Automaton cleanup)") {
			t.Fatalf("alerts = %q, want a warn disk alert", h.alerts)
		}
	})
	t.Run("automation completed", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		h.c.afterAdvance(&Automation{ID: "au1", Name: "Auto"}, &stepEffects{completed: true, info: "all done"})
		if !hasAlertLine(h.alerts, alerts.LevelInfo, "Automation completed") {
			t.Fatalf("alerts = %q, want an info completion alert", h.alerts)
		}
	})
	t.Run("dependency update could not start", func(t *testing.T) {
		h := newDUHarness(t, t.TempDir())
		var got []string
		h.c.alertFn = func(n alerts.Notice) string {
			title, _ := n.Text()
			got = append(got, string(n.Level())+"|"+title)
			return ""
		}
		h.tick("2026-11-14 20:00")
		h.tick("2026-11-16 05:00")
		h.tick("2026-11-23 05:00")
		if !hasAlertLine(got, alerts.LevelWarn, "Dependency update could not start") {
			t.Fatalf("alerts = %q, want a warn alert", got)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheReportingHelperAlerts(t *testing.T) {
	var got []alerts.Notice
	fn := func(n alerts.Notice) { got = append(got, n) }
	take := func(t *testing.T, level alerts.Level, titlePrefix string) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("took %d notices, want 1", len(got))
		}
		title, _ := got[0].Text()
		if got[0].Level() != level || !strings.HasPrefix(title, titlePrefix) {
			t.Fatalf("notice level %q title %q, want %q %q", got[0].Level(), title, level, titlePrefix)
		}
		got = nil
	}
	t.Run("dependency update needs attention", func(t *testing.T) {
		a := &DependencyUpdateAlerter{Alert: fn}
		a.Raise("run1", "Weekly", DependencyUpdateReport{Outcome: DependencyUpdateNeedsAttention, Summary: "one failed"}, false)
		take(t, alerts.LevelWarn, "Dependency update: Weekly")
	})
	t.Run("dependency update updated and waiting", func(t *testing.T) {
		a := &DependencyUpdateAlerter{Alert: fn}
		a.Raise("run2", "Weekly", DependencyUpdateReport{Outcome: DependencyUpdateUpdated, Summary: "all updated"}, true)
		take(t, alerts.LevelInfo, "Dependency update: Weekly")
	})
	t.Run("gate repair found", func(t *testing.T) {
		g := NewGateRepairer(GateRepairDeps{Alert: fn}, "")
		g.alertSeen("k1", GateRepairInput{}, GateRepairOutcome{Kind: RepairWould, Subject: "task-1"})
		take(t, alerts.LevelWarn, "Gate repair found: task-1")
	})
	t.Run("gate repair held", func(t *testing.T) {
		g := NewGateRepairer(GateRepairDeps{Alert: fn}, "")
		g.alertSeen("k2", GateRepairInput{}, GateRepairOutcome{Kind: RepairSkippedUnsafe, Subject: "task-2"})
		take(t, alerts.LevelWarn, "Gate repair held: task-2")
	})
	t.Run("housekeeping repair skipped", func(t *testing.T) {
		r := NewRepairer(RepairerHooks{Alert: fn})
		r.alertOnce("k3", "stuck", RepairFinding{Subject: "lane-1", Summary: "stuck", Unsafe: true})
		take(t, alerts.LevelWarn, "Housekeeping repair skipped: lane-1")
	})
	t.Run("node unresponsive", func(t *testing.T) {
		c := newNodeUnresponsiveCounter(1, func(n alerts.Notice) string { fn(n); return "" })
		c.record("node-1", "model-1")
		take(t, alerts.LevelError, "Compute node model unresponsive")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheLifecycleAlerts(t *testing.T) {
	alertEngine := func(t *testing.T) (*LifecycleSubscriptionEngine, Subscription, *alertRecorder) {
		t.Helper()
		m := cmFixture(t)
		t.Cleanup(func() { m.lifecycleBus().Close() })
		if err := m.Store().SavePRD(&PRD{ID: "prd-1", NotifyEvents: []string{KindTaskSessionStarted}}); err != nil {
			t.Fatal(err)
		}
		store, err := NewSubscriptionStore(filepath.Join(t.TempDir(), "subs.json"), nil)
		if err != nil {
			t.Fatal(err)
		}
		sub, err := store.Add(Subscription{
			Filter: LifecycleFilter{Kinds: []string{KindTaskSessionStarted}},
			Sink:   SubscriptionSink{Type: SinkAlert, Target: "alerts"},
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := &alertRecorder{}
		return NewLifecycleSubscriptionEngine(m, store, SessionPushConfig{RecordAlert: rec.Record}), sub, rec
	}
	requireLevel := func(t *testing.T, rec *alertRecorder, level string) {
		t.Helper()
		if rec.count() != 1 {
			t.Fatalf("RecordAlert called %d times, want 1", rec.count())
		}
		if got, _, _ := rec.get(0); got != level {
			t.Fatalf("alert level = %q, want %q", got, level)
		}
	}
	t.Run("subscription alert sink", func(t *testing.T) {
		e, sub, rec := alertEngine(t)
		e.handleEvent(sub, startedEvent())
		requireLevel(t, rec, "warn")
	})
	t.Run("subscription test fire", func(t *testing.T) {
		e, sub, rec := alertEngine(t)
		if res, err := e.FireTest(sub.ID); err != nil || !res.OK {
			t.Fatalf("FireTest: %+v, %v", res, err)
		}
		requireLevel(t, rec, "warn")
	})
	t.Run("built-in alert sink", func(t *testing.T) {
		m := cmFixture(t)
		defer m.lifecycleBus().Close()
		rec := &alertRecorder{}
		cancel := InstallLifecycleSinks(m, SinkConfig{RecordAlert: rec.Record})
		defer cancel()
		m.emit(LifecycleEvent{Kind: PRDStatusKind(PRDCompleted), Level: LevelPRD, PRDID: "prd-sink", NewStatus: string(PRDCompleted)})
		waitFor(t, "alert sink delivery", func() bool { return rec.count() == 1 })
		requireLevel(t, rec, "warn")
	})
	t.Run("peer subscriber", func(t *testing.T) {
		var got []alerts.Notice
		s := &PeerEventSubscriber{cfg: PeerEventSubscriberConfig{RaiseAlert: func(n alerts.Notice) { got = append(got, n) }}}
		s.alert(alerts.CodeLifecyclePeerEventRefused, "peer-a", "peer lost")
		if len(got) != 1 || got[0].Level() != alerts.LevelError || got[0].Code() != "lifecycle_peer_event_refused" {
			t.Fatalf("notices = %v, want one error with the refused code", got)
		}
		if title, body := got[0].Text(); title != "Lifecycle peer subscription failed" || body != "Reading events from peer peer-a was refused: peer lost" {
			t.Fatalf("Text() = %q, %q", title, body)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheOneTimeCallAlerts(t *testing.T) {
	t.Run("message could not be saved", func(t *testing.T) {
		r := newOneShotRig(t)
		sub := r.add(t)
		dir := filepath.Dir(r.store.path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		r.fire()
		waitFor(t, "the save-failure warning", func() bool { return len(r.view().alerts) == 1 })
		if a := r.view().alerts[0]; !strings.HasPrefix(a, "warn|") || !strings.Contains(a, sub.ID) {
			t.Fatalf("alert = %q, want a warning naming the subscription", a)
		}
	})
	t.Run("call may have been made", func(t *testing.T) {
		r := newSentRig(t)
		sub := r.add(t, SubscriptionSink{Type: SinkWebhook, Target: r.recv.srv.URL + "/hook", SecretRef: webhookTestRef})
		r.recv.block.Store(true)
		r.m.emit(startedEvent())
		select {
		case <-r.recv.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the receiver was never called")
		}
		r.restart(t)
		waitFor(t, "the subscription paused", func() bool {
			s, _, ok := r.sendState(t, sub.ID)
			return ok && s == "paused"
		})
		if a := r.alertsText(); !strings.HasPrefix(a, "error|") || !strings.Contains(a, sub.ID) {
			t.Fatalf("alerts = %q, want an error naming the subscription", a)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheLostWorkerAndDigestAlerts(t *testing.T) {
	leveled := func(lines *[]string) alerts.Sink {
		return func(n alerts.Notice) string {
			title, _ := n.Text()
			*lines = append(*lines, string(n.Level())+"|"+title)
			return ""
		}
	}
	t.Run("worker lost its terminal", func(t *testing.T) {
		m, prd, _ := downPRD(t, TaskInProgress, false, map[string]string{"sess-w": "worker tick 1\n"})
		m.SetSessionLostFn(func(id string) (bool, error) { return false, WorkerTerminalLostError(id) })
		var got []string
		m.SetAlertSink(leveled(&got))
		m.resetInProgressTasksForResume(prd)
		if !hasAlertLine(got, alerts.LevelError, "Automaton task paused: its worker lost its terminal") {
			t.Fatalf("alerts = %q, want an error alert", got)
		}
	})
	t.Run("worker cut off before it did anything", func(t *testing.T) {
		m, prd, _ := downPRD(t, TaskVerifying, false, nil)
		m.SetSessionLostFn(func(id string) (bool, error) {
			return false, LaunchFailureErrorWithReason(id, "claude-code", "failed", "nothing was typed, so nothing was done")
		})
		var got []string
		m.SetAlertSink(leveled(&got))
		m.resetInProgressTasksForResume(prd)
		if !hasAlertLine(got, alerts.LevelWarn, "Automaton task run again: its worker was cut off before it did anything") {
			t.Fatalf("alerts = %q, want a warn alert", got)
		}
	})
	t.Run("finished work digest", func(t *testing.T) {
		git := &aumGit{ahead: map[string]string{"work/old": "7\n"}}
		r := newFWRig(t, git, 1)
		var got []string
		r.h.m.SetAlertSink(leveled(&got))
		r.finish(t, 0, PRDCompleted, "work/old", r.at.Add(-30*time.Hour))
		r.h.m.RunFinishedWorkSweep(context.Background(), r.at)
		if !hasAlertLine(got, alerts.LevelWarn, "Finished work waiting to land: 1") {
			t.Fatalf("alerts = %q, want a warn digest", got)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheAdoptUnarchiveAndPromptAlerts(t *testing.T) {
	t.Run("adopted session on another backend", func(t *testing.T) {
		m, c := levelFixture(t)
		m.noteAdoptMismatch(capacity.New(capacity.Options{}), &PRD{ID: "p1", Title: "Plan"}, &Task{ID: "t1", SessionID: "s1"}, "claude-code", "opencode", nil)
		requireOneNotice(t, c, alerts.LevelWarn, "Resumed session leased from a different backend")
	})
	t.Run("housekeeping unarchive", func(t *testing.T) {
		m, c := levelFixture(t)
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		prd.Status = PRDArchived
		if err := m.store.SavePRD(prd); err != nil {
			t.Fatal(err)
		}
		cand := UnarchiveCandidate{ID: prd.ID, Branch: "automaton/x", Commits: 2, RestoreTo: PRDCompleted}
		if err := (ManagerUnarchiveOps{M: m}).Restore(context.Background(), cand); err != nil {
			t.Fatal(err)
		}
		requireOneNotice(t, c, alerts.LevelInfo, "Housekeeping repair unarchived an Automaton")
	})
	t.Run("ui prompt fallback", func(t *testing.T) {
		var got []alerts.Notice
		d := UIPromptEscalationDeps{FallbackAlert: func(_ string, n alerts.Notice) { got = append(got, n) }}
		d.fallback(session.UIPromptEscalateEvent{SessionFullID: "host-s1"}, "the channel is off")
		if len(got) != 1 || got[0].Level() != alerts.LevelError {
			t.Fatalf("notices = %v, want one error", got)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLevelOfTheRepoWatchAndSecurityAlerts(t *testing.T) {
	t.Run("repo ci watch unresolved", func(t *testing.T) {
		dir := t.TempDir()
		m, c, cap := newAlertHarness(t, dir, RepoCIWatchConfig{
			Mode: "on", Repos: []string{dir}, PollSeconds: 60,
			AlertMinutes: ptrInt(30),
		})
		nc := &nowControl{now: time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)}
		c.now = func() time.Time { return nc.now }
		oneFailingRun(m)
		c.repoCIWatchPass()
		nc.advance(31 * time.Minute)
		c.repoCIWatchPass()
		if len(cap.alerts) != 1 || !strings.HasPrefix(cap.alerts[0], "warn|") {
			t.Fatalf("alerts = %q, want one warn", cap.alerts)
		}
	})
	t.Run("security failure stops the Automaton", func(t *testing.T) {
		h := newSecPassHarness(t, SecurityFailureModeOn, riskRegistryFixture)
		h.advResult = SecurityFailureAdvisoryResult{PublishedDate: "2031-03-04T05:06:07Z"}
		h.addRecord("security-scan")
		h.addLinkedPRD()
		h.c.securityFailurePass()
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.alerts) != 1 || !strings.HasPrefix(h.alerts[0], "warn|") {
			t.Fatalf("alerts = %q, want one warn", h.alerts)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodeCapacityAndNodeSitesPassTheirCodeAndValues(t *testing.T) {
	t.Run("session leased from another backend", func(t *testing.T) {
		m, c := levelFixture(t)
		m.noteAdoptMismatch(capacity.New(capacity.Options{}), &PRD{ID: "p1", Title: "Plan"}, &Task{ID: "t1", SessionID: "s1"}, "claude-code", "opencode", nil)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_session_lease_backend_changed", alerts.LevelWarn, []string{"t1", "s1", "claude-code", "opencode"},
			"Resumed session leased from a different backend",
			"Automaton task t1: session s1 was leased on backend claude-code but runs backend opencode. The lease now follows the backend the session runs.")
	})
	t.Run("memory ceiling", func(t *testing.T) {
		m, c := levelFixture(t)
		m.RecordCeilingKill("t9", "node", 900, 512)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_task_memory_ceiling", alerts.LevelWarn, []string{"t9", "node", "900", "512"},
			"Task stopped: memory ceiling exceeded",
			"Task t9 was stopped because node used 900 MB, over the 512 MB ceiling.")
	})
	t.Run("node unresponsive", func(t *testing.T) {
		c := &noticeCatcher{}
		counter := newNodeUnresponsiveCounter(2, c.sink)
		counter.record("n1", "m1")
		counter.record("n1", "m1")
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "compute_node_model_unresponsive", alerts.LevelError, []string{"n1", "m1", "2"},
			"Compute node model unresponsive",
			"Compute node n1, model m1: 2 consecutive unresponsive failures.")
	})
	t.Run("node load failed", func(t *testing.T) {
		sink := &recordingNodeAlerts{}
		raiseNodeLoadAlert(sink, "alpha", "llama3", errors.New("out of memory"))
		got := sink.snapshot()
		if len(got) != 1 || got[0].Code != "node_model_load_failed" || got[0].Level != alerts.LevelError || !reflect.DeepEqual(got[0].Args, []string{"llama3", "alpha", "out of memory"}) {
			t.Fatalf("alerts = %+v, want node_model_load_failed error [llama3 alpha out of memory]", got)
		}
		title, body, _ := alerts.Render(got[0].Code, got[0].Args)
		if title != "Model llama3 failed to load on node alpha" || body != "Node alpha could not make llama3 resident: out of memory. The task moves to another node of this LLM entry, or fails when no other node is left." {
			t.Fatalf("rendered = %q, %q", title, body)
		}
	})
	t.Run("placement deferred in each shape", func(t *testing.T) {
		const lead = "Placement declined loading m1 on n1 (missing_model policy \"refuse\")."
		const end = " The task fails from here; raise the node's memory or disk, set the model size in compute_placement, or switch missing_model to auto_load to let admission load it anyway."
		cases := []struct {
			name    string
			refused PlacementRefused
			code    string
			args    []string
			body    string
		}{
			{"neither", PlacementRefused{Node: "n1", Model: "m1", Policy: "refuse"}, "task_placement_deferred", []string{"m1", "n1", "refuse"}, lead + end},
			{"planner", PlacementRefused{Node: "n1", Model: "m1", Policy: "refuse", Refused: []string{"a: no disk", "b: no memory"}}, "task_placement_deferred_planner",
				[]string{"m1", "n1", "refuse", "a: no disk | b: no memory"}, lead + " Planner: a: no disk | b: no memory" + end},
			{"question", PlacementRefused{Node: "n1", Model: "m1", Policy: "refuse", QuestionID: "q-1"}, "task_placement_deferred_question",
				[]string{"m1", "n1", "refuse", "q-1"}, lead + end + " The operator's question is q-1."},
			{"both", PlacementRefused{Node: "n1", Model: "m1", Policy: "refuse", Refused: []string{"a: no disk"}, QuestionID: "q-1"}, "task_placement_deferred_planner_question",
				[]string{"m1", "n1", "refuse", "a: no disk", "q-1"}, lead + " Planner: a: no disk" + end + " The operator's question is q-1."},
		}
		for _, tc := range cases {
			sink := &recordingNodeAlerts{}
			raisePlacementAlert(sink, &tc.refused)
			got := sink.snapshot()
			if len(got) != 1 || got[0].Code != tc.code || got[0].Level != alerts.LevelWarn || !reflect.DeepEqual(got[0].Args, tc.args) {
				t.Fatalf("%s: alerts = %+v, want %s %q", tc.name, got, tc.code, tc.args)
			}
			title, body, _ := alerts.Render(got[0].Code, got[0].Args)
			if title != "Task deferred: model m1 was not loaded on node n1" || body != tc.body {
				t.Fatalf("%s: rendered = %q, %q", tc.name, title, body)
			}
		}
	})
	t.Run("back-off restored", func(t *testing.T) {
		m := cmFixture(t)
		var got []alerts.Notice
		m.SetAlertFn(func(n alerts.Notice) { got = append(got, n) })
		until := time.Date(2026, 12, 1, 15, 4, 0, 0, time.Local)
		m.RecordBackoffRestored([]Entry{{Backend: "opencode", Until: until}})
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "backend_backoff_restored", alerts.LevelWarn, []string{"opencode", "15:04 Dec 1"},
			"Back-off restored after restart",
			"Backend opencode is still backed off until 15:04 Dec 1. Automaton work for it waits for the flag to clear; sessions already running on it were not touched.")
	})
	t.Run("model not served in both modes", func(t *testing.T) {
		for _, mode := range []string{config.ModelRoutingRefusalWarn, "refuse"} {
			m, c := levelFixture(t)
			m.raiseModelNotServedAlert("prd-1", "unit-a", mode, "no node serves it")
			got := c.take()
			if len(got) != 1 {
				t.Fatalf("%s: notices = %d, want 1", mode, len(got))
			}
			if mode == config.ModelRoutingRefusalWarn {
				requireCodedNotice(t, got[0], "automaton_model_not_served_applied", alerts.LevelWarn, []string{"prd-1", "unit-a", "no node serves it"},
					"Automaton model not served by any node",
					"Automaton: prd-1\nPinned: unit-a\nno node serves it\nThe pin was applied anyway because model routing is set to warn.")
				continue
			}
			requireCodedNotice(t, got[0], "automaton_model_not_served_refused", alerts.LevelError, []string{"prd-1", "unit-a", "no node serves it"},
				"Automaton model not served by any node",
				"Automaton: prd-1\nPinned: unit-a\nno node serves it\nThe pin was refused and nothing changed.")
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodeMergeSitesPassTheirCodeAndValues(t *testing.T) {
	t.Run("merge blocked by a failed merge", func(t *testing.T) {
		m, c := levelFixture(t)
		m.alertMergeBlocked(&Task{Title: "Write it"}, &MergeBlock{Kind: MergeBlockKindMergeFailed, Reason: "conflict in a.go"})
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_merge_blocked_failed", alerts.LevelWarn, []string{"Write it", "conflict in a.go"},
			"Automaton merge blocked",
			"Task \"Write it\" is finished but not merged. conflict in a.go. Fix the cause named above; the merge is retried automatically.")
	})
	t.Run("merge blocked by a dirty worktree", func(t *testing.T) {
		m, c := levelFixture(t)
		blk := &MergeBlock{Kind: MergeBlockKindDirtyWorktree, Reason: dirtyWorktreeReason("/w/dir", "a.go, b.go and 3 more")}
		m.alertMergeBlocked(&Task{Title: "Write it"}, blk)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_merge_blocked_dirty_worktree", alerts.LevelWarn, []string{"Write it", "/w/dir", "a.go, b.go and 3 more"},
			"Automaton merge blocked",
			"Task \"Write it\" is finished but not merged. The Automaton worktree /w/dir has uncommitted edits to a.go, b.go and 3 more, so finished task branches cannot be merged into it. Commit or discard those edits in the worktree, then the merge is retried automatically.")
	})
	t.Run("merge blocked by a worktree git finds dirty", func(t *testing.T) {
		dir := newTestRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", "a.txt")
		gitRun(t, dir, "commit", "-q", "-m", "first")
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		blk := dirtyWorktreeBlock(context.Background(), dir)
		if blk == nil || blk.Reason != "The Automaton worktree "+dir+" has uncommitted edits to a.txt, so finished task branches cannot be merged into it" {
			t.Fatalf("block = %+v", blk)
		}
		m, c := levelFixture(t)
		m.alertMergeBlocked(&Task{Title: "Write it"}, blk)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_merge_blocked_dirty_worktree", alerts.LevelWarn, []string{"Write it", dir, "a.txt"},
			"Automaton merge blocked",
			"Task \"Write it\" is finished but not merged. The Automaton worktree "+dir+" has uncommitted edits to a.txt, so finished task branches cannot be merged into it. Commit or discard those edits in the worktree, then the merge is retried automatically.")
	})
	t.Run("a dirty worktree block whose reason has another shape is told as a failed merge", func(t *testing.T) {
		for _, reason := range []string{"something else", "The Automaton worktree /w has no sign of the tail", "The Automaton worktree /w has uncommitted edits to a.go and then more text", "A worktree /w has uncommitted edits to a.go, so finished task branches cannot be merged into it"} {
			n := mergeBlockedNotice("Write it", &MergeBlock{Kind: MergeBlockKindDirtyWorktree, Reason: reason})
			if n.Code() != "automaton_merge_blocked_failed" || !reflect.DeepEqual(n.Args(), []string{"Write it", reason}) {
				t.Errorf("reason %q: notice = %q %q, want automaton_merge_blocked_failed with the reason as detail", reason, n.Code(), n.Args())
			}
		}
	})
	t.Run("merged member advance", func(t *testing.T) {
		c := &noticeCatcher{}
		co := &Coordinator{alertFn: c.sink}
		co.afterMergedMember(&Automation{ID: "a1", Name: "Ship"}, &mergedMemberAlert{member: "alpha", branch: "automaton/x", base: "main", commit: "abc1234"})
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_advanced_on_merged_member", alerts.LevelInfo, []string{"Ship", "alpha", "automaton/x", "main", "abc1234", "a1"},
			"Automaton advanced on a merged member",
			"Automaton \"Ship\" moved on past member \"alpha\": its branch automaton/x is already merged on main (proving commit abc1234), so the cancelled member counts as completed. Read the decisions with: autonomous merged-members a1.")
	})
	t.Run("task merge stalled", func(t *testing.T) {
		h := newStallHarness(t, "on")
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		h.c.taskMergeStallAlert(h.prd, h.task, 31*time.Minute, 30, "retry merged 1 task(s)", h.base)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "task_merge_stalled", alerts.LevelWarn,
			[]string{"write the thing", "stalled automaton", "31m0s", "30", "Retry merged 1 task(s)"},
			"Task merge stalled: write the thing",
			"Automaton \"stalled automaton\": the merge of task \"write the thing\" into its Automaton branch has been pending 31m0s, past the 30-minute stalled-merge threshold. Retry merged 1 task(s).")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodeHostLoadLandingAndPushSitesPassTheirCodeAndValues(t *testing.T) {
	t.Run("host load names its process groups", func(t *testing.T) {
		res := HostLoadResult{Load: 7, Limit: 4, Groups: []HostLoadGroup{
			{PGID: 10, Procs: 2, Command: "go", Owner: ""},
			{PGID: 11, Procs: 1, Command: "node", Owner: "worktree", Session: "s1", Running: true},
			{PGID: 12, Procs: 3, Command: "make", Owner: "scratch", Session: "s2"},
		}}
		n := hostLoadNotice(res, HostLoadConfig{}, 11*time.Minute)
		groups := "\n- group 10 (2 process(es), go): not in any Automaton worktree or scratch folder" +
			"\n- group 11 (1 process(es), node): worktree folder of running Automaton session s1" +
			"\n- group 12 (3 process(es), make): scratch folder of ended Automaton session s2"
		requireCodedNotice(t, n, "host_load_high_groups", alerts.LevelWarn, []string{"7.00", "4.00", "1.5", "11", "alert", groups},
			"Host load high: Automata may be slowed",
			"Load average 7.00 is above 4.00 (1.5 x cores) for 11 minute(s). Mode: alert."+groups)
	})
	t.Run("host load with no process group read", func(t *testing.T) {
		n := hostLoadNotice(HostLoadResult{Load: 7, Limit: 4}, HostLoadConfig{}, 11*time.Minute)
		requireCodedNotice(t, n, "host_load_high", alerts.LevelWarn, []string{"7.00", "4.00", "1.5", "11", "alert"},
			"Host load high: Automata may be slowed",
			"Load average 7.00 is above 4.00 (1.5 x cores) for 11 minute(s). Mode: alert. No process groups could be read.")
	})
	t.Run("push of an Automaton refused", func(t *testing.T) {
		m := newGitPushTestManager(t)
		prd, _ := m.CreatePRD("spec", "", "", "", "")
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		m.recordPushOutcome(prd, git.PushResult{Remote: "origin", Ref: "refs/heads/prd/p1", Kind: git.PushFailAuth, Reason: "authentication failed for origin"}, git.PushBranch)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_not_pushed", alerts.LevelWarn, []string{prd.ID, "authentication failed for origin"},
			"Automaton "+prd.ID+" not pushed", "authentication failed for origin")
	})
	t.Run("push found secrets in shadow mode", func(t *testing.T) {
		m, prd := newSecretScanTestPRD(t)
		findings, _ := secretScanFindings()
		summary := git.RedactedFindingsSummary(findings)
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		m.recordPushOutcome(prd, git.PushResult{Pushed: true, Remote: "origin", Ref: "refs/heads/prd/p1", SHA: "abc123", SecretFindings: findings}, git.PushBranch)
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireCodedNotice(t, got[0], "automaton_push_secret_findings_shadow", alerts.LevelWarn, []string{prd.ID, "2", summary},
			"Automaton "+prd.ID+": 2 pre-push secret finding(s) (shadow mode)", summary)
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodeUnlandedAndFinishedWorkSitesPassTheirCodeAndValues(t *testing.T) {
	const end = " Review them under unlanded work in Housekeeping, or with `datawatch autonomous unlanded-work`."
	const title = "Pending Automaton branches above threshold"
	oldest := &UnlandedOldestPending{Branch: "automaton/e", Title: "Work e", AgeText: "5d 0h"}
	plain := &UnlandedOldestPending{Branch: "automaton/e", AgeText: "5d 0h"}
	cases := []struct {
		name    string
		pending int
		oldest  *UnlandedOldestPending
		code    string
		args    []string
		body    string
	}{
		{"many, none oldest", 5, nil, "unlanded_branches_over_threshold", []string{"5", "3"}, "5 pending Automaton branches wait for cleanup (threshold 3)." + end},
		{"many, oldest with title", 5, oldest, "unlanded_branches_over_threshold_oldest", []string{"5", "3", "automaton/e (Work e)", "5d 0h"},
			"5 pending Automaton branches wait for cleanup (threshold 3). The oldest is automaton/e (Work e), last commit 5d 0h ago." + end},
		{"many, oldest titled like its branch", 5, &UnlandedOldestPending{Branch: "automaton/e", Title: "automaton/e", AgeText: "5d 0h"}, "unlanded_branches_over_threshold_oldest",
			[]string{"5", "3", "automaton/e", "5d 0h"},
			"5 pending Automaton branches wait for cleanup (threshold 3). The oldest is automaton/e, last commit 5d 0h ago." + end},
		{"one, none oldest", 1, nil, "unlanded_branch_over_threshold", []string{"1", "3"}, "1 pending Automaton branch wait for cleanup (threshold 3)." + end},
		{"one, oldest without title", 1, plain, "unlanded_branch_over_threshold_oldest", []string{"1", "3", "automaton/e", "5d 0h"},
			"1 pending Automaton branch wait for cleanup (threshold 3). The oldest is automaton/e, last commit 5d 0h ago." + end},
	}
	for _, tc := range cases {
		t.Run("unlanded "+tc.name, func(t *testing.T) {
			requireCodedNotice(t, unlandedAlertNotice(tc.pending, 3, tc.oldest), tc.code, alerts.LevelWarn, tc.args, title, tc.body)
		})
	}
	t.Run("finished work digest without and with an overflow line", func(t *testing.T) {
		requireCodedNotice(t, finishedWorkNotice(2, "- a\n- b\n", 0), "finished_work_waiting", alerts.LevelWarn, []string{"2", "- a\n- b\n"},
			"Finished work waiting to land: 2",
			"2 Automaton(s) have finished work that is not on the default branch:\n- a\n- b\n")
		requireCodedNotice(t, finishedWorkNotice(17, "- a\n", 2), "finished_work_waiting_more", alerts.LevelWarn, []string{"17", "- a\n", "2"},
			"Finished work waiting to land: 17",
			"17 Automaton(s) have finished work that is not on the default branch:\n- a\n... and 2 more (datawatch autonomous finished-work lists them all)\n")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodeFinishedWorkDigestNamesHowManyRowsItLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name     string
		n        int
		code     string
		lastArgs []string
	}{
		{"one row", 1, "finished_work_waiting", nil},
		{"exactly one row more than the digest lists", finishedWorkDigestRows + 1, "finished_work_waiting_more", []string{"1"}},
		{"more rows than the digest lists", finishedWorkDigestRows + 2, "finished_work_waiting_more", []string{"2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ahead := map[string]string{}
			for i := 0; i < tc.n; i++ {
				ahead[fmt.Sprintf("work/b%d", i)] = "7\n"
			}
			r := newFWRig(t, &aumGit{ahead: ahead}, tc.n)
			c := &noticeCatcher{}
			r.h.m.SetAlertSink(c.sink)
			for i := 0; i < tc.n; i++ {
				r.finish(t, i, PRDCompleted, fmt.Sprintf("work/b%d", i), r.at.Add(-30*time.Hour))
			}
			r.h.m.RunFinishedWorkSweep(context.Background(), r.at)
			got := c.take()
			if len(got) != 1 {
				t.Fatalf("notices = %d, want 1", len(got))
			}
			args := got[0].Args()
			if got[0].Code() != tc.code || got[0].Level() != alerts.LevelWarn || args[0] != strconv.Itoa(tc.n) || strings.Join(args[2:], "|") != strings.Join(tc.lastArgs, "|") {
				t.Fatalf("notice = %q %q %q, want %s for %d rows", got[0].Code(), got[0].Level(), args, tc.code, tc.n)
			}
			title, _ := got[0].Text()
			if title != "Finished work waiting to land: "+strconv.Itoa(tc.n) {
				t.Errorf("title = %q", title)
			}
			if rows := strings.Count(args[1], "\n"); rows != min(tc.n, finishedWorkDigestRows) {
				t.Errorf("rows text holds %d lines, want %d", rows, min(tc.n, finishedWorkDigestRows))
			}
		})
	}
}
