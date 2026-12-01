package session

import (
	"os"
	"os/exec"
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

func datedLayout(t *testing.T, dir, date string) subfolderLayout {
	t.Helper()
	t.Setenv("GIT_COMMITTER_DATE", date)
	t.Setenv("GIT_AUTHOR_DATE", date)
	l := newSubfolderLayout(t, dir)
	for _, k := range []string{"GIT_COMMITTER_DATE", "GIT_AUTHOR_DATE"} {
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func requireSameState(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s %s changed:\nbefore %q\nafter  %q", what, k, v, after[k])
		}
	}
}

func runWithEnv(t *testing.T, set map[string]string, run func() error) error {
	t.Helper()
	for k, v := range set {
		t.Setenv(k, v)
	}
	err := run()
	for k := range set {
		if uerr := os.Unsetenv(k); uerr != nil {
			t.Fatal(uerr)
		}
	}
	return err
}

func redirectingEnvs() []struct {
	name string
	set  func(victim, own subfolderLayout) map[string]string
} {
	gitDir := func(l subfolderLayout) string { return filepath.Join(l.parent, ".git") }
	one := func(k string, v func(subfolderLayout) string) func(a, b subfolderLayout) map[string]string {
		return func(victim, _ subfolderLayout) map[string]string { return map[string]string{k: v(victim)} }
	}
	return []struct {
		name string
		set  func(victim, own subfolderLayout) map[string]string
	}{
		{"GIT_DIR", one("GIT_DIR", gitDir)},
		{"GIT_DIR and GIT_WORK_TREE", func(v, _ subfolderLayout) map[string]string {
			return map[string]string{"GIT_DIR": gitDir(v), "GIT_WORK_TREE": v.parent}
		}},
		{"GIT_WORK_TREE", one("GIT_WORK_TREE", func(l subfolderLayout) string { return l.parent })},
		{"GIT_COMMON_DIR", one("GIT_COMMON_DIR", gitDir)},
		{"GIT_INDEX_FILE", one("GIT_INDEX_FILE", func(l subfolderLayout) string { return filepath.Join(gitDir(l), "index") })},
		{"GIT_OBJECT_DIRECTORY", one("GIT_OBJECT_DIRECTORY", func(l subfolderLayout) string { return filepath.Join(gitDir(l), "objects") })},
		{"GIT_NAMESPACE", one("GIT_NAMESPACE", func(subfolderLayout) string { return "decoy" })},
		{"GIT_CONFIG", one("GIT_CONFIG", func(l subfolderLayout) string { return filepath.Join(gitDir(l), "config") })},
		{"GIT_CONFIG_COUNT", func(v, o subfolderLayout) map[string]string {
			return map[string]string{"GIT_CONFIG_COUNT": "2",
				"GIT_CONFIG_KEY_0": "url." + v.origin + ".insteadOf", "GIT_CONFIG_VALUE_0": o.origin,
				"GIT_CONFIG_KEY_1": "url." + v.other + ".insteadOf", "GIT_CONFIG_VALUE_1": o.other}
		}},
		{"GIT_CONFIG_PARAMETERS", func(v, o subfolderLayout) map[string]string {
			return map[string]string{"GIT_CONFIG_PARAMETERS": "'url." + v.origin + ".insteadOf'='" + o.origin + "' 'url." + v.other + ".insteadOf'='" + o.other + "'"}
		}},
	}
}

func TestGatedGitAtOwnTopIgnoresInheritedRepositoryVariables(t *testing.T) {
	for _, env := range redirectingEnvs() {
		for _, op := range gatedOps() {
			t.Run(env.name+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				victim := datedLayout(t, t.TempDir(), "2001-01-01T00:00:00Z")
				own := datedLayout(t, t.TempDir(), "2002-02-02T00:00:00Z")
				unforced := op.name == "rollback unforced"
				if unforced {
					gitRunT(t, victim.parent, "reset", "-q")
					gitRunT(t, victim.parent, "checkout", "-q", "--", ".")
					gitRunT(t, victim.parent, "clean", "-fdq")
				}
				victimBefore, ownBefore := victim.state(t), own.state(t)
				head := subfolderOutput(t, own.parent, "rev-parse", "HEAD")
				tagged := subfolderOutput(t, own.parent, "rev-parse", "datawatch-pre-s1^{commit}")

				err := runWithEnv(t, env.set(victim, own), func() error {
					return op.run(NewProjectGit(own.parent), own.other)
				})

				requireSameState(t, "victim", victimBefore, victim.state(t))
				switch {
				case unforced:
					if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
						t.Errorf("got %v, want the uncommitted-changes refusal", err)
					}
					requireSameState(t, "own", ownBefore, own.state(t))
				case err != nil:
					t.Fatalf("at its own top: %v", err)
				case op.name == "tag":
					if got := subfolderOutput(t, own.parent, "rev-parse", "datawatch-post-s1^{commit}"); got != head {
						t.Errorf("own tag at %q, want %q", got, head)
					}
				case op.name == "rollback forced":
					if got := subfolderOutput(t, own.parent, "rev-parse", "HEAD"); got != tagged {
						t.Errorf("own HEAD %q, want %q", got, tagged)
					}
				default:
					remote := own.origin
					if strings.Contains(op.name, "with an origin URL") {
						remote = own.other
					}
					if got := subfolderOutput(t, remote, "rev-parse", "--verify", "refs/heads/feat/x"); got != head {
						t.Errorf("own remote branch %q, want %q", got, head)
					}
					if got := subfolderOutput(t, own.parent, "config", "--local", "remote.origin.url"); got != own.origin+"\n" {
						t.Errorf("own origin address %q, want it restored to %q", got, own.origin)
					}
					if got := subfolderOutput(t, own.parent, "config", "--local", "branch.feat/x.remote"); got != "origin\n" {
						t.Errorf("own upstream remote %q, want origin", got)
					}
				}
			})
		}
	}
}

