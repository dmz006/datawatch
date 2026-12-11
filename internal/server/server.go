package server

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/dmz006/datawatch/internal/spendledger"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/acme"
	"github.com/dmz006/datawatch/internal/agents"
	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/apns"
	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/auth"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/council"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/devices"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/fingerprint"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/memory"
	"github.com/dmz006/datawatch/internal/messaging"
	"github.com/dmz006/datawatch/internal/metrics"
	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/plugins"
	"github.com/dmz006/datawatch/internal/profile"
	"github.com/dmz006/datawatch/internal/proxy"
	"github.com/dmz006/datawatch/internal/roles"
	"github.com/dmz006/datawatch/internal/secrets"
	"github.com/dmz006/datawatch/internal/server/multiserver"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/stats"
	"github.com/dmz006/datawatch/internal/supervisorloop"
	"github.com/dmz006/datawatch/internal/tagregistry"
	"github.com/dmz006/datawatch/internal/tlsutil"
	"github.com/dmz006/datawatch/internal/trace"
	"github.com/dmz006/datawatch/internal/websearch"
)

//go:embed web
var webFS embed.FS

// HTTPServer wraps the HTTP server and hub
type HTTPServer struct {
	cfg     *config.ServerConfig
	dataDir string
	hub     *Hub
	srv     *http.Server
	manager *session.Manager
	api     *Server
	// operations holds the operation definitions the daemon serves once it has what their handlers need.
	operations *ops.Registry
	// webSub (BL394 §6 iframe-embed follow-up) is the embedded PWA
	// filesystem, kept here so the proxy sandbox mux can serve /locales/
	// statically -- translations aren't peer-specific, so there's no
	// reason to proxy them (and no way to, anyway: a bare runtime
	// fetch('/locales/'+lang+'.json') in the proxied app.js is never
	// rewritten to carry a peer name, unlike the static href/src assets
	// rewritePWAContent does rewrite).
	webSub fs.FS

	// readyCh is closed once all TCP listeners are bound and the server
	// is ready to accept connections. Callers that need to wait for the
	// server before making requests (e.g. the Automata boot-resume
	// goroutine) can receive on ReadyCh().
	readyCh chan struct{}
}

// ReadyCh returns a channel that is closed once the server is ready to
// accept connections (all listeners bound). The channel is never nil.
func (s *HTTPServer) ReadyCh() <-chan struct{} {
	return s.readyCh
}

// isLoopbackRemote (v5.18.0) returns true when the request's
// RemoteAddr is a 127.0.0.0/8 / ::1 / ::ffff:127.0.0.0/8 address.
// Used by the dual-mode HTTP listener to bypass the HTTP→HTTPS
// redirect for the MCP channel bridge's loopback-only endpoints
// (the bridge can't follow the redirect through the daemon's
// self-signed TLS cert).
func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// redirectToTLSHandler (v5.18.0, extracted for testability) returns
// the HTTP-port handler that 307s every request to the HTTPS port —
// EXCEPT loopback requests to a small allow-list of paths that the
// daemon's own internal callers (MCP channel bridge, autonomous
// decomposer / verifier / executor / orchestrator guardrail loops)
// hit. Without the bypass these loopback POSTs would be 307'd to the
// HTTPS port, which serves a self-signed cert that the Go HTTP
// client refuses by default. See v5.18.0 release notes +
// redirect_bypass_test.go for the regression coverage.
//
// v5.26.8 — extended bypass to cover /api/ask + /api/sessions/* +
// /api/orchestrator/* + /api/autonomous/*. Operator-reported:
// autonomous PRD decompose was failing with x509 errors because the
// loopback decomposer hit the redirect chain. Same trust-boundary as
// channel: the request originates inside the daemon process.
//
// Each entry is matched as either an exact path (no trailing slash)
// or a prefix (trailing slash). The exact-match form is required so
// /api/asksomething doesn't accidentally bypass via "/api/ask"; the
// prefix form (e.g. /api/sessions/) matches sub-paths like
// /api/sessions/start. Tests in redirect_bypass_test.go cover both
// the bypass cases and the deny-overshoot cases.
var loopbackBypassPaths = []string{
	"/api/channel/",      // prefix
	"/api/ask",           // exact
	"/api/config",        // exact — MCP get_config; self-signed cert blocks HTTPS redirect
	"/api/sessions",      // exact (collection)
	"/api/sessions/",     // prefix (per-session sub-paths)
	"/api/orchestrator/", // prefix
	"/api/autonomous/",   // prefix
	"/api/mcp/",          // prefix — channel bridge dynamic proxy (tools list + call)
}

func loopbackPathBypassed(p string) bool {
	for _, entry := range loopbackBypassPaths {
		if strings.HasSuffix(entry, "/") {
			if strings.HasPrefix(p, entry) {
				return true
			}
		} else if p == entry {
			return true
		}
	}
	return false
}

func (s *HTTPServer) redirectToTLSHandler(tlsPort int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// BL397 — the ACME HTTP-01 challenge MUST be served in plaintext
		// on port 80, unredirected, for EVERY remote (not just loopback:
		// Let's Encrypt's validators connect from public IPs). Redirecting
		// it to the TLS port would send the validator to a self-signed
		// cert it can't trust — a chicken-and-egg failure that would
		// silently break every HTTP-01 order. This check is unconditional
		// (no isLoopbackRemote gate) on purpose.
		if strings.HasPrefix(r.URL.Path, acme.ChallengePathPrefix) {
			s.srv.Handler.ServeHTTP(w, r)
			return
		}
		if isLoopbackRemote(r.RemoteAddr) && loopbackPathBypassed(r.URL.Path) {
			s.srv.Handler.ServeHTTP(w, r)
			return
		}
		host := r.Host
		if colonIdx := strings.LastIndex(host, ":"); colonIdx > 0 {
			host = host[:colonIdx]
		}
		target := fmt.Sprintf("https://%s:%d%s", host, tlsPort, r.URL.RequestURI())
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	})
}

// Reload (BL17) is the public SIGHUP/api/reload entry-point;
// delegates to the underlying api Server.
func (h *HTTPServer) Reload() ReloadResult {
	if h.api == nil {
		return ReloadResult{Error: "api not initialised"}
	}
	return h.api.Reload()
}

