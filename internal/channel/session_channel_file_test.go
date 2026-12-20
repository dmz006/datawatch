package channel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func withBridgeHint(t *testing.T, path string) {
	t.Helper()
	old := channelBinPathForReg
	SetBinaryHint(path)
	t.Cleanup(func() { channelBinPathForReg = old })
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: a session's own entry is in
// its private launch file channel-mcp.json and nowhere else.
func TestWriteSessionChannelConfigHoldsOnlyTheSessionsOwnEntry(t *testing.T) {
	withBridgeHint(t, "/opt/datawatch-channel")
	data := t.TempDir()
	path, err := WriteSessionChannelConfig(data, "cs-host-ab12", "host-ab12", "", map[string]string{"DATAWATCH_TOKEN": "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(data, "launch", "cs-host-ab12", SessionChannelFileName); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg MCPProjectConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != 1 {
		t.Fatalf("want exactly one server, got %d", len(cfg.MCPServers))
	}
	spec, ok := cfg.MCPServers["datawatch-host-ab12"]
	if !ok {
		t.Fatalf("the entry is not named for its session: %v", cfg.MCPServers)
	}
	if spec.Env["CLAUDE_SESSION_ID"] != "host-ab12" || spec.Env["DATAWATCH_CHANNEL_PORT"] != "0" || spec.Env["DATAWATCH_TOKEN"] != "tok" {
		t.Errorf("env = %v", spec.Env)
	}
	for _, p := range []string{filepath.Dir(path), path} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0o600)
		if fi.IsDir() {
			want = 0o700
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
	if got := SessionChannelConfigPath("cs-host-ab12"); got != path {
		t.Errorf("SessionChannelConfigPath = %q, want %q", got, path)
	}
	if got := SessionChannelServers("cs-host-ab12"); len(got) != 1 {
		t.Errorf("SessionChannelServers = %v", got)
	}
	if got := SessionChannelConfigPath("cs-host-zzzz"); got != "" {
		t.Errorf("a session without a file got %q", got)
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry (the
// launch folder goes with the session).
func TestRemoveSessionMCPConfigRemovesTheChannelFileToo(t *testing.T) {
	withBridgeHint(t, "/opt/datawatch-channel")
	data := t.TempDir()
	path, err := WriteSessionChannelConfig(data, "cs-host-ab12", "host-ab12", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := WriteSessionChannelConfig(data, "cs-host-cd34", "host-cd34", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveSessionMCPConfig(data, "cs-host-ab12"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("the launch folder stayed: %v", err)
	}
	if SessionChannelConfigPath("cs-host-ab12") != "" {
		t.Error("the path of a removed file is still given")
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("another session's file went with it: %v", err)
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: session-mcp.json and
// channel-mcp.json stay two files, never both entries in one.
func TestChannelFileAndSessionFileStaySeparate(t *testing.T) {
	withBridgeHint(t, "/opt/datawatch-channel")
	data := t.TempDir()
	if _, err := WriteSessionMCPConfig(data, "cs-host-ab12", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSessionChannelConfig(data, "cs-host-ab12", "host-ab12", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := SessionMCPServers("cs-host-ab12"); len(got) != 1 || got[ProjectMCPEntryName].Command == "" {
		t.Errorf("session file servers = %v", got)
	}
	if got := SessionChannelServers("cs-host-ab12"); len(got) != 1 || got["datawatch-host-ab12"].Command == "" {
		t.Errorf("channel file servers = %v", got)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": an entry an earlier build registered is dropped at the
// next launch; a session without one costs no claude call.
func TestDropUserEntryRemovesOnlyAnExistingEntryOfThatSession(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	f.entry("datawatch-host-ab12", "x")
	f.entry("datawatch-host-cd34", "x")
	f.syncUserConfig()
	DropUserEntry("host-ab12")
	DropUserEntry("host-ef56")
	if f.has("datawatch-host-ab12") || !f.has("datawatch-host-cd34") {
		t.Errorf("want only host-ab12 dropped, calls:\n%s", f.calls())
	}
	if want := "mcp remove datawatch-host-ab12 -s user\n"; f.calls() != want {
		t.Errorf("calls = %q, want %q", f.calls(), want)
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: a session with no channel file, or
// a name that cannot name a folder, has no channel path and no channel servers.
func TestSessionChannelPathAndServersAreEmptyWithoutAFile(t *testing.T) {
	withBridgeHint(t, "/opt/datawatch-channel")
	data := t.TempDir()
	if _, err := WriteSessionChannelConfig(data, "cs-host-ee55", "host-ee55", "", nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = RemoveSessionMCPConfig(data, "cs-host-ee55") }()
	if SessionChannelConfigPath("cs-host-ee55") == "" || len(SessionChannelServers("cs-host-ee55")) != 1 {
		t.Error("a session with its file has no channel path or servers")
	}
	// After a daemon restart the package has no record of the file, only the data folder.
	launchMu.Lock()
	delete(channelFiles, "cs-host-ee55")
	launchMu.Unlock()
	SetLaunchRoot(data)
	defer SetLaunchRoot("")
	if want := filepath.Join(data, "launch", "cs-host-ee55", SessionChannelFileName); SessionChannelConfigPath("cs-host-ee55") != want {
		t.Errorf("after a restart the path is %q, want %q", SessionChannelConfigPath("cs-host-ee55"), want)
	}
	for _, name := range []string{"cs-host-nofile", "a/b", ""} {
		if p := SessionChannelConfigPath(name); p != "" {
			t.Errorf("%q: path %q", name, p)
		}
		if s := SessionChannelServers(name); s != nil {
			t.Errorf("%q: servers %v", name, s)
		}
	}
}
