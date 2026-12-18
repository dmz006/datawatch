// TS-883, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const SETTINGS_KEYS = [
  'comms_config_tls_install_after_installing', 'comms_config_tls_install_after_installing_steps', 'comms_config_tls_install_android_step_1',
  'comms_config_tls_install_android_step_2', 'comms_config_tls_install_android_step_3', 'comms_config_tls_install_android_step_4',
  'comms_config_tls_install_install_instructions', 'comms_config_tls_install_iphone_step_1', 'comms_config_tls_install_iphone_step_2',
  'comms_config_tls_install_iphone_step_3', 'comms_config_tls_install_pem_format', 'load_acme_status_not_yet_issued_save_settings',
  'load_comms_config_connected_auto_protected', 'load_comms_config_custom_cert_path', 'load_comms_config_dns_01_wildcard_support_needs',
  'load_comms_config_dns_provider', 'load_comms_config_domains_comma_separated', 'load_comms_config_endpoint',
  'load_comms_config_http_01_no_dns_management', 'load_comms_config_production_trusted_certs', 'load_comms_config_provider_token_secret_ref',
  'load_comms_config_renew_now', 'load_comms_config_self_signed_auto_generate', 'load_comms_config_staging_testing_untrusted_certs',
  'load_comms_config_tls_cert_path', 'load_comms_config_tls_key_path', 'load_comms_config_validation_method', 'load_comms_config_verify',
  'load_comms_config_zone_id_reference_only', 'load_config_status_configure', 'load_config_status_edit_configuration',
  'load_config_status_enabled_click_to_disable', 'load_config_status_not_configured', 'load_config_status_restart_now',
  'load_config_status_restart_required_to_apply_changes', 'load_general_config_role', 'load_general_config_session_kind',
  'load_general_config_show_inline_doc_links', 'load_proxy_settings_cb_reset', 'load_proxy_settings_cb_threshold',
  'load_proxy_settings_connection_pooling_circuit_breaker_and', 'load_proxy_settings_enable_proxy_aggregation_mode',
  'load_proxy_settings_failures_before_breaker_trips', 'load_proxy_settings_health_interval', 'load_proxy_settings_max_queued_commands_per_server',
  'load_proxy_settings_queue_size', 'load_proxy_settings_request_timeout', 'load_proxy_settings_seconds_before_retry',
  'load_proxy_settings_seconds_between_health_checks', 'load_proxy_settings_seconds_per_request', 'load_servers_list_no_remote_servers_configured',
  'load_web_search_providers_list_priority', 'render_profiles_panel_add', 'render_profiles_panel_no_profiles_yet_click_add',
];
const OBSERVER_KEYS = [
  'list_memories_no_memories_stored', 'load_memory_scope_inventory_no_scope_entries_found',
];
const TOAST_KEYS = [
  'acme_renew_now_requesting_renewal', 'acme_renew_now_renewed', 'acme_renew_now_renew_failed', 'acme_verify_now_verifying',
  'acme_verify_now_verify_ok_dns_resolves_acme', 'acme_verify_now_verify_found_issues_check_the', 'acme_verify_now_verify_failed',
  'toggle_llm_enabled', 'toggle_llm_disabled', 'delete_profile_delete_profile', 'delete_profile_deleted_profile', 'delete_profile_delete_failed_http',
  'open_prdset_permission_mode_modal_inherit_session_config_default', 'open_launch_automaton_wizard_project_directory',
];
const MODAL_KEYS = [
  'open_prdsettings_modal_0_or_1_sequential_2', 'open_prdsettings_modal_any_configured_llm_opencode_claude', 'open_prdsettings_modal_planning_backend_decompose',
];
const LOAD_FAILED_KEY = 'open_prdsettings_modal_failed_to_load_automaton';
const SAME_IN_OTHERS = {};
const FAILURE = '{"error":"injected failure"}';

