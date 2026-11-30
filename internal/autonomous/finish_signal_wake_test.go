package autonomous

import (
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// A wake refused because the supervisor session has said it is finished was not
// typed: it waits, is not counted as told, and reaches the next session.
func TestWakeRefusedBySignalledSessionGoesToTheNextOne(t *testing.T) {
	r := newWakeDeliveryRig("old", session.ErrSessionFinishing)
	set := r.register(t, nil)
	r.failed(set, "t1")
	_, typed, alerts, _ := r.state()
	if len(typed) != 0 || strings.Contains(strings.Join(alerts, " "), "review needed") {
		t.Fatalf("typed = %q, alerts = %q after the refusal; want nothing typed and no review alert", typed, alerts)
	}
	r.retarget("next")
	r.clock.pass(time.Hour)
	_, typed, _, _ = r.state()
	if len(typed) != 1 || !strings.HasPrefix(typed[0], "next:") || !strings.Contains(typed[0], "task=t1") {
		t.Fatalf("typed = %q, want the wake once into the next session", typed)
	}
}
