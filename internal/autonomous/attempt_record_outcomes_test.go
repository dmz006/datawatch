// Source for every test here: docs/howto/failed-attempt-cost.md, "Reading the attempt record".
package autonomous

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pipeline"
)

type outcomeRun struct {
	cfg    func(*Config)
	dir    string
	task   Task
	prd    func(*PRD)
	setup  func(*Manager)
	spawn  func(n int) SpawnResult
	verify func(n int, m *Manager, prd *PRD, t *Task) (VerificationResult, error)
}

func (o outcomeRun) run(t *testing.T) (*Task, int) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.AutoFixRetries = 2
	if o.cfg != nil {
		o.cfg(&cfg)
	}
	m, err := NewManager(t.TempDir(), cfg, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer m.Stop()
	allowTempProjectRoots(m)
	if o.setup != nil {
		o.setup(m)
	}
	dir := o.dir
	if dir == "" {
		dir = t.TempDir()
	}
	prd, err := m.CreatePRD("attempt outcomes", dir, "opencode", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	task := o.task
	task.Title, task.Spec = "one task", "do it"
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{task}}}); err != nil {
		t.Fatalf("SetStories: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	if o.prd != nil {
		o.prd(prd)
	}
	prd.Status = PRDApproved
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	spawns, verifies := 0, 0
	spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
		spawns++
		res := SpawnResult{}
		if o.spawn != nil {
			res = o.spawn(spawns)
		}
		res.SessionID = "sess-outcome"
		return res, nil
	}
	verify := func(_ context.Context, p *PRD, tk *Task) (VerificationResult, error) {
		verifies++
		if o.verify == nil {
			return VerificationResult{OK: true, Summary: "ok"}, nil
		}
		return o.verify(verifies, m, p, tk)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := m.Run(ctx, prd.ID, spawn, verify); err != nil {
		t.Logf("Run returned: %v", err)
	}
	got, ok := m.Store().GetPRD(prd.ID)
	if !ok {
		t.Fatal("PRD gone after Run")
	}
	return &got.Story[0].Tasks[0], spawns
}

type outcomeWant struct{ outcome, check, end string }

func assertAttempts(t *testing.T, task *Task, want ...outcomeWant) {
	t.Helper()
	var got []outcomeWant
	for _, a := range task.Attempts {
		got = append(got, outcomeWant{a.Outcome, a.FailedCheck, a.EndReason})
		if a.Kind != taskAttemptKind(task) {
			t.Errorf("attempt %d kind = %q, want %q", a.Number, a.Kind, taskAttemptKind(task))
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("attempts (outcome, failed_check, end_reason) = %v, want %v (task %s: %s)", got, want, task.Status, task.Error)
	}
}

var passedWant = outcomeWant{"passed", "", "completed"}

func TestAttemptRecordPassAtFirstTry(t *testing.T) {
	task, _ := outcomeRun{task: Task{FilesPlanned: []string{"docs/a.md"}}}.run(t)
	assertAttempts(t, task, passedWant)
	a := task.Attempts[0]
	if a.Kind != "docs" || a.FailureCategory != "" || a.FailureSummary != "" || a.SessionID != "sess-outcome" {
		t.Fatalf("passed record = %+v", a)
	}
	if task.AttemptsTotal != 1 || task.EscalationFailures != 0 || task.AttemptNotBefore != nil {
		t.Fatalf("a passed record moved a counter: total=%d failures=%d notBefore=%v", task.AttemptsTotal, task.EscalationFailures, task.AttemptNotBefore)
	}
}

func TestAttemptRecordFailThenPass(t *testing.T) {
	task, _ := outcomeRun{verify: func(n int, _ *Manager, _ *PRD, _ *Task) (VerificationResult, error) {
		return VerificationResult{OK: n > 1, Summary: "judged"}, nil
	}}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "verifier", "verifier_failed"}, passedWant)
}

func TestAttemptRecordScriptVerdict(t *testing.T) {
	task, _ := outcomeRun{verify: func(n int, _ *Manager, _ *PRD, _ *Task) (VerificationResult, error) {
		if n == 1 {
			return VerificationResult{Summary: "script exited 1", Check: "verification_script"}, nil
		}
		return VerificationResult{OK: true, Summary: "ok"}, nil
	}}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "verification_script", "verifier_failed"}, passedWant)
}

