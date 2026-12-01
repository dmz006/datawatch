package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type gatedOp struct {
	name string
	run  func(g *ProjectGit, otherURL string) error
}

func gatedOps() []gatedOp {
	return []gatedOp{
		{"tag", func(g *ProjectGit, _ string) error { return g.TagCheckpoint("post", "s1", "task") }},
		{"rollback forced", func(g *ProjectGit, _ string) error { return g.Rollback("s1", true) }},
		{"rollback unforced", func(g *ProjectGit, _ string) error { return g.Rollback("s1", false) }},
		{"push with an origin URL", func(g *ProjectGit, u string) error { return g.PushBranch("origin", "feat/x", u, "fake-token") }},
		{"push without an origin URL", func(g *ProjectGit, _ string) error { return g.PushBranch("origin", "feat/x", "", "") }},
		{"push work branch", func(g *ProjectGit, _ string) error { return g.PushWorkBranch("origin", "feat/x", "", "") }},
		{"push work branch with an origin URL", func(g *ProjectGit, u string) error {
			return g.PushWorkBranch("origin", "feat/x", u, "fake-token")
		}},
	}
}

func requireSameState(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s %s changed:\nbefore %q\nafter  %q", what, k, v, after[k])
		}
	}
}

func linkedTopLayout(t *testing.T, at string) subfolderLayout {
	t.Helper()
	main := newSubfolderLayout(t, t.TempDir())
	gitRunT(t, main.parent, "worktree", "add", "-q", "-b", "linked", at, "feat/x")
	subfolderWrite(t, filepath.Join(at, "parent.txt"), "dirty\n")
	return subfolderLayout{parent: at, child: filepath.Join(at, "child"), origin: main.origin, other: main.other}
}

func submoduleTopLayout(t *testing.T) subfolderLayout {
	t.Helper()
	src := newSubfolderLayout(t, t.TempDir())
	super := t.TempDir()
	gitRunT(t, super, "init", "-q", "-b", "main")
	gitRunT(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", src.parent, "module")
	module := filepath.Join(super, "module")
	gitRunT(t, module, "config", "user.email", "t@example.invalid")
	gitRunT(t, module, "config", "user.name", "t")
	gitRunT(t, module, "tag", "-f", "datawatch-pre-s1", "HEAD~1")
	gitRunT(t, module, "remote", "set-url", "origin", src.origin)
	subfolderWrite(t, filepath.Join(module, "parent.txt"), "dirty\n")
	return subfolderLayout{parent: module, child: filepath.Join(module, "child"), origin: src.origin, other: src.other}
}

func TestSubfolderBelowALinkedCopyOrSubmoduleTopIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(t *testing.T) subfolderLayout
	}{
		{"linked work copy", func(t *testing.T) subfolderLayout {
			return linkedTopLayout(t, filepath.Join(t.TempDir(), "wt"))
		}},
		{"submodule", submoduleTopLayout},
	} {
		for _, op := range gatedOps() {
			t.Run(c.name+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				l := c.make(t)
				subfolderWrite(t, filepath.Join(l.child, "new.txt"), "x\n")
				before := l.state(t)

				err := op.run(NewProjectGit(l.child), l.other)

				if err == nil || !strings.Contains(err.Error(), "is a subfolder of the repository at") {
					t.Errorf("got %v, want the subfolder refusal", err)
				}
				requireSameState(t, "repository", before, l.state(t))
			})
		}
	}
}

