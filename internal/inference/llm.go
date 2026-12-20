// Package inference — v7.0.0 S2 LLM-inference registry + dispatcher.
//
// An LLM is a named definition `(name, kind, model, [compute_node1,
// compute_node2, ...])`. Consumers (Council, /api/ask, BL297 wizard,
// agent spawn, session spawning) call Dispatcher.Call(llm_name, ctx,
// req) and the dispatcher walks the ordered ComputeNode list, calls
// the kind-specific adapter against the first reachable Node, and
// returns. Failover lands per BL295 Q11 (per-LLM ordered failover —
// no round-robin; operator-controlled placement).
//
// Adapters live in internal/inference/adapters/{ollama,openwebui,
// opencode,claude}.go. Each implements the Adapter interface.
//
// Operator-decided 2026-05-08 (BL295 design Q21): every currently-
// supported LLM kind must be in v7.0.0 — won't ship without. Today's
// kinds: ollama, openwebui, opencode, claude (claude-code Anthropic
// API).
//
// Naming distinction from existing internal/llm: that package is for
// "AI coding assistants" (Claude Code, aider) that own a tmux session
// end-to-end. This package is for one-shot inference calls.

package inference

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kind enumerates supported LLM protocols.
//
// v7.0.0-alpha.14 (#228, operator-flagged 2026-05-09): expanded to
// cover every v6 backend identifier so the unified Compute model can
// migrate cfg.<Backend> blocks (alpha.15) into LLM registry entries
// without losing names. Some kinds (claude-code, opencode-acp, aider,
// goose, gemini, opencode-prompt, shell) are session-backend kinds —
// they describe a coding agent that runs in a tmux session, not a
// pure inference adapter. Their LLM registry entries hold the binary
// path, model selection, and console preferences; sessions resolve
// against them at start-time.
type Kind string

const (
	// Inference kinds — one-shot inference (Council, /api/ask, agent-spawn).
	KindOllama    Kind = "ollama"
	KindOpenWebUI Kind = "openwebui"
	KindOpenCode  Kind = "opencode" // ollama-protocol; opencode wraps ollama
	KindClaude    Kind = "claude"   // Anthropic API

	// Session-backend kinds — coding agents that run in tmux. Migrated
	// from cfg.<Backend> blocks in alpha.15. Adapter wiring for
	// inference is a no-op for these; they're resolvable LLM names
	// that sessions can target.
	KindClaudeCode     Kind = "claude-code"
	KindOpenCodeACP    Kind = "opencode-acp"
	KindOpenCodePrompt Kind = "opencode-prompt"
	KindAider          Kind = "aider"
	KindPi             Kind = "pi"        // 2026-10-16 (BL466) — pi.dev coding agent harness, interactive mode
	KindPiPrompt       Kind = "pi-prompt" // 2026-10-16 (BL466) — pi.dev, one-shot `pi --print` mode
	KindGoose          Kind = "goose"
	KindGemini         Kind = "gemini"
	KindShell          Kind = "shell"

	// v8.0 BL321 — new inference adapter kinds.
	KindGeminiAPI   Kind = "gemini-api"   // Google Generative Language v1beta
	KindOpenCodeAPI Kind = "opencode-api" // opencode HTTP inference API (OpenAI-compat)
)

// ClaudeCodeRowName is the canonical claude-code LLM row. The shared
// claude-code launcher is built exactly once, at daemon start, from this
// row's Binary (cmd/datawatch/main.go; empty = the "claude" default) and
// runs that one binary for every claude-code session — no matter which
// claude-code row created the session. A Binary on any other claude-code
// row is honored by no code path, so LLM.Validate refuses to save one.
const ClaudeCodeRowName = "claude-code"

// AllKinds is the set the operator can pick from + UI dropdowns.
//
// Order matters: inference-first (Council/agent-spawn use these),
// session-backends second (sessions use these). PWA renders this list
// as-is in the LLM Kind dropdown.
var AllKinds = []Kind{
	KindOllama, KindOpenWebUI, KindOpenCode, KindClaude,
	KindClaudeCode, KindOpenCodeACP, KindOpenCodePrompt,
	KindAider, KindPi, KindPiPrompt, KindGoose, KindGemini, KindShell,
	KindGeminiAPI, KindOpenCodeAPI,
}

// PlanTier names the operator's subscription/API spend tier for an LLM
// entry. It drives the capacity ledger's per-LLM inflight cap through
// EffectiveMaxInflight when MaxInflight is not set explicitly.
type PlanTier string

