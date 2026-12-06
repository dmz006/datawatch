package autonomous

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
)

// managerWithVerifierSlots has 3 verifier slots on one node, 1 of them held.
func managerWithVerifierSlots(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	led := capacity.New(capacity.Options{PollInterval: time.Second, Clock: newFakeCapClock()})
	led.SetLimit(capacity.VerifierPool("n1"), 3)
	req := capacity.Request{Holder: "verify-1", Pools: []string{capacity.VerifierPool("n1")}, Node: "n1"}
	if err := led.Acquire(context.Background(), req, time.Second, nil, nil); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	m.SetCapacity(led, nil)
	return m
}

// Lane counts and occupancy are true (design piece 57): verifier slots are shown.
func TestLaneUtilizationHasVerifierSlots(t *testing.T) {
	r := managerWithVerifierSlots(t).LaneUtilization(0, 0, laneUtilNow)
	if want := (VerifierSlots{Total: 3, InUse: 1, Free: 2}); r.VerifierSlots != want {
		t.Errorf("verifier slots = %+v, want %+v", r.VerifierSlots, want)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"verifier_slots":{"total":3,"in_use":1,"free":2}`) {
		t.Errorf("JSON lacks verifier_slots total 3, in_use 1, free 2")
	}
}

// Lane counts and occupancy are true (design piece 57): verifier slots are shown.
func TestRequirementsReportTextShowsVerifierSlots(t *testing.T) {
	rep := managerWithVerifierSlots(t).RequirementsReport(AutomationBackends{})
	if got := rep.Text(); !strings.Contains(got, "verifier slots: 3 total, 1 in use, 2 free") {
		t.Errorf("requirements text lacks the verifier slot line:\n%s", got)
	}
}
