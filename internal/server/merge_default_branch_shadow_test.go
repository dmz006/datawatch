//go:build unix

package server

import (
	"testing"

	"github.com/dmz006/datawatch/internal/workarea"
)

// Source: docs/howto/merge-shadow.md, the hand-merge shadow of the project's default branch (the record names the branch).
func TestMergeDefaultBranchHandShadowTakesTheRecordedBranch(t *testing.T) {
	g := newHandRig(t)
	origin := postShipGit(t, g.repo, "remote", "get-url", "origin")
	postShipGit(t, g.repo, "branch", "-m", "main", "trunk")
	postShipGit(t, g.repo, "push", "-q", "origin", "trunk")
	postShipGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/trunk")
	postShipGit(t, g.repo, "push", "-q", "origin", ":main")
	postShipGit(t, g.repo, "remote", "set-head", "origin", "-d")
	g.mgr.SetAreas(workarea.NewLocal(workarea.Lookups{
		Project: func(string) (workarea.ProjectRecord, bool) {
			return workarea.ProjectRecord{DefaultBranch: "trunk"}, true
		},
		BaseRepo: g.mgr.MergeBaseRepo,
	}))
	one := g.automatonOn("trunk", "one")
	g.ship(one, g.handMergeOn("trunk", one), map[string]any{"hand_checks": handChecks})
	got := g.replays()
	if len(got) != 1 || got[0].DefaultBranch != "trunk" || len(got[0].Daemon.Push) != 1 || got[0].Daemon.Push[0].Ref != "refs/heads/trunk" {
		for _, r := range got {
			t.Logf("%s %s: branch %q %+v", r.State, r.Error, r.DefaultBranch, r.Daemon.Push)
		}
		t.Fatalf("want one shadow built on the recorded trunk")
	}
}
