// A one-time subscription that accepted an event before a restart sends it once;
// a call recorded as sending is never repeated, the subscription pauses instead.

package autonomous

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

type countingReceiver struct {
	srv     *httptest.Server
	calls   atomic.Int32
	block   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func newCountingReceiver(t *testing.T) *countingReceiver {
	t.Helper()
	c := &countingReceiver{entered: make(chan struct{}, 8), release: make(chan struct{})}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.calls.Add(1)
		if c.block.Load() {
			c.entered <- struct{}{}
			<-c.release
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(c.srv.Close)
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(c.release) }) })
	return c
}

type sentRig struct {
	m       *Manager
	store   *SubscriptionStore
	e       *LifecycleSubscriptionEngine
	recv    *countingReceiver
	queue   *PendingEventQueue
	hold    atomic.Bool
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	alerts  []string
}

func newSentRig(t *testing.T) *sentRig {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { m.lifecycleBus().Close() })
	if err := m.Store().SavePRD(&PRD{ID: "prd-1", NotifyEvents: []string{KindTaskSessionStarted}}); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	store, err := NewSubscriptionStore(t.TempDir()+"/subs.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	store.SetSinkValidator(func(Subscription) error { return nil })
	r := &sentRig{m: m, store: store, recv: newCountingReceiver(t), entered: make(chan struct{}, 1), release: make(chan struct{})}
	m.SetAlertSink(func(n alerts.Notice) string {
		title, body := n.Text()
		level := string(n.Level())
		r.mu.Lock()
		defer r.mu.Unlock()
		r.alerts = append(r.alerts, level+"|"+title+"|"+body)
		return "a"
	})
	r.e = r.engine(t)
	return r
}

func (r *sentRig) engine(t *testing.T) *LifecycleSubscriptionEngine {
	t.Helper()
	r.queue = NewPendingEventQueue(0)
	web := NewWebhookSink(WebhookSinkConfig{
		Settings: func() WebhookSettings {
			return WebhookSettings{Enabled: true, AllowHosts: []string{"127.0.0.1"}, MaxAttempts: 1, Timeout: 5 * time.Second}
		},
		ResolveSecret: func(string) (string, error) { return webhookTestSecret, nil },
		Sleep:         func(time.Duration) {},
	})
	fwd := NewPeerForwarder(PeerForwarderConfig{
		LookupPeer: func(string) (PeerRef, bool) { return fwdPeerRef(r.recv.srv.URL), true },
		LocalHost:  func() string { return fwdLocal },
		Settings: func() ForwardSettings {
			s := DefaultForwardSettings()
			s.Enabled = true
			s.MaxAttempts = 1
			return s
		},
		NewClient: func(bool, string, time.Duration) *http.Client { return &http.Client{Timeout: 5 * time.Second} },
		Sleep:     func(time.Duration) {},
	})
	e := NewLifecycleSubscriptionEngine(r.m, r.store, SessionPushConfig{Webhook: web, Forwarder: fwd, PendingQueue: r.queue})
	e.nowFn = func() time.Time {
		if r.hold.Load() {
			select {
			case r.entered <- struct{}{}:
			default:
			}
			<-r.release
			return time.Now().Add(72 * time.Hour)
		}
		return time.Now()
	}
	if err := e.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(e.Close)
	return e
}

func (r *sentRig) alertsText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.alerts, "\n")
}

