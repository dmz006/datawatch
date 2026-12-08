// Source: docs/howto/automata-events.md (session event kinds).

package autonomous

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var sessionKinds = []string{
	"session.started",
	"session.state_changed",
	"session.finish_signalled",
	"session.ended",
}

func TestSessionKindsAreListedAndSubscribable(t *testing.T) {
	listed := map[string]EventKindInfo{}
	for _, info := range ListEventKinds() {
		listed[info.Kind] = info
	}
	sink := SubscriptionSink{Type: SinkAlert, Target: "ops"}
	for _, kind := range sessionKinds {
		info, ok := listed[kind]
		if !ok {
			t.Errorf("%s is not listed", kind)
			continue
		}
		if info.Group != "session" {
			t.Errorf("%s group = %q, want session", kind, info.Group)
		}
		if info.Description == "" || strings.Contains(info.Description, "\n") {
			t.Errorf("%s description = %q, want one line", kind, info.Description)
		}
		sub := Subscription{Filter: LifecycleFilter{Kinds: []string{kind}}, Sink: sink}
		if err := ValidateSubscription(sub, time.Now()); err != nil {
			t.Errorf("subscription on %s: %v", kind, err)
		}
	}
	sub := Subscription{Filter: LifecycleFilter{Level: "session", SessionID: "host-ab12"}, Sink: sink}
	if err := ValidateSubscription(sub, time.Now()); err != nil {
		t.Errorf("subscription on level session: %v", err)
	}
}

func TestSessionKindsAreNotNotifyKinds(t *testing.T) {
	notify := ValidNotifyEventKinds()
	for _, kind := range sessionKinds {
		if slices.Contains(notify, kind) {
			t.Errorf("%s is a notify kind; session events are opt-in", kind)
		}
	}
}

func TestAnEmptyFilterReceivesNoSessionEvent(t *testing.T) {
	ev := LifecycleEvent{Kind: KindSessionStateChanged, Level: LevelSession, SessionID: "host-ab12", PRDID: "a1"}
	cases := []struct {
		name   string
		filter LifecycleFilter
		want   bool
	}{
		{"empty", LifecycleFilter{}, false},
		{"only an Automaton id", LifecycleFilter{PRDID: "a1"}, false},
		{"only a session id", LifecycleFilter{SessionID: "host-ab12"}, false},
		{"the level", LifecycleFilter{Level: LevelSession}, true},
		{"the kind", LifecycleFilter{Kinds: []string{KindSessionStateChanged}}, true},
		{"another session kind", LifecycleFilter{Kinds: []string{KindSessionEnded}}, false},
		{"this session", LifecycleFilter{Level: LevelSession, SessionID: "host-ab12"}, true},
		{"another session", LifecycleFilter{Level: LevelSession, SessionID: "host-cd34"}, false},
		{"this kind of another session", LifecycleFilter{Kinds: []string{KindSessionStateChanged}, SessionID: "host-cd34"}, false},
	}
	for _, c := range cases {
		if got := c.filter.Matches(ev); got != c.want {
			t.Errorf("filter %s: Matches = %v, want %v", c.name, got, c.want)
		}
	}

	m := &Manager{}
	defer m.lifecycleBus().Close()
	m.emit(ev)
	m.emit(LifecycleEvent{Kind: PRDStatusKind(PRDRunning), Level: LevelPRD, PRDID: "a1"})
	// One subscriber is served in order, so the second event arriving settles the first.
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := m.RecentLifecycleEvents(time.Time{})
		if slices.ContainsFunc(got, func(e LifecycleEvent) bool { return e.Level == LevelPRD }) {
			if len(got) != 1 {
				t.Errorf("history holds %d events, want only the Automaton one", len(got))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the Automaton event never reached the history")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSessionEventTextNamesTheSession(t *testing.T) {
	got := DescribeLifecycleEvent(LifecycleEvent{
		Kind: KindSessionStateChanged, Level: LevelSession, SessionID: "host-ab12",
		OldStatus: "running", NewStatus: "waiting_input",
	})
	if want := "session host-ab12: state changed running -> waiting_input"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}

	got = DescribeLifecycleEvent(LifecycleEvent{
		Kind: KindSessionEnded, Level: LevelSession, SessionID: "host-ab12",
		OldStatus: "running", NewStatus: "complete", PRDID: "a1", TaskID: "t2",
	})
	if want := "session host-ab12: ended running -> complete (Automaton a1) (task t2)"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}

	got = DescribeLifecycleEvent(LifecycleEvent{Kind: KindSessionStarted, Level: LevelSession, SessionID: "host-ab12"})
	if want := "session host-ab12: started"; got != want {
		t.Errorf("text without states = %q, want %q", got, want)
	}
}
