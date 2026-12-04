package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
	"github.com/dmz006/datawatch/internal/session/runproof"
	"github.com/dmz006/datawatch/internal/statuslog"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

// lockFileName is the sidecar advisory-lock file used by flockAcquire.
// A sidecar avoids locking the file being written (which secfile.WriteFile
// replaces via atomic rename, breaking any lock held on the old inode).
const lockFileName = "sessions.json.lock"

// UIPromptInfo describes a recognised interstitial UI prompt (see
// interstitial_prompt.go) that is on a session's pane while the daemon
// blocks the session on it and owns its dismissal. The detection-only
// phase sets this and records nothing else: DismissAttempts is 0 and
// LastKeyAt is nil until the follow-up phase actually sends a key.
type UIPromptInfo struct {
	Kind InterstitialKind `json:"kind"`
	// Since is when the prompt was first recognised on this occurrence.
	Since time.Time `json:"since"`
	// SelectedOption is the option row the cursor would confirm with Enter
	// ("" when the cursor row cannot be read).
	SelectedOption string `json:"selected_option,omitempty"`
	// DismissAttempts counts safe dismiss keys sent for this occurrence.
	// The detection-only phase never sends a key, so this is 0.
	DismissAttempts int `json:"dismiss_attempts"`
	// LastKeyAt is when the last dismiss key was sent, if any.
	LastKeyAt *time.Time `json:"last_key_at,omitempty"`
	// QuestionID is the id of the open question the daemon raised for this
	// occurrence when its dismiss rules could not clear it (UI prompt
	// escalation). "" until the escalation fires successfully — when the
	// question channel was off or the raise failed the daemon fell back to
	// its one alert and this stays empty.
	QuestionID string `json:"question_id,omitempty"`
}

// State represents the lifecycle state of a claude-code session.
type State string

const (
	StateRunning      State = "running"
	StateWaitingInput State = "waiting_input"
	StateComplete     State = "complete"
	StateFailed       State = "failed"
	StateKilled       State = "killed"
	StateRateLimited  State = "rate_limited"
	// StateStalled — the record is open but the process has died, or the print
	// session's process is alive yet silent beyond the window. It is NOT
	// terminal (IsTerminal is false): when activity resumes the session returns
	// to StateRunning, and it must never be counted as waiting-for-input in any
	// counter or alert (waiting-input handling gates on StateWaitingInput
	// explicitly and excludes it). It is not in the set Restart accepts either —
	// a stalled session resumes via back-to-running, not relaunch.
	StateStalled State = "stalled"
)

// IsTerminal reports whether the session has finished for good: complete,
// failed or killed. This is the same set RestartSession accepts. A
// rate_limited session is paused, not finished, so it is not terminal.
// StateStalled is also non-terminal: the record is still resumable — output
// (or a state override) returns it to StateRunning, so every site that keys
// off !IsTerminal keeps treating a stalled session as live.
func (s State) IsTerminal() bool {
	switch s {
	case StateComplete, StateFailed, StateKilled:
		return true
	}
	return false
}

// KnownStates lists every session lifecycle state.
func KnownStates() []State {
	return []State{StateRunning, StateWaitingInput, StateStalled, StateComplete, StateFailed, StateKilled, StateRateLimited}
}

