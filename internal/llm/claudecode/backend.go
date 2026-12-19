// Package claudecode implements the LLM backend for Anthropic's claude-code CLI.
package claudecode

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/channel"
	"github.com/dmz006/datawatch/internal/gitguard"
	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/scratch"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

func init() {
	llm.Register(New("claude"))
}

// Backend runs claude-code in a tmux session.
type Backend struct {
	binaryPath      string
	skipPermissions bool   // pass --dangerously-skip-permissions
	channelEnabled  bool   // pass --dangerously-load-development-channels server:datawatch
	sessionName     string // optional display name (--name flag)
	// permissionMode (v5.27.5) — passed to claude as
	// `--permission-mode <value>`. Empty = let claude pick its
	// default. The "plan" mode is the design-without-writing
	// flavour useful for PRD decomposition + design-review
	// sessions. Mutually exclusive with skipPermissions: when
	// permissionMode is non-empty, --dangerously-skip-permissions
	// is suppressed (the operator's explicit mode wins).
	permissionMode string
	// launchPermissionMode is the mode the session being launched or
	// restarted asked for itself. Empty = permissionMode, the configured one.
	launchPermissionMode string
	// model (v5.27.5) — passed to claude as `--model <value>`.
	// Either an alias ("sonnet", "opus", "haiku") or a full name
	// ("claude-sonnet-5"). Empty = claude default.
	model string
	// effort (v5.27.5) — passed to claude as `--effort <value>`.
	// One of: low | medium | high | xhigh | max. Empty = default.
	effort string
	// chrome (v8.8.3) — when non-nil, passes --chrome (true) or
	// --no-chrome (false) to claude at launch. Nil = omit flag.
	chrome *bool
	// excludeAncestorClaudeMd — when true, Launch/LaunchResume pass
	// `--settings {"claudeMdExcludes":[...]}` listing every CLAUDE.md in an
	// ancestor of the project directory, so autonomous workers don't read
	// other sessions' Session:/Task: guardrail lines. Off by default.
	excludeAncestorClaudeMd bool
	// workerProfile — when Profile.Name is non-empty, Launch/LaunchResume
	// materialize this resolved worker session profile into the command
	// (see profileFlags). Zero value = non-profile command line.
	workerProfile WorkerProfileLaunch
}

// New creates a claude-code backend. binaryPath defaults to "claude".
func New(binaryPath string) llm.Backend {
	if binaryPath == "" {
		binaryPath = "claude"
	}
	return &Backend{binaryPath: binaryPath}
}

// NewWithOptions creates a claude-code backend with options.
func NewWithOptions(binaryPath string, skipPermissions bool, channelEnabled bool) llm.Backend {
	if binaryPath == "" {
		binaryPath = "claude"
	}
	return &Backend{binaryPath: binaryPath, skipPermissions: skipPermissions, channelEnabled: channelEnabled}
}

// SetPermissionMode (v5.27.5) — operator override forwarded to
// `--permission-mode` at launch. Caller's responsibility to validate
// the value against claude's known modes; an unknown value will
// just make claude error out at launch with its own message.
// This is the configured mode, set once at daemon start.
func (b *Backend) SetPermissionMode(mode string) { b.permissionMode = mode }

// SetLaunchPermissionMode sets the mode of the one session about to launch or
// restart; "" falls back to the configured mode. The session manager calls it
// on every launch: the backend is a shared singleton.
func (b *Backend) SetLaunchPermissionMode(mode string) { b.launchPermissionMode = mode }

// SetModel (v5.27.5) — alias or full name forwarded to `--model`.
func (b *Backend) SetModel(model string) { b.model = model }

// Model returns the explicit model the backend will pass to the CLI as
// --model, or "" when none was set (in which case the CLI's own default
// would apply — datawatch refuses such a launch upstream, see the session
// manager's explicit-model backstop).
func (b *Backend) Model() string { return b.model }

// SetEffort (v5.27.5) — effort level forwarded to `--effort`.
func (b *Backend) SetEffort(effort string) { b.effort = effort }

// ClearEffort drops any effort level left by an earlier launch, so the next
// launch carries no --effort flag. The backend is a shared singleton: without
// this a session that names no effort would run at the previous session's.
func (b *Backend) ClearEffort() { b.effort = "" }