func TestGatedGitOutsideAnOwnTopCannotBeSentToAnotherRepository(t *testing.T) {
	for _, env := range redirectingEnvs() {
		for _, where := range []string{"no repository", "subfolder"} {
			for _, op := range gatedOps() {
				t.Run(env.name+"/"+where+"/"+op.name, func(t *testing.T) {
					subfolderTestEnv(t)
					victim := datedLayout(t, t.TempDir(), "2001-01-01T00:00:00Z")
					own := datedLayout(t, t.TempDir(), "2002-02-02T00:00:00Z")
					gitRunT(t, victim.parent, "reset", "-q")
					gitRunT(t, victim.parent, "checkout", "-q", "--", ".")
					gitRunT(t, victim.parent, "clean", "-fdq")
					ask := own.child
					if where == "no repository" {
						ask = t.TempDir()
					}
					victimBefore, ownBefore := victim.state(t), own.state(t)

					err := runWithEnv(t, env.set(victim, own), func() error {
						return op.run(NewProjectGit(ask), own.other)
					})

					requireSameState(t, "victim", victimBefore, victim.state(t))
					requireSameState(t, "own", ownBefore, own.state(t))
					if where == "subfolder" && err == nil {
						t.Error("not refused")
					}
				})
			}
		}
	}
}

func requireRefusedAndUnchanged(t *testing.T, l subfolderLayout, ask string, op gatedOp, wants ...string) {
	t.Helper()
	before := l.state(t)
	err := op.run(NewProjectGit(ask), l.other)
	if err == nil {
		t.Error("not refused")
	} else {
		for _, want := range append([]string{"refused"}, wants...) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not say %q", err, want)
			}
		}
	}
	requireSameState(t, "repository", before, l.state(t))
}

func bareLayout(t *testing.T) subfolderLayout {
	t.Helper()
	src := newSubfolderLayout(t, t.TempDir())
	bare := filepath.Join(t.TempDir(), "proj.git")
	gitRunT(t, src.parent, "clone", "-q", "--bare", src.parent, bare)
	gitRunT(t, bare, "remote", "set-url", "origin", src.origin)
	gitRunT(t, bare, "config", "user.email", "t@example.invalid")
	gitRunT(t, bare, "config", "user.name", "t")
	return subfolderLayout{parent: bare, child: filepath.Join(bare, "work", "deep"), origin: src.origin, other: src.other}
}

