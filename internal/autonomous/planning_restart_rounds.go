package autonomous

// What a daemon restart does to a planning run that is between steps.
//
// A planning run is a loop: a planner session answers, the daemon checks the
// answer, and a check may ask for another planner round. The loop lives in the
// daemon, so a restart can land after a round was read and before the next one
// started. The helpers here let the next daemon carry the loop on from the
// round that was read, keep a stopping daemon from booking anything about the
// run, and finish a plan review the stop interrupted.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// plannerRound is the outcome of a planner round that ran before, or outside,
// the loop that judges it: its output, or the error it ended with.
type plannerRound struct {
	raw string
	err error
	// from, when set, is the planner session a re-attached reader read this
	// round from. The round counts only while that session is the recorded one.
	from string
}

// errPlanningContinues is what the boot-resume ingest returns when the recovered
// round asked for another one, which now runs in the background. The Automaton
// stays in planning and keeps its planner record.
var errPlanningContinues = errors.New("the recovered plan needs another planner round, which is running")

// BeginShutdown marks the daemon as stopping. From then on a planning run that
// fails is interrupted, not failed: nothing is booked against it, no plan the
// checks refused is saved, and the next start carries it on.
func (m *Manager) BeginShutdown() { m.stopping.Store(true) }

// planningInterrupted reports whether err is the daemon's stop rather than a
// result of the planning run.
func (m *Manager) planningInterrupted(err error) bool {
	return err != nil && (m.stopping.Load() || IsLaunchRefusedDraining(err))
}

// removeRoundCopy removes the planner output copy kept under the data folder
// for prdID. It reports whether none is left.
func (m *Manager) removeRoundCopy(prdID string) bool {
	RemoveDecomposeOutputArtifact(m.dataDir, prdID)
	dir, err := scratchPRDDir(m.dataDir, prdID)
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, decomposeOutputName))
	return errors.Is(err, os.ErrNotExist)
}

// readPlannerRound returns what the planner recorded on prd left behind: its
// output file in the project folder or, when the daemon had already read that
// file and moved it away, the copy kept under the data folder. The copy is
// returned only while prd says it belongs to the run in flight
// (PlannerRunOwnsCopy), so a copy an earlier run left, in this version or an
// older one, is never used. Nor is it returned when a failure was recorded
// after it was written: that round was judged, and judging it again would use
// the retry budget a second time.
func (m *Manager) readPlannerRound(prd *PRD, outputFile string) []byte {
	if raw := readPlannerOutput(prd, outputFile); raw != nil {
		return raw
	}
	dir, err := scratchPRDDir(m.dataDir, prd.ID)
	if err != nil {
		return nil
	}
	path, err := containedElement(dir, decomposeOutputName)
	if err != nil {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	owned, judged := false, false
	var outputs []string
	m.store.WithLock(func() {
		owned = prd.PlannerRunOwnsCopy
		outputs = append(append(outputs, prd.PlannerRunOutputs...), filepath.Base(prd.PlannerOutputFile))
		f := prd.LastDecomposeFailure
		judged = f != nil && !f.OccurredAt.Before(info.ModTime())
	})
	if !owned || judged || !roundCopyFromOneOf(dir, outputs) {
		return nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- contained path under the daemon's own data folder
	if err != nil {
		return nil
	}
	return raw
}

// roundCopyFromOneOf reports whether the round copy in dir was moved there from
// one of outputs, the planner output files of the run in flight. An earlier run
// shares the folder, and its planner may deliver after the new run has claimed
// the copy. A copy with no note of its source is taken as the run's own.
func roundCopyFromOneOf(dir string, outputs []string) bool {
	path, err := containedElement(dir, decomposeOutputSourceName)
	if err != nil {
		return false
	}
	source, err := os.ReadFile(path) // #nosec G304 -- contained path under the daemon's own data folder
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return sessionIn(outputs, string(source))
}

// removePartialPlannerOutput deletes a planner output file that was cut off.
// The next planner for the same prompt writes to the same path, and the launcher
// reuses whatever it finds there instead of starting a session.
func removePartialPlannerOutput(prd *PRD, outputFile string) {
	if !strings.HasPrefix(filepath.Base(outputFile), ".decompose-output-") {
		return
	}
	if ClassifyPlannerOutput(readPlannerOutput(prd, outputFile)) != OutputPartial {
		return
	}
	if !filepath.IsAbs(outputFile) {
		if prd.ProjectDir == "" {
			return
		}
		outputFile = filepath.Join(prd.ProjectDir, outputFile)
	}
	if err := os.Remove(outputFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Printf("[autonomous] boot-resume: prd=%s: remove cut-off planner output: %v\n", prd.ID, err)
	}
}

// ingestRecoveredRound judges a recovered planner round on the boot-resume
// scan. It returns once the plan is stored or the attempt ended. When the checks
// ask for another round it returns errPlanningContinues at once and the loop
// goes on in the background: a new planner waits for the boot-resume scan to
// finish adopting live work, so the scan cannot wait for it.
func (a *API) ingestRecoveredRound(prdID, raw string) error {
	continuing := make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	a.execWG.Add(1)
	go func() {
		defer a.execWG.Done()
		done <- a.M.ingestPlannerRound(prdID, plannerRound{raw: raw}, func() {
			once.Do(func() { close(continuing) })
		})
	}()
	select {
	case err := <-done:
		return err
	case <-continuing:
		return errPlanningContinues
	}
}

// planReviewPendingSummary is the verdict text of a plan whose review has not
// finished.
const planReviewPendingSummary = "the plan review has not finished"

// resumePendingPlanReviews runs again every plan review a stop interrupted.
// The plan is stored and waits for approval, which is refused until a review has
// finished, so no planner runs again. The reviews wait for an operator pause to
// end, and WaitIdle ends the wait.
func (a *API) resumePendingPlanReviews() {
	for _, listed := range a.M.Store().ListPRDs() {
		id := listed.ID
		if a.M.closedToRecoveryID(id) || !a.M.planReviewPending(id) {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		key := "plan-review:" + id
		a.runMu.Lock()
		if a.runCancels == nil {
			a.runCancels = map[string]context.CancelFunc{}
		}
		a.runCancels[key] = cancel
		a.runMu.Unlock()
		a.execWG.Add(1)
		go func() {
			defer a.execWG.Done()
			defer func() {
				cancel()
				a.runMu.Lock()
				delete(a.runCancels, key)
				a.runMu.Unlock()
			}()
			if err := a.M.waitDirUnpaused(ctx, a.M.planDirOf(id)); err != nil {
				return
			}
			prd, ok := a.M.Store().GetPRD(id)
			if !ok || !a.M.planReviewPending(id) {
				return
			}
			fmt.Printf("[autonomous] boot-resume: prd=%s: running the interrupted plan review again\n", id)
			a.M.runPlanReview(prd, prd.Story, "restart")
		}()
	}
}

// planReviewPending reports whether prdID waits for approval on a plan whose
// review has not finished.
func (m *Manager) planReviewPending(prdID string) bool {
	prd, ok := m.store.GetPRD(prdID)
	if !ok {
		return false
	}
	pending := false
	m.store.WithLock(func() {
		pending = prd.Status == PRDNeedsReview && prd.PlanReview != nil && prd.PlanReview.Pending
	})
	return pending
}