// New creates a new HTTPServer
func New(cfg *config.ServerConfig, fullCfg *config.Config, cfgPath string, dataDir string, manager *session.Manager, hostname string, backends []string) *HTTPServer {
	hub := NewHub()
	api := NewServer(hub, manager, hostname, cfg.Token, backends, fullCfg, cfgPath)
	metrics.Register()

	webSub, _ := fs.Sub(webFS, "web")

	mux := http.NewServeMux()

	// Public routes (no auth)
	mux.HandleFunc("/api/health", api.handleHealth)
	mux.HandleFunc("/.well-known/unifiedpush", api.handleUnifiedPushDiscovery) // alpha.35 #38 — top-level path; not under /api/
	// BL397 — ACME HTTP-01 challenge path. Registered unconditionally so
	// the route exists even if SetACMEManager is called after this mux is
	// built (matches restartFn's late-binding pattern); dispatches to the
	// live acmeManager at request time, 404s when ACME isn't enabled.
	mux.HandleFunc(acme.ChallengePathPrefix, func(w http.ResponseWriter, r *http.Request) {
		if api.acmeManager == nil {
			http.NotFound(w, r)
			return
		}
		api.acmeManager.ChallengeHandler().ServeHTTP(w, r)
	})
	mux.HandleFunc("/healthz", api.handleHealthz)
	mux.HandleFunc("/readyz", api.handleReadyz)
	// F10 sprint 3: bootstrap is unauthenticated because the worker
	// doesn't have the bearer token at startup. Security comes from
	// the single-use bootstrap token minted at spawn time.
	mux.HandleFunc("/api/agents/bootstrap", api.handleAgentBootstrap)
	mux.HandleFunc("/api/agents/ca.pem", api.handleAgentCAPEM)
	// BL242 Phase 5c — agent runtime secret access. Pre-auth: auth is
	// the per-agent SecretsToken delivered in the bootstrap response.
	mux.HandleFunc("/api/agents/secrets/", api.handleAgentSecretsGet)
	// BL407 Phase 0 (B114) — same pre-auth shape as the two routes
	// above: auth is the per-agent ResultToken delivered in the
	// bootstrap response, not an operator API token the worker was
	// never given.
	mux.HandleFunc("/api/agents/report", api.handleAgentReport)
	mux.HandleFunc("/api/external/secrets/", api.handleExternalSecretsGet) // GH#203
	mux.Handle("/metrics", metrics.Handler())

	// Docs routes (no auth required, served directly)
	mux.HandleFunc("/api/docs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api-docs.html", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		f, err := webSub.Open("openapi.yaml")
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer f.Close() //nolint:errcheck
		io.Copy(w, f)   //nolint:errcheck
	})

	// Authenticated API routes
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/sessions", api.handleSessions)
	apiMux.HandleFunc("/api/output", api.handleSessionOutput)
	apiMux.HandleFunc("/api/command", api.handleCommand)
	apiMux.HandleFunc("/api/info", api.handleInfo)
	apiMux.HandleFunc("/api/backends", api.handleBackends)
	apiMux.HandleFunc("/api/files", api.handleFiles)
	apiMux.HandleFunc("/api/files/download", api.handleFilesDownload)
	apiMux.HandleFunc("/api/auth/nonce", api.handleAuthNonce)          // SEC-006
	apiMux.HandleFunc("/api/auth/rotate-token", api.handleRotateToken) // SEC-016
	// BL333 — federated file service sub-routes.
	apiMux.HandleFunc("/api/files/peers/", api.handleFilesPeer)
	apiMux.HandleFunc("/api/files/discussions/", api.handleFilesDiscussion)
	apiMux.HandleFunc("/api/files/meta", api.handleFilesMeta)
	apiMux.HandleFunc("/api/files/upload", api.handleFilesJSONUpload)
	apiMux.HandleFunc("/api/sessions/timeline", api.handleSessionTimeline)
	apiMux.HandleFunc("/api/sessions/rename", api.handleRenameSession)
	apiMux.HandleFunc("/api/sessions/tags", api.handleSessionTags) // session tags
	apiMux.HandleFunc("/api/sessions/bind", api.handleBindSessionAgent)
	apiMux.HandleFunc("/api/sessions/kill", api.handleKillSession)
	apiMux.HandleFunc("/api/sessions/delete", api.handleDeleteSession)
	apiMux.HandleFunc("/api/sessions/start", api.handleStartSession)
	apiMux.HandleFunc("/api/sessions/restart", api.handleRestartSession)
	apiMux.HandleFunc("/api/sessions/send", api.handleSessionSend)
	apiMux.HandleFunc("/api/sessions/state", api.handleSetSessionState)
	apiMux.HandleFunc("/api/sessions/set_llm_ref", api.handleSetSessionLLMRef)
	apiMux.HandleFunc("/api/sessions/set_priority", api.handleSetSessionPriority)
	apiMux.HandleFunc("/api/sessions/response", api.handleSessionResponse)
	apiMux.HandleFunc("/api/sessions/prompt", api.handleSessionPrompt)
	apiMux.HandleFunc("/api/sessions/reconcile", api.handleSessionReconcile) // BL93
	apiMux.HandleFunc("/api/sessions/import", api.handleSessionImport)       // BL94
	// Response summarizer endpoints — path contains session ID as segment.
	// Registered before the catch-all /api/sessions/ so the exact suffix wins.
	apiMux.HandleFunc("/api/sessions/", api.handleSessionSubpath) // catch-all for /{id}/last-summary + /{id}/summarize
	apiMux.HandleFunc("/api/link/start", api.handleLinkStart)
	apiMux.HandleFunc("/api/link/stream", api.handleLinkStream)
	// v5.27.9 (BL213, datawatch#31) — mobile companion BL21 spec
	// names the SSE stream `/api/link/qr`. Alias to handleLinkStream
	// (same event-stream contract) so both old PWA + new mobile
	// flows resolve.
	apiMux.HandleFunc("/api/link/qr", api.handleLinkStream)
	apiMux.HandleFunc("/api/link/status", api.handleLinkStatus)
	// v5.27.9 — DELETE /api/link/{deviceId}. Catch-all on the
	// /api/link/ prefix, dispatched in the handler when the trailing
	// path segment is a device id. Other /api/link/* paths
	// (start, stream, qr, status) are registered first so they win.
	apiMux.HandleFunc("/api/link/", api.handleLinkUnlink)
	apiMux.HandleFunc("/api/config", api.handleConfig)
	// git.hosts readiness: list every host, and run the connection test for one.
	apiMux.HandleFunc(gitHostsPath, api.handleGitHosts)
	apiMux.HandleFunc(gitHostStatsPath, api.handleGitHostStats)
	apiMux.HandleFunc(gitHostsPath+"/", api.handleGitHostAction)
	// F10 sprint 2 — Project + Cluster profile CRUD + smoke.
	// Trailing slashes let the handler parse {name}[/smoke] subpaths.
	apiMux.HandleFunc("/api/profiles/projects", api.handleProjectProfiles)
	apiMux.HandleFunc("/api/profiles/projects/", api.handleProjectProfiles)
	apiMux.HandleFunc("/api/profiles/clusters", api.handleClusterProfiles)
	apiMux.HandleFunc("/api/profiles/clusters/", api.handleClusterProfiles)

	// Shared usage-calculator readings series (keeper/peer federation, decision 8).
	apiMux.HandleFunc("/api/usage/readings", api.handleUsageReadings)
	apiMux.HandleFunc("/api/usage/readings/", api.handleUsageReadingDelete)
	apiMux.HandleFunc("/api/usage/extra-credit", api.handleUsageExtraCredit)
	apiMux.HandleFunc("/api/usage/advice", api.handleUsageAdvice)
	apiMux.HandleFunc("/api/usage/autolanes", api.handleUsageAutoLanes)
	apiMux.HandleFunc("/api/acceptance", api.handleAcceptance)
	apiMux.HandleFunc("/api/acceptance/edit", api.handleAcceptanceEdit)
	apiMux.HandleFunc("/api/acceptance/confirm", api.handleAcceptanceConfirm)
	apiMux.HandleFunc("/api/acceptance/accept", api.handleAcceptanceAccept)
	apiMux.HandleFunc("/api/acceptance/report", api.handleAcceptanceReport)
	apiMux.HandleFunc("/api/acceptance/catalog", api.handleAcceptanceCatalog)
	operations := &ops.Registry{}
	apiMux.HandleFunc("/api/pause", api.opsRoute(operations, "/api/pause", api.handlePause))
	apiMux.HandleFunc("/api/pause/resume", api.handlePauseResume)
	apiMux.HandleFunc("/api/delivery", api.handleDelivery)
	apiMux.HandleFunc("/api/delivery/check", api.handleDeliveryCheck)
	apiMux.HandleFunc("/api/delivery/ack", api.handleDeliveryAck)
	apiMux.HandleFunc("/api/delivery/accept", api.handleDeliveryAccept)
	apiMux.HandleFunc("/api/delivery/drop", api.handleDeliveryDrop)
	apiMux.HandleFunc("/api/delivery/test-message", api.handleDeliveryTestMessage)
	apiMux.HandleFunc("/api/usage/burn-guard", api.handleBurnGuardStatus)
	apiMux.HandleFunc("/api/usage/burn-guard/run", api.handleBurnGuardRun)
	apiMux.HandleFunc("/api/usage/burn-guard/config", api.handleBurnGuardConfig)
	apiMux.HandleFunc("/api/usage/remaining-work", api.handleUsageRemainingWork)

	// Dashboard series cards: hourly lane utilization, throughput forecast, verifier health.
	api.registerDashboardSeriesRoutes(apiMux)
	api.registerDashboardSeriesMoreRoutes(apiMux)

	// F10 sprint 3 — agent lifecycle routes.
	apiMux.HandleFunc("/api/agents/audit", api.handleAgentAudit)     // BL107
	apiMux.HandleFunc("/api/agents/peer/send", api.handlePeerSend)   // BL104
	apiMux.HandleFunc("/api/agents/peer/inbox", api.handlePeerInbox) // BL104 (registered before catch-all)
	apiMux.HandleFunc("/api/agents", api.handleAgents)
	apiMux.HandleFunc("/api/agents/", api.handleAgents)
	// Bootstrap is the only unauthenticated path; registered on the
	// public (pre-auth) mux below.
	// BL312 S1 — multi-server CRUD registry. The new handler falls back
	// to the legacy static-list when the store is nil (store is wired
	// from main.go after init). /api/servers/health is kept for the
	// circuit-breaker view; /api/servers/ catch-all handles CRUD + test.
	apiMux.HandleFunc("/api/servers", api.handleBL312Servers)
	apiMux.HandleFunc("/api/servers/health", api.handleServerHealth)
	apiMux.HandleFunc("/api/servers/", api.handleBL312Servers)
	apiMux.HandleFunc("/api/proxy/llm/", api.handleProxyLLM)                            // BL320 — inference proxy endpoint
	apiMux.HandleFunc("/api/proxy/comm/", api.handleCommProxySend)                      // BL102
	apiMux.HandleFunc("/api/devices/register", api.handleDevicesRegister)               // issue #1
	apiMux.HandleFunc("/api/devices", api.handleDevicesList)                            // issue #1 (list)
	apiMux.HandleFunc("/api/devices/", api.handleDevicesList)                           // issue #1 (delete by id)
	apiMux.HandleFunc("/api/voice/transcribe", api.handleVoiceTranscribe)               // issue #2
	apiMux.HandleFunc("/api/whisper/transcribe", api.handleVoiceTranscribe)             // issue #113 alias
	apiMux.HandleFunc("/api/voice/test", api.handleVoiceTest)                           // BL289 — Settings test button
	apiMux.HandleFunc("/api/vision/describe", api.handleVisionDescribe)                 // BL368
	apiMux.HandleFunc("/api/summarizer/test", api.handleSummarizerTest)                 // v8.9.5 — settings health check
	apiMux.HandleFunc("/api/federation/sessions", api.handleFederationSessions)         // issue #3
	apiMux.HandleFunc("/api/federation/peers", api.handleFederationPeers)               // BL316 S1
	apiMux.HandleFunc("/api/federation/peers/", api.handleFederationPeers)              // BL316 S1
	apiMux.HandleFunc("/api/federation/groups", api.handleFederationGroups)             // BL316 S1
	apiMux.HandleFunc("/api/federation/groups/", api.handleFederationGroups)            // BL316 S1
	apiMux.HandleFunc("/api/federation/fingerprints", api.handleFederationFingerprints) // fingerprint exchange
	apiMux.HandleFunc("/api/federation/fingerprint-matches", api.handleFingerprintMatches)
	apiMux.HandleFunc("/api/federation/fingerprint-matches/", api.handleFingerprintMatchDecision)
	apiMux.HandleFunc("/api/analytics", api.handleAnalytics)                                         // BL12
	apiMux.HandleFunc("/api/dashboard/layout", api.handleDashboardLayout)                            // BL303 card layout
	apiMux.HandleFunc("/api/dashboard/cards", api.handleDashboardCards)                              // #57 card CRUD (list + add)
	apiMux.HandleFunc("/api/dashboard/cards/", api.handleDashboardCards)                             // #57 card CRUD (get/update/delete by id)
	apiMux.HandleFunc("/api/dashboard/console", api.handleDashboardConsole)                          // operator console one-glance summary
	apiMux.HandleFunc("/api/dashboard/arc", api.handleDashboardArc)                                  // arc summary: stages, lanes, plan usage
	apiMux.HandleFunc("/api/dashboard/work-map", api.handleWorkMap)                                  // work map graph data (nodes + edges + running)
	apiMux.HandleFunc("/api/dashboard/lane-pulse", api.handleDashboardLanePulse)                     // lane pulse: busy, idle and waiting per lane and node, usage burn in points
	apiMux.HandleFunc("/api/smoke/progress", api.handleSmokeProgress)                                // BL303 smoke progress (list)
	apiMux.HandleFunc("/api/smoke/progress/", api.handleSmokeProgress)                               // BL303 (detail + delete with sub-paths)
	apiMux.HandleFunc("/api/smoke/forward-url", api.handleSmokeForwardURL)                           // #54 cross-instance forward config
	apiMux.HandleFunc("/api/dashboard/smoke-progress", api.handleSmokeProgress)                      // #57 dashboard alias (POST/PUT write)
	apiMux.HandleFunc("/api/dashboard/smoke-progress/", api.handleSmokeProgress)                     // #57 dashboard alias (sub-paths)
	apiMux.HandleFunc("/api/dashboard/smoke-runs", api.handleSmokeProgress)                          // #57 dashboard alias (GET list)
	apiMux.HandleFunc("/api/dashboard/smoke-runs/", api.handleSmokeProgress)                         // #57 dashboard alias (detail + DELETE)
	apiMux.HandleFunc("/api/diagnose", api.handleDiagnose)                                           // BL37
	apiMux.HandleFunc("/api/reload", api.handleReload)                                               // BL17
	apiMux.HandleFunc("/api/ask", api.handleAsk)                                                     // BL34
	apiMux.HandleFunc("/api/project/summary", api.handleProjectSummary)                              // BL35
	apiMux.HandleFunc("/api/projects", api.handleProjects)                                           // BL27
	apiMux.HandleFunc("/api/projects/", api.handleProjects)                                          // BL27 (with name)
	apiMux.HandleFunc("GET /api/projects/{name}/rollup", api.handleProjectRollup)                    // project roll-up: arcs, Automata, tasks, points, throughput
	apiMux.HandleFunc("GET /api/projects/{name}/plans", api.handleProjectPlans)                      // plans read API: plans in order with progress, points, next marker; Backlog group
	apiMux.HandleFunc("GET /api/projects/{name}/overview-summary", api.handleProjectOverviewSummary) // overview: header, progress, active plan lines, counts
	apiMux.HandleFunc("GET /api/projects/{name}/arcs", api.handleProjectArcs)                        // deprecated alias: roll-up arcs plus plans
	apiMux.HandleFunc("GET /api/plans/{ref}/automata", api.handlePlanAutomata)                       // plans read API: a plan's Automata in run order
	apiMux.HandleFunc("GET "+plansRollupPath, api.handlePlansRollupGet)                              // plans roll-up: preview what the roll-up would change
	apiMux.HandleFunc("POST "+plansRollupPath, api.handlePlansRollupPost)                            // plans roll-up: apply it (dry_run previews)
	apiMux.HandleFunc("POST /api/plans", api.handlePlanCreate)                                       // plans write API: create a plan
	apiMux.HandleFunc("PATCH /api/plans/{ref}", api.handlePlanEdit)                                  // plans write API: rename a plan and/or edit its goal
	apiMux.HandleFunc("PUT /api/plans/order", api.handlePlansOrder)                                  // plans write API: set the plan priority order
	apiMux.HandleFunc("PUT /api/plans/{ref}/automata/order", api.handlePlanAutomataOrder)            // plans write API: set the order of a plan's Automata
	apiMux.HandleFunc("POST /api/plans/{ref}/attach", api.handlePlanAttach)                          // plans write API: attach an Automaton, Automation or finding
	apiMux.HandleFunc("POST /api/plans/{ref}/detach", api.handlePlanDetach)                          // plans write API: detach one of them
	apiMux.HandleFunc("GET /api/plans/{ref}/themes", api.handlePlanThemesGet)                        // release plans API: a plan's themes and unplaced items
	apiMux.HandleFunc("PUT /api/plans/{ref}/themes", api.handlePlanThemesPut)                        // release plans API: set the whole theme layout
	apiMux.HandleFunc("POST /api/plans/{ref}/themes", api.handlePlanThemesAction)                    // release plans API: theme create, rename, delete, place, unplace, reorder
	apiMux.HandleFunc("POST /api/plans/{ref}/archive", api.handlePlanArchive)                        // release plans API: archive a plan (nothing is deleted)
	apiMux.HandleFunc("POST /api/plans/{ref}/restore", api.handlePlanRestore)                        // release plans API: clear the archive mark
	apiMux.HandleFunc("GET /api/plans/unattributed", api.handlePlansUnattributed)                    // release plans API: Automata no release plan holds, with suggestions
	apiMux.HandleFunc("GET /api/plans/{ref}/tasks", api.handlePlanTasks)                             // plans read API: a plan's tasks (on expand)
	apiMux.HandleFunc("GET /api/projects/{name}/history", api.handleProjectHistory)                  // project history: finished/archived Automata, daily progress, Gantt rows
	apiMux.HandleFunc("GET /api/projects/{name}/timeline", api.handleProjectTimeline)                // project timeline: first/last per arc, Automaton and task, one level at a time
	apiMux.HandleFunc("/api/sessions/stale", api.handleSessionsStale)                                // BL40
	apiMux.HandleFunc("/api/cooldown", api.handleCooldown)                                           // BL30
	apiMux.HandleFunc("/api/usage-backoff", api.handleUsageBackoff)                                  // BL428 Phase 4
	apiMux.HandleFunc("/api/usage-backoff/recheck", api.handleUsageBackoffRecheck)                   // pattern-drift guard
	apiMux.HandleFunc("/api/budget", api.handleBudget)                                               // per-LLM dollar budgets
	apiMux.HandleFunc("/api/budget/usage", api.handleBudgetUsage)                                    // this daemon's own spend only
	apiMux.HandleFunc("/api/audit", api.handleAudit)                                                 // BL9
	apiMux.HandleFunc("/api/audit/access", api.handleAuditAccess)                                    // GH#201
	apiMux.HandleFunc("/api/audit/self-config", api.handleSelfConfigAudit)                           // BL412 (self-config audit view)
	apiMux.HandleFunc("/api/secrets/service-tokens", api.handleSecretServiceTokens)                  // GH#203 (list + mint)
	apiMux.HandleFunc("/api/secrets/service-tokens/", api.handleSecretServiceTokens)                 // GH#203 (revoke by name)
	apiMux.HandleFunc("/api/secrets/", api.handleSecrets)                                            // BL242
	apiMux.HandleFunc("/api/secrets", api.handleSecrets)                                             // BL242 (list + create)
	apiMux.HandleFunc("/api/docs/", api.handleDocs)                                                  // BL274 (v6.16.0)
	apiMux.HandleFunc("/api/docs", api.handleDocs)                                                   // BL274
	apiMux.HandleFunc("/api/packs", api.handlePacks)                                                 // installable packs
	apiMux.HandleFunc("/api/packs/", api.handlePacks)                                                // installable packs (sub-paths)
	apiMux.HandleFunc("/api/skills/registries", api.handleSkillsRegistries)                          // BL255
	apiMux.HandleFunc("/api/skills/registries/", api.handleSkillsRegistries)                         // BL255
	apiMux.HandleFunc("/api/skills", api.handleSkills)                                               // BL255 (synced list)
	apiMux.HandleFunc("/api/skills/", api.handleSkills)                                              // BL255 (synced get + content)
	apiMux.HandleFunc("/api/identity", api.handleIdentity)                                           // BL257 P1 v6.8.0 (GET/PUT/PATCH)
	apiMux.HandleFunc("/api/identity/backups", api.handleIdentityBackups)                            // identity backups (GET)
	apiMux.HandleFunc("/api/identity/restore", api.handleIdentityRestore)                            // identity restore (POST)
	apiMux.HandleFunc("/api/identity/reset", api.handleIdentityReset)                                // identity explicit clear (POST)
	apiMux.HandleFunc("/api/algorithm", api.handleAlgorithm)                                         // BL258 v6.9.0 (list)
	apiMux.HandleFunc("/api/algorithm/", api.handleAlgorithm)                                        // BL258 v6.9.0 (per-session + actions)
	apiMux.HandleFunc("/api/evals", api.handleEvalsCompat)                                           // #42 compat: GET → { runs:[{id,name,status,score,created_at}] }
	apiMux.HandleFunc("/api/evals/suites", api.handleEvalsSuites)                                    // BL259 P1 v6.10.0
	apiMux.HandleFunc("/api/evals/run", api.handleEvalsRun)                                          // BL259 P1 v6.10.0
	apiMux.HandleFunc("/api/evals/runs", api.handleEvalsRuns)                                        // BL259 P1 v6.10.0
	apiMux.HandleFunc("/api/evals/runs/", api.handleEvalsRuns)                                       // BL259 P1 v6.10.0
	apiMux.HandleFunc("/api/council/personas", api.handleCouncilPersonas)                            // BL260 v6.11.0
	apiMux.HandleFunc("/api/council/personas/refine-step", api.handleCouncilPersonaRefineStep)       // GH#159
	apiMux.HandleFunc("/api/council/personas/", api.handleCouncilPersonas)                           // v6.12.4 — /name + /name/restore
	apiMux.HandleFunc("/api/council/run", api.handleCouncilRun)                                      // BL260 v6.11.0
	apiMux.HandleFunc("/api/council/runs", api.handleCouncilRuns)                                    // BL260 v6.11.0
	apiMux.HandleFunc("/api/council/runs/", api.handleCouncilRuns)                                   // BL260 v6.11.0
	apiMux.HandleFunc("/api/council/config", api.handleCouncilConfig)                                // BL297 v6.22.4 — runtime config knob
	apiMux.HandleFunc("/api/compute/served-models", api.handleServedModels)                          // models each compute node serves, with an optional model check
	apiMux.HandleFunc("/api/compute/nodes", api.handleComputeNodes)                                  // v7.0.0 S1 — ComputeNode registry CRUD
	apiMux.HandleFunc("/api/compute/nodes/", api.handleComputeNodes)                                 // v7.0.0 S1 — /name + /name/health + /name/detail
	apiMux.HandleFunc("/api/compute/placements", api.handleComputePlacements)                        // missing-model placement asks — pending list
	apiMux.HandleFunc("/api/compute/placements/", api.handleComputePlacementAskDecision)             // missing-model placement asks — /<id>/approve|deny
	apiMux.HandleFunc("/api/llms", api.handleLLMs)                                                   // v7.0.0 S2 — LLM registry CRUD
	apiMux.HandleFunc("/api/llms/", api.handleLLMs)                                                  // v7.0.0 S2 — /name + /name/test
	apiMux.HandleFunc("/api/llm-roles", api.handleLLMRoles)                                          // workload role table + contention warnings
	apiMux.HandleFunc("/api/memory/scopes/", api.handleMemoryScopes)                                 // v7.0.0 S5 — recall/borrow/seed/promote
	apiMux.HandleFunc("/api/memory/discussion", api.handleDiscussionScopeList)                       // BL332 T42a — discussion scope list
	apiMux.HandleFunc("/api/memory/discussion/", api.handleDiscussionScope)                          // BL332 T42a — discussion scope CRUD + WAL
	apiMux.HandleFunc("/api/migration/status", api.handleMigrationStatus)                            // v7.0.0-alpha.15 #229 — surface auto-migration result for one-time PWA toast
	apiMux.HandleFunc("/api/migration/compute-kinds", api.handleMigrationComputeKinds)               // v7.0.0-alpha.23 — list deprecated-Kind ComputeNodes
	apiMux.HandleFunc("/api/migration/compute-kinds/", api.handleMigrationComputeKindsUpdate)        // v7.0.0-alpha.23 — PUT one Node's new Kind
	apiMux.HandleFunc("/api/tailscale/status", api.handleTailscaleStatus)                            // BL243
	apiMux.HandleFunc("/api/tailscale/nodes", api.handleTailscaleNodes)                              // BL243
	apiMux.HandleFunc("/api/tailscale/acl/push", api.handleTailscaleACLPush)                         // BL243
	apiMux.HandleFunc("/api/tailscale/acl/generate", api.handleTailscaleACLGenerate)                 // BL243 Phase 3
	apiMux.HandleFunc("/api/tailscale/auth/key", api.handleTailscaleAuthKey)                         // BL243 Phase 2
	apiMux.HandleFunc("/api/cost", api.handleCostSummary)                                            // BL6
	apiMux.HandleFunc("/api/cost/aggregated", api.handleAggregatedCost)                              // BL317 — Dashboard "all servers" mode
	apiMux.HandleFunc("/api/cost/usage", api.handleCostUsage)                                        // BL6
	apiMux.HandleFunc("/api/cost/rates", api.handleCostRates)                                        // BL6 — operator override
	apiMux.HandleFunc("/api/cost/report", api.handleCostReport)                                      // cost report engine (internal/costreport)
	apiMux.HandleFunc("/api/cost/series", api.handleCostSeries)                                      // cost report time series: tokens and per-unit money by hour or day
	apiMux.HandleFunc("/api/cost/tool-usage", api.handleCostToolUsage)                               // cost report outcomes: tool-call counts over time by Automaton, project or model
	apiMux.HandleFunc("/api/cost/failures", api.handleCostFailures)                                  // cost report outcomes: failed attempts and retries per category and week
	apiMux.HandleFunc("/api/trace/session/", api.handleTraceSession)                                 // trace: one session's events + roll-up
	apiMux.HandleFunc("/api/trace/automaton/", api.handleTraceAutomaton)                             // trace: an Automaton's events + roll-up
	apiMux.HandleFunc("/api/trace/rollup", api.handleTraceRollup)                                    // trace: roll-ups by dimension
	apiMux.HandleFunc("/api/trace/coverage", api.handleTraceCoverage)                                // trace: per-session / per-backend coverage
	apiMux.HandleFunc("/api/trace/stats", api.handleTraceStats)                                      // trace: store totals + write counters
	// Sprint S4 (v3.8.0) — messaging + UI polish.
	apiMux.HandleFunc("/api/splash/logo", api.handleSplashLogo)        // BL69
	apiMux.HandleFunc("/api/splash/info", api.handleSplashInfo)        // BL69
	apiMux.HandleFunc("/api/assist", api.handleAssist)                 // BL42
	apiMux.HandleFunc("/api/device-aliases", api.handleDeviceAliases)  // BL31
	apiMux.HandleFunc("/api/device-aliases/", api.handleDeviceAliases) // BL31 (with name)
	// Sprint S5 (v3.9.0).
	apiMux.HandleFunc("/api/routing-rules", api.handleRoutingRules)          // BL20
	apiMux.HandleFunc("/api/routing-rules/test", api.handleRoutingRulesTest) // BL20
	// Sprint S6 (v3.10.0) — BL24+BL25 autonomous PRD decomposition.
	apiMux.HandleFunc("/api/autonomous/config", api.handleAutonomousConfig)
	apiMux.HandleFunc("/api/autonomous/status", api.handleAutonomousStatus)
	apiMux.HandleFunc("/api/autonomous/generated-artefacts", api.handleGeneratedArtefacts)
	apiMux.HandleFunc("/api/autonomous/prds/aggregated", api.handleAggregatedPRDs) // BL312 S5
	apiMux.HandleFunc("/api/autonomous/prds", api.handleAutonomousPRDs)
	apiMux.HandleFunc("/api/autonomous/prds/", api.handleAutonomousPRDs)
	apiMux.HandleFunc("/api/autonomous/learnings", api.handleAutonomousLearnings)
	// BL221 (v6.2.0) — dedicated template endpoints.
	apiMux.HandleFunc("/api/autonomous/templates", api.handleAutonomousTemplates)
	apiMux.HandleFunc("/api/autonomous/templates/", api.handleAutonomousTemplates)
	// BL221 (v6.2.0) Phase 3 — scan config endpoint.
	apiMux.HandleFunc("/api/autonomous/scan/config", api.handleAutonomousScanConfig)
	// decompose-lint — config read/replace + per-PRD stored record / dry run.
	apiMux.HandleFunc("/api/autonomous/decompose-lint/config", api.handleAutonomousDecomposeLintConfig)
	apiMux.HandleFunc("/api/autonomous/prds/{id}/decompose-lint", api.handleAutonomousDecomposeLintPRD)
	// One page of one Automaton's task rows (never part of the list).
	apiMux.HandleFunc("/api/autonomous/prds/{id}/tasks", api.handlePRDTasks)
	apiMux.HandleFunc("/api/autonomous/prds/{id}/archive", api.handlePRDArchive)
	apiMux.HandleFunc("/api/autonomous/archive", api.handleAutonomousArchive)
	// Planning routing: config, test and scorecard.
	apiMux.HandleFunc("/api/autonomous/planning-routing", api.handleAutonomousPlanningRouting)
	apiMux.HandleFunc("/api/autonomous/planning-routing/test", api.handleAutonomousPlanningRoutingTest)
	apiMux.HandleFunc("/api/autonomous/planning-routing/scorecard", api.handleAutonomousPlanningScorecard)
	// Task routing: table, profiles, per-Automaton read and dry run.
	apiMux.HandleFunc("/api/autonomous/task-routing", api.handleTaskRouting)
	apiMux.HandleFunc("/api/autonomous/task-routing/profiles", api.handleTaskRoutingProfiles)
	apiMux.HandleFunc("/api/autonomous/task-routing/profiles/import", api.handleTaskRoutingProfileImport)
	apiMux.HandleFunc("/api/autonomous/task-routing/profiles/{name}", api.handleTaskRoutingProfile)
	apiMux.HandleFunc("/api/autonomous/task-routing/profiles/{name}/export", api.handleTaskRoutingProfileExport)
	apiMux.HandleFunc("/api/autonomous/task-routing/active-profile", api.handleTaskRoutingActiveProfile)
	apiMux.HandleFunc("/api/autonomous/prds/{id}/task-routing", api.handleAutomatonTaskRouting)
	apiMux.HandleFunc("/api/autonomous/prds/{id}/task-routing/dry-run", api.handleAutomatonTaskRouting)
	// BL221 (v6.2.0) Phase 4 — type registry endpoint.
	apiMux.HandleFunc("/api/autonomous/types", api.handleAutonomousTypes)
	// Tag registry endpoints.
	apiMux.HandleFunc("/api/autonomous/tags", api.handleAutonomousTags)
	apiMux.HandleFunc("/api/autonomous/tags/", api.handleAutonomousTags)
	// Tag sweep: apply the in-force tag settings to everything that already
	// exists (POST, dry_run optional) — re-derives the owned sessions'
	// and records' system tags from their stored facts.
	apiMux.HandleFunc("/api/autonomous/tags/sweep", api.handleTagSweep)
	apiMux.HandleFunc("/api/autonomous/tags/sweep/", api.handleTagSweep)
	// Tag repair: plan, or with dry_run=false make, the repair of tag IDs
	// that have no record.
	apiMux.HandleFunc("/api/autonomous/tags/repair", api.handleTagRepair)
	// Shared tag registry: the keeper snapshot, forwarded peer writes and the
	// merge-note dismissal. The exact paths win over the /tags/ subtree above.
	apiMux.HandleFunc("/api/autonomous/tags/registry", api.handleTagRegistrySnapshot)
	apiMux.HandleFunc("/api/autonomous/tags/registry/write", api.handleTagRegistryWrite)
	apiMux.HandleFunc("/api/autonomous/tags/registry/notes/", api.handleTagRegistryNotes)
	apiMux.HandleFunc("/api/autonomous/attention", api.handleAutonomousAttention)
	// Standard task listing: GET /api/autonomous/standard-tasks[?project=…].
	apiMux.HandleFunc("/api/autonomous/standard-tasks", api.handleAutonomousStandardTasks)
	// Cancelled-to-Completed migration: POST /api/autonomous/completed/migrate
	// [?dry_run=&limit=&id=].
	apiMux.HandleFunc("/api/autonomous/completed/migrate", api.handleAutonomousCompletedMigrate)
	// Operator hold: GET /api/autonomous/held (the held group) and
	// POST /api/autonomous/held/migrate {dry_run,ids,reason,condition,until,actor}.
	apiMux.HandleFunc("/api/autonomous/held", api.handleAutonomousHeld)
	apiMux.HandleFunc("/api/autonomous/held/migrate", api.handleAutonomousHeldMigrate)
	// Shipped-state backfill: POST /api/autonomous/shipped/backfill
	// [?dry_run=true] — one pass over the base repository's main branch.
	apiMux.HandleFunc("/api/autonomous/shipped/backfill", api.handleAutonomousShippedBackfill)
	// Closed work: GET /api/autonomous/outcome-check (the standing check) and
	// POST (run it now); POST /api/autonomous/deploy/record (deploy record).
	apiMux.HandleFunc("/api/autonomous/outcome-check", api.handleOutcomeCheck)
	apiMux.HandleFunc("/api/autonomous/deploy/record", api.handleDeployRecord)
	// Project link backfill: GET latest report, POST {"apply":bool}.
	apiMux.HandleFunc("/api/autonomous/project-link-backfill", api.handleAutonomousProjectLinkBackfill)
	// Shipped-state read: GET /api/autonomous/shipped/counts — the per-state
	// count pair (PRD + Automation buckets) under the in-force
	// autonomous.shipped settings; shipped is a status-like bucket only while
	// enabled + count_separately hold, and never moves a stored status.
	apiMux.HandleFunc("/api/autonomous/shipped/counts", api.handleAutonomousShippedCounts)
	// Defect queue: intake, open batches, split-out, tiny-fix check.
	apiMux.HandleFunc("/api/autonomous/defects/intake", api.handleDefectIntake)
	apiMux.HandleFunc("/api/autonomous/defects/batches", api.handleDefectBatches)
	apiMux.HandleFunc("/api/autonomous/defects/batches/", api.handleDefectBatchSplit)
	apiMux.HandleFunc("/api/autonomous/defects/tiny-fix/check", api.handleDefectTinyFixCheck)
	// BL303 S2 — guardrail library + profile CRUD.
	apiMux.HandleFunc("/api/autonomous/guardrails", api.handleAutonomousGuardrails)
	apiMux.HandleFunc("/api/autonomous/guardrail_profiles", api.handleAutonomousGuardrailProfiles)
	apiMux.HandleFunc("/api/autonomous/subscriptions/preview", api.handleEventPreview)
	apiMux.HandleFunc("/api/autonomous/subscriptions", api.handleAutonomousSubscriptions)
	apiMux.HandleFunc("/api/autonomous/subscriptions/", api.handleAutonomousSubscriptions)
	// Operator question channel (raise, read, answer, withdraw): one
	// generic question record, label-is-type, never expiring. /answer,
	// /withdraw and /answers under a question id serve the answer flow;
	// other sub-paths 404.
	apiMux.HandleFunc("/api/questions", api.handleQuestions)
	apiMux.HandleFunc("/api/questions/stats", api.handleQuestionStats)     // worker question marker counters (exact path wins over the /api/questions/ subtree)
	apiMux.HandleFunc("/api/questions/quality", api.handleQuestionQuality) // effective question quality policy (exact path wins over the /api/questions/ subtree)
	apiMux.HandleFunc("/api/questions/", api.handleQuestions)
	apiMux.HandleFunc("/api/autonomous/events", api.handleAutonomousEvents)
	apiMux.HandleFunc("/api/autonomous/peer-events", api.handleAutonomousPeerEvents)  // peer event subscriber: read
	apiMux.HandleFunc("/api/autonomous/peer-events/", api.handleAutonomousPeerEvents) // peer event subscriber: start, stop
	// Automata event log read: merged watch, retry, check, maintenance and error
	// events, newest first, with kind/project/q filters and cursor paging.
	apiMux.HandleFunc("/api/autonomous/event-log", api.handleAutomataEventLog)
	// Archived Automata whose branch still holds unmerged commits, and the
	// carry-forward that starts a new draft on that branch.
	apiMux.HandleFunc("/api/autonomous/archived-unmerged", api.handleArchivedUnmerged)
	apiMux.HandleFunc("/api/autonomous/archived-unmerged/", api.handleArchivedUnmerged)
	// Branch refresh numbers: setting, results by Automaton, stopped count.
	apiMux.HandleFunc("/api/autonomous/branch-refresh/stats", api.handleBranchRefreshStats)
	apiMux.HandleFunc("/api/autonomous/event-kinds", api.handleAutonomousEventKinds)
	// BL427 phase 5 — receiving endpoint for peer-forwarded lifecycle events.
	apiMux.HandleFunc(autonomous.ForwardedEventsPath, api.handleAutonomousForwardedEvents)
	apiMux.HandleFunc("/api/autonomous/guardrail_profiles/", api.handleAutonomousGuardrailProfiles)
	// BL410 Phase 1 — retry profile CRUD.
	apiMux.HandleFunc("/api/autonomous/retry_profiles", api.handleAutonomousRetryProfiles)
	apiMux.HandleFunc("/api/autonomous/retry_profiles/", api.handleAutonomousRetryProfiles)
	// Automation orchestration — CRUD.
	apiMux.HandleFunc("/api/automations", api.handleAutomations)
	apiMux.HandleFunc("/api/automations/merged-members", api.handleMergedMembers) // read-only merged-member decisions of all Automata (exact path wins over the subtree)
	apiMux.HandleFunc("/api/automations/", api.handleAutomations)
	// Sprint S7 (v3.11.0) — BL33 plugin framework.
	apiMux.HandleFunc("/api/plugins", api.handlePlugins)
	apiMux.HandleFunc("/api/plugins/", api.handlePlugins)
	// S14b — per-pod alert rules + observer-driven autoscaling.
	apiMux.HandleFunc("/api/alert-rules", api.handleAlertRules)
	apiMux.HandleFunc("/api/alert-rules/", api.handleAlertRules)
	// Sprint S8 (v4.0.0) — BL117 PRD-DAG orchestrator.
	apiMux.HandleFunc("/api/orchestrator/config", api.handleOrchestratorConfig)
	apiMux.HandleFunc("/api/orchestrator/graphs", api.handleOrchestratorGraphs)
	apiMux.HandleFunc("/api/orchestrator/graphs/", api.handleOrchestratorGraphs)
	apiMux.HandleFunc("/api/orchestrator/verdicts", api.handleOrchestratorVerdicts)
	// Sprint S9 (v4.1.0) — BL171 datawatch-observer.
	apiMux.HandleFunc("/api/observer/stats", api.handleObserverStats)
	apiMux.HandleFunc("/api/observer/envelopes", api.handleObserverEnvelopes)
	// BL180 Phase 2 cross-host (v5.12.0) — federation-aware envelope
	// view: local + every peer with cross-peer Caller attribution.
	apiMux.HandleFunc("/api/observer/envelopes/all-peers", api.handleObserverEnvelopesAllPeers)
	apiMux.HandleFunc("/api/observer/envelope", api.handleObserverEnvelope)
	apiMux.HandleFunc("/api/observer/config", api.handleObserverConfig)
	// BL172 (S11) — peer registry routes (registered under one prefix
	// because the trailing path varies: "", "{name}", "{name}/stats").
	apiMux.HandleFunc("/api/observer/peers", api.handleObserverPeers)
	apiMux.HandleFunc("/api/observer/peers/", api.handleObserverPeers)
	// Observer pull protocol (pull mode) — live per-peer pull state.
	apiMux.HandleFunc("/api/observer/pull", api.handleObserverPull)
	apiMux.HandleFunc("/api/federation/meta-peers", api.handleFederationMetaPeers)     // alpha.24 #231 — merged-by-ComputeNode view
	apiMux.HandleFunc("/api/marketplace/ollama/catalog", api.handleMarketplaceCatalog) // alpha.33 #244 — embedded curated model catalog
	apiMux.HandleFunc("/api/marketplace/ollama/tasks/", api.handleMarketplaceTask)     // alpha.33 #244 — pull progress poll
	apiMux.HandleFunc("/api/push/", api.handlePushTopic)                               // alpha.35 #38 — UnifiedPush + ntfy-compat SSE
	apiMux.HandleFunc("/api/push/register", api.handlePushRegister)                    // alpha.35 #38 — mobile-app endpoint registration (GET=list, POST=register)
	apiMux.HandleFunc("/api/push/unregister", api.handlePushUnregister)                // BL330 — DELETE to remove a registration
	apiMux.HandleFunc("/api/push/notify", api.handlePushNotify)                        // BL330 — POST daemon-internal notify endpoint
	// /api/sessions/ catch-all is registered at line ~210; it now dispatches
	// to both handleSessionSubpath (last-summary/summarize) and
	// handleSessionsSubpath (rollback/hook-event/status/telemetry/guardrail/input)
	// to avoid the duplicate-pattern panic.
	apiMux.HandleFunc("/api/templates", api.handleTemplates)  // BL5
	apiMux.HandleFunc("/api/templates/", api.handleTemplates) // BL5 (with name)
	apiMux.HandleFunc("/api/proxy/", api.handleProxy)
	apiMux.HandleFunc("/api/schedule", api.handleSchedule)
	// Structured result panel — per-schedule result history.
	apiMux.HandleFunc("/api/schedule-results", api.handleScheduleResultsList)
	apiMux.HandleFunc("/api/schedule-results/", api.handleScheduleResultsDispatch)
	apiMux.HandleFunc("/api/commands", api.handleCommands)
	apiMux.HandleFunc("/api/filters", api.handleFilters)
	apiMux.HandleFunc("/api/alerts/aggregated", api.handleAggregatedAlerts) // BL312 S5
	apiMux.HandleFunc("/api/alerts/create", api.handleAlertCreate)          // GH#201 Phase 5
	apiMux.HandleFunc("/api/alerts/count", api.handleAlertsCount)           // BL432 / GH#242
	apiMux.HandleFunc("/api/alerts", api.handleAlerts)
	apiMux.HandleFunc("/api/capacity", api.handleCapacity) // admission ledger: pools, holders, wait queue
	apiMux.HandleFunc("/api/autonomous/progress", api.handleAutonomousProgress)
	apiMux.HandleFunc("/api/autonomous/progress/trend", api.handleAutonomousProgressTrend)
	apiMux.HandleFunc("/api/autonomous/lane-fill", api.handleAutonomousLaneFill)                           // lane fill status: lanes, decisions, alerts
	apiMux.HandleFunc("/api/autonomous/lane-utilization", api.handleAutonomousLaneUtilization)             // lane utilization: busy and idle share, queue wait, backend mix per lane
	apiMux.HandleFunc("/api/autonomous/infra-retries", api.handleAutonomousInfraRetries)                   // infrastructure retry policy and the tasks retried or held, newest first
	apiMux.HandleFunc("/api/automation/onboarding-report", api.handleOnboardingReport)                     // Automation onboarding report: what is configured, what is missing, what to try next (?format=text for plain text)
	apiMux.HandleFunc("/api/autonomous/merge-pipeline", api.handleMergePipeline)                           // merge pipeline in effect for a project: definition, source, reason, conflict policy, overrides
	apiMux.HandleFunc("/api/autonomous/merge-pipeline/record", api.handleMergePipelineRecord)              // PUT sets and DELETE removes a project's daemon-held pipeline record
	apiMux.HandleFunc("/api/autonomous/merge-pipeline/validate", api.handleMergePipelineValidate)          // POST checks a pipeline body or a repository file without saving
	apiMux.HandleFunc("/api/autonomous/deploy", api.handleAutonomousDeploy)                                // GET effective deploy settings, last deploy phase and outcome, deferral, snapshot time and SHA-256
	apiMux.HandleFunc("/api/autonomous/deploy/run", api.handleAutonomousDeployRun)                         // POST starts the deploy sequence for the current build now; 409 while a merge or deploy runs
	apiMux.HandleFunc("/api/autonomous/release-readiness", api.handleReleaseReadiness)                     // release readiness for one size: record, conflict and PWA counts against the bar, zeros included
	apiMux.HandleFunc("/api/autonomous/checks", api.handleAutonomousChecks)                                // resolved checks policy + recorded check findings
	apiMux.HandleFunc("/api/autonomous/restart-interruptions", api.handleAutonomousRestartInterruptions)   // what a restart now would interrupt + the restart policy
	apiMux.HandleFunc("/api/autonomous/release-tags", api.handleAutonomousReleaseTags)                     // GET release tags (vX.Y.Z) of the base repository, oldest first; read-only
	apiMux.HandleFunc("/api/autonomous/ship", api.handleAutonomousShip)                                    // resolved ship policy + recorded push/tag/CI-watch outcomes
	apiMux.HandleFunc("/api/autonomous/rules-context", api.handleAutonomousRulesContext)                   // GET config + resolved policy + planning record; PUT replaces the config
	apiMux.HandleFunc("/api/autonomous/triage", api.handleAutonomousTriage)                                // triage records: the Automata waiting (failed/blocked), newest first
	apiMux.HandleFunc("/api/autonomous/decisions", api.handleAutonomousDecisions)                          // decisions: operator questions with their tasks and answers, newest first
	apiMux.HandleFunc("/api/autonomous/decision-records", api.handleDecisionRecords)                       // decision records: create and list (exact path wins over the subtree)
	apiMux.HandleFunc("/api/autonomous/decision-records/", api.handleDecisionRecords)                      // decision records: one by id, update, withdraw
	apiMux.HandleFunc("/api/plan-records/", api.handlePlanRecords)                                         // plan records: registry rows, findings, search, import
	apiMux.HandleFunc("/api/plans/migrate/row-plans", api.handlePlansRowPlans)                             // release plans API: list (GET) and convert (POST, preview by default) the registry-row plans
	apiMux.HandleFunc("POST /api/plans/migrate", api.handlePlansMigrate)                                   // plans migrate: dry run by default, {apply:true} writes plans from arcs and registry rows
	apiMux.HandleFunc("/api/autonomous/held-questions", api.handleHeldQuestions)                           // held questions: mode, covered state ids, open held questions and shadow-mode notes (GET only)
	apiMux.HandleFunc("/api/autonomous/repo-ci-watch", api.handleRepoCIWatch)                              // repo CI watch state: mode, repos, alert threshold, last poll, records newest first
	apiMux.HandleFunc("/api/supervisor-loop/jobs", api.handleSupervisorLoopJobs)                           // supervisor loop jobs: style, backend, model, enabled, last outcome
	apiMux.HandleFunc("/api/supervisor-loop/jobs/", api.handleSupervisorLoopJobRun)                        // POST .../{name}/run runs one job now
	apiMux.HandleFunc("/api/supervisor-loop/eval", api.handleSupervisorLoopEval)                           // POST runs a model job's eval cases against listed models
	apiMux.HandleFunc("/api/supervisor-loop/runs", api.handleSupervisorLoopRuns)                           // supervisor loop run records, newest first
	apiMux.HandleFunc("/api/supervisor-loop/wake", api.handleSupervisorLoopWake)                           // supervisor wake: settings in effect, last event, last scheduled check
	apiMux.HandleFunc("/api/supervisor-loop/stats", api.handleSupervisorLoopStats)                         // supervisor loop numbers: jobs, run counts by outcome, retries, last run age
	apiMux.HandleFunc("/api/supervisor-setup", api.handleSupervisorSetup)                                  // idempotent supervisor set-up for a named project
	apiMux.HandleFunc("/api/supervisor-setup/state", api.handleSupervisorSetupState)                       // supervisor state record: read, set, change, remove an entry
	apiMux.HandleFunc("/api/supervisor-setup/corrections", api.handleSupervisorSetupCorrections)           // corrections: list, record
	apiMux.HandleFunc("/api/supervisor-setup/corrections/promote", api.handleSupervisorSetupPromote)       // promote a standing-rule correction
	apiMux.HandleFunc("/api/autonomous/merge", api.handleAutonomousMerge)                                  // merge status: mode, alert minutes, completed Automata with a branch, shadow decisions
	apiMux.HandleFunc("/api/autonomous/merge/shadow", api.handleAutonomousMergeShadow)                     // shadow merge plans, comparisons and matched/different counts per release size
	apiMux.HandleFunc("/api/autonomous/merge/run", api.handleAutonomousMergeRun)                           // run a merge through the resolved pipeline, recording each step
	apiMux.HandleFunc("/api/autonomous/safe-to-delete", api.handleAutonomousSafeToDelete)                  // safe-to-delete report of finished Automaton branches and worktrees
	apiMux.HandleFunc("/api/autonomous/branch-reap", api.handleAutonomousBranchReap)                       // branch reaper: would-reap / would-hold preview plus backup refs (GET, read-only)
	apiMux.HandleFunc("/api/autonomous/branch-reap/run", api.handleAutonomousBranchReapRun)                // branch reaper: perform one pass (backup first, then delete) — POST, autonomous write cap
	apiMux.HandleFunc("/api/autonomous/branch-reap/restore", api.handleAutonomousBranchReapRestore)        // branch reaper: recreate one reaped branch from its newest backup ref — POST, autonomous write cap
	apiMux.HandleFunc("/api/autonomous/remote-reap", api.handleAutonomousRemoteReap)                       // remote branch reaper: would-reap / would-hold preview on origin plus backup refs (GET, read-only)
	apiMux.HandleFunc("/api/autonomous/remote-reap/run", api.handleAutonomousRemoteReapRun)                // remote branch reaper: perform one pass (backup first, verify, then delete on origin; report-only while remote_reap_enabled is unset) — POST, autonomous write cap
	apiMux.HandleFunc("/api/autonomous/remote-reap/restore", api.handleAutonomousRemoteReapRestore)        // remote branch reaper: recreate one reaped branch from its newest backup ref — POST, autonomous write cap
	apiMux.HandleFunc("/api/autonomous/cleanup", api.handleCleanupStatus)                                  // cleanup status: both passes, disk readings, rate-limited disk-alert flag
	apiMux.HandleFunc("/api/autonomous/uncommitted-work", api.handleUncommittedWork)                       // uncommitted-work holds: policy, scope, held tasks and Automata
	apiMux.HandleFunc("/api/autonomous/unlanded-work", api.handleUnlandedWork)                             // Housekeeping: unlanded branch list
	apiMux.HandleFunc("/api/autonomous/unlanded-work/keep", api.handleUnlandedAction("keep"))              // keep a branch
	apiMux.HandleFunc("/api/autonomous/unlanded-work/archive-branch", api.handleUnlandedAction("archive")) // archive a branch
	apiMux.HandleFunc("/api/autonomous/unlanded-work/delete-worktree", api.handleUnlandedAction("delete")) // back up and delete
	apiMux.HandleFunc("/api/autonomous/uncommitted-work/diff", api.handleUncommittedDiff)                  // diff a worktree's uncommitted files
	apiMux.HandleFunc("/api/autonomous/uncommitted-work/commit", api.handleUncommittedCommit)              // commit a worktree's uncommitted files
	apiMux.HandleFunc("/api/autonomous/cleanup/fix-permissions", api.handleFixPermissions)                 // restore owner write permission
	apiMux.HandleFunc("/api/autonomous/request-watch", api.handleRequestWatch)                             // request watch: state of the in-flight model request of watched worker and verifier sessions
	apiMux.HandleFunc("/api/autonomous/overlap", api.handleAutonomousOverlap)                              // search before create: overlaps for a title and spec
	apiMux.HandleFunc("/api/autonomous/security-failures", api.handleSecurityFailures)                     // stored security failure reports with their run identity, newest first
	apiMux.HandleFunc("/api/autonomous/supervisor-watch", api.handleSupervisorWatch)                       // supervisor watch state: mode, last poll, findings, comparison
	apiMux.HandleFunc("/api/autonomous/housekeeping-repairs", api.handleHousekeepingRepairs)               // housekeeping repairs: per group mode, would-do and did
	apiMux.HandleFunc("/api/autonomous/gate-repairs", api.handleGateRepairs)                               // gate repair engine: mode and repair records, newest first
	apiMux.HandleFunc("/api/autonomous/gate-repair", api.handleGateRepair)                                 // gate repair: mode, records and budget split per class per task
	apiMux.HandleFunc("/api/autonomous/gate-repair/run", api.handleGateRepairRun)                          // gate repair run: one gate (automaton_id+task_id) or one pass (no body)
	apiMux.HandleFunc("/api/autonomous/priority-stalls", api.handlePriorityStalls)                         // current priority stalls: blocker code, text and action (read only)
	apiMux.HandleFunc("/api/autonomous/finished-work", api.handleFinishedWork)                             // finished work waiting to land: digest with owner and question
	apiMux.HandleFunc("/api/autonomous/finished-work/run", api.handleFinishedWorkRun)                      // run one sweep pass or the audit now
	apiMux.HandleFunc("/api/autonomous/dormant-features", api.handleDormantFeatures)                       // dormant features: Automata settings off or in shadow, with defaults and evidence
	apiMux.HandleFunc("/api/autonomous/supervisor-watch/stats", api.handleSupervisorWatchStats)            // supervisor watch numbers: mode, poll age, finding counts, agreed days
	apiMux.HandleFunc("/api/capacity/supervisor-credential", api.handleSupervisorCredential)               // operator-minted supervisor start credential (removable stopgap)
	apiMux.HandleFunc("/api/capacity/admission", api.handleCapacityAdmission)                              // read-only admission query

	// Requirements surfaces: the capability minimum-backend-versions /
	// automation backend minimums report, the model-pull consent policy
	// (get/set), and a compute node's backend version.
	apiMux.HandleFunc("/api/automation/requirements-report", api.handleRequirementsReport)
	apiMux.HandleFunc("/api/automation/model-consent", api.handleModelConsent)
	apiMux.HandleFunc("/api/compute/nodes/{name}/versions", api.handleNodeBackendVersions) // the compute node's backend name and version, with the recorded time
	apiMux.HandleFunc("/api/autonomous/protected-paths", api.handleProtectedPaths)         // protected-paths holds: action, rules source, effective list, held tasks, authorised Automata
	apiMux.HandleFunc("/api/autonomous/pending-items", api.handlePendingItems)             // pending items: list, create; policy, file registry and held Automations
	apiMux.HandleFunc("/api/autonomous/pending-items/", api.handlePendingItemsSub)         // pending items: refresh, and attach an Automaton
	apiMux.HandleFunc("/api/autonomous/timeline", api.handleAutonomousTimeline)            // Automata interval chart (read only)
	apiMux.HandleFunc("/api/channel/reply", api.handleChannelReply)
	apiMux.HandleFunc("/api/channel/notify", api.handleChannelNotify)
	apiMux.HandleFunc("/api/channel/send", api.handleChannelSend)
	apiMux.HandleFunc("/api/channel/ready", api.handleChannelReady)
	apiMux.HandleFunc("/api/channel/history", api.handleChannelHistory)
	apiMux.HandleFunc("/api/channel/routing", api.handleChannelRouting)                      // BL331
	apiMux.HandleFunc("/api/security/encryption/status", api.handleSecurityEncryptionStatus) // BL334 T43e
	apiMux.HandleFunc("/api/security/encryption/migrate", api.handleSecurityEncryptionMigrate)
	apiMux.HandleFunc("/api/security/wipe-plaintext", api.handleSecurityWipePlaintext)
	apiMux.HandleFunc("/api/update", api.handleUpdate)
	apiMux.HandleFunc("/api/update/check", api.handleUpdateCheck)
	apiMux.HandleFunc("/api/llm/classifier", api.handleClassifierStatus)
	apiMux.HandleFunc("/api/llm/classifier/publishers", api.handleClassifierPublishers)
	apiMux.HandleFunc("/api/llm/classifier/verdicts", api.handleClassifierVerdicts)
	apiMux.HandleFunc("/api/llm/claude/models", api.handleClaudeModels)
	apiMux.HandleFunc("/api/llm/claude/efforts", api.handleClaudeEfforts)
	apiMux.HandleFunc("/api/llm/claude/permission_modes", api.handleClaudePermissionModes)
	apiMux.HandleFunc("/api/quick_commands", api.handleQuickCommands)
	apiMux.HandleFunc("/api/channel/info", api.handleChannelInfo)
	apiMux.HandleFunc("/api/channel/diagnostics", api.handleChannelDiagnostics) // BL362
	apiMux.HandleFunc("/api/restart", api.handleRestart)
	// BL397 — ACME subsystem.
	apiMux.HandleFunc("/api/acme/status", api.handleACMEStatus)
	apiMux.HandleFunc("/api/acme/renew", api.handleACMERenew)
	apiMux.HandleFunc("/api/acme/verify", api.handleACMEVerify)
	apiMux.HandleFunc("/api/push/apns/test", api.handlePushAPNsTest)
	apiMux.HandleFunc("/api/mcp/docs", api.handleMCPDocs)
	apiMux.HandleFunc("/api/mcp/tools", api.handleMCPTools)
	apiMux.HandleFunc("/api/mcp/call", api.handleMCPCall)
	// BL302 S1 — MCP resources surface.
	apiMux.HandleFunc("/api/mcp/resources/read", api.handleMCPResourcesRead)
	apiMux.HandleFunc("/api/mcp/resources/templates", api.handleMCPResourcesTemplates)
	apiMux.HandleFunc("/api/mcp/resources", api.handleMCPResourcesList)
	// BL302 S3 — sampling + elicitation surface.
	apiMux.HandleFunc("/api/mcp/sample", api.handleMCPSample)
	apiMux.HandleFunc("/api/mcp/sampling-log", api.handleMCPSamplingLog)
	apiMux.HandleFunc("/api/mcp/elicit", api.handleMCPElicit)
	// BL302 S4 — MCP prompts surface.
	apiMux.HandleFunc("/api/mcp/prompts/get", api.handleMCPPromptsGet)
	apiMux.HandleFunc("/api/mcp/prompts", api.handleMCPPromptsList)
	apiMux.HandleFunc("/api/ollama/models", api.handleOllamaModels)
	apiMux.HandleFunc("/api/openwebui/models", api.handleOpenWebUIModels)
	apiMux.HandleFunc("/api/opencode/models", api.handleOpenCodeModels)
	apiMux.HandleFunc("/api/opencode/providers", api.handleOpenCodeProviders)
	apiMux.HandleFunc("/api/lsp", api.handleLSPServers)
	apiMux.HandleFunc("/api/interfaces", api.handleInterfaces)
	apiMux.HandleFunc("/api/schedules", api.handleSchedules)
	apiMux.HandleFunc("/api/stats", api.handleStats)
	apiMux.HandleFunc("/api/stats/kill-orphans", api.handleKillOrphans)
	apiMux.HandleFunc("/api/sessions/finished-oneshots", api.handleFinishedOneShots)
	apiMux.HandleFunc("/api/rtk/discover", api.handleRTKDiscover)
	// BL85 (v4.0.1) — RTK auto-update surface.
	apiMux.HandleFunc("/api/rtk/version", api.handleRTKVersion)
	apiMux.HandleFunc("/api/rtk/check", api.handleRTKCheck)
	apiMux.HandleFunc("/api/rtk/update", api.handleRTKUpdate)
	// v4.0.3 — mobile-client parity gaps.
	apiMux.HandleFunc("/api/backends/active", api.handleBackendsActive) // issue #7
	apiMux.HandleFunc("/api/channels", api.handleChannels)              // issue #8
	apiMux.HandleFunc("/api/channels/", api.handleChannels)             // issue #8
	apiMux.HandleFunc("/api/profiles", api.handleProfiles)
	apiMux.HandleFunc("/api/test/message", api.handleTestMessage)
	apiMux.HandleFunc("/api/ollama/stats", api.handleOllamaStats)
	apiMux.HandleFunc("/api/web_search/stats", api.handleWebSearchStats) // BL372 (deprecated alias)
	// BL391 — multi-provider web search registry: provider CRUD + stats/history.
	apiMux.HandleFunc("/api/websearch/providers", api.handleWebSearchProviders)
	apiMux.HandleFunc("/api/websearch/providers/", api.handleWebSearchProviders)
	apiMux.HandleFunc("/api/websearch/stats", api.handleWebSearchStatsV2)
	apiMux.HandleFunc("/api/git/secret-scan/stats", api.handleGitSecretScanStats)
	apiMux.HandleFunc("/api/websearch/history", api.handleWebSearchHistory)
	apiMux.HandleFunc("/api/sessions/aggregated", api.handleAggregatedSessions)
	apiMux.HandleFunc("/api/sessions/self", api.handleSessionSelf)            // BL349
	apiMux.HandleFunc("/api/sessions/self/scope", api.handleSessionSelfScope) // BL463
	apiMux.HandleFunc("/api/sessions/orphaned", api.handleSessionsOrphaned)   // BL350
	apiMux.HandleFunc("/api/memory/stats", api.handleMemoryStats)
	apiMux.HandleFunc("/api/memory/list", api.handleMemoryList)
	apiMux.HandleFunc("/api/memory/search", api.handleMemorySearch)
	apiMux.HandleFunc("/api/pipelines", api.handlePipelines)
	apiMux.HandleFunc("/api/pipeline", api.handlePipelineAction)
	apiMux.HandleFunc("/api/memory/save", api.handleMemorySave)
	apiMux.HandleFunc("/api/memory/delete", api.handleMemoryDelete)
	apiMux.HandleFunc("/api/memory/pin", api.handleMemoryPin)
	apiMux.HandleFunc("/api/memory/wakeup", api.handleMemoryWakeup)
	apiMux.HandleFunc("/api/memory/sweep_stale", api.handleMemorySweepStale)
	apiMux.HandleFunc("/api/memory/spellcheck", api.handleMemorySpellCheck)
	apiMux.HandleFunc("/api/memory/extract_facts", api.handleMemoryExtractFacts)
	apiMux.HandleFunc("/api/memory/reindex", api.handleMemoryReindex)
	apiMux.HandleFunc("/api/memory/learnings", api.handleMemoryLearnings)
	apiMux.HandleFunc("/api/memory/research", api.handleMemoryResearch)
	apiMux.HandleFunc("/api/memory/export", api.handleMemoryExport)
	apiMux.HandleFunc("/api/memory/import", api.handleMemoryImport)
	apiMux.HandleFunc("/api/memory/wal", api.handleMemoryWAL)
	apiMux.HandleFunc("/api/memory/test", api.handleMemoryTest)
	apiMux.HandleFunc("/api/memory/kg/query", api.handleKGQuery)
	apiMux.HandleFunc("/api/memory/kg/add", api.handleKGAdd)
	apiMux.HandleFunc("/api/memory/kg/invalidate", api.handleKGInvalidate)
	apiMux.HandleFunc("/api/memory/kg/timeline", api.handleKGTimeline)
	apiMux.HandleFunc("/api/memory/kg/stats", api.handleKGStats)
	// BL219 — tooling artifact lifecycle.
	apiMux.HandleFunc("/api/tooling/status", api.handleToolingStatus)
	apiMux.HandleFunc("/api/tooling/gitignore", api.handleToolingGitignore)
	apiMux.HandleFunc("/api/tooling/cleanup", api.handleToolingCleanup)

	// BL241 — Matrix backend status + test.
	apiMux.HandleFunc("/api/matrix/status", api.handleMatrixStatus)
	apiMux.HandleFunc("/api/matrix/test", api.handleMatrixTest)

	// BL356 — session crash/exit hooks (restart, notify, cooldown).
	apiMux.HandleFunc("/api/exit-hooks", api.handleExitHooks)
	apiMux.HandleFunc("/api/exit-hooks/", api.handleExitHooks)

	// BL357 — durable role-based work queue.
	apiMux.HandleFunc("/api/queue", api.handleQueue)
	apiMux.HandleFunc("/api/queue/", api.handleQueue)
	apiMux.HandleFunc(delivery.RouteRequests, api.handleRequests) // delivery job 4
	apiMux.HandleFunc(delivery.RouteRequests+"/", api.handleRequests)

	// BL358 — discussion push/subscribe.
	apiMux.HandleFunc("/api/discussion-subs", api.handleDiscussionSubs)
	apiMux.HandleFunc("/api/discussion-subs/", api.handleDiscussionSubs)

	// BL360 — structured agent result store.
	apiMux.HandleFunc("/api/result-store", api.handleResultStore)
	apiMux.HandleFunc("/api/result-store/", api.handleResultStore)
	// Serve TLS certificate for easy install on mobile devices.
	// ?format=der returns DER-encoded .crt (preferred by Android).
	// Default returns PEM.
	apiMux.HandleFunc("/api/cert", func(w http.ResponseWriter, r *http.Request) {
		if !api.fedCap(w, r, federation.CapConfigRead) {
			return
		}
		certPath := cfg.TLSCert
		if certPath == "" {
			certPath = filepath.Join(dataDir, "tls", "server", "cert.pem")
		}
		pemData, err := os.ReadFile(certPath)
		if err != nil {
			http.Error(w, "No certificate found. Enable TLS first.", http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("format") == "der" {
			// Convert PEM to DER for Android
			block, _ := pem.Decode(pemData)
			if block == nil {
				http.Error(w, "Invalid certificate", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/x-x509-ca-cert")
			w.Header().Set("Content-Disposition", "attachment; filename=datawatch-ca.crt")
			w.Write(block.Bytes) //nolint:errcheck
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", "attachment; filename=datawatch-ca.pem")
		w.Write(pemData) //nolint:errcheck
	})

	logDataDir := dataDir // capture for closure
	apiMux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		if !api.fedCap(w, r, federation.CapAuditRead) {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		logPath := filepath.Join(logDataDir, "daemon.log")
		data, err := os.ReadFile(logPath)
		if err != nil {
			http.Error(w, "log unavailable", http.StatusNotFound)
			return
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		nLines := 50
		if n := r.URL.Query().Get("lines"); n != "" {
			if v, e := strconv.Atoi(n); e == nil && v > 0 && v <= 500 {
				nLines = v
			}
		}
		offset := 0
		if o := r.URL.Query().Get("offset"); o != "" {
			if v, e := strconv.Atoi(o); e == nil && v >= 0 {
				offset = v
			}
		}
		total := len(lines)
		start := total - offset - nLines
		if start < 0 {
			start = 0
		}
		end := total - offset
		if end < 0 {
			end = 0
		}
		if end > total {
			end = total
		}
		page := lines[start:end]
		for i, j := 0, len(page)-1; i < j; i, j = i+1, j-1 {
			page[i], page[j] = page[j], page[i]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"lines": page, "total": total, "offset": offset})
	})

	// Apply auth middleware to API routes
	// BL432 / GH#242 — apiGzipMiddleware compresses large JSON-ish
	// responses (server.api_gzip / server.api_gzip_min_bytes, read live).
	mux.Handle("/api/", api.fedAuthMiddleware(api.apiGzipMiddleware(apiMux)))
	mux.Handle("/ws", api.fedAuthMiddleware(http.HandlerFunc(api.handleWS)))

	// Remote PWA proxy: /remote/{server}/... BL394 (docs/plans/2026-10-03-
	// bl394-security-findings-review.md §6) moved this off the main
	// origin entirely -- it now only lives on the sandbox listener
	// (see proxy_sandbox.go), so a proxied peer's JS can never read the
	// main origin's own auth token out of localStorage. This 301s any
	// request for it (including old bookmarks) to the sandbox origin.
	mux.Handle("/remote/", api.fedAuthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectToProxySandbox(cfg, w, r)
	})))

	// Serve PWA static files. Wrap in gzip middleware so JS / CSS /
	// Markdown / SVG ride a Content-Encoding: gzip when the client
	// supports it — typically 60-80% smaller over the wire for text
	// payloads. Doesn't affect binary assets (images already
	// compressed); the middleware skips them by content-type.
	// v6.13.13 — intercept /, /index.html to template-substitute
	// __DW_VERSION__ in the embedded HTML before serving. Versioned
	// asset URLs (/app.js?v=<ver>) bypass any browser/proxy cache that
	// might still be holding pre-v6.13.12 entries.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			cacheControlMiddleware(http.HandlerFunc(func(w2 http.ResponseWriter, r2 *http.Request) {
				body, err := fs.ReadFile(webSub, "index.html")
				if err != nil {
					http.Error(w2, "index read failed", http.StatusInternalServerError)
					return
				}
				out := strings.ReplaceAll(string(body), "%%DW_VERSION%%", Version)
				if nonce, ok := r.Context().Value(ctxKeyCSPNonce).(string); ok && nonce != "" {
					out = strings.ReplaceAll(out, "%%CSP_NONCE%%", nonce)
				}
				w2.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w2.Write([]byte(out))
			})).ServeHTTP(w, r)
			return
		}
		cacheControlMiddleware(gzipFileServer(http.FileServer(http.FS(webSub)))).ServeHTTP(w, r)
	})

	addr := joinHostPort(cfg.Host, cfg.Port) // BL1 — IPv6-safe bracketing
	srv := &http.Server{
		Addr:              addr,
		Handler:           securityHeadersMiddleware(cfg, mux),
		ReadTimeout:       voiceUploadReadTimeout, // was 15 s — aborted in-flight long-audio uploads (docs/plans/2026-10-20-voice-long-recording-rootcause.md)
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0, // 0 = no timeout for WebSocket
		IdleTimeout:       60 * time.Second,
	}

	return &HTTPServer{
		cfg:     cfg,
		dataDir: dataDir,
		hub:     hub,
		srv:     srv,
		manager: manager,
		api:     api,
		webSub:  webSub,
		readyCh: make(chan struct{}),

		operations: operations,
	}
}

