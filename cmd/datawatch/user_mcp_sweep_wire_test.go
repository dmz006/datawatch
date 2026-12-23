package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const staleUserMCP = `{"mcpServers":{"datawatch":{"command":"node","args":["/nonexistent/channel.js"]},"other":{"command":"/bin/tool","args":[]}}}`

func sweepHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeProjectMCP(t, home, staleUserMCP)
	return home
}

func actAsDaemonBinary(t *testing.T) {
	t.Helper()
	orig := runningUnderTest
	runningUnderTest = func() bool { return false }
	t.Cleanup(func() { runningUnderTest = orig })
}

func assertUserFile(t *testing.T, home, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(home, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("user-level file = %s, want %s", got, want)
	}
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": the daemon removes its own stale `datawatch` entry when it runs with the default data folder
func TestSweepStaleUserMCPEntry_OwnDataFolderRemovesStaleEntry(t *testing.T) {
	actAsDaemonBinary(t)
	for name, dataDir := range map[string]func(home string) string{
		"absolute":       func(h string) string { return filepath.Join(h, ".datawatch") },
		"trailing slash": func(h string) string { return filepath.Join(h, ".datawatch") + "/" },
		"tilde":          func(string) string { return "~/.datawatch" },
	} {
		t.Run(name, func(t *testing.T) {
			home := sweepHome(t)
			var removed bool
			out := captureStdout(t, func() { removed = sweepStaleUserMCPEntry(dataDir(home)) })
			if !removed {
				t.Fatal("stale entry not removed")
			}
			servers := projectMCPServers(t, home)
			if _, ok := servers["datawatch"]; ok || servers["other"].Command != "/bin/tool" {
				t.Errorf("servers = %+v", servers)
			}
			if want := "[channel] removed a stale datawatch entry from the user-level MCP file\n"; out != want {
				t.Errorf("log = %q, want %q", out, want)
			}
			if out := captureStdout(t, func() { removed = sweepStaleUserMCPEntry(dataDir(home)) }); removed || out != "" {
				t.Errorf("second sweep = %v, log %q", removed, out)
			}
		})
	}
	t.Run("file cannot be written", func(t *testing.T) {
		home := sweepHome(t)
		if err := os.Chmod(filepath.Join(home, ".mcp.json"), 0o400); err != nil {
			t.Fatal(err)
		}
		var removed bool
		out := captureStdout(t, func() { removed = sweepStaleUserMCPEntry(filepath.Join(home, ".datawatch")) })
		if removed {
			t.Error("reported a removal that did not happen")
		}
		if !strings.HasPrefix(out, "[warn] ") || !strings.Contains(out, "user-level") || strings.Contains(out, home) {
			t.Errorf("log = %q, want one warning without the home path", out)
		}
		assertUserFile(t, home, staleUserMCP)
	})
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": the daemon never writes that file when it runs with another data folder
func TestSweepStaleUserMCPEntry_SandboxDataFolderLeavesTheFile(t *testing.T) {
	actAsDaemonBinary(t)
	for name, dataDir := range map[string]func(home string) string{
		"elsewhere":       func(string) string { return t.TempDir() },
		"below default":   func(h string) string { return filepath.Join(h, ".datawatch", "sandbox") },
		"beside default":  func(h string) string { return filepath.Join(h, ".datawatch-test") },
		"empty":           func(string) string { return "" },
		"the home folder": func(h string) string { return h },
	} {
		t.Run(name, func(t *testing.T) {
			home := sweepHome(t)
			if sweepStaleUserMCPEntry(dataDir(home)) {
				t.Error("swept for another data folder")
			}
			assertUserFile(t, home, staleUserMCP)
		})
	}
	t.Run("no home folder", func(t *testing.T) {
		cwd := t.TempDir()
		writeProjectMCP(t, cwd, staleUserMCP)
		t.Chdir(cwd)
		t.Setenv("HOME", "")
		if sweepStaleUserMCPEntry(".datawatch") {
			t.Error("swept without a home folder")
		}
		assertUserFile(t, cwd, staleUserMCP)
	})
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": a test binary never writes that file
func TestSweepStaleUserMCPEntry_TestBinaryLeavesTheFile(t *testing.T) {
	home := sweepHome(t)
	if sweepStaleUserMCPEntry(filepath.Join(home, ".datawatch")) {
		t.Error("a test binary swept")
	}
	assertUserFile(t, home, staleUserMCP)
}
