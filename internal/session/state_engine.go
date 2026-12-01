// Package session — channel-driven state engine (BL266, v6.11.24).
//
// Replaces v6.11.18→v6.11.23's natural-language phrase classifier as the
// PRIMARY state-change driver. Operator-directed (datawatch session
// 2026-05-05): "go with C" — structured signals where they exist
// (opencode-acp), event-rate fallback for everything else (claude-code
// MCP, ollama chat, etc.). NLP classifier is now advisory only — it can
// raise confidence on a transition that already passed the structural
// gate, but it cannot trigger state changes by itself.
//
// Three event types:
//   - EventRunning   — backend says it's working (busy / step-start /
//                      message.part.delta / pane content changed / operator
//                      typed input). Bumps LastChannelEventAt; if state was
//                      WaitingInput, transitions back to Running.
//   - EventIdle      — backend says it stopped (session.idle, ACP idle).
//                      Direct WaitingInput transition. Authoritative.
//   - EventComplete  — backend says the task is done (session.completed,
//                      message.completed, DATAWATCH_COMPLETE marker).
//                      Direct StateComplete transition.
//
// Plus the watcher: any Running session whose LastChannelEventAt is older
// than the input-idle timeout for its backend flips to WaitingInput. That
// timeout resolves per backend through the config accessors: an explicit
// override wins, print-mode backends default to off (silence alone never
// decides them), and interactive families get the global input-idle
// timeout; opencode-acp keeps its longer silence floor. Before the flip, the
// liveness rule governs every recorded non-claude-code family: a dead
// process stalls the session (StateStalled, never WaitingInput), and a live
// process with fresh writes stays Running with LastChannelEventAt refreshed.
//
// PWA-side: the LastChannelEventAt timestamp is broadcast as part of the
// Session payload so the UI can render an amber "stale comms" badge after
// ~2 s of silence without any server-side state change.

package session

import (
	"context"
	"time"
)

// ChannelEventKind enumerates the structural channel-event types the state
// engine understands. Distinct from natural-language signals.
type ChannelEventKind int

const (
	EventRunning ChannelEventKind = iota
	EventIdle
	EventComplete
)

// String names the event kind for the journal and for timeline reasons.
func (k ChannelEventKind) String() string {
	switch k {
	case EventRunning:
		return "running"
	case EventIdle:
		return "idle"
	case EventComplete:
		return "complete"
	}
	return "unknown"
}

// DefaultRunningToWaitingGap is the universal-fallback silence window. A
// Running session whose LastChannelEventAt is older than this is flipped
// to WaitingInput by the watcher. Operator-chosen 2026-05-05 (15 s, see
// rationale in BL266 thread). Long-running tool calls that produce
// no pane changes will trigger this — that's intentional, the operator
// said "having some indicator after a few seconds even if it's wrong is
// better than no indicator for minutes".
const DefaultRunningToWaitingGap = 15 * time.Second

// acpSilenceGap is the silence window for opencode-acp sessions, which report
// idle themselves; see runChannelStateWatcherTick.
const acpSilenceGap = 5 * time.Minute

// MarkChannelEvent records a structural channel event for a session.
// kind drives the state transition; ts records when the event happened
// (zero → time.Now). All transitions are write-locked through the store
// callback (Update) so concurrent readers see consistent state.
//
// Behaviour:
//
//   - EventRunning: bumps LastChannelEventAt. If state ∈ {WaitingInput,
//     RateLimited}, transitions to Running. Never resurrects a terminal
//     state (Complete/Failed/Killed are sticky).
//   - EventIdle: bumps LastChannelEventAt. If state == Running, transitions
//     to WaitingInput. Authoritative — bypasses the gap watcher.
//   - EventComplete: bumps LastChannelEventAt. If state ∈ {Running,
//     WaitingInput, RateLimited}, transitions to StateComplete. Sticky.
func (m *Manager) MarkChannelEvent(fullID string, kind ChannelEventKind) {
	m.markChannelEventAt(fullID, kind, time.Now())
}

