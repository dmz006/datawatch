package session

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTouchedFilesStaysInTheTaskFolder(t *testing.T) {
	subfolderTestEnv(t)
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	gitRunT(t, parent, "init", "-q", "-b", "main")
	gitRunT(t, parent, "config", "user.email", "t@example.invalid")
	gitRunT(t, parent, "config", "user.name", "t")
	for _, name := range []string{"outside.txt", "child/f.txt", "child/café.txt"} {
		subfolderWrite(t, filepath.Join(parent, name), "base\n")
	}
	gitRunT(t, parent, "add", "-A")
	gitRunT(t, parent, "commit", "-q", "-m", "base")
	since := time.Now()
	time.Sleep(20 * time.Millisecond)
	subfolderWrite(t, filepath.Join(parent, "outside.txt"), "outside edit\n")

	if got := NewProjectGit(child).TouchedFiles(time.Now().Add(time.Hour)); len(got) != 0 {
		t.Errorf("an edit outside the folder counted: %q", got)
	}

	subfolderWrite(t, filepath.Join(child, "café.txt"), "inside edit\n")
	got := NewProjectGit(child).TouchedFiles(since)
	if want := filepath.Join(child, "café.txt"); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want only %q", got, want)
	}
}