// Session holds metadata about a single claude-code session.
type Session struct {
	// DeliveryExtension is the pi extension this launch loads, set by the
	// pre-launch hook when it wired the session for requests. Never stored.
	DeliveryExtension string `json:"-"`

	ID          string    `json:"id"`             // 4-char hex
	FullID      string    `json:"full_id"`        // hostname-id
	Name        string    `json:"name,omitempty"` // optional human-readable name
	Task        string    `json:"task"`           // original task description
	ProjectDir  string    `json:"project_dir"`    // working directory for claude-code
	TmuxSession string    `json:"tmux_session"`   // tmux session name
	LogFile     string    `json:"log_file"`       // path to output log
	State       State     `json:"state"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Hostname    string    `json:"hostname"`
	GroupID     string    `json:"group_id"`
	// BackendFamily (v7.0.0-alpha.27 — renamed from LLMBackend) — the
	// backend FAMILY this session runs in: "claude-code", "ollama",
	// "opencode", "openwebui", "opencode-acp". Used by lifecycle/cleanup/
	// output-mode logic that needs the family classifier (not a specific
	// LLM entry). LLMRef (below) is the orthogonal v7 entry name.
	//
	// Migration note: legacy stored sessions use the JSON tag "llm_backend".
	// UnmarshalJSON in this package accepts both "backend_family" (current)
	// and "llm_backend" (legacy) so existing sessions/*.json load cleanly.
	BackendFamily string `json:"backend_family,omitempty"`
	// LLMRef (v7.0.0-alpha.21) — name of the v7 LLM registry entry
	// the session was launched against (resolves Kind + compute targets).
	// Empty when the session was started via the legacy v6 backend path
	// or before the v7 unified model existed.
	LLMRef string `json:"llm_ref,omitempty"`
	// ComputeNodeRef (v7.0.0-alpha.21) — name of the v7 ComputeNode
	// registry entry hosting the LLM (or session backend) for this run.
	// Empty for legacy sessions and for kinds that don't bind to a node
	// (e.g. claude-code on local host).
	ComputeNodeRef string `json:"compute_node_ref,omitempty"`
	// LaunchRole, LaunchKind and LaunchStage record the placement facts a
	// session was launched with. Optional: records written before these
	// fields existed load with empty values. Recorded by
	// Manager.SetLaunchFacts; Start and Restart do not read them yet.
	LaunchRole  string `json:"launch_role,omitempty"`
	LaunchKind  string `json:"launch_kind,omitempty"`
	LaunchStage string `json:"launch_stage,omitempty"`
	// Priority orders this session's calls in the capacity wait queue (higher
	// first; default 0). Same shape as autonomous.PRD.Priority.
	Priority int `json:"priority,omitempty"`
	// PendingInput is set when the session is waiting for user input
	PendingInput string `json:"pending_input,omitempty"`
	// LastPrompt is the last prompt text that triggered waiting_input
	LastPrompt string `json:"last_prompt,omitempty"`
	// PromptContext holds non-empty screen lines surrounding the detected prompt,
	// giving context about what the prompt is asking the user to confirm/decide.
	PromptContext string `json:"prompt_context,omitempty"`
	// UIPrompt is set while a recognised interstitial UI prompt (the
	// auto-compact nudge family, interstitial_prompt.go) is on the pane and
	// the daemon has parked the session on it for its own dismissal. Nil for
	// every session that is not blocked on one — the field is omitempty, so
	// stored and REST serialisation of such sessions is byte-identical to
	// pre-field sessions.
	UIPrompt *UIPromptInfo `json:"ui_prompt,omitempty"`
	// RateLimitResetAt is set when the session is in rate_limited state.
	// The daemon will retry automatically after this time.
	RateLimitResetAt *time.Time        `json:"rate_limit_reset_at,omitempty"`
	TrackingDir      string            `json:"tracking_dir"`            // path to session git folder
	ConsoleCols      int               `json:"console_cols,omitempty"`  // tmux terminal width
	ConsoleRows      int               `json:"console_rows,omitempty"`  // tmux terminal height
	InputCount       int               `json:"input_count,omitempty"`   // number of inputs/prompts sent
	LastInput        string            `json:"last_input,omitempty"`    // last input sent (for alert logging, truncated)
	OutputMode       string            `json:"output_mode,omitempty"`   // "terminal" or "log" — controls web display
	InputMode        string            `json:"input_mode,omitempty"`    // "tmux" or "none" — controls input bar visibility
	ChannelReady     bool              `json:"channel_ready,omitempty"` // true when MCP channel is connected
	ChannelPort      int               `json:"channel_port,omitempty"`  // per-session MCP channel HTTP port
	ThreadIDs        map[string]string `json:"thread_ids,omitempty"`    // per-backend thread IDs for threaded messaging
	Profile          string            `json:"profile,omitempty"`       // named profile used to launch this session
	// WorkerProfile is the worker profile this session was started with
	// (nil when the session was launched without one). Retained on the
	// record so restart/resume re-applies the same profile and the launch
	// hook can read the session's MCP selection; it is what keeps a
	// profiled (e.g. lean) session on its profile across restarts.
	WorkerProfile *workerprofile.WorkerProfile `json:"worker_profile,omitempty"`
	// AppliedFields records, per worker-profile field (mcp, tools, skills,
	// context, model, effort), what the launch backend actually did with it
	// at start time (workerprofile.RecordApplied). Set from
	// StartOptions.WorkerProfile for backends that implement the duck-typed
	// `RecordApplied(workerprofile.WorkerProfile)` optional interface; empty
	// when the session was started without a worker profile, or on backends
	// (such as Claude Code) that apply the profile in their own launch path.
	AppliedFields []workerprofile.FieldOutcome `json:"applied_fields,omitempty"`
	FallbackOf    string                       `json:"fallback_of,omitempty"` // session ID this is a fallback for
	// ProfileFallbackReason is set when the launch's worker profile could not
	// be applied and the session started with no profile instead: the apply
	// error text. Empty when the profile applied or no profile was requested.
	ProfileFallbackReason string `json:"profile_fallback_reason,omitempty"`
	// LastResponse holds the short LLM summary (or raw tmux capture when no
	// summarizer is configured), captured on running→waiting_input transitions.
	// Used for /copy, push alerts, mobile notifications, and Android Auto.
	LastResponse string `json:"last_response,omitempty"`
	// LastSummaryLong holds the detailed narrative summary generated by the
	// dual-summary pipeline when a summarizer LLM is configured. Empty when
	// the summarizer is disabled or the model did not return a LONG section.
	LastSummaryLong string `json:"last_summary_long,omitempty"`
	// SummaryGeneratedAt is stamped each time the dual-summary LLM pipeline
	// successfully writes LastResponse/LastSummaryLong. Used by the PWA to
	// display "AI summary Xm ago" on session cards and detect stale/missing runs.
	SummaryGeneratedAt time.Time `json:"summary_generated_at,omitempty"`
	// SummaryLogOffset is the byte offset in the raw log file at the time
	// the last summary was generated. OutputSince uses it so each new
	// summary only processes output written after the previous one — not
	// the entire session history.
	SummaryLogOffset int64 `json:"summary_log_offset,omitempty"`
	// AgentID is set when this session lives inside a parent-spawned
	// worker container (F10 sprint 3.6). The session API forwards
	// reads/writes for these sessions through /api/proxy/agent/{id}/...
	// so the parent UI sees one coherent session list. Empty for
	// sessions running directly on this host.
	AgentID string `json:"agent_id,omitempty"`

	// ChromeEnabled (GH#172 D66) — true when this session was started
	// with --chrome (claude-code's browser automation via Chrome
	// DevTools Protocol). Set once at creation from StartOptions.Chrome
	// and never changes afterward, same lifecycle as the backend's own
	// private chrome *bool (internal/llm/claudecode/backend.go) — this
	// field just makes that same decision visible/persisted on the
	// Session record instead of living only inside the backend object,
	// which has no getter and isn't part of the serialized session.
	ChromeEnabled bool `json:"chrome_enabled,omitempty"`

	// ParentID (BL347) — FullID of the session that spawned this one via the
	// MCP start_session tool or REST API. Empty for root sessions. Used to build
	// the session lineage tree in the web UI and messaging list views.
	// Never mutated after creation.
	ParentID string `json:"parent_id,omitempty"`

	// ScheduleName (GH#204 Phase 1) — the name of the schedule entry that
	// SPAWNED this session. Set server-side at spawn time from the
	// originating DeferredSession (which carried it in via AddSpawn) or the
	// ScheduledCommand itself — never self-reported by the job. Persisted
	// with the session so a later result panel can group results per
	// schedule_name, and so `memory_recall`-style lookups can find which
	// scheduled job produced a given run. Empty for sessions not spawned
	// by a schedule.
	ScheduleName string `json:"schedule_name,omitempty"`

	// KillChildren (BL347) — when true, killing THIS session also kills all
	// sessions whose ParentID equals this session's FullID (direct children only).
	// Default false: children survive the parent and are shown as orphaned
	// in the tree with the parent marked complete/killed.
	KillChildren bool `json:"kill_children,omitempty"`

	// KillChildrenRecursive (BL351) — like KillChildren but propagates the
	// cascade all the way down the lineage tree, killing grandchildren and
	// deeper descendants regardless of their own KillChildren settings.
	KillChildrenRecursive bool `json:"kill_children_recursive,omitempty"`

	// DiffSummary (BL10) holds the post-session git diff shortstat
	// (files changed, +ins/-del). Populated after PostSessionCommit
	// when project_dir is a git repo. Empty when session.auto_git_commit
	// is disabled or the project_dir is not a git repo.
	DiffSummary string `json:"diff_summary,omitempty"`

	// CommitSHA holds the sha of the deterministic commit made when the
	// session signalled done (the post-session commit that DiffSummary
	// describes). Empty when there was nothing to commit.
	CommitSHA string `json:"commit_sha,omitempty"`

	// StagingSkipped holds the candidate files the completion commit did
	// not stage and why (the last staging pass of the session's git).
	// Empty when nothing was skipped or there was no commit.
	StagingSkipped []StagingSkip `json:"staging_skipped,omitempty"`

	// CompletionSummary holds the one-line summary the worker gave when
	// the session signalled done. Empty if the worker didn't provide one.
	CompletionSummary string `json:"completion_summary,omitempty"`

	// TokensIn / TokensOut / EstCostUSD (BL6) — running totals across
	// a session. Updated by per-backend usage parsers (initially
	// claude-code; other backends start at 0). EstCostUSD is computed
	// from per-backend rates in cost.go.
	TokensIn   int     `json:"tokens_in,omitempty"`
	TokensOut  int     `json:"tokens_out,omitempty"`
	EstCostUSD float64 `json:"est_cost_usd,omitempty"`

	// v9.0.8 — usage-tracker checkpoints, persisted so a daemon restart
	// doesn't re-report a session's entire historical usage on top of
	// what's already in TokensIn/TokensOut above. Before this field
	// existed, the "how much have I already counted" state lived only
	// in an in-memory sync.Map (claude_usage.go/aider_usage.go's
	// *UsageLinesRead, opencode_usage.go/goose_usage.go's *LastTotals) —
	// a fresh process meant a fresh, empty map, so the very next scan
	// tick re-read/re-diffed from zero and re-added the session's WHOLE
	// lifetime usage on top of the already-persisted total. A session
	// that lived through N restarts had its real usage multiplied by
	// roughly N+1. Found live: a claude-code session reporting 4.3B
	// output tokens / $64,532 that had never plausibly spent that much.
	// UsageLinesRead is used by claude-code (JSONL transcript lines) and
	// aider (tmux pane-log lines) — mutually exclusive per session via
	// BackendFamily, safe to share one field. UsageLastIn/UsageLastOut
	// are used by opencode and goose (each poll a lifetime-cumulative
	// total, not a per-tick delta) — also mutually exclusive, safe to
	// share.
	UsageLinesRead int `json:"usage_lines_read,omitempty"`
	UsageLastIn    int `json:"usage_last_in,omitempty"`
	UsageLastOut   int `json:"usage_last_out,omitempty"`

	// Cache and tool-call totals read from the claude-code transcript.
	// They feed the spend ledger; TokensIn stays the non-cache input.
	CacheReadTokens     int `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
	ToolCalls           int `json:"tool_calls,omitempty"`
	// ToolSeconds is the total time spent inside tool calls, from each
	// tool_use to its tool_result. Parallel calls overlap, so it can exceed
	// the session's wall time. Subagent tool time is included.
	ToolSeconds float64 `json:"tool_seconds,omitempty"`

	// Subagent share of the totals above. A Claude Code subagent has no
	// session record, so its usage is recorded under the parent session: it
	// is already included in TokensIn, TokensOut, the cache totals and
	// ToolCalls, and these fields say how much of that came from subagents.
	// SubagentLinesRead is the persisted per-transcript checkpoint (agent id
	// to lines counted) so a restart never counts a line twice.
	SubagentTokensIn  int            `json:"subagent_tokens_in,omitempty"`
	SubagentTokensOut int            `json:"subagent_tokens_out,omitempty"`
	SubagentToolCalls int            `json:"subagent_tool_calls,omitempty"`
	SubagentLinesRead map[string]int `json:"subagent_lines_read,omitempty"`

	// IdleSeconds is the closed waiting_input time; IdleSince is set while
	// the session is waiting for input (see active_time.go).
	IdleSeconds float64    `json:"idle_seconds,omitempty"`
	IdleSince   *time.Time `json:"idle_since,omitempty"`

	// Effort (BL41) is an operator-supplied hint about thoroughness.
	// One of "quick", "normal", "thorough". Empty defaults to
	// session.default_effort (config). For claude-code it sets the --effort
	// flag (quick=low, normal=medium, thorough=high) only when EffortNamed
	// and no other level was named (ClaudeEffort, or the worker profile's
	// effort).
	Effort string `json:"effort,omitempty"`

	// EffortNamed says Effort was chosen, by the start request or by a
	// configured default other than the built-in "normal", so a restart
	// sets --effort from it. False means the built-in default filled it in.
	EffortNamed bool `json:"effort_named,omitempty"`

	// PermissionMode is the claude permission mode the start named; a restart
	// runs in it. Empty = the mode configured when the daemon started.
	PermissionMode string `json:"permission_mode,omitempty"`

	// AwaitingInputAfterRelaunch is set by a restart or a resume and cleared by
	// the next input. Until then a completion marker on screen may be replayed
	// history, so it never proves this run finished (see finished_idle.go).
	AwaitingInputAfterRelaunch bool `json:"awaiting_input_after_relaunch,omitempty"`

	// ClaudeEffort is the claude --effort level the start request named,
	// kept so a restart runs at it. Empty when the request named none.
	ClaudeEffort string `json:"claude_effort,omitempty"`

	// EphemeralWorkspace (v5.26.26) marks ProjectDir as daemon-owned —
	// created by handleStartSession's project_profile clone path under
	// <data_dir>/workspaces/. When set, Manager.Delete reaps the
	// directory after killing the session. Operator-supplied
	// project_dirs are never reaped (flag is false by default).
	EphemeralWorkspace bool `json:"ephemeral_workspace,omitempty"`

	// ScrubTmuxEnv records that the pane shell was told to unset TMUX and
	// TMUX_TMPDIR before launching the LLM (see scrubTmuxEnvCommand); a
	// restart re-applies it to the new pane shell.
	ScrubTmuxEnv bool `json:"scrub_tmux_env,omitempty"`

	// OverSessionCap is how far over session.max_sessions this session was
	// when an operator start went into the operator allowance (1 = one over).
	// Zero for every start within the cap.
	OverSessionCap int `json:"over_session_cap,omitempty"`

	// CeilingPath records which memory-ceiling mechanism the worker pane
	// used: "scope" (systemd user scope), "watchdog" (/proc watchdog) or
	// "none". Empty for sessions that are not worker panes.
	CeilingPath string `json:"ceiling_path,omitempty"`
	// CeilingMB is the resolved memory ceiling in MB (0 when none).
	CeilingMB int `json:"ceiling_mb,omitempty"`

	// LastChannelEventAt (BL266 v6.11.24) — wall time of the last channel
	// event (ACP/MCP message, chat_message, structured status, or
	// significant tmux pane change). Used by the channel-state watcher
	// to flip Running → WaitingInput after a configurable gap, and by
	// the PWA to render a "stale comms" indicator after ~2 s of silence
	// without changing state. Zero value = no events yet.
	LastChannelEventAt time.Time `json:"last_channel_event_at,omitempty"`

	// Skills (BL255 v6.7.0) — names of synced skills to inject into
	// <ProjectDir>/.datawatch/skills/<name>/ at session start (option C
	// of the BL255 design). Lifecycle hooks live in cmd/datawatch/main.go
	// (parallels the BL219 GitignoreCheckOnStart/CleanupArtifactsOnEnd
	// pattern). Option D — `skill_load` MCP tool — is always available
	// regardless of this field. Inherited from PRD.Skills when the
	// session is spawned by an automaton; settable directly via
	// /api/sessions/start for operator-launched sessions.
	Skills []string `json:"skills,omitempty"`

	// OneShot — when true, a DATAWATCH_COMPLETE: marker in the pane output
	// transitions the session to StateComplete (terminal). When false
	// (default for interactive sessions), the same marker transitions to
	// StateWaitingInput so the operator can continue sending input. Autonomous
	// task runs (PRD executors, agent spawns) set this to true so the session
	// self-terminates after the task is done.
	OneShot bool `json:"one_shot,omitempty"`

	// Git — when true, the session owns git activity in its project dir:
	// Start runs `git init` (if needed) + the pre-session snapshot commit +
	// the pre-checkpoint tag, and commitOnCompletion is allowed to run its
	// completion commit. Default false: no git init, no snapshot, no
	// completion commit. Persisted so the monitor/reaper/restart paths,
	// which only have the stored Session, see the same decision.
	Git bool `json:"git,omitempty"`

	// TaskDeliveredAt — when Task was first typed into a OneShot session by
	// handleChannelReady. Set once, before the send (cleared again only if
	// the send fails), so the channel bridge's 60 s ready heartbeat can
	// never re-paste the task. Persisted, not in-memory: the heartbeat
	// exists precisely to survive daemon restarts, and an in-memory guard
	// would re-paste once after every restart (sessions 348b/258d,
	// 2026-10-14). Nil = not delivered yet.
	TaskDeliveredAt *time.Time `json:"task_delivered_at,omitempty"`

	// TaskDeliveryUnverified is true from the delivery claim (TaskDeliveredAt,
	// saved before anything is typed) until the task is seen to have reached
	// the session. A record still carrying it after a restart proves nothing
	// about delivery; the boot resume checks the screen. Records written before
	// this field read as verified, so an upgrade never retypes a task.
	TaskDeliveryUnverified bool `json:"task_delivery_unverified,omitempty"`

	// TaskVerifiedAt is when a claimed delivery was seen to have reached the
	// session. Nil while no claim has been verified.
	TaskVerifiedAt *time.Time `json:"task_verified_at,omitempty"`

	// LaunchLogStart — the size of the output log when this launch began. A
	// restart appends to the same log; what is before this belongs to an
	// earlier launch.
	LaunchLogStart int64 `json:"launch_log_start,omitempty"`

	// DaemonDeliversTask — true when the launch left the task off the command
	// line, so the daemon itself types it once the input box is ready (the
	// channel-enabled claude-code launch). For such a session a ready channel
	// or a running agent process proves nothing about the task: it counts as
	// started only once the task is delivered (AgentStarted). Persisted so a
	// restarted daemon judges the session the same way.
	DaemonDeliversTask bool `json:"daemon_delivers_task,omitempty"`

	// StartupDecline is a start-up dialog datawatch declined on this launch,
	// recorded only when the live screen showed a dialog with its footer and
	// numbered choices at the bottom. Dropped when the agent is seen past it,
	// and on a restart.
	StartupDecline *StartupDecline `json:"startup_decline,omitempty"`

	// LaunchInputSent is true once datawatch has sent this launch anything
	// but start-up dialog answers. A restart clears it.
	LaunchInputSent bool `json:"launch_input_sent,omitempty"`

	// LaunchFailure says why the launch failed: the agent left at a dialog
	// datawatch declined, before it was given anything. A session carrying it
	// is failed and is not completed or revived. Empty otherwise; a restart
	// clears it.
	LaunchFailure string `json:"launch_failure,omitempty"`

	// PlatformContextDelivered — true once the platform context text has been
	// prepended to this session's first prompt (first_prompt delivery modes).
	// Persisted so a relaunch or restart never prepends it a second time.
	PlatformContextDelivered bool `json:"platform_context_delivered,omitempty"`

	// PlatformContextLocalFile — true when the platform context block was
	// written to the untracked CLAUDE.local.md in the project directory. False
	// when it was not written (disabled, refused, or no project dir), so the
	// caller can fall back to another delivery channel.
	PlatformContextLocalFile bool `json:"platform_context_local_file,omitempty"`

	// RTKInstructionsDelivered — true when the RTK instructions block was put
	// in place for this session: in the untracked CLAUDE.local.md by default,
	// or in the tracked rules file when rtk.write_rules_files is on. False when
	// RTK is disabled or the write failed. Persisted like PlatformContextLocalFile.
	RTKInstructionsDelivered bool `json:"rtk_instructions_delivered,omitempty"`

	// PRDID, TaskID, and StoryID link this session to the autonomous executor
	// that spawned it. Set by the autonomousSpawn function in main.go so the
	// PWA detail view can filter sessions by PRD and display the active task.
	// StoryID added BL385 Phase 4 for memory scope routing.
	PRDID string `json:"prd_id,omitempty"`
	// AutomatonID and SpendRole attribute the session's spend in the spend
	// ledger. TaskID (above) is the owning task.
	AutomatonID string `json:"automaton_id,omitempty"`
	SpendRole   string `json:"spend_role,omitempty"`
	// ModelUse is the automated work (plan, task, check) this session was
	// started for: by the daemon, a schedule, a pipeline or an agent. Empty for
	// an operator's own session and for one that runs only a command.
	ModelUse string `json:"model_use,omitempty"`
	// SpendProject is the project a supervisor session belongs to.
	SpendProject string `json:"spend_project,omitempty"`
	TaskID       string `json:"task_id,omitempty"`
	StoryID      string `json:"story_id,omitempty"`
	// TaskTitle is the bare autonomous task title (no "autonomous:" prefix),
	// so the completion commit can use it without parsing Name.
	TaskTitle string `json:"task_title,omitempty"`

	// Tags (BL461) are the IDs of the managed tags this session carries
	// itself. Persisted with the record so they survive a daemon restart.
	// The tags a session inherits from the Automaton that spawned it are
	// never stored here; Manager.InheritedTags computes them on read.
	Tags []string `json:"tags,omitempty"`

	// SystemTags are the tags the system writes for this session
	// (placement tags: where the task ran, which backend and model, which
	// lane or role it held, which project it served) — not operator-
	// selected tag IDs. They live in their own list so the machine-managed
	// tags never mix with the operator tags in Tags and so the PWA detail
	// view can group them separately. Replacing SystemTags (Manager.
	// SetSystemTags) never touches Tags, and vice versa. Empty/nil =
	// nothing placed, or the placement master switch is off.
	SystemTags []string `json:"system_tags,omitempty"`

	// WriteScope (auto-commit leak fix): the session's effective write
	// directories (PRD.WriteDirs or task ProjectDir override). Automatic
	// commits stage only files under these directories instead of the
	// historical `git add -A`-of-everything. Empty = stage only files
	// changed since the session (run) started, with a warning.
	WriteScope []string `json:"write_scope,omitempty"`

	// ValidateCommands: shell commands run in the project dir before a
	// one-shot's completion commit. Any failure blocks the commit. Required
	// for auto-commit of ad-hoc one-shots (sessions without a PRD).
	ValidateCommands []string `json:"validate_commands,omitempty"`

	// ValidationResult records the validation gate outcome: "passed",
	// "failed: ..." or "unvalidated: ...". Empty = gate not reached.
	ValidationResult string `json:"validation_result,omitempty"`

	// PushState records the push-on-complete outcome for a one-shot's
	// completion commit: "pushed" or "not_pushed". Empty = no push was
	// attempted (policy "never", nothing committed, or a PRD task session
	// whose push the autonomous executor handles).
	PushState string `json:"push_state,omitempty"`

	// PushWarning holds the operator-visible reason a one-shot commit was
	// not pushed, in the form "not pushed: <reason>". Empty when the push
	// succeeded or was never attempted.
	PushWarning string `json:"push_warning,omitempty"`

	// PushedSHA holds the sha of the commit that reached the remote when
	// the one-shot's push succeeded. Empty when nothing was pushed.
	PushedSHA string `json:"pushed_sha,omitempty"`

	// SkipSnapshot: planning/judgment one-shot sessions must never stage or
	// commit the repo. When set, Start skips the pre-session snapshot commit
	// and commitOnCompletion skips the completion commit (and its checkpoint
	// tag). Task-execution sessions leave this false.
	SkipSnapshot bool `json:"skip_snapshot,omitempty"`

	// Subprocess — when true, Task is executed directly as a child process
	// via bash -c instead of through a Claude Code tmux session. Completion
	// is signaled by exit code (0 = StateComplete, non-zero = StateFailed),
	// not by DATAWATCH_COMPLETE: pane-scraping. No TUI rendering issues.
	// Set by schedule spawn --subprocess for pure shell tasks.
	Subprocess bool `json:"subprocess,omitempty"`

	// LSPLanguage (v8.7.0) — language server preset selected at session
	// creation. Keys match cfg.LSP.Servers entries ("go", "typescript", …).
	// Written to <projectDir>/opencode.json at launch for OpenCode backends.
	// Empty = no LSP configured. Claude Code does not use this field.
	LSPLanguage string `json:"lsp_language,omitempty"`

	// Model (v8.7.0) — LLM model selected at session creation, stored for
	// audit and re-launch. For claude-code: passed as --model flag.
	// For OpenCode: written to <projectDir>/opencode.json as "model".
	// Format: "provider/model" for OpenCode (e.g. "anthropic/claude-sonnet-5",
	// "ollama/llama3") or a bare model name for claude-code.
	Model string `json:"model,omitempty"`

	// OllamaURL (v8.7.1) — Ollama base URL for the session's compute node.
	// Set when an ollama/* model is selected with a non-local ComputeNodeRef.
	// Written to <projectDir>/opencode.json as provider.ollama.apiUrl at launch.
	OllamaURL string `json:"ollama_url,omitempty"`

	// NodeAddress — the address (scheme://host:port) of the compute node the
	// session was placed on, for pi-family and opencode sessions. Stored so a
	// resume or restart reuses the same host rather than re-resolving it.
	NodeAddress string `json:"node_address,omitempty"`

	// BL331 — federation peer that owns or originated this session via channel routing.
	OwnerPeer string `json:"owner_peer,omitempty"`

	// ClaudeAlive (BL355) — true when the AI process is alive in the tmux pane.
	// nil means not yet probed. False for a running/waiting-input session means zombie.
	ClaudeAlive *bool `json:"claude_alive,omitempty"`

	// OneTimeShell is set on a shell datawatch started to run one command
	// (one_time_shell.go).
	OneTimeShell *OneTimeShell `json:"one_time_shell,omitempty"`

	// RunToken is in the success line this session's pi or script launch
	// prints, so no line the run prints itself is read as that result.
	RunToken string `json:"run_token,omitempty"`
	// ScriptShell is set on a one-shot shell whose launch runs a configured
	// script (shell_backend.script_path).
	ScriptShell bool `json:"script_shell,omitempty"`

	// proof is why this record may read complete (completion.go). It is not
	// stored: a record that arrives complete keeps that.
	proof runproof.Proof

	// ResumeID is kept because the log of a resumed conversation is named from it.
	ResumeID string `json:"resume_id,omitempty"`

	// FailureExitCode (BL468) — exit code reported by the pi failure line
	// (zero = no failure reported). Set when a one-shot session transitions
	// to StateFailed on the pi launch wrapper's non-zero-exit
	// DATAWATCH_PI_FAILED marker; the terminal state plus this code carry
	// the exit status per the store's design (0 = complete, non-zero = failed).
	FailureExitCode int `json:"failure_exit_code,omitempty"`

	// EndedAt is the time the session ended. Written on every end path (kill,
	// natural complete or fail, gone-session finalise); the first end wins. Nil
	// while the session runs, so the field stays out of its JSON.
	EndedAt *time.Time `json:"ended_at,omitempty"`

	// EndNote is the short note kept with EndedAt: who ended the session and
	// why for a kill, how it exited for a natural end, or "process gone,
	// finalised" for a gone record. Empty while the session runs.
	EndNote string `json:"end_note,omitempty"`
	// LostInRestart: a restart ended it, so its record is not a result of its work.
	LostInRestart bool `json:"lost_in_restart,omitempty"`
	// TerminalLost: its terminal went while datawatch watched, before the run showed it was done.
	TerminalLost bool `json:"terminal_lost,omitempty"`
}

