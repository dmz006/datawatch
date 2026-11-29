package autonomous

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
)

// An Automaton of kind bug with no explicit priority waits at the kind's 80.
// Changing its LLM re-queues the waiting request; the moved request must keep
// 80, not the stored prd.Priority (0 here, since the kind decides it).

const kindBugPriority = 80

// kindBugRig is a running kind-bug Automaton whose worker is held behind two
// busy nodes, so a request queued on either node stays visible in the ledger.
func kindBugRig(t *testing.T) (*Manager, *capacity.Ledger, *PRD, *Task) {
	t.Helper()
	m, _, _, _ := apiFixture(t)
	m.SetPriorityByKind(map[string]int{"bug": kindBugPriority})
	led := capacity.New(capacity.Options{PollInterval: 10 * time.Millisecond})
	for _, n := range []string{"solo", "fastb"} {
		led.SetLimit("node:"+n, 1)
	}
	m.SetCapacity(led, func(backend, model string) ([]string, string) {
		if backend == "ollama" {
			return []string{"host", "llm:pool", "node:fastb"}, "fastb"
		}
		return []string{"host", "llm:pool", "node:solo"}, "solo"
	})
	for _, n := range []string{"solo", "fastb"} {
		if err := led.Acquire(context.Background(), capacity.Request{Holder: "busy-" + n, PRDID: "busy", Pools: []string{"node:" + n}}, 0, nil, nil); err != nil {
			t.Fatalf("busy-%s: %v", n, err)
		}
	}
	prd := newPRDWithTasks(t, m, 1)
	if err := m.SetPRDKind(prd.ID, "bug"); err != nil {
		t.Fatalf("SetPRDKind: %v", err)
	}
	cur, _ := m.Store().GetPRD(prd.ID)
	cur.Status = PRDRunning
	cur.Story[0].Tasks[0].Status = TaskWaitingCapacity
	if err := m.Store().SavePRD(cur); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	return m, led, cur, &cur.Story[0].Tasks[0]
}

// waitForPoolWaiter polls until holder has one queued request whose pools
// include pool, and returns that request's priority.
func waitForPoolWaiter(t *testing.T, led *capacity.Ledger, holder, pool string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, w := range led.Snapshot().Waiting {
			if w.Holder == holder && slices.Contains(w.Pools, pool) {
				return w.Priority
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s never queued on %s; waiting=%+v", holder, pool, led.Snapshot().Waiting)
	return 0
}

func TestKindBugWorkerKeepsKindPriorityAfterLLMChange(t *testing.T) {
	m, led, prd, task := kindBugRig(t)
	queueWorker(t, m, led, prd, task)
	if got := queuedPriority(t, led, task.ID); got != kindBugPriority {
		t.Fatalf("before the change the worker waits at %d, want %d", got, kindBugPriority)
	}
	if _, res, err := m.SetTaskLLM(prd.ID, task.ID, "ollama", "", "m2", "op"); err != nil || res == nil || !res.Changed[0].CapacityMoved {
		t.Fatalf("SetTaskLLM res=%+v err=%v, want capacity moved", res, err)
	}
	if got := waitForPoolWaiter(t, led, task.ID, "node:fastb"); got != kindBugPriority {
		t.Fatalf("after the LLM change the worker waits at %d, want %d (the kind's priority)", got, kindBugPriority)
	}
}

func TestKindBugPlannerKeepsKindPriorityAfterLLMChange(t *testing.T) {
	m, led := twoPoolPlanningFixture(t)
	m.SetPriorityByKind(map[string]int{"bug": kindBugPriority})
	prd, _ := m.CreatePRD("s", "/w/proj", "pa", "pm", EffortNormal)
	if err := m.SetPRDKind(prd.ID, "bug"); err != nil {
		t.Fatalf("SetPRDKind: %v", err)
	}
	seedPlanningProfile(t, m, prd.ID, "pa", "pm")

	goDecomposeAndWait(t, m, prd.ID)
	pollUntil(t, 3*time.Second, "planner queued on the old pool", func() bool {
		return plannerWaiter(led, prd.ID) != nil
	})
	if got := plannerWaiter(led, prd.ID).Priority; got != kindBugPriority {
		t.Fatalf("before the change the planner waits at %d, want %d", got, kindBugPriority)
	}

	sp := func(s string) *string { return &s }
	_, res, err := m.SetPRDLLM(prd.ID, nil, nil, nil, sp("pb"), nil, "test")
	if err != nil {
		t.Fatalf("SetPRDLLM: %v", err)
	}
	if res == nil || res.Outcome != PlanningRequeued {
		t.Fatalf("res=%+v, want a requeued planning run", res)
	}
	pollUntil(t, 3*time.Second, "planner moved to llm:pb", func() bool {
		w := plannerWaiter(led, prd.ID)
		return w != nil && strings.Contains(strings.Join(w.Pools, ","), "llm:pb")
	})
	if got := plannerWaiter(led, prd.ID).Priority; got != kindBugPriority {
		t.Fatalf("after the change the planner waits at %d, want %d (the kind's priority)", got, kindBugPriority)
	}
}
