package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/agents"
	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/messaging"
	"github.com/dmz006/datawatch/internal/profile"
	"github.com/dmz006/datawatch/internal/proxy"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/stats"
	"github.com/dmz006/datawatch/internal/transcribe"
	"github.com/dmz006/datawatch/internal/wizard"
)

// PluginRegistry is the minimal interface the router needs from *plugins.Registry.
// Using an interface keeps the router package free of a hard dependency on plugins.
type PluginRegistry interface {
	CommCommandRoute(verb string) (method, route, plugin string, ok bool)
}

// Router dispatches incoming messages to the session manager
// and formats responses back to the messaging backend.
type Router struct {
	hostname      string
	groupID       string
	backend       messaging.Backend
	manager       *session.Manager
	tailLines     int
	wizardMgr     *wizard.Manager
	schedStore    *session.ScheduleStore
	exitHookStore *session.ExitHookStore // BL356
	alertStore    *alerts.Store
	cmdLib        *session.CmdLibrary
	// F10 sprint 2: read-only profile access over chat channels.
	projectStore *profile.ProjectStore
	clusterStore *profile.ClusterStore
	// F10 sprint 3: agent manager for "agent …" commands.
	agentMgr *agents.Manager
	// BL107 — wired via SetAgentAuditPath; consumed by agentAudit.
	agentAuditPath       string
	agentAuditCEF        bool
	version              string
	checkUpdate          func() string                          // optional func that returns latest version string
	restartFn            func()                                 // optional func to restart the daemon
	restartForceFn       func(force bool)                       // optional force-aware restart (the guard); preferred over restartFn
	reloadFn             func(subsystem string) (string, error) // v5.27.2 — subsystem hot-reload
	channelInfoFn        func() string                          // v5.27.10 — channel bridge introspection
	channelDiagnosticsFn func() string                          // BL362 — per-session bridge diagnostics
	statsFn              func() string                          // optional func returning system stats summary
	capacityFn           func() string                          // optional func returning the capacity ledger summary
	configureFn          func(key, value string) error          // optional func to set a config value
	workerProfileInForce WorkerProfileInForceFunc               // optional func reading the worker profile in force
	attemptCostStateFn   func() AttemptCostState                // optional func returning the stored attempt-cost settings
	// configAudit (BL110 extension) — the shared config-write audit sink
	// for the comm-channel configure path (surface "comm"); nil = the
	// configure path produces no audit record.
	configAudit *federation.ConfigAuditor
	chanTracker *stats.ChannelCounters  // per-channel message counters
	transcriber transcribe.Transcriber  // optional voice-to-text transcriber
	visioner    Visioner                // optional image-to-text describer (BL368)
	remote      *proxy.RemoteDispatcher // optional remote server dispatcher

	// Memory system — optional, nil when memory is disabled
	memoryRetriever MemoryRetriever
	defaultProject  string // default project dir for memory commands
	// Knowledge graph — optional, nil when memory is disabled
	knowledgeGraph KnowledgeGraphAPI
	// Pipeline executor — optional, nil when pipelines not configured
	pipelineExec PipelineExecutor

	// Sprint Sx2 — local REST loopback for the comm-parity commands
	// (cost / cooldown / stale / audit / rest). 0 disables the
	// loopback dispatch and the handlers report "REST loopback not
	// configured".
	webPort int

	// webToken is the bearer token the loopback presents to the REST
	// surface (server.token). Empty when the daemon has no token set.
	webToken string

	// BL244 — plugin-declared comm commands (Manifest v2.1).
	pluginReg PluginRegistry

	// cfg is the live daemon config. The "standard tasks" reply reads the
	// task-template settings from it; nil reports the shipped defaults.
	cfg *config.Config
}

// SetWebPort (Sx2) wires the local HTTP port so comm-parity handlers
// can proxy through the REST API.
func (r *Router) SetWebPort(port int) { r.webPort = port }

// SetConfig wires the live daemon config for the comm replies that read
// settings (the standard task list).
func (r *Router) SetConfig(cfg *config.Config) { r.cfg = cfg }

// SetWebToken wires the bearer token the loopback presents to the REST
// surface, so the comm-parity verbs reach a token-protected daemon.
func (r *Router) SetWebToken(token string) { r.webToken = token }

// BackendName returns the underlying backend's own Name() (e.g.
// "signal", "imap_mcp") — used by the notify_exclude config to filter
// which routers receive outbound notification broadcasts.
func (r *Router) BackendName() string { return r.backend.Name() }

// SetPluginRegistry (BL244) wires the plugin registry so plugin-declared
// comm commands are dispatched before the implicit-send fallback.
func (r *Router) SetPluginRegistry(reg PluginRegistry) { r.pluginReg = reg }

// NewRouter creates a new Router.
func NewRouter(hostname, groupID string, backend messaging.Backend, manager *session.Manager, tailLines int, wm *wizard.Manager) *Router {
	return &Router{
		hostname:  hostname,
		groupID:   groupID,
		backend:   backend,
		manager:   manager,
		tailLines: tailLines,
		wizardMgr: wm,
	}
}

// SetScheduleStore wires a schedule store into the router for the schedule command.
func (r *Router) SetScheduleStore(s *session.ScheduleStore) { r.schedStore = s }

// SetExitHookStore wires an exit hook store into the router for exit_hook commands (BL356).
func (r *Router) SetExitHookStore(s *session.ExitHookStore) { r.exitHookStore = s }

// SetAlertStore wires an alert store into the router for the alerts command and SendAlert.
func (r *Router) SetAlertStore(s *alerts.Store) { r.alertStore = s }

// SetCmdLibrary wires the saved command library into the router for alert quick-reply hints.
func (r *Router) SetCmdLibrary(l *session.CmdLibrary) { r.cmdLib = l }

// SetProjectStore wires the Project Profile store for "profile project …" commands.
func (r *Router) SetProjectStore(s *profile.ProjectStore) { r.projectStore = s }

// SetClusterStore wires the Cluster Profile store for "profile cluster …" commands.
func (r *Router) SetClusterStore(s *profile.ClusterStore) { r.clusterStore = s }

// SetVersion sets the version string reported by the version command.
func (r *Router) SetVersion(v string) { r.version = v }

// SetUpdateChecker sets an optional function that returns the latest available version.
func (r *Router) SetUpdateChecker(fn func() string) { r.checkUpdate = fn }

// SetRestartFunc sets an optional function that restarts the daemon.
func (r *Router) SetRestartFunc(fn func()) { r.restartFn = fn }

// SetRestartFuncForce wires the force-aware restart function (the restart
// guard). A comm `restart` refused for running work is retried with force only
// when its message carries the word force.
func (r *Router) SetRestartFuncForce(fn func(force bool)) { r.restartForceFn = fn }

// SetReloadFn (v5.27.2) wires the subsystem-aware hot reload entry
// so chat-channel `reload [subsystem]` can fire the same /api/reload
// handler the REST + CLI + MCP surfaces hit. The fn returns a one-line
// summary suitable for chat display.
func (r *Router) SetReloadFn(fn func(subsystem string) (string, error)) { r.reloadFn = fn }

// SetChannelInfoFn (v5.27.10) wires the channel-bridge introspection
// path so chat-channel `channel info` returns the same kind/path/stale
// summary the REST + CLI + MCP surfaces emit. fn returns a multi-line
// human-readable string ready for chat display.
func (r *Router) SetChannelInfoFn(fn func() string)        { r.channelInfoFn = fn }
func (r *Router) SetChannelDiagnosticsFn(fn func() string) { r.channelDiagnosticsFn = fn }

func (r *Router) handleChannelInfo() {
	if r.channelInfoFn == nil {
		r.send(fmt.Sprintf("[%s] Channel info not wired by this build.", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] %s", r.hostname, r.channelInfoFn()))
}

func (r *Router) handleChannelDiagnostics() {
	if r.channelDiagnosticsFn == nil {
		r.send(fmt.Sprintf("[%s] Channel diagnostics not wired by this build.", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] %s", r.hostname, r.channelDiagnosticsFn()))
}

func (r *Router) handleReload(cmd Command) {
	if r.reloadFn == nil {
		r.send(fmt.Sprintf("[%s] Reload not wired by this build.", r.hostname))
		return
	}
	sub := strings.TrimSpace(cmd.Text)
	out, err := r.reloadFn(sub)
	if err != nil {
		r.send(fmt.Sprintf("[%s] reload error: %v", r.hostname, err))
		return
	}
	if sub == "" {
		sub = "config"
	}
	r.send(fmt.Sprintf("[%s] reload %s: %s", r.hostname, sub, out))
}
func (r *Router) SetStatsFunc(fn func() string)                     { r.statsFn = fn }
func (r *Router) SetCapacityFunc(fn func() string)                  { r.capacityFn = fn }
func (r *Router) SetConfigureFunc(fn func(key, value string) error) { r.configureFn = fn }

// SetWorkerProfileInForceFunc wires the read behind a bare worker-profile key
// (configure autonomous.worker_profile etc.), which adds the profile in force.
func (r *Router) SetWorkerProfileInForceFunc(fn WorkerProfileInForceFunc) {
	r.workerProfileInForce = fn
}

// AttemptCostState is the attempt-cost block of the autonomous config as the
// daemon has it stored right now. The configure verb reads it before a
// candidate write to the four attempt-cost keys (see SetAttemptCostStateFn)
// so it can check the combined state with the shared validator.
type AttemptCostState struct {
	// FirstAttempt maps a task kind (implementation, docs, note, final_gate)
	// to the backend and model its first attempt runs on. Nil = unset.
	FirstAttempt map[string]config.FirstAttemptChoice
	// FirstAttemptEscalateAfterFailures is how many failed attempts move
	// before the next attempt escalates (stored value; 0 = unset).
	FirstAttemptEscalateAfterFailures int
	// RetryResumeMaxContextTokens caps retry resume context (stored value;
	// 0 = unset).
	RetryResumeMaxContextTokens int
}

// SetAttemptCostStateFn wires the stored attempt-cost settings so the
// configure verb can validate a candidate write before it is applied.
func (r *Router) SetAttemptCostStateFn(fn func() AttemptCostState) { r.attemptCostStateFn = fn }

// attempt-cost configure keys. The <kind> of autonomous.first_attempt.<kind>
// .{backend,model} is one of the task kinds; the other two are fixed keys.
const (
	attemptCostFirstAttemptPrefix = "autonomous.first_attempt."
	attemptCostEscalateKey        = "autonomous.first_attempt_escalate_after_failures"
	attemptCostResumeKey          = "autonomous.retry_resume_max_context_tokens"
)

// validateAttemptCostKey checks one configure write to an attempt-cost key
// against the shared config.ValidateAttemptCostSettings over the stored
// settings layered with the candidate value. It returns nil when the key is
// not one of the four attempt-cost keys, so ordinary keys never see this
// check. A non-nil error is the validator's own message, which names the
// offending key — the caller sends it back and applies nothing.
func (r *Router) validateAttemptCostKey(key, value string) error {
	cfg := r.attemptCostCandidate()
	switch {
	case key == attemptCostEscalateKey:
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s: %q is not a whole number", key, value)
		}
		cfg.FirstAttemptEscalateAfterFailures = n
		return config.ValidateAttemptCostSettings(cfg)
	case key == attemptCostResumeKey:
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s: %q is not a whole number", key, value)
		}
		cfg.RetryResumeMaxContextTokens = n
		return config.ValidateAttemptCostSettings(cfg)
	case strings.HasPrefix(key, attemptCostFirstAttemptPrefix):
		rest := strings.TrimPrefix(key, attemptCostFirstAttemptPrefix)
		kind := rest
		variant := ""
		switch {
		case strings.HasSuffix(rest, ".backend"):
			kind, variant = strings.TrimSuffix(rest, ".backend"), "backend"
		case strings.HasSuffix(rest, ".model"):
			kind, variant = strings.TrimSuffix(rest, ".model"), "model"
		}
		if kind == "" || variant == "" {
			return fmt.Errorf("%s: expected autonomous.first_attempt.<kind>.backend or .model with kind implementation, docs, note or final_gate", key)
		}
		choice := cfg.FirstAttempt[kind]
		if variant == "backend" {
			choice.Backend = value
		} else {
			choice.Model = value
		}
		cfg.FirstAttempt[kind] = choice
		return config.ValidateAttemptCostSettings(cfg)
	default:
		return nil
	}
}

// attemptCostCandidate layers the daemon's stored attempt-cost settings onto
// an empty autonomous config so a candidate key/value can be validated with
// the same shared validator every other surface uses.
func (r *Router) attemptCostCandidate() config.AutonomousConfig {
	cfg := config.AutonomousConfig{FirstAttempt: map[string]config.FirstAttemptChoice{}}
	if r.attemptCostStateFn == nil {
		return cfg
	}
	state := r.attemptCostStateFn()
	cfg.FirstAttemptEscalateAfterFailures = state.FirstAttemptEscalateAfterFailures
	cfg.RetryResumeMaxContextTokens = state.RetryResumeMaxContextTokens
	for kind, choice := range state.FirstAttempt {
		cfg.FirstAttempt[kind] = choice
	}
	return cfg
}

// SetConfigAuditor wires the shared config-write audit sink (BL110
// extension) into the comm-channel configure path. The daemon (runStart)
// wires the same instance into every surface — REST server, MCP server,
// and every router — so a config write from any surface lands as exactly
// one record. Nil (the default) means the configure path produces no
// audit record.
func (r *Router) SetConfigAuditor(a *federation.ConfigAuditor) { r.configAudit = a }

// ConfigureAttribution carries the principal for a session-attributed
// comm invocation (BL110): which session or peer the configure write is
// on behalf of, whether that credential holds the config:write
// capability, and — when it does not — the denial reason. The zero
// value is an operator (admin) message: real comm-channel traffic
// arrives without a session credential, runs the loopback REST write on
// the admin token, and is NOT audited as a session write (consistent
// with the REST and MCP surfaces, which skip admin callers); the daemon
// uses it only for the session-attributed test-injection path
// (HandleAttributedTestMessage), where the REST layer resolves the
// calling session's token to this struct.
type ConfigureAttribution struct {
	// Caller names the session or peer the write is on behalf of
	// ("session:<id>" or "peer:<name>"). Empty = operator/admin.
	Caller string
	// ConfigWriteAllowed is the capability decision (config:write) made
	// by the surface that owns the credential.
	ConfigWriteAllowed bool
	// DenyReason is the denial carried into the audit record when
	// ConfigWriteAllowed is false (e.g. the exact missing capability).
	DenyReason string
}

// SetChannelTracker sets the per-channel stats counters for this router.
func (r *Router) SetChannelTracker(ct *stats.ChannelCounters) { r.chanTracker = ct }

// SetTranscriber sets an optional voice-to-text transcriber for audio attachments.
func (r *Router) SetTranscriber(t transcribe.Transcriber) { r.transcriber = t }

// Visioner describes image data as text (BL368). Decoupled from internal/vision
// to avoid circular imports.
type Visioner interface {
	Describe(ctx context.Context, imageData []byte, contentType, prompt string) (string, error)
}

// SetVisioner sets an optional image-to-text describer for image attachments.
func (r *Router) SetVisioner(v Visioner) { r.visioner = v }

// SetRemoteDispatcher sets the remote server dispatcher for proxy mode routing.
func (r *Router) SetRemoteDispatcher(d *proxy.RemoteDispatcher) { r.remote = d }

// MemoryRetriever is the interface for memory operations from the router.
// Decoupled from internal/memory to avoid circular imports.
type MemoryRetriever interface {
	Remember(projectDir, text string) (int64, error)
	Recall(projectDir, query string) ([]Memory, error)
	RecallAll(query string) ([]Memory, error)
	Store() MemoryStore
	Reindex() (int, error)
}

// MemoryStore is the subset of store operations needed by the router.
type MemoryStore interface {
	ListRecent(projectDir string, n int) ([]Memory, error)
	ListByRole(projectDir, role string, n int) ([]Memory, error)
	Delete(id int64) error
	Count(projectDir string) (int, error)
	FindTunnels() (map[string][]string, error)
	Stats() MemoryStats
	Export(w io.Writer) error
	// v5.27.0 — mempalace alignment surfaces wired through chat
	// channels for parity with REST/MCP/CLI. Each method returns
	// either a structured result or "" when the active backend
	// doesn't support the capability (e.g. PG path before columns).
	SetPinned(id int64, pinned bool) error
	SweepStaleSummary(olderThanDays int, dryRun bool) (string, error)
	SpellCheckSummary(text string) string
	ExtractFactsSummary(text string) string
	SchemaVersionString() string
}

// MemoryStats holds memory store statistics.
type MemoryStats struct {
	TotalCount     int
	ManualCount    int
	SessionCount   int
	LearningCount  int
	ChunkCount     int
	DBSizeBytes    int64
	Encrypted      bool
	KeyFingerprint string
}

// Memory mirrors memory.Memory for the router interface.
type Memory struct {
	ID         int64       `json:"id"`
	SessionID  string      `json:"session_id,omitempty"`
	ProjectDir string      `json:"project_dir"`
	Content    string      `json:"content"`
	Summary    string      `json:"summary,omitempty"`
	Role       string      `json:"role"`
	Wing       string      `json:"wing,omitempty"`
	Room       string      `json:"room,omitempty"`
	Hall       string      `json:"hall,omitempty"`
	CreatedAt  interface{} `json:"created_at"`
	Similarity float64     `json:"similarity,omitempty"`
}

// KnowledgeGraphAPI is the interface for KG operations from the router.
type KnowledgeGraphAPI interface {
	AddTriple(subject, predicate, object, validFrom, source string) (int64, error)
	Invalidate(subject, predicate, object, ended string) error
	QueryEntity(name, asOf string) ([]KGTriple, error)
	Timeline(name string) ([]KGTriple, error)
	Stats() KGStats
}

// KGTriple mirrors memory.KGTriple for the router.
type KGTriple struct {
	ID        int64  `json:"id"`
	Subject   string `json:"subject"`
	Predicate string `json:"predicate"`
	Object    string `json:"object"`
	ValidFrom string `json:"valid_from,omitempty"`
	ValidTo   string `json:"valid_to,omitempty"`
}

// KGStats mirrors memory.KGStats for the router.
type KGStats struct {
	EntityCount  int `json:"entity_count"`
	TripleCount  int `json:"triple_count"`
	ActiveCount  int `json:"active_count"`
	ExpiredCount int `json:"expired_count"`
}

// SetMemoryRetriever wires the memory system into the router.
func (r *Router) SetMemoryRetriever(mr MemoryRetriever, defaultProject string) {
	r.memoryRetriever = mr
	r.defaultProject = defaultProject
}

// PipelineExecutor is the interface for pipeline operations from the router.
type PipelineExecutor interface {
	StartPipeline(name, projectDir string, taskSpecs []string, maxParallel int) (string, error)
	GetStatus(id string) string
	Cancel(id string) error
	ListAll() string
}

// SetPipelineExecutor wires the pipeline system into the router.
func (r *Router) SetPipelineExecutor(pe PipelineExecutor) {
	r.pipelineExec = pe
}

// SetKnowledgeGraph wires the knowledge graph into the router.
func (r *Router) SetKnowledgeGraph(kg KnowledgeGraphAPI) {
	r.knowledgeGraph = kg
}

func (r *Router) handleCopy(cmd Command) {
	// If no session ID given, find the most recently updated session
	sessionID := cmd.SessionID
	if sessionID == "" {
		sessions := r.manager.ListSessions()
		var latest *session.Session
		for _, s := range sessions {
			if latest == nil || s.UpdatedAt.After(latest.UpdatedAt) {
				latest = s
			}
		}
		if latest == nil {
			r.send(fmt.Sprintf("[%s] No sessions found.", r.hostname))
			return
		}
		sessionID = latest.FullID
	}

	resp, reason := r.manager.FinalResponse(sessionID)
	if resp == "" {
		r.send(fmt.Sprintf("[%s] No final message for session %s: %s.", r.hostname, sessionID, reason))
		return
	}
	// Truncate for messaging channels (keep first 3000 chars)
	if len(resp) > 3000 {
		resp = resp[:3000] + "\n…(truncated)"
	}
	header := fmt.Sprintf("[%s] Last response [%s]:", r.hostname, sessionID)
	// Use rich text if the backend supports it
	if rs, ok := r.backend.(messaging.RichSender); ok {
		mdText := fmt.Sprintf("**%s**\n```\n%s\n```", header, resp)
		go rs.SendMarkdown(r.groupID, mdText) //nolint:errcheck
		return
	}
	r.send(fmt.Sprintf("%s\n%s", header, resp))
}

func (r *Router) handlePrompt(cmd Command) {
	sessionID := cmd.SessionID
	if sessionID == "" {
		sessions := r.manager.ListSessions()
		var latest *session.Session
		for _, s := range sessions {
			if latest == nil || s.UpdatedAt.After(latest.UpdatedAt) {
				latest = s
			}
		}
		if latest == nil {
			r.send(fmt.Sprintf("[%s] No sessions found.", r.hostname))
			return
		}
		sessionID = latest.FullID
	}
	sess, ok := r.manager.GetSession(sessionID)
	if !ok {
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, sessionID))
		return
	}
	if sess.LastInput == "" {
		r.send(fmt.Sprintf("[%s] No prompt captured for session %s.", r.hostname, sessionID))
		return
	}
	r.send(fmt.Sprintf("[%s] Last prompt [%s]: %s", r.hostname, sessionID, sess.LastInput))
}

