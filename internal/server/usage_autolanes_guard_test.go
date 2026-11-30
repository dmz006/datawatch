package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// The auto lane cap through the real usage service, burn guard and status route.

const guardCapMax = 3

// guardCapTokens writes a transcript with points of usage (at 1 point per million cache
// write tokens), spread evenly over (from, to).
func guardCapTokens(t *testing.T, dir string, from, to time.Time, points float64) {
	t.Helper()
	var lines []string
	for i := 0; i < 10; i++ {
		at := from.Add(time.Duration(i+1) * to.Sub(from) / 12)
		lines = append(lines, fmt.Sprintf(`{"type":"assistant","timestamp":"%s","requestId":"r%d","message":{"id":"m%d","usage":{"cache_creation_input_tokens":%d,"cache_read_input_tokens":0}}}`,
			at.Format(time.RFC3339), i, i, max(int(points*1e5), 1)))
	}
	if err := os.MkdirAll(filepath.Join(dir, "-p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "-p", "s.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// guardCapServer is a server with auto lanes on, a weekly reset at reset (UTC), one reading
// and the burn guard attached on the transcripts in dir.
func guardCapServer(t *testing.T, reset, readAt time.Time, percent float64, dir string) *Server {
	t.Helper()
	s := newUsageCalcServer(t)
	s.cfg.Usage.Calculator.ResetWeekday = strings.ToLower(reset.Weekday().String())
	s.cfg.Usage.Calculator.ResetTime = reset.Format("15:04")
	s.cfg.Usage.Calculator.ResetZone = "UTC"
	s.cfg.Usage.Calculator.AutoLanes = true
	s.cfg.Usage.Calculator.AutoLanesMax = guardCapMax
	if err := s.AttachUsageCalculator(nil); err != nil {
		t.Fatal(err)
	}
	series, err := s.usageSeries()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := series.AddReading(context.Background(), usagecalc.Reading{At: readAt, Percent: &percent}); err != nil {
		t.Fatal(err)
	}
	autoLanesClaudeEntry(t, s, guardCapMax)
	bg := s.cfg.Usage.BurnGuard
	bg.Enabled, bg.RefitOnReading = true, false
	bg.CacheWritePointsPerMillion, bg.CacheReadPointsPerMillion = 1, 0.0000001
	s.cfg.Usage.BurnGuard = bg
	if err := s.AttachBurnGuard(newFakeAdmission(guardCapMax), &failingSessions{}, dir); err != nil {
		t.Fatal(err)
	}
	return s
}

// guardCapRoute is the status route's target and the usage advice behind it.
func guardCapRoute(t *testing.T, s *Server) (int, usagecalc.Advice) {
	t.Helper()
	res, err := s.UsageCalculator().Advice(context.Background(), usagecalc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	code, rr, st := getAutoLanes(t, s)
	if st.Target == nil {
		t.Fatalf("GET = %d with no target: %s", code, rr.Body.String())
	}
	return *st.Target, res.Advice
}

func TestAutoLaneStatusUsesThePointsUsedAndOnlyALiveGuard(t *testing.T) {
	for _, c := range []struct {
		name            string
		readAt          int // hours after the reset
		percent, tokens float64
		over            bool // the ladder's week average is over its target
		guardOn         int  // the target while the guard runs
		advice          int  // the target on the usage advice: no tick yet, or the guard off
	}{
		{"10 percent at 5h and 80 points of tokens", 5, 10, 80, true, 1, 1},
		{"0 percent at 5h and 70 points of tokens", 5, 0, 70, true, 1, 1},
		{"30 percent at 72h and 40 points of tokens", 72, 30, 40, true, 1, 3},
		{"20 percent at 5h then idle", 5, 20, 0, false, 3, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Now().UTC()
			reset := now.Add(-92 * time.Hour).Truncate(time.Minute) // now is 92h into the week
			readAt := reset.Add(time.Duration(c.readAt) * time.Hour)
			dir := t.TempDir()
			guardCapTokens(t, dir, readAt, now, c.tokens)
			s := guardCapServer(t, reset, readAt, c.percent, dir)
			check := func(when string, want int) {
				t.Helper()
				got, adv := guardCapRoute(t, s)
				// The service always sets the lanes that divide the burn: 3 with no stamp.
				if adv.RecentLanes != 3 {
					t.Fatalf("%s: recent lanes %d, want 3", when, adv.RecentLanes)
				}
				if got != want {
					t.Errorf("%s: target %d, want %d (advice job limit %+v)", when, got, want, adv.JobLimit)
				}
			}
			check("before the first tick", c.advice)

			s.burnGuard.Tick(context.Background())
			p := s.burnGuard.Status().LastProjection
			if p == nil || p.JobLimit == nil || p.JobLimit.Over != c.over {
				t.Fatalf("ladder projection %+v, want over %v", p, c.over)
			}
			check("guard on", c.guardOn)

			bg := s.cfg.Usage.BurnGuard
			bg.Enabled = false
			s.cfg.Usage.BurnGuard = bg
			check("guard switched off, before the next tick", c.advice)
			s.burnGuard.Tick(context.Background())
			check("guard switched off, after a tick", c.advice)
		})
	}
}

// TestAutoLaneStatusDropsLastWeeksProjection: a weekly reset passes between two ticks, so
// the guard's last projection is last week's and must not cap the new week.
func TestAutoLaneStatusDropsLastWeeksProjection(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(-2 * time.Hour).Truncate(time.Minute)
	lastWeek := reset.Add(-7 * 24 * time.Hour)
	dir := t.TempDir()
	guardCapTokens(t, dir, reset, now, 0.001) // almost nothing used in the new week
	s := guardCapServer(t, reset, lastWeek.Add(58*time.Hour), 90, dir)

	// The last tick ran 68 hours into last week.
	s.burnGuard.in.Now = func() time.Time { return lastWeek.Add(68 * time.Hour) }
	s.burnGuard.Tick(context.Background())
	s.burnGuard.in.Now = time.Now
	p := s.burnGuard.Status().LastProjection
	if p == nil || p.JobLimit == nil || !p.JobLimit.Over || p.NextReset.After(now) {
		t.Fatalf("last week's projection %+v, want an over one whose reset has passed", p)
	}

	got, adv := guardCapRoute(t, s)
	want := usagecalc.DecideAdviceLanes(adv, 0, guardCapMax, guardCapMax).Target
	if want != guardCapMax {
		t.Fatalf("the new week's advice gives %d lanes, want %d: %+v", want, guardCapMax, adv.JobLimit)
	}
	if got != want {
		t.Fatalf("target %d, want the new week's %d", got, want)
	}
}
