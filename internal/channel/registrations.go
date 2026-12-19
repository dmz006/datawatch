package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Time limits for the claude calls of the startup cleanup. They bound
// datawatch's own housekeeping: a call cut off here is tried again at the next
// start.
var (
	// `claude mcp list` connects to every configured server, and claude gives
	// one server 30 seconds to connect (31 s measured for a list with one
	// unreachable server). Four times that means the command itself is stuck.
	mcpListTimeout = 2 * time.Minute
	// `claude mcp remove` only edits a file (about 0.25 s measured). A launch
	// that registers a server can wait this long at most.
	mcpRemoveTimeout = 30 * time.Second
)

// registrationRecordFile is kept in the daemon's data folder.
const registrationRecordFile = "channel-mcp-registrations.json"

type registrationRecord struct {
	Names []string `json:"names"`
}

var (
	// regMu makes "may this entry be removed" and its removal one step, and no
	// registration can claim a name in the middle of it. It guards the two
	// variables below and the record file.
	regMu             sync.Mutex
	registeredThisRun = map[string]bool{}
	recordPath        string
)

// SetRegistrationRecord names the data folder that records the registrations
// this daemon makes. Call it once at startup, before the first registration and
// before CleanupStaleRegistrations. Without it the cleanup removes nothing.
func SetRegistrationRecord(dataDir string) {
	regMu.Lock()
	defer regMu.Unlock()
	recordPath = filepath.Join(dataDir, registrationRecordFile)
	registeredThisRun = map[string]bool{}
}

// claimRegistration marks name as registered in this run and records it. It
// runs before the first claude call of a registration: from here on the cleanup
// leaves the name alone, and a removal already under way has ended.
func claimRegistration(name string) (newRow string) {
	regMu.Lock()
	defer regMu.Unlock()
	registeredThisRun[name] = true
	names := recordedLocked()
	if !slices.Contains(names, name) {
		writeRecordLocked(append(names, name))
	}
	return addRowLocked(name)
}

// A ledger failure never fails a registration: the row is a record, not a gate.
func addRowLocked(name string) string {
	sessionID, ok := strings.CutPrefix(name, "datawatch-")
	ledger := ownership.Default()
	if !ok || len(ledger.Named(ownership.KindMCPRegistration, "", name)) > 0 {
		return ""
	}
	row, err := ledger.Register(ownership.Row{
		Kind:      ownership.KindMCPRegistration,
		Name:      name,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: sessionID},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "channel.claimRegistration"},
	})
	if err != nil {
		fmt.Printf("[channel] %s is not in the ownership ledger: %v\n", name, err)
	}
	return row.ID
}

func removeRowsLocked(name string) {
	ledger := ownership.Default()
	for _, row := range ledger.Named(ownership.KindMCPRegistration, "", name) {
		_, err := ledger.End(row.ID)
		if err == nil {
			_, err = ledger.Remove(row.ID, ownership.Evidence{})
		}
		if err != nil {
			fmt.Printf("[channel] ownership ledger: %v\n", err)
		}
	}
}

// closeRowsAfterFailedAdd keeps the ledger true when no entry came of a claim.
// With nothing removed and no new row, an earlier entry may still be there.
func closeRowsAfterFailedAdd(name, newRow string, oldRemoved bool) {
	regMu.Lock()
	defer regMu.Unlock()
	switch {
	case oldRemoved:
		removeRowsLocked(name)
	case newRow != "":
		if _, err := ownership.Default().NeverMade(newRow); err != nil {
			fmt.Printf("[channel] ownership ledger: %v\n", err)
		}
	}
}

func forgetRegistrationLocked(name string) {
	names := recordedLocked()
	if i := slices.Index(names, name); i >= 0 {
		writeRecordLocked(slices.Delete(names, i, i+1))
	}
}

func recordedLocked() []string {
	if recordPath == "" {
		return nil
	}
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		return nil
	}
	var r registrationRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		fmt.Printf("[channel] MCP registration record %s is unreadable: %v\n", recordPath, err)
		return nil
	}
	return r.Names
}

// writeRecordLocked never fails a registration: a name that cannot be recorded
// is only never removed by a later cleanup.
func writeRecordLocked(names []string) {
	if recordPath == "" {
		return
	}
	raw, err := json.Marshal(registrationRecord{Names: names})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(recordPath), 0o700)
	}
	if err == nil {
		err = os.WriteFile(recordPath+".tmp", raw, 0o600)
	}
	if err == nil {
		err = os.Rename(recordPath+".tmp", recordPath)
	}
	if err != nil {
		fmt.Printf("[channel] could not write the MCP registration record: %v\n", err)
	}
}

// CleanupStaleRegistrations removes old entries: channel.js ones (Go bridge), the legacy "datawatch" one, then session entries.
func CleanupStaleRegistrations(ctx context.Context, usingGoBridge bool, hostname string, isLive func(string) bool) {
	if usingGoBridge {
		if cleaned := cleanupStaleJS(ctx); len(cleaned) > 0 {
			fmt.Printf("[channel] removed stale JS-bridge MCP registration(s): %s\n", strings.Join(cleaned, ", "))
		}
	}
	removeIfStale(ctx, "datawatch", "user")
	ReconcileSessionEntries(ctx, hostname, isLive)
}

