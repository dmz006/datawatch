// BL427 (phase 3) — session-push delivery for persisted lifecycle
// subscriptions. Design: docs/plans/2026-10-13-prd-lifecycle-events.md
// (Phases item 3).
//
// LifecycleSubscriptionEngine runs the operator's persisted
// Subscription records (SubscriptionStore) against the live dispatcher:
// for each subscription it registers the subscription's LifecycleFilter
// via Manager.Subscribe and delivers matching events to the sink —
// session sinks go to a datawatch-managed session, preferring that
// session's Claude Code channel bridge (POST http://127.0.0.1:<ChannelPort>
// //send) and falling back to typing the text into the session
// (Manager.SendInput, source tag "lifecycle-sub") when the port is 0,
// the bridge POST errors, or no bridge is configured. Delivery runs on
// the dispatcher's per-subscriber goroutine, so a slow or stalled target
// can never block the executor's emit path.
//
// The engine resyncs whenever the store changes (create, delete, expiry
// prune, one-shot consumption) and cancels every registration on Close.
// One-shot subscriptions are removed from the store ONLY after a
// successful delivery. A one-shot to a session is typed, not bridged, and is
// kept and retried until it is typed (lifecycle_oneshot.go). Other session
// deliveries are tried twice. Text that may already be in the session is
// never sent again, and the operator gets an alert.
//
// Wiring: session lookup, the bridge POST and SendInput are injected as
// function values (SessionPushConfig), so this file calls no session manager
// and nothing of internal/server (see SinkConfig); it uses internal/session
// only to read what a SendInput error proves. The daemon wires them next to
// InstallLifecycleSinks.
//
// Webhook-sink subscriptions (SinkWebhook) are delivered by WebhookSink on the
// same per-subscriber goroutine, so a stalled receiver delays only its own
// subscription. Each webhook subscription runs its deliveries under a context
// that survives unrelated store changes but is cancelled when that
// subscription is deleted, expires, or changes. Coalesce does not apply to
// webhook sinks. A one-shot webhook subscription is consumed only after a
// delivery succeeds, and while the webhook sink is disabled it stays armed.
//
// Peer-sink subscriptions (SinkPeer) are forwarded by PeerForwarder on the same
// per-subscriber goroutine and follow the same scope and one-shot rules. An event
// that arrived forwarded is never forwarded on.

package autonomous

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
)

// sessionPushSourceTag is the source tag for the SendInput fallback
// path, so a session's input history shows where the line came from
// (same convention as the discussion_subscribe dispatch).
const sessionPushSourceTag = "lifecycle-sub"

// sessionPushBridgeTimeout bounds the bridge POST so a dead or stalled
// channel bridge cannot stall delivery — the sender falls back to
// SendInput on any error, including timeout.
const sessionPushBridgeTimeout = 5 * time.Second

// sessionPushJanitorInterval is how often the janitor prunes expired
// subscriptions from the store (the delete fires the store's OnChanged
// hook → resync drops the filters → audit records the removal).
const sessionPushJanitorInterval = 30 * time.Second

// auditLifecycleSubCreate / auditLifecycleSubRemove are the audit
// actions for subscription create/delete records, emitted through the
// existing SetAuditFn path (JSON-lines + CEF mirror in the daemon's
// audit log writer — same pattern as the file-drift audit).
const (
	auditLifecycleSubCreate = "autonomous_lifecycle_subscription_create"
	auditLifecycleSubRemove = "autonomous_lifecycle_subscription_remove"
	auditLifecycleSubUpdate = "autonomous_lifecycle_subscription_update"
)

// CommSinkConfig drives the comm-sink delivery from persisted
// subscriptions: Send delivers a (possibly coalesced) message through
// the daemon's comm pipeline (routers / ntfy / email) and Window is
// the quiet window used when the subscription sets Coalesce (<= 0 falls
// back to commFanoutDefaultWindow). Send == nil disables comm sinks.
type CommSinkConfig struct {
	Send   func(text string)
	Window time.Duration
}

