'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { makeStubElement, buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

const NEW_KEYS = [
 [
  "load_about_orphaned_tmux_kill_all_orphaned",
  "Kill all orphaned"
 ],
 [
  "load_about_orphaned_tmux_no_orphan_sessions_detected",
  "No orphan tmux sessions detected."
 ],
 [
  "load_agents_config_bootstrap_token_ttl_s",
  "Bootstrap token TTL (s)"
 ],
 [
  "load_agents_config_callback_url",
  "Callback URL"
 ],
 [
  "load_agents_config_default_docker_set_podman_rootless",
  "Default \"docker\"; set to \"podman\" for rootless."
 ],
 [
  "load_agents_config_default_kubectl_set_oc_openshift",
  "Default \"kubectl\"; set to \"oc\" for OpenShift or a vendored path."
 ],
 [
  "load_agents_config_docker_binary",
  "Docker binary"
 ],
 [
  "load_agents_config_hard_cap_on_time_worker_has",
  "Hard cap on time a worker has to call /api/agents/bootstrap. Default 60."
 ],
 [
  "load_agents_config_how_long_bootstrap_tokens_stay_valid",
  "How long bootstrap tokens stay valid. Default 300."
 ],
 [
  "load_agents_config_image_prefix",
  "Image prefix"
 ],
 [
  "load_agents_config_image_tag",
  "Image tag"
 ],
 [
  "load_agents_config_kubectl_binary",
  "kubectl binary"
 ],
 [
  "load_agents_config_load_failed",
  "load failed"
 ],
 [
  "load_agents_config_registry_path_prepended_image_names",
  "Registry path prepended to image names. Example: harbor.example.com/datawatch"
 ],
 [
  "load_agents_config_tag_pulled_empty_falls_back",
  "Tag pulled. Empty falls back to \"v\" + daemon version. Use \"latest\" for cutting edge."
 ],
 [
  "load_agents_config_url_workers_dial_home_to",
  "URL workers dial home to. Empty = derive from server bind. Required when daemon binds 0.0.0.0 (Pods can't reach 0.0.0.0)."
 ],
 [
  "load_agents_config_worker_bootstrap_deadline_s",
  "Worker bootstrap deadline (s)"
 ],
 [
  "render_backend_select_not_configured",
  "%1$s (not configured)"
 ],
 [
  "render_settings_view_64_hex_characters_accepted",
  "64 hex characters (AB:CD:… accepted)"
 ],
 [
  "render_settings_view_action_notify_sends_message_another_session",
  "Action {notify} sends a message to another named session."
 ],
 [
  "render_settings_view_action_restart_relaunches_session_same_task",
  "Action {restart} relaunches the session with the same task."
 ],
 [
  "render_settings_view_add_exit_hook",
  "Add Exit Hook"
 ],
 [
  "render_settings_view_add_federation_peer",
  "Add Federation Peer"
 ],
 [
  "render_settings_view_admin_api_key_or_secret_name",
  "Admin API key (or ${secret:name})"
 ],
 [
  "render_settings_view_ai_orchestration",
  "AI Orchestration"
 ],
 [
  "render_settings_view_alert_create_system_alert",
  "alert — create system alert"
 ],
 [
  "render_settings_view_alert_rules",
  "Alert Rules"
 ],
 [
  "render_settings_view_auth_key_or_secret_name",
  "Auth key (or ${secret:name})"
 ],
 [
  "render_settings_view_authentication",
  "Authentication"
 ],
 [
  "render_settings_view_auto_refresh_every_30s_read_only",
  "Auto-refresh every 30s · read-only"
 ],
 [
  "render_settings_view_automata_orchestrator",
  "Automata Orchestrator"
 ],
 [
  "render_settings_view_autonomous_config",
  "Autonomous Config"
 ],
 [
  "render_settings_view_backend_artifact_lifecycle",
  "Backend Artifact Lifecycle"
 ],
 [
  "render_settings_view_bearer_token",
  "Bearer token"
 ],
 [
  "render_settings_view_claimed",
  "claimed"
 ],
 [
  "render_settings_view_cluster_profiles",
  "Cluster Profiles"
 ],
 [
  "render_settings_view_comma_separated_channel_addresses_monitors",
  "Comma-separated channel addresses this peer monitors"
 ],
 [
  "render_settings_view_command_text_eg_y",
  "Command text (e.g. y)"
 ],
 [
  "render_settings_view_communication_configuration",
  "Communication Configuration"
 ],
 [
  "render_settings_view_complete",
  "complete"
 ],
 [
  "render_settings_view_config_for_ephemeral_container_workers",
  "Config for ephemeral container workers spawned via Project Profile + Cluster Profile."
 ],
 [
  "render_settings_view_container_workers",
  "Container Workers"
 ],
 [
  "render_settings_view_cooldown_seconds_default_300",
  "Cooldown seconds (default 300)"
 ],
 [
  "render_settings_view_cost_rates_usd_1k_tokens",
  "Cost Rates (USD / 1K tokens)"
 ],
 [
  "render_settings_view_cpu_pct_cpu",
  "cpu_pct — CPU %"
 ],
 [
  "render_settings_view_datawatch_can_manage_llm_backend",
  "datawatch can manage LLM backend file artifacts (aider cache, goose sessions, etc.) in your project directories."
 ],
 [
  "render_settings_view_detect_prompt_mark_session_waiting",
  "detect_prompt — mark session as waiting for input"
 ],
 [
  "render_settings_view_detection_filters",
  "Detection Filters"
 ],
 [
  "render_settings_view_device_aliases",
  "Device Aliases"
 ],
 [
  "render_settings_view_discussion_id_eg_sprint_42",
  "discussion-id (e.g. sprint-42)"
 ],
 [
  "render_settings_view_eg_prod_pi",
  "e.g. prod, pi"
 ],
 [
  "render_settings_view_eg_searxng_primary_brave_fallback",
  "e.g. searxng-primary, brave-fallback"
 ],
 [
  "render_settings_view_eg_worker",
  "e.g. worker"
 ],
 [
  "render_settings_view_exit_hooks",
  "Exit Hooks"
 ],
 [
  "render_settings_view_exit_hooks_fire_when_named_session",
  "Exit hooks fire when a named session goes zombie (Claude process exits) or enters failed/killed state."
 ],
 [
  "render_settings_view_federated_peer_mcp_sse_auth_cbac",
  "Federated peer (MCP SSE auth + CBAC)"
 ],
 [
  "render_settings_view_filter_role",
  "Filter role"
 ],
 [
  "render_settings_view_filter_state",
  "Filter state"
 ],
 [
  "render_settings_view_gpu_pct_gpu",
  "gpu_pct — GPU %"
 ],
 [
  "render_settings_view_greater_than",
  "> — greater than"
 ],
 [
  "render_settings_view_greater_than_or_equal",
  ">= — greater than or equal"
 ],
 [
  "render_settings_view_join_beta_on_google_play",
  "Join Beta on Google Play"
 ],
 [
  "render_settings_view_join_testflight_beta",
  "Join TestFlight Beta"
 ],
 [
  "render_settings_view_label_optional",
  "%1$s (optional)"
 ],
 [
  "render_settings_view_leave_blank_to_use_session_root_path",
  "Leave blank to use session.root_path or home directory."
 ],
 [
  "render_settings_view_less_than",
  "< — less than"
 ],
 [
  "render_settings_view_less_than_or_equal",
  "<= — less than or equal"
 ],
 [
  "render_settings_view_load_prompts",
  "Load Prompts"
 ],
 [
  "render_settings_view_load_resources",
  "Load Resources"
 ],
 [
  "render_settings_view_long_press_to_refresh_server_connection",
  "Long-press to refresh server connection"
 ],
 [
  "render_settings_view_mem_pct_memory",
  "mem_pct — Memory %"
 ],
 [
  "render_settings_view_message_optional",
  "Message (optional)"
 ],
 [
  "render_settings_view_name_eg_approve",
  "Name (e.g. approve)"
 ],
 [
  "render_settings_view_name_eg_high_cpu",
  "Name (e.g. high-cpu)"
 ],
 [
  "render_settings_view_net_rx_bps_net_rx_bps",
  "net_rx_bps — Net RX bps"
 ],
 [
  "render_settings_view_net_tx_bps_net_tx_bps",
  "net_tx_bps — Net TX bps"
 ],
 [
  "render_settings_view_notifications",
  "Notifications"
 ],
 [
  "render_settings_view_notifications_blocked_check_browser_settings",
  "Notifications blocked (check browser settings)"
 ],
 [
  "render_settings_view_notifications_enabled",
  "Notifications enabled"
 ],
 [
  "render_settings_view_notifications_not_yet_requested",
  "Notifications not yet requested"
 ],
 [
  "render_settings_view_notify_send_message_another_session",
  "notify — send message to another session"
 ],
 [
  "render_settings_view_open_signal_on_your_phone",
  "Open Signal on your phone"
 ],
 [
  "render_settings_view_openapi_spec",
  "OpenAPI Spec"
 ],
 [
  "render_settings_view_opt_this_peer_into_fingerprint_exchange",
  "Opt this peer into the resource-fingerprint exchange so matching resources surface as confirm/reject suggestions (off by default)"
 ],
 [
  "render_settings_view_optional_bearer_token",
  "(optional bearer token)"
 ],
 [
  "render_settings_view_output_filters",
  "Output Filters"
 ],
 [
  "render_settings_view_payload_json_eg_task",
  "Payload JSON (e.g. {\"task\":\"do thing\"})"
 ],
 [
  "render_settings_view_pipeline_manager",
  "Pipeline Manager"
 ],
 [
  "render_settings_view_plugin_manager",
  "Plugin Manager"
 ],
 [
  "render_settings_view_plus_add_command",
  "+ Add Command"
 ],
 [
  "render_settings_view_plus_add_exit_hook",
  "+ Add Exit Hook"
 ],
 [
  "render_settings_view_plus_add_filter",
  "+ Add Filter"
 ],
 [
  "render_settings_view_plus_add_rule",
  "+ Add Rule"
 ],
 [
  "render_settings_view_plus_push_work_item",
  "+ Push Work Item"
 ],
 [
  "render_settings_view_project_profiles",
  "Project Profiles"
 ],
 [
  "render_settings_view_proxy_resilience",
  "Proxy Resilience"
 ],
 [
  "render_settings_view_push_item",
  "Push Item"
 ],
 [
  "render_settings_view_push_notifications",
  "Push Notifications"
 ],
 [
  "render_settings_view_regex_pattern_eg_datawatch_rate_limited",
  "Regex pattern (e.g. DATAWATCH_RATE_LIMITED)"
 ],
 [
  "render_settings_view_registered_federation_peers_capability_cbac",
  "Registered federation peers with capability-based access control (CBAC)"
 ],
 [
  "render_settings_view_request_permission",
  "Request Permission"
 ],
 [
  "render_settings_view_restart_relaunch_same_task",
  "restart — relaunch with same task"
 ],
 [
  "render_settings_view_role_eg_worker",
  "Role (e.g. worker)"
 ],
 [
  "render_settings_view_routing_rules",
  "Routing Rules"
 ],
 [
  "render_settings_view_rss_bytes_rss_bytes",
  "rss_bytes — RSS bytes"
 ],
 [
  "render_settings_view_save_command",
  "Save Command"
 ],
 [
  "render_settings_view_save_filter",
  "Save Filter"
 ],
 [
  "render_settings_view_save_rule",
  "Save Rule"
 ],
 [
  "render_settings_view_saved_commands",
  "Saved Commands"
 ],
 [
  "render_settings_view_scale_down_scale_down",
  "scale_down — scale down"
 ],
 [
  "render_settings_view_scale_up_scale_up",
  "scale_up — scale up"
 ],
 [
  "render_settings_view_schedule_queue_command_next_prompt",
  "schedule — queue command for next prompt"
 ],
 [
  "render_settings_view_searxng_self_hosted",
  "SearXNG (self-hosted)"
 ],
 [
  "render_settings_view_send_input_send_text_to_session",
  "send_input — send text to session"
 ],
 [
  "render_settings_view_session_name_to_watch_exact",
  "Session name to watch (exact)"
 ],
 [
  "render_settings_view_session_templates",
  "Session Templates"
 ],
 [
  "render_settings_view_settings_linked_devices_link_new_device",
  "Settings → Linked Devices → Link New Device"
 ],
 [
  "render_settings_view_some_keys_need_daemon_restart",
  "Some keys (image_prefix, image_tag, callback_url, *_bin) require a daemon restart to take effect — the daemon's {reload} response flags this."
 ],
 [
  "render_settings_view_source_filter_optional",
  "Source filter (optional)"
 ],
 [
  "render_settings_view_system_documentation_diagrams",
  "System documentation & diagrams"
 ],
 [
  "render_settings_view_target_session_name_for_notify",
  "Target session name (for notify)"
 ],
 [
  "render_settings_view_threshold_eg_90",
  "Threshold (e.g. 90)"
 ],
 [
  "render_settings_view_token_for_this_browser_session",
  "Token for this browser session"
 ],
 [
  "render_settings_view_uncompleted_items_lease_expires",
  "Uncompleted items whose lease expires automatically return to pending."
 ],
 [
  "render_settings_view_usage_billing",
  "Usage billing"
 ],
 [
  "render_settings_view_wal_backed_durable_queue_sessions",
  "WAL-backed durable queue. Sessions holding a role claim items atomically."
 ],
 [
  "render_settings_view_window_seconds_default_60",
  "Window seconds (default 60)"
 ],
 [
  "render_settings_view_work_queue",
  "Work Queue"
 ],
 [
  "save_agents_config_container_worker_config_saved",
  "Container Worker config saved (some keys need restart to apply)"
 ],
 [
  "sliding_switch_html_click_to_retry",
  "%1$s — click to retry"
 ]
];

