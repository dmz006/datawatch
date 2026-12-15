// Per-task git worktrees. With autonomous.parallel.worktree_per_task on, a
// task of a worktree-mode PRD works in its own linked worktree on its own
// branch, cut from the PRD branch HEAD when the task starts (so everything
// its dependencies merged is already in it). Sibling writers then key the
// tree lock on different paths and do not contend.
package autonomous

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// maxTaskSlugLen bounds the title part of a task branch / directory name.
const maxTaskSlugLen = 40

// taskWorktreeRoot is the directory holding one PRD's task worktrees, a
// sibling of the PRD worktree under the worktree base.
func taskWorktreeRoot(worktreeDir string, prd *PRD) string {
	if worktreeDir = strings.TrimSpace(worktreeDir); worktreeDir == "" {
		worktreeDir = defaultWorktreeDir("")
	}
	return filepath.Join(worktreeDir, prd.ID+"-tasks")
}

// taskSlug names a task for use in a branch and a directory: the slugified
// title, shortened, plus the task id so two tasks with one title differ.
func taskSlug(task *Task) string {
	s := slugify(task.Title)
	if len(s) > maxTaskSlugLen {
		s = strings.Trim(s[:maxTaskSlugLen], "-")
	}
	id := slugify(task.ID)
	switch {
	case s == "":
		return id
	case id == "":
		return s
	}
	return s + "-" + id
}

// taskBranchFor derives a task's branch from its PRD's branch. Git cannot
// hold a branch "x" and a branch "x/y" together (the ref "x" is a file where
// "x/y" needs a directory), so the task slug is joined to the PRD branch
// with "--tasks-" rather than a slash.
func taskBranchFor(prdBranch string, task *Task) string {
	return prdBranch + "--tasks-" + taskSlug(task)
}

// EnsureTaskWorktree creates (or reuses, after a restart) the worktree of one
// task of prd under the worktree base, on a task branch cut from the PRD
// branch HEAD. baseRepo is the repository the PRD worktree belongs to.
// Idempotent: a task whose worktree is already there gets it back unchanged.
func EnsureTaskWorktree(prd *PRD, task *Task, baseRepo, worktreeDir string) (path, branch string, err error) {
	if prd == nil || task == nil {
		return "", "", fmt.Errorf("task worktree: prd and task are required")
	}
	baseRepo = strings.TrimSpace(baseRepo)
	if baseRepo == "" {
		return "", "", fmt.Errorf("task worktree: base repo not configured")
	}
	if prd.Git.Branch == "" {
		return "", "", fmt.Errorf("task worktree: prd %s has no branch (not in worktree mode)", prd.ID)
	}
	slug := taskSlug(task)
	if slug == "" {
		return "", "", fmt.Errorf("task worktree: task has no id or title to name it by")
	}
	root := taskWorktreeRoot(worktreeDir, prd)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", fmt.Errorf("task worktree: mkdir %s: %w", root, err)
	}
	path = filepath.Join(root, slug)
	// Containment: the path must stay inside the PRD's task root.
	if rel, rerr := filepath.Rel(root, path); rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("task worktree: path %s escapes %s", path, root)
	}
	branch = taskBranchFor(prd.Git.Branch, task)

	if _, serr := os.Stat(filepath.Join(path, ".git")); serr == nil {
		if cerr := CheckProjectWorktree(path, baseRepo); cerr != nil {
			return "", "", fmt.Errorf("task worktree reuse refused: %w", cerr)
		}
		prepareWorktreeBestEffort(path)
		return path, branch, nil
	}

	neverMade := registerCreation(ownership.Ref{Level: ownership.LevelTask, ID: task.ID}, automatonRefs(prd),
		"autonomous.EnsureTaskWorktree", baseRepo, path, branch, prd.Git.Branch)
	if out, werr := runGitIn(baseRepo, "worktree", "add", "-b", branch, path, prd.Git.Branch); werr != nil {
		// The branch may be left over from an attempt that crashed before
		// the worktree was recorded: check the existing branch out instead.
		if out2, werr2 := runGitIn(baseRepo, "worktree", "add", path, branch); werr2 != nil {
			neverMade()
			return "", "", fmt.Errorf("task worktree add (%s): %s / retry on existing branch: %s: %w", branch, strings.TrimSpace(out), strings.TrimSpace(out2), werr2)
		}
	}
	prepareWorktreeBestEffort(path)
	restoreTaskVerifyFolder(prd, task, path, baseRepo, worktreeDir)
	return path, branch, nil
}

