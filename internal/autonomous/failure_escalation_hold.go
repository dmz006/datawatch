// Failure escalation — holding a task for operator review.
//
// When a task has used up its failed attempts under an enabled failure
// escalation policy, it is not marked failed. holdTaskForReview parks it in
// TaskReviewNeeded with a report of every recorded attempt, writes the
// decision, and raises one operator alert. A held task is neither done nor
// failed: the Run coordinator makes its dependents wait and blocks the
// Automaton for review once nothing else can run. The operator acts through
// ResolveTaskReview. The attempt records the report is built from are kept in
// failure_escalation_attempts.go.
package autonomous

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

// reviewSummaryMaxChars bounds the whole review report of one task. Each
// attempt is already bounded by the retry prompt's limits; this bound keeps a
// task with many attempts from storing an unbounded report.
const reviewSummaryMaxChars = 24000

// failureEscalationHoldSource is the FailureReason.Source of a held task.
const failureEscalationHoldSource = "failure-escalation-hold"

// reviewNeededDecisionKind is the Decision.Kind written when a task is held.
const reviewNeededDecisionKind = "review_needed"

// buildReviewSummary renders the operator's report for t: a heading with the
// failure count, every recorded attempt in order (worker, duration, outcome,
// files changed and the verifier report), and the total time spent across
// attempts. now is the time the task is held. The text is bounded by
// reviewSummaryMaxChars. It reads t without locking, so callers that share t
// with running goroutines call it under the store lock.
func buildReviewSummary(t *Task, now time.Time) *ReviewSummary {
	var b strings.Builder
	fmt.Fprintf(&b, "Task %s (%s) is held for operator review after %d failed attempts.\n\n",
		t.ID, t.Title, t.EscalationFailures)
	return finishReviewSummary(&b, t, now)
}

// finishReviewSummary appends every recorded attempt of t and the total time
// spent to the heading already written to b, and returns the bounded report.
// It reads t without locking.
func finishReviewSummary(b *strings.Builder, t *Task, now time.Time) *ReviewSummary {
	if len(t.Attempts) == 0 {
		b.WriteString("No attempts were recorded.\n")
	}
	total := 0
	for _, a := range t.Attempts {
		b.WriteString(formatEscalationAttemptFull(a))
		b.WriteString("\n")
		total += a.DurationSeconds
	}
	fmt.Fprintf(b, "Total time spent: %d s across %d recorded attempts.\n", total, len(t.Attempts))
	return &ReviewSummary{
		HeldAt:       now,
		FailureCount: t.EscalationFailures,
		TotalSeconds: total,
		Text:         truncateEscalationText(b.String(), reviewSummaryMaxChars),
	}
}

// reviewParking is what differs between the holds that park a task in
// TaskReviewNeeded: the failure reason, the Error line and the review_needed
// decision note, the report, and any further decisions written with it.
type reviewParking struct {
	// reason is the task's FailureReason; OccurredAt is set when it is parked.
	reason FailureReason
	// describe returns the task's Error line and the review_needed decision
	// note. It runs under the store lock.
	describe func(t *Task) (errText, note string)
	// report builds the review report. It runs under the store lock.
	report func(t *Task, now time.Time) *ReviewSummary
	// extraDecisions are appended to the Automaton after review_needed. Their
	// At is set when they are written.
	extraDecisions []Decision
}

