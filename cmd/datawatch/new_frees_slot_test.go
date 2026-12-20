package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// docs/datawatch-definitions.md, Automation: built work frees its slot, and its batch takes no new bugs.
func TestNewStatusFreesSlotClosesBatch(t *testing.T) {
	h, amgr := newWiredDefectQueue(t)
	intake := func(id string) map[string]any {
		code, body := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
			`{"id":"`+id+`","title":"title `+id+`","project":"proj","area":"web","files":["internal/server/api.go"],"kind":"rule_tweak","priority":3}`)
		if code != http.StatusOK {
			t.Fatalf("intake %s = %d %v", id, code, body)
		}
		return body
	}
	first := intake("d1")
	id, _ := first["batch_id"].(string)
	p, ok := amgr.Store().GetPRD(id)
	if !ok {
		t.Fatalf("no batch Automaton %q", id)
	}
	finished := managerAutomatonFinished(amgr)
	if finished.AutomatonFinished(id) {
		t.Fatalf("an open batch reads finished")
	}
	p.Status = autonomouspkg.PRDBuiltAwaitingProof
	if err := amgr.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}

	if !finished.AutomatonFinished(id) {
		t.Errorf("built Automaton keeps its slot")
	}
	code, listed := defectDo(t, h, http.MethodGet, "/api/autonomous/defects/batches", "")
	if code != http.StatusOK || strings.Contains(fmt.Sprint(listed), id) {
		t.Errorf("open batches = %d %v, want built batch %s gone", code, listed, id)
	}
	second := intake("d2")
	if second["route"] != autonomouspkg.IntakeRouteNewBatch || second["batch_id"] == id {
		t.Errorf("bug after the batch was built = %v, want a new batch", second)
	}
}
