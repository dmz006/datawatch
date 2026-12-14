//go:build unix

package server

// Source: docs/operations.md "Merge pipeline" (which branch) and
// docs/howto/merge-shadow.md (hand shadows, turn-on report).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mergeshadow"
)

// renameToMaster turns a sandbox repository and its bare origin from main to master.
func renameToMaster(t *testing.T, repo string) {
	t.Helper()
	origin := postShipGit(t, repo, "remote", "get-url", "origin")
	postShipGit(t, repo, "branch", "-m", "main", "master")
	postShipGit(t, repo, "push", "-q", "origin", "master")
	postShipGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/master")
	postShipGit(t, repo, "push", "-q", "origin", ":main")
	postShipGit(t, repo, "remote", "set-head", "origin", "master")
}

func (g *handRig) automatonOn(base, branch string) *autonomous.PRD {
	t := g.t
	t.Helper()
	postShipGit(t, g.repo, "checkout", "-q", "-B", branch, base)
	g.put(branch+".txt", "work\n")
	postShipGit(t, g.repo, "add", "-A")
	postShipGit(t, g.repo, "commit", "-q", "-m", "work on "+branch)
	tip := postShipGit(t, g.repo, "rev-parse", "HEAD")
	postShipGit(t, g.repo, "checkout", "-q", base)
	p := selAutomaton(t, g.mgr, autonomous.PRDNeedsReview, branch)
	p.Title, p.Kind = "Add "+branch, "bug"
	selAccept(t, g.mgr, p, tip)
	return p
}

