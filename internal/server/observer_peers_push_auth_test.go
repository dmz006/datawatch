package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/observer"
	"github.com/dmz006/datawatch/internal/observerpeer"
)

const pushAuthOperatorToken = "operator-token"

type pushAuthEnv struct {
	s   *Server
	reg *observer.PeerRegistry
	log *audit.Log
	url string
}

func newPushAuthEnv(t *testing.T, serverToken string) *pushAuthEnv {
	t.Helper()
	reg, err := observer.NewPeerRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log, err := audit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	s := &Server{token: serverToken}
	s.SetPeerRegistry(reg)
	s.SetAccessLog(log)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/observer/peers", s.handleObserverPeers)
	mux.HandleFunc("/api/observer/peers/", s.handleObserverPeers)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(s.fedAuthMiddleware(mux))
	t.Cleanup(srv.Close)
	return &pushAuthEnv{s: s, reg: reg, log: log, url: srv.URL}
}

func (e *pushAuthEnv) do(t *testing.T, method, path, bearer, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func (e *pushAuthEnv) register(t *testing.T, name, shape string) string {
	t.Helper()
	tok, err := e.reg.Register(name, shape, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (e *pushAuthEnv) push(t *testing.T, name, bearer string) (int, string) {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/observer/peers/"+name+"/stats", bearer,
		`{"shape":"B","peer_name":"`+name+`","snapshot":{"v":2}}`)
}

func (e *pushAuthEnv) mustPush(t *testing.T, name, bearer string) {
	t.Helper()
	if code, body := e.push(t, name, bearer); code != http.StatusOK {
		t.Fatalf("push of %s with its own token: %d %s", name, code, body)
	}
}

// Source: internal/observerpeer/client.go wire contract "Each tick: POST .../{name}/stats, Authorization: Bearer <token>";
// release-smoke.sh section 8 (operator registers, peer pushes with only its own token); operator 2026-12-02 "fix now as a bug".
func TestObserverPeerPush_ServerTokenSet_RealClientAccepted(t *testing.T) {
	for _, shape := range []string{"A", "B"} {
		t.Run("shape "+shape, func(t *testing.T) {
			e := newPushAuthEnv(t, pushAuthOperatorToken)
			code, body := e.do(t, http.MethodPost, "/api/observer/peers", pushAuthOperatorToken,
				`{"name":"lab-peer","shape":"`+shape+`","version":"test"}`)
			if code != http.StatusOK {
				t.Fatalf("operator register: %d %s", code, body)
			}
			var registered struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal([]byte(body), &registered); err != nil || registered.Token == "" {
				t.Fatalf("register response: %v %s", err, body)
			}
			c, err := observerpeer.New(observerpeer.Config{ParentURL: e.url, Name: "lab-peer", Shape: shape})
			if err != nil {
				t.Fatal(err)
			}
			c.SetToken(registered.Token)
			if err := c.Push(context.Background(), &observer.StatsResponse{V: 2}, "test", nil); err != nil {
				t.Fatalf("push: %v", err)
			}
			if e.reg.LastPayload("lab-peer") == nil {
				t.Fatal("snapshot not recorded")
			}
			entries, err := e.log.Read(audit.QueryFilter{Actor: "observer-peer:lab-peer"})
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Action != "http_access" {
				t.Fatalf("access log for the peer principal: %+v", entries)
			}
		})
	}
}

// Source: fix-peer-push-token-install job, "Real use covered": the push is accepted "and nothing else may become
// reachable with that token". The accepted push first proves the token is good, so each 401 is the route's.
func TestObserverPeerPush_ServerTokenSet_TokenReachesNothingElse(t *testing.T) {
	e := newPushAuthEnv(t, pushAuthOperatorToken)
	tok := e.register(t, "lab-peer", "B")
	e.register(t, "other-peer", "B")
	e.mustPush(t, "lab-peer", tok)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/observer/peers/other-peer/stats"},
		{http.MethodGet, "/api/observer/peers/lab-peer/stats"},
		{http.MethodPut, "/api/observer/peers/lab-peer/stats"},
		{http.MethodDelete, "/api/observer/peers/lab-peer/stats"},
		{http.MethodPost, "/api/observer/peers/lab-peer/stats/"},
		{http.MethodPost, "/api/observer/peers/lab-peer/stats/extra"},
		{http.MethodGet, "/api/observer/peers"},
		{http.MethodPost, "/api/observer/peers"},
		{http.MethodGet, "/api/observer/peers/lab-peer"},
		{http.MethodDelete, "/api/observer/peers/lab-peer"},
		{http.MethodGet, "/api/sessions"},
		{http.MethodPost, "/api/sessions/start"},
		{http.MethodGet, "/ws"},
	} {
		if code, body := e.do(t, tc.method, tc.path, tok, `{}`); code != http.StatusUnauthorized {
			t.Errorf("%s %s with a peer token: %d %s, want 401", tc.method, tc.path, code, body)
		}
	}
	if e.reg.LastPayload("other-peer") != nil {
		t.Error("another peer's snapshot was written")
	}
}

// Source: observer_peers.go endpoint list "DELETE /api/observer/peers/{name} de-register / rotate";
// PeerRegistry.Register "re-registration rotates the token".
func TestObserverPeerPush_ServerTokenSet_WrongRotatedRemovedTokenRejected(t *testing.T) {
	e := newPushAuthEnv(t, pushAuthOperatorToken)
	old := e.register(t, "lab-peer", "B")
	e.mustPush(t, "lab-peer", old)

	rejected := func(label, bearer string) {
		t.Helper()
		if code, body := e.push(t, "lab-peer", bearer); code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s, want 401", label, code, body)
		}
	}
	rejected("wrong token", "not-the-token")
	rejected("no token", "")

	fresh := e.register(t, "lab-peer", "B")
	rejected("rotated-out token", old)
	e.mustPush(t, "lab-peer", fresh)

	if code, body := e.do(t, http.MethodDelete, "/api/observer/peers/lab-peer", pushAuthOperatorToken, ""); code != http.StatusOK {
		t.Fatalf("operator remove: %d %s", code, body)
	}
	rejected("removed peer", fresh)
}

// Source: the same job, "empty server.token behaviour unchanged": the handler alone checks the peer token.
func TestObserverPeerPush_NoServerToken_Unchanged(t *testing.T) {
	e := newPushAuthEnv(t, "")
	tok := e.register(t, "lab-peer", "B")
	e.mustPush(t, "lab-peer", tok)
	if code, body := e.push(t, "lab-peer", "not-the-token"); code != http.StatusUnauthorized || !strings.Contains(body, "invalid token") {
		t.Errorf("wrong token: %d %s, want the handler's 401", code, body)
	}
	entries, err := e.log.Read(audit.QueryFilter{Actor: "unauthenticated"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("access log entries = %d, want 2 as unauthenticated", len(entries))
	}
}
