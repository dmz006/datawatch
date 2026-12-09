//go:build !windows

package acceptance

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type standInFolders struct {
	t        *testing.T
	root     string
	pattern  string
	path     string
	releases int
}

func (s *standInFolders) hook(pattern string) (string, func(), error) {
	s.pattern = pattern
	path, err := os.MkdirTemp(s.root, "caller-")
	s.path = path
	return path, func() {
		s.releases++
		if _, err := os.Stat(path); err != nil {
			s.t.Errorf("the folder was gone before release: %v", err)
		}
		_ = os.RemoveAll(path)
	}, err
}

func oneCommit(t *testing.T) Subject {
	r := newGitRepo(t)
	r.write("a.txt", "hello\n")
	return Subject{Repo: r.dir, Commit: r.commit("one")}
}

func tempRoot(t *testing.T) string {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", root)
	return root
}

func acceptanceFolders(t *testing.T, root string) []string {
	found, err := filepath.Glob(filepath.Join(root, "dw-acceptance-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// docs/implementation.md "Done-when lists", Package: the caller's wiring sets Git.WorkFolder so the
// clean copy is made in a folder it recorded.
func TestWorkFolderHoldsTheCleanCopy(t *testing.T) {
	sub := oneCommit(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &standInFolders{t: t, root: root}
	o := Git{WorkFolder: s.hook}.Run(context.Background(), CheckSpec{Command: "pwd; echo ok"}, sub, 20*time.Second)
	if !o.Finished || o.ExitCode != 0 {
		t.Fatalf("%+v", o)
	}
	if !strings.HasPrefix(o.Output, s.path+string(os.PathSeparator)) {
		t.Errorf("the check ran in %q, not under %q", o.Output, s.path)
	}
	if s.pattern != "dw-acceptance-*" {
		t.Errorf("pattern = %q", s.pattern)
	}
}

// Same source: the recorded folder is released once, however the run ends.
func TestWorkFolderReleasedOnceOnEveryPath(t *testing.T) {
	sub := oneCommit(t)
	cases := []struct {
		name    string
		command string
		sub     Subject
		timeout time.Duration
		want    func(RunOutcome) bool
	}{
		{"passes", "true", sub, 20 * time.Second, func(o RunOutcome) bool { return o.Finished && o.ExitCode == 0 }},
		{"exits non-zero", "exit 3", sub, 20 * time.Second, func(o RunOutcome) bool { return o.Finished && o.ExitCode == 3 }},
		{"runs past the limit", "sleep 30", sub, 2 * time.Second, func(o RunOutcome) bool { return strings.Contains(o.Reason, "ran past") }},
		{"no clean copy", "true", Subject{Repo: sub.Repo, Commit: strings.Repeat("0", 40)}, 20 * time.Second,
			func(o RunOutcome) bool { return strings.HasPrefix(o.Reason, "could not prepare a clean copy: ") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &standInFolders{t: t, root: t.TempDir()}
			o := Git{WorkFolder: s.hook}.Run(context.Background(), CheckSpec{Command: tc.command}, tc.sub, tc.timeout)
			if !tc.want(o) {
				t.Errorf("%+v", o)
			}
			if s.releases != 1 {
				t.Errorf("release called %d times", s.releases)
			}
		})
	}
}

// Same source: a folder that could not be recorded is not replaced by an unrecorded one.
func TestWorkFolderErrorRunsNothing(t *testing.T) {
	sub := oneCommit(t)
	marker := filepath.Join(t.TempDir(), "ran")
	root := tempRoot(t)
	releases := 0
	hook := func(string) (string, func(), error) {
		return "", func() { releases++ }, errors.New("no row")
	}
	o := Git{WorkFolder: hook}.Run(context.Background(), CheckSpec{Command: "touch " + marker}, sub, 20*time.Second)
	if o.Finished || o.ExitCode != -1 || o.Reason != "could not prepare a clean copy: no row" {
		t.Errorf("%+v", o)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the check ran")
	}
	if releases != 0 {
		t.Errorf("release called %d times", releases)
	}
	if found := acceptanceFolders(t, root); len(found) != 0 {
		t.Errorf("fallback folders: %v", found)
	}
}

// Same source: until the daemon is wired, Git{} makes and removes its own folder.
func TestWorkFolderDefaultLeavesNothing(t *testing.T) {
	sub := oneCommit(t)
	root := tempRoot(t)
	o := Git{}.Run(context.Background(), CheckSpec{Command: "pwd; echo ok"}, sub, 20*time.Second)
	if !o.Finished || o.ExitCode != 0 {
		t.Fatalf("%+v", o)
	}
	if !strings.HasPrefix(o.Output, filepath.Join(root, "dw-acceptance-")) {
		t.Errorf("the check ran in %q", o.Output)
	}
	if found := acceptanceFolders(t, root); len(found) != 0 {
		t.Errorf("left behind: %v", found)
	}
}
