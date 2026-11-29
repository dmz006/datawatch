package session

import (
	"sync"
	"testing"
	"time"
)

// A task delivery claim is taken, verified and released while the store's
// writer and API readers copy the same record. Meaningful under -race.
func TestTaskDeliveryClaimConcurrentWithStoreReaders(t *testing.T) {
	m := newTestManager(t)
	m.taskDeliveredAt = map[string]time.Time{}
	sess := &Session{ID: "cd34", FullID: "h-cd34", State: StateRunning, UpdatedAt: time.Now()}
	if err := m.store.Save(sess); err != nil {
		t.Fatalf("save: %v", err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = m.store.Snapshot(sess)
		}
	}()
	for i := 0; i < 500; i++ {
		if !m.ClaimTaskDelivery(sess.FullID) {
			t.Errorf("round %d: claim refused", i)
			break
		}
		m.mu.Lock()
		m.verifyTaskClaimLocked(sess.FullID)
		m.mu.Unlock()
		m.ReleaseTaskDelivery(sess.FullID)
	}
	close(stop)
	wg.Wait()
}
