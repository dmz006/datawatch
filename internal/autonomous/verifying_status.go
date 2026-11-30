package autonomous

// ResolveVerifyingTask decides the status a task in the verifying state
// should resolve to once its verifier session is no longer (or never was)
// owning it. It is pure: no I/O, no manager access, no side effects.
//
// It returns:
//   - TaskVerifying when the task has a session ID and alive reports that
//     session is still live: a live verifier session still owns the task.
//   - TaskCompleted when the task carries a recorded verification verdict
//     with OK == true: the recorded ok verdict is applied.
//   - TaskPending in every remaining case — a dead or absent session with
//     a recorded failed verdict (OK == false), no recorded verification at
//     all, or a nil alive function: the normal retry path.
func ResolveVerifyingTask(alive func(sessionID string) bool, t *Task) TaskStatus {
	if alive != nil && t.SessionID != "" && alive(t.SessionID) {
		return TaskVerifying
	}
	if t.Verification != nil && t.Verification.OK {
		return TaskCompleted
	}
	return TaskPending
}

// VerifyingResume is the boot-time decision for a task found in the
// verifying state.
type VerifyingResume int

const (
	// VerifyingResumeReset: the worker did not finish (or its verdict failed);
	// the task is reset to pending.
	VerifyingResumeReset VerifyingResume = iota
	// VerifyingResumeKeepLive: a live session still owns the task.
	VerifyingResumeKeepLive
	// VerifyingResumeReverify: the worker finished and no verdict is recorded;
	// keep the task verifying and run the verification once.
	VerifyingResumeReverify
	// VerifyingResumeComplete: a recorded ok verdict stands.
	VerifyingResumeComplete
	// VerifyingResumeStartFailed: the live session is a bare shell whose agent
	// never started. The worker never finished, so the session is a boot-time
	// launch failure, not work: it is ended and the task is requeued.
	VerifyingResumeStartFailed
	// VerifyingResumeReattach: a live verifier session (adopted via t.
	// VerifierSessionID) is still judging the task. Attach a new waiter to
	// that session and its result file; do not spawn a second verifier, do
	// not reset the worker, do not count a retry.
	VerifyingResumeReattach
	// VerifyingResumeConsume: no live verifier, but the task's verifier
	// result file exists and parses: consume that verdict as the outcome —
	// a pass completes the task, a fail is recorded and the task is
	// requeued for the normal retry path. No new verification is spawned and
	// the worker is not re-run.
	VerifyingResumeConsume
	// VerifyingResumeFinishChecks: the verdict is saved but the checks that
	// follow it have not finished. The task stays verifying; executeOne runs
	// those checks on the saved verdict, with no worker or verifier run.
	VerifyingResumeFinishChecks
)

// taskHasWorkerResult reports whether the task carries a recorded worker
// result: the deterministic commit recorded when the worker finished.
func taskHasWorkerResult(t *Task) bool {
	return t != nil && len(t.AttemptCommitSHAs) > 0
}

// verifyingSessionNeverStarted reports whether a verifying task's live session
// is a worker whose agent never started. Only a task with no recorded worker
// result and no verdict qualifies: a finished worker's session, or a verifier
// that owns a task with a recorded result, is never classed as a start failure.
// Pure: it reads only through the supplied hooks.
func verifyingSessionNeverStarted(alive, agentStarted func(sessionID string) bool, t *Task) bool {
	if alive == nil || agentStarted == nil || t.SessionID == "" {
		return false
	}
	if t.Verification != nil || taskHasWorkerResult(t) {
		return false
	}
	return alive(t.SessionID) && !agentStarted(t.SessionID)
}

// ResolveVerifyingResume decides what boot-resume does with a verifying task.
// It is pure: no I/O, no manager access. A live bare-shell worker that never
// started its agent, and whose output does not show finished work, is a start
// failure; a live session is kept; a recorded
// ok verdict completes; a live adopted verifier session is re-attached to
// (waiter attached, no verifier spawn, no retry counted); a parseable
// verdict result file is consumed as the outcome (pass completes, fail is
// recorded and requeued); a finished worker (completion marker in the
// recorded output, or a recorded worker result) with no verdict re-verifies
// only — starting the verification once instead of re-running the worker;
// anything else, including an empty session without a worker result and a
// recorded failed verdict, resets. A nil agentStarted skips the start check
// and a nil verdictFile means "no persisted verdict to consume".
func ResolveVerifyingResume(alive, agentStarted func(sessionID string) bool, output func(sessionID string) (string, bool), verdictFile func() (*VerificationResult, bool), t *Task) VerifyingResume {
	// The completion line is read first: a worker that finished while the daemon
	// was down may leave a live shell with no agent in it.
	if !finishedInShell(output, t.SessionID) && verifyingSessionNeverStarted(alive, agentStarted, t) {
		return VerifyingResumeStartFailed
	}
	// An attempt already booked as failed is replaced, never completed from
	// its verdict; a verdict whose checks are still owed does not complete the
	// task either.
	if attemptRejected(t) {
		return VerifyingResumeReset
	}
	if t.PostVerify != nil && t.Verification != nil {
		return VerifyingResumeFinishChecks
	}
	switch ResolveVerifyingTask(alive, t) {
	case TaskVerifying:
		return VerifyingResumeKeepLive
	case TaskCompleted:
		return VerifyingResumeComplete
	}
	if t.Verification != nil {
		return VerifyingResumeReset // recorded failed verdict: normal retry
	}
	// A live adopted verifier session owns the task's verification: keep the
	// task with it and attach a waiter instead of spawning a second verifier
	// or resetting the worker around it.
	if t.VerifierSessionID != "" && alive != nil && alive(t.VerifierSessionID) {
		return VerifyingResumeReattach
	}
	// No live verifier, but the verdict reached the result file before the
	// restart: consume it as the outcome.
	if verdictFile != nil {
		if v, ok := verdictFile(); ok && v != nil {
			return VerifyingResumeConsume
		}
	}
	if taskHasWorkerResult(t) || t.VerifierFaultRetries > 0 {
		return VerifyingResumeReverify
	}
	if t.SessionID != "" && output != nil {
		if out, ok := output(t.SessionID); ok && outputHasCompletionMarker(out) {
			return VerifyingResumeReverify
		}
	}
	return VerifyingResumeReset
}