// SetScheduleStore wires a schedule store into the server for /api/schedule.
func (s *HTTPServer) SetScheduleStore(store *session.ScheduleStore) {
	s.api.SetScheduleStore(store)
}

// SetExitHookStore wires an exit hook store into the server for /api/exit-hooks (BL356).
func (s *HTTPServer) SetExitHookStore(store *session.ExitHookStore) {
	s.api.SetExitHookStore(store)
}

// SetQueueStore wires a work queue store into the server for /api/queue (BL357).
func (s *HTTPServer) SetQueueStore(store *session.QueueStore) {
	s.api.SetQueueStore(store)
}

// SetDiscussionSubStore wires a discussion subscription store into the server for /api/discussion-subs (BL358).
func (s *HTTPServer) SetDiscussionSubStore(store *session.DiscussionSubStore) {
	s.api.SetDiscussionSubStore(store)
}

// SetResultStore wires a result store into the server for /api/result-store (BL360).
func (s *HTTPServer) SetResultStore(store *session.ResultStore) {
	s.api.SetResultStore(store)
}

// SetScheduleResultStore wires the per-schedule result history store behind
// the result panel endpoints (POST /api/sessions/{id}/result, GET /api/schedule-results*).
func (s *HTTPServer) SetScheduleResultStore(store *session.ScheduleResultStore) {
	s.api.SetScheduleResultStore(store)
}

