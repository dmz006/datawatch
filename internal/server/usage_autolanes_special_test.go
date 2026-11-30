package server

import (
	"context"
	"testing"
	"time"
)

// Special items under the weekly average, through the real usage service, burn guard and
// status route. manySpecial is far above any operator maximum.

const manySpecial = 280

func TestAutoLaneStatusWeekAverageLimitsSpecialItems(t *testing.T) {
	for _, c := range []struct {
		name            string
		readAt          int // hours after the reset
		percent, tokens float64
		guardOn         int // the target while the guard runs
		advice          int // the target on the usage advice: no tick yet
	}{
		{"both averages over", 5, 10, 80, 1, 1},
		{"only the guard's average over", 72, 30, 40, 1, guardCapMax},
		{"only the advice's average over", 5, 20, 0, guardCapMax, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Now().UTC()
			reset := now.Add(-92 * time.Hour).Truncate(time.Minute)
			readAt := reset.Add(time.Duration(c.readAt) * time.Hour)
			dir := t.TempDir()
			guardCapTokens(t, dir, readAt, now, c.tokens)
			s := guardCapServer(t, reset, readAt, c.percent, dir)
			s.SetAutoLanesSpecialCounter(func(int) int { return manySpecial })
			if got, adv := guardCapRoute(t, s); got != c.advice {
				t.Errorf("before the first tick: target %d, want %d (advice job limit %+v)", got, c.advice, adv.JobLimit)
			}
			s.burnGuard.Tick(context.Background())
			if got, _ := guardCapRoute(t, s); got != c.guardOn {
				t.Errorf("guard on: target %d, want %d (ladder %+v)", got, c.guardOn, s.burnGuard.Status().LastProjection.JobLimit)
			}
		})
	}
}

// TestAutoLaneStatusSpecialItemsAboveMaxLanes: with the operator maximum above the
// calculator's max_lanes, special items add the extra lane only while the week average has
// room for it. At 43.75 percent after 75 hours, 3 lanes end under 100 percent and 4 do not.
func TestAutoLaneStatusSpecialItemsAboveMaxLanes(t *testing.T) {
	for _, c := range []struct {
		name     string
		percents []float64
		special  int
		want     int
	}{
		{"room for the fourth lane", []float64{10, 11, 12}, manySpecial, 4},
		{"room, no special items", []float64{10, 11, 12}, 0, 3},
		{"no room for the fourth lane", []float64{20, 30, 43.75}, manySpecial, 3},
		{"two lanes allowed", []float64{17, 32, 47}, manySpecial, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, ts := autoLanesSmokeServer(t, t.TempDir(), c.percents)
			s.cfg.Usage.Calculator.AutoLanes = true
			s.cfg.Usage.Calculator.AutoLanesMax = 4
			s.cfg.Usage.Calculator.MaxLanes = 3
			s.cfg.Usage.Calculator.ResetWeekday, s.cfg.Usage.Calculator.ResetTime, s.cfg.Usage.Calculator.ResetZone = "sunday", "08:00", "UTC"
			s.SetAutoLanesSpecialCounter(func(int) int { return c.special })
			autoLanesClaudeEntry(t, s, 4)
			st := fetchAutoLanesStatus(t, ts)
			if st.Target == nil {
				t.Fatalf("target = null, want %d", c.want)
			}
			if *st.Target != c.want {
				t.Fatalf("target = %d, want %d", *st.Target, c.want)
			}
			if st.SpecialItems != c.special {
				t.Errorf("special_items = %d, want %d", st.SpecialItems, c.special)
			}
		})
	}
}

// TestAutoLaneStatusSpecialItemsWithoutAWeeklyFigure: with no reading there is no week
// average, and special items still give one lane each up to the operator maximum.
func TestAutoLaneStatusSpecialItemsWithoutAWeeklyFigure(t *testing.T) {
	s := newUsageCalcServer(t)
	s.cfg.Usage.Calculator.AutoLanes = true
	s.cfg.Usage.Calculator.AutoLanesMax = 4
	autoLanesClaudeEntry(t, s, 4)
	for special, want := range map[int]int{0: 1, 2: 2, manySpecial: 4} {
		s.SetAutoLanesSpecialCounter(func(int) int { return special })
		got, adv := guardCapRoute(t, s)
		if adv.Needs == "" || adv.JobLimit != nil {
			t.Fatalf("the fixture has a weekly figure: needs %q, job limit %+v", adv.Needs, adv.JobLimit)
		}
		if got != want {
			t.Errorf("%d special: target %d, want %d", special, got, want)
		}
	}
}
