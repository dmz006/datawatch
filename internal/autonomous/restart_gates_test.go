package autonomous

// A restart or kill at each boundary between a verifier's verdict and the
// task's completion. The kill is deterministic: at the boundary the test copies
// the daemon's data folder, which is exactly what a killed daemon leaves on
// disk, and boots a second manager from the copy. The rule under test: after
// any restart a task is never counted complete while a required check has not
// finished, finished checks are not run again, and a block is never lost.

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pipeline"
)

type gatesRig struct {
	t          *testing.T
	cfg        Config
	dataDir    string
	project    string
	prdID      string
	guardrails []string

	mu       sync.Mutex
	spawns   int
	verifies int
	judged   map[string]int
	killed   string // data folder as the killed daemon left it

	// onSpawn is the fake worker's work; judge answers a guardrail call; verify
	// answers a verification. n counts this process's calls from 1.
	onSpawn func(n int)
	judge   func(g string, n int) GuardrailVerdict
	verdict func(n int) VerificationResult
	// wire configures every manager of the rig, before and after the kill.
	wire func(m *Manager)
}

func gatesConfig() Config {
	cfg := DefaultConfig()
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	cfg.AutoFixRetries = 2
	cfg.Automation.ProtectedPathsAction = config.ProtectedPathsActionOff
	cfg.Automation.RulesReviewSource = config.RulesReviewSourceWorktree
	return cfg
}

func newGatesRig(t *testing.T, cfg Config, project string, guardrails ...string) *gatesRig {
	t.Helper()
	return &gatesRig{
		t: t, cfg: cfg, dataDir: t.TempDir(), project: project, guardrails: guardrails,
		judged:  map[string]int{},
		judge:   func(string, int) GuardrailVerdict { return GuardrailVerdict{Outcome: "pass", Summary: "fine"} },
		verdict: func(int) VerificationResult { return VerificationResult{OK: true, Summary: "verified"} },
	}
}

// kill records the data folder as it is now, once.
func (r *gatesRig) kill() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.killed != "" {
		return
	}
	dst := r.t.TempDir()
	err := filepath.WalkDir(r.dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(r.dataDir, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close() //nolint:errcheck
		out, err := os.Create(filepath.Join(dst, rel))
		if err != nil {
			return err
		}
		defer out.Close() //nolint:errcheck
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		r.t.Errorf("copy data folder: %v", err)
	}
	r.killed = dst
}

func (r *gatesRig) manager(dir string) (*Manager, *API) {
	r.t.Helper()
	m, err := NewManager(dir, r.cfg, fakeDecompose)
	if err != nil {
		r.t.Fatalf("NewManager: %v", err)
	}
	m.SetGuardrail(func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		r.mu.Lock()
		r.judged[inv.Guardrail]++
		n := r.judged[inv.Guardrail]
		r.mu.Unlock()
		return r.judge(inv.Guardrail, n), nil
	})
	m.SetSessionAliveFn(func(string) bool { return false })
	// A finished worker leaves its completion line, as a real one does.
	m.SetSessionOutputFn(func(string) (string, bool) { return claudeCodeEchoedTask, true })
	if r.wire != nil {
		r.wire(m)
	}
	api := NewAPI(m)
	drainOnCleanup(r.t, m, api)
	return m, api
}

func (r *gatesRig) spawn(_ context.Context, _ SpawnRequest) (SpawnResult, error) {
	r.mu.Lock()
	r.spawns++
	n := r.spawns
	r.mu.Unlock()
	res := SpawnResult{SessionID: fmt.Sprintf("worker-%d", n)}
	if r.project != "" {
		if _, err := os.Stat(filepath.Join(r.project, ".git")); err == nil {
			res.PreTaskSHA = driftGit(r.t, r.project, "rev-parse", "HEAD")
			res.PreTaskDirtyFiles = CapturePreTaskDirtyFiles(context.Background(), r.project, nil)
		}
	}
	if r.onSpawn != nil {
		r.onSpawn(n)
	}
	return res, nil
}

func (r *gatesRig) verify(_ context.Context, _ *PRD, _ *Task) (VerificationResult, error) {
	r.mu.Lock()
	r.verifies++
	n := r.verifies
	r.mu.Unlock()
	return r.verdict(n), nil
}

