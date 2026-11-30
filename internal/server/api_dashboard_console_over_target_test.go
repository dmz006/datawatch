package server

import (
	"strings"
	"testing"
)

// TestConsoleOverTargetSaysAnEstimateRestrictsNothing: the console's "projected over target"
// says the estimate restricts no job, so an over reading is not taken for a restriction.
func TestConsoleOverTargetSaysAnEstimateRestrictsNothing(t *testing.T) {
	note := overTargetNote()
	if !strings.HasPrefix(note, "projected over target") || !strings.Contains(note, "restricts no job") {
		t.Fatalf("over-target note %q does not say the estimate restricts no job", note)
	}
}