const (
	// PlanTier unset — zero value; kind-based conservative defaults apply.
	PlanTierUnset PlanTier = ""
	// PlanTierPro is the Pro subscription tier.
	PlanTierPro PlanTier = "pro"
	// PlanTierMax5x is the Max 5× usage tier.
	PlanTierMax5x PlanTier = "max_5x"
	// PlanTierMax20x is the Max 20× usage tier.
	PlanTierMax20x PlanTier = "max_20x"
	// PlanTierAPI is API billing (dollar budget is a later phase).
	PlanTierAPI PlanTier = "api"
)

// ValidPlanTier reports whether t is a known tier (or unset/empty).
func ValidPlanTier(t PlanTier) bool {
	switch t {
	case PlanTierUnset, PlanTierPro, PlanTierMax5x, PlanTierMax20x, PlanTierAPI:
		return true
	}
	return false
}

// VerificationMode selects how an LLM entry produces a verification
// verdict when it is used as a judge.
type VerificationMode string

const (
	// VerificationModeGenerate generates free text and parses the verdict.
	// It is the default, so existing setups are unchanged.
	VerificationModeGenerate VerificationMode = "generate"
	// VerificationModeClassify scores a closed label set instead of
	// generating text.
	VerificationModeClassify VerificationMode = "classify"
)

// ValidVerificationMode reports whether m is a known mode or empty (unset,
// which resolves to generate).
func ValidVerificationMode(m VerificationMode) bool {
	switch m {
	case "", VerificationModeGenerate, VerificationModeClassify:
		return true
	}
	return false
}

// EnabledModel pairs one ComputeNode with one model name.
// Node is empty for SaaS kinds (claude, gemini).
//
// The optional rate fields carry this model's own USD price per 1K tokens
// (input, output, cache read, cache write). They are provider-dependent and
// configuration only: an unset (nil) field falls back to the per-backend
// cost_rates entry — see config.ResolveModelCostRate.
type EnabledModel struct {
	Node           string   `yaml:"node,omitempty" json:"node,omitempty"`
	Model          string   `yaml:"model" json:"model"`
	InPerK         *float64 `yaml:"in_per_k,omitempty" json:"in_per_k,omitempty"`
	OutPerK        *float64 `yaml:"out_per_k,omitempty" json:"out_per_k,omitempty"`
	CacheReadPerK  *float64 `yaml:"cache_read_per_k,omitempty" json:"cache_read_per_k,omitempty"`
	CacheWritePerK *float64 `yaml:"cache_write_per_k,omitempty" json:"cache_write_per_k,omitempty"`
}

