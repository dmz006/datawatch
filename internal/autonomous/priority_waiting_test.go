package autonomous

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
)

// heldSlot is capFixture with its one slot taken, so every later request waits.
func heldSlot(t *testing.T) (*Manager, *capacity.Ledger) {
	t.Helper()
	m, _, led := capFixture(t, 1)
	if err := led.Acquire(context.Background(), capacity.Request{Holder: "other", PRDID: "other", Pools: []string{"node:n1"}}, time.Second, nil, nil); err != nil {
		t.Fatal(err)
	}
	return m, led
}

// pinnedPRD is a one-task Automaton with an explicit priority.
func pinnedPRD(t *testing.T, m *Manager, priority int) (*PRD, *Task) {
	t.Helper()
	prd := newPRDWithTasks(t, m, 1)
	if err := m.SetPRDPriority(prd.ID, priority, "operator"); err != nil {
		t.Fatal(err)
	}
	return prd, &prd.Story[0].Tasks[0]
}

// queueWorker asks for the task's worker slot the way the executor does. The
// wait is ended and joined when the test ends.
func queueWorker(t *testing.T, m *Manager, led *capacity.Ledger, prd *PRD, task *Task) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.acquireLease(ctx, prd, task, "opencode", "", capacity.RoleWorker, nil, "")
	}()
	t.Cleanup(func() { cancel(); <-done })
	queuedPriority(t, led, task.ID)
}

// queuedPriority waits for holder's queued request and returns its priority.
func queuedPriority(t *testing.T, led *capacity.Ledger, holder string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, w := range led.Snapshot().Waiting {
			if w.Holder == holder {
				return w.Priority
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s never queued", holder)
	return 0
}

func wantGrantedFirst(t *testing.T, led *capacity.Ledger, first, second *Task) {
	t.Helper()
	led.Release("other")
	if !led.Held(first.ID) || led.Held(second.ID) {
		t.Fatalf("freed slot: held(expected first)=%v held(other waiter)=%v, want true false", led.Held(first.ID), led.Held(second.ID))
	}
}

// Raising and lowering an Automaton's priority moves its request that is
// already waiting for a slot.
func TestPriorityChangeMovesWaitingWork(t *testing.T) {
	for _, tc := range []struct {
		name       string
		changeB    bool
		newValue   int
		bGoesFirst bool
	}{
		{name: "raise the second", changeB: true, newValue: 99, bGoesFirst: true},
		{name: "lower the first", changeB: false, newValue: 0, bGoesFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, led := heldSlot(t)
			a, at := pinnedPRD(t, m, 5)
			b, bt := pinnedPRD(t, m, 1)
			queueWorker(t, m, led, a, at)
			queueWorker(t, m, led, b, bt)
			id := a.ID
			if tc.changeB {
				id = b.ID
			}
			if err := m.SetPRDPriority(id, tc.newValue, "operator"); err != nil {
				t.Fatal(err)
			}
			wantGrantedFirst(t, led, bt, at)
		})
	}
}

// An Automaton without an explicit priority takes its kind's priority, so
// changing the kind moves its waiting work too.
func TestKindChangeMovesWaitingWork(t *testing.T) {
	m, led := heldSlot(t)
	m.SetPriorityByKind(map[string]int{PRDKindBug: 80, PRDKindFeature: 20})
	a, at := pinnedPRD(t, m, 50)
	b := newPRDWithTasks(t, m, 1)
	if err := m.SetPRDKind(b.ID, PRDKindFeature); err != nil {
		t.Fatal(err)
	}
	bt := &b.Story[0].Tasks[0]
	queueWorker(t, m, led, a, at)
	queueWorker(t, m, led, b, bt)
	if err := m.SetPRDKind(b.ID, PRDKindBug); err != nil {
		t.Fatal(err)
	}
	wantGrantedFirst(t, led, bt, at)
}

// A change made after a worker's request is built and before it is queued
// still applies. attemptNow is read between the two.
func TestPriorityChangeBeforeQueueingWorker(t *testing.T) {
	m, led := heldSlot(t)
	prd, task := pinnedPRD(t, m, 1)
	var once sync.Once
	m.attemptClock = func() time.Time {
		once.Do(func() {
			if err := m.SetPRDPriority(prd.ID, 99, "operator"); err != nil {
				t.Error(err)
			}
		})
		return time.Now()
	}
	queueWorker(t, m, led, prd, task)
	if got := queuedPriority(t, led, task.ID); got != 99 {
		t.Fatalf("queued priority = %d, want 99", got)
	}
}

// The same gap for a planner: the fall-through alternates are read between
// building the request and queueing it.
func TestPriorityChangeBeforeQueueingPlanner(t *testing.T) {
	m, led := heldSlot(t)
	prd, _ := pinnedPRD(t, m, 1)
	cfg := m.Config()
	cfg.CapacityFallthrough = true
	m.SetConfig(cfg)
	var once sync.Once
	m.SetCapacityAlternates(func(string, string) []CapacityAlternate {
		once.Do(func() {
			if err := m.SetPRDPriority(prd.ID, 99, "operator"); err != nil {
				t.Error(err)
			}
		})
		return nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := m.decomposeLeased(prd, "opencode", "", DecomposeRequest{PRDID: prd.ID})
		done <- err
	}()
	got := queuedPriority(t, led, "plan:"+prd.ID)
	led.Release("other")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("planner: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("planner never finished")
	}
	if got != 99 {
		t.Fatalf("queued priority = %d, want 99", got)
	}
}

// The same gap for a resumed worker: resumeRequest builds the request that
// readmitSession then queues.
func TestPriorityChangeBeforeQueueingResume(t *testing.T) {
	m, led := heldSlot(t)
	prd, task := pinnedPRD(t, m, 1)
	req, ok, err := m.resumeRequest(prd, task, "", "", false)
	if err != nil || !ok {
		t.Fatalf("resumeRequest: ok=%v err=%v", ok, err)
	}
	if err := m.SetPRDPriority(prd.ID, 99, "operator"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = led.Acquire(ctx, req, 0, nil, nil)
	}()
	t.Cleanup(func() { cancel(); <-done })
	if got := queuedPriority(t, led, task.ID); got != 99 {
		t.Fatalf("queued priority = %d, want 99", got)
	}
}

// A verifier waits at its own priority (the worker session's), not the
// Automaton's, and keeps it when the Automaton's priority changes.
func TestPriorityChangeKeepsVerifierOwnPriority(t *testing.T) {
	m, led := heldSlot(t)
	prd, task := pinnedPRD(t, m, 1)
	holder := VerifyHolder(task.ID)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = m.AdmitJudge(ctx, JudgeAdmit{Holder: holder, PRDID: prd.ID, Backend: "opencode", Priority: 3})
	}()
	t.Cleanup(func() { cancel(); <-done })
	queuedPriority(t, led, holder)
	if err := m.SetPRDPriority(prd.ID, 99, "operator"); err != nil {
		t.Fatal(err)
	}
	if got := queuedPriority(t, led, holder); got != 3 {
		t.Fatalf("verifier queued priority = %d, want its own 3", got)
	}
}
