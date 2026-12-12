package session

import (
	"context"
	"strings"
	"testing"
)

type killHookTmux struct {
	*FakeTmux
	beforeKill func()
}

func (h *killHookTmux) KillSession(name string) error {
	if f := h.beforeKill; f != nil {
		h.beforeKill = nil
		f()
	}
	return h.FakeTmux.KillSession(name)
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions", What to check:
// the session ends as complete and end_note names the setting.
func TestFinishedIdleCloseKeepsItsEndWhenACheckRunsMidClose(t *testing.T) {
	r, h, _ := idleCloseRig(t, finishedPane)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var during State
	r.mgr.tmux = &killHookTmux{FakeTmux: h.FakeTmux, beforeKill: func() {
		r.mgr.reconcileSessions(ctx)
		during = logState(t, r, "inside the close, after a pass saw the pane")
	}}
	if ended := r.mgr.CloseFinishedIdle(); len(ended) != 1 {
		t.Fatalf("ended = %v", ended)
	}
	r.mgr.reconcileSessions(ctx)
	got := logState(t, r, "after the next pass")
	s, _ := r.mgr.GetSession(r.sess.FullID)
	note := r.mgr.store.Snapshot(s).EndNote
	if during != StateComplete || got != StateComplete || !strings.Contains(note, "session.finished_idle_close_minutes") {
		t.Fatalf("during the close %s, afterwards %s, end note %q; want complete, complete and the close's own note", during, got, note)
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions", What to check:
// the session ends as complete and end_note names the setting.
func TestFinishedIdleCloseKeepsItsEndWhenThePaneGoesBeforeTheSave(t *testing.T) {
	r, h, _ := idleCloseRig(t, finishedPane)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var during State
	// The teardown push is the step between the mark and the saved end.
	r.sess.ProjectDir = t.TempDir()
	r.mgr.gitPushSettings = func() (string, string) {
		_ = h.FakeTmux.KillSession(r.sess.TmuxSession)
		r.mgr.reconcileSessions(ctx)
		during = logState(t, r, "pane gone before the end is saved")
		return "never", ""
	}
	if ended := r.mgr.CloseFinishedIdle(); len(ended) != 1 {
		t.Fatalf("ended = %v", ended)
	}
	got := logState(t, r, "after the close")
	s, _ := r.mgr.GetSession(r.sess.FullID)
	note := r.mgr.store.Snapshot(s).EndNote
	if during != StateWaitingInput || got != StateComplete || !strings.Contains(note, "session.finished_idle_close_minutes") {
		t.Fatalf("during %s, afterwards %s, end note %q; want waiting_input, complete and the close's own note", during, got, note)
	}
	if r.mgr.beingEnded(r.sess.FullID) {
		t.Fatal("the check still skips the session after its end returned")
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions", What to check:
// the session ends as complete, so the check stays off it until the last end has returned.
func TestFinishedIdleEndMarkLastsUntilTheLastOverlappingEndReturns(t *testing.T) {
	m := &Manager{}
	first, second := m.markEnding("a"), m.markEnding("a")
	first()
	if !m.beingEnded("a") {
		t.Fatal("unmarked while a second end is running")
	}
	second()
	if m.beingEnded("a") {
		t.Fatal("still marked after both ends returned")
	}
}
