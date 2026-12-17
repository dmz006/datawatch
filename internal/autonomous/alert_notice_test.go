package autonomous

import (
	"context"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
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
