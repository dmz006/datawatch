//go:build unix

package server

// Source: docs/howto/merge-shadow.md, "what the next run would push".

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/mergepipeline"
	"github.com/dmz006/datawatch/internal/proclimit"
)

func TestMergeDefaultBranchNextPushCountsFromTheBranch(t *testing.T) {
	for _, main := range []string{"master", "main"} {
		repo := newPostShipRepo(t)
		if main == "master" {
			renameToMaster(t, repo)
		}
		sel := autonomous.MergeSelection{Eligible: []autonomous.MergeSelectionEntry{
			{AutomatonID: "a1", Branch: "feature", Tip: postShipGit(t, repo, "rev-parse", "feature")},
		}}
		lines := func() []string {
			return nextPushLines(context.Background(), repo, main, mergepipeline.Definition{}, sel, nil)
		}
		wantText(t, main+" remote-tracking", lines(), "one run would push "+main+" only, no tag, with 1 commit(s)")
		postShipGit(t, repo, "update-ref", "-d", "refs/remotes/origin/"+main)
		wantText(t, main+" local", lines(), "one run would push "+main+" only, no tag, with 1 commit(s)")
	}
}

// recordingLimit notes where each limited command runs and what it is.
type recordingLimit struct {
	proclimit.Starter
	mu   *sync.Mutex
	seen *[]string
}

func (r recordingLimit) Prepare(cmd *exec.Cmd, d time.Duration) (func() proclimit.Result, error) {
	r.mu.Lock()
	*r.seen = append(*r.seen, cmd.Dir+" "+strings.Join(cmd.Args, " "))
	r.mu.Unlock()
	return r.Starter.Prepare(cmd, d)
}

func TestMergeDefaultBranchIsReadUnderTheShadowLimit(t *testing.T) {
	g := newHandRig(t)
	seen := []string{}
	handShadowLimit = recordingLimit{Starter: handShadowLimit, mu: &sync.Mutex{}, seen: &seen}
	one := g.automatonOn("main", "one")
	g.ship(one, g.handMergeOn("main", one))
	wantText(t, "the limited commands", seen, g.repo+" git symbolic-ref -q refs/remotes/origin/HEAD")
}
