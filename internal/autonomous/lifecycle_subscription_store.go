// BL427 — Persisted subscription store (Phase 3). Modelled on
// internal/session/discussion_subs.go (mutex, atomic temp-file+rename
// write, idempotent load of a missing file), with the file encrypted
// via internal/secfile exactly like
// internal/server/channel_routing.go. The design:
// docs/plans/2026-10-13-prd-lifecycle-events.md.

package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

// SubscriptionStore persists lifecycle event subscriptions in a JSON
// file under the data dir, encrypted with the daemon's secfile key
// (nil key falls back to a plaintext file — matches secfile's
// semantics).
type SubscriptionStore struct {
	mu            sync.RWMutex
	path          string
	encKey        []byte
	subs          map[string]Subscription
	changed       func() // resync hook (engine re-attaches sinks after mutations)
	tester        func(id string) (TestResult, error)
	sinkValidator func(Subscription) error
	// deliverySaveHook is test-only: it runs before setDelivery saves, with
	// the new message state.
	deliverySaveHook func(next *OneTimeDelivery)
}

// ErrSubscriptionNotFound is returned (wrapped) when an operation names
// a subscription id the store does not hold.
var ErrSubscriptionNotFound = errors.New("subscription not found")

// ErrTestUnavailable is returned by FireTest when no engine is attached
// to deliver the synthetic test event.
var ErrTestUnavailable = errors.New("subscription test delivery not available")

// NewSubscriptionStore loads path, or starts an empty store when the
// file does not exist (idempotent first boot). A corrupt file (failed
// decrypt or invalid JSON) is an error — silently starting empty would
// lose subscriptions and surface as "delivery randomly stopped".
func NewSubscriptionStore(path string, encKey []byte) (*SubscriptionStore, error) {
	s := &SubscriptionStore{path: path, encKey: encKey, subs: make(map[string]Subscription)}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// OnChanged registers a callback fired (outside the store lock) after
// every successful mutation, so an engine can resync its sinks. Replace
// it with nil to detach.
func (s *SubscriptionStore) OnChanged(fn func()) {
	s.mu.Lock()
	s.changed = fn
	s.mu.Unlock()
}

func (s *SubscriptionStore) load() error {
	data, err := secfile.ReadFile(s.path, s.encKey)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // empty store is valid
		}
		return fmt.Errorf("read lifecycle subscription store: %w", err)
	}
	if len(data) == 0 {
		return nil
	}
	var subs []Subscription
	if err := json.Unmarshal(data, &subs); err != nil {
		return fmt.Errorf("lifecycle subscription store %s is corrupt (undecryptable or invalid JSON): %w", s.path, err)
	}
	for _, sub := range subs {
		if sub.ID == "" {
			continue // never trust a record without an identity
		}
		s.subs[sub.ID] = sub
	}
	return nil
}

// saveLocked persists the current set. The caller holds s.mu.
func (s *SubscriptionStore) saveLocked() error {
	subs := make([]Subscription, 0, len(s.subs))
	for _, sub := range s.subs {
		subs = append(subs, sub)
	}
	sort.Slice(subs, func(i, j int) bool {
		if subs[i].CreatedAt.Equal(subs[j].CreatedAt) {
			return subs[i].ID < subs[j].ID
		}
		return subs[i].CreatedAt.Before(subs[j].CreatedAt)
	})
	data, err := json.MarshalIndent(subs, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal lifecycle subscription store: %w", err)
	}
	return secfile.WriteFile(s.path, data, 0o600, s.encKey)
}

// mutate runs f under the write lock; on nil error it persists and
// fires the changed callback (outside the lock, so a callback may call
// back into the store without deadlocking).
func (s *SubscriptionStore) mutate(f func(now time.Time) error) error {
	var (
		mutErr   error
		callback func()
	)
	s.mu.Lock()
	mutErr = f(time.Now())
	if mutErr == nil {
		mutErr = s.saveLocked()
		if mutErr == nil {
			callback = s.changed
		}
	}
	s.mu.Unlock()
	if callback != nil {
		callback()
	}
	return mutErr
}