// cleanupStaleJS returns what it removed as name@scope.
func cleanupStaleJS(ctx context.Context) []string {
	var removed []string
	out, err := cleanupOutput(ctx, mcpListTimeout, "mcp", "list")
	if err != nil {
		return removed
	}
	for _, line := range strings.Split(string(out), "\n") {
		// Format: `<name>: <command...> - <status>`
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !strings.HasPrefix(name, "datawatch") || !strings.Contains(rest, "channel.js") {
			continue
		}
		if scope := removeIfStale(ctx, name, "user", "local", "project"); scope != "" {
			removed = append(removed, name+"@"+scope)
		}
	}
	return removed
}

// ReconcileSessionEntries removes the entries of sessions that are not live with `claude mcp remove -s user` only:
// the config is read, never written (other Claude processes write it), and `claude mcp list` is not run. isLive gets <hostname>-<id>.
func ReconcileSessionEntries(ctx context.Context, hostname string, isLive func(string) bool) {
	names, err := userConfigServerNames()
	if err != nil {
		fmt.Printf("[channel] MCP entry cleanup skipped, user config not readable: %v\n", err)
		return
	}
	var candidates []string
	regMu.Lock()
	recordedNames := recordedLocked()
	regMu.Unlock()
	for _, name := range names {
		if isSessionEntryName(name, hostname) || (isSessionEntry(name) && slices.Contains(recordedNames, name)) {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return
	}
	named, err := namesInRunningProcesses(ctx)
	if err != nil {
		fmt.Printf("[channel] MCP entry cleanup skipped, running processes not readable: %v\n", err)
		return
	}
	removed := 0
	for _, name := range candidates {
		if named[name] || isLive(strings.TrimPrefix(name, "datawatch-")) {
			continue
		}
		if removeSessionEntry(ctx, name) {
			removed++
		}
	}
	if removed > 0 {
		fmt.Printf("[channel] cleaned up %d stale MCP registration(s)\n", removed)
	}
}

func isSessionEntry(name string) bool {
	id, ok := strings.CutPrefix(name, "datawatch-")
	return ok && id != ""
}

// isSessionEntryName reports whether name is datawatch-<hostname>-<hex id>; the hex check keeps another
// hostname that starts with this one (dw and dw-test) out.
func isSessionEntryName(name, hostname string) bool {
	id, ok := strings.CutPrefix(name, "datawatch-"+hostname+"-")
	if !ok || id == "" || hostname == "" {
		return false
	}
	return strings.Trim(id, "0123456789abcdef") == ""
}

func userConfigServerNames() ([]string, error) {
	file, err := userConfigFile()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(file) // #nosec G304 -- claude's own user config
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	names := make([]string, 0, len(cfg.MCPServers))
	for name := range cfg.MCPServers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func userConfigFile() (string, error) {
	dir := claudeConfigDir
	if dir == "" {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if dir != "" {
		return filepath.Join(dir, ".claude.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude.json"), nil
}

// processArgs lists the command lines of every process of the host; a variable
// so a test can name a process that does not exist.
var processArgs = func(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, mcpRemoveTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "ps", "-eo", "args").Output() // #nosec G204 -- fixed argv
}

// namesInRunningProcesses returns the names running processes were started with (server:<name>):
// another daemon's sessions on this host are unknown here and their entries are not stale.
func namesInRunningProcesses(ctx context.Context) (map[string]bool, error) {
	out, err := processArgs(ctx)
	if err != nil {
		return nil, err
	}
	named := map[string]bool{}
	for _, field := range strings.Fields(string(out)) {
		if name, ok := strings.CutPrefix(field, "server:"); ok && name != "" {
			named[name] = true
		}
	}
	return named, nil
}

// removeSessionEntry removes one per-session entry unless a registration of this run claimed it;
// a removal that fails keeps its record, so a later pass tries again.
func removeSessionEntry(ctx context.Context, name string) bool {
	regMu.Lock()
	defer regMu.Unlock()
	if registeredThisRun[name] {
		return false
	}
	if _, err := cleanupOutput(ctx, mcpRemoveTimeout, "mcp", "remove", name, "-s", "user"); err != nil {
		return false
	}
	forgetRegistrationLocked(name)
	return true
}

// removeIfStale removes name from the first scope that has it, if the cleanup
// may remove it, and returns that scope ("" = nothing removed). A removal that
// fails keeps its record, so a later start tries again.
func removeIfStale(ctx context.Context, name string, scopes ...string) string {
	regMu.Lock()
	defer regMu.Unlock()
	if registeredThisRun[name] || !slices.Contains(recordedLocked(), name) {
		return ""
	}
	for _, scope := range scopes {
		if _, err := cleanupOutput(ctx, mcpRemoveTimeout, "mcp", "remove", name, "-s", scope); err == nil {
			forgetRegistrationLocked(name)
			removeRowsLocked(name)
			return scope
		}
	}
	return ""
}

// cleanupOutput runs one claude call of the cleanup under limit and ctx.
func cleanupOutput(ctx context.Context, limit time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	base := claudeCmd(args...)
	cmd := exec.CommandContext(ctx, claudeCliBin, args...) // #nosec G204 -- the configured claude binary, argv list
	cmd.Env = base.Env
	endProcessGroupOnCancel(cmd)
	// Do not wait on output pipes something it started still holds.
	cmd.WaitDelay = 5 * time.Second
	return cmd.Output()
}