func TestAttemptRecordNoRetryHoldNamesTheCheck(t *testing.T) {
	task, _ := outcomeRun{
		cfg: func(c *Config) {
			c.FailureEscalation = FailureEscalationPolicy{Enabled: escalationOn(true), MaxFailures: 9}
			c.AutoFixRetries = 8
		},
		task: Task{FilesPlanned: []string{"a.go"}},
		verify: func(int, *Manager, *PRD, *Task) (VerificationResult, error) {
			return VerificationResult{Summary: "the same failure", Check: "verification_script"}, nil
		},
	}.run(t)
	if task.Status != TaskReviewNeeded || len(task.Attempts) == 0 {
		t.Fatalf("task = %s with %d attempts, want a hold", task.Status, len(task.Attempts))
	}
	last := task.Attempts[len(task.Attempts)-1]
	if last.NoRetryReason == "" || last.FailedCheck != "verification_script" {
		t.Fatalf("no-retry record = %+v", last)
	}
}

func TestAttemptRecordStallHasNoCheck(t *testing.T) {
	task, _ := outcomeRun{verify: func(n int, _ *Manager, _ *PRD, _ *Task) (VerificationResult, error) {
		if n == 1 {
			return VerificationResult{}, ErrWorkerStalled
		}
		return VerificationResult{OK: true, Summary: "ok"}, nil
	}}.run(t)
	assertAttempts(t, task, outcomeWant{"stalled", "", "stalled"}, passedWant)
}

func guardrailRun(category string, blockFirstOnly bool) outcomeRun {
	calls := 0
	return outcomeRun{
		cfg: func(c *Config) {
			c.PerTaskGuardrails = []string{"release-readiness"}
			c.VerificationModel = "ollama/qwen3.8:27b"
		},
		setup: func(m *Manager) {
			m.SetGuardrail(func(context.Context, GuardrailInvocation) (GuardrailVerdict, error) {
				calls++
				if blockFirstOnly && calls > 1 {
					return GuardrailVerdict{Outcome: "pass"}, nil
				}
				return GuardrailVerdict{Outcome: "block", Category: category, Summary: "not ready"}, nil
			})
		},
	}
}

func TestAttemptRecordGuardrailBlock(t *testing.T) {
	task, spawns := guardrailRun("policy", false).run(t)
	if task.Status != TaskBlocked || spawns != 1 {
		t.Fatalf("task = %s after %d spawns, want blocked after 1", task.Status, spawns)
	}
	assertAttempts(t, task, outcomeWant{"failed", "guardrail:release-readiness", "check_refused"})
	if task.EscalationFailures != 0 || task.AttemptNotBefore != nil {
		t.Fatalf("a block record moved a counter: failures=%d notBefore=%v", task.EscalationFailures, task.AttemptNotBefore)
	}
}

func TestAttemptRecordGuardrailFixThenPass(t *testing.T) {
	task, _ := guardrailRun("", true).run(t)
	assertAttempts(t, task, outcomeWant{"failed", "guardrail:release-readiness", "verifier_failed"}, passedWant)
}

func TestAttemptRecordQualityGateBlock(t *testing.T) {
	dir := goModuleFixture(t)
	task, _ := outcomeRun{
		dir: dir,
		cfg: func(c *Config) { c.GateDisagreement = "block" },
		prd: func(p *PRD) {
			p.QualityGates = &pipeline.QualityGateConfig{Enabled: true, TestCommand: "go test ./...", Timeout: 60}
		},
		spawn: func(int) SpawnResult { breakProject(t, dir, "broken_test.go"); return SpawnResult{} },
	}.run(t)
	if task.Status != TaskFailed {
		t.Fatalf("task = %s (%s), want failed by the gate", task.Status, task.Error)
	}
	assertAttempts(t, task, outcomeWant{"failed", "quality_gate", "check_refused"})
}

func TestAttemptRecordQualityGateRegressionRetry(t *testing.T) {
	dir := goModuleFixture(t)
	task, _ := outcomeRun{
		dir: dir,
		cfg: func(c *Config) {
			c.AutoFixRetries = 0
			c.FailureEscalation = FailureEscalationPolicy{Enabled: escalationOn(false)}
		},
		prd: func(p *PRD) {
			p.QualityGates = &pipeline.QualityGateConfig{Enabled: true, TestCommand: "go test ./...", Timeout: 60, BlockOnRegression: true}
		},
		spawn: func(int) SpawnResult { breakProject(t, dir, "broken_test.go"); return SpawnResult{} },
	}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "quality_gate", "verifier_failed"})
}

