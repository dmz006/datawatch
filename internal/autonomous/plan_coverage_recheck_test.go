package autonomous

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: answer B on question q-18edda31ab698e06e3ff: "recalculate the plan report on every task
// edit"; docs/howto/plan-coverage-filters.md "After you change the plan".

const recheckBadSpec = "Read internal/nothere/parser.go and explain it"

func recheckPlan(t *testing.T) (*Manager, *PRD, Task) {
	t.Helper()
	m := markManager(t, t.TempDir(), markCleanPlan)
	p := markDecompose(t, m, "Add a greeting file")
	if p.PlanCoverage == nil || p.PlanCoverage.IsFailing() {
		t.Fatalf("decomposed plan is not clean: %+v", p.PlanCoverage)
	}
	return m, p, p.Story[0].Tasks[0]
}

func recheckFinding(t *testing.T, m *Manager, prdID, kind, in string) bool {
	t.Helper()
	p, _ := m.Store().GetPRD(prdID)
	for _, f := range p.PlanCoverage.Findings {
		if f.Kind == kind && strings.Contains(f.Detail, in) {
			return true
		}
	}
	return false
}

func recheckRefused(t *testing.T, m *Manager, prdID string) {
	t.Helper()
	if _, err := m.Approve(prdID, "operator", ""); err == nil || !strings.Contains(err.Error(), "plan-coverage gate") {
		t.Fatalf("approve = %v, want the plan-coverage refusal", err)
	}
}

func recheckApproves(t *testing.T, m *Manager, prdID string) {
	t.Helper()
	if _, err := m.Approve(prdID, "operator", ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
}

func TestPlanReportFollowsTaskEdit(t *testing.T) {
	dir := t.TempDir()
	m := markManager(t, dir, markCleanPlan)
	p := markDecompose(t, m, "Add a greeting file")
	k := p.Story[0].Tasks[0]
	if _, err := m.EditTaskSpec(p.ID, k.ID, recheckBadSpec, "operator"); err != nil {
		t.Fatal(err)
	}
	if !recheckFinding(t, m, p.ID, FindingUnresolvedFile, "internal/nothere/parser.go") {
		t.Fatal("the edit's missing file is not in the report")
	}
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := reloaded.GetPRD(p.ID); !ok || !r.PlanCoverage.IsFailing() {
		t.Fatal("the recomputed report was not saved")
	}
	recheckRefused(t, m, p.ID)
	if _, err := m.EditTaskSpec(p.ID, k.ID, k.Spec, "operator"); err != nil {
		t.Fatal(err)
	}
	recheckApproves(t, m, p.ID)
}

func TestPlanReportFollowsEveryPlanChange(t *testing.T) {
	type step func(m *Manager, p *PRD, k Task) error
	cases := map[string]struct {
		change, fix step
		kind, in    string
	}{
		"add task, remove task": {
			change: func(m *Manager, p *PRD, k Task) error {
				_, err := m.AddTask(p.ID, p.Story[0].ID, "Look around", "Look around", "operator", nil)
				return err
			},
			fix:  func(m *Manager, p *PRD, k Task) error { return removeByTitle(m, p.ID, "Look around") },
			kind: FindingMissingVerification,
		},
		"add story, remove story": {
			change: func(m *Manager, p *PRD, k Task) error {
				_, err := m.AddStory(p.ID, "extra", recheckBadSpec, "operator")
				return err
			},
			fix: func(m *Manager, p *PRD, k Task) error {
				cur, _ := m.Store().GetPRD(p.ID)
				_, err := m.RemoveStory(p.ID, cur.Story[len(cur.Story)-1].ID, "operator")
				return err
			},
			kind: FindingUnresolvedFile, in: "internal/nothere/parser.go",
		},
		"edit story": {
			change: func(m *Manager, p *PRD, k Task) error {
				_, err := m.EditStory(p.ID, p.Story[0].ID, "", recheckBadSpec, "operator")
				return err
			},
			fix: func(m *Manager, p *PRD, k Task) error {
				_, err := m.EditStory(p.ID, p.Story[0].ID, "", "explain", "operator")
				return err
			},
			kind: FindingUnresolvedFile, in: "internal/nothere/parser.go",
		},
		"set task files": {
			change: func(m *Manager, p *PRD, k Task) error {
				_, err := m.SetTaskFiles(p.ID, k.ID, nil, "operator")
				return err
			},
			fix: func(m *Manager, p *PRD, k Task) error {
				_, err := m.SetTaskFiles(p.ID, k.ID, k.FilesPlanned, "operator")
				return err
			},
			kind: FindingWriteTaskWithoutFiles,
		},
		"set story files": {
			change: func(m *Manager, p *PRD, k Task) error {
				if _, err := m.SetStoryFiles(p.ID, p.Story[0].ID, []string{"made.go"}, "operator"); err != nil {
					return err
				}
				if _, err := m.EditStory(p.ID, p.Story[0].ID, "", "Read made.go", "operator"); err != nil {
					return err
				}
				_, err := m.SetStoryFiles(p.ID, p.Story[0].ID, nil, "operator")
				return err
			},
			fix: func(m *Manager, p *PRD, k Task) error {
				_, err := m.SetStoryFiles(p.ID, p.Story[0].ID, []string{"made.go"}, "operator")
				return err
			},
			kind: FindingUnresolvedFile, in: "made.go",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, p, k := recheckPlan(t)
			if err := c.change(m, p, k); err != nil {
				t.Fatal(err)
			}
			if !recheckFinding(t, m, p.ID, c.kind, c.in) {
				cur, _ := m.Store().GetPRD(p.ID)
				t.Fatalf("no %s finding after the change: %+v", c.kind, cur.PlanCoverage.Findings)
			}
			recheckRefused(t, m, p.ID)
			if err := c.fix(m, p, k); err != nil {
				t.Fatal(err)
			}
			recheckApproves(t, m, p.ID)
		})
	}
}

