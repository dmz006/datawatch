package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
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
	requireExternalNotice(t, got[0], alerts.LevelWarn, "Archived Automata with unlanded branches",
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
	if len(got) != 1 || got[0].Code() != "external" || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("host load notices = %d, first %+v", len(got), got)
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
	if got[0].Code() != "external" || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("notice = %q %q", got[0].Code(), got[0].Level())
	}
	if title, _ := got[0].Text(); title != unlandedAlertTitle {
		t.Fatalf("title = %q, want %q", title, unlandedAlertTitle)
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
		if got[0].Code() != "external" || got[0].Level() != want {
			t.Fatalf("%s: notice = %q %q, want external %q", mode, got[0].Code(), got[0].Level(), want)
		}
		if title, _ := got[0].Text(); title != modelNotServedAlertTitle {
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
		{"merge blocked", func() { m.alertMergeBlocked(task, &MergeBlock{Reason: "conflict", Action: "resolve it"}) }, alerts.LevelWarn, "Automaton merge blocked"},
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
