package autonomous

import (
	"context"
	"testing"
	"time"
)

// landedFixture makes an Automaton with a task branch whose content, like its work branch's, is on main.
func landedFixture(t *testing.T) (*meRig, *PRD) {
	t.Helper()
	r := newMERig(t)
	p, _ := r.automaton(PRDBuiltAwaitingProof)
	gitRun(t, r.repo, "branch", "taskbranch", p.Git.Branch)
	p.Story[0].Tasks[0].WorktreeBranch = "taskbranch"
	gitRun(t, r.repo, "commit", "-q", "--allow-empty", "-m", "main moves on")
	gitRun(t, r.repo, "cherry-pick", p.Git.Branch)
	gitRun(t, r.repo, "push", "-q", "origin", "main", p.Git.Branch)
	return r, p
}

// Status plan, built awaiting proof: the local reaper keeps its task branch, also once the work is on main.
func TestBranchReapKeepsBuiltWork(t *testing.T) {
	r, p := landedFixture(t)
	reap := func() ReapReport {
		rep, err := ReapPass(context.Background(), NewMergeGitRunner(), r.repo, []*PRD{p}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	rep := reap()
	if len(rep.Reaped) != 0 || len(rep.Waiting) != 1 || rep.Waiting[0].Reason != builtBranchesKeptText {
		t.Fatalf("built work: reaped %+v, waiting %+v", rep.Reaped, rep.Waiting)
	}
	if gitOut(t, r.repo, "branch", "--list", "taskbranch") == "" {
		t.Fatal("the task branch of built work was removed")
	}
	// The same branches are reapable once completed, so the status alone kept them.
	p.Status = PRDCompleted
	if rep = reap(); len(rep.Reaped) != 1 {
		t.Fatalf("completed work: reaped %+v, waiting %+v", rep.Reaped, rep.Waiting)
	}
}

// Status plan, built awaiting proof: the remote reaper keeps the work branch on origin, also once it is on main.
func TestRemoteReapKeepsBuiltWork(t *testing.T) {
	r, p := landedFixture(t)
	reap := func() RemoteReapReport {
		rep, err := RemoteReapPass(context.Background(), NewMergeGitRunner(), r.repo, []*PRD{p}, time.Now().Add(time.Hour), 0, true)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	rep := reap()
	if len(rep.Reaped) != 0 || len(rep.Held) != 1 || rep.Held[0].Reason != builtBranchesKeptText {
		t.Fatalf("built work: reaped %+v, held %+v", rep.Reaped, rep.Held)
	}
	if gitOut(t, r.origin, "branch", "--list", p.Git.Branch) == "" {
		t.Fatal("origin's branch of built work was removed")
	}
	p.Status = PRDCompleted
	if rep = reap(); len(rep.Reaped) != 1 {
		t.Fatalf("completed work: reaped %+v, held %+v", rep.Reaped, rep.Held)
	}
}

// Status plan, built awaiting proof: the remote reaper keeps origin's branch of built work that an unbuilt Automaton shares.
func TestRemoteReapKeepsTheBuiltBranchAnUnbuiltAutomatonShares(t *testing.T) {
	r := newMERig(t)
	src, _ := r.automaton(PRDArchived)
	c1, err := r.m.CarryForwardArchived(src.ID, "operator")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	c2, err := r.m.CarryForwardArchivedForced(src.ID, "operator", true)
	if err != nil {
		t.Fatal(err)
	}
	c1.Status = PRDBuiltAwaitingProof
	r.save(c1)
	gitRun(t, r.repo, "commit", "-q", "--allow-empty", "-m", "main moves on")
	gitRun(t, r.repo, "cherry-pick", c1.Git.Branch)
	gitRun(t, r.repo, "push", "-q", "origin", "main", c1.Git.Branch)
	list := r.m.reapPRDs()
	rep, err := RemoteReapPass(context.Background(), NewMergeGitRunner(), r.repo, list, time.Now().Add(time.Hour), 0, true)
	if err != nil {
		t.Fatal(err)
	}
	left := gitOut(t, r.origin, "branch", "--list", c1.Git.Branch)
	if len(rep.Reaped) != 0 || left == "" {
		t.Errorf("origin's branch of built work: removed=%d, on origin=%q", len(rep.Reaped), left)
	}
	if len(rep.Held) == 0 || rep.Held[0].AutomatonID != c1.ID || rep.Held[0].Reason != builtBranchesKeptText {
		t.Errorf("held %+v, want the built Automaton %s named (not %s)", rep.Held, c1.ID, c2.ID)
	}
}