const REUSED_KEYS = ["nav_plugins", "websearch_provider_add_btn", "server_picker_modal_title", "alerts_refresh_btn", "secrets_desc_placeholder", "alert_chip_all", "dash_series_state_pending", "dash_series_state_failed", "about_mcp_tools_summary", "server_add_btn", "btn_save", "btn_cancel", "federation_peer_name_label", "federation_peer_url_label", "server_token_label", "tailscale_enabled_label", "tailscale_coordinator_label", "tailscale_image_label", "settings_status_label", "tag_registry_title", "server_tls_cert_fingerprint_label", "common_save_failed_detail", "new_prd_inherit", "settings_finished_oneshots_unavailable", "settings_finished_oneshots_confirm", "settings_finished_oneshots_failed", "config_viewer_edit", "config_viewer_cancel", "btn_save"];

const SETTINGS_OLD_TEXTS = ["64 hex characters (AB:CD:… accepted)", "Action {notify} sends a message to another named session.", "Action {restart} relaunches the session with the same task.", "Add Exit Hook", "Add Federation Peer", "Admin API key (or ${secret:name})", "AI Orchestration", "alert — create system alert", "Alert Rules", "Auth key (or ${secret:name})", "Authentication", "Auto-refresh every 30s · read-only", "Automata Orchestrator", "Autonomous Config", "Backend Artifact Lifecycle", "Bearer token", "claimed", "Cluster Profiles", "Comma-separated channel addresses this peer monitors", "Command text (e.g. y)", "Communication Configuration", "complete", "Config for ephemeral container workers spawned via Project Profile + Cluster Profile.", "Container Workers", "Cooldown seconds (default 300)", "Cost Rates (USD / 1K tokens)", "cpu_pct — CPU %", "datawatch can manage LLM backend file artifacts (aider cache, goose sessions, etc.) in your project directories.", "detect_prompt — mark session as waiting for input", "Detection Filters", "Device Aliases", "discussion-id (e.g. sprint-42)", "e.g. prod, pi", "e.g. searxng-primary, brave-fallback", "e.g. worker", "Exit Hooks", "Exit hooks fire when a named session goes zombie (Claude process exits) or enters failed/killed state.", "Federated peer (MCP SSE auth + CBAC)", "Filter role", "Filter state", "gpu_pct — GPU %", "> — greater than", ">= — greater than or equal", "Join Beta on Google Play", "Join TestFlight Beta", "%1$s (optional)", "Leave blank to use session.root_path or home directory.", "< — less than", "<= — less than or equal", "Load Prompts", "Load Resources", "Long-press to refresh server connection", "mem_pct — Memory %", "Message (optional)", "Name (e.g. approve)", "Name (e.g. high-cpu)", "net_rx_bps — Net RX bps", "net_tx_bps — Net TX bps", "Notifications", "Notifications blocked (check browser settings)", "Notifications enabled", "Notifications not yet requested", "notify — send message to another session", "Open Signal on your phone", "OpenAPI Spec", "Opt this peer into the resource-fingerprint exchange so matching resources surface as confirm/reject suggestions (off by default)", "(optional bearer token)", "Output Filters", "Payload JSON (e.g. {\"task\":\"do thing\"})", "Pipeline Manager", "Plugin Manager", "+ Add Command", "+ Add Exit Hook", "+ Add Filter", "+ Add Rule", "+ Push Work Item", "Project Profiles", "Proxy Resilience", "Push Item", "Push Notifications", "Regex pattern (e.g. DATAWATCH_RATE_LIMITED)", "Registered federation peers with capability-based access control (CBAC)", "Request Permission", "restart — relaunch with same task", "Role (e.g. worker)", "Routing Rules", "rss_bytes — RSS bytes", "Save Command", "Save Filter", "Save Rule", "Saved Commands", "scale_down — scale down", "scale_up — scale up", "schedule — queue command for next prompt", "SearXNG (self-hosted)", "send_input — send text to session", "Session name to watch (exact)", "Session Templates", "Settings → Linked Devices → Link New Device", "Some keys (image_prefix, image_tag, callback_url, *_bin) require a daemon restart to take effect — the daemon's {reload} response flags this.", "Source filter (optional)", "System documentation & diagrams", "Target session name (for notify)", "Threshold (e.g. 90)", "Token for this browser session", "Uncompleted items whose lease expires automatically return to pending.", "Usage billing", "WAL-backed durable queue. Sessions holding a role claim items atomically.", "Window seconds (default 60)", "Work Queue"];