// SetSinkValidator installs a check that Add and Update run after
// ValidateSubscription, for rules that depend on live configuration (the
// webhook settings). A nil fn removes it. The check runs under the store
// lock, so it must not call back into the store. Without a validator the
// store refuses webhook subscriptions, because their allow-list check cannot
// run.
func (s *SubscriptionStore) SetSinkValidator(fn func(Subscription) error) {
	s.mu.Lock()
	s.sinkValidator = fn
	s.mu.Unlock()
}

// validateLocked runs the pure subscription checks and then the installed
// sink validator. The caller holds s.mu.
func (s *SubscriptionStore) validateLocked(sub Subscription, now time.Time) error {
	if err := ValidateSubscription(sub, now); err != nil {
		return err
	}
	if s.sinkValidator == nil {
		if sub.Sink.Type == SinkWebhook {
			return fmt.Errorf("webhook subscriptions need the live webhook settings check, which this store does not have")
		}
		return nil
	}
	return s.sinkValidator(sub)
}

// Add validates sub, assigns an ID (and CreatedAt if unset), persists
// it and returns the stored record.
func (s *SubscriptionStore) Add(sub Subscription) (Subscription, error) {
	var out Subscription
	err := s.mutate(func(now time.Time) error {
		if sub.ID == "" {
			sub.ID = newSubscriptionID()
		}
		if _, exists := s.subs[sub.ID]; exists {
			return fmt.Errorf("subscription ID %s already exists", sub.ID)
		}
		sub.Delivery = nil // a caller never supplies a message to type
		sub.Queued = nil
		sub.Send = nil
		if sub.CreatedAt.IsZero() {
			sub.CreatedAt = now
		}
		if err := s.validateLocked(sub, now); err != nil {
			return err
		}
		s.subs[sub.ID] = sub
		out = sub
		return nil
	})
	return out, err
}

// Update replaces the mutable fields of an existing subscription (Filter,
// Sink, Action, Coalesce, OneShot, ExpiresAt; Owner only when sub.Owner
// is non-empty). ID and CreatedAt are kept. The result is validated
// before anything is stored, so a failed update leaves the record
// untouched. An unknown id is an ErrSubscriptionNotFound error.
func (s *SubscriptionStore) Update(id string, sub Subscription) (Subscription, error) {
	var out Subscription
	err := s.mutate(func(now time.Time) error {
		cur, ok := s.subs[id]
		if !ok {
			return fmt.Errorf("subscription %s: %w", id, ErrSubscriptionNotFound)
		}
		next := cur
		next.Filter = sub.Filter
		next.Sink = sub.Sink
		next.Action = sub.Action
		next.Coalesce = sub.Coalesce
		next.OneShot = sub.OneShot
		next.ExpiresAt = sub.ExpiresAt
		next.Queued = nil
		next.Send = nil
		if sub.Owner != "" {
			next.Owner = sub.Owner
		}
		if err := s.validateLocked(next, now); err != nil {
			return err
		}
		s.subs[id] = next
		out = next
		return nil
	})
	return out, err
}

// setDelivery saves a new one-time message state for the subscription: f
// returns it (nil clears it) and whether to change anything. When the save
// fails the old state is kept and the error returned. It is not a change to
// the subscription itself, so the changed callback does not fire. The record
// is replaced, not changed in place: listed copies share it.
func (s *SubscriptionStore) setDelivery(id string, f func(cur Subscription) (*OneTimeDelivery, bool)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.subs[id]
	if !ok {
		return false, nil
	}
	next, change := f(cur)
	if !change {
		return false, nil
	}
	prev := cur
	cur.Delivery = next
	if next != nil {
		cur.Queued = nil
	}
	s.subs[id] = cur
	if s.deliverySaveHook != nil {
		s.deliverySaveHook(next)
	}
	if err := s.saveLocked(); err != nil {
		s.subs[id] = prev
		return false, err
	}
	return true, nil
}

