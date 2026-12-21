package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/memory"
	"github.com/dmz006/datawatch/internal/ownership"
)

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
		wantDir   string
	}{
		{"purge, prd found", "&memory_strategy=purge", true, true, 0, "prd/prd-ok", "/proj"},
		{"archive, prd found", "&memory_strategy=archive", true, true, 1, "prd/prd-ok", "/proj"},
		{"archive, role filter", "&memory_strategy=archive&archive_role_filter=coder", true, true, 1, "coder", "/proj"},
		{"archive, explicit target", "&memory_strategy=archive&archive_to_scope=persona-global", true, true, 1, "prd/prd-ok", ""},
		{"purge, prd not found", "&memory_strategy=purge", false, false, 0, "", ""},
		{"keep, prd found", "&memory_strategy=keep", true, false, 0, "", ""},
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
			if tc.wantSaves > 0 && (len(mem.saves) == 0 || mem.saves[0] != tc.wantDir) {
				t.Errorf("archive target dir=%v, want [%s]", mem.saves, tc.wantDir)
			}
			if tc.wantList && (len(mem.roles) == 0 || mem.roles[0] != tc.wantRole) {
				t.Errorf("first list role=%v, want %q", mem.roles, tc.wantRole)
			}
		})
	}
}

func deleteJudgingGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "Deleting an Automaton": a cancelled Automaton that no clean-up pass has judged yet is judged when it is deleted, and a branch with commits that are not on the default branch refuses the delete whatever cleanup_mode says; the refusal removes nothing, memories included
func TestAutonomousDeleteJudgesUnjudgedWorkOverRest(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		commit     bool
		land       bool
		wantCode   int
	}{
		{"unlanded work, cleanup_mode on", config.CleanupModeOn, true, false, http.StatusBadRequest},
		{"unlanded work, cleanup_mode off", config.CleanupModeOff, true, false, http.StatusBadRequest},
		{"landed work", config.CleanupModeOn, true, true, http.StatusOK},
		{"no commits", config.CleanupModeOff, false, false, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
				"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.com", "GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.com"} {
				t.Setenv(k, v)
			}
			repo := filepath.Join(t.TempDir(), "base")
			deleteJudgingGit(t, filepath.Dir(repo), "init", "-q", "--initial-branch=trunk", repo)
			deleteJudgingGit(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
			l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "test"})
			if err != nil {
				t.Fatal(err)
			}
			prev := ownership.Default()
			ownership.SetDefault(l)
			t.Cleanup(func() { ownership.SetDefault(prev) })

			cfg := autonomous.DefaultConfig()
			cfg.WorktreeBaseRepo = repo
			cfg.Automation.CleanupMode = tc.mode
			mgr, err := autonomous.NewManager(t.TempDir(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			prd := &autonomous.PRD{ID: "judged", Title: "judged", Status: autonomous.PRDRunning, Git: autonomous.GitWorkflow{BaseBranch: "trunk"}}
			path, branch, err := autonomous.EnsureWorktree(prd, repo, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			prd.ProjectDir, prd.Git.Branch = path, branch
			if tc.commit {
				deleteJudgingGit(t, path, "commit", "-q", "--allow-empty", "-m", "work")
			}
			if tc.land {
				deleteJudgingGit(t, repo, "merge", "-q", "--ff-only", branch)
			}
			prd.Status = autonomous.PRDCancelled
			if err := mgr.Store().SavePRD(prd); err != nil {
				t.Fatal(err)
			}

			mem := &memCountingBackend{}
			s := &Server{autonomousMgr: autonomous.NewAPI(mgr), memoryBackend: mem, cfg: &config.Config{DataDir: t.TempDir()}}
			req := httptest.NewRequest(http.MethodDelete, "/api/autonomous/prds/judged?hard=true&memory_strategy=purge", nil)
			rr := httptest.NewRecorder()
			s.handleAutonomousPRDs(rr, req)

			if rr.Code != tc.wantCode {
				t.Fatalf("status=%d want %d, body=%s", rr.Code, tc.wantCode, rr.Body.String())
			}
			_, stored := mgr.Store().GetPRD("judged")
			if tc.wantCode == http.StatusBadRequest {
				if !strings.Contains(rr.Body.String(), branch) || !strings.Contains(rr.Body.String(), "nothing has been removed") {
					t.Errorf("refusal body = %s, want the branch %s and the words nothing has been removed", rr.Body.String(), branch)
				}
				if !stored {
					t.Error("the Automaton record was deleted")
				}
				if mem.lists != 0 || mem.deletes != 0 {
					t.Errorf("refused delete touched memory: lists=%d deletes=%d", mem.lists, mem.deletes)
				}
				deleteJudgingGit(t, repo, "rev-parse", "--verify", "--quiet", branch)
				return
			}
			if stored {
				t.Error("an accepted delete left the Automaton record")
			}
		})
	}
}
