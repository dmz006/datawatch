package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

// Source: docs/operations.md "Task attempt limits": a changed tracked or untracked file and a new commit count as progress.
func TestWorkChangedIsUnchanged(t *testing.T) {
	requireGit(t)

	dir, tracked := newGitRepo(t)
	if err := os.WriteFile(tracked, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fp1, head1 := workDirFingerprint(dir)
	fp2, head2 := workDirFingerprint(dir)
	if fp1 == "" || fp1 != fp2 {
		t.Fatalf("repository fingerprint = %q then %q, want a stable non-empty value", fp1, fp2)
	}
	want := sumEntries(gitStatusEntries(dir, []byte(runTestGit(t, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all"))))
	if fp1 != want {
		t.Fatalf("fingerprint = %q, want %q from a direct git status", fp1, want)
	}
	if want := trimNL(runTestGit(t, dir, "rev-parse", "HEAD")); head1 != want || head2 != want {
		t.Fatalf("head = %q then %q, want %q", head1, head2, want)
	}
	t.Logf("repository fingerprint=%s head=%s", fp1, head1)

	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "note.txt"), []byte("plain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pfp, phead := workDirFingerprint(plain)
	if pfp == "" || phead != "" {
		t.Fatalf("non-repository = (%q, %q), want a walk fingerprint and an empty head", pfp, phead)
	}
	if want := walkFingerprint(plain); pfp != want {
		t.Fatalf("non-repository fingerprint = %q, want the walk fingerprint %q", pfp, want)
	}
	t.Logf("non-repository fingerprint=%s", pfp)

	efp, ehead := workDirFingerprint("")
	if efp != "" || ehead != "" {
		t.Fatalf("empty path = (%q, %q), want (\"\", \"\")", efp, ehead)
	}
}

type recordingRunner struct {
	calls []runner.Command
}

func (r *recordingRunner) Run(ctx context.Context, c runner.Command) (runner.Result, error) {
	r.calls = append(r.calls, c)
	return runner.Local{}.Run(ctx, c)
}

// Source: docs/operations.md "Task attempt limits": a changed tracked or untracked file and a new commit count as progress.
func TestWorkChangedReadsGitThroughTheRunner(t *testing.T) {
	requireGit(t)

	dir, _ := newGitRepo(t)
	rec := &recordingRunner{}
	prev := workRunner
	workRunner = rec
	t.Cleanup(func() { workRunner = prev })

	workDirFingerprint(dir)

	want := [][]string{
		{"git", "status", "--porcelain=v1", "-z", "--untracked-files=all"},
		{"git", "rev-parse", "HEAD"},
	}
	if len(rec.calls) != len(want) {
		t.Fatalf("runner saw %d commands, want %d: %+v", len(rec.calls), len(want), rec.calls)
	}
	for i, c := range rec.calls {
		if !slices.Equal(c.Argv, want[i]) {
			t.Errorf("command %d argv = %v, want %v", i, c.Argv, want[i])
		}
		if c.In != (workarea.Place{Machine: workarea.MachineLocal, Path: dir}) {
			t.Errorf("command %d place = %+v, want local %s", i, c.In, dir)
		}
	}
}

func trimNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
