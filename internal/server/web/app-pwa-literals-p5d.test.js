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
  ["guardrail_profile_delete_delete_profile_failed", "Delete profile failed: %1$s"],
  ["guardrail_profile_open_create_create_profile_failed", "Create profile failed: %1$s"],
  ["load_automata_settings_panel_autonomous_disabled", "autonomous disabled"],
  ["load_automata_settings_panel_context_file", "Context file"],
  ["load_automata_settings_panel_invalid_json", "Invalid JSON: %1$s"],
  ["load_automata_settings_panel_max_findings_unlimited", "Max findings (0=unlimited)"],
  ["load_automata_settings_panel_not_available", "not available"],
  ["load_automata_settings_panel_poll_interval", "Poll interval (s)"],
  ["load_automata_settings_panel_rules_file", "Rules file"],
  ["load_automata_settings_panel_upstream_repos_json", "Upstream repos (JSON)"],
  ["load_automata_type_registry_panel_custom", "Custom"],
  ["load_guardrail_library_panel_failed_to_load", "Failed to load guardrail library"]
];

const FALLBACKS = [
  ["scan_config_enabled", "Scan enabled"],
  ["scan_config_sast", "SAST scanner"],
  ["scan_config_secrets", "Secrets scanner"],
  ["scan_config_deps", "Dependency scanner"],
  ["scan_config_fail_on", "Fail on severity"],
  ["scan_config_grader", "LLM rules grader"],
  ["scan_config_fix_loop", "Auto-fix loop"],
  ["scan_config_fix_retries", "Fix loop max retries"],
  ["settings_max_concurrent_tasks_hint", "Daemon-wide default. An Automaton's own setting overrides it."],
  ["settings_max_concurrent_tasks", "Max concurrent tasks per Automaton (1 = one at a time)"],
  ["settings_gate_disagreement_hint", "warn records both results and lets the task finish; block fails the task on a real regression from a valid baseline. An invalid gate never blocks."],
  ["settings_gate_disagreement", "When the gate disagrees with a passing verifier"],
  ["settings_gate_disagreement_warn", "warn"],
  ["settings_gate_disagreement_block", "block"],
  ["settings_failure_escalation_enabled", "Failure escalation enabled"],
  ["settings_failure_escalation_max_failures", "Failed attempts before the task is held for review (minimum 1, default 3)"],
  ["settings_failure_escalation_steps", "Escalation steps (backend:model@attempts, comma separated)"],
  ["settings_failure_escalation_steps_hint", "Each step covers its attempts, and the last step covers the rest."],
  ["settings_resume_max_age_hint", "Applies when the daemon restarts: an Automaton left running is resumed only if its newest activity is within this many seconds. 0 = never auto-resume, -1 = no age limit. Automata that do not auto-resume are parked as blocked with a reason and raise an alert."],
  ["settings_resume_max_age", "Resume stale Automata at startup only if active within (sec; 0 = never, -1 = always)"],
  ["max_engines_per_node", "Max engines per node (1 = one at a time)"],
  ["capacity_rate_requests_label", "Rate ceiling per LLM: requests per window (0 = none)"],
  ["capacity_rate_tokens_label", "Rate ceiling per LLM: tokens per window (0 = none)"],
  ["capacity_rate_window_seconds_label", "Rate ceiling window (sec, 0 = 3600)"],
  ["autonomous_rules_file_hint", "This project's prescriptive rules file (its AGENT.md equivalent). Default: AGENT.md"],
  ["autonomous_context_file_hint", "This project's descriptive state-of-the-project doc. Optional — leave blank if you don't have one."],
  ["autonomous_upstream_repos_hint", "Named upstream repos a project-rule can file an issue into. JSON array: [{\"name\":\"app\",\"owner_repo\":\"org/repo\"}]"],
  ["automata_pairing_warnings_title", "Model pairing warnings"],
  ["automata_type_registry_builtin", "built-in"],
  ["automata_type_registry_builtin", "Built-in"],
  ["automata_type_registry_section_desc", "Register custom automaton types with labels and color badges."],
  ["automata_type_registry_empty", "No custom types registered."],
  ["automata_type_registry_register", "Register type"],
  ["automata_type_registry_register", "Register"],
  ["automata_type_registry_id", "ID (e.g. devops)"],
  ["automata_type_registry_label", "Label"],
  ["automata_type_registry_description", "Description (optional)"],
  ["automata_type_registry_color", "Color"],
  ["guardrail_library_empty", "No guardrails registered"],
  ["guardrail_profile_name", "Profile name"],
  ["guardrail_profile_guardrails", "Guardrails (comma-separated)"],
  ["notify_events_profile_prompt", "Notification events (comma-separated kinds, blank to inherit)"],
  ["guardrail_profile_delete_confirm", "Delete this guardrail profile?"],
  ["retry_profile_name", "Profile name"],
  ["retry_profile_budgets", "Budgets, e.g. infra=4,content=1,scope=0,policy=1"],
  ["retry_profile_ceiling", "Ceiling total (0 = inherit global)"],
  ["retry_profile_delete_confirm", "Delete this retry profile?"]
];

