package autonomous

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// docs/datawatch-definitions.md "Task chain repair": each repair retries at most once; a reset a pause
// refused is no retry, but its six-hour refusal hold must pass before the repair runs again.
func TestDependentResetRepairRunsAgainAfterAPauseEnds(t *testing.T) {
	m := arrManager(t)
	p := arrAutomaton(t, m, PRDRunning,
		Task{ID: "a", Title: "root", Status: TaskCompleted},
		Task{ID: "b", Title: "dependent", Status: TaskFailed, DependsOn: []string{"a"}, Error: "dependency a failed",
			FailureReason: &FailureReason{Source: dependencyInfraSource, DependsOnTaskID: "a"}})
	zero := 0
	now := time.Unix(1000, 0)
	cfg := config.HousekeepingRepairsConfig{TaskChain: "on", GraceSeconds: &zero}
	r := NewRepairer(RepairerHooks{
		Settings: func() config.HousekeepingRepairsConfig { return cfg },
		Now:      func() time.Time { return now },
		Ledger:   m.RefusalLedger(),
	}, NewTaskChainRepairs(ManagerChainOps{API: &API{M: m}})...)

	m.SetPauseGate(mePause{})
	recs := r.Run(context.Background())
	if len(recs) != 1 || recs[0].Kind != RepairFailed || !strings.Contains(recs[0].Done, "test pause") {
		t.Fatalf("while paused: recs = %+v, want one failed repair naming the pause", recs)
	}
	if got := arrTaskStatuses(m, p); got != "completed,failed" {
		t.Fatalf("tasks = %s while paused, want them as they were", got)
	}

	m.SetPauseGate(nil)
	now = now.Add(time.Minute)
	if one := r.Run(context.Background()); len(one) != 0 {
		t.Fatalf("one minute after the pause ended: recs = %+v, want none: the six-hour refusal hold is still in", one)
	}
	if got := arrTaskStatuses(m, p); got != "completed,failed" {
		t.Fatalf("tasks = %s one minute after the pause ended, want them as they were", got)
	}

	now = now.Add(RefusalRetryHold)
	recs = r.Run(context.Background())
	if len(recs) != 1 || recs[0].Kind != RepairDid {
		t.Fatalf("once the refusal hold has passed: recs = %+v, want the reset done", recs)
	}
	if got := arrTaskStatuses(m, p); got == "completed,failed" {
		t.Errorf("tasks = %s, want the dependent reset", got)
	}
}
