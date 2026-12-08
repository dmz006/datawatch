package autonomous

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func originTipGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_AUTHOR_DATE=2020-01-02T00:00:00Z",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_COMMITTER_DATE=2020-01-02T00:00:00Z",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func originTipCommit(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	originTipGit(t, dir, "add", name)
	originTipGit(t, dir, "commit", "-q", "-m", name)
	return originTipGit(t, dir, "rev-parse", "HEAD")
}

// A bare origin, the base repository with a landed work branch pushed to it, and a second clone.
func originTipRepos(t *testing.T) (origin, base, other string) {
	t.Helper()
	root := t.TempDir()
	origin, base, other = filepath.Join(root, "origin.git"), filepath.Join(root, "base"), filepath.Join(root, "other")
	originTipGit(t, root, "init", "-q", "--bare", "-b", "main", origin)
	originTipGit(t, root, "clone", "-q", origin, base)
	originTipGit(t, base, "checkout", "-q", "-b", "main")
	originTipCommit(t, base, "start")
	originTipGit(t, base, "checkout", "-q", "-b", "automaton/prd-1")
	work := originTipCommit(t, base, "work")
	originTipGit(t, base, "checkout", "-q", "main")
	originTipCommit(t, base, "other-work-on-main")
	originTipGit(t, base, "cherry-pick", work)
	originTipGit(t, base, "push", "-q", "origin", "main", "automaton/prd-1")
	originTipGit(t, base, "remote", "set-head", "origin", "main")
	originTipGit(t, root, "clone", "-q", origin, other)
	return origin, base, other
}

func originTipPushElsewhere(t *testing.T, other string) string {
	t.Helper()
	originTipGit(t, other, "checkout", "-q", "automaton/prd-1")
	sha := originTipCommit(t, other, "pushed-by-someone-else")
	originTipGit(t, other, "push", "-q", "origin", "automaton/prd-1")
	return sha
}

func originTipPass(t *testing.T, g MergeGitRunner, base string, apply bool) RemoteReapReport {
	t.Helper()
	rep, err := RemoteReapPass(context.Background(), g, base, []*PRD{reapTestPRD()}, time.Now().UTC(), 30, apply)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// docs/howto/automation-cleanup-passes.md, "Every deleted branch is backed up first":
// commits on origin that the backup would not keep are never deleted.
func TestRemoteReapKeepsABranchOriginHasMoreCommitsOn(t *testing.T) {
	for _, tc := range []struct {
		name         string
		fetch, apply bool
	}{
		{"not fetched, enabled pass", false, true},
		{"fetched, enabled pass", true, true},
		{"not fetched, report", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin, base, other := originTipRepos(t)
			extra := originTipPushElsewhere(t, other)
			if tc.fetch {
				originTipGit(t, base, "fetch", "-q", "origin")
			}
			rep := originTipPass(t, NewMergeGitRunner(), base, tc.apply)
			if len(rep.Reaped) != 0 || len(rep.Held) != 1 {
				t.Fatalf("reaped %+v held %+v, want the branch held", rep.Reaped, rep.Held)
			}
			if !strings.Contains(rep.Held[0].Reason, "origin has commits") {
				t.Fatalf("reason = %q", rep.Held[0].Reason)
			}
			if got := originTipGit(t, origin, "rev-parse", "refs/heads/automaton/prd-1"); got != extra {
				t.Fatalf("origin branch = %s, want %s", got, extra)
			}
		})
	}
}

// Same source: when the backup keeps everything origin has, the branch is still reaped.
func TestRemoteReapStillReapsWhenTheLocalTipHoldsOriginsCommits(t *testing.T) {
	for _, localAhead := range []bool{false, true} {
		origin, base, _ := originTipRepos(t)
		if localAhead {
			originTipGit(t, base, "checkout", "-q", "automaton/prd-1")
			more := originTipCommit(t, base, "more-local-work")
			originTipGit(t, base, "checkout", "-q", "main")
			originTipGit(t, base, "cherry-pick", more)
			originTipGit(t, base, "push", "-q", "origin", "main")
		}
		rep := originTipPass(t, NewMergeGitRunner(), base, true)
		if len(rep.Reaped) != 1 || len(rep.Held) != 0 {
			t.Fatalf("local ahead %v: reaped %+v held %+v, want the branch reaped", localAhead, rep.Reaped, rep.Held)
		}
		if left := originTipGit(t, origin, "for-each-ref", "refs/heads/automaton"); left != "" {
			t.Fatalf("local ahead %v: branch still on origin: %s", localAhead, left)
		}
	}
}
