// Package mcp exposes datawatch session management as an MCP (Model Context Protocol) server.
// This allows Cursor, Claude Desktop, VS Code, and any other MCP-compatible client to list,
// start, monitor, and interact with AI coding sessions directly from the IDE.
//
// Two transports are supported:
//
//   - stdio (default): run as a subprocess from Cursor/Claude Desktop MCP config.
//   - HTTP/SSE: remote AI clients connect over HTTPS — see MCPConfig.SSEEnabled.
//
// Exposed tools:
//
//	list_sessions       — list all sessions on this host
//	start_session       — start a new AI session for a task
//	session_output      — get the last N lines of output from a session
//	session_timeline    — get the structured event timeline for a session
//	send_input          — send text input to a session waiting for a response
//	kill_session        — terminate a session
//	rename_session      — set a human-readable name for a session
//	stop_all_sessions   — kill all running/waiting sessions
//	get_alerts          — list recent system alerts
//	create_alert        — raise a new system alert (GH#201 Phase 5)
//	mark_alert_read     — mark an alert as read
//	restart_daemon      — restart the datawatch daemon
//	get_version         — get current and latest version info
//	list_saved_commands — list the saved command library
//	send_saved_command  — send a named saved command to a session
//	schedule_add        — schedule a command for a session
//	schedule_list       — list pending scheduled commands
//	schedule_cancel     — cancel a pending scheduled command
package mcp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmz006/datawatch/internal/acme"
	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/channel"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/ops"
	dwserver "github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/shutdowncause"
	"github.com/dmz006/datawatch/internal/stats"
	"github.com/dmz006/datawatch/internal/tlsutil"
)

// producedOperations is empty until the first action moves off its hand-written tool.
var producedOperations []ops.Definition

// Server wraps the MCP server with session manager access.
type Server struct {
	dependencyUpdateCfg   func() config.DependencyUpdateConfig // live read of autonomous.automation.dependency_update.*
	dependencyUpdateState DependencyUpdateStateReader          // weekly pass state accessor; nil until it lands
	hostname              string
	manager               *session.Manager
	cfg                   *config.MCPConfig
	costReportCfg         config.CostReportConfig // cost_report block (internal/costreport) used by the cost_report tool
	usageCfg              config.UsageConfig      // usage.billing profiles → the cost_report rows' billing_mode / label fields
	// headroomStore is the daemon's one verifier headroom store (Options.HeadroomStore);
	// headroomConfig reads the live autonomous config for its floor and age.
	headroomStore  *compute.HeadroomStore
	headroomConfig func() config.AutonomousConfig
	// fallbackToken is cfg.Server.Token (SEC-002) — see Options.FallbackToken.
	fallbackToken       string
	dataDir             string
	srv                 *server.MCPServer
	alertStore          *alerts.Store
	schedStore          *session.ScheduleStore
	exitHookStore       *session.ExitHookStore  // BL356
	queueStore          *session.QueueStore     // BL357
	requests            delivery.RequestService // delivery job 4; nil until wired
	requestAudit        func(delivery.Caller, string, string)
	requestsMu          sync.RWMutex                 // guards requests and requestAudit
	subStore            *session.DiscussionSubStore  // BL358
	resultStore         *session.ResultStore         // BL360
	scheduleResultStore *session.ScheduleResultStore // scheduled-job result panel (GH#204)
	resultHistoryLimit  int                          // results.schedule_history_limit
	// resultSessionLookup is an injectable session resolver used by
	// post_result (defaults to the session manager; overridable in tests).
	resultSessionLookup func(string) (*session.Session, bool)
	cmdLib              *session.CmdLibrary
	restartFn           func()
	restartForceFn      func(force bool) // force-aware restart (the guard); preferred over restartFn
	acmeManager         *acme.Manager    // BL397, nil when ACME is disabled
	version             string
	// latestVersion returns the latest release tag (no "v" prefix). May be nil.
	latestVersion func() (string, error)
	// sseListenerState tracks the MCP SSE bind state (see SSEListenerState).
	// 0=disabled (default), 1=retrying, 2=listening, 3=failed.
	sseListenerState atomic.Int32
	// chanStats tracks MCP request/response counts
	chanStats *stats.ChannelCounters
	// memoryAPI provides memory operations (nil when memory disabled)
	memoryAPI MemoryMCP
	// kgAPI provides knowledge graph operations (nil when memory disabled)
	kgAPI KGMCP
	// BL302 S3 — sampling and elicitation dispatchers.
	samplingDisp    *SamplingDispatcher
	elicitationDisp *ElicitationDispatcher
	// BL302 S4 — prompt server (10 MCP prompts).
	promptServer *MCPPromptServer
	// resourceSubs tracks resources/subscribe state for lifecycle events;
	// nil unless mcp.resource_subscriptions is on (resource_subscriptions.go).
	resourceSubs *resourceSubscriptions
	// ollamaHost is the Ollama API URL for stats
	ollamaHost string
	// webSearchEnabled and webSearchURL/Engine are used for the web_search_stats tool (BL372).
	webSearchEnabled bool
	webSearchURL     string
	webSearchEngine  string
	// webPort for internal API calls (config, stats)
	webPort int
	// pipelineAPI provides pipeline operations (nil when not available)
	pipelineAPI PipelineMCP
	// agentAuditPath (BL107) — when set, agent_audit tool reads from
	// this file; when CEF or unset, agent_audit returns an
	// "unavailable" message.
	agentAuditPath string
	agentAuditCEF  bool

	// configAudit (BL110 extension) — shared config-write audit sink;
	// when set, the tool middleware in config_write_audit.go records every
	// config-write tool call (allowed and denied) as one JSON line.
	configAudit *federation.ConfigAuditor
	token       string // bearer token for internal API calls
	// BL317 — federation peer store for MCP SSE auth (nil = no federation).
	fedPeerStore FedPeerStore
	// BL363 T3 — set when this MCP server is a Goose channel subprocess;
	// the FullID of the session that launched it, enabling session-aware routing.
	callerSessionID string
	// BL385 Phase 3 — PRD/story context injected when spawned as a subprocess
	// inside an Automata run. Controls scope routing in memory tools.
	callerPRDID   string
	callerStoryID string
	// BL368 Phase 3 — vision describer for vision_describe tool and image_paths injection.
	visioner VisionerMCP
	// acceptanceTools says the "done when" tools are registered.
	acceptanceTools bool
}

// VisionerMCP is the narrow interface the MCP server needs for image description.
// Decoupled from internal/vision to avoid circular imports.
type VisionerMCP interface {
	Describe(ctx context.Context, imageData []byte, contentType, prompt string) (string, error)
}

// SetVisioner wires the vision describer for the vision_describe MCP tool
// and image_paths injection on start_session / send_input.
func (s *Server) SetVisioner(v VisionerMCP) { s.visioner = v }

// SetResultStore wires a result store into the MCP server (BL360).
func (s *Server) SetResultStore(store *session.ResultStore) { s.resultStore = store }

// SetScheduleResultStore wires the scheduled-job result history store into
// the MCP server (result-panel parity with the REST result endpoints).
func (s *Server) SetScheduleResultStore(store *session.ScheduleResultStore) {
	s.scheduleResultStore = store
}

// SetResultHistoryLimit sets the per-schedule retained-entry count used by
// post_result (normally from results.schedule_history_limit).
func (s *Server) SetResultHistoryLimit(n int) { s.resultHistoryLimit = n }

// SetCallerSessionID stores the FullID of the session that launched this MCP
// server (BL363 T3 — Goose channel). Tools can use it for session-aware routing
// (e.g. reply_to_parent can look up the parent without an explicit session_id).
func (s *Server) SetCallerSessionID(id string) { s.callerSessionID = id }

// SetCallerPRDID stores the PRD id for BL385 scope routing. When set, memory
// writes from subprocess MCP servers target the prd-shared layer; recall walks
// it too (in addition to session-local and story-shared when available).
func (s *Server) SetCallerPRDID(id string) { s.callerPRDID = id }

// SetCallerStoryID stores the story id for BL385 scope routing. When set,
// memory writes from subprocess MCP servers also surface the story-shared layer.
func (s *Server) SetCallerStoryID(id string) { s.callerStoryID = id }

// subprocessMode returns true when this MCP server is running as a subprocess
// launched by the daemon (i.e. callerSessionID is set). In subprocess mode
// memory writes default to session-local and cross-scope sweeps are blocked.
func (s *Server) subprocessMode() bool { return s.callerSessionID != "" }

// scopedCallerSessionID returns the FullID of the session whose scoped
// credential this call should be treated as coming from, and whether any
// such scoping applies at all. Two cases set it:
//
//   - The "Goose channel" subprocess case (datawatch mcp
//     --caller-session-id=X): one fixed session per process, in s.callerSessionID.
//   - The shared daemon MCP server case: a single long-lived Server instance
//     serves every caller (admin, federation peers, AND every spawned
//     session's own scoped credential) through one dispatch path
//     (internal/server's handleMCPCall). That path resolves the real
//     per-call session identity from the token that authenticated the
//     request and stashes it on ctx via federation.WithCallerSessionID
//     (HLLM-004) — checked first since it's the more specific, per-call
//     signal.
//
// false means admin or a federation peer (already gated by mcpFedCap) —
// no additional ownership scoping applies.
func (s *Server) scopedCallerSessionID(ctx context.Context) (string, bool) {
	if id := federation.CallerSessionIDFromContext(ctx); id != "" {
		return id, true
	}
	if s.callerSessionID != "" {
		return s.callerSessionID, true
	}
	return "", false
}

// ownsSession reports whether the calling session (per scopedCallerSessionID)
// may act on targetFullID: itself, or any session in its own spawned subtree
// (walked via ParentID, so a grandchild a session spawned indirectly is
// still covered). Returns true unscoped (HLLM-004 doesn't apply) — see
// scopedCallerSessionID.
func (s *Server) ownsSession(ctx context.Context, targetFullID string) bool {
	callerID, scoped := s.scopedCallerSessionID(ctx)
	if !scoped {
		return true
	}
	if targetFullID == "" || targetFullID == callerID {
		return true
	}
	cur := targetFullID
	for depth := 0; depth < 32; depth++ {
		sess, ok := s.manager.GetSession(cur)
		if !ok || sess.ParentID == "" {
			return false
		}
		if sess.ParentID == callerID {
			return true
		}
		cur = sess.ParentID
	}
	return false
}

// SetAgentAuditPath wires the audit file path for the agent_audit
// MCP tool. cef=true marks the file as CEF-formatted (in which case
// the tool refuses to query it — operators should use their SIEM).
func (s *Server) SetAgentAuditPath(path string, cef bool) {
	s.agentAuditPath = path
	s.agentAuditCEF = cef
}

// PipelineMCP is the interface for pipeline operations from MCP tools.
type PipelineMCP interface {
	StartPipeline(spec, projectDir string, taskSpecs []string, maxParallel int) (string, error)
	GetStatus(id string) string
	Cancel(id string) error
	ListAll() string
}

// MemoryMCP is the interface for memory operations from MCP tools.
type MemoryMCP interface {
	Remember(projectDir, text string) (int64, error)
	Search(query string, topK int) ([]map[string]interface{}, error)
	ListRecent(projectDir string, n int) ([]map[string]interface{}, error)
	ListFiltered(projectDir, role, since string, n int) ([]map[string]interface{}, error)
	Delete(id int64) error
	Stats() map[string]interface{}
	Export(w io.Writer) error
	Import(r io.Reader) (int, error)
	WALRecent(n int) []map[string]interface{}
	ListLearnings(projectDir, query string, n int) ([]map[string]interface{}, error)
	// v5.27.0 — mempalace alignment surfaces over stdio MCP.
	SetPinned(id int64, pinned bool) error
	SweepStale(olderThanDays int, dryRun bool) (map[string]interface{}, error)
	SpellCheckText(text string, extra []string) []map[string]interface{}
	ExtractFactsText(text string) []map[string]interface{}
	SchemaVersion() string
	// SetTags (GH#192 D78a) — same best-effort, unsupported-backend
	// contract as SetPinned.
	SetTags(id int64, tags string) error
}

// KGMCP is the interface for knowledge graph operations from MCP tools.
type KGMCP interface {
	AddTriple(subject, predicate, object, validFrom, source string) (int64, error)
	Invalidate(subject, predicate, object, ended string) error
	QueryEntity(name, asOf string) ([]map[string]interface{}, error)
	Timeline(name string) ([]map[string]interface{}, error)
	Stats() map[string]interface{}
}

// Options holds optional dependencies for the MCP server.
type Options struct {
	// AcceptanceTools registers the "done when" list tools. Set from
	// acceptance.mode when the server is built, so a change to the setting
	// shows in the tool list after a restart.
	AcceptanceTools     bool
	AlertStore          *alerts.Store
	SchedStore          *session.ScheduleStore
	ExitHookStore       *session.ExitHookStore       // BL356
	QueueStore          *session.QueueStore          // BL357
	SubStore            *session.DiscussionSubStore  // BL358
	ResultStore         *session.ResultStore         // BL360
	ScheduleResultStore *session.ScheduleResultStore // scheduled-job result panel
	ResultHistoryLimit  int                          // results.schedule_history_limit
	CmdLib              *session.CmdLibrary
	RestartFn           func()
	RestartForceFn      func(force bool) // force-aware restart; preferred over RestartFn
	AcmeManager         *acme.Manager    // BL397, nil when ACME is disabled
	Version             string
	LatestVersion       func() (string, error)
	// FallbackToken is cfg.Server.Token (SEC-002) — when mcp.token is
	// empty, MCP SSE auth falls back to the admin server.token instead of
	// opening unconditionally, so a daemon that protects REST doesn't
	// leave MCP SSE's full tool catalog open by omission.
	FallbackToken string
	// CostReportCfg is the daemon's cost_report block (internal/costreport);
	// the cost_report tool serves costreport.Build over the recorded
	// sessions with this config as its defaults.
	CostReportCfg config.CostReportConfig
	// UsageCfg is the daemon's usage config: its Billing map drives the
	// cost_report rows' billing_mode / billing_label fields (bundled_plan →
	// API-equivalent, not billed; api_metered → usd_estimate; free_local →
	// tokens only; unset → assumed api_metered).
	UsageCfg config.UsageConfig
	// ConfigAudit — shared config-write audit sink (BL110 extension); nil
	// = MCP config-write calls are not audited.
	ConfigAudit *federation.ConfigAuditor
	// DependencyUpdateConfig reads the live dependency update settings for
	// the dependency_update_status tool; nil reads the defaults.
	DependencyUpdateConfig func() config.DependencyUpdateConfig
	// HeadroomStore is the daemon's one verifier headroom store, the same
	// instance the REST server and the capacity admission gate read. The node
	// add and update tools refuse a verifier_slots above 1 the store does not
	// support before they proxy the write. HeadroomConfig returns the live
	// autonomous config, read for the free-memory floor and the freshness bound.
	// Both are nil in the stdio process, which proxies to the daemon's REST
	// write gate instead.
	HeadroomStore  *compute.HeadroomStore
	HeadroomConfig func() config.AutonomousConfig
}