// SetExcludeAncestorClaudeMd — opt-in: hide ancestor-directory CLAUDE.md files
// (never the project's own or ~/.claude/CLAUDE.md) from the launched claude.
// Set explicitly on every launch: the backend is a shared singleton.
func (b *Backend) SetExcludeAncestorClaudeMd(on bool) { b.excludeAncestorClaudeMd = on }

// WorkerStartingContextFileName is the file name — in the session working
// directory — of the worker starting context the launcher writes and hands
// to Claude Code with --append-system-prompt.
const WorkerStartingContextFileName = "worker-starting-context.md"

// newLaunchDir creates the private folder (mode 0700, a fresh name per
// launch) that holds one session's launch files and records it for the
// session-end release (internal/llm/scratch). The folder lives under the
// system temp directory, never under the project directory.
func newLaunchDir(tmuxSession string) (string, error) {
	dir, err := os.MkdirTemp("", "datawatch-launch-"+scratchNamePart(tmuxSession)+"-*")
	if err != nil {
		return "", fmt.Errorf("create launch folder: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("restrict launch folder: %w", err)
	}
	scratch.RecordPath(tmuxSession, dir)
	return dir, nil
}

// scratchNamePart keeps a session name usable inside a temp folder name.
func scratchNamePart(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, s)
}

// WorkerProfileLaunch carries a resolved worker session profile
// (internal/workerprofile) plus the inputs the launcher needs to
// materialize it. The caller resolves and validates the profile; this
// struct is launch-time data only.
type WorkerProfileLaunch struct {
	// Profile is the resolved profile. An empty Profile.Name means "no
	// profile applied" and the launch command is byte-identical to the
	// non-profile launch.
	Profile workerprofile.WorkerProfile
	// MCPServers is the set of MCP server specs available to the
	// session; only the ones Profile.MCP selects end up in the
	// per-session MCP config the worker is pinned to.
	MCPServers map[string]channel.MCPServerSpec
	// Starting supplies the pieces of the starting context block (role,
	// task spec, constraints, rules) — see
	// autonomous.BuildWorkerStartingContext. Starting.Profile is filled
	// from Profile itself at build time.
	Starting autonomous.StartingContextInput
}

// SetWorkerProfile applies the resolved worker profile to the next
// Launch / LaunchResume: the session is pinned to the per-session MCP
// config with the strict flag, the tools allow-list maps to
// --allowedTools, skills-off maps to "skills": false in the --settings
// JSON, and the starting context is written to the working directory
// and appended to the system prompt. Pass a zero WorkerProfileLaunch
// (or call ClearWorkerProfile) for the non-profile command line.
func (b *Backend) SetWorkerProfile(w WorkerProfileLaunch) { b.workerProfile = w }

// ClearWorkerProfile drops any worker profile previously set on this
// backend and restores the non-profile launch command.
func (b *Backend) ClearWorkerProfile() { b.workerProfile = WorkerProfileLaunch{} }

// WorkerProfileName returns the name of the worker profile applied to
// this backend's launches, or "" when no profile is applied.
func (b *Backend) WorkerProfileName() string { return b.workerProfile.Profile.Name }

