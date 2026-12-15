package autonomous

// Source: the ownership ledger design, move 1 (register first); clean-up only records into it.
// Every test works in throwaway repositories, ledgers and data directories.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

func testOwnershipLedger(t *testing.T, audit ownership.AuditFunc) (*ownership.Ledger, string) {
	t.Helper()
	dir := t.TempDir()
	l, err := ownership.Open(dir, nil, ownership.Options{Machine: "test", Audit: audit})
	if err != nil {
		t.Fatalf("ownership.Open: %v", err)
	}
	prev := ownership.Default()
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(prev) })
	return l, filepath.Join(dir, "ownership")
}

func ownedRow(t *testing.T, l *ownership.Ledger, level ownership.Level, id string, kind ownership.Kind) ownership.Row {
	t.Helper()
	var got []ownership.Row
	for _, r := range l.Under(level, id) {
		if r.Kind == kind && r.Owner == (ownership.Ref{Level: level, ID: id}) {
			got = append(got, r)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%s rows of %s %s = %d, want 1: %+v", kind, level, id, len(got), got)
	}
	return got[0]
}

func revParse(t *testing.T, repo, ref string) string {
	t.Helper()
	return strings.TrimSpace(gitCmd(t, repo, "rev-parse", ref))
}

func TestWorktreeAndBranchAreRegisteredBeforeTheyExist(t *testing.T) {
	repo, _ := fixtureRepo(t)
	// The reuse check wants a tracked file at the root of the repository.
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "add", "README")
	gitCmd(t, repo, "commit", "-q", "-m", "readme")
	wtDir := t.TempDir()
	var early []string
	l, ledgerDir := testOwnershipLedger(t, func(action, name string, d map[string]any) {
		if action != ownership.AuditCreated {
			return
		}
		there := false
		if d["kind"] == string(ownership.KindBranch) {
			there = branchExists(t, repo, name)
		} else if _, err := os.Stat(name); err == nil {
			there = true
		}
		if there {
			early = append(early, name)
		}
	})
	prd := &PRD{ID: "own1", Title: "owned", ParentPRDID: "own0", Git: GitWorkflow{BaseBranch: "trunk"}}
	path, branch, err := EnsureWorktree(prd, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	prd.Git.Branch = branch
	for kind, name := range map[ownership.Kind]string{ownership.KindWorktree: path, ownership.KindBranch: branch} {
		r := ownedRow(t, l, ownership.LevelAutomaton, prd.ID, kind)
		if r.State != ownership.StateAlive || r.Name != name || r.Repository != repo || r.Evidence.Commit != revParse(t, repo, "trunk") {
			t.Fatalf("%s row = %+v", kind, r)
		}
	}
	if len(l.Under(ownership.LevelAutomaton, "own0")) != 2 {
		t.Fatal("the rows do not name the parent Automaton")
	}

	task := &Task{ID: "t1", Title: "step"}
	tpath, tbranch, err := EnsureTaskWorktree(prd, task, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	for kind, name := range map[ownership.Kind]string{ownership.KindWorktree: tpath, ownership.KindBranch: tbranch} {
		r := ownedRow(t, l, ownership.LevelTask, task.ID, kind)
		if r.State != ownership.StateAlive || r.Name != name || r.Evidence.Commit != revParse(t, repo, branch) {
			t.Fatalf("task %s row = %+v", kind, r)
		}
	}
	if len(early) != 0 {
		t.Fatalf("made before they were registered: %v", early)
	}

	// A reuse makes nothing, so it adds nothing.
	if _, _, err := EnsureWorktree(prd, repo, wtDir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureTaskWorktree(prd, task, repo, wtDir); err != nil {
		t.Fatal(err)
	}
	if n := len(l.Under(ownership.LevelAutomaton, prd.ID)); n != 4 {
		t.Fatalf("rows under the Automaton = %d, want 4", n)
	}
	for _, made := range []string{path, tpath} {
		if len(l.Named(ownership.KindWorktree, repo, made)) != 1 {
			t.Fatalf("no row for the worktree %s", made)
		}
	}

	// A ledger that cannot write never stops the work.
	if err := os.RemoveAll(ledgerDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerDir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := &PRD{ID: "own2", Title: "unrecorded", Git: GitWorkflow{BaseBranch: "trunk"}}
	if p, _, err := EnsureWorktree(other, repo, wtDir); err != nil {
		t.Fatalf("a ledger error stopped the work: %v", err)
	} else if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

func TestFailedCreationIsMarkedNeverMade(t *testing.T) {
	repo, _ := fixtureRepo(t)
	wtDir := t.TempDir()
	l, _ := testOwnershipLedger(t, nil)
	prd := &PRD{ID: "bad1", Title: "no base", Git: GitWorkflow{BaseBranch: "no-such-branch"}}
	if _, _, err := EnsureWorktree(prd, repo, wtDir); err == nil {
		t.Fatal("creation did not fail")
	}
	ghost := &PRD{ID: "bad2", Git: GitWorkflow{Branch: "automaton/no-such-branch"}}
	if _, _, err := EnsureTaskWorktree(ghost, &Task{ID: "bad-t"}, repo, wtDir); err == nil {
		t.Fatal("task creation did not fail")
	}
	for _, id := range []string{"bad1", "bad2"} {
		rows := l.Under(ownership.LevelAutomaton, id)
		if len(rows) != 2 {
			t.Fatalf("%s rows = %+v", id, rows)
		}
		for _, r := range rows {
			if r.State != ownership.StateRemoved || r.Evidence.Reason != "never made" {
				t.Fatalf("%s row = %+v", id, r)
			}
		}
	}

	// A branch that was there before a failed creation stays recorded.
	gitCmd(t, repo, "branch", "automaton/held", "trunk")
	gitCmd(t, repo, "worktree", "add", "-q", filepath.Join(t.TempDir(), "elsewhere"), "automaton/held")
	held := &PRD{ID: "bad3", Git: GitWorkflow{Branch: "automaton/held", BaseBranch: "trunk"}}
	if _, _, err := EnsureWorktree(held, repo, wtDir); err == nil {
		t.Fatal("creation did not fail")
	}
	if r := ownedRow(t, l, ownership.LevelAutomaton, "bad3", ownership.KindBranch); r.State != ownership.StateAlive {
		t.Fatalf("branch row = %+v", r)
	}
	if r := ownedRow(t, l, ownership.LevelAutomaton, "bad3", ownership.KindWorktree); r.State != ownership.StateRemoved {
		t.Fatalf("worktree row = %+v", r)
	}
}

func ownedAutomaton(t *testing.T, m *Manager, repo, wtDir, id string, status PRDStatus) (*PRD, *Task) {
	t.Helper()
	prd := &PRD{ID: id, Title: id, Status: PRDRunning, Git: GitWorkflow{BaseBranch: "trunk"}}
	path, branch, err := EnsureWorktree(prd, repo, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	prd.ProjectDir, prd.Git.Branch = path, branch
	task := Task{ID: id + "-t", Title: "step", Status: TaskCompleted}
	if task.WorktreePath, task.WorktreeBranch, err = EnsureTaskWorktree(prd, &task, repo, wtDir); err != nil {
		t.Fatal(err)
	}
	prd.Story = []Story{{ID: id + "-s", Tasks: []Task{task}}}
	prd.Status = status
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	prd.UpdatedAt = old48h()
	return prd, &prd.Story[0].Tasks[0]
}

func ownedManager(t *testing.T, repo, mode string) (*Manager, string) {
	t.Helper()
	m, _ := buildManager(t, repo, mode, 24)
	wtDir := t.TempDir()
	m.mu.Lock()
	m.cfg.WorktreeDir = wtDir
	m.mu.Unlock()
	return m, wtDir
}

func TestCleanupMarksRowsRemovedWithTheTip(t *testing.T) {
	removedWithTip := func(t *testing.T, l *ownership.Ledger, level ownership.Level, id, tip string) {
		t.Helper()
		for _, kind := range []ownership.Kind{ownership.KindWorktree, ownership.KindBranch} {
			r := ownedRow(t, l, level, id, kind)
			if r.State != ownership.StateRemoved || r.EndedAt == nil || r.Evidence.RemovedCommit != tip {
				t.Fatalf("%s %s row = %+v, want removed at %s", id, kind, r, tip)
			}
		}
	}

	for name, run := range map[string]func(*Manager, *PRD){
		"release": func(m *Manager, p *PRD) { m.ReleaseAutomatonWorktree(p) },
		"pass":    func(m *Manager, _ *PRD) { m.CleanupWorktreesPass(); m.CleanupWorktreesPass() },
	} {
		t.Run(name, func(t *testing.T) {
			repo, _ := fixtureRepo(t)
			l, _ := testOwnershipLedger(t, nil)
			m, wtDir := ownedManager(t, repo, config.CleanupModeOn)
			status := PRDCompleted
			if name == "pass" {
				status = PRDArchived // the pass reaches task work through archived records
			}
			prd, task := ownedAutomaton(t, m, repo, wtDir, "gone-"+name, status)
			branch, taskID := prd.Git.Branch, task.ID
			tip := revParse(t, repo, branch)
			run(m, prd)
			if branchExists(t, repo, branch) {
				t.Fatal("fixture: the work branch was not removed")
			}
			removedWithTip(t, l, ownership.LevelAutomaton, prd.ID, tip)
			removedWithTip(t, l, ownership.LevelTask, taskID, tip)
		})
	}

	t.Run("kept then released", func(t *testing.T) {
		repo, _ := fixtureRepo(t)
		l, _ := testOwnershipLedger(t, nil)
		m, wtDir := ownedManager(t, repo, config.CleanupModeOn)
		prd, task := ownedAutomaton(t, m, repo, wtDir, "dirty", PRDCompleted)
		taskID, tip := task.ID, revParse(t, repo, prd.Git.Branch)
		files := []string{filepath.Join(prd.ProjectDir, "work.txt"), filepath.Join(task.WorktreePath, "work.txt")}
		for _, f := range files {
			if err := os.WriteFile(f, []byte("unsaved"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m.ReleaseAutomatonWorktree(prd)
		for level, id := range map[ownership.Level]string{ownership.LevelAutomaton: prd.ID, ownership.LevelTask: taskID} {
			r := ownedRow(t, l, level, id, ownership.KindWorktree)
			if r.State != ownership.StateKeep || !strings.Contains(r.Evidence.Reason, "uncommitted") {
				t.Fatalf("%s worktree row = %+v", level, r)
			}
		}
		for _, f := range files {
			if err := os.Remove(f); err != nil {
				t.Fatal(err)
			}
		}
		m.ReleaseAutomatonWorktree(prd)
		removedWithTip(t, l, ownership.LevelAutomaton, prd.ID, tip)
		removedWithTip(t, l, ownership.LevelTask, taskID, tip)
	})

	t.Run("report mode returns kept rows to ended when the work is gone", func(t *testing.T) {
		repo, _ := fixtureRepo(t)
		l, _ := testOwnershipLedger(t, nil)
		m, wtDir := ownedManager(t, repo, config.CleanupModeReport)
		prd, task := ownedAutomaton(t, m, repo, wtDir, "report", PRDCompleted)
		taskID := task.ID
		files := []string{filepath.Join(prd.ProjectDir, "work.txt"), filepath.Join(task.WorktreePath, "work.txt")}
		for _, f := range files {
			if err := os.WriteFile(f, []byte("unsaved"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m.ReleaseAutomatonWorktree(prd)
		owners := map[ownership.Level]string{ownership.LevelAutomaton: prd.ID, ownership.LevelTask: taskID}
		for level, id := range owners {
			if r := ownedRow(t, l, level, id, ownership.KindWorktree); r.State != ownership.StateKeep {
				t.Fatalf("%s worktree row = %+v, want work to keep", level, r)
			}
		}
		for _, f := range files {
			if err := os.Remove(f); err != nil {
				t.Fatal(err)
			}
		}
		m.ReleaseAutomatonWorktree(prd)
		for level, id := range owners {
			for _, kind := range []ownership.Kind{ownership.KindWorktree, ownership.KindBranch} {
				if r := ownedRow(t, l, level, id, kind); r.State != ownership.StateEnded || r.Evidence.Reason != "" {
					t.Errorf("%s %s row = %+v, want ended", level, kind, r)
				}
			}
		}
	})

	t.Run("no base branch keeps the work", func(t *testing.T) {
		repo, _ := fixtureRepo(t)
		l, _ := testOwnershipLedger(t, nil)
		m, wtDir := ownedManager(t, repo, config.CleanupModeOn)
		prd, _ := ownedAutomaton(t, m, repo, wtDir, "nobase", PRDCompleted)
		gitCmd(t, prd.ProjectDir, "commit", "--allow-empty", "-m", "not landed")
		prd.Git.BaseBranch = ""
		gitCmd(t, repo, "remote", "remove", "origin")
		m.ReleaseAutomatonWorktree(prd)
		for _, kind := range []ownership.Kind{ownership.KindWorktree, ownership.KindBranch} {
			if r := ownedRow(t, l, ownership.LevelAutomaton, prd.ID, kind); r.State != ownership.StateKeep || !strings.HasPrefix(r.Evidence.Reason, cleanupSkipNoBase) {
				t.Errorf("%s row = %+v, want work to keep: no base branch", kind, r)
			}
		}
	})

	t.Run("work tree already removed elsewhere", func(t *testing.T) {
		repo, _ := fixtureRepo(t)
		l, _ := testOwnershipLedger(t, nil)
		m, wtDir := ownedManager(t, repo, config.CleanupModeReport)
		prd, _ := ownedAutomaton(t, m, repo, wtDir, "early", PRDCompleted)
		tip := revParse(t, repo, prd.Git.Branch)
		gitCmd(t, repo, "worktree", "remove", "--force", prd.ProjectDir)
		m.ReleaseAutomatonWorktree(prd)
		if r := ownedRow(t, l, ownership.LevelAutomaton, prd.ID, ownership.KindWorktree); r.State != ownership.StateRemoved || r.Evidence.RemovedCommit != tip {
			t.Fatalf("worktree row = %+v", r)
		}
		if r := ownedRow(t, l, ownership.LevelAutomaton, prd.ID, ownership.KindBranch); r.State != ownership.StateEnded {
			t.Fatalf("report mode: branch row = %+v, want ended", r)
		}
	})

	t.Run("a running Automaton stays alive", func(t *testing.T) {
		repo, _ := fixtureRepo(t)
		l, _ := testOwnershipLedger(t, nil)
		m, wtDir := ownedManager(t, repo, config.CleanupModeOn)
		prd, _ := ownedAutomaton(t, m, repo, wtDir, "running", PRDRunning)
		gitCmd(t, prd.ProjectDir, "commit", "--allow-empty", "-m", "not landed")
		m.ReleaseAutomatonWorktree(prd)
		m.CleanupWorktreesPass()
		for _, kind := range []ownership.Kind{ownership.KindWorktree, ownership.KindBranch} {
			if r := ownedRow(t, l, ownership.LevelAutomaton, prd.ID, kind); r.State != ownership.StateAlive {
				t.Fatalf("%s row = %+v", kind, r)
			}
		}
	})
}

func TestCleanupRemovesNothingMoreThanBefore(t *testing.T) {
	leftAfter := func(t *testing.T, mode string, withLedger bool) []string {
		t.Helper()
		repo, _ := fixtureRepo(t)
		if withLedger {
			testOwnershipLedger(t, nil)
		} else {
			prev := ownership.Default()
			ownership.SetDefault(nil)
			t.Cleanup(func() { ownership.SetDefault(prev) })
		}
		m, wtDir := ownedManager(t, repo, mode)
		clean, _ := ownedAutomaton(t, m, repo, wtDir, "clean", PRDCompleted)
		unlanded, _ := ownedAutomaton(t, m, repo, wtDir, "unlanded", PRDCompleted)
		gitCmd(t, unlanded.ProjectDir, "commit", "--allow-empty", "-m", "not landed")
		dirty, _ := ownedAutomaton(t, m, repo, wtDir, "dirty", PRDCancelled)
		if err := os.WriteFile(filepath.Join(dirty.ProjectDir, "work.txt"), []byte("unsaved"), 0o600); err != nil {
			t.Fatal(err)
		}
		running, _ := ownedAutomaton(t, m, repo, wtDir, "running", PRDRunning)
		for _, p := range []*PRD{clean, unlanded, dirty, running} {
			m.ReleaseAutomatonWorktree(p)
		}
		m.CleanupWorktreesPass()

		left := strings.Fields(gitCmd(t, repo, "for-each-ref", "--format=%(refname)", "refs/heads"))
		for _, line := range strings.Split(gitCmd(t, repo, "worktree", "list", "--porcelain"), "\n") {
			if p, ok := strings.CutPrefix(line, "worktree "); ok {
				if rel, err := filepath.Rel(wtDir, p); err == nil && !strings.HasPrefix(rel, "..") {
					left = append(left, rel)
				}
			}
		}
		slices.Sort(left)
		return left
	}
	for _, mode := range []string{config.CleanupModeOff, config.CleanupModeReport, config.CleanupModeOn} {
		t.Run("mode "+mode, func(t *testing.T) {
			before, after := leftAfter(t, mode, false), leftAfter(t, mode, true)
			if !slices.Equal(before, after) {
				t.Fatalf("left without the ledger %v\nleft with the ledger %v", before, after)
			}
		})
	}
}
