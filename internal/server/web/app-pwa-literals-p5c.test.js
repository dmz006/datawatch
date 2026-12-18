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
  ["delete_fed_peer_confirm_delete", "Delete federation peer \"%1$s\"?"],
  ["delete_fed_peer_delete_error", "delete error: %1$s"],
  ["delete_queue_item_confirm_delete", "Delete queue item %1$s?"],
  ["delete_queue_item_failed_to_delete", "Failed to delete queue item %1$s"],
  ["docs_search_run_no_matches", "No matches."],
  ["docs_search_run_searching", "Searching…"],
  ["docs_trust_accept_trusted", "Trusted %1$s"],
  ["docs_trust_bulk_accept_select_sources_first", "Select one or more sources first"],
  ["docs_trust_bulk_accept_trusted_count", "Trusted %1$s source(s)"],
  ["docs_trust_bulk_dismiss_dismissed_count", "Dismissed %1$s source(s)"],
  ["docs_trust_dismiss_dismissed", "Dismissed %1$s"],
  ["docs_trust_export_paste_this_into", "Paste this into your config.yaml's docs_search.trust block to make runtime trust survive a wipe."],
  ["docs_trust_export_title", "Trust list — YAML for config.yaml"],
  ["docs_trust_remove_untrusted", "Untrusted %1$s"],
  ["fed_match_decision_confirmed", "✓ confirmed: %1$s"],
  ["fed_match_decision_rejected", "✓ rejected: %1$s"],
  ["kill_orphaned_tmux_confirm_kill_all", "Kill all orphaned tmux sessions?"],
  ["kill_orphaned_tmux_failed_to_kill", "Failed to kill orphans"],
  ["kill_orphaned_tmux_sessions_killed", "Orphaned sessions killed"],
  ["load_audit_panel_action_filter", "Action filter"],
  ["load_audit_panel_actor_filter", "Actor filter"],
  ["load_audit_panel_failed_to_load", "Failed to load audit log."],
  ["load_audit_panel_load", "Load"],
  ["load_discussion_panel_failed_to_load", "Failed to load discussion scopes."],
  ["load_discussion_panel_no_scopes_yet", "(no discussion scopes yet)"],
  ["load_docs_trust_panel_failed", "failed"],
  ["load_docs_trust_panel_none", "none"],
  ["load_federation_peers_panel_no_peers_registered", "No federation peers registered."],
  ["load_federation_peers_panel_none", "none"],
  ["load_file_service_panel_failed_to_load", "Failed to load file service metadata."],
  ["load_file_service_panel_files_bytes", "— %1$s file(s), %2$s bytes"],
  ["load_file_service_panel_no_discussion_subdirectories", "(no discussion subdirectories)"],
  ["load_file_service_panel_no_peer_subdirectories", "(no peer subdirectories)"],
  ["load_file_service_panel_root", "Root: %1$s"],
  ["load_pipelines_panel_failed_to_load", "Failed to load pipelines."],
  ["load_pipelines_panel_no_pipelines", "No pipelines — start one via REST or CLI."],
  ["load_pipelines_panel_pipeline_one", "%1$s pipeline"],
  ["load_pipelines_panel_pipeline_other", "%1$s pipelines"],
  ["load_pipelines_panel_tasks_done", "%1$s/%2$s tasks"],
  ["load_plugins_panel_disable", "Disable"],
  ["load_plugins_panel_enable", "Enable"],
  ["load_plugins_panel_last_error", "⚠ last error"],
  ["load_plugins_panel_native", "Native"],
  ["load_plugins_panel_native_tag", "native"],
  ["load_plugins_panel_no_subprocess_plugins", "no subprocess plugins installed"],
  ["load_plugins_panel_reload_plugins", "Reload plugins"],
  ["load_plugins_panel_subprocess", "Subprocess"],
  ["load_templates_panel_add", "Add"],
  ["load_templates_panel_add_template", "+ Add template"],
  ["load_templates_panel_failed_to_load", "Failed to load templates."],
  ["load_templates_panel_no_templates", "No templates — add one above or via YAML %1$s."],
  ["load_tooling_panel_cleanup", "cleanup"],
  ["load_tooling_panel_failed_to_load", "Failed to load tooling status."],
  ["load_tooling_panel_no_backends", "No backends configured."],
  ["load_tooling_panel_none", "none"],
  ["load_tooling_panel_not_ignored", "⚠ not ignored"],
  ["load_tooling_panel_present", "present: %1$s"],
  ["load_work_queue_claimed_by", "Claimed By"],
  ["load_work_queue_failed_to_load", "Failed to load queue items."],
  ["load_work_queue_no_items_found", "No queue items found."],
  ["push_queue_item_failed_to_push", "Failed to push queue item."],
  ["push_queue_item_invalid_payload_json", "Invalid payload JSON: %1$s"],
  ["push_queue_item_role_required", "Role is required."],
  ["submit_fed_peer_form_name_required", "Name is required"],
  ["submit_fed_peer_form_url_required", "URL is required"],
  ["test_fed_peer_fail", "FAIL: %1$s"],
  ["test_fed_peer_no_error", "no error"],
  ["test_fed_peer_ok", "OK — %1$sms (%2$s)"],
  ["test_fed_peer_result", "federation peer test: %1$s → %2$s"],
  ["test_fed_peer_test_error", "test error: %1$s"],
  ["test_fed_peer_unknown_version", "unknown version"]
];