func bareState(t *testing.T, l subfolderLayout) map[string]string {
	t.Helper()
	config, err := os.ReadFile(filepath.Join(l.parent, "config"))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"config":      string(config),
		"refs":        subfolderOutput(t, l.parent, "for-each-ref"),
		"origin refs": subfolderOutput(t, l.origin, "for-each-ref"),
		"other refs":  subfolderOutput(t, l.other, "for-each-ref"),
	}
}

func TestSubfolderOfABareRepositoryNeverTagsOrPushes(t *testing.T) {
	for _, sub := range []string{"work/deep", "refs"} {
		for _, op := range gatedOps() {
			t.Run(sub+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				l := bareLayout(t)
				if err := os.MkdirAll(l.child, 0o700); err != nil {
					t.Fatal(err)
				}
				before := bareState(t, l)
				err := op.run(NewProjectGit(filepath.Join(l.parent, filepath.FromSlash(sub))), l.other)
				if err == nil || !strings.Contains(err.Error(), "is a subfolder of the repository") {
					t.Errorf("got %v, want the subfolder refusal", err)
				}
				requireSameState(t, "bare repository", before, bareState(t, l))
			})
		}
	}
}

func TestBareRepositoryTopKeepsTagAndPush(t *testing.T) {
	subfolderTestEnv(t)
	l := bareLayout(t)
	g := NewProjectGit(l.parent)
	if err := g.TagCheckpoint("post", "s1", "task"); err != nil {
		t.Fatalf("tag: %v", err)
	}
	subfolderOutput(t, l.parent, "rev-parse", "--verify", "datawatch-post-s1")
	if err := g.PushBranch("origin", "feat/x", "", ""); err != nil {
		t.Fatalf("push: %v", err)
	}
	subfolderOutput(t, l.origin, "rev-parse", "--verify", "refs/heads/feat/x")
}

func linkedParentLayout(t *testing.T, at string) subfolderLayout {
	t.Helper()
	main := newSubfolderLayout(t, t.TempDir())
	gitRunT(t, main.parent, "worktree", "add", "-q", "-b", "linked", at, "feat/x")
	l := subfolderLayout{parent: at, child: filepath.Join(at, "child"), origin: main.origin, other: main.other}
	subfolderWrite(t, filepath.Join(at, "parent.txt"), "dirty\n")
	return l
}

func separateGitDirLayout(t *testing.T, at string) (subfolderLayout, string) {
	t.Helper()
	l := newSubfolderLayout(t, at)
	store := filepath.Join(t.TempDir(), "store.git")
	gitRunT(t, at, "init", "-q", "--separate-git-dir="+store)
	return l, store
}

