package acceptance

import (
	"testing"
	"time"
)

func TestGapsAreTheMissingUncheckableAndUnreviewedParts(t *testing.T) {
	m := listWorld(t, listJSON(true, []string{"also move the old files"}, askAnswer(1, true, "j")))
	l := m.work("r1", "c1")
	reviewed := Gaps(l, nil)
	if len(reviewed) != 1 || reviewed[0].Code != "reviewer_missing" || reviewed[0].Text != "also move the old files" {
		t.Fatalf("what the reviewer found: %+v", reviewed)
	}
	l.Items = append(l.Items, Item{ID: "u", Statement: "s", Method: "made-up", Source: SourceUser})
	got := map[string]bool{}
	for _, g := range Gaps(l, Flags(l, nil, false)) {
		got[g.Code] = true
	}
	for _, want := range []string{"not_reviewed", "no_checker", "unknown_method"} {
		if !got[want] {
			t.Errorf("no gap %s in %v", want, got)
		}
	}
	for _, g := range Gaps(l, []Flag{{Code: "vague_words", Text: "vague"}, {Code: "already_true", Text: "x", Serious: true}}) {
		if g.Code == "vague_words" || g.Code == "already_true" {
			t.Errorf("not a gap: %s", g.Code)
		}
	}
}

func TestWhereGapsGo(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	set := GapSettings{PickupWait: time.Hour, MaxStarts: 2}
	l := &List{Holders: []string{"w1"}, FormerHolders: []string{"w0"}}
	gaps := []Gap{{Code: "unmapped_ask", Text: "x"}}
	free := SupervisorFacts{Defined: true}
	with := func(f func(*SupervisorFacts)) SupervisorFacts { x := free; f(&x); return x }
	cases := map[string]struct {
		facts SupervisorFacts
		want  string
	}{
		"a supervisor holds the role":     {SupervisorFacts{Holder: "sup"}, RouteDeliver},
		"held, even while paused":         {with(func(f *SupervisorFacts) { f.Holder, f.GlobalPause = "sup", true }), RouteDeliver},
		"nobody: start the defined one":   {free, RouteStart},
		"the holder is the doer":          {SupervisorFacts{Holder: "w1", Defined: true}, RouteWait},
		"the holder did the work earlier": {SupervisorFacts{Holder: "w0", Defined: true}, RouteWait},
		"not set up":                      {SupervisorFacts{}, RouteWait},
		"global pause":                    {with(func(f *SupervisorFacts) { f.GlobalPause = true }), RouteWait},
		"project paused":                  {with(func(f *SupervisorFacts) { f.ProjectPause = true }), RouteWait},
		"supervisor paused":               {with(func(f *SupervisorFacts) { f.SupervisorPaused = true }), RouteWait},
		"spending hold":                   {with(func(f *SupervisorFacts) { f.SpendingHold = true }), RouteWait},
		"a start is under way":            {with(func(f *SupervisorFacts) { f.StartInProgress = true }), RouteWait},
		"too many starts":                 {with(func(f *SupervisorFacts) { f.Starts = 2 }), RouteWait},
		"waited past the pickup deadline": {SupervisorFacts{WaitingSince: now.Add(-2 * time.Hour)}, RouteOperator},
		"a start that never picks up":     {with(func(f *SupervisorFacts) { f.StartInProgress, f.WaitingSince = true, now.Add(-2*time.Hour) }), RouteOperator},
	}
	for name, c := range cases {
		got := RouteGaps(l, gaps, c.facts, set, now)
		if got.Action != c.want || got.Reason == "" {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
		if got.Action == RouteDeliver && got.To != "sup" {
			t.Errorf("%s: to %q", name, got.To)
		}
		if got.Action == RouteWait && !got.Due.After(now) {
			t.Errorf("%s: no pickup deadline: %+v", name, got)
		}
	}
	if got := RouteGaps(l, nil, free, set, now); got.Action != RouteNone {
		t.Errorf("no gaps: %+v", got)
	}
	// Zero settings still give a deadline and a start limit.
	if got := RouteGaps(l, gaps, SupervisorFacts{Defined: true, Starts: 50}, GapSettings{}, now); got.Action != RouteWait || !got.Due.After(now) {
		t.Errorf("defaults: %+v", got)
	}
}
