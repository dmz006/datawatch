package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/gitguard"
	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/ollama"
	"github.com/dmz006/datawatch/internal/llm/backends/opencode"
	"github.com/dmz006/datawatch/internal/llm/backends/openwebui"
	"github.com/dmz006/datawatch/internal/platformcontext"
	"github.com/dmz006/datawatch/internal/resources"
	"github.com/dmz006/datawatch/internal/secfile"
	"github.com/dmz006/datawatch/internal/session/runproof"
	"github.com/dmz006/datawatch/internal/spendledger"
	"github.com/dmz006/datawatch/internal/toolsettings"
	"github.com/dmz006/datawatch/internal/workerprofile"
	"github.com/fsnotify/fsnotify"
)

// ansiEscapeRe matches ANSI terminal escape sequences including:
// - CSI sequences: \x1b[...X
// - OSC sequences: \x1b]...(\x07|\x1b\\)
// - tmux passthrough: \x1bPtmux;...\x1b\\
// - DCS/PM/APC sequences: \x1bP...\x1b\\ , \x1b^...\x1b\\ , \x1b_...\x1b\\
// - Simple two-byte escapes: \x1bX where X is in [@-Z\\-_]
// - DEC private two-byte escapes: \x1b7, \x1b8, \x1b=, \x1b> (cursor save/restore, keypad mode)
// An OSC payload ends at its first terminator and never contains ESC, so output
// between two OSC sequences is not swallowed as one long payload.
var ansiEscapeRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1bP[^\x1b]*\x1b\\|\x1b_[^\x1b]*\x1b\\|\x1b\^[^\x1b]*\x1b\\|\x1b(?:[78=>]|[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])`)

// cursorForwardRe matches ANSI cursor-forward sequences: \x1b[Nc where N >= 1.
// TUI applications (e.g. claude-code) use these instead of literal space characters.
var cursorForwardRe = regexp.MustCompile(`\x1b\[(\d+)C`)

// cursorColumnRe matches ANSI cursor-column-absolute sequences: \x1b[G or \x1b[NG.
// Claude Code / ink TUIs use these to reposition within a line when rewriting
// progress text. Stripping them to "" concatenates the surrounding words; replace
// with a single space so "restart\x1b[Gthe daemon" becomes "restart the daemon".
var cursorColumnRe = regexp.MustCompile(`\x1b\[(\d*)G`)

// cursorPosRe matches cursor-absolute-position: \x1b[row;colH or \x1b[row;colf.
// Same word-concatenation risk as cursor-column — replace with a space.
var cursorPosRe = regexp.MustCompile(`\x1b\[(\d*);(\d*)[Hf]`)

// cursorBackRe matches cursor-backward sequences: \x1b[D or \x1b[ND.
// These can appear between overwritten words and cause concatenation.
var cursorBackRe = regexp.MustCompile(`\x1b\[(\d*)D`)

// matchesCompletionPattern reports whether pat appears at the start of any
// CR-separated visual segment in line.
//
// TUI renderers (e.g. Claude Code) use bare \r to overwrite content in place,
// so DATAWATCH_COMPLETE: may follow a \r rather than being at the very start of
// the full log line. In tool-using turns the marker is also preceded by a Unicode
// visual-indicator rune (e.g. ⎿ U+237F, ● U+25CF) that the TUI places at the
// start of the assistant-turn block — before the pattern text. For long/multi-field
// completion lines the TUI inserts a cursor-column escape (e.g. \x1b[3G) between
// the indicator rune and the pattern text with no whitespace separator. StripANSI
// is applied per-segment (after \r-split) to remove those residual sequences before
// the non-ASCII rune loop, because ESC (0x1B≤127) would otherwise cause the loop
// to stop early and leave the escape in place.
func matchesCompletionPattern(line, pat string) bool {
	for _, seg := range strings.Split(line, "\r") {
		// Per-segment StripANSI: the full-line strip applied before this call
		// handles most sequences, but when an indicator rune (e.g. ●) is followed
		// directly by a CSI escape (e.g. \x1b[3G) with no whitespace, the
		// non-ASCII rune loop below would stop at ESC (0x1B≤127) and leave the
		// escape in seg, causing HasPrefix to fail.
		seg = StripANSI(strings.TrimSpace(seg))
		seg = strings.TrimSpace(seg)
		// Strip leading non-ASCII indicator runes emitted by the TUI (e.g. ⎿, ●)
		// and any spaces that immediately follow them.
		for len(seg) > 0 {
			r, size := utf8.DecodeRuneInString(seg)
			if r <= 127 {
				break
			}
			seg = strings.TrimLeft(seg[size:], " \t")
		}
		if strings.HasPrefix(seg, pat) {
			return true
		}
	}
	return false
}

// StripANSI removes ANSI escape sequences from s, expanding cursor-forward
// sequences (\x1b[NC) into N literal space characters and replacing cursor-
// positioning sequences (column-absolute, position, backward) with a single
// space to preserve word boundaries in raw pipe-pane terminal logs.
func StripANSI(s string) string {
	// 1. Expand cursor-forward into equivalent spaces.
	s = cursorForwardRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := cursorForwardRe.FindStringSubmatch(m)
		if len(sub) < 2 {
			return ""
		}
		var n int
		_, _ = fmt.Sscanf(sub[1], "%d", &n)
		if n > 80 {
			n = 80 // cap to avoid runaway padding
		}
		result := make([]byte, n)
		for i := range result {
			result[i] = ' '
		}
		return string(result)
	})
	// 2. Replace cursor-positioning sequences with a space so that adjacent
	// words on the same visual line (separated only by a repositioning code)
	// are not concatenated when the sequence is stripped.
	s = cursorColumnRe.ReplaceAllString(s, " ")
	s = cursorPosRe.ReplaceAllString(s, " ")
	s = cursorBackRe.ReplaceAllString(s, " ")
	// 3. Strip all remaining ANSI escape sequences.
	return ansiEscapeRe.ReplaceAllString(s, "")
}

// Rate-limit detection moved to rate_limit_lines.go: a per-backend table
// of recorded line starts (see that file's comment for the matching rule,
// and the testdata/rate_limit_lines README for provenance), evaluated
// against the session's BackendFamily with an anchored (line-start) match.
// The flat-substring check remains available when an operator configures
// rate_limit_patterns.

// Completion detection patterns. All matched against the trimmed
// prompt line via strings.HasPrefix.
//
// v6.11.7 — reverted v6.11.6's aggressive natural-language patterns.
// "Done!", "All done", and similar phrases appear constantly in
// claude-code prose, not just at task end. When the daemon restarted
// and replayed the last bit of pane buffer, these false-fired and
// marked sessions as complete prematurely → operator's PWA stopped
// reconnecting because the session was now in a terminal state.
//
// Reverted to the pre-v6.11.6 marker-only set. The right way to
// add natural-language detection is via configurable per-backend
// patterns in cfg.Detection.CompletionPatterns; that lets the
// operator opt in with project-specific phrasing and unit-test the
// matchers before they go live globally.
var completionPatterns = []string{
	"DATAWATCH_COMPLETE:",
}

// Input needed patterns (explicit protocol)
var inputNeededPatterns = []string{
	"DATAWATCH_NEEDS_INPUT:",
}

// Claude Code self-update notice. v9.0.66 — found live 2026-10-14 on
// one-shot workers 348b/258d: after an auto-update the CLI shows
// "✔ Update installed · /restart to apply" as one segment of its footer
// row (wording captured verbatim in testdata/claude_self_update_dialog.txt,
// matching public CLI issue reports). It is a passive notice, not a modal:
// it takes no focus and the CLI keeps working, so it must never be read as
// a prompt, a rate limit, or a stall, and no key is sent for it (Enter
// would submit the input box, Esc would interrupt a running turn). Matched
// case-insensitively as substrings against its own flat list (the
// rate-limit table in rate_limit_lines.go is anchored and separate). Each
// entry
// carries the update-specific wording; the generic "Enter to confirm" /
// "Esc to cancel" footer belongs to other dialogs and is NOT used here.
var selfUpdatePatterns = []string{
	"Update installed · /restart to apply",
	"Update installed · Restart to apply",
	"Update installed - /restart to apply", // ASCII fallback for the middle dot
}

// MCP failure detection pattern — triggers auto-retry via /mcp command
var mcpFailedPattern = "MCP server failed"

// effectivePromptPatterns returns patterns from config or hardcoded fallback.
func (m *Manager) effectivePromptPatterns() []string {
	if d := m.detectionRules(); len(d.PromptPatterns) > 0 {
		return d.PromptPatterns
	}
	return promptPatterns
}

// effectiveRateLimitPatterns returns the fingerprint/audit input for the
// effective rate-limit match set.
//
// Operator-configured rate_limit_patterns (config global or per-LLM) is
// used as-is — that list keeps the flat-substring behavior for lines. When
// unset, the built-in per-backend table (rate_limit_lines.go) is flattened
// including the backend family names it is keyed by, so any change to a
// built-in entry — a phrase or the backend it belongs to — recomputes the
// patterns_version digest.
func (m *Manager) effectiveRateLimitPatterns() []string {
	if d := m.detectionRules(); len(d.RateLimitPatterns) > 0 {
		return d.RateLimitPatterns
	}
	return builtinRateLimitPatternsFlat()
}

func (m *Manager) effectiveCompletionPatterns() []string {
	if d := m.detectionRules(); len(d.CompletionPatterns) > 0 {
		return d.CompletionPatterns
	}
	return completionPatterns
}

func (m *Manager) effectiveInputNeededPatterns() []string {
	if d := m.detectionRules(); len(d.InputNeededPatterns) > 0 {
		return d.InputNeededPatterns
	}
	return inputNeededPatterns
}

// effectiveSelfUpdatePatterns mirrors the other effective*Patterns
// accessors. There is deliberately no detection config override: the
// notice only ever leads to "do nothing, keep going", so there is nothing
// for an operator to tune.
func (m *Manager) effectiveSelfUpdatePatterns() []string {
	return selfUpdatePatterns
}

// matchesSelfUpdateDialog reports whether line carries Claude Code's
// "Update installed · /restart to apply" notice.
func (m *Manager) matchesSelfUpdateDialog(line string) bool {
	lower := strings.ToLower(line)
	for _, pat := range m.effectiveSelfUpdatePatterns() {
		if strings.Contains(lower, strings.ToLower(pat)) {
			return true
		}
	}
	return false
}

// selfUpdateNoteDebounce bounds how often one session's update notice is
// logged and counted as activity — the TUI redraws its footer constantly.
const selfUpdateNoteDebounce = 10 * time.Second

// noteSelfUpdateDialog handles a sighting of the CLI's self-update notice.
// The investigation (docs/plans/2026-10-14-cli-self-update-dialog-recovery.md)
// confirmed the notice is a passive footer that needs no keystroke, so the
// recovery is: log it once per debounce window and refresh the session's
// activity timestamp (without changing state) so nothing reads the notice
// as a stall. Returns true when the sighting was handled, false when it
// fell inside the debounce window.
func (m *Manager) noteSelfUpdateDialog(fullID string) bool {
	m.mu.Lock()
	if m.selfUpdateNotedAt == nil {
		m.selfUpdateNotedAt = make(map[string]time.Time)
	}
	if last, ok := m.selfUpdateNotedAt[fullID]; ok && time.Since(last) < selfUpdateNoteDebounce {
		m.mu.Unlock()
		return false
	}
	m.selfUpdateNotedAt[fullID] = time.Now()
	m.mu.Unlock()

	log.Printf("[self-update] CLI update notice on %s — passive footer, no key sent, session left as-is", fullID)
	if m.store != nil {
		if sess, ok := m.store.Get(fullID); ok {
			sess.LastChannelEventAt = time.Now()
			_ = m.store.Save(sess)
		}
	}
	return true
}

// noteSelfUpdateInLines scans lines for the self-update notice and handles
// it (see noteSelfUpdateDialog). Used by the screen-capture scan.
func (m *Manager) noteSelfUpdateInLines(fullID string, lines []string) {
	for i := len(lines) - 1; i >= 0; i-- {
		if m.matchesSelfUpdateDialog(lines[i]) {
			m.noteSelfUpdateDialog(fullID)
			return
		}
	}
}

// promptPatterns detects when an LLM is waiting for user input (used in idle detection).
var promptPatterns = []string{
	"? ", "> ", "$ ", "# ", "[y/N]", "[Y/n]", "(y/n)", "[yes/no]",
	// claude-code permission prompts
	"Do you want to", "Allow ", "Deny ", "Trust ", "trust the files",
	"(y/n/always)", "(yes/no/always)", "Allow this action",
	"Would you like", "Proceed?", "[A]llow", "[D]eny",
	// claude-code folder trust (numbered menu)
	"Yes, I trust", "No, exit", "trust this folder", "Quick safety check",
	// claude-code bypassPermissions disclaimer ("2. Yes, I accept")
	"Yes, I accept",
	"Is this a project", "1. Yes", "2. No",
	// generic numbered menu
	"❯ 1.", "❯ 2.",
	// claude-code confirmation footer (appears in trust prompt and tool approval prompts)
	"Enter to confirm", "Esc to cancel",
	// claude-code --dangerously-load-development-channels consent prompt
	"I am using this for local development", "Loading development channels",
	// opencode-acp idle/ready state
	"[opencode-acp] awaiting input", "[opencode-acp] ready",
	// ollama interactive prompt
	">>> ",
	// opencode TUI prompt
	"Ask anything",
	// claude-code rate limit and other interactive prompts
	"What do you want to do?",
	"Esc to back", "Esc to go back",
	"↑↓ to navigate",
	// claude-code prompt (Unicode)
	"❯",
	// datawatch shell prompt (set by shell backend)
	"datawatch:",
}

// LaunchFunc is a function that launches an LLM backend in a tmux session.
type LaunchFunc func(ctx context.Context, task, tmuxSession, projectDir, logFile string) error

// ResumeLaunchFunc is like LaunchFunc but also receives the resume ID — the
// id of an existing backend session to resume instead of starting fresh. A
// backend needs the session profile re-applied on this path because plain
// LaunchResume carries no profile.
type ResumeLaunchFunc func(ctx context.Context, task, tmuxSession, projectDir, logFile, resumeID string) error

// SetProfileResumeFn sets the callback the manager queries (at resume time,
// in Start and in Restart) for a per-session resume launch function that
// re-applies the session's stored worker profile. It should return nil when
// the session has no applicable profile (or the backend cannot take one),
// in which case the manager falls back to the backend's own LaunchResume.
func (m *Manager) SetProfileResumeFn(fn func(sess *Session) ResumeLaunchFunc) {
	m.mu.Lock()
	m.profileResumeFn = fn
	m.mu.Unlock()
}

// Manager manages LLM coding sessions via tmux.
type Manager struct {
	judgeDeliveryPerThousand int                 // extra judge main-prompt wait, seconds per 1000 prompt lines; guarded by mu
	placementStartHook       func(*Session)      // called with each started session; guarded by mu; see placement_start_hook.go
	tagIdx                   systemTagIndexCache // system tag index cache; own mutex, never m.mu
	// platformContextFirstPromptOff disables first-prompt delivery of the
	// platform context. The zero value keeps it on, matching the guardrails
	// default.
	platformContextFirstPromptOff bool

	// finaliseMu guards lastFinalise and finaliseRan, the summary of the most
	// recent combined finalise run (finalise_report.go). Own mutex, never m.mu.
	finaliseMu   sync.Mutex
	lastFinalise FinaliseSummary
	finaliseRan  bool

	hostname       string
	dataDir        string
	pruneRemoveAll func(dir string) error // PruneSessionFolders' delete; nil means os.RemoveAll
	llmBin         string                 // fallback binary path (legacy; prefer launchFn)
	llmBackend     string                 // active backend name
	launchFn       LaunchFunc             // active backend launch function
	backendObj     llm.Backend            // backend object for optional interface dispatch
	defaultMu      sync.RWMutex           // a settings write changes the three above and detection while starts run
	maxSessions    int
	workspaceRoot  string // F10: container/PVC base for relative project_dirs
	store          *Store
	tmux           TmuxAPI
	paneChildFn    func(tmuxSession string) bool // busy probe: pane has child processes; nil → paneHasChildProcess
	idleTimeout    time.Duration
	autoGitInit    bool   // whether to git init project dir if needed
	verbose        bool   // enable debug logging
	mcpMaxRetries  int    // max MCP restart attempts per session (0 = disabled)
	encKey         []byte // AES-256 key for encrypting session logs (nil = plaintext)
	secureTracking string // "full" = encrypt tracker .md files too

	// GH#204 Phase 1 — subprocess result-posting credential wiring.
	resultTokenMinter SessionTokenMinter // mints the per-session scoped token (nil = no token env var)
	subprocessBaseURL string             // daemon base URL injected as DATAWATCH_BASE_URL

	// Variables set for a tmux session but not yet loaded into its first
	// pane's shell, by tmux session name (see pane_env.go).
	paneEnvMu    sync.Mutex
	paneEnvNames map[string]map[string]bool
	// Extra environment of a subprocess session about to run, by full id.
	subprocessExtraEnv map[string][]string

	// commitGuards holds the commit guard of each guarded session, keyed by
	// session full ID. Guarded by guardMu.
	guardMu      sync.Mutex
	commitGuards map[string]*gitguard.CommitGuard

	// mcpRetryCounts tracks per-session MCP retry attempts.
	mcpRetryCounts map[string]int

	// ledger receives spend attribution entries (nil = disabled).
	ledgerMu   sync.Mutex
	ledger     SpendLedger
	localUsage LocalUsageReader

	// restartedAt records when each session was last restarted (in-memory only).
	// Used to suppress DATAWATCH_COMPLETE: detection during the post-restart
	// grace window while the resumed TUI re-renders prior conversation history.
	restartedAt map[string]time.Time

	// uiPromptMu guards uiPromptState (ui_prompt_blocked.go): one tracked
	// interstitial-prompt block per session while it is on a pane.
	// Separate from mu — a block transition never holds both.
	uiPromptMu    sync.Mutex
	uiPromptState map[string]*uiPromptRecord

	// Scan timing seams. The zero values mean the production defaults (see
	// scan_timing.go), so only tests set them: they let a test drive the
	// post-restart grace, the task-echo window, the prompt debounce and the
	// idle-scan cadence from a fake clock instead of wall time and machine load.
	clock          func() time.Time
	sleepFn        func(time.Duration)
	restartGrace   time.Duration
	taskEchoWindow time.Duration
	scanInterval   time.Duration

	// claudeCli caches the `claude --version` text for the rate-limit drift
	// guard fingerprint (see claude_cli_version.go). Zero value is
	// production-ready (default runner, wall clock, never read); tests
	// inject a runner and clock through the Manager setters.
	claudeCli claudeCLIState

	// restartTaskOverride marks sessions whose restart carried an explicit
	// task override (RestartSession called with a non-empty task). Restart's
	// relaunch block reads and clears the flag to decide whether a
	// llm.ResumeKeepsTask backend should still receive its stored task (it
	// did) or get an empty string so the resumed conversation is not
	// re-prompted with the original long task text. Guarded by mu.
	restartTaskOverride map[string]bool

	// taskDeliveredAt records when a task was delivered to a OneShot session
	// via send_input. Used to suppress DATAWATCH_COMPLETE: detection for 5 min
	// after delivery so the TUI's re-render of the task text itself (which may
	// contain the pattern verbatim as instruction) does not trigger a false
	// positive before the LLM has had time to process and respond.
	taskDeliveredAt map[string]time.Time

	// deliveryFailure holds the last reason a task delivery gave up, per
	// session. Guarded by mu; created on first use.
	deliveryFailure map[string]string

	// paneProcsFn lists a pane's processes; nil reads the system's. Tests set
	// it.
	paneProcsFn func(tmuxSession string) (shellPID int, tty string, procs []paneProc, ok bool)
	// redelivering holds the sessions whose unverified delivery claim this
	// daemon took over at boot and is typing again.
	redelivering map[string]bool

	// hookStopAt records when the Claude Code Stop hook last fired for a session
	// and no later turn activity (a prompt or a tool call) has been seen. It lets
	// the one-shot reaper end a supervisor pass that has finished its turn, without
	// relying on the model printing a completion marker. Guarded by mu.
	hookStopAt map[string]time.Time
	// completing holds the sessions one finisher is ending (claimCompletion).
	completing sync.Map
	// ending is a count, not a flag, because two ends of one session can overlap (mu).
	ending map[string]int
	// notDelivered holds the refused messages already named, and
	// notDeliveredHook who is told of one (finish_signal_send.go; mu).
	notDelivered     sync.Map
	notDeliveredHook func(sessionID string, n alerts.Notice)
	// hookTurnOpen marks a session whose hooks showed a turn running that has
	// not stopped yet, and finishedIdle holds the screens of finished sessions
	// being timed (see finished_idle.go). Both guarded by mu.
	hookTurnOpen map[string]bool
	finishedIdle map[string]finishedIdleMark

	// selfUpdateNotedAt debounces handling of Claude Code's passive
	// "Update installed · /restart to apply" footer per session (see
	// noteSelfUpdateDialog). Guarded by mu.
	selfUpdateNotedAt map[string]time.Time

	// inputSentAt records when the send_input call that typed the task
	// actually completed (keys sent + Enter pressed). Used to suppress
	// spurious needs-input notifications that fire from the brief prompt
	// flash in opencode's status bar between "Enter pressed" and "LLM
	// starts streaming (esc interrupt appears)". Set AFTER SendInput
	// returns; distinct from taskDeliveredAt which is set BEFORE SendInput.
	inputSentAt map[string]time.Time

	// encFIFOs tracks encrypting FIFOs per session for cleanup.
	encFIFOs map[string]*secfile.EncryptingFIFO

	// streamPipes tracks real-time streaming pipes per session.
	streamPipes map[string]*StreamingPipe

	// onStateChange is called when a session changes state.
	// Used by the router to send Signal notifications.
	onStateChange func(sess *Session, oldState State)

	// onActivity (operator-reported 2026-10-06) is called when input is
	// sent to a session that was ALREADY StateRunning — i.e. no state
	// transition happened, so onStateChange never fires. Without this, a
	// follow-up message sent to a mid-turn session updated the live tmux
	// pane (any client actively subscribed to it sees it via the screen-
	// capture poll) but never touched the sessions LIST for every OTHER
	// connected client, since only onStateChange's callback chain
	// broadcasts that. Deliberately a separate hook from onStateChange,
	// not a call to it with old==new: that handler's body does state-
	// transition-specific work (oscillation detection, "X → Y" alert/log
	// strings, claude-disclaimer auto-accept) that assumes a real
	// transition and would misfire or log a nonsensical "running →
	// running" event if reused here.
	onActivity func(sess *Session)

	// onNeedsInput is called when a session needs user input.
	onNeedsInput func(sess *Session, prompt string)

	// onTaskDeliveryFailed is called once DeliverOneShotTask gives up on a
	// task: the worker session has already been ended by then.
	onTaskDeliveryFailed func(fullID string, reason string)
	// scheduledSpawnTask, when set, rebuilds the task of a launch-role spawn
	// schedule each time it fires (guarded by mu).
	scheduledSpawnTask func(ds DeferredSession) string
	// startAdmit admits every start nobody admitted upstream; see Start.
	startAdmit StartAdmitFn
	// supervisorSlots is how many sessions above maxSessions the supervisor
	// admission class may start (the host buffer); see SetSupervisorSlots.
	supervisorSlots int
	// operatorSlots is how many sessions above maxSessions an operator start
	// may take (the operator allowance); overSessionCap is told when one does.
	operatorSlots  int
	overSessionCap func(class string, overBy int)
	// useCheck refuses a start whose model entry does not allow its use.
	useCheck StartUseCheck
	// schedFireMu makes concurrent FireDueSessions callers take turns.
	schedFireMu sync.Mutex
	// schedAlertHook and schedRearmPolicy are guarded by mu.
	schedAlertHook   func(ScheduleAlert)
	schedRearmPolicy func() RearmPolicy
	// scheduledSpawnProfile resolves the worker profile for a scheduled spawn.
	scheduledSpawnProfile func(ds DeferredSession, opts *StartOptions) *string

	// acpBusySeen marks ACP sessions that have had a working turn (see MarkACPEvent).
	acpBusySeen map[string]bool

	// onOutput is called for each new line of output from a session (ANSI stripped).
	onOutput func(sess *Session, line string)

	// onRawOutput is called for each new line of raw output (ANSI preserved, for log-mode sessions).
	onRawOutput func(sess *Session, rawLine string)

	// onScreenCapture is called with clean pane capture lines (for terminal-mode web display).
	onScreenCapture func(sess *Session, lines []string)

	// onSessionStart is called immediately after a session is successfully started.
	onSessionStart []func(sess *Session)
	// sessionNotice raises one operator notice about sessions; endedAtStart
	// and silentNoticed hold what it still has to say or has said.
	sessionNotice func(n alerts.Notice)
	endedAtStart  []string
	lostTerminals []string
	issuedIDs     map[string]bool
	silentNoticed map[string]time.Time

	// onSessionCreated is called for PRD task sessions once the new session
	// record is persisted and before the task text is delivered into it.
	onSessionCreated func(sess *Session)

	// tagRegistry validates session tag IDs and tagOwners resolves the tags
	// inherited from an owning Automaton (BL461). Both are wired by the
	// server; nil until then.
	tagRegistry TagRegistry
	tagOwners   TagOwnerLookup

	// launchCheck can refuse a launch (launch_check.go).
	launchCheck func(sess *Session) error
	// onPreLaunch is called just before the LLM backend is launched (for per-session setup like MCP registration).
	onPreLaunch func(sess *Session)

	// profileResumeFn, when set, returns a ResumeLaunchFunc for a session
	// whose stored worker profile must also be applied on resume
	// (backend-specific — Claude Code). Nil return means no profile applies
	// for this session and the manager uses the backend's LaunchResume.
	profileResumeFn func(*Session) ResumeLaunchFunc

	// onSessionEnd is called when a session reaches a terminal state (complete/failed/killed).
	onSessionEnd func(sess *Session)

	// preCommitScan is the warn-only pre-commit hook (e.g. the autonomous
	// pre-commit security scan). It fires exactly once on the completion-
	// commit path, after every guard, immediately before the commit is
	// authorized. A panicking hook is logged and the commit still proceeds;
	// the return value is ignored by design. nil = the hook is off.
	preCommitScan func(sess *Session)
	// onSessionReap ends the processes proven to belong to a session once the
	// session is over. It runs from every end path (EndSession, which also
	// serves kill, cancel and delete, and the terminal-state transition that
	// serves normal completion).
	onSessionReap func(sess *Session)

	// onLeaseRelease frees the capacity lease bound to a session as soon as
	// the session is ended (EndSession), instead of at the next periodic reap.
	onLeaseRelease func(sess *Session)

	// pushBeforeTeardown reads git.push_before_teardown: whether a session's
	// own unpushed commits are pushed when it is killed. Nil (an unwired
	// manager in a unit test or the CLI) keeps the older always-push behaviour;
	// the daemon always wires it, and its default is off.
	pushBeforeTeardown func() bool

	// traceIngest feeds trace events into the trace store and the session
	// timeline (see trace_ingest.go). nil until wired; observe only.
	traceIngest *TraceIngestor

	// traceDeleter drops the session's trace when the session is deleted
	// (see TraceDeleter in trace_ingest.go). nil until wired; a failure
	// there is logged and never fails the delete.
	traceDeleter TraceDeleter

	// sessionTempRelease releases the session's own temporary files (task
	// capture files, per-session worker config directories for the pi,
	// claude-code, opencode, aider and goose backends) using the created-path
	// record in internal/llm/scratch. nil skips it; it runs at every end path
	// through emitSessionEnd, before onSessionEnd.
	sessionTempRelease func(sess *Session)

	// workerQuestion routes a recognised DATAWATCH_QUESTION line to the daemon
	// (see question_marker.go). It is off unless a gate and a hook are set.
	workerQuestion workerQuestionRoute

	// uiPrompt holds the live UI prompt settings getter (see
	// ui_prompt_settings.go). A nil getter means the defaults apply.
	uiPrompt uiPromptRoute

	// uiPromptAudit receives the final UI-prompt dismissal outcomes for the
	// daemon's audit log and metrics (see ui_prompt_dismiss.go). The session
	// package cannot import the daemon's audit writer, so outcomes flow out
	// through this hook — same seam as workerQuestion. Zero value (nil hook)
	// means outcomes are counted and recorded but not audited externally.
	uiPromptAudit uiPromptAuditRoute

	// inputAudit, filterInputGate and inputRefusedAt serve the guard on
	// input the daemon types on its own (see prompt_guard.go). Guarded by mu.
	inputAudit      func(InputAuditEvent)
	filterInputGate func(filterID string) error
	inputRefusedAt  map[string]time.Time

	// uiPromptDismissStats is the in-memory dismissal outcome counter
	// (reset at daemon restart; see ui_prompt_dismiss.go and
	// UIPromptStatsSnapshot). Zero value is production-ready.
	uiPromptDismissStats uiPromptStatsState

	// uiPromptEscalate / uiPromptEscalateWithdraw are the escalation-out
	// seams (see ui_prompt_escalate.go): when the safe-dismiss rules could
	// not clear a blocked prompt, the daemon asks the operator a question.
	// Zero value = escalation not wired; the manager never sends anything.
	uiPromptEscalate         uiPromptEscalateRoute
	uiPromptEscalateWithdraw uiPromptEscalateWithdrawRoute

	// journal receives the session end and pane-close lines (see end_reason.go).
	// nil writes them to stdout; tests set it to capture them.
	journal io.Writer

	// onChatMessage is called when a chat-mode backend emits a structured message.
	onChatMessage func(sessionID, role, content string, streaming bool)

	// chatMemoryFn intercepts memory commands in chat-mode sessions.
	chatMemoryFn func(tmuxSession, text string) (string, bool)

	// onResponseCaptured is called when a session's last response is captured
	// (running→waiting_input transition). Used for alerts, memory, and web UI.
	onResponseCaptured func(sess *Session, response string)

	// onRateLimitFallback is called when a session hits a rate limit and fallback chain
	// is configured. The callback should start a new session with the next profile.
	onRateLimitFallback func(sess *Session)

	// rateLimitListeners are chainable observers of rate-limit state
	// transitions (see AddRateLimitListener). Guarded by rateLimitMu so
	// listeners can be added while output processing runs.
	rateLimitMu        sync.RWMutex
	rateLimitListeners []func(backend string, resetAt time.Time, hasReset bool)

	// onClaudeAliveChange (BL355) — called when claude_alive transitions from true to false
	// (AI process died but session still appears active — zombie).
	onClaudeAliveChange func(sess *Session)

	// gitPushSettings returns the live push-on-complete (policy, remote)
	// for one-shot completion pushes (see git_push.go). The closure is
	// read on every push attempt, so a runtime config change applies
	// without a restart. Nil = one-shot pushes disabled.
	gitPushSettings func() (policy, remote string)

	// secretScanPolicyFn returns the live pre-push secret scan policy
	// (git.secret_scan: mode, detectors, allow-lists) read on every
	// push attempt (see git_push.go). Nil (or zero policy) = no scan.
	secretScanPolicyFn func() git.SecretScanPolicy

	// secretScanAuditFn reports one security-relevant scanned push to the
	// operator audit log (audit.NewSecretScanSink over the daemon's audit
	// log): a shadow-mode finding report or an enforce-mode refusal,
	// redacted fields only (see git_push.go). Nil = no audit emission
	// (recording and alerts are unchanged).
	secretScanAuditFn audit.SecretScanReporter

	// pushAlertFn delivers operator alerts for one-shot push failures.
	// Called as fn("warn", title, body). Nil = no alert (state still
	// recorded on the session).
	pushAlertFn func(n alerts.Notice)

	// probeClaudeAliveFunc (BL355) — test injection point; overrides probeClaudeAlive.
	probeClaudeAliveFunc func(sess *Session) bool
	// paneCommandFn — test injection point for the pane foreground command; nil → paneForegroundCommand.
	paneCommandFn func(tmuxSession string) (string, error)

	// cfg holds the full config reference for per-LLM settings lookup.
	cfg *config.Config

	// rawInputBuf accumulates typed characters per-session for input logging.
	// Flushed to session.LastInput on Enter key.
	rawInputBuf map[string]string

	// lastRawInputAt records when the operator last sent raw keystrokes (via
	// xterm) to each session. Updated by SendRawKeys. Used by WaitTypingIdle
	// to detect whether a human is actively typing — this is the right signal
	// because it tracks operator keystrokes specifically, whereas TTY mtime is
	// updated by program output (AI writing to terminal) which is not typing.
	lastRawInputAt map[string]time.Time
	typingLocks    sync.Map // session full id -> *sync.Mutex, for checked sends
	boxWaiting     sync.Map // session full id -> true while a task delivery waits on a box in use

	// detection holds the active detection patterns (from config or defaults).
	detection config.DetectionConfig

	// schedStore is the schedule store for deferred sessions and timed commands.
	schedStore *ScheduleStore

	// scheduleSettleMs (B30) — when > 0, scheduled SendInput calls split
	// the text push and Enter into two tmux calls with this delay between
	// them. Fixes the 2nd-Enter bug for TUIs slow to reach phase-4 input
	// readiness after their prompt state transition fires.
	scheduleSettleMs int

	// defaultEffort (BL41) — applied to Session.Effort when neither the
	// caller's StartOptions.Effort nor a previous session's value is set.
	// Default "normal".
	defaultEffort string

	// cooldown (BL30) — global rate-limit pause state.
	cooldown *cooldownTracker

	// rateLimitGlobalPause (BL30) — operator opt-in: when true,
	// Start refuses while a cooldown is active.
	rateLimitGlobalPause bool

	// costRates (BL6) — backend → CostRate. nil = DefaultCostRates().
	costRates map[string]CostRate

	// usageHook receives one UsageEvent per usage delta; guarded by its own
	// lock so it can be read without holding m.mu.
	usageHookMu sync.RWMutex
	usageHook   func(UsageEvent)

	// promptDebounce tracks per-session prompt debounce state.
	// Key: fullID, Value: time when prompt was first detected in current window.
	promptFirstSeen map[string]time.Time
	// promptLastNotify tracks when the last needs-input notification was sent per session.
	promptLastNotify map[string]time.Time
	// promptOscillation tracks rapid state flips per session for backoff.
	// Key: fullID, Value: timestamps of recent running→waiting transitions.
	promptOscillation map[string][]time.Time

	// bg tracks the goroutines that write under the data dir after a
	// call returns (output monitors, screen capture, send-queue drains);
	// WaitBackground waits for them.
	bg sync.WaitGroup

	mu       sync.Mutex
	monitors map[string]context.CancelFunc // fullID -> cancel func for monitor goroutine
	trackers map[string]*Tracker           // fullID -> Tracker

	// oneTime is the shells started to run one command (one_time_shell.go).
	oneTime oneTimeShells

	// launching holds the cancel func of every Start that has registered its
	// launch (launch_registry.go), keyed by session full ID. launchSessions
	// holds the same launches' sessions so DrainLaunches can roll them back.
	// draining is set when DrainLaunches begins and refuses every new launch.
	// All three are guarded by mu.
	launching      map[string]context.CancelFunc
	launchSessions map[string]*Session
	draining       bool

	// claudeDialogDismiss tracks the accept-keystroke record per
	// (session, dialog) for claude-code startup dialogs (workspace trust,
	// dev-channels consent). Key: fullID + ":" + dialog name.
	// Replaces the old startupDialogSent sync.Map: that latch fired once and
	// then blocked every further attempt, so a single failed or mistimed
	// keystroke wedged the session permanently. This record instead tracks
	// in-flight / attempts and confirms the dismissal once the dialog is
	// observed gone — see dismissClaudeStartupDialog.
	claudeDialogDismiss sync.Map
	// startupAnswers records the start-up screens answered, by session and
	// kind (startup_answer.go). Guarded by startupMu.
	startupMu      sync.Mutex
	startupAnswers map[string]time.Time
	startupSending map[string]bool

	// summaries stores the last generated summary per session ID.
	// Access is protected by the summariesMu mutex.
	summariesMu sync.Mutex
	summaries   map[string]SessionSummary

	// sendQueues serializes channel sends per session so agent messages
	// queue up and drain in order when typing idle is detected.
	sendQueuesMu sync.Mutex
	sendQueues   map[string]*sessionSendQueue

	// runners holds the full IDs of sessions the daemon itself drives with
	// a goroutine or process because they have no terminal pane. Access is
	// protected by runnersMu. See runner_registry.go.
	runnersMu sync.Mutex
	runners   map[string]struct{}

	// dualSummarizeFn, when non-nil, generates both a short and long summary
	// from session output. prevShort is the previous short summary (used to
	// avoid repeating information). Replaces the old single-string summarizeFn.
	// Set via SetDualSummarizer.
	dualSummarizeFn func(ctx context.Context, text string, prevShort string) (string, string, error)
	// summaryLinesFor returns the recommended history line count for the
	// configured model's context window. nil = use default 200.
	summaryLinesFor func() int

	// extraProjectRoots are roots added with AllowProjectRoot, beyond the config's.
	extraProjectRoots []string
}

// NewManager creates a new session Manager.
// maxSessions limits concurrent active sessions (0 means no limit).
// An optional encKey (32 bytes) enables AES-256-GCM encryption of the session store.
// llmBin is the fallback binary path used only when no launchFn is configured (legacy claude-code path).
// Hostname returns this daemon's host name as recorded on sessions.
func (m *Manager) Hostname() string { return m.hostname }

func NewManager(hostname, dataDir, llmBin string, idleTimeout time.Duration, encKey ...[]byte) (*Manager, error) {
	storePath := filepath.Join(dataDir, "sessions.json")
	var key []byte
	if len(encKey) > 0 {
		key = encKey[0]
	}
	var store *Store
	var err error
	if key != nil {
		store, err = NewStoreEncrypted(storePath, key)
	} else {
		store, err = NewStore(storePath)
	}
	if err != nil {
		return nil, fmt.Errorf("open session store: %w", err)
	}

	// Ensure the sessions directory exists (for tracking folders)
	if err := os.MkdirAll(filepath.Join(dataDir, "sessions"), 0755); err != nil {
		return nil, fmt.Errorf("create sessions dir: %w", err)
	}

	// Pin claude-code to line-printing renderer so tmux scrollback and
	// pipe-pane capture work correctly (guards against server-side flag
	// tengu_pewter_brook which flips claude to an alt-screen renderer).
	if err := ensureClaudeTUISetting(filepath.Join(dataDir, ".claude")); err != nil {
		fmt.Printf("[warn] ensureClaudeTUISetting: %v\n", err)
	}

	m := &Manager{
		hostname:          hostname,
		dataDir:           dataDir,
		llmBin:            llmBin,
		llmBackend:        "claude-code",
		maxSessions:       10,
		store:             store,
		tmux:              &TmuxManager{},
		idleTimeout:       idleTimeout,
		mcpMaxRetries:     5,
		mcpRetryCounts:    make(map[string]int),
		restartedAt:       make(map[string]time.Time),
		taskDeliveredAt:   make(map[string]time.Time),
		hookStopAt:        make(map[string]time.Time),
		hookTurnOpen:      make(map[string]bool),
		uiPromptState:     make(map[string]*uiPromptRecord),
		selfUpdateNotedAt: make(map[string]time.Time),
		inputSentAt:       make(map[string]time.Time),
		runners:           make(map[string]struct{}),
		encKey:            key,
		promptFirstSeen:   make(map[string]time.Time),
		promptLastNotify:  make(map[string]time.Time),
		promptOscillation: make(map[string][]time.Time),
		monitors:          make(map[string]context.CancelFunc),
		trackers:          make(map[string]*Tracker),
		summaries:         make(map[string]SessionSummary),
		sendQueues:        make(map[string]*sessionSendQueue),
		lastRawInputAt:    make(map[string]time.Time),
	}
	m.loadCooldown()
	return m, nil
}

// DataDir returns the data directory the manager was initialised
// with. Used by external packages (server REST handlers, CLI) to
// resolve relative session paths under <dataDir>/sessions/.
func (m *Manager) DataDir() string { return m.dataDir }

// SessionSummary holds a generated summary for a session's last response.
type SessionSummary struct {
	SessionID   string    `json:"session_id"`
	Summary     string    `json:"summary"`
	LongSummary string    `json:"long_summary,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
}

// StoreSummary stores a summary for the given session ID.
func (m *Manager) StoreSummary(id string, s SessionSummary) {
	m.summariesMu.Lock()
	defer m.summariesMu.Unlock()
	m.summaries[id] = s
}

// GetSummary retrieves the stored summary for the given session ID.
// Returns the summary and true if found, or zero value and false if not.
func (m *Manager) GetSummary(id string) (SessionSummary, bool) {
	m.summariesMu.Lock()
	defer m.summariesMu.Unlock()
	s, ok := m.summaries[id]
	return s, ok
}

// SetDualSummarizer wires the dual-summary function and optional context-lines
// getter. fn must return (short, long, error) where prevShort is the previous
// summary for context; linesFn returns the model-aware line count for TailOutput
// (nil = default 200). Pass nil fn to disable.
func (m *Manager) SetDualSummarizer(fn func(ctx context.Context, text string, prevShort string) (string, string, error), linesFn func() int) {
	m.dualSummarizeFn = fn
	m.summaryLinesFor = linesFn
}

// triggerSummarize asynchronously generates a dual summary for output written
// since the last summary (using SummaryLogOffset) and stores it. Used for
// completion/opencode-exit transitions where there is no push-notification
// timing constraint.
func (m *Manager) triggerSummarize(fullID string, _ int) {
	if m.dualSummarizeFn == nil {
		return
	}
	go func() {
		log.Printf("[summarizer] starting async for session %s", fullID)
		prevOffset := int64(0)
		if sess, ok := m.store.Get(fullID); ok {
			prevOffset = sess.SummaryLogOffset
		}
		text, newOffset, err := m.OutputSince(fullID, prevOffset)
		if err != nil {
			log.Printf("[summarizer] OutputSince error for session %s: %v", fullID, err)
			return
		}
		if strings.TrimSpace(text) == "" {
			log.Printf("[summarizer] no new output for session %s since last summary", fullID)
			return
		}
		// Skip summarization when delta is too thin (< 8 non-empty lines).
		if strings.Count(strings.TrimSpace(text), "\n") < 7 {
			log.Printf("[summarizer] skipping session %s — delta too short to summarize", fullID)
			return
		}
		// Pass previous short summary as context so the LLM doesn't repeat it.
		prevShort := ""
		if prev, ok := m.GetSummary(fullID); ok {
			prevShort = prev.Summary
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		short, long, err := m.dualSummarizeFn(ctx, text, prevShort)
		if err != nil {
			log.Printf("[summarizer] LLM error for session %s: %v", fullID, err)
			return
		}
		if strings.TrimSpace(short) == "" {
			log.Printf("[summarizer] empty result for session %s", fullID)
			return
		}
		log.Printf("[summarizer] updated LastResponse for session %s (short=%d long=%d chars, offset %d→%d)",
			fullID, len(short), len(long), prevOffset, newOffset)
		m.StoreSummary(fullID, SessionSummary{
			SessionID:   fullID,
			Summary:     short,
			LongSummary: long,
			GeneratedAt: time.Now(),
		})
		if sess, ok := m.store.Get(fullID); ok {
			sess.LastResponse = short
			sess.LastSummaryLong = long
			sess.SummaryGeneratedAt = time.Now()
			sess.SummaryLogOffset = newOffset
			_ = m.store.Save(sess)
		}
	}()
}

// ReapOrphanWorkspaces removes <dataDir>/workspaces/ subdirectories
// that no live session references. Daemon-side closure for the
// crash-recovery gap left after v5.26.26: per-session reaping on
// Manager.Delete catches the happy path, but if the daemon dies
// mid-session (or someone removes a session record by hand), the
// cloned workspace persists with no Session.ProjectDir pointing at
// it. Call once at startup before new sessions can spawn.
//
// v5.26.27 — operator-asked follow-up to the per-session reaper.
// Intentionally conservative: only sweeps direct children of
// <dataDir>/workspaces/ and matches against ALL stored sessions'
// ProjectDirs (not just EphemeralWorkspace=true ones), so an
// operator who pointed project_dir under workspaces/ for some
// reason still keeps their tree.
func (m *Manager) ReapOrphanWorkspaces() (removed []string, err error) {
	wsRoot := filepath.Join(m.dataDir, "workspaces")
	entries, rerr := os.ReadDir(wsRoot)
	if rerr != nil {
		if os.IsNotExist(rerr) {
			return nil, nil // nothing to reap
		}
		return nil, fmt.Errorf("read workspaces root: %w", rerr)
	}

	// Build set of in-use ProjectDirs across all stored sessions.
	inUse := make(map[string]struct{})
	for _, sess := range m.store.List() {
		if sess.ProjectDir != "" {
			inUse[filepath.Clean(sess.ProjectDir)] = struct{}{}
		}
	}

	for _, ent := range entries {
		if !ent.IsDir() {
			continue // skip stray files
		}
		full := filepath.Clean(filepath.Join(wsRoot, ent.Name()))
		if _, used := inUse[full]; used {
			continue
		}
		if rmErr := os.RemoveAll(full); rmErr != nil {
			fmt.Printf("[warn] reap orphan workspace %s: %v\n", full, rmErr)
			continue
		}
		removed = append(removed, full)
	}
	return removed, nil
}

// SetMCPMaxRetries sets the maximum MCP restart attempts per session.
func (m *Manager) SetMCPMaxRetries(n int) { m.mcpMaxRetries = n }

// SessionTokenMinter issues a session-scoped credential for the given
// session, scoped to exactly the given capability set. Satisfied by
// *auth.SessionTokenStore; defined here (rather than importing the auth
// package) so the session package stays decoupled from credential-storage
// details.
type SessionTokenMinter interface {
	Mint(sessionID string, caps []string) (string, error)
}

// SetSessionTokenMinter (GH#204 Phase 1) wires the daemon's per-session
// token store into the manager. Subprocess sessions then get a freshly
// minted scoped credential — carrying ONLY
// federation.CapSessionsResultWrite, for exactly that session — injected
// as DATAWATCH_RESULT_TOKEN in the child's environment. Nil-safe: with no
// minter set the child gets no token variable at all.
func (m *Manager) SetSessionTokenMinter(minter SessionTokenMinter) { m.resultTokenMinter = minter }

// SetSubprocessBaseURL (GH#204 Phase 1) sets the daemon base URL injected
// as DATAWATCH_BASE_URL into subprocess sessions' environment (empty = the
// variable is omitted). Trailing slashes are trimmed.
func (m *Manager) SetSubprocessBaseURL(url string) { m.subprocessBaseURL = strings.TrimRight(url, "/") }

// SetMaxSessions overrides the maximum concurrent active sessions (0 = unlimited).
func (m *Manager) SetMaxSessions(n int) { m.maxSessions = n }

// SetRateLimitGlobalPause (BL30) toggles whether new session starts
// are blocked while a global cooldown is active.
func (m *Manager) SetRateLimitGlobalPause(on bool) {
	m.rateLimitGlobalPause = on
}

// RateLimitGlobalPause returns the current opt-in state.
func (m *Manager) RateLimitGlobalPause() bool { return m.rateLimitGlobalPause }

// SetDefaultEffort (BL41) configures the default Effort applied to
// new sessions when the caller doesn't supply one. Invalid values
// silently fall back to "normal".
func (m *Manager) SetDefaultEffort(effort string) {
	if !IsValidEffort(effort) || effort == "" {
		effort = "normal"
	}
	m.defaultEffort = effort
}

// DefaultEffort returns the configured default.
func (m *Manager) DefaultEffort() string {
	if m.defaultEffort == "" {
		return "normal"
	}
	return m.defaultEffort
}

// resolveEffort picks the effort string for a new session: explicit
// StartOptions.Effort wins, then manager default, then "normal".
func (m *Manager) resolveEffort(opt *StartOptions) string {
	if opt != nil && opt.Effort != "" && IsValidEffort(opt.Effort) {
		return opt.Effort
	}
	return m.DefaultEffort()
}

// SetScheduleSettleMs (B30) configures the two-step send delay for
// scheduled commands. 0 disables (legacy behaviour).
func (m *Manager) SetScheduleSettleMs(ms int) {
	if ms < 0 {
		ms = 0
	}
	m.scheduleSettleMs = ms
}

// ScheduleSettleMs returns the currently configured settle delay.
func (m *Manager) ScheduleSettleMs() int { return m.scheduleSettleMs }

// SetVerbose enables debug logging for session operations.
func (m *Manager) SetVerbose(v bool) { m.verbose = v }

// debugf logs a debug message if verbose mode is enabled.
func (m *Manager) debugf(format string, args ...interface{}) {
	if m.verbose {
		fmt.Printf("[session:debug] "+format+"\n", args...)
	}
}

// SetAutoGitInit configures whether the project directory should be git
// init'ed if it is not already a repo. Automatic commits themselves are
// always on for task sessions; the auto_git_commit setting is deprecated
// and ignored.
func (m *Manager) SetAutoGitInit(autoGitInit bool) {
	m.autoGitInit = autoGitInit
}

// SetSecureTracking sets the tracker encryption mode ("full" or "log_only").
func (m *Manager) SetSecureTracking(mode string) { m.secureTracking = mode }

// SetWorkspaceRoot configures the F10 container/PVC base path under which
// relative session project_dirs are resolved. Empty disables the rewrite
// (bare-metal back-compat).
func (m *Manager) SetWorkspaceRoot(root string) { m.workspaceRoot = root }

// AllowProjectRoot adds a directory a request-supplied project directory may
// lie under, on top of the PRD worktree base, session.workspace_root and
// server.allowed_project_roots from the config. Embedders and tests that
// start sessions in directories outside those roots register them here.
func (m *Manager) AllowProjectRoot(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.extraProjectRoots = append(m.extraProjectRoots, dir)
}

// AllowedProjectRoots returns the directories a request-supplied project
// directory may lie under: the config's roots (PRD worktree base, workspace
// root, server.allowed_project_roots), the workspace root set on the manager
// and any root added with AllowProjectRoot. The PRD worktree base and the
// workspace root are always included.
func (m *Manager) AllowedProjectRoots() []string {
	m.mu.Lock()
	extra := append([]string(nil), m.extraProjectRoots...)
	m.mu.Unlock()
	roots := m.cfg.AllowedProjectRoots() // nil-safe: falls back to the default worktree base
	if m.workspaceRoot != "" {
		roots = append(roots, m.workspaceRoot)
	}
	return append(roots, extra...)
}

// configDefaultProjectDir returns session.default_project_dir with "~"
// expanded, or "" when unset. It is daemon-config input, not request input.
func (m *Manager) configDefaultProjectDir() string {
	if m.cfg == nil || m.cfg.Session.DefaultProjectDir == "" {
		return ""
	}
	d := m.cfg.Session.DefaultProjectDir
	if d == "~" || strings.HasPrefix(d, "~/") {
		home, _ := os.UserHomeDir()
		d = filepath.Join(home, strings.TrimPrefix(d, "~"))
	}
	return d
}

// BackfillOutputMode sets output_mode on existing sessions that don't have it,
// reading from the per-backend config. Call after SetConfig.
func (m *Manager) BackfillOutputMode() {
	if m.cfg == nil {
		return
	}
	for _, sess := range m.store.List() {
		changed := false
		if sess.OutputMode == "" {
			mode := m.cfg.GetOutputMode(sess.BackendFamily)
			if mode != "terminal" {
				sess.OutputMode = mode
				changed = true
			}
		}
		// Ollama sessions are chat only; an older stored view is read as chat.
		if sess.BackendFamily == "ollama" && sess.OutputMode != "chat" {
			sess.OutputMode = "chat"
			changed = true
		}
		// Also backfill input_mode from config
		if sess.InputMode == "" {
			mode := m.cfg.GetInputMode(sess.BackendFamily)
			if mode != "tmux" { // only backfill non-default
				sess.InputMode = mode
				changed = true
			}
		}
		// Fix stale input_mode: if config says tmux but session says none, update
		if sess.InputMode == "none" {
			cfgMode := m.cfg.GetInputMode(sess.BackendFamily)
			if cfgMode == "tmux" {
				sess.InputMode = "tmux"
				changed = true
			}
		}
		if changed {
			_ = m.store.Save(sess)
		}
	}
}

// SetLLMBackend sets the active LLM backend name and launch function.
func (m *Manager) SetLLMBackend(name string, fn LaunchFunc) {
	m.defaultMu.Lock()
	defer m.defaultMu.Unlock()
	m.llmBackend = name
	m.launchFn = fn
}

func (m *Manager) SwitchDefaultBackend(name string) error {
	b, err := llm.Get(name)
	if err != nil {
		return err
	}
	m.defaultMu.Lock()
	defer m.defaultMu.Unlock()
	// Only when the two backends' rules differ, so a switch applies no other detection change early.
	if m.cfg != nil {
		if next := m.cfg.GetDetection(name); !reflect.DeepEqual(next, m.cfg.GetDetection(m.llmBackend)) {
			m.detection = next
		}
	}
	m.llmBackend = b.Name()
	m.launchFn = b.Launch
	m.backendObj = b
	return nil
}

// SetLLMBackendObj stores the backend object for optional interface dispatch (e.g. Resumable).
func (m *Manager) SetLLMBackendObj(b llm.Backend) {
	m.defaultMu.Lock()
	defer m.defaultMu.Unlock()
	m.backendObj = b
}

// ActiveBackend returns the name of the currently active LLM backend.
func (m *Manager) ActiveBackend() string {
	name, _, _ := m.defaultBackend()
	return name
}

func (m *Manager) defaultBackend() (string, LaunchFunc, llm.Backend) {
	m.defaultMu.RLock()
	defer m.defaultMu.RUnlock()
	return m.llmBackend, m.launchFn, m.backendObj
}

func (m *Manager) detectionRules() config.DetectionConfig {
	m.defaultMu.RLock()
	defer m.defaultMu.RUnlock()
	return m.detection
}

// IsEncrypted returns true if the manager was initialized with an encryption key.
func (m *Manager) IsEncrypted() bool {
	return m.encKey != nil
}

// SetStateChangeHandler sets the callback invoked on session state transitions.
func (m *Manager) SetStateChangeHandler(fn func(*Session, State)) {
	m.onStateChange = fn
}

// SetActivityHandler sets the callback invoked when input is sent to a
// session with no accompanying state transition (see onActivity's doc
// comment on why this is separate from SetStateChangeHandler).
func (m *Manager) SetActivityHandler(fn func(*Session)) {
	m.onActivity = fn
}

// SetNeedsInputHandler sets the callback invoked when a session waits for input.
func (m *Manager) SetNeedsInputHandler(fn func(*Session, string)) {
	m.onNeedsInput = fn
}

// SetOnTaskDeliveryFailed sets the callback invoked when DeliverOneShotTask
// exhausts its attempts and has ended the worker session. Guarded by m.mu so
// it can be set while delivery runs on another goroutine.
func (m *Manager) SetOnTaskDeliveryFailed(fn func(fullID string, reason string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onTaskDeliveryFailed = fn
}

// SetScheduledSpawnTaskHook sets the hook that supplies the task of a
// scheduled spawn that carries a launch role, at the moment it fires. An
// empty result keeps the task stored on the schedule.
func (m *Manager) SetScheduledSpawnTaskHook(fn func(ds DeferredSession) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scheduledSpawnTask = fn
}

// SetScheduledSpawnProfileFn sets the hook that resolves the worker profile
// for a scheduled spawn at the moment it fires. It fills opts.LaunchFn and
// opts.WorkerProfile and returns a pointer to the fallback reason the launch
// writes (may be nil); the manager records it on the session.
func (m *Manager) SetScheduledSpawnProfileFn(fn func(ds DeferredSession, opts *StartOptions) *string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scheduledSpawnProfile = fn
}

// StateChangeHandler returns the currently registered state-change callback (may be nil).
func (m *Manager) StateChangeHandler() func(*Session, State) {
	return m.onStateChange
}

// NeedsInputHandler returns the currently registered needs-input callback (may be nil).
func (m *Manager) NeedsInputHandler() func(*Session, string) {
	return m.onNeedsInput
}

// SetOutputHandler sets the callback invoked for each new output line from a session.
func (m *Manager) SetOutputHandler(fn func(*Session, string)) {
	m.onOutput = fn
}

// SetRawOutputHandler sets the callback for raw output (ANSI preserved, for xterm.js).
func (m *Manager) SetRawOutputHandler(fn func(*Session, string)) {
	m.onRawOutput = fn
}

// SetScreenCaptureHandler sets the callback for clean capture-pane lines (pane_capture WS).
func (m *Manager) SetScreenCaptureHandler(fn func(*Session, []string)) {
	m.onScreenCapture = fn
}

// AddOnSessionStart adds a callback invoked immediately after a session starts
// successfully. Callbacks run in the order they were added; none replaces
// another.
func (m *Manager) AddOnSessionStart(fn func(*Session)) {
	m.onSessionStart = append(m.onSessionStart, fn)
}

// SetOnSessionCreated sets the callback invoked after a PRD/task session record
// is persisted and before the task is delivered into it, so the owner can make
// the task-to-session link durable ahead of delivery.
func (m *Manager) SetOnSessionCreated(fn func(*Session)) {
	m.onSessionCreated = fn
}

// notifySessionCreated persists the fresh record and fires onSessionCreated for
// sessions that belong to a PRD task. Persist failure is non-fatal here; the
// final save after launch still reports it.
func (m *Manager) notifySessionCreated(sess *Session) {
	if m.onSessionCreated == nil || sess.PRDID == "" || sess.TaskID == "" {
		return
	}
	if err := m.store.Save(sess); err != nil {
		fmt.Printf("[warn] early save of session %s: %v\n", sess.FullID, err)
		return
	}
	m.onSessionCreated(sess)
}

// SetOnPreLaunch sets a callback invoked just before the LLM backend is launched.
func (m *Manager) SetOnPreLaunch(fn func(*Session)) {
	m.onPreLaunch = fn
}

// SetOnSessionReap sets the callback that ends the processes proven to belong
// to a session after any path that ends it.
func (m *Manager) SetOnSessionReap(fn func(*Session)) {
	m.onSessionReap = fn
}

// SetOnSessionLeaseRelease sets the callback that frees the capacity lease
// bound to a session. EndSession calls it on every end, so a killed session
// holds no slot a moment after it is killed.
func (m *Manager) SetOnSessionLeaseRelease(fn func(*Session)) {
	m.onLeaseRelease = fn
}

// SetOnSessionEnd sets a callback invoked when a session reaches a terminal state.
func (m *Manager) SetOnSessionEnd(fn func(*Session)) {
	m.onSessionEnd = fn
}

// SetPreCommitScan wires the warn-only pre-commit hook into
// commitOnCompletion: it fires exactly once for a session that passed
// every guard, immediately before the commit is authorized. A panicking
// hook is logged and the commit proceeds; the hook can never fail, block
// or delay the commit. Pass nil to detach.
func (m *Manager) SetPreCommitScan(fn func(*Session)) {
	m.preCommitScan = fn
}

// SetTraceIngestor wires the trace ingestor into the session lifecycle: it
// is told when a session starts and when it ends, and receives the
// timeline lines through AppendTimeline. Pass nil to detach.
func (m *Manager) SetTraceIngestor(t *TraceIngestor) { m.traceIngest = t }

// SetTraceDeleter wires the trace deleter used by Manager.Delete: when a
// session is deleted, its trace is dropped for the session's exact FullID
// (sessions sharing only a name prefix keep their trace). A deleter error
// is logged and never fails the delete. Pass nil to detach.
func (m *Manager) SetTraceDeleter(d TraceDeleter) { m.traceDeleter = d }

// notifySessionStart tells the trace ingestor, then fires onSessionStart.
func (m *Manager) notifySessionStart(sess *Session) {
	if m.traceIngest != nil {
		m.traceIngest.SessionStarted(m.store.Snapshot(sess))
	}
	for _, fn := range m.onSessionStart {
		fn(sess)
	}
}

// AppendTimeline appends one line to a session's existing timeline.md,
// through the live tracker when there is one, else the folder on disk.
func (m *Manager) AppendTimeline(id, line string) error {
	m.mu.Lock()
	tracker := m.trackers[id]
	m.mu.Unlock()
	if tracker == nil {
		tracker = ResumeTracker(m.dataDir, &Session{FullID: id})
	}
	return tracker.appendTimeline(line)
}

// SetScratchReleaser sets the callback that releases a session's own
// temporary files when the session ends. It runs on the session manager's
// end path — before the registered SessionEnd listeners — for the pi,
// claude-code, opencode, aider and goose backend files (task capture files
// and per-session worker config directories) that the daemon created at
// launch and that the run left behind. It receives the ending session, so
// it releases exactly that session's files and never a live session's. See
// internal/llm/scratch for the created-path record it works from.
func (m *Manager) SetScratchReleaser(fn func(*Session)) {
	m.sessionTempRelease = fn
}

// emitSessionEnd is the one place a session's terminal state is delivered:
// first the scratch releaser drops the session's own leftover temp files
// (best effort — a refused removal stays put and the autonomous temp sweep
// may still collect it later), then the registered end listener runs,
// unchanged in behaviour. Every end path (complete, failed, killed,
// interrupted-after-restart, ...) funnels through here.
func (m *Manager) emitSessionEnd(sess *Session) {
	// Every end path funnels here: write the end time and exit note when the
	// record has none (a kill already wrote them), so a finished record always
	// says when and how it ended.
	if sess.EndedAt == nil {
		m.store.Mutate(func() {
			stampEnd(sess, time.Now(), fmt.Sprintf("session process exited: %s", sess.State))
		})
		_ = m.store.Save(sess)
	}
	if m.onSessionReap != nil {
		// Normal completion: the reap may wait out a grace period, so it
		// never blocks the state transition that called us.
		go m.onSessionReap(sess)
	}
	if m.sessionTempRelease != nil {
		m.sessionTempRelease(sess)
	}
	if m.dataDir != "" && finishSignalOffered(sess) {
		// The next start reads a cut-off worker's signal to learn it had finished.
		if !m.store.Snapshot(sess).LostInRestart {
			_ = os.Remove(m.FinishSignalPath(sess))
		}
		m.forgetNotDelivered(sess.FullID)
	}
	if m.traceIngest != nil {
		m.traceIngest.SessionEnded(m.store.Snapshot(sess))
	}
	if m.onSessionEnd != nil {
		m.onSessionEnd(sess)
	}
}

// SetClaudeAliveChangeHandler (BL355) sets the callback invoked when claude_alive
// transitions from true → false (AI process died, session is a zombie).
func (m *Manager) SetClaudeAliveChangeHandler(fn func(sess *Session)) {
	m.onClaudeAliveChange = fn
}

// SetOnChatMessage sets the callback for structured chat messages from chat-mode backends.
func (m *Manager) SetOnChatMessage(fn func(sessionID, role, content string, streaming bool)) {
	m.onChatMessage = fn
}

// EmitChatMessage fires the chat message callback if registered.
// BL264 / v6.11.18 — also marks channel activity so chat-mode sessions
// transition WaitingInput → Running on assistant/user messages, same
// as MCP/ACP channel-bearing sessions.
func (m *Manager) EmitChatMessage(sessionID, role, content string, streaming bool) {
	if m.onChatMessage != nil {
		m.onChatMessage(sessionID, role, content, streaming)
	}
	// Don't bump on system/transient indicator chunks ("processing...",
	// "thinking...", "ready") — those don't represent real activity.
	// v6.11.19 — pass content so the classifier can detect completion /
	// input-needed signals from the message text itself.
	if role == "user" || role == "assistant" {
		m.MarkChannelActivityFromText(sessionID, content)
	}
}

// SetOnResponseCaptured sets the callback invoked when a session's last response is captured.
func (m *Manager) SetOnResponseCaptured(fn func(*Session, string)) {
	m.onResponseCaptured = fn
}

// FinalResponse is a session's own final message, read from the log its agent
// keeps. reason says why there is none: screen text and summaries never stand in.
func (m *Manager) FinalResponse(id string) (text, reason string) {
	sess, ok := m.findSession(id)
	if !ok {
		return "", "no such session"
	}
	snap := m.store.Snapshot(sess)
	switch {
	case snap.BackendFamily == "claude-code":
		ids := conversationIDs(&snap)
		// A later session on the same conversation writes into the same file.
		until := m.nextStart(&snap, func(o *Session) bool { return sharesAny(conversationIDs(o), ids) })
		text = claudeFinalMessage(claudeTranscripts(ids), snap.CreatedAt, until)
		reason = "this session's Claude Code transcript holds no finished message"
	case IsPiBackendFamily(snap.BackendFamily):
		text = m.piFinalMessage(&snap)
		reason = "this session's pi log holds no finished message"
	default:
		reason = fmt.Sprintf("datawatch cannot read a final message from a %s session", snap.BackendFamily)
	}
	if text != "" {
		return text, ""
	}
	return "", reason
}

func (m *Manager) nextStart(s *Session, match func(*Session) bool) (first time.Time) {
	for _, other := range m.store.List() {
		o := m.store.Snapshot(other)
		if o.FullID != s.FullID && o.CreatedAt.After(s.CreatedAt) && (first.IsZero() || o.CreatedAt.Before(first)) && match(&o) {
			first = o.CreatedAt
		}
	}
	return first
}

// CaptureResponse is the recent terminal text of a session, for its record and notices.
func (m *Manager) CaptureResponse(sess *Session) string {
	// BL338 — use tmux capture-pane -p (rendered terminal) instead of
	// the raw pipe-pane log. The TUI spinner writes thousands of
	// animation frames per minute; the last 30 log lines are almost
	// always pure noise. tmux renders the virtual terminal internally
	// so cursor-movement sequences are honoured — words have correct
	// spacing. -S -200 scrolls back 200 lines to capture content above
	// the current TUI viewport.
	if sess.TmuxSession != "" {
		if out, err := exec.Command("tmux", "capture-pane", "-p", "-S", "-200", "-t", sess.TmuxSession).Output(); err == nil {
			if clean := stripResponseNoise(strings.TrimSpace(string(out))); clean != "" {
				return clean
			}
		}
	}
	// Final fallback: raw log file with StripANSI.
	tail, err := m.TailOutput(sess.FullID, 30)
	if err == nil && tail != "" {
		return stripResponseNoise(tail)
	}
	return ""
}

// stripResponseNoise filters lines from a captured response that are
// purely TUI animation / status decoration. Conservative — preserves
// any line that contains substantive prose; only drops lines that
// match the known noise patterns.
func stripResponseNoise(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, raw := range lines {
		// Strip ANSI first so the noise check sees plain text.
		clean := StripANSI(raw)
		clean = strings.TrimRight(clean, " \t\r")
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" {
			out = append(out, "") // preserve paragraph breaks
			continue
		}
		if isResponseNoiseLine(trimmed) {
			continue
		}
		out = append(out, clean)
	}
	// Collapse 3+ consecutive blank lines down to 1.
	collapsed := make([]string, 0, len(out))
	blanks := 0
	for _, l := range out {
		if l == "" {
			blanks++
			if blanks <= 1 {
				collapsed = append(collapsed, l)
			}
			continue
		}
		blanks = 0
		collapsed = append(collapsed, l)
	}
	return strings.TrimSpace(strings.Join(collapsed, "\n"))
}

// isResponseNoiseLine returns true for lines that are purely TUI
// animation / status decoration. Order matters — most specific tests
// first.
//
// v5.26.23 — operator-reported regression: "Last response now has
// only the animated stuff and not real response data." v5.26.15's
// pattern list caught box-drawing characters anywhere in the line,
// which killed real prose framed by claude's TUI borders (e.g.
// `│  Here is your answer  │`). Re-tightened so prose-with-decoration
// passes through; only PURE decoration is filtered. The new rule:
// a line is "noise" only when it has < 3 consecutive letters
// (substantive prose has at least one 3+-letter word) AND matches
// one of the structural shapes below.
func isResponseNoiseLine(s string) bool {
	// Pure-glyph spinner / progress / box-drawing lines.
	switch s {
	case "*", "·", "●", "○", "◯", "◉", "✢", "✶", "✺", "✻", "✽", "⏳",
		"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏",
		"❯", "│", "─", "•", "╭", "╮", "╯", "╰", "├", "┤", "┬", "┴", "┼":
		return true
	}
	// All-decoration multi-char border lines like "╭────────╮" or
	// "├─────┤" — every rune is a box-drawing char or whitespace.
	if isPureBoxDrawing(s) {
		return true
	}
	// v5.26.31 — TUI label borders like "──── datawatch claude ──"
	// (mostly ─/│ with a short embedded title). Real prose doesn't
	// look like this; the previous filter passed it through because
	// "datawatch claude" hits hasWord3.
	if isLabeledBorder(s) {
		return true
	}
	// Pure status-timer fragments: e.g. "(7s · timeout 1m)" or
	// "(5s)". Match BEFORE the hasWord3 gate because "timeout" /
	// "remaining" have 3+ letters but are still timer noise.
	if isPureStatusTimer(s) {
		return true
	}
	// v5.26.31 — embedded status-timer fragments inside a longer
	// progress/spinner line, e.g.
	//   `* Perambulating… (11m 42s · ↓ 22.2k tokens · thinking)`
	// The full line passes hasWord3 ("Perambulating") so the anchored-
	// footer rule kept it. Detect the timer signature directly.
	if hasEmbeddedStatusTimer(s) {
		return true
	}
	// v5.26.31 — single-spinner + digit/whitespace only. Lines like
	// `✻                                2` carry no prose but were
	// missed by the multi-spinner check (count=1) and the pure-glyph
	// switch (the digit broke it).
	if isSpinnerCounter(s) {
		return true
	}
	// v5.26.31 — bare digits + whitespace only ("                  2").
	// Claude pane-capture sometimes leaves the spinner column on the
	// previous line and only the counter on the next. Real prose has
	// at least one letter.
	if isPureDigitLine(s) {
		return true
	}
	// v5.26.31 — broaden the literal-footer match. Previous logic
	// only ran the anywhere-in-line check when hasWord3 was false,
	// so footer hints with leading TUI glyphs like
	//   `⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt`
	// snuck through. Now we apply it unconditionally — accept the
	// rare false-positive ("the doc says press esc to interrupt" in
	// real prose) for the much larger correct-positive volume.
	noisePatterns := []string{
		"esc to interrupt", "esc to back", "esc to go back",
		"shift+tab to cycle", "ctrl+b ctrl+b", "ctrl+b ", " ctrl+b",
		"↑↓ to navigate", "↑/↓", "enter to confirm", "esc to cancel",
		"· timeout", "· budget",
		"running in background", "(in background)",
		"to run in background",
		"bypass permissions",
		"press up to edit", "edit queued messages",
		"datawatch_complete:",
	}
	lower := strings.ToLower(s)
	for _, p := range noisePatterns {
		if strings.Contains(lower, strings.ToLower(p)) {
			return true
		}
	}
	if !hasWord3(s) {
		// No prose AND none of the patterns hit — multi-spinner check
		// is the last gate.
		spinners := []rune{'✢', '✶', '✺', '✻', '✽', '●', '○', '◯', '◉', '*'}
		spinnerHits := 0
		for _, r := range s {
			for _, sp := range spinners {
				if r == sp {
					spinnerHits++
					break
				}
			}
		}
		if spinnerHits >= 2 {
			return true
		}
	}
	return false
}

// isLabeledBorder catches "──── label ──" style TUI section dividers
// where most of the line is `─` runs and there's a short embedded
// label. Threshold: ≥60% of non-space runes are box-drawing AND the
// line has at least 6 box-drawing runes total. v5.26.31.
func isLabeledBorder(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	box := 0
	nonSpace := 0
	for _, r := range t {
		if r == ' ' || r == '\t' {
			continue
		}
		nonSpace++
		switch r {
		case '╭', '╮', '╯', '╰', '├', '┤', '┬', '┴', '┼', '│', '─', '═',
			'╞', '╡', '╪':
			box++
		}
	}
	if nonSpace < 8 || box < 6 {
		return false
	}
	return float64(box)/float64(nonSpace) >= 0.60
}

// hasEmbeddedStatusTimer catches lines like
//
//	`* Perambulating… (11m 42s · ↓ 22.2k tokens · thinking)`
//
// where the parenthesized timer fragment sits inside a longer line.
// Signal: a digit immediately followed by `s `, `m `, or `ms` + a `·`
// somewhere on the line. v5.26.31.
func hasEmbeddedStatusTimer(s string) bool {
	if !strings.Contains(s, "·") {
		return false
	}
	// look for "<digit><unit><space>" or "<digit><unit><end>"
	r := []rune(s)
	for i := 0; i < len(r)-1; i++ {
		if r[i] >= '0' && r[i] <= '9' {
			// peek next char or two
			n := r[i+1]
			if n == 's' || n == 'm' || n == 'h' {
				// peek char after the unit; if absent, end-of-line, or
				// whitespace/punct — count it as a timer marker.
				if i+2 >= len(r) {
					return true
				}
				after := r[i+2]
				if after == ' ' || after == '\t' || after == ')' || after == 's' /* "ms" */ {
					return true
				}
			}
		}
	}
	return false
}

// isPureDigitLine catches lines that are only digits + whitespace,
// optionally with a trailing unit fragment (`10s`, `5ms`, `2h`,
// `10s)`). Real prose has at least 3 letters in a row; this rule
// catches stray status-timer fragments the v5.26.31 first pass
// missed (operator spotted "10s)" leaking through).
func isPureDigitLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	digits := 0
	letters := 0
	for _, r := range t {
		if r >= '0' && r <= '9' {
			digits++
			continue
		}
		if r == ' ' || r == '\t' {
			continue
		}
		// Allow timer unit chars + trailing punctuation typical of
		// fragments: s, m, h, ms, ), (, %, and middot.
		switch r {
		case 's', 'm', 'h', ')', '(', '%', '·', '↑', '↓', ',':
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			letters++
			if letters >= 3 {
				return false // real word present
			}
			continue
		}
		return false
	}
	// Need at least one digit AND no real word. Pure-letter "abc"
	// shouldn't reach here, but defend against it.
	return digits >= 1 && letters < 3
}

// isSpinnerCounter catches single-spinner lines with a trailing
// counter, e.g. `✻                                2`. Real prose
// doesn't look like this. v5.26.31.
func isSpinnerCounter(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	spinnerRunes := map[rune]bool{
		'✢': true, '✶': true, '✺': true, '✻': true, '✽': true,
		'●': true, '○': true, '◯': true, '◉': true, '*': true,
		'⠋': true, '⠙': true, '⠹': true, '⠸': true, '⠼': true,
		'⠴': true, '⠦': true, '⠧': true, '⠇': true, '⠏': true,
		// v5.26.31 — claude uses '·' (middot) as a spinner frame too,
		// and '❯' appears as a queue-line marker prefix.
		'·': true, '❯': true,
	}
	spinnerCount := 0
	letterCount := 0
	for _, r := range t {
		if r == ' ' || r == '\t' {
			continue
		}
		if spinnerRunes[r] {
			spinnerCount++
			continue
		}
		if r >= '0' && r <= '9' {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			letterCount++
			if letterCount >= 3 {
				return false // real word present
			}
		}
		// other non-spinner / non-digit / non-letter — assume it's not
		// a pure spinner-counter line
		return false
	}
	return spinnerCount >= 1
}

// hasWord3 returns true when s contains a run of 3+ ASCII letters
// (case-insensitive). Cheap stand-in for "this looks like prose"
// that doesn't trip on numeric-only lines, spinner-only lines, or
// box-drawing lines.
func hasWord3(s string) bool {
	streak := 0
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			streak++
			if streak >= 3 {
				return true
			}
		} else {
			streak = 0
		}
	}
	return false
}

// isPureBoxDrawing returns true for lines that are entirely box-
// drawing chars + whitespace (no prose, no numbers). Catches
// "╭────╮" / "├────┤" / "│   │" border-only lines.
func isPureBoxDrawing(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	saw := false
	for _, r := range t {
		switch r {
		case '╭', '╮', '╯', '╰', '├', '┤', '┬', '┴', '┼', '│', '─', '═',
			'╞', '╡', '╪':
			saw = true
		case ' ', '\t':
			// whitespace allowed
		default:
			return false
		}
	}
	return saw
}

// isPureStatusTimer returns true for parenthesized status-timer
// lines like "(7s · timeout 1m)" or "(5s)". The "(timeout" /
// "(elapsed" / "·" / "min" markers + a digit are the signal; the
// length cap rules out long prose that happens to be parenthesized.
func isPureStatusTimer(s string) bool {
	t := strings.TrimSpace(s)
	if len(t) > 60 {
		return false
	}
	if !strings.HasPrefix(t, "(") || !strings.HasSuffix(t, ")") {
		return false
	}
	hasDigit := false
	for _, r := range t {
		if r >= '0' && r <= '9' {
			hasDigit = true
			break
		}
	}
	if !hasDigit {
		return false
	}
	// Match the well-known timer keywords. Without one, a generic
	// "(see note 1)" is allowed through.
	lower := strings.ToLower(t)
	for _, kw := range []string{
		"timeout", "elapsed", "remaining", "cooldown", "budget",
		"in background", "ctrl+b",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	// Pure "(5s)" or "(123ms)" — second-or-millisecond duration in
	// parens with no other content. Conservative: require the s/ms
	// suffix.
	bare := strings.TrimSuffix(strings.TrimPrefix(t, "("), ")")
	bare = strings.TrimSpace(bare)
	if strings.HasSuffix(bare, "s") || strings.HasSuffix(bare, "ms") {
		// Quick check that the prefix is purely numeric.
		stripped := strings.TrimSuffix(strings.TrimSuffix(bare, "ms"), "s")
		stripped = strings.TrimSpace(stripped)
		if stripped != "" {
			allDigits := true
			for _, r := range stripped {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return true
			}
		}
	}
	return false
}

// lastResponseCache (BL291, v5.5.0) — short TTL cache so a flurry of
// /api/sessions/response or chat-channel reads doesn't trigger one
// CaptureResponse per call. CaptureResponse fans out to TailOutput
// which can read the entire encrypted session log (no seek-tail path
// for the encrypted reader); without this cache a chat reply burst on
// a multi-megabyte encrypted log measurably bloated daemon RSS.
//
// Bounded to lastResponseCacheMax entries so the sync.Map doesn't grow
// forever as new sessionIDs accumulate over a long-lived daemon. Eviction
// is best-effort: when the cache is at capacity an entry whose `at` is
// older than the TTL is dropped on every Store.
var lastResponseCache sync.Map // fullID → *cachedResponse
var lastResponseEvictAt time.Time

const lastResponseCacheMax = 256

type cachedResponse struct {
	at   time.Time
	body string
}

// evictStaleResponseCache walks the cache once and drops any entry whose
// `at` is older than 5×TTL. Cheap (size cap is small) and only invoked
// when the cache is at/over its bound.
func evictStaleResponseCache() {
	cutoff := time.Now().Add(-10 * time.Second)
	count := 0
	lastResponseCache.Range(func(k, v any) bool {
		count++
		if c, ok := v.(*cachedResponse); ok && c.at.Before(cutoff) {
			lastResponseCache.Delete(k)
		}
		return true
	})
	// If still over, drop a few arbitrary entries to claw back room.
	if count > lastResponseCacheMax {
		dropped := 0
		lastResponseCache.Range(func(k, _ any) bool {
			lastResponseCache.Delete(k)
			dropped++
			return dropped < count-lastResponseCacheMax
		})
	}
}

// GetLastResponse returns the most recent LLM response for a session.
// BL178 (v5.1.0 reopen) — for sessions that are still alive (running or
// waiting_input), re-capture from the live tmux pane on every read so a
// browser tab that's been open for days never sees a frozen reply.
// For terminated sessions the stored value is the last word and is
// returned as-is.
//
// BL291 (v5.5.0) — the live re-capture path is gated behind a 2-second
// TTL cache. See lastResponseCache above.
func (m *Manager) GetLastResponse(fullID string) string {
	sess, ok := m.store.Get(fullID)
	if !ok {
		// Try short ID
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return ""
		}
	}
	// stalled falls through the default: the process is gone (or silent beyond
	// the window), so fresh capture is unavailable and the stored LastResponse
	// IS the latest view — we return it below.
	switch sess.State {
	case StateRunning, StateWaitingInput:
		// A waiting session keeps its Ollama summary as last_response, which Android Auto and push
		// read, rather than a raw capture; a running one is always captured live.
		if sess.State == StateWaitingInput {
			// Fast-path: SummaryGeneratedAt is already set on the session struct.
			if !sess.SummaryGeneratedAt.IsZero() {
				return sess.LastResponse
			}
			// Race-path: the inline summarizer goroutine may have already written
			// to m.summaries (via StoreSummary) but not yet finished saving the
			// session struct. Check the in-memory summary map directly so the
			// first API poll after a running→waiting_input transition returns the
			// Ollama summary rather than raw tmux capture.
			if stored, ok := m.GetSummary(sess.FullID); ok && stored.Summary != "" {
				sess.LastResponse = stored.Summary
				sess.LastSummaryLong = stored.LongSummary
				sess.SummaryGeneratedAt = stored.GeneratedAt
				_ = m.store.Save(sess)
				return stored.Summary
			}
		}
		if v, ok := lastResponseCache.Load(sess.FullID); ok {
			if c, ok := v.(*cachedResponse); ok && time.Since(c.at) < 2*time.Second {
				return c.body
			}
		}
		if fresh := m.CaptureResponse(sess); fresh != "" {
			now := time.Now()
			lastResponseCache.Store(sess.FullID, &cachedResponse{at: now, body: fresh})
			// Best-effort eviction so the cache doesn't grow forever.
			// Walk every ~10 s; cheap and bounded.
			if now.Sub(lastResponseEvictAt) > 10*time.Second {
				lastResponseEvictAt = now
				evictStaleResponseCache()
			}
			if fresh != sess.LastResponse {
				sess.LastResponse = fresh
				_ = m.store.Save(sess)
			}
			return fresh
		}
		// BL338 — fresh capture returned empty (tmux pane is all noise
		// or unavailable). Don't return a stale stored value that may
		// have been captured with the old pre-fix StripANSI (recognisable
		// because it contains no ASCII spaces despite being longer than
		// 20 chars — concatenated TUI tokens). Return "" so callers show
		// nothing rather than garbled text.
		stored := sess.LastResponse
		if len(stored) > 20 && !strings.Contains(stored, " ") {
			return ""
		}
	}
	return sess.LastResponse
}

// SetChatMemoryHandler sets a handler for memory commands in chat-mode sessions.
func (m *Manager) SetChatMemoryHandler(fn func(tmuxSession, text string) (string, bool)) {
	m.chatMemoryFn = fn
}

// AddRateLimitListener registers a callback invoked after a session
// transitions to StateRateLimited. Unlike SetStateChangeHandler it is
// chainable: every registered listener fires, and registering one never
// replaces another. hasReset is false when the rate-limit pattern matched
// but no reset time could be parsed (resetAt is then the zero time).
func (m *Manager) AddRateLimitListener(fn func(backend string, resetAt time.Time, hasReset bool)) {
	if fn == nil {
		return
	}
	m.rateLimitMu.Lock()
	defer m.rateLimitMu.Unlock()
	m.rateLimitListeners = append(m.rateLimitListeners, fn)
}

// notifyRateLimit fires every registered rate-limit listener.
func (m *Manager) notifyRateLimit(backend string, resetAt time.Time, hasReset bool) {
	m.rateLimitMu.RLock()
	ls := append([]func(string, time.Time, bool){}, m.rateLimitListeners...)
	m.rateLimitMu.RUnlock()
	for _, fn := range ls {
		fn(backend, resetAt, hasReset)
	}
}

// SetOnRateLimitFallback sets the callback for triggering fallback chain on rate limit.
func (m *Manager) SetOnRateLimitFallback(fn func(*Session)) {
	m.onRateLimitFallback = fn
}

// OutputHandler returns the currently registered output callback (may be nil).
func (m *Manager) OutputHandler() func(*Session, string) {
	return m.onOutput
}

// scrubTmuxEnvCommand is typed into a PRD-owned pane shell before the LLM
// backend launches.
//
// Incident: tmux sets TMUX in every pane to the socket of the server that
// owns it, and tmux gives TMUX priority over TMUX_TMPDIR when choosing a
// server. An LLM running in a pane that issued a tmux command (even one
// meant for a sandbox via TMUX_TMPDIR) therefore still reached the
// production server and could kill its sessions. Unsetting both in the pane
// shell makes tmux fall back to the default socket resolution, which the
// LLM can no longer point at production by accident. The pane shell
// outlives the LLM process, so restarts and resumes inherit the scrub.
// The daemon's own environment is deliberately left untouched.
const scrubTmuxEnvCommand = "unset TMUX TMUX_TMPDIR"

// scrubPaneTmuxEnv types scrubTmuxEnvCommand into sess's pane shell when the
// session was started with ScrubTmuxEnv. It is the single place both the
// initial launch and the restart/resume relaunch go through, so every
// backend is covered. Failure is logged, not fatal: the launch proceeds.
func (m *Manager) scrubPaneTmuxEnv(sess *Session) {
	if sess == nil || !sess.ScrubTmuxEnv || sess.TmuxSession == "" {
		return
	}
	if err := m.tmux.SendKeys(sess.TmuxSession, scrubTmuxEnvCommand); err != nil {
		fmt.Printf("[warn] scrub tmux env for %s: %v\n", sess.ID, err)
	}
	m.installPaneTmuxGuard(sess)
}

// Ceiling paths recorded on Session.CeilingPath.
const (
	// CeilingPathScope: the pane shell runs inside a systemd user scope.
	CeilingPathScope = "scope"
	// CeilingPathWatchdog: the /proc watchdog enforces the ceiling.
	CeilingPathWatchdog = "watchdog"
	// CeilingPathNone: no ceiling applies (operator opt-out or no mechanism).
	CeilingPathNone = "none"
)

// Seams for tests; production values talk to the host.
var (
	scopeAvailableFn = resources.ScopeAvailable
	procExistsFn     = func() bool { return resources.ProcFS{Root: "/proc"}.Exists() }
	hostTotalMBFn    = resources.HostTotalMB
	scopeCommandFn   = resources.ScopeCommand
	killPaneGroupFn  = func(pgid int) error {
		return exec.Command("kill", "-KILL", "--", "-"+strconv.Itoa(pgid)).Run()
	}
)

// paneLaunchPlan says how a worker's pane is started.
type paneLaunchPlan struct {
	Path      string   // CeilingPath* constant, "" when the pane is not a worker pane
	CeilingMB int      // resolved ceiling; 0 when none
	Cmd       []string // pane command (scope path only); nil = tmux default shell
}

// planPaneLaunch resolves the ceiling and the launcher for a worker pane.
// Only PRD-owned worker sessions (ScrubTmuxEnv) get a plan; the scope wraps
// the pane's shell, never the tmux server or the new-session call.
func (m *Manager) planPaneLaunch(sess *Session, ov resources.Override) paneLaunchPlan {
	if sess == nil || !sess.ScrubTmuxEnv {
		return paneLaunchPlan{}
	}
	limits := config.DefaultResourceLimits()
	if m.cfg != nil {
		c := m.cfg.ResourceLimits
		if c.MemorySharePercent > 0 {
			limits.MemorySharePercent = c.MemorySharePercent
		}
		if c.MemoryFloorMB > 0 {
			limits.MemoryFloorMB = c.MemoryFloorMB
		}
		if c.MemoryCapMB > 0 {
			limits.MemoryCapMB = c.MemoryCapMB
		}
	}
	total, _ := hostTotalMBFn() // 0 on error: the floor applies
	ceil := resources.ResolveCeiling(total, limits, ov)
	if ceil.NoCeiling() {
		return paneLaunchPlan{Path: CeilingPathNone}
	}
	switch resources.SelectStatus(scopeAvailableFn(), procExistsFn()) {
	case resources.StatusScope:
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		bin, args, err := scopeCommandFn(resources.ScopeSpec{
			ID:        fmt.Sprintf("%s-%d", sess.FullID, time.Now().Unix()),
			Kind:      "worker",
			CeilingMB: ceil.MB,
			Command:   []string{shell},
		})
		if err == nil {
			return paneLaunchPlan{Path: CeilingPathScope, CeilingMB: ceil.MB, Cmd: append([]string{bin}, args...)}
		}
		fmt.Printf("[warn] scope launcher for %s: %v; using the watchdog\n", sess.ID, err)
		if procExistsFn() {
			return paneLaunchPlan{Path: CeilingPathWatchdog, CeilingMB: ceil.MB}
		}
		return paneLaunchPlan{Path: CeilingPathNone}
	case resources.StatusWatchdog:
		return paneLaunchPlan{Path: CeilingPathWatchdog, CeilingMB: ceil.MB}
	default:
		return paneLaunchPlan{Path: CeilingPathNone}
	}
}

// startWorkerPane creates the tmux session for sess, recording the ceiling
// path on it. The scope path hands the wrapped shell command to tmux as the
// pane command; the watchdog path starts a plain pane and watches it.
func (m *Manager) startWorkerPane(sess *Session, cols, rows int, ov resources.Override) error {
	m.takePaneEnvNames(sess.TmuxSession) // a new pane has nothing pending
	plan := m.planPaneLaunch(sess, ov)
	if plan.Path != "" {
		sess.CeilingPath, sess.CeilingMB = plan.Path, plan.CeilingMB
	}
	if len(plan.Cmd) > 0 {
		if pl, ok := m.tmux.(PaneLauncher); ok {
			return pl.NewSessionWithPaneCommand(sess.TmuxSession, cols, rows, plan.Cmd)
		}
		sess.CeilingPath, sess.CeilingMB = CeilingPathNone, 0
	}
	if err := m.tmux.NewSessionWithSize(sess.TmuxSession, cols, rows); err != nil {
		return err
	}
	if sess.CeilingPath == CeilingPathWatchdog {
		m.startPaneWatchdog(sess)
	}
	return nil
}

// startPaneWatchdog turns job control off in the pane shell, so every worker
// process stays in the pane's process group, and watches that group until the
// tmux session ends or the ceiling is passed.
func (m *Manager) startPaneWatchdog(sess *Session) {
	pp, ok := m.tmux.(PanePIDer)
	if !ok || sess.CeilingMB <= 0 {
		return
	}
	_ = m.tmux.SendKeys(sess.TmuxSession, "set +m")
	pgid := pp.PanePID(sess.TmuxSession)
	if pgid <= 1 {
		return
	}
	tmuxSession, ceilingMB, id := sess.TmuxSession, sess.CeilingMB, sess.ID
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(resources.WatchdogInterval)
		defer t.Stop()
		for range t.C {
			if !m.tmux.SessionExists(tmuxSession) {
				close(done)
				return
			}
		}
	}()
	go func() {
		res := resources.WatchGroup(done, resources.ProcFS{Root: "/proc"}, pgid, 0, ceilingMB,
			resources.WatchdogInterval, killPaneGroupFn)
		if res.Killed {
			fmt.Printf("[warn] session %s passed its %d MB memory ceiling; its process group was ended (%s)\n", id, ceilingMB, res)
		}
	}()
}

// StartOptions holds optional parameters for starting a session.
type StartOptions struct {
	// BeforeLaunch runs after admission, before anything of the session exists.
	// An error stops the start.
	BeforeLaunch func() error
	// AdmitClass is the capacity admission class the daemon decided for this
	// start ("worker", "supervisor" or "operator"; empty means operator). It
	// is set only by daemon code, never copied from a request field.
	AdmitClass string
	// PreAdmitted is set by a caller that already admitted this start on the
	// capacity ledger (the REST start handler, an autonomous manager launch),
	// so Manager.Start does not admit it a second time.
	PreAdmitted bool
	// AdmitRestart marks a restart of a worker session. It keeps the worker
	// class and re-enters the admission queue at the head (capacity.Request.Resume).
	AdmitRestart bool

	Name          string            // optional human-readable name
	Backend       string            // override LLM backend name (empty = use manager default)
	LaunchFn      LaunchFunc        // override launch function (nil = use manager default)
	BackendObj    llm.Backend       // override backend object (for Resumable dispatch)
	ResumeID      string            // LLM session ID to resume (passed to Resumable backends)
	AutoGitCommit *bool             // deprecated/ignored: task sessions are committed automatically; retained for API compatibility
	AutoGitInit   *bool             // per-session override for auto git init (nil = use manager default)
	Env           map[string]string // environment variable overrides (for profile-based launches)

	// WorkerProfile is the resolved worker profile this session starts
	// with (empty = the session is not profile-based). At start time the
	// manager asks the backend for a per-field outcome when it implements
	// the duck-typed `interface{ RecordApplied(workerprofile.WorkerProfile) []workerprofile.FieldOutcome }`
	// optional interface, and records the list on the session start record
	// (Session.AppliedFields) so the operator can see exactly which
	// profile fields the backend dropped. Claude Code applies the profile
	// in its own launch path and does not implement the interface, so it
	// is left untouched.
	WorkerProfile workerprofile.WorkerProfile

	// Effort (BL41) — operator-supplied thoroughness hint:
	// "quick", "normal", "thorough". Empty falls through to
	// session.default_effort config. Recorded on Session.Effort. For
	// claude-code a value given here also sets `--effort` (quick=low,
	// normal=medium, thorough=high) when neither ClaudeEffort below nor
	// the worker profile names an effort. So does a configured default
	// other than the built-in "normal".
	Effort string

	// v5.27.5 — claude-code per-session overrides forwarded to
	// `--permission-mode`, `--model`, `--effort`. Empty values mean
	// "use cfg.Session defaults". Most-specific-wins: per-task
	// (PRD executor) → per-PRD → per-session (these fields) →
	// global cfg.Session.{PermissionMode,Model,…}.
	PermissionMode string
	Model          string

	// ClaudeEffort is claude-code's real reasoning-effort level, emitted
	// as `--effort <level>` on the claude CLI (low|medium|high|xhigh|max).
	// Applied in Start only to backends implementing SetEffort(string);
	// other backends silently ignore it. When set it is authoritative at
	// launch and restart; empty leaves the level to the worker profile,
	// then to Effort above (see launchClaudeEffort).
	ClaudeEffort string

	// ThinkingLevel — the pi --thinking level override (off|minimal|
	// low|medium|high, validated at the set_thinking_level write edge)
	// resolved per-task → per-story → per-PRD by the autonomous executor.
	// Applied in Start only to backends implementing SetThinkingLevel(string)
	// (the pi family); other backends silently ignore it. Empty = leave the
	// global cfg.Pi.ThinkingLevel (applied earlier in Start) as-is.
	ThinkingLevel string

	// EphemeralWorkspace (v5.26.26) — set by handleStartSession when
	// it created ProjectDir via the project_profile clone path. Causes
	// Manager.Delete to reap the cloned tree after the session ends.
	// Default false; only set true at the clone site.
	EphemeralWorkspace bool

	// ScrubTmuxEnv makes the pane shell run `unset TMUX TMUX_TMPDIR`
	// before the LLM backend is launched. See scrubTmuxEnvCommand for why.
	// Set by PRD-owned launchers only; operator-started interactive
	// sessions leave it false. Recorded on Session.ScrubTmuxEnv so restart
	// and resume re-apply it to the fresh pane shell.
	ScrubTmuxEnv bool

	// MemoryCeiling is the per-project / per-task-kind ceiling override
	// (already picked with resources.PickOverride). Zero value = no override.
	// Only used for worker panes (ScrubTmuxEnv).
	MemoryCeiling resources.Override

	// Skills (v6.13.7) — comma-separated list of synced-skill names to
	// inject into <ProjectDir>/.datawatch/skills/<name>/ at session
	// start. Empty falls through to the project profile's Skills field
	// (resolved by handleStartSession). Already-set values win — that
	// preserves explicit per-session picks over profile defaults.
	Skills []string

	// LLMRef + ComputeNodeRef (v7.0.0-alpha.21) — operator's session-start
	// pick from the v7 unified registries. handleStartSession resolves the
	// LLM (kind + compute targets) and validates the ComputeNode if both
	// are supplied. These fields are persisted on the Session for audit
	// + per-run inference routing. Empty when the operator used the
	// legacy v6 backend path (Backend field above).
	LLMRef         string
	ComputeNodeRef string

	// v7.0.0-alpha.41 — per-LLM session settings from the inference
	// registry. When set, override cfg.GetOutputMode / GetInputMode /
	// GetConsoleSize so per-named-LLM values are respected.
	OutputMode  string
	InputMode   string
	ConsoleCols int
	ConsoleRows int

	// OneShot — see Session.OneShot. When true, DATAWATCH_COMPLETE: in
	// pane output terminates the session (StateComplete). Default false
	// (interactive — DATAWATCH_COMPLETE: → StateWaitingInput).
	OneShot bool

	// Subprocess — run Task as a child process (bash -c) instead of via a
	// Claude Code tmux session. Completion is signaled by exit code.
	// No TUI rendering, no DATAWATCH_COMPLETE: scraping required.
	Subprocess bool

	// LSPLanguage (v8.7.0) — key from cfg.LSP.Servers to activate for
	// OpenCode backends ("go", "typescript", "python", …). Persisted on
	// the Session and written to <projectDir>/opencode.json at launch.
	// Empty = no LSP for this session.
	LSPLanguage string

	// OllamaURL (v8.7.1) — resolved Ollama base URL for ollama/* models on
	// a compute node. Written to opencode.json at launch.
	OllamaURL string

	// NodeAddress — the compute node's address for pi-family and opencode
	// sessions, resolved from the compute registry by the server. Persisted on
	// the Session (Session.NodeAddress) so a resume or restart reuses the host.
	NodeAddress string

	// Chrome (v8.8.3) — when non-nil, passes --chrome (true) or --no-chrome (false)
	// to claude-code at launch. Nil = omit flag (use claude default).
	Chrome *bool

	// BL347/BL351 — session lineage.
	// ParentID is the FullID of the session spawning this one. Empty for root sessions.
	// KillChildren: when true, killing the spawned session will also kill
	// all sessions whose ParentID equals this session's FullID (direct children only).
	// KillChildrenRecursive: like KillChildren but propagates to all descendants.
	ParentID              string
	KillChildren          bool
	KillChildrenRecursive bool

	// Priority orders the session's calls in the capacity wait queue (higher
	// first). Zero is the default and is not stored.
	Priority int

	// PRDID, TaskID, and StoryID link an autonomous task session to its executor
	// so the PWA detail view can filter sessions by PRD and show which task is
	// actively being worked on. StoryID added BL385 Phase 4 for memory scope routing.
	PRDID  string
	TaskID string
	// AutomatonID (defaults to PRDID) and SpendRole attribute the session's
	// spend ledger entry.
	AutomatonID string
	SpendRole   string
	// LaunchRole is the role the session starts with; Start writes it to the
	// record before the first save.
	LaunchRole string
	// ModelUse — see Session.ModelUse.
	ModelUse string

	// RequireUse is the model use this start needs, set by the daemon's
	// schedule, pipeline and agent start paths. Start refuses it when the
	// model entry does not allow the use, and records it as ModelUse. A start
	// that runs only a command needs none. UseRef is the entry the caller
	// chose when Backend holds only its kind.
	RequireUse string
	UseRef     string
	// SpendProject is the project the session belongs to; recorded for
	// supervisor sessions so their ledger entries carry it.
	SpendProject string
	StoryID      string
	// TaskTitle is the PRD task's title, used for the automatic task commit subject.
	TaskTitle string

	// Tags (BL461) are the session's own tag IDs, validated against the tag
	// registry before the session is created. Duplicates are dropped.
	Tags []string

	// Git — when true, Start opts the session into git activity in its
	// project dir: `git init` (if the dir is not yet a repo), the
	// pre-session snapshot commit (PRD task sessions) and the
	// pre-checkpoint tag at start; and commitOnCompletion is allowed to
	// run its validation gate + completion commit (covering the
	// one-shot reaper / monitor / restart paths, which only have the
	// stored Session). Default false: Start touches no git at all and no
	// completion commit ever runs. Persisted on Session.Git so the flag
	// survives the restart paths.
	Git bool
	// WriteScope (auto-commit leak fix) — the session's effective write
	// directories (PRD.WriteDirs or the task's ProjectDir override,
	// resolved by the autonomous executor via
	// autonomous.EffectiveTaskWriteDirs). When non-empty, automatic
	// commits (pre-session snapshot, completion commit) stage only files
	// under these directories instead of sweeping the whole tree with
	// `git add -A`. nil/empty stages only the files changed since the
	// run started (see ProjectGit.SetRunStart), with a warning.
	WriteScope []string
	// ValidateCommands (validation gate): commands run in the project dir
	// before a one-shot's completion commit. Required for auto-commit of
	// one-shots started outside a PRD. See commitOnCompletion.
	ValidateCommands []string

	// SkipSnapshot — planning/judgment sessions must never stage or commit
	// the repo: they are read-only work (decompose, judge, verify) whose
	// output is a JSON verdict, not repo changes. When true, Start skips the
	// pre-session snapshot commit and commitOnCompletion skips the
	// completion commit entirely. Task-execution (executor) sessions leave
	// this false and keep their current commit behaviour.
	SkipSnapshot bool

	// RequireExistingWorktree — set for sessions whose project directory is
	// an Automaton-owned linked worktree. When true, Start must fail
	// instead of creating or initialising the project directory: the
	// directory has to exist already and its .git entry has to be the
	// gitlink file of a linked worktree. A missing worktree is therefore
	// reported, never replaced by an empty directory or a fresh
	// repository. False (the default) keeps the historical behaviour of
	// creating the directory and, for git one-shots, initialising a repo.
	RequireExistingWorktree bool
}

// ErrProjectDirNotWorktree is returned (wrapped) by Start when
// StartOptions.RequireExistingWorktree is set and the project directory is
// missing, is not a directory, or is not a linked worktree.
var ErrProjectDirNotWorktree = errors.New("project directory is not a linked worktree")

// checkExistingWorktree verifies that dir is an existing linked worktree:
// a directory whose .git entry is a regular file (the gitlink a linked
// worktree carries), not a directory (a standalone repository) and not
// absent. It never creates or modifies anything. dir must lie under one of
// roots (the allowed project roots); anything else is refused before any file
// is touched, and the path that is inspected is the contained one.
func checkExistingWorktree(roots []string, requested string) error {
	dir, err := containedUnderAny(roots, requested)
	if err != nil {
		return fmt.Errorf("%w: %s is outside the allowed project roots: %v", ErrProjectDirNotWorktree, requested, err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s does not exist; the worktree is missing", ErrProjectDirNotWorktree, dir)
		}
		return fmt.Errorf("%w: cannot inspect %s: %v", ErrProjectDirNotWorktree, dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrProjectDirNotWorktree, dir)
	}
	gi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return fmt.Errorf("%w: %s has no .git entry; the worktree is missing or was replaced", ErrProjectDirNotWorktree, dir)
	}
	if !gi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s has a .git directory, not a worktree link file; it is a standalone repository", ErrProjectDirNotWorktree, dir)
	}
	return nil
}

// containedUnderAny returns path cleaned and made absolute when it lies under
// one of roots, using gitguard.ContainedPath (so '..' and symlinks that leave
// the root are refused). Roots that are empty or cannot be resolved are
// skipped. When none contains path the last containment error is returned
// and the path result is empty: a refused value is never handed back.
func containedUnderAny(roots []string, path string) (string, error) {
	err := errors.New("no allowed project root is configured")
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		contained, cerr := gitguard.ContainedPath(root, path)
		if cerr == nil {
			return contained, nil
		}
		err = cerr
	}
	return "", err
}

// Start creates a new AI coding session for the given task.
// projectDir optionally specifies the working directory; if empty the default is used.
// opts may be nil for defaults.
func (m *Manager) Start(ctx context.Context, task, groupID, projectDir string, opts ...*StartOptions) (*Session, error) {
	var opt *StartOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	// Before admission: a refused start must not first wait for capacity.
	if err := m.CheckRequiredUse(opt); err != nil {
		return nil, err
	}
	// Every start path ends here, so admission lives here: a start nobody
	// admitted upstream takes its lease before any work and gives it back if
	// the launch fails.
	admit := m.startAdmitter()
	if admit == nil || (opt != nil && opt.PreAdmitted) {
		if err := beforeLaunch(opt); err != nil {
			return nil, err
		}
		sess, err := m.startSession(ctx, task, groupID, projectDir, opts...)
		m.noteOverSessionCap(sess)
		return sess, err
	}
	class := ""
	backend, model, role := "", "", ""
	restart := false
	if opt != nil {
		class, backend, model, restart = opt.AdmitClass, opt.Backend, opt.Model, opt.AdmitRestart
		if opt.LLMRef != "" {
			backend = opt.LLMRef
		}
		role = opt.SpendRole
	}
	release, bind, err := admit(ctx, StartAdmission{Class: class, Backend: backend, Model: model, Role: role, Restart: restart})
	if err != nil {
		return nil, err
	}
	// The default backend can be switched during the wait, so check what will launch now.
	if err := m.CheckRequiredUse(opt); err != nil {
		release()
		return nil, err
	}
	if err := beforeLaunch(opt); err != nil {
		release()
		return nil, err
	}
	sess, err := m.startSession(ctx, task, groupID, projectDir, opts...)
	if err != nil {
		release()
		return nil, err
	}
	bind(sess.FullID)
	m.noteOverSessionCap(sess)
	return sess, nil
}

func beforeLaunch(opt *StartOptions) error {
	if opt == nil || opt.BeforeLaunch == nil {
		return nil
	}
	return opt.BeforeLaunch()
}

// noteOverSessionCap tells the daemon (its hook) that an operator start went
// into the allowance above max_sessions.
func (m *Manager) noteOverSessionCap(sess *Session) {
	if sess == nil || sess.OverSessionCap == 0 {
		return
	}
	m.mu.Lock()
	hook := m.overSessionCap
	m.mu.Unlock()
	if hook != nil {
		hook("operator", sess.OverSessionCap)
	}
}

// SetOperatorSlots sets the allowance above max_sessions that only operator
// starts may use (0 = none).
func (m *Manager) SetOperatorSlots(n int) {
	if n < 0 {
		n = 0
	}
	m.mu.Lock()
	m.operatorSlots = n
	m.mu.Unlock()
}

// SetOverSessionCapHook sets the function called when an operator start goes
// into the allowance: the class and how far over max_sessions the start is.
func (m *Manager) SetOverSessionCapHook(fn func(class string, overBy int)) {
	m.mu.Lock()
	m.overSessionCap = fn
	m.mu.Unlock()
}

// SessionCapStatus is the host session cap and its two allowances.
type SessionCapStatus struct {
	Max             int `json:"max"`
	Active          int `json:"active"`
	OperatorSlots   int `json:"operator_slots"`
	SupervisorSlots int `json:"supervisor_slots"`
	// Over is how far active is above Max (operator allowance in use).
	Over int `json:"over,omitempty"`
}

// SessionCap reports the cap, the running count and the allowances.
func (m *Manager) SessionCap() SessionCapStatus {
	active := 0
	for _, s := range m.store.List() {
		if s.Hostname == m.hostname && (s.State == StateRunning || s.State == StateWaitingInput) {
			active++
		}
	}
	m.mu.Lock()
	st := SessionCapStatus{Max: m.maxSessions, Active: active, OperatorSlots: m.operatorSlots, SupervisorSlots: m.supervisorSlots}
	m.mu.Unlock()
	if st.Max > 0 && active > st.Max {
		st.Over = active - st.Max
	}
	return st
}

// AdmitClassForLaunchRole is the admission class of a scheduled spawn: the
// supervisor class for a schedule whose launch role is supervisor, otherwise
// empty (an operator start). The role is stored on the schedule record the
// daemon itself fires; it is not read from any start request.
func AdmitClassForLaunchRole(role string) string {
	if baseRole(role) == "supervisor" {
		return "supervisor"
	}
	return ""
}

// StartAdmission is what Manager.Start tells the admitter about a start no
// caller admitted upstream. Backend is the LLM entry name or backend kind;
// empty means the manager default.
type StartAdmission struct {
	Class, Backend, Model, Role string
	// Restart is set for a restarted worker: it queues at the head.
	Restart bool
}

// RestartAdmission is the admission class and queue position of a restart of
// sess: a worker session keeps the worker class and re-enters the queue at the
// head (it respects the cap, resumes before fresh work); any other session
// restarts as an operator start.
func RestartAdmission(sess *Session) (class string, restart bool) {
	if sess != nil && sess.SpendRole == "worker" {
		return "worker", true
	}
	return "", false
}

// StartAdmitFn takes the lease for a start. It returns how to give the lease
// back and how to bind it to the session once started; an error refuses the
// start.
type StartAdmitFn func(ctx context.Context, a StartAdmission) (release func(), bind func(sessionID string), err error)

// SetStartAdmitter wires the admission every Manager.Start applies. Nil (the
// default) admits nothing, which keeps tests and a daemon without capacity as
// they were.
func (m *Manager) SetStartAdmitter(fn StartAdmitFn) {
	m.mu.Lock()
	m.startAdmit = fn
	m.mu.Unlock()
}

// SetSupervisorSlots sets how many sessions above max_sessions a supervisor-
// class start may take, so the detector and the other supervisors can always
// start when workers have filled the session cap. 0 gives them no extra room.
func (m *Manager) SetSupervisorSlots(n int) {
	if n < 0 {
		n = 0
	}
	m.mu.Lock()
	m.supervisorSlots = n
	m.mu.Unlock()
}

func (m *Manager) startAdmitter() StartAdmitFn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startAdmit
}

// startSession is the launch itself, after admission.
func (m *Manager) startSession(ctx context.Context, task, groupID, projectDir string, opts ...*StartOptions) (*Session, error) {
	var opt *StartOptions
	if len(opts) > 0 && opts[0] != nil {
		opt = opts[0]
	}
	// BL461 — refuse the start before any work when a requested tag is unknown.
	var startTags []string
	if opt != nil && len(opt.Tags) > 0 {
		tags, err := m.ValidateTagIDs(opt.Tags)
		if err != nil {
			return nil, err
		}
		startTags = tags
	}
	// BL30 — refuse new sessions while a global cooldown is active
	// AND the operator has opted in via session.rate_limit_global_pause.
	if m.rateLimitGlobalPause && m.inGlobalCooldown() {
		return nil, ErrGlobalCooldown
	}

	// Refuse before any filesystem or git work once the daemon is draining.
	// registerLaunch repeats the check under mu, where it is race-free.
	if m.launchesDraining() {
		return nil, ErrDaemonDraining
	}

	// Check max sessions (count only running/waiting sessions on this host)
	overSessionCap := 0 // how far over max_sessions this operator start is
	if m.maxSessions > 0 {
		all := m.store.List()
		active := 0
		for _, s := range all {
			if s.Hostname == m.hostname && (s.State == StateRunning || s.State == StateWaitingInput) {
				active++
			}
		}
		limit := m.maxSessions
		usesAllowance := false
		m.mu.Lock()
		switch {
		case opt != nil && opt.AdmitClass == "supervisor":
			limit += m.supervisorSlots
		case opt == nil || opt.AdmitClass == "" || opt.AdmitClass == "operator":
			// An operator start may go into the operator allowance above the
			// cap. A worker (or any other class) never does.
			limit += m.operatorSlots
			usesAllowance = m.operatorSlots > 0
		}
		operatorSlots := m.operatorSlots
		m.mu.Unlock()
		if active >= limit {
			if usesAllowance {
				return nil, fmt.Errorf("%w (%d) reached and the operator allowance of %d above it is used up; raise autonomous.capacity_operator_reserve_host to allow more operator sessions", ErrMaxSessions, m.maxSessions, operatorSlots)
			}
			return nil, fmt.Errorf("%w (%d) reached", ErrMaxSessions, m.maxSessions)
		}
		if usesAllowance && active >= m.maxSessions {
			overSessionCap = active + 1 - m.maxSessions
		}
	}

	// Resolve project directory.
	//   - empty → session.default_project_dir, else user home (legacy default).
	//     REST already applied default_project_dir; MCP and other callers
	//     didn't, so a test daemon wrote CLAUDE.md/.mcp.json into the
	//     operator's real $HOME (B108).
	//   - relative + workspaceRoot set → join under workspaceRoot (F10 container mode)
	//   - relative + no workspaceRoot → joined under the process working
	//     directory
	//   - absolute → cleaned
	// A directory that came with the request (everything but the empty
	// default, and the configured default itself, which the REST layer fills
	// in) must lie under an allowed project root; see AllowedProjectRoots.
	requestSupplied := projectDir != ""
	// safeDir is the directory every filesystem call below uses. A request-
	// supplied directory becomes safeDir only through the roots check further
	// down; the daemon's own defaults are assigned to it directly.
	var safeDir string
	switch {
	case projectDir == "":
		home, _ := os.UserHomeDir()
		safeDir = home
		if d := m.configDefaultProjectDir(); d != "" {
			safeDir = d
		}
	case !filepath.IsAbs(projectDir):
		// A relative value is contained under the workspace root, or under
		// the process working directory when no root is configured.
		root := m.workspaceRoot
		if root == "" {
			cwd, werr := os.Getwd()
			if werr != nil {
				return nil, fmt.Errorf("resolve relative project dir: %w", werr)
			}
			root = cwd
		}
		resolved, rerr := resolveWorkspaceDir(root, projectDir)
		if rerr != nil {
			return nil, rerr
		}
		projectDir = resolved
	default:
		cleaned, cerr := gitguard.CleanProjectDir(projectDir)
		if cerr != nil {
			return nil, fmt.Errorf("project dir %q: %w", projectDir, cerr)
		}
		if d := m.configDefaultProjectDir(); d != "" && cleaned == filepath.Clean(d) {
			requestSupplied = false
			safeDir = filepath.Clean(d) // the daemon's own config value, not the request's
		} else {
			projectDir = cleaned
		}
	}
	if requestSupplied {
		// ResolveContainedProjectDir applies the allowed-roots check and
		// returns the value checked under the root that accepted it.
		checked, perr := gitguard.ResolveContainedProjectDir(projectDir, m.AllowedProjectRoots())
		if perr != nil {
			return nil, fmt.Errorf("project dir refused: %w", perr)
		}
		safeDir = checked
	}
	projectDir = safeDir
	if err := checkTypedDir(projectDir); err != nil {
		return nil, err
	}

	// An Automaton-owned worktree must already exist: never recreate it as
	// an empty directory (and never git-init it below).
	if opt != nil && opt.RequireExistingWorktree {
		if err := checkExistingWorktree(m.AllowedProjectRoots(), safeDir); err != nil {
			return nil, err
		}
	}

	// Ensure project dir exists
	if err := os.MkdirAll(safeDir, 0755); err != nil {
		return nil, fmt.Errorf("create project dir: %w", err)
	}

	// Pre-session snapshot: one-shot task sessions opt in via StartOptions.Git
	// and get a deterministic snapshot of the tree as of launch (init-ing the
	// repo first if the dir is not yet one). With Git false (default) Start
	// touches git in no way at all — no git init in the working dir, no
	// snapshot commit, no checkpoint tag. Interactive (non-one-shot)
	// sessions never auto-commit here, regardless of manager-level
	// auto-git settings or per-session overrides.
	// One-shot decision (BL474): resolve the effective backend name first
	// (opt.Backend wins, else the manager default) so the check sees the
	// real backend, not an alias. Prompt backends (<family>-prompt) are
	// headless one-run adapters and run one-shot by default; interactive
	// backends stay interactive. Decided once here for newly created
	// sessions; stored sessions are never rewritten on load.
	defaultName, defaultLaunch, defaultObj := m.defaultBackend()
	effectiveBackend := defaultName
	if opt != nil && opt.Backend != "" {
		effectiveBackend = opt.Backend
	}
	effectiveOneShot := effectiveOneShot(opt, effectiveBackend)

	projGit := NewProjectGit(projectDir)
	if opt != nil && effectiveOneShot && opt.Git {
		if !projGit.IsRepo() {
			if err := projGit.Init(); err != nil {
				fmt.Printf("[warn] git init %s: %v\n", projectDir, err)
			}
		}
		// Validation gate: only PRD-owned one-shots snapshot-commit here. An
		// ad-hoc one-shot must not commit operator work on its own.
		// SkipSnapshot (planning/judgment sessions) must never stage or commit
		// the repo, so it short-circuits here as well.
		if projGit.IsRepo() && opt.PRDID != "" && !opt.SkipSnapshot {
			if err := projGit.PreSessionCommit(opt.PRDID, opt.TaskTitle, opt.WriteScope); err != nil {
				fmt.Printf("[warn] pre-session commit: %v\n", err)
			}
		}
	}

	id, err := m.unusedSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session ID: %w", err)
	}
	fullID := fmt.Sprintf("%s-%s", m.hostname, id)
	// Tmux interprets '.' as a pane separator and ':' as a window separator in
	// target strings, so a FQDN hostname like "box.local" would break pipe-pane.
	// Sanitize for the tmux name only; fullID and sess.Hostname keep the real value.
	tmuxHostname := strings.NewReplacer(".", "-", ":", "-").Replace(m.hostname)
	tmuxSession := fmt.Sprintf("cs-%s-%s", tmuxHostname, id)

	backendName := effectiveBackend
	launchFn := defaultLaunch
	backendObj := defaultObj
	sessionName := ""
	resumeID := ""
	if opt != nil {
		if opt.Name != "" {
			sessionName = opt.Name
		}
		if opt.Backend != "" {
			backendName = opt.Backend
			// When a specific backend is requested, look it up in the registry
			// and wire its launch function (unless the caller supplied a custom one).
			if opt.LaunchFn == nil {
				if b, err := llm.Get(opt.Backend); err == nil {
					b2 := b // capture
					launchFn = func(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
						return b2.Launch(ctx, task, tmuxSession, projectDir, logFile)
					}
					backendObj = b2
					m.debugf("backend override: %q found in registry", opt.Backend)
				} else {
					m.debugf("backend override: %q not found in registry (%v), using manager default %q", opt.Backend, err, defaultName)
				}
			}
		}
		if opt.LaunchFn != nil {
			launchFn = opt.LaunchFn
		}
		if opt.BackendObj != nil {
			backendObj = opt.BackendObj
		}
		if opt.ResumeID != "" {
			resumeID = opt.ResumeID
		}
	}

	// Claude Code explicit-model backstop: a claude-code launch must name an
	// explicit model. datawatch refuses to fall back to the operator's
	// account default — or to upgrade the model on its own — so a
	// claude-code launch with no model set is refused up front (before any
	// tracker, session record, or tmux pane is created) instead of running
	// under whatever the account picks. When a model is named, the persisted
	// session record carries exactly the value the backend passes to the CLI
	// as --model.
	// A subprocess runs a shell command, not a model.
	isSubprocess := opt != nil && opt.Subprocess
	if b, ok := backendObj.(interface{ Name() string }); ok && b.Name() == "claude-code" && !isSubprocess {
		if opt == nil || opt.Model == "" {
			return nil, fmt.Errorf("claude-code launch refused: no explicit model set — datawatch will not fall back to the account default or upgrade the model on its own; name a model (e.g. \"sonnet\" or \"haiku\") in any of these places and try again: the `datawatch session new --model <name>` flag; the `model` field of POST /api/sessions/start; the MCP `start_session` `model` argument; the chat `new: model=<name>` token; or the LLM row via `datawatch llm models add <llm> --model <name>`")
		}
	}

	sess := &Session{
		OverSessionCap: overSessionCap,
		ID:             id,
		FullID:         fullID,
		Name:           sessionName,
		Task:           task,
		ProjectDir:     projectDir,
		TmuxSession:    tmuxSession,
		LogFile:        "", // will be set after tracker creation
		State:          StateRunning,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
		Hostname:       m.hostname,
		GroupID:        groupID,
		BackendFamily:  backendName,
		Effort:         m.resolveEffort(opt),
		EffortNamed:    m.chosenEffort(opt) != "",
	}
	if opt != nil && opt.EphemeralWorkspace {
		sess.EphemeralWorkspace = true
	}
	sess.AwaitingInputAfterRelaunch = resumeID != "" && task == ""
	if opt != nil {
		sess.ResumeID = opt.ResumeID
		// Kept so a restart runs at the level the launch named.
		sess.ClaudeEffort = opt.ClaudeEffort
	}
	if opt != nil && opt.ScrubTmuxEnv {
		sess.ScrubTmuxEnv = true
	}
	if opt != nil && len(opt.Skills) > 0 {
		sess.Skills = append([]string(nil), opt.Skills...)
	}
	// Record which worker-profile fields this backend honours at launch
	// (workerprofile.RecordApplied semantics: one outcome per field, in
	// stable order, each dropped field carrying the "backend cannot honour
	// this field" reason) so the session start record shows the operator
	// what the backend dropped. Duck-typed so backends that apply the
	// profile in their own launch path (Claude Code) are left untouched.
	if opt != nil && opt.WorkerProfile.Name != "" {
		// Retain the profile on the record so restart/resume re-applies the
		// same profile and the launch hook can read this session's MCP
		// selection (it must not silently relaunch profile-less).
		wp := opt.WorkerProfile
		sess.WorkerProfile = &wp
		if rec, ok := backendObj.(interface {
			RecordApplied(workerprofile.WorkerProfile) []workerprofile.FieldOutcome
		}); ok {
			sess.AppliedFields = rec.RecordApplied(opt.WorkerProfile)
		}
	}
	if opt != nil && opt.LLMRef != "" {
		sess.LLMRef = opt.LLMRef
	}
	if opt != nil && opt.ComputeNodeRef != "" {
		sess.ComputeNodeRef = opt.ComputeNodeRef
	}
	if effectiveOneShot {
		sess.OneShot = true
	}
	if opt != nil && opt.SkipSnapshot {
		sess.SkipSnapshot = true
	}
	if opt != nil && opt.Git {
		sess.Git = true
	}
	if opt != nil && opt.LSPLanguage != "" {
		sess.LSPLanguage = opt.LSPLanguage
	}
	if opt != nil && opt.Model != "" {
		sess.Model = opt.Model
	}
	if opt != nil {
		// Kept so a restart runs in the mode the launch named.
		sess.PermissionMode = opt.PermissionMode
	}
	if opt != nil && opt.OllamaURL != "" {
		sess.OllamaURL = opt.OllamaURL
	}
	if opt != nil && opt.NodeAddress != "" {
		sess.NodeAddress = opt.NodeAddress
	}
	if opt != nil && opt.ParentID != "" {
		sess.ParentID = opt.ParentID
	}
	if opt != nil && opt.Priority != 0 {
		sess.Priority = opt.Priority
	}
	if opt != nil && opt.KillChildren {
		sess.KillChildren = true
	}
	if opt != nil && opt.KillChildrenRecursive {
		sess.KillChildrenRecursive = true
	}
	if opt != nil && opt.PRDID != "" {
		sess.PRDID = opt.PRDID
	}
	if opt != nil {
		sess.AutomatonID = opt.AutomatonID
		if sess.AutomatonID == "" {
			sess.AutomatonID = opt.PRDID
		}
		sess.SpendRole = opt.SpendRole
		sess.LaunchRole = strings.TrimSpace(opt.LaunchRole)
		sess.ModelUse = opt.ModelUse
		if opt.RequireUse != "" && m.runsModel(opt) {
			sess.ModelUse = opt.RequireUse
		}
		if opt.SpendRole == spendledger.RoleSupervisor {
			sess.SpendProject = opt.SpendProject
		}
	}
	if opt != nil && opt.TaskID != "" {
		sess.TaskID = opt.TaskID
	}
	if opt != nil && opt.StoryID != "" {
		sess.StoryID = opt.StoryID
	}
	if opt != nil && opt.TaskTitle != "" {
		sess.TaskTitle = opt.TaskTitle
	}
	if len(startTags) > 0 {
		sess.Tags = startTags
	}
	if opt != nil && len(opt.WriteScope) > 0 {
		sess.WriteScope = opt.WriteScope
	}
	if opt != nil && len(opt.ValidateCommands) > 0 {
		sess.ValidateCommands = opt.ValidateCommands
	}

	// Before anything of this session exists. A subprocess session runs no
	// backend, so there is nothing to check.
	if opt == nil || !opt.Subprocess {
		if err := m.checkLaunch(sess); err != nil {
			return nil, err
		}
	}

	// Before the session folder is written, so a record rebuilt from it
	// after a kill still knows a one-time shell; and before it can be sent
	// anything.
	if opt == nil || !opt.Subprocess {
		m.armOneTimeShell(sess, backendObj, resumeID)
		armRunResult(sess, backendObj)
	}

	// Create the session tracker (git-tracked folder)
	tracker, err := NewTracker(m.dataDir, sess)
	if err != nil {
		return nil, fmt.Errorf("create session tracker: %w", err)
	}
	if m.encKey != nil && m.secureTracking == "full" {
		tracker.SetEncKey(m.encKey)
	}

	// Use tracker's output log path as the log file
	logFile := tracker.OutputLogPath()
	sess.LogFile = logFile
	sess.TrackingDir = tracker.SessionDir()

	// Store tracker in map
	m.mu.Lock()
	m.trackers[fullID] = tracker
	m.mu.Unlock()

	// Write session guardrails file (CLAUDE.md for claude-code, SESSION.md for others)
	templatePath := filepath.Join(filepath.Dir(m.dataDir), "templates", "session-guardrails.md")
	// Fall back to legacy CLAUDE.md template name, then well-known paths
	if _, err := os.Stat(templatePath); os.IsNotExist(err) {
		templatePath = filepath.Join(filepath.Dir(m.dataDir), "templates", "session-CLAUDE.md")
	}
	if _, err := os.Stat(templatePath); os.IsNotExist(err) {
		home, _ := os.UserHomeDir()
		templatePath = filepath.Join(home, ".local", "share", "datawatch", "templates", "session-guardrails.md")
	}
	// Default on; platform_context.enabled and the per-project override apply below.
	guardrailOpts := GuardrailsOptions{PlatformContextEnabled: true, PlatformContextText: platformcontext.PlatformContext}
	if m.cfg != nil {
		guardrailOpts.PlatformContextEnabled = m.cfg.PlatformContext.EffectiveEnabled(m.projectPolicyFor(sess.ProjectDir))
		guardrailOpts.PlatformContextText = m.cfg.PlatformContext.AppendNote(platformcontext.PlatformContext)
		// Fix: cfg.Memory.SessionAwareness (documented "injects memory
		// instructions into session guardrails, default true") was never
		// actually consulted here — only Memory.Enabled was. An operator
		// who turned memory on but explicitly set session_awareness=false
		// (expecting the guardrails injection specifically to stop) saw
		// no effect. Respect both.
		guardrailOpts.MemoryEnabled = m.cfg.Memory.Enabled && m.cfg.Memory.IsSessionAwareness()
		guardrailOpts.RTKEnabled = m.cfg.RTK.Enabled
		guardrailOpts.CrossSessionEnabled = m.cfg.CrossSession.IsEnabled()
	}
	_ = tracker.WriteSessionGuardrails(templatePath, sess, guardrailOpts)

	// Subprocess mode — run the task directly as a child process.
	// No tmux, no TUI, no DATAWATCH_COMPLETE: scraping; completion
	// is signaled by process exit code (0 = StateComplete, else StateFailed).
	if opt != nil && opt.Subprocess {
		sess.Subprocess = true
		sess.TmuxSession = ""
		sess.BackendFamily = "subprocess"
		if err := m.store.Save(sess); err != nil {
			return nil, fmt.Errorf("save subprocess session: %w", err)
		}
		m.saveSessionFolder(tracker)
		m.notifySessionCreated(sess)
		// Hold the session as a live runner before its goroutine starts, so
		// there is no window where it runs but is not registered.
		// runSubprocess releases it when it returns.
		m.RegisterRunner(sess.FullID)
		m.prepareSubprocessEnv(sess, opt.Env)
		go m.runSubprocess(sess)
		m.notifySessionStart(sess)
		m.runPlacementStartHook(sess)
		return sess, nil
	}

	// Register the launch before the tmux session exists so DrainLaunches can
	// find it. Every return path below deregisters it.
	launchCtx, cancelLaunch := context.WithCancel(llm.WithRunToken(ctx, sess.RunToken))
	if err := m.registerLaunch(sess, cancelLaunch); err != nil {
		cancelLaunch()
		return nil, err
	}
	defer m.deregisterLaunch(fullID)

	// Create tmux session with per-LLM console size.
	// LLM registry values (via opts) take precedence over cfg defaults.
	cols, rows := 80, 24
	if opt != nil && opt.ConsoleCols > 0 {
		cols = opt.ConsoleCols
		rows = opt.ConsoleRows
		if rows <= 0 {
			rows = 24
		}
	} else if m.cfg != nil {
		cols, rows = m.cfg.GetConsoleSize(backendName)
	}
	sess.ConsoleCols = cols
	sess.ConsoleRows = rows
	if opt != nil && opt.OutputMode != "" {
		sess.OutputMode = opt.OutputMode
	} else if m.cfg != nil {
		sess.OutputMode = m.cfg.GetOutputMode(backendName)
	}
	if backendName == "ollama" {
		sess.OutputMode = "chat" // Ollama sessions are chat only, whatever the request says
	}
	if sess.OutputMode == "chat" {
		m.disarmOneTimeShell(sess) // nothing is typed into a chat session
		sess.ScriptShell = false
	}
	if opt != nil && opt.InputMode != "" {
		sess.InputMode = opt.InputMode
	} else if m.cfg != nil {
		sess.InputMode = m.cfg.GetInputMode(backendName)
	}
	m.debugf("creating tmux session %q for backend=%q task_length=%d dir=%q size=%dx%d mode=%s", tmuxSession, backendName, len(task), projectDir, cols, rows, sess.OutputMode)
	var ceilingOv resources.Override
	if opt != nil {
		ceilingOv = opt.MemoryCeiling
	}
	if err := m.startWorkerPane(sess, cols, rows, ceilingOv); err != nil {
		return nil, fmt.Errorf("create tmux session: %w", err)
	}

	// opencode's interactive TUI uses alternate screen, which hides all output
	// from tmux scrollback. Disable alternate-screen so the TUI renders on the
	// main screen and scrollback works normally (same principle as ensureClaudeTUISetting).
	switch backendName {
	case "opencode", "opencode-acp":
		_ = m.tmux.DisableAlternateScreen(tmuxSession)
	}

	// Pipe tmux output to tracker's output.log (encrypted if --secure)
	if m.encKey != nil {
		encLogPath := logFile + ".enc"
		fifo, err := secfile.NewEncryptingFIFO(logFile+".pipe", encLogPath, m.encKey)
		if err != nil {
			m.abortLaunch(sess, tmuxSession, "spawn aborted: encrypted output FIFO setup failed")
			return nil, fmt.Errorf("create encrypting FIFO: %w", err)
		}
		// tmux pipes to the FIFO; encrypted output goes to .enc file
		if err := m.tmux.PipeOutput(tmuxSession, fifo.FIFOPath()); err != nil {
			_ = fifo.Close()
			m.abortLaunch(sess, tmuxSession, "spawn aborted: encrypted output pipe failed")
			return nil, fmt.Errorf("pipe tmux output (encrypted): %w", err)
		}
		// Store FIFO reference for cleanup on session end
		m.mu.Lock()
		if m.encFIFOs == nil {
			m.encFIFOs = make(map[string]*secfile.EncryptingFIFO)
		}
		m.encFIFOs[fullID] = fifo
		m.mu.Unlock()
		m.debugf("tmux session %q piped to encrypted FIFO → %s", tmuxSession, encLogPath)
	} else {
		if err := m.tmux.PipeOutput(tmuxSession, logFile); err != nil {
			m.abortLaunch(sess, tmuxSession, "spawn aborted: output pipe failed")
			return nil, fmt.Errorf("pipe tmux output: %w", err)
		}
		m.debugf("tmux session %q piped to %s", tmuxSession, logFile)
	}

	// Pre-launch hook (e.g. register per-session MCP channel for claude)
	if m.onPreLaunch != nil {
		m.onPreLaunch(sess)
	}

	// The backend is a singleton: hold the launch lock from the first
	// per-session setting until the launch has read them.
	unlockBackend := lockSharedBackend(backendObj)
	defer unlockBackend()

	// PRD workers must not read ancestor CLAUDE.md files (other sessions'
	// Session:/Task: lines). Set on every launch: the backend is a singleton.
	if ex, ok := backendObj.(interface{ SetExcludeAncestorClaudeMd(bool) }); ok {
		ex.SetExcludeAncestorClaudeMd(sess.PRDID != "")
	}
	// The claude --effort level is this launch's own request, set on every
	// launch for the same reason: left alone, the value of an earlier session
	// would carry into this one.
	setLaunchEffort(backendObj, m.startEffort(opt))
	// Set session name on the backend (for --name flag) if it supports it
	if nb, ok := backendObj.(llm.Nameable); ok && sess.Name != "" {
		nb.SetSessionName(sess.Name)
	}

	// Model and permission mode are this session's own, set or cleared on
	// every launch: the backend is a singleton. An explicit opt.Model or
	// opt.PermissionMode below overrides what this leaves.
	ownModel := ""
	if opt != nil {
		ownModel = opt.Model
	}
	if used := m.resetLaunchModel(backendObj, backendName, ownModel); used != "" {
		sess.Model = used
	}
	setLaunchPermissionMode(backendObj, "")

	// Pi family: point the launch at the session's compute node. The backend
	// is shared across sessions, so this runs on every launch; a session that
	// names no node passes an empty address, which clears any earlier node.
	if nh, ok := backendObj.(interface{ SetNodeHost(string) }); ok {
		nh.SetNodeHost(sess.NodeAddress)
	}
	// pi: the delivery extension of this launch, if the hook wired one.
	setLaunchDeliveryExtension(backendObj, sess)

	// Pi family: pass the configured thinking level (pi.thinking_level) to
	// any backend that supports pi's own --thinking flag. "" = leave unset
	// so pi picks its model default. Both the interactive ("pi") and
	// one-shot ("pi-prompt") variants receive it; the level is one of the
	// closed set off|minimal|low|medium|high, validated by
	// config.ValidatePiThinkingLevel at every config write edge.
	if st, ok := backendObj.(interface{ SetThinkingLevel(string) }); ok {
		switch backendName {
		case "pi-prompt", "pi":
			if tl := m.cfg.Pi.ThinkingLevel; tl != "" {
				st.SetThinkingLevel(tl)
			}
		}
	}

	// BL363 T2+T3 — inject Goose provider/model/apikey/channel into goose family backends.
	switch backendName {
	case "goose", "goose-prompt":
		if p := m.cfg.Goose.Provider; p != "" {
			if sp, ok := backendObj.(interface{ SetProvider(string) }); ok {
				sp.SetProvider(p)
			}
		}
		if mo := m.cfg.Goose.Model; mo != "" {
			if sm, ok := backendObj.(interface{ SetModel(string) }); ok {
				sm.SetModel(mo)
			}
		}
		if k := m.cfg.Goose.APIKeyRef; k != "" {
			if sk, ok := backendObj.(interface{ SetAPIKey(string) }); ok {
				sk.SetAPIKey(k)
			}
		}
		// T3 — MCP channel: inject GOOSE_MCP__DATAWATCH__* env vars so Goose
		// can call datawatch MCP tools (reply, memory, session management, etc.)
		if m.cfg.Goose.ChannelEnabled {
			if sc, ok := backendObj.(interface{ SetChannelEnabled(bool) }); ok {
				sc.SetChannelEnabled(true)
			}
			if sid, ok := backendObj.(interface{ SetSessionFullID(string) }); ok {
				sid.SetSessionFullID(sess.FullID)
			}
			// BL385 Phase 4 — inject PRD/story context so subprocess MCP server
			// routes memory writes to session-local and recall walks the correct
			// scope hierarchy.
			if sess.PRDID != "" {
				if sp, ok := backendObj.(interface{ SetCallerPRDID(string) }); ok {
					sp.SetCallerPRDID(sess.PRDID)
				}
			}
			if sess.StoryID != "" {
				if ss2, ok := backendObj.(interface{ SetCallerStoryID(string) }); ok {
					ss2.SetCallerStoryID(sess.StoryID)
				}
			}
		}
		// BL372 — inject web search MCP server when enabled.
		if m.cfg.WebSearch.Enabled && m.cfg.WebSearch.URL != "" {
			if sw, ok := backendObj.(interface{ SetWebSearchEnabled(bool) }); ok {
				sw.SetWebSearchEnabled(true)
			}
			if su, ok := backendObj.(interface{ SetWebSearchURL(string) }); ok {
				su.SetWebSearchURL(m.cfg.WebSearch.URL)
			}
			if se, ok := backendObj.(interface{ SetWebSearchEngine(string) }); ok {
				se.SetWebSearchEngine(m.cfg.WebSearch.Engine)
			}
		}
	}

	// v5.27.5 — per-session claude-code overrides (permission_mode,
	// model, effort) forwarded to the backend before launch. Each
	// setter is gated by an interface check so non-claude backends
	// silently no-op. PRD executor populates these from the
	// per-task fields (most-specific-wins fallthrough).
	if opt != nil {
		setLaunchPermissionMode(backendObj, opt.PermissionMode)
		if opt.Model != "" {
			if mm, ok := backendObj.(interface{ SetModel(string) }); ok {
				mm.SetModel(opt.Model)
			}
		}
		if opt.ThinkingLevel != "" {
			if st, ok := backendObj.(interface{ SetThinkingLevel(string) }); ok {
				st.SetThinkingLevel(opt.ThinkingLevel)
			}
		}
		if opt.Chrome != nil {
			if cm, ok := backendObj.(interface{ SetChrome(bool) }); ok {
				cm.SetChrome(*opt.Chrome)
				// GH#172 D66 — persist the same decision onto the Session
				// record so it's visible/serialized after creation, not
				// just held inside the backend object's own private
				// field. Gated on the same `ok` check as SetChrome
				// itself, so the badge only ever reflects a backend that
				// actually honors the flag, not merely "requested".
				sess.ChromeEnabled = *opt.Chrome
			}
		}
	}

	// Apply profile environment variables to tmux session if provided
	if opt != nil {
		m.setProfileEnv(sess, opt.Env)
	}

	// Always inject DATAWATCH_SESSION_ID + DATAWATCH_BASE_URL so Claude Code
	// hook scripts can POST status-board events without needing daemon config.
	// GH#128 v8.12.0 — do NOT inject CLAUDE_CONFIG_DIR; bridges are registered
	// in ~/.claude/ (default) so spawned claude processes find them without
	// any config-dir override. Injecting a datawatch-scoped CLAUDE_CONFIG_DIR
	// caused auth credential and first-run onboarding issues.
	m.setSessionIdentityEnv(sess)
	m.armFinishSignal(sess)

	// Guarded sessions (autonomous task, or one-shot with validation
	// commands): a worker git commit hits the guard hooks; the harness
	// commits after validation. Nothing is written to the worktree config.
	m.armCommitGuard(sess, tmuxSession)

	// Launch the LLM backend in the tmux session.
	// GH#128: OneShot + bare shell task — wrap to emit DATAWATCH_COMPLETE: so
	// the one-shot reaper can kill the session after the command exits.
	// sess.Task keeps the original text; only the text sent to the LLM is wrapped.
	launchTask := task
	if sess.OneShot && strings.HasPrefix(task, "!") {
		launchTask = task + `; echo "DATAWATCH_COMPLETE: shell task done"`
	}
	launchTask = m.prependPlatformContextOnce(sess, backendName, launchTask)
	m.loadPaneEnv(sess) // the pane shell is already running; before the scrub
	m.scrubPaneTmuxEnv(sess)
	m.upsertLedger(sess)
	m.notifySessionCreated(sess)
	if launchFn != nil {
		var launchErr error
		if resumeID != "" {
			// A session profile (e.g. a lean one whose MCP selection is
			// datawatch) must be re-applied on resume: a profile-less resume
			// would start the session with a different toolset than it had.
			var profileResume ResumeLaunchFunc
			if m.profileResumeFn != nil {
				profileResume = m.profileResumeFn(sess)
			}
			if profileResume != nil {
				if sess.Name != "" && resumeID == sess.Name {
					m.debugf("launching %q with profile resume by name=%q", backendName, resumeID)
				} else {
					m.debugf("launching %q with profile resume=%q", backendName, resumeID)
				}
				launchErr = profileResume(launchCtx, launchTask, tmuxSession, projectDir, logFile, resumeID)
			} else if rb, ok := backendObj.(llm.Resumable); ok {
				// If the backend supports naming, pass the session name as resumeID
				// so LaunchResume can derive the deterministic UUID.
				if sess.Name != "" && resumeID == sess.Name {
					m.debugf("launching %q with resume by name=%q", backendName, resumeID)
				} else {
					m.debugf("launching %q with resume=%q", backendName, resumeID)
				}
				launchErr = rb.LaunchResume(launchCtx, launchTask, tmuxSession, projectDir, logFile, resumeID)
			} else {
				m.debugf("launching %q (no resume support, ignoring resumeID)", backendName)
				launchErr = launchFn(launchCtx, launchTask, tmuxSession, projectDir, logFile)
			}
		} else {
			m.debugf("launching %q", backendName)
			launchErr = launchFn(launchCtx, launchTask, tmuxSession, projectDir, logFile)
		}
		if launchErr != nil {
			m.abortLaunch(sess, tmuxSession, "spawn aborted: LLM backend launch failed")
			return nil, fmt.Errorf("launch LLM backend: %w", launchErr)
		}
		m.debugf("backend %q launched in tmux session %q", backendName, tmuxSession)
		unlockBackend()
		// Persist backend state for reconnect after daemon restart
		m.saveBackendState(sess)
	} else {
		// Fallback: run LLM binary directly (legacy path, no configured backend)
		llmCmd := fmt.Sprintf("cd %s && %s NO_COLOR=1 %s --add-dir %s %q", projectDir, llm.ClaudeSuggestionsOff, m.llmBin, projectDir, launchTask)
		if err := m.tmux.SendKeys(tmuxSession, llmCmd); err != nil {
			m.abortLaunch(sess, tmuxSession, "spawn aborted: sending the LLM command failed")
			return nil, fmt.Errorf("send LLM command: %w", err)
		}
		// Right after the paste: confirm the prompt was actually submitted.
		// Bracketed-paste TUIs (claude-code) can absorb the trailing Enter
		// into the paste event, leaving the task sitting in the input line
		// as a "[Pasted text #N]" placeholder while the operator waits.
		// Only for claude-code sessions (this is the legacy claude-code
		// fallback path); claude-code TUIs, not other backends, render the
		// paste-placeholder marker.
		if defaultName == "claude-code" || strings.Contains(m.llmBin, "claude") {
			// Assistant activity = the session already reports running, or
			// the pane has moved past the pending paste (marker expanded /
			// assistant output rendered). The monitor is not yet started at
			// this point, so the pane is the ground truth.
			assistantActive := func() bool {
				if sess.State == StateRunning {
					return true
				}
				cap, err := m.tmux.CapturePaneVisible(tmuxSession)
				if err != nil {
					return false
				}
				return !pastePending(cap)
			}
			if err := confirmPromptSubmitted(m.tmux, tmuxSession, assistantActive,
				30*time.Second, time.Second); err != nil {
				// Non-fatal: the session may still submit a moment later
				// (operator press, TUI latency). Log and let the monitor
				// and idle reaper handle a session that truly never starts.
				fmt.Printf("[warn] confirm prompt submitted for %s: %v\n", fullID, err)
			}
		}
	}

	// Update pre-session commit to use proper session ID now that we have one.
	// The pre-session commit was already made above; nothing more to do here.

	// Persist the session
	if err := m.store.Save(sess); err != nil {
		m.abortLaunch(sess, tmuxSession, "spawn aborted: session save failed")
		return nil, fmt.Errorf("save session: %w", err)
	}
	if sess.OneTimeShell != nil {
		// Not left to the late write: a kill must not lose the marker.
		if err := m.store.FlushIfDirty(); err != nil {
			fmt.Printf("[one-time-shell] %s: write the session record: %v\n", fullID, err)
		}
	}

	// Start monitoring the session output
	monCtx, cancel := context.WithCancel(launchCtx)
	m.mu.Lock()
	m.monitors[fullID] = cancel
	m.mu.Unlock()

	// BL29 — record the pre-session checkpoint tag once the session
	// ID exists. Best-effort; failure does not block start. Only for
	// sessions that opted into git (StartOptions.Git), so git-less
	// one-shots get no tags.
	if sess.OneShot && sess.Git && projGit.IsRepo() {
		if err := projGit.TagCheckpoint("pre", sess.ID, task); err != nil {
			fmt.Printf("[warn] pre-checkpoint tag: %v\n", err)
		}
	}

	m.goBG(func() { m.monitorOutput(monCtx, sess, projGit) })
	// v8.21.4: one-shot sessions need pane-watcher for DATAWATCH_COMPLETE: detection.
	// StartScreenCapture is normally called by PWA subscribers, but one-shot sessions
	// run autonomously with no browser connection. Start it at creation so completion
	// is detected regardless of whether any client is subscribed.
	if sess.OneShot && sess.TmuxSession != "" {
		m.goBG(func() {
			select { // let the TUI initialize before first capture
			case <-time.After(2 * time.Second):
			case <-monCtx.Done():
				return
			}
			m.StartScreenCapture(monCtx, sess.FullID, 500)
		})
	}

	m.armTaskDeliveryAfterStart(monCtx, sess, backendObj, resumeID)
	m.goBG(func() { m.deliverOneTimeShell(monCtx, fullID) })
	m.notifySessionStart(sess)
	m.runPlacementStartHook(sess)

	return sess, nil
}

// SendInput sends text input to a session that is waiting for input.
// source identifies the originator (e.g. "signal", "web", "mcp", "filter", "schedule").
// StartScreenCapture starts a goroutine that periodically captures the tmux pane
// and broadcasts it via onRawOutput. This provides reliable real-time terminal
// display without depending on fsnotify or FIFO pipes.
func (m *Manager) StartScreenCapture(ctx context.Context, fullID string, intervalMs int) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return
	}
	if intervalMs <= 0 {
		intervalMs = 200
	}
	// Started with a direct go statement (not goBG) so captureLoopCount in
	// tests can still attribute the goroutine to StartScreenCapture's caller;
	// the WaitGroup entry lets WaitBackground wait for it.
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		ticker := time.NewTicker(time.Duration(intervalMs) * time.Millisecond)
		defer ticker.Stop()
		var lastCapture string
		firstTick := true
		promptSeenCount := 0 // consecutive captures where prompt was detected
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current, ok := m.store.Get(fullID)
				if !ok || (current.State != StateRunning && current.State != StateWaitingInput && current.State != StateRateLimited) {
					return
				}
				// v5.27.6 (BL211) — use the operator-scroll-aware visible
				// capture for the PWA display channel, but use the live
				// tail for state detection. Reading the same scrolled-up
				// view for both purposes was the cause of the
				// "session-still-running-but-claude-already-finished" bug:
				// when the operator scrolls up, the visible capture pins
				// to the scrolled view and the daemon's prompt + completion
				// checks run on stale content.
				displayCapture, err := m.tmux.CapturePaneVisible(sess.TmuxSession)
				if err != nil {
					continue
				}
				stateCapture, stErr := m.tmux.CapturePaneLiveTail(sess.TmuxSession)
				if stErr != nil {
					stateCapture = displayCapture // fall back to old behaviour on capture error
				}
				capture := displayCapture
				// Recognised interstitial prompts (the auto-compact nudge
				// family) block the pane: the loop parks claude-code sessions on
				// them (detection only — the safe dismiss lands in a later
				// phase) and none of the waiting-input consumer side effects
				// fire (no needs-input alert or push, no response capture or
				// summarisation), because this path never takes the needs-input
				// transition. Run before the firstTick skip so a session adopted
				// after a daemon restart is recognised on attach, and outside
				// the content-change gate so a static pane that still carries the
				// blocking prompt keeps the session parked. While the pane shows a
				// recognised prompt, skip the rest of this tick's state detection:
				// the pane is blocked by the prompt, not by a needs-input question.
				if m.scanInterstitialTick(current, stateCapture, m.now()) {
					continue
				}
				// One-shot claude-code startup dialogs (workspace trust /
				// dev-channels consent) must be accepted: there is no human
				// at the terminal, and the log-line match in
				// processOutputLine can miss the TUI rendering. The capture
				// loop is the only component started unconditionally for
				// one-shot sessions, so it forms the reliable floor. Runs on
				// every tick, outside the content-change gate: a dialog whose
				// first Enter was swallowed (sent while the TUI was still
				// rendering) leaves a static pane, and only a per-tick
				// evaluation can re-send it. Gated on one-shot claude-code
				// inside the helper — a no-op for interactive sessions and
				// other backends.
				m.dismissClaudeStartupDialog(current, capture)
				// A launch proven failed ends here, before this screen
				// can complete it.
				if current.BackendFamily == "claude-code" && m.endIfLaunchFailed(fullID) {
					continue
				}
				// A non-zero claude exit ends the session failed, never
				// complete. Read on every tick: the proof that the agent is
				// gone can come after the line.
				if current.BackendFamily == "claude-code" {
					if status, failed := lastClaudeExitFailure(strings.Split(StripANSI(capture), "\n")); failed &&
						m.endIfClaudeExitedNonZero(fullID, status) {
						// This is the last tick: send the frame that shows why.
						if capture != lastCapture && m.onScreenCapture != nil {
							m.onScreenCapture(sess, strings.Split(capture, "\n"))
						}
						return
					}
				}
				// Only send if content changed
				if capture != lastCapture {
					lastCapture = capture //nolint:staticcheck
					// Send clean lines via pane_capture for terminal display
					if m.onScreenCapture != nil {
						lines := strings.Split(capture, "\n")
						m.onScreenCapture(sess, lines)
					}

					// Skip state detection on the first tick for interactive
					// sessions — this is the initial baseline capture when a
					// client connects/reconnects. Running detection here would
					// generate spurious alerts for prompts already on screen and
					// cause waiting_input → running → waiting_input cycles.
					// v8.21.1: one-shot sessions are NOT skipped on first tick —
					// after a daemon restart the LLM may have already output
					// DATAWATCH_COMPLETE: on a static pane; we must scan it now
					// or the session will never be detected as complete.
					if firstTick {
						firstTick = false
						if !current.OneShot {
							continue
						}
					}

					// BL266 / v6.11.24 — pane content changed counts as
					// "running" activity for the channel-state watcher.
					// Lets backends with no structural idle signal
					// (claude-code MCP) avoid spurious 15s WaitingInput
					// flips during long tool calls that DO update the
					// pane (most do).
					m.MarkChannelEvent(sess.FullID, EventRunning)

					// State detection from captured screen content.
					// v5.27.6 (BL211) — uses stateCapture (live tail) NOT
					// capture (display, may be scrolled view). Prompt /
					// completion patterns must read the live frame.
					stripped := StripANSI(stateCapture)
					capLines := strings.Split(stripped, "\n")

					// Recognise the CLI's passive self-update footer before
					// prompt classification (matchPromptInLines also skips it).
					m.noteSelfUpdateInLines(fullID, capLines)

					// Check for prompt patterns in last 10 non-empty lines
					matchedLine, promptCtx := m.matchPromptForSession(current, capLines, 10)
					if matchedLine != "" {
						promptSeenCount++
						// Always update PromptContext
						if current.PromptContext != promptCtx {
							current.PromptContext = promptCtx
							_ = m.store.Save(current)
						}
						// For ChannelReady sessions, require the prompt to persist for
						// 50+ consecutive captures (~10s at 200ms interval) before
						// transitioning. Claude has multi-second pauses between tool
						// calls (thinking, planning, waiting for permission) where the
						// ❯ prompt is visible but it's still processing.
						minSeen := 1
						if current.ChannelReady {
							minSeen = 50
						}
						if promptSeenCount >= minSeen {
							wasRunning := current.State == StateRunning
							if m.transitionOnPane(fullID, matchedLine, "", nil) {
								// Capture last response on running→waiting_input
								if wasRunning {
									go func(s *Session) {
										resp := m.CaptureResponse(s)
										if resp != "" {
											s.LastResponse = resp
											_ = m.store.Save(s)

											// Run dual summarizer synchronously (8s timeout) before
											// firing the push so the notification body already
											// contains the compressed summary.
											if m.dualSummarizeFn != nil {
												prevOffset := s.SummaryLogOffset
												text, newOffset, terr := m.OutputSince(s.FullID, prevOffset)
												if terr != nil {
													log.Printf("[summarizer] OutputSince error for session %s: %v", s.FullID, terr)
												} else if strings.TrimSpace(text) == "" || strings.Count(strings.TrimSpace(text), "\n") < 7 {
													log.Printf("[summarizer] skipping session %s — delta too short to summarize", s.FullID)
												} else {
													log.Printf("[summarizer] starting for session %s (pre-push, offset %d)", s.FullID, prevOffset)
													prevShort := ""
													if prev, ok := m.GetSummary(s.FullID); ok {
														prevShort = prev.Summary
													}
													sctx, scancel := context.WithTimeout(context.Background(), 8*time.Second)
													short, long, serr := m.dualSummarizeFn(sctx, text, prevShort)
													scancel()
													if serr != nil {
														log.Printf("[summarizer] LLM error for session %s (pre-push): %v — queuing async retry", s.FullID, serr)
														// Inline call timed out or failed; async follow-up
														// ensures the summary still arrives after the push.
														go m.triggerSummarize(s.FullID, 0)
													} else if strings.TrimSpace(short) != "" {
														log.Printf("[summarizer] updated LastResponse for session %s (short=%d long=%d chars, offset %d→%d)",
															s.FullID, len(short), len(long), prevOffset, newOffset)
														s.LastResponse = short
														s.LastSummaryLong = long
														s.SummaryGeneratedAt = time.Now()
														s.SummaryLogOffset = newOffset
														_ = m.store.Save(s)
														m.StoreSummary(s.FullID, SessionSummary{
															SessionID:   s.FullID,
															Summary:     short,
															LongSummary: long,
															GeneratedAt: time.Now(),
														})
													} else {
														log.Printf("[summarizer] empty result for session %s", s.FullID)
													}
												}
											}

											if m.onResponseCaptured != nil {
												m.onResponseCaptured(s, s.LastResponse)
											}
										} else {
											// No captured response — async summarize for last-summary endpoint only.
											m.triggerSummarize(s.FullID, 200)
										}
									}(current)
								}
							}
						}
					} else {
						promptSeenCount = 0
						// v6.11.26 — operator-debugged 2026-05-05: this
						// "no prompt → revert" branch was undoing every
						// gap-watcher WaitingInput transition within 200 ms,
						// then bumping UpdatedAt and bypassing the watcher
						// for the next 15 s window. Only revert if pane
						// content changed AND BL266 LastChannelEventAt is
						// fresh (real recent activity). Inside the
						// `if capture != lastCapture` branch already
						// guarantees pane changed, so just gate on LCE
						// freshness — must be within the watcher's gap
						// window.
						lceFresh := !current.LastChannelEventAt.IsZero() && time.Since(current.LastChannelEventAt) < DefaultRunningToWaitingGap
						if current.State == StateWaitingInput && sess.BackendFamily != "opencode-acp" && lceFresh {
							// No prompt found AND we just had real activity — flip back to running
							oldState := current.State
							current.State = StateRunning
							current.UpdatedAt = time.Now()
							_ = m.store.Save(current)
							if m.onStateChange != nil {
								m.onStateChange(current, oldState)
							}
						}
					}

					// B5: Detect when opencode exits to shell — session should complete
					// If a shell prompt (datawatch: or $) appears but the backend is opencode,
					// it means the TUI exited and dropped to the parent shell.
					if sess.BackendFamily == "opencode" {
						lastLine := ""
						for i := len(capLines) - 1; i >= 0; i-- {
							if l := strings.TrimSpace(capLines[i]); l != "" {
								lastLine = l
								break
							}
						}
						if strings.HasSuffix(lastLine, "$") || strings.HasPrefix(lastLine, "datawatch:") {
							// Shell prompt detected after opencode — session is done
							if current.State == StateRunning || current.State == StateWaitingInput {
								oldState := current.State
								projGit := NewProjectGit(current.ProjectDir)
								m.commitOnCompletion(current, projGit)
								current.State = StateComplete
								current.UpdatedAt = time.Now()
								_ = m.store.Save(current)
								if m.onStateChange != nil {
									m.onStateChange(current, oldState)
								}
								m.emitSessionEnd(current)
								m.triggerSummarize(current.FullID, 200)
								return
							}
						}
					}
					// A one-time shell ends on its own verdict only: the
					// command can print any other line.
					if m.endsOnVerdictOnly(fullID) {
						if m.readVerdict(fullID, strings.Join(capLines, "\n")) {
							return
						}
						continue
					}
					// A one-shot shell script that exited with an error.
					if failsOnShellFailureLine(current) && showsShellScriptFailure(capLines) &&
						m.failShellScript(current.FullID) {
						return
					}
					// Check for completion. For one-shot sessions scan ALL visible
					// lines — TUI footers (opencode spinner, status bar) push the
					// marker above the bottom 5 lines before the watcher fires.
					// For interactive sessions limit to 5 to avoid false positives
					// from older turns still on screen.
					// Use HasPrefix per-line to avoid false positives from command
					// echoes (e.g. "echo 'DATAWATCH_COMPLETE: ...'").
					completionDetected, completionRead := false, ""
					visibleScanLimit := 5
					if current.OneShot {
						visibleScanLimit = len(capLines)
					}
					echoEnd := lastTaskEchoIndex(capLines, current.Task)
					echoLocated := false
					for i, checked := len(capLines)-1, 0; i >= 0 && checked < visibleScanLimit; i-- {
						l := strings.TrimSpace(capLines[i])
						if l == "" {
							continue
						}
						checked++
						// Skip lines enclosed in TUI box-drawing borders (┃…┃ or │…│).
						// opencode renders user messages (including the task text that
						// contains "DATAWATCH_COMPLETE:" as an instruction) in bordered
						// boxes. Only the LLM's actual output appears as unbordered text.
						if strings.HasSuffix(l, "┃") || strings.HasSuffix(l, "│") {
							continue
						}
						// Skip the literal instruction placeholder appended to every TUI task
						// delivery: "DATAWATCH_COMPLETE: <one-sentence summary of what was done, used as the commit message>".
						// The LLM's real completion never contains the literal angle-bracket
						// placeholder text; this guards against the task-box remaining visible
						// on screen indefinitely while the LLM processes.
						if isCompletionPlaceholder(l) {
							m.debugf("StartScreenCapture: skipping placeholder line=%q session=%s", l, sess.FullID)
							continue
						}
						if !echoGate(i, echoEnd) {
							break
						}
						for _, pat := range m.effectiveCompletionPatterns() {
							if isRealCompletionLine(l, pat) && m.piResultAllows(sess, l) {
								echoLocated = echoEnd >= 0
								lRunes := []rune(l)
								lastR := ""
								if len(lRunes) > 0 {
									lastR = string(lRunes[len(lRunes)-1])
								}
								lShort := l
								if len(lShort) > 120 {
									lShort = lShort[:120]
								}
								m.debugf("StartScreenCapture: visible-scan match pat=%q line=%q (len=%d lastRune=%q) session=%s", pat, lShort, len(l), lastR, sess.FullID)
								completionDetected, completionRead = true, l
								break
							}
						}
						if completionDetected {
							break
						}
					}
					// v8.20.11 — for one-shot TUI sessions, the completion marker may
					// have been pushed into the scrollback by a progress animation
					// before the watcher fired (e.g. opencode's ⬝■ spinner). If the
					// visible scan missed it, re-check the last 500 scrollback lines.
					// Use matchesCompletionPattern (not bare HasPrefix) to handle TUI
					// box-drawing chars and indicator runes that prefix rendered lines.
					if !completionDetected && current.OneShot {
						if sb, sbErr := m.tmux.CapturePaneScrollback(sess.TmuxSession, 500); sbErr == nil {
							sbLines := strings.Split(StripANSI(sb), "\n")
							sbEchoEnd := lastTaskEchoIndex(sbLines, current.Task)
							for i, checked := len(sbLines)-1, 0; i >= 0 && checked < 500; i-- {
								l := strings.TrimSpace(sbLines[i])
								if l == "" {
									continue
								}
								checked++
								// Same box-border guard as the visible scan above.
								if strings.HasSuffix(l, "┃") || strings.HasSuffix(l, "│") {
									continue
								}
								// Same placeholder guard as the visible scan above.
								if isCompletionPlaceholder(l) {
									continue
								}
								if !echoGate(i, sbEchoEnd) {
									break
								}
								for _, pat := range m.effectiveCompletionPatterns() {
									if isRealCompletionLine(l, pat) && m.piResultAllows(sess, l) {
										echoLocated = sbEchoEnd >= 0
										sbRunes := []rune(l)
										sbLast := ""
										if len(sbRunes) > 0 {
											sbLast = string(sbRunes[len(sbRunes)-1])
										}
										sbShort := l
										if len(sbShort) > 120 {
											sbShort = sbShort[:120]
										}
										m.debugf("StartScreenCapture: scrollback-scan match pat=%q line=%q (len=%d lastRune=%q) session=%s", pat, sbShort, len(l), sbLast, sess.FullID)
										completionDetected, completionRead = true, l
										break
									}
								}
								if completionDetected {
									break
								}
							}
						}
					}
					// Task-echo suppression for screen capture: if the task was recently
					// delivered via send_input, suppress completion detection for 5 minutes.
					// The task text (which contains "DATAWATCH_COMPLETE:" as a placeholder
					// instruction) is visible in the opencode input field and then in a
					// TUI box for the full session. processOutputLine has a 5 s version of
					// this guard; StartScreenCapture needs a longer window because the box
					// stays on screen permanently, and needs to start BEFORE SendInput so
					// the input-field rendering phase is also covered.
					if completionDetected && !echoLocated {
						deliveredAt, wasDelivered := m.taskDeliveredTime(sess)
						if wasDelivered && m.now().Sub(deliveredAt) < 5*time.Minute {
							m.debugf("StartScreenCapture: suppressing completion within 5min task-echo window for %s (elapsed=%v)", sess.FullID, m.now().Sub(deliveredAt).Round(time.Second))
							completionDetected = false
						}
					}
					// BL468 — symmetric failure branch: a one-shot session that never
					// completed because pi exited non-zero shows the wrapper's
					// "DATAWATCH_PI_FAILED: pi exited with status <N> [ (model <m>) ]"
					// line in the pane. Scan the same way as the completion scans above
					// (box-border guard, echoGate, scrollback fallback) and transition
					// to StateFailed with the exit code recorded — not to StateComplete.
					// The terminal-state guard (running/waiting_input only) means an
					// already-failed (or complete/killed) session is never re-transitioned.
					if !completionDetected && current.OneShot && (current.State == StateRunning || current.State == StateWaitingInput) {
						failureLine := ""
						failureEchoLocated := false
						for i := len(capLines) - 1; i >= 0; i-- {
							l := strings.TrimSpace(capLines[i])
							if l == "" {
								continue
							}
							// Same box-border guard as the completion scan above.
							if strings.HasSuffix(l, "┃") || strings.HasSuffix(l, "│") {
								continue
							}
							if !echoGate(i, echoEnd) {
								break
							}
							if isRealFailureLine(l) {
								failureEchoLocated = echoEnd >= 0
								m.debugf("StartScreenCapture: failure-scan match line=%q session=%s", l, sess.FullID)
								failureLine = l
								break
							}
						}
						// Scrollback fallback, mirroring the v8.20.11 completion fallback:
						// the failure line may already have scrolled off the visible pane.
						if failureLine == "" {
							if sb, sbErr := m.tmux.CapturePaneScrollback(sess.TmuxSession, 500); sbErr == nil {
								sbLines := strings.Split(StripANSI(sb), "\n")
								sbEchoEnd := lastTaskEchoIndex(sbLines, current.Task)
								for i, checked := len(sbLines)-1, 0; i >= 0 && checked < 500; i-- {
									l := strings.TrimSpace(sbLines[i])
									if l == "" {
										continue
									}
									checked++
									// Same box-border and echo guards as the visible scan.
									if strings.HasSuffix(l, "┃") || strings.HasSuffix(l, "│") {
										continue
									}
									if !echoGate(i, sbEchoEnd) {
										break
									}
									if isRealFailureLine(l) {
										failureEchoLocated = sbEchoEnd >= 0
										m.debugf("StartScreenCapture: scrollback failure-scan match line=%q session=%s", l, sess.FullID)
										failureLine = l
										break
									}
								}
							}
						}
						// Same task-echo suppression as the completion path above: if the
						// echoed task text cannot be located and the task was delivered
						// recently, the marker text still being rendered on screen cannot
						// be the wrapper's own output — wait it out like the success path.
						if failureLine != "" && !failureEchoLocated {
							if deliveredAt, wasDelivered := m.taskDeliveredTime(sess); wasDelivered && m.now().Sub(deliveredAt) < 5*time.Minute {
								m.debugf("StartScreenCapture: suppressing failure within 5min task-echo window for %s (elapsed=%v)", sess.FullID, m.now().Sub(deliveredAt).Round(time.Second))
								failureLine = ""
							}
						}
						if failureLine != "" {
							failureExit := 0
							if n, ok := parsePiFailureExit(failureLine); ok {
								failureExit = n
							}
							oldState := current.State
							// No commitOnCompletion here: the post-session commit belongs
							// to the success path only; a failed run's changes stay
							// uncommitted so an operator can inspect them.
							current.State = StateFailed
							current.FailureExitCode = failureExit
							current.UpdatedAt = time.Now()
							_ = m.store.Save(current)
							if m.onStateChange != nil {
								m.onStateChange(current, oldState)
							}
							m.emitSessionEnd(current)
							return
						}
					}
					if completionDetected {
						release, claimed := m.claimCompletion(current.FullID)
						if !claimed {
							continue
						}
						if current.State == StateRunning || current.State == StateWaitingInput {
							oldState := current.State
							if !current.OneShot {
								// Interactive session: DATAWATCH_COMPLETE is not terminal —
								// treat as idle so the operator can keep sending input.
								// Mirrors the processOutputLine path (line ~4499).
								current.State = StateWaitingInput
								current.UpdatedAt = time.Now()
								_ = m.store.Save(current)
								if m.onStateChange != nil {
									m.onStateChange(current, oldState)
								}
								release()
								return
							}
							if !m.proveComplete(current, []string{completionRead}, true) {
								release()
								continue
							}
							projGit := NewProjectGit(current.ProjectDir)
							m.commitOnCompletion(current, projGit)
							current.State = StateComplete
							current.UpdatedAt = time.Now()
							_ = m.store.Save(current)
							if m.onStateChange != nil {
								m.onStateChange(current, oldState)
							}
							m.emitSessionEnd(current)
							m.triggerSummarize(current.FullID, 200)
							release()
							return
						}
						release()
					}
					// waiting→running flip is handled above (matchedLine == "" case)
				}
			}
		}
	}()
}

// goBG runs fn on a goroutine that WaitBackground waits for.
func (m *Manager) goBG(fn func()) {
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		fn()
	}()
}

// WaitBackground cancels every output monitor, closes every send queue and
// blocks until all goroutines started via goBG have exited, so nothing is
// still writing to the data dir afterwards. Intended for tests (call it before
// the data dir is removed) and for orderly shutdown; the manager must not
// start new sessions concurrently with it.
func (m *Manager) WaitBackground() {
	m.mu.Lock()
	for id, cancel := range m.monitors {
		cancel()
		delete(m.monitors, id)
	}
	m.mu.Unlock()
	m.sendQueuesMu.Lock()
	for id, q := range m.sendQueues {
		close(q.ch) // ends drainSessionSendQueue
		delete(m.sendQueues, id)
	}
	m.sendQueuesMu.Unlock()
	m.bg.Wait()
}

// KillTmuxSession terminates the tmux session for a datawatch session (e.g. after completion).
func (m *Manager) KillTmuxSession(fullID string) {
	m.killTmuxSessionFor(fullID, "KillTmuxSession called from "+callerAt(1))
}

// killTmuxSessionFor closes the pane of a session that is still in the store,
// giving the reason to the journal.
func (m *Manager) killTmuxSessionFor(fullID, why string) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return
	}
	m.killPane(fullID, sess.TmuxSession, why)
}

// sessionSendQueue serializes channel sends for one session.
type sessionSendQueue struct {
	ch chan sessionSendItem
}

type sessionSendItem struct {
	doSend func() error
	result chan error
}

// getOrCreateSendQueue returns the send queue for fullID, starting its drain
// goroutine on first use.
func (m *Manager) getOrCreateSendQueue(fullID string) *sessionSendQueue {
	m.sendQueuesMu.Lock()
	defer m.sendQueuesMu.Unlock()
	if q, ok := m.sendQueues[fullID]; ok {
		return q
	}
	q := &sessionSendQueue{ch: make(chan sessionSendItem, 256)}
	m.sendQueues[fullID] = q
	m.goBG(func() { m.drainSessionSendQueue(fullID, q) })
	return q
}

// drainSessionSendQueue is the per-session goroutine that serializes sends.
// For each batch: wait for typing idle before the first message, then flush
// any additional items that queued up during the wait without re-waiting.
func (m *Manager) drainSessionSendQueue(fullID string, q *sessionSendQueue) {
	for item := range q.ch {
		m.WaitTypingIdle(fullID, 30*time.Second, 90*time.Second)
		item.result <- item.doSend()
	drain:
		for {
			select {
			case next := <-q.ch:
				next.result <- next.doSend()
			default:
				break drain
			}
		}
	}
}

// QueueChannelSend enqueues a channel send for fullID and blocks until it
// completes. The first message in each burst waits for 30 s of typing idle
// (max 90 s); messages that arrive while waiting are batched and sent
// immediately after idle is confirmed, in arrival order.
func (m *Manager) QueueChannelSend(fullID string, doSend func() error) error {
	q := m.getOrCreateSendQueue(fullID)
	result := make(chan error, 1)
	q.ch <- sessionSendItem{doSend: doSend, result: result}
	return <-result
}

// WaitTypingIdle blocks until the operator has stopped typing in the session's
// xterm for at least idleFor, or until deadline is reached.
//
// It watches lastRawInputAt — the timestamp updated by SendRawKeys every time
// the operator sends a raw keystroke via the PWA xterm. This is the correct
// signal: TTY mtime is updated by program output (AI writing to the terminal),
// not just by user keystrokes, so watching mtime would incorrectly treat any
// active AI session as "typing" and hold messages for the full deadline.
//
// Returns true if the idle window was observed; false if deadline expired first
// (caller should send anyway — never drop a message). Returns true immediately
// when the session has had no recent xterm activity, which is the common case
// for session-to-session communication where no operator is present.
func (m *Manager) WaitTypingIdle(fullID string, idleFor, deadline time.Duration) bool {
	giveUp := time.Now().Add(deadline)
	poll := 300 * time.Millisecond
	for {
		m.mu.Lock()
		last := m.lastRawInputAt[fullID]
		m.mu.Unlock()
		if time.Since(last) >= idleFor {
			return true // no recent operator keystrokes — safe to send
		}
		remaining := time.Until(giveUp)
		if remaining <= 0 {
			return false
		}
		if poll > remaining {
			poll = remaining
		}
		time.Sleep(poll)
	}
}

// SetState manually overrides a session's state. Used for fixing stuck sessions.
func (m *Manager) SetState(fullID string, newState State) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return fmt.Errorf("session %s not found", fullID)
		}
	}
	oldState := sess.State
	switch {
	case newState.IsTerminal() && !oldState.IsTerminal():
		m.markEnded(sess, newState, EndReason{Caller: callerAt(0), Reason: "state set by an override"})
	default:
		sess.State = newState
		sess.UpdatedAt = time.Now()
		if !newState.IsTerminal() {
			clearEndStamp(sess)
		}
	}
	if newState == StateRateLimited {
		// Clear rate limit reset time
		sess.RateLimitResetAt = nil
	}
	_ = m.store.Save(sess)
	if m.onStateChange != nil {
		m.onStateChange(sess, oldState)
	}
	return nil
}

// ResizeTmux resizes a tmux pane to match the web terminal dimensions.
//
// v8.37.3 — skips the actual tmux resize when the pane is already the
// requested size. Every client sends resize_term unconditionally on
// session open (fitting to its own viewport); a redundant same-size
// resize-window call still triggers a genuine TUI repaint that
// StartScreenCapture's poll picks up as "content changed", incorrectly
// flipping a WaitingInput session to Running purely from opening it.
// Falls back to always resizing if the current size can't be read.
func (m *Manager) ResizeTmux(fullID string, cols, rows int) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return
		}
	}
	if curCols, curRows, err := m.tmux.WindowSize(sess.TmuxSession); err == nil && curCols == cols && curRows == rows {
		return
	}
	_ = m.tmux.ResizePane(sess.TmuxSession, cols, rows)
}

// channelCompletionPatterns — natural-language phrases that signal task
// completion when emitted via a structured channel (MCP reply / ACP /
// chat_message). DIFFERENT from the global completionPatterns
// (which only matches the DATAWATCH_COMPLETE: protocol marker for tmux
// pane content). Per the v6.11.6 lesson, natural-language patterns
// are unsafe in tmux pane-buffer replay — but channel messages are
// per-message events with no replay risk, so we can match looser.
//
// All matching is case-insensitive on the trimmed message text.
var channelCompletionPatterns = []string{
	"task complete",
	"task completed",
	"task is complete",
	"task is now complete",
	"successfully completed",
	"all tasks complete",
	"all tasks completed",
	"i've completed the task",
	"i have completed the task",
	"completed the task",
	"finished the task",
	"the task is now complete",
	"the work is complete",
	"all done",
	"task done",
	"job complete",
	"job done",
	"work is done",
	"work is complete",
}

// channelInputNeededPatterns — natural-language phrases that signal the
// LLM is asking the operator for input. Triggers WaitingInput.
var channelInputNeededPatterns = []string{
	"should i proceed",
	"should i continue",
	"shall i proceed",
	"shall i continue",
	"do you want me to",
	"would you like me to",
	"please confirm",
	"please advise",
	"awaiting your input",
	"awaiting your response",
	"awaiting confirmation",
	"waiting for your",
	"waiting for input",
	"need your input",
	"need your decision",
	"need your guidance",
	"need clarification",
	"can you clarify",
	"could you clarify",
	"how would you like",
	"what would you like",
}

// channelBlockedPatterns — phrases that signal the session is stuck on
// something the operator might need to address. Doesn't transition to
// a terminal state (too risky from text alone) but logs and surfaces
// the situation. Could be wired to a future StateBlocked.
var channelBlockedPatterns = []string{
	"i'm blocked",
	"i am blocked",
	"i'm stuck",
	"i am stuck",
	"unable to proceed",
	"cannot proceed",
	"can't proceed",
	"hit an error",
	"encountered an error",
	"blocked on",
	"stuck on",
}

// detectChannelStateSignal classifies a channel message content into
// one of: "complete", "input", "blocked", or "" (just activity).
//
// v6.11.20 — tightened from v6.11.19's any-substring match. Operator
// reported false-positive completions: phrases like "task complete"
// appear mid-conversation in normal claude-code output (e.g. "OK, the
// auth task is complete, now starting on routing") and prematurely
// marked sessions Complete, freezing the PWA's pane_capture display.
//
// New rules:
//   - completion: pattern must appear at the END of the trimmed message
//     (with optional trailing `.`, `!`, or whitespace). Mid-message
//     occurrences are ignored.
//   - input: same pattern set but ALSO end-of-message; trailing-`?`
//     heuristic kept but constrained — message must be ≤ 200 chars
//     (long messages with trailing rhetorical `?` are usually narration,
//     not a real ask).
//   - blocked: substring match retained; only logs (no transition), so
//     false positives are harmless.
func detectChannelStateSignal(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	// v6.11.23 — operator: "not capturing running has ended". v6.11.20's
	// whole-message-suffix was too strict — typical claude-code closes look
	// like "I've completed the task. The file is at foo.go:42. Let me know
	// if you want anything else." — the completion phrase is the suffix of
	// an EARLY sentence, not the message as a whole. Switch to per-sentence
	// suffix matching (split on .!?), which keeps mid-sentence false-positive
	// safety from v6.11.20 ("the auth task is complete, now starting on
	// routing" stays a single sentence and still doesn't end with the
	// pattern) while picking up multi-sentence wrap-ups.
	sentences := splitSentencesForChannelClassifier(text)
	for _, s := range sentences {
		sLow := strings.ToLower(strings.TrimRight(strings.TrimSpace(s), ".!"))
		if sLow == "" {
			continue
		}
		for _, p := range channelCompletionPatterns {
			if strings.HasSuffix(sLow, p) {
				return "complete"
			}
		}
	}
	for _, s := range sentences {
		sLow := strings.ToLower(strings.TrimRight(strings.TrimSpace(s), ".!"))
		if sLow == "" {
			continue
		}
		for _, p := range channelInputNeededPatterns {
			if strings.HasSuffix(sLow, p) {
				return "input"
			}
		}
	}
	// Trailing "?" suggests asking — only on shortish messages where a
	// trailing question is likely the actual ask, not narration.
	if strings.HasSuffix(strings.TrimSpace(text), "?") && len(text) <= 200 {
		return "input"
	}
	low := strings.ToLower(text)
	for _, p := range channelBlockedPatterns {
		if strings.Contains(low, p) {
			return "blocked"
		}
	}
	return "" // generic activity
}

// splitSentencesForChannelClassifier breaks text on sentence-end
// punctuation (.!?) followed by whitespace or EOL. Conservative — empty
// segments are dropped by the caller.
func splitSentencesForChannelClassifier(text string) []string {
	out := []string{}
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '.' || c == '!' || c == '?' {
			next := byte(' ')
			if i+1 < len(text) {
				next = text[i+1]
			}
			if i+1 == len(text) || next == ' ' || next == '\n' || next == '\t' || next == '\r' {
				out = append(out, text[start:i])
				start = i + 1
			}
		}
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}

// MarkChannelActivity (BL264 / v6.11.18, content-aware in BL265 /
// v6.11.19) — operator-directed channel-based state detection. When a
// channel-bearing backend (claude-code MCP, opencode-acp ACP) emits a
// reply / notify / chat-message, the daemon treats that as
// authoritative evidence about session state.
//
// v6.11.18 used existence-only ("any channel event = Running"). Operator
// (BL265): "It didn't work for capturing session state, are you getting
// it from the actual message? Debug and get it working, this is one of
// the most important features, knowing when jobs are done or blocked
// and or input." v6.11.19 now parses the message content:
//
//   - completion phrase ("task complete" etc.) → StateComplete
//   - input-needed phrase ("should I proceed", trailing "?") → StateWaitingInput
//   - blocked phrase ("I'm stuck" etc.)            → keep current state, log it
//   - any other text                                → StateRunning (generic activity)
//
// Respects state locks:
//   - StateRateLimited: never override (operator-visible pause)
//   - StateComplete / StateFailed / StateKilled: terminal; only
//     completion signal can re-affirm Complete (no-op since already
//     Complete); other signals just touch UpdatedAt
func (m *Manager) MarkChannelActivity(fullID string) {
	m.MarkChannelActivityFromText(fullID, "")
}

// MarkTaskDelivered records the moment a task was delivered to a OneShot
// session via send_input, and marks a pending delivery claim as verified.
// processOutputLine suppresses DATAWATCH_COMPLETE: detection for 5 min after this timestamp so the TUI's re-render of the task
// text (which may contain the pattern as a verbatim instruction) does not
// produce a false-positive completion before the LLM has had time to respond.
func (m *Manager) MarkTaskDelivered(fullID string) {
	m.mu.Lock()
	m.taskDeliveredAt[fullID] = m.now()
	m.verifyTaskClaimLocked(fullID)
	m.mu.Unlock()
}

// TaskDelivered reports whether fullID's task has been claimed for typing or
// typed into the session, either recorded on the persisted session
// (TaskDeliveredAt) or, for sessions created before that field existed, in
// this process's taskDeliveredAt map. It is not proof of arrival: see
// TaskDeliveryUnverified.
func (m *Manager) TaskDelivered(fullID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, ok := m.store.Get(fullID); ok && sess.TaskDeliveredAt != nil {
		return true
	}
	_, ok := m.taskDeliveredAt[fullID]
	return ok
}

// ClaimTaskDelivery atomically claims fullID's task delivery and
// reports whether this caller won the claim. Only the winner may type the
// task; every later caller (e.g. the channel bridge's ready heartbeat, also
// after a daemon restart since the mark is persisted) gets false. A caller
// whose send then fails must call ReleaseTaskDelivery.
func (m *Manager) ClaimTaskDelivery(fullID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	_, inMem := m.taskDeliveredAt[fullID]
	now := m.now()
	// The store's writer and readers copy the record under the store lock,
	// and a launch failure ends a session under it too.
	claimed := false
	m.store.writeFields(func() {
		if inMem || sess.TaskDeliveredAt != nil || (sess.LaunchFailure != "" && sess.State.IsTerminal()) {
			return
		}
		claimed = true
		sess.TaskDeliveredAt = &now
		sess.TaskDeliveryUnverified = true
		sess.TaskVerifiedAt = nil
	})
	if !claimed {
		return false
	}
	// Arm the task-echo suppression from the moment the claim is won, so the
	// echo of the task while it is being typed cannot read as a completion.
	m.taskDeliveredAt[fullID] = now
	_ = m.store.Save(sess)
	// A killed daemon must not forget a claim: it would read the task as never typed.
	if err := m.store.FlushIfDirty(); err != nil {
		fmt.Printf("[warn] task delivery claim for %s: write the session record: %v\n", fullID, err)
	}
	return true
}

// isCompletionPlaceholder reports whether l is the instruction placeholder
// ("DATAWATCH_COMPLETE: <one-sentence summary ...>" or "<one-line plain-text
// summary ...>") rather than a real model completion: it contains the marker
// followed by an angle-bracket placeholder mentioning "summary".
func isCompletionPlaceholder(l string) bool {
	if i := strings.Index(l, "DATAWATCH_COMPLETE"); i >= 0 {
		rest := l[i:]
		if j := strings.Index(rest, ":"); j >= 0 && strings.HasPrefix(strings.TrimSpace(rest[j+1:]), "<") {
			// "DATAWATCH_COMPLETE: <one-line plain-text ..." — also covers a
			// placeholder wrapped before the word "summary".
			return true
		}
		k := strings.Index(l, "<")
		return k >= 0 && strings.Contains(l[k:], "summary")
	}
	// Wrapped continuation of the placeholder ("summary of what was done>").
	t := strings.TrimSpace(l)
	return strings.HasSuffix(t, ">") && !strings.Contains(t, "<") && strings.Contains(t, "summary")
}

// BL468 — parsePiFailureExit parses the exit code <N> from a pi failure line
// of the shape "DATAWATCH_PI_FAILED: pi exited with status <N>", where <N> is
// a decimal integer and an optional trailing " (model <m>)" suffix (the
// one-shot path's wording) is allowed. Anything else — including the other
// DATAWATCH_PI_FAILED lines the pi wrapper prints for non-status failures —
// yields ok=false.
func parsePiFailureExit(line string) (int, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, piFailureMarker) {
		return 0, false
	}
	rest := strings.TrimSpace(line[len(piFailureMarker):])
	const statusPrefix = "pi exited with status "
	if !strings.HasPrefix(rest, statusPrefix) {
		return 0, false
	}
	rest = strings.TrimPrefix(rest, statusPrefix)
	n, digits := 0, 0
	for _, r := range rest {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	// Everything after the integer must be the optional "(model ...)" suffix.
	tail := strings.TrimSpace(rest[digits:]) // digits here are ASCII, so rune count = byte offset
	if tail != "" && !strings.HasPrefix(tail, "(model ") {
		return 0, false
	}
	return n, true
}

// BL468 — isRealFailureLine reports whether l is a genuine pi failure line
// from the pi launch wrapper. Mirrors isRealCompletionLine's guards: the
// line must carry a real exit code (parsePiFailureExit), the tail after the
// marker must be non-empty, not an angle-bracket instruction placeholder,
// and not the wrapped tail of the typed launch command (isShellSourceTail —
// a line ending in a quote with an odd count of that quote, i.e. the echo of
// a command that merely quoted the marker text rather than the wrapper's
// own output). Scans additionally apply the box-border guard and echoGate
// (lines at or before the echoed task text never count), same as the
// completion scans.
func isRealFailureLine(l string) bool {
	if _, ok := parsePiFailureExit(l); !ok {
		return false
	}
	tail := strings.TrimSpace(l[len(piFailureMarker):])
	return tail != "" && !strings.HasPrefix(tail, "<") && !isShellSourceTail(tail)
}

// ReleaseTaskDelivery undoes a ClaimTaskDelivery whose send failed, so a
// later ready may try again.
func (m *Manager) ReleaseTaskDelivery(fullID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.taskDeliveredAt, fullID)
	sess, ok := m.store.Get(fullID)
	if !ok {
		return
	}
	released := false
	m.store.writeFields(func() {
		if released = sess.TaskDeliveredAt != nil; released {
			sess.TaskDeliveredAt = nil
			sess.TaskDeliveryUnverified = false
			sess.TaskVerifiedAt = nil
		}
	})
	if released {
		_ = m.store.Save(sess)
	}
}

// MarkInputSent records when the send_input call that delivered the task
// actually completed (all keys sent + Enter pressed). Used to suppress the
// brief needs-input flash that opencode shows between "Enter pressed" and
// "LLM starts streaming". Should be called after SendInput returns.
func (m *Manager) MarkInputSent(fullID string) {
	m.mu.Lock()
	m.inputSentAt[fullID] = time.Now()
	m.mu.Unlock()
}

// runSubprocess executes sess.Task as a child process via bash -c,
// streaming stdout+stderr to the session log file. Transitions to
// StateComplete on exit 0, StateFailed on non-zero exit or error.
// subprocessEnv (GH#204 Phase 1) builds the child environment for a
// subprocess session: the daemon's own environment plus the session's
// identity (DATAWATCH_SESSION_ID) and base URL (DATAWATCH_BASE_URL), and —
// when a token minter is wired (SetSessionTokenMinter) — a freshly minted
// scoped credential (DATAWATCH_RESULT_TOKEN) carrying ONLY
// federation.CapSessionsResultWrite, issued for exactly this session. A
// nil/absent minter means no token variable at all (an unset minter can't
// mint anything, so there is no capability regression path).
func (m *Manager) subprocessEnv(sess *Session) []string {
	env := os.Environ()
	if sess != nil && sess.FullID != "" {
		env = append(env, "DATAWATCH_SESSION_ID="+sess.FullID)
	}
	if baseURL := m.subprocessBaseURL; baseURL != "" {
		env = append(env, "DATAWATCH_BASE_URL="+baseURL)
	}
	if minter := m.resultTokenMinter; minter != nil && sess != nil && sess.FullID != "" {
		if tok, err := minter.Mint(sess.FullID, []string{federation.CapSessionsResultWrite}); err == nil && tok != "" {
			env = append(env, "DATAWATCH_RESULT_TOKEN="+tok)
		}
	}
	return env
}

func (m *Manager) runSubprocess(sess *Session) {
	// The caller registered the runner before starting this goroutine; it is
	// held for exactly as long as this function runs.
	defer m.ReleaseRunner(sess.FullID)
	f, err := os.OpenFile(sess.LogFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		m.subprocessFinish(sess, fmt.Errorf("open log: %w", err))
		return
	}
	defer func() { _ = f.Close() }()

	_, _ = fmt.Fprintf(f, "[subprocess] task: %s\n[subprocess] dir: %s\n", sess.Task, sess.ProjectDir)

	cmd := subprocessCommand(sess)
	// GH#204 Phase 1 — identity + scope the job's result-posting credential.
	cmd.Env = append(m.subprocessEnv(sess), m.takeSubprocessEnv(sess.FullID)...)
	cmd.Stdout = f
	cmd.Stderr = f

	// Record the wrapper pid so a daemon restart can find the task (BL462 F4).
	runErr := cmd.Start()
	if runErr == nil {
		_ = os.WriteFile(subprocessFile(sess, subprocessPIDFile), []byte(strconv.Itoa(cmd.Process.Pid)), 0644)
		runErr = cmd.Wait()
		_ = os.Remove(subprocessFile(sess, subprocessPIDFile))
	}
	if runErr != nil {
		_, _ = fmt.Fprintf(f, "\n[subprocess] failed: %v\n", runErr)
	} else {
		_, _ = fmt.Fprintf(f, "\n[subprocess] completed (exit 0)\n")
	}
	m.subprocessFinish(sess, runErr)
}

// subprocessFinish transitions a subprocess session to StateComplete or StateFailed.
//
// This runs from the re-attach watcher goroutine, which fires independently
// of whichever code is currently reading the session (pollers, REST
// handlers, the test harness). Store.Get returns the shared *Session, so we
// must never mutate the object it hands back — that is an unsynchronized
// read/write race on the session's fields. Copy it first: the watcher
// writes only its copy, and Store.Save swaps the map entry for that copy,
// so concurrent readers consistently see the old (unmutated) or the new
// (fully updated) snapshot, never a torn one.
func (m *Manager) subprocessFinish(sess *Session, runErr error) {
	current, ok := m.store.Get(sess.FullID)
	if !ok {
		return
	}
	snap := *current
	oldState := snap.State
	// A person's kill stands; its process exits afterwards.
	if oldState.IsTerminal() {
		return
	}
	if runErr != nil {
		snap.State = StateFailed
	} else {
		// Run the deterministic completion-commit BEFORE the state is saved
		// as Complete — same as every other real completion path; a poller
		// must never observe Complete while the worker's changes are still
		// uncommitted.
		snap.proof = runproof.FromExit(runErr)
		m.commitOnCompletion(&snap, NewProjectGit(snap.ProjectDir))
		snap.State = StateComplete
	}
	snap.UpdatedAt = time.Now()
	// Counted from before the record reads finished, so WaitBackground covers the writes that
	// follow. Never count the task's run: a stop must not wait for it.
	m.bg.Add(1)
	defer m.bg.Done()
	_ = m.store.Save(&snap)
	m.releaseCommitGuard(snap.FullID, snap.ProjectDir)
	if m.onStateChange != nil {
		m.onStateChange(&snap, oldState)
	}
	m.emitSessionEnd(&snap)
	m.triggerSummarize(snap.FullID, 200)
}

// MarkChannelActivityFromText (post-BL266 / v6.11.24) — DEMOTED to
// advisory. The structural state engine (MarkChannelEvent / MarkACPEvent
// + StartChannelStateWatcher) is now the source of truth for state
// transitions. Text patterns no longer flip state on their own — they
// could only ever guess, and the guess kept being wrong (v6.11.18
// existence-only too eager; v6.11.19 substring too loose; v6.11.20
// whole-message-suffix too strict; v6.11.23 sentence-suffix still missed
// real claude wraps, see operator BL266 prompt 2026-05-05).
//
// What this still does:
//   - bumps LastChannelEventAt + UpdatedAt (so the gap watcher and the
//     PWA "stale comms" indicator both see the activity);
//   - if NLP detects a "complete" pattern AND state is Running/WaitingInput,
//     it's promoted to a structural EventComplete (covers claude-code MCP
//     replies that only mention completion in text, not in a marker line).
//
// Everything else — input-needed phrases, blocked phrases, generic activity
// → Running revival — is now handled by structural events from
// MarkChannelEvent / MarkACPEvent paths or by the gap watcher.
func (m *Manager) MarkChannelActivityFromText(fullID, text string) {
	if m == nil || m.store == nil {
		return
	}
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return
		}
	}
	// Always treat any channel text as activity (bump timestamp + revive
	// from WaitingInput → Running). Structural; same path as ACP busy.
	m.MarkChannelEvent(sess.FullID, EventRunning)

	// NLP advisory (v6.11.25, post-BL266): only the input-needed signal
	// still promotes through the structural engine. The completion
	// promotion was REMOVED — multi-sentence claude wraps like "Done.
	// Let me know if you want anything else." were promoting to
	// EventComplete via the per-sentence suffix matcher; Complete is
	// sticky and the PWA's pane_capture skip gate then dropped every
	// frame for 10 s, leaving the loading splash stuck. Complete should
	// only fire on REAL signals (ACP session.completed/message.completed,
	// MCP DATAWATCH_COMPLETE marker, operator-issued kill). The 15 s gap
	// watcher will still surface idleness as WaitingInput.
	if detectChannelStateSignal(text) == "input" {
		m.MarkChannelEvent(sess.FullID, EventIdle)
		m.debugf("MarkChannelActivityFromText: %s NLP-advisory input-needed → EventIdle", sess.FullID)
	}
}

// CapturePaneANSI captures the current visible content of a tmux pane with ANSI
// escape sequences preserved. Used after resize_term to give xterm.js a fresh
// snapshot at the correct column width (avoiding stale buffered output that was
// formatted for a different width).
func (m *Manager) CapturePaneANSI(fullID string) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session not found: %s", fullID)
		}
	}
	return m.tmux.CapturePaneANSI(sess.TmuxSession)
}

// CapturePaneScrollback returns the last `lines` lines of a session's tmux
// scrollback. Used by the autonomous watchdog to detect stall patterns (e.g.
// "SSE Timeout") in one-shot opencode sessions. Returns ("", nil) for
// sessions with no tmux pane (virtual/agent sessions).
func (m *Manager) CapturePaneScrollback(fullID string, lines int) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session not found: %s", fullID)
		}
	}
	if sess.TmuxSession == "" {
		return "", nil
	}
	return m.tmux.CapturePaneScrollback(sess.TmuxSession, lines)
}

// CapturePaneVisible returns the currently visible pane content of a
// session (ANSI codes stripped), resolved from fullID or short ID — the
// same tmux-layer capture the UI display uses. The autonomous start-confirm
// check captures with this to see the assistant's first response before any
// state transition is visible in the session store.
func (m *Manager) CapturePaneVisible(fullID string) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session not found: %s", fullID)
		}
	}
	if sess.TmuxSession == "" {
		return "", nil
	}
	return m.tmux.CapturePaneVisible(sess.TmuxSession)
}

func (m *Manager) PaneScreenState(fullID string) (alternateOn, inMode bool, err error) {
	name, err := m.paneTmuxName(fullID)
	if err != nil {
		return false, false, err
	}
	return m.tmux.PaneScreenState(name)
}

func (m *Manager) EnterCopyMode(fullID string) error {
	name, err := m.paneTmuxName(fullID)
	if err != nil {
		return err
	}
	return m.tmux.EnterCopyMode(name)
}

func (m *Manager) SendPaneKeys(fullID string, keys ...string) error {
	name, err := m.paneTmuxName(fullID)
	if err != nil {
		return err
	}
	return m.tmux.SendPaneKeys(name, keys...)
}

func (m *Manager) paneTmuxName(fullID string) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session not found: %s", fullID)
		}
	}
	if sess.TmuxSession == "" {
		return "", fmt.Errorf("session %s has no tmux pane", fullID)
	}
	return sess.TmuxSession, nil
}

// SendRawKeys sends literal bytes to the tmux session (for interactive terminal).
// Unlike SendInput, this does not append Enter and uses send-keys -l for literal mode.
func (m *Manager) SendRawKeys(fullID, data string) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return fmt.Errorf("session %s not found", fullID)
		}
	}
	m.NoteOutsideInput(sess.FullID, "keys were typed into it from the web terminal or an app")
	if err := m.refuseRawKeys(sess, data); err != nil {
		return err
	}
	// Track typed input for alert logging — accumulate chars until Enter.
	// Also record last-raw-input timestamp for WaitTypingIdle.
	m.mu.Lock()
	if m.rawInputBuf == nil {
		m.rawInputBuf = make(map[string]string)
	}
	m.lastRawInputAt[fullID] = time.Now()
	for _, ch := range data {
		if ch == '\r' || ch == '\n' {
			// Enter pressed — store accumulated input as LastInput
			buf := m.rawInputBuf[fullID]
			delete(m.rawInputBuf, fullID)
			sess.AwaitingInputAfterRelaunch = false
			if buf != "" {
				sess.LastInput = truncateStr(buf, 100)
			} else {
				sess.LastInput = "(enter)"
			}
			_ = m.store.Save(sess)
		} else if ch == '\x7f' || ch == '\b' {
			// Backspace — remove last char from buffer
			buf := m.rawInputBuf[fullID]
			if len(buf) > 0 {
				m.rawInputBuf[fullID] = buf[:len(buf)-1]
			}
		} else if ch >= ' ' {
			// Printable char — accumulate
			m.rawInputBuf[fullID] += string(ch)
		}
	}
	m.mu.Unlock()
	m.noteInputSent(sess.FullID)
	return m.tmux.SendKeysLiteral(sess.TmuxSession, data)
}

// SendInput types input into a session. A source that is not a person asking
// for that exact input (see IsAutomatedInputSource) is refused while the pane
// shows a permission, safety or confirmation prompt. Output-filter input is
// also held to the filter gate, marked as typed by the filter, and audited.
func (m *Manager) SendInput(fullID, input, source string) error {
	return m.sendInput(fullID, input, source, IsAutomatedInputSource(source), false)
}

// sendInput is SendInput and SendToolInput. guarded holds the input to the
// prompt rules; tool words a refusal for the AI session that called the tool.
func (m *Manager) sendInput(fullID, input, source string, guarded, tool bool) error {
	return m.sendInputRecorded(fullID, input, source, "", guarded, tool)
}

// sendInputRecorded is sendInput for input whose words datawatch must not
// keep: a non-empty record is all the tracker and the session record say of it.
// Only the keystroke path below honors record, so its one caller refuses every
// session that is reached another way (see request_typed.go).
func (m *Manager) sendInputRecorded(fullID, input, source, record string, guarded, tool bool) (err error) {
	id := fullID
	defer func() {
		if err == nil {
			m.liftRelaunchHold(id)
		}
	}()
	filterID, isFilter := filterSourceID(source)
	if isFilter {
		if err := m.checkFilterGate(filterID); err != nil {
			m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, FilterID: filterID, Length: len(input), Reason: err.Error()})
			return err
		}
		if strings.ContainsFunc(input, isControlRune) {
			return fmt.Errorf("%w: filter input may not carry control characters or line breaks", ErrFilterInputNotAllowed)
		}
		input = MarkFilterInput(filterID, input)
	}
	sess, ok := m.store.Get(fullID)
	if !ok {
		// Try short ID
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return fmt.Errorf("session %s not found", fullID)
		}
		fullID = sess.FullID
	}
	// sess is shared with the monitor goroutines, so read it through a
	// snapshot and write it through store.Mutate below.
	snap := m.store.Snapshot(sess)
	m.NoteOutsideInput(fullID, fmt.Sprintf("something else was sent to it first (source %q)", source))
	what := input
	if record != "" {
		what = record
	}
	if err := m.RefuseIfFinishing(fullID, source, what); err != nil {
		return err
	}
	// Allow sending to running sessions too — the user may need to send input
	// before the idle detector fires (or when the session accepted the input
	// without transitioning states).
	if snap.State != StateWaitingInput && snap.State != StateRunning && snap.State != StateRateLimited {
		return fmt.Errorf("session %s cannot accept input (state: %s)", fullID, snap.State)
	}

	m.debugf("SendInput session=%s tmux=%s length=%d backend=%s", fullID, snap.TmuxSession, len(input), snap.BackendFamily)

	// Chat-mode sessions have no terminal prompt to answer.
	if guarded && snap.OutputMode != "chat" {
		if err := m.automatedBlocked(snap.TmuxSession, source); err != nil {
			if tool {
				err = toolRefusalFor(err, errToolPromptWaiting, errToolScreenUnreadable)
			}
			m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, FilterID: filterID, Length: len(input), Reason: err.Error()})
			return err
		}
	}
	// delivered records filter input as soon as it has reached the session,
	// whichever route carried it.
	delivered := func() {
		if isFilter {
			m.emitInputAudit(InputAuditEvent{Action: InputAuditFilterTyped, SessionFullID: fullID, Source: source, FilterID: filterID, Text: input, Length: len(input)})
		}
	}
	// routedDelivered is the same for the API routes below, which also owe
	// the session timeline a line for filter input.
	routedDelivered := func() {
		if !isFilter {
			return
		}
		delivered()
		m.mu.Lock()
		tr := m.trackers[fullID]
		m.mu.Unlock()
		if tr != nil {
			if err := tr.RecordInputSent(input, source); err != nil {
				fmt.Printf("[warn] tracker.RecordInputSent: %v\n", err)
			}
		}
	}

	// For chat-mode sessions, intercept memory commands before sending to backend.
	// This works for any backend with output_mode=chat (Ollama, OpenWebUI, etc.)
	if snap.OutputMode == "chat" {
		sessionID := strings.TrimPrefix(snap.TmuxSession, "cs-")
		// Memory command interception
		chatRole := "user"
		if isFilter {
			chatRole = "system"
		}
		if m.chatMemoryFn != nil {
			if response, handled := m.chatMemoryFn(snap.TmuxSession, input); handled {
				if m.onChatMessage != nil {
					m.onChatMessage(sessionID, chatRole, input, false)
					m.onChatMessage(sessionID, "system", response, false)
				}
				return nil
			}
		}
		// Emit user input as a chat message so it appears in the chat UI
		// (for inputs from comm channels, API, CLI — not just web UI)
		if m.onChatMessage != nil {
			m.onChatMessage(sessionID, chatRole, input, false)
		}
	}

	// For opencode-acp sessions, route input via HTTP API if ACP session is active.
	if snap.BackendFamily == "opencode-acp" {
		if active, err := opencode.SendACP(snap.TmuxSession, input); active {
			// The pane runs the server, so a refused message is not typed
			// there instead.
			if err != nil {
				return fmt.Errorf("send input: %w", err)
			}
			m.debugf("SendInput routed via opencode ACP HTTP")
			routedDelivered()
			return nil
		}
		m.debugf("SendInput ACP not active, falling back to tmux send-keys")
	}
	// For openwebui sessions, route through Go HTTP conversation manager.
	if snap.BackendFamily == "openwebui" {
		if openwebui.SendMessageOWUI(snap.TmuxSession, input) {
			m.debugf("SendInput routed via openwebui Go conversation manager")
			routedDelivered()
			return nil
		}
		m.debugf("SendInput openwebui conversation not active, falling back to tmux send-keys")
	}
	// For ollama chat-mode sessions, route through Go API conversation manager.
	if snap.BackendFamily == "ollama" {
		if ollama.SendMessageOllama(snap.TmuxSession, input) {
			m.debugf("SendInput routed via ollama Go conversation manager")
			routedDelivered()
			return nil
		}
		m.debugf("SendInput ollama conversation not active, falling back to tmux send-keys")
	}
	// B30 / v8.12.9: apply scheduleSettleMs to ALL sources (not just "schedule").
	// Claude Code's Ink TUI can swallow Enter if it arrives before the prompt
	// component is fully settled — this affects MCP, CLI, and API sends equally.
	// scheduleSettleMs defaults to 200ms and is configurable via
	// session.schedule_settle_ms. Falls back to defaultSendSettle (120ms) if
	// not configured (scheduleSettleMs == 0).
	// Last look before the keys go: a task or queued input never goes to the
	// shell of an agent that has left.
	if heldToTypingGuard(source) && snap.OutputMode != "chat" {
		if err := m.refuseTypingWithoutAgent(&snap); err != nil {
			m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, FilterID: filterID, Length: len(input), Reason: err.Error()})
			return err
		}
	}
	// No source may type a chat backend's message into a shell.
	if err := m.refuseChatTextIntoShell(&snap); err != nil {
		m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, FilterID: filterID, Length: len(input), Reason: err.Error()})
		if snap.OutputMode == "chat" && m.onChatMessage != nil {
			m.onChatMessage(strings.TrimPrefix(snap.TmuxSession, "cs-"), "system", err.Error(), false)
		}
		return err
	}
	// Nothing is typed over text that has not been sent (unsent_input.go).
	// The lock covers the look and the keys only: what follows them can send
	// into this session again.
	needsFree := needsFreeBox(source, guarded, &snap)
	unlock := func() {}
	if needsFree {
		unlock = sync.OnceFunc(m.lockTyping(fullID))
		defer unlock()
		if err := m.inputBoxCheck(&snap); err != nil {
			m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, FilterID: filterID, Length: len(input), Reason: err.Error()})
			return err
		}
	}
	if source != StartupAcceptSource {
		m.noteInputSent(fullID) // before the keys: a failed send may have typed
	}
	var sendErr error
	besideText := false
	submitter, canGuard := m.tmux.(guardedSubmitter)
	switch {
	case guarded && canGuard:
		// Re-checked between the typed text and the Enter.
		veto := paneShowsApprovalMenu
		if needsFree {
			veto = func(pane string) bool {
				if paneShowsApprovalMenu(pane) {
					return true
				}
				besideText = textBesideOurs(snap.BackendFamily, pane, input)
				return besideText
			}
		}
		sendErr = submitter.SendKeysGuarded(snap.TmuxSession, input,
			time.Duration(m.scheduleSettleMs)*time.Millisecond, veto)
		if sendErr != nil && besideText {
			sendErr = ErrTypedBesideText
		}
	case m.scheduleSettleMs > 0:
		sendErr = m.tmux.SendKeysWithSettle(snap.TmuxSession, input,
			time.Duration(m.scheduleSettleMs)*time.Millisecond)
	default:
		sendErr = m.tmux.SendKeys(snap.TmuxSession, input)
	}
	unlock()
	if sendErr != nil {
		if tool && errors.Is(sendErr, ErrPromptOnScreen) {
			err := toolRefusalFor(sendErr, errToolPromptAppeared, errToolRereadFailed)
			m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, Length: len(input), Reason: err.Error()})
			return err
		}
		return fmt.Errorf("send input: %w", sendErr)
	}
	m.debugf("SendInput OK")
	delivered()

	// Increment input counter
	m.store.Mutate(func() { sess.InputCount++ })

	// Record input in tracker
	m.mu.Lock()
	tracker := m.trackers[fullID]
	m.mu.Unlock()
	if tracker != nil {
		var err error
		if record != "" {
			err = tracker.RecordRequestTyped(record)
		} else {
			err = tracker.RecordInputSent(input, source)
		}
		if err != nil {
			fmt.Printf("[warn] tracker.RecordInputSent: %v\n", err)
		}
	}

	// Transition back to running if we were waiting for input or rate limited
	var oldState State
	m.store.Mutate(func() {
		oldState = sess.State
		if oldState == StateWaitingInput || oldState == StateRateLimited {
			sess.State = StateRunning
			sess.PendingInput = ""
			sess.RateLimitResetAt = nil
		}
		sess.LastInput = truncateStr(input, 100) // for alert logging
		if record != "" {
			sess.LastInput = record
		}
		sess.UpdatedAt = time.Now()
		// BL266 / v6.11.24 — operator input counts as activity for the
		// channel-state watcher; without this the gap watcher would
		// flip Running → WaitingInput 15 s later if the LLM hasn't
		// produced any pane changes yet.
		sess.LastChannelEventAt = sess.UpdatedAt
	})
	if err := m.store.Save(sess); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	if oldState == StateWaitingInput || oldState == StateRateLimited {
		if m.onStateChange != nil {
			m.onStateChange(sess, oldState)
		}
	} else {
		// Operator-reported 2026-10-06 — sess.State is already StateRunning
		// here (the guard above only admits WaitingInput/Running/RateLimited,
		// and the branch above already handled the other two): a follow-up
		// message sent mid-turn. No state transition, so onStateChange never
		// fires and the sessions LIST never learns this happened — only a
		// client with this session's pane actively subscribed sees it, via
		// the unrelated screen-capture poll. Record the activity and notify
		// through the separate onActivity hook so every connected client's
		// list view reflects it too, not just the one open pane.
		if m.onActivity != nil {
			m.onActivity(sess)
		}
	}
	return nil
}

// GetChildren returns all sessions whose ParentID equals parentFullID.
// Order is by CreatedAt ascending (oldest first). BL347.
func (m *Manager) GetChildren(parentFullID string) []*Session {
	var out []*Session
	for _, s := range m.store.List() {
		if s.ParentID == parentFullID {
			out = append(out, s)
		}
	}
	// Sort oldest first.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CreatedAt.Before(out[j-1].CreatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Restart relaunches a completed/failed/killed session in-place, reusing the
// same session ID and tmux session name. If the backend supports resuming, the
// Claude conversation is resumed via --resume; otherwise a fresh launch is done.
func (m *Manager) Restart(ctx context.Context, fullID string) (*Session, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return nil, fmt.Errorf("session %s not found", fullID)
		}
	}

	// Only allow restart of terminal-state sessions. StateStalled is
	// deliberately rejected here: it is non-terminal and resumable — activity
	// returning to the session moves it back to StateRunning, and it reaches
	// a terminal state before Restart is ever offered for it.
	switch sess.State {
	case StateComplete, StateFailed, StateKilled:
		// OK to restart
	default:
		// No relaunch is going to happen — drop any pending override flag so
		// it can't leak into a later legitimate no-override restart.
		m.mu.Lock()
		if m.restartTaskOverride != nil {
			delete(m.restartTaskOverride, sess.FullID)
		}
		m.mu.Unlock()
		return nil, fmt.Errorf("cannot restart session in state %q (must be complete, failed, or killed)", sess.State)
	}

	// A refused relaunch changes nothing: asked before the leftover pane is
	// closed or the record is touched.
	relaunchErr := checkTypedDir(sess.ProjectDir)
	if relaunchErr == nil {
		relaunchErr = m.checkLaunch(sess)
	}
	if err := relaunchErr; err != nil {
		m.mu.Lock()
		delete(m.restartTaskOverride, sess.FullID)
		m.mu.Unlock()
		return nil, err
	}

	// Cancel any existing monitor
	m.mu.Lock()
	if cancel, ok := m.monitors[sess.FullID]; ok {
		cancel()
		delete(m.monitors, sess.FullID)
	}
	if fifo, ok := m.encFIFOs[sess.FullID]; ok {
		_ = fifo.Close()
		delete(m.encFIFOs, sess.FullID)
	}
	if sp, ok := m.streamPipes[sess.FullID]; ok {
		sp.Close()
		delete(m.streamPipes, sess.FullID)
	}
	m.mu.Unlock()

	// Kill any leftover tmux session
	m.killPane(sess.FullID, sess.TmuxSession, "restart: clearing leftover pane before relaunch")
	oneTimeHold := m.resetOneTimeShell(sess.FullID)

	// Resolve backend
	backendName := sess.BackendFamily
	defaultName, launchFn, backendObj := m.defaultBackend()
	if backendName == "" {
		backendName = defaultName
	}
	if backendName != "" {
		if b, err := llm.Get(backendName); err == nil {
			b2 := b
			launchFn = func(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
				return b2.Launch(ctx, task, tmuxSession, projectDir, logFile)
			}
			backendObj = b2
		}
	}

	// Reset session state
	m.resetLaunchEvidence(sess)
	armRunResult(sess, backendObj)
	ctx = llm.WithRunToken(ctx, sess.RunToken)
	oldState := sess.State
	sess.State = StateRunning
	sess.UpdatedAt = time.Now()
	clearEndStamp(sess)
	sess.PendingInput = ""
	sess.LastPrompt = ""
	sess.PromptContext = ""
	sess.RateLimitResetAt = nil
	// A relaunched process starts with an empty input box, so its (possibly
	// overridden) task must be deliverable again by the next channel ready.
	sess.TaskDeliveredAt = nil
	sess.TaskDeliveryUnverified = false
	sess.TaskVerifiedAt = nil
	// The resumed conversation redraws its old completion marker.
	sess.AwaitingInputAfterRelaunch = true
	// What the log holds now was written by earlier launches.
	sess.LaunchLogStart = 0
	if data, encrypted := m.encryptedLog(sess.LogFile); encrypted {
		sess.LaunchLogStart = int64(len(data))
	} else if st, err := os.Stat(sess.LogFile); err == nil {
		sess.LaunchLogStart = st.Size()
	}
	m.mu.Lock()
	delete(m.taskDeliveredAt, sess.FullID)
	m.mu.Unlock()

	// Create tmux session
	cols, rows := sess.ConsoleCols, sess.ConsoleRows
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
		if m.cfg != nil {
			cols, rows = m.cfg.GetConsoleSize(backendName)
		}
	}
	if err := m.startWorkerPane(sess, cols, rows, resources.Override{}); err != nil {
		return nil, fmt.Errorf("create tmux session: %w", err)
	}
	switch backendName {
	case "opencode", "opencode-acp":
		_ = m.tmux.DisableAlternateScreen(sess.TmuxSession)
	}
	m.armCommitGuard(sess, sess.TmuxSession)

	// Pipe output
	logFile := sess.LogFile
	if m.encKey != nil {
		encLogPath := logFile + ".enc"
		fifo, err := secfile.NewEncryptingFIFO(logFile+".pipe", encLogPath, m.encKey)
		if err != nil {
			m.abortLaunch(sess, sess.TmuxSession, "restart aborted: encrypted output FIFO setup failed")
			return nil, fmt.Errorf("create encrypting FIFO: %w", err)
		}
		if err := m.tmux.PipeOutput(sess.TmuxSession, fifo.FIFOPath()); err != nil {
			_ = fifo.Close()
			m.abortLaunch(sess, sess.TmuxSession, "restart aborted: encrypted output pipe failed")
			return nil, fmt.Errorf("pipe tmux output (encrypted): %w", err)
		}
		m.mu.Lock()
		if m.encFIFOs == nil {
			m.encFIFOs = make(map[string]*secfile.EncryptingFIFO)
		}
		m.encFIFOs[sess.FullID] = fifo
		m.mu.Unlock()
	} else {
		if err := m.tmux.PipeOutput(sess.TmuxSession, logFile); err != nil {
			m.abortLaunch(sess, sess.TmuxSession, "restart aborted: output pipe failed")
			return nil, fmt.Errorf("pipe tmux output: %w", err)
		}
	}

	// A restart has a new pane: it needs the session's environment again.
	m.setProfileEnv(sess, m.restartProfileEnv(sess))
	m.setSessionIdentityEnv(sess)
	m.armFinishSignal(sess)

	// Pre-launch hook
	if m.onPreLaunch != nil {
		m.onPreLaunch(sess)
	}

	// The backend is a singleton: hold the launch lock from the first
	// per-session setting until the launch has read them.
	unlockBackend := lockSharedBackend(backendObj)
	defer unlockBackend()

	// PRD workers must not read ancestor CLAUDE.md files (other sessions'
	// Session:/Task: lines). Set on every launch: the backend is a singleton.
	if ex, ok := backendObj.(interface{ SetExcludeAncestorClaudeMd(bool) }); ok {
		ex.SetExcludeAncestorClaudeMd(sess.PRDID != "")
	}
	// A restart runs at the session's own level, set (or cleared) on every
	// restart so an earlier launch's level never carries over.
	setLaunchEffort(backendObj, restartEffort(sess))
	// Set session name on the backend (for --name flag) if it supports it
	if nb, ok := backendObj.(llm.Nameable); ok && sess.Name != "" {
		nb.SetSessionName(sess.Name)
	}

	// As on start: nothing an earlier launch left carries into a restart.
	if used := m.resetLaunchModel(backendObj, backendName, sess.Model); used != "" {
		sess.Model = used
	}
	setLaunchPermissionMode(backendObj, sess.PermissionMode)

	// Pi family: a restart reuses the node the session was started on.
	if nh, ok := backendObj.(interface{ SetNodeHost(string) }); ok {
		nh.SetNodeHost(sess.NodeAddress)
	}
	// pi: the delivery extension of this launch, if the hook wired one.
	setLaunchDeliveryExtension(backendObj, sess)

	// BL363 T2+T3 — re-inject goose config on restart (same as initial launch path).
	switch backendName {
	case "goose", "goose-prompt":
		if p := m.cfg.Goose.Provider; p != "" {
			if sp, ok := backendObj.(interface{ SetProvider(string) }); ok {
				sp.SetProvider(p)
			}
		}
		if mo := m.cfg.Goose.Model; mo != "" {
			if sm, ok := backendObj.(interface{ SetModel(string) }); ok {
				sm.SetModel(mo)
			}
		}
		if k := m.cfg.Goose.APIKeyRef; k != "" {
			if sk, ok := backendObj.(interface{ SetAPIKey(string) }); ok {
				sk.SetAPIKey(k)
			}
		}
		if m.cfg.Goose.ChannelEnabled {
			if sc, ok := backendObj.(interface{ SetChannelEnabled(bool) }); ok {
				sc.SetChannelEnabled(true)
			}
			if sid, ok := backendObj.(interface{ SetSessionFullID(string) }); ok {
				sid.SetSessionFullID(sess.FullID)
			}
		}
		// BL372 — inject web search MCP server when enabled.
		if m.cfg.WebSearch.Enabled && m.cfg.WebSearch.URL != "" {
			if sw, ok := backendObj.(interface{ SetWebSearchEnabled(bool) }); ok {
				sw.SetWebSearchEnabled(true)
			}
			if su, ok := backendObj.(interface{ SetWebSearchURL(string) }); ok {
				su.SetWebSearchURL(m.cfg.WebSearch.URL)
			}
			if se, ok := backendObj.(interface{ SetWebSearchEngine(string) }); ok {
				se.SetWebSearchEngine(m.cfg.WebSearch.Engine)
			}
		}
	}

	// Re-inject the session's own model on restart. The explicit-model
	// backstop guarantees a claude-code record carries the model its launch
	// used, so the relaunch keeps passing exactly that --model value. A record
	// with none keeps only what resetLaunchModel left.
	if sess.Model != "" && sess.Model != ModelUnknown {
		if sm, ok := backendObj.(interface{ SetModel(string) }); ok {
			sm.SetModel(sess.Model)
		}
	}

	// Launch with resume support — pass the datawatch session ID as resumeID.
	// Backends that support full resumption (e.g. claude-code) can derive their
	// own session ID from this; backends that don't (e.g. opencode TUI) ignore it.
	resumeID := sess.FullID
	// Choose the task text for LaunchResume (under mu): if this restart carried
	// an explicit task override, sess.Task (the override) is delivered as-is.
	// Otherwise, for backends implementing llm.ResumeKeepsTask, pass an empty
	// string: the resumed conversation already holds the original task, so
	// re-typing a long task into the TUI is both wasteful and can be rejected
	// by tmux's send-keys length limit. Backends that do NOT implement the
	// interface keep the current behavior of receiving sess.Task unchanged.
	m.mu.Lock()
	hadTaskOverride := m.restartTaskOverride != nil && m.restartTaskOverride[sess.FullID]
	if hadTaskOverride {
		delete(m.restartTaskOverride, sess.FullID)
	}
	m.mu.Unlock()
	resumeLaunchTask := sess.Task
	if !hadTaskOverride {
		if rk, ok := backendObj.(llm.ResumeKeepsTask); ok && rk.ResumeKeepsTask() {
			resumeLaunchTask = ""
		}
	}
	m.loadPaneEnv(sess) // the pane shell is already running; before the scrub
	m.scrubPaneTmuxEnv(sess)
	var launchErr error
	// A session profile (e.g. a lean one whose MCP selection is datawatch)
	// must survive restarts: resume with the profile re-applied, not with
	// the plain profile-less LaunchResume.
	var profileResume ResumeLaunchFunc
	if m.profileResumeFn != nil {
		profileResume = m.profileResumeFn(sess)
	}
	if profileResume != nil {
		m.debugf("restarting %q with profile resume=%q", backendName, resumeID)
		launchErr = profileResume(ctx, resumeLaunchTask, sess.TmuxSession, sess.ProjectDir, logFile, resumeID)
	} else if rb, ok := backendObj.(llm.Resumable); ok {
		m.debugf("restarting %q with resume=%q", backendName, resumeID)
		launchErr = rb.LaunchResume(ctx, resumeLaunchTask, sess.TmuxSession, sess.ProjectDir, logFile, resumeID)
	} else if launchFn != nil {
		m.debugf("restarting %q (no resume support)", backendName)
		launchErr = launchFn(ctx, sess.Task, sess.TmuxSession, sess.ProjectDir, logFile)
	}
	if launchErr != nil {
		m.abortLaunch(sess, sess.TmuxSession, "restart aborted: relaunch LLM backend failed")
		return nil, fmt.Errorf("relaunch LLM backend: %w", launchErr)
	}
	unlockBackend()

	// Save updated session
	if err := m.store.Save(sess); err != nil {
		m.abortLaunch(sess, sess.TmuxSession, "restart aborted: session save failed")
		return nil, fmt.Errorf("save session: %w", err)
	}
	m.saveSessionFolder(m.getTracker(sess.FullID))

	// Restart monitoring
	projGit := NewProjectGit(sess.ProjectDir)
	monCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.monitors[sess.FullID] = cancel
	// Record restart time so processOutputLine can ignore DATAWATCH_COMPLETE:
	// replayed from prior conversation history during the TUI re-render window.
	m.restartedAt[sess.FullID] = m.now()
	m.mu.Unlock()
	m.goBG(func() { m.monitorOutput(monCtx, sess, projGit) })
	if sess.OneShot && sess.TmuxSession != "" {
		m.goBG(func() {
			select {
			case <-time.After(2 * time.Second):
			case <-monCtx.Done():
				return
			}
			m.StartScreenCapture(monCtx, sess.FullID, 500)
		})
	}

	if m.onStateChange != nil {
		m.onStateChange(sess, oldState)
	}
	m.notifySessionStart(sess)
	// Re-derive the relaunched session's placement (system) tags from its
	// record, the same as Start. Only reached on a successful relaunch: every
	// error return above leaves the hook uncalled. RestartSession delegates
	// here, so it is covered too.
	m.runPlacementStartHook(sess)
	if oneTimeHold != "" {
		m.holdOneTimeShell(sess.FullID, oneTimeHold)
	}

	return sess, nil
}

// RestartSession relaunches a session from ANY state (BL359).
// If the session is still alive (running/waiting_input/rate_limited) it is
// killed first. An optional task override replaces sess.Task; pass "" to
// keep the existing task. The session ID and name are preserved.
func (m *Manager) RestartSession(ctx context.Context, fullID string, task string) (*Session, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return nil, fmt.Errorf("session %s not found", fullID)
		}
	}

	// Asked here too: a refused relaunch must not stop a live session.
	if err := m.checkLaunch(sess); err != nil {
		return nil, err
	}

	// Kill the session if it is still alive.
	// StateStalled is included: a stalled print session's pane may still be
	// alive (silent beyond the window), and a restart requires it to be
	// torn down just like any other non-terminal live state.
	switch sess.State {
	case StateRunning, StateWaitingInput, StateRateLimited, StateStalled:
		// Cancel the monitor goroutine and clean up resources before Kill so
		// Kill's tmux call is the only thing that tears it down.
		m.mu.Lock()
		if cancel, ok2 := m.monitors[sess.FullID]; ok2 {
			cancel()
			delete(m.monitors, sess.FullID)
		}
		if fifo, ok2 := m.encFIFOs[sess.FullID]; ok2 {
			_ = fifo.Close()
			delete(m.encFIFOs, sess.FullID)
		}
		if sp, ok2 := m.streamPipes[sess.FullID]; ok2 {
			sp.Close()
			delete(m.streamPipes, sess.FullID)
		}
		m.mu.Unlock()
		if strings.TrimSpace(sess.TmuxSession) != "" {
			m.killPane(sess.FullID, sess.TmuxSession, "restart requested: stopping live pane before relaunch")
		}
	}

	// Override task if requested.
	if task != "" {
		sess.Task = task
		// Mark this fullID as restarted-with-override so Restart's relaunch
		// block delivers the override text even to ResumeKeepsTask backends
		// (which otherwise get an empty task on no-override resumption).
		m.mu.Lock()
		if m.restartTaskOverride == nil {
			m.restartTaskOverride = make(map[string]bool)
		}
		m.restartTaskOverride[sess.FullID] = true
		m.mu.Unlock()
	}

	// Delegate to the existing Restart logic (which handles terminal states).
	// Temporarily set state to a terminal state so Restart's guard passes, then
	// let Restart do the full relaunch sequence.
	from := sess.State
	why := EndReason{Caller: callerAt(0), Reason: "restart requested: state set to killed before relaunch"}
	m.markEnded(sess, StateKilled, why)
	if err := m.store.Save(sess); err != nil {
		return nil, fmt.Errorf("save before restart: %w", err)
	}
	m.recordEnd(sess, m.getTracker(sess.FullID), from, StateKilled, why)

	return m.Restart(ctx, sess.FullID)
}

// Delete removes a session from the store and optionally deletes its tracking data on disk.
// If the session is running or waiting, it is killed first.
func (m *Manager) Delete(fullID string, deleteData bool) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return fmt.Errorf("session %s not found", fullID)
		}
		fullID = sess.FullID
	}

	// Kill if still active
	if sess.State == StateRunning || sess.State == StateWaitingInput || sess.State == StateRateLimited {
		if err := m.EndSession(fullID, EndReason{Caller: callerAt(0), Reason: "session deleted while still active"}); err != nil {
			return fmt.Errorf("kill before delete: %w", err)
		}
	}

	// Remove all per-session in-memory references
	// BL292 (v5.6.0) — also drop promptOscillation / promptLastNotify
	// / promptFirstSeen + the lastResponseCache entry. These maps were
	// populated lazily on state transitions but never cleaned up on
	// session removal, so a long-lived daemon that ran thousands of
	// sessions accumulated thousands of dead entries.
	m.mu.Lock()
	delete(m.monitors, fullID)
	delete(m.mcpRetryCounts, fullID)
	delete(m.rawInputBuf, fullID)
	delete(m.promptFirstSeen, fullID)
	delete(m.promptLastNotify, fullID)
	delete(m.promptOscillation, fullID)
	delete(m.acpBusySeen, fullID)
	delete(m.inputSentAt, fullID)
	trackingDir := ""
	if t, ok := m.trackers[fullID]; ok {
		trackingDir = t.SessionDir()
		delete(m.trackers, fullID)
	}
	m.mu.Unlock()
	lastResponseCache.Delete(fullID)

	// Close the session's send queue so its drain goroutine exits.
	m.sendQueuesMu.Lock()
	if q, ok := m.sendQueues[fullID]; ok {
		close(q.ch)
		delete(m.sendQueues, fullID)
	}
	m.sendQueuesMu.Unlock()

	// Cancel any pending scheduled commands for this session
	if m.schedStore != nil {
		if n := m.schedStore.CancelBySession(fullID); n > 0 {
			fmt.Printf("[session] cancelled %d scheduled command(s) for deleted session %s\n", n, sess.ID)
		}
	}

	// Save unpushed commits before the record (and, for daemon-owned
	// checkouts, the ProjectDir clone itself) disappears. Bounded and
	// never fails the delete; a push failure still proceeds below and
	// the local commits are kept.
	m.pushUnpushedBeforeTeardown(sess)

	// Delete from store
	if err := m.store.Delete(fullID); err != nil {
		return fmt.Errorf("delete from store: %w", err)
	}

	// Drop the session's trace (best-effort): the deleter matches the exact
	// session id, so a session that only shares a name prefix keeps its
	// trace. A trace failure is logged and never fails the delete.
	if m.traceDeleter != nil {
		if err := m.traceDeleter.DeleteSession(fullID); err != nil {
			fmt.Printf("[warn] remove trace for deleted session %s: %v\n", fullID, err)
		}
	}

	// v5.26.26 — reap daemon-owned workspaces. When handleStartSession
	// cloned a project_profile repo, ProjectDir lives under
	// <data_dir>/workspaces/ and is owned by the daemon. The session
	// is the only consumer, so deletion is the right time to drop the
	// clone tree. Operator-supplied project_dirs are never reaped
	// (EphemeralWorkspace is false by default). Always runs, even when
	// deleteData=false — the workspace is ephemeral by definition.
	if sess.EphemeralWorkspace && sess.ProjectDir != "" {
		expectedRoot := filepath.Join(m.dataDir, "workspaces")
		if rel, relErr := filepath.Rel(expectedRoot, sess.ProjectDir); relErr == nil &&
			!strings.HasPrefix(rel, "..") && rel != "." {
			if err := os.RemoveAll(sess.ProjectDir); err != nil {
				fmt.Printf("[warn] reap ephemeral workspace %s: %v\n", sess.ProjectDir, err)
			} else {
				fmt.Printf("[session] reaped ephemeral workspace %s\n", sess.ProjectDir)
			}
		} else {
			fmt.Printf("[warn] refusing to reap ProjectDir %s — not under %s\n", sess.ProjectDir, expectedRoot)
		}
	}

	// Optionally delete tracking directory
	if deleteData {
		// Prefer in-memory tracker path; fall back to session's persisted TrackingDir
		dir := trackingDir
		if dir == "" {
			dir = sess.TrackingDir
		}
		if dir != "" {
			if err := os.RemoveAll(dir); err != nil {
				fmt.Printf("[warn] delete session data %s: %v\n", dir, err)
			}
		}
	}
	return nil
}

// TailOutput returns the last n lines of a session's output log, with ANSI codes stripped.
func (m *Manager) TailOutput(fullID string, n int) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		// Try short ID
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session %s not found", fullID)
		}
	}

	// Try encrypted log first, then plaintext
	var data []byte
	encPath := sess.LogFile + ".enc"
	if _, statErr := os.Stat(encPath); statErr == nil && m.encKey != nil {
		r, err := secfile.NewEncryptedLogReader(encPath, m.encKey)
		if err != nil {
			return "", fmt.Errorf("open encrypted log: %w", err)
		}
		data, err = r.ReadAll()
		_ = r.Close()
		if err != nil {
			return "", fmt.Errorf("read encrypted log: %w", err)
		}
	} else {
		// Read only the tail of the file — seeking from end avoids loading entire
		// (potentially 100MB+) log files into memory. Read last 64KB which is enough
		// for hundreds of lines.
		f, err := os.Open(sess.LogFile)
		if err != nil {
			if os.IsNotExist(err) {
				return "(no output yet)", nil
			}
			return "", fmt.Errorf("read log: %w", err)
		}
		defer f.Close() //nolint:errcheck
		const tailBytes = 64 * 1024
		fi, _ := f.Stat()
		offset := fi.Size() - tailBytes
		if offset < 0 {
			offset = 0
		}
		f.Seek(offset, 0) //nolint:errcheck
		data, err = io.ReadAll(f)
		if err != nil {
			return "", fmt.Errorf("read log tail: %w", err)
		}
		// If we seeked into the middle of the file, skip first partial line
		if offset > 0 {
			if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
				data = data[idx+1:]
			}
		}
	}

	// Strip ANSI escape codes and carriage returns so messaging backends show clean text.
	// \r is produced by TUI applications doing in-place redraws (e.g. claude trust prompt).
	clean := StripANSI(string(data))
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	allLines := strings.Split(clean, "\n")
	// Filter out blank lines for clean messaging output
	var lines []string
	for _, l := range allLines {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n"), nil
}

// commitOnCompletion runs the session's completion-commit path: commit the
// session's work with the worker's reported summary (extracted from its
// final output), then record the diff and the post-session checkpoint tag.
// It deliberately runs without any config-based gating — the caller decides
// when to invoke it. It mutates current in place; the caller saves it.
// validateOneShotTimeout bounds each declared validation command.
const validateOneShotTimeout = 20 * time.Minute

// validateOneShot runs an ad-hoc one-shot's declared validation commands in
// its project dir, in order. It records the outcome on the session and
// returns an error when the session must not commit. No commands declared
// means unvalidated, and an unvalidated one-shot never commits.
func (m *Manager) validateOneShot(current *Session) error {
	if len(current.ValidateCommands) == 0 {
		current.ValidationResult = "unvalidated: no validate commands declared"
		return fmt.Errorf("no validate commands declared")
	}
	for _, c := range current.ValidateCommands {
		ctx, cancel := context.WithTimeout(context.Background(), validateOneShotTimeout)
		cmd := exec.CommandContext(ctx, "sh", "-c", c)
		cmd.Dir = current.ProjectDir
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			tail := string(out)
			if len(tail) > 400 {
				tail = tail[len(tail)-400:]
			}
			current.ValidationResult = fmt.Sprintf("failed: %s: %v", c, err)
			return fmt.Errorf("validation %q failed: %v: %s", c, err, strings.TrimSpace(tail))
		}
	}
	current.ValidationResult = "passed"
	return nil
}

func (m *Manager) commitOnCompletion(current *Session, projGit *ProjectGit) {
	// Hard guard, centralized here rather than trusted to every call
	// site: the deterministic commit exists only for done-signalling
	// one-shot task sessions. Found live 2026-10-16 — a long-running
	// *interactive* session (OneShot=false) hit a transient
	// completion-pattern false-positive on its own tmux pane and this
	// function, missing this check, committed whatever was sitting in
	// that session's working tree at that instant (including unrelated
	// in-progress edits and pre-existing untracked files). No call site
	// should ever reach here for a non-one-shot session, but relying on
	// every one of them to get that right individually is exactly the
	// kind of gap this regression came from.
	if !current.OneShot {
		return
	}
	// Planning/judgment sessions must never stage or commit the repo. This
	// is the single choke point for the completion commit (CommitSessionWork
	// + checkpoint tag), so gating it here covers every call site.
	if current.SkipSnapshot {
		return
	}
	// Git-less sessions (StartOptions.Git false, the default) never
	// commit on completion — no repo may have been created for them, so
	// validate/stage/commit none of it. Persisted on the Session so the
	// monitor, one-shot reaper and restart paths all see the same flag.
	if !current.Git {
		return
	}
	if projGit == nil || !projGit.IsRepo() {
		return
	}
	// A session is committed at most once. The completion watcher and the
	// one-shot reaper can both reach the same session; the second caller
	// must not validate or commit again.
	if current.CommitSHA != "" {
		return
	}

	// Validation gate (one-shot rule): an ad-hoc one-shot (no PRD owner)
	// commits only after its declared validation commands pass. A PRD task
	// is gated by its own verifier before it reaches here.
	if current.PRDID == "" {
		if err := m.validateOneShot(current); err != nil {
			fmt.Printf("[warn] one-shot %s not committed: %v\n", current.ID, err)
			return
		}
	}

	// Warn-only pre-commit hook (e.g. the autonomous security scan): fires
	// exactly once, after every guard above, immediately before the commit
	// is authorized. A panicking hook is logged and the commit still
	// proceeds; the hook's return value is ignored by design — this path
	// can never fail, block or delay the task's completion commit.
	if m.preCommitScan != nil {
		func(s *Session) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Printf("[warn] preCommitScan hook panicked: %v (commit proceeding)\n", r)
				}
			}()
			m.preCommitScan(s)
		}(current)
	}

	// Validation passed (or, for a PRD task, the verifier already passed):
	// only now does the harness commit carry the guard's commit token, and
	// the guard is released once the commit attempt is over.
	m.AuthorizeCommit(current.FullID, projGit)
	defer m.releaseCommitGuard(current.FullID, current.ProjectDir)

	// Best-effort summary from the worker's recent output; a read failure
	// just falls back to "" (CommitSessionWork falls back to the task).
	summary := ""
	if tail, err := m.TailOutput(current.FullID, 200); err == nil {
		summary = ExtractCompletionSummary(tail)
	}
	if summary == "" {
		summary = m.finishSignalText(current)
	}

	// Unscoped (empty-scope) commits stage only files this run changed:
	// bound the staging to the session's start so pre-existing untracked
	// files (another session's work, operator scratch) are never swept in.
	if !current.CreatedAt.IsZero() {
		projGit.SetRunStart(current.CreatedAt)
	}
	// Automatic commits must never stage paths that are gitignored or that
	// match the autonomous.snapshot_never_stage patterns (built-in
	// defaults when unset). StageChanges enforces both; the skipped paths
	// are reported per-path with a reason (log + LastStagingSkipped).
	if m.cfg != nil {
		projGit.SetNeverStagePatterns(m.cfg.Autonomous.EffectiveSnapshotNeverStage())
	}

	var sha string
	var err error
	if current.PRDID != "" {
		// Verification is not known on this path (the verifier ran earlier),
		// so the body says it was not run before this commit.
		sha, err = projGit.CommitTaskWork(current.ID, TaskCommitLabel{
			PRDID:     current.PRDID,
			TaskTitle: current.TaskTitle,
			Prompt:    current.Task,
			Summary:   summary,
		}, current.WriteScope)
	} else {
		sha, err = projGit.CommitSessionWork(current.ID, current.Task, summary, current.WriteScope)
	}
	if err != nil {
		fmt.Printf("[warn] completion commit: %v\n", err)
	} else {
		current.CommitSHA = sha
		current.CompletionSummary = summary
		// One-shots started outside a PRD push their own finished work
		// here (PRD task sessions are pushed by the autonomous executor
		// instead). The push never affects the commit or the session's
		// completion state — failures are recorded + alerted on the
		// session (see pushAfterCommit).
		if sha != "" && current.PRDID == "" {
			m.pushAfterCommit(current, sha)
		}
	}
	// The staging pass ran even if the commit itself failed, so record
	// what it left unstaged in either case (last staging pass wins).
	current.StagingSkipped = projGit.LastStagingSkipped()
	for _, sk := range projGit.LastStagingSkipped() {
		fmt.Printf("[datawatch] completion commit: left %q unstaged (%s)\n", sk.Path, sk.Reason)
	}

	if stat, _ := projGit.DiffStat(); !stat.IsZero() {
		current.DiffSummary = stat.Summary
	}
	if err := projGit.TagCheckpoint("post", current.ID, current.Task); err != nil {
		fmt.Printf("[warn] post-checkpoint tag: %v\n", err)
	}
}

// UpdateSummaryOffset advances the SummaryLogOffset watermark for a session
// after a successful current-status call so the next call is also a delta.
func (m *Manager) UpdateSummaryOffset(fullID string, offset int64) {
	if sess, ok := m.store.Get(fullID); ok {
		sess.SummaryLogOffset = offset
		_ = m.store.Save(sess)
	}
}

// OutputSince reads session output starting at byteOffset (raw file bytes),
// strips ANSI codes, and returns the cleaned text plus the new end offset.
// Pass 0 to read from the beginning. The returned newOffset should be saved
// to SummaryLogOffset so the next call receives only the incremental delta.
func (m *Manager) OutputSince(fullID string, byteOffset int64) (text string, newOffset int64, err error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", byteOffset, fmt.Errorf("session %s not found", fullID)
		}
	}

	// When no prior offset exists (first summarization of a session), tail from
	// the end of the log rather than reading from the start. Long-running sessions
	// accumulate many megabytes; the LLM only needs recent output, and reading from
	// the top buries the most recent work under hours of old history.
	const summaryTailBytes = 64 * 1024

	var data []byte
	encPath := sess.LogFile + ".enc"
	if _, statErr := os.Stat(encPath); statErr == nil && m.encKey != nil {
		r, readErr := secfile.NewEncryptedLogReader(encPath, m.encKey)
		if readErr != nil {
			return "", byteOffset, fmt.Errorf("open encrypted log: %w", readErr)
		}
		all, readErr := r.ReadAll()
		_ = r.Close()
		if readErr != nil {
			return "", byteOffset, fmt.Errorf("read encrypted log: %w", readErr)
		}
		newOffset = int64(len(all))
		switch {
		case byteOffset > 0 && byteOffset == newOffset:
			// No new output since last summary.
			return "", newOffset, nil
		case byteOffset > 0 && byteOffset < newOffset:
			data = all[byteOffset:]
		default:
			// byteOffset == 0 (first call) or > newOffset (log rotated): tail from end.
			tailStart := int64(len(all)) - summaryTailBytes
			if tailStart < 0 {
				tailStart = 0
			}
			data = all[tailStart:]
			// Skip first partial line when we seeked into the middle.
			if tailStart > 0 {
				if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
					data = data[idx+1:]
				}
			}
		}
	} else {
		f, openErr := os.Open(sess.LogFile)
		if openErr != nil {
			if os.IsNotExist(openErr) {
				return "(no output yet)", 0, nil
			}
			return "", byteOffset, fmt.Errorf("read log: %w", openErr)
		}
		defer f.Close() //nolint:errcheck
		fi, _ := f.Stat()
		newOffset = fi.Size()
		switch {
		case byteOffset > 0 && byteOffset == newOffset:
			// No new output since last summary.
			return "", newOffset, nil
		case byteOffset > 0 && byteOffset < newOffset:
			// Peek the byte immediately before our offset to detect whether we
			// are landing mid-line. Log writers flush whole lines so the offset
			// is virtually always at a '\n' boundary, but be defensive.
			var prevBuf [1]byte
			midLine := false
			if byteOffset > 0 {
				if _, peekErr := f.ReadAt(prevBuf[:], byteOffset-1); peekErr == nil {
					midLine = prevBuf[0] != '\n'
				}
			}
			f.Seek(byteOffset, 0) //nolint:errcheck
			data, err = io.ReadAll(f)
			if err != nil {
				return "", byteOffset, fmt.Errorf("read log delta: %w", err)
			}
			// Only discard the first (partial) line when we confirmed mid-line.
			if midLine {
				if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
					data = data[idx+1:]
				}
			}
		default:
			// byteOffset == 0 (first call) or > newOffset (log rotated): tail from end.
			tailStart := newOffset - summaryTailBytes
			if tailStart < 0 {
				tailStart = 0
			}
			f.Seek(tailStart, 0) //nolint:errcheck
			data, err = io.ReadAll(f)
			if err != nil {
				return "", byteOffset, fmt.Errorf("read log tail: %w", err)
			}
			// Skip first partial line when we seeked into the middle.
			if tailStart > 0 {
				if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
					data = data[idx+1:]
				}
			}
		}
	}

	clean := StripANSI(string(data))
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	var lines []string
	for _, l := range strings.Split(clean, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n"), newOffset, nil
}

// TailRawOutput returns the last n bytes/lines of output WITH ANSI preserved.
// Used for xterm.js initial render. Returns raw bytes from the log file.
func (m *Manager) TailRawOutput(fullID string, n int) (string, error) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		sess, ok = m.store.GetByShortID(fullID)
		if !ok {
			return "", fmt.Errorf("session %s not found", fullID)
		}
	}

	data, err := os.ReadFile(sess.LogFile)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}

	// For TUI apps, return the raw bytes (last ~16KB to keep it manageable)
	maxBytes := 16 * 1024
	if len(data) > maxBytes {
		data = data[len(data)-maxBytes:]
	}
	return string(data), nil
}

// ReadTimeline returns structured timeline lines for a session.
// Works for both active sessions (via in-memory tracker) and completed sessions
// (by reading timeline.md directly from the session tracking folder on disk).
func (m *Manager) ReadTimeline(id string) ([]string, error) {
	// Try in-memory tracker first (active sessions)
	m.mu.Lock()
	tracker := m.trackers[id]
	if tracker == nil {
		if sess, ok := m.store.GetByShortID(id); ok {
			tracker = m.trackers[sess.FullID]
		}
	}
	m.mu.Unlock()
	if tracker != nil {
		return tracker.ReadTimeline()
	}

	// Completed/not-in-memory session: resolve full ID and read from disk
	fullID := id
	if sess, ok := m.store.GetByShortID(id); ok {
		fullID = sess.FullID
	} else if _, ok := m.store.Get(id); ok {
		fullID = id
	}
	diskTracker := ResumeTracker(m.dataDir, &Session{FullID: fullID})
	return diskTracker.ReadTimeline()
}

// SessionSnapshot returns a copy of sess that is safe to marshal while the
// monitor goroutines keep updating the live session.
func (m *Manager) SessionSnapshot(sess *Session) Session {
	return m.store.Snapshot(sess)
}

// SnapshotFiltered returns copies of the sessions keep selects by state and
// update time (safe to marshal while the monitor goroutines keep writing the
// live ones) and the set of every held session ID; see Store.SnapshotFiltered.
func (m *Manager) SnapshotFiltered(keep func(State, time.Time) bool) ([]*Session, map[string]struct{}) {
	return m.store.SnapshotFiltered(keep)
}

// GetSession returns a session by full ID or short ID.
func (m *Manager) GetSession(id string) (*Session, bool) {
	if sess, ok := m.store.Get(id); ok {
		return sess, true
	}
	return m.store.GetByShortID(id)
}

// FindSessionByName returns the best-match session for the given human-readable name.
// Active sessions (running/waiting_input) are preferred over done/stopped sessions.
// Among equally-active sessions, the oldest (earliest CreatedAt) is returned (BL354
// tie-breaking: during a name handoff two sessions briefly share a name; route to the
// established one, not the newly-starting one).
// Returns (nil, false) if none found.
func (m *Manager) FindSessionByName(name string) (*Session, bool) {
	all := m.ListSessions()
	var matched []*Session
	for _, s := range all {
		if s.Name == name {
			matched = append(matched, s)
		}
	}
	if len(matched) == 0 {
		return nil, false
	}
	// Prefer active sessions (running/waiting_input); prefer oldest among ties.
	sort.Slice(matched, func(i, j int) bool {
		ai := matched[i].State == StateRunning || matched[i].State == StateWaitingInput
		aj := matched[j].State == StateRunning || matched[j].State == StateWaitingInput
		if ai != aj {
			return ai // active before inactive
		}
		return matched[i].CreatedAt.Before(matched[j].CreatedAt) // older first
	})
	return matched[0], true
}

// SaveSession persists the session state to the store.
func (m *Manager) SaveSession(sess *Session) error {
	// Session end (never resurrected): drop any tracked interstitial-prompt
	// block state and clear the exposed prompt from the record that is being
	// persisted, so a terminal session never serialises one.
	if sess.State.IsTerminal() {
		m.uiPromptMu.Lock()
		delete(m.uiPromptState, sess.FullID)
		m.uiPromptMu.Unlock()
		if sess.UIPrompt != nil {
			// Shared session pointer: nil the exposed prompt under the
			// store write lock so REST marshalling under the read lock
			// never races this write.
			m.store.Mutate(func() { sess.UIPrompt = nil })
		}
	}
	return m.store.Save(sess)
}

// Rename sets a human-readable name for a session.
func (m *Manager) Rename(id, name string) error {
	sess, ok := m.GetSession(id)
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}
	sess.Name = name
	sess.UpdatedAt = time.Now()
	return m.store.Save(sess)
}

// SetPriority sets the session's capacity-queue priority. Zero clears it.
func (m *Manager) SetPriority(id string, priority int) error {
	sess, ok := m.GetSession(id)
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}
	sess.Priority = priority
	sess.UpdatedAt = time.Now()
	return m.store.Save(sess)
}

// UpdateLLMRef changes the LLM registry binding for a session in-place.
// Safe to call while the session is running — the next dispatch resolves
// the new name.
func (m *Manager) UpdateLLMRef(id, llmRef string) error {
	sess, ok := m.GetSession(id)
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}
	sess.LLMRef = llmRef
	sess.UpdatedAt = time.Now()
	return m.store.Save(sess)
}

// SetAgentBinding records that this session lives inside the
// parent-spawned worker `agentID`. F10 sprint 3.6 — once bound,
// session API calls forward through /api/proxy/agent/{agentID}/...
// rather than touching the local tmux. Pass an empty agentID to
// unbind. Returns an error if the session does not exist.
func (m *Manager) SetAgentBinding(id, agentID string) error {
	sess, ok := m.GetSession(id)
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}
	sess.AgentID = agentID
	sess.UpdatedAt = time.Now()
	return m.store.Save(sess)
}

// MarkWaitingInput transitions a running session to StateWaitingInput immediately,
// using the provided line as the prompt text. Called by the filter engine when a
// detect_prompt filter fires, bypassing the idle-timeout-based detection.
func (m *Manager) MarkWaitingInput(fullID, line string) {
	sess, ok := m.GetSession(fullID)
	if !ok || (sess.State != StateRunning) {
		return
	}
	oldState := sess.State
	sess.State = StateWaitingInput
	sess.LastPrompt = line
	sess.UpdatedAt = time.Now()

	// Capture screen context around the prompt for richer alert bodies.
	if capture, err := m.tmux.CapturePaneVisible(sess.TmuxSession); err == nil && capture != "" {
		stripped := StripANSI(capture)
		screenLines := strings.Split(stripped, "\n")
		// Find the prompt line in screen content and extract surrounding context
		for i := len(screenLines) - 1; i >= 0; i-- {
			if strings.TrimSpace(screenLines[i]) != "" && strings.Contains(screenLines[i], line) {
				sess.PromptContext = extractPromptContext(screenLines, i, 10)
				break
			}
		}
		// If exact match not found, just grab the last meaningful lines
		if sess.PromptContext == "" {
			_, ctx := m.matchPromptInLines(screenLines, 10)
			sess.PromptContext = ctx
		}
	}

	_ = m.store.Save(sess)

	m.mu.Lock()
	tracker := m.trackers[fullID]
	m.mu.Unlock()
	if tracker != nil {
		_ = tracker.RecordStateChange(oldState, StateWaitingInput)
		_ = tracker.RecordNeedsInput(line)
	}
	if m.onStateChange != nil {
		m.onStateChange(sess, oldState)
	}
	// Post-input-sent suppression: after send_input completes, opencode briefly
	// shows the prompt pattern before "esc interrupt" appears. Suppress for 30 s
	// to avoid spurious needs-input alerts during the LLM startup phase.
	m.mu.Lock()
	sentAt, wasSent := m.inputSentAt[fullID]
	m.mu.Unlock()
	if wasSent && time.Since(sentAt) < 30*time.Second {
		m.debugf("notifyNeedsInput: suppressing within 30s post-input-sent window for %s (elapsed=%v)", fullID, time.Since(sentAt).Round(time.Second))
		return
	}
	// Respect notification cooldown to prevent floods
	m.mu.Lock()
	lastNotify := m.promptLastNotify[fullID]
	cooldown := m.notifyCooldownSeconds()
	canNotify := time.Since(lastNotify) >= cooldown
	if canNotify {
		m.promptLastNotify[fullID] = time.Now()
	}
	m.mu.Unlock()
	if canNotify && m.onNeedsInput != nil {
		m.onNeedsInput(sess, line)
	}
}

// GetActiveStartupPromptInput captures the live tmux pane for sessID and
// returns the auto-accept text payload (via StartupDialogSendText) for
// whichever Claude Code startup prompt is currently on screen, or "" if no
// SendInput-answerable prompt is visible. The decision is delegated to
// classifyStartupDialog — see ActiveStartupDialog for the full action
// (trust-folder arrow keys and Esc declines are not answerable with text
// and therefore render as "").
//
// The "" return signals the caller to skip sending entirely — important when
// this goroutine fires after all startup prompts have already been accepted.
func (m *Manager) GetActiveStartupPromptInput(fullID string) string {
	return StartupDialogSendText(m.ActiveStartupDialog(fullID))
}

// ActiveStartupDialog captures the live tmux pane for fullID and returns
// the classifier's decision for the dialog currently on screen (kind, keys,
// retry flag). It returns {Kind: StartupDialogNone} when the session is
// unknown, the capture fails, or no recognised dialog is visible.
func (m *Manager) ActiveStartupDialog(fullID string) StartupDialogAction {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return StartupDialogAction{Kind: StartupDialogNone}
	}
	content, err := m.tmux.CapturePaneVisible(sess.TmuxSession)
	if err != nil || content == "" {
		return StartupDialogAction{Kind: StartupDialogNone}
	}
	return classifyStartupDialog(content)
}

// ErrTaskUndelivered is returned by DeliverOneShotTask when the task never
// reached the session's main prompt within every attempt.
var ErrTaskUndelivered = errors.New("task never reached the session main prompt")

// activeChoiceDialogPhrases are the lowercase phrases of Claude Code startup
// and choice dialogs that are still awaiting an answer. Any of them on
// screen means the main prompt is not yet the place to type a task.
var activeChoiceDialogPhrases = []string{
	"yes, i accept",
	"no, exit",
	"quick safety check",
	"trust this folder",
	"yes, i trust",
	"new mcp server found",
	"use this mcp server",
	"i am using this for local development",
	"loading development channels",
}

// mainPromptLine matches a numbered choice row ("❯ 1. ...") that a dialog
// draws with the same ❯ cursor as the main input prompt.
var mainPromptLine = regexp.MustCompile(`^❯\s*\d+\.\s`)

// MainPromptReady reports whether the live pane for fullID shows the
// interactive main input prompt ("❯" input line) with no active choice
// dialog on screen. Passive lines (a banner, an update notice, a doctor
// hint) do not stop it from reporting ready. An empty or failed pane
// capture reports not ready.
func (m *Manager) MainPromptReady(fullID string) bool {
	sess, ok := m.store.Get(fullID)
	if !ok || sess.TmuxSession == "" {
		return false
	}
	content, err := m.tmux.CapturePaneVisible(sess.TmuxSession)
	if err != nil || content == "" {
		return false
	}
	return panePromptReady(content)
}

// panePromptReady is the screen test behind MainPromptReady: a "❯" input row
// and no choice dialog on screen. Pure, so the CLI-version canary can replay
// recorded panes through it.
func panePromptReady(content string) bool {
	lower := strings.ToLower(StripANSI(content))
	for _, phrase := range activeChoiceDialogPhrases {
		if strings.Contains(lower, phrase) {
			return false
		}
	}
	for _, line := range strings.Split(StripANSI(content), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "❯") && !mainPromptLine.MatchString(t) {
			return true
		}
	}
	return false
}

// taskEchoWindow is how long DeliverOneShotTask waits, after typing the task,
// for the text to show up in the pane before counting the attempt as lost.
const taskEchoWindow = 10 * time.Second

func taskEnding(task string) string {
	if r := []rune(strings.ToLower(strings.Join(strings.Fields(task), " "))); len(r) > 60 {
		return string(r[len(r)-30:])
	}
	return ""
}

func taskEndOnScreen(screen, task string) bool {
	end := taskEnding(task)
	return end != "" && strings.Contains(strings.ToLower(strings.Join(strings.Fields(screen), " ")), end)
}

// awaitTaskEcho polls the pane (virtual-time friendly) until the typed task is
// visible — its first line, its end, or claude's collapsed "[Pasted text" chip
// for a long paste — or the session has ended. The end counts because Claude
// Code draws on the alternate screen: a sent task taller than the pane leaves
// only its end on screen and none of it in the terminal history. It reports
// false when taskEchoWindow elapses first. The session state is deliberately
// not consulted: typing the task flips it to running even when the keystrokes
// were swallowed.
func (m *Manager) awaitTaskEcho(fullID, input string) bool {
	snippet := ""
	for _, l := range strings.Split(input, "\n") {
		if t := strings.Join(strings.Fields(l), " "); t != "" {
			snippet = strings.ToLower(t)
			break
		}
	}
	if r := []rune(snippet); len(r) > 30 {
		snippet = string(r[:30])
	}
	ending := taskEnding(input)
	deadline := m.now().Add(taskEchoWindow)
	for {
		sess, ok := m.store.Get(fullID)
		if !ok {
			return false
		}
		if sess.State.IsTerminal() {
			// The end is not the task arriving. A quick worker may have
			// scrolled it up already, so the history is read too.
			history, err := m.tmux.CapturePaneScrollback(sess.TmuxSession, claimScrollbackLines)
			return err == nil && taskOnScreen(history, input)
		}
		if content, err := m.tmux.CapturePaneVisible(sess.TmuxSession); err == nil {
			pane := strings.ToLower(strings.Join(strings.Fields(StripANSI(content)), " "))
			if snippet == "" || strings.Contains(pane, snippet) || strings.Contains(pane, "[pasted text") ||
				(ending != "" && strings.Contains(pane, ending)) {
				return true
			}
		}
		if !m.now().Before(deadline) {
			return false
		}
		m.sleep(500 * time.Millisecond)
	}
}

// DeliverOneShotTask types input into a OneShot session once its main prompt
// is ready, then marks the task delivered. Each attempt waits up to window
// for the prompt (defaultTaskDeliveryWindow when window <= 0); a timed-out
// attempt is retried after a linear backoff (backoff * attempt), and after
// the last attempt the claim is released, the session is ended and
// ErrTaskUndelivered is returned. If the worker session ends (or its tmux
// session dies) before the prompt appears, no further attempts are made:
// the claim is released — the already-finished session is not Killed again
// — and ErrTaskUndelivered is returned. The caller must already hold the
// ClaimTaskDelivery claim.
func (m *Manager) DeliverOneShotTask(fullID string, input string, maxAttempts int, window, backoff time.Duration) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if window <= 0 {
		window = defaultTaskDeliveryWindow
	}
	window = m.scaledDeliveryWindow(fullID, input, window)

	promptLines := strings.Count(input, "\n") + 1
	isJudge := false
	if sess, ok := m.GetSession(fullID); ok && sess != nil {
		isJudge = strings.HasPrefix(sess.Name, judgeSessionNamePrefix)
	}

	defer m.setBoxWaiting(fullID, false)

	exited := false
	notEchoed := false
	agentLeft := false
	// inUse is why the last attempt found someone's text in the box, or "".
	inUse := ""
	lastScreen := ""
	attemptsMade := 0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attemptsMade = attempt
		if m.settleSignalledDelivery(fullID) {
			return nil
		}
		if isJudge {
			m.debugf("judge prompt delivery: %d lines, attempt %d of %d, waiting up to %ds", promptLines, attempt, maxAttempts, int(window/time.Second))
		}
		outcome, screen := m.awaitOneShotPrompt(fullID, input, window)
		lastScreen = screen
		inUse = ""
		switch outcome {
		case oneShotReady:
			err := m.SendInput(fullID, input, "channel-task")
			if err == nil {
				echoed := m.awaitTaskEcho(fullID, input)
				if m.LaunchFailed(fullID) != "" {
					exited = true
				} else if echoed {
					m.MarkTaskDelivered(fullID)
					// The worker may already be inside a silent tool call; keep it
					// Running rather than letting the gap watcher flip it back.
					m.applyBusyProbe(fullID, time.Time{})
					return nil
				}
				notEchoed = !exited
				m.debugf("DeliverOneShotTask: task text for %s never appeared in the pane within %s of typing (attempt %d/%d)", fullID, taskEchoWindow, attempt, maxAttempts)
			} else {
				agentLeft = errors.Is(err, ErrAgentLeft)
				var notFree *inputBoxNotFree
				if errors.As(err, &notFree) && notFree.holdsText {
					inUse = notFree.reason
				}
				m.debugf("DeliverOneShotTask: send_input for %s attempt %d/%d (window %s): %v", fullID, attempt, maxAttempts, window, err)
			}
		case oneShotSessionExited:
			m.debugf("DeliverOneShotTask: session for %s ended before attempt %d/%d could wait for its main prompt", fullID, attempt, maxAttempts)
			exited = true
		case oneShotBoxInUse:
			inUse = screen
			m.debugf("DeliverOneShotTask: the input box of %s was in use for %s, attempt %d/%d: %s", fullID, window, attempt, maxAttempts, screen)
		case oneShotWorking:
			if sess, ok := m.store.Get(fullID); ok && m.taskShownAboveBox(m.store.Snapshot(sess)) {
				m.MarkTaskDelivered(fullID)
				return nil
			}
			// A later attempt may still find the box ready once this turn ends.
			if attempt < maxAttempts {
				break
			}
			fmt.Printf("[session] task for %s: the agent was alive and active within the liveness window after %d windows of %s; not ended and nothing typed (%s)\n", fullID, attempt, window, screen)
			return m.holdUnshownTask(fullID, fmt.Sprintf("the agent was still working after %d delivery windows and the task is not on its screen: %s", attempt, screen))
		case oneShotTimedOut:
			m.debugf("DeliverOneShotTask: no ready input box within %s for %s attempt %d/%d: %s", window, fullID, attempt, maxAttempts, screen)
		}
		if exited {
			break
		}
		if attempt < maxAttempts {
			m.sleep(backoff * time.Duration(attempt))
		}
	}

	if m.settleSignalledDelivery(fullID) {
		return nil
	}

	// A launch that failed has its own reason and has already reported the
	// delivery failure.
	if m.endIfLaunchFailed(fullID) {
		return ErrTaskUndelivered
	}

	// Ending the session here would throw away what is in its box. The task
	// is held instead; the delivery claim stays, so nothing else types it.
	if inUse != "" && !exited && m.schedStore != nil {
		if err := m.holdInput(fullID, input, heldTaskSource, inUse); errors.Is(err, ErrInputHeld) {
			fmt.Printf("[session] task for %s: %v\n", fullID, err)
			return err
		}
	}

	m.ReleaseTaskDelivery(fullID)

	var reason string
	if exited {
		reason = "task delivery failed: session ended before the task was delivered"
	} else if agentLeft {
		reason = fmt.Sprintf("task delivery failed: the task was not typed again: the typing check found signs that Claude had left the session's terminal; an earlier attempt may already have typed it, so check what ran there (%d attempts)", attemptsMade)
	} else if notEchoed {
		reason = fmt.Sprintf("task delivery failed: the task text never appeared in the session input within %s of typing it, across %d attempts — worker was never given its task (prompt %d lines)", taskEchoWindow, attemptsMade, promptLines)
	} else {
		reason = fmt.Sprintf("task delivery failed: main prompt never appeared within %s across %d attempts — worker was never given its task (prompt %d lines, total wait used %s); last screen: %s", window, maxAttempts, promptLines, window*time.Duration(attemptsMade), lastScreen)
	}
	m.debugf("DeliverOneShotTask: %s: %s", fullID, reason)
	m.recordTaskDeliveryFailure(fullID, reason)

	if !exited {
		// Ending the session lets the executor's worker wait loop observe a
		// terminal state, so the task takes its normal retry path with a fresh
		// session. This is the same session end path the stall handler uses.
		if err := m.EndSession(fullID, EndReason{Caller: callerAt(0), Reason: reason}); err != nil {
			m.debugf("DeliverOneShotTask: session end path for %s: %v", fullID, err)
		}
	}

	m.mu.Lock()
	onFailed := m.onTaskDeliveryFailed
	m.mu.Unlock()
	if onFailed != nil {
		onFailed(fullID, reason)
	}
	return ErrTaskUndelivered
}

// IsTrustDialogShowing returns true if the live tmux pane for the given
// session is currently displaying Claude Code's workspace-trust dialog.
// Used by the startup trust poller in main.go.
func (m *Manager) IsTrustDialogShowing(fullID string) bool {
	return m.ActiveStartupDialog(fullID).Kind == StartupDialogTrustFolder
}

// DeclineStartupDialog sends a single Esc to sessID's pane through the
// tmux layer, declining a classifier-marked unsafe startup dialog
// (StartupDialogConfirmUnsafe, StartupDialogUpdatePrompt). Callers must not
// retry: the session stays in waiting_input, the silent-start detector
// marks it a start failure and the start-failure budget re-tries it.
func (m *Manager) DeclineStartupDialog(fullID string) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return fmt.Errorf("session %s not found", fullID)
	}
	// Read first: the dialog is gone from the screen once it is answered.
	screen, _ := m.launchScreen(sess.TmuxSession)
	if err := m.tmux.SendKeysLiteral(sess.TmuxSession, "\x1b"); err != nil {
		return err
	}
	m.noteStartupDecline(sess, screen)
	return nil
}

// IsOpenCodeAtPrompt returns true when the live pane for fullID shows
// the opencode interactive input prompt ("Ask anything" or "⏎ Send"),
// meaning opencode is idle and ready to receive the next task via send_input.
// Used by the TUI task delivery goroutine to avoid injecting into a session
// that is still mid-processing.
func (m *Manager) IsOpenCodeAtPrompt(fullID string) bool {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	if sess.TmuxSession == "" {
		return false
	}
	content, err := m.tmux.CapturePaneVisible(sess.TmuxSession)
	if err != nil || content == "" {
		return false
	}
	stripped := strings.ToLower(StripANSI(content))
	// Actively generating — not at the interactive prompt.
	if strings.Contains(stripped, "esc interrupt") {
		return false
	}
	// Footer indicators for the opencode interactive idle state.
	// "tab agents  ctrl+p commands" appears in the bottom navigation bar
	// when opencode is at the input prompt waiting for a new message.
	// Older builds show "ask anything" / "⏎ send" / "shift+enter for newline"
	// as placeholder text in the input field.
	return strings.Contains(stripped, "tab agents") ||
		strings.Contains(stripped, "ctrl+p commands") ||
		strings.Contains(stripped, "ask anything") ||
		strings.Contains(stripped, "⏎ send") ||
		strings.Contains(stripped, "shift+enter for newline")
}

// SendTrustDialogAccept accepts the workspace-trust TUI dialog for sessID
// by delegating to tmux.SendTrustPromptAccept (pane-aware: Enter or
// Down+Enter depending on which option claude preselected).
func (m *Manager) SendTrustDialogAccept(fullID string) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return fmt.Errorf("session %s not found", fullID)
	}
	if err := m.refuseIfApprovalPrompt(sess, "startup-dialog"); err != nil {
		return err
	}
	return m.tmux.SendTrustPromptAccept(sess.TmuxSession)
}

// Claude-code startup-dialog dismissal (workspace trust + dev-channels
// consent), shared by the screen-capture loop and processOutputLine.
//
// One-shot sessions have no human at the terminal, and Claude Code's Ink
// TUI renders the dialog text with cursor addressing so the per-log-line
// match in processOutputLine can miss it entirely (split reads, redraws).
// The capture loop reads the rendered pane and therefore forms the
// reliable floor for the dismissal; both paths converge on
// dismissClaudeStartupDialog, which inspects a block of text (a pane
// capture or a log line) and sends the matching accept keystrokes through
// the m.tmux abstraction.
const (
	claudeDialogTrust    = "trust"
	claudeDialogChannels = "channels"

	// claudeStartupDialogMaxAttempts bounds how many accept-send attempts
	// one session may make for one dialog before a burst is exhausted
	// (logged, left to the operator). The bound only throttles bursts: a
	// dialog still on the screen re-arms the budget (see
	// trySendDialogAccept), so a persisting dialog is retried forever at a
	// bounded pace instead of being stranded.
	claudeStartupDialogMaxAttempts = 5

	// claudeStartupDialogRetryGap is the minimum distance between two send
	// attempts for the same dialog — it only prevents two concurrent
	// callers (capture loop + output monitor) from double-firing within a
	// single burst; failed attempts are otherwise re-sent on the next
	// evaluation that still sees the dialog.
	claudeStartupDialogRetryGap = 10 * time.Millisecond

	// claudeDialogConfirmWindow is how long the dialog must stay absent
	// from the evaluated text after a successful accept send before the
	// "dismissed" latch commits. A single fleeting absence (a mid-render
	// frame, a cursor-addressing redraw, a stray log line that never
	// carried the dialog text) must NOT confirm the dismissal: the
	// one-shot live run of 2026-10-21 latched on exactly such a frame and
	// left a still-visible trust dialog unhandled for ~6'41" (see
	// docs/plans/2026-10-20-oneshot-startup-dialog-dismiss.md, Live
	// Validation).
	claudeDialogConfirmWindow = 700 * time.Millisecond

	// claudeDialogReSendGap is the minimum wait after a successful send
	// before a re-send is allowed when the dialog is still (or re-)visible
	// — Claude needs a beat to apply the keystrokes, and re-firing while
	// the TUI is mid-transition risks the second keystroke landing on the
	// wrong frame.
	claudeDialogReSendGap = 500 * time.Millisecond
)

// claudeDialogState is the per-(session, dialog) record of accept
// keystrokes sent for one claude-code startup dialog. "Dismissed
// confirmed" means the absence persisted past claudeDialogConfirmWindow
// after a successful send — not "fired once": a failed send stays
// retryable, a sent keystroke is suppressed while the dialog is still
// visible (with a bounded re-send after the settle gap), and a dialog
// text that re-appears after the dismissed latch re-arms the budget —
// the stale latch wins nothing when the dialog is actually on the pane.
type claudeDialogState struct {
	mu          sync.Mutex
	inFlight    bool      // an accept send went out; absence window running or not yet started
	dismissed   bool      // sustained absence confirmed the dismissal — re-arm only if it re-appears
	attempts    int       // send attempts made so far (bounded by claudeStartupDialogMaxAttempts)
	lastAttempt time.Time // wall time of the last send attempt
	absentSince time.Time // first absent evaluation after a successful send; zero = window not started
}

// dismissClaudeStartupDialog inspects text (a visible pane capture from
// the screen-capture loop, or a log-pipe line via processOutputLine) for
// claude-code startup dialogs on a one-shot session and sends the matching
// accept keystrokes through m.tmux. Returns true if it sent or attempted a
// send. Interactive sessions — where a human is at the terminal and the
// main-loop pollers already cover auto-accept — and other backends are
// intentionally untouched.
func (m *Manager) dismissClaudeStartupDialog(sess *Session, text string) bool {
	if sess == nil || sess.BackendFamily != "claude-code" || !sess.OneShot || sess.TmuxSession == "" {
		return false
	}
	// Dialog wording quoted on a pane that shows an approval prompt is not a
	// dialog: nothing is pressed.
	if PaneShowsApprovalPrompt(text) {
		return false
	}
	lower := strings.ToLower(StripANSI(text))
	// The text (a pane capture or one log line) is only a reason to look: a
	// dialog is answered when the live screen shows it.
	onScreen := StartupDialogNone
	if containsAnyPhrase(lower, "yes, i trust this folder", "quick safety check", "i am using this for local development") {
		if a, ok := liveStartupDialog(m.liveScreen(sess.TmuxSession)); ok {
			onScreen = a.Kind
		}
	}

	specs := []struct {
		name       string
		kind       StartupKind
		visible    bool
		sendAccept func() error
	}{
		{
			// "No, exit / Yes, I trust this folder" (the
			// "Quick safety check" heading suffices) — confirm the
			// preselected trust option via the existing TmuxAPI method
			// (it reads the pane to pick between plain Enter and
			// Down+Enter — see TmuxManager.SendTrustPromptAccept).
			name:    claudeDialogTrust,
			kind:    StartupDialogTrustFolder,
			visible: onScreen == StartupDialogTrustFolder,
			sendAccept: func() error {
				if err := m.refuseIfApprovalPrompt(sess, "startup-dialog"); err != nil {
					return err
				}
				return m.tmux.SendTrustPromptAccept(sess.TmuxSession)
			},
		},
		{
			// "❯ I am using this for local development" — confirm the
			// pre-selected option with Enter. Match the option text only
			// (not the "loading development channels" warning) so a stray
			// Enter never races ahead of a still-pending trust dialog.
			name:    claudeDialogChannels,
			kind:    StartupDialogDevChannels,
			visible: onScreen == StartupDialogDevChannels,
			sendAccept: func() error {
				if err := m.refuseIfApprovalPrompt(sess, "startup-dialog"); err != nil {
					return err
				}
				defer m.guardEnter(sess.TmuxSession, StartupDialogDevChannels)()
				return m.tmux.SendKeys(sess.TmuxSession, "Enter")
			},
		},
	}

	acted := false
	for _, d := range specs {
		if d.visible {
			// A screen that has its answer is not an attempt of this
			// responder, and is not worth waiting on.
			if m.startupScreenHeld(sess.FullID, d.kind) {
				continue
			}
			// The keys go once the dialog has stood unchanged, and only
			// one watcher sends them.
			answer := func() error {
				if got, ok := m.settledScreen(sess.FullID, sess.TmuxSession); !ok || got.action.Kind != d.kind {
					return errStartupNotSettled
				}
				return m.AnswerStartupScreen(sess.FullID, d.kind, d.sendAccept)
			}
			if m.trySendDialogAccept(sess, d.name, answer) {
				acted = true
			}
		} else {
			m.markDialogConfirmedIfGone(sess, d.name)
		}
	}
	return acted
}

// trySendDialogAccept sends the accept for the named dialog unless the
// per-dialog record says otherwise: dismissed (confirmed gone), in flight
// (send recorded, awaiting the dialog to disappear), attempts bounded,
// or a second attempt inside the retry gap. A failed send leaves the
// record retryable — a later evaluation that still sees the dialog
// re-sends, up to the bound.
func (m *Manager) trySendDialogAccept(sess *Session, dialog string, sendAccept func() error) bool {
	key := sess.FullID + ":" + dialog
	v, _ := m.claudeDialogDismiss.LoadOrStore(key, &claudeDialogState{})
	st := v.(*claudeDialogState)

	st.mu.Lock()
	if st.dismissed {
		// The dialog text is visible again after we confirmed a dismissal —
		// the stale latch was wrong (it committed on a mid-render frame).
		// Re-arm with a fresh budget; the settle gap below bounds the pace.
		st.dismissed = false
		st.absentSince = time.Time{}
		st.attempts = 0
		st.lastAttempt = time.Time{}
		m.debugf("dismissClaudeStartupDialog: %s (%s): dialog re-appeared after dismiss confirmed — re-armed the accept budget", dialog, sess.FullID)
	} else if st.inFlight {
		// A successful send went out, but the dialog is still (or re-)visible:
		// the keystrokes did not take (sent while the TUI was still rendering).
		// Let the pane settle before re-sending instead of firing every tick.
		if time.Since(st.lastAttempt) < claudeDialogReSendGap {
			st.mu.Unlock()
			return false
		}
		st.inFlight = false
		st.absentSince = time.Time{} // any earlier absence streak is void once the dialog is visible again
		if st.attempts >= claudeStartupDialogMaxAttempts {
			st.attempts = 0
			m.debugf("dismissClaudeStartupDialog: %s (%s): dialog still on screen after %d accepted sends — re-armed the accept budget", dialog, sess.FullID, claudeStartupDialogMaxAttempts)
		}
	}
	if st.attempts >= claudeStartupDialogMaxAttempts {
		st.mu.Unlock()
		m.debugf("dismissClaudeStartupDialog: %s (%s): giving up after %d attempts — dialog still visible", dialog, sess.FullID, st.attempts)
		return false
	}
	if st.attempts > 0 && time.Since(st.lastAttempt) < claudeStartupDialogRetryGap {
		st.mu.Unlock()
		return false
	}
	st.attempts++
	attempt := st.attempts
	st.mu.Unlock()

	err := sendAccept()
	st.mu.Lock()
	defer st.mu.Unlock()
	if errors.Is(err, errStartupNotSettled) || errors.Is(err, ErrStartupScreenAnswered) {
		st.attempts-- // nothing was typed
		return false
	}
	st.lastAttempt = time.Now()
	if err != nil {
		st.inFlight = false
		m.debugf("dismissClaudeStartupDialog: %s (%s): attempt %d/%d FAILED: %v — retrying while the dialog stays visible", dialog, sess.FullID, attempt, claudeStartupDialogMaxAttempts, err)
		return true
	}
	st.inFlight = true
	m.debugf("dismissClaudeStartupDialog: %s (%s): attempt %d/%d sent via m.tmux — awaiting the dialog to disappear", dialog, sess.FullID, attempt, claudeStartupDialogMaxAttempts)
	return true
}

// markDialogConfirmedIfGone runs when an evaluation no longer sees the
// named dialog in the text. If an accept send is in flight, absence starts
// (and, once sustained past claudeDialogConfirmWindow, confirms) the
// dismissal — a single fleeting absence never latches, so a mid-render
// flash cannot lock out a dialog that is actually still on screen. If the
// dialog vanished without our send confirming it (e.g. an operator
// accepted it), clear the failed-attempt record so a fresh appearance
// later in the session's life gets a full retry budget again.
func (m *Manager) markDialogConfirmedIfGone(sess *Session, dialog string) {
	v, ok := m.claudeDialogDismiss.Load(sess.FullID + ":" + dialog)
	if !ok {
		return
	}
	st := v.(*claudeDialogState)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.inFlight {
		if st.absentSince.IsZero() {
			st.absentSince = time.Now()
			m.debugf("dismissClaudeStartupDialog: %s (%s): absence observed — starting the dismiss confirm window", dialog, sess.FullID)
			return
		}
		if time.Since(st.absentSince) < claudeDialogConfirmWindow {
			return // keep the send confirmed-pending; absence may be a fleeting frame
		}
		st.inFlight = false
		st.dismissed = true
		st.attempts = 0
		st.absentSince = time.Time{}
		m.debugf("dismissClaudeStartupDialog: %s (%s): sustained absence — dismissed confirmed, no re-send", dialog, sess.FullID)
	} else if st.attempts > 0 && !st.dismissed {
		st.attempts = 0
	}
}

// KillAll terminates all running and waiting sessions on this host.
// ReconnectBackends restores in-memory backend state for running sessions after daemon restart.
// It reads backend_state.json from each session's tracking dir and calls the provided
// reconnect function with the session and state. The reconnect function is implemented
// in main.go where it has access to the backend packages.
func (m *Manager) ReconnectBackends(reconnectFn func(sess *Session, bs *BackendState)) {
	for _, sess := range m.store.List() {
		if sess.Hostname != m.hostname {
			continue
		}
		if sess.State != StateRunning && sess.State != StateWaitingInput && sess.State != StateRateLimited {
			continue
		}
		if sess.TrackingDir == "" {
			continue
		}
		// Verify tmux session still exists
		if sess.TmuxSession != "" && m.terminalGone(sess.TmuxSession) {
			caller := callerAt(0)
			m.endGone(sess.FullID, true, func() {
				m.debugf("reconnect: tmux session %s gone", sess.TmuxSession)
				m.endVanished(sess, NewProjectGit(sess.ProjectDir), caller, "when the daemon reconnected after a restart")
			})
			continue
		}
		bs, err := LoadBackendState(sess.TrackingDir)
		if err != nil {
			m.debugf("reconnect: load state for %s: %v", sess.FullID, err)
			continue
		}
		if bs == nil {
			continue // no state saved — non-chat backend or legacy session
		}
		m.debugf("reconnect: restoring %s backend=%s", sess.FullID, bs.Backend)
		reconnectFn(sess, bs)
	}
}

// saveBackendState persists LLM backend connection state for reconnect after restart.
func (m *Manager) saveBackendState(sess *Session) {
	if sess.TrackingDir == "" || m.cfg == nil {
		return
	}
	var bs BackendState
	bs.Backend = sess.BackendFamily
	switch sess.BackendFamily {
	case "ollama":
		bs.OllamaHost = m.cfg.Ollama.Host
		bs.OllamaModel = m.cfg.Ollama.Model
	case "openwebui":
		bs.OpenWebUIBaseURL = m.cfg.OpenWebUI.URL
		bs.OpenWebUIModel = m.cfg.OpenWebUI.Model
		bs.OpenWebUIAPIKey = m.cfg.OpenWebUI.APIKey
	case "opencode-acp":
		// ACP state (port, sessionID) is set later by the backend's background goroutine.
		// We save what we know now; the backend will update via SaveACPState.
	default:
		// Non-chat backends don't need reconnect state
		return
	}
	if err := SaveBackendState(sess.TrackingDir, &bs); err != nil {
		fmt.Printf("[warn] save backend state: %v\n", err)
	}
}

// Close flushes the session store and stops its background writer. Call it
// on daemon shutdown and before a process re-exec; the store stays usable
// (writing through) afterwards.
func (m *Manager) Close() error {
	if m == nil || m.store == nil {
		return nil
	}
	m.flushEncryptedOutput()
	return m.store.Close()
}

// flushEncryptedOutput writes the output the encrypting pipes still hold in
// memory, which would otherwise end with this process.
func (m *Manager) flushEncryptedOutput() {
	m.mu.Lock()
	fifos := maps.Clone(m.encFIFOs)
	m.mu.Unlock()
	for id, fifo := range fifos {
		if err := fifo.Flush(); err != nil {
			fmt.Printf("[warn] save encrypted output for %s: %v\n", id, err)
		}
	}
}

// Store returns the manager's underlying session store. Tests use it with
// the leak guard (Path, WriterRunning, IsClosed); the manager remains the
// ownership boundary for everything non-read-only.
func (m *Manager) Store() *Store {
	if m == nil {
		return nil
	}
	return m.store
}

// KillAll ends every live session on this host with the stop-all reason.
func (m *Manager) KillAll() error {
	return m.EndAllSessions(EndReason{Caller: callerAt(0), Reason: "stop all sessions requested"})
}

// EndAllSessions ends every live session on this host, recording why for each.
// Only running, waiting-input and rate-limited sessions are ended.
func (m *Manager) EndAllSessions(why EndReason) error {
	var errs []string
	for _, sess := range m.store.List() {
		if sess.Hostname != m.hostname {
			continue
		}
		if sess.State != StateRunning && sess.State != StateWaitingInput && sess.State != StateRateLimited {
			continue
		}
		if err := m.EndSession(sess.FullID, why); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", sess.ID, err))
		}
	}
	m.releaseAllCommitGuards()
	if len(errs) > 0 {
		return fmt.Errorf("errors killing sessions: %s", strings.Join(errs, "; "))
	}
	return nil
}

// ListSessions returns all sessions.
func (m *Manager) ListSessions() []*Session {
	return m.store.List()
}

// GetSessionOrArchived is GetSession with a fallback to the archive.
func (m *Manager) GetSessionOrArchived(id string) (*Session, bool) {
	if sess, ok := m.GetSession(id); ok {
		return sess, true
	}
	return m.store.GetArchived(id)
}

// ListArchivedSessions returns archived sessions matching f, extra (nil = any) and text (the
// ArchivedQuery.Text rules), newest first, updated at or before before (zero =
// no limit), at most limit (<= 0 = all).
func (m *Manager) ListArchivedSessions(f SessionFilter, extra func(*Session) bool, text string, before time.Time, limit int) []*Session {
	out, _, err := m.store.ListArchivedFiltered(ArchivedQuery{
		Text: text, Before: before, Limit: limit,
		Match: func(sess *Session) bool {
			return f.matches(sess) && m.sessionMatchesBackend(f, sess) && m.sessionMatchesTagFilter(f, sess) && (extra == nil || extra(sess))
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "[warn] list archived sessions: %v\n", err)
	}
	return out
}

// RestoreArchivedSession moves an archived session back to the active set.
func (m *Manager) RestoreArchivedSession(id string) (*Session, error) {
	return m.store.RestoreFromArchive(id)
}

// SetArchiveAfter sets the age after which terminal sessions are archived
// (<= 0 disables archiving).
func (m *Manager) SetArchiveAfter(d time.Duration) { m.store.SetArchiveAfter(d) }

// StartArchiver runs an archive pass now and then every interval (<= 0 means
// hourly) until the store closes.
func (m *Manager) StartArchiver(interval time.Duration) { m.store.StartArchiver(interval) }

// ArchiveSessions runs one archive pass at now and returns how many sessions
// moved. The background pass does the same on a timer.
func (m *Manager) ArchiveSessions(now time.Time) (int, error) { return m.store.ArchiveOnce(now) }

// SetFlushInterval sets how long the session store coalesces changes before
// writing them (<= 0 writes through on every change).
func (m *Manager) SetFlushInterval(d time.Duration) { m.store.SetFlushInterval(d) }

// SetFieldCap sets the per-field size cap in bytes for persisted sessions
// (<= 0 disables it).
func (m *Manager) SetFieldCap(n int) { m.store.SetFieldCap(n) }

// SessionFilter holds optional filter criteria for BL361 structured session listing.
// All non-empty fields are ANDed together. Empty/zero values mean "no filter on
// this field". Alive is a tri-state: "true", "false", or "" / "any" = no filter.
type SessionFilter struct {
	Name    string // glob pattern (path.Match), empty = all
	State   string // exact State match, empty = all
	Backend string // exact BackendFamily match, empty = all
	Alive   string // "true", "false", "" or "any" = no filter
	// Tags are the tag IDs a session must carry, counting the tags the
	// session itself has, its system tags, and the tags it inherits from
	// the Automaton that spawned it; empty = no filter.
	Tags []string
	// TagMatch is "any" (default): the session needs at least one of Tags,
	// or "all": every tag in Tags.
	TagMatch string
}

// matches reports whether sess passes every non-empty criterion in f.
func (f SessionFilter) matches(sess *Session) bool {
	if f.Name != "" {
		matched, err := path.Match(f.Name, sess.Name)
		if err != nil || !matched {
			return false
		}
	}
	if f.State != "" && string(sess.State) != f.State {
		return false
	}
	// Backend is checked by Manager.sessionMatchesBackend (family name or
	// the backend:<value> placement-axis tag).
	switch f.Alive {
	case "true":
		if sess.ClaudeAlive == nil || !*sess.ClaudeAlive {
			return false
		}
	case "false":
		if sess.ClaudeAlive == nil || *sess.ClaudeAlive {
			return false
		}
	}
	return true
}

// ListSessionsFiltered returns sessions that match all non-empty fields in f.
// BL361 — structured session listing with filter support.
func (m *Manager) ListSessionsFiltered(f SessionFilter) []*Session {
	all := m.store.List()
	if f.Name == "" && f.State == "" && f.Backend == "" && (f.Alive == "" || f.Alive == "any") && len(f.Tags) == 0 {
		return all
	}
	out := make([]*Session, 0, len(all))
	for _, sess := range all {
		if f.matches(sess) && m.sessionMatchesBackend(f, sess) && m.sessionMatchesTagFilter(f, sess) {
			out = append(out, sess)
		}
	}
	return out
}

// sessionMatchesBackend applies the backend filter. The value is both the
// BL361 session-backend family name (claudecode, opencode) and the backend
// placement-axis shortcut (backend:<value>: claude, pi, ollama, vllm): a
// session matches when its family equals the value OR it carries the
// backend:<value> tag, so every result the family filter returned before
// is still returned.
func (m *Manager) sessionMatchesBackend(f SessionFilter, sess *Session) bool {
	if f.Backend == "" || sess.BackendFamily == f.Backend {
		return true
	}
	want := "backend:" + f.Backend
	for _, t := range m.sessionEffectiveTagIDs(sess) {
		if t == want {
			return true
		}
	}
	return false
}

// sessionEffectiveTagIDs returns the session's own tag IDs, its system tag
// IDs, and the tags it inherits from the Automaton that spawned it,
// duplicates dropped.
func (m *Manager) sessionEffectiveTagIDs(sess *Session) []string {
	if sess == nil {
		return nil
	}
	inherited := m.InheritedTags(sess)
	ids := append(append([]string{}, sess.Tags...), sess.SystemTags...)
	return dedupeTagIDs(append(ids, inherited...))
}

// sessionMatchesTagFilter reports whether sess satisfies f's tag criteria,
// counting the session's own tags, its system tags, and the tags it inherits
// from the Automaton that spawned it. An empty Tags list passes every session.
func (m *Manager) sessionMatchesTagFilter(f SessionFilter, sess *Session) bool {
	wanted := dedupeTagIDs(f.Tags)
	if len(wanted) == 0 {
		return true
	}
	effective := m.sessionEffectiveTagIDs(sess)
	have := func(id string) bool {
		for _, t := range effective {
			if t == id {
				return true
			}
		}
		return false
	}
	if strings.EqualFold(strings.TrimSpace(f.TagMatch), "all") {
		for _, id := range wanted {
			if !have(id) {
				return false
			}
		}
		return true
	}
	for _, id := range wanted {
		if have(id) {
			return true
		}
	}
	return false
}

// ResumeRateLimitedSession resumes a session that was paused due to rate limiting.
// It sends a "continue" message to the tmux session and resets the state to running.
func (m *Manager) ResumeRateLimitedSession(ctx context.Context, fullID string) {
	m.mu.Lock()
	sess, ok := m.store.Get(fullID)
	if !ok || sess.State != StateRateLimited {
		m.mu.Unlock()
		return
	}
	oldState := sess.State
	sess.State = StateRunning
	sess.RateLimitResetAt = nil
	sess.UpdatedAt = time.Now()
	m.store.Save(sess) //nolint:errcheck
	m.mu.Unlock()

	// Get tracker
	tracker := m.getTracker(fullID)
	if tracker != nil {
		_ = tracker.RecordResume()
	}

	// Send resume prompt to tmux — reference the PAUSED.md file for context
	resumeMsg := rateLimitResumeMsg
	if err := m.automatedBlocked(sess.TmuxSession, "rate-limit-resume"); err != nil {
		m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: sess.FullID, Source: "rate-limit-resume", Length: len(resumeMsg), Reason: err.Error()})
	} else if boxErr := m.freeBoxFor(sess); boxErr != nil && m.FinishRefusal(sess.FullID) == nil {
		m.holdRateLimitResume(sess, resumeMsg, boxErr)
	} else if m.mayTypeRateLimitResume(sess, resumeMsg) {
		_ = m.tmux.SendKeys(sess.TmuxSession, resumeMsg)
	}

	if m.onStateChange != nil {
		m.onStateChange(sess, oldState)
	}
}

// getTracker returns the Tracker for the given fullID, or nil if not found.
func (m *Manager) getTracker(fullID string) *Tracker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.trackers[fullID]
}

// ResumeMonitors restores monitoring for sessions that were running when the daemon last stopped.
func (m *Manager) ResumeMonitors(ctx context.Context) {
	var liveForGuards []*Session
	for _, sess := range m.store.List() {
		if sess.Hostname != m.hostname || sess.TmuxSession == "" {
			continue
		}
		if sess.State != StateRunning && sess.State != StateWaitingInput && sess.State != StateRateLimited {
			continue
		}
		if m.tmux.SessionExists(sess.TmuxSession) {
			liveForGuards = append(liveForGuards, sess)
		}
	}
	m.adoptCommitGuards(liveForGuards)
	for _, sess := range m.store.List() {
		if sess.Hostname != m.hostname {
			continue
		}
		// A command that finished while the daemon was down.
		if m.settleVerdict(sess.FullID) {
			continue
		}
		recovering := false
		if sess.State != StateRunning && sess.State != StateWaitingInput && sess.State != StateRateLimited {
			// v9.0.7: self-heal a session stranded StateFailed by a bad
			// boot (e.g. a stale/unset TMUX_TMPDIR made SessionExists
			// report a false negative for a daemon started outside
			// systemd — see runRestart's delegateToSystemd comment in
			// cmd/datawatch) when its tmux pane is actually still alive.
			// Found live: 3 genuinely-running sessions were left marked
			// StateFailed, invisible to this function (which only
			// considered Running/WaitingInput/RateLimited), until an
			// operator hand-edited sessions.json while the daemon was
			// stopped. A pane that's still alive after this exact boot is
			// strong evidence the session never actually died.
			//
			// Deliberately NOT extended to StateKilled or StateComplete:
			// both are set by legitimate, unrelated code paths (explicit
			// operator kill — KillSession even kills the tmux pane itself
			// — and normal completion detection) that have nothing to do
			// with a tmux-liveness false negative. Resurrecting those
			// because a pane happens to still exist would override real
			// intent instead of undoing a boot-time glitch.
			_, ownFailure := m.recordedVerdict(sess.FullID)
			if sess.State == StateFailed && sess.LaunchFailure == "" && !claudeExitStands(sess) && !ownFailure &&
				sess.TmuxSession != "" && m.tmux.SessionExists(sess.TmuxSession) {
				recovering = true
			} else {
				// A plain log's pipe outlives datawatch; the encrypting pipe's reader does not.
				if m.encKey != nil && sess.State == StateStalled &&
					sess.TmuxSession != "" && m.tmux.SessionExists(sess.TmuxSession) {
					m.repipeEncrypted(sess)
				}
				continue
			}
		}
		// Subprocess/virtual sessions (schedule type=spawn, council, agent, etc.)
		// have no TmuxSession — a tmux liveness check against "" always
		// reports false and would force-fail them even while genuinely
		// still running, which is why reconcile.go:ReconcileLiveSessions
		// and probeClaudeAlive exempt them (those run inside a LIVE
		// daemon, where the owning goroutine might still be executing).
		// ResumeMonitors is different: it runs only at boot, so reaching
		// this exact point means the daemon just restarted — the
		// goroutine that would have called subprocessFinish on exit is
		// unconditionally gone (a subprocess, unlike a tmux pane, has no
		// independent existence a new daemon generation can re-attach
		// to). Silently skipping left the record stuck at "running"
		// forever, which in turn wedges any recurring schedule's overlap
		// guard (cmd/datawatch/main.go's scheduler loop) permanently —
		// found live: PRD imap-hourly-rules-spawn skipped every hourly
		// fire for ~12h after a subprocess run outlived a same-morning
		// restart, even though the run itself had completed cleanly
		// minutes after the restart. Mark it failed here instead — the
		// one context where "the goroutine is definitely gone" is known
		// for certain — firing the same callbacks subprocessFinish would
		// have, so listeners (e.g. the scheduler) see a terminal state.
		if sess.TmuxSession == "" {
			// BL462 F4: a subprocess whose task is still running keeps its
			// state and is watched by pid. Only a task that is gone with no
			// recorded status is marked failed below.
			if sess.Subprocess && m.reattachSubprocess(sess) {
				continue
			}
			was, fellBack := m.store.Snapshot(sess).State, false
			m.endGone(sess.FullID, false, func() {
				fellBack = true
				oldState := sess.State
				sess.State = StateFailed
				sess.LostInRestart = true
				sess.UpdatedAt = time.Now()
				_ = m.store.Save(sess)
				m.noteEndedAtStart(sess, oldState)
				if m.onStateChange != nil {
					m.onStateChange(sess, oldState)
				}
				m.emitSessionEnd(sess)
				m.triggerSummarize(sess.FullID, 200)
			})
			if !fellBack && m.store.Snapshot(sess).State == StateFailed {
				m.markCutOffByRestart(sess)
				m.noteEndedAtStart(sess, was)
			}
			continue
		}
		// Check if tmux session still exists (retry once to handle transient
		// failures). Skipped when recovering: SessionExists was just
		// confirmed true above, and re-checking only risks a flaky second
		// read undoing the recovery we already decided on.
		if !recovering && !m.tmux.SessionExists(sess.TmuxSession) {
			time.Sleep(500 * time.Millisecond)
			if !m.terminalGone(sess.TmuxSession) {
				goto resumeSession // tmux recovered, or cannot be asked
			}
			was, caller, fellBack := m.store.Snapshot(sess).State, callerAt(0), false
			m.endGone(sess.FullID, false, func() {
				fellBack = true
				oldState := sess.State
				m.store.Mutate(func() { sess.LostInRestart = true })
				m.markEnded(sess, StateFailed, EndReason{Caller: caller, Reason: "terminal gone after a daemon restart"})
				_ = m.store.Save(sess)
				m.noteEndedAtStart(sess, oldState)
				if m.onStateChange != nil {
					m.onStateChange(sess, oldState)
				}
				m.triggerSummarize(sess.FullID, 200)
			})
			// A run its own result shows failed is still named at start.
			if !fellBack && m.store.Snapshot(sess).State == StateFailed {
				m.markCutOffByRestart(sess)
				m.noteEndedAtStart(sess, was)
			}
			continue
		}

	resumeSession:
		if recovering {
			oldState := sess.State
			sess.State = StateRunning
			clearEndStamp(sess)
			fmt.Printf("[resume] recovered session %s: %s -> running — tmux pane %q is still alive after boot\n", sess.FullID, oldState, sess.TmuxSession)
			if m.onStateChange != nil {
				m.onStateChange(sess, oldState)
			}
		}
		// BL263 / v6.11.9 — re-establish the tmux pipe-pane bridge.
		// Operator: "When the server has restarted last few times i could
		// not connect to the session again, I've had to stop and restart
		// the session, like tmux or channel or something isn't working."
		//
		// Root cause: when the previous daemon died, the pipe-pane child
		// process tmux had spawned either died with the daemon (no pipe
		// in effect — output going nowhere) or kept running but writing
		// to a now-closed FD (output going nowhere either way). The new
		// daemon's monitorOutput goroutine watched the log file via
		// fsnotify, but no new lines ever arrived because tmux was no
		// longer piping. RepipeOutput unconditionally re-establishes
		// the pipe regardless of which case applied.
		if m.encKey != nil {
			m.repipeEncrypted(sess)
		} else if err := m.tmux.RepipeOutput(sess.TmuxSession, sess.LogFile); err != nil {
			fmt.Printf("[warn] re-pipe tmux output for %s: %v\n", sess.FullID, err)
		} else {
			m.debugf("re-piped tmux session %q → %s after daemon restart", sess.TmuxSession, sess.LogFile)
		}
		// v6.12.2 — operator: "when the server restarts the session list
		// is thinking that the session has stopped". Root cause: BL266
		// gap watcher loaded sessions from disk with their pre-restart
		// LastChannelEventAt — by definition >15s old after a restart —
		// so the watcher immediately flipped Running → WaitingInput on
		// its first tick. Reset LCE to "now" for every session we just
		// confirmed has a live tmux pane: tmux being alive after restart
		// is positive evidence of activity, comparable to operator input.
		sess.LastChannelEventAt = time.Now()
		_ = m.store.Save(sess)

		// A session whose task was already typed before the restart still has
		// that task (and its verbatim DATAWATCH_COMPLETE instruction) on the
		// pane. Rehydrate the in-memory delivery stamp from the persisted one
		// and start the 30s post-restart grace so the re-rendered echo cannot
		// read as a completion. Sessions with no delivered task are untouched.
		if sess.TaskDeliveredAt != nil {
			m.mu.Lock()
			m.taskDeliveredAt[sess.FullID] = *sess.TaskDeliveredAt
			m.restartedAt[sess.FullID] = m.now()
			m.mu.Unlock()
		}

		// Resume tracker for this session
		tracker := ResumeTracker(m.dataDir, sess)
		m.mu.Lock()
		m.trackers[sess.FullID] = tracker
		m.mu.Unlock()

		// If rate limited, ensure a persisted schedule exists for auto-resume.
		// The scheduler (runScheduler) will fire the command at the right time.
		if sess.State == StateRateLimited {
			m.ensureResumeAtStart(sess)
			continue
		}

		monCtx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.monitors[sess.FullID] = cancel
		m.mu.Unlock()

		projGit := NewProjectGit(sess.ProjectDir)
		m.goBG(func() { m.monitorOutput(monCtx, sess, projGit) })
	}
}

// repipeEncrypted gives a pane that outlived datawatch a new encrypting pipe, which
// appends to its log. On failure there is no log: never a plain one.
func (m *Manager) repipeEncrypted(sess *Session) {
	if sess.LogFile == "" {
		return
	}
	fifo, err := secfile.NewEncryptingFIFO(sess.LogFile+".pipe", sess.LogFile+".enc", m.encKey)
	if err == nil {
		if err = m.tmux.RepipeOutput(sess.TmuxSession, fifo.FIFOPath()); err != nil {
			_ = fifo.Close()
		}
	}
	if err != nil {
		fmt.Printf("[warn] re-pipe encrypted tmux output for %s: %v\n", sess.FullID, err)
		return
	}
	m.mu.Lock()
	if m.encFIFOs == nil {
		m.encFIFOs = make(map[string]*secfile.EncryptingFIFO)
	}
	m.encFIFOs[sess.FullID] = fifo
	m.mu.Unlock()
}

// StartReconciler launches a background goroutine that periodically checks for
// orphaned sessions (marked running but tmux gone, or marked stopped but tmux alive).
// activeIndicators are screen content patterns that indicate the LLM is actively working.
// If ANY of these appear in the captured screen, the session is running (not waiting).
var activeIndicators = []string{
	"Forming", "Thinking", "Running", "Executing",
	"processing", "Processing",
	"Reading", "Writing", "Searching", "Analyzing",
	"Editing", "Creating", "Updating", "Checking",
	"Installing", "Building", "Compiling",
	"Crunching", "Finagling", "Reasoning", "Considering",
	"Crunched for", "Thought for", "Formed for", // past-tense with timing
}

// promptDebounceSeconds returns the configured prompt debounce duration.
func (m *Manager) promptDebounceSeconds() time.Duration {
	if d := m.detectionRules(); d.PromptDebounce > 0 {
		return time.Duration(d.PromptDebounce) * time.Second
	}
	return 3 * time.Second
}

// notifyCooldownSeconds returns the configured notification cooldown duration.
func (m *Manager) notifyCooldownSeconds() time.Duration {
	if d := m.detectionRules(); d.NotifyCooldown > 0 {
		return time.Duration(d.NotifyCooldown) * time.Second
	}
	return 15 * time.Second
}

// resetPromptDebounce clears the debounce timer for a session (call when new output arrives).
func (m *Manager) resetPromptDebounce(fullID string) {
	m.mu.Lock()
	delete(m.promptFirstSeen, fullID)
	m.mu.Unlock()
}

// tryTransitionToWaiting handles prompt detection with debouncing and notification cooldown.
// It returns true if the transition actually fired (debounce elapsed), false if still waiting.
// getTracker is a closure to retrieve the session tracker (may be nil).
// skipDebounce bypasses the debounce timer (for explicit protocol markers like DATAWATCH_NEEDS_INPUT).
func (m *Manager) tryTransitionToWaiting(fullID, matchedLine, promptCtx string, getTracker func() *Tracker, skipDebounce ...bool) bool {
	current, ok := m.store.Get(fullID)
	if !ok {
		return false
	}

	// Don't allow the prompt debounce to override an active rate-limit state.
	// Rate-limit detection routes through a separate handler; if we let
	// tryTransitionToWaiting proceed it can flip the session to waiting_input
	// ~3s after rate-limit detection and mask the rate-limit from the operator.
	if current.State == StateRateLimited {
		return false
	}
	if current.LaunchFailure != "" && current.State.IsTerminal() {
		return false
	}
	// A finished one-shot session waits for nothing. After a restart two watchers
	// read its pane: one completes it, and the other's delayed prompt check on the
	// leftover shell must not undo that.
	if current.OneShot && current.State.IsTerminal() {
		return false
	}
	// Nor does a claude run that exited non-zero: the prompt on screen is the
	// leftover shell's.
	if claudeExitStands(current) {
		return false
	}

	// Already waiting with same prompt — check notification cooldown only
	if current.State == StateWaitingInput && current.LastPrompt == matchedLine {
		return false
	}

	// Debounce: first time seeing this prompt? Start the timer.
	// skipDebounce bypasses this for explicit protocol markers.
	skip := len(skipDebounce) > 0 && skipDebounce[0]
	if !skip {
		debounce := m.promptDebounceSeconds()
		// Oscillation backoff: if session has flipped >3 times in 60s,
		// increase debounce to 30s to prevent notification storms.
		m.mu.Lock()
		osc := m.promptOscillation[fullID]
		cutoff := time.Now().Add(-60 * time.Second)
		recent := osc[:0]
		for _, t := range osc {
			if t.After(cutoff) {
				recent = append(recent, t)
			}
		}
		m.promptOscillation[fullID] = recent
		if len(recent) >= 3 {
			debounce = 30 * time.Second
			m.debugf("oscillation backoff: session=%s flips=%d debounce=30s", fullID, len(recent))
		}
		m.mu.Unlock()
		m.mu.Lock()
		firstSeen, exists := m.promptFirstSeen[fullID]
		if !exists {
			m.promptFirstSeen[fullID] = m.now()
			m.mu.Unlock()
			m.debugf("prompt debounce started session=%s prompt=%q (waiting %v)", fullID, matchedLine, debounce)
			return false
		}
		m.mu.Unlock()

		// Debounce period not yet elapsed
		if m.now().Sub(firstSeen) < debounce {
			return false
		}
	}

	// Debounce elapsed (or skipped) — clear the timer and proceed with transition
	m.mu.Lock()
	delete(m.promptFirstSeen, fullID)
	m.mu.Unlock()

	// Track oscillation for backoff. BL292 (v5.6.0) — cap to last 100
	// timestamps so a session that bounces between running/waiting all
	// day doesn't grow this slice without bound. Backoff only needs
	// recent transitions to compute its window.
	m.mu.Lock()
	hist := append(m.promptOscillation[fullID], time.Now())
	if len(hist) > 100 {
		hist = hist[len(hist)-100:]
	}
	m.promptOscillation[fullID] = hist
	m.mu.Unlock()

	// Transition state
	oldState := current.State
	current.State = StateWaitingInput
	current.LastPrompt = matchedLine
	if promptCtx != "" {
		current.PromptContext = promptCtx
	}
	current.UpdatedAt = time.Now()
	_ = m.store.Save(current)

	if getTracker != nil {
		if tracker := getTracker(); tracker != nil {
			_ = tracker.RecordStateChange(oldState, StateWaitingInput)
			_ = tracker.RecordNeedsInput(matchedLine)
		}
	}

	if m.onStateChange != nil {
		m.onStateChange(current, oldState)
	}

	// Post-input-sent suppression: same guard as MarkWaitingInput path above.
	m.mu.Lock()
	sentAt, wasSent := m.inputSentAt[fullID]
	m.mu.Unlock()
	if wasSent && time.Since(sentAt) < 30*time.Second {
		m.debugf("tryTransitionToWaiting: suppressing needs-input within 30s post-input-sent for %s (elapsed=%v)", fullID, time.Since(sentAt).Round(time.Second))
		return true
	}

	// Notification cooldown: only fire onNeedsInput if enough time has passed
	m.mu.Lock()
	lastNotify := m.promptLastNotify[fullID]
	cooldown := m.notifyCooldownSeconds()
	canNotify := time.Since(lastNotify) >= cooldown
	if canNotify {
		m.promptLastNotify[fullID] = time.Now()
	}
	m.mu.Unlock()

	if canNotify && m.onNeedsInput != nil {
		m.onNeedsInput(current, matchedLine)
	} else if !canNotify {
		m.debugf("prompt notification suppressed (cooldown %v) session=%s", cooldown, fullID)
	}

	return true
}

// matchPromptInLines checks the last N non-empty lines for a prompt pattern match.
// Returns the matched line and context (surrounding non-empty lines) or empty strings.
func (m *Manager) matchPromptInLines(lines []string, n int) (matched string, context string) {
	return m.matchPromptLines(lines, n, true)
}

// ModelUnknown is what Session.Model holds for a pi launch datawatch had no
// model to pass to; the pi backend refuses such a launch.
const ModelUnknown = "unknown"

// resetLaunchModel is for a launch or restart with no model of its own (own
// ""; otherwise the caller sets that model). It replaces whatever an earlier
// launch left on the shared backend with the pi family's configured model, or
// none, so it never runs on another session's. Without the pi fallback a pi
// launch that names no model is refused even when one is configured.
// It returns the model the launch uses, for the session record: ModelUnknown for
// a pi launch with none configured, "" for a backend that records none here.
func (m *Manager) resetLaunchModel(backendObj interface{}, backendName, own string) string {
	sm, ok := backendObj.(interface{ SetModel(string) })
	if !ok {
		return ""
	}
	if own == ModelUnknown {
		own = ""
	}
	if own != "" {
		return own
	}
	model := ""
	if m.cfg != nil {
		switch backendName {
		case "pi-prompt":
			model = m.cfg.PiPrompt.Model
		case "pi":
			model = m.cfg.Pi.Model
		}
	}
	sm.SetModel(model)
	if model == "" && (backendName == "pi" || backendName == "pi-prompt") {
		return ModelUnknown
	}
	return model
}

// setLaunchPermissionMode sets this launch's own permission mode on a backend
// that has one; "" leaves it at the configured mode.
func setLaunchPermissionMode(backendObj interface{}, mode string) {
	if pm, ok := backendObj.(interface{ SetLaunchPermissionMode(string) }); ok {
		pm.SetLaunchPermissionMode(mode)
	}
}

// setLaunchEffort sets the claude --effort level for the launch about to
// run. An empty level clears whatever an earlier launch left on the shared
// backend (ClearEffort) rather than setting an empty one, so the launch has
// no --effort flag. Backends without an effort setting ignore it.
func setLaunchEffort(backendObj interface{}, effort string) {
	if effort == "" {
		if ce, ok := backendObj.(interface{ ClearEffort() }); ok {
			ce.ClearEffort()
		}
		return
	}
	if em, ok := backendObj.(interface{ SetEffort(string) }); ok {
		em.SetEffort(effort)
	}
}

// claudeEffortLevels are the levels claude's --effort flag takes.
var claudeEffortLevels = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// sessionToClaudeEffort maps the session effort to a claude --effort level.
// thorough is high, never above it.
var sessionToClaudeEffort = map[string]string{"quick": "low", "normal": "medium", "thorough": "high"}

// builtinDefaultEffort is the session effort the daemon configures when the
// operator chose none, so as a default it names no claude level. An operator
// who sets session default_effort to this value cannot be told apart.
const builtinDefaultEffort = "normal"

// launchClaudeEffort is the --effort level of a claude launch. A named claude
// level is authoritative: the launch's own (explicit), else the worker
// profile's, which may also be a session effort word. Otherwise the chosen
// session effort sets it; "" means no flag.
func launchClaudeEffort(explicit string, profile *workerprofile.WorkerProfile, chosenSessionEffort string) string {
	if explicit != "" {
		return explicit
	}
	if profile != nil && profile.Name != "" {
		if claudeEffortLevels[profile.Effort] {
			return profile.Effort
		}
		if level := sessionToClaudeEffort[profile.Effort]; level != "" {
			return level
		}
	}
	return sessionToClaudeEffort[chosenSessionEffort]
}

// chosenEffort is the session effort somebody chose for this start: the
// request's, else a configured default (session default_effort) other than
// the built-in one. "" means nobody chose.
func (m *Manager) chosenEffort(opt *StartOptions) string {
	if opt != nil && opt.Effort != "" && IsValidEffort(opt.Effort) {
		return opt.Effort
	}
	if m.defaultEffort == builtinDefaultEffort {
		return ""
	}
	return m.defaultEffort
}

// startEffort is the claude effort of a start request.
func (m *Manager) startEffort(opt *StartOptions) string {
	if opt == nil {
		return sessionToClaudeEffort[m.chosenEffort(nil)]
	}
	return launchClaudeEffort(opt.ClaudeEffort, &opt.WorkerProfile, m.chosenEffort(opt))
}

// restartEffort is the claude effort of a restart of sess.
func restartEffort(sess *Session) string {
	chosen := ""
	if sess.EffortNamed {
		chosen = sess.Effort
	}
	return launchClaudeEffort(sess.ClaudeEffort, sess.WorkerProfile, chosen)
}

// inputRowIndex returns the index of the last input row ("❯" alone, or "❯"
// then a space and text) in lines, or -1. The gap is a plain space or the
// no-break space Claude Code 2.1.331 draws.
func inputRowIndex(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "❯" || strings.HasPrefix(l, "❯ ") || strings.HasPrefix(l, "❯\u00a0") {
			return i
		}
	}
	return -1
}

// matchPromptLines is matchPromptInLines with control over needs-input
// markers. A line that merely mentions a marker (task text, wrapped
// placeholder, shell echo) is never a prompt; a real standalone marker is
// returned as the match only when markersTrusted.
func (m *Manager) matchPromptLines(lines []string, n int, markersTrusted bool) (matched string, context string) {
	// Check the status bar (last few lines) for active-processing indicators.
	// "esc to interrupt" is the claude-code pattern; opencode shows "esc interrupt"
	// (without "to"). Both mean the LLM is actively working — suppress detection.
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-3; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.Contains(l, "esc to interrupt") || strings.Contains(l, "esc interrupt") {
			return "", "" // LLM actively processing — status bar confirms it
		}
	}

	// Check whether Claude is actively processing by looking for tool execution
	// indicators in the lines just above the input area (❯ prompt). Claude's
	// layout: output/spinner above separator, ❯ prompt, separator, status bar.
	promptIdx := inputRowIndex(lines)
	if promptIdx > 0 {
		// Check up to 10 content lines above the ❯ prompt for active indicators.
		checked := 0
		for i := promptIdx - 1; i >= 0 && checked < 10; i-- {
			l := strings.TrimSpace(lines[i])
			if l == "" || isAllSameChar(l) {
				continue
			}
			checked++
			// Tool execution: "⎿  Running…" or "⎿  Considering…"
			if strings.HasPrefix(l, "⎿") && strings.Contains(l, "…") {
				return "", "" // tool is actively running
			}
			// Spinner with ellipsis: "✢ Verb…" — active processing
			if strings.Contains(l, "…") {
				inner := strings.TrimLeft(l, "●✢✶✻✽·* ")
				if len(inner) > 0 && inner[0] >= 'A' && inner[0] <= 'Z' {
					return "", "" // spinner active
				}
			}
			// Spinner prefix with any status (including past-tense like "✻ Crunched for 52s")
			// These appear between tool calls when Claude has finished one step but not started the next.
			if len(l) > 0 {
				first := l[0]
				if first == 0xe2 { // UTF-8 multi-byte: ✻ ✢ ✶ ✽ ● etc.
					// Check for known active indicator words anywhere in the line
					for _, indicator := range activeIndicators {
						if strings.Contains(l, indicator) {
							return "", "" // active indicator found near prompt
						}
					}
				}
			}
			// Task list items (◻ or ◼ checkboxes) indicate active task execution
			if strings.HasPrefix(l, "◻") || strings.HasPrefix(l, "◼") || strings.HasPrefix(l, "☐") || strings.HasPrefix(l, "☑") {
				return "", "" // task list visible — still processing
			}
		}
	}

	count := 0
	for i := len(lines) - 1; i >= 0 && count < n; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		count++
		// The self-update footer is never a prompt, whatever shares its row.
		if m.matchesSelfUpdateDialog(l) {
			continue
		}
		// The echoed completion instruction ("DATAWATCH_COMPLETE: <one-line ...>")
		// ends in ">" but is task text, never a prompt.
		if isCompletionPlaceholder(l) {
			continue
		}
		// Likewise an instruction that mentions DATAWATCH_NEEDS_INPUT ends in
		// ">" ("<your question>") and would match the "> " prompt pattern.
		switch kind, _ := classifyNeedsInput(l, m.effectiveInputNeededPatterns()); kind {
		case needsInputInstruction:
			continue
		case needsInputReal:
			if !markersTrusted {
				continue
			}
			return l, extractPromptContext(lines, i, 10)
		}
		for _, pat := range m.effectivePromptPatterns() {
			match := false
			trimPat := strings.TrimRight(pat, " ")
			if len(pat) <= 3 {
				match = strings.HasSuffix(l, pat) || strings.HasSuffix(l, trimPat)
			} else {
				match = strings.HasSuffix(l, pat) || strings.HasSuffix(l, trimPat) || strings.Contains(l, pat)
			}
			if match {
				ctx := extractPromptContext(lines, i, 10)
				return l, ctx
			}
		}
	}
	return "", ""
}

// extractPromptContext collects up to maxLines meaningful lines above the
// matched prompt line to provide context about what is being asked.
func extractPromptContext(lines []string, matchIdx, maxLines int) string {
	var contextLines []string
	start := matchIdx - maxLines
	if start < 0 {
		start = 0
	}
	for i := start; i <= matchIdx; i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		// Skip separator lines (all dashes, box-drawing, equals)
		if isPromptContextNoise(l) {
			continue
		}
		contextLines = append(contextLines, l)
	}
	return strings.Join(contextLines, "\n")
}

// isAllSameChar returns true if the string is 3+ characters and all the same rune
// (e.g. separator lines like "────────").
func isAllSameChar(s string) bool {
	if len(s) < 3 {
		return false
	}
	runes := []rune(s)
	first := runes[0]
	for _, r := range runes[1:] {
		if r != first {
			return false
		}
	}
	return true
}

// isPromptContextNoise returns true for lines that are visual decoration
// or UI chrome rather than meaningful prompt context.
func isPromptContextNoise(line string) bool {
	// All-same-character separator lines
	if len(line) > 3 {
		first := rune(line[0])
		if first == '─' || first == '━' || first == '-' || first == '=' || first == '█' {
			allSame := true
			for _, r := range line {
				if r != first {
					allSame = false
					break
				}
			}
			if allSame {
				return true
			}
		}
	}
	// Spinner/progress lines: no letters, just symbols
	hasLetter := false
	for _, r := range line {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return true
	}
	// Status bar fragments and shell noise
	for _, p := range []string{
		"bypass permissions", "shift+tab to cycle", "esc to interrupt",
		"server listening on", "Tip Add $schema",
		"DATAWATCH_COMPLETE:", "claude done",
		"--dangerously-skip-permissions",
		"--dangerously-load-development-channels",
		"dangerously-load-development-channels",
		"opment-channels server:datawatch-",
		"channels you have downloaded",
		"Please use --channels",
		"Channels: server:",
	} {
		if strings.Contains(line, p) {
			return true
		}
	}
	// Shell prompt lines (PS1 patterns)
	if strings.Contains(line, ")$") || strings.HasSuffix(line, "$ ") {
		return true
	}
	// Launch command echoed by shell: cd '/...' && ...
	if strings.HasPrefix(line, "cd '") && strings.Contains(line, "&&") {
		return true
	}
	return false
}

// hasStructuredChannel returns true if the session's backend provides state
// signals via MCP or ACP, making terminal-based prompt detection unnecessary.
func (m *Manager) hasStructuredChannel(sess *Session) bool {
	switch sess.BackendFamily {
	case "opencode-acp":
		return true
	case "claude-code":
		// Claude uses MCP channel for structured state events
		return true
	}
	return false
}

// SetConfig stores a reference to the full config for per-LLM settings.
func (m *Manager) SetConfig(cfg *config.Config) {
	m.cfg = cfg
}

// SetDetection sets the detection patterns from config.
func (m *Manager) SetDetection(d config.DetectionConfig) {
	m.defaultMu.Lock()
	defer m.defaultMu.Unlock()
	m.detection = d
}

// SetScheduleStore sets the schedule store for timed commands and deferred sessions.
func (m *Manager) SetScheduleStore(store *ScheduleStore) {
	m.schedStore = store
	if store != nil {
		store.mu.Lock()
		store.settleHook = m.deliverSettled
		store.mu.Unlock()
	}
}

// GetScheduleStore returns the schedule store (may be nil if not set).
func (m *Manager) GetScheduleStore() *ScheduleStore {
	return m.schedStore
}

// StartScheduleTimer starts a background goroutine that checks for due scheduled
// commands and deferred sessions every 30 seconds. The daemon calls it once, at
// start and before anything else can type a schedule: it first closes the fires
// the previous daemon was typing when it stopped.
func (m *Manager) StartScheduleTimer(ctx context.Context) {
	if m.schedStore == nil {
		return
	}
	m.holdDaemonLock(ctx)
	m.settleInterruptedFires(time.Now())
	m.ensureResumesAtStart()
	m.holdUntypedOneTimeShells()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.processScheduledItems(ctx)
				m.checkSilentSessions(time.Now())
			}
		}
	}()
}

func (m *Manager) processScheduledItems(ctx context.Context) {
	now := time.Now()
	m.schedStore.AdoptExternal()
	m.schedStore.settleUnreachable(now, func(id string) string { return m.deadSession(id, now) })

	// Process due timed commands (send to existing sessions)
	dueCmds := m.schedStore.DuePending(now)
	for _, sc := range dueCmds {
		sess, ok := m.ScheduleTarget(sc)
		if !ok {
			if sc.NameTargeted() {
				m.HoldNameSchedule(m.schedStore, sc, now)
			} else {
				_ = m.schedStore.MarkDone(sc.ID, true) // session not found
			}
			continue
		}
		if sent, err := m.FireScheduled(m.schedStore, sess.FullID, sc); !sent {
			if !errors.Is(err, ErrPromptOnScreen) && !errors.Is(err, ErrFireTaken) && !errors.Is(err, ErrInputBoxNotFree) {
				fmt.Printf("[schedule] failed to send to %s: %v\n", sess.FullID, err)
			}
		} else {
			// The text can carry anything: only the schedule id is logged.
			fmt.Printf("[schedule] sent [%s] to %s\n", sc.ID, sess.FullID)
			m.FireChained(m.schedStore, sess.FullID, sc.ID)
		}
	}

	// Process due deferred sessions (new_session and spawn types). The same
	// path the daemon's scheduler goroutine uses, so a refused start is
	// re-armed under the schedule policy whichever loop sees it first.
	m.FireDueSessions(ctx, now)

	// Process waiting_input triggers for active sessions
	m.holdUnreachableOnInput(now)
	for _, sess := range m.store.List() {
		if sess.State != StateWaitingInput {
			continue
		}
		for _, sc := range m.WaitingInputSchedules(m.schedStore, sess) {
			if sent, _ := m.FireScheduled(m.schedStore, sess.FullID, sc); sent {
				fmt.Printf("[schedule] sent waiting_input [%s] to %s\n", sc.ID, sess.FullID)
				m.FireChained(m.schedStore, sess.FullID, sc.ID)
			}
		}
	}
}

func (m *Manager) StartReconciler(ctx context.Context) {
	go func() {
		// v6.11.6 — was 30s; reduced to 10s so tmux-pane-exit
		// detection (claude-code /exit, process death) fires faster.
		// Operator report 2026-05-05: "still not capturing that
		// session has ended". 30s was too long when an operator
		// expected near-immediate session-end recognition.
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.reconcileSessions(ctx)
			}
		}
	}()
}

// probeClaudeAlive (BL355) — returns true when the AI process is alive in the
// tmux pane. It reads the pane's foreground command (Manager.paneCommandFn,
// defaulting to paneForegroundCommand). The rule:
//   - virtual sessions (no TmuxSession) are always alive;
//   - an unreadable or empty command means dead;
//   - a foreground command that is not a shell (bash/sh/zsh/fish/dash/ksh/tcsh)
//     means alive;
//   - a shell foreground is not proof of death, because a pipeline pane
//     (for example pi piped through tee) reports the shell. In that case the
//     answer is paneProcessAlive: alive when the pane process has a live
//     child, dead for a bare shell with no child.
func (m *Manager) probeClaudeAlive(sess *Session) bool {
	if m.probeClaudeAliveFunc != nil {
		return m.probeClaudeAliveFunc(sess)
	}
	if sess.TmuxSession == "" {
		return true // virtual sessions (council, agent, etc.) have no pane
	}
	cmdFn := m.paneCommandFn
	if cmdFn == nil {
		cmdFn = paneForegroundCommand
	}
	paneCmd, err := cmdFn(sess.TmuxSession)
	if err != nil {
		return false
	}
	paneCmd = strings.TrimSpace(paneCmd)
	if paneCmd == "" {
		return false
	}
	shells := []string{"bash", "sh", "zsh", "fish", "dash", "ksh", "tcsh"}
	for _, shell := range shells {
		if paneCmd == shell {
			return m.paneProcessAlive(sess)
		}
	}
	return true
}

// paneForegroundCommand returns the trimmed foreground command of a tmux pane.
func paneForegroundCommand(tmuxSession string) (string, error) {
	out, err := exec.Command("tmux", "display-message", "-p", "-t", tmuxSession, "#{pane_current_command}").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (m *Manager) reconcileSessions(ctx context.Context) {
	// Single tmux call for all session liveness checks — avoids N subprocess forks per tick.
	liveMap, answered := m.TerminalSnapshot()
	if !answered {
		m.debugf("reconcile: the terminal listing failed, nothing is judged")
		return
	}

	for _, sess := range m.store.List() {
		if sess.Hostname != m.hostname {
			continue
		}
		tmuxAlive := liveMap[sess.TmuxSession]
		isActive := sess.State == StateRunning || sess.State == StateWaitingInput || sess.State == StateRateLimited

		// The stall watcher can mark a run stalled in the same moment its terminal goes.
		// A stalled pi-prompt run is left to the finaliser (docs/llm-backends.md).
		stalled := sess.State == StateStalled && sess.BackendFamily != "pi-prompt"
		if (isActive || stalled) && !tmuxAlive {
			if m.beingEnded(sess.FullID) {
				continue
			}
			// Subprocess sessions have no tmux — completion is signaled by
			// runSubprocess goroutine, not by tmux exit detection.
			if sess.Subprocess || sess.TmuxSession == "" {
				continue
			}
			// Session thinks it's running but tmux is gone — verify with retry
			time.Sleep(500 * time.Millisecond)
			if !m.terminalGone(sess.TmuxSession) {
				continue // transient
			}
			caller := callerAt(0)
			m.endGone(sess.FullID, true, func() {
				m.debugf("reconcile: session %s marked running but tmux gone", sess.FullID)
				oldState := sess.State
				m.endVanished(sess, NewProjectGit(sess.ProjectDir), caller, "while datawatch was running")
				if m.onStateChange != nil {
					m.onStateChange(sess, oldState)
				}
				m.emitSessionEnd(sess)
				m.mu.Lock()
				if cancel, ok := m.monitors[sess.FullID]; ok {
					cancel()
					delete(m.monitors, sess.FullID)
				}
				m.mu.Unlock()
			})
		}

		if !isActive && tmuxAlive && (sess.State == StateComplete || sess.State == StateFailed) {
			// Asked before the terminal below: an end no longer running has already closed its pane.
			if m.beingEnded(sess.FullID) {
				continue
			}
			// A failed launch is never revived. Its pane was closed; one
			// that outlived that is closed again if it is only a shell.
			if sess.LaunchFailure != "" {
				if shellPID, tty, procs, ok := m.paneProcesses(sess.TmuxSession); ok && onlyShellLeft(shellPID, tty, procs) {
					m.killPane(sess.FullID, sess.TmuxSession, "failed launch still had a live pane")
				}
				continue
			}
			// GH#128: OneShot sessions that completed must NOT be resumed — the Claude
			// process is still at the prompt but the task is done. Kill the tmux session
			// so the process exits cleanly rather than looping complete→running→waiting.
			if sess.OneShot {
				go func(s *Session) {
					time.Sleep(500 * time.Millisecond)
					m.killPane(s.FullID, s.TmuxSession, "one-shot completed session still had a live pane")
				}(sess)
				continue
			}
			// A claude run that exited non-zero stays failed.
			if claudeExitStands(sess) {
				continue
			}
			// The pass's listing can be older than a close that has just ended this session.
			if !m.tmux.SessionExists(sess.TmuxSession) {
				continue
			}
			// Session marked complete/failed but tmux is still alive — resume monitoring.
			// Cancel any stale monitor first (goroutine may have exited without cleanup).
			m.mu.Lock()
			if oldCancel, ok := m.monitors[sess.FullID]; ok {
				oldCancel()
				delete(m.monitors, sess.FullID)
			}
			m.mu.Unlock()
			{
				m.debugf("reconcile: session %s marked %s but tmux alive — resuming to running", sess.FullID, sess.State)
				oldState := sess.State
				sess.State = StateRunning
				sess.UpdatedAt = time.Now()
				clearEndStamp(sess)
				_ = m.store.Save(sess)
				if m.onStateChange != nil {
					m.onStateChange(sess, oldState)
				}
				// Resume monitoring. Stamp restartedAt so the 30s grace window in
				// processOutputLine suppresses any stale DATAWATCH_COMPLETE: that
				// the terminal repaint stream re-emits from the visible pane buffer.
				// Without this, the new monitor immediately re-detects the marker
				// and creates the reconciler→complete→reconciler loop.
				tracker := ResumeTracker(m.dataDir, sess)
				m.mu.Lock()
				m.trackers[sess.FullID] = tracker
				m.restartedAt[sess.FullID] = m.now()
				m.mu.Unlock()
				projGit := NewProjectGit(sess.ProjectDir)
				monCtx, cancel := context.WithCancel(ctx)
				m.mu.Lock()
				m.monitors[sess.FullID] = cancel
				m.mu.Unlock()
				m.goBG(func() { m.monitorOutput(monCtx, sess, projGit) })
			}
		}

		// A one-time shell's verdict that no watcher read.
		if isActive && tmuxAlive && m.settleVerdict(sess.FullID) {
			continue
		}

		// A claude failure line no watcher read (the daemon was down or had just
		// restarted, and no screen watcher runs without a browser).
		if isActive && tmuxAlive && m.endIfClaudeRunFailed(sess.FullID) {
			continue
		}

		// BL355: probe whether Claude process is alive in the pane.
		if isActive && tmuxAlive {
			alive := m.probeClaudeAlive(sess)
			// A proven failed launch gets its own alert, not this one too.
			if !alive && m.endIfLaunchFailed(sess.FullID) {
				continue
			}
			prevAlive := sess.ClaudeAlive
			if sess.ClaudeAlive == nil || *sess.ClaudeAlive != alive {
				sess.ClaudeAlive = &alive
				_ = m.store.Save(sess)
				// Fire alive→dead transition as a push notification
				if prevAlive != nil && *prevAlive && !alive {
					if m.onClaudeAliveChange != nil {
						m.onClaudeAliveChange(sess)
					}
				}
			}
		} else if !isActive {
			// Clear probe for inactive sessions (no longer meaningful)
			if sess.ClaudeAlive != nil {
				sess.ClaudeAlive = nil
				_ = m.store.Save(sess)
			}
		}
	}
	m.reportLostTerminals()
}

// parseRateLimitResetTime attempts to parse a reset time from a rate limit line.
// Returns zero time if not parseable. Handles three families:
//
//  1. DATAWATCH protocol: "DATAWATCH_RATE_LIMITED: resets at <RFC3339|date>"
//  2. Claude prose: "...usage limit will reset at 9pm (America/Los_Angeles)"
//     or "...resets at 5:00 PM PST"
//  3. Relative: "...resets in 4h 23m" / "...try again in 30m"
func parseRateLimitResetTime(line string) time.Time {
	low := strings.ToLower(line)

	// Family 1 — DATAWATCH explicit marker.
	if t := parseAfterMarker(line, low, "resets at "); !t.IsZero() {
		return t
	}
	// Family 2 — claude prose "(will) reset at <time>" or the newer
	// "resets <time>" / "resets <time> (<zone>)" form (BL185 — operator
	// repro 2026-04-26: "You've hit your limit · resets 10pm (America/New_York)").
	for _, marker := range []string{"will reset at ", "reset at ", "resets at ", "resets "} {
		if t := parseClaudeClockTime(line, low, marker); !t.IsZero() {
			return t
		}
	}
	// Family 3 — relative ("in 4h 23m" / "in 30m" / "in 2 hours").
	for _, marker := range []string{"resets in ", "try again in ", "available in "} {
		if t := parseRelativeDuration(low, marker); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// parseAfterMarker handles the DATAWATCH protocol: tail of `line`
// after the marker is parsed as RFC3339 or a date.
func parseAfterMarker(line, low, marker string) time.Time {
	idx := strings.Index(low, marker)
	if idx < 0 {
		return time.Time{}
	}
	timeStr := strings.TrimSpace(line[idx+len(marker):])
	if timeStr == "" || strings.HasPrefix(strings.ToLower(timeStr), "unknown") {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, timeStr); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02", timeStr); err == nil {
		return t
	}
	return time.Time{}
}

// parseClaudeClockTime handles "<marker><clock-time>[ (zone)]" where
// clock-time is "9pm", "9:30pm", "21:00", "5:00 PM PST". Returns the
// next occurrence of that wall-clock time in local time.
func parseClaudeClockTime(line, low, marker string) time.Time {
	idx := strings.Index(low, marker)
	if idx < 0 {
		return time.Time{}
	}
	tail := strings.TrimSpace(line[idx+len(marker):])
	// Extract a clock token: leading digits, optional ":<digits>",
	// optional whitespace + am/pm. Anything after that (zone, period)
	// is discarded.
	clock := extractClockToken(tail)
	if clock == "" {
		return time.Time{}
	}
	hour, min, ok := parseClock(clock)
	if !ok {
		return time.Time{}
	}
	now := time.Now()
	day := now
	candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, min, 0, 0, now.Location())
	if !candidate.After(now) {
		// Next calendar day in local time. A flat +24h would shift the
		// wall-clock time across a DST transition (a "2pm" reset the day
		// before fall-back would come back as 1pm the next morning).
		day = day.AddDate(0, 0, 1)
		candidate = time.Date(day.Year(), day.Month(), day.Day(), hour, min, 0, 0, now.Location())
	}
	return candidate
}

// extractClockToken pulls the leading clock substring from `s`, including
// an optional whitespace + am/pm suffix. Examples:
//
//	"5:30 PM PST." → "5:30 PM"
//	"9pm (US/PT)"  → "9pm"
//	"21:00."       → "21:00"
func extractClockToken(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return ""
	}
	if i < len(s) && s[i] == ':' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	// Optional whitespace + AM/PM (case-insensitive).
	j := i
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	if j+1 < len(s) {
		c0 := s[j] | 0x20
		c1 := s[j+1] | 0x20
		if (c0 == 'a' || c0 == 'p') && c1 == 'm' {
			return s[:j+2]
		}
	}
	return s[:i]
}

// parseRelativeDuration handles "<marker>4h 23m" / "<marker>30m" /
// "<marker>2 hours" → time.Now()+duration.
func parseRelativeDuration(low, marker string) time.Time {
	idx := strings.Index(low, marker)
	if idx < 0 {
		return time.Time{}
	}
	tail := strings.TrimSpace(low[idx+len(marker):])
	if tail == "" {
		return time.Time{}
	}
	end := 0
	for end < len(tail) {
		c := tail[end]
		if (c >= '0' && c <= '9') || c == 'h' || c == 'm' || c == 's' || c == ' ' || c == 'o' || c == 'u' || c == 'r' || c == 'i' || c == 'n' || c == 't' || c == 'e' {
			end++
			continue
		}
		break
	}
	tail = strings.TrimSpace(tail[:end])
	tail = strings.ReplaceAll(tail, " hours", "h")
	tail = strings.ReplaceAll(tail, " hour", "h")
	tail = strings.ReplaceAll(tail, " minutes", "m")
	tail = strings.ReplaceAll(tail, " minute", "m")
	tail = strings.ReplaceAll(tail, " ", "")
	d, err := time.ParseDuration(tail)
	if err != nil || d <= 0 {
		return time.Time{}
	}
	return time.Now().Add(d)
}

// parseClock extracts (hour, minute) from common clock formats.
func parseClock(s string) (int, int, bool) {
	low := strings.ToLower(s)
	pm := strings.Contains(low, "pm")
	am := strings.Contains(low, "am")
	clean := low
	for _, suf := range []string{"pm", "am"} {
		if i := strings.Index(clean, suf); i >= 0 {
			clean = clean[:i]
		}
	}
	clean = strings.TrimSpace(clean)
	hour, min := 0, 0
	if strings.Contains(clean, ":") {
		parts := strings.SplitN(clean, ":", 2)
		var err error
		hour, err = parseInt(parts[0])
		if err != nil {
			return 0, 0, false
		}
		// Minute portion may have trailing non-digit zone chars; trim.
		mPart := parts[1]
		end := 0
		for end < len(mPart) && mPart[end] >= '0' && mPart[end] <= '9' {
			end++
		}
		if end == 0 {
			return 0, 0, false
		}
		min, err = parseInt(mPart[:end])
		if err != nil {
			return 0, 0, false
		}
	} else {
		var err error
		hour, err = parseInt(clean)
		if err != nil {
			return 0, 0, false
		}
	}
	if pm && hour < 12 {
		hour += 12
	}
	if am && hour == 12 {
		hour = 0
	}
	if hour < 0 || hour > 23 || min < 0 || min > 59 {
		return 0, 0, false
	}
	return hour, min, true
}

func parseInt(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not int")
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}

// monitorOutput watches the log file for patterns indicating the session needs input or has completed.
func (m *Manager) monitorOutput(ctx context.Context, sess *Session, projGit *ProjectGit) {
	// Open log file and seek to end
	f, err := os.Open(sess.LogFile)
	if err != nil {
		return
	}
	defer f.Close() //nolint:errcheck

	// For ACP sessions, scan existing content for status lines (may have been
	// written before monitor started due to race with ACP goroutine).
	if sess.BackendFamily == "opencode-acp" {
		existing, _ := os.ReadFile(sess.LogFile)
		if len(existing) > 0 {
			for _, line := range strings.Split(string(existing), "\n") {
				if strings.Contains(line, "[opencode-acp]") {
					current, ok := m.store.Get(sess.FullID)
					if ok && current.State == StateRunning {
						if strings.Contains(line, "[opencode-acp] awaiting input") || strings.Contains(line, "[opencode-acp] ready") {
							m.tryTransitionToWaiting(sess.FullID, line, "", nil, true)
						}
					}
				}
			}
		}
	}

	// v9.0.8 — self-heal usage totals accrued under the pre-fix tracker
	// (see Session.UsageLinesRead's doc comment in store.go for the
	// restart-amplification incident). Only the 4 backends below ever
	// run a usage tracker, so only they can carry this corruption.
	// Resetting the stored totals right here, before the (now-fixed)
	// tracker goroutine starts, means its own first scan recomputes the
	// correct absolute total fresh from the real source and persists an
	// honest checkpoint from this point on -- reusing the exact same
	// tested scan logic rather than a separate one-off recompute script
	// that could race the live Store's own writes to sessions.json.
	switch sess.BackendFamily {
	case "claude-code", "opencode", "opencode-prompt", "goose", "aider":
		m.resetPreFixUsageIfCorrupted(sess)
	}

	// B98 — claude-code's own JSONL transcript (not this pane log) is
	// where real per-turn token usage lives; poll it on the same
	// lifecycle as this function's own monitoring (started together,
	// stopped together via ctx) so TokensIn/TokensOut/EstCostUSD
	// actually populate instead of staying at zero forever.
	if sess.BackendFamily == "claude-code" {
		go trackClaudeCodeUsageDelta(ctx, sess.FullID, sess.ProjectDir, sess.UsageLinesRead, 10*time.Second, func(sessID string, d ClaudeUsageDelta) {
			_ = m.AddClaudeUsage(sessID, d)
		})
		// Subagents write their own transcripts and have no session of their
		// own: record their usage under this session.
		go m.trackClaudeSubagentUsage(ctx, sess.FullID, 10*time.Second)
	}

	// B98 — same rationale as claude-code above, applied to opencode and
	// goose (see opencode_usage.go / goose_usage.go for each backend's
	// own discovery mechanism).
	if sess.BackendFamily == "opencode" || sess.BackendFamily == "opencode-prompt" {
		go trackOpenCodeUsage(ctx, sess.FullID, sess.ProjectDir, sess.CreatedAt, sess.UsageLastIn, sess.UsageLastOut, 10*time.Second, func(sessID string, tokensIn, tokensOut, curIn, curOut int) {
			_ = m.AddUsageLastTotals(sessID, tokensIn, tokensOut, curIn, curOut)
		})
	}
	if sess.BackendFamily == "goose" {
		go trackGooseUsage(ctx, sess.FullID, sess.Name, sess.UsageLastIn, sess.UsageLastOut, 10*time.Second, func(sessID string, tokensIn, tokensOut, curIn, curOut int) {
			_ = m.AddUsageLastTotals(sessID, tokensIn, tokensOut, curIn, curOut)
		})
	}
	if sess.BackendFamily == "aider" {
		go trackAiderUsage(ctx, sess.FullID, sess.LogFile, sess.UsageLinesRead, 10*time.Second, func(sessID string, tokensIn, tokensOut, linesRead int) {
			_ = m.AddUsageLinesRead(sessID, tokensIn, tokensOut, linesRead)
		})
	}

	// Seek to end for new content
	if _, err := f.Seek(0, 2); err != nil {
		return
	}

	reader := bufio.NewReaderSize(f, 64*1024) // 64KB buffer for TUI apps

	var lastOutputTime time.Time
	var pendingLines []string
	var lastPromptMatchTime time.Time // tracks when we last saw a prompt pattern
	var lastPartialDrain time.Time    // when we last drained partial (no-newline) data
	idleCheckTicker := time.NewTicker(m.scanTick())
	defer idleCheckTicker.Stop()
	livenessTicker := time.NewTicker(30 * time.Second)
	defer livenessTicker.Stop()

	// Set up fsnotify watcher for interrupt-driven file monitoring.
	// Falls back to polling if watcher creation fails.
	watcher, watchErr := fsnotify.NewWatcher()
	var fileEvents <-chan fsnotify.Event
	if watchErr == nil {
		defer watcher.Close() //nolint:errcheck
		// Watch the directory containing the log file (fsnotify requires dir-level watch)
		if err := watcher.Add(filepath.Dir(sess.LogFile)); err == nil {
			fileEvents = watcher.Events
		} else {
			_ = watcher.Close()
			watcher = nil
		}
	}

	getTracker := func() *Tracker {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.trackers[sess.FullID]
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-idleCheckTicker.C:
			// Periodic drain: read any available data from the log file.
			// This catches TUI updates that fsnotify may miss (coalesced events).
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					break
				}
				m.processOutputLine(ctx, sess, projGit, line, &lastOutputTime, &pendingLines, &lastPromptMatchTime, getTracker)
			}
			drainTick := make([]byte, 64*1024)
			for {
				n, _ := reader.Read(drainTick)
				if n == 0 {
					break
				}
				lastOutputTime = time.Now()
				// Raw output from file monitor is NOT sent to xterm.js —
				// StartScreenCapture sends clean capture-pane snapshots instead.
				// Sending both causes garbled display (two sources fighting).
				stripped := StripANSI(strings.TrimRight(string(drainTick[:n]), "\r\n"))
				if stripped != "" {
					pendingLines = append(pendingLines, stripped)
					if len(pendingLines) > 20 {
						pendingLines = pendingLines[len(pendingLines)-20:]
					}
					if m.onOutput != nil {
						m.onOutput(sess, stripped)
					}
				}
			}

			// Drain any buffered partial line (prompt without trailing newline, e.g. bash "$ ").
			// This handles interactive shells that write the prompt without a newline.
			if reader.Buffered() > 0 && time.Since(lastPartialDrain) > 500*time.Millisecond {
				lastPartialDrain = time.Now()
				peeked, _ := reader.Peek(reader.Buffered())
				if len(peeked) > 0 && !bytes.Contains(peeked, []byte{'\n'}) {
					// No newline in buffered data — treat as partial prompt line
					partial := make([]byte, reader.Buffered())
					n, _ := reader.Read(partial)
					if n > 0 {
						m.processOutputLine(ctx, sess, projGit, string(partial[:n]), &lastOutputTime, &pendingLines, &lastPromptMatchTime, getTracker)
					}
				}
			}

			// Capture-pane prompt detection for terminal backends — TUI apps may have
			// prompts that aren't in the raw log output but are visible on screen.
			// Skip for chat-mode sessions — they use the conversation manager, not tmux prompts.
			// Skip if recent output (velocity check) — LLM is still actively producing output.
			outputVelocityWindow := 5 * time.Second
			if sess.OutputMode != "chat" && (lastOutputTime.IsZero() || time.Since(lastOutputTime) >= outputVelocityWindow) {
				if capture, capErr := m.tmux.CapturePaneANSI(sess.TmuxSession); capErr == nil && capture != "" {
					stripped := StripANSI(capture)
					capLines := strings.Split(stripped, "\n")
					if _, ok := m.store.Get(sess.FullID); ok {
						if matchedLine, promptCtx := m.matchPromptForSession(sess, capLines, 10); matchedLine != "" {
							m.transitionOnPane(sess.FullID, matchedLine, promptCtx, getTracker)
						}
					}
				}
			}

			// For structured channel backends (MCP/ACP), also handle tmux death and
			// waiting→running transitions via capture-pane.
			if m.hasStructuredChannel(sess) {
				// Use capture-pane for state detection (every idle tick = 2s)
				capture, capErr := m.tmux.CapturePaneANSI(sess.TmuxSession)
				if capErr == nil && capture != "" {
					stripped := StripANSI(capture)
					capLines := strings.Split(stripped, "\n")
					current, ok := m.store.Get(sess.FullID)
					if ok && current.BackendFamily == "claude-code" && m.endIfLaunchFailed(sess.FullID) {
						continue
					}
					if ok {
						// Check last 10 non-empty lines for prompt patterns
						matchedLine, promptCtx := m.matchPromptForSession(sess, capLines, 10)
						if matchedLine != "" {
							m.transitionOnPane(sess.FullID, matchedLine, promptCtx, getTracker)
						}
						// Check for completion — scan all visible lines for one-shot
						// sessions; limit to 5 for interactive ones (same rationale as
						// the main pane-watcher site above).
						completionFound := false
						completionIsExit := false // the line found is the launch command's own
						completionRead := ""
						visibleScanLimitCh := 5
						if current.OneShot {
							visibleScanLimitCh = len(capLines)
						}
						chEchoEnd := lastTaskEchoIndex(capLines, current.Task)
						chEchoLocated := false
						for ci, cc := len(capLines)-1, 0; ci >= 0 && cc < visibleScanLimitCh; ci-- {
							cl := strings.TrimSpace(capLines[ci])
							if cl == "" {
								continue
							}
							cc++
							// Skip TUI box-bordered lines (user message renders) so that
							// "DATAWATCH_COMPLETE:" appearing in the task text instruction
							// does not falsely trigger completion (same guard as StartScreenCapture).
							if strings.HasSuffix(cl, "┃") || strings.HasSuffix(cl, "│") {
								continue
							}
							if !echoGate(ci, chEchoEnd) {
								break
							}
							for _, pat := range m.effectiveCompletionPatterns() {
								if isRealCompletionLine(cl, pat) && m.piResultAllows(sess, cl) {
									completionFound, completionRead = true, cl
									completionIsExit = isAgentExitLine(cl)
									chEchoLocated = chEchoEnd >= 0
									break
								}
							}
							if completionFound {
								break
							}
						}
						// v8.20.11 — scrollback fallback for one-shot sessions.
						if !completionFound && current.OneShot {
							if sb, sbErr := m.tmux.CapturePaneScrollback(sess.TmuxSession, 50); sbErr == nil {
								sbLines := strings.Split(StripANSI(sb), "\n")
								sbChEchoEnd := lastTaskEchoIndex(sbLines, current.Task)
								for ci, cc := len(sbLines)-1, 0; ci >= 0 && cc < 50; ci-- {
									cl := strings.TrimSpace(sbLines[ci])
									if cl == "" {
										continue
									}
									cc++
									// Same box-border guard for scrollback.
									if strings.HasSuffix(cl, "┃") || strings.HasSuffix(cl, "│") {
										continue
									}
									if !echoGate(ci, sbChEchoEnd) {
										break
									}
									for _, pat := range m.effectiveCompletionPatterns() {
										if isRealCompletionLine(cl, pat) && m.piResultAllows(sess, cl) {
											completionFound, completionRead = true, cl
											chEchoLocated = sbChEchoEnd >= 0
											break
										}
									}
									if completionFound {
										break
									}
								}
							}
						}
						// Same task-echo suppression as StartScreenCapture: suppress completion
						// for 5 minutes after task delivery so the input-field rendering phase
						// (where DATAWATCH_COMPLETE: appears as plain text) cannot falsely trigger.
						if completionFound && !chEchoLocated {
							deliveredAt, wasDelivered := m.taskDeliveredTime(sess)
							if wasDelivered && m.now().Sub(deliveredAt) < 5*time.Minute {
								m.debugf("monitorOutput structured-channel: suppressing completion within 5min task-echo window for %s", sess.FullID)
								completionFound = false
							}
						}
						// An interactive agent reporting its work done is not
						// finished: it waits for the next instruction. Ending it
						// here only had the reconciler bring its live terminal
						// back, over and over. The launch command's exit line is
						// not the agent's report and is handled as before.
						if completionFound && !current.OneShot && !completionIsExit {
							if paneShowsWork(nonEmptyTail(stripped, 40)) {
								// A later turn is at work: the earlier line
								// still on screen says nothing.
								completionFound = false
							} else {
								if current.State == StateRunning {
									m.debugf("monitorOutput: %s OneShot=false — completion line → WaitingInput", current.FullID)
									current.State = StateWaitingInput
									current.UpdatedAt = time.Now()
									_ = m.store.Save(current)
									if m.onStateChange != nil {
										m.onStateChange(current, StateRunning)
									}
								}
								continue
							}
						}
						if completionFound && isLive(current.State) &&
							m.proveComplete(current, []string{completionRead}, true) {
							oldState := current.State
							// Run the post-session commit/tag BEFORE the state is saved as
							// Complete — see the identical comment on the sibling branch
							// below; a poller must never observe Complete before the
							// worker's changes are actually committed.
							m.commitOnCompletion(current, projGit)
							current.State = StateComplete
							current.UpdatedAt = time.Now()
							_ = m.store.Save(current)
							if m.onStateChange != nil {
								m.onStateChange(current, oldState)
							}
							m.emitSessionEnd(current)
							return
						}
						// If waiting but no prompt matches, go back to running.
						// Skip for ACP — its tmux shows server log, not interactive prompts.
						// v6.11.26 — gated on LCE freshness so this 2 s
						// monitor doesn't undo gap-watcher transitions.
						lceFresh := !current.LastChannelEventAt.IsZero() && time.Since(current.LastChannelEventAt) < DefaultRunningToWaitingGap
						if current.State == StateWaitingInput && matchedLine == "" && sess.BackendFamily != "opencode-acp" && lceFresh {
							oldState := current.State
							current.State = StateRunning
							current.UpdatedAt = time.Now()
							_ = m.store.Save(current)
							if m.onStateChange != nil {
								m.onStateChange(current, oldState)
							}
						}
					}
				}
				continue
			}
			current, ok := m.store.Get(sess.FullID)
			if !ok {
				return
			}
			if current.State == StateRunning && !lastOutputTime.IsZero() && sess.OutputMode != "chat" {
				// Output velocity check: if log had output within last 5s, LLM is still
				// active — skip the idle check entirely to prevent false positives.
				if time.Since(lastOutputTime) < 5*time.Second {
					// Recent output — don't check for prompts yet
				} else {
					// Use fast timeout (3s) if a prompt pattern was recently matched,
					// otherwise use the full configured idleTimeout.
					effectiveTimeout := m.idleTimeout
					if !lastPromptMatchTime.IsZero() && lastPromptMatchTime.After(lastOutputTime.Add(-time.Second)) {
						effectiveTimeout = 3 * time.Second // was 1s — too aggressive for Claude Code
					}
					if time.Since(lastOutputTime) >= effectiveTimeout {
						// Check if the last few lines look like a prompt
						if len(pendingLines) > 0 {
							lastLine := StripANSI(strings.TrimSpace(pendingLines[len(pendingLines)-1]))
							m.debugf("idle check session=%s lastLine=%q", sess.FullID, lastLine)
							isPrompt := false
							for _, pat := range m.effectivePromptPatterns() {
								// Short patterns ($ , # , > ) only match as suffix to avoid false positives
								// on lines like "cd /path && opencode" that contain "$ " mid-line.
								if len(pat) <= 3 {
									if strings.HasSuffix(lastLine, pat) {
										isPrompt = true
										m.debugf("prompt detected via suffix %q", pat)
										break
									}
								} else if strings.HasSuffix(lastLine, pat) || strings.Contains(lastLine, pat) {
									isPrompt = true
									m.debugf("prompt detected via pattern %q", pat)
									break
								}
							}
							if isPrompt {
								lastPromptMatchTime = time.Time{} // reset
								prompt := lastLine
								if m.tryTransitionToWaiting(sess.FullID, prompt, "", getTracker) {
									pendingLines = nil
								}
							}
						}
					}
				} // end else (velocity check passed)
			}
		case <-livenessTicker.C:
			// Check if tmux session is still alive (30s interval — avoids per-session subprocess
			// forks on the 2s drain ticker when many sessions are monitored simultaneously).
			// Retry once to avoid false positives from transient tmux server hiccups.
			if !m.tmux.SessionExists(sess.TmuxSession) {
				time.Sleep(500 * time.Millisecond)
				if m.terminalGone(sess.TmuxSession) {
					if m.stalledPiPrompt(sess.FullID) {
						return
					}
					busy := false
					caller := callerAt(0)
					m.endGone(sess.FullID, true, func() {
						release, claimed := m.claimCompletion(sess.FullID)
						if !claimed {
							busy = true
							return
						}
						defer release()
						current, ok := m.store.Get(sess.FullID)
						if !ok || (current.State != StateRunning && current.State != StateWaitingInput) {
							return
						}
						oldState := current.State
						m.endVanished(current, projGit, caller, "while datawatch was running")

						if !m.hasStructuredChannel(sess) {
							tracker := getTracker()
							if tracker != nil {
								if err := tracker.RecordComplete(m.store.Snapshot(current).State); err != nil {
									fmt.Printf("[warn] tracker.RecordComplete: %v\n", err)
								}
							}
						}

						if m.onStateChange != nil {
							m.onStateChange(current, oldState)
						}
						m.emitSessionEnd(current)
					})
					if busy {
						continue // the next tick sees how the other finisher left it
					}
					return
				}
			}
		case event, ok := <-fileEvents:
			// fsnotify: file was written to — drain all available lines.
			if !ok {
				fileEvents = nil // channel closed, fall through to ticker
				continue
			}
			if event.Name != sess.LogFile || event.Op&(fsnotify.Write|fsnotify.Chmod) == 0 {
				continue
			}
			// Drain all available data from the file.
			// First try line-by-line for proper state detection.
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					break
				}
				m.processOutputLine(ctx, sess, projGit, line, &lastOutputTime, &pendingLines, &lastPromptMatchTime, getTracker)
			}
			// Then drain ALL remaining bytes — critical for TUI apps that write
			// large chunks without newlines (opencode, htop, etc.).
			// Use a fixed buffer and keep reading until no more data.
			drainBuf := make([]byte, 64*1024)
			for {
				n, _ := reader.Read(drainBuf)
				if n == 0 {
					break
				}
				lastOutputTime = time.Now()
				rawChunk := string(drainBuf[:n])
				// Raw output from file monitor not sent to xterm — capture-pane handles display.
				stripped := StripANSI(strings.TrimRight(rawChunk, "\r\n"))
				if stripped != "" {
					pendingLines = append(pendingLines, stripped)
					if len(pendingLines) > 20 {
						pendingLines = pendingLines[len(pendingLines)-20:]
					}
					if m.onOutput != nil {
						m.onOutput(sess, stripped)
					}
				}
			}
			continue
		default:
			// Fallback: if fsnotify is not active, poll briefly.
			if fileEvents != nil {
				// fsnotify is active — block on the select instead of polling.
				// Use a short sleep to yield and retry select.
				time.Sleep(100 * time.Millisecond)
				continue
			}
			// No fsnotify — poll the file directly.
			line, err := reader.ReadString('\n')
			if err != nil {
				// Drain any buffered partial data (TUI apps)
				if reader.Buffered() > 0 {
					pb := make([]byte, reader.Buffered())
					pn, _ := reader.Read(pb)
					if pn > 0 {
						lastOutputTime = time.Now()
						// Raw output from file monitor not sent to xterm — capture-pane handles display.
					}
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			m.processOutputLine(ctx, sess, projGit, line, &lastOutputTime, &pendingLines, &lastPromptMatchTime, getTracker)
			continue
		}
	}
}

// processOutputLine handles a single line of output from a session's log file.
// Extracted from monitorOutput so both fsnotify and polling paths share the same logic.
func (m *Manager) processOutputLine(ctx context.Context, sess *Session, projGit *ProjectGit, rawLine string, lastOutputTime *time.Time, pendingLines *[]string, lastPromptMatchTime *time.Time, getTracker func() *Tracker) {
	rawTrimmed := strings.TrimRight(rawLine, "\r\n")
	line := StripANSI(rawTrimmed)
	*lastOutputTime = time.Now()
	*pendingLines = append(*pendingLines, line)

	// New output arrived — reset prompt debounce timer (the LLM is still producing output)
	m.resetPromptDebounce(sess.FullID)

	if strings.Contains(line, " [run ") && m.readVerdict(sess.FullID, rawTrimmed) {
		return
	}

	// Claude Code's self-update footer is recognised before rate-limit or
	// prompt classification so it is only ever treated as benign activity.
	isSelfUpdateNotice := m.matchesSelfUpdateDialog(line)
	if isSelfUpdateNotice {
		m.noteSelfUpdateDialog(sess.FullID)
	}

	// The claude launch command's failure line. Not read just after a restart,
	// when old output can be drawn again; the reconciler reads it from the
	// terminal then (endIfClaudeRunFailed).
	if status, failed := claudeExitFailure(line); failed && sess.BackendFamily == "claude-code" {
		m.mu.Lock()
		restartTime, wasRestarted := m.restartedAt[sess.FullID]
		m.mu.Unlock()
		if (!wasRestarted || m.now().Sub(restartTime) >= m.restartGraceWindow()) &&
			m.endIfClaudeExitedNonZero(sess.FullID, status) {
			return
		}
	}

	// For structured channel backends (MCP/ACP), keep ACP-specific status detection
	// but skip generic terminal prompt patterns.
	if m.hasStructuredChannel(sess) {
		// v6.12.3 — operator-debugged 2026-05-06 against live session
		// a95f: "session list isn't updating and why i have to go back
		// into the session to have it see it; but clearly it is running
		// because we are working right now". Root cause: this branch
		// returned at line 4156 BEFORE reaching the v6.12.2 LCE-bump
		// path at line 4357, so claude-code MCP / opencode-acp sessions
		// never bumped LCE from log-file output. The gap watcher then
		// kept them in WaitingInput indefinitely. Bump LCE here at the
		// top of the structured-channel branch so any output (which is
		// real evidence of activity) properly resets the watcher gap
		// and flips the session back to Running if it had drifted.
		m.MarkChannelEvent(sess.FullID, EventRunning)
		if len(*pendingLines) > 20 {
			*pendingLines = (*pendingLines)[len(*pendingLines)-20:]
		}
		if m.onOutput != nil {
			m.onOutput(sess, line)
		}
		if m.onRawOutput != nil && sess.OutputMode == "log" {
			m.onRawOutput(sess, rawTrimmed)
		}
		// ACP status detection — these are explicit protocol messages, not terminal prompts
		if strings.Contains(line, "[opencode-acp]") {
			current, ok := m.store.Get(sess.FullID)
			if ok {
				if strings.Contains(line, "[opencode-acp] awaiting input") || strings.Contains(line, "[opencode-acp] ready") {
					if current.State == StateRunning {
						m.tryTransitionToWaiting(sess.FullID, line, "", getTracker, true)
					}
				} else if strings.Contains(line, "[opencode-acp] processing") || strings.Contains(line, "[opencode-acp] thinking") {
					if current.State == StateWaitingInput {
						oldState := current.State
						current.State = StateRunning
						current.UpdatedAt = time.Now()
						_ = m.store.Save(current)
						if m.onStateChange != nil {
							m.onStateChange(current, oldState)
						}
					}
				}
			}
		}
		// Auto-approve claude-code startup dialogs (workspace trust /
		// dev-channels consent) so automated sessions don't block waiting
		// for user input. Shared with the screen-capture loop in
		// dismissClaudeStartupDialog: gated on one-shot claude-code
		// sessions, keystrokes go through the m.tmux abstraction
		// (observable and testable), and the per-dialog record lets a
		// failed send be retried instead of a permanent fire-once latch.
		m.dismissClaudeStartupDialog(sess, line)
		// Check for explicit completion pattern — applies to all backends, including
		// structured-channel ones (claude-code emits DATAWATCH_COMPLETE: when its
		// shell wrapper runs `echo` after claude exits).
		if isAgentExitLine(line) && m.endIfLaunchFailed(sess.FullID) {
			return
		}
		completionLine := strings.TrimSpace(line)
		for _, pat := range m.effectiveCompletionPatterns() {
			if matchesCompletionPattern(completionLine, pat) {
				if isCompletionPlaceholder(completionLine) || !m.piResultAllows(sess, completionLine) {
					continue
				}
				// Post-restart grace window: when a session is restarted with
				// --resume, the TUI re-renders prior conversation history to the
				// terminal. If that history contained DATAWATCH_COMPLETE: (from
				// the prior run), monitorOutput would see it as new content and
				// immediately mark the session complete again, creating a restart
				// loop. Suppress completion detection for 30 s after restart.
				m.mu.Lock()
				restartTime, wasRestarted := m.restartedAt[sess.FullID]
				m.mu.Unlock()
				deliveredAt, wasDelivered := m.taskDeliveredTime(sess)
				if wasRestarted && m.now().Sub(restartTime) < m.restartGraceWindow() {
					m.debugf("processOutputLine: suppressing %q within 30s post-restart grace window for %s", pat, sess.FullID)
					return
				}
				// Task-echo suppression: for 5 s after task delivery via send_input
				// the TUI re-renders the task text (which may include DATAWATCH_COMPLETE:
				// verbatim as instruction text). Skip until the echo window has passed.
				if wasDelivered && m.now().Sub(deliveredAt) < m.echoWindow() {
					m.debugf("processOutputLine: suppressing %q within 5s task-echo window for %s", pat, sess.FullID)
					continue
				}
				release, claimed := m.claimCompletion(sess.FullID)
				if !claimed {
					return
				}
				defer release()
				current, ok := m.store.Get(sess.FullID)
				if ok && (current.State == StateRunning || current.State == StateWaitingInput) {
					oldState := current.State
					if !current.OneShot {
						// Interactive session: DATAWATCH_COMPLETE is not terminal —
						// treat as idle so the operator can keep sending input.
						// Mirrors the non-structured-channel path (line ~4514) and
						// StartScreenCapture (line ~1767). The structured-channel
						// block was missing this guard, causing interactive claude-code
						// sessions to terminate on sprint completion.
						m.debugf("processOutputLine: %s OneShot=false — DATAWATCH_COMPLETE → WaitingInput (structured-channel)", current.FullID)
						current.State = StateWaitingInput
						current.UpdatedAt = time.Now()
						_ = m.store.Save(current)
						if m.onStateChange != nil {
							m.onStateChange(current, oldState)
						}
						return
					}
					if !m.proveComplete(current, []string{completionLine}, true) {
						return
					}
					// Run the post-session commit/tag BEFORE the state is saved as
					// Complete — see the identical comment on the sibling branch
					// below; a poller must never observe Complete before the
					// worker's changes are actually committed.
					m.commitOnCompletion(current, projGit)
					current.State = StateComplete
					current.UpdatedAt = time.Now()
					_ = m.store.Save(current)
					tracker := getTracker()
					if tracker != nil {
						if err := tracker.RecordComplete(StateComplete); err != nil {
							fmt.Printf("[warn] tracker.RecordComplete: %v\n", err)
						}
					}
					if m.onStateChange != nil {
						m.onStateChange(current, oldState)
					}
					m.emitSessionEnd(current)
				}
				return
			}
		}
		return
	}

	// Keep only the last 20 lines as context
	if len(*pendingLines) > 20 {
		*pendingLines = (*pendingLines)[len(*pendingLines)-20:]
	}
	if m.onOutput != nil {
		m.onOutput(sess, line)
	}
	// Send raw output for log-mode sessions only (ACP etc).
	// Terminal-mode sessions use StartScreenCapture for display.
	if m.onRawOutput != nil && sess.OutputMode == "log" {
		m.onRawOutput(sess, rawTrimmed)
	}

	// Check for rate limit patterns. v5.27.6 — the detector must also fire
	// when the notice arrives mid-turn, not only at the prompt; the
	// 2048-char line gate keeps the false-positive guard for
	// paragraph-length tool output while covering real dialog sizes.
	//
	// The line is trimmed of surrounding whitespace before any check: panes
	// render notices indented, and an indented line still leads with the
	// phrase after trimming, while a line that merely quotes a phrase
	// mid-sentence never has the phrase at the start and is not a
	// detection.
	//
	// The shared protocol marker fires only when the trimmed line starts
	// with it (every backend). Otherwise the trimmed line is matched
	// against the per-backend anchored table for this session's
	// BackendFamily (rate_limit_lines.go). An operator-configured
	// rate_limit_patterns keeps its classic flat-substring behavior and
	// applies to every backend.
	lineLower := strings.ToLower(strings.TrimSpace(line))
	isRateLimit := false
	if strings.HasPrefix(lineLower, builtinRateLimitMarkerLower) {
		isRateLimit = true
	} else if len(line) < 2048 {
		if pats := m.detectionRules().RateLimitPatterns; len(pats) > 0 {
			for _, pat := range pats {
				if pat == builtinRateLimitMarker {
					continue
				} // already checked above
				if strings.Contains(lineLower, strings.ToLower(pat)) {
					isRateLimit = true
					break
				}
			}
		} else {
			isRateLimit = matchesBuiltinRateLimitLines(sess.BackendFamily, lineLower)
		}
	}
	if isRateLimit {
		resetAt := parseRateLimitResetTime(line)
		current, ok := m.store.Get(sess.FullID)
		if ok && current.State == StateRunning {
			oldState := current.State
			current.State = StateRateLimited
			if !resetAt.IsZero() {
				current.RateLimitResetAt = &resetAt
			}
			current.UpdatedAt = time.Now()
			_ = m.store.Save(current)

			tracker := getTracker()
			if tracker != nil {
				if err := tracker.RecordRateLimit(resetAt); err != nil {
					fmt.Printf("[warn] tracker.RecordRateLimit: %v\n", err)
				}
			}

			if m.onStateChange != nil {
				m.onStateChange(current, oldState)
			}
			m.notifyRateLimit(current.BackendFamily, resetAt, !resetAt.IsZero())

			// Auto-accept the default wait option ("1. Stop and wait for limit to reset")
			// by sending "1" + Enter to the tmux session after a brief delay.
			go func() {
				time.Sleep(2 * time.Second)
				m.acceptRateLimitWait(sess)
			}()

			// Schedule auto-resume via persisted ScheduleStore (survives daemon restart).
			resumeAt := resetAt
			if resumeAt.IsZero() || time.Until(resumeAt) < time.Minute {
				resumeAt = time.Now().Add(60 * time.Minute)
			}
			if m.schedStore != nil {
				if _, err := m.schedStore.ensureRateLimitResume(current.FullID, resumeAt, current.UpdatedAt, true); err != nil {
					fmt.Printf("[warn] schedule rate-limit resume for %s: %v\n", current.FullID, err)
				} else {
					fmt.Printf("[rate-limit] scheduled auto-resume for %s at %s\n", current.ID, resumeAt.Format(time.RFC3339))
				}
			}

			// Trigger fallback chain if configured
			if m.onRateLimitFallback != nil {
				go m.onRateLimitFallback(current)
			}
		}
		return
	}

	// Check for MCP server failure — auto-retry by sending /mcp to restart MCP servers
	// MCP auto-retry: only retry if our session's MCP server specifically failed,
	// and only if output doesn't already show it recovered ("connected").
	if m.mcpMaxRetries > 0 && strings.Contains(line, mcpFailedPattern) {
		// Skip if line shows servers are connected (recovery already happened)
		if strings.Contains(line, "connected") {
			// MCP recovered — reset retry counter
			m.mu.Lock()
			m.mcpRetryCounts[sess.FullID] = 0
			m.mu.Unlock()
		} else {
			m.mu.Lock()
			count := m.mcpRetryCounts[sess.FullID]
			m.mu.Unlock()
			if count < m.mcpMaxRetries {
				m.mu.Lock()
				m.mcpRetryCounts[sess.FullID] = count + 1
				m.mu.Unlock()
				m.debugf("MCP server failed for %s (attempt %d/%d) — sending /mcp to retry", sess.FullID, count+1, m.mcpMaxRetries)
				go func() {
					time.Sleep(3 * time.Second)
					m.retryMCPServers(sess, 3*time.Second)
				}()
			} else {
				m.debugf("MCP server failed for %s — max retries (%d) exhausted", sess.FullID, m.mcpMaxRetries)
			}
		}
	}
	// Reset MCP retry counter when we see "connected" or "Listening for channel"
	if strings.Contains(line, "Listening for channel") || strings.Contains(line, "MCP channel connected") {
		m.mu.Lock()
		m.mcpRetryCounts[sess.FullID] = 0
		m.mu.Unlock()
	}

	// Immediate LLM status detection — ACP backend status messages trigger state
	// transitions without waiting for idle timeout. This provides instant UI feedback.
	if strings.Contains(line, "[opencode-acp]") {
		current, ok := m.store.Get(sess.FullID)
		if ok {
			if strings.Contains(line, "[opencode-acp] awaiting input") || strings.Contains(line, "[opencode-acp] ready") {
				// Idle/ready → waiting_input (explicit protocol, skip debounce)
				if current.State == StateRunning {
					m.tryTransitionToWaiting(sess.FullID, line, "", getTracker, true)
				}
				return
			} else if strings.Contains(line, "[opencode-acp] processing") || strings.Contains(line, "[opencode-acp] thinking") {
				// Active processing → ensure running
				if current.State == StateWaitingInput {
					oldState := current.State
					current.State = StateRunning
					current.UpdatedAt = time.Now()
					_ = m.store.Save(current)
					if m.onStateChange != nil {
						m.onStateChange(current, oldState)
					}
				}
				return
			}
		}
	}

	// A shell script that exited with an error. The same post-restart grace as
	// below applies; the pane watcher or the reaper sees the line after it.
	if failsOnShellFailureLine(sess) && isShellScriptFailureLine(line) {
		m.mu.Lock()
		restartTime, wasRestarted := m.restartedAt[sess.FullID]
		m.mu.Unlock()
		if !wasRestarted || m.now().Sub(restartTime) >= m.restartGraceWindow() {
			m.failShellScript(sess.FullID)
		}
		return
	}

	// Check for explicit completion pattern — must be at start of line
	// (not embedded in a command echo like: echo 'DATAWATCH_COMPLETE: ...')
	// `line` is already StripANSI'd at function entry (line 3731).
	completionLine := strings.TrimSpace(line)
	for _, pat := range m.effectiveCompletionPatterns() {
		// A one-time shell ends on its own verdict only (read above).
		if matchesCompletionPattern(completionLine, pat) && !isCompletionPlaceholder(completionLine) &&
			!m.endsOnVerdictOnly(sess.FullID) && m.piResultAllows(sess, completionLine) {
			// Same post-restart grace window as the structured-channel path above.
			m.mu.Lock()
			restartTime, wasRestarted := m.restartedAt[sess.FullID]
			m.mu.Unlock()
			deliveredAt, wasDelivered := m.taskDeliveredTime(sess)
			if wasRestarted && m.now().Sub(restartTime) < m.restartGraceWindow() {
				m.debugf("processOutputLine: suppressing %q within 30s post-restart grace window for %s", pat, sess.FullID)
				return
			}
			if wasDelivered && m.now().Sub(deliveredAt) < m.echoWindow() {
				m.debugf("processOutputLine: suppressing %q within 5s task-echo window for %s", pat, sess.FullID)
				continue
			}
			release, claimed := m.claimCompletion(sess.FullID)
			if !claimed {
				return
			}
			defer release()
			current, ok := m.store.Get(sess.FullID)
			if ok && (current.State == StateRunning || current.State == StateWaitingInput) {
				oldState := current.State
				if !current.OneShot {
					// Interactive session: DATAWATCH_COMPLETE is not terminal — treat
					// it as idle so the operator can keep sending input.
					m.debugf("processOutputLine: %s OneShot=false — DATAWATCH_COMPLETE → WaitingInput", current.FullID)
					current.State = StateWaitingInput
					current.UpdatedAt = time.Now()
					_ = m.store.Save(current)
					if m.onStateChange != nil {
						m.onStateChange(current, oldState)
					}
					return
				}
				if !m.proveComplete(current, []string{completionLine}, true) {
					return
				}
				// Run the post-session commit/tag BEFORE the state is saved as
				// Complete — see the identical comment on the livenessTicker branch
				// above; a poller must never observe Complete before the worker's
				// changes are actually committed.
				m.commitOnCompletion(current, projGit)
				current.State = StateComplete
				current.UpdatedAt = time.Now()
				_ = m.store.Save(current)

				tracker := getTracker()
				if tracker != nil {
					if err := tracker.RecordComplete(StateComplete); err != nil {
						fmt.Printf("[warn] tracker.RecordComplete: %v\n", err)
					}
				}

				if m.onStateChange != nil {
					m.onStateChange(current, oldState)
				}
				m.emitSessionEnd(current)
			}
			return
		}
	}

	// Check for explicit input needed pattern (no debounce — explicit protocol marker)
	// `line` is already StripANSI'd at function entry (line 3731).
	// Only a standalone marker line is a request: task text that merely
	// mentions the marker ("When blocked, print DATAWATCH_NEEDS_INPUT: <q>"),
	// a wrapped placeholder or a shell echo is plain output. A real marker is
	// also ignored inside the post-restart grace and the task-echo window, when
	// the TUI is replaying history or re-rendering the task.
	if kind, question := classifyNeedsInput(line, m.effectiveInputNeededPatterns()); kind == needsInputReal {
		if m.markersTrusted(sess) {
			// Explicit markers bypass debounce but still respect notification cooldown
			m.tryTransitionToWaiting(sess.FullID, question, "", getTracker, true)
		} else {
			m.debugf("processOutputLine: ignoring needs-input marker inside restart-grace/task-echo window for %s", sess.FullID)
		}
		return
	}

	// A recognised worker question goes to the hook behind the gate. It never
	// changes session state: the line still falls through as ordinary output.
	m.routeWorkerQuestion(sess, line)

	// If we were waiting for input and see new output, transition back to running.
	// v6.11.26 — also bump LastChannelEventAt so the gap watcher sees the
	// fresh activity. Output arrival IS real evidence the LLM is producing.
	// v6.12.2 — operator: "once it thinks the session has stopped the
	// session list is not updating and capturing the fact that it is
	// still running". ALWAYS bump LCE on output arrival, not just on
	// state transition. Otherwise long-running sessions whose state is
	// already Running would never refresh LCE from this path and the
	// gap watcher would eventually flip them to WaitingInput.
	current, ok := m.store.Get(sess.FullID)
	if ok {
		now := time.Now()
		switch current.State {
		case StateWaitingInput, StateStalled:
			// StateStalled resumes here too: output arriving on the channel is
			// activity resuming, and a stalled session must return to
			// StateRunning on exactly that signal.
			oldState := current.State
			current.State = StateRunning
			current.UpdatedAt = now
			current.LastChannelEventAt = now
			_ = m.store.Save(current)

			tracker := getTracker()
			if tracker != nil {
				if err := tracker.RecordStateChange(oldState, StateRunning); err != nil {
					fmt.Printf("[warn] tracker.RecordStateChange: %v\n", err)
				}
			}

			if m.onStateChange != nil {
				m.onStateChange(current, oldState)
			}
		case StateRunning:
			// Already Running — just bump LCE so the gap watcher sees it.
			current.LastChannelEventAt = now
			_ = m.store.Save(current)
		}
	}

	// Immediate prompt detection: check if this line matches a prompt pattern.
	trimmedLine := strings.TrimSpace(line)
	if trimmedLine != "" && !isSelfUpdateNotice {
		for _, pat := range m.effectivePromptPatterns() {
			if len(pat) <= 3 {
				if strings.HasSuffix(trimmedLine, pat) {
					*lastPromptMatchTime = time.Now()
					break
				}
			} else if strings.HasSuffix(trimmedLine, pat) || strings.Contains(trimmedLine, pat) {
				*lastPromptMatchTime = time.Now()
				break
			}
		}
	}
}

// generateID returns a random 4-char hex string (2 random bytes).
func generateID() (string, error) {
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// drawSessionID is a variable only so a test can make the draw land on a used id.
var drawSessionID = generateID

func (m *Manager) unusedSessionID() (string, error) {
	first, err := drawSessionID()
	if err != nil {
		return "", err
	}
	drawn, err := strconv.ParseUint(first, 16, 16)
	if err != nil {
		return "", err
	}
	for step := range 1 << 16 {
		id := fmt.Sprintf("%04x", (int(drawn)+step)%(1<<16))
		if !m.sessionIDHeld(id) && m.reserveSessionID(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("no unused session ID is left: every one has a session record, a session folder or a Claude Code transcript")
}

// Starts running side by side have no folder yet to show which id the other took.
func (m *Manager) reserveSessionID(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.issuedIDs[id] {
		return false
	}
	if m.issuedIDs == nil {
		m.issuedIDs = map[string]bool{}
	}
	m.issuedIDs[id] = true
	return true
}

// A reused id would write into the earlier session's folder, and Claude Code
// refuses to start where the transcript named from it exists.
func (m *Manager) sessionIDHeld(id string) bool {
	fullID := m.hostname + "-" + id
	if _, ok := m.store.Get(fullID); ok {
		return true
	}
	if _, err := os.Lstat(filepath.Join(m.dataDir, "sessions", fullID)); err == nil {
		return true
	}
	next := Session{FullID: fullID, BackendFamily: "claude-code",
		TmuxSession: "cs-" + strings.NewReplacer(".", "-", ":", "-").Replace(m.hostname) + "-" + id}
	return len(claudeTranscripts(conversationIDs(&next))) > 0
}

// ensureClaudeTUISetting writes {"tui":"default"} into <claudeDir>/settings.json,
// merging with any existing settings. This pins claude-code to the line-printing
// renderer so tmux scrollback and pipe-pane capture are not disrupted by the
// server-side tengu_pewter_brook alt-screen flag.
func ensureClaudeTUISetting(claudeDir string) error {
	if err := os.MkdirAll(claudeDir, 0755); err != nil {
		return err
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	real, settings, mode, err := toolsettings.ReadThroughLink(settingsPath)
	if err != nil {
		return fmt.Errorf("claude tui setting not set: %w", err)
	}
	if mode == 0 {
		mode = 0o600
	}
	if v, ok := settings["tui"]; ok && v == "default" {
		return nil // already set, nothing to do
	}
	settings["tui"] = "default"
	return toolsettings.Write(real, settings, mode)
}

// projectPolicyFor returns the per-project policy for dir, or nil when the
// project is not registered or has no policy.
func (m *Manager) projectPolicyFor(dir string) *config.ProjectPolicy {
	if m.cfg == nil || dir == "" {
		return nil
	}
	for _, entry := range m.cfg.Projects {
		if entry.Dir == dir {
			return entry.Policy
		}
	}
	return nil
}
