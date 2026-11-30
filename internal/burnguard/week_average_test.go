package burnguard

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// weekAvgCases are resets on several weekdays and zones, and the 169 and 167 hour New York
// daylight saving weeks.
var weekAvgCases = []struct {
	name, reset string
	spec        usagecalc.ResetSpec
	hours       float64
}{
	{"monday UTC", "2026-11-23T00:00:00Z", usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}, 168},
	{"tuesday 14:00 Berlin", "2026-11-24T14:00:00+01:00", usagecalc.ResetSpec{Weekday: time.Tuesday, Clock: "14:00", Zone: "Europe/Berlin"}, 168},
	{"clocks back, New York", "2026-10-25T07:00:00-04:00", usagecalc.ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, 169},
	{"clocks forward, New York", "2027-03-07T07:00:00-05:00", usagecalc.ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, 167},
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

// TestEarlyBurstTakesNoStep: 0.37 points 5 minutes after the reset is a week average over 3
// hours, about 21% at the reset. The displayed estimate stays as it was, far over.
func TestEarlyBurstTakesNoStep(t *testing.T) {
	for _, c := range weekAvgCases {
		t.Run(c.name, func(t *testing.T) {
			reset := mustReset(t, c.reset)
			now := reset.Add(5 * time.Minute)
			p := Project(ProjectInput{Readings: []usagecalc.Reading{calPct(reset.Add(-12*time.Hour), 91)}, Reset: c.spec,
				Now: now, Buckets: []Bucket{calBucket(reset, 370_000)}, Through: now, Coef: calWriteOnly})
			l := p.JobLimit
			want := 0.37 + 0.37/3*(c.hours-5.0/60)
			if l == nil || !near(l.PointsPerHour, 0.37/3) || !near(l.Projected, want) || l.Over || !(want > 20 && want < 22) {
				t.Fatalf("job limit %+v, want %.2f%%", l, want)
			}
			if !(p.Projected > 700) {
				t.Fatalf("the displayed estimate changed: %v", p.Projected)
			}
			lad, _ := NewLadder(nil)
			d := frTick(t, lad, p, frSettings(defaultGap))
			if d.Changed || !near(d.Projected, want) || !near(d.PointsPerHour, 0.37/3) {
				t.Fatalf("decision %+v", d)
			}
			if !strings.Contains(d.Reason, "at least 3 hours") {
				t.Fatalf("the reason does not name the figure: %q", d.Reason)
			}
		})
	}
}

var avgSpec = usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}
var avgReset = time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)

// overuse is a 30% reading 72 hours in, then 2 points per hour of tokens up to burnTo
// hours. With follow, a reading that agrees with the tokens is entered at now.
func overuse(now, burnTo int, follow bool) Projection {
	at := func(h int) time.Time { return avgReset.Add(time.Duration(h) * time.Hour) }
	rs := []usagecalc.Reading{calPct(at(72), 30)}
	if follow {
		rs = append(rs, calPct(at(now), 30+2*float64(min(now, burnTo)-72)))
	}
	var b []Bucket
	for h := 72; h < min(now, burnTo); h++ {
		b = append(b, calBucket(at(h), 2e6))
	}
	return Project(ProjectInput{Readings: rs, Reset: avgSpec, Now: at(now), Buckets: b, Through: at(now), Coef: calWriteOnly})
}

// TestSustainedOveruseStillSteps: the target is 95 (100 less the 5 point safety margin) and
// the ladder's own margin is 2, so a step needs more than 97% at the reset. At 77 hours
// 40 points average to 87.3%; at 82 hours 50 points average to 102.4%. It releases only
// when the same average falls below 93%, however low the recent burn already is.
func TestSustainedOveruseStillSteps(t *testing.T) {
	for _, follow := range []bool{true, false} {
		set := frSettings(defaultGap)
		if !follow {
			// With no later reading the shipped gap check is turned off here; the next test has it on.
			set = frSettings(0)
		}
		lad, _ := NewLadder(nil)
		p := overuse(77, 82, follow)
		if p.Target != 95 || !near(p.JobLimit.Projected, 40.0*168/77) {
			t.Fatalf("follow %v at 77h: %+v", follow, p.JobLimit)
		}
		if d := frTick(t, lad, p, set); d.Changed {
			t.Fatalf("follow %v: a step 5 hours in: %+v", follow, d)
		}
		p = overuse(82, 82, follow)
		if !near(p.JobLimit.Projected, 50.0*168/82) {
			t.Fatalf("follow %v at 82h: %+v", follow, p.JobLimit)
		}
		if d := frTick(t, lad, p, set); d.Direction != DirectionClimb {
			t.Fatalf("follow %v: no step 10 hours in: %+v", follow, d)
		}
		// The use stops at 82 hours. 85h: 98.8%, still over. 89h: 94.4%, within the margin.
		for _, h := range []int{85, 89} {
			if d := frTick(t, lad, overuse(h, 82, follow), set); d.Direction == DirectionStepBack {
				t.Fatalf("follow %v: released at %dh: %+v", follow, h, d)
			}
			for len(lad.State().Applied) > 1 {
				lad.release(2)
			}
		}
		// 91h: 92.3%, under 93: released.
		if d := frTick(t, lad, overuse(91, 82, follow), set); d.Direction != DirectionStepBack {
			t.Fatalf("follow %v: not released at 91h: %+v", follow, d)
		}
	}
}

