// Owner restart rule (2026-11-27) and docs/api/sessions.md "Task delivery on launch":
// a claim nothing shows arrived is not delivered or complete, and is paused with an alert.

package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rcpBusyPane is the screen of the report: a woken start-up hook turn, an
// empty box and no sign of the task.
const rcpBusyPane = "● Stop hook feedback\n· Tinkering… (27s)\n" +
	"──────────\n❯ \n──────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"

const rcpDonePane = "  DATAWATCH_COMPLETE: startup check finished\n" +
	"──────────\n❯ \n──────────\n  ? for shortcuts"

func rcpShownPane(task string) string {
	return "❯ " + task + "\n\n● Looking at the folder.\n──────────\n❯ \n──────────\n  ? for shortcuts"
}

type rcpEnv struct {
	m      *Manager
	fake   *FakeTmux
	sess   *Session
	sched  *ScheduleStore
	alerts []ScheduleAlert
}

func rcpAttach(t *testing.T, m *Manager) (*ScheduleStore, *[]ScheduleAlert) {
	t.Helper()
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.SetScheduleStore(store)
	var got []ScheduleAlert
	m.SetScheduleAlertHook(func(a ScheduleAlert) { got = append(got, a) })
	return store, &got
}

func rcpBoot(t *testing.T, pane string) *rcpEnv {
	t.Helper()
	b, fake, sess := rddSetup(t, pane, "")
	cur, _ := b.GetSession(sess.FullID)
	b.store.Mutate(func() { cur.OneShot = true })
	store, alerts := rcpAttach(t, b)
	rddResume(t, b)
	e := &rcpEnv{m: b, fake: fake, sess: cur, sched: store}
	e.alerts = *alerts
	return e
}

func (e *rcpEnv) snap() Session {
	cur, _ := e.m.GetSession(e.sess.FullID)
	return e.m.store.Snapshot(cur)
}

func (e *rcpEnv) paused(t *testing.T) ScheduledCommand {
	t.Helper()
	for _, sc := range e.sched.List(SchedPending) {
		if sc.SessionID == e.sess.FullID && sc.NotTypedAgain {
			return *sc
		}
	}
	t.Fatal("the task is not listed as paused")
	return ScheduledCommand{}
}

func (e *rcpEnv) pass() { e.m.processScheduledItems(context.Background()) }

func (e *rcpEnv) wantUnshown(t *testing.T) {
	t.Helper()
	s := e.snap()
	if s.TaskVerifiedAt != nil || !s.TaskDeliveryUnverified {
		t.Fatalf("a task nothing shows arrived is marked delivered: verified=%v unverified=%v", s.TaskVerifiedAt, s.TaskDeliveryUnverified)
	}
	if n := rddTyped(e.fake); n != 0 {
		t.Fatalf("task typed %d times, want 0", n)
	}
}

func TestRestartClaim_BusyScreenIsPausedWithAnAlertAndNeverRetyped(t *testing.T) {
	e := rcpBoot(t, rcpBusyPane)
	e.wantUnshown(t)
	sc := e.paused(t)
	if !strings.Contains(sc.LastError, "cannot show that this task arrived") {
		t.Fatalf("reason = %q", sc.LastError)
	}
	if len(e.alerts) != 1 || !e.alerts[0].InputBox || !e.alerts[0].Schedule.NotTypedAgain {
		t.Fatalf("alerts = %+v, want one for the paused task", e.alerts)
	}

	// The hook's turn ends: the box is empty, but nothing proves nothing was done.
	tdrSetPane(e.fake, e.sess.TmuxSession, tdIdlePane)
	e.pass()
	e.pass()
	e.wantUnshown(t)
	e.paused(t)
	if s := e.snap(); s.State.IsTerminal() {
		t.Fatalf("paused session ended: %s", s.State)
	}
	if !e.m.TaskWaitsForBox(e.sess.FullID) {
		t.Fatal("a paused task must keep silence checks off its session")
	}
}

