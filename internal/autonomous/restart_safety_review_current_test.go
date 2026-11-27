// A plan review's result is saved only for the plan it was started for: the
// Automaton must still exist, and its stored review must still be the one the
// review began from, in the planning run that began it.
package autonomous

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// An earlier plan's review that is still running when the Automaton is reset
// and planned again must not replace the new plan's pending review.
func TestOldPlanReviewNeverChangesANewerPlan(t *testing.T) {
	m, prd, _ := rsReviewFixture(t)
	var plans, reviews atomic.Int32
	reviewing := make(chan int, 2)
	release := []chan struct{}{make(chan struct{}), make(chan struct{})}
	m.decompose = func(DecomposeRequest) (string, error) {
		return rsPlanNamed(fmt.Sprintf("PLAN-%d", plans.Add(1))), nil
	}
	m.SetPlanReview(func(ctx context.Context, r PlanReviewRequest) (PlanReviewVerdict, error) {
		n := int(reviews.Add(1))
		reviewing <- n
		<-release[n-1]
		return PlanReviewVerdict{Ok: true, Summary: fmt.Sprintf("review %d", n)}, nil
	})

	first := crPlan(m, "decompose", prd.ID)
	crWait(t, reviewing, "the first plan's review")
	if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	second := crPlan(m, "decompose", prd.ID)
	crWait(t, reviewing, "the second plan's review")

	close(release[0]) // the earlier plan's review ends while the new one runs
	if err := crWait(t, first, "the first run"); err != nil {
		t.Errorf("the first run: %v", err)
	}
	got := crSnapshot(t, m, prd.ID)
	if got.PlanReview == nil || !got.PlanReview.Pending {
		t.Fatalf("after the earlier review ended, plan review = %+v, want the new plan's pending review", got.PlanReview)
	}

	close(release[1])
	if err := crWait(t, second, "the second run"); err != nil {
		t.Errorf("the second run: %v", err)
	}
	if got := crSnapshot(t, m, prd.ID); got.PlanReview == nil || got.PlanReview.Pending || got.PlanReview.Summary != "review 2" {
		t.Errorf("plan review = %+v, want the new plan's own review (review 2) once it ends", got.PlanReview)
	}
}

// A review that ends after its Automaton was deleted must not bring the
// Automaton back.
func TestPlanReviewEndingAfterDeleteDoesNotRestoreTheAutomaton(t *testing.T) {
	m, prd, _ := rsReviewFixture(t)
	reviewing, release := make(chan struct{}), make(chan struct{})
	m.decompose = func(DecomposeRequest) (string, error) { return rsPlanNamed("PLAN"), nil }
	m.SetPlanReview(func(ctx context.Context, r PlanReviewRequest) (PlanReviewVerdict, error) {
		close(reviewing)
		<-release
		return PlanReviewVerdict{Ok: true, Summary: "late"}, nil
	})

	done := crPlan(m, "decompose", prd.ID)
	crWait(t, reviewing, "the review")
	if err := m.DeletePRD(prd.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	// The run may end with an error once its Automaton is gone.
	_ = crWait(t, done, "the run")
	if _, ok := m.Store().GetPRD(prd.ID); ok {
		t.Error("a review that ended after the delete brought the Automaton back")
	}
}

// A restart that interrupts a plan review runs it again on the next start, and
// that result is saved.
func TestRestartResumedPlanReviewStillSavesItsResult(t *testing.T) {
	m, prd, c := rsReviewFixture(t)
	atReview := t.TempDir()
	m.decompose = func(DecomposeRequest) (string, error) { return rsPlanNamed("PLAN"), nil }
	m.SetPlanReview(func(ctx context.Context, r PlanReviewRequest) (PlanReviewVerdict, error) {
		rsCopyDir(t, m.dataDir, atReview) // the daemon is killed here
		return rsReviewOK(ctx, r)
	})
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatal(err)
	}

	m2, api2 := rsBoot(t, atReview, c, nil)
	m2.SetPlanReview(func(context.Context, PlanReviewRequest) (PlanReviewVerdict, error) {
		return PlanReviewVerdict{Ok: true, Summary: "resumed review"}, nil
	})
	api2.resumeRunningPRDs()
	if err := api2.WaitIdle(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := crSnapshot(t, m2, prd.ID)
	if got.PlanReview == nil || got.PlanReview.Pending || got.PlanReview.Summary != "resumed review" {
		t.Fatalf("plan review = %+v, want the resumed review's saved verdict", got.PlanReview)
	}
}
