package main

import (
	"context"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/spendledger"
	"github.com/dmz006/datawatch/internal/usagecalc"
)

// laneUsageSource feeds the lane utilization view: weekly points from the
// usage calculator, tokens from the spend ledger.
type laneUsageSource struct {
	advisor func() autoLanesAdvisor
	ledger  *spendledger.Ledger
}

// Tokens are Claude in and out only: cache and local tokens are priced and
// shown apart elsewhere.
func (s *laneUsageSource) LaneUtilizationUsage(start, end time.Time) autonomouspkg.LaneUtilizationUsage {
	var u autonomouspkg.LaneUtilizationUsage
	if s.advisor != nil {
		if a := s.advisor(); a != nil {
			if res, err := a.Advice(context.Background(), usagecalc.Options{}); err == nil && res != nil {
				u.Points, u.PlanPoints = res.Advice.Percent, res.Advice.Ceiling
			}
		}
	}
	if s.ledger != nil {
		for _, e := range s.ledger.Entries() {
			at := e.EndedAt
			if at.IsZero() {
				at = e.StartedAt
			}
			if !at.Before(start) && !at.After(end) {
				u.Tokens += e.TokensIn + e.TokensOut
			}
		}
	}
	return u
}

// wireLaneUtilizationUsage gives the Manager its plan usage source; without
// it the view reads zero usage against no plan.
func wireLaneUtilizationUsage(m *autonomouspkg.Manager, advisor func() autoLanesAdvisor, ledger *spendledger.Ledger) {
	m.SetLaneUtilizationUsageSource(&laneUsageSource{advisor: advisor, ledger: ledger})
}
