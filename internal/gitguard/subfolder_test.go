package gitguard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func kindGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
}

func kindMkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func kindRepo(t *testing.T, path string) string {
	t.Helper()
	kindMkdir(t, path)
	kindGit(t, path, "init", "-q", "-b", "main")
	kindGit(t, path, "commit", "-q", "--allow-empty", "-m", "init")
	return path
}

func TestClassifyFolderKinds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := kindRepo(t, filepath.Join(root, "parent"))
	child := kindMkdir(t, filepath.Join(parent, "child"))
	grandchild := kindMkdir(t, filepath.Join(child, "grandchild"))
	nested := kindRepo(t, filepath.Join(parent, "nested"))
	linked := filepath.Join(root, "linked")
	kindGit(t, parent, "worktree", "add", "-q", "-b", "linked", linked)
	linkedChild := kindMkdir(t, filepath.Join(linked, "sub"))
	source := kindRepo(t, filepath.Join(root, "source"))
	kindGit(t, parent, "submodule", "add", "-q", source, "module")
	module := filepath.Join(parent, "module")
	clone := filepath.Join(root, "clone")
	kindGit(t, root, "clone", "-q", source, clone)
	plain := kindMkdir(t, filepath.Join(root, "plain"))

	toChild := filepath.Join(root, "to-child")
	toTop := filepath.Join(root, "to-top")
	dangling := filepath.Join(parent, "dangling")
	for link, target := range map[string]string{toChild: child, toTop: parent, dangling: filepath.Join(root, "gone")} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	broken := kindMkdir(t, filepath.Join(parent, "broken"))
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("not a gitfile\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(child, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		dir  string
		want Folder
	}{
		{"own top", parent, Folder{Kind: FolderOwnTop, Dir: parent, Top: parent}},
		{"nested own repository", nested, Folder{Kind: FolderOwnTop, Dir: nested, Top: nested}},
		{"linked worktree top", linked, Folder{Kind: FolderOwnTop, Dir: linked, Top: linked}},
		{"submodule root", module, Folder{Kind: FolderOwnTop, Dir: module, Top: module}},
		{"clone top", clone, Folder{Kind: FolderOwnTop, Dir: clone, Top: clone}},
		{"child", child, Folder{Kind: FolderSubfolder, Dir: child, Top: parent, Prefix: "child"}},
		{"grandchild", grandchild, Folder{Kind: FolderSubfolder, Dir: grandchild, Top: parent, Prefix: "child/grandchild"}},
		{"child of a linked worktree", linkedChild, Folder{Kind: FolderSubfolder, Dir: linkedChild, Top: linked, Prefix: "sub"}},
		{"symlink to a child", toChild, Folder{Kind: FolderSubfolder, Dir: child, Top: parent, Prefix: "child"}},
		{"symlink to a top", toTop, Folder{Kind: FolderOwnTop, Dir: parent, Top: parent}},
		{"missing folder under a top", filepath.Join(parent, "no", "such"), Folder{Kind: FolderSubfolder, Dir: filepath.Join(parent, "no", "such"), Top: parent, Prefix: "no/such"}},
		{"missing folder under a symlink to a top", filepath.Join(toTop, "missing"), Folder{Kind: FolderSubfolder, Dir: filepath.Join(parent, "missing"), Top: parent, Prefix: "missing"}},
		{"no repository", plain, Folder{Kind: FolderNoRepo, Dir: plain}},
		{"missing folder outside any repository", filepath.Join(plain, "missing"), Folder{Kind: FolderNoRepo, Dir: filepath.Join(plain, "missing")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ClassifyFolder(context.Background(), c.dir)
			if err != nil {
				t.Fatalf("ClassifyFolder(%s): %v", c.dir, err)
			}
			if got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		dir  string
	}{
		{"inside .git", context.Background(), filepath.Join(parent, ".git")},
		{"below .git", context.Background(), filepath.Join(parent, ".git", "refs")},
		{"broken .git file", context.Background(), broken},
		{"empty string", context.Background(), ""},
		{"cancelled context", cancelled, parent},
		{"cancelled context outside any repository", cancelled, plain},
		{"dangling symlink", context.Background(), dangling},
		{"a file", context.Background(), file},
		{"below a file", context.Background(), filepath.Join(file, "x")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ClassifyFolder(c.ctx, c.dir)
			if err == nil {
				t.Fatalf("got %+v with a nil error, want FolderUnknown with an error", got)
			}
			if got.Kind != FolderUnknown || got.Top != "" {
				t.Errorf("got %+v, want FolderUnknown with an empty Top", got)
			}
		})
	}
}

// Git run by a session obeys the daemon's ceiling, so the folder is judged under it too.
func TestClassifyAsksGitUnderTheInheritedCeiling(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	top := kindRepo(t, filepath.Join(root, "top"))
	child := kindMkdir(t, filepath.Join(top, "child"))
	t.Setenv("GIT_CEILING_DIRECTORIES", top)
	if got, err := ClassifyFolder(context.Background(), child); err == nil || !strings.Contains(err.Error(), "git top level") {
		t.Errorf("below the ceiling: %+v, %v; want git's failure", got, err)
	}
	if got, err := ClassifyFolder(context.Background(), top); err != nil || got.Kind != FolderOwnTop {
		t.Errorf("the ceiling folder itself: %+v, %v; want its own top", got, err)
	}
}
