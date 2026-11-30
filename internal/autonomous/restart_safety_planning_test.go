// A daemon restart at any moment during Claude or pi planning: an interrupted
// planning run is carried on or started again, nothing is failed or redone
// because of the restart, and a partial or unchecked plan is never saved as a
// plan that can be implemented.
//
// The first test is the failure seen on 2026-11-19: with the decompose lint in
// enforce mode and one Claude slot, three Automata had finished a planner round
// and were waiting to start the next one when the daemon restarted. Their
// planner output had already been moved out of the project folder, so all three
// were planned again from the first round.
package autonomous

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// rsPlanner is a fake session planner: it answers each call with the next
// scripted reply and keeps the prompts it was given.
type rsPlanner struct {
	mu      sync.Mutex
	specs   []string
	replies []func() (string, error)
}

func (p *rsPlanner) fn(req DecomposeRequest) (string, error) {
	p.mu.Lock()
	n := len(p.specs)
	p.specs = append(p.specs, req.Spec)
	var reply func() (string, error)
	if len(p.replies) > 0 {
		if n >= len(p.replies) {
			n = len(p.replies) - 1
		}
		reply = p.replies[n]
	}
	p.mu.Unlock()
	if reply == nil {
		return decomposeLintHookGoodPlanJSON, nil
	}
	return reply()
}

func (p *rsPlanner) calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.specs...)
}

func rsFixture(t *testing.T, lintMode string) (*Manager, *API, *PRD, *rsPlanner) {
	t.Helper()
	m, api, _, _ := apiFixture(t)
	c := m.Config()
	c.DecomposeLint = config.DecomposeLintConfig{Mode: lintMode, MaxRetries: 2}
	m.SetConfig(c)
	p := &rsPlanner{}
	m.decompose = p.fn
	prd, err := m.CreatePRD("decompose the ship-it feature", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	m.SetDecomposeSessionsFn(func(string) []string { return nil })
	m.SetSessionKillerFn(func(string, string, string) error { return nil })
	return m, api, prd, p
}

// rsInterrupted leaves prd as a restart finds it: in planning, with a recorded
// planner session that is gone. projectOutput is the planner's output file in
// the project folder ("" when the daemon had already moved it away) and consumed
// is the copy the daemon keeps under its data folder ("" when no round finished).
func rsInterrupted(t *testing.T, m *Manager, prd *PRD, projectOutput, consumed string) string {
	t.Helper()
	out := filepath.Join(prd.ProjectDir, ".decompose-output-0123456789abcdef.json")
	if projectOutput != "" {
		if err := os.WriteFile(out, []byte(projectOutput), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if consumed != "" {
		dir, err := ScratchDir(m.dataDir, prd.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, decomposeOutputName), []byte(consumed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.Store().MutatePRD(prd.ID, func(p *PRD) bool {
		p.Status = PRDPlanning
		p.PlannerSessionID = "gone"
		p.PlannerOutputFile = out
		p.PlannerRunOwnsCopy = true // set with the first planner record of a run of this version
		return true
	})
	return out
}

func rsWaitStatus(t *testing.T, m *Manager, id string, want PRDStatus) *PRD {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, _ := m.prdStatusOf(id)
		if st == want {
			p, _ := m.Store().SnapshotPRD(id)
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %s, want %s", st, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const rsFeedbackMarker = "Plan check findings from the previous plan"

func TestRestartBetweenPlannerRoundsRunsOnlyTheNextRound(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeEnforce)
	rsInterrupted(t, m, prd, "", decomposeLintHookBadPlanJSON)

	api.resumeRunningPRDs()

	rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	calls := planner.calls()
	if len(calls) != 1 {
		t.Fatalf("planner calls after the restart = %d, want 1 (only the round that had not run)", len(calls))
	}
	if !strings.Contains(calls[0], rsFeedbackMarker) {
		t.Fatalf("the planner was started again from the first round: its prompt carries no findings from the finished round")
	}
}

func TestRestartAfterTheLastRoundWasConsumedStoresItWithoutAPlanner(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeShadow)
	rsInterrupted(t, m, prd, "", decomposeLintHookGoodPlanJSON)

	api.resumeRunningPRDs()

	got := rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	if n := len(planner.calls()); n != 0 {
		t.Fatalf("planner calls = %d, want 0: the finished plan was on disk", n)
	}
	if len(got.Story) == 0 {
		t.Fatal("the recovered plan has no stories")
	}
}

func TestReattachedPlanThatNeedsALintRoundRunsIt(t *testing.T) {
	m, _, prd, planner := rsFixture(t, config.DecomposeLintModeEnforce)
	rsInterrupted(t, m, prd, "", "")

	if err := m.IngestPlannerOutput(prd.ID, decomposeLintHookBadPlanJSON); err != nil {
		t.Fatalf("IngestPlannerOutput: %v", err)
	}

	got := rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	calls := planner.calls()
	if len(calls) != 1 || !strings.Contains(calls[0], rsFeedbackMarker) {
		t.Fatalf("a plan that failed the lint was kept without its re-plan round: planner calls = %d", len(calls))
	}
	if _, bad := lintHookFindingRule(got.DecomposeLint.Findings, "runs_hosting_cli"); bad {
		t.Fatal("the stored plan is the one the lint refused")
	}
}

func TestReattachedPlanThatFailsAPlanCheckIsPlannedAgainNotFailed(t *testing.T) {
	m, _, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	rsInterrupted(t, m, prd, "", "")
	const unresolvable = `{"title":"T","stories":[{"title":"S","tasks":[{"title":"Task","spec":"do it","depends_on":["no such task"]}]}]}`

	_ = m.IngestPlannerOutput(prd.ID, unresolvable)

	rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	calls := planner.calls()
	if len(calls) != 1 || !strings.Contains(calls[0], "Your previous attempt failed") {
		t.Fatalf("planner calls = %d, want one guided retry", len(calls))
	}
}

func TestReattachedPlannerThatEndsWithoutOutputIsReplaced(t *testing.T) {
	m, _, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	rsInterrupted(t, m, prd, "", "")

	m.FailPlanningReattach(prd.ID, &OneShotNoOutputError{Msg: "one-shot decompose session ended without output"})

	rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	if n := len(planner.calls()); n != 1 {
		t.Fatalf("planner calls = %d, want the one fresh session a planner without a restart gets", n)
	}
}

// rsCopyDir copies a data folder, which is what a kill at that moment leaves.
func rsCopyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o750)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o600)
	})
	if err != nil {
		t.Fatalf("copy data dir: %v", err)
	}
}

