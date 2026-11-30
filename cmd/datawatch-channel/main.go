// datawatch-channel — native Go MCP bridge between claude-code and the
// datawatch parent daemon. Replaces the embedded channel.js (Node.js +
// @modelcontextprotocol/sdk) so channel mode no longer requires a Node
// runtime on the host.
//
// Wire contract is byte-compatible with channel.js:
//
//	daemon → bridge:  HTTP POST 127.0.0.1:$DATAWATCH_CHANNEL_PORT/send
//	                  {text, source, session_id}
//	                  → forwarded as MCP notification to claude-code
//
//	bridge → daemon:  reply MCP tool ─→ POST $DATAWATCH_API_URL/api/channel/reply
//	                                    {text, session_id}
//	                  /permission     ─→ POST .../api/channel/permission
//	                                    {request_id, behavior}
//
// Env vars (all match channel.js for drop-in swap):
//
//	DATAWATCH_CHANNEL_PORT  HTTP listen port (default 0 = random; GH#202:
//	                        a fixed default clashed between concurrent
//	                        sessions on the same host — the daemon always
//	                        learns the real bound port via /api/channel/ready)
//	DATAWATCH_API_URL       parent API base URL (default http://localhost:8080)
//	DATAWATCH_TOKEN         bearer token for parent API (optional)
//	DATAWATCH_CA_CERT       PEM file of the daemon's own TLS certificate, trusted
//	                        as a root so the loopback HTTPS hop is verified
//	                        (default <home>/.datawatch/tls/server/cert.pem; the
//	                        daemon sets it to the cert it actually serves)
//	DATAWATCH_CHANNEL_INSECURE_SKIP_VERIFY
//	                        operator opt-in (default false): skip TLS
//	                        verification of the daemon, loopback only
//	CLAUDE_SESSION_ID       session id to tag in notifications (optional)
//	DATAWATCH_NODE_BIN      ignored — present so old configs do not break
//
// Tracked under BL174.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmz006/datawatch/internal/platformcontext"
)

// newBridgeServer is the MCP server Claude Code talks to.
func newBridgeServer(mcpHooks *server.Hooks) *server.MCPServer {
	return server.NewMCPServer(
		bridgeName, bridgeVersion,
		server.WithToolCapabilities(true),
		// BL302 S1 — resource capability (subscribe=false).
		server.WithResourceCapabilities(false, false),
		server.WithHooks(mcpHooks),
		// Without this capability Claude Code skips every channel
		// notification the bridge sends.
		server.WithExperimental(map[string]any{"claude/channel": map[string]any{}}),
		// Keep sampling/createMessage usable for 2026-07-28+ clients (mcp-go v1.x
		// refuses server-initiated requests by default).
		server.WithLegacyServerInitiatedRequests(), //nolint:staticcheck // deprecated migration option, kept on purpose until sampling moves to the new request builder
		server.WithInstructions(`You are connected to the datawatch monitoring system.
Events arrive as <channel source="datawatch" ...>. Read and act on them.
When you have a response, use the reply tool to send it back.
When you need permission for a tool and permission relay is active,
the request will be forwarded to the user automatically.`+"\n\n"+platformcontext.PlatformContext),
	)
}

const (
	defaultAPIURL = "http://localhost:8080"
	bridgeName    = "datawatch"
	bridgeVersion = "0.1.0"
	// channelReadyHeartbeatInterval — GH#174. Bounds how long "Waiting
	// for MCP channel…" can stay stuck after a daemon restart forgets
	// this bridge's port.
	channelReadyHeartbeatInterval = 60 * time.Second
)