// parkTaskForReview parks t in TaskReviewNeeded as p describes. The task keeps
// its attempts. It is saved and announced, a review_needed decision (and p's
// extra decisions) is appended to the Automaton, and the failure is recorded as
// a learning. It returns a copy of the task's last attempt, or nil, and the
// error from saving the task; the other side effects are best effort. The
// caller raises the alert.
func (m *Manager) parkTaskForReview(prd *PRD, t *Task, p reviewParking) (*TaskAttempt, error) {
	now := m.attemptNow()
	var oldStatus TaskStatus
	var note string
	var last *TaskAttempt
	m.store.WithLock(func() {
		oldStatus = t.Status
		t.Status = TaskReviewNeeded
		t.Error, note = p.describe(t)
		t.ReviewSummary = p.report(t, now)
		reason := p.reason
		reason.Retryable, reason.OccurredAt = false, now
		t.FailureReason = &reason
		last = lastTaskAttempt(t)
	})
	if err := m.store.SaveTask(t); err != nil {
		return last, err
	}
	dec := Decision{
		At:    now,
		Kind:  reviewNeededDecisionKind,
		Actor: "autonomous",
		Note:  note,
	}
	if last != nil {
		dec.Backend, dec.Model = last.Backend, last.Model
	}
	if prdNow, ok := m.store.GetPRD(prd.ID); ok {
		m.store.WithLock(func() {
			prdNow.Decisions = append(prdNow.Decisions, dec)
			for _, extra := range p.extraDecisions {
				extra.At = now
				prdNow.Decisions = append(prdNow.Decisions, extra)
			}
		})
		if err := m.store.SavePRD(prdNow); err != nil {
			log.Printf("[autonomous] prd=%s save review_needed decision: %v", prd.ID, err)
		}
	}
	m.emitTaskStatus(prd, t, oldStatus, &dec, nil)
	m.recordFailureLearning(prd, t.ID, p.reason.Category, p.reason.Detail)
	return last, nil
}

// holdTaskForReview parks t in TaskReviewNeeded once its failed attempts have
// reached the escalation limit. lastCategory is the failure category of the
// last attempt and detail its failure text. The task keeps its attempts and
// gets a ReviewSummary, a FailureReason with Source failure-escalation-hold
// and Retryable false, and an Error line. It is saved and announced, the
// failure is recorded as a learning, a review_needed decision is appended to
// the Automaton, and one error alert is raised. It returns the error from
// saving the task; the other side effects are best effort.
func (m *Manager) holdTaskForReview(prd *PRD, t *Task, lastCategory, detail string) error {
	// A task that has also used every attempt the cap allows is held at the
	// cap, with the cap's alert and question, not as an ordinary review hold:
	// the operator's retry would otherwise only meet the cap one pass later.
	if m.attemptCapReached(prd, t) {
		return m.holdAtAttemptCap(prd, t, lastCategory, detail)
	}
	var failures int
	m.store.WithLock(func() { failures = t.EscalationFailures })
	last, err := m.parkTaskForReview(prd, t, reviewParking{
		reason: FailureReason{Category: orContentCategory(lastCategory), Detail: detail, Source: failureEscalationHoldSource},
		describe: func(t *Task) (string, string) {
			return fmt.Sprintf("held for operator review after %d failed attempts", t.EscalationFailures),
				fmt.Sprintf("task %s held for operator review after %d failed attempts", t.ID, t.EscalationFailures)
		},
		report: buildReviewSummary,
	})
	if err != nil {
		return err
	}
	m.raiseReviewAlert(prd, t, failures, last)
	return nil
}

// lastTaskAttempt returns a copy of the task's most recent attempt, or nil
// when it has none. Callers hold the store lock.
func lastTaskAttempt(t *Task) *TaskAttempt {
	n := len(t.Attempts)
	if n == 0 {
		return nil
	}
	a := t.Attempts[n-1]
	return &a
}

// raiseReviewAlert sends the one operator alert for a task held for review.
// Nothing is sent when no alert sink is wired.
func (m *Manager) raiseReviewAlert(prd *PRD, t *Task, failures int, last *TaskAttempt) {
	m.mu.Lock()
	alert := m.alertSink
	m.mu.Unlock()
	if alert == nil {
		return
	}
	worker := "none recorded"
	if last != nil {
		worker = escalationWorkerLabel(*last)
	}
	body := fmt.Sprintf(
		"Automaton: %s (%s)\nTask: %s (%s)\nFailed attempts: %d\nLast worker: %s\n"+
			"Ways to act: retry the task, change its spec, change its worker, "+
			"narrow its scope to fewer files, or cancel it.",
		prd.ID, prd.Title, t.ID, t.Title, failures, worker)
	alert(alerts.ExternalNotice(alerts.LevelError, "Automaton task needs review", body))
}

