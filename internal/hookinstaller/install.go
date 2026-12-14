// Package hookinstaller — alpha.34a #202.
//
// Auto-installs Claude Code hook scripts into a session's project_dir
// at session spawn. The hooks POST Stop / PostToolUse / UserPromptSubmit
// events to the daemon's /api/sessions/<id>/hook-event endpoint so the
// PWA Status sub-tab can render live state.
//
// Layout written:
//
//	<project_dir>/.claude/settings.json   — operator-mergeable hook decls
//	<project_dir>/.claude/sprint/post-event.sh — POST helper
//	<project_dir>/.claude/sprint/.dw-env  — daemon URL + session ID (chmod 600, no token)
//
// IDEMPOTENT: existing settings.json is left intact if it already
// declares hooks. Existing post-event.sh is overwritten (script is
// deterministic). .dw-env is rewritten per session.

package hookinstaller

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dmz006/datawatch/internal/platformcontext"
)

// Install writes the .claude/sprint/* files into projectDir. Returns
// nil even if individual writes fail (best-effort; hook-installer
// failures must not block session spawn).
//
// It installs nothing, and says why, for a home folder or user-level settings,
// for a settings file it cannot read and parse in full, and where a commit
// could take what it writes.
//
// CHAINABLE: if settings.json already declares hooks, the daemon's
// hook entry (the one whose command path ends in
// `.claude/sprint/post-event.sh`) is APPENDED to each Stop /
// PostToolUse / UserPromptSubmit / SubagentStop array. Operator's
// existing entries are preserved + run alongside ours. We detect our
// own entry by path so re-installs are idempotent (no duplicates).
//
// VALIDATED EVERY SPAWN: this function is called from OnSessionStart
// for every claude-code session. It reads the current settings.json,
// merges, and writes back. If the operator has removed/edited hooks
// between sessions, we re-add ours.
//
// No token is ever written into the project folder; the last argument is
// ignored.
func Install(projectDir, sessionFullID, daemonURL, _ string) error {
	if projectDir == "" || sessionFullID == "" {
		return fmt.Errorf("hookinstaller: project_dir + session_id required")
	}
	// Everything that can refuse comes before the first write: never the
	// user's own settings, never a settings file that was not read in full,
	// and nothing that a commit could take.
	if err := refuseUserSettings(projectDir); err != nil {
		return err
	}
	doc, settingsMode, err := readSettings(filepath.Join(projectDir, settingsFile))
	if err != nil {
		return err
	}
	if err := refuseOthersFiles(projectDir); err != nil {
		return err
	}
	if err := keepOutOfCommits(projectDir); err != nil {
		return err
	}
	claudeDir := filepath.Join(projectDir, ".claude")
	sprintDir := filepath.Join(claudeDir, "sprint")
	if err := os.MkdirAll(sprintDir, 0o755); err != nil {
		return fmt.Errorf("hookinstaller: mkdir %s: %w", sprintDir, err)
	}

	// First, so that no file below is ever there without being ignored.
	if err := writeOwn(filepath.Join(projectDir, sprintIgnoreFile), []byte(sprintIgnore), 0o644); err != nil {
		return fmt.Errorf("hookinstaller: write %s: %w", sprintIgnoreFile, err)
	}

	// settings.json — chain into existing hooks dict.
	settingsPath := filepath.Join(claudeDir, "settings.json")
	_, statErr := os.Lstat(settingsPath)
	newSettings := os.IsNotExist(statErr)
	hookCmdBase := filepath.Join(sprintDir, "post-event.sh")
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	// wantGroup returns the hook group entry in the current Claude Code
	// nested format: {"hooks":[{"type":"command","command":"<cmd>"}]}.
	// An optional "matcher" key is omitted (defaults to empty = match all).
	wantGroup := func(cmd string) map[string]any {
		return map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": cmd}},
		}
	}
	// hasOurEntry scans an event array for a nested group entry that contains
	// our hookCmdBase. Only the new nested format is checked — old flat entries
	// {"type":"command","command":"..."} are left in place (they are ignored by
	// current Claude Code) but do NOT prevent a fresh nested entry from being
	// appended. This ensures sessions with stale flat entries get upgraded.
	hasOurEntry := func(arr []any) bool {
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			// New nested format only: {"hooks":[{"type":"command","command":"..."}]}
			if inner, ok := m["hooks"].([]any); ok {
				for _, ih := range inner {
					if im, ok := ih.(map[string]any); ok {
						if c, ok := im["command"].(string); ok && len(c) >= len(hookCmdBase) && c[:len(hookCmdBase)] == hookCmdBase {
							return true
						}
					}
				}
			}
		}
		return false
	}
	changed := false
	addIfMissing := func(eventName, cmd string, matcher ...string) {
		var arr []any
		switch v := hooks[eventName].(type) {
		case []any:
			arr = v
		case []map[string]any:
			for _, m := range v {
				arr = append(arr, m)
			}
		}
		if hasOurEntry(arr) {
			return // already present in either old or new format
		}
		group := wantGroup(cmd)
		if len(matcher) > 0 {
			group["matcher"] = matcher[0]
		}
		arr = append(arr, group)
		hooks[eventName] = arr
		changed = true
	}
	addIfMissing("Stop", hookCmdBase+" Stop")
	addIfMissing("PostToolUse", hookCmdBase+" PostToolUse $TOOL_NAME")
	addIfMissing("UserPromptSubmit", hookCmdBase+" UserPromptSubmit")
	addIfMissing("SubagentStop", hookCmdBase+" SubagentStop")
	// SessionStart re-delivers the platform context after the session
	// context is compacted or cleared. The matcher is a regex over the
	// SessionStart source ("startup", "resume", "clear", "compact");
	// stdout of a SessionStart hook is added to the session context.
	addIfMissing("SessionStart", hookCmdBase+" SessionStart", "compact|clear")
	doc["hooks"] = hooks
	if changed {
		if newSettings {
			if err := ignoreNewSettings(claudeDir); err != nil {
				return fmt.Errorf("hookinstaller: write .claude/.gitignore: %w", err)
			}
		}
		if err := writeSettings(settingsPath, doc, settingsMode); err != nil {
			return err
		}
	}

	// post-event.sh — deterministic; always rewrite.
	// BL303 S1: extended to parse TodoWrite stdin into structured tasks[].
	scriptBody := `#!/usr/bin/env bash
# datawatch hook event POST — auto-installed (BL303 S1).
# Args: $1 = event name (Stop/PostToolUse/UserPromptSubmit/SubagentStop)
#       $2 = optional tool name (PostToolUse only)
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# .dw-env names the latest session started in this folder. A session's own
# environment names itself, and wins: two sessions can share a folder.
OWN_SESSION_ID="${DATAWATCH_SESSION_ID:-}"
[[ -f "$SCRIPT_DIR/.dw-env" ]] && source "$SCRIPT_DIR/.dw-env"
# The session's own credential first, then a TOKEN the user exported.
# The credential is never written into this folder.
TOKEN="${DATAWATCH_HOOK_TOKEN:-${TOKEN:-}}"
SESSION_ID="${OWN_SESSION_ID:-${SESSION_ID:-}}"
DAEMON_URL="${DAEMON_URL:-${DATAWATCH_BASE_URL:-}}"
EVENT="${1:-}"
TOOL="${2:-}"
[[ -z "$EVENT" ]] && exit 0

# SessionStart (compact/clear): print the platform context to stdout so
# claude-code adds it to the session context. No daemon POST.
if [[ "$EVENT" == "SessionStart" ]]; then
  [[ -f "$SCRIPT_DIR/platform-context.txt" ]] && cat "$SCRIPT_DIR/platform-context.txt"
  exit 0
fi

# No session: someone is running claude here by hand.
[[ -z "$SESSION_ID" ]] && exit 0

# Read stdin (Claude Code passes hook data as JSON for PostToolUse).
STDIN_DATA=""
if [[ "$EVENT" == "PostToolUse" ]]; then
  STDIN_DATA=$(cat 2>/dev/null || true)
fi

# Start from state.json base payload.
PAYLOAD='{}'
if [[ -f "$SCRIPT_DIR/state.json" ]]; then
  PAYLOAD=$(cat "$SCRIPT_DIR/state.json" 2>/dev/null || echo '{}')
fi

# BL303: parse TodoWrite output into structured tasks[] array.
# Requires jq; gracefully skips if jq unavailable or data malformed.
if [[ "$TOOL" == "TodoWrite" && -n "$STDIN_DATA" ]] && command -v jq &>/dev/null; then
  TASKS=$(echo "$STDIN_DATA" | jq -c '[
    .tool_input.todos // [] | .[] |
    {
      id: (.id // (.content | @base64 | .[0:8])),
      title: .content,
      status: (if .status == "completed" then "completed"
               elif .status == "in_progress" then "in_progress"
               else "pending" end)
    }
  ]' 2>/dev/null || echo "null")
  if [[ "$TASKS" != "null" && "$TASKS" != "[]" ]]; then
    PAYLOAD=$(echo "$PAYLOAD" | jq --argjson t "$TASKS" '. + {tasks: $t}' 2>/dev/null || echo "$PAYLOAD")
  fi
fi

curl -ks -X POST "${DAEMON_URL:-https://localhost:8443}/api/sessions/${SESSION_ID}/hook-event" \
  -H "Content-Type: application/json" \
  ${TOKEN:+-H "Authorization: Bearer ${TOKEN}"} \
  -d "{\"event\":\"${EVENT}\",\"tool\":\"${TOOL}\",\"payload\":${PAYLOAD}}" \
  >/dev/null 2>&1 || true
`
	scriptPath := filepath.Join(sprintDir, "post-event.sh")
	if err := writeOwn(scriptPath, []byte(scriptBody), 0o755); err != nil {
		return fmt.Errorf("hookinstaller: write post-event.sh: %w", err)
	}

	// platform-context.txt — printed by the SessionStart hook.
	ctxPath := filepath.Join(sprintDir, "platform-context.txt")
	if err := writeOwn(ctxPath, []byte(platformcontext.PlatformContext+"\n"), 0o644); err != nil {
		return fmt.Errorf("hookinstaller: write platform-context.txt: %w", err)
	}

	// .dw-env — rewritten per session. It sits in the project folder, so it
	// never holds a token.
	envBody := fmt.Sprintf("DAEMON_URL=%s\nSESSION_ID=%s\n", daemonURL, sessionFullID)
	envPath := filepath.Join(sprintDir, ".dw-env")
	if err := writeOwn(envPath, []byte(envBody), 0o600); err != nil {
		return fmt.Errorf("hookinstaller: write .dw-env: %w", err)
	}

	return nil
}

// Cleanup removes the .claude/sprint/.dw-env file written by Install, and no
// other file of that name.
// Best-effort. Leaves settings.json + post-event.sh intact so the
// operator's project state is preserved between sessions.
func Cleanup(projectDir string) error {
	if projectDir == "" {
		return nil
	}
	envPath := filepath.Join(projectDir, ".claude", "sprint", ".dw-env")
	if body, found, err := regularFile(envPath); err == nil && found && ownEnvFile(body) {
		_ = os.Remove(envPath)
	}
	return nil
}
