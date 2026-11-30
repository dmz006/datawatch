package usagecalc

import (
	"encoding/json"
	"fmt"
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
// reset as measured at asOf, lanes the policy's count at it, and week the figures that count
// came from. a is a copy: the displayed figures are not touched.
func (a Advice) jobLimit(cfg settings, used float64, asOf, last, next time.Time, loc *time.Location) (limit *JobLimit, lanes int, week WeekAverage) {
	perHour := WeekAverageRate(used, asOf.Sub(last))
	daysLeft := max(next.Sub(asOf).Hours()/24, 0)
	lanes = a.lanesAtWeekAverage(cfg, used, perHour, daysLeft)
	a.DaysLeft = daysLeft
	a.RecentBurnPer24h = perHour * 24
	return &JobLimit{
		BurnPer24h: a.RecentBurnPer24h, ProjectedEnd: used + a.RecentBurnPer24h*a.DaysLeft,
		Unknown: a.BurnUnknown,
	}, lanes, WeekAverage{Known: true, UsedPoints: used, PointsPerHour: perHour, DaysLeft: daysLeft}
}

// WeekAverage is the week average the burn guard ladder acts on, handed to the auto lane cap.
// Known is false when the guard has no average (off, no projection, or an unknown burn); the
// cap then reads the usage advice as before.
type WeekAverage struct {
	Known bool
	// UsedPoints is the points used since the reset, which the average is taken of.
	UsedPoints    float64
	PointsPerHour float64
	DaysLeft      float64
}

// lanesAtWeekAverage is the lane count the policy gives with used points used since the reset
// and a week average of perHour points per hour for the daysLeft days to the reset. It is
// the one lane formula both the advice's own job limit and the auto lane cap use. a is
// copied; its figures are not touched. The read time only sets the finish text, never the
// count, so none is passed.
func (a Advice) lanesAtWeekAverage(cfg settings, used, perHour, daysLeft float64) int {
	b := a
	b.DaysLeft = max(daysLeft, 0)
	b.RecentBurnPer24h = perHour * 24
	b.setLanes(cfg, used, time.Time{}, time.UTC)
	return adviseByPolicy(cfg, &b, time.Time{}, time.UTC).LanesSuggested
}

// settingsOf rebuilds the settings the advice was made with from its own fields, so the cap
// can read the lane count at another average without the advice carrying more state.
func (a Advice) settingsOf() settings {
	return settings{
		extra: a.ExtraCreditPoints, ceiling: a.Ceiling, lanes: a.Lanes, recentLanes: a.RecentLanes,
		maxLanes: a.MaxLanes, baseline: a.BaselinePer24h, safety: a.SafetyPoints, policy: a.Advice.Policy,
	}
}

// weekAllows is the largest lane count the policy allows at the week average w, counted up
// to the operator maximum even where that is above the calculator's max_lanes. finish-early
// sets no target, so it allows every count.
func (a Advice) weekAllows(w WeekAverage, operatorMaximum int) int {
	cfg := a.settingsOf()
	cfg.maxLanes = max(cfg.maxLanes, operatorMaximum)
	return a.lanesAtWeekAverage(cfg, w.UsedPoints, w.PointsPerHour, w.DaysLeft)
}

// heldToWeek keeps d, built from lanes plus the special items, at or under the lanes the
// week average allows.
func (d AutoLaneDecision) heldToWeek(allowed, lanes, specialItems, operatorMaximum, currentCap int) AutoLaneDecision {
	allowed = max(allowed, 1)
	if d.Target <= allowed {
		return d
	}
	d.Target, d.Direction = allowed, autoLanesDirection(allowed, currentCap)
	d.Reason = fmt.Sprintf("the advice reading is %d lane(s) for the active policy; "+
		"%d open special item(s) cannot raise the cap above the %d lane(s) the week average allows, "+
		"so it is %d within the operator maximum of %d",
		lanes, specialItems, allowed, allowed, operatorMaximum)
	return d
}

// DecideLaneCap is the auto lane cap's decision. With the ladder's week average it takes the
// lanes at that average, and special items go no higher than it allows. Without one it is
// DecideAdviceLanes. An advice that needs input gives no lanes of its own, but the ladder's
// average still limits the special items.
func DecideLaneCap(a Advice, week WeekAverage, specialItems, operatorMaximum, currentCap int) AutoLaneDecision {
	if !week.Known {
		return DecideAdviceLanes(a, specialItems, operatorMaximum, currentCap)
	}
	lanes := a.CapLanes()
	if a.Needs == "" {
		lanes = a.lanesAtWeekAverage(a.settingsOf(), week.UsedPoints, week.PointsPerHour, week.DaysLeft)
	}
	d := DecideAutoLanes(lanes, specialItems, operatorMaximum, currentCap).
		heldToWeek(a.weekAllows(week, operatorMaximum), lanes, specialItems, operatorMaximum, currentCap)
	d.Reason += "; the week average is the burn guard's since the reset, taken over at least 3 hours"
	return d
}

// CapLanes is the lane count the auto lane cap is built from: the one at the week average.
// An advice without that figure (one that still needs input) gives its own count.
func (a Advice) CapLanes() int {
	if a.Advice.JobLimitLanes != nil {
		return *a.Advice.JobLimitLanes
	}
	return a.Advice.LanesSuggested
}

// DecideAdviceLanes is DecideAutoLanes applied to an advice's CapLanes, with the special
// items held to what the advice's week average allows, and the reason naming that average.
// An advice with no week figure has nothing to hold them to.
func DecideAdviceLanes(a Advice, specialItems, operatorMaximum, currentCap int) AutoLaneDecision {
	d := DecideAutoLanes(a.CapLanes(), specialItems, operatorMaximum, currentCap)
	if a.week.Known {
		d = d.heldToWeek(a.weekAllows(a.week, operatorMaximum), a.CapLanes(), specialItems, operatorMaximum, currentCap)
	}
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
