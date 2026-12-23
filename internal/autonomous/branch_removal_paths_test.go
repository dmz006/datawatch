package autonomous

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

type removalPath struct {
	name      string
	outcomeOf string
	run       func(t *testing.T, f *keepFixture)
}

var removalPaths = []removalPath{
	{"completed and merged", "autonomous_worktree_cleanup_release", func(t *testing.T, f *keepFixture) {
		removalSetStatus(t, f, PRDCompleted)
		f.m.ReleaseAutomatonWorktree(f.prd)
	}},
	{"cancelled", "autonomous_worktree_cleanup_release", func(t *testing.T, f *keepFixture) {
		removalSetStatus(t, f, PRDApproved)
		if err := NewAPI(f.m).Cancel(f.prd.ID); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
	}},
	{"archived then the periodic pass", "autonomous_worktree_cleanup_pass", func(t *testing.T, f *keepFixture) {
		removalSetStatus(t, f, PRDCompleted)
		if _, err := NewAPI(f.m).Archive(f.prd.ID); err != nil {
			t.Fatalf("Archive: %v", err)
		}
		prd, ok := f.m.Store().GetPRD(f.prd.ID)
		if !ok || prd.Status != PRDArchived {
			t.Fatalf("not archived: found=%v %+v", ok, prd)
		}
		prd.UpdatedAt = old48h()
		f.m.CleanupWorktreesPass()
	}},
}

