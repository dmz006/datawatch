const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = (l) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'));
const NEW_ENGLISH = {"add_det_pattern_pattern_added": "Pattern added", "alert_send_cmd_sent": "Sent: %1$s", "create_alert_rule_alert_rule_saved": "Alert rule saved", "create_alert_rule_name_required": "Name required", "create_exit_hook_exit_hook_added": "Exit hook added", "create_exit_hook_session_name_required": "Session name required", "create_filter_filter_saved": "Filter saved", "create_saved_cmd_command_saved": "Command saved", "create_saved_cmd_name_command_required": "Name and command required", "dash_build_grid_add_card": "Add Card", "dash_card_html_height_click_toggle_rows": "Height (click to toggle 1/2 rows)", "dash_card_html_width_click_to_cycle": "Width (click to cycle)", "dash_fetch_cost_report_cost_report_unavailable": "cost report unavailable", "dash_fetch_heatmap_failed_to_load": "Failed to load", "dash_render_guardrails_no_verdicts_yet": "No verdicts yet", "dash_render_memory_scope_total_entries": "total entries", "dash_render_smoke_click_run_to_expand": "Click a run to expand", "dash_render_smoke_no_runs": "No runs — start <code>release-smoke.sh</code> or <code>run-tests.sh</code>", "dash_render_smoke_none": "— none —", "dash_render_smoke_pending": "%1$s pending", "dash_render_smoke_tests_failed": "%1$s tests failed", "dash_render_smoke_tests_passed": "%1$s tests passed", "dash_render_smoke_tests_skipped": "%1$s tests skipped", "dash_render_tree_active_sessions": "Active Sessions", "dash_render_tree_no_active_automata": "no active automata", "delete_selected_schedules_delete_scheduled_events": "Delete %1$s scheduled event(s)?", "delete_selected_schedules_deleted_events": "Deleted %1$s events", "delete_selected_schedules_no_items_selected": "No items selected", "draw_gantt_now": "NOW", "edit_schedule_prompt_edit_command": "Edit command:", "edit_schedule_prompt_new_time_iso_empty": "New time (ISO, or empty to keep):", "edit_schedule_prompt_schedule_updated": "Schedule updated", "edit_schedule_prompt_update_failed": "Update failed: %1$s", "integ_howto_link_api_reference_post_result": "API reference — POST /api/sessions/{session_id}/result", "load_acme_health_card_expires_in": "expires in %1$sd", "load_acme_health_card_issuing": "issuing…", "load_acme_health_card_not_issued": "not issued", "load_alert_rules_no_alert_rules_configured": "No alert rules configured.", "load_channel_bridge_bridge": "Bridge: %1$s %2$s", "load_channel_bridge_js_fallback": "JS (fallback)", "load_channel_bridge_mcp": "MCP: %1$s", "load_channel_bridge_node": "node: %1$s", "load_channel_bridge_run_cleanup_stale_mcp_json": "Run <code>datawatch channel cleanup-stale-mcp-json</code> to remove.", "load_channel_bridge_stale_mcp_json_files": "Stale .mcp.json files (point at missing channel.js):", "load_channel_bridge_unavailable": "unavailable", "load_channel_diagnostics_no_active_sessions": "(no active sessions)", "load_channel_diagnostics_unavailable": "unavailable", "load_detection_filters_add_pattern": "Add pattern...", "load_detection_filters_completion_patterns": "Completion Patterns", "load_detection_filters_completion_patterns_desc": "Session completed markers", "load_detection_filters_global_patterns_applied": "Global patterns applied to all backends without structured channels.", "load_detection_filters_input_needed": "Input Needed", "load_detection_filters_input_needed_desc": "Explicit input-needed protocol markers", "load_detection_filters_notify_cooldown_sec": "Notify cooldown (sec):", "load_detection_filters_prompt_debounce_sec": "Prompt debounce (sec):", "load_detection_filters_prompt_patterns": "Prompt Patterns", "load_detection_filters_prompt_patterns_desc": "Substrings that indicate waiting for input", "load_detection_filters_rate_limit_patterns": "Rate Limit Patterns", "load_detection_filters_rate_limit_patterns_desc": "Rate limit hit markers", "load_detection_filters_timing": "Timing", "load_detection_filters_timing_help": "Debounce: wait N sec after prompt detected before alerting. Cooldown: min sec between repeat alerts. Settle: session must stay waiting N sec before an alert/push is sent. Repeat: don't re-alert the same prompt within N sec.", "load_ebpf_network_traffic_in": "In", "load_ebpf_network_traffic_out": "Out", "load_ebpf_network_traffic_pid": "PID %1$s", "load_ebpf_network_traffic_process": "Process", "load_ebpf_status_observer_disabled": "observer disabled", "load_exit_hooks_cooldown": "cooldown:%1$ss", "load_exit_hooks_last": "last: %1$s", "load_exit_hooks_never": "never", "load_exit_hooks_no_exit_hooks_configured": "No exit hooks configured.", "load_filters_no_filters": "No filters. Run <code>datawatch seed</code> to populate defaults.", "load_filters_pattern_regex": "Pattern (regex)", "load_filters_value_optional": "Value (optional)", "load_peer_resource_overview_no_peer_data": "no peer data", "load_peer_resource_overview_no_snapshot": "no snapshot", "load_plugins_status_invoke_one": "%1$s invoke", "load_plugins_status_invoke_other": "%1$s invokes", "load_plugins_status_invokes_title": "invokes: %1$s", "load_plugins_status_last_error": "last-error", "load_plugins_status_native": "native", "load_plugins_status_none_installed": "none installed", "load_plugins_status_plugin_docs": "plugin docs", "load_saved_commands_command": "Command", "load_saved_commands_no_saved_commands": "No saved commands. Run <code>datawatch seed</code> to populate defaults.", "load_saved_commands_seeded": "(seeded)", "load_schedules_list_cron": "cron", "load_schedules_list_cron_title": "Cron: %1$s", "load_schedules_list_failed_to_load_schedules": "Failed to load schedules.", "load_schedules_list_no_scheduled_events": "No scheduled events.", "load_schedules_list_page": "Page %1$s/%2$s", "load_schedules_list_prev": "Prev", "open_add_server_from_picker_access_token_required": "Access token required", "open_add_server_from_picker_paste_your_access_token": "Paste your access token", "remove_det_pattern_pattern_removed": "Pattern removed", "remove_observer_peer_confirm_remove_peer": "Remove peer \"%1$s\"?\nIt will auto-re-register on next push (token rotates).", "remove_observer_peer_remove_failed": "Remove failed", "remove_observer_peer_remove_failed_status": "Remove failed: %1$s", "remove_observer_peer_removed_peer": "Removed peer %1$s", "render_dashboard_view_card": "Card", "render_dashboard_view_dashboard": "DASHBOARD", "render_dashboard_view_live_ws": "live · ws", "render_observer_snapshot_click_drill_process_tree": "Click to drill into process tree", "render_observer_snapshot_cpu": "cpu %1$s%", "render_observer_snapshot_envelopes_one": "%1$s envelope · click any row to expand its process tree", "render_observer_snapshot_envelopes_other": "%1$s envelopes · click any row to expand its process tree", "render_observer_snapshot_loading_process_tree": "Loading process tree…", "render_observer_snapshot_no_envelopes_snapshot": "No envelopes in this snapshot.", "render_observer_snapshot_procs_fds": "%1$s procs · %2$s fds", "render_observer_snapshot_rss": "rss %1$s MB", "save_cmd_edit_command_updated": "Command updated", "save_det_timing_detection_timing_saved": "Detection timing saved", "save_filter_edit_filter_updated": "Filter updated", "save_filter_edit_pattern_action_required": "Pattern and action required", "show_observer_peer_snapshot_fetching": "Fetching /api/observer/peers/%1$s/stats …", "show_observer_peer_snapshot_loading": "%1$s — loading…", "show_observer_peer_snapshot_peer_snapshot": "Peer snapshot", "show_observer_peer_snapshot_snapshot_unavailable": "Snapshot unavailable: %1$s", "toggle_filter_update_failed": "Update failed", "toggle_observer_envelope_failed_to_load_envelope": "Failed to load envelope: %1$s", "toggle_observer_envelope_more": "+%1$s more", "toggle_observer_envelope_no_process_detail": "No process detail for this envelope."};
const REUSED_KEYS = ["action_close", "action_delete", "action_done", "action_edit", "action_save", "common_delete_failed", "common_delete_failed_detail", "common_deleted", "common_error_detail", "common_failed_detail", "common_save_failed", "common_toggle_failed", "compute_add_btn", "compute_field_name_simple", "council_wizard_next_btn", "dash_card_remove", "dashboard_help_tip", "filter_saved_off", "nav_automata", "progress_help_label", "project_policy_bool_off", "project_policy_bool_on", "projects_gantt_status_failed", "projects_gantt_status_running", "sessions_delete_selected", "sessions_filters_tag_clear_all", "settings_detection_alert_repeat", "settings_detection_alert_settle", "skills_btn_connect", "skills_disabled", "skills_enabled", "skills_select_all"];
const SAME_AS_ENGLISH = {"load_channel_bridge_bridge": {"langs": ["de", "es"], "reason": "the technical word Bridge and two placeholders"}, "load_channel_bridge_mcp": {"langs": ["de", "es", "ja"], "reason": "the protocol name MCP and a placeholder"}, "load_channel_bridge_node": {"langs": ["es", "ja"], "reason": "the program name node and a placeholder"}, "load_ebpf_network_traffic_pid": {"langs": ["de", "es", "fr", "ja"], "reason": "only the technical word PID and a placeholder"}, "load_schedules_list_cron": {"langs": ["de", "es", "fr", "ja"], "reason": "the technical word cron"}, "load_schedules_list_cron_title": {"langs": ["de", "es", "ja"], "reason": "the technical word Cron and a placeholder"}, "load_schedules_list_page": {"langs": ["fr"], "reason": "a word that is the same in this language"}, "render_dashboard_view_dashboard": {"langs": ["de"], "reason": "the word DASHBOARD is the same in German"}, "render_dashboard_view_live_ws": {"langs": ["de"], "reason": "the word live and the protocol name ws"}, "render_observer_snapshot_cpu": {"langs": ["es", "ja"], "reason": "the unit word cpu and a placeholder"}, "render_observer_snapshot_rss": {"langs": ["es", "ja"], "reason": "the unit words rss and MB and a placeholder"}};

