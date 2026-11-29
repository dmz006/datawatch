package capacity

import (
	"context"
	"testing"
	"time"
)

// startAcquire queues req in a goroutine and reports Acquire's result.
func startAcquire(l *Ledger, req Request) chan error {
	done := make(chan error, 1)
	go func() {
		done <- l.Acquire(context.Background(), req, 3*time.Second, nil, nil)
	}()
	return done
}

// waitingEntry returns the queued request for holder from a snapshot.
func waitingEntry(t *testing.T, l *Ledger, holder string) Waiter {
	t.Helper()
	for _, w := range l.Snapshot().Waiting {
		if w.Holder == holder {
			return w
		}
	}
	t.Fatalf("no waiting entry for %q", holder)
	return Waiter{}
}

// TestSetPriorityReordersQueuedRequests: a priority change on a queued
// request reaches the queue, so a raised waiter is granted ahead of one
// queued with a higher priority.
func TestSetPriorityReordersQueuedRequests(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	if err := l.Acquire(context.Background(), Request{Holder: "h", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	doneA := startAcquire(l, Request{Holder: "a", PRDID: "a", Priority: 5, Pools: []string{"node:a"}})
	doneB := startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 2)

	if got := l.SetPriority("b", 99); got != 1 {
		t.Fatalf("SetPriority(b, 99) = %d, want 1", got)
	}
	if got := waitingEntry(t, l, "b").Priority; got != 99 {
		t.Fatalf("snapshot priority of b = %d, want 99", got)
	}

	l.Release("h")
	if !l.Held("b") {
		t.Fatal("releasing the lease should grant b (priority 99) before a (priority 5)")
	}
	if l.Held("a") {
		t.Fatal("a was granted ahead of b")
	}
	l.Release("b")
	select {
	case err := <-doneA:
		if err != nil {
			t.Fatalf("a: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a not granted after b released")
	}
	if err := <-doneB; err != nil {
		t.Fatalf("b: %v", err)
	}
}

// TestSetPriorityRetargetKeepsNewPriority is the trap: a queued request
// whose priority was set keeps it when Retarget moves it to other pools,
// even though the request passed to Retarget carries the old priority.
func TestSetPriorityRetargetKeepsNewPriority(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	l.SetLimit("node:c", 1)
	ctx := context.Background()
	if err := l.Acquire(ctx, Request{Holder: "h1", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Acquire(ctx, Request{Holder: "h2", PRDID: "y", Pools: []string{"node:c"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	if got := l.SetPriority("b", 99); got != 1 {
		t.Fatalf("SetPriority = %d, want 1", got)
	}
	if !l.Retarget("b", Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:c"}}) {
		t.Fatal("Retarget(b) to node:c: want true")
	}
	if got := waitingEntry(t, l, "b").Priority; got != 99 {
		t.Fatalf("after Retarget with old priority 1, queued priority = %d, want 99", got)
	}
}

// TestSetPriorityUnmarkedWaiterTakesRetargetPriority: without SetPriority,
// Retarget gives the moved request the priority it was passed.
func TestSetPriorityUnmarkedWaiterTakesRetargetPriority(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	l.SetLimit("node:c", 1)
	ctx := context.Background()
	if err := l.Acquire(ctx, Request{Holder: "h1", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Acquire(ctx, Request{Holder: "h2", PRDID: "y", Pools: []string{"node:c"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	if !l.Retarget("b", Request{Holder: "b", PRDID: "b", Priority: 7, Pools: []string{"node:c"}}) {
		t.Fatal("Retarget(b) to node:c: want true")
	}
	if got := waitingEntry(t, l, "b").Priority; got != 7 {
		t.Fatalf("unmarked waiter priority after Retarget = %d, want 7", got)
	}
}

// TestSetPrioritySurvivesReplan: the new priority is still there after a
// Replan, whose refresh copies placement only.
func TestSetPrioritySurvivesReplan(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	if err := l.Acquire(context.Background(), Request{Holder: "h", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	l.SetPriority("b", 99)
	l.Replan()
	if got := waitingEntry(t, l, "b").Priority; got != 99 {
		t.Fatalf("priority after Replan = %d, want 99", got)
	}
}

// TestSetPriorityLastCallWins: a second SetPriority replaces the first,
// including after a Retarget.
func TestSetPriorityLastCallWins(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	l.SetLimit("node:c", 1)
	ctx := context.Background()
	if err := l.Acquire(ctx, Request{Holder: "h1", PRDID: "x", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Acquire(ctx, Request{Holder: "h2", PRDID: "y", Pools: []string{"node:c"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	l.SetPriority("b", 99)
	if got := l.SetPriority("b", 50); got != 1 {
		t.Fatalf("second SetPriority = %d, want 1", got)
	}
	if got := waitingEntry(t, l, "b").Priority; got != 50 {
		t.Fatalf("priority after second SetPriority = %d, want 50", got)
	}
	if !l.Retarget("b", Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:c"}}) {
		t.Fatal("Retarget(b) to node:c: want true")
	}
	if got := waitingEntry(t, l, "b").Priority; got != 50 {
		t.Fatalf("priority after Retarget = %d, want 50", got)
	}
}

// TestSetPriorityNoOpCases: an empty id, an id with nothing waiting and a
// held lease (its PRDID matches but it is not queued) change nothing.
func TestSetPriorityNoOpCases(t *testing.T) {
	l := New(fast())
	l.SetLimit("node:a", 1)
	ctx := context.Background()
	if err := l.Acquire(ctx, Request{Holder: "hb", PRDID: "b", Pools: []string{"node:a"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	startAcquire(l, Request{Holder: "b", PRDID: "b", Priority: 1, Pools: []string{"node:a"}})
	waitForQueued(t, l, 1)

	if got := l.SetPriority("", 99); got != 0 {
		t.Fatalf("SetPriority(empty) = %d, want 0", got)
	}
	if got := l.SetPriority("nothing-waiting", 99); got != 0 {
		t.Fatalf("SetPriority(nothing waiting) = %d, want 0", got)
	}
	if got := waitingEntry(t, l, "b").Priority; got != 1 {
		t.Fatalf("queued priority after no-op calls = %d, want 1", got)
	}
	if !l.Held("hb") {
		t.Fatal("held lease hb was disturbed")
	}
	if got := l.SetPriority("b", 99); got != 1 {
		t.Fatalf("SetPriority(b) = %d, want 1", got)
	}
	leases := l.Leases()
	if len(leases) != 1 || leases[0].Holder != "hb" || leases[0].Pools[0] != "node:a" {
		t.Fatalf("held lease changed: %+v", leases)
	}
}

// waitForQueued waits until n requests (any holder) are queued.
func waitForQueued(t *testing.T, l *Ledger, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := len(l.Snapshot().Waiting); got == n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("queue never reached %d waiters", n)
}
