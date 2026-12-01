package gitguard

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func kindRoot(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func kindFile(t *testing.T, path, body string) {
	t.Helper()
	kindMkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func kindLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func requireUnknown(t *testing.T, ctx context.Context, dir string) error {
	t.Helper()
	got, err := ClassifyFolder(ctx, dir)
	if err == nil {
		t.Fatalf("ClassifyFolder(%s) = %+v with a nil error, want an error", dir, got)
	}
	if got != (Folder{}) {
		t.Errorf("got %+v with an error, want the zero Folder", got)
	}
	return err
}

func requireErrorSaying(t *testing.T, err error, want string) {
	t.Helper()
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not say %q", err, want)
	}
}

func TestOwnRepoEnvDropsEveryVariableThatPicksARepository(t *testing.T) {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	drop := append(strings.Fields(string(out)), "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM")
	if len(drop) < 15 {
		t.Fatalf("git named too few repository variables: %v", drop)
	}
	keep := []string{"HOME=/h", "PATH=/p", "GIT_SSH_COMMAND=ssh -i k", "GIT_ASKPASS=/a", "GIT_CONFIG_GLOBAL=/g",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=n", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "MY_GIT_DIR=x"}
	in := append([]string{"git_dir=x"}, keep...)
	for _, name := range drop {
		in = append(in, name+"=x")
	}
	if got := OwnRepoEnv(in); strings.Join(got, "\n") != strings.Join(keep, "\n") {
		t.Errorf("got  %q\nwant %q", got, keep)
	}
}

func TestClassifyBareRepository(t *testing.T) {
	root := kindRoot(t)
	source := kindRepo(t, filepath.Join(root, "source"))
	bare := filepath.Join(root, "proj.git")
	kindGit(t, root, "clone", "-q", "--bare", source, bare)
	deep := kindMkdir(t, filepath.Join(bare, "work", "deep"))
	link := filepath.Join(root, "to-deep")
	kindLink(t, deep, link)
	for _, c := range []struct {
		name, dir string
		want      Folder
	}{
		{"top", bare, Folder{Kind: FolderOwnTop, Dir: bare, Top: bare}},
		{"subfolder", deep, Folder{Kind: FolderSubfolder, Dir: deep, Top: bare, Prefix: "work/deep"}},
		{"git's own folder", filepath.Join(bare, "refs"), Folder{Kind: FolderSubfolder, Dir: filepath.Join(bare, "refs"), Top: bare, Prefix: "refs"}},
		{"link to a subfolder", link, Folder{Kind: FolderSubfolder, Dir: deep, Top: bare, Prefix: "work/deep"}},
		{"missing folder below the top", filepath.Join(bare, "nope"), Folder{Kind: FolderSubfolder, Dir: filepath.Join(bare, "nope"), Top: bare, Prefix: "nope"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ClassifyFolder(context.Background(), c.dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestClassifyInsideASeparateGitFolderIsAnError(t *testing.T) {
	root := kindRoot(t)
	work := kindMkdir(t, filepath.Join(root, "work"))
	store := filepath.Join(root, "store.git")
	kindGit(t, work, "init", "-q", "--separate-git-dir="+store)
	for _, dir := range []string{store, filepath.Join(store, "refs")} {
		requireErrorSaying(t, requireUnknown(t, context.Background(), dir), "inside the git folder")
	}
}

func TestClassifyBorrowedRepository(t *testing.T) {
	root := kindRoot(t)
	parent := kindRepo(t, filepath.Join(root, "parent"))
	planted := kindMkdir(t, filepath.Join(parent, "planted"))
	kindFile(t, filepath.Join(planted, ".git"), "gitdir: ../.git\n")
	linkedByLink := kindMkdir(t, filepath.Join(parent, "bylink"))
	kindLink(t, "../.git", filepath.Join(linkedByLink, ".git"))
	throughLink := kindMkdir(t, filepath.Join(parent, "throughlink", "x"))
	kindLink(t, kindMkdir(t, filepath.Join(parent, "m", "n")), filepath.Join(throughLink, "l"))
	// Textually l/../../.git stays under x; on disk it is the parent's .git.
	kindFile(t, filepath.Join(throughLink, ".git"), "gitdir: l/../../.git\r\n")
	for _, dir := range []string{planted, linkedByLink, throughLink, filepath.Join(planted, "missing")} {
		err := requireUnknown(t, context.Background(), dir)
		requireErrorSaying(t, err, "repository of "+parent+" above it")
	}

	inside := filepath.Join(parent, ".wt", "task")
	kindGit(t, parent, "worktree", "add", "-q", "-b", "task", inside)
	nestedSeparate := kindMkdir(t, filepath.Join(parent, "sep"))
	kindGit(t, nestedSeparate, "init", "-q", "--separate-git-dir="+filepath.Join(root, "sep.git"))
	nestedPlain := kindRepo(t, filepath.Join(parent, "nested"))
	junkAbove := kindMkdir(t, filepath.Join(root, "junk"))
	belowJunk := kindRepo(t, filepath.Join(junkAbove, "own"))
	// No "gitdir: " prefix, so this names nothing even though the path is real.
	kindFile(t, filepath.Join(junkAbove, ".git"), filepath.Join(belowJunk, ".git")+"\n")
	goneAbove := kindMkdir(t, filepath.Join(root, "gone"))
	kindFile(t, filepath.Join(goneAbove, ".git"), "gitdir: /nonexistent/store\n")
	belowGone := kindRepo(t, filepath.Join(goneAbove, "own"))
	fileAbove := kindMkdir(t, filepath.Join(root, "filetarget"))
	kindFile(t, filepath.Join(fileAbove, "plain"), "x")
	kindFile(t, filepath.Join(fileAbove, ".git"), "gitdir: plain\n")
	belowFile := kindRepo(t, filepath.Join(fileAbove, "own"))
	for _, dir := range []string{inside, nestedSeparate, nestedPlain, belowJunk, belowGone, belowFile} {
		got, err := ClassifyFolder(context.Background(), dir)
		if err != nil || got.Kind != FolderOwnTop {
			t.Errorf("%s: got %+v, %v; want its own top", dir, got, err)
		}
	}
}

func TestClassifyUnreadableGitEntryAboveFailsClosed(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(t *testing.T, above string)
	}{
		{".git loops", func(t *testing.T, above string) { kindLink(t, ".git", filepath.Join(above, ".git")) }},
		{"the named git folder loops", func(t *testing.T, above string) {
			kindLink(t, "loop", filepath.Join(above, "loop"))
			kindFile(t, filepath.Join(above, ".git"), "gitdir: loop\n")
		}},
		{"commondir cannot be read", func(t *testing.T, above string) { kindMkdir(t, filepath.Join(above, ".git", "commondir")) }},
		{"the common folder loops", func(t *testing.T, above string) {
			kindLink(t, "loop", filepath.Join(above, "loop"))
			kindFile(t, filepath.Join(above, ".git", "commondir"), "../loop\n")
		}},
		{".git file cannot be read", func(t *testing.T, above string) {
			if os.Geteuid() == 0 {
				t.Skip("root reads any file")
			}
			kindFile(t, filepath.Join(above, ".git"), "gitdir: x\n")
			if err := os.Chmod(filepath.Join(above, ".git"), 0); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			above := kindMkdir(t, filepath.Join(kindRoot(t), "above"))
			own := kindRepo(t, filepath.Join(above, "own"))
			c.make(t, above)
			requireErrorSaying(t, requireUnknown(t, context.Background(), own), "check whose repository")
		})
	}
}

func TestClassifyGitEntryLookupErrorIsNotNoRepository(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches any folder")
	}
	closed := kindMkdir(t, filepath.Join(kindRoot(t), "closed"))
	if err := os.Chmod(closed, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	err := requireUnknown(t, context.Background(), closed)
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("got %v, want the permission error from the .git lookup", err)
	}
}

func TestClassifyRefusesDotDotBelowAMissingFolderAndFiles(t *testing.T) {
	root := kindRoot(t)
	parent := kindRepo(t, filepath.Join(root, "parent"))
	requireErrorSaying(t, requireUnknown(t, context.Background(), parent+"/nosuch/.."), "examine folder")
	plain := filepath.Join(kindMkdir(t, filepath.Join(root, "plain")), "file")
	kindFile(t, plain, "x")
	requireErrorSaying(t, requireUnknown(t, context.Background(), plain), "not a folder")
}

// A stand-in git gives the answers real git does not give on demand.
func gitShim(t *testing.T, showToplevel, bareQuery string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "args.log")
	script := "#!/bin/sh\necho \"LC_ALL=$LC_ALL $*\" >>'" + log + "'\ncase \"$*\" in\n*--show-toplevel*) " + showToplevel +
		" ;;\n*--is-bare-repository*) " + bareQuery + " ;;\n*) exit 99 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

const (
	shimFails  = "echo 'fatal: this operation must be run in a work tree' >&2; exit 128"
	shimNoRepo = "echo 'fatal: not a git repository (or any of the parent directories): .git' >&2; exit 128"
)

func TestClassifyUnexpectedGitAnswersFailClosed(t *testing.T) {
	root := kindRoot(t)
	plain := kindMkdir(t, filepath.Join(root, "plain"))
	elsewhere := kindMkdir(t, filepath.Join(root, "elsewhere"))
	bareTop := kindMkdir(t, filepath.Join(root, "noentry"))
	for _, c := range []struct {
		name, toplevel, bare, dir, want string
	}{
		{"the repository question fails", shimFails, "echo 'fatal: cannot use bare repository (safe.bareRepository)' >&2; exit 128", plain, "safe.bareRepository"},
		{"a git folder that is not a bare repository", shimFails, "printf 'false\\n%s\\n' '" + plain + "'", plain, "inside the git folder"},
		{"an answer of no known shape", shimFails, "echo maybe", plain, "inside the git folder"},
		{"a bare repository that does not exist", shimFails, "printf 'true\\n/nonexistent/bare\\n'", plain, "resolve repository top"},
		{"a bare repository elsewhere", shimFails, "printf 'true\\n%s\\n' '" + elsewhere + "'", plain, "is not at or above"},
		{"no top named", "echo", shimNoRepo, plain, "named no top level"},
		{"a top that does not exist", "echo /nonexistent/top", shimNoRepo, plain, "resolve repository top"},
		{"a top elsewhere", "echo '" + elsewhere + "'", shimNoRepo, plain, "is not at or above"},
		{"a top without .git", "echo '" + bareTop + "'", shimNoRepo, bareTop, "examine the .git entry"},
	} {
		t.Run(c.name, func(t *testing.T) {
			gitShim(t, c.toplevel, c.bare)
			requireErrorSaying(t, requireUnknown(t, context.Background(), c.dir), c.want)
		})
	}
}

func TestClassifyTopWhoseGitEntryNamesNoFolderIsAnError(t *testing.T) {
	top := kindMkdir(t, filepath.Join(kindRoot(t), "top"))
	kindFile(t, filepath.Join(top, ".git"), "not a gitfile\n")
	gitShim(t, "echo '"+top+"'", shimNoRepo)
	requireErrorSaying(t, requireUnknown(t, context.Background(), top), "names no git folder")
}

func TestClassifyTopThatCannotBeReadIsAnError(t *testing.T) {
	top := kindMkdir(t, filepath.Join(kindRoot(t), "top"))
	kindMkdir(t, filepath.Join(top, ".git", "commondir"))
	gitShim(t, "echo '"+top+"'", shimNoRepo)
	requireErrorSaying(t, requireUnknown(t, context.Background(), top), "commondir")
}

func TestClassifyWhenGitCannotStartFailsClosed(t *testing.T) {
	plain := kindMkdir(t, filepath.Join(kindRoot(t), "plain"))
	t.Setenv("PATH", t.TempDir())
	if err := requireUnknown(t, context.Background(), plain); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("got %v, want the start failure", err)
	}
}

func TestClassifyResolvesTheTopGitNamesAndTurnsFsmonitorOff(t *testing.T) {
	root := kindRoot(t)
	top := kindRepo(t, filepath.Join(root, "top"))
	alias := filepath.Join(root, "alias")
	kindLink(t, top, alias)
	log := gitShim(t, "echo '"+alias+"'", shimNoRepo)
	got, err := ClassifyFolder(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Folder{Kind: FolderOwnTop, Dir: top, Top: top}); got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	plain := kindMkdir(t, filepath.Join(root, "plain"))
	log2 := gitShim(t, shimFails, shimNoRepo)
	if _, err := ClassifyFolder(context.Background(), plain); err != nil {
		t.Fatal(err)
	}
	for path, calls := range map[string]int{log: 1, log2: 2} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) != calls {
			t.Fatalf("git ran %d times, want %d: %q", len(lines), calls, lines)
		}
		for _, line := range lines {
			if !strings.HasPrefix(line, "LC_ALL=C -c core.fsmonitor=false ") {
				t.Errorf("git ran translated or with fsmonitor allowed: %q", line)
			}
		}
	}
}

func TestClassifyCancelledContext(t *testing.T) {
	root := kindRoot(t)
	plain := kindMkdir(t, filepath.Join(root, "plain"))
	for _, c := range []struct{ name, toplevel, bare string }{
		{"during the top level question", "exec sleep 20", shimNoRepo},
		{"during the repository question", shimFails, "exec sleep 20"},
	} {
		t.Run(c.name, func(t *testing.T) {
			gitShim(t, c.toplevel, c.bare)
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			if err := requireUnknown(t, ctx, plain); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v, want context.DeadlineExceeded", err)
			}
		})
	}
}

func TestIsHomeFolder(t *testing.T) {
	root := kindRoot(t)
	home := kindMkdir(t, filepath.Join(root, "home"))
	other := kindMkdir(t, filepath.Join(root, "other"))
	alias := filepath.Join(root, "alias")
	kindLink(t, home, alias)
	t.Setenv("HOME", alias)
	for dir, want := range map[string]bool{home: true, alias: true, other: false, root: false, home + "/": true} {
		got, err := IsHomeFolder(dir)
		if err != nil || got != want {
			t.Errorf("IsHomeFolder(%s) = %v, %v; want %v", dir, got, err, want)
		}
	}
	if _, err := IsHomeFolder(filepath.Join(root, "missing")); err == nil {
		t.Error("a folder that cannot be examined gave no error")
	}
	for value, want := range map[string]string{"": "$HOME is not defined", filepath.Join(root, "nobody"): "examine the home folder"} {
		t.Setenv("HOME", value)
		if _, err := IsHomeFolder(other); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("HOME %q: got %v, want an error saying %q", value, err, want)
		}
	}
}

func TestClassifyDanglingLinkSaysItCannotBeResolved(t *testing.T) {
	dangling := filepath.Join(kindRoot(t), "dangling")
	kindLink(t, "gone", dangling)
	requireErrorSaying(t, requireUnknown(t, context.Background(), dangling), "resolve folder")
}

// A link stands in for a case-insensitive filesystem: one folder, two spellings.
func TestNamesBelowComparesFoldersNotTheirSpelling(t *testing.T) {
	root := kindRoot(t)
	top := kindMkdir(t, filepath.Join(root, "top"))
	deep := kindMkdir(t, filepath.Join(top, "a", "b"))
	spelled := filepath.Join(root, "other-spelling")
	kindLink(t, top, spelled)
	got, err := namesBelow(spelled, deep)
	if err != nil || strings.Join(got, "/") != "a/b" {
		t.Errorf("got %q, %v; want a/b", got, err)
	}
}