func main() {
	cfg := loadConfig()

	// ── startup diagnostic block ─────────────────────────────────────────────
	tokenStatus := "not set"
	if cfg.token != "" {
		tokenStatus = fmt.Sprintf("set (%d chars)", len(cfg.token))
	}
	fmt.Fprintf(os.Stderr, "[datawatch-channel] starting up\n")
	fmt.Fprintf(os.Stderr, "[datawatch-channel] config: api_url=%s channel_port=%d session_id=%q token=%s\n",
		cfg.apiURL, cfg.channelPort, cfg.sessionID, tokenStatus)

	// ── pre-flight: verify the daemon is reachable ───────────────────────────
	if err := probeDaemon(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN daemon health check failed: %v\n", err)
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN tool discovery will likely fail; check DATAWATCH_API_URL=%s and that the daemon is running\n", cfg.apiURL)
	} else {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] daemon reachable at %s\n", cfg.apiURL)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// GH#128 — task delivery timing race.
	// notifyReady() fires before MCP stdio starts; the daemon immediately POSTs
	// the task to /send, but SendNotificationToAllClients has no connected clients
	// yet and silently drops it.  Fix: /send buffers tasks until the MCP client
	// has initialized (mcpClientReady=true).  The OnAfterInitialize hook sets the
	// flag and drains the buffer, but with a 50 ms goroutine delay so the init
	// response reaches the client before any queued notification.
	var bridgeRef *bridge
	mcpHooks := &server.Hooks{}
	mcpHooks.AddAfterInitialize(func(_ context.Context, _ any, _ *mcpsdk.InitializeRequest, _ *mcpsdk.InitializeResult) {
		b := bridgeRef
		if b == nil {
			return
		}
		go func() {
			time.Sleep(50 * time.Millisecond)
			b.taskMu.Lock()
			b.mcpClientReady = true
			pending := b.pending
			b.pending = nil
			b.taskMu.Unlock()
			if len(pending) > 0 {
				fmt.Fprintf(os.Stderr, "[datawatch-channel] MCP client ready, delivering %d buffered task(s)\n", len(pending))
			} else {
				fmt.Fprintf(os.Stderr, "[datawatch-channel] MCP client ready\n")
			}
			for _, msg := range pending {
				b.srv.SendNotificationToAllClients(msg.method, msg.params)
			}
		}()
	})

	mcpSrv := newBridgeServer(mcpHooks)

	// BL302 S3 — advertise sampling capability so the daemon can request
	// LLM completions from this client via sampling/createMessage.
	// The SDK's StdioServer handles the createMessage request/response
	// roundtrip automatically once the capability is declared here.
	mcpSrv.EnableSampling()

	// CRASH-SAFETY (findings: docs/plans/2026-10-20-bl463-mcp-drop-findings.md) —
	// mcp-go's panic-recovery middleware (WithRecovery) is opt-in and is NOT
	// enabled here, so a single panicking tool handler previously tore down
	// the whole bridge process and permanently dropped the session's MCP
	// connection while the daemon stayed healthy. Recover and convert the
	// panic into a JSON-RPC error result instead.
	server.WithToolHandlerMiddleware(stdioToolPanicGuard)(mcpSrv)

	bridge := &bridge{cfg: cfg, srv: mcpSrv}
	bridgeRef = bridge
	mcpSrv.AddTool(bridge.replyTool(), bridge.handleReply)

	// Discover all daemon tools and register generic forwarding handlers.
	// The reply tool above is the only hardcoded stub — it sends output back
	// through the channel, not through the daemon's tool surface.
	tools, err := bridge.discoverTools()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] tool discovery failed: %v; continuing with reply-only\n", err)
	} else {
		for _, t := range tools {
			t := t
			mcpSrv.AddTool(t.asMCPTool(), bridge.makeForwarder(t.Name))
		}
		fmt.Fprintf(os.Stderr, "[datawatch-channel] discovered %d daemon tools\n", len(tools))
	}

	// BL302 S1 — discover resources + templates and register forwarding handlers.
	resources, err := bridge.discoverResources()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] resource discovery failed (non-fatal): %v\n", err)
	} else {
		for _, r := range resources {
			r := r
			mcpSrv.AddResource(r.asMCPResource(), bridge.makeResourceForwarder(r.URI))
		}
		fmt.Fprintf(os.Stderr, "[datawatch-channel] discovered %d resources\n", len(resources))
	}

	templates, err := bridge.discoverResourceTemplates()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] resource template discovery failed (non-fatal): %v\n", err)
	} else {
		for _, t := range templates {
			t := t
			mcpSrv.AddResourceTemplate(t.asMCPTemplate(), bridge.makeTemplateForwarder())
		}
		fmt.Fprintf(os.Stderr, "[datawatch-channel] discovered %d resource templates\n", len(templates))
	}

	// BL302 S4 — discover prompts and register forwarding handlers.
	prompts, err := bridge.discoverPrompts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] prompt discovery failed (non-fatal): %v\n", err)
	} else {
		for _, p := range prompts {
			p := p
			mcpSrv.AddPrompt(p.asMCPPrompt(), bridge.makePromptForwarder(p.Name))
		}
		fmt.Fprintf(os.Stderr, "[datawatch-channel] discovered %d prompts\n", len(prompts))
	}

	// Start the HTTP listener first so the daemon and channel can begin
	// pushing notifications immediately. Random port (0) picks a free
	// one — the daemon discovers it via /api/channel/ready.
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.channelPort))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] FATAL HTTP listen on port %d: %v\n", cfg.channelPort, err)
		if isAddrInUse(err) {
			owner := portOwner(cfg.channelPort)
			if owner != "" {
				fmt.Fprintf(os.Stderr, "[datawatch-channel] FATAL port %d is already in use by: %s\n", cfg.channelPort, owner)
			} else {
				fmt.Fprintf(os.Stderr, "[datawatch-channel] FATAL port %d is already in use (could not identify process)\n", cfg.channelPort)
			}
			fmt.Fprintf(os.Stderr, "[datawatch-channel] FIX  set DATAWATCH_CHANNEL_PORT=0 to auto-select a free port, or choose a different port\n")
		}
		os.Exit(1)
	}
	bridge.actualPort = listener.Addr().(*net.TCPAddr).Port
	fmt.Fprintf(os.Stderr, "[datawatch-channel] HTTP listener on 127.0.0.1:%d\n", bridge.actualPort)

	httpSrv := &http.Server{
		Handler:           bridge.httpHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "[datawatch-channel] HTTP serve: %v\n", err)
		}
	}()

	// Tell the parent we are up; best-effort — the daemon may not be
	// running locally if this bridge was launched stand-alone for tests.
	if err := bridge.notifyReady(); err != nil {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN notify ready failed: %v\n", err)
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN daemon at %s could not learn our port (%d); push notifications will not work\n", cfg.apiURL, bridge.actualPort)
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN check DATAWATCH_API_URL and DATAWATCH_TOKEN\n")
	} else {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] notified daemon: port=%d session_id=%q\n", bridge.actualPort, cfg.sessionID)
	}
	// GH#174 — keep re-announcing so a daemon restart (which forgets our
	// port) self-heals instead of leaving "Waiting for MCP channel…"
	// stuck until this process itself is restarted.
	go bridge.readyHeartbeat(ctx, channelReadyHeartbeatInterval)

	// MCP stdio transport — claude-code spawns us and talks over stdin/stdout.
	go func() {
		fmt.Fprintln(os.Stderr, "[datawatch-channel] MCP stdio transport starting")
		// stdioListenGuarded (stdio_guard.go) recovers panics escaping the
		// synchronous dispatch path and logs exactly why the listener
		// stopped — the transport close-reason evidence this bridge used to
		// leave behind only as a process-death signature.
		if err := stdioListenGuarded(server.NewStdioServer(mcpSrv), ctx, "bridge", legacyHandshakeOnly(os.Stdin), os.Stdout); err != nil && err != context.Canceled {
			fmt.Fprintf(os.Stderr, "[datawatch-channel] MCP stdio: %v\n", err)
		}
		stop()
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

// ── config ──────────────────────────────────────────────────────────────────

type config struct {
	channelPort int
	apiURL      string
	token       string
	sessionID   string
	// caCertFile is the daemon's own TLS certificate, trusted as a root.
	caCertFile string
	// insecureSkipVerify is the operator opt-in that turns daemon
	// certificate verification off. Default false.
	insecureSkipVerify bool
	// otherSession is set when DATAWATCH_SESSION_ID (the pane's session,
	// inherited from a session's tmux pane) is non-empty and differs from
	// CLAUDE_SESSION_ID (this bridge's own entry). Such a bridge is a copy
	// another session started inside this one; it must not announce ready,
	// or it takes this session's send port.
	otherSession bool
}

func loadConfig() config {
	sessionID := os.Getenv("CLAUDE_SESSION_ID")
	paneSession := os.Getenv("DATAWATCH_SESSION_ID")
	return config{
		// GH#202 — default to 0 (auto-select a free port). The old fixed
		// default (7433) meant two sessions on the same host with
		// DATAWATCH_CHANNEL_PORT unset both tried to bind the identical
		// port and the second one crashed with FATAL ... bind: address
		// already in use.
		channelPort: envInt("DATAWATCH_CHANNEL_PORT", 0),
		apiURL:      envStr("DATAWATCH_API_URL", defaultAPIURL),
		token:       os.Getenv("DATAWATCH_TOKEN"),
		sessionID:   sessionID,

		caCertFile:         envStr("DATAWATCH_CA_CERT", defaultCACertPath()),
		insecureSkipVerify: envBool("DATAWATCH_CHANNEL_INSECURE_SKIP_VERIFY"),
		otherSession:       paneSession != "" && paneSession != sessionID,
	}
}

// defaultCACertPath is where the daemon writes its auto-generated
// certificate (internal/tlsutil ensureSelfSigned: <DataDir>/tls/server/cert.pem)
// for the default data directory.
func defaultCACertPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".datawatch", "tls", "server", "cert.pem")
}

