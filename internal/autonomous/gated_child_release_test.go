package autonomous

import (
	"context"
	"sync"
	"testing"
	"time"
)

// With child approval required, the parent task waits for its child. A rerun
// of the parent task reuses that child, and the child's completion completes
// the parent.
func TestGatedChildCompletionReleasesParent(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxRecursionDepth = 3
	cfg.AutoApproveChildren = false
	m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: []Task{{Title: "spawn", Spec: "build child", SpawnPRD: true}}}}); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	cur.Status = PRDApproved
	if err := m.Store().SavePRD(cur); err != nil {
		t.Fatal(err)
	}
	a := NewAPI(m)
	a.SetExecutors(fakeSpawn, fakeVerify)
	t.Cleanup(func() { _ = a.WaitIdle(5 * time.Second) })

	parentTask := func() (PRDStatus, Task) {
		s, _ := m.Store().SnapshotPRD(p.ID)
		return s.Status, s.Story[0].Tasks[0]
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 500; i++ {
			if ok() && !a.executorLive(p.ID) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		st, k := parentTask()
		t.Fatalf("%s: parent = %s, task = %s %q", what, st, k.Status, k.Error)
	}
	waiting := func() bool {
		st, k := parentTask()
		return st == PRDBlocked && k.Status == TaskBlocked
	}

	if err := a.Run(p.ID); err != nil {
		t.Fatal(err)
	}
	waitFor("first run", waiting)
	_, k := parentTask()
	child := k.ChildPRDID
	if child == "" {
		t.Fatal("no child Automaton recorded on the parent task")
	}

	// Rerun before the child is approved: same child, still waiting.
	if _, err := a.ResetTask(p.ID, k.ID, "operator", false); err != nil {
		t.Fatalf("ResetTask: %v", err)
	}
	if err := a.Run(p.ID); err != nil {
		t.Fatalf("Run after reset: %v", err)
	}
	waitFor("rerun", waiting)
	if _, k = parentTask(); k.ChildPRDID != child || len(m.Store().ListChildPRDs(p.ID)) != 1 {
		t.Fatalf("rerun: child = %s (%d children), want the same child %s", k.ChildPRDID, len(m.Store().ListChildPRDs(p.ID)), child)
	}

	if _, err := a.AcknowledgePlanCoverage(child, "operator", "reviewed"); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if _, err := a.Approve(child, "operator", ""); err != nil {
		t.Fatalf("approve child: %v", err)
	}
	if err := a.Run(child); err != nil {
		t.Fatalf("run child: %v", err)
	}
	waitFor("after the child completed", func() bool {
		st, k := parentTask()
		return st == PRDCompleted && k.Status == TaskCompleted
	})
	_, k = parentTask()
	if k.Verification == nil || !k.Verification.OK || k.ChildPRDID != child || len(m.Store().ListChildPRDs(p.ID)) != 1 {
		t.Errorf("parent task = %+v with %d children, want completed from child %s", k, len(m.Store().ListChildPRDs(p.ID)), child)
	}

	// Asking for completed work again opens a new child.
	if _, err := a.ResetTask(p.ID, k.ID, "operator", true); err != nil {
		t.Fatalf("force ResetTask: %v", err)
	}
	if _, k = parentTask(); k.ChildPRDID != "" {
		t.Errorf("requeued completed task still names child %s", k.ChildPRDID)
	}
}

// A child the parent runs itself and the operator pauses keeps the parent
// waiting; resuming and finishing the child completes the parent.
func TestPausedChildKeepsParentWaiting(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxRecursionDepth = 3
	cfg.AutoApproveChildren = true
	m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: []Task{{Title: "spawn", Spec: "build child", SpawnPRD: true}}}}); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	cur.Status = PRDApproved
	if err := m.Store().SavePRD(cur); err != nil {
		t.Fatal(err)
	}
	a := NewAPI(m)
	var once sync.Once
	a.SetExecutors(fakeSpawn, func(ctx context.Context, prd *PRD, k *Task) (VerificationResult, error) {
		if prd.ParentPRDID != "" {
			once.Do(func() {
				if _, err := a.Pause(prd.ID, "operator"); err != nil {
					t.Errorf("pause child: %v", err)
				}
			})
		}
		return fakeVerify(ctx, prd, k)
	})
	t.Cleanup(func() { _ = a.WaitIdle(5 * time.Second) })
	waitParent := func(st PRDStatus, task TaskStatus) Task {
		t.Helper()
		var got PRD
		for i := 0; i < 500; i++ {
			s, _ := m.Store().SnapshotPRD(p.ID)
			got = *s
			if got.Status == st && got.Story[0].Tasks[0].Status == task && !a.executorLive(p.ID) {
				return got.Story[0].Tasks[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("parent = %s, task = %s %q; want %s / %s", got.Status, got.Story[0].Tasks[0].Status, got.Story[0].Tasks[0].Error, st, task)
		return Task{}
	}
	if err := a.Run(p.ID); err != nil {
		t.Fatal(err)
	}
	child := waitParent(PRDBlocked, TaskBlocked).ChildPRDID
	if st, _ := a.prdStatus(child); st != PRDPaused {
		t.Fatalf("child = %s, want paused", st)
	}
	if _, err := a.Resume(child, "operator"); err != nil {
		t.Fatalf("resume child: %v", err)
	}
	waitParent(PRDCompleted, TaskCompleted)
	if n := len(m.Store().ListChildPRDs(p.ID)); n != 1 {
		t.Errorf("children = %d, want 1", n)
	}
}
