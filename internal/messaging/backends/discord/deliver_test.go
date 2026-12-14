package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/dmz006/datawatch/internal/messaging"
	"github.com/gorilla/websocket"
)

// Source: docs/operations.md, "A fault in the Telegram, Discord, Slack or Matrix router": the daemon keeps running.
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

// Source: docs/operations.md, "A fault in the Telegram, Discord, Slack or Matrix router". A local stand-in plays Discord's gateway.
func TestPanicWhileHandlingADiscordMessageDoesNotEndTheProcess(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gateway" {
			_ = json.NewEncoder(w).Encode(map[string]string{"url": "ws" + strings.TrimPrefix(srv.URL, "http")})
			return
		}
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close() //nolint:errcheck
		send := func(s string) { _ = c.WriteMessage(websocket.TextMessage, []byte(s)) }
		send(`{"op":10,"d":{"heartbeat_interval":45000}}`)
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
		send(`{"op":0,"s":1,"t":"READY","d":{"v":9,"session_id":"s","user":{"id":"bot"}}}`)
		for i, id := range []string{"1", "2"} {
			send(fmt.Sprintf(`{"op":0,"s":%d,"t":"MESSAGE_CREATE","d":{"id":%q,"channel_id":"c","content":"hi","author":{"id":"u"}}}`, i+2, id))
		}
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	old := discordgo.EndpointGateway
	discordgo.EndpointGateway = srv.URL + "/gateway"
	defer func() { discordgo.EndpointGateway = old }()

	b, err := New("not-a-real-token", "c")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- b.Subscribe(ctx, func(m messaging.Message) {
			got <- m.ID
			panic("boom")
		})
	}()
	for range 2 {
		select {
		case <-got:
		case err := <-done:
			t.Fatalf("Subscribe ended early: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("message not delivered")
		}
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Subscribe after cancel: %v", err)
	}
}