// UnmarshalJSON accepts both the v7.0.0-alpha.27 field name
// "backend_family" AND the legacy "llm_backend" so existing stored
// sessions/*.json from pre-alpha.27 daemons load cleanly. After load
// we always persist with the new name.
func (s *Session) UnmarshalJSON(data []byte) error {
	type alias Session
	aux := struct {
		*alias
		LegacyLLMBackend string `json:"llm_backend,omitempty"`
	}{alias: (*alias)(s)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if s.BackendFamily == "" && aux.LegacyLLMBackend != "" {
		s.BackendFamily = aux.LegacyLLMBackend
	}
	s.proof = runproof.FromSavedState(string(s.State))
	return nil
}

// EffortLevels enumerates the valid Session.Effort values.
var EffortLevels = []string{"quick", "normal", "thorough"}

// IsValidEffort reports whether s is a recognised effort level.
// Empty string is valid (means "use config default").
func IsValidEffort(s string) bool {
	if s == "" {
		return true
	}
	for _, v := range EffortLevels {
		if v == s {
			return true
		}
	}
	return false
}

// Store is a persistent JSON store for sessions.
type Store struct {
	mu       sync.RWMutex
	path     string
	lockPath string              // advisory lock sidecar file (sessions.json.lock)
	encKey   []byte              // nil = no encryption
	sessions map[string]*Session // key: full ID
	tagSigs  map[string]tagSig   // guarded by mu: PRDID/SystemTags last seen by Save, per full ID
	tagGen   atomic.Uint64       // system tag index generation (see tagGeneration)

	// Deferred persistence. Save/Delete/Mutate mark the store dirty and wake
	// one background writer, which writes at most once per flushInterval.
	// flushInterval <= 0 means write-through (every Save writes inline).
	flushInterval time.Duration // guarded by mu
	closed        bool          // guarded by mu; true after Close, writes go inline
	started       bool          // guarded by mu; writer goroutine launched
	dirty         atomic.Bool   // in-memory state not yet on disk
	writes        atomic.Int64  // completed file writes (observed by tests)
	writeMu       sync.Mutex    // serialises file writes (one temp file name)

	// Per-session record layout (store_records.go). records is fixed before
	// the store is shared; the id sets and scan flag are guarded by mu,
	// written and layoutReady by writeMu.
	records      bool
	dirtyIDs     map[string]struct{} // FullIDs to (re)write
	deletedIDs   map[string]struct{} // FullIDs whose record must go
	scan         bool                // a Mutate ran: compare every session to its last write
	written      map[string][32]byte // FullID -> hash of the last persisted JSON
	layoutReady  bool
	bytesWritten atomic.Int64 // record bytes handed to the file system
	recordWrites atomic.Int64 // record files written
	arc          archiveState // archive file and per-field cap (store_archive.go)

	// Optional usage history (uw-14). statusLog is nil unless SetStatusLog
	// attached a log; while one is attached, lastState holds each session's
	// last saved State. Both are guarded by mu.
	statusLog *statuslog.Log
	lastState map[string]State

	wake   chan struct{} // cap 1: "store went dirty"
	stopCh chan struct{}
	doneCh chan struct{}
}

// DefaultFlushInterval is how long the background writer coalesces changes
// before writing sessions.json. A variable so the package tests can run
// write-through; production never changes it.
var DefaultFlushInterval = time.Second

// StoreOption configures a Store at construction.
type StoreOption func(*Store)

// WithFlushInterval sets the write-coalescing interval. Zero or negative
// means write-through: every Save/Delete writes synchronously (tests).
func WithFlushInterval(d time.Duration) StoreOption {
	return func(s *Store) { s.flushInterval = d }
}

// NewStore creates a new Store backed by the file at path (no encryption).
// If the file does not exist, an empty store is created.
func NewStore(path string, opts ...StoreOption) (*Store, error) {
	return newStoreWithKey(path, nil, opts...)
}

// NewStoreEncrypted creates a Store with AES-256-GCM encryption at rest.
// key must be exactly 32 bytes (use config.DeriveKey to produce one).
func NewStoreEncrypted(path string, key []byte, opts ...StoreOption) (*Store, error) {
	return newStoreWithKey(path, key, opts...)
}

func newStoreWithKey(path string, key []byte, opts ...StoreOption) (*Store, error) {
	s := &Store{
		path:          path,
		lockPath:      filepath.Join(filepath.Dir(path), lockFileName),
		encKey:        key,
		sessions:      make(map[string]*Session),
		dirtyIDs:      make(map[string]struct{}),
		deletedIDs:    make(map[string]struct{}),
		written:       make(map[string][32]byte),
		flushInterval: DefaultFlushInterval,
		wake:          make(chan struct{}, 1),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}
	s.SetArchiveAfter(DefaultArchiveAfter)
	s.SetFieldCap(DefaultFieldCap)
	for _, o := range opts {
		o(s)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}

	// An existing record layout is authoritative; sessions.json is only read
	// when there is none (the old format, migrated below).
	if recordsLayoutPresent(s.recordsDir()) {
		if err := s.openRecords(); err != nil {
			return nil, err
		}
		s.mergeSessionDirsAndPersist(filepath.Dir(path))
		s.liveGuardRegister()
		return s, nil
	}

	data, err := secfile.ReadFile(path, key)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read store %s: %w", path, err)
	}
	if len(data) > 0 {
		var sessions []*Session
		if err := json.Unmarshal(data, &sessions); err != nil {
			// v6.15.1 (BL286) — operator post-mortem 2026-05-07: a non-
			// atomic write from a previous version left this file half-
			// flushed and the daemon crashed at startup. Recovery: walk
			// brace depth + string state, find the last fully-closed
			// top-level object, truncate there, append "]" to close the
			// array. Save the corrupted body to <path>.corrupted-<unix>
			// for forensics. Don't fail the daemon — the operator's
			// alternative is "manually edit JSON to boot the server".
			recovered, n, recErr := recoverSessionStore(data)
			if recErr != nil {
				return nil, fmt.Errorf("parse store %s: %w (recovery also failed: %v)", path, err, recErr)
			}
			ts := time.Now().Unix()
			corruptedPath := fmt.Sprintf("%s.corrupted-%d", path, ts)
			_ = os.WriteFile(corruptedPath, data, 0600)
			// BL463 — log to stderr, never stdout: in `datawatch mcp` (stdio)
			// mode stdout is the JSON-RPC protocol channel and any log line on
			// it corrupts the framing (detected by release-smoke §7r).
			fmt.Fprintf(os.Stderr, "[warn] sessions store %s was corrupted (likely a non-atomic write killed mid-flush in a pre-v6.15.1 daemon). Recovered %d sessions from JSON prefix; original body saved to %s.\n", path, n, corruptedPath)
			sessions = recovered
		}
		for _, sess := range sessions {
			s.sessions[sess.FullID] = sess
		}
	}

	// v6.15.1 (BL286) — operator: "shouldn't auto repair also look at
	// the sessions like it does for recovering orphaned sessions?". Yes.
	// After loading whatever the JSON file gave us (possibly recovered),
	// walk the per-session subdirectories under <data_dir>/sessions/<id>/
	// and merge any session.json that's missing from the in-memory map.
	// This catches the tail of sessions that got truncated past the JSON
	// recovery point — each session subdirectory carries the full record
	// independently. Runtime-only state (in-memory caches, WS subscriptions)
	// is lost on any daemon restart, so subdir merge captures everything
	// that was persistable in the first place.
	if added := s.mergeFromSessionDirs(filepath.Dir(path)); added > 0 {
		fmt.Fprintf(os.Stderr, "[recovery] merged %d session(s) from per-session subdirectories not present in sessions.json\n", added)
	}

	if err == nil {
		// An old-format file exists: move it to the record layout. On failure
		// the store keeps the old format and the file is left as it was.
		if merr := s.migrateToRecords(); merr != nil {
			s.records = false
			fmt.Fprintf(os.Stderr, "[warn] sessions store: record migration skipped, staying on %s: %v\n", path, merr)
		}
	} else {
		// No store yet: a new store starts in the record layout.
		s.records = true
		if len(s.sessions) > 0 { // recovered from per-session directories only
			for id := range s.sessions {
				s.dirtyIDs[id] = struct{}{}
			}
			s.dirty.Store(true)
			if ferr := s.flush(false); ferr != nil {
				fmt.Fprintf(os.Stderr, "[warn] sessions store flush: %v\n", ferr)
			}
		}
	}
	s.liveGuardRegister()
	return s, nil
}