// markChannelEventAt is the testable form — accepts an explicit timestamp
// so unit tests can drive the gap watcher without sleeping.
func (m *Manager) markChannelEventAt(fullID string, kind ChannelEventKind, ts time.Time) {
	if m == nil || m.store == nil {
		return
	}
	sess, ok := m.store.Get(fullID)
	if !ok || sess == nil {
		return
	}
	if ts.IsZero() {
		ts = time.Now()
	}
	proven := kind != EventComplete || !isLive(m.store.Snapshot(sess).State) || m.proveComplete(sess, nil, true)
	var oldState, newState State
	sticky := false
	// Field writes go through store.Mutate so they cannot race with
	// persist() marshalling this session on another goroutine.
	m.store.Mutate(func() {
		oldState = sess.State
		sess.LastChannelEventAt = ts

		// Sticky locks — never override these from a channel event. RateLimited
		// is intentionally locked too: only the rate-limit cooldown timer (or
		// an operator-issued resume) can leave that state, otherwise a benign
		// channel keep-alive would silently kick us back into Running and
		// re-trigger the rate-limit hammer.
		if oldState == StateComplete || oldState == StateFailed || oldState == StateKilled || oldState == StateRateLimited {
			sticky = true
			return
		}

		defer func() { newState = sess.State }()
		switch kind {
		case EventRunning:
			if oldState == StateWaitingInput {
				sess.State = StateRunning
				sess.UpdatedAt = ts
				m.debugf("MarkChannelEvent(running): %s %s → Running", sess.FullID, oldState)
			}
		case EventIdle:
			if oldState == StateRunning {
				sess.State = StateWaitingInput
				sess.UpdatedAt = ts
				m.debugf("MarkChannelEvent(idle): %s Running → WaitingInput (structural)", sess.FullID)
			}
		case EventComplete:
			if proven && isLive(oldState) {
				sess.State = StateComplete
				sess.UpdatedAt = ts
				m.debugf("MarkChannelEvent(complete): %s %s → Complete (structural)", sess.FullID, oldState)
			}
		}
	})
	_ = m.store.Save(sess)
	if sticky {
		return
	}
	if newState == StateComplete && oldState != newState {
		m.recordEnd(sess, m.getTracker(sess.FullID), oldState, newState,
			EndReason{Caller: "channel-event", Reason: "channel event: " + kind.String()})
	}
	// Fire downstream hooks for state changes (mirrors the historical
	// MarkChannelActivityFromText behaviour). onStateChange always; onSessionEnd
	// only on the Running/WaitingInput → Complete transition.
	if oldState != newState {
		if m.onStateChange != nil {
			m.onStateChange(sess, oldState)
		}
		if newState == StateComplete {
			m.emitSessionEnd(sess)
		}
	}
}

// StartChannelStateWatcher launches the gap-based fallback watcher. Runs
// until ctx is cancelled. Tick interval and gap are configurable; pass
// zero to use defaults (1 s tick, DefaultRunningToWaitingGap).
//
// v6.12.2 — operator-reported regression: after a daemon restart, every
// resumed session was flipped to WaitingInput on the first watcher tick
// because the on-disk LastChannelEventAt timestamps were necessarily
// older than the gap. Two changes:
//
//  1. ResumeMonitors now resets LCE to time.Now() for sessions whose
//     tmux pane is confirmed alive (positive evidence of activity).
//  2. The watcher takes a 30 s warm-up grace period after start before
//     its first transition, so any sessions that resumed without
//     pane-content changes still have a chance to settle.
//
// Sessions with zero LastChannelEventAt are skipped (no events seen yet
// — could be a fresh session that hasn't produced output).
func (m *Manager) StartChannelStateWatcher(ctx context.Context, tick, gap time.Duration) {
	if tick <= 0 {
		tick = time.Second
	}
	if gap <= 0 {
		gap = DefaultRunningToWaitingGap
	}
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		startup := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// 30 s warm-up grace — defensive against ResumeMonitors
				// edge cases where LCE didn't get reset for some session.
				if time.Since(startup) < 30*time.Second {
					continue
				}
				m.runChannelStateWatcherTick(time.Now(), gap)
			}
		}
	}()
}

