package autonomous

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestForcedRunSetsOldProofAside: a forced run of shipped work moves the old
// completion proof to history, so nothing can finish the run from it.
func TestForcedRunSetsOldProofAside(t *testing.T) {
	m, _ := newHoldManager(t)
	prd := newShippedPRD(t, m, "shipped", PRDApproved, shippedRelease, shippedCommit)
	mergedAt := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	prd.MergedAt, prd.ShippedSource = &mergedAt, ShippedSourceMergeStep
	prd.Landing = &Landing{State: LandingLanded, Commit: shippedCommit, Actor: "merge"}
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	out, err := m.ForceClosedWork(prd.ID, "alice", "the release was reverted")
	if err != nil {
		t.Fatal(err)
	}
	if out.MergeCommit != "" || out.MergedAt != nil || out.MergedInRelease != "" || out.ShippedSource != "" || out.Landing != nil || out.IsShipped() {
		t.Fatalf("old proof is still current: commit=%q at=%v release=%q source=%q landing=%+v",
			out.MergeCommit, out.MergedAt, out.MergedInRelease, out.ShippedSource, out.Landing)
	}
	if len(out.ProofHistory) != 1 {
		t.Fatalf("history = %+v, want one entry", out.ProofHistory)
	}
	h := out.ProofHistory[0]
	if h.MergeCommit != shippedCommit || h.Release != shippedRelease || h.ShippedSource != ShippedSourceMergeStep ||
		h.MergedAt == nil || !h.MergedAt.Equal(mergedAt) || h.Landing == nil || h.Landing.Commit != shippedCommit ||
		h.Actor != "alice" || !strings.Contains(h.Why, "the release was reverted") || h.At.IsZero() {
		t.Fatalf("history entry lost something: %+v", h)
	}
	// It survives a reload of the store.
	reloaded, err := NewStore(filepath.Dir(m.store.dir))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := reloaded.GetPRD(prd.ID); !ok || len(p.ProofHistory) != 1 || p.ProofHistory[0].MergeCommit != shippedCommit || p.MergeCommit != "" {
		t.Fatalf("after reload: found=%v %+v", ok, p)
	}
}

// A landing that is not "landed" is not proof: it stays, so a branch that
// still has to land stays guarded.
func TestForcedRunKeepsAPendingLanding(t *testing.T) {
	m, _ := newHoldManager(t)
	prd := newShippedPRD(t, m, "shipped", PRDApproved, shippedRelease, shippedCommit)
	prd.Landing = &Landing{State: LandingPending, Actor: "test"}
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	out, err := m.ForceClosedWork(prd.ID, "alice", "on purpose")
	if err != nil {
		t.Fatal(err)
	}
	if out.Landing == nil || out.Landing.State != LandingPending || len(out.ProofHistory) != 1 || out.ProofHistory[0].Landing != nil {
		t.Fatalf("landing = %+v history = %+v", out.Landing, out.ProofHistory)
	}
}

// A second force for the same commit is refused as already forced, both right
// after the force and after the same commit is recorded as shipped again.
// A forced run of an Automaton that already carries the force just runs.
func TestForceTwiceForTheSameCommitIsRefused(t *testing.T) {
	m, _ := newHoldManager(t)
	prd := newShippedPRD(t, m, "shipped", PRDApproved, shippedRelease, shippedCommit)
	if _, err := m.ForceClosedWork(prd.ID, "alice", "on purpose"); err != nil {
		t.Fatal(err)
	}
	want := "already carries a force for commit " + shortCommit(shippedCommit)
	if _, err := m.ForceClosedWork(prd.ID, "alice", "again"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("second force = %v, want %q", err, want)
	}
	if err := (&API{M: m}).RunForced(prd.ID, "alice", "again"); err != nil {
		t.Fatalf("a forced run of forced work must just run: %v", err)
	}
	if got, _ := m.Store().GetPRD(prd.ID); got.Status != PRDRunning || len(shippedDecisions(got, DecisionClosedWorkOverride)) != 1 {
		t.Fatalf("status %s, overrides %d", got.Status, len(shippedDecisions(got, DecisionClosedWorkOverride)))
	}
	if _, err := m.RecordPRDShipped(prd.ID, shippedRelease, time.Time{}, shippedCommit, ShippedSourceBackfill); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ForceClosedWork(prd.ID, "alice", "once more"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("force after the same commit was recorded again = %v, want %q", err, want)
	}
}