// ancestorClaudeMds returns the absolute path of every existing CLAUDE.md in
// a strict ancestor of projectDir, nearest parent first. projectDir's own
// CLAUDE.md and anything beneath it are never included.
func ancestorClaudeMds(projectDir string) []string {
	dir := filepath.Clean(projectDir)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	var out []string
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		p, ok := claudeMdIn(dir)
		if !ok {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// claudeMdIn returns the path of the CLAUDE.md entry directly inside dir, and
// false when that entry is not contained in dir. gitguard.ContainedEntry does
// the symlink-aware check; the prefix test on the value that is returned is
// repeated here, behind an early return, so the one path handed to os.Stat is
// the one that was checked. A symlinked CLAUDE.md is accepted as the link
// itself, wherever it points.
func claudeMdIn(dir string) (string, bool) {
	entry, err := gitguard.ContainedEntry(dir, filepath.Join(dir, "CLAUDE.md"))
	if err != nil {
		return "", false
	}
	sep := string(filepath.Separator)
	dirPrefix := strings.TrimSuffix(filepath.Clean(dir), sep) + sep
	if !strings.HasPrefix(entry, dirPrefix) {
		return "", false
	}
	return filepath.Clean(entry), true
}

// settingsFlag returns the ` --settings '<json>'` flag for projectDir:
// the claudeMdExcludes list (ancestor-exclusion launch) and, when a
// worker profile is applied with skills turned off, "skills": false.
// Returns "" when nothing applies.
func (b *Backend) settingsFlag(projectDir string, w WorkerProfileLaunch) string {
	var vals map[string]any
	if b.excludeAncestorClaudeMd {
		paths := ancestorClaudeMds(projectDir)
		if len(paths) > 0 {
			vals = map[string]any{"claudeMdExcludes": paths}
		}
	}
	// skills=false is a per-launch worker-profile toggle
	// (WorkerProfile.Skills); it rides the same --settings JSON as
	// claudeMdExcludes and is emitted only when a profile is applied
	// with skills turned off.
	if w.Profile.Name != "" && !w.Profile.Skills {
		if vals == nil {
			vals = map[string]any{}
		}
		vals["skills"] = false
	}
	if vals == nil {
		return ""
	}
	js, err := json.Marshal(vals)
	if err != nil {
		return ""
	}
	return " --settings " + shellQuote(string(js))
}

// profileFlags materializes the applied worker profile (if any) for the
// session and returns the Claude Code flags it maps to. It writes two files
// into a private per-session folder (newLaunchDir: owner-only, outside the
// project directory, removed at session end through the scratch inventory):
//
//   - worker-mcp.json (channel.WorkerMCPConfigFileName): the per-session
//     MCP config (0600, atomic) naming exactly the servers the profile's
//     MCP selection allows. The launch carries --strict-mcp-config, so no
//     other MCP configuration applies to the session;
//   - worker-starting-context.md (WorkerStartingContextFileName):
//     the deterministic starting context block
//     (autonomous.BuildWorkerStartingContext), passed to Claude Code via
//     --append-system-prompt. The file is read by the shell at launch
//     time ($(cat …)) so the typed line stays short no matter how large
//     the context is.
//
// With no profile applied (zero WorkerProfileLaunch) it returns "" and
// writes nothing, so the launch command is byte-identical to the
// non-profile launch.
//
// The mapping is one-way: the profile's tools allow-list becomes
// --allowedTools. Profiles carry no deny-list, and the launcher never
// emits a flag that disallows tools for a worker profile.
func (b *Backend) profileFlags(projectDir, tmuxSession string, w WorkerProfileLaunch) (flags string, err error) {
	p := w.Profile
	if p.Name == "" {
		return "", nil
	}
	if projectDir == "" {
		return "", newProfileApplyError(p.Name, fmt.Errorf("projectDir is required"))
	}
	if err := workerprofile.Validate(p); err != nil {
		return "", newProfileApplyError(p.Name, err)
	}

	// Both launch files go to a private per-session folder, never the
	// project directory: the MCP config can hold the session's live API
	// token, and two launches into one project folder must not share a file.
	launchDir, err := newLaunchDir(tmuxSession)
	if err != nil {
		return "", newProfileApplyError(p.Name, err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(launchDir) // a failed apply leaves nothing behind
		}
	}()

	// MCP selection: pin the session to exactly the allowed servers.
	mcpPath, err := channel.WriteWorkerMCPConfig(launchDir, p.MCP, w.MCPServers)
	if err != nil {
		return "", newProfileApplyError(p.Name, err)
	}
	flags = " --strict-mcp-config --mcp-config " + shellQuote(mcpPath)

	// Tools: the allow-list maps to --allowedTools. Entries are
	// comma-joined because an entry may itself contain spaces
	// (e.g. "Bash(git add:*)").
	if p.Tools.Mode == workerprofile.ToolsAllow {
		flags += " --allowedTools " + shellQuote(strings.Join(p.Tools.Allow, ","))
	}

	// Starting context: build it deterministically from the profile plus
	// the caller's starting pieces, write it to the session working
	// directory, and pass its full text to Claude Code.
	ctxInput := w.Starting
	ctxInput.Profile = p
	ctxPath := filepath.Join(launchDir, WorkerStartingContextFileName)
	if ctxErr := os.WriteFile(ctxPath, []byte(autonomous.BuildWorkerStartingContext(ctxInput)), 0o600); ctxErr != nil {
		return "", newProfileApplyError(p.Name, fmt.Errorf("write starting context: %w", ctxErr))
	}
	flags += " --append-system-prompt \"$(cat " + shellQuote(ctxPath) + ")\""

	return flags, nil
}

// profileEnv returns the env assignment (with a leading space) a profile
// launch needs, or "" for a non-profile launch (byte-identical command).
//
// Cause of the "connected but tools not listed" report: a profile launch
// pins the session with --strict-mcp-config, and Claude Code's default
// (auto) tool search only defers MCP tools once their schemas pass a
// context threshold; otherwise they are inlined, and when the model's tool
// list is trimmed they never show up. ENABLE_TOOL_SEARCH=true always defers
// MCP tool schemas behind the ToolSearch tool, so the datawatch tools are
// discoverable by name while the first-turn context stays small. The server
// entry name ("datawatch") matches worker-mcp.json, so no name change is
// needed; the per-session channel name is only used for the development flag.
func profileEnv(w WorkerProfileLaunch, profileFlags string) string {
	if w.Profile.Name == "" || w.Profile.MCP.Mode == workerprofile.MCPNone ||
		!strings.Contains(profileFlags, "--strict-mcp-config") {
		return ""
	}
	return " ENABLE_TOOL_SEARCH=true"
}

// SetChrome (v8.8.3) — passes --chrome or --no-chrome to claude at launch.
// Nil means neither flag is passed (let claude use its default).
func (b *Backend) SetChrome(enabled bool) { b.chrome = &enabled }

// ChannelEnabled reports whether the launch hands the task over through the
// channel bridge instead of the command line, so the daemon must deliver it.
func (b *Backend) ChannelEnabled() bool { return b.channelEnabled }

func (b *Backend) Name() string                   { return "claude-code" }
func (b *Backend) SupportsInteractiveInput() bool { return true }
func (b *Backend) HasToolAccess() bool            { return true }

// SetSessionName sets a display name for the Claude session (--name flag).
func (b *Backend) SetSessionName(name string) { b.sessionName = name }

// deriveSessionUUID generates a deterministic UUID v5 from a session name.
// This allows resuming by the same UUID without needing to capture it.
func deriveSessionUUID(name string) string {
	// UUID v5 namespace (URL namespace from RFC 4122)
	ns := "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	h := sha1.New()
	// Parse namespace UUID bytes
	nsClean := strings.ReplaceAll(ns, "-", "")
	nsBytes, _ := hex.DecodeString(nsClean)
	h.Write(nsBytes)
	h.Write([]byte(name))
	sum := h.Sum(nil)
	// Set version 5 and variant bits
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func (b *Backend) Version() string {
	out, err := exec.Command(b.binaryPath, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Launch sends the claude command into the tmux session, running in projectDir.
// It uses --add-dir to grant claude-code permission to the project directory.
// Set NO_COLOR=1 so output is clean text without ANSI escape sequences.
// When task is empty, claude is started in interactive mode (no task argument).
// When task is provided, it is passed as the initial prompt.
// preFlagsStr returns flags that must appear BEFORE --add-dir (variadic flags like --dangerously-load-development-channels).
// channelName overrides the default "datawatch" channel server name (for per-session channels).
func (b *Backend) preFlagsStr(channelName string) string {
	var flags string
	if b.channelEnabled {
		if channelName == "" {
			channelName = "datawatch"
		}
		// The development flag alone: Claude Code keeps the development bypass per
		// entry, and passing --channels as well does not extend it to the channel,
		// so the channel's events were dropped without an error. The consent
		// dialog that this flag shows is answered from the screen (see
		// startup_dialog.go), not from the command line. The flag is variadic and
		// must come before --add-dir.
		flags += " --dangerously-load-development-channels server:" + channelName
	}
	return flags
}

// postFlagsStr returns flags that go after --add-dir.
func (b *Backend) postFlagsStr() string {
	var flags string
	// v5.27.5 — explicit permission mode wins over the legacy
	// --dangerously-skip-permissions shortcut. Operators who
	// configure both intend the explicit mode (e.g. "plan" for
	// PRD design sessions) — silently dropping skipPermissions
	// avoids the conflict claude would otherwise complain about.
	mode := b.launchPermissionMode
	if mode == "" {
		mode = b.permissionMode
	}
	switch {
	case mode != "":
		flags += " --permission-mode " + shellQuote(mode)
	case b.skipPermissions:
		flags += " --dangerously-skip-permissions"
	}
	if b.model != "" {
		flags += " --model " + shellQuote(b.model)
	}
	if b.effort != "" {
		flags += " --effort " + shellQuote(b.effort)
	}
	if b.sessionName != "" {
		flags += " --name " + shellQuote(llm.PrintableText(b.sessionName))
	}
	if b.chrome != nil {
		if *b.chrome {
			flags += " --chrome"
		} else {
			flags += " --no-chrome"
		}
	}
	return flags
}

// sessionChannelName derives the per-session MCP channel name from the tmux session name.
// tmuxSession is "cs-{hostname}-{sessionID}" → channel name is "datawatch-{hostname}-{sessionID}".
func sessionChannelName(tmuxSession string) string {
	// Strip the "cs-" prefix to get the full session ID
	fullID := strings.TrimPrefix(tmuxSession, "cs-")
	if fullID == "" {
		return "datawatch"
	}
	return "datawatch-" + fullID
}

// launchChannelName is the server name the development flag gets. Claude Code accepts a
// channel only from a configured server with exactly that name. A strict
// profile launch configures nothing but its own MCP file, where the bridge is
// "datawatch"; any other launch has its own entry in its channel launch file.
func launchChannelName(tmuxSession string, w WorkerProfileLaunch, profileFlags string) string {
	if strings.Contains(profileFlags, "--strict-mcp-config") && w.Profile.MCP.Includes(channel.ProjectMCPEntryName) {
		if _, ok := w.MCPServers[channel.ProjectMCPEntryName]; ok {
			return channel.ProjectMCPEntryName
		}
	}
	return sessionChannelName(tmuxSession)
}

func (b *Backend) channelFileFlag(tmuxSession, profileFlags string) string {
	if !b.channelEnabled || strings.Contains(profileFlags, "--strict-mcp-config") {
		return ""
	}
	if path := channel.SessionChannelConfigPath(tmuxSession); path != "" {
		return " --mcp-config " + shellQuote(path)
	}
	return ""
}

func (b *Backend) Launch(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
	return b.LaunchWithProfile(ctx, b.workerProfile, task, tmuxSession, projectDir, logFile)
}

// exitTail ends the typed line, after the agent command(s). It keeps the
// agent's exit status, runs cleanup, and prints the completion line only for
// status 0. Any other status prints the failure line the session package reads
// (DATAWATCH_CLAUDE_FAILED). The typed line itself carries "$_dw_rc", so its
// echo in the pane never reads as that line.
func exitTail(cleanup string) string {
	return `_dw_rc=$?; ` + cleanup + `[ "$_dw_rc" = 0 ] || { echo "DATAWATCH_CLAUDE_FAILED: claude exited with status $_dw_rc"; false; } && echo 'DATAWATCH_COMPLETE: claude done'`
}

// LaunchWithProfile is Launch with the worker profile passed for this one
// launch only. The backend is a shared instance, so nothing is stored on it:
// concurrent launches each carry their own profile. A zero WorkerProfileLaunch
// builds exactly the command line Launch builds without a profile.
func (b *Backend) LaunchWithProfile(ctx context.Context, w WorkerProfileLaunch, task, tmuxSession, projectDir, logFile string) error {
	_, err := b.LaunchWithProfileFallback(ctx, w, task, tmuxSession, projectDir, logFile)
	return err
}

// LaunchWithProfileFallback is LaunchWithProfile, except that a profile which
// cannot be applied does not fail the launch: the session starts with no
// profile and the apply error text is returned as fallbackReason (empty when
// the profile applied, or when there was no profile). See launchFlags.
func (b *Backend) LaunchWithProfileFallback(ctx context.Context, w WorkerProfileLaunch, task, tmuxSession, projectDir, logFile string) (fallbackReason string, err error) {
	profileFlags, fallbackReason, err := b.launchFlags(projectDir, tmuxSession, w)
	if err != nil {
		return "", err
	}
	pre := b.preFlagsStr(launchChannelName(tmuxSession, w, profileFlags)) + b.channelFileFlag(tmuxSession, profileFlags)
	post := b.postFlagsStr() + profileFlags

	// Derive a deterministic session ID from the tmux session name so that
	// LaunchResume can later --resume the same conversation by deriving the
	// same UUID from the datawatch full_id (tmuxSession minus the "cs-" prefix).
	fullID := strings.TrimPrefix(tmuxSession, "cs-")
	if fullID != "" {
		sessionUUID := deriveSessionUUID(fullID)
		post += " --session-id " + shellQuote(sessionUUID)
	}

	var cmd string
	if task == "" || b.channelEnabled {
		cmd = fmt.Sprintf("cd %s && %s NO_COLOR=1%s %s%s --add-dir %s%s; %s",
			shellQuote(projectDir), llm.ClaudeSuggestionsOff, profileEnv(w, profileFlags), b.binaryPath, pre, shellQuote(projectDir), post, exitTail(""))
	} else {
		// Task is delivered via a scratch file ($(cat 'path')) so the typed
		// line stays tmux-send-keys-friendly; rm -f cleanup runs right
		// before the completion marker. See taskArgExpr.
		argExpr, cleanup := taskArgExpr(tmuxSession, task)
		cmd = fmt.Sprintf("cd %s && %s NO_COLOR=1%s %s%s --add-dir %s%s %s; %s",
			shellQuote(projectDir), llm.ClaudeSuggestionsOff, profileEnv(w, profileFlags), b.binaryPath, pre, shellQuote(projectDir), post, argExpr, exitTail(cleanup))
	}

	if err := llm.SendKeys(ctx, tmuxSession, cmd); err != nil {
		return fallbackReason, fmt.Errorf("launch claude-code in %s: %w", tmuxSession, err)
	}
	return fallbackReason, nil
}

// ResumeKeepsTask implements llm.ResumeKeepsTask: a resumed claude-code
// conversation already holds the original task in its context, so a
// no-override restart should not resend the full task text.
func (b *Backend) ResumeKeepsTask() bool { return true }

// LaunchResume resumes a prior claude-code conversation using --resume SESSION_ID.
// If resumeID is not a UUID, it's treated as a session name and the deterministic
// UUID is derived from it.
// If --resume fails (e.g. conversation not found for pre-fix sessions), falls back
// to a fresh launch with --session-id so future restarts will work.
func (b *Backend) LaunchResume(ctx context.Context, task, tmuxSession, projectDir, logFile, resumeID string) error {
	return b.LaunchResumeWithProfile(ctx, b.workerProfile, task, tmuxSession, projectDir, logFile, resumeID)
}

// LaunchResumeWithProfile is LaunchResume with the worker profile passed for
// this one launch only (see LaunchWithProfile).
func (b *Backend) LaunchResumeWithProfile(ctx context.Context, w WorkerProfileLaunch, task, tmuxSession, projectDir, logFile, resumeID string) error {
	_, err := b.LaunchResumeWithProfileFallback(ctx, w, task, tmuxSession, projectDir, logFile, resumeID)
	return err
}

// LaunchResumeWithProfileFallback is LaunchResumeWithProfile with the profile
// fallback of LaunchWithProfileFallback.
func (b *Backend) LaunchResumeWithProfileFallback(ctx context.Context, w WorkerProfileLaunch, task, tmuxSession, projectDir, logFile, resumeID string) (fallbackReason string, err error) {
	profileFlags, fallbackReason, err := b.launchFlags(projectDir, tmuxSession, w)
	if err != nil {
		return "", err
	}
	pre := b.preFlagsStr(launchChannelName(tmuxSession, w, profileFlags)) + b.channelFileFlag(tmuxSession, profileFlags)
	post := b.postFlagsStr() + profileFlags

	// If resumeID is not a UUID, derive the deterministic UUID from the name
	actualResumeID := resumeID
	if !isUUID(resumeID) {
		actualResumeID = deriveSessionUUID(resumeID)
	}

	// Build resume command and fresh-launch fallback.
	// If --resume exits non-zero (conversation not found), fall back to a fresh
	// launch with --session-id so the deterministic UUID is established for
	// future restarts.
	quotedDir := shellQuote(projectDir)
	quotedUUID := shellQuote(actualResumeID)
	base := fmt.Sprintf("cd %s && %s NO_COLOR=1%s", quotedDir, llm.ClaudeSuggestionsOff, profileEnv(w, profileFlags))
	claudeBase := fmt.Sprintf("%s%s --add-dir %s%s", b.binaryPath, pre, quotedDir, post)

	// One task-delivery expression (the scratch-file $(cat 'path') from
	// taskArgExpr, or empty when task is "") is reused on both the
	// --resume and the --session-id fallback halves, with a single rm -f
	// cleanup after the fallback — so the typed line carries only the
	// short scratch-file path rather than the task text twice.
	argExpr, cleanup := taskArgExpr(tmuxSession, task)
	resumeCmd := fmt.Sprintf("%s %s --resume %s %s", base, claudeBase, quotedUUID, argExpr)
	fallbackCmd := fmt.Sprintf("%s %s --session-id %s %s", base, claudeBase, quotedUUID, argExpr)

	// The braces matter: without them "cd && resume || cd && fresh" also
	// starts the fresh launch after a resume that worked, and that launch's
	// exit status would be the one reported.
	cmd := fmt.Sprintf("%s || { %s; }; %s", resumeCmd, fallbackCmd, exitTail(cleanup))
	if err := llm.SendKeys(ctx, tmuxSession, cmd); err != nil {
		return fallbackReason, fmt.Errorf("resume claude-code in %s: %w", tmuxSession, err)
	}
	return fallbackReason, nil
}

// writeTaskFile writes task text to a scratch file instead of embedding it
// inline in the shell command sent to the pane. Mirrors the pi backend's
// writeTaskFile for the same reason: typing a multi-KB task spec inline via
// `tmux send-keys` hits tmux's "command too long" limit and makes the
// terminal echo the whole thing back into the pane before the agent's own
// output starts. Reading it back with `$(cat 'file')` keeps the *typed* line
// short while claude still receives the exact same content.
func writeTaskFile(tmuxSession, task string) (string, error) {
	f, err := os.CreateTemp("", "datawatch-claudecode-task-"+strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, tmuxSession)+"-*.txt")
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck
	if _, err := f.WriteString(task); err != nil {
		os.Remove(f.Name()) //nolint:errcheck
		return "", err
	}
	// Session-end ownership: record the task-capture file under the session's
	// tmux name so its end path releases any that the run left behind (the
	// launch command's own rm -f already handles the normal case).
	scratch.RecordPath(tmuxSession, f.Name())
	return f.Name(), nil
}

// taskArgExpr returns the shell expression delivering task text as a quoted
// positional argument — as a single-quoted command substitution of
// cat reading the scratch file, `"$(cat 'path')"` — plus the rm -f cleanup to
// append after the main command. Empty task yields empty strings so callers
// build byte-identical commands to the pre-file-delivery behavior.
func taskArgExpr(tmuxSession, task string) (argExpr, cleanup string) {
	if task == "" {
		return "", ""
	}
	if path, err := writeTaskFile(tmuxSession, task); err == nil {
		quoted := shellQuote(path)
		return fmt.Sprintf("$(cat %s)", quoted), fmt.Sprintf("rm -f %s; ", quoted)
	}
	return "'" + escapeForShell(task) + "'", ""
}

// isUUID checks if a string looks like a UUID (8-4-4-4-12 hex pattern).
func isUUID(s string) bool {
	parts := strings.Split(s, "-")
	if len(parts) != 5 {
		return false
	}
	expected := []int{8, 4, 4, 4, 12}
	for i, p := range parts {
		if len(p) != expected[i] {
			return false
		}
		for _, c := range p {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

// escapeForShell shell-escapes s for use inside single quotes
// (fallback path in taskArgExpr when the scratch file cannot be written).
func escapeForShell(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
