// Failure escalation — attempt records.
//
// Every failed attempt of a task is written to Task.Attempts, so the next
// attempt's prompt and the operator's review can read what went wrong. The
// retry loop in executeOne calls recordFailedAttempt from each branch that
// leads to another attempt or to exhaustion. Records are cumulative: Number
// keeps counting up across operator actions and nothing is ever removed.
// The policy model these records belong to lives in failure_escalation.go.
package autonomous

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// maxAttemptChangedFiles caps how many changed-file paths one attempt keeps.
const maxAttemptChangedFiles = 50

// Outcomes written to TaskAttempt.Outcome by the retry loop.
const (
	attemptOutcomeFailed  = "failed"
	attemptOutcomeStalled = "stalled"
	// attemptOutcomeCancelled is an attempt cut short by an operator
	// cancellation or a daemon restart.
	attemptOutcomeCancelled = "cancelled"
)

// End reasons written to TaskAttempt.EndReason. The retry loop names the
// reason at each place it closes an attempt; recordFailedAttempt derives one
// from the outcome and category when a caller leaves it empty.
const (
	attemptEndCompleted           = "completed"
	attemptEndVerifierFailed      = "verifier_failed"
	attemptEndStalled             = "stalled"
	attemptEndSessionDied         = "session_died"
	attemptEndDaemonRestart       = "daemon_restart"
	attemptEndLaunchRefused       = "launch_refused"
	attemptEndAdoptedThenFailed   = "adopted_then_failed"
	attemptEndCancelledByOperator = "cancelled_by_operator"
	// attemptEndExecutorError is a failure that no verifier, stall or session
	// fault explains (a plain executor error).
	attemptEndExecutorError = "executor_error"
)

// attemptRun is what the retry loop knows about the attempt it is running:
// the worker it was spawned on, when it started, and how many snapshot refs
// the task held before it began. The refs count lets the record find the
// snapshot this attempt added, if any.
type attemptRun struct {
	Backend    string
	Model      string
	Effort     Effort
	StartedAt  time.Time
	RefsBefore int
	// Escalated is true when an escalation step chose this attempt's worker.
	Escalated bool
	// BackendReason is the describeAttemptBackendReason text for the worker.
	BackendReason string
	// SessionID and TmuxSession name the session the attempt used, when the
	// caller knows them. Both stay empty when no session started.
	SessionID   string
	TmuxSession string
	// Adopted is true when the attempt ran on a session adopted after a
	// restart rather than one this attempt spawned.
	Adopted bool
	// AttemptsBefore is len(t.Attempts) when the attempt began; the executor's
	// exit hook uses it to tell whether the attempt was already recorded.
	AttemptsBefore int
	// Resumed is true when the attempt continued the previous session with the
	// failure summary instead of starting a fresh one (see tryRetryResume).
	Resumed bool
	// ResumeReason is the retry-resume decision's reason for this attempt: the
	// outcome of decideRetryResume, or the fallback reason when a decision to
	// resume could not be carried out. Empty when no retry decision was made.
	ResumeReason string
	// WorkerProfile names the worker profile the launch applied; empty when
	// the attempt ran with no profile.
	WorkerProfile string
	// WorkerRole names the role of the attempt's worker session.
	WorkerRole string
	// LaunchContext is the starting context generated for the worker at
	// launch, when one was generated; empty for a launch without a
	// starting context. The attempt record estimates its token size from it
	// and records the estimated source.
	LaunchContext string
	// ProfileFallbackReason is the apply error text when the worker profile
	// could not be applied and the worker started with no profile. Set by
	// noteProfileFallback, which also clears WorkerProfile and LaunchContext.
	ProfileFallbackReason string
	// Refused without a FailedCheck is a check that has no value in the failed_check list.
	Refused     bool
	FailedCheck string
}

// noteProfileFallback records that the worker profile for this attempt could
// not be applied and the worker started with no profile. The attempt then
// carries no profile name and no starting context, as a launch with nothing
// configured would, and the reason is kept on the attempt record.
func (m *Manager) noteProfileFallback(run *attemptRun, reason string) {
	run.ProfileFallbackReason = reason
	run.WorkerProfile = ""
	run.LaunchContext = ""
}

