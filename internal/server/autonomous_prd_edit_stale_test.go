package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Automaton records are saved safely: a spec edit made from an old read is refused (feature 03-F046, the finding of card B4-23); source docs/datawatch-definitions.md (no edit how-to exists).
func TestPatchAutomatonSpecWithStaleRevisionIs409(t *testing.T) {
	s, mgr := newTagTestServer(t)
	prd, err := mgr.CreatePRD("orig", "/p", "claude", "", autonomous.EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	path := "/api/autonomous/prds/" + prd.ID
	read := func() autonomous.PRD {
		rec := tagCall(t, s, http.MethodGet, path, "")
		var p autonomous.PRD
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("decode %d %s: %v", rec.Code, rec.Body.String(), err)
		}
		return p
	}
	old := read()

	first, _ := json.Marshal(map[string]any{"spec": "first spec", "expected_rev": old.Rev})
	if rec := tagCall(t, s, http.MethodPatch, path, string(first)); rec.Code != http.StatusOK {
		t.Fatalf("edit at the read revision: %d %s", rec.Code, rec.Body.String())
	}
	stale, _ := json.Marshal(map[string]any{"spec": "second spec from an old read", "expected_rev": old.Rev})
	if rec := tagCall(t, s, http.MethodPatch, path, string(stale)); rec.Code != http.StatusConflict {
		t.Fatalf("edit at the old revision: %d %s, want 409", rec.Code, rec.Body.String())
	}
	if got := read(); got.Spec != "first spec" {
		t.Errorf("spec = %q, want the first edit's", got.Spec)
	}
}
