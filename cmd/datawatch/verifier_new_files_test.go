package main

import (
	"reflect"
	"testing"
)

// The checker writes its verdict to .verify-output-<hash>.json in the project
// folder. A checker that finishes around a restart leaves that file behind; it
// must not be listed as a new file, or the checker prompt's file list changes
// and the saved verdict is no longer found under the name the next run expects.
func TestVerifierNewUntrackedFilesSkipsOwnVerifyOutput(t *testing.T) {
	listed := []string{
		"notes.md",
		".verify-output-0123456789abcdef.json",
		"sub/.verify-output-fedcba9876543210.json",
	}
	got := verifierNewUntrackedFiles(listed, nil)
	want := []string{"notes.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("new files = %q, want %q", got, want)
	}
}

// Names that only look like the verifier's output are still new files.
func TestVerifierNewUntrackedFilesKeepsLookalikes(t *testing.T) {
	listed := []string{
		".verify-output-0123456789abcdef.json.bak",
		"my.verify-output-0123456789abcdef.json",
		".verify-output-notes.md",
	}
	got := verifierNewUntrackedFiles(listed, nil)
	if !reflect.DeepEqual(got, listed) {
		t.Fatalf("new files = %q, want all of %q", got, listed)
	}
}

// Files untracked before the task started are never new, as before.
func TestVerifierNewUntrackedFilesExcludesPreTask(t *testing.T) {
	listed := []string{"old.txt", "new.txt"}
	got := verifierNewUntrackedFiles(listed, []string{"old.txt"})
	want := []string{"new.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("new files = %q, want %q", got, want)
	}
}
