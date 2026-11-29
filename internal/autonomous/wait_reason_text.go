// Wait reasons that other code stores as plain text. Each writer builds its
// text from the constants here (or from the builder here), so that
// ClassifyWaitReason recognises it by construction.
package autonomous

import (
	"fmt"
	"strings"
	"time"
)

const (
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

// ResumeSlotWait reports whether reason is that of a parked task whose
// decision or condition has arrived and which now waits for a slot to go on.
// Such a reason keeps its park prefix, so ClassifyWaitReason still names the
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
		switch ClassifyWaitReason(tail) {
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
		t.Verification.Summary != noVerifierSummary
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