// liveGuardRegister / liveGuardUnregister plug the leak guard (see
// store_leak_guard.go) into the store lifecycle. Production cost: one map
// entry per live store.
func (s *Store) liveGuardRegister() {
	liveStoreRegister(s, liveTestCreator())
}

func (s *Store) liveGuardUnregister() {
	liveStoreUnregister(s)
}

// mergeSessionDirsAndPersist is the per-session-directory merge for a store
// already in the record layout: sessions it adds are written at once.
func (s *Store) mergeSessionDirsAndPersist(dataDir string) {
	before := make(map[string]struct{}, len(s.sessions))
	for id := range s.sessions {
		before[id] = struct{}{}
	}
	added := s.mergeFromSessionDirs(dataDir)
	if added == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "[recovery] merged %d session(s) from per-session subdirectories not present in the session records\n", added)
	for id := range s.sessions {
		if _, ok := before[id]; !ok {
			s.dirtyIDs[id] = struct{}{}
		}
	}
	s.dirty.Store(true)
	if err := s.flush(false); err != nil {
		fmt.Fprintf(os.Stderr, "[warn] sessions store flush: %v\n", err)
	}
}

// mergeFromSessionDirs walks <dataDir>/sessions/<id>/session.json and
// adds any session not already in the in-memory map. Returns the count
// added. Best-effort: per-subdir parse failures are logged + skipped,
// not surfaced as a fatal error.
func (s *Store) mergeFromSessionDirs(dataDir string) int {
	sessRoot := filepath.Join(dataDir, "sessions")
	entries, err := os.ReadDir(sessRoot)
	if err != nil {
		return 0
	}
	added := 0
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		fullID := ent.Name()
		if _, exists := s.sessions[fullID]; exists {
			continue
		}
		if s.IsArchived(fullID) { // archived on purpose, not lost
			continue
		}
		metaPath := filepath.Join(sessRoot, fullID, "session.json")
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue // missing or unreadable — skip silently
		}
		var sess Session
		if err := json.Unmarshal(raw, &sess); err != nil {
			fmt.Fprintf(os.Stderr, "[recovery] skipping %s: parse %s: %v\n", fullID, metaPath, err)
			continue
		}
		if sess.FullID == "" {
			sess.FullID = fullID
		}
		fillOutputPaths(&sess, dataDir, filepath.Join(sessRoot, fullID))
		s.sessions[sess.FullID] = &sess
		added++
	}
	return added
}