// SetTraceRecorder wires the session trace recorder (observe only).
func (s *HTTPServer) SetTraceRecorder(r SessionTraceRecorder) { s.api.SetTraceRecorder(r) }

// SetTraceStore wires the trace store behind the /api/trace/* read routes.
func (s *HTTPServer) SetTraceStore(st *trace.Store) { s.api.SetTraceStore(st) }

// SetSessionTokenStore wires the Design A3 per-session scoped-credential
// store so fedAuthMiddleware can recognize a session's token.
func (s *HTTPServer) SetSessionTokenStore(store *auth.SessionTokenStore) {
	s.api.SetSessionTokenStore(store)
}

// SetEncKey wires the Argon2id-derived key for file-persisted handlers
// that encrypt discussion WAL, participants, and channel routing (BL334 T43a).
func (s *HTTPServer) SetEncKey(key []byte) { s.api.SetEncKey(key) }

// Handler returns the HTTP handler the server serves (routes, auth and
// security headers), for tests that drive the real mux without listening.
func (s *HTTPServer) Handler() http.Handler { return s.srv.Handler }

// SetDefectQueue installs the defect queue backend and its intake decision
// log on the REST API. Until it is called the /api/autonomous/defects/
// endpoints that need the queue answer 503 "defect queue unavailable".
func (s *HTTPServer) SetDefectQueue(b DefectQueueBackend, log autonomous.IntakeLog) {
	s.api.SetDefectQueue(b, log)
}

