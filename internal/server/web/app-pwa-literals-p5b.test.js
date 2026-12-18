'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const APP_JS = path.join(__dirname, 'app.js');

const NEW_KEYS = [
  ["load_comm_backends_status_no_backends_enabled", "No communication backends enabled."],
  ["load_comm_backends_status_checking", "checking…"],
  ["load_comm_backends_status_connected", "connected"],
  ["load_comm_backends_status_disconnected", "disconnected"],
  ["render_observer_peers_card_config", "Config"],
  ["render_observer_peers_card_shape_agent", "agent"],
  ["render_observer_peers_card_shape_standalone", "standalone"],
  ["render_observer_peers_card_shape_cluster", "cluster"],
  ["render_observer_peers_card_snapshot", "Snapshot"],
  ["render_observer_peers_card_peers_count", "Peers (%1$s)"],
  ["render_observer_peers_card_auto_refresh_hint", "Auto-refreshing every 8s — no need to click refresh"],
  ["render_observer_peers_card_live", "live"],
  ["load_routing_panel_pattern_regex", "Pattern (regex)"],
  ["load_routing_panel_backend_name", "Backend name"],
  ["load_routing_panel_test_routing", "Test routing"],
  ["load_routing_panel_task_text", "Task text…"],
  ["load_routing_panel_rules_count", "Rules (%1$s)"],
  ["load_routing_panel_no_rules_default_backend", "no rules — tasks route to the default backend"],
  ["channel_routing_add_rule_pattern_and_peer_required", "Pattern and peer are required"],
  ["channel_routing_add_rule_rule_added", "Rule added"],
  ["channel_routing_delete_rule_rule_deleted", "Rule deleted"],
  ["routing_add_rule_pattern_and_backend_required", "Pattern and backend are required"],
  ["routing_test_testing", "testing…"],
  ["routing_test_routes_to", "routes to %1$s"],
  ["routing_test_no_match_default_backend", "no match — uses default backend"],
  ["routing_test_error", "error: %1$s"],
  ["load_orchestrator_panel_new_automaton_graph", "New Automaton graph"],
  ["load_orchestrator_panel_project_directory_optional", "Project directory (optional)"],
  ["load_orchestrator_panel_graphs_count", "Graphs (%1$s)"],
  ["load_orchestrator_panel_auto_refreshing", "Auto-refreshing every 8s"],
  ["load_orchestrator_panel_no_graphs", "no graphs — create one above"],
  ["load_orchestrator_panel_untitled", "untitled"],
  ["load_orchestrator_panel_automaton_one", "%1$s automaton"],
  ["load_orchestrator_panel_automaton_other", "%1$s automata"],
  ["load_orchestrator_panel_unavailable", "Orchestrator unavailable — set orchestrator.enabled: true"],
  ["orch_create_graph_title_required", "Title is required"],
  ["orch_create_graph_graph_created", "Graph created"],
  ["orch_run_graph_run_started", "Run started"],
  ["orch_delete_graph_confirm_cancel_delete", "Cancel/delete this graph?"],
  ["orch_delete_graph_graph_cancelled", "Graph cancelled"],
  ["load_cost_rates_config_no_rate_data", "No rate data — daemon unavailable."],
  ["load_cost_rates_config_usd_per_1000_tokens", "USD per 1,000 tokens. Leave blank to keep current value."],
  ["load_cost_rates_config_in_per_1k", "In / 1K"],
  ["load_cost_rates_config_out_per_1k", "Out / 1K"],
  ["load_cost_rates_config_save_rates", "Save rates"],
  ["load_cost_rates_config_reset_to_defaults", "Reset to defaults"],
  ["load_cost_rates_config_failed_to_load", "Failed to load cost rates."],
  ["save_cost_rates_failed_to_save", "Failed to save cost rates"],
  ["reset_cost_rates_reset_to_defaults", "Cost rates reset to defaults"],
  ["reset_cost_rates_failed_to_reset", "Failed to reset cost rates"],
  ["load_cooldown_status_active_remaining", "Active — %1$sm remaining"],
  ["load_cooldown_status_no_active_cooldown", "No active cooldown"],
  ["load_cooldown_status_set_for", "Set for:"],
  ["load_cooldown_status_failed_to_load", "Failed to load cooldown status."],
  ["set_cooldown_cooldown_set_for", "Cooldown set for %1$s"],
  ["set_cooldown_failed_to_set", "Failed to set cooldown"],
  ["clear_cooldown_cooldown_cleared", "Cooldown cleared"],
  ["clear_cooldown_failed_to_clear", "Failed to clear cooldown"],
  ["load_branding_panel_saved_to_config", "Tagline and logo path are saved to %1$s and %2$s in config."],
  ["load_branding_panel_view_current_logo", "View current logo"],
  ["load_branding_panel_tagline", "Tagline"],
  ["load_branding_panel_tagline_placeholder", "e.g. AI-powered dev assistant"],
  ["load_branding_panel_logo_path", "Logo path"],
  ["load_branding_panel_logo_path_placeholder", "Absolute path to PNG/SVG on server"],
  ["load_branding_panel_failed_to_load", "Failed to load splash info."],
  ["save_branding_enter_whole_number", "Enter a whole number of seconds from 0 to 60"],
  ["save_branding_failed_to_save", "Failed to save branding"],
  ["load_analytics_panel_range", "Range:"],
  ["load_analytics_panel_success_rate", "Success rate: %1$s%"],
  ["load_analytics_panel_err", "Err"],
  ["load_analytics_panel_bar", "Bar"],
  ["load_analytics_panel_failed_to_load", "Failed to load analytics."],
  ["render_evals_panel_vs_threshold", "(vs %1$s%)"]
];