// run runs a one-task Automaton to the end in the first daemon.
func (r *gatesRig) run(setup func(m *Manager, p *PRD)) {
	r.t.Helper()
	m, api := r.manager(r.dataDir)
	prd, err := m.CreatePRD("spec", r.project, "claude", "", EffortNormal)
	if err != nil {
		r.t.Fatalf("CreatePRD: %v", err)
	}
	r.prdID = prd.ID
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do it"}}}}); err != nil {
		r.t.Fatalf("SetStories: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.PerTaskGuardrails = r.guardrails
	off := false
	prd.ContentAutoFixEnabled = &off
	if setup != nil {
		setup(m, prd)
	}
	if err := m.Store().SavePRD(prd); err != nil {
		r.t.Fatalf("SavePRD: %v", err)
	}
	settlePRD(r.t, m, api, prd.ID, r.spawn, r.verify)
	if r.killed == "" {
		r.t.Fatal("the kill boundary was never reached")
	}
}

// restart boots a second daemon from what the kill left, with fresh call
// counts, runs the Automaton again and returns the task.
func (r *gatesRig) restart() Task {
	return r.restartPRD().Story[0].Tasks[0]
}

func (r *gatesRig) restartPRD() *PRD {
	r.t.Helper()
	r.mu.Lock()
	r.spawns, r.verifies, r.judged = 0, 0, map[string]int{}
	dir := r.killed
	r.mu.Unlock()
	m, api := r.manager(dir)
	m.reconcileStuckTasks()
	prd, ok := m.Store().GetPRD(r.prdID)
	if !ok {
		r.t.Fatal("the Automaton is gone after the restart")
	}
	m.resetInProgressTasksForResume(prd)
	return settlePRD(r.t, m, api, r.prdID, r.spawn, r.verify)
}

func (r *gatesRig) counts(t *testing.T, spawns, verifies int, judged map[string]int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.spawns != spawns {
		t.Errorf("after the restart: %d worker launch(es), want %d", r.spawns, spawns)
	}
	if r.verifies != verifies {
		t.Errorf("after the restart: the verifier ran %d time(s), want %d", r.verifies, verifies)
	}
	for g, want := range judged {
		if r.judged[g] != want {
			t.Errorf("after the restart: guardrail %s ran %d time(s), want %d", g, r.judged[g], want)
		}
	}
}

func blockVerdict() GuardrailVerdict {
	return GuardrailVerdict{Outcome: "block", Severity: "high", Summary: "would break production", Issues: []string{"bad"}}
}

// The verifier passed and a check after it is still running. The verdict must
// already be saved, so the verifier does not run again.
func TestRestartGates_VerdictSurvivesWhileACheckRuns(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a")
	r.judge = func(string, int) GuardrailVerdict {
		r.kill()
		return GuardrailVerdict{Outcome: "pass", Summary: "fine"}
	}
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Errorf("task = %s (%s), want completed", tk.Status, tk.Error)
	}
	r.counts(t, 0, 0, map[string]int{"check-a": 1})
}

// The first guardrail passed and the second is running. The task must not be
// stored complete: the second guardrail still runs and its block stands.
func TestRestartGates_LaterGuardrailAndItsBlockAreNotLost(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a", "check-b")
	r.judge = func(g string, _ int) GuardrailVerdict {
		if g == "check-b" {
			r.kill()
			return blockVerdict()
		}
		return GuardrailVerdict{Outcome: "pass", Summary: "fine"}
	}
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskBlocked {
		t.Errorf("task = %s, want blocked", tk.Status)
	}
	r.counts(t, 0, 0, map[string]int{"check-a": 0, "check-b": 1})
}

// killAfterVerdictSave kills right after the save that records the first
// guardrail verdict, before the executor acts on it.
func killAfterVerdictSave(r *gatesRig, m *Manager) {
	m.savePRDHook = func(p *PRD) error {
		err := m.store.SavePRD(p)
		for _, d := range p.Decisions {
			if d.Kind == "guardrail_verdict" {
				r.kill()
				break
			}
		}
		return err
	}
}