// recoverSessionStore walks corrupted JSON-array body; returns parsed
// sessions from the prefix that ends at the last fully-closed top-level
// object. Used only at boot when json.Unmarshal fails on the raw body.
func recoverSessionStore(data []byte) ([]*Session, int, error) {
	depth := 0
	inString := false
	escape := false
	sawOpenArray := false
	lastCompleteEnd := 0
	for i, b := range data {
		ch := rune(b)
		if escape {
			escape = false
			continue
		}
		if ch == '\\' && inString {
			escape = true
			continue
		}
		if ch == '"' {
			inString = !inString
			continue
		}
		if inString {
			continue
		}
		if ch == '[' && depth == 0 && !sawOpenArray {
			sawOpenArray = true
			continue
		}
		if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				j := i + 1
				for j < len(data) {
					c := data[j]
					if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
						j++
					} else {
						break
					}
				}
				lastCompleteEnd = j
			}
		}
	}
	if lastCompleteEnd == 0 || !sawOpenArray {
		return nil, 0, fmt.Errorf("no complete session objects found")
	}
	prefix := strings.TrimRight(string(data[:lastCompleteEnd]), " \t\n\r,")
	repaired := prefix + "\n]\n"
	var sessions []*Session
	if err := json.Unmarshal([]byte(repaired), &sessions); err != nil {
		return nil, 0, err
	}
	return sessions, len(sessions), nil
}

