// What Approve does after the approval: start the Automaton again when its
// current plan already ran, under the same gates as every other start, and
// say why when it does not.

package autonomous

import (
	"fmt"
	"log"
	"time"
)

// Decision kinds recorded when a start does not happen.
const (
	decisionApproveNotStarted = "approve_not_started"
	decisionRunFailed         = "run_failed"
)

// startAfterApprove starts the just-approved Automaton id when an executor
// ran its current plan before. Work that never ran waits for Run. It returns
// why a start did not happen, and "" when it started, when a live executor was
// woken to do it, or when none was due. A live Automation member is always
// due: its Automation waits for it.
func (a *API) startAfterApprove(id string) string {
	view, ok := a.M.Store().SnapshotPRD(id)
	if !ok {
		return ""
	}
	if !planRan(view) {
		if _, mem := a.M.liveMember(view); mem != nil {
			return "the current plan has not run"
		}
		return ""
	}
	if a.spawnFn == nil || a.verify == nil {
		return "no executor is wired"
	}
	if err := a.M.approveStartGate(view); err != nil {
		return err.Error()
	}
	// An executor that is finishing still holds the run slot, so it is woken
	// first (as Resume does) and walks again before it exits.
	// The executor checks the wake and gives up its slot in one runMu
	// section, so an accepted wake is certain to be acted on.
	a.runMu.Lock()
	_, live := a.runCancels[id]
	woken := live && a.reviewWake.signal(id)
	a.runMu.Unlock()
	if woken {
		return ""
	}
	var refused error
	_, err := a.runLocked(id, func() bool {
		refused = a.M.startPreflight(id)
		return refused == nil
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// planNotRun is the PlanRanAt of a plan that was replaced or reset and has not
// run since. It is the zero time, not nil: nil is a record saved before the
// field existed.
func planNotRun() *time.Time { return &time.Time{} }

// planRan reports whether an executor ran the current plan of p, from what a
// run recorded; task statuses prove nothing (a task can be cancelled before
// any run). A record saved before PlanRanAt existed (nil) is read from its
// decisions: a "run" newer than the last new plan or reset.
func planRan(p *PRD) bool {
	if p.PlanRanAt != nil {
		return !p.PlanRanAt.IsZero()
	}
	for i := len(p.Decisions) - 1; i >= 0; i-- {
		switch p.Decisions[i].Kind {
		case "run":
			return true
		case "decompose", "reset_to_draft":
			return false
		}
	}
	return false
}

// approveStartGate holds the gates that must be checked before a live executor
// is woken: the Automation of a member, work waiting on an approval, and the
// operator pause. view is a snapshot.
func (m *Manager) approveStartGate(view *PRD) error {
	// An Automation starts its own members: only the member it has started and
	// is still on may run, and only while the Automation is active.
	if auto := m.AutomationForPRD(view); auto != nil {
		if auto.Status != AutomationActive {
			return fmt.Errorf("automation %s is %s", auto.ID, auto.Status)
		}
		mem := memberByPRD(auto, view.ID)
		if mem == nil || mem.Status != MemberRunning || !isLiveCursor(auto, mem.ID) {
			return fmt.Errorf("automation %s has not started this member, or has moved past it", auto.ID)
		}
	}
	// flattenTasks is the executor's own gate: what it leaves out waits for a
	// story or task approval, a review, or a blocked story. A run that walked
	// past such work would end still marked running.
	open := map[string]bool{}
	for _, t := range flattenTasks(view) {
		open[t.ID] = true
	}
	for _, s := range view.Story {
		for _, t := range s.Tasks {
			if !isTaskTerminal(t.Status) && !open[t.ID] {
				return fmt.Errorf("task %s waits for approval or review (story %q, task %q)", t.ID, s.Status, t.Status)
			}
		}
	}
	live, ok := m.store.GetPRD(view.ID)
	if !ok {
		return fmt.Errorf("prd %q not found", view.ID)
	}
	return m.refusePaused(live)
}

// startPreflight runs the checks Manager.Run would fail on inside the
// executor, where the caller of Approve could no longer be told. It is called
// with the run slot held and before the Automaton is marked running.
func (m *Manager) startPreflight(id string) error {
	prd, ok := m.store.GetPRD(id)
	if !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	view, ok := m.store.SnapshotPRD(id)
	if !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	if len(view.Story) == 0 {
		return fmt.Errorf("prd %q has no stories — call Decompose first", id)
	}
	if _, err := topoSort(flattenTasks(view)); err != nil {
		return err
	}
	m.mu.Lock()
	err := m.admitTree(prd)
	if err == nil {
		err = m.preflightModelBackend(id, prd)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if view.MergedAt != nil {
		return nil // Run finishes merged work without a worktree
	}
	if _, err := m.ensureWorktreeIfConfigured(prd); err != nil {
		return fmt.Errorf("prd %q worktree setup: %w", id, err)
	}
	return nil
}

// liveMember returns the Automation of p and p's member entry when the
// Automation's cursor is on it, and nils otherwise. view is a snapshot.
func (m *Manager) liveMember(view *PRD) (*Automation, *AutomationMember) {
	auto := m.AutomationForPRD(view)
	if auto == nil || auto.Status == AutomationCompleted || auto.Status == AutomationCancelled {
		return nil, nil
	}
	mem := memberByPRD(auto, view.ID)
	if mem == nil || !isLiveCursor(auto, mem.ID) {
		return nil, nil
	}
	return auto, mem
}

// canRelease reports whether auto can still start mem, the unstarted member on
// its cursor: while active, from a pause by a resume, and while blocked only
// when a resume is accepted for a budget stop or for the pending item that mem
// was (see resumableStatuses), or when it waits on this very approval (a draft
// first member).
func canRelease(auto *Automation, mem *AutomationMember) bool {
	if auto.Status != AutomationBlocked {
		return auto.Status == AutomationActive || auto.Status == AutomationPaused
	}
	return budgetEpisodeOpen(auto) || mem.PendingItemID != "" || waitsOnUnstartedMember(auto, mem)
}

// automationBlocked reports whether view belongs to a blocked Automation.
func (m *Manager) automationBlocked(view *PRD) bool {
	auto := m.AutomationForPRD(view)
	return auto != nil && auto.Status == AutomationBlocked
}

// followedByAutomation reports whether approving id makes its blocked Automation start it.
// Ask before approving: afterwards the coordinator may already have moved it on.
func (m *Manager) followedByAutomation(id string) bool {
	view, ok := m.store.SnapshotPRD(id)
	if !ok {
		return false
	}
	auto, mem := m.liveMember(view)
	return mem != nil && waitsOnUnstartedMember(auto, mem)
}

// noteApproveNotStarted records and alerts an approval that started nothing,
// and says who starts the work now.
func (m *Manager) noteApproveNotStarted(id, reason string) {
	next := "nothing retries it: run the Automaton once this is cleared"
	if view, ok := m.store.SnapshotPRD(id); ok {
		if auto, mem := m.liveMember(view); mem != nil && memberUnstarted(mem) && canRelease(auto, mem) {
			next = "the Automation starts it when it releases this member"
		} else if m.automationBlocked(view) {
			next = "the Automation is blocked and will not start it"
		}
	}
	m.noteStartProblem(id, decisionApproveNotStarted, reason+"; the approval stands and "+next)
}

// approvedSince reports whether the Automaton was approved after since and no
// run has been tried since that approval.
func (m *Manager) approvedSince(id string, since *time.Time) bool {
	p, ok := m.store.SnapshotPRD(id)
	if !ok || since == nil {
		return false
	}
	for i := len(p.Decisions) - 1; i >= 0; i-- {
		switch p.Decisions[i].Kind {
		case "approve":
			return p.Decisions[i].At.After(*since)
		case "run", decisionRunFailed:
			return false
		}
	}
	return false
}

// noteStartProblem records on the Automaton why a start did not happen, logs
// it and raises an alert.
func (m *Manager) noteStartProblem(id, kind, reason string) {
	log.Printf("[autonomous] %s: %s: %s", id, kind, reason)
	prd, ok := m.store.GetPRD(id)
	if !ok {
		return
	}
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{At: time.Now(), Kind: kind, Actor: "autonomous", Note: reason})
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] %s: save %s record: %v", id, kind, err)
	}
	if alert := m.AlertSink(); alert != nil {
		alert("warn", "Automaton not running", fmt.Sprintf("Automaton %s: %s", id, reason))
	}
}
