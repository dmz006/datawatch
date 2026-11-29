package autonomous

import (
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// parkMergeBlockBudget makes the next retry-budget resolution inside a merge
// block refresh wait until release is closed. entered is closed when the
// refresh has reached that step. The policy hook takes no lock itself.
func parkMergeBlockBudget(m *Manager) (entered chan struct{}, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	var armed atomic.Bool
	armed.Store(true)
	m.SetEffectivePolicy(func(p *PRD) config.EffectivePolicy {
		if strings.Contains(string(debug.Stack()), ".ResolvedTriageBudget(") && armed.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return config.ResolveProjectPolicy(config.DaemonPolicySource{}, nil, p.PolicyOverrides())
	})
	return entered, release
}

// A merge block is cleared while the refresh that wrote it is resolving the
// retry budget outside the store lock. The refresh must not then leave a
// merge-blocked triage record for a task that is no longer blocked, whether
// the record would be new or already exists.
func TestMergeBlockClearDuringBudgetLeavesNoStaleRecord(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
	}{
		{"new record", false},
		{"existing record", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := pairPlanFixture(t)
			prd := newPRDWithTasks(t, m, 1)
			task := &prd.Story[0].Tasks[0]
			if tc.existing {
				if err := m.setMergeBlock(task, MergeBlock{Reason: "conflict"}); err != nil {
					t.Fatalf("first setMergeBlock: %v", err)
				}
			}

			entered, release := parkMergeBlockBudget(m)
			set := make(chan error, 1)
			go func() { set <- m.setMergeBlock(task, MergeBlock{Reason: "conflict"}) }()
			select {
			case <-entered:
			case <-time.After(mergeBlockLockWait):
				t.Fatal("the merge-block refresh never reached the retry-budget step")
			}

			// The clear runs while the set's refresh is parked in the budget step.
			clr := make(chan error, 1)
			go func() { clr <- m.clearMergeBlock(task) }()
			select {
			case err := <-clr:
				if err != nil {
					t.Fatalf("clearMergeBlock: %v", err)
				}
			case <-time.After(mergeBlockLockWait):
				t.Fatal("clearing the block did not finish while the budget was being resolved")
			}

			close(release)
			select {
			case err := <-set:
				if err != nil {
					t.Fatalf("setMergeBlock: %v", err)
				}
			case <-time.After(mergeBlockLockWait):
				t.Fatal("the merge-block refresh did not finish after release")
			}

			got, ok := m.store.SnapshotPRD(prd.ID)
			if !ok {
				t.Fatal("the Automaton is gone")
			}
			if got.Story[0].Tasks[0].MergeBlock != nil {
				t.Fatal("the task is still merge blocked; the test setup is wrong")
			}
			if got.Triage != nil {
				t.Errorf("stale triage record %q (%d merge blocks) left for a task whose block was cleared",
					got.Triage.Status, len(got.Triage.MergeBlocks))
			}
		})
	}
}