const REUSED_KEYS = ["stats_label_enabled", "disabled", "common_error_detail", "federation_observer_pull_source", "federation_observer_pull_stale", "federation_cap_group_label", "federation_peer_test_btn", "federation_peer_delete_btn", "federation_peer_readonly_hint", "files_peer_files", "files_discussion_files", "audit_no_entries_range", "memory_recall", "docs_pending_select_all", "docs_pending_bulk_trust", "docs_pending_bulk_dismiss", "docs_accept_btn", "docs_dismiss_btn", "automata_detail_id", "identity_field_role", "stats_supervisor_loop_state", "automata_detail_created", "action_delete", "new_prd_name_label", "automata_detail_backend", "automata_detail_project", "automata_detail_effort", "automata_tmpl_field_desc", "load_orchestrator_panel_auto_refreshing", "render_observer_peers_card_live", "btn_cancel"];

const FALLBACKS = {
  "federation_observer_pull_source": "Source",
  "federation_observer_pull_stale": "stale",
  "federation_cap_group_label": "Capability Group",
  "federation_peer_test_btn": "Test",
  "federation_peer_delete_btn": "Delete",
  "federation_peer_readonly_hint": "Read-only (peer token)",
  "files_peer_files": "Peer files",
  "files_discussion_files": "Discussion files",
  "memory_recall": "Recall",
  "audit_no_entries_range": "No audit entries in range.",
  "docs_pending_select_all": "select all",
  "docs_pending_bulk_trust": "Trust selected",
  "docs_pending_bulk_dismiss": "Dismiss selected",
  "docs_accept_btn": "Trust",
  "docs_dismiss_btn": "Dismiss"
};

const OLD_REUSED_LITERALS = ["enabled", "disabled", "Error: ", "ID", "Role", "State", "Created", "Name (required)", "Backend", "Project dir", "Effort", "Description", "Cancel", "live", "Auto-refreshing every 8s"];

const SAME_AS_ENGLISH = {
  "de": {
    "test_fed_peer_ok": "the value is OK, the unit ms and placeholders: the same in every language"
  },
  "es": {
    "load_pipelines_panel_pipeline_one": "pipeline is the technical word, as dash_sprint_pipeline keeps it",
    "load_pipelines_panel_pipeline_other": "pipeline is the technical word, as dash_sprint_pipeline keeps it",
    "test_fed_peer_ok": "the value is OK, the unit ms and placeholders: the same in every language"
  },
  "fr": {
    "load_pipelines_panel_pipeline_one": "pipeline is the technical word, as dash_sprint_pipeline keeps it",
    "load_pipelines_panel_pipeline_other": "pipeline is the technical word, as dash_sprint_pipeline keeps it",
    "test_fed_peer_ok": "the value is OK, the unit ms and placeholders: the same in every language"
  },
  "ja": {
    "test_fed_peer_ok": "the value is OK, the unit ms and placeholders: the same in every language"
  }
};

