package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// rejudgeRollupRig is a real roll-up with a dirty worktree and a completion
// review whose outcome the test sets.
func rejudgeRollupRig(t *testing.T, outcome *string) *uncommittedRollupRig {
	t.Helper()
	r := newUncommittedRollupRig(t, config.UncommittedWorkPolicyHold, dirtyFiles("internal/a.go"))
	cfg := r.m.Config()
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	r.m.SetConfig(cfg)
	r.m.SetGuardrail(func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		return GuardrailVerdict{Guardrail: inv.Guardrail, Outcome: *outcome, Category: "policy", Severity: "high", Summary: "judge says " + *outcome, VerdictAt: time.Now()}, nil
	})
	if err := os.WriteFile(filepath.Join(r.prd.ProjectDir, "AGENT.md"), []byte("rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.prd.PerPRDGuardrails = []string{"rules-review"}
	if err := r.m.Store().SavePRD(r.prd); err != nil {
		t.Fatal(err)
	}
	return r
}

// Re-judge refuses a block the completion review did not make.
func TestRejudgeRefusesOtherBlock(t *testing.T) {
	outcome := "pass"
	r := rejudgeRollupRig(t, &outcome)
	got := r.run(t)
	if got.Status != PRDBlocked || got.UncommittedWork == nil {
		t.Fatalf("roll-up: status = %s hold = %v, want blocked on uncommitted files", got.Status, got.UncommittedWork != nil)
	}
	reason := got.BlockedReason
	if _, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", ""); err == nil {
		t.Error("rejudge of an uncommitted-files block: want a refusal")
	}
	after, _ := r.m.Store().GetPRD(r.prd.ID)
	if after.Status != PRDBlocked || after.BlockedReason != reason || after.UncommittedWork == nil {
		t.Errorf("after rejudge: status = %s reason = %q hold = %v, want the block unchanged", after.Status, after.BlockedReason, after.UncommittedWork != nil)
	}
}

// A passing re-judge of the review's own block still runs the checks the
// block kept the roll-up from reaching.
func TestRejudgePassStillChecksUncommittedWork(t *testing.T) {
	outcome := "block"
	r := rejudgeRollupRig(t, &outcome)
	got := r.run(t)
	if got.Status != PRDBlocked || got.UncommittedWork != nil || !strings.Contains(got.BlockedReason, "rules-review") {
		t.Fatalf("roll-up: status = %s reason = %q, want blocked by the review", got.Status, got.BlockedReason)
	}
	outcome = "pass"
	out, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", "")
	if err != nil {
		t.Fatalf("rejudge: %v", err)
	}
	if out.Status != PRDBlocked || out.UncommittedWork == nil || !strings.Contains(out.BlockedReason, "internal/a.go") {
		t.Fatalf("after rejudge: status = %s reason = %q hold = %v, want blocked on the uncommitted file", out.Status, out.BlockedReason, out.UncommittedWork != nil)
	}
	if _, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", ""); err == nil {
		t.Error("second rejudge, now blocked on uncommitted files: want a refusal")
	}
}
