package usagecalc

import (
	"testing"
	"time"
)

// TestAutoLaneCapSpecialItemEdges: finish-early sets no target, so special items still
// reach the operator maximum above max_lanes; and the burn guard's week average limits
// them even while the advice itself still needs a reading.
func TestAutoLaneCapSpecialItemEdges(t *testing.T) {
	spec := ResetSpec{Weekday: time.Tuesday, Clock: "14:00", Zone: "UTC"}
	reset := time.Date(2026, 11, 24, 14, 0, 0, 0, time.UTC)
	over := 90.0
	in := Input{Reset: spec, Now: reset.Add(72 * time.Hour), MaxLanes: 3, Policy: PolicyFinishEarly,
		Readings: []Reading{{At: reset.Add(72 * time.Hour), Percent: &over}}}
	if d := DecideAdviceLanes(Advise(in), 280, 5, 5); d.Target != 5 {
		t.Errorf("finish-early: %+v, want 5", d)
	}

	in.Policy, in.Readings = PolicyUseAll, nil
	a := Advise(in)
	if a.Needs == "" {
		t.Fatalf("the advice does not need input: %+v", a.JobLimit)
	}
	if d := DecideAdviceLanes(a, 280, 4, 4); d.Target != 4 {
		t.Errorf("no week average: %+v, want 4", d)
	}
	heavy := WeekAverage{Known: true, UsedPoints: 90, PointsPerHour: 1, DaysLeft: 4}
	if d := DecideLaneCap(a, heavy, 280, 4, 4); d.Target != 1 || d.Direction != AutoLanesDown {
		t.Errorf("guard's average over: %+v, want 1 down", d)
	}
	light := WeekAverage{Known: true, UsedPoints: 5, PointsPerHour: 0.07, DaysLeft: 4}
	if d := DecideLaneCap(a, light, 280, 4, 1); d.Target != 4 {
		t.Errorf("guard's average with room: %+v, want 4", d)
	}
}