func removalSetStatus(t *testing.T, f *keepFixture, status PRDStatus) {
	t.Helper()
	f.prd.Status = status
	if err := f.m.Store().SavePRD(f.prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
}

func removalCommit(t *testing.T, dir, name string) {
	t.Helper()
	keepWrite(t, dir, name, "work\n")
	gitRun(t, dir, "add", name)
	gitRun(t, dir, "commit", "-q", "-m", name)
}

func removalFixture(t *testing.T, mode string) *keepFixture {
	t.Helper()
	isolateGitEnv(t)
	f := newKeepFixture(t, mode)
	f.m.mu.Lock()
	f.m.cfg.Automation.CleanupRetentionHours = 24
	f.m.mu.Unlock()
	bare := filepath.Join(t.TempDir(), "origin")
	gitRun(t, f.repo, "init", "-q", "--bare", "-b", "main", bare)
	gitRun(t, f.repo, "remote", "add", "origin", bare)
	gitRun(t, f.repo, "push", "-q", "origin", "main")
	gitRun(t, f.repo, "remote", "set-head", "origin", "main")
	removalCommit(t, f.path, "task.txt")
	gitRun(t, f.prd.ProjectDir, "merge", "-q", "--ff-only", f.branch)
	gitRun(t, f.repo, "merge", "-q", "--ff-only", f.prd.Git.Branch)
	return f
}

func removalFolderExists(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func removalCounts(f *keepFixture) (automaton, taskWorktree, taskBranch int) {
	return len(f.audit.events(worktreeCleanupAuditAction)),
		len(f.audit.events(auditTaskWorktreeRemove)),
		len(f.audit.events(auditTaskBranchDelete))
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What it removes": a finished Automaton's work branch and its worktree, and the task worktrees and task branches, when the Automaton completes or is cancelled; archived work goes on the periodic sweep
func TestBranchRemovalPathsRemoveMergedWork(t *testing.T) {
	for _, p := range removalPaths {
		t.Run(p.name, func(t *testing.T) {
			f := removalFixture(t, config.CleanupModeOn)
			automatonDir, automatonBranch := f.prd.ProjectDir, f.prd.Git.Branch

			p.run(t, f)

			for _, b := range []string{automatonBranch, f.branch} {
				if branchExists(t, f.repo, b) {
					t.Errorf("branch %s is still there", b)
				}
			}
			for _, d := range []string{automatonDir, f.path} {
				if removalFolderExists(t, d) {
					t.Errorf("folder %s is still there", d)
				}
			}
			if a, w, b := removalCounts(f); a != 1 || w != 1 || b != 1 {
				t.Errorf("audit lines: automaton=%d task worktree=%d task branch=%d, want 1 each", a, w, b)
			}
		})
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What is never touched": if any one does not hold, the entry is left exactly as it is and the reason is recorded
func TestBranchRemovalPathsKeepUnmergedWork(t *testing.T) {
	detach := func(t *testing.T, _ *keepFixture, dir string) {
		gitRun(t, dir, "checkout", "-q", "--detach")
		removalCommit(t, dir, "detached.txt")
	}
	uncommitted := func(t *testing.T, _ *keepFixture, dir string) {
		keepWrite(t, dir, "notes.txt", "the only copy\n")
	}
	unmerged := func(t *testing.T, _ *keepFixture, dir string) { removalCommit(t, dir, "unmerged.txt") }
	otherBase := func(t *testing.T, f *keepFixture, _ string) {
		gitRun(t, f.repo, "branch", "release", "main~1")
		f.prd.Git.BaseBranch = "release"
	}
	olderCheckout := func(t *testing.T, f *keepFixture, _ string) {
		gitRun(t, f.repo, "checkout", "-q", "-b", "older", "main~1")
	}
	cases := []struct {
		name       string
		onTask     bool
		change     func(t *testing.T, f *keepFixture, dir string)
		reason     string
		keepFolder bool
	}{
		{"Automaton unmerged commit", false, unmerged, cleanupSkipHeld, true},
		{"Automaton uncommitted file", false, uncommitted, cleanupSkipDirty, true},
		{"Automaton detached HEAD with commits", false, detach, cleanupSkipCommits, true},
		{"Automaton work not on its own base branch", false, otherBase, cleanupSkipHeld, true},
		{"Automaton work the base checkout does not have", false, olderCheckout, cleanupStageBranch, false},
		{"task unmerged commit", true, unmerged, taskKeepUnmerged, false},
		{"task uncommitted file", true, uncommitted, taskKeepUncommitted, true},
		{"task detached HEAD with commits", true, detach, taskKeepDetached, true},
	}
	for _, p := range removalPaths {
		for _, c := range cases {
			t.Run(p.name+"/"+c.name, func(t *testing.T) {
				f := removalFixture(t, config.CleanupModeOn)
				dir, branch := f.prd.ProjectDir, f.prd.Git.Branch
				if c.onTask {
					dir, branch = f.path, f.branch
				}
				c.change(t, f, dir)
				if !c.onTask && c.reason == cleanupSkipHeld && p.name != "completed and merged" {
					f.prd.Landing = &Landing{State: LandingDropped, Actor: "operator", At: old48h(), Reason: "not wanted"}
				}

				p.run(t, f)

				if !branchExists(t, f.repo, branch) {
					t.Errorf("branch %s was removed", branch)
				}
				archiveTakesCleanFolder := p.name == "archived then the periodic pass" && !c.onTask && c.reason == cleanupSkipHeld
				if got, want := removalFolderExists(t, dir), c.keepFolder && !archiveTakesCleanFolder; got != want {
					t.Errorf("folder %s exists = %v, want %v", dir, got, want)
				}
				if c.onTask {
					prd, _ := f.m.Store().GetPRD(f.prd.ID)
					rec := prd.TaskWorktreeCleanup
					if rec == nil || rec.Reasons[c.reason] != 1 {
						t.Errorf("task keep reason %q not recorded: %+v", c.reason, rec)
					}
					return
				}
				reason := c.reason
				if c.name == "Automaton work not on its own base branch" && p.outcomeOf == "autonomous_worktree_cleanup_pass" {
					reason = cleanupSkipCommits
				}
				seen := 0
				for _, e := range f.audit.events(p.outcomeOf) {
					if failed, _ := e["failed"].(int); c.reason == cleanupStageBranch {
						seen += failed
						continue
					}
					digest, _ := e["skipped"].(map[string]int)
					seen += digest[reason]
				}
				if seen == 0 {
					t.Errorf("keep reason %q not recorded: %+v", reason, f.audit.events(p.outcomeOf))
				}
			})
		}
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "Task worktrees and task branches": `off` removes nothing and `report` removes nothing and records what it would remove
func TestBranchRemovalPathsReportAndOffRemoveNothing(t *testing.T) {
	for _, mode := range []string{config.CleanupModeReport, config.CleanupModeOff} {
		for _, p := range removalPaths {
			t.Run(mode+"/"+p.name, func(t *testing.T) {
				f := removalFixture(t, mode)
				automatonDir, automatonBranch := f.prd.ProjectDir, f.prd.Git.Branch

				p.run(t, f)

				for _, b := range []string{automatonBranch, f.branch} {
					if !branchExists(t, f.repo, b) {
						t.Errorf("branch %s was removed", b)
					}
				}
				for _, d := range []string{automatonDir, f.path} {
					if !removalFolderExists(t, d) {
						t.Errorf("folder %s was removed", d)
					}
				}
				if a, w, b := removalCounts(f); a+w+b != 0 {
					t.Errorf("removal audit lines: automaton=%d task worktree=%d task branch=%d, want none", a, w, b)
				}
			})
		}
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What is never touched": the Automaton's own worktree has no detached HEAD holding commits that are not on the base branch
func TestBranchRemovalPathsReleaseDetachedHeadWithNothingOfItsOwn(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, f *keepFixture)
	}{
		{"detached on a landed commit", func(t *testing.T, f *keepFixture) {
			gitRun(t, f.prd.ProjectDir, "checkout", "-q", "--detach")
		}},
		{"another branch checked out in the folder", func(t *testing.T, f *keepFixture) {
			gitRun(t, f.prd.ProjectDir, "checkout", "-q", "-b", "elsewhere")
			removalCommit(t, f.prd.ProjectDir, "elsewhere.txt")
		}},
	}
	for _, p := range removalPaths {
		for _, c := range cases {
			t.Run(p.name+"/"+c.name, func(t *testing.T) {
				f := removalFixture(t, config.CleanupModeOn)
				branch := f.prd.Git.Branch
				c.change(t, f)

				p.run(t, f)

				if branchExists(t, f.repo, branch) {
					t.Errorf("branch %s is still there", branch)
				}
			})
		}
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What is never touched": the Automaton's own worktree has no detached HEAD holding commits that are not on the base branch
func TestBranchRemovalPathsMainCheckoutIsNotTheAutomatonWorktree(t *testing.T) {
	f := removalFixture(t, config.CleanupModeOn)
	branch := f.prd.Git.Branch
	gitRun(t, f.repo, "worktree", "remove", "--force", f.prd.ProjectDir)
	f.prd.ProjectDir = f.repo
	gitRun(t, f.repo, "checkout", "-q", "--detach")
	removalCommit(t, f.repo, "operator.txt")
	removalSetStatus(t, f, PRDCompleted)

	f.m.ReleaseAutomatonWorktree(f.prd)

	if branchExists(t, f.repo, branch) {
		t.Errorf("branch %s is still there", branch)
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What is never touched": if any one does not hold, the entry is left exactly as it is and the reason is recorded
func TestBranchRemovalPathsKeepBranchWhenWorktreeListUnreadable(t *testing.T) {
	g := newScriptedGit()
	scriptStandardRemoval(t, g)
	report := coreWorktrees(config.CleanupModeOn)
	for i := range report.Safe {
		report.Safe[i].Worktree = ""
	}
	res := CleanupWorktrees(WorktreeCleanupOptions{
		Repo: "/repo", Report: report, Mode: config.CleanupModeOn, MaxRemovals: 5, Git: g, Probe: eligibleProbe(),
		DetachedHead: func(context.Context, string) (string, string, error) {
			return "", "", errors.New("list failed")
		},
	})
	if len(res.Removed) != 0 || failedStage(res) != cleanupStageStatus {
		t.Fatalf("removed=%+v failed=%+v skipped=%+v", res.Removed, res.Failed, res.Skipped)
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What is never touched": the work branch is then kept, the folder stays, and the entry is held as `commits_not_on_base`
func TestBranchRemovalPathsDetachedHeadEntryNamesFolderAndRelease(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, f *keepFixture)
	}{
		{"branch checked out nowhere", func(*testing.T, *keepFixture) {}},
		{"branch checked out in another folder", func(t *testing.T, f *keepFixture) {
			gitRun(t, f.repo, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), f.prd.Git.Branch)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := removalFixture(t, config.CleanupModeOn)
			folder, branch := f.prd.ProjectDir, f.prd.Git.Branch
			gitRun(t, folder, "checkout", "-q", "--detach")
			removalCommit(t, folder, "detached.txt")
			c.change(t, f)
			removalSetStatus(t, f, PRDCompleted)
			f.prd.UpdatedAt = old48h()

			res := f.m.CleanupWorktreesPass()

			if !branchExists(t, f.repo, branch) {
				t.Errorf("branch %s was removed", branch)
			}
			var got WorktreeCleanupSkipped
			for _, s := range res.Skipped {
				if s.Branch == branch {
					got = s
				}
			}
			if got.Reason != cleanupSkipCommits || !sameDirectory(got.Worktree, folder) || got.ReleaseAction != detachedHeadReleaseAction {
				t.Errorf("entry = %+v, want %s for %s with the release action", got, cleanupSkipCommits, folder)
			}
			if !strings.Contains(got.ReleaseAction, "save them on a branch") {
				t.Errorf("release action %q does not say to save the commits on a branch first", got.ReleaseAction)
			}
		})
	}
}