const placeholders = (s) => (String(s).match(/%\d+\$[sd]/g) || []).sort();

function loadApp(bundleObj) {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: bundleObj, fallback: bundleObj }) + ';', sandbox);
  vm.runInContext('window.__toasts = []; window.__confirms = []; window.__prompts = []; window.__els = {};' +
    'showToast = (m) => { window.__toasts.push(String(m)); };' +
    'confirm = (m) => { window.__confirms.push(String(m)); return true; };' +
    'prompt = (m) => { window.__prompts.push(String(m)); return null; };' +
    'document.getElementById = (id) => (window.__els[id] = window.__els[id] || { innerHTML: "", textContent: "", value: "", style: {}, classList: { add() {}, remove() {}, toggle() {} } });', sandbox);
  return sandbox;
}
const run = (sb, code) => vm.runInContext(code, sb);
const settle = async () => { for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r)); };
const pseudoBundle = () => {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) out[k] = '\u27e6' + k + '\u27e7' + placeholders(en[k]).map(p => ' ' + p).join('');
  return out;
};
const drawn = (sb) => JSON.stringify({ t: sb.window.__toasts, c: sb.window.__confirms, p: sb.window.__prompts, e: Object.values(sb.window.__els).map(e => e.innerHTML + '|' + e.textContent) });

