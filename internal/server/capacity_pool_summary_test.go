package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
)

func poolSummaryFixture(t *testing.T) (*Server, *capacity.Ledger) {
	t.Helper()
	reg := inference.NewRegistry()
	for _, l := range []*inference.LLM{
		{Name: "pool", Kind: "ollama", ComputeNodes: []string{"small", "big"}},
		{Name: "solo", Kind: "ollama", ComputeNodes: []string{"big"}},
	} {
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	nodes, err := compute.NewRegistry(t.TempDir() + "/nodes.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"small", "big", "uncapped"} {
		if err := nodes.Add(&compute.Node{Name: n, Kind: compute.KindLocal}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{}
	cfg.Session.LLMBackend = "pool"
	led := capacity.New(capacity.Options{})
	led.SetLimit("node:small", 2)
	led.SetLimit("node:big", 3)
	s := &Server{inferenceReg: reg, computeReg: nodes, cfg: cfg}
	s.SetCapacity(led)
	return s, led
}

func holdNodeSlot(t *testing.T, led *capacity.Ledger, holder, node string) {
	t.Helper()
	req := capacity.Request{Holder: holder, Pools: []string{"host", "node:" + node}, Node: node}
	if err := led.Acquire(context.Background(), req, 0, func() bool { return false }, func(string) {}); err != nil {
		t.Fatalf("hold %s on %s: %v", holder, node, err)
	}
}

func readPoolSummary(t *testing.T, s *Server) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleCapacity(rec, httptest.NewRequest(http.MethodGet, "/api/capacity", nil))
	var body struct {
		Summary *struct {
			FreeSlots *int    `json:"free_slots"`
			NextNode  *string `json:"next_node"`
		} `json:"pool_summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if body.Summary == nil || body.Summary.FreeSlots == nil || body.Summary.NextNode == nil {
		t.Fatalf("pool_summary missing a field: %s", rec.Body.String())
	}
	return *body.Summary.FreeSlots, *body.Summary.NextNode
}

// Source: ledger-intent.tsv 10-F049 item 2, "total free slots and which node the next worker takes".
func TestCapacityStatusPoolSummary(t *testing.T) {
	check := func(t *testing.T, s *Server, wantFree int, wantNode string) {
		t.Helper()
		if free, node := readPoolSummary(t, s); free != wantFree || node != wantNode {
			t.Fatalf("free_slots=%d next_node=%q, want %d %q", free, node, wantFree, wantNode)
		}
	}
	for _, c := range []struct{ full, open string }{{"small", "big"}, {"big", "small"}} {
		t.Run("next node skips full "+c.full, func(t *testing.T) {
			s, led := poolSummaryFixture(t)
			holdNodeSlot(t, led, "a", "small")
			holdNodeSlot(t, led, "b", "big")
			if free, _ := readPoolSummary(t, s); free != 3 {
				t.Fatalf("free_slots=%d, want 1+2 (the uncapped node and host add nothing)", free)
			}
			limit, other := map[string]int{"small": 2, "big": 3}, map[string]int{"small": 2, "big": 1}
			for i := 1; i < limit[c.full]; i++ {
				holdNodeSlot(t, led, c.full+string(rune('0'+i)), c.full)
			}
			check(t, s, other[c.full], c.open)
		})
	}
	t.Run("over limit and all full", func(t *testing.T) {
		s, led := poolSummaryFixture(t)
		holdNodeSlot(t, led, "a", "small")
		holdNodeSlot(t, led, "b", "small")
		led.SetLimit("node:small", 1)
		check(t, s, 3, "big")
		for _, h := range []string{"c", "d", "e"} {
			holdNodeSlot(t, led, h, "big")
		}
		check(t, s, 0, "")
	})
	t.Run("host limit is counted", func(t *testing.T) {
		s, led := poolSummaryFixture(t)
		led.SetLimit("host", 4)
		led.SetLimit("llm:pool", 9)
		holdNodeSlot(t, led, "a", "small")
		check(t, s, 3+1+3, readNextNode(t, s))
	})
	t.Run("single node entry and worker backend override", func(t *testing.T) {
		s, led := poolSummaryFixture(t)
		s.cfg.Session.LLMBackend = ""
		check(t, s, 5, "")
		s.cfg.Autonomous.ExecutionBackend = "solo"
		check(t, s, 5, "big")
		s.cfg.Session.LLMBackend = "pool"
		for _, h := range []string{"a", "b", "c"} {
			holdNodeSlot(t, led, h, "big")
		}
		check(t, s, 2, "")
	})
	t.Run("entry with an unregistered node names none", func(t *testing.T) {
		s, _ := poolSummaryFixture(t)
		if err := s.inferenceReg.Add(&inference.LLM{Name: "half", Kind: "ollama", ComputeNodes: []string{"big", "ghost"}}); err != nil {
			t.Fatal(err)
		}
		s.cfg.Session.LLMBackend = "half"
		check(t, s, 5, "")
	})
	t.Run("no config names no node", func(t *testing.T) {
		s, _ := poolSummaryFixture(t)
		s.cfg = nil
		check(t, s, 5, "")
	})
	t.Run("prd scope narrows the sum", func(t *testing.T) {
		s, led := poolSummaryFixture(t)
		led.SetLimit("node:uncapped", 7)
		s.autonomousMgr = &prdBackendSpy{prd: map[string]any{"backend": "solo"}}
		rec := httptest.NewRecorder()
		s.handleCapacity(rec, httptest.NewRequest(http.MethodGet, "/api/capacity?prd_id=a1", nil))
		var body capacityResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.PoolSummary.FreeSlots != 3 {
			t.Fatalf("free_slots=%d, want 3 (node:big only)", body.PoolSummary.FreeSlots)
		}
	})
	t.Run("external and overflow holdings use slots", func(t *testing.T) {
		got := freeSlots([]capacity.PoolStatus{
			{Name: "node:a", Limit: 5, Held: 1, External: 1, Overflow: 1},
			{Name: "node-verify:a", Limit: 4},
		})
		if got != 2 {
			t.Fatalf("free_slots=%d, want 2", got)
		}
	})
	t.Run("unknown backend names no node", func(t *testing.T) {
		s, _ := poolSummaryFixture(t)
		s.cfg.Session.LLMBackend = "gone"
		check(t, s, 5, "")
	})
	t.Run("no ledger", func(t *testing.T) {
		check(t, &Server{}, 0, "")
	})
}

func readNextNode(t *testing.T, s *Server) string {
	t.Helper()
	_, node := readPoolSummary(t, s)
	if node != "small" && node != "big" {
		t.Fatalf("next_node=%q, want a node with a free slot", node)
	}
	return node
}

// Source: ledger-intent.tsv 10-F049 item 2, "which node the next worker takes" (a node a worker would be admitted to now).
func TestCapacityStatusNextNodeHonoursNodeGate(t *testing.T) {
	cases := []struct{ name, backend, blocked, consumer, want string }{
		{"drained one-node entry names none", "solo", "big", "", ""},
		{"node denying session_spawn is not named", "pool", "small", "session_spawn", "big"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := poolSummaryFixture(t)
			led := capacity.New(capacity.Options{NodeGate: func(n, consumer string) (bool, string) {
				if n == c.blocked && (c.consumer == "" || consumer == c.consumer) {
					return false, "blocked"
				}
				return true, ""
			}})
			led.SetLimit("node:small", 2)
			led.SetLimit("node:big", 3)
			s.SetCapacity(led)
			s.cfg.Session.LLMBackend = c.backend
			if _, next := readPoolSummary(t, s); next != c.want {
				t.Fatalf("next_node=%q, want %q", next, c.want)
			}
		})
	}
}