func (r *Router) handleRemember(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled. Set memory.enabled=true in config.", r.hostname))
		return
	}
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: remember: <text to remember>", r.hostname))
		return
	}
	id, err := r.memoryRetriever.Remember(r.defaultProject, cmd.Text)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to save memory: %v", r.hostname, err))
		return
	}
	r.send(fmt.Sprintf("[%s] Saved memory #%d", r.hostname, id))
}

func (r *Router) handleRecall(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: recall: <search query>", r.hostname))
		return
	}
	results, err := r.memoryRetriever.RecallAll(cmd.Text)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Recall failed: %v", r.hostname, err))
		return
	}
	r.send(fmt.Sprintf("[%s] Recall results:\n%s", r.hostname, formatMemories(results)))
}

func (r *Router) handleMemories(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	n := cmd.TailN
	if n <= 0 {
		n = 10
	}
	memories, err := r.memoryRetriever.Store().ListRecent(r.defaultProject, n)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to list memories: %v", r.hostname, err))
		return
	}
	count, _ := r.memoryRetriever.Store().Count(r.defaultProject)
	r.send(fmt.Sprintf("[%s] Memories (%d total, showing %d):\n%s", r.hostname, count, len(memories), formatMemories(memories)))
}

func (r *Router) handleForget(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	var id int64
	if _, err := fmt.Sscanf(cmd.Text, "%d", &id); err != nil || id <= 0 {
		r.send(fmt.Sprintf("[%s] Usage: forget <memory-id> (e.g. forget 42)", r.hostname))
		return
	}
	if err := r.memoryRetriever.Store().Delete(id); err != nil {
		r.send(fmt.Sprintf("[%s] Failed to delete memory #%d: %v", r.hostname, id, err))
		return
	}
	r.send(fmt.Sprintf("[%s] Deleted memory #%d", r.hostname, id))
}

func (r *Router) handleLearnings(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	lower := strings.ToLower(cmd.Text)
	if strings.HasPrefix(lower, "search:") || strings.HasPrefix(lower, "search ") {
		query := strings.TrimSpace(cmd.Text[7:])
		if query == "" {
			r.send(fmt.Sprintf("[%s] Usage: learnings search: <query>", r.hostname))
			return
		}
		results, err := r.memoryRetriever.RecallAll(query)
		if err != nil {
			r.send(fmt.Sprintf("[%s] Learning search failed: %v", r.hostname, err))
			return
		}
		// Filter to learnings only
		var learnings []Memory
		for _, m := range results {
			if m.Role == "learning" {
				learnings = append(learnings, m)
			}
		}
		r.send(fmt.Sprintf("[%s] Learnings matching %q:\n%s", r.hostname, query, formatMemories(learnings)))
		return
	}

	learnings, err := r.memoryRetriever.Store().ListByRole(r.defaultProject, "learning", 20)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to list learnings: %v", r.hostname, err))
		return
	}
	r.send(fmt.Sprintf("[%s] Task learnings:\n%s", r.hostname, formatMemories(learnings)))
}

func (r *Router) handleResearch(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory not enabled.", r.hostname))
		return
	}
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: research: <query>", r.hostname))
		return
	}

	var sections []string

	// Search memories
	results, err := r.memoryRetriever.RecallAll(cmd.Text)
	if err == nil && len(results) > 0 {
		var lines []string
		for _, m := range results {
			content := m.Content
			if len(content) > 150 {
				content = content[:147] + "..."
			}
			content = strings.ReplaceAll(content, "\n", " ")
			lines = append(lines, fmt.Sprintf("  [%.0f%%] %s: %s", m.Similarity*100, m.Role, content))
		}
		sections = append(sections, "Memories:\n"+strings.Join(lines, "\n"))
	}

	// Search KG
	if r.knowledgeGraph != nil {
		triples, err := r.knowledgeGraph.QueryEntity(cmd.Text, "")
		if err == nil && len(triples) > 0 {
			var lines []string
			for _, t := range triples {
				lines = append(lines, fmt.Sprintf("  %s %s %s", t.Subject, t.Predicate, t.Object))
			}
			sections = append(sections, "Knowledge Graph:\n"+strings.Join(lines, "\n"))
		}
	}

	// Search session outputs
	sessions := r.manager.ListSessions()
	queryLower := strings.ToLower(cmd.Text)
	var hits []string
	for _, sess := range sessions {
		if sess.LastResponse != "" && strings.Contains(strings.ToLower(sess.LastResponse), queryLower) {
			snippet := sess.LastResponse
			if len(snippet) > 150 {
				snippet = snippet[:147] + "..."
			}
			hits = append(hits, fmt.Sprintf("  [%s] %s: %s", sess.ID, sess.Task, snippet))
		}
	}
	if len(hits) > 0 {
		sections = append(sections, "Sessions:\n"+strings.Join(hits, "\n"))
	}

	if len(sections) == 0 {
		r.send(fmt.Sprintf("[%s] No results for: %q", r.hostname, cmd.Text))
		return
	}
	r.send(fmt.Sprintf("[%s] Research: %s\n%s", r.hostname, cmd.Text, strings.Join(sections, "\n\n")))
}

func (r *Router) handlePipeline(cmd Command) {
	if r.pipelineExec == nil {
		r.send(fmt.Sprintf("[%s] Pipeline system not available.", r.hostname))
		return
	}
	text := cmd.Text
	lower := strings.ToLower(text)

	switch {
	case strings.HasPrefix(lower, "status"):
		id := strings.TrimSpace(text[6:])
		if id == "" {
			r.send(fmt.Sprintf("[%s] %s", r.hostname, r.pipelineExec.ListAll()))
		} else {
			r.send(fmt.Sprintf("[%s] %s", r.hostname, r.pipelineExec.GetStatus(id)))
		}

	case strings.HasPrefix(lower, "cancel "):
		id := strings.TrimSpace(text[7:])
		if err := r.pipelineExec.Cancel(id); err != nil {
			r.send(fmt.Sprintf("[%s] Cancel error: %v", r.hostname, err))
		} else {
			r.send(fmt.Sprintf("[%s] Pipeline %s cancelled.", r.hostname, id))
		}

	default:
		// Parse as pipeline spec: "task1 -> task2 -> task3"
		if text == "" {
			r.send(fmt.Sprintf("[%s] Usage: pipeline: task1 -> task2 -> task3", r.hostname))
			return
		}
		id, err := r.pipelineExec.StartPipeline(text, r.defaultProject, nil, 3)
		if err != nil {
			r.send(fmt.Sprintf("[%s] Pipeline error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Pipeline started: %s", r.hostname, id))
	}
}

func (r *Router) handleTunnels() {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory not enabled.", r.hostname))
		return
	}
	tunnels, err := r.memoryRetriever.Store().FindTunnels()
	if err != nil {
		r.send(fmt.Sprintf("[%s] Tunnels error: %v", r.hostname, err))
		return
	}
	if len(tunnels) == 0 {
		r.send(fmt.Sprintf("[%s] No cross-project tunnels found (rooms shared across wings).", r.hostname))
		return
	}
	var b strings.Builder
	for room, wings := range tunnels {
		fmt.Fprintf(&b, "  %s → %s\n", room, strings.Join(wings, ", "))
	}
	r.send(fmt.Sprintf("[%s] Cross-project tunnels (shared rooms):\n%s", r.hostname, b.String()))
}

func (r *Router) handleMemReindex() {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] Starting memory reindex…", r.hostname))
	go func() {
		count, err := r.memoryRetriever.Reindex()
		if err != nil {
			r.send(fmt.Sprintf("[%s] Reindex error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Reindex complete: %d memories re-embedded.", r.hostname, count))
	}()
}

// v5.27.0 — mempalace alignment chat handlers. Each delegates to the
// MemoryStore's typed surface so the heavy lifting stays in
// internal/memory; the router just formats the response for chat.
func (r *Router) handleMemPin(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	parts := strings.Fields(cmd.Text)
	if len(parts) == 0 {
		r.send(fmt.Sprintf("[%s] Usage: memory pin <id> [on|off]", r.hostname))
		return
	}
	var id int64
	if _, err := fmt.Sscanf(parts[0], "%d", &id); err != nil || id <= 0 {
		r.send(fmt.Sprintf("[%s] memory pin: bad id %q", r.hostname, parts[0]))
		return
	}
	pinned := len(parts) < 2 || (parts[1] != "off" && parts[1] != "false" && parts[1] != "0")
	if err := r.memoryRetriever.Store().SetPinned(id, pinned); err != nil {
		r.send(fmt.Sprintf("[%s] memory pin error: %v", r.hostname, err))
		return
	}
	state := "pinned"
	if !pinned {
		state = "unpinned"
	}
	r.send(fmt.Sprintf("[%s] memory #%d %s.", r.hostname, id, state))
}

func (r *Router) handleMemSweep(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	rest := strings.Fields(cmd.Text)
	dryRun := true
	days := 90
	for _, tok := range rest {
		if tok == "apply" {
			dryRun = false
			continue
		}
		var d int
		if _, err := fmt.Sscanf(tok, "%d", &d); err == nil && d > 0 {
			days = d
		}
	}
	out, err := r.memoryRetriever.Store().SweepStaleSummary(days, dryRun)
	if err != nil {
		r.send(fmt.Sprintf("[%s] memory sweep error: %v", r.hostname, err))
		return
	}
	r.send(fmt.Sprintf("[%s] %s", r.hostname, out))
}

func (r *Router) handleMemSpell(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: memory spellcheck <text>", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] %s", r.hostname,
		r.memoryRetriever.Store().SpellCheckSummary(cmd.Text)))
}

func (r *Router) handleMemExtract(cmd Command) {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: memory extract <text>", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] %s", r.hostname,
		r.memoryRetriever.Store().ExtractFactsSummary(cmd.Text)))
}

func (r *Router) handleMemSchema() {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	v := r.memoryRetriever.Store().SchemaVersionString()
	if v == "" {
		v = "(no schema_version row — pre-v5.27.0 database)"
	}
	r.send(fmt.Sprintf("[%s] memory schema_version: %s", r.hostname, v))
}

func (r *Router) handleMemoryStats() {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	ms := r.memoryRetriever.Store().Stats()
	r.send(fmt.Sprintf("[%s] Memory Stats:\n  Total: %d memories (%d manual, %d session, %d learning, %d chunk)\n  DB: %.1f MB\n  Encrypted: %v",
		r.hostname, ms.TotalCount, ms.ManualCount, ms.SessionCount, ms.LearningCount, ms.ChunkCount,
		float64(ms.DBSizeBytes)/1024/1024, ms.Encrypted))
}

func (r *Router) handleMemoryExport() {
	if r.memoryRetriever == nil {
		r.send(fmt.Sprintf("[%s] Memory system not enabled.", r.hostname))
		return
	}
	var buf strings.Builder
	if err := r.memoryRetriever.Store().Export(&buf); err != nil {
		r.send(fmt.Sprintf("[%s] Export error: %v", r.hostname, err))
		return
	}
	// Truncate for messaging channels (export can be large)
	output := buf.String()
	if len(output) > 3000 {
		output = output[:3000] + "\n...(truncated, use API for full export)"
	}
	r.send(fmt.Sprintf("[%s] Memory Export:\n%s", r.hostname, output))
}

