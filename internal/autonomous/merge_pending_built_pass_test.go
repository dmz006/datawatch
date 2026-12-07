package autonomous

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: definitions, "Merge pending"; B4-58 result, "Read before landing".
func TestPeriodicPassKeepsBuiltMergeRecordAndAlertsOnce(t *testing.T) {
	th, _ := newMergePendingHarness(t, config.MergePendingModeOn, 10)
	th.setStatus(t, 0, PRDBuiltAwaitingProof)
	prefix := "warn|Automaton alpha merge pending (built_awaiting_proof, branch " + mergeTestBranch + ")|"

	for pass := 1; pass <= 8; pass++ {
		th.h.c.triagePass()
		rec := th.record(t, 0)
		if rec == nil || rec.Status != TriageStatusMergePending {
			t.Fatalf("pass %d: record = %+v, want merge_pending", pass, rec)
		}
		th.advance(5 * time.Minute)
	}
	th.assertAlerts(t, 1, prefix)
}
