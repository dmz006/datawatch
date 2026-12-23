package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

func ownerPeerServer(t *testing.T) (*Server, *autonomous.Manager, string) {
	t.Helper()
	dir := t.TempDir()
	mgr, err := autonomous.NewManager(dir, autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return &Server{cfg: config.DefaultConfig(), autonomousMgr: newTestAPI(mgr)}, mgr, dir
}

func ownerPeerCtx(name string) context.Context {
	return context.WithValue(context.Background(), fedPeerKey,
		&multiserver.Entry{Name: name, Federated: true, Capabilities: []string{federation.CapAutonomousWrite, federation.CapAutonomousRead}})
}

func ownerPeerPost(s *Server, ctx context.Context, body map[string]any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/autonomous/prds", strings.NewReader(string(b))).WithContext(ctx)
	rr := httptest.NewRecorder()
	s.handleAutonomousPRDs(rr, req)
	return rr
}

type ownerPeerReply struct {
	ID        string `json:"id"`
	OwnerPeer string `json:"owner_peer"`
}

func ownerPeerDecode(t *testing.T, rr *httptest.ResponseRecorder) ownerPeerReply {
	t.Helper()
	if rr.Code >= 300 {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var out ownerPeerReply
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("bad reply (%v): %s", err, rr.Body.String())
	}
	return out
}

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": the daemon records the authenticated peer name in `owner_peer`, never a name from the request body; the operator token and a session credential leave it empty.
func TestCreateAutomatonOwnerPeerByCaller(t *testing.T) {
	session := context.WithValue(context.Background(), sessionCapsKey, []string{federation.CapAutonomousWrite})
	cases := []struct {
		name  string
		ctx   context.Context
		extra map[string]any
		want  string
	}{
		{"peer", ownerPeerCtx("nas-peer"), nil, "nas-peer"},
		{"peer naming another peer", ownerPeerCtx("nas-peer"), map[string]any{"owner_peer": "other-peer", "peer": "other-peer"}, "nas-peer"},
		{"peer with every create option", ownerPeerCtx("nas-peer"), map[string]any{"title": "Named", "type": "research", "guided_mode": true}, "nas-peer"},
		{"operator token", context.Background(), map[string]any{"owner_peer": "other-peer"}, ""},
		{"session credential", session, map[string]any{"owner_peer": "other-peer"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, mgr, _ := ownerPeerServer(t)
			body := map[string]any{"spec": "add a page", "project_dir": t.TempDir()}
			for k, v := range tc.extra {
				body[k] = v
			}
			got := ownerPeerDecode(t, ownerPeerPost(s, tc.ctx, body))
			if got.OwnerPeer != tc.want {
				t.Fatalf("reply owner_peer = %q, want %q", got.OwnerPeer, tc.want)
			}
			stored, ok := mgr.Store().GetPRD(got.ID)
			if !ok || stored.OwnerPeer != tc.want {
				t.Fatalf("stored owner_peer wrong: found=%v %+v", ok, stored)
			}
		})
	}
}

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": the daemon records the authenticated peer name in `owner_peer` when a federation peer creates an Automaton.
func TestCreateChildAutomatonOwnerPeerFollowsCaller(t *testing.T) {
	cases := []struct {
		name                string
		parentCtx, kidCtx   context.Context
		wantParent, wantKid string
	}{
		{"peer child of operator parent", context.Background(), ownerPeerCtx("nas-peer"), "", "nas-peer"},
		{"operator child of peer parent", ownerPeerCtx("nas-peer"), context.Background(), "nas-peer", ""},
		{"child of another peer", ownerPeerCtx("nas-peer"), ownerPeerCtx("lab-peer"), "nas-peer", "lab-peer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, mgr, _ := ownerPeerServer(t)
			parent := ownerPeerDecode(t, ownerPeerPost(s, tc.parentCtx, map[string]any{"spec": "parent work", "project_dir": t.TempDir()}))
			kid := ownerPeerDecode(t, ownerPeerPost(s, tc.kidCtx, map[string]any{"spec": "child work", "parent_prd_id": parent.ID}))
			p, _ := mgr.Store().GetPRD(parent.ID)
			k, _ := mgr.Store().GetPRD(kid.ID)
			if p.OwnerPeer != tc.wantParent || k.OwnerPeer != tc.wantKid || k.ParentPRDID != parent.ID {
				t.Fatalf("parent=%q child=%q link=%q", p.OwnerPeer, k.OwnerPeer, k.ParentPRDID)
			}
		})
	}
}

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": `GET /api/autonomous/prds/{id}` returns the field.
func TestReadAutomatonReturnsOwnerPeer(t *testing.T) {
	s, _, _ := ownerPeerServer(t)
	made := ownerPeerDecode(t, ownerPeerPost(s, ownerPeerCtx("nas-peer"), map[string]any{"spec": "add a page", "project_dir": t.TempDir()}))
	rr := httptest.NewRecorder()
	s.handleAutonomousPRDs(rr, httptest.NewRequest(http.MethodGet, "/api/autonomous/prds/"+made.ID, nil))
	if got := ownerPeerDecode(t, rr); got.OwnerPeer != "nas-peer" {
		t.Fatalf("read owner_peer = %q: %s", got.OwnerPeer, rr.Body.String())
	}
}

type ownerPeerFailAPI struct{ *autonomous.API }

func (ownerPeerFailAPI) SetPRDOwnerPeer(string, string) error { return errors.New("disk full") }

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": if the owner cannot be recorded, the create is refused and no Automaton is left.
func TestCreateAutomatonOwnerPeerRecordFailureRollsBack(t *testing.T) {
	s, mgr, _ := ownerPeerServer(t)
	s.autonomousMgr = ownerPeerFailAPI{newTestAPI(mgr)}
	rr := ownerPeerPost(s, ownerPeerCtx("nas-peer"), map[string]any{"spec": "add a page", "project_dir": t.TempDir()})
	if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "disk full") {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if left := mgr.Store().ListPRDs(); len(left) != 0 {
		t.Fatalf("Automaton left behind: %+v", left[0])
	}
}