const placeholders = (v) => (String(v).match(/%\d+\$s/g) || []).sort().join(',');
const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);
const esc = (v) => v.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const matcher = (v) => new RegExp('^' + esc(v).replace(/%\d+\\\$s/g, '.*') + '$');

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const json = (route, status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  const calls = [];
  const mode = { acmeRenew: 200, acmeVerify: 'ok', config: 200, profile: 200 };
  await page.route('**/api/acme/renew', (route) => { calls.push('renew ' + mode.acmeRenew); return json(route, mode.acmeRenew, mode.acmeRenew === 200 ? {} : { error: 'injected failure' }); });
  await page.route('**/api/acme/verify', (route) => {
    calls.push('verify ' + mode.acmeVerify);
    if (mode.acmeVerify === 'error') return json(route, 500, { error: 'injected failure' });
    return json(route, 200, { ok: mode.acmeVerify === 'ok' });
  });
  await page.route('**/api/config', (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    calls.push('config PUT ' + mode.config);
    return json(route, mode.config, {});
  });
  await page.route('**/api/autonomous/prds/*', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (req.method() !== 'GET' || p.split('/').length !== 5) return route.fallback();
    if (p.endsWith('/p883bad')) return json(route, 500, { error: 'injected failure' });
    if (p.endsWith('/p883')) return json(route, 200, { id: 'p883', title: 'ts883 automaton', status: 'running', type: 'software', stories: [] });
    return route.fallback();
  });
  await page.route('**/api/profiles/projects/*', (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    calls.push('profile DELETE ' + mode.profile);
    return json(route, mode.profile, {});
  });

  const [en, de, es, fr, ja] = await page.evaluate(() => Promise.all(['en', 'de', 'es', 'fr', 'ja'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const allKeys = [...SETTINGS_KEYS, ...OBSERVER_KEYS, ...TOAST_KEYS, ...MODAL_KEYS, LOAD_FAILED_KEY];
  for (const [lang, bundle] of [['de', de], ['es', es], ['fr', fr], ['ja', ja]]) {
    for (const key of allKeys) {
      if (typeof bundle[key] !== 'string' || bundle[key] === '') { bad.push(`${lang}: ${key} is missing`); continue; }
      if (placeholders(bundle[key]) !== placeholders(en[key])) bad.push(`${lang}: ${key} has the placeholders "${placeholders(bundle[key])}", English has "${placeholders(en[key])}"`);
      if (bundle[key] === en[key] && !SAME_IN_OTHERS[key]) bad.push(`${lang}: ${key} is the English text`);
    }
  }

  const texts = () => page.evaluate(() => {
    const out = new Set();
    const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    let n;
    while ((n = w.nextNode())) { const t = n.textContent.replace(/\s+/g, ' ').trim(); if (t) out.add(t); }
    for (const e of document.querySelectorAll('[title],[placeholder],[aria-label],[alt]')) {
      for (const a of ['title', 'placeholder', 'aria-label', 'alt']) { const v = e.getAttribute(a); if (v) out.add(v.replace(/\s+/g, ' ').trim()); }
    }
    return [...out];
  });
  const showsAll = async (what, keys) => {
    let missing = keys;
    for (let i = 0; i < 30 && missing.length; i++) {
      const have = await texts();
      missing = keys.filter((k) => typeof de[k] === 'string' && !have.some((t) => matcher(de[k]).test(t)));
      if (missing.length) await page.waitForTimeout(500);
    }
    seen.push({ what, keys: keys.length, missing });
    for (const k of missing) bad.push(`${what}: the German "${de[k]}" (${k}) is not shown`);
  };

  const clearToasts = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const toasts = async (what, wants) => {
    const rows = wants.map(([key, args]) => ({ key, w: fill(de[key], args) }));
    const ok = await page.waitForFunction((rs) => rs.every((r) => window._alertDock.alerts.some((a) => a.message === r.w)), rows, { timeout: 8000 }).then(() => true, () => false);
    const msgs = await page.evaluate(() => window._alertDock.alerts.map((a) => a.message));
    seen.push({ what, keys: rows.map((r) => r.key), got: msgs });
    if (!ok) bad.push(`${what}: the toasts ${JSON.stringify(msgs)} do not hold the German ${JSON.stringify(rows.map((r) => r.w))}`);
    await clearToasts();
  };

  await navigateTo(page, 'settings');
  await page.waitForSelector('#settingsTabs, [data-settings-tab], .settings-tabs', { state: 'attached', timeout: 15000 }).catch(() => {});
  for (const tab of ['general', 'plugins', 'comms', 'compute', 'automata']) {
    await page.evaluate((t) => window.switchSettingsTab(t), tab);
    await page.waitForTimeout(1500);
  }
  await showsAll('settings texts', SETTINGS_KEYS);
  await page.evaluate(() => window.switchSettingsTab('comms'));
  await page.waitForTimeout(500);
  await screenshot(page, '01-settings-de');

  await navigateTo(page, 'observer');
  await showsAll('observer memory texts', OBSERVER_KEYS);

  await navigateTo(page, 'settings');
  await clearToasts();
  await page.evaluate(() => acmeRenewNow());
  await toasts('acme renew succeeds', [['acme_renew_now_requesting_renewal', []], ['acme_renew_now_renewed', []]]);
  mode.acmeRenew = 500;
  await page.evaluate(() => acmeRenewNow());
  await toasts('acme renew fails', [['acme_renew_now_requesting_renewal', []], ['acme_renew_now_renew_failed', [FAILURE]]]);
  await page.evaluate(() => acmeVerifyNow());
  await toasts('acme verify ok', [['acme_verify_now_verifying', []], ['acme_verify_now_verify_ok_dns_resolves_acme', []]]);
  mode.acmeVerify = 'issues';
  await page.evaluate(() => acmeVerifyNow());
  await toasts('acme verify finds issues', [['acme_verify_now_verifying', []], ['acme_verify_now_verify_found_issues_check_the', []]]);
  mode.acmeVerify = 'error';
  await page.evaluate(() => acmeVerifyNow());
  await toasts('acme verify fails', [['acme_verify_now_verifying', []], ['acme_verify_now_verify_failed', [FAILURE]]]);

  await page.evaluate(() => window.toggleLLM('ts883.enabled', true, 'ts883llm'));
  await toasts('llm enabled', [['toggle_llm_enabled', ['ts883llm']]]);
  await page.evaluate(() => window.toggleLLM('ts883.enabled', false, 'ts883llm'));
  await toasts('llm disabled', [['toggle_llm_disabled', ['ts883llm']]]);

  const dialogs = [];
  page.on('dialog', async (d) => { dialogs.push(d.message()); await d.accept(); });
  await page.evaluate(() => window.deleteProfile('project', 'ts883'));
  await toasts('profile deleted', [['delete_profile_deleted_profile', ['project', 'ts883']]]);
  mode.profile = 500;
  await page.evaluate(() => window.deleteProfile('project', 'ts883'));
  await toasts('profile delete fails', [['delete_profile_delete_failed_http', ['500']]]);
  const wantConfirm = fill(de.delete_profile_delete_profile, ['project', 'ts883']);
  seen.push({ what: 'profile delete confirm', key: 'delete_profile_delete_profile', got: dialogs });
  if (!dialogs.includes(wantConfirm)) bad.push(`profile delete confirm: the dialogs ${JSON.stringify(dialogs)} do not hold the German "${wantConfirm}"`);

  await navigateTo(page, 'autonomous');
  await page.evaluate(() => window.openPRDSetPermissionModeModal('p883', ''));
  await page.waitForSelector('#prdSetPermissionMode', { timeout: 10000 });
  const inherit = await page.$eval('#prdSetPermissionMode option[value=""]', (e) => e.textContent.trim());
  seen.push({ what: 'permission mode modal', key: 'open_prdset_permission_mode_modal_inherit_session_config_default', got: inherit });
  if (inherit !== de.open_prdset_permission_mode_modal_inherit_session_config_default) bad.push(`permission mode modal: the first option reads "${inherit}", want the German "${de.open_prdset_permission_mode_modal_inherit_session_config_default}"`);
  await screenshot(page, '02-permission-mode-de');
  await page.evaluate(() => window._prdCloseModal());
  await page.evaluate(() => window.openPRDSettingsModal('p883'));
  await page.waitForSelector('#prdSettingsType', { timeout: 10000 });
  await showsAll('automaton settings modal', MODAL_KEYS);
  await screenshot(page, '02b-automaton-settings-de');
  await page.evaluate(() => window._prdCloseModal());
  await clearToasts();
  await page.evaluate(() => window.openPRDSettingsModal('p883bad'));
  const failPrefix = de[LOAD_FAILED_KEY].split('%1$s')[0];
  const gotFail = await page.waitForFunction((w) => window._alertDock.alerts.some((a) => a.message.startsWith(w) && a.message.includes('injected failure')), failPrefix, { timeout: 8000 }).then(() => true, () => false);
  const failMsgs = await page.evaluate(() => window._alertDock.alerts.map((a) => a.message));
  seen.push({ what: 'automaton settings load fails', key: LOAD_FAILED_KEY, got: failMsgs });
  if (!gotFail) bad.push(`automaton settings load fails: the toasts ${JSON.stringify(failMsgs)} do not start with the German "${failPrefix}" and hold the error`);
  await clearToasts();
  await page.evaluate(() => window.openLaunchAutomatonWizard());
  await page.waitForFunction((w) => [...document.querySelectorAll('option')].some((o) => o.textContent.trim() === w), de.open_launch_automaton_wizard_project_directory, { timeout: 15000 }).catch(() => {});
  const dirOpt = await page.$$eval('option[value="__dir__"]', (os) => os.map((o) => o.textContent.trim()));
  seen.push({ what: 'launch wizard', key: 'open_launch_automaton_wizard_project_directory', got: dirOpt });
  if (!dirOpt.includes(de.open_launch_automaton_wizard_project_directory)) bad.push(`launch wizard: the project options read ${JSON.stringify(dirOpt)}, want the German "${de.open_launch_automaton_wizard_project_directory}"`);
  await screenshot(page, '03-launch-wizard-de');

  await saveLog('settings-modals-de', JSON.stringify({ calls, seen }, null, 2));
  if (bad.length) throw new Error(`texts still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-883 ok: ${seen.length} groups of texts of the settings, observer memory panel, ACME and LLM toasts, profile delete and Automaton modals show the German values`);
});