// LLM is one named LLM definition in the registry.
type LLM struct {
	Name  string `yaml:"name" json:"name"`
	Kind  Kind   `yaml:"kind" json:"kind"`
	Model string `yaml:"model,omitempty" json:"model,omitempty"`
	// ComputeNodes is the operator-ordered failover list of
	// ComputeNode names. Dispatcher walks left-to-right; first
	// reachable Node wins. Empty list means "default to whatever the
	// kind's adapter knows" (used by the v6.x cfg shim — see
	// MigrateLegacyConfig in main.go).
	ComputeNodes []string `yaml:"compute_nodes,omitempty" json:"compute_nodes,omitempty"`
	// Models is the per-node model list (alpha.37). Each element pairs a
	// ComputeNode name with a model name available on that node. For SaaS
	// kinds (claude, gemini) Node is empty. Replaces the single Model field.
	// Back-compat: on LoadSnapshot, if Models is nil and Model is non-empty,
	// it is expanded into Models using each ComputeNode.
	Models []EnabledModel `yaml:"models,omitempty" json:"models,omitempty"`
	// AutoAddModels — when true the model-refresh loop appends newly-discovered
	// models from the LLM's ComputeNodes automatically.
	AutoAddModels bool `yaml:"auto_add_models,omitempty" json:"auto_add_models,omitempty"`
	// APIKeyRef is for SaaS kinds (claude). May be a literal value
	// OR a `${secret:name}` reference resolved via the secrets store
	// at call time.
	APIKeyRef string `yaml:"api_key_ref,omitempty" json:"api_key_ref,omitempty"`
	// APIKeyRefPresent/APIKeyRefPrefix are populated only by Redacted()/
	// RedactedList(), never persisted or set from an inbound request body
	// (#179 — GET /api/llms and the llm_list/llm_get MCP tools must never
	// echo a literal API key in clear text; a "${secret:name}" reference
	// is just a name, not a secret, so it is left in APIKeyRef as-is).
	APIKeyRefPresent bool   `yaml:"-" json:"api_key_ref_present,omitempty"`
	APIKeyRefPrefix  string `yaml:"-" json:"api_key_ref_prefix,omitempty"`
	// TimeoutSeconds overrides the adapter default (300s for ollama
	// per v5.26.9 cold-model latency observation; 60s for claude).
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	// MaxInflight caps autonomous sessions in flight on this LLM across all
	// PRDs (0 = unlimited). Enforced by the capacity ledger.
	MaxInflight int `yaml:"max_inflight,omitempty" json:"max_inflight,omitempty"`
	// PlanTier (unset|pro|max_5x|max_20x|api) is the operator's spend tier
	// for this LLM entry. When MaxInflight is > 0 it is an explicit
	// override and wins; otherwise EffectiveMaxInflight derives the
	// ledger limit from the tier table (autonomous.
	// plan_tier_max_inflight). Unset falls back to conservative
	// kind-based defaults (see EffectiveMaxInflight).
	PlanTier PlanTier `yaml:"plan_tier,omitempty" json:"plan_tier,omitempty"`
	// BillingMode (api|allowance|local) says how this entry is paid for.
	// Empty resolves via config.ResolveBillingMode: the usage.billing
	// profile first, then the entry kind.
	BillingMode string `yaml:"billing_mode,omitempty" json:"billing_mode,omitempty"`
	// Budget is the optional dollar ceiling for this LLM entry over a rolling
	// or weekly window. Nil means no budget.
	Budget *BudgetWindow `yaml:"budget,omitempty" json:"budget,omitempty"`
	// Roles tags the workloads this entry serves (open set of strings,
	// e.g. "planning", "verification"). Normalised on Validate: trimmed,
	// lower-cased, de-duplicated, empties rejected.
	Roles []string `yaml:"roles,omitempty" json:"roles,omitempty"`
	// BillingGroup is an operator-set label grouping LLM entries that share
	// one cloud/billing account across federated peers. It is a label only:
	// the value is hashed with the per-peer-pair key before it leaves the
	// daemon, and a non-empty value is reconciled with the same operator
	// confirm step as a shared compute node. Empty means "no group".
	BillingGroup string   `yaml:"billing_group,omitempty" json:"billing_group,omitempty"`
	Tags         []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	// AutoTags are daemon-applied internal markers. v7.0.0-alpha.23
	// (Q7): PWA strips these from the user-visible tag list.
	AutoTags []string `yaml:"auto_tags,omitempty" json:"auto_tags,omitempty"`
	// CostPer1kTokens (USD) — for SaaS cost tracking. Ignored for
	// local kinds.
	CostPer1kTokensInput  float64 `yaml:"cost_per_1k_input,omitempty" json:"cost_per_1k_input,omitempty"`
	CostPer1kTokensOutput float64 `yaml:"cost_per_1k_output,omitempty" json:"cost_per_1k_output,omitempty"`

	CreatedAt   time.Time `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	UpdatedAt   time.Time `yaml:"updated_at,omitempty" json:"updated_at,omitempty"`
	AutoCreated bool      `yaml:"auto_created,omitempty" json:"auto_created,omitempty"`

	// Disabled is the inverse of an "enabled" toggle — when true, the
	// dispatcher refuses to route to this LLM. Operator-spec'd #247
	// 2026-05-09: PWA replaces the 🧪 Test row-button with a ⚪ on/off
	// toggle that pre-tests before flipping to enabled.
	//
	// Inverse semantics: zero value = enabled (omitempty stays clean
	// for back-compat; existing JSON/YAML without the field reads as
	// enabled, preserving v7-alpha behavior).
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`

	// Tombstoned marks an auto-created entry that the operator explicitly
	// deleted. Tombstoned entries are invisible to List/Get (treated as
	// ErrNotFound for all user-facing operations) but remain in the JSON
	// file so MigrateAllLegacyBackends skips re-creating them on restart.
	// Without this, deleting an auto-migrated LLM (aider, goose, gemini)
	// causes migration to recreate it from v6 cfg on every daemon start.
	Tombstoned bool `yaml:"tombstoned,omitempty" json:"tombstoned,omitempty"`

	// Session-backend fields. Only applicable when Kind is a session-backend
	// (claude-code, aider, goose, gemini, opencode, opencode-acp, opencode-prompt, shell).
	// Binary is honored only on the canonical ClaudeCodeRowName row for
	// claude-code (the launcher runs that one binary for every claude-code
	// session); on any other claude-code row it would launch nothing, so
	// Validate refuses to save it.
	Binary        string `yaml:"binary,omitempty" json:"binary,omitempty"`
	ConsoleCols   int    `yaml:"console_cols,omitempty" json:"console_cols,omitempty"`
	ConsoleRows   int    `yaml:"console_rows,omitempty" json:"console_rows,omitempty"`
	OutputMode    string `yaml:"output_mode,omitempty" json:"output_mode,omitempty"`
	InputMode     string `yaml:"input_mode,omitempty" json:"input_mode,omitempty"`
	AutoGitInit   bool   `yaml:"auto_git_init,omitempty" json:"auto_git_init,omitempty"`
	AutoGitCommit bool   `yaml:"auto_git_commit,omitempty" json:"auto_git_commit,omitempty"`

	// Claude-code-specific settings. Clean move from SessionConfig.
	// Only meaningful when Kind == KindClaudeCode.
	SkipPermissions      bool     `yaml:"skip_permissions,omitempty" json:"skip_permissions,omitempty"`
	ChannelEnabled       bool     `yaml:"channel_enabled,omitempty" json:"channel_enabled,omitempty"`
	AutoAcceptDisclaimer bool     `yaml:"auto_accept_disclaimer,omitempty" json:"auto_accept_disclaimer,omitempty"`
	PermissionMode       string   `yaml:"permission_mode,omitempty" json:"permission_mode,omitempty"`
	DefaultEffort        string   `yaml:"default_effort,omitempty" json:"default_effort,omitempty"`
	FallbackChain        []string `yaml:"fallback_chain,omitempty" json:"fallback_chain,omitempty"`

	// VerificationMode (classify|generate) selects how this entry judges
	// when used as a verifier. Empty means generate. Validated on Add,
	// Update and registry load.
	VerificationMode VerificationMode `yaml:"verification_mode,omitempty" json:"verification_mode,omitempty"`

	// FallthroughTarget marks this entry as an allowed fall-through target:
	// when autonomous.capacity_fallthrough is on and a worker's requested pool
	// is full, the daemon may admit the worker on this entry instead. Default
	// false, so no entry is a target until the operator marks it.
	FallthroughTarget bool `yaml:"fallthrough_target,omitempty" json:"fallthrough_target,omitempty"`

	// Uses lists the automated work this entry may be picked for: plan, task,
	// check, helper. Empty means the default for its kind (see DefaultUses). An
	// operator's own session start is not limited by it.
	Uses []string `yaml:"uses,omitempty" json:"uses,omitempty"`
}