// runChannelStateWatcherTick is the testable single-tick body — no
// sleep, no goroutine. Tests call it directly with a synthetic clock.
func (m *Manager) runChannelStateWatcherTick(now time.Time, gap time.Duration) {
	if m == nil || m.store == nil {
		return
	}
	// Busy probe, recovery pass: a delivered one-shot worker that went
	// WaitingInput while its pane still shows work returns to Running. Running
	// first, so the gap pass below sees the refreshed LastChannelEventAt.
	// For liveness-rule families the same tick also notices a worker whose
	// process died while the record was still open: that is Stalled, never
	// WaitingInput.
	for _, sess := range m.store.List() {
		if sess == nil || sess.State != StateWaitingInput || !sess.OneShot {
			continue
		}
		if !m.TaskDelivered(sess.FullID) {
			continue
		}
		if livenessRuleApplies(sess.BackendFamily) && m.tmux != nil &&
			m.livenessVerdictFor(sess, now) == LivenessStalled {
			sess.State = StateStalled
			sess.UpdatedAt = now
			_ = m.store.Save(sess)
			if m.onStateChange != nil {
				m.onStateChange(sess, StateWaitingInput)
			}
			m.debugf("ChannelStateWatcher: %s WaitingInput → Stalled (liveness rule, family %s)", sess.FullID, sess.BackendFamily)
			continue
		}
		m.applyBusyProbe(sess.FullID, now)
	}
	for _, sess := range m.store.List() {
		if sess == nil || sess.State != StateRunning {
			continue
		}
		if sess.LastChannelEventAt.IsZero() {
			continue
		}
		// v6.11.26 — DROPPED the UpdatedAt fallback. Operator debugging
		// 2026-05-05 found that legacy "no prompt → revert to Running"
		// reverters (manager.go:1615/3928/4094/4274/4346) bump UpdatedAt
		// every ~2 s on the structured-channel monitor tick. The
		// fallback's "treat fresh UpdatedAt as activity" turned that
		// internal housekeeping into a permanent watcher bypass — gap
		// would never fire even when LCE was minutes stale. LCE only.
		ref := sess.LastChannelEventAt
		sessGap := gap
		idleOff := false
		if m.cfg != nil && sess.BackendFamily != "" {
			// Per-backend input-idle timeout (LivenessInputIdleTimeoutEffective):
			// an explicit override wins; a print-mode backend with no override
			// gets 0 — off — headless runs never wait for input, so silence
			// alone must not decide their state; an interactive family gets
			// the global input-idle timeout.
			sec := m.cfg.LivenessInputIdleTimeoutEffective(sess.BackendFamily)
			if sec == 0 {
				idleOff = true
			} else {
				sessGap = time.Duration(sec) * time.Second
			}
		}
		if sess.BackendFamily == "opencode-acp" && sessGap < acpSilenceGap {
			// ACP reports idle explicitly (session.status idle / session.idle), and a
			// slow model can be silent for well over 15 s mid-turn. The fallback
			// only guards a dropped event stream.
			sessGap = acpSilenceGap
			idleOff = false
		}
		if !idleOff && now.Sub(ref) < sessGap {
			continue
		}
		// The liveness rule is the first decision for every recorded
		// non-claude-code family: a dead process with the record still open
		// is a stalled session, never a waiting one; live and writing stays
		// Running with LastChannelEventAt refreshed, restarts the gap, and
		// the next silence check is a full gap later.
		if livenessRuleApplies(sess.BackendFamily) && m.tmux != nil {
			switch m.livenessVerdictFor(sess, now) {
			case LivenessRunning:
				m.markChannelEventAt(sess.FullID, EventRunning, now)
				continue
			case LivenessStalled:
				sess.State = StateStalled
				sess.UpdatedAt = now
				_ = m.store.Save(sess)
				if m.onStateChange != nil {
					m.onStateChange(sess, StateRunning)
				}
				m.debugf("ChannelStateWatcher: %s Running → Stalled (liveness rule, family %s)", sess.FullID, sess.BackendFamily)
				continue
			}
			// LivenessWaitingInput and LivenessNoOpinion both fall through to
			// the universal flip below.
		}
		// Busy probe, gap pass: a silent but working pane keeps the session
		// Running. applyBusyProbe refreshes LastChannelEventAt, so the gap
		// restarts and the next flip check is a full gap later.
		if m.applyBusyProbe(sess.FullID, now) {
			continue
		}
		oldState := sess.State
		sess.State = StateWaitingInput
		sess.UpdatedAt = now
		_ = m.store.Save(sess)
		if m.onStateChange != nil {
			m.onStateChange(sess, oldState)
		}
		m.debugf("ChannelStateWatcher: %s %s → WaitingInput (gap %.0fs ≥ %.0fs)", sess.FullID, oldState, now.Sub(ref).Seconds(), gap.Seconds())
	}
}