func envBool(key string) bool {
	b, _ := strconv.ParseBool(os.Getenv(key))
	return b
}

// buildTLSConfig returns the TLS settings for calls to the daemon.
// Verification is on by default: the daemon's own certificate is added to
// the trusted roots, so its self-signed cert verifies. Skipping
// verification happens only when the operator sets
// DATAWATCH_CHANNEL_INSECURE_SKIP_VERIFY.
func buildTLSConfig(cfg config) *tls.Config {
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.insecureSkipVerify {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN DATAWATCH_CHANNEL_INSECURE_SKIP_VERIFY is set: the daemon's TLS certificate is NOT verified (use only against a loopback daemon)\n")
		tc.InsecureSkipVerify = true // operator opt-in, default false
		return tc
	}
	if cfg.caCertFile == "" {
		return tc
	}
	pem, err := os.ReadFile(cfg.caCertFile)
	if err != nil {
		// No readable daemon cert: plain HTTP or a CA-signed daemon cert
		// still works through the system roots.
		return tc
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN no certificate found in %s; using system roots\n", cfg.caCertFile)
		return tc
	}
	tc.RootCAs = pool
	return tc
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// ── bridge ──────────────────────────────────────────────────────────────────

// pendingMsg holds a buffered MCP notification waiting to be delivered once
// the MCP client has completed initialization.
type pendingMsg struct {
	method string
	params map[string]any
}

type bridge struct {
	cfg            config
	srv            *server.MCPServer
	actualPort     int
	notified       atomic.Bool
	taskMu         sync.Mutex
	mcpClientReady bool         // protected by taskMu
	pending        []pendingMsg // buffered until mcpClientReady
}

func (b *bridge) replyTool() mcpsdk.Tool {
	return mcpsdk.NewTool("reply",
		mcpsdk.WithDescription("Send a reply message back through the datawatch channel"),
		mcpsdk.WithString("text",
			mcpsdk.Required(),
			mcpsdk.Description("The reply text to send"),
		),
		mcpsdk.WithString("session_id",
			mcpsdk.Description("Optional: datawatch session ID to associate the reply with"),
		),
	)
}

func (b *bridge) handleReply(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	text, _ := req.RequireString("text")
	if text == "" {
		return mcpsdk.NewToolResultError("text is required"), nil
	}
	sessionID := req.GetString("session_id", "")
	if sessionID == "" {
		sessionID = b.cfg.sessionID
	}
	body := map[string]any{"text": text, "session_id": sessionID}
	if err := b.postToParent(ctx, "/api/channel/reply", body); err != nil {
		return mcpsdk.NewToolResultError(fmt.Sprintf("post reply: %v", err)), nil
	}
	return mcpsdk.NewToolResultText("Reply sent."), nil
}

// callParent is postToParent generalised for either GET or POST + a
// body-returning shape. v5.27.7 added; the existing postToParent stays
// for the fire-and-forget reply / ready / permission paths that don't
// need the response body.
func (b *bridge) callParent(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.cfg.apiURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.cfg.token)
	}
	client := &http.Client{Timeout: 30 * time.Second} // memory ops can be slow (embedding)
	resp, err := client.Do(req)
	if err != nil {
		// Operational visibility — parent timeout (the common mid-session MCP
		// failure, previously only visible client-side as an opaque error).
		fmt.Fprintf(os.Stderr, "[datawatch-channel] callParent %s %s failed: %v\n", method, path, err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("parent %s %s: %d %s", method, path, resp.StatusCode, string(out))
	}
	return out, nil
}

