'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { makeStubElement, buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

const NEW_KEYS = [
  ["backend_fields_account_empty_default", "Account (empty = default)"],
  ["backend_fields_account_sid", "Account SID"],
  ["backend_fields_auth_token", "Auth Token"],
  ["backend_fields_auto_manage_channel", "Auto-manage channel"],
  ["backend_fields_auto_manage_group", "Auto-manage group"],
  ["backend_fields_bearer_token", "Bearer token"],
  ["backend_fields_bot_token", "Bot Token"],
  ["backend_fields_channel_id", "Channel ID"],
  ["backend_fields_chat_id", "Chat ID"],
  ["backend_fields_device_id_optional", "Device ID (optional)"],
  ["backend_fields_device_name", "Device name"],
  ["backend_fields_device_name_optional", "Device Name (optional)"],
  ["backend_fields_domain", "Domain"],
  ["backend_fields_from_address", "From Address"],
  ["backend_fields_from_number", "From Number"],
  ["backend_fields_group_id_base64", "Group ID (base64)"],
  ["backend_fields_imap_mcp_api_url", "imap-mcp API URL"],
  ["backend_fields_listen_address", "Listen Address"],
  ["backend_fields_listen_server", "Listen (server)"],
  ["backend_fields_max_response_size", "Max Response Size"],
  ["backend_fields_oauth_bot_token", "OAuth Bot Token"],
  ["backend_fields_outbound_recipient_address", "Outbound recipient address"],
  ["backend_fields_password", "Password"],
  ["backend_fields_poll_interval", "Poll Interval"],
  ["backend_fields_rate_limit_per_ip_min", "Rate limit (per IP/min)"],
  ["backend_fields_server_url", "Server URL"],
  ["backend_fields_shared_secret", "Shared Secret"],
  ["backend_fields_signal_cli_config_dir", "signal-cli config dir"],
  ["backend_fields_smtp_host", "SMTP Host"],
  ["backend_fields_subject_prefix", "Subject prefix"],
  ["backend_fields_to_address", "To Address"],
  ["backend_fields_to_number", "To Number"],
  ["backend_fields_token_optional", "Token (optional)"],
  ["backend_fields_ttl_seconds", "TTL (seconds)"],
  ["backend_fields_upstream_client", "Upstream (client)"],
  ["backend_fields_user_id_bot_host", "User ID (@bot:host)"],
  ["backend_fields_username", "Username"],
  ["backend_fields_webhook_addr", "Webhook Addr"],
  ["backend_fields_webhook_secret", "Webhook Secret"],
  ["comms_config_fields_bind_interface", "Bind interface"],
  ["comms_config_fields_certificate_source", "Certificate source"],
  ["comms_config_fields_channel_port_0_random", "Channel port (0=random)"],
  ["comms_config_fields_enabled_stdio", "Enabled (stdio)"],
  ["comms_config_fields_exclude_from_notifications", "Exclude from notifications"],
  ["comms_config_fields_install_cert_on_phone", "Install cert on phone"],
  ["comms_config_fields_lifecycle_event_sinks_kinds", "Lifecycle event sinks: kinds"],
  ["comms_config_fields_remote_pwa_proxy_sandbox_port", "Remote-PWA proxy sandbox port (0=disabled)"],
  ["comms_config_fields_sse_bind_interface", "SSE bind interface"],
  ["comms_config_fields_sse_enabled_http", "SSE enabled (HTTP)"],
  ["comms_config_fields_sse_port", "SSE port"],
  ["comms_config_fields_tls_auto_generate_cert", "TLS auto-generate cert"],
  ["comms_config_fields_tls_enabled", "TLS enabled"],
  ["comms_config_fields_tls_port", "TLS port"],
  ["llm_config_fields_api_key_literal_or_secret", "API key (literal or ${secret:name})"],
  ["llm_config_fields_api_key_required_for_openai", "API key (required for openai; literal or ${secret:name})"],
  ["llm_config_fields_auto_entity_detection", "Auto entity detection"],
  ["llm_config_fields_auto_init_hooks_if_missing", "Auto-init hooks if missing"],
  ["llm_config_fields_auto_install_claude_code_hooks", "Auto-install Claude Code hooks per session"],
  ["llm_config_fields_auto_save_session_summaries", "Auto-save session summaries"],
  ["llm_config_fields_auto_update_rtk_binary", "Auto-update RTK binary"],
  ["llm_config_fields_broadcast_session_summaries_to_active", "Broadcast session summaries to active sessions"],
  ["llm_config_fields_default_model_e_g_opencode", "Default model (e.g. opencode/big-pickle)"],
  ["llm_config_fields_default_prompt_overrides_built_in", "Default prompt (overrides built-in)"],
  ["llm_config_fields_discover_interval_sec_0_off", "Discover interval (sec, 0=off)"],
  ["llm_config_fields_embedding_model", "Embedding model"],
  ["llm_config_fields_embedding_provider", "Embedding provider"],
  ["llm_config_fields_enable_goose_backend", "Enable Goose backend"],
  ["llm_config_fields_enable_memory_system", "Enable memory system"],
  ["llm_config_fields_enable_rtk_integration", "Enable RTK integration"],
  ["llm_config_fields_enable_vision_backend_image_attachment", "Enable vision backend (image attachment descriptions)"],
  ["llm_config_fields_endpoint_url", "Endpoint URL"],
  ["llm_config_fields_extract_task_learnings", "Extract task learnings"],
  ["llm_config_fields_goose_binary_path", "Goose binary path"],
  ["llm_config_fields_hook_save_interval_messages", "Hook save interval (messages)"],
  ["llm_config_fields_inject_memory_instructions_into_sessions", "Inject memory instructions into sessions"],
  ["llm_config_fields_max_image_size_bytes_0", "Max image size bytes (0 = 10 MB)"],
  ["llm_config_fields_mcp_channel_bridge_connect_goose", "MCP channel bridge (connect Goose to this daemon)"],
  ["llm_config_fields_model_e_g_claude_sonnet", "Model (e.g. claude-sonnet-4-6)"],
  ["llm_config_fields_model_must_be_vision_capable", "Model (must be vision-capable)"],
  ["llm_config_fields_postgresql_url_enterprise", "PostgreSQL URL (enterprise)"],
  ["llm_config_fields_provider_e_g_anthropic_openai", "Provider (e.g. anthropic, openai, google)"],
  ["llm_config_fields_retention_days_0_forever", "Retention days (0 = forever)"],
  ["llm_config_fields_rtk_binary_path", "RTK binary path"],
  ["llm_config_fields_search_results_top_k", "Search results (top-K)"],
  ["llm_config_fields_show_token_savings_in_stats", "Show token savings in stats"],
  ["llm_config_fields_sqlite_database_path", "SQLite database path"],
  ["llm_config_fields_storage_backend", "Storage backend"],
  ["llm_config_fields_storage_mode", "Storage mode"],
  ["llm_config_fields_update_check_interval_sec_0", "Update check interval (sec, 0=off)"],
  ["llm_fields_api_key", "API Key"],
  ["llm_fields_health_interval_sec", "Health interval (sec)"],
  ["llm_fields_host_url", "Host URL"],
  ["llm_fields_message_timeout_sec", "Message timeout (sec)"],
  ["llm_fields_model_provider_model_optional", "Model (provider/model, optional)"],
  ["llm_fields_ollama_chunk_timeout_sec", "Ollama chunk timeout (sec)"],
  ["llm_fields_ollama_header_timeout_sec", "Ollama header timeout (sec)"],
  ["llm_fields_script_path_empty_interactive_shell", "Script path (empty = interactive shell)"],
  ["llm_fields_startup_timeout_sec", "Startup timeout (sec)"]
];

