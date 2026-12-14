package autonomous

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/autonomous-recovery.md, Stuck-running watchdog: a lost completion rollup leaves a finished Automaton running.
// A finished Automaton whose artefact writer saves during the roll-up must still end completed.
func TestFinishedAutomatonWithGeneratedArtefactsCompletesAndIsNeverBlocked(t *testing.T) {
	e := newStuckWatchdogEnv(t, 60)
	prd := stuckMixedPRD(t, e.m, TaskCompleted)
	prd.ProjectDir = t.TempDir()
	if err := e.m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	e.m.SetGeneratedArtefacts(func() config.EffectiveGeneratedArtefactsSettings {
		return config.GeneratedArtefacts{}.Effective()
	})

	if err := e.m.Run(context.Background(), prd.ID, fakeSpawn, fakeVerify); err != nil {
		t.Fatalf("Run: %v", err)
	}
	e.advance(2 * time.Minute)
	e.m.sweepStuckRunning()
	e.advance(2 * time.Minute)
	e.m.sweepStuckRunning()

	p, _ := e.m.Store().GetPRD(prd.ID)
	e.mu.Lock()
	audits := append([]string(nil), e.audits...)
	e.mu.Unlock()
	blockedAudit := false
	for _, a := range audits {
		if a == audit.ActionStuckRunningBlocked {
			blockedAudit = true
		}
	}
	if p.Status != PRDCompleted || bl451HasDecision(p, "rollup_aborted_stale") || bl451HasDecision(p, "stuck_running_blocked") || blockedAudit {
		t.Fatalf("finished Automaton ended %s: it was left running or blocked although every task completed (decisions: %d, blocked audit: %v)", p.Status, len(p.Decisions), blockedAudit)
	}
}