// TestOldReadingStillHoldsTheTokenFigureUnderTheGapCheck records, for the owner: with the
// shipped 25 point gap check and no reading since 72 hours, the readings alone still say 70%,
// the lower figure decides, and the tokens alone take no step.
func TestOldReadingStillHoldsTheTokenFigureUnderTheGapCheck(t *testing.T) {
	p := overuse(82, 82, false)
	if !near(p.JobLimit.AdviceProjected, 70) {
		t.Fatalf("readings-only week average %v, want 70", p.JobLimit.AdviceProjected)
	}
	lad, _ := NewLadder(nil)
	if d := frTick(t, lad, p, frSettings(defaultGap)); d.Changed || !strings.Contains(d.Reason, "using the lower") {
		t.Fatalf("%+v", d)
	}
}

// TestJobLimitOfOtherProjections: a week with no reading, a metered period and an entry
// with its own target all restrict on the week average.
func TestJobLimitOfOtherProjections(t *testing.T) {
	now := avgReset.Add(time.Hour)
	spend := 10.0
	m := ProjectMetered(ProjectInput{Readings: []usagecalc.Reading{{At: now, SpendUSD: &spend}}, Reset: avgSpec, Now: now}, 1000)
	if l := m.JobLimit; l == nil || !near(l.PointsPerHour, 10.0/3) || !near(l.Projected, 10+10.0/3*167) || l.AdviceProjected != l.Projected {
		t.Fatalf("metered %+v", l)
	}
	e := ProjectEntry(EntryProjectInput{PeriodTarget: 20, ProjectInput: ProjectInput{
		Readings: []usagecalc.Reading{calPct(avgReset.Add(-time.Hour), 50)}, Reset: avgSpec, Now: now,
		Buckets: []Bucket{calBucket(avgReset, 370_000)}, Through: now, Coef: calWriteOnly}})
	if l := e.JobLimit; !e.Estimated || l == nil || !near(l.PointsPerHour, 0.37/3) || !near(l.OverBy, l.Projected-15) || !l.Over {
		t.Fatalf("own target %+v %+v", e, l)
	}
}

// TestUnknownFiguresAreLeftOutOfTheJSON: a value that is not known is not written as 0.
func TestUnknownFiguresAreLeftOutOfTheJSON(t *testing.T) {
	keys := func(v any) map[string]any {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	absent := func(name string, m map[string]any, ks ...string) {
		for _, k := range ks {
			if _, ok := m[k]; ok {
				t.Errorf("%s: %s is written as %v", name, k, m[k])
			}
		}
	}
	need := keys(Projection{Needs: usagecalc.NeedsReading})
	absent("no reading", need, "projected", "over_by", "points_per_hour", "estimated_now", "percent_at_reading", "line", "target", "read_at", "next_reset")
	unk := Project(ProjectInput{Readings: []usagecalc.Reading{calPct(avgReset.Add(time.Hour), 0)}, Reset: avgSpec,
		Now: avgReset.Add(2 * time.Hour), Coef: calWriteOnly})
	m := keys(unk)
	absent("unknown burn", m, "projected", "over_by", "over", "points_per_hour", "advice_projected")
	if m["burn_unknown"] != true || m["target"] != 95.0 {
		t.Errorf("unknown burn: %v", m)
	}
	l, _ := m["job_limit"].(map[string]any)
	absent("unknown job limit", l, "projected", "over_by", "points_per_hour", "advice_projected", "over", "used_points")
	if l["unknown"] != true {
		t.Errorf("job limit %v", l)
	}
	lad, _ := NewLadder(nil)
	d := keys(frTick(t, lad, Projection{Needs: usagecalc.NeedsReading}, frSettings(defaultGap)))
	absent("decision with no projection", d, "projected", "over_by", "points_per_hour", "line", "gap", "guard_projected", "advice_projected", "allowed_per_hour")
	// A known 0 is still written.
	known := keys(Project(ProjectInput{Readings: []usagecalc.Reading{calPct(avgReset.Add(time.Hour), 2)}, Reset: avgSpec,
		Now: avgReset.Add(time.Hour), Coef: calWriteOnly}))
	if _, ok := known["points_since_reading"]; !ok {
		t.Errorf("a known 0 was left out: %v", known)
	}
}
