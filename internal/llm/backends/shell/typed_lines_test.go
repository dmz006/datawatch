package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func TestTypedScriptTaskArrivesExactly(t *testing.T) {
	cases := map[string]string{
		"tab-indented list": "do this:\n\t- first\n\t- second",
		"control keys":      "a\x03b\x15c\x7fd\x1b[Ae",
		"windows lines":     "it's one\r\ntwo",
	}
	for name, text := range typedtest.SampleTexts {
		cases[name] = text
	}
	for name, task := range cases {
		t.Run(name, func(t *testing.T) {
			typed := typedtest.Capture(t)
			dir := t.TempDir()
			got := filepath.Join(dir, "got")
			script := filepath.Join(dir, "stand-in.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf %s \"$1\" > '"+got+"'\n"), 0o755); err != nil { //nolint:gosec // test stand-in must be executable
				t.Fatal(err)
			}
			if err := New(script).Launch(context.Background(), task, "cs-typed", dir, ""); err != nil {
				t.Fatalf("Launch: %v", err)
			}
			line := typed()[0]
			typedtest.NoControlKeys(t, line)
			if strings.Contains(line, "\r") && strings.Contains(task, "\r") {
				t.Errorf("a carriage return would reach the script as a line feed: %q", line)
			}
			typedtest.Run(t, dir, line)
			b, err := os.ReadFile(got)
			if err != nil || string(b) != task {
				t.Errorf("script received %q (%v), want %q", b, err, task)
			}
			if typedtest.Probed(dir) {
				t.Error("part of the task was run by the shell")
			}
		})
	}
}

func TestTypedInteractiveTaskNoteHasNoControlKeys(t *testing.T) {
	typed := typedtest.Capture(t)
	if err := New("").Launch(context.Background(), "x\x03\t\x15\x7fy's note", "cs-typed", t.TempDir(), ""); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	typedtest.NoControlKeys(t, typed()[0])
}