// classifyACPEventType maps an opencode-acp event type string to a
// structural ChannelEventKind, or returns (0, false) if no mapping
// exists (the caller should fall back to text-event handling).
//
// Authoritative mappings (per opencode SSE protocol observed in
// internal/llm/backends/opencode/acpbackend.go event handler):
//
//   - busy / step-start / message.part.delta / message.part.updated → Running
//   - idle / session.idle → Idle
//   - session.completed / message.completed → Complete
func classifyACPEventType(eventType, statusType string) (ChannelEventKind, bool) {
	switch eventType {
	case "session.completed", "message.completed":
		return EventComplete, true
	case "session.idle":
		return EventIdle, true
	case "session.status":
		switch statusType {
		case "busy":
			return EventRunning, true
		case "idle":
			return EventIdle, true
		}
	case "step-start", "message.part.delta", "message.part.updated":
		return EventRunning, true
	}
	return 0, false
}

// MarkACPEvent is the typed entry point opencode-acp calls for each SSE
// event. Bypasses the natural-language classifier entirely — opencode's
// own state machine is the source of truth for opencode-acp sessions.
//
// rawText is optional and only used for logging; it does NOT drive state.
func (m *Manager) MarkACPEvent(fullID, eventType, statusType string) {
	kind, ok := classifyACPEventType(eventType, statusType)
	if !ok {
		// Unmapped event (server.heartbeat, message.updated, session.diff, …).
		// Heartbeats say nothing about the session; other unmapped events are
		// housekeeping that can trail a finished turn, so they must never
		// resurrect a waiting session. Only refresh the activity timestamp of a
		// session that is already running.
		if eventType == "server.heartbeat" || eventType == "server.connected" {
			return
		}
		m.touchIfRunning(fullID)
		return
	}
	switch kind {
	case EventRunning:
		m.acpTurnSeen(fullID, true)
	case EventIdle:
		// A one-shot ACP worker is done when its first working turn goes idle:
		// opencode never emits session.completed, and without a terminal state
		// the autonomous verifier waits forever.
		if m.acpTurnSeen(fullID, false) {
			if sess, ok := m.store.Get(fullID); ok && sess != nil && sess.OneShot {
				kind = EventComplete
			}
		}
	}
	m.MarkChannelEvent(fullID, kind)
}

// touchIfRunning refreshes LastChannelEventAt without changing state, and only
// when the session is currently Running.
func (m *Manager) touchIfRunning(fullID string) {
	if m == nil || m.store == nil {
		return
	}
	sess, ok := m.store.Get(fullID)
	if !ok || sess == nil || sess.State != StateRunning {
		return
	}
	sess.LastChannelEventAt = time.Now()
	_ = m.store.Save(sess)
}

// acpTurnSeen records (set=true) or reports (set=false) whether an ACP session
// has had a working turn.
func (m *Manager) acpTurnSeen(fullID string, set bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.acpBusySeen == nil {
		m.acpBusySeen = map[string]bool{}
	}
	if set {
		m.acpBusySeen[fullID] = true
		return true
	}
	return m.acpBusySeen[fullID]
}