func (r *Router) handleKG(cmd Command) {
	if r.knowledgeGraph == nil {
		r.send(fmt.Sprintf("[%s] Knowledge graph not enabled.", r.hostname))
		return
	}
	text := cmd.Text
	lower := strings.ToLower(text)

	switch {
	case strings.HasPrefix(lower, "query "):
		entity := strings.TrimSpace(text[6:])
		triples, err := r.knowledgeGraph.QueryEntity(entity, "")
		if err != nil {
			r.send(fmt.Sprintf("[%s] KG query error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] KG: %s\n%s", r.hostname, entity, formatKGTriples(triples)))

	case strings.HasPrefix(lower, "add "):
		parts := strings.Fields(text[4:])
		if len(parts) < 3 {
			r.send(fmt.Sprintf("[%s] Usage: kg add <subject> <predicate> <object>", r.hostname))
			return
		}
		id, err := r.knowledgeGraph.AddTriple(parts[0], parts[1], strings.Join(parts[2:], " "), "", "manual")
		if err != nil {
			r.send(fmt.Sprintf("[%s] KG add error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Added triple #%d: %s %s %s", r.hostname, id, parts[0], parts[1], strings.Join(parts[2:], " ")))

	case strings.HasPrefix(lower, "timeline "):
		entity := strings.TrimSpace(text[9:])
		triples, err := r.knowledgeGraph.Timeline(entity)
		if err != nil {
			r.send(fmt.Sprintf("[%s] KG timeline error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Timeline: %s\n%s", r.hostname, entity, formatKGTriples(triples)))

	case strings.HasPrefix(lower, "invalidate "):
		parts := strings.Fields(text[11:])
		if len(parts) < 3 {
			r.send(fmt.Sprintf("[%s] Usage: kg invalidate <subject> <predicate> <object>", r.hostname))
			return
		}
		if err := r.knowledgeGraph.Invalidate(parts[0], parts[1], strings.Join(parts[2:], " "), ""); err != nil {
			r.send(fmt.Sprintf("[%s] KG invalidate error: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Invalidated: %s %s %s", r.hostname, parts[0], parts[1], strings.Join(parts[2:], " ")))

	case lower == "stats":
		stats := r.knowledgeGraph.Stats()
		r.send(fmt.Sprintf("[%s] KG Stats: %d entities, %d triples (%d active, %d expired)",
			r.hostname, stats.EntityCount, stats.TripleCount, stats.ActiveCount, stats.ExpiredCount))

	default:
		r.send(fmt.Sprintf("[%s] Usage: kg query|add|invalidate|timeline|stats <args>", r.hostname))
	}
}

func formatKGTriples(triples []KGTriple) string {
	if len(triples) == 0 {
		return "  (none)"
	}
	var b strings.Builder
	for _, t := range triples {
		validity := ""
		if t.ValidFrom != "" {
			validity = fmt.Sprintf(" (from %s", t.ValidFrom)
			if t.ValidTo != "" {
				validity += fmt.Sprintf(" to %s", t.ValidTo)
			}
			validity += ")"
		}
		fmt.Fprintf(&b, "  #%d %s %s %s%s\n", t.ID, t.Subject, t.Predicate, t.Object, validity)
	}
	return b.String()
}

func formatMemories(memories []Memory) string {
	if len(memories) == 0 {
		return "  (none)"
	}
	var b strings.Builder
	for _, m := range memories {
		content := m.Content
		if len(content) > 150 {
			content = content[:147] + "..."
		}
		content = strings.ReplaceAll(content, "\n", " ")
		if m.Similarity > 0 {
			fmt.Fprintf(&b, "  #%d [%.0f%%] %s: %s\n", m.ID, m.Similarity*100, m.Role, content)
		} else {
			fmt.Fprintf(&b, "  #%d %s: %s\n", m.ID, m.Role, content)
		}
	}
	return b.String()
}

// handleConfigure is the operator-facing entry point (channel traffic with
// no session credential → zero attribution → not audited as a session
// write). Tests and the plain comm path keep using it.
func (r *Router) handleConfigure(cmd Command) {
	r.handleConfigureAttributed(cmd, ConfigureAttribution{})
}

// handleConfigureAttributed is the session-attributed variant (BL110
// extension): an attempted `configure` from a session or peer credential
// records exactly ONE audit record (surface "comm") — allowed, denied
// (capability, the BL412 built-in-group removal), or failed — naming the
// credential, its decision, and the exact key that should have changed.
// A zero attribution behaves exactly like handleConfigure.
func (r *Router) handleConfigureAttributed(cmd Command, at ConfigureAttribution) {
	if r.configureFn == nil {
		r.send(fmt.Sprintf("[%s] Configuration not available.", r.hostname))
		return
	}
	text := strings.TrimSpace(cmd.Text)
	if text == "" || text == "help" {
		r.send(fmt.Sprintf("[%s] Usage: configure <key>=<value>\nExample: configure session.console_cols=120\n\nCommon keys:\n  %s\n  session.llm_backend, session.max_sessions, session.console_cols, session.console_rows\n  session.finalise_interval_minutes (whole minutes between runs that finalise session records whose process is gone; default 10, 0 = scheduled runs off)\n  projects_defaults.branch_retention_days (whole days, 0 = unset), projects_defaults.weekly_share_percent (0-100), projects_defaults.major_trigger (manual|milestone|never; default manual)\n  ollama.host, ollama.model, ollama.enabled\n  pi.thinking_level (off, minimal, low, medium, high)\n  web_search.enabled, web_search.url, web_search.engine, web_search.num_results\n  detection.prompt_debounce, detection.notify_cooldown, detection.alert_settle, detection.alert_repeat\n  autonomous.capacity_enabled, autonomous.capacity_fallthrough (true/false, default false), autonomous.capacity_wait_timeout_seconds, autonomous.capacity_gpu_util_pct, autonomous.capacity_slot_reconcile_grace_seconds (seconds a capacity slot may look unmatched before it is reconciled away; default 60, minimum 10, 0 = default)\n  autonomous.capacity_account_claude_limit (cap on the whole Claude account; default 2, 0 = unlimited), autonomous.capacity_supervisor_reserve_claude / _pi / _host (slots above a pool's limit only supervisor sessions may use; defaults 1, 1, 4), autonomous.capacity_operator_reserve_host (host session slots above session.max_sessions only operator sessions may use; default 5), autonomous.capacity_operator_overage_alert (true/false, default false), autonomous.capacity_supervisor_credential_enabled (true/false, default true)\n  autonomous.archive_grace_minutes (whole minutes a cancelled Automaton is kept before it is archived; 0 = archive at once, default 60)\n  autonomous.archive.retention_days (whole days old a finished Automaton must be before it is archived; 0 = default 30), autonomous.archive.enabled (true/false, default true; false = only the migration command archives)\n  autonomous.ci_watch_timeout_seconds, autonomous.per_prd_guardrails (rules-review, ci-watch)\n  observer.peers.silent_alert_minutes (whole minutes; 0 = peer silence watcher off, default 5)\n  autonomous.planning_restart_policy (reattach, restart or draft: what a daemon restart does to Automata still in planning)\n  autonomous.worker_idle_nudge_seconds, autonomous.worker_idle_nudge_stall_seconds\n  autonomous.push_and_tag (true/false), autonomous.release_path (direct_push or pull_request), git.release_ci_window_minutes (whole minutes, greater than 0)\n  autonomous.stuck_running_seconds (whole seconds; 0 = 900)\n  autonomous.project_link_backfill_apply (true/false, default false: false = dry-run report only at start, true = link unlinked datawatch Automata once)\n  autonomous.automation.dependency_update.enabled (true/false), .schedule ('weekday HH:MM', default monday 05:00), .max_majors (0-20, default 5)\n  autonomous.task_max_attempt_seconds (whole seconds; 0 = off)\n  autonomous.task_no_progress_seconds (whole seconds; 0 = off)\n  autonomous.verifier_max_run_seconds (whole seconds; 0 = no cap; default 2700; negative refused)\n  autonomous.judge_policy (ordered backends, empty = follow the verifier routing policy), autonomous.judge_timeout_seconds (default 1800), autonomous.judge_size_threshold_lines (whole number; default 400, 0 = size rule off), autonomous.judge_prompt_file_threshold_lines (whole number; judge prompts longer than this many lines are sent as a file, 0 = always send the full prompt), autonomous.judge_delivery_wait_per_thousand_lines_seconds (whole seconds of extra wait per thousand prompt lines, 0 = no extra wait), autonomous.judge_timeout_per_thousand_lines_seconds (whole seconds of extra judge time limit per thousand changed lines above the size threshold, 0 = none, default 600), autonomous.judge_strong_backend (LLM backend name, empty = the last entry of the judge policy), autonomous.judge_verdict_cache_enabled (true|false, default true)\n  autonomous.block_on_file_drift, autonomous.undeclared_edit_mode (off|warn|block), autonomous.max_concurrent_tasks, autonomous.resume_max_age_seconds\n  autonomous.snapshot_never_stage (comma list of path patterns the snapshot must never git add; blank entries rejected; empty = no protected patterns, unset = built-in defaults)\n  autonomous.loop_detect_turns (0 = off)\n  autonomous.branch_refresh_enabled (true|false; default false), autonomous.branch_refresh_behind_limit (whole number >= 0; 0 = 5)\n  autonomous.max_engines_per_node\n  autonomous.host_load_alert.mode (off|alert|reap; default alert), autonomous.host_load_alert.multiple (load-to-cores multiple; default 1.5), autonomous.host_load_alert.minutes (default 10)\n  (host load by chat: autonomous host-load)\n  autonomous.verifier_min_free_mem_mb (whole MB >= 0; unset = 1024 default, 0 = check off), autonomous.verifier_headroom_max_age_hours (whole hours >= 0; 0 or unset = the 24-hour default)\n  autonomous.reaped_branch_backup_days (whole days >= 0 a reaped Automaton branch's backup ref is kept; 0 or unset = the 30-day default)\n  autonomous.capacity_rate_requests, autonomous.capacity_rate_tokens (per-LLM ceilings per window; 0 = none), autonomous.capacity_rate_window_seconds (default 3600), autonomous.capacity_strict_node_limit, autonomous.capacity_count_pool_by_node, autonomous.capacity_adopt_before_admit (true/false, default true), autonomous.capacity_adoption_wait_seconds (default 30)\n  autonomous.verifier_policy.mode (fixed|prefer-free|balance|gpu-only|claude-only; default fixed), autonomous.verifier_policy.backends (ordered, comma list)\n  autonomous.verifier_policy.claude_session_cap, autonomous.verifier_policy.claude_cap_window_minutes (whole numbers; 0 = unlimited / default 60)\n  autonomous.verifier_policy.force_stronger_on_retry, autonomous.verifier_policy.final_gate_stronger (true|false), autonomous.verifier_policy.stronger_backend, autonomous.verifier_policy.stronger_model\n  (verifier routing by chat: autonomous verifier-policy | verifier-policy-set key=value | set-verifier-policy <automaton> | set-task-verifier-policy <automaton> <task>)\n  (judge routing by chat: autonomous judge-policy | judge-policy-set judge_policy=a,b judge_timeout_seconds=n judge_size_threshold_lines=n judge_strong_backend=name judge_verdict_cache_enabled=true|false)\n  autonomous.gate_disagreement (warn|block; default warn)\n  autonomous.failure_escalation.enabled (true|false), autonomous.failure_escalation.max_failures (whole number >= 1; default 3), autonomous.failure_escalation.steps (backend:model[@attempts],...)\n  autonomous.default_quality_gates.scope (full|touched-plus-smoke|touched; default full), autonomous.default_quality_gates.smoke_packages (comma list of package patterns for the touched-plus-smoke scope)\n  autonomous.plan_coverage_check (off|warn|block; default block), autonomous.plan_coverage_min_ratio (0-1; default 1.0)\n  autonomous.plan_coverage_suppress_created_files (true|false; default true), autonomous.plan_coverage_scoped_requirements (true|false; default true)\n  autonomous.plan_coverage_requirement_sections (comma-separated string; empty = the scope,constraints default), autonomous.plan_coverage_min_requirement_chars (whole number >= 0; 0 = the 30-character default)\n  autonomous.generated_artefacts.change_record, .gate_report, .changelog_draft, .parity_draft, .tracker_rows, .registry_row, .combined_docs_task (true|false; each defaults on; which artefacts an Automaton generates)\n  autonomous.tags.default_view (auto|attention|tags; default auto), autonomous.tags.attention_statuses (comma list of Automaton statuses; default blocked, needs_review, paused)\n  autonomous.tags.default_match_mode (any|all; default any), autonomous.tags.direct_counts_visible (true|false; default false)\n  autonomous.tags.registry_keeper (federation peer name; empty = this daemon keeps the registry), autonomous.tags.registry_sync_seconds (whole seconds >= 5; default 30)\n  autonomous.tags.placement.enabled (true|false; default true), and per axis (compute, peer, backend, lane, role, project, automaton, automation, stage, kind): autonomous.tags.placement.<axis>.enabled (true|false; default true) and autonomous.tags.placement.<axis>.template (a string carrying the axis' placeholder, e.g. 'lane:{lane}')\n  autonomous.auto_tags.enabled (true|false; default true), autonomous.auto_tags.automation_template (default automation:{automation}), autonomous.auto_tags.stage_template (default stage:{stage}), autonomous.auto_tags.kind_template (default kind:{kind})\n  autonomous.auto_tags.kind_labels (kinds feature, bug or other to label strings; default feature:feature, bug:bug, other:maintenance)\n  autonomous.inherited_tags_cache_seconds (whole seconds; 0 = the 15-second default, negative = shared inherited-tags cache off)\n  autonomous.usage_backoff (pause_backend|off; default pause_backend), autonomous.backoff_max_wait_minutes (whole minutes >= 1; default 60), autonomous.backoff_reserve_for_review (whole number of slots >= 0; 0 = no slot reserve, unset reads the 1-slot default), autonomous.backoff_reserve_tokens_per_hour (whole number of tokens >= 0; 0 = no per-hour budget, the default)\n  autonomous.plan_tier_max_inflight (tier=inflight pairs, e.g. max_5x=2,api=0 — or a JSON object)\n  autonomous.requirements (object: {\"min_ollama\":{\"<capability>\":\"<min Ollama version, empty clears the floor>\"}})\n  autonomous.requirements.min_ollama.<capability> (a min Ollama version, e.g. 0.35.0; empty clears that capability's floor)\n  autonomous.automation.idle_alert_minutes (whole minutes; 0 = off)\n  autonomous.automation.triage_alert_minutes (whole minutes; 0 = triage alert off, unset reads the 30-minute default)\n  autonomous.automation.child_inherit (true/false, default true: a child Automaton inherits project, priority, tags and Automation membership from its parent)\n  autonomous.automation.merge_pending_mode (off|shadow|on; default off), autonomous.automation.merge_pending_alert_minutes (whole minutes; 0 = merge-pending alert off, unset reads the 30-minute default), autonomous.automation.merge_pending_include_terminal (true/false, default true: the merge-pending check covers terminal Automata (archived, needs_review, blocked and failed) beside completed)\n autonomous.unlanded_alert_enabled (true|false; default true), autonomous.unlanded_alert_threshold (whole number >= 0; default 3)\n  autonomous.automation.merged_member_policy (completed|manual|block; default completed)\n  autonomous.automation.agent_insert_policy (allow|require_operator; default allow)\n  autonomous.automation.uncommitted_work_policy (hold|warn|off; what an Automaton does when a finished task leaves files uncommitted in its worktree)\n  autonomous.automation.uncommitted_work_scope (task_files|worktree; which uncommitted files that check looks at)\n  (uncommitted work by chat: autonomous uncommitted-work [automaton-id])\n  autonomous.automation.pending_item_policy (hold|skip; default hold; what an Automation does at a pending item with no Automaton attached)\n  autonomous.automation.pending_item_auto_resume (true|false; default true; resume a held Automation when an Automaton is attached)\n  autonomous.automation.pending_item_source.path (file registry to read; empty = none), autonomous.automation.pending_item_source.id_pattern (regular expression; default ^\\S+$)\n  autonomous.automation.pending_item_source.id_column, autonomous.automation.pending_item_source.title_column, autonomous.automation.pending_item_source.state_column (header name or 1-based column number; defaults 1, 2, none)\n  autonomous.automation.pending_item_source.done_values (comma list; default done, closed, shipped), autonomous.automation.pending_item_source.on_missing_row (keep|drop; default keep)\n  (pending items by chat: autonomous pending-items [waiting|attached|done] [automation-id] | pending-item-add <title...> [ref=<label>] | pending-item-attach <item-id> <automaton-id> | pending-items-refresh)\n  autonomous.automation.protected_paths (comma list of repository-relative paths; empty = the default list), autonomous.automation.protected_paths_action (hold|warn|block|off; what an Automaton does when a task's commit changes a protected path), autonomous.automation.rules_review_source (base_commit|worktree; where the rules are read from)\n  (protected paths by chat: autonomous protected-paths [automaton-id] | authorize-paths <automaton-id> <path> [<path>...] | authorize-paths <automaton-id> clear)\n  autonomous.request_watch.enabled, autonomous.request_watch.observe_workers, autonomous.request_watch.observe_verifiers, autonomous.request_watch.use_gpu_signal, autonomous.request_watch.unreachable_counts, autonomous.request_watch.raise_alert, autonomous.request_watch.raise_question (true|false; each defaults on when unset)\n  autonomous.request_watch.poll_seconds (whole seconds >= 1; default 30), autonomous.request_watch.no_progress_minutes (whole minutes >= 1; default 30), autonomous.request_watch.gpu_busy_percent (1-100; default 10)\n  autonomous.request_watch.remediation_options (comma list of keep_waiting, end_worker, retry_other_backend, unload_reload_model; unset = all four)\n  (model request watch by chat: autonomous request-watch [session <id> | automaton <id>])\n\n  autonomous.automation.repo_ci_watch.mode (off|shadow|on; default off)\n  autonomous.automation.repo_ci_watch.repos (comma list of absolute repository paths; empty = nothing watched)\n  autonomous.automation.repo_ci_watch.poll_seconds (whole seconds >= 60; unset reads the 300-second default)\n  autonomous.automation.repo_ci_watch.alert_minutes (whole minutes >= 0; 0 = alert off, unset reads the 30-minute default)\n  autonomous.automation.repo_ci_watch.tag_count (whole number >= 0; 0 = none, unset reads the 5 default)\n  autonomous.automation.repo_ci_watch.hung_after_minutes (whole minutes >= 1; unset reads the 60-minute default)\n  autonomous.automation.repo_ci_watch.security_workflows (comma list; empty = none, unset reads the default list)\n  autonomous.automation.repo_ci_watch.delete_superseded (report|delete; default report)\n  (supervisor loop by chat: autonomous supervisor jobs | supervisor runs [job=X] [outcome=Y] [limit=N] | supervisor run job=NAME [input=X] [candidates=A,B])\n  (supervisor loop settings: configure supervisor_loop.<key>=<value> — the supervisor_loop block: enabled, the step switches, the model jobs' style/backend/model, validator retries, escalation and run retention)\nautonomous.automation.security_failure.mode (off|shadow|on; default shadow)\n  autonomous.progress.lanes (whole number; 0 = 5), autonomous.progress.inactive_gap_hours (hours; 0 = 3), autonomous.progress.snapshot_retention_days (whole days; 0 = 90)\n  autonomous.progress.backlog_path (default docs/plans/README.md), autonomous.progress.since (YYYY-MM-DD; empty = first record's creation date)\n  autonomous.lane_fill.stalled_merge_minutes (whole minutes a verified task's merge may stay pending before the Automaton stops holding its lane; default 30, 0 = rule off)\n  autonomous.lane_fill.mode (off|shadow|on; default shadow), autonomous.lane_fill.gpu_lanes, autonomous.lane_fill.claude_lanes (whole numbers)\n  autonomous.lane_fill.idle_alert_minutes (whole minutes; 0 = off), autonomous.lane_fill.decompose_ahead_min, autonomous.lane_fill.poll_seconds (whole seconds; minimum 5)\n  autonomous.lane_fill.gpu_backend, autonomous.lane_fill.gpu_model, autonomous.lane_fill.claude_backend\n  autonomous.lane_fill.count_verifier_wait (true|false; default true)\n  autonomous.lane_fill.stale_after_hours (whole hours; 0 = stale rule off, unset reads the 72-hour default)\n  autonomous.lane_fill.host_down_after_minutes (whole minutes; default 10, 0 = never treat an unreachable host as down)\n  autonomous.lane_fill.require_confirmed_proposal, autonomous.lane_fill.check_main_carries, autonomous.lane_fill.require_worktree, autonomous.lane_fill.lane_counts_from_caps (true|false; each defaults true)\n  autonomous.lane_fill.gpu_mode, autonomous.lane_fill.claude_mode (off|shadow|on; empty = follow autonomous.lane_fill.mode)\n  autonomous.infra_retry.enabled (true|false; default true), autonomous.infra_retry.max_tries (whole number >= 1; default 3), autonomous.infra_retry.backoff_seconds (comma list of seconds; default 60,300,540)\n  autonomous.infra_retry.categories (comma list of spawn_error, storage_write, session_killed_before_delivery, daemon_restart), autonomous.infra_retry.exhausted_action (hold|count; default hold)\n  autonomous.infra_retry.retry_dependents, autonomous.infra_retry.raise_question (true|false; default true)\n  autonomous.model_routing.refusal_mode (refuse|warn; default refuse), autonomous.model_routing.served_models_cache_seconds (whole seconds >= 0; default 300, 0 = read from the node every time)\n  autonomous.model_routing.verifier_follows_worker_node (true|false; default true), autonomous.model_routing.unknown_node_policy (assume_serves|assume_not; default assume_serves)\n  autonomous.model_routing.probe_timeout_seconds (whole seconds >= 1; default 8), autonomous.model_routing.alert_on_refusal (true|false; default true)\n  (served models and node pins by chat: compute node models [name] [model=<m>] [backend=<b>] [refresh] | autonomous set-task-node <automaton> <task> <node|clear> | set-story-node <automaton> <story> <node|clear>)\n  autonomous.merge_pipeline.file_name (pipeline file inside a project; default .datawatch/merge-pipeline.yaml), autonomous.merge_pipeline.source_order (comma list of file, record, default), autonomous.merge_pipeline.fallback_on_bad_file, autonomous.merge_pipeline.conflict_policy, autonomous.merge_pipeline.conflict_model (an LLM registry name; empty = none), autonomous.merge_pipeline.conflict_mode (shadow or on; default shadow), autonomous.merge_pipeline.conflict_confirm_first_n (whole number; default 5; 0 = off), autonomous.merge_pipeline.version_files (comma list of files inside a project), autonomous.merge_pipeline.release_size_map (kind=size pairs such as feature=minor,bug=patch, or a JSON object; sizes are patch, minor, major or none), autonomous.merge_pipeline.major_trigger (manual, milestone or never; default manual), autonomous.merge_pipeline.release_cadence (per_merge; batch and manual are not available yet and are refused) and autonomous.merge_pipeline.version_scheme (semver; other schemes are not available yet and are refused); for one project use autonomous.merge_pipeline.projects.<project>.<key>; autonomous.merge_pipeline.release_approval.patch, .minor and .major (auto|ask|manual; default patch and minor auto, major ask); post-ship hooks are global for all projects (no projects.<project> form): autonomous.merge_pipeline.post_ship.enabled (true|false; default false, when false no hook runs), autonomous.merge_pipeline.post_ship.registry_file (the registry_row builtin's registry file, relative to the project) and autonomous.merge_pipeline.post_ship.registry_row_pattern (its row line template), autonomous.merge_pipeline.post_ship.companion_repository (the owner/name the parity_issue builtin files its issue in) and autonomous.merge_pipeline.post_ship.issue_title_template (its issue title), autonomous.merge_pipeline.post_ship.notify_template (the notify builtin's message body, and the parity_issue body; may name {project} and {version}), autonomous.merge_pipeline.post_ship.hooks (a JSON array of {name, builtin or command, enabled} objects; builtins are registry_row, parity_issue, tag or notify; at most 20; an enabled registry_row needs registry_file and registry_row_pattern, an enabled parity_issue needs companion_repository and issue_title_template, an enabled notify needs notify_template, tag needs none; null or an empty text clears the list)\n  (merge pipeline by chat: autonomous merge-pipeline [show] [project] | set-record [project=NAME] <pipeline> | clear-record [project] | validate [project=NAME] <pipeline>|file[=NAME])\n  autonomous.notify.default_events (kind list; default prd.needs_review, prd.blocked, prd.failed, prd.completed, prd.cancelled; task.session_started, task.session_cleared, scope_warning and guardrail_warn are opt-in — off unless listed; empty = off)\n  autonomous.questions.enabled (true|false; default false), autonomous.questions.notify_messaging, autonomous.questions.notify_alert, autonomous.questions.return_path (true|false; each defaults on when absent)\n  autonomous.questions.decision_gate (true|false; default true), autonomous.questions.decision_gate_mode (shadow|on; default shadow)\n  autonomous.task_templates.mode.<template id> (llm|daemon|off), autonomous.script_gate_timeout_seconds (whole seconds), autonomous.gate_drain_minutes (whole minutes, 0 = do not wait, default 10), autonomous.project_gate_command (command run as the project gate, empty = none)\n  autonomous.questions.held_mode (off|shadow|on; default shadow), autonomous.questions.held_states (comma list of the state ids blocked, review_held, revision_requested, awaiting_decision, pending_insert; empty = none, unset = all five)\n  autonomous.questions.worker_marker (true|false; default false)\n  autonomous.questions.quality_mode (off|warn|refuse; default warn), autonomous.questions.quality_min_text_chars (whole number >= 0; default 60)\n  autonomous.questions.quality_tracker_id_pattern (regular expression; empty = the built-in pattern), autonomous.questions.queue_preview_lines (whole number >= 1; default 3)\n  autonomous.decisions.enabled (true|false; default true), autonomous.decisions.folder (folder of decision files to watch; empty = watch off), autonomous.decisions.folder_glob (default *.md), autonomous.decisions.folder_withdraw_on_delete (true|false; default true)\n  autonomous.decisions.front_matter_delimiter (default ---), autonomous.decisions.front_matter_separator (default :), autonomous.decisions.front_matter_field_separator (default |), autonomous.decisions.front_matter_keys (JSON object, canonical name to file name; empty = canonical names)\n  autonomous.decisions.clarity_mode (off|warn|refuse; default warn), autonomous.decisions.clarity_min_text_chars (whole number >= 0; default 60), autonomous.decisions.clarity_require_tradeoffs, autonomous.decisions.clarity_require_label (true|false; each defaults true)\n  autonomous.decisions.clarity_tracker_id_pattern (regular expression; empty = the built-in pattern)\n  autonomous.decisions.doc_root (folder document paths resolve against; empty = the daemon's working directory), autonomous.decisions.doc_status_mode (off|report|on; default report)\n  autonomous.decisions.doc_status_pattern (regular expression; default ^Confirmed:.*$), autonomous.decisions.doc_status_template (placeholders {choice}, {choice_label}, {quote}, {actor}, {date}, {decision_id})\n  autonomous.decisions.follow_ups (JSON list of {name, kind, target}; kind is start_template or open_automaton; empty = none)\n  autonomous.plan_records.enabled (true|false; default true), autonomous.plan_records.write_through (true|false; default false), autonomous.plan_records.import_conflict_policy (suffix|rename|skip; default suffix)\n  autonomous.parallel.worktree_per_task (true|false; default true), autonomous.parallel.merge_conflict_policy (additive_then_model|block|triage; default additive_then_model), autonomous.parallel.merge_conflict_model (model name; empty = the non-Opus daemon default \"sonnet\"), autonomous.parallel.merge_retry_seconds (whole seconds; default 60, 0 = timer off)\n  autonomous.merge_shadow.enabled (true|false; absent or true = on, false turns the plan off), autonomous.merge_shadow.gate_timeout (a Go duration such as 20m; default 20m), autonomous.merge_shadow.plan_keep (whole number >= 1; default 200), autonomous.merge_shadow.agreement_streak (whole number >= 1; the agreement streak threshold, default 5; see docs/howto/merge-shadow.md) — the finish-time shadow merge plan (what merging an Automaton's branch would do), kept per project for comparison with the real merge\n  classifier.timeout_seconds, classifier.top_logprobs, classifier.probe_ttl_seconds, classifier.probe_timeout_seconds (whole numbers; 0 = default)\n  classifier.abstain_margin, classifier.min_probability, classifier.min_option_mass (0-1; 0 = default 0.10 / 0.50 / 0.50), classifier.rotate_options (true|false; default false), classifier.thinking_off_models (comma list; default qwen3)\n  classifier.calibration.test_fraction (0 up to 1, exclusive; default 0.30), classifier.calibration.split_seed, classifier.calibration.min_fit_samples (default 20), classifier.calibration.false_pass_weight (default 5), classifier.calibration.rotation_bias_threshold, classifier.calibration.rotation_flip_threshold (0-1; default 0.10)\n  (classifier publisher allowlist is not set here: llm classifier add-publisher <name> confirm=true)\n  pin_check_seconds (whole seconds; 0 = pin keeper off)\n  compute_placement.missing_model (ask|auto_load|refuse; default ask), compute_placement.mem_headroom_pct (0-100; default 10), compute_placement.disk_headroom_gb (0 or more; default 5), compute_placement.ask_timeout_minutes (0 or more; default 30), compute_placement.assume_model_size_gb (0 or more; 0 = size unknown)\n  usage.calculator.auto_lanes (true|false; default false), usage.calculator.auto_lanes_max (whole number 1-8; default 2), usage.calculator.auto_lanes_special_priority (whole number 0 or above; default 1 = only special automations count)\n  autonomous.first_attempt.<kind>.backend, autonomous.first_attempt.<kind>.model (kind = implementation, docs, note or final_gate; a backend that needs a model must name one), autonomous.first_attempt_escalate_after_failures (whole number 0-20; default 1), autonomous.retry_resume_max_context_tokens (whole number 0-2000000; 0 = retries start fresh; default 150000) — failed-attempt cost, see docs/howto/failed-attempt-cost.md\n  usage.burn_guard.ask_on_change (true|false; default false — when false (default) the guard sends one alert per change and no question; when true it keeps at most one open question)\n  usage.burn_guard.max_projection_gap_points (number 0-100; 0 never compares the guard with the usage advice; default 25)\n  session.reserved_interactive\n  secrets.vault.unreachable_alert_after_seconds (whole seconds >= 0; 0 = alert off, default 120)\n  session.liveness_window_seconds (whole seconds >= 0; 0 = default), session.liveness_idle_timeout_overrides (JSON object of backend name to whole seconds, e.g. {\"pi\":300}, or backend=seconds pairs; 0 = off; unknown backend refused)\n  session.store_flush_interval (ms; 0 = write through), session.store_archive_after_days (0 = off), session.store_field_cap_kb, session.store_side_file_cap_kb\n  session.task_delivery_window_seconds (whole seconds >= 1), session.task_delivery_attempts (>= 1)\n  session.dismiss_ui_prompts (true|false; default true), session.ui_prompt_dismiss_delay_seconds (whole seconds >= 0; 0 = send at once; default 5), session.ui_prompt_clear_bound_seconds (whole seconds >= 1; default 30), session.ui_prompt_max_attempts (whole number >= 1; default 2)\n  ui.splash_min_seconds (whole seconds 0-60; 0 = keep the legacy timing, default 6), ui.splash_min_seconds_new_version (whole seconds 0-60; 0 = keep the legacy timing, default 9)\n  dashboard.hide_inactive_cards (true|false), dashboard.console.enabled (true|false), dashboard.console.show_questions, dashboard.console.show_held_blocked, dashboard.console.show_lanes, dashboard.console.show_usage, dashboard.console.show_ci_release (true|false)\n  tracing.mode (off|summary|full; default summary), tracing.arg_cap_bytes (whole bytes, 0 = default 512; max 1048576), tracing.retention_days (whole days; 0 = keep forever, the default; max 3650), tracing.backends.<backend> (true|false; a backend not listed is traced)\n  (agent trace by chat: trace session|automaton|rollup|coverage)\n  server.host, server.port\n  resource_limits.memory_share_percent (1-100), resource_limits.memory_floor_mb, resource_limits.memory_cap_mb (whole MB; floor not above cap)\n  git.push_on_complete, git.push_remote\n  git.hosts list (list git hosts: kind + credential source, never a credential value), git.hosts.<name>.<field>=<value> (one field of a git host; fields: kind github|gitlab|gitea|bitbucket|git, base_url, credential_source host_login|vault|broker, vault_secret, sign_tags, signing_key)\n  server.allowed_project_roots (comma list of absolute folders; added to the Automaton worktree base and the workspace root, which are always allowed; the workspace root is session.workspace_root, or ~/workspace when unset)\n  autonomous.priority_by_kind (kind=priority pairs, e.g. bug=90,maintenance=50 — or a JSON object; empty value clears the table)\n  autonomous.defect_intake_automation (Automation name for new kind:bug filings; empty string clears it)\n  (tag browsing by chat: autonomous tags [counts] | tags sweep [dry-run] | attention | session-tags list | session-tags <session-id> <tag-ids> | set-primary <automaton-id> <tag-id|none>\n"+strings.Join(PluginServicesConfigureHelpLines(), "\n")+"\n"+strings.Join(WorkerProfileConfigureHelpLines(), "\n")+"\n  llm.<name>.billing_mode=<mode>   how one LLM is paid for\n"+config.BillingModeHelp, r.hostname, deliveryConfigHelp))
		return
	}
	if text == "list" {
		r.send(fmt.Sprintf("[%s] Configurable keys (use configure <key>=<value>):\n  %s\n  session.llm_backend, session.max_sessions, session.input_idle_timeout\n  session.finished_idle_close_minutes\n  session.finalise_interval_minutes (whole minutes between runs that finalise session records whose process is gone; default 10, 0 = scheduled runs off)\n  projects_defaults.branch_retention_days, projects_defaults.weekly_share_percent, projects_defaults.major_trigger (daemon defaults a project inherits)\n  autonomous.first_attempt.<kind>.backend, autonomous.first_attempt.<kind>.model (kind = implementation, docs, note or final_gate; a backend that needs a model must name one), autonomous.first_attempt_escalate_after_failures (whole number 0-20; default 1), autonomous.retry_resume_max_context_tokens (whole number 0-2000000; 0 = retries start fresh; default 150000) — failed-attempt cost, see docs/howto/failed-attempt-cost.md\n  session.console_cols, session.console_rows, session.auto_git_commit\n  ollama.enabled, ollama.host, ollama.model\n  opencode.enabled, opencode.binary\n  pi.thinking_level (off, minimal, low, medium, high)\n  web_search.enabled, web_search.url, web_search.engine, web_search.num_results\n  detection.prompt_debounce, detection.notify_cooldown, detection.alert_settle, detection.alert_repeat\n  autonomous.capacity_enabled, autonomous.capacity_fallthrough (true/false, default false), autonomous.capacity_wait_timeout_seconds, autonomous.capacity_gpu_util_pct, autonomous.capacity_slot_reconcile_grace_seconds (seconds a capacity slot may look unmatched before it is reconciled away; default 60, minimum 10, 0 = default)\n  autonomous.capacity_account_claude_limit (cap on the whole Claude account; default 2, 0 = unlimited), autonomous.capacity_supervisor_reserve_claude / _pi / _host (slots above a pool's limit only supervisor sessions may use; defaults 1, 1, 4), autonomous.capacity_operator_reserve_host (host session slots above session.max_sessions only operator sessions may use; default 5), autonomous.capacity_operator_overage_alert (true/false, default false), autonomous.capacity_supervisor_credential_enabled (true/false, default true)\n  autonomous.archive_grace_minutes (whole minutes a cancelled Automaton is kept before it is archived; 0 = archive at once, default 60)\n  autonomous.archive.retention_days (whole days old a finished Automaton must be before it is archived; 0 = default 30), autonomous.archive.enabled (true/false, default true; false = only the migration command archives)\n  autonomous.ci_watch_timeout_seconds, autonomous.per_prd_guardrails (rules-review, ci-watch)\n  autonomous.planning_restart_policy (reattach, restart or draft: what a daemon restart does to Automata still in planning)\n  autonomous.worker_idle_nudge_seconds, autonomous.worker_idle_nudge_stall_seconds\n  autonomous.push_and_tag (true/false), autonomous.release_path (direct_push or pull_request), git.release_ci_window_minutes (whole minutes, greater than 0)\n  autonomous.stuck_running_seconds (whole seconds; 0 = 900)\n  autonomous.task_max_attempt_seconds (whole seconds; 0 = off)\n  autonomous.task_no_progress_seconds (whole seconds; 0 = off)\n  autonomous.verifier_max_run_seconds (whole seconds; 0 = no cap; default 2700; negative refused)\n  autonomous.judge_policy (ordered backends, empty = follow the verifier routing policy), autonomous.judge_timeout_seconds (default 1800), autonomous.judge_size_threshold_lines (whole number; default 400, 0 = size rule off), autonomous.judge_prompt_file_threshold_lines (whole number; judge prompts longer than this many lines are sent as a file, 0 = always send the full prompt), autonomous.judge_delivery_wait_per_thousand_lines_seconds (whole seconds of extra wait per thousand prompt lines, 0 = no extra wait), autonomous.judge_timeout_per_thousand_lines_seconds (whole seconds of extra judge time limit per thousand changed lines above the size threshold, 0 = none, default 600), autonomous.judge_strong_backend (LLM backend name, empty = the last entry of the judge policy), autonomous.judge_verdict_cache_enabled (true|false, default true)\n  autonomous.block_on_file_drift, autonomous.undeclared_edit_mode (off|warn|block), autonomous.max_concurrent_tasks, autonomous.resume_max_age_seconds\n  autonomous.snapshot_never_stage (comma list of path patterns the snapshot must never git add; blank entries rejected; empty = no protected patterns, unset = built-in defaults)\n  autonomous.loop_detect_turns (0 = off)\n  autonomous.branch_refresh_enabled (true|false; default false), autonomous.branch_refresh_behind_limit (whole number >= 0; 0 = 5)\n  autonomous.max_engines_per_node, autonomous.scope_lint (off|warn|enforce; default enforce)\n  autonomous.host_load_alert.mode (off|alert|reap; default alert), autonomous.host_load_alert.multiple (load-to-cores multiple; default 1.5), autonomous.host_load_alert.minutes (default 10)\n  (host load by chat: autonomous host-load)\n  autonomous.capacity_rate_requests, autonomous.capacity_rate_tokens (per-LLM ceilings per window; 0 = none), autonomous.capacity_rate_window_seconds (default 3600), autonomous.capacity_strict_node_limit, autonomous.capacity_count_pool_by_node, autonomous.capacity_adopt_before_admit (true/false, default true), autonomous.capacity_adoption_wait_seconds (default 30)\n  autonomous.verifier_policy.mode (fixed|prefer-free|balance|gpu-only|claude-only; default fixed), autonomous.verifier_policy.backends (ordered, comma list)\n  autonomous.verifier_policy.claude_session_cap, autonomous.verifier_policy.claude_cap_window_minutes (whole numbers; 0 = unlimited / default 60)\n  autonomous.verifier_policy.force_stronger_on_retry, autonomous.verifier_policy.final_gate_stronger (true|false), autonomous.verifier_policy.stronger_backend, autonomous.verifier_policy.stronger_model\n  (verifier routing by chat: autonomous verifier-policy | verifier-policy-set key=value | set-verifier-policy <automaton> | set-task-verifier-policy <automaton> <task>)\n  (judge routing by chat: autonomous judge-policy | judge-policy-set judge_policy=a,b judge_timeout_seconds=n judge_size_threshold_lines=n judge_strong_backend=name judge_verdict_cache_enabled=true|false)\n  autonomous.gate_disagreement (warn|block; default warn)\n  autonomous.failure_escalation.enabled (true|false), autonomous.failure_escalation.max_failures (whole number >= 1; default 3), autonomous.failure_escalation.steps (backend:model[@attempts],...)\n  autonomous.default_quality_gates.scope (full|touched-plus-smoke|touched; default full), autonomous.default_quality_gates.smoke_packages (comma list of package patterns for the touched-plus-smoke scope)\n  autonomous.plan_coverage_check (off|warn|block; default block), autonomous.plan_coverage_min_ratio (0-1; default 1.0)\n  autonomous.plan_coverage_suppress_created_files (true|false; default true), autonomous.plan_coverage_scoped_requirements (true|false; default true)\n  autonomous.plan_coverage_requirement_sections (comma-separated string; empty = the scope,constraints default), autonomous.plan_coverage_min_requirement_chars (whole number >= 0; 0 = the 30-character default)\n  autonomous.generated_artefacts.change_record, .gate_report, .changelog_draft, .parity_draft, .tracker_rows, .registry_row, .combined_docs_task (true|false; each defaults on; which artefacts an Automaton generates)\n  autonomous.tags.default_view (auto|attention|tags; default auto), autonomous.tags.attention_statuses (comma list of Automaton statuses; default blocked, needs_review, paused)\n  autonomous.tags.default_match_mode (any|all; default any), autonomous.tags.direct_counts_visible (true|false; default false)\n  autonomous.tags.registry_keeper (federation peer name; empty = this daemon keeps the registry), autonomous.tags.registry_sync_seconds (whole seconds >= 5; default 30)\n  autonomous.tags.placement.enabled (true|false; default true), and per axis (compute, peer, backend, lane, role, project, automaton, automation, stage, kind): autonomous.tags.placement.<axis>.enabled (true|false; default true) and autonomous.tags.placement.<axis>.template (a string carrying the axis' placeholder, e.g. 'lane:{lane}')\n  autonomous.auto_tags.enabled (true|false; default true), autonomous.auto_tags.automation_template (default automation:{automation}), autonomous.auto_tags.stage_template (default stage:{stage}), autonomous.auto_tags.kind_template (default kind:{kind})\n  autonomous.auto_tags.kind_labels (kinds feature, bug or other to label strings; default feature:feature, bug:bug, other:maintenance)\n  autonomous.inherited_tags_cache_seconds (whole seconds; 0 = the 15-second default, negative = shared inherited-tags cache off)\n  autonomous.usage_backoff (pause_backend|off; default pause_backend), autonomous.backoff_max_wait_minutes (whole minutes >= 1; default 60), autonomous.backoff_reserve_for_review (whole number of slots >= 0; 0 = no slot reserve, unset reads the 1-slot default), autonomous.backoff_reserve_tokens_per_hour (whole number of tokens >= 0; 0 = no per-hour budget, the default)\n  autonomous.plan_tier_max_inflight (tier=inflight pairs, e.g. max_5x=2,api=0 — or a JSON object)\n  autonomous.requirements (object: {\"min_ollama\":{\"<capability>\":\"<min Ollama version, empty clears the floor>\"}})\n  autonomous.requirements.min_ollama.<capability> (a min Ollama version, e.g. 0.35.0; empty clears that capability's floor)\n  autonomous.automation.idle_alert_minutes (whole minutes; 0 = off)\n  autonomous.automation.triage_alert_minutes (whole minutes; 0 = triage alert off, unset reads the 30-minute default)\n  autonomous.automation.child_inherit (true/false, default true: a child Automaton inherits project, priority, tags and Automation membership from its parent)\n  autonomous.automation.merge_pending_mode (off|shadow|on; default off), autonomous.automation.merge_pending_alert_minutes (whole minutes; 0 = merge-pending alert off, unset reads the 30-minute default), autonomous.automation.merge_pending_include_terminal (true/false, default true: the merge-pending check covers terminal Automata (archived, needs_review, blocked and failed) beside completed)\n autonomous.unlanded_alert_enabled (true|false; default true), autonomous.unlanded_alert_threshold (whole number >= 0; default 3)\n  autonomous.automation.merged_member_policy (completed|manual|block; default completed)\n  autonomous.automation.agent_insert_policy (allow|require_operator; default allow)\n  autonomous.automation.uncommitted_work_policy (hold|warn|off; what an Automaton does when a finished task leaves files uncommitted in its worktree)\n  autonomous.automation.uncommitted_work_scope (task_files|worktree; which uncommitted files that check looks at)\n  (uncommitted work by chat: autonomous uncommitted-work [automaton-id])\n  autonomous.automation.pending_item_policy (hold|skip; default hold; what an Automation does at a pending item with no Automaton attached)\n  autonomous.automation.pending_item_auto_resume (true|false; default true; resume a held Automation when an Automaton is attached)\n  autonomous.automation.pending_item_source.path (file registry to read; empty = none), autonomous.automation.pending_item_source.id_pattern (regular expression; default ^\\S+$)\n  autonomous.automation.pending_item_source.id_column, autonomous.automation.pending_item_source.title_column, autonomous.automation.pending_item_source.state_column (header name or 1-based column number; defaults 1, 2, none)\n  autonomous.automation.pending_item_source.done_values (comma list; default done, closed, shipped), autonomous.automation.pending_item_source.on_missing_row (keep|drop; default keep)\n  (pending items by chat: autonomous pending-items [waiting|attached|done] [automation-id] | pending-item-add <title...> [ref=<label>] | pending-item-attach <item-id> <automaton-id> | pending-items-refresh)\n  autonomous.automation.protected_paths (comma list of repository-relative paths; empty = the default list), autonomous.automation.protected_paths_action (hold|warn|block|off; what an Automaton does when a task's commit changes a protected path), autonomous.automation.rules_review_source (base_commit|worktree; where the rules are read from)\n  (protected paths by chat: autonomous protected-paths [automaton-id] | authorize-paths <automaton-id> <path> [<path>...] | authorize-paths <automaton-id> clear)\n  autonomous.request_watch.enabled, autonomous.request_watch.observe_workers, autonomous.request_watch.observe_verifiers, autonomous.request_watch.use_gpu_signal, autonomous.request_watch.unreachable_counts, autonomous.request_watch.raise_alert, autonomous.request_watch.raise_question (true|false; each defaults on when unset)\n  autonomous.request_watch.poll_seconds (whole seconds >= 1; default 30), autonomous.request_watch.no_progress_minutes (whole minutes >= 1; default 30), autonomous.request_watch.gpu_busy_percent (1-100; default 10)\n  autonomous.request_watch.remediation_options (comma list of keep_waiting, end_worker, retry_other_backend, unload_reload_model; unset = all four)\n  (model request watch by chat: autonomous request-watch [session <id> | automaton <id>])\n\n  autonomous.automation.repo_ci_watch.mode (off|shadow|on; default off)\n  autonomous.automation.repo_ci_watch.repos (comma list of absolute repository paths; empty = nothing watched)\n  autonomous.automation.repo_ci_watch.poll_seconds (whole seconds >= 60; unset reads the 300-second default)\n  autonomous.automation.repo_ci_watch.alert_minutes (whole minutes >= 0; 0 = alert off, unset reads the 30-minute default)\n  autonomous.automation.repo_ci_watch.tag_count (whole number >= 0; 0 = none, unset reads the 5 default)\n  autonomous.automation.repo_ci_watch.hung_after_minutes (whole minutes >= 1; unset reads the 60-minute default)\n  autonomous.automation.repo_ci_watch.security_workflows (comma list; empty = none, unset reads the default list)\n  autonomous.automation.repo_ci_watch.delete_superseded (report|delete; default report)\n  (supervisor loop by chat: autonomous supervisor jobs | supervisor runs [job=X] [outcome=Y] [limit=N] | supervisor run job=NAME [input=X] [candidates=A,B])\n  (supervisor loop settings: configure supervisor_loop.<key>=<value> — the supervisor_loop block: enabled, the step switches, the model jobs' style/backend/model, validator retries, escalation and run retention)\nautonomous.automation.security_failure.mode (off|shadow|on; default shadow)\n  autonomous.progress.lanes (whole number; 0 = 5), autonomous.progress.inactive_gap_hours (hours; 0 = 3), autonomous.progress.snapshot_retention_days (whole days; 0 = 90)\n  autonomous.progress.backlog_path (default docs/plans/README.md), autonomous.progress.since (YYYY-MM-DD; empty = first record's creation date)\n  autonomous.lane_fill.stalled_merge_minutes (whole minutes a verified task's merge may stay pending before the Automaton stops holding its lane; default 30, 0 = rule off)\n  autonomous.lane_fill.mode (off|shadow|on; default shadow), autonomous.lane_fill.gpu_lanes, autonomous.lane_fill.claude_lanes (whole numbers)\n  autonomous.lane_fill.idle_alert_minutes (whole minutes; 0 = off), autonomous.lane_fill.decompose_ahead_min, autonomous.lane_fill.poll_seconds (whole seconds; minimum 5)\n  autonomous.lane_fill.gpu_backend, autonomous.lane_fill.gpu_model, autonomous.lane_fill.claude_backend\n  autonomous.lane_fill.count_verifier_wait (true|false; default true)\n  autonomous.lane_fill.stale_after_hours (whole hours; 0 = stale rule off, unset reads the 72-hour default)\n  autonomous.lane_fill.host_down_after_minutes (whole minutes; default 10, 0 = never treat an unreachable host as down)\n  autonomous.lane_fill.require_confirmed_proposal, autonomous.lane_fill.check_main_carries, autonomous.lane_fill.require_worktree, autonomous.lane_fill.lane_counts_from_caps (true|false; each defaults true)\n  autonomous.lane_fill.gpu_mode, autonomous.lane_fill.claude_mode (off|shadow|on; empty = follow autonomous.lane_fill.mode)\n  autonomous.infra_retry.enabled (true|false; default true), autonomous.infra_retry.max_tries (whole number >= 1; default 3), autonomous.infra_retry.backoff_seconds (comma list of seconds; default 60,300,540)\n  autonomous.infra_retry.categories (comma list of spawn_error, storage_write, session_killed_before_delivery, daemon_restart), autonomous.infra_retry.exhausted_action (hold|count; default hold)\n  autonomous.infra_retry.retry_dependents, autonomous.infra_retry.raise_question (true|false; default true)\n  autonomous.model_routing.refusal_mode (refuse|warn; default refuse), autonomous.model_routing.served_models_cache_seconds (whole seconds >= 0; default 300, 0 = read from the node every time)\n  autonomous.model_routing.verifier_follows_worker_node (true|false; default true), autonomous.model_routing.unknown_node_policy (assume_serves|assume_not; default assume_serves)\n  autonomous.model_routing.probe_timeout_seconds (whole seconds >= 1; default 8), autonomous.model_routing.alert_on_refusal (true|false; default true)\n  (served models and node pins by chat: compute node models [name] [model=<m>] [backend=<b>] [refresh] | autonomous set-task-node <automaton> <task> <node|clear> | set-story-node <automaton> <story> <node|clear>)\n  autonomous.merge_pipeline.file_name (pipeline file inside a project; default .datawatch/merge-pipeline.yaml), autonomous.merge_pipeline.source_order (comma list of file, record, default), autonomous.merge_pipeline.fallback_on_bad_file, autonomous.merge_pipeline.conflict_policy, autonomous.merge_pipeline.conflict_model (an LLM registry name; empty = none), autonomous.merge_pipeline.conflict_mode (shadow or on; default shadow), autonomous.merge_pipeline.conflict_confirm_first_n (whole number; default 5; 0 = off), autonomous.merge_pipeline.version_files (comma list of files inside a project), autonomous.merge_pipeline.release_size_map (kind=size pairs such as feature=minor,bug=patch, or a JSON object; sizes are patch, minor, major or none), autonomous.merge_pipeline.major_trigger (manual, milestone or never; default manual), autonomous.merge_pipeline.release_cadence (per_merge; batch and manual are not available yet and are refused) and autonomous.merge_pipeline.version_scheme (semver; other schemes are not available yet and are refused); for one project use autonomous.merge_pipeline.projects.<project>.<key>; autonomous.merge_pipeline.release_approval.patch, .minor and .major (auto|ask|manual; default patch and minor auto, major ask); post-ship hooks are global for all projects (no projects.<project> form): autonomous.merge_pipeline.post_ship.enabled (true|false; default false, when false no hook runs), autonomous.merge_pipeline.post_ship.registry_file (the registry_row builtin's registry file, relative to the project) and autonomous.merge_pipeline.post_ship.registry_row_pattern (its row line template), autonomous.merge_pipeline.post_ship.companion_repository (the owner/name the parity_issue builtin files its issue in) and autonomous.merge_pipeline.post_ship.issue_title_template (its issue title), autonomous.merge_pipeline.post_ship.notify_template (the notify builtin's message body, and the parity_issue body; may name {project} and {version}), autonomous.merge_pipeline.post_ship.hooks (a JSON array of {name, builtin or command, enabled} objects; builtins are registry_row, parity_issue, tag or notify; at most 20; an enabled registry_row needs registry_file and registry_row_pattern, an enabled parity_issue needs companion_repository and issue_title_template, an enabled notify needs notify_template, tag needs none; null or an empty text clears the list)\n  (merge pipeline by chat: autonomous merge-pipeline [show] [project] | set-record [project=NAME] <pipeline> | clear-record [project] | validate [project=NAME] <pipeline>|file[=NAME])\n  autonomous.notify.default_events (kind list; default prd.needs_review, prd.blocked, prd.failed, prd.completed, prd.cancelled; task.session_started, task.session_cleared, scope_warning and guardrail_warn are opt-in — off unless listed; empty = off)\n  autonomous.questions.enabled (true|false; default false), autonomous.questions.notify_messaging, autonomous.questions.notify_alert, autonomous.questions.return_path (true|false; each defaults on when absent)\n  autonomous.questions.decision_gate (true|false; default true), autonomous.questions.decision_gate_mode (shadow|on; default shadow)\n  autonomous.task_templates.mode.<template id> (llm|daemon|off), autonomous.script_gate_timeout_seconds (whole seconds), autonomous.gate_drain_minutes (whole minutes, 0 = do not wait, default 10), autonomous.project_gate_command (command run as the project gate, empty = none)\n  autonomous.questions.held_mode (off|shadow|on; default shadow), autonomous.questions.held_states (comma list of the state ids blocked, review_held, revision_requested, awaiting_decision, pending_insert; empty = none, unset = all five)\n  autonomous.questions.worker_marker (true|false; default false)\n  autonomous.questions.quality_mode (off|warn|refuse; default warn), autonomous.questions.quality_min_text_chars (whole number >= 0; default 60)\n  autonomous.questions.quality_tracker_id_pattern (regular expression; empty = the built-in pattern), autonomous.questions.queue_preview_lines (whole number >= 1; default 3)\n  autonomous.decisions.enabled (true|false; default true), autonomous.decisions.folder (folder of decision files to watch; empty = watch off), autonomous.decisions.folder_glob (default *.md), autonomous.decisions.folder_withdraw_on_delete (true|false; default true)\n  autonomous.decisions.front_matter_delimiter (default ---), autonomous.decisions.front_matter_separator (default :), autonomous.decisions.front_matter_field_separator (default |), autonomous.decisions.front_matter_keys (JSON object, canonical name to file name; empty = canonical names)\n  autonomous.decisions.clarity_mode (off|warn|refuse; default warn), autonomous.decisions.clarity_min_text_chars (whole number >= 0; default 60), autonomous.decisions.clarity_require_tradeoffs, autonomous.decisions.clarity_require_label (true|false; each defaults true)\n  autonomous.decisions.clarity_tracker_id_pattern (regular expression; empty = the built-in pattern)\n  autonomous.decisions.doc_root (folder document paths resolve against; empty = the daemon's working directory), autonomous.decisions.doc_status_mode (off|report|on; default report)\n  autonomous.decisions.doc_status_pattern (regular expression; default ^Confirmed:.*$), autonomous.decisions.doc_status_template (placeholders {choice}, {choice_label}, {quote}, {actor}, {date}, {decision_id})\n  autonomous.decisions.follow_ups (JSON list of {name, kind, target}; kind is start_template or open_automaton; empty = none)\n  autonomous.plan_records.enabled (true|false; default true), autonomous.plan_records.write_through (true|false; default false), autonomous.plan_records.import_conflict_policy (suffix|rename|skip; default suffix)\n  autonomous.parallel.worktree_per_task (true|false; default true), autonomous.parallel.merge_conflict_policy (additive_then_model|block|triage; default additive_then_model), autonomous.parallel.merge_conflict_model (model name; empty = the non-Opus daemon default \"sonnet\"), autonomous.parallel.merge_retry_seconds (whole seconds; default 60, 0 = timer off)\n  autonomous.merge_shadow.enabled (true|false; absent or true = on, false turns the plan off), autonomous.merge_shadow.gate_timeout (a Go duration such as 20m; default 20m), autonomous.merge_shadow.plan_keep (whole number >= 1; default 200), autonomous.merge_shadow.agreement_streak (whole number >= 1; the agreement streak threshold, default 5; see docs/howto/merge-shadow.md) — the finish-time shadow merge plan (what merging an Automaton's branch would do), kept per project for comparison with the real merge\n  classifier.timeout_seconds, classifier.top_logprobs, classifier.probe_ttl_seconds, classifier.probe_timeout_seconds (whole numbers; 0 = default)\n  classifier.abstain_margin, classifier.min_probability, classifier.min_option_mass (0-1; 0 = default 0.10 / 0.50 / 0.50), classifier.rotate_options (true|false; default false), classifier.thinking_off_models (comma list; default qwen3)\n  classifier.calibration.test_fraction (0 up to 1, exclusive; default 0.30), classifier.calibration.split_seed, classifier.calibration.min_fit_samples (default 20), classifier.calibration.false_pass_weight (default 5), classifier.calibration.rotation_bias_threshold, classifier.calibration.rotation_flip_threshold (0-1; default 0.10)\n  (classifier publisher allowlist is not set here: llm classifier add-publisher <name> confirm=true)\n  pin_check_seconds (whole seconds; 0 = pin keeper off)\n  compute_placement.missing_model (ask|auto_load|refuse; default ask), compute_placement.mem_headroom_pct (0-100; default 10), compute_placement.disk_headroom_gb (0 or more; default 5), compute_placement.ask_timeout_minutes (0 or more; default 30), compute_placement.assume_model_size_gb (0 or more; 0 = size unknown)\n  usage.calculator.auto_lanes (true|false; default false), usage.calculator.auto_lanes_max (whole number 1-8; default 2), usage.calculator.auto_lanes_special_priority (whole number 0 or above; default 1 = only special automations count)\n  usage.burn_guard.max_projection_gap_points (number 0-100; 0 never compares the guard with the usage advice; default 25)\n  session.reserved_interactive\n  secrets.vault.unreachable_alert_after_seconds (whole seconds >= 0; 0 = alert off, default 120)\n  session.liveness_window_seconds (whole seconds >= 0; 0 = default), session.liveness_idle_timeout_overrides (JSON object of backend name to whole seconds, e.g. {\"pi\":300}, or backend=seconds pairs; 0 = off; unknown backend refused)\n  session.store_flush_interval (ms; 0 = write through), session.store_archive_after_days (0 = off), session.store_field_cap_kb, session.store_side_file_cap_kb\n  session.task_delivery_window_seconds, session.task_delivery_attempts\n  session.dismiss_ui_prompts (true|false; default true), session.ui_prompt_dismiss_delay_seconds (0 = send at once; default 5), session.ui_prompt_clear_bound_seconds (default 30), session.ui_prompt_max_attempts (default 2)\n  ui.splash_min_seconds (whole seconds 0-60; 0 = keep the legacy timing, default 6), ui.splash_min_seconds_new_version (whole seconds 0-60; 0 = keep the legacy timing, default 9)\n  dashboard.hide_inactive_cards (true|false), dashboard.console.enabled (true|false), dashboard.console.show_questions, dashboard.console.show_held_blocked, dashboard.console.show_lanes, dashboard.console.show_usage, dashboard.console.show_ci_release (true|false)\n  tracing.mode (off|summary|full; default summary), tracing.arg_cap_bytes (whole bytes, 0 = default 512; max 1048576), tracing.retention_days (whole days; 0 = keep forever, the default; max 3650), tracing.backends.<backend> (true|false; a backend not listed is traced)\n  (agent trace by chat: trace session|automaton|rollup|coverage)\n    autonomous.notify.webhook.enabled, autonomous.notify.webhook.allow_hosts (host or host:port, comma-separated; empty = nothing receives), autonomous.notify.webhook.max_attempts, autonomous.notify.webhook.backoff_seconds (comma list of seconds), autonomous.notify.webhook.jitter_percent (1-100), autonomous.notify.webhook.attempt_timeout_seconds, autonomous.notify.webhook.max_body_bytes, autonomous.notify.webhook.signature_tolerance_seconds\n  autonomous.notify.forwarding.enabled, autonomous.notify.forwarding.peer_events (true|false; default false; lets this daemon read a peer's lifecycle events), autonomous.notify.forwarding.max_hops, autonomous.notify.forwarding.max_attempts, autonomous.notify.forwarding.backoff_seconds, autonomous.notify.forwarding.jitter_percent (1-100), autonomous.notify.forwarding.attempt_timeout_seconds\n  server.host, server.port, server.tls\n  mcp.sse_host, mcp.sse_port, mcp.public_url, mcp.resource_subscriptions (true|false; default false; restart needed), mcp.allow_sensitive_writes (true/false; default true)\n  autonomous.priority_by_kind (kind=priority pairs, e.g. bug=90,maintenance=50 — or a JSON object; empty value clears the table)\n  autonomous.defect_intake_automation (Automation name for new kind:bug filings; empty string clears it)\n  git.push_on_complete, git.push_remote\n  git.hosts list | git.hosts.<name>.<field>=<value> (git host: kind, base_url, credential_source, vault_secret, sign_tags, signing_key)\n  resource_limits.memory_share_percent (1-100), resource_limits.memory_floor_mb, resource_limits.memory_cap_mb (whole MB; floor not above cap)\n"+strings.Join(PluginServicesConfigureHelpLines(), "\n")+"\n"+strings.Join(WorkerProfileConfigureHelpLines(), "\n")+"\n  llm.<name>.billing_mode=<mode>   how one LLM is paid for\n"+config.BillingModeHelp, r.hostname, deliveryConfigHelp))
		return
	}
	if isDeliveryConfigRead(text) {
		r.handleDeliveryConfigRead(text)
		return
	}
	if _, ok := parsePlatformContextConfigure(text); ok {
		r.handleConfigurePlatformContext(text)
		return
	}
	// git hosts (git_hosts_comm.go): the `git.hosts list` verb and the dotted
	// per-field keys git.hosts.<name>.<field>=<value> install before the
	// shared key=value parse — a value may itself contain '=' (a base_url),
	// so the key is cut out of the text here, like the platform context above.
	// Neither verb prints a credential value; at most the vault entry name.
	if t := strings.TrimSpace(text); t == "git.hosts" || t == "git.hosts list" {
		r.handleGitHostsDispatch(t)
		return
	}
	if strings.HasPrefix(strings.TrimSpace(text), "git.hosts.") {
		r.handleGitHostsDispatch(text)
		return
	}
	// A bare worker-profile key (no "=") reads back its help text, so the
	// operator can see what the key takes without opening the howto.
	if help, ok := WorkerProfileConfigureKeyHelp(text); ok {
		r.send(fmt.Sprintf("[%s] %s: %s%s", r.hostname, text, help, workerProfileInForceReply(r.workerProfileInForce)))
		return
	}
	eqIdx := strings.Index(text, "=")
	if eqIdx < 1 {
		r.send(fmt.Sprintf("[%s] Invalid format. Use: configure <key>=<value>", r.hostname))
		return
	}
	key := strings.TrimSpace(text[:eqIdx])
	value := strings.TrimSpace(text[eqIdx+1:])
	if msg := planningRestartPolicyRefusal(key, value); msg != "" {
		r.send(fmt.Sprintf("[%s] %s", r.hostname, msg))
		return
	}
	if _, restKey, ok := config.LLMBillingModeConfigKey(key); ok {
		// Same validator as REST, so the refusal text matches.
		if verr := config.ValidateBillingMode(value); verr != nil {
			r.send(fmt.Sprintf("[%s] Configure failed: %v", r.hostname, verr))
			return
		}
		key = restKey
	}
	if isPendingItemConfigKey(key) {
		if err := config.ValidatePendingItemKey(key, value); err != nil {
			r.send(fmt.Sprintf("[%s] Configure failed: %v", r.hostname, err))
			return
		}
	}
	err := r.configureAudited(key, value, at)
	var refused *configureRefused
	if errors.As(err, &refused) {
		r.send(fmt.Sprintf("[%s] Refused: %s", r.hostname, refused.msg))
		return
	}
	if err != nil {
		r.send(fmt.Sprintf("[%s] Configure failed: %v", r.hostname, err))
	} else {
		r.send(fmt.Sprintf("[%s] Set %s = %s. Restart may be required.", r.hostname, key, value))
	}
}

// handleConfigurePlatformContext applies "platform_context enabled on|off" and
// "platform_context note <text>" through the same configure path as key=value,
// and replies with what changed.
func (r *Router) handleConfigurePlatformContext(text string) {
	pc, _ := parsePlatformContextConfigure(text)
	if pc.Err != "" {
		r.send(fmt.Sprintf("[%s] %s", r.hostname, pc.Err))
		return
	}
	if err := r.configureFn(pc.Key, pc.Value); err != nil {
		r.send(fmt.Sprintf("[%s] Configure failed: %v", r.hostname, err))
		return
	}
	switch pc.Key {
	case "platform_context.enabled":
		state := "off"
		if pc.Value == "true" {
			state = "on"
		}
		r.send(fmt.Sprintf("[%s] Platform context is now %s (platform_context.enabled = %s).", r.hostname, state, pc.Value))
	default:
		if pc.Value == "" {
			r.send(fmt.Sprintf("[%s] Platform context note cleared.", r.hostname))
		} else {
			r.send(fmt.Sprintf("[%s] Platform context note set to: %s", r.hostname, pc.Value))
		}
	}
}

// configureRefused is a configure write turned away by a pre-write check
// (the attempt-cost validator, the burn guard). It is replied as
// "Refused: <msg>", and still reaches the audit record as a failed attempt.
type configureRefused struct{ msg string }

func (e *configureRefused) Error() string { return e.msg }

// configureWrite runs the pre-write checks for one configure key and then
// the write itself. It is the body the audit point wraps, so a refused
// write is audited exactly like a failed one.
//
// The four attempt-cost keys refuse through the shared validator before
// anything is written: the candidate value is layered over the stored
// settings (AttemptCostState) and checked with
// config.ValidateAttemptCostSettings. On refusal the validator's message
// is sent back as-is and configureFn is never called, so nothing is
// written.
func (r *Router) configureWrite(key, value string) error {
	if verr := r.validateAttemptCostKey(key, value); verr != nil {
		return &configureRefused{msg: verr.Error()}
	}
	if err := checkMergePipelineConfigure(key, value); err != nil {
		return err
	}
	if err := checkBurnGuardConfigure(key, value); err != nil {
		return &configureRefused{msg: err.Error()}
	}
	if err := checkLaneFillConfigure(key, value); err != nil {
		return &configureRefused{msg: err.Error()}
	}
	if key == gateDrainKey {
		if err := checkGateDrainValue(value); err != nil {
			return &configureRefused{msg: err.Error()}
		}
	}
	if key == archiveGraceKey {
		if err := checkArchiveGraceValue(value); err != nil {
			return &configureRefused{msg: err.Error()}
		}
	}
	if key == archiveKeepUnmergedKey {
		if err := checkArchiveKeepUnmergedValue(value); err != nil {
			return &configureRefused{msg: err.Error()}
		}
	}
	if key == unlandedAlertEnabledKey || key == unlandedAlertThresholdKey {
		if err := checkUnlandedAlertValue(key, value); err != nil {
			return &configureRefused{msg: err.Error()}
		}
	}
	if err := checkDependencyUpdateConfigure(key, value); err != nil {
		return &configureRefused{msg: err.Error()}
	}
	if key == verifierRunCapKey {
		if err := checkVerifierRunCapValue(value); err != nil {
			return fmt.Errorf("Automaton verifier run cap: %v", err) //nolint:staticcheck // Automaton is a proper noun, as in the message the verifier-run-cap check always gave
		}
	}
	if isMergePipelineReleaseApprovalKey(key) {
		// Release approval modes are applied by the daemon through
		// SetReleaseApprovalMode, which needs the comm surface named.
		return r.configureMergePipelineReleaseMode(key, value)
	}
	return r.configureFn(key, value)
}

// configureAudited is the single audit point for the comm-channel
// configure path: it runs the real write (configureFn — a loopback REST
// PUT on the admin token) and, when the invocation is session-attributed
// (at.Caller set), records exactly one federation.ConfigAuditRecord per
// attempted write with surface "comm" — denied (capability) and failed
// writes included, with the reason. Operator (zero-attribution) traffic
// is not audited as a session write, consistent with the REST and MCP
// surfaces (admin callers skip their own audit points; the loopback PUT
// this make is admin, so the REST point skips it too). When configAudit
// is nil the audit is a silent no-op.
func (r *Router) configureAudited(key, value string, at ConfigureAttribution) error {
	body, merr := json.Marshal(map[string]any{key: value})
	// Session-attributed but the credential lacks the config:write
	// capability: the write is refused before it runs and recorded once
	// as a denied attempt naming the capability it is missing — exactly
	// as the REST fedCap gate and the MCP middleware do for their
	// surfaces.
	if at.Caller != "" && !at.ConfigWriteAllowed {
		reason := at.DenyReason
		if reason == "" {
			reason = "denied: missing capability " + federation.CapConfigWrite
		}
		if r.configAudit != nil {
			rec := federation.ConfigAuditRecord{
				Surface: "comm",
				Tool:    "configure",
				Caller:  at.Caller,
				Allowed: false,
				Reason:  reason,
			}
			if merr == nil {
				rec.Keys, rec.Values = federation.ExtractConfigPatch(body)
			}
			r.configAudit.Record(rec)
		}
		return fmt.Errorf("%s", reason)
	}
	err := r.configureWrite(key, value)
	if at.Caller == "" || r.configAudit == nil {
		return err
	}
	rec := federation.ConfigAuditRecord{
		Surface: "comm",
		Tool:    "configure",
		Caller:  at.Caller,
		Allowed: err == nil,
	}
	if merr == nil {
		rec.Keys, rec.Values = federation.ExtractConfigPatch(body)
	}
	if err != nil {
		rec.Reason = "denied: " + err.Error()
	}
	r.configAudit.Record(rec)
	return err
}

func (r *Router) handleCapacity() {
	// Through the REST loopback the reply is the same text the CLI prints.
	if r.webPort != 0 {
		body, err := r.commGet("/api/capacity", nil)
		if err != nil {
			r.reply("capacity failed", err.Error())
			return
		}
		text, err := autonomous.FormatCapacityText([]byte(body))
		if err != nil {
			r.reply("capacity failed", err.Error())
			return
		}
		r.reply("Capacity:", strings.TrimRight(text+PoolSummaryLine([]byte(body)), "\n"))
		return
	}
	if r.capacityFn == nil {
		r.send(fmt.Sprintf("[%s] Capacity admission not available.", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] Capacity:\n%s", r.hostname, r.capacityFn()))
}

// PoolSummaryLine is shared with the CLI; it is empty for a daemon that sends
// no pool_summary.
func PoolSummaryLine(body []byte) string {
	var c struct {
		Summary *struct {
			FreeSlots int    `json:"free_slots"`
			NextNode  string `json:"next_node"`
		} `json:"pool_summary"`
	}
	if json.Unmarshal(body, &c) != nil || c.Summary == nil {
		return ""
	}
	node := c.Summary.NextNode
	if node == "" {
		node = "none"
	}
	return fmt.Sprintf("Free worker slots: %d; next worker node: %s\n", c.Summary.FreeSlots, node)
}

// handleCapacityAdmission answers "capacity admission <backend> [node] [model]"
// through the REST loopback, with the text the CLI prints.
func (r *Router) handleCapacityAdmission(args string) {
	f := strings.Fields(args)
	if len(f) == 0 || len(f) > 3 {
		r.send(fmt.Sprintf("[%s] Usage: capacity admission <backend> [node] [model]", r.hostname))
		return
	}
	q := url.Values{"backend": {f[0]}}
	if len(f) > 1 {
		q.Set("node", f[1])
	}
	if len(f) > 2 {
		q.Set("model", f[2])
	}
	body, err := r.commGet("/api/capacity/admission", q)
	if err != nil {
		r.reply("capacity admission failed", err.Error())
		return
	}
	text, err := capacity.FormatDecisionJSON([]byte(body))
	if err != nil {
		r.reply("capacity admission failed", err.Error())
		return
	}
	r.reply("Capacity admission:", text)
}

func (r *Router) handleStats() {
	if r.statsFn == nil {
		r.send(fmt.Sprintf("[%s] Stats not available.", r.hostname))
		return
	}
	r.send(fmt.Sprintf("[%s] System Stats:\n%s", r.hostname, r.statsFn()))
}

// Run starts the router, subscribing to Signal messages and dispatching them.
// Blocks until ctx is cancelled.
func (r *Router) Run(ctx context.Context) error {
	fmt.Printf("[%s] Router (%s) listening on group: %q\n", r.hostname, r.backend.Name(), r.groupID)
	// Only set default callbacks if none have been wired up yet.
	// When the HTTP server is enabled, main.go sets combined callbacks before
	// calling Run, so we skip re-setting them here.
	if r.manager.StateChangeHandler() == nil {
		r.manager.SetStateChangeHandler(r.HandleStateChange)
	}
	if r.manager.NeedsInputHandler() == nil {
		r.manager.SetNeedsInputHandler(r.HandleNeedsInput)
	}

	// Subscribe to messages
	return r.backend.Subscribe(ctx, r.handleMessage)
}

// handleMessage processes an incoming message.
func (r *Router) handleMessage(msg messaging.Message) {
	r.processMessage(msg, ConfigureAttribution{})
}

// processMessage is the real message processor. at is the
// session-attribution for this message (zero = operator/admin traffic,
// which is not audited as a session write); it only affects the
// configure path's audit point (BL110).
func (r *Router) processMessage(msg messaging.Message, at ConfigureAttribution) {
	// Only process messages from our configured group
	if msg.GroupID != r.groupID {
		// Log mismatches for debugging (use -v flag to see)
		if msg.GroupID != "" {
			fmt.Printf("[%s] [debug] Message from group %q (expected %q) — ignoring\n",
				r.hostname, msg.GroupID, r.groupID)
		}
		return
	}

	// Transcribe audio attachments into text before processing
	if r.transcriber != nil && len(msg.Attachments) > 0 {
		for _, att := range msg.Attachments {
			if !att.IsAudio() || att.FilePath == "" {
				continue
			}
			fmt.Printf("[%s] [%s] Voice message received, transcribing…\n", r.hostname, msg.Backend)
			text, err := r.transcriber.Transcribe(context.Background(), att.FilePath)
			// Clean up temp file after transcription
			_ = os.Remove(att.FilePath)
			if err != nil {
				fmt.Printf("[%s] [%s] Transcription failed: %v\n", r.hostname, msg.Backend, err)
				r.send(fmt.Sprintf("[%s] Voice transcription failed: %v", r.hostname, err))
				return
			}
			if text == "" {
				r.send(fmt.Sprintf("[%s] Voice message was empty (no speech detected).", r.hostname))
				return
			}
			r.send(fmt.Sprintf("[%s] Voice: %s", r.hostname, text))
			msg.Text = text
			break // only transcribe the first audio attachment
		}
	}

	// Describe image attachments into text before processing (BL368)
	if r.visioner != nil && len(msg.Attachments) > 0 {
		for _, att := range msg.Attachments {
			if !att.IsImage() || att.FilePath == "" {
				continue
			}
			fmt.Printf("[%s] [%s] Image attachment received, describing…\n", r.hostname, msg.Backend)
			imageData, readErr := os.ReadFile(att.FilePath)
			_ = os.Remove(att.FilePath)
			if readErr != nil {
				fmt.Printf("[%s] [%s] Image read failed: %v\n", r.hostname, msg.Backend, readErr)
				r.send(fmt.Sprintf("[%s] Image read failed: %v", r.hostname, readErr))
				return
			}
			desc, descErr := r.visioner.Describe(context.Background(), imageData, att.ContentType, "")
			if descErr != nil {
				fmt.Printf("[%s] [%s] Image description failed: %v\n", r.hostname, msg.Backend, descErr)
				r.send(fmt.Sprintf("[%s] Image description failed: %v", r.hostname, descErr))
				return
			}
			if desc == "" {
				r.send(fmt.Sprintf("[%s] Image attachment could not be described.", r.hostname))
				return
			}
			// BL368 Phase 4 — for remember: commands, inject the image description
			// INTO the command body so it parses correctly and stores with memory.
			lower := strings.ToLower(strings.TrimSpace(msg.Text))
			if strings.HasPrefix(lower, "remember:") {
				rest := strings.TrimSpace(msg.Text[len("remember:"):])
				if rest != "" {
					msg.Text = "remember: [image: " + desc + "] " + rest
				} else {
					msg.Text = "remember: [image: " + desc + "]"
				}
			} else {
				injected := "[image: " + desc + "]"
				if msg.Text != "" {
					msg.Text = injected + "\n" + msg.Text
				} else {
					msg.Text = injected
				}
			}
			break // only describe the first image attachment
		}
	}

	// The message text stays out of the log: it can be a command or a secret.
	fmt.Printf("[%s] [%s] Received a message of %d characters\n", r.hostname, msg.Backend, len(msg.Text))
	if r.chanTracker != nil {
		r.chanTracker.RecordRecv(len(msg.Text))
	}

	// Check if an active wizard is waiting for a response in this group
	if r.wizardMgr != nil && r.wizardMgr.HandleMessage(msg.GroupID, msg.Text) {
		return
	}

	cmd := r.parseMessage(msg.Text)
	cmd.ByAgent = strings.HasPrefix(at.Caller, "session:")

	switch cmd.Type {
	case CmdNew:
		r.handleNew(cmd)
	case CmdList:
		r.handleList(cmd.Text)
	case CmdSessionGroups:
		r.handleSessionGroups(cmd.Text)
	case CmdStatus:
		r.handleStatus(cmd)
	case CmdSend:
		r.handleSend(cmd)
	case CmdKill:
		r.handleKill(cmd)
	case CmdPriority:
		r.handlePriority(cmd)
	case CmdTail:
		r.handleTail(cmd)
	case CmdAttach:
		r.handleAttach(cmd)
	case CmdSetup:
		r.handleSetup(cmd, msg.GroupID)
	case CmdVersion:
		r.handleVersion()
	case CmdRestart:
		r.handleRestart(cmd)
	case CmdUpdateCheck:
		r.handleUpdateCheck()
	case CmdSchedule:
		r.handleSchedule(cmd)
	case CmdOutputFilter:
		r.handleOutputFilter(cmd)
	case CmdScheduleSpawn: // GH#128
		r.handleScheduleSpawn(cmd)
	case CmdAlerts:
		r.handleAlerts(cmd)
	case CmdStats:
		r.handleStats()
	case CmdCapacity:
		r.handleCapacity()
	case CmdCapacityAdmission:
		r.handleCapacityAdmission(cmd.Text)
	case CmdProgress:
		r.handleProgress(cmd.Text)
	case CmdTimeline:
		r.handleTimeline(cmd.Text)
	case CmdConfigure:
		r.handleConfigureAttributed(cmd, at)
	case CmdCopy:
		r.handleCopy(cmd)
	case CmdPrompt:
		r.handlePrompt(cmd)
	case CmdRemember:
		r.handleRemember(cmd)
	case CmdRecall:
		r.handleRecall(cmd)
	case CmdMemories:
		switch cmd.Text {
		case "tunnels", "__tunnels__":
			r.handleTunnels()
		case "reindex":
			r.handleMemReindex()
		case "stats":
			r.handleMemoryStats()
		case "export":
			r.handleMemoryExport()
		default:
			r.handleMemories(cmd)
		}
	case CmdForget:
		r.handleForget(cmd)
	case CmdLearnings:
		r.handleLearnings(cmd)
	case CmdResearch:
		r.handleResearch(cmd)
	case CmdPipeline:
		r.handlePipeline(cmd)
	case CmdKG:
		r.handleKG(cmd)
	case CmdMemReindex:
		r.handleMemReindex()
	// v5.27.0 — mempalace alignment chat handlers.
	case CmdMemPin:
		r.handleMemPin(cmd)
	case CmdMemSweep:
		r.handleMemSweep(cmd)
	case CmdMemSpell:
		r.handleMemSpell(cmd)
	case CmdMemExtract:
		r.handleMemExtract(cmd)
	case CmdMemSchema:
		r.handleMemSchema()
	case CmdReload:
		r.handleReload(cmd)
	case CmdChannelInfo:
		r.handleChannelInfo()
	case CmdChannelDiagnostics:
		r.handleChannelDiagnostics()
	case CmdProfile:
		r.handleProfile(cmd)
	case CmdProject:
		r.handleProjectCmd(cmd)
	case CmdAgent:
		r.handleAgent(cmd)
	case CmdBind:
		r.handleBind(cmd)
	case CmdSession:
		r.handleSessionCmd(cmd)
	// Sprint Sx2 — comm parity for v3.5–v3.7 endpoints.
	case CmdRest:
		if !r.handleRequestRest(cmd, at.Caller) && !r.handleDeliveryRest(cmd, at.Caller) {
			r.handleRest(cmd)
		}
	case CmdCost:
		r.handleCostCmd(cmd)
	case CmdCostReport:
		r.handleCostReportCmd(cmd)
	case CmdCostCharts:
		r.handleCostChartsCmd(cmd)
	case CmdTrace:
		r.handleTraceCmd(cmd)
	case CmdCooldown:
		r.handleCooldown(cmd)
	case CmdDelivery:
		r.handleDelivery(cmd, at.Caller)
	case CmdRequest:
		r.handleRequest(cmd, at.Caller)
	case CmdAcceptance:
		r.handleAcceptance(cmd)
	case CmdOperation:
		r.handleOperation(cmd)
	case CmdPause:
		r.handlePause(cmd)
	case CmdResume:
		r.handleResume(cmd)
	case CmdUsageBackoff:
		r.handleUsageBackoff(cmd)
	case CmdBudget:
		r.handleBudget(cmd)
	case CmdUsage:
		r.handleUsage(cmd)
	case CmdStale:
		r.handleStale(cmd)
	case CmdPeers:
		r.handlePeers(cmd)
	case CmdAutonomous:
		// The autonomous comm verbs (triage, repo-ci-watch, supervisor-watch, security-failure, tags,
		// templates, lane-fill, ...) take their verb dispatch in
		// handleAutonomous — this is the command-level dispatch.
		r.handleAutonomous(cmd)
	case CmdQuestion:
		r.handleQuestion(cmd, at.Caller)
	case CmdAudit:
		r.handleAudit(cmd)
	case CmdDashboardConsole:
		r.handleDashboardConsole()
	case CmdDashboardArc:
		r.handleDashboardArc()
	case CmdDashboardData:
		r.handleDashboardData(cmd)
	case CmdPacks:
		r.handlePacks(cmd)
	// BL220 — Configuration Accessibility Rule gap closures.
	case CmdOrchestrator:
		r.handleOrchestrator(cmd)
	case CmdPlugins:
		r.handlePlugins(cmd)
	case CmdPluginStatus:
		r.handlePluginStatus(cmd)
	case CmdTemplates:
		r.handleTemplates(cmd)
	case CmdRouting:
		r.handleRouting(cmd)
	case CmdChannelRouting:
		r.handleChannelRoutingCmd(cmd)
	case CmdDeviceAlias:
		r.handleDeviceAlias(cmd)
	case CmdSplash:
		r.handleSplash(cmd)
	case CmdDetection:
		r.handleDetection(cmd)
	case CmdObserver:
		r.handleObserver(cmd)
	case CmdAnalytics:
		r.handleAnalytics(cmd)
	case CmdTooling:
		r.handleTooling(cmd)
	case CmdSecrets:
		r.handleSecretsCmd(cmd)
	case CmdDocs:
		r.handleDocsCmd(cmd)
	case CmdTailscale:
		r.handleTailscaleCmd(cmd)
	case CmdSkills:
		r.handleSkillsCmd(cmd)
	case CmdIdentity:
		r.handleIdentityCmd(cmd)
	case CmdAlgorithm:
		r.handleAlgorithmCmd(cmd)
	case CmdEvals:
		r.handleEvalsCmd(cmd)
	case CmdCouncil:
		r.handleCouncilCmd(cmd)
	case CmdAcme: // BL397
		r.handleAcmeCmd(cmd)
	case CmdCompute:
		r.handleComputeCmd(cmd)
	case CmdLLM:
		r.handleLLMCmd(cmd)
	case CmdMemory:
		r.handleMemoryCmd(cmd)
	case CmdWebSearch:
		r.handleWebSearchCmd(cmd)
	case CmdTelemetry: // BL303 S1
		r.handleTelemetryCmd(cmd)
	case CmdGuardrail: // BL303 S2
		r.handleGuardrailCmd(cmd)
	case CmdRetry: // BL410 Phase 1 remediation
		r.handleRetryCmd(cmd)
	case CmdAutomation:
		r.handleAutomationCmd(cmd)
	case CmdMCPRes: // BL302 S1
		r.handleMCPResCmd(cmd)
	case CmdServer: // BL312 S1
		r.handleServerCmd(cmd)
	case CmdFederation: // BL316 S2
		r.handleFederationCmd(cmd)
	case CmdExitHook: // BL356
		r.handleExitHookCmd(cmd)
	case CmdQueue: // BL357
		r.handleQueueCmd(cmd)
	case CmdDiscussionSub: // BL358
		r.handleDiscussionSubCmd(cmd)
	case CmdResultStore: // BL360
		r.handleResultCmd(cmd)
	case CmdScheduleResults:
		r.handleScheduleResultsCmd(cmd)
	case CmdHelp:
		r.send(HelpText(r.hostname))
	default:
		// Operator questions (decision item 23) — bare-reply rule: when
		// exactly one question is open, a plain option number/label
		// answers it; with several open it is refused and the open
		// questions listed. Not a bare reply, or the daemon is
		// unreachable: fall through to the existing plain-text handling.
		if r.tryQuestionBareReply(msg.Text, at.Caller) {
			return
		}

		// BL244 — plugin-declared comm commands take priority over implicit send.
		if r.pluginReg != nil {
			parts := strings.Fields(msg.Text)
			if len(parts) > 0 {
				verb := strings.ToLower(parts[0])
				if method, route, _, ok := r.pluginReg.CommCommandRoute(verb); ok {
					var out string
					var err error
					if method == "GET" {
						out, err = r.commGet(route, nil)
					} else {
						body := strings.TrimSpace(msg.Text[len(parts[0]):])
						out, err = r.commJSON(method, route, body)
					}
					if err != nil {
						r.send(fmt.Sprintf("[plugin] %v", err))
					} else {
						r.send(out)
					}
					return
				}
			}
		}
		// If exactly one session on this host is waiting for input,
		// treat any unrecognised message as the reply.
		r.handleImplicitSend(msg.Text)
	}
}

func (r *Router) handleSetup(cmd Command, groupID string) {
	if r.wizardMgr == nil {
		r.send(fmt.Sprintf("[%s] Setup wizards are not available in this context.", r.hostname))
		return
	}
	service := strings.TrimSpace(cmd.Text)
	if service == "" {
		r.send(fmt.Sprintf("[%s] Usage: setup <service>\nAvailable: signal, telegram, discord, slack, matrix, twilio, ntfy, email, webhook, github, web, server, llm <backend>, session, mcp", r.hostname))
		return
	}
	if err := r.wizardMgr.StartWizard(groupID, service, r.send); err != nil {
		r.send(fmt.Sprintf("[%s] %v", r.hostname, err))
	}
}

func (r *Router) handleAlerts(cmd Command) {
	if r.alertStore == nil {
		r.send(fmt.Sprintf("[%s] Alert store not available.", r.hostname))
		return
	}
	n := cmd.TailN
	if n <= 0 {
		n = 5
	}
	var all []*alerts.Alert
	if cmd.Text == "system" {
		all = r.alertStore.ListBySource("system")
	} else {
		all = r.alertStore.List()
	}
	if len(all) == 0 {
		r.send(fmt.Sprintf("[%s] No alerts.", r.hostname))
		return
	}
	if n > len(all) {
		n = len(all)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "[%s] Last %d alert(s):\n", r.hostname, n)
	for i, a := range all[:n] {
		sessLabel := ""
		if a.SessionID != "" {
			parts := strings.Split(a.SessionID, "-")
			sessLabel = fmt.Sprintf("[%s] ", parts[len(parts)-1])
		}
		title, body := a.Text()
		fmt.Fprintf(&sb, "  %s%s %s — %s\n",
			sessLabel, a.CreatedAt.Format("15:04:05"), strings.ToUpper(string(a.Level)), title)
		if body != "" {
			fmt.Fprintf(&sb, "    %s\n", truncate(body, 100))
		}
		if i < n-1 {
			sb.WriteString("  ────\n")
		}
	}
	r.send(sb.String())
}

// AlertText renders an alert in the comm channel format: a header line
// with host, level and title, then the body verbatim on the following
// lines. The body is never truncated or reformatted — the triage
// alert's body is the shared triage record text, and it must reach
// the chat sink intact.
func AlertText(hostname string, a *alerts.Alert) string {
	title, body := a.Text()
	out := fmt.Sprintf("[%s] ALERT [%s] %s", hostname, strings.ToUpper(string(a.Level)), title)
	if body != "" {
		out += "\n" + body
	}
	return out
}

// AlertText renders an alert for this router: the same format as the
// package AlertText, stamped with this router's host.
func (r *Router) AlertText(a *alerts.Alert) string { return AlertText(r.hostname, a) }

// SendAlert formats an alert and broadcasts it to this router's backend
// group. Called by main.go's alert listener for each active messaging
// backend. The body carries through untruncated (see AlertText).
func (r *Router) SendAlert(a *alerts.Alert) {
	// Append quick-reply hints when a session is waiting for input: the
	// answer words of its open question when it has one, otherwise the
	// saved command names.
	quickHints := ""
	if a.SessionID != "" && r.manager != nil {
		sess, ok := r.manager.GetSession(a.SessionID)
		if ok && sess.State == session.StateWaitingInput {
			if words := r.quickReplyAnswerHint(sess.ID, sess.FullID); words != "" {
				quickHints = fmt.Sprintf("\nReply: send %s: <answer>  answers: %s",
					sess.ID, words)
			} else if r.cmdLib != nil {
				if cmds := r.cmdLib.List(); len(cmds) > 0 {
					names := make([]string, 0, len(cmds))
					for _, c := range cmds {
						names = append(names, c.Name)
					}
					quickHints = fmt.Sprintf("\nReply: send %s: !<cmd>  options: %s",
						sess.ID, strings.Join(names, " | "))
				}
			}
		}
	}
	r.send(r.AlertText(a) + quickHints)
}

func (r *Router) handleVersion() {
	r.send(r.aboutText())
}

// aboutText returns ASCII art logo with version and host info.
func (r *Router) aboutText() string {
	v := r.version
	if v == "" {
		v = "unknown"
	}
	sessions := r.manager.ListSessions()
	active := 0
	for _, s := range sessions {
		if s.State == session.StateRunning || s.State == session.StateWaitingInput {
			active++
		}
	}
	return fmt.Sprintf(`
    ╔═══════════════════════════════════╗
    ║         ░▒▓ DATAWATCH ▓▒░        ║
    ║      ┌──────────────────┐        ║
    ║      │   ◉  ◎  ◉  ◎    │        ║
    ║      │  ╔══╗  ╔══╗     │        ║
    ║      │  ║◉◉║──║◎◎║     │        ║
    ║      │  ╚══╝  ╚══╝     │        ║
    ║      │    ◎  ◉  ◎  ◉   │        ║
    ║      └──────────────────┘        ║
    ║         AI Orchestration         ║
    ╠═══════════════════════════════════╣
    ║  Version:  v%-22s ║
    ║  Host:     %-22s  ║
    ║  Sessions: %d active / %-10d ║
    ║  Backend:  %-22s  ║
    ╚═══════════════════════════════════╝`, v, r.hostname, active, len(sessions), r.manager.ActiveBackend())
}

func (r *Router) handleUpdateCheck() {
	if r.checkUpdate == nil {
		v := r.version
		if v == "" {
			v = "unknown"
		}
		r.send(fmt.Sprintf("[%s] datawatch v%s (update check not available)", r.hostname, v))
		return
	}
	latest := r.checkUpdate()
	current := r.version
	if current == "" {
		current = "unknown"
	}
	switch {
	case latest == "" || !isNewerSemver(latest, current):
		r.send(fmt.Sprintf("[%s] datawatch v%s — up to date", r.hostname, current))
	default:
		r.send(fmt.Sprintf("[%s] datawatch v%s — update available: v%s\nRun `datawatch update` on the host to upgrade.", r.hostname, current, latest))
	}
}

// isNewerSemver reports whether `latest` is strictly newer than `current`
// using numeric semver part comparison. Returns false on parse errors so we
// never falsely advertise an update.
func isNewerSemver(latest, current string) bool {
	parse := func(s string) []int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		if i := strings.IndexAny(s, "-+"); i >= 0 {
			s = s[:i]
		}
		parts := strings.Split(s, ".")
		out := make([]int, len(parts))
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil
			}
			out[i] = n
		}
		return out
	}
	a, b := parse(latest), parse(current)
	if a == nil || b == nil {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// sendScheduleList replies with every pending and failed schedule, each with
// its next fire, last result and re-arm state.
func (r *Router) sendScheduleList() {
	pending := r.manager.ShownSchedules(r.schedStore.List(session.SchedPending, session.SchedFailed))
	if len(pending) == 0 {
		r.send(fmt.Sprintf("[%s] No pending scheduled items.", r.hostname))
		return
	}
	lines := []string{fmt.Sprintf("[%s] Schedules (pending and failed):", r.hostname)}
	for _, sc := range pending {
		when2 := "on input"
		if !sc.RunAt.IsZero() {
			when2 = sc.RunAt.Format("2006-01-02 15:04")
		}
		label := sc.SessionID
		if sc.Type == session.SchedTypeNewSession && sc.DeferredSession != nil {
			label = "NEW: " + sc.DeferredSession.Name
		} else if sc.Type == session.SchedTypeSpawn && sc.DeferredSession != nil {
			label = "SPAWN: " + sc.DeferredSession.Name
		}
		lines = append(lines, fmt.Sprintf("  [%s] %s @ %s: %s", sc.ID, label, when2, sc.Command))
		if sc.LastFireResult != "" || sc.RearmState != "" || sc.State == session.SchedFailed {
			lines = append(lines, "      "+sc.RearmText())
		}
	}
	r.send(strings.Join(lines, "\n"))
}

func (r *Router) handleSchedule(cmd Command) {
	if r.schedStore == nil {
		r.send(fmt.Sprintf("[%s] Scheduling is not available (no schedule store).", r.hostname))
		return
	}
	// Split Text into "when" and "command" early so guards can inspect "when".
	parts := strings.SplitN(strings.TrimSpace(cmd.Text), " ", 2)
	when := strings.ToLower(strings.TrimSpace(parts[0]))
	command := ""
	if len(parts) >= 2 {
		command = strings.TrimSpace(parts[1])
	}

	// "schedule list" needs no session target.
	if when == "list" {
		r.sendScheduleList()
		return
	}

	// BL353: sessionless cancel-by-schedule-name doesn't need a session target.
	if cmd.SessionID == "" && cmd.SessionName == "" && when != "cancel" {
		r.send(fmt.Sprintf("[%s] Usage: schedule <id>: <when> <command>\n  when: now | HH:MM | cancel <schedID>\n  BL353: schedule session_name=<n> command=<cmd> [cron=<expr>] [name=<sched-name>]\n  BL353: schedule cancel name=<sched-name>|id=<id>", r.hostname))
		return
	}
	if cmd.Text == "" && cmd.CronExpr == "" {
		r.send(fmt.Sprintf("[%s] Usage: schedule <id>: <when> <command>", r.hostname))
		return
	}

	// Handle cancel — support name= param
	if when == "cancel" {
		if command == "" {
			r.send(fmt.Sprintf("[%s] Usage: schedule <id>: cancel <schedID>", r.hostname))
			return
		}
		// Try cancel by ID; fall back to schedule name
		if err := r.schedStore.Cancel(command); err != nil {
			n := r.schedStore.CancelByScheduleName(command)
			if n == 0 {
				r.send(fmt.Sprintf("[%s] %v", r.hostname, err))
			} else {
				r.send(fmt.Sprintf("[%s] Cancelled %d scheduled command(s) named %q.", r.hostname, n, command))
			}
		} else {
			r.send(fmt.Sprintf("[%s] Scheduled command %s cancelled.", r.hostname, command))
		}
		return
	}

	if command == "" {
		r.send(fmt.Sprintf("[%s] Usage: schedule <id>: <when> <command>", r.hostname))
		return
	}

	var runAt time.Time
	// BL353: cron expression overrides when field
	if cmd.CronExpr != "" {
		if err := session.ValidateCron(cmd.CronExpr); err != nil {
			r.send(fmt.Sprintf("[%s] Invalid cron expression %q: %v", r.hostname, cmd.CronExpr, err))
			return
		}
		var err error
		runAt, err = session.CronNext(cmd.CronExpr, time.Now())
		if err != nil {
			r.send(fmt.Sprintf("[%s] Cron next error: %v", r.hostname, err))
			return
		}
	} else if when != "now" {
		// Use natural language time parser (supports "in 30m", "at 14:00", "tomorrow at 9am", etc.)
		var err error
		runAt, err = session.ParseScheduleTime(when+" "+command, time.Now())
		if err != nil {
			// Fallback: try just the "when" part
			runAt, err = session.ParseScheduleTime(when, time.Now())
			if err != nil {
				r.send(fmt.Sprintf("[%s] Invalid time %q — try: now, in 30m, at 14:00, tomorrow at 9am", r.hostname, when))
				return
			}
		}
	}

	sc, err := r.schedStore.AddFull(session.AddOptions{
		SessionID:    cmd.SessionID,
		SessionName:  cmd.SessionName,
		ScheduleName: cmd.ScheduleName,
		Command:      command,
		RunAt:        runAt,
		CronExpr:     cmd.CronExpr,
	})
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to schedule: %v", r.hostname, err))
		return
	}

	when2 := "on next input prompt"
	if !sc.RunAt.IsZero() {
		when2 = sc.RunAt.Format("2006-01-02 15:04")
	}
	ref := cmd.SessionID
	if cmd.SessionName != "" {
		ref = fmt.Sprintf("%s (name:%s)", cmd.SessionID, cmd.SessionName)
	}
	r.send(fmt.Sprintf("[%s] Scheduled [%s] for session %s at %s:\n  %s", r.hostname, sc.ID, ref, when2, command))
}

// handleScheduleSpawn handles "schedule spawn task=<t> ..." comms commands (GH#128).
func (r *Router) handleScheduleSpawn(cmd Command) {
	if r.schedStore == nil {
		r.send(fmt.Sprintf("[%s] Scheduling is not available (no schedule store).", r.hostname))
		return
	}
	if cmd.SpawnTask == "" {
		r.send(fmt.Sprintf("[%s] Usage: schedule spawn task=<task> [dir=<d>] [backend=<b>] [cron=<c>] [name=<sched-name>] [session-name=<n>]", r.hostname))
		return
	}
	if cmd.CronExpr != "" {
		if err := session.ValidateCron(cmd.CronExpr); err != nil {
			r.send(fmt.Sprintf("[%s] Invalid cron expression %q: %v", r.hostname, cmd.CronExpr, err))
			return
		}
	}
	var runAt time.Time
	if cmd.CronExpr != "" {
		var err error
		runAt, err = session.CronNext(cmd.CronExpr, time.Now())
		if err != nil {
			r.send(fmt.Sprintf("[%s] Cron next error: %v", r.hostname, err))
			return
		}
	} else if cmd.Text != "" {
		var err error
		runAt, err = session.ParseScheduleTime(cmd.Text, time.Now())
		if err != nil {
			r.send(fmt.Sprintf("[%s] Invalid time %q", r.hostname, cmd.Text))
			return
		}
	}
	sc, err := r.schedStore.AddSpawn(session.AddSpawnOptions{
		Task:         cmd.SpawnTask,
		ProjectDir:   cmd.SpawnDir,
		Backend:      cmd.SpawnBackend,
		LLMRef:       cmd.SpawnLLMRef,
		Model:        cmd.SpawnModel,
		Effort:       cmd.SpawnEffort,
		SessionName:  cmd.SessionName,
		ScheduleName: cmd.ScheduleName,
		CronExpr:     cmd.CronExpr,
		RunAt:        runAt,
		OneShot:      cmd.SpawnOneShot,
		Ephemeral:    cmd.SpawnEphemeral,
		Git:          cmd.SpawnGit,
	})
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to schedule spawn: %v", r.hostname, err))
		return
	}
	when2 := "immediately"
	if !sc.RunAt.IsZero() {
		when2 = sc.RunAt.Format("2006-01-02 15:04")
	}
	label := sc.ID
	if sc.ScheduleName != "" {
		label = fmt.Sprintf("%s (%s)", sc.ID, sc.ScheduleName)
	}
	extra := ""
	if cmd.CronExpr != "" {
		extra = fmt.Sprintf(" [recurring: %s]", cmd.CronExpr)
	}
	r.send(fmt.Sprintf("[%s] Spawn scheduled [%s]: %q fires %s%s.", r.hostname, label, cmd.SpawnTask, when2, extra))
}

func (r *Router) handleNew(cmd Command) {
	if cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: new: <task description>\n  new: @server: <task> — start on remote server", r.hostname))
		return
	}

	// Route to remote server if @server specified
	if cmd.Server != "" && r.remote != nil {
		responses, err := r.remote.ForwardCommand(cmd.Server, "new: "+cmd.Text)
		if err != nil {
			r.send(fmt.Sprintf("[%s] Remote %s: %v", r.hostname, cmd.Server, err))
			return
		}
		for _, resp := range responses {
			r.send(resp)
		}
		return
	}

	// v7.0.0-alpha.21 (#259) — when operator picked an LLM (and optional
	// ComputeNode), forward through the REST API so handleStartSession
	// runs the same validation + cascade-resolve as the PWA/CLI paths.
	// v8.8.3 — also forward when chrome=true is set.
	// v8.10.0 — also forward when parent/kill_children are set.
	// Otherwise fall through to the direct manager.Start (legacy path).
	if cmd.PriorityErr != "" {
		r.send(fmt.Sprintf("[%s] Failed to start session: %s", r.hostname, cmd.PriorityErr))
		return
	}
	if cmd.ModelErr != "" {
		r.send(fmt.Sprintf("[%s] Failed to start session: %s", r.hostname, cmd.ModelErr))
		return
	}
	if (cmd.LLMRef != "" || cmd.Chrome || cmd.ParentID != "" || cmd.KillChildren || cmd.HasPriority || cmd.Model != "") && r.webPort > 0 {
		body := map[string]any{"task": cmd.Text, "llm": cmd.LLMRef}
		if cmd.ComputeNodeRef != "" {
			body["compute_node"] = cmd.ComputeNodeRef
		}
		if cmd.ProjectDir != "" {
			body["project_dir"] = cmd.ProjectDir
		}
		if cmd.Chrome {
			body["chrome"] = true
		}
		if cmd.Git {
			body["git"] = true
		}
		if cmd.ParentID != "" {
			body["parent_id"] = cmd.ParentID
		}
		if cmd.KillChildren {
			body["kill_children"] = true
		}
		if cmd.HasPriority {
			body["priority"] = cmd.Priority
		}
		if cmd.Model != "" {
			body["model"] = cmd.Model
		}
		bodyJSON, _ := json.Marshal(body)
		out, err := r.commStart(string(bodyJSON), cmd.ByAgent)
		if err != nil {
			r.send(fmt.Sprintf("[%s] Failed to start session: %v", r.hostname, err))
			return
		}
		r.send(fmt.Sprintf("[%s] Started session via llm=%s%s for: %s\n%s",
			r.hostname, cmd.LLMRef,
			func() string {
				if cmd.ComputeNodeRef != "" {
					return " compute=" + cmd.ComputeNodeRef
				}
				return ""
			}(),
			cmd.Text, out))
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	startOpts := &session.StartOptions{}
	if cmd.Chrome {
		t := true
		startOpts.Chrome = &t
	}
	if cmd.Git {
		startOpts.Git = true
	}
	if cmd.ParentID != "" {
		startOpts.ParentID = cmd.ParentID
	}
	if cmd.KillChildren {
		startOpts.KillChildren = true
	}
	if cmd.ByAgent {
		startOpts.RequireUse = session.UseTaskWork
	}
	startOpts.Priority = cmd.Priority
	if cmd.Model != "" {
		startOpts.Model = cmd.Model
	}
	sess, err := r.manager.Start(ctx, cmd.Text, r.groupID, cmd.ProjectDir, startOpts)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Failed to start session: %v", r.hostname, err))
		return
	}
	r.send(fmt.Sprintf("[%s][%s] Started session for: %s\nTmux: %s\nAttach: %s",
		r.hostname, sess.ID, cmd.Text, sess.TmuxSession, session.TmuxAttachCommand(sess.TmuxSession, r.manager.DataDir())))
}

// handleList answers the chat `list` command. After the optional active or
// inactive state filter it accepts repeatable tag=<tag> tokens and a
// tag_match=any|all token; the tag filter counts the session's own tags and
// the tags it inherits from the Automaton that spawned it.
func (r *Router) handleList(filter string) {
	stateFilter := ""
	tagMatch := ""
	var tags []string
	for _, tok := range strings.Fields(filter) {
		tok = strings.TrimPrefix(tok, "--")
		switch {
		case strings.HasPrefix(tok, "tag="):
			if v := strings.TrimSpace(strings.TrimPrefix(tok, "tag=")); v != "" {
				tags = append(tags, v)
			}
		case strings.HasPrefix(tok, "tag_match="):
			tagMatch = strings.TrimSpace(strings.TrimPrefix(tok, "tag_match="))
		case tok == "active" || tok == "inactive" || tok == "":
			stateFilter = tok
		default:
			r.send(fmt.Sprintf("[%s] list: unknown argument %q (filters: active|inactive, tag=<tag>, tag_match=any|all)", r.hostname, tok))
			return
		}
	}
	if tagMatch != "" && tagMatch != "any" && tagMatch != "all" {
		r.send(fmt.Sprintf("[%s] list: tag_match must be any or all", r.hostname))
		return
	}
	doneStates := map[session.State]bool{
		session.StateComplete: true,
		session.StateFailed:   true,
		session.StateKilled:   true,
	}
	filterFn := func(s *session.Session) bool {
		switch stateFilter {
		case "active":
			return !doneStates[s.State]
		case "inactive":
			return doneStates[s.State]
		}
		return true
	}
	sessions := r.manager.ListSessions()
	if len(tags) > 0 {
		filter := session.SessionFilter{Tags: tags, TagMatch: tagMatch}
		sessions = r.manager.ListSessionsFiltered(filter)
	}

	var mine []*session.Session
	for _, s := range sessions {
		if s.Hostname == r.hostname && filterFn(s) {
			mine = append(mine, s)
		}
	}

	var sb strings.Builder

	// Local sessions
	if len(mine) > 0 {
		fmt.Fprintf(&sb, "[%s] Sessions (%d):\n", r.hostname, len(mine))
		for i, s := range mine {
			name := s.Name
			if name == "" {
				name = truncate(s.Task, 40)
			}
			if name == "" {
				name = "(no task)"
			}
			fmt.Fprintf(&sb, "  [%s] %s | %s | %s | %s",
				s.ID, s.State, s.BackendFamily, s.UpdatedAt.Format("15:04"), name)
			if s.State == session.StateWaitingInput {
				sb.WriteString(" ⚠ INPUT")
			}
			// BL355: zombie indicator — Claude process dead in active session
			if s.ClaudeAlive != nil && !*s.ClaudeAlive {
				sb.WriteString(" [ZOMBIE]")
			}
			if s.ParentID != "" {
				// Show short parent ID (4-char hex after the last "-")
				parentShort := s.ParentID
				if idx := strings.LastIndex(parentShort, "-"); idx >= 0 {
					parentShort = parentShort[idx+1:]
				}
				fmt.Fprintf(&sb, " ↳ child of [%s]", parentShort)
			}
			// BL116 — surface scheduled-command count when the
			// schedule store is wired.
			if r.schedStore != nil {
				if n := r.schedStore.CountForSession(s.FullID); n > 0 {
					fmt.Fprintf(&sb, " 📅 %d scheduled", n)
				}
			}
			sb.WriteByte('\n')
			if i < len(mine)-1 {
				sb.WriteString("  ────\n")
			}
		}
	}

	// Remote sessions (proxy mode)
	if r.remote != nil && r.remote.HasServers() {
		remoteSessions := r.remote.ListAllSessions()
		for serverName, remoteSess := range remoteSessions {
			var filtered []*session.Session
			for _, s := range remoteSess {
				if filterFn(s) {
					filtered = append(filtered, s)
				}
			}
			if len(filtered) == 0 {
				fmt.Fprintf(&sb, "[%s] Sessions (0): idle\n", serverName)
				continue
			}
			fmt.Fprintf(&sb, "[%s] Sessions (%d):\n", serverName, len(filtered))
			for i, s := range filtered {
				name := s.Name
				if name == "" {
					name = truncate(s.Task, 40)
				}
				if name == "" {
					name = "(no task)"
				}
				fmt.Fprintf(&sb, "  [%s] %s | %s | %s | %s",
					s.ID, s.State, s.BackendFamily, s.UpdatedAt.Format("15:04"), name)
				if s.State == session.StateWaitingInput {
					sb.WriteString(" ⚠ INPUT")
				}
				sb.WriteByte('\n')
				if i < len(filtered)-1 {
					sb.WriteString("  ────\n")
				}
			}
		}
	}

	if sb.Len() == 0 {
		label := "sessions"
		if filter != "" {
			label = filter + " sessions"
		}
		r.send(fmt.Sprintf("[%s] No %s.", r.hostname, label))
		return
	}
	r.send(sb.String())
}

func (r *Router) handleStatus(cmd Command) {
	if cmd.SessionID == "" {
		r.send(fmt.Sprintf("[%s] Usage: status <id>", r.hostname))
		return
	}

	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		// Try remote servers
		if r.tryRemoteCommand(cmd.SessionID, "status "+cmd.SessionID) {
			return
		}
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}

	out, err := r.manager.TailOutput(sess.FullID, r.tailLines)
	if err != nil {
		r.send(fmt.Sprintf("[%s][%s] Error reading output: %v", r.hostname, sess.ID, err))
		return
	}

	r.send(fmt.Sprintf("[%s][%s] State: %s\nTask: %s\n---\n%s",
		r.hostname, sess.ID, sess.State, sess.Task, out))
}

func (r *Router) handleSend(cmd Command) {
	if cmd.SessionID == "" || cmd.Text == "" {
		r.send(fmt.Sprintf("[%s] Usage: send <id>: <message>", r.hostname))
		return
	}

	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		// Try remote servers
		if r.tryRemoteCommand(cmd.SessionID, "send "+cmd.SessionID+": "+cmd.Text) {
			return
		}
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}

	// Expand saved commands: !name or /name looks up the command library
	text := cmd.Text
	text = r.expandSavedCommand(text)

	if r.tryQuickReplyQuestion(sess.ID, sess.FullID, cmd.Text, text) {
		return
	}

	if err := r.manager.SendInput(sess.FullID, text, r.backend.Name()); err != nil {
		r.send(fmt.Sprintf("[%s][%s] Failed to send input: %v", r.hostname, sess.ID, err))
		return
	}
	r.send(fmt.Sprintf("[%s][%s] Input sent.", r.hostname, sess.ID))
}