const REUSED_OLD_TEXTS = ["Plugins", "Add Provider", "Servers", "Refresh", "Description (optional)", "all", "pending", "failed", "MCP Tools", "Add Server", "Save", "Cancel", "Name", "URL", "Token", "Sidecar enabled", "Coordinator URL (headscale)", "Sidecar image", "Status", "Tag Registry", "Certificate fingerprint (SHA-256 pin)"];

const REMOVED_FALLBACKS_SETTINGS = ["API key", "About", "Add / Update Secret", "Add Peer", "Add Provider", "Add Server", "Algorithm Mode", "All (hot-reloadable config)", "Android: closed testing, pending Google review — the opt-in/install links below may not load the app yet until it clears. Join the tester group above, then {opt_in}, then {install} (the listing appears after you opt in, once review clears) and stay opted in for 14 days (need 12 testers). iOS: {testflight} — install TestFlight from the App Store, open the link, tap Accept, then Install.", "Auto (browser default)", "Automata", "Browser token", "Cancel", "Capabilities", "Certificate fingerprint (SHA-256 pin)", "Channel Identity", "Channel Routing", "Check now", "Checking…", "Clears this app's saved settings and cached files in this browser, then reloads. It never touches running sessions.", "Click Refresh to load status", "Community Plugins", "Compute", "Compute Nodes", "Config Viewer", "Connected", "Copy", "Council Mode", "Daemon", "Dark", "Default results per query", "Description (optional)", "Disconnected", "Discussion Scopes", "Docs Search", "Edit", "Enabled", "Engine (comma-separated, default bing)", "Evals", "Export YAML", "Federated Observer", "Federation Peers", "File Service", "File service root", "Finished one-shot sessions", "Generate & Push ACL", "Generate ACL", "Generate Auth Key", "Guardrail Library", "Guardrail Profiles", "Identity", "LLMs", "Language", "Light", "Link Device", "MCP Channel", "MCP SSE bearer token", "MCP Tools", "Mesh Status", "Minimum Ollama overrides", "Mobile app", "Mode + peers", "Model pull consent", "Name", "New Discussion", "Observer pull", "Only for a self-signed/local-dev peer on a trusted network", "Only for a self-signed/local-dev server on a trusted network", "Open Observer view →", "Open Observer view: shape A/B/C config + Federated Peers card + per-peer stats", "Opt this peer into the observer pull protocol: the daemon fetches the peer's v2 stats on an interval instead of waiting for the peer to push them (off by default).", "Orphaned tmux sessions", "Pending resource matches", "Pending sources awaiting trust", "Per-fetch timeout in seconds for this peer; blank uses the server default.", "Pin the exact certificate of this peer: connections are only accepted against this SHA-256 fingerprint. Cannot be combined with skipping certificate verification.", "Pin the exact certificate of this server: connections are only accepted against this SHA-256 fingerprint. Cannot be combined with skipping certificate verification.", "Plugin services", "Priority (try order, lower first)", "Project", "Prompts", "Pull interval (sec)", "Pull timeout (sec)", "Recent Firings", "Refresh", "Reload", "Remote Servers", "Requirements report", "Reset browser state", "Resource fingerprint exchange", "Resources", "Restart", "Retry Profiles", "Sampling", "Save", "Save & Reconnect", "Save Secret", "Scopes (e.g. agent:ci-runner, plugin:gh-hooks) — leave blank for universal", "SearXNG URL", "Search", "Search the docs corpus from the AI surface (REST/MCP/CLI/comm/PWA). Skills + plugins must be opted-in below before their docs land in the index.", "Seconds between pull fetches for this peer; blank uses the server default.", "Secrets Store", "Secrets are already redacted server-side (\"***\") — editing a redacted field leaves the real value untouched; only change the fields you mean to.", "Server bearer token", "Sessions", "Signal Device", "Skill Registries", "Skip TLS certificate verification", "Status", "Storage overview", "Subsystem reload", "System", "TLS certificate verification is disabled for this peer — use only on a trusted network.", "TLS certificate verification is disabled for this server — use only on a trusted network.", "Tags (git, cloud…)", "Tailscale Configuration", "Templates", "The Observer view holds: shape A/B/C deployment toggle · push targets · peer registry CRUD (mint/revoke bearer tokens) · per-peer stats with last-push age. CLI parity: <code>datawatch observer peer …</code>. Comm parity: <code>peers …</code>.", "Theme", "This server", "Token", "Trusted sources", "Type", "Type Registry", "Type a question or keyword…", "URL", "Update", "Upload file", "Value", "Version", "Web Search Providers", "Workload Roles", "channel-id-or-pattern", "default", "in store", "install from Google Play", "join the public TestFlight beta", "literal or ${secret:name} — write-only, never shown again", "opt in on Play", "↻ Replay splash"];

