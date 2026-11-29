package autonomous

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/session"
)

// ledgerWaitReason asks a ledger for req and returns the wait reason the
// ledger reports while it cannot grant it.
func ledgerWaitReason(t *testing.T, led *capacity.Ledger, req capacity.Request) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := ""
	_ = led.Acquire(ctx, req, time.Minute, func() bool { return false }, func(reason string) {
		got = reason
		cancel()
	})
	if got == "" {
		t.Fatalf("request %+v did not wait", req)
	}
	return got
}

// Every text a writer stores as a wait reason is told apart by its cause. Each
// text comes from the code that writes it.
func TestEveryStoredWaitTextHasItsCause(t *testing.T) {
	check := func(name, reason string, want WaitCause) {
		t.Helper()
		if got := ClassifyWaitReason(reason); got != want {
			t.Errorf("%s: cause %q, want %q: %q", name, got, want, reason)
		}
	}
	block := pause.Block{Reason: "max sessions", By: "operator", At: time.Now()}
	check("operator pause, all work", block.Message(), WaitCauseOperatorPause)
	block.Scope, block.Project = pause.ScopeProject, "p"
	check("operator pause, project", block.Message(), WaitCauseOperatorPause)
	check("automation budget", automationBudgetHoldReason(BudgetVerdict{}), WaitCauseAutomationBudget)
	check("placement approval", PlacementApprovalWaitReason, WaitCausePlacementApproval)
	check("no node leased", noNodeWaitReason("pi", "m"), WaitCauseNoNodeLeased)
	check("attempt back-off", attemptBackoffWaitReason(2, time.Now()), WaitCauseAttemptBackoff)
	check("infra retry", infraRetryWaitReason(infraRetryPlan{Number: 2, MaxTries: 3, Class: InfraClassVerifierFault}, time.Now()),
		WaitCauseInfraRetry)
	check("claude retry limit", ClaudeRetryHoldQuestion(&Task{ID: "a", Title: "fix max sessions"}, 3), WaitCauseClaudeRetryLimit)

	m := &Manager{}
	check("global cooldown at spawn", m.globalCooldownReason(), WaitCauseGlobalCooldown)
	check("session cap", session.ErrMaxSessions.Error()+" (4) reached", WaitCauseSessionCap)
	check("session cap, wrapped", "spawn: "+session.ErrMaxSessions.Error()+" (4) reached", WaitCauseSessionCap)
	check("draining, typed", ErrLaunchRefusedDraining.Error(), WaitCauseDaemonDraining)
	check("draining, from a peer", session.ErrDaemonDraining.Error(), WaitCauseDaemonDraining)
	check("workspace lock", "workspace lock: agent a already owns project \"p\" branch \"b\" (state=running)",
		WaitCauseWorkspaceLock)

	// The ledger's own reasons.
	adopting := capacity.New(capacity.Options{AdoptBeforeAdmit: func() bool { return true }})
	adopting.BeginAdoption()
	check("adoption pending", ledgerWaitReason(t, adopting, capacity.Request{Holder: "w", Pools: []string{"host"}}),
		WaitCauseAdoptionPending)

	gated := capacity.New(capacity.Options{NodeGate: func(node, _ string) (bool, string) { return false, "drained" }})
	check("single drained node", ledgerWaitReason(t, gated, capacity.Request{Holder: "w", Node: "a", Pools: []string{"node:a"}}),
		WaitCauseNodeDrainedOrDenied)
	check("all candidates drained", ledgerWaitReason(t, gated, capacity.Request{Holder: "w", NodeChoices: []capacity.NodeChoice{{Name: "a"}, {Name: "b"}}}),
		WaitCauseNodeDrainedOrDenied)

	full := capacity.New(capacity.Options{})
	full.SetLimit("node:a", 1)
	full.SetLimit("node:b", 1)
	full.SetLimit("llm:x", 1)
	for _, p := range []string{"node:a", "node:b", "llm:x"} {
		if err := full.Acquire(context.Background(), capacity.Request{Holder: "held-" + p, Pools: []string{p}}, time.Second, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	check("node engines in use", ledgerWaitReason(t, full, capacity.Request{Holder: "w", Node: "a", Pools: []string{"node:a"}}),
		WaitCauseNodeBusy)
	check("pool full", ledgerWaitReason(t, full, capacity.Request{Holder: "w", Pools: []string{"llm:x"}}), WaitCausePoolFull)
	check("no candidate node", ledgerWaitReason(t, full, capacity.Request{Holder: "w", NodeChoices: []capacity.NodeChoice{{Name: "a"}, {Name: "b"}}}),
		WaitCauseNoCandidateNode)
	check("every candidate excluded", "no eligible node among a, b: all excluded", WaitCauseNoCandidateNode)
	check("last slot held, pool", "pool llm:x: last slot held for queued worker(s) a", WaitCauseSlotReserved)
	check("last slot held, node", "waiting for node a: last slot held for queued worker(s) b", WaitCauseNodeBusy)
	check("last verifier slot held, node", "waiting for node a: last verifier slot held for queued worker(s) b", WaitCauseNodeBusy)
	check("verifier slots in use", "waiting for node a: 1/1 verifier slots in use, held by b", WaitCauseNodeBusy)

	// The node loader's progress texts.
	seen := loaderTexts(t)
	if len(seen) < 4 {
		t.Fatalf("the model loader reported %d texts, want the pull, its progress, its end and the load: %q", len(seen), seen)
	}
	for _, r := range seen {
		check("model load", r, WaitCauseModelLoad)
	}
}

// loaderTexts runs the real model loader against a stand-in node that has to
// pull and load a model, and returns every wait text it reports.
func loaderTexts(t *testing.T) []string {
	t.Helper()
	var loaded atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ps":
			if loaded.Load() {
				_, _ = fmt.Fprint(w, `{"models":[{"name":"m:1","model":"m:1"}]}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"models":[]}`)
		case "/api/tags":
			_, _ = fmt.Fprint(w, `{"models":[]}`)
		case "/api/pull":
			_, _ = fmt.Fprintln(w, `{"status":"pulling manifest"}`)
			_, _ = fmt.Fprintln(w, `{"status":"downloading","total":100,"completed":10}`)
			_, _ = fmt.Fprintln(w, `{"status":"success"}`)
		case "/api/generate":
			loaded.Store(true)
			_, _ = fmt.Fprint(w, `{"done":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	loader := &inference.ModelLoader{Wait: 10 * time.Second, Poll: time.Millisecond}
	var seen []string
	if err := loader.Ensure(context.Background(), &compute.Node{Name: "a", Address: srv.URL}, "m:1",
		func(r string) { seen = append(seen, r) }); err != nil {
		t.Fatalf("load: %v", err)
	}
	return seen
}

func TestResumeSlotWait(t *testing.T) {
	pool := "pool llm:x full (1/1, held by a)"
	backoff := "backend x backed off until 12:42 UTC (resets in 42m) \u2014 maintenance"
	for _, r := range []string{
		AwaitDecisionWaitReasonFor("q-1") + " \u2014 " + pool,
		AwaitDecisionWaitReasonFor("q-1") + " \u2014 " + backoff,
		AwaitExternalWaitReasonFor("CI \u2014 run 4") + " \u2014 " + pool,
		AwaitExternalWaitReasonFor("CI run 4") + " \u2014 tree lock: /r held by task t (PRD p) since now",
	} {
		if !ResumeSlotWait(r) {
			t.Errorf("not seen as waiting for a slot: %q", r)
		}
	}
	for _, r := range []string{"", pool, AwaitDecisionWaitReasonFor("q-1"), AwaitExternalWaitReasonFor("CI \u2014 run 4"),
		pool + requestedPoolMarker + "llm:x", backoff} {
		if ResumeSlotWait(r) {
			t.Errorf("wrongly seen as waiting for a slot: %q", r)
		}
	}
}

func TestCheckPassedNeedsARealCheck(t *testing.T) {
	ok := &VerificationResult{OK: true, Summary: "looks right"}
	if !CheckPassed(&Task{Verification: ok}) {
		t.Error("a passing check is not seen")
	}
	for name, task := range map[string]*Task{
		"nil":                  nil,
		"no record":            {},
		"failed check":         {Verification: &VerificationResult{Summary: "wrong"}},
		"no verifier":          {Verification: &VerificationResult{OK: true, Summary: noVerifierSummary}},
		"child roll-up record": {ChildPRDID: "c1", Verification: ok},
	} {
		if CheckPassed(task) {
			t.Errorf("%s: reads as checked", name)
		}
	}
}