// attemptFailure is how an attempt ended when it did not succeed.
type attemptFailure struct {
	// Outcome is attemptOutcomeFailed or attemptOutcomeStalled.
	Outcome string
	// Category is the failure category: the verifier's category, or the
	// executor's lastFailureCategory when the failure came from elsewhere.
	Category string
	// Summary is the failure text: the verifier summary, or the error or
	// hint that ended the attempt.
	Summary string
	// Verification is the verifier's result. Zero when the attempt ended
	// before verification ran (a stall, a start failure).
	Verification VerificationResult
	// Requeue is true when the same attempt runs again (a session-start
	// retry). Such a failure is recorded but does not count toward the
	// failure escalation policy's max_failures.
	Requeue bool
	// EndReason is the machine value for why the attempt ended (an
	// attemptEnd* constant) and EndDetail its free text. EndReason empty
	// means "derive it from Outcome and Category".
	EndReason string
	EndDetail string
	// Check is the TaskAttempt.FailedCheck value of the record.
	Check string
	// NoRetryReason is set on the failed attempt recorded for a no-retry
	// hold: the operator-readable reason the task is sent to review without
	// another attempt. Empty for an ordinary failed attempt.
	NoRetryReason string
}

// deriveAttemptEndReason picks an end reason for a failure whose caller did
// not name one.
func deriveAttemptEndReason(f attemptFailure, adopted bool) string {
	switch {
	case f.Verification.EndReason == attemptEndVerifierMaxRun:
		// A run-cap end keeps its own name on an adopted session too.
		return attemptEndVerifierMaxRun
	case f.EndReason != "":
		// A failure on an adopted session is labelled as such; the reasons that
		// say the attempt was cut short or never started keep their own name.
		if adopted && (f.EndReason == attemptEndVerifierFailed || f.EndReason == attemptEndStalled ||
			f.EndReason == attemptEndSessionDied || f.EndReason == attemptEndExecutorError) {
			return attemptEndAdoptedThenFailed
		}
		return f.EndReason
	case adopted:
		return attemptEndAdoptedThenFailed
	case f.Outcome == attemptOutcomeStalled:
		return attemptEndStalled
	case f.Outcome == attemptOutcomeCancelled:
		return attemptEndCancelledByOperator
	case f.Category == "infra":
		return attemptEndSessionDied
	case f.Verification.Summary != "" || len(f.Verification.Issues) > 0:
		return attemptEndVerifierFailed
	}
	return attemptEndExecutorError
}

// attemptNow returns the time an attempt starts or ends at: the injected
// attempt clock when one is set, else the wall clock.
func (m *Manager) attemptNow() time.Time {
	if m.attemptClock != nil {
		return m.attemptClock()
	}
	return time.Now()
}

// attemptTiming is the measured time of a task's current attempt.
type attemptTiming struct {
	queueWait   time.Duration
	verifyStart time.Time
	verify      time.Duration
}

// attemptTimes holds the attemptTiming of each task being executed. The zero
// value is ready to use. Nothing in it is persisted: an attempt cut short by a
// restart records no times.
type attemptTimes struct {
	mu     sync.Mutex
	byTask map[string]*attemptTiming
}

func (m *Manager) withAttemptTiming(taskID string, fn func(*attemptTiming)) {
	m.attemptTimes.mu.Lock()
	defer m.attemptTimes.mu.Unlock()
	if m.attemptTimes.byTask == nil {
		m.attemptTimes.byTask = map[string]*attemptTiming{}
	}
	at := m.attemptTimes.byTask[taskID]
	if at == nil {
		at = &attemptTiming{}
		m.attemptTimes.byTask[taskID] = at
	}
	fn(at)
}

// resetAttemptTiming forgets the task's times: a new attempt begins, or the
// executor is done with the task.
func (m *Manager) resetAttemptTiming(taskID string) {
	m.attemptTimes.mu.Lock()
	defer m.attemptTimes.mu.Unlock()
	delete(m.attemptTimes.byTask, taskID)
}

func (m *Manager) addQueueWait(taskID string, d time.Duration) {
	m.withAttemptTiming(taskID, func(at *attemptTiming) { at.queueWait += d })
}

func (m *Manager) noteVerifyStart(taskID string) {
	now := m.attemptNow()
	m.withAttemptTiming(taskID, func(at *attemptTiming) { at.verifyStart, at.verify = now, 0 })
}

// NoteVerificationStarted moves the start of the task's verify time to now. A
// verifier that first waits for the worker to finish calls it once the wait is
// over. It does nothing when the task is not in verification.
func (m *Manager) NoteVerificationStarted(taskID string) {
	now := m.attemptNow()
	m.withAttemptTiming(taskID, func(at *attemptTiming) {
		if !at.verifyStart.IsZero() {
			at.verifyStart = now
		}
	})
}

