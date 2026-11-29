// Two checks compare the task's result with a picture taken before its work:
// the read-only check (the tree status) and the quality gate (the test
// baseline). Both are saved on the task before its worker is launched, so a
// restart does not skip the comparison, or take the picture again with the
// task's own work already in it.

package autonomous

import (
	"log"

	"github.com/dmz006/datawatch/internal/pipeline"
)

// PreWorkBaseline is what was recorded before the worker was launched.
type PreWorkBaseline struct {
	// ReadOnlyStatus is a read-only task's tree status before its worker.
	ReadOnlyStatus *string `json:"read_only_status,omitempty"`
	// Gate is the quality-gate baseline of GateDir; Vet holds the packages
	// failing vet there when VetKnown.
	GateDir  string               `json:"gate_dir,omitempty"`
	Gate     *pipeline.TestResult `json:"gate,omitempty"`
	Vet      []string             `json:"vet,omitempty"`
	VetKnown bool                 `json:"vet_known,omitempty"`
	// Interrupted: a restart found the task in flight, so the tree may hold
	// its work and Gate stays the baseline until the task completes or the
	// operator resets it.
	Interrupted bool `json:"interrupted,omitempty"`
}

// peek returns what the run has already captured for dir. It runs nothing.
func (b *qualityGateBaselines) peek(dir string) (base *pipeline.TestResult, vet []string, vetKnown bool) {
	if b == nil || !b.enabled || dir == "" {
		return nil, nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if r, ok := b.byDir[dir]; ok {
		base = &r
	}
	vet, vetKnown = b.vetByDir[dir]
	return base, vet, vetKnown
}

// savePreWork records, before a worker launch, what the task's later checks
// compare with. readOnlyStatus is nil for a task that is not read-only.
func (m *Manager) savePreWork(t *Task, gateDir string, run *qualityGateBaselines, readOnlyStatus *string) {
	base, vet, vetKnown := run.peek(gateDir)
	changed := false
	m.store.WithLock(func() {
		next := PreWorkBaseline{ReadOnlyStatus: readOnlyStatus}
		switch old := t.PreWork; {
		case old != nil && old.Interrupted && old.Gate != nil:
			next.GateDir, next.Gate, next.Vet, next.VetKnown, next.Interrupted = old.GateDir, old.Gate, old.Vet, old.VetKnown, true
		case base != nil:
			next.GateDir, next.Gate, next.Vet, next.VetKnown = gateDir, base, vet, vetKnown
		}
		switch {
		case next.ReadOnlyStatus != nil || next.Gate != nil:
			t.PreWork, changed = &next, true
		case t.PreWork != nil:
			t.PreWork, changed = nil, true
		}
	})
	if !changed {
		return
	}
	if err := m.store.SaveTask(t); err != nil {
		log.Printf("[autonomous] prd=%s task=%s: save the pre-work baseline: %v", t.PRDID, t.ID, err)
	}
}

// markInterrupted is called by the boot passes for a task a restart found in
// flight. The caller must not hold the store lock.
func (m *Manager) markInterrupted(t *Task) {
	m.store.WithLock(func() {
		if t.PreWork == nil {
			return
		}
		switch t.Status {
		case TaskInProgress, TaskVerifying, TaskRunningTests, TaskWaitingCapacity:
			t.PreWork.Interrupted = true
		}
	})
}

// gateBaselinesFor returns the run's baselines, or, for a task a restart
// interrupted, the ones saved before its work.
func (m *Manager) gateBaselinesFor(t *Task, dir string, cfg pipeline.QualityGateConfig, run *qualityGateBaselines) *qualityGateBaselines {
	var saved *PreWorkBaseline
	m.store.WithLock(func() {
		if p := t.PreWork; p != nil && p.Interrupted && p.Gate != nil && p.GateDir == dir {
			c := *p
			saved = &c
		}
	})
	if saved == nil {
		return run
	}
	kept := newQualityGateBaselines(cfg, dir, saved.Gate, m.allowedProjectRoots())
	if saved.VetKnown {
		kept.vetByDir[dir] = saved.Vet
	}
	return kept
}

// savedReadOnlyStatus returns the tree status recorded before a read-only
// task's worker.
func (m *Manager) savedReadOnlyStatus(t *Task) (status string, ok bool) {
	m.store.WithLock(func() {
		if t.PreWork != nil && t.PreWork.ReadOnlyStatus != nil {
			status, ok = *t.PreWork.ReadOnlyStatus, true
		}
	})
	return status, ok
}
