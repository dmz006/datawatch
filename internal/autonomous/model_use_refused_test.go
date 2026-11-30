// A worker launch refused because its model entry does not allow task work
// stops the task with that reason: it is not retried as infrastructure.
package autonomous

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/inference"
)

func TestModelUseRefusedLaunch_StopsWithReasonNoRetry(t *testing.T) {
	refusal := inference.CheckUse(nil, "opencode", inference.UseTask)
	for _, err := range []error{
		refusal,
		errors.New("session start: 403 Forbidden — model use refused: model entry \"opencode\" (kind opencode) is not allowed for task work"),
	} {
		if err == nil {
			t.Fatal("opencode task work was not refused")
		}
		m, api, _, verify := apiFixture(t)
		prd := newPRDWithTasks(t, m, 1)
		old := capRetryPause
		capRetryPause = time.Millisecond
		var mu sync.Mutex
		calls := 0
		spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			return SpawnResult{}, err
		}
		got := runToTerminal(t, m, api, prd.ID, spawn, verify)
		capRetryPause = old
		tk := got.Story[0].Tasks[0]
		mu.Lock()
		n := calls
		mu.Unlock()
		if n != 1 || tk.InfraRetryCount != 0 || len(tk.InfraRetries) != 0 {
			t.Errorf("spawns=%d infra retries=%d: a refused model must not be retried", n, tk.InfraRetryCount)
		}
		if tk.Status != TaskFailed || !strings.Contains(tk.Error, "model use refused") {
			t.Errorf("task status=%s error=%q, want failed with the refusal reason", tk.Status, tk.Error)
		}
	}
}

// A planner refused for planning is not asked again: the setting cannot change
// between tries. The Automaton keeps the reason.
func TestModelUseRefusedPlanner_AskedOnceKeepsReason(t *testing.T) {
	calls := 0
	m, err := NewManager(t.TempDir(), DefaultConfig(), func(DecomposeRequest) (string, error) {
		calls++
		return "", inference.CheckUse(nil, "ollama", inference.UsePlan)
	})
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("add a flag", t.TempDir(), "claude-code", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	_, derr := m.Decompose(prd.ID)
	if derr == nil || !strings.Contains(derr.Error(), "model use refused") {
		t.Fatalf("decompose error = %v, want the refusal", derr)
	}
	if calls != 1 {
		t.Errorf("planner calls = %d, want 1", calls)
	}
	got, _ := m.Store().GetPRD(prd.ID)
	if got.LastDecomposeFailure == nil || !strings.Contains(got.LastDecomposeFailure.Detail, "model use refused") {
		t.Errorf("recorded planning failure = %+v, want the refusal reason", got.LastDecomposeFailure)
	}
}

// The judge refusal is a "setup" verdict: the judge ran no judgment, so it is
// not reported as a problem the judge found, and it is never replayed after the
// operator changes the entry's uses.
func TestSetupGuardrailVerdict_NotRetriedCachedOrAFinding(t *testing.T) {
	m, _, _, _ := apiFixture(t)
	prd := newPRDWithTasks(t, m, 1)
	v := GuardrailVerdict{Guardrail: "rules", Outcome: "block", Category: "setup", Summary: "model use refused: x"}
	calls := 0
	got, err := m.runGuardrailWithInfraRetry(context.Background(), prd, GuardrailInvocation{PRDID: prd.ID, UnitID: "u", Guardrail: "rules"},
		func(context.Context, GuardrailInvocation) (GuardrailVerdict, error) { calls++; return v, nil })
	if err != nil || calls != 1 || got.Category != "setup" {
		t.Errorf("calls=%d category=%q err=%v, want the verdict once", calls, got.Category, err)
	}
	if JudgeVerdictCacheable(v) {
		t.Error("a setup verdict must not be cached")
	}
	if k := judgeOutcomeKind(v); k != "" {
		t.Errorf("outcome kind = %q, want none: no judge ran", k)
	}
}
