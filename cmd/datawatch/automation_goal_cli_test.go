package main

import (
	"strings"
	"testing"
)

// docs/howto/automation-chains.md: create and update take --goal. captureDaemon stands in for the
// daemon and asks for no token; the release smoke Automation section is the real run.
func TestAutomationCLIGoal(t *testing.T) {
	c := &captureDaemon{replyBody: `{"id":"ab12","name":"arc","status":"draft","version":2,"members":[],"goal":"ship it"}`}
	withCaptureServer(t, c)
	send := func(args ...string) map[string]any {
		t.Helper()
		var err error
		captureStdout(t, func() { err = runCmd(t, newAutomationCmd(), args...) })
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return c.body(t)
	}
	if body := send("create", "--name", "arc", "--goal", "ship it"); body["goal"] != "ship it" {
		t.Errorf("create body = %v", body)
	}
	if body := send("update", "ab12", "--goal", "next"); body["goal"] != "next" {
		t.Errorf("update body = %v", body)
	}
	if body := send("update", "ab12", "--goal", ""); body["goal"] != "" {
		t.Errorf("--goal \"\" must be sent to clear the goal: %v", body)
	}
	if body := send("update", "ab12", "--name", "arc"); body["goal"] != nil {
		t.Errorf("unset --goal was sent: %v", body)
	}
	var err error
	out := captureStdout(t, func() { err = runCmd(t, newAutomationCmd(), "update", "ab12", "--name", "arc") })
	if err != nil || !strings.Contains(out, "Goal:     ship it") {
		t.Errorf("update output lacks the goal: %v\n%s", err, out)
	}
}
