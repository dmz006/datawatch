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

// Source: the finished-and-idle close (finished_idle.go header). A session check that runs
// after the end is saved and before the pane is gone leaves the end as it was recorded.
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
	if during != StateComplete || got != StateComplete || !strings.Contains(note, "finished and idle") {
		t.Fatalf("during the close %s, afterwards %s, end note %q; want complete, complete and the close's own note", during, got, note)
	}
}