// EffectiveVerificationMode returns the entry's verification mode, with an
// absent value resolved to VerificationModeGenerate.
func (l *LLM) EffectiveVerificationMode() VerificationMode {
	if l == nil || l.VerificationMode == "" {
		return VerificationModeGenerate
	}
	return l.VerificationMode
}

// Enabled is the operator-facing accessor — handy for templates and
// UI code that wants the positive form. Inverse of Disabled.
func (l *LLM) Enabled() bool { return !l.Disabled }

// ApplyModelMigration expands the legacy single Model field into
// Models[] when Models is empty and Model is set. Called by REST
// POST/PUT handlers so file-load and REST create/update behave the same.
func (l *LLM) ApplyModelMigration() {
	if len(l.Models) > 0 || l.Model == "" {
		return
	}
	if len(l.ComputeNodes) > 0 {
		for _, cn := range l.ComputeNodes {
			l.Models = append(l.Models, EnabledModel{Node: cn, Model: l.Model})
		}
	} else {
		l.Models = []EnabledModel{{Model: l.Model}}
	}
}

// RemoveModelPair drops matching pairs from body["models"] and clears body["model"]
// when it names the removed model and no kept pair uses it; the daemon would rebuild the list from it.
func RemoveModelPair(body map[string]any, model, node string) {
	models, _ := body["models"].([]any)
	kept := make([]any, 0, len(models))
	for _, m := range models {
		if pair, ok := m.(map[string]any); ok {
			if pair["model"] == model && (node == "" || pair["node"] == node) {
				continue
			}
		}
		kept = append(kept, m)
	}
	body["models"] = kept
	if len(kept) == len(models) {
		return
	}
	if single, _ := body["model"].(string); single != model {
		return
	}
	for _, m := range kept {
		if pair, _ := m.(map[string]any); pair["model"] == model {
			return
		}
	}
	body["model"] = ""
}

// kindInflightClass classifies an LLM kind for conservative default
// caps when neither MaxInflight nor PlanTier pins a value.
type kindInflightClass int

