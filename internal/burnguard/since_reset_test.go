package burnguard

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// resetCases are configured resets on other weekdays, clock times and zones, with the two
// New York daylight saving weeks. The instants fall on a quarter hour in UTC at worst.
var resetCases = []struct {
	name  string
	spec  usagecalc.ResetSpec
	reset string
}{
	{"sunday 07:00 New York", usagecalc.ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2026-11-29T07:00:00-05:00"},
	{"tuesday 14:00 Berlin", usagecalc.ResetSpec{Weekday: time.Tuesday, Clock: "14:00", Zone: "Europe/Berlin"}, "2026-11-24T14:00:00+01:00"},
	{"friday 23:00 Tokyo", usagecalc.ResetSpec{Weekday: time.Friday, Clock: "23:00", Zone: "Asia/Tokyo"}, "2026-11-27T23:00:00+09:00"},
	{"monday 00:00 UTC", usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}, "2026-11-23T00:00:00Z"},
	{"clocks back, New York", usagecalc.ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2026-11-01T07:00:00-05:00"},
	{"clocks forward, New York", usagecalc.ResetSpec{Weekday: time.Sunday, Clock: "07:00", Zone: "America/New_York"}, "2027-03-14T07:00:00-04:00"},
}

func mustReset(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at.UTC()
}

// aroundReset is heavy use in the hour before the reset and one million cache-write tokens
// (one point at calWriteOnly) in the hour after it, read one hour after the reset.
func aroundReset(reset time.Time) (now time.Time, b []Bucket) {
	return reset.Add(time.Hour), []Bucket{calBucket(reset.Add(-time.Hour), 50e6), calBucket(reset, 1e6)}
}

// TestRateAfterTheResetCountsOnlyTheNewWeek: one hour into any configured week with no
// reading, the rate is the point used since the reset over that hour. The 50 points of the
// hour before the reset are in neither the rate nor the projection.
func TestRateAfterTheResetCountsOnlyTheNewWeek(t *testing.T) {
	for _, c := range resetCases {
		t.Run(c.name, func(t *testing.T) {
			reset := mustReset(t, c.reset)
			now, b := aroundReset(reset)
			pct := 91.0
			p := Project(ProjectInput{Readings: []usagecalc.Reading{{At: reset.Add(-12 * time.Hour), Percent: &pct}},
				Reset: c.spec, Now: now, Buckets: b, Through: now, Coef: calWriteOnly})
			if p.Needs != "" || !p.Estimated {
				t.Fatalf("%+v", p)
			}
			if !approx(p.PointsPerHour, 1) || !approx(p.WorkerPointsPerHour+p.OtherPointsPerHour, 1) {
				t.Fatalf("rate %v (worker %v other %v), want 1", p.PointsPerHour, p.WorkerPointsPerHour, p.OtherPointsPerHour)
			}
			if want := 1 + p.HoursLeft; math.Abs(p.Projected-want) > 1e-6 {
				t.Fatalf("projected %v, want %v", p.Projected, want)
			}
		})
	}
}

// TestFirstZeroReadingKeepsTheKnownBurn: a 0% reading entered just now does not drop the
// burn and the projection to 0.
func TestFirstZeroReadingKeepsTheKnownBurn(t *testing.T) {
	for _, c := range resetCases {
		for _, after := range []time.Duration{time.Hour, 10 * time.Hour} {
			reset := mustReset(t, c.reset)
			now := reset.Add(after)
			b := []Bucket{calBucket(now.Add(-time.Hour), 1e6)}
			zero := 0.0
			p := Project(ProjectInput{Readings: []usagecalc.Reading{{At: now, Percent: &zero}},
				Reset: c.spec, Now: now, Buckets: b, Through: now, Coef: calWriteOnly})
			// One point in the time passed, or in the 3 hour window once that has passed.
			want := 1 / math.Min(after.Hours(), DefaultRateWindow.Hours())
			if !approx(p.PointsPerHour, want) || !(p.Projected > 40) || !(p.AdviceProjected > 0) {
				t.Errorf("%s +%v: rate %v want %v, projected %v, advice %v", c.name, after, p.PointsPerHour, want, p.Projected, p.AdviceProjected)
			}
		}
	}
}

// TestReadingRateNeverSpansTheReset: last week's 1% and this week's 3% are not a rise of 2
// points; neither the burn nor the calibration may use that pair.
func TestReadingRateNeverSpansTheReset(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	rs := []usagecalc.Reading{
		calPct(reset.Add(-20*time.Hour), 0.5), calPct(reset.Add(-10*time.Hour), 1), calPct(reset.Add(10*time.Hour), 3),
	}
	b := []Bucket{calBucket(reset.Add(-15*time.Hour), 5e5), calBucket(reset.Add(-5*time.Hour), 80e6)}
	p := Project(ProjectInput{Readings: rs, Reset: usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"},
		Now: reset.Add(20 * time.Hour), Buckets: b, Coef: calWriteOnly})
	if p.ReadingPointsPerHour != 0 || !approx(p.CalibrationRatio, 1) {
		t.Fatalf("reading rate %v, calibration %v; want 0 and 1", p.ReadingPointsPerHour, p.CalibrationRatio)
	}
}

// TestFirstReadingWithNoTokensIsAveragedSinceTheReset: with no token data the best rate
// from one reading is the usage since the reset over the time passed, not 0.
func TestFirstReadingWithNoTokensIsAveragedSinceTheReset(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	p := Project(ProjectInput{Readings: []usagecalc.Reading{calPct(reset.Add(10*time.Hour), 5)},
		Reset: usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"},
		Now:   reset.Add(20 * time.Hour), Coef: calWriteOnly})
	if !approx(p.PointsPerHour, 0.5) {
		t.Fatalf("rate %v, want 5 points over the 10 hours to the reading", p.PointsPerHour)
	}
}

// TestMeteredRateCountsOnlyTheNewPeriod: a metered entry's token burn is cut at the reset,
// and a spend reading in the first hour is a rate over the time passed, not 0.
func TestMeteredRateCountsOnlyTheNewPeriod(t *testing.T) {
	for _, c := range resetCases {
		t.Run(c.name, func(t *testing.T) {
			reset := mustReset(t, c.reset)
			now, b := aroundReset(reset)
			spend := func(at time.Time, v float64) usagecalc.Reading { return usagecalc.Reading{At: at, SpendUSD: &v} }
			in := ProjectInput{Readings: []usagecalc.Reading{spend(reset.Add(30*time.Minute), 3)},
				Reset: c.spec, Now: now, Buckets: b, Through: now, Coef: calWriteOnly}
			if p := ProjectMetered(in, 200); !approx(p.TokenPointsPerHour, 1) || !approx(p.ReadingPointsPerHour, 6) {
				t.Fatalf("token rate %v reading rate %v, want 1 and 6", p.TokenPointsPerHour, p.ReadingPointsPerHour)
			}
		})
	}
}

// TestReadDirSplitsTheHourTheResetFallsIn: a reset at 07:30 splits its hour, so the turns
// before it are in no figure since it, for any reset minute or half-hour zone.
func TestReadDirSplitsTheHourTheResetFallsIn(t *testing.T) {
	spec := usagecalc.ResetSpec{Weekday: time.Wednesday, Clock: "13:00", Zone: "Asia/Kolkata"} // 07:30 UTC
	reset := time.Date(2026, 11, 25, 7, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	turn := func(id string, at time.Time, cw int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"requestId":%q,"message":{"usage":{"cache_creation_input_tokens":%d}}}`+"\n",
			at.Format(time.RFC3339), id, cw)
	}
	body := turn("a", reset.Add(-20*time.Minute), 50_000_000) + turn("b", reset.Add(10*time.Minute), 1_000_000)
	if err := os.WriteFile(filepath.Join(dir, "p", "s.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	now := reset.Add(20 * time.Minute)
	since := now.Add(-8 * 24 * time.Hour)
	u, err := ReadDir(dir, ReadOptions{Since: since, Cuts: ResetCuts(spec, since, now)})
	if err != nil {
		t.Fatal(err)
	}
	if got := PointsBetween(u.Buckets, reset, now, now, calWriteOnly); !approx(got, 1) {
		t.Fatalf("points since the reset %v, want 1; buckets %+v", got, u.Buckets)
	}
	if got := PointsBetween(u.Buckets, reset.Add(-time.Hour), reset, now, calWriteOnly); !approx(got, 50) {
		t.Fatalf("points before the reset %v, want 50", got)
	}
}

// TestMeteredWithNoSpendReadingCarriesTheTokenFiguresAndStillNeedsOne: after the reset the
// tokens are shown, and Needs stays set so the ladder acts exactly as before.
func TestMeteredWithNoSpendReadingCarriesTheTokenFiguresAndStillNeedsOne(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	now, b := aroundReset(reset)
	p := ProjectMetered(ProjectInput{Reset: usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"},
		Now: now, Buckets: b, Through: now, Coef: calWriteOnly}, 200)
	f := p.TokensSinceReset
	if p.Needs != usagecalc.NeedsReading || p.Projected != 0 || f == nil || !approx(f.Used, 1) || !approx(f.PerHour, 1) {
		t.Fatalf("%+v %+v", p, f)
	}
}

// TestUnknownBurnIsMarked: one 0% reading and no token data measures nothing.
func TestUnknownBurnIsMarked(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	p := Project(ProjectInput{Readings: []usagecalc.Reading{calPct(reset.Add(time.Hour), 0)},
		Reset: usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"},
		Now:   reset.Add(2 * time.Hour), Coef: calWriteOnly})
	if !p.BurnUnknown || p.RateBasis != RateUnknown {
		t.Fatalf("%+v", p)
	}
}

// TestEarlyFirstReadingCanMoveTheLadder records, for the owner, the other two ways an early
// rate now moves the ladder: one reading with no token data, and a metered entry's first
// spend reading. Both rates were 0 before, so neither projection was over.
func TestEarlyFirstReadingCanMoveTheLadder(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	spec := usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}
	spent := 10.0
	for name, p := range map[string]Projection{
		"flat, no token data": Project(ProjectInput{Readings: []usagecalc.Reading{calPct(reset.Add(time.Hour), 2)},
			Reset: spec, Now: reset.Add(time.Hour), Coef: calWriteOnly}),
		"metered": ProjectMetered(ProjectInput{Readings: []usagecalc.Reading{{At: reset.Add(30 * time.Minute), SpendUSD: &spent}},
			Reset: spec, Now: reset.Add(30 * time.Minute)}, 200),
	} {
		l, err := NewLadder(nil)
		if err != nil {
			t.Fatal(err)
		}
		d, err := l.Tick(TickInput{Projection: p, Settings: frSettings(defaultGap), Now: reset, InflightCap: 2})
		if err != nil || !p.Over || d.Direction != DirectionClimb {
			t.Errorf("%s: over %v, projected %v, decision %+v", name, p.Over, p.Projected, d)
		}
	}
}
