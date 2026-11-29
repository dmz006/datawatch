package usagecalc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestAutoLaneCapReadsTheWeekAverage: an early burst lowers the displayed lane suggestion
// but not the figure the auto lane cap reads; a real week of overuse lowers both.
func TestAutoLaneCapReadsTheWeekAverage(t *testing.T) {
	spec := ResetSpec{Weekday: time.Tuesday, Clock: "14:00", Zone: "Europe/Berlin"}
	reset := time.Date(2026, 11, 24, 13, 0, 0, 0, time.UTC)
	now := reset.Add(5 * time.Minute)
	old := 91.0
	lanes := 3
	in := Input{Readings: []Reading{{At: reset.Add(-12 * time.Hour), Percent: &old}}, Reset: spec, Now: now,
		Lanes: 3, RecentLanes: &lanes, MaxLanes: 3, SinceReset: &WeekEstimate{Points: 0.37, PointsPerHour: 4.44}}
	a := Advise(in)
	l := a.JobLimit
	if l == nil || a.CapLanes() != 3 {
		t.Fatalf("job limit %+v", l)
	}
	if want := 0.37 + 0.37/3*(168-5.0/60); l.ProjectedEnd < want-0.01 || l.ProjectedEnd > want+0.01 || l.BurnPer24h < 2.95 || l.BurnPer24h > 2.97 {
		t.Fatalf("projected %v burn %v", l.ProjectedEnd, l.BurnPer24h)
	}
	if !(a.ProjectedEndRecent > 700) || a.Advice.LanesSuggested != 1 {
		t.Fatalf("the displayed estimate changed: %v, %d lanes", a.ProjectedEndRecent, a.Advice.LanesSuggested)
	}
	if d := DecideAdviceLanes(a, 0, 3, 3); d.Target != 3 || d.Direction != AutoLanesUnchanged || !strings.Contains(d.Reason, "week average") {
		t.Fatalf("%+v", d)
	}
	for _, text := range []string{FormatCLI(AdviceResult{Advice: a}), FormatComm(AdviceResult{Advice: a})} {
		if !strings.Contains(text, "can restrict jobs") {
			t.Errorf("the text does not say which figure restricts:\n%s", text)
		}
	}

	// 72 points three days in averages to 168%: the cap comes down.
	in.Now, in.SinceReset = reset.Add(72*time.Hour), &WeekEstimate{Points: 72, PointsPerHour: 0}
	if a = Advise(in); a.CapLanes() != 1 || a.Advice.LanesSuggested != 3 {
		t.Fatalf("cap %d, displayed %d, limit %+v", a.CapLanes(), a.Advice.LanesSuggested, a.JobLimit)
	}

	// A reading is divided by the time up to it, over at least 3 hours.
	two := 2.0
	a = Advise(Input{Readings: []Reading{{At: reset.Add(time.Hour), Percent: &two}}, Reset: spec, Now: reset.Add(9 * time.Hour)})
	if l = a.JobLimit; l == nil || l.BurnPer24h != 16 || a.WeekAvgBurnPer24h != 48 {
		t.Fatalf("%+v, displayed week average %v", l, a.WeekAvgBurnPer24h)
	}

	// With nothing to measure, the figures are not written as 0.
	zero := 0.0
	a = Advise(Input{Readings: []Reading{{At: reset.Add(time.Hour), Percent: &zero}}, Reset: spec, Now: reset.Add(time.Hour)})
	b, err := json.Marshal(a.JobLimit)
	if err != nil || strings.Contains(string(b), "burn_per_24h") || strings.Contains(string(b), "projected_end") || !strings.Contains(string(b), `"unknown":true`) {
		t.Fatalf("%s %v", b, err)
	}
}