// New creates a new MCP server backed by the given session manager.
func New(hostname string, manager *session.Manager, cfg *config.MCPConfig, dataDir string, opts Options) *Server {
	s := &Server{
		hostname:            hostname,
		manager:             manager,
		cfg:                 cfg,
		dataDir:             dataDir,
		alertStore:          opts.AlertStore,
		schedStore:          opts.SchedStore,
		exitHookStore:       opts.ExitHookStore,
		queueStore:          opts.QueueStore,
		subStore:            opts.SubStore,    // BL358
		resultStore:         opts.ResultStore, // BL360
		scheduleResultStore: opts.ScheduleResultStore,
		resultHistoryLimit:  opts.ResultHistoryLimit,
		cmdLib:              opts.CmdLib,
		restartFn:           opts.RestartFn,
		restartForceFn:      opts.RestartForceFn,
		acmeManager:         opts.AcmeManager,
		version:             opts.Version,
		latestVersion:       opts.LatestVersion,
		fallbackToken:       opts.FallbackToken,
		costReportCfg:       opts.CostReportCfg,
		usageCfg:            opts.UsageCfg,
		configAudit:         opts.ConfigAudit,
		dependencyUpdateCfg: opts.DependencyUpdateConfig,
		headroomStore:       opts.HeadroomStore,
		headroomConfig:      opts.HeadroomConfig,
	}
	// SEC-002 — warn plainly about the resulting auth posture at startup,
	// since which token (if any) actually gates MCP SSE is easy to get
	// wrong silently otherwise.
	switch {
	case cfg.Token != "":
		// mcp.token set — gated on its own credential, nothing to warn about.
	case s.fallbackToken != "":
		log.Printf("[mcp] mcp.token is empty — MCP SSE now requires the admin server.token (SEC-002 fallback), not fully open")
	default:
		log.Printf("[warn] [mcp] mcp.token and server.token are both empty — MCP SSE's full tool catalog is open to any caller that can reach it")
	}

	// mcp.resource_subscriptions (default off) advertises resources subscribe
	// and installs the hooks that serve it. Off: no hooks, subscribe=false,
	// exactly the server before the setting existed.
	serverOpts := []server.ServerOption{
		server.WithToolCapabilities(true),
		// BL302 S1 — enable resource + prompt capabilities.
		// subscribe follows mcp.resource_subscriptions (default false).
		// listChanged=false for prompts (added in S4 when prompts land).
		server.WithResourceCapabilities(cfg.ResourceSubscriptions, false),
		server.WithPromptCapabilities(false),
		// mcp-go v1.x refuses RequestSampling/RequestElicitation for clients on
		// protocol 2026-07-28+ unless this is set; the repo relies on both.
		server.WithLegacyServerInitiatedRequests(), //nolint:staticcheck // deprecated migration option, kept on purpose until sampling moves to the new request builder
	}
	if cfg.ResourceSubscriptions {
		s.resourceSubs = newResourceSubscriptions()
		serverOpts = append(serverOpts, server.WithHooks(s.resourceSubs.hooks()))
	}
	mcpSrv := server.NewMCPServer("datawatch", "1.0.0", serverOpts...)
	if s.resourceSubs != nil {
		s.resourceSubs.notify = mcpSrv.SendNotificationToSpecificClient
	}

	// BL302 S3 — enable sampling so connected clients see the capability
	// in the server's initialize response and can handle createMessage requests.
	mcpSrv.EnableSampling()

	// CRASH-SAFETY (findings: docs/plans/2026-10-20-bl463-mcp-drop-findings.md)
	// — recover panics in any tool handler into a JSON-RPC error result
	// instead of killing the process. mcp-go's WithRecovery() (opt-in)
	// was unregistered here, so one panicking tool was a permanent, full
	// MCP drop (daemon: whole process; bridge: CONNECTION_CLOSED forever).
	RegisterToolPanicRecovery(mcpSrv)
	// BL110 extension — single audit point for every MCP config-write
	// tool (registered after panic recovery, wrapping every handler).
	RegisterConfigWriteAudit(mcpSrv, s)
	// Sensitive write gate — registered after the audit so it sits inside it
	// (first registered runs outermost) and the audit records its denials.
	RegisterSensitiveWriteGate(mcpSrv, s)

	// tracked wraps an MCP handler with channel stats tracking
	tracked := func(fn func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			result, err := fn(ctx, req)
			if s.chanStats != nil {
				reqSize := len(fmt.Sprintf("%v", req.Params.Arguments))
				respSize := 0
				if result != nil {
					for _, c := range result.Content {
						if tc, ok := c.(mcpsdk.TextContent); ok {
							respSize += len(tc.Text)
						}
					}
				}
				s.chanStats.RecordRecv(reqSize)
				s.chanStats.RecordSent(respSize)
				if err != nil {
					s.chanStats.RecordError()
				}
			}
			return result, err
		}
	}

	mcpSrv.AddTool(s.toolListSessions(), tracked(s.handleListSessions))
	mcpSrv.AddTool(s.toolSessionTagList(), tracked(s.handleSessionTagList))
	mcpSrv.AddTool(s.toolStartSession(), tracked(s.handleStartSession))
	mcpSrv.AddTool(s.toolSessionChildren(), tracked(s.handleSessionChildren))
	mcpSrv.AddTool(s.toolReplyToParent(), tracked(s.handleReplyToParent))
	mcpSrv.AddTool(s.toolSessionOutput(), tracked(s.handleSessionOutput))
	mcpSrv.AddTool(s.toolSessionTimeline(), tracked(s.handleSessionTimeline))
	// BL303 S1 — structured session telemetry.
	mcpSrv.AddTool(s.toolTelemetryGet(), tracked(s.handleTelemetryGet))
	mcpSrv.AddTool(s.toolTelemetryList(), tracked(s.handleTelemetryList))
	mcpSrv.AddTool(s.toolSendInput(), tracked(s.handleSendInput))
	mcpSrv.AddTool(s.toolVisionDescribe(), tracked(s.handleVisionDescribe))
	mcpSrv.AddTool(s.toolKillSession(), tracked(s.handleKillSession))
	mcpSrv.AddTool(s.toolRenameSession(), tracked(s.handleRenameSession))
	mcpSrv.AddTool(s.toolSetSessionPriority(), tracked(s.handleSetSessionPriority))
	mcpSrv.AddTool(s.toolStopAllSessions(), tracked(s.handleStopAllSessions))
	// BL93/BL94 — orphan session reconciliation + import.
	mcpSrv.AddTool(s.toolSessionReconcile(), tracked(s.handleSessionReconcile))
	mcpSrv.AddTool(s.toolSessionImport(), tracked(s.handleSessionImport))
	// Response summarizer.
	mcpSrv.AddTool(s.toolSessionSummarize(), tracked(s.handleSessionSummarize))
	// BL107 — agent audit query.
	mcpSrv.AddTool(s.toolAgentAudit(), tracked(s.handleAgentAudit))
	mcpSrv.AddTool(s.toolGetAlerts(), tracked(s.handleGetAlerts))
	mcpSrv.AddTool(s.toolCreateAlert(), tracked(s.handleCreateAlert)) // GH#201 Phase 5
	mcpSrv.AddTool(s.toolMarkAlertRead(), tracked(s.handleMarkAlertRead))
	mcpSrv.AddTool(s.toolRestartDaemon(), tracked(s.handleRestartDaemon))
	// BL397 — ACME subsystem.
	mcpSrv.AddTool(s.toolAcmeStatus(), tracked(s.handleAcmeStatus))
	mcpSrv.AddTool(s.toolAcmeRenew(), tracked(s.handleAcmeRenew))
	mcpSrv.AddTool(s.toolAcmeIssuerLog(), tracked(s.handleAcmeIssuerLog))
	mcpSrv.AddTool(s.toolGetVersion(), tracked(s.handleGetVersion))
	mcpSrv.AddTool(s.toolListSavedCommands(), tracked(s.handleListSavedCommands))
	mcpSrv.AddTool(s.toolSendSavedCommand(), tracked(s.handleSendSavedCommand))
	mcpSrv.AddTool(s.toolScheduleAdd(), tracked(s.handleScheduleAdd))
	mcpSrv.AddTool(s.toolScheduleSpawn(), tracked(s.handleScheduleSpawn)) // GH#128
	mcpSrv.AddTool(s.toolScheduleList(), tracked(s.handleScheduleList))
	mcpSrv.AddTool(s.toolScheduleCancel(), tracked(s.handleScheduleCancel))

	// BL356 — session crash/exit hooks (restart, notify, cooldown).
	mcpSrv.AddTool(s.toolExitHookList(), tracked(s.handleExitHookList))
	mcpSrv.AddTool(s.toolExitHookAdd(), tracked(s.handleExitHookAdd))
	mcpSrv.AddTool(s.toolExitHookDelete(), tracked(s.handleExitHookDelete))
	mcpSrv.AddTool(s.toolExitHookEnable(), tracked(s.handleExitHookEnable))
	mcpSrv.AddTool(s.toolExitHookDisable(), tracked(s.handleExitHookDisable))

	// BL357 — durable role-based work queue.
	mcpSrv.AddTool(s.toolQueuePush(), tracked(s.handleQueuePush))
	mcpSrv.AddTool(s.toolQueueClaim(), tracked(s.handleQueueClaim))
	mcpSrv.AddTool(s.toolQueueComplete(), tracked(s.handleQueueComplete))
	mcpSrv.AddTool(s.toolQueueFail(), tracked(s.handleQueueFail))
	mcpSrv.AddTool(s.toolQueueList(), tracked(s.handleQueueList))

	// BL358 — discussion push/subscribe.
	mcpSrv.AddTool(s.toolDiscussionSubscribe(), tracked(s.handleDiscussionSubscribe))
	mcpSrv.AddTool(s.toolDiscussionUnsubscribe(), tracked(s.handleDiscussionUnsubscribe))
	mcpSrv.AddTool(s.toolDiscussionSubscriptions(), tracked(s.handleDiscussionSubscriptions))

	// BL360 — structured agent result store.
	mcpSrv.AddTool(s.toolResultPut(), tracked(s.handleResultPut))
	mcpSrv.AddTool(s.toolResultGet(), tracked(s.handleResultGet))
	mcpSrv.AddTool(s.toolResultList(), tracked(s.handleResultList))
	mcpSrv.AddTool(s.toolResultDelete(), tracked(s.handleResultDelete))
	mcpSrv.AddTool(s.toolPostResult(), tracked(s.handlePostResult))
	mcpSrv.AddTool(s.toolScheduleResultsList(), tracked(s.handleScheduleResultsList))

	// Memory import, learnings, config set
	mcpSrv.AddTool(s.toolMemoryImport(), tracked(s.handleMemoryImport))
	mcpSrv.AddTool(s.toolMemoryLearnings(), tracked(s.handleMemoryLearnings))
	mcpSrv.AddTool(s.toolConfigSet(), tracked(s.handleConfigSet))

	// v5.26.71 — register the rest of the memory surface always-on so
	// `datawatch mcp` (stdio subcommand) surfaces every memory tool
	// in tools/list, not just import + learnings. Closes the mempalace
	// audit partial: "memory_recall / kg_query not in stdio surface".
	// Handlers nil-guard on memoryAPI so subprocess MCP servers
	// without a wired backend return "Memory not enabled." instead
	// of crashing.
	mcpSrv.AddTool(s.toolMemoryRemember(), tracked(s.handleMemoryRemember))
	mcpSrv.AddTool(s.toolMemoryRecall(), tracked(s.handleMemoryRecall))
	mcpSrv.AddTool(s.toolMemoryList(), tracked(s.handleMemoryList))
	mcpSrv.AddTool(s.toolMemoryForget(), tracked(s.handleMemoryForget))
	mcpSrv.AddTool(s.toolMemoryStats(), tracked(s.handleMemoryStats))
	// v5.27.0 — mempalace alignment MCP tools.
	mcpSrv.AddTool(s.toolMemoryPin(), tracked(s.handleMemoryPin))
	mcpSrv.AddTool(s.toolMemorySweep(), tracked(s.handleMemorySweep))
	mcpSrv.AddTool(s.toolMemorySpellCheck(), tracked(s.handleMemorySpellCheck))
	mcpSrv.AddTool(s.toolMemoryExtractFacts(), tracked(s.handleMemoryExtractFacts))
	mcpSrv.AddTool(s.toolMemorySchemaVersion(), tracked(s.handleMemorySchemaVersion))

	// v5.27.8 (BL210) — daemon-MCP coverage gap closures.
	// Operator-flagged 2026-04-29 audit identified ~12 daemon REST
	// endpoints with no MCP equivalent. This block lands the
	// priority subset: memory_wal / memory_test_embedder /
	// memory_wakeup (the three flagged memory gaps) + claude
	// listing endpoints + RTK quartet + daemon_logs. All forward
	// to /api/* via proxyJSON. Bodies live in v5278_gap_closures.go.
	mcpSrv.AddTool(s.toolMemoryWAL(), tracked(s.handleMemoryWAL))
	mcpSrv.AddTool(s.toolMemoryTestEmbedder(), tracked(s.handleMemoryTestEmbedder))
	mcpSrv.AddTool(s.toolMemoryWakeup(), tracked(s.handleMemoryWakeup))
	mcpSrv.AddTool(s.toolClaudeModels(), tracked(s.handleClaudeModels))
	mcpSrv.AddTool(s.toolClaudeEfforts(), tracked(s.handleClaudeEfforts))
	mcpSrv.AddTool(s.toolClaudePermissionModes(), tracked(s.handleClaudePermissionModes))
	mcpSrv.AddTool(s.toolRTKVersion(), tracked(s.handleRTKVersion))
	mcpSrv.AddTool(s.toolRTKCheck(), tracked(s.handleRTKCheck))
	mcpSrv.AddTool(s.toolRTKUpdate(), tracked(s.handleRTKUpdate))
	mcpSrv.AddTool(s.toolRTKDiscover(), tracked(s.handleRTKDiscover))
	mcpSrv.AddTool(s.toolDaemonLogs(), tracked(s.handleDaemonLogs))

	// BL220 (G11/G12/G13) — detection / dns_channel / proxy MCP surface parity.
	// These features were only reachable via the generic config_set tool.
	// Dedicated tools add typed parameters and discoverability.
	mcpSrv.AddTool(s.toolDetectionStatus(), tracked(s.handleDetectionStatus))
	mcpSrv.AddTool(s.toolDetectionConfigGet(), tracked(s.handleDetectionConfigGet))
	mcpSrv.AddTool(s.toolDetectionConfigSet(), tracked(s.handleDetectionConfigSet))
	mcpSrv.AddTool(s.toolDNSChannelConfigGet(), tracked(s.handleDNSChannelConfigGet))
	mcpSrv.AddTool(s.toolDNSChannelConfigSet(), tracked(s.handleDNSChannelConfigSet))
	mcpSrv.AddTool(s.toolProxyConfigGet(), tracked(s.handleProxyConfigGet))
	mcpSrv.AddTool(s.toolProxyConfigSet(), tracked(s.handleProxyConfigSet))

	// Pre-push secret scan (git.secret_scan) — MCP surface parity (v9.0.0).
	mcpSrv.AddTool(s.toolSecretScanConfigGet(), tracked(s.handleSecretScanConfigGet))
	mcpSrv.AddTool(s.toolSecretScanConfigSet(), tracked(s.handleSecretScanConfigSet))
	mcpSrv.AddTool(s.toolSecretScanStats(), tracked(s.handleSecretScanStats))

	// v5.27.10 (BL216) — channel bridge introspection.
	mcpSrv.AddTool(s.toolChannelInfo(), tracked(s.handleChannelInfo))

	// BL362 — channel bridge diagnostics (per-session ports, live probes, hints).
	mcpSrv.AddTool(s.toolChannelDiagnostics(), tracked(s.handleChannelDiagnostics))

	// BL331 parity — channel routing config.
	mcpSrv.AddTool(s.toolChannelRoutingConfigGet(), tracked(s.handleChannelRoutingConfigGet))
	mcpSrv.AddTool(s.toolChannelRoutingConfigSet(), tracked(s.handleChannelRoutingConfigSet))

	// F10 sprint 2: Profile management tools.
	// Each takes a `kind` arg ("project"|"cluster") so we share one
	// set of 6 tools instead of 12 near-duplicates.
	mcpSrv.AddTool(s.toolProfileList(), tracked(s.handleProfileList))
	mcpSrv.AddTool(s.toolProfileGet(), tracked(s.handleProfileGet))
	mcpSrv.AddTool(s.toolProfileCreate(), tracked(s.handleProfileCreate))
	mcpSrv.AddTool(s.toolProfileUpdate(), tracked(s.handleProfileUpdate))
	mcpSrv.AddTool(s.toolProfileDelete(), tracked(s.handleProfileDelete))
	mcpSrv.AddTool(s.toolProfileSmoke(), tracked(s.handleProfileSmoke))
	mcpSrv.AddTool(s.toolProfileSetAgentSettings(), tracked(s.handleProfileSetAgentSettings)) // BL251

	// F10 sprint 3: Agent lifecycle tools.
	mcpSrv.AddTool(s.toolAgentSpawn(), tracked(s.handleAgentSpawn))
	mcpSrv.AddTool(s.toolAgentList(), tracked(s.handleAgentList))
	mcpSrv.AddTool(s.toolAgentGet(), tracked(s.handleAgentGet))
	mcpSrv.AddTool(s.toolAgentLogs(), tracked(s.handleAgentLogs))
	mcpSrv.AddTool(s.toolAgentTerminate(), tracked(s.handleAgentTerminate))
	// F10 sprint 3.6: session-on-worker binding.
	mcpSrv.AddTool(s.toolSessionBindAgent(), tracked(s.handleSessionBindAgent))

	s.acceptanceTools = opts.AcceptanceTools
	if opts.AcceptanceTools { // "done when" lists: only while acceptance.mode is report
		mcpSrv.AddTool(s.toolAcceptanceView(), tracked(s.handleAcceptanceView))
		mcpSrv.AddTool(s.toolAcceptanceEdit(), tracked(s.handleAcceptanceEdit))
		mcpSrv.AddTool(s.toolAcceptanceConfirm(), tracked(s.handleAcceptanceConfirm))
		mcpSrv.AddTool(s.toolAcceptanceAccept(), tracked(s.handleAcceptanceAccept))
		mcpSrv.AddTool(s.toolAcceptanceReport(), tracked(s.handleAcceptanceReport))
		mcpSrv.AddTool(s.toolAcceptanceCatalog(), tracked(s.handleAcceptanceCatalog))
	}

	// Sprint Sx (v3.7.2) — parity backfill for v3.5–v3.7 endpoints.
	mcpSrv.AddTool(s.toolAsk(), tracked(s.handleAsk))                                       // BL34
	mcpSrv.AddTool(s.toolProjectSummary(), tracked(s.handleProjectSummary))                 // BL35
	mcpSrv.AddTool(s.toolTemplateList(), tracked(s.handleTemplateList))                     // BL5
	mcpSrv.AddTool(s.toolTemplateUpsert(), tracked(s.handleTemplateUpsert))                 // BL5
	mcpSrv.AddTool(s.toolTemplateDelete(), tracked(s.handleTemplateDelete))                 // BL5
	mcpSrv.AddTool(s.toolProjectList(), tracked(s.handleProjectList))                       // BL27
	mcpSrv.AddTool(s.toolProjectUpsert(), tracked(s.handleProjectUpsert))                   // BL27
	mcpSrv.AddTool(s.toolProjectAliasDelete(), tracked(s.handleProjectAliasDelete))         // BL27
	mcpSrv.AddTool(s.toolProjectPolicyEffective(), tracked(s.handleProjectPolicyEffective)) // project policy tier
	mcpSrv.AddTool(s.toolProjectRollup(), tracked(s.handleProjectRollup))                   // project roll-up: arcs, progress, points, throughput
	mcpSrv.AddTool(s.toolProjectHistory(), tracked(s.handleProjectHistory))                 // project history: finished Automata, daily progress
	mcpSrv.AddTool(s.toolProjectTimeline(), tracked(s.handleProjectTimeline))               // project_timeline: first/last per arc, Automaton, task
	mcpSrv.AddTool(s.toolProjectSetArcs(), tracked(s.handleProjectSetArcs))                 // replace the project's ordered arc list
	mcpSrv.AddTool(s.toolSessionRollback(), tracked(s.handleSessionRollback))               // BL29
	mcpSrv.AddTool(s.toolCooldownStatus(), tracked(s.handleCooldownStatus))                 // BL30
	mcpSrv.AddTool(s.toolCooldownSet(), tracked(s.handleCooldownSet))                       // BL30
	mcpSrv.AddTool(s.toolCooldownClear(), tracked(s.handleCooldownClear))                   // BL30
	mcpSrv.AddTool(s.toolPauseStatus(), tracked(s.handlePauseStatus))                       // operator pause
	mcpSrv.AddTool(s.toolPauseSet(), tracked(s.handlePauseSet))                             // operator pause
	mcpSrv.AddTool(s.toolPauseResume(), tracked(s.handlePauseResume))                       // operator pause
	mcpSrv.AddTool(s.toolDeliveryStatus(), tracked(s.handleDeliveryStatus))                 // delivery check
	mcpSrv.AddTool(s.toolDeliveryCheck(), tracked(s.handleDeliveryCheck))                   // delivery check
	mcpSrv.AddTool(s.toolDeliveryAck(), tracked(s.handleDeliveryAck))                       // delivery check
	mcpSrv.AddTool(s.toolDeliveryAccept(), tracked(s.handleDeliveryAccept))                 // delivery check
	mcpSrv.AddTool(s.toolDeliveryDrop(), tracked(s.handleDeliveryDrop))                     // delivery check
	mcpSrv.AddTool(s.toolDeliveryTestMessage(), tracked(s.handleDeliveryTestMessage))       // delivery check
	s.addRequestTools(mcpSrv, tracked)                                                      // delivery job 4
	s.addOpsTools(mcpSrv, tracked, producedOperations...)
	mcpSrv.AddTool(s.toolUsageBackoffStatus(), tracked(s.handleUsageBackoffStatus))         // BL428 Phase 4
	mcpSrv.AddTool(s.toolUsageBackoffSet(), tracked(s.handleUsageBackoffSet))               // BL428 Phase 4
	mcpSrv.AddTool(s.toolUsageBackoffClear(), tracked(s.handleUsageBackoffClear))           // BL428 Phase 4
	mcpSrv.AddTool(s.toolUsageBackoffRecheck(), tracked(s.handleUsageBackoffRecheck))       // pattern-drift guard
	mcpSrv.AddTool(s.toolBudgetStatus(), tracked(s.handleBudgetStatus))                     // per-LLM dollar budget
	mcpSrv.AddTool(s.toolUsageAdvice(), tracked(s.handleUsageAdvice))                       // usage calculator
	mcpSrv.AddTool(s.toolUsageReadings(), tracked(s.handleUsageReadings))                   // usage calculator
	mcpSrv.AddTool(s.toolUsageReadingAdd(), tracked(s.handleUsageReadingAdd))               // usage calculator
	mcpSrv.AddTool(s.toolUsageReadingDelete(), tracked(s.handleUsageReadingDelete))         // usage calculator
	mcpSrv.AddTool(s.toolUsageExtraCreditSet(), tracked(s.handleUsageExtraCreditSet))       // usage calculator
	mcpSrv.AddTool(s.toolUsageRemainingWorkSet(), tracked(s.handleUsageRemainingWorkSet))   // usage calculator
	mcpSrv.AddTool(s.toolUsageAutoLanesStatus(), tracked(s.handleUsageAutoLanesStatus))     // usage calculator: auto-lanes (read-only)
	mcpSrv.AddTool(s.toolBurnGuardStatus(), tracked(s.handleBurnGuardStatus))               // burn guard
	mcpSrv.AddTool(s.toolBurnGuardRun(), tracked(s.handleBurnGuardRun))                     // burn guard
	mcpSrv.AddTool(s.toolBurnGuardConfigGet(), tracked(s.handleBurnGuardConfigGet))         // burn guard
	mcpSrv.AddTool(s.toolBurnGuardConfigSet(), tracked(s.handleBurnGuardConfigSet))         // burn guard
	mcpSrv.AddTool(s.toolSessionsStale(), tracked(s.handleSessionsStale))                   // BL40
	mcpSrv.AddTool(s.toolCostSummary(), tracked(s.handleCostSummary))                       // BL6
	mcpSrv.AddTool(s.toolCostUsage(), tracked(s.handleCostUsage))                           // BL6
	mcpSrv.AddTool(s.toolCostRates(), tracked(s.handleCostRates))                           // BL6
	mcpSrv.AddTool(s.toolCostReport(), tracked(s.handleCostReport))                         // cost report (internal/costreport)
	mcpSrv.AddTool(s.toolCostCharts(), tracked(s.handleCostCharts))                         // combined usage report (read-only)
	mcpSrv.AddTool(s.toolAuditQuery(), tracked(s.handleAuditQuery))                         // BL9
	mcpSrv.AddTool(s.toolAuditAccessQuery(), tracked(s.handleAuditAccessQuery))             // GH#201
	mcpSrv.AddTool(s.toolSelfConfigAudit(), tracked(s.handleSelfConfigAudit))               // BL412 (self-config audit view)
	mcpSrv.AddTool(s.toolDiagnose(), tracked(s.handleDiagnose))                             // BL37
	mcpSrv.AddTool(s.toolReload(), tracked(s.handleReload))                                 // BL17
	mcpSrv.AddTool(s.toolAnalytics(), tracked(s.handleAnalytics))                           // BL12
	// Sprint S4 (v3.8.0).
	mcpSrv.AddTool(s.toolAssist(), tracked(s.handleAssist))                       // BL42
	mcpSrv.AddTool(s.toolDeviceAliasList(), tracked(s.handleDeviceAliasList))     // BL31
	mcpSrv.AddTool(s.toolDeviceAliasUpsert(), tracked(s.handleDeviceAliasUpsert)) // BL31
	mcpSrv.AddTool(s.toolDeviceAliasDelete(), tracked(s.handleDeviceAliasDelete)) // BL31
	mcpSrv.AddTool(s.toolSplashInfo(), tracked(s.handleSplashInfo))               // BL69
	// Sprint S5 (v3.9.0).
	mcpSrv.AddTool(s.toolRoutingRulesList(), tracked(s.handleRoutingRulesList)) // BL20
	mcpSrv.AddTool(s.toolRoutingRulesTest(), tracked(s.handleRoutingRulesTest)) // BL20
	// Sprint S6 (v3.10.0) — BL24+BL25 autonomous PRD decomposition.
	mcpSrv.AddTool(s.toolAutonomousStatus(), tracked(s.handleAutonomousStatus))
	mcpSrv.AddTool(s.toolAutonomousConfigGet(), tracked(s.handleAutonomousConfigGet))
	mcpSrv.AddTool(s.toolAutonomousConfigSet(), tracked(s.handleAutonomousConfigSet))
	mcpSrv.AddTool(s.toolAutonomousPRDList(), tracked(s.handleAutonomousPRDList))
	mcpSrv.AddTool(s.toolAutonomousPRDTasks(), tracked(s.handleAutonomousPRDTasks))
	mcpSrv.AddTool(s.toolAutonomousPRDArchive(), tracked(s.handleAutonomousPRDArchive))
	mcpSrv.AddTool(s.toolAutonomousArchive(), tracked(s.handleAutonomousArchive))
	mcpSrv.AddTool(s.toolAutonomousPRDCreate(), tracked(s.handleAutonomousPRDCreate))
	mcpSrv.AddTool(s.toolAutonomousPRDGet(), tracked(s.handleAutonomousPRDGet))
	mcpSrv.AddTool(s.toolAutonomousPRDDecompose(), tracked(s.handleAutonomousPRDDecompose))
	mcpSrv.AddTool(s.toolAutonomousPRDRun(), tracked(s.handleAutonomousPRDRun))
	mcpSrv.AddTool(s.toolAutonomousPRDCancel(), tracked(s.handleAutonomousPRDCancel))
	mcpSrv.AddTool(s.toolAutonomousPRDResetToDraft(), tracked(s.handleAutonomousPRDResetToDraft))
	// BL191 (v5.2.0) review/approve gate + templates.
	mcpSrv.AddTool(s.toolAutonomousPRDApprove(), tracked(s.handleAutonomousPRDApprove))
	mcpSrv.AddTool(s.toolAutonomousPRDResume(), tracked(s.handleAutonomousPRDResume))
	mcpSrv.AddTool(s.toolAutonomousPRDReject(), tracked(s.handleAutonomousPRDReject))
	mcpSrv.AddTool(s.toolAutonomousPRDPlanCoverageAcknowledge(), tracked(s.handleAutonomousPRDPlanCoverageAcknowledge))
	mcpSrv.AddTool(s.toolAutonomousPRDPlanCoverageGet(), tracked(s.handleAutonomousPRDPlanCoverageGet))       // autonomous_prd_plan_coverage_get — plan coverage read
	mcpSrv.AddTool(s.toolGeneratedArtefactsGet(), tracked(s.handleGeneratedArtefactsGet))                     // generated_artefacts_get
	mcpSrv.AddTool(s.toolAutonomousPRDChangeRecord(), tracked(s.handleAutonomousPRDChangeRecord))             // autonomous_prd_change_record
	mcpSrv.AddTool(s.toolAutonomousPRDGeneratedArtefact(), tracked(s.handleAutonomousPRDGeneratedArtefact))   // autonomous_prd_generated_artefact
	mcpSrv.AddTool(s.toolAutonomousPRDRegenerateArtefact(), tracked(s.handleAutonomousPRDRegenerateArtefact)) // autonomous_prd_regenerate_artefact
	mcpSrv.AddTool(s.toolAutonomousPRDPlanReview(), tracked(s.handleAutonomousPRDPlanReview))                 // plan review gate
	// decompose-lint gate — config read/set + per-PRD dry-run / stored findings
	mcpSrv.AddTool(s.toolAutonomousDecomposeLintConfigGet(), tracked(s.handleAutonomousDecomposeLintConfigGet))
	mcpSrv.AddTool(s.toolAutonomousDecomposeLintConfigSet(), tracked(s.handleAutonomousDecomposeLintConfigSet))
	mcpSrv.AddTool(s.toolAutonomousDecomposeLintDryRun(), tracked(s.handleAutonomousDecomposeLintDryRun))
	mcpSrv.AddTool(s.toolAutonomousDecomposeLintFindings(), tracked(s.handleAutonomousDecomposeLintFindings))
	mcpSrv.AddTool(s.toolAutonomousPRDRequestRevision(), tracked(s.handleAutonomousPRDRequestRevision))
	mcpSrv.AddTool(s.toolAutonomousPRDEditTask(), tracked(s.handleAutonomousPRDEditTask))
	mcpSrv.AddTool(s.toolAutonomousPRDEditStory(), tracked(s.handleAutonomousPRDEditStory))
	mcpSrv.AddTool(s.toolAutonomousPRDAddStory(), tracked(s.handleAutonomousPRDAddStory))
	mcpSrv.AddTool(s.toolAutonomousPRDRemoveStory(), tracked(s.handleAutonomousPRDRemoveStory))
	mcpSrv.AddTool(s.toolAutonomousPRDAddTask(), tracked(s.handleAutonomousPRDAddTask))
	mcpSrv.AddTool(s.toolAutonomousPRDRemoveTask(), tracked(s.handleAutonomousPRDRemoveTask))
	mcpSrv.AddTool(s.toolAutonomousPRDResetTask(), tracked(s.handleAutonomousPRDResetTask))
	mcpSrv.AddTool(s.toolAutonomousPRDRejudge(), tracked(s.handleAutonomousPRDRejudge))
	mcpSrv.AddTool(s.toolAutonomousPRDRepairDependsOn(), tracked(s.handleAutonomousPRDRepairDependsOn))
	mcpSrv.AddTool(s.toolAutonomousPRDCancelStory(), tracked(s.handleAutonomousPRDCancelStory))
	mcpSrv.AddTool(s.toolAutonomousPRDCancelTask(), tracked(s.handleAutonomousPRDCancelTask))
	mcpSrv.AddTool(s.toolAutonomousPRDSetFailureEscalation(), tracked(s.handleAutonomousPRDSetFailureEscalation))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskEffortCeiling(), tracked(s.handleAutonomousPRDSetTaskEffortCeiling))
	mcpSrv.AddTool(s.toolAutonomousPRDSetBranchRefresh(), tracked(s.handleAutonomousPRDSetBranchRefresh))
	mcpSrv.AddTool(s.toolAutonomousBranchRefreshStats(), tracked(s.handleAutonomousBranchRefreshStats))
	mcpSrv.AddTool(s.toolAutonomousPRDResolveTaskReview(), tracked(s.handleAutonomousPRDResolveTaskReview))
	mcpSrv.AddTool(s.toolAutonomousPRDApproveTask(), tracked(s.handleAutonomousPRDApproveTask))
	mcpSrv.AddTool(s.toolAutonomousPRDInstantiate(), tracked(s.handleAutonomousPRDInstantiate))
	mcpSrv.AddTool(s.toolAutonomousPRDSetLLM(), tracked(s.handleAutonomousPRDSetLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetStoryLLM(), tracked(s.handleAutonomousPRDSetStoryLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskLLM(), tracked(s.handleAutonomousPRDSetTaskLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetThinkingLevel(), tracked(s.handleAutonomousPRDSetThinkingLevel))
	mcpSrv.AddTool(s.toolAutonomousPRDSetStoryThinkingLevel(), tracked(s.handleAutonomousPRDSetStoryThinkingLevel))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskThinkingLevel(), tracked(s.handleAutonomousPRDSetTaskThinkingLevel))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskProjectDir(), tracked(s.handleAutonomousPRDSetTaskProjectDir))
	mcpSrv.AddTool(s.toolAutonomousPRDSetVerificationLLM(), tracked(s.handleAutonomousPRDSetVerificationLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetStoryVerificationLLM(), tracked(s.handleAutonomousPRDSetStoryVerificationLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskVerificationLLM(), tracked(s.handleAutonomousPRDSetTaskVerificationLLM))
	mcpSrv.AddTool(s.toolAutonomousPRDSetVerifierPolicy(), tracked(s.handleAutonomousPRDSetVerifierPolicy))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskVerifierPolicy(), tracked(s.handleAutonomousPRDSetTaskVerifierPolicy))
	// BL427 lifecycle-event subscriptions (proxy /api/autonomous/subscriptions).
	mcpSrv.AddTool(s.toolAutonomousSubscribe(), tracked(s.handleAutonomousSubscribe))
	mcpSrv.AddTool(s.toolAutonomousUnsubscribe(), tracked(s.handleAutonomousUnsubscribe))
	mcpSrv.AddTool(s.toolAutonomousSubscriptions(), tracked(s.handleAutonomousSubscriptions))
	mcpSrv.AddTool(s.toolAutonomousSubscriptionUpdate(), tracked(s.handleAutonomousSubscriptionUpdate))
	mcpSrv.AddTool(s.toolAutonomousSubscriptionTest(), tracked(s.handleAutonomousSubscriptionTest))
	mcpSrv.AddTool(s.toolAutonomousEventsPending(), tracked(s.handleAutonomousEventsPending))
	mcpSrv.AddTool(s.toolAutonomousEventLog(), tracked(s.handleAutonomousEventLog))
	mcpSrv.AddTool(s.toolAutonomousEventKinds(), tracked(s.handleAutonomousEventKinds))
	mcpSrv.AddTool(s.toolArchivedUnmergedList(), tracked(s.handleArchivedUnmergedList))                 // "archived_unmerged_list"
	mcpSrv.AddTool(s.toolArchivedUnmergedCarryForward(), tracked(s.handleArchivedUnmergedCarryForward)) // "archived_unmerged_carry_forward"
	// Operator question channel (proxy /api/questions — internal/server/questions.go).
	// The trailing comment is the MCP tool name each AddTool registers.
	mcpSrv.AddTool(s.toolQuestionRaise(), tracked(s.handleQuestionRaise))       // "question_raise"
	mcpSrv.AddTool(s.toolQuestionList(), tracked(s.handleQuestionList))         // "question_list"
	mcpSrv.AddTool(s.toolQuestionGet(), tracked(s.handleQuestionGet))           // "question_get"
	mcpSrv.AddTool(s.toolQuestionAnswer(), tracked(s.handleQuestionAnswer))     // "question_answer"
	mcpSrv.AddTool(s.toolQuestionWithdraw(), tracked(s.handleQuestionWithdraw)) // "question_withdraw"
	mcpSrv.AddTool(s.toolAutonomousLearnings(), tracked(s.handleAutonomousLearnings))
	mcpSrv.AddTool(s.toolAutonomousPRDChildren(), tracked(s.handleAutonomousPRDChildren))
	// BL221 (v6.2.0) Phase 3 — scan framework tools.
	// Planning routing: config, scorecard and a no-LLM routing test.
	mcpSrv.AddTool(s.toolPlanningRoutingGet(), tracked(s.handlePlanningRoutingGet))
	mcpSrv.AddTool(s.toolPlanningRoutingSet(), tracked(s.handlePlanningRoutingSet))
	mcpSrv.AddTool(s.toolPlanningScorecard(), tracked(s.handlePlanningScorecard))
	mcpSrv.AddTool(s.toolPlanningRoutingTest(), tracked(s.handlePlanningRoutingTest))
	// Task routing: table, profiles, per-Automaton read and dry run.
	mcpSrv.AddTool(s.toolTaskRoutingGet(), tracked(s.handleTaskRoutingGet))
	mcpSrv.AddTool(s.toolTaskRoutingSet(), tracked(s.handleTaskRoutingSet))
	mcpSrv.AddTool(s.toolTaskRoutingProfileList(), tracked(s.handleTaskRoutingProfileList))
	mcpSrv.AddTool(s.toolTaskRoutingProfileSave(), tracked(s.handleTaskRoutingProfileSave))
	mcpSrv.AddTool(s.toolTaskRoutingProfileActivate(), tracked(s.handleTaskRoutingProfileActivate))
	mcpSrv.AddTool(s.toolTaskRoutingProfileDelete(), tracked(s.handleTaskRoutingProfileDelete))
	mcpSrv.AddTool(s.toolTaskRoutingProfileExport(), tracked(s.handleTaskRoutingProfileExport))
	mcpSrv.AddTool(s.toolTaskRoutingProfileImport(), tracked(s.handleTaskRoutingProfileImport))
	mcpSrv.AddTool(s.toolTaskRoutingAutomaton(), tracked(s.handleTaskRoutingAutomaton))
	mcpSrv.AddTool(s.toolTaskRoutingDryRun(), tracked(s.handleTaskRoutingDryRun))
	mcpSrv.AddTool(s.toolAutonomousScanConfigGet(), tracked(s.handleAutonomousScanConfigGet))
	mcpSrv.AddTool(s.toolAutonomousScanConfigSet(), tracked(s.handleAutonomousScanConfigSet))
	mcpSrv.AddTool(s.toolAutonomousPRDScan(), tracked(s.handleAutonomousPRDScan))
	mcpSrv.AddTool(s.toolAutonomousPRDScanResults(), tracked(s.handleAutonomousPRDScanResults))
	mcpSrv.AddTool(s.toolAutonomousPRDScanFix(), tracked(s.handleAutonomousPRDScanFix))
	mcpSrv.AddTool(s.toolAutonomousPRDScanFixloop(), tracked(s.handleAutonomousPRDScanFixloop))
	mcpSrv.AddTool(s.toolAutonomousPRDScanRules(), tracked(s.handleAutonomousPRDScanRules))
	// BL221 (v6.2.0) Phase 4 — type registry, Guided Mode, skills tools.
	mcpSrv.AddTool(s.toolAutonomousTypeList(), tracked(s.handleAutonomousTypeList))
	mcpSrv.AddTool(s.toolAutonomousTypeRegister(), tracked(s.handleAutonomousTypeRegister))
	mcpSrv.AddTool(s.toolAutonomousPRDSetType(), tracked(s.handleAutonomousPRDSetType))
	// Automata tag registry + per-Automaton assignment.
	mcpSrv.AddTool(s.toolAutonomousTagList(), tracked(s.handleAutonomousTagList))
	mcpSrv.AddTool(s.toolAutonomousTagCreate(), tracked(s.handleAutonomousTagCreate))
	mcpSrv.AddTool(s.toolAutonomousTagRename(), tracked(s.handleAutonomousTagRename))
	mcpSrv.AddTool(s.toolAutonomousTagSetParent(), tracked(s.handleAutonomousTagSetParent))
	mcpSrv.AddTool(s.toolAutonomousTagSetColor(), tracked(s.handleAutonomousTagSetColor))
	mcpSrv.AddTool(s.toolAutonomousTagDelete(), tracked(s.handleAutonomousTagDelete))
	mcpSrv.AddTool(s.toolAutonomousTagRegistryStatus(), tracked(s.handleAutonomousTagRegistryStatus))
	mcpSrv.AddTool(s.toolAutonomousTagRegistryDismissNote(), tracked(s.handleAutonomousTagRegistryDismissNote))
	mcpSrv.AddTool(s.toolAutonomousTagSweep(), tracked(s.handleAutonomousTagSweep))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTags(), tracked(s.handleAutonomousPRDSetTags))
	mcpSrv.AddTool(s.toolAutonomousAttentionList(), tracked(s.handleAutonomousAttentionList))
	mcpSrv.AddTool(s.toolSessionSetTags(), tracked(s.handleSessionSetTags))
	mcpSrv.AddTool(s.toolAutonomousPRDSetGuidedMode(), tracked(s.handleAutonomousPRDSetGuidedMode))
	mcpSrv.AddTool(s.toolAutonomousPRDSetPriority(), tracked(s.handleAutonomousPRDSetPriority))
	mcpSrv.AddTool(s.toolAutonomousPRDSetProject(), tracked(s.handleAutonomousPRDSetProject))
	mcpSrv.AddTool(s.toolAutonomousProjectLinkBackfill(), tracked(s.handleAutonomousProjectLinkBackfill))
	mcpSrv.AddTool(s.toolAutonomousPRDSetKind(), tracked(s.handleAutonomousPRDSetKind))
	mcpSrv.AddTool(s.toolAutonomousPRDSetReleaseSize(), tracked(s.handleAutonomousPRDSetReleaseSize))
	mcpSrv.AddTool(s.toolAutonomousPRDSetBreakingChange(), tracked(s.handleAutonomousPRDSetBreakingChange))
	mcpSrv.AddTool(s.toolAutonomousPRDSetWorkerProfile(), tracked(s.handleAutonomousPRDSetWorkerProfile))
	mcpSrv.AddTool(s.toolAutonomousShippedRecord(), tracked(s.handleAutonomousShippedRecord))
	mcpSrv.AddTool(s.toolAutonomousPRDSetOutcome(), tracked(s.handleAutonomousPRDSetOutcome))
	mcpSrv.AddTool(s.toolAutonomousOutcomeCheck(), tracked(s.handleAutonomousOutcomeCheck))
	mcpSrv.AddTool(s.toolAutonomousDeployRecord(), tracked(s.handleAutonomousDeployRecord))
	mcpSrv.AddTool(s.toolAutonomousShippedBackfill(), tracked(s.handleAutonomousShippedBackfill))
	mcpSrv.AddTool(s.toolAutonomousCompletedMigrate(), tracked(s.handleAutonomousCompletedMigrate))
	mcpSrv.AddTool(s.toolAutonomousPRDHold(), tracked(s.handleAutonomousPRDHold))
	mcpSrv.AddTool(s.toolAutonomousPRDReleaseHold(), tracked(s.handleAutonomousPRDReleaseHold))
	mcpSrv.AddTool(s.toolAutonomousHeld(), tracked(s.handleAutonomousHeld))
	mcpSrv.AddTool(s.toolAutonomousHeldMigrate(), tracked(s.handleAutonomousHeldMigrate))
	mcpSrv.AddTool(s.toolAutonomousShippedCounts(), tracked(s.handleAutonomousShippedCounts))
	mcpSrv.AddTool(s.toolAutonomousDefectIntake(), tracked(s.handleAutonomousDefectIntake))
	mcpSrv.AddTool(s.toolAutonomousDefectBatches(), tracked(s.handleAutonomousDefectBatches))
	mcpSrv.AddTool(s.toolAutonomousDefectBatchSplit(), tracked(s.handleAutonomousDefectBatchSplit))
	mcpSrv.AddTool(s.toolAutonomousDefectTinyFixCheck(), tracked(s.handleAutonomousDefectTinyFixCheck))
	mcpSrv.AddTool(s.toolCapacityStatus(), tracked(s.handleCapacityStatus))
	mcpSrv.AddTool(s.toolCapacityAdmission(), tracked(s.handleCapacityAdmission))
	mcpSrv.AddTool(s.toolAutonomousProgress(), tracked(s.handleAutonomousProgress))
	mcpSrv.AddTool(s.toolAutonomousProgressTrend(), tracked(s.handleAutonomousProgressTrend))
	mcpSrv.AddTool(s.toolAutonomousTimeline(), tracked(s.handleAutonomousTimeline))
	mcpSrv.AddTool(s.toolAutonomousLaneFillStatus(), tracked(s.handleAutonomousLaneFillStatus))
	mcpSrv.AddTool(s.toolAutonomousLaneUtilization(), tracked(s.handleAutonomousLaneUtilization))
	mcpSrv.AddTool(s.toolAutonomousInfraRetries(), tracked(s.handleAutonomousInfraRetries))
	mcpSrv.AddTool(s.toolOnboardingReport(), tracked(s.handleOnboardingReport))
	// Trace views (internal/trace) — read-only proxies of /api/trace/*.
	mcpSrv.AddTool(s.toolTraceSession(), tracked(s.handleTraceSession))
	mcpSrv.AddTool(s.toolTraceAutomaton(), tracked(s.handleTraceAutomaton))
	mcpSrv.AddTool(s.toolTraceRollup(), tracked(s.handleTraceRollup))
	mcpSrv.AddTool(s.toolTraceCoverage(), tracked(s.handleTraceCoverage))
	mcpSrv.AddTool(s.toolTraceStats(), tracked(s.handleTraceStats))
	mcpSrv.AddTool(s.toolAutonomousPRDSetTaskNode(), tracked(s.handleAutonomousPRDSetTaskNode))
	mcpSrv.AddTool(s.toolAutonomousPRDSetStoryNode(), tracked(s.handleAutonomousPRDSetStoryNode))
	mcpSrv.AddTool(s.toolAutomationRequirementsReport(), tracked(s.handleAutomationRequirementsReport))
	mcpSrv.AddTool(s.toolModelPullConsentGet(), tracked(s.handleModelPullConsentGet))
	mcpSrv.AddTool(s.toolModelPullConsentSet(), tracked(s.handleModelPullConsentSet))
	mcpSrv.AddTool(s.toolComputeNodeBackendVersions(), tracked(s.handleComputeNodeBackendVersions))
	mcpSrv.AddTool(s.toolAutonomousPRDSetLanePreference(), tracked(s.handleAutonomousPRDSetLanePreference))
	mcpSrv.AddTool(s.toolAutonomousTriage(), tracked(s.handleAutonomousTriage))
	mcpSrv.AddTool(s.toolChecksStatus(), tracked(s.handleChecksStatus))
	mcpSrv.AddTool(s.toolShipStatus(), tracked(s.handleShipStatus))
	mcpSrv.AddTool(s.toolRestartInterruptions(), tracked(s.handleRestartInterruptions))
	mcpSrv.AddTool(s.toolRulesContextStatus(), tracked(s.handleRulesContextStatus))
	mcpSrv.AddTool(s.toolRulesContextSet(), tracked(s.handleRulesContextSet))
	mcpSrv.AddTool(s.toolPlatformContextStatus(), tracked(s.handlePlatformContextStatus))
	mcpSrv.AddTool(s.toolAutonomousDecisions(), tracked(s.handleAutonomousDecisions))
	mcpSrv.AddTool(s.toolHeldQuestions(), tracked(s.handleHeldQuestions))
	mcpSrv.AddTool(s.toolDecisionRecordList(), tracked(s.handleDecisionRecordList))
	mcpSrv.AddTool(s.toolDecisionRecordGet(), tracked(s.handleDecisionRecordGet))
	mcpSrv.AddTool(s.toolDecisionRecordCreate(), tracked(s.handleDecisionRecordCreate))
	mcpSrv.AddTool(s.toolDecisionRecordUpdate(), tracked(s.handleDecisionRecordUpdate))
	mcpSrv.AddTool(s.toolDecisionRecordWithdraw(), tracked(s.handleDecisionRecordWithdraw))
	mcpSrv.AddTool(s.toolPlanRecordList(), tracked(s.handlePlanRecordList))
	mcpSrv.AddTool(s.toolPlanRecordGet(), tracked(s.handlePlanRecordGet))
	mcpSrv.AddTool(s.toolPlanRecordCreate(), tracked(s.handlePlanRecordCreate))
	mcpSrv.AddTool(s.toolPlanRecordUpdate(), tracked(s.handlePlanRecordUpdate))
	mcpSrv.AddTool(s.toolPlanRecordSearch(), tracked(s.handlePlanRecordSearch))
	mcpSrv.AddTool(s.toolPlanRecordImport(), tracked(s.handlePlanRecordImport))
	mcpSrv.AddTool(s.toolPlanMigrate(), tracked(s.handlePlanMigrate))
	mcpSrv.AddTool(s.toolPlanRollup(), tracked(s.handlePlanRollup))
	mcpSrv.AddTool(s.toolPlanCreate(), tracked(s.handlePlanCreate))
	mcpSrv.AddTool(s.toolPlanRename(), tracked(s.handlePlanRename))
	mcpSrv.AddTool(s.toolPlanEdit(), tracked(s.handlePlanEdit))
	mcpSrv.AddTool(s.toolPlanReorder(), tracked(s.handlePlanReorder))
	mcpSrv.AddTool(s.toolPlanReorderAutomata(), tracked(s.handlePlanReorderAutomata))
	mcpSrv.AddTool(s.toolPlanAttach(), tracked(s.handlePlanAttach))
	mcpSrv.AddTool(s.toolPlanDetach(), tracked(s.handlePlanDetach))
	mcpSrv.AddTool(s.toolPlanThemeList(), tracked(s.handlePlanThemeList))
	mcpSrv.AddTool(s.toolPlanThemeSet(), tracked(s.handlePlanThemeSet))
	mcpSrv.AddTool(s.toolPlanArchive(), tracked(s.handlePlanArchive))
	mcpSrv.AddTool(s.toolPlanRestore(), tracked(s.handlePlanRestore))
	mcpSrv.AddTool(s.toolPlanUnattributedList(), tracked(s.handlePlanUnattributedList))
	mcpSrv.AddTool(s.toolPlanAttachBulk(), tracked(s.handlePlanAttachBulk))
	mcpSrv.AddTool(s.toolPlanRowPlanList(), tracked(s.handlePlanRowPlanList))
	mcpSrv.AddTool(s.toolPlanRowPlanConvert(), tracked(s.handlePlanRowPlanConvert))
	mcpSrv.AddTool(s.toolAutonomousRepoCIWatch(), tracked(s.handleAutonomousRepoCIWatch))
	mcpSrv.AddTool(s.toolQuestionStats(), tracked(s.handleQuestionStats))
	mcpSrv.AddTool(s.toolQuestionQuality(), tracked(s.handleQuestionQuality))
	mcpSrv.AddTool(s.toolAutonomousMerge(), tracked(s.handleAutonomousMerge))
	mcpSrv.AddTool(s.toolAutonomousSafeToDelete(), tracked(s.handleAutonomousSafeToDelete))
	mcpSrv.AddTool(s.toolAutonomousMergePipelineGet(), tracked(s.handleAutonomousMergePipelineGet))
	mcpSrv.AddTool(s.toolAutonomousReleaseReadiness(), tracked(s.handleAutonomousReleaseReadiness))
	mcpSrv.AddTool(s.toolAutonomousMergePipelineSetRecord(), tracked(s.handleAutonomousMergePipelineSetRecord))
	mcpSrv.AddTool(s.toolAutonomousMergePipelineValidate(), tracked(s.handleAutonomousMergePipelineValidate))

	// Branch reaper: the report is read-only; the run and the restore are the operator writes.
	mcpSrv.AddTool(s.toolAutonomousBranchReap(), tracked(s.handleAutonomousBranchReap))
	mcpSrv.AddTool(s.toolAutonomousBranchReapRun(), tracked(s.handleAutonomousBranchReapRun))
	mcpSrv.AddTool(s.toolAutonomousBranchReapRestore(), tracked(s.handleAutonomousBranchReapRestore))

	// Remote branch reaper: same three, over the branches on origin; the run deletes nothing while autonomous.remote_reap_enabled is unset.
	mcpSrv.AddTool(s.toolAutonomousRemoteReap(), tracked(s.handleAutonomousRemoteReap))
	mcpSrv.AddTool(s.toolAutonomousRemoteReapRun(), tracked(s.handleAutonomousRemoteReapRun))
	mcpSrv.AddTool(s.toolAutonomousRemoteReapRestore(), tracked(s.handleAutonomousRemoteReapRestore))
	mcpSrv.AddTool(s.toolReleasePushStatus(), tracked(s.handleReleasePushStatus)) // release_push_status: push/tag settings, CI window and last release
	mcpSrv.AddTool(s.toolAutonomousMergeShadowStatus(), tracked(s.handleAutonomousMergeShadowStatus))
	mcpSrv.AddTool(s.toolAutonomousDeployGet(), tracked(s.handleAutonomousDeployGet))
	mcpSrv.AddTool(s.toolAutonomousDeployRun(), tracked(s.handleAutonomousDeployRun))
	mcpSrv.AddTool(s.toolAutonomousCleanupStatus(), tracked(s.handleAutonomousCleanupStatus))
	mcpSrv.AddTool(s.toolAutonomousUncommittedWork(), tracked(s.handleAutonomousUncommittedWork))     // autonomous_uncommitted_work: policy, scope and held tasks
	mcpSrv.AddTool(s.toolAutonomousUnlandedWork(), tracked(s.handleAutonomousUnlandedWork))           // autonomous_unlanded_work: archived branches with work not on the default branch
	mcpSrv.AddTool(s.toolAutonomousFinishedWork(), tracked(s.handleAutonomousFinishedWork))           // autonomous_finished_work: finished work waiting to land
	mcpSrv.AddTool(s.toolAutonomousFinishedWorkRun(), tracked(s.handleAutonomousFinishedWorkRun))     // autonomous_finished_work_run: run one sweep pass or the audit
	mcpSrv.AddTool(s.toolAutonomousDormantFeatures(), tracked(s.handleAutonomousDormantFeatures))     // autonomous_dormant_features: shipped features that are dormant
	mcpSrv.AddTool(s.toolAutonomousPRDAcceptForMerge(), tracked(s.handleAutonomousPRDAcceptForMerge)) // accept one exact commit for merging
	mcpSrv.AddTool(s.toolAutonomousPRDMergeSelection(), tracked(s.handleAutonomousPRDMergeSelection)) // what datawatch may merge, and why not
	mcpSrv.AddTool(s.toolAutonomousLandingKeep(), tracked(s.handleAutonomousLandingKeep))             // autonomous_landing_keep: keep the branch unmerged on purpose
	mcpSrv.AddTool(s.toolAutonomousLandingDrop(), tracked(s.handleAutonomousLandingDrop))             // autonomous_landing_drop: record that the work will not be merged
	mcpSrv.AddTool(s.toolAutonomousRequestWatch(), tracked(s.handleAutonomousRequestWatch))           // autonomous_request_watch: in-flight model request observations
	// autonomous_protected_paths: action, rules source, protected list, held tasks and authorised paths
	mcpSrv.AddTool(s.toolAutonomousProtectedPaths(), tracked(s.handleAutonomousProtectedPaths))
	// autonomous_standard_tasks: built-in standard tasks the decomposer adds to each story (same object as the REST read)
	mcpSrv.AddTool(s.toolAutonomousStandardTasks(), tracked(s.handleAutonomousStandardTasks))
	// packs_*: installable pack setting, inputs, install, accept, remove (proxy /api/packs)
	mcpSrv.AddTool(s.toolPacksList(), tracked(s.handlePacksList))
	mcpSrv.AddTool(s.toolPacksSettingGet(), tracked(s.handlePacksSettingGet))
	mcpSrv.AddTool(s.toolPacksSettingSet(), tracked(s.handlePacksSettingSet))
	mcpSrv.AddTool(s.toolPacksInputsGet(), tracked(s.handlePacksInputsGet))
	mcpSrv.AddTool(s.toolPacksInputsSet(), tracked(s.handlePacksInputsSet))
	mcpSrv.AddTool(s.toolPacksInstall(), tracked(s.handlePacksInstall))
	mcpSrv.AddTool(s.toolPacksAccept(), tracked(s.handlePacksAccept))
	mcpSrv.AddTool(s.toolPacksRemove(), tracked(s.handlePacksRemove))
	// autonomous_prd_set_authorized_paths: replace one Automaton's authorised protected paths
	mcpSrv.AddTool(s.toolAutonomousPRDSetAuthorizedPaths(), tracked(s.handleAutonomousPRDSetAuthorizedPaths))
	mcpSrv.AddTool(s.toolAutonomousPendingItems(), tracked(s.handleAutonomousPendingItems))               // autonomous_pending_items: pending items, policy, file registry, held Automations
	mcpSrv.AddTool(s.toolAutonomousPendingItemAdd(), tracked(s.handleAutonomousPendingItemAdd))           // autonomous_pending_item_add: record a waiting item
	mcpSrv.AddTool(s.toolAutonomousPendingItemAttach(), tracked(s.handleAutonomousPendingItemAttach))     // autonomous_pending_item_attach: attach an Automaton to a waiting item
	mcpSrv.AddTool(s.toolAutonomousPendingItemsRefresh(), tracked(s.handleAutonomousPendingItemsRefresh)) // autonomous_pending_items_refresh: read the file registry now
	mcpSrv.AddTool(s.toolAutonomousOverlapSearch(), tracked(s.handleAutonomousOverlapSearch))
	mcpSrv.AddTool(s.toolSecurityFailureList(), tracked(s.handleSecurityFailureList))
	mcpSrv.AddTool(s.toolDependencyUpdateStatus(), tracked(s.handleDependencyUpdateStatus))
	mcpSrv.AddTool(s.toolSupervisorWatchList(), tracked(s.handleSupervisorWatchList))
	mcpSrv.AddTool(s.toolSupervisorWatchStats(), tracked(s.handleSupervisorWatchStats))
	mcpSrv.AddTool(s.toolPriorityStalls(), tracked(s.handlePriorityStalls))
	mcpSrv.AddTool(s.toolHousekeepingRepairs(), tracked(s.handleHousekeepingRepairs))
	mcpSrv.AddTool(s.toolGateRepairs(), tracked(s.handleGateRepairs))
	mcpSrv.AddTool(s.toolGateRepairStatus(), tracked(s.handleGateRepairStatus)) // autonomous_gate_repair_status: mode, records, budget
	mcpSrv.AddTool(s.toolGateRepairRun(), tracked(s.handleGateRepairRun))       // autonomous_gate_repair_run: run now (one gate or a pass)
	mcpSrv.AddTool(s.toolSupervisorLoopJobs(), tracked(s.handleSupervisorLoopJobs))
	mcpSrv.AddTool(s.toolSupervisorLoopRuns(), tracked(s.handleSupervisorLoopRuns))
	mcpSrv.AddTool(s.toolSupervisorLoopRunJob(), tracked(s.handleSupervisorLoopRunJob))
	mcpSrv.AddTool(s.toolSupervisorLoopEval(), tracked(s.handleSupervisorLoopEval))
	mcpSrv.AddTool(s.toolSupervisorLoopStats(), tracked(s.handleSupervisorLoopStats))
	mcpSrv.AddTool(s.toolSupervisorSetup(), tracked(s.handleSupervisorSetup))
	mcpSrv.AddTool(s.toolSupervisorState(), tracked(s.handleSupervisorState))
	mcpSrv.AddTool(s.toolSupervisorCorrection(), tracked(s.handleSupervisorCorrection))
	mcpSrv.AddTool(s.toolAutonomousPeerEvents(), tracked(s.handleAutonomousPeerEvents))
	mcpSrv.AddTool(s.toolAutonomousPeerEventsControl(), tracked(s.handleAutonomousPeerEventsControl))
	mcpSrv.AddTool(s.toolAutonomousPRDSetSkills(), tracked(s.handleAutonomousPRDSetSkills))
	mcpSrv.AddTool(s.toolAutonomousPRDSetQualityGates(), tracked(s.handleAutonomousPRDSetQualityGates)) // BL367
	mcpSrv.AddTool(s.toolAutonomousPRDSetContinueOnStoryFailure(), tracked(s.handleAutonomousPRDSetContinueOnStoryFailure))
	// autonomous_prd_set_notify_events
	mcpSrv.AddTool(s.toolAutonomousPRDSetNotifyEvents(), tracked(s.handleAutonomousPRDSetNotifyEvents))
	mcpSrv.AddTool(s.toolAutonomousPRDSetGit(), tracked(s.handleAutonomousPRDSetGit))                     // BL407 Phase 5
	mcpSrv.AddTool(s.toolAutonomousPRDSetMemorySeed(), tracked(s.handleAutonomousPRDSetMemorySeed))       // BL386 P1
	mcpSrv.AddTool(s.toolAutonomousPRDSetMemoryHarvest(), tracked(s.handleAutonomousPRDSetMemoryHarvest)) // BL386 P2
	// BL303 S2 — guardrail library + profiles + per-Automaton override.
	mcpSrv.AddTool(s.toolGuardrailLibraryList(), tracked(s.handleGuardrailLibraryList))
	mcpSrv.AddTool(s.toolGuardrailProfileList(), tracked(s.handleGuardrailProfileList))
	mcpSrv.AddTool(s.toolGuardrailProfileCreate(), tracked(s.handleGuardrailProfileCreate))
	mcpSrv.AddTool(s.toolGuardrailProfileGet(), tracked(s.handleGuardrailProfileGet))
	mcpSrv.AddTool(s.toolGuardrailProfileUpdate(), tracked(s.handleGuardrailProfileUpdate))
	mcpSrv.AddTool(s.toolGuardrailProfileDelete(), tracked(s.handleGuardrailProfileDelete))
	mcpSrv.AddTool(s.toolPerAutomatonGuardrailsSet(), tracked(s.handlePerAutomatonGuardrailsSet))
	mcpSrv.AddTool(s.toolSessionGuardrailRun(), tracked(s.handleSessionGuardrailRun))         // BL303 S3 T15
	mcpSrv.AddTool(s.toolSessionGuardrailApprove(), tracked(s.handleSessionGuardrailApprove)) // GH#153
	// BL410 Phase 1 — retry profiles + per-Automaton retry policy.
	mcpSrv.AddTool(s.toolRetryProfileList(), tracked(s.handleRetryProfileList))
	mcpSrv.AddTool(s.toolRetryProfileCreate(), tracked(s.handleRetryProfileCreate))
	mcpSrv.AddTool(s.toolRetryProfileGet(), tracked(s.handleRetryProfileGet))
	mcpSrv.AddTool(s.toolRetryProfileUpdate(), tracked(s.handleRetryProfileUpdate))
	mcpSrv.AddTool(s.toolRetryProfileDelete(), tracked(s.handleRetryProfileDelete))
	mcpSrv.AddTool(s.toolPerAutomatonRetryPolicySet(), tracked(s.handlePerAutomatonRetryPolicySet))
	// Automation orchestration — automation CRUD tools.
	mcpSrv.AddTool(s.toolAutomationList(), tracked(s.handleAutomationList))
	mcpSrv.AddTool(s.toolAutomationGet(), tracked(s.handleAutomationGet))
	mcpSrv.AddTool(s.toolAutomationMergedMembers(), tracked(s.handleAutomationMergedMembers))
	mcpSrv.AddTool(s.toolAutomationCreate(), tracked(s.handleAutomationCreate))
	mcpSrv.AddTool(s.toolAutomationUpdate(), tracked(s.handleAutomationUpdate))
	mcpSrv.AddTool(s.toolAutomationDelete(), tracked(s.handleAutomationDelete))
	mcpSrv.AddTool(s.toolAutomationActivate(), tracked(s.handleAutomationActivate))
	mcpSrv.AddTool(s.toolAutomationReturnToDraft(), tracked(s.handleAutomationReturnToDraft))
	mcpSrv.AddTool(s.toolAutomationImportGraph(), tracked(s.handleAutomationImportGraph))
	mcpSrv.AddTool(s.toolAutomationPause(), tracked(s.handleAutomationPause))
	mcpSrv.AddTool(s.toolAutomationResume(), tracked(s.handleAutomationResume))
	mcpSrv.AddTool(s.toolAutomationCancel(), tracked(s.handleAutomationCancel))
	mcpSrv.AddTool(s.toolAutomationSkipMember(), tracked(s.handleAutomationSkipMember))
	mcpSrv.AddTool(s.toolAutomationRenameStage(), tracked(s.handleAutomationRenameStage))
	mcpSrv.AddTool(s.toolAutomationInsertMember(), tracked(s.handleAutomationInsertMember))
	mcpSrv.AddTool(s.toolAutomationRemoveMember(), tracked(s.handleAutomationRemoveMember))
	mcpSrv.AddTool(s.toolAutomationReorderEdges(), tracked(s.handleAutomationReorderEdges))
	mcpSrv.AddTool(s.toolAutomationApproveInsert(), tracked(s.handleAutomationApproveInsert))
	mcpSrv.AddTool(s.toolAutomationSetLLM(), tracked(s.handleAutomationSetLLM))
	mcpSrv.AddTool(s.toolAutomationSetVerificationLLM(), tracked(s.handleAutomationSetVerificationLLM))
	mcpSrv.AddTool(s.toolAutomationSetBudget(), tracked(s.handleAutomationSetBudget))
	mcpSrv.AddTool(s.toolAutomationSetEffortCeiling(), tracked(s.handleAutomationSetEffortCeiling))
	mcpSrv.AddTool(s.toolAutomationSetDecisionAssistant(), tracked(s.handleAutomationSetDecisionAssistant))
	mcpSrv.AddTool(s.toolAutomationSetMaxParallel(), tracked(s.handleAutomationSetMaxParallel))
	mcpSrv.AddTool(s.toolAutomationSetStageGate(), tracked(s.handleAutomationSetStageGate))
	// BL221 (v6.2.0) Phase 5 — template store CRUD tools.
	mcpSrv.AddTool(s.toolAutonomousTemplateList(), tracked(s.handleAutonomousTemplateList))
	mcpSrv.AddTool(s.toolAutonomousTemplateCreate(), tracked(s.handleAutonomousTemplateCreate))
	mcpSrv.AddTool(s.toolAutonomousTemplateGet(), tracked(s.handleAutonomousTemplateGet))
	mcpSrv.AddTool(s.toolAutonomousTemplateUpdate(), tracked(s.handleAutonomousTemplateUpdate))
	mcpSrv.AddTool(s.toolAutonomousTemplateDelete(), tracked(s.handleAutonomousTemplateDelete))
	mcpSrv.AddTool(s.toolAutonomousTemplateInstantiate(), tracked(s.handleAutonomousTemplateInstantiate))
	mcpSrv.AddTool(s.toolAutonomousPRDCloneToTemplate(), tracked(s.handleAutonomousPRDCloneToTemplate))
	// S14b — per-pod alert rules + observer-driven autoscaling.
	mcpSrv.AddTool(s.toolAlertRuleList(), tracked(s.handleAlertRuleList))
	mcpSrv.AddTool(s.toolAlertRuleGet(), tracked(s.handleAlertRuleGet))
	mcpSrv.AddTool(s.toolAlertRuleCreate(), tracked(s.handleAlertRuleCreate))
	mcpSrv.AddTool(s.toolAlertRuleUpdate(), tracked(s.handleAlertRuleUpdate))
	mcpSrv.AddTool(s.toolAlertRuleDelete(), tracked(s.handleAlertRuleDelete))
	mcpSrv.AddTool(s.toolAlertRuleEnable(), tracked(s.handleAlertRuleEnable))
	mcpSrv.AddTool(s.toolAlertRuleDisable(), tracked(s.handleAlertRuleDisable))
	mcpSrv.AddTool(s.toolAlertRuleFirings(), tracked(s.handleAlertRuleFirings))
	// Sprint S7 (v3.11.0) — BL33 plugin framework.
	mcpSrv.AddTool(s.toolPluginsList(), tracked(s.handlePluginsList))
	mcpSrv.AddTool(s.toolPluginsReload(), tracked(s.handlePluginsReload))
	mcpSrv.AddTool(s.toolPluginGet(), tracked(s.handlePluginGet))
	mcpSrv.AddTool(s.toolPluginEnable(), tracked(s.handlePluginEnable))
	mcpSrv.AddTool(s.toolPluginDisable(), tracked(s.handlePluginDisable))
	mcpSrv.AddTool(s.toolPluginTest(), tracked(s.handlePluginTest))
	// BL244 (v6.3.0) — Manifest v2.1 CLI subcommand runner.
	mcpSrv.AddTool(s.toolPluginRunSubcommand(), tracked(s.handlePluginRunSubcommand))
	// BL325 (v8.1.0) — community registry install + browse.
	mcpSrv.AddTool(s.toolPluginInstall(), tracked(s.handlePluginInstall))
	mcpSrv.AddTool(s.toolPluginBrowseRegistry(), tracked(s.handlePluginBrowseRegistry))
	// BL403 (plugin service reads) — service status, widgets and token
	// usage over the same REST handlers the widget/token routes use.
	mcpSrv.AddTool(s.toolPluginServiceStatus(), tracked(s.handlePluginServiceStatus))
	mcpSrv.AddTool(s.toolPluginWidgetList(), tracked(s.handlePluginWidgetList))
	mcpSrv.AddTool(s.toolPluginWidgetGet(), tracked(s.handlePluginWidgetGet))
	mcpSrv.AddTool(s.toolPluginTokenList(), tracked(s.handlePluginTokenList))
	// Managed-plugin lifecycle writes + token rotation over the same
	// REST handlers; attach-only plugins are refused by the server.
	mcpSrv.AddTool(s.toolPluginServiceStart(), tracked(s.handlePluginServiceStart))
	mcpSrv.AddTool(s.toolPluginServiceStop(), tracked(s.handlePluginServiceStop))
	mcpSrv.AddTool(s.toolPluginServiceRestart(), tracked(s.handlePluginServiceRestart))
	mcpSrv.AddTool(s.toolPluginTokenRotate(), tracked(s.handlePluginTokenRotate))
	// BL242 (v6.4.0) — centralized secrets manager.
	mcpSrv.AddTool(s.toolSecretList(), tracked(s.handleSecretList))
	mcpSrv.AddTool(s.toolSecretGet(), tracked(s.handleSecretGet))
	mcpSrv.AddTool(s.toolSecretSet(), tracked(s.handleSecretSet))
	mcpSrv.AddTool(s.toolSecretDelete(), tracked(s.handleSecretDelete))
	mcpSrv.AddTool(s.toolSecretExists(), tracked(s.handleSecretExists))
	// BL267 (v6.15.0) — Vault backend status surface.
	mcpSrv.AddTool(s.toolSecretsVaultStatus(), tracked(s.handleSecretsVaultStatus))
	// BL274 (v6.16.0) — Docs-as-MCP-Interface: search, read, list-howtos, apply.
	mcpSrv.AddTool(s.toolDocsSearch(), tracked(s.handleDocsSearch))
	mcpSrv.AddTool(s.toolDocsRead(), tracked(s.handleDocsRead))
	mcpSrv.AddTool(s.toolDocsListHowtos(), tracked(s.handleDocsListHowtos))
	mcpSrv.AddTool(s.toolDocsApply(), tracked(s.handleDocsApply))
	// BL274 (v6.22.0 audit-honesty backfill) — docs trust tools. S1 claimed
	// 7-surface parity for the trust system but MCP shipped with zero trust
	// tools; verified gap during the operator's spot-check 2026-05-08.
	mcpSrv.AddTool(s.toolDocsTrustList(), tracked(s.handleDocsTrustList))
	mcpSrv.AddTool(s.toolDocsTrustAdd(), tracked(s.handleDocsTrustAdd))
	mcpSrv.AddTool(s.toolDocsTrustRemove(), tracked(s.handleDocsTrustRemove))
	mcpSrv.AddTool(s.toolDocsTrustPending(), tracked(s.handleDocsTrustPending))
	mcpSrv.AddTool(s.toolDocsTrustAccept(), tracked(s.handleDocsTrustAccept))
	mcpSrv.AddTool(s.toolDocsTrustDismiss(), tracked(s.handleDocsTrustDismiss))
	// BL255 (v6.7.0) — skills registry + sync (PAI default).
	mcpSrv.AddTool(s.toolSkillsRegistryList(), tracked(s.handleSkillsRegistryList))
	mcpSrv.AddTool(s.toolSkillsRegistryGet(), tracked(s.handleSkillsRegistryGet))
	mcpSrv.AddTool(s.toolSkillsRegistryCreate(), tracked(s.handleSkillsRegistryCreate))
	mcpSrv.AddTool(s.toolSkillsRegistryUpdate(), tracked(s.handleSkillsRegistryUpdate))
	mcpSrv.AddTool(s.toolSkillsRegistryDelete(), tracked(s.handleSkillsRegistryDelete))
	mcpSrv.AddTool(s.toolSkillsRegistryAddDefault(), tracked(s.handleSkillsRegistryAddDefault))
	mcpSrv.AddTool(s.toolSkillsRegistryConnect(), tracked(s.handleSkillsRegistryConnect))
	mcpSrv.AddTool(s.toolSkillsRegistryAvailable(), tracked(s.handleSkillsRegistryAvailable))
	mcpSrv.AddTool(s.toolSkillsRegistrySync(), tracked(s.handleSkillsRegistrySync))
	mcpSrv.AddTool(s.toolSkillsRegistryUnsync(), tracked(s.handleSkillsRegistryUnsync))
	mcpSrv.AddTool(s.toolSkillsList(), tracked(s.handleSkillsList))
	mcpSrv.AddTool(s.toolSkillsGet(), tracked(s.handleSkillsGet))
	mcpSrv.AddTool(s.toolSkillLoad(), tracked(s.handleSkillLoad))
	// BL257 P1 (v6.8.0) — operator identity / Telos.
	mcpSrv.AddTool(s.toolIdentityGet(), tracked(s.handleIdentityGet))
	mcpSrv.AddTool(s.toolIdentitySet(), tracked(s.handleIdentitySet))
	mcpSrv.AddTool(s.toolIdentityUpdate(), tracked(s.handleIdentityUpdate))
	mcpSrv.AddTool(s.toolIdentityConfigure(), tracked(s.handleIdentityConfigure)) // BL257 P2 v6.8.1
	mcpSrv.AddTool(s.toolIdentityBackups(), tracked(s.handleIdentityBackups))
	mcpSrv.AddTool(s.toolIdentityRestore(), tracked(s.handleIdentityRestore))
	mcpSrv.AddTool(s.toolIdentityReset(), tracked(s.handleIdentityReset))
	// BL258 (v6.9.0) — Algorithm Mode 7-phase per-session harness.
	mcpSrv.AddTool(s.toolAlgorithmList(), tracked(s.handleAlgorithmList))
	mcpSrv.AddTool(s.toolAlgorithmGet(), tracked(s.handleAlgorithmGet))
	mcpSrv.AddTool(s.toolAlgorithmStart(), tracked(s.handleAlgorithmStart))
	mcpSrv.AddTool(s.toolAlgorithmAdvance(), tracked(s.handleAlgorithmAdvance))
	mcpSrv.AddTool(s.toolAlgorithmEdit(), tracked(s.handleAlgorithmEdit))
	mcpSrv.AddTool(s.toolAlgorithmAbort(), tracked(s.handleAlgorithmAbort))
	mcpSrv.AddTool(s.toolAlgorithmReset(), tracked(s.handleAlgorithmReset))
	mcpSrv.AddTool(s.toolAlgorithmMeasure(), tracked(s.handleAlgorithmMeasure)) // BL259 P2 v6.10.1
	// BL259 P1 (v6.10.0) — Evals framework.
	mcpSrv.AddTool(s.toolEvalListSuites(), tracked(s.handleEvalListSuites))
	mcpSrv.AddTool(s.toolEvalRun(), tracked(s.handleEvalRun))
	mcpSrv.AddTool(s.toolEvalListRuns(), tracked(s.handleEvalListRuns))
	mcpSrv.AddTool(s.toolEvalGetRun(), tracked(s.handleEvalGetRun))
	// BL260 (v6.11.0) — Council Mode multi-agent debate.
	mcpSrv.AddTool(s.toolCouncilPersonas(), tracked(s.handleCouncilPersonasMCP))
	mcpSrv.AddTool(s.toolCouncilRun(), tracked(s.handleCouncilRunMCP))
	mcpSrv.AddTool(s.toolCouncilListRuns(), tracked(s.handleCouncilListRunsMCP))
	mcpSrv.AddTool(s.toolCouncilGetRun(), tracked(s.handleCouncilGetRunMCP))
	mcpSrv.AddTool(s.toolCouncilRunCancel(), tracked(s.handleCouncilRunCancelMCP)) // v7.0.0 S3
	// BL296 — individual persona get/set.
	mcpSrv.AddTool(s.toolCouncilPersonasGet(), tracked(s.handleCouncilPersonasGetMCP))
	mcpSrv.AddTool(s.toolCouncilPersonasSet(), tracked(s.handleCouncilPersonasSetMCP))
	// BL297 (v6.22.3) — persona-wizard tools.
	mcpSrv.AddTool(s.toolCouncilPersonaOneShot(), tracked(s.handleCouncilPersonaOneShotMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftStart(), tracked(s.handleCouncilPersonaDraftStartMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftAnswer(), tracked(s.handleCouncilPersonaDraftAnswerMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftRefine(), tracked(s.handleCouncilPersonaDraftRefineMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftSave(), tracked(s.handleCouncilPersonaDraftSaveMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftList(), tracked(s.handleCouncilPersonaDraftListMCP))
	mcpSrv.AddTool(s.toolCouncilPersonaDraftPurge(), tracked(s.handleCouncilPersonaDraftPurgeMCP))
	// BL297 v6.22.4 / BL295 — runtime config knob.
	mcpSrv.AddTool(s.toolCouncilConfigGet(), tracked(s.handleCouncilConfigGetMCP))
	mcpSrv.AddTool(s.toolCouncilConfigSet(), tracked(s.handleCouncilConfigSetMCP))
	// v7.0.0 S1 — ComputeNode registry.
	mcpSrv.AddTool(s.toolComputeNodeList(), tracked(s.handleComputeNodeListMCP))
	mcpSrv.AddTool(s.toolComputeNodeGet(), tracked(s.handleComputeNodeGetMCP))
	mcpSrv.AddTool(s.toolComputeNodeAdd(), tracked(s.handleComputeNodeAddMCP))
	mcpSrv.AddTool(s.toolComputeNodeUpdate(), tracked(s.handleComputeNodeUpdateMCP))
	mcpSrv.AddTool(s.toolComputeNodeDelete(), tracked(s.handleComputeNodeDeleteMCP))
	mcpSrv.AddTool(s.toolComputeNodeHealth(), tracked(s.handleComputeNodeHealthMCP))
	mcpSrv.AddTool(s.toolComputeNodeDrain(), tracked(s.handleComputeNodeDrainMCP))
	mcpSrv.AddTool(s.toolComputeNodeUndrain(), tracked(s.handleComputeNodeUndrainMCP))
	mcpSrv.AddTool(s.toolComputeNodeDetail(), tracked(s.handleComputeNodeDetailMCP))
	mcpSrv.AddTool(s.toolComputeNodeHeadroomMeasure(), tracked(s.handleComputeNodeHeadroomMeasureMCP))
	mcpSrv.AddTool(s.toolComputeNodeHeadroomGet(), tracked(s.handleComputeNodeHeadroomGetMCP))
	mcpSrv.AddTool(s.toolComputePinSettings(), tracked(s.handleComputePinSettingsMCP))
	mcpSrv.AddTool(s.toolComputeServedModels(), tracked(s.handleComputeServedModels))
	// alpha.23b — observer-peer attach/detach + free-list.
	mcpSrv.AddTool(s.toolObserverPeersFree(), tracked(s.handleObserverPeersFreeMCP))
	mcpSrv.AddTool(s.toolComputeNodeAttachObserver(), tracked(s.handleComputeNodeAttachObserverMCP))
	mcpSrv.AddTool(s.toolComputeNodeDetachObserver(), tracked(s.handleComputeNodeDetachObserverMCP))
	// alpha.24 #231 — observer peers grouped by CN + federation meta-peers.
	mcpSrv.AddTool(s.toolObserverPeersByNode(), tracked(s.handleObserverPeersByNodeMCP))
	mcpSrv.AddTool(s.toolFederationMetaPeers(), tracked(s.handleFederationMetaPeersMCP))
	// alpha.33 #244 — Ollama marketplace + model pull/remove.
	mcpSrv.AddTool(s.toolMarketplaceCatalog(), tracked(s.handleMarketplaceCatalogMCP))
	mcpSrv.AddTool(s.toolComputeNodePullModel(), tracked(s.handleComputeNodePullModelMCP))
	mcpSrv.AddTool(s.toolComputeNodeRemoveModel(), tracked(s.handleComputeNodeRemoveModelMCP))
	mcpSrv.AddTool(s.toolMarketplacePullTask(), tracked(s.handleMarketplacePullTaskMCP))
	// Missing-model placement asks (policy "ask"): list pending + approve/deny.
	mcpSrv.AddTool(s.toolComputePlacementList(), tracked(s.handleComputePlacementListMCP))
	mcpSrv.AddTool(s.toolComputePlacementAnswer(), tracked(s.handleComputePlacementAnswerMCP))
	// v7.0.0 S2 — LLM-inference registry.
	mcpSrv.AddTool(s.toolLLMList(), tracked(s.handleLLMListMCP))
	mcpSrv.AddTool(s.toolLLMGet(), tracked(s.handleLLMGetMCP))
	mcpSrv.AddTool(s.toolLLMAdd(), tracked(s.handleLLMAddMCP))
	mcpSrv.AddTool(s.toolLLMUpdate(), tracked(s.handleLLMUpdateMCP))
	mcpSrv.AddTool(s.toolLLMDelete(), tracked(s.handleLLMDeleteMCP))
	mcpSrv.AddTool(s.toolLLMTest(), tracked(s.handleLLMTestMCP))
	mcpSrv.AddTool(s.toolLLMClassifier(), tracked(s.handleLLMClassifier))
	mcpSrv.AddTool(s.toolLLMEnable(), tracked(s.handleLLMEnableMCP))
	mcpSrv.AddTool(s.toolLLMDisable(), tracked(s.handleLLMDisableMCP))
	// v7.0.0-alpha.37 — Enabled Models + in_use.
	mcpSrv.AddTool(s.toolLLMInUse(), tracked(s.handleLLMInUseMCP))
	mcpSrv.AddTool(s.toolLLMRefreshModels(), tracked(s.handleLLMRefreshModelsMCP))
	mcpSrv.AddTool(s.toolLLMAddModel(), tracked(s.handleLLMAddModelMCP))
	mcpSrv.AddTool(s.toolLLMRemoveModel(), tracked(s.handleLLMRemoveModelMCP))
	mcpSrv.AddTool(s.toolLLMListModels(), tracked(s.handleLLMListModelsMCP))
	// BL391 — multi-provider web search registry.
	mcpSrv.AddTool(s.toolWebSearchProvidersList(), tracked(s.handleWebSearchProvidersListMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderGet(), tracked(s.handleWebSearchProviderGetMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderAdd(), tracked(s.handleWebSearchProviderAddMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderUpdate(), tracked(s.handleWebSearchProviderUpdateMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderDelete(), tracked(s.handleWebSearchProviderDeleteMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderEnable(), tracked(s.handleWebSearchProviderEnableMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderDisable(), tracked(s.handleWebSearchProviderDisableMCP))
	mcpSrv.AddTool(s.toolWebSearchProviderTest(), tracked(s.handleWebSearchProviderTestMCP))
	mcpSrv.AddTool(s.toolWebSearchStatsV2(), tracked(s.handleWebSearchStatsV2MCP))
	mcpSrv.AddTool(s.toolWebSearchHistory(), tracked(s.handleWebSearchHistoryMCP))
	// v7.0.0 alpha.5.x — memory scope-hierarchy MCP tools.
	mcpSrv.AddTool(s.toolMemoryScopeRecall(), tracked(s.handleMemoryScopeRecallMCP))
	mcpSrv.AddTool(s.toolMemoryScopeBorrow(), tracked(s.handleMemoryScopeBorrowMCP))
	mcpSrv.AddTool(s.toolMemoryScopeSeed(), tracked(s.handleMemoryScopeSeedMCP))
	mcpSrv.AddTool(s.toolMemoryScopePromote(), tracked(s.handleMemoryScopePromoteMCP))
	mcpSrv.AddTool(s.toolMemoryArchiveImport(), tracked(s.handleMemoryArchiveImport))   // BL386 P3
	mcpSrv.AddTool(s.toolMemoryHandoff(), tracked(s.handleMemoryHandoff))               // BL386 P4
	mcpSrv.AddTool(s.toolMemoryPRDReport(), tracked(s.handleMemoryPRDReport))           // BL386 P4
	mcpSrv.AddTool(s.toolMemoryScopeInventory(), tracked(s.handleMemoryScopeInventory)) // BL386 P5
	// BL332 T42c — discussion scope MCP tools.
	mcpSrv.AddTool(s.toolDiscussionWrite(), tracked(s.handleDiscussionWrite))
	mcpSrv.AddTool(s.toolDiscussionRecall(), tracked(s.handleDiscussionRecall))
	mcpSrv.AddTool(s.toolDiscussionWAL(), tracked(s.handleDiscussionWAL))
	mcpSrv.AddTool(s.toolDiscussionParticipants(), tracked(s.handleDiscussionParticipants))
	// BL243 (v6.5.0+) — Tailscale k8s sidecar.
	mcpSrv.AddTool(s.toolTailscaleStatus(), tracked(s.handleTailscaleStatus))
	mcpSrv.AddTool(s.toolTailscaleNodes(), tracked(s.handleTailscaleNodes))
	mcpSrv.AddTool(s.toolTailscaleACLPush(), tracked(s.handleTailscaleACLPush))
	mcpSrv.AddTool(s.toolTailscaleACLGenerate(), tracked(s.handleTailscaleACLGenerate)) // Phase 3
	mcpSrv.AddTool(s.toolTailscaleAuthKey(), tracked(s.handleTailscaleAuthKey))         // Phase 2
	// Sprint S9 (v4.1.0) — BL171 datawatch-observer.
	mcpSrv.AddTool(s.toolObserverStats(), tracked(s.handleObserverStats))
	mcpSrv.AddTool(s.toolObserverEnvelopes(), tracked(s.handleObserverEnvelopesMCP))
	mcpSrv.AddTool(s.toolObserverEnvelopesAllPeers(), tracked(s.handleObserverEnvelopesAllPeers))
	mcpSrv.AddTool(s.toolObserverEnvelope(), tracked(s.handleObserverEnvelope))
	mcpSrv.AddTool(s.toolObserverConfigGet(), tracked(s.handleObserverConfigGet))
	mcpSrv.AddTool(s.toolObserverConfigSet(), tracked(s.handleObserverConfigSet))
	// BL172 (S11) — peer registry parity.
	mcpSrv.AddTool(s.toolObserverPeersList(), tracked(s.handleObserverPeersList))
	// Observer pull protocol (pull mode) — live per-peer pull state.
	mcpSrv.AddTool(s.toolObserverPullStatus(), tracked(s.handleObserverPullStatus))
	mcpSrv.AddTool(s.toolObserverPeerGet(), tracked(s.handleObserverPeerGet))
	mcpSrv.AddTool(s.toolObserverPeerStats(), tracked(s.handleObserverPeerStats))
	mcpSrv.AddTool(s.toolObserverPeerRegister(), tracked(s.handleObserverPeerRegister))
	mcpSrv.AddTool(s.toolObserverPeerDelete(), tracked(s.handleObserverPeerDelete))
	// S13 — agent-flavoured aliases.
	mcpSrv.AddTool(s.toolObserverAgentStats(), tracked(s.handleObserverAgentStats))
	mcpSrv.AddTool(s.toolObserverAgentList(), tracked(s.handleObserverAgentList))
	// Sprint S8 (v4.0.0) — BL117 PRD-DAG orchestrator.
	mcpSrv.AddTool(s.toolOrchestratorConfigGet(), tracked(s.handleOrchestratorConfigGet))
	mcpSrv.AddTool(s.toolOrchestratorConfigSet(), tracked(s.handleOrchestratorConfigSet))
	mcpSrv.AddTool(s.toolOrchestratorGraphList(), tracked(s.handleOrchestratorGraphList))
	mcpSrv.AddTool(s.toolOrchestratorGraphCreate(), tracked(s.handleOrchestratorGraphCreate))
	mcpSrv.AddTool(s.toolOrchestratorGraphGet(), tracked(s.handleOrchestratorGraphGet))
	mcpSrv.AddTool(s.toolOrchestratorGraphPlan(), tracked(s.handleOrchestratorGraphPlan))
	mcpSrv.AddTool(s.toolOrchestratorGraphRun(), tracked(s.handleOrchestratorGraphRun))
	mcpSrv.AddTool(s.toolOrchestratorGraphCancel(), tracked(s.handleOrchestratorGraphCancel))
	mcpSrv.AddTool(s.toolOrchestratorVerdicts(), tracked(s.handleOrchestratorVerdicts))

	// Pipeline tools
	mcpSrv.AddTool(s.toolPipelineStart(), tracked(s.handlePipelineStart))
	mcpSrv.AddTool(s.toolPipelineStatus(), tracked(s.handlePipelineStatus))
	mcpSrv.AddTool(s.toolPipelineCancel(), tracked(s.handlePipelineCancel))
	mcpSrv.AddTool(s.toolPipelineList(), tracked(s.handlePipelineList))

	// Management tools (always available)
	mcpSrv.AddTool(s.toolDeleteSession(), tracked(s.handleDeleteSession))
	mcpSrv.AddTool(s.toolRestartSession(), tracked(s.handleRestartSession))
	mcpSrv.AddTool(s.toolGetStats(), tracked(s.handleGetStats))
	mcpSrv.AddTool(s.toolWorkerProfileStatus(), tracked(s.handleWorkerProfileStatus))
	mcpSrv.AddTool(s.toolGetConfig(), tracked(s.handleGetConfig))

	// v6.0.4 (BL210-remaining) — detection filters, backends, session state,
	// federation sessions, device registry, file browser.
	mcpSrv.AddTool(s.toolFilterList(), tracked(s.handleFilterList))
	mcpSrv.AddTool(s.toolFilterAdd(), tracked(s.handleFilterAdd))
	mcpSrv.AddTool(s.toolFilterDelete(), tracked(s.handleFilterDelete))
	mcpSrv.AddTool(s.toolFilterToggle(), tracked(s.handleFilterToggle))
	mcpSrv.AddTool(s.toolBackendsList(), tracked(s.handleBackendsList))
	mcpSrv.AddTool(s.toolBackendsActive(), tracked(s.handleBackendsActive))
	mcpSrv.AddTool(s.toolSessionSetState(), tracked(s.handleSessionSetState))
	mcpSrv.AddTool(s.toolFederationSessions(), tracked(s.handleFederationSessions))
	mcpSrv.AddTool(s.toolDeviceRegister(), tracked(s.handleDeviceRegister))
	mcpSrv.AddTool(s.toolDeviceList(), tracked(s.handleDeviceList))
	mcpSrv.AddTool(s.toolDeviceDelete(), tracked(s.handleDeviceDelete))
	mcpSrv.AddTool(s.toolFilesList(), tracked(s.handleFilesList))
	// BL333 — federated file service tools.
	mcpSrv.AddTool(s.toolFilesUpload(), tracked(s.handleFilesUpload))
	mcpSrv.AddTool(s.toolFilesDelete(), tracked(s.handleFilesDelete))
	mcpSrv.AddTool(s.toolFilesMeta(), tracked(s.handleFilesMeta))
	// v6.0.8 (BL219) — tooling artifact lifecycle.
	mcpSrv.AddTool(s.toolToolingStatus(), tracked(s.handleToolingStatus))
	mcpSrv.AddTool(s.toolToolingGitignore(), tracked(s.handleToolingGitignore))
	mcpSrv.AddTool(s.toolToolingCleanup(), tracked(s.handleToolingCleanup))
	// #54 — smoke-run cross-instance forwarding.
	mcpSrv.AddTool(s.toolSmokeForwardConfigGet(), tracked(s.handleSmokeForwardConfigGetMCP))
	mcpSrv.AddTool(s.toolSmokeForwardConfigSet(), tracked(s.handleSmokeForwardConfigSetMCP))
	// #57/#58 — dashboard card layout CRUD.
	mcpSrv.AddTool(s.toolDashboardConfigGet(), tracked(s.handleDashboardConfigGetMCP))
	mcpSrv.AddTool(s.toolDashboardCardsList(), tracked(s.handleDashboardCardsListMCP))
	mcpSrv.AddTool(s.toolDashboardCardUpdate(), tracked(s.handleDashboardCardUpdateMCP))
	mcpSrv.AddTool(s.toolDashboardCardAdd(), tracked(s.handleDashboardCardAddMCP))
	mcpSrv.AddTool(s.toolDashboardCardDelete(), tracked(s.handleDashboardCardDeleteMCP))
	// Operator console one-glance summary (same data as GET /api/dashboard/console).
	mcpSrv.AddTool(s.toolDashboardConsoleGet(), tracked(s.handleDashboardConsoleGetMCP))
	mcpSrv.AddTool(s.toolDashboardArcGet(), tracked(s.handleDashboardArcGetMCP))
	// Dashboard data: work map, lane pulse and the six series (same bodies as REST).
	mcpSrv.AddTool(s.toolDashboardWorkMapGet(), tracked(s.handleDashboardWorkMapGetMCP))
	mcpSrv.AddTool(s.toolDashboardLanePulseGet(), tracked(s.handleDashboardLanePulseGetMCP))
	mcpSrv.AddTool(s.toolDashboardSeriesGet(), tracked(s.handleDashboardSeriesGetMCP))
	// BL349 — self-session discovery.
	mcpSrv.AddTool(s.toolGetMySessionID(), tracked(s.handleGetMySessionID))
	// BL463 — self-scope + isolation surface (superset of BL349).
	mcpSrv.AddTool(s.toolGetMyScope(), tracked(s.handleGetMyScope))
	// BL350 — orphaned sessions listing.
	mcpSrv.AddTool(s.toolListOrphanedSessions(), tracked(s.handleListOrphanedSessions))

	s.srv = mcpSrv

	// BL312 S1 — multi-server registry tools.
	// RegisterServerTools adds the 6 server_* tools after s.srv is set.
	s.RegisterServerTools()

	// BL316 S2 — federation peer and group tools.
	s.RegisterFederationTools()

	// Fingerprint match records — operator decision over /api/federation/fingerprint-matches.
	s.RegisterFederationFingerprintTools()

	// BL241 P1 — Matrix backend status + test.
	mcpSrv.AddTool(s.toolMatrixStatus(), tracked(s.handleMatrixStatus))
	mcpSrv.AddTool(s.toolMatrixTest(), tracked(s.handleMatrixTest))

	// Git hosts — readiness list + per-host test connection.
	mcpSrv.AddTool(s.toolGitHostsStatus(), tracked(s.handleGitHostsStatus))
	mcpSrv.AddTool(s.toolGitHostsTest(), tracked(s.handleGitHostsTest))
	mcpSrv.AddTool(s.toolGitHostsStats(), tracked(s.handleGitHostsStats))

	return s
}

// SetWebPort sets the web server port for internal API calls.
func (s *Server) SetWebPort(port int) { s.webPort = port }

// SetToken sets the bearer token for internal API calls.
func (s *Server) SetToken(token string) { s.token = token }

// webDo executes an HTTP request against the local daemon API, automatically
// adding the Bearer token when one is configured.
func (s *Server) webDo(req *http.Request) (*http.Response, error) {
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	return s.loopbackDo(httpProxy, req) // loopback client that accepts the daemon's self-signed cert
}

// SetFedPeerStore wires the federation peer registry for MCP SSE auth (BL317).
func (s *Server) SetFedPeerStore(store FedPeerStore) { s.fedPeerStore = store }

// Invoke calls a registered MCP tool by name with the given arguments
// and returns the concatenated text content (the most common payload
// shape) plus any error. Used by docs_apply execute mode (BL274 Sprint 3)
// to replay a curated exec_steps sequence in-process.
func (s *Server) Invoke(ctx context.Context, name string, args map[string]interface{}) (string, error) {
	if s.srv == nil {
		return "", fmt.Errorf("mcp server not initialized")
	}
	tool := s.srv.GetTool(name)
	if tool == nil {
		return "", fmt.Errorf("mcp tool not found: %s", name)
	}
	req := mcpsdk.CallToolRequest{Params: mcpsdk.CallToolParams{Name: name, Arguments: args}}
	res, err := tool.Handler(ctx, req)
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", nil
	}
	var out strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(mcpsdk.TextContent); ok {
			if out.Len() > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(tc.Text)
		}
	}
	if res.IsError {
		return out.String(), fmt.Errorf("tool %s returned error", name)
	}
	return out.String(), nil
}

// ToolDescriptor is a compact description of an MCP tool for the REST surface.
type ToolDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolCallResult is the result of a delegated MCP tool call.
type ToolCallResult struct {
	Content []map[string]any `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

// ListTools returns all registered MCP tools as ToolDescriptors.
func (s *Server) ListTools() ([]ToolDescriptor, error) {
	if s.srv == nil {
		return nil, fmt.Errorf("mcp server not initialized")
	}
	all := s.srv.ListTools()
	out := make([]ToolDescriptor, 0, len(all))
	for _, st := range all {
		schema, err := json.Marshal(st.Tool.InputSchema)
		if st.Tool.RawInputSchema != nil {
			schema = st.Tool.RawInputSchema
			err = nil
		}
		if err != nil {
			schema = []byte(`{"type":"object","properties":{}}`)
		}
		out = append(out, ToolDescriptor{
			Name:        st.Tool.Name,
			Description: st.Tool.Description,
			InputSchema: schema,
		})
	}
	return out, nil
}

// CallTool invokes a registered MCP tool by name with the given arguments.
func (s *Server) CallTool(ctx context.Context, name string, args map[string]any) (*ToolCallResult, error) {
	if s.srv == nil {
		return nil, fmt.Errorf("mcp server not initialized")
	}
	st := s.srv.GetTool(name)
	if st == nil {
		return nil, fmt.Errorf("tool not found: %s", name)
	}
	req := mcpsdk.CallToolRequest{Params: mcpsdk.CallToolParams{Name: name, Arguments: args}}
	res, err := st.Handler(ctx, req)
	if err != nil {
		return nil, err
	}
	var content []map[string]any
	if res != nil {
		for _, c := range res.Content {
			data, merr := json.Marshal(c)
			if merr != nil {
				continue
			}
			var m map[string]any
			if merr = json.Unmarshal(data, &m); merr == nil {
				content = append(content, m)
			}
		}
	}
	isError := res != nil && res.IsError
	return &ToolCallResult{Content: content, IsError: isError}, nil
}

// MCPToolsJSON returns all registered tools serialised as a JSON array.
// Satisfies server.mcpBridgeAPI so the HTTP server can expose /api/mcp/tools.
func (s *Server) MCPToolsJSON() ([]byte, error) {
	tools, err := s.ListTools()
	if err != nil {
		return nil, err
	}
	return json.Marshal(tools)
}

// MCPCallJSON invokes a named tool and returns the result as a JSON object.
// Satisfies server.mcpBridgeAPI so the HTTP server can expose /api/mcp/call.
func (s *Server) MCPCallJSON(ctx context.Context, name string, args map[string]any) ([]byte, error) {
	res, err := s.CallTool(ctx, name, args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// SetPipelineAPI wires the pipeline executor for MCP tools.
func (s *Server) SetPipelineAPI(api PipelineMCP) { s.pipelineAPI = api }

// SetMemoryAPI wires the memory system into the MCP server and registers memory tools.
func (s *Server) SetMemoryAPI(api MemoryMCP) {
	s.memoryAPI = api
	tracked := func(fn func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			result, err := fn(ctx, req)
			if s.chanStats != nil {
				reqSize := len(fmt.Sprintf("%v", req.Params.Arguments))
				respSize := 0
				if result != nil {
					for _, c := range result.Content {
						if tc, ok := c.(mcpsdk.TextContent); ok {
							respSize += len(tc.Text)
						}
					}
				}
				s.chanStats.RecordRecv(reqSize)
				s.chanStats.RecordSent(respSize)
				if err != nil {
					s.chanStats.RecordError()
				}
			}
			return result, err
		}
	}
	// v5.26.71 — these are now registered in mcp.New() so the stdio
	// subcommand surfaces them in tools/list. Re-registering here is
	// a no-op (mcp-go's AddTool overwrites; same handlers either way).
	// Kept as a guarded re-wire so future adapter swaps (e.g. an
	// HTTP-backed memoryMCP for stdio subprocesses) take effect on
	// SetMemoryAPI without losing the always-on surface.
	s.srv.AddTool(s.toolMemoryRemember(), tracked(s.handleMemoryRemember))
	s.srv.AddTool(s.toolMemoryRecall(), tracked(s.handleMemoryRecall))
	s.srv.AddTool(s.toolMemoryList(), tracked(s.handleMemoryList))
	s.srv.AddTool(s.toolMemoryForget(), tracked(s.handleMemoryForget))
	s.srv.AddTool(s.toolMemoryStats(), tracked(s.handleMemoryStats))
	s.srv.AddTool(s.toolCopyResponse(), tracked(s.handleCopyResponse))
	s.srv.AddTool(s.toolGetPrompt(), tracked(s.handleGetPrompt))
	s.srv.AddTool(s.toolMemoryReindex(), tracked(s.handleMemoryReindex))
	s.srv.AddTool(s.toolResearchSessions(), tracked(s.handleResearchSessions))
	s.srv.AddTool(s.toolMemoryExport(), tracked(s.handleMemoryExport))
}

// SetKGAPI wires the knowledge graph into the MCP server and registers KG tools.
func (s *Server) SetKGAPI(api KGMCP) {
	s.kgAPI = api
	tracked := func(fn func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			result, err := fn(ctx, req)
			if s.chanStats != nil {
				reqSize := len(fmt.Sprintf("%v", req.Params.Arguments))
				respSize := 0
				if result != nil {
					for _, c := range result.Content {
						if tc, ok := c.(mcpsdk.TextContent); ok {
							respSize += len(tc.Text)
						}
					}
				}
				s.chanStats.RecordRecv(reqSize)
				s.chanStats.RecordSent(respSize)
				if err != nil {
					s.chanStats.RecordError()
				}
			}
			return result, err
		}
	}
	s.srv.AddTool(s.toolKGQuery(), tracked(s.handleKGQuery))
	s.srv.AddTool(s.toolKGAdd(), tracked(s.handleKGAdd))
	s.srv.AddTool(s.toolKGInvalidate(), tracked(s.handleKGInvalidate))
	s.srv.AddTool(s.toolKGTimeline(), tracked(s.handleKGTimeline))
	s.srv.AddTool(s.toolKGStats(), tracked(s.handleKGStats))
}

// SetOllamaHost enables the ollama_stats MCP tool.
func (s *Server) SetOllamaHost(host string) {
	s.ollamaHost = host
	if host != "" {
		s.srv.AddTool(s.toolOllamaStats(), func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			return s.handleOllamaStats(ctx, req)
		})
	}
}

// SetWebSearchConfig enables the web_search_stats MCP tool (BL372).
func (s *Server) SetWebSearchConfig(enabled bool, url, engine string) {
	s.webSearchEnabled = enabled
	s.webSearchURL = url
	s.webSearchEngine = engine
	s.srv.AddTool(s.toolWebSearchStats(), func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return s.handleWebSearchStats(ctx, req)
	})
}

func (s *Server) toolWebSearchStats() mcpsdk.Tool {
	return mcpsdk.NewTool("web_search_stats",
		mcpsdk.WithDescription("Get web search MCP injection status and statistics for this daemon."),
		mcpsdk.WithReadOnlyHintAnnotation(true),
	)
}

func (s *Server) handleWebSearchStats(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	data, _ := json.MarshalIndent(map[string]interface{}{
		"enabled": s.webSearchEnabled,
		"url":     s.webSearchURL,
		"engine":  s.webSearchEngine,
	}, "", "  ")
	return mcpsdk.NewToolResultText(string(data)), nil
}

// ToolDocAnnotations mirrors the relevant fields of mcpsdk.ToolAnnotation for
// JSON serialisation in GET /api/mcp/docs. Only the hint fields used by tests
// and clients are included; Title / IdempotentHint / OpenWorldHint are omitted.
type ToolDocAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
}

// ToolDoc describes a single MCP tool for documentation.
type ToolDoc struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Parameters  []ParamDoc         `json:"parameters,omitempty"`
	Annotations ToolDocAnnotations `json:"annotations"`
}

// ParamDoc describes a tool parameter.
type ParamDoc struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
}

// SetChannelStats sets the stats counters for MCP request/response tracking.
func (s *Server) SetChannelStats(cs *stats.ChannelCounters) {
	s.chanStats = cs
}

// RegisterPrompts registers all 10 BL302 S4 prompts. It creates an MCPPromptServer
// using the daemon's stats counters and calls RegisterPrompts on it. The prompt
// server is stored so PromptsListJSON / PromptsGetJSON are available.
// sc may be nil (stats recording is skipped).
func (s *Server) RegisterPrompts(sc *stats.MCPStatsCounters) {
	ps := NewMCPPromptServer(s, s.srv, sc)
	ps.RegisterPrompts()
	s.promptServer = ps
}

// PromptsListJSON returns all registered prompts as JSON for GET /api/mcp/prompts.
func (s *Server) PromptsListJSON() []byte {
	return PromptsListJSON()
}

// PromptsGetJSON renders a prompt by name with the given arguments.
func (s *Server) PromptsGetJSON(ctx context.Context, name string, args map[string]string) ([]byte, error) {
	if s.promptServer == nil {
		return nil, fmt.Errorf("prompts not registered")
	}
	return s.promptServer.PromptsGetJSON(ctx, name, args)
}

// SamplingDispatcher returns the daemon's SamplingDispatcher.
// It is initialised lazily on first call (using the server's MCPServer and nil stats).
// Callers in main.go should call this after the server is fully set up.
func (s *Server) SamplingDispatcher() *SamplingDispatcher {
	if s.samplingDisp == nil {
		s.samplingDisp = NewSamplingDispatcher(s.srv, nil)
	}
	return s.samplingDisp
}

// ElicitationDispatcher returns the daemon's ElicitationDispatcher.
// It is initialised lazily on first call.
func (s *Server) ElicitationDispatcher() *ElicitationDispatcher {
	if s.elicitationDisp == nil {
		s.elicitationDisp = NewElicitationDispatcher(s.srv, nil)
	}
	return s.elicitationDisp
}

// ToolDocs returns structured documentation for all registered MCP tools.
func (s *Server) ToolDocs() []ToolDoc {
	type toolDef struct {
		fn   func() mcpsdk.Tool
		name string
	}
	defs := []toolDef{
		{s.toolListSessions, "list_sessions"},
		{s.toolStartSession, "start_session"},
		{s.toolSessionChildren, "session_children"},
		{s.toolReplyToParent, "reply_to_parent"},
		{s.toolSessionOutput, "session_output"},
		{s.toolSessionTimeline, "session_timeline"},
		{s.toolTelemetryGet, "telemetry_get"},
		{s.toolTelemetryList, "telemetry_list"},
		{s.toolSendInput, "send_input"},
		{s.toolVisionDescribe, "vision_describe"},
		{s.toolKillSession, "kill_session"},
		{s.toolRenameSession, "rename_session"},
		{s.toolSetSessionPriority, "set_session_priority"},
		{s.toolStopAllSessions, "stop_all_sessions"},
		{s.toolSessionReconcile, "session_reconcile"},
		{s.toolSessionImport, "session_import"},
		{s.toolSessionSummarize, "session_summarize"},
		{s.toolAgentAudit, "agent_audit"},
		{s.toolSelfConfigAudit, "self_config_audit"},
		{s.toolGetAlerts, "get_alerts"},
		{s.toolCreateAlert, "create_alert"},
		{s.toolMarkAlertRead, "mark_alert_read"},
		{s.toolRestartDaemon, "restart_daemon"},
		{s.toolAcmeStatus, "acme_status"},
		{s.toolAcmeRenew, "acme_renew"},
		{s.toolAcmeIssuerLog, "acme_issuer_log"},
		{s.toolGetVersion, "get_version"},
		{s.toolListSavedCommands, "list_saved_commands"},
		{s.toolSendSavedCommand, "send_saved_command"},
		{s.toolScheduleAdd, "schedule_add"},
		{s.toolScheduleList, "schedule_list"},
		{s.toolScheduleCancel, "schedule_cancel"},
		{s.toolExitHookList, "exit_hook_list"},
		{s.toolExitHookAdd, "exit_hook_add"},
		{s.toolExitHookDelete, "exit_hook_delete"},
		{s.toolExitHookEnable, "exit_hook_enable"},
		{s.toolExitHookDisable, "exit_hook_disable"},
		{s.toolMemoryImport, "memory_import"},
		{s.toolMemoryLearnings, "memory_learnings"},
		{s.toolMemoryRemember, "memory_remember"},
		{s.toolMemoryRecall, "memory_recall"},
		{s.toolMemoryList, "memory_list"},
		{s.toolMemoryForget, "memory_forget"},
		{s.toolMemoryStats, "memory_stats"},
		{s.toolMemoryPin, "memory_pin"},
		{s.toolMemorySweep, "memory_sweep_stale"},
		{s.toolMemorySpellCheck, "memory_spellcheck"},
		{s.toolMemoryExtractFacts, "memory_extract_facts"},
		{s.toolMemorySchemaVersion, "memory_schema_version"},
		{s.toolConfigSet, "config_set"},
		{s.toolProfileList, "profile_list"},
		{s.toolProfileGet, "profile_get"},
		{s.toolProfileCreate, "profile_create"},
		{s.toolProfileUpdate, "profile_update"},
		{s.toolProfileDelete, "profile_delete"},
		{s.toolProfileSmoke, "profile_smoke"},
		{s.toolAgentSpawn, "agent_spawn"},
		{s.toolAgentList, "agent_list"},
		{s.toolAgentGet, "agent_get"},
		{s.toolAgentLogs, "agent_logs"},
		{s.toolAgentTerminate, "agent_terminate"},
		{s.toolSessionBindAgent, "session_bind_agent"},
		{s.toolPipelineStart, "pipeline_start"},
		{s.toolPipelineStatus, "pipeline_status"},
		{s.toolPipelineCancel, "pipeline_cancel"},
		{s.toolPipelineList, "pipeline_list"},
		// BL303 S2 — guardrail library + profiles
		{s.toolGuardrailLibraryList, "guardrail_library_list"},
		{s.toolGuardrailProfileList, "guardrail_profile_list"},
		{s.toolGuardrailProfileCreate, "guardrail_profile_create"},
		{s.toolGuardrailProfileGet, "guardrail_profile_get"},
		{s.toolGuardrailProfileUpdate, "guardrail_profile_update"},
		{s.toolGuardrailProfileDelete, "guardrail_profile_delete"},
		{s.toolPerAutomatonGuardrailsSet, "per_automaton_guardrails_set"},
		{s.toolSessionGuardrailRun, "session_guardrail_run"},
		{s.toolSessionGuardrailApprove, "session_guardrail_approve"},
		// BL410 Phase 1 — retry profiles + per-Automaton retry policy.
		{s.toolRetryProfileList, "retry_profile_list"},
		{s.toolRetryProfileCreate, "retry_profile_create"},
		{s.toolRetryProfileGet, "retry_profile_get"},
		{s.toolRetryProfileUpdate, "retry_profile_update"},
		{s.toolRetryProfileDelete, "retry_profile_delete"},
		{s.toolPerAutomatonRetryPolicySet, "per_automaton_retry_policy_set"},
		// Automation orchestration
		{s.toolAutomationList, "automation_list"},
		{s.toolAutomationGet, "automation_get"},
		{s.toolAutomationMergedMembers, "automation_merged_members"},
		{s.toolAutomationCreate, "automation_create"},
		{s.toolAutomationUpdate, "automation_update"},
		{s.toolAutomationDelete, "automation_delete"},
		{s.toolAutomationActivate, "automation_activate"},
		{s.toolAutomationReturnToDraft, "automation_return_to_draft"},
		{s.toolAutomationImportGraph, "automation_import_graph"},
		{s.toolDeliveryStatus, "delivery_status"},
		{s.toolDeliveryCheck, "delivery_check"},
		{s.toolDeliveryAck, "delivery_ack"},
		{s.toolDeliveryAccept, "delivery_accept"},
		{s.toolDeliveryDrop, "delivery_drop"},
		{s.toolDeliveryTestMessage, "delivery_test_message"},
		{s.toolAutomationPause, "automation_pause"},
		{s.toolAutomationResume, "automation_resume"},
		{s.toolAutomationCancel, "automation_cancel"},
		{s.toolAutomationSkipMember, "automation_skip_member"},
		{s.toolAutomationRenameStage, "automation_rename_stage"},
		{s.toolAutomationInsertMember, "automation_insert_member"},
		{s.toolAutomationRemoveMember, "automation_remove_member"},
		{s.toolAutomationReorderEdges, "automation_reorder_edges"},
		{s.toolAutomationApproveInsert, "automation_approve_insert"},
		{s.toolAutomationSetLLM, "automation_set_llm"},
		{s.toolAutomationSetVerificationLLM, "automation_set_verification_llm"},
		{s.toolAutomationSetBudget, "automation_set_budget"},
		{s.toolAutomationSetEffortCeiling, "automation_set_effort_ceiling"},
		{s.toolAutomationSetDecisionAssistant, "automation_set_decision_assistant"},
		{s.toolAutomationSetMaxParallel, "automation_set_max_parallel"},
		{s.toolAutomationSetStageGate, "automation_set_stage_gate"},
		// BL349 — self-session discovery
		{s.toolGetMySessionID, "get_my_session_id"},
		{s.toolGetMyScope, "get_my_scope"},
		// BL350 — orphan lineage listing
		{s.toolListOrphanedSessions, "list_orphaned_sessions"},
	}
	for _, def := range requestToolDefs() {
		defs = append(defs, toolDef{def, def().Name})
	}

	if s.acceptanceTools { // listed only while they are registered
		defs = append(defs,
			toolDef{s.toolAcceptanceView, "acceptance_view"},
			toolDef{s.toolAcceptanceEdit, "acceptance_edit"},
			toolDef{s.toolAcceptanceConfirm, "acceptance_confirm"},
			toolDef{s.toolAcceptanceAccept, "acceptance_accept"},
			toolDef{s.toolAcceptanceReport, "acceptance_report"},
			toolDef{s.toolAcceptanceCatalog, "acceptance_catalog"},
		)
	}

	var docs []ToolDoc
	for _, d := range defs {
		tool := d.fn()
		doc := ToolDoc{
			Name:        tool.Name,
			Description: tool.Description,
			Annotations: ToolDocAnnotations{
				ReadOnlyHint:    tool.Annotations.ReadOnlyHint,
				DestructiveHint: tool.Annotations.DestructiveHint,
			},
		}
		if tool.InputSchema.Properties != nil {
			required := make(map[string]bool)
			for _, r := range tool.InputSchema.Required {
				required[r] = true
			}
			for name, prop := range tool.InputSchema.Properties {
				p := ParamDoc{
					Name:     name,
					Required: required[name],
				}
				if m, ok := prop.(map[string]interface{}); ok {
					if t, ok := m["type"].(string); ok {
						p.Type = t
					}
					if d, ok := m["description"].(string); ok {
						p.Description = d
					}
				}
				doc.Parameters = append(doc.Parameters, p)
			}
		}
		docs = append(docs, doc)
	}
	return docs
}

// ServeStdio runs the MCP server over stdin/stdout (for local clients like Cursor).
// Blocks until ctx is cancelled or stdin closes.
//
// v5.26.71 — passing nil readers/writers panicked in mark3labs/mcp-go's
// bufio.NewReader path. Pass os.Stdin/os.Stdout explicitly so the
// stdio entrypoint handles its first message instead of segfaulting
// on EOF. Caught by scripts/release-smoke-stdio-mcp.sh.
//
// GuardStdioListen adds the close-reason evidence the investigated MCP
// drop incident lacked: it recovers panics escaping the synchronous
// dispatch path (tool panics inside queued handlers are covered by the
// panic-recovery middleware) and logs why the listener stopped.
func (s *Server) ServeStdio(ctx context.Context) error {
	return GuardStdioListen(server.NewStdioServer(s.srv), ctx, "daemon", os.Stdin, os.Stdout)
}

// sseBaseURL returns the base URL the SSE server advertises to clients in
// its "endpoint" event (the URL clients POST messages to). When
// mcp.public_url is set it wins, with any trailing slash trimmed, so a
// server bound to localhost behind a TLS-terminating reverse proxy
// (Tailscale serve, Caddy, nginx) tells remote clients the proxy's
// address instead of its own bind address. When it is empty the URL is
// built from the first mcp.sse_host entry, the SSE port, and the TLS
// setting, which is the historical behavior (unchanged).
func sseBaseURL(cfg *config.MCPConfig) string {
	// An invalid configured value (for example from a hand-edited YAML file)
	// is treated as empty; ServeSSE prints the warning.
	if pub, err := config.NormalizePublicURL(cfg.PublicURL); err == nil && pub != "" {
		return pub
	}
	host := strings.TrimSpace(strings.Split(cfg.SSEHost, ",")[0])
	scheme := "http"
	if cfg.TLSEnabled {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, cfg.SSEPort)
}

// ServeSSE starts an HTTP/SSE MCP server for remote AI clients.
// The SSEHost field supports comma-separated addresses for multi-interface binding.
// Blocks until ctx is cancelled.
func (s *Server) ServeSSE(ctx context.Context) error {
	hosts := strings.Split(s.cfg.SSEHost, ",")
	if len(hosts) == 0 {
		hosts = []string{"127.0.0.1"}
	}

	baseURL := sseBaseURL(s.cfg)
	if strings.TrimSpace(s.cfg.PublicURL) != "" {
		if _, err := config.NormalizePublicURL(s.cfg.PublicURL); err != nil {
			fmt.Printf("datawatch MCP SSE server: ignoring mcp.public_url (%v); advertising %s\n", err, baseURL)
		} else {
			fmt.Printf("datawatch MCP SSE server advertising public URL %s to clients\n", baseURL)
		}
	}

	sseSrv := server.NewSSEServer(
		s.srv,
		server.WithBaseURL(baseURL),
		// CRASH-SAFETY / RELIABILITY — mcp-go v0.46.0 keeps the SSE
		// session stream silent unless keepalive is opted in (default
		// keepAlive=false). A silent long-lived stream is exactly what
		// proxies/clients kill on their own idle read timeouts — one of
		// the two traced mid-session drop modes (findings doc in the
		// header comment of this function). Periodic pings keep the
		// stream visibly alive on both ends.
		server.WithKeepAliveInterval(10*time.Second),
	)

	// BL317 — replace static bearerAuthMiddleware with combined admin+federation auth.
	// Admin token passes through unrestricted; federation peer tokens are accepted
	// and tagged in context so per-tool fedCap checks can enforce CBAC.
	handler := s.mcpFedAuthMiddleware(sseSrv)

	// Observe the long-lived stream: open/close with duration, bytes,
	// write/flush errors and close reason (see transport_debug.go).
	mux := http.NewServeMux()
	mux.Handle("/", ObserveSSEHandler(handler))

	httpSrv := &http.Server{
		Handler: mux,
		// NOTE (findings doc for the investigated MCP drop incident):
		// ReadTimeout applies while reading requests — the handler run is
		// exempt. IdleTimeout applies between keep-alive requests. There is
		// deliberately NO WriteTimeout: setting one would time out in-flight
		// SSE event delivery on a slow client and could cut long-lived
		// streams mid-write. SSE-specific long-lived streams are unaffected
		// by ReadTimeout/IdleTimeout while their handler is still running.
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second,
	}
	LogSSEServerTimeouts(httpSrv)

	var tlsCfg *tls.Config
	if s.cfg.TLSEnabled {
		var err error
		tlsCfg, err = tlsutil.Build(tlsutil.Config{
			Enabled:      true,
			CertFile:     s.cfg.TLSCert,
			KeyFile:      s.cfg.TLSKey,
			AutoGenerate: s.cfg.TLSAutoGenerate,
			DataDir:      s.dataDir,
			Name:         "mcp",
		})
		if err != nil {
			return fmt.Errorf("MCP TLS setup: %w", err)
		}
		httpSrv.TLSConfig = tlsCfg
	}

	// BL444 — retry failed TCP binds with exponential backoff instead of
	// failing daemon startup on the first bind error.
	addrs := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}
		addrs = append(addrs, fmt.Sprintf("%s:%d", host, s.cfg.SSEPort))
	}
	timeout := s.cfg.SSEBindTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	listeners, err := s.listenWithRetry(ctx, addrs, timeout, nil)
	if err != nil {
		return err
	}

	errCh := make(chan error, len(listeners))
	for i, listener := range listeners {
		addr := addrs[i]
		if tlsCfg != nil {
			go func(l net.Listener) { errCh <- httpSrv.ServeTLS(l, "", "") }(listener)
			fmt.Printf("datawatch MCP SSE server listening on https://%s (TLS 1.3+)\n", addr)
		} else {
			go func(l net.Listener) { errCh <- httpSrv.Serve(l) }(listener)
			fmt.Printf("datawatch MCP SSE server listening on http://%s\n", addr)
		}
	}

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

// ---- tool definitions -------------------------------------------------------

func (s *Server) toolListSessions() mcpsdk.Tool {
	return mcpsdk.NewTool("list_sessions",
		mcpsdk.WithDescription("List all AI coding sessions on this host, including their state and task description."),
		mcpsdk.WithBoolean("orphaned",
			mcpsdk.Description("BL350 — when true, return only sessions whose parent_id points to a session that no longer exists (orphaned by parent death or eviction)."),
		),
		mcpsdk.WithString("name",
			mcpsdk.Description("BL361 — glob pattern to filter sessions by name (e.g. worker-*, agent-?). Empty = all."),
		),
		mcpsdk.WithString("state",
			mcpsdk.Description("BL361 — filter by exact state: running, waiting_input, rate_limited, complete, failed, killed. Empty = all."),
		),
		mcpsdk.WithString("backend",
			mcpsdk.Description("BL361 — filter by backend family name (e.g. opencode, claudecode). Empty = all. This is the session's own backend, not an axis shortcut: filter the backend placement axis with tag=backend:<value> (the same name cannot be both — one parameter cannot be the backend-family filter and the backend axis; the task's 'backend' shortcut item is settled against the no-regression rule, see the tag-listing plan §12)."),
		),
		mcpsdk.WithString("project",
			mcpsdk.Description("Axis shortcut — expanded to the project:<value> tag filter (a session's own, system, and inherited tags all count). Empty = all."),
		),
		mcpsdk.WithString("automaton",
			mcpsdk.Description("Axis shortcut — expanded to the automaton:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("automation",
			mcpsdk.Description("Axis shortcut — expanded to the automation:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("stage",
			mcpsdk.Description("Axis shortcut — expanded to the stage:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("kind",
			mcpsdk.Description("Axis shortcut — expanded to the kind:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("role",
			mcpsdk.Description("Axis shortcut — expanded to the role:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("lane",
			mcpsdk.Description("Axis shortcut — expanded to the lane:<value> tag filter. Empty = all."),
		),
		mcpsdk.WithString("compute",
			mcpsdk.Description("Axis shortcut — expanded to the compute:<value> tag filter (the compute node the work was placed on). Empty = all."),
		),
		mcpsdk.WithString("alive",
			mcpsdk.Description("BL361 — filter by claude_alive field: true, false, or any (default). Empty = any."),
		),
		mcpsdk.WithString("format",
			mcpsdk.Description("BL361 — output format: text (default) or json. json returns a structured JSON array."),
		),
		mcpsdk.WithString("view",
			mcpsdk.Description("full (default) or summary. summary returns the compact REST list: long text fields cut to a configured length (named in each record's truncated_fields) and only the newest terminal sessions kept. Always JSON."),
		),
		mcpsdk.WithString("states",
			mcpsdk.Description("Comma list of states to include (e.g. running,waiting_input); 'active' means every non-terminal state. Always JSON."),
		),
		mcpsdk.WithString("since",
			mcpsdk.Description("Only sessions updated after this time (RFC3339 or unix seconds). Always JSON."),
		),
		mcpsdk.WithArray("tags",
			mcpsdk.WithStringItems(),
			mcpsdk.Description("Filter to sessions that carry at least one of these tags (tag_match=all: every tag). A session's own tags, its system tags, and the tags it inherits from the Automaton that spawned it all count. The axis shortcut params (project, automaton, automation, stage, kind, role, lane, compute) expand to axis:value tags and combine with this list under tag_match."),
		),
		mcpsdk.WithString("tag_match",
			mcpsdk.Description("any (default): the session needs at least one of tags (or an expanded shortcut); all: every tag."),
		),
		mcpsdk.WithString("group_by",
			mcpsdk.Description("Group the list by axis: tag, state, node, project or automaton. Returns the grouped response: one group per key with its count, per-state mix and its sessions, plus per-state totals. On automaton each Automaton also carries its story blocks and progress (done/total). Always JSON; tag_prefix narrows the tag axis."),
		),
		mcpsdk.WithString("tag_prefix",
			mcpsdk.Description("With group_by=tag: only tags with this prefix (e.g. automation:) form groups; the rest collect in the ungrouped group. Ignored without group_by=tag."),
		),
	)
}

// sessionTagShortcuts expands the axis shortcut params (project, automaton,
// automation, stage, kind, role, lane, compute) into axis:value tag filters;
// an empty or blank value is ignored. The backend param is handled by the
// session filter itself: it matches the backend family OR the backend:<value>
// placement tag, so it needs no expansion here.
func sessionTagShortcuts(req mcpsdk.CallToolRequest) []string {
	var out []string
	for _, axis := range []string{"project", "automaton", "automation", "stage", "kind", "role", "lane", "compute"} {
		if v := strings.TrimSpace(req.GetString(axis, "")); v != "" {
			out = append(out, axis+":"+v)
		}
	}
	return out
}

// toolSessionTagList declares the session_tag_list tool: the tags in use
// across live and archived sessions, each split into its axis and value and
// counted over the sessions that carry it.
func (s *Server) toolSessionTagList() mcpsdk.Tool {
	return mcpsdk.NewTool("session_tag_list",
		mcpsdk.WithDescription("List the tags in use across live and archived sessions. Each entry has the tag, its axis and value from the axis:value form (axis is empty for a plain tag), and the number of sessions that carry it — a session counts once per tag even when it appears on several of the session's tag lists (own, system, and inherited tags all count). Entries are sorted by axis (tags without an axis last), then count (descending), then tag. Read-only."),
	)
}

// handleSessionTagList answers the session_tag_list tool call in-process from
// the session manager (no HTTP hop), so it works with or without the REST
// view. Read-only.
func (s *Server) handleSessionTagList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	entries := s.manager.TagInventory()
	if entries == nil {
		entries = []session.TagInventoryEntry{}
	}
	out, err := json.Marshal(map[string]any{"tags": entries})
	if err != nil {
		return toolErrorf("session_tag_list", "marshal: %v", err), nil
	}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{
			mcpsdk.TextContent{Type: "text", Text: string(out)},
		},
	}, nil
}

func (s *Server) toolStartSession() mcpsdk.Tool {
	return mcpsdk.NewTool("start_session",
		mcpsdk.WithDescription("Start a new AI coding session for a task. Returns the session ID. Called with a session's own credential, the model entry must allow the task use (the shell backend needs none), or the start is refused."),
		mcpsdk.WithString("task",
			mcpsdk.Required(),
			mcpsdk.Description("Task description to send to the AI"),
		),
		mcpsdk.WithString("project_dir",
			mcpsdk.Description("Absolute path to the project directory. Defaults to home directory."),
		),
		mcpsdk.WithString("llm",
			mcpsdk.Description("v7 LLM registry name (e.g. ollama). Overrides backend defaults; the LLM's Kind selects the session backend."),
		),
		mcpsdk.WithString("compute_node",
			mcpsdk.Description("v7 ComputeNode registry name. Requires llm; must appear in that LLM's compute_nodes list."),
		),
		mcpsdk.WithBoolean("chrome",
			mcpsdk.Description("When true, passes --chrome to claude-code at launch (Chrome DevTools Protocol integration). Omit or false to use the default (no flag passed)."),
		),
		mcpsdk.WithString("permission_mode",
			mcpsdk.Description("claude-code permission mode: default | plan | acceptEdits | auto | bypassPermissions | dontAsk. Omit to use config default."),
		),
		mcpsdk.WithString("model",
			mcpsdk.Description("Model for this claude-code session (alias like sonnet or full name). Omit to use the LLM row's model or the daemon default"),
		),
		mcpsdk.WithString("effort",
			mcpsdk.Description("Session effort: quick|normal|thorough (claude-code: --effort low|medium|high). Omit for the default"),
		),
		mcpsdk.WithString("name",
			mcpsdk.Description("Human-readable session name (used by send_input name resolution)"),
		),
		mcpsdk.WithString("caller_session_id",
			mcpsdk.Description("BL347 — FullID (hostname-hex) of the calling session to record as the parent. Pass your own $CLAUDE_SESSION_ID environment variable to establish lineage. Omit for root sessions."),
		),
		mcpsdk.WithBoolean("kill_children",
			mcpsdk.Description("When true, killing this session will also kill direct child sessions it has spawned. Default false."),
		),
		mcpsdk.WithBoolean("git",
			mcpsdk.Description("Opt-in git integration: when true, the session works in a git repo with init/snapshot/auto-commit of its changes. Default false (no git integration)."),
		),
		mcpsdk.WithBoolean("kill_children_recursive",
			mcpsdk.Description("BL351 — when true, killing this session kills ALL descendants recursively, regardless of their own kill_children settings. Supersedes kill_children when both are set."),
		),
		mcpsdk.WithString("launch_role",
			mcpsdk.Description("Optional placement role the session plays: a role from the role list. Start the operator's supervisor session with launch_role=supervisor; it then carries the supervisor role tag plus compute, backend, lane and project tags and no automaton tag. Omit for an unchanged plain session."),
		),
		mcpsdk.WithString("worker_profile_name",
			mcpsdk.Description("Optional worker profile name (built-in or user-defined) applied at launch for any session kind: its tool server list, tools, skills and starting context. An unknown name starts the full harness and records the reason on the session record. A launch_role=supervisor session with no name takes the lean supervisor kind default."),
		),
		sessionPriorityOption(),
		mcpsdk.WithArray("image_paths",
			mcpsdk.Description("BL368 — local file paths to images (jpeg/png/webp/gif). Each image is described by the vision service and the description is prepended to the task as '[image: ...]'. Requires vision.enabled=true in config."),
			mcpsdk.WithStringItems(),
		),
	)
}

func (s *Server) toolSessionChildren() mcpsdk.Tool {
	return mcpsdk.NewTool("session_children",
		mcpsdk.WithDescription("List the direct child sessions spawned by a parent session (BL347 lineage)."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (4-char hex, full hostname-hex, or human-readable name) of the parent session. (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
	)
}

func (s *Server) toolReplyToParent() mcpsdk.Tool {
	return mcpsdk.NewTool("reply_to_parent",
		mcpsdk.WithDescription("Send a message to the parent session that spawned this session (BL347). Equivalent to send_input targeting the parent, and refused on the same prompts. No-op when called from a root session."),
		mcpsdk.WithString("text",
			mcpsdk.Required(),
			mcpsdk.Description("Text to send to the parent session's input."),
		),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("FullID of the child session to resolve the parent from. Defaults to caller_session_id if omitted."),
		),
	)
}

func (s *Server) toolSessionOutput() mcpsdk.Tool {
	return mcpsdk.NewTool("session_output",
		mcpsdk.WithDescription("Get the last N lines of output from an AI coding session."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (short 4-char hex or full hostname-hex ID) (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
		mcpsdk.WithNumber("lines",
			mcpsdk.Description("Number of lines to return (default: 50)"),
		),
	)
}

func (s *Server) toolSessionTimeline() mcpsdk.Tool {
	return mcpsdk.NewTool("session_timeline",
		mcpsdk.WithDescription("Get the structured event timeline for a session (state changes, inputs, rate limits, etc.)."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
	)
}

func (s *Server) toolSessionSummarize() mcpsdk.Tool {
	return mcpsdk.NewTool("session_summarize",
		mcpsdk.WithDescription("Summarize the last N lines of session output using the configured LLM. Returns a short spoken-language summary suitable for voice notifications or alerts."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (short 4-char hex or full hostname-hex ID) (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
		mcpsdk.WithNumber("lines",
			mcpsdk.Description("Number of output lines to summarize (default: 200)"),
		),
	)
}

func (s *Server) toolSendInput() mcpsdk.Tool {
	return mcpsdk.NewTool("send_input",
		mcpsdk.WithDescription("Send text input to a session that is waiting for a response. Refused, with nothing typed, while the session shows an approval, permission, safety or other confirmation prompt (those wait for the operator) or while its screen cannot be read."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (4-char hex, full hostname-hex, or human-readable name set via rename_session) (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
		mcpsdk.WithString("text",
			mcpsdk.Required(),
			mcpsdk.Description("Text to send as input"),
		),
		mcpsdk.WithArray("image_paths",
			mcpsdk.Description("BL368 — local file paths to images. Each image is described and prepended to the text as '[image: ...]'. Requires vision.enabled=true."),
			mcpsdk.WithStringItems(),
		),
	)
}

func (s *Server) toolVisionDescribe() mcpsdk.Tool {
	return mcpsdk.NewTool("vision_describe",
		mcpsdk.WithDescription("Describe an image file using the configured vision model. Returns a natural-language description. Requires vision.enabled=true in config."),
		mcpsdk.WithString("image_path",
			mcpsdk.Required(),
			mcpsdk.Description("Absolute local path to the image file (jpeg/png/webp/gif)."),
		),
		mcpsdk.WithString("prompt",
			mcpsdk.Description("Override the default description prompt. Leave empty for the built-in default ('Describe this image concisely.')."),
		),
	)
}

func (s *Server) toolKillSession() mcpsdk.Tool {
	return mcpsdk.NewTool("kill_session",
		mcpsdk.WithDescription("Terminate an AI coding session."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID to kill (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
	)
}

func (s *Server) toolRenameSession() mcpsdk.Tool {
	return mcpsdk.NewTool("rename_session",
		mcpsdk.WithDescription("Set or update the human-readable name for a session."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
		mcpsdk.WithString("name",
			mcpsdk.Required(),
			mcpsdk.Description("New human-readable name"),
		),
	)
}

func (s *Server) toolStopAllSessions() mcpsdk.Tool {
	return mcpsdk.NewTool("stop_all_sessions",
		mcpsdk.WithDescription("Kill all running and waiting-input sessions on this host."),
	)
}

func (s *Server) toolGetAlerts() mcpsdk.Tool {
	return mcpsdk.NewTool("get_alerts",
		mcpsdk.WithDescription("List recent system alerts (rate limits, trust dialogs, filter matches, etc.)."),
		mcpsdk.WithNumber("limit",
			mcpsdk.Description("Maximum number of alerts to return (default: 10)"),
		),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Filter alerts to this session ID (optional)"),
		),
		mcpsdk.WithString("source",
			mcpsdk.Description("Filter alerts by source (e.g. 'system' for pipeline/plugin/ebpf failures)"),
		),
		mcpsdk.WithBoolean("unread_only",
			mcpsdk.Description("Only return unread alerts (optional)"),
		),
		mcpsdk.WithString("before",
			mcpsdk.Description("Only return alerts older than this alert ID — pass the 'next page' ID from a previous call (optional)"),
		),
	)
}

func (s *Server) toolCreateAlert() mcpsdk.Tool {
	return mcpsdk.NewTool("create_alert",
		mcpsdk.WithDescription("Raise a new system alert (GH#201 Phase 5) — fans out through the same SSE/ntfy/UnifiedPush/APNs delivery every alert already uses, regardless of source. For an external monitor or integration reporting something the operator should see, not for routine session chatter."),
		mcpsdk.WithString("level",
			mcpsdk.Description("info, warn, or error (default: info)"),
		),
		mcpsdk.WithString("title",
			mcpsdk.Required(),
			mcpsdk.Description("Short alert title"),
		),
		mcpsdk.WithString("body",
			mcpsdk.Description("Longer alert body/detail (optional)"),
		),
	)
}

func (s *Server) toolMarkAlertRead() mcpsdk.Tool {
	return mcpsdk.NewTool("mark_alert_read",
		mcpsdk.WithDescription("Mark an alert as read by ID, or mark all alerts as read."),
		mcpsdk.WithString("id",
			mcpsdk.Description("Alert ID to mark as read. Omit to mark all alerts as read."),
		),
	)
}

func (s *Server) toolRestartDaemon() mcpsdk.Tool {
	return mcpsdk.NewTool("restart_daemon",
		mcpsdk.WithDescription("Restart the datawatch daemon. Active tmux sessions are preserved. While running Automata work would be interrupted, the restart is refused and the tool result carries the interruption report; pass force=true to restart anyway. See docs/howto/restart-with-work-running.md."),
		mcpsdk.WithBoolean("force",
			mcpsdk.Description("Restart even when running Automata work would be interrupted. Default false: a restart that would interrupt work is refused with the report."),
		),
	)
}

// BL397 — ACME subsystem MCP tools.

func (s *Server) toolAcmeStatus() mcpsdk.Tool {
	return mcpsdk.NewTool("acme_status",
		mcpsdk.WithDescription("Get the native ACME/Let's Encrypt subsystem's current cert state for every configured domain (issued, expiry, last renewal, in-flight order, consecutive failures)."),
	)
}

func (s *Server) toolAcmeRenew() mcpsdk.Tool {
	return mcpsdk.NewTool("acme_renew",
		mcpsdk.WithDescription("Force an ACME re-order for every configured domain right now, instead of waiting for the renewal loop."),
	)
}

func (s *Server) toolAcmeIssuerLog() mcpsdk.Tool {
	return mcpsdk.NewTool("acme_issuer_log",
		mcpsdk.WithDescription("Pre-flight check before an ACME order: DNS resolution of every configured domain plus reachability of the configured ACME directory (staging/production). Does not perform an order."),
	)
}

func (s *Server) toolGetVersion() mcpsdk.Tool {
	return mcpsdk.NewTool("get_version",
		mcpsdk.WithDescription("Get the current datawatch version and check for updates."),
	)
}

func (s *Server) toolListSavedCommands() mcpsdk.Tool {
	return mcpsdk.NewTool("list_saved_commands",
		mcpsdk.WithDescription("List the saved command library (named reusable commands like approve/reject)."),
	)
}

func (s *Server) toolSendSavedCommand() mcpsdk.Tool {
	return mcpsdk.NewTool("send_saved_command",
		mcpsdk.WithDescription("Send a named saved command to a session. Refused, with nothing typed, while the session shows an approval, permission, safety or other confirmation prompt (those wait for the operator) or while its screen cannot be read."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
		mcpsdk.WithString("command_name",
			mcpsdk.Required(),
			mcpsdk.Description("Name of the saved command (e.g. 'approve', 'reject')"),
		),
	)
}

func (s *Server) toolScheduleAdd() mcpsdk.Tool {
	return mcpsdk.NewTool("schedule_add",
		mcpsdk.WithDescription("Schedule a command to be sent to a session. Use run_at='prompt' to fire on next input prompt. Supports session_name targeting (BL353) so the schedule survives session restarts, and cron_expr for recurring schedules."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name — target session by name (alternative to session_id; schedule survives restarts)"),
		),
		mcpsdk.WithString("command",
			mcpsdk.Required(),
			mcpsdk.Description("Command text to send"),
		),
		mcpsdk.WithString("run_at",
			mcpsdk.Description("When to run: 'prompt' (next input prompt), 'HH:MM' (24h today), or RFC3339. Default: prompt."),
		),
		mcpsdk.WithString("cron_expr",
			mcpsdk.Description("5-field cron expression for recurring schedule, e.g. '*/5 * * * *'. Overrides run_at for initial fire time."),
		),
		mcpsdk.WithString("schedule_name",
			mcpsdk.Description("Human-readable name for this schedule entry (for later lookup/cancel)"),
		),
	)
}

// toolScheduleSpawn defines the schedule_spawn MCP tool (GH#128).
// Schedules a fresh ephemeral one-shot session independent of any running session.
func (s *Server) toolScheduleSpawn() mcpsdk.Tool {
	return mcpsdk.NewTool("schedule_spawn",
		mcpsdk.WithDescription("Schedule a fresh ephemeral session to spawn at a time or on a cron, independent of any running session. The session runs the task to completion then terminates. Ideal for periodic background tasks (e.g. hourly email checks, nightly reports). When it fires, the model entry must allow the task use (the shell backend needs none); a refused schedule stops as failed with an alert."),
		mcpsdk.WithString("task",
			mcpsdk.Required(),
			mcpsdk.Description("Task prompt for the spawned session"),
		),
		mcpsdk.WithString("project_dir",
			mcpsdk.Description("Working directory for the spawned session"),
		),
		mcpsdk.WithString("backend",
			mcpsdk.Description("LLM backend name (e.g. 'claude'). Use llm_ref for unified registry."),
		),
		mcpsdk.WithString("llm_ref",
			mcpsdk.Description("Unified LLM registry reference (alternative to backend)"),
		),
		mcpsdk.WithString("model",
			mcpsdk.Description("Model name override (e.g. 'claude-opus-4-5')"),
		),
		mcpsdk.WithString("effort",
			mcpsdk.Description("Thoroughness: quick, normal, or thorough"),
		),
		mcpsdk.WithString("run_at",
			mcpsdk.Description("First fire time: 'HH:MM' (24h today) or RFC3339. Overridden by cron_expr initial fire."),
		),
		mcpsdk.WithString("cron_expr",
			mcpsdk.Description("5-field cron expression for recurring spawns, e.g. '0 * * * *' for hourly."),
		),
		mcpsdk.WithString("schedule_name",
			mcpsdk.Description("Human-readable name for this schedule entry (for lookup/cancel)"),
		),
		mcpsdk.WithString("name",
			mcpsdk.Description("Human-readable name for each spawned session"),
		),
		mcpsdk.WithBoolean("one_shot",
			mcpsdk.Description("Auto-terminate session on DATAWATCH_COMPLETE: (default true)"),
		),
		mcpsdk.WithBoolean("ephemeral",
			mcpsdk.Description("Reap workspace directory when session is deleted (default false unless project_dir is empty)"),
		),
	)
}

func (s *Server) toolScheduleList() mcpsdk.Tool {
	return mcpsdk.NewTool("schedule_list",
		mcpsdk.WithDescription("List pending and failed scheduled commands. Includes session_name, cron_expr and schedule_name, and for each schedule that has fired or been refused: the next fire, the last result with its reason, and the re-arm state (retrying, waiting_capacity or gave_up)."),
	)
}

func (s *Server) toolScheduleCancel() mcpsdk.Tool {
	return mcpsdk.NewTool("schedule_cancel",
		mcpsdk.WithDescription("Cancel a pending scheduled command by ID or schedule name (BL353)."),
		mcpsdk.WithString("id",
			mcpsdk.Description("Schedule entry ID to cancel"),
		),
		mcpsdk.WithString("name",
			mcpsdk.Description("Schedule name (alternative to id; cancels all pending entries with this name)"),
		),
	)
}

// ---- handlers ---------------------------------------------------------------

func (s *Server) handleListSessions(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	// BL432 — view / states / since go through the REST list view.
	if q, ok, errMsg := listSessionsViewQuery(req); errMsg != "" {
		return toolErrorf("list_sessions", "%s", strings.TrimPrefix(errMsg, "Error: ")), nil
	} else if ok {
		return s.listSessionsViaREST(q)
	}

	// BL361 — structured filter params.
	filter := session.SessionFilter{
		Name:     req.GetString("name", ""),
		State:    req.GetString("state", ""),
		Backend:  req.GetString("backend", ""),
		Alive:    req.GetString("alive", ""),
		Tags:     req.GetStringSlice("tags", nil),
		TagMatch: req.GetString("tag_match", ""),
	}
	// Axis shortcuts expand to axis:value tag filters under tag_match.
	filter.Tags = append(filter.Tags, sessionTagShortcuts(req)...)
	sessions := s.manager.ListSessionsFiltered(filter)

	// BL350 — orphaned=true filter.
	if req.GetBool("orphaned", false) {
		byFullID := make(map[string]bool, len(sessions))
		for _, sess := range sessions {
			byFullID[sess.FullID] = true
		}
		var orphans []*session.Session
		for _, sess := range sessions {
			if sess.ParentID != "" && !byFullID[sess.ParentID] {
				orphans = append(orphans, sess)
			}
		}
		sessions = orphans
	}

	if len(sessions) == 0 {
		if req.GetBool("orphaned", false) {
			return mcpsdk.NewToolResultText("No orphaned sessions found."), nil
		}
		return mcpsdk.NewToolResultText("No active sessions."), nil
	}

	// BL361 — json format returns structured array.
	if req.GetString("format", "text") == "json" {
		type sessionJSON struct {
			ID           string                `json:"id"`
			FullID       string                `json:"full_id"`
			Name         string                `json:"name,omitempty"`
			State        string                `json:"state"`
			Task         string                `json:"task,omitempty"`
			Backend      string                `json:"backend,omitempty"`
			ClaudeAlive  *bool                 `json:"claude_alive,omitempty"`
			ParentID     string                `json:"parent_id,omitempty"`
			CreatedAt    time.Time             `json:"created_at"`
			UpdatedAt    time.Time             `json:"updated_at"`
			ShortSummary string                `json:"short_summary,omitempty"`
			LastResponse string                `json:"last_response,omitempty"`
			UIPrompt     *session.UIPromptInfo `json:"ui_prompt,omitempty"`
		}
		out := make([]sessionJSON, 0, len(sessions))
		for _, sess := range sessions {
			out = append(out, sessionJSON{
				ID:           sess.ID,
				FullID:       sess.FullID,
				Name:         sess.Name,
				State:        string(sess.State),
				Task:         sess.Task,
				Backend:      sess.BackendFamily,
				ClaudeAlive:  sess.ClaudeAlive,
				ParentID:     sess.ParentID,
				CreatedAt:    sess.CreatedAt,
				UpdatedAt:    sess.UpdatedAt,
				ShortSummary: sess.LastSummaryLong,
				LastResponse: sess.LastResponse,
				UIPrompt:     sess.UIPrompt,
			})
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return toolError("list_sessions", err), nil
		}
		return mcpsdk.NewToolResultText(string(raw)), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Sessions on %s:\n\n", s.hostname)
	for _, sess := range sessions {
		if sess.Hostname != s.hostname {
			continue
		}
		fmt.Fprintf(&sb, "ID:      %s\n", sess.ID)
		if sess.Name != "" {
			fmt.Fprintf(&sb, "Name:    %s\n", sess.Name)
		}
		fmt.Fprintf(&sb, "State:   %s\n", sess.State)
		fmt.Fprintf(&sb, "Task:    %s\n", sess.Task)
		fmt.Fprintf(&sb, "Dir:     %s\n", sess.ProjectDir)
		fmt.Fprintf(&sb, "Updated: %s\n", sess.UpdatedAt.Format(time.RFC3339))
		if sess.ParentID != "" {
			fmt.Fprintf(&sb, "Parent:  %s\n", sess.ParentID)
		}
		if sess.State == session.StateWaitingInput && sess.LastPrompt != "" {
			fmt.Fprintf(&sb, "Prompt:  %s\n", sess.LastPrompt)
		}
		// A recognised interstitial UI prompt (e.g. the auto-compact nudge)
		// parks the session on waiting_input without a prompt line to echo;
		// expose what is actually on the pane.
		if up := sess.UIPrompt; up != nil && up.Kind != "" {
			fmt.Fprintf(&sb, "Blocked: %s UI prompt on the pane since %s; the agent is parked until it is dismissed (detection only — datawatch does not answer it)\n",
				up.Kind, up.Since.Format(time.RFC3339))
			if up.SelectedOption != "" {
				fmt.Fprintf(&sb, "Pick:    Enter would select %q — note the selected option can change a setting\n", up.SelectedOption)
			}
		}
		// BL355: show claude_alive for active sessions
		if sess.ClaudeAlive != nil {
			if *sess.ClaudeAlive {
				fmt.Fprintf(&sb, "Alive:   yes\n")
			} else {
				fmt.Fprintf(&sb, "Alive:   no (zombie — Claude process not running)\n")
			}
		}
		sb.WriteString("\n")
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

// resolveSession looks up a session by full ID, short ID, or human-readable
// Name. When multiple sessions share a name, active sessions (running /
// waiting_input) are preferred. Among multiple active sessions with the same
// name, the oldest (earliest CreatedAt) is returned — BL354 handoff tie-break.
// Returns (nil, nil) if nothing matches.
func (s *Server) resolveSession(id string) (*session.Session, error) {
	if sess, ok := s.manager.GetSession(id); ok {
		return sess, nil
	}
	// Fall through to name lookup.
	all := s.manager.ListSessions()
	var named []*session.Session
	for _, sess := range all {
		if sess.Name == id {
			named = append(named, sess)
		}
	}
	switch len(named) {
	case 0:
		return nil, nil
	case 1:
		return named[0], nil
	}
	// Multiple — prefer active.
	var active []*session.Session
	for _, sess := range named {
		if sess.State == session.StateRunning || sess.State == session.StateWaitingInput {
			active = append(active, sess)
		}
	}
	switch len(active) {
	case 0:
		// All done — return the most recently updated.
		sort.Slice(named, func(i, j int) bool {
			return named[i].UpdatedAt.After(named[j].UpdatedAt)
		})
		return named[0], nil
	case 1:
		return active[0], nil
	default:
		// BL354 — during a name handoff, two sessions briefly share a name.
		// Return the oldest (earliest CreatedAt) to route to the established session,
		// not the newly-starting one.
		sort.Slice(active, func(i, j int) bool {
			return active[i].CreatedAt.Before(active[j].CreatedAt)
		})
		return active[0], nil
	}
}

func (s *Server) handleStartSession(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsWrite); deny != nil {
		return deny, nil
	}
	task := req.GetString("task", "")
	if strings.TrimSpace(task) == "" {
		return toolErrorf("start_session", "task is required"), nil
	}
	if imgPaths := req.GetStringSlice("image_paths", nil); len(imgPaths) > 0 {
		if prefix := s.buildImagePrefix(ctx, imgPaths); prefix != "" {
			task = prefix + task
		}
	}
	projectDir := req.GetString("project_dir", "")
	llmRef := req.GetString("llm", "")
	computeRef := req.GetString("compute_node", "")
	chrome := req.GetBool("chrome", false)
	pm := req.GetString("permission_mode", "")
	model := strings.TrimSpace(req.GetString("model", ""))
	effort := strings.TrimSpace(req.GetString("effort", ""))
	sessName := strings.TrimSpace(req.GetString("name", ""))
	callerID := req.GetString("caller_session_id", "")
	killChildren := req.GetBool("kill_children", false)
	killChildrenRecursive := req.GetBool("kill_children_recursive", false)
	// A call made with a session's own credential is an agent's start.
	_, byAgent := s.scopedCallerSessionID(ctx)
	git := req.GetBool("git", false)
	launchRole := strings.TrimSpace(req.GetString("launch_role", ""))
	profileName := strings.TrimSpace(req.GetString("worker_profile_name", ""))
	priority, hasPriority, perr := priorityFromReq(req)
	if perr != nil {
		return toolError("start_session", perr), nil
	}

	if pm != "" {
		valid := map[string]bool{
			"default": true, "plan": true, "acceptEdits": true,
			"auto": true, "bypassPermissions": true, "dontAsk": true,
		}
		if !valid[pm] {
			return toolErrorf("start_session", "invalid permission_mode %q — valid values: default, plan, acceptEdits, auto, bypassPermissions, dontAsk", pm), nil
		}
	}

	// v7.0.0-alpha.21 (#259) — forward via REST when operator picked an LLM
	// so handleStartSession runs the validation + cascade-resolve once,
	// matching the PWA/CLI/comm paths.
	// v8.8.3 — also forward when chrome=true so the flag reaches claudecode.Backend.
	// v8.9.24 — also forward when permission_mode is set so the flag reaches
	// claudecode.Backend.SetPermissionMode via the REST handler.
	if (llmRef != "" || chrome || pm != "" || callerID != "" || killChildren || killChildrenRecursive || git || hasPriority || launchRole != "" || profileName != "" || model != "" || effort != "" || sessName != "") && s.webPort > 0 {
		body := map[string]any{"task": task}
		if model != "" {
			body["model"] = model
		}
		if effort != "" {
			body["effort"] = effort
		}
		if sessName != "" {
			body["name"] = sessName
		}
		if llmRef != "" {
			body["llm"] = llmRef
		}
		if computeRef != "" {
			body["compute_node"] = computeRef
		}
		if projectDir != "" {
			body["project_dir"] = projectDir
		}
		if chrome {
			body["chrome"] = true
		}
		if pm != "" {
			body["permission_mode"] = pm
		}
		if callerID != "" {
			body["parent_id"] = callerID
		}
		if killChildren {
			body["kill_children"] = true
		}
		if killChildrenRecursive {
			body["kill_children_recursive"] = true
		}
		if git {
			body["git"] = true
		}
		if hasPriority {
			body["priority"] = priority
		}
		if launchRole != "" {
			body["launch_role"] = launchRole
		}
		if profileName != "" {
			body["worker_profile_name"] = profileName
		}
		bodyJSON, _ := json.Marshal(body)
		sreq, _ := http.NewRequestWithContext(ctx, http.MethodPost,
			fmt.Sprintf("http://127.0.0.1:%d/api/sessions/start", s.webPort),
			bytes.NewReader(bodyJSON))
		sreq.Header.Set("Content-Type", "application/json")
		if byAgent {
			sreq.Header.Set(federation.HeaderAgentStart, "1")
		}
		resp, err := s.webDo(sreq)
		if err != nil {
			return toolError("start_session", err), nil
		}
		defer resp.Body.Close() //nolint:errcheck
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			return toolErrorf("start_session", "starting session (%d): %s", resp.StatusCode, string(raw)), nil
		}
		var sess struct {
			ID, Task, ProjectDir, TmuxSession, LLMRef, ComputeNodeRef string
		}
		_ = json.Unmarshal(raw, &sess)
		extra := ""
		if sess.LLMRef != "" {
			extra = "\nLLM:     " + sess.LLMRef
			if sess.ComputeNodeRef != "" {
				extra += "\nNode:    " + sess.ComputeNodeRef
			}
		}
		return mcpsdk.NewToolResultText(fmt.Sprintf(
			"Session started.\nID:      %s\nTask:    %s\nDir:     %s\nTmux:    %s%s\n\nUse session_output(id=%q) to follow progress.",
			sess.ID, sess.Task, sess.ProjectDir, sess.TmuxSession, extra, sess.ID,
		)), nil
	}

	if computeRef != "" {
		return toolErrorf("start_session", "compute_node requires llm — pick an LLM whose compute_nodes include this node, or omit compute_node"), nil
	}

	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	opts := &session.StartOptions{
		PermissionMode: pm,
		ParentID:       callerID,
		KillChildren:   killChildren,
		Priority:       priority,
		Name:           sessName,
		Model:          model,
		Effort:         effort,
	}
	if byAgent {
		opts.RequireUse = session.UseTaskWork
	}
	sess, err := s.manager.Start(startCtx, task, "mcp", projectDir, opts)
	if err != nil {
		return toolError("start_session", err), nil
	}

	return mcpsdk.NewToolResultText(fmt.Sprintf(
		"Session started.\nID:      %s\nTask:    %s\nDir:     %s\nTmux:    %s\n\nUse session_output(id=%q) to follow progress.",
		sess.ID, sess.Task, sess.ProjectDir, sess.TmuxSession, sess.ID,
	)), nil
}

func (s *Server) handleSessionOutput(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("session_output", "session_id or session_name is required"), nil
	}

	n := req.GetInt("lines", 50)
	if n <= 0 {
		n = 50
	}

	sess, err := s.resolveSession(id)
	if err != nil {
		return toolError("session_output", err), nil
	}
	if sess == nil {
		return toolErrorf("session_output", "session %q not found", id), nil
	}
	if !s.ownsSession(ctx, sess.FullID) {
		return toolErrorf("session_output", "session %q not found", id), nil
	}

	out, err := s.manager.TailOutput(sess.FullID, n)
	if err != nil {
		return toolError("session_output", err), nil
	}

	header := fmt.Sprintf("[%s] State: %s | Task: %s\n---\n", sess.ID, sess.State, sess.Task)
	if sess.State == session.StateWaitingInput {
		header += fmt.Sprintf("Waiting for input: %s\nUse send_input(session_id=%q, text=...) to respond.\n---\n",
			sess.LastPrompt, sess.ID)
	}
	return mcpsdk.NewToolResultText(header + out), nil
}

func (s *Server) handleSessionSummarize(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("session_summarize", "session_id or session_name is required"), nil
	}
	n := req.GetInt("lines", 200)
	if n <= 0 {
		n = 200
	}

	// Call the REST endpoint via the internal API (shared port).
	url := fmt.Sprintf("http://127.0.0.1:%d/api/sessions/%s/summarize", s.webPort, id)
	body, _ := json.Marshal(map[string]int{"lines": n})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return toolError("session_summarize", err), nil
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.loopbackDo(http.DefaultClient, httpReq)
	if err != nil {
		return toolError("session_summarize", err), nil
	}
	defer resp.Body.Close() //nolint:errcheck
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != http.StatusOK {
		return mcpsdk.NewToolResultText(fmt.Sprintf("Summarize failed (%d): %s", resp.StatusCode, string(respBody))), nil
	}
	var result struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return mcpsdk.NewToolResultText(string(respBody)), nil
	}
	if result.Summary == "" {
		return mcpsdk.NewToolResultText("No summary generated (summarizer may not be configured or enabled)."), nil
	}
	return mcpsdk.NewToolResultText(result.Summary), nil
}

func (s *Server) handleSessionTimeline(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("session_timeline", "session_id or session_name is required"), nil
	}

	sess, err := s.resolveSession(id)
	if err != nil {
		return toolError("session_timeline", err), nil
	}
	if sess == nil {
		return toolErrorf("session_timeline", "session %q not found", id), nil
	}

	lines, err := s.manager.ReadTimeline(sess.FullID)
	if err != nil {
		return toolError("session_timeline", err), nil
	}

	if len(lines) == 0 {
		return mcpsdk.NewToolResultText(fmt.Sprintf("[%s] No timeline events recorded yet.", sess.ID)), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "[%s] Timeline (format: timestamp | event | details):\n\n", sess.ID)
	for _, l := range lines {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

// BL303 S1 — telemetry_get / telemetry_list MCP tools.

func (s *Server) toolTelemetryGet() mcpsdk.Tool {
	return mcpsdk.NewTool("telemetry_get",
		mcpsdk.WithDescription("Get the structured telemetry for a session: task list with daemon-stamped timings, guardrail verdicts, sprint ancestry, tests, and the last 5 hook events before any task failure."),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Session ID (short 4-char hex or full hostname-hex ID) (required if session_name not provided)"),
		),
		mcpsdk.WithString("session_name",
			mcpsdk.Description("Session name (alternative to session_id; resolves to oldest active session with this name)"),
		),
	)
}

func (s *Server) toolTelemetryList() mcpsdk.Tool {
	return mcpsdk.NewTool("telemetry_list",
		mcpsdk.WithDescription("List telemetry summary for all active sessions: task counts, progress, and hook health."),
	)
}

func (s *Server) handleTelemetryGet(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("telemetry_get", "session_id or session_name is required"), nil
	}
	if s.webPort <= 0 {
		return toolErrorf("telemetry_get", "daemon API not available"), nil
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/sessions/%s/telemetry", s.webPort, id))
	if err != nil {
		return toolError("telemetry_get", err), nil
	}
	defer resp.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(resp.Body)
	return mcpsdk.NewToolResultText(string(body)), nil
}

func (s *Server) handleTelemetryList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	sessions := s.manager.ListSessions()
	if len(sessions) == 0 {
		return mcpsdk.NewToolResultText("No active sessions."), nil
	}
	var sb strings.Builder
	sb.WriteString("SESSION TELEMETRY SUMMARY\n")
	sb.WriteString("─────────────────────────────────────────\n")
	for _, sess := range sessions {
		board := dwserver.HookBoardFor(sess.ID)
		fmt.Fprintf(&sb, "%-20s  health:%-8s  state:%-10s",
			sess.ID, board.HookHealth, board.State)
		if board.Telemetry != nil {
			t := board.Telemetry
			done, total := 0, len(t.Tasks)
			for _, tk := range t.Tasks {
				if tk.Status == "completed" {
					done++
				}
			}
			if total > 0 {
				fmt.Fprintf(&sb, "  tasks:%d/%d", done, total)
			}
			if t.Progress > 0 {
				fmt.Fprintf(&sb, "  progress:%.0f%%", t.Progress)
			}
			if t.CurrentTask != "" {
				task := t.CurrentTask
				if len(task) > 40 {
					task = task[:37] + "..."
				}
				fmt.Fprintf(&sb, "  task:%q", task)
			}
		}
		sb.WriteByte('\n')
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

func (s *Server) handleSendInput(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsInput); deny != nil {
		return deny, nil
	}
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("send_input", "session_id or session_name is required"), nil
	}
	text := req.GetString("text", "")
	if text == "" {
		return toolErrorf("send_input", "text is required"), nil
	}
	if imgPaths := req.GetStringSlice("image_paths", nil); len(imgPaths) > 0 {
		if prefix := s.buildImagePrefix(ctx, imgPaths); prefix != "" {
			text = prefix + text
		}
	}

	sess, err := s.resolveSession(id)
	if err != nil {
		return toolError("send_input", err), nil
	}
	if sess == nil {
		return toolErrorf("send_input", "session %q not found", id), nil
	}
	if !s.ownsSession(ctx, sess.FullID) {
		return toolErrorf("send_input", "session %q not found", id), nil
	}

	if err := s.manager.HoldToolIfBusy(sess.FullID, text, "mcp", func() error { return s.manager.SendToolInput(sess.FullID, text, "mcp") }); err != nil {
		return heldOrError("send_input", sess.ID, err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Input sent to session %s.", sess.ID)), nil
}

// heldOrError tells the sender what became of input that was not typed: a held
// message is accepted and waits, anything else failed.
func heldOrError(tool, sessionID string, err error) *mcpsdk.CallToolResult {
	if errors.Is(err, session.ErrInputHeld) {
		return mcpsdk.NewToolResultText(fmt.Sprintf("Held, not yet typed into session %s. Do not send it again: %s.", sessionID, err))
	}
	return toolError(tool, err)
}

func (s *Server) handleVisionDescribe(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.visioner == nil {
		return toolErrorf("vision_describe", "vision not enabled — set vision.enabled=true in config"), nil
	}
	imagePath := req.GetString("image_path", "")
	if imagePath == "" {
		return toolErrorf("vision_describe", "image_path is required"), nil
	}
	prompt := req.GetString("prompt", "")

	imageData, err := os.ReadFile(imagePath)
	if err != nil {
		return toolError("vision_describe", err), nil
	}
	contentType := visionExtMIME(strings.ToLower(filepath.Ext(imagePath)))
	desc, err := s.visioner.Describe(ctx, imageData, contentType, prompt)
	if err != nil {
		return toolError("vision_describe", err), nil
	}
	return mcpsdk.NewToolResultText(desc), nil
}

// buildImagePrefix describes each path in paths and returns a "[image N: <desc>]\n" prefix.
// Returns "" when visioner is nil or paths is empty.
func (s *Server) buildImagePrefix(ctx context.Context, paths []string) string {
	if s.visioner == nil || len(paths) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, p := range paths {
		imageData, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintf(&sb, "[image %d: error reading file: %v]\n", i+1, err)
			continue
		}
		contentType := visionExtMIME(strings.ToLower(filepath.Ext(p)))
		desc, err := s.visioner.Describe(ctx, imageData, contentType, "")
		if err != nil {
			fmt.Fprintf(&sb, "[image %d: description failed: %v]\n", i+1, err)
			continue
		}
		if len(paths) == 1 {
			sb.WriteString("[image: " + desc + "]\n")
		} else {
			fmt.Fprintf(&sb, "[image %d: %s]\n", i+1, desc)
		}
	}
	return sb.String()
}

// visionExtMIME maps a lowercase file extension to an image MIME type.
func visionExtMIME(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

func (s *Server) handleKillSession(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsKill); deny != nil {
		return deny, nil
	}
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("kill_session", "session_id or session_name is required"), nil
	}

	sess, err := s.resolveSession(id)
	if err != nil {
		return toolError("kill_session", err), nil
	}
	if sess == nil {
		return toolErrorf("kill_session", "session %q not found", id), nil
	}
	if !s.ownsSession(ctx, sess.FullID) {
		return toolErrorf("kill_session", "session %q not found", id), nil
	}

	why := session.EndReason{Caller: endCallerMCPKillSession, Reason: fmt.Sprintf("MCP kill_session requested by %s", s.endActor(ctx))}
	if err := s.manager.EndSession(sess.FullID, why); err != nil {
		return toolError("kill_session", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Session %s killed.", sess.ID)), nil
}

func (s *Server) handleRenameSession(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsWrite); deny != nil {
		return deny, nil
	}
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	name := req.GetString("name", "")
	if id == "" || name == "" {
		return toolErrorf("rename_session", "(session_id or session_name) and name are required"), nil
	}

	sess, err := s.resolveSession(id)
	if err != nil {
		return toolError("rename_session", err), nil
	}
	if sess == nil {
		return toolErrorf("rename_session", "session %q not found", id), nil
	}

	if err := s.manager.Rename(sess.FullID, name); err != nil {
		return toolError("rename_session", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Session %s renamed to %q.", sess.ID, name)), nil
}

// handleSessionChildren — BL347: list child sessions of a parent.
func (s *Server) handleSessionChildren(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsList); deny != nil {
		return deny, nil
	}
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	if id == "" {
		return toolErrorf("session_children", "session_id or session_name is required"), nil
	}
	parent, err := s.resolveSession(id)
	if err != nil {
		return toolError("session_children", err), nil
	}
	if parent == nil {
		return toolErrorf("session_children", "session %q not found", id), nil
	}
	children := s.manager.GetChildren(parent.FullID)
	if len(children) == 0 {
		return mcpsdk.NewToolResultText(fmt.Sprintf("Session %s has no child sessions.", parent.ID)), nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Children of session %s (%d):\n", parent.ID, len(children))
	for _, c := range children {
		task := c.Task
		if len(task) > 50 {
			task = task[:47] + "..."
		}
		fmt.Fprintf(&sb, "  [%s] %s | %s | %s\n", c.ID, c.State, c.BackendFamily, task)
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

// handleReplyToParent — BL347: send text to the parent session that spawned this one.
func (s *Server) handleReplyToParent(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsWrite); deny != nil {
		return deny, nil
	}
	text := req.GetString("text", "")
	if text == "" {
		return toolErrorf("reply_to_parent", "text is required"), nil
	}
	childID := req.GetString("session_id", "")

	// Resolve the child session — use the provided session_id, or find any
	// session whose ID matches an active running session on this host.
	var childSess *session.Session
	if childID != "" {
		var err error
		childSess, err = s.resolveSession(childID)
		if err != nil {
			return toolError("reply_to_parent", err), nil
		}
	}
	// HLLM-004 — reply_to_parent only ever means MY parent; an explicit
	// session_id for a different session would let a caller inject input
	// into an arbitrary other session's parent.
	if childSess != nil && !s.ownsSession(ctx, childSess.FullID) {
		childSess = nil
	}
	if childSess == nil || childSess.ParentID == "" {
		return mcpsdk.NewToolResultText("No parent session found. This session was not spawned by another session, or parent_id is not recorded."), nil
	}

	parent, ok := s.manager.GetSession(childSess.ParentID)
	if !ok {
		return mcpsdk.NewToolResultText(fmt.Sprintf("Parent session %q no longer exists.", childSess.ParentID)), nil
	}
	if err := s.manager.HoldToolIfBusy(parent.FullID, text, "mcp-reply", func() error { return s.manager.SendToolInput(parent.FullID, text, "mcp-reply") }); errors.Is(err, session.ErrInputHeld) {
		return heldOrError("reply_to_parent", parent.ID, err), nil
	} else if err != nil {
		return toolErrorf("reply_to_parent", "sending to parent session %s: %s", parent.ID, err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Sent to parent session %s.", parent.ID)), nil
}

func (s *Server) handleStopAllSessions(ctx context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapSessionsKill); deny != nil {
		return deny, nil
	}
	sessions := s.manager.ListSessions()
	why := session.EndReason{Caller: endCallerMCPStopAll, Reason: fmt.Sprintf("MCP stop_all_sessions requested by %s", s.endActor(ctx))}
	var killed, skipped int
	for _, sess := range sessions {
		if sess.Hostname != s.hostname {
			continue
		}
		// HLLM-004 — a subprocess-mode caller may only stop its own subtree,
		// never every session on the host.
		if !s.ownsSession(ctx, sess.FullID) {
			continue
		}
		if sess.State == session.StateRunning || sess.State == session.StateWaitingInput {
			if err := s.manager.EndSession(sess.FullID, why); err == nil {
				killed++
			} else {
				skipped++
			}
		}
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Stopped %d session(s). %d skipped.", killed, skipped)), nil
}

func (s *Server) handleGetAlerts(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.alertStore == nil {
		return toolErrorf("get_alerts", "Alert store not available."), nil
	}

	limit := req.GetInt("limit", 10)
	if limit <= 0 {
		limit = 10
	}
	// BL432 / GH#242 — page through the store instead of filtering the
	// full list, same options as GET /api/alerts?limit=&unread=&before=.
	page, hasMore, err := s.alertStore.Page(alerts.PageOptions{
		Limit:      limit,
		UnreadOnly: req.GetBool("unread_only", false),
		BeforeID:   req.GetString("before", ""),
		Source:     req.GetString("source", ""),
		SessionID:  req.GetString("session_id", ""),
	})
	if errors.Is(err, alerts.ErrUnknownCursor) {
		return mcpsdk.NewToolResultError("unknown alert id in before"), nil
	}
	if err != nil {
		return mcpsdk.NewToolResultError(err.Error()), nil
	}
	var sb strings.Builder
	count := 0
	for _, a := range page {
		readMark := ""
		if !a.Read {
			readMark = " [unread]"
		}
		srcLabel := ""
		if a.Source != "" {
			srcLabel = fmt.Sprintf(" [%s]", a.Source)
		}
		sessLabel := ""
		if a.SessionID != "" {
			sessLabel = fmt.Sprintf(" [%s]", a.SessionID)
		}
		fmt.Fprintf(&sb, "[%s] %s %s%s%s%s — %s\n  %s\n\n",
			a.ID,
			a.CreatedAt.Format("15:04:05"),
			strings.ToUpper(string(a.Level)),
			srcLabel,
			sessLabel,
			readMark,
			a.Title,
			a.Body,
		)
		count++
	}
	if count == 0 {
		return mcpsdk.NewToolResultText("No alerts."), nil
	}
	if hasMore {
		fmt.Fprintf(&sb, "More alerts available — call again with before=%s\n", page[len(page)-1].ID)
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

func (s *Server) handleCreateAlert(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.alertStore == nil {
		return toolErrorf("create_alert", "Alert store not available."), nil
	}
	title := req.GetString("title", "")
	if title == "" {
		return toolErrorf("create_alert", "title required"), nil
	}
	var level alerts.Level
	switch alerts.Level(req.GetString("level", "")) {
	case alerts.LevelInfo, "":
		level = alerts.LevelInfo
	case alerts.LevelWarn:
		level = alerts.LevelWarn
	case alerts.LevelError:
		level = alerts.LevelError
	default:
		return toolErrorf("create_alert", "level must be info, warn, or error"), nil
	}
	a := s.alertStore.AddSystem(level, title, req.GetString("body", ""))
	return mcpsdk.NewToolResultText(fmt.Sprintf("Alert %s created.", a.ID)), nil
}

func (s *Server) handleMarkAlertRead(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.alertStore == nil {
		return toolErrorf("mark_alert_read", "Alert store not available."), nil
	}
	id := req.GetString("id", "")
	if id == "" {
		s.alertStore.MarkAllRead()
		return mcpsdk.NewToolResultText("All alerts marked as read."), nil
	}
	if err := s.alertStore.MarkRead(id); err != nil {
		return toolError("mark_alert_read", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Alert %s marked as read.", id)), nil
}

func (s *Server) handleRestartDaemon(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigWrite); deny != nil {
		return deny, nil
	}
	if s.restartFn == nil && s.restartForceFn == nil {
		return toolErrorf("restart_daemon", "Restart not available (not running as daemon)."), nil
	}
	force := req.GetBool("force", false)
	if !force {
		// Running work would be interrupted and force was not passed: refuse,
		// and answer with the read-only report in the tool result.
		if rep, ok := s.restartDaemonReport(); ok && rep.NeedsForce {
			return mcpsdk.NewToolResultError(restartDaemonRefusal(rep)), nil
		}
	}
	go func() {
		time.Sleep(500 * time.Millisecond)
		// Declare the shutdown as MCP-initiated so the cause record shows
		// source=api-restart via=mcp-restart (picked up by the daemon's
		// Capture when it writes the audit entry + last-shutdown.json).
		shutdowncause.MarkAPIInitiated("mcp-restart")
		if s.restartForceFn != nil {
			s.restartForceFn(force)
			return
		}
		s.restartFn()
	}()
	msg := "Restarting daemon… active tmux sessions will be preserved."
	// What the restart interrupts, counted before the restart policy runs.
	if out, err := s.proxyGet("/api/autonomous/restart-interruptions", nil); err == nil {
		msg += "\nInterruptions: " + string(out)
	}
	return mcpsdk.NewToolResultText(msg), nil
}

// BL397 — ACME subsystem MCP handlers.

func (s *Server) handleAcmeStatus(ctx context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigRead); deny != nil {
		return deny, nil
	}
	if s.acmeManager == nil {
		return toolErrorf("acme_status", "ACME is not enabled (acme.enabled: false)."), nil
	}
	b, _ := json.MarshalIndent(s.acmeManager.Status(), "", "  ")
	return mcpsdk.NewToolResultText(string(b)), nil
}

func (s *Server) handleAcmeRenew(ctx context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigWrite); deny != nil {
		return deny, nil
	}
	if s.acmeManager == nil {
		return toolErrorf("acme_renew", "ACME is not enabled (acme.enabled: false)."), nil
	}
	if err := s.acmeManager.IssueNow(); err != nil {
		return mcpsdk.NewToolResultText("ACME renew failed: " + err.Error()), nil
	}
	b, _ := json.MarshalIndent(s.acmeManager.Status(), "", "  ")
	return mcpsdk.NewToolResultText("Renewed.\n" + string(b)), nil
}

func (s *Server) handleAcmeIssuerLog(ctx context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigRead); deny != nil {
		return deny, nil
	}
	if s.acmeManager == nil {
		return toolErrorf("acme_issuer_log", "ACME is not enabled (acme.enabled: false)."), nil
	}
	b, _ := json.MarshalIndent(s.acmeManager.IssuerLog(), "", "  ")
	return mcpsdk.NewToolResultText(string(b)), nil
}

func (s *Server) handleGetVersion(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	var sb strings.Builder
	current := s.version
	if current == "" {
		current = "(unknown)"
	}
	fmt.Fprintf(&sb, "Current version: %s\n", current)

	if s.latestVersion != nil {
		latest, err := s.latestVersion()
		if err != nil {
			fmt.Fprintf(&sb, "Latest version:  (check failed: %v)\n", err)
		} else if latest != "" {
			if latest == current {
				fmt.Fprintf(&sb, "Latest version:  %s (up to date)\n", latest)
			} else {
				fmt.Fprintf(&sb, "Latest version:  %s  ← UPDATE AVAILABLE\n", latest)
				sb.WriteString("Use `datawatch update` or POST /api/update to install.\n")
			}
		}
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

func (s *Server) handleListSavedCommands(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.cmdLib == nil {
		return toolErrorf("list_saved_commands", "Command library not available."), nil
	}
	cmds := s.cmdLib.List()
	if len(cmds) == 0 {
		return mcpsdk.NewToolResultText("No saved commands. Run `datawatch seed` to populate defaults."), nil
	}
	var sb strings.Builder
	for _, c := range cmds {
		seeded := ""
		if c.Seeded {
			seeded = " (seeded)"
		}
		fmt.Fprintf(&sb, "%-16s  %s%s\n", c.Name, c.Command, seeded)
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

func (s *Server) handleSendSavedCommand(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.cmdLib == nil {
		return toolErrorf("send_saved_command", "Command library not available."), nil
	}
	id := req.GetString("session_id", "")
	if sn := req.GetString("session_name", ""); sn != "" && id == "" {
		id = sn // resolveSession handles name lookup
	}
	name := req.GetString("command_name", "")
	if id == "" || name == "" {
		return toolErrorf("send_saved_command", "(session_id or session_name) and command_name are required"), nil
	}

	cmd, ok := s.cmdLib.Get(name)
	if !ok {
		return toolErrorf("send_saved_command", "saved command %q not found", name), nil
	}

	sess, resolveErr := s.resolveSession(id)
	if resolveErr != nil {
		return toolError("send_saved_command", resolveErr), nil
	}
	if sess == nil {
		return toolErrorf("send_saved_command", "session %q not found", id), nil
	}

	if err := s.manager.HoldToolIfBusy(sess.FullID, cmd.Command, "mcp", func() error { return s.manager.SendToolInput(sess.FullID, cmd.Command, "mcp") }); err != nil {
		return heldOrError("send_saved_command", sess.ID, err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Sent command %q (%q) to session %s.", name, cmd.Command, sess.ID)), nil
}

func (s *Server) handleScheduleAdd(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.schedStore == nil {
		return toolErrorf("schedule_add", "Schedule store not available."), nil
	}
	id := req.GetString("session_id", "")
	sessionName := req.GetString("session_name", "")
	command := req.GetString("command", "")
	cronExpr := req.GetString("cron_expr", "")
	scheduleName := req.GetString("schedule_name", "")

	if command == "" {
		return toolErrorf("schedule_add", "command is required"), nil
	}
	if id == "" && sessionName == "" {
		return toolErrorf("schedule_add", "session_id or session_name is required"), nil
	}

	// Resolve session ID
	var resolvedID string
	var sessID string
	if id != "" {
		sess, resolveErr := s.resolveSession(id)
		if resolveErr != nil {
			return toolError("schedule_add", resolveErr), nil
		}
		if sess == nil {
			return toolErrorf("schedule_add", "session %q not found", id), nil
		}
		resolvedID = sess.FullID
		sessID = sess.ID
	} else {
		// session_name only — try to resolve, but OK if not found yet (schedule survives restarts)
		if sess, ok := s.manager.FindSessionByName(sessionName); ok {
			resolvedID = sess.FullID
			sessID = sess.ID
		} else {
			sessID = "(name:" + sessionName + ")"
		}
	}

	// Validate cron if provided
	if cronExpr != "" {
		if err := session.ValidateCron(cronExpr); err != nil {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Invalid cron_expr %q: %v", cronExpr, err)), nil
		}
	}

	runAtStr := req.GetString("run_at", "prompt")
	var runAt time.Time
	if cronExpr != "" && (runAtStr == "" || runAtStr == "prompt") {
		var err error
		runAt, err = session.CronNext(cronExpr, time.Now())
		if err != nil {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Cron next error: %v", err)), nil
		}
	} else if runAtStr != "" && runAtStr != "prompt" {
		// Try HH:MM
		if t, err := time.ParseInLocation("15:04", runAtStr, time.Local); err == nil {
			now := time.Now()
			runAt = time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, time.Local)
		} else if t, err := time.Parse(time.RFC3339, runAtStr); err == nil {
			runAt = t
		} else {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Invalid run_at %q — use 'prompt', 'HH:MM', or RFC3339.", runAtStr)), nil
		}
	}

	sc, err := s.schedStore.AddFull(session.AddOptions{
		SessionID:    resolvedID,
		SessionName:  sessionName,
		ScheduleName: scheduleName,
		Command:      command,
		RunAt:        runAt,
		CronExpr:     cronExpr,
	})
	if err != nil {
		return toolError("schedule_add", err), nil
	}
	runDesc := "on next input prompt"
	if !runAt.IsZero() {
		runDesc = "at " + runAt.Format("15:04:05")
	}
	label := sc.ID
	if scheduleName != "" {
		label = sc.ID + " (" + scheduleName + ")"
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Scheduled [%s]: %q → session %s %s.", label, command, sessID, runDesc)), nil
}

func (s *Server) handleScheduleList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.schedStore == nil {
		return toolErrorf("schedule_list", "Schedule store not available."), nil
	}
	pending := s.manager.ShownSchedules(s.schedStore.List("pending", "failed"))
	if len(pending) == 0 {
		return mcpsdk.NewToolResultText("No pending scheduled commands."), nil
	}
	var sb strings.Builder
	for _, sc := range pending {
		runDesc := "on next input prompt"
		if !sc.RunAt.IsZero() {
			runDesc = "at " + sc.RunAt.Format("15:04:05")
		}
		extra := ""
		if sc.SessionName != "" {
			extra += " name:" + sc.SessionName
		}
		if sc.CronExpr != "" {
			extra += " cron:" + sc.CronExpr
		}
		if sc.ScheduleName != "" {
			extra += " sched-name:" + sc.ScheduleName
		}
		fmt.Fprintf(&sb, "[%s] session:%s%s %s — %q\n", sc.ID, sc.SessionID, extra, runDesc, sc.Command)
		if sc.LastFireResult != "" || sc.RearmState != "" || sc.State == "failed" {
			fmt.Fprintf(&sb, "    %s\n", sc.RearmText())
		}
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}

func (s *Server) handleScheduleCancel(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.schedStore == nil {
		return toolErrorf("schedule_cancel", "Schedule store not available."), nil
	}
	id := req.GetString("id", "")
	name := req.GetString("name", "")
	if id == "" && name == "" {
		return toolErrorf("schedule_cancel", "id or name is required"), nil
	}
	if name != "" {
		n := s.schedStore.CancelByScheduleName(name)
		if n == 0 {
			return mcpsdk.NewToolResultText(fmt.Sprintf("No pending schedules found with name %q.", name)), nil
		}
		return mcpsdk.NewToolResultText(fmt.Sprintf("Cancelled %d scheduled command(s) named %q.", n, name)), nil
	}
	if err := s.schedStore.Cancel(id); err != nil {
		return toolError("schedule_cancel", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Scheduled command [%s] cancelled.", id)), nil
}

// handleScheduleSpawn schedules an ephemeral one-shot session spawn (GH#128).
func (s *Server) handleScheduleSpawn(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.schedStore == nil {
		return toolErrorf("schedule_spawn", "Schedule store not available."), nil
	}
	task := req.GetString("task", "")
	if task == "" {
		return toolErrorf("schedule_spawn", "task is required"), nil
	}

	cronExpr := req.GetString("cron_expr", "")
	if cronExpr != "" {
		if err := session.ValidateCron(cronExpr); err != nil {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Invalid cron_expr %q: %v", cronExpr, err)), nil
		}
	}

	runAtStr := req.GetString("run_at", "")
	var runAt time.Time
	if cronExpr != "" && runAtStr == "" {
		var err error
		runAt, err = session.CronNext(cronExpr, time.Now())
		if err != nil {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Cron next error: %v", err)), nil
		}
	} else if runAtStr != "" {
		if t, err := time.ParseInLocation("15:04", runAtStr, time.Local); err == nil {
			now := time.Now()
			runAt = time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, time.Local)
		} else if t, err := time.Parse(time.RFC3339, runAtStr); err == nil {
			runAt = t
		} else {
			return mcpsdk.NewToolResultText(fmt.Sprintf("Invalid run_at %q — use 'HH:MM' or RFC3339.", runAtStr)), nil
		}
	}

	oneShot := req.GetBool("one_shot", true) // default true for spawn
	ephemeral := req.GetBool("ephemeral", false)

	sc, err := s.schedStore.AddSpawn(session.AddSpawnOptions{
		Task:         task,
		ProjectDir:   req.GetString("project_dir", ""),
		Backend:      req.GetString("backend", ""),
		LLMRef:       req.GetString("llm_ref", ""),
		Model:        req.GetString("model", ""),
		Effort:       req.GetString("effort", ""),
		SessionName:  req.GetString("name", ""),
		ScheduleName: req.GetString("schedule_name", ""),
		CronExpr:     cronExpr,
		RunAt:        runAt,
		OneShot:      oneShot,
		Ephemeral:    ephemeral,
	})
	if err != nil {
		return toolError("schedule_spawn", err), nil
	}

	when := "immediately"
	if !sc.RunAt.IsZero() {
		when = "at " + sc.RunAt.Format("2006-01-02 15:04")
	}
	label := sc.ID
	if sc.ScheduleName != "" {
		label = sc.ID + " (" + sc.ScheduleName + ")"
	}
	extra := ""
	if cronExpr != "" {
		extra = fmt.Sprintf(" (recurring: %s)", cronExpr)
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Spawn scheduled [%s]: %q — fires %s%s.", label, task, when, extra)), nil
}

// ---- Pipeline tools --------------------------------------------------------

func (s *Server) toolPipelineStart() mcpsdk.Tool {
	return mcpsdk.NewTool("pipeline_start",
		mcpsdk.WithDescription("Start a pipeline of chained tasks. Tasks run in dependency order with parallelism. The model entry of session.llm_backend must allow the task use (the shell backend needs none), or the pipeline fails with the reason."),
		mcpsdk.WithString("spec",
			mcpsdk.Required(),
			mcpsdk.Description("Pipeline spec: 'task1 -> task2 -> task3'"),
		),
		mcpsdk.WithString("project_dir",
			mcpsdk.Description("Project directory (defaults to configured default)"),
		),
		mcpsdk.WithNumber("max_parallel",
			mcpsdk.Description("Max parallel tasks (default: 3)"),
		),
	)
}

func (s *Server) toolPipelineStatus() mcpsdk.Tool {
	return mcpsdk.NewTool("pipeline_status",
		mcpsdk.WithDescription("Get status of a pipeline by ID."),
		mcpsdk.WithString("id",
			mcpsdk.Required(),
			mcpsdk.Description("Pipeline ID"),
		),
	)
}

func (s *Server) toolPipelineCancel() mcpsdk.Tool {
	return mcpsdk.NewTool("pipeline_cancel",
		mcpsdk.WithDescription("Cancel a running pipeline."),
		mcpsdk.WithString("id",
			mcpsdk.Required(),
			mcpsdk.Description("Pipeline ID"),
		),
	)
}

func (s *Server) toolPipelineList() mcpsdk.Tool {
	return mcpsdk.NewTool("pipeline_list",
		mcpsdk.WithDescription("List all pipelines and their status."),
	)
}

func (s *Server) handlePipelineStart(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.pipelineAPI == nil {
		return toolErrorf("pipeline_start", "Pipeline system not available."), nil
	}
	spec := req.GetString("spec", "")
	if spec == "" {
		return toolErrorf("pipeline_start", "spec is required"), nil
	}
	projectDir := req.GetString("project_dir", "")
	maxParallel := req.GetInt("max_parallel", 3)
	id, err := s.pipelineAPI.StartPipeline(spec, projectDir, nil, maxParallel)
	if err != nil {
		return toolError("pipeline_start", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Pipeline started: %s", id)), nil
}

func (s *Server) handlePipelineStatus(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.pipelineAPI == nil {
		return toolErrorf("pipeline_status", "Pipeline system not available."), nil
	}
	id := req.GetString("id", "")
	if id == "" {
		return toolErrorf("pipeline_status", "id is required"), nil
	}
	return mcpsdk.NewToolResultText(s.pipelineAPI.GetStatus(id)), nil
}

func (s *Server) handlePipelineCancel(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.pipelineAPI == nil {
		return toolErrorf("pipeline_cancel", "Pipeline system not available."), nil
	}
	id := req.GetString("id", "")
	if id == "" {
		return toolErrorf("pipeline_cancel", "id is required"), nil
	}
	if err := s.pipelineAPI.Cancel(id); err != nil {
		return toolError("pipeline_cancel", err), nil
	}
	return mcpsdk.NewToolResultText(fmt.Sprintf("Pipeline %s cancelled.", id)), nil
}

func (s *Server) handlePipelineList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if s.pipelineAPI == nil {
		return toolErrorf("pipeline_list", "Pipeline system not available."), nil
	}
	return mcpsdk.NewToolResultText(s.pipelineAPI.ListAll()), nil
}

// BL349 — get_my_session_id

func (s *Server) toolGetMySessionID() mcpsdk.Tool {
	return mcpsdk.NewTool("get_my_session_id",
		mcpsdk.WithDescription("Discover the datawatch session ID of the calling Claude Code session. Returns the active channel-ready session. Useful for passing as caller_session_id to start_session or for lineage tracking. Supply hint to verify a known ID is still active."),
		mcpsdk.WithString("hint",
			mcpsdk.Description("Optional session ID (short or full) to verify. When supplied, the tool resolves it and returns it if active; error if not found."),
		),
		mcpsdk.WithReadOnlyHintAnnotation(true),
	)
}

func (s *Server) handleGetMySessionID(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	hint := req.GetString("hint", "")
	if hint != "" {
		sess, err := s.resolveSession(hint)
		if err != nil {
			return toolError("get_my_session_id", err), nil
		}
		if sess == nil {
			return toolErrorf("get_my_session_id", "session %q not found", hint), nil
		}
		return mcpsdk.NewToolResultText(fmt.Sprintf(
			"Session ID:   %s\nFull ID:      %s\nState:        %s\nName:         %s\n",
			sess.ID, sess.FullID, sess.State, sess.Name,
		)), nil
	}
	// No hint — find the channel-ready active session.
	all := s.manager.ListSessions()
	for _, sess := range all {
		if sess.ChannelReady && (sess.State == session.StateRunning || sess.State == session.StateWaitingInput) {
			return mcpsdk.NewToolResultText(fmt.Sprintf(
				"Session ID:   %s\nFull ID:      %s\nState:        %s\nName:         %s\n",
				sess.ID, sess.FullID, sess.State, sess.Name,
			)), nil
		}
	}
	return mcpsdk.NewToolResultText("No channel-ready active session found. Set the CLAUDE_SESSION_ID env var or pass hint=<id>."), nil
}

// BL463 — get_my_scope (self-scope + isolation surface; superset of BL349
// get_my_session_id). Answers "what is my scope?" from inside the calling
// session: identity, the MCP server name its channel was actually
// registered under (per-session user-scope name), the shared/global
// .mcp.json entry name, host-vs-container mode, project/tmux identity,
// channel readiness, and the set of every other session's MCP names — so
// a session can confirm its own name is distinct from every peer's (see
// docs/plans/2026-10-20-bl463-mcp-drop-findings.md and the BL467 race at
// docs/plans/2026-10-16-mcp-bridge-registration-race.md).

func (s *Server) toolGetMyScope() mcpsdk.Tool {
	return mcpsdk.NewTool("get_my_scope",
		mcpsdk.WithDescription("Describe the calling datawatch session's own scope: session id, full id, hostname, state, mode (host vs container/agent), project dir, tmux session, the MCP server name its channel is registered under, the shared/global .mcp.json entry name, channel readiness, and every other session with its own MCP server name, so you can confirm yours is distinct from all peers and never use one of theirs. Read-only superset of get_my_session_id."),
		mcpsdk.WithString("hint",
			mcpsdk.Description("Optional session id (short or full) to resolve as self. Without hint: resolves via the calling session's own in-band scope credential when available, else the channel-ready active session (same fallback as get_my_session_id).")),
		mcpsdk.WithReadOnlyHintAnnotation(true),
	)
}

func (s *Server) handleGetMyScope(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	all := s.manager.ListSessions()

	var sess *session.Session
	var resolvedVia string

	hint := req.GetString("hint", "")
	if hint != "" {
		cand, err := s.resolveSession(hint)
		if err != nil {
			return toolError("get_my_scope", err), nil
		}
		if cand == nil {
			return toolErrorf("get_my_scope", "session %q not found", hint), nil
		}
		sess, resolvedVia = cand, "hint"
	} else {
		// 1) In-band caller identity (HLLM-004: POST /api/mcp/call
		//    authenticated by a session token stashes the FullID on ctx) —
		//    authoritative when present.
		if callerID, ok := s.scopedCallerSessionID(ctx); ok {
			if cand, _ := s.resolveSession(callerID); cand != nil {
				sess, resolvedVia = cand, "caller-scope"
			}
		}
		// 2) Fallback — the same channel-ready/active rule as
		//    get_my_session_id and GET /api/sessions/self (flagged as such
		//    in resolved_via so the first-come ambiguity is visible, not
		//    silent — BL463/BL467).
		if sess == nil {
			for _, cand := range all {
				if cand.ChannelReady && (cand.State == session.StateRunning || cand.State == session.StateWaitingInput) {
					sess, resolvedVia = cand, "channel-ready-fallback"
					break
				}
			}
		}
	}

	if sess == nil {
		return toolErrorf("get_my_scope", "no self-scope resolved — pass hint=<session id>, or call from inside a session over its scoped channel."), nil
	}

	scope := channel.BuildSelfScope(sess, all)
	scope.ResolvedVia = resolvedVia
	out, err := json.MarshalIndent(scope, "", "  ")
	if err != nil {
		return toolError("get_my_scope", err), nil
	}
	return textOK(string(out)), nil
}

// BL350 — list_orphaned_sessions

func (s *Server) toolListOrphanedSessions() mcpsdk.Tool {
	return mcpsdk.NewTool("list_orphaned_sessions",
		mcpsdk.WithDescription("List sessions whose parent_id references a session that no longer exists in the store. These are children orphaned by parent death, eviction, or deletion."),
		mcpsdk.WithReadOnlyHintAnnotation(true),
	)
}

func (s *Server) handleListOrphanedSessions(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	all := s.manager.ListSessions()
	byFullID := make(map[string]bool, len(all))
	for _, sess := range all {
		byFullID[sess.FullID] = true
	}
	var orphans []*session.Session
	for _, sess := range all {
		if sess.ParentID != "" && !byFullID[sess.ParentID] {
			orphans = append(orphans, sess)
		}
	}
	if len(orphans) == 0 {
		return mcpsdk.NewToolResultText("No orphaned sessions found."), nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Orphaned sessions (%d) — parent no longer in store:\n\n", len(orphans))
	for _, sess := range orphans {
		fmt.Fprintf(&sb, "ID:        %s\n", sess.ID)
		if sess.Name != "" {
			fmt.Fprintf(&sb, "Name:      %s\n", sess.Name)
		}
		fmt.Fprintf(&sb, "State:     %s\n", sess.State)
		fmt.Fprintf(&sb, "ParentID:  %s (missing)\n", sess.ParentID)
		fmt.Fprintf(&sb, "Task:      %s\n", sess.Task)
		fmt.Fprintf(&sb, "Updated:   %s\n", sess.UpdatedAt.Format(time.RFC3339))
		sb.WriteString("\n")
	}
	return mcpsdk.NewToolResultText(sb.String()), nil
}
