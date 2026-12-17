package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/evals"
	"github.com/dmz006/datawatch/internal/inboundq"
	"github.com/dmz006/datawatch/internal/session"
)

func otherNoticeStore(t *testing.T) *alertspkg.Store {
	t.Helper()
	store, err := alertspkg.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func wantExternalNotice(t *testing.T, n alertspkg.Notice, level alertspkg.Level) (title, body string) {
	t.Helper()
	if n.Code() != "external" || n.Level() != level || len(n.Args()) != 2 {
		t.Fatalf("notice = code %q level %q args %q, want external %q with two args", n.Code(), n.Level(), n.Args(), level)
	}
	return n.Text()
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherStoreSinksKeepLevelSessionAndSource(t *testing.T) {
	store := otherNoticeStore(t)
	systemNoticeSink(store)(alertspkg.ExternalNotice(alertspkg.LevelError, "sys title", "sys body"))
	sessionNoticeSink(store)("host-ab12", alertspkg.ExternalNotice(alertspkg.LevelInfo, "sess title", "sess body"))
	queueNoticeSink(store)(alertspkg.ExternalNotice(alertspkg.LevelWarn, "queue title", "queue body"))
	want := map[string]struct {
		level   alertspkg.Level
		session string
		source  string
	}{
		"sys title":   {alertspkg.LevelError, "", "system"},
		"sess title":  {alertspkg.LevelInfo, "host-ab12", ""},
		"queue title": {alertspkg.LevelWarn, "", ""},
	}
	all := store.List()
	if len(all) != 3 {
		t.Fatalf("store holds %d alerts, want 3", len(all))
	}
	for _, a := range all {
		w, ok := want[a.Args[0]]
		if !ok || a.Code != "external" || a.Level != w.level || a.SessionID != w.session || a.Source != w.source || a.SkipCommFanout {
			t.Fatalf("alert %q = %+v, want %+v", a.Args[0], a, w)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherScheduleHookStoresTheSameTextAtTheSameLevel(t *testing.T) {
	store := otherNoticeStore(t)
	alertspkg.SetGlobal(store)
	t.Cleanup(func() { alertspkg.SetGlobal(nil) })
	a := session.ScheduleAlert{Schedule: session.ScheduledCommand{ID: "ab12", ScheduleName: "detector"}, Err: errors.New("tmux exploded"),
		Outcome: session.StartFailure{GaveUp: true, Consecutive: 4}}
	scheduleNoticeHook(a)
	level, title, body := scheduleAlertText(a)
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1", len(all))
	}
	if got := all[0]; got.Code != "external" || got.Level != level || level != alertspkg.LevelError || got.Source != "system" || !reflect.DeepEqual(got.Args, []string{title, body}) {
		t.Fatalf("alert = %+v, want external %q [%q %q] from the system", got, level, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherSessionNoticeHookStoresASystemWarning(t *testing.T) {
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.WithFakeTmux()
	if err := mgr.SaveSession(&session.Session{ID: "aa01", FullID: "testhost-aa01", Hostname: "testhost", State: session.StateRunning}); err != nil {
		t.Fatal(err)
	}
	store := otherNoticeStore(t)
	alertspkg.SetGlobal(store)
	t.Cleanup(func() { alertspkg.SetGlobal(nil) })
	reportSessionNotices(mgr)
	mgr.ReportStartupDialogLeft("testhost-aa01", "Left at a dialog")
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1", len(all))
	}
	if a := all[0]; a.Code != "external" || a.Level != alertspkg.LevelWarn || a.Source != "system" || a.SessionID != "" || !reflect.DeepEqual(a.Args, []string{"Left at a dialog", "session aa01"}) {
		t.Fatalf("alert = %+v", a)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherCapacityNoticesAreWarningsWithTheirText(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Autonomous.CapacityOperatorOverageAlert = true
	var got []alertspkg.Notice
	sink := func(n alertspkg.Notice) { got = append(got, n) }
	operatorOverageNotice(cfg, sink)(capacity.Lease{Holder: "start-1", Overage: []capacity.Overage{{Pool: "llm:claude-code", Limit: 1, Over: 1}}})
	overSessionCapNotice(cfg, sink)("operator", 2)
	adoptOverLimitNotice(sink)("llm:pi-prompt", 8, 3)
	if len(got) != 3 {
		t.Fatalf("sink took %d notices, want 3", len(got))
	}
	wantTitles := []string{"Operator session started over a capacity limit", "Operator session started above the session cap", "Pool over its limit after the restart"}
	wantBodies := []string{
		"Session start-1 was admitted as an operator start: llm:claude-code is 1 over its limit of 1. Autonomous work waits until the pool is back under its limit.",
		"An operator session started 2 above session.max_sessions (",
		"llm:pi-prompt holds 8 sessions against a limit of 3 after the restart re-adopted running work.",
	}
	for i, n := range got {
		title, body := wantExternalNotice(t, n, alertspkg.LevelWarn)
		if title != wantTitles[i] || !strings.HasPrefix(body, wantBodies[i]) {
			t.Fatalf("notice %d = %q / %q, want %q / %q...", i, title, body, wantTitles[i], wantBodies[i])
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherDeliveryTellAndRulesAlarmRaiseErrorNotices(t *testing.T) {
	var got []alertspkg.Notice
	d := deliveryDeps{alert: func(n alertspkg.Notice) { got = append(got, n) }}
	(&deliveryWiring{}).tell(d, nil, "entry", "state", "Delivery check failed", "the check could not start")
	if err := (&rulesAlarm{alert: d.alert}).Raise(51); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sink took %d notices, want 2", len(got))
	}
	if title, body := wantExternalNotice(t, got[0], alertspkg.LevelError); title != "Delivery check failed" || body != "the check could not start" {
		t.Fatalf("tell notice = %q / %q", title, body)
	}
	if title, body := wantExternalNotice(t, got[1], alertspkg.LevelError); title != "Rules changed for many sessions" || body != "51 sessions still wait for a rules request." {
		t.Fatalf("rules alarm notice = %q / %q", title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherJudgePrintsTheAlertWhenNoSinkIsWired(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	emitJudgeAlert(nil, alertspkg.ExternalNotice(alertspkg.LevelError, "Judge held", "held after retries"))
	os.Stdout = old
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "[error] Judge held: held after retries\n" {
		t.Fatalf("printed %q", out)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherEvalRunWithoutItsSuiteIsClosedWithAWarning(t *testing.T) {
	r := evals.NewRunner(t.TempDir())
	if err := os.MkdirAll(r.RunsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(&evals.Run{ID: "gone", Suite: "missing-suite", Status: evals.StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.RunsDir(), "gone.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	var got []alertspkg.Notice
	r.ResumeInterrupted(func(n alertspkg.Notice) { got = append(got, n) })
	if len(got) != 1 {
		t.Fatalf("sink took %d notices, want 1", len(got))
	}
	title, body := wantExternalNotice(t, got[0], alertspkg.LevelWarn)
	if title != "Evaluation run closed" || !strings.HasPrefix(body, `Run gone of suite "missing-suite" was cut off by a restart and the suite could not be loaded: `) {
		t.Fatalf("notice = %q / %q", title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherInboundQueueHoldsAWarningUntilTheSinkIsSet(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	q, err := inboundq.Open(p, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = q.Add("a", []byte(`1`))
	if err := q.Start("a"); err != nil {
		t.Fatal(err)
	}
	q2, err := inboundq.Open(p, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	q2.Recover()
	var got []alertspkg.Notice
	q2.SetAlert(func(n alertspkg.Notice) { got = append(got, n) })
	if len(got) != 1 {
		t.Fatalf("sink took %d notices, want 1", len(got))
	}
	if title, body := wantExternalNotice(t, got[0], alertspkg.LevelWarn); title != "Saved inbound item paused" || !strings.HasPrefix(body, "Item a in ") {
		t.Fatalf("notice = %q / %q", title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherWiredScheduleRearmStoresTheFailureAlertAsAWarning(t *testing.T) {
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	sched, err := session.NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetScheduleStore(sched)
	sc, err := sched.Add("testhost-aa01", "echo hi", time.Now(), "")
	if err != nil {
		t.Fatal(err)
	}
	wireScheduleRearm(mgr, config.DefaultConfig())
	store := otherNoticeStore(t)
	alertspkg.SetGlobal(store)
	t.Cleanup(func() { alertspkg.SetGlobal(nil) })
	cause := errors.New("tmux exploded")
	out := mgr.RecordScheduleStartFailure(sc, cause)
	cur, ok := sched.Get(sc.ID)
	if !ok {
		t.Fatal("schedule is gone")
	}
	level, title, body := scheduleAlertText(session.ScheduleAlert{Schedule: *cur, Outcome: out, Err: cause})
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1", len(all))
	}
	if a := all[0]; a.Code != "external" || a.Level != level || a.Source != "system" || !reflect.DeepEqual(a.Args, []string{title, body}) {
		t.Fatalf("alert = %+v, want external %q [%q %q] from the system", a, level, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherLazySessionSinkWaitsForTheStoreThenKeepsTheSession(t *testing.T) {
	var holder atomic.Pointer[alertspkg.Store]
	sink := lazySessionNoticeSink(&holder)
	sink("host-ab12", alertspkg.ExternalNotice(alertspkg.LevelWarn, "before", "no store yet"))
	store := otherNoticeStore(t)
	holder.Store(store)
	sink("host-ab12", alertspkg.ExternalNotice(alertspkg.LevelWarn, "Rate-limit fallback not started", "no profile"))
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1 (the one raised after the store was set)", len(all))
	}
	if a := all[0]; a.Code != "external" || a.Level != alertspkg.LevelWarn || a.SessionID != "host-ab12" || !reflect.DeepEqual(a.Args, []string{"Rate-limit fallback not started", "no profile"}) {
		t.Fatalf("alert = %+v", a)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherLongCapacityWaitRaisesOneWarningUntilTheWaiterLeaves(t *testing.T) {
	var got []alertspkg.Notice
	sink := func(n alertspkg.Notice) { got = append(got, n) }
	alerted := map[string]bool{}
	waiting := []capacity.Waiter{
		{Holder: "task-long", PRDID: "prd-1", Since: time.Now().Add(-45 * time.Minute), Reason: "no free slot"},
		{Holder: "task-new", PRDID: "prd-2", Since: time.Now().Add(-time.Minute), Reason: "no free slot"},
	}
	alertLongWaits(waiting, alerted, sink)
	alertLongWaits(waiting, alerted, sink)
	if len(got) != 1 {
		t.Fatalf("raised %d notices, want 1 (the long waiter once)", len(got))
	}
	title, body := got[0].Text()
	if got[0].Code() != "external" || got[0].Level() != alertspkg.LevelWarn || title != "Automata waiting for capacity" ||
		body != "Task task-long (PRD prd-1) has waited 45m0s: no free slot" {
		t.Fatalf("notice = code %q level %q %q / %q", got[0].Code(), got[0].Level(), title, body)
	}
	alertLongWaits(nil, alerted, sink)
	if len(alerted) != 0 {
		t.Fatalf("alerted = %v, want it cleared when the waiter left", alerted)
	}
}
