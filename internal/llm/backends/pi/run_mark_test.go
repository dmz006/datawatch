package pi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A launch with a run token ends its success line with that run's mark, and the
// typed command never holds the marker in one piece.
func TestMarkedSuccessLine(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "pi")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho made-up output\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const model = "prov/model-a"
	interactive, err := interactiveLine("feed0123", stub, model, "", "", "", dir, "cs-mark", "")
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := buildLaunchCmd(stub, model, "", dir, "cs-mark")
	if err != nil {
		t.Fatal(err)
	}
	prompt = markPromptDone(prompt, "feed0123")
	for line, want := range map[string]string{
		interactive: "DATAWATCH_COMPLETE: pi session ended [run feed0123]",
		prompt:      "DATAWATCH_COMPLETE: pi done [run feed0123]",
	} {
		if strings.Contains(line, "DATAWATCH_COMPLETE") {
			t.Errorf("the typed line holds the marker: %s", line)
		}
		out, err := exec.Command("sh", "-c", line).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if got := lines[len(lines)-1]; got != want {
			t.Errorf("last line %q, want %q", got, want)
		}
	}
}
