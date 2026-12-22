package mcp

import (
	"strings"
	"testing"
)

// Source: docs/mcp.md, project_timeline: release_plan says which release plan the Automation was opened in.
func TestReleaseRowsToolSendsTheReleasePlan(t *testing.T) {
	cap, s, done := newRecordServer(t, `{}`)
	defer done()
	if _, ok := s.toolProjectTimeline().InputSchema.Properties["release_plan"]; !ok {
		t.Error("the tool does not offer release_plan")
	}
	res := callTool(t, s.handleProjectTimeline, map[string]any{"name": "acme", "level": "automata", "parent": "c1", "release_plan": "r10"})
	if res.IsError {
		t.Fatalf("timeline failed: %s", resContentText(t, res))
	}
	if !strings.Contains(cap.rawQuery, "release_plan=r10") {
		t.Errorf("query = %q", cap.rawQuery)
	}
}
