package capacity

import (
	"sync"
	"testing"
)

// LeaseOf returns a copy; it must be taken while the ledger is locked, because
// Bind, Adopt and Rehome change the same lease. Meaningful under -race.
func TestLeaseOfConcurrentWithLeaseChanges(t *testing.T) {
	l := New(Options{})
	l.Adopt(Request{Holder: "a", PRDID: "p", Pools: []string{"llm:x"}}, "s0")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			l.Bind("a", "s1")
			l.Rehome("a", []string{"llm:y"}, "")
		}
	}()
	for i := 0; i < 500; i++ {
		if ls := l.LeaseOf("a"); ls == nil || ls.Holder != "a" {
			t.Fatalf("lease = %+v", ls)
		}
	}
	wg.Wait()
}
