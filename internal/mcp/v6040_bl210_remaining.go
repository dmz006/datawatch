// v6.0.4 (BL210-remaining) — MCP coverage gap closures round 2.
//
// Operator-flagged 2026-04-29 audit found ~12 daemon REST endpoints with
// no MCP equivalent. Round 1 (v5.27.8) landed the memory/LLM/RTK/logs
// subset. This file closes the remaining gaps:
//
//   filter_list / filter_add / filter_delete / filter_toggle — detection filter CRUD
//   backends_list / backends_active              — backend info + reachability
//   session_set_state                            — manual state override
//   federation_sessions                          — aggregated sessions from peers
//   device_register / device_list / device_delete — mobile push token registry
//   files_list                                   — directory browser
//
// All forward to /api/* via the proxyJSON helper — no new daemon-side state.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"

	"github.com/dmz006/datawatch/internal/session"
)

// ── detection filters ─────────────────────────────────────────────────────────

func (s *Server) toolFilterList() mcpsdk.Tool {
	return mcpsdk.NewTool("filter_list",
		mcpsdk.WithDescription("List all detection filters (pattern/action rules applied to session output). Read-only."),
	)
}
func (s *Server) handleFilterList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyJSON(http.MethodGet, "/api/filters", nil)
	if err != nil {
		return toolError("filter_list", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolFilterAdd() mcpsdk.Tool {
	return mcpsdk.NewTool("filter_add",
		mcpsdk.WithDescription("Create an output filter. Pattern is a regex; action is alert or detect_prompt. Filters that type into a session (send_input, schedule) cannot be created here: only the operator makes those."),
		mcpsdk.WithString("pattern", mcpsdk.Required(), mcpsdk.Description("Regex pattern to match in session output")),
		mcpsdk.WithString("action", mcpsdk.Required(), mcpsdk.Description("Action: alert | detect_prompt")),
		mcpsdk.WithString("value", mcpsdk.Description("Alert body for the alert action")),
	)
}
func (s *Server) handleFilterAdd(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	body := map[string]string{
		"pattern": req.GetString("pattern", ""),
		"action":  req.GetString("action", ""),
		"value":   req.GetString("value", ""),
	}
	if session.FilterAction(body["action"]).TypesInput() {
		return toolErrorf("filter_add", "%s", mcpInputFilterRefusal), nil
	}
	out, err := s.proxyJSON(http.MethodPost, "/api/filters", body)
	if err != nil {
		return toolError("filter_add", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolFilterDelete() mcpsdk.Tool {
	return mcpsdk.NewTool("filter_delete",
		mcpsdk.WithDescription("Delete a detection filter by ID."),
		mcpsdk.WithString("id", mcpsdk.Required(), mcpsdk.Description("Filter ID (from filter_list)")),
	)
}
func (s *Server) handleFilterDelete(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("id", "")
	if id == "" {
		return toolErrorf("filter_delete", "id is required"), nil
	}
	out, err := s.proxyJSON(http.MethodDelete, fmt.Sprintf("/api/filters?id=%s", url.QueryEscape(id)), nil)
	if err != nil {
		return toolError("filter_delete", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolFilterToggle() mcpsdk.Tool {
	return mcpsdk.NewTool("filter_toggle",
		mcpsdk.WithDescription("Enable or disable an output filter by ID without deleting it. A filter that types into a session can be disabled here but only the operator can enable it."),
		mcpsdk.WithString("id", mcpsdk.Required(), mcpsdk.Description("Filter ID (from filter_list)")),
		mcpsdk.WithBoolean("enabled", mcpsdk.Required(), mcpsdk.Description("true to enable, false to disable")),
	)
}
func (s *Server) handleFilterToggle(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	enabled := req.GetBool("enabled", true)
	if enabled {
		if err := s.refuseEnablingInputFilter(req.GetString("id", "")); err != nil {
			return toolError("filter_toggle", err), nil
		}
	}
	body := map[string]interface{}{
		"id":      req.GetString("id", ""),
		"enabled": enabled,
	}
	out, err := s.proxyJSON(http.MethodPatch, "/api/filters", body)
	if err != nil {
		return toolError("filter_toggle", err), nil
	}
	return textOK(string(out)), nil
}

const mcpInputFilterRefusal = "a filter that types into a session is made and enabled by the operator (web, CLI or REST), not over MCP"

// refuseEnablingInputFilter fails closed: a list that cannot be read enables
// nothing.
func (s *Server) refuseEnablingInputFilter(id string) error {
	out, err := s.proxyJSON(http.MethodGet, "/api/filters", nil)
	if err != nil {
		return fmt.Errorf("cannot check the filter before enabling it: %w", err)
	}
	var list []session.FilterPattern
	if err := json.Unmarshal(out, &list); err != nil {
		return fmt.Errorf("cannot check the filter before enabling it: %w", err)
	}
	for _, f := range list {
		if f.ID == id && f.Action.TypesInput() {
			return errors.New(mcpInputFilterRefusal)
		}
	}
	return nil
}

// ── backends ──────────────────────────────────────────────────────────────────

func (s *Server) toolBackendsList() mcpsdk.Tool {
	return mcpsdk.NewTool("backends_list",
		mcpsdk.WithDescription("List all configured LLM backends with enabled/available status and cached version strings."),
	)
}
func (s *Server) handleBackendsList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyJSON(http.MethodGet, "/api/backends", nil)
	if err != nil {
		return toolError("backends_list", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolBackendsActive() mcpsdk.Tool {
	return mcpsdk.NewTool("backends_active",
		mcpsdk.WithDescription("Probe each enabled backend for reachability and return live version strings. Slower than backends_list (makes exec calls); use for health-check purposes."),
	)
}
func (s *Server) handleBackendsActive(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyJSON(http.MethodGet, "/api/backends/active", nil)
	if err != nil {
		return toolError("backends_active", err), nil
	}
	return textOK(string(out)), nil
}

// ── session state override ────────────────────────────────────────────────────

func (s *Server) toolSessionSetState() mcpsdk.Tool {
	return mcpsdk.NewTool("session_set_state",
		mcpsdk.WithDescription("Manually override a session's state. Valid states: running, waiting_input, complete, killed, failed, rate_limited. Use with care — bypasses normal lifecycle transitions. killed and failed are refused for a live session; use kill_session to end it."),
		mcpsdk.WithString("id", mcpsdk.Required(), mcpsdk.Description("Session ID")),
		mcpsdk.WithString("state", mcpsdk.Required(), mcpsdk.Description("New state: running | waiting_input | complete | killed | failed | rate_limited")),
	)
}
func (s *Server) handleSessionSetState(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	body := map[string]string{
		"id":    req.GetString("id", ""),
		"state": req.GetString("state", ""),
	}
	out, err := s.proxyJSON(http.MethodPost, "/api/sessions/state", body)
	if err != nil {
		return toolError("session_set_state", err), nil
	}
	return textOK(string(out)), nil
}

// ── federation sessions ───────────────────────────────────────────────────────

func (s *Server) toolFederationSessions() mcpsdk.Tool {
	return mcpsdk.NewTool("federation_sessions",
		mcpsdk.WithDescription("List sessions aggregated from all federated peers. Returns sessions visible across the observer federation mesh."),
		mcpsdk.WithString("peer", mcpsdk.Description("Filter to a specific peer hostname (empty = all peers)")),
		mcpsdk.WithString("state", mcpsdk.Description("Filter by session state (empty = all states)")),
	)
}
func (s *Server) handleFederationSessions(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	q := url.Values{}
	if v := req.GetString("peer", ""); v != "" {
		q.Set("peer", v)
	}
	if v := req.GetString("state", ""); v != "" {
		q.Set("state", v)
	}
	path := "/api/federation/sessions"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	out, err := s.proxyJSON(http.MethodGet, path, nil)
	if err != nil {
		return toolError("federation_sessions", err), nil
	}
	return textOK(string(out)), nil
}

// ── device registry ───────────────────────────────────────────────────────────

func (s *Server) toolDeviceRegister() mcpsdk.Tool {
	return mcpsdk.NewTool("device_register",
		mcpsdk.WithDescription("Register a mobile device for push notifications. Stores the FCM/APNS token linked to an alias."),
		mcpsdk.WithString("alias", mcpsdk.Required(), mcpsdk.Description("Device alias (e.g. 'my-phone')")),
		mcpsdk.WithString("token", mcpsdk.Required(), mcpsdk.Description("FCM or APNS push token")),
		mcpsdk.WithString("platform", mcpsdk.Description("Platform: android | ios (default: android)")),
	)
}
func (s *Server) handleDeviceRegister(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	body := map[string]string{
		"alias":    req.GetString("alias", ""),
		"token":    req.GetString("token", ""),
		"platform": req.GetString("platform", "android"),
	}
	out, err := s.proxyJSON(http.MethodPost, "/api/devices/register", body)
	if err != nil {
		return toolError("device_register", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolDeviceList() mcpsdk.Tool {
	return mcpsdk.NewTool("device_list",
		mcpsdk.WithDescription("List all registered push-notification devices (aliases + truncated tokens)."),
	)
}
func (s *Server) handleDeviceList(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyJSON(http.MethodGet, "/api/devices", nil)
	if err != nil {
		return toolError("device_list", err), nil
	}
	return textOK(string(out)), nil
}

func (s *Server) toolDeviceDelete() mcpsdk.Tool {
	return mcpsdk.NewTool("device_delete",
		mcpsdk.WithDescription("Deregister a device by ID (from device_list)."),
		mcpsdk.WithString("id", mcpsdk.Required(), mcpsdk.Description("Device ID from device_list")),
	)
}
func (s *Server) handleDeviceDelete(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	id := req.GetString("id", "")
	if id == "" {
		return toolErrorf("device_delete", "id is required"), nil
	}
	out, err := s.proxyJSON(http.MethodDelete, fmt.Sprintf("/api/devices/%s", url.PathEscape(id)), nil)
	if err != nil {
		return toolError("device_delete", err), nil
	}
	return textOK(string(out)), nil
}

// ── file browser ──────────────────────────────────────────────────────────────

func (s *Server) toolFilesList() mcpsdk.Tool {
	return mcpsdk.NewTool("files_list",
		mcpsdk.WithDescription("Browse the operator's configured project directory tree. Returns directory entries with type, size, and modification time."),
		mcpsdk.WithString("path", mcpsdk.Description("Subdirectory path relative to the project root (empty = root)")),
		mcpsdk.WithBoolean("hidden", mcpsdk.Description("Include hidden (dot) files (default false)")),
	)
}
func (s *Server) handleFilesList(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	q := url.Values{}
	if v := req.GetString("path", ""); v != "" {
		q.Set("path", v)
	}
	if req.GetBool("hidden", false) {
		q.Set("hidden", "true")
	}
	path := "/api/files"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	out, err := s.proxyJSON(http.MethodGet, path, nil)
	if err != nil {
		return toolError("files_list", err), nil
	}
	return textOK(string(out)), nil
}

// BL333 — files_upload: write a file to the federated file service.

func (s *Server) toolFilesUpload() mcpsdk.Tool {
	return mcpsdk.NewTool("files_upload",
		mcpsdk.WithDescription("Write a file to the federated file service (BL333). Provide the destination path and raw text content."),
		mcpsdk.WithString("path", mcpsdk.Required(), mcpsdk.Description("Absolute destination path within the file service root")),
		mcpsdk.WithString("content", mcpsdk.Required(), mcpsdk.Description("File content (UTF-8 text)")),
	)
}
func (s *Server) handleFilesUpload(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	body := map[string]string{
		"path":    req.GetString("path", ""),
		"content": req.GetString("content", ""),
	}
	out, err := s.proxyJSON(http.MethodPost, "/api/files/upload", body)
	if err != nil {
		return toolError("files_upload", err), nil
	}
	return textOK(string(out)), nil
}

// BL333 — files_delete: delete a file from the federated file service.

func (s *Server) toolFilesDelete() mcpsdk.Tool {
	return mcpsdk.NewTool("files_delete",
		mcpsdk.WithDescription("Delete a file from the federated file service (BL333)."),
		mcpsdk.WithString("path", mcpsdk.Required(), mcpsdk.Description("Absolute path of the file to delete")),
	)
}
func (s *Server) handleFilesDelete(_ context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	p := req.GetString("path", "")
	if p == "" {
		return toolErrorf("files_delete", "path is required"), nil
	}
	out, err := s.proxyJSON(http.MethodDelete, "/api/files", map[string]string{"path": p})
	if err != nil {
		return toolError("files_delete", err), nil
	}
	return textOK(string(out)), nil
}

// BL333 — files_meta: get storage overview for the federated file service.

func (s *Server) toolFilesMeta() mcpsdk.Tool {
	return mcpsdk.NewTool("files_meta",
		mcpsdk.WithDescription("Get storage overview for the federated file service (BL333): root path, per-peer and per-discussion file counts and byte totals."),
	)
}
func (s *Server) handleFilesMeta(_ context.Context, _ mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
	out, err := s.proxyJSON(http.MethodGet, "/api/files/meta", nil)
	if err != nil {
		return toolError("files_meta", err), nil
	}
	return textOK(string(out)), nil
}