const SAME_AS_ENGLISH = {
 "render_settings_view_notifications": {
  "fr": "the French word for notifications is Notifications"
 },
 "render_settings_view_cpu_pct_cpu": {
  "de": "metric id and unit only; the abbreviation CPU is the same word",
  "es": "metric id and unit only; the abbreviation CPU is the same word",
  "fr": "metric id and unit only; the abbreviation CPU is the same word",
  "ja": "metric id and unit only; the abbreviation CPU is the same word"
 },
 "render_settings_view_gpu_pct_gpu": {
  "de": "metric id and unit only; the abbreviation GPU is the same word",
  "es": "metric id and unit only; the abbreviation GPU is the same word",
  "fr": "metric id and unit only; the abbreviation GPU is the same word",
  "ja": "metric id and unit only; the abbreviation GPU is the same word"
 },
 "render_settings_view_label_optional": {
  "de": "optional is the German word as well"
 }
};

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function placeholders(s) {
  return (String(s).match(/%\d+\$[sdv]|\{[a-z_]+\}/g) || []).sort().join(',');
}

function pseudo() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = (String(en[k]).match(/%\d+\$[sdv]/g) || []).sort();
    out[k] = '⟦' + k + '⟧' + (ph.length ? ' ' + ph.join(' ') : '');
  }
  return out;
}

