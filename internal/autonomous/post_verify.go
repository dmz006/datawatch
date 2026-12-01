// The checks that follow a verifier's verdict (protected paths, file drift,
// undeclared edits, quality gate, uncommitted work, per-task guardrails) have
// to survive a restart. The verdict is saved as soon as it is known, together
// with a record that those checks are still owed. While the record is there
// the stored verdict never completes the task: a restart runs the checks that
// had not finished, without running the worker or the verifier again.

package autonomous

import (
	"log"
	"slices"
	"time"
)

// PostVerify is the saved record of one attempt's checks after its verdict.
// The daemon writes and clears it; a task whose checks have finished, one way
// or the other, no longer needs it.
type PostVerify struct {
	// Done names the checks that finished and let the attempt through.
	Done        []string `json:"done,omitempty"`
	GateStarted bool     `json:"gate_started,omitempty"`
	// BaselineStarted: the lazily captured quality-gate baseline started, so a
	// restart that cuts it off is told when the baseline runs again.
	BaselineStarted bool `json:"baseline_started,omitempty"`
	// VerdictsFrom is the number of guardrail verdicts the task already held:
	// the verdicts after it are this attempt's, and are not judged again.
	VerdictsFrom int `json:"verdicts_from,omitempty"`
	// InfraCounted: the verifier's failed result was already booked as a
	// failed attempt by the infrastructure retry.
	InfraCounted bool `json:"infra_counted,omitempty"`
	// AutoFix holds, per guardrail, the fix hint of a block that was given an
	// automatic fix attempt, so the retry budget is taken once.
	AutoFix map[string]string `json:"auto_fix,omitempty"`
	// Rejected: this attempt is booked as failed and the next one is due.
	// RetryHint is what that next attempt is told.
	Rejected  bool   `json:"rejected,omitempty"`
	RetryHint string `json:"retry_hint,omitempty"`
}

// The names PostVerify.Done records. Guardrails are recorded by their
// verdicts instead.
const (
	postCheckProtectedPaths = "protected_paths"
	postCheckFileDrift      = "file_drift"
	postCheckUndeclared     = "undeclared_edits"
	postCheckGateRan        = "quality_gate_ran"
	postCheckQualityGate    = "quality_gate"
	postCheckUncommitted    = "uncommitted_work"
)

// attemptRejected reports a task whose last attempt is booked as failed and
// has not been replaced by a new one yet.
func attemptRejected(t *Task) bool {
	return t != nil && t.PostVerify != nil && t.PostVerify.Rejected
}

// owedVerdict returns a copy of the stored verdict of a task whose checks
// have not finished, or nil.
func (m *Manager) owedVerdict(t *Task) (v *VerificationResult) {
	m.store.WithLock(func() {
		if t.PostVerify != nil && !t.PostVerify.Rejected && t.Verification != nil {
			c := *t.Verification
			v = &c
		}
	})
	return v
}

// saveVerdict stores vr and the record of the checks it still owes, in one
// save, before any of those checks starts.
func (m *Manager) saveVerdict(t *Task, vr VerificationResult, infraCounted bool) {
	m.store.WithLock(func() {
		t.Verification = &vr
		t.PostVerify = &PostVerify{VerdictsFrom: len(t.Verdicts), InfraCounted: infraCounted}
	})
	if err := m.store.SaveTask(t); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: save verdict: %v", t.PRDID, t.ID, err)
	}
}

func (m *Manager) postCheckDone(t *Task, name string) (done bool) {
	m.store.WithLock(func() {
		done = t.PostVerify != nil && slices.Contains(t.PostVerify.Done, name)
	})
	return done
}

// markPostCheckDone records a finished check, so a restart does not run it
// again.
func (m *Manager) markPostCheckDone(t *Task, name string) {
	changed := false
	m.store.WithLock(func() {
		if t.PostVerify != nil && !slices.Contains(t.PostVerify.Done, name) {
			t.PostVerify.Done = append(t.PostVerify.Done, name)
			changed = true
		}
	})
	if !changed {
		return
	}
	if err := m.store.SaveTask(t); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: record finished check %s: %v", t.PRDID, t.ID, name, err)
	}
}

// markGateStarted is saved before the gate's test command runs: a start already
// saved means a restart cut that run off.
func (m *Manager) markGateStarted(t *Task) {
	m.store.WithLock(func() {
		if t.PostVerify == nil {
			return
		}
		if t.PostVerify.GateStarted {
			t.History = append(t.History, TaskHistoryEntry{At: time.Now(), Note: "quality-gate test command ran again after a restart cut off its earlier run"})
		}
		t.PostVerify.GateStarted = true
	})
	if err := m.store.SaveTask(t); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: record gate start: %v", t.PRDID, t.ID, err)
	}
}

