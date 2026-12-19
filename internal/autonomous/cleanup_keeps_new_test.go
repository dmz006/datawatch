package autonomous

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

func builtFixture(t *testing.T, m *Manager) *PRD {
	t.Helper()
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p.Status = PRDBuiltAwaitingProof
	p.Story = []Story{{ID: "s1", Tasks: []Task{{ID: "t1", Title: "code", Status: TaskCompleted}}}}
	if err := m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func shippedOn(p *PRD) {
	at := time.Now()
	p.MergeCommit, p.MergedInRelease, p.MergedAt = "abc1234", "v1.0.0", &at
}

// Status plan, built awaiting proof: the branch and folder are never removed.
func TestCleanupKeepsNewStatus(t *testing.T) {
	f := newCompletionFixture(t, config.CleanupModeOn)
	f.prd.Status = PRDBuiltAwaitingProof
	if err := f.m.Store().SavePRD(f.prd); err != nil {
		t.Fatal(err)
	}
	if f.m.cleanupFinishedStatus(PRDBuiltAwaitingProof) {
		t.Fatal("built work reads as finished to the cleanup")
	}
	if by := f.m.worktreeNeededBy("another", f.path, f.branch); by != f.prd.ID {
		t.Fatalf("another Automaton's cleanup does not see the built work: %q", by)
	}
	f.complete(t)
	f.mustHaveWorktree(t)
	f.mustAuditKept(t, taskKeepNeeded)
	f.m.ReleaseAutomatonWorktree(f.prd)
	f.m.cleanupOrphanedWorktree(f.prd)
	f.mustHaveWorktree(t)
	if gitOut(t, f.repo, "branch", "--list", f.branch) == "" {
		t.Fatal("the branch of built work was removed")
	}
}

// Status plan, built awaiting proof: the close step skips it.
func TestCloseStepSkipsNewStatus(t *testing.T) {
	h, steps, _ := newStepsRig(t, SupervisorLoopHooks{})
	h.setStatus(0, PRDBuiltAwaitingProof)
	id := h.prds[0].ID
	detail, err := steps.closeFinishedRecords(context.Background())
	if err != nil || !strings.HasPrefix(detail, "closed 0 ") {
		t.Fatalf("close step: %q %v", detail, err)
	}
	if _, err := h.m.Archive(id, "operator"); err == nil {
		t.Fatal("built work was archived")
	}
	if p, _ := h.m.Store().GetPRD(id); p.Status != PRDBuiltAwaitingProof {
		t.Fatalf("status = %s", p.Status)
	}
}

// Status plan, built awaiting proof: the repairs skip it and never count it done.
func TestRepairsSkipNewStatus(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	built := builtFixture(t, m)
	api := &API{M: m}
	for _, a := range (ManagerAdvanceOps{API: api}).Automata(context.Background()) {
		if a.ID == built.ID {
			t.Error("the advance and judge repairs see built work")
		}
	}
	for _, c := range (ManagerChainOps{API: api}).ChainTasks(context.Background()) {
		if c.AutomatonID == built.ID {
			t.Error("the task repairs see built work")
		}
	}
	shippedOn(built)
	e := m.automationCompletedEvidence(context.Background(), NewMergeGitRunner(), t.TempDir(),
		&Automation{Members: []AutomationMember{{PRDID: built.ID}}})
	if e.ok {
		t.Errorf("a built member counted as completed: %s", e.reason)
	}
}

// Status plan, built awaiting proof: its record is not compacted.
func TestCompactionKeepsNewStatus(t *testing.T) {
	s, _ := newArchiveStore(t)
	id := fatArchiveFixture(t, s, PRDBuiltAwaitingProof, 90*24*time.Hour)
	s.WithLock(func() { s.prds[id].MergeCommit = "abc123" })
	before := marshalPRDForTest(t, s, id)
	if _, err := s.ArchiveAutomaton(id, archiveTestNow, archiveTestRetention); err == nil {
		t.Error("built work was compacted")
	}
	if string(marshalPRDForTest(t, s, id)) != string(before) {
		t.Error("the record of built work lost detail")
	}
}

// Status plan, built awaiting proof: a start is refused and a reset is the way back.
func TestBuiltWorkIsNotStartedAgain(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := builtFixture(t, m)
	refused := func(door string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "waiting to land") {
			t.Errorf("%s of built work: %v", door, err)
		}
		if p.Status != PRDBuiltAwaitingProof {
			t.Fatalf("%s changed the status to %s", door, p.Status)
		}
	}
	refused("run", m.Run(context.Background(), p.ID, nil, nil))
	_, err = m.Approve(p.ID, "operator", "")
	refused("approve", err)
	shippedOn(p)
	refused("run with a shipped record", m.Run(context.Background(), p.ID, nil, nil))
	_, err = m.ForceClosedWork(p.ID, "operator", "again")
	refused("force", err)

	if _, err := m.ResetToDraft(p.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := m.refuseClosedWork(p); err != nil || p.Status != PRDDraft {
		t.Fatalf("after a reset: %s %v", p.Status, err)
	}
}

// Status plan, built awaiting proof: planning is refused with the shipped-work rule off too (datawatch-definitions, shipped-work rule).
func TestBuiltWorkIsNotPlannedWithShippedRefusalOff(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ShippedRefusal = ShippedRefusalOff
	off, err := NewManager(t.TempDir(), cfg, func(DecomposeRequest) (string, error) {
		return `{"title":"x","stories":[{"title":"replanned","tasks":[{"title":"new task","spec":"y"}]}]}`, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p := builtFixture(t, off)
	_, err = off.Decompose(p.ID)
	if err == nil || !strings.Contains(err.Error(), "waiting to land") {
		t.Errorf("plan with the setting off of built work: %v", err)
	}
	if p.Status != PRDBuiltAwaitingProof {
		t.Fatalf("plan with the setting off changed the status to %s", p.Status)
	}
	if got, _ := off.Store().GetPRD(p.ID); len(got.Story) != 1 || len(got.Story[0].Tasks) != 1 || got.Story[0].Tasks[0].ID != "t1" {
		t.Errorf("planning replaced the tasks of built work: %+v", got.Story)
	}
}