// expandSavedCommand checks if text starts with ! or / and expands it
// from the saved command library. Returns original text if no match.
// Special handling: \n → empty string (SendInput appends Enter),
// \x03 and other control chars are preserved.
func (r *Router) expandSavedCommand(text string) string {
	if r.cmdLib == nil {
		return text
	}
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 2 {
		return text
	}
	prefix := trimmed[0]
	if prefix != '!' && prefix != '/' {
		return text
	}
	name := strings.ToLower(trimmed[1:])
	for _, c := range r.cmdLib.List() {
		if strings.ToLower(c.Name) == name {
			cmd := c.Command
			// Normalize: \n means "just press Enter" → empty string
			// (SendInput always appends Enter, so empty = Enter only)
			if cmd == "\n" || cmd == "\\n" || cmd == "" {
				return ""
			}
			return cmd
		}
	}
	// No match — return original text without prefix
	return text
}

// handleBind wires a session to a parent-spawned worker agent
// (F10 sprint 3.6). Usage: "bind <session-id> <agent-id>" or
// "bind <session-id> -" / "bind <session-id>" to unbind.
func (r *Router) handleBind(cmd Command) {
	if cmd.SessionID == "" {
		r.send(fmt.Sprintf("[%s] Usage: bind <session-id> <agent-id>  (use - to unbind)", r.hostname))
		return
	}
	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}
	if cmd.BindAgentID != "" && r.agentMgr != nil {
		if a := r.agentMgr.Get(cmd.BindAgentID); a == nil {
			r.send(fmt.Sprintf("[%s] Agent %s not found.", r.hostname, cmd.BindAgentID))
			return
		}
	}
	if err := r.manager.SetAgentBinding(sess.FullID, cmd.BindAgentID); err != nil {
		r.send(fmt.Sprintf("[%s] bind failed: %v", r.hostname, err))
		return
	}
	if cmd.BindAgentID == "" {
		r.send(fmt.Sprintf("[%s][%s] Session unbound from agent.", r.hostname, sess.ID))
		return
	}
	if r.agentMgr != nil {
		_ = r.agentMgr.MarkSessionBound(cmd.BindAgentID, sess.FullID)
	}
	r.send(fmt.Sprintf("[%s][%s] Session bound to agent %s.", r.hostname, sess.ID, cmd.BindAgentID))
}

