package autonomous

import "strings"

// resolvePlannedModel picks the model string passed to a decompose/planning
// session for the resolved planning backend. For a claude-code session with
// no operator-named model it returns the daemon default (model_policy.go),
// so the planner CLI never falls back to the account's built-in model.
// For any other backend it returns "" when no model pairs, so the session
// backend uses its own default.
// Precedence, most specific wins:
//  1. prdDecompositionModel — an explicit PRD-level planning pairing always wins.
//  2. globalPlanningModel — only when it is paired with backend: the global
//     planning backend is empty or equal to backend, and the model does not
//     carry a "<prefix>/<model>" prefix that backend cannot serve.
//  3. prdModel — only when the PRD's own backend equals backend, so the model
//     belongs to that backend.
//  4. globalVerificationModel — v9.10.19 last-resort tier; paired with
//     validateModelForBackend, so it also refuses a bare claude-* alias on a
//     pi-family backend (the BL418 class) and a provider-qualified name on
//     claude-code. Lets a pi-family decompose session still get a model when
//     only autonomous.verification_model is configured.
//  5. the daemon default — for a claude-code backend, when tiers 1-4 named
//     no model, DefaultClaudeModel ("sonnet") is passed so the session
//     never runs on the CLI's account default (often a premium model).
//     Planning is not mechanical work, so the haiku row never applies.
//     Any other backend still gets "" — let the backend pick its default,
//     and callers resolving for a pi-family backend then fail loudly
//     (pinned_model.go / RequirePinnedModel): pi and pi-prompt never run
//     on a built-in default since v9.10.19.
//
// The pairing rule is decided by the backend the PRD or config names: the
// model must be one that backend can serve. pi-family backends serve
// provider-tagged models (e.g. "ollama/qwen3.8:27b"), so a foreign-looking
// prefix is fine for them; for other backends (e.g. an Ollama tag handed to
// claude-code) it stalls the session on an "unknown model" prompt, which is
// why each tier is checked against backend.
func resolvePlannedModel(kindOf EntryKindFn, backend, prdDecompositionModel, prdBackend, prdModel, globalPlanningBackend, globalPlanningModel, globalVerificationModel string) string {
	if prdDecompositionModel != "" {
		return prdDecompositionModel
	}
	kind := pairingBackend(kindOf, backend)
	if globalPlanningModel != "" && (globalPlanningBackend == "" || globalPlanningBackend == backend) && !carriesForeignBackendPrefix(globalPlanningModel, kind) {
		return globalPlanningModel
	}
	if prdModel != "" && prdBackend == backend {
		return prdModel
	}
	if globalVerificationModel != "" && validateModelForBackend(kind, globalVerificationModel) == nil {
		return globalVerificationModel
	}
	// Explicit-model policy (model_policy.go): none of tiers 1–4 named a
	// model, and the session runs on claude-code — either the decompose
	// backend or the PRD's own backend when no planning row named one.
	// Pass the daemon default instead of letting the CLI fall back to the
	// account's built-in model.
	if backend == claudeCodeBackendName || prdBackend == claudeCodeBackendName {
		return DefaultClaudeModel
	}
	return ""
}

// EntryKindFn reports the kind of a named LLM entry ("" when no entry has
// that name).
type EntryKindFn func(name string) string

// SetEntryKind wires the entry kinds planning pairs a model against. Nil
// pairs against the backend name alone.
func (m *Manager) SetEntryKind(fn EntryKindFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entryKind = fn
}

func (m *Manager) plannerKinds() EntryKindFn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entryKind
}

// pairingBackend is the pi-family kind of the entry named backend, so an
// operator's own entry name pairs like pi or pi-prompt; else backend itself.
func pairingBackend(kindOf EntryKindFn, backend string) string {
	if kindOf != nil {
		if kind := kindOf(backend); servesProviderModels(kind) {
			return kind
		}
	}
	return backend
}

// servesProviderModels reports whether backend accepts arbitrary model names
// written in pi's own "provider/model" form. The pi and pi-prompt backends
// forward any such model string to their configured provider (for example
// "ollama/qwen3.8:27b"), so the prefix is a provider tag, not a different
// datawatch backend.
func servesProviderModels(backend string) bool {
	return backend == "pi" || backend == "pi-prompt"
}

// carriesForeignBackendPrefix reports whether model is written as
// "<prefix>/<model>" with a prefix backend cannot serve. pi-family backends
// serve provider-tagged models, so they never carry a foreign prefix. For
// other backends the prefix names a backend the PRD or config did not
// select, so the model does not pair with backend.
func carriesForeignBackendPrefix(model, backend string) bool {
	if servesProviderModels(backend) {
		return false
	}
	_, foreign := foreignModelPrefix(model, backend)
	return foreign
}

// foreignModelPrefix returns the "<prefix>" of a model written as
// "<prefix>/<model>" when that prefix differs from backend. The second
// result is false when there is no prefix or the prefix names backend.
func foreignModelPrefix(model, backend string) (string, bool) {
	prefix, _, found := strings.Cut(model, "/")
	return prefix, found && prefix != backend
}
