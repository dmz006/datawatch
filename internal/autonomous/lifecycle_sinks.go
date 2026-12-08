// Lifecycle sinks are the built-in consumers of the in-process event
// dispatcher: an alert-store write and an SSE/mobile topic push per
// matched event. The daemon (internal/server) wires them once at
// startup; this package takes plain function values as callbacks so
// it never imports internal/alerts or internal/server (server already
// imports autonomous — importing back would be a cycle). Levels are
// plain strings ("info"/"warn"/"error") for the same reason: the
// daemon maps them onto the alerts package's level type.

package autonomous

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dmz006/datawatch/internal/alerts"
)

// SinkConfig — wired once at daemon startup. The sinks subscribe to
// every notify event kind (ValidNotifyEventKinds); which of those
// actually deliver is gated per event by the resolver
// (NotifyEventAllowed, see notify_events_resolve.go): the resolved set
// is applied first (Automaton > profile > global default, the global
// tier being autonomous.notify.default_events), and the built-in sinks
// can only deliver what an Automaton's resolved set allows.
type SinkConfig struct {
	// RecordAlert is called per matched event. level is one of
	// "info" / "warn" / "error" (the daemon maps these onto the
	// alerts package levels, so this package does not import it).
	RecordAlert func(alerts.Notice)
	// PublishTopics is called per matched event with the topics to
	// push to (the daemon forwards each to the SSE/mobile bus).
	PublishTopics func(topics []string, title, message string)
	// CommSink and CommWindow are both optional; when CommSink is nil
	// the comm fan-out is inactive. When set, matched events also
	// accumulate per Automaton and their comm text is sent as ONE
	// coalesced message per PRD after a quiet window, so an event burst
	// does not flood the channel. Only the comm text is coalesced:
	// RecordAlert and PublishTopics still run at once for every matched
	// event. A caller that installs CommSink must therefore make sure
	// its RecordAlert does not send the alert to comm as well.
	// CommWindow <= 0 falls back to the package default (5s).
	CommSink   func(text string)
	CommWindow time.Duration
}

const (
	// lifecycleSinkMsgLimit bounds the "(msg …)" fragment of
	// DescribeLifecycleEvent: long enough to identify the event,
	// short enough to stay one line in an alert list or push payload.
	lifecycleSinkMsgLimit = 160
	// lifecycleSinkMsgSuffix is appended when the message was trimmed.
	lifecycleSinkMsgSuffix = "…"
)

// lifecycleSinkMessage picks the free-form detail worth surfacing for
// ev (the guardrail verdict summary — or its issues when the summary
// is empty, else the coinciding decision note), flattened to a single
// line and truncated. Empty when the event carries none of them.
func lifecycleSinkMessage(ev LifecycleEvent) string {
	msg := ""
	if ev.Verdict != nil {
		msg = ev.Verdict.Summary
		if msg == "" && len(ev.Verdict.Issues) > 0 {
			// A verdict without a summary still names what it tripped
			// on — surface that instead of an empty "(msg )".
			msg = "guardrails: " + strings.Join(ev.Verdict.Issues, "; ")
		}
	}
	if msg == "" && ev.Decision != nil {
		msg = ev.Decision.Note
	}
	if msg == "" {
		return ""
	}
	return flattenSinkText(msg)
}

// flattenSinkText collapses s to a single trimmed line and truncates it
// to lifecycleSinkMsgLimit runes (plus lifecycleSinkMsgSuffix).
func flattenSinkText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " ")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > lifecycleSinkMsgLimit {
		s = string([]rune(s)[:lifecycleSinkMsgLimit]) + lifecycleSinkMsgSuffix
	}
	return s
}

// describeWarningEvent renders the opt-in warning kinds, which carry no
// status transition:
//
//	Automaton <id> (task <id>): scope warning - files: a, b
//	Automaton <id> (task <id>): guardrail <name> warn - <verdict summary>
//
// The link target is appended when set. Operator-facing text says
// Automaton, never PRD.
func describeWarningEvent(ev LifecycleEvent) string {
	var b strings.Builder
	switch {
	case ev.PRDID != "":
		fmt.Fprintf(&b, "Automaton %s", ev.PRDID)
		if ev.TaskID != "" {
			fmt.Fprintf(&b, " (task %s)", ev.TaskID)
		}
	case ev.TaskID != "":
		fmt.Fprintf(&b, "task %s", ev.TaskID)
	default:
		b.WriteString(ev.Kind)
	}
	b.WriteString(": ")
	detail := ""
	if ev.Kind == KindScopeWarning {
		b.WriteString("scope warning")
		if len(ev.Files) > 0 {
			detail = "files: " + flattenSinkText(strings.Join(ev.Files, ", "))
		}
	} else {
		if ev.Guardrail != "" {
			fmt.Fprintf(&b, "guardrail %s warn", ev.Guardrail)
		} else {
			b.WriteString("guardrail warn")
		}
		detail = lifecycleSinkMessage(ev)
	}
	if detail != "" {
		b.WriteString(" - " + detail)
	}
	if ev.Link != "" {
		fmt.Fprintf(&b, " (link %s)", ev.Link)
	}
	return b.String()
}

