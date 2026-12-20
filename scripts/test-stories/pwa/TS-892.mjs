// TS-892, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const COMMS = [
  ["server_enabled_label", "Enabled"],
  ["comms_config_fields_bind_interface", "Bind interface"],
  ["comms_config_fields_tls_enabled", "TLS enabled"],
  ["comms_config_fields_tls_port", "TLS port"],
  ["comms_config_fields_certificate_source", "Certificate source"],
  ["comms_config_fields_channel_port_0_random", "Channel port (0=random)"],
  ["comms_config_fields_remote_pwa_proxy_sandbox_port", "Remote-PWA proxy sandbox port (0=disabled)"],
  ["comms_config_fields_enabled_stdio", "Enabled (stdio)"],
  ["comms_config_fields_sse_enabled_http", "SSE enabled (HTTP)"],
  ["comms_config_fields_sse_bind_interface", "SSE bind interface"],
  ["comms_config_fields_sse_port", "SSE port"],
  ["settings_mcp_resource_subscriptions", "Resource subscriptions (lifecycle events)"],
  ["comms_config_fields_tls_auto_generate_cert", "TLS auto-generate cert"],
  ["load_comms_config_tls_cert_path", "TLS cert path"],
  ["load_comms_config_tls_key_path", "TLS key path"],
  ["comms_config_fields_exclude_from_notifications", "Exclude from notifications"],
  ["comms_config_fields_lifecycle_event_sinks_kinds", "Lifecycle event sinks: kinds"]
];
const COMPUTE = [
  ["llm_config_fields_enable_memory_system", "Enable memory system"],
  ["llm_config_fields_storage_backend", "Storage backend"],
  ["llm_config_fields_embedding_provider", "Embedding provider"],
  ["llm_config_fields_embedding_model", "Embedding model"],
  ["stats_card_compute_node", "Compute Node"],
  ["llm_config_fields_search_results_top_k", "Search results (top-K)"],
  ["llm_config_fields_auto_save_session_summaries", "Auto-save session summaries"],
  ["llm_config_fields_extract_task_learnings", "Extract task learnings"],
  ["llm_config_fields_storage_mode", "Storage mode"],
  ["llm_config_fields_auto_entity_detection", "Auto entity detection"],
  ["llm_config_fields_inject_memory_instructions_into_sessions", "Inject memory instructions into sessions"],
  ["llm_config_fields_broadcast_session_summaries_to_active", "Broadcast session summaries to active sessions"],
  ["llm_config_fields_auto_install_claude_code_hooks", "Auto-install Claude Code hooks per session"],
  ["llm_config_fields_hook_save_interval_messages", "Hook save interval (messages)"],
  ["llm_config_fields_retention_days_0_forever", "Retention days (0 = forever)"],
  ["llm_config_fields_sqlite_database_path", "SQLite database path"],
  ["llm_config_fields_postgresql_url_enterprise", "PostgreSQL URL (enterprise)"],
  ["llm_config_fields_enable_goose_backend", "Enable Goose backend"],
  ["llm_config_fields_goose_binary_path", "Goose binary path"],
  ["llm_config_fields_provider_e_g_anthropic_openai", "Provider (e.g. anthropic, openai, google)"],
  ["llm_config_fields_model_e_g_claude_sonnet", "Model (e.g. claude-sonnet-4-6)"],
  ["llm_config_fields_api_key_literal_or_secret", "API key (literal or ${secret:name})"],
  ["llm_config_fields_mcp_channel_bridge_connect_goose", "MCP channel bridge (connect Goose to this daemon)"],
  ["llm_config_fields_default_model_e_g_opencode", "Default model (e.g. opencode/big-pickle)"],
  ["settings_web_search_enabled", "Enable web search injection (opencode + goose sessions)"],
  ["llm_config_fields_enable_rtk_integration", "Enable RTK integration"],
  ["llm_config_fields_rtk_binary_path", "RTK binary path"],
  ["llm_config_fields_show_token_savings_in_stats", "Show token savings in stats"],
  ["llm_config_fields_auto_init_hooks_if_missing", "Auto-init hooks if missing"],
  ["llm_config_fields_auto_update_rtk_binary", "Auto-update RTK binary"],
  ["llm_config_fields_update_check_interval_sec_0", "Update check interval (sec, 0=off)"],
  ["llm_config_fields_discover_interval_sec_0_off", "Discover interval (sec, 0=off)"],
  ["llm_config_fields_enable_vision_backend_image_attachment", "Enable vision backend (image attachment descriptions)"],
  ["llm_config_fields_endpoint_url", "Endpoint URL"],
  ["llm_config_fields_api_key_required_for_openai", "API key (required for openai; literal or ${secret:name})"],
  ["llm_config_fields_model_must_be_vision_capable", "Model (must be vision-capable)"],
  ["llm_config_fields_default_prompt_overrides_built_in", "Default prompt (overrides built-in)"],
  ["llm_config_fields_max_image_size_bytes_0", "Max image size bytes (0 = 10 MB)"],
  ["settings_cross_session_enabled", "Inject Cross-Session Communication Rule into spawned sessions"]
];
const TELEGRAM = [
  ["backend_fields_bot_token", "Bot Token"],
  ["backend_fields_chat_id", "Chat ID"],
  ["backend_fields_auto_manage_group", "Auto-manage group"]
];
const EMAIL = [
  ["backend_fields_smtp_host", "SMTP Host"],
  ["backend_fields_username", "Username"],
  ["backend_fields_password", "Password"],
  ["backend_fields_from_address", "From Address"],
  ["backend_fields_to_address", "To Address"]
];
const SAME_IN_GERMAN = [];

