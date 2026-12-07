// BL220 — MCP surface parity gap closure (G11/G12/G13) — 2026-05-02.
//
// Three feature areas reachable via REST and config_set but lacking
// dedicated MCP tools with typed parameters and discovery docs:
//
//   detection     — prompt/completion/rate-limit/debounce config + health status
//   dns_channel   — DNS covert-channel config
//   proxy         — reverse-proxy connection pooling config
//
// _get tools: read from GET /api/config and return only the relevant section.
// _set tools: write via PUT /api/config (applyConfigPatch).  Gated behind
//             mcp.allow_self_config — same guard as the generic config_set tool.
// detection_status: read-only GET /api/diagnose; no permission gate.

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"

	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/proxy"
	"github.com/dmz006/datawatch/internal/settings"
)

// selfConfigGate is the BL110 permission gate: it returns a denied result if the allow_self_config
// alias (the builtin "self-config" capability group) is disabled, nil
// otherwise. Shared by all _config_set tools. The alias defaults to
// ENABLED (absent key = on); an explicit allow_self_config: false
// closes it.
func (s *Server) selfConfigGate() *mcpsdk.CallToolResult {
	if s.cfg == nil || !s.cfg.SelfConfigEnabled() {
		return mcpsdk.NewToolResultError(
			"permission denied: self-modify is disabled (mcp.allow_self_config: false) — remove the explicit false (the default is enabled) and restart to enable",
		)
	}
	return nil
}

// configSection reads GET /api/config and returns the named top-level section
// as a JSON string.  Returns the full body unchanged if parsing fails.
func (s *Server) configSection(section string) (string, error) {
	raw, err := s.proxyGet("/api/config", nil)
	if err != nil {
		return "", err
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(raw, &full); err != nil {
		return string(raw), nil
	}
	if sec, ok := full[section]; ok {
		return string(sec), nil
	}
	return "{}", nil
}

// ── detection_status ─────────────────────────────────────────────────────────

func (s *Server) toolDetectionStatus() mcpsdk.Tool {
	return mcpsdk.NewTool("detection_status",
		mcpsdk.WithDescription("Full system / eBPF health snapshot. Returns per-subsystem {name, ok, detail} checks including eBPF probe status. Read-only — no permission gate required."),
	)
}

func (s *Server) handleDetectionStatus(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyGet("/api/diagnose", nil)
	if err != nil {
		return toolError("detection_status", err), nil
	}
	return textOK(string(out)), nil
}

// ── detection_config_get ─────────────────────────────────────────────────────

func (s *Server) toolDetectionConfigGet() mcpsdk.Tool {
	return mcpsdk.NewTool("detection_config_get",
		mcpsdk.WithDescription("Read the global detection config: prompt/completion/rate-limit/input-needed pattern lists and debounce/cooldown timing. Per-LLM overrides are visible in get_config under each backend."),
	)
}

func (s *Server) handleDetectionConfigGet(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.configSection("detection")
	if err != nil {
		return toolError("detection_config_get", err), nil
	}
	return textOK(out), nil
}

// ── detection_config_set ─────────────────────────────────────────────────────

func (s *Server) toolDetectionConfigSet() mcpsdk.Tool {
	return mcpsdk.NewTool("detection_config_set",
		mcpsdk.WithDescription("Update global detection timing. Pattern lists (prompt_patterns, completion_patterns, rate_limit_patterns, input_needed_patterns) require JSON-array values — use config_set with key=detection.<field> for those. Requires mcp.allow_self_config=true."),
		mcpsdk.WithNumber("prompt_debounce", mcpsdk.Description("Seconds to wait after detecting a prompt before transitioning to waiting_input (0 = disabled). Default 3.")),
		mcpsdk.WithNumber("notify_cooldown", mcpsdk.Description("Minimum seconds between repeated needs-input notifications for the same session. Default 15.")),
		mcpsdk.WithNumber("alert_settle", mcpsdk.Description("Seconds a session must stay waiting_input before a needs-input alert/push is sent; returning to running cancels it. Default 45.")),
		mcpsdk.WithNumber("alert_repeat", mcpsdk.Description("Seconds an identical needs-input alert for the same session is suppressed. Default 300.")),
	)
}

func (s *Server) handleDetectionConfigSet(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigWrite); deny != nil {
		return deny, nil
	}
	if denied := s.selfConfigGate(); denied != nil {
		return denied, nil
	}
	patch := map[string]any{}
	if v := req.GetFloat("prompt_debounce", -1); v >= 0 {
		patch["detection.prompt_debounce"] = int(v)
	}
	if v := req.GetFloat("notify_cooldown", -1); v >= 0 {
		patch["detection.notify_cooldown"] = int(v)
	}
	if v := req.GetFloat("alert_settle", -1); v >= 0 {
		patch["detection.alert_settle"] = int(v)
	}
	if v := req.GetFloat("alert_repeat", -1); v >= 0 {
		patch["detection.alert_repeat"] = int(v)
	}
	if len(patch) == 0 {
		return textOK("no fields provided — nothing updated"), nil
	}
	out, err := s.proxyJSON(http.MethodPut, "/api/config", patch)
	if err != nil {
		return toolError("detection_config_set", err), nil
	}
	return textOK(string(out)), nil
}