const REUSED_KEYS = ["state_config_unavailable", "action_test", "state_unavailable", "obs_peer_no_peers", "sessions_never", "dash_card_remove", "channel_routing_add", "compute_add_btn", "automata_type_registry_description", "btn_create", "action_run", "btn_cancel", "automata_tmpl_field_title", "automata_detail_backend", "btn_save", "state_saved", "compute_drain_reason_label", "usage_backoff_clear", "dash_series_date", "stats_row_total", "action_ok", "evals_passed", "evals_failed", "stats_no_sessions_range", "settings_finished_oneshots_unavailable", "memory_ceiling_source_default", "comm_matrix_test_success", "channel_routing_desc", "channel_routing_pattern", "channel_routing_peer", "channel_routing_automata_type", "channel_routing_project_dir", "channel_routing_title", "channel_routing_no_rules", "evals_intro", "evals_empty_suites", "evals_threshold", "evals_cases", "evals_btn_run", "evals_recent", "evals_btn_detail", "evals_running"];

const FALLBACKS = {
  "comm_matrix_test_success": "Matrix test message sent",
  "channel_routing_desc": "Route incoming channel commands to federation peers",
  "channel_routing_add": "Add rule",
  "channel_routing_pattern": "Channel pattern (regex)",
  "channel_routing_peer": "Route to peer",
  "channel_routing_automata_type": "Automata type (optional)",
  "channel_routing_project_dir": "Project dir (optional)",
  "channel_routing_title": "Channel Routing",
  "channel_routing_no_rules": "No channel routing rules configured",
  "state_saved": "Saved.",
  "stats_no_sessions_range": "No sessions in range.",
  "evals_intro": "Rubric-based grading suites at ~/.datawatch/evals/<name>.yaml. Replaces the legacy binary verifier.",
  "evals_empty_suites": "No suites yet. Drop a YAML file into ~/.datawatch/evals/ and reload.",
  "evals_threshold": "threshold",
  "evals_cases": "cases",
  "evals_btn_run": "Run",
  "evals_recent": "Recent Runs",
  "evals_btn_detail": "detail",
  "evals_running": "Running ",
  "evals_passed": "PASS",
  "evals_failed": "FAIL"
};

const OLD_REUSED_LITERALS = ["Config unavailable", "Test", "Unavailable", "no peers registered", "never", "Remove", "Add rule", "Add", "Description (optional)", "Create", "Run", "Cancel", "Title (required)", "Backend", "Save", "Saved.", "unavailable", "default", "Reason (optional)", "Clear", "Date", "Total", "OK", "PASS", "FAIL"];

const SAME_AS_ENGLISH = {
  de: {"render_observer_peers_card_snapshot": "Snapshot is the German word too", "render_observer_peers_card_peers_count": "Peers is the German word, as in obs_peer_no_peers", "render_observer_peers_card_live": "live is the German word too"},
  es: {"render_observer_peers_card_peers_count": "peers is kept in Spanish, as in obs_peer_no_peers", "load_analytics_panel_err": "Err is the Spanish abbreviation too", "routing_test_error": "error is the Spanish word too"},
  fr: {"render_observer_peers_card_shape_agent": "agent is the French word too", "render_observer_peers_card_shape_cluster": "cluster is the French word too", "load_branding_panel_tagline": "Slogan is the French word too", "load_analytics_panel_err": "Err is the French abbreviation too"},
  ja: {}
};

