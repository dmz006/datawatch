// Where the daemon picks a model for automated work, it asks the entry's
// allowed uses (inference.CheckUse). Local sessions are checked at session
// start, on the backend the start finally resolves to (startUseCheck for
// schedules, pipelines and agent starts); the other gates cover the picks that
// start no local session, and keep blocked entries out of the candidate lists
// so an allowed one is picked instead.

package main

import (
	"context"
	"strings"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

// useRegistry reads the LLM registry at call time; it is built after some of
// the callers are wired, and may be nil (the kind defaults then apply).
type useRegistry = func() *inference.Registry

type tryAdmitFn = func(backend, model string) (func(), string, bool)

// gatePlannerUse checks the planner's backend, in the order the planner picks
// it: the request's (per-Automaton, ladder or routing pick), then
// autonomous.planning_backend, then "ollama".
func gatePlannerUse(reg useRegistry, planningBackend func() string, next autonomouspkg.DecomposeFn) autonomouspkg.DecomposeFn {
	return func(req autonomouspkg.DecomposeRequest) (string, error) {
		ref := req.Backend
		if ref == "" {
			ref = planningBackend()
		}
		if ref == "" {
			ref = string(inference.KindOllama)
		}
		if err := inference.CheckUse(reg(), ref, inference.UsePlan); err != nil {
			return "", err
		}
		return next(req)
	}
}

// gateSpawnUse checks a worker launch. A local launch with no backend is left
// to session start, which knows what routing rules and defaults resolve it to;
// a cluster launch never reaches session start, so it is checked here.
func gateSpawnUse(reg useRegistry, defaultBackend func() string, next autonomouspkg.SpawnFn) autonomouspkg.SpawnFn {
	return func(ctx context.Context, req autonomouspkg.SpawnRequest) (autonomouspkg.SpawnResult, error) {
		ref := req.Backend
		if ref == "" && strings.TrimSpace(req.ClusterProfile) != "" {
			if ref = defaultBackend(); ref == "" {
				ref = string(inference.KindClaudeCode)
			}
		}
		if ref != "" {
			if err := inference.CheckUse(reg(), ref, inference.UseTask); err != nil {
				return autonomouspkg.SpawnResult{}, err
			}
		}
		return next(ctx, req)
	}
}

// gateTryAdmit keeps a blocked candidate out of a pool pick: it never takes a
// slot, so the next allowed candidate is picked.
func gateTryAdmit(reg useRegistry, use inference.Use, next tryAdmitFn) tryAdmitFn {
	if next == nil {
		return nil
	}
	return func(backend, model string) (func(), string, bool) {
		if inference.CheckUse(reg(), backend, use) != nil {
			return nil, "", false
		}
		return next(backend, model)
	}
}

// gateJudgeProbe is gateTryAdmit for the judge policy's non-blocking probe.
func gateJudgeProbe(reg useRegistry, next func(context.Context, string, string, string, string) bool) func(context.Context, string, string, string, string) bool {
	return func(ctx context.Context, backend, model, unitID, prdID string) bool {
		return inference.CheckUse(reg(), backend, inference.UseCheck) == nil && next(ctx, backend, model, unitID, prdID)
	}
}

// verifierUseRefusal is the verdict when the picked verifier backend may not
// check work: "setup", so the judge never ran and no auto-fix budget is spent.
func verifierUseRefusal(reg useRegistry, backend string) *autonomouspkg.VerificationResult {
	err := inference.CheckUse(reg(), backend, inference.UseCheck)
	if err == nil {
		return nil
	}
	return &autonomouspkg.VerificationResult{
		OK: false, Severity: "high",
		Summary:    "verifier: judge never ran — " + err.Error(),
		Issues:     []string{"configuration failure, not a finding about the task"},
		VerifiedAt: time.Now(),
		Category:   "setup",
	}
}

// guardrailUseRefusal is the same refusal for a guardrail judge. "setup" is
// not re-run (as "infra" is, and then moved to another judge), starts no
// content auto-fix and is not cached.
func guardrailUseRefusal(reg useRegistry, guardrail, backend string) *autonomouspkg.GuardrailVerdict {
	err := inference.CheckUse(reg(), backend, inference.UseCheck)
	if err == nil {
		return nil
	}
	return &autonomouspkg.GuardrailVerdict{
		Guardrail: guardrail, Outcome: "block", Severity: "high", Category: "setup",
		Summary:   "guardrail " + guardrail + " could not run: " + err.Error() + ". This is a configuration failure, not a finding about the work under review.",
		Issues:    []string{err.Error()},
		VerdictAt: time.Now(),
	}
}

// gateModelCall checks a one-call model job before the call.
func gateModelCall(reg useRegistry, use inference.Use, next func(context.Context, string, string, string) (string, error)) func(context.Context, string, string, string) (string, error) {
	return func(ctx context.Context, backend, model, prompt string) (string, error) {
		if err := inference.CheckUse(reg(), backend, use); err != nil {
			return "", err
		}
		return next(ctx, backend, model, prompt)
	}
}

// entriesAllowing lists only the entries that allow use, so fall-through
// alternates and the lane fill pair never offer a blocked one.
func entriesAllowing(use inference.Use, entries func() []inference.LLM) func() []inference.LLM {
	return func() []inference.LLM {
		var out []inference.LLM
		for _, e := range entries() {
			if e.Allows(use) {
				out = append(out, e)
			}
		}
		return out
	}
}

// startUseCheck is the session manager's check for a scheduled, pipeline or
// agent start. Until settled says start-up has loaded the model list, a missing
// list is a wait, not a refusal.
func startUseCheck(reg useRegistry, settled func() bool) session.StartUseCheck {
	return func(chosen, launches, use string) error {
		ready := settled()
		list := reg()
		if list == nil && !ready {
			return session.ErrStartingUp
		}
		return inference.CheckStartUse(list, chosen, launches, inference.Use(use))
	}
}

// oneShotModelUse is the use of a daemon one-shot session: planning for the
// decompose session, checking work for every other one (verifiers, judges and
// supervisor loop jobs).
func oneShotModelUse(sessionName string) inference.Use {
	if sessionName == decomposeSessionName {
		return inference.UsePlan
	}
	return inference.UseCheck
}