func (r *Router) handleKill(cmd Command) {
	if cmd.SessionID == "" {
		r.send(fmt.Sprintf("[%s] Usage: kill <id>", r.hostname))
		return
	}

	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		if r.tryRemoteCommand(cmd.SessionID, "kill "+cmd.SessionID) {
			return
		}
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}

	why := session.EndReason{Caller: endCallerCommChannelKill, Reason: "comm channel kill from " + r.commChannelName()}
	if err := r.manager.EndSession(sess.FullID, why); err != nil {
		r.send(fmt.Sprintf("[%s][%s] Failed to kill: %v", r.hostname, sess.ID, err))
		return
	}
	r.send(fmt.Sprintf("[%s][%s] Session killed.", r.hostname, sess.ID))
}

func (r *Router) handlePriority(cmd Command) {
	if cmd.SessionID == "" || !cmd.HasPriority {
		r.send(fmt.Sprintf("[%s] Usage: priority <id> <integer>", r.hostname))
		return
	}
	if cmd.PriorityErr != "" {
		r.send(fmt.Sprintf("[%s] Failed to set priority: %s", r.hostname, cmd.PriorityErr))
		return
	}
	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		if r.tryRemoteCommand(cmd.SessionID, fmt.Sprintf("priority %s %d", cmd.SessionID, cmd.Priority)) {
			return
		}
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}
	if err := r.manager.SetPriority(sess.FullID, cmd.Priority); err != nil {
		r.send(fmt.Sprintf("[%s][%s] Failed to set priority: %v", r.hostname, sess.ID, err))
		return
	}
	r.send(fmt.Sprintf("[%s][%s] Priority set to %d.", r.hostname, sess.ID, cmd.Priority))
}