func TestRealTopsKeepTagRollbackAndPush(t *testing.T) {
	cloned := func(args ...string) func(t *testing.T, l subfolderLayout) string {
		return func(t *testing.T, l subfolderLayout) string {
			dir := filepath.Join(t.TempDir(), "clone")
			gitRunT(t, l.parent, append(append([]string{"clone", "-q"}, args...), "file://"+l.origin, dir)...)
			return dir
		}
	}
	for _, c := range []struct {
		name string
		home bool
		make func(t *testing.T, l subfolderLayout) string
	}{
		{"project top", false, func(_ *testing.T, l subfolderLayout) string { return l.parent }},
		{"home folder as the task folder", true, func(_ *testing.T, l subfolderLayout) string { return l.parent }},
		{"linked work copy", false, func(t *testing.T, l subfolderLayout) string {
			dir := filepath.Join(t.TempDir(), "task")
			gitRunT(t, l.parent, "worktree", "add", "-q", "-b", "automaton/x", dir, "main")
			return dir
		}},
		{"project profile clone", false, cloned("--depth", "1")},
		{"worker clone", false, cloned()},
		{"submodule top", false, func(t *testing.T, l subfolderLayout) string {
			super := t.TempDir()
			gitRunT(t, super, "init", "-q", "-b", "main")
			gitRunT(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", l.origin, "module")
			return filepath.Join(super, "module")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			subfolderTestEnv(t)
			parent := t.TempDir()
			if c.home {
				parent = os.Getenv("HOME")
			}
			l := newSubfolderLayout(t, parent)
			gitRunT(t, l.parent, "reset", "-q", "--hard")
			dir := c.make(t, l)
			gitRunT(t, dir, "config", "user.email", "t@example.invalid")
			gitRunT(t, dir, "config", "user.name", "t")
			gitRunT(t, dir, "config", "tag.gpgsign", "false")
			gitRunT(t, dir, "checkout", "-q", "-b", "feat/real")
			commit := func(msg string) string {
				gitRunT(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", msg)
				return subfolderOutput(t, dir, "rev-parse", "HEAD")
			}
			g := NewProjectGit(dir)

			start := commit("start")
			if err := g.TagCheckpoint("pre", "real", "task"); err != nil {
				t.Fatalf("tag pre: %v", err)
			}
			end := commit("work")
			if err := g.TagCheckpoint("post", "real", "task"); err != nil {
				t.Fatalf("tag post: %v", err)
			}
			for tag, want := range map[string]string{"datawatch-pre-real": start, "datawatch-post-real": end} {
				if got := subfolderOutput(t, dir, "rev-parse", tag+"^{commit}"); got != want {
					t.Errorf("%s at %q, want %q", tag, got, want)
				}
			}
			if err := g.PushBranch("origin", "feat/real", "", ""); err != nil {
				t.Fatalf("push to the configured origin: %v", err)
			}
			if err := g.PushWorkBranch("origin", "feat/real", l.other, "fake-token"); err != nil {
				t.Fatalf("push to a given origin: %v", err)
			}
			for _, remote := range []string{l.origin, l.other} {
				if got := subfolderOutput(t, remote, "rev-parse", "--verify", "refs/heads/feat/real"); got != end {
					t.Errorf("%s has %q, want %q", remote, got, end)
				}
			}
			if err := g.Rollback("real", false); err != nil {
				t.Fatalf("rollback: %v", err)
			}
			if got := subfolderOutput(t, dir, "rev-parse", "HEAD"); got != start {
				t.Errorf("HEAD after rollback %q, want %q", got, start)
			}
		})
	}
}

func TestGitCeilingKeepsASessionPushAwayFromARepositoryAbove(t *testing.T) {
	for _, op := range gatedOps() {
		if !strings.HasPrefix(op.name, "push") {
			continue
		}
		t.Run(op.name, func(t *testing.T) {
			subfolderTestEnv(t)
			l := newSubfolderLayout(t, os.Getenv("HOME"))
			t.Setenv("GIT_CEILING_DIRECTORIES", l.parent)
			before := l.stateAsWritten(t)
			if err := op.run(NewProjectGit(l.child), l.other); err == nil {
				t.Error("pushed from below the ceiling")
			}
			requireSameState(t, "repository", before, l.stateAsWritten(t))
		})
	}
}

func (l subfolderLayout) stateAsWritten(t *testing.T) map[string]string {
	t.Helper()
	ceiling := os.Getenv("GIT_CEILING_DIRECTORIES")
	if err := os.Unsetenv("GIT_CEILING_DIRECTORIES"); err != nil {
		t.Fatal(err)
	}
	defer t.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	return l.state(t)
}