const REUSED_KEYS = [
  ["automata_wizard_backend", "Backend"],
  ["automata_wizard_model", "Model"],
  ["comm_matrix_access_token", "Access Token"],
  ["comm_matrix_auto_manage", "Auto-manage room"],
  ["comm_matrix_homeserver", "Homeserver URL"],
  ["comm_matrix_room_id", "Room ID or Alias"],
  ["compute_docker_port", "Port"],
  ["lane_fill_mode_label", "Mode"],
  ["lifecycle_sub_form_sink_topic", "Topic"],
  ["llm_field_binary", "Binary path"],
  ["llm_field_console_cols", "Console width (cols)"],
  ["llm_field_console_rows", "Console height (rows)"],
  ["llm_field_input_mode", "Input mode"],
  ["llm_field_output_mode", "Output mode"],
  ["load_comms_config_tls_cert_path", "TLS cert path"],
  ["load_comms_config_tls_key_path", "TLS key path"],
  ["new_session_auto_git_commit", "Auto git commit"],
  ["new_session_auto_git_init", "Auto git init"],
  ["server_enabled_label", "Enabled"],
  ["stats_card_compute_node", "Compute Node"]
];

const SITES = {
  "comms": [["server_enabled_label", "Enabled"], ["comms_config_fields_bind_interface", "Bind interface"], ["compute_docker_port", "Port"], ["comms_config_fields_tls_enabled", "TLS enabled"], ["comms_config_fields_tls_port", "TLS port"], ["comms_config_fields_certificate_source", "Certificate source"], ["comms_config_fields_channel_port_0_random", "Channel port (0=random)"], ["comms_config_fields_remote_pwa_proxy_sandbox_port", "Remote-PWA proxy sandbox port (0=disabled)"], ["settings_acknowledge_unauthenticated", null], ["comms_config_fields_enabled_stdio", "Enabled (stdio)"], ["comms_config_fields_sse_enabled_http", "SSE enabled (HTTP)"], ["comms_config_fields_sse_bind_interface", "SSE bind interface"], ["comms_config_fields_sse_port", "SSE port"], ["settings_mcp_public_url", null], ["settings_mcp_resource_subscriptions", null], ["comms_config_fields_tls_auto_generate_cert", "TLS auto-generate cert"], ["load_comms_config_tls_cert_path", "TLS cert path"], ["load_comms_config_tls_key_path", "TLS key path"], ["comms_config_fields_exclude_from_notifications", "Exclude from notifications"], ["comms_config_fields_lifecycle_event_sinks_kinds", "Lifecycle event sinks: kinds"]],
  "llmtab": [["llm_config_fields_enable_memory_system", "Enable memory system"], ["llm_config_fields_storage_backend", "Storage backend"], ["llm_config_fields_embedding_provider", "Embedding provider"], ["llm_config_fields_embedding_model", "Embedding model"], ["stats_card_compute_node", "Compute Node"], ["llm_config_fields_search_results_top_k", "Search results (top-K)"], ["llm_config_fields_auto_save_session_summaries", "Auto-save session summaries"], ["llm_config_fields_extract_task_learnings", "Extract task learnings"], ["llm_config_fields_storage_mode", "Storage mode"], ["llm_config_fields_auto_entity_detection", "Auto entity detection"], ["llm_config_fields_inject_memory_instructions_into_sessions", "Inject memory instructions into sessions"], ["llm_config_fields_broadcast_session_summaries_to_active", "Broadcast session summaries to active sessions"], ["llm_config_fields_auto_install_claude_code_hooks", "Auto-install Claude Code hooks per session"], ["llm_config_fields_hook_save_interval_messages", "Hook save interval (messages)"], ["llm_config_fields_retention_days_0_forever", "Retention days (0 = forever)"], ["llm_config_fields_sqlite_database_path", "SQLite database path"], ["llm_config_fields_postgresql_url_enterprise", "PostgreSQL URL (enterprise)"], ["llm_config_fields_enable_goose_backend", "Enable Goose backend"], ["llm_config_fields_goose_binary_path", "Goose binary path"], ["llm_config_fields_provider_e_g_anthropic_openai", "Provider (e.g. anthropic, openai, google)"], ["llm_config_fields_model_e_g_claude_sonnet", "Model (e.g. claude-sonnet-4-6)"], ["llm_config_fields_api_key_literal_or_secret", "API key (literal or ${secret:name})"], ["llm_config_fields_mcp_channel_bridge_connect_goose", "MCP channel bridge (connect Goose to this daemon)"], ["llm_config_fields_default_model_e_g_opencode", "Default model (e.g. opencode/big-pickle)"], ["settings_web_search_enabled", null], ["settings_web_search_cache_enabled", null], ["settings_web_search_cache_ttl", null], ["llm_config_fields_enable_rtk_integration", "Enable RTK integration"], ["llm_config_fields_rtk_binary_path", "RTK binary path"], ["llm_config_fields_show_token_savings_in_stats", "Show token savings in stats"], ["llm_config_fields_auto_init_hooks_if_missing", "Auto-init hooks if missing"], ["llm_config_fields_auto_update_rtk_binary", "Auto-update RTK binary"], ["llm_config_fields_update_check_interval_sec_0", "Update check interval (sec, 0=off)"], ["llm_config_fields_discover_interval_sec_0_off", "Discover interval (sec, 0=off)"], ["llm_config_fields_enable_vision_backend_image_attachment", "Enable vision backend (image attachment descriptions)"], ["automata_wizard_backend", "Backend"], ["llm_config_fields_endpoint_url", "Endpoint URL"], ["llm_config_fields_api_key_required_for_openai", "API key (required for openai; literal or ${secret:name})"], ["llm_config_fields_model_must_be_vision_capable", "Model (must be vision-capable)"], ["llm_config_fields_default_prompt_overrides_built_in", "Default prompt (overrides built-in)"], ["llm_config_fields_max_image_size_bytes_0", "Max image size bytes (0 = 10 MB)"], ["settings_cross_session_enabled", null]],
  "backend:telegram": [["backend_fields_bot_token", "Bot Token"], ["backend_fields_chat_id", "Chat ID"], ["backend_fields_auto_manage_group", "Auto-manage group"]],
  "backend:discord": [["backend_fields_bot_token", "Bot Token"], ["backend_fields_channel_id", "Channel ID"], ["backend_fields_auto_manage_channel", "Auto-manage channel"]],
  "backend:slack": [["backend_fields_oauth_bot_token", "OAuth Bot Token"], ["backend_fields_channel_id", "Channel ID"], ["backend_fields_auto_manage_channel", "Auto-manage channel"]],
  "backend:matrix": [["comm_matrix_homeserver", "Homeserver URL"], ["backend_fields_user_id_bot_host", "User ID (@bot:host)"], ["comm_matrix_access_token", "Access Token"], ["comm_matrix_room_id", "Room ID or Alias"], ["comm_matrix_auto_manage", "Auto-manage room"], ["backend_fields_device_id_optional", "Device ID (optional)"], ["backend_fields_device_name_optional", "Device Name (optional)"]],
  "backend:ntfy": [["backend_fields_server_url", "Server URL"], ["lifecycle_sub_form_sink_topic", "Topic"], ["backend_fields_token_optional", "Token (optional)"]],
  "backend:email": [["backend_fields_smtp_host", "SMTP Host"], ["compute_docker_port", "Port"], ["backend_fields_username", "Username"], ["backend_fields_password", "Password"], ["backend_fields_from_address", "From Address"], ["backend_fields_to_address", "To Address"]],
  "backend:twilio": [["backend_fields_account_sid", "Account SID"], ["backend_fields_auth_token", "Auth Token"], ["backend_fields_from_number", "From Number"], ["backend_fields_to_number", "To Number"], ["backend_fields_webhook_addr", "Webhook Addr"]],
  "backend:github_webhook": [["backend_fields_listen_address", "Listen Address"], ["backend_fields_webhook_secret", "Webhook Secret"]],
  "backend:webhook": [["backend_fields_listen_address", "Listen Address"], ["backend_fields_token_optional", "Token (optional)"]],
  "backend:signal": [["backend_fields_group_id_base64", "Group ID (base64)"], ["backend_fields_signal_cli_config_dir", "signal-cli config dir"], ["backend_fields_device_name", "Device name"]],
  "backend:dns_channel": [["lane_fill_mode_label", "Mode"], ["backend_fields_domain", "Domain"], ["backend_fields_listen_server", "Listen (server)"], ["backend_fields_upstream_client", "Upstream (client)"], ["backend_fields_shared_secret", "Shared Secret"], ["backend_fields_ttl_seconds", "TTL (seconds)"], ["backend_fields_max_response_size", "Max Response Size"], ["backend_fields_poll_interval", "Poll Interval"], ["backend_fields_rate_limit_per_ip_min", "Rate limit (per IP/min)"]],
  "backend:imap_mcp": [["backend_fields_imap_mcp_api_url", "imap-mcp API URL"], ["backend_fields_account_empty_default", "Account (empty = default)"], ["backend_fields_outbound_recipient_address", "Outbound recipient address"], ["backend_fields_subject_prefix", "Subject prefix"], ["backend_fields_bearer_token", "Bearer token"]],
  "llm:claude-code": [["server_enabled_label", "Enabled"]],
  "llm:aider": [["llm_field_binary", "Binary path"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:pi": [["llm_field_binary", "Binary path"], ["llm_fields_model_provider_model_optional", "Model (provider/model, optional)"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:pi-prompt": [["llm_field_binary", "Binary path"], ["llm_fields_model_provider_model_optional", "Model (provider/model, optional)"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:goose": [["llm_field_binary", "Binary path"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:gemini": [["llm_field_binary", "Binary path"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:ollama": [["automata_wizard_model", "Model"], ["llm_fields_host_url", "Host URL"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_input_mode", "Input mode"]],
  "llm:opencode": [["llm_field_binary", "Binary path"], ["llm_fields_ollama_chunk_timeout_sec", "Ollama chunk timeout (sec)"], ["llm_fields_ollama_header_timeout_sec", "Ollama header timeout (sec)"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:opencode-acp": [["llm_field_binary", "Binary path"], ["llm_fields_startup_timeout_sec", "Startup timeout (sec)"], ["llm_fields_health_interval_sec", "Health interval (sec)"], ["llm_fields_message_timeout_sec", "Message timeout (sec)"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:opencode-prompt": [["llm_field_binary", "Binary path"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:openwebui": [["backend_fields_server_url", "Server URL"], ["llm_fields_api_key", "API Key"], ["automata_wizard_model", "Model"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]],
  "llm:shell": [["llm_fields_script_path_empty_interactive_shell", "Script path (empty = interactive shell)"], ["new_session_auto_git_init", "Auto git init"], ["new_session_auto_git_commit", "Auto git commit"], ["llm_field_console_cols", "Console width (cols)"], ["llm_field_console_rows", "Console height (rows)"], ["llm_field_output_mode", "Output mode"], ["llm_field_input_mode", "Input mode"]]
};

const SAME_AS_ENGLISH = {
  "backend_fields_token_optional": {"de": "the word Token and optional are both used unchanged in German"},
  "backend_fields_domain": {"de": "Domain is the German word as well"}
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
  const sb = buildSandbox({ byId: byId || {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.fetch = () => Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}), text: () => Promise.resolve('') });
  return sb;
}

function esc(s) {
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function rx(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function showsText(html, text) {
  const forms = [text, esc(text)].map(rx).join('|');
  return new RegExp('>\\s*(?:' + forms + ')\\s*<|(?:placeholder|title|aria-label|alt)="(?:' + forms + ')"').test(html);
}

function stubEl() {
  const e = makeStubElement();
  e.insertAdjacentHTML = () => {};
  return e;
}

function storeById() {
  const store = {};
  const byId = new Proxy(store, { get(t, id) { return t[id] || (t[id] = stubEl()); } });
  return { store, byId };
}

async function draw(b, group) {
  if (group === 'comms') {
    const { store, byId } = storeById();
    const sb = boot(b, byId);
    sb.apiFetch = (u) => Promise.resolve(/interfaces/.test(u) ? [] : {});
    sb.loadCommsConfig();
    await flushAsync();
    return Object.values(store).map(e => String(e.innerHTML)).join('\n');
  }
  if (group === 'llmtab') {
    const pages = [];
    for (const embedder of ['ollama', 'openai']) {
      const { store, byId } = storeById();
      const sb = boot(b, byId);
      sb.loadWebSearchProvidersList = () => {};
      sb._loadComputeNodesCache = () => Promise.resolve([]);
      sb.apiFetch = () => Promise.resolve({ memory: { backend: 'postgres', embedder } });
      sb.loadLLMTabConfig();
      await flushAsync();
      pages.push(Object.values(store).map(e => String(e.innerHTML)).join('\n'));
    }
    return pages.join('\n');
  }
  const made = [];
  const sb = boot(b);
  sb.document.createElement = () => { const e = stubEl(); made.push(e); return e; };
  if (group.startsWith('backend:')) {
    sb.showBackendConfigPopup(group.slice(8), {});
  } else {
    const name = group.slice(4);
    sb.showBackendConfigPopup('x', {}, vm.runInContext('LLM_FIELDS[' + JSON.stringify(name) + ']', sb), name);
  }
  return String(made[0].innerHTML);
}

const GROUPS = Object.keys(SITES);

const KEYED_BEFORE = {
  comms: [
    ["settings_acknowledge_unauthenticated", "Acknowledge unauthenticated listeners"],
    ["settings_mcp_public_url", "SSE public URL (reverse proxy)"],
    ["settings_mcp_resource_subscriptions", "Resource subscriptions (lifecycle events)"]
  ],
  llmtab: [
    ["settings_web_search_enabled", "Enable web search injection (opencode + goose sessions)"],
    ["settings_web_search_cache_enabled", "Internal result cache (reduces paid-API usage)"],
    ["settings_web_search_cache_ttl", "Default cache TTL (seconds)"]
  ]
};

// chosen by the operator: the English of these two keyed entries differs from what the page drew before this branch
const OPERATOR_CHOSEN_LABELS = {
  "settings_vision_describe_timeout": ["", "Describe timeout (seconds, 0 = default 5)"],
  "settings_cross_session_enabled": ["Inject policy into spawned claude-code sessions", "Inject Cross-Session Communication Rule into spawned sessions"]
};

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key of the settings field tables is in the five bundles with the old English and the same placeholders', () => {
  const bundles = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const [key, english] of NEW_KEYS.concat(REUSED_KEYS)) {
    assert.equal(bundles.en[key], english, 'English value of ' + key);
    for (const lang of LANGS) {
      assert.ok(typeof bundles[lang][key] === 'string' && bundles[lang][key] !== '', lang + ' has ' + key);
      assert.equal(placeholders(bundles[lang][key]), placeholders(english), lang + ' placeholders of ' + key);
      if (lang !== 'en' && NEW_KEYS.some(([k]) => k === key)) {
        const same = bundles[lang][key] === english;
        if (same) assert.ok(SAME_AS_ENGLISH[key] && SAME_AS_ENGLISH[key][lang], lang + ' value of ' + key + ' equals the English without a reason');
        else assert.ok(!(SAME_AS_ENGLISH[key] && SAME_AS_ENGLISH[key][lang]), key + ' ' + lang + ' is listed as the same but differs');
      }
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with a marker bundle every field label of the six tables is drawn from its key and no old English is left', async () => {
  const b = pseudo();
  for (const group of GROUPS) {
    const html = await draw(b, group);
    for (const [key, english] of SITES[group]) {
      assert.ok(html.includes('⟦' + key + '⟧'), group + ' draws the marker of ' + key);
      if (english) assert.ok(!showsText(html, english), group + ' still shows the old English "' + english + '"');
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a bundle with empty values shows no English fallback in the settings field labels', async () => {
  const b = emptyBundle();
  for (const group of GROUPS) {
    const html = await draw(b, group);
    for (const [, english] of SITES[group]) {
      if (english) assert.ok(!showsText(html, english), group + ' falls back to "' + english + '"');
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the English bundle draws the same labels as before', async () => {
  const b = bundle('en');
  for (const group of GROUPS) {
    const html = await draw(b, group);
    for (const [key, english] of SITES[group]) {
      if (english) assert.ok(showsText(html, english), group + ' shows "' + english + '" from ' + key);
    }
  }
  for (const group of Object.keys(KEYED_BEFORE)) {
    const html = await draw(b, group);
    for (const [key, english] of KEYED_BEFORE[group]) {
      assert.equal(b[key], english, 'the English bundle value of ' + key + ' is what the page drew before');
      assert.ok(showsText(html, english), group + ' shows "' + english + '" from ' + key);
    }
  }
  const llmHtml = await draw(b, 'llmtab');
  for (const [key, [before, now]] of Object.entries(OPERATOR_CHOSEN_LABELS)) {
    assert.equal(b[key], now, 'the English bundle value of ' + key);
    assert.notEqual(before, now, key + ' is listed because its English changed');
    assert.ok(showsText(llmHtml, now), 'llmtab shows "' + now + '" from ' + key);
    if (before) assert.ok(!showsText(llmHtml, before), 'llmtab no longer shows "' + before + '"');
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the real German bundle labels of the web server, memory, Telegram and OpenCode forms are German', async () => {
  const b = bundle('de');
  const cases = [
    ['comms', 'Bind-Schnittstelle'],
    ['comms', 'Sandbox-Port des Remote-PWA-Proxys (0 = deaktiviert)'],
    ['llmtab', 'Speichermodus'],
    ['llmtab', 'Pfad der RTK-Binärdatei'],
    ['backend:telegram', 'Bot-Token'],
    ['backend:email', 'Absenderadresse'],
    ['llm:opencode', 'Ollama-Chunk-Timeout (Sek.)'],
  ];
  for (const [group, german] of cases) {
    const html = await draw(b, group);
    assert.ok(showsText(html, german), group + ' shows "' + german + '"');
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the OpenAI embedder row of the memory form puts the translated node label into its URL title', async () => {
  const de = bundle('de');
  const html = await draw(de, 'llmtab');
  const expected = de.load_llmtab_config_url.replace('%1$s', de.stats_card_compute_node);
  assert.ok(html.includes(esc(expected)) || html.includes(expected), 'the URL title reads "' + expected + '"');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the field types no table entry uses today still draw their label from the key (stand-in: a section pushed into the real tables)', async () => {
  const b = pseudo();
  const comms = [
    ['button', 'server_token_label'],
    ['select', 'action_test'],
    ['plan_tier_table', 'btn_cancel'],
    ['plan_tier_allocation_table', 'btn_save'],
    ['readonly', 'common_saved'],
  ];
  const { store, byId } = storeById();
  const sb = boot(b, byId);
  sb.apiFetch = (u) => Promise.resolve(/interfaces/.test(u) ? [] : {});
  const fields = comms.map(([type, labelKey], i) => ({ key: 'zz.f' + i, labelKey, type, options: ['x'], action: 'noop' }));
  vm.runInContext('COMMS_CONFIG_FIELDS.push({ id: "zz_types", section: "Types", fields: ' + JSON.stringify(fields) + ' })', sb);
  sb.loadCommsConfig();
  await flushAsync();
  const html = String(store.ccfg_zz_types.innerHTML);
  for (const [type, key] of comms) assert.ok(html.includes('⟦' + key + '⟧'), type + ' draws the marker of ' + key);

  const empty = storeById();
  const sbE = boot(emptyBundle(), empty.byId);
  sbE.apiFetch = (u) => Promise.resolve(/interfaces/.test(u) ? [] : {});
  const fallbackFields = comms.map(([type, labelKey], i) => ({ key: 'zz.e' + i, label: 'Fallback English ' + type, labelKey, type, options: ['x'], action: 'noop' }));
  vm.runInContext('COMMS_CONFIG_FIELDS.push({ id: "zz_empty", section: "Empty", fields: ' + JSON.stringify(fallbackFields) + ' })', sbE);
  sbE.loadCommsConfig();
  await flushAsync();
  assert.ok(!String(empty.store.ccfg_zz_empty.innerHTML).includes('Fallback English'), 'an empty bundle value shows no English label');

  const second = storeById();
  const sb2 = boot(b, second.byId);
  sb2.loadWebSearchProvidersList = () => {};
  sb2._loadComputeNodesCache = () => Promise.resolve([]);
  sb2.apiFetch = () => Promise.resolve({});
  vm.runInContext('LLM_CONFIG_FIELDS.push({ id: "zz_csv", section: "Csv", fields: [{ key: "zz.csv", labelKey: "action_run", type: "text", csv: true }] })', sb2);
  sb2.loadLLMTabConfig();
  await flushAsync();
  assert.ok(String(second.store.llmCfg_zz_csv.innerHTML).includes('⟦action_run⟧'), 'csv field draws the marker');
});
