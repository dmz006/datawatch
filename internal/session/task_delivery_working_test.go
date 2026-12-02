package session

import (
	"errors"
	"testing"
	"time"
)

const tdwWorkingPane = "● Bash(go test ./internal/session/...)\n" +
	"✻ Reading… (38s · ↓ 1.2k tokens · esc to interrupt)\n" +
	"──────────\n❯ \n──────────\n  esc to interrupt"

func tdwDeliver(t *testing.T, id string, alive bool, lastEventAgo time.Duration) (*Manager, *FakeTmux, *Session, int, error) {
	t.Helper()
	return tdwDeliverPane(t, id, alive, lastEventAgo, tdwWorkingPane, StateRunning)
}

func tdwDeliverPane(t *testing.T, id string, alive bool, lastEventAgo time.Duration, pane string, state State) (*Manager, *FakeTmux, *Session, int, error) {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	sess := tdrSaveWaiting(t, mgr, id)
	start := time.Unix(1_000_000, 0).UTC()
	sess.State = state
	ev := start.Add(-lastEventAgo)
	sess.LastChannelEventAt = ev
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	mgr.paneChildFn = func(string) bool { return alive }
	tdrSetPane(fake, sess.TmuxSession, pane)
	tdrInstallFakeClock(t, mgr, start)
	failed := 0
	mgr.SetOnTaskDeliveryFailed(func(string, string) { failed++ })
	if !mgr.ClaimTaskDelivery(sess.FullID) {
		t.Fatal("ClaimTaskDelivery lost the claim")
	}
	err := mgr.DeliverOneShotTask(sess.FullID, tdTask, 1, 3*time.Second, 100*time.Millisecond)
	return mgr, fake, sess, failed, err
}

// Restart safety (unpause checklist: "we should be able to restart anytime and
// it shouldn't impact anything"): a restarted session resumes its conversation
// and works at once; the daemon's liveness verdict says it is active, so
// delivery must not end it.
func TestTaskDelivery_ActiveResumedSessionIsNeverKilled(t *testing.T) {
	mgr, fake, sess, failed, err := tdwDeliver(t, "tdw1", true, 5*time.Second)
	if errors.Is(err, ErrTaskUndelivered) {
		t.Fatalf("DeliverOneShotTask = %v, want the active session left alone", err)
	}
	if got, _ := mgr.GetSession(sess.FullID); got.State.IsTerminal() {
		t.Errorf("session state = %s, want it still running", got.State)
	}
	if failed != 0 {
		t.Errorf("delivery-failed callback fired %d times, want 0", failed)
	}
	if n := taskSends(fake, sess.TmuxSession, tdTask); n != 0 {
		t.Errorf("task typed %d times into a working agent, want 0", n)
	}
}

// Same rule, the other verdicts: a silent worker (stuck) and a dead process
// are the cases delivery may still end.
func TestTaskDelivery_StuckOrDeadSessionStillEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		alive bool
		ago   time.Duration
	}{"stuck: alive, silent past the window": {true, time.Hour}, "dead process": {false, time.Second}} {
		t.Run(name, func(t *testing.T) {
			_, _, _, failed, err := tdwDeliver(t, "tdw2", tc.alive, tc.ago)
			if !errors.Is(err, ErrTaskUndelivered) || failed != 1 {
				t.Fatalf("err = %v, failed callbacks = %d, want ErrTaskUndelivered and 1", err, failed)
			}
		})
	}
}

// Review finding 1-3 (review-delivery-kill-report.md): only a screen that shows
// work counts as working. Held text, a rate-limit screen and a worker still
// starting keep the old path: the delivery ends and retries.
func TestTaskDelivery_NotWorkingPanesStillEnd(t *testing.T) {
	for name, tc := range map[string]struct {
		pane  string
		state State
	}{
		"finding 1: box holds pasted text": {"──────────\n❯ [Pasted text #1 +20 lines]\n──────────", StateRunning},
		"finding 2: rate limited":          {tdwWorkingPane, StateRateLimited},
		"finding 3: worker still starting": {"Welcome to Claude Code\nloading…", StateRunning},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, failed, err := tdwDeliverPane(t, "tdw3", true, 5*time.Second, tc.pane, tc.state)
			if !errors.Is(err, ErrTaskUndelivered) || failed != 1 {
				t.Fatalf("err = %v, failed callbacks = %d, want ErrTaskUndelivered and 1", err, failed)
			}
		})
	}
}
