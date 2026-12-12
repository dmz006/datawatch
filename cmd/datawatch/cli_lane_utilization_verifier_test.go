package main

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Lane counts and occupancy are true (defect b6d70001 of feature 08-F038): verifier slots are shown.
func TestLaneUtilizationTextShowsVerifierSlots(t *testing.T) {
	r := autonomous.LaneUtilization{VerifierSlots: autonomous.VerifierSlots{Total: 3, InUse: 1, Free: 2}}
	if got := renderLaneUtilizationText(r); !strings.Contains(got, "Verifier slots: 3 total, 1 in use, 2 free") {
		t.Errorf("lane utilization text lacks the verifier slot line:\n%s", got)
	}
}
