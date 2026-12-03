package server

import (
	"os"
	"strings"
	"testing"
)

// Both specs must carry the release-plan timeline read (docs/api-mcp-mapping.md:532), or the served
// spec drifts from the reference copy without any build failing.
func TestProjectTimelineSpecsDescribeReleasePlans(t *testing.T) {
	want := []string{
		"`release_plan` per release plan",
		"under a release plan id it lists that plan's items",
		"level=automata: arc id, release plan id, Automation id",
		"enum: [arc, automaton, task, unassigned, release_plan, automation]",
	}
	for _, path := range []string{"../../docs/api/openapi.yaml", "web/openapi.yaml"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, w := range want {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s: project timeline entry lacks %q", path, w)
			}
		}
	}
}