test('every key of the card is in all five bundles with the same placeholders, the old English, and a real translation', () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const b = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const k of Object.keys(NEW_ENGLISH)) {
    assert.equal(b.en[k], NEW_ENGLISH[k], 'English value of ' + k);
  }
  for (const k of [...Object.keys(NEW_ENGLISH), ...REUSED_KEYS]) {
    for (const l of LANGS) assert.equal(typeof b[l][k], 'string', l + ' lacks ' + k);
    for (const l of LANGS.slice(1)) {
      assert.deepEqual(placeholders(b[l][k]), placeholders(b.en[k]), 'placeholders of ' + k + ' in ' + l);
      if (b[l][k] === b.en[k] && !Object.prototype.hasOwnProperty.call(NEW_ENGLISH, k)) continue;
      if (b[l][k] === b.en[k]) {
        const allow = SAME_AS_ENGLISH[k];
        assert.ok(allow && allow.langs.includes(l) && allow.reason, k + ' in ' + l + ' is the English text');
      }
    }
  }
});

test('the allow-list holds only keys whose value really is the same', () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const b = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const [k, a] of Object.entries(SAME_AS_ENGLISH)) for (const l of a.langs) assert.equal(b[l][k], b.en[k], k + ' ' + l);
});

test('with every value replaced by a marker the validation toasts show markers, never English', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(pseudoBundle());
  run(sb, 'createSavedCmd(); createFilter(); createAlertRule(); createExitHook(); deleteSelectedSchedules();');
  const marks = ['create_saved_cmd_name_command_required', 'save_filter_edit_pattern_action_required', 'create_alert_rule_name_required', 'create_exit_hook_session_name_required', 'delete_selected_schedules_no_items_selected'];
  assert.equal(sb.window.__toasts.length, marks.length);
  marks.forEach((m, i) => assert.ok(sb.window.__toasts[i].includes('\u27e6' + m + '\u27e7'), m + ' got ' + sb.window.__toasts[i]));
  for (const m of marks) assert.ok(!sb.window.__toasts.some(x => x.includes(NEW_ENGLISH[m])), 'English left for ' + m);
});

