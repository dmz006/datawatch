// Package hosttest is a scripted git.RepositoryHost for tests, over a local bare repository.
package hosttest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/git"
)

var _ git.RepositoryHost = (*Host)(nil)

// Host plays the repository host; pushes and deletes are real git against the bare repository.
type Host struct {
	tb   testing.TB
	work string // the host's own checkout, where it commits and merges

	mu          sync.Mutex
	unreachable bool
	prs         map[string]*pullRequest
}

type pullRequest struct {
	base, head string
	checks     git.ChecksAnswer
	review     git.ReviewAnswer
	merge      git.MergeAnswer
}

// New returns a host for the bare repository, which is the remote of the project under test.
func New(tb testing.TB, bare string) *Host {
	tb.Helper()
	h := &Host{tb: tb, work: tb.TempDir(), prs: map[string]*pullRequest{}}
	h.must("clone", "-q", bare, ".")
	return h
}

// SetUnreachable makes every host call fail with git.ErrHostUnreachable until set back.
func (h *Host) SetUnreachable(down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unreachable = down
}

// SetChecks scripts what the checks read of pull request id answers.
func (h *Host) SetChecks(id string, a git.ChecksAnswer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scripted(id).checks = a
}

// SetReview scripts what the review read of pull request id answers.
func (h *Host) SetReview(id string, a git.ReviewAnswer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scripted(id).review = a
}

// CommitOnBranch adds a commit to a branch of the remote, as someone else would, and returns its id.
func (h *Host) CommitOnBranch(branch string) string {
	h.tb.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.must("fetch", "-q", "origin")
	h.must("checkout", "-q", "--detach", "origin/"+branch)
	h.must("commit", "-q", "--allow-empty", "-m", "commit made on the host")
	h.must("push", "-q", "origin", "HEAD:refs/heads/"+branch)
	return h.must("rev-parse", "HEAD")
}

// Merge merges pull request id the way a person on the host would, onto the base branch of the remote.
func (h *Host) Merge(id string, method git.MergeMethod) {
	h.tb.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	pr := h.scripted(id)
	if pr.merge.State != git.PullRequestOpen {
		h.tb.Fatalf("hosttest: pull request %s is %s", id, pr.merge.State)
	}
	h.must("fetch", "-q", "origin")
	base := "origin/" + pr.base
	head := h.must("rev-parse", "origin/"+pr.head)
	message := "Merge pull request " + id
	h.must("checkout", "-q", "--detach", base)
	switch method {
	case git.MergeMethodCommit:
		h.must("merge", "-q", "--no-ff", "-m", message, head)
	case git.MergeMethodSquash:
		h.must("merge", "-q", "--squash", head)
		h.must("commit", "-q", "--allow-empty", "-m", message)
	case git.MergeMethodRebase:
		h.must("checkout", "-q", "--detach", head)
		h.must("rebase", "-q", "--force-rebase", base)
	default:
		h.tb.Fatalf("hosttest: cannot merge by %q", method)
	}
	commit := h.must("rev-parse", "HEAD")
	h.must("push", "-q", "origin", "HEAD:refs/heads/"+pr.base)
	pr.merge = git.MergeAnswer{State: git.PullRequestMerged, MergeCommit: commit, Method: method, Head: head}
}

// PushBranch implements git.RepositoryHost.
func (h *Host) PushBranch(ctx context.Context, t git.Target, branch, expectedTip string) (git.PushAnswer, error) {
	if h.down() {
		return git.PushAnswer{}, git.ErrHostUnreachable
	}
	local, err := run(ctx, t.Dir, "rev-parse", "--verify", "refs/heads/"+branch)
	if err != nil {
		return git.PushAnswer{}, err
	}
	if local != expectedTip {
		return git.PushAnswer{}, git.ErrBranchMoved
	}
	answer := git.PushAnswer{PushResult: git.PushWorkBranch(ctx, t.Dir, t.Remote, branch)}
	answer.RemoteTip, err = remoteTip(ctx, t, branch)
	return answer, err
}