// SetConfigAuditor wires the shared config-write audit sink (BL110
// extension) into the REST config-write routes (PUT /api/config, PUT
// /api/cost/rates — surface "rest"). Nil (the default) means those
// routes produce no audit record.
func (s *HTTPServer) SetConfigAuditor(a *federation.ConfigAuditor) {
	s.api.configAudit = a
}

// SetMatrixBackend wires the Matrix messaging backend for /api/matrix/* endpoints (BL241).
func (s *HTTPServer) SetMatrixBackend(b matrixBackendAPI) { s.api.SetMatrixBackend(b) }

// SetCmdLibrary wires a command library into the server for /api/commands.
func (s *HTTPServer) SetCmdLibrary(lib *session.CmdLibrary) {
	s.api.cmdLib = lib
}

// SetProjectStore wires the Project Profile store for /api/profiles/projects.
func (s *HTTPServer) SetProjectStore(p *profile.ProjectStore) {
	s.api.SetProjectStore(p)
}

// SetClusterStore wires the Cluster Profile store for /api/profiles/clusters.
func (s *HTTPServer) SetClusterStore(c *profile.ClusterStore) {
	s.api.SetClusterStore(c)
}

// SetAgentManager wires the agent lifecycle manager for /api/agents.
// SetSkillsManager (BL255 v6.7.0) — delegates to the Server.
func (s *HTTPServer) SetSkillsManager(m skillsManagerImpl) {
	if s.api != nil {
		s.api.SetSkillsManager(m)
	}
}