// SessionPushConfig is the dependency set for the session-push adapter.
// Every entry is an injected function value, wired by the daemon
// (internal/autonomous must not import internal/server: import cycle). Nil
// entries degrade delivery to the next fallback: no FindSession means
// the target is unresolvable (an error), no PostBridge means no bridge
// path (SendInput only), no SendInput means the session sink fails.
//
// Delivery is gated the same way as the built-in sinks: the FIRST thing
// the handler does, before ANY delivery, queueing, or one-shot
// deletion, is Manager.NotifyEventAllowed — the Automaton's resolved
// notify-event set (Automaton > profile > global default) is applied
// first, and a subscription narrows it; it can never widen it. A
// subscription to a kind outside the resolved set therefore fires
// nothing: no delivery attempt, no pending-event queueing, no one-shot
// consumption; the record stays armed until a DELIVERED event consumes
// it.
type SessionPushConfig struct {
	// FindSession resolves a session name, full ID, or short ID to the
	// session's FullID and channel-bridge port (0 when the session has
	// no bridge). ok==false means no such session.
	FindSession func(nameOrID string) (fullID string, channelPort int, ok bool)
	// PostBridge POSTs text to the session channel bridge's /send
	// endpoint on port. Nil → DefaultBridgePost.
	PostBridge func(port int, sessionID, text string) error
	// SendInput types text into a datawatch-managed session; source is
	// always sessionPushSourceTag. Nil → the fallback is unavailable.
	SendInput func(fullID, text, source string) error
	// HoldInput runs send, and keeps a standing message that finds the input
	// box in use to be typed later (session.Manager.HoldIfBusy). Nil → such
	// a message is dropped.
	HoldInput func(fullID, text, source string, send func() error) error
	// Comm drives comm-sink subscriptions.
	Comm CommSinkConfig
	// RecordAlert drives alert-sink subscriptions (nil → disabled).
	RecordAlert func(alerts.Notice)
	// PublishTopics drives topic-sink subscriptions (nil → disabled).
	PublishTopics func(topics []string, title, message string)
	// PendingQueue drives mcp_queue-sink subscriptions (nil → matching
	// events are dropped silently).
	PendingQueue *PendingEventQueue
	// Webhook drives webhook-sink subscriptions. Nil, or a sink whose live
	// settings are disabled, makes matching webhook events a no-op.
	Webhook *WebhookSink
	// Forwarder drives peer-sink subscriptions (SinkPeer). Nil, or a forwarder
	// whose live settings are disabled, leaves a matching peer event undelivered
	// and its one-shot subscription armed.
	Forwarder *PeerForwarder
}

// DefaultBridgePost POSTs text to the session channel bridge's
// http://127.0.0.1:<port>/send endpoint with the payload the bridge
// accepts — {"text","source":"datawatch","session_id":fullID} — and
// returns nil on a 2xx response. It has a 5-second timeout so a dead
// bridge falls through to the SendInput fallback instead of hanging.
func DefaultBridgePost(port int, sessionID, text string) error {
	if port <= 0 {
		return fmt.Errorf("bridge port must be positive (got %d)", port)
	}
	payload, err := json.Marshal(map[string]string{
		"text":       text,
		"source":     "datawatch",
		"session_id": sessionID,
	})
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: sessionPushBridgeTimeout}
	resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/send", port), "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("bridge /send: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// activeSubscription is one persisted subscription's live registration:
// the dispatcher cancel plus, for a coalescing comm subscription, the
// per-subscription CommFanoutSink the engine owns for it.
type activeSubscription struct {
	cancel func()
	comm   *CommFanoutSink
	sub    Subscription // as registered, to detect an in-place update on resync
}

// deliveryScope is the context a webhook subscription's deliveries run
// under. Resync re-registers every subscription, so the scope is kept across
// resyncs while the subscription is unchanged (an unrelated store change must
// not abort a retry in progress). It is cancelled when the subscription is
// deleted, expires, or changes, and when the engine closes.
type deliveryScope struct {
	ctx    context.Context
	cancel context.CancelFunc
	sub    Subscription
}

// LifecycleSubscriptionEngine wires persisted subscriptions from a
// SubscriptionStore to the dispatcher. Zero-value is not usable; build
// it with NewLifecycleSubscriptionEngine and call Start (idempotent) /
// Close (idempotent).
type LifecycleSubscriptionEngine struct {
	m     *Manager
	store *SubscriptionStore
	cfg   SessionPushConfig
	nowFn func() time.Time
	// afterFn arms the retry timer of a one-time message; it returns the
	// timer's stop function.
	afterFn func(d time.Duration, f func()) (stop func() bool)

	mu     sync.Mutex
	active map[string]*activeSubscription
	// scopes holds the delivery scope of each live webhook subscription.
	scopes map[string]*deliveryScope
	// one holds the one-time session messages in flight or waiting.
	one oneShotState
	// keepQueues names pending queues whose one-shot subscription was
	// just consumed: the next resync leaves them in place so the client
	// can still read the event the one-shot delivered.
	keepQueues map[string]bool
	started    bool
	closed     bool
	stop       chan struct{}

	// auditHook overrides the Manager's audit callback (tests capture
	// the records without a file audit log).
	auditHook func(action string, details map[string]any)
}

// PendingEvents returns the pending-events queue behind the mcp_queue
// sink (nil when none was configured).
func (e *LifecycleSubscriptionEngine) PendingEvents() *PendingEventQueue { return e.cfg.PendingQueue }

// NewLifecycleSubscriptionEngine builds the engine over m's dispatcher
// and the persisted subscriptions in store. cfg's nil PostBridge
// defaults to DefaultBridgePost.
func NewLifecycleSubscriptionEngine(m *Manager, store *SubscriptionStore, cfg SessionPushConfig) *LifecycleSubscriptionEngine {
	if cfg.PostBridge == nil {
		cfg.PostBridge = DefaultBridgePost
	}
	return &LifecycleSubscriptionEngine{
		m:     m,
		store: store,
		cfg:   cfg,
		nowFn: time.Now,
		afterFn: func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		},
		active: make(map[string]*activeSubscription),
		scopes: make(map[string]*deliveryScope),
		stop:   make(chan struct{}),
	}
}

