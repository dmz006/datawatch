package usagecalc

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// resetCases are configured resets on other weekdays, clock times and zones, with the two
// New York daylight saving weeks and a half-hour zone. now is a moment shortly after the
// reset each one names.
var resetCases = []struct {
	name  string
	spec  ResetSpec
	reset string // the reset instant, RFC 3339
}{
	{"sunday 07:00 New York", ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2026-11-29T07:00:00-05:00"},
	{"wednesday 09:15 Kolkata", ResetSpec{Weekday: time.Wednesday, Clock: "09:15", Zone: "Asia/Kolkata"}, "2026-11-25T09:15:00+05:30"},
	{"friday 23:30 Tokyo", ResetSpec{Weekday: time.Friday, Clock: "23:30", Zone: "Asia/Tokyo"}, "2026-11-27T23:30:00+09:00"},
	{"monday 00:00 UTC", ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}, "2026-11-23T00:00:00Z"},
	{"clocks back, New York", ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2026-11-01T07:00:00-05:00"},
	{"clocks forward, New York", ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2027-03-14T07:00:00-04:00"},
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// TestEstimatedWeekAverageDividesByTheTimeActuallyPassed: half an hour after any configured
// reset, 1 point used is 48 points per 24 hours, not 1 point spread over a longer floor.
func TestEstimatedWeekAverageDividesByTheTimeActuallyPassed(t *testing.T) {
	for _, c := range resetCases {
		t.Run(c.name, func(t *testing.T) {
			reset := mustTime(t, c.reset)
			pct := 91.0
			a := Advise(Input{
				Readings:   []Reading{{At: reset.Add(-12 * time.Hour), Percent: &pct}},
				Reset:      c.spec,
				Now:        reset.Add(30 * time.Minute),
				SinceReset: &WeekEstimate{Points: 1, PointsPerHour: 2},
			})
			if !a.LastResetAt.Equal(reset) {
				t.Fatalf("last reset %v, want %v", a.LastResetAt, reset)
			}
			if math.Abs(a.WeekAvgBurnPer24h-48) > 1e-9 || math.Abs(a.RecentBurnPer24h-48) > 1e-9 {
				t.Fatalf("week average %v recent %v, want 48 and 48", a.WeekAvgBurnPer24h, a.RecentBurnPer24h)
			}
		})
	}
}

// TestFirstZeroReadingUsesTheTokensSinceTheReset: a first reading of 0% says less than a
// point was used; the tokens since the reset say how much, so the burn is not 0.
func TestFirstZeroReadingUsesTheTokensSinceTheReset(t *testing.T) {
	for _, c := range resetCases {
		t.Run(c.name, func(t *testing.T) {
			reset := mustTime(t, c.reset)
			before, zero := 91.0, 0.0
			now := reset.Add(2 * time.Hour)
			a := Advise(Input{
				Readings:   []Reading{{At: reset.Add(-time.Hour), Percent: &before}, {At: now, Percent: &zero}},
				Reset:      c.spec,
				Now:        now,
				SinceReset: &WeekEstimate{Points: 0.5, PointsPerHour: 0.25},
			})
			if a.Percent != 0 || a.Estimated {
				t.Fatalf("percent %v estimated %v, want the 0%% reading", a.Percent, a.Estimated)
			}
			if math.Abs(a.WeekAvgBurnPer24h-6) > 1e-9 || math.Abs(a.RecentBurnPer24h-6) > 1e-9 || !(a.ProjectedEndRecent > 40) {
				t.Fatalf("week average %v recent %v projected %v, want 6, 6 and about 41",
					a.WeekAvgBurnPer24h, a.RecentBurnPer24h, a.ProjectedEndRecent)
			}
		})
	}
}

// TestServiceAsksForTheTokenEstimateOnAZeroReading: the service gets the tokens when the
// readings since the reset show nothing used.
func TestServiceAsksForTheTokenEstimateOnAZeroReading(t *testing.T) {
	f := newServiceFixture(t, Settings{Reset: serviceReset}, nil)
	zero := 0.0
	if _, err := f.store.Append(Reading{At: serviceReadingAt, Percent: &zero, Source: SourceTyped}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	WithWeekEstimator(fakeEstimator(&calls, WeekEstimate{Points: 2, PointsPerHour: 0.5}))(f.svc)
	res, err := f.svc.Advice(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || res.Stale || res.Advice.Estimated || !(res.Advice.RecentBurnPer24h > 0) {
		t.Fatalf("calls %d stale %v advice %s", calls, res.Stale, fmt.Sprint(res.Advice.RecentBurnPer24h))
	}
}

// TestEveryBurnSaysWhatItIsBasedOnAndUnknownIsNotZero: each text form carries one line of
// basis and since when; a burn nothing measures reads unknown, never 0.
func TestEveryBurnSaysWhatItIsBasedOnAndUnknownIsNotZero(t *testing.T) {
	spec := ResetSpec{Weekday: time.Wednesday, Clock: "09:15", Zone: "Asia/Kolkata"}
	reset := mustTime(t, "2026-11-25T09:15:00+05:30")
	at := func(h float64, p float64) Reading {
		v := p
		return Reading{At: reset.Add(time.Duration(h * float64(time.Hour))), Percent: &v}
	}
	for _, c := range []struct {
		basis, line string
		in          Input
	}{
		{BasisReading, "based on your newest reading, since the reset of Wed 09:15 IST",
			Input{Readings: []Reading{at(1, 2)}}},
		{BasisReadings, "based on your readings since the reset of Wed 09:15 IST",
			Input{Readings: []Reading{at(1, 2), at(5, 4)}}},
		{BasisTokens, "based on tokens used since the reset of Wed 09:15 IST",
			Input{Readings: []Reading{at(1, 0)}, SinceReset: &WeekEstimate{Points: 0.2, PointsPerHour: 0.1}}},
		{BasisUnknown, "nothing to measure a burn from since the reset of Wed 09:15 IST",
			Input{Readings: []Reading{at(1, 0)}}},
	} {
		c.in.Reset, c.in.Now = spec, reset.Add(6*time.Hour)
		a := Advise(c.in)
		text := strings.Join(strings.Fields(FormatCLI(AdviceResult{Advice: a})), " ")
		if a.BurnBasis != c.basis || !strings.Contains(text, c.line) {
			t.Errorf("%s: basis %q, text %s", c.basis, a.BurnBasis, text)
		}
		if c.basis != BasisUnknown {
			continue
		}
		for _, want := range []string{"burn unknown", "projected end unknown", "runs out: unknown", "verdict: none yet; the burn is unknown"} {
			if !strings.Contains(text, want) {
				t.Errorf("unknown burn: missing %q in %s", want, text)
			}
		}
		if !a.BurnUnknown || a.Verdict != "" || a.VerdictAvg != "" || strings.Contains(text, "burn 0 points") {
			t.Errorf("unknown burn shown as a figure: %+v %s", a, text)
		}
	}
}

func fakeEstimator(calls *int, est WeekEstimate) WeekEstimator {
	return func(context.Context, []Reading, ResetSpec, time.Time) *WeekEstimate {
		*calls++
		e := est
		return &e
	}
}