func (r *Router) handleTail(cmd Command) {
	if cmd.SessionID == "" {
		r.send(fmt.Sprintf("[%s] Usage: tail <id> [n]", r.hostname))
		return
	}

	n := cmd.TailN
	if n <= 0 {
		n = r.tailLines
	}

	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		tailCmd := fmt.Sprintf("tail %s %d", cmd.SessionID, n)
		if r.tryRemoteCommand(cmd.SessionID, tailCmd) {
			return
		}
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}

	out, err := r.manager.TailOutput(sess.FullID, n)
	if err != nil {
		r.send(fmt.Sprintf("[%s][%s] Error reading output: %v", r.hostname, sess.ID, err))
		return
	}
	r.send(fmt.Sprintf("[%s][%s] Last %d lines:\n%s", r.hostname, sess.ID, n, out))
}

func (r *Router) handleAttach(cmd Command) {
	if cmd.SessionID == "" {
		r.send(fmt.Sprintf("[%s] Usage: attach <id>", r.hostname))
		return
	}

	sess, ok := r.manager.GetSession(cmd.SessionID)
	if !ok {
		r.send(fmt.Sprintf("[%s] Session %s not found.", r.hostname, cmd.SessionID))
		return
	}

	r.send(fmt.Sprintf("[%s][%s] Run on %s:\n  %s",
		r.hostname, sess.ID, sess.Hostname, session.TmuxAttachCommand(sess.TmuxSession, r.manager.DataDir())))
}