function emptyBundle() {
  const out = {};
  for (const k of Object.keys(bundle('en'))) out[k] = '';
  return out;
}

function boot(bundleObj, byId) {
  const view = makeStubElement();
  const ids = Object.assign({ view }, byId || {});
  const sb = buildSandbox({ byId: ids });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.fetch = () => Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}), text: () => Promise.resolve('') });
  return { sb, view };
}

function esc(s) {
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function rx(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function showsText(html, text) {
  if (text.length >= 14) return html.includes(text) || html.includes(esc(text));
  const forms = [text, esc(text)].map(rx).join('|');
  return new RegExp('>\\s*(?:' + forms + ')\\s*<|(?:placeholder|title|aria-label|alt)="(?:' + forms + ')"').test(html);
}

const FROM_MODULE_CONSTANTS = ['Notifications', 'Sessions'];

function unexpectedEnglish(html, texts) {
  return texts.filter(t => !FROM_MODULE_CONSTANTS.includes(t) && showsText(html, t));
}

function headerShows(html, id, text) {
  return new RegExp('id="settings-chev-' + id + '"[^>]*>[^<]*</span>\\s*' + rx(text)).test(html);
}

function textEl() {
  return { style: {}, innerHTML: '', textContent: '', classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } }, querySelector() { return null; } };
}