func TestRestartClaim_OneShotNeverReadsCompleteButAPersonMaySayIt(t *testing.T) {
	e := rcpBoot(t, rcpBusyPane)
	tdrSetPane(e.fake, e.sess.TmuxSession, rcpDonePane)
	if got := e.m.ReapFinishedOneShots(); len(got) != 0 {
		t.Fatalf("reaped %v: a task never shown to arrive read complete", got)
	}
	if s := e.snap(); s.State == StateComplete {
		t.Fatal("state complete")
	}
	if err := e.m.OverrideState(e.sess.FullID, StateComplete, "operator"); err != nil {
		t.Fatal(err)
	}
	if s := e.snap(); s.State != StateComplete {
		t.Fatalf("a person's complete was refused: %s", s.State)
	}
}

func TestRestartClaim_GoneTerminalWithACompletionLineIsNotComplete(t *testing.T) {
	b, fake, sess := rddSetup(t, rcpBusyPane, "DATAWATCH_COMPLETE: startup check finished\n")
	if err := fake.KillSession(sess.TmuxSession); err != nil {
		t.Fatal(err)
	}
	b.FinaliseGoneSessions(time.Now())
	cur, _ := b.GetSession(sess.FullID)
	if s := b.store.Snapshot(cur); s.State != StateFailed {
		t.Fatalf("state = %s, want failed", s.State)
	}
}

// The task is later shown above the box, as when the person sends it.
func TestRestartClaim_PausedTaskShownLaterIsVerifiedWithoutTyping(t *testing.T) {
	e := rcpBoot(t, rcpBusyPane)
	e.paused(t)
	tdrSetPane(e.fake, e.sess.TmuxSession, rcpShownPane(rddTask))
	e.pass()
	if s := e.snap(); s.TaskVerifiedAt == nil {
		t.Fatal("a task shown on screen is still unverified")
	}
	if n := rddTyped(e.fake); n != 0 {
		t.Fatalf("task typed %d times", n)
	}
	if e.sched.taskIsHeld(e.sess.FullID) {
		t.Fatal("the paused entry stayed open")
	}
}

func TestRestartClaim_UnsentTextIsPausedWithAnAlert(t *testing.T) {
	e := rcpBoot(t, "──────────\n❯ "+rddTask+"\n──────────\n  ? for shortcuts")
	e.wantUnshown(t)
	e.paused(t)
	if len(e.alerts) != 1 {
		t.Fatalf("alerts = %d, want 1", len(e.alerts))
	}
}

func TestRestartClaim_BusyWithTheTaskOnScreenIsDelivered(t *testing.T) {
	pane := "❯ " + rddTask + "\n\n✻ Reading… (38s · esc to interrupt)\n──────────\n❯ \n──────────\n  esc to interrupt"
	e := rcpBoot(t, pane)
	if s := e.snap(); s.TaskVerifiedAt == nil {
		t.Fatal("a worker visibly on its task reads as unverified")
	}
	if e.sched.taskIsHeld(e.sess.FullID) || len(e.alerts) != 0 {
		t.Fatal("a delivered task was paused")
	}
}

func TestRestartClaim_NoInputBoxWithinTheWindowIsPaused(t *testing.T) {
	b, fake, sess := rddSetup(t, "Welcome to Claude Code\nloading…", "")
	store, alerts := rcpAttach(t, b)
	tdrInstallFakeClock(t, b, time.Now())
	rddResume(t, b)
	pollUntil(t, 20*time.Second, func() bool { return store.taskIsHeld(sess.FullID) }, "the claim was never paused")
	b.WaitBackground()
	if len(*alerts) != 1 || rddTyped(fake) != 0 {
		t.Fatalf("alerts = %d, typed = %d", len(*alerts), rddTyped(fake))
	}
}

