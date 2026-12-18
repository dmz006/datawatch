// A held message and the finish signal together: a signalled one-shot worker
// takes no more messages, so nothing new is held for it, and a message that
// was already waiting is never typed into it.

package session

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

type hfRig struct {
	mgr     *Manager
	fake    *FakeTmux
	store   *ScheduleStore
	sess    *Session
	refused []string // sources of the refusals that were audited
	told    []string // alerts for messages not delivered
}

// hfNew is a one-shot pi worker over unsent text, with the schedule store set
// up as the daemon sets it up.
func hfNew(t *testing.T) *hfRig {
	t.Helper()
	mgr, fake, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &hfRig{mgr: mgr, fake: fake, store: store, sess: sess}
	mgr.SetScheduleStore(store)
	mgr.EnableScheduleTargetCheck()
	mgr.SetNotDeliveredHook(func(_ string, n alertspkg.Notice) { _, body := n.Text(); r.told = append(r.told, body) })
	mgr.SetInputAuditHook(func(ev InputAuditEvent) {
		if ev.Action == InputAuditRefused && ev.Reason == ErrSessionFinishing.Error() {
			r.refused = append(r.refused, ev.Source)
		}
	})
	fake.NoEcho = true
	tdrSetPane(fake, sess.TmuxSession, uiPane(t, "pi-typed"))
	return r
}

func (r *hfRig) hold(t *testing.T, text string) *HeldInputError {
	t.Helper()
	err := r.mgr.HoldToolIfBusy(r.sess.FullID, text, "mcp", func() error { return r.mgr.SendToolInput(r.sess.FullID, text, "mcp") })
	var held *HeldInputError
	if !errors.As(err, &held) {
		t.Fatalf("send over unsent text = %v, want it held", err)
	}
	return held
}

func TestHeld_ASignalledWorkerIsNotHeldANewMessage(t *testing.T) {
	r := hfNew(t)
	_ = r.hold(t, "MSG-first waits")
	writeSignal(t, r.mgr, r.sess, "done", time.Second)
	err := r.mgr.HoldToolIfBusy(r.sess.FullID, "MSG-second later", "mcp", func() error {
		return r.mgr.SendToolInput(r.sess.FullID, "MSG-second later", "mcp")
	})
	if !errors.Is(err, ErrSessionFinishing) || errors.Is(err, ErrInputHeld) || errors.Is(err, ErrInputBoxNotFree) {
		t.Errorf("send to a signalled worker with a held message = %v, want only the finishing refusal", err)
	}
	if n := len(r.store.List(SchedPending)); n != 1 {
		t.Errorf("%d messages pending, want only the one held before the signal", n)
	}
	// The alert, not the audit: refusals are audited once per source in a
	// while, and the first hold has used mcp's.
	if len(r.told) != 1 || !strings.Contains(r.told[0], "via mcp") || !strings.Contains(r.told[0], "MSG-second") {
		t.Errorf("alerts %v, want one naming the second message, via mcp", r.told)
	}
	if line := timelineOf(t, r.mgr, r.sess); !strings.Contains(line, "MSG-second") {
		t.Errorf("the timeline does not name what was not delivered:\n%s", line)
	}
}

// Whether or not the box has become free, the message that was waiting when the
// worker signalled is not typed: it ends as failed, with the reason, and is
// named.
func TestHeld_AMessageHeldBeforeTheSignalIsNeverTyped(t *testing.T) {
	for _, pane := range []string{"pi-typed", "pi-empty"} {
		t.Run(pane, func(t *testing.T) {
			r := hfNew(t)
			held := r.hold(t, "MSG-held before the signal")
			writeSignal(t, r.mgr, r.sess, "done", time.Second)
			tdrSetPane(r.fake, r.sess.TmuxSession, uiPane(t, pane))
			before := paneSends(r.fake, r.sess.TmuxSession)
			r.mgr.processScheduledItems(t.Context())
			r.mgr.processScheduledItems(t.Context())
			if got := paneSends(r.fake, r.sess.TmuxSession) - before; got != 0 {
				t.Errorf("%d sends reached the pane, want 0", got)
			}
			sc, ok := r.store.Get(held.ScheduleID)
			if !ok || sc.State != SchedFailed || !strings.Contains(sc.LastError, "said it is finished") {
				t.Errorf("held message: %+v, want failed with the reason", sc)
			}
			if len(r.told) != 1 || !strings.Contains(r.told[0], "MSG-held") {
				t.Errorf("alerts %v, want one naming the held message", r.told)
			}
		})
	}
}

// The resume line of a rate-limited worker that has signalled is refused as
// that, not kept to be typed later.
func TestHeld_NoRateLimitResumeIsHeldForASignalledWorker(t *testing.T) {
	r := hfNew(t)
	writeSignal(t, r.mgr, r.sess, "done", time.Second)
	if err := r.mgr.SetState(r.sess.FullID, StateRateLimited); err != nil {
		t.Fatal(err)
	}
	before := paneSends(r.fake, r.sess.TmuxSession)
	r.mgr.ResumeRateLimitedSession(t.Context(), r.sess.FullID)
	if got := paneSends(r.fake, r.sess.TmuxSession) - before; got != 0 {
		t.Errorf("%d sends reached the pane, want 0", got)
	}
	if n := len(r.store.List(SchedPending)); n != 0 {
		t.Errorf("%d messages held for a signalled worker, want 0", n)
	}
	if len(r.refused) != 1 || r.refused[0] != "rate-limit-resume" {
		t.Errorf("refusals audited for sources %v, want [rate-limit-resume]", r.refused)
	}
	if got := stateOf(t, r.mgr, r.sess); got != StateRunning {
		t.Errorf("state = %s, want running so the signal can end it", got)
	}
}