test('with every value replaced by a marker the failure toasts of the buttons show markers, never English', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(pseudoBundle());
  run(sb, "fetch = () => Promise.reject(new Error('down')); apiFetch = () => Promise.reject(new Error('down'));" +
    "deleteFilter(1); toggleAlertRule('a', true); deleteAlertRule('a'); toggleExitHook('h', true); deleteExitHook('h'); deleteSavedCmd('c'); removeObserverPeer('p1');");
  await settle();
  const out = sb.window.__toasts.join('\n');
  for (const m of ['common_delete_failed', 'common_toggle_failed', 'remove_observer_peer_remove_failed']) assert.ok(out.includes('\u27e6' + m + '\u27e7'), m);
  assert.ok(sb.window.__confirms[0].includes('\u27e6remove_observer_peer_confirm_remove_peer\u27e7') && sb.window.__confirms[0].includes('p1'));
  for (const english of ['Delete failed', 'Toggle failed', 'Remove failed', 'Remove peer']) assert.ok(!out.includes(english) && !sb.window.__confirms.join('').includes(english), english);
});

test('with every value replaced by a marker the schedule prompts and the lists show markers, never English', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(pseudoBundle());
  run(sb, "editSchedulePrompt('s1', 'cmd', '');");
  assert.ok(sb.window.__prompts[0].includes('\u27e6edit_schedule_prompt_edit_command\u27e7'));
  const items = [{ id: 'a', type: 'spawn', state: 'pending', command: 'x', created_at: '2030-01-01T00:00:00Z', cron_expr: '* * * * *' }, { id: 'b', type: 'spawn', state: 'pending', command: 'y', created_at: '2030-01-01T00:00:00Z' }];
  sb.__items = items;
  run(sb, "apiFetch = (u) => Promise.resolve(u.indexOf('/api/schedules') === 0 ? __items : []); loadSchedulesList(); loadSavedCommands(); loadFilters(); loadAlertRules(); loadExitHooks();");
  await settle();
  const html = drawn(sb);
  for (const m of ['load_schedules_list_cron', 'load_saved_commands_no_saved_commands', 'load_filters_no_filters', 'load_alert_rules_no_alert_rules_configured', 'load_exit_hooks_no_exit_hooks_configured', 'skills_select_all', 'sessions_delete_selected', 'action_edit', 'action_delete']) {
    assert.ok(html.includes('\u27e6' + m + '\u27e7'), m + ' not drawn');
  }
  for (const english of ['No saved commands', 'No filters.', 'No alert rules configured', 'No exit hooks configured', 'Select all', 'Delete selected', 'title=\\"Edit\\"', 'title=\\"Delete\\"']) assert.ok(!html.includes(english), 'English left: ' + english);
});