func TestRestartClaim_CancelledPauseIsNotRetypedByALaterRestart(t *testing.T) {
	e := rcpBoot(t, rcpBusyPane)
	if err := e.sched.Cancel(e.paused(t).ID); err != nil {
		t.Fatal(err)
	}
	tdrSetPane(e.fake, e.sess.TmuxSession, tdIdlePane)
	e.m.recoverUnverifiedDeliveries(context.Background())
	time.Sleep(claimEmptyStable + 2*time.Second)
	e.wantUnshown(t)
}

// sessions-deep-dive "What a refusal does": a working agent at the end of the
// delivery window is left running; with no task on screen it is not delivered.
func TestTaskDelivery_WorkingAtWindowEndIsPausedNotDelivered(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	sess := tdrSaveWaiting(t, mgr, "tdw9")
	start := time.Now()
	sess.State, sess.BackendFamily, sess.DaemonDeliversTask, sess.Task = StateRunning, "claude-code", true, tdTask
	sess.LastChannelEventAt = start
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	mgr.paneChildFn = func(string) bool { return true }
	tdrSetPane(fake, sess.TmuxSession, rcpBusyPane)
	store, alerts := rcpAttach(t, mgr)
	tdrInstallFakeClock(t, mgr, start)
	if !mgr.ClaimTaskDelivery(sess.FullID) {
		t.Fatal("ClaimTaskDelivery lost the claim")
	}
	if err := mgr.DeliverOneShotTask(sess.FullID, tdTask, 1, 3*time.Second, time.Millisecond); err == nil {
		t.Fatal("delivery reported success with nothing typed")
	}
	cur, _ := mgr.GetSession(sess.FullID)
	s := mgr.store.Snapshot(cur)
	if s.TaskVerifiedAt != nil || !s.TaskDeliveryUnverified || s.State.IsTerminal() {
		t.Fatalf("verified=%v unverified=%v state=%s", s.TaskVerifiedAt, s.TaskDeliveryUnverified, s.State)
	}
	if !store.taskIsHeld(sess.FullID) || len(*alerts) != 1 || taskSends(fake, sess.TmuxSession, tdTask) != 0 {
		t.Fatalf("held=%v alerts=%d", store.taskIsHeld(sess.FullID), len(*alerts))
	}
}

// The report's verified case: with no restart, a turn that outlasts one window
// ends before the last one, and the task is typed once.
func TestTaskDelivery_TurnEndingBeforeTheLastWindowStillGetsTheTask(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	sess := tdrSaveWaiting(t, mgr, "tdw8")
	start := time.Now()
	sess.State, sess.BackendFamily, sess.DaemonDeliversTask, sess.Task = StateRunning, "claude-code", true, rddTask
	sess.LastChannelEventAt = start
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	mgr.paneChildFn = func(string) bool { return true }
	tdrSetPane(fake, sess.TmuxSession, rcpBusyPane)
	store, alerts := rcpAttach(t, mgr)
	clock := tdrInstallFakeClock(t, mgr, start)
	mgr.sleepFn = func(d time.Duration) {
		clock.sleep(d)
		switch {
		case rddTyped(fake) > 0:
			tdrSetPane(fake, sess.TmuxSession, rcpShownPane(rddTask))
		case clock.now().Sub(start) > 4*time.Second:
			tdrSetPane(fake, sess.TmuxSession, tdIdlePane)
		}
	}
	if !mgr.ClaimTaskDelivery(sess.FullID) {
		t.Fatal("ClaimTaskDelivery lost the claim")
	}
	if err := mgr.DeliverOneShotTask(sess.FullID, rddTask, 3, 3*time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	cur, _ := mgr.GetSession(sess.FullID)
	if s := mgr.store.Snapshot(cur); s.TaskVerifiedAt == nil || rddTyped(fake) != 1 {
		t.Fatalf("verified=%v typed=%d, want delivered once", s.TaskVerifiedAt, rddTyped(fake))
	}
	if store.taskIsHeld(sess.FullID) || len(*alerts) != 0 {
		t.Fatal("a delivered task was paused")
	}
}
