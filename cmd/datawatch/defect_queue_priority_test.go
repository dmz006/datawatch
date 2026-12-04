package main

import (
	"net/http"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/server"
)

func newKindTableDefectQueue(t *testing.T) (http.Handler, *autonomouspkg.Manager) {
	t.Helper()
	dir := t.TempDir()
	amgr, err := autonomouspkg.NewManager(dir, autonomouspkg.Config{PriorityByKind: config.DefaultPriorityByKindMap()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	hs := server.New(&cfg.Server, cfg, "", dir, nil, "test-host", nil)
	wireDefectQueue(hs, amgr, cfg)
	return hs.Handler(), amgr
}

func assertAutomatonPriority(t *testing.T, amgr *autonomouspkg.Manager, id string, want int, source string) {
	t.Helper()
	prd, ok := amgr.Store().GetPRD(id)
	if !ok {
		t.Fatalf("automaton %s not found", id)
	}
	if prd.Priority != want || prd.PrioritySource != source {
		t.Fatalf("automaton %s priority = %d source %q, want %d source %q", id, prd.Priority, prd.PrioritySource, want, source)
	}
}

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (omitted follows the table; 0 pins).
func TestIntakeWithoutPriorityFollowsTheKindTable(t *testing.T) {
	h, amgr := newKindTableDefectQueue(t)

	code, first := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
		`{"id":"d1","title":"crash on save","project":"proj","area":"web","kind":"bug"}`)
	if code != http.StatusOK || first["route"] != autonomouspkg.IntakeRouteNewBatch {
		t.Fatalf("intake d1 = %d %v, want new_batch", code, first)
	}
	batchID := first["batch_id"].(string)
	assertAutomatonPriority(t, amgr, batchID, 80, autonomouspkg.PrioritySourceKind)

	code, second := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
		`{"id":"d2","title":"crash on load","project":"proj","area":"web","kind":"bug"}`)
	if code != http.StatusOK || second["route"] != autonomouspkg.IntakeRouteOpenBatch || second["batch_id"] != batchID {
		t.Fatalf("intake d2 = %d %v, want open_batch on %s", code, second, batchID)
	}
	assertAutomatonPriority(t, amgr, batchID, 80, autonomouspkg.PrioritySourceKind)

	code, tiny := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
		`{"id":"t1","title":"flaky assertion","project":"proj","files":["internal/x/x_test.go"],"kind":"test_only"}`)
	if code != http.StatusOK || tiny["route"] != autonomouspkg.IntakeRouteTinyFix {
		t.Fatalf("intake t1 = %d %v, want tiny_fix", code, tiny)
	}
	assertAutomatonPriority(t, amgr, tiny["batch_id"].(string), 80, autonomouspkg.PrioritySourceKind)
}

func TestIntakeExplicitZeroStillPinsTheBatch(t *testing.T) {
	h, amgr := newKindTableDefectQueue(t)

	code, first := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
		`{"id":"d1","title":"crash on save","project":"proj","area":"web","kind":"bug"}`)
	if code != http.StatusOK {
		t.Fatalf("intake d1 = %d %v", code, first)
	}
	batchID := first["batch_id"].(string)
	assertAutomatonPriority(t, amgr, batchID, 80, autonomouspkg.PrioritySourceKind)

	code, second := defectDo(t, h, http.MethodPost, "/api/autonomous/defects/intake",
		`{"id":"d2","title":"typo in label","project":"proj","area":"web","kind":"bug","priority":0}`)
	if code != http.StatusOK || second["batch_id"] != batchID {
		t.Fatalf("intake d2 = %d %v, want to join %s", code, second, batchID)
	}
	assertAutomatonPriority(t, amgr, batchID, 0, autonomouspkg.PrioritySourceExplicit)
}

func TestDefectCLIIntakeSendsPriorityOnlyWhenGiven(t *testing.T) {
	calls := defectCLIServer(t, `{"route":"new_batch"}`)
	if err := runDefectCLI(t, "intake", "--title", "typo", "--project", "web", "--kind", "bug"); err != nil {
		t.Fatal(err)
	}
	if _, sent := (*calls)[0].body["priority"]; sent {
		t.Fatalf("priority sent without --priority: %+v", (*calls)[0].body)
	}
	if err := runDefectCLI(t, "intake", "--title", "typo", "--project", "web", "--kind", "bug", "--priority", "0"); err != nil {
		t.Fatal(err)
	}
	if (*calls)[1].body["priority"] != float64(0) {
		t.Fatalf("--priority 0 not sent as 0: %+v", (*calls)[1].body)
	}
}