// OpenPullRequest implements git.RepositoryHost.
func (h *Host) OpenPullRequest(ctx context.Context, t git.Target, base, head, _, _ string) (git.PullRequest, error) {
	if h.down() {
		return git.PullRequest{}, git.ErrHostUnreachable
	}
	for _, branch := range []string{base, head} {
		tip, err := remoteTip(ctx, t, branch)
		if err != nil {
			return git.PullRequest{}, err
		}
		if tip == "" {
			return git.PullRequest{}, fmt.Errorf("hosttest: the remote has no branch %q", branch)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	id := strconv.Itoa(len(h.prs) + 1)
	h.prs[id] = &pullRequest{
		base:   base,
		head:   head,
		checks: git.ChecksAnswer{State: git.ChecksPending},
		review: git.ReviewAnswer{Required: git.ReviewRequiredUnknown, State: git.ReviewNone, Mergeable: git.MergeableUnknown},
		merge:  git.MergeAnswer{State: git.PullRequestOpen},
	}
	return git.PullRequest{ID: id, URL: "https://host.invalid/" + t.Repo + "/pull/" + id}, nil
}

// ReadChecks implements git.RepositoryHost.
func (h *Host) ReadChecks(_ context.Context, _ git.Target, id string) (git.ChecksAnswer, error) {
	pr, err := h.read(id)
	return pr.checks, err
}

// ReadReview implements git.RepositoryHost.
func (h *Host) ReadReview(_ context.Context, _ git.Target, id string) (git.ReviewAnswer, error) {
	pr, err := h.read(id)
	return pr.review, err
}

// ReadMerge implements git.RepositoryHost.
func (h *Host) ReadMerge(_ context.Context, _ git.Target, id string) (git.MergeAnswer, error) {
	pr, err := h.read(id)
	return pr.merge, err
}

// ClosePullRequest implements git.RepositoryHost.
func (h *Host) ClosePullRequest(_ context.Context, _ git.Target, id string) (git.CloseAnswer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pr, err := h.find(id)
	if err != nil {
		return git.CloseAnswer{}, err
	}
	switch pr.merge.State {
	case git.PullRequestClosed:
		return git.CloseAnswer{AlreadyClosed: true}, nil
	case git.PullRequestMerged:
		return git.CloseAnswer{}, errors.New("hosttest: a merged pull request cannot be closed")
	}
	pr.merge.State = git.PullRequestClosed
	return git.CloseAnswer{}, nil
}

// DeleteBranch implements git.RepositoryHost.
func (h *Host) DeleteBranch(ctx context.Context, t git.Target, branch, expectedTip string) (git.DeleteAnswer, error) {
	if h.down() {
		return git.DeleteAnswer{}, git.ErrHostUnreachable
	}
	tip, err := remoteTip(ctx, t, branch)
	switch {
	case err != nil:
		return git.DeleteAnswer{}, err
	case tip == "":
		return git.DeleteAnswer{AlreadyGone: true}, nil
	case tip != expectedTip:
		return git.DeleteAnswer{}, git.ErrBranchMoved
	}
	_, err = run(ctx, t.Dir, "push", "-q", t.Remote, "--delete", "refs/heads/"+branch)
	return git.DeleteAnswer{}, err
}

func (h *Host) down() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.unreachable
}

func (h *Host) find(id string) (*pullRequest, error) {
	if h.unreachable {
		return nil, git.ErrHostUnreachable
	}
	pr, ok := h.prs[id]
	if !ok {
		return nil, fmt.Errorf("hosttest: no pull request %q", id)
	}
	return pr, nil
}

func (h *Host) read(id string) (pullRequest, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pr, err := h.find(id)
	if err != nil {
		return pullRequest{}, err
	}
	return *pr, nil
}

// scripted ignores unreachability: it is the test setting the host's state, not a call to the host.
func (h *Host) scripted(id string) *pullRequest {
	h.tb.Helper()
	pr, ok := h.prs[id]
	if !ok {
		h.tb.Fatalf("hosttest: no pull request %q", id)
	}
	return pr
}

func (h *Host) must(args ...string) string {
	h.tb.Helper()
	out, err := run(context.Background(), h.work, args...)
	if err != nil {
		h.tb.Fatal(err)
	}
	return out
}

func remoteTip(ctx context.Context, t git.Target, branch string) (string, error) {
	if err := git.CheckRemoteName(t.Remote); err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	out, err := run(ctx, t.Dir, "ls-remote", t.Remote, ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if id, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return id, nil
		}
	}
	return "", nil
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd, done := git.Command(ctx, append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	defer done()
	cmd.Dir = dir
	// A committer of its own makes a rebase merge write new commit ids, as a real host does.
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=stand-in host", "GIT_AUTHOR_EMAIL=host@example.invalid",
		"GIT_COMMITTER_NAME=stand-in host", "GIT_COMMITTER_EMAIL=host@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
