// Package typedtest helps tests check the lines a backend types into a pane.
package typedtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Capture puts a stand-in tmux first on PATH. The returned function gives the
// text of every send-keys call made so far, in order.
func Capture(t *testing.T) func() []string {
	t.Helper()
	bin := t.TempDir()
	out := filepath.Join(bin, "typed")
	script := "#!/bin/sh\n[ \"$1\" = send-keys ] && printf '%s\\000' \"$4\" >> '" + out + "'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o755); err != nil { //nolint:gosec // test stand-in must be executable
		t.Fatalf("write stand-in tmux: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		raw, err := os.ReadFile(out)
		if err != nil || len(raw) == 0 {
			return nil
		}
		return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	}
}

// Run hands one typed line to bash in dir and returns what it printed. A line
// the shell cannot parse fails the test.
func Run(t *testing.T, dir, line string) string {
	t.Helper()
	cmd := exec.Command("bash", "--norc", "--noprofile", "-c", line)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Errorf("shell could not run the typed line %q: %v", line, err)
	}
	return string(out)
}

// NoControlKeys fails the test if a typed line holds a byte the pane would act
// on as a key press. Line breaks are allowed.
func NoControlKeys(t *testing.T, line string) {
	t.Helper()
	for i := 0; i < len(line); i++ {
		if c := line[i]; (c < 0x20 && c != '\n' && c != '\r') || c == 0x7f {
			t.Errorf("typed line holds control byte %#x: %q", c, line)
			return
		}
	}
}

// ProbeFile is the file a SampleTexts entry would create if a shell ran any
// part of it.
const ProbeFile = "probe-was-run"

// SampleTexts is ordinary and awkward writing that must stay plain text.
var SampleTexts = map[string]string{
	"one apostrophe":       "it's broken",
	"quotes and dollars":   `she said "it costs $5, not $HOME"`,
	"command substitution": "what's $(touch " + ProbeFile + ") for, isn't it odd",
	"backticks, two lines": "here's the command `touch " + ProbeFile + "`\nthanks",
	"backslashes":          `C:\new\table\' and \n stays`,
	"newlines":             "first\n\nthird's line\n",
	"non-ASCII":            "naïve café — 日本語 🎉 isn't ASCII",
}

// Probed reports whether any part of a sample was run in dir.
func Probed(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ProbeFile))
	return err == nil
}
