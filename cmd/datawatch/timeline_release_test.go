package main

import (
	"strings"
	"testing"
)

// Source: docs/commands.md, autonomous timeline: --release-plans groups the chart by release plan.
func TestTimelineReleaseCLISendsTheFlag(t *testing.T) {
	var uri string
	timelineCLIServer(t, []byte(`{"projects":[],"counts":{}}`), &uri)
	if _, err := runTimelineCmd(t, "--release-plans"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(uri, "release_plans=true") {
		t.Errorf("request = %q", uri)
	}
	if _, err := runTimelineCmd(t); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(uri, "release_plans") {
		t.Errorf("request without the flag = %q", uri)
	}
}