func TestRestartGates_RecordedBlockStands(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a")
	r.judge = func(string, int) GuardrailVerdict { return blockVerdict() }
	r.run(func(m *Manager, _ *PRD) { killAfterVerdictSave(r, m) })
	tk := r.restart()
	if tk.Status != TaskBlocked {
		t.Errorf("task = %s, want blocked", tk.Status)
	}
	if len(tk.Verdicts) != 1 || tk.Verdicts[0].Outcome != "block" {
		t.Errorf("task verdicts = %+v, want the one block", tk.Verdicts)
	}
	if tk.FailureReason == nil || tk.FailureReason.Source != "guardrail-task-block" {
		t.Errorf("failure reason = %+v", tk.FailureReason)
	}
	r.counts(t, 0, 0, map[string]int{"check-a": 0})
}

// A block that earns one automatic fix attempt: the restart must not turn it
// into a completed task, and the fix attempt still runs and is checked.
func TestRestartGates_AutoFixBlockStillGetsItsFixAttempt(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a")
	r.judge = func(_ string, n int) GuardrailVerdict {
		if r.killed == "" {
			return blockVerdict()
		}
		return GuardrailVerdict{Outcome: "pass", Summary: "fixed"}
	}
	r.run(func(m *Manager, p *PRD) {
		on := true
		p.ContentAutoFixEnabled = &on
		killAfterVerdictSave(r, m)
	})
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Errorf("task = %s (%s), want completed after the fix attempt", tk.Status, tk.Error)
	}
	r.counts(t, 1, 1, map[string]int{"check-a": 1})
}

// The first attempt passed the verifier and was rejected by a guardrail. While
// the fix attempt is being verified, the rejected attempt's passing verdict
// must not be what a restart completes the task from.
func TestRestartGates_RejectedAttemptsPassDoesNotCompleteTheNextOne(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a")
	r.judge = func(_ string, n int) GuardrailVerdict {
		if r.killed == "" && n == 1 {
			return blockVerdict()
		}
		return GuardrailVerdict{Outcome: "pass", Summary: "fixed"}
	}
	r.verdict = func(n int) VerificationResult {
		if n == 2 {
			r.kill()
		}
		return VerificationResult{OK: true, Summary: "verified"}
	}
	r.run(func(_ *Manager, p *PRD) {
		on := true
		p.ContentAutoFixEnabled = &on
	})
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Errorf("task = %s (%s), want completed", tk.Status, tk.Error)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.verifies != 1 || r.judged["check-a"] != 1 {
		t.Errorf("after the restart: verifier ran %d time(s) and the guardrail %d time(s); the new attempt needs one of each",
			r.verifies, r.judged["check-a"])
	}
}

// A failing verdict that was already booked as a failed attempt is not booked
// again, and the next attempt still runs.
func TestRestartGates_FailedAttemptIsBookedOnce(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir())
	r.verdict = func(n int) VerificationResult {
		if r.killed == "" && n == 1 {
			return VerificationResult{OK: false, Summary: "tests fail"}
		}
		return VerificationResult{OK: true, Summary: "verified"}
	}
	r.onSpawn = func(n int) {
		if n == 2 {
			r.kill()
		}
	}
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Errorf("task = %s (%s), want completed", tk.Status, tk.Error)
	}
	failed := 0
	for _, a := range tk.Attempts {
		if a.VerifierSummary == "tests fail" {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("the failed attempt is booked %d times, want 1", failed)
	}
}

// The next four tests save the Automaton while one of the daemon's checks is
// running, which a sibling task of the same Automaton does at any moment. The
// stored passing verdict must not complete the task past that check.

func siblingSaveAndKill(r *gatesRig, m *Manager) {
	p, ok := m.Store().GetPRD(r.prdID)
	if !ok {
		return
	}
	if err := m.Store().SavePRD(p); err != nil {
		r.t.Errorf("save: %v", err)
	}
	r.kill()
}

func verdictKnown(r *gatesRig, m *Manager) bool {
	known := false
	if p, ok := m.Store().GetPRD(r.prdID); ok {
		m.Store().WithLock(func() { known = p.Story[0].Tasks[0].Verification != nil })
	}
	return known
}

// killDuringGit kills during the first git call named verb that the daemon
// makes after the verdict.
func killDuringGit(r *gatesRig, verb string) func(m *Manager) {
	return func(m *Manager) {
		m.driftGit = func(ctx context.Context, dir string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == verb && verdictKnown(r, m) {
				siblingSaveAndKill(r, m)
			}
			return defaultDriftGitRunner(ctx, dir, args...)
		}
	}
}