// setQueued saves ev as the accepted event of a one-time session subscription
// that holds neither an accepted event nor a message yet. It reports whether
// ev is now the saved one.
func (s *SubscriptionStore) setQueued(id string, ev LifecycleEvent) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.subs[id]
	if !ok || cur.Queued != nil || cur.Delivery != nil || cur.Send != nil || !isOneTimeSaved(cur) {
		return false, nil
	}
	prev := cur
	cur.Queued = &ev
	s.subs[id] = cur
	if err := s.saveLocked(); err != nil {
		s.subs[id] = prev
		return false, err
	}
	return true, nil
}

// setSend saves a new record of the one-time call: f returns it (nil clears it)
// and whether to change anything. Saving a record also clears the saved
// accepted event, in the same write. When the save fails the old record is kept
// and the error returned. It is not a change to the subscription itself.
func (s *SubscriptionStore) setSend(id string, f func(cur Subscription) (*OneTimeSend, bool)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.subs[id]
	if !ok {
		return false, nil
	}
	next, change := f(cur)
	if !change {
		return false, nil
	}
	prev := cur
	cur.Send = next
	if next != nil {
		cur.Queued = nil
	}
	s.subs[id] = cur
	if err := s.saveLocked(); err != nil {
		s.subs[id] = prev
		return false, err
	}
	return true, nil
}

// clearQueued drops the saved accepted event; it reports whether one was saved.
func (s *SubscriptionStore) clearQueued(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.subs[id]
	if !ok || cur.Queued == nil {
		return false, nil
	}
	prev := cur
	cur.Queued = nil
	s.subs[id] = cur
	if err := s.saveLocked(); err != nil {
		s.subs[id] = prev
		return false, err
	}
	return true, nil
}

// SetTestFirer registers the function FireTest delegates to (the engine's
// FireTest). Nil detaches it.
func (s *SubscriptionStore) SetTestFirer(fn func(id string) (TestResult, error)) {
	s.mu.Lock()
	s.tester = fn
	s.mu.Unlock()
}

// FireTest delivers a synthetic test event to subscription id's sink via
// the attached engine. Without an engine it returns ErrTestUnavailable.
func (s *SubscriptionStore) FireTest(id string) (TestResult, error) {
	s.mu.RLock()
	fn := s.tester
	s.mu.RUnlock()
	if fn == nil {
		return TestResult{}, ErrTestUnavailable
	}
	return fn(id)
}

// List returns copies of all subscriptions, optionally narrowed to one
// owner. An empty owner means all.
func (s *SubscriptionStore) List(owner string) []Subscription {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Subscription, 0, len(s.subs))
	for _, sub := range s.subs {
		if owner != "" && sub.Owner != owner {
			continue
		}
		out = append(out, sub)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// Get returns a copy of the subscription with id.
func (s *SubscriptionStore) Get(id string) (Subscription, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sub, ok := s.subs[id]
	return sub, ok
}

// Delete removes the subscription with id. Not-found is an error so a
// CLI/REST caller can distinguish a typo from a successful delete.
func (s *SubscriptionStore) Delete(id string) error {
	return s.mutate(func(time.Time) error {
		if _, ok := s.subs[id]; !ok {
			return fmt.Errorf("subscription %s: %w", id, ErrSubscriptionNotFound)
		}
		delete(s.subs, id)
		return nil
	})
}

// DeleteExpired removes every subscription whose ExpiresAt is at or
// before now and returns the removed IDs (for logging/audit). One that holds
// a fired one-time message is kept: expiry stops it firing, it does not
// throw the message away. It is a no-op (nil, nil) when nothing is expired.
func (s *SubscriptionStore) DeleteExpired(now time.Time) ([]string, error) {
	var (
		removed  []string
		mutErr   error
		callback func()
	)
	s.mu.Lock()
	for id, sub := range s.subs {
		if sub.ExpiresAt != nil && !sub.ExpiresAt.After(now) && sub.Delivery == nil {
			delete(s.subs, id)
			removed = append(removed, id)
		}
	}
	if len(removed) > 0 {
		mutErr = s.saveLocked()
		if mutErr == nil {
			sort.Strings(removed)
			callback = s.changed
		}
	}
	s.mu.Unlock()
	if callback != nil {
		callback()
	}
	return removed, mutErr
}

func newSubscriptionID() string { return "sub-" + newLifecycleEventID() }
