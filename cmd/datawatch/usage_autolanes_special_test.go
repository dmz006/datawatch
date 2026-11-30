package main

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// TestAutoLanesLoopWeekAverageLimitsSpecialItems: the hourly pass over the real calculator
// service with hundreds of special items lowers the cap to what the week average allows,
// and the logged reason says so.
func TestAutoLanesLoopWeekAverageLimitsSpecialItems(t *testing.T) {
	r := newSmokeRig(t, true, 4, 4, 280, smokeHeavyBurn)
	r.pass()
	if len(r.writer.calls) != 1 || r.writer.calls[0] != 1 {
		t.Fatalf("writer calls = %v, want [1]", r.writer.calls)
	}
	e := r.logs.Entries()
	if len(e) != 1 || e[0].To != 1 || e[0].Direction != usagecalc.AutoLanesDown || e[0].SpecialItems != 280 {
		t.Fatalf("log = %+v, want one 4 -> 1 down entry with 280 special", e)
	}
	for _, want := range []string{"280 open special item(s)", "cannot raise the cap above the 1 lane(s) the week average allows", "operator maximum of 4"} {
		if !strings.Contains(e[0].Reason, want) {
			t.Errorf("reason lacks %q: %q", want, e[0].Reason)
		}
	}
}
