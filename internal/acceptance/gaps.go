// Gaps in a list and where they go. Part of the ask missing, no usable check
// and nobody having reviewed the list go to the project's supervisor, who is
// not the doer and does not rewrite or narrow the operator's words. This
// decides only; nothing here delivers or starts anything, and reviewing a list
// approves no action.

package acceptance

import (
	"fmt"
	"time"
)

// Gap is one thing the supervisor has to look at.
type Gap struct {
	Code string `json:"code"`
	Item string `json:"item,omitempty"`
	Text string `json:"text"`
}

// gapFlags are the flags that mean part of the ask is missing, an item has no
// usable check or the list was not reviewed.
var gapFlags = map[string]bool{
	"no_items": true, "only_default_items": true, "unmapped_ask": true, "no_effect_item": true,
	"no_checker": true, "missing_check": true, "unknown_method": true, "missing_place": true,
	"no_must_run": true, "change_without_before": true, "claim_only": true,
	"not_reviewed": true,
}

// Gaps are the gaps among a list's flags and in what a reviewer of this exact
// list found.
func Gaps(l *List, flags []Flag) []Gap {
	var out []Gap
	for _, f := range flags {
		if gapFlags[f.Code] {
			out = append(out, Gap{Code: f.Code, Item: f.Item, Text: f.Text})
		}
	}
	hash := l.Hash()
	for _, c := range l.ListChecks {
		if c.Hash != hash || c.Infra {
			continue
		}
		for _, m := range c.Missing {
			out = append(out, Gap{Code: "reviewer_missing", Text: m})
		}
		for _, w := range c.Weak {
			out = append(out, Gap{Code: "reviewer_weak_check", Item: w.Item, Text: w.Why})
		}
	}
	return out
}

// GapSettings bound the waiting and the starting. Zero means the default.
type GapSettings struct {
	// PickupWait is how long a list waits for a project supervisor before it
	// goes on the operator's list (default 1 hour).
	PickupWait time.Duration
	// MaxStarts is how many times a supervisor is started for one wait
	// (default 2).
	MaxStarts int
}

// Where gaps go.
const (
	RouteNone     = "none"
	RouteDeliver  = "deliver"
	RouteStart    = "start"
	RouteWait     = "wait"
	RouteOperator = "operator"
)

// GapRoute is the decision.
type GapRoute struct {
	Action string    `json:"action"`
	To     string    `json:"to,omitempty"`
	Reason string    `json:"reason"`
	Due    time.Time `json:"due,omitempty"`
}

// RouteGaps decides where a list's gaps go. A session that holds the
// supervisor role and does not do the work gets them. With none, a defined
// supervisor is started unless something forbids it. Otherwise the list waits,
// and after the pickup deadline it is the operator's.
func RouteGaps(l *List, gaps []Gap, f SupervisorFacts, set GapSettings, now time.Time) GapRoute {
	if set.PickupWait <= 0 {
		set.PickupWait = time.Hour
	}
	if set.MaxStarts <= 0 {
		set.MaxStarts = 2
	}
	switch {
	case len(gaps) == 0:
		return GapRoute{Action: RouteNone, Reason: "the list has no gaps"}
	case f.Holder != "" && !l.everHeld(f.Holder):
		return GapRoute{Action: RouteDeliver, To: f.Holder, Reason: "the session holds the project's supervisor role"}
	}
	blocked := ""
	switch {
	case f.Holder != "":
		blocked = "the supervisor role is held by a session that does this work"
	case !f.Defined:
		blocked = "the project has no supervisor set up"
	case f.GlobalPause:
		blocked = "datawatch is paused"
	case f.ProjectPause:
		blocked = "the project is paused"
	case f.SupervisorPaused:
		blocked = "the supervisor is paused"
	case f.SpendingHold:
		blocked = "a spending hold is on"
	case f.StartInProgress:
		blocked = "a supervisor is already being started for the project"
	case f.Starts >= set.MaxStarts:
		blocked = fmt.Sprintf("the limit of %d supervisor starts is reached", set.MaxStarts)
	default:
		return GapRoute{Action: RouteStart, Reason: "nobody holds the supervisor role and the project's supervisor may be started"}
	}
	since := f.WaitingSince
	if since.IsZero() {
		since = now
	}
	due := since.Add(set.PickupWait)
	if !now.Before(due) {
		return GapRoute{Action: RouteOperator, Reason: "no project supervisor took it before the pickup deadline: " + blocked, Due: due}
	}
	return GapRoute{Action: RouteWait, Reason: blocked, Due: due}
}