func (m *Manager) noteVerdict(taskID string) {
	now := m.attemptNow()
	m.withAttemptTiming(taskID, func(at *attemptTiming) {
		if !at.verifyStart.IsZero() {
			at.verify = now.Sub(at.verifyStart)
		}
	})
}

// attemptSeconds returns the task's queue wait and verify time in whole seconds.
func (m *Manager) attemptSeconds(taskID string) (queueWait, verify int) {
	m.withAttemptTiming(taskID, func(at *attemptTiming) {
		queueWait, verify = int(at.queueWait/time.Second), int(at.verify/time.Second)
	})
	return queueWait, verify
}

// recordFailedAttempt appends a TaskAttempt for the attempt that just failed
// and persists the task. The worker falls back to the task's resolved worker
// when the attempt did not spawn one (a resumed session). Changed files come
// from the snapshot this attempt recorded, when it recorded one. A persist
// failure is logged; it never changes the attempt's outcome.
func (m *Manager) recordFailedAttempt(ctx context.Context, prd *PRD, t *Task, run attemptRun, f attemptFailure) {
	ended := m.attemptNow()
	backend, model, effort := run.Backend, run.Model, run.Effort
	backendReason := run.BackendReason
	if backend == "" {
		story := findStory(prd, t.StoryID)
		auto := m.AutomationForPRD(prd)
		var source string
		backend, model, source = resolveTaskExecutionLLM(t, story, prd, auto, executionFallbackBackend(m.cfg, prd))
		effort = resolveTaskEffort(t, story, prd, auto)
		backendReason = describeAttemptBackendReason(source, taskAttemptKind(t), m.escalationFailureCount(t))
	}

	started := run.StartedAt
	var ref string
	sessionID, adopted := run.SessionID, run.Adopted
	tmux := run.TmuxSession
	if tmux == "" && sessionID != "" {
		tmux = m.tmuxSessionFor(sessionID)
	}
	m.store.WithLock(func() {
		if len(t.AttemptRefs) > run.RefsBefore {
			ref = t.AttemptRefs[len(t.AttemptRefs)-1]
		}
		if started.IsZero() && t.StartedAt != nil {
			started = *t.StartedAt
		}
	})
	if started.IsZero() {
		started = ended
	}

	endReason := deriveAttemptEndReason(f, adopted)
	capCfg, _ := m.attemptCapConfig(prd)
	passed, unbooked := f.Outcome == AttemptOutcomePassed, attemptUnbooked(endReason)
	category := ""
	if !passed {
		category = attemptCategoryFor(endReason, f.Outcome, f.Category, f.Summary, f.Verification.Summary, f.Verification.Issues)
	}
	rec := TaskAttempt{
		Backend:               backend,
		Model:                 model,
		Effort:                effort,
		Kind:                  taskAttemptKind(t),
		FailedCheck:           f.Check,
		StartedAt:             started,
		EndedAt:               ended,
		DurationSeconds:       int(ended.Sub(started) / time.Second),
		Outcome:               f.Outcome,
		FailureCategory:       category,
		FailureSummary:        f.Summary,
		NoRetryReason:         f.NoRetryReason,
		VerifierSummary:       f.Verification.Summary,
		VerifierIssues:        append([]string(nil), f.Verification.Issues...),
		ChangedFiles:          attemptChangedFiles(ctx, m.resolveTaskProjectDir(prd, t), ref),
		SnapshotRef:           ref,
		Escalated:             run.Escalated,
		BackendReason:         backendReason,
		Resumed:               run.Resumed,
		ResumeReason:          run.ResumeReason,
		WorkerProfile:         run.WorkerProfile,
		WorkerRole:            run.WorkerRole,
		ProfileFallbackReason: run.ProfileFallbackReason,
		StartupTokens:         EstimateTokens(run.LaunchContext),
		SessionID:             sessionID,
		TmuxSession:           tmux,
		EndReason:             endReason,
		EndDetail:             f.EndDetail,
	}
	rec.QueueWaitSeconds, rec.VerifySeconds = m.attemptSeconds(t.ID)
	if run.LaunchContext != "" {
		rec.StartupTokenSource = StartupTokenSourceEstimated
	}
	m.store.WithLock(func() {
		// Stall and memory-kill evidence stays for the next booked record.
		if ev := t.RunnerEvidence; ev != nil && !unbooked {
			if ev.ExitStatus != nil {
				status := *ev.ExitStatus
				rec.RunnerExitStatus = &status
			}
			rec.RunnerLastOutput = append([]string(nil), ev.LastOutput...)
			rec.RunnerProcesses = append([]string(nil), ev.Processes...)
			t.RunnerEvidence = nil
		}
		if k := t.CeilingKill; k != nil && !unbooked {
			rec.MemoryKilled, rec.PeakMemoryMB, rec.CeilingMB = true, k.PeakMB, k.CeilingMB
			rec.KilledProcess = k.Process
			if rec.KilledProcess == "" {
				rec.KilledProcess = "unknown"
			}
			t.CeilingKill = nil
		}
		if i := interruptedRecord(t, sessionID); i >= 0 {
			t.Attempts[i] = finishInterrupted(t.Attempts[i], rec)
		} else {
			rec.Number = len(t.Attempts) + 1
			t.Attempts = append(t.Attempts, rec)
		}
		if !f.Requeue && !unbooked {
			t.EscalationFailures++
		}
		// Attempt cap back-off: the next attempt waits the delay the cap's
		// schedule names for it. A relaunch that costs no attempt waits for
		// nothing; an operator cancellation counts, so cancel-and-retry waits.
		if !unbooked && (!f.Requeue || endReason == attemptEndCancelledByOperator) {
			t.AttemptNotBefore = attemptBackoffNotBefore(capCfg, t.AttemptsTotal, ended)
		}
	})
	if passed {
		return
	}
	if err := m.store.SaveTask(t); err != nil {
		m.logAttemptSave(prd, t, err)
	}
}