func protectedRun(t *testing.T, action string) outcomeRun {
	t.Helper()
	dir := driftTestRepo(t)
	driftWrite(t, dir, "AGENT.md", "rules\n")
	driftGit(t, dir, "add", "AGENT.md")
	driftGit(t, dir, "commit", "-q", "-m", "base")
	base := driftGit(t, dir, "rev-parse", "HEAD")
	return outcomeRun{
		dir: dir,
		cfg: func(c *Config) { *c = withProtected(*c, []string{"AGENT.md"}, action) },
		spawn: func(int) SpawnResult {
			driftWrite(t, dir, "AGENT.md", "other rules\n")
			driftGit(t, dir, "commit", "-q", "-am", "worker")
			return SpawnResult{PreTaskSHA: base}
		},
	}
}

func TestAttemptRecordProtectedPathsBlock(t *testing.T) {
	task, _ := protectedRun(t, config.ProtectedPathsActionBlock).run(t)
	assertAttempts(t, task, outcomeWant{"failed", "protected_paths", "check_refused"})
}

func TestAttemptRecordProtectedPathsHold(t *testing.T) {
	task, _ := protectedRun(t, config.ProtectedPathsActionHold).run(t)
	if task.Status == TaskCompleted {
		t.Fatalf("task completed, want it held")
	}
	assertAttempts(t, task, outcomeWant{"failed", "protected_paths", "check_refused"})
}

func TestAttemptRecordFileDriftBlock(t *testing.T) {
	dir := driftTestRepo(t)
	driftWrite(t, dir, "pre.txt", "1\n")
	driftGit(t, dir, "add", "pre.txt")
	driftGit(t, dir, "commit", "-q", "-m", "base")
	base := driftGit(t, dir, "rev-parse", "HEAD")
	driftWrite(t, dir, "pre.txt", "operator edit\n")
	task, _ := outcomeRun{
		dir:  dir,
		task: Task{FilesPlanned: []string{"own.txt"}},
		spawn: func(int) SpawnResult {
			dirty := CapturePreTaskDirtyFiles(context.Background(), dir, nil)
			driftGit(t, dir, "commit", "-q", "-am", "worker sweeps pre.txt in")
			return SpawnResult{PreTaskSHA: base, PreTaskDirtyFiles: dirty}
		},
	}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "file_drift", "check_refused"})
}

func TestAttemptRecordUndeclaredEditBlock(t *testing.T) {
	dir := driftTestRepo(t)
	driftWrite(t, dir, "a.go", "package main\n")
	driftGit(t, dir, "add", "a.go")
	driftGit(t, dir, "commit", "-q", "-m", "base")
	base := driftGit(t, dir, "rev-parse", "HEAD")
	task, _ := outcomeRun{
		dir:  dir,
		cfg:  func(c *Config) { c.UndeclaredEditMode = "block" },
		task: Task{FilesPlanned: []string{"a.go"}},
		spawn: func(int) SpawnResult {
			workerCommit(t, dir)
			return SpawnResult{PreTaskSHA: base}
		},
	}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "file_drift", "check_refused"})
}

func TestAttemptRecordSetupFault(t *testing.T) {
	task, _ := outcomeRun{verify: func(int, *Manager, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{Summary: "script is missing", Category: "setup"}, nil
	}}.run(t)
	if task.Status != TaskBlocked {
		t.Fatalf("task = %s, want blocked", task.Status)
	}
	assertAttempts(t, task, outcomeWant{"failed", "", "setup_fault"})
}

func TestAttemptRecordVerifierError(t *testing.T) {
	task, _ := outcomeRun{verify: func(int, *Manager, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{}, errors.New("verifier backend rejected the request")
	}}.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "", "task_stopped"})
}

func TestAttemptRecordCancelledWithoutStoppingTheExecutor(t *testing.T) {
	task, _ := outcomeRun{verify: func(_ int, m *Manager, _ *PRD, tk *Task) (VerificationResult, error) {
		m.Store().WithLock(func() { tk.Status = TaskCancelled })
		return VerificationResult{}, errCancelledWhileWaiting
	}}.run(t)
	assertAttempts(t, task, outcomeWant{"cancelled", "", "task_cancelled"})
}

func storedTask(t *testing.T, m *Manager, task Task) *PRD {
	t.Helper()
	prd, err := m.CreatePRD("attempt outcomes after a restart", t.TempDir(), "opencode", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	task.Title, task.Spec = "one task", "do it"
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{task}}}); err != nil {
		t.Fatalf("SetStories: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDRunning
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	return prd
}

func launchedTask(status TaskStatus) Task {
	started := time.Now().Add(-time.Minute)
	return Task{Status: status, SessionID: "sess-gone", StartedAt: &started, AttemptsTotal: 1}
}

func restartManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(m.Stop)
	m.SetSessionAliveFn(func(string) bool { return false })
	return m
}

