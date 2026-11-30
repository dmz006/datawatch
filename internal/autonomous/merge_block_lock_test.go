package autonomous

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests cover the first triage record of a merge-blocked Automaton: its
// retry numbers must not be resolved while the store lock is held.

// mergeBlockLockWait bounds each wait, so a deadlock fails the test instead of
// hanging it.
const mergeBlockLockWait = 10 * time.Second

func newMergeBlockedPRD(t *testing.T, m *Manager, retryProfile string) *PRD {
	t.Helper()
	prd := newPRDWithTasks(t, m, 1)
	m.store.WithLock(func() {
		prd.RetryProfile = retryProfile
		prd.Story[0].Tasks[0].MergeBlock = &MergeBlock{Reason: "conflict", Since: time.Now()}
	})
	return prd
}

// waitParkedOnMutex waits until a goroutine running fn is waiting for a mutex.
func waitParkedOnMutex(t *testing.T, fn string) {
	t.Helper()
	buf := make([]byte, 1<<20)
	pollUntil(t, mergeBlockLockWait, fn+" waiting for a lock", func() bool {
		n := runtime.Stack(buf, true)
		for n == len(buf) { // cut off: other tests' goroutines fill it
			t.Logf("goroutine dump larger than %d bytes", len(buf))
			buf = make([]byte, 2*len(buf))
			n = runtime.Stack(buf, true)
		}
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			header, _, _ := strings.Cut(g, "\n")
			if strings.Contains(header, "[sync.Mutex.Lock") && strings.Contains(g, fn) {
				return true
			}
		}
		return false
	})
}

// Status holds the manager lock while it takes the store lock, so writing the
// first merge-block record must never wait for the manager lock while it holds
// the store lock.
func TestMergeBlockTriageDoesNotDeadlockWithStatus(t *testing.T) {
	m, _ := pairPlanFixture(t)
	prd := newMergeBlockedPRD(t, m, "")

	m.mu.Lock() // as Status does first
	var once sync.Once
	unlock := func() { once.Do(m.mu.Unlock) }
	t.Cleanup(unlock)
	done := make(chan struct{})
	go func() { m.refreshMergeBlockTriage(prd); close(done) }()
	waitParkedOnMutex(t, ".(*Manager).refreshMergeBlockTriage(")

	listed := make(chan struct{})
	go func() { m.store.ListPRDs(); close(listed) }() // as Status does next
	select {
	case <-listed:
	case <-time.After(mergeBlockLockWait):
		t.Error("deadlock: with the manager lock held, as Status holds it, the store lock cannot be taken")
	}
	unlock()
	select {
	case <-done:
	case <-time.After(mergeBlockLockWait):
		t.Fatal("the merge-block refresh did not finish")
	}
	<-listed
	got, ok := m.store.SnapshotPRD(prd.ID)
	if !ok || got.Triage == nil || got.Triage.Status != TriageStatusMergeBlocked {
		t.Fatalf("no merge-blocked triage record: %+v", got)
	}
}

// An Automaton that names a retry profile and sets no retry numbers of its own
// looks the profile up in the store.
func TestMergeBlockTriageWithNamedRetryProfile(t *testing.T) {
	m, _ := pairPlanFixture(t)
	if err := m.store.SaveRetryProfile(&RetryProfile{
		ID: "careful", Name: "careful", CeilingTotal: 9, Budgets: map[string]int{"content": 4},
	}); err != nil {
		t.Fatalf("SaveRetryProfile: %v", err)
	}
	prd := newMergeBlockedPRD(t, m, "careful")

	done := make(chan struct{})
	go func() { m.refreshMergeBlockTriage(prd); close(done) }()
	select {
	case <-done:
	case <-time.After(mergeBlockLockWait):
		t.Fatal("deadlock: the merge-block refresh takes the store lock twice")
	}
	got, ok := m.store.SnapshotPRD(prd.ID)
	if !ok || got.Triage == nil {
		t.Fatalf("no triage record: %+v", got)
	}
	if b := got.Triage.RetryBudget; b.CeilingTotal != 9 || b.Content.Limit != 4 {
		t.Errorf("retry budget = %+v, want the profile's ceiling 9 and content limit 4", b)
	}
}
