package main

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/burnguard"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/usagecalc"
)

// The auto lane cap's hourly pass, on the production path: the usage advice comes from
// usagecalc.Advise and the ladder's week average from burnguard.Project, both fed the same
// readings and tokens, and runOnce applies the cap. The cap must restrict exactly when the
// ladder's own week average is over the target.

const ladderCapMax = 4

var ladderCapReset = usagecalc.ResetSpec{Weekday: time.Monday, Clock: "00:00", Zone: "UTC"}

// ladderCapCase runs one hourly pass with the given readings and token buckets and returns the
// cap the pass chose and the ladder's projection at the same moment.
func ladderCapCase(t *testing.T, rs []usagecalc.Reading, buckets []burnguard.Bucket, now time.Time) (int, burnguard.Projection) {
	t.Helper()
	ladder := burnguard.Project(burnguard.ProjectInput{
		Readings: rs, Reset: ladderCapReset, Now: now,
		Buckets: buckets, Through: now, Coef: burnguard.Coefficients{CacheWritePerM: 1},
	})
	adv := usagecalc.Advise(usagecalc.Input{
		Readings: rs, Reset: ladderCapReset, Now: now,
		Lanes: 1, MaxLanes: ladderCapMax, Policy: usagecalc.PolicyUseAll, AutoLanes: true,
	})
	advisor := &autoLanesTestAdvisor{res: &usagecalc.AdviceResult{Policy: usagecalc.PolicyUseAll, Advice: adv}}
	w, logStore, _ := newAutoLanesWiringTest(t, advisor, autoLanesConfigOn(ladderCapMax),
		[]*inference.LLM{{Name: "cc", Kind: inference.KindClaudeCode, MaxInflight: 1}}, 0)
	w.week = func() usagecalc.WeekAverage { return ladder.WeekAverage() }
	w.runOnce(context.Background())
	e := logStore.Entries()
	if len(e) != 1 {
		t.Fatalf("log entries = %d, want 1", len(e))
	}
	return e[0].To, ladder
}

func TestLaneCapAgreesWithTheLadderOnTheProbes(t *testing.T) {
	reset := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	at := func(h float64) time.Time { return reset.Add(time.Duration(h * float64(time.Hour))) }
	pct := func(p float64) *float64 { return &p }
	// the reviewer's probe: 2 points an hour of tokens at the given hour, one bucket per hour
	burn := func(from, to int, points int64) []burnguard.Bucket {
		var b []burnguard.Bucket
		for h := from; h < to; h++ {
			b = append(b, burnguard.Bucket{Hour: at(float64(h)), Other: burnguard.Tokens{CacheWrite: points}})
		}
		return b
	}
	for _, c := range []struct {
		name     string
		rs       []usagecalc.Reading
		buckets  []burnguard.Bucket
		now      time.Time
		restrict bool // the ladder's week average is over the target
		want     int  // the cap the pass must set: the operator maximum, or the one lane a far-over average leaves
	}{
		// 20% at 5h, idle tokens to 100h: the average is 20 points over 100 hours, under target.
		{"idle with tokens after a reading",
			[]usagecalc.Reading{{At: at(5), Percent: pct(20)}}, burn(0, 100, 0), at(100), false, ladderCapMax},
		// 30% at 72h, then 2 points an hour to 92h: 70 points over 92 hours, over target.
		{"overuse with tokens after a reading",
			[]usagecalc.Reading{{At: at(72), Percent: pct(30)}}, burn(72, 92, 2_000_000), at(92), true, 1},
		// the same 20% and 100 hours with no token data: the ladder reads the reading alone.
		{"reading without token data",
			[]usagecalc.Reading{{At: at(5), Percent: pct(20)}}, nil, at(100), true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			to, ladder := ladderCapCase(t, c.rs, c.buckets, c.now)
			if ladder.JobLimit == nil || ladder.JobLimit.Over != c.restrict {
				t.Fatalf("ladder job limit %+v, want over %v", ladder.JobLimit, c.restrict)
			}
			if to != c.want {
				t.Fatalf("cap went to %d, want %d (the ladder's average restricts %v)", to, c.want, c.restrict)
			}
		})
	}
}