// ── dns_channel_config_get ───────────────────────────────────────────────────

func (s *Server) toolDNSChannelConfigGet() mcpsdk.Tool {
	return mcpsdk.NewTool("dns_channel_config_get",
		mcpsdk.WithDescription("Read the DNS covert-channel config: enabled, mode (server|client), domain, listen, upstream, TTL, poll_interval, rate_limit. Secret is masked."),
	)
}

func (s *Server) handleDNSChannelConfigGet(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.configSection("dns_channel")
	if err != nil {
		return toolError("dns_channel_config_get", err), nil
	}
	return textOK(out), nil
}

// ── dns_channel_config_set ───────────────────────────────────────────────────

func (s *Server) toolDNSChannelConfigSet() mcpsdk.Tool {
	return mcpsdk.NewTool("dns_channel_config_set",
		mcpsdk.WithDescription("Update DNS covert-channel configuration. Requires mcp.allow_self_config=true. Daemon restart needed for listen/domain changes to take effect."),
		mcpsdk.WithBoolean("enabled", mcpsdk.Description("Enable or disable the DNS channel.")),
		mcpsdk.WithString("mode", mcpsdk.Description("server or client")),
		mcpsdk.WithString("domain", mcpsdk.Description("Authoritative subdomain (e.g. ctl.example.com)")),
		mcpsdk.WithString("listen", mcpsdk.Description("Server UDP/TCP bind address (default :53)")),
		mcpsdk.WithString("upstream", mcpsdk.Description("Client resolver address (e.g. 8.8.8.8:53)")),
		mcpsdk.WithString("secret", mcpsdk.Description("HMAC-SHA256 shared secret")),
		mcpsdk.WithNumber("ttl", mcpsdk.Description("DNS response TTL in seconds (0 = non-cacheable)")),
		mcpsdk.WithNumber("max_response_size", mcpsdk.Description("Max response bytes before truncation (default 512)")),
		mcpsdk.WithString("poll_interval", mcpsdk.Description("Client polling interval (e.g. 5s, default 5s)")),
		mcpsdk.WithNumber("rate_limit", mcpsdk.Description("Max queries per IP per minute (0 = unlimited, default 30)")),
	)
}

func (s *Server) handleDNSChannelConfigSet(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigWrite); deny != nil {
		return deny, nil
	}
	if denied := s.selfConfigGate(); denied != nil {
		return denied, nil
	}
	patch := map[string]any{}
	// Booleans: mcpsdk returns false as default — only set if explicitly supplied.
	// Type-assert Arguments to map[string]any before checking key presence.
	if args, ok := req.Params.Arguments.(map[string]any); ok {
		if v, exists := args["enabled"]; exists && v != nil {
			patch["dns_channel.enabled"] = req.GetBool("enabled", false)
		}
	}
	if v := req.GetString("mode", ""); v != "" {
		patch["dns_channel.mode"] = v
	}
	if v := req.GetString("domain", ""); v != "" {
		patch["dns_channel.domain"] = v
	}
	if v := req.GetString("listen", ""); v != "" {
		patch["dns_channel.listen"] = v
	}
	if v := req.GetString("upstream", ""); v != "" {
		patch["dns_channel.upstream"] = v
	}
	if v := req.GetString("secret", ""); v != "" {
		patch["dns_channel.secret"] = v
	}
	if v := req.GetFloat("ttl", -1); v >= 0 {
		patch["dns_channel.ttl"] = int(v)
	}
	if v := req.GetFloat("max_response_size", -1); v >= 0 {
		patch["dns_channel.max_response_size"] = int(v)
	}
	if v := req.GetString("poll_interval", ""); v != "" {
		patch["dns_channel.poll_interval"] = v
	}
	if v := req.GetFloat("rate_limit", -1); v >= 0 {
		patch["dns_channel.rate_limit"] = int(v)
	}
	if len(patch) == 0 {
		return textOK("no fields provided — nothing updated"), nil
	}
	out, err := s.proxyJSON(http.MethodPut, "/api/config", patch)
	if err != nil {
		return toolError("dns_channel_config_set", err), nil
	}
	return textOK(string(out)), nil
}