func TestKillDuringPlanReviewLeavesNoApprovableUncheckedPlan(t *testing.T) {
	m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	c := m.Config()
	c.PlanReviewMode = PlanReviewModeWarn
	c.PlanCoverageCheck = "off" // only the plan review may refuse an approval here
	m.SetConfig(c)
	atKill := t.TempDir()
	var approveDuringReview error
	m.SetPlanReview(func(_ context.Context, _ PlanReviewRequest) (PlanReviewVerdict, error) {
		rsCopyDir(t, m.dataDir, atKill) // the daemon is killed here
		_, approveDuringReview = m.Approve(prd.ID, "operator", "while the review runs")
		return PlanReviewVerdict{Ok: true, Summary: "fine"}, nil
	})
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatal(err)
	}
	if approveDuringReview == nil {
		t.Error("a plan was approved while its review had not finished")
	}

	// The next daemon starts from what the killed one had on disk.
	m2, err := NewManager(atKill, c, func(DecomposeRequest) (string, error) {
		t.Error("the finished planner must not run again: only the review was interrupted")
		return decomposeLintHookGoodPlanJSON, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	reviews := make(chan struct{}, 4)
	m2.SetPlanReview(func(_ context.Context, _ PlanReviewRequest) (PlanReviewVerdict, error) {
		reviews <- struct{}{}
		<-release
		return PlanReviewVerdict{Ok: true, Summary: "fine"}, nil
	})
	api2 := NewAPI(m2)
	drainOnCleanup(t, m2, api2)
	if st, _ := m2.prdStatusOf(prd.ID); st == PRDNeedsReview {
		if _, err := m2.Approve(prd.ID, "operator", "right after the restart"); err == nil {
			t.Fatal("after a kill during the plan review the unchecked plan can be approved and implemented")
		}
	}

	api2.resumeRunningPRDs()

	select {
	case <-reviews:
	case <-time.After(10 * time.Second):
		t.Fatal("the interrupted plan review was not run again after the restart")
	}
	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err = m2.Approve(prd.ID, "operator", "after the review"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("approve after the re-run review: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRestartDoesNotReuseAHalfWrittenPlan(t *testing.T) {
	m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	out := rsInterrupted(t, m, prd, `{"title":"T","stories":[{"title":"S","tasks":[{"ti`, "")
	left := make(chan bool, 1)
	m.decompose = func(DecomposeRequest) (string, error) {
		// The session launcher reuses any output file already at this path.
		_, err := os.Stat(out)
		left <- err == nil
		return decomposeLintHookGoodPlanJSON, nil
	}

	api.resumeRunningPRDs()

	rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	if <-left {
		t.Fatal("the half-written output of the interrupted planner was still there for the new run to reuse")
	}
}

func TestRestartsNeverUseUpTheAutomaticPlanningLimit(t *testing.T) {
	m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	hooks := api.productionPlanningResumeHooks()
	var refused error
	hooks.startDecompose = func(id string) {
		p, _ := m.Store().GetPRD(id)
		// The engine start the restart makes; the daemon is restarted again
		// before this planner delivers.
		if err := m.gateAutomaticPlanning(p); err != nil {
			refused = err
			return
		}
		m.endEnginePlan(id)
	}
	rsInterrupted(t, m, prd, "", "")
	p, _ := m.Store().GetPRD(prd.ID)
	if err := m.gateAutomaticPlanning(p); err != nil { // the first, ordinary engine start
		t.Fatal(err)
	}
	m.endEnginePlan(prd.ID)

	for boot := 1; boot <= 6; boot++ {
		rsInterrupted(t, m, prd, "", "")
		p, _ = m.Store().GetPRD(prd.ID)
		api.bootResumePlanningWith(p, hooks)
		if refused != nil {
			t.Fatalf("restart %d left the Automaton waiting for a person: %v", boot, refused)
		}
	}
	if st, _ := m.prdStatusOf(prd.ID); st != PRDPlanning {
		t.Fatalf("status = %s, want planning", st)
	}
}

func TestPlannerLaunchRefusedByAStoppingDaemonIsNotAFailure(t *testing.T) {
	m, _, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	planner.replies = []func() (string, error){func() (string, error) {
		m.RecordPlannerSession(prd.ID, "earlier", ".decompose-output-x.json")
		return "", session.ErrDaemonDraining
	}}

	if _, err := m.Decompose(prd.ID); err == nil {
		t.Fatal("want the refusal back")
	}

	got, _ := m.Store().SnapshotPRD(prd.ID)
	if got.Status != PRDPlanning || got.LastDecomposeFailure != nil || len(got.RetryCountsByCategory) != 0 {
		t.Fatalf("a stop booked a planning failure: status=%s failure=%+v budget=%v", got.Status, got.LastDecomposeFailure, got.RetryCountsByCategory)
	}
	if got.PlannerSessionID != "earlier" {
		t.Fatalf("the planner record was dropped (%q), so the next start cannot recover the finished round", got.PlannerSessionID)
	}
	if n := len(planner.calls()); n != 1 {
		t.Fatalf("planner calls = %d, want 1", n)
	}
}

func TestLintRoundRefusedByAStoppingDaemonStoresNoPlan(t *testing.T) {
	m, _, prd, planner := rsFixture(t, config.DecomposeLintModeEnforce)
	planner.replies = []func() (string, error){
		func() (string, error) { return decomposeLintHookBadPlanJSON, nil },
		func() (string, error) { return "", session.ErrDaemonDraining },
	}

	_, _ = m.Decompose(prd.ID)

	got, _ := m.Store().SnapshotPRD(prd.ID)
	if got.Status != PRDPlanning || len(got.Story) != 0 {
		t.Fatalf("the plan the lint refused was saved because the daemon was stopping: status=%s stories=%d", got.Status, len(got.Story))
	}
}

func TestAnEarlierRunsPlanIsNeverRecovered(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	rsInterrupted(t, m, prd, "", decomposeLintHookGoodPlanJSON)
	m.ClearPlannerSession(prd.ID) // that run ended; its copy stayed behind
	m.RecordPlannerSession(prd.ID, "gone", ".decompose-output-fedcba9876543210.json")

	api.resumeRunningPRDs()

	rsWaitStatus(t, m, prd.ID, PRDNeedsReview)
	if n := len(planner.calls()); n != 1 {
		t.Fatalf("planner calls = %d, want 1: the new run's planner never delivered, so it is started again", n)
	}
}

// The plan review is a judge session that outlives the daemon. Boot must adopt
// it while the review is pending: ending it runs the review a second time.
func TestRestartAdoptsTheRunningPlanReview(t *testing.T) {
	m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	p, ok := m.store.GetPRD(prd.ID)
	if !ok {
		t.Fatal("no PRD")
	}
	p.Status = PRDNeedsReview
	p.PlanReview = &PlanReviewVerdict{Pending: true, Mode: PlanReviewModeWarn, Summary: planReviewPendingSummary}
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	unit := "plan-review-" + prd.ID

	host := &fakeJudgeHost{live: []JudgeSession{{ID: "review-sess", UnitID: unit, Started: time.Now()}}}
	acts := m.ReconcileJudges(host)
	if len(acts) != 1 || acts[0].Kind != judgeActionAdopt {
		t.Fatalf("a pending plan review must be adopted, got %+v", acts)
	}

	// With the review finished the same session is left over, and is ended.
	p.PlanReview = &PlanReviewVerdict{Ok: true}
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	host = &fakeJudgeHost{live: []JudgeSession{{ID: "review-sess", UnitID: unit, Started: time.Now()}}}
	acts = m.ReconcileJudges(host)
	if len(acts) != 1 || acts[0].Kind != judgeActionEnd {
		t.Fatalf("a finished plan review's leftover session must be ended, got %+v", acts)
	}
}
