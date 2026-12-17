package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/memory"
)

// memCountingBackend records what the delete's memory step does to the backend.
type memCountingBackend struct {
	memory.Backend
	lists   int
	roles   []string
	saves   []string
	deletes int
}

func (b *memCountingBackend) ListRecent(string, int) ([]memory.Memory, error) {
	b.lists++
	return []memory.Memory{{ID: 1}}, nil
}

func (b *memCountingBackend) ListByRole(_ string, role string, _ int) ([]memory.Memory, error) {
	b.lists++
	b.roles = append(b.roles, role)
	return []memory.Memory{{ID: 1}}, nil
}

func (b *memCountingBackend) Save(dir, _, _, _, _ string, _ []float32) (int64, error) {
	b.saves = append(b.saves, dir)
	return 0, nil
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
	if mem.lists != 0 || mem.deletes != 0 || len(mem.saves) != 0 {
		t.Errorf("refused delete touched memory: lists=%d deletes=%d saves=%d, want 0, 0, 0", mem.lists, mem.deletes, len(mem.saves))
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "Deleting an Automaton": a permanent delete runs the memory strategy the caller chose, after the delete is accepted
func TestAutonomousDeletePurgesMemoryWhenAccepted(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		hasPRD    bool
		wantList  bool
		wantSaves int
		wantRole  string
	}{
		{"purge, prd found", "&memory_strategy=purge", true, true, 0, "prd/prd-ok"},
		{"archive, prd found", "&memory_strategy=archive", true, true, 1, "prd/prd-ok"},
		{"archive, role filter", "&memory_strategy=archive&archive_role_filter=coder", true, true, 1, "coder"},
		{"archive, explicit target", "&memory_strategy=archive&archive_to_scope=project-shared", true, true, 1, "prd/prd-ok"},
		{"purge, prd not found", "&memory_strategy=purge", false, false, 0, ""},
		{"keep, prd found", "&memory_strategy=keep", true, false, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &memCountingBackend{}
			spy := &prdWithProjectAutonomous{hasPRD: tc.hasPRD}
			s := &Server{autonomousMgr: spy, memoryBackend: mem}

			req := httptest.NewRequest(http.MethodDelete, "/api/autonomous/prds/prd-ok?hard=true"+tc.query, nil)
			rr := httptest.NewRecorder()
			s.handleAutonomousPRDs(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("accepted delete: status=%d body=%s", rr.Code, rr.Body.String())
			}
			if len(spy.deleteCalls) != 1 {
				t.Fatalf("DeletePRD calls=%v, want one", spy.deleteCalls)
			}
			if got := mem.lists > 0; got != tc.wantList {
				t.Errorf("memory list ran=%v, want %v (lists=%d)", got, tc.wantList, mem.lists)
			}
			if len(mem.saves) != tc.wantSaves {
				t.Errorf("archive saves=%d, want %d", len(mem.saves), tc.wantSaves)
			}
			if tc.wantSaves > 0 && (len(mem.saves) == 0 || mem.saves[0] != "/proj") {
				t.Errorf("archive target dir=%v, want [/proj]", mem.saves)
			}
			if tc.wantList && (len(mem.roles) == 0 || mem.roles[0] != tc.wantRole) {
				t.Errorf("first list role=%v, want %q", mem.roles, tc.wantRole)
			}
		})
	}
}
