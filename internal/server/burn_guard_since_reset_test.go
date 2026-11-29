package server

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/burnguard"
)

// TestEarlyBurstAfterTheResetMovesTheLadder records a behaviour for the owner, not a hold
// rule. The rate right after a reset is the usage since the reset over the time passed, so a
// small burst in the first minutes projects far over and the ladder climbs a rung. Spread
// over the old 3 hours the same 0.37 points projected about 21% and nothing moved. An hour
// later, with no more use, the ladder steps back. The pace line does not move on the rate.
func TestEarlyBurstAfterTheResetMovesTheLadder(t *testing.T) {
	r := newPaceRig(t, "on") // resets Saturday 09:00 UTC; the only reading is Friday's
	reset := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	r.now = reset.Add(5 * time.Minute)
	r.buckets = []burnguard.Bucket{{Hour: reset, Other: burnguard.Tokens{CacheWrite: 1_000_000}}}
	r.tick()
	st := r.g.Status()
	p := st.LastProjection
	if p == nil || p.Needs != "" || !(p.Projected > 700) || st.Level != 1 {
		t.Fatalf("level %d, projection %+v; want one rung up on the early rate", st.Level, p)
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
		t.Fatalf("level %d, projected %v; want the rung released", st.Level, st.LastProjection.Projected)
	}
}