function setState(sb, code) {
  vm.runInContext(code, sb);
}

function visible(html) {
  return String(html).replace(/<!--[\s\S]*?-->/g, '');
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the settings view and its small panels use is in the five bundles with the old English and the same placeholders', () => {
  const en = bundle('en');
  for (const [key, old] of NEW_KEYS) {
    assert.equal(en[key], old, key + ' keeps the old English');
    for (const lang of LANGS) {
      const b = bundle(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' has ' + key);
      assert.equal(placeholders(b[key]), placeholders(old), lang + ' ' + key + ' placeholders');
      if (lang !== 'en' && b[key] === old) {
        assert.ok(SAME_AS_ENGLISH[key] && SAME_AS_ENGLISH[key][lang], lang + ' ' + key + ' is English');
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) assert.ok(typeof bundle(lang)[key] === 'string' && bundle(lang)[key] !== '', lang + ' has the reused key ' + key);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the settings view draws every text through the bundle: a marker for each key, no old English', () => {
  const { sb, view } = boot(pseudo());
  let html = '';
  let last = '';
  for (const perm of ['granted', 'denied', 'default']) {
    setState(sb, 'state.notifPermission = ' + JSON.stringify(perm));
    sb.renderSettingsView();
    last = visible(view.innerHTML);
    html += last;
  }
  const missing = NEW_KEYS.map(r => r[0]).filter(k => k.startsWith('render_settings_view_') && !html.includes('⟦' + k + '⟧'));
  assert.deepEqual(missing, [], 'keys with no marker in the settings view');
  const reusedMissing = ['nav_plugins', 'alerts_refresh_btn', 'btn_save', 'btn_cancel', 'server_add_btn', 'tag_registry_title', 'about_mcp_tools_summary', 'federation_peer_name_label', 'federation_peer_url_label', 'tailscale_enabled_label', 'tailscale_coordinator_label', 'tailscale_image_label', 'websearch_provider_add_btn', 'secrets_desc_placeholder', 'alert_chip_all', 'dash_series_state_pending', 'dash_series_state_failed'].filter(k => !html.includes('⟦' + k + '⟧'));
  assert.deepEqual(reusedMissing, [], 'reused keys with no marker');
  assert.equal((last.match(/↻ ⟦alerts_refresh_btn⟧/g) || []).length, 3, 'the three refresh buttons with an arrow');
  assert.equal((last.match(/⟦alerts_refresh_btn⟧/g) || []).length, 5, 'all five refresh buttons');
  assert.ok(html.includes('⟦render_settings_view_label_optional⟧ ⟦server_token_label⟧'), 'the optional token label');
  assert.ok(html.includes('⟦render_settings_view_label_optional⟧ ⟦server_tls_cert_fingerprint_label⟧'), 'the optional fingerprint label');
  assert.deepEqual(unexpectedEnglish(html, SETTINGS_OLD_TEXTS), [], 'old English still in the view');
  assert.deepEqual(unexpectedEnglish(html, REUSED_OLD_TEXTS), [], 'old English of reused keys still in the view');
  assert.ok(!headerShows(html, 'gc_notifs', 'Notifications'), 'the Notifications card title is English');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a bundle with empty values shows no English fallback anywhere in the settings view', () => {
  const { sb, view } = boot(emptyBundle());
  sb.renderSettingsView();
  const html = visible(view.innerHTML);
  assert.ok(!html.includes('<div class="settings-label">Sessions</div>'), 'the Sessions label kept its English fallback');
  assert.ok(!headerShows(html, 'gc_notifs', 'Notifications'), 'the Notifications card title is English');
  assert.ok(!/\d+ in store/.test(html), 'the sessions-in-store button kept its English fallback');
  assert.deepEqual(unexpectedEnglish(html, REMOVED_FALLBACKS_SETTINGS), [], 'an English fallback was put back after t()');
  assert.deepEqual(unexpectedEnglish(html, SETTINGS_OLD_TEXTS), [], 'old English literal in the view');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the English bundle draws the same words as before, with the markup words kept', () => {
  const { sb, view } = boot(bundle('en'));
  sb.renderSettingsView();
  const html = visible(view.innerHTML);
  for (const t of ['Open Signal on your phone<br>Settings → Linked Devices → Link New Device', "<code>/api/reload</code> response flags this.", 'Action <b>restart</b> relaunches the session with the same task.', 'Action <b>notify</b> sends a message to another named session.', '&gt; — greater than', '&lt;= — less than or equal', 'System documentation &amp; diagrams', 'Token (optional)<br>', 'Certificate fingerprint (pin) (optional)<br>', 'Auth key (or ${secret:name})', 'Admin API key (or ${secret:name})']) {
    assert.ok(html.includes(t), 'English view lacks: ' + t);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the Container Workers form, its save toast and its load failure come from the bundle', async () => {
  for (const [name, b] of [['marker', pseudo()], ['empty', emptyBundle()]]) {
    const panel = makeStubElement();
    const h = boot(b, { agentsConfigPanel: panel });
    h.sb.apiFetch = () => Promise.resolve({ agents: {} });
    h.sb.loadAgentsConfig();
    await flushAsync();
    const html = String(panel.innerHTML);
    assert.ok(html.includes('<input'), name + ': the form rendered');
    if (name === 'marker') {
      for (const k of ['image_prefix', 'registry_path_prepended_image_names', 'image_tag', 'tag_pulled_empty_falls_back', 'docker_binary', 'default_docker_set_podman_rootless', 'kubectl_binary', 'default_kubectl_set_oc_openshift', 'callback_url', 'url_workers_dial_home_to', 'bootstrap_token_ttl_s', 'how_long_bootstrap_tokens_stay_valid', 'worker_bootstrap_deadline_s', 'hard_cap_on_time_worker_has']) {
        assert.ok(html.includes('⟦load_agents_config_' + k + '⟧'), 'form lacks ' + k);
      }
      assert.ok(html.includes('⟦btn_save⟧'), 'form lacks the Save button key');
    }
    for (const old of ['Image prefix', 'Image tag', 'Docker binary', 'kubectl binary', 'Callback URL', 'Bootstrap token TTL (s)', 'Worker bootstrap deadline (s)', 'Default "docker"; set to "podman" for rootless.', 'Registry path prepended to image names. Example: harbor.example.com/datawatch', 'How long bootstrap tokens stay valid. Default 300.']) {
      assert.ok(!showsText(html, old) && !html.includes(old), name + ': old English in the form: ' + old);
    }
    h.sb.apiFetch = () => Promise.resolve(null);
    h.sb.loadAgentsConfig();
    await flushAsync();
    const failed = String(panel.innerHTML);
    if (name === 'marker') assert.ok(failed.includes('⟦load_agents_config_load_failed⟧'), 'load failure text');
    assert.ok(!failed.includes('load failed'), name + ': old English load failure');
  }
  const toasts = [];
  const h = boot(pseudo());
  h.sb.showToast = (msg, type) => { toasts.push({ msg, type }); };
  h.sb.apiFetch = () => Promise.resolve({});
  h.sb.saveAgentsConfig();
  await flushAsync();
  h.sb.apiFetch = () => Promise.reject(new Error('boom'));
  h.sb.saveAgentsConfig();
  await flushAsync();
  assert.deepEqual(toasts.map(t => t.type), ['success', 'error']);
  assert.ok(toasts[0].msg.includes('⟦save_agents_config_container_worker_config_saved⟧'), toasts[0].msg);
  assert.ok(toasts[1].msg.includes('⟦common_save_failed_detail⟧') && toasts[1].msg.includes('boom'), toasts[1].msg);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the orphaned tmux line, the sliding switch tip and the backend select come from the bundle', async () => {
  const el = textEl();
  const h = boot(pseudo(), { aboutOrphanedTmux: el });
  h.sb.apiFetch = () => Promise.resolve({ orphaned_tmux: [] });
  h.sb.loadAboutOrphanedTmux();
  await flushAsync();
  assert.ok(String(el.innerHTML).includes('⟦load_about_orphaned_tmux_no_orphan_sessions_detected⟧'), el.innerHTML);
  assert.ok(String(el.innerHTML).includes('⟦load_about_orphaned_tmux_kill_all_orphaned⟧'), el.innerHTML);
  assert.ok(!String(el.innerHTML).includes('No orphan tmux sessions detected.') && !String(el.innerHTML).includes('Kill all orphaned'));
  h.sb.apiFetch = () => Promise.resolve({ orphaned_tmux: ['a', 'b'] });
  h.sb.loadAboutOrphanedTmux();
  await flushAsync();
  assert.ok(/⟦load_about_orphaned_tmux_kill_all_orphaned⟧ \(2\)/.test(String(el.innerHTML)), el.innerHTML);
  h.sb.apiFetch = () => Promise.reject(new Error('x'));
  h.sb.loadAboutOrphanedTmux();
  await flushAsync();
  assert.equal(el.textContent, '⟦settings_finished_oneshots_unavailable⟧');

  const sw = h.sb.slidingSwitchHTML('"n"', false, 'a1', 'fn');
  assert.ok(sw.includes('title="⟦sliding_switch_html_click_to_retry⟧ a1"'), sw);
  assert.ok(!sw.includes('click to retry'));

  setState(h.sb, "state._prdBackends = [{ name: 'claude' }]");
  const sel = h.sb.renderBackendSelect('b', 'zzz', '', false);
  assert.ok(sel.includes('>⟦new_prd_inherit⟧</option>'), sel);
  assert.ok(sel.includes('⟦render_backend_select_not_configured⟧ zzz</option>'), sel);
  assert.ok(!sel.includes('(inherit)') && !sel.includes('(not configured)'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the finished one-shot cleanup and the config viewer edit button keep no English fallback', () => {
  const asked = [];
  const btn = textEl();
  const box = textEl();
  const ta = textEl();
  const ids = { configViewerBody: box, configViewerTextarea: ta, configViewerEditBtn: btn, configViewerSaveBtn: textEl(), configViewerResult: textEl() };
  ta.style.display = 'none';
  const h = boot(emptyBundle(), ids);
  h.sb.showConfirmModal = (msg) => { asked.push(msg); };
  h.sb.cleanupFinishedOneShots();
  assert.deepEqual(asked, ['']);
  h.sb.toggleConfigViewerEdit();
  assert.equal(btn.textContent, '', 'the cancel label is the bundle value, not an English fallback');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the real German bundle the toast, the placeholders, the text nodes and the options are German', async () => {
  const de = bundle('de');
  const h = boot(de);
  h.sb.renderSettingsView();
  const html = String(h.view.innerHTML);
  assert.ok(html.includes('placeholder="' + esc(de.render_settings_view_token_for_this_browser_session) + '"'), 'attribute');
  assert.ok(html.includes('>' + esc(de.render_settings_view_request_permission) + '<'), 'text node');
  assert.ok(html.includes('>' + esc(de.render_settings_view_mem_pct_memory) + '<'), 'option');
  assert.ok(html.includes('>' + esc(de.render_settings_view_greater_than_or_equal) + '<'), 'option with a symbol');
  assert.ok(html.includes(esc(de.render_settings_view_opt_this_peer_into_fingerprint_exchange)), 'title');
  assert.ok(html.includes(esc(de.render_settings_view_system_documentation_diagrams)), 'text with an ampersand');
  const toasts = [];
  h.sb.showToast = (msg, type) => { toasts.push({ msg, type }); };
  h.sb.apiFetch = () => Promise.reject(new Error('a1'));
  h.sb.saveAgentsConfig();
  await flushAsync();
  assert.equal(toasts[0].msg, de.common_save_failed_detail.replace('%1$s', 'Error: a1'));
  const sw = h.sb.slidingSwitchHTML('"n"', false, 'a1', 'fn');
  assert.ok(sw.includes('title="a1 — zum Wiederholen klicken"'), sw);
  setState(h.sb, 'state._prdBackends = []');
  assert.ok(h.sb.renderBackendSelect('b', 'zzz', '', false).includes('zzz (nicht konfiguriert)</option>'));
  for (const lang of ['es', 'fr', 'ja']) {
    const b = bundle(lang);
    const x = boot(b);
    x.sb.renderSettingsView();
    assert.ok(String(x.view.innerHTML).includes('placeholder="' + esc(b.render_settings_view_token_for_this_browser_session) + '"'), lang);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a card title whose key is missing shows the key, not an English title', () => {
  const b = pseudo();
  delete b.tag_registry_title;
  const { sb, view } = boot(b);
  sb.renderSettingsView();
  const html = visible(view.innerHTML);
  assert.ok(headerShows(html, 'automata_tag_registry', 'tag_registry_title'), 'the Tag Registry card shows its key');
  assert.ok(!headerShows(html, 'automata_tag_registry', 'Tag Registry'), 'the Tag Registry card shows English');
  const full = boot(pseudo());
  full.sb.renderSettingsView();
  assert.ok(/\d+ ⟦settings_sessions_in_store⟧/.test(visible(full.view.innerHTML)), 'sessions in store count and key');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the finished one-shot cleanup and the config viewer button take every text from the bundle', async () => {
  for (const [name, b] of [['marker', pseudo()], ['empty', emptyBundle()]]) {
    const toasts = [];
    let confirmCb = null;
    const btn = textEl();
    const ta = textEl();
    ta.style.display = '';
    const ids = { configViewerBody: textEl(), configViewerTextarea: ta, configViewerEditBtn: btn, configViewerSaveBtn: textEl(), configViewerResult: textEl() };
    const h = boot(b, ids);
    h.sb.showToast = (msg, type) => { toasts.push({ msg, type }); };
    h.sb.showConfirmModal = (msg, cb) => { confirmCb = cb; };
    h.sb.loadAboutFinishedOneShots = () => {};
    h.sb.cleanupFinishedOneShots();
    h.sb.apiFetch = () => Promise.resolve({ reaped: ['a'] });
    confirmCb();
    await flushAsync();
    h.sb.apiFetch = () => Promise.reject(new Error('x'));
    confirmCb();
    await flushAsync();
    assert.deepEqual(toasts.map(t => t.type), ['success', 'error']);
    h.sb.toggleConfigViewerEdit();
    if (name === 'marker') {
      assert.equal(toasts[0].msg, '1 ⟦settings_finished_oneshots_closed⟧');
      assert.equal(toasts[1].msg, '⟦settings_finished_oneshots_failed⟧');
      assert.equal(btn.textContent, '⟦config_viewer_edit⟧');
    } else {
      assert.equal(toasts[0].msg, '1 ');
      assert.equal(toasts[1].msg, '');
      assert.equal(btn.textContent, '');
    }
  }
});
