package server

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/burnguard"
)

// TestEarlyBurstAfterTheResetTakesNoStep: the estimate right after a reset is the usage
// since the reset over the time passed, so a small burst in the first minutes projects far
// over. The ladder reads the week average over at least 3 hours instead, about 21% for the
// same 0.37 points, and takes no step. The pace line does not move on either rate. A
// sustained overuse later in the week still steps, and is released.
func TestEarlyBurstAfterTheResetTakesNoStep(t *testing.T) {
	r := newPaceRig(t, "on") // resets Saturday 09:00 UTC; the only reading is Friday's
	reset := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	r.now = reset.Add(5 * time.Minute)
	r.buckets = []burnguard.Bucket{{Hour: reset, Other: burnguard.Tokens{CacheWrite: 1_000_000}}}
	r.tick()
	st := r.g.Status()
	p := st.LastProjection
	if p == nil || p.Needs != "" || !(p.Projected > 700) || st.Level != 0 {
		t.Fatalf("level %d, projection %+v; want the early estimate shown and no rung", st.Level, p)
	}
	if l := p.JobLimit; l == nil || !(l.Projected > 20 && l.Projected < 22) {
		t.Fatalf("week average %+v, want about 21%%", p.JobLimit)
	}
	if r.adm.holdOn() {
		t.Fatalf("the pace policy held on 0.5 of a point: %+v", r.pace(t).Entries[0].Last)
	}
	// The same burst as the old 3 hour average would have stayed under the target.
	if old := p.EstimatedNow + p.EstimatedNow/burnguard.DefaultRateWindow.Hours()*p.HoursLeft; !(old < p.Target) {
		t.Fatalf("old figure %v is not under the target %v", old, p.Target)
	}
	r.now = reset.Add(65 * time.Minute)
	r.tick()
	if st = r.g.Status(); st.Level != 0 || !(st.LastProjection.Projected < 100) {
		t.Fatalf("level %d, projected %v; want no rung", st.Level, st.LastProjection.Projected)
	}

	// Sustained: 60 points (CacheWrite tokens at 0.373 points per million) used by 82 hours,
	// none after. The average is 123% at 82 hours and falls under the 100% target less the
	// 2 point ladder margin only after 102.9 hours.
	r.buckets = []burnguard.Bucket{{Hour: reset.Add(81 * time.Hour), Other: burnguard.Tokens{CacheWrite: 160_857_909}}}
	for _, step := range []struct {
		hours, level int
	}{{82, 1}, {90, 1}, {104, 0}} {
		r.now = reset.Add(time.Duration(step.hours) * time.Hour)
		r.tick()
		if st = r.g.Status(); st.Level != step.level {
			t.Fatalf("at %d hours: level %d want %d, week average %+v", step.hours, st.Level, step.level, st.LastProjection.JobLimit)
		}
	}
	if !(st.LastProjection.Projected < 100) {
		t.Fatalf("released at an estimate of %v", st.LastProjection.Projected)
	}
}