const (
	// localKinds run on operator-computed nodes; they stay uncapped on
	// the LLM pool (0 = unlimited) and are governed by the node: pools
	// and the hard two-engines-per-GPU-node limit instead.
	localKinds kindInflightClass = iota
	// apiKinds are dollar-metered (Anthropic / Google / OpenAI-compat
	// APIs). Unlimited here on purpose: the dollar budget is a later
	// phase; the operator still caps them via MaxInflight per LLM.
	apiKinds
	// subscriptionKinds (claude-code and the other non-local, non-API
	// session backends) are rate-limited by the operator's subscription
	// plan, so an unset tier gets a conservative cap of 1 in-flight.
	subscriptionKinds
)

// IsSubscriptionKind reports whether name is a subscription-plan session kind
// (claude-code, pi and the like): the kinds that get the conservative cap of
// one in-flight session when nothing else sets a limit. A name that is not a
// known kind is not one.
func IsSubscriptionKind(name string) bool {
	if !validKind(Kind(name)) {
		return false
	}
	return LLM{Kind: Kind(name)}.kindInflight() == subscriptionKinds
}

func (l LLM) kindInflight() kindInflightClass {
	switch l.Kind {
	case KindOllama, KindOpenWebUI, KindOpenCode:
		return localKinds
	case KindClaude, KindGemini, KindGeminiAPI, KindOpenCodeAPI:
		return apiKinds
	default:
		return subscriptionKinds
	}
}

// EffectiveMaxInflight returns the capacity-ledger inflight limit for
// l:
//
//  1. l.MaxInflight when > 0 — an explicit operator override always wins.
//  2. Otherwise the tier table (map tier -> int, from
//     autonomous.plan_tier_max_inflight) when l.PlanTier is set and
//     present in the table.
//  3. Otherwise a conservative kind default:
//     - subscription kinds (claude-code and the other non-local,
//     non-API kinds): 1 in-flight;
//     - local kinds (Ollama / OpenWebUI / opencode wrapping Ollama):
//     0 (unlimited) — they stay governed by the node: pools and the
//     hard two-engines-per-GPU-node limit in capacity_wiring;
//     - API kinds (dollar-metered): 0 (unlimited) — the dollar budget
//     is a later phase; MaxInflight per LLM is the operator's tool.
//
// The starting table pro=1, max_5x=2, max_20x=4, api=0 is operator
// policy, not a technical limit: it is overridable through
// autonomous.plan_tier_max_inflight in internal/config. A nil/missing
// table, or a tier absent from it, falls back to the kind default
// above. Pure function: no I/O, no globals — safe to call from tests
// and the syncPools loop.
func EffectiveMaxInflight(l LLM, table map[string]int) int {
	if l.MaxInflight > 0 {
		return l.MaxInflight
	}
	if l.PlanTier != PlanTierUnset {
		if v, ok := table[string(l.PlanTier)]; ok {
			return v
		}
	}
	switch l.kindInflight() {
	case localKinds, apiKinds:
		return 0
	}
	return 1
}

// InflightSource names the rule EffectiveMaxInflight applies for l, so a
// surface (REST, MCP, PWA capacity card) can show not just the effective
// limit but where it comes from. The three cases mirror
// EffectiveMaxInflight's precedence exactly:
//
//   - InflightSourceExplicit: l.MaxInflight > 0 (an explicit operator
//     override always wins);
//   - InflightSourcePlanTier: l.PlanTier is set and present in the
//     autonomous.plan_tier_max_inflight table;
//   - InflightSourceKind: the conservative kind default (subscription → 1,
//     local/API → unlimited).
type InflightSource string

const (
	InflightSourceExplicit InflightSource = "explicit"
	InflightSourcePlanTier InflightSource = "plan_tier"
	InflightSourceKind     InflightSource = "kind"
)

// InflightSourceOf reports which rule EffectiveMaxInflight applies for l.
// Always agrees with EffectiveMaxInflight: call both with the same table
// and the source explains the value.
func InflightSourceOf(l LLM, table map[string]int) InflightSource {
	if l.MaxInflight > 0 {
		return InflightSourceExplicit
	}
	if l.PlanTier != PlanTierUnset {
		if _, ok := table[string(l.PlanTier)]; ok {
			return InflightSourcePlanTier
		}
	}
	return InflightSourceKind
}

