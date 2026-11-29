package capacity

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// fullPool is a ledger whose one slot in node:a is taken.
func fullPool(t *testing.T, opt Options) *Ledger {
	t.Helper()
	l := New(opt)
	l.SetLimit("node:a", 1)
	if err := l.Acquire(context.Background(), Request{Holder: "h", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	return l
}

// A request with no PRD (an operator's) is never matched by an empty id.
func TestSetPriorityEmptyIDLeavesRequestWithoutPRD(t *testing.T) {
	l := fullPool(t, fast())
	startAcquire(l, Request{Holder: "op", Priority: 5, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	if got := l.SetPriority("", 99); got != 0 {
		t.Fatalf(`SetPriority("", 99) = %d, want 0`, got)
	}
	if got := waitingEntry(t, l, "op").Priority; got != 5 {
		t.Fatalf("priority of the request without a PRD = %d, want 5", got)
	}
}

func TestSetPriorityChangesEveryWaiterOfThePRD(t *testing.T) {
	l := fullPool(t, fast())
	startAcquire(l, Request{Holder: "b1", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	startAcquire(l, Request{Holder: "b2", PRDID: "b", Priority: 2, Pools: []string{"node:a"}})
	waitForQueued(t, l, 2)

	if got := l.SetPriority("b", 99); got != 2 {
		t.Fatalf("SetPriority(b, 99) = %d, want 2", got)
	}
	for _, h := range []string{"b1", "b2"} {
		if got := waitingEntry(t, l, h).Priority; got != 99 {
			t.Fatalf("priority of %s = %d, want 99", h, got)
		}
	}
}

func TestSetPrioritySameValueCountsNothing(t *testing.T) {
	l := fullPool(t, fast())
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 5, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	if got := l.SetPriority("b", 5); got != 0 {
		t.Fatalf("SetPriority with the same value = %d, want 0", got)
	}
}

func TestSetPrioritySignalsChanged(t *testing.T) {
	l := fullPool(t, fast())
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	changed := l.Changed()
	l.SetPriority("b", 99)
	select {
	case <-changed:
	default:
		t.Fatal("SetPriority changed a waiter but did not close Changed()")
	}
}

// With a poll interval of an hour, only the pass SetPriority runs can see that
// the waiter's Refresh now names a free pool.
func TestSetPriorityRunsADispatchPass(t *testing.T) {
	l := fullPool(t, Options{PollInterval: time.Hour})
	var moved atomic.Bool
	refresh := func() Request {
		if moved.Load() {
			return Request{Pools: []string{"node:free"}}
		}
		return Request{Pools: []string{"node:a"}}
	}
	done := startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}, Refresh: refresh})
	waitForQueued(t, l, 1)

	moved.Store(true)
	l.SetPriority("b", 99)
	if !l.Held("b") {
		t.Fatal("b was not granted by SetPriority's dispatch pass")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A verifier, judge or council request waits at its own priority: it is not
// changed or counted, and an earlier stamp does not change it either.
func TestSetPriorityLeavesOwnPriority(t *testing.T) {
	l := fullPool(t, fast())
	startAcquire(l, Request{Holder: "verify", PRDID: "b", Priority: 3, OwnPriority: true, Pools: []string{"node:a"}})
	startAcquire(l, Request{Holder: "work", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 2)

	stamp := l.PriorityStamp()
	if got := l.SetPriority("b", 99); got != 1 {
		t.Fatalf("SetPriority(b, 99) = %d, want 1", got)
	}
	if got := waitingEntry(t, l, "verify").Priority; got != 3 {
		t.Fatalf("own priority = %d, want 3", got)
	}
	startAcquire(l, Request{Holder: "judge", PRDID: "b", Priority: 4, OwnPriority: true, PriorityStamp: stamp, Pools: []string{"node:a"}})
	waitForQueued(t, l, 3)
	if got := waitingEntry(t, l, "judge").Priority; got != 4 {
		t.Fatalf("own priority queued after SetPriority = %d, want 4", got)
	}
}

// A request stamped before a SetPriority and queued after it takes the new
// priority and keeps it through a Retarget that carries the old one.
func TestSetPriorityBetweenStampAndQueue(t *testing.T) {
	l := fullPool(t, fast())
	l.SetLimit("node:c", 1)
	if err := l.Acquire(context.Background(), Request{Holder: "h2", PRDID: "y", Pools: []string{"node:c"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	old := Request{Holder: "b", PRDID: "b", Priority: 1, PriorityStamp: l.PriorityStamp(), Pools: []string{"node:a"}}
	l.SetPriority("b", 99)
	startAcquire(l, old)
	waitForQueued(t, l, 1)
	if got := waitingEntry(t, l, "b").Priority; got != 99 {
		t.Fatalf("queued priority = %d, want 99", got)
	}
	moved := old
	moved.Pools = []string{"node:c"}
	if !l.Retarget("b", moved) {
		t.Fatal("Retarget(b) to node:c: want true")
	}
	if got := waitingEntry(t, l, "b").Priority; got != 99 {
		t.Fatalf("priority after Retarget = %d, want 99", got)
	}
}

// A request stamped after a SetPriority read a newer record, so it keeps the
// priority it carries.
func TestSetPriorityBeforeStampDoesNotApply(t *testing.T) {
	l := fullPool(t, fast())
	l.SetPriority("b", 99)
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 7, PriorityStamp: l.PriorityStamp(), Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)
	if got := waitingEntry(t, l, "b").Priority; got != 7 {
		t.Fatalf("queued priority = %d, want its own 7", got)
	}
}
