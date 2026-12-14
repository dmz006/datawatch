package mcp

import (
	"strings"
	"testing"
)

// Source: docs/mcp.md, autonomous_timeline: release_plans adds the release plans of the chart.
func TestTimelineReleaseToolSendsTheArgument(t *testing.T) {
	cap, s, done := newRecordServer(t, `{}`)
	defer done()
	if _, ok := s.toolAutonomousTimeline().InputSchema.Properties["release_plans"]; !ok {
		t.Error("the tool does not offer release_plans")
	}
	res := callTool(t, s.handleAutonomousTimeline, map[string]any{"release_plans": true})
	if res.IsError || !strings.Contains(cap.rawQuery, "release_plans=true") {
		t.Errorf("query = %q", cap.rawQuery)
	}
	callTool(t, s.handleAutonomousTimeline, map[string]any{"release_plans": false})
	if cap.rawQuery != "" {
		t.Errorf("false: query = %q", cap.rawQuery)
	}
}