// handleImplicitSend routes an unrecognised message to the single waiting session, if any.
func (r *Router) handleImplicitSend(text string) {
	var waiting []*session.Session
	for _, s := range r.manager.ListSessions() {
		if s.State == session.StateWaitingInput && s.Hostname == r.hostname {
			waiting = append(waiting, s)
		}
	}

	switch len(waiting) {
	case 0:
		// Nothing to do — message is noise
	case 1:
		expanded := r.expandSavedCommand(text)
		// The message named no session. While a prompt is on screen, only a
		// plain answer is taken as meant for it: any other text plus Enter
		// would approve the preselected choice.
		if !isPlainPromptAnswer(expanded) && r.manager.ShowsConfirmationPrompt(waiting[0].FullID) {
			r.send(fmt.Sprintf("[%s][%s] Not sent: the session shows a permission or confirmation prompt. Answer yes, no or a choice number, or use send %s: <message>.", r.hostname, waiting[0].ID, waiting[0].ID))
			return
		}
		if err := r.manager.SendInput(waiting[0].FullID, expanded, r.backend.Name()); err != nil {
			r.send(fmt.Sprintf("[%s][%s] Failed to send input: %v", r.hostname, waiting[0].ID, err))
		} else {
			r.send(fmt.Sprintf("[%s][%s] Input sent.", r.hostname, waiting[0].ID))
		}
	default:
		r.send(fmt.Sprintf("[%s] Multiple sessions waiting for input. Use: send <id>: <message>", r.hostname))
	}
}

