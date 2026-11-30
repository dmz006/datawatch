package autonomous

import (
	"context"
	"testing"
	"time"
)

// The launch count is on disk while the launch is under way, and the check of a
// replacement worker knows an earlier one was started.
func TestWorkerLaunchIsRecordedBeforeTheWorkerStarts(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, Config{Enabled: true, AutoFixRetries: 1}, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, err := m.CreatePRD("spec", "/proj", "", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	_ = m.Store().SetStories(prd.ID, []Story{{Title: "S1", Tasks: []Task{{Title: "T1", Spec: "do it"}}}})
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDApproved
	_ = m.Store().SavePRD(prd)

	var onDisk []int
	var replaced []bool
	next := spawnSequence("a", "b")
	spawn := func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		// What a daemon killed right now would read back.
		st, serr := NewStore(dir)
		if serr != nil {
			t.Fatalf("reload store: %v", serr)
		}
		tk, ok := st.TaskSnapshot(req.TaskID)
		if !ok {
			t.Fatalf("task %s not stored", req.TaskID)
		}
		onDisk = append(onDisk, tk.WorkerLaunches)
		return next(ctx, req)
	}
	if err := m.Run(context.Background(), prd.ID, spawn, func(_ context.Context, _ *PRD, tk *Task) (VerificationResult, error) {
		replaced = append(replaced, tk.HadEarlierWorker())
		return VerificationResult{OK: len(replaced) > 1, Summary: "s", VerifiedAt: time.Now()}, nil
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(onDisk) != 2 || onDisk[0] != 1 || onDisk[1] != 2 {
		t.Fatalf("worker_launches on disk during each launch = %v, want [1 2]", onDisk)
	}
	if len(replaced) != 2 || replaced[0] || !replaced[1] {
		t.Fatalf("replacement seen by each check = %v, want [false true]", replaced)
	}
}
