package session

import (
	"sync"
	"testing"
	"time"
)

// The hourly retention pass reads each session's state and update time while
// other goroutines change them through the store. Meaningful under -race.
func TestPruneSessionFoldersConcurrentWithStateChange(t *testing.T) {
	m := newTestManager(t)
	m.dataDir = t.TempDir()
	sess := &Session{ID: "ab12", FullID: "h-ab12", State: StateRunning, UpdatedAt: time.Now()}
	if err := m.store.Save(sess); err != nil {
		t.Fatalf("save: %v", err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			m.store.Mutate(func() {
				sess.State = []State{StateRunning, StateComplete}[i%2]
				sess.UpdatedAt = time.Now()
			})
		}
	}()
	for i := 0; i < 2000; i++ {
		if got := m.PruneSessionFolders(time.Now()); len(got) != 0 {
			t.Errorf("pruned a session updated just now: %v", got)
			break
		}
	}
	close(stop)
	wg.Wait()
}
