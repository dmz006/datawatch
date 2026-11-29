// Approving a protected-paths or uncommitted-work hold clears only that hold:
// the checks after it still run before the task counts as completed.

package autonomous

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pipeline"
)

// approvalOutcome waits until the approved task leaves the hold and the
// executor has nothing more to do with it, and returns it.
func approvalOutcome(t *testing.T, m *Manager, prdID string, want ...TaskStatus) Task {
	t.Helper()
	var tk Task
	pollUntil(t, 15*time.Second, "the task settles after the approval", func() bool {
		p, ok := m.Store().SnapshotPRD(prdID)
		if !ok {
			return false
		}
		tk = p.Story[0].Tasks[0]
		for _, w := range want {
			if tk.Status == w {
				return true
			}
		}
		return false
	})
	return tk
}

// uncommittedApproval runs a real executor into an uncommitted-work hold, with
// one per-task guardrail answering verdict, and approves the commit.
func uncommittedApproval(t *testing.T, verdict GuardrailVerdict, want ...TaskStatus) (Task, *uncommittedAnswerRig, int) {
	t.Helper()
	base := newUncommittedTaskRig(t, uncommittedTaskOpts{
		policy:       config.UncommittedWorkPolicyHold,
		dirty:        dirtyFiles("ok/a.go", "other/b.go"),
		filesPlanned: []string{"ok/a.go"},
		writeSubdir:  "ok",
	})
	_, r := wireUncommittedAnswer(t, base.m, base.store)
	r.uncommittedTaskRig = base
	var mu sync.Mutex
	judged := 0
	base.m.SetGuardrail(func(context.Context, GuardrailInvocation) (GuardrailVerdict, error) {
		mu.Lock()
		defer mu.Unlock()
		judged++
		return verdict, nil
	})
	cfg := base.m.Config()
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	base.m.SetConfig(cfg)
	base.m.Store().WithLock(func() {
		base.prd.PerTaskGuardrails = []string{"check-a"}
		off := false
		base.prd.ContentAutoFixEnabled = &off
	})
	if err := base.m.Store().SavePRD(base.prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	held := base.run(t, nil)
	if held.Status != TaskBlocked || held.UncommittedWork == nil || judged != 0 {
		t.Fatalf("setup: task = %s hold=%+v judged=%d; want held before any guardrail", held.Status, held.UncommittedWork, judged)
	}
	r.api.spawnFn = func(context.Context, SpawnRequest) (SpawnResult, error) {
		t.Error("the worker ran again after the approval")
		return SpawnResult{SessionID: "again"}, nil
	}
	r.api.verify = func(context.Context, *PRD, *Task) (VerificationResult, error) {
		t.Error("the verifier ran again after the approval")
		return VerificationResult{OK: true}, nil
	}
	answerUncommitted(t, r.store, openUncommittedQuestion(t, r.store), UncommittedOptionCommit)
	tk := approvalOutcome(t, base.m, base.prd.ID, want...)
	mu.Lock()
	defer mu.Unlock()
	return tk, r, judged
}

func TestUncommittedApprovalStillRunsTheGuardrails(t *testing.T) {
	// "completed" is waited for too, so a skipped guardrail fails at once.
	tk, _, judged := uncommittedApproval(t, blockVerdict(), TaskBlocked, TaskCompleted)
	for deadline := time.Now().Add(time.Second); tk.UncommittedWork != nil && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if tk.Status != TaskBlocked || judged != 1 || len(tk.Verdicts) != 1 || tk.UncommittedWork != nil {
		t.Fatalf("task = %s judged=%d verdicts=%+v hold=%+v; want blocked by the guardrail", tk.Status, judged, tk.Verdicts, tk.UncommittedWork)
	}
}

func TestUncommittedApprovalCompletesWhenTheGuardrailPasses(t *testing.T) {
	tk, _, judged := uncommittedApproval(t, GuardrailVerdict{Outcome: "pass", Summary: "fine"}, TaskCompleted)
	if judged != 1 || tk.CompletedAt == nil {
		t.Fatalf("judged=%d completed_at=%v; want the guardrail run once, then completed", judged, tk.CompletedAt)
	}
}

// protectedApproval runs a real executor into a protected-paths hold on a real
// repository, then approves the paths.
func protectedApproval(t *testing.T, r *gatesRig, setup func(p *PRD), want ...TaskStatus) Task {
	t.Helper()
	store, err := NewQuestionStore(filepath.Join(t.TempDir(), "questions.jsonl"))
	if err != nil {
		t.Fatalf("NewQuestionStore: %v", err)
	}
	m, api := r.manager(r.dataDir)
	m.SetDecisionGate(store, func() config.AutonomousQuestionsConfig { return config.AutonomousQuestionsConfig{} })
	store.SetChangeHook(func(c QuestionChange) {
		m.RecordQuestionChange(c)
		api.OnQuestionChange(c)
	})
	prd, err := m.CreatePRD("spec", r.project, "claude", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	r.prdID = prd.ID
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do it"}}}}); err != nil {
		t.Fatalf("SetStories: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.PerTaskGuardrails = r.guardrails
	off := false
	prd.ContentAutoFixEnabled = &off
	if setup != nil {
		setup(prd)
	}
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	held := settlePRD(t, m, api, prd.ID, r.spawn, r.verify).Story[0].Tasks[0]
	if held.Status != TaskBlocked || held.ProtectedPathHold == nil {
		t.Fatalf("setup: task = %s %q; want a protected-paths hold", held.Status, held.Error)
	}
	var questions []Question
	for _, q := range store.List(QuestionFilter{}) {
		if q.Label == ProtectedPathsQuestionLabel && q.State == QuestionOpen {
			questions = append(questions, q)
		}
	}
	if len(questions) != 1 {
		t.Fatalf("open protected-paths questions = %d", len(questions))
	}
	if _, err := store.Answer(questions[0].ID, Answer{ChosenOptionID: ProtectedPathsOptionApprove, Actor: "tester", Surface: "test"}); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	return approvalOutcome(t, m, prd.ID, want...)
}

func protectedConfig() Config {
	cfg := gatesConfig()
	cfg.Automation.ProtectedPathsAction = config.ProtectedPathsActionHold
	cfg.Automation.ProtectedPaths = []string{"guarded.txt"}
	return cfg
}

func TestProtectedPathsApprovalStillRunsTheGuardrails(t *testing.T) {
	repo := gatesRepo(t)
	r := newGatesRig(t, protectedConfig(), repo, "check-a")
	r.judge = func(string, int) GuardrailVerdict { return blockVerdict() }
	r.onSpawn = func(int) { gatesCommit(t, repo, "guarded.txt") }
	tk := protectedApproval(t, r, nil, TaskBlocked, TaskCompleted)
	pollUntil(t, 2*time.Second, "the hold is cleared", func() bool { return tk.ProtectedPathHold == nil })
	if tk.Status != TaskBlocked || len(tk.Verdicts) != 1 {
		t.Fatalf("task = %s verdicts=%+v; want blocked by the guardrail", tk.Status, tk.Verdicts)
	}
	r.counts(t, 1, 1, map[string]int{"check-a": 1})
}

func TestProtectedPathsApprovalCompletesWhenTheChecksPass(t *testing.T) {
	repo := gatesRepo(t)
	r := newGatesRig(t, protectedConfig(), repo, "check-a")
	r.onSpawn = func(int) { gatesCommit(t, repo, "guarded.txt") }
	tk := protectedApproval(t, r, nil, TaskCompleted)
	if len(tk.ApprovedProtectedPaths) != 1 || tk.PostVerify != nil {
		t.Fatalf("approved=%v post_verify=%+v", tk.ApprovedProtectedPaths, tk.PostVerify)
	}
	r.counts(t, 1, 1, map[string]int{"check-a": 1})
}

// The quality gate after the approval compares with the picture taken before
// the worker, not with a tree that already holds the work.
func TestProtectedPathsApprovalStillRunsTheQualityGate(t *testing.T) {
	cfg := protectedConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	repo := gatesRepo(t)
	r := newGatesRig(t, cfg, repo)
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(repo)} }) }
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	red := pipeline.TestResult{PassCount: 1, FailCount: 1, TestsFound: 2, ExitCode: 1, FailedTests: []string{"TestX"},
		Command: `printf -- '--- FAIL: TestX (0.00s)\n'; exit 1`}
	var mu sync.Mutex
	broken := false
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return red
		}
		return clean
	}
	r.onSpawn = func(int) {
		gatesCommit(t, repo, "guarded.txt")
		mu.Lock()
		broken = true
		mu.Unlock()
	}
	tk := protectedApproval(t, r, nil, TaskFailed, TaskCompleted)
	if tk.Status != TaskFailed || !strings.HasPrefix(tk.Error, "gate_disagreement: ") {
		t.Fatalf("task = %s %q, want failed by the quality gate", tk.Status, tk.Error)
	}
}

// Approving the paths does not overrule a verifier that said no.
func TestProtectedPathsApprovalDoesNotCompleteARejectedResult(t *testing.T) {
	repo := gatesRepo(t)
	cfg := protectedConfig()
	cfg.AutoFixRetries = 0
	r := newGatesRig(t, cfg, repo)
	r.onSpawn = func(n int) {
		if n == 1 { // a retry after the rejection changes nothing more
			gatesCommit(t, repo, "guarded.txt")
		}
	}
	r.verdict = func(int) VerificationResult { return VerificationResult{OK: false, Summary: "not what was asked"} }
	tk := protectedApproval(t, r, nil, TaskFailed, TaskReviewNeeded, TaskCompleted)
	if tk.Status == TaskCompleted {
		t.Fatalf("task completed although the verifier rejected the result")
	}
}
