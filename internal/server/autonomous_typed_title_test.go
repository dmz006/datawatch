package server

// POST /api/autonomous/prds keeps a title the operator typed: the reply and the
// saved record both carry it, trimmed of surrounding space, on both the plain
// and the child (parent_prd_id) create paths. A blank title means no title.
// Real manager over a temp store; no daemon, no network.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

func newTypedTitleServer(t *testing.T) (*Server, *autonomous.Manager) {
	t.Helper()
	mgr, err := autonomous.NewManager(t.TempDir(), autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("autonomous.NewManager: %v", err)
	}
	return &Server{autonomousMgr: newTestAPI(mgr)}, mgr
}

func postPRD(t *testing.T, s *Server, body string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/autonomous/prds", strings.NewReader(body))
	s.handleAutonomousPRDs(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	return got
}

func TestCreatePRDKeepsTypedTitle(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"plain create keeps title", `{"spec":"do it","project_dir":"DIR","title":"Typed name"}`, "Typed name"},
		{"surrounding space trimmed", `{"spec":"do it","project_dir":"DIR","title":"  Typed name  "}`, "Typed name"},
		{"blank title means no title", `{"spec":"do it","project_dir":"DIR","title":"   "}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, mgr := newTypedTitleServer(t)
			body := strings.ReplaceAll(tc.body, "DIR", t.TempDir())
			got := postPRD(t, s, body)
			id, _ := got["id"].(string)
			if id == "" {
				t.Fatalf("reply has no id: %v", got)
			}
			if title, _ := got["title"].(string); title != tc.want {
				t.Errorf("reply title = %q, want %q", title, tc.want)
			}
			prd, ok := mgr.Store().GetPRD(id)
			if !ok {
				t.Fatalf("saved PRD %s not found", id)
			}
			if prd.Title != tc.want {
				t.Errorf("saved title = %q, want %q", prd.Title, tc.want)
			}
		})
	}
}

func TestCreateChildPRDKeepsTypedTitle(t *testing.T) {
	s, mgr := newTypedTitleServer(t)
	parent, err := mgr.CreatePRD("parent spec", t.TempDir(), "", "", autonomous.EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD parent: %v", err)
	}
	body := `{"spec":"child spec","parent_prd_id":"` + parent.ID + `","title":"  Child name "}`
	got := postPRD(t, s, body)
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("reply has no id: %v", got)
	}
	if title, _ := got["title"].(string); title != "Child name" {
		t.Errorf("reply title = %q, want %q", title, "Child name")
	}
	prd, ok := mgr.Store().GetPRD(id)
	if !ok {
		t.Fatalf("saved child PRD %s not found", id)
	}
	if prd.Title != "Child name" {
		t.Errorf("saved child title = %q, want %q", prd.Title, "Child name")
	}
	if prd.ParentPRDID != parent.ID {
		t.Errorf("parent link = %q, want %q", prd.ParentPRDID, parent.ID)
	}
}
