package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type subfolderLayout struct {
	parent, child, origin, other string
}

func subfolderTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func subfolderOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return string(out)
}

func subfolderWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newSubfolderLayout(t *testing.T, parent string) subfolderLayout {
	t.Helper()
	root := t.TempDir()
	l := subfolderLayout{
		parent: parent,
		child:  filepath.Join(parent, "child"),
		origin: filepath.Join(root, "origin.git"),
		other:  filepath.Join(root, "other.git"),
	}
	gitRunT(t, root, "init", "-q", "--bare", "-b", "main", l.origin)
	gitRunT(t, root, "init", "-q", "--bare", "-b", "main", l.other)
	gitRunT(t, parent, "init", "-q", "-b", "main")
	gitRunT(t, parent, "config", "user.email", "t@example.invalid")
	gitRunT(t, parent, "config", "user.name", "t")
	gitRunT(t, parent, "config", "commit.gpgsign", "false")
	gitRunT(t, parent, "config", "tag.gpgsign", "false")
	subfolderWrite(t, filepath.Join(parent, "parent.txt"), "one\n")
	subfolderWrite(t, filepath.Join(l.child, "child.txt"), "child\n")
	gitRunT(t, parent, "add", "parent.txt", "child/child.txt")
	gitRunT(t, parent, "commit", "-q", "-m", "one")
	gitRunT(t, parent, "tag", "datawatch-pre-s1")
	gitRunT(t, parent, "remote", "add", "origin", l.origin)
	gitRunT(t, parent, "push", "-q", "origin", "main")
	gitRunT(t, l.other, "fetch", "-q", l.origin, "main:main")
	gitRunT(t, parent, "checkout", "-q", "-b", "feat/x")
	subfolderWrite(t, filepath.Join(parent, "second.txt"), "two\n")
	gitRunT(t, parent, "add", "second.txt")
	gitRunT(t, parent, "commit", "-q", "-m", "two")
	subfolderWrite(t, filepath.Join(parent, "staged.txt"), "staged\n")
	gitRunT(t, parent, "add", "staged.txt")
	subfolderWrite(t, filepath.Join(parent, "parent.txt"), "dirty\n")
	return l
}

func (l subfolderLayout) state(t *testing.T) map[string]string {
	t.Helper()
	s := map[string]string{
		"HEAD":        subfolderOutput(t, l.parent, "rev-parse", "HEAD"),
		"refs":        subfolderOutput(t, l.parent, "for-each-ref"),
		"staged":      subfolderOutput(t, l.parent, "diff", "--cached", "--name-status"),
		"origin refs": subfolderOutput(t, l.origin, "for-each-ref"),
		"other refs":  subfolderOutput(t, l.other, "for-each-ref"),
	}
	for _, name := range []string{".git/config", "parent.txt", "second.txt", "staged.txt", "child/child.txt"} {
		b, err := os.ReadFile(filepath.Join(l.parent, name))
		if err != nil {
			s[name] = "unreadable: " + err.Error()
			continue
		}
		s[name] = string(b)
	}
	return s
}

func TestSubfolderNeverTagsRollsBackOrPushesTheParent(t *testing.T) {
	ops := []struct {
		name string
		run  func(g *ProjectGit, l subfolderLayout) error
	}{
		{"tag pre", func(g *ProjectGit, _ subfolderLayout) error { return g.TagCheckpoint("pre", "s1", "task") }},
		{"tag post", func(g *ProjectGit, _ subfolderLayout) error { return g.TagCheckpoint("post", "s1", "task") }},
		{"rollback forced", func(g *ProjectGit, _ subfolderLayout) error { return g.Rollback("s1", true) }},
		{"rollback unforced", func(g *ProjectGit, _ subfolderLayout) error { return g.Rollback("s1", false) }},
		{"rollback without a tag", func(g *ProjectGit, _ subfolderLayout) error { return g.Rollback("no-such", true) }},
		{"push with an origin URL", func(g *ProjectGit, l subfolderLayout) error {
			return g.PushBranch("origin", "feat/x", l.other, "fake-token")
		}},
		{"push without an origin URL", func(g *ProjectGit, _ subfolderLayout) error { return g.PushBranch("origin", "feat/x", "", "") }},
		{"push work branch", func(g *ProjectGit, _ subfolderLayout) error { return g.PushWorkBranch("origin", "feat/x", "", "") }},
		{"push work branch with an origin URL", func(g *ProjectGit, l subfolderLayout) error {
			return g.PushWorkBranch("origin", "feat/x", l.other, "fake-token")
		}},
	}
	for _, homeParent := range []bool{false, true} {
		where := "ordinary parent"
		if homeParent {
			where = "home folder parent"
		}
		for _, op := range ops {
			t.Run(where+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				parent := t.TempDir()
				if homeParent {
					parent = os.Getenv("HOME")
				}
				l := newSubfolderLayout(t, parent)
				before := l.state(t)

				err := op.run(NewProjectGit(l.child), l)

				if err == nil {
					t.Error("not refused")
				} else {
					child, rerr := filepath.EvalSymlinks(l.child)
					if rerr != nil {
						t.Fatal(rerr)
					}
					for _, want := range []string{"subfolder", child} {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("error %q does not name %q", err, want)
						}
					}
					if !strings.Contains(strings.ReplaceAll(err.Error(), child, ""), filepath.Dir(child)) {
						t.Errorf("error %q does not name the repository top %q", err, filepath.Dir(child))
					}
					wantOp := strings.Fields(op.name)[0]
					if !strings.Contains(err.Error(), wantOp) {
						t.Errorf("error %q does not name the operation %q", err, wantOp)
					}
				}
				after := l.state(t)
				for k, v := range before {
					if after[k] != v {
						t.Errorf("parent %s changed:\nbefore %q\nafter  %q", k, v, after[k])
					}
				}
			})
		}
	}
}

