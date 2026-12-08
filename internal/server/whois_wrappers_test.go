package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/auth"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

type whoisCreds struct {
	srv                          *Server
	admin, named, shared, absent context.Context
	noToken, peer, namelessPeer  context.Context
	sessionAndPeer, lostAndPeer  context.Context
}

func newWhoisCreds(t *testing.T) whoisCreds {
	t.Helper()
	store, err := auth.NewSessionTokenStore(filepath.Join(t.TempDir(), "session-tokens.json"))
	if err != nil {
		t.Fatalf("NewSessionTokenStore: %v", err)
	}
	session := func(tok string) context.Context {
		ctx := context.WithValue(context.Background(), sessionCapsKey, []string{"queue:read"})
		if tok == "" {
			return ctx
		}
		return context.WithValue(ctx, callerTokenKey, tok)
	}
	mint := func(owner string) context.Context {
		tok, err := store.Mint(owner, []string{"queue:read"})
		if err != nil {
			t.Fatalf("Mint: %v", err)
		}
		return session(tok)
	}
	withPeer := func(ctx context.Context, name string) context.Context {
		return context.WithValue(ctx, fedPeerKey, &multiserver.Entry{Name: name})
	}
	c := whoisCreds{
		srv:     &Server{sessionTokens: store},
		admin:   context.Background(),
		named:   mint("host-sess-1"),
		shared:  mint(auth.InstanceTokenOwnerPrefix + "x"),
		absent:  session("not-a-token"),
		noToken: session(""),
	}
	c.peer = withPeer(context.Background(), "box")
	c.namelessPeer = withPeer(context.Background(), "")
	c.sessionAndPeer = withPeer(c.named, "box")
	c.lostAndPeer = withPeer(c.absent, "box")
	return c
}

// Source: who-is-this design (piece 68), "the first move changes no recorded line and no permission".
func TestRequestCallerIsUnchanged(t *testing.T) {
	cr := newWhoisCreds(t)
	noStore := &Server{}
	rest := func(c delivery.Caller) delivery.Caller {
		if c.Surface == "" {
			c.Surface = delivery.SurfaceREST
		}
		return c
	}
	operator := delivery.Caller{Kind: delivery.CallerOperator}
	named := delivery.Caller{Kind: delivery.CallerSession, SessionID: "host-sess-1"}
	lost := delivery.Caller{Kind: delivery.CallerSessionUnknown}
	peer := delivery.Caller{Kind: delivery.CallerPeer, Peer: "box"}
	rows := []struct {
		name            string
		srv             *Server
		ctx             context.Context
		surface, caller string
		want            delivery.Caller
	}{
		{"admin", cr.srv, cr.admin, "", "", operator},
		{"surface cli", cr.srv, cr.admin, "cli", "", delivery.Caller{Kind: delivery.CallerOperator, Surface: delivery.SurfaceCLI}},
		{"surface chat", cr.srv, cr.admin, "chat", "", delivery.Caller{Kind: delivery.CallerOperator, Surface: delivery.SurfaceChat}},
		{"surface daemon is not taken", cr.srv, cr.admin, "daemon", "", operator},
		{"surface mcp is not taken", cr.srv, cr.admin, "mcp", "", operator},
		{"session", cr.srv, cr.named, "", "", named},
		{"session keeps surface", cr.srv, cr.named, "cli", "", delivery.Caller{Kind: delivery.CallerSession, SessionID: "host-sess-1", Surface: delivery.SurfaceCLI}},
		{"session beats header", cr.srv, cr.named, "", "peer:other", named},
		{"session beats peer", cr.srv, cr.sessionAndPeer, "", "", named},
		{"session shared by no one session", cr.srv, cr.shared, "", "", lost},
		{"session unknown token", cr.srv, cr.absent, "", "session:s", lost},
		{"session without token", cr.srv, cr.noToken, "", "", lost},
		{"session without store", noStore, cr.named, "", "", lost},
		{"unknown session beats peer", cr.srv, cr.lostAndPeer, "", "", lost},
		{"peer", cr.srv, cr.peer, "", "", peer},
		{"peer beats header", cr.srv, cr.peer, "", "session:s", peer},
		{"peer without a name", cr.srv, cr.namelessPeer, "", "", delivery.Caller{Kind: delivery.CallerPeer}},
		{"header session", cr.srv, cr.admin, "chat", "session:s1", delivery.Caller{Kind: delivery.CallerSessionUnknown, ClaimedSession: "s1", Surface: delivery.SurfaceChat}},
		{"header peer", cr.srv, cr.admin, "", "peer:far", delivery.Caller{Kind: delivery.CallerPeer, Peer: "far"}},
		{"header session unknown", cr.srv, cr.admin, "", "session:unknown", lost},
		{"header peer unknown", cr.srv, cr.admin, "", "peer:unknown", delivery.Caller{Kind: delivery.CallerPeer}},
		{"header session malformed", cr.srv, cr.admin, "", "session:a b", lost},
		{"header peer malformed", cr.srv, cr.admin, "", "peer:", delivery.Caller{Kind: delivery.CallerPeer}},
		{"header other prefix", cr.srv, cr.admin, "", "operator:x", operator},
		{"header without colon", cr.srv, cr.admin, "", "session", operator},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/requests", nil).WithContext(r.ctx)
			if r.surface != "" {
				req.Header.Set(federation.HeaderRequestSurface, r.surface)
			}
			if r.caller != "" {
				req.Header.Set(federation.HeaderDeliveryCaller, r.caller)
			}
			if got, want := r.srv.requestCaller(req), rest(r.want); got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

// Source: who-is-this design (piece 68), "the first move changes no audit line".
func TestConfigWriteAndAuditNamesAreUnchanged(t *testing.T) {
	cr := newWhoisCreds(t)
	noStore := &Server{}
	rows := []struct {
		name        string
		srv         *Server
		ctx         context.Context
		configName  string
		configWrite bool
		actor       string
	}{
		{"admin", cr.srv, cr.admin, "", false, "operator"},
		{"session", cr.srv, cr.named, "session:host-sess-1", true, "session:host-sess-1"},
		{"session owner id starts instance:", cr.srv, cr.shared, "session:instance:x", true, "session:instance:x"},
		{"session unknown token", cr.srv, cr.absent, "", false, "operator"},
		{"session without token", cr.srv, cr.noToken, "", false, "operator"},
		{"session without store", noStore, cr.named, "", false, "operator"},
		{"session beats peer", cr.srv, cr.sessionAndPeer, "session:host-sess-1", true, "session:host-sess-1"},
		{"unknown session beats peer", cr.srv, cr.lostAndPeer, "", false, "operator"},
		{"peer", cr.srv, cr.peer, "peer:box", true, "peer:box"},
		{"peer without a name", cr.srv, cr.namelessPeer, "peer:", true, "peer:"},
		{"admin without store", noStore, cr.admin, "", false, "operator"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			name, ok := r.srv.configWriteCallerFrom(r.ctx)
			if name != r.configName || ok != r.configWrite {
				t.Errorf("configWriteCallerFrom = (%q, %v), want (%q, %v)", name, ok, r.configName, r.configWrite)
			}
			if got := r.srv.auditActor(r.ctx); got != r.actor {
				t.Errorf("auditActor = %q, want %q", got, r.actor)
			}
		})
	}
}
