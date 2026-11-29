package usagecalc

import (
	"encoding/json"
	"time"
)

// WeekAverageFloor is the shortest span the week average that can restrict jobs is taken
// over: for that figure a week is treated as at least this old.
const WeekAverageFloor = 3 * time.Hour

// WeekAverageRate is the burn per hour that can restrict jobs: the points used since the
// reset over the time passed since it, at least WeekAverageFloor. Everything that holds,
// lowers or releases work on a burn uses it; the displayed estimates do not.
func WeekAverageRate(used float64, passed time.Duration) float64 {
	return used / max(passed, WeekAverageFloor).Hours()
}

// JobLimit is the advice at the week average (WeekAverageRate). It is what the auto lane
// cap reads. The other burns, projections and lane counts of an Advice are estimates.
type JobLimit struct {
	BurnPer24h   float64 `json:"burn_per_24h"`
	ProjectedEnd float64 `json:"projected_end"`
	// Unknown is true when nothing measures a burn: the two figures are then left out of
	// the JSON and the lane count (PolicyAdvice.JobLimitLanes) assumes only the idle
	// baseline.
	Unknown bool `json:"unknown,omitempty"`
}

// MarshalJSON leaves out the figures of an unknown burn.
func (l JobLimit) MarshalJSON() ([]byte, error) {
	type plain JobLimit
	b, err := json.Marshal(plain(l))
	if err != nil || !l.Unknown {
		return b, err
	}
	return WithoutJSONKeys(b, "burn_per_24h", "projected_end")
}

// WithoutJSONKeys is the JSON object b without the named keys, for figures that are not
// known and must not read as 0.
func WithoutJSONKeys(b []byte, keys ...string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for _, k := range keys {
		delete(m, k)
	}
	return json.Marshal(m)
}

// jobLimit is the advice recomputed at the week average. used is the points used since the
// reset as measured at asOf, and lanes the policy's count at it. a is a copy: the
// displayed figures are not touched.
func (a Advice) jobLimit(cfg settings, used float64, asOf, last, next time.Time, loc *time.Location) (limit *JobLimit, lanes int) {
	perHour := WeekAverageRate(used, asOf.Sub(last))
	a.DaysLeft = max(next.Sub(asOf).Hours()/24, 0)
	a.RecentBurnPer24h = perHour * 24
	a.setLanes(cfg, used, asOf, loc)
	pa := adviseByPolicy(cfg, &a, asOf, loc)
	return &JobLimit{
		BurnPer24h: a.RecentBurnPer24h, ProjectedEnd: used + a.RecentBurnPer24h*a.DaysLeft,
		Unknown: a.BurnUnknown,
	}, pa.LanesSuggested
}

// CapLanes is the lane count the auto lane cap is built from: the one at the week average.
// An advice without that figure (one that still needs input) gives its own count.
func (a Advice) CapLanes() int {
	if a.Advice.JobLimitLanes != nil {
		return *a.Advice.JobLimitLanes
	}
	return a.Advice.LanesSuggested
}

// DecideAdviceLanes is DecideAutoLanes applied to an advice's CapLanes, with the reason
// naming the week average.
func DecideAdviceLanes(a Advice, specialItems, operatorMaximum, currentCap int) AutoLaneDecision {
	d := DecideAutoLanes(a.CapLanes(), specialItems, operatorMaximum, currentCap)
	if a.JobLimit != nil {
		d.Reason += "; the lanes are those at the week average since the reset, taken over at least 3 hours, not at the recent burn"
	}
	return d
}

// jobLimitLine says in text which figure can restrict jobs.
func jobLimitLine(l *JobLimit, lanes int) string {
	figure := "unknown"
	if !l.Unknown {
		figure = txtPoints(l.BurnPer24h) + " points per 24h, " + txtPoints(l.ProjectedEnd) + "% at the reset"
	}
	return "can restrict jobs (the auto lane cap, when it is on): only the week average since the reset, taken over at least 3 hours: " +
		figure + ", " + lanesWord(lanes) + "; the other burns and projections are estimates"
}
