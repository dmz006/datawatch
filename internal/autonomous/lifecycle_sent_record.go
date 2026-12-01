// One-time webhook and peer subscriptions send outside datawatch, so the call
// is recorded on the subscription before it is made and again after it worked:
//
//   - sending is saved before the call; the saved accepted event is cleared in
//     the same write.
//   - sent is saved after the call worked, then the subscription is deleted.
//   - After a restart a record of sending means the outcome is unknown: the call
//     is not made again. The subscription is paused, with the reason on it and
//     an alert, until it is deleted.
//   - A record of sent is never acted on again; the subscription is deleted.
//   - No record means nothing was sent: the saved accepted event is sent once.
//
// An mcp_queue subscription appends to a queue held in memory, which a restart
// empties, so it needs only the saved accepted event.

package autonomous

import (
	"context"
	"fmt"
	"log"
	"time"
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
// before and after it. A call that failed leaves the subscription armed, as a
// failed one-time call always has.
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
	notice := e.prepareOneShotNotice("error", sentPausedTitle, fmt.Sprintf(
		"subscription=%s sink=%s reason=%s. datawatch stopped while it was making this one-time call and cannot tell that it arrived, so it does not make it again. Check the receiver; delete the subscription when done.", sub.ID, sub.Sink.Type, sendInterrupted))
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
