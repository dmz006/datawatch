'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { buildSandbox, loadScript, flushAsync, vm } = require('./testutil_browser_stub');

function readBundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}
const EN = readBundle('en');
const DE = readBundle('de');

function pseudoBundle() {
  const b = {};
  for (const [k, v] of Object.entries(EN)) {
    const ph = (String(v).match(/%\d+\$[sd]/g) || []).join(' ');
    b[k] = '⟦' + k + '⟧' + (ph ? ' ' + ph : '');
  }
  return b;
}
const PSEUDO = pseudoBundle();
const BUNDLES = { en: EN, de: DE, pseudo: PSEUDO };

function argsFor(row, lang) {
  return typeof row.args === 'function' ? row.args(lang) : (row.args || []);
}

function fill(v, args) {
  return String(v).replace(/%(\d+)\$[sd]/g, (_, n) => (args && args[Number(n) - 1] !== undefined ? String(args[Number(n) - 1]) : ''));
}

function escText(str) {
  return String(str).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function jsonResp(status, body) {
  const text = typeof body === 'string' ? body : JSON.stringify(body === undefined ? {} : body);
  return Promise.resolve({
    ok: status >= 200 && status < 300, status, statusText: 'x',
    json: () => Promise.resolve(typeof body === 'string' ? {} : (body === undefined ? {} : body)),
    text: () => Promise.resolve(text),
  });
}

function routeFetch(routes, calls) {
  return (url, opts) => {
    const u = String(url);
    const o = opts || {};
    if (calls) calls.push((o.method || 'GET') + ' ' + u);
    for (const [prefix, fn] of Object.entries(routes)) {
      if (u.indexOf(prefix) >= 0) return fn(u, o);
    }
    return jsonResp(200, {});
  };
}

function capEl(out, extra) {
  const el = {
    style: {}, dataset: {}, children: [], childNodes: [], _value: '',
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    appendChild() {}, removeChild() {}, remove() {}, addEventListener() {}, removeEventListener() {},
    setAttribute(n, v) { out.push(String(v)); }, getAttribute() { return null; }, removeAttribute() {},
    querySelector() { return null; }, querySelectorAll() { return []; },
    insertAdjacentHTML(_p, h) { out.push(String(h)); }, insertAdjacentElement() {},
    focus() {}, blur() {}, click() {}, select() {}, scrollIntoView() {},
    getBoundingClientRect() { return { width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 }; },
  };
  for (const prop of ['innerHTML', 'textContent', 'title', 'placeholder', 'innerText']) {
    Object.defineProperty(el, prop, { get() { return ''; }, set(v) { out.push(String(v)); }, configurable: true });
  }
  Object.defineProperty(el, 'value', { get() { return el._value; }, set(v) { el._value = v; }, configurable: true });
  return Object.assign(el, extra || {});
}

function loadApp(bundle, fetchImpl) {
  const sb = buildSandbox();
  sb.fetch = fetchImpl || routeFetch({});
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundle;
  sb.console = { error() {}, warn() {}, log() {}, info() {}, debug() {} };
  return sb;
}

function wire(sb, out, opts) {
  const o = opts || {};
  sb.pushToAlertDock = (m) => { out.push(String(m)); };
  sb.confirm = (m) => { out.push(String(m)); return !!o.confirmYes; };
  sb.prompt = (m) => { out.push(String(m)); return ''; };
  sb.showError = (a, b) => { out.push(String(a) + (b === undefined ? '' : ' ' + String(b))); };
  sb.showConfirmModal = (m) => { out.push(String(m)); };
  const cache = {};
  sb.document.getElementById = (id) => (o.missing || []).includes(id) ? null : (cache[id] || (cache[id] = capEl(out)));
  sb.document.createElement = () => capEl(out);
  sb.document.body.appendChild = () => {};
  sb.document.body.insertAdjacentHTML = (_p, h) => { out.push(String(h)); };
  return cache;
}

function countWhole(entry, piece) {
  const text = String(entry);
  const found = new Set();
  for (const cand of new Set([piece, escText(piece)])) {
    if (!cand) continue;
    let from = 0;
    for (;;) {
      const i = text.indexOf(cand, from);
      if (i < 0) break;
      const before = text.slice(0, i).replace(/\s+$/, '');
      const after = text.slice(i + cand.length).replace(/^\s+/, '');
      const okBefore = before === '' || '>"\'(=:;'.includes(before[before.length - 1]);
      const okAfter = after === '' || '<"\'):,'.includes(after[0]);
      if (okBefore && okAfter) found.add(i);
      from = i + 1;
    }
  }
  return found.size;
}
function drawnCount(out, piece) {
  return out.reduce((n, e) => n + countWhole(e, piece), 0);
}
function drawn(out, piece) {
  return drawnCount(out, piece) > 0;
}
function short(out) {
  const s = JSON.stringify(out);
  return s.length > 600 ? s.slice(0, 600) + '…' : s;
}

const SAME_IN_DE = {
  prd_permission_mode_updated: 'the German bundle holds the English sentence (listed under Found, not changed)',
  session_summarizer_no_llms: 'the German bundle holds the English sentence (listed under Found, not changed)',
  websearch_provider_delete_confirm: 'the German bundle holds the English sentence (listed under Found, not changed)',
  delete_failed: 'the German bundle holds the English sentence (listed under Found, not changed)',
  notify_events_none: 'the German bundle holds the English word (listed under Found, not changed)',
  prd_new_backend_label: 'Backend is a technical word, spelled the same in German',
  prd_settings_priority_label: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_priority_hint: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_write_dirs_label: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_read_dirs_label: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_dirs_hint: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_continue_on_story_failure_label: 'the German bundle holds the English sentence (listed under Found, not changed)',
  prd_settings_git_section_label: 'Git is a product name',
  prd_settings_git_branch_label: 'Branch is a Git term, spelled the same in German',
  prd_settings_git_pr_label: 'PR is an abbreviation',
  notify_events_label: 'the German bundle holds the English sentence (listed under Found, not changed)',
  notify_events_help: 'the German bundle holds the English sentence (listed under Found, not changed)',
  notify_events_inherit: 'the German bundle holds the English word (listed under Found, not changed)',
  notify_events_effective: 'the German bundle holds the English sentence (listed under Found, not changed)',
  notify_events_saved: 'the German bundle holds the English sentence (listed under Found, not changed)',
  notify_events_save_failed: 'the German bundle holds the English sentence (listed under Found, not changed)',
  load_llmtab_config_url: 'only the placeholder and the acronym URL',
  websearch_providers_empty: 'the German bundle holds the English sentence (listed under Found, not changed)',
  websearch_provider_apikey_set: 'the German bundle holds the English sentence (listed under Found, not changed)',
  on_label: 'the German bundle holds the English word (listed under Found, not changed)',
  off_label: 'the German bundle holds the English word (listed under Found, not changed)',
  websearch_provider_test_btn: 'Test is spelled the same in German',
  disable_btn: 'the German bundle holds the English word (listed under Found, not changed)',
  enable_btn: 'the German bundle holds the English word (listed under Found, not changed)',
  edit_btn: 'the German bundle holds the English word (listed under Found, not changed)',
  delete_btn: 'the German bundle holds the English word (listed under Found, not changed)',
  websearch_providers_load_failed: 'the German bundle holds the English sentence (listed under Found, not changed)',
  websearch_provider_edit_title: 'the German bundle holds the English sentence (listed under Found, not changed)',
  websearch_provider_add_btn: 'the German bundle holds the English sentence (listed under Found, not changed)',
  websearch_provider_name_required: 'the German bundle holds the English sentence (listed under Found, not changed)',
  save_failed: 'the German bundle holds the English sentence (listed under Found, not changed)',
  testing_label: 'the German bundle holds the English word (listed under Found, not changed)',
  websearch_provider_test_failed: 'the German bundle holds the English sentence (listed under Found, not changed)',
};


const OLD = {
  "prd_permission_mode_title": "Automaton permission mode",
  "btn_close": "Close",
  "prd_permission_mode_hint": "claude-code --permission-mode default for tasks spawned under this automaton. Inherited by each task unless overridden there.",
  "btn_cancel": "Cancel",
  "btn_save": "Save",
  "prd_permission_mode_updated": "Permission mode updated",
  "common_save_failed_detail": "Save failed: %1$s",
  "notify_events_none": "none",
  "prd_settings_modal_title": "Automaton settings",
  "prd_settings_type_label": "Type",
  "prd_new_backend_label": "Backend",
  "prd_new_effort_label": "Effort",
  "prd_new_model_label": "Model (optional)",
  "open_prdsettings_modal_planning_backend_decompose": "Planning backend (decompose)",
  "open_prdsettings_modal_any_configured_llm_opencode_claude": "Any configured LLM — opencode/claude-code get full codebase tool access; ollama/openwebui run headless. Empty = use global autonomous.planning_backend.",
  "prd_settings_skills_label": "Skills (comma-separated)",
  "prd_settings_concurrency_label": "Max concurrent tasks (0 = global default)",
  "open_prdsettings_modal_0_or_1_sequential_2": "0 or 1 = sequential · 2+ = fan out independent tasks in parallel",
  "prd_settings_priority_label": "Capacity queue priority (higher runs first)",
  "prd_settings_priority_hint": "Used when tasks wait for free capacity.",
  "prd_settings_write_dirs_label": "Writable directories (comma-separated, absolute; empty = project dir)",
  "prd_settings_read_dirs_label": "Read-only directories (comma-separated, absolute)",
  "prd_settings_dirs_hint": "Workers may not read or write outside these directories.",
  "prd_settings_guided_label": "Guided mode — pause for operator after each story for review",
  "prd_settings_continue_on_story_failure_label": "Continue past a failed story instead of halting (default: halt for re-edit/rerun)",
  "prd_settings_git_section_label": "Git",
  "prd_settings_git_auto_pr_label": "Auto-PR — push the branch and open a PR automatically on completion",
  "prd_settings_git_auto_pr_hint": "Review before enabling on an automaton whose task specs you don’t fully trust — this calls out to GitHub on your own gh credentials with no per-call confirmation.",
  "prd_settings_git_base_branch_label": "Base branch override (empty = repo’s own default branch)",
  "prd_settings_git_push_label": "Push on completion",
  "prd_settings_git_push_inherit": "Inherit daemon setting",
  "prd_settings_git_push_hint": "Overrides the daemon’s push-on-completion policy for this one Automaton only; leave on inherit to follow the daemon setting.",
  "prd_settings_git_branch_label": "Branch",
  "prd_settings_git_pr_label": "PR",
  "prd_push_ref_label": "Pushed",
  "prd_push_settings_label": "Push state",
  "prd_push_pushed": "Pushed",
  "prd_push_not_pushed": "Not pushed",
  "notify_events_label": "Notification events",
  "notify_events_help": "Choose which lifecycle events notify. Inherit uses the guardrail profile, then the global default.",
  "notify_events_opt_in_help": "Opt-in events are off by default and only notify when listed here.",
  "notify_events_inherit": "Inherit",
  "notify_events_effective": "Effective notification events",
  "notify_events_saved": "Notification events saved",
  "prd_settings_saved": "Settings saved",
  "notify_events_save_failed": "Could not save notification events",
  "prd_settings_save_failed": "Save failed",
  "skills_none_available": "No skills available — sync via Settings → Automate → Skill Registries.",
  "skills_load_failed": "Could not load skills.",
  "common_save_failed": "Save failed",
  "open_llmsetup_failed_to_load_config": "Failed to load config: %1$s",
  "state_log_unavailable": "Log unavailable",
  "action_test": "Test",
  "load_llmtab_config_url": "%1$s (URL)",
  "websearch_providers_empty": "No search providers configured.",
  "load_web_search_providers_list_priority": "(%1$s, priority %2$s)",
  "websearch_provider_apikey_set": "API key set",
  "on_label": "on",
  "off_label": "off",
  "websearch_provider_test_btn": "Test",
  "disable_btn": "Disable",
  "enable_btn": "Enable",
  "edit_btn": "Edit",
  "delete_btn": "Delete",
  "websearch_providers_load_failed": "Failed to load providers.",
  "websearch_provider_edit_title": "Edit provider",
  "websearch_provider_add_btn": "Add Provider",
  "websearch_provider_name_required": "Name is required.",
  "save_failed": "Save failed.",
  "websearch_provider_delete_confirm": "Delete search provider",
  "delete_failed": "Delete failed.",
  "testing_label": "Testing…",
  "websearch_provider_test_failed": "Test failed",
  "opencode_providers": "Providers",
  "opencode_provider_key_set": "Configured",
  "opencode_provider_key_not_set": "Not set",
  "opencode_provider_save": "Save key",
  "save_interface_field_localhost_must_remain_enabled_when": "Localhost must remain enabled when binding to specific interfaces",
  "save_interface_field_select_at_least_one_interface": "Select at least one interface",
  "save_interface_field_warning_your_connection_is_not": "Warning: your connection (%1$s) is not selected. You may lose access after restart.",
  "save_interface_field_saved_restart_required": "Saved: %1$s. Restart required.",
  "settings_decompose_lint_rules_invalid": "Rules must be valid JSON (a rules array, or {rules, disabled_rules})",
  "settings_decompose_lint_saved": "Decompose lint config saved",
  "settings_decompose_lint_error": "Save failed:",
  "placement_btn_approve": "Approve",
  "placement_btn_deny": "Deny",
  "settings_compute_placement_no_pending": "No placement asks pending.",
  "settings_compute_placement_load_failed": "Could not load placement asks.",
  "settings_compute_placement_decided": "Decision recorded",
  "settings_compute_placement_decision_failed": "Deciding the placement ask failed",
  "comms_config_tls_install_install_instructions": "Install instructions",
  "load_comms_config_action_not_wired": "Action %1$s not wired",
  "action_run": "Run",
  "settings_plan_tier_save": "Save",
  "settings_plan_tier_hint": "Per-tier inflight caps; 0 or blank tier = unlimited. An explicit per-LLM max_inflight > 0 wins.",
  "load_comms_config_0_0_0_0_all": "0.0.0.0 (all interfaces)",
  "load_comms_config_connected_auto_protected": "(connected — auto-protected)",
  "load_comms_config_tls_cert_path": "TLS cert path",
  "load_comms_config_tls_key_path": "TLS key path",
  "load_comms_config_domains_comma_separated": "Domains (comma-separated)",
  "load_comms_config_endpoint": "Endpoint",
  "load_comms_config_staging_testing_untrusted_certs": "Staging (testing, untrusted certs)",
  "load_comms_config_production_trusted_certs": "Production (trusted certs)",
  "load_comms_config_http_01_no_dns_management": "HTTP-01 (no DNS management, no wildcard)",
  "load_comms_config_dns_01_wildcard_support_needs": "DNS-01 (wildcard support, needs a provider token)",
  "load_comms_config_dns_provider": "DNS provider",
  "load_comms_config_provider_token_secret_ref": "Provider token secret ref",
  "load_comms_config_zone_id_reference_only": "Zone ID (reference only)",
  "load_comms_config_zone_scoped_token_only_cloudflare": "Zone-scoped token only (Cloudflare \"Zone > DNS > Edit\" on one zone) — never the account-global key. Stored via the secrets manager, referenced here as %1$s, never shown once saved.",
  "load_comms_config_loading_cert_status": "Loading cert status…",
  "automata_wizard_use_template": "Browse",
  "load_general_config_connected": "(connected)",
  "load_general_config_role": "role",
  "memory_ceiling_source_task_kind": "task kind",
  "load_general_config_session_kind": "session kind",
  "new_prd_inherit": "(inherit)",
  "load_general_config_not_configured": "%1$s (not configured)",
  "session_summarizer_no_llms": "No Ollama/OpenAI LLMs configured",
  "disabled": "disabled",
  "new_prd_backend_default": "(backend default)",
  "load_general_config_type_a_model_name_or": "Type a model name or pick from suggestions",
  "load_general_config_testing_llm": "⏳ Testing LLM…",
  "load_general_config_llm_responding_ms": "✓ LLM responding (%1$s ms)",
  "load_general_config_llm_not_responding": "LLM not responding",
  "load_general_config_request_failed": "request failed",
  "load_general_config_show_inline_doc_links": "Show inline doc links",
  "settings.self_config_recent": "Recent self-config audit records",
  "settings.self_config_recent_loading": "Loading…",
  "whisper_test_toggle_empty_transcript_backend_returned_no": "(empty transcript — backend returned no text)",
};

const GROUPS = [];
function group(fn, spec) { GROUPS.push(Object.assign({ fn }, spec)); }

function submitterOf(cache, out, id) {
  const holder = { fn: null };
  cache[id] = capEl(out, { addEventListener(ev, fn) { if (ev === 'submit') holder.fn = fn; } });
  return holder;
}
const NOEV = { preventDefault() {} };

group('openPRDSetPermissionModeModal', {
  rows: [
    { line: '26876-26877', key: 'prd_permission_mode_title' },
    { line: '26876-26877', key: 'btn_close' },
    { line: '26880', key: 'prd_permission_mode_hint' },
    { line: '26883-26884', key: 'btn_cancel' },
    { line: '26883-26884', key: 'btn_save' },
    { line: '26892-26893', key: 'prd_permission_mode_updated' },
    { line: '26892-26893', key: 'common_save_failed_detail', args: ['Error: a1'] },
  ],
  scenarios: [
    {
      routes: { '/api/autonomous/prds/p1/set_permission_mode': () => jsonResp(200, {}) },
      async run({ sb, out, cache }) {
        const form = submitterOf(cache, out, 'prdModalForm');
        sb.openPRDSetPermissionModeModal('p1', 'plan');
        form.fn(NOEV);
      },
    },
    {
      routes: { '/api/autonomous/prds/p1/set_permission_mode': () => jsonResp(500, 'a1') },
      async run({ sb, out, cache }) {
        const form = submitterOf(cache, out, 'prdModalForm');
        sb.openPRDSetPermissionModeModal('p1', '');
        form.fn(NOEV);
      },
    },
  ],
});

function settingsPRD(over) {
  return Object.assign({
    id: 'p1', type: 'software', backend: '', effort: '', model: '', skills: [], guided_mode: false,
    notify_events: [], notify_events_effective: { events: [] }, git: {},
  }, over);
}
function settingsRoutes(prd, postStatus) {
  return {
    '/api/autonomous/prds/p1': (u, o) => ((o.method || 'GET') === 'GET' ? jsonResp(200, prd) : jsonResp(postStatus, postStatus === 200 ? {} : 'a1')),
  };
}
async function openSettings(sb, out, cache) {
  const form = submitterOf(cache, out, 'prdModalForm');
  sb.openPRDSettingsModal('p1');
  await flushAsync(40);
  form.fn(NOEV);
}

group('openPRDSettingsModal', {
  rows: [
    { line: '26984', key: 'notify_events_none' },
    { line: '26988-26989', key: 'prd_settings_modal_title' },
    { line: '26988-26989', key: 'btn_close' },
    { line: '26999', key: 'prd_settings_type_label' },
    { line: '27022', key: 'prd_new_backend_label' },
    { line: '27026', key: 'prd_new_effort_label' },
    { line: '27030', key: 'prd_new_model_label' },
    { line: '27035', key: 'open_prdsettings_modal_planning_backend_decompose' },
    { line: '27040', key: 'open_prdsettings_modal_any_configured_llm_opencode_claude' },
    { line: '27048', key: 'prd_settings_skills_label' },
    { line: '27056', key: 'prd_settings_concurrency_label' },
    { line: '27058', key: 'open_prdsettings_modal_0_or_1_sequential_2' },
    { line: '27074', key: 'prd_settings_priority_label' },
    { line: '27076', key: 'prd_settings_priority_hint' },
    { line: '27096', key: 'prd_settings_write_dirs_label' },
    { line: '27098', key: 'prd_settings_read_dirs_label' },
    { line: '27100', key: 'prd_settings_dirs_hint' },
    { line: '27108', key: 'prd_settings_guided_label' },
    { line: '27112', key: 'prd_settings_continue_on_story_failure_label' },
    { line: '27118', key: 'prd_settings_git_section_label' },
    { line: '27121', key: 'prd_settings_git_auto_pr_label' },
    { line: '27123-27124', key: 'prd_settings_git_auto_pr_hint' },
    { line: '27123-27124', key: 'prd_settings_git_base_branch_label' },
    { line: '27126', key: 'prd_settings_git_push_label' },
    { line: '27128', key: 'prd_settings_git_push_inherit' },
    { line: '27133-27135', key: 'prd_settings_git_push_hint' },
    { line: '27133-27135', key: 'prd_settings_git_branch_label' },
    { line: '27133-27135', key: 'prd_settings_git_pr_label' },
    { line: '27142-27143', key: 'prd_push_ref_label', wrap: (v) => v + ' a1 abcdef0', sc: 0 },
    { line: '27142-27143', key: 'prd_push_settings_label', sc: 0 },
    { line: '27142-27143', key: 'prd_push_pushed', sc: 0 },
    { line: '27147', key: 'prd_push_settings_label', sc: 1 },
    { line: '27147', key: 'prd_push_not_pushed', sc: 1 },
    { line: '27156-27158', key: 'notify_events_label' },
    { line: '27156-27158', key: 'notify_events_help' },
    { line: '27156-27158', key: 'notify_events_opt_in_help' },
    { line: '27161', key: 'notify_events_inherit' },
    { line: '27164', key: 'notify_events_effective' },
    { line: '27171-27172', key: 'btn_cancel' },
    { line: '27171-27172', key: 'btn_save' },
    { line: '27313', key: 'notify_events_saved' },
    { line: '27315', key: 'prd_settings_saved' },
    { line: '27320', key: 'notify_events_save_failed', wrap: (v) => v + ': a1' },
    { line: '27322', key: 'prd_settings_save_failed', wrap: (v) => v + ': Error: a1' },
  ],
  scenarios: [
    {
      routes: settingsRoutes(settingsPRD({
        notify_events: ['prd.completed'],
        git: { push_state: 'pushed', pushed_ref: 'a1', pushed_sha: 'abcdef0123456', branch: 'a2', pr_url: 'http://a3.example/pr/1' },
      }), 200),
      run: ({ sb, out, cache }) => openSettings(sb, out, cache),
    },
    {
      routes: settingsRoutes(settingsPRD({ type: 'software', git: { push_state: 'not_pushed', push_warning: 'a1' } }), 500),
      run: ({ sb, out, cache }) => openSettings(sb, out, cache),
    },
    {
      routes: settingsRoutes(settingsPRD({ notify_events: ['prd.completed'] }), 500),
      run: ({ sb, out, cache }) => openSettings(sb, out, cache),
    },
  ],
});

group('_renderSkillChipPicker', {
  rows: [
    { line: '27362', key: 'skills_none_available' },
    { line: '27376', key: 'skills_load_failed' },
  ],
  scenarios: [
    { routes: { '/api/skills': () => jsonResp(200, []) }, run: async ({ sb }) => { sb._renderSkillChipPicker('chipBox', 'chipHidden'); } },
    { routes: { '/api/skills': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb._renderSkillChipPicker('chipBox', 'chipHidden'); } },
  ],
});

group('toggleLLM', {
  rows: [
    { line: '27418', key: 'common_save_failed', sc: 0 },
    { line: '27420', key: 'common_save_failed', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/config': () => jsonResp(500, 'a1') }, run: async ({ sb }) => { sb.toggleLLM('llm.x.enabled', true, 'a1'); } },
    { routes: { '/api/config': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.toggleLLM('llm.x.enabled', false, 'a1'); } },
  ],
});

group('openLLMSetup', {
  rows: [{ line: '27447', key: 'open_llmsetup_failed_to_load_config', args: ['HTTP 500'] }],
  scenarios: [
    { routes: { '/api/config': () => jsonResp(500, 'a1') }, run: async ({ sb }) => { sb.openLLMSetup('ollama'); } },
  ],
});

group('setActiveLLM', {
  rows: [
    { line: '27459-27460', key: 'common_save_failed', sc: 0 },
    { line: '27459-27460', key: 'common_save_failed', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/config': () => jsonResp(500, 'a1') }, run: async ({ sb }) => { sb.setActiveLLM('a1'); } },
    { routes: { '/api/config': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.setActiveLLM('a1'); } },
  ],
});

group('loadDaemonLog', {
  rows: [
    { line: '28628', key: 'state_log_unavailable', sc: 0 },
    { line: '28640', key: 'state_log_unavailable', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/logs': () => jsonResp(200, {}) }, run: async ({ sb }) => { sb.loadDaemonLog(0); } },
    { routes: { '/api/logs': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.loadDaemonLog(0); } },
  ],
  after(seen) {
    for (const lang of LANG_RUNS) {
      assert.ok(seen[lang].calls.some((c) => c.indexOf('/api/logs?lines=50&offset=0') >= 0), 'loadDaemonLog asks for the first page of the log');
    }
  },
});

group('onCertSourceChange', {
  rows: [
    { line: '28895', key: 'common_save_failed', sc: 0 },
    { line: '28901', key: 'common_save_failed', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/config': () => jsonResp(500, 'a1') }, run: async ({ sb }) => { sb.onCertSourceChange('acme'); } },
    { routes: { '/api/config': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.onCertSourceChange('custom'); } },
  ],
});

group('loadLLMTabConfig', {
  rows: [
    { line: '28975', key: 'action_test' },
    { line: '28997', key: 'load_llmtab_config_url', args: (lang) => [BUNDLES[lang].stats_card_compute_node] },
  ],
  scenarios: [
    {
      routes: { '/api/config': () => jsonResp(200, { memory: { enabled: true, embedder: 'openai', embedder_host: 'http://a1.example' } }) },
      run: async ({ sb }) => { sb.loadLLMTabConfig(); },
    },
  ],
});

group('loadWebSearchProvidersList', {
  rows: [
    { line: '29071', key: 'websearch_providers_empty' },
    { line: '29077-29078', key: 'load_web_search_providers_list_priority', args: ['searxng', 3] },
    { line: '29077-29078', key: 'websearch_provider_apikey_set' },
    { line: '29080-29084', key: 'on_label' },
    { line: '29080-29084', key: 'off_label' },
    { line: '29080-29084', key: 'websearch_provider_test_btn' },
    { line: '29080-29084', key: 'disable_btn' },
    { line: '29080-29084', key: 'enable_btn' },
    { line: '29080-29084', key: 'edit_btn' },
    { line: '29080-29084', key: 'delete_btn' },
    { line: '29087', key: 'websearch_providers_load_failed' },
  ],
  scenarios: [
    { routes: { '/api/websearch/providers': () => jsonResp(200, { providers: [] }) }, run: async ({ sb }) => { sb.loadWebSearchProvidersList(); } },
    {
      routes: {
        '/api/websearch/providers': () => jsonResp(200, { providers: [
          { name: 'a1', type: 'searxng', priority: 3, enabled: true, url: 'http://a2.example' },
          { name: 'a2', type: 'brave', priority: 4, enabled: false },
        ] }),
      },
      run: async ({ sb }) => { sb.loadWebSearchProvidersList(); },
    },
    { routes: { '/api/websearch/providers': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.loadWebSearchProvidersList(); } },
  ],
});

group('showWebSearchProviderForm', {
  rows: [
    { line: '29115', key: 'websearch_provider_edit_title', wrap: (v) => v + ' — a1' },
    { line: '29115', key: 'websearch_provider_add_btn' },
  ],
  scenarios: [
    {
      async run({ sb, out, cache }) {
        for (const id of ['webSearchProviderFormWrap', 'webSearchProviderFormName', 'webSearchProviderFormType', 'webSearchProviderFormPriority', 'webSearchProviderFormURL', 'webSearchProviderFormEngine', 'webSearchProviderFormAPIKey', 'webSearchProviderFormNumResults']) {
          cache[id] = capEl(out);
        }
        sb.showWebSearchProviderForm(null);
        sb.showWebSearchProviderForm({ name: 'a1', type: 'searxng', priority: 1 });
      },
    },
  ],
});

group('saveWebSearchProvider', {
  rows: [
    { line: '29152', key: 'websearch_provider_name_required' },
    { line: '29172', key: 'save_failed' },
  ],
  scenarios: [
    {
      async run({ sb, out, cache }) {
        cache.webSearchProviderFormName = capEl(out, { _value: '' });
        cache.webSearchProviderFormType = capEl(out, { _value: 'searxng' });
        sb.saveWebSearchProvider();
      },
    },
    {
      routes: { '/api/websearch/providers': () => Promise.reject(new Error('')) },
      async run({ sb, out, cache }) {
        cache.webSearchProviderFormName = capEl(out, { _value: 'a1' });
        cache.webSearchProviderFormType = capEl(out, { _value: 'searxng' });
        cache.webSearchProviderFormPriority = capEl(out, { _value: '1' });
        cache.webSearchProviderFormNumResults = capEl(out, { _value: '5' });
        cache.webSearchProviderFormURL = capEl(out, { _value: 'http://a2.example' });
        cache.webSearchProviderFormEngine = capEl(out, { _value: 'bing' });
        sb.saveWebSearchProvider();
      },
    },
  ],
});

group('deleteWebSearchProvider', {
  rows: [
    { line: '29176', key: 'websearch_provider_delete_confirm', wrap: (v) => v + ' "a1"?' },
    { line: '29179', key: 'delete_failed' },
  ],
  scenarios: [
    { confirmYes: false, run: async ({ sb, calls }) => { sb.deleteWebSearchProvider('a1'); assert.ok(!calls.some((c) => c.startsWith('DELETE')), 'a refused confirm sends no DELETE'); } },
    {
      confirmYes: true,
      routes: { '/api/websearch/providers/a1': () => Promise.reject(new Error('')) },
      run: async ({ sb, calls }) => { sb.deleteWebSearchProvider('a1'); await flushAsync(10); assert.ok(calls.some((c) => c.startsWith('DELETE ') && c.indexOf('/api/websearch/providers/a1') >= 0), 'an accepted confirm sends the DELETE'); },
    },
  ],
});

group('toggleWebSearchProviderEnabled', {
  rows: [{ line: '29185', key: 'save_failed' }],
  scenarios: [
    { routes: { '/api/websearch/providers': () => Promise.reject(new Error('')) }, run: async ({ sb }) => { sb.toggleWebSearchProviderEnabled('a1', true); } },
  ],
});

group('testWebSearchProvider', {
  rows: [
    { line: '29190', key: 'testing_label' },
    { line: '29194', key: 'websearch_provider_test_failed', wrap: (v) => v + ': a1', sc: 0 },
    { line: '29196', key: 'websearch_provider_test_failed', sc: 1 },
  ],
  scenarios: [
    {
      routes: { '/api/websearch/providers/a1/test': () => jsonResp(200, { ok: false, error: 'a1' }) },
      run: async ({ sb, out }) => { sb.testWebSearchProvider('a1', capEl(out)); },
    },
    {
      routes: { '/api/websearch/providers/a1/test': () => Promise.reject(new Error('')) },
      run: async ({ sb, out }) => { sb.testWebSearchProvider('a1', capEl(out)); },
    },
  ],
});

group('loadOpenCodeProvidersCard', {
  rows: [
    { line: '29214', key: 'opencode_providers' },
    { line: '29222-29223', key: 'opencode_provider_key_set' },
    { line: '29222-29223', key: 'opencode_provider_key_not_set' },
    { line: '29234', key: 'opencode_provider_save' },
  ],
  scenarios: [
    {
      routes: { '/api/opencode/providers': () => jsonResp(200, { providers: { anthropic: { api_key_set: true } } }) },
      run: async ({ sb, out }) => { sb.loadOpenCodeProvidersCard(capEl(out)); },
    },
  ],
});

group('saveOpenCodeProviderKey', {
  rows: [
    { line: '29262', key: 'opencode_provider_key_set', wrap: (v) => v + ' — openai' },
    { line: '29266', key: 'common_save_failed_detail', args: ['a1'] },
  ],
  scenarios: [
    {
      routes: { '/api/opencode/providers': () => jsonResp(200, {}) },
      run: async ({ sb, out, cache }) => { cache.ocKey = capEl(out, { _value: 'k1' }); sb.saveOpenCodeProviderKey('openai', 'ocKey'); },
    },
    {
      routes: { '/api/opencode/providers': () => jsonResp(500, 'a1') },
      run: async ({ sb, out, cache }) => { cache.ocKey = capEl(out, { _value: 'k1' }); sb.saveOpenCodeProviderKey('openai', 'ocKey'); },
    },
  ],
});

function ifaceList(boxes) {
  const list = boxes.map((b) => Object.assign({ checked: false }, b));
  return { list, el: { querySelectorAll: () => list, querySelector: () => null } };
}

group('saveInterfaceField', {
  rows: [
    { line: '30000', key: 'save_interface_field_localhost_must_remain_enabled_when' },
    { line: '30009', key: 'save_interface_field_select_at_least_one_interface' },
    { line: '30023', key: 'save_interface_field_warning_your_connection_is_not', args: ['a1'] },
    { line: '30037', key: 'save_interface_field_saved_restart_required', args: ['0.0.0.0'] },
    { line: '30044', key: 'common_save_failed', sc: 4 },
    { line: '30046', key: 'common_save_failed', sc: 5 },
  ],
  scenarios: [
    {
      run: async ({ sb }) => {
        const { list, el } = ifaceList([{ value: '0.0.0.0' }, { value: '127.0.0.1' }]);
        sb.saveInterfaceField('x.y', el, list[1]);
      },
    },
    {
      run: async ({ sb }) => {
        const { list, el } = ifaceList([{ value: '0.0.0.0' }, { value: '127.0.0.1' }, { value: '203.0.113.5' }]);
        sb.saveInterfaceField('x.y', el, list[2]);
      },
    },
    {
      routes: { '/api/config': () => jsonResp(200, {}) },
      run: async ({ sb }) => {
        sb.location.hostname = 'a1';
        const { list, el } = ifaceList([{ value: '0.0.0.0' }, { value: '127.0.0.1' }, { value: '203.0.113.5', checked: true }]);
        sb.saveInterfaceField('server.host', el, list[2]);
      },
    },
    {
      routes: { '/api/config': () => jsonResp(200, {}) },
      run: async ({ sb }) => {
        const { list, el } = ifaceList([{ value: '0.0.0.0', checked: true }, { value: '127.0.0.1' }]);
        sb.saveInterfaceField('x.y', el, list[0]);
      },
    },
    {
      routes: { '/api/config': () => jsonResp(500, 'a1') },
      run: async ({ sb }) => {
        const { list, el } = ifaceList([{ value: '0.0.0.0', checked: true }]);
        sb.saveInterfaceField('x.y', el, list[0]);
      },
    },
    {
      routes: { '/api/config': () => Promise.reject(new Error('a1')) },
      run: async ({ sb }) => {
        const { list, el } = ifaceList([{ value: '0.0.0.0', checked: true }]);
        sb.saveInterfaceField('x.y', el, list[0]);
      },
    },
  ],
});

const RULES_PARSE_ERROR = (() => { try { JSON.parse('{bad'); } catch (e) { return e.message; } return ''; })();
function lintScenario(fields, routes) {
  return {
    routes,
    async run({ sb, out, cache }) {
      for (const [id, v] of Object.entries(fields)) cache['lint-' + id] = capEl(out, { _value: v });
      sb.settingsDecomposeLintSave('lint');
    },
  };
}
group('settingsDecomposeLintSave', {
  rows: [
    { line: '30158', key: 'settings_decompose_lint_rules_invalid', wrap: (v) => v + ' — ' + RULES_PARSE_ERROR },
    { line: '30166', key: 'settings_decompose_lint_rules_invalid' },
    { line: '30197', key: 'settings_decompose_lint_saved' },
    { line: '30202', key: 'settings_decompose_lint_error', wrap: (v) => v + ' a1' },
  ],
  scenarios: [
    lintScenario({ rules: '{bad' }),
    lintScenario({ rules: '5' }),
    lintScenario({ rules: '', maxretries: '2', mode: 'shadow', guidance: '' }, { '/api/autonomous/decompose-lint/config': () => jsonResp(200, {}) }),
    lintScenario({ rules: '', maxretries: '2', mode: 'shadow', guidance: '' }, { '/api/autonomous/decompose-lint/config': () => jsonResp(500, 'a1') }),
  ],
});

group('openPRDTaskReviewModal', {
  rows: [
    { line: '30407', key: 'btn_close' },
    { line: '30412', key: 'btn_cancel' },
  ],
  scenarios: [
    { run: async ({ sb }) => { sb.openPRDTaskReviewModal('p1', 't1', 'spec'); } },
  ],
});

group('placementAskRow', {
  rows: [
    { line: '30541-30542', key: 'placement_btn_approve' },
    { line: '30541-30542', key: 'placement_btn_deny' },
  ],
  scenarios: [
    { run: async ({ sb, out }) => { out.push(sb.placementAskRow({ id: 'a1', decision: 'pending', node: 'a2', model: 'a3' })); } },
  ],
});

group('loadComputePlacementAsks', {
  rows: [
    { line: '30566', key: 'settings_compute_placement_no_pending', sc: 0 },
    { line: '30574', key: 'settings_compute_placement_load_failed', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/compute/placements': () => jsonResp(200, { asks: [] }) }, run: async ({ sb }) => { sb.loadComputePlacementAsks(); } },
    { routes: { '/api/compute/placements': () => Promise.reject(new Error('a1')) }, run: async ({ sb }) => { sb.loadComputePlacementAsks(); } },
  ],
});

group('decidePlacement', {
  rows: [
    { line: '30586', key: 'settings_compute_placement_decided', sc: 0 },
    { line: '30590', key: 'settings_compute_placement_decision_failed', wrap: (v) => v + ': a1', sc: 1 },
  ],
  scenarios: [
    { routes: { '/api/compute/placements/a1/approve': () => jsonResp(200, {}) }, run: async ({ sb }) => { sb.decidePlacement('a1', 'approve'); } },
    { routes: { '/api/compute/placements/a1/deny': () => jsonResp(500, 'a1') }, run: async ({ sb }) => { sb.decidePlacement('a1', 'deny'); } },
  ],
});

function onclickOf(out, marker) {
  for (const e of out) {
    const m = new RegExp('onclick="(\\(window\\[\'' + marker + '\'\\][^"]*)"').exec(e);
    if (m) return m[1];
  }
  return '';
}

const COMMS_CFG = {
  server: { host: '0.0.0.0', tls_auto_generate: false },
  acme: { enabled: true, method: 'dns01', endpoint: 'staging', domains: ['a1'], dns01: { provider: 'cloudflare' } },
};
const CODE_ZONE = (v) => escText(v).replace('{code}', '<code>${secret:name}</code>');

group('loadCommsConfig', {
  rows: [
    { line: '27483', key: 'comms_config_tls_install_install_instructions' },
    { line: '28677', key: 'load_comms_config_action_not_wired', args: ['pinNoSuchAction'], sc: 2 },
    { line: '28677', key: 'action_run', sc: 2 },
    { line: '28701', key: 'settings_plan_tier_save', sc: 2 },
    { line: '28703', key: 'settings_plan_tier_hint', sc: 2 },
    { line: '28720', key: 'settings_plan_tier_save', sc: 2 },
    { line: '28733', key: 'load_comms_config_0_0_0_0_all', sc: 0 },
    { line: '28741', key: 'load_comms_config_connected_auto_protected', sc: 1 },
    { line: '28787', key: 'load_comms_config_tls_cert_path' },
    { line: '28792', key: 'load_comms_config_tls_key_path' },
    { line: '28799', key: 'load_comms_config_domains_comma_separated' },
    { line: '28804', key: 'load_comms_config_endpoint' },
    { line: '28806-28807', key: 'load_comms_config_staging_testing_untrusted_certs' },
    { line: '28806-28807', key: 'load_comms_config_production_trusted_certs' },
    { line: '28813-28814', key: 'load_comms_config_http_01_no_dns_management' },
    { line: '28813-28814', key: 'load_comms_config_dns_01_wildcard_support_needs' },
    { line: '28819', key: 'load_comms_config_dns_provider' },
    { line: '28825', key: 'load_comms_config_provider_token_secret_ref' },
    { line: '28830', key: 'load_comms_config_zone_id_reference_only' },
    { line: '28835', key: 'load_comms_config_zone_scoped_token_only_cloudflare', args: ['{code}'], wrap: CODE_ZONE },
    { line: '28838', key: 'load_comms_config_loading_cert_status' },
  ],
  scenarios: [
    {
      routes: { '/api/config': () => jsonResp(200, COMMS_CFG), '/api/interfaces': () => jsonResp(200, []) },
      run: async ({ sb }) => { sb.loadCommsConfig(); },
    },
    {
      routes: { '/api/config': () => jsonResp(200, COMMS_CFG), '/api/interfaces': () => jsonResp(200, [{ addr: '203.0.113.5', label: 'a1' }]) },
      run: async ({ sb }) => { sb.location.hostname = '203.0.113.5'; sb.loadCommsConfig(); },
    },
    {
      routes: { '/api/config': () => jsonResp(200, COMMS_CFG), '/api/interfaces': () => jsonResp(200, []) },
      async run({ sb, out }) {
        vm.runInContext(`COMMS_CONFIG_FIELDS.push({ id: 'pin', section: 'Pin', fields: [
          { key: 'a.tier', label: 'a1', type: 'plan_tier_table' },
          { key: 'a.alloc', label: 'a2', type: 'plan_tier_allocation_table' },
          { key: 'a.run', label: 'a3', type: 'button', action: 'pinNoSuchAction' },
        ] })`, sb);
        sb.loadCommsConfig();
        await flushAsync(40);
        const code = onclickOf(out, 'pinNoSuchAction');
        assert.ok(code, 'the button of a field with an action nothing defines was drawn');
        vm.runInContext(code, sb);
      },
    },
  ],
});

function timersOf(sb) {
  const queue = [];
  sb.setTimeout = (fn) => { queue.push(fn); return 0; };
  return async () => {
    for (let round = 0; round < 4; round++) {
      await flushAsync(40);
      while (queue.length) queue.shift()();
    }
    await flushAsync(40);
  };
}
const GENERAL_CFG = { session: { summarizer: { llm_ref: 'o1', model: '' } }, autonomous: { planning_backend: 'zzz' } };
function generalRoutes(llms, cfg, interfaces, summarizerTest) {
  return {
    '/api/config': () => jsonResp(200, cfg || GENERAL_CFG),
    '/api/llms': () => jsonResp(200, { llms }),
    '/api/interfaces': () => jsonResp(200, interfaces || []),
    '/api/summarizer/test': summarizerTest || (() => jsonResp(200, { ok: true, latency_ms: 'a1' })),
  };
}
const LLM_O1 = [{ name: 'o1', kind: 'ollama' }];
function summarizerScenario(summarizerTest, typedModel) {
  return {
    routes: generalRoutes(LLM_O1, null, [], summarizerTest),
    async run({ sb, out, cache }) {
      cache['gcfg-summarizer-llm'] = capEl(out, { _value: 'o1' });
      if (typedModel) cache['sum-model-input'] = capEl(out, { _value: typedModel });
      const drain = timersOf(sb);
      sb.loadGeneralConfig();
      await drain();
      sb._testSummarizerLLM();
    },
  };
}

group('loadGeneralConfig', {
  rows: [
    { line: '29409', key: 'automata_wizard_use_template' },
    { line: '29417', key: 'load_comms_config_0_0_0_0_all', sc: 0 },
    { line: '29427', key: 'load_general_config_connected', sc: 1 },
    { line: '29462-29464', key: 'load_general_config_role' },
    { line: '29462-29464', key: 'memory_ceiling_source_task_kind' },
    { line: '29462-29464', key: 'load_general_config_session_kind' },
    { line: '29508', key: 'load_comms_config_action_not_wired', args: ['testWhisperBackend'], sc: 0 },
    { line: '29508', key: 'action_run', sc: 0 },
    { line: '29517', key: 'new_prd_inherit', sc: 0 },
    { line: '29526', key: 'load_general_config_not_configured', args: ['zzz'], sc: 0 },
    { line: '29554', key: 'session_summarizer_no_llms', sc: 2 },
    { line: '29559', key: 'disabled', sc: 2 },
    { line: '29559', key: 'disabled', sc: 0 },
    { line: '29574', key: 'disabled', sc: 0 },
    { line: '29596', key: 'new_prd_backend_default', sc: 0 },
    { line: '29649', key: 'load_general_config_type_a_model_name_or', sc: 0 },
    { line: '29666', key: 'load_general_config_testing_llm', sc: 4 },
    { line: '29672', key: 'load_general_config_llm_responding_ms', args: ['a1'], sc: 4 },
    { line: '29676', key: 'load_general_config_llm_not_responding', wrap: (v) => '✗ ' + v, sc: 5 },
    { line: '29682', key: 'load_general_config_request_failed', wrap: (v) => '✗ ' + v, sc: 6 },
    { line: '29865', key: 'load_general_config_show_inline_doc_links' },
    { line: '29876-29877', key: 'settings.self_config_recent' },
    { line: '29876-29877', key: 'settings.self_config_recent_loading' },
  ],
  scenarios: [
    {
      routes: generalRoutes(LLM_O1),
      async run({ sb, out, cache }) {
        cache['gcfg-summarizer-llm'] = capEl(out, { _value: 'o1' });
        sb.testWhisperBackend = undefined;
        vm.runInContext("GENERAL_CONFIG_FIELDS.push({ id: 'pin', section: 'Pin', fields: [{ key: 'server.host', label: 'a1', type: 'interface_select' }] })", sb);
        const drain = timersOf(sb);
        sb.loadGeneralConfig();
        await drain();
        const code = onclickOf(out, 'testWhisperBackend');
        assert.ok(code, 'the button of the whisper test was drawn');
        vm.runInContext(code, sb);
      },
    },
    {
      routes: generalRoutes(LLM_O1, GENERAL_CFG, [{ addr: '203.0.113.5', label: 'a1' }]),
      async run({ sb }) {
        sb.location.hostname = '203.0.113.5';
        vm.runInContext("GENERAL_CONFIG_FIELDS.push({ id: 'pin', section: 'Pin', fields: [{ key: 'server.host', label: 'a1', type: 'interface_select' }] })", sb);
        sb.loadGeneralConfig();
        await flushAsync(40);
      },
    },
    {
      routes: generalRoutes([]),
      async run({ sb, out, cache }) {
        cache['gcfg-summarizer-llm'] = capEl(out, { _value: 'o1' });
        const drain = timersOf(sb);
        sb.loadGeneralConfig();
        await drain();
      },
    },
    summarizerScenario(null, 'a1'),
    summarizerScenario(null),
    summarizerScenario(() => jsonResp(200, { ok: false })),
    summarizerScenario(() => Promise.reject(new Error(''))),
  ],
  after(seen) {
    const hint = (lang) => fill(BUNDLES[lang].load_general_config_type_a_model_name_or, []);
    for (const lang of LANG_RUNS) {
      assert.ok(!drawn(seen[lang].outs[3], hint(lang)), `loadGeneralConfig app.js:29649 (${lang}): a typed model name hides the hint`);
    }
  },
});

function whisperScenario(transcript) {
  return {
    routes: { '/api/voice/transcribe': () => jsonResp(200, { transcript }) },
    async run({ sb, out, cache }) {
      let rec = null;
      sb.MediaRecorder = function () { rec = this; this.start = () => {}; this.state = 'recording'; };
      sb.Blob = function (parts) { this.size = parts.reduce((n, p) => n + (p.size || 0), 0); };
      sb.FormData = function () { this.append = () => {}; };
      sb.performance = { now: () => 0 };
      sb.navigator.mediaDevices = { getUserMedia: () => Promise.resolve({ getTracks: () => [{ stop() {} }] }) };
      const target = capEl(out);
      cache.whisperTestTranscript = target;
      cache.whisperTestStatus = capEl(out);
      await sb._whisperTestToggle(capEl(out));
      rec.ondataavailable({ data: { size: 4 } });
      await rec.onstop();
      out.push(target._value);
    },
  };
}

group('testWhisperBackend', {
  rows: [{ line: '31608', key: 'whisper_test_toggle_empty_transcript_backend_returned_no', sc: 0 }],
  scenarios: [whisperScenario(''), whisperScenario('a1')],
  after(seen) {
    for (const lang of LANG_RUNS) {
      const empty = BUNDLES[lang].whisper_test_toggle_empty_transcript_backend_returned_no;
      assert.ok(!drawn(seen[lang].outs[1], empty), `testWhisperBackend app.js:31608 (${lang}): a transcript from the backend is shown in place of the empty-transcript text`);
      assert.ok(drawn(seen[lang].outs[1], 'a1'), `testWhisperBackend app.js:31608 (${lang}): the transcript from the backend is shown`);
    }
  },
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('renderDetailStoriesTree reads a task status from status, then Status, then shows pending', () => {
  const out = [];
  const sb = loadApp(EN);
  wire(sb, out, {});
  const html = sb.renderDetailStoriesTree({
    id: 'p1',
    stories: [{ title: 's1', tasks: [{ title: 'ta', status: 'failed' }, { title: 'tb', Status: 'completed' }, { title: 'tc' }] }],
  });
  const statusOf = (title) => {
    const m = new RegExp('prd-task-title">' + title + '</span>\\s*<span class="prd-task-status">([^<]*)</span>').exec(html);
    return m ? m[1] : null;
  };
  assert.equal(statusOf('ta'), 'failed', 'a lower-case status is shown');
  assert.equal(statusOf('tb'), 'completed', 'a capitalised Status is shown');
  assert.equal(statusOf('tc'), 'pending', 'a task with neither field shows pending');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key held as an English constant is pinned by a line of a function group', () => {
  const used = new Set();
  for (const g of GROUPS) for (const row of g.rows) used.add(row.key);
  for (const k of Object.keys(OLD)) assert.ok(used.has(k), `key ${k} has an English constant but no line pins it`);
  for (const k of Object.keys(SAME_IN_DE)) assert.ok(used.has(k), `key ${k} is listed as the same in German but no line pins it`);
});

const LANG_RUNS = ['en', 'de', 'pseudo'];

async function runGroup(g) {
  const seen = {};
  for (const lang of LANG_RUNS) {
    const out = [];
    const outs = [];
    const calls = [];
    for (const sc of g.scenarios) {
      const own = [];
      const sb = loadApp(BUNDLES[lang], routeFetch(sc.routes || {}, calls));
      const mirror = own;
      own.push = (m) => { Array.prototype.push.call(own, m); out.push(m); return own.length; };
      const cache = wire(sb, mirror, { confirmYes: sc.confirmYes, missing: sc.missing });
      await sc.run({ sb, out: mirror, cache, calls, lang });
      await flushAsync(30);
      outs.push(own);
    }
    seen[lang] = { out, outs, calls };
  }
  return seen;
}

for (const g of GROUPS) {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  test(`${g.fn} draws every translated line whole in English, German and a one-key-per-line bundle`, async () => {
    const seen = await runGroup(g);
    const pick = (lang, row) => (row.sc === undefined ? seen[lang].out : seen[lang].outs[row.sc]);
    const bucket = (row, wrapped) => `${row.key}|${wrapped}|${row.sc === undefined ? '*' : row.sc}`;
    const needed = {};
    for (const row of g.rows) {
      const b = bucket(row, (row.wrap || ((v) => v))(fill(EN[row.key], argsFor(row, 'en'))));
      needed[b] = (needed[b] || 0) + (row.count || 1);
    }
    for (const row of g.rows) {
      const wrap = row.wrap || ((v) => v);
      const where = `${g.fn} app.js:${row.line} key ${row.key}`;
      const want = needed[bucket(row, wrap(fill(EN[row.key], argsFor(row, 'en'))))];
      for (const lang of LANG_RUNS) {
        const piece = wrap(fill(BUNDLES[lang][row.key], argsFor(row, lang)));
        const got = drawnCount(pick(lang, row), piece);
        assert.ok(got >= want, `${where} (${lang}): whole value ${JSON.stringify(piece)} was drawn ${got} times, the lines of this function draw it ${want} times; drawn: ${short(pick(lang, row))}`);
      }
      assert.equal(EN[row.key], OLD[row.key], `${where}: the English constant of this test differs from locales/en.json`);
      const oldPiece = wrap(fill(OLD[row.key], argsFor(row, 'en')));
      if (SAME_IN_DE[row.key] === undefined) {
        assert.notEqual(DE[row.key], EN[row.key], `${where}: German value equals the English one`);
        assert.equal(drawnCount(pick('de', row), oldPiece), drawnCount(pick('pseudo', row), oldPiece), `${where} (de): the German run draws the English literal ${JSON.stringify(oldPiece)} more often than the run with the one-key-per-line bundle`);
      } else {
        assert.equal(DE[row.key], EN[row.key], `${where}: ${SAME_IN_DE[row.key]}; the German bundle now differs, remove the key from the list`);
      }
    }
    if (g.after) g.after(seen);
  });
}