// SetStatusLog attaches or detaches the optional session-status history
// log. While a log is attached, a save whose State differs from the
// session's last saved state appends one TypeStatus entry (level session,
// object the session's full ID, old and new state as the values) after the
// save succeeds; saving the same state appends nothing, and a failed save
// appends nothing and leaves the recorded state unchanged. A new session's
// first save has no last saved state to change, so it records nothing.
// A save that is only deferred to the background writer records the entry
// when Save returns, not when the write lands. A failed append never fails
// the save: the log's own gap entries mark what it could not write. With
// no log attached (the default), Save behaves exactly as before.
//
// Attaching while the store already holds sessions (a daemon restart loads
// the sessions from disk before the log is attached) fills lastState from
// the sessions the store already holds, so each one's first state change
// after the attach records old and new correctly instead of having nothing
// to change from. Detaching (nil) clears lastState so a later attach
// starts fresh.
func (s *Store) SetStatusLog(l *statuslog.Log) {
	s.mu.Lock()
	s.statusLog = l
	if l == nil {
		s.lastState = nil
	} else {
		if s.lastState == nil {
			s.lastState = map[string]State{}
		}
		for id, sess := range s.sessions {
			if sess != nil {
				s.lastState[id] = sess.State
			}
		}
	}
	s.mu.Unlock()
}

