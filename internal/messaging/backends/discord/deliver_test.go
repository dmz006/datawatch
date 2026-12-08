package discord

import (
	"testing"

	"github.com/dmz006/datawatch/internal/messaging"
)

// Source: the chat router guard: a fault while handling one backend's message must not end the daemon.
func TestPanicInTheMessageHandlerIsContained(t *testing.T) {
	var seen messaging.Message
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("the panic left deliver: %v", p)
		}
		if seen.ID != "1" {
			t.Fatalf("handler got %+v", seen)
		}
	}()
	deliver(func(m messaging.Message) {
		seen = m
		panic("boom")
	}, messaging.Message{ID: "1"})
}
