package capacity

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

const poolRegressionPool = "llm:claude-code"

func poolRegressionHeld(t *testing.T, l *Ledger, pool string, want, waiting int) {
	t.Helper()
	leases := 0
	for _, ls := range l.Leases() {
		if sharesPool(ls.Pools, []string{pool}) {
			leases++
		}
	}
	st := l.Snapshot()
	held := -1
	for _, p := range st.Pools {
		if p.Name == pool {
			held = p.Held
		}
	}
	if leases != want || held != want || len(st.Waiting) != waiting {
		t.Fatalf("pool %s: leases %d, held %d, waiting %d; want %d, %d, %d", pool, leases, held, len(st.Waiting), want, want, waiting)
	}
}

type poolRegressionEvent struct {
	holder string
	queued bool
	err    error
}

func poolRegressionAcquire(ctx context.Context, l *Ledger, req Request, timeout time.Duration, events chan<- poolRegressionEvent) {
	var once sync.Once
	queued := func(string) {
		once.Do(func() { events <- poolRegressionEvent{holder: req.Holder, queued: true} })
	}
	err := l.Acquire(ctx, req, timeout, nil, queued)
	events <- poolRegressionEvent{holder: req.Holder, err: err}
}

func poolRegressionTen(t *testing.T, timeout time.Duration) (*Ledger, *fakeClock, chan poolRegressionEvent) {
	t.Helper()
	clock := newFakeClock()
	l := New(Options{Clock: clock})
	l.SetLimit(poolRegressionPool, 3)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	events := make(chan poolRegressionEvent, 30)
	for i := 0; i < 10; i++ {
		req := Request{Holder: fmt.Sprintf("task%d", i), PRDID: "p1", Pools: []string{poolRegressionPool}}
		go poolRegressionAcquire(ctx, l, req, timeout, events)
		ev := <-events
		if ev.holder != req.Holder || ev.err != nil || ev.queued != (i >= 3) {
			t.Fatalf("request %d = %+v, want %s queued %v", i, ev, req.Holder, i >= 3)
		}
		poolRegressionHeld(t, l, poolRegressionPool, min(i+1, 3), max(i-2, 0))
	}
	return l, clock, events
}

// Source: docs/howto/automata-capacity.md, "What it is": a waiting task starts when a slot frees, in order within an Automaton
func TestPoolRegressionTenIntoThreeAreServedInOrder(t *testing.T) {
	l, _, events := poolRegressionTen(t, 0)
	for i := 0; i < 10; i++ {
		l.Release(fmt.Sprintf("task%d", i))
		next := i + 3
		if next >= 10 {
			poolRegressionHeld(t, l, poolRegressionPool, 9-i, 0)
			continue
		}
		poolRegressionHeld(t, l, poolRegressionPool, 3, 9-next)
		holder := fmt.Sprintf("task%d", next)
		if !l.Held(holder) {
			t.Fatalf("release %d: %s not granted next", i, holder)
		}
		if ev := <-events; ev.holder != holder || ev.err != nil {
			t.Fatalf("release %d: event %+v, want %s granted", i, ev, holder)
		}
	}
}

// Source: docs/howto/automata-capacity.md, "What it is": a waiting task fails only if it waits longer than the capacity wait timeout
func TestPoolRegressionTenIntoThreeTimeOutWithoutTakingSlots(t *testing.T) {
	l, clock, events := poolRegressionTen(t, time.Minute)
	clock.Advance(time.Minute)
	for i := 0; i < 7; i++ {
		if ev := <-events; !errors.Is(ev.err, ErrWaitTimeout) {
			t.Fatalf("waiter %+v, want the wait-timeout error", ev)
		}
	}
	poolRegressionHeld(t, l, poolRegressionPool, 3, 0)
}

// Source: docs/howto/automata-capacity.md, "Operator overage": An operator start is never refused. The overage counts in the pool's used figure. Autonomous work waits until the pool is back under its limit
func TestPoolRegressionOperatorLeasesCountAgainstWorkers(t *testing.T) {
	cases := []struct {
		name      string
		pool      string
		operators int
	}{
		{"llm pool with a free slot left", poolRegressionPool, 2},
		{"llm pool filled by operators", poolRegressionPool, 3},
		{"llm pool over its limit", poolRegressionPool, 5},
		{"host pool with a free slot left", "host", 2},
		{"host pool over its limit", "host", 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := New(Options{Clock: newFakeClock()})
			l.SetLimit(tc.pool, 3)
			operator := func(holder string) {
				err := l.Acquire(context.Background(), Request{Holder: holder, Class: ClassOperator, Pools: []string{tc.pool}}, 0, nil,
					func(why string) { t.Fatalf("operator start %s had to wait: %s", holder, why) })
				if err != nil {
					t.Fatalf("operator start %s refused: %v", holder, err)
				}
			}
			for i := 0; i < tc.operators; i++ {
				operator(fmt.Sprintf("op%d", i))
			}
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			events := make(chan poolRegressionEvent, 10)
			free := max(3-tc.operators, 0)
			for i := 0; i <= free; i++ {
				go poolRegressionAcquire(ctx, l, Request{Holder: fmt.Sprintf("w%d", i), PRDID: "p1", Pools: []string{tc.pool}}, 0, events)
				if ev := <-events; ev.err != nil || ev.queued != (i == free) {
					t.Fatalf("worker %d = %+v, want queued %v", i, ev, i == free)
				}
			}
			last := fmt.Sprintf("w%d", free)
			poolRegressionHeld(t, l, tc.pool, tc.operators+free, 1)
			operator("late")
			held := tc.operators + free + 1
			poolRegressionHeld(t, l, tc.pool, held, 1)
			release := []string{"late"}
			for i := 0; i < free; i++ {
				release = append(release, fmt.Sprintf("w%d", i))
			}
			for i := 0; i < tc.operators; i++ {
				release = append(release, fmt.Sprintf("op%d", i))
			}
			for _, holder := range release {
				l.Release(holder)
				held--
				if held >= 3 {
					poolRegressionHeld(t, l, tc.pool, held, 1)
					continue
				}
				if !l.Held(last) {
					t.Fatalf("after releasing %s with %d left: %s not granted", holder, held, last)
				}
				if ev := <-events; ev.holder != last || ev.err != nil {
					t.Fatalf("event %+v, want %s granted", ev, last)
				}
				poolRegressionHeld(t, l, tc.pool, held+1, 0)
				return
			}
			t.Fatalf("%s was never granted", last)
		})
	}
}