// Validate returns the first reason this LLM is malformed, or nil.
func (l *LLM) Validate() error {
	if l.MaxInflight < 0 {
		return fmt.Errorf("llm: max_inflight %d must be >= 0", l.MaxInflight)
	}
	if !ValidPlanTier(l.PlanTier) {
		return fmt.Errorf("llm: unknown plan_tier %q (allowed: %s, %s, %s, %s, or empty for unset)",
			string(l.PlanTier), PlanTierPro, PlanTierMax5x, PlanTierMax20x, PlanTierAPI)
	}
	if !ValidVerificationMode(l.VerificationMode) {
		return fmt.Errorf("llm: unknown verification_mode %q (allowed: %s, %s, or empty for %s)",
			string(l.VerificationMode), VerificationModeClassify, VerificationModeGenerate, VerificationModeGenerate)
	}
	if l.Budget != nil {
		if err := l.Budget.Validate(); err != nil {
			return fmt.Errorf("llm: %w", err)
		}
	}
	roles, err := NormalizeRoles(l.Roles)
	if err != nil {
		return fmt.Errorf("llm: %w", err)
	}
	l.Roles = roles
	uses, err := normalizeUses(l.Uses)
	if err != nil {
		return fmt.Errorf("llm: %w", err)
	}
	l.Uses = uses
	// BillingGroup: trim on save, then check shape. Empty stays valid and
	// means "no group".
	l.BillingGroup = strings.TrimSpace(l.BillingGroup)
	if utf8.RuneCountInString(l.BillingGroup) > 64 {
		return errors.New("llm: billing_group must be at most 64 characters")
	}
	for _, r := range l.BillingGroup {
		if unicode.IsControl(r) {
			return errors.New("llm: billing_group must not contain control characters")
		}
	}
	if strings.TrimSpace(l.Name) == "" {
		return errors.New("llm: name required")
	}
	if !validName(l.Name) {
		return fmt.Errorf("llm: invalid name %q (use [a-z0-9._-]+)", l.Name)
	}
	if l.Kind == "" {
		return errors.New("llm: kind required")
	}
	if !validKind(l.Kind) {
		return fmt.Errorf("llm: unknown kind %q (allowed: %v)", l.Kind, AllKinds)
	}
	// Ollama sessions are chat only: there is no terminal or log view to save.
	if l.Kind == KindOllama && (l.OutputMode == "terminal" || l.OutputMode == "log") {
		return fmt.Errorf("llm: ollama sessions are chat only; output_mode %q is not offered for ollama (leave it empty or set chat)", l.OutputMode)
	}
	// claude-code: the launcher is a shared backend built once at daemon
	// start with the canonical ClaudeCodeRowName row's binary (or the
	// "claude" default) and runs exactly that binary for every
	// claude-code session. A binary saved on any other claude-code row —
	// e.g. a "claude-lean" wrapper the operator expected new sessions to
	// start with — would be silently ignored. Refuse the dead config with
	// the reason instead of pretending it took effect.
	if l.Kind == KindClaudeCode {
		l.Binary = strings.TrimSpace(l.Binary)
		if l.Binary != "" && l.Name != ClaudeCodeRowName {
			return fmt.Errorf("llm %q: binary %q cannot be saved on a claude-code row other than the canonical %q row: the claude-code launcher is built at daemon start with the %q row's binary (or the \"claude\" default) and runs exactly that binary for every claude-code session, so row %q would silently ignore it. Save this row without a binary, or point the canonical %q row at the wrapper binary (takes effect on daemon restart)",
				l.Name, l.Binary, ClaudeCodeRowName, ClaudeCodeRowName, l.Name, ClaudeCodeRowName)
		}
	}
	if l.TimeoutSeconds < 0 {
		return fmt.Errorf("llm: timeout_seconds must be >= 0")
	}
	return nil
}

// Registry is the in-memory + on-disk store for LLM definitions.
type Registry struct {
	mu   sync.RWMutex
	llms map[string]*LLM
	// persistFn is called after every mutation; nil = no persistence
	// (test stores). Real registries set it to a JSON-write closure.
	persistFn func() error
	// onChange is called after a successful Add, Update or Delete, with no
	// registry lock held. It lets a consumer react to an edit at once instead
	// of waiting for its next poll.
	onChange atomic.Pointer[func()]
}

// NewRegistry returns an empty in-memory registry. Wire persistence
// via SetPersistFn (see NewRegistryFromFile for the JSON-backed form).
func NewRegistry() *Registry {
	return &Registry{llms: map[string]*LLM{}}
}

// SetPersistFn wires the after-mutate persistence callback.
func (r *Registry) SetPersistFn(fn func() error) { r.persistFn = fn }

// SetChangeFn registers fn to run after every successful Add, Update or
// Delete. fn runs on the caller's goroutine after the registry lock is
// released, so it may read the registry. nil clears it.
func (r *Registry) SetChangeFn(fn func()) {
	if fn == nil {
		r.onChange.Store(nil)
		return
	}
	r.onChange.Store(&fn)
}

