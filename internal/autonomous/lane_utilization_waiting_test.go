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

// Same source: only a task waiting for a slot can be waiting out a back-off.
func TestOnlyAWaitingTaskLosesItsLaneToABackoff(t *testing.T) {
	for status, want := range map[TaskStatus]float64{TaskInProgress: 3, TaskQueued: 2} {
		h := newLaneFillHarness(t, "shadow")
		bo := NewBackoff()
		bo.Clock = func() time.Time { return laneUtilNow }
		bo.Set("claude-code", laneUtilNow.Add(time.Hour), "rate limit", BackoffSourceRateLimit)
		h.m.SetBackoff(bo)
		p := h.addPRD("Backend in back-off: "+string(status), PRDRunning, "any", "")
		utilTaskIn(t, h, p, status, 3, 1)

		c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
		if !near(c.BusySeconds, want*3600) {
			t.Errorf("%s: claude lane busy %v s, want %v", status, c.BusySeconds, want*3600)
		}
	}
}

// Same source: with no back-off known, a waiting task keeps its lane.
func TestTaskWaitingWithNoBackoffKnownStillOccupiesItsLane(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	p := h.addPRD("Waiting for a slot", PRDRunning, "any", "")
	utilTaskIn(t, h, p, TaskWaitingCapacity, 3, 1)

	c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
	if !near(c.BusySeconds, 3*3600) {
		t.Fatalf("claude lane busy %v s, want 10800", c.BusySeconds)
	}
}

// docs/datawatch-definitions.md, "Usage back-off flag": a flag with held models holds only work on those models.
func TestOnlyATaskOnAHeldModelLosesItsLaneToABackoff(t *testing.T) {
	for model, want := range map[string]float64{"opus": 2, "sonnet": 3} {
		h := newLaneFillHarness(t, "shadow")
		bo := NewBackoff()
		bo.Clock = func() time.Time { return laneUtilNow }
		bo.SetWithModels("claude-code", laneUtilNow.Add(time.Hour), "rate limit", BackoffSourceRateLimit, true, "", []string{"opus"})
		h.m.SetBackoff(bo)
		p := h.addPRD("Task on "+model, PRDRunning, "any", "")
		utilTaskIn(t, h, p, TaskWaitingCapacity, 3, 1)
		prds := h.m.store.ListPRDs()
		h.m.store.WithLock(func() {
			for _, q := range prds {
				if q.ID == p.ID {
					q.Story[0].Tasks[0].Model = model
				}
			}
		})

		c := laneByID(t, h.m.LaneUtilization(24*time.Hour, 6, laneUtilNow), "claude-1")
		if !near(c.BusySeconds, want*3600) {
			t.Errorf("%s: claude lane busy %v s, want %v", model, c.BusySeconds, want*3600)
		}
	}
}

// docs/datawatch-definitions.md, "Lane utilization": a task that left its lane before the window is not part of it.
func TestTaskThatLeftItsLaneBeforeTheWindowIsNotRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prd     PRDStatus
		task    TaskStatus
		updated float64
		want    int
	}{
		{"backed off before the window", PRDRunning, TaskWaitingCapacity, 25, 0},
		{"backed off inside the window", PRDRunning, TaskWaitingCapacity, 1, 1},
		{"Automaton ended before the window", PRDCompleted, TaskInProgress, 25, 0},
	} {
		h := newLaneFillHarness(t, "shadow")
		bo := NewBackoff()
		bo.Clock = func() time.Time { return laneUtilNow }
		bo.Set("claude-code", laneUtilNow.Add(time.Hour), "rate limit", BackoffSourceRateLimit)
		h.m.SetBackoff(bo)
		p := h.addPRD(tc.name, tc.prd, "any", "")
		utilTaskIn(t, h, p, tc.task, 30, tc.updated)

		if got := h.m.laneUtilizationTasks(h.m.cfg, ago(24), laneUtilNow); len(got) != tc.want {
			t.Errorf("%s: %d tasks read, want %d", tc.name, len(got), tc.want)
		}
	}
}
