package main

import (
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
