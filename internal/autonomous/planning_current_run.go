package autonomous

// Which planning run of an Automaton may still act.
//
// A planner that is running is not stopped by a cancel, a reject, a reset, a
// delete or a second plan run, so its run can come back after the Automaton has
// moved on. Every planning run therefore has a number, held in memory (a restart
// ends every run in the daemon). A run starts a planner, records one and saves a
// plan only while its number is the latest one and the Automaton is in planning.

import (
	"sync"
	"time"
)

// planRuns numbers the planning runs per Automaton. The zero value is ready to
// use. Its lock is taken under the store lock, never the other way round.
type planRuns struct {
	mu   sync.Mutex
	last uint64
	cur  map[string]planRunSlot
}

type planRunSlot struct {
	n uint64
	// ended is closed when n stops being the latest number.
	ended chan struct{}
}

// next gives id a new number, which ends the one before it.
func (r *planRuns) next(id string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.cur[id]; ok {
		close(old.ended)
	}
	return r.addLocked(id).n
}

func (r *planRuns) addLocked(id string) planRunSlot {
	if r.cur == nil {
		r.cur = map[string]planRunSlot{}
	}
	r.last++
	s := planRunSlot{n: r.last, ended: make(chan struct{})}
	r.cur[id] = s
	return s
}

// latest returns the number of id and the channel closed when it ends. An id
// with no number yet gets one. It ends nothing.
func (r *planRuns) latest(id string) (uint64, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.cur[id]
	if !ok {
		s = r.addLocked(id)
	}
	return s.n, s.ended
}

// endPlanRun ends whatever planning run id has, and wakes a wait of that run.
// Cancel, reject, reset and delete call it.
func (m *Manager) endPlanRun(id string) { m.planRuns.next(id) }

// planRunLatest reports whether nothing has ended run since it started.
func (m *Manager) planRunLatest(id string, run uint64) bool {
	n, _ := m.planRuns.latest(id)
	return n == run
}

// planRunCurrentLocked reports whether run is still the planning run of id: the
// latest one, with the Automaton stored and in planning. The caller holds the
// store lock. Run 0 is a call that belongs to no run, and is not checked.
func (m *Manager) planRunCurrentLocked(id string, run uint64) bool {
	if run == 0 {
		return true
	}
	p := m.store.prds[id]
	return p != nil && p.Status == PRDPlanning && m.planRunLatest(id, run)
}

func (m *Manager) planRunCurrent(id string, run uint64) bool {
	if run == 0 {
		return true
	}
	current := false
	m.store.WithLock(func() { current = m.planRunCurrentLocked(id, run) })
	return current
}

// planRunEndedError ends a run that is no longer current. It counts as
// errDecomposeCancelled: nothing is booked against the Automaton, no retry runs
// and no plan is saved.
type planRunEndedError struct{}

func (planRunEndedError) Error() string {
	return "planning run ended: the Automaton was cancelled, rejected, reset, deleted or planned again, so nothing from this run is saved"
}

func (planRunEndedError) Is(target error) bool { return target == errDecomposeCancelled }

var errPlanRunEnded error = planRunEndedError{}

// startPlanRun puts prd in planning for a new run and returns the run's number
// and the status prd had. With resume set the run carries on one a restart
// interrupted: it keeps the planner record and round copy, and it starts only
// while prd is still in planning and, when resume names the session it was read
// from, that session is still the recorded planner. A run that is not resumed
// carries nothing over from an earlier one.
func (m *Manager) startPlanRun(prd *PRD, resume *plannerRound) (run uint64, old PRDStatus, err error) {
	left := false
	m.store.WithLock(func() {
		if resume != nil && (prd.Status != PRDPlanning || (resume.from != "" && prd.PlannerSessionID != resume.from)) {
			err = errPlanRunEnded
			return
		}
		run = m.planRuns.next(prd.ID)
		if resume == nil {
			left = clearPlannerFields(prd)
		}
		old = prd.Status
		prd.Status = PRDPlanning
		prd.UpdatedAt = time.Now()
	})
	// A copy with no record has no claim, so no restart uses it, and it is
	// removed before the next planner record is saved (recordPlannerSession).
	if left {
		m.removeRoundCopy(prd.ID)
	}
	return run, old, err
}

// clearRunPlannerSession drops the planner record when run ends. It leaves the
// record alone when a later run is planning: the record is that run's.
func (m *Manager) clearRunPlannerSession(prdID string, run uint64) {
	m.store.MutatePRD(prdID, func(p *PRD) bool {
		if p.Status == PRDPlanning && !m.planRunLatest(prdID, run) {
			return false
		}
		return clearPlannerFields(p)
	})
}