// notifyChange runs the change callback when err is nil. Deferred ahead of the
// registry lock's Unlock so it runs once the lock is released.
func (r *Registry) notifyChange(err *error) {
	if *err != nil {
		return
	}
	if fn := r.onChange.Load(); fn != nil {
		(*fn)()
	}
}

// historicalAutoTags lists tag values the daemon has historically
// auto-applied to LLM entries. v7.0.0-alpha.23 Q7 — these move from
// Tags to AutoTags so the PWA stops showing them.
var historicalAutoTags = map[string]bool{
	"v7-cfg-migration": true,
}

// MigrateAutoTags is a one-time daemon-startup pass that moves
// historically auto-applied tags from Tags to AutoTags. Returns the
// count of LLMs touched. Idempotent.
func (r *Registry) MigrateAutoTags() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	touched := 0
	for _, l := range r.llms {
		var keep []string
		moved := false
		for _, t := range l.Tags {
			if historicalAutoTags[t] {
				if !containsTag(l.AutoTags, t) {
					l.AutoTags = append(l.AutoTags, t)
				}
				moved = true
				continue
			}
			keep = append(keep, t)
		}
		if moved {
			l.Tags = keep
			l.UpdatedAt = time.Now().UTC()
			touched++
		}
	}
	if touched > 0 && r.persistFn != nil {
		_ = r.persistFn()
	}
	return touched
}

// clone returns a copy of l that shares nothing with it. Callers edit what the
// registry hands them (a JSON decode writes into the lists and values it finds),
// and an edit that is refused must leave the stored entry as it was.
func (l *LLM) clone() *LLM {
	cp := *l
	cp.ComputeNodes = slices.Clone(l.ComputeNodes)
	cp.Roles = slices.Clone(l.Roles)
	cp.Tags = slices.Clone(l.Tags)
	cp.AutoTags = slices.Clone(l.AutoTags)
	cp.FallbackChain = slices.Clone(l.FallbackChain)
	cp.Uses = slices.Clone(l.Uses)
	cp.Models = slices.Clone(l.Models)
	for i := range cp.Models {
		m := &cp.Models[i]
		for _, rate := range []**float64{&m.InPerK, &m.OutPerK, &m.CacheReadPerK, &m.CacheWritePerK} {
			if *rate != nil {
				v := **rate
				*rate = &v
			}
		}
	}
	if l.Budget != nil {
		b := *l.Budget
		b.PeerWindow = slices.Clone(l.Budget.PeerWindow)
		cp.Budget = &b
	}
	return &cp
}

// secretRefPattern matches a whole-string "${secret:name}" reference.
var secretRefPattern = regexp.MustCompile(`^\$\{secret:[a-zA-Z0-9_.\-]+\}$`)

// Redacted returns a copy of l with a literal APIKeyRef cleared and
// APIKeyRefPresent/APIKeyRefPrefix populated instead (#179 — a literal
// API key must never appear in a GET/MCP-list response). A
// "${secret:name}" reference is left as-is since it names a secret, it
// doesn't contain one.
func (l *LLM) Redacted() *LLM {
	if l == nil {
		return nil
	}
	cp := *l
	if cp.APIKeyRef != "" && !secretRefPattern.MatchString(cp.APIKeyRef) {
		cp.APIKeyRefPresent = true
		cp.APIKeyRefPrefix = cp.APIKeyRef
		if len(cp.APIKeyRefPrefix) > 4 {
			cp.APIKeyRefPrefix = cp.APIKeyRefPrefix[:4]
		}
		cp.APIKeyRef = ""
	}
	return &cp
}

// RedactedList applies Redacted to every entry in a slice.
func RedactedList(llms []*LLM) []*LLM {
	out := make([]*LLM, len(llms))
	for i, l := range llms {
		out[i] = l.Redacted()
	}
	return out
}

func containsTag(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// List returns every non-tombstoned LLM, sorted by name.
func (r *Registry) List() []*LLM {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*LLM, 0, len(r.llms))
	for _, l := range r.llms {
		if l.Tombstoned {
			continue
		}
		out = append(out, l.clone())
	}
	sortLLMs(out)
	return out
}

// ResolveKind maps a named LLM to its adapter kind string.
// Returns ("", false) when the name is unknown or the entry is disabled.
// Satisfies the pipeline.KindResolver interface so the pipeline executor
// can route named LLMs to the correct adapter without importing this package.
func (r *Registry) ResolveKind(name string) (string, bool) {
	l, err := r.Get(name)
	if err != nil || l.Disabled {
		return "", false
	}
	return string(l.Kind), true
}

