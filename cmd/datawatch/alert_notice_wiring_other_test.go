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
	"github.com/dmz006/datawatch/internal/delivery"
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
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1", len(all))
	}
	if got := all[0]; got.Code != "schedule_spawn_gave_up" || got.Level != alertspkg.LevelError || got.Source != "system" || !reflect.DeepEqual(got.Args, []string{"detector", "ab12", "4", "tmux exploded"}) {
		t.Fatalf("alert = %+v, want schedule_spawn_gave_up error [detector ab12 4 tmux exploded] from the system", got)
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
	if a := all[0]; a.Code != "session_startup_dialog_left" || a.Level != alertspkg.LevelWarn || a.Source != "system" || a.SessionID != "" || !reflect.DeepEqual(a.Args, []string{"Left at a dialog", "aa01"}) {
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
	wantCodes := []string{"capacity_operator_over_limit", "capacity_operator_over_session_cap", "capacity_pool_over_limit_after_restart"}
	wantArgs := [][]string{{"start-1", "llm:claude-code is 1 over its limit of 1"}, {"2", "10", "5"}, {"llm:pi-prompt", "8", "3"}}
	for i, n := range got {
		title, body := n.Text()
		if n.Code() != wantCodes[i] || n.Level() != alertspkg.LevelWarn || !reflect.DeepEqual(n.Args(), wantArgs[i]) ||
			title != wantTitles[i] || !strings.HasPrefix(body, wantBodies[i]) {
			t.Fatalf("notice %d = code %q level %q args %q %q / %q, want %q %q... ", i, n.Code(), n.Level(), n.Args(), title, body, wantCodes[i], wantBodies[i])
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeOtherDeliveryTellAndRulesAlarmRaiseErrorNotices(t *testing.T) {
	var got []alertspkg.Notice
	d := deliveryDeps{alert: func(n alertspkg.Notice) { got = append(got, n) }}
	(&deliveryWiring{}).tell(d, nil, "entry", "state", alertspkg.CodeDeliveryRequestsOffKey.Notice(alertspkg.LevelError, "no key"))
	if err := (&rulesAlarm{alert: d.alert}).Raise(51); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sink took %d notices, want 2", len(got))
	}
	if title, _ := got[0].Text(); got[0].Code() != "delivery_requests_off_key" || got[0].Level() != alertspkg.LevelError || title != "Delivery requests are off" || !reflect.DeepEqual(got[0].Args(), []string{"no key"}) {
		t.Fatalf("tell notice = code %q level %q args %q %q", got[0].Code(), got[0].Level(), got[0].Args(), title)
	}
	if title, body := got[1].Text(); got[1].Code() != "rules_changed_for_many_sessions" || got[1].Level() != alertspkg.LevelError || title != "Rules changed for many sessions" ||
		body != "51 sessions still wait for a rules request." || !reflect.DeepEqual(got[1].Args(), []string{"51"}) {
		t.Fatalf("rules alarm notice = code %q level %q args %q %q / %q", got[1].Code(), got[1].Level(), got[1].Args(), title, body)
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
	title, body := got[0].Text()
	if a := got[0].Args(); got[0].Code() != "evaluation_run_closed" || got[0].Level() != alertspkg.LevelWarn || len(a) != 3 || a[0] != "gone" || a[1] != "missing-suite" ||
		title != "Evaluation run closed" || !strings.HasPrefix(body, `Run gone of suite "missing-suite" was cut off by a restart and the suite could not be loaded: `) {
		t.Fatalf("notice = code %q args %q text %q / %q", got[0].Code(), got[0].Args(), title, body)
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
	title, body := got[0].Text()
	if got[0].Code() != "inbound_item_paused" || got[0].Level() != alertspkg.LevelWarn || len(got[0].Args()) != 3 || got[0].Args()[0] != "a" || title != "Saved inbound item paused" || !strings.HasPrefix(body, "Item a in ") {
		t.Fatalf("notice = code %q args %q text %q / %q", got[0].Code(), got[0].Args(), title, body)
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
	want := scheduleAlertNotice(session.ScheduleAlert{Schedule: *cur, Outcome: out, Err: cause})
	all := store.List()
	if len(all) != 1 {
		t.Fatalf("store holds %d alerts, want 1", len(all))
	}
	if a := all[0]; a.Code == "external" || a.Code != want.Code() || a.Level != want.Level() || a.Source != "system" || !reflect.DeepEqual(a.Args, want.Args()) {
		t.Fatalf("alert = %+v, want %s %q %q from the system", a, want.Code(), want.Level(), want.Args())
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
	if got[0].Code() != "automata_waiting_for_capacity" || got[0].Level() != alertspkg.LevelWarn ||
		!reflect.DeepEqual(got[0].Args(), []string{"task-long", "prd-1", "45m0s", "no free slot"}) ||
		title != "Automata waiting for capacity" || body != "Task task-long (Automaton prd-1) has waited 45m0s: no free slot" {
		t.Fatalf("notice = code %q level %q args %q %q / %q", got[0].Code(), got[0].Level(), got[0].Args(), title, body)
	}
	alertLongWaits(nil, alerted, sink)
	if len(alerted) != 0 {
		t.Fatalf("alerted = %v, want it cleared when the waiter left", alerted)
	}
}

func scheduleAlertText(a session.ScheduleAlert) (alertspkg.Level, string, string) {
	n := scheduleAlertNotice(a)
	title, body := n.Text()
	return n.Level(), title, body
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScheduleAlertNoticeCarriesItsCodeAndValuesForEveryShape(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 30, 15, 0, time.Local)
	base := func() session.ScheduledCommand {
		return session.ScheduledCommand{ID: "s1", ScheduleName: "nightly", SessionID: "claude-1", State: session.SchedFailed}
	}
	named := func() session.ScheduledCommand { sc := base(); sc.SessionName = "builder"; return sc }
	input := func(sc session.ScheduledCommand) session.ScheduledCommand {
		sc.LastError = "screen not readable"
		return sc
	}
	notTyped := func(sc session.ScheduledCommand) session.ScheduledCommand {
		sc = input(sc)
		sc.NotTypedAgain = true
		return sc
	}
	state := func(st string) session.ScheduledCommand { sc := base(); sc.State = st; return sc }
	sendFailed := base()
	sendFailed.ConsecutiveFailures, sendFailed.RunAt = 2, at
	unnamed := session.ScheduledCommand{ID: "zz"}
	cases := []struct {
		name  string
		alert session.ScheduleAlert
		code  string
		level alertspkg.Level
		title string
		args  []string
	}{
		{"count", session.ScheduleAlert{Schedule: base(), Count: 3, Settled: "a: x"}, "schedule_commands_not_run", alertspkg.LevelWarn, "3 scheduled commands did not run", []string{"3", "a: x"}},
		{"settled", session.ScheduleAlert{Schedule: base(), Settled: "its session ended (complete)"}, "schedule_command_not_run", alertspkg.LevelWarn, "Scheduled command did not run: nightly", []string{"nightly", "s1", "claude-1", "failed", "its session ended (complete)"}},
		{"settled named", session.ScheduleAlert{Schedule: named(), Settled: "its session ended (complete)"}, "schedule_command_not_run_named", alertspkg.LevelWarn, "Scheduled command did not run: nightly", []string{"nightly", "s1", "builder", "failed", "its session ended (complete)"}},
		{"task paused", session.ScheduleAlert{Schedule: notTyped(base()), InputBox: true}, "schedule_task_paused", alertspkg.LevelWarn, "Task paused, not shown to have arrived: nightly", []string{"nightly", "s1", "claude-1", "screen not readable"}},
		{"task paused named", session.ScheduleAlert{Schedule: notTyped(named()), InputBox: true}, "schedule_task_paused_named", alertspkg.LevelWarn, "Task paused, not shown to have arrived: nightly", []string{"nightly", "s1", "builder", "screen not readable"}},
		{"message waiting", session.ScheduleAlert{Schedule: input(base()), InputBox: true}, "schedule_message_waiting", alertspkg.LevelWarn, "Message waiting for the input box: nightly", []string{"nightly", "s1", "claude-1", "screen not readable"}},
		{"message waiting named", session.ScheduleAlert{Schedule: input(named()), InputBox: true}, "schedule_message_waiting_named", alertspkg.LevelWarn, "Message waiting for the input box: nightly", []string{"nightly", "s1", "builder", "screen not readable"}},
		{"send failed", session.ScheduleAlert{Schedule: sendFailed, SendFailed: true, Err: errors.New("exit status 1")}, "schedule_send_failed", alertspkg.LevelWarn, "Scheduled command send failed: nightly", []string{"nightly", "s1", "2", "exit status 1", "2026-12-18 09:30"}},
		{"cut off failed", session.ScheduleAlert{Schedule: state(session.SchedFailed), Interrupted: true}, "schedule_cut_off_failed", alertspkg.LevelWarn, "Scheduled command cut off by a restart: nightly", []string{"nightly", "s1"}},
		{"cut off pending", session.ScheduleAlert{Schedule: state(session.SchedPending), Interrupted: true}, "schedule_cut_off_pending", alertspkg.LevelWarn, "Scheduled command cut off by a restart: nightly", []string{"nightly", "s1"}},
		{"cut off done", session.ScheduleAlert{Schedule: state(session.SchedDone), Interrupted: true}, "schedule_cut_off_done", alertspkg.LevelWarn, "Scheduled command cut off by a restart: nightly", []string{"nightly", "s1"}},
		{"no session", session.ScheduleAlert{Schedule: named(), NoSession: true}, "schedule_waiting_for_session", alertspkg.LevelWarn, "Schedule is waiting for a session: nightly", []string{"nightly", "s1", "builder"}},
		{"wait limit", session.ScheduleAlert{Schedule: base(), Err: errors.New("gave up after 12 hours"), Outcome: session.StartFailure{GaveUp: true, WaitLimit: true}}, "schedule_spawn_gave_up_waiting", alertspkg.LevelError, "Scheduled spawn gave up waiting for capacity: nightly", []string{"nightly", "s1", "gave up after 12 hours"}},
		{"gave up", session.ScheduleAlert{Schedule: base(), Err: errors.New("tmux exploded"), Outcome: session.StartFailure{GaveUp: true, Consecutive: 5}}, "schedule_spawn_gave_up", alertspkg.LevelError, "Scheduled spawn gave up: nightly", []string{"nightly", "s1", "5", "tmux exploded"}},
		{"waiting for capacity", session.ScheduleAlert{Schedule: base(), Err: errors.New("max sessions (20) reached"), Outcome: session.StartFailure{Wait: true, Waits: 3, NextAt: at}}, "schedule_spawn_waiting", alertspkg.LevelWarn, "Scheduled spawn is waiting for capacity: nightly", []string{"nightly", "s1", "3", "max sessions (20) reached", "09:30:15"}},
		{"failed, will retry", session.ScheduleAlert{Schedule: base(), Err: errors.New("tmux exploded"), Outcome: session.StartFailure{Consecutive: 2}}, "schedule_spawn_failed", alertspkg.LevelWarn, "Scheduled spawn failed: nightly", []string{"nightly", "s1", "2", "tmux exploded"}},
		{"failed, rearmed", session.ScheduleAlert{Schedule: base(), Err: errors.New("tmux exploded"), Outcome: session.StartFailure{Consecutive: 2, Rearmed: true, NextAt: at}}, "schedule_spawn_failed_rearmed", alertspkg.LevelWarn, "Scheduled spawn failed: nightly", []string{"nightly", "s1", "2", "tmux exploded", "2026-12-18 09:30"}},
		{"unnamed schedule", session.ScheduleAlert{Schedule: unnamed, Err: errors.New("x"), Outcome: session.StartFailure{Consecutive: 1}}, "schedule_spawn_failed", alertspkg.LevelWarn, "Scheduled spawn failed: zz", []string{"zz", "zz", "1", "x"}},
	}
	for _, c := range cases {
		n := scheduleAlertNotice(c.alert)
		title, _ := n.Text()
		if n.Code() != c.code || n.Level() != c.level || title != c.title || !reflect.DeepEqual(n.Args(), c.args) {
			t.Errorf("%s: notice = code %q level %q title %q args %q, want %q %q %q %q", c.name, n.Code(), n.Level(), title, n.Args(), c.code, c.level, c.title, c.args)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSlotFreedNoticePicksTheCodeOfThePool(t *testing.T) {
	n := slotFreedNotice("llm:claude-code", "Task t1", "the session ended")
	if title, body := n.Text(); n.Code() != "capacity_slot_freed" || n.Level() != alertspkg.LevelWarn || title != "Capacity slot freed" ||
		body != "Freed a llm:claude-code slot held by Task t1: the session ended" || !reflect.DeepEqual(n.Args(), []string{"llm:claude-code", "Task t1", "the session ended"}) {
		t.Fatalf("notice = code %q level %q args %q %q / %q", n.Code(), n.Level(), n.Args(), title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDeliveryRequestStoreAlertsCarryTheirCodes(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DataDir = "/var/dw"
	var got []alertspkg.Notice
	d := deliveryDeps{cfg: cfg, alert: func(n alertspkg.Notice) { got = append(got, n) }}
	w := &deliveryWiring{}
	w.tellRequestsOff(d, nil, errors.New("bad manifest"))
	w.tellKeyUnusable(d, errors.New("no key"))
	w.tellRepaired(d, nil, &delivery.RepairReport{Folder: "/var/dw/queue.d/repair-1", Manifest: true})
	if len(got) != 3 {
		t.Fatalf("sink took %d notices, want 3", len(got))
	}
	wantCodes := []string{"delivery_requests_off", "delivery_requests_off_key", "delivery_request_store_repaired"}
	for i, n := range got {
		if n.Code() != wantCodes[i] || n.Level() != alertspkg.LevelError {
			t.Errorf("notice %d = code %q level %q, want %q error", i, n.Code(), n.Level(), wantCodes[i])
		}
	}
	if want := []string{"/var/dw/queue.d", "bad manifest"}; !reflect.DeepEqual(got[0].Args(), want) {
		t.Errorf("requests off args = %q, want %q", got[0].Args(), want)
	}
	if want := []string{"no key"}; !reflect.DeepEqual(got[1].Args(), want) {
		t.Errorf("key unusable args = %q, want %q", got[1].Args(), want)
	}
	if title, body := got[2].Text(); title != "Delivery request store repaired" || !strings.Contains(body, "Rebuilt: the manifest") || !strings.Contains(body, "/var/dw/queue.d/repair-1") {
		t.Errorf("repaired notice = %q / %q", title, body)
	}
}