// SetIdentityManager (BL257 Phase 1 v6.8.0) — delegates to the Server.
func (s *HTTPServer) SetIdentityManager(m identityManager) {
	if s.api != nil {
		s.api.SetIdentityManager(m)
	}
}

// SetAlgorithmTracker (BL258 v6.9.0) — delegates to the Server.
func (s *HTTPServer) SetAlgorithmTracker(t algorithmTracker) {
	if s.api != nil {
		s.api.SetAlgorithmTracker(t)
	}
}

// SetEvalsRunner (BL259 P1 v6.10.0) — delegates to the Server.
func (s *HTTPServer) SetEvalsRunner(r evalsRunner) {
	if s.api != nil {
		s.api.SetEvalsRunner(r)
	}
}

// SetCouncilOrchestrator (BL260 v6.11.0) — delegates to the Server.
func (s *HTTPServer) SetCouncilOrchestrator(o councilOrchestrator) {
	if s.api != nil {
		s.api.SetCouncilOrchestrator(o)
	}
}

// SetCouncilDrafts (BL297 v6.22.3) — wires the persona-wizard drafts SQLite store.
func (s *HTTPServer) SetCouncilDrafts(d *council.DraftsStore) {
	if s.api != nil {
		s.api.SetCouncilDrafts(d)
	}
}

// SetComputeRegistry (v7.0.0 S1) — wires the ComputeNode registry.
func (s *HTTPServer) SetComputeRegistry(r *compute.Registry) {
	if s.api != nil {
		s.api.SetComputeRegistry(r)
	}
}

// SetRoleList wires the daemon's one role list into the REST server.
func (s *HTTPServer) SetRoleList(l *roles.List) {
	if s.api != nil {
		s.api.SetRoleList(l)
	}
}

// SetHeadroomStore wires the daemon's one verifier headroom-measurement store
// into the REST server; the verifier_slots write gate reads it.
func (s *HTTPServer) SetHeadroomStore(st *compute.HeadroomStore) {
	if s.api != nil {
		s.api.SetHeadroomStore(st)
	}
}

// HeadroomStore returns the wired headroom-measurement store (nil when not set).
func (s *HTTPServer) HeadroomStore() *compute.HeadroomStore {
	if s.api == nil {
		return nil
	}
	return s.api.HeadroomStore()
}

// ComputeRegistry returns the wired registry (nil when not set).
// alpha.26 #238 — main.go uses this to run the leaked-auto-node sweep
// from the peer-registry init block without holding a separate ref.
func (s *HTTPServer) ComputeRegistry() *compute.Registry {
	if s.api == nil {
		return nil
	}
	return s.api.ComputeRegistry()
}

// SetInference (v7.0.0 S2) — wires the LLM registry + dispatcher.
func (s *HTTPServer) SetInference(reg *inference.Registry, disp *inference.Dispatcher) {
	if s.api != nil {
		s.api.SetInference(reg, disp)
	}
}

// SetClassifierStatus wires the classifier status source (probe and calibration
// status) into the REST surface.
func (s *HTTPServer) SetClassifierStatus(src ClassifierStatusSource) {
	if s.api != nil {
		s.api.SetClassifierStatus(src)
	}
}

// CheckRoleContention runs the LLM role contention check (see Server.CheckRoleContention).
func (s *HTTPServer) CheckRoleContention() []string {
	if s.api == nil {
		return nil
	}
	return s.api.CheckRoleContention()
}

// SetServerStore (BL312 S1) — wires the runtime multi-server registry.
func (s *HTTPServer) SetServerStore(st *multiserver.Store) {
	if s.api != nil {
		s.api.SetServerStore(st)
	}
}

// SetTLSPeerWarnTracker wires the peer certificate non-verification
// warning tracker (log + once-per-peer-per-run system alert) into the
// server's create/update handlers. Nil (unwired) is safe: the handlers
// only nil-check the tracker when they run, and it is only invoked from
// the server side.
func (s *HTTPServer) SetTLSPeerWarnTracker(t *TLSPeerWarnTracker) {
	if s.api != nil {
		s.api.SetTLSPeerWarnTracker(t)
	}
}

// FederationSessions returns this host's sessions and each enabled peer's, with
// a per-peer error for each peer that could not be read.
func (s *HTTPServer) FederationSessions() FederationResponse {
	if s.api == nil {
		return FederationResponse{Proxied: map[string][]*session.Session{}, Errors: map[string]string{"local": "server not ready"}}
	}
	return s.api.FederationSessions()
}

// ServerStore returns the multi-server registry (BL317 — for MCP fed-auth wiring).
func (s *HTTPServer) ServerStore() *multiserver.Store {
	if s.api == nil {
		return nil
	}
	return s.api.serverStore
}

// SetFingerprintExporter wires the fingerprint reconciliation exporter
// (design §3c) behind GET /api/federation/fingerprints.
func (s *HTTPServer) SetFingerprintExporter(x *fingerprint.Exporter) {
	if s.api != nil {
		s.api.SetFingerprintExporter(x)
	}
}

// SetFingerprintMatchStore wires the match store behind the
// /api/federation/fingerprint-matches handlers.
func (s *HTTPServer) SetFingerprintMatchStore(ms *fingerprint.MatchStore) {
	if s.api != nil {
		s.api.SetFingerprintMatchStore(ms)
	}
}

// SetFedGroupStore (BL316) — wires the custom capability group store.
func (s *HTTPServer) SetFedGroupStore(gs *federation.GroupStore) {
	if s.api != nil {
		s.api.SetFedGroupStore(gs)
	}
}

// SSEHub (v7.0.0 S4) — exposes the SSE hub so the daemon can wire
// publish closures into orchestrators (council, future automata).
func (s *HTTPServer) SSEHub() *SSEHub {
	if s.api != nil {
		return s.api.SSEHub()
	}
	return nil
}

// SetMemoryBackend (v7.0.0 S5) — wires the memory backend so the
// scope-hierarchy REST endpoints work.
func (s *HTTPServer) SetMemoryBackend(b memory.Backend) {
	if s.api != nil {
		s.api.SetMemoryBackend(b)
	}
}

func (s *HTTPServer) SetAgentManager(m *agents.Manager) {
	s.api.SetAgentManager(m)
}

// SetSummarizerSvc wires the response summarizer into the REST handler.
func (s *HTTPServer) SetSummarizerSvc(svc SummarizerSvc) {
	s.api.SetSummarizerSvc(svc)
}

// SetAgentAuditPath (BL107) wires the on-disk audit file path so the
// /api/agents/audit query handler can read it. cef=true marks the
// file as CEF-formatted; the handler refuses to query CEF files
// (the operator should query their SIEM instead).
func (s *HTTPServer) SetAgentAuditPath(path string, cef bool) {
	s.api.agentAuditPath = path
	s.api.agentAuditCEF = cef
}

// SetPeerBroker (BL104) wires the worker peer-broker so the parent's
// /api/agents/peer/{send,inbox} endpoints can route messages.
func (s *HTTPServer) SetPeerBroker(b *agents.PeerBroker) {
	s.api.SetPeerBroker(b)
}

// SetCommBackends (BL102) wires the comm-backend registry so workers
// can post outbound alerts via /api/proxy/comm/{channel}/send.
func (s *HTTPServer) SetCommBackends(b map[string]messaging.Backend) {
	s.api.SetCommBackends(b)
}

// SetCommDefaults wires the per-channel default recipient.
func (s *HTTPServer) SetCommDefaults(d map[string]string) {
	s.api.SetCommDefaults(d)
}

// RegisterReloader (v5.27.2) registers a subsystem-specific
// reload function reachable via POST /api/reload?subsystem=<name>.
// Used by main.go at startup to wire plugins / comm / memory / etc.
// hot-reloaders without forcing a full daemon restart.
func (s *HTTPServer) RegisterReloader(name string, fn func() error) {
	s.api.RegisterReloader(name, fn)
}

// ReloadSubsystem (v5.27.2) fires the per-subsystem reloader.
// Empty name = full config reload.
func (s *HTTPServer) ReloadSubsystem(name string) ReloadResult {
	return s.api.ReloadSubsystem(name)
}

// SetDeviceStore (issue #1) wires the mobile push device registry.
func (s *HTTPServer) SetDeviceStore(store *devices.Store) {
	s.api.SetDeviceStore(store)
}

// DeviceStore returns the wired device store, or nil. BL397 Phase 4.
func (s *HTTPServer) DeviceStore() *devices.Store { return s.api.DeviceStore() }

// SetAuditLog (BL9) wires the operator audit log for /api/audit.
func (s *HTTPServer) SetAuditLog(l *audit.Log) {
	s.api.SetAuditLog(l)
}

// SetAccessLog (GH#201) wires the HTTP access / WS lifecycle / auth-failure
// log for /api/audit/access.
func (s *HTTPServer) SetAccessLog(l *audit.Log) {
	s.api.SetAccessLog(l)
}

// PopulateAccessLogStats (GH#201) forwards to the api Server for wiring
// into stats.Collector.SetAccessLogStatsFunc.
func (s *HTTPServer) PopulateAccessLogStats(out *stats.SystemStats) {
	s.api.PopulateAccessLogStats(out)
}

// SetServiceTokenStore (GH#203) wires the external-service token store
// for GET /api/external/secrets/{name}.
func (s *HTTPServer) SetServiceTokenStore(st *secrets.ServiceTokenStore) {
	s.api.SetServiceTokenStore(st)
}

// SetSecretsStore (BL242) wires the centralized secrets store for /api/secrets.
func (s *HTTPServer) SetSecretsStore(st secretsStore) {
	s.api.SetSecretsStore(st)
}

// SetWebSearchRegistry (BL391) wires the shared multi-provider web search
// registry for /api/websearch/* and the web_search MCP tool.
func (s *HTTPServer) SetWebSearchRegistry(r *websearch.Registry) {
	s.api.SetWebSearchRegistry(r)
}

// SetWebSearchAPIKeyRefs (BL391) wires the pre-ResolveConfig snapshot of
// each WebSearch provider's configured api_key, so the /api/websearch/*
// provider CRUD layer never persists a resolved plaintext secret back to
// config.yaml. See Server.websearchAPIKeyRefs (api.go) for the full reason.
func (s *HTTPServer) SetWebSearchAPIKeyRefs(refs map[string]string) {
	s.api.SetWebSearchAPIKeyRefs(refs)
}

// SetTailscaleClient (BL243) wires the Tailscale client for /api/tailscale/*.
func (s *HTTPServer) SetTailscaleClient(c tailscaleClient) {
	s.api.tailscaleClient = c
}

// SetVoiceTranscriber (issue #2) wires the Whisper transcriber for
// /api/voice/transcribe. Accepts any type with Transcribe(ctx, path)
// so main.go can pass the existing transcribe.Transcriber directly.
func (s *HTTPServer) SetVoiceTranscriber(t interface {
	Transcribe(ctx context.Context, audioPath string) (string, error)
}) {
	s.api.SetTranscriber(t)
}

// SetVisioner (BL368) wires the vision Describer for /api/vision/describe.
// Nil disables the endpoint (503).
func (s *HTTPServer) SetVisioner(v interface {
	Describe(ctx context.Context, imageData []byte, contentType, prompt string) (string, error)
}) {
	s.api.SetVisioner(v)
}

// SetAlertStore wires an alert store into the server for /api/alerts.
func (s *HTTPServer) SetAlertStore(store *alerts.Store) {
	s.api.alertStore = store
}

