package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// docs/api/autonomous.md (Automata list, status=<list>): a status filter keeps the records with that status.
func TestAutomataListAcceptsTheHeldStatusFilter(t *testing.T) {
	s, mgr := newTypedTitleServer(t)
	held, err := mgr.CreatePRD("held spec", t.TempDir(), "", "", autonomous.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.CreatePRD("other spec", t.TempDir(), "", "", autonomous.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	held.Status = autonomous.PRDHeld
	if err := mgr.Store().SavePRD(held); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.handleAutonomousPRDs(rec, httptest.NewRequest(http.MethodGet, "/api/autonomous/prds?status=held", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=held = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var got struct {
		PRDs []struct {
			ID string `json:"id"`
		} `json:"prds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if len(got.PRDs) != 1 || got.PRDs[0].ID != held.ID {
		t.Fatalf("status=held returned %+v, want only %s (not %s)", got.PRDs, held.ID, other.ID)
	}
}
