package git_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/git/hosttest"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)
	out, err := git.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func commitFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-q", "-m", "add "+name)
	return gitIn(t, dir, "rev-parse", "HEAD")
}

func project(t *testing.T) (bare string, target git.Target) {
	t.Helper()
	root := t.TempDir()
	bare, copyDir := filepath.Join(root, "remote.git"), filepath.Join(root, "copy")
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", bare)
	gitIn(t, root, "clone", "-q", bare, copyDir)
	gitIn(t, copyDir, "checkout", "-q", "-b", "main")
	commitFile(t, copyDir, "README", "start\n")
	gitIn(t, copyDir, "push", "-q", "origin", "main")
	return bare, git.Target{
		Host: git.GitHostConfig{Name: "stand-in", Kind: "github"},
		Repo: "owner/repo", Dir: copyDir, Remote: "origin",
	}
}

func workBranch(t *testing.T, dir, branch string) string {
	t.Helper()
	gitIn(t, dir, "checkout", "-q", "-b", branch, "main")
	commitFile(t, dir, branch+"-one", "one\n")
	tip := commitFile(t, dir, branch+"-two", "two\n")
	gitIn(t, dir, "checkout", "-q", "main")
	return tip
}

func opened(t *testing.T, h git.RepositoryHost, target git.Target, branch string) (git.PullRequest, string) {
	t.Helper()
	ctx := context.Background()
	tip := workBranch(t, target.Dir, branch)
	if res, err := h.PushBranch(ctx, target, branch, tip); err != nil || !res.Pushed {
		t.Fatalf("push: %+v, %v", res, err)
	}
	pr, err := h.OpenPullRequest(ctx, target, "main", branch, "title", "body")
	if err != nil || pr.ID == "" || pr.URL == "" {
		t.Fatalf("open: %+v, %v", pr, err)
	}
	return pr, tip
}

