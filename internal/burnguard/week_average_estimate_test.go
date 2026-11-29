package burnguard

import (
	"math"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// TestEstimateWeekUsesTheLadderFiguresOnAWeekWithAReading: the advice's token estimate of a
// week with a reading is the points the ladder uses (the reading plus the tokens since it),
// so the lane cap's week average and the ladder's agree. 30% at 72 hours, then 2 points an
// hour to 92 hours: 30 + 40 = 70 points.
func TestEstimateWeekUsesTheLadderFiguresOnAWeekWithAReading(t *testing.T) {
	at := func(h int) time.Time { return avgReset.Add(time.Duration(h) * time.Hour) }
	var b []Bucket
	for h := 72; h < 92; h++ {
		b = append(b, calBucket(at(h), 2e6))
	}
	in := ProjectInput{
		Readings: []usagecalc.Reading{calPct(at(72), 30)}, Reset: avgSpec, Now: at(92),
		Buckets: b, Through: at(92), Coef: calWriteOnly,
	}
	est, _, ok := EstimateWeek(in)
	if !ok {
		t.Fatal("no estimate")
	}
	p := Project(in)
	if math.Abs(est.Points-70) > 1e-6 || math.Abs(est.Points-p.EstimatedNow) > 1e-6 {
		t.Fatalf("estimate points %.3f, ladder estimated now %.3f; want 70 for both", est.Points, p.EstimatedNow)
	}
}
