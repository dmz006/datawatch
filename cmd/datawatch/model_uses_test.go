// The daemon refuses automated work on a model entry that does not allow it,
// at each place it picks the model.
package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/inference"
)

func useTestRegistry(t *testing.T) func() *inference.Registry {
	t.Helper()
	reg := inference.NewRegistry()
	for _, l := range []*inference.LLM{
		{Name: "ollama", Kind: inference.KindOllama},
		{Name: "openwebui", Kind: inference.KindOpenWebUI},
		{Name: "coder", Kind: inference.KindOpenCode},
		{Name: "claude-code", Kind: inference.KindClaudeCode},
		{Name: "pi-prompt", Kind: inference.KindPiPrompt},
	} {
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	return func() *inference.Registry { return reg }
}

// Planner: per-Automaton backend (decomposition profile, ladder or routing
// pick), then autonomous.planning_backend, then the built-in "ollama".
func TestGatePlannerUse(t *testing.T) {
	for _, c := range []struct {
		name, req, global string
		allow             bool
	}{
		{"automaton picks claude", "claude-code", "ollama", true},
		{"automaton picks opencode", "coder", "claude-code", false},
		{"global ollama", "", "ollama", false},
		{"global openwebui", "", "openwebui", false},
		{"global claude", "", "claude-code", true},
		{"nothing configured", "", "", false},
	} {
		calls := 0
		fn := gatePlannerUse(useTestRegistry(t), func() string { return c.global },
			func(autonomouspkg.DecomposeRequest) (string, error) { calls++; return "plan", nil })
		_, err := fn(autonomouspkg.DecomposeRequest{Backend: c.req})
		if c.allow != (err == nil) || c.allow != (calls == 1) {
			t.Errorf("%s: err=%v planner calls=%d, want allowed=%v", c.name, err, calls, c.allow)
		}
		if err != nil && !inference.IsUseRefused(err) {
			t.Errorf("%s: %v is not a refusal", c.name, err)
		}
	}
}

// Worker launch, cluster dispatch included. An empty backend on a local launch
// is left to session start, which knows what it resolves to.
func TestGateSpawnUse(t *testing.T) {
	for _, c := range []struct {
		name    string
		req     autonomouspkg.SpawnRequest
		def     string
		launchs int
	}{
		{"approved", autonomouspkg.SpawnRequest{Backend: "pi-prompt"}, "", 1},
		{"blocked", autonomouspkg.SpawnRequest{Backend: "coder"}, "", 0},
		{"cluster blocked", autonomouspkg.SpawnRequest{Backend: "ollama", ClusterProfile: "k8s"}, "", 0},
		{"cluster empty backend, blocked default", autonomouspkg.SpawnRequest{ClusterProfile: "k8s"}, "coder", 0},
		{"local empty backend", autonomouspkg.SpawnRequest{}, "coder", 1},
	} {
		calls := 0
		fn := gateSpawnUse(useTestRegistry(t), func() string { return c.def },
			func(context.Context, autonomouspkg.SpawnRequest) (autonomouspkg.SpawnResult, error) {
				calls++
				return autonomouspkg.SpawnResult{}, nil
			})
		_, err := fn(context.Background(), c.req)
		if calls != c.launchs || (c.launchs == 0) != inference.IsUseRefused(err) {
			t.Errorf("%s: launches=%d err=%v, want %d", c.name, calls, err, c.launchs)
		}
	}
}

// A blocked verifier pool candidate is skipped before any slot is taken, so the
// next allowed one is picked.
func TestGateTryAdmit_VerifierPoolSkipsBlocked(t *testing.T) {
	var tried []string
	try := gateTryAdmit(useTestRegistry(t), inference.UseCheck, func(b, _ string) (func(), string, bool) {
		tried = append(tried, b)
		return func() {}, "", true
	})
	for _, b := range []string{"ollama", "openwebui", "coder", "claude-code"} {
		try(b, "")
	}
	if !slices.Equal(tried, []string{"claude-code"}) {
		t.Errorf("slots tried for %v, want claude-code only", tried)
	}
	if gateTryAdmit(useTestRegistry(t), inference.UseCheck, nil) != nil {
		t.Error("no pool must stay no pool")
	}
}

// The judge's non-blocking probe: a blocked backend answers false without the
// probe being called; an allowed backend calls it and returns its answer.
func TestGateJudgeProbe(t *testing.T) {
	for _, c := range []struct {
		name, backend string
		wantCalls     int
	}{
		{"blocked backend", "ollama", 0},
		{"allowed backend", "claude-code", 1},
	} {
		calls := 0
		probe := gateJudgeProbe(useTestRegistry(t), func(context.Context, string, string, string, string) bool {
			calls++
			return true
		})
		got := probe(context.Background(), c.backend, "model", "unit", "prd")
		if calls != c.wantCalls || got != (c.wantCalls == 1) {
			t.Errorf("%s: got=%v probe calls=%d, want calls=%d", c.name, got, calls, c.wantCalls)
		}
	}
}

func TestCheckRefusalVerdicts(t *testing.T) {
	reg := useTestRegistry(t)
	if verifierUseRefusal(reg, "claude-code") != nil || guardrailUseRefusal(reg, "rules", "pi-prompt") != nil {
		t.Fatal("an approved judge was refused")
	}
	v := verifierUseRefusal(reg, "ollama")
	if v == nil || v.OK || v.Category != "setup" || !strings.Contains(v.Summary, "model use refused") {
		t.Errorf("verifier on ollama: %+v, want a setup verdict with the reason", v)
	}
	g := guardrailUseRefusal(reg, "rules", "coder")
	// "setup": not "infra" (which is re-run and then moved to another judge)
	// and not "" (which starts a content auto-fix).
	if g == nil || g.Outcome != "block" || g.Category != "setup" || g.Guardrail != "rules" || !strings.Contains(g.Summary, "model use refused") {
		t.Errorf("guardrail on opencode: %+v, want a setup block with the reason", g)
	}
}

// Supervisor loop, merge conflict model and the other one-call picks.
func TestGateModelCall(t *testing.T) {
	calls := 0
	fn := gateModelCall(useTestRegistry(t), inference.UseCheck,
		func(context.Context, string, string, string) (string, error) { calls++; return "a", nil })
	if _, err := fn(context.Background(), "ollama", "", "p"); !inference.IsUseRefused(err) || calls != 0 {
		t.Errorf("ollama: err=%v calls=%d, want refusal without a call", err, calls)
	}
	if _, err := fn(context.Background(), "claude-code", "", "p"); err != nil || calls != 1 {
		t.Errorf("claude-code: err=%v calls=%d", err, calls)
	}
}

// Fall-through alternates (and the lane fill pair) never offer a blocked entry.
func TestEntriesAllowing_FallthroughAlternates(t *testing.T) {
	list := entriesAllowing(inference.UseTask, registryEntries(useTestRegistry(t)))()
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"claude-code", "pi-prompt"}) {
		t.Errorf("alternate entries = %v", names)
	}
}

func TestOneShotModelUse(t *testing.T) {
	for name, want := range map[string]inference.Use{
		decomposeSessionName:         inference.UsePlan,
		"autonomous:verify:t1":       inference.UseCheck,
		"autonomous:guardrail:u1":    inference.UseCheck,
		"supervisor-loop-0123abcdef": inference.UseCheck,
	} {
		if got := oneShotModelUse(name); got != want {
			t.Errorf("%s: use %s, want %s", name, got, want)
		}
	}
}