// Start wires the store's OnChanged hook (resync on every mutation),
// performs the initial resync and starts the expiry janitor. Idempotent;
// an error only on a closed engine.
func (e *LifecycleSubscriptionEngine) Start() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return fmt.Errorf("lifecycle subscription engine already closed")
	}
	shouldStart := !e.started
	e.started = true
	e.mu.Unlock()

	e.store.OnChanged(e.resync)
	if shouldStart {
		e.resync()
		e.resumeOneShots()
		go e.janitor()
	}
	return nil
}

// Close cancels every live registration, flushes any pending coalesced
// comm lines (no matched event is dropped on shutdown), detaches the
// store hook and stops the janitor. Idempotent.
func (e *LifecycleSubscriptionEngine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	prevActive := e.active
	prevScopes := e.scopes
	e.active = make(map[string]*activeSubscription)
	e.scopes = make(map[string]*deliveryScope)
	close(e.stop)
	e.mu.Unlock()

	e.closeOneShots()
	e.store.OnChanged(nil)
	for _, sc := range prevScopes {
		sc.cancel()
	}
	for _, a := range prevActive {
		if a.comm != nil {
			a.comm.Close()
		}
		if a.cancel != nil {
			a.cancel()
		}
	}
}

// janitor prunes expired subscriptions on a fixed cadence. Delete
// Expired fires OnChanged → resync drops the filters and the audit hook
// records the removal.
func (e *LifecycleSubscriptionEngine) janitor() {
	tick := time.NewTicker(sessionPushJanitorInterval)
	defer tick.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-tick.C:
			if _, err := e.store.DeleteExpired(e.nowFn()); err != nil {
				log.Printf("[autonomous] lifecycle subscriptions: prune expired: %v", err)
			}
		}
	}
}

