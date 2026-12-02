// A one-time event the daemon accepted but had not handled yet when it
// stopped is handled once after the restart, and never typed twice.

package autonomous

import (
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func restartedStore(t *testing.T, from *SubscriptionStore) *SubscriptionStore {
	t.Helper()
	b, err := os.ReadFile(from.path)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/subs.json"
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := NewSubscriptionStore(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestAQueuedEventIsHandledOnceAfterARestart(t *testing.T) {
	r := newOneShotRig(t)
	r.e.Close()

	var hold atomic.Bool
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	r.nowFn = func() time.Time {
		if !hold.Load() {
			return time.Now()
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return time.Now().Add(72 * time.Hour)
	}
	r.e = r.engine(t)

	expires := time.Now().Add(24 * time.Hour)
	sub, err := r.store.Add(Subscription{
		Filter:    LifecycleFilter{Kinds: []string{KindTaskSessionStarted}},
		Sink:      SubscriptionSink{Type: SinkSession, Target: "ops"},
		Action:    &SubscriptionAction{Type: SinkActionSendInput, Text: oneShotText},
		OneShot:   true,
		ExpiresAt: &expires,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	hold.Store(true)
	r.fire()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the event never reached its handler")
	}

	r.e.Close()
	r.store = restartedStore(t, r.store)
	hold.Store(false)
	close(release)
	r.nowFn = nil
	r.e = r.engine(t)

	r.waitGone(t, sub.ID)
	settle()
	if v := r.view(); len(v.typed) != 1 {
		t.Fatalf("typed=%q, want the accepted event typed once after the restart", v.typed)
	}

	r.e.Close()
	r.store = restartedStore(t, r.store)
	r.e = r.engine(t)
	settle()
	if v := r.view(); len(v.typed) != 1 {
		t.Fatalf("typed=%q after a second restart, want still once", v.typed)
	}
}