// Inside .git the old repository check says yes, but the folder cannot be
// classified, so nothing may run.
func TestUnclassifiableFolderInsideARepositoryIsRefused(t *testing.T) {
	for _, op := range []struct {
		name string
		run  func(g *ProjectGit) error
	}{
		{"tag checkpoint", func(g *ProjectGit) error { return g.TagCheckpoint("pre", "s1", "task") }},
		{"rollback", func(g *ProjectGit) error { return g.Rollback("s1", true) }},
		{"push", func(g *ProjectGit) error { return g.PushBranch("origin", "feat/x", "", "") }},
	} {
		t.Run(op.name, func(t *testing.T) {
			subfolderTestEnv(t)
			l := newSubfolderLayout(t, t.TempDir())
			before := l.state(t)
			err := op.run(NewProjectGit(filepath.Join(l.parent, ".git")))
			if err == nil || !strings.Contains(err.Error(), op.name+" refused: cannot tell") {
				t.Errorf("got %v, want a cannot-tell refusal naming %q", err, op.name)
			}
			after := l.state(t)
			for k, v := range before {
				if after[k] != v {
					t.Errorf("parent %s changed:\nbefore %q\nafter  %q", k, v, after[k])
				}
			}
		})
	}
}

func TestOwnTopAndGitFileFoldersKeepTagAndRollback(t *testing.T) {
	subfolderTestEnv(t)
	l := newSubfolderLayout(t, t.TempDir())
	nested := filepath.Join(l.parent, "nested")
	subfolderWrite(t, filepath.Join(nested, "seed.txt"), "seed\n")
	gitRunT(t, nested, "init", "-q", "-b", "main")
	gitRunT(t, nested, "config", "user.email", "t@example.invalid")
	gitRunT(t, nested, "config", "user.name", "t")
	gitRunT(t, nested, "add", "seed.txt")
	gitRunT(t, nested, "commit", "-q", "-m", "seed")
	linked := filepath.Join(t.TempDir(), "linked")
	gitRunT(t, l.parent, "worktree", "add", "-q", "-b", "linked", linked, "main")

	own := newSubfolderLayout(t, t.TempDir())
	for _, c := range []struct{ name, dir, id string }{
		{"own top", own.parent, "own"},
		{"nested own repository", nested, "nested"},
		{"linked worktree top", linked, "linked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := NewProjectGit(c.dir)
			head := subfolderOutput(t, c.dir, "rev-parse", "HEAD")
			for _, kind := range []string{"pre", "post"} {
				if err := g.TagCheckpoint(kind, c.id, "task"); err != nil {
					t.Fatalf("tag %s: %v", kind, err)
				}
				if got := subfolderOutput(t, c.dir, "rev-parse", "datawatch-"+kind+"-"+c.id+"^{commit}"); got != head {
					t.Errorf("tag %s at %q, want %q", kind, got, head)
				}
			}
			gitRunT(t, c.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "later")
			if err := g.Rollback(c.id, true); err != nil {
				t.Fatalf("rollback: %v", err)
			}
			if got := subfolderOutput(t, c.dir, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD after rollback %q, want %q", got, head)
			}
		})
	}

	t.Run("child of a linked worktree", func(t *testing.T) {
		g := NewProjectGit(filepath.Join(linked, "child"))
		if err := g.TagCheckpoint("pre", "linked-child", "task"); err != nil {
			t.Fatalf("tag: %v", err)
		}
		subfolderOutput(t, linked, "rev-parse", "--verify", "datawatch-pre-linked-child")
	})
}
