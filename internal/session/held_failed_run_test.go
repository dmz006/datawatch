// A held message and a failed claude run together: the message waits while the
// box holds text, and once the launch command's failure line is on screen it is
// not typed into what is left, even where that still shows an empty box.

package session

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHeld_AFailedClaudeRunIsNeitherTypedIntoNorCompleted(t *testing.T) {
	const text = "MSG-made-up wake up"
	const busyBox = "──────────\n❯ half a made-up sentence\n──────────\n  ⏵⏵ bypass permissions on"
	// the agent's last frame, then the failure line, in the leftover shell
	const leftover = liveBox + "\n" + failScreen
	l := newLaunch(t, nil)
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	l.mgr.SetScheduleStore(store)
	if checkInputBox("claude-code", leftover) != nil {
		t.Fatal("setup: the leftover screen must read as an empty box")
	}
	typed := func() (n int) {
		for _, c := range l.fake.CallsSnapshot() {
			if strings.HasPrefix(c.Op, "send-keys") && strings.Contains(strings.Join(c.Args, " "), text) {
				n++
			}
		}
		return n
	}
	pass := func() { l.mgr.processScheduledItems(t.Context()) }

	l.screen(busyBox, paneAgent)
	sc, err := store.Add(l.sess.FullID, text, time.Now().Add(-time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	pass()
	if n := typed(); n != 0 {
		t.Fatalf("typed over unsent text (%d times)", n)
	}
	if got, _ := store.Get(sc.ID); got == nil || got.State != SchedPending || got.RearmState != RearmStateWaitingInputBox {
		t.Fatalf("not held for the box: %+v", got)
	}

	// the run fails; a command in the leftover shell reads the keyboard, so
	// only the failure line shows that the agent has left
	l.screen(leftover, paneShellBusy)
	pass()
	if n := typed(); n != 0 {
		t.Fatalf("typed into the shell a failed run left (%d times)", n)
	}

	l.screen(leftover, paneBareShell)
	l.reconcile()
	pass()
	stillFailed(t, l)
	l.closeTerminal(t)
	l.reconcile()
	pass()
	stillFailed(t, l)
	if n := typed(); n != 0 {
		t.Fatalf("the held message was typed (%d times)", n)
	}
}