const MIN_DRAWN = {
  "render_observer_peers_card_live": 2,
  "channel_routing_add_rule_rule_added": 2,
  "channel_routing_delete_rule_rule_deleted": 2,
  "save_branding_enter_whole_number": 2,
  "state_saved": 2,
  "action_test": 2
};

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function placeholders(s) {
  return (String(s).match(/%\d+\$[sdv]/g) || []).sort().join(',');
}

function pseudo() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = placeholders(en[k]);
    out[k] = '⟦' + k + '⟧' + (ph ? ' ' + ph.split(',').join(' ') : '');
  }
  return out;
}

function blank() {
  const out = {};
  for (const k of Object.keys(bundle('en'))) out[k] = '';
  return out;
}

const loose = (old) => new RegExp('(?<![A-Za-z_])' + old.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![A-Za-z_])');

const unescapeHtml = (s) => s.replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');

const tick = async () => { for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r)); };

function capEl(seen) {
  const e = {
    style: {}, dataset: {}, children: [], scrollTop: 0, scrollHeight: 0,
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    appendChild() {}, removeChild() {}, remove() {}, prepend() {}, addEventListener() {}, setAttribute() {},
    getAttribute() { return null; }, querySelector() { return null; }, querySelectorAll() { return []; }, focus() {},
  };
  let html = '';
  let text = '';
  let val = '';
  Object.defineProperty(e, 'innerHTML', { get() { return html; }, set(v) { html = String(v); seen.push(html); } });
  Object.defineProperty(e, 'textContent', { get() { return text; }, set(v) { text = String(v); seen.push(text); } });
  Object.defineProperty(e, 'value', { get() { return val; }, set(v) { val = String(v); } });
  return e;
}