// SetRestartFunc wires the restart function into the server for /api/restart.
func (s *HTTPServer) SetRestartFunc(fn func()) {
	s.api.SetRestartFunc(fn)
}

// SetRestartFuncForce wires the force-aware restart guard for /api/restart.
func (s *HTTPServer) SetRestartFuncForce(fn func(force bool)) {
	s.api.SetRestartFuncForce(fn)
}

// SetACMEManager wires the ACME subsystem (BL397) into the server.
func (s *HTTPServer) SetACMEManager(m *acme.Manager) {
	s.api.SetACMEManager(m)
}

// SetAPNsDispatcher wires the APNs push dispatcher (BL397 Phase 4 / BL335).
func (s *HTTPServer) SetAPNsDispatcher(d *apns.Dispatcher) {
	s.api.SetAPNsDispatcher(d)
}

// SetUpdateFuncs wires update functions into the server for /api/update.
// installFn receives a progress callback to fan progress out over the
// WebSocket hub so the PWA can render a progress bar (v4.0.6).
func (s *HTTPServer) SetUpdateFuncs(installFn func(version string, progress func(downloaded, total int64)) error, latestFn func() (string, error)) {
	s.api.SetUpdateFuncs(installFn, latestFn)
}

// SetFilterStore wires a filter store into the server for /api/filters.
func (s *HTTPServer) SetFilterStore(store *session.FilterStore) {
	s.api.filterStore = store
}

// SetKGAPI wires the knowledge graph for REST endpoints.
func (s *HTTPServer) SetKGAPI(api KGAPI) {
	s.api.kgAPI = api
}

// SetMemoryTestFunc wires the Ollama embedding test for B28.
func (s *HTTPServer) SetMemoryTestFunc(fn func(host, model string) (int, error)) {
	s.api.memoryTestFn = fn
}

// SetMemoryAPI wires the memory system for REST endpoints.
func (s *HTTPServer) SetMemoryAPI(api MemoryAPI) {
	s.api.memoryAPI = api
}

// SetPipelineAPI wires the pipeline executor for REST endpoints.
func (s *HTTPServer) SetPipelineAPI(api PipelineAPI) {
	s.api.pipelineExec = api
}

// SetAutonomousAPI (BL24+BL25) wires the autonomous PRD-decomposition
// manager for REST endpoints. Nil disables /api/autonomous/* (handlers
// return 503).
func (s *HTTPServer) SetAutonomousAPI(api AutonomousAPI) {
	s.api.SetAutonomousAPI(api)
}

// SetCostReportLedger wires the spend ledger GET /api/cost/report reads.
func (s *HTTPServer) SetCostReportLedger(l *spendledger.Ledger) {
	s.api.SetCostReportLedger(l)
}

// SetTagRegistry wires the shared Automata tag registry and the function that
// starts its sync loop. See Server.SetTagRegistry.
func (s *HTTPServer) SetTagRegistry(r *tagregistry.Registry, startSync func()) {
	s.api.SetTagRegistry(r, startSync)
}

// SetAutonomousSubscriptions (BL427 phase 3) wires the lifecycle event
// subscription store for /api/autonomous/subscriptions. Nil disables the
// endpoints (handlers return 503).
func (s *HTTPServer) SetAutonomousSubscriptions(api LifecycleSubscriptionsAPI) {
	s.api.SetAutonomousSubscriptions(api)
}

// SetQuestions wires the operator question channel (raise + read,
// /api/questions) into the API server.
func (s *HTTPServer) SetQuestions(api QuestionsAPI) {
	s.api.SetQuestions(api)
}

// SetSupervisorLoop wires the supervisor loop control behind the
// /api/supervisor-loop endpoints. Nil leaves them without run history.
func (s *HTTPServer) SetSupervisorLoop(c SupervisorLoopControl) {
	s.api.SetSupervisorLoop(c)
}

// SetPeerEvents wires the peer event subscriber control behind
// /api/autonomous/peer-events.
func (s *HTTPServer) SetPeerEvents(c PeerEventControl) { s.api.SetPeerEvents(c) }

// SetSupervisorWake wires the record behind GET /api/supervisor-loop/wake.
func (s *HTTPServer) SetSupervisorWake(r *supervisorloop.WakeRecord) { s.api.SetSupervisorWake(r) }

// SetSupervisorWakeTarget wires the wake target GET /api/supervisor-loop/wake
// reports.
func (s *HTTPServer) SetSupervisorWakeTarget(fn func() supervisorloop.WakeTarget) {
	s.api.SetSupervisorWakeTarget(fn)
}

// SetAutonomousEvents wires the pending-events queue behind the mcp_queue
// subscription sink for /api/autonomous/events. Nil disables the endpoint
// (the handler returns 503).
func (s *HTTPServer) SetAutonomousEvents(api PendingEventsAPI) {
	s.api.SetAutonomousEvents(api)
}

// SetAutonomousForwardedEvents (BL427 phase 5) wires the receiving side of peer
// forwarding for POST /api/autonomous/events/forward. Nil disables the endpoint
// (the handler returns 503).
func (s *HTTPServer) SetAutonomousForwardedEvents(api ForwardedEventsAPI) {
	s.api.SetAutonomousForwardedEvents(api)
}

// SetGitTokenMinter (v5.26.24) wires the BL113 token broker for
// daemon-side clone. Optional — when nil, clones use the
// DATAWATCH_GIT_TOKEN env / local-creds fallback (v5.26.22 path).
func (s *HTTPServer) SetGitTokenMinter(m GitTokenMinter) {
	s.api.SetGitTokenMinter(m)
}

// BroadcastPRDUpdate (v5.24.0) sends a `MsgPRDUpdate` WS message to
// every connected client. main.go binds this to a prd.updated
// lifecycle subscriber on the autonomous Manager so the PWA Autonomous tab reloads
// without manual Refresh on every persist (operator-reported v5.22.0).
// Payload shape: `{prd_id, status?, deleted?}`.
func (s *HTTPServer) BroadcastPRDUpdate(payload map[string]any) {
	if s.hub == nil {
		return
	}
	s.hub.Broadcast(MsgPRDUpdate, payload)
}

// SetAlertRulesAPI (S14b) wires the per-pod alert rules store for REST
// endpoints. Nil disables /api/alert-rules/* (handlers return 503).
func (s *HTTPServer) SetAlertRulesAPI(api AlertRulesAPI) {
	s.api.SetAlertRulesAPI(api)
}

// SetPluginsAPI (BL33) wires the plugin registry for REST endpoints.
// Nil disables /api/plugins/* (handlers return 503).
func (s *HTTPServer) SetPluginsAPI(api PluginsAPI) {
	s.api.SetPluginsAPI(api)
}

// SetModelNodeRecorder wires the model-node recorder (see
// Server.SetModelNodeRecorder).
func (s *HTTPServer) SetModelNodeRecorder(rec *plugins.ServiceEventRecorder) {
	s.api.SetModelNodeRecorder(rec)
}

// StartModelNodeEvents starts the background model-node events task (see
// Server.StartModelNodeEvents); it owns the model_node_unreachable
// raise and clear, once per transition.
func (s *HTTPServer) StartModelNodeEvents(ctx context.Context, servicePlugins func() []string) {
	s.api.StartModelNodeEvents(ctx, servicePlugins)
}

// SetPluginWidgets (BL403) wires plugin widget values: manifest lookup,
// value store and push-token registry. Any nil argument disables
// /api/plugins/{name}/widgets* (handlers return 503).
func (s *HTTPServer) SetPluginWidgets(src PluginWidgetSource, store *plugins.WidgetStore, tokens PluginTokensAPI) {
	s.api.SetPluginWidgets(src, store, tokens)
}

// SetPluginTokens wires the per-plugin token-usage listing
// (GET /api/plugins/{name}/tokens): manifest secret-ref scan +
// service-token names. Nil disables the endpoint (handlers return 503).
func (s *HTTPServer) SetPluginTokens(src PluginTokensSource) {
	s.api.SetPluginTokens(src)
}

// AuditPluginService records a managed plugin service lifecycle event in
// the audit log. The daemon passes it to the plugin registry's service
// event sink.
func (s *HTTPServer) AuditPluginService(plugin, action string, details map[string]any) {
	s.api.AuditPluginService(plugin, action, details)
}

// SetOrchestratorAPI (BL117) wires the PRD-DAG orchestrator for REST
// endpoints. Nil disables /api/orchestrator/*.
func (s *HTTPServer) SetOrchestratorAPI(api OrchestratorAPI) {
	s.api.SetOrchestratorAPI(api)
}

// SetObserverAPI (BL171) wires the observer subsystem for REST
// endpoints. Also upgrades /api/stats to the v2 shape when the
// caller sends ?v=2 or Accept-Version: 2. Nil leaves /api/stats
// on the v1 collector.
func (s *HTTPServer) SetObserverAPI(api ObserverAPI) {
	s.api.SetObserverAPI(api)
}

// RegisterNativePlugin appends a built-in subsystem entry to
// /api/plugins so the PWA can list it alongside subprocess plugins.
func (s *HTTPServer) RegisterNativePlugin(p NativePlugin) {
	s.api.RegisterNativePlugin(p)
}

// SetPeerRegistry (BL172) wires the Shape B / C peer registry. Nil
// disables /api/observer/peers/* (handlers return 503).
func (s *HTTPServer) SetPeerRegistry(r PeerRegistryAPI) {
	s.api.SetPeerRegistry(r)
}

// PeerRegistry returns the wired Shape B/C peer registry (nil when not
// set). Lazy readers such as fingerprint identity resolution call this at
// request time, so a registry wired after server.New still reaches them.
func (s *HTTPServer) PeerRegistry() PeerRegistryAPI {
	if s.api == nil {
		return nil
	}
	return s.api.peerRegistry
}

// SetFederationSelfName — S14a (v4.8.0) loop-prevention: the
// peer-push handler rejects pushes whose chain already contains
// this primary's name. Empty disables the check.
func (s *HTTPServer) SetFederationSelfName(name string) {
	s.api.SetFederationSelfName(name)
}

// SetProxyPool wires the connection pool for remote server health tracking.
func (s *HTTPServer) SetProxyPool(pool interface {
	Health() []proxy.ServerHealth
	IsHealthy(string) bool
}) {
	s.api.proxyPool = pool
}

// SetOfflineQueue wires the offline command queue for pending count display.
func (s *HTTPServer) SetOfflineQueue(queue interface{ PendingAll() map[string]int }) {
	s.api.offlineQueue = queue
}

// SetMCPDocsFunc wires a function that returns MCP tool documentation.
func (s *HTTPServer) SetMCPDocsFunc(fn func() interface{}) { s.api.mcpDocsFunc = fn }

// SetMCPBridge wires the daemon MCP server for /api/mcp/tools and /api/mcp/call.
func (s *HTTPServer) SetMCPBridge(b mcpBridgeAPI) { s.api.SetMCPBridge(b) }

// SetMCPAuthRequired records whether mcp.token is configured (SEC-002).
func (s *HTTPServer) SetMCPAuthRequired(configured bool) { s.api.SetMCPAuthRequired(configured) }

// SetMCPSSEStateFn wires the MCP SSE listener state reporter into
// /api/health's mcp_sse field (disabled|retrying|listening|failed).
func (s *HTTPServer) SetMCPSSEStateFn(fn func() string) { s.api.SetMCPSSEStateFn(fn) }

// SetMCPSamplingDispatcher wires the sampling dispatcher (BL302 S3).
func (s *HTTPServer) SetMCPSamplingDispatcher(d MCPSamplingAPI) {
	s.api.SetMCPSamplingDispatcher(d)
}

// SetMCPElicitationDispatcher wires the elicitation dispatcher (BL302 S3).
func (s *HTTPServer) SetMCPElicitationDispatcher(d MCPElicitationAPI) {
	s.api.SetMCPElicitationDispatcher(d)
}
func (s *HTTPServer) SetStatsCollector(c *stats.Collector) { s.api.statsCollector = c }
func (s *HTTPServer) SetTestMessageHandler(fn func(text string, at TestMessageAttribution) []string) {
	s.api.SetTestMessageHandler(fn)
}

// SetSmokeForward (#54) — wires cross-instance smoke-run forwarding.
func (s *HTTPServer) SetSmokeForward(url, token string) {
	if s.api != nil {
		s.api.SetSmokeForward(url, token)
	}
}

// NotifyAlert broadcasts a new alert to all WebSocket clients.
func (s *HTTPServer) NotifyAlert(a *alerts.Alert) {
	s.hub.BroadcastAlert(a)
}

// NotifyStateChange broadcasts a session state change to all WS clients.
// Emits the lighter-weight single-session session_state
// message; only a legacy full client also gets the (bounded, default-view)
// sessions frame. Window and delta clients cost one session copy, never a
// walk of the session list. See Hub.BroadcastSessionState's doc comment.
func (s *HTTPServer) NotifyStateChange(sess *session.Session, oldState session.State) {
	s.notifySessionChanged(sess, true)
}

// NotifyNeedsInput broadcasts a needs-input event to all WS clients
func (s *HTTPServer) NotifyNeedsInput(sess *session.Session, prompt string) {
	s.hub.BroadcastNeedsInput(sess.FullID, prompt)
	s.notifySessionChanged(sess, false)
}

// notifySessionChanged streams one changed session. A legacy client gets
// the bounded sessions frame (built from the default-view sessions only,
// which also streams any other change to window and delta clients), then,
// when withState, the legacy session_state. With no legacy client connected
// the changed session alone is streamed. Finished sessions older than the
// default-view window are never sent, and no work is done with no client.
func (s *HTTPServer) notifySessionChanged(sess *session.Session, withState bool) {
	if s.hub == nil || s.manager == nil || sess == nil {
		return
	}
	if s.hub.ClientCount() == 0 {
		s.hub.resetSessionSnapshot()
		return
	}
	snap := s.manager.SessionSnapshot(sess)
	legacy := s.hub.hasLegacyClient()
	if legacy {
		s.hub.BroadcastSessionView()
		if !withState {
			return
		}
	}
	if inDefaultView(&snap, time.Now(), s.hub.recentWindow()) {
		s.hub.BroadcastSessionState(&snap)
	}
}

// NotifyOutput broadcasts new output lines for a session
func (s *HTTPServer) NotifyOutput(sessionID string, lines []string) {
	s.hub.BroadcastOutput(sessionID, lines)
}

// NotifyRawOutput broadcasts raw output (ANSI preserved) for log-mode sessions
func (s *HTTPServer) NotifyRawOutput(sessionID string, lines []string) {
	s.hub.BroadcastRawOutput(sessionID, lines)
}

// NotifyPaneCapture broadcasts a clean pane capture for terminal-mode display
func (s *HTTPServer) NotifyPaneCapture(sessionID string, lines []string) {
	s.hub.BroadcastPaneCapture(sessionID, lines)
}

// NotifySessionAwareness broadcasts a session summary for cross-session awareness.
func (s *HTTPServer) NotifySessionAwareness(sessionID, summary, task, state string) {
	s.hub.BroadcastSessionAwareness(sessionID, summary, task, state)
}

// NotifyResponse broadcasts a captured LLM response to all WS clients.
func (s *HTTPServer) NotifyResponse(sessionID, response string) {
	s.hub.BroadcastResponse(sessionID, response)
}

// NotifyChatMessage broadcasts a structured chat message for chat-mode sessions.
func (s *HTTPServer) NotifyChatMessage(sessionID, role, content string, streaming bool) {
	s.hub.BroadcastChatMessage(sessionID, role, content, streaming)
}

