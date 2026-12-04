package session

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTmuxForError writes a small shell script named tmux into dir that
// prints body on stderr (or stays silent when body is empty) and exits 1,
// so TmuxCommand resolves it through PATH without touching a real tmux.
func fakeTmuxForError(t *testing.T, dir, body string) {
	t.Helper()
	script := "#!/bin/sh\n"
	if body != "" {
		script += fmt.Sprintf("printf '%%s\\n' %s >&2\n", shellSingleQuote(body))
	}
	script += "exit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake tmux: %v", err)
	}
}

// TestNewSessionWithPaneCommandStartError checks the surfaced tmux message
// on session-start failure. No real tmux is started: PATH points at a
// directory holding a fake tmux script, so t.Setenv must stay exclusive.
func TestNewSessionWithPaneCommandStartError(t *testing.T) {
	t.Run("message is included and unwrappable", func(t *testing.T) {
		dir := t.TempDir()
		body := "error connecting to /tmp/very-long-socket (File name too long)"
		fakeTmuxForError(t, dir, body)
		t.Setenv("PATH", dir)

		err := (&TmuxManager{}).NewSessionWithPaneCommand("t-start-err", 80, 24, nil)
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if !strings.Contains(err.Error(), body) {
			t.Fatalf("error should include tmux's message %q, got %q", body, err.Error())
		}
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("errors.As should still find *exec.ExitError, got %T: %v", err, err)
		}
	})

	t.Run("empty output gives no trailing colon", func(t *testing.T) {
		dir := t.TempDir()
		fakeTmuxForError(t, dir, "")
		t.Setenv("PATH", dir)

		err := (&TmuxManager{}).NewSessionWithPaneCommand("t-start-quiet", 80, 24, nil)
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if strings.HasSuffix(err.Error(), ":") || strings.Contains(err.Error(), ": ") {
			t.Fatalf("error should have no dangling colon, got %q", err.Error())
		}
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("errors.As should still find *exec.ExitError, got %T: %v", err, err)
		}
	})

	t.Run("very long message is cut", func(t *testing.T) {
		dir := t.TempDir()
		body := strings.Repeat("x", 2000)
		fakeTmuxForError(t, dir, body)
		t.Setenv("PATH", dir)

		err := (&TmuxManager{}).NewSessionWithPaneCommand("t-start-long", 80, 24, nil)
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		msgPart := strings.TrimPrefix(err.Error(), "exit status 1: ")
		if len([]rune(msgPart)) > 500 {
			t.Fatalf("message should be limited to 500 chars, got %d", len([]rune(msgPart)))
		}
		if msgPart != strings.Repeat("x", 500) {
			t.Fatalf("message should be exactly the first 500 chars, got %d chars", len([]rune(msgPart)))
		}
	})
}

// The finaliser's listing rule (live.go TerminalSnapshot) on the real client: only the plain
// no-server answer means no terminals; any other failure of the listing means nothing is known.
func TestAFailedTerminalListingIsNotReadAsNoTerminals(t *testing.T) {
	for body, answered := range map[string]bool{
		"no server running on /made-up/default":                            true,
		"error connecting to /made-up/default (No such file or directory)": true,
		"protocol version mismatch (client 8, server 7)":                   false,
		"": false,
	} {
		dir := t.TempDir()
		fakeTmuxForError(t, dir, body)
		t.Setenv("PATH", dir)
		mgr, _ := newTestManagerWithFake(t)
		mgr.tmux = &TmuxManager{}
		if set, ok := mgr.TerminalSnapshot(); ok != answered || len(set) != 0 {
			t.Errorf("%q: answered=%v set=%v, want answered=%v", body, ok, set, answered)
		}
	}
	t.Setenv("PATH", t.TempDir())
	mgr, _ := newTestManagerWithFake(t)
	mgr.tmux = &TmuxManager{}
	if _, ok := mgr.TerminalSnapshot(); ok {
		t.Error("a terminal client that cannot be run answered")
	}
}
