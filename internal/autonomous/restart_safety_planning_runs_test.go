// Two things a restart must never do to planning: store an earlier run's plan
// for a new run, and start a planner while the operator has paused the project.
package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pause"
)

func rsPlanNamed(task string) string {
	return strings.Replace(decomposeLintHookGoodPlanJSON, `"title":"Task"`, `"title":"`+task+`"`, 1)
}

// rsAwaitPlan waits for the background planning to end, then returns the saved
// plan. The record is only copied once nothing is writing it. Call it only with
// the pause off: WaitIdle ends the pause waits it can cancel.
func rsAwaitPlan(t *testing.T, m *Manager, api *API, id string) *PRD {
	t.Helper()
	if err := api.WaitIdle(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	got, ok := m.Store().SnapshotPRD(id)
	if !ok || got.Status != PRDNeedsReview {
		t.Fatalf("record = %+v, want it in needs_review", got)
	}
	return got
}

func rsFirstTask(p *PRD) string {
	if p == nil || len(p.Story) == 0 || len(p.Story[0].Tasks) == 0 {
		return ""
	}
	return p.Story[0].Tasks[0].Title
}

// rsDeliver does what a session planner does in production: the daemon records
// the session, the planner writes its output in the project folder, and the
// daemon moves it to the data folder.
func rsDeliver(t *testing.T, m *Manager, req DecomposeRequest, session, plan string) string {
	t.Helper()
	name := ".decompose-output-aaaaaaaaaaaaaaaa.json"
	if err := os.WriteFile(filepath.Join(req.ProjectDir, name), []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	req.OnPlannerSpawned(session, filepath.Join(req.ProjectDir, name))
	dir, err := ScratchDir(m.dataDir, req.PRDID)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := RelocateProjectFile(req.ProjectDir, name, dir, decomposeOutputName)
	if !ok {
		t.Fatal("the planner output was not moved to the data folder")
	}
	return got
}

func rsCopyPath(dataDir, prdID string) string {
	return filepath.Join(scratchRoot(dataDir), prdID, decomposeOutputName)
}

func rsReviewOK(context.Context, PlanReviewRequest) (PlanReviewVerdict, error) {
	return PlanReviewVerdict{Ok: true, Summary: "fine"}, nil
}

func rsReviewFixture(t *testing.T) (*Manager, *PRD, Config) {
	t.Helper()
	m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	c := m.Config()
	c.PlanReviewMode = PlanReviewModeWarn
	c.PlanCoverageCheck = "off"
	m.SetConfig(c)
	return m, prd, c
}

func rsBoot(t *testing.T, dataDir string, c Config, fn DecomposeFn) (*Manager, *API) {
	t.Helper()
	m, err := NewManager(dataDir, c, fn)
	if err != nil {
		t.Fatal(err)
	}
	m.SetDecomposeSessionsFn(func(string) []string { return nil })
	m.SetSessionKillerFn(func(string, string, string) error { return nil })
	m.SetPlanReview(rsReviewOK)
	api := NewAPI(m)
	drainOnCleanup(t, m, api)
	return m, api
}

// A restart during a plan review, then a new planning run for a changed spec
// that a second restart interrupts: the first run's plan must not come back.
func TestRestartDuringANewRunNeverStoresTheEarlierPlan(t *testing.T) {
	for _, variant := range []string{"killed before the new planner is recorded", "new planner ends without output"} {
		t.Run(variant, func(t *testing.T) {
			m, prd, c := rsReviewFixture(t)
			killInReview, killInRun2 := t.TempDir(), t.TempDir()
			m.decompose = func(req DecomposeRequest) (string, error) {
				return rsDeliver(t, m, req, "s1", rsPlanNamed("OLD-PLAN")), nil
			}
			m.SetPlanReview(func(ctx context.Context, r PlanReviewRequest) (PlanReviewVerdict, error) {
				rsCopyDir(t, m.dataDir, killInReview) // the daemon is killed here
				return rsReviewOK(ctx, r)
			})
			if _, err := m.Decompose(prd.ID); err != nil {
				t.Fatal(err)
			}

			m2, api2 := rsBoot(t, killInReview, c, nil)
			api2.resumeRunningPRDs()
			if err := api2.WaitIdle(10 * time.Second); err != nil { // the resumed plan review
				t.Fatal(err)
			}
			if m2.planReviewPending(prd.ID) {
				t.Fatal("the resumed plan review did not finish")
			}
			if _, err := m2.ResetToDraft(prd.ID, "operator"); err != nil {
				t.Fatal(err)
			}
			m2.Store().MutatePRD(prd.ID, func(p *PRD) bool { p.Spec = "a changed spec"; return true })
			m2.decompose = func(req DecomposeRequest) (string, error) {
				if variant == "new planner ends without output" {
					req.OnPlannerSpawned("s2", filepath.Join(req.ProjectDir, ".decompose-output-bbbbbbbbbbbbbbbb.json"))
				}
				rsCopyDir(t, m2.dataDir, killInRun2) // the daemon is killed here
				return rsPlanNamed("SECOND-PLAN"), nil
			}
			if _, err := m2.Decompose(prd.ID); err != nil {
				t.Fatal(err)
			}

			planner := &rsPlanner{replies: []func() (string, error){func() (string, error) { return rsPlanNamed("NEW-PLAN"), nil }}}
			m3, api3 := rsBoot(t, killInRun2, c, planner.fn)
			api3.resumeRunningPRDs()

			got := rsAwaitPlan(t, m3, api3, prd.ID)
			if task := rsFirstTask(got); task != "NEW-PLAN" {
				t.Fatalf("stored task = %q, want the new planner's plan: an earlier run's plan was stored for the changed spec", task)
			}
			if n := len(planner.calls()); n != 1 {
				t.Fatalf("planner calls = %d, want 1", n)
			}
		})
	}
}

// Once a plan is saved the run is over. A kill, or a clean stop that exits
// before the review returns, must leave nothing a later run could recover.
func TestSavedPlanKeepsNoPlannerRecordOrRoundCopy(t *testing.T) {
	for _, stop := range []string{"kill", "clean stop"} {
		t.Run(stop, func(t *testing.T) {
			m, prd, c := rsReviewFixture(t)
			atExit := t.TempDir()
			m.decompose = func(req DecomposeRequest) (string, error) {
				return rsDeliver(t, m, req, "s1", rsPlanNamed("OLD-PLAN")), nil
			}
			m.SetPlanReview(func(ctx context.Context, r PlanReviewRequest) (PlanReviewVerdict, error) {
				if stop == "clean stop" {
					m.BeginShutdown()
				}
				rsCopyDir(t, m.dataDir, atExit) // the process exits before the review returns
				return rsReviewOK(ctx, r)
			})
			if _, err := m.Decompose(prd.ID); err != nil {
				t.Fatal(err)
			}

			m2, _ := rsBoot(t, atExit, c, nil)
			got, _ := m2.Store().SnapshotPRD(prd.ID)
			if got.Status != PRDNeedsReview || rsFirstTask(got) != "OLD-PLAN" {
				t.Fatalf("status = %s task = %q, want the saved plan", got.Status, rsFirstTask(got))
			}
			if got.PlannerSessionID != "" || got.PlannerOutputFile != "" {
				t.Errorf("a saved plan keeps its planner record %q %q", got.PlannerSessionID, got.PlannerOutputFile)
			}
			if _, err := os.Stat(rsCopyPath(atExit, prd.ID)); !os.IsNotExist(err) {
				t.Errorf("a saved plan keeps its round copy (stat: %v)", err)
			}
		})
	}
}

// A new run clears what an earlier one left before it does anything else.
func TestPlanningRunStartClearsTheEarlierRecordAndCopy(t *testing.T) {
	for _, entry := range []string{"decompose", "streaming"} {
		t.Run(entry, func(t *testing.T) {
			m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
			rsInterrupted(t, m, prd, "", rsPlanNamed("OLD-PLAN"))
			m.Store().MutatePRD(prd.ID, func(p *PRD) bool { p.Status = PRDDraft; return true })
			var record string
			var copyErr error
			m.decompose = func(DecomposeRequest) (string, error) {
				p, _ := m.Store().SnapshotPRD(prd.ID)
				record = p.PlannerSessionID + p.PlannerOutputFile
				_, copyErr = os.Stat(rsCopyPath(m.dataDir, prd.ID))
				return decomposeLintHookGoodPlanJSON, nil
			}
			var err error
			if entry == "streaming" {
				_, err = m.DecomposeStreaming(prd.ID, nil)
			} else {
				_, err = m.Decompose(prd.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if record != "" {
				t.Errorf("the new run started with the earlier planner record %q", record)
			}
			if !os.IsNotExist(copyErr) {
				t.Errorf("the new run started with the earlier round copy (stat: %v)", copyErr)
			}
		})
	}
}

// A kill right after the new record is saved must not find the old copy.
func TestOldRoundCopyIsRemovedBeforeANewPlannerRecordIsSaved(t *testing.T) {
	m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	rsInterrupted(t, m, prd, "", rsPlanNamed("OLD-PLAN"))
	m.ClearPlannerSession(prd.ID)
	saw, present := false, false
	m.store.mutateSaveHook = func(p *PRD) {
		if p.PlannerSessionID == "s-new" {
			saw = true
			_, err := os.Stat(rsCopyPath(m.dataDir, prd.ID))
			present = err == nil
		}
	}

	m.RecordPlannerSession(prd.ID, "s-new", ".decompose-output-fedcba9876543210.json")

	if !saw {
		t.Fatal("the new record was not saved")
	}
	if present {
		t.Fatal("the new planner record was saved while the old round copy was still there")
	}
}

// 9.187.42 does not remove an old copy when it records a new planner, so after
// an upgrade a planning Automaton can carry a new record beside an old copy.
// Nothing says which run such a copy belongs to, so it is never used.
func TestRoundCopyLeftByAnOlderVersionIsNeverRecovered(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	planner.replies = []func() (string, error){func() (string, error) { return rsPlanNamed("NEW-PLAN"), nil }}
	dir, err := ScratchDir(m.dataDir, prd.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, decomposeOutputName), []byte(rsPlanNamed("OLD-PLAN")), 0o600); err != nil {
		t.Fatal(err)
	}
	// The record as 9.187.42 writes it: session and output file, nothing else.
	m.Store().MutatePRD(prd.ID, func(p *PRD) bool {
		p.Status = PRDPlanning
		p.PlannerSessionID = "gone"
		p.PlannerOutputFile = filepath.Join(p.ProjectDir, ".decompose-output-0123456789abcdef.json")
		return true
	})

	api.resumeRunningPRDs()

	got := rsAwaitPlan(t, m, api, prd.ID)
	if task := rsFirstTask(got); task != "NEW-PLAN" || len(planner.calls()) != 1 {
		t.Fatalf("stored task = %q planner calls = %d, want the plan of one new planner", task, len(planner.calls()))
	}
}

// rsPlannerOrWait polls until a planner started or the Automaton shows that it
// waits. It reads the one field under the lock.
func rsPlannerOrWait(t *testing.T, m *Manager, prd *PRD, planner *rsPlanner) {
	t.Helper()
	pollUntil(t, 10*time.Second, "a planner or the pause wait", func() bool {
		waiting := false
		m.store.WithLock(func() { waiting = prd.WaitReason != "" })
		return waiting || len(planner.calls()) > 0
	})
}

func rsPaused(t *testing.T, m *Manager) *pause.Store {
	t.Helper()
	ps := newPauseStore(t)
	m.SetPauseGate(ps)
	m.SetPauseWaitPoll(2 * time.Millisecond)
	if _, err := ps.Pause("global", "", "freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	return ps
}

// No planner starts while the operator pause is on, however the round that asks
// for one reached the daemon. After the resume exactly one runs.
func TestRestartStartsNoPlannerWhileThePauseIsOn(t *testing.T) {
	noOutput := &OneShotNoOutputError{Msg: "one-shot decompose session ended without output"}
	paths := []struct {
		name  string
		lint  string
		start func(m *Manager, api *API, prd *PRD) (wait func())
	}{
		{"recovered round the checks refuse", config.DecomposeLintModeEnforce, func(m *Manager, api *API, prd *PRD) func() {
			rsInterrupted(t, m, prd, "", decomposeLintHookBadPlanJSON)
			api.resumeRunningPRDs()
			return func() {}
		}},
		{"re-attached plan the checks refuse", config.DecomposeLintModeEnforce, func(m *Manager, _ *API, prd *PRD) func() {
			rsInterrupted(t, m, prd, "", "")
			done := make(chan struct{})
			go func() { defer close(done); _ = m.IngestPlannerOutput(prd.ID, decomposeLintHookBadPlanJSON) }()
			return func() { <-done }
		}},
		{"re-attached planner ends without output", config.DecomposeLintModeOff, func(m *Manager, _ *API, prd *PRD) func() {
			rsInterrupted(t, m, prd, "", "")
			done := make(chan struct{})
			go func() { defer close(done); m.FailPlanningReattach(prd.ID, noOutput) }()
			return func() { <-done }
		}},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			m, api, prd, planner := rsFixture(t, path.lint)
			ps := rsPaused(t, m)
			wait := path.start(m, api, prd)
			// Resume whatever happens, so no goroutine outlives a failed test.
			defer func() { _, _ = ps.Resume("global", "", "operator", ""); wait() }()

			// Either a planner starts (the defect) or the Automaton shows the wait.
			rsPlannerOrWait(t, m, prd, planner)
			time.Sleep(50 * time.Millisecond) // many pause polls
			if n := len(planner.calls()); n != 0 {
				t.Fatalf("%d planner(s) started while the operator pause was on", n)
			}
			if p, _ := m.Store().SnapshotPRD(prd.ID); p.Status != PRDPlanning {
				t.Fatalf("status = %s while paused, want planning", p.Status)
			}

			if _, err := ps.Resume("global", "", "operator", ""); err != nil {
				t.Fatal(err)
			}
			wait()
			got := rsAwaitPlan(t, m, api, prd.ID)
			if n := len(planner.calls()); n != 1 {
				t.Fatalf("planner calls after the resume = %d, want 1", n)
			}
			if got.AutoPlanStarts != 0 {
				t.Fatalf("automatic planning starts = %d after an accepted plan", got.AutoPlanStarts)
			}
		})
	}
}

// Cancelling while a recovered round waits for the pause ends the wait: no
// planner starts, and the plan the checks refused is not stored.
func TestCancelWhileARecoveredRoundWaitsForThePauseStoresNothing(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeEnforce)
	ps := rsPaused(t, m)
	defer func() { _, _ = ps.Resume("global", "", "operator", "") }()
	rsInterrupted(t, m, prd, "", decomposeLintHookBadPlanJSON)
	api.resumeRunningPRDs()
	rsPlannerOrWait(t, m, prd, planner)

	if err := api.Cancel(prd.ID); err != nil {
		t.Fatal(err)
	}
	if err := api.WaitIdle(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	got, _ := m.Store().SnapshotPRD(prd.ID)
	if got.Status != PRDCancelled || len(got.Story) != 0 {
		t.Fatalf("status = %s stories = %d, want cancelled with no plan", got.Status, len(got.Story))
	}
	if n := len(planner.calls()); n != 0 {
		t.Fatalf("planner calls = %d, want 0", n)
	}
}