// restoreTaskVerifyFolder gives a new task worktree the untracked verify files, shared helpers
// too, as a script that sources lib.sh fails without it. Best effort; first source wins.
func restoreTaskVerifyFolder(prd *PRD, task *Task, path, baseRepo, worktreeDir string) {
	if strings.TrimSpace(worktreeDir) == "" {
		worktreeDir = defaultWorktreeDir("")
	}
	own := []string{
		filepath.Join(worktreeDir, prd.ID, ".datawatch", "verify"),
		savedVerifyScriptsDir(worktreeDir, prd.ID),
	}
	n, err := restoreVerifyScripts(own, path, nil)
	if err == nil {
		var m int
		m, err = restoreSharedVerifyFiles(prd, task, filepath.Join(baseRepo, ".datawatch", "verify"), path)
		n += m
	}
	if err != nil {
		log.Printf("[autonomous] task worktree: restore verification scripts into %s failed (non-fatal): %v", path, err)
		return
	}
	if n > 0 {
		log.Printf("[autonomous] task worktree: restored %d verification script(s) into %s", n, path)
	}
}

// restoreSharedVerifyFiles copies from the main checkout only files this Automaton does not
// name as a verification script: a same-named one there is another Automaton's old script.
func restoreSharedVerifyFiles(prd *PRD, task *Task, srcDir, path string) (int, error) {
	named := map[string]bool{}
	name := func(script string) {
		p := filepath.Clean(strings.TrimSpace(script))
		if dir := filepath.Dir(p); filepath.Base(dir) == "verify" && filepath.Base(filepath.Dir(dir)) == ".datawatch" {
			named[filepath.Base(p)] = true
		}
	}
	name(task.VerificationScript)
	for si := range prd.Story {
		name(prd.Story[si].VerificationScript)
		for ti := range prd.Story[si].Tasks {
			name(prd.Story[si].Tasks[ti].VerificationScript)
		}
	}
	files, err := listVerifyFiles(srcDir)
	if err != nil {
		return 0, err
	}
	shared := []string{}
	for _, f := range files {
		if !named[f] {
			shared = append(shared, f)
		}
	}
	return restoreVerifyScripts([]string{srcDir}, path, shared)
}

// taskWorktreeEnabled reports whether t gets its own worktree: the setting is
// on, the PRD runs in worktree mode, and the task has no directory of its own.
// A read-only task keeps the PRD worktree: it writes nothing to isolate.
func (m *Manager) taskWorktreeEnabled(prd *PRD, t *Task) bool {
	if prd == nil || t == nil || prd.Git.Branch == "" || t.ProjectDir != "" || t.SpawnPRD {
		return false
	}
	if m.readOnlyTaskSkipsLock(prd, t) {
		return false
	}
	return m.effectiveWorktreePerTask(prd)
}

// ensureTaskWorktreeFor creates the task's worktree when enabled and records
// it on the task. A no-op (nil) when the feature is off.
func (m *Manager) ensureTaskWorktreeFor(prd *PRD, t *Task) error {
	if !m.taskWorktreeEnabled(prd, t) {
		return nil
	}
	m.mu.Lock()
	repo, dir := m.cfg.WorktreeBaseRepo, m.cfg.WorktreeDir
	m.mu.Unlock()
	if repo == "" {
		return nil
	}
	if strings.TrimSpace(dir) == "" {
		dir = defaultWorktreeDir(m.dataDir)
	}
	// A PRD worktree that is not a valid linked worktree is for the launch
	// guard to refuse; do not mask that refusal with a worktree error here.
	if CheckProjectWorktree(prd.ProjectDir, repo) != nil {
		return nil
	}
	path, branch, err := EnsureTaskWorktree(prd, t, repo, dir)
	if err != nil {
		return err
	}
	m.store.WithLock(func() { t.WorktreePath, t.WorktreeBranch = path, branch })
	_ = m.store.SaveTask(t)
	return nil
}

// taskWorktreeInUse reports whether a live session works in path.
func (m *Manager) taskWorktreeInUse(path string) bool {
	m.mu.Lock()
	listFn := m.sessionListerFn
	m.mu.Unlock()
	if listFn == nil {
		return false
	}
	want := absClean(path)
	for _, s := range listFn() {
		if s.Alive && s.ProjectDir != "" && absClean(s.ProjectDir) == want {
			return true
		}
	}
	return false
}

