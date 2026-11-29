// Wait reasons that other code stores as plain text, and the status model's
// reader of them. Each writer builds its text from the constants here (or from
// the builder here), so that StatusWaitCause recognises it by construction.
//
// ClassifyWaitReason (wait_reason.go) gives the cause values the API, the web
// chips and the audit log use. The causes declared here are not among them.
package autonomous

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/pause"
)

const (
	manyNodesPrefix            = "waiting for nodes "
	noEligibleNodePrefix       = "no eligible node among "
	slotReservedInfix          = ": last slot held for queued worker(s) "
	automationBudgetWaitPrefix = "automation budget reached ("
	noNodeWaitPrefix           = "waiting for a compute node: "
	attemptBackoffWaitPrefix   = "attempt back-off: "
	infraRetryWaitPrefix       = "infrastructure retry "
	mergeHoldNotePrefix        = "waiting for the merge of task "
	claudeRetryHoldPrefix      = "Task "
	claudeRetryHoldInfix       = " Claude retries and no other backend is available"

	// PlacementApprovalWaitReason is the wait reason of a task whose model
	// load waits for the operator's answer.
	PlacementApprovalWaitReason = "model placement awaiting approval"

	// BackoffGateWaitPrefix, SharedNodeGateWaitPrefix and the two GPU parts
	// start what the daemon's capacity gates report; the ledger puts
	// "pool <p> backpressure: " before it.
	BackoffGateWaitPrefix    = "backoff: "
	SharedNodeGateWaitPrefix = "shared node: "
	GPUGateWaitPrefix        = "GPU "
	GPUGateWaitInfix         = "% busy (limit "

	// noVerifierSummary is the summary of the passing record the executor
	// writes when no verifier is configured: nothing was checked.
	noVerifierSummary = "no verifier configured"

	// ExemptNoChangeSummaryPrefix starts the summary of the passing record of
	// a task that changed nothing by design: no script ran and no checker
	// was asked.
	ExemptNoChangeSummaryPrefix = "verifier: task changed nothing by design"
)

// Causes of waiting_capacity waits that only the status model tells apart.
const (
	// WaitCauseNoCandidateNode is the multi-node wait in which no candidate
	// node can take the work now, for mixed or unnamed reasons.
	WaitCauseNoCandidateNode WaitCause = "no_candidate_node"
	// WaitCauseOperatorPause is a new worker or planner waiting out an
	// operator pause.
	WaitCauseOperatorPause     WaitCause = "operator_pause"
	WaitCauseAutomationBudget  WaitCause = "automation_budget"
	WaitCausePlacementApproval WaitCause = "placement_approval"
	WaitCauseNoNodeLeased      WaitCause = "no_node_leased"
	// WaitCauseModelLoad is a model being pulled or loaded on a node.
	WaitCauseModelLoad       WaitCause = "model_load"
	WaitCauseSlotReserved    WaitCause = "slot_reserved"
	WaitCauseAdoptionPending WaitCause = "adoption_pending"
	WaitCauseGPUBusy         WaitCause = "gpu_busy"
	WaitCauseSharedNode      WaitCause = "shared_node"
	// The three spawn refusals the executor waits out.
	WaitCauseSessionCap     WaitCause = "session_cap"
	WaitCauseWorkspaceLock  WaitCause = "workspace_lock"
	WaitCauseDaemonDraining WaitCause = "daemon_draining"
)

// Causes of stored wait texts that are not tied to waiting_capacity: the
// writer leaves the task's status alone, or the status is another one.
const (
	// WaitCauseAttemptBackoff and WaitCauseInfraRetry: the task keeps its
	// status, so a reader takes the wait from the reason, not the status.
	WaitCauseAttemptBackoff WaitCause = "attempt_backoff"
	WaitCauseInfraRetry     WaitCause = "infra_retry"
	// WaitCauseClaudeRetryLimit is the waiting_decision hold of a task that
	// used its Claude retries.
	WaitCauseClaudeRetryLimit WaitCause = "claude_retry_limit"
	// WaitCauseTaskMerge is a not-started task held until another task's
	// branch is merged (software path).
	WaitCauseTaskMerge WaitCause = "task_merge"
)