// Save stores or updates a session. The write to disk is deferred to the
// background writer (see SetFlushInterval); with a non-positive interval or
// after Close it happens before Save returns.
func (s *Store) Save(sess *Session) error {
	s.mu.Lock()
	if _, known := s.sessions[sess.FullID]; known {
		refuseUnproven(sess)
	} else if sess.State == StateComplete {
		sess.proof = runproof.FromSavedState(string(sess.State))
	}
	// Bump the tag generation only when the answer of the system tag index
	// could change: a new session, or a changed PRDID / SystemTags. Callers
	// often mutate the stored pointer in place, so the previous values are
	// kept in tagSigs rather than read back from s.sessions.
	if prev, ok := s.tagSigs[sess.FullID]; !ok || s.sessions[sess.FullID] == nil ||
		prev.prdID != sess.PRDID || !equalTagLists(prev.tags, sess.SystemTags) {
		if s.tagSigs == nil {
			s.tagSigs = map[string]tagSig{}
		}
		s.tagSigs[sess.FullID] = tagSig{prdID: sess.PRDID, tags: append([]string(nil), sess.SystemTags...)}
		s.tagGen.Add(1)
	}
	// When a history log is attached, remember whether this save changes
	// the session's last saved state. The previous value comes from
	// lastState, not from s.sessions, because callers often mutate the
	// stored pointer in place and the old state is gone by the time Save
	// runs. A session that has never been saved records nothing: there is
	// no change.
	var entry statuslog.Entry
	record := false
	if s.statusLog != nil {
		if old, ok := s.lastState[sess.FullID]; ok && old != sess.State {
			record = true
			entry = statuslog.Entry{
				Type:     statuslog.TypeStatus,
				Level:    statuslog.LevelSession,
				ObjectID: sess.FullID,
				OldValue: string(old),
				NewValue: string(sess.State),
			}
		}
	}
	sess.trackIdle(activeClock())
	s.sessions[sess.FullID] = sess
	s.markRecordDirtyLocked(sess.FullID)
	inline := s.markDirtyLocked()
	hlog := s.statusLog // captured under mu; Append must run unlocked
	s.mu.Unlock()
	err := error(nil)
	if inline {
		err = s.flush(false)
	}
	if err == nil && hlog != nil {
		if record {
			if _, aerr := hlog.Append(entry); aerr != nil {
				// The session save has already succeeded; a missing history
				// line must not undo it or block the caller. The log marks
				// its own losses as gap entries.
				fmt.Fprintf(os.Stderr, "[warn] session store: status history append: %v\n", aerr)
			}
		}
		s.mu.Lock()
		if s.lastState == nil {
			s.lastState = map[string]State{}
		}
		s.lastState[sess.FullID] = sess.State
		s.mu.Unlock()
	}
	return err
}

// Matches reports whether the stored session still satisfies keep, read under
// the store lock. A session the store no longer holds does not match.
func (s *Store) Matches(fullID string, keep func(State, time.Time) bool) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.sessions[fullID]
	return ok && keep(sess.State, sess.UpdatedAt)
}