// taskOnReview reports whether t is held in TaskReviewNeeded.
func (m *Manager) taskOnReview(t *Task) (held bool) {
	m.store.WithLock(func() { held = t.Status == TaskReviewNeeded })
	return held
}

// reviewHeldTaskID returns the ID of the first task of prd held for review, or
// "" when no task is held.
func (m *Manager) reviewHeldTaskID(prd *PRD) (id string) {
	m.store.WithLock(func() {
		for si := range prd.Story {
			for ti := range prd.Story[si].Tasks {
				if t := &prd.Story[si].Tasks[ti]; id == "" && t.Status == TaskReviewNeeded {
					id = t.ID
				}
			}
		}
	})
	return id
}

// taskHeldIn reports whether task id of prd is held in TaskReviewNeeded.
func (m *Manager) taskHeldIn(prd *PRD, id string) bool {
	t := lookupTask(prd, id)
	return t != nil && m.taskOnReview(t)
}

// waitsOnReview reports whether a dependency of t is held for review, or
// waits behind one (listed in heldIDs). Such a task does not run; it stays
// pending until the held task is resolved.
func (m *Manager) waitsOnReview(prd *PRD, t *Task, heldIDs map[string]bool) bool {
	for _, dep := range t.DependsOn {
		if heldIDs[dep] {
			return true
		}
		if d := lookupTask(prd, dep); d != nil && m.taskOnReview(d) {
			return true
		}
	}
	return false
}

// blockForTaskReview moves the Automaton to PRDBlocked with a reason that names
// the held task. The Run coordinator calls it only after every task that can
// run has run, so the Automaton stays open until the operator acts.
func (m *Manager) blockForTaskReview(prd *PRD, taskID string) {
	var old PRDStatus
	m.store.WithLock(func() {
		old = prd.Status
		prd.Status = PRDBlocked
		prd.BlockedReason = "task " + taskID + " needs operator review"
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] prd=%s block for task review: %v", prd.ID, err)
		return
	}
	m.emitPRDStatus(prd, old, nil, nil)
	m.EmitPRDUpdate(prd.ID)
}

// ErrWorkerTerminalLost is a worker whose terminal went before the run showed it was done.
var ErrWorkerTerminalLost = errors.New("the worker's terminal was lost")

// WorkerTerminalLostError names the session whose terminal was lost.
func WorkerTerminalLostError(sessionID string) error {
	return fmt.Errorf("%w (session=%s)", ErrWorkerTerminalLost, sessionID)
}

// RestartCutOff is a worker a restart cut off with nothing to show whether its work happened.
// Records is what datawatch did record, for the person who has to say.
type RestartCutOff struct{ SessionID, Records string }

func (c *RestartCutOff) Error() string { return WorkerTerminalLostError(c.SessionID).Error() }

func (c *RestartCutOff) Unwrap() error { return ErrWorkerTerminalLost }

const (
	terminalLostHoldSource      = "terminal-lost-hold"
	restartCutOffHoldSource     = "restart-cut-off-hold"
	lostWorkerRerunDecisionKind = "lost_worker_run_again"
)