func (r *sentRig) add(t *testing.T, sink SubscriptionSink) Subscription {
	t.Helper()
	expires := time.Now().Add(24 * time.Hour)
	sub, err := r.store.Add(Subscription{
		Filter:    LifecycleFilter{Kinds: []string{KindTaskSessionStarted}},
		Sink:      sink,
		OneShot:   true,
		ExpiresAt: &expires,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return sub
}

func (r *sentRig) restart(t *testing.T) {
	t.Helper()
	next := restartedStore(t, r.store)
	r.e.Close()
	r.store = next
	r.e = r.engine(t)
}

func (r *sentRig) sendState(t *testing.T, id string) (state, reason string, ok bool) {
	t.Helper()
	sub, found := r.store.Get(id)
	if !found {
		return "", "", false
	}
	b, err := json.Marshal(sub)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Send struct {
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"send"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Send.State, out.Send.Reason, true
}

func (r *sentRig) waitGone(t *testing.T, id string) {
	t.Helper()
	waitFor(t, "one-time subscription used up", func() bool {
		_, ok := r.store.Get(id)
		return !ok
	})
}

func (r *sentRig) acceptThenRestart(t *testing.T) {
	t.Helper()
	r.hold.Store(true)
	r.m.emit(startedEvent())
	select {
	case <-r.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the event never reached its handler")
	}
	r.e.Close()
	r.store = restartedStore(t, r.store)
	r.hold.Store(false)
	close(r.release)
	r.e = r.engine(t)
}

func TestAnAcceptedEventIsSentOnceAfterARestart(t *testing.T) {
	cases := []struct {
		name string
		sink func(r *sentRig) SubscriptionSink
		sent func(r *sentRig) int
	}{
		{"webhook", func(r *sentRig) SubscriptionSink {
			return SubscriptionSink{Type: SinkWebhook, Target: r.recv.srv.URL + "/hook", SecretRef: webhookTestRef}
		}, func(r *sentRig) int { return int(r.recv.calls.Load()) }},
		{"peer", func(r *sentRig) SubscriptionSink {
			return SubscriptionSink{Type: SinkPeer, Target: fwdPeerName}
		}, func(r *sentRig) int { return int(r.recv.calls.Load()) }},
		{"mcp_queue", func(r *sentRig) SubscriptionSink {
			return SubscriptionSink{Type: SinkMCPQueue, Target: "inbox"}
		}, func(r *sentRig) int {
			events, _, _ := r.queue.Pending("inbox", 0, 100)
			return len(events)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newSentRig(t)
			sub := r.add(t, tc.sink(r))
			r.acceptThenRestart(t)
			r.waitGone(t, sub.ID)
			settle()
			if n := tc.sent(r); n != 1 {
				t.Fatalf("sent %d times after the restart, want once", n)
			}
			r.restart(t)
			settle()
			if n := tc.sent(r); n > 1 {
				t.Fatalf("sent %d times after a second restart, want no more", n)
			}
		})
	}
}

func TestACallThatMayHaveBeenSentIsNotSentAgainAfterARestart(t *testing.T) {
	cases := []struct {
		name string
		sink func(r *sentRig) SubscriptionSink
	}{
		{"webhook", func(r *sentRig) SubscriptionSink {
			return SubscriptionSink{Type: SinkWebhook, Target: r.recv.srv.URL + "/hook", SecretRef: webhookTestRef}
		}},
		{"peer", func(r *sentRig) SubscriptionSink {
			return SubscriptionSink{Type: SinkPeer, Target: fwdPeerName}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newSentRig(t)
			sub := r.add(t, tc.sink(r))
			r.recv.block.Store(true)
			r.m.emit(startedEvent())
			select {
			case <-r.recv.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("the receiver was never called")
			}
			r.restart(t)
			waitFor(t, "the subscription paused", func() bool {
				s, _, ok := r.sendState(t, sub.ID)
				return ok && s == "paused"
			})
			_, reason, _ := r.sendState(t, sub.ID)
			if reason == "" || !strings.Contains(r.alertsText(), sub.ID) {
				t.Fatalf("reason=%q alerts=%q, want a reason on the subscription and an alert naming it", reason, r.alertsText())
			}
			r.restart(t)
			settle()
			if n := r.recv.calls.Load(); n != 1 {
				t.Fatalf("receiver called %d times, want the one call made before the restart", n)
			}
			if s, _, ok := r.sendState(t, sub.ID); !ok || s != "paused" {
				t.Fatalf("state=%q ok=%v after a second restart, want still paused", s, ok)
			}
		})
	}
}

func TestACallRecordedAsSentIsNeverSentAgain(t *testing.T) {
	r := newSentRig(t)
	sub := r.add(t, SubscriptionSink{Type: SinkWebhook, Target: r.recv.srv.URL + "/hook", SecretRef: webhookTestRef})
	r.e.Close()
	b, err := os.ReadFile(r.store.path)
	if err != nil {
		t.Fatal(err)
	}
	var subs []map[string]any
	if err := json.Unmarshal(b, &subs); err != nil {
		t.Fatal(err)
	}
	subs[0]["send"] = map[string]any{"state": "sent"}
	subs[0]["queued_event"] = startedEvent()
	b, err = json.Marshal(subs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.store.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewSubscriptionStore(r.store.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	store.SetSinkValidator(func(Subscription) error { return nil })
	r.store = store
	r.e = r.engine(t)
	r.waitGone(t, sub.ID)
	settle()
	if n := r.recv.calls.Load(); n != 0 {
		t.Fatalf("receiver called %d times, want none for a call already recorded as sent", n)
	}
}
