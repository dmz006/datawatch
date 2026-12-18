// Daemon wiring for the housekeeping repairs: the one constructor the daemon
// start-up path calls, and the Coordinator hook that runs the Repairer on the
// supervisor loop's schedule (the idle tick, right after the loop's steps).
package autonomous

import (
	"context"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
)

// HousekeepingWiring is what the daemon supplies to build the Repairer. Every
// Ops field is an optional override: nil takes the production default
// (the Automaton-store-backed ops, or the supervisor-step repair for the
// lane_fill and leftovers groups). Tests pass fakes.
type HousekeepingWiring struct {
	// API backs the default task chain and advance ops.
	API *API
	// Steps backs the default lane_fill and leftovers repairs.
	Steps *SupervisorLoopSteps
	// Settings reads autonomous.housekeeping_repairs live.
	Settings func() config.HousekeepingRepairsConfig
	// Log writes one decision-log line per repair.
	Log func(line string)
	// Alert raises one alert.
	Alert func(alerts.Notice)
	// StorePath persists the bounded record; empty keeps it in memory.
	StorePath string

	Chain     TaskChainOps
	Advance   AdvanceOps
	LaneFill  LaneFillOps
	Leftovers LeftoverReleaseOps
	Planning  PlanningRepairOps
	// Unarchive overrides the one-time "unarchive unmerged work" repair.
	Unarchive UnarchiveRepairOps
	// Manager backs the default production ops of the unarchive group.
	Manager *Manager
	// Ledger holds refused repairs so each is reported once (the Manager's
	// refusal ledger when nil and a Manager is given).
	Ledger *RefusalLedger
}

// NewHousekeepingRepairer builds the Repairer with the repairs of all six
// groups from the wiring.
func NewHousekeepingRepairer(w HousekeepingWiring) *Repairer {
	var repairs []Repair
	chain := w.Chain
	if chain == nil && w.API != nil {
		chain = ManagerChainOps{API: w.API}
	}
	repairs = append(repairs, NewTaskChainRepairs(chain)...)
	adv := w.Advance
	if adv == nil && w.API != nil {
		adv = ManagerAdvanceOps{API: w.API}
	}
	repairs = append(repairs, NewAdvanceJudgeRepairs(adv)...)
	if w.LaneFill != nil {
		repairs = append(repairs, NewLaneFillRepairs(w.LaneFill)...)
	}
	if w.Leftovers != nil {
		repairs = append(repairs, NewLeftoverReleaseRepairs(w.Leftovers)...)
	}
	planning := w.Planning
	if planning == nil && w.API != nil {
		planning = ManagerPlanningOps{API: w.API}
	}
	repairs = append(repairs, NewPlanningRepairs(planning)...)
	unarchive := w.Unarchive
	if unarchive == nil && w.Manager != nil {
		unarchive = ManagerUnarchiveOps{M: w.Manager}
	}
	if unarchive != nil {
		repairs = append(repairs, NewUnarchiveRepairs(unarchive)...)
	}
	for _, r := range NewSupervisorStepRepairs(w.Steps) {
		switch r.Group() {
		case RepairGroupLaneFill:
			if w.LaneFill == nil {
				repairs = append(repairs, r)
			}
		case RepairGroupLeftovers:
			if w.Leftovers == nil {
				repairs = append(repairs, r)
			}
		}
	}
	ledger := w.Ledger
	if ledger == nil && w.Manager != nil {
		ledger = w.Manager.RefusalLedger()
	}
	return NewRepairer(RepairerHooks{Settings: w.Settings, Log: w.Log, Alert: w.Alert, StorePath: w.StorePath, Ledger: ledger}, repairs...)
}

// SetHousekeepingRepairer registers the Repairer the idle tick runs. Nil turns
// the pass off.
func (c *Coordinator) SetHousekeepingRepairer(r *Repairer) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.hkRepairer = r
	c.mu.Unlock()
}

// HousekeepingPass makes one pass of the registered Repairer and returns the
// records it added. The idle tick calls it after the supervisor loop's pass.
func (c *Coordinator) HousekeepingPass(ctx context.Context) []RepairRecord {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	r := c.hkRepairer
	c.mu.Unlock()
	// The standing check of closed work runs on the same schedule, at most
	// once a day (closed_outcome_check.go).
	c.m.OutcomeCheckIfDue(ctx)
	added := r.Run(ctx)
	// The finished-work sweep and weekly audit ride the same idle tick; both
	// are bounded and rate limited inside FinishedWorkTick.
	c.m.FinishedWorkTick(ctx, time.Now())
	return added
}
