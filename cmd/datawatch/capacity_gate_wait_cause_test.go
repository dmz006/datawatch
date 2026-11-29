package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
)

// Every wait the daemon's capacity gates cause is told apart by its cause: the
// text comes from the real gate, wrapped by a real ledger.
func TestDaemonGateWaitsHaveTheirCause(t *testing.T) {
	waitText := func(opt capacity.Options, pool string) string {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		got := ""
		_ = capacity.New(opt).Acquire(ctx, capacity.Request{Holder: "w", Pools: []string{pool}, Role: capacity.RoleWorker, Model: "m"},
			time.Minute, func() bool { return false }, func(reason string) { got = reason; cancel() })
		return got
	}
	check := func(name, reason string, want autonomous.WaitCause) {
		t.Helper()
		if !strings.HasPrefix(reason, "pool ") {
			t.Fatalf("%s: the gate did not hold the request: %q", name, reason)
		}
		if got := autonomous.ClassifyWaitReason(reason); got != want {
			t.Errorf("%s: cause %q, want %q: %q", name, got, want, reason)
		}
	}

	var mu sync.Mutex
	check("GPU busy", waitText(capacity.Options{Backpressure: gpuNodeBackpressure(func() int { return 90 }, &mu,
		map[string]float64{"a": 95})}, "node:a"), autonomous.WaitCauseGPUBusy)

	bo := autonomous.NewBackoff()
	bo.SetWithModels("x", time.Now().Add(time.Hour), "weekly limit", autonomous.BackoffSourceOperator, true, "", []string{"m"})
	check("model back-off", waitText(capacity.Options{AutonomousModelBackpressure: backoffBackpressure(bo)}, "llm:x"),
		autonomous.WaitCauseBackoff)

	whole := autonomous.NewBackoff()
	whole.Set("x", time.Now().Add(time.Hour), "weekly limit", autonomous.BackoffSourceOperator)
	reserve := autonomous.NewBackoffReserve(time.Now, func() int { return 0 }, func() int64 { return 0 })
	check("backend back-off, worker", waitText(capacity.Options{RoleBackpressure: backoffReserveBackpressure(whole, reserve)}, "llm:x"),
		autonomous.WaitCauseBackoff)

	holds := newPaceHolds(time.Now)
	holds.Set("x", "the pace policy holds new workers", time.Now().Add(time.Hour))
	check("pace hold", waitText(capacity.Options{RoleBackpressure: paceHoldBackpressure(holds, nil)}, "llm:x"),
		autonomous.WaitCauseBackoff)

	// The shared-node gate needs a confirmed peer match; its text starts with
	// the shared prefix the gate adds.
	check("shared node", waitText(capacity.Options{Backpressure: func(string) (bool, string) {
		return true, autonomous.SharedNodeGateWaitPrefix + "shared node busy on peer p: 2 of 2 in use across both daemons"
	}}, "node:a"), autonomous.WaitCauseSharedNode)
}
