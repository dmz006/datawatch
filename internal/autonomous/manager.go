// BL24 — central coordinator. Wires the store, decomposer, and the
// background loop. Mirrors nightwire/autonomous/manager.py shape.

package autonomous

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/pause"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/autonomous/scan"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/inboundq"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/metrics"
	"github.com/dmz006/datawatch/internal/pipeline"
	"github.com/dmz006/datawatch/internal/resources"
	"github.com/dmz006/datawatch/internal/sessionfacts"
	"github.com/dmz006/datawatch/internal/supervisorloop"
	"github.com/dmz006/datawatch/internal/workarea"
)

// maxDecisionsPerPRD (BL291, v5.5.0) — cap on PRD.Decisions to prevent
// unbounded growth on long-lived PRDs. The autonomous loop appends a
// row on every decompose / approve / run / verify / edit / set_llm /
// set_task_llm action; without a cap a PRD that's been re-decomposed +
// re-run hundreds of times grows to multi-MB JSONL rows that bloat
// every Store.SavePRD write. Trim keeps the most recent N entries.
const maxDecisionsPerPRD = 200

// trimDecisions returns ds capped at maxDecisionsPerPRD entries (most
// recent kept). Caller passes the slice after appending; safe on nil
// or empty.
func trimDecisions(ds []Decision) []Decision {
	if len(ds) <= maxDecisionsPerPRD {
		return ds
	}
	return ds[len(ds)-maxDecisionsPerPRD:]
}

// ShippedBackfillOnce runs one shipped-state backfill pass synchronously
// (the REST, MCP, comm and CLI surfaces share this entry point): it walks
// the base repository's main branch for merge commits naming automaton
// branches and records shipped state with source backfill. DryRun scans
// and computes the report without writing any shipped record.
func (m *Manager) ShippedBackfillOnce(dryRun bool) (any, error) {
	report, err := m.BackfillShipped(context.Background(), ShippedBackfillOpts{DryRun: dryRun})
	if err != nil {
		return nil, err
	}
	return report, nil
}

// StartShippedBackfill serves the autonomous.shipped.backfill_on_start
// config (default off): when enabled it runs one shipped-state backfill
// pass in a goroutine after the stores have loaded. It never blocks
// startup and never fails it — the pass is logged (report, or the error
// when the base repository is missing or unreadable) and the daemon
// carries on regardless.
func (m *Manager) StartShippedBackfill(enabled bool) {
	if !enabled {
		return
	}
	go func() {
		report, err := m.BackfillShipped(context.Background(), ShippedBackfillOpts{})
		if err != nil {
			log.Printf("[autonomous] shipped.backfill_on_start: %v (daemon startup unaffected)", err)
			return
		}
		b, _ := json.Marshal(report)
		log.Printf("[autonomous] shipped.backfill_on_start: report %s", b)
	}()
}

// markGateInvalid records an unusable quality-gate baseline on the PRD:
// status + plain reason, a decision-log entry, and a store save so it
// survives a restart. It never fails, blocks, or retries anything — a gate
// we cannot trust warns only.
func (m *Manager) markGateInvalid(prdID string, prd *PRD, reason string) {
	m.store.WithLock(func() {
		prd.QualityGateStatus = "invalid"
		prd.QualityGateInvalidReason = reason
		prd.Decisions = trimDecisions(append(prd.Decisions, Decision{
			At:    time.Now(),
			Kind:  "quality_gate_invalid",
			Actor: "autonomous",
			Note:  reason,
		}))
		prd.UpdatedAt = time.Now()
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] %s markGateInvalid: save: %v", prdID, err)
	}
}

// checkGateBaseline runs the gate's test command once as a baseline in dir
// and classifies the result:
//
//	("", "")       — nothing to check (gates off / no command) or dir is empty
//	("valid", "")  — the command completed and produced a usable baseline
//	("invalid", r) — unusable; r is the plain-language reason
//
// It does not mutate the PRD; callers record the verdict.
func (m *Manager) checkGateBaseline(dir string, cfg pipeline.QualityGateConfig) (string, string) {
	if !cfg.Enabled || strings.TrimSpace(cfg.TestCommand) == "" {
		return "", ""
	}
	if strings.TrimSpace(dir) == "" {
		return "", ""
	}
	r := runQualityGateTests(cfg.TestCommand, dir, cfg.EffectiveTimeout(), m.allowedProjectRoots())
	if valid, reason := pipeline.ClassifyBaseline(r); !valid {
		return "invalid", reason
	}
	return "valid", ""
}

// Config is the operator-tunable knobs for the autonomous system.
// Mirrors session.* config fields per the no-hard-coded-config rule.
// JSON tags use snake_case so REST + YAML payloads can be applied
// directly via SetConfig.
type Config struct {
	Enabled             bool `json:"enabled"`
	PollIntervalSeconds int  `json:"poll_interval_seconds,omitempty"`
	// BranchRefreshEnabled and BranchRefreshBehindLimit mirror
	// autonomous.branch_refresh_enabled / branch_refresh_behind_limit
	// (branch_refresh.go). A zero limit reads as 5.
	BranchRefreshEnabled     bool `json:"branch_refresh_enabled,omitempty"`
	BranchRefreshBehindLimit int  `json:"branch_refresh_behind_limit,omitempty"`
	// ModelPullConsent is the operator's model-pull consent
	// (autonomous.model_pull_consent): the models the Automation setup
	// needs, each with a pull allow flag, plus the publisher allow-list.
	// The gate (ModelPullConsentCheck) refuses any pull without a matching
	// allow entry; see internal/config's ModelPullConsent for the shape.
	// Unset (the zero value) allows nothing.
	ModelPullConsent config.ModelPullConsent `json:"model_pull_consent"`
	// MaxParallelTasks is deprecated and has no effect: no executor code
	// reads it. Kept for one release so old configs still load; use
	// MaxConcurrentTasks.
	MaxParallelTasks int `json:"max_parallel_tasks,omitempty"`
	// BL304: renamed from DecompositionBackend; JSON key updated to planning_backend.
	// Old key "decomposition_backend" still accepted via SetConfig migration.
	PlanningBackend string `json:"planning_backend,omitempty"`
	// PlanningRouting is the autonomous.planning_routing block: routes the
	// decompose call to a rule-chosen planner and ladder. Off by default.
	PlanningRouting config.PlanningRoutingConfig `json:"planning_routing,omitempty"`
	// TaskRouting is the autonomous.task_routing block: the task-type
	// routing table and its profiles. Off by default.
	TaskRouting         config.TaskRoutingConfig `json:"task_routing,omitempty"`
	VerificationBackend string                   `json:"verification_backend,omitempty"`
	// ExecutionBackend is the fallback backend used when a task and its
	// parent PRD both have an empty Backend field. Empty string means
	// fall through to the global session.llm_backend default.
	ExecutionBackend string `json:"execution_backend,omitempty"`
	// FirstAttempt maps a task kind (implementation, docs, note, final_gate)
	// to the backend and model its first attempt runs on. An absent entry
	// keeps the normally resolved worker. Mirrors autonomous.first_attempt.
	FirstAttempt map[string]config.FirstAttemptChoice `json:"first_attempt,omitempty"`
	// FirstAttemptEscalateAfterFailures is how many failed attempts of a
	// task move its next attempt off the first-attempt pair. Mirrors
	// autonomous.first_attempt_escalate_after_failures. 0 and 1 both mean
	// the first failure escalates (see firstAttemptEscalated).
	FirstAttemptEscalateAfterFailures int `json:"first_attempt_escalate_after_failures,omitempty"`
	// RetryResumeMaxContextTokens mirrors autonomous.retry_resume_max_context_tokens.
	// A retry after a verifier failure resumes the previous session only while
	// its context is at or under this limit. 0 means every retry starts fresh.
	RetryResumeMaxContextTokens int `json:"retry_resume_max_context_tokens"`
	// BL304: renamed from DecompositionEffort; JSON key updated to planning_effort.
	PlanningEffort     string `json:"planning_effort,omitempty"`
	VerificationEffort string `json:"verification_effort,omitempty"`
	// v5.26.16 — operator-pinned model overrides paired with the
	// backend fields above. Empty = backend default.
	// BL304: renamed from DecompositionModel; JSON key updated to planning_model.
	PlanningModel string `json:"planning_model,omitempty"`
	// PlanningTimeoutSeconds overrides the effort-scaled LLM call timeout
	// used during PRD decomposition (default: 120s quick/low, 300s normal,
	// 900s high/max). Set to 0 to use the effort-scaled defaults.
	// Exposed as autonomous.planning_timeout_seconds in config.
	PlanningTimeoutSeconds int `json:"planning_timeout_seconds,omitempty"`
	// PlanCoverageCheck sets how decomposition treats plan-requirement
	// coverage failures: "off" | "warn" | "block". Empty normalizes to
	// "block" (see config.NormalizePlanCoverageCheck / Manager
	// .EffectivePlanCoverage).
	// No `omitempty`, deliberately: the same round-trip gotcha as
	// config.AutonomousConfig.PlanCoverageCheck — an operator's explicit
	// "off" must survive the manager Config → config.AutonomousConfig
	// json round-trip in handleAutonomousConfig (internal/server/autonomous.go).
	PlanCoverageCheck string `json:"plan_coverage_check"`
	// PlanCoverageMinRatio is the minimum covered-requirement ratio a
	// plan must meet; zero/negative normalizes to 1.0 (full coverage) and
	// >1 clamps to 1.0 (see config.NormalizePlanCoverageRatio). No
	// omitempty for the same round-trip reason as PlanCoverageCheck.
	PlanCoverageMinRatio float64 `json:"plan_coverage_min_ratio"`
	// PlanCoverageSuppressCreatedFiles controls whether the plan-coverage
	// check suppresses "file named in the plan but missing from the
	// tree" findings for files an earlier task or this one itself plans
	// to create. A nil pointer resolves to on (true). No omitempty,
	// same round-trip reason as PlanCoverageCheck: an operator's explicit
	// false must survive the manager Config → config.AutonomousConfig
	// json round-trip in handleAutonomousConfig (internal/server/
	// autonomous.go).
	PlanCoverageSuppressCreatedFiles *bool `json:"plan_coverage_suppress_created_files"`
	// PlanCoverageScopedRequirements controls whether requirement
	// extraction is limited to the sections named by
	// PlanCoverageRequirementSections instead of scanning the whole spec.
	// A nil pointer resolves to on (true); no omitempty for the same
	// round-trip reason as PlanCoverageCheck.
	PlanCoverageScopedRequirements *bool `json:"plan_coverage_scoped_requirements"`
	// PlanCoverageRequirementSections is the comma-separated list of spec
	// section headings whose sentences count as requirements when
	// PlanCoverageScopedRequirements is on. Empty (unset) resolves to
	// "scope,constraints" (config.DefaultPlanCoverageRequirementSections);
	// entries are trimmed, lowercased and deduplicated in
	// config.EffectivePlanCoverageFilters.
	PlanCoverageRequirementSections string `json:"plan_coverage_requirement_sections"`
	// PlanCoverageMinRequirementChars is the shortest sentence length, in
	// characters, counted as a requirement. Zero or negative (unset) reads
	// as the default of 30 (config.DefaultPlanCoverageMinRequirementChars)
	// via config.EffectivePlanCoverageFilters.
	PlanCoverageMinRequirementChars int `json:"plan_coverage_min_requirement_chars"`
	// UsageBackoff and BackoffMaxWaitMinutes mirror the per-backend usage
	// back-off knobs (autonomous.usage_backoff, autonomous.backoff_max_wait_minutes)
	// so both autonomous config surfaces agree and handleAutonomousConfig's
	// round-trip into config.AutonomousConfig keeps them. The registry
	// itself is consulted through SetBackoff. omitempty, deliberately: an
	// unset mirror must not overwrite the value held in config.Config.
	UsageBackoff          string `json:"usage_backoff,omitempty"`
	BackoffMaxWaitMinutes int    `json:"backoff_max_wait_minutes,omitempty"`
	// BackoffReserveForReview and BackoffReserveTokensPerHour mirror the
	// review-reserve knobs (autonomous.backoff_reserve_for_review,
	// autonomous.backoff_reserve_tokens_per_hour) so both autonomous config
	// surfaces agree and handleAutonomousConfig's round-trip into
	// config.AutonomousConfig keeps them. The gate itself reads config.Config
	// through the daemon's wiring (cmd/datawatch/capacity_backoff_reserve.go).
	// The pointer field exists so an explicit 0 (no slot reserve) survives
	// the unset-defaults path; omitempty, deliberately, like the pair above.
	BackoffReserveForReview     *int  `json:"backoff_reserve_for_review,omitempty"`
	BackoffReserveTokensPerHour int64 `json:"backoff_reserve_tokens_per_hour,omitempty"`
	// PlanTierMaxInflight mirrors the tier -> max-inflight table
	// (autonomous.plan_tier_max_inflight) so the two autonomous config
	// surfaces (/api/config and /api/autonomous/config) agree. The manager
	// itself does not consume it: the daemon's capacity wiring
	// (cmd/datawatch/capacity_wiring.go) reads it from config.Config and
	// feeds EffectiveMaxInflight. The field exists so
	// handleAutonomousConfig's live round-trip (internal/server/
	// autonomous.go) does not drop the key — same role as
	// VerificationTimeoutSeconds. omitempty, deliberately: a nil table on
	// this mirror side must not marshal as null and clobber the table the
	// daemon holds in config.Config during that same round-trip.
	PlanTierMaxInflight map[string]int `json:"plan_tier_max_inflight,omitempty"`
	// VerificationTimeoutSeconds is the sibling of PlanningTimeoutSeconds.
	// Exposed as autonomous.verification_timeout_seconds in config. The
	// manager itself does not consume it: the daemon's verifier/guardrail
	// wiring in cmd/datawatch/main.go reads it from config.Config. The field
	// exists so the live manager config round-trip carried by
	// handleAutonomousConfig does not drop the key, the way the
	// VerificationBackends omitempty bug described in the config.go comment
	// dropped its value.
	VerificationTimeoutSeconds int `json:"verification_timeout_seconds,omitempty"`
	// JudgePolicy and JudgeTimeoutSeconds mirror autonomous.judge_policy and
	// autonomous.judge_timeout_seconds in config (see config.AutonomousConfig).
	// No omitempty on either, for the same round-trip reason as
	// VerificationBackends: handleAutonomousConfig marshals this struct and
	// unmarshals the result onto config.AutonomousConfig before persisting.
	JudgePolicy         []string `json:"judge_policy"`
	JudgeTimeoutSeconds int      `json:"judge_timeout_seconds"`
	// JudgeSizeThresholdLines mirrors autonomous.judge_size_threshold_lines in
	// config. No omitempty and no normalization: 0 means the size rule is off
	// and must round-trip as 0.
	JudgeSizeThresholdLines int `json:"judge_size_threshold_lines"`
	// JudgeTimeoutPerThousandLinesSeconds mirrors
	// autonomous.judge_timeout_per_thousand_lines_seconds. No omitempty: an
	// explicit 0 (add nothing) must round-trip as 0.
	JudgeTimeoutPerThousandLinesSeconds int `json:"judge_timeout_per_thousand_lines_seconds"`
	// ScriptGateTimeoutSeconds and ProjectGateCommand mirror
	// autonomous.script_gate_timeout_seconds and autonomous.project_gate_command
	// in config. No omitempty on the timeout: an explicit 0 (no cap) must
	// round-trip as 0.
	ScriptGateTimeoutSeconds int    `json:"script_gate_timeout_seconds"`
	ProjectGateCommand       string `json:"project_gate_command,omitempty"`
	// GateDrainMinutes mirrors autonomous.gate_drain_minutes in config: the
	// minutes a graceful restart waits for running final gates. No omitempty:
	// an explicit 0 (do not wait) must round-trip as 0.
	GateDrainMinutes int `json:"gate_drain_minutes"`
	// JudgeStrongBackend mirrors autonomous.judge_strong_backend in config:
	// the strong judge backend a large diff is routed to first, empty = the
	// last entry of judge_policy (see config.JudgeSizeStrongFirst). No
	// omitempty, same round-trip reason as JudgeSizeThresholdLines.
	JudgeStrongBackend string `json:"judge_strong_backend"`
	// JudgeVerdictCacheEnabled mirrors autonomous.judge_verdict_cache_enabled
	// in config. A nil (unset) pointer means enabled — the normalizer
	// config.NormalizeJudgeVerdictCacheEnabled is the single source of the
	// default. The daemon can also override the live value at runtime via
	// SetJudgeVerdictCacheEnabled.
	JudgeVerdictCacheEnabled *bool `json:"judge_verdict_cache_enabled,omitempty"`
	// DecomposeLint mirrors autonomous.decompose_lint
	// (config.DecomposeLintConfig: mode, retry budget, operator rules)
	// consumed by the decompose-time lint hook (decompose_lint_hook.go).
	// No omitempty, for the same round-trip reason as the PlanCoverage
	// fields: an operator's explicit "off" mode must survive the manager
	// Config → config.AutonomousConfig json round-trip in
	// handleAutonomousConfig (internal/server/autonomous.go).
	DecomposeLint config.DecomposeLintConfig `json:"decompose_lint"`
	// TaskTemplates mirrors autonomous.task_templates
	// (config.TaskTemplatesConfig); the decompose-lint hook applies the
	// templates a plan starts from before its first lint pass (see
	// decompose_lint_hook.go). No omitempty, same round-trip reason: an
	// operator's explicit enabled=false must survive the round-trip.
	TaskTemplates config.TaskTemplatesConfig `json:"task_templates"`
	// DecomposeGuidance mirrors autonomous.decompose_guidance — literal
	// guidance text or a file path the decompose prompt loads (see
	// decompose_guidance.go). No omitempty, same round-trip reason.
	DecomposeGuidance string `json:"decompose_guidance"`
	// PlanningRestartPolicy mirrors autonomous.planning_restart_policy
	// (reattach, restart or draft). Boot-resume reads it through the live
	// Config to decide what a planning Automaton does after a restart (see
	// bootResumePlanning in api.go). Empty means reattach.
	PlanningRestartPolicy string `json:"planning_restart_policy,omitempty"`
	// SessionIdleTimeoutSeconds mirrors autonomous.session_idle_timeout_seconds
	// in config. The manager does not consume it: the daemon's autonomous
	// worker/verifier wait loops in cmd/datawatch/main.go and
	// cmd/datawatch/session_judgment.go read it from config.Config. The field
	// exists so the handleAutonomousConfig live round-trip
	// (internal/server/autonomous.go) does not drop the key.
	SessionIdleTimeoutSeconds int `json:"session_idle_timeout_seconds,omitempty"`
	// DescendantStallSeconds mirrors autonomous.descendant_stall_seconds in
	// config. The Manager does not consume it: the daemon's pi-prompt worker
	// wait loop reads it through the live config.Config (main.go, next to the
	// idleTimeout / staleThreshold reads). The field exists so the
	// handleAutonomousConfig live round-trip (internal/server/autonomous.go)
	// carries the key instead of dropping it, like every mirrored field in
	// this struct, and runtime changes to it apply without a daemon restart.
	DescendantStallSeconds int `json:"descendant_stall_seconds,omitempty"`
	// VerifierInfraEscalationThreshold and FallbackVerificationBackend mirror
	// the autonomous.* keys of the same names in config; the daemon reads them
	// from config.Config. They exist so the live config round-trip keeps them.
	VerifierInfraEscalationThreshold int `json:"verifier_infra_escalation_threshold,omitempty"`
	// VerificationRecordScores mirrors autonomous.verification_record_scores:
	// keep the classify-mode score vector and route on the verification result.
	// Unset means true (see RecordScoresEnabled).
	VerificationRecordScores *bool `json:"verification_record_scores,omitempty"`
	// ScopeBreadthEnabled mirrors autonomous.scope_breadth_enabled (default off).
	ScopeBreadthEnabled         bool   `json:"scope_breadth_enabled,omitempty"`
	FallbackVerificationBackend string `json:"fallback_verification_backend,omitempty"`
	// VerifierNoProgressTimeoutSeconds mirrors
	// autonomous.verifier_no_progress_timeout_seconds in config; like
	// SessionIdleTimeoutSeconds it is read from config.Config by the daemon
	// and exists here so the live config round-trip does not drop the key.
	VerifierNoProgressTimeoutSeconds int `json:"verifier_no_progress_timeout_seconds,omitempty"`
	// WorkerIdleNudgeSeconds and WorkerIdleNudgeStallSeconds mirror
	// autonomous.worker_idle_nudge_seconds and
	// autonomous.worker_idle_nudge_stall_seconds in config. The manager does
	// not consume them: the worker wait loop in cmd/datawatch/main.go reads
	// them from the live Config() snapshot. Fields exist so the live
	// round-trip does not drop the keys. 0 or unset means the defaults
	// (config.NormalizeWorkerIdleNudgeSeconds /
	// config.NormalizeWorkerIdleNudgeStallSeconds).
	WorkerIdleNudgeSeconds      int `json:"worker_idle_nudge_seconds,omitempty"`
	WorkerIdleNudgeStallSeconds int `json:"worker_idle_nudge_stall_seconds,omitempty"`
	// SessionStartConfirmSeconds mirrors autonomous.session_start_confirm_seconds
	// in config. The manager does not consume it: the daemon's autonomous
	// worker start-confirmation loop reads it from config.Config. The
	// field exists so the handleAutonomousConfig live round-trip
	// (internal/server/autonomous.go) does not drop the key.
	SessionStartConfirmSeconds int `json:"session_start_confirm_seconds,omitempty"`
	// OrphanGraceSeconds mirrors autonomous.orphan_grace_seconds: how long a
	// live task worker session may stay unbound to any non-terminal task
	// before the orphan sweep ends it. 0 or unset => 300
	// (config.NormalizeOrphanGraceSeconds).
	OrphanGraceSeconds int `json:"orphan_grace_seconds,omitempty"`
	// DuplicateSessionKeep mirrors autonomous.duplicate_session_keep: "older"
	// (default) or "newer" — which live session survives when two match one
	// task (config.NormalizeDuplicateSessionKeep).
	DuplicateSessionKeep string `json:"duplicate_session_keep,omitempty"`
	// RestartPolicy, RestartQuietTimeoutSeconds and RestartOnTimeout mirror
	// autonomous.restart_policy, .restart_quiet_timeout_seconds and
	// .restart_on_timeout (config.NormalizeRestartPolicy and friends). The
	// restart entry point reads them from config.Config; the fields exist so
	// the live config round-trip does not drop the keys.
	RestartPolicy              string `json:"restart_policy,omitempty"`
	RestartQuietTimeoutSeconds int    `json:"restart_quiet_timeout_seconds,omitempty"`
	RestartOnTimeout           string `json:"restart_on_timeout,omitempty"`
	VerificationModel          string `json:"verification_model,omitempty"`
	// GuardrailModel (v9.10.18) — pinned model for guardrail judge
	// sessions (rules-review, ci-watch, per-task/per-story guardrails,
	// rejudge). Tier 3 of ResolveGuardrailModel (guardrail_model.go):
	// PRD guardrail_model → task guardrail_model → GuardrailModel →
	// VerificationModel → PlanningModel. Empty = the tier falls through;
	// if no tier resolves a model the guardrail backend can serve, the
	// guardrail records a loud, non-retried infra-category block
	// (ErrNoGuardrailModel / NoGuardrailModelVerdict) instead of
	// launching a judge on the backend's built-in default model.
	GuardrailModel string `json:"guardrail_model,omitempty"`
	// LoopDetectTurns mirrors autonomous.loop_detect_turns in config.
	// *int: nil = unset → default 3 (config.DefaultLoopDetectTurns);
	// 0 = detector OFF; n>0 = window. The manager does not consume it:
	// cmd/datawatch's worker wait loop reads it from config.Config (see
	// LoopDetectTurnsEffective there); the field exists so the
	// handleAutonomousConfig live round-trip
	// (internal/server/autonomous.go) does not drop the key.
	LoopDetectTurns *int `json:"loop_detect_turns,omitempty"`
	// UnlandedAlertEnabled and UnlandedAlertThreshold mirror
	// autonomous.unlanded_alert_enabled / unlanded_alert_threshold: the daily
	// pending-branch alert (unlanded_alert.go). nil reads the defaults (on,
	// threshold 3) through config.UnlandedAlertEnabledEffective /
	// config.UnlandedAlertThresholdEffective; the check reads this Config on
	// every tick, so a runtime config set applies without a restart.
	UnlandedAlertEnabled   *bool `json:"unlanded_alert_enabled,omitempty"`
	UnlandedAlertThreshold *int  `json:"unlanded_alert_threshold,omitempty"`
	// VerificationBackends (v8.36.9) — see config.AutonomousConfig's doc
	// comment. Ordered list of LLM registry names to load-balance
	// verifier/guardrail capacity across; empty = single-backend
	// behavior via VerificationBackend/PRD backend/"ollama" fallback.
	//
	// B124 follow-up — no `omitempty`, deliberately: see
	// config.AutonomousConfig.VerificationBackends's doc comment.
	// internal/server/autonomous.go's handleAutonomousConfig marshals
	// THIS struct and unmarshals the result onto config.AutonomousConfig
	// before persisting — omitempty here would elide an explicit clear
	// from that marshal, silently reverting it on the next load.
	VerificationBackends []string `json:"verification_backends"`
	// VerifierPolicy mirrors autonomous.verifier_policy in config. The live
	// verifier selection reads it from the Config() snapshot. No omitempty,
	// same round-trip reason as VerificationBackends.
	VerifierPolicy config.VerifierPolicyConfig `json:"verifier_policy"`
	// HostLoadAlert mirrors autonomous.host_load_alert in config: the host
	// load check's mode, multiple and minutes. The check reads it from the
	// Config() snapshot on every tick. No omitempty, same round-trip reason as
	// VerifierPolicy.
	HostLoadAlert config.HostLoadAlertConfig `json:"host_load_alert"`
	// TaskOverrideStatuses (v9.5.5) — PRD statuses that accept task-level and
	// story-level LLM overrides. Empty = default; see config.AutonomousConfig's doc comment.
	// No omitempty, same round-trip reason as VerificationBackends.
	TaskOverrideStatuses []string `json:"task_override_statuses"`
	// OverrideQueuedTasks mirrors autonomous.override_queued_tasks: nil =
	// unset and reads as true (see EffectiveOverrideQueuedTasks); explicit
	// false restores the pre-change refusal at locked statuses. No omitempty,
	// same marshal/unmarshal round-trip reason as VerificationBackends above.
	OverrideQueuedTasks *bool `json:"override_queued_tasks"`
	StaleTaskSeconds    int   `json:"stale_task_seconds,omitempty"`
	// StuckRunningSeconds mirrors autonomous.stuck_running_seconds: how long a
	// PRD may sit in running with every task terminal, no live session and no
	// live executor before the stuck-running watchdog re-fires its rollup once,
	// then blocks it. 0 or unset => 900 (config.NormalizeStuckRunningSeconds).
	StuckRunningSeconds int `json:"stuck_running_seconds,omitempty"`
	// AutoFixRetries — the content auto-fix retries per Automaton (0 turns
	// content auto-fix off). Each retry is one corrective task created from
	// the completion review's findings; the retry budget is consumed only
	// after that task exists. When the retries are spent (or auto-fix is
	// off) and the completion review still blocks, the Automaton is set to
	// needs_review with the findings attached — not blocked, not running —
	// so the operator or supervisor adds a corrective task with the normal
	// add-task call and approves it. The total retry ceiling
	// (RetryCeilingTotal) also applies on top of this budget.
	AutoFixRetries int `json:"auto_fix_retries,omitempty"`

	// TaskMaxAttemptSeconds and TaskNoProgressSeconds mirror the
	// autonomous.task_max_attempt_seconds / task_no_progress_seconds config
	// keys; 0 means off.
	TaskMaxAttemptSeconds int `json:"task_max_attempt_seconds,omitempty"`
	TaskNoProgressSeconds int `json:"task_no_progress_seconds,omitempty"`

	// BL410 Phase 1 — per-category retry budgets (daemon-wide default;
	// PRD.RetryPolicy > named RetryProfile > this). Keys: "infra",
	// "content", "scope", "policy" (see FailureReason's doc comment for
	// the taxonomy). "content"/"policy" fall back to AutoFixRetries
	// above when absent from this map — the backward-compat anchor, so
	// a PRD that never touches this feature gets byte-for-byte today's
	// retry count. "infra"'s real default (2) and "scope"'s (0) are
	// seeded here by DefaultConfig, not hardcoded in the resolver.
	RetryPolicy map[string]int `json:"retry_policy,omitempty"`
	// RetryCeilingTotal caps auto-retries summed across every category
	// and unit for one PRD's whole lifecycle (default 5 — per the
	// operator's own framing: a normal release PRD failing more than
	// ~5 times means the spec needs updating or datawatch itself is
	// broken, not a problem one more attempt fixes). PRD.RetryCeilingTotal
	// or a named RetryProfile can raise this for genuinely iterative
	// work (the operator's example: a CVE test-and-fix PRD).
	RetryCeilingTotal int `json:"retry_ceiling_total,omitempty"`
	// InfraRetryEscalateAfter — how many retries keep the EXACT
	// original backend/model config before an infra-category retry
	// falls back to the global default (default 2, per the operator's
	// "retry appropriately, more than 1x before falling back").
	InfraRetryEscalateAfter int `json:"infra_retry_escalate_after,omitempty"`
	// ContentAutoFixEnabled/AutoFixSkipApproval have no omitempty — see
	// AutoApproveChildren's comment below for why a bool here needs
	// the explicit-clear discipline (an operator writing false must
	// not silently no-op on the next config round-trip). Defaults:
	// both true (content auto-fix on, synthesized corrective work
	// skips PRD.PerStoryApproval) — the operator's own "work auto the
	// default" answer.
	ContentAutoFixEnabled bool `json:"content_auto_fix_enabled"`
	AutoFixSkipApproval   bool `json:"auto_fix_skip_approval"`
	// BlockOnFileDrift — strict foreign-file-drift enforcement: when
	// true, a task whose run modified tracked files outside its own
	// scope is blocked instead of merely flagged. No omitempty for the
	// same explicit-clear reason as ContentAutoFixEnabled above.
	// Default false (opt-in); overridable per GuardrailProfile and per
	// PRD (resolveBlockOnFileDrift).
	BlockOnFileDrift bool `json:"block_on_file_drift"`
	// DriftMode — pre-existing file-drift enforcement mode:
	// "block" (default) blocks the task when its commit swept in files
	// that were already dirty/untracked before the worker started and
	// were not in its planned files; "warn" only records a
	// file_drift_detected decision + warning. In-run findings (the
	// task's own commits) are never blocked regardless of mode. An
	// empty/unknown value resolves as "block" (resolveDriftMode), and
	// an explicit block_on_file_drift=false on the PRD or its
	// guardrail profile is honored as an opt-out even under "block"
	// (checkForeignFileDrift). No omitempty: keeping it explicit
	// mirrors the clear discipline of BlockOnFileDrift above.
	DriftMode string `json:"drift_mode"`
	// UndeclaredEditMode — off | warn | block: what to do with the
	// worker's own edits outside FilesPlanned ∪ FilesGenerated. Default
	// "warn"; empty/unknown resolves to "warn" (EffectiveUndeclaredEditMode).
	// Independent of DriftMode, which governs pre-existing drift only.
	UndeclaredEditMode string `json:"undeclared_edit_mode"`
	// ScopeLint — the resolved pre-spawn scope-lint mode: "off", "warn"
	// or "enforce" (config.AutonomousConfig.ScopeLintMode). The executor
	// and plan-time code read it; enforce is today's blocking behaviour.
	ScopeLint string `json:"scope_lint"`
	// VerifierDiffMaxBytes caps the git diff injected into the verifier
	// prompt for evidence grounding (BL366). 0 = 8192.
	VerifierDiffMaxBytes int  `json:"verifier_diff_max_bytes,omitempty"`
	SecurityScan         bool `json:"security_scan,omitempty"`
	// SecurityScanExtensions — the file extensions the security scan
	// covers; unset or empty = the scanner's built-in defaults (.py, .pyw),
	// non-empty = exactly those extensions.
	SecurityScanExtensions []string `json:"security_scan_extensions"`

	// BL191 Q4 (v5.9.0) — recursive child-PRD knobs. MaxRecursionDepth
	// caps the parent→child PRD chain length (default 5; 0 disables
	// recursion entirely). AutoApproveChildren skips the
	// needs_review→approved gate for spawned children — needed for any
	// useful recursion, since otherwise every level hangs on operator
	// review. Defaults: depth=5, auto_approve=true.
	MaxRecursionDepth int `json:"max_recursion_depth,omitempty"`
	// AutoApproveChildren has no omitempty: SetConfig (internal/autonomous/api.go)
	// merges an incoming patch onto the CURRENT config via json.Unmarshal, which
	// only touches keys actually present in the JSON. omitempty on a bool means
	// an explicit "set this to false" is marshaled as an absent key and silently
	// never overwrites a previously-true value — found live 2026-10-05 via this
	// exact bug on PerStoryApproval below (SEC/A3 E2E investigation).
	AutoApproveChildren bool `json:"auto_approve_children"`

	// BL191 Q6 (v5.10.0) — guardrails at story + task level. Empty list =
	// disabled at that level (PRD-level guardrails are handled by the
	// BL117 orchestrator). When non-empty, the executor invokes each
	// named guardrail after the corresponding unit completes; a `block`
	// verdict halts the parent PRD with status PRDBlocked. The
	// well-known guardrail names match the orchestrator: rules,
	// security, release-readiness, docs-diagrams-architecture.
	PerTaskGuardrails  []string `json:"per_task_guardrails,omitempty"`
	PerStoryGuardrails []string `json:"per_story_guardrails,omitempty"`

	// BL418 — daemon-wide default for the "prd" level (PRD-completion
	// rules review). Same off-by-default, explicit-opt-in shape as the
	// two lists above: empty means runPRDCompletionRulesReview never
	// fires, even when a rules/context file exists. An operator adds
	// "rules-review" here (or to PRD.PerPRDGuardrails) to turn it on.
	// "ci-watch" is the other valid PRD-level name: it waits for the
	// CI runs of this automaton's own pushed commit (see
	// CIWatchTimeoutSeconds) and is equally off unless listed.
	PerPRDGuardrails []string `json:"per_prd_guardrails,omitempty"`

	// Phase 3 (v5.26.61) — per-story approval gate. When true, PRD-
	// level approval transitions every story to "awaiting_approval"
	// and the runner skips those until the operator approves each.
	// Default false preserves the v5.26.x behavior (PRD approval
	// implicitly approves every story).
	//
	// No omitempty — see AutoApproveChildren's comment above. A PUT
	// /api/config '{"autonomous.per_story_approval":false}' restore
	// call was silently dropped by SetConfig's merge-unmarshal while
	// this field had omitempty, leaving every subsequent PRD approval
	// wrongly gating its stories into awaiting_approval forever (no
	// code path ever calls approve_story for them) — found live
	// 2026-10-05 chasing a hung E2E run.
	PerStoryApproval bool `json:"per_story_approval"`

	// BL221 (v6.2.0) Phase 3 — scan framework config.
	Scan scan.Config `json:"scan,omitempty"`

	// BL406 — path to this project's prescriptive rules file (its
	// AGENT.md equivalent). Relative to a PRD's project_dir. Empty =
	// "AGENT.md" applied at read time, never stored as a default.
	RulesFile string `json:"rules_file,omitempty"`
	// ContextFile — path to this project's descriptive "state of the
	// project" doc. Explicitly optional. Empty = "CONTEXT.md" applied
	// at read time only when that file actually exists.
	ContextFile string `json:"context_file,omitempty"`
	// UpstreamRepos — named targets a project-rules file_upstream_issue
	// action can reference.
	UpstreamRepos []scan.UpstreamRepo `json:"upstream_repos,omitempty"`

	// BL407 Phase 1 — WorktreeBaseRepo is the git repo a PRD's
	// isolated worktree is created from (e.g. this checkout, for
	// self-build work). Empty = feature off, fully backward
	// compatible: a PRD with no explicit ProjectDir/ProjectProfile/
	// ClusterProfile runs the same way it always has. WorktreeDir is
	// where worktrees are created (default ~/.datawatch/prd-worktrees
	// when empty). See docs/plans/2026-10-10-prd-git-workflow.md.
	WorktreeBaseRepo string `json:"worktree_base_repo,omitempty"`
	WorktreeDir      string `json:"worktree_dir,omitempty"`
	// BL407 Phase 5 — daemon-wide default for a new PRD's Git.AutoPR.
	// Applied once, at CreatePRD time (not resolved at use-time the
	// way DefaultQualityGates/ContinueOnStoryFailure are) — Git.AutoPR
	// is a plain bool with no pointer/override indirection, so a
	// resolve-at-use-time default couldn't distinguish "operator
	// explicitly turned it back off on this PRD" from "never set"; a
	// one-time default at creation avoids that ambiguity entirely and
	// leaves the field as the PRD's own real, inspectable, freely
	// overridable value from then on (via the new set_git action).
	DefaultAutoPR bool `json:"default_auto_pr,omitempty"`

	// BL303 S2 — default skills automatically assigned to every new Automaton.
	DefaultSkills []string `json:"default_skills,omitempty"`

	// BL367 — default quality gate config for all PRDs. Per-PRD
	// QualityGates field overrides this when set. Disabled by default
	// (Enabled: false) to preserve v8.15.x behaviour.
	DefaultQualityGates pipeline.QualityGateConfig `json:"default_quality_gates,omitempty"`

	// BL369 — prompt injection guard. When true, user-supplied text
	// (PRD spec, task spec edits) is scanned for known injection phrases
	// at the API boundary. Findings are always logged; with BlockOnInjection
	// true the request is rejected with 400.
	// No omitempty on either bool — see PerStoryApproval's comment above.
	InjectionGuard   bool `json:"injection_guard"`
	BlockOnInjection bool `json:"block_on_injection"`

	// BL370 — task concurrency. MaxConcurrentTasks controls how many task
	// sessions the executor may have in-flight simultaneously. Default 1
	// preserves the existing sequential behaviour. Values > 1 fan out
	// independent (no-dependency) tasks up to the specified limit. Per-PRD
	// MaxConcurrentTasks overrides this global default.
	MaxConcurrentTasks int `json:"max_concurrent_tasks,omitempty"`

	// GateDisagreement — verifier/quality-gate disagreement policy. When
	// a task's verifier PASSES but the quality gate disagrees (a
	// valid-baseline regression, or an invalid gate), "warn" (default)
	// lets the task complete while recording the disagreement (task
	// gate_disagreement field + decision-log entry + warning); "block"
	// fails the task with a "gate_disagreement: …" error for a real
	// regression from a VALID baseline (an invalid gate never blocks
	// under any policy). Unset or unrecognized values read as "warn".
	GateDisagreement string `json:"gate_disagreement,omitempty"`
	// FailureEscalation — the global default failure escalation policy
	// (mirrors autonomous.failure_escalation). Automaton and task overrides
	// win per field; see resolveFailureEscalation. An unset MaxFailures reads
	// as 3 and a nil Enabled reads as true.
	FailureEscalation FailureEscalationPolicy `json:"failure_escalation"`
	// InfraRetry mirrors autonomous.infra_retry: the retry policy for
	// infrastructure failures. Unset keys read their defaults through the
	// Effective* accessors; the live config round-trip carries the block so
	// a config write takes effect without a restart.
	InfraRetry config.InfraRetryConfig `json:"infra_retry"`
	// AttemptCap mirrors autonomous.attempt_cap: the total attempt cap and
	// back-off per task. Unset keys read their defaults through the
	// Effective* accessors; the live config round-trip carries the block so a
	// config write takes effect without a restart.
	AttemptCap config.AttemptCapConfig `json:"attempt_cap"`
	// RequestWatch mirrors autonomous.request_watch: the policy of the
	// request watch. Unset keys read their defaults through the Effective*
	// accessors; the live config round-trip carries the block so a config
	// write takes effect without a restart.
	RequestWatch config.RequestWatchConfig `json:"request_watch"`
	// MaxEnginesPerNode is how many local-model engine sessions one
	// compute node may run at once. 1 = one per node (default). Mirrors
	// config.AutonomousConfig.MaxEnginesPerNode; the runtime copy is what
	// REST and MCP writes change.
	MaxEnginesPerNode int `json:"max_engines_per_node,omitempty"`
	// BL428 §3a ii — refuse to admit a task onto a project tree that
	// has uncommitted changes: the canonical tree's `git status
	// --porcelain` is non-empty. Hard failure at admission (before the
	// tree lock), never a retry. Default false; per-PRD override
	// PRD.RefuseDirtyTreeStart.
	RefuseDirtyTreeStart bool `json:"refuse_dirty_tree_start"`
	// ShippedRefusal mirrors autonomous.shipped_refusal: on (default, empty
	// reads as on), shadow (log only) or off. See closed_work.go.
	ShippedRefusal string `json:"shipped_refusal,omitempty"`
	// ClosedOutcomeArchive mirrors autonomous.closed_outcome_archive: on
	// (the archive step refuses a record with no outcome or an unmet hold),
	// shadow (log only) or off. An empty value reads as on; DefaultConfig
	// sets shadow so the manager-level fixtures that archive records with no
	// outcome keep working, and the daemon hands the manager the resolved
	// daemon value (default on). See closed_outcome.go. ClosedOutcomeCheck mirrors
	// autonomous.closed_outcome_check: off, shadow (default; findings are
	// recorded and read) or on (each finding also raises one alert).
	ClosedOutcomeArchive string `json:"closed_outcome_archive,omitempty"`
	ClosedOutcomeCheck   string `json:"closed_outcome_check,omitempty"`
	// FinishedWork mirrors autonomous.finished_work: on (default, empty reads
	// as on), shadow (record only) or off. See finished_work.go.
	FinishedWork string `json:"finished_work,omitempty"`

	// Parallel carries autonomous.parallel.*; read it through
	// EffectiveReadOnlyTasks, never directly.
	Parallel config.AutonomousParallelConfig `json:"parallel"`

	// ContinueOnStoryFailure controls whether the executor keeps running
	// later, independent stories after one story fails. Default false
	// (zero value) HALTS the PRD (status -> PRDBlocked) the moment a
	// story rolls up to StoryFailed, so a broken first story can't let
	// the run barrel ahead into stories 2-4 unattended. Set true to
	// restore the old "continue regardless" behavior. Per-PRD
	// PRD.ContinueOnStoryFailure overrides this when non-nil.
	// No omitempty — see PerStoryApproval's comment above.
	ContinueOnStoryFailure bool `json:"continue_on_story_failure"`

	// Capacity admission. nil = enabled (default on).
	CapacityEnabled *bool `json:"capacity_enabled,omitempty"`
	// CapacityWaitTimeoutSeconds bounds a capacity wait (default 14400).
	CapacityWaitTimeoutSeconds int `json:"capacity_wait_timeout_seconds,omitempty"`
	// ArchiveGraceMinutes is the minutes a cancelled Automaton is kept before
	// the supervisor loop archives it (mirrors config.AutonomousConfig). Nil
	// reads as 60; an explicit 0 archives at once.
	ArchiveGraceMinutes *int `json:"archive_grace_minutes,omitempty"`
	// ArchiveKeepUnmerged keeps a finished Automaton whose branch holds
	// commits not on the base branch (mirrors config.AutonomousConfig). Nil
	// reads as true.
	ArchiveKeepUnmerged *bool `json:"archive_keep_unmerged,omitempty"`
	// CapacityFallthrough admits a task on another idle allowed pool when its
	// requested pool is full (default off; mirrors config.AutonomousConfig).
	CapacityFallthrough bool `json:"capacity_fallthrough,omitempty"`
	// PriorityByKind is the kind→capacity-priority table used by
	// ResolvePriority (priority_by_kind.go): an Automaton without an
	// explicit priority gets the value of its effective kind —
	// feature, bug, other or maintenance — from this map, falling back to
	// the "other" entry. Main wiring supplies the effective table
	// (shipped defaults + operator's autonomous.priority_by_kind); nil or
	// empty means every unresolved priority reads 0.
	PriorityByKind map[string]int `json:"priority_by_kind,omitempty"`
	// DefectIntakeAutomation mirrors autonomous.defect_intake_automation:
	// the name of the Automation this installation takes defect intake on
	// (defect_intake.go). Deliberately empty by default: each installation
	// chooses its own; an empty value means a kind-bug filing is recorded
	// not_configured and nothing is offered — the manager never guesses an
	// Automation.
	DefectIntakeAutomation string `json:"defect_intake_automation,omitempty"`
	// Node over-admission switches (nil = on) and the restart adoption wait
	// (0 = 30s); they mirror config.AutonomousConfig, whose copy the ledger reads.
	CapacityStrictNodeLimit     *bool `json:"capacity_strict_node_limit,omitempty"`
	CapacityCountPoolByNode     *bool `json:"capacity_count_pool_by_node,omitempty"`
	CapacityAdoptBeforeAdmit    *bool `json:"capacity_adopt_before_admit,omitempty"`
	CapacityAdoptionWaitSeconds int   `json:"capacity_adoption_wait_seconds,omitempty"`
	// Admission class settings mirror config.AutonomousConfig: the account:claude
	// limit (nil = 2, 0 = unlimited), the supervisor buffers above a pool's limit
	// (nil = Claude 1, pi 1, host 4) and the operator-overage alert.
	CapacityAccountClaudeLimit      *int `json:"capacity_account_claude_limit,omitempty"`
	CapacitySupervisorReserveClaude *int `json:"capacity_supervisor_reserve_claude,omitempty"`
	CapacitySupervisorReservePi     *int `json:"capacity_supervisor_reserve_pi,omitempty"`
	CapacitySupervisorReserveHost   *int `json:"capacity_supervisor_reserve_host,omitempty"`
	CapacityOperatorReserveHost     *int `json:"capacity_operator_reserve_host,omitempty"`
	CapacityOperatorOverageAlert    bool `json:"capacity_operator_overage_alert,omitempty"`
	// CapacitySupervisorCredentialEnabled mirrors config.AutonomousConfig (nil = on).
	CapacitySupervisorCredentialEnabled *bool `json:"capacity_supervisor_credential_enabled,omitempty"`
	// CapacitySlotReconcileGraceSeconds mirrors config.AutonomousConfig (0 = 60,
	// otherwise at least 10).
	CapacitySlotReconcileGraceSeconds int `json:"capacity_slot_reconcile_grace_seconds,omitempty"`
	// CapacityRate* mirror config.AutonomousConfig: a per-llm: pool rolling
	// ceiling on lease grants and recorded tokens (0 = none; window 0 = 3600).
	CapacityRateRequests      int `json:"capacity_rate_requests,omitempty"`
	CapacityRateTokens        int `json:"capacity_rate_tokens,omitempty"`
	CapacityRateWindowSeconds int `json:"capacity_rate_window_seconds,omitempty"`
	// ResumeMaxAgeSeconds is how old (in seconds) a completed task may be
	// before it is no longer eligible for resume (default 3600). 0 is
	// meaningful: never resume.
	ResumeMaxAgeSeconds int `json:"resume_max_age_seconds"`
	// SnapshotNeverStage — path patterns the autonomous snapshot must
	// never `git add` (mirrors config.AutonomousConfig; nil = the built-in
	// defaults apply). No omitempty, same round-trip reason as
	// VerificationBackends.
	SnapshotNeverStage []string `json:"snapshot_never_stage"`
	// CIWatchTimeoutSeconds bounds how long the ci-watch completion guardrail waits for this automaton's own pushed commit's CI runs to finish (default 1500).
	// Default rationale: this repo's own tag Release workflow took ~18
	// minutes on the most recent real run (gh run list) and ordinary
	// push workflows 1-11 minutes, so 25 minutes covers the slowest real
	// run with headroom. 0 = use the default (see ciWatchTimeout).
	CIWatchTimeoutSeconds int `json:"ci_watch_timeout_seconds,omitempty"`

	// Plan review (2026-10-17 pre-approval gate; see plan_review.go).
	// Mode: "" or "off" = disabled (default); "warn" = record-only;
	// "block" = a negative verdict refuses Manager.Approve until the
	// verdict is replaced (review re-run or re-decompose with ok:true).
	// A malformed mode is a config error on the operator surface
	// (internal/config validates it); the manager normalizes anything
	// unrecognized to "off" rather than failing.
	PlanReviewBackend string `json:"plan_review_backend,omitempty"`
	PlanReviewModel   string `json:"plan_review_model,omitempty"`
	PlanReviewMode    string `json:"plan_review_mode,omitempty"`
	// Smoke verification backend/model pair — forward config surface for
	// the smoke-verification feature story (independent deliverable; it
	// consumes these, this task only defines the fields).
	SmokeVerificationBackend string `json:"smoke_verification_backend,omitempty"`
	SmokeVerificationModel   string `json:"smoke_verification_model,omitempty"`

	// Automation holds the autonomous.automation.* knobs.
	Automation AutomationConfig `json:"automation"`

	// LaneFill holds the autonomous.lane_fill.* knobs.
	LaneFill LaneFillConfig `json:"lane_fill"`

	// Requirements holds the autonomous.requirements.* overrides (per-
	// capability minimum Ollama versions). See RequirementsConfig in
	// capability_requirements.go; the built-in table ships in code.
	Requirements RequirementsConfig `json:"requirements"`

	// NotifyDefaultEvents — the most general (global) tier of notify
	// event-kind resolution (ResolveNotifyEvents): the Automaton's own
	// notify_events list wins, then the assigned guardrail profile's list,
	// then this list. Sourced from the autonomous.notify.default_events
	// config key: the daemon bridge (cmd/datawatch) copies it here at boot
	// and the live PUT /api/config path (API.SetConfig merge) lands it
	// here on change, so no restart is needed.
	//
	// Nil vs empty matters and is preserved on purpose:
	//   nil            = unset → ResolveNotifyEvents uses the built-in
	//                    DefaultNotifyEvents set (the five default kinds)
	//   non-nil, empty = operator explicitly turned notifications off;
	//                    ResolveNotifyEvents returns no events
	// In either case Source stays "global". Not omitempty: an explicit
	// empty list must survive the merge-based partial unmarshals
	// (API.SetConfig) and manager↔config round-trips without collapsing
	// back to nil.
	NotifyDefaultEvents []string `json:"notify_default_events"`
}

// AutomationConfig carries the Automation coordination knobs
// (autonomous.automation.*).
type AutomationConfig struct {
	// IdleAlertMinutes: alert once when an active Automation stays idle
	// this long. 0 = off.
	IdleAlertMinutes int `json:"idle_alert_minutes"`

	// TriageAlertMinutes: how long (whole minutes) an Automation may sit
	// waiting before a triage alert is raised. Pointer on purpose: an unset
	// value (nil) reads the default DefaultAutomationTriageAlertMinutes
	// (30), while an explicit 0 turns the triage alert off and survives a
	// merge round trip. The poll pass reads its threshold through
	// EffectiveTriageAlertMinutes.
	TriageAlertMinutes *int `json:"triage_alert_minutes,omitempty"`

	// MergePendingMode: off | shadow | on (empty reads as off). Whether the
	// merge-pending check of finished Automaton branches is idle, records and
	// reports only, or acts. Mirrors autonomous.automation.merge_pending_mode.
	MergePendingMode string `json:"merge_pending_mode,omitempty"`

	// MergePendingAlertMinutes: how long (whole minutes) a finished Automaton
	// branch may sit unmerged before the merge-pending alert is raised. Pointer
	// on purpose, like TriageAlertMinutes: unset (nil) reads
	// config.DefaultAutomationMergePendingAlertMinutes (30), an explicit 0
	// turns the alert off and survives a merge round trip.
	MergePendingAlertMinutes *int `json:"merge_pending_alert_minutes,omitempty"`

	// MergePendingIncludeTerminal: whether the merge-pending check also
	// covers archived, needs_review, blocked and failed Automata. Pointer:
	// unset (nil) reads config.DefaultMergePendingIncludeTerminal (true), an
	// explicit false keeps the check to completed Automata. Mirrors
	// autonomous.automation.merge_pending_include_terminal.
	MergePendingIncludeTerminal *bool `json:"merge_pending_include_terminal,omitempty"`

	// MergedMemberPolicy: completed | manual | block (empty reads as
	// completed). Mirrors autonomous.automation.merged_member_policy.
	MergedMemberPolicy string `json:"merged_member_policy,omitempty"`

	// RepoCIWatch: the repo CI watch knobs (autonomous.automation.
	// repo_ci_watch.*). Defaults are applied only in the Effective*
	// accessors in repo_ci_watch_config.go. See RepoCIWatchConfig.
	RepoCIWatch RepoCIWatchConfig `json:"repo_ci_watch"`

	// SecurityFailure: the security failure block (autonomous.automation.
	// security_failure.*). The default mode is applied only in its
	// EffectiveMode accessor (security_failure_config.go).
	SecurityFailure SecurityFailureConfig `json:"security_failure"`

	// SupervisorWatch: the supervisor watch knobs (autonomous.automation.
	// supervisor_watch.*). Every default is applied only in the Effective*
	// accessors in supervisor_watch_config.go: an unset or empty mode reads
	// shadow (reports only, never acts), an unset alert minutes reads the
	// shared 30-minute triage default, and an unset silent minutes reads
	// the 60-minute default.
	SupervisorWatch SupervisorWatchConfig `json:"supervisor_watch"`

	// DependencyUpdate: the weekly dependency update knobs
	// (autonomous.automation.dependency_update.*). Defaults live in the
	// Effective* accessors of the config type.
	DependencyUpdate config.DependencyUpdateConfig `json:"dependency_update"`

	// ChildInherit mirrors autonomous.automation.child_inherit. Pointer on
	// purpose: unset (nil) reads the default (on) via EffectiveChildInherit,
	// and an explicit false survives a merge round trip. When on, a child
	// Automaton inherits from its parent at creation (child_inherit.go).
	ChildInherit *bool `json:"child_inherit,omitempty"`

	// AgentInsertPolicy: PolicyAllow (default, also the empty value) lets an
	// agent insert a member directly; PolicyRequireOperator holds an agent's
	// insert as a pending insert until an operator approves it.
	AgentInsertPolicy string `json:"agent_insert_policy"`

	// CreateSearchMode: search-before-create mode (off|shadow|on). Empty
	// (the zero value) and an unset value both read as the default "shadow"
	// via EffectiveCreateSearchMode. Writes of any other value are refused
	// with a 400 on every REST write path and on config load.
	CreateSearchMode string `json:"create_search_mode"`

	// CreateSearchThreshold: the search-before-create threshold in (0, 1].
	// Pointer on purpose: an unset value (nil) reads the default 0.5 via
	// EffectiveCreateSearchThreshold, and an in-range value survives a merge
	// round trip. Zero, negative and above-1 values are refused on the write
	// paths and on config load.
	CreateSearchThreshold *float64 `json:"create_search_threshold,omitempty"`

	// Cleanup — the safe-to-delete cleanup keys (autonomous.automation.*).
	// CleanupMode: off | report | on. Empty (the zero value) or an
	// unrecognized value reads as report via EffectiveCleanupMode — unlike
	// the merge-pending and search-before-create modes, an unknown word is
	// not a write-path error.
	CleanupMode string `json:"cleanup_mode,omitempty"`

	// CleanupArchived mirrors autonomous.automation.cleanup_archived.
	// Pointer on purpose: unset (nil) reads true via
	// EffectiveCleanupArchived and an explicit false survives.
	CleanupArchived *bool `json:"cleanup_archived,omitempty"`

	// CleanupRetentionHours: zero or a negative value reads the config
	// package default of 24 via EffectiveCleanupRetentionHours.
	CleanupRetentionHours int `json:"cleanup_retention_hours,omitempty"`

	// CleanupMaxRemovalsPerPass: zero or a negative value reads the config
	// package default of 10 via EffectiveCleanupMaxRemovalsPerPass.
	CleanupMaxRemovalsPerPass int `json:"cleanup_max_removals_per_pass,omitempty"`

	// DiskAlertPercent: zero (unset) reads the config package default of 85,
	// and the EffectiveDiskAlertPercent accessor clamps any other value into
	// 1..100.
	DiskAlertPercent int `json:"disk_alert_percent,omitempty"`

	// UncommittedWorkPolicy: hold | warn | off. Empty or an unrecognized
	// value reads as hold via EffectiveUncommittedWorkPolicy.
	UncommittedWorkPolicy string `json:"uncommitted_work_policy,omitempty"`

	// UncommittedWorkScope: task_files | worktree. Empty or an unrecognized
	// value reads as task_files via EffectiveUncommittedWorkScope.
	UncommittedWorkScope string `json:"uncommitted_work_scope,omitempty"`

	// ProtectedPaths: the paths a task commit must not touch without the
	// operator. Empty reads the default list via EffectiveProtectedPaths.
	ProtectedPaths []string `json:"protected_paths,omitempty"`

	// ProtectedPathsAction: hold | warn | block | off. Empty or an
	// unrecognized value reads as hold via EffectiveProtectedPathsAction.
	ProtectedPathsAction string `json:"protected_paths_action,omitempty"`

	// RulesReviewSource: base_commit | worktree. Empty or an unrecognized
	// value reads as base_commit via EffectiveRulesReviewSource.
	RulesReviewSource string `json:"rules_review_source,omitempty"`

	// PendingItemPolicy: hold | skip. Empty or an unrecognized value reads
	// as hold via EffectivePendingItemPolicy.
	PendingItemPolicy string `json:"pending_item_policy,omitempty"`

	// PendingItemAutoResume: pointer on purpose, so unset (nil) reads true
	// via EffectivePendingItemAutoResume and an explicit false survives.
	PendingItemAutoResume *bool `json:"pending_item_auto_resume,omitempty"`

	// PendingItemSource: the optional file registry block. The raw values
	// are mirrored as written; the Effective* accessors on the type resolve
	// the defaults.
	PendingItemSource config.PendingItemSourceConfig `json:"pending_item_source"`
}

// DefaultAutomationTriageAlertMinutes — the autonomous.automation.
// triage_alert_minutes default: a triage alert is raised after the Automation
// has been waiting this many whole minutes. Only an explicit 0 turns the
// alert off.
const DefaultAutomationTriageAlertMinutes = 30

// EffectiveTriageAlertMinutes returns the triage alert threshold in effect:
// unset (nil) reads the default of DefaultAutomationTriageAlertMinutes (30),
// an explicit 0 turns the triage alert off. Negative values are rejected on
// the write paths, so this never has to guess for them.
func (c AutomationConfig) EffectiveTriageAlertMinutes() int {
	if c.TriageAlertMinutes == nil {
		return DefaultAutomationTriageAlertMinutes
	}
	return *c.TriageAlertMinutes
}

// EffectiveCreateSearchMode resolves the search-before-create mode: unset
// (empty) reads as the default "shadow"; "off" and "on" are explicit
// operator choices. Unrecognized values are refused upstream on the write
// and load paths, so this never has to guess for them.
func (c AutomationConfig) EffectiveCreateSearchMode() string {
	if c.CreateSearchMode == "" {
		return "shadow"
	}
	return c.CreateSearchMode
}

// EffectiveCreateSearchThreshold resolves the search-before-create
// threshold: unset (nil) reads as the default 0.5. Zero, negative and
// above-1 values are refused upstream on the write and load paths.
func (c AutomationConfig) EffectiveCreateSearchThreshold() float64 {
	if c.CreateSearchThreshold == nil {
		return 0.5
	}
	return *c.CreateSearchThreshold
}

// EffectiveCleanupArchived returns whether archived Automata count as finished
// for cleanup: unset (nil) reads true.
func (c AutomationConfig) EffectiveCleanupArchived() bool {
	if c.CleanupArchived == nil {
		return config.DefaultCleanupArchived
	}
	return *c.CleanupArchived
}

// EffectiveChildInherit returns whether a child Automaton inherits from its
// parent: true when unset, the explicit value otherwise.
func (c AutomationConfig) EffectiveChildInherit() bool {
	if c.ChildInherit == nil {
		return config.DefaultChildInherit
	}
	return *c.ChildInherit
}

// EffectiveMergePendingMode returns the merge-pending mode in effect: an empty
// value reads as off.
func (c AutomationConfig) EffectiveMergePendingMode() string {
	if c.MergePendingMode == "" {
		return config.MergePendingModeOff
	}
	return c.MergePendingMode
}

// EffectiveMergePendingIncludeTerminal returns whether the merge-pending
// check covers archived, needs_review, blocked and failed Automata as well as
// completed ones: true when unset, the explicit value otherwise.
func (c AutomationConfig) EffectiveMergePendingIncludeTerminal() bool {
	if c.MergePendingIncludeTerminal == nil {
		return config.DefaultMergePendingIncludeTerminal
	}
	return *c.MergePendingIncludeTerminal
}

// EffectiveMergedMemberPolicy returns the merged-member policy in effect: an
// empty value reads as config.MergedMemberPolicyCompleted. Unrecognized
// values are refused upstream on the write and load paths, so this never has
// to guess for them.
func (c AutomationConfig) EffectiveMergedMemberPolicy() string {
	if c.MergedMemberPolicy == "" {
		return config.MergedMemberPolicyCompleted
	}
	return c.MergedMemberPolicy
}

// EffectiveMergePendingAlertMinutes returns the merge-pending alert threshold
// in effect: unset (nil) reads config.DefaultAutomationMergePendingAlertMinutes
// (30), an explicit 0 turns the alert off.
func (c AutomationConfig) EffectiveMergePendingAlertMinutes() int {
	if c.MergePendingAlertMinutes == nil {
		return config.DefaultAutomationMergePendingAlertMinutes
	}
	return *c.MergePendingAlertMinutes
}

// EffectiveCleanupMode returns the cleanup mode in effect: an empty value
// and any unrecognized value read config.CleanupModeReport; off and on are
// explicit operator choices.
func (c AutomationConfig) EffectiveCleanupMode() string {
	switch c.CleanupMode {
	case config.CleanupModeOff, config.CleanupModeOn:
		return c.CleanupMode
	default:
		return config.CleanupModeReport
	}
}

// EffectiveUncommittedWorkPolicy returns the uncommitted-work policy in
// effect: warn and off are explicit operator choices, an empty or unknown
// value reads config.UncommittedWorkPolicyHold, the safe default.
func (c AutomationConfig) EffectiveUncommittedWorkPolicy() string {
	switch c.UncommittedWorkPolicy {
	case config.UncommittedWorkPolicyWarn, config.UncommittedWorkPolicyOff:
		return c.UncommittedWorkPolicy
	default:
		return config.UncommittedWorkPolicyHold
	}
}

// EffectiveUncommittedWorkScope returns the uncommitted-work scope in effect:
// worktree is the explicit choice, an empty or unknown value reads
// config.UncommittedWorkScopeTaskFiles.
func (c AutomationConfig) EffectiveUncommittedWorkScope() string {
	if c.UncommittedWorkScope == config.UncommittedWorkScopeWorktree {
		return config.UncommittedWorkScopeWorktree
	}
	return config.UncommittedWorkScopeTaskFiles
}

// EffectiveProtectedPaths returns the protected-path list in effect: the
// normalised explicit list, or config.DefaultProtectedPaths(rulesFile) when it
// is unset or empty. rulesFile is the effective rules file name (empty reads
// AGENT.md).
func (c AutomationConfig) EffectiveProtectedPaths(rulesFile string) []string {
	return config.AutonomousAutomationConfig{ProtectedPaths: c.ProtectedPaths}.EffectiveProtectedPaths(rulesFile)
}

// EffectiveProtectedPathsAction returns the protected-paths action in effect:
// warn, block and off are explicit operator choices, an empty or unknown
// value reads config.ProtectedPathsActionHold, the safe default.
func (c AutomationConfig) EffectiveProtectedPathsAction() string {
	return config.AutonomousAutomationConfig{ProtectedPathsAction: c.ProtectedPathsAction}.EffectiveProtectedPathsAction()
}

// EffectiveRulesReviewSource returns where the rules review reads the project
// rules from: worktree is the explicit choice, an empty or unknown value reads
// config.RulesReviewSourceBaseCommit.
func (c AutomationConfig) EffectiveRulesReviewSource() string {
	return config.AutonomousAutomationConfig{RulesReviewSource: c.RulesReviewSource}.EffectiveRulesReviewSource()
}

// EffectivePendingItemPolicy returns the pending-item policy in effect: skip
// is the explicit choice, an empty or unknown value reads
// config.PendingItemPolicyHold, the safe default.
func (c AutomationConfig) EffectivePendingItemPolicy() string {
	if c.PendingItemPolicy == config.PendingItemPolicySkip {
		return config.PendingItemPolicySkip
	}
	return config.PendingItemPolicyHold
}

// EffectivePendingItemAutoResume returns whether a held Automation resumes
// by itself once an Automaton is attached: unset (nil) reads true.
func (c AutomationConfig) EffectivePendingItemAutoResume() bool {
	if c.PendingItemAutoResume == nil {
		return config.DefaultPendingItemAutoResume
	}
	return *c.PendingItemAutoResume
}

// EffectivePendingItemSource returns the pending-item file registry settings
// with every default resolved: the returned block carries the id pattern,
// columns, done values and missing-row behavior in effect.
func (c AutomationConfig) EffectivePendingItemSource() config.PendingItemSourceConfig {
	s := c.PendingItemSource
	return config.PendingItemSourceConfig{
		Path:         s.EffectivePath(),
		IDPattern:    s.EffectiveIDPattern(),
		IDColumn:     s.EffectiveIDColumn(),
		TitleColumn:  s.EffectiveTitleColumn(),
		StateColumn:  s.EffectiveStateColumn(),
		DoneValues:   s.EffectiveDoneValues(),
		OnMissingRow: s.EffectiveOnMissingRow(),
	}
}

// EffectiveCleanupRetentionHours returns the cleanup retention window in
// whole hours: zero or a negative value reads
// config.DefaultAutomationCleanupRetentionHours (24).
func (c AutomationConfig) EffectiveCleanupRetentionHours() int {
	if c.CleanupRetentionHours <= 0 {
		return config.DefaultAutomationCleanupRetentionHours
	}
	return c.CleanupRetentionHours
}

// EffectiveCleanupMaxRemovalsPerPass returns the per-pass removal cap: zero
// or a negative value reads config.DefaultAutomationCleanupMaxRemovalsPerPass
// (10).
func (c AutomationConfig) EffectiveCleanupMaxRemovalsPerPass() int {
	if c.CleanupMaxRemovalsPerPass <= 0 {
		return config.DefaultAutomationCleanupMaxRemovalsPerPass
	}
	return c.CleanupMaxRemovalsPerPass
}

// EffectiveDiskAlertPercent returns the disk-usage alert percent in effect:
// zero (unset) reads config.DefaultAutomationDiskAlertPercent (85), and any
// other value is clamped into 1..100.
func (c AutomationConfig) EffectiveDiskAlertPercent() int {
	p := c.DiskAlertPercent
	if p == 0 {
		return config.DefaultAutomationDiskAlertPercent
	}
	if p < 1 {
		p = 1
	}
	if p > 100 {
		p = 100
	}
	return p
}

// attemptCapOff returns a pointer to false, for AttemptCapConfig.Enabled.
func attemptCapOff() *bool { off := false; return &off }

// DefaultConfig returns sane defaults — autonomous OFF until operator opts in.
func DefaultConfig() Config {
	return Config{
		Enabled:                  false,
		PollIntervalSeconds:      30,
		MaxConcurrentTasks:       1,
		MaxEnginesPerNode:        1,
		ScriptGateTimeoutSeconds: config.DefaultScriptGateTimeoutSeconds,
		GateDrainMinutes:         config.DefaultGateDrainMinutes,
		GateDisagreement:         "warn",
		FailureEscalation:        defaultFailureEscalationPolicy(),
		// The attempt cap is on in the daemon: an unset autonomous.attempt_cap
		// block reads on, and the daemon hands the manager that block (see
		// cmd/datawatch/main.go). A manager built straight from this default, as
		// the manager-level fixtures are, keeps the earlier behaviour (only the
		// failure ladder limits a task, and a retry starts at once), so a test of
		// the ladder or of a review retry does not wait out the back-off. The cap's
		// own tests set the block explicitly.
		AttemptCap:     config.AttemptCapConfig{Enabled: attemptCapOff()},
		AutoFixRetries: 1,
		// The closed outcome archive guard is on in the daemon (see
		// ClosedOutcomeArchive); a manager built from this default only logs.
		ClosedOutcomeArchive: ClosedOutcomeShadow,
		SecurityScan:         true,
		// Snapshot-never-stage defaults match the daemon config's (nil =
		// reads these in both packages), so a fresh manager GETs the same
		// effective list as the daemon's /api/config does.
		SnapshotNeverStage:  append([]string(nil), config.DefaultSnapshotNeverStage...),
		MaxRecursionDepth:   5,
		AutoApproveChildren: true,
		Scan:                scan.DefaultConfig(),
		// BL410 Phase 1 — see Config.RetryPolicy's doc comment for why
		// "content"/"policy" are deliberately absent here (they fall
		// back to AutoFixRetries above). infra's budget (4) must stay
		// greater than InfraRetryEscalateAfter (2) below — otherwise
		// the per-category budget always exhausts at attempt 3, the
		// exact attempt escalation first becomes eligible at, and
		// escalation would be structurally unreachable under defaults
		// (caught by TestRunGuardrailWithInfraRetry_IncidentReproduction).
		RetryPolicy:             map[string]int{"infra": 4, "scope": 0},
		RetryCeilingTotal:       5,
		InfraRetryEscalateAfter: 2,
		ContentAutoFixEnabled:   true,
		BlockOnFileDrift:        false,   // legacy opt-in flag; DriftMode below is the enforcement knob
		DriftMode:               "block", // pre-existing drift blocks by default; "warn" for flag-only
		UndeclaredEditMode:      "warn",
		ScopeLint:               "enforce",
		AutoFixSkipApproval:     true,
		// B165 — boot-resume default limit: 1 h. 0 and -1 are meaningful
		// values (never resume / no limit), so an unset value must land
		// here, not at the zero value — mirrors the config-load default
		// (internal/config resume_max_age) that main.go's bridge picks up.
		ResumeMaxAgeSeconds: bootResumeDefaultMaxAgeSeconds,
		LaneFill:            DefaultLaneFillConfig(),
		Requirements:        DefaultRequirementsConfig(),
	}
}

// EffectiveUndeclaredEditMode resolves the undeclared-edit mode, preferring
// s over the configured default. Lowercased; only off|warn|block pass
// through, empty or unknown resolves to "warn".
func (m *Manager) EffectiveUndeclaredEditMode(s string) string {
	normalize := func(v string) string {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "off" || v == "warn" || v == "block" {
			return v
		}
		return "warn"
	}
	if s != "" {
		return normalize(s)
	}
	m.mu.Lock()
	v := m.cfg.UndeclaredEditMode
	m.mu.Unlock()
	return normalize(v)
}

// checkInjectionGuard (BL369) scans user-supplied text for prompt injection
// phrases. Always logs findings; returns an error only when BlockOnInjection
// is enabled — that lets callers reject the request at the API boundary.
func (m *Manager) checkInjectionGuard(label, text string) error {
	m.mu.Lock()
	guard := m.cfg.InjectionGuard
	block := m.cfg.BlockOnInjection
	m.mu.Unlock()
	if !guard {
		return nil
	}
	hits := ScanForInjection(text)
	if len(hits) == 0 {
		return nil
	}
	metrics.InjectionGuardHitsTotal.Inc()
	log.Printf("[BL369] injection-guard hit in %s: %s", label, strings.Join(hits, "; "))
	if block {
		return fmt.Errorf("injection-guard: potentially unsafe content detected in %s (%s)", label, hits[0])
	}
	return nil
}

// resolveQualityGates (BL367) returns the quality gate config to use for
// a PRD: per-PRD override takes precedence over the daemon-wide default.
// Scope and smoke list follow the override order (per-Automaton, then
// global, then built-in default), so an Automaton override with an empty
// scope never hides a global scope.
func (m *Manager) resolveQualityGates(prd *PRD) pipeline.QualityGateConfig {
	m.mu.Lock()
	d := m.cfg.DefaultQualityGates
	m.mu.Unlock()
	if prd.QualityGates == nil {
		return d
	}
	merged := *prd.QualityGates
	merged.Scope, _ = pipeline.ResolveGateScope(merged.Scope, d.Scope)
	if len(merged.SmokePackages) == 0 {
		if len(d.SmokePackages) > 0 {
			merged.SmokePackages = append([]string(nil), d.SmokePackages...)
		} else {
			merged.SmokePackages = append([]string(nil), pipeline.DefaultGateSmokePackages...)
		}
	}
	return merged
}

// resolveGateScopeSettings resolves the gate scope, its source
// ("automaton", "global" or "default") and the smoke package patterns for
// a PRD by override order: the per-Automaton value wins, then the global
// daemon value, then the built-in defaults (DefaultGateScope, which is
// full, and the built-in smoke list). Non-empty values are returned
// as-is; callers needing to reject typos run the result through
// pipeline.ParseGateScope.
func (m *Manager) resolveGateScopeSettings(prd *PRD) (scope, source string, smoke []string) {
	var prdScope string
	var prdSmoke []string
	if prd != nil && prd.QualityGates != nil {
		prdScope = prd.QualityGates.Scope
		prdSmoke = prd.QualityGates.SmokePackages
	}

	m.mu.Lock()
	globalScope := m.cfg.DefaultQualityGates.Scope
	globalSmoke := m.cfg.DefaultQualityGates.SmokePackages
	m.mu.Unlock()

	scope, source = pipeline.ResolveGateScope(prdScope, globalScope)
	switch {
	case len(prdSmoke) > 0:
		smoke = append([]string(nil), prdSmoke...)
	case len(globalSmoke) > 0:
		smoke = append([]string(nil), globalSmoke...)
	default:
		smoke = append([]string(nil), pipeline.DefaultGateSmokePackages...)
	}
	return scope, source, smoke
}

// resolveContinueOnStoryFailure returns whether the executor should keep
// running independent later stories after a story fails: per-PRD override
// takes precedence over the daemon-wide default (which itself defaults to
// false — halt — unless the operator opts in globally).
func (m *Manager) resolveContinueOnStoryFailure(prd *PRD) bool {
	if prd.ContinueOnStoryFailure != nil {
		return *prd.ContinueOnStoryFailure
	}
	m.mu.Lock()
	d := m.cfg.ContinueOnStoryFailure
	m.mu.Unlock()
	return d
}

// resolveTaskConcurrency is the single decision point for the task-session
// concurrency limit (BL370), resolving the policy tiers in precedence
// order: the Automaton's own max_concurrent_tasks, then the project policy's
// (via the injected projectPolicyConcurrency hook — nil or "no value" when
// the daemon carries no project policy for this PRD's project), then the
// daemon global default. 0 or 1 stays sequential (existing behaviour).
func (m *Manager) resolveTaskConcurrency(prd *PRD) int {
	if prd != nil {
		if v := prd.MaxConcurrentTasks; v > 0 {
			return v
		}
	}
	if hook := m.projectPolicyConcurrency; hook != nil {
		if v, ok := hook(prd); ok && v > 0 {
			return v
		}
	}
	m.mu.Lock()
	g := m.cfg.MaxConcurrentTasks
	m.mu.Unlock()
	return g
}

// GuardrailFn (BL191 Q6, v5.10.0) is the indirection that runs one
// guardrail attestation at the story or task level. Wired in main.go
// to the same BL103 validator-agent path the BL117 orchestrator uses
// at the PRD level so guardrail behavior is uniform across levels.
// Tests inject a fake.
type GuardrailFn func(ctx context.Context, req GuardrailInvocation) (GuardrailVerdict, error)

// GuardrailInvocation is the input to a per-story / per-task guardrail
// call. Level is "task" or "story"; UnitID is the Task.ID or Story.ID.
type GuardrailInvocation struct {
	PRDID      string
	Level      string // "story" | "task"
	UnitID     string
	UnitTitle  string
	UnitSpec   string
	Guardrail  string // name from Config.PerTaskGuardrails / PerStoryGuardrails
	ProjectDir string
	// BL369 Layer 3 — federation trust boundary. Non-empty when the PRD
	// originated from a remote federation peer (PRD.OwnerPeer). The
	// guardrail prompt includes an untrusted-origin notice when set.
	OwnerPeer string
	// BL416 Phase 3 — tooled deterministic guardrails. ScriptRan is true
	// only when the unit's VerificationScript was actually attempted;
	// ScriptExitCode/ScriptOutput carry its real result (output is
	// combined stdout+stderr, capped by truncateScriptOutput) so the
	// judgment call is grounded in real output, not a guess.
	// GuardrailBackend/GuardrailModel are ALREADY-RESOLVED values from
	// resolveUnitGuardrailModel / ResolveGuardrailModel (v9.10.18,
	// guardrail_model.go) — callers never pass raw task/PRD override
	// fields here. GuardrailModel is always populated for pi-family
	// backends; when no tier resolves it is left empty and the caller
	// records NoGuardrailModelVerdict instead of launching a judge.
	ScriptRan        bool
	scriptLaunch     *verifyLaunch // ceiling launch for the script run; nil = uncapped
	ScriptExitCode   int
	ScriptOutput     string
	GuardrailBackend string
	GuardrailModel   string
	// GuardrailPinned is true only when GuardrailBackend came from an
	// explicit task or PRD guardrail backend override. It is false when
	// GuardrailBackend is the global default fallback
	// (cfg.VerificationBackend) or nothing resolved.
	GuardrailPinned bool
	// ReviewHead, when non-empty, is the commit the judgment is anchored to.
	// It wins over the attempt commits recorded on the Automaton's tasks.
	// Only the whole-Automaton rules review sets it; per-task and per-story
	// invocations leave it empty.
	ReviewHead string
	// RulesFingerprint, when non-empty, is a hash of the exact rules text the
	// judge reads. It is mixed into the verdict identity so an edit to the
	// rules text is a cache miss. Per-task and per-story invocations leave it
	// empty.
	RulesFingerprint string
	// Rejudge marks this invocation as a re-judgment of the same decision —
	// autonomous.RejudgeCompletionGuardrail re-running the completion
	// rules review after the operator asks for the call to be judged
	// again. Set for tagging only: the judge prompt, model choice and
	// budget accounting are identical to a first judgment, and the launch
	// side uses it to tag the one-shot judge session launch_kind rejudge
	// instead of review (2026-11-06-automata-pages-redesign.md §12).
	Rejudge bool
	// Prompt, when set, is the whole judge prompt, used instead of the
	// generated guardrail prompt. The plan-review judge sets it: its reply
	// uses the same outcome/severity/summary/issues JSON, but it judges a
	// plan, not a unit.
	Prompt string
}

// AutomatonType (BL221 v6.2.0 Phase 4) is a registered automaton type.
// Well-known types are pre-registered; operators add custom types via the REST API.
type AutomatonType struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"` // CSS color for badges
}

// builtinTypes is the factory-default type registry.
var builtinTypes = []AutomatonType{
	{"software", "Software", "Feature development, bug fixes, refactoring", "#6366f1"},
	{"research", "Research", "Investigation, analysis, documentation", "#10b981"},
	{"operational", "Operational", "Deployments, infra changes, monitoring", "#f59e0b"},
	{"personal", "Personal", "Personal productivity and learning tasks", "#8b5cf6"},
}

// Manager is the public façade for the autonomous package.
type Manager struct {
	planRecheckMu sync.Mutex

	// archivedTaskCursor is the archived Automaton the last periodic pass
	// stopped at while releasing task work (worktree_cleanup_archived.go).
	// Guarded by mu.
	archivedTaskCursor string

	// mergeModel is the merge conflict model wiring (merge_run_facts.go).
	mergeModel atomic.Pointer[mergeModelWiring]

	// idRootsCfg is the live config the id check reads (id_alloc.go).
	idRootsCfg atomic.Pointer[idRootsSnapshot]

	// archiveSettings reads the autonomous.archive settings (manager_archive.go).
	// Guarded by mu.
	archiveSettings func() (enabled bool, retentionDays int)
	// taskRoutingBackendKnown reports whether an LLM backend is known to the
	// registry; nil skips the check (SetTaskRoutingBackendCheck).
	taskRoutingBackendKnown func(backend string) bool
	mu                      sync.Mutex
	// housekeepingRepairer feeds the housekeeping repairs read view. Guarded by mu.
	housekeepingRepairer *Repairer
	// gateRepairer is the gate repair engine (report/on) for failed gates.
	// Guarded by mu.
	gateRepairer *GateRepairer
	// refusalLedger records the refused Automaton steps the housekeeping
	// read view lists (refusal_ledger.go). Guarded by mu.
	refusalLedger *RefusalLedger
	// finishedWork holds the finished-work sweep findings the housekeeping
	// read view lists (finished_work_sweep.go). Guarded by mu.
	finishedWork *FinishedWorkSweep
	// laneUtilUsage supplies plan usage to LaneUtilization (lane_utilization.go).
	// Guarded by mu; nil means no usage is reported.
	laneUtilUsage LaneUtilizationUsageSource
	// mainCheckoutCheck decides whether an Automaton's ProjectDir is the
	// daemon's own repository main working tree (main_checkout_guard.go).
	// Guarded by mu; nil = the real stat-based check.
	mainCheckoutCheck func(prd *PRD) bool
	// Memory ceiling for verification script runs (verification_scope.go).
	// Guarded by mu; nil limits = uncapped.
	resourceLimits   *config.ResourceLimitsConfig
	resourceLimitsFn func() config.ResourceLimitsConfig

	packInputsFn PackInputsReader

	// workerProfileFn returns the live worker-profile settings (daemon-wide
	// name, role/kind defaults, user profiles). Read at every launch by
	// workerLaunchInput, so a settings change applies without a restart.
	// Guarded by mu; nil means nothing is configured.
	workerProfileFn   func() WorkerProfileSettings
	ceilingOverrideFn func(prd *PRD, t *Task) resources.Override
	// capacityWaitSpent is the queue time each task's current admission has
	// used against the capacity wait bound (capacity.go).
	capacityWaitSpent map[string]time.Duration
	// waitReqPools is the pool(s) a task is CURRENTLY waiting on, keyed by
	// task id. Seeded with the pools the operator's backend resolved to at
	// admit time and rewritten by a queued-mode retarget (requeueQueuedCapacity)
	// so the wait-reason annotator names the up-to-date pool after the holder
	// moved (capacity.go). Guarded by mu.
	waitReqPools map[string][]string
	cfg          Config
	store        *Store
	automations  *AutomationStore
	// projectLink is the project link backfill state (project_link_backfill.go).
	projectLink projectLinkBackfillState
	areas       workarea.Areas
	// Capability minimum-version enforcement (capability_requirements.go):
	// per-capability -> per-node enablement and flag state. Guarded by mu;
	// nil until EnableCapability/RecheckCapability first touch it.
	capabilityState map[string]map[string]capabilityNodeState
	repoCIWatch     *RepoCIWatchStore // repo CI watch records (head-of-main / tag runs): separate store, see repo_ci_watch_store.go
	pendingItems    *PendingItemStore // pending items (pending_item_store.go): registry of named work with no Automaton yet

	// pendingRefresh: file registry refresh state and last result (pending_item_refresh.go).
	pendingRefresh pendingRefreshState
	// supervisor watch (supervisor_watch_pass.go): the shared finding store,
	// the host/views the pass runs the checks through (wired by
	// cmd/datawatch), and the test seam that replaces the whole check run.
	// Guarded by mu, except supervisorWatchAlerted which owns its lock.
	supervisorWatch      *SupervisorWatchStore
	supervisorWatchProbe SupervisorWatchHostProbe
	// supervisorWatchTmux* keep the tmux_restart baseline across polls: the
	// pass builds a fresh host each poll, so the baseline the last poll
	// stored lives here. supervisorWatchTmuxCfg is the configured baseline
	// that seeded it; a change of the configured value reseeds.
	supervisorWatchTmuxBaseline string
	supervisorWatchTmuxCfg      string
	// supervisorWatchArchCache holds recent archived-unmerged branch checks,
	// so a poll does not re-run git for every archived record. Guarded by mu.
	supervisorWatchArchCache map[string]supervisorWatchArchivedCheck
	supervisorWatchNodes     SupervisorWatchNodeLister
	supervisorWatchSess      SupervisorWatchSessionLogger
	supervisorWatchLiveness  SupervisorWatchLivenessSource
	supervisorWatchFindings  func(cfg SupervisorWatchConfig, prds []*PRD) []SupervisorWatchFinding
	supervisorWatchAlerted   map[string]bool
	supervisorWatchStall     *StallDetector // priority_stall wake detector; lazily built, keeps per-blocker dedup across polls
	supervisorWatchAlertMu   sync.Mutex
	projectPolicyConcurrency func(*PRD) (int, bool) // project-policy tier of resolveTaskConcurrency: (value, true) when the operator set max_concurrent_tasks on the PRD's project, else (0, false); nil = tier unwired. Wire with config.ResolveProjectPolicy, whose Automaton > project > daemon precedence this lookup mirrors.

	// effectivePolicy is the three-tier policy resolver
	// (config.ResolveProjectPolicy), injected by the daemon with
	// SetEffectivePolicy; nil = unwired and every reader falls back to the
	// daemon's autonomous.* defaults. laneFillCaps is the floor of the
	// projects' lane_fill_* counts, (0,0) when unwired.
	effectivePolicy atomic.Pointer[PolicyFn]
	laneFillCaps    atomic.Pointer[laneFillPolicyCapFn]
	laneEngines     atomic.Pointer[LaneEngineCountFn]

	// Closed-outcome standing check state (closed_outcome_check.go).
	outcomeEnv     OutcomeCheckEnv
	outcomeLast    *OutcomeCheckReport
	outcomeAlerted map[string]bool

	dataDir string // 2026-10-07 — root for ScratchDir (PRD scratch artifacts), same root Store itself was opened under
	// mergePipeline is the merge_pipeline settings the post-ship merge-shadow
	// comparison reads version files and the registry file from; guarded by mu
	// and set with SetMergePipelineConfig (merge_shadow_compare_hook.go).
	mergePipeline config.MergePipelineConfig
	// mergeShadow is the autonomous.merge_shadow settings the finish-time shadow
	// merge reads its enabled switch and gate timeout from; guarded by mu and
	// set with SetMergeShadowConfig (merge_shadow_hook.go).
	mergeShadow config.MergeShadowConfig
	// judgeVerdictCache — per-commit judge verdict cache
	// (judge_verdict_cache.go): in-memory + JSON-persisted under the same
	// autonomous data directory as the PRD store, so a completed pass/block
	// verdict for a (commit, judge policy, rules) triple replays instead of
	// re-running the judge. Created in NewManager.
	judgeVerdictCache *JudgeVerdictCache
	// judgeVerdictCacheEnabled — live resolver for
	// autonomous.judge_verdict_cache_enabled (wired in cmd/datawatch/main.go);
	// nil = read the manager's Config at call time. Guarded by mu.
	judgeVerdictCacheEnabledFn func() bool
	// remoteReapSettingsFn — live resolver for the autonomous.remote_reap
	// settings (enabled, retention whole days), wired by cmd/datawatch with
	// SetRemoteReapSettings; nil = read the defaults (disabled, 30 days).
	remoteReapSettingsFn RemoteReapSettingsFunc
	// hostLoadStatusFn — read-only snapshot of the daemon's host load check
	// (host_load.go): wired by cmd/datawatch with SetHostLoadProvider so
	// Status() carries it into the autonomous status (GET
	// /api/autonomous/status, returned verbatim by the autonomous_status
	// MCP tool). Guarded by mu. Nil = the check is not wired.
	hostLoadStatusFn func() HostLoadStatus
	templates        *TemplateStore // dedicated template store
	decompose        DecomposeFn
	guardrail        GuardrailFn
	// guardrailClassify gates generative guardrail outcomes in classify mode.
	guardrailClassify *guardrailClassify
	// scopeBreadth is the scope-breadth classifier call site (nil = off).
	scopeBreadth *scopeBreadth
	planReview   PlanReviewFn // pre-approval plan review (see plan_review.go); nil = degraded 'skipped' verdicts
	// sessionTags counts the sessions carrying a tag, for the delete-in-use
	// check (tags.go). Wired by the server; nil = Automata only.
	sessionTags SessionTagCounter
	// placementTagsSink persists the placement tags the executor writes into
	// a session's system tags (placement_tags.go); wired by the daemon.
	// nil = placement tags are not applied.
	placementTagsSink SystemTagsSink
	// placementTagsSettings returns the tags.placement config block on every
	// use, so an operator edit takes effect on the next placement. nil =
	// placement tags are not applied.
	placementTagsSettings func() config.PlacementConfig
	// placementPeerSource names the federated peer a placed task runs on, for
	// the peer axis of the placement tags (placement_tags_peer.go). Wired by
	// the peer placement build; nil = the peer name comes from the placement
	// record only, which is correct for today's local-only placements. The
	// value is always an explicit peer name — never a DNS, IP or hostname
	// inference (see PeerSource).
	placementPeerSource PeerSource
	// inheritedTagReader reads the system tags of a PRD's sessions, backing
	// the inherited_tags read field (placement_tags_inherit.go). Wired by
	// the daemon; nil = no inherited tags.
	inheritedTagReader SessionSystemTagReader
	// tagSweepSessions backs the tag sweep's session pass (tag_sweep.go):
	// it lists every Automata-owned session (live and archived) and writes
	// each one's re-derived object system tag. Wired by the daemon; nil =
	// the sweep examines no sessions (the object passes still run).
	tagSweepSessions TagSweepSessionStore
	// tagEventFn receives tag registry and assignment changes (tags_events.go).
	// Wired by the server; nil = no tag events. Guarded by mu.
	// defect intake (defect_intake.go): the DefectIntake implementation; the
	// name of the Automation that takes kind-bug filings lives in
	// m.cfg.DefectIntakeAutomation (autonomous.defect_intake_automation).
	// Guarded by mu.
	tagEventFn    func(TagEvent)
	tagRecordHook func()
	// tagRepairMu allows one tag repair at a time (tags_repair.go).
	tagRepairMu  sync.Mutex
	defectIntake DefectIntake
	defectFiled  func(Defect)
	// autoTagsDaemon supplies the daemon-level autonomous.auto_tags block
	// that the engine-tag sync resolves against (auto_tags.go). Wired by
	// the server at call time so a live config change takes effect on the
	// next sync; nil = the block's defaults (auto tagging on). Guarded by
	// mu.
	autoTagsDaemon func() config.AutoTagsConfig

	coordinator *Coordinator // set by Coordinator.Start; nil until then
	// mergeRunStore is the merge pipeline run history, opened on first use.
	mergeRunStore *MergeRunRecords
	// mergeLockStore is the per-repository merge lock store, opened on first
	// use by MergeLocks.
	mergeLockStore *MergeLocks

	// Cleanup status (cleanup_status.go) — the in-memory + persisted
	// record of the two safety-net passes and their disk readings.
	// Owns its own lock; never guarded by mu. Created in NewManager;
	// nil only for hand-rolled test Managers.
	cleanupStatus *cleanupStatusRecorder

	// Daily pending-branch alert (unlanded_alert.go) — the persisted
	// last-alerted day. Owns its own lock; created in NewManager; nil only
	// for hand-rolled test Managers. unlandedAlertList replaces the branch
	// listing in tests (nil = UnlandedWork).
	unlandedAlert     *unlandedAlerter
	unlandedAlertList func(context.Context) ([]UnlandedBranch, error)

	// safeDeleteCache is the short-lived cache in front of
	// MergeSafeToDelete (merge_safe_delete_cache.go). Guarded by mu;
	// created lazily on first use, or wired directly in tests.
	safeDeleteCache *safeDeleteCache

	// pairingLogged records each pairing warning already written to the
	// daemon log, so a config set does not repeat a warning it logged before.
	pairingLogged map[string]bool

	// BL451 — per-PRD count of executor-owned saves (savePRDOwn), so the
	// completion rollup can discount its own Rev bumps. Guarded by mu.
	ownSaves map[string]int

	// savePRDHook is a test seam: when non-nil, savePRDOwn persists through
	// it instead of m.store.SavePRD, so a test can force a save failure.
	// Production never sets it.
	savePRDHook func(*PRD) error

	// placementAskParkedHook is a test seam: placementAsk calls it with the
	// question id once an attempt has raised or joined the placement ask and
	// is about to wait for the answer. Set before the Manager is used;
	// production never sets it.
	placementAskParkedHook func(questionID string)

	// mergeResolveFn / mergeVerifyFn are the model and the verification the
	// task merge uses for a conflict the mechanical pass cannot settle
	// (task_merge.go). Guarded by mu. Nil means no model resolution.
	mergeResolveFn MergeResolveFn
	mergeVerifyFn  MergeVerifyFn

	// loopFired (loop_rescue.go) — loop-rescue fires-once dedup: keys are
	// sessionID + \x00 + LoopFinding.Key(); a (session, finding) pair
	// already rescued must not re-fire on later polls (no re-record,
	// re-emit, re-send, or re-stop). Guarded by mu.
	loopFired map[string]bool

	// BL427 — in-process lifecycle event dispatcher (lifecycle_event.go).
	// Has its own lock; never guarded by mu. lifecycleHost is
	// os.Hostname, cached once.
	lifecycle     *lifecycleDispatcher
	lifecycleHost string
	lifecycleOnce sync.Once
	// lifeHistory records recent lifecycle events for the subscription
	// preview (lifecycle_history.go).
	lifeHistory lifecycleHistory
	// BL427 (phase 5) — receiving side of peer forwarding; nil until
	// SetForwardReceive. Read on every forwarded envelope (lifecycle_forward_receive.go).
	forwardRecv  atomic.Pointer[ForwardReceiveConfig]
	forwardInbox atomic.Pointer[inboundq.Queue]

	// Holder-name resolver (capacity_titles.go) — lazily created, one shared
	// title snapshot so a whole capacity response resolves in one store read.
	holderResolverOnce sync.Once
	holderResolver     *TitleResolver

	// BL221 (v6.2.0) Phase 3 — scan framework
	graderFn     scan.GraderFn
	ruleEditorFn scan.RuleEditorFn
	scanResults  sync.Map // prdID → *scan.Result

	// scan_fix_loop.go — the executor the scan-fix loop's run step
	// uses; nil until SetFixLoopRun wires the real spawn/verify pair
	// (HTTP API), after which the fallback is status-only.
	fixLoopRun FixLoopRunFn

	// BL406 Phase 4 — injectable so tests can fake the GitHub call
	// without shelling out to the real `gh` binary (that layer already
	// has its own direct unit tests in internal/git). nil means "use
	// the real git.Resolve" — see fireUpstreamIssueActions.
	gitProviderFn func(kind string) git.Provider

	// ci-watch completion guardrail seams (see ci_watch.go). Guarded by
	// mu like guardrail. nil/zero means "use the real implementation":
	// ciGitFn → defaultCIGit, ciGitSHAFn → defaultCIGitSHA, ciRunsFn →
	// defaultCIRuns, ciRerunFn →
	// defaultCIRerun, ciPollInterval → 30s, ciFollowUpDelay → the
	// ci-watch timeout (ciWatchTimeout). Injectable so tests never shell
	// out to the real git/gh binaries or wait real minutes.
	ciGitFn         func(ctx context.Context, projectDir string) (headSHA, originURL string, pushed bool, err error)
	ciGitSHAFn      func(ctx context.Context, projectDir, sha string) (originURL string, pushed bool, err error)
	ciRunsFn        func(ctx context.Context, ownerRepo, sha string) ([]CIWatchRun, error)
	ciRerunFn       func(ctx context.Context, ownerRepo string, runID int64) error
	ciPollInterval  time.Duration
	ciFollowUpDelay time.Duration

	// repo CI watch (head-of-main / tag release runs) seams (see
	// repo_ci_watch_runs.go and repo_ci_watch_poll.go), same pattern as
	// the ci-watch seams above: guarded by mu, nil = use
	// the real implementation (repo_ci_watch_runs.go):
	// repoCIFetchFn  → defaultRepoCIFetch,
	// repoCIOriginFn → defaultRepoCIOrigin,
	// repoCIHeadFn   → defaultRepoCIHead,
	// repoCITagsFn   → defaultRepoCITags,
	// repoCIPeelFn   → defaultRepoCIPeel,
	// repoCIRunsFn   → defaultRepoCIRuns,
	// repoCIJudgeFn  → repoCIJudgeCall (ci_watch.go),
	// repoCIAncestorFn → defaultRepoCIAncestor (repo_ci_watch_actions.go),
	// repoCICancelFn   → defaultRepoCICancel,
	// repoCIRerunFn    → defaultCIRerun (ci_watch.go),
	// repoCIDeleteFn   → defaultRepoCIDelete.
	// securityFailureLogFn → defaultSecurityFailureLog (security_failure_pass.go).
	// Injectable so the poll pass never shells out to the real git/gh
	// binaries, never calls a real judge, and never writes to GitHub in
	// tests (cancel, rerun and delete are all GitHub writes).
	repoCIFetchFn    func(ctx context.Context, repoDir string) error
	repoCIOriginFn   func(ctx context.Context, repoDir string) (string, error)
	repoCIHeadFn     func(ctx context.Context, repoDir string) (string, error)
	repoCITagsFn     func(ctx context.Context, repoDir string) ([]string, error)
	repoCIPeelFn     func(ctx context.Context, repoDir, tag string) (string, error)
	repoCIRunsFn     func(ctx context.Context, ownerRepo, sha string) ([]RepoCIWatchRun, error)
	repoCIJudgeFn    func(ctx context.Context, repoPath, label string) (GuardrailVerdict, error)
	repoCIAncestorFn func(ctx context.Context, repoDir, older, newer string) bool
	repoCICancelFn   func(ctx context.Context, ownerRepo string, runID int64) error
	repoCIRerunFn    func(ctx context.Context, ownerRepo string, runID int64) error
	repoCIDeleteFn   func(ctx context.Context, ownerRepo string, runID int64) error
	// repoCIGitHosts are the configured git.hosts entries. A watched
	// repository whose origin resolves to one of them is polled through
	// the host CI facade (git.LatestRuns) instead of gh run list; see
	// repo_ci_watch_host.go. Empty means every repository takes the gh
	// path. repoCIHostRunsFn is the host-call seam (nil → git.LatestRuns).
	repoCIGitHosts   []git.GitHostConfig
	repoCIHostRunsFn func(ctx context.Context, host git.GitHostConfig, repo, ref string) ([]git.CIRun, error)
	// securityFailureLogFn — the failed-run log source of the security
	// failure pass. nil → defaultSecurityFailureLog (gh run view
	// <runID> --log-failed); tests inject a canned log instead of
	// shelling out to the real gh binary.
	securityFailureLogFn func(ctx context.Context, ownerRepo string, runID int64) (string, error)

	// BL406 Phase 5 — nil until BL405 Phase 8 wires real CouncilProfile
	// support; resolveGuidedModeSource falls "council" back to
	// "operator" while this is nil, rather than silently skipping the
	// gate. Signature intentionally loose (consensus decision as a
	// bool + free-form note) since the real CouncilProfile type
	// doesn't exist yet — this is a placeholder seam, not a finished
	// contract.
	councilApprovalFn func(ctx context.Context, prd *PRD, t *Task) (approved bool, note string, err error)

	// B165 — boot-resume gate bookkeeping (boot_resume_gate.go).
	// bootResumeReport: append-only log of every boot-resume decision
	// (resumed or parked) since Manager construction; guarded by mu.
	// Surfaced on LoopStatus.BootResume + Manager.BootResumeReport.
	// alertFn: operator-alert hook fired when boot-resume parks a PRD;
	// wired in main.go to the daemon's alert store, nil = log-only.
	bootResumeReport []BootResumeEntry
	alertFn          func(alerts.Notice)

	// BL221 (v6.2.0) Phase 4 — type registry
	typesMu sync.Mutex
	types   []AutomatonType

	// BL303 S2 — guardrail library + skill guardrail loader
	guardrailLibMu sync.RWMutex
	guardrailLib   []GuardrailEntry
	skillsDir      string // path to ~/.datawatch/skills (injected from main.go)

	// v5.26.19 — F10 profile resolver for PRD profile validation.
	// Injected from main.go so internal/autonomous stays free of
	// internal/profile dependencies. Nil = profile attachment skips
	// validation (operator gets an unchecked profile name).
	profileResolver ProfileResolver

	// BL244 — plugin session injection. When set, called with the PRD's
	// Type before each task spawn; non-empty result is forwarded in
	// SpawnRequest.ContextPrepend. Nil = no plugin context injected.
	contextFn func(prdType string) string

	// sessionKillerFn — when set, Cancel calls this for each task
	// session that is still running at the time of cancellation.
	// Injected from main.go to avoid a circular import on session.Manager.
	// caller names the code path that ends the session; reason says why, with
	// the numbers that path measured. The daemon records both on the session.
	sessionKillerFn func(sessionID, caller, reason string) error

	// bootPassMu lets one of the two boot passes (reconcileStuckTasks and the
	// resume pass) act at a time. bootResumed, guarded by it, holds the Automata
	// the resume pass took: reconcileStuckTasks leaves those to it, so it never
	// writes over an attempt their executor has started.
	bootPassMu  sync.Mutex
	bootResumed map[string]bool

	// sessionAliveFn — when set, reconcileStuckTasks uses it to skip
	// tasks whose session is still running (B90). Nil = conservative:
	// all stuck tasks are failed regardless of session state.
	sessionAliveFn func(sessionID string) bool
	sessionLostFn  func(sessionID string) (bool, error)
	// sessionContextTokensFn — when set, a retry after a verifier failure reads
	// the previous session's context size through it to decide resume (see
	// retry_resume_flow.go). Nil = size unknown.
	sessionContextTokensFn func(sessionID string) int
	// sessionListerFn — when set, reconcileStuckTasks looks for a live session
	// belonging to a task with an empty or dead session link before resetting it.
	sessionListerFn func() []SessionInfo
	// launchDraining, when set, holds every task that has not started yet at
	// the door of executeOne, so a restart drain lets running tasks finish
	// without new ones starting. See restart_policy.go.
	launchDraining atomic.Bool
	// stopping is set once the daemon begins to stop. See BeginShutdown.
	stopping atomic.Bool
	// runningGates is the set of final gate checks running now; see
	// running_gates.go.
	runningGates runningGateRegistry
	// worktreeDirtyFn — the worktree guard's uncommitted-changes check.
	worktreeDirtyFn func(dir string) (bool, error)
	// sessionLastOutputFn — when set, the boot-resume age gate counts a live
	// worker session's last output time as PRD activity. Nil = liveness only.
	sessionLastOutputFn func(sessionID string) (time.Time, bool)
	// sessionOutputFn — when set, boot-resume reads a dead session's recorded
	// output to find a completion marker written while the daemon was down.
	sessionOutputFn func(sessionID string) (output string, ok bool)
	// sessionAgentStartedFn — when set, boot-resume adopts a live session only
	// if its agent has started; a live bare shell is ended and its task reset.
	// Nil = adopt on alive (the pre-gate behaviour).
	sessionAgentStartedFn func(sessionID string) bool
	// sessionWaitFn — when set, executeOne waits on an adopted session through
	// it; nil falls back to polling sessionAliveFn.
	sessionWaitFn func(ctx context.Context, w AdoptedWait) error
	// sessionStartCheckFn — when set, the wait on an adopted session is held to the
	// start-confirm bound (sessionStartLimit); nil keeps the plain adopted wait.
	sessionStartCheckFn NewStartCheckFn
	// sessionStateFn — the session state the start-confirm bound reads; "" means
	// the bound does not apply to that session. Used only with sessionStartCheckFn.
	sessionStateFn func(sessionID string) string
	// sessionStartLimit — the start-confirm bound, the same value the worker
	// wait loop uses. <= 0 disables the bound.
	sessionStartLimit time.Duration
	// sessionLastLifeFn — the session's last evidence of life, which anchors the
	// adopted start-confirm window. Optional; nil measures from the task's launch.
	sessionLastLifeFn func(sessionID string) time.Time
	workSessions      sessionfacts.Sessions
	// decomposeSessionsFn lists live planning sessions linked to a PRD.
	decomposeSessionsFn func(prdID string) []string
	// planningReattachFn starts a reader on a planner session that survived a
	// daemon restart (see SetPlanningReattachFn). Nil means no reader can be
	// attached, so boot-resume falls back to resetting planning to draft.
	planningReattachFn func(prdID, sessionID, outputFile string)

	// verifierReattachFn is called for a verifying task whose live verifier
	// session survived the daemon restart (see SetVerifierReattachFn): it
	// attaches a waiter to that session and its result file. It must return
	// promptly and do no waiting. Nil means no waiter is attached — the task
	// is still kept verifying with the live session (no reset, no retry).
	verifierReattachFn func(prdID, taskID, sessionID string)

	// verifierVerdictFile reads the persisted verdict result file left by the
	// task's last verifier run (see SetVerifierResultReader): the verdict if
	// the file exists and parses, plus false when there is nothing parseable.
	// Nil (the default) means "no persisted verdict to consume".
	verifierVerdictFile func(prdID, taskID string) (*VerificationResult, bool)

	// Cost sources (see automation_cost.go): the spend ledger and the
	// per-session lifetime total used when a window predates the ledger.
	costLedger   *BudgetLedger
	sessionTotal func(sessionID string) (usd float64, llm string, ok bool)

	// autoBudget evaluates Automation and member budget policies (see
	// automation_budget.go); nil means no policy is enforced.
	autoBudget *AutomationBudget
	// autoBudgetPoll is how often a task held by an Automation budget
	// re-checks the hold (see automation_budget_admit.go); zero means the
	// default.
	autoBudgetPoll time.Duration

	// pauseGate is the read side of the operator pause service (see
	// pause_gate.go); nil means nothing is ever paused. pausePoll is how often
	// a task held by a pause re-checks it; zero means the default.
	pauseGate pause.Gate
	pausePoll time.Duration
	// mergeHoldBack is the failure backoff of each Automaton's merge hold pass
	// (merge_hold.go), keyed by Automaton id and guarded by mu.
	mergeHoldBack map[string]*mergeHoldBackoff
	// planOrigins records who started each planning call in flight
	// (planning_gate.go).
	planOrigins planOrigins
	// planRuns numbers the planning runs (planning_current_run.go).
	planRuns planRuns
	// attemptTimes holds the queue wait and verify time of each task's
	// current attempt (failure_escalation_attempts.go).
	attemptTimes attemptTimes

	// Capacity admission (see capacity.go).
	capacity     *capacity.Ledger
	capAudit     *CapacityAudit // admission wait/release audit recorder (nil drops)
	capacityKeys CapacityKeysFn
	// capacityChoices lists the candidate compute nodes of a backend+model
	// when its LLM entry pools two or more (nil = single-node behaviour).
	capacityChoices CapacityChoicesFn
	// capacityAlternates lists the other allowed backend+model pairs a task may
	// fall through to (see Config.CapacityFallthrough); fallthroughs records the
	// pair each fallen-through task was admitted on, keyed by task id.
	capacityAlternates CapacityAlternatesFn
	fallthroughs       map[string]CapacityAlternate
	// sessionNode names the compute node an adopted session runs on.
	sessionNode SessionNodeFn
	// sessionBackend reads the backend and model a resumed session really runs.
	sessionBackend SessionBackendFn
	// adoptMismatchAlerted records the task+session pairs already alerted for a
	// backend mismatch, so repeated adoptCapacity calls raise one alert.
	adoptMismatchAlerted map[string]bool
	// entryNodes counts the compute nodes an LLM entry lists (nil = unknown).
	entryNodes EntryNodesFn
	entryKind  EntryKindFn
	// sessionEndpoint reads the endpoint a session was placed on, for logging.
	sessionEndpoint SessionEndpointFn
	// piDefaultModel reports the provider-qualified model a pi-family launch
	// of a backend falls back to (nil = no provider known). See model_qualify.go.
	piDefaultModel PiDefaultModelFn
	// nodeLoad makes a worker's model resident on the node its lease was
	// granted on; nodeAlerts receives the error when that fails. Both are nil
	// until SetNodeLoad wires them (single-node entries never use them).
	nodeLoad   NodeLoader
	nodeAlerts NodeLoadAlerts
	// placementAdvisor supplies the placement planner's verdict and the live
	// missing_model policy, applied by the load gate before a worker's model
	// is loaded (nil = gate skipped; see placement_admission.go).
	placementAdvisor PlacementAdvisor
	// cooldownUntilFn reports when the BL30 global cooldown ends (zero when
	// none is active); waitClock is the time source for the spawn-wait loop
	// (nil = wall clock). Both are set via capacity.go.
	cooldownUntilFn func() time.Time
	waitClock       capacity.Clock

	// backoff is the per-backend usage back-off registry, shown in the
	// autonomous status (nil = none wired).
	backoff *Backoff
	// patternsFn reports the rate-limit pattern fingerprint and staleness
	// shown in the usage_backoff status (nil = not wired).
	patternsFn PatternsStatusFunc
	// budgetsFn reports the per-LLM dollar budget states shown in the
	// autonomous status (nil = not wired).
	budgetsFn BudgetsStatusFunc

	// sessionDeleteFn — when set, called after a task reaches a terminal
	// state (completed/failed/cancelled) to remove the ephemeral executor
	// session from the session list. Nil = sessions remain as killed entries.
	sessionDeleteFn func(sessionID string)

	// memorySeedFn (BL386 Phase 1) — when set, called after each spawn
	// when the PRD's MemorySeedConfig.Enabled=true. Seeds session-local
	// from applicable scopes. Nil = seeding silently skipped.
	memorySeedFn func(ctx context.Context, sessionID, prdID, storyID, projectDir string, cfg MemorySeedConfig) error

	// memoryHarvestFn (BL386 Phase 2) — when set, called after each task
	// reaches TaskCompleted when the PRD's MemoryHarvestConfig.Enabled=true.
	// Promotes session-local memories to story-shared or prd-shared.
	// Nil = harvest silently skipped.
	memoryHarvestFn func(ctx context.Context, sessionID, prdID, storyID, projectDir string, cfg MemoryHarvestConfig) error

	// auditFn — when set, called for audit-worthy autonomous events
	// (today: autonomous_file_drift_detected). Wired from main.go to the
	// operator audit log so the event lands in both JSON-lines and CEF.
	// Guarded by mu. Nil = audit silently skipped.
	auditFn func(action string, details map[string]any)
	// verifierHost — session/lease access for the startup verifier
	// reconcile. Guarded by mu. Nil = reconcile skipped.
	verifierHost VerifierHost
	// judgeHost — session/lease access for the startup guardrail-judge
	// reconcile. Guarded by mu. Nil = reconcile skipped.
	judgeHost JudgeHost
	// judgeAdopts records which guardrail-judge session was adopted for each
	// unit at startup, so a repeated reconcile adopts it as a no-op. Guarded
	// by mu.
	judgeAdopts map[string]string
	// judgeReattachFn — the waiter attach for a guardrail-judge session
	// that survived a daemon restart (SetJudgeReattachFn): fn(prdID, inv,
	// sessionID) returns promptly; the daemon's background waiter hands
	// the collected verdict back with ConsumeJudgeResult. Guarded by mu.
	// Nil — no attach mechanism (the judge run's daemon-side session
	// adoption handles a surviving session instead).
	judgeReattachFn func(prdID string, inv GuardrailInvocation, sessionID string)
	// judgeResultReader — reads a surviving, still-unrecorded
	// guardrail-judge result file for (prdID, inv) as
	// (*GuardrailVerdict, bool) (SetJudgeResultReader). Guarded by mu.
	// Nil — nothing to consume.
	judgeResultReader func(prdID string, inv GuardrailInvocation) (*GuardrailVerdict, bool)
	// judgeWaiters — per-(PRD, unit) channels the guardrail flow selects
	// on while a re-attached judge's verdict is pending (ConsumeJudgeResult);
	// guarded by judgeWaitMu, not mu (it is held across waits).
	judgeWaiters map[string]chan *GuardrailVerdict
	judgeWaitMu  sync.Mutex

	// orphanSeen records when the orphan sweep first saw each unbound worker
	// session; orphanNow is the sweep's clock (nil = time.Now). Guarded by mu.
	orphanSeen map[string]time.Time
	orphanNow  func() time.Time
	// orphanFormLogged records that the orphan sweep's session-id form
	// self-check has logged its one mismatch line. Guarded by mu.
	orphanFormLogged bool

	// stuckSeen records, per PRD, when the stuck-running watchdog first saw it
	// running with every task terminal and nothing live; stuckRefired marks the
	// PRDs whose rollup it has already re-fired once. stuckRefireFn re-launches
	// the rollup the way boot-resume does and stuckExecLiveFn reports a live
	// executor for a PRD; both are wired by API.SetExecutors. The watchdog
	// reads the orphan sweep's clock (orphanNow). Guarded by mu.
	stuckSeen       map[string]time.Time
	stuckRefired    map[string]bool
	stuckRefireFn   func(prdID string) (started bool, err error)
	stuckExecLiveFn func(prdID string) bool

	// condActive records which condition events (lifecycle_emit_condition.go)
	// currently hold, keyed by kind and Automaton, so a condition that stays
	// true emits once. Guarded by condMu.
	condMu     sync.Mutex
	condActive map[string]bool
	// capWaits holds the current capacity-wait episodes (lifecycle_emit_capacity_burn.go), guarded by condMu.
	capWaits map[string]*capacityWaitEpisode

	// sessionContinueFn — design §6.ii: sends a "resume" prompt to a parked
	// worker session after an await-external cycle re-admits it. Optional.
	sessionContinueFn func(sessionID string) error

	// treeLockBox — task ID → pointer to the executor's task-tree-lock
	// release closure, so an await-external cycle can release the lock while
	// the task waits (tree fully pushed) and re-claim it on re-admission.
	treeBoxMu   sync.Mutex
	treeLockBox map[string]*func()

	// sessionContinueLineFn — sends one given line to a parked worker
	// session; the question resume of the coordinator tick uses it so the
	// prompt can carry the operator's decision. Optional. Guarded by mu.
	sessionContinueLineFn func(sessionID, line string) error

	// heldAnswerPaths, when set, stands in for the review, control and
	// resume paths held-question answers route through (ProcessHeldAnswer);
	// tests fake them behind the real held states. Read under mu.
	heldAnswerPaths *heldAnswerPaths

	// questionTick is the in-flight guard and wait group of the coordinator
	// tick's question resumes (question_tick.go).
	questionTick questionTickState

	// alertSink — operator-facing alert callback (level, title, body).
	// Guarded by mu. Nil = alerts silently skipped. It returns the id of
	// the alert it recorded ("" when it cannot name one) so an emitter
	// raising a warning alongside the alert can link the event to it.
	alertSink alerts.Sink
	// planWarn is nil until the unlinked-Automaton warning is wired. Guarded by mu.
	planWarn *planLinkWarning
	// resumes are the resumes of worker sessions under way (resume_slot.go).
	// It has its own lock.
	resumes resumeBook
	// notices are the delivery notices the sink has not taken yet
	// (delivery_notices.go). It has its own lock.
	notices noticeBox

	// daemonRulesTextFn — the daemon's session- and config-dependent
	// rules-file blocks for a directory (SetDaemonRulesTextFn). Guarded
	// by mu. Nil = none known.
	daemonRulesTextFn func(dir string) []string

	// nodeUnresponsive counts consecutive model-unresponsive failures per node.
	nodeUnresponsive *nodeUnresponsiveCounter

	// releaseSizeModes holds per-project release size approval overrides
	// written by the release CI fall-back (release_ci_fallback.go), keyed
	// by releaseSizeModeKey. Guarded by mu.
	releaseSizeModes map[string]string

	// modelHostCheck and modelRoutingSettings feed the pin-time model
	// check (model_route.go). Guarded by mu. A nil check lets every pin
	// through; nil settings read as the defaults.
	modelHostCheck       ModelHostCheckFn
	modelRoutingSettings func() ModelRoutingSettings

	// decisionStore and decisionGateCfg feed the decision gate
	// (decision_gate_hold.go). Guarded by mu. A nil store reads as no
	// decisions on file; a nil config function leaves the gate off.
	decisionStore   *QuestionStore
	decisionGateCfg func() config.AutonomousQuestionsConfig

	// planningFailure holds the planning failure alert and question state
	// (planning_failure.go); its zero value is ready to use.
	planningFailure planningFailureState

	// branchRefreshGitRunner replaces the production git runner of the
	// between-task branch refresh (branch_refresh.go); nil uses git.
	// Guarded by mu.
	branchRefreshGitRunner MergeGitRunner

	// requestWatchCfg reads the live autonomous.request_watch block and
	// requestWatchEpisodes holds, per watched session, the key of the
	// no-progress episode already alerted and asked about
	// (request_watch_question.go). Guarded by mu. A nil function reads the
	// defaults.
	requestWatchCfg      func() config.RequestWatchConfig
	requestWatchEpisodes map[string]string
	// decisionRecords keeps decision records and their queue questions in
	// step (decision_record_sync.go). Guarded by mu. Nil = no decision
	// records wired; the coordinator tick then skips its reconcile.
	decisionRecords *DecisionRecords

	// archivedUnmergedGit is the read-only git runner of the archived-unmerged
	// finder and carry-forward (archived_unmerged.go); nil uses git. Guarded by mu.
	archivedUnmergedGit MergeGitRunner
	// mergeStateCache short-caches the derived merge_state per record
	// (merge_state_view.go); mergeStateCacheWindow is the lifetime. Guarded by mu.
	mergeStateCache       map[string]mergeStateCacheEntry
	mergeStateCacheWindow time.Duration

	// mergedFinishGit is the read-only git runner of the merged-branch finish
	// check (merged_branch_finish.go); nil uses NewMergeGitRunner.
	mergedFinishGit MergeGitRunner

	// attemptClock — the time source for failure escalation attempt records
	// and review holds (attemptNow). Nil reads the wall clock; tests inject a
	// fake so attempt durations are exact. Set before the Manager runs.
	attemptClock func() time.Time

	// now — the time source for operator holds (hold.go). Nil reads the
	// wall clock; tests inject a fake so hold times are exact.
	now func() time.Time

	// synthesizeFn — test seam for the rules review rollup's corrective
	// work creation. Nil uses synthesizeCorrectiveWork.
	synthesizeFn func(prd *PRD, verdict GuardrailVerdict, targetStoryID string) (*Story, *Task, error)

	// gitPushConfigFn — when set, returns the daemon's live push-on-complete
	// settings (git.push_on_complete, git.push_remote). Read on every use of
	// effectivePushPolicy so a runtime config change applies without restart.
	// Guarded by mu. Nil = daemon values unavailable (defaults apply).
	gitPushConfigFn func() (policy, remote string)

	// gitScanPolicyFn — when set, returns the daemon's live pre-push secret
	// scan policy (git.secret_scan: mode, detectors, allow-lists). Read on
	// every push attempt so a runtime config change applies without restart.
	// Guarded by mu. Nil = the daemon did not wire it (scan policy off).
	gitScanPolicyFn func() git.SecretScanPolicy

	// secretScanAuditFn — when set, reports one security-relevant scanned
	// push to the operator audit log (audit.NewSecretScanSink over the
	// daemon's audit log, shared with the session manager): a shadow-mode
	// finding report or an enforce-mode refusal, redacted fields only (see
	// recordPushOutcome in git_push_state.go). Guarded by mu. Nil = no
	// audit emission (state, decisions and alerts are unchanged).
	secretScanAuditFn audit.SecretScanReporter

	// driftGit — git runner for checkForeignFileDrift's committed-file
	// lookup. nil means defaultDriftGitRunner; tests inject a counting
	// fake.
	driftGit driftGitRunner

	// genArt — change-record and generated-artefact wiring
	// (generated_artefacts.go). The zero value is dormant.
	genArt generatedArtefactState

	// startedAt is when this Manager (the daemon) was constructed; the gate
	// path uses it to tell a restart-killed gate from a real failure.
	startedAt time.Time

	// taskCommit — commits a task's leftover files when the uncommitted-work
	// check rescues them. nil means DefaultTaskCommit; tests inject a fake.
	taskCommit TaskCommitFn

	// discardFiles — removes the files an operator chose to discard from an
	// uncommitted-work hold. nil means defaultDiscardFiles; tests inject a fake.
	discardFiles discardFilesFn

	// memoryVerifierFn (BL387 Phase 1a) — when set, called once per verification
	// issue after verify() returns !OK. Writes the issue to prd-shared scope so
	// retry tasks can seed from it. Nil = verifier writes silently skipped.
	memoryVerifierFn func(ctx context.Context, prdID, projectDir, content, role string) error

	// memoryScopeSeedFn (BL387 Phase 1b) — when set, called in recurseChildPRD
	// after the child PRD is created and before it is decomposed. Copies the
	// parent's prd-shared memories into the child's prd-shared scope.
	// Nil = child-PRD inheritance silently skipped.
	memoryScopeSeedFn func(ctx context.Context, fromPRDID, toPRDID, projectDir string, maxEntries int) error

	// memoryContextFn (BL387 Phase 2a) — when set, called before building the
	// decomposer prompt. Returns a formatted markdown block of relevant prior
	// context from project-shared memory. Empty return = no injection.
	// Nil = context enrichment silently skipped.
	memoryContextFn func(ctx context.Context, projectDir, query string, topK int) (string, error)

	// decisionModelFn and decisionTimeout back the decision assistant: the
	// model call (nil = unreachable, every decision escalates) and its per-call
	// timeout (zero = DefaultDecisionModelTimeout).
	decisionModelFn func(ctx context.Context, backend, model, prompt string) (string, error)
	// supervisorModelJobs are the supervisor loop's model jobs (see supervisor_loop_models.go).
	supervisorModelJobs *supervisorloop.ModelJobs
	decisionTimeout     time.Duration

	// memoryCrossSeedFn (BL387 Phase 2b) — when set, called at PRD first-run
	// for each entry in MemorySeed.FromPRDs. Seeds the referenced PRD's
	// prd-shared into this PRD's prd-shared. Nil = cross-PRD seeding skipped.
	memoryCrossSeedFn func(ctx context.Context, fromPRDID, toPRDID, projectDir string, maxEntries int, roleFilter []string) error

	// memoryReportFn (BL387 Phase 3) — when set, called asynchronously when a
	// PRD reaches PRDCompleted. Returns a markdown summary of the prd-shared
	// memory scope; the result is stored on PRD.MemoryReport. Nil = no report.
	memoryReportFn func(ctx context.Context, prdID, projectDir string) (string, error)

	// memoryReportWG (BL387 Phase 3) tracks in-flight memory-report goroutines
	// so a caller (today: tests) can deterministically wait for the report to
	// be fully written — reportFn ran AND the PRD mutation + SavePRD completed —
	// before asserting or tearing down. A WaitGroup is self-synchronizing; it
	// is not additionally guarded by mu.
	memoryReportWG sync.WaitGroup

	// progressSnaps records the daily and milestone progress snapshots; nil
	// until EnableProgressSnapshots. progressSnapWG tracks in-flight milestone
	// goroutines so tests can wait for them. progressSnaps is guarded by mu,
	// the WaitGroup is self-synchronizing.
	progressSnaps  *ProgressSnapshotRunner
	progressSnapWG sync.WaitGroup

	// loop state
	ctx    context.Context
	cancel context.CancelFunc
	status LoopStatus

	// projectRoots returns the allowed project roots for request-supplied
	// directories (nil = none). projectRootsMu guards it on its own so a
	// check never waits on (or deadlocks with) mu.
	projectRoots   func() []string
	projectRootsMu sync.RWMutex
}

// ProfileResolver lets Manager validate that named F10 project +
// cluster profiles exist before attaching them to a PRD. Implemented
// by main.go which has access to internal/profile's stores.
type ProfileResolver interface {
	HasProjectProfile(name string) bool
	HasClusterProfile(name string) bool
}

// SetProfileResolver wires the profile-existence-check indirection
// (v5.26.19). Nil disables validation — operators can attach
// arbitrary profile names but the executor will fail at run time if
// the profile turns out not to exist.
func (m *Manager) SetProfileResolver(r ProfileResolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profileResolver = r
}

// SetHostLoadProvider (host load check, host_load.go) wires the daemon's
// read-only snapshot of the host load check — effective mode, last load
// reading vs its threshold, whether it is over now, orphans reaped — into
// Status() as LoopStatus.HostLoad: the GET /api/autonomous/status body the
// autonomous_status MCP tool returns verbatim. The provider reads the
// check's own state and must not block; nil detaches (HostLoad stays nil).
func (m *Manager) SetHostLoadProvider(fn func() HostLoadStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hostLoadStatusFn = fn
}

// SetContextFn (BL244) wires the plugin session-injection lookup. fn is called
// with the PRD's Type before each task spawn; a non-empty return is forwarded
// to SpawnRequest.ContextPrepend so the worker receives plugin-injected context.
func (m *Manager) SetContextFn(fn func(prdType string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contextFn = fn
}

// SetSessionKillerFn wires the session-kill callback used by Cancel to
// terminate any task sessions still running when a PRD is cancelled.
// Injected from main.go; nil disables the kill (sessions age out normally).
func (m *Manager) SetSessionKillerFn(fn func(sessionID, caller, reason string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionKillerFn = fn
}

// SetDecomposeSessionsFn wires the lookup of live planning (decompose)
// sessions for a PRD, used by boot-resume to clean up orphans.
func (m *Manager) SetDecomposeSessionsFn(fn func(prdID string) []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.decomposeSessionsFn = fn
}

// SetPlanningReattachFn wires the reader that a boot-resume re-attaches to a
// planner session still alive after a restart. fn receives the PRD id, the
// recorded planner session id and the recorded output file (as stored: it may
// be relative to the PRD's project directory). fn must return promptly and do
// its waiting in the background; it finishes the decompose by calling
// IngestPlannerOutput, or FailPlanningReattach when no output arrives.
func (m *Manager) SetPlanningReattachFn(fn func(prdID, sessionID, outputFile string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.planningReattachFn = fn
}

// reattachPlanner hands a live planner session to the wired reader. It reports
// false, doing nothing, when no reader is wired.
func (m *Manager) reattachPlanner(prdID, sessionID, outputFile string) bool {
	m.mu.Lock()
	fn := m.planningReattachFn
	m.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(prdID, sessionID, outputFile)
	return true
}

// SetVerifierReattachFn wires the waiter that a boot-resume attaches to a
// verifier session still judging a task after a daemon restart. fn receives
// the PRD id, the task id and the surviving verifier session id. fn must
// return promptly and do no waiting itself; it is the re-attach hook (like
// SetPlanningReattachFn), so tests can inject a fake. A nil fn means no waiter
// is attached: the manager still keeps the task verifying with its live
// session and never resets the worker or counts a retry.
func (m *Manager) SetVerifierReattachFn(fn func(prdID, taskID, sessionID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verifierReattachFn = fn
}

// SetVerifierResultReader wires the reader for the persisted verdict result
// file left by a task's last verifier run. fn returns the parsed verdict plus
// true when the file exists and parses, otherwise false. Boot-resume consumes
// that verdict as the outcome instead of spawning a new verification; a nil
// reader (the default) means there is nothing to consume.
func (m *Manager) SetVerifierResultReader(fn func(prdID, taskID string) (*VerificationResult, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verifierVerdictFile = fn
}

// reattachVerifier hands a live verifier session to the wired waiter. It
// reports false, doing nothing, when no waiter is wired.
func (m *Manager) reattachVerifier(prdID, taskID, sessionID string) bool {
	m.mu.Lock()
	fn := m.verifierReattachFn
	m.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(prdID, taskID, sessionID)
	return true
}

// verifierVerdict reads the persisted verdict file for the task through the
// wired reader; it reports nil, false when no reader is wired or the file is
// missing or unparseable.
func (m *Manager) verifierVerdict(prdID, taskID string) (*VerificationResult, bool) {
	m.mu.Lock()
	fn := m.verifierVerdictFile
	m.mu.Unlock()
	if fn == nil {
		return nil, false
	}
	return fn(prdID, taskID)
}

// completeVerifyingTaskFromVerdict finalizes a verifying task whose ok
// verdict stands: ends the dead session, completes the task, and records the
// verdict when it was consumed from the result file (nil verdict = already
// recorded). Returns the pendingTaskEvent to emit.
func (m *Manager) completeVerifyingTaskFromVerdict(killerFn func(sessionID, tag, why string) error, why string, prevStatus TaskStatus, t *Task, consumedVerdict *VerificationResult) pendingTaskEvent {
	if killerFn != nil && t.SessionID != "" {
		if err := killerFn(t.SessionID, "autonomous.boot-resume.complete-from-verdict", why); err != nil {
			log.Printf("[autonomous] boot-resume: kill orphaned session %s: %v", t.SessionID, err)
		}
	}
	// An operator accept completes a held task, whose attempt ended at the hold.
	if prevStatus != TaskReviewNeeded {
		m.recordBootLaunchEnd(t, passedAttempt())
	}
	now := time.Now()
	var oldSession string
	m.store.WithLock(func() {
		t.Status = TaskCompleted
		t.CompletedAt = &now
		t.Error = ""
		if consumedVerdict != nil {
			t.Verification = consumedVerdict
		}
		oldSession = t.SessionID
		t.SessionID = ""
		t.UpdatedAt = now
	})
	return pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: oldSession}
}

// ConsumeVerifierResult applies a verifier verdict that the daemon's reattach
// waiter (SetVerifierReattachFn) collected from a live verifier session after
// a daemon restart: a pass completes the task the same way the boot-resume
// recorded-ok path does; a fail is recorded and the task is requeued for the
// normal retry path, with no verification spawned and no worker re-run forced
// at this point. It is idempotent: a task that is no longer in the verifying
// state (already consumed, completed or reset) is left untouched. It reports
// false when there is nothing to apply.
func (m *Manager) ConsumeVerifierResult(prdID, taskID string, verdict VerificationResult) bool {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return false
	}
	var (
		t          *Task
		prevStatus TaskStatus
	)
	m.store.WithLock(func() {
		for i := range prd.Story {
			for j := range prd.Story[i].Tasks {
				if prd.Story[i].Tasks[j].ID == taskID {
					t = &prd.Story[i].Tasks[j]
				}
			}
		}
		if t == nil || t.Status != TaskVerifying {
			return
		}
		prevStatus = t.Status
	})
	if t == nil || prevStatus != TaskVerifying {
		return false
	}
	m.mu.Lock()
	killerFn := m.sessionKillerFn
	m.mu.Unlock()
	why := fmt.Sprintf("reattach waiter: task %s consumed the verdict of its verifier session that survived the daemon restart", t.ID)
	var ev pendingTaskEvent
	if verdict.OK {
		ev = m.completeVerifyingTaskFromVerdict(killerFn, why, prevStatus, t, &verdict)
	} else {
		if killerFn != nil && t.SessionID != "" {
			if err := killerFn(t.SessionID, "autonomous.verifier-resume.consume-fail", why); err != nil {
				log.Printf("[autonomous] verifier-resume: kill session %s: %v", t.SessionID, err)
			}
		}
		m.recordBootLaunchEnd(t, refusedByVerdict(verdict))
		now := time.Now()
		oldSession := t.SessionID
		m.releaseCapacity(t.ID)
		m.store.WithLock(func() {
			t.Verification = &verdict
			t.SessionID = ""
			t.Status = TaskPending
			t.Error = ""
			t.UpdatedAt = now
		})
		ev = pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: oldSession}
	}
	if serr := m.store.SavePRD(prd); serr != nil {
		log.Printf("[autonomous] verifier-resume: save prd=%s: %v", prdID, serr)
	}
	m.emitPendingTaskEvents(prd, []pendingTaskEvent{ev}, m.lastDecisionLocked(prd, verifyingResolution))
	log.Printf("[autonomous] verifier-resume: prd=%s task %s (was %s) applied consumed verdict OK=%v", prdID, t.ID, prevStatus, verdict.OK)
	return true
}

// liveDecomposeSessions returns the live planning session ids linked to prdID,
// or nil when no lookup is wired.
func (m *Manager) liveDecomposeSessions(prdID string) []string {
	m.mu.Lock()
	find := m.decomposeSessionsFn
	m.mu.Unlock()
	if find == nil {
		return nil
	}
	return find(prdID)
}

// killOrphanDecomposeSessions kills the live planning sessions for the PRD,
// except any id listed in keep (a session a reader now owns). After a daemon
// restart the decompose goroutine that would consume its output is gone, so an
// unowned session is an orphan burning compute.
func (m *Manager) killOrphanDecomposeSessions(prdID string, keep ...string) int {
	why := fmt.Sprintf("orphan planning session for PRD %s: the decompose goroutine that reads it did not survive the daemon restart", prdID)
	return m.killDecomposeSessions(prdID, "autonomous.boot-resume.orphan-decompose", why, keep...)
}

// endCancelledPlanners ends the planning sessions of a cancelled PRD. Call it only
// once the status is stored, so the planner's reader books no failure and retries nothing.
func (m *Manager) endCancelledPlanners(prdID string) {
	m.killDecomposeSessions(prdID, "autonomous.cancel.prd", fmt.Sprintf("PRD %s cancelled: its planning session ends with the PRD", prdID))
}

func (m *Manager) killDecomposeSessions(prdID, caller, why string, keep ...string) int {
	m.mu.Lock()
	find, kill := m.decomposeSessionsFn, m.sessionKillerFn
	m.mu.Unlock()
	if find == nil || kill == nil {
		return 0
	}
	n := 0
	for _, id := range find(prdID) {
		// keep carries the recorded (short) planner id; the list reports full
		// host-prefixed ids, so match either form (see plannerSessionLive).
		if plannerSessionLive(keep, id) {
			continue
		}
		if err := kill(id, caller, why); err != nil {
			log.Printf("[autonomous] %s: kill decompose session %s (prd=%s): %v", caller, id, prdID, err)
			continue
		}
		log.Printf("[autonomous] %s: killed decompose session %s (prd=%s)", caller, id, prdID)
		n++
	}
	return n
}

// SetSessionAliveFn wires the liveness check used by reconcileStuckTasks (B90).
// fn returns true when sessionID still refers to a non-terminal session.
// Nil is safe: stuck tasks are conservatively marked failed on daemon start.
func (m *Manager) SetSessionAliveFn(fn func(sessionID string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionAliveFn = fn
}

// LinkCreatedSession is the session-created hook's entry point. Only the task's
// worker session is the task's session: a verifier or task-level judge session
// carries the task id too, and linking it would replace the worker's session id
// on the task (and move the task's capacity slot to the judging session). Those
// sessions are found by their role name and task id instead.
func (m *Manager) LinkCreatedSession(s SessionInfo) {
	if !isTaskWorkerSession(s) {
		return
	}
	m.LinkTaskSession(s.PRDID, s.TaskID, s.ID)
}

// LinkTaskSession records sessionID on the task before the worker receives its
// prompt, saves the task and binds the capacity ledger entry. It is the callback
// the session manager invokes once a new session record is persisted. Unknown
// PRD/task pairs are ignored; the post-spawn assignment in the executor remains
// as an idempotent fallback.
func (m *Manager) LinkTaskSession(prdID, taskID, sessionID string) {
	if m == nil || m.store == nil || taskID == "" || sessionID == "" {
		return
	}
	linked := m.store.MutateTask(taskID, func(t *Task) {
		if prdID == "" || t.PRDID == prdID {
			t.SessionID = sessionID
		}
	})
	if !linked {
		return
	}
	if led := m.Capacity(); led != nil {
		led.Bind(taskID, sessionID)
	}
}

// RecordPlannerSession names the live planner session producing prdID's plan
// and the file it writes the plan to, so a restart can re-attach to it. The
// output file is stored relative to the PRD's project directory when it lies
// under it, and otherwise as recorded. Unknown PRD ids are ignored.
func (m *Manager) RecordPlannerSession(prdID, sessionID, outputFile string) {
	m.recordPlannerSession(prdID, sessionID, outputFile, 0)
}

// recordPlannerSession is RecordPlannerSession for the planning run numbered
// run: a run that is no longer current records nothing, so it never replaces a
// later run's record.
func (m *Manager) recordPlannerSession(prdID, sessionID, outputFile string, run uint64) {
	if m == nil || m.store == nil || prdID == "" {
		return
	}
	m.store.MutatePRD(prdID, func(p *PRD) bool {
		if !m.planRunCurrentLocked(prdID, run) {
			return false
		}
		// The first planner of a run: a round copy left by an earlier run
		// is removed before the new record is saved, so a kill in between
		// never leaves the record beside it.
		// Only from here may a restart use the copy (PlannerRunOwnsCopy).
		if p.PlannerSessionID == "" {
			p.PlannerRunOwnsCopy = m.removeRoundCopy(prdID)
		}
		p.PlannerSessionID = sessionID
		p.PlannerOutputFile = plannerOutputPath(p.ProjectDir, outputFile)
		if name := filepath.Base(outputFile); outputFile != "" && !sessionIn(p.PlannerRunOutputs, name) {
			p.PlannerRunOutputs = append(p.PlannerRunOutputs, name)
		}
		return true
	})
}

// ClearPlannerSession empties the planner session and output file recorded on
// prdID, and with them the run's claim on the round copy. It runs wherever planning ends (success, failure or cancel). Unknown
// PRD ids and PRDs with nothing recorded are left untouched.
func (m *Manager) ClearPlannerSession(prdID string) {
	if m == nil || m.store == nil || prdID == "" {
		return
	}
	m.store.MutatePRD(prdID, clearPlannerFields)
}

// clearPlannerFields empties the planner fields on p. The caller must hold the
// store lock, or be inside Store.MutatePRD. It reports whether anything changed.
func clearPlannerFields(p *PRD) bool {
	if p.PlannerSessionID == "" && p.PlannerOutputFile == "" && !p.PlannerRunOwnsCopy && len(p.PlannerRunOutputs) == 0 {
		return false
	}
	p.PlannerSessionID = ""
	p.PlannerOutputFile = ""
	p.PlannerRunOwnsCopy = false
	p.PlannerRunOutputs = nil
	return true
}

// plannerOutputPath returns outputFile relative to projectDir when it is an
// absolute path under projectDir, and otherwise returns outputFile unchanged.
func plannerOutputPath(projectDir, outputFile string) string {
	if outputFile == "" || projectDir == "" || !filepath.IsAbs(outputFile) || !filepath.IsAbs(projectDir) {
		return outputFile
	}
	rel, err := filepath.Rel(filepath.Clean(projectDir), filepath.Clean(outputFile))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return outputFile
	}
	return rel
}

// SetSessionOutputFn wires the recorded-output reader used at boot-resume to
// detect a worker that finished while the daemon was down. ok=false means the
// session record or its output is unavailable. Nil disables the check.
func (m *Manager) SetSessionOutputFn(fn func(sessionID string) (output string, ok bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionOutputFn = fn
}

// SetSessionAgentStartedFn wires the agent-started check used at boot-resume.
// fn returns true when the agent behind sessionID has started; a live session
// whose agent has not started (a bare shell from a failed launch) is not
// adopted. Nil keeps the old behaviour: a live session is adopted.
func (m *Manager) SetSessionAgentStartedFn(fn func(sessionID string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionAgentStartedFn = fn
}

// SetSessionWaitFn wires the wait used for a session adopted at boot-resume.
// fn blocks until the session reaches its completion marker (nil error) or
// fails/stalls (non-nil error, wrapping ErrWorkerStalled for a stall). It gets
// the task identity and the persisted nudge time, so it can nudge and record
// like a fresh worker (see WaitAdopted). Nil falls back to polling the
// liveness hook.
func (m *Manager) SetSessionWaitFn(fn func(ctx context.Context, w AdoptedWait) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionWaitFn = fn
}

// SetSessionStartCheckFn wires the start check that holds a session adopted at
// boot-resume to the start-confirm bound. Nil keeps the plain adopted wait.
func (m *Manager) SetSessionStartCheckFn(fn NewStartCheckFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionStartCheckFn = fn
}

// SetSessionStateFn wires the state reader for the adopted start-confirm bound.
// It returns "" for a session the bound does not apply to.
func (m *Manager) SetSessionStateFn(fn func(sessionID string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionStateFn = fn
}

// SetSessionStartLimit sets the start-confirm bound for adopted sessions, the
// same limit the daemon's worker wait loop applies. <= 0 disables it.
func (m *Manager) SetSessionStartLimit(limit time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionStartLimit = limit
}

// SetSessionLastLifeFn wires the last-evidence-of-life reader that anchors the
// adopted start-confirm window (see adoptedStartWatch.lastLifeFn).
func (m *Manager) SetSessionLastLifeFn(fn func(sessionID string) time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionLastLifeFn = fn
}

// adoptedStartWatchFor builds the start-confirm watch for a task's adopted
// session. It returns nil when no start check is wired, which keeps the plain
// adopted wait.
func (m *Manager) adoptedStartWatchFor(t *Task) *adoptedStartWatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionStartCheckFn == nil {
		return nil
	}
	return &adoptedStartWatch{
		newCheck:   m.sessionStartCheckFn,
		stateFn:    m.sessionStateFn,
		killFn:     m.sessionKillerFn,
		limit:      m.sessionStartLimit,
		startedAt:  t.StartedAt,
		lastLifeFn: m.sessionLastLifeFn,
	}
}

// SetSessionDeleteFn wires the post-completion session cleanup callback.
// When set, it is called after each task reaches a terminal state so the
// ephemeral executor session is removed from the session list automatically.
// Nil = sessions remain visible as killed entries (pre-v8.33.42 behavior).
func (m *Manager) SetSessionDeleteFn(fn func(sessionID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionDeleteFn = fn
}

// SetMemorySeedFn (BL386 Phase 1) wires the warm-start seeding callback.
// Called after each task spawn when the PRD's MemorySeedConfig.Enabled=true.
// Nil disables seeding (no-op; no error).
func (m *Manager) SetMemorySeedFn(fn func(ctx context.Context, sessionID, prdID, storyID, projectDir string, cfg MemorySeedConfig) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memorySeedFn = fn
}

// SetMemoryHarvestFn (BL386 Phase 2) wires the harvest-on-completion callback.
// Called after each task completes when the PRD's MemoryHarvestConfig.Enabled=true.
// Nil disables harvest (no-op; no error).
func (m *Manager) SetMemoryHarvestFn(fn func(ctx context.Context, sessionID, prdID, storyID, projectDir string, cfg MemoryHarvestConfig) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryHarvestFn = fn
}

// SetAuditFn wires the audit-event callback used for autonomous events
// that must reach the operator audit log (JSON-lines + CEF mirror),
// e.g. autonomous_file_drift_detected. Nil disables (no-op; no error).
func (m *Manager) SetAuditFn(fn func(action string, details map[string]any)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditFn = fn
}

// SetBackoff wires the per-backend usage back-off registry reported in
// the autonomous status (usage_backoff). Nil clears it.
func (m *Manager) SetBackoff(b *Backoff) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backoff = b
}

// SetPatternsStatus wires the rate-limit pattern fingerprint reported in the
// usage_backoff status (patterns_version, patterns_stale, claude_cli_version
// — the cached `claude --version` text mixed into the fingerprint).
// Nil clears it.
func (m *Manager) SetPatternsStatus(fn PatternsStatusFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.patternsFn = fn
}

// SetBudgetsStatus wires the source of the per-LLM budget states reported in
// the autonomous status (budgets). Nil clears it.
func (m *Manager) SetBudgetsStatus(fn BudgetsStatusFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.budgetsFn = fn
}

// budgetsSummary returns the budget states for the status, never nil. The
// function runs outside m.mu: it reads the LLM registry and the ledger.
func (m *Manager) budgetsSummary() []BudgetStatus {
	m.mu.Lock()
	fn := m.budgetsFn
	m.mu.Unlock()
	if fn != nil {
		if out := fn(); out != nil {
			return out
		}
	}
	return []BudgetStatus{}
}

// SetAlertSink wires the operator-facing alert callback. Nil disables.
// The sink returns the id of the alert it recorded ("" when it cannot
// name one). Delivery notices raised before it are handed to it here.
func (m *Manager) SetAlertSink(fn alerts.Sink) {
	m.mu.Lock()
	m.alertSink = fn
	m.mu.Unlock()
	if fn != nil {
		m.flushNotices()
	}
}

// AlertSink returns the configured alert callback, or nil when unset.
func (m *Manager) AlertSink() alerts.Sink {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.alertSink
}

// SetPlanLinkWarning wires the warning about Automata no plan is linked to.
func (m *Manager) SetPlanLinkWarning(h PlanLinkWarningHooks) {
	m.mu.Lock()
	m.planWarn = &planLinkWarning{hooks: h}
	m.mu.Unlock()
	m.store.setCreatedHook(m.warnNewUnlinked)
}

// SetGitPushSettings wires the daemon's live push-on-complete settings
// (git.push_on_complete + git.push_remote). The function, not its
// return value, is stored — it is read on every effectivePushPolicy call,
// so a runtime `configure git.push_on_complete=...` applies without a
// daemon restart. Nil (or zero values) = defaults apply.
func (m *Manager) SetGitPushSettings(fn func() (policy, remote string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gitPushConfigFn = fn
}

// SetSecretScanSettings wires the daemon's live pre-push secret scan policy
// (git.secret_scan: mode, detectors, path and fingerprint allow-lists).
// Same live-config pattern as SetGitPushSettings: the function, not its
// return value, is stored — it is read on every push attempt, so a
// runtime `configure git.secret_scan=...` applies without a daemon
// restart. Nil (or a zero policy) = no scan, the legacy push behaviour.
func (m *Manager) SetSecretScanSettings(fn func() git.SecretScanPolicy) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gitScanPolicyFn = fn
}

// SetSecretScanAuditFn wires the operator-audit reporter for scanned
// pushes. The daemon constructs it once with
// audit.NewSecretScanSink(auditLog) and passes the same value to the
// session manager. Called exactly once per security-relevant scanned
// push — a shadow-mode finding report (audit.ActionSecretScanShadow) or
// an enforce-mode refusal (audit.ActionSecretScanRefused) — with the
// redacted findings only (count, detector, file:line, fingerprint; never
// the matched secret). Nil (or a sink over a nil audit log) = no audit
// emission; the push outcome, PRD state and alerts are never affected by
// it.
func (m *Manager) SetSecretScanAuditFn(fn audit.SecretScanReporter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secretScanAuditFn = fn
}

// SetMemoryVerifierFn (BL387 Phase 1a) wires the verifier-finding write callback.
// Called once per issue after verify() fails on a task. Writes the issue to
// prd-shared so retry tasks can seed from it. Nil disables writes (no-op; no error).
func (m *Manager) SetMemoryVerifierFn(fn func(ctx context.Context, prdID, projectDir, content, role string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryVerifierFn = fn
}

// SetMemoryScopeSeedFn (BL387 Phase 1b) wires the child-PRD prd-shared inheritance
// callback. Called in recurseChildPRD after the child PRD is created and before
// Decompose. Copies parent's prd-shared into child's prd-shared. Nil = skipped.
func (m *Manager) SetMemoryScopeSeedFn(fn func(ctx context.Context, fromPRDID, toPRDID, projectDir string, maxEntries int) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryScopeSeedFn = fn
}

// SetMemoryContextFn (BL387 Phase 2a) wires the decomposer context-enrichment
// callback. Called before building the decomposer prompt; returns a formatted
// markdown block of relevant prior context from project-shared. Empty string =
// no injection. Nil = enrichment silently skipped.
func (m *Manager) SetMemoryContextFn(fn func(ctx context.Context, projectDir, query string, topK int) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryContextFn = fn
}

// SetMemoryCrossSeedFn (BL387 Phase 2b) wires the cross-PRD seeding callback.
// Called at PRD first-run for each entry in MemorySeed.FromPRDs. Copies the
// referenced PRD's prd-shared into the current PRD's prd-shared. Nil = skipped.
func (m *Manager) SetMemoryCrossSeedFn(fn func(ctx context.Context, fromPRDID, toPRDID, projectDir string, maxEntries int, roleFilter []string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryCrossSeedFn = fn
}

// SetMemoryReportFn (BL387 Phase 3) wires the auto-report callback. Called
// asynchronously when a PRD reaches PRDCompleted; result stored in PRD.MemoryReport.
// Nil = no report generated on completion.
func (m *Manager) SetMemoryReportFn(fn func(ctx context.Context, prdID, projectDir string) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memoryReportFn = fn
}

// WaitMemoryReports (BL387 Phase 3) blocks until every in-flight
// memory-report goroutine has finished — i.e. reportFn ran and the PRD write
// (in-memory mutation + SavePRD) completed — or until timeout elapses, in
// which case it returns an error. Tests that assert on PRD.MemoryReport should
// wait on this real goroutine-exit condition instead of polling
// PRD.MemoryReport within a fixed wall-clock deadline: the poll raced the
// report goroutine (a known flake), whereas waiting on the goroutine's own
// exit is deterministic.
func (m *Manager) WaitMemoryReports(timeout time.Duration) error {
	done := make(chan struct{})
	go func() {
		m.memoryReportWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("autonomous: memory-report goroutine still running after %s", timeout)
	}
}

// decisionKindExists reports whether prd.Decisions already carries a decision
// of the given kind. Used to guard against appending a duplicate boot audit
// entry when the same PRD is saved more than once during the same boot pass
// (e.g. both the reconcile and the resume pass touch it).
func decisionKindExists(prd *PRD, kind string) bool {
	if prd == nil {
		return false
	}
	for i := range prd.Decisions {
		if prd.Decisions[i].Kind == kind {
			return true
		}
	}
	return false
}

// resetInProgressTasksForResume reconciles tasks left mid-flight by a prior
// daemon instance so the executor neither spawns a duplicate alongside a
// surviving session nor redoes work that is still running or already done.
// A TaskInProgress task with a live session is adopted: its capacity lease is
// re-taken, AdoptedSession is set and executeOne waits for the session instead
// of spawning. One whose session ended while the daemon was down, with the
// completion marker in its recorded output, moves to TaskVerifying. One with
// an empty or dead session (no marker) is killed if a session is recorded and
// reset to TaskPending. TaskVerifying/TaskRunningTests tasks with a dead or
// absent session resolve via ResolveVerifyingTask: a recorded ok verification
// verdict is applied (TaskCompleted) instead of blindly re-running the task;
// a live adopted verifier session is kept and a waiter is attached to it (no
// verifier spawn, no worker reset, no retry counted); a parseable verdict
// result file is consumed as the outcome (pass completes, fail is recorded
// and requeued); otherwise the task is reset to TaskPending. A genuinely
// live session is left alone (still TaskVerifying) so executeOne's own
// skip-spawn check picks it up and verifies it directly, matching
// reconcileStuckTasks' logic (B90/B93). This is the canonical boot-time task/session reconciliation;
// executeOne's kill-before-respawn guard (executor.go) is the second line of
// defense if this pass or its liveness check is wrong.
// Called from api.resumeRunningPRDs before re-launching the executor.
func (m *Manager) resetInProgressTasksForResume(prd *PRD) {
	m.mu.Lock()
	killerFn := m.sessionKillerFn
	aliveFn := m.sessionAliveFn
	outputFn := m.sessionOutputFn
	agentStartedFn := m.sessionAgentStartedFn
	m.mu.Unlock()
	if prd == nil {
		return
	}
	m.bootPassMu.Lock()
	defer m.bootPassMu.Unlock()
	if m.bootResumed == nil {
		m.bootResumed = map[string]bool{}
	}
	m.bootResumed[prd.ID] = true
	var reset []pendingTaskEvent
	completedCount, requeuedCount := 0, 0
	// Parked workers come last: every running worker is counted first.
	for _, group := range parkedLast(prd) {
		for _, t := range group {
			prevStatus := t.Status
			m.markInterrupted(t)
			if t.Kind == TaskKindFinalGate && (prevStatus == TaskInProgress || prevStatus == TaskVerifying || prevStatus == TaskRunningTests) && m.holdFinalGateForRecord(prd, t) {
				// The final gate outlived the daemon (or finished while it was
				// down): put the task back to pending without a failure or a
				// retry. The gate run re-attaches to its record and takes its
				// result once, so the gate is neither failed nor restarted.
				m.releaseCapacity(t.ID)
				m.store.WithLock(func() {
					t.Status = TaskPending
					t.Error = ""
					t.UpdatedAt = time.Now()
				})
				reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
				log.Printf("[autonomous] boot-resume: prd=%s final gate task %s keeps its running gate: the run re-attaches to its record, no failure, no retry counted", prd.ID, t.ID)
				continue
			}
			switch t.Status {
			case TaskWaitingCapacity:
				// Waiter died with the prior daemon; it holds no session.
				//
				// Design §6.ii exception — a task parked on an EXTERNAL
				// condition (await_external sub-reason of waiting_capacity) may
				// still have its worker session alive and parked at the prompt, and
				// its capacity lease was released during the await cycle. Such a
				// task must be RE-ADMITTED on restart, not lost:
				// live session → re-take the lease (adopt, like the TaskInProgress
				// live branch above) and prompt the worker to finish; dead/absent
				// session → fall through to the plain re-queue below. Either way
				// the task resumes without having counted a retry.
				if IsAwaitExternalWaitReason(t.WaitReason) {
					if t.SessionID != "" && aliveFn != nil && aliveFn(t.SessionID) {
						// A parked worker holds no slot. When one is not free now, the
						// run waits for it before prompting the session
						// (resumeParkedAtRestart); the wait reason stays as it is.
						if !m.resumeFitsNow(prd, t) {
							m.store.WithLock(func() {
								t.AdoptedSession = true
								t.UpdatedAt = time.Now()
							})
							reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
							log.Printf("[autonomous] boot-resume: await-external task %s on live session %s for prd=%s waits for a capacity slot before it is prompted (no retry counted)", t.ID, t.SessionID, prd.ID)
							continue
						}
						m.adoptCapacity(prd, t)
						if contFn := m.sessionContinueFnLocked(); contFn != nil {
							if cerr := contFn(t.SessionID); cerr != nil {
								log.Printf("[autonomous] boot-resume: await-external continue prompt to session %s: %v", t.SessionID, cerr)
							}
						}
						m.store.WithLock(func() {
							t.Status = TaskInProgress
							t.AdoptedSession = true
							t.WaitReason = ""
							t.UpdatedAt = time.Now()
						})
						reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
						log.Printf("[autonomous] boot-resume: re-admitted await-external task %s on live session %s for prd=%s (no retry counted)", t.ID, t.SessionID, prd.ID)
						continue
					}
					log.Printf("[autonomous] boot-resume: await-external task %s for prd=%s has no live session; re-queueing a fresh attempt", t.ID, prd.ID)
				}
				if m.keepDecisionPark(prd, t, aliveFn, agentStartedFn) {
					continue
				}
			case TaskInProgress:
				if attemptRejected(t) {
					break // the session is the rejected attempt's: requeue below
				}
				switch decideInProgressResume(aliveFn, agentStartedFn, outputFn, t.SessionID) {
				case resumeAdopt:
					// The worker's session outlived the daemon: keep it. Re-take
					// its lease and mark it adopted so executeOne waits instead
					// of spawning.
					m.adoptCapacity(prd, t)
					m.store.WithLock(func() {
						t.AdoptedSession = true
						t.UpdatedAt = time.Now()
					})
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
					log.Printf("[autonomous] boot-resume: adopted task %s (in_progress) on live session %s for prd=%s, capacity lease re-adopted", t.ID, t.SessionID, prd.ID)
					continue
				case resumeFinished:
					// Finished while the daemon was down: verify from the
					// recorded output; keep the session id, no kill.
					m.adoptCapacity(prd, t)
					m.store.WithLock(func() {
						t.Status = TaskVerifying
						t.UpdatedAt = time.Now()
					})
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
					log.Printf("[autonomous] boot-resume: task %s (in_progress) finished while daemon was down (session %s), moved to verifying for prd=%s", t.ID, t.SessionID, prd.ID)
					continue
				case resumeStartFailed:
					// Live bare shell: the agent never launched, so the session is a
					// boot-time launch failure, not work. End it and reset the task
					// with the start-failure reason. No retry counter is touched.
					why := fmt.Sprintf("boot-resume: task %s was in_progress on session %s whose agent never started (boot-time launch failure: bare shell, no agent process); the session is ended and the task is requeued", t.ID, t.SessionID)
					oldSession := m.resetStartFailedAtBoot(t, killerFn, "autonomous.boot-resume.start-failed", why)
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: oldSession})
					log.Printf("[autonomous] boot-resume: task %s (was in_progress) reset with %q for prd=%s; session %s never started its agent", t.ID, SessionStartFailureReason, prd.ID, oldSession)
					continue
				}
				// Empty or dead session without a marker: orphaned, reset below.
			case TaskVerifying, TaskRunningTests:
				resume := ResolveVerifyingResume(aliveFn, stableAgentStarted(agentStartedFn), outputFn, func() (*VerificationResult, bool) { return m.verifierVerdict(prd.ID, t.ID) }, t)
				if resume == VerifyingResumeReset && prevStatus == TaskVerifying && m.holdVerifyingForScriptRun(prd, t) {
					// The verification script's run is still alive: keep the task
					// verifying. The verification path attaches a waiter to that run and
					// takes its result, so the worker is not reset and no retry is counted.
					continue
				}
				switch resume {
				case VerifyingResumeFinishChecks:
					log.Printf("[autonomous] boot-resume: prd=%s task %s kept verifying (was %s): verdict saved, the checks after it have not finished", prd.ID, t.ID, prevStatus)
					continue
				case VerifyingResumeStartFailed:
					// Live bare shell: the worker's agent never launched, so the session is a
					// boot-time launch failure. End it and requeue the task with the
					// start-failure reason. No retry is counted.
					why := fmt.Sprintf("boot-resume: task %s was verifying on session %s whose agent never started (boot-time launch failure: bare shell, no agent process); the session is ended and the task is requeued", t.ID, t.SessionID)
					oldSession := m.resetStartFailedAtBoot(t, killerFn, "autonomous.boot-resume.start-failed", why)
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: oldSession})
					log.Printf("[autonomous] boot-resume: task %s (was %s) reset with %q for prd=%s; session %s never started its agent", t.ID, prevStatus, SessionStartFailureReason, prd.ID, oldSession)
					continue
				case VerifyingResumeReverify:
					if m.cutOffBeforeResult(t) {
						break
					}
					// Worker finished, no verdict recorded: keep the task verifying
					// with its session, result and SHAs untouched. No kill, no
					// retry counted; executeOne verifies it once.
					m.adoptCapacity(prd, t)
					log.Printf("[autonomous] boot-resume: prd=%s task %s kept verifying (was %s): worker finished, no verdict recorded, session %s", prd.ID, t.ID, prevStatus, t.SessionID)
					continue
				case VerifyingResumeKeepLive:
					// Session still live; leave it for executeOne to resume. Re-take
					// its capacity lease now (BL462 F1) so admission counts it before
					// any other task on this PRD or another PRD is admitted.
					m.adoptCapacity(prd, t)
					log.Printf("[autonomous] boot-resume: prd=%s task %s kept (was %s) on live session %s, capacity lease re-adopted", prd.ID, t.ID, prevStatus, t.SessionID)
					continue
				case VerifyingResumeComplete:
					// A recorded ok verification verdict stands: complete the task
					// instead of resetting it for a blind re-run. Verification is
					// kept untouched.
					reset = append(reset, m.completeVerifyingTaskFromVerdict(killerFn,
						fmt.Sprintf("boot-resume: task %s had a recorded ok verification; its dead session is ended before the task completes", t.ID),
						prevStatus, t, nil))
					completedCount++
					log.Printf("[autonomous] boot-resume: completed task %s (was %s) for prd=%s from recorded ok verification", t.ID, prevStatus, prd.ID)
					continue
				case VerifyingResumeReattach:
					// A live verifier session (adopted on this task) is still judging it:
					// attach a fresh waiter to that session and its result file. Do not
					// spawn a second verifier, do not reset the worker, and do not
					// count a retry. The daemon's wait loop picks up the verdict.
					m.adoptCapacity(prd, t)
					if m.reattachVerifier(prd.ID, t.ID, t.VerifierSessionID) {
						log.Printf("[autonomous] boot-resume: prd=%s task %s kept (was %s) on live verifier session %s. waiter attached, no verifier spawn, no retry counted", prd.ID, t.ID, prevStatus, t.VerifierSessionID)
					} else {
						log.Printf("[autonomous] boot-resume: prd=%s task %s kept (was %s) on live verifier session %s (no waiter connected)", prd.ID, t.ID, prevStatus, t.VerifierSessionID)
					}
					continue
				case VerifyingResumeConsume:
					// The verdict reached the result file even though the verifier ended:
					// consume that verdict as the outcome. A pass completes the task like
					// a recorded ok verdict; a fail is recorded and the task is requeued
					// for the normal retry path. Either way no new verification is spawned
					// and the worker is not re-run, and no retry is counted.
					if v, ok := m.verifierVerdict(prd.ID, t.ID); !ok || v == nil {
						// The file vanished between the decision and the consume: safe
						// fallback — requeue without a verdict below.
					} else if v.OK {
						reset = append(reset, m.completeVerifyingTaskFromVerdict(killerFn,
							fmt.Sprintf("boot-resume: task %s consumed its passed verification verdict from the result file; its dead session is ended before the task completes", t.ID),
							prevStatus, t, v))
						completedCount++
						log.Printf("[autonomous] boot-resume: completed task %s (was %s) for prd=%s from the consumed ok verdict in the result file", t.ID, prevStatus, prd.ID)
						continue
					} else {
						// Record the consumed failed verdict for the retry path, then
						// fall through to the reset-to-pending below.
						m.store.MutateTask(t.ID, func(x *Task) { x.Verification = v })
					}
				}
				// Reset: fall through to the reset-to-pending path below.
			default:
				continue
			}
			if settled, toChecks := m.settleLostWorker(prd, t); settled {
				if toChecks {
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: t.SessionID})
				}
				continue
			}
			if prevStatus == TaskVerifying || prevStatus == TaskRunningTests {
				requeuedCount++
			}
			if killerFn != nil && t.SessionID != "" {
				why := fmt.Sprintf("boot-resume: task %s was %s with no live session; the orphaned session is ended before the task is requeued", t.ID, prevStatus)
				if err := killerFn(t.SessionID, "autonomous.boot-resume.reset", why); err != nil {
					log.Printf("[autonomous] boot-resume: kill orphaned session %s: %v", t.SessionID, err)
				}
			}
			m.recordLostLaunch(t)
			now := time.Now()
			oldSession := t.SessionID
			m.releaseCapacity(t.ID)
			m.store.WithLock(func() {
				dropRejectedAttempt(t)
				t.SessionID = ""
				t.Status = TaskPending
				t.Error = ""
				t.UpdatedAt = now
			})
			reset = append(reset, pendingTaskEvent{t: t, oldStatus: prevStatus, oldSession: oldSession})
			log.Printf("[autonomous] boot-resume: reset task %s (was %s) for prd=%s", t.ID, prevStatus, prd.ID)
		}
	}
	if len(reset) == 0 {
		return
	}
	now := time.Now()
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		// Auditable verification of the orphaned-verifying resolutions: record how
		// many verifying tasks completed from a recorded ok verdict vs how many
		// were re-queued for retry. Guarded so a PRD saved twice in the same boot
		// pass never carries two verifying_resolution entries.
		if completedCount+requeuedCount > 0 && !decisionKindExists(prd, verifyingResolution) {
			prd.Decisions = append(prd.Decisions, Decision{
				At:    now,
				Kind:  verifyingResolution,
				Actor: "autonomous",
				Note:  fmt.Sprintf("boot-resume resolved %d orphaned verifying task(s) to completed (recorded ok verification) and re-queued %d for retry", completedCount, requeuedCount),
			})
		}
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] boot-resume: save prd=%s: %v", prd.ID, err)
		return
	}
	m.emitPendingTaskEvents(prd, reset, m.lastDecisionLocked(prd, verifyingResolution))
}

// resetKilledTasksForResume checks a PRDFailed PRD: if every failed task has
// either no SessionID or a dead session (no live session), it resets those
// tasks to pending so the executor can retry them after a daemon restart.
// Returns true if any task was reset (meaning the caller should re-run the PRD).
// Stories that are in a failed/blocked state are also reset to pending.
func (m *Manager) resetKilledTasksForResume(prd *PRD) bool {
	m.mu.Lock()
	aliveFn := m.sessionAliveFn
	killerFn := m.sessionKillerFn
	m.mu.Unlock()

	// Check whether any task is in an in-progress state with a live session.
	// A task that is already in `failed` state cannot have an actively running
	// session for THIS task (the session may have been reused for other work),
	// so we only guard on non-terminal statuses.
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			t := &prd.Story[si].Tasks[ti]
			if isTaskTerminal(t.Status) {
				continue // terminal tasks can't have live executor sessions
			}
			if aliveFn != nil && t.SessionID != "" && aliveFn(t.SessionID) {
				return false // a task is genuinely still running; leave it
			}
		}
	}

	// Check that at least one failed task exists and no task is completed.
	// A completed task means real work was done before the kill — partial runs
	// should not be auto-recovered; use reset_task per task instead.
	hasResettable := false
	for si := range prd.Story {
		for _, t := range prd.Story[si].Tasks {
			if t.Status == TaskCompleted {
				return false
			}
			if t.Status == TaskFailed {
				hasResettable = true
			}
		}
	}
	if !hasResettable {
		return false
	}

	// Retained sessions are ended first, so one locked step can then write everything or nothing.
	var failed []pendingTaskEvent
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			t := &prd.Story[si].Tasks[ti]
			if t.Status != TaskFailed {
				continue
			}
			if killerFn != nil && t.SessionID != "" {
				why := fmt.Sprintf("boot-resume: failed task %s is reset to pending; its retained session is ended before the retry", t.ID)
				if err := killerFn(t.SessionID, "autonomous.boot-resume.failed-reset", why); err != nil {
					log.Printf("[autonomous] boot-resume: kill orphaned session %s: %v", t.SessionID, err)
				}
			}
			failed = append(failed, pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID})
		}
	}

	now := time.Now()
	var old PRDStatus
	held := false
	m.store.WithLock(func() {
		// A hold set while the sessions were ending stands.
		if held = prd.Status == PRDHeld; held {
			return
		}
		for _, f := range failed {
			f.t.Status = TaskPending
			f.t.Error = ""
			f.t.SessionID = ""
			f.t.RetryCount = 0
			f.t.UpdatedAt = now
		}
		// Reset stories that are not completed back to pending.
		for si := range prd.Story {
			if s := &prd.Story[si]; s.Status != StoryCompleted {
				s.Status = StoryPending
			}
		}
		old = prd.Status
		prd.Status = PRDRunning
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At:    now,
			Kind:  "boot_resume_recovery",
			Actor: "autonomous",
			Note:  "PRDFailed auto-recovered: all tasks reset to pending after daemon restart",
		})
	})
	if held {
		return false
	}
	for _, f := range failed {
		if m.store.SaveTask(f.t) == nil {
			m.emitTaskStatus(prd, f.t, f.oldStatus, nil, nil)
			m.emitTaskSession(prd, f.t, f.oldSession)
		}
		log.Printf("[autonomous] boot-resume: reset killed task %s to pending for prd=%s", f.t.ID, prd.ID)
	}
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] boot-resume: save prd=%s: %v", prd.ID, err)
		return false
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "boot_resume_recovery"), nil)
	return true
}

// killPRDSessions iterates every task in prd and calls sessionKillerFn for
// each non-empty SessionID. Best-effort — errors are logged but not returned.
func (m *Manager) killPRDSessions(prd *PRD) {
	m.mu.Lock()
	fn := m.sessionKillerFn
	m.mu.Unlock()
	if fn == nil || prd == nil {
		return
	}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			sid := prd.Story[si].Tasks[ti].SessionID
			if sid != "" {
				why := fmt.Sprintf("PRD %s cancelled: task %s session ends with the PRD", prd.ID, prd.Story[si].Tasks[ti].ID)
				if err := fn(sid, "autonomous.cancel.prd", why); err != nil {
					log.Printf("[autonomous] cancel: kill session %s: %v", sid, err)
				}
			}
		}
	}
}

// SetGuardrail wires the per-story / per-task guardrail indirection
// (BL191 Q6, v5.10.0). Nil = guardrails disabled even when
// PerTaskGuardrails / PerStoryGuardrails are configured (the executor
// short-circuits with a clear log line). main.go wires this to the
// BL103 validator path during daemon startup.
func (m *Manager) SetGuardrail(fn GuardrailFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.guardrail = fn
}

// SetPlanReview wires the plan-review indirection (see plan_review.go).
// Nil = when a mode asks for a review, a degraded 'skipped' verdict is
// recorded instead (never a decompose / approve failure). Only called
// at daemon wiring time, like SetGuardrail.
func (m *Manager) SetPlanReview(fn PlanReviewFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.planReview = fn
}

// EmitPRDUpdate (v5.24.0) is the explicit broadcast trigger for
// callers that wrote through Store.SavePRD directly and want the WS
// broadcast to fire. The Manager's own mutator methods (Approve,
// Reject, Decompose, etc.) call this after a successful save; the
// `Store` layer is unaware of the WS path and stays decoupled.
//
// BL427 — publishes a KindPRDUpdated LifecycleEvent through the
// lifecycle dispatcher (formerly a single-slot callback). A PRD that
// no longer loads is reported with Deleted=true. main.go's WS adapter
// subscribes to KindPRDUpdated and maps the event back to the legacy
// frame with PRDUpdatePayload. Delivery is async per subscriber.
func (m *Manager) EmitPRDUpdate(prdID string) {
	if m == nil {
		return
	}
	ev := LifecycleEvent{Kind: KindPRDUpdated, Level: LevelPRD, PRDID: prdID}
	prd, _ := m.store.GetPRD(prdID)
	if prd == nil {
		ev.Deleted = true
	} else {
		// prd is the shared stored pointer; read under the store lock so the
		// read is ordered against writers that mutate it under WithLock.
		m.store.WithLock(func() {
			ev.NewStatus = string(prd.Status)
			ev.ParentPRDID = prd.ParentPRDID
		})
	}
	m.emit(ev)
}

// NewManager constructs the Manager and opens the store under dataDir.
func NewManager(dataDir string, cfg Config, decompose DecomposeFn) (*Manager, error) {
	SetVerificationRunRoot(filepath.Join(scratchRoot(dataDir), "verify-runs"))
	st, err := NewStore(dataDir)
	if err != nil {
		return nil, err
	}
	automs, err := NewAutomationStore(st.dir, func(id string) (*PRD, bool) {
		return st.GetPRD(id)
	})
	if err != nil {
		return nil, err
	}
	pending, err := NewPendingItemStore(st.dir)
	if err != nil {
		return nil, err
	}
	automs.SetPendingItemLookup(pending.Get)
	repoWatch, err := NewRepoCIWatchStore(st.dir)
	if err != nil {
		return nil, err
	}
	supWatch, err := NewSupervisorWatchStore(st.dir)
	if err != nil {
		return nil, err
	}
	judgeCache, err := NewJudgeVerdictCache(st.dir)
	if err != nil {
		return nil, err
	}
	types := make([]AutomatonType, len(builtinTypes))
	copy(types, builtinTypes)
	cfg.FailureEscalation = normalizeFailureEscalationPolicy(cfg.FailureEscalation)
	m := &Manager{
		startedAt:              time.Now().UTC(),
		cfg:                    cfg,
		store:                  st,
		automations:            automs,
		pendingItems:           pending,
		repoCIWatch:            repoWatch,
		supervisorWatch:        supWatch,
		judgeVerdictCache:      judgeCache,
		supervisorWatchAlerted: map[string]bool{},
		dataDir:                dataDir,
		templates:              newTemplateStore(dataDir),
		refusalLedger:          NewRefusalLedger(dataDir),
		finishedWork:           NewFinishedWorkSweep(dataDir),
		decompose:              decompose,
		types:                  types,
		// cleanup status — in memory and persisted next to the
		// merge-shadow record in the same data directory, so a restart
		// keeps the last run and does not re-alert an already-alerted
		// disk (cleanup_status.go).
		cleanupStatus: newCleanupStatusRecorder(st.dir),
		// daily pending-branch alert — the last-alerted day persists in
		// the same folder so a restart does not repeat today's alert.
		unlandedAlert: newUnlandedAlerter(st.dir),
	}
	m.initGuardrailLibrary() // BL303 S2
	m.lifecycleBus()         // BL427 — create dispatcher + cache hostname
	m.installDefaultMergeResolver()
	// Object system tags — the plan's "anything we can tag should be
	// tagged": the Manager holds the live tags.placement source, so it
	// wires itself into the save paths of the stores it owns. Every
	// SavePRD/SaveTask, Automation Create/Update and Template
	// Create/Update then re-derives the object's tags under that live
	// source and replaces the stored list (no-op when unchanged). See
	// ObjectTagDeriver and replaceSystemTags.
	st.SetObjectTagDeriver(m)
	automs.SetObjectTagDeriver(m)
	m.templates.SetObjectTagDeriver(m)
	m.wireIDGuard()
	return m, nil
}

// Templates exposes the TemplateStore for REST/API wiring.
func (m *Manager) Templates() *TemplateStore { return m.templates }

// JudgeVerdictCache exposes the per-commit judge verdict cache for REST or
// debug wiring.
func (m *Manager) JudgeVerdictCache() *JudgeVerdictCache { return m.judgeVerdictCacheRef() }

// SetJudgeVerdictCacheEnabled wires the live resolver for
// autonomous.judge_verdict_cache_enabled. When set, it wins over the
// manager's Config snapshot at every lookup/store decision, so a runtime
// config set is honored without a restart. Passing nil restores the
// Config-based resolution (unset = enabled).
func (m *Manager) SetJudgeVerdictCacheEnabled(fn func() bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.judgeVerdictCacheEnabledFn = fn
}

// SetConfig replaces the runtime config (hot-reload entry).
func (m *Manager) SetConfig(cfg Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// gate_disagreement: unset or unrecognized reads as "warn" (writes are
	// rejected upstream in API.SetConfig); persist the canonical value so
	// GET exposes it.
	if cfg.GateDisagreement != "warn" && cfg.GateDisagreement != "block" {
		cfg.GateDisagreement = "warn"
	}
	// Gate scope: an unrecognized scope is treated as unset (empty) — a
	// runtime config write must never wedge scope resolution; the empty
	// value inherits, in order, the global value and the built-in
	// full default.
	if _, err := pipeline.ParseGateScope(cfg.DefaultQualityGates.Scope); err != nil {
		cfg.DefaultQualityGates.Scope = ""
	}
	// failure_escalation: an unset max_failures reads as 3 and a nil enabled
	// reads as true.
	cfg.FailureEscalation = normalizeFailureEscalationPolicy(cfg.FailureEscalation)
	m.cfg = cfg
	m.setIDRootsSnapshot(cfg)
}

// Config returns a copy of the current config.
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// EffectivePlanCoverage resolves the plan-coverage settings in effect
// from the manager's current config (Config.PlanCoverageCheck /
// .PlanCoverageMinRatio) via the canonical config normalizers: an empty
// unset mode becomes "block" (the safe default), a zero/negative min
// ratio becomes 1.0 (require full coverage), and a ratio above 1 is
// clamped to 1.0. It returns an error if the stored mode is not one of
// off|warn|block — callers must surface that error rather than guess a
// mode.
func (m *Manager) EffectivePlanCoverage() (config.PlanCoverageSettings, error) {
	cfg := m.Config()
	return config.EffectivePlanCoverage(cfg.PlanCoverageCheck, cfg.PlanCoverageMinRatio)
}

// EffectivePlanCoverageFilters resolves the plan-coverage finding filters
// in effect from the manager's current config (Config.
// PlanCoverageSuppressCreatedFiles / .PlanCoverageScopedRequirements /
// .PlanCoverageRequirementSections / .PlanCoverageMinRequirementChars)
// via the canonical config resolver: a nil pointer means the filter is
// on, an empty sections string means [scope constraints], and a
// non-positive minimum means the default of 30 characters. A zero-value
// Manager therefore resolves to both filters on, the default sections,
// and a minimum of 30 — the safe defaults.
func (m *Manager) EffectivePlanCoverageFilters() config.PlanCoverageFilters {
	cfg := m.Config()
	return config.EffectivePlanCoverageFilters(cfg.PlanCoverageSuppressCreatedFiles, cfg.PlanCoverageScopedRequirements,
		cfg.PlanCoverageRequirementSections, cfg.PlanCoverageMinRequirementChars)
}

// decomposeAttemptOutcome is the shared outcome validateAndStorePlan
// reports for one decompose attempt's parsed plan.
type decomposeAttemptOutcome int

const (
	// decomposeAttemptStored — every shared validation passed and the
	// stories are stored; the caller may finalize (see
	// finalizeDecomposedPlan).
	decomposeAttemptStored decomposeAttemptOutcome = iota
	// decomposeAttemptRetry — a retryable failure was recorded within
	// budget; the caller must loop back and retry the decompose.
	decomposeAttemptRetry
	// decomposeAttemptTerminal — the shared failure is terminal (budget
	// exhausted); the caller must surface the error (the helper has
	// already run failDecomposeAttempt).
	decomposeAttemptTerminal
)

// validateAndStorePlan is the SHARED validation + store tail that both
// decompose paths (Decompose and decomposeStreamingCore) ran as drifted
// copies of each other before this existed: the zero-story guard, the B124
// verification-script-coverage check, and SetStories (depends_on
// resolution + validation). Each step keeps the exact retry-with-budget
// (then draft-rollback) behavior the twins had, surfacing the retry/terminal
// distinction to the caller as decomposeAttemptOutcome.
func (m *Manager) validateAndStorePlan(prd *PRD, prdID string, s []Story, run uint64) (decomposeAttemptOutcome, error) {
	// A run that is no longer current writes nothing, a failure included.
	if !m.planRunCurrent(prdID, run) {
		return decomposeAttemptTerminal, errPlanRunEnded
	}
	// A valid-JSON plan with no usable stories must not be stored as a
	// finished decompose: a "content"-category failure, retryable within
	// the RetryPolicy budget and recorded as terminal when that budget is
	// exhausted (same path as below).
	if zerr := validateParsedPlan(s); zerr != nil {
		if m.retryDecomposeFailure(prd, "content", "decompose-zero-stories", zerr.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "decompose-zero-stories", zerr)
		return decomposeAttemptTerminal, zerr
	}
	// A read_only task that also declares files to change is contradictory:
	// clear the flag so the task keeps the tree lock.
	normalizeReadOnlyTasks(s)
	// B124 — kick back a tooled plan that skipped verification scripts
	// entirely despite planning real file changes. Content, not scope:
	// the plan is fixable by adding scripts, so it retries from the
	// content budget (AutoFixRetries fallback in resolveRetryPolicy), and
	// retryDecomposeFailure's hint feeds the offending task names into
	// the next attempt.
	if verr := validateVerificationScriptCoverage(prd.ProjectDir, s); verr != nil {
		if m.retryDecomposeFailure(prd, "content", "verification-script-coverage", verr.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "verification-script-coverage", verr)
		return decomposeAttemptTerminal, verr
	}
	// Unscoped tmux kill-server / kill-session -a in a spec or verification
	// script: a "scope"-category failure, same retry path as B124.
	if terr := validateNoUnscopedTmux(prd.ProjectDir, s); terr != nil {
		if m.retryDecomposeFailure(prd, "scope", "unscoped-tmux", terr.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "unscoped-tmux", terr)
		return decomposeAttemptTerminal, terr
	}
	// Release-version gate and verification-script scope gate: restored
	// here from main (they were duplicated in both decompose twins, and the
	// shared tail must enforce them for both paths).
	// Self-correction: when the release-version gate is the only content
	// failure, reword the fixed numbers instead of failing the plan.
	m.tryCorrectReleaseVersions(prd, s)
	if err := validateNoFixedReleaseVersion(s); err != nil {
		if m.retryDecomposeFailure(prd, "content", "release-version-fixed", err.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "release-version-fixed", err)
		return decomposeAttemptTerminal, err
	}
	if err := validateVerificationScriptScope(prd.ProjectDir, s); err != nil {
		if m.retryDecomposeFailure(prd, "scope", "verification-script-scope", err.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "verification-script-scope", err)
		return decomposeAttemptTerminal, err
	}
	// SetStories is where depends_on gets resolved + validated: it rejects
	// the whole plan (naming the exact bad entry or the cycle, storing
	// nothing) when a reference can't be resolved. A content rejection in
	// the same retry-then-terminal path — the only other error it can
	// return ("prd not found") cannot happen for a PRD loaded moments
	// ago and alive for the duration of this call.
	if err := m.store.setStoriesIf(prdID, s, func() bool { return m.planRunCurrentLocked(prdID, run) }); err != nil {
		if errors.Is(err, errPlanRunEnded) {
			return decomposeAttemptTerminal, err
		}
		if m.retryDecomposeFailure(prd, "content", "decompose-depends-on", err.Error()) {
			return decomposeAttemptRetry, nil
		}
		m.failDecomposeAttempt(prd, "decompose-depends-on", err)
		return decomposeAttemptTerminal, err
	}
	return decomposeAttemptStored, nil
}

// finalizeDecomposedPlan is the SHARED post-store tail of both decompose
// paths (formerly the copy-pasted block after each of their retry
// loops): clears the failure hint, attaches the deterministic
// plan-coverage report computed right at this moment (see
// recordPlanCoverage — stored in ALL modes, pinned to the effective
// plan-coverage settings at compute time so a later config flip
// can't re-interpret this stored report), transitions the PRD to
// needs_review with the decompose Decision + scope warnings, runs the
// BL268 persist-check, and removes the scratch decompose artifact.
func (m *Manager) finalizeDecomposedPlan(prd *PRD, prdID, backend, prompt, raw, title string, s []Story, rec *PlanningRecord, run uint64) (*PRD, error) {
	current := false
	m.store.WithLock(func() {
		if current = m.planRunCurrentLocked(prdID, run); !current {
			return
		}
		prd.LastDecomposeFailure = nil // success — clear the single-use hint
		prd.DecomposeSessionFailures = 0
		prd.AutoPlanStarts = 0
		if rec != nil {
			// Stored with the PRD save below, so the record lands atomically with the plan.
			prd.PlanningRecord = rec
		}
	})

	if !current {
		return nil, errPlanRunEnded
	}

	// Drop tasks whose whole purpose is an artefact the change record
	// generates, so coverage and scope lint see the plan that will run.
	var genDropNotes []string
	if kept, notes := m.dropGeneratedPlanTasks(s); len(notes) > 0 {
		s, genDropNotes = kept, notes
		m.store.WithLock(func() {
			if m.planRunCurrentLocked(prdID, run) {
				prd.Story = kept
			}
		})
	}

	settings, serr := m.effectivePlanCoverage(prd)
	if serr != nil {
		// A plan-coverage mode that cannot be resolved is a config
		// error; do not leave the PRD half-finalized.
		m.failDecomposeAttempt(prd, "plan-coverage-config", serr)
		return nil, serr
	}
	// Compute + store the deterministic (non-LLM) coverage report BEFORE
	// saving the PRD so it lands atomically with the validated plan it
	// describes — in off/warn/block alike.
	m.recordPlanCoverage(prd, s, settings)

	// BL191 Q1: operator review/approve gate. Status lands in needs_review
	// rather than active/running. Approve / Reject / RequestRevision are
	// the explicit transitions out.
	// Smoke verification: apply the configured smoke-task verification
	// backend/model while the PRD is still needs_review (the state where
	// an operator can still see + correct it). Never clobbers explicit
	// per-task overrides; no-op unless smoke_verification_backend /
	// smoke_verification_model are set. See ApplySmokeVerificationOverrides.
	scopeWarnings := append(m.planScopeWarnings(prd, s), genDropNotes...)
	scopeWarnings = append(scopeWarnings, LintCombinedDocs(s)...)
	var reviewOld PRDStatus
	reviewMode := m.effectivePlanReviewMode(prd)
	m.store.WithLock(func() {
		// Checked in the lock that ends the run: a cancel, reset or later run
		// since the plan was stored keeps the Automaton out of needs_review.
		if current = m.planRunCurrentLocked(prdID, run); !current {
			return
		}
		applyPlannedTitle(prd, title)
		ApplySmokeVerificationOverrides(prd, m.cfg.SmokeVerificationBackend, m.cfg.SmokeVerificationModel)
		reviewOld = prd.Status
		prd.Status = PRDNeedsReview
		// The run ends with this save: its planner record goes in the same
		// write as the plan, so no restart can take the plan for unfinished.
		clearPlannerFields(prd)
		if reviewMode != PlanReviewModeOff {
			// Saved with the plan, so a restart during the review never
			// leaves a plan that looks ready to approve, and the review of an
			// earlier plan never stands for this one.
			prd.PlanReview = &PlanReviewVerdict{Pending: true, Severity: "medium", Summary: planReviewPendingSummary, Mode: reviewMode, At: time.Now()}
		}
		prd.Decisions = append(prd.Decisions, Decision{
			At:            time.Now(),
			Kind:          "decompose",
			Backend:       backend,
			PromptChars:   len(prompt),
			ResponseChars: len(raw),
			Actor:         "autonomous",
		})
		prd.ScopeWarnings = scopeWarnings
	})
	if !current {
		return nil, errPlanRunEnded
	}
	// Task-type routing: every task the planner materialized gets the active
	// profile's row (a no-op while routing is off), before approval.
	m.ApplyTaskRoutingToPRD(prd)
	// A save failure here is a real decompose failure: route it through
	// the shared give-up tail (log, keep artifact, record
	// LastDecomposeFailure, roll back to PRDDraft) rather than returning
	// a bare error that strands the completed session's output.
	if err := m.store.SavePRD(prd); err != nil {
		m.failDecomposeAttempt(prd, "decompose-persist", err)
		return nil, err
	}
	// Only the persisted state counts: a decompose whose stories did not
	// land in the store is a failure, and its output artifact is kept.
	if perr := m.checkPersistedDecompose(prdID); perr != nil {
		m.failDecomposeAttempt(prd, "decompose-persist", perr)
		return nil, perr
	}
	// Removed before the review, which can outlive the daemon.
	RemoveDecomposeOutputArtifact(m.dataDir, prdID)
	// Plan review (2026-10-17 gate): pre-approval judgment over the
	// just-decomposed plan. Runs before the status emit so the verdict
	// decision row lands right after the decompose row. Never fails
	// Decompose — a reviewer outage is recorded as a verdict, not an
	// error (see plan_review.go).
	m.runPlanReviewFor(prd, s, "", run)
	m.emitPRDStatus(prd, reviewOld, m.lastDecisionLocked(prd, "decompose"), nil)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// gateDisagreementPolicy returns the effective autonomous.gate_disagreement
// policy read by the executor: "block" when configured, "warn" otherwise
// (unset or unrecognized values read as "warn").
func (m *Manager) gateDisagreementPolicy() string {
	m.mu.Lock()
	p := m.cfg.GateDisagreement
	m.mu.Unlock()
	if p == "block" {
		return "block"
	}
	return "warn"
}

// Store exposes the underlying store (REST handlers and tests use it).
func (m *Manager) Store() *Store { return m.store }

// AutomationStore exposes the AutomationStore (REST handlers and tests).
func (m *Manager) AutomationStore() *AutomationStore { return m.automations }

// CreatePRD records a draft PRD without decomposing — call Decompose
// next or pass to Run() which decomposes lazily.
func (m *Manager) CreatePRD(spec, projectDir, backend, model string, effort Effort) (*PRD, error) {
	return m.createPRD(spec, projectDir, backend, model, effort, "")
}

// CreatePRDWithParent is CreatePRD for an Automaton that has a parent: it
// records the parent link and depth, then lets the child inherit from the
// parent (inheritFromParent, autonomous.automation.child_inherit). A non-empty
// projectDir, backend or model is explicit and wins over inheritance. An empty
// parentPRDID is plain CreatePRD; an unknown parent is refused.
func (m *Manager) CreatePRDWithParent(spec, projectDir, backend, model string, effort Effort, parentPRDID string) (*PRD, error) {
	return m.createPRD(spec, projectDir, backend, model, effort, strings.TrimSpace(parentPRDID))
}

// createPRD is the body of CreatePRD and CreatePRDWithParent.
func (m *Manager) createPRD(spec, projectDir, backend, model string, effort Effort, parentPRDID string) (*PRD, error) {
	if err := m.checkInjectionGuard("prd spec", spec); err != nil {
		return nil, err
	}
	var parent *PRD
	if parentPRDID != "" {
		p, ok := m.store.GetPRD(parentPRDID)
		if !ok {
			return nil, fmt.Errorf("create prd: parent prd %q not found", parentPRDID)
		}
		parent = p
	}
	if err := validateModelForBackend(backend, model); err != nil {
		return nil, fmt.Errorf("create prd: %w", err)
	}
	prd, err := m.store.CreatePRD(spec, projectDir, backend, model, effort)
	if err != nil {
		return nil, err
	}
	// BL303 S2 T09 — apply default skills from config.
	m.mu.Lock()
	defaults := append([]string{}, m.cfg.DefaultSkills...)
	m.mu.Unlock()
	if len(defaults) > 0 {
		m.store.WithLock(func() { prd.Skills = defaults })
		_ = m.store.SavePRD(prd)
	}
	// BL407 Phase 5 — apply the daemon-wide AutoPR default at creation
	// time, same shape as DefaultSkills above; a project/ Automaton tier
	// sets the default for its Automata when it does
	// (effectiveDefaultAutoPR).
	if defaultAutoPR := m.effectiveDefaultAutoPR(prd); defaultAutoPR && !prd.Git.AutoPR {
		m.store.WithLock(func() { prd.Git.AutoPR = true })
		_ = m.store.SavePRD(prd)
	}
	// Resolve the initial capacity-queue priority from the kind table
	// when nothing was set explicitly: the effective kind (feature, bug,
	// other or maintenance) picks its entry from
	// autonomous.priority_by_kind, falling back to the "other" entry.
	// SetPRDPriority still outranks this; the source is recorded on the
	// record so the choice stays auditable.
	if prio, src := ResolvePriority(prd, m.PriorityByKind()); src != PrioritySourceExplicit {
		if prd.Priority != prio || prd.PrioritySource != src {
			m.store.WithLock(func() {
				prd.Priority = prio
				prd.PrioritySource = src
				prd.UpdatedAt = time.Now()
			})
			_ = m.store.SavePRD(prd)
		}
	}
	// A child starts from its parent's setup (child_inherit.go). It runs after
	// the defaults above so inherited values replace them, and before defect
	// intake so a child that joined its parent's Automation is not offered
	// elsewhere.
	if parent != nil {
		m.store.WithLock(func() {
			prd.ParentPRDID = parent.ID
			prd.Depth = parent.Depth + 1
		})
		_ = m.store.SavePRD(prd)
		m.inheritFromParent(prd, parent, childExplicit{
			ProjectDir: projectDir != "",
			Backend:    backend != "",
			Model:      model != "",
		})
	}
	// Defect intake (defect_intake.go): an Automaton filed with kind bug is
	// offered to the Automation named by autonomous.defect_intake_automation
	// when that setting is set; the outcome (offered / not_configured /
	// skipped / error) is recorded on the Automaton (prd.DefectIntake).
	// Never fails the filing.
	m.intakeDefect(prd)
	return prd, nil
}

// SetSkillsDir wires the path to the skills directory (BL303 S2 T08).
// When set, Manager.loadSkillGuardrails reads skill manifests to register
// skill-contributed guardrails before PRD execution.
func (m *Manager) SetSkillsDir(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skillsDir = dir
}

// routedPlanForDecompose resolves the planner for a decompose. Decompose()
// and decomposeStreamingCore() are twins and both call it, so they cannot
// drift. Precedence (explicit settings never change): the PRD's own
// decomposition_profile / decomposition_model; then the Automaton's planning
// backend and model (effectivePlanning); then routing (RoutePlanner over
// cfg.PlanningRouting); then the global planning backend and model.
// Routing runs the ladder only when it is enabled, not shadow and not a
// fallback; shadow and fallback decisions are recorded and the planner is
// left as effectivePlanning returns it.
func routedPlanForDecompose(prd *PRD, auto *Automation, cfg Config) routedPlan {
	backend, model := effectivePlanning(auto, cfg)
	rp := routedPlan{Backend: backend, Model: model}
	if prd.DecompositionProfile != "" || prd.DecompositionModel != "" {
		return rp
	}
	if auto != nil && (auto.PlanningBackend != "" || auto.PlanningModel != "") {
		return rp
	}
	if !cfg.PlanningRouting.Enabled {
		return rp
	}
	d := RoutePlanner(routeInputForPRD(prd), cfg.PlanningRouting, time.Now)
	rp.Decision = &d
	if d.Shadow || d.Fallback || len(d.Planners) == 0 {
		return rp
	}
	rp.UseLadder = true
	rp.Planners = d.Planners
	rp.Ladder = cfg.PlanningRouting.Ladders[d.LadderName]
	rp.Backend, rp.Model = d.Planners[0].Backend, d.Planners[0].Model
	return rp
}

// Decompose calls the LLM via the configured DecomposeFn and persists
// the resulting story tree. Returns the updated PRD.
//
// BL191 (v5.2.0) — status transitions: PRDDraft (or PRDRevisionsAsked)
// → PRDPlanning → PRDNeedsReview. The operator must explicitly
// Approve before Run is allowed; see Manager.Approve and Manager.Run.
// Planning records a Decision row on the PRD with the LLM call
// metadata (backend, prompt size, response size).
func (m *Manager) Decompose(prdID string) (result *PRD, retErr error) {
	return m.decomposePlan(prdID, nil, nil)
}

// decomposePlan is the planning loop. With resume set it carries on a run a
// restart interrupted: resume is the first round's outcome, judged exactly as
// one the loop ran itself, and beforeRound (optional) is called before each
// further planner it starts.
func (m *Manager) decomposePlan(prdID string, resume *plannerRound, beforeRound func()) (result *PRD, retErr error) {
	resumed := resume != nil
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if m.decompose == nil && !resumed {
		return nil, fmt.Errorf("decompose fn not configured")
	}
	if prd.IsTemplate {
		return nil, fmt.Errorf("prd %q is a template; instantiate it first", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if err := m.refuseClosedWork(prd); err != nil {
		return nil, err
	}
	// BL407 Phase 1 extension (found live 2026-10-11 creating BL404's
	// own PRD): session-based decompose needs a real project_dir, same
	// as Run() does, so a worktree-mode PRD gets one here too — not
	// just at Run() time, which decompose happens well before. See
	// ensureWorktreeIfConfigured's own doc comment.
	if created, werr := m.ensureWorktreeIfConfigured(prd); werr != nil {
		return nil, fmt.Errorf("prd %q worktree setup: %w", prdID, werr)
	} else if created {
		log.Printf("[autonomous] prd=%s worktree created at %s (branch=%s) for decompose", prdID, prd.ProjectDir, prd.Git.Branch)
	}
	// v8.20.0 — use the per-PRD planning backend (decomposition_profile) when
	// set; otherwise fall back to the global planning_backend config. The
	// execution backend (Backend) is reserved for task sessions only.
	// The Automation's planning fields sit between the PRD's own
	// decomposition fields and the global planning config. Twin in
	// decomposeStreamingCore(); keep both in sync.
	rp := routedPlanForDecompose(prd, m.AutomationForPRD(prd), m.cfg)
	planBackend, planGlobalModel := rp.Backend, rp.Model
	planRec := rp.plainRecord(time.Now())
	defer m.recordPlanningOnFailure(prd, &planRec, &retErr)
	backend := prd.DecompositionProfile
	if backend == "" {
		backend = planBackend
	}
	effort := prd.Effort
	if effort == "" {
		effort = Effort(m.cfg.PlanningEffort)
	}
	// Mark in-flight so the operator can see it from /api/autonomous/prds/{id}.
	// Also persists the worktree assignment above in the same write. The status
	// bump is a plain field write on the store's shared *PRD, so it must run under
	// the store lock to be ordered against a concurrent SnapshotPRD deep copy and
	// persist's JSON encoding (see Store.WithLock); the prior value is captured in
	// the same critical section. SavePRD below keeps its Rev bump, test hooks and
	// decision trims unchanged.
	// A new run carries nothing over from an earlier one. A resumed run keeps
	// its record and round copy.
	run, planOld, serr := m.startPlanRun(prd, resume)
	if serr != nil {
		return nil, serr
	}
	// Planning ends on every return path; drop any planner session it recorded.
	// A run the daemon's stop interrupted has not ended: the next start needs
	// the record to carry it on.
	interrupted := false
	defer func() {
		if !m.planRunLatest(prdID, run) {
			planRec = nil // the Automaton moved on: write nothing more
		}
		if !interrupted {
			m.clearRunPlannerSession(prdID, run)
		}
	}()
	if m.store.SavePRD(prd) == nil && planOld != PRDPlanning {
		m.emitPRDStatus(prd, planOld, nil, nil)
	}

	// Record which rules/context files the planner is pointed at (see
	// rules_context_record.go) before the prompt is built, so the plan it
	// produces can be traced to the rules it was made under; a missing
	// file is stated plainly in the record and on the decision timeline.
	if !resumed {
		m.recordRulesContext(prd)
	}

	// BL387 Phase 2a — enrich decomposer prompt with prior context from project-shared.
	prompt := fmt.Sprintf(PlanningPrompt, prd.Spec)
	m.mu.Lock()
	ctxFn := m.memoryContextFn
	m.mu.Unlock()
	if ctxFn != nil && prd.ProjectDir != "" {
		if priorCtx, cerr := ctxFn(context.Background(), prd.ProjectDir, prd.Spec, 15); cerr == nil && priorCtx != "" {
			prompt = fmt.Sprintf(PlanningPrompt, prd.Spec+"\n\n"+priorCtx)
		}
	}
	// BL406 — see rules_context.go. Found live 2026-10-11: this was
	// promised by the plan's own Context section and never implemented.
	rulesSuffix, digestInjected, digestBytes := m.rulesContextSuffixFor(prd, planningRulesBackend(backend))
	prompt += rulesSuffix
	m.SetRulesContextDigest(prd, digestInjected, digestBytes)
	prompt = appendLevelsAbove(prompt, m.AutomationForPRD(prd), nil)
	// BL416 Phase 2 — see verification_script_prompt.go. Twin call in decomposeStreamingCore(); keep both in sync.
	// The digest, when due, is already in rulesSuffix above.
	prompt += m.verificationScriptSuffixFor(prd, planningRulesBackend(backend), false)

	prompt += m.loadStepSuffix(prd)
	prompt += m.generatedArtefactPlanSuffix()
	// Decompose guidance (decompose_guidance.go): the operator's
	// autonomous.decompose_guidance — literal text, or a file whose
	// contents are the guidance — otherwise generated from the active
	// decompose-lint rules the hook will record against. Empty = no-op.
	prompt += m.decomposeGuidanceBlock()

	kindOf := m.plannerKinds()
	planModel := resolvePlannedModel(kindOf, backend, prd.DecompositionModel, prd.Backend, prd.Model, planBackend, planGlobalModel, m.cfg.VerificationModel)
	// v9.10.19 — a pi-family decompose session must launch with an explicit
	// non-empty model — never its host's built-in default (on a federated
	// peer that would be the operator-local node model the session exists
	// to replace). A config failure retries nothing, so fail immediately
	// (no infra retry budget consumed) and record the reason loud.
	if serr := RequirePinnedModel(pairingBackend(kindOf, backend), planModel,
		"the PRD's decomposition_model", "autonomous.planning_model", "the PRD's model", "autonomous.verification_model"); serr != nil {
		m.failDecomposeAttempt(prd, "decompose-config", serr)
		return nil, serr
	}
	// A recovered round is judged by the loop below; the ladder starts its
	// own planners.
	if rp.UseLadder && !resumed {
		updated, _, lerr := m.decomposeViaLadder(prd, prdID, rp, prompt, effort, run)
		if lerr != nil {
			if m.planningInterrupted(lerr) {
				interrupted, planRec = true, nil
			}
			return nil, lerr
		}
		return updated, nil
	}
	newRound := func() {
		if resumed && beforeRound != nil {
			beforeRound()
		}
	}
	// BL410 remediation (2026-10-13) — bounded, hint-fed retry for an
	// classified decompose failure, instead of immediately rolling back to
	// PRDDraft on the very first failure. Parse failures are included: a
	// written-but-unparseable plan is a content judgement (never an infra
	// one) and gets its one guided content retry below, the parse error
	// riding back to the planner as the next attempt's guidance. See
	// retryDecomposeFailure's doc comment for the full rationale; see
	// decomposeStreamingCore's identical loop for the twin copy this
	// drifted-duplicate pair requires; both tails now route through the
	// shared validateAndStorePlan + finalizeDecomposedPlan helpers below.
	for {
		attemptPrompt := prompt
		if prd.LastDecomposeFailure != nil {
			attemptPrompt += fmt.Sprintf("\n\nYour previous attempt failed: %s\nFix this in your next response.", prd.LastDecomposeFailure.Detail)
		}
		var r string
		var derr error
		recoveredRound := resume != nil
		if resume != nil {
			r, derr, resume = resume.raw, resume.err, nil
		} else if m.decompose == nil {
			derr = errors.New("decompose fn not configured")
		} else {
			newRound()
			r, derr = m.decomposeAdmitted(prd, backend, planModel, DecomposeRequest{Spec: attemptPrompt, Backend: backend, Effort: effort, Model: planModel, ProjectDir: prd.ProjectDir, ScopeBlock: ScopeBlock(prd), PRDID: prd.ID, TimeoutSeconds: m.cfg.PlanningTimeoutSeconds, run: run})
		}
		if derr != nil {
			if errors.Is(derr, errDecomposeCancelled) {
				// Operator cancel/reject dropped the planner from the queue:
				// the PRD already holds a terminal status, so no retry budget
				// and no draft rollback (failDecomposeAttempt would clobber it).
				return nil, derr
			}
			if m.planningInterrupted(derr) {
				interrupted, planRec = true, nil
				return nil, derr
			}
			if isOneShotNoOutput(derr) {
				if m.noteDecomposeSessionFailure(prd, backend, planModel, derr) {
					return nil, derr
				}
				continue
			}
			if !inference.IsUseRefused(derr) && m.retryDecomposeFailure(prd, "infra", "decompose-llm", derr.Error()) {
				continue
			}
			m.failDecomposeAttempt(prd, "decompose-llm", derr)
			return nil, fmt.Errorf("LLM plan: %w", derr)
		}
		var stopped error
		t, r, s, perr := m.parseAndLintDecompose(prd, r,
			func(feedback string) (string, string, []Story, error) {
				newRound()
				title, raw, stories, rerr := m.retryDecomposeWithFeedback(prd, backend, planModel, effort, prompt+feedback, run)
				if m.planningInterrupted(rerr) || errors.Is(rerr, errDecomposeCancelled) {
					stopped = rerr
				}
				return title, raw, stories, rerr
			})
		if stopped != nil {
			// The lint keeps the last plan when its retry fails; a retry the
			// stop or a cancel ended must not turn a refused plan into the
			// saved one. Only a stopped run keeps its record.
			if !errors.Is(stopped, errDecomposeCancelled) {
				interrupted, planRec = true, nil
			}
			return nil, stopped
		}
		if perr != nil {
			// Written-verdict class (2026-10-19 incident; same class as
			// BL478's 28KB-discarded-plan bug): a parse failure means the
			// session wrote an output file that failed to parse — a verdict
			// was produced, so this is NOT an infra-category failure and
			// never consumes infra retry budget. It IS a fixable content
			// failure: the parse error names the offending field and task,
			// so record it as the next attempt's guidance (the loop's
			// LastDecomposeFailure hint) and let the planner fix it within
			// the content budget (AutoFixRetries, default 1). Only when the
			// content budget is spent does the attempt fail.
			// Not-valid-JSON output is retried within the content budget; a
			// panic, an over-size or empty output and a recovered round are not.
			if m.retryDecomposeParseFailure(prd, perr, recoveredRound) {
				continue
			}
			m.failDecomposeAttempt(prd, "decompose-parse", perr)
			return nil, perr
		}
		// (The parse above also ran the decompose-lint hook, in parseAndLintDecompose, and a panic in either step was recovered into the named DecomposeOutputError.)
		// Decompose-lint hook (decompose_lint_hook.go), between a successful
		// parse and the shared store tail: off is a complete no-op; shadow
		// records findings on the PRD; enforce re-runs the decomposer within
		// decompose_lint.max_retries, feeding the current findings back into
		// the prompt, then records what remained. The hook never fails the
		// decompose — findings attach to the stored PRD, never fatal.
		// decomposeStreamingCore keeps its identical call in sync.
		// SHARED validation + store tail for the parsed plan (see
		// validateAndStorePlan) — the single source of truth both
		// decompose paths now call: retryable failures loop back into
		// the hint-fed retry above, terminal failures are already
		// recorded and surface to the caller, and success finalizes
		// through the shared tail (finalizeDecomposedPlan).
		switch outcome, oerr := m.validateAndStorePlan(prd, prdID, s, run); outcome {
		case decomposeAttemptRetry:
			continue
		case decomposeAttemptTerminal:
			return nil, oerr
		default: // decomposeAttemptStored — plan validated and stored.
			updated, ferr := m.finalizeDecomposedPlan(prd, prdID, backend, prompt, r, t, s, planRec, run)
			if ferr != nil {
				return nil, ferr
			}
			return updated, nil
		}
	}
}

// StoryCallback is called by decomposeStreamingCore as each story
// becomes available. index is 0-based; total is the total story count.
// The callback must not block.
type StoryCallback func(index int, total int, story Story)

// DecomposeStreaming satisfies the server.AutonomousAPI interface.
// cb receives each story as an any-typed Story value so the server
// package doesn't need to import internal/autonomous.
//
// BL328 — used by the async POST /decompose handler.
func (m *Manager) DecomposeStreaming(prdID string, cb func(index, total int, story any)) (any, error) {
	var wrapped StoryCallback
	if cb != nil {
		wrapped = func(index, total int, s Story) { cb(index, total, s) }
	}
	return m.decomposeStreamingCore(prdID, wrapped)
}

// decomposeStreamingCore is the typed implementation used internally and
// by tests. It runs the LLM planning phase and calls cb for each story.
func (m *Manager) decomposeStreamingCore(prdID string, cb StoryCallback) (result *PRD, retErr error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if m.decompose == nil {
		return nil, fmt.Errorf("decompose fn not configured")
	}
	if prd.IsTemplate {
		return nil, fmt.Errorf("prd %q is a template; instantiate it first", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if err := m.refuseClosedWork(prd); err != nil {
		return nil, err
	}
	// BL407 Phase 1 extension — see Decompose()'s identical call for
	// the full explanation. decomposeStreamingCore is a drifted
	// duplicate of Decompose() by design history (see this function's
	// own "operator-reported" comment below); kept in sync here too
	// rather than risk a third hand-copied gate.
	if created, werr := m.ensureWorktreeIfConfigured(prd); werr != nil {
		return nil, fmt.Errorf("prd %q worktree setup: %w", prdID, werr)
	} else if created {
		log.Printf("[autonomous] prd=%s worktree created at %s (branch=%s) for decompose", prdID, prd.ProjectDir, prd.Git.Branch)
	}
	// The Automation's planning fields sit between the PRD's own
	// decomposition fields and the global planning config. Twin in
	// Decompose(); keep both in sync.
	rp := routedPlanForDecompose(prd, m.AutomationForPRD(prd), m.cfg)
	planBackend, planGlobalModel := rp.Backend, rp.Model
	planRec := rp.plainRecord(time.Now())
	defer m.recordPlanningOnFailure(prd, &planRec, &retErr)
	backend := prd.DecompositionProfile
	if backend == "" {
		backend = planBackend
	}
	effort := prd.Effort
	if effort == "" {
		effort = Effort(m.cfg.PlanningEffort)
	}
	// Mark in-flight. Also persists the worktree assignment above.
	// Same lock-ordered status bump as Decompose() (see Store.WithLock); the
	// prior value is captured in the same critical section.
	run, planOld, serr := m.startPlanRun(prd, nil)
	if serr != nil {
		return nil, serr
	}
	// Planning ends on every return path; drop any planner session it recorded.
	// A run the daemon's stop interrupted keeps it — see decomposePlan.
	interrupted := false
	defer func() {
		if !m.planRunLatest(prdID, run) {
			planRec = nil
		}
		if !interrupted {
			m.clearRunPlannerSession(prdID, run)
		}
	}()
	if m.store.SavePRD(prd) == nil {
		m.emitPRDStatus(prd, planOld, nil, nil)
	}

	// Record which rules/context files the planner is pointed at (see
	// rules_context_record.go) before the prompt is built, so the plan it
	// produces can be traced to the rules it was made under; a missing
	// file is stated plainly in the record and on the decision timeline.
	m.recordRulesContext(prd)

	// BL387 Phase 2a — enrich decomposer prompt with prior context from project-shared.
	prompt := fmt.Sprintf(PlanningPrompt, prd.Spec)
	m.mu.Lock()
	ctxFn2 := m.memoryContextFn
	m.mu.Unlock()
	if ctxFn2 != nil && prd.ProjectDir != "" {
		if priorCtx, cerr := ctxFn2(context.Background(), prd.ProjectDir, prd.Spec, 15); cerr == nil && priorCtx != "" {
			prompt = fmt.Sprintf(PlanningPrompt, prd.Spec+"\n\n"+priorCtx)
		}
	}
	// BL406 — see rules_context.go and Decompose()'s identical call.
	rulesSuffix, digestInjected, digestBytes := m.rulesContextSuffixFor(prd, planningRulesBackend(backend))
	prompt += rulesSuffix
	m.SetRulesContextDigest(prd, digestInjected, digestBytes)
	prompt = appendLevelsAbove(prompt, m.AutomationForPRD(prd), nil)
	// BL416 Phase 2 — see verification_script_prompt.go. Twin call in Decompose(); keep both in sync.
	// The digest, when due, is already in rulesSuffix above.
	prompt += m.verificationScriptSuffixFor(prd, planningRulesBackend(backend), false)

	prompt += m.loadStepSuffix(prd)
	prompt += m.generatedArtefactPlanSuffix()
	// Decompose guidance (decompose_guidance.go) — identical to
	// Decompose()'s call above; one source for the block's format.
	prompt += m.decomposeGuidanceBlock()

	// Operator-reported: a PRD configured for claude-code kept running
	// decompose against the daemon's global qwen default instead. Root
	// cause: this streaming path is a drifted duplicate of Decompose()'s
	// setup and was missing the per-PRD DecompositionModel tier entirely,
	// jumping straight to the global default whenever one was configured
	// — backend resolution above was correct (so the claude CLI launched
	// fine), but the --model argument fed into it was always wrong.
	// Restored to the same tiered resolution Decompose() uses.
	kindOf := m.plannerKinds()
	planModel2 := resolvePlannedModel(kindOf, backend, prd.DecompositionModel, prd.Backend, prd.Model, planBackend, planGlobalModel, m.cfg.VerificationModel)
	// v9.10.19 — pi-family decompose session: explicit non-empty model or
	// loud failure, never the host's built-in default (see the twin check
	// in Decompose above). Config failure: fail immediately, no retry budget.
	if serr := RequirePinnedModel(pairingBackend(kindOf, backend), planModel2,
		"the PRD's decomposition_model", "autonomous.planning_model", "the PRD's model", "autonomous.verification_model"); serr != nil {
		m.failDecomposeAttempt(prd, "decompose-config", serr)
		return nil, serr
	}
	if rp.UseLadder {
		updated, stories, lerr := m.decomposeViaLadder(prd, prdID, rp, prompt, effort, run)
		if lerr != nil {
			if m.planningInterrupted(lerr) {
				interrupted, planRec = true, nil
			}
			return nil, lerr
		}
		if cb != nil {
			for i := range stories {
				cb(i, len(stories), stories[i])
			}
		}
		return updated, nil
	}
	// BL410 remediation (2026-10-13) — see Decompose()'s identical loop
	// for the full explanation; retryDecomposeFailure is the shared
	// helper both copies of this drifted-duplicate pair call, so the
	// retry logic itself exists in exactly one place; the retry loop and
	// both tails now share the validateAndStorePlan +
	// finalizeDecomposedPlan helpers (see Decompose above).
	for {
		attemptPrompt := prompt
		if prd.LastDecomposeFailure != nil {
			attemptPrompt += fmt.Sprintf("\n\nYour previous attempt failed: %s\nFix this in your next response.", prd.LastDecomposeFailure.Detail)
		}
		r, derr := m.decomposeAdmitted(prd, backend, planModel2, DecomposeRequest{Spec: attemptPrompt, Backend: backend, Effort: effort, Model: planModel2, ProjectDir: prd.ProjectDir, ScopeBlock: ScopeBlock(prd), PRDID: prd.ID, TimeoutSeconds: m.cfg.PlanningTimeoutSeconds, run: run})
		if derr != nil {
			if errors.Is(derr, errDecomposeCancelled) {
				// Same as Decompose() above: a cancelled/rejected PRD is not a
				// decompose failure — keep its terminal status, don't retry.
				return nil, derr
			}
			if m.planningInterrupted(derr) {
				interrupted, planRec = true, nil
				return nil, derr
			}
			if isOneShotNoOutput(derr) {
				if m.noteDecomposeSessionFailure(prd, backend, planModel2, derr) {
					return nil, derr
				}
				continue
			}
			if !inference.IsUseRefused(derr) && m.retryDecomposeFailure(prd, "infra", "decompose-llm", derr.Error()) {
				continue
			}
			m.failDecomposeAttempt(prd, "decompose-llm", derr)
			return nil, fmt.Errorf("LLM plan: %w", derr)
		}
		var stopped error
		t, r, s, perr := m.parseAndLintDecompose(prd, r,
			func(feedback string) (string, string, []Story, error) {
				title, raw, stories, rerr := m.retryDecomposeWithFeedback(prd, backend, planModel2, effort, prompt+feedback, run)
				if m.planningInterrupted(rerr) || errors.Is(rerr, errDecomposeCancelled) {
					stopped = rerr
				}
				return title, raw, stories, rerr
			})
		if stopped != nil {
			if !errors.Is(stopped, errDecomposeCancelled) {
				interrupted, planRec = true, nil
			}
			return nil, stopped
		}
		if perr != nil {
			// See Decompose()'s identical branch: a parse failure is a
			// written verdict (non-empty content only returns when the
			// output file was written), so it never consumes infra budget —
			// but it DOES retry within the content budget, the parse error
			// (naming the failing field and task) riding back to the
			// planner as the next attempt's guidance. Only spent budget
			// fails the attempt.
			// Not-valid-JSON output is retried within the content budget; a
			// panic, an over-size or empty output is terminal.
			if m.retryDecomposeParseFailure(prd, perr, false) {
				continue
			}
			m.failDecomposeAttempt(prd, "decompose-parse", perr)
			return nil, perr
		}
		// Decompose-lint hook (decompose_lint_hook.go) — identical to
		// Decompose()'s call; see the hook's doc comment for the full
		// off / shadow / enforce contract (never fails the decompose).
		// Same SHARED validation + store tail as Decompose (see
		// validateAndStorePlan) — kept in one place rather than a second
		// drifted copy; retry/terminal outcomes are handled identically.
		switch outcome, oerr := m.validateAndStorePlan(prd, prdID, s, run); outcome {
		case decomposeAttemptRetry:
			continue
		case decomposeAttemptTerminal:
			return nil, oerr
		default: // decomposeAttemptStored — plan validated and stored.
			updated, ferr := m.finalizeDecomposedPlan(prd, prdID, backend, prompt, r, t, s, planRec, run)
			if ferr != nil {
				return nil, ferr
			}
			// Yield stories via callback after finalizing (s IS the
			// stored slice — IDs included, mutated in place by SetStories).
			if cb != nil {
				for i := range s {
					cb(i, len(s), s[i])
				}
			}
			return updated, nil
		}
	}
}

// refuseHeld returns an error when the Automaton is on hold, and nil
// otherwise. Every path that starts or advances work calls it first: a held
// Automaton waits by operator decision, so nothing runs, approves, decomposes,
// resets or requeues it until the operator releases the hold. The error names
// the hold reason. It reads the record under the store lock, so call it with
// no store lock held.
func (m *Manager) refuseHeld(prd *PRD) error {
	if prd == nil {
		return nil
	}
	var held bool
	var reason string
	m.store.WithLock(func() {
		if NormalizePRDStatus(prd.Status) != PRDHeld {
			return
		}
		held = true
		reason = "no reason recorded"
		if prd.Hold != nil && strings.TrimSpace(prd.Hold.Reason) != "" {
			reason = strings.TrimSpace(prd.Hold.Reason)
		}
	})
	if !held {
		return nil
	}
	return fmt.Errorf("automaton %q is held (%s); release the hold first", prd.ID, reason)
}

// Approve transitions a PRD from needs_review → approved so the loop /
// Manager.Run is allowed to start workers. BL191 Q1.
func (m *Manager) Approve(prdID, actor, note string) (*PRD, error) {
	followed := m.followedByAutomation(prdID)
	prd, err := m.approve(prdID, actor, note)
	if err == nil && !followed {
		// This call starts nothing, which must not leave a live Automation
		// member waiting in silence.
		if view, ok := m.store.SnapshotPRD(prdID); ok {
			if _, mem := m.liveMember(view); mem != nil {
				m.noteApproveNotStarted(prdID, "this approval (such as a held-question answer) only records the approval")
			}
		}
	}
	return prd, err
}

// approve is Approve without the not-started record, for API.Approve, which
// tries the start itself.
func (m *Manager) approve(prdID, actor, note string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if err := m.refuseClosedWork(prd); err != nil {
		return nil, err
	}
	if err := m.refuseMainCheckout(prd); err != nil {
		return nil, err
	}
	// The checks below read a copy taken under the store lock: a plan review
	// or a planning run may be writing the stored record.
	view, ok := m.store.SnapshotPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if view.Status != PRDNeedsReview && view.Status != PRDRevisionsAsked {
		return nil, fmt.Errorf("prd %q status %q is not approvable", prdID, view.Status)
	}
	// Plan-coverage gate (block mode = the demonstrated default): a
	// stored, failing plan-coverage report blocks approval unless the
	// operator acknowledged THAT exact failing surface — an unmatched
	// requirement set or structural findings are never approved past
	// silently (see planCoverageApprovalGate and
	// AcknowledgePlanCoverage).
	if gerr := m.planCoverageApprovalGate(prdID, view); gerr != nil {
		return nil, gerr
	}
	// Plan review gate (2026-10-17): in "block" mode a negative verdict
	// recorded by runPlanReview refuses approval until it is replaced
	// (review re-run or re-decompose with ok:true). A degraded verdict
	// (reviewer outage / unparseable / skipped) never blocks. A plan review the
	// judge held (it timed out on every backend) refuses approval in every mode,
	// since no judge checked the plan.
	if mode := m.effectivePlanReviewMode(view); mode != PlanReviewModeOff {
		if v := view.PlanReview; v != nil && v.Pending {
			return nil, fmt.Errorf("plan review blocks approval of prd %q (mode %s): %s; wait for it, or run it again with plan-review", prdID, mode, planReviewPendingSummary)
		}
		if v := view.PlanReview; v != nil && !v.Ok && !v.ReviewerFailed && (mode == PlanReviewModeBlock || v.Held) {
			msg := v.Summary
			if cats := planReviewCategories(v.Findings); len(cats) > 0 {
				msg = strings.Join(cats, ", ") + ": " + msg
			}
			return nil, fmt.Errorf("plan review blocks approval of prd %q (mode %s): %s", prdID, mode, msg)
		}
	}
	now := time.Now()
	guidedByOperator := m.resolveGuidedModeSource(view) == GuidedModeOperator
	perStoryApproval := m.cfg.PerStoryApproval
	var old PRDStatus
	var gated []pendingTaskEvent
	m.store.WithLock(func() {
		old = prd.Status
		prd.Status = PRDApproved
		prd.ApprovedBy = actor
		prd.ApprovedAt = &now
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "approve", Actor: actor, Note: note})
		// Phase 3 (v5.26.61) — when per_story_approval is on, transition
		// every pending/freshly-decomposed story to "awaiting_approval"
		// so the runner skips them until the operator approves each via
		// POST .../approve_story. Stories already in a non-pending state
		// (in_progress / completed / blocked / failed) are left alone.
		if perStoryApproval {
			for si := range prd.Story {
				if prd.Story[si].Status == "" || prd.Story[si].Status == StoryPending {
					prd.Story[si].Status = StoryAwaitingApproval
					prd.Story[si].UpdatedAt = now
				}
			}
		}
		// BL406 Phase 5 — same shape, at task granularity: when
		// GuidedModeSource resolves to "operator" (the original BL384
		// intent, now actually built — or "council" falling back since
		// BL405 Phase 8 doesn't exist yet), transition every pending task
		// to awaiting_approval so the runner skips them until the operator
		// approves each via ApproveTask. Independent of PerStoryApproval —
		// a PRD can use either, both, or neither gate.
		if guidedByOperator {
			for si := range prd.Story {
				for ti := range prd.Story[si].Tasks {
					t := &prd.Story[si].Tasks[ti]
					if t.Status == "" || t.Status == TaskPending {
						gated = append(gated, pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID})
						t.Status = TaskAwaitingApproval
						t.UpdatedAt = now
					}
				}
			}
		}
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	// BL427 — fired after the save.
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "approve"), nil)
	m.emitPendingTaskEvents(prd, gated, nil)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// Reject marks a PRD as terminally rejected. The decomposition stays
// stored for inspection but the loop will never run it.
func (m *Manager) Reject(prdID, actor, reason string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if prd.Status == PRDCompleted {
		return nil, fmt.Errorf("prd %q already completed; nothing to reject", prdID)
	}
	now := time.Now()
	outcomeMode := m.Config().EffectiveClosedOutcomeArchive()
	var old PRDStatus
	m.store.WithLock(func() {
		old = prd.Status
		prd.Status = PRDRejected
		m.endPlanRun(prdID)
		prd.RejectionReason = reason
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "reject", Actor: actor, Note: reason})
		if outcomeMode != ClosedOutcomeOff {
			m.setOutcomeLocked(prd, OutcomeInput{}, actor, now, outcomeMode)
		}
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "reject"), nil)
	// A rejected PRD never ran (or, if it was running, the operator
	// has still declared it dead) — clean up any decompose-time
	// worktree now rather than leave it orphaned until someone
	// eventually archives this PRD. Non-fatal and best-effort; see
	// cleanupOrphanedWorktree's own doc comment for why it's safe.
	m.cleanupOrphanedWorktree(prd)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RequestRevision asks the operator (or a follow-up Decompose call)
// for a new decomposition. The PRD lands back in revisions_asked;
// calling Decompose again resets it to needs_review.
func (m *Manager) RequestRevision(prdID, actor, note string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if prd.Status != PRDNeedsReview && prd.Status != PRDApproved && prd.Status != PRDRevisionsAsked && prd.Status != PRDFailed {
		return nil, fmt.Errorf("prd %q status %q does not accept revisions; only needs_review / approved / revisions_asked / failed do", prdID, prd.Status)
	}
	now := time.Now()
	var old PRDStatus
	m.store.WithLock(func() {
		old = prd.Status
		prd.Status = PRDRevisionsAsked
		prd.RevisionsRequested++
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "request_revision", Actor: actor, Note: note})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "request_revision"), nil)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// ResetToDraft resets a PRD back to draft so the operator can reconfigure
// the backend and re-decompose. Stories and tasks are cleared so the next
// Decompose starts fresh. Blocked only while a run is in flight (running /
// planning) or when the PRD has been archived.
func (m *Manager) ResetToDraft(id, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(id)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", id)
	}
	switch prd.Status {
	case PRDRunning, PRDActive, PRDPlanning:
		return nil, fmt.Errorf("prd %q is %s; stop it before resetting to draft", id, prd.Status)
	case PRDArchived:
		return nil, fmt.Errorf("prd %q is archived and cannot be reset", id)
	}
	now := time.Now()
	var old PRDStatus
	m.store.WithLock(func() {
		old = prd.Status
		prd.Status = PRDDraft
		m.endPlanRun(id)
		prd.Story = nil
		prd.PlanRanAt = planNotRun()
		prd.RunBaselineStarted, prd.RunBaselineLost = false, false
		prd.ApprovedBy = ""
		prd.ApprovedAt = nil
		prd.RejectionReason = ""
		// A reset starts a fresh decompose streak: the no-output counter and
		// its terminal hint must not carry into the next attempt.
		prd.DecomposeSessionFailures = 0
		prd.AutoPlanStarts = 0
		if prd.LastDecomposeFailure != nil && prd.LastDecomposeFailure.Source == "decompose-session" {
			prd.LastDecomposeFailure = nil
		}
		prd.UpdatedAt = now
		setReopenedProofAsideLocked(prd, actor, "the Automaton was reset to draft", now)
		clearClosedOutcomeLocked(prd, actor, "the Automaton was reset to draft", now)
		prd.Decisions = trimDecisions(append(prd.Decisions, Decision{
			At: now, Kind: "reset_to_draft", Actor: actor,
			Note: fmt.Sprintf("reset from %s by %s", prd.Status, actor),
		}))
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "reset_to_draft"), nil)
	updated, _ := m.store.GetPRD(id)
	return updated, nil
}

// DeletePRD (v5.19.0) hard-removes a PRD from the store, including
// any descendants spawned via SpawnPRD. The operator-facing surface
// for "I'm done with this PRD, remove it from the list". Distinct
// from Cancel which only flips Status to cancelled. Refuses while
// the PRD is running OR any descendant PRD is running — operator
// must Cancel the running ones first (v5.26.8 cascade-aware guard;
// previously only the top-level was checked, leaving spawned children
// dangling mid-execution after a hard-delete).
func (m *Manager) DeletePRD(id string) error {
	prd, ok := m.store.GetPRD(id)
	if !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	if prd.Status == PRDRunning {
		return fmt.Errorf("prd %q is running; cancel before deleting", id)
	}
	// v5.26.8 — walk descendants and refuse if any are running. The
	// store-side cascade is happy to delete running children, but the
	// executor goroutine would keep writing to a now-deleted PRD;
	// catch it at the operator boundary instead.
	all := m.store.ListPRDs()
	for _, running := range descendantsOf(id, all) {
		if running.Status == PRDRunning {
			return fmt.Errorf("descendant prd %q is running; cancel it before deleting parent %q", running.ID, id)
		}
	}
	keptCtx, cancelKept := context.WithTimeout(context.Background(), worktreeReleaseGitTimeout)
	defer cancelKept()
	if kept := keptOrUnlandedWork(keptCtx, prd); kept != "" {
		return fmt.Errorf("prd %q is not deleted: its work is not on the default branch and is kept (%s); nothing has been removed", id, kept)
	}
	for _, child := range descendantsOf(id, all) {
		if kept := keptOrUnlandedWork(keptCtx, child); kept != "" {
			return fmt.Errorf("descendant prd %q is not deleted, so neither is parent %q: its work is not on the default branch and is kept (%s); nothing has been removed", child.ID, id, kept)
		}
	}
	if err := m.store.DeletePRD(id); err != nil {
		return err
	}
	m.endPlanRun(id)
	for _, child := range descendantsOf(id, all) {
		m.endPlanRun(child.ID)
	}
	m.mu.Lock()
	wtDir := m.cfg.WorktreeDir
	m.mu.Unlock()
	if strings.TrimSpace(wtDir) == "" {
		wtDir = defaultWorktreeDir(m.dataDir)
	}
	if err := removeSavedVerifyScripts(wtDir, id); err != nil {
		log.Printf("[autonomous] removing saved verification scripts for %s: %v", id, err)
	}
	// Only an id that is one plain path segment names a saved folder.
	if !plainRecordIDRe.MatchString(id) {
		return nil
	}
	// What was not a saved script is still there: say what and where, since
	// the Automaton record that pointed at it is gone.
	folder := savedVerifyScriptsDir(wtDir, id)
	if st, err := os.Lstat(folder); err == nil && st.IsDir() {
		files, count := listKeptSavedFiles(folder)
		var entries []string
		if left, rerr := os.ReadDir(folder); rerr == nil {
			for _, e := range left {
				entries = append(entries, e.Name())
			}
		}
		m.auditKeptFiles("autonomous_delete_kept_moved_aside", map[string]any{
			"automaton_id": id, "folder": folder, "entries": entries, "files": files, "file_count": count,
		})
	}
	return nil
}

// descendantsOf walks the SpawnPRD tree rooted at parentID and
// returns every descendant in the supplied snapshot. Helper for
// DeletePRD's cascade-aware check; does NOT include the root PRD.
func descendantsOf(parentID string, all []*PRD) []*PRD {
	var out []*PRD
	frontier := map[string]bool{parentID: true}
	for changed := true; changed; {
		changed = false
		for _, p := range all {
			if p.ParentPRDID != "" && frontier[p.ParentPRDID] && !frontier[p.ID] {
				frontier[p.ID] = true
				out = append(out, p)
				changed = true
			}
		}
	}
	return out
}

// SetPRDProfiles (v5.26.19) attaches F10 project + cluster profiles
// to a PRD. Profile names are validated against the wired
// ProfileResolver (when present); empty strings clear the field.
// Refuses while the PRD is running — operator must Cancel first.
// Records a Decision audit row.
func (m *Manager) SetPRDProfiles(id, projectProfile, clusterProfile string) error {
	prd, ok := m.store.GetPRD(id)
	if !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	if prd.Status == PRDRunning {
		return fmt.Errorf("prd %q is running; cancel before attaching profiles", id)
	}
	m.mu.Lock()
	resolver := m.profileResolver
	m.mu.Unlock()
	if resolver != nil {
		if projectProfile != "" && !resolver.HasProjectProfile(projectProfile) {
			return fmt.Errorf("project profile %q not found", projectProfile)
		}
		if clusterProfile != "" && !resolver.HasClusterProfile(clusterProfile) {
			return fmt.Errorf("cluster profile %q not found", clusterProfile)
		}
	}
	m.store.WithLock(func() {
		prd.ProjectProfile = projectProfile
		prd.ClusterProfile = clusterProfile
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At:    time.Now(),
			Kind:  "set_profiles",
			Actor: "operator",
			Note:  fmt.Sprintf("project=%q cluster=%q", projectProfile, clusterProfile),
		})
	})
	return m.store.SavePRD(prd)
}

// EditPRDFields (v5.19.0) edits PRD-level title + spec on a non-
// running PRD. Records a Decision so the timeline shows the edit.
// Use EditTaskSpec for per-task spec changes.
func (m *Manager) EditPRDFields(id, title, spec, actor string) (*PRD, error) {
	return m.EditPRDFieldsIfRev(id, title, spec, actor, 0)
}

// expectedRev 0 skips the check, for callers that never read the Automaton.
func (m *Manager) EditPRDFieldsIfRev(id, title, spec, actor string, expectedRev int) (*PRD, error) {
	if spec != "" {
		if err := m.checkInjectionGuard("prd spec edit", spec); err != nil {
			return nil, err
		}
	}
	// The title and its kind are saved together in updatePRDFields; this
	// records the edit on the timeline and saves that.
	prd, err := m.store.updatePRDFields(id, title, spec, titleMarkEdit, expectedRev)
	if err != nil {
		return nil, err
	}
	if actor == "" {
		actor = "operator"
	}
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At:    time.Now(),
			Kind:  "edit",
			Actor: actor,
			Note:  fmt.Sprintf("title=%q spec_chars=%d", title, len(spec)),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	return prd, nil
}

// EditTaskSpec lets the operator rewrite an LLM-decomposed task's spec
// before approving the PRD (needs_review / revisions_asked), after
// cancelling it (cancelled), or — BL421 — in place while the PRD is
// blocked, so a stuck task (e.g. one the pre-spawn scope lint rejected)
// can be corrected and then retried via ResetTask without
// cancel -> reset_to_draft -> re-decompose regenerating the whole tree.
// While blocked, only a failed, blocked or review_needed (held) task may be
// edited: the point is to patch the one stuck task, not to replan its pending
// siblings. Editing never changes the task's status; a held task is then
// requeued with ResolveTaskReview's retry. A
// completed task's spec is immutable in every PRD status, since it is the
// record of work already done. A failed PRD accepts an edit only for a task
// that failed the pre-spawn scope lint (isScopeLintFailure), so that task can
// be corrected and retried without widening PRD dirs or recreating the PRD.
// Records a Decision so the timeline shows the edit.
func (m *Manager) EditTaskSpec(prdID, taskID, newSpec, actor string) (*PRD, error) {
	return m.EditTask(prdID, taskID, newSpec, nil, "", "", "", actor)
}

// EditTask is EditTaskSpec plus the read_only flag, the report path, the
// verification script and the script exemption reason: newSpec == "" leaves
// the spec unchanged, readOnly == nil leaves the flag unchanged, and an empty
// reportPath, verificationScript or verificationScriptReason leaves that
// field unchanged. A non-empty reportPath is validated with
// validateReportPath and only accepted when the task ends up read_only
// (already flagged, or flagged by this same edit). A non-empty
// verificationScript must be one repo-relative script file (see
// validateEditVerificationScript); it is also added to the task's
// FilesGenerated when not yet listed, so the plan stays consistent. A
// non-empty verificationScriptReason is the stated exemption for a task that
// carries no script; it is stored as given and clears nothing else, so it can
// be set with or without a script. The same PRD and task status gates apply
// to all fields.
func (m *Manager) EditTask(prdID, taskID, newSpec string, readOnly *bool, reportPath, verificationScript, verificationScriptReason, actor string) (*PRD, error) {
	if newSpec == "" && readOnly == nil && reportPath == "" && verificationScript == "" && verificationScriptReason == "" {
		return nil, fmt.Errorf("nothing to edit: pass a new spec, a read_only flag, a report_path, a verification_script and/or a verification_script_reason")
	}
	if newSpec != "" {
		if err := m.checkInjectionGuard("task spec edit", newSpec); err != nil {
			return nil, err
		}
	}
	if verificationScriptReason != "" {
		if err := m.checkInjectionGuard("task verification script reason edit", verificationScriptReason); err != nil {
			return nil, err
		}
	}
	if reportPath != "" {
		if err := validateReportPath(reportPath); err != nil {
			return nil, err
		}
	}
	if err := validateEditVerificationScript(verificationScript); err != nil {
		return nil, err
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if prd.Status != PRDNeedsReview && prd.Status != PRDRevisionsAsked && prd.Status != PRDCancelled && prd.Status != PRDBlocked && prd.Status != PRDFailed {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / blocked / failed (scope-lint tasks only) accept task edits", prdID, prd.Status)
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	found := false
	var editErr error
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					ts := prd.Story[si].Tasks[ti].Status
					if ts == TaskCompleted {
						editErr = fmt.Errorf("task %q is completed; completed task specs are immutable", taskID)
						return
					}
					if prd.Status == PRDBlocked && ts != TaskFailed && ts != TaskBlocked && ts != TaskReviewNeeded {
						if ts == "" {
							ts = TaskPending
						}
						editErr = fmt.Errorf("task %q status %q cannot be edited while prd %q is blocked; only failed or blocked tasks (or tasks held for review) can be patched in place", taskID, ts, prdID)
						return
					}
					if prd.Status == PRDFailed && !isScopeLintFailure(&prd.Story[si].Tasks[ti]) {
						editErr = fmt.Errorf("prd %q status %q is locked for task %q; a failed prd only accepts edits to a task that failed the pre-spawn scope lint", prdID, prd.Status, taskID)
						return
					}
					// Check the report path before anything is written, so a
					// refused edit leaves the task exactly as it was.
					if reportPath != "" {
						readOnlyAfter := prd.Story[si].Tasks[ti].ReadOnly
						if readOnly != nil {
							readOnlyAfter = *readOnly
						}
						if !readOnlyAfter {
							editErr = fmt.Errorf("report_path %q requires a read_only task; task %q is not read_only", reportPath, taskID)
							return
						}
					}
					if newSpec != "" {
						prd.Story[si].Tasks[ti].Spec = newSpec
					}
					if readOnly != nil {
						prd.Story[si].Tasks[ti].ReadOnly = *readOnly
					}
					if reportPath != "" {
						prd.Story[si].Tasks[ti].ReportPath = reportPath
					}
					if verificationScript != "" {
						t := &prd.Story[si].Tasks[ti]
						t.VerificationScript = verificationScript
						if !slices.Contains(t.FilesGenerated, verificationScript) {
							t.FilesGenerated = append(t.FilesGenerated, verificationScript)
						}
					}
					if verificationScriptReason != "" {
						prd.Story[si].Tasks[ti].VerificationScriptReason = verificationScriptReason
					}
					prd.Story[si].Tasks[ti].DaemonAdded = false
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if editErr != nil {
		return nil, editErr
	}
	if !found {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "edit_task", Actor: actor,
			Note: editTaskNote(taskID, newSpec, readOnly, reportPath, verificationScript, verificationScriptReason),
		})
		if verificationScript != "" {
			applyEditVerifyScriptPreflight(prd, verificationScript)
		}
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RepairDependsOn (v8.36.6) — see Store.RepairDependsOn's doc comment.
func (m *Manager) RepairDependsOn(prdID, actor string) (*PRD, error) {
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	prd, err := m.store.RepairDependsOn(prdID)
	if err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "repair_depends_on", Actor: actor,
			Note: "resolved DependsOn titles to real story/task IDs",
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// ResetTask (v8.23.0) resets a failed or blocked task back to pending so
// the autonomous loop will retry it. Only allowed while the PRD is running.
// A waiting-for-capacity task also qualifies (no force needed): it has
// not started, so the reset re-admits it, keeping its capacity queue
// slot (retargeting the pool the task now resolves to) with a fresh
// wait budget. Clears status, error, session_id, verification, and retry_count.
// ResetTask resets a failed/blocked/waiting-for-capacity task to pending for retry.
// BL382: force=true also requeues completed or cancelled tasks.
// recoverPendingTask reopens a terminal PRD whose target task is already
// pending (BL451). The task is left untouched; the containing story is
// reopened if terminal and the PRD returns to PRDRunning.
func (m *Manager) recoverPendingTask(prd *PRD, si int, taskID, actor string) (*PRD, error) {
	var old PRDStatus
	kind := "recover_pending_task"
	// prd is the shared stored pointer; write under the store lock. SavePRD
	// takes Store.mu too (non-reentrant), so it stays out of the closure.
	m.store.WithLock(func() {
		s := &prd.Story[si]
		if s.Status == StoryCompleted || s.Status == StoryFailed || s.Status == StoryCancelled {
			s.Status = StoryPending
		}
		// Same start-over guarantee as ResetTask: a manual reset of an
		// already-pending task must drop the per-task git anchors too.
		for ti := range s.Tasks {
			if s.Tasks[ti].ID == taskID {
				s.Tasks[ti].BaseSHA = ""
				s.Tasks[ti].AttemptCommitSHAs = nil
				dropProtectedBaseline(&s.Tasks[ti])
				break
			}
		}
		old = prd.Status
		now := time.Now()
		prd.Status = PRDRunning
		prd.UpdatedAt = now
		if reopensClosedWork(prd, old) {
			setReopenedProofAsideLocked(prd, actor, "task "+taskID+" was reset, which reopens the Automaton", now)
		}
		clearClosedOutcomeLocked(prd, actor, "task "+taskID+" was reset, which reopens the Automaton", now)
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: kind, Actor: actor,
			Note: fmt.Sprintf("task=%s already pending; prd reopened from %s (force=true recovery)", taskID, old)})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, kind), nil)
	updated, _ := m.store.GetPRD(prd.ID)
	return updated, nil
}

func (m *Manager) ResetTask(prdID, taskID, actor string, force bool) (*PRD, error) {
	return m.ResetTaskWithOptions(prdID, taskID, actor, force, false)
}

// ResetTaskWithOptions is ResetTask with the clean-restart option. cleanRestart
// true makes the next attempt skip the restore of preserved attempt work
// (Task.CleanRestart); false keeps the restore on, as ResetTask always did.
func (m *Manager) ResetTaskWithOptions(prdID, taskID, actor string, force, cleanRestart bool) (*PRD, error) {
	// A pause allows no restart until the operator resumes; only the operator's own reset goes through.
	if prd, ok := m.store.GetPRD(prdID); ok && !isOperatorActor(actor) {
		var dir string
		m.store.WithLock(func() { dir = prd.ProjectDir })
		if b, paused := m.pauseBlock(dir); paused {
			return nil, fmt.Errorf("automaton %q: %s", prd.ID, b.Message())
		}
	}
	return m.resetTask(prdID, taskID, actor, force, cleanRestart, nil)
}

// resetTask is ResetTaskWithOptions with an optional operator review. A nil
// review is a plain reset. A non-nil review (ResolveTaskReview's retry) also
// accepts a task held for review and applies the operator's changes in the
// same save as the requeue, so the changes and the requeue land together.
func (m *Manager) resetTask(prdID, taskID, actor string, force, cleanRestart bool, review *reviewRequeue) (*PRD, error) {
	out, err := m.resetTaskRecord(prdID, taskID, actor, force, cleanRestart, review)
	if err != nil {
		return out, err
	}
	// The task is back in play, so the dependents failed behind it for an
	// infrastructure reason return to pending with it, whether the operator
	// reset it or retried it after review — and so do the dependents failed
	// behind it for any other reason.
	if len(m.recoverInfraDependents(out))+len(m.recoverDependencyDependents(out)) > 0 {
		out, _ = m.store.GetPRD(prdID)
	}
	return out, nil
}

// resetTaskRecord is the reset of one task that resetTask wraps: the requeue,
// its decision and the status events, before the dependents are recovered.
func (m *Manager) resetTaskRecord(prdID, taskID, actor string, force, cleanRestart bool, review *reviewRequeue) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	// A held Automaton is refused before anything else: its tasks keep their
	// state until the operator releases the hold.
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	// So is a closed one, for every actor but the operator: no recovery pass
	// and no session reset reopens closed work.
	if !isOperatorActor(actor) {
		if why := m.closedReason(prd); why != "" {
			return nil, fmt.Errorf("prd %q is closed (%s): only the operator's own task reset reopens it", prdID, why)
		}
	}
	// PRDBlocked included: a guardrail block or (default) story-failure halt
	// both leave the PRD blocked with no other way to retry the offending
	// task — without this the operator has no path back except the
	// destructive reset_to_draft (which wipes all story/task state).
	// PRDCancelled included: operator-requested — cancelling a run to fix a
	// task's spec (e.g. adding a missing reference) shouldn't force a full
	// reset_to_draft + fresh decompose just to retry that one task.
	// PRDCompleted included (v8.36.6): a PRD can reach "completed" with a
	// cancelled story inside it (e.g. one story was cancelled-and-never-
	// restarted while a sibling that depends_on it still ran and completed —
	// see the depends_on title/ID resolution fix). The task-level check below
	// still only allows this via force=true on a completed/cancelled task, so
	// a non-force reset can never reach here (a truly-complete PRD has no
	// failed/blocked tasks to reset in the first place).
	if prd.Status != PRDRunning && prd.Status != PRDFailed && prd.Status != PRDBlocked && prd.Status != PRDCancelled && prd.Status != PRDCompleted {
		return nil, fmt.Errorf("prd %q status %q is not recoverable; reset_task requires PRDRunning, PRDFailed, PRDBlocked, PRDCancelled, or PRDCompleted", prdID, prd.Status)
	}
	// BL451 recovery: a terminal PRD holding an already-pending task (a
	// force reset flipped the task, then a stale rollup overwrote the PRD
	// status) has no other way back — approve/run refuse a completed PRD.
	// With force=true, leave the task pending and just reopen the PRD.
	if prd.Status != PRDRunning {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.ID != taskID || (t.Status != "" && t.Status != TaskPending) {
					continue
				}
				if !force {
					return nil, fmt.Errorf("task %q is already pending but prd %q is %q; use force=true to reopen the PRD (recover from a stale rollup)", taskID, prdID, prd.Status)
				}
				return m.recoverPendingTask(prd, si, taskID, actor)
			}
		}
	}
	recheck := func() bool { return false }
	if review != nil { // only a review retry changes the task's plan
		var err error
		if recheck, err = m.planRecheck(prdID); err != nil {
			return nil, err
		}
	}
	found := false
	foundSI := -1
	emitReset := func(*Decision) {}
	var resetOld PRDStatus
	kind := ""
	// wasWaiting records whether the reset task was in the capacity queue: it
	// has not started yet, so a reset re-admits it (after the save below)
	// rather than clearing a finished attempt.
	wasWaiting := false
	// operatorClear is true for the one reset that clears the attempt count:
	// a force reset the operator makes. A reset by a doer, a supervisor session,
	// a housekeeping repair or a review retry keeps the count.
	operatorClear := force && review == nil && isOperatorActor(actor)
	clearedAttempts, clearedHold := 0, false
	clearedMergeState := ""
	// prd is the shared stored pointer (Store.GetPRD): the task, story and PRD
	// writes below run under the store lock so they are ordered against
	// readers (EmitPRDUpdate, snapshots) and persist. SavePRD takes Store.mu
	// too (non-reentrant), so it stays out of the closure.
	applyErr := func() error {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.ID == taskID {
					// A task waiting for capacity has not started: resetting it re-admits
					// it (after the save, below) and needs no force, unlike a finished task.
					isRetryable := t.Status == TaskFailed || t.Status == TaskBlocked || t.Status == TaskWaitingCapacity || (review != nil && t.Status == TaskReviewNeeded)
					// A task held at the attempt cap leaves the hold only through
					// the operator's force reset.
					if operatorClear && t.Status == TaskReviewNeeded && t.AttemptCapHeld {
						isRetryable = true
					}
					isRequeue := force && (t.Status == TaskCompleted || t.Status == TaskCancelled)
					if !isRetryable && !isRequeue {
						if force {
							return fmt.Errorf("task %q status %q cannot be requeued even with force=true; only completed or cancelled tasks qualify", taskID, t.Status)
						}
						return fmt.Errorf("task %q status %q cannot be reset; only failed, blocked, or waiting-for-capacity tasks can be retried (use force=true to requeue completed/cancelled tasks)", taskID, t.Status)
					}
					// v8.36.1 — capture why the previous attempt didn't land
					// before clearing it, so the retry's worker gets told what
					// happened instead of the bare original spec (see
					// PriorAttemptHint's doc comment on Task).
					hintParts := make([]string, 0, 2)
					if t.Error != "" {
						hintParts = append(hintParts, "Previous attempt error: "+t.Error)
					}
					if t.Verification != nil && !t.Verification.OK {
						vSummary := fmt.Sprintf("Previous verification failed (%s): %s", t.Verification.Severity, t.Verification.Summary)
						if len(t.Verification.Issues) > 0 {
							vSummary += " Specific issues: " + strings.Join(t.Verification.Issues, "; ")
						}
						hintParts = append(hintParts, vSummary)
					}
					if len(hintParts) > 0 {
						// v8.36.2 — found live retrying this exact hint on PRD
						// a2833a5e: the original wording ("verify/finish it
						// rather than starting over") was ambiguous enough that
						// the worker checked the files looked fine, wrote only a
						// CHECKPOINT.md note, and produced no diff touching the
						// actual required files — which the verifier (correctly
						// scoped to just this run's diff) then rejected as no
						// output at all. Now explicit: touching/recommitting
						// the real deliverables themselves is what's required,
						// not just a checkpoint note about them.
						t.PriorAttemptHint = "This is a retry of a previous attempt on this task. " +
							strings.Join(hintParts, " ") +
							" Check the project directory's current state (git log, existing files) before redoing work — the previous attempt may have already produced correct output that only failed for an unrelated reason (e.g. the verifier itself erroring). If so, fix the specific issues above (or reconfirm correctness) by editing the actual required deliverable files themselves — do not run git add or git commit; your work is committed automatically when you finish. Verification only sees this run's own diff, so a checkpoint note or other side file alone will not satisfy it, even if the underlying content is already right."
					}
					wasWaiting = t.Status == TaskWaitingCapacity
					// Asking for completed work again needs a new child
					// Automaton; any other rerun reuses the one it has.
					if t.Status == TaskCompleted {
						t.ChildPRDID = ""
					}
					resetEv := pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID}
					t.Status = ""
					t.Error = ""
					t.SessionID = ""
					// A requeued task re-runs on its old branch; a kept "merged" state
					// would stop the next merge from taking the re-run's commits.
					if isRequeue && t.MergeState != "" {
						clearedMergeState = t.MergeState
						t.MergeState, t.MergeCommit = "", ""
					}
					// A human reset means starting over: drop the per-task git
					// anchors so the fresh attempt re-captures them at spawn.
					// Automatic verifier retries never go through here — BaseSHA
					// is written only on the first attempt (attempt 0) of the
					// executor's spawn path, so in-loop retries keep the first
					// attempt's anchor.
					t.BaseSHA = ""
					t.AttemptCommitSHAs = nil
					dropProtectedBaseline(t)
					// BL427 — fired after the SavePRD below succeeds.
					emitReset = func(dec *Decision) { m.emitPendingTaskEvents(prd, []pendingTaskEvent{resetEv}, dec) }
					t.Verification = nil
					t.PostVerify, t.PreWork = nil, nil
					t.VerifierFaultRetries = 0
					// A reset ends an uncommitted-work hold: the task runs again.
					t.UncommittedWork = nil
					// ...and a protected-paths hold: the task runs again.
					t.ProtectedPathHold = nil
					t.RetryCount = 0
					// The next attempt is admitted afresh, from the task's current
					// worker: drop the pair the last attempt was admitted with.
					t.AdmittedBackend, t.AdmittedModel = "", ""
					t.AdmittedTaskBackend, t.AdmittedTaskModel = "", ""
					// A reset ends the recorded capacity wait too: the task is
					// unstarted again, so a stale wait reason must not survive it.
					t.WaitReason = ""
					// A human reset starts a new count of failed attempts for the
					// failure escalation policy, so the ladder restarts at step 1.
					t.EscalationFailures = 0
					// The attempt cap's hold describes a task in review; a reset
					// ends that status. The total attempt count is kept unless the
					// operator's force reset clears it: no other reset path may.
					clearedHold = t.AttemptCapHeld
					t.AttemptCapHeld = false
					// The back-off wait belongs to automatic retries and to resets
					// made by sessions. The operator's own retry starts at once; it
					// still counts toward the cap (only a force reset clears that).
					if isOperatorActor(actor) {
						t.AttemptNotBefore = nil
					}
					if operatorClear {
						clearedAttempts = t.AttemptsTotal
						t.AttemptsTotal = 0
						t.AttemptNotBefore = nil
						if clearedHold {
							t.ReviewSummary = nil
							if t.FailureReason != nil && t.FailureReason.Source == attemptCapHoldSource {
								t.FailureReason = nil
							}
						}
					}
					// v9.2.1 — a manual (operator) reset is the strongest "this is a
					// retry" signal: to reach this block the task already reached a
					// terminal-ish status (failed/blocked, or completed/cancelled
					// requeued via force), i.e. at least one prior attempt happened.
					// RetryCount is zeroed for the next attempt's auto-retry budget,
					// but PriorAttemptCount is cumulative and is what the verifier
					// consults to know a retry's empty diff is legitimate (the prior
					// attempt may have already landed correct work) rather than a
					// genuine no-output. Auto in-loop retries don't go through
					// ResetTask and leave this at 0 (see Task's field doc).
					t.PriorAttemptCount++
					// Operator's choice for this reset only: a plain reset leaves
					// the flag false, so an unconsumed clean restart never carries
					// over into a later reset.
					t.CleanRestart = cleanRestart
					// The supervisor loop retries an infrastructure hold once
					// for each time the operator has not stepped in.
					if isOperatorActor(actor) {
						t.LoopRetriedInfraHold = false
					} else if review != nil && actor == supervisorLoopActor {
						t.LoopRetriedInfraHold = true
					}
					// An operator review's changes go on last, so the hint they
					// set replaces the generic one built above.
					if review != nil {
						review.apply(t, time.Now())
					}
					t.StartedAt = nil
					t.CompletedAt = nil
					t.UpdatedAt = time.Now()
					found = true
					foundSI = si
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
		}
		// B99: if the containing story was completed/failed/cancelled, reopen it
		// to pending so the progress bar and status dot reflect that work is
		// still in flight. StoryCancelled added v8.36.6 — same recovery path as
		// PRDCancelled/PRDCompleted above; a cancelled story force-requeued via
		// one of its tasks needs to actually resume, not stay cancelled.
		if foundSI >= 0 {
			s := &prd.Story[foundSI]
			if s.Status == StoryCompleted || s.Status == StoryFailed || s.Status == StoryCancelled {
				s.Status = StoryPending
			}
		}
		now := time.Now()
		prd.UpdatedAt = now
		// B97: when called on a PRDFailed PRD, restore it to PRDRunning so the
		// executor picks it back up without the operator having to reset_to_draft
		// (which would discard all completed task work). Same for PRDBlocked
		// (guardrail block or story-failure halt) and PRDCancelled (operator
		// cancelled to fix a task's spec) — but the executor's Run loop has
		// already exited by the time a PRD reaches any of these, so restoring
		// the status alone isn't enough; the operator (or PWA) must call Run
		// again (boot-resume does this automatically on the next restart, but
		// that's not required for it to take effect).
		resetOld = prd.Status
		if reopensClosedWork(prd, resetOld) {
			setReopenedProofAsideLocked(prd, actor, "task "+taskID+" was reset, which reopens the Automaton", now)
		}
		if prd.Status == PRDFailed || prd.Status == PRDBlocked || prd.Status == PRDCancelled || prd.Status == PRDCompleted {
			prd.Status = PRDRunning
		}
		clearClosedOutcomeLocked(prd, actor, "task "+taskID+" was reset, which reopens the Automaton", now)
		kind = "reset_task"
		note := fmt.Sprintf("task=%s reset to pending for retry", taskID)
		decActor := actor
		if force {
			kind = "requeue_task"
			note = fmt.Sprintf("task=%s requeued (force=true)", taskID)
		}
		if review != nil {
			kind = reviewDecisionKind
			note = review.decisionNote(taskID, actor)
			decActor = reviewDecisionActor
			// The block reason named the held task, which is no longer held.
			prd.BlockedReason = ""
		}
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: kind, Actor: decActor, Note: note})
		if clearedMergeState != "" {
			prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: kind, Actor: decActor,
				Note: fmt.Sprintf("task %s: the requeue cleared its merge state %q so the re-run's work is merged", taskID, clearedMergeState)})
		}
		if operatorClear && (clearedAttempts > 0 || clearedHold) {
			prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: attemptCapClearedDecisionKind, Actor: actor,
				Note: fmt.Sprintf("task %s: the operator's force reset cleared the attempt count (%d attempts started)", taskID, clearedAttempts)})
			if clearedHold {
				// The block reason named the held task, which is no longer held.
				prd.BlockedReason = ""
			}
		}
		return nil
	}
	var lockedErr error
	m.store.WithLock(func() { lockedErr = applyErr() })
	if lockedErr != nil {
		return nil, lockedErr
	}
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	if prd.Status != resetOld {
		m.emitPRDStatus(prd, resetOld, m.lastDecisionLocked(prd, kind), nil)
	}
	emitReset(m.lastDecisionLocked(prd, kind))
	if clearedHold {
		m.withdrawAttemptCapQuestions(prdID, taskID, actor, "the operator force-reset the task")
		m.withdrawAttemptCapSeedQuestion(prdID, actor, "the operator force-reset the held tasks one by one")
	}
	// A reset of a waiting-capacity task re-admits it: the task is pending
	// again and its capacity wait must stay live. requeueQueuedCapacity moves
	// the task's single live ledger request to the pool the task now resolves
	// to (a no-op, keeping the request at its queue position, when that is
	// the pool it already waits on, and it is a no-op as well when no
	// request is live at all), and the re-admission starts with a fresh
	// capacity-wait budget: the reset is a new attempt, so the queue time
	// already spent must not count against its wait bound.
	if wasWaiting {
		if up, ok := m.store.GetPRD(prdID); ok {
			if tk, story := findTaskInPRD(up, taskID); tk != nil {
				if backend, model := resolveTaskBackendModel(tk, story, up, m.AutomationForPRD(up), executionFallbackBackend(m.cfg, up)); backend != "" {
					m.requeueQueuedCapacity(up, tk, backend, model)
				}
				// Drop any fall-through left from the old admission; the
				// next admission records its own.
				m.setFallthrough(tk.ID, nil)
				m.resetCapacityWait(tk.ID)
			}
		}
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RefreshTaskProgress (progress visibility) records the latest live-progress
// snapshot for a task — read from that task's worker session's own log by the
// executor's periodic session poll — plus the current (possibly empty)
// looping warning. This goes through MutateTask so it is synchronized with
// other task mutations and persisted; the Store also re-checks the
// "in progress only" invariant at persist time.
//
// progress may be nil (log not locatable for this backend): in that case the
// warning is applied but the snapshot is left untouched.
func (m *Manager) RefreshTaskProgress(taskID string, progress *TaskProgress, warning string) bool {
	return m.store.MutateTask(taskID, func(t *Task) {
		if progress != nil {
			t.SetProgress(progress, warning)
		} else {
			t.LoopingWarning = warning
		}
	})
}

// RecordUnmodifiedRetry (v9.2.1) records the audit trail for a retry that
// passed verification via the unmodified-retry escape hatch — the retry
// itself produced no diff, but the task's own VerificationScript re-run
// against the already-committed deliverable passed, so the verifier
// completed the task rather than failing it. Like recordAutoRetryDecision it
// appends a single Decision to the PRD (the autonomous package's own
// already-universally-exposed audit trail, surfaced via REST/MCP/PWA)
// rather than inventing a new mechanism. Called from the cmd/datawatch
// verifier only on the exact rare path it exists for, and only AFTER the
// task has already been marked complete by the caller, so a lookup/save
// failure there is a lost audit note, never a lost outcome — best-effort
// callers log the returned error and move on. A prd that doesn't exist is
// a hard error so the caller doesn't silently claim a record it never made.
func (m *Manager) RecordUnmodifiedRetry(prdID, taskID, note string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	now := time.Now()
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At:    now,
			Kind:  "unmodified_retry_completed",
			Actor: "autonomous",
			Note:  fmt.Sprintf("task=%s unmodified retry completed verification script passed (%s)", taskID, note),
		})
	})
	return m.store.SavePRD(prd)
}

// CancelStory (BL382) — operator cancels a single story without cancelling the whole PRD.
// The story is marked cancelled; any in-progress tasks for that story have their sessions killed.
// Returns 409 if the story is already in a terminal state.
func (m *Manager) CancelStory(prdID, storyID, actor, reason string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	terminalStory := map[StoryStatus]bool{
		StoryCompleted: true, StoryFailed: true, StoryCancelled: true,
	}
	now := time.Now()
	found := false
	var cancelled []pendingTaskEvent
	// BL427 — fired after the SavePRD below succeeds.
	emitCancelled := func() { m.emitPendingTaskEvents(prd, cancelled, m.lastDecisionLocked(prd, "cancel_story")) }
	for si := range prd.Story {
		if prd.Story[si].ID == storyID {
			if terminalStory[prd.Story[si].Status] {
				return nil, fmt.Errorf("409: story %q is already in terminal state %q", storyID, prd.Story[si].Status)
			}
			// Kill any running task sessions for this story.
			m.mu.Lock()
			fn := m.sessionKillerFn
			m.mu.Unlock()
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.SessionID != "" && fn != nil {
					why := fmt.Sprintf("story %s cancelled: task %s session ends with the story", storyID, t.ID)
					if err := fn(t.SessionID, "autonomous.cancel.story", why); err != nil {
						log.Printf("[autonomous] cancel_story: kill session %s: %v", t.SessionID, err)
					}
				}
				if t.Status != TaskCompleted && t.Status != TaskCancelled {
					m.store.WithLock(func() {
						cancelled = append(cancelled, pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID})
						t.Status = TaskCancelled
						t.UpdatedAt = now
					})
				}
			}
			m.store.WithLock(func() {
				prd.Story[si].Status = StoryCancelled
				prd.Story[si].UpdatedAt = now
			})
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	note := fmt.Sprintf("story=%s cancelled", storyID)
	if reason != "" {
		note += ": " + reason
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "cancel_story", Actor: actor, Note: note})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	for _, ev := range cancelled {
		m.releaseCapacity(ev.t.ID)
	}
	emitCancelled()
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// CancelTask (BL382) — operator cancels a single task without cancelling its story or PRD.
// Returns 409 if the task is already in a terminal state.
func (m *Manager) CancelTask(prdID, taskID, actor, reason string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	terminalTask := map[TaskStatus]bool{
		TaskCompleted: true, TaskCancelled: true,
	}
	now := time.Now()
	found := false
	emitCancelled := func() {}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			t := &prd.Story[si].Tasks[ti]
			if t.ID == taskID {
				if terminalTask[t.Status] {
					return nil, fmt.Errorf("409: task %q is already in terminal state %q", taskID, t.Status)
				}
				// Kill the session if it's running.
				if t.SessionID != "" {
					m.mu.Lock()
					fn := m.sessionKillerFn
					m.mu.Unlock()
					if fn != nil {
						why := fmt.Sprintf("task %s cancelled: its session ends with the task", taskID)
						if err := fn(t.SessionID, "autonomous.cancel.task", why); err != nil {
							log.Printf("[autonomous] cancel_task: kill session %s: %v", t.SessionID, err)
						}
					}
				}
				oldStatus := t.Status
				m.store.WithLock(func() {
					t.Status = TaskCancelled
					t.UpdatedAt = now
				})
				// BL427 — fired after the SavePRD below succeeds.
				emitCancelled = func() { m.emitTaskStatus(prd, t, oldStatus, m.lastDecisionLocked(prd, "cancel_task"), nil) }
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	note := fmt.Sprintf("task=%s cancelled", taskID)
	if reason != "" {
		note += ": " + reason
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "cancel_task", Actor: actor, Note: note})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.releaseCapacity(taskID)
	emitCancelled()
	m.withdrawInfraHoldQuestions(prdID, taskID, actor, "task cancelled without answering the question")
	m.withdrawAttemptCapQuestions(prdID, taskID, actor, "task cancelled without answering the question")
	m.withdrawAttemptCapSeedQuestion(prdID, actor, "the held tasks were cancelled or reset without answering the question")
	// Operator cancel with a reason closes out the work it cancels. When the
	// Automaton is blocked and this was the last outstanding task, reopen it
	// the way the review-cancel path does, so the next Run can roll it up.
	// Without a reason the operator is just stopping a task; with non-terminal
	// tasks still in flight the blocked Automaton keeps its hold, both as
	// before. No Run is started here — the caller (API layer) or the
	// reconcile loop runs it.
	if reason != "" && prd.Status == PRDBlocked && !m.nonTerminalRemain(prd) {
		m.reopenBlockedPRD(prdID, taskID, actor)
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// reopenBlockedPRD is the shared reopen for the review-cancel path
// (cancelHeldTask) and the operator CancelTask path. It records the
// review_resolved decision naming the cancelled task, and when the Automaton
// is blocked it flips the status back to running and clears the blocked
// reason so the next Run can roll up the remaining work. When it is not
// blocked the status is left untouched and the PRD's existing flow — a live
// executor, or the operator's next action — continues. It starts no Run: the
// caller (API layer) or the reconcile loop does that. The all-terminal
// precondition the operator CancelTask path applies is checked by the caller.
func (m *Manager) reopenBlockedPRD(prdID, taskID, actor string) {
	m.reopenBlockedPRDWithNote(prdID, fmt.Sprintf("task=%s cancelled by %s", taskID, actor))
}

// reopenBlockedPRDWithNote is reopenBlockedPRD with the decision note given by
// the caller, so accept records its own wording.
func (m *Manager) reopenBlockedPRDWithNote(prdID, decisionNote string) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return
	}
	now := time.Now()
	var old PRDStatus
	reopened := false
	m.store.WithLock(func() {
		old = prd.Status
		if prd.Status == PRDBlocked {
			prd.Status = PRDRunning
			prd.BlockedReason = ""
			reopened = true
		}
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At: now, Kind: reviewDecisionKind, Actor: reviewDecisionActor,
			Note: decisionNote,
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] prd=%s record cancel reopen: %v", prdID, err)
		return
	}
	if reopened {
		m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, reviewDecisionKind), nil)
	}
}

// EditStory (v5.26.32) lets the operator rewrite an LLM-decomposed
// story's title + description before approving the PRD. Mirrors
// EditTaskSpec — only allowed in needs_review or revisions_asked,
// records a Decision so the timeline shows the edit. Operator-asked:
// "i don't see a story review or approval or story edit option."
// statusAcceptsStructuralEdits reports whether an Automaton in status st may
// have its structure edited (stories, tasks, files, profiles). A failed
// Automaton accepts the same edits as one awaiting review so it can be
// repaired and run again.
func statusAcceptsStructuralEdits(st PRDStatus) bool {
	switch st {
	case PRDNeedsReview, PRDRevisionsAsked, PRDCancelled, PRDFailed:
		return true
	}
	return false
}

// AddStory (operator-requested: structural edits without re-decomposing
// and handing the whole structure back to the LLM) appends a new, empty
// story to a PRD. Same review-phase gate as EditStory — the story/task
// structure is only mutable before the PRD is approved and workers start.
func (m *Manager) AddStory(prdID, title, description, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept structural edits", prdID, prd.Status)
	}
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("title is required")
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	story, err := m.store.AddStory(prdID, title, description)
	if err != nil {
		return nil, err
	}
	prd, _ = m.store.GetPRD(prdID)
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "add_story", Actor: actor,
			Note: fmt.Sprintf("story=%s title=%q", story.ID, title),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RemoveStory deletes a story (and its tasks) from a PRD.
func (m *Manager) RemoveStory(prdID, storyID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept structural edits", prdID, prd.Status)
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	if err := m.store.RemoveStory(prdID, storyID); err != nil {
		return nil, err
	}
	prd, _ = m.store.GetPRD(prdID)
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "remove_story", Actor: actor,
			Note: fmt.Sprintf("story=%s", storyID),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// editTaskNote renders the decision note for a task edit.
func editTaskNote(taskID, newSpec string, readOnly *bool, reportPath, verificationScript, verificationScriptReason string) string {
	note := fmt.Sprintf("task=%s spec_chars=%d", taskID, len(newSpec))
	if readOnly != nil {
		note += fmt.Sprintf(" read_only=%t", *readOnly)
	}
	if reportPath != "" {
		note += fmt.Sprintf(" report_path=%s", reportPath)
	}
	if verificationScript != "" {
		note += fmt.Sprintf(" verification_script=%s", verificationScript)
	}
	if verificationScriptReason != "" {
		note += fmt.Sprintf(" verification_script_reason=%q", verificationScriptReason)
	}
	return note
}

// validateEditVerificationScript checks the verification script an edit sets.
// Empty is valid (the script is left unchanged). A non-empty value must be one
// repo-relative script file: not a command string, not absolute, no .. segment,
// not the project root, and already clean (path.Clean(p) == p) so the same
// file is never listed twice under two spellings.
func validateEditVerificationScript(p string) error {
	if p == "" {
		return nil
	}
	if verificationScriptLooksLikeCommand(p) {
		return fmt.Errorf("verification_script %q must be one repo-relative script file (for example scripts/verify.sh), not a command string, an absolute path, a path with a .. segment or the project root", p)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("verification_script %q must be clean (path.Clean(p) == p), for example scripts/verify.sh", p)
	}
	return nil
}

// AddTask appends a new task to an existing story.
func (m *Manager) AddTask(prdID, storyID, title, spec, actor string, dependsOn []string) (*PRD, error) {
	return m.AddTaskReadOnly(prdID, storyID, title, spec, actor, dependsOn, false, "")
}

// AddTaskReadOnly is AddTask with the read_only flag set on the new task, and
// optionally a single repo-relative report path it may write. A non-empty
// reportPath is validated with validateReportPath and only accepted with
// readOnly.
func (m *Manager) AddTaskReadOnly(prdID, storyID, title, spec, actor string, dependsOn []string, readOnly bool, reportPath string) (*PRD, error) {
	if reportPath != "" {
		if err := validateReportPath(reportPath); err != nil {
			return nil, err
		}
		if !readOnly {
			return nil, fmt.Errorf("report_path %q requires a read_only task; add the task with readOnly=true", reportPath)
		}
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept structural edits", prdID, prd.Status)
	}
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("title is required")
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	task, err := m.store.AddTask(prdID, storyID, title, spec, dependsOn)
	if err != nil {
		return nil, err
	}
	prd, _ = m.store.GetPRD(prdID)
	if readOnly || reportPath != "" {
		m.store.WithLock(func() {
			for si := range prd.Story {
				for ti := range prd.Story[si].Tasks {
					if prd.Story[si].Tasks[ti].ID == task.ID {
						if readOnly {
							prd.Story[si].Tasks[ti].ReadOnly = true
						}
						if reportPath != "" {
							prd.Story[si].Tasks[ti].ReportPath = reportPath
						}
					}
				}
			}
		})
	}
	// Task-type routing: a new task starts with the active profile's row
	// unless an LLM is set above it. Existing tasks are never re-routed.
	m.ApplyTaskRouting(prd, task)
	note := fmt.Sprintf("story=%s task=%s title=%q", storyID, task.ID, title)
	if len(dependsOn) > 0 {
		note += fmt.Sprintf(" depends_on=%v", dependsOn)
	}
	if readOnly {
		note += " read_only=true"
	}
	if reportPath != "" {
		note += fmt.Sprintf(" report_path=%s", reportPath)
	}
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "add_task", Actor: actor,
			Note: note,
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// taskRemovableWhileRunning reports whether a task may be removed while its
// Automaton is running: it must not be running, queued, waiting or live.
func taskRemovableWhileRunning(t *Task) bool {
	switch t.Status {
	case TaskCancelled, TaskCompleted, TaskFailed, TaskBlocked:
		return true
	case TaskPending:
		return t.SessionID == ""
	}
	return false
}

// RemoveTask deletes one task from a story (structural edit — distinct
// from CancelTask, which stops a task that's already running/queued
// without removing it from the PRD).
func (m *Manager) RemoveTask(prdID, storyID, taskID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	running := prd.Status == PRDRunning
	if !running && !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept structural edits (a running Automaton accepts removal of a task that is not running and not queued)", prdID, prd.Status)
	}
	if running {
		var refuse error
		m.store.WithLock(func() {
			for si := range prd.Story {
				if prd.Story[si].ID != storyID {
					continue
				}
				for ti := range prd.Story[si].Tasks {
					t := &prd.Story[si].Tasks[ti]
					if t.ID == taskID && !taskRemovableWhileRunning(t) {
						refuse = fmt.Errorf("task %q is %q; while the Automaton is running only a task that is not running and not queued (cancelled, completed, failed, blocked, or never started) can be removed", taskID, t.Status)
					}
				}
			}
		})
		if refuse != nil {
			return nil, refuse
		}
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	if err := m.store.RemoveTask(prdID, storyID, taskID); err != nil {
		return nil, err
	}
	prd, _ = m.store.GetPRD(prdID)
	m.store.WithLock(func() {
		if running {
			// Nothing may wait forever on the deleted task, and the story
			// status follows the same rollup the executor uses.
			for si := range prd.Story {
				for ti := range prd.Story[si].Tasks {
					t := &prd.Story[si].Tasks[ti]
					kept := t.DependsOn[:0]
					for _, d := range t.DependsOn {
						if d != taskID {
							kept = append(kept, d)
						}
					}
					t.DependsOn = kept
				}
			}
			for si := range prd.Story {
				st := &prd.Story[si]
				if st.ID != storyID {
					continue
				}
				allTerminal := true
				for _, t := range st.Tasks {
					if !isTaskTerminal(t.Status) {
						allTerminal = false
					}
				}
				// Re-fire/stuck-running detection advances the Automaton; the
				// story status is only recomputed once every task is terminal.
				if allTerminal {
					st.Status = storyRollupStatus(st)
				}
			}
		}
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "remove_task", Actor: actor,
			Note: fmt.Sprintf("story=%s task=%s", storyID, taskID),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

func (m *Manager) EditStory(prdID, storyID, newTitle, newDescription, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept story edits", prdID, prd.Status)
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			if prd.Story[si].ID == storyID {
				if newTitle != "" {
					prd.Story[si].Title = newTitle
				}
				// Description is optional — empty newDescription clears it
				// only when the operator explicitly passes a sentinel; we
				// treat empty-string as "leave unchanged" so a title-only
				// edit doesn't accidentally drop the description.
				if newDescription != "" {
					prd.Story[si].Description = newDescription
				}
				prd.Story[si].UpdatedAt = time.Now()
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "edit_story", Actor: actor,
			Note: fmt.Sprintf("story=%s title_chars=%d desc_chars=%d", storyID, len(newTitle), len(newDescription)),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetStoryProfile (Phase 3, v5.26.60) — operator overrides a single
// story's execution profile. Empty string clears the override
// (story falls back to PRD.ProjectProfile). Validated against the
// profile resolver if one is wired. Allowed in needs_review /
// revisions_asked only — same lock-after-approve gate as
// EditTaskSpec / EditStory.
func (m *Manager) SetStoryProfile(prdID, storyID, profile, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept story profile changes", prdID, prd.Status)
	}
	if profile != "" && m.profileResolver != nil {
		if !m.profileResolver.HasProjectProfile(profile) {
			return nil, fmt.Errorf("invalid execution profile %q: project profile not found", profile)
		}
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			if prd.Story[si].ID == storyID {
				prd.Story[si].ExecutionProfile = profile
				prd.Story[si].UpdatedAt = time.Now()
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_story_profile", Actor: actor,
			Note: fmt.Sprintf("story=%s profile=%q", storyID, profile),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// ApproveStory (Phase 3, v5.26.60) — operator approves an individual
// story for execution. Only effective when the per_story_approval
// config flag is on (otherwise PRD-level approval implicitly approves
// every story). Sets Story.Approved=true, ApprovedBy, ApprovedAt;
// records a kind=approve_story decision. Allowed when the PRD itself
// is approved or running (per-story gate runs *after* PRD-level gate).
func (m *Manager) ApproveStory(prdID, storyID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if prd.Status != PRDApproved && prd.Status != PRDActive && prd.Status != PRDRunning {
		return nil, fmt.Errorf("prd %q status %q does not accept per-story approval; PRD must be approved or running first", prdID, prd.Status)
	}
	now := time.Now()
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			if prd.Story[si].ID == storyID {
				prd.Story[si].Approved = true
				prd.Story[si].ApprovedBy = actor
				prd.Story[si].ApprovedAt = &now
				prd.Story[si].RejectedReason = ""
				// Transition awaiting_approval → pending so the runner
				// picks it up. Other states left alone.
				if prd.Story[si].Status == StoryAwaitingApproval {
					prd.Story[si].Status = StoryPending
				}
				prd.Story[si].UpdatedAt = now
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At: now, Kind: "approve_story", Actor: actor,
			Note: fmt.Sprintf("story=%s", storyID),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// ApproveTask (BL406 Phase 5 — B111's real fix) — operator approves an
// individual task for execution. Only meaningful when
// GuidedModeSource resolves to "operator"; same shape as ApproveStory.
// Sets Task.Approved=true, ApprovedBy, ApprovedAt; records a
// kind=approve_task decision. Allowed when the PRD itself is approved
// or running (same precondition as ApproveStory — the task-level gate
// runs after the PRD-level gate, never before it).
func (m *Manager) ApproveTask(prdID, taskID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if prd.Status != PRDApproved && prd.Status != PRDActive && prd.Status != PRDRunning && prd.Status != PRDBlocked {
		return nil, fmt.Errorf("prd %q status %q does not accept per-task approval; PRD must be approved, running, or blocked first", prdID, prd.Status)
	}
	now := time.Now()
	found := false
	emitPending := func() {}
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.ID == taskID {
					t.Approved = true
					t.ApprovedBy = actor
					t.ApprovedAt = &now
					t.RejectedReason = ""
					// Transition awaiting_approval → pending so the runner
					// picks it up. Other states left alone.
					if t.Status == TaskAwaitingApproval {
						t.Status = TaskPending
						// BL427 — fired after the SavePRD below succeeds.
						emitPending = func() { m.emitTaskStatus(prd, t, TaskAwaitingApproval, m.lastDecisionLocked(prd, "approve_task"), nil) }
					}
					// Operator-approved a blocked task: release it back to
					// pending for re-run (matching checkForeignFileDrift's
					// blocked state). Clear the stale error from the blocked
					// attempt. The PRD itself is left in PRDBlocked — the
					// existing run path decides the PRD status transition; we
					// never auto-run anything from here.
					if t.Status == TaskBlocked {
						t.Status = TaskPending
						t.Error = ""
						emitPending = func() { m.emitTaskStatus(prd, t, TaskBlocked, m.lastDecisionLocked(prd, "approve_task"), nil) }
					}
					t.UpdatedAt = now
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At: now, Kind: "approve_task", Actor: actor,
			Note: fmt.Sprintf("task=%s", taskID),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	emitPending()
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RejectStory (Phase 3, v5.26.60) — operator blocks a single story.
// Sets Status=blocked + records the reason. The runner skips blocked
// stories; the operator can later approve to resume.
func (m *Manager) RejectStory(prdID, storyID, actor, reason string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if reason == "" {
		return nil, fmt.Errorf("reason is required when rejecting a story")
	}
	now := time.Now()
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			if prd.Story[si].ID == storyID {
				prd.Story[si].Status = StoryBlocked
				prd.Story[si].Approved = false
				prd.Story[si].RejectedReason = reason
				prd.Story[si].UpdatedAt = now
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{
			At: now, Kind: "reject_story", Actor: actor,
			Note: fmt.Sprintf("story=%s reason=%q", storyID, reason),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// FindTaskBySessionID (Phase 4 follow-up, v5.26.67) — given a
// datawatch session id (the SpawnResult.SessionID written into
// Task.SessionID by the executor), returns the (prd_id, task_id)
// pair so the post-session diff callback can route to
// RecordTaskFilesTouched. Returns ("","") when the session isn't
// linked to any autonomous task — the post-session hook treats
// that as a no-op. The argument may be the full or the short session id.
func (m *Manager) FindTaskBySessionID(sessionID string) (prdID, taskID string) {
	if sessionID == "" {
		return "", ""
	}
	for _, prd := range m.store.ListPRDs() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if sameSessionID(prd.Story[si].Tasks[ti].SessionID, sessionID) {
					return prd.ID, prd.Story[si].Tasks[ti].ID
				}
			}
		}
	}
	return "", ""
}

// SetStoryFiles (Phase 4, v5.26.64) — operator overrides a story's
// FilesPlanned list. Allowed in needs_review / revisions_asked only
// (lock-after-approve); appends a `set_story_files` audit decision.
// Empty list clears the field. Capped at 50 paths to keep PRD
// records bounded (per the design doc's 5KB-per-story budget).
func (m *Manager) SetStoryFiles(prdID, storyID string, files []string, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept story file edits", prdID, prd.Status)
	}
	if len(files) > 50 {
		files = files[:50]
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			if prd.Story[si].ID == storyID {
				prd.Story[si].FilesPlanned = files
				prd.Story[si].UpdatedAt = time.Now()
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_story_files", Actor: actor,
			Note: fmt.Sprintf("story=%s n=%d", storyID, len(files)),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetTaskFiles (Phase 4, v5.26.64) — operator overrides a task's
// FilesPlanned. Same gates as SetStoryFiles.
func (m *Manager) SetTaskFiles(prdID, taskID string, files []string, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if !statusAcceptsStructuralEdits(prd.Status) {
		return nil, fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled / failed accept task file edits", prdID, prd.Status)
	}
	if len(files) > 50 {
		files = files[:50]
	}
	recheck, err := m.planRecheck(prdID)
	if err != nil {
		return nil, err
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					prd.Story[si].Tasks[ti].FilesPlanned = files
					prd.Story[si].Tasks[ti].DaemonAdded = false
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_task_files", Actor: actor,
			Note: fmt.Sprintf("task=%s n=%d", taskID, len(files)),
		})
	})
	recheck()
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// RecordTaskFilesTouched (Phase 4, v5.26.64) — daemon-internal hook
// fired by the post-session diff callback to record what the worker
// actually changed. Capped at 50 paths. No lock-after-approve gate
// — this fires after the worker session ends.
func (m *Manager) RecordTaskFilesTouched(prdID, taskID string, files []string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if len(files) > 50 {
		files = files[:50]
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					prd.Story[si].Tasks[ti].FilesTouched = files
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// RecordTaskSkippedSnapshotPaths (sibling of RecordTaskFilesTouched) —
// daemon-internal hook fired after one of the session's staging commits
// (or the attempt snapshot pass) refused to add candidate files: it records
// the skip list the session commit helper returned
// (session.ProjectGit.LastStagingSkipped) on the task result. Capped at 50
// entries. Replaced wholesale each call, so the field always holds the last
// staging pass on the task. No lock-after-approve gate — this fires after
// the worker session ends, like RecordTaskFilesTouched.
func (m *Manager) RecordTaskSkippedSnapshotPaths(prdID, taskID string, skipped []SnapshotSkippedPath) error {
	if len(skipped) == 0 {
		return nil
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if len(skipped) > 50 {
		skipped = skipped[:50]
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					prd.Story[si].Tasks[ti].SkippedSnapshotPaths = skipped
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// RecordTaskAttemptCommit (v5.26.64 sibling of RecordTaskFilesTouched) —
// daemon-internal hook fired by the autonomous verifier once the worker
// session's deterministic commit sha is known. Appends it to the task's
// ordered, de-duplicated AttemptCommitSHAs record (Task.RecordAttemptCommit
// already ignores empty values and duplicates). No lock-after-approve gate
// — this fires after the worker session ends.
func (m *Manager) RecordTaskAttemptCommit(prdID, taskID, sha string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					prd.Story[si].Tasks[ti].RecordAttemptCommit(sha)
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// RecordTaskNudge records one idle-worker nudge on the task: bumps NudgeCount
// and appends a NudgeEvent tagged with the session it was typed into. Like
// RecordTaskAttemptCommit it fires from the daemon while the worker runs, so
// there is no lock-after-approve gate.
func (m *Manager) RecordTaskNudge(prdID, taskID, sessionID string, at time.Time) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.ID == taskID {
					t.NudgeCount++
					t.NudgeEvents = append(t.NudgeEvents, NudgeEvent{At: at, Count: t.NudgeCount, SessionID: sessionID, Outcome: NudgeOutcomeSent})
					t.UpdatedAt = at
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = at
	})
	return m.store.SavePRD(prd)
}

// TaskNudgeCount returns how many idle-worker nudges the task has recorded
// across all its sessions, or 0 when the task is unknown.
func (m *Manager) TaskNudgeCount(prdID, taskID string) int {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return 0
	}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			if t := &prd.Story[si].Tasks[ti]; t.ID == taskID {
				return t.NudgeCount
			}
		}
	}
	return 0
}

// NudgeEventForSession returns the latest nudge the task recorded for the given
// session, with its outcome, and false when the task is unknown or the session
// has no nudge. Callers read it at the moment they judge the worker.
func (m *Manager) NudgeEventForSession(prdID, taskID, sessionID string) (NudgeEvent, bool) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return NudgeEvent{}, false
	}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			if t := &prd.Story[si].Tasks[ti]; t.ID == taskID {
				return t.NudgeEventForSession(sessionID)
			}
		}
	}
	return NudgeEvent{}, false
}

// RecordTaskNudgeOutcome sets the outcome of the latest nudge sent into the
// given session on the task. It returns an error when the outcome is not one
// of the NudgeOutcome constants, the task is unknown, or the session has no
// recorded nudge.
func (m *Manager) RecordTaskNudgeOutcome(prdID, taskID, sessionID, outcome string) error {
	switch outcome {
	case NudgeOutcomeSent, NudgeOutcomeAnswered, NudgeOutcomeStalled:
	default:
		return fmt.Errorf("unknown nudge outcome %q", outcome)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			t := &prd.Story[si].Tasks[ti]
			if t.ID != taskID {
				continue
			}
			for ei := len(t.NudgeEvents) - 1; ei >= 0; ei-- {
				ev := &t.NudgeEvents[ei]
				if sessionID == "" || ev.SessionID != sessionID {
					continue
				}
				m.store.WithLock(func() {
					ev.Outcome = outcome
					now := time.Now()
					t.UpdatedAt = now
					prd.UpdatedAt = now
				})
				return m.store.SavePRD(prd)
			}
			return fmt.Errorf("no nudge recorded for session %q on task %q", sessionID, taskID)
		}
	}
	return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
}

// RecordTaskDeliveryFailure records one task delivery failure on the task: it
// appends a DeliveryFailureEvent carrying the reason. Like RecordTaskNudge it
// fires from the daemon while the worker runs, so there is no lock-after-approve
// gate.
func (m *Manager) RecordTaskDeliveryFailure(prdID, taskID string, reason string, at time.Time) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.ID == taskID {
					t.DeliveryFailureEvents = append(t.DeliveryFailureEvents, DeliveryFailureEvent{At: at, Reason: reason})
					t.UpdatedAt = at
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = at
	})
	return m.store.SavePRD(prd)
}

// SetStoryLLM (BL381) lets the operator override a story's worker LLM
// (backend / effort / model). All tasks in this story inherit these
// values unless overridden at the task level. Empty string clears the
// override (falls back to PRD-level then global). Accepted-while is
// governed by autonomous.task_override_statuses (default: needs_review /
// revisions_asked / cancelled / blocked).
//
// When the PRD is in none of the accepted statuses (typically "running"),
// the call is accepted only when override_queued_tasks is enabled
// (unset = true — EffectiveOverrideQueuedTasks): the story record is
// updated, the per-task outcome follows the queued-task rule (see
// applyQueuedStoryLLM and the file queued_task_override.go), and the
// structured LLMOverrideResult (changed / left_alone) is returned. The
// result is nil on every classic-path and refused call, so existing
// callers observing a successful change or the pre-change refusal see
// exactly what they saw before.
func (m *Manager) SetStoryLLM(prdID, storyID, backend, effort, model, actor string) (*PRD, *LLMOverrideResult, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, nil, fmt.Errorf("prd %q not found", prdID)
	}
	// Same rule as SetPRDLLM: the worker LLM does not move while the plan is
	// being written.
	if prd.Status == PRDPlanning {
		return nil, nil, planInProgressErr(prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		if EffectiveOverrideQueuedTasks(m.cfg.OverrideQueuedTasks) {
			return m.applyQueuedStoryLLM(prdID, storyID, backend, effort, model, actor)
		}
		return nil, nil, err
	}
	var story *Story
	for i := range prd.Story {
		if prd.Story[i].ID == storyID {
			story = &prd.Story[i]
			break
		}
	}
	if story == nil {
		return nil, nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	// Refuse before any field changes: check the pair the story's tasks
	// will resolve to, using the story's new values over the record's.
	if err := checkResolvedLLMPair(prdID, &Task{}, &Story{Backend: backend, Model: model}, prd, m.AutomationForPRD(prd)); err != nil {
		return nil, nil, err
	}
	warning, err := m.checkPinnedModelHosted(prdID, "story "+storyID, &Task{}, &Story{Backend: backend, Model: model}, prd, model, effectiveNodePin(nil, story))
	if err != nil {
		return nil, nil, err
	}
	m.store.WithLock(func() {
		story.Backend = backend
		story.Effort = Effort(effort)
		story.Model = model
		story.UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_story_llm", Actor: actor,
			Note: fmt.Sprintf("story=%s backend=%s effort=%s model=%s", storyID, backend, effort, model),
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil, nil
}

// SetTaskLLM (BL203, v5.4.0) lets the operator override a task's
// worker LLM (backend / effort / model) before approval. Empty string
// clears the override (falls back to story-level then PRD-level then global).
// Accepted-while is governed by autonomous.task_override_statuses (default:
// needs_review / revisions_asked / cancelled / blocked); outside those
// statuses the worker is locked in — unless override_queued_tasks is
// enabled (unset = true, EffectiveOverrideQueuedTasks), in which case a
// locked status (typically "running") accepts the change when the task has
// not started yet: the new pair is recorded, and a task waiting for a
// capacity lease is retargeted to the new backend's pool with exactly one
// live capacity request for it (applyQueuedTaskLLM). Running and finished
// tasks are never modified; they come back in the result's left_alone list.
func (m *Manager) SetTaskLLM(prdID, taskID, backend, effort, model, actor string) (*PRD, *LLMOverrideResult, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, nil, fmt.Errorf("prd %q not found", prdID)
	}
	// Same rule as SetPRDLLM: the worker LLM does not move while the plan is
	// being written.
	if prd.Status == PRDPlanning {
		return nil, nil, planInProgressErr(prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		if EffectiveOverrideQueuedTasks(m.cfg.OverrideQueuedTasks) {
			return m.applyQueuedTaskLLM(prdID, taskID, backend, effort, model, actor)
		}
		return nil, nil, err
	}
	task, story := findTaskInPRD(prd, taskID)
	if task == nil {
		return nil, nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	// Refuse before any field changes: check the pair the task will run
	// with, after the task's new values are applied over the story and
	// PRD the executor falls back to.
	if err := checkResolvedLLMPair(prdID, &Task{Backend: backend, Model: model}, story, prd, m.AutomationForPRD(prd)); err != nil {
		return nil, nil, err
	}
	warning, err := m.checkPinnedModelHosted(prdID, "task "+taskID, &Task{Backend: backend, Model: model}, story, prd, model, effectiveNodePin(task, story))
	if err != nil {
		return nil, nil, err
	}
	m.store.WithLock(func() {
		task.Backend = backend
		task.Effort = Effort(effort)
		task.Model = model
		task.AdmittedBackend, task.AdmittedModel = "", ""
		task.AdmittedTaskBackend, task.AdmittedTaskModel = "", ""
		task.UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_task_llm", Actor: actor,
			Note: fmt.Sprintf("task=%s backend=%s effort=%s model=%s", taskID, backend, effort, model),
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil, nil
}

// SetTaskGuardrailLLM (BL416) overrides the backend/model used for a
// task's per-task guardrail judge. Presence-aware: a nil pointer leaves
// that field unchanged; a pointer to "" clears it so resolution falls
// back to the PRD-level then global guardrail_backend/guardrail_model.
// Same accepted-while rule as SetTaskLLM (autonomous.task_override_statuses).
func (m *Manager) SetTaskGuardrailLLM(prdID, taskID string, backend, model *string, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		return nil, err
	}
	var task *Task
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			if prd.Story[si].Tasks[ti].ID == taskID {
				task = &prd.Story[si].Tasks[ti]
				break
			}
		}
		if task != nil {
			break
		}
	}
	if task == nil {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	if backend != nil || model != nil {
		// Refuse an unpairable replacement pair first — the same v8.37.2
		// rule the sibling setters enforce via checkLevelPair — so a bare
		// Claude alias on a pi-family backend (or any model the effective
		// backend cannot serve) is a pairing mismatch
		// (ErrModelBackendMismatch) regardless of what other config tiers
		// exist below it.
		if err := checkLevelPair(prdID, backend, model, task.GuardrailBackend, task.GuardrailModel); err != nil {
			return nil, err
		}
		// v9.10.18 — when the call pins/clears the MODEL, additionally
		// require the full unit pair to resolve to a servable model on the
		// copy the call would produce (v9.10.18 no-implicit-default
		// contract): a pin that leaves the unit with no resolvable model
		// is refused here instead of passing validation and failing at
		// judge time. Backend-only calls stay as accepted as before — the
		// unit's model may legitimately come from a lower tier, and the
		// resolver records a loud infra block at judge time if not.
		if model != nil {
			next := *task
			if backend != nil {
				next.GuardrailBackend = *backend
			}
			next.GuardrailModel = *model
			if _, _, _, gerr := m.resolveUnitGuardrailModel(&next, prd); gerr != nil {
				return nil, fmt.Errorf("prd %q: guardrail model: %w", prdID, gerr)
			}
		}
	}
	m.store.WithLock(func() {
		if backend != nil {
			task.GuardrailBackend = *backend
		}
		if model != nil {
			task.GuardrailModel = *model
		}
		task.UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_task_guardrail_llm", Actor: actor,
			Note: fmt.Sprintf("task=%s guardrail_backend=%s guardrail_model=%s", taskID, task.GuardrailBackend, task.GuardrailModel),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetPRDLLM (BL203, v5.4.0) overrides the PRD-level worker LLM defaults
// (backend / effort / model / decomposition LLM). Presence-aware: a nil
// pointer leaves that field unchanged; a pointer to "" clears it so
// resolution falls back to the global default. Only allowed pre-Run.
// Tasks without per-task overrides will inherit these.
func (m *Manager) SetMemorySeed(prdID string, cfg MemorySeedConfig, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.MemorySeed = cfg
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_memory_seed", Actor: actor,
			Note: fmt.Sprintf("enabled=%v max_per_scope=%d", cfg.Enabled, cfg.MaxPerScope),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// validPermissionModes mirrors the claude-code permission-mode set the
// start_session MCP tool already validates against (internal/mcp/server.go).
var validPermissionModes = map[string]bool{
	"default": true, "plan": true, "acceptEdits": true,
	"auto": true, "bypassPermissions": true, "dontAsk": true,
}

// SetPermissionMode (GH#172 D75) updates the PRD's permission_mode, which
// tasks spawned under it inherit as their claude-code --permission-mode
// default (see Task.PermissionMode's own doc comment). Empty clears it
// back to the session/config default.
func (m *Manager) SetPermissionMode(prdID, mode, actor string) (*PRD, error) {
	if mode != "" && !validPermissionModes[mode] {
		return nil, fmt.Errorf("invalid permission_mode %q — valid values: default, plan, acceptEdits, auto, bypassPermissions, dontAsk", mode)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.PermissionMode = mode
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_permission_mode", Actor: actor,
			Note: fmt.Sprintf("permission_mode=%s", mode),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// validThinkingLevels mirrors config.PiThinkingLevels (off|minimal|low|
// medium|high) — the closed pi --thinking set. Kept inline because the
// autonomous package does not import internal/config. "" (unset/clear)
// is always valid and means "fall through the chain".
var validThinkingLevels = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true, "high": true,
}

func thinkingLevelInvalid(level string) error {
	return fmt.Errorf("invalid thinking_level %q — valid values: off, minimal, low, medium, high (empty clears it)", level)
}

// SetPRDThinkingLevel sets the PRD-level pi --thinking level override,
// inherited by every task without its own ThinkingLevel. Empty clears
// it back to the global pi.thinking_level config.
func (m *Manager) SetPRDThinkingLevel(prdID, level, actor string) (*PRD, error) {
	if level != "" && !validThinkingLevels[level] {
		return nil, thinkingLevelInvalid(level)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.ThinkingLevel = level
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_thinking_level", Actor: actor,
			Note: fmt.Sprintf("thinking_level=%s", level),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetStoryThinkingLevel sets the story-level pi --thinking override,
// inherited by tasks in the story without their own ThinkingLevel.
// Empty clears it. Same accepted-while rule as SetStoryLLM
// (autonomous.task_override_statuses).
func (m *Manager) SetStoryThinkingLevel(prdID, storyID, level, actor string) (*PRD, error) {
	if level != "" && !validThinkingLevels[level] {
		return nil, thinkingLevelInvalid(level)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		return nil, err
	}
	found := false
	m.store.WithLock(func() {
		for i := range prd.Story {
			if prd.Story[i].ID == storyID {
				prd.Story[i].ThinkingLevel = level
				prd.Story[i].UpdatedAt = time.Now()
				found = true
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_story_thinking_level", Actor: actor,
			Note: fmt.Sprintf("story=%s thinking_level=%s", storyID, level),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetTaskThinkingLevel sets the task-level pi --thinking override —
// the most specific override in the chain (task → story → PRD →
// pi.thinking_level). Empty clears it. Same accepted-while rule as
// SetTaskLLM (autonomous.task_override_statuses).
func (m *Manager) SetTaskThinkingLevel(prdID, taskID, level, actor string) (*PRD, error) {
	if level != "" && !validThinkingLevels[level] {
		return nil, thinkingLevelInvalid(level)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		return nil, err
	}
	found := false
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if prd.Story[si].Tasks[ti].ID == taskID {
					prd.Story[si].Tasks[ti].ThinkingLevel = level
					prd.Story[si].Tasks[ti].UpdatedAt = time.Now()
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	})
	if !found {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	m.store.WithLock(func() {
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_task_thinking_level", Actor: actor,
			Note: fmt.Sprintf("task=%s thinking_level=%s", taskID, level),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// resolveThinkingLevel — most-specific pi --thinking override wins:
// per-task → per-story → per-PRD → the global pi.thinking_level value
// (passed as `global`; the executor passes "" and lets the session
// manager apply its configured level, keeping the single source of
// truth in one place). Every empty level falls through to the next.
func resolveThinkingLevel(t *Task, story *Story, prd *PRD, global string) string {
	if t != nil && t.ThinkingLevel != "" {
		return t.ThinkingLevel
	}
	if story != nil && story.ThinkingLevel != "" {
		return story.ThinkingLevel
	}
	if prd != nil && prd.ThinkingLevel != "" {
		return prd.ThinkingLevel
	}
	return global
}

// Pause (GH#172 D52) marks a running PRD paused. The already-live
// executor goroutine (if any) notices this on its next result-loop
// iteration (see executor.go's Run) and drains in-flight work without
// starting anything new — this method only flips the stored status;
// it does not itself touch any goroutine.
func (m *Manager) Pause(prdID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	old := m.lockedStatus(prd)
	if old != PRDRunning {
		return nil, fmt.Errorf("prd %q status %q is not running; only a running PRD can be paused", prdID, old)
	}
	m.store.WithLock(func() {
		prd.Status = PRDPaused
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{At: time.Now(), Kind: "pause", Actor: actor})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "pause"), nil)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// Resume (GH#172 D52) flips a paused PRD back to running. It does not
// itself relaunch the executor goroutine — the caller (API.Resume)
// does that the same way API.Run always does, since only the API
// layer holds the spawn/verify callbacks Manager.Run needs.
func (m *Manager) Resume(prdID, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.refuseHeld(prd); err != nil {
		return nil, err
	}
	if err := m.refuseClosedOutcome(prd); err != nil {
		return nil, err
	}
	old := m.lockedStatus(prd)
	if old != PRDPaused {
		return nil, fmt.Errorf("prd %q status %q is not paused; nothing to resume", prdID, old)
	}
	m.store.WithLock(func() {
		prd.Status = PRDRunning
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{At: time.Now(), Kind: "resume", Actor: actor})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, old, m.lastDecisionLocked(prd, "resume"), nil)
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// ResumeParked resumes a PRD that the boot-resume gate parked. It accepts
// ONLY a blocked PRD whose newest park/resume decision is
// "boot_resume_parked" (the Decision parkPRDForBootResume persists, so the
// marker survives a restart); any other state is an error naming the
// allowed state. It clears BlockedReason, records Decision{Kind:"resume"},
// sets the status back to running, persists, emits the status event and
// records a "resumed_by_operator" boot-resume entry. It does not start the
// executor; API.ResumeParked does that through runLocked.
func (m *Manager) ResumeParked(prdID, actor, note string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	var status PRDStatus
	var parked bool
	m.store.WithLock(func() {
		status = prd.Status
		parked = status == PRDBlocked && isBootParked(prd)
	})
	if !parked {
		return nil, fmt.Errorf("prd %q status %q cannot be resumed this way; only a blocked PRD parked by the boot-resume gate can (status %q)", prdID, status, PRDBlocked)
	}
	if err := m.refuseClosedOutcome(prd); err != nil {
		return nil, err
	}
	h := m.bootResumeHooks()
	now := time.Now()
	ageSec := int64(0)
	if newest := newestActivity(prd, h); !newest.IsZero() {
		if d := int64(now.Sub(newest).Seconds()); d > 0 {
			ageSec = d
		}
	}
	live := liveWorkerSessions(prd, h)
	m.store.WithLock(func() {
		prd.Status = PRDRunning
		prd.BlockedReason = ""
		prd.UpdatedAt = now
		prd.Decisions = append(prd.Decisions, Decision{At: now, Kind: "resume", Actor: actor, Note: note})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	m.emitPRDStatus(prd, PRDBlocked, m.lastDecisionLocked(prd, "resume"), nil)
	reason := "operator resumed the parked PRD"
	if note != "" {
		reason += ": " + note
	}
	m.recordBootResume(BootResumeEntry{PRDID: prdID, Outcome: "resumed_by_operator", AgeSeconds: ageSec, Reason: reason, At: now, LiveSessions: live})
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// isBootParked reports whether the newest park/resume decision on prd is
// the boot-resume park marker.
func isBootParked(prd *PRD) bool {
	for i := len(prd.Decisions) - 1; i >= 0; i-- {
		switch prd.Decisions[i].Kind {
		case bootResumeParkedKind:
			return true
		case "resume":
			return false
		}
	}
	return false
}

// SetMemoryHarvest (BL386 Phase 2) updates the PRD's harvest-on-completion config.
func (m *Manager) SetMemoryHarvest(prdID string, cfg MemoryHarvestConfig, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.MemoryHarvest = cfg
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_memory_harvest", Actor: actor,
			Note: fmt.Sprintf("enabled=%v promote_to=%s max=%d", cfg.Enabled, cfg.PromoteTo, cfg.Max),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// prdLLMOverrideAllowed reports whether the worker backend and model of an
// Automaton in the given status may still be moved by *lane fill*: the lane
// retargets an already-admitted run, so a running or completed Automaton is
// locked there. SetPRDLLM uses a separate, more permissive gate (a PRD-level
// change flows to queued/unstarted tasks via resolution, so a running Automaton
// can still accept it when override_queued_tasks is on).
func prdLLMOverrideAllowed(status PRDStatus) bool {
	return status != PRDRunning && status != PRDCompleted
}

// ErrPlanInProgress is returned when a PRD-level LLM mutation is refused
// because a planning run is in flight for the PRD.
var ErrPlanInProgress = errors.New("plan in progress")

// planInProgressErr is the refusal for a worker or guardrail LLM change made
// while the Automaton is planning.
func planInProgressErr(prdID string) error {
	return fmt.Errorf("%w: prd %q is planning (a plan is running); wait for it to finish, then change the LLM settings", ErrPlanInProgress, prdID)
}

// SetPRDLLM updates the PRD's LLM fields. The third return value reports
// the planning-requeue outcome (requirement b): non-nil whenever a planning
// field (decomposition_profile / decomposition_model) was part of the call —
// PlanningUnchanged when there is nothing to move (effective pair unchanged,
// no live planning run, or capacity accounting off), otherwise requeued /
// deferred_to_next_run with the old and new pools plus a reason.
func (m *Manager) SetPRDLLM(prdID string, backend, effort, model, decompositionProfile, decompositionModel *string, actor string) (*PRD, *PlanningRequeueResult, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, nil, fmt.Errorf("prd %q not found", prdID)
	}
	// A worker backend/effort/model change is refused while the plan is being
	// written. A planning-only change (decomposition_profile / _model) stays
	// allowed: it is handled by the planning-requeue path below.
	if prd.Status == PRDPlanning && (backend != nil || effort != nil || model != nil) {
		return nil, nil, planInProgressErr(prdID)
	}
	// Completed Automata are finished — there is nothing left to run, so a
	// worker LLM/effort change reaches no task. A RUNNING Automaton still
	// accepts the change while its queued tasks can be overridden (the new
	// pair flows to unstarted tasks through resolveTaskBackendModel); with
	// override_queued_tasks disabled (explicit false) a running Automaton has
	// no queued task the change could reach and is refused. Same rule as the
	// story/task setters (SetStoryLLM / SetTaskLLM).
	if prd.Status == PRDCompleted {
		return nil, nil, fmt.Errorf("prd %q is completed; worker LLM/effort overrides only apply while the Automaton can still run tasks", prdID)
	}
	if prd.Status == PRDRunning && !EffectiveOverrideQueuedTasks(m.cfg.OverrideQueuedTasks) {
		return nil, nil, fmt.Errorf("prd %q is running and override_queued_tasks is disabled, so the worker LLM/effort change would reach no queued task (enable autonomous.override_queued_tasks, or set it once the Automaton is no longer running)", prdID)
	}
	// The decomposition model is not checked: its backend is the planning
	// backend, which resolvePlannedModel resolves separately.
	if err := checkLevelPair(prdID, backend, model, prd.Backend, prd.Model); err != nil {
		return nil, nil, err
	}
	planChanged := decompositionProfile != nil || decompositionModel != nil
	// The pair the CURRENT record still resolves to — captured before the
	// mutation so the result can report what the run was queued on.
	var oldBackend, oldModel string
	if planChanged {
		oldBackend, oldModel = m.plannerPairFor(prd)
	}
	warning, err := m.checkAutomatonModelHosted(prdID, prd, backend, model)
	if err != nil {
		return nil, nil, err
	}
	m.store.WithLock(func() {
		if backend != nil {
			prd.Backend = *backend
		}
		if effort != nil {
			prd.Effort = Effort(*effort)
		}
		if model != nil {
			prd.Model = *model
		}
		if decompositionProfile != nil {
			prd.DecompositionProfile = *decompositionProfile
		}
		if decompositionModel != nil {
			prd.DecompositionModel = *decompositionModel
		}
		prd.UpdatedAt = time.Now()
		// Decision-log note lists ONLY the fields included in this call:
		// a pointer to "" shows the field as cleared (empty value), a nil
		// field is not mentioned at all.
	})
	var parts []string
	for _, p := range []struct {
		name string
		v    *string
	}{
		{"backend", backend},
		{"effort", effort},
		{"model", model},
		{"decomposition_profile", decompositionProfile},
		{"decomposition_model", decompositionModel},
	} {
		if p.v != nil {
			parts = append(parts, p.name+"="+*p.v)
		}
	}
	note := strings.Join(parts, " ")
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_prd_llm", Actor: actor,
			Note: note,
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	var planning *PlanningRequeueResult
	if planChanged {
		// The profile (or planning model) changed: move a QUEUED planning run
		// onto the pool the CURRENT profile resolves to, or explain why the
		// change applies from the next run (see requeuePlanningRun).
		planning = m.requeuePlanningRun(prdID, actor, oldBackend, oldModel)
	}
	return updated, planning, nil
}

// SetPRDGuardrailLLM (BL416) overrides the PRD-level backend/model used
// by the per-task / per-story guardrail judges. Presence-aware: a nil
// pointer leaves that field unchanged; a pointer to "" clears it so
// resolution falls back to the global guardrail_backend/guardrail_model.
// Same lock rule as SetPRDLLM.
func (m *Manager) SetPRDGuardrailLLM(prdID string, backend, model *string, actor string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if prd.Status == PRDPlanning {
		return nil, planInProgressErr(prdID)
	}
	if prd.Status == PRDRunning || prd.Status == PRDCompleted {
		return nil, fmt.Errorf("prd %q status %q is locked; PRD LLM overrides only apply pre-Run", prdID, prd.Status)
	}
	if err := checkLevelPair(prdID, backend, model, prd.GuardrailBackend, prd.GuardrailModel); err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		if backend != nil {
			prd.GuardrailBackend = *backend
		}
		if model != nil {
			prd.GuardrailModel = *model
		}
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_prd_guardrail_llm", Actor: actor,
			Note: fmt.Sprintf("guardrail_backend=%s guardrail_model=%s", prd.GuardrailBackend, prd.GuardrailModel),
		})
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// validVerificationEffort reports whether e is empty (inherit) or one
// of the Effort constants.
func validVerificationEffort(e string) bool {
	switch Effort(e) {
	case "", EffortLow, EffortMedium, EffortHigh, EffortMax, EffortQuick, EffortNormal, EffortThorough:
		return true
	}
	return false
}

// verificationLLMLocked applies SetTaskLLM's lock rule: verifier LLM
// overrides are accepted only in needs_review / revisions_asked /
// cancelled.
func verificationLLMLocked(prd *PRD) error {
	if prd.Status != PRDNeedsReview && prd.Status != PRDRevisionsAsked && prd.Status != PRDCancelled {
		return fmt.Errorf("prd %q status %q is locked; only needs_review / revisions_asked / cancelled accept LLM overrides", prd.ID, prd.Status)
	}
	return nil
}

// taskOverrideStatusesKnown is the PRD status set a
// task_override_statuses list may name (the models.go PRDStatus constants).
var taskOverrideStatusesKnown = []string{
	string(PRDDraft), string(PRDPlanning), string(PRDNeedsReview), string(PRDApproved),
	string(PRDRevisionsAsked), string(PRDActive), string(PRDRunning), string(PRDCompleted), string(PRDRejected),
	string(PRDCancelled), string(PRDArchived), string(PRDBlocked), string(PRDFailed),
	string(PRDPaused), string(PRDHeld),
}

// TaskOverrideStatusesKnown returns the 15 PRD status names a
// task_override_statuses list may name (the models.go status constants).
func TaskOverrideStatusesKnown() []string {
	return append([]string(nil), taskOverrideStatusesKnown...)
}

// TaskOverrideStatusValid reports whether s is a known PRD status name.
func TaskOverrideStatusValid(s string) bool {
	for _, k := range taskOverrideStatusesKnown {
		if s == k {
			return true
		}
	}
	return false
}

// TaskOverrideStatusesDefault — v9.5.5 default accepted-while list: the
// pre-existing pre-Run trio plus blocked. A blocked PRD is
// operator-held and unblocking it usually starts with re-pointing the
// next retry's LLM, which used to be refused with
// `status "blocked" is locked`.
func TaskOverrideStatusesDefault() []string {
	return []string{string(PRDNeedsReview), string(PRDRevisionsAsked), string(PRDCancelled), string(PRDBlocked)}
}

// EffectiveTaskOverrideStatuses resolves the empty-list-means-default
// convention: non-empty lists are returned verbatim (copy), empty/nil
// lists return the default 4.
func EffectiveTaskOverrideStatuses(list []string) []string {
	if len(list) == 0 {
		return TaskOverrideStatusesDefault()
	}
	return append([]string(nil), list...)
}

// EffectiveOverrideQueuedTasks resolves the nil-means-true convention for
// override_queued_tasks (see config.AutonomousConfig.OverrideQueuedTasks):
// a set pointer reads as itself, an unset (nil) one reads as true — a fleet
// that never set the key gets the new behavior, running LLM overrides
// accepted against unstarted tasks, refused behavior restored by an
// explicit false.
func EffectiveOverrideQueuedTasks(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

// ValidateTaskOverrideStatuses reports the first unknown name and the
// known set. Empty list is VALID (= revert to defaults). Error must be
// exactly the shape (so every surface returns the same message).
func ValidateTaskOverrideStatuses(list []string) error {
	for _, s := range list {
		if !TaskOverrideStatusValid(s) {
			return fmt.Errorf("task_override_statuses: unknown PRD status %q (known: %s)",
				s, strings.Join(taskOverrideStatusesKnown, ", "))
		}
	}
	return nil
}

// taskOverrideLocked enforces the configurable accepted-while rule for
// task-level and story-level LLM override calls (v9.5.5). PRD-level
// overrides keep using verificationLLMLocked / their inline checks.
func (m *Manager) taskOverrideLocked(prd *PRD, prdID string) error {
	eff := EffectiveTaskOverrideStatuses(m.cfg.TaskOverrideStatuses)
	for _, s := range eff {
		if s == string(prd.Status) {
			return nil
		}
	}
	return fmt.Errorf("prd %q status %q is locked; only %s accept LLM overrides (autonomous.task_override_statuses)",
		prdID, prd.Status, strings.Join(eff, " / "))
}

// applyVerificationLLM writes the presence-aware overrides onto the
// three fields: a nil pointer leaves the field unchanged; a pointer to
// "" clears it so resolution falls back to the next level.
// findTaskInPRD returns the task with taskID and the story that holds it,
// or nil, nil when no task matches.
func findTaskInPRD(prd *PRD, taskID string) (*Task, *Story) {
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			if prd.Story[si].Tasks[ti].ID == taskID {
				return &prd.Story[si].Tasks[ti], &prd.Story[si]
			}
		}
	}
	return nil, nil
}

// pickString returns the value a presence-aware setter field carries: the
// new value when the call sent the field (a nil pointer means it did not),
// otherwise the record's current value.
func pickString(next *string, current string) string {
	if next == nil {
		return current
	}
	return *next
}

// checkLevelPair refuses a backend/model override at one level (PRD, story
// or task) when the call sets either field. The pair checked is the one the
// level will hold after the call: a field the call leaves out keeps its
// current value. A call that touches neither field is not checked, so an
// unrelated edit cannot be refused over a pair it never changed.
func checkLevelPair(prdID string, backend, model *string, curBackend, curModel string) error {
	if backend == nil && model == nil {
		return nil
	}
	if err := validateModelForBackend(pickString(backend, curBackend), pickString(model, curModel)); err != nil {
		return fmt.Errorf("prd %q: %w", prdID, err)
	}
	return nil
}

// checkResolvedLLMPair refuses a story- or task-level worker pair that the
// executor would run with. It resolves the effective backend and model
// through resolveTaskBackendModel, so an empty backend inherits the story
// or PRD backend exactly as a run does.
func checkResolvedLLMPair(prdID string, task *Task, story *Story, prd *PRD, auto *Automation) error {
	backend, model := resolveTaskBackendModel(task, story, prd, auto, "")
	if err := validateModelForBackend(backend, model); err != nil {
		return fmt.Errorf("prd %q: %w", prdID, err)
	}
	return nil
}

func applyVerificationLLM(dstBackend, dstModel *string, dstEffort *Effort, backend, model, effort *string) {
	if backend != nil {
		*dstBackend = *backend
	}
	if model != nil {
		*dstModel = *model
	}
	if effort != nil {
		*dstEffort = Effort(*effort)
	}
}

// SetTaskVerificationLLM overrides the verifier backend/model/effort
// for one task (most specific level; see ResolveVerificationLLM).
// Presence-aware: a nil pointer leaves that field unchanged; a pointer
// to "" clears it so resolution falls back to the story, then the
// Automaton, then the global verification_* config. Same accepted-while
// rule as SetTaskLLM (autonomous.task_override_statuses).
func (m *Manager) SetTaskVerificationLLM(prdID, taskID string, backend, model, effort *string, actor string) (*PRD, error) {
	if effort != nil && !validVerificationEffort(*effort) {
		return nil, fmt.Errorf("invalid verification effort %q", *effort)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		return nil, err
	}
	var task *Task
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			if prd.Story[si].Tasks[ti].ID == taskID {
				task = &prd.Story[si].Tasks[ti]
				break
			}
		}
		if task != nil {
			break
		}
	}
	if task == nil {
		return nil, fmt.Errorf("task %q not found in prd %q", taskID, prdID)
	}
	if err := checkLevelPair(prdID, backend, model, task.VerificationBackend, task.VerificationModel); err != nil {
		return nil, err
	}
	warning, err := m.checkLevelModelHosted(prdID, "task "+taskID+" verifier", backend, model, task.VerificationBackend)
	if err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		applyVerificationLLM(&task.VerificationBackend, &task.VerificationModel, &task.VerificationEffort, backend, model, effort)
		task.UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_task_verification_llm", Actor: actor,
			Note: fmt.Sprintf("task=%s verification_backend=%s verification_model=%s verification_effort=%s",
				taskID, task.VerificationBackend, task.VerificationModel, task.VerificationEffort),
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetStoryVerificationLLM overrides the verifier backend/model/effort
// for every task in one story that has no task-level override.
// Presence-aware like SetTaskVerificationLLM; "" falls back to the
// Automaton then the global verification_* config. Same accepted-while
// rule as SetTaskLLM (autonomous.task_override_statuses).
func (m *Manager) SetStoryVerificationLLM(prdID, storyID string, backend, model, effort *string, actor string) (*PRD, error) {
	if effort != nil && !validVerificationEffort(*effort) {
		return nil, fmt.Errorf("invalid verification effort %q", *effort)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := m.taskOverrideLocked(prd, prdID); err != nil {
		return nil, err
	}
	var story *Story
	for i := range prd.Story {
		if prd.Story[i].ID == storyID {
			story = &prd.Story[i]
			break
		}
	}
	if story == nil {
		return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	if err := checkLevelPair(prdID, backend, model, story.VerificationBackend, story.VerificationModel); err != nil {
		return nil, err
	}
	warning, err := m.checkLevelModelHosted(prdID, "story "+storyID+" verifier", backend, model, story.VerificationBackend)
	if err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		applyVerificationLLM(&story.VerificationBackend, &story.VerificationModel, &story.VerificationEffort, backend, model, effort)
		story.UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_story_verification_llm", Actor: actor,
			Note: fmt.Sprintf("story=%s verification_backend=%s verification_model=%s verification_effort=%s",
				storyID, story.VerificationBackend, story.VerificationModel, story.VerificationEffort),
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// SetPRDVerificationLLM overrides the Automaton-level verifier
// backend/model/effort. Presence-aware like SetTaskVerificationLLM; ""
// falls back to the global verification_* config. Same lock rule as
// SetPRDLLM.
func (m *Manager) SetPRDVerificationLLM(prdID string, backend, model, effort *string, actor string) (*PRD, error) {
	if effort != nil && !validVerificationEffort(*effort) {
		return nil, fmt.Errorf("invalid verification effort %q", *effort)
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := verificationLLMLocked(prd); err != nil {
		return nil, err
	}
	if err := checkLevelPair(prdID, backend, model, prd.VerificationBackend, prd.VerificationModel); err != nil {
		return nil, err
	}
	warning, err := m.checkLevelModelHosted(prdID, "Automaton verifier", backend, model, prd.VerificationBackend)
	if err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		applyVerificationLLM(&prd.VerificationBackend, &prd.VerificationModel, &prd.VerificationEffort, backend, model, effort)
		prd.UpdatedAt = time.Now()
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "set_prd_verification_llm", Actor: actor,
			Note: fmt.Sprintf("verification_backend=%s verification_model=%s verification_effort=%s",
				prd.VerificationBackend, prd.VerificationModel, prd.VerificationEffort),
		})
		recordModelWarning(prd, warning, actor)
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	updated, _ := m.store.GetPRD(prdID)
	return updated, nil
}

// InstantiateTemplate (BL191 Q2) takes a template PRD + caller-supplied
// vars and stores a fresh executable PRD with substitutions applied to
// spec, title, and per-task spec strings. Required vars without a value
// are an error; defaults fill missing optionals.
func (m *Manager) InstantiateTemplate(templateID string, vars map[string]string, actor string) (*PRD, error) {
	tmpl, ok := m.store.GetPRD(templateID)
	if !ok {
		return nil, fmt.Errorf("template %q not found", templateID)
	}
	if !tmpl.IsTemplate {
		return nil, fmt.Errorf("prd %q is not a template", templateID)
	}
	resolved := make(map[string]string, len(tmpl.TemplateVars))
	for _, v := range tmpl.TemplateVars {
		if val, ok := vars[v.Name]; ok && val != "" {
			resolved[v.Name] = val
			continue
		}
		if v.Default != "" {
			resolved[v.Name] = v.Default
			continue
		}
		if v.Required {
			return nil, fmt.Errorf("template var %q is required but missing", v.Name)
		}
	}
	subst := func(s string) string {
		out := s
		for name, val := range resolved {
			out = replaceAll(out, "{{"+name+"}}", val)
		}
		return out
	}
	newPRD, err := m.store.CreatePRD(subst(tmpl.Spec), tmpl.ProjectDir, tmpl.Backend, tmpl.Model, tmpl.Effort)
	if err != nil {
		return nil, err
	}
	m.store.WithLock(func() {
		newPRD.Title = subst(tmpl.Title)
		newPRD.TemplateOf = tmpl.ID
		newPRD.LanePreference = tmpl.LanePreference
		newPRD.VerificationBackend = tmpl.VerificationBackend
		newPRD.VerificationModel = tmpl.VerificationModel
		newPRD.VerificationEffort = tmpl.VerificationEffort
		// Copy stories with substitutions applied to per-task specs.
		for _, st := range tmpl.Story {
			st2 := st
			tasks2 := make([]Task, 0, len(st.Tasks))
			for _, t := range st.Tasks {
				t2 := t
				t2.Spec = subst(t.Spec)
				t2.Title = subst(t.Title)
				t2.DaemonAdded = false
				t2.ProtectedBaseline = nil
				tasks2 = append(tasks2, t2)
			}
			st2.Tasks = tasks2
			newPRD.Story = append(newPRD.Story, st2)
		}
		if len(newPRD.Story) > 0 {
			// Pre-decomposed from template — land in needs_review so operator
			// can confirm before Run.
			newPRD.Status = PRDNeedsReview
		}
		newPRD.Decisions = append(newPRD.Decisions, Decision{
			At: time.Now(), Kind: "template_instantiate", Actor: actor,
			Note: fmt.Sprintf("from=%s vars=%d", tmpl.ID, len(resolved)),
		})
	})
	if err := m.store.SavePRD(newPRD); err != nil {
		return nil, err
	}
	if newPRD.Status == PRDNeedsReview {
		// Freshly created PRD: no prior status, so OldStatus is empty.
		m.emitPRDStatus(newPRD, "", m.lastDecisionLocked(newPRD, "template_instantiate"), nil)
	}
	updated, _ := m.store.GetPRD(newPRD.ID)
	return updated, nil
}

// replaceAll is a small allocation-friendly substring replace; bypasses
// strings.ReplaceAll only because we want zero-package-import in this
// hot path.
func replaceAll(s, old, new string) string {
	for {
		i := indexOf(s, old)
		if i < 0 {
			return s
		}
		s = s[:i] + new + s[i+len(old):]
	}
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// Status returns a snapshot of the loop state.
//
// v5.22.0 — observability fill-in for BL191 Q4 + Q6. Counts
// ChildPRDs (parent_prd_id != ""), MaxDepthSeen, BlockedPRDs
// (status == PRDBlocked), and VerdictCounts (outcome rollup across
// every Story.Verdicts + Task.Verdicts) so operators querying
// /api/autonomous/status get visible signal for the recursion + per-
// task/story guardrail features.
func (m *Manager) Status() LoopStatus {
	// Built before m.mu is taken: the summaries read the Automation store
	// and the PRD store, and neither may be entered while holding m.mu.
	automations := m.automationStatusSummaries(time.Now())
	usageBackoff := m.usageBackoffSummary()
	budgets := m.budgetsSummary()
	// Host load check snapshot: the provider reads the check's own
	// state (host_load.go), not the manager or its stores.
	m.mu.Lock()
	hostLoadFn := m.hostLoadStatusFn
	m.mu.Unlock()
	var hostLoad *HostLoadStatus
	if hostLoadFn != nil {
		hl := hostLoadFn()
		hostLoad = &hl
	}
	// Same rule for the task views: they read the PRD store and the ledger.
	queue, holdings := m.buildTaskVisibility(budgets)
	// Held tasks are read under the store lock (the lock is not re-entrant, so
	// this runs before m.mu is taken, as the PRD reads above do).
	var held []HeldTaskStatus
	m.store.WithLock(func() { held = heldTasksAcrossPRDs(m.store.prds) })
	memCeiling := m.memoryCeilingStatus() // takes m.mu itself
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.status
	st.ReviewNeeded = held
	st.MemoryCeiling = memCeiling
	st.Budgets = budgets
	st.Queue, st.Holdings = queue, holdings
	st.BootResume = append([]BootResumeEntry(nil), m.bootResumeReport...)
	st.UsageBackoff = usageBackoff
	st.HostLoad = hostLoad
	st.Running = m.ctx != nil && m.ctx.Err() == nil
	verdictCounts := map[string]int{}
	// Notify block (notify-events): the effective global default plus the
	// non-finished Automata whose own (or profile) list overrides it.
	// defNotify is captured under m.mu like every other Config read; the
	// tier resolution itself is the lock-free core (store calls may run
	// under m.mu — same nesting as the ListPRDs loop below).
	defNotify := m.cfg.NotifyDefaultEvents
	if defNotify == nil {
		defNotify = DefaultNotifyEvents()
	}
	notifyDefault := copyStrings(defNotify)
	if notifyDefault == nil {
		notifyDefault = []string{}
	}
	var notifyOverrides []NotifyOverride
	for _, p := range m.store.ListPRDs() {
		if p.Status == PRDActive || p.Status == PRDRunning {
			st.ActivePRDs++
		}
		if p.ParentPRDID != "" {
			st.ChildPRDsTotal++
		}
		if p.Depth > st.MaxDepthSeen {
			st.MaxDepthSeen = p.Depth
		}
		if p.Status == PRDBlocked {
			st.BlockedPRDs++
		}
		if p.Status == PRDHeld {
			// A hold is the operator's decision, not a stuck Automaton.
			st.HeldPRDs++
		}
		// The Automaton overrides the global notify tier when its resolved
		// set comes from the automaton or profile tier; finished Automata
		// no longer running and never count as overrides.
		if !finishedPRDStatus(p.Status) {
			if set := m.resolveNotifyTier(p, defNotify); set.Source != NotifySourceGlobal {
				notifyOverrides = append(notifyOverrides, NotifyOverride{
					ID:     p.ID,
					Source: set.Source,
					Events: set.Events,
				})
			}
		}
		for _, s := range p.Story {
			for _, v := range s.Verdicts {
				if v.Outcome != "" {
					verdictCounts[v.Outcome]++
				}
			}
			for _, t := range s.Tasks {
				switch t.Status {
				case TaskQueued:
					st.QueuedTasks++
				case TaskInProgress, TaskRunningTests, TaskVerifying:
					st.RunningTasks++
				}
				for _, v := range t.Verdicts {
					if v.Outcome != "" {
						verdictCounts[v.Outcome]++
					}
				}
				// BL367 — quality gate counters.
				if t.QualityGateResult != nil {
					st.QualityGateRuns++
					if t.QualityGateResult.Invalid {
						st.QualityGateInvalid++ // invalid baseline: neither pass nor regression
					} else if t.QualityGateResult.Regression {
						st.QualityGateFail++
						st.QualityGateRegressions++
					} else {
						st.QualityGatePass++
					}
				}
				if t.NudgeCount > 0 {
					backend, _ := admittedWorker(&t, &s, p, m.AutomationForPRD(p), executionFallbackBackend(m.cfg, p))
					if backend == "" {
						backend = "unknown"
					}
					st.NudgesTotal += t.NudgeCount
					st.NudgeTasks = append(st.NudgeTasks, TaskNudge{PRDID: p.ID, StoryID: s.ID, TaskID: t.ID, Backend: backend, Count: t.NudgeCount})
					if st.NudgesByBackend == nil {
						st.NudgesByBackend = map[string]int{}
					}
					st.NudgesByBackend[backend] += t.NudgeCount
				}
				// BL382 — cancelled task count.
				if t.Status == TaskCancelled {
					st.TasksCancelled++
				}
			}
			// BL382 — cancelled story count.
			if s.Status == StoryCancelled {
				st.StoriesCancelled++
			}
		}
		// BL382 — requeued task count from decision log.
		for _, d := range p.Decisions {
			if d.Kind == "requeue_task" {
				st.TasksRequeued++
			}
		}
	}
	if len(verdictCounts) > 0 {
		st.VerdictCounts = verdictCounts
	}
	// Notify block — the resolved global tier and the per-Automaton
	// overrides, sorted by ID and capped. Both lists are never nil, so
	// the block always emits both keys as lists (empty, never null).
	if len(notifyOverrides) > 0 {
		sort.Slice(notifyOverrides, func(i, j int) bool {
			return notifyOverrides[i].ID < notifyOverrides[j].ID
		})
		if len(notifyOverrides) > NotifyStatusMaxOverrides {
			notifyOverrides = notifyOverrides[:NotifyStatusMaxOverrides]
		}
	} else {
		notifyOverrides = []NotifyOverride{}
	}
	st.Notify = &NotifyStatus{
		DefaultEvents: notifyDefault,
		Overrides:     notifyOverrides,
	}
	st.Warnings = PairingWarnings(m.entryKind, m.cfg, m.pairingDecomposeRefs(m.cfg))
	st.Automations = automations
	return st
}

// Start kicks the background loop. Idempotent.
func (m *Manager) Start(parent context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx != nil && m.ctx.Err() == nil {
		return // already running
	}
	if !m.cfg.Enabled {
		return
	}
	m.ctx, m.cancel = context.WithCancel(parent)
	go m.run(m.ctx)
	m.startArchivePass(m.ctx)
	if r := m.progressSnaps; r != nil {
		go r.Run(m.ctx)
	}
}

// Stop signals the loop to exit (does not block).
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
		m.ctx = nil
	}
}

// reconcileStuckTasks scans all PRDs on daemon start and resolves any stuck
// TaskInProgress/TaskVerifying/TaskRunningTests whose session is gone (B90).
// TaskVerifying/TaskRunningTests tasks resolve via ResolveVerifyingTask: a
// recorded ok verification verdict is applied (TaskCompleted) instead of a
// blind reset; everything else — TaskInProgress, or a verifying task with a
// failed or missing verdict — resets to TaskPending (not failed) so the
// executor restart picks it up naturally, avoiding the bug where tasks end up
// stuck in failed state because resetInProgressTasksForResume only looks for
// TaskInProgress (which reconcileStuckTasks would have already converted).
func (m *Manager) reconcileStuckTasks() {
	m.mu.Lock()
	aliveFn := m.sessionAliveFn
	killerFn := m.sessionKillerFn
	listFn := m.sessionListerFn
	agentStartedFn := m.sessionAgentStartedFn
	outputFn := m.sessionOutputFn
	m.mu.Unlock()

	m.bootPassMu.Lock()
	defer m.bootPassMu.Unlock()
	prds := m.store.ListPRDs()
	for _, prd := range prds {
		if m.bootResumed[prd.ID] {
			continue // the resume pass has it, and may be running it already
		}
		if prd.Status != PRDRunning && prd.Status != PRDActive {
			continue
		}
		if m.closedToRecovery(prd) {
			continue
		}
		changed := false
		adoptedAny := false
		verdictCompleted, verdictRequeued := 0, 0
		var reset []pendingTaskEvent
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				t := &prd.Story[si].Tasks[ti]
				if t.Status != TaskInProgress && t.Status != TaskVerifying && t.Status != TaskRunningTests {
					continue
				}
				m.markInterrupted(t)
				completing := false
				startFailed := false
				if t.Status == TaskVerifying || t.Status == TaskRunningTests {
					switch ResolveVerifyingResume(aliveFn, stableAgentStarted(agentStartedFn), outputFn, func() (*VerificationResult, bool) { return m.verifierVerdict(prd.ID, t.ID) }, t) {
					case VerifyingResumeFinishChecks:
						log.Printf("[autonomous] boot-reconcile: prd=%s task=%s kept verifying (verdict saved, the checks after it have not finished)", prd.ID, t.ID)
						continue
					case VerifyingResumeStartFailed:
						// Live bare shell whose agent never started: never adopted. The reset
						// below ends the session and requeues the task.
						startFailed = true
					case VerifyingResumeKeepLive:
						continue // session still live; leave it
					case VerifyingResumeReattach:
						// A live verifier session (adopted on this task) is still judging
						// it: attach a fresh waiter to that session and its result file.
						// No second verifier is spawned, the worker is not reset and no
						// retry is counted.
						m.adoptCapacity(prd, t)
						if m.reattachVerifier(prd.ID, t.ID, t.VerifierSessionID) {
							log.Printf("[autonomous] boot-reconcile: prd=%s task=%s kept verifying on live verifier session %s (waiter attached, no verifier spawn, no retry counted)",
								prd.ID, t.ID, t.VerifierSessionID)
						} else {
							log.Printf("[autonomous] boot-reconcile: prd=%s task=%s kept verifying on live verifier session %s (no waiter connected, no verifier spawn, no retry counted)",
								prd.ID, t.ID, t.VerifierSessionID)
						}
						continue
					case VerifyingResumeConsume:
						// The verdict reached the result file even though the verifier
						// ended: consume that verdict as the outcome — a pass completes
						// the task, a fail is recorded and the task is requeued for the
						// normal retry path. Either way no new verification is spawned
						// and the worker is not re-run.
						if v, ok := m.verifierVerdict(prd.ID, t.ID); ok && v != nil {
							if v.OK {
								completing = true
							}
							m.store.MutateTask(t.ID, func(x *Task) { x.Verification = v })
						}
						// A missing/unparseable file at consume time falls through to
						// the reset below with no verdict recorded.
					case VerifyingResumeReverify:
						if m.cutOffBeforeResult(t) {
							break
						}
						// The worker finished and no verdict is recorded: keep the
						// task verifying with its session, result and SHAs
						// untouched, so executeOne verifies it once instead of
						// running the worker again. No kill, no retry counted.
						m.adoptCapacity(prd, t)
						log.Printf("[autonomous] boot-reconcile: prd=%s task=%s kept verifying (worker finished, no verdict recorded, session %s)",
							prd.ID, t.ID, t.SessionID)
						continue
					case VerifyingResumeComplete:
						// A recorded ok verification verdict stands: complete the
						// task instead of blindly re-running it. Verification is
						// kept untouched.
						completing = true
					}
				} else if aliveFn != nil && t.SessionID != "" && aliveFn(t.SessionID) {
					continue // session still live; leave it (TaskInProgress)
				} else if !attemptRejected(t) && decideInProgressResume(aliveFn, nil, outputFn, t.SessionID) == resumeFinished {
					// Finished while the daemon was down: to its checks, not run again.
					m.adoptCapacity(prd, t)
					oldStatus := t.Status
					m.store.WithLock(func() {
						t.Status = TaskVerifying
						t.UpdatedAt = time.Now()
					})
					reset = append(reset, pendingTaskEvent{t: t, oldStatus: oldStatus, oldSession: t.SessionID})
					adoptedAny = true
					log.Printf("[autonomous] boot-reconcile: prd=%s task=%s (in_progress) finished while daemon was down (session %s), moved to verifying", prd.ID, t.ID, t.SessionID)
					continue
				}
				// A live session may belong to this task even though its link is
				// empty or dead (created just before the restart): adopt it
				// instead of resetting. Extra live matches are left to the
				// reset-cleanup path.
				if !completing && !startFailed {
					if id, _ := m.adoptUnlinkedSession(prd, t, listFn); id != "" {
						// Older live matches would run beside the adopted session.
						m.endDuplicateSessions(prd, t, id, "autonomous.boot-reconcile.duplicate", fmt.Sprintf("duplicate of the session adopted on daemon restart (keep %s)", m.duplicateSessionKeep()))
						adoptedAny = true
						continue
					}
				}
				if !completing && !startFailed {
					if settled, toChecks := m.settleLostWorker(prd, t); settled {
						adoptedAny = adoptedAny || toChecks
						continue
					}
				}
				// Kill any surviving tmux session so the new executor doesn't
				// spawn alongside it.
				if killerFn != nil && t.SessionID != "" {
					why := fmt.Sprintf("boot-reconcile: task %s was %s with no live session; the surviving session is ended so the new executor does not spawn beside it", t.ID, t.Status)
					if err := killerFn(t.SessionID, "autonomous.boot-reconcile.stuck", why); err != nil {
						log.Printf("[autonomous] boot-reconcile: kill orphaned session %s: %v", t.SessionID, err)
					}
				}
				// Count the orphaned verifying resolutions for the audit entry.
				if t.Status == TaskVerifying || t.Status == TaskRunningTests {
					if completing {
						verdictCompleted++
					} else {
						verdictRequeued++
					}
				}
				// Every other live session of this task or its worktree must end
				// before the replacement launches.
				endedByReset := m.endLiveSessionsOfTask(prd, t, "", "autonomous.boot-reconcile.reset", taskResetEndReason(prd.ID, t.ID))
				m.store.WithLock(func() { recordEndedSessions(prd, t, endedByReset, "task reset on daemon restart") })
				now := time.Now()
				if completing {
					log.Printf("[autonomous] boot-reconcile: prd=%s task=%s status=%s session=%s → TaskCompleted (recorded ok verification, dead session)",
						prd.ID, t.ID, t.Status, t.SessionID)
					// The session is gone, so the task's node lease is freed here
					// rather than left for the periodic reaper.
					m.releaseCapacity(t.ID)
					m.recordBootLaunchEnd(t, passedAttempt())
					m.store.WithLock(func() {
						reset = append(reset, pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID})
						t.Status = TaskCompleted
						t.CompletedAt = &now
						t.Error = ""
						t.SessionID = ""
						t.UpdatedAt = now
					})
				} else {
					log.Printf("[autonomous] boot-reconcile: prd=%s task=%s status=%s session=%s → TaskPending (session gone on daemon restart)",
						prd.ID, t.ID, t.Status, t.SessionID)
					m.releaseCapacity(t.ID)
					m.recordLostLaunch(t)
					m.store.WithLock(func() {
						reset = append(reset, pendingTaskEvent{t: t, oldStatus: t.Status, oldSession: t.SessionID})
						dropRejectedAttempt(t)
						t.Status = TaskPending
						t.Error = ""
						t.SessionID = ""
						t.UpdatedAt = now
					})
				}
				changed = true
			}
		}
		if !changed && !adoptedAny {
			continue
		}
		now := time.Now()
		m.store.WithLock(func() {
			prd.UpdatedAt = now
			if changed {
				prd.Decisions = append(prd.Decisions, Decision{
					At:    now,
					Kind:  "boot_reconcile",
					Actor: "autonomous",
					Note:  "orphaned task(s) resolved to completed (recorded ok verification) or pending on daemon restart",
				})
			}
			// Auditable verification of the orphaned-verifying resolutions: record
			// how many verifying tasks completed from a recorded ok verdict vs how
			// many were re-queued for retry. Guarded so a PRD saved twice in the
			// same boot pass never carries two verifying_resolution entries.
			if verdictCompleted+verdictRequeued > 0 && !decisionKindExists(prd, verifyingResolution) {
				prd.Decisions = append(prd.Decisions, Decision{
					At:    now,
					Kind:  verifyingResolution,
					Actor: "autonomous",
					Note:  fmt.Sprintf("boot pass resolved %d orphaned verifying task(s) to completed (recorded ok verification) and re-queued %d for retry", verdictCompleted, verdictRequeued),
				})
			}
		})
		if err := m.store.SavePRD(prd); err != nil {
			log.Printf("[autonomous] boot-reconcile: save prd=%s: %v", prd.ID, err)
		} else {
			m.emitPendingTaskEvents(prd, reset, m.lastDecisionLocked(prd, "boot_reconcile"))
		}
	}
}

// run is the loop body. v1 is intentionally minimal: marks newly-
// active PRDs so external schedulers (e.g. main daemon's
// pipeline.Executor or operator-driven `datawatch autonomous run`)
// can pick them up. The actual Task → Session dispatch is done by
// the executor in executor.go (called from REST handler).
//
// ctx is the context Start created. The loop must not read m.ctx: Stop
// clears it, and a loop that had not yet reached its select would then call
// Done on a nil context.
func (m *Manager) run(ctx context.Context) {
	m.RestoreClosedRecords()
	m.reconcileStuckTasks()

	// Daemon start — clean as we go, not as a cleanup job: run both
	// safety-net passes once, before the first poll, so leftovers from
	// before this process started are handled immediately. The owner's
	// end-of-work paths should have released everything, and a pass
	// error is recorded on the cleanup status, never fatal: the daemon
	// start cannot fail because of a cleanup.
	m.CleanupWorktreesPass()
	m.ReconcileOwnership()
	m.SweepDaemonTempPass()
	// One-shot migration re-run as an idempotent no-op thereafter: strip the
	// platform context block (owned by the daemon, re-appended at delivery)
	// from the rules files of the stored Automations' project directories.
	m.sweepPlatformContextMigration()
	// Disk check — the same rate-limited alert the poll raises, so a
	// full disk is surfaced at start instead of on the first idle tick.
	if due, st := m.CleanupDiskPass(); due {
		m.alertCleanupDisk(st)
	}
	// Daily pending-branch alert: checked at start and on every tick; it
	// raises at most one alert per calendar day (unlanded_alert.go).
	m.startUnlandedAlertCheck(ctx)

	interval := time.Duration(m.cfg.PollIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	// Timed merge retry runs on its own goroutine so a slow pass never
	// blocks the poll loop; it exits on ctx.Done.
	go m.runMergeRetryLoop(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			m.status.LastTickAt = time.Now()
			m.mu.Unlock()
			m.RestoreClosedRecords()
			m.sweepOrphanSessions()
			m.sweepStuckRunning()
			// One hold-expiry pass on the same tick: an expired hold-until time
			// marks the hold, records one decision and raises exactly one
			// alert; it never changes the status or starts the Automaton.
			m.ExpireHolds(m.holdNow())
			m.sweepCapacityWaits()
			m.sweepPlatformContextMigration()
			m.startUnlandedAlertCheck(ctx)
		}
	}
}

// CloneToTemplate creates a new Template from a completed (or any terminal)
// PRD's spec + title. Strips execution state; use_count starts at 0.
func (m *Manager) CloneToTemplate(prdID, description, actor string) (*Template, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	return m.templates.Create(prd.Title, description, prd.Spec, "", prd.ID, nil)
}

// InstantiateFromTemplateStore (BL221 v6.2.0) — substitutes vars in a
// TemplateStore entry and creates a new draft PRD with the resulting spec.
func (m *Manager) InstantiateFromTemplateStore(templateID string, vars map[string]string, projectDir, backend string, effort Effort) (*PRD, error) {
	spec, _, err := m.templates.Instantiate(templateID, vars)
	if err != nil {
		return nil, err
	}
	return m.store.CreatePRD(spec, projectDir, backend, "", effort)
}

// ── BL221 (v6.2.0) Phase 3 — scan framework ──────────────────────────────

// SetScanGrader wires the LLM rules-check grader (Option C: inline LLM via
// POST /api/ask loopback). Nil disables LLM grading even when
// cfg.Scan.RulesGraderEnabled is true.
func (m *Manager) SetScanGrader(fn scan.GraderFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.graderFn = fn
}

// SetRuleEditorFn wires the LLM rule-editor (Phase 3b): proposes AGENT.md
// changes for scan violations. Nil disables rule editing.
func (m *Manager) SetRuleEditorFn(fn scan.RuleEditorFn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ruleEditorFn = fn
}

// ScanConfig returns a copy of the current scan sub-config.
func (m *Manager) ScanConfig() scan.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.Scan
}

// SetScanConfig replaces the scan sub-config at runtime.
func (m *Manager) SetScanConfig(sc scan.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.Scan = sc
}

// RunScan executes the configured scanners against the PRD's project_dir.
// Results are cached in memory (last result per PRD); re-run to refresh.
func (m *Manager) RunScan(prdID string) (*scan.Result, error) {
	m.mu.Lock()
	cfg := m.cfg
	grader := m.graderFn
	m.mu.Unlock()

	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if prd.ProjectDir == "" {
		return nil, fmt.Errorf("prd %q has no project_dir set", prdID)
	}

	sc := cfg.Scan
	var scanners []scan.Scanner
	if sc.SASTEnabled {
		scanners = append(scanners, scan.NewSASTScanner())
	}
	if sc.SecretsEnabled {
		scanners = append(scanners, scan.NewSecretsScanner())
	}
	if sc.DepsEnabled {
		scanners = append(scanners, scan.NewDepsScanner())
	}
	// BL406 Phase 1 — the fourth, data-driven scan category. Runs
	// whenever there are rules configured, independent of the three
	// boolean toggles above (project rules aren't security scanners).
	if len(sc.ProjectRules) > 0 {
		scanners = append(scanners, scan.NewProjectRulesScanner(sc.ProjectRules, buildPRDParityContext(prd)))
	}

	gradeFn := grader
	if !sc.RulesGraderEnabled {
		gradeFn = nil
	}

	r := scan.Run(prd.ProjectDir, sc, scanners, gradeFn)
	r.PRDID = prdID
	m.scanResults.Store(prdID, &r)
	m.fireUpstreamIssueActions(sc.ProjectRules, r.Findings)
	return &r, nil
}

// GetScanResult returns the latest cached scan result for a PRD.
func (m *Manager) GetScanResult(prdID string) (*scan.Result, bool) {
	v, ok := m.scanResults.Load(prdID)
	if !ok {
		return nil, false
	}
	r, ok := v.(*scan.Result)
	return r, ok
}

// CreateFixPRD creates a child PRD whose spec targets the violations in the
// last cached scan result for prdID. Returns the new child PRD.
func (m *Manager) CreateFixPRD(prdID string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	v, hasScan := m.scanResults.Load(prdID)
	if !hasScan {
		return nil, fmt.Errorf("no scan result for prd %q; run scan first", prdID)
	}
	result, _ := v.(*scan.Result)
	if result == nil || len(result.Findings) == 0 {
		return nil, fmt.Errorf("no findings to fix in prd %q", prdID)
	}
	spec := scan.BuildFixSpec(result.Findings)
	child, err := m.store.CreatePRD(spec, prd.ProjectDir, prd.Backend, prd.Model, prd.Effort)
	if err != nil {
		return nil, err
	}
	child.ParentPRDID = prdID
	if err := m.store.SavePRD(child); err != nil {
		return nil, err
	}
	// The fix child starts from the scanned Automaton's setup; its project
	// directory becomes the repository directory, never a worktree path.
	m.inheritFromParent(child, prd, childExplicit{})
	return child, nil
}

// ProposeRuleEdits calls the rule-editor LLM to suggest AGENT.md changes
// based on the latest scan findings for prdID.
func (m *Manager) ProposeRuleEdits(prdID string) (string, error) {
	m.mu.Lock()
	fn := m.ruleEditorFn
	m.mu.Unlock()
	if fn == nil {
		return "", fmt.Errorf("rule editor not configured (set rules_grader_enabled + ask-compatible backend)")
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return "", fmt.Errorf("prd %q not found", prdID)
	}
	v, hasScan := m.scanResults.Load(prdID)
	if !hasScan {
		return "", fmt.Errorf("no scan result for prd %q; run scan first", prdID)
	}
	result, _ := v.(*scan.Result)
	if result == nil || len(result.Findings) == 0 {
		return "", fmt.Errorf("no findings to propose rules for in prd %q", prdID)
	}
	return fn(result.Findings, prd.ProjectDir)
}

// ── BL221 (v6.2.0) Phase 4 — type registry, Guided Mode, skills ──────────

// ListTypes returns the current type registry (builtin + operator-registered).
func (m *Manager) ListTypes() []AutomatonType {
	m.typesMu.Lock()
	defer m.typesMu.Unlock()
	out := make([]AutomatonType, len(m.types))
	copy(out, m.types)
	return out
}

// RegisterType adds or replaces a type in the registry. ID must be non-empty.
func (m *Manager) RegisterType(t AutomatonType) error {
	if t.ID == "" {
		return fmt.Errorf("type id required")
	}
	m.typesMu.Lock()
	defer m.typesMu.Unlock()
	for i, existing := range m.types {
		if existing.ID == t.ID {
			m.types[i] = t
			return nil
		}
	}
	m.types = append(m.types, t)
	return nil
}

func (m *Manager) SetPRDOwnerPeer(prdID, peer string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if peer == "" {
		return nil
	}
	m.store.WithLock(func() {
		prd.OwnerPeer = peer
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDType updates the Type field on a PRD (hot-path, no executor needed).
func (m *Manager) SetPRDType(prdID, typ string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.Type = typ
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDGuidedMode toggles Guided Mode on a PRD.
func (m *Manager) SetPRDGuidedMode(prdID string, guided bool) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.GuidedMode = guided
		// BL406 Phase 5 — B111's real fix. migrateGuidedMode applies this same
		// rule at store-load time; applying it live here too means toggling
		// the checkbox actually gates tasks immediately, not only after the
		// next daemon restart reloads the PRD from disk.
		if guided {
			if prd.GuidedModeSource == "" {
				prd.GuidedModeSource = GuidedModeOperator
			}
		} else {
			prd.GuidedModeSource = ""
		}
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDSkills replaces the skills list on a PRD.
func (m *Manager) SetPRDSkills(prdID string, skills []string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.Skills = skills
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDConcurrency (BL370) sets the per-PRD max_concurrent_tasks override.
// n <= 0 clears the override (falls back to global config).
func (m *Manager) SetPRDConcurrency(prdID string, n int) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if n < 0 {
		n = 0
	}
	m.store.WithLock(func() {
		prd.MaxConcurrentTasks = n
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDContinueOnStoryFailure sets the per-PRD override for whether the
// executor continues into later, independent stories after one story
// fails. nil would mean "inherit the daemon default" but a REST/MCP call
// always supplies an explicit true/false, so this always sets an override.
func (m *Manager) SetPRDContinueOnStoryFailure(prdID string, continueOnFailure bool) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.ContinueOnStoryFailure = &continueOnFailure
		prd.UpdatedAt = time.Now()
	})
	return prd, m.store.SavePRD(prd)
}

// SetPRDNotifyEvents sets the per-Automaton notify_events list — the
// lifecycle event kinds that produce notifications for this Automaton.
// A nil or empty list clears the field (inherit from the next tier:
// the assigned guardrail profile, then the global default set).
// An invalid entry returns ValidateNotifyEvents' error unchanged so
// callers can show the operator the valid kinds. A stored value that
// actually changed writes one autonomous_notify_events_changed audit
// entry (the single record for this setting); a no-change write writes
// none.
func (m *Manager) SetPRDNotifyEvents(prdID string, kinds []string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := ValidateNotifyEvents(kinds); err != nil {
		return nil, err
	}
	oldList := prd.NotifyEvents
	next := NormalizeNotifyEvents(kinds)
	changed := strings.Join(oldList, ",") != strings.Join(next, ",")
	m.store.WithLock(func() {
		prd.NotifyEvents = next
		prd.UpdatedAt = time.Now()
	})
	if err := m.store.SavePRD(prd); err != nil {
		return nil, err
	}
	if changed && m.auditFn != nil {
		sourceAfter := m.ResolveNotifyEvents(prd).Source
		m.auditFn(audit.ActionNotifyEventsChanged, map[string]any{
			"scope":        "automaton",
			"prd_id":       prd.ID,
			"old":          strings.Join(oldList, ","),
			"new":          strings.Join(next, ","),
			"source_after": sourceAfter,
		})
	}
	return prd, nil
}

// SetPRDGit (BL407 Phase 5) sets the per-PRD Git.AutoPR/BaseBranch
// overrides. Both fields are set unconditionally on every call (same
// shape as SetPRDGuardrails' multi-field replace) — a caller wanting
// to change only one of the two reads the current PRD first, same as
// every other multi-field setter in this file. Branch/URL/Provider/
// PRURL are read-only here: they're runtime state the executor and
// git-completion hooks own, not operator-settable config.
func (m *Manager) SetPRDGit(prdID string, autoPR bool, baseBranch string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	// The base reaches git argument positions, where a leading '-' is an option.
	if baseBranch != "" && !ValidBranchName(baseBranch) {
		return nil, fmt.Errorf("base branch %q is not a valid branch name", baseBranch)
	}
	m.store.WithLock(func() {
		prd.Git.AutoPR = autoPR
		prd.Git.BaseBranch = baseBranch
		prd.UpdatedAt = time.Now()
	})
	return prd, m.store.SavePRD(prd)
}

// effectivePushPolicy resolves the push-on-complete policy + remote that
// a PRD's push should use, with this precedence:
//
//  1. the PRD's own Git.PushOnComplete override (a non-empty value);
//  2. the daemon's live git.push_on_complete setting (SetGitPushSettings);
//  3. the default branch policy (git.PushBranch).
//
// The remote always comes from the daemon's git.push_remote (default
// "origin"). Any value that does not parse as a recognised policy
// (including the empty string when no daemon value is wired) falls back
// to git.PushBranch rather than guessing.
func (m *Manager) effectivePushPolicy(prd *PRD) (git.PushPolicy, string) {
	m.mu.Lock()
	fn := m.gitPushConfigFn
	m.mu.Unlock()
	var daemonPolicy, daemonRemote string
	if fn != nil {
		daemonPolicy, daemonRemote = fn()
	}
	policy := prd.Git.PushOnComplete
	if strings.TrimSpace(policy) == "" {
		policy = daemonPolicy
	}
	p, ok := git.ParsePolicy(policy)
	if !ok {
		p = git.PushBranch
	}
	remote := strings.TrimSpace(daemonRemote)
	if remote == "" {
		remote = "origin"
	}
	return p, remote
}

// SetPRDGitPush sets (or clears with "") the per-PRD push-on-complete
// override. The value must parse as a recognised policy (never, branch,
// default_branch); "" clears the override so the daemon setting applies.
// Persists the PRD and returns it.
func (m *Manager) SetPRDGitPush(prdID, policy string) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	want := strings.TrimSpace(policy)
	if want != "" {
		if _, ok := git.ParsePolicy(want); !ok {
			return nil, fmt.Errorf("invalid push-on-complete policy %q (allowed: never, branch, default_branch)", policy)
		}
	}
	m.store.WithLock(func() {
		prd.Git.PushOnComplete = want
		prd.UpdatedAt = time.Now()
	})
	return prd, m.store.SavePRD(prd)
}

// SetPRDPriority sets the PRD's capacity-queue priority. The value is
// recorded as explicitly set (PrioritySource "explicit"), so it outranks
// the priority_by_kind table even when n is 0. The Automaton's requests
// already waiting for a slot move to it.
func (m *Manager) SetPRDPriority(prdID string, n int, actor string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	var was int
	var title string
	m.store.WithLock(func() {
		was, title = prd.Priority, prd.Title
		prd.Priority = n
		prd.PrioritySource = PrioritySourceExplicit
		prd.PriorityFromIntake = false
		prd.UpdatedAt = time.Now()
	})
	if err := m.store.SavePRD(prd); err != nil {
		return err
	}
	m.store.recordPriorityChange(prdID, title, actor, was, n)
	m.setWaitingPriority(prdID, n)
	return nil
}

// setWaitingPriority moves the Automaton's work already waiting for a slot to
// priority n. Call it after the record is saved, holding neither m.mu nor the
// store lock: the ledger's dispatch pass takes m.mu.
func (m *Manager) setWaitingPriority(prdID string, n int) {
	if led := m.Capacity(); led != nil {
		led.SetPriority(prdID, n)
	}
}

// SetPriorityByKind replaces the kind→priority table used by
// ResolvePriority (runtime config entry; main.go's boot-time wiring
// starts from the effective autonomous.priority_by_kind table). A nil
// argument clears the table, after which every unresolved priority reads
// 0.
func (m *Manager) SetPriorityByKind(table map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.PriorityByKind = table
}

// PriorityByKind returns a copy of the current kind→priority table (a map
// value copy of the key/value pairs held in the config snapshot).
func (m *Manager) PriorityByKind() map[string]int {
	cfg := m.Config()
	out := make(map[string]int, len(cfg.PriorityByKind))
	for k, v := range cfg.PriorityByKind {
		out[k] = v
	}
	return out
}

// CountOpenPRDsWithPriority counts the PRDs that are both still open and
// special: capacity priority at or above minPriority. Open means not
// finished or closed: draft, planning, needs_review, revisions_asked,
// approved, running (and the legacy active alias), blocked, and paused all
// count; completed, rejected, cancelled, archived and failed do not. This is
// the special-item count of the auto-lanes rule
// (usage.calculator.auto_lanes): an open Automaton whose priority is at or
// above usage.calculator.auto_lanes_special_priority adds a lane of its own
// while the daemon weighs the advice, up to what the week average allows. Each PRD is read under the Manager
// mutex, exactly like the API's prdStatus, so Status and Priority are never
// read while a concurrent Run() is mid-mutation.
func (m *Manager) CountOpenPRDsWithPriority(minPriority int) int {
	if m.store == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, prd := range m.store.ListPRDs() {
		if prd == nil || prd.Priority < minPriority {
			continue
		}
		switch NormalizePRDStatus(prd.Status) {
		case PRDCompleted, PRDRejected, PRDCancelled, PRDArchived, PRDFailed:
			continue
		}
		n++
	}
	return n
}

// kindSetAttempts bounds how often SetPRDKind retries after another writer
// changed the record between its read of the revision and its commit.
const kindSetAttempts = 3

// SetPRDKind sets the explicit kind of an Automaton. An empty kind clears it,
// so the kind is derived again at read time. An unknown kind is refused. The
// change is committed only if the record kept the revision it was read at, and
// is logged on the decision timeline.
func (m *Manager) SetPRDKind(prdID, kind string) error {
	k, ok := NormalizePRDKind(kind)
	if !ok {
		return fmt.Errorf("unknown Automaton kind %q: use feature, bug, other or maintenance", strings.TrimSpace(kind))
	}
	for attempt := 0; attempt < kindSetAttempts; attempt++ {
		rev, found := m.store.PRDRev(prdID)
		if !found {
			return fmt.Errorf("prd %q not found", prdID)
		}
		err := m.store.CommitPRDIfRev(prdID, rev, func(p *PRD) bool {
			from := p.Kind
			if from == "" {
				from = "derived"
			}
			to := k
			if to == "" {
				to = "derived"
			}
			p.Kind = k
			p.Decisions = append(p.Decisions, Decision{
				At: time.Now(), Kind: "set_kind", Actor: "operator",
				Note: fmt.Sprintf("kind %s -> %s", from, to),
			})
			return true
		})
		if !errors.Is(err, ErrPRDStale) {
			if err == nil {
				// Without an explicit priority the kind decides it.
				if prd, ok := m.store.SnapshotPRD(prdID); ok {
					m.setWaitingPriority(prdID, m.capacityPriorityOf(prd))
				}
				// Engine tags (auto_tags.go): the kind label may have
				// moved, so the owning Automation's sync runs now; a
				// same-label change is a no-op there.
				if prd, ok := m.store.GetPRD(prdID); ok && m.automations != nil {
					if a := m.AutomationForPRD(prd); a != nil {
						if serr := m.syncAutoTags(a); serr != nil {
							return serr
						}
					}
				}
			}
			return err
		}
	}
	return ErrPRDStale
}

// commitPRDSetting applies one operator setting to an Automaton under the same
// revision check SetPRDKind uses: apply runs on the stored record and returns
// the decision to log. The commit is retried while another writer moves the
// revision, and ErrPRDStale is returned if every attempt loses the race.
func (m *Manager) commitPRDSetting(prdID string, apply func(p *PRD) Decision) error {
	for attempt := 0; attempt < kindSetAttempts; attempt++ {
		rev, found := m.store.PRDRev(prdID)
		if !found {
			return fmt.Errorf("prd %q not found", prdID)
		}
		err := m.store.CommitPRDIfRev(prdID, rev, func(p *PRD) bool {
			p.Decisions = append(p.Decisions, apply(p))
			return true
		})
		if !errors.Is(err, ErrPRDStale) {
			return err
		}
	}
	return ErrPRDStale
}

// SetPRDReleaseSize sets the explicit release size of an Automaton: patch,
// minor, major or none. An empty size clears it, so the size is resolved again
// from the Automation, the project and the built-in default. An unknown size is
// refused. The change is logged on the decision timeline.
func (m *Manager) SetPRDReleaseSize(prdID, size string) error {
	v, ok := NormalizeReleaseSize(size)
	if !ok {
		return fmt.Errorf("unknown release size %q: use patch, minor, major or none (empty clears)", strings.TrimSpace(size))
	}
	return m.commitPRDSetting(prdID, func(p *PRD) Decision {
		from, to := p.ReleaseSize, v
		if from == "" {
			from = "derived"
		}
		if to == "" {
			to = "derived"
		}
		p.ReleaseSize = v
		return Decision{
			At: time.Now(), Kind: "set_release_size", Actor: "operator",
			Note: fmt.Sprintf("release size %s -> %s", from, to),
		}
	})
}

// SetPRDBreakingChange sets or clears the breaking-change flag of an
// Automaton. A breaking change raises its release to the major approval mode,
// so the flag is always logged on the decision timeline.
func (m *Manager) SetPRDBreakingChange(prdID string, breaking bool) error {
	return m.commitPRDSetting(prdID, func(p *PRD) Decision {
		p.BreakingChange = breaking
		return Decision{
			At: time.Now(), Kind: "set_breaking_change", Actor: "operator",
			Note: fmt.Sprintf("breaking change %t -> %t", !breaking, breaking),
		}
	})
}

// SetPRDDirs sets the per-PRD read-only and writable directory scope. Nil
// leaves a list unchanged; an empty non-nil slice clears it.
func (m *Manager) SetPRDDirs(prdID string, readDirs, writeDirs []string) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if err := ValidateScopeDirs(readDirs); err != nil {
		return err
	}
	if err := ValidateScopeDirs(writeDirs); err != nil {
		return err
	}
	m.store.WithLock(func() {
		if readDirs != nil {
			prd.ReadDirs = cleanDirs(readDirs)
		}
		if writeDirs != nil {
			prd.WriteDirs = cleanDirs(writeDirs)
		}
	})
	scopeWarnings := m.planScopeWarnings(prd, prd.Story)
	m.store.WithLock(func() {
		prd.ScopeWarnings = scopeWarnings
		prd.UpdatedAt = time.Now()
	})
	return m.store.SavePRD(prd)
}

// SetPRDQualityGates (BL367) sets per-PRD quality gate config. scope
// ("" inherits, or a GateScope* value) is validated with
// pipeline.ParseGateScope; smokePackages are the per-Automaton smoke set
// (empty inherits the global value, then the built-in default).
func (m *Manager) SetPRDQualityGates(prdID string, enabled bool, testCommand string, timeout int, blockOnRegression bool, scope string, smokePackages []string) (*PRD, error) {
	if _, err := pipeline.ParseGateScope(scope); err != nil {
		return nil, err
	}
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	gates := &pipeline.QualityGateConfig{
		Enabled:           enabled,
		TestCommand:       testCommand,
		Timeout:           timeout,
		BlockOnRegression: blockOnRegression,
		Scope:             scope,
		SmokePackages:     smokePackages,
	}
	m.store.WithLock(func() { prd.QualityGates = gates })
	// Re-validate whenever the gate command changes: run it once as a
	// baseline in the PRD's project dir (skipped when the PRD has no dir)
	// and record the verdict. An invalid baseline is stored with its plain
	// reason and logs a warning; it never fails this call or blocks work.
	if status, reason := m.checkGateBaseline(prd.ProjectDir, *gates); status == "invalid" {
		m.store.WithLock(func() {
			prd.QualityGateStatus = "invalid"
			prd.QualityGateInvalidReason = reason
			prd.Decisions = trimDecisions(append(prd.Decisions, Decision{
				At:    time.Now(),
				Kind:  "quality_gate_invalid",
				Actor: "operator",
				Note:  reason,
			}))
		})
		log.Printf("[autonomous] prd=%s WARNING: quality-gate baseline invalid (%s) — gate will warn only, never block a task", prdID, reason)
	} else {
		// "valid" (or nothing to check / no dir): drop any stale verdict.
		m.store.WithLock(func() {
			prd.QualityGateStatus = ""
			prd.QualityGateInvalidReason = ""
		})
	}
	m.store.WithLock(func() { prd.UpdatedAt = time.Now() })
	return prd, m.store.SavePRD(prd)
}

// SetPRDGuardrails (BL303 S2 T06; BL418 adds perPRD) sets per-Automaton
// guardrail overrides. blockOnFileDrift is assigned as-is like the
// other overrides here (nil = inherit profile/global).
func (m *Manager) SetPRDGuardrails(prdID, profile string, perTask, perStory, perPRD []string, blockOnFileDrift *bool) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.GuardrailProfile = profile
		prd.PerTaskGuardrails = perTask
		prd.PerStoryGuardrails = perStory
		prd.PerPRDGuardrails = perPRD
		prd.BlockOnFileDrift = blockOnFileDrift
		prd.UpdatedAt = time.Now()
	})
	return prd, m.store.SavePRD(prd)
}

// CreateGuardrailProfile (BL303 S2 T05) creates a new guardrail profile.
// notifyEvents is validated (an invalid list returns the validation error
// and creates nothing) and normalized; a nil or empty list clears the
// field (inherit from the global default set).
func (m *Manager) CreateGuardrailProfile(name, description string, guardrails []string, blockOnFileDrift *bool, notifyEvents []string) (*GuardrailProfile, error) {
	if name == "" {
		return nil, fmt.Errorf("profile name is required")
	}
	if err := ValidateNotifyEvents(notifyEvents); err != nil {
		return nil, err
	}
	id, err := m.store.unusedID(newProfileID)
	if err != nil {
		return nil, fmt.Errorf("new guardrail profile id: %w", err)
	}
	p := &GuardrailProfile{
		ID:               id,
		Name:             name,
		Description:      description,
		Guardrails:       guardrails,
		BlockOnFileDrift: blockOnFileDrift,
		NotifyEvents:     NormalizeNotifyEvents(notifyEvents),
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}
	return p, m.store.SaveGuardrailProfile(p)
}

// UpdateGuardrailProfile (BL303 S2 T05) updates an existing profile.
// A nil blockOnFileDrift leaves the profile's current value unchanged.
// notifyEvents nil means "leave unchanged"; any non-nil slice (even
// empty) replaces the stored list, where empty clears it to inherit.
// An invalid list returns the validation error and changes nothing.
// A change to the stored list writes one autonomous_notify_events_changed
// audit entry with scope "profile"; a no-change write writes none.
func (m *Manager) UpdateGuardrailProfile(id, name, description string, guardrails []string, blockOnFileDrift *bool, notifyEvents []string) (*GuardrailProfile, error) {
	p, ok := m.store.GetGuardrailProfile(id)
	if !ok {
		return nil, fmt.Errorf("guardrail profile %q not found", id)
	}
	eventsChanged := false
	oldEvents := p.NotifyEvents
	newEvents := p.NotifyEvents
	if notifyEvents != nil {
		if err := ValidateNotifyEvents(notifyEvents); err != nil {
			return nil, err
		}
		newEvents = NormalizeNotifyEvents(notifyEvents)
		eventsChanged = strings.Join(oldEvents, ",") != strings.Join(newEvents, ",")
		p.NotifyEvents = newEvents
	}
	if name != "" {
		p.Name = name
	}
	p.Description = description
	p.Guardrails = guardrails
	if blockOnFileDrift != nil {
		p.BlockOnFileDrift = blockOnFileDrift
	}
	p.UpdatedAt = time.Now()
	if err := m.store.SaveGuardrailProfile(p); err != nil {
		return nil, err
	}
	if eventsChanged && m.auditFn != nil {
		m.auditFn(audit.ActionNotifyEventsChanged, map[string]any{
			"scope":      "profile",
			"profile_id": id,
			"old":        strings.Join(oldEvents, ","),
			"new":        strings.Join(newEvents, ","),
		})
	}
	return p, nil
}

// DeleteGuardrailProfile (BL303 S2 T05) removes a profile.
func (m *Manager) DeleteGuardrailProfile(id string) error {
	return m.store.DeleteGuardrailProfile(id)
}

// ListGuardrailProfiles (BL303 S2 T05) returns all profiles.
func (m *Manager) ListGuardrailProfiles() []*GuardrailProfile {
	return m.store.ListGuardrailProfiles()
}

// CreateRetryProfile (BL410 Phase 1) creates a new retry profile.
func (m *Manager) CreateRetryProfile(name, description string, budgets map[string]int, ceilingTotal, infraRetryEscalateAfter int, contentAutoFixEnabled, autoFixSkipApproval *bool) (*RetryProfile, error) {
	if name == "" {
		return nil, fmt.Errorf("profile name is required")
	}
	id, err := m.store.unusedID(newProfileID)
	if err != nil {
		return nil, fmt.Errorf("new retry profile id: %w", err)
	}
	p := &RetryProfile{
		ID:                      id,
		Name:                    name,
		Description:             description,
		Budgets:                 budgets,
		CeilingTotal:            ceilingTotal,
		InfraRetryEscalateAfter: infraRetryEscalateAfter,
		ContentAutoFixEnabled:   contentAutoFixEnabled,
		AutoFixSkipApproval:     autoFixSkipApproval,
		CreatedAt:               time.Now(),
		UpdatedAt:               time.Now(),
	}
	return p, m.store.SaveRetryProfile(p)
}

// UpdateRetryProfile (BL410 Phase 1) updates an existing retry profile.
func (m *Manager) UpdateRetryProfile(id, name, description string, budgets map[string]int, ceilingTotal, infraRetryEscalateAfter int, contentAutoFixEnabled, autoFixSkipApproval *bool) (*RetryProfile, error) {
	p, ok := m.store.GetRetryProfile(id)
	if !ok {
		return nil, fmt.Errorf("retry profile %q not found", id)
	}
	if name != "" {
		p.Name = name
	}
	p.Description = description
	p.Budgets = budgets
	p.CeilingTotal = ceilingTotal
	p.InfraRetryEscalateAfter = infraRetryEscalateAfter
	p.ContentAutoFixEnabled = contentAutoFixEnabled
	p.AutoFixSkipApproval = autoFixSkipApproval
	p.UpdatedAt = time.Now()
	return p, m.store.SaveRetryProfile(p)
}

// DeleteRetryProfile (BL410 Phase 1) removes a retry profile.
func (m *Manager) DeleteRetryProfile(id string) error {
	return m.store.DeleteRetryProfile(id)
}

// ListRetryProfiles (BL410 Phase 1) returns all retry profiles.
func (m *Manager) ListRetryProfiles() []*RetryProfile {
	return m.store.ListRetryProfiles()
}

// GetRetryProfile (BL410 Phase 1) returns one retry profile by id.
func (m *Manager) GetRetryProfile(id string) (*RetryProfile, bool) {
	return m.store.GetRetryProfile(id)
}

// SetPRDRetryPolicy (BL410 Phase 1) sets per-Automaton retry-policy
// overrides, mirroring SetPRDGuardrails' shape exactly.
func (m *Manager) SetPRDRetryPolicy(prdID, profile string, policy map[string]int, ceilingTotal int, contentAutoFixEnabled, autoFixSkipApproval *bool) (*PRD, error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	m.store.WithLock(func() {
		prd.RetryProfile = profile
		prd.RetryPolicy = policy
		prd.RetryCeilingTotal = ceilingTotal
		prd.ContentAutoFixEnabled = contentAutoFixEnabled
		prd.AutoFixSkipApproval = autoFixSkipApproval
		prd.UpdatedAt = time.Now()
	})
	return prd, m.store.SavePRD(prd)
}

// GetGuardrailProfile (BL303 S2 T05) returns one profile by ID.
func (m *Manager) GetGuardrailProfile(id string) (*GuardrailProfile, bool) {
	return m.store.GetGuardrailProfile(id)
}

// ListRepoCIWatchRecords returns deep copies of all repo CI watch
// records currently stored, newest FirstSeenAt first — the whole list
// for a repository with a clean head is empty.
func (m *Manager) ListRepoCIWatchRecords() []*RepoCIWatchRecord {
	if m.repoCIWatch == nil {
		return []*RepoCIWatchRecord{}
	}
	return m.repoCIWatch.List()
}

// SaveRepoCIWatchRecord persists rec under its composite key (insert or
// refresh), guarded by the store's mutex, and returns a deep copy of
// the stored record.
func (m *Manager) SaveRepoCIWatchRecord(rec *RepoCIWatchRecord) (*RepoCIWatchRecord, error) {
	if m.repoCIWatch == nil {
		return nil, errors.New("repo ci watch: no store available")
	}
	return m.repoCIWatch.Save(rec)
}

// AppendRepoCIWatchNote writes one annotation to the existing record
// under key (source names the writing step, text is the note body); it
// never creates one. The store's guard serializes the append with any
// concurrent save, so the append-only invariant holds.
func (m *Manager) AppendRepoCIWatchNote(key, source, text string) (*RepoCIWatchRecord, error) {
	if m.repoCIWatch == nil {
		return nil, errors.New("repo ci watch: no store available")
	}
	return m.repoCIWatch.AppendNote(key, source, text)
}

// ClearRepoCIWatchRecord removes the record under key — e.g. when a
// failing run goes green — and persists the change; a missing record
// is an error.
func (m *Manager) ClearRepoCIWatchRecord(key string) error {
	if m.repoCIWatch == nil {
		return errors.New("repo ci watch: no store available")
	}
	return m.repoCIWatch.Delete(key)
}

// repoCIWatchAncestor reports — through git merge-base --is-ancestor in
// repoDir — whether older is an ancestor of newer (equal commits count).
// A failed or absent git read reports "not an ancestor"; the superseded
// check is best-effort and never fails the pass. The seam (nil →
// defaultRepoCIAncestor) keeps tests off the real git binary.
func (m *Manager) repoCIWatchAncestor(ctx context.Context, repoDir, older, newer string) bool {
	m.mu.Lock()
	fn := m.repoCIAncestorFn
	m.mu.Unlock()
	if fn == nil {
		fn = defaultRepoCIAncestor
	}
	return fn(ctx, repoDir, older, newer)
}

// repoCIWatchCancel cancels one workflow run (gh run cancel) — a
// GitHub write. nil seam → defaultRepoCICancel.
func (m *Manager) repoCIWatchCancel(ctx context.Context, ownerRepo string, runID int64) error {
	m.mu.Lock()
	fn := m.repoCICancelFn
	m.mu.Unlock()
	if fn == nil {
		fn = defaultRepoCICancel
	}
	return fn(ctx, ownerRepo, runID)
}

// repoCIWatchRerun reruns one workflow run's failed jobs
// (gh run rerun --failed) — a GitHub write that reuses the ci-watch
// default. nil seam → defaultCIRerun.
func (m *Manager) repoCIWatchRerun(ctx context.Context, ownerRepo string, runID int64) error {
	m.mu.Lock()
	fn := m.repoCIRerunFn
	m.mu.Unlock()
	if fn == nil {
		fn = defaultCIRerun
	}
	return fn(ctx, ownerRepo, runID)
}

// repoCIWatchDelete removes one workflow run's record (gh run delete) —
// a GitHub write. nil seam → defaultRepoCIDelete.
func (m *Manager) repoCIWatchDelete(ctx context.Context, ownerRepo string, runID int64) error {
	m.mu.Lock()
	fn := m.repoCIDeleteFn
	m.mu.Unlock()
	if fn == nil {
		fn = defaultRepoCIDelete
	}
	return fn(ctx, ownerRepo, runID)
}

// securityFailureLog returns the failed jobs' log of one workflow run
// (gh run view <runID> --log-failed --repo <owner/repo>) — the
// best-available source the security failure pass assesses. nil seam
// → defaultSecurityFailureLog. A gh failure is an error that still
// carries whatever gh did print, so the caller can assess the partial
// log rather than giving up.
func (m *Manager) securityFailureLog(ctx context.Context, ownerRepo string, runID int64) (string, error) {
	m.mu.Lock()
	fn := m.securityFailureLogFn
	m.mu.Unlock()
	if fn == nil {
		fn = defaultSecurityFailureLog
	}
	return fn(ctx, ownerRepo, runID)
}

// RepoCIWatchInfraRetryLimit returns the Manager-configured infra retry
// budget (RetryPolicy["infra"]), the ceiling on automatic infra reruns
// shared per repository/ref/workflow; an unset entry reads 0 — no
// automatic reruns at all.
func (m *Manager) RepoCIWatchInfraRetryLimit() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.cfg.RetryPolicy["infra"]; ok {
		return v
	}
	return 0
}