func gatesRepo(t *testing.T) string {
	t.Helper()
	dir := driftTestRepo(t)
	driftWrite(t, dir, "base.txt", "1\n")
	driftWrite(t, dir, "pre.txt", "1\n")
	driftGit(t, dir, "add", "base.txt", "pre.txt")
	driftGit(t, dir, "commit", "-q", "-m", "base")
	return dir
}

func gatesCommit(t *testing.T, dir, name string) {
	t.Helper()
	driftWrite(t, dir, name, "worker\n")
	driftGit(t, dir, "add", name)
	driftGit(t, dir, "commit", "-q", "-m", "work "+name)
}

func TestRestartGates_ProtectedPathsCheckIsNotSkipped(t *testing.T) {
	cfg := gatesConfig()
	cfg.Automation.ProtectedPathsAction = config.ProtectedPathsActionBlock
	cfg.Automation.ProtectedPaths = []string{"guarded.txt"}
	repo := gatesRepo(t)
	r := newGatesRig(t, cfg, repo)
	r.onSpawn = func(int) { gatesCommit(t, repo, "guarded.txt") }
	r.wire = killDuringGit(r, "diff")
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskBlocked || !strings.HasPrefix(tk.Error, "protected_path_blocked: ") {
		t.Errorf("task = %s %q, want blocked by protected paths", tk.Status, tk.Error)
	}
	r.counts(t, 0, 0, nil)
}

func TestRestartGates_FileDriftCheckIsNotSkipped(t *testing.T) {
	repo := gatesRepo(t)
	driftWrite(t, repo, "pre.txt", "operator edit\n")
	r := newGatesRig(t, gatesConfig(), repo)
	r.onSpawn = func(int) {
		driftGit(t, repo, "add", "pre.txt")
		driftGit(t, repo, "commit", "-q", "-m", "sweep")
	}
	r.wire = killDuringGit(r, "log")
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskBlocked || !strings.HasPrefix(tk.Error, "foreign_file_drift: ") {
		t.Errorf("task = %s %q, want blocked by file drift", tk.Status, tk.Error)
	}
	r.counts(t, 0, 0, nil)
}

func TestRestartGates_QualityGateIsNotSkipped(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	// The confirming run executes only under an allowed project root.
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	red := pipeline.TestResult{PassCount: 1, FailCount: 1, TestsFound: 2, ExitCode: 1, FailedTests: []string{"TestX"},
		// The command the gate runs again to confirm the failure.
		Command: `printf -- '--- FAIL: TestX (0.00s)\n'; exit 1`}
	var gateMu sync.Mutex
	var first *Manager
	var next []pipeline.TestResult // answers before the tree turns red
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if len(next) > 0 {
			res := next[0]
			next = next[1:]
			return res
		}
		if first != nil {
			siblingSaveAndKill(r, first)
			first = nil
		}
		return red
	}
	next = []pipeline.TestResult{clean} // the first daemon's baseline
	r.run(func(m *Manager, _ *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
	})
	// The restarted daemon gets the same clean baseline, then the red tree.
	gateMu.Lock()
	next = []pipeline.TestResult{clean}
	gateMu.Unlock()
	tk := r.restart()
	if tk.Status != TaskFailed || !strings.HasPrefix(tk.Error, "gate_disagreement: ") {
		t.Errorf("task = %s %q, want failed by the quality gate", tk.Status, tk.Error)
	}
	r.counts(t, 0, 0, nil)
}

func TestRestartGates_UncommittedWorkCheckIsNotSkipped(t *testing.T) {
	repo := gatesRepo(t)
	r := newGatesRig(t, gatesConfig(), repo)
	r.onSpawn = func(int) { driftWrite(t, repo, "left-over.txt", "never committed\n") }
	r.wire = func(m *Manager) {
		killDuringGit(r, "status")(m)
		m.SetTaskCommit(func(context.Context, string, []string, string) (string, error) {
			return "", fmt.Errorf("commit refused")
		})
	}
	r.run(func(_ *Manager, p *PRD) {
		p.WriteDirs = []string{repo}
		p.Git = GitWorkflow{PushOnComplete: "never"}
		p.Story[0].Tasks[0].FilesPlanned = []string{"left-over.txt"}
	})
	tk := r.restart()
	if tk.Status == TaskCompleted {
		t.Errorf("task completed with uncommitted work")
	}
	if tk.UncommittedWork == nil {
		t.Errorf("no uncommitted-work hold recorded: status=%s error=%q", tk.Status, tk.Error)
	}
	r.counts(t, 0, 0, nil)
}