// DescribeLifecycleEvent renders one human-readable line:
// "PRD <id>: <old> -> <new>" plus " (task <id>)" and
// " (msg …)" when those fields are non-empty (truncate msg to ~160
// chars). PRDID empty -> "task <TaskID>: <old> -> <new>". The opt-in
// warning kinds (scope_warning, guardrail_warn) have no status
// transition and render through describeWarningEvent instead; session
// events render through describeSessionEvent.
func DescribeLifecycleEvent(ev LifecycleEvent) string {
	// First: a worker's session event also names an Automaton and would read as its status change.
	if ev.Level == LevelSession {
		return describeSessionEvent(ev)
	}
	if ev.Kind == KindScopeWarning || ev.Kind == KindGuardrailWarn {
		return describeWarningEvent(ev)
	}
	var b strings.Builder
	if ev.PRDID != "" {
		fmt.Fprintf(&b, "PRD %s: %s -> %s", ev.PRDID, ev.OldStatus, ev.NewStatus)
		if ev.TaskID != "" {
			fmt.Fprintf(&b, " (task %s)", ev.TaskID)
		}
	} else if ev.TaskID != "" {
		fmt.Fprintf(&b, "task %s: %s -> %s", ev.TaskID, ev.OldStatus, ev.NewStatus)
	} else {
		// No PRD or task id (rare — e.g. a bus-wide event): still
		// render something attributable.
		fmt.Fprintf(&b, "%s: %s -> %s", ev.Kind, ev.OldStatus, ev.NewStatus)
	}
	if msg := lifecycleSinkMessage(ev); msg != "" {
		fmt.Fprintf(&b, " (msg %s)", msg)
	}
	if ev.Forward != nil {
		// A peer-forwarded event names the daemon it originated on.
		fmt.Fprintf(&b, " (forwarded from %s)", ev.Forward.OriginHost)
	}
	return b.String()
}

// sinkLevel maps an event kind onto the alert levels the daemon knows:
// terminal failure kinds are "error", everything else the sinks fire
// on is "warn".
func sinkLevel(ev LifecycleEvent) string {
	switch {
	case strings.HasSuffix(ev.Kind, ".failed"),
		strings.HasSuffix(ev.Kind, ".blocked"),
		strings.HasSuffix(ev.Kind, ".rejected"):
		return "error"
	default:
		return "warn"
	}
}

// InstallLifecycleSinks subscribes the built-in sinks to every notify
// event kind and returns a cancel func that unsubscribes them.
// Delivery is then gated per event by the resolver: the first thing
// the handler does is NotifyEventAllowed, so a sink only sees events
// whose kind is in the Automaton's resolved set (or test events, which
// are never gated). A sink config with no callbacks is a no-op:
// there is nothing to deliver to.
//
// Panics inside RecordAlert/PublishTopics do not take the daemon
// down: lifecycleSub.deliver (lifecycle_event.go) already wraps
// every subscriber callback in recover(), so the sinks rely on the
// dispatcher's isolation rather than layering a second recover here.
func InstallLifecycleSinks(m *Manager, sc SinkConfig) (cancel func()) {
	cancel = func() {}
	if m == nil || (sc.RecordAlert == nil && sc.PublishTopics == nil && sc.CommSink == nil) {
		return cancel
	}
	// One shared sink for the subscription's lifetime: coalescing only
	// works if every matched event lands in the same accumulator (a
	// per-event sink would have a 1-bucket window and defeat the point).
	var comm *CommFanoutSink
	if sc.CommSink != nil {
		comm = NewCommFanoutSink(sc.CommSink, sc.CommWindow)
	}
	subCancel := m.Subscribe(LifecycleFilter{Kinds: ValidNotifyEventKinds()}, func(ev LifecycleEvent) {
		// Gate first: the resolved set (see NotifyEventAllowed) applies
		// before this sink's own filter — a kind outside the Automaton's
		// resolved set is never delivered, no matter what the filter says.
		if !m.NotifyEventAllowed(ev) {
			return
		}
		// Comm fan-out active: the event's comm text joins its
		// Automaton's bucket and goes out in the next quiet-window
		// flush. Handle only accumulates, and runs first so that a
		// panicking sink below cannot cost the comm message. The alert
		// and topic sinks below are not coalesced.
		if comm != nil {
			comm.Handle(ev)
		}
		msg := DescribeLifecycleEvent(ev)
		if sc.RecordAlert != nil {
			sc.RecordAlert(alerts.ExternalNotice(alerts.ParseLevel(sinkLevel(ev)), ev.Kind, msg))
		}
		if sc.PublishTopics != nil {
			topics := []string{"alerts"}
			if ev.PRDID != "" {
				// PRD-scoped feed in addition to the global one, so
				// per-PRD dashboards/clients can follow just theirs.
				topics = append(topics, "automaton-"+ev.PRDID)
			}
			sc.PublishTopics(topics, ev.Kind, msg)
		}
	})
	cancel = func() {
		subCancel()
		if comm != nil {
			// Close() is idempotent and panic-free (see comm_fanout.go):
			// it stops the pending per-bucket timers (no leaked timer
			// goroutines outlive the subscription) and flushes anything
			// still accumulated so the shutdown does not drop events.
			comm.Close()
		}
	}
	return cancel
}