func TestAttemptRecordWorkerLostAtBootResume(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskInProgress))
	m.resetInProgressTasksForResume(prd)
	task := &prd.Story[0].Tasks[0]
	if task.Status != TaskPending {
		t.Fatalf("task = %s, want pending", task.Status)
	}
	assertAttempts(t, task, outcomeWant{"cancelled", "", "worker_lost"})
	if task.Attempts[0].SessionID != "sess-gone" || task.EscalationFailures != 0 {
		t.Fatalf("record = %+v, failures = %d", task.Attempts[0], task.EscalationFailures)
	}
}

func TestAttemptRecordWorkerLostAtBootReconcile(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskInProgress))
	m.reconcileStuckTasks()
	got, _ := m.Store().GetPRD(prd.ID)
	task := &got.Story[0].Tasks[0]
	if task.Status != TaskPending {
		t.Fatalf("task = %s, want pending", task.Status)
	}
	assertAttempts(t, task, outcomeWant{"cancelled", "", "worker_lost"})
}

func TestAttemptRecordInterruptedLaunchIsNotRecordedAgainAsLost(t *testing.T) {
	m := restartManager(t)
	lt := launchedTask(TaskInProgress)
	lt.Attempts = []TaskAttempt{{Number: 1, Kind: "note", Outcome: "cancelled", EndReason: "daemon_restart", SessionID: "sess-gone", EndedAt: time.Now()}}
	prd := storedTask(t, m, lt)
	m.resetInProgressTasksForResume(prd)
	assertAttempts(t, &prd.Story[0].Tasks[0], outcomeWant{"cancelled", "", "daemon_restart"})
}

func TestAttemptRecordStartFailedAtBoot(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskInProgress))
	task := &prd.Story[0].Tasks[0]
	m.resetStartFailedAtBoot(task, nil, "test", "bare shell")
	assertAttempts(t, task, outcomeWant{"failed", "", "task_stopped"})
}

func TestAttemptRecordCompletedFromStoredVerdictAtBoot(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskVerifying))
	if !m.ConsumeVerifierResult(prd.ID, prd.Story[0].Tasks[0].ID, VerificationResult{OK: true, Summary: "ok"}) {
		t.Fatal("verdict was not consumed")
	}
	task := &prd.Story[0].Tasks[0]
	assertAttempts(t, task, passedWant)
	if task.Attempts[0].SessionID != "sess-gone" {
		t.Fatalf("record = %+v", task.Attempts[0])
	}
}

func TestAttemptRecordFailedVerdictConsumedAfterRestart(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskVerifying))
	if !m.ConsumeVerifierResult(prd.ID, prd.Story[0].Tasks[0].ID, VerificationResult{Summary: "tests fail"}) {
		t.Fatal("verdict was not consumed")
	}
	task := &prd.Story[0].Tasks[0]
	assertAttempts(t, task, outcomeWant{"failed", "verifier", "check_refused"})
	if task.EscalationFailures != 0 {
		t.Fatalf("failures = %d, want 0", task.EscalationFailures)
	}
}

func TestAttemptRecordCompletedByBootReconcile(t *testing.T) {
	m := restartManager(t)
	lt := launchedTask(TaskVerifying)
	lt.Verification = &VerificationResult{OK: true, Summary: "ok", VerifiedAt: time.Now()}
	prd := storedTask(t, m, lt)
	m.reconcileStuckTasks()
	got, _ := m.Store().GetPRD(prd.ID)
	task := &got.Story[0].Tasks[0]
	if task.Status != TaskCompleted {
		t.Fatalf("task = %s, want completed", task.Status)
	}
	assertAttempts(t, task, passedWant)
}

func TestAttemptRecordHeldLaunchKeepsItsRecord(t *testing.T) {
	m := restartManager(t)
	lt := launchedTask(TaskVerifying)
	lt.Attempts = []TaskAttempt{{Number: 1, Kind: "note", Outcome: "failed", FailedCheck: "protected_paths", EndReason: "check_refused", SessionID: "sess-gone", EndedAt: time.Now()}}
	prd := storedTask(t, m, lt)
	m.ConsumeVerifierResult(prd.ID, prd.Story[0].Tasks[0].ID, VerificationResult{OK: true, Summary: "ok"})
	assertAttempts(t, &prd.Story[0].Tasks[0], outcomeWant{"failed", "protected_paths", "check_refused"})
}

