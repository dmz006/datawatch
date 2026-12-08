package mcp

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/auth"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

// Source: who-is-this design (piece 68), "the first move changes no recorded line and no permission".
func TestToolCallerIsUnchanged(t *testing.T) {
	bg := context.Background()
	principal := func(ctx context.Context, p string) context.Context { return federation.ContextWithPrincipal(ctx, p) }
	withID := func(ctx context.Context, id string) context.Context { return federation.WithCallerSessionID(ctx, id) }
	withPeer := func(ctx context.Context, name string) context.Context {
		return context.WithValue(ctx, mcpFedPeerKey, &multiserver.Entry{Name: name})
	}
	shared := auth.InstanceTokenOwnerPrefix + "x"
	operator := delivery.Caller{Kind: delivery.CallerOperator}
	lost := delivery.Caller{Kind: delivery.CallerSessionUnknown}
	named := delivery.Caller{Kind: delivery.CallerSession, SessionID: "s1"}
	peer := delivery.Caller{Kind: delivery.CallerPeer, Peer: "box"}
	rows := []struct {
		name string
		ctx  context.Context
		own  string
		want delivery.Caller
	}{
		{"none", bg, "", operator},
		{"admin principal", principal(bg, "admin"), "", operator},
		{"session id", withID(bg, "s1"), "", named},
		{"session id beats peer and own setting", withID(withPeer(principal(bg, "peer:far"), "box"), "s1"), "mine", named},
		{"shared id", withID(bg, shared), "", lost},
		{"shared id beats peer", withID(withPeer(bg, "box"), shared), "mine", lost},
		{"session-scoped principal", principal(bg, "session-scoped"), "mine", lost},
		{"session-scoped principal beats peer", withPeer(principal(bg, "session-scoped"), "box"), "", lost},
		{"peer", withPeer(bg, "box"), "mine", peer},
		{"peer beats peer principal", withPeer(principal(bg, "peer:far"), "box"), "", peer},
		{"peer without a name", withPeer(bg, ""), "mine", delivery.Caller{Kind: delivery.CallerPeer}},
		{"peer principal", principal(bg, "peer:far"), "mine", delivery.Caller{Kind: delivery.CallerPeer, Peer: "far"}},
		{"any other principal", principal(bg, "something"), "mine", lost},
		{"own setting", bg, "mine", delivery.Caller{Kind: delivery.CallerSessionUnknown, ClaimedSession: "mine"}},
		{"own setting with admin principal", principal(bg, "admin"), "mine", delivery.Caller{Kind: delivery.CallerSessionUnknown, ClaimedSession: "mine"}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			want := r.want
			want.Surface = delivery.SurfaceMCP
			if got := (&Server{callerSessionID: r.own}).requestCaller(r.ctx); got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}