const MIN_DRAWN = {
  "docs_trust_bulk_accept_select_sources_first": 2,
  "load_plugins_panel_no_subprocess_plugins": 1,
  "load_federation_peers_panel_none": 1,
  "docs_trust_bulk_accept_trusted_count": 2,
  "load_pipelines_panel_pipeline_one": 1,
  "load_pipelines_panel_pipeline_other": 1,
  "federation_observer_pull_source": 1,
  "federation_observer_pull_stale": 2,
  "audit_no_entries_range": 1,
  "federation_peer_readonly_hint": 2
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
  const alerts = [];
  const modals = [];
  const ids = {};
  let reply = () => Promise.resolve({});
  let net = () => Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({}), text: () => Promise.resolve('') });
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
  sb.showModal = (o) => { modals.push(typeof o === 'string' ? o : o.title + '\n' + o.body); };
  sb.confirm = (msg) => { confirms.push(msg); return true; };
  sb.alert = (msg) => { alerts.push(msg); };
  sb.navigate = () => {};
  sb.URLSearchParams = URLSearchParams;
  sb.apiFetch = (url, opts) => reply(url, opts || {});
  sb.fetch = (url, opts) => net(url, opts || {});
  return {
    sb, ids, toasts, confirms, alerts, modals, seen,
    reply: (f) => { reply = f; },
    net: (f) => { net = f; },
    text: () => [].concat(seen, toasts.map(x => x.msg), confirms, alerts, modals).join('\n'),
  };
}

const R = (map) => (url) => {
  for (const [k, v] of Object.entries(map)) {
    if (url === k || url.startsWith(k + '?')) return typeof v === 'function' ? v() : Promise.resolve(v);
  }
  return Promise.resolve({});
};
const FAIL = () => Promise.reject(new Error('a1'));
const resp = (status, body) => () => Promise.resolve({ ok: status >= 200 && status < 300, status, json: () => Promise.resolve(body || {}), text: () => Promise.resolve(body ? JSON.stringify(body) : 'a1') });

