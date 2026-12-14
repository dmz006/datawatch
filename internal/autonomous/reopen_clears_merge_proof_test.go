package autonomous

import "testing"

func shippedCompletedRig(t *testing.T, status PRDStatus) *mergedFinishRig {
	t.Helper()
	r := mergedFinishFixture(t, "abc123def456", &mergedFinishGit{inMain: true})
	m := r.m
	p, _ := m.Store().GetPRD(r.prd.ID)
	m.Store().WithLock(func() {
		p.Status = status
		p.MergedInRelease = "v9.1.0"
		p.ShippedRefusal = &ShippedRefusalRecord{Release: "v9.1.0"}
	})
	if err := m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	return r
}

// docs/datawatch-definitions.md line 1020 (**Completed**): "an open one does not
// [read Completed] without a shipped record". A reopened Automaton has none.
func TestReopenedAutomatonWithNothingChangedDoesNotReadCompleted(t *testing.T) {
	check := func(t *testing.T, r *mergedFinishRig, wantStatus PRDStatus) {
		t.Helper()
		got, _ := r.m.Store().SnapshotPRD(r.prd.ID)
		if got.Status != wantStatus {
			t.Fatalf("status = %q; want %q", got.Status, wantStatus)
		}
		if hasShippedRecord(got) || got.MergeCommit != "" || got.MergedInRelease != "" {
			t.Fatalf("old merge proof kept: commit %q release %q", got.MergeCommit, got.MergedInRelease)
		}
		if len(got.ProofHistory) != 1 || got.ProofHistory[0].MergeCommit != "abc123def456" || got.ProofHistory[0].Release != "v9.1.0" {
			t.Fatalf("proof history = %+v; want the old commit and release", got.ProofHistory)
		}
		if n := decisionCount(t, r.m, r.prd.ID, DecisionClosedOutcomeCleared); n != 1 {
			t.Errorf("proof-cleared decisions = %d; want 1", n)
		}
		if PRDEffectiveDisplayStatus(got, true) == CompletedDisplayStatus {
			t.Errorf("displayed status reads completed")
		}
		if got.ShippedRefusal != nil {
			t.Errorf("shipped refusal kept: %+v", got.ShippedRefusal)
		}
		if code, _ := closedWorkRefusal(got); code != "" {
			t.Errorf("closedWorkRefusal = %q; want none", code)
		}
	}
	t.Run("reset to draft", func(t *testing.T) {
		r := shippedCompletedRig(t, PRDCompleted)
		if _, err := r.m.ResetToDraft(r.prd.ID, "operator"); err != nil {
			t.Fatal(err)
		}
		check(t, r, PRDDraft)
	})
	t.Run("task reset of a completed Automaton", func(t *testing.T) {
		r := shippedCompletedRig(t, PRDCompleted)
		if _, err := r.m.ResetTask(r.prd.ID, r.prd.Story[0].Tasks[0].ID, "operator", true); err != nil {
			t.Fatal(err)
		}
		check(t, r, PRDRunning)
	})
	t.Run("recovery of an already pending task", func(t *testing.T) {
		r := shippedCompletedRig(t, PRDCompleted)
		r.m.Store().WithLock(func() { r.prd.Story[0].Tasks[0].Status = TaskPending })
		if _, err := r.m.ResetTask(r.prd.ID, r.prd.Story[0].Tasks[0].ID, "operator", true); err != nil {
			t.Fatal(err)
		}
		check(t, r, PRDRunning)
	})
	t.Run("task reset while a closed outcome still stands", func(t *testing.T) {
		r := shippedCompletedRig(t, PRDRunning)
		r.m.Store().WithLock(func() { r.prd.ClosedOutcome = "delivered" })
		if _, err := r.m.ResetTask(r.prd.ID, r.prd.Story[0].Tasks[0].ID, "operator", true); err != nil {
			t.Fatal(err)
		}
		got, _ := r.m.Store().SnapshotPRD(r.prd.ID)
		if got.MergeCommit != "" || len(got.ProofHistory) != 1 {
			t.Fatalf("old merge proof kept: commit %q history %d", got.MergeCommit, len(got.ProofHistory))
		}
	})
	// A retry of one task on an Automaton that was never closed keeps its proof.
	t.Run("task retry on a running Automaton", func(t *testing.T) {
		r := shippedCompletedRig(t, PRDRunning)
		if _, err := r.m.ResetTask(r.prd.ID, r.prd.Story[0].Tasks[0].ID, "operator", true); err != nil {
			t.Fatal(err)
		}
		got, _ := r.m.Store().SnapshotPRD(r.prd.ID)
		if got.MergeCommit != "abc123def456" || len(got.ProofHistory) != 0 {
			t.Fatalf("proof cleared on a task retry: commit %q history %d", got.MergeCommit, len(got.ProofHistory))
		}
	})
}