func (m *Manager) logAttemptSave(prd *PRD, t *Task, err error) {
	log.Printf("[autonomous] prd=%s task=%s: record attempt: %v", prd.ID, t.ID, err)
}

// attemptOutcomeForError names how an attempt ended from the error that ended
// it: a stall is "stalled", anything else is "failed".
func attemptOutcomeForError(err error) string {
	if errors.Is(err, ErrWorkerStalled) {
		return attemptOutcomeStalled
	}
	return attemptOutcomeFailed
}

// attemptChangedFiles lists the files changed by the attempt snapshot ref, as
// `git diff --name-only <ref>^ <ref>` reports them, capped at
// maxAttemptChangedFiles. It returns nil when ref is empty or git fails. It
// never returns an error: a missing file list must not fail an attempt.
func attemptChangedFiles(ctx context.Context, dir, ref string) []string {
	if ref == "" || dir == "" {
		return nil
	}
	out, err := snapshotGit(ctx, dir, attemptGitEnv(), "diff", "--name-only", ref+"^", ref)
	if err != nil {
		return nil
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		files = append(files, line)
		if len(files) == maxAttemptChangedFiles {
			break
		}
	}
	return files
}

// attemptGitEnv is the process environment for git calls made on an attempt's
// behalf, with the terminal multiplexer variables removed so nothing reaches
// the operator's multiplexer server.
func attemptGitEnv() []string {
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_TMPDIR=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// tmuxSessionFor returns the tmux session name of the session id, read through
// the injected session lister. It returns "" when no lister is wired or the
// session is unknown.
func (m *Manager) tmuxSessionFor(id string) string {
	m.mu.Lock()
	listFn := m.sessionListerFn
	m.mu.Unlock()
	if listFn == nil || id == "" {
		return ""
	}
	for _, s := range listFn() {
		if s.ID == id {
			return s.TmuxSession
		}
	}
	return ""
}

// recordInterruptedAttempt closes the attempt a cancelled executor left open.
// An operator cancellation (the Automaton or the task is cancelled) is labelled
// cancelled_by_operator; any other cancellation of the executor context is a
// daemon restart. It records onto the stored task, so a status the cancel set
// is not overwritten, and never counts toward the escalation budget.
func (m *Manager) recordInterruptedAttempt(prd *PRD, t *Task, run attemptRun) {
	if run.SessionID == "" || len(t.Attempts) != run.AttemptsBefore {
		return
	}
	reason, detail := attemptEndDaemonRestart, "executor stopped while the attempt was running"
	cur := t
	if latest, ok := m.store.GetPRD(prd.ID); ok && latest != nil {
		if lt, _ := findTaskInPRD(latest, t.ID); lt != nil {
			cur = lt
		}
		if latest.Status == PRDCancelled || (cur != nil && cur.Status == TaskCancelled) {
			reason, detail = attemptEndCancelledByOperator, "cancelled by the operator while the attempt was running"
		}
	}
	if cur.Status == TaskCompleted || !m.launchNeedsRecord(cur, run) {
		return
	}
	m.recordFailedAttempt(context.Background(), prd, cur, run, attemptFailure{
		Outcome: attemptOutcomeCancelled, Summary: detail, Requeue: true, EndReason: reason, EndDetail: detail,
	})
}