const REUSED_KEYS = Array.from(new Set(FALLBACKS.map(x => x[0])));

const SAME_AS_ENGLISH = {};

const MIN_DRAWN = {
  "load_automata_settings_panel_autonomous_disabled": 2,
  "load_automata_settings_panel_not_available": 2,
  "guardrail_profile_open_create_create_profile_failed": 2,
  "guardrail_profile_delete_delete_profile_failed": 2,
  "load_guardrail_library_panel_failed_to_load": 1
};

const shown = (text, old) => (old.length <= 18
  ? text.includes('>' + old + '<') || ['placeholder', 'title', 'aria-label'].some(a => text.includes(a + '="' + old + '"')) || text.includes('\n' + old + '\n') || text === old
  : loose(old).test(unescapeHtml(text)));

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
    appendChild() {}, removeChild() {}, insertAdjacentHTML(pos, h) { seen.push(String(h)); }, remove() {}, prepend() {}, addEventListener() {}, setAttribute() {},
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
  const prompts = [];
  const errors = [];
  let answers = [];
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
  sb.prompt = (msg) => { prompts.push(msg); return answers.length ? answers.shift() : ''; };
  sb.showError = (msg) => { errors.push(String(msg)); };
  sb.navigate = () => {};
  sb.URLSearchParams = URLSearchParams;
  sb.apiFetch = (url, opts) => reply(url, opts || {});
  sb.fetch = (url, opts) => net(url, opts || {});
  return {
    sb, ids, toasts, confirms, alerts, modals, seen, prompts, errors,
    answer: (list) => { answers = list.slice(); },
    reply: (f) => { reply = f; },
    net: (f) => { net = f; },
    text: () => [].concat(seen, toasts.map(x => x.msg), confirms, alerts, modals, prompts, errors).join('\n'),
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
  const run = async (fn) => { fn(); await tick(); };

  h.reply(R({
    '/api/autonomous/scan/config': { enabled: true, sast_enabled: true, secrets_enabled: false, deps_enabled: true, fail_on_severity: 'error', max_findings: 5, rules_grader_enabled: true, fix_loop_enabled: false, fix_loop_max_retries: 2 },
    '/api/autonomous/config': { poll_interval_seconds: 30, max_concurrent_tasks: 2, gate_disagreement: 'block', failure_escalation: { enabled: true, max_failures: 3, steps: [] }, resume_max_age_seconds: 60, rules_file: 'r1', context_file: 'c1', upstream_repos: [] },
    '/api/autonomous/status': { warnings: ['w1'] },
  }));
  await run(() => sb.loadAutomataSettingsPanel());
  h.reply(R({ '/api/autonomous/scan/config': null, '/api/autonomous/config': null }));
  await run(() => sb.loadAutomataSettingsPanel());
  h.reply(R({ '/api/autonomous/scan/config': FAIL, '/api/autonomous/config': FAIL }));
  await run(() => sb.loadAutomataSettingsPanel());

  h.reply(R({ '/api/autonomous/types': { types: [{ id: 'software', label: 'Software', color: '#111111' }, { id: 'ty1', label: 'Type one', description: 'd1' }] } }));
  await run(() => sb.loadAutomataTypeRegistryPanel());
  h.reply(R({ '/api/autonomous/types': { types: [] } }));
  await run(() => sb.loadAutomataTypeRegistryPanel());
  h.reply(FAIL);
  await run(() => sb.loadAutomataTypeRegistryPanel());

  h.reply(R({ '/api/llm-roles': { roles: [{ role: 'r1', entry: 'e1' }], warnings: [] } }));
  await run(() => sb.loadWorkloadRolesPanel());
  h.reply(FAIL);
  await run(() => sb.loadWorkloadRolesPanel());

  const lib = sb.document.getElementById('libPanel');
  h.reply(R({ '/api/autonomous/guardrails': [{ name: 'g1', type: 'scan', description: 'd1' }] }));
  await run(() => sb.loadGuardrailLibraryPanel(lib));
  h.reply(R({ '/api/autonomous/guardrails': [] }));
  await run(() => sb.loadGuardrailLibraryPanel(lib));
  h.reply(FAIL);
  await run(() => sb.loadGuardrailLibraryPanel(lib));

  h.reply(R({ '/api/autonomous/guardrail_profiles': [], '/api/autonomous/retry_profiles': [] }));
  h.answer(['n1', 'g1,g2', 'e1']);
  await run(() => sb.guardrailProfileOpenCreate());
  h.answer(['n2', 'g3', 'e2']);
  h.reply(FAIL);
  await run(() => sb.guardrailProfileOpenCreate());
  h.answer([null]);
  sb.guardrailProfileOpenCreate();
  h.answer(['n3', 'infra=4', '2']);
  h.reply(R({ '/api/autonomous/retry_profiles': [] }));
  await run(() => sb.retryProfileOpenCreate());
  h.answer(['n4', 'infra=4', '2']);
  h.reply(FAIL);
  await run(() => sb.retryProfileOpenCreate());

  h.reply(R({ '/api/autonomous/guardrail_profiles': [] }));
  await run(() => sb.guardrailProfileDelete('g1'));
  h.reply(FAIL);
  await run(() => sb.guardrailProfileDelete('g2'));
  h.reply(R({ '/api/autonomous/retry_profiles': [] }));
  await run(() => sb.retryProfileDelete('r1'));
  h.reply(FAIL);
  await run(() => sb.retryProfileDelete('r2'));

  const upstream = h.seen.map(x => x.match(/onchange="(try\{saveGeneralField\('autonomous\.upstream_repos'[^"]*)"/)).find(Boolean);
  if (upstream) vm.runInContext('(function(){' + upstream[1] + '}).call({ value: "{x" })', sb);
  return { h, seen: h.text(), items: h.seen };
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the Automata settings, guardrail and retry profile panels use is in the five bundles with the old English and the same placeholders', () => {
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
test('the texts, prompts, toasts and dialogs of the Automata settings, guardrail and retry profile panels come from the bundle and show no English', async () => {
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
  const { h } = await drive(pseudo());
  for (const key of ['guardrail_profile_name', 'guardrail_profile_guardrails', 'notify_events_profile_prompt', 'retry_profile_name', 'retry_profile_budgets', 'retry_profile_ceiling']) {
    assert.ok(h.prompts.some(x => x.startsWith('⟦' + key + '⟧')), key + ' is the text of a prompt');
  }
  for (const key of ['guardrail_profile_delete_confirm', 'retry_profile_delete_confirm']) {
    assert.ok(h.confirms.some(x => x.startsWith('⟦' + key + '⟧')), key + ' is the text of a confirm');
  }
  const bare = await drive(blank());
  for (const [key, old] of FALLBACKS) assert.ok(!shown(bare.seen, old), 'an English fallback of ' + key + ' is left: ' + old);
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    assert.ok(!shown(bare.seen, plain), 'old English still drawn: ' + plain);
    assert.ok(!bare.items.includes(plain), 'old English written as text: ' + plain);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the new texts are German and the arguments keep their order', async () => {
  const { h, seen } = await drive(bundle('de'));
  const messages = h.toasts.map(x => x.msg).concat(h.errors);
  for (const want of ['Profil konnte nicht erstellt werden: a1', 'Profil konnte nicht gelöscht werden: Error: a1',
    'Profil konnte nicht erstellt werden: Error: a1']) {
    assert.ok(messages.includes(want), want + ' in ' + JSON.stringify(messages));
  }
  let parseError = '';
  try { JSON.parse('{x'); } catch (e) { parseError = e.message; }
  assert.ok(messages.includes('Ungültiges JSON: ' + parseError), 'invalid JSON toast: ' + JSON.stringify(messages));
  for (const want of ['>Autonomie deaktiviert<', '>nicht verfügbar<', 'Max. Befunde (0 = unbegrenzt)', 'Abfrageintervall (s)',
    '>Regeldatei<', '>Kontextdatei<', '>Upstream-Repos (JSON)<', '>Benutzerdefiniert<',
    'Guardrail-Bibliothek konnte nicht geladen werden']) {
    assert.ok(seen.includes(want), want + ' in the German run');
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('an empty bundle value never brings back the old English fallback of a reused key', async () => {
  for (const [key, old] of FALLBACKS) {
    const b = pseudo();
    b[key] = '';
    const { seen } = await drive(b);
    assert.ok(!shown(seen, old.trim()), key + ' shows its old English fallback: ' + old);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a quote in a translated title or placeholder stays inside its attribute', async () => {
  const b = pseudo();
  b.automata_type_registry_id = 'p"q';
  b.settings_max_concurrent_tasks_hint = 'e"f';
  b.load_automata_settings_panel_rules_file = 'g<h';
  const { seen } = await drive(b);
  assert.ok(seen.includes('placeholder="p&quot;q"'), 'type id placeholder is escaped');
  assert.ok(seen.includes('title="e&quot;f"'), 'max tasks title is escaped');
  assert.ok(seen.includes('>g&lt;h<'), 'rules file label is escaped');
});
