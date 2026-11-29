package autonomous

// What the API and the audit log say about a wait is what they said before the
// status model: ClassifyWaitReason gives their cause values. This file uses
// only names that existed then, and its texts are written out, so the same
// file runs against the earlier code. Its expected values are that code's.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/capacity"
)

func TestAPIWaitCausesAreUnchanged(t *testing.T) {
	// requested is the cause of the same text with the requested-pool note.
	same := func(reason string, want WaitCause) {
		t.Helper()
		for _, r := range []string{reason, reason + " — requested pool llm:asked"} {
			if got := ClassifyWaitReason(r); got != want {
				t.Errorf("cause %q, want %q: %q", got, want, r)
			}
		}
	}
	// bareOnly is a cause matched on the whole text: the note hides it.
	bareOnly := func(reason string, want WaitCause) {
		t.Helper()
		if got := ClassifyWaitReason(reason); got != want {
			t.Errorf("cause %q, want %q: %q", got, want, reason)
		}
		if r := reason + " — requested pool llm:asked"; ClassifyWaitReason(r) != "" {
			t.Errorf("cause %q, want none: %q", ClassifyWaitReason(r), r)
		}
	}

	for _, r := range []string{
		"paused by operator (all work): r (by operator since 2026-11-29T10:00:00Z); the operator resumes it",
		"automation budget reached (automation): spent $2.00 of the $1.00 ceiling; reset time unknown",
		"model placement awaiting approval",
		"waiting for a compute node: pi worker on model m was granted capacity but no node of its LLM entry was leased",
		"attempt back-off: attempt 2 starts at 05:08:09",
		"infrastructure retry 1 of 3 at 05:08:09 (spawn)",
		"waiting for the merge of task abc into the Automaton branch",
		`Task "fix x" (i) used its 2 Claude retries and no other backend is available. Route it to another backend, raise usage.burn_guard.retry_limit_claude, or cancel it?`,
		"max sessions reached (4)",
		"launch refused: daemon is draining",
		`workspace lock: agent a already owns project "p" branch "b" (state=running)`,
		"waiting for work resumed after the restart to be adopted",
		"pool llm:x: last slot held for queued worker(s) a",
		"no eligible node among a, b: all excluded",
		"waiting for nodes a, b: a: 1/1 engines in use, held by h; b: 1/1 engines in use, held by i",
		"waiting for nodes a, b: a: drained; b: 1/1 engines in use, held by i",
		"pool llm:x backpressure: backoff: weekly limit",
		"pool llm:x backpressure: backoff: backend x backed off until 12:42 UTC (resets in 42m)",
		"pool node:a backpressure: GPU 95% busy (limit 90%)",
		"pool node:a backpressure: shared node: busy",
		"pool llm:x backpressure: the pace policy holds new workers",
		"pulling m onto node a",
		"pulling m onto node a: 40%",
		"pull of m on node a finished",
		"loading m on node a",
	} {
		same(r, "")
	}
	same("global cooldown active", WaitCauseGlobalCooldown)
	same("global cooldown until 12:00 UTC (in 5m)", WaitCauseGlobalCooldown)
	same("budget window full: x spent $2.00 of $1.00 ceiling; window rolls over at later", WaitCauseBudget)
	same("pool llm:x backpressure: budget window full: x spent $2.00 of $1.00 ceiling", WaitCauseBudget)
	same("backend x backed off until 12:42 UTC (resets in 42m)", WaitCauseBackoff)
	same("pool llm:x backpressure: backend x backed off until 12:42 UTC (resets in 42m)", WaitCauseBackoff)
	bareOnly("pool llm:x backpressure: back-off, review reserve in use", WaitCauseBackoff)
	same("tree lock: /r held by task t (PRD p) since unknown time", WaitCauseTreeLock)
	same("await_decision: q1", WaitCauseAwaitDecision)
	same("await_external: ci green", WaitCauseAwaitExternal)
	same("pool llm:x full (1/1, held by a)", WaitCausePoolFull)
	same("pool llm:x rate ceiling: requests 3/3 in 1m0s", WaitCauseRateCeiling)
	// One node: full, drained, in maintenance, denied or unhealthy all read
	// as a busy node.
	for _, why := range []string{"1/1 engines in use, held by a", "1/1 verifier slots in use, held by a",
		"last slot held for queued worker(s) b", "last verifier slot held for queued worker(s) b",
		"drained", "in maintenance", "consumer session_spawn denied", "unhealthy: probe failed"} {
		same("waiting for node a: "+why, WaitCauseNodeBusy)
	}
	same("waiting for nodes a, b: all candidate nodes drained or denied: a: drained; b: drained", WaitCauseNodeDrainedOrDenied)
}

// The audit log gets one capacity wait entry each time the cause changes. A
// gate whose text changes between waits that had no cause before adds none.
func TestCapacityWaitAuditEntriesAreNoMoreFrequent(t *testing.T) {
	var why atomic.Pointer[string]
	set := func(s string) { why.Store(&s) }
	set("GPU 95% busy (limit 90%)")
	led := capacity.New(capacity.Options{PollInterval: time.Millisecond,
		Backpressure: func(string) (bool, string) { s := *why.Load(); return s != "", s }})
	m, _, _, _ := apiFixture(t)
	m.SetCapacity(led, func(string, string) ([]string, string) { return []string{"llm:x"}, "" })
	ac := newAuditCapture()
	m.SetCapacityAudit(ac.recorder())
	prd := newPRDWithTasks(t, m, 1)
	cur, _ := m.Store().GetPRD(prd.ID)
	queued := cur.Story[0].Tasks[0]
	done := make(chan error, 1)
	go func() {
		done <- m.acquireLease(context.Background(), cur, &queued, "opencode", "", capacity.RoleWorker, nil, "")
	}()
	for _, next := range []string{"GPU 95% busy (limit 90%)", "backoff: weekly limit", "shared node: busy",
		"the pace policy holds new workers"} {
		set(next)
		capWaitUntil(t, func() bool {
			snap, ok := m.Store().TaskSnapshot(queued.ID)
			return ok && snap.WaitReason == "pool llm:x backpressure: "+next
		})
	}
	set("")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waits := 0
	for _, e := range ac.all() {
		if e.Action == audit.ActionCapacityWait {
			waits++
		}
	}
	if waits != 1 {
		t.Errorf("%d capacity wait entries, want 1", waits)
	}
}
