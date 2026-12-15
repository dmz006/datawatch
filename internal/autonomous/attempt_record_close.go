package autonomous

import (
	"context"
	"slices"
)

// AttemptOutcomePassed is the Outcome of an attempt whose task completed.
const AttemptOutcomePassed = "passed"

// End reasons of attempts recorded without booking a failure against the task.
const (
	attemptEndCheckRefused  = "check_refused"
	attemptEndSetupFault    = "setup_fault"
	attemptEndTaskStopped   = "task_stopped"
	attemptEndTaskCancelled = "task_cancelled"
	attemptEndWorkerLost    = "worker_lost"
)

// Values of TaskAttempt.FailedCheck.
const (
	failedCheckVerifier           = "verifier"
	failedCheckVerificationScript = "verification_script"
	failedCheckGuardrailPrefix    = "guardrail:"
	failedCheckQualityGate        = "quality_gate"
	failedCheckProtectedPaths     = "protected_paths"
	failedCheckFileDrift          = "file_drift"
)

// attemptUnbooked reports a record that exists for measurement only: no counter
// moved when it was written, and no retry decision or retry text may read it.
func attemptUnbooked(endReason string) bool {
	switch endReason {
	case attemptEndCompleted, attemptEndCheckRefused, attemptEndSetupFault,
		attemptEndTaskStopped, attemptEndTaskCancelled, attemptEndWorkerLost:
		return true
	}
	return false
}

// bookedAttempts returns the task's records without the unbooked ones. Callers
// hold the store lock when t is shared.
func bookedAttempts(t *Task) []TaskAttempt {
	return slices.DeleteFunc(slices.Clone(t.Attempts), func(a TaskAttempt) bool {
		return attemptUnbooked(a.EndReason)
	})
}

func verdictFailedCheck(vr VerificationResult) string {
	switch {
	case vr.OK, vr.VerifierFault, vr.WorkerFault, vr.EndReason == attemptEndVerifierMaxRun:
		return ""
	case vr.Category == infraRetryFailureCategory, vr.Category == "setup", vr.Category == verdictCategoryInvalidResponse:
		return ""
	case vr.Check != "":
		return vr.Check
	}
	return failedCheckVerifier
}

// guardrailFailedCheck names the guardrail that refused this attempt: the first
// block that stands, or with fixing the last block that was given a fix attempt.
func (m *Manager) guardrailFailedCheck(t *Task, fixing bool) string {
	name := ""
	m.store.WithLock(func() {
		from, fixes := 0, map[string]string(nil)
		if pv := t.PostVerify; pv != nil {
			from, fixes = min(pv.VerdictsFrom, len(t.Verdicts)), pv.AutoFix
		}
		for _, v := range t.Verdicts[from:] {
			if _, given := fixes[v.Guardrail]; v.Outcome != "block" || given != fixing {
				continue
			}
			name = v.Guardrail
			if !fixing {
				break
			}
		}
	})
	return failedCheckGuardrailPrefix + name
}

// launchRecorded reports whether the launch of t on session sid already has its
// record. A daemon stop's record counts only with interrupted, because the same
// worker can still be picked up and finish. Callers hold the store lock.
func launchRecorded(t *Task, sid string, interrupted bool) bool {
	for _, a := range t.Attempts {
		switch {
		case a.SessionID != sid:
		case t.StartedAt != nil && a.EndedAt.Before(*t.StartedAt):
		case a.EndReason == attemptEndDaemonRestart && !interrupted:
		default:
			return true
		}
	}
	return false
}

func (m *Manager) launchNeedsRecord(t *Task, run attemptRun) (needs bool) {
	if run.SessionID == "" {
		return false
	}
	m.store.WithLock(func() {
		// An adopted session's record may have been written before the restart.
		needs = len(t.Attempts) == run.AttemptsBefore && !(run.Adopted && launchRecorded(t, run.SessionID, false))
	})
	return needs
}

func passedAttempt() attemptFailure {
	return attemptFailure{Outcome: AttemptOutcomePassed, EndReason: attemptEndCompleted}
}

