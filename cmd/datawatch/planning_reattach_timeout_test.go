package main

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// A restart must not shorten the time a planner has to deliver.
func TestPlanningReattachKeepsTheConfiguredPlanningTimeout(t *testing.T) {
	cfg := &config.Config{}
	if got := planningReattachTimeout(cfg); got != time.Hour {
		t.Fatalf("unset: %v, want 1h", got)
	}
	cfg.Autonomous.PlanningTimeoutSeconds = 10800
	if got := planningReattachTimeout(cfg); got != 3*time.Hour {
		t.Fatalf("configured 10800s: %v, want 3h", got)
	}
}