func TestPlantedGitPointerToAParentIsRefused(t *testing.T) {
	gitFile := func(t *testing.T, child, target string) {
		subfolderWrite(t, filepath.Join(child, ".git"), "gitdir: "+target+"\n")
	}
	linkedGitDir := func(t *testing.T, l subfolderLayout) string {
		return strings.TrimSpace(subfolderOutput(t, l.parent, "rev-parse", "--absolute-git-dir"))
	}
	for _, c := range []struct {
		name string
		make func(t *testing.T) (subfolderLayout, string)
	}{
		{"relative .git file", func(t *testing.T) (subfolderLayout, string) {
			l := newSubfolderLayout(t, t.TempDir())
			gitFile(t, l.child, "../.git")
			return l, l.child
		}},
		{"absolute .git file", func(t *testing.T) (subfolderLayout, string) {
			l := newSubfolderLayout(t, t.TempDir())
			gitFile(t, l.child, filepath.Join(l.parent, ".git"))
			return l, l.child
		}},
		{".git symlink", func(t *testing.T) (subfolderLayout, string) {
			l := newSubfolderLayout(t, t.TempDir())
			if err := os.Symlink("../.git", filepath.Join(l.child, ".git")); err != nil {
				t.Fatal(err)
			}
			return l, l.child
		}},
		{"below the planted folder", func(t *testing.T) (subfolderLayout, string) {
			l := newSubfolderLayout(t, t.TempDir())
			gitFile(t, l.child, "../.git")
			deeper := filepath.Join(l.child, "deeper")
			subfolderWrite(t, filepath.Join(deeper, "x"), "x\n")
			return l, deeper
		}},
		{"grandparent's git folder", func(t *testing.T) (subfolderLayout, string) {
			l := newSubfolderLayout(t, t.TempDir())
			deep := filepath.Join(l.child, "a", "b")
			subfolderWrite(t, filepath.Join(deep, "x"), "x\n")
			gitFile(t, deep, "../../../.git")
			return l, deep
		}},
		{"parent with a separate git folder", func(t *testing.T) (subfolderLayout, string) {
			l, store := separateGitDirLayout(t, t.TempDir())
			gitFile(t, l.child, store)
			return l, l.child
		}},
		{"linked worktree parent, its own git folder", func(t *testing.T) (subfolderLayout, string) {
			l := linkedParentLayout(t, filepath.Join(t.TempDir(), "wt"))
			subfolderWrite(t, filepath.Join(l.child, "x"), "x\n")
			gitFile(t, l.child, linkedGitDir(t, l))
			return l, l.child
		}},
		{"linked worktree parent, the shared git folder", func(t *testing.T) (subfolderLayout, string) {
			l := linkedParentLayout(t, filepath.Join(t.TempDir(), "wt"))
			subfolderWrite(t, filepath.Join(l.child, "x"), "x\n")
			gitFile(t, l.child, filepath.Dir(filepath.Dir(linkedGitDir(t, l))))
			return l, l.child
		}},
	} {
		for _, op := range gatedOps() {
			t.Run(c.name+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				l, ask := c.make(t)
				requireRefusedAndUnchanged(t, l, ask, op, "above it")
			})
		}
	}
}

func TestHomeFolderParentReachedThroughAGitFileIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(t *testing.T) subfolderLayout
	}{
		{"separate git folder", func(t *testing.T) subfolderLayout {
			l, _ := separateGitDirLayout(t, os.Getenv("HOME"))
			return l
		}},
		{"separate git folder, HOME is a link", func(t *testing.T) subfolderLayout {
			real := t.TempDir()
			alias := filepath.Join(t.TempDir(), "home")
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", alias)
			l, _ := separateGitDirLayout(t, real)
			return l
		}},
		{"linked worktree", func(t *testing.T) subfolderLayout {
			at := filepath.Join(t.TempDir(), "home")
			t.Setenv("HOME", at)
			l := linkedParentLayout(t, at)
			subfolderWrite(t, filepath.Join(l.child, "x"), "x\n")
			return l
		}},
		{"submodule", func(t *testing.T) subfolderLayout {
			src := newSubfolderLayout(t, t.TempDir())
			super := t.TempDir()
			gitRunT(t, super, "init", "-q", "-b", "main")
			gitRunT(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", src.parent, "home")
			home := filepath.Join(super, "home")
			t.Setenv("HOME", home)
			gitRunT(t, home, "config", "user.email", "t@example.invalid")
			gitRunT(t, home, "config", "user.name", "t")
			gitRunT(t, home, "tag", "-f", "datawatch-pre-s1", "HEAD~1")
			gitRunT(t, home, "remote", "set-url", "origin", src.origin)
			subfolderWrite(t, filepath.Join(home, "parent.txt"), "dirty\n")
			return subfolderLayout{parent: home, child: filepath.Join(home, "child"), origin: src.origin, other: src.other}
		}},
	} {
		for _, op := range gatedOps() {
			t.Run(c.name+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				l := c.make(t)
				requireRefusedAndUnchanged(t, l, l.child, op, "home folder")
			})
		}
	}
}

