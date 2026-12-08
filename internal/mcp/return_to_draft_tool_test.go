package mcp

import (
	"strings"
	"testing"
)

// docs/howto/automation-chains.md section 10: the tool description names the draft-member case.
func TestReturnToDraftToolDescriptionNamesTheDraftMemberCase(t *testing.T) {
	d := (&Server{}).toolAutomationReturnToDraft().Description
	if strings.Contains(d, "is blocked on anything else") || !strings.Contains(d, "that member being a draft") {
		t.Fatalf("description: %s", d)
	}
}