const norm = (v) => String(v).replace(/\s+/g, ' ').trim();

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const labelsOf = (scope, selector) => page.evaluate(([sc, sel]) => {
    const own = (el) => [...el.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent).join('').replace(/\s+/g, ' ').trim();
    return [...document.querySelectorAll(sc)].flatMap((root) => [...root.querySelectorAll(sel)].map(own)).filter(Boolean);
  }, [scope, selector]);
  const checkAll = async (what, scope, selector, list) => {
    const drawn = await labelsOf(scope, selector);
    for (const [key, old] of list) {
      if (typeof de[key] !== 'string' || de[key] === '') { bad.push(`${what}: ${key} is missing from the German bundle`); continue; }
      if (en[key] !== old) bad.push(`${what}: the English value of ${key} is "${en[key]}", want "${old}"`);
      if (de[key] === en[key] && !SAME_IN_GERMAN.includes(key)) { bad.push(`${what}: the German value of ${key} is the English text "${en[key]}"`); continue; }
      const want = norm(de[key]);
      seen.push({ what, key, want });
      if (!drawn.includes(want)) bad.push(`${what}: the German label "${want}" (${key}) is not the whole text of a label; the labels are ${JSON.stringify(drawn)}`);
      if (de[key] !== en[key] && drawn.includes(norm(old))) bad.push(`${what}: the English label "${old}" (${key}) is still drawn`);
    }
  };

  await navigateTo(page, 'settings');
  await page.evaluate(() => window.switchSettingsTab('comms'));
  await page.waitForSelector('.settings-section[data-group="comms"] .settings-label', { state: 'attached', timeout: 20000 });
  await page.waitForTimeout(1500);
  await checkAll('Settings, Comms', '.settings-section[data-group="comms"]', '.settings-label', COMMS);
  await screenshot(page, '01-comms-de');

  await page.waitForSelector('[onclick="openBackendSetup(\'telegram\')"]', { state: 'attached', timeout: 20000 });
  await page.click('[onclick="openBackendSetup(\'telegram\')"]');
  await page.waitForSelector('#backendConfigPopup .popup-field-label', { timeout: 15000 });
  await checkAll('Telegram popup', '#backendConfigPopup', '.popup-field-label', TELEGRAM);
  await screenshot(page, '02-telegram-popup-de');
  await page.evaluate(() => document.getElementById('backendConfigPopup').remove());

  await page.waitForSelector('[onclick="openBackendSetup(\'email\')"]', { state: 'attached', timeout: 20000 });
  await page.click('[onclick="openBackendSetup(\'email\')"]');
  await page.waitForSelector('#backendConfigPopup .popup-field-label', { timeout: 15000 });
  await checkAll('Email popup', '#backendConfigPopup', '.popup-field-label', EMAIL);
  await page.evaluate(() => document.getElementById('backendConfigPopup').remove());

  await page.evaluate(() => window.switchSettingsTab('compute'));
  await page.waitForSelector('.settings-section[data-group="compute"] .settings-label', { state: 'attached', timeout: 20000 });
  await page.waitForTimeout(1500);
  await checkAll('Settings, Compute', '.settings-section[data-group="compute"]', '.settings-label', COMPUTE);
  await screenshot(page, '03-compute-de');

  await saveLog('field-labels-de', JSON.stringify({ seen }, null, 2));
  if (bad.length) throw new Error(`field labels still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-892 ok: ${seen.length} field labels of the Comms and Compute tabs and two backend popups show the whole German text, none the old English`);
});
