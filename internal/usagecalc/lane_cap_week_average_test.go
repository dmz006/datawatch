package usagecalc

import (
	"math"
	"testing"
	"time"
)

// The lane cap reads the week average the burn guard ladder reads: the points used since the
// reset, up to now, over the time passed since the reset (at least 3 hours). With a reading
// in the week the points used are the reading plus the tokens since it (SinceReset), so the
// average is taken to now, not to the newest reading.
var laneCapSpec = ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}

func TestLaneCapWeekAverageReadsTheTokensToNow(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	at := func(h float64) time.Time { return reset.Add(time.Duration(h * float64(time.Hour))) }
	pct := func(p float64) *float64 { return &p }
	for _, c := range []struct {
		name       string
		readings   []Reading
		now        float64
		points     float64
		pointsHour float64
		wantRate   float64 // points per 24 hours of the week average
		wantEnd    float64 // projected end of the week, percent
	}{
		// 20% at 5h, idle tokens to 100h: 20 points over 100 hours.
		{"idle after a reading", []Reading{{At: at(5), Percent: pct(20)}}, 100, 20, 0, 4.8, 33.6},
		// 30% at 72h, then 2 points an hour to 92h: 70 points over 92 hours.
		{"overuse after a reading", []Reading{{At: at(72), Percent: pct(30)}}, 92, 70, 2, 70.0 / 92 * 24, 127.8},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := Advise(Input{
				Readings:   c.readings,
				Reset:      laneCapSpec,
				Now:        at(c.now),
				SinceReset: &WeekEstimate{Points: c.points, PointsPerHour: c.pointsHour},
			})
			l := a.JobLimit
			if l == nil || l.Unknown {
				t.Fatalf("job limit %+v, want a known week average", l)
			}
			if math.Abs(l.BurnPer24h-c.wantRate) > 0.05 || math.Abs(l.ProjectedEnd-c.wantEnd) > 0.1 {
				t.Fatalf("week average burn %.2f per 24h, projected %.2f%%; want %.2f and %.2f",
					l.BurnPer24h, l.ProjectedEnd, c.wantRate, c.wantEnd)
			}
		})
	}
}
