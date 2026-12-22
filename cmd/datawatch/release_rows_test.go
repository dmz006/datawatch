package main

import (
	"strings"
	"testing"
)

// Source: docs/commands.md, projects timeline: --release-plan names the release plan an Automation item was opened in.
func TestReleaseRowsCLISendsTheReleasePlan(t *testing.T) {
	f := &fakeProjectsDaemon{}
	if err := runProjectsCmd(t, f, "timeline", "acme", "--level", "automata", "--parent", "c1", "--release-plan", "r10"); err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if !strings.Contains(f.timelineQuery, "release_plan=r10") || !strings.Contains(f.timelineQuery, "parent=c1") {
		t.Errorf("query = %q", f.timelineQuery)
	}
}
