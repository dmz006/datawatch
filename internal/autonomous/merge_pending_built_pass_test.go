package autonomous

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/datawatch-definitions.md, "Merge pending": with the check on, one alert is raised per episode.
// Stand-ins: scripted git, status set by hand; a daemon run covers this once the roll-up writes built_awaiting_proof.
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
