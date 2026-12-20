//go:build !windows

package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeClaude stands in for `claude mcp` over a folder holding one file per
// entry. `mcp list` takes its snapshot when it starts. A hold-list or
// hold-remove file makes the call wait until the matching go- file appears;
// only the first remove is held. Every wait ends on its own after 60 seconds.
type fakeClaude struct {
	t   *testing.T
	dir string
}

func newFakeClaude(t *testing.T) *fakeClaude {
	t.Helper()
	f := &fakeClaude{t: t, dir: t.TempDir()}
	lastFake = f
	t.Cleanup(func() { lastFake = nil })
	if err := os.MkdirAll(f.path("entries"), 0o700); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
d='%s'
echo "$*" >> "$d/calls"
hold() { i=0; while [ ! -e "$d/go-$1" ] && [ "$i" -lt 1200 ]; do sleep 0.05; i=$((i+1)); done; }
case "$2" in
list)
  snap=$(for f in "$d"/entries/*; do [ -e "$f" ] && printf '%%s: %%s - ok\n' "${f##*/}" "$(cat "$f")"; done)
  echo $$ > "$d/list-started"
  [ -e "$d/hold-list" ] && hold list
  printf '%%s\n' "$snap" ;;
add)
  printf '%%s' "$6" > "$d/entries/$5" ;;
remove)
  if [ -e "$d/hold-remove" ] && mkdir "$d/remove-held" 2>/dev/null; then hold remove; fi
  [ -e "$d/entries/$3" ] || exit 1
  rm -f "$d/entries/$3" ;;