func TestSubfolderBelowAGitFileIsRefusedWhenTheHomeFolderIsUnknown(t *testing.T) {
	for _, home := range []string{"", "/nonexistent-home"} {
		for _, op := range gatedOps() {
			t.Run(home+"/"+op.name, func(t *testing.T) {
				subfolderTestEnv(t)
				l := linkedParentLayout(t, filepath.Join(t.TempDir(), "wt"))
				subfolderWrite(t, filepath.Join(l.child, "x"), "x\n")
				t.Setenv("HOME", home)
				requireRefusedAndUnchanged(t, l, l.child, op, "cannot tell")
			})
		}
	}
}

// Real git cannot be made to fail one step on demand, so a stand-in does.
func failGit(t *testing.T, prefix string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in '" + prefix + "'*) echo shim-failed >&2; exit 1;; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestGatedGitFailuresAreReported(t *testing.T) {
	ops := map[string]gatedOp{}
	for _, op := range gatedOps() {
		ops[op.name] = op
	}
	for _, c := range []struct{ fails, op, want string }{
		{"tag -f", "tag", "shim-failed"},
		{"rev-parse --verify datawatch-pre-s1", "rollback forced", "pre-session tag not found"},
		{"reset --hard", "rollback forced", "shim-failed"},
		{"remote set-url", "push with an origin URL", "set credential URL"},
	} {
		t.Run(c.fails, func(t *testing.T) {
			subfolderTestEnv(t)
			l := newSubfolderLayout(t, t.TempDir())
			before := l.state(t)
			failGit(t, c.fails)
			err := ops[c.op].run(NewProjectGit(l.parent), l.other)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error saying %q", err, c.want)
			}
			requireSameState(t, "repository", before, l.state(t))
		})
	}
}

func TestOwnRepoGitRefusesUnsafeArguments(t *testing.T) {
	subfolderTestEnv(t)
	l := newSubfolderLayout(t, t.TempDir())
	if _, err := runOwnRepoGit(l.parent, "", []string{"tag"}, "--delete"); err == nil || !strings.Contains(err.Error(), "operand") {
		t.Errorf("an operand that reads as an option: %v", err)
	}
	if _, err := runOwnRepoGit(l.parent, "", []string{"tag\x00"}); err == nil || !strings.Contains(err.Error(), "invalid git argument") {
		t.Errorf("a NUL in a fixed argument: %v", err)
	}
}

func TestRollbackLooksForTheTagInItsOwnRepository(t *testing.T) {
	subfolderTestEnv(t)
	victim := datedLayout(t, t.TempDir(), "2001-01-01T00:00:00Z")
	own := datedLayout(t, t.TempDir(), "2002-02-02T00:00:00Z")
	gitRunT(t, victim.parent, "tag", "-d", "datawatch-pre-s1")
	before := victim.state(t)
	tagged := subfolderOutput(t, own.parent, "rev-parse", "datawatch-pre-s1^{commit}")

	err := runWithEnv(t, map[string]string{"GIT_DIR": filepath.Join(victim.parent, ".git")}, func() error {
		return NewProjectGit(own.parent).Rollback("s1", true)
	})

	if err != nil {
		t.Fatalf("rollback at its own top: %v", err)
	}
	if got := subfolderOutput(t, own.parent, "rev-parse", "HEAD"); got != tagged {
		t.Errorf("own HEAD %q, want %q", got, tagged)
	}
	requireSameState(t, "victim", before, victim.state(t))
}

func TestUnforcedRollbackIsRefusedWhenItCannotCheckForChanges(t *testing.T) {
	subfolderTestEnv(t)
	l := newSubfolderLayout(t, t.TempDir())
	before := l.state(t)
	failGit(t, "status")

	err := NewProjectGit(l.parent).Rollback("s1", false)

	if err == nil || !strings.Contains(err.Error(), "shim-failed") {
		t.Errorf("got %v, want the status failure", err)
	}
	requireSameState(t, "repository", before, l.state(t))
}
