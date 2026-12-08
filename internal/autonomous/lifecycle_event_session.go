// Session lifecycle event kinds. They are registered, not built in, so that they
// stay out of the default notifications and the web app's copy of that list.

package autonomous

import (
	"fmt"
	"strings"
)

// Session event kinds.
const (
	KindSessionStarted         = "session.started"
	KindSessionStateChanged    = "session.state_changed"
	KindSessionFinishSignalled = "session.finish_signalled"
	KindSessionEnded           = "session.ended"
)

func init() {
	for kind, desc := range map[string]string{
		KindSessionStarted:         "A session started.",
		KindSessionStateChanged:    "A session moved to a different state.",
		KindSessionFinishSignalled: "A session's worker signalled that it finished; the session has not ended yet.",
		KindSessionEnded:           "A session ended.",
	} {
		if err := RegisterEventKind(EventKindInfo{Kind: kind, Group: EventGroupSession, Description: desc}); err != nil {
			panic(err)
		}
	}
}

func describeSessionEvent(ev LifecycleEvent) string {
	var b strings.Builder
	what := strings.ReplaceAll(strings.TrimPrefix(ev.Kind, string(LevelSession)+"."), "_", " ")
	fmt.Fprintf(&b, "session %s: %s", ev.SessionID, what)
	if ev.OldStatus != "" || ev.NewStatus != "" {
		fmt.Fprintf(&b, " %s -> %s", ev.OldStatus, ev.NewStatus)
	}
	if ev.PRDID != "" {
		fmt.Fprintf(&b, " (Automaton %s)", ev.PRDID)
	}
	if ev.TaskID != "" {
		fmt.Fprintf(&b, " (task %s)", ev.TaskID)
	}
	if ev.Forward != nil {
		fmt.Fprintf(&b, " (forwarded from %s)", ev.Forward.OriginHost)
	}
	return b.String()
}