esac
`, f.dir)
	bin := f.path("claude")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	oldBin, oldBridge, oldDir, oldArgs := claudeCliBin, channelBinPathForReg, claudeConfigDir, processArgs
	claudeCliBin, channelBinPathForReg, claudeConfigDir = bin, "/opt/datawatch-channel", f.path("cfg")
	processArgs = func(context.Context) ([]byte, error) { return []byte("ARGS\n/bin/sh\n"), nil }
	t.Cleanup(func() {
		f.touch("go-list")
		f.touch("go-remove")
		claudeCliBin, channelBinPathForReg, claudeConfigDir, processArgs = oldBin, oldBridge, oldDir, oldArgs
	})
	return f
}

func (f *fakeClaude) path(name string) string { return filepath.Join(f.dir, name) }

func (f *fakeClaude) touch(name string) { _ = os.WriteFile(f.path(name), nil, 0o600) }

func (f *fakeClaude) exists(name string) bool {
	_, err := os.Stat(f.path(name))
	return err == nil
}

func (f *fakeClaude) entry(name, command string) {
	f.t.Helper()
	if err := os.WriteFile(f.path(filepath.Join("entries", name)), []byte(command), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeClaude) has(name string) bool { return f.exists(filepath.Join("entries", name)) }

func (f *fakeClaude) syncUserConfig() {
	f.t.Helper()
	files, err := os.ReadDir(f.path("entries"))
	if err != nil {
		f.t.Fatal(err)
	}
	servers := map[string]any{}
	for _, e := range files {
		servers[e.Name()] = map[string]any{"type": "stdio", "command": "x"}
	}
	doc := map[string]any{"mcpServers": servers, "projects": map[string]any{"/p": map[string]any{"mcpServers": map[string]any{"datawatch-host-ffff": 1}}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(f.path("cfg"), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.path("cfg/.claude.json"), raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeClaude) calls() string {
	raw, _ := os.ReadFile(f.path("calls"))
	return string(raw)
}

// recorded writes the record an earlier daemon run on dataDir left behind.
func recorded(t *testing.T, dataDir string, names ...string) {
	t.Helper()
	b, err := json.Marshal(map[string][]string{"names": names})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "channel-mcp-registrations.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startCleanup(usingGoBridge bool, isLive func(string) bool) <-chan struct{} {
	done := make(chan struct{})
	if fake, ok := activeFake(); ok {
		fake.syncUserConfig()
	}
	go func() {
		defer close(done)
		CleanupStaleRegistrations(context.Background(), usingGoBridge, "host", isLive)
	}()
	return done
}

var lastFake *fakeClaude

func activeFake() (*fakeClaude, bool) { return lastFake, lastFake != nil }

func finished(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not finish", what)
	}
}

func noSession(string) bool { return false }

// A session is registered before it is saved, so the cleanup can find its entry
// and no session for it.
func TestCleanupKeepsAnEntryRegisteredInThisRun(t *testing.T) {
	f, data := newFakeClaude(t), t.TempDir()
	recorded(t, data, "datawatch-host-dead")
	f.entry("datawatch-host-dead", "/opt/datawatch-channel")
	SetRegistrationRecord(data)
	if err := RegisterSessionMCP("host-ab12", "", nil); err != nil {
		t.Fatal(err)
	}
	finished(t, "cleanup", startCleanup(true, noSession))
	if !f.has("datawatch-host-ab12") {
		t.Error("cleanup removed the entry a launch registered in this run")
	}
	if f.has("datawatch-host-dead") {
		t.Error("cleanup kept the stale entry an earlier run recorded")
	}
}

// The list the channel.js pass reads may be older than a resume that has since
// registered the same name again.
func TestCleanupKeepsAnEntryReRegisteredWhileItWasListing(t *testing.T) {
	f, data := newFakeClaude(t), t.TempDir()
	recorded(t, data, "datawatch-host-ab12", "datawatch-host-cd34")
	f.entry("datawatch-host-ab12", "node /old/channel.js")
	f.entry("datawatch-host-cd34", "node /old/channel.js")
	SetRegistrationRecord(data)
	f.touch("hold-list")
	done := startCleanup(true, func(string) bool { return true })
	waitUntil(t, "the cleanup's list", func() bool { return f.exists("list-started") })
	if err := RegisterSessionMCP("host-ab12", "", nil); err != nil {
		t.Fatal(err)
	}
	f.touch("go-list")
	finished(t, "cleanup", done)
	if !f.has("datawatch-host-ab12") {
		t.Error("cleanup removed the entry a resume had just registered")
	}
	if f.has("datawatch-host-cd34") {
		t.Error("cleanup kept the recorded channel.js entry nothing re-registered")
	}
}

// A removal already under way must not take away a registration made meanwhile.
func TestRegistrationDuringARemovalSurvivesIt(t *testing.T) {
	f, data := newFakeClaude(t), t.TempDir()
	recorded(t, data, "datawatch-host-ab12")
	f.entry("datawatch-host-ab12", "/opt/datawatch-channel")
	SetRegistrationRecord(data)
	f.touch("hold-remove")
	done := startCleanup(false, noSession)
	waitUntil(t, "the cleanup's removal", func() bool { return f.exists("remove-held") })
	registered := make(chan struct{})
	var regErr error
	go func() {
		defer close(registered)
		regErr = RegisterSessionMCP("host-ab12", "", nil)
	}()
	// A registration that does not wait for the removal ends within this time.
	// One that does wait is still waiting when it passes.
	select {
	case <-registered:
	case <-time.After(2 * time.Second):
	}
	f.touch("go-remove")
	finished(t, "cleanup", done)
	finished(t, "registration", registered)
	if regErr != nil {
		t.Fatal(regErr)
	}
	if !f.has("datawatch-host-ab12") {
		t.Error("the removal took away the registration made while it ran")
	}
}

// Rule changed on purpose (docs/operations.md "MCP Channel Cleanup"): an entry of this hostname with no
// live session goes, whichever data folder made it; everything else stays.
func TestCleanupRemovesStaleEntriesOfThisHostnameOnly(t *testing.T) {
	f := newFakeClaude(t)
	first, second := t.TempDir(), t.TempDir()
	SetRegistrationRecord(first)
	if err := RegisterSessionMCP("host-aaaa", "", nil); err != nil {
		t.Fatal(err)
	}
	f.entry("datawatch-host-bbbb", "/opt/datawatch-channel") // no record, this hostname
	f.entry("datawatch-host-cccc", "/opt/datawatch-channel") // no record, live session
	f.entry("datawatch-other-dddd", "/opt/datawatch-channel")
	f.entry("datawatch-host-test-eeee", "/opt/datawatch-channel") // another hostname that starts with this one
	f.entry("datawatch", "/opt/datawatch-channel")
	f.entry("datawatch-", "/opt/datawatch-channel")
	f.entry("homeassistant", "uvx ha-mcp")
	SetRegistrationRecord(second)
	finished(t, "the second daemon's cleanup", startCleanup(true, func(id string) bool { return id == "host-cccc" }))
	for _, gone := range []string{"datawatch-host-aaaa", "datawatch-host-bbbb"} {
		if f.has(gone) {
			t.Errorf("the stale entry %s of this hostname stayed", gone)
		}
	}
	for _, kept := range []string{"datawatch-host-cccc", "datawatch-other-dddd", "datawatch-host-test-eeee", "datawatch", "datawatch-", "homeassistant"} {
		if !f.has(kept) {
			t.Errorf("the cleanup removed %s", kept)
		}
	}
}

// A claude call that never answers ends at the limit, and its process with it.
func TestCleanupCallEndsAtItsTimeLimit(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	old := mcpListTimeout
	mcpListTimeout = 300 * time.Millisecond
	defer func() { mcpListTimeout = old }()
	f.touch("hold-list")
	done := startCleanup(true, noSession)
	finished(t, "cleanup against a list that never answers", done)
	raw, err := os.ReadFile(f.path("list-started"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the end of the listing process", func() bool { return syscall.Kill(pid, 0) != nil })
}

func reconcileOnce(t *testing.T, f *fakeClaude, live func(string) bool) {
	t.Helper()
	f.syncUserConfig()
	ReconcileSessionEntries(context.Background(), "host", live)
}

// Source: docs/operations.md "MCP Channel Cleanup": it reads the user config and runs `claude mcp remove`
// only; it never lists, adds or writes the config itself.
func TestReconcileUsesRemoveOnlyAndNeverWritesTheUserConfig(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	f.entry("datawatch-host-ab12", "x")
	f.entry("homeassistant", "x")
	f.syncUserConfig()
	before, err := os.ReadFile(f.path("cfg/.claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	reconcileOnce(t, f, func(string) bool { return false })
	after, err := os.ReadFile(f.path("cfg/.claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("the cleanup wrote the user config itself")
	}
	if f.has("datawatch-host-ab12") || !f.has("homeassistant") {
		t.Errorf("want the stale entry gone and homeassistant kept, calls:\n%s", f.calls())
	}
	calls := strings.Split(strings.TrimSpace(f.calls()), "\n")
	if len(calls) != 1 || calls[0] != "mcp remove datawatch-host-ab12 -s user" {
		t.Errorf("want one remove call and no list or add, got:\n%s", f.calls())
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a name a running process carries as server:<name>
// is not stale (another daemon's session).
func TestReconcileKeepsAnEntryARunningProcessNames(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	f.entry("datawatch-host-ab12", "x")
	f.entry("datawatch-host-cd34", "x")
	processArgs = func(context.Context) ([]byte, error) {
		return []byte("ARGS\nclaude --dangerously-load-development-channels server:datawatch-host-ab12 --add-dir /p\n"), nil
	}
	reconcileOnce(t, f, func(string) bool { return false })
	if !f.has("datawatch-host-ab12") {
		t.Error("the cleanup removed an entry a running process was started with")
	}
	if f.has("datawatch-host-cd34") {
		t.Error("the cleanup kept an entry nothing runs")
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a pass that cannot read its inputs does nothing.
func TestReconcileDoesNothingWhenItCannotReadItsInputs(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	f.entry("datawatch-host-ab12", "x")
	f.syncUserConfig()
	if err := os.WriteFile(f.path("cfg/.claude.json"), []byte(`{"mcpServers": {"datawatch-host-ab`), 0o600); err != nil {
		t.Fatal(err)
	}
	ReconcileSessionEntries(context.Background(), "host", func(string) bool { return false })
	f.syncUserConfig()
	processArgs = func(context.Context) ([]byte, error) { return nil, fmt.Errorf("no ps") }
	ReconcileSessionEntries(context.Background(), "host", func(string) bool { return false })
	if !f.has("datawatch-host-ab12") || f.calls() != "" {
		t.Errorf("want no claude call with an unreadable config or process list, got:\n%s", f.calls())
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": an entry registered in this run is not removed.
func TestReconcileKeepsAnEntryRegisteredInThisRun(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	if err := RegisterSessionMCP("host-ab12", "", nil); err != nil {
		t.Fatal(err)
	}
	reconcileOnce(t, f, func(string) bool { return false })
	if !f.has("datawatch-host-ab12") {
		t.Error("the cleanup removed an entry registered in this run")
	}
}

// captureOut returns what fn prints to stdout.
func captureOut(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = old
	_ = w.Close()
	raw, _ := io.ReadAll(r)
	return string(raw)
}

// Source: docs/operations.md "MCP Channel Cleanup": an entry this data folder recorded goes whatever its
// hostname; a recorded name that is not a session entry, and the bare "datawatch-", stay.
func TestReconcileRemovesARecordedEntryOfAnotherHostnameOnly(t *testing.T) {
	f := newFakeClaude(t)
	dir := t.TempDir()
	SetRegistrationRecord(dir)
	recorded(t, dir, "datawatch-other-dddd", "datawatch-", "homeassistant")
	f.entry("datawatch-other-dddd", "x")
	f.entry("datawatch-", "x")
	f.entry("homeassistant", "x")
	f.entry("datawatch-another-ffff", "x") // not recorded, not this hostname
	reconcileOnce(t, f, func(string) bool { return false })
	if f.has("datawatch-other-dddd") {
		t.Error("a recorded entry of another hostname stayed")
	}
	for _, kept := range []string{"datawatch-", "homeassistant", "datawatch-another-ffff"} {
		if !f.has(kept) {
			t.Errorf("the cleanup removed %s", kept)
		}
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a session entry is datawatch-<hostname>-<hex id>.
func TestIsSessionEntryNameWantsHostnameAndHexID(t *testing.T) {
	for _, c := range []struct {
		name, host string
		want       bool
	}{
		{"datawatch-host-ab12", "host", true},
		{"datawatch-host-", "host", false},
		{"datawatch-host-AB12", "host", false},
		{"datawatch-host-xyz", "host", false},
		{"datawatch-host-test-ab12", "host", false},
		{"other", "host", false},
		{"datawatch--ab12", "", false},
	} {
		if got := isSessionEntryName(c.name, c.host); got != c.want {
			t.Errorf("isSessionEntryName(%q, %q) = %v, want %v", c.name, c.host, got, c.want)
		}
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": the cleanup reads the user config where claude keeps
// it: a set config folder, else CLAUDE_CONFIG_DIR, else the home folder.
func TestUserConfigFileOrder(t *testing.T) {
	old := claudeConfigDir
	defer func() { claudeConfigDir = old }()
	envDir, home := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", envDir)
	t.Setenv("HOME", home)
	claudeConfigDir = "/set"
	if got, _ := userConfigFile(); got != "/set/.claude.json" {
		t.Errorf("set folder: %q", got)
	}
	claudeConfigDir = ""
	if got, _ := userConfigFile(); got != filepath.Join(envDir, ".claude.json") {
		t.Errorf("env folder: %q", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got, _ := userConfigFile(); got != filepath.Join(home, ".claude.json") {
		t.Errorf("home folder: %q", got)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": only server:<name> arguments name an entry.
func TestNamesInRunningProcessesTakesNamedServersOnly(t *testing.T) {
	old := processArgs
	defer func() { processArgs = old }()
	processArgs = func(context.Context) ([]byte, error) {
		return []byte("ARGS\nclaude server:datawatch-host-ab12 server: x server:datawatch-host-cd34\n"), nil
	}
	named, err := namesInRunningProcesses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(named) != 2 || !named["datawatch-host-ab12"] || !named["datawatch-host-cd34"] {
		t.Errorf("named = %v", named)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": with nothing that could be stale the process list is
// not read; with a list that cannot be read nothing is removed, and the pass says why.
func TestReconcileSkipsTheProcessListWithoutCandidatesAndStopsWithoutIt(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	reads := 0
	processArgs = func(context.Context) ([]byte, error) { reads++; return nil, fmt.Errorf("no ps") }
	f.entry("homeassistant", "x")
	reconcileOnce(t, f, func(string) bool { return false })
	if reads != 0 {
		t.Errorf("the process list was read %d time(s) with no candidate", reads)
	}
	f.entry("datawatch-host-ab12", "x")
	out := captureOut(t, func() { reconcileOnce(t, f, func(string) bool { return false }) })
	if !f.has("datawatch-host-ab12") || reads != 1 {
		t.Errorf("a candidate was removed without the process list (reads %d)", reads)
	}
	if !strings.Contains(out, "running processes not readable") {
		t.Errorf("the pass did not say why it stopped: %q", out)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a user config that cannot be read ends the pass with a
// line saying so.
func TestReconcileSaysWhenTheUserConfigIsUnreadable(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	f.entry("datawatch-host-ab12", "x")
	if err := os.MkdirAll(f.path("cfg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path("cfg/.claude.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := captureOut(t, func() { ReconcileSessionEntries(context.Background(), "host", func(string) bool { return false }) })
	if !f.has("datawatch-host-ab12") || !strings.Contains(out, "user config not readable") {
		t.Errorf("entry kept %v, output %q", f.has("datawatch-host-ab12"), out)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a removal that fails keeps the record, so a later pass
// tries again, and is not counted as cleaned up.
func TestReconcileKeepsTheRecordOfAFailedRemoval(t *testing.T) {
	f := newFakeClaude(t)
	dir := t.TempDir()
	SetRegistrationRecord(dir)
	recorded(t, dir, "datawatch-host-ab12")
	f.entry("datawatch-host-ab12", "x")
	f.syncUserConfig()
	if err := os.Remove(f.path("entries/datawatch-host-ab12")); err != nil { // claude no longer has it: its remove fails
		t.Fatal(err)
	}
	out := captureOut(t, func() { ReconcileSessionEntries(context.Background(), "host", func(string) bool { return false }) })
	if strings.Contains(out, "cleaned up") {
		t.Errorf("a failed removal was counted: %q", out)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, registrationRecordFile))
	if !strings.Contains(string(raw), "datawatch-host-ab12") {
		t.Errorf("the record of a failed removal is gone: %s", raw)
	}
}

var realProcessArgs = processArgs

// Source: docs/operations.md "MCP Channel Cleanup": the process list is the host's `ps -eo args`.
func TestProcessArgsListsThisTestProcess(t *testing.T) {
	out, err := realProcessArgs(context.Background())
	if err != nil {
		t.Skipf("no ps here: %v", err)
	}
	if !strings.Contains(string(out), "channel.test") {
		t.Errorf("the process list does not hold this test's own command line (%d bytes)", len(out))
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": a user config that does not exist holds no entries and
// is no error.
func TestReconcileTreatsAMissingUserConfigAsNoEntries(t *testing.T) {
	f := newFakeClaude(t)
	SetRegistrationRecord(t.TempDir())
	out := captureOut(t, func() { ReconcileSessionEntries(context.Background(), "host", func(string) bool { return false }) })
	if out != "" || f.calls() != "" {
		t.Errorf("a missing config gave output %q and calls %q", out, f.calls())
	}
}
