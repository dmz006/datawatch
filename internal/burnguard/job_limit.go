package burnguard

import (
	"encoding/json"
	"time"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// A Projection carries two burns. Its own PointsPerHour and Projected are the displayed
// estimate, which follows the newest usage. JobLimit is the week average
// (usagecalc.WeekAverageRate), and it alone moves the ladder, in both directions. The pace
// policy uses the points actually used and neither rate.

// LimitFigure is the week-average figure of a projection, the one that can restrict jobs.
type LimitFigure struct {
	// UsedPoints is the points used since the reset the average is taken of.
	UsedPoints    float64 `json:"used_points"`
	PointsPerHour float64 `json:"points_per_hour"`
	// Projected is UsedPoints carried to the reset at PointsPerHour. AdviceProjected is the
	// same average of the newest reading alone, for the gap check; it repeats Projected
	// when no reading above 0% belongs to the week, and for a metered entry.
	Projected       float64 `json:"projected"`
	AdviceProjected float64 `json:"advice_projected"`
	OverBy          float64 `json:"over_by"`
	Over            bool    `json:"over"`
	// Unknown is true when nothing measures the usage since the reset; the figures are
	// then left out of the JSON.
	Unknown bool   `json:"unknown,omitempty"`
	Basis   string `json:"basis"`
}

// MarshalJSON leaves out the figures of an unknown average.
func (l LimitFigure) MarshalJSON() ([]byte, error) {
	type plain LimitFigure
	b, err := json.Marshal(plain(l))
	if err != nil || !l.Unknown {
		return b, err
	}
	return usagecalc.WithoutJSONKeys(b, "used_points", "points_per_hour", "projected", "advice_projected", "over_by", "over")
}

// setJobLimit puts the week average on p. used is the points used since the reset (last) as
// measured at asOf; unknown says nothing measured them. p.HoursLeft and p.Target are set.
func setJobLimit(p *Projection, last time.Time, used float64, asOf time.Time, unknown bool) *LimitFigure {
	l := &LimitFigure{
		UsedPoints: used, PointsPerHour: usagecalc.WeekAverageRate(used, asOf.Sub(last)), Unknown: unknown,
		Basis: "the figure that can restrict jobs is the week average since the reset of " +
			last.Format("Mon 15:04 MST") + ", taken over at least 3 hours",
	}
	l.Projected = used + l.PointsPerHour*p.HoursLeft
	l.AdviceProjected = l.Projected
	l.against(p.Target)
	p.JobLimit = l
	return l
}

// WeekAverage is the week average this projection puts the ladder on, for the auto lane cap.
// A projection without one (no usable readings, or an unknown burn) gives the zero value.
func (p Projection) WeekAverage() usagecalc.WeekAverage {
	if p.JobLimit == nil || p.JobLimit.Unknown || p.Needs != "" {
		return usagecalc.WeekAverage{}
	}
	return usagecalc.WeekAverage{Known: true, UsedPoints: p.JobLimit.UsedPoints,
		PointsPerHour: p.JobLimit.PointsPerHour, DaysLeft: p.HoursLeft / 24}
}

// against compares the figure with the target.
func (l *LimitFigure) against(target float64) {
	l.OverBy = l.Projected - target
	l.Over = l.Projected > target
}

// restricting is p as the ladder reads it: the week average in place of the displayed
// estimate. A projection without one (no usable readings) is returned as it is.
func (p Projection) restricting() Projection {
	l := p.JobLimit
	if l == nil {
		return p
	}
	p.PointsPerHour, p.Projected, p.AdviceProjected = l.PointsPerHour, l.Projected, l.AdviceProjected
	p.OverBy, p.Over, p.BurnUnknown = l.OverBy, l.Over, l.Unknown
	return p
}

// MarshalJSON leaves out what is not known, so it never reads as 0: every figure of a
// projection that still needs input, and the burn figures when nothing measures a burn.
func (p Projection) MarshalJSON() ([]byte, error) {
	type plain Projection
	b, err := json.Marshal(plain(p))
	if err != nil || (p.Needs == "" && !p.BurnUnknown) {
		return b, err
	}
	keys := []string{"points_per_hour", "worker_points_per_hour", "other_points_per_hour", "projected",
		"advice_projected", "over", "over_by", "hours_early", "reading_points_per_hour", "token_points_per_hour"}
	if p.Needs != "" {
		keys = append(keys, "percent_at_reading", "points_since_reading", "estimated_now", "allowed_per_hour",
			"remaining_per_hour", "hours_left", "line", "line_now", "ceiling", "margin", "target",
			"ahead_of_pace", "advice_verdict", "calibration_ratio")
		if p.ReadAt.IsZero() {
			keys = append(keys, "read_at")
		}
		if p.NextReset.IsZero() {
			keys = append(keys, "next_reset")
		}
	}
	return usagecalc.WithoutJSONKeys(b, keys...)
}

// MarshalJSON leaves out the figures a decision did not have.
func (d Decision) MarshalJSON() ([]byte, error) {
	type plain Decision
	b, err := json.Marshal(plain(d))
	if err != nil || (!d.NoProjection && !d.BurnUnknown) {
		return b, err
	}
	keys := []string{"projected", "guard_projected", "advice_projected", "gap", "over_by", "points_per_hour"}
	if d.NoProjection {
		keys = append(keys, "line", "allowed_per_hour")
	}
	return usagecalc.WithoutJSONKeys(b, keys...)
}