// StatusWaitCause is the status model's reader of a wait reason, stored or
// live: the cause its table is looked up by, or "" when the reason is not a
// known one. It tells apart waits for which ClassifyWaitReason has no cause or
// a coarser one, and reads the stored form with its requested-pool note.
func StatusWaitCause(reason string) WaitCause {
	r := strings.TrimSpace(reason)
	// Before the note is dropped: the question quotes a task title, which may
	// hold any words.
	if isClaudeRetryHoldReason(r) {
		return WaitCauseClaudeRetryLimit
	}
	r = stripRequestedPool(r)
	// The operator's own words follow this prefix, so it is asked first.
	if strings.HasPrefix(r, pause.MessagePrefix) {
		return WaitCauseOperatorPause
	}
	shared := ClassifyWaitReason(r)
	switch shared {
	case WaitCauseAwaitExternal, WaitCauseAwaitDecision, WaitCauseTreeLock, WaitCauseBudget,
		WaitCauseGlobalCooldown, WaitCauseNodeDrainedOrDenied:
		return shared
	}
	switch {
	case strings.HasPrefix(r, automationBudgetWaitPrefix):
		return WaitCauseAutomationBudget
	case r == PlacementApprovalWaitReason:
		return WaitCausePlacementApproval
	case strings.HasPrefix(r, noNodeWaitPrefix):
		return WaitCauseNoNodeLeased
	case strings.HasPrefix(r, attemptBackoffWaitPrefix):
		return WaitCauseAttemptBackoff
	case strings.HasPrefix(r, infraRetryWaitPrefix):
		return WaitCauseInfraRetry
	case isMergeHoldNote(r):
		return WaitCauseTaskMerge
	case r == capacity.AdoptionPendingReason:
		return WaitCauseAdoptionPending
	case strings.HasPrefix(r, manyNodesPrefix), strings.HasPrefix(r, noEligibleNodePrefix):
		return WaitCauseNoCandidateNode
	case strings.HasPrefix(r, nodeBusyPrefix):
		return oneNodeWaitCause(r)
	case strings.HasPrefix(r, BackoffGateWaitPrefix):
		return WaitCauseBackoff
	case strings.HasPrefix(r, SharedNodeGateWaitPrefix):
		return WaitCauseSharedNode
	case strings.HasPrefix(r, GPUGateWaitPrefix) && strings.Contains(r, GPUGateWaitInfix):
		return WaitCauseGPUBusy
	case isModelLoadReason(r):
		return WaitCauseModelLoad
	case strings.HasPrefix(r, poolPrefix):
		if _, why, found := strings.Cut(r, backpressureInfix); found {
			return StatusWaitCause(why)
		}
		if strings.Contains(r, slotReservedInfix) {
			return WaitCauseSlotReserved
		}
		return shared
	}
	if shared != "" {
		return shared
	}
	return spawnRefusalWaitCause(r)
}

// isClaudeRetryHoldReason reports whether r is a ClaudeRetryHoldQuestion.
func isClaudeRetryHoldReason(r string) bool {
	return strings.HasPrefix(r, claudeRetryHoldPrefix) && strings.Contains(r, claudeRetryHoldInfix)
}

// oneNodeWaitCause tells a full node from one that takes no work: the ledger
// words both "waiting for node <n>: ...". Only slots in use or held for a
// queued worker are a busy node; anything else is what the node gate said
// (drained, unhealthy, denied).
func oneNodeWaitCause(r string) WaitCause {
	_, why, found := strings.Cut(r, ": ")
	if !found || strings.Contains(why, " in use") || strings.HasPrefix(why, "last slot held") ||
		strings.HasPrefix(why, "last verifier slot held") {
		return WaitCauseNodeBusy
	}
	return WaitCauseNodeDrainedOrDenied
}

// isModelLoadReason reports whether r is a progress text of the node model
// loader (inference.ModelLoader).
func isModelLoadReason(r string) bool {
	return strings.HasPrefix(r, "pulling ") && strings.Contains(r, " onto node ") ||
		(strings.HasPrefix(r, "pull of ") || strings.HasPrefix(r, "loading ")) && strings.Contains(r, " on node ")
}

// spawnRefusalWaitCause classifies the text of a spawn error the executor
// waits out, by the same tests that make it wait.
func spawnRefusalWaitCause(r string) WaitCause {
	err := errors.New(r)
	switch {
	case IsCapacityError(err):
		return WaitCauseSessionCap
	case IsWorkspaceLockError(err):
		return WaitCauseWorkspaceLock
	case IsLaunchRefusedDraining(err), strings.Contains(r, ErrLaunchRefusedDraining.Error()):
		return WaitCauseDaemonDraining
	}
	return ""
}

// ResumeSlotWait reports whether reason is that of a parked task whose
// decision or condition has arrived and which now waits for a slot to go on.
// Such a reason keeps its park prefix, so StatusWaitCause still names the
// park; a reader asks this first.
func ResumeSlotWait(reason string) bool {
	r := stripRequestedPool(strings.TrimSpace(reason))
	if !IsAwaitDecisionWaitReason(r) && !IsAwaitExternalWaitReason(r) {
		return false
	}
	// The condition and a back-off note may hold the separator too, so every
	// tail is looked at.
	const sep = " \u2014 "
	for {
		_, tail, found := strings.Cut(r, sep)
		if !found {
			return false
		}
		switch StatusWaitCause(tail) {
		case "", WaitCauseAwaitDecision, WaitCauseAwaitExternal:
			r = tail
		default:
			return true
		}
	}
}

// CheckPassed reports whether a check ran on t's work and passed. A completed
// task without one must not read verified.
func CheckPassed(t *Task) bool {
	// A child roll-up writes a passing record with no check of its own.
	return t != nil && t.ChildPRDID == "" && t.Verification != nil && t.Verification.OK &&
		t.Verification.Summary != noVerifierSummary &&
		!strings.HasPrefix(t.Verification.Summary, ExemptNoChangeSummaryPrefix)
}

// attemptBackoffWaitReason is stored while a task waits out the back-off its
// last attempt left. The task keeps its status.
func attemptBackoffWaitReason(attempt int, at time.Time) string {
	return fmt.Sprintf(attemptBackoffWaitPrefix+"attempt %d starts at %s", attempt, at.Format("15:04:05"))
}

// infraRetryWaitReason is stored while a task waits for the retry after an
// infrastructure failure. The task keeps its status.
func infraRetryWaitReason(plan infraRetryPlan, at time.Time) string {
	return fmt.Sprintf(infraRetryWaitPrefix+"%d of %d at %s (%s)",
		plan.Number, plan.MaxTries, at.Format("15:04:05"), plan.Class)
}
