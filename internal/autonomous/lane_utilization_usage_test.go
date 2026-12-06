package autonomous

import (
	"testing"
	"time"
)

type fixedLaneUsage struct{ u LaneUtilizationUsage }

func (f fixedLaneUsage) LaneUtilizationUsage(_, _ time.Time) LaneUtilizationUsage { return f.u }

// Lane utilization view: plan usage comes from the usage calculator and the spend ledger.
func TestLaneUtilizationReadsPlanUsageFromItsSource(t *testing.T) {
	m := &Manager{}
	m.SetLaneUtilizationUsageSource(fixedLaneUsage{LaneUtilizationUsage{Points: 12.5, PlanPoints: 100, Tokens: 5000}})
	got := m.LaneUtilization(time.Hour, 2, laneUtilNow).PlanUsage
	want := LaneUtilizationPlan{PlanPoints: 100, Points: 12.5, Tokens: 5000, PercentOfPlan: 12.5}
	if got != want {
		t.Fatalf("plan usage = %+v, want %+v", got, want)
	}
}
