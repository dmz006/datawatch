package autonomous

import (
	"testing"
	"time"
)

func utilTaskIn(t *testing.T, h *laneFillHarness, p *PRD, status TaskStatus, started, updated float64) {
	t.Helper()
	s, err := h.m.store.AddStory(p.ID, "Stage", "")
	if err != nil {
		t.Fatal(err)
	}
	tk, err := h.m.store.AddTask(p.ID, s.ID, "work", "spec", nil)
	if err != nil {
		t.Fatal(err)
	}
	st := ago(started)
	h.m.store.MutateTask(tk.ID, func(x *Task) {
		x.CreatedAt = ago(started + 1)
		x.Backend, x.Status, x.StartedAt = "claude-code", status, &st
	})
	// MutateTask stamps the real clock, so the last update is set in place.
	prds := h.m.store.ListPRDs()
	h.m.store.WithLock(func() {
		for _, q := range prds {
			for si := range q.Story {
				for ti := range q.Story[si].Tasks {
					if q.Story[si].Tasks[ti].ID == tk.ID {
						q.Story[si].Tasks[ti].UpdatedAt = ago(updated)
					}
				}
			}
		}
	})
}

// Lane counts and occupancy are true (defect 69cc0001 of feature 08-F038): a finished Automaton frees its lane.
func TestAutomatonWaitingForMergeDoesNotOccupyALane(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	p := h.addPRD("Done, branch not landed", PRDCompleted, "any", "")
	p.Landing = &Landing{State: LandingPending, At: ago(1)}
	if err := h.m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	utilTaskIn(t, h, p, TaskInProgress, 3, 1)

	c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
	if !near(c.BusySeconds, 2*3600) {
		t.Fatalf("claude lane busy %v s, want 7200: a completed Automaton waiting for its merge holds no lane", c.BusySeconds)
	}
}

// Lane counts and occupancy are true (defect 69cc0001 of feature 08-F038): a finished Automaton frees its lane.
func TestAutomatonInBackoffDoesNotOccupyALane(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	bo := NewBackoff()
	bo.Clock = func() time.Time { return laneUtilNow }
	bo.Set("claude-code", laneUtilNow.Add(time.Hour), "rate limit", BackoffSourceRateLimit)
	h.m.SetBackoff(bo)
	p := h.addPRD("Waiting for the back-off to end", PRDRunning, "any", "")
	utilTaskIn(t, h, p, TaskWaitingCapacity, 3, 1)

	c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
	if !near(c.BusySeconds, 2*3600) {
		t.Fatalf("claude lane busy %v s, want 7200: a task waiting out a back-off holds no lane", c.BusySeconds)
	}
}

// docs/datawatch-definitions.md, "Lane utilization": a failed, needs_review or held Automaton holds no lane.
func TestAutomatonStoppedForTheOperatorDoesNotOccupyALane(t *testing.T) {
	for _, status := range []PRDStatus{PRDFailed, PRDNeedsReview, PRDHeld} {
		h := newLaneFillHarness(t, "shadow")
		p := h.addPRD("Stopped: "+string(status), status, "any", "")
		utilTaskIn(t, h, p, TaskInProgress, 3, 1)

		c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
		if !near(c.BusySeconds, 2*3600) {
			t.Errorf("%s: claude lane busy %v s, want 7200", status, c.BusySeconds)
		}
	}
}

// Same source: only a task waiting out its own backend's back-off holds no lane.
func TestTaskWaitingWithoutABackoffStillOccupiesItsLane(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	bo := NewBackoff()
	bo.Clock = func() time.Time { return laneUtilNow }
	bo.Set("ollama", laneUtilNow.Add(time.Hour), "rate limit", BackoffSourceRateLimit)
	h.m.SetBackoff(bo)
	p := h.addPRD("Waiting for a slot", PRDRunning, "any", "")
	utilTaskIn(t, h, p, TaskWaitingCapacity, 3, 1)

	c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
	if !near(c.BusySeconds, 3*3600) {
		t.Fatalf("claude lane busy %v s, want 10800", c.BusySeconds)
	}
}
