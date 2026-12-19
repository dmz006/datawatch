package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/channel"
)

func fakeClaudeCLI(t *testing.T) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\n", log)
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatal(err)
	}
	channel.SetClaudeBin(bin)
	channel.SetRegistrationRecord(t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "cfg"))
	t.Cleanup(func() { channel.SetClaudeBin("claude") })
	return func() string {
		raw, _ := os.ReadFile(log)
		return string(raw)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": without its channel file a session is registered
// at user scope once, with a warning; with the file it registers nothing.
func TestEnsureChannelEntry_RegistersTheOldWayOnlyWithoutTheFile(t *testing.T) {
	channel.SetBinaryHint("/opt/datawatch-channel")
	t.Cleanup(func() { channel.SetBinaryHint("") })
	calls := fakeClaudeCLI(t)
	f := newLaunchMCPFixture(t)
	project := t.TempDir()

	withFile := launchMCPSession("aaaa", "claude-code", project, false)
	f.preLaunch(t, withFile, "token-a", nil)
	ensureChannelEntry(withFile, "", map[string]string{"DATAWATCH_TOKEN": "token-a"})
	if strings.Contains(calls(), "mcp add") {
		t.Errorf("a session with its channel file was registered at user scope:\n%s", calls())
	}

	// A file where the launch folder should be makes the channel file unwritable.
	blocked := launchMCPSession("bbbb", "claude-code", project, false)
	if err := os.MkdirAll(filepath.Join(f.dataDir, "launch"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dataDir, "launch", blocked.TmuxSession), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		f.preLaunch(t, blocked, "token-b", nil)
		ensureChannelEntry(blocked, "", map[string]string{"DATAWATCH_TOKEN": "token-b"})
	})
	if channel.SessionChannelConfigPath(blocked.TmuxSession) != "" {
		t.Fatal("the channel file was written although its folder is blocked")
	}
	if n := strings.Count(calls(), "mcp add --scope user datawatch-host-bbbb"); n != 1 {
		t.Errorf("want the fallback registration once, got %d:\n%s", n, calls())
	}
	if !strings.Contains(out, "no channel file") {
		t.Errorf("no warning printed:\n%s", out)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": with its channel file a launch removes the user-level entry
// an earlier build left under the session's own name, so the launch file and the user config never both define it.
func TestEnsureChannelEntry_DropsTheEarlierBuildsUserEntryWithTheFile(t *testing.T) {
	calls := fakeClaudeCLI(t)
	cfgDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	user := `{"mcpServers":{"datawatch-host-cccc":{"type":"stdio","command":"x"}}}`
	if err := os.WriteFile(filepath.Join(cfgDir, ".claude.json"), []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newLaunchMCPFixture(t)
	sess := launchMCPSession("cccc", "claude-code", t.TempDir(), false)
	f.preLaunch(t, sess, "token-c", nil)
	if channel.SessionChannelConfigPath(sess.TmuxSession) == "" {
		t.Fatal("the channel file was not written, so the file branch is not what runs")
	}
	ensureChannelEntry(sess, "", map[string]string{"DATAWATCH_TOKEN": "token-c"})
	if !strings.Contains(calls(), "mcp remove datawatch-host-cccc -s user") {
		t.Errorf("the earlier build's user entry was not removed:\n%s", calls())
	}
}