// BroadcastChannelReply sends an ACP/MCP channel reply to all WS clients.
// Used to route opencode ACP SSE text replies through the same WS path as
// claude MCP channel replies.
func (s *HTTPServer) BroadcastChannelReply(sessionID, text string) {
	s.api.BroadcastChannelReply(sessionID, text)
}

// Start begins serving. Blocks until ctx is cancelled.
// The host field supports comma-separated addresses for multi-interface binding
// (e.g. "127.0.0.1,203.0.113.5"). Each address gets its own listener.
func (s *HTTPServer) Start(ctx context.Context) error {
	go s.hub.Run()

	// The Claude lane history samples with the daemon and stops when ctx ends.
	s.StartUsageLaneHistory(ctx)

	// The observer pull collector starts with the daemon and stops with ctx.
	s.api.StartObserverPull(ctx)
	// Finish a deploy the restart interrupted (health check, rollback) and
	// retry a deferred one, in the background.
	s.StartDeployResume(ctx)

	// Wire real-time stats broadcast — fires on every collection (every 5s).
	// Chain with any existing onCollect (e.g. Prometheus metrics update).
	if s.api.statsCollector != nil {
		hub := s.hub
		existingFn := s.api.statsCollector.GetOnCollect()
		s.api.statsCollector.SetOnCollect(func(data stats.SystemStats) {
			hub.BroadcastStats(data)
			if existingFn != nil {
				existingFn(data)
			}
		})
	}

	hosts := strings.Split(s.cfg.Host, ",")
	if len(hosts) == 0 {
		hosts = []string{"0.0.0.0"}
	}

	var tlsCfg *tls.Config
	if s.cfg.TLSEnabled {
		var err error
		tlsCfg, err = tlsutil.Build(tlsutil.Config{
			Enabled:      true,
			CertFile:     s.cfg.TLSCert,
			KeyFile:      s.cfg.TLSKey,
			AutoGenerate: s.cfg.TLSAutoGenerate,
			DataDir:      s.dataDir,
			Name:         "server",
		})
		if err != nil {
			return fmt.Errorf("TLS setup: %w", err)
		}
		s.srv.TLSConfig = tlsCfg
	}

	// Dual-interface mode: when TLSPort is set, run HTTP on main port and HTTPS on TLSPort.
	// When TLSPort is 0, TLS replaces the main port (original behavior).
	dualMode := tlsCfg != nil && s.cfg.TLSPort > 0

	errCh := make(chan error, len(hosts)*2)
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}

		if dualMode {
			// HTTP on main port with redirect to HTTPS
			httpAddr := joinHostPort(host, s.cfg.Port) // BL1
			httpListener, err := net.Listen("tcp", httpAddr)
			if err != nil {
				return fmt.Errorf("listen %s: %w", httpAddr, err)
			}
			redirectSrv := &http.Server{
				Handler:           s.redirectToTLSHandler(s.cfg.TLSPort),
				ReadTimeout:       5 * time.Second,
				ReadHeaderTimeout: 5 * time.Second,
			}
			go func(l net.Listener, a string) {
				errCh <- redirectSrv.Serve(l)
			}(httpListener, httpAddr)
			fmt.Printf("datawatch server listening on http://%s (redirects to TLS port %d)\n", httpAddr, s.cfg.TLSPort)

			// HTTPS on TLS port
			tlsAddr := joinHostPort(host, s.cfg.TLSPort) // BL1
			tlsListener, err := net.Listen("tcp", tlsAddr)
			if err != nil {
				return fmt.Errorf("listen TLS %s: %w", tlsAddr, err)
			}
			go func(l net.Listener, a string) {
				errCh <- s.srv.ServeTLS(l, "", "")
			}(tlsListener, tlsAddr)
			fmt.Printf("datawatch server listening on https://%s (TLS 1.3+)\n", tlsAddr)
		} else {
			// Single interface: TLS replaces main port, or plain HTTP
			addr := joinHostPort(host, s.cfg.Port) // BL1
			listener, err := net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("listen %s: %w", addr, err)
			}
			if tlsCfg != nil {
				go func(l net.Listener, a string) {
					errCh <- s.srv.ServeTLS(l, "", "")
				}(listener, addr)
				fmt.Printf("datawatch server listening on https://%s (TLS 1.3+)\n", addr)
			} else {
				go func(l net.Listener, a string) {
					errCh <- s.srv.Serve(l)
				}(listener, addr)
				fmt.Printf("datawatch server listening on http://%s\n", addr)
			}
		}
	}

	// BL394 (§6) — the sandbox origin for /remote/ + /api/proxy/. Shares
	// tlsCfg (same cert, a second port on the same host) and the same
	// host list as the main listener(s) above; a bind failure here is
	// logged and skipped, not fatal to the rest of the daemon.
	s.startProxySandboxListener(tlsCfg, hosts, errCh)

	// Signal readiness: all TCP listeners are now bound and goroutines are
	// serving. Callers waiting on ReadyCh() (e.g. Automata boot-resume) can
	// now safely make HTTP requests to this server.
	close(s.readyCh)

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

// Hub returns the WebSocket hub (for wiring session manager callbacks)
func (s *HTTPServer) Hub() *Hub {
	return s.hub
}

// BuildTLSConfig is a convenience wrapper for building a *tls.Config from a ServerConfig.
func BuildTLSConfig(cfg *config.ServerConfig, dataDir string) (*tls.Config, error) {
	return tlsutil.Build(tlsutil.Config{
		Enabled:      cfg.TLSEnabled,
		CertFile:     cfg.TLSCert,
		KeyFile:      cfg.TLSKey,
		AutoGenerate: cfg.TLSAutoGenerate,
		DataDir:      dataDir,
		Name:         "server",
	})
}

// daemonStartedAtETag — base36-encoded unix nanos at package init.
// Folded into the cacheControlMiddleware ETag so every daemon restart
// produces a unique validator even when Version doesn't bump. Fixes
// the operator-reported 304-on-same-version-rebuild cache bug
// (GATE 2026-05-10).
var daemonStartedAtETag = strconv.FormatInt(time.Now().UnixNano(), 36)

// v6.13.12 — cacheControlMiddleware sets explicit Cache-Control on
// every static asset so browsers can't fall back to heuristic caching
// (which on embed FS — no mtime → no ETag/Last-Modified — meant
// installed PWAs were holding stale app.js/style.css for hours or days
// after a daemon restart). Operator: "i can't expect users to clear
// cache on upgrades, how can it be better".
//
// Policy:
//   - App shell (/, /index.html, /sw.js): no-store. Always fresh from
//     daemon. These are the entry points; once they're current the
//     SW + the app's own version-check loop handle the rest.
//   - JS / CSS / manifest / docs viewer (/app.js, /style.css,
//     /manifest.json, /diagrams.html, /docs/*): no-cache, must-revalidate.
//     Browser may keep the cached body but MUST revalidate before using
//     it. Combined with the daemon ETag below, that's a 304 round-trip
//     when nothing changed (cheap) and a fresh body when something did.
//   - Vendor (xterm.css, xterm.min.js, xterm-addon-fit.min.js, icons,
//     fonts, .png, .ico): long max-age. These are immutable per-version
//     URLs; safe to cache hard.
//
// ETag is derived from the daemon's Version string PLUS the daemon
// start-time epoch so every restart produces a different validator.
//
// GATE alpha.36 (operator 2026-05-10): this was previously Version-only,
// which meant same-version rebuilds (every iteration during the GATE
// walkthrough) returned 304 Not Modified to the browser even though
// the embed-FS content had changed. Operator was forced to manually
// clear cache after every daemon restart. Folding daemonStartedAt
// into the ETag makes every restart cache-bust automatically — same
// effect as a Version bump but free.
// ctxKey is a package-local type for context value keys to avoid collisions.
type ctxKey int

const ctxKeyCSPNonce ctxKey = 1

// generateCSPNonce returns a cryptographically random base64url-encoded nonce
// for use in Content-Security-Policy script-src directives.
func generateCSPNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "dw-static-nonce"
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// buildCSP constructs the Content-Security-Policy header value.
//
// The scriptNonce parameter is preserved for future use (when the full
// inline-event-handler → addEventListener migration completes the nonce
// path becomes the gate again). For now it is intentionally NOT added to
// script-src: per W3C CSP3 §6.6.2.2 and confirmed by Chrome's own console
// message ("'unsafe-inline' is ignored if either a hash or nonce value is
// present"), adding a nonce alongside 'unsafe-inline' DISABLES
// 'unsafe-inline' for BOTH inline <script> blocks AND inline event
// handlers. The v8.8.9 attempt to keep both was incorrect; the spec
// override applies to all script-src inline contexts, not just <script>.
//
// Current trade-off (re-opens ZAP alert 10055): 'unsafe-inline' is the
// only directive that allows the PWA's existing inline event handlers
// (index.html × 11 + app.js template literals × 509) to fire. The proper
// fix is a full addEventListener migration tracked as backlog. Until
// then, 'unsafe-inline' is the documented, intentional regression.
// extraFrameSrc (BL394 §6 follow-up — embedding a proxied peer's PWA in
// an iframe) adds that one additional origin to frame-src; without it,
// frame-src falls back to default-src 'self' as before, matching the
// exact pre-existing behavior for every route that doesn't need it.
func buildCSP(scriptNonce string, extraFrameSrc string) string {
	_ = scriptNonce // reserved for the post-migration nonce-only mode; see comment above
	scriptSrc := "'self' 'unsafe-inline' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com"
	csp := "default-src 'self'; " +
		"script-src " + scriptSrc + "; " +
		"style-src 'self' 'unsafe-inline' https://unpkg.com; " +
		"connect-src 'self'; " +
		"img-src 'self' data: blob:; " +
		"font-src 'self' data:; " +
		"worker-src 'self' blob:; " +
		"base-uri 'self'; " +
		"form-action 'self'; " +
		"object-src 'none'; " +
		"frame-ancestors 'self'"
	if extraFrameSrc != "" {
		csp += "; frame-src 'self' " + extraFrameSrc
	}
	return csp
}

// securityHeadersMiddleware adds OWASP-recommended security response headers to every
// HTTP response. Applied once at the top-level handler so all routes are covered.
//
// For requests to / and /index.html a per-request CSP nonce is generated and
// stored in the request context (ctxKeyCSPNonce) so the index handler can
// substitute %%CSP_NONCE%% in the HTML template. Those same two routes also
// get frame-src extended to the proxy sandbox origin (BL394 §6 follow-up)
// -- the SPA lives entirely on this one page, so this is the only CSP that
// governs whether app.js is allowed to embed a proxied peer's PWA in an
// iframe at all; every other route never renders an iframe and is left
// exactly as before. Computed per request (via counterpartOrigin, keyed
// off the incoming Host header) rather than a fixed string, same reasoning
// as the sandbox origin's own CSP: correct regardless of which hostname
// (localhost, a LAN IP, a Tailscale name, ...) the operator used to reach
// the daemon.
func securityHeadersMiddleware(cfg *config.ServerConfig, next http.Handler) http.Handler {
	baseCSP := buildCSP("", "") // no nonce, no frame-src extension for non-index routes
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		csp := baseCSP
		ctx := r.Context()
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			nonce := generateCSPNonce()
			extraFrameSrc := ""
			if cfg.ProxySandboxPort > 0 {
				extraFrameSrc = counterpartOrigin(cfg, r, cfg.ProxySandboxPort)
			}
			csp = buildCSP(nonce, extraFrameSrc)
			ctx = context.WithValue(ctx, ctxKeyCSPNonce, nonce)
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		h.Set("Cross-Origin-Embedder-Policy", "unsafe-none")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=(), payment=(), usb=(), accelerometer=(), gyroscope=(), magnetometer=()")
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func cacheControlMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read Version per-request — main.go assigns server.Version
		// AFTER server.New() runs, so capturing it at middleware
		// construction time would lock in the package default.
		etag := `"dw-` + Version + `-` + daemonStartedAtETag + `"`
		path := r.URL.Path
		switch {
		case path == "/" || path == "/index.html" || path == "/sw.js":
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
		case path == "/app.js" || path == "/style.css" || path == "/manifest.json" ||
			path == "/diagrams.html" || strings.HasPrefix(path, "/docs/") ||
			strings.HasPrefix(path, "/locales/"):
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			w.Header().Set("ETag", etag)
			if match := r.Header.Get("If-None-Match"); match == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		case strings.HasSuffix(path, ".png"),
			strings.HasSuffix(path, ".jpg"),
			strings.HasSuffix(path, ".jpeg"),
			strings.HasSuffix(path, ".gif"),
			strings.HasSuffix(path, ".webp"),
			strings.HasSuffix(path, ".woff"),
			strings.HasSuffix(path, ".woff2"),
			strings.HasSuffix(path, ".ico"),
			strings.HasSuffix(path, ".svg"),
			path == "/xterm.css", path == "/xterm.min.js", path == "/xterm-addon-fit.min.js":
			// Vendor / immutable assets — cache hard. ETag still helps
			// when the daemon's version bumps and CDN hops are involved.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			w.Header().Set("ETag", etag)
		default:
			// Anything else (api/openapi.yaml served as a static, etc.)
			// — be conservative and force revalidation.
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			w.Header().Set("ETag", etag)
		}
		next.ServeHTTP(w, r)
	})
}

// gzipFileServer wraps a static-file handler so text/* + JSON +
// JavaScript + CSS + SVG + Markdown payloads ride a Content-Encoding:
// gzip when the client supports it. Binary assets (PNG, JPG, fonts)
// pass through untouched — they're already compressed and re-gzipping
// just burns CPU for no win.
//
// The pool keeps gzip writers reusable so per-request allocation stays
// flat. We use the default compression level (6) — the marginal gain
// from level 9 isn't worth the extra CPU on small text payloads.
func gzipFileServer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		// Skip already-compressed extensions. Cheap suffix check.
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, ".png"),
			strings.HasSuffix(path, ".jpg"),
			strings.HasSuffix(path, ".jpeg"),
			strings.HasSuffix(path, ".gif"),
			strings.HasSuffix(path, ".webp"),
			strings.HasSuffix(path, ".woff"),
			strings.HasSuffix(path, ".woff2"),
			strings.HasSuffix(path, ".ico"),
			strings.HasSuffix(path, ".gz"):
			next.ServeHTTP(w, r)
			return
		}
		gz := acquireGzipWriter(w)
		defer releaseGzipWriter(gz)
		defer gz.Close() //nolint:errcheck
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		// We're rewriting the body; let downstream regenerate
		// Content-Length implicitly via chunked encoding.
		w.Header().Del("Content-Length")
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, Writer: gz}, r)
	})
}

var gzipPool = sync.Pool{
	New: func() any { return gzip.NewWriter(io.Discard) },
}

// acceptsGzip reports whether the request advertises gzip support.
// Shared by gzipFileServer and apiGzipMiddleware.
func acceptsGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

// acquireGzipWriter takes a pooled gzip writer and points it at dst.
func acquireGzipWriter(dst io.Writer) *gzip.Writer {
	gz := gzipPool.Get().(*gzip.Writer)
	gz.Reset(dst)
	return gz
}

// releaseGzipWriter detaches gz from its destination (so the pool never
// pins a finished ResponseWriter) and returns it to the pool. The caller
// must have already called Close if the stream was meant to be finished.
func releaseGzipWriter(gz *gzip.Writer) {
	gz.Reset(io.Discard)
	gzipPool.Put(gz)
}

type gzipResponseWriter struct {
	http.ResponseWriter
	Writer *gzip.Writer
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) { return g.Writer.Write(b) }
