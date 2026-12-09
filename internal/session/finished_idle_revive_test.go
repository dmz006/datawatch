// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions", What to check:
// the session ends as complete.

package session

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// listHookTmux is the fake terminal with a point where another goroutine's work runs.
type listHookTmux struct {
	*FakeTmux
	afterList func()
}

func (h *listHookTmux) ListSessions(prefix string) ([]string, error) {
	names, err := h.FakeTmux.ListSessions(prefix)
	if f := h.afterList; f != nil {
		h.afterList = nil
		f()
	}
	return names, err
}

// idleCloseRig is the finished-idle rig, one sweep short of the close, with a live
// terminal in the listing and an output log holding what the screen drew.
func idleCloseRig(t *testing.T, log string) (*idleRig, *listHookTmux, *bytes.Buffer) {
	t.Helper()
	r := newIdleRig(t)
	if err := r.fake.NewSessionWithSize("cs-f001", 80, 24); err != nil {
		t.Fatal(err)
	}
	// The real probe runs the tmux binary; the agent is alive at its prompt.
	r.mgr.probeClaudeAliveFunc = func(*Session) bool { return true }
	logFile := filepath.Join(t.TempDir(), "output.log")
	if err := os.WriteFile(logFile, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	r.sess.LogFile = logFile
	if err := r.mgr.store.Save(r.sess); err != nil {
		t.Fatal(err)
	}
	// A launched session has a live tracker on the stored record.
	tracker, err := NewTracker(r.mgr.dataDir, r.sess)
	if err != nil {
		t.Fatal(err)
	}
	r.mgr.mu.Lock()
	r.mgr.trackers[r.sess.FullID] = tracker
	r.mgr.mu.Unlock()
	h := &listHookTmux{FakeTmux: r.fake}
	r.mgr.tmux = h
	journal := &bytes.Buffer{}
	r.mgr.SetJournal(journal)
	if ended := r.run(11 * time.Minute); len(ended) != 0 {
		t.Fatalf("ended early: %v", ended)
	}
	r.now = r.now.Add(time.Minute)
	return r, h, journal
}

func logState(t *testing.T, r *idleRig, when string) State {
	t.Helper()
	s, _ := r.mgr.GetSession(r.sess.FullID)
	snap := r.mgr.store.Snapshot(s)
	t.Logf("%s: state=%s terminal_lost=%v end_note=%q", when, snap.State, snap.TerminalLost, snap.EndNote)
	return snap.State
}

// The close runs between the reconciler's terminal listing and its walk of the records.
func TestFinishedIdleCloseStaysCompleteWhenTheListingIsOld(t *testing.T) {
	r, h, journal := idleCloseRig(t, finishedPane)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h.afterList = func() {
		if ended := r.mgr.CloseFinishedIdle(); len(ended) != 1 {
			t.Fatalf("ended = %v", ended)
		}
		logState(t, r, "after the close")
	}
	r.mgr.reconcileSessions(ctx)
	logState(t, r, "after the same reconcile pass")
	r.mgr.reconcileSessions(ctx)
	got := logState(t, r, "after the next reconcile pass")
	t.Logf("journal:\n%s", journal.String())
	if got != StateComplete {
		t.Errorf("state = %s, want complete", got)
	}
}

// Control: no overlap, the same two passes leave the record complete.
func TestFinishedIdleCloseStaysCompleteWithoutOverlap(t *testing.T) {
	r, _, _ := idleCloseRig(t, finishedPane)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.mgr.CloseFinishedIdle()
	r.mgr.reconcileSessions(ctx)
	r.mgr.reconcileSessions(ctx)
	if got := logState(t, r, "after two passes"); got != StateComplete {
		t.Errorf("state = %s, want complete", got)
	}
}