// Get returns a copy of the named LLM, or ErrNotFound.
// Tombstoned entries (operator-deleted auto-created entries) are treated
// as absent for all user-facing operations.
func (r *Registry) Get(name string) (*LLM, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	l, ok := r.llms[name]
	if !ok || l.Tombstoned {
		return nil, ErrNotFound
	}
	return l.clone(), nil
}

// Exists reports whether name is tracked in the registry, including
// tombstoned (operator-deleted) entries. Used by migration to avoid
// re-creating entries the operator explicitly removed.
func (r *Registry) Exists(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.llms[name]
	return ok
}

// Add registers a new LLM. Returns ErrConflict if name exists.
func (r *Registry) Add(l *LLM) (err error) {
	if err := l.Validate(); err != nil {
		return err
	}
	defer r.notifyChange(&err)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.llms[l.Name]; exists {
		return ErrConflict
	}
	now := time.Now().UTC()
	if l.CreatedAt.IsZero() {
		l.CreatedAt = now
	}
	l.UpdatedAt = now
	cp := *l
	r.llms[l.Name] = &cp
	return r.persistLocked()
}

// Update replaces the named LLM. Returns ErrNotFound if absent.
func (r *Registry) Update(l *LLM) (err error) {
	if err := l.Validate(); err != nil {
		return err
	}
	defer r.notifyChange(&err)
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.llms[l.Name]
	if !ok {
		return ErrNotFound
	}
	if old.CreatedAt.IsZero() {
		old.CreatedAt = time.Now().UTC()
	}
	l.CreatedAt = old.CreatedAt
	l.UpdatedAt = time.Now().UTC()
	cp := *l
	r.llms[l.Name] = &cp
	return r.persistLocked()
}

// Delete removes the named LLM. Returns ErrNotFound if absent.
// Auto-created entries are tombstoned (soft-deleted) instead of
// hard-deleted so that MigrateAllLegacyBackends skips re-creating
// them on the next daemon restart.
func (r *Registry) Delete(name string) (err error) {
	defer r.notifyChange(&err)
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.llms[name]
	if !ok || l.Tombstoned {
		return ErrNotFound
	}
	if l.AutoCreated {
		l.Tombstoned = true
		l.Disabled = true
		l.UpdatedAt = time.Now().UTC()
		return r.persistLocked()
	}
	delete(r.llms, name)
	return r.persistLocked()
}

// Snapshot returns the raw map for serialization (caller must not
// mutate). Used by the JSON-backed persist closure. Caller-locking
// variant: snapshotLocked is called from inside Add/Update/Delete
// which already hold the write lock; Snapshot is the public lock-
// acquiring version.
func (r *Registry) Snapshot() []*LLM {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.snapshotLocked()
}

func (r *Registry) snapshotLocked() []*LLM {
	out := make([]*LLM, 0, len(r.llms))
	for _, l := range r.llms {
		cp := *l
		out = append(out, &cp)
	}
	sortLLMs(out)
	return out
}

// LoadSnapshot replaces the registry contents wholesale. Used at
// startup by the JSON loader.
func (r *Registry) LoadSnapshot(snap []LLM) {
	var none error
	defer r.notifyChange(&none)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.llms = make(map[string]*LLM, len(snap))
	for i := range snap {
		l := snap[i]
		// Back-compat alpha.37: expand legacy single-model field into Models[].
		if l.Models == nil && l.Model != "" {
			if len(l.ComputeNodes) > 0 {
				for _, cn := range l.ComputeNodes {
					l.Models = append(l.Models, EnabledModel{Node: cn, Model: l.Model})
				}
			} else {
				l.Models = []EnabledModel{{Model: l.Model}}
			}
		}
		r.llms[l.Name] = &l
	}
}

func (r *Registry) persistLocked() error {
	if r.persistFn == nil {
		return nil
	}
	return r.persistFn()
}

// ErrNotFound is returned by Get / Update / Delete when name unknown.
var ErrNotFound = errors.New("llm not found")

// ErrConflict is returned by Add when name already exists.
var ErrConflict = errors.New("llm already exists")

// ErrNoBackend is returned by Dispatcher.Call when no ComputeNode in
// the LLM's failover list is reachable / allows the consumer.
var ErrNoBackend = errors.New("no reachable ComputeNode for this LLM")

func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z',
			r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func validKind(k Kind) bool {
	for _, x := range AllKinds {
		if x == k {
			return true
		}
	}
	return false
}

func sortLLMs(out []*LLM) {
	// Inline insertion sort — stable, tiny n.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].Name > out[j].Name; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
}