// markBaselineStarted saves the start of the task's lazily captured
// quality-gate baseline, so a restart that cut it off is told when it runs again.
func (m *Manager) markBaselineStarted(t *Task) {
	m.store.WithLock(func() {
		if t.PostVerify == nil {
			return
		}
		if t.PostVerify.BaselineStarted {
			t.History = append(t.History, TaskHistoryEntry{At: time.Now(), Note: "quality-gate baseline ran again after a restart; no earlier result of it was saved"})
		}
		t.PostVerify.BaselineStarted = true
	})
	if err := m.store.SaveTask(t); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: record baseline start: %v", t.PRDID, t.ID, err)
	}
}

// markRunBaselineStarted is saved before the run's baseline command runs, and
// says so on the Automaton when a restart is why it runs again.
func (m *Manager) markRunBaselineStarted(prd *PRD) {
	m.store.WithLock(func() {
		if prd.RunBaselineLost {
			prd.Decisions = trimDecisions(append(prd.Decisions, Decision{
				At: time.Now(), Kind: "quality_gate_baseline_rerun", Actor: "autonomous",
				Note: "quality-gate run baseline ran again after a restart; no earlier result of it was saved",
			}))
		}
		prd.RunBaselineStarted, prd.RunBaselineLost = true, false
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] prd=%s: record run baseline start: %v", prd.ID, err)
	}
}

// noteRunCutOff is called by the boot-resume pass for an Automaton a restart
// found running: the run baseline it had was only in memory.
func (m *Manager) noteRunCutOff(prd *PRD) {
	lost := false
	m.store.WithLock(func() {
		if prd.RunBaselineStarted && !prd.RunBaselineLost {
			prd.RunBaselineLost, lost = true, true
		}
	})
	if !lost {
		return
	}
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] prd=%s: record the lost run baseline: %v", prd.ID, err)
	}
}

func (m *Manager) infraAlreadyCounted(t *Task) (counted bool) {
	m.store.WithLock(func() { counted = t.PostVerify != nil && t.PostVerify.InfraCounted })
	return counted
}

// rejectAttempt marks the attempt as replaced by the next one. The caller's
// next save (the failed-attempt record) persists it, so a restart neither
// books the attempt twice nor completes the task from its verdict.
func (m *Manager) rejectAttempt(t *Task, hint string) {
	m.store.WithLock(func() {
		if t.PostVerify != nil {
			t.PostVerify.Rejected, t.PostVerify.RetryHint = true, hint
		}
	})
}

// recordedVerdicts returns the guardrail verdicts this attempt already has.
func (m *Manager) recordedVerdicts(t *Task) map[string]GuardrailVerdict {
	out := map[string]GuardrailVerdict{}
	m.store.WithLock(func() {
		if t.PostVerify == nil || t.PostVerify.VerdictsFrom > len(t.Verdicts) {
			return
		}
		for _, v := range t.Verdicts[t.PostVerify.VerdictsFrom:] {
			out[v.Guardrail] = v
		}
	})
	return out
}

func (m *Manager) autoFixGiven(t *Task, guardrail string) (hint string, ok bool) {
	m.store.WithLock(func() {
		if t.PostVerify != nil {
			hint, ok = t.PostVerify.AutoFix[guardrail]
		}
	})
	return hint, ok
}

// noteAutoFix records that guardrail's block was given a fix attempt. The save
// that takes the retry budget persists it.
func (m *Manager) noteAutoFix(t *Task, guardrail, hint string) {
	m.store.WithLock(func() {
		if t.PostVerify == nil {
			return
		}
		if t.PostVerify.AutoFix == nil {
			t.PostVerify.AutoFix = map[string]string{}
		}
		t.PostVerify.AutoFix[guardrail] = hint
	})
}

// dropRejectedAttempt clears a rejected attempt's verdict on a task a restart
// requeues, and hands its findings to the next attempt. The caller holds the
// store lock.
func dropRejectedAttempt(t *Task) {
	if !attemptRejected(t) {
		return
	}
	t.PriorAttemptHint = t.PostVerify.RetryHint
	t.PostVerify, t.Verification = nil, nil
}

// oweChecksAfterApproval hands a task whose hold the operator approved back to
// the checks that have not run: it is verifying again with its saved verdict,
// and passed names the checks up to and including the one that held it. The
// worker and the verifier do not run again. It reports false, and changes
// nothing, for a task with no saved verdict. A task held by an older version
// has a verdict and no record of its checks, so it gets one here. The caller
// holds the store lock.
func oweChecksAfterApproval(t *Task, passed ...string) bool {
	if t.Verification == nil {
		return false
	}
	if t.PostVerify == nil {
		t.PostVerify = &PostVerify{VerdictsFrom: len(t.Verdicts)}
	}
	for _, name := range passed {
		if !slices.Contains(t.PostVerify.Done, name) {
			t.PostVerify.Done = append(t.PostVerify.Done, name)
		}
	}
	// The tree holds the task's work: the quality gate compares with the
	// picture saved before the worker.
	if t.PreWork != nil {
		t.PreWork.Interrupted = true
	}
	t.Status = TaskVerifying
	return true
}
