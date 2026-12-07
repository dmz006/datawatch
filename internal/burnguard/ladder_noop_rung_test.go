package burnguard

import (
	"strings"
	"testing"
	"time"
)

// Feature 08-F041 (draft edfd0001): the first rung does nothing when the cap is already 1.
func TestFirstRungAtCapOneSaysNothingChanged(t *testing.T) {
	l, _ := newTestLadder(&memStore{})
	d, err := l.Tick(TickInput{Projection: proj(20), Settings: settings(), Now: time.Now(), InflightCap: 1})
	if err != nil {
		t.Fatal(err)
	}
	if d.Direction != DirectionClimb || d.Rung != RungLowerInflight {
		t.Fatalf("first climb: %+v", d)
	}
	if strings.Contains(d.AlertText, "from 1 to 1") {
		t.Fatalf("alert claims a change: %q", d.AlertText)
	}
	for _, w := range []string{"already", "nothing"} {
		if !strings.Contains(d.AlertText, w) {
			t.Fatalf("alert lacks %q: %q", w, d.AlertText)
		}
	}
	if len(d.Actions) != 1 || d.Actions[0].Kind != ActionSetInflight || d.Actions[0].Rung != RungLowerInflight ||
		d.Actions[0].Backend != testTarget.Backend || d.Actions[0].Value != 1 || d.Actions[0].Release {
		t.Fatalf("actions changed: %+v", d.Actions)
	}
}
