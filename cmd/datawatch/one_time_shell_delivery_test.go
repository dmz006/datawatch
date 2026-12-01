package main

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
)

// A one-time shell's command is typed by the session manager only, into the
// untouched shell. The typed-task path, which adds worker instructions and
// knows nothing about who has used the shell, must leave it alone.
func TestTUITaskDeliveryLeavesAOneTimeShellAlone(t *testing.T) {
	sess := &session.Session{State: session.StateWaitingInput, OneShot: true, Task: "make report", BackendFamily: "shell"}
	if !needsTUITaskDelivery(sess) {
		t.Fatal("a one-shot shell without the one-time record is no longer delivered this way")
	}
	sess.OneTimeShell = &session.OneTimeShell{Token: "t"}
	if needsTUITaskDelivery(sess) {
		t.Fatal("a one-time shell's task would be typed by the typed-task path")
	}
}

// With the daemon down a start schedule still reads started, with its session,
// and says that the result was not read.
func TestOfflineScheduleListDoesNotReadAStartAsDone(t *testing.T) {
	stored := &session.ScheduledCommand{ID: "a", Type: session.SchedTypeSpawn, State: session.SchedDone, ActiveSpawnID: "host-ab12"}
	got := offlineSchedules([]*session.ScheduledCommand{stored})[0]
	if got.State != session.SchedShownStarted || got.StartedSessionID != "host-ab12" ||
		got.StartedSessionState != "unknown" || !strings.Contains(got.StartedSessionNote, "daemon is not running") {
		t.Fatalf("shown as %q %q %q %q", got.State, got.StartedSessionID, got.StartedSessionState, got.StartedSessionNote)
	}
	if stored.State != session.SchedDone {
		t.Fatalf("the stored entry was changed: %q", stored.State)
	}
}
