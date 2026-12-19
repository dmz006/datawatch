//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ownEntryClaude is the stand-in claude of the test below (not the real claude; see the card's probe and live check):
// it keeps the user-level list in HOME, answers mcp add/remove/list, and records each launch (--add-dir) and its file.
const ownEntryClaude = `#!/bin/sh
H='@HOME@'
echo "$*" >> '@CALLS@'
regen() {
  { printf '{"mcpServers":{'; s=''
    while IFS= read -r n; do
      [ -n "$n" ] || continue
      printf '%s"%s":{"type":"stdio","command":"x"}' "$s" "$n"; s=','
    done < "$H/user-entries"
    printf '}}'; } > "$H/.claude.json.tmp" && mv "$H/.claude.json.tmp" "$H/.claude.json"
}
case "$1" in
--version) echo "2.1.353 (Claude Code)"; exit 0 ;;
mcp)
  case "$2" in
  add) echo "$5" >> "$H/user-entries"; regen ;;
  remove) grep -vxF "$3" "$H/user-entries" > "$H/user-entries.tmp"; mv "$H/user-entries.tmp" "$H/user-entries"; regen ;;
  list) while IFS= read -r n; do echo "$n: x - ok"; done < "$H/user-entries" ;;
  esac
  exit 0 ;;
esac
case " $* " in *" --add-dir "*) ;; *) exit 0 ;; esac
prev=''
for a in "$@"; do
  if [ "$prev" = "--mcp-config" ]; then cp "$a" "$H/mcpfile.$$"; fi
  prev="$a"
done
{ echo "LAUNCH $$"; for a in "$@"; do printf 'ARG %s\n' "$a"; done; } >> "$H/launches"
sleep 120
`

type ownEntryLaunch struct {
	pid  string
	args []string
}

func (l ownEntryLaunch) flagValues(flag string) []string {
	var out []string
	for i, a := range l.args {
		if a == flag && i+1 < len(l.args) {
			out = append(out, l.args[i+1])
		}
	}
	return out
}

func (l ownEntryLaunch) has(flag string) bool {
	for _, a := range l.args {
		if a == flag {
			return true
		}
	}
	return false
}

func readLaunches(home string) []ownEntryLaunch {
	raw, _ := os.ReadFile(filepath.Join(home, "launches"))
	var out []ownEntryLaunch
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "LAUNCH "):
			out = append(out, ownEntryLaunch{pid: strings.TrimPrefix(line, "LAUNCH ")})
		case strings.HasPrefix(line, "ARG ") && len(out) > 0:
			out[len(out)-1].args = append(out[len(out)-1].args, strings.TrimPrefix(line, "ARG "))
		}
	}
	return out
}

func userEntryNames(t *testing.T, home string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range cfg.MCPServers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (d *startupDaemon) startClaudeSession(t *testing.T, name, extra string) {
	t.Helper()
	pd := filepath.Join(d.data, "prd-worktrees", name)
	if err := os.MkdirAll(pd, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"task":"","backend":"claude-code","model":"haiku","project_dir":"` + pd + `","name":"` + name + `"` + extra + `}`
	resp, err := d.client().Post(d.baseURL+"/api/sessions/start", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("start %s: %d %s", name, resp.StatusCode, raw)
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: a session's own entry is in its
// launch file, nothing per session in the user config, stale entries removed. Stand-in: ownEntryClaude.
func TestSessions_OwnChannelEntryOnlyAndNothingInUserConfig(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	stale := []string{"datawatch-" + startupHostname + "-dead1", "datawatch-" + startupHostname + "-dead2"}
	d := startStartupDaemonAs(t, startupVariant{
		shortMux: true,
		claude: func(calls, home string) string {
			return strings.NewReplacer("@CALLS@", calls, "@HOME@", home).Replace(ownEntryClaude)
		},
		seedHome: func(home string) {
			names := append([]string{"homeassistant"}, stale...)
			writeUserConfig(t, home, names)
			if err := os.WriteFile(filepath.Join(home, "user-entries"), []byte(strings.Join(names, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}, "")
	d.release()
	d.waitFor("a health answer", d.healthy)
	d.waitFor("the start cleanup to remove the stale entries", func() bool {
		return strings.Join(userEntryNames(t, d.home), ",") == "homeassistant"
	})

	normal := []string{"own-a", "own-b", "own-c"}
	for _, n := range normal {
		d.startClaudeSession(t, n, "")
	}
	d.startClaudeSession(t, "lane-d", `,"worker_profile_name":"datawatch-tools"`)
	t.Cleanup(func() {
		for _, n := range append(append([]string{}, normal...), "lane-d") {
			resp, err := d.client().Post(d.baseURL+"/api/sessions/kill", "application/json", strings.NewReader(`{"session_name":"`+n+`"}`))
			if err == nil {
				_ = resp.Body.Close()
			}
		}
	})
	d.waitFor("the four launches", func() bool { return len(readLaunches(d.home)) >= 4 })

	if strings.Contains(d.callLog(), "mcp add") {
		t.Errorf("a session entry was added to the user config:\n%s", d.callLog())
	}
	if got := userEntryNames(t, d.home); strings.Join(got, ",") != "homeassistant" {
		t.Errorf("user-level servers = %v, want only homeassistant", got)
	}

	var own []string
	lanes := 0
	for _, l := range readLaunches(d.home) {
		files := l.flagValues("--mcp-config")
		if l.has("--strict-mcp-config") {
			lanes++
			if len(files) != 1 || strings.Join(l.flagValues("--dangerously-load-development-channels"), "") != "server:datawatch" {
				t.Errorf("the lane's line changed: %v", l.args)
			}
			continue
		}
		channels := l.flagValues("--dangerously-load-development-channels")
		if len(files) != 1 || len(channels) != 1 || !strings.HasPrefix(channels[0], "server:datawatch-"+startupHostname+"-") {
			t.Errorf("a normal launch lacks its channel flag or its one --mcp-config: %v", l.args)
			continue
		}
		raw, err := os.ReadFile(filepath.Join(d.home, "mcpfile."+l.pid))
		if err != nil {
			t.Errorf("no copy of the launch file for %v: %v", l.args, err)
			continue
		}
		var cfg struct {
			MCPServers map[string]struct {
				Env map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(channels[0], "server:")
		spec, ok := cfg.MCPServers[name]
		if len(cfg.MCPServers) != 1 || !ok || spec.Env["CLAUDE_SESSION_ID"] != strings.TrimPrefix(name, "datawatch-") {
			t.Errorf("the launch file of %s holds %v, want exactly its own entry", name, cfg.MCPServers)
		}
		effective := append(userEntryNames(t, d.home), name)
		var daemonNamed []string
		for _, n := range effective {
			if strings.HasPrefix(n, "datawatch-") {
				daemonNamed = append(daemonNamed, n)
			}
		}
		if len(daemonNamed) != 1 || daemonNamed[0] != name {
			t.Errorf("%s would load %v, want only its own datawatch- entry", name, daemonNamed)
		}
		own = append(own, name)
	}
	if len(own) != len(normal) || lanes != 1 {
		t.Errorf("want %d normal launches and 1 lane, got %d and %d\nlaunches: %v", len(normal), len(own), lanes, readLaunches(d.home))
	}
	if len(own) == len(normal) {
		sort.Strings(own)
		for i := 1; i < len(own); i++ {
			if own[i] == own[i-1] {
				t.Errorf("two sessions share the entry %s", own[i])
			}
		}
	}
}