// An attempt booked as failed, found still verifying (or already in progress
// again on its old session), is requeued with its findings by both boot passes.
// Its passing verdict completes nothing.
func TestRestartGates_RejectedAttemptIsRequeuedWithItsFindings(t *testing.T) {
	passes := map[string]func(*Manager, *PRD){
		"resume":       func(m *Manager, p *PRD) { m.resetInProgressTasksForResume(p) },
		"daemon-start": func(m *Manager, _ *PRD) { m.reconcileStuckTasks() },
	}
	for name, boot := range passes {
		for _, status := range []TaskStatus{TaskVerifying, TaskInProgress} {
			t.Run(name+"/"+string(status), func(t *testing.T) {
				m, prd := verifyingBootManager(t, []Story{{Title: "s", Tasks: []Task{{
					Title: "t", Status: status, SessionID: "dead",
					Verification: &VerificationResult{OK: true},
					PostVerify:   &PostVerify{Rejected: true, RetryHint: "fix the finding"},
				}}}})
				m.SetSessionAliveFn(func(string) bool { return false })
				m.SetSessionOutputFn(func(string) (string, bool) { return claudeCodeEchoedTask, true })
				boot(m, prd)
				got, _ := m.Store().GetPRD(prd.ID)
				tk := got.Story[0].Tasks[0]
				if tk.Status != TaskPending || tk.PriorAttemptHint != "fix the finding" || tk.Verification != nil || tk.PostVerify != nil {
					t.Fatalf("task = %s hint=%q verification=%+v post_verify=%+v", tk.Status, tk.PriorAttemptHint, tk.Verification, tk.PostVerify)
				}
			})
		}
	}
}

// The worker finished and the daemon is killed while the verifier runs. The two
// checks that compare with a picture taken before the work must still compare
// with that picture after the restart.

func TestRestartGates_QualityGateKeepsItsBaselineFromBeforeTheWork(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	red := pipeline.TestResult{PassCount: 1, FailCount: 1, TestsFound: 2, ExitCode: 1, FailedTests: []string{"TestX"},
		// The command the gate runs again to confirm the failure.
		Command: `printf -- '--- FAIL: TestX (0.00s)\n'; exit 1`}
	var gateMu sync.Mutex
	broken := false
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if broken {
			return red
		}
		return clean
	}
	r.onSpawn = func(int) {
		gateMu.Lock()
		broken = true // the worker's change breaks a test
		gateMu.Unlock()
	}
	r.verdict = func(int) VerificationResult {
		r.kill()
		return VerificationResult{OK: true, Summary: "verified"}
	}
	r.run(nil)
	tk := r.restart()
	if tk.Status != TaskFailed || !strings.HasPrefix(tk.Error, "gate_disagreement: ") {
		t.Errorf("task = %s %q, want failed by the quality gate", tk.Status, tk.Error)
	}
	r.counts(t, 0, 1, nil)
}

func TestRestartGates_ReadOnlyCheckIsNotSkipped(t *testing.T) {
	repo := gatesRepo(t)
	r := newGatesRig(t, gatesConfig(), repo)
	r.onSpawn = func(int) { driftWrite(t, repo, "base.txt", "a read-only task wrote this\n") }
	r.verdict = func(int) VerificationResult {
		r.kill()
		return VerificationResult{OK: true, Summary: "verified"}
	}
	r.run(func(_ *Manager, p *PRD) {
		p.Story[0].Tasks[0].ReadOnly = true
		p.Story[0].Tasks[0].ReportPath = ".datawatch/reports/r.md"
	})
	tk := r.restart()
	if tk.Status != TaskFailed || !strings.Contains(tk.Error, "read-only task changed the tree") {
		t.Errorf("task = %s %q, want failed by the read-only check", tk.Status, tk.Error)
	}
	r.counts(t, 0, 1, nil)
}