func TestAttemptRecordWorkerLostBeforeRespawn(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskInProgress))
	m.Store().WithLock(func() { prd.Status = PRDApproved })
	spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
		return SpawnResult{SessionID: "sess-new"}, nil
	}
	task := &prd.Story[0].Tasks[0]
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg := m.Config()
	off := false
	cfg.InfraRetry.Enabled = &off
	m.SetConfig(cfg)
	verify := func(context.Context, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{OK: true, Summary: "ok"}, nil
	}
	if err := m.executeOne(ctx, prd, task, spawn, verify, 0, pipeline.QualityGateConfig{}, nil); err != nil {
		t.Fatalf("executeOne: %v", err)
	}
	assertAttempts(t, task, outcomeWant{"cancelled", "", "worker_lost"}, passedWant)
}

func failedOnly() []TaskAttempt {
	return []TaskAttempt{{Number: 1, Backend: "opencode", Model: "small", Outcome: "failed", EndReason: "verifier_failed", FailedCheck: "verifier", FailureSummary: "tests fail", SessionID: "sess-failed", MemoryKilled: true, CeilingMB: 512}}
}

func withUnbooked() []TaskAttempt {
	out := failedOnly()
	for i, end := range []string{"completed", "check_refused", "setup_fault", "task_stopped", "task_cancelled", "worker_lost"} {
		a := TaskAttempt{Number: i + 2, Backend: "claude-code", Model: "other", Outcome: "failed", EndReason: end, FailureSummary: "unbooked " + end, SessionID: "sess-" + end}
		if end == "completed" {
			a.Outcome, a.FailureSummary = "passed", ""
		}
		out = append(out, a)
	}
	return out
}

func TestAttemptRecordRetryReadersSkipUnbookedRecords(t *testing.T) {
	m := restartManager(t)
	now := time.Now()
	readers := map[string]func(*Task) any{
		"retry prompt":       func(k *Task) any { return buildEscalationRetryPrompt(k) },
		"failure report":     func(k *Task) any { return finishReviewSummaryText(k, now) },
		"held list":          func(k *Task) any { return reviewNeededEntry(&Story{}, k) },
		"last attempt":       func(k *Task) any { return lastTaskAttempt(k) },
		"ceiling paragraph":  func(k *Task) any { return ceilingRetryParagraph(k) },
		"ceiling run":        func(k *Task) any { return consecutiveCeilingFailures(k) },
		"no-retry history":   func(k *Task) any { return m.priorFailureSummaries(k) },
		"resume backend":     func(k *Task) any { return m.previousAttemptBackend(&PRD{}, k) },
		"worker change note": func(k *Task) any { return m.escalationWorkerChangeNote(k, "opencode", "bigger", 0) },
	}
	for name, read := range readers {
		want := read(&Task{Attempts: failedOnly()})
		if got := read(&Task{Attempts: withUnbooked()}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s changed:\n got %#v\nwant %#v", name, got, want)
		}
	}
}

func finishReviewSummaryText(k *Task, now time.Time) string {
	return buildReviewSummary(k, now).Text
}

func TestAttemptRecordPassedIsNoFailure(t *testing.T) {
	passed := TaskAttempt{Number: 2, Outcome: "passed", EndReason: "completed", SessionID: "sess-pass"}
	task := &Task{Attempts: append(failedOnly(), passed)}
	entry := buildTaskEntry(task)
	if entry.AttemptCount != 1 || entry.LastAttemptSessionID != "sess-failed" || entry.LastAttemptEndReason != "verifier_failed" {
		t.Fatalf("task listing counts a passed attempt: %+v", entry)
	}
}

func TestAttemptRecordBackfillSkipsPassed(t *testing.T) {
	m := restartManager(t)
	lt := Task{Status: TaskCompleted, Attempts: []TaskAttempt{{Number: 1, Outcome: "passed", EndReason: "completed"}}}
	storedTask(t, m, lt)
	if rep := m.BackfillAttemptCategories(); rep.AttemptsExamined != 0 || rep.AttemptsUpdated != 0 {
		t.Fatalf("backfill touched a passed attempt: %+v", rep)
	}
}

func TestAttemptRecordSeedIgnoresUnbookedRecords(t *testing.T) {
	m := restartManager(t)
	lt := Task{Status: TaskCompleted, AttemptsTotal: 0, Attempts: withUnbooked()}
	prd := storedTask(t, m, lt)
	m.SeedAttemptCounts()
	got, _ := m.Store().GetPRD(prd.ID)
	if n := got.Story[0].Tasks[0].AttemptsTotal; n != 1 {
		t.Fatalf("seeded AttemptsTotal = %d, want 1 (the one booked failure)", n)
	}
}
