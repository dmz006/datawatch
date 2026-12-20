//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seedOwnEntryUser(t *testing.T, home string, names []string) {
	t.Helper()
	writeUserConfig(t, home, names)
	if err := os.WriteFile(filepath.Join(home, "user-entries"), []byte(strings.Join(names, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": each claude-code launch also removes the stale datawatch-<hostname>-<id>
// entries of sessions that are gone, so an entry that appears after the start cleanup is removed by the next launch.
func TestSessions_PerLaunchCleanupRemovesAStaleEntryAfterStart(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	dead := "datawatch-" + startupHostname + "-dead1"
	beef := "datawatch-" + startupHostname + "-beef1"
	d := startStartupDaemonAs(t, startupVariant{
		shortMux: true,
		claude: func(calls, home string) string {
			return strings.NewReplacer("@CALLS@", calls, "@HOME@", home).Replace(ownEntryClaude)
		},
		seedHome: func(home string) { seedOwnEntryUser(t, home, []string{"homeassistant", dead}) },
	}, "")
	d.release()
	d.waitFor("a health answer", d.healthy)
	d.waitFor("the start cleanup to remove the dead entry", func() bool {
		return strings.Join(userEntryNames(t, d.home), ",") == "homeassistant"
	})

	seedOwnEntryUser(t, d.home, []string{"homeassistant", beef})
	d.startClaudeSession(t, "lane-stale", "")
	t.Cleanup(func() {
		resp, err := d.client().Post(d.baseURL+"/api/sessions/kill", "application/json", strings.NewReader(`{"session_name":"lane-stale"}`))
		if err == nil {
			_ = resp.Body.Close()
		}
	})
	d.waitFor("the launch to remove the stale entry", func() bool {
		return strings.Join(userEntryNames(t, d.home), ",") == "homeassistant"
	})
}

// Source: docs/operations.md "MCP Channel Cleanup": a session whose channel file cannot be written is registered at user scope
// the old way, so the launch never names a server that exists nowhere.
func TestSessions_BlockedChannelFileRegistersTheOldWay(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{
		shortMux: true,
		claude: func(calls, home string) string {
			return strings.NewReplacer("@CALLS@", calls, "@HOME@", home).Replace(ownEntryClaude)
		},
		seed: func(dataDir string) {
			if err := os.WriteFile(filepath.Join(dataDir, "launch"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		seedHome: func(home string) { seedOwnEntryUser(t, home, []string{"homeassistant"}) },
	}, "")
	d.release()
	d.waitFor("a health answer", d.healthy)

	d.startClaudeSession(t, "lane-blocked", "")
	t.Cleanup(func() {
		resp, err := d.client().Post(d.baseURL+"/api/sessions/kill", "application/json", strings.NewReader(`{"session_name":"lane-blocked"}`))
		if err == nil {
			_ = resp.Body.Close()
		}
	})
	d.waitFor("the fallback user-level registration", func() bool {
		return strings.Contains(d.callLog(), "mcp add --scope user datawatch-"+startupHostname+"-")
	})
}