// closeLaunch records a launch that executeOne is done with and that no other
// path recorded. cause is the error executeOne returns, if any.
func (m *Manager) closeLaunch(prd *PRD, t *Task, run attemptRun, cause error) {
	if !m.launchNeedsRecord(t, run) {
		return
	}
	cur, cancelled := t, false
	if latest, ok := m.store.GetPRD(prd.ID); ok && latest != nil {
		if lt, _ := findTaskInPRD(latest, t.ID); lt != nil {
			cur = lt
		}
		m.store.WithLock(func() { cancelled = latest.Status == PRDCancelled })
	}
	if !m.launchNeedsRecord(cur, run) {
		return
	}
	refused := run.Refused || run.FailedCheck != ""
	f := attemptFailure{Outcome: attemptOutcomeFailed, EndReason: attemptEndTaskStopped}
	parked := false
	m.store.WithLock(func() {
		switch {
		case cur.Status == TaskCompleted:
			f = passedAttempt()
			return
		case refused:
			f.EndReason, f.Check = attemptEndCheckRefused, run.FailedCheck
		case cancelled || cur.Status == TaskCancelled:
			f.Outcome, f.EndReason = attemptOutcomeCancelled, attemptEndTaskCancelled
		case cur.Status == TaskWaitingCapacity || cur.Status == TaskWaitingDecision:
			// The worker is parked, not finished.
			parked = true
			return
		case cur.Verification != nil && !cur.Verification.OK && cur.Verification.Category == "setup":
			f.EndReason = attemptEndSetupFault
		}
		f.Summary = cur.Error
		if f.Summary == "" && cause != nil {
			f.Summary = cause.Error()
		}
		f.EndDetail = f.Summary
	})
	if parked {
		return
	}
	m.recordFailedAttempt(context.Background(), prd, cur, run, f)
	if f.Outcome == AttemptOutcomePassed {
		if err := m.store.SaveTask(cur); err != nil {
			m.logAttemptSave(prd, cur, err)
		}
	}
}

// recordPassedLaunch adds the passed record to t in memory; the caller's save of
// the completed status persists both together.
func (m *Manager) recordPassedLaunch(prd *PRD, t *Task, run attemptRun) {
	if m.launchNeedsRecord(t, run) {
		m.recordFailedAttempt(context.Background(), prd, t, run, passedAttempt())
	}
}

// recordBootLaunchEnd records the launch behind t's session when a restart, not
// executeOne, ends it. It must run before the session id is cleared.
func (m *Manager) recordBootLaunchEnd(t *Task, f attemptFailure) {
	prd, ok := m.store.GetPRD(t.PRDID)
	if !ok || prd == nil {
		return
	}
	var run attemptRun
	skip := false
	m.store.WithLock(func() {
		run = attemptRun{SessionID: t.SessionID, Adopted: true, RefsBefore: len(t.AttemptRefs)}
		skip = t.SessionID == "" || t.StartedAt == nil || t.SpawnPRD ||
			launchRecorded(t, t.SessionID, f.Outcome != AttemptOutcomePassed)
	})
	if !skip {
		m.recordFailedAttempt(context.Background(), prd, t, run, f)
	}
}

// recordLostLaunch records a launch whose worker a restart found gone: by its
// stored failing verdict when it has one, else as a lost worker.
func (m *Manager) recordLostLaunch(t *Task) {
	f := attemptFailure{Outcome: attemptOutcomeCancelled, EndReason: attemptEndWorkerLost,
		Summary: "the worker was gone after a daemon restart"}
	m.store.WithLock(func() {
		if v := t.Verification; v != nil && verdictFailedCheck(*v) != "" {
			f = refusedByVerdict(*v)
		}
	})
	f.EndDetail = f.Summary
	m.recordBootLaunchEnd(t, f)
}

func refusedByVerdict(vr VerificationResult) attemptFailure {
	return attemptFailure{Outcome: attemptOutcomeFailed, EndReason: attemptEndCheckRefused,
		Check: verdictFailedCheck(vr), Summary: vr.Summary, Verification: vr}
}