function boot(bundleObj) {
  const seen = [];
  const toasts = [];
  const confirms = [];
  const ids = {};
  let reply = () => Promise.resolve({});
  const sb = buildSandbox({});
  vm.createContext(sb);
  loadScript(APP_JS, sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.document.getElementById = (id) => ids[id] || (ids[id] = capEl(seen));
  sb.document.createElement = () => capEl(seen);
  sb.showToast = (msg, type) => { toasts.push({ msg, type }); };
  sb.showConfirmModal = (msg, cb) => { confirms.push(msg); cb(); };
  sb.navigate = () => {};
  sb.loadEvalsPanel = () => {};
  sb.apiFetch = (url, opts) => reply(url, opts || {});
  return {
    sb, ids, toasts, confirms, seen,
    reply: (f) => { reply = f; },
    text: () => [].concat(seen, toasts.map(x => x.msg), confirms).join('\n'),
  };
}

const R = (map) => (url) => {
  for (const [k, v] of Object.entries(map)) {
    if (url === k || url.startsWith(k + '?')) return typeof v === 'function' ? v() : Promise.resolve(v);
  }
  return Promise.resolve({});
};
const FAIL = () => Promise.reject(new Error('a1'));

async function drive(bundleObj) {
  const h = boot(bundleObj);
  const sb = h.sb;
  const set = (id, v) => { sb.document.getElementById(id).value = v; };

  h.reply(R({ '/api/config': { telegram: { enabled: true }, matrix: { enabled: true } }, '/api/matrix/status': { connected: true, user_id: '' } }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({ '/api/config': null }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({ '/api/config': {} }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({ '/api/config': { matrix: { enabled: true } }, '/api/matrix/status': { connected: false } }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({ '/api/config': { matrix: { enabled: true } }, '/api/matrix/status': null }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({ '/api/config': { matrix: { enabled: true } }, '/api/matrix/status': FAIL }));
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(FAIL);
  sb.loadCommBackendsStatus();
  await tick();
  h.reply(R({}));
  sb.matrixSendTest();
  await tick();

  const now = Date.now();
  h.reply(R({
    '/api/observer/stats': { up: 1 },
    '/api/observer/peers': { peers: [{ name: 'n1', shape: 'A', last_push_at: new Date(now - 2000).toISOString() }, { name: 'n2', shape: 'B' }, { name: 'n3', shape: 'C' }, { name: 'n4' }] },
    '/api/observer/config': { k: 'v' },
  }));
  sb.renderObserverPeersCard('observerPeersPanel');
  await tick();
  h.reply(R({ '/api/observer/peers': { peers: [] } }));
  sb.renderObserverPeersCard();
  await tick();

  h.reply(R({ '/api/routing-rules': { rules: [{ pattern: 'p1', backend: 'b1', description: 'd1' }] } }));
  sb.loadRoutingPanel();
  await tick();
  h.reply(R({ '/api/routing-rules': { rules: [] } }));
  sb.loadRoutingPanel();
  await tick();
  h.reply(FAIL);
  sb.loadRoutingPanel();
  await tick();
  h.reply(R({ '/api/routing-rules': { rules: [] } }));
  sb.routingAddRule();
  set('routingPattern', 'x');
  sb.routingAddRule();
  set('routingPattern', '');
  set('routingBackend', 'b');
  sb.routingAddRule();
  set('routingPattern', 'x');
  sb.routingAddRule();
  await tick();
  sb.routingDeleteRule(0);
  await tick();
  set('routingTestTask', 'task1');
  h.reply(R({ '/api/routing-rules/test': { matched: true, backend: 'b1' } }));
  sb.routingTest();
  await tick();
  h.reply(R({ '/api/routing-rules/test': { matched: false } }));
  sb.routingTest();
  await tick();
  h.reply(FAIL);
  sb.routingTest();
  await tick();

  h.reply(R({ '/api/channel/routing': { rules: [{ channel_pattern: 'c1', peer_name: 'p1', automata_type: 'a1', default_project_dir: 'd1' }] } }));
  sb.loadChannelRoutingPanel();
  await tick();
  h.reply(R({ '/api/channel/routing': { rules: [] } }));
  sb.loadChannelRoutingPanel();
  await tick();
  sb.channelRoutingAddRule();
  set('crPattern', 'x');
  sb.channelRoutingAddRule();
  set('crPattern', '');
  set('crPeer', 'y');
  sb.channelRoutingAddRule();
  set('crPattern', 'x');
  sb.channelRoutingAddRule();
  await tick();
  sb.channelRoutingDeleteRule(0);
  await tick();
  sb.renderRoutingView();
  sb.renderOrchestratorView();

  h.reply(R({ '/api/orchestrator/graphs': { graphs: [{ id: 'g1', title: '', status: 'running', nodes: [1] }, { id: 'g2', title: 't2', nodes: [1, 2] }, { id: '', status: 'pending' }] } }));
  sb.loadOrchestratorPanel();
  await tick();
  h.reply(R({ '/api/orchestrator/graphs': { graphs: [] } }));
  sb.loadOrchestratorPanel();
  await tick();
  h.reply(() => Promise.reject(new Error('')));
  sb.loadOrchestratorPanel();
  await tick();
  h.reply(R({}));
  sb.orchCreateGraph();
  set('orchTitle', 'T');
  sb.orchCreateGraph();
  await tick();
  sb.orchRunGraph('g1');
  await tick();
  sb.orchDeleteGraph('g1');
  await tick();

  h.reply(R({ '/api/cost/rates': { rates: { bk1: { in_per_k: 1, out_per_k: 2 } } } }));
  sb.loadCostRatesConfig();
  await tick();
  h.reply(R({ '/api/cost/rates': { rates: {} } }));
  sb.loadCostRatesConfig();
  await tick();
  h.reply(FAIL);
  sb.loadCostRatesConfig();
  await tick();
  h.reply(R({}));
  sb.saveCostRates();
  await tick();
  h.reply(FAIL);
  sb.saveCostRates();
  await tick();
  h.reply(R({}));
  sb.resetCostRates();
  await tick();
  h.reply(FAIL);
  sb.resetCostRates();
  await tick();

  h.reply(R({ '/api/cooldown': { active: true, until_unix_ms: Date.now() + 270000, reason: 'why1' } }));
  sb.loadCooldownStatus();
  await tick();
  h.reply(R({ '/api/cooldown': { active: false } }));
  sb.loadCooldownStatus();
  await tick();
  h.reply(FAIL);
  sb.loadCooldownStatus();
  await tick();
  h.reply(R({}));
  sb.setCooldown(30);
  await tick();
  sb.setCooldown(60);
  await tick();
  sb.clearCooldown();
  await tick();
  h.reply(FAIL);
  sb.setCooldown(15);
  await tick();
  sb.clearCooldown();
  await tick();

  h.reply(R({ '/api/splash/info': { logo_url: '/l.png', tagline: 'tg' }, '/api/config': { session: { splash_logo_path: '/p' }, ui: {} } }));
  sb.loadBrandingPanel();
  await tick();
  h.reply(FAIL);
  sb.loadBrandingPanel();
  await tick();
  h.reply(R({}));
  set('splashMinSeconds', '');
  sb.saveBranding();
  set('splashMinSeconds', '5');
  set('splashMinSecondsNewVersion', 'x');
  sb.saveBranding();
  set('splashMinSecondsNewVersion', '9');
  sb.saveBranding();
  await tick();
  h.reply(FAIL);
  sb.saveBranding();
  await tick();

  h.reply(R({ '/api/analytics': { success_rate: 0.5, buckets: [{ date: 'd1', session_count: 3, failed: 1, killed: 0 }] } }));
  sb.loadAnalyticsPanel();
  await tick();
  h.reply(R({ '/api/analytics': { buckets: [] } }));
  sb.loadAnalyticsPanel();
  await tick();
  h.reply(FAIL);
  sb.loadAnalyticsPanel();
  await tick();

  const suites = [{ name: 's1', mode: 'm1', pass_threshold: 0.8, case_count: 2 }];
  const runs = [{ id: 'run-aaaaaaaa', suite: 's1', pass: true, pass_rate: 0.9, threshold: 0.8 }, { id: 'run-bbbbbbbb', suite: 's1', pass: false, pass_rate: 0.1, threshold: 0.8 }];
  sb._renderEvalsPanel(sb.document.getElementById('evalsPanelA'), suites, runs);
  sb._renderEvalsPanel(sb.document.getElementById('evalsPanelB'), [], []);
  h.reply(R({ '/api/evals/run': { pass: true, pass_rate: 0.9 } }));
  sb.evalsRun('s1');
  await tick();
  h.reply(R({ '/api/evals/run': { pass: false, pass_rate: 0.1 } }));
  sb.evalsRun('s1');
  await tick();
  sb._ubOpt('v1', true, 'text1');
  return { h, seen: h.text(), items: h.seen };
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the settings panels use is in the five bundles with the old English and the same placeholders', () => {
  const en = bundle('en');
  for (const [key, old] of NEW_KEYS) {
    assert.equal(en[key], old, key + ' keeps the old English byte for byte');
    for (const lang of LANGS) {
      const b = bundle(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' has ' + key);
      assert.equal(placeholders(b[key]), placeholders(old), lang + ' ' + key + ' placeholders');
      if (lang !== 'en' && b[key] === old) {
        assert.ok(SAME_AS_ENGLISH[lang] && SAME_AS_ENGLISH[lang][key], lang + ' ' + key + ' is English');
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) {
      const b = bundle(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' has the reused key ' + key);
      assert.equal(placeholders(b[key]), placeholders(en[key]), lang + ' ' + key + ' placeholders');
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the toasts, dialogs and text of the settings panels come from the bundle and show no English', async () => {
  const { seen } = await drive(pseudo());
  for (const [key] of NEW_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' is drawn through t()');
  }
  for (const key of REUSED_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' (reused) is drawn through t()');
  }
  for (const [peer, key] of [['n1', 'agent'], ['n2', 'standalone'], ['n3', 'cluster']]) {
    assert.ok(new RegExp('<strong>' + peer + '</strong>\\s*<span[^>]*>⟦render_observer_peers_card_shape_' + key + '⟧</span>').test(seen), peer + ' shows its shape ' + key);
  }
  for (const [key, min] of Object.entries(MIN_DRAWN)) {
    const n = seen.split('⟦' + key + '⟧').length - 1;
    assert.ok(n >= min, key + ' is drawn ' + n + ' times, every call site must draw it (at least ' + min + ')');
  }
  const bare = await drive(blank());
  const asText = bare.seen;
  for (const old of Object.values(FALLBACKS)) assert.ok(!loose(old).test(unescapeHtml(asText)), 'an English fallback is left: ' + old);
  const literals = NEW_KEYS.map(([, old]) => old).concat(OLD_REUSED_LITERALS);
  for (const old of literals) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (!plain) continue;
    assert.ok(!bare.items.includes(plain), 'old English written as text: ' + plain);
    assert.ok(!asText.includes('>' + plain + '<'), 'old English left as a text node: ' + plain);
    assert.ok(!asText.includes('="' + plain + '"'), 'old English left as an attribute: ' + plain);
    if (plain.length > 6 && plain.includes(' ')) assert.ok(!loose(plain).test(asText), 'old English still drawn: ' + plain);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the settings panels are German and the arguments keep their order', async () => {
  const { h, seen, items } = await drive(bundle('de'));
  const toasts = h.toasts.map(x => x.msg);
  for (const want of ['Regel hinzugefügt', 'Regel gelöscht', 'Muster und Partner sind erforderlich', 'Muster und Backend sind erforderlich',
    'Titel ist erforderlich', 'Graph erstellt', 'Lauf gestartet', 'Graph abgebrochen', 'Tarife konnten nicht gespeichert werden',
    'Tarife auf Standard zurückgesetzt', 'Tarife konnten nicht zurückgesetzt werden', 'Cooldown gesetzt für 30m', 'Cooldown gesetzt für 1h',
    'Cooldown aufgehoben', 'Cooldown konnte nicht gesetzt werden', 'Cooldown konnte nicht aufgehoben werden',
    'Geben Sie eine ganze Zahl von Sekunden zwischen 0 und 60 ein', 'Branding konnte nicht gespeichert werden', 'Laufe s1…',
    'Testnachricht gesendet']) {
    assert.ok(toasts.includes(want), want + ' in ' + JSON.stringify(toasts));
  }
  assert.ok(h.confirms.includes('Diesen Graphen abbrechen/löschen?'), JSON.stringify(h.confirms));
  const count = (list, text) => list.filter(x => x === text).length;
  assert.equal(count(toasts, 'Muster und Backend sind erforderlich'), 3, 'routing rule needs pattern and backend, each missing alone refused');
  assert.equal(count(toasts, 'Muster und Partner sind erforderlich'), 3, 'channel rule needs pattern and peer, each missing alone refused');
  assert.equal(seen.split('Erfolgsquote:').length - 1, 1, 'success rate shown only when the answer has one');
  assert.equal(seen.split('● getrennt').length - 1, 2, 'a missing and a false connected state both read disconnected');
  assert.ok(seen.includes('>?<'), 'a peer without a shape shows a question mark');
  for (const want of ['Konfiguration nicht verfügbar', 'Keine Kommunikations-Backends aktiviert.', 'wird geprüft…', 'getrennt', 'nicht verfügbar',
    'Peers (4)', 'Regeln (1)', 'Graphen (3)', 'Aktiv — noch 5m', 'Kein aktiver Cooldown', 'Erfolgsquote: 50.0%',
    'leitet an <strong>b1</strong>', 'Fehler: a1', 'keine Übereinstimmung — verwendet Standard-Backend', 'wird getestet…',
    '(gegen 80%)', 'Muster (Regex)', 'Ein / 1K', 'Fehl.', 'Gespeichert.', 'Keine Tarifdaten — Daemon nicht verfügbar.',
    'Cooldown-Status konnte nicht geladen werden.', 'Analysen konnten nicht geladen werden.', 'Splash-Informationen konnten nicht geladen werden.',
    'Tarife konnten nicht geladen werden.', 'Orchestrator nicht verfügbar — orchestrator.enabled: true setzen',
    'Slogan und Logo-Pfad werden in <code>session.splash_tagline</code> und <code>session.splash_logo_path</code> in der Konfiguration gespeichert.',
    '>Agent<', '>eigenständig<', '>Cluster<', '>1 Automat<', '>2 Automaten<', '>ohne Titel<']) {
    const hit = want.startsWith('>') ? seen.includes(want) : (seen.includes(want) || items.includes(want));
    assert.ok(hit, want + ' in the German run');
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('an empty bundle value never brings back the old English fallback of a reused key', async () => {
  for (const [key, old] of Object.entries(FALLBACKS)) {
    const b = pseudo();
    b[key] = '';
    const { seen } = await drive(b);
    assert.ok(!loose(old.trim()).test(unescapeHtml(seen)), key + ' shows its old English fallback: ' + old);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a quote in a translated placeholder stays inside the attribute of the routing inputs', async () => {
  const b = pseudo();
  b.load_routing_panel_pattern_regex = 'p"q';
  b.channel_routing_pattern = 'c"d';
  const { seen } = await drive(b);
  assert.ok(seen.includes('placeholder="p&quot;q"'), 'routing pattern placeholder is escaped');
  assert.ok(seen.includes('placeholder="c&quot;d"'), 'channel routing pattern placeholder is escaped');
});