func (g *handRig) handMergeOn(base string, p *autonomous.PRD) string {
	t := g.t
	t.Helper()
	postShipGit(t, g.repo, "merge", "-q", "--no-ff", "-m", "Merge branch '"+p.Git.Branch+"'", p.Git.Branch)
	edit := func(rel, old, new string) {
		data, err := os.ReadFile(filepath.Join(g.repo, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		g.put(rel, strings.Replace(string(data), old, new, 1))
	}
	edit("cmd/datawatch/main.go", "1.2.3", "1.2.4")
	edit("internal/server/api.go", "1.2.3", "1.2.4")
	edit("CHANGELOG.md", "## [Unreleased]\n", "## [Unreleased]\n\n## v1.2.4 — "+p.Title+"\n\n")
	postShipGit(t, g.repo, "commit", "-q", "-am", "Set version 1.2.4")
	postShipGit(t, g.repo, "push", "-q", "origin", base)
	return postShipGit(t, g.repo, "rev-parse", "HEAD")
}

func wantText(t *testing.T, what string, lines []string, want string) {
	t.Helper()
	if !strings.Contains(strings.Join(lines, "\n"), want) {
		t.Errorf("%s does not say %q:\n%s", what, want, strings.Join(lines, "\n"))
	}
}

func TestMergeDefaultBranchRunnerMergesAndPushesMaster(t *testing.T) {
	repo := newPostShipRepo(t)
	renameToMaster(t, repo)
	_, mgr := liveAPIServer(t, repo)
	_, sel := eligibleSelection(t, mgr, repo)
	if _, err := supervisorLoopMergeSelected(context.Background(), mgr, t.TempDir(),
		config.MergePipelineConfig{VersionFiles: isolateVersionFiles}, sel); err != nil {
		t.Fatalf("%v %+v", err, mgr.MergeRuns(0))
	}
	if got := postShipGit(t, repo, "show", "origin/master:CHANGELOG.md"); !strings.Contains(got, "## v1.2.4 — Add the export button") {
		t.Errorf("changelog on origin/master: %s", got)
	}
	if postShipGit(t, repo, "rev-parse", "master") != postShipGit(t, repo, "rev-parse", "origin/master") {
		t.Error("local master is not at the pushed commit")
	}
	if refs := postShipGit(t, repo, "ls-remote", "origin"); strings.Contains(refs, "refs/heads/main") {
		t.Errorf("a main branch was pushed: %s", refs)
	}
}

func TestMergeDefaultBranchRunnerTakesTheRecordedBranch(t *testing.T) {
	repo := newPostShipRepo(t)
	renameToMaster(t, repo)
	area := mergeAreaAt(repo, "demo")
	area.Branch = "trunk"
	if got := newMergeRunner(&mergeRunSpy{}, config.MergePipelineConfig{}, area, t.TempDir(), nil).MainBranch; got != "trunk" {
		t.Errorf("main branch = %q, want the recorded trunk", got)
	}
}

func TestMergeDefaultBranchHandShadowAndReportReadMaster(t *testing.T) {
	g := newHandRig(t)
	renameToMaster(t, g.repo)
	one := g.automatonOn("master", "one")
	first := g.handMergeOn("master", one)
	g.ship(one, first, map[string]any{"hand_checks": handChecks})
	got := g.replays()
	if len(got) != 1 || got[0].Verdict() != mergeshadow.VerdictMatch {
		for _, r := range got {
			t.Logf("%s %s: %+v\n%+v", r.State, r.Error, r.Rows(), r.Daemon)
		}
		t.Fatalf("replays = %d, want one that matched", len(got))
	}
	if len(got[0].Daemon.Push) != 1 || got[0].Daemon.Push[0].Ref != "refs/heads/master" || got[0].DefaultBranch != "master" {
		t.Errorf("push = %+v, stored branch %q; want master", got[0].Daemon.Push, got[0].DefaultBranch)
	}

	rep := g.turnOn().TurnOn
	if rep.Streak.Length != 1 {
		t.Errorf("streak = %+v, want 1", rep.Streak)
	}
	wantText(t, "the actions", rep.Actions, "push master to the project's remote")
	wantText(t, "the actions", rep.Actions, "move local master and the rebased branch")
	wantText(t, "the report", rep.Lines, "only while master here")

	g.put("later.txt", "not shadowed\n")
	postShipGit(t, g.repo, "add", "-A")
	postShipGit(t, g.repo, "commit", "-q", "-m", "later")
	wantText(t, "the stopped count", []string{g.turnOn().TurnOn.Streak.StoppedBy}, "refs/heads/master holds 1 commit(s)")
}

func TestMergeDefaultBranchHandShadowWithoutATargetIsNotCompared(t *testing.T) {
	g := newHandRig(t)
	postShipGit(t, g.repo, "rm", "-q", "Makefile", "scripts/check-outgoing.sh")
	postShipGit(t, g.repo, "commit", "-q", "-m", "no outgoing check")
	postShipGit(t, g.repo, "push", "-q", "origin", "main")
	one := g.automatonOn("main", "one")
	g.ship(one, g.handMergeOn("main", one), map[string]any{"hand_checks": handChecks})
	got := g.replays()
	if len(got) != 1 {
		t.Fatalf("replays = %d", len(got))
	}
	row := got[0].Rows()[mergeshadow.RowLeak-1]
	if row.Result != mergeshadow.RowNotCompared || row.Detail != "not run: the project has no check-outgoing target" {
		t.Errorf("leak row = %+v (%s %s)", row, got[0].State, got[0].Error)
	}
	if v := got[0].Verdict(); v == mergeshadow.VerdictMatch {
		t.Errorf("verdict = %q", v)
	}
}

func TestMergeDefaultBranchMainRepositoryIsUnchanged(t *testing.T) {
	g := newHandRig(t)
	one := g.automatonOn("main", "one")
	g.ship(one, g.handMergeOn("main", one), map[string]any{"hand_checks": handChecks})
	got := g.replays()
	if len(got) != 1 || got[0].Verdict() != mergeshadow.VerdictMatch || got[0].Daemon.Push[0].Ref != "refs/heads/main" {
		t.Fatalf("replays = %+v", got)
	}
	rep := g.turnOn().TurnOn
	if rep.Streak.Length != 1 {
		t.Errorf("streak = %+v, want 1", rep.Streak)
	}
	wantText(t, "the actions", rep.Actions, "push main to the project's remote")
	wantText(t, "the report", rep.Lines, "only while main here")
}