// httpHandler — accepts daemon→bridge POSTs on /send and /permission.
// Bound to 127.0.0.1 only; no auth (loopback only).
func (b *bridge) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var msg struct {
			Text      string `json:"text"`
			Source    string `json:"source"`
			SessionID string `json:"session_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
			return
		}
		if msg.Source == "" {
			msg.Source = "datawatch"
		}
		params := map[string]any{
			"content": msg.Text,
			"meta": map[string]any{
				"source":     msg.Source,
				"session_id": msg.SessionID,
			},
		}
		b.taskMu.Lock()
		ready := b.mcpClientReady
		if !ready {
			b.pending = append(b.pending, pendingMsg{method: "notifications/claude/channel", params: params})
		}
		b.taskMu.Unlock()
		delivery := "sent"
		if ready {
			b.srv.SendNotificationToAllClients("notifications/claude/channel", params)
		} else {
			delivery = "buffered"
			fmt.Fprintf(os.Stderr, "[datawatch-channel] /send: MCP client not ready, buffered notification\n")
		}
		// "sent" means handed to the MCP library, not that the client showed it.
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"delivery":%q}`, delivery)
	})
	mux.HandleFunc("/permission", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var msg struct {
			RequestID string `json:"request_id"`
			Behavior  string `json:"behavior"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
			return
		}
		b.srv.SendNotificationToAllClients("notifications/claude/channel/permission", map[string]any{
			"request_id": msg.RequestID,
			"behavior":   msg.Behavior,
		})
		writeJSONOK(w)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSONOK(w)
	})
	return mux
}

// notifyReady — POST /api/channel/ready so the parent learns the actual
// listening port (relevant when DATAWATCH_CHANNEL_PORT=0). Only ever
// logs once (b.notified guards the startup log line in main()'s error
// path); the actual POST is sendReady, which is safe to call repeatedly
// -- see readyHeartbeat below.
func (b *bridge) notifyReady() error {
	if !b.notified.CompareAndSwap(false, true) {
		return nil
	}
	return b.sendReady()
}

// sendReady does the actual POST /api/channel/ready. handleChannelReady
// (daemon side) just overwrites Session.ChannelReady/ChannelPort each
// time, so calling this repeatedly is idempotent and safe.
func (b *bridge) sendReady() error {
	if b.cfg.otherSession {
		// A copy of another session's bridge: it stays silent so the real
		// bridge keeps the session's port (see config.otherSession).
		return nil
	}
	body := map[string]any{
		"session_id": b.cfg.sessionID,
		"port":       b.actualPort,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return b.postToParent(ctx, "/api/channel/ready", body)
}

// readyHeartbeat (GH#174) — the bridge previously announced its port
// to the daemon exactly once, at startup. If the daemon later
// restarted, it forgot every session's ChannelReady/ChannelPort (that
// state lives in the daemon's own session store, not the bridge), and
// since the bridge never spoke again, "Waiting for MCP channel…" never
// cleared -- confirmed live: 2,435 sessions, 0 with bridge_alive, ports
// the daemon had on file didn't match what long-running bridges were
// actually listening on. Periodically re-sending the same idempotent
// POST self-heals within one interval regardless of root cause (daemon
// restart, a session record getting dropped, a network blip) instead
// of requiring the daemon to somehow rediscover already-alive bridges.
func (b *bridge) readyHeartbeat(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := b.sendReady(); err != nil {
				fmt.Fprintf(os.Stderr, "[datawatch-channel] WARN heartbeat re-announce failed: %v\n", err)
			}
		}
	}
}

func (b *bridge) postToParent(ctx context.Context, path string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.apiURL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if b.cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.cfg.token)
	}
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: buildTLSConfig(b.cfg)},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		buf, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("parent %s: %d %s", path, resp.StatusCode, string(buf))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func writeJSONOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// ── diagnostic helpers ───────────────────────────────────────────────────────

// probeDaemon does a quick GET /api/health against the configured API URL
// to verify the daemon is reachable before we attempt tool discovery.
func probeDaemon(cfg config) error {
	// GH#202 — DATAWATCH_API_URL's plain-http default (8080) 307-redirects
	// to the daemon's TLS port (8443) with a self-signed cert; the default
	// client's transport rejected it as x509: unknown authority, logging a
	// misleading WARN on every startup even though tool discovery (which
	// uses the same client settings elsewhere in this file) worked fine.
	// The daemon's own certificate is trusted as a root (buildTLSConfig).
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: buildTLSConfig(cfg)},
	}
	req, err := http.NewRequest(http.MethodGet, cfg.apiURL+"/api/health", nil)
	if err != nil {
		return err
	}
	if cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s/api/health: %w", cfg.apiURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("GET %s/api/health: HTTP %d — token may be wrong or missing (DATAWATCH_TOKEN)", cfg.apiURL, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("GET %s/api/health: HTTP %d %s", cfg.apiURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// isAddrInUse reports whether err is a "address already in use" bind error.
func isAddrInUse(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		var syscallErr *os.SyscallError
		if errors.As(opErr.Err, &syscallErr) {
			return errors.Is(syscallErr.Err, syscall.EADDRINUSE)
		}
		return errors.Is(opErr.Err, syscall.EADDRINUSE)
	}
	return false
}

// portOwner tries to identify the process holding a TCP port by reading
// /proc/net/tcp (Linux only). Returns an empty string on non-Linux or error.
func portOwner(port int) string {
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return "" // non-Linux or permission denied
	}
	defer func() { _ = f.Close() }()

	// /proc/net/tcp columns: sl local_address rem_address ...
	// local_address is hex "IP:PORT" in little-endian byte order.
	target := fmt.Sprintf("%04X", port)
	scanner := bufio.NewScanner(f)
	scanner.Scan() // skip header
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		parts := strings.SplitN(fields[1], ":", 2)
		if len(parts) == 2 && strings.EqualFold(parts[1], target) {
			// Found a listener on this port. Try to decode the inode → pid.
			if len(fields) >= 10 {
				inode := fields[9]
				if pid := inodeToPID(inode); pid != "" {
					return fmt.Sprintf("pid %s (%s)", pid, pidName(pid))
				}
			}
			return "unknown process (inode lookup failed)"
		}
	}
	return ""
}

// inodeToPID walks /proc/*/fd/* looking for a socket with the given inode.
func inodeToPID(inode string) string {
	target := "socket:[" + inode + "]"
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		fdDir := "/proc/" + e.Name() + "/fd"
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(fdDir + "/" + fd.Name())
			if err == nil && link == target {
				return e.Name()
			}
		}
	}
	return ""
}

// pidName reads /proc/<pid>/comm for the process name.
func pidName(pid string) string {
	data, err := os.ReadFile("/proc/" + pid + "/comm")
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(data))
}
