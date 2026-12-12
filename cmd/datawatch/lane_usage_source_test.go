package main

import (
	"context"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/spendledger"
	"github.com/dmz006/datawatch/internal/usagecalc"
)

type fakeLaneUsageAdvisor struct{ percent, ceiling float64 }

func (f fakeLaneUsageAdvisor) Advice(context.Context, usagecalc.Options) (*usagecalc.AdviceResult, error) {
	return &usagecalc.AdviceResult{Advice: usagecalc.Advice{Percent: f.percent, Ceiling: f.ceiling}}, nil
}

// Lane utilization view plan usage; main.go's call is covered by release-smoke.sh "100. Lane utilization reads plan usage".
func TestDaemonWiresTheLaneUtilizationUsageSource(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ledger, err := spendledger.Open(t.TempDir(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []spendledger.Entry{
		{SessionID: "in-window", StartedAt: now.Add(-2 * time.Hour), EndedAt: now.Add(-time.Hour), TokensIn: 3000, TokensOut: 2000, CacheRead: 90000},
		{SessionID: "too-old", StartedAt: now.Add(-50 * time.Hour), EndedAt: now.Add(-49 * time.Hour), TokensIn: 777, TokensOut: 777},
	} {
		if err := ledger.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wireLaneUtilizationUsage(m, func() autoLanesAdvisor { return fakeLaneUsageAdvisor{percent: 12.5, ceiling: 100} }, ledger)

	got := m.LaneUtilization(24*time.Hour, 4, now).PlanUsage
	want := autonomouspkg.LaneUtilizationPlan{PlanPoints: 100, Points: 12.5, Tokens: 5000, PercentOfPlan: 12.5}
	if got != want {
		t.Fatalf("plan usage = %+v, want %+v", got, want)
	}
}

// Lane utilization how-to, "Plan usage": with no usage source the line reads zero points against no plan.
func TestLaneUsageSourceWithoutCalculatorReportsZero(t *testing.T) {
	src := &laneUsageSource{advisor: func() autoLanesAdvisor { return nil }}
	if got := src.LaneUtilizationUsage(time.Now().Add(-time.Hour), time.Now()); got != (autonomouspkg.LaneUtilizationUsage{}) {
		t.Fatalf("usage = %+v, want zero", got)
	}
}
