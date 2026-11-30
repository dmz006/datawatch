package autonomous

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
)

// storedTaskWait runs the real admission of a task on pools until its wait is
// stored on the task record, and returns the text as stored.
func storedTaskWait(t *testing.T, led *capacity.Ledger, role capacity.Role, pools ...string) string {
	t.Helper()
	m, _, _, _ := apiFixture(t)
	m.SetCapacity(led, func(string, string) ([]string, string) { return pools, "" })
	prd := newPRDWithTasks(t, m, 1)
	cur, _ := m.Store().GetPRD(prd.ID)
	queued := cur.Story[0].Tasks[0]
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.acquireLease(ctx, cur, &queued, "opencode", "", role, nil, "")
	}()
	defer func() { cancel(); <-done }()
	stored := ""
	capWaitUntil(t, func() bool {
		snap, ok := m.Store().TaskSnapshot(queued.ID)
		stored = snap.WaitReason
		return ok && stored != ""
	})
	return stored
}

// The stored form of a wait can end with the requested-pool note. The status
// reader still tells the wait apart.
func TestStoredWaitWithRequestedPoolHasItsCause(t *testing.T) {
	check := func(name, stored string, want WaitCause) {
		t.Helper()
		if !strings.Contains(stored, requestedPoolMarker) {
			t.Fatalf("%s: the stored text has no requested-pool note, so this proves nothing: %q", name, stored)
		}
		if got := StatusWaitCause(stored); got != want {
			t.Errorf("%s: cause %q, want %q: %q", name, got, want, stored)
		}
	}
	adopting := func() *capacity.Ledger {
		led := capacity.New(capacity.Options{PollInterval: time.Millisecond, AdoptBeforeAdmit: func() bool { return true }})
		led.BeginAdoption()
		return led
	}
	check("restart adoption, worker", storedTaskWait(t, adopting(), capacity.RoleWorker, "llm:b"), WaitCauseAdoptionPending)

	reserve := capacity.New(capacity.Options{PollInterval: time.Millisecond,
		RoleBackpressure: func(pool string, _ capacity.Role, _ map[capacity.Role]int) (bool, string) {
			return pool == "llm:b", BackoffReserveWaitReason
		}})
	check("review reserve in use", storedTaskWait(t, reserve, capacity.RoleVerifier, "llm:b", "llm:c"), WaitCauseBackoff)

	// A queued planner moved to another pool stores the same note on the
	// Automaton.
	m, _, _, _ := apiFixture(t)
	slow := adopting()
	m.SetCapacity(slow, func(backend, _ string) ([]string, string) { return []string{"llm:" + backend}, "" })
	prd := newPRDWithTasks(t, m, 1)
	cur, _ := m.Store().GetPRD(prd.ID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.decomposeLeased(cur, "opencode", "", DecomposeRequest{})
	}()
	stored := ""
	planWait := func() bool {
		snap, ok := m.Store().SnapshotPRD(prd.ID)
		if ok {
			stored = snap.WaitReason
		}
		return stored != ""
	}
	capWaitUntil(t, planWait)
	profile := "pb"
	if _, r, err := m.SetPRDLLM(prd.ID, nil, nil, nil, &profile, nil, "test"); err != nil || r == nil || r.Outcome != PlanningRequeued {
		t.Fatalf("the queued planner was not moved: %+v %v", r, err)
	}
	planWait()
	slow.MarkAdoptionComplete() // lets the planner in, so it leaves the queue
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the admitted planner did not finish")
	}
	check("restart adoption, planner", stored, WaitCauseAdoptionPending)

	// Placement approval is matched on its whole text too.
	check("placement approval", nameRequestedPool(PlacementApprovalWaitReason, []string{"llm:b"}), WaitCausePlacementApproval)
	// A held task's title may hold the note's words.
	held := ClaudeRetryHoldQuestion(&Task{ID: "a", Title: "x" + requestedPoolMarker + "y"}, 3)
	if got := StatusWaitCause(held); got != WaitCauseClaudeRetryLimit {
		t.Errorf("claude retry hold: cause %q: %q", got, held)
	}
}