func removeByTitle(m *Manager, prdID, title string) error {
	p, _ := m.Store().GetPRD(prdID)
	for _, s := range p.Story {
		for _, k := range s.Tasks {
			if k.Title == title {
				_, err := m.RemoveTask(prdID, s.ID, k.ID, "operator")
				return err
			}
		}
	}
	return nil
}

// A held task retried with a new spec is a task edit too.
func TestPlanReportFollowsReviewRetry(t *testing.T) {
	m, p, k := recheckPlan(t)
	m.Store().MutatePRD(p.ID, func(prd *PRD) bool { prd.Status = PRDBlocked; return true })
	m.Store().MutateTask(k.ID, func(tk *Task) { tk.Status = TaskReviewNeeded })
	if _, err := m.ResolveTaskReview(p.ID, k.ID, ReviewResolution{Action: reviewActionRetry, Spec: recheckBadSpec}, "operator"); err != nil {
		t.Fatal(err)
	}
	if !recheckFinding(t, m, p.ID, FindingUnresolvedFile, "internal/nothere/parser.go") {
		t.Fatal("retry spec is not in the report")
	}
}

// Work datawatch adds itself changes the tasks of the plan too.
func TestPlanReportFollowsCorrectiveWork(t *testing.T) {
	m, p, _ := recheckPlan(t)
	_, task, err := m.synthesizeCorrectiveWork(p, GuardrailVerdict{Guardrail: "rules", Summary: "x"}, p.Story[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !recheckFinding(t, m, p.ID, FindingMissingVerification, task.ID) {
		t.Fatal("corrective task is not in the report")
	}
}

// An acknowledgement stays valid only for the exact failing surface it acknowledged.
func TestPlanReportAckBoundToSurfaceAcrossEdits(t *testing.T) {
	m, p, k := recheckPlan(t)
	if _, err := m.EditTaskSpec(p.ID, k.ID, recheckBadSpec, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AcknowledgePlanCoverage(p.ID, "operator", "accepted"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.EditTaskSpec(p.ID, k.ID, recheckBadSpec+" briefly", "operator"); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	if cur.PlanCoverage.isBlockingWithoutAck() {
		t.Fatalf("same failing surface lost its acknowledgement: %+v", cur.PlanCoverage)
	}
	if _, err := m.EditTaskSpec(p.ID, k.ID, "Read internal/nothere/other.go", "operator"); err != nil {
		t.Fatal(err)
	}
	recheckRefused(t, m, p.ID)
}

// A change to nothing the report reads leaves the stored report alone, even after a settings change.
func TestPlanReportUntouchedWhenNothingItReadsChanges(t *testing.T) {
	m, p, k := recheckPlan(t)
	before := p.PlanCoverage
	cfg := m.Config()
	cfg.PlanCoverageCheck = config.PlanCoverageWarn
	m.SetConfig(cfg)
	if _, err := m.EditTaskSpec(p.ID, k.ID, k.Spec, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetTaskFiles(p.ID, k.ID, k.FilesPlanned, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.SetTaskLLM(p.ID, k.ID, "claude-code", "", "", "operator"); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	if cur.PlanCoverage != before {
		t.Fatal("report was recomputed")
	}
}

// Modes behave as at decompose: the recompute resolves the settings in force.
func TestPlanReportRecomputeModes(t *testing.T) {
	for _, mode := range []string{config.PlanCoverageOff, config.PlanCoverageWarn} {
		t.Run(mode, func(t *testing.T) {
			m, p, k := recheckPlan(t)
			cfg := m.Config()
			cfg.PlanCoverageCheck = mode
			m.SetConfig(cfg)
			if _, err := m.EditTaskSpec(p.ID, k.ID, recheckBadSpec, "operator"); err != nil {
				t.Fatal(err)
			}
			cur, _ := m.Store().GetPRD(p.ID)
			if cur.PlanCoverage.Mode != mode || !cur.PlanCoverage.IsFailing() {
				t.Fatalf("record = %+v", cur.PlanCoverage)
			}
			recheckApproves(t, m, p.ID)
		})
	}
}

func TestPlanWithoutReportStaysWithoutOne(t *testing.T) {
	m, p, k := recheckPlan(t)
	m.Store().MutatePRD(p.ID, func(prd *PRD) bool { prd.PlanCoverage = nil; return true })
	if _, err := m.EditTaskSpec(p.ID, k.ID, recheckBadSpec, "operator"); err != nil {
		t.Fatal(err)
	}
	if cur, _ := m.Store().GetPRD(p.ID); cur.PlanCoverage != nil {
		t.Fatalf("a report appeared: %+v", cur.PlanCoverage)
	}
}

func TestPlanReportFollowsDependsOnRepair(t *testing.T) {
	m, p, k := recheckPlan(t)
	second := p.Story[0].Tasks[1].ID
	m.Store().MutateTask(second, func(tk *Task) { tk.DependsOn = []string{k.Title} })
	if _, err := m.EditStory(p.ID, p.Story[0].ID, "", "explain", "operator"); err != nil {
		t.Fatal(err)
	}
	if !recheckFinding(t, m, p.ID, FindingDanglingDependsOn, second) {
		t.Fatal("title dependency not reported")
	}
	if _, err := m.RepairDependsOn(p.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if recheckFinding(t, m, p.ID, FindingDanglingDependsOn, second) {
		t.Fatal("repaired dependency still reported")
	}
}
