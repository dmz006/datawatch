// A one-time webhook or peer call is recorded before and after it is made, so a
// restart never repeats a call whose outcome is unknown: the subscription pauses.

package autonomous

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

const (
	sendSent        = "sent"
	sendPaused      = "paused"
	sendInterrupted = "interrupted"
	sentPausedTitle = "Subscription paused: send outcome unknown"
)

// OneTimeSend is the record of the one call of a one-time webhook or peer
// subscription. State is sending, sent or paused.
type OneTimeSend struct {
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"`
	EventID string    `json:"event_id,omitempty"`
	At      time.Time `json:"at"`
}

func isOneTimeSaved(sub Subscription) bool {
	if !sub.OneShot {
		return false
	}
	switch sub.Sink.Type {
	case SinkSession, SinkWebhook, SinkPeer, SinkMCPQueue:
		return true
	}
	return false
}

// sendOneTime makes the one call of a one-time subscription with the record
// before and after it; a failed call leaves the subscription armed.
func (e *LifecycleSubscriptionEngine) sendOneTime(ctx context.Context, sub Subscription, ev LifecycleEvent, send func() error) {
	if cur, ok := e.store.Get(sub.ID); !ok || cur.Send != nil {
		return
	}
	saved, err := e.setSend(sub.ID, &OneTimeSend{State: DecisionSending, EventID: ev.ID, At: e.nowFn().UTC()})
	if err != nil {
		log.Printf("[autonomous] lifecycle sub %s: not sent, the send record could not be saved: %v", sub.ID, err)
		return
	}
	if !saved {
		return
	}
	if err := send(); err != nil {
		log.Printf("[autonomous] lifecycle sub %s: %s: %v", sub.ID, sub.Sink.Type, err)
		if ctx.Err() == nil {
			if _, err := e.setSend(sub.ID, nil); err != nil {
				log.Printf("[autonomous] lifecycle sub %s: the send result could not be saved: %v", sub.ID, err)
			}
		}
		return
	}
	if _, err := e.setSend(sub.ID, &OneTimeSend{State: sendSent, EventID: ev.ID, At: e.nowFn().UTC()}); err != nil {
		log.Printf("[autonomous] lifecycle sub %s: the sent record could not be saved: %v", sub.ID, err)
	}
	if derr := e.store.Delete(sub.ID); derr != nil {
		log.Printf("[autonomous] lifecycle sub %s: one-shot removal: %v", sub.ID, derr)
	}
}

func (e *LifecycleSubscriptionEngine) setSend(id string, rec *OneTimeSend) (bool, error) {
	return e.store.setSend(id, func(Subscription) (*OneTimeSend, bool) { return rec, true })
}

// resumeSend reads the record an earlier daemon run left on sub.
func (e *LifecycleSubscriptionEngine) resumeSend(sub Subscription) {
	switch sub.Send.State {
	case sendSent:
		if err := e.store.Delete(sub.ID); err != nil {
			log.Printf("[autonomous] lifecycle sub %s: one-shot removal: %v", sub.ID, err)
		}
	case DecisionSending:
		e.pauseSend(sub)
	}
}

// pauseSend ends a call that may or may not have been made. The notice is saved
// before the state is, as reviewOneShot does.
func (e *LifecycleSubscriptionEngine) pauseSend(sub Subscription) {
	notice := e.prepareOneShotNotice(alerts.ExternalNotice(alerts.LevelError, sentPausedTitle, fmt.Sprintf(
		"subscription=%s sink=%s reason=%s. datawatch stopped while it was making this one-time call and cannot tell that it arrived, so it does not make it again. Check the receiver; delete the subscription when done.", sub.ID, sub.Sink.Type, sendInterrupted)))
	ok, err := e.store.setSend(sub.ID, func(cur Subscription) (*OneTimeSend, bool) {
		if cur.Send == nil || cur.Send.State != DecisionSending {
			return nil, false
		}
		next := *cur.Send
		next.State, next.Reason = sendPaused, sendInterrupted
		return &next, true
	})
	if err != nil {
		log.Printf("[autonomous] lifecycle sub %s: paused state could not be saved: %v", sub.ID, err)
	} else if !ok {
		notice(false)
		return
	}
	log.Printf("[autonomous] lifecycle sub %s: one-time %s call may have been made; paused, it will not be made again", sub.ID, sub.Sink.Type)
	notice(true)
}