// taskBranchMerged reports whether the task branch is already on the PRD branch.
func taskBranchMerged(ctx context.Context, repo, taskBranch, prdBranch string) bool {
	if taskBranch == "" || prdBranch == "" {
		return false
	}
	_, err := runGitInCtx(ctx, repo, "merge-base", "--is-ancestor", taskBranch, prdBranch)
	return err == nil
}

// CleanupTaskWorktrees releases the task worktrees of prd: those of a finished
// task whose branch is merged into the PRD branch, or all of them when the PRD
// has ended (completed, cancelled or archived, cleanupFinishedStatus). Releasing is bounded by the rules in
// task_worktree_keep.go: a worktree with uncommitted or untracked files, or
// with a live session, is never removed, and a branch is deleted only when its
// commits are on the default branch, after a backup ref. cleanup_mode off does
// nothing and calls no git; report records what would be removed and removes
// nothing. Returns how many worktrees were removed.
func (m *Manager) CleanupTaskWorktrees(ctx context.Context, prd *PRD) int {
	if prd == nil {
		return 0
	}
	m.mu.Lock()
	mode := m.cfg.Automation.EffectiveCleanupMode()
	m.mu.Unlock()
	return m.cleanupTaskWorktrees(ctx, prd, taskCleanupRun{mode: mode})
}

// assessTaskWorktrees records which task worktrees and branches an Automaton
// still holds and why, and removes nothing.
func (m *Manager) assessTaskWorktrees(prd *PRD) {
	if prd == nil {
		return
	}
	m.mu.Lock()
	mode := m.cfg.Automation.EffectiveCleanupMode()
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), worktreeReleaseGitTimeout)
	defer cancel()
	m.cleanupTaskWorktrees(ctx, prd, taskCleanupRun{mode: mode, assessOnly: true})
}

func (m *Manager) cleanupTaskWorktrees(ctx context.Context, prd *PRD, run taskCleanupRun) int {
	lock := taskCleanupLock(prd.ID)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	repo, wtDir := m.cfg.WorktreeBaseRepo, m.cfg.WorktreeDir
	m.mu.Unlock()
	if strings.TrimSpace(wtDir) == "" {
		wtDir = defaultWorktreeDir(m.dataDir)
	}
	p := &taskCleanupPass{m: m, ctx: ctx, prd: prd, repo: repo, run: run, verifyDirs: []string{
		filepath.Join(wtDir, prd.ID, ".datawatch", "verify"),
		savedVerifyScriptsDir(wtDir, prd.ID),
		filepath.Join(repo, ".datawatch", "verify"),
	}}
	ended := run.assessOnly || m.cleanupFinishedStatus(prd.Status)
	// off calls no git, so it reads no tips and records no outcome.
	record := run.mode != config.CleanupModeOff && repo != ""
	var tips map[string]string
	if record {
		tips = ownedBranchTips(ctx, repo, prd.ID)
	}
	for si := range prd.Story {
		for ti := range prd.Story[si].Tasks {
			t := &prd.Story[si].Tasks[ti]
			if t.WorktreePath == "" && t.WorktreeBranch == "" {
				continue
			}
			// While the Automaton runs, only the worktree of a finished and
			// merged task is a candidate. After it ended, a branch kept
			// earlier is looked at again too.
			if !ended && (t.WorktreePath == "" || !isTerminalTaskStatus(t.Status) ||
				run.mode == config.CleanupModeOff || repo == "" ||
				!taskBranchMerged(ctx, repo, t.WorktreeBranch, prd.Git.Branch)) {
				continue
			}
			switch {
			case run.mode == config.CleanupModeOff:
				p.kept = append(p.kept, TaskWorktreeKept{TaskID: t.ID, Worktree: t.WorktreePath, Branch: t.WorktreeBranch,
					Reason: taskKeepCleanupOff, Detail: "cleanup_mode is off: nothing is looked at or removed"})
			case repo == "":
				p.kept = append(p.kept, TaskWorktreeKept{TaskID: t.ID, Worktree: t.WorktreePath, Branch: t.WorktreeBranch,
					Reason: taskKeepNoBaseRepo, Detail: "no base repository is configured"})
			default:
				p.handle(t)
			}
		}
	}
	p.finish()
	if record {
		recordTaskCleanupRows(ctx, repo, prd.ID, p.kept, tips, func(tip string) bool {
			return commitsLanded(ctx, repo, p.defaultBranch(), prd, tip) != ""
		})
	}
	return p.removed
}