// Source: pull-request landing design, section 1 "The seven operations" and "What the stand-in host is".
func TestStandInHostPlaysEveryState(t *testing.T) {
	ctx := context.Background()

	t.Run("seven operations and no merge", func(t *testing.T) {
		typ := reflect.TypeOf((*git.RepositoryHost)(nil)).Elem()
		var got []string
		for i := 0; i < typ.NumMethod(); i++ {
			got = append(got, typ.Method(i).Name)
		}
		sort.Strings(got)
		want := []string{"ClosePullRequest", "DeleteBranch", "OpenPullRequest", "PushBranch", "ReadChecks", "ReadMerge", "ReadReview"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("operations = %v, want %v", got, want)
		}
	})

	t.Run("push accepted, then nothing to push", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		tip := workBranch(t, target.Dir, "work")
		res, err := h.PushBranch(ctx, target, "work", tip)
		if err != nil || !res.Pushed || res.RemoteTip != tip {
			t.Fatalf("push: %+v, %v", res, err)
		}
		res, err = h.PushBranch(ctx, target, "work", tip)
		if err != nil || !res.NothingToPush || res.RemoteTip != tip {
			t.Fatalf("second push: %+v, %v", res, err)
		}
	})

	t.Run("push refused as not fast-forward", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		tip := workBranch(t, target.Dir, "work")
		if _, err := h.PushBranch(ctx, target, "work", tip); err != nil {
			t.Fatal(err)
		}
		theirs := h.CommitOnBranch("work")
		gitIn(t, target.Dir, "checkout", "-q", "work")
		mine := commitFile(t, target.Dir, "mine", "mine\n")
		res, err := h.PushBranch(ctx, target, "work", mine)
		if err != nil || res.Pushed || res.Kind != git.PushFailNonFastForward || res.RemoteTip != theirs {
			t.Fatalf("push: %+v, %v", res, err)
		}
	})

	t.Run("push of the default branch or of a moved branch is refused", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		main := commitFile(t, target.Dir, "local", "local\n")
		res, err := h.PushBranch(ctx, target, "main", main)
		if err != nil || res.Pushed || res.Kind != git.PushFailProtected {
			t.Fatalf("default branch: %+v, %v", res, err)
		}
		tip := workBranch(t, target.Dir, "work")
		if _, err := h.PushBranch(ctx, target, "work", main); !errors.Is(err, git.ErrBranchMoved) {
			t.Fatalf("moved branch (tip %s): %v", tip, err)
		}
		if got := gitIn(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/main" {
			t.Fatalf("remote branches = %q", got)
		}
	})

	t.Run("push to a missing remote is a refusal, not an error", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		tip := workBranch(t, target.Dir, "work")
		target.Remote = "nowhere"
		res, err := h.PushBranch(ctx, target, "work", tip)
		if err != nil || res.Pushed || res.Kind != git.PushFailNoRemote {
			t.Fatalf("push: %+v, %v", res, err)
		}
	})

	t.Run("checks pending, success, failure", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		pr, _ := opened(t, h, target, "work")
		got, err := h.ReadChecks(ctx, target, pr.ID)
		if err != nil || got != (git.ChecksAnswer{State: git.ChecksPending}) {
			t.Fatalf("new pull request: %+v, %v", got, err)
		}
		for _, state := range []git.ChecksState{git.ChecksPending, git.ChecksSuccess, git.ChecksFailure} {
			want := git.ChecksAnswer{State: state, Count: 2}
			h.SetChecks(pr.ID, want)
			if got, err := h.ReadChecks(ctx, target, pr.ID); err != nil || got != want {
				t.Fatalf("checks: %+v, %v, want %+v", got, err, want)
			}
		}
	})

	t.Run("review states and whether it can merge", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		pr, _ := opened(t, h, target, "work")
		for _, want := range []git.ReviewAnswer{
			{Required: git.ReviewRequiredNo, State: git.ReviewNone, Mergeable: git.MergeableYes},
			{Required: git.ReviewRequiredYes, State: git.ReviewPending, Mergeable: git.MergeableYes},
			{Required: git.ReviewRequiredYes, State: git.ReviewApproved, Mergeable: git.MergeableYes},
			{Required: git.ReviewRequiredUnknown, State: git.ReviewChangesRequested, Mergeable: git.MergeableConflicts},
		} {
			h.SetReview(pr.ID, want)
			if got, err := h.ReadReview(ctx, target, pr.ID); err != nil || got != want {
				t.Fatalf("review: %+v, %v, want %+v", got, err, want)
			}
		}
	})

	for _, method := range []git.MergeMethod{git.MergeMethodCommit, git.MergeMethodSquash, git.MergeMethodRebase} {
		t.Run("merged by "+string(method), func(t *testing.T) {
			bare, target := project(t)
			h := hosttest.New(t, bare)
			pr, tip := opened(t, h, target, "work")
			got, err := h.ReadMerge(ctx, target, pr.ID)
			if err != nil || got != (git.MergeAnswer{State: git.PullRequestOpen}) {
				t.Fatalf("before merge: %+v, %v", got, err)
			}
			base := gitIn(t, bare, "rev-parse", "main")
			h.Merge(pr.ID, method)
			got, err = h.ReadMerge(ctx, target, pr.ID)
			if err != nil || got.State != git.PullRequestMerged || got.Method != method || got.Head != tip {
				t.Fatalf("after merge: %+v, %v", got, err)
			}
			if main := gitIn(t, bare, "rev-parse", "main"); main != got.MergeCommit {
				t.Fatalf("main = %s, merge commit = %s", main, got.MergeCommit)
			}
			files := gitIn(t, bare, "ls-tree", "--name-only", "main")
			if files != "README\nwork-one\nwork-two" {
				t.Fatalf("files on main = %q", files)
			}
			parents := strings.Fields(gitIn(t, bare, "log", "-1", "--format=%P", "main"))
			added := gitIn(t, bare, "rev-list", "--count", base+"..main")
			_, ancestorErr := git.Run(ctx, bare, "merge-base", "--is-ancestor", tip, "main")
			wantParents, wantAdded, wantAncestor := map[git.MergeMethod]int{git.MergeMethodCommit: 2, git.MergeMethodSquash: 1, git.MergeMethodRebase: 1}[method],
				map[git.MergeMethod]string{git.MergeMethodCommit: "3", git.MergeMethodSquash: "1", git.MergeMethodRebase: "2"}[method],
				method == git.MergeMethodCommit
			if len(parents) != wantParents || added != wantAdded || (ancestorErr == nil) != wantAncestor {
				t.Fatalf("parents %d, commits added %s, branch tip on main %v", len(parents), added, ancestorErr == nil)
			}
		})
	}

	t.Run("merged with a commit datawatch did not push", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		pr, tip := opened(t, h, target, "work")
		theirs := h.CommitOnBranch("work")
		h.Merge(pr.ID, git.MergeMethodSquash)
		got, err := h.ReadMerge(ctx, target, pr.ID)
		if err != nil || got.Head != theirs || got.Head == tip {
			t.Fatalf("head = %+v, %v", got, err)
		}
	})

	t.Run("closed without merge", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		pr, _ := opened(t, h, target, "work")
		got, err := h.ClosePullRequest(ctx, target, pr.ID)
		if err != nil || got.AlreadyClosed {
			t.Fatalf("close: %+v, %v", got, err)
		}
		got, err = h.ClosePullRequest(ctx, target, pr.ID)
		if err != nil || !got.AlreadyClosed {
			t.Fatalf("second close: %+v, %v", got, err)
		}
		if m, err := h.ReadMerge(ctx, target, pr.ID); err != nil || m != (git.MergeAnswer{State: git.PullRequestClosed}) {
			t.Fatalf("merge read: %+v, %v", m, err)
		}
	})

	t.Run("branch deleted, already gone, or moved", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		_, tip := opened(t, h, target, "work")
		theirs := h.CommitOnBranch("work")
		if _, err := h.DeleteBranch(ctx, target, "work", tip); !errors.Is(err, git.ErrBranchMoved) {
			t.Fatalf("delete of a moved branch: %v", err)
		}
		got, err := h.DeleteBranch(ctx, target, "work", theirs)
		if err != nil || got.AlreadyGone {
			t.Fatalf("delete: %+v, %v", got, err)
		}
		got, err = h.DeleteBranch(ctx, target, "work", theirs)
		if err != nil || !got.AlreadyGone {
			t.Fatalf("second delete: %+v, %v", got, err)
		}
	})

	t.Run("host unreachable on any call", func(t *testing.T) {
		bare, target := project(t)
		h := hosttest.New(t, bare)
		pr, tip := opened(t, h, target, "work")
		next := workBranch(t, target.Dir, "next")
		h.SetUnreachable(true)
		calls := map[string]func() error{
			"push":   func() error { _, err := h.PushBranch(ctx, target, "next", next); return err },
			"open":   func() error { _, err := h.OpenPullRequest(ctx, target, "main", "work", "t", "b"); return err },
			"checks": func() error { _, err := h.ReadChecks(ctx, target, pr.ID); return err },
			"review": func() error { _, err := h.ReadReview(ctx, target, pr.ID); return err },
			"merge":  func() error { _, err := h.ReadMerge(ctx, target, pr.ID); return err },
			"close":  func() error { _, err := h.ClosePullRequest(ctx, target, pr.ID); return err },
			"delete": func() error { _, err := h.DeleteBranch(ctx, target, "work", tip); return err },
		}
		for name, call := range calls {
			if err := call(); !errors.Is(err, git.ErrHostUnreachable) {
				t.Errorf("%s: %v", name, err)
			}
		}
		h.SetUnreachable(false)
		if m, err := h.ReadMerge(ctx, target, pr.ID); err != nil || m.State != git.PullRequestOpen {
			t.Fatalf("reachable again: %+v, %v", m, err)
		}
		if got := gitIn(t, bare, "for-each-ref", "--format=%(refname:short)", "refs/heads"); got != "main\nwork" {
			t.Fatalf("remote branches = %q", got)
		}
	})
}
