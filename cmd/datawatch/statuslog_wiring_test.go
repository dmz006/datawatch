package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Feature 03-F039, plan v7 F-H2: a usable folder gives an open log, and the
// close must release the file so it can be opened again.
func TestOpenStatusHistoryUsableFolderOpensAndCloses(t *testing.T) {
	dir := t.TempDir()
	l, closeFn := openStatusHistory(dir, nil)
	if l == nil {
		t.Fatal("usable folder: got a nil log, want an open one")
	}
	if _, err := os.Stat(filepath.Join(dir, statusHistoryFile)); err != nil {
		t.Fatalf("usable folder: history file not created: %v", err)
	}
	closeFn()
	again, closeAgain := openStatusHistory(dir, nil)
	if again == nil {
		t.Fatal("after close: the file is still locked, the log did not release it")
	}
	closeAgain()
}

// Feature 03-F039, plan v7 F-H2: a folder that does not exist cannot hold the
// file, so the daemon runs without history (nil log) and close stays safe.
func TestOpenStatusHistoryMissingFolderGivesNilLogAndSafeClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	l, closeFn := openStatusHistory(dir, nil)
	if l != nil {
		t.Fatal("missing folder: got a log, want nil")
	}
	if closeFn == nil {
		t.Fatal("missing folder: close is nil, want a safe no-op")
	}
	closeFn()
}
