package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
)

// heldTaskManager is a manager with a fake terminal showing text a person has
// not sent, and a schedule store to hold messages in.
func heldTaskManager(t *testing.T, family string) (*session.Manager, *session.Session) {
	t.Helper()
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	trackSessionManager(t, mgr)
	fake := mgr.WithFakeTmux()
	store, err := session.NewScheduleStore(t.TempDir() + "/schedule.json")
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetScheduleStore(store)
	sess := &session.Session{ID: "ht01", FullID: "testhost-ht01", Hostname: "testhost", TmuxSession: "cs-ht01",
		OneShot: true, BackendFamily: family, Task: "made-up task", State: session.StateWaitingInput,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	pane, err := os.ReadFile("../../internal/session/testdata/unsent/" + map[string]string{
		"pi": "pi-typed.ansi", "claude-code": "claude-nocolor-typed.ansi"}[family])
	if err != nil {
		t.Fatal(err)
	}
	fake.Pane[sess.TmuxSession] = string(pane)
	return mgr, sess
}

func TestHeldTUITaskIsNotMarkedDeliveredBeforeItIsTyped(t *testing.T) {
	mgr, sess := heldTaskManager(t, "pi")
	send := func() error { return mgr.SendInput(sess.FullID, sess.Task, "channel-task") }
	if err := sendTUITask(mgr, sess.FullID, sess.Task, send); !errors.Is(err, session.ErrInputHeld) {
		t.Fatalf("not held: %v", err)
	}
	if mgr.TaskDelivered(sess.FullID) {
		t.Error("a held task reads as delivered before it was typed")
	}
}

// Neither stop for a silent worker sees a worker whose task waits for its box.
func TestAHeldTaskWorkerIsNeitherNudgedNorBoundByTheStartCheck(t *testing.T) {
	mgr, sess := heldTaskManager(t, "claude-code")
	if got := adoptedStartState(mgr)(sess.ID); got != "waiting_input" {
		t.Fatalf("state before the hold = %q", got)
	}
	err := mgr.HoldIfBusy(sess.FullID, sess.Task, "channel-task", func() error {
		return mgr.SendInput(sess.FullID, sess.Task, "channel-task")
	})
	if !errors.Is(err, session.ErrInputHeld) {
		t.Fatalf("not held: %v", err)
	}
	if got := adoptedStartState(mgr)(sess.ID); got != "" {
		t.Errorf("the adopted start bound still judges it: state %q", got)
	}
	hooks := workerNudgeHooksFor(managerPostTurnSessions{mgr: mgr},
		postTurnProbes{hasWork: func(string, string) bool { return false }, logAge: func(string) time.Duration { return 0 }},
		nil, sess.ID, "PRD", "TASK", time.Minute)
	tr := autonomouspkg.NewWorkerNudgeTracker(time.Second, time.Second)
	now := time.Now()
	for i := 0; i < 5; i++ {
		if act := tr.Observe(now.Add(time.Duration(i)*time.Minute), "claude-code", true, hooks.Observe()); act != autonomouspkg.WorkerNudgeNone {
			t.Fatalf("tick %d: action %v on a worker whose task is held", i, act)
		}
	}
}

// Boot takes over unverified deliveries and must already see the held ones.
func TestTheScheduleStoreIsSetBeforeDeliveriesAreTakenOver(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	set := strings.Index(string(src), "mgr.SetScheduleStore(schedStore)")
	take := strings.Index(string(src), "mgr.StartOneShotReaper(ctx)")
	if set < 0 || take < 0 || set > take {
		t.Errorf("SetScheduleStore at %d, StartOneShotReaper at %d: a held task is not seen at boot", set, take)
	}
}