// SetSessionLostFn wires what the boot passes ask about a gone worker: done if it had finished,
// else nil, ErrWorkerTerminalLost or the launch failure of one that provably did nothing.
func (m *Manager) SetSessionLostFn(fn func(sessionID string) (done bool, err error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionLostFn = fn
}

func (m *Manager) askLostWorker(sessionID string) (bool, error) {
	m.mu.Lock()
	lostFn := m.sessionLostFn
	m.mu.Unlock()
	if lostFn == nil || sessionID == "" {
		return false, nil
	}
	return lostFn(sessionID)
}

// settleLostWorker is asked before a boot pass requeues t. settled means t is not to be requeued:
// it is paused, or, with toChecks, its worker had finished and only the checks are left.
func (m *Manager) settleLostWorker(prd *PRD, t *Task) (settled, toChecks bool) {
	var sid string
	var asked bool
	var run attemptRun
	m.store.WithLock(func() {
		sid, run.RefsBefore = t.SessionID, len(t.AttemptRefs)
		// A saved verdict was given on a finished worker, and a capacity wait that is not a
		// parked worker only remembers an earlier attempt's session.
		asked = t.Verification == nil && (t.Status != TaskWaitingCapacity ||
			IsAwaitExternalWaitReason(t.WaitReason) || IsAwaitDecisionWaitReason(t.WaitReason))
	})
	if !asked {
		return false, false
	}
	done, lerr := m.askLostWorker(sid)
	switch {
	case errors.Is(lerr, ErrWorkerTerminalLost):
		if err := m.holdForLostTerminal(context.Background(), prd, t, run, lerr); err != nil {
			log.Printf("[autonomous] prd=%s task=%s: save the lost terminal hold: %v", prd.ID, t.ID, err)
		}
		return true, false
	case lerr != nil:
		note := fmt.Sprintf("task %s is run again: %v", t.ID, lerr)
		m.store.WithLock(func() {
			prd.Decisions = append(prd.Decisions, Decision{At: m.attemptNow(), Kind: lostWorkerRerunDecisionKind, Actor: "autonomous", Note: note})
			t.PriorAttemptHint = fmt.Sprintf("This is a fresh run: the earlier worker was cut off before it did anything (%v).", lerr)
		})
		log.Printf("[autonomous] prd=%s %s", prd.ID, note)
		m.alert(alerts.ExternalNotice(alerts.LevelWarn, "Automaton task run again: its worker was cut off before it did anything", fmt.Sprintf(
			"Automaton: %s (%s)\nTask: %s (%s)\nIt is run again as a fresh run: %v.", prd.ID, prd.Title, t.ID, t.Title, lerr)))
	case done && !attemptRejected(t):
		m.adoptCapacity(prd, t)
		m.store.WithLock(func() {
			t.Status = TaskVerifying
			t.WaitReason = ""
			t.UpdatedAt = time.Now()
		})
		log.Printf("[autonomous] prd=%s task %s: its worker (session %s) had finished before its terminal was lost; only the checks are left", prd.ID, t.ID, sid)
		return true, true
	}
	return false, false
}

func (m *Manager) alert(n alerts.Notice) {
	m.mu.Lock()
	sink := m.alertSink
	m.mu.Unlock()
	if sink != nil {
		sink(n)
	}
}

// cutOffBeforeResult reports a task left mid-run whose worker was cut off with no result of its own.
// An earlier attempt's commit is not this worker's result; its completion line is.
func (m *Manager) cutOffBeforeResult(t *Task) bool {
	var sid string
	var asked bool
	m.store.WithLock(func() {
		sid = t.SessionID
		asked = t.Verification == nil && t.VerifierFaultRetries == 0 && (t.Status == TaskInProgress || t.Status == TaskVerifying)
	})
	if !asked || sid == "" {
		return false
	}
	m.mu.Lock()
	outputFn := m.sessionOutputFn
	m.mu.Unlock()
	if outputFn != nil {
		if out, ok := outputFn(sid); ok && OutputHasCompletionMarker(out) {
			return false
		}
	}
	_, err := m.askLostWorker(sid)
	return err != nil
}

// leftForNextStart keeps a stopping daemon from booking a worker its own stop cut off: it waits out
// the stop, and the next start settles the task from the records.
func (m *Manager) leftForNextStart(ctx context.Context, err error) bool {
	if !m.stopping.Load() || !errors.Is(err, ErrWorkerTerminalLost) && !errors.Is(err, ErrSessionKilledBeforeDelivery) {
		return false
	}
	<-ctx.Done()
	return true
}

// holdForLostTerminal pauses t for review: nothing shows what its worker had already done, so it is
// neither verified nor run again until the operator says so. cause names a restart that cut it off.
func (m *Manager) holdForLostTerminal(ctx context.Context, prd *PRD, t *Task, run attemptRun, cause error) error {
	var sid string
	var recorded bool
	m.store.WithLock(func() {
		sid = t.SessionID
		last := lastTaskAttempt(t)
		recorded = last != nil && last.SessionID == sid
		t.AdoptedSession = false
	})
	var cut *RestartCutOff
	source, how, records, actions := terminalLostHoldSource, "", "", "retry|cancel"
	if errors.As(cause, &cut) {
		source, how, records = restartCutOffHoldSource, " in a restart", cut.Records
		actions = "accept (it already happened: mark it done) | retry (run it again) | cancel"
	}
	why := fmt.Sprintf("the worker's terminal was lost%s before it reported a result (session %s); running it again could repeat what it already did", how, sid)
	if records != "" {
		records = "What datawatch recorded: " + records + ".\n"
	}
	m.releaseCapacity(t.ID)
	if !recorded {
		run.SessionID = sid
		m.recordFailedAttempt(ctx, prd, t, run, attemptFailure{
			Outcome: attemptOutcomeFailed, Category: infraRetryFailureCategory, Summary: why, Requeue: true,
		})
	}
	if _, err := m.parkTaskForReview(prd, t, reviewParking{
		reason: FailureReason{Category: infraRetryFailureCategory, Source: source, Detail: why},
		describe: func(t *Task) (string, string) {
			return "held for operator review: " + why, fmt.Sprintf("task %s paused: %s", t.ID, why)
		},
		report: func(t *Task, now time.Time) *ReviewSummary {
			var b strings.Builder
			fmt.Fprintf(&b, "Task %s (%s) is paused: %s. It was not verified.\n%s\n", t.ID, t.Title, why, records)
			return finishReviewSummary(&b, t, now)
		},
	}); err != nil {
		return err
	}
	m.alert(alerts.ExternalNotice(alerts.LevelError, "Automaton task paused: its worker lost its terminal", fmt.Sprintf(
		"Automaton: %s (%s)\nTask: %s (%s)\nThe task is not verified, completed or run again: %s.\n%s"+
			"Read the session's output and the project's changes, then: datawatch autonomous resolve-review %s --task %s --action %s",
		prd.ID, prd.Title, t.ID, t.Title, why, records, prd.ID, t.ID, actions)))
	if cut != nil {
		m.raiseRestartCutOffQuestion(prd, t, sid, cut.Records)
	}
	return nil
}

// raiseRestartCutOffQuestion asks at once whether a cut-off task's work happened. It shares the infra
// hold's asker, so the answer, a retry and a cancel close it the same way.
func (m *Manager) raiseRestartCutOffQuestion(prd *PRD, t *Task, sessionID, records string) {
	store, enabled := m.operatorQuestionChannel()
	if !enabled {
		return
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("restart-cut-off\x00%s\x00%s\x00%s", prd.ID, t.ID, sessionID)))
	q := Question{
		Label:     infraHoldQuestionLabel,
		AskedBy:   infraHoldQuestionAsker,
		AskerKind: QuestionAskerSystem,
		Context:   QuestionContextTask,
		PRDID:     prd.ID,
		TaskID:    t.ID,
		Text: fmt.Sprintf("A restart cut off task %s in Automaton %s, and the records cannot say whether its work happened. "+
			"What datawatch recorded: %s. Did it already happen, should it run again, or should it be cancelled?",
			t.Title, automatonLabel(prd), records),
		Options: []QuestionOption{
			{ID: reviewActionAccept, Label: "It already happened: mark it done",
				Tradeoffs: "Completes the task on your word. datawatch runs no check on it and does not run it again."},
			{ID: reviewActionRetry, Label: "Run it again",
				Tradeoffs: "Starts a fresh worker that is told what was cut off; it can repeat what the earlier one did."},
			{ID: reviewActionCancel, Label: "Cancel the task",
				Tradeoffs: "Cancels the task; tasks that depend on it do not run."},
		},
		Default:          "hold",
		Priority:         QuestionPriorityHigh,
		Blocking:         true,
		SourceLineSHA256: hex.EncodeToString(sum[:]),
	}
	if _, _, err := store.RaiseUnlessOpenSourceLine(q); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: raise restart cut-off question: %v", prd.ID, t.ID, err)
	}
}
