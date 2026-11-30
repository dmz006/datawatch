package autonomous

// Planning re-attach: when the daemon restarts while an Automaton is in
// planning and its planner session survived, the Automaton stays in planning
// and a reader (wired by the daemon through SetPlanningReattachFn) waits on the
// session's output. The helpers here are the completion side of that path:
// IngestPlannerOutput finishes the decompose from the JSON the reader collected,
// and FailPlanningReattach ends it when no output arrives.

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// IngestPlannerOutput finishes the decompose of prdID from raw, the planner's
// output JSON, in the planning loop itself: it parses the plan, runs the
// decompose-lint pass, validates and stores the stories, and moves the
// Automaton to needs_review. A check that asks for another planner round gets
// one, as it would without the restart. The planner session record is cleared
// when the run ends. When the Automaton is no longer in planning (the operator
// moved it on), nothing is stored and the call returns nil.
func (m *Manager) IngestPlannerOutput(prdID, raw string) error {
	return m.ingestPlannerRound(prdID, plannerRound{raw: raw}, nil)
}

// IngestPlannerOutputFrom is IngestPlannerOutput for the reader re-attached to
// planner session sessionID. It stores nothing, and returns an error, once that
// session is no longer the recorded planner: the Automaton was cancelled, or a
// later planning run took over.
func (m *Manager) IngestPlannerOutputFrom(prdID, sessionID, raw string) error {
	return m.ingestPlannerRound(prdID, plannerRound{raw: raw, from: sessionID}, nil)
}

// FailPlanningReattachFrom is FailPlanningReattach for the reader re-attached to
// planner session sessionID. It does nothing once that session is no longer the
// recorded planner.
func (m *Manager) FailPlanningReattachFrom(prdID, sessionID string, cause error) {
	if !m.recordedPlanner(prdID, sessionID) {
		log.Printf("[autonomous] prd=%s re-attached planner %s is no longer the recorded planner; nothing is changed", prdID, sessionID)
		return
	}
	m.failPlanningReattach(prdID, sessionID, cause)
}

// recordedPlanner reports whether sessionID is the planner recorded on prdID.
func (m *Manager) recordedPlanner(prdID, sessionID string) bool {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return false
	}
	same := false
	m.store.WithLock(func() { same = prd.PlannerSessionID == sessionID })
	return same
}

// ingestPlannerRound carries the planning run of prdID on from round.
func (m *Manager) ingestPlannerRound(prdID string, round plannerRound, beforeRound func()) error {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	if round.from != "" && !m.recordedPlanner(prdID, round.from) {
		return errPlanRunEnded
	}
	var status PRDStatus
	m.store.WithLock(func() { status = prd.Status })
	if status != PRDPlanning {
		m.ClearPlannerSession(prdID)
		return nil
	}
	// The daemon carries this run on by itself, so a further planner is an
	// engine start: it waits for an operator pause and for the automatic
	// capacity blocks. It continues a run already counted, so it does not
	// count against autoPlanStartLimit.
	m.planOrigins.add(&m.planOrigins.engine, prdID, 1)
	defer m.endEnginePlan(prdID)
	_, err := m.decomposePlan(prdID, &round, beforeRound)
	return err
}

// FailPlanningReattach handles a re-attached planner that produced no usable
// output. A session that ended without writing its plan is treated as the
// planning loop treats it: a fresh session within the same limit. Any other
// cause sends the Automaton back to draft through the normal give-up path. It
// does nothing unless the Automaton is in planning.
func (m *Manager) FailPlanningReattach(prdID string, cause error) {
	m.failPlanningReattach(prdID, "", cause)
}

func (m *Manager) failPlanningReattach(prdID, from string, cause error) {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return
	}
	var status PRDStatus
	m.store.WithLock(func() { status = prd.Status })
	if status != PRDPlanning {
		m.ClearPlannerSession(prdID)
		return
	}
	if caller := operatorEndedBy(cause); caller != "" {
		defer m.ClearPlannerSession(prdID)
		m.stopForOperatorEndedPlanner(prd, caller)
		return
	}
	if m.planningInterrupted(cause) {
		return
	}
	if isOneShotNoOutput(cause) {
		if err := m.ingestPlannerRound(prdID, plannerRound{err: cause, from: from}, nil); err != nil {
			log.Printf("[autonomous] prd=%s re-attached planner: %v", prdID, err)
		}
		return
	}
	defer m.ClearPlannerSession(prdID)
	if cause == nil {
		cause = errors.New("planner session ended without output")
	}
	m.failDecomposeAttempt(prd, "decompose-reattach", cause)
}

// readPlannerOutput returns the planner output file recorded on prd, or nil
// when it is missing or unreadable. A relative recorded path is read from the
// PRD's project directory, as the planner wrote it there.
func readPlannerOutput(prd *PRD, outputFile string) []byte {
	path := outputFile
	if path != "" && !filepath.IsAbs(path) && prd.ProjectDir != "" {
		path = filepath.Join(prd.ProjectDir, path)
	}
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path is the planner output file the daemon recorded for this PRD
	if err != nil {
		return nil
	}
	return raw
}

// sessionIn reports whether id is one of ids.
func sessionIn(ids []string, id string) bool {
	for _, s := range ids {
		if s == id {
			return true
		}
	}
	return false
}

// plannerIDMatch reports whether two session ids name the same session. The
// PRD records the short hex id (the session store's GetByShortID form) while
// the daemon's live-session list reports host-prefixed full ids, so ids match
// when equal or when the longer one ends in "-<short id>".
func plannerIDMatch(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	return strings.HasSuffix(a, "-"+b)
}

// plannerSessionLive reports whether the recorded planner session id is in a
// session list, matching the short-id/full-id forms of plannerIDMatch.
func plannerSessionLive(ids []string, plannerID string) bool {
	for _, id := range ids {
		if plannerIDMatch(id, plannerID) {
			return true
		}
	}
	return false
}
