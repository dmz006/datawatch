//go:build unix

package server

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/mergepipeline"
)

// Source: docs/howto/merge-shadow.md, the turn-on report and the next-push line of the project's default branch.
func TestMergeDefaultBranchFetchActionAndRemoteHoldsMore(t *testing.T) {
	g := newHandRig(t)
	renameToMaster(t, g.repo)
	one := g.automatonOn("master", "one")
	first := g.handMergeOn("master", one)
	g.ship(one, first, map[string]any{"hand_checks": handChecks})
	wantText(t, "the actions", g.turnOn().TurnOn.Actions, "fetch master from the project's remote")

	g.put("later.txt", "not shadowed\n")
	postShipGit(t, g.repo, "add", "-A")
	postShipGit(t, g.repo, "commit", "-q", "-m", "later")
	postShipGit(t, g.repo, "push", "-q", "origin", "master")
	postShipGit(t, g.repo, "reset", "-q", "--hard", first)
	wantText(t, "the stopped count", []string{g.turnOn().TurnOn.Streak.StoppedBy}, "refs/remotes/origin/master holds 1 commit(s)")
}

// Source: docs/howto/merge-shadow.md, the next-push line reads the remote-tracking default branch.
func TestMergeDefaultBranchNextPushReadsRemoteTracking(t *testing.T) {
	repo := newPostShipRepo(t)
	renameToMaster(t, repo)
	tip := postShipGit(t, repo, "rev-parse", "feature")
	postShipGit(t, repo, "update-ref", "refs/remotes/origin/master", tip)
	sel := autonomous.MergeSelection{Eligible: []autonomous.MergeSelectionEntry{{AutomatonID: "a1", Branch: "feature", Tip: tip}}}
	wantText(t, "remote-tracking", nextPushLines(context.Background(), repo, "master", mergepipeline.Definition{}, sel, nil), "with 0 commit(s)")
}