// writeFields runs fn with the write lock held and marks nothing dirty: the
// caller saves the changed session next. fn must not call the store.
func (s *Store) writeFields(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// Mutate runs fn with the store's write lock held. Session pointers are
// shared with the monitor goroutines, and the writer marshals them under
// the read lock, so a field write made outside it races with the marshal.
// Call Save after Mutate returns, not inside fn: Save takes the same lock.
// Mutate marks the store dirty, so the change reaches disk on the next
// flush even when no Save follows.
func (s *Store) Mutate(fn func()) {
	s.mu.Lock()
	fn()
	s.scan = s.records // fn may have touched any session
	s.markDirtyLocked()
	s.mu.Unlock()
}

// SetFlushInterval changes the write-coalescing interval. Zero or negative
// switches to write-through. Pending changes are flushed by the writer on
// its next cycle (or immediately by the next Save in write-through mode).
func (s *Store) SetFlushInterval(d time.Duration) {
	s.mu.Lock()
	s.flushInterval = d
	s.mu.Unlock()
}

// markDirtyLocked records an unwritten change and, in deferred mode, wakes
// the writer (starting it on first use so read-only users never spawn one).
// It reports whether the caller must write inline. Call with mu held.
func (s *Store) markDirtyLocked() (inline bool) {
	s.dirty.Store(true)
	if s.closed || s.flushInterval <= 0 {
		return true
	}
	if !s.started {
		s.started = true
		go s.writer()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return false
}

// writer is the single background goroutine. After a change wakes it, it
// waits one flush interval so a burst coalesces, then writes once.
func (s *Store) writer() {
	defer close(s.doneCh)
	for {
		select {
		case <-s.wake:
		case <-s.stopCh:
			return
		}
		s.mu.RLock()
		d := s.flushInterval
		s.mu.RUnlock()
		if d > 0 {
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-s.stopCh:
				t.Stop()
				return
			}
		}
		if err := s.flush(false); err != nil {
			fmt.Fprintf(os.Stderr, "[warn] sessions store flush: %v\n", err)
		}
		if d > 0 && s.dirty.Load() {
			// Write failed or was skipped (lock timeout): retry next cycle.
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
	}
}

// Snapshot returns a copy of sess taken under the read lock, for readers
// that must not race with Mutate (the copy is shallow; map fields are
// shared).
func (s *Store) Snapshot(sess *Session) Session {
	s.settle(sess)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return *sess
}

// SnapshotFiltered returns copies of the sessions keep selects by state and
// update time, plus the ID of every session held. One pass under the read
// lock: the cheap state / UpdatedAt check runs first and only the selected
// sessions are copied (shallow, like Snapshot), so a caller that needs a
// small slice of a large store never copies or marshals the rest.
func (s *Store) SnapshotFiltered(keep func(State, time.Time) bool) ([]*Session, map[string]struct{}) {
	s.settleAll()
	s.mu.RLock()
	defer s.mu.RUnlock()
	held := make(map[string]struct{}, len(s.sessions))
	var out []*Session
	for id, sess := range s.sessions {
		held[id] = struct{}{}
		if keep(sess.State, sess.UpdatedAt) {
			cp := *sess
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FullID < out[j].FullID })
	return out, held
}

// Get returns a session by full ID.
func (s *Store) Get(fullID string) (*Session, bool) {
	s.mu.RLock()
	sess, ok := s.sessions[fullID]
	s.mu.RUnlock()
	if ok {
		s.settle(sess)
	}
	return sess, ok
}

// settle refuses an unproven complete before anyone reads it through the
// store, also one written through a pointer and never saved.
func (s *Store) settle(sess *Session) {
	s.mu.RLock()
	refused := unproven(sess)
	s.mu.RUnlock()
	if !refused {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if refuseUnproven(sess) && s.sessions[sess.FullID] == sess {
		s.markRecordDirtyLocked(sess.FullID)
		s.markDirtyLocked()
	}
}

func (s *Store) settleAll() {
	s.mu.RLock()
	var found []*Session
	for _, sess := range s.sessions {
		if unproven(sess) {
			found = append(found, sess)
		}
	}
	s.mu.RUnlock()
	for _, sess := range found {
		s.settle(sess)
	}
}

// GetByShortID returns a session by its 4-char hex ID.
// Matches if the session FullID ends with the shortID (hostname-shortID format).
func (s *Store) GetByShortID(shortID string) (*Session, bool) {
	s.settleAll()
	s.mu.RLock()
	defer s.mu.RUnlock()
	shortID = strings.ToLower(shortID)
	for _, sess := range s.sessions {
		if sess.ID == shortID {
			return sess, true
		}
	}
	return nil, false
}

// List returns all sessions, unordered.
func (s *Store) List() []*Session {
	s.settleAll()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		out = append(out, sess)
	}
	// Map iteration order is random; a stable order keeps list responses
	// reproducible between calls.
	sort.Slice(out, func(i, j int) bool { return out[i].FullID < out[j].FullID })
	return out
}

// Delete removes a session from the store. Like Save, the write to disk is
// deferred to the background writer.
func (s *Store) Delete(fullID string) error {
	s.mu.Lock()
	delete(s.sessions, fullID)
	delete(s.tagSigs, fullID)
	s.tagGen.Add(1)
	s.markRecordDeletedLocked(fullID)
	inline := s.markDirtyLocked()
	s.mu.Unlock()
	if inline {
		return s.flush(false)
	}
	return nil
}

// tagSig is what the system tag index reads from a session.
type tagSig struct {
	prdID string
	tags  []string
}

func equalTagLists(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// tagGeneration is the system tag index generation: it changes whenever a
// session is added, removed, moved to or from the archive, or has its PRDID or
// SystemTags changed. The Manager cache is stale when its recorded value
// differs from this one.
func (s *Store) tagGeneration() uint64 { return s.tagGen.Load() }

// Flush synchronously writes the current in-memory session set to disk,
// waiting for any write the background writer has in progress. Callers
// that are about to read the file (or exit) use it so the file reflects
// the in-memory state.
func (s *Store) Flush() error {
	return s.flush(true)
}

// FlushIfDirty is Flush that skips the write when nothing changed since the
// last one.
func (s *Store) FlushIfDirty() error {
	return s.flush(false)
}

// Path is the store's backing file (diagnostics; tests name it in
// failures so the leaking store is unambiguous).
func (s *Store) Path() string { return s.path }

// WriterRunning reports whether the background flush may still fire for
// this store (constructed, writer started, not yet Closed). Tests use it
// to fail the offending test by name instead of blaming a bystander.
func (s *Store) WriterRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.started && !s.closed
}

// IsClosed reports whether Close has run (idempotent; false before it).
func (s *Store) IsClosed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.closed
}

// Close flushes pending changes and stops the background writer. The store
// stays usable afterwards: later Saves write through synchronously.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	started := s.started
	s.mu.Unlock()
	close(s.stopCh)
	if started {
		<-s.doneCh
	}
	s.arc.wg.Wait()
	err := s.flush(false)
	s.liveGuardUnregister()
	return err
}

// flush writes the store to disk. force writes even when not dirty.
// The marshal happens under the read lock only (session pointers are
// shared with Mutate writers); the file write, flock and fsync happen
// outside the store lock so API calls never wait on the disk.
func (s *Store) flush(force bool) error {
	s.settleAll()
	if s.records {
		return s.flushRecords(force)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.dirty.Swap(false) && !force {
		return nil
	}
	s.mu.RLock()
	sessions := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	data, err := json.Marshal(sessions)
	s.mu.RUnlock()
	if err != nil {
		s.dirty.Store(true)
		return fmt.Errorf("marshal sessions: %w", err)
	}
	wrote, err := s.writeFile(data)
	if err != nil || !wrote {
		s.dirty.Store(true)
	}
	return err
}

// writeFile writes data to the store file under the cross-process flock.
//
// BL294 — an exclusive advisory flock on sessions.json.lock serialises
// concurrent writes from two Manager instances that briefly co-exist
// during the daemon re-exec path (capability elevation). The lock is
// held only for the duration of the atomic write (temp file in the same
// directory + rename, via secfile.WriteFile) and released immediately
// after. A 5-second timeout prevents deadlock: if the lock cannot be
// acquired within that window the write is skipped and reported as not
// written, so the caller keeps the store dirty and retries.
func (s *Store) writeFile(data []byte) (bool, error) {
	// flockAcquire returns (nil, nil) on timeout.
	lockFile, lockErr := flockAcquire(s.lockPath)
	if lockErr != nil {
		return false, fmt.Errorf("acquire sessions lock: %w", lockErr)
	}
	if lockFile == nil {
		return false, nil
	}
	defer flockRelease(lockFile)

	if err := secfile.WriteFile(s.path, data, 0644, s.encKey); err != nil {
		return false, fmt.Errorf("write sessions %s: %w", s.path, err)
	}
	s.writes.Add(1)
	return true, nil
}
