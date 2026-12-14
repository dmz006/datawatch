package autonomous

import (
	"context"
	"testing"
)

// Pushes to origin just before the pass sends its own push, as another person could.
type movesOriginBeforeDelete struct {
	MergeGitRunner
	move func()
}

func (g movesOriginBeforeDelete) Run(ctx context.Context, dir string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "push" {
		g.move()
	}
	return g.MergeGitRunner.Run(ctx, dir, args...)
}

// docs/howto/automation-cleanup-passes.md, "Every deleted branch is backed up first":
// a branch that moved after the pass read it is not deleted.
func TestRemoteReapDeleteIsRefusedWhenOriginMoved(t *testing.T) {
	origin, base, other := originTipRepos(t)
	var extra string
	g := movesOriginBeforeDelete{NewMergeGitRunner(), func() { extra = originTipPushElsewhere(t, other) }}
	rep := originTipPass(t, g, base, true)
	if extra == "" {
		t.Fatal("the pass sent no push")
	}
	if len(rep.Reaped) != 0 || len(rep.Held) != 1 {
		t.Fatalf("reaped %+v held %+v, want the branch held", rep.Reaped, rep.Held)
	}
	if got := originTipGit(t, origin, "rev-parse", "refs/heads/automaton/prd-1"); got != extra {
		t.Fatalf("origin branch = %s, want %s", got, extra)
	}
}