// resync brings the live registrations in line with the current store: new
// and changed subscriptions get their filter registered, vanished ones
// (deleted, expired, or consumed one-shots) and the old form of changed ones
// lose theirs, unchanged ones keep theirs, and the diff is emitted to the
// audit log via the existing SetAuditFn path.
func (e *LifecycleSubscriptionEngine) resync() {
	now := e.nowFn()
	subs := e.store.List("")
	subByID := make(map[string]Subscription, len(subs))
	for _, sub := range subs {
		subByID[sub.ID] = sub
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	prevActive := e.active
	prevIDs := make(map[string]bool, len(prevActive))
	for id := range prevActive {
		prevIDs[id] = true
	}

	next := make(map[string]*activeSubscription, len(subs))
	liveScoped := make(map[string]bool)
	var created, removed, updated []string
	for _, sub := range subs {
		if sub.ExpiresAt != nil && !sub.ExpiresAt.After(now) {
			continue // expired: not registered; the janitor deletes it
		}
		unchanged := false
		if prevIDs[sub.ID] {
			prevIDs[sub.ID] = false
			unchanged = reflect.DeepEqual(withoutDelivery(prevActive[sub.ID].sub), withoutDelivery(sub))
			if !unchanged {
				updated = append(updated, sub.ID)
			}
		} else {
			created = append(created, sub.ID)
		}
		if isDeliverySink(sub.Sink.Type) {
			e.scopeLocked(sub)
			liveScoped[sub.ID] = true
		}
		// An unchanged subscription keeps its registration: cancelling it
		// would drop the events it has queued and not handled yet.
		if unchanged {
			next[sub.ID] = prevActive[sub.ID]
			continue
		}
		var subCancel func()
		if isOneTimeSaved(sub) {
			subCancel = e.m.subscribeAccepting(sub.Filter, func(ev LifecycleEvent) { e.acceptOneShot(sub.ID, ev) }, func(ev LifecycleEvent) { e.handle(sub, ev) })
		} else {
			subCancel = e.m.Subscribe(sub.Filter, func(ev LifecycleEvent) { e.handle(sub, ev) })
		}
		var comm *CommFanoutSink
		if sub.Sink.Type == SinkComm && sub.Coalesce {
			comm = NewCommFanoutSink(e.cfg.Comm.Send, e.cfg.Comm.Window)
		}
		next[sub.ID] = &activeSubscription{cancel: subCancel, comm: comm, sub: sub}
	}
	for id := range prevIDs {
		if prevIDs[id] {
			removed = append(removed, id)
		}
	}
	// A webhook scope whose subscription is gone, expired, or no longer a
	// webhook sink ends now; an in-flight delivery for it is abandoned.
	for id, sc := range e.scopes {
		if !liveScoped[id] {
			sc.cancel()
			delete(e.scopes, id)
		}
	}
	e.active = next
	e.mu.Unlock()

	for _, id := range removed {
		if _, stored := subByID[id]; !stored {
			e.forgetOneShot(id)
		}
	}

	// Release pending queues no remaining subscription feeds.
	if e.cfg.PendingQueue != nil {
		live := make(map[string]bool)
		for _, sub := range subs {
			if sub.Sink.Type == SinkMCPQueue {
				live[strings.TrimSpace(sub.Sink.Target)] = true
			}
		}
		e.mu.Lock()
		keep := e.keepQueues
		e.keepQueues = nil
		e.mu.Unlock()
		for _, name := range e.cfg.PendingQueue.Names() {
			if !live[name] && !keep[name] {
				e.cfg.PendingQueue.Release(name)
			}
		}
	}

	// Tear the previous set down OUTSIDE e.mu: cancel may be called from
	// any goroutine (dispatcher contract), and comm Close flushes
	// pending lines through the injected comm send.
	for id, a := range prevActive {
		if next[id] == a {
			continue // kept
		}
		if a.comm != nil {
			a.comm.Close()
		}
		if a.cancel != nil {
			a.cancel()
		}
	}

	sort.Strings(created)
	sort.Strings(removed)
	sort.Strings(updated)
	for _, id := range updated {
		e.audit(auditLifecycleSubUpdate, subscriptionAuditDetails(subByID[id]))
	}
	for _, id := range created {
		e.audit(auditLifecycleSubCreate, subscriptionAuditDetails(subByID[id]))
	}
	for _, id := range removed {
		if sub, ok := subByID[id]; ok {
			e.audit(auditLifecycleSubRemove, subscriptionAuditDetails(sub))
		} else {
			e.audit(auditLifecycleSubRemove, map[string]any{"subscription_id": id})
		}
	}
}

// withoutDelivery is the subscription as its owner defined it: a change of
// the one-time message state or of the saved accepted event is not an update.
func withoutDelivery(sub Subscription) Subscription {
	sub.Delivery = nil
	sub.Queued = nil
	sub.Send = nil
	return sub
}

// subscriptionAuditDetails renders the fields an operator needs to
// audit a subscription create/delete from the audit log alone.
func subscriptionAuditDetails(sub Subscription) map[string]any {
	kinds := strings.Join(sub.Filter.Kinds, ",")
	if kinds == "" {
		kinds = "*"
	}
	actionType := ""
	if sub.Action != nil {
		actionType = sub.Action.Type
	}
	details := map[string]any{
		"subscription_id": sub.ID,
		"owner":           sub.Owner,
		"sink":            sub.Sink.Type,
		"action":          actionType,
		"one_shot":        sub.OneShot,
		"kinds":           kinds,
	}
	if sub.Sink.Type == SinkWebhook {
		// The host only: never the URL's userinfo, path or query, and never
		// the signing secret reference (Sink.SecretRef is not written at all).
		details["target_host"] = webhookTargetHost(sub.Sink.Target)
	}
	if sub.Sink.Type == SinkPeer {
		// The registered peer name: never the peer's address or bearer token.
		details["peer"] = sub.Sink.Target
	}
	return details
}

// isDeliverySink reports whether a sink type delivers on its own scope, a
// context that outlives unrelated store changes and is cancelled when the
// subscription changes or ends.
func isDeliverySink(sinkType string) bool {
	return sinkType == SinkWebhook || sinkType == SinkPeer
}

// handle is the subscribe callback for one persisted subscription. It
// runs on the dispatcher's per-subscriber goroutine — never on the
// executor's emit path — so slow targets (a stalled bridge, a busy
// session) delay only this subscription's queue.
func (e *LifecycleSubscriptionEngine) handle(sub Subscription, ev LifecycleEvent) {
	if isOneTimeSaved(sub) {
		e.handleQueuedOneShot(sub, ev)
		return
	}
	e.handleEvent(sub, ev)
}

func (e *LifecycleSubscriptionEngine) handleEvent(sub Subscription, ev LifecycleEvent) {
	if sub.ExpiresAt != nil && !sub.ExpiresAt.After(e.nowFn()) {
		return // expired: never fires (resync also drops the filter)
	}
	// GATE: the resolved set applies before any delivery, queueing, or
	// one-shot deletion — the resolver runs first, this subscription's
	// filter only narrows it (NotifyEventAllowed). A gated one-shot is
	// simply ignored and stays armed.
	if !e.m.LifecycleEventDeliverable(sub.Filter, ev) {
		return
	}

	switch sub.Sink.Type {
	case SinkSession:
		text := DescribeLifecycleEvent(ev)
		target := sub.Sink.Target
		if sub.Action != nil {
			// An action subscription delivers its ACTION text — and for
			// task.session_started that means the session the event
			// records (the newly started worker), not the subscription's
			// owner target.
			text = sub.Action.Text
			if ev.SessionID != "" {
				target = ev.SessionID
			}
		}
		if sub.OneShot {
			e.fireOneShot(sub, target, text, ev.ID)
			return
		}
		e.deliverSession(sub, target, text)

	case SinkComm:
		message := DescribeLifecycleEvent(ev)
		if a, ok := e.commSink(sub.ID); ok && a.comm != nil {
			a.comm.Handle(ev) // coalescing: per-Automaton quiet window
			return
		}
		if e.cfg.Comm.Send != nil {
			e.cfg.Comm.Send(message)
		}

	case SinkTopic:
		if e.cfg.PublishTopics == nil {
			return
		}
		topics := []string{"alerts"}
		if ev.PRDID != "" {
			topics = append(topics, "automaton-"+ev.PRDID)
		}
		e.cfg.PublishTopics(topics, ev.Kind, DescribeLifecycleEvent(ev))

	case SinkAlert:
		if e.cfg.RecordAlert == nil {
			return
		}
		e.cfg.RecordAlert(alerts.ExternalNotice(alerts.ParseLevel(sinkLevel(ev)), ev.Kind, DescribeLifecycleEvent(ev)))

	case SinkMCPQueue:
		if e.cfg.PendingQueue == nil {
			return
		}
		e.cfg.PendingQueue.Append(strings.TrimSpace(sub.Sink.Target), ev)
		if sub.OneShot {
			e.mu.Lock()
			if e.keepQueues == nil {
				e.keepQueues = make(map[string]bool)
			}
			e.keepQueues[strings.TrimSpace(sub.Sink.Target)] = true
			e.mu.Unlock()
			if derr := e.store.Delete(sub.ID); derr != nil {
				log.Printf("[autonomous] lifecycle sub %s: one-shot removal: %v", sub.ID, derr)
			}
		}

	case SinkWebhook:
		e.deliverWebhook(sub, ev)

	case SinkPeer:
		e.deliverPeer(sub, ev)
	}
}

// deliverPeer forwards one event to a federation peer. A forwarded event is
// never forwarded on, so it is skipped here (the forwarder would refuse it too).
// While forwarding is disabled nothing is sent and a one-shot subscription stays
// armed. A one-shot subscription is consumed only after a successful forward.
func (e *LifecycleSubscriptionEngine) deliverPeer(sub Subscription, ev LifecycleEvent) {
	if ev.Forward != nil || !e.cfg.Forwarder.Enabled() {
		return
	}
	ctx, ok := e.deliveryContext(sub.ID)
	if !ok {
		return // removed while this event was queued
	}
	send := func() error { return e.cfg.Forwarder.Forward(ctx, sub, ev) }
	if sub.OneShot {
		e.sendOneTime(ctx, sub, ev, send)
		return
	}
	if err := send(); err != nil {
		log.Printf("[autonomous] lifecycle sub %s: peer forward: %v", sub.ID, err)
	}
}

// deliverWebhook sends one event to a webhook subscription's receiver. It
// blocks only this subscription's dispatcher goroutine, which carries the
// retries (the proposal's retry policy). Coalesce is not applied: each
// matching event is one delivery. A one-shot subscription is consumed only
// after a successful delivery; a dropped delivery leaves it armed, and the
// sink has already raised the alert. While the sink is disabled nothing is
// sent and the subscription is left untouched.
func (e *LifecycleSubscriptionEngine) deliverWebhook(sub Subscription, ev LifecycleEvent) {
	if !e.cfg.Webhook.Enabled() {
		return
	}
	ctx, ok := e.deliveryContext(sub.ID)
	if !ok {
		return // removed while this event was queued
	}
	send := func() error { return e.cfg.Webhook.Deliver(ctx, sub, ev) }
	if sub.OneShot {
		e.sendOneTime(ctx, sub, ev, send)
		return
	}
	if err := send(); err != nil {
		log.Printf("[autonomous] lifecycle sub %s: webhook delivery: %v", sub.ID, err)
	}
}

// deliveryContext returns the live delivery scope's context for subID.
func (e *LifecycleSubscriptionEngine) deliveryContext(subID string) (context.Context, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sc, ok := e.scopes[subID]
	if !ok {
		return nil, false
	}
	return sc.ctx, true
}

// scopeLocked returns sub's delivery scope, replacing a scope whose
// subscription changed. The caller holds e.mu.
func (e *LifecycleSubscriptionEngine) scopeLocked(sub Subscription) *deliveryScope {
	if sc, ok := e.scopes[sub.ID]; ok {
		if reflect.DeepEqual(sc.sub, sub) {
			return sc
		}
		sc.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	sc := &deliveryScope{ctx: ctx, cancel: cancel, sub: sub}
	e.scopes[sub.ID] = sc
	return sc
}

// commSink returns the live registration for subID (for its coalescing
// comm sink), if any.
func (e *LifecycleSubscriptionEngine) commSink(subID string) (*activeSubscription, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.active[subID]
	return a, ok
}

// deliverSession delivers one standing session-sink message to target (a
// session name, full ID, or short ID): channel bridge first when the session
// has a port, SendInput as the fallback. On failure the engine retries once,
// then logs. A failure after keys were sent is not retried. One-time messages
// go through fireOneShot instead.
func (e *LifecycleSubscriptionEngine) deliverSession(sub Subscription, target, text string) {
	const attempts = 2
	for attempt := 1; attempt <= attempts; attempt++ {
		err := e.deliverSessionOnce(target, text)
		if err == nil {
			return
		}
		log.Printf("[autonomous] lifecycle sub %s: delivery attempt %d/%d to session %q failed: %v",
			sub.ID, attempt, attempts, target, err)
		if session.TextMayBeInSession(err) {
			e.alertUnsureDelivery(sub.ID, target)
			return
		}
		// A standing message is sent once, so it is handed over to be held.
		if errors.Is(err, session.ErrInputBoxNotFree) && e.cfg.HoldInput != nil {
			e.holdSessionInput(sub.ID, target, text)
			return
		}
	}
}

// holdSessionInput hands a message that found the input box in use to the
// held messages. HoldInput types it at once if the box is free by now.
func (e *LifecycleSubscriptionEngine) holdSessionInput(subID, target, text string) {
	fullID, _, ok := e.cfg.FindSession(target)
	if !ok {
		return
	}
	send := func() error { return e.typeIntoSession(target, text) }
	if err := e.cfg.HoldInput(fullID, text, sessionPushSourceTag, send); err != nil {
		log.Printf("[autonomous] lifecycle sub %s: message to session %q: %v", subID, target, err)
	}
}

// alertUnsureDelivery reports a send whose text may or may not have reached
// the session. It names ids only, never the text.
func (e *LifecycleSubscriptionEngine) alertUnsureDelivery(subID, target string) {
	if e.m == nil {
		return
	}
	e.m.deliveryAlert(alerts.ExternalNotice(alerts.LevelError, oneShotReviewTitle, fmt.Sprintf(
		"review needed: subscription=%s session=%s. The send failed after keys were sent, so datawatch does not send it again. Check the session.",
		subID, target)))
}

// deliverSessionOnce performs a single delivery: bridge when the
// resolved session has a ChannelPort, SendInput otherwise or when the
// bridge POST errors. Returns an error when no path succeeded.
func (e *LifecycleSubscriptionEngine) deliverSessionOnce(target, text string) error {
	if e.cfg.FindSession == nil {
		return fmt.Errorf("no session lookup configured")
	}
	fullID, port, ok := e.cfg.FindSession(target)
	if !ok {
		return fmt.Errorf("session %q not found", target)
	}
	if port > 0 {
		if err := e.cfg.PostBridge(port, fullID, text); err == nil {
			return nil
		} else if e.cfg.SendInput == nil {
			return fmt.Errorf("bridge: %v", err)
		}
		// else: bridge failed — fall through to SendInput.
	}
	if e.cfg.SendInput == nil {
		return fmt.Errorf("no delivery path for session %q (bridge port %d, SendInput not configured)", target, port)
	}
	return e.sendToSession(fullID, text)
}

// sendToSession is the engine's one place that types into a session. It always
// sends as the automated source lifecycle-sub, so the prompt rule applies.
func (e *LifecycleSubscriptionEngine) sendToSession(fullID, text string) error {
	return e.cfg.SendInput(fullID, text, sessionPushSourceTag)
}

// audit emits one record through the existing SetAuditFn path (the
// daemon's audit log writer renders it as JSON-lines + CEF — same
// pattern as file-drift's appendDriftAudit).
func (e *LifecycleSubscriptionEngine) audit(action string, details map[string]any) {
	if e.auditHook != nil {
		e.auditHook(action, details)
		return
	}
	if e.m == nil {
		return
	}
	var fn func(action string, details map[string]any)
	e.m.mu.Lock()
	fn = e.m.auditFn
	e.m.mu.Unlock()
	if fn == nil {
		return
	}
	fn(action, details)
}

// LifecycleEventDeliverable applies the two checks every subscription runs
// after the dispatcher has matched its filter: the resolved notify-event set
// (NotifyEventAllowed), then the Automation scope. LifecycleFilter.Matches
// treats AutomationID as a wildcard because an event carries no Automation
// membership, so a filter that names one is resolved here, at dispatch time,
// through the Automation store. The persisted-subscription engine and the
// MCP resource subscriptions both deliver through this one check, so a kind
// the Automaton's notify set excludes is never delivered on either path.
func (m *Manager) LifecycleEventDeliverable(f LifecycleFilter, ev LifecycleEvent) bool {
	if !m.NotifyEventAllowed(ev) {
		return false
	}
	if f.AutomationID == "" {
		return true
	}
	owner := ""
	if store := m.AutomationStore(); store != nil {
		owner = store.OwnerOf(ev.PRDID)
	}
	return owner == f.AutomationID
}