// ── proxy_config_get ─────────────────────────────────────────────────────────

func (s *Server) toolProxyConfigGet() mcpsdk.Tool {
	return mcpsdk.NewTool("proxy_config_get",
		mcpsdk.WithDescription("Read reverse-proxy aggregation config: enabled, health_interval, request_timeout, offline_queue_size, circuit_breaker_threshold, circuit_breaker_reset."),
	)
}

func (s *Server) handleProxyConfigGet(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.configSection("proxy")
	if err != nil {
		return toolError("proxy_config_get", err), nil
	}
	return textOK(out), nil
}

// ── proxy_config_set ─────────────────────────────────────────────────────────

func (s *Server) toolProxyConfigSet() mcpsdk.Tool {
	opts := []mcpsdk.ToolOption{
		mcpsdk.WithDescription("Update reverse-proxy aggregation config. Requires mcp.allow_self_config=true."),
	}
	for _, st := range ProxySettings() {
		name := strings.TrimPrefix(st.Key, "proxy.")
		if st.Type.Kind == settings.Bool {
			opts = append(opts, mcpsdk.WithBoolean(name, mcpsdk.Description("Enable or disable proxy aggregation mode.")))
		} else {
			opts = append(opts, mcpsdk.WithNumber(name, mcpsdk.Description(ProxySettingHelp(st)+".")))
		}
	}
	return mcpsdk.NewTool("proxy_config_set", opts...)
}

// ProxySettings are the table's proxy settings, in the order the config template has always listed them.
func ProxySettings() []settings.Setting {
	proxy.DeclareSettings()
	order := []string{"proxy.enabled", "proxy.health_interval", "proxy.request_timeout",
		"proxy.offline_queue_size", "proxy.circuit_breaker_threshold", "proxy.circuit_breaker_reset"}
	// A key the list does not name goes last, so a new setting is never left out.
	rank := func(s settings.Setting) int {
		if i := slices.Index(order, s.Key); i >= 0 {
			return i
		}
		return len(order)
	}
	out := slices.DeleteFunc(settings.All(), func(s settings.Setting) bool { return !strings.HasPrefix(s.Key, "proxy.") })
	slices.SortStableFunc(out, func(a, b settings.Setting) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

// ProxySettingHelp is the help text of a number's command flag and tool parameter.
func ProxySettingHelp(s settings.Setting) string {
	text := s.Description
	if s.Key == "proxy.offline_queue_size" {
		text += " when offline"
	}
	return fmt.Sprintf("%s (default %v)", text, s.Default)
}

func (s *Server) handleProxyConfigSet(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	if deny := mcpFedCap(ctx, federation.CapConfigWrite); deny != nil {
		return deny, nil
	}
	if denied := s.selfConfigGate(); denied != nil {
		return denied, nil
	}
	patch := map[string]any{}
	args, _ := req.Params.Arguments.(map[string]any)
	for _, st := range ProxySettings() {
		name := strings.TrimPrefix(st.Key, "proxy.")
		if st.Type.Kind == settings.Bool {
			if args[name] != nil {
				patch[st.Key] = req.GetBool(name, false)
			}
		} else if v := req.GetFloat(name, -1); v >= 0 {
			patch[st.Key] = int(v)
		}
	}
	if len(patch) == 0 {
		return textOK("no fields provided — nothing updated"), nil
	}
	out, err := s.proxyJSON(http.MethodPut, "/api/config", patch)
	if err != nil {
		return toolError("proxy_config_set", err), nil
	}
	return textOK(string(out)), nil
}
