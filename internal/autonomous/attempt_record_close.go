package autonomous

import (
	"cmp"
	"context"
	"slices"
)

const AttemptOutcomePassed = "passed"

const (
	attemptEndCheckRefused  = "check_refused"
	attemptEndSetupFault    = "setup_fault"
	attemptEndTaskStopped   = "task_stopped"
	attemptEndTaskCancelled = "task_cancelled"
	attemptEndWorkerLost    = "worker_lost"
)

const (
	failedCheckVerifier           = "verifier"
	failedCheckVerificationScript = "verification_script"
	failedCheckGuardrailPrefix    = "guardrail:"
	failedCheckQualityGate        = "quality_gate"
	failedCheckProtectedPaths     = "protected_paths"
	failedCheckFileDrift          = "file_drift"
)

// Unbooked records exist for measurement only, so no retry decision or retry text
// may read them: recording an attempt must not change what the daemon does next.
func attemptUnbooked(endReason string) bool {
	switch endReason {
	case attemptEndCompleted, attemptEndCheckRefused, attemptEndSetupFault,
		attemptEndTaskStopped, attemptEndTaskCancelled, attemptEndWorkerLost:
		return true
	}
	return false
}

// Callers hold the store lock when t is shared.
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

// Only verdicts from VerdictsFrom on are read: earlier ones judged earlier attempts.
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

// Callers hold the store lock.
func sameLaunch(t *Task, a TaskAttempt, sid string) bool {
	return a.SessionID == sid && (t.StartedAt == nil || !a.EndedAt.Before(*t.StartedAt))
}

// A daemon stop's record does not count: the same worker can still be picked up
// and finish. Callers hold the store lock.
func launchRecorded(t *Task, sid string) bool {
	return slices.ContainsFunc(t.Attempts, func(a TaskAttempt) bool {
		return sameLaunch(t, a, sid) && a.EndReason != attemptEndDaemonRestart
	})
}

// Callers hold the store lock.
func interruptedRecord(t *Task, sid string) int {
	return slices.IndexFunc(t.Attempts, func(a TaskAttempt) bool {
		return sameLaunch(t, a, sid) && a.EndReason == attemptEndDaemonRestart
	})
}

// Only the process that launched the worker knew these facts, so the end written
// by the one that adopted it must not blank them.
func finishInterrupted(old, end TaskAttempt) TaskAttempt {
	end.Number = old.Number
	end.Backend, end.Model, end.Effort = old.Backend, old.Model, old.Effort
	end.Escalated, end.BackendReason = old.Escalated, old.BackendReason
	end.Resumed, end.ResumeReason = old.Resumed, old.ResumeReason
	end.WorkerProfile, end.WorkerRole = old.WorkerProfile, old.WorkerRole
	end.ProfileFallbackReason = old.ProfileFallbackReason
	end.StartupTokens, end.StartupTokenSource = old.StartupTokens, old.StartupTokenSource
	end.TmuxSession = cmp.Or(end.TmuxSession, old.TmuxSession)
	end.QueueWaitSeconds = cmp.Or(end.QueueWaitSeconds, old.QueueWaitSeconds)
	end.VerifySeconds = cmp.Or(end.VerifySeconds, old.VerifySeconds)
	if end.SnapshotRef == "" {
		end.SnapshotRef, end.ChangedFiles = old.SnapshotRef, old.ChangedFiles
	}
	end.RunnerExitStatus = cmp.Or(end.RunnerExitStatus, old.RunnerExitStatus)
	if end.RunnerLastOutput == nil && end.RunnerProcesses == nil {
		end.RunnerLastOutput, end.RunnerProcesses = old.RunnerLastOutput, old.RunnerProcesses
	}
	if !end.MemoryKilled {
		end.MemoryKilled, end.KilledProcess = old.MemoryKilled, old.KilledProcess
		end.PeakMemoryMB, end.CeilingMB = old.PeakMemoryMB, old.CeilingMB
	}
	return end
}

func (m *Manager) launchNeedsRecord(t *Task, run attemptRun) (needs bool) {
	if run.SessionID == "" {
		return false
	}
	m.store.WithLock(func() {
		// An adopted session's record may have been written before the restart.
		needs = len(t.Attempts) == run.AttemptsBefore && !(run.Adopted && launchRecorded(t, run.SessionID))
	})
	return needs
}

func passedAttempt() attemptFailure {
	return attemptFailure{Outcome: AttemptOutcomePassed, EndReason: attemptEndCompleted}
}

// Deferred, so an exit path added later still leaves a record of its launch.
func (m *Manager) closeLaunch(prd *PRD, t *Task, run attemptRun, cause error) {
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

// Not saved here: the record and the completed status must persist in one write.
func (m *Manager) recordPassedLaunch(prd *PRD, t *Task, run attemptRun) {
	if m.launchNeedsRecord(t, run) {
		m.recordFailedAttempt(context.Background(), prd, t, run, passedAttempt())
	}
}

// Must run before the caller clears t.SessionID, which identifies the launch.
func (m *Manager) recordBootLaunchEnd(t *Task, f attemptFailure) {
	prd, ok := m.store.GetPRD(t.PRDID)
	if !ok || prd == nil {
		return
	}
	var run attemptRun
	skip := false
	m.store.WithLock(func() {
		run = attemptRun{SessionID: t.SessionID, Adopted: true, RefsBefore: len(t.AttemptRefs)}
		skip = t.SessionID == "" || t.StartedAt == nil || t.SpawnPRD || launchRecorded(t, t.SessionID)
	})
	if !skip {
		m.recordFailedAttempt(context.Background(), prd, t, run, f)
	}
}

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