// HandleStateChange is called by the session manager when session state changes.
// It is exported so that main.go can compose it with other callbacks (e.g. WS broadcast).
func (r *Router) HandleStateChange(sess *session.Session, oldState session.State) {
	if sess.Hostname != r.hostname {
		return
	}
	label := sess.ID
	if sess.Name != "" {
		label = sess.ID + " " + sess.Name
	}
	r.send(fmt.Sprintf("[%s][%s] State: %s → %s", r.hostname, label, oldState, sess.State))
}

// HandleNeedsInput is called when a session is waiting for user input.
// It is exported so that main.go can compose it with other callbacks (e.g. WS broadcast).
func (r *Router) HandleNeedsInput(sess *session.Session, prompt string) {
	if sess.Hostname != r.hostname {
		return
	}
	label := sess.ID
	if sess.Name != "" {
		label = sess.ID + " " + sess.Name
	}
	r.send(fmt.Sprintf("[%s][%s] Needs input:\n%s\n\nReply with: send %s: <your response>",
		r.hostname, label, prompt, sess.ID))
}

// send delivers a message to the messaging backend group asynchronously.
// Runs in a goroutine so the message handler is never blocked by a slow send.
func (r *Router) send(text string) {
	if r.chanTracker != nil {
		r.chanTracker.RecordSent(len(text))
	}
	// Capture backend at call time so HandleTestMessage's backend swap
	// is visible to the goroutine even if it's scheduled after the swap reverts.
	b := r.backend
	if b == nil {
		return
	}
	go func() {
		if err := b.Send(r.groupID, text); err != nil {
			fmt.Printf("ERROR sending to %s: %v\n", b.Name(), err)
			if r.chanTracker != nil {
				r.chanTracker.RecordError()
			}
		}
	}()
}

// HandleTestMessage simulates an incoming message and captures all
// responses. Used by the API test endpoint for comm channel testing.
// The message is operator-attributed: no session credential is involved
// and the configure path (if any) is not audited as a session write.
func (r *Router) HandleTestMessage(text string) []string {
	return r.HandleAttributedTestMessage(text, ConfigureAttribution{})
}

// HandleAttributedTestMessage simulates an incoming message on behalf of
// the session or peer named by at and captures all responses — the
// daemon's session-attributed comm test-injection path (wired by
// runStart to POST /api/test/message, where the REST layer resolves the
// calling credential to at). When at names a session/peer with the
// config:write capability, a configure command lands exactly one audit
// record (surface "comm", caller = at.Caller); without the capability it
// is refused and recorded with allowed=false and the denial reason.
func (r *Router) HandleAttributedTestMessage(text string, at ConfigureAttribution) []string {
	var responses []string
	var mu sync.Mutex

	// Create a capture backend that records sends
	origBackend := r.backend
	r.backend = &captureBackend{
		name:    "test",
		capture: func(msg string) { mu.Lock(); responses = append(responses, msg); mu.Unlock() },
	}

	// Simulate the message
	r.processMessage(messaging.Message{
		ID:      "test-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		GroupID: r.groupID,
		Sender:  "test-api",
		Text:    text,
		Backend: "test",
	}, at)

	// Wait briefly for async sends
	time.Sleep(200 * time.Millisecond)

	// Restore original backend
	r.backend = origBackend

	mu.Lock()
	defer mu.Unlock()
	return responses
}

// captureBackend is a messaging.Backend that captures sent messages for testing.
type captureBackend struct {
	name    string
	capture func(string)
}

func (b *captureBackend) Name() string                                                 { return b.name }
func (b *captureBackend) Send(_, message string) error                                 { b.capture(message); return nil }
func (b *captureBackend) Subscribe(_ context.Context, _ func(messaging.Message)) error { return nil }
func (b *captureBackend) Link(_ string, _ func(string)) error                          { return nil }
func (b *captureBackend) SelfID() string                                               { return "test" }
func (b *captureBackend) Close() error                                                 { return nil }

// tryRemoteCommand checks if a session exists on a remote server and forwards
// the command. Returns true if the command was forwarded (caller should return).
func (r *Router) tryRemoteCommand(sessionID, command string) bool {
	if r.remote == nil || !r.remote.HasServers() {
		return false
	}
	serverName := r.remote.FindSession(sessionID)
	if serverName == "" {
		return false
	}
	responses, err := r.remote.ForwardCommand(serverName, command)
	if err != nil {
		r.send(fmt.Sprintf("[%s] Remote %s: %v", r.hostname, serverName, err))
		return true
	}
	for _, resp := range responses {
		r.send(resp)
	}
	return true
}

// SendDirect sends a message to the backend group without command parsing.
// Used for bundled alert messages.
func (r *Router) SendDirect(text string) {
	r.send(text)
}

// SendThreaded sends a message in a thread for the given session.
// If the backend supports threading, creates/reuses a thread per session.
// If the backend supports rich formatting, sends markdown instead of plain text.
// Falls back to SendDirect if neither is supported.
func (r *Router) SendThreaded(text, sessionFullID string, getThreadID func(string, string) string, setThreadID func(string, string, string)) {
	// If backend supports markdown but not threading, send rich text directly
	if _, ok := r.backend.(messaging.RichSender); ok {
		if _, isThreaded := r.backend.(messaging.ThreadedSender); !isThreaded {
			mdText := formatMarkdown(text)
			go r.backend.(messaging.RichSender).SendMarkdown(r.groupID, mdText) //nolint:errcheck
			return
		}
	}
	ts, ok := r.backend.(messaging.ThreadedSender)
	if !ok {
		r.send(text)
		return
	}
	backendName := r.backend.Name()
	threadID := ""
	if getThreadID != nil {
		threadID = getThreadID(sessionFullID, backendName)
	}
	if r.chanTracker != nil {
		r.chanTracker.RecordSent(len(text))
	}
	go func() {
		newThreadID, err := ts.SendThreaded(r.groupID, text, threadID)
		if err != nil {
			fmt.Printf("ERROR sending threaded to %s: %v\n", backendName, err)
			if r.chanTracker != nil {
				r.chanTracker.RecordError()
			}
			return
		}
		// Store thread ID for future replies
		if newThreadID != "" && threadID == "" && setThreadID != nil {
			setThreadID(sessionFullID, backendName, newThreadID)
		}
	}()
}

// SendWithButtons sends a message with action buttons if the backend supports it.
// Falls back to SendThreaded if buttons aren't supported.
func (r *Router) SendWithButtons(text, sessionFullID string, buttons []messaging.Button, getThreadID func(string, string) string, setThreadID func(string, string, string)) {
	bs, ok := r.backend.(messaging.ButtonSender)
	if !ok {
		// Fallback: append button hints as text
		r.SendThreaded(text, sessionFullID, getThreadID, setThreadID)
		return
	}
	backendName := r.backend.Name()
	threadID := ""
	if getThreadID != nil {
		threadID = getThreadID(sessionFullID, backendName)
	}
	if r.chanTracker != nil {
		r.chanTracker.RecordSent(len(text))
	}
	go func() {
		mdText := formatMarkdown(text)
		newThreadID, err := bs.SendWithButtons(r.groupID, mdText, buttons, threadID)
		if err != nil {
			fmt.Printf("ERROR sending buttons to %s: %v\n", backendName, err)
			return
		}
		if newThreadID != "" && threadID == "" && setThreadID != nil {
			setThreadID(sessionFullID, backendName, newThreadID)
		}
	}()
}

// SendFileInThread uploads a file in a thread if the backend supports it.
func (r *Router) SendFileInThread(filename, content, sessionFullID string, getThreadID func(string, string) string) {
	fs, ok := r.backend.(messaging.FileSender)
	if !ok {
		return // silently skip if not supported
	}
	backendName := r.backend.Name()
	threadID := ""
	if getThreadID != nil {
		threadID = getThreadID(sessionFullID, backendName)
	}
	go func() {
		if err := fs.SendFile(r.groupID, filename, content, threadID); err != nil {
			fmt.Printf("ERROR uploading file to %s: %v\n", backendName, err)
		}
	}()
}

// formatMarkdown converts a plain text alert message to markdown.
// Format: **header** on first line, task in italics, context in code block.
func formatMarkdown(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
		return text
	}
	// First line is the header: [hostname] name [id]: event
	result := "**" + lines[0] + "**"
	if len(lines) > 1 {
		result += "\n_" + lines[1] + "_" // task in italics
	}
	// If there's a --- separator followed by context, wrap in code block
	inContext := false
	var contextLines []string
	for i := 2; i < len(lines); i++ {
		if lines[i] == "---" {
			inContext = true
			continue
		}
		if inContext {
			contextLines = append(contextLines, lines[i])
		} else {
			result += "\n" + lines[i]
		}
	}
	if len(contextLines) > 0 {
		result += "\n```\n" + strings.Join(contextLines, "\n") + "\n```"
	}
	return result
}

// truncate shortens s to at most n characters, appending "..." if truncated.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// isPlainPromptAnswer reports whether text is nothing but an answer to a
// prompt: yes, no or a single choice number.
func isPlainPromptAnswer(text string) bool {
	switch t := strings.ToLower(strings.TrimSpace(text)); t {
	case "y", "n", "yes", "no", "always":
		return true
	default:
		return len(t) == 1 && t[0] >= '1' && t[0] <= '9'
	}
}
