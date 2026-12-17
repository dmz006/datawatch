package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/memory"
)

type memCountingBackend struct {
	memory.Backend
	lists   int
	deletes int
}

func (b *memCountingBackend) ListRecent(string, int) ([]memory.Memory, error) {
	b.lists++
	return []memory.Memory{{ID: 1}}, nil
}

func (b *memCountingBackend) ListByRole(string, string, int) ([]memory.Memory, error) {
	b.lists++
	return []memory.Memory{{ID: 1}}, nil
}

func (b *memCountingBackend) Delete(int64) error {
	b.deletes++
	return nil
}

type prdWithProjectAutonomous struct {
	spyAutonomous
	hasPRD bool
}

func (p *prdWithProjectAutonomous) GetPRD(string) (any, bool) {
	if !p.hasPRD {
		return nil, false
	}
	return map[string]any{"project_dir": "/proj"}, true
}

// Source: docs/datawatch-definitions.md, "Automaton detail": a permanent delete is refused while the Automaton's work is kept; the refusal removes nothing, so the memories stay where they are
func TestAutonomousDeleteRefusedLeavesMemoryAlone(t *testing.T) {
	mem := &memCountingBackend{}
	spy := &prdWithProjectAutonomous{hasPRD: true}
	spy.deleteErr = errors.New(`prd "prd-k" is not deleted: its work is not on the default branch and is kept; nothing has been removed`)
	s := &Server{autonomousMgr: spy, memoryBackend: mem}

	req := httptest.NewRequest(http.MethodDelete, "/api/autonomous/prds/prd-k?hard=true&memory_strategy=purge", nil)
	rr := httptest.NewRecorder()
	s.handleAutonomousPRDs(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("refused delete: status=%d want 400, body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "nothing has been removed") {
		t.Errorf("refusal body lost its text: %s", rr.Body.String())
	}
	if mem.lists != 0 || mem.deletes != 0 {
		t.Errorf("refused delete touched memory: lists=%d deletes=%d, want 0 and 0", mem.lists, mem.deletes)
	}
}

// An accepted purge still runs after the delete, with the project found before it.
func TestAutonomousDeletePurgesMemoryWhenAccepted(t *testing.T) {
	cases := []struct {
		name     string
		hasPRD   bool
		wantList bool
	}{
		{"prd found", true, true},
		{"prd not found", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &memCountingBackend{}
			spy := &prdWithProjectAutonomous{hasPRD: tc.hasPRD}
			s := &Server{autonomousMgr: spy, memoryBackend: mem}

			req := httptest.NewRequest(http.MethodDelete, "/api/autonomous/prds/prd-ok?hard=true&memory_strategy=purge", nil)
			rr := httptest.NewRecorder()
			s.handleAutonomousPRDs(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("accepted delete: status=%d body=%s", rr.Code, rr.Body.String())
			}
			if len(spy.deleteCalls) != 1 {
				t.Fatalf("DeletePRD calls=%v, want one", spy.deleteCalls)
			}
			if got := mem.lists > 0; got != tc.wantList {
				t.Errorf("memory purge ran=%v, want %v (lists=%d)", got, tc.wantList, mem.lists)
			}
		})
	}
}