test('with every value replaced by a marker the plugin list shows markers, never English', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(pseudoBundle());
  sb.__plugins = { native: [{ name: 'nat', enabled: true }], plugins: [{ name: 'p', enabled: false, invoke_count: 1, last_error: 'boom' }, { name: 'q', enabled: true, invoke_count: 3 }] };
  run(sb, "apiFetch = () => Promise.resolve(__plugins); loadPluginsStatus();");
  await settle();
  const html = drawn(sb);
  for (const m of ['load_plugins_status_native', 'load_plugins_status_invoke_one', 'load_plugins_status_invoke_other', 'load_plugins_status_invokes_title', 'load_plugins_status_last_error', 'skills_enabled', 'skills_disabled']) assert.ok(html.includes('\u27e6' + m + '\u27e7'), m);
  for (const english of ['>native<', ' invoke', 'last-error', '>enabled<', '>disabled<']) assert.ok(!html.includes(english), 'English left: ' + english);
  sb.__plugins = { native: [], plugins: [] };
  run(sb, 'loadPluginsStatus();');
  await settle();
  assert.ok(drawn(sb).includes('\u27e6load_plugins_status_none_installed\u27e7') && drawn(sb).includes('\u27e6load_plugins_status_plugin_docs\u27e7'));
});

test('the real German bundle fills toasts, dialogs, text nodes and attributes with the right arguments in the right order', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const de = bundle('de');
  const sb = loadApp(de);
  run(sb, "createSavedCmd(); fetch = () => Promise.resolve({ ok: false, status: 502 }); removeObserverPeer('peer-a1');");
  await settle();
  assert.equal(sb.window.__toasts[0], 'Name und Befehl erforderlich');
  assert.equal(sb.window.__toasts[1], 'Entfernen fehlgeschlagen: 502');
  assert.ok(sb.window.__confirms[0].startsWith('Peer "peer-a1" entfernen?'));
  sb.__cmds = [{ name: 'n1', command: 'c1' }];
  run(sb, "apiFetch = () => Promise.resolve(__cmds); loadSavedCommands();");
  await settle();
  const html = drawn(sb);
  assert.ok(html.includes('title=\\"Bearbeiten\\"') && html.includes('placeholder=\\"Befehl\\"') && html.includes('>Speichern<'), html);
  run(sb, "document.getElementById('x'); apiFetch = () => Promise.resolve([]); loadFilters();");
  await settle();
  assert.ok(drawn(sb).includes('Keine Filter.'));
});

test('a key with two placeholders puts the first argument where each language wants it', () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const keys = Object.keys(NEW_ENGLISH).filter(k => placeholders(NEW_ENGLISH[k]).length === 2);
  assert.ok(keys.length >= 3, keys.join());
  for (const l of LANGS) {
    const sb = loadApp(bundle(l));
    for (const k of keys) {
      const out = sb.window.t(k, ['a1', 'a2']);
      assert.ok(out.includes('a1') && out.includes('a2') && !/%\d\$/.test(out), l + ' ' + k + ': ' + out);
      if (l === 'en') assert.ok(out.indexOf('a1') < out.indexOf('a2'), k);
    }
  }
});

test('the bridge line puts the kind first and the ready mark second, and an empty value shows nothing instead of English', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(bundle('en'));
  sb.__info = { kind: 'go', ready: true };
  run(sb, "apiFetch = () => Promise.resolve(__info); loadChannelBridge();");
  await settle();
  assert.match(drawn(sb), /Bridge: <span[^>]*>Go<\/span> \u2713/);
  const empty = {};
  for (const k of Object.keys(bundle('en'))) empty[k] = '';
  const sb2 = loadApp(empty);
  run(sb2, 'createSavedCmd(); createFilter(); createAlertRule(); createExitHook(); deleteSelectedSchedules();');
  assert.deepEqual(Array.from(sb2.window.__toasts), ['', '', '', '', '']);
});

test('a plugin that was invoked once reads singular and one invoked three times reads plural', async () => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  const sb = loadApp(bundle('en'));
  sb.__plugins = { native: [], plugins: [{ name: 'p', enabled: true, invoke_count: 1 }, { name: 'q', enabled: true, invoke_count: 3 }] };
  run(sb, "apiFetch = () => Promise.resolve(__plugins); loadPluginsStatus();");
  await settle();
  const html = drawn(sb);
  assert.ok(html.includes('>1 invoke</span>'), html);
  assert.ok(html.includes('>3 invokes</span>'), html);
  assert.ok(html.includes('title=\\"invokes: 3\\"'), html);
});