async function drive(bundleObj) {
  const h = boot(bundleObj);
  const sb = h.sb;
  const set = (id, v) => { sb.document.getElementById(id).value = v; };

  h.reply(R({
    '/api/observer/peers': { peers: [{ name: 'p1', source: 'push', pull: { stale: true, stale_reason: 'r1' } }, { name: 'p2', shadow: true }] },
    '/api/federation/peers': [{ name: 'p1', url: 'u1', enabled: true, capabilities: ['cap-a', 'cap-b'] }, { name: 'p2', url: 'u2', enabled: false, observer_pull: true }],
  }));
  sb.loadFederationPeersPanel();
  await tick();
  h.reply(R({ '/api/federation/peers': [] }));
  sb.loadFederationPeersPanel();
  await tick();
  h.reply(R({ '/api/federation/peers': FAIL }));
  sb.loadFederationPeersPanel();
  await tick();

  h.reply(R({}));
  sb.fedMatchDecision('i1', 'confirm');
  await tick();
  sb.fedMatchDecision('i2', 'reject');
  await tick();
  sb.hideFedPeerForm();

  sb.submitFedPeerForm();
  set('fedPeerFormName', 'n1');
  sb.submitFedPeerForm();
  set('fedPeerFormURL', 'http://u');
  h.net(resp(403));
  sb.submitFedPeerForm();
  await tick();

  h.net(resp(200, { ok: true, latency_ms: 5, version: 'v1' }));
  sb.testFedPeer('p1');
  await tick();
  h.net(resp(200, { ok: true, latency_ms: 6 }));
  sb.testFedPeer('p2');
  await tick();
  h.net(resp(200, { ok: false, error: 'boom' }));
  sb.testFedPeer('p3');
  await tick();
  h.net(resp(200, { ok: false }));
  sb.testFedPeer('p4');
  await tick();
  h.net(FAIL);
  sb.testFedPeer('p5');
  await tick();

  h.net(resp(403));
  sb.deleteFedPeer('p1');
  await tick();
  h.net(FAIL);
  sb.deleteFedPeer('p2');
  await tick();

  h.reply(R({ '/api/tooling/status': { backends: [{ backend: 'b1', present: ['x1'], ignored: false }, { backend: 'b2', present: [], ignored: true }] } }));
  sb.loadToolingPanel();
  await tick();
  h.reply(R({ '/api/tooling/status': { backends: [] } }));
  sb.loadToolingPanel();
  await tick();
  h.reply(FAIL);
  sb.loadToolingPanel();
  await tick();

  h.reply(R({ '/api/files/meta': { root: '/r1', peers: [{ name: 'fp', file_count: 2, bytes: 3 }], discussions: [{ name: 'fd', file_count: 4, bytes: 5 }] } }));
  sb.loadFileServicePanel();
  await tick();
  h.reply(R({ '/api/files/meta': { root: '/r1' } }));
  sb.loadFileServicePanel();
  await tick();
  h.reply(FAIL);
  sb.loadFileServicePanel();
  await tick();

  h.reply(R({ '/api/audit': { entries: [] } }));
  sb.loadAuditPanel();
  await tick();
  h.reply(R({ '/api/audit': { entries: [{ ts: 1, action: 'a1', actor: 'ac1' }] } }));
  sb.loadAuditPanel();
  await tick();
  h.reply(FAIL);
  sb.loadAuditPanel();
  await tick();

  h.reply(R({ '/api/memory/discussion': { discussions: ['d1'] } }));
  sb.loadDiscussionPanel();
  await tick();
  h.reply(R({ '/api/memory/discussion': { discussions: [] } }));
  sb.loadDiscussionPanel();
  await tick();
  h.reply(FAIL);
  sb.loadDiscussionPanel();
  await tick();

  h.reply(R({}));
  sb.killOrphanedTmux();
  await tick();
  h.reply(FAIL);
  sb.killOrphanedTmux();
  await tick();

  h.reply(R({ '/api/queue': [{ id: 'q1', role: 'r1', state: 'pending', claimed_by: 'c1', created_at: 1 }] }));
  sb.loadWorkQueue();
  await tick();
  h.reply(R({ '/api/queue': [] }));
  sb.loadWorkQueue();
  await tick();
  h.reply(FAIL);
  sb.loadWorkQueue();
  await tick();
  h.net(resp(200));
  sb.deleteQueueItem('q1');
  await tick();
  h.net(resp(500));
  sb.deleteQueueItem('q2');
  await tick();
  sb.pushQueueItem();
  set('newQueueRole', 'r1');
  set('newQueuePayload', '{x');
  sb.pushQueueItem();
  set('newQueuePayload', '{}');
  h.net(resp(200));
  sb.pushQueueItem();
  await tick();
  set('newQueueRole', 'r1');
  h.net(resp(500));
  sb.pushQueueItem();
  await tick();

  set('docsSearchInput', 'q');
  h.reply(R({ '/api/docs/search': { hits: [{ path: 'p1', title: 't1', source: 's1', index_kind: 'k1', score: 1, excerpt: 'e1' }] } }));
  sb.docsSearchRun();
  await tick();
  h.reply(R({ '/api/docs/search': { hits: [] } }));
  sb.docsSearchRun();
  await tick();

  h.reply(R({
    '/api/docs/trust': { trusted: [{ source: 'core' }, { source: 's1', granted_by: 'g1' }] },
    '/api/docs/trust/pending': { pending: [{ source: 's2', detail: 'd2' }] },
  }));
  sb.loadDocsTrustPanel();
  await tick();
  h.reply(R({ '/api/docs/trust/pending': { pending: [] } }));
  sb.loadDocsTrustPanel();
  await tick();
  h.reply(FAIL);
  sb.loadDocsTrustPanel();
  await tick();

  h.reply(R({}));
  sb.docsTrustBulkAccept();
  sb.docsTrustBulkDismiss();
  sb.document.querySelectorAll = () => [{ dataset: { source: 's2' } }, { dataset: { source: 's3' } }];
  h.reply(R({ '/api/docs/trust/accept': { added: 7 }, '/api/docs/trust/dismiss': { dismissed: 8 } }));
  sb.docsTrustBulkAccept();
  await tick();
  sb.docsTrustBulkDismiss();
  await tick();
  h.reply(R({}));
  sb.docsTrustBulkAccept();
  await tick();
  sb.docsTrustBulkDismiss();
  await tick();
  sb.docsTrustRemove('s1');
  await tick();
  sb.docsTrustAccept('s2');
  await tick();
  sb.docsTrustDismiss('s3');
  await tick();
  h.reply(R({ '/api/docs/trust/export': { yaml_snippet: 'y1' } }));
  sb.docsTrustExport();
  await tick();

  h.reply(R({ '/api/templates': [{ name: 't1', backend: 'b1' }] }));
  sb.loadTemplatesPanel();
  await tick();
  h.reply(R({ '/api/templates': [] }));
  sb.loadTemplatesPanel();
  await tick();
  h.reply(FAIL);
  sb.loadTemplatesPanel();
  await tick();

  h.reply(R({ '/api/pipelines': [{ id: 'pl1', name: 'n1', state: 'running', tasks: [{ state: 'completed' }, { state: 'pending' }] }] }));
  sb.loadPipelinesPanel();
  await tick();
  h.reply(R({ '/api/pipelines': [{ id: 'pl2', state: 'done' }, { id: 'pl3', state: 'done' }] }));
  sb.loadPipelinesPanel();
  await tick();
  h.reply(R({ '/api/pipelines': [] }));
  sb.loadPipelinesPanel();
  await tick();
  h.reply(FAIL);
  sb.loadPipelinesPanel();
  await tick();

  h.reply(R({ '/api/plugins': { native: [{ name: 'nat1', enabled: true, last_error: 'e1' }], plugins: [{ name: 'sub1', enabled: false }, { name: 'sub2', enabled: true }] } }));
  sb.loadPluginsPanel();
  await tick();
  h.reply(R({ '/api/plugins': { native: [], plugins: [] } }));
  sb.loadPluginsPanel();
  await tick();
  h.reply(FAIL);
  sb.loadPluginsPanel();
  await tick();
  sb.renderPluginsView();
  return { h, seen: h.text(), items: h.seen };
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the plugin, queue, federation and trust panels use is in the five bundles with the old English and the same placeholders', () => {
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
test('the toasts, dialogs and text of the plugin, queue, federation and trust panels come from the bundle and show no English', async () => {
  const { seen } = await drive(pseudo());
  for (const [key] of NEW_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' is drawn through t()');
  }
  for (const key of REUSED_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' (reused) is drawn through t()');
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
test('with the German bundle the panels are German and the arguments keep their order', async () => {
  const { h, seen } = await drive(bundle('de'));
  const messages = h.toasts.map(x => x.msg).concat(h.alerts, h.confirms);
    const count = (list, text) => list.filter(x => x === text).length;
  for (const want of ['✓ bestätigt: i1', '✓ abgelehnt: i2', 'Föderations-Peer-Test: p1 → OK — 5ms (v1)',
    'Föderations-Peer-Test: p2 → OK — 6ms (unbekannte Version)', 'Föderations-Peer-Test: p3 → FEHLER: boom',
    'Föderations-Peer-Test: p4 → FEHLER: kein Fehler', 'Testfehler: Error: a1', 'Föderations-Peer „p1“ löschen?',
    'Föderations-Peer „p2“ löschen?', 'Schreibgeschützt (Peer-Token)', 'Löschfehler: Error: a1',
    'Alle verwaisten tmux-Sitzungen beenden?', 'Verwaiste Sitzungen beendet', 'Verwaiste Sitzungen konnten nicht beendet werden',
    'Warteschlangeneintrag q1 löschen?', 'Warteschlangeneintrag q2 konnte nicht gelöscht werden', 'Rolle ist erforderlich.',
    'Warteschlangeneintrag konnte nicht eingereiht werden.', '7 Quelle(n) vertraut', '8 Quelle(n) verworfen',
    '2 Quelle(n) vertraut', '2 Quelle(n) verworfen', 'Vertrauen entzogen: s1', 'Vertraut: s2', 'Verworfen: s3']) {
    assert.ok(messages.includes(want), want + ' in ' + JSON.stringify(messages));
  }
  assert.equal(count(messages, 'Wählen Sie zuerst mindestens eine Quelle aus'), 2, 'both bulk buttons refuse an empty selection');
  assert.ok(messages.some(x => x.startsWith('Ungültiges Payload-JSON: ')), 'invalid payload');
  assert.ok(h.modals.some(x => x.startsWith('Vertrauensliste — YAML für config.yaml\n')), 'export title');
  assert.ok(h.modals.some(x => x.includes('docs_search.trust Ihrer config.yaml')), 'export hint');
  for (const want of ['Name ist erforderlich', 'URL ist erforderlich', 'Schreibgeschützt (Peer-Token)', 'Keine Föderations-Peers registriert.',
    '>Fehler: Error: a1<', 'Keine Backends konfiguriert.', 'Tooling-Status konnte nicht geladen werden.',
    'Metadaten des Dateidienstes konnten nicht geladen werden.', 'Keine Audit-Einträge im Zeitraum.',
    'Audit-Log konnte nicht geladen werden.', '(noch keine Diskussionsbereiche)', 'Diskussionsbereiche konnten nicht geladen werden.',
    'Keine Warteschlangeneinträge gefunden.', 'Warteschlangeneinträge konnten nicht geladen werden.', 'Suche läuft…', 'Keine Treffer.',
    'Vorlagen konnten nicht geladen werden.', 'Pipelines konnten nicht geladen werden.',
    'keine Subprozess-Plugins installiert', '— 2 Datei(en), 3 Bytes', '— 4 Datei(en), 5 Bytes', 'Stammverzeichnis: <code>/r1</code>',
    '1/2 Aufgaben', '>1 Pipeline<', '>2 Pipelines<', '>vorhanden: x1<', '>vorhanden: keine<', '>⚠ nicht ignoriert<', 'placeholder="Akteur-Filter"',
    'placeholder="Aktions-Filter"', '>Laden<', '>Beansprucht von<', '>Rolle<', '>Zustand<', '>Erstellt<', '+ Vorlage hinzufügen',
    '>Hinzufügen<', 'placeholder="Name (erforderlich)"', 'Keine Vorlagen — oben eine hinzufügen oder per YAML <code>session.templates</code>.',
    '>nativ<', '⚠ letzter Fehler', '>Deaktivieren<', '>Aktivieren<', '>Plugins neu laden<', '>Nativ<', '>Subprozess<',
    'title="aktiviert"', 'title="deaktiviert"', '>keine<', '>cap-a, cap-b<', '>Aufräumen<']) {
    assert.ok(seen.includes(want), want + ' in the German run');
  }
  assert.ok(h.seen.includes('fehlgeschlagen'), 'the trusted list failure text is German');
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
test('a quote in a translated placeholder stays inside the attribute of the template and audit inputs', async () => {
  const b = pseudo();
  b.new_prd_name_label = 'p"q';
  b.load_audit_panel_actor_filter = 'c"d';
  b.federation_cap_group_label = 'e"f';
  b.load_tooling_panel_not_ignored = 'g<h';
  b.load_tooling_panel_present = 'i<j %1$s';
  const { seen } = await drive(b);
  assert.ok(seen.includes('placeholder="p&quot;q"'), 'template name placeholder is escaped');
  assert.ok(seen.includes('placeholder="c&quot;d"'), 'audit actor placeholder is escaped');
  assert.ok(seen.includes('title="e&quot;f"'), 'capability group title is escaped');
  assert.ok(seen.includes('>g&lt;h<'), 'tooling ignored state is escaped');
  assert.ok(seen.includes('>i&lt;j x1<'), 'tooling present line is escaped');
});
