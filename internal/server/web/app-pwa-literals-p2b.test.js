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
  "load_compute_nodes_panel_undrain_node",
  "Undrain %1$s"
 ],
 [
  "load_compute_nodes_panel_drain_node",
  "Drain %1$s"
 ],
 [
  "load_compute_nodes_panel_edit_node",
  "Edit %1$s"
 ],
 [
  "load_compute_nodes_panel_details_for_node",
  "Details for %1$s"
 ],
 [
  "load_compute_nodes_panel_delete_node",
  "Delete %1$s"
 ],
 [
  "load_compute_nodes_panel_cap",
  "cap=%1$s"
 ],
 [
  "build_compute_node_form_currently_attached",
  "%1$s (currently attached)"
 ],
 [
  "build_compute_node_form_peer_shape",
  "%1$s (shape %2$s)"
 ],
 [
  "build_compute_node_form_os",
  "OS"
 ],
 [
  "build_compute_node_form_arch",
  "Arch"
 ],
 [
  "build_compute_node_form_gpu_vendor",
  "GPU vendor"
 ],
 [
  "build_compute_node_form_gpu_model",
  "GPU model"
 ],
 [
  "build_compute_node_form_gpu_high_memory",
  "gpu, high-memory…"
 ],
 [
  "poll_pull_task_pulling",
  "🔽 Pulling %1$s on %2$s (%3$s%)"
 ],
 [
  "poll_pull_task_pulled",
  "✅ Pulled %1$s on %2$s"
 ],
 [
  "poll_pull_task_pull_failed",
  "❌ Pull failed %1$s: %2$s"
 ],
 [
  "poll_pull_task_unknown",
  "unknown"
 ],
 [
  "build_llm_budget_group_free_text_label_grouping_llm",
  "Free-text label grouping LLM entries that share a billing account / plan"
 ],
 [
  "build_llm_form_kind_is_immutable_delete_recreate",
  "Kind is immutable; delete + recreate to change"
 ],
 [
  "build_llm_form_fast_coding",
  "fast, coding…"
 ],
 [
  "llm_output_mode_options_default",
  "(default)"
 ]
];

const REUSED_KEYS = [
 "compute_proxy_peer_none",
 "compute_proxy_peer_error",
 "compute_observer_none",
 "compute_field_kind",
 "compute_field_address",
 "compute_field_monitoring",
 "compute_hardware_section",
 "compute_field_max_models",
 "compute_field_max_sessions",
 "compute_field_session_slots",
 "compute_field_hard_limit",
 "compute_hard_limit_hint",
 "compute_field_verifier_slots",
 "compute_field_verifier_min_free_mem_mb",
 "compute_field_verifier_context_mb",
 "compute_field_priority",
 "compute_field_tags",
 "compute_field_observer_peer",
 "compute_observer_hint",
 "compute_field_models",
 "compute_models_browse",
 "compute_intro",
 "compute_empty",
 "compute_auto_tip",
 "compute_auto",
 "compute_kind_deprecated_tip",
 "compute_undrain_btn_title",
 "compute_undrain_btn",
 "compute_drain_btn_title",
 "compute_drain_btn",
 "compute_edit_btn_title",
 "compute_detail_btn_title",
 "compute_delete_btn_title",
 "node_backend_versions",
 "node_backend_versions_loading",
 "compute_add_title",
 "compute_drain_until_label",
 "compute_drain_reason_label",
 "compute_drain_apply",
 "compute_drain_cancel",
 "ollama_no_results",
 "ollama_pick_tag",
 "llm_field_kind",
 "llm_field_model",
 "llm_field_compute_nodes",
 "llm_field_api_key_ref",
 "llm_field_api_key_ref_unchanged",
 "llm_field_api_key_ref_hint",
 "llm_field_timeout",
 "llm_field_max_inflight",
 "llm_field_plan_tier",
 "llm_plan_tier_hint",
 "llm_field_fallthrough_target",
 "llm_fallthrough_target_hint",
 "llm_field_uses",
 "llm_uses_hint",
 "llm_field_roles",
 "llm_roles_hint",
 "llm_field_tags",
 "llm_intro",
 "llm_empty",
 "llm_auto",
 "llm_edit_btn_title",
 "llm_delete_btn_title",
 "llm_in_use_collapsed",
 "llm_add_title",
 "llm_budget_group",
 "llm_budget_hint",
 "llm_field_budget_ceiling",
 "llm_field_budget_hours",
 "llm_field_budget_weekday",
 "llm_field_budget_time",
 "llm_field_budget_zone",
 "llm_field_budget_allocation",
 "llm_field_budget_peers",
 "llm_budget_peers_hint",
 "llm_billing_group_label",
 "billing_mode_label",
 "billing_mode_option_api",
 "billing_mode_option_allowance",
 "billing_mode_option_local",
 "compute_hw_gpu_count_ph",
 "compute_hw_memory_ph",
 "compute_hw_cpu_ph"
];

const KEYS_OF = {
 "_loadComputeProxyPeerSelect": [
  "compute_proxy_peer_error",
  "compute_proxy_peer_none"
 ],
 "buildComputeNodeForm": [
  "build_compute_node_form_arch",
  "build_compute_node_form_currently_attached",
  "build_compute_node_form_gpu_high_memory",
  "build_compute_node_form_gpu_model",
  "build_compute_node_form_gpu_vendor",
  "build_compute_node_form_os",
  "build_compute_node_form_peer_shape",
  "compute_field_address",
  "compute_field_hard_limit",
  "compute_field_kind",
  "compute_field_max_models",
  "compute_field_max_sessions",
  "compute_field_models",
  "compute_field_monitoring",
  "compute_field_observer_peer",
  "compute_field_priority",
  "compute_field_session_slots",
  "compute_field_tags",
  "compute_field_verifier_context_mb",
  "compute_field_verifier_min_free_mem_mb",
  "compute_field_verifier_slots",
  "compute_hard_limit_hint",
  "compute_hardware_section",
  "compute_hw_cpu_ph",
  "compute_hw_gpu_count_ph",
  "compute_hw_memory_ph",
  "compute_models_browse",
  "compute_observer_hint",
  "compute_observer_none"
 ],
 "loadComputeNodesPanel": [
  "compute_add_title",
  "compute_auto",
  "compute_auto_tip",
  "compute_delete_btn_title",
  "compute_detail_btn_title",
  "compute_drain_btn",
  "compute_drain_btn_title",
  "compute_edit_btn_title",
  "compute_empty",
  "compute_intro",
  "compute_kind_deprecated_tip",
  "compute_undrain_btn",
  "compute_undrain_btn_title",
  "load_compute_nodes_panel_cap",
  "load_compute_nodes_panel_delete_node",
  "load_compute_nodes_panel_details_for_node",
  "load_compute_nodes_panel_drain_node",
  "load_compute_nodes_panel_edit_node",
  "load_compute_nodes_panel_undrain_node",
  "node_backend_versions",
  "node_backend_versions_loading"
 ],
 "computeDrainFormHTML": [
  "compute_drain_apply",
  "compute_drain_cancel",
  "compute_drain_reason_label",
  "compute_drain_until_label"
 ],
 "renderOllamaCatalog": [
  "ollama_no_results",
  "ollama_pick_tag"
 ],
 "buildLLMForm": [
  "build_llm_form_fast_coding",
  "build_llm_form_kind_is_immutable_delete_recreate",
  "llm_fallthrough_target_hint",
  "llm_field_api_key_ref",
  "llm_field_api_key_ref_hint",
  "llm_field_api_key_ref_unchanged",
  "llm_field_compute_nodes",
  "llm_field_fallthrough_target",
  "llm_field_kind",
  "llm_field_max_inflight",
  "llm_field_model",
  "llm_field_plan_tier",
  "llm_field_roles",
  "llm_field_tags",
  "llm_field_timeout",
  "llm_field_uses",
  "llm_plan_tier_hint",
  "llm_roles_hint",
  "llm_uses_hint"
 ],
 "loadLLMsPanel": [
  "llm_add_title",
  "llm_auto",
  "llm_delete_btn_title",
  "llm_edit_btn_title",
  "llm_empty",
  "llm_in_use_collapsed",
  "llm_intro"
 ],
 "buildLLMBudgetGroup": [
  "billing_mode_label",
  "billing_mode_option_allowance",
  "billing_mode_option_api",
  "billing_mode_option_local",
  "build_llm_budget_group_free_text_label_grouping_llm",
  "llm_billing_group_label",
  "llm_budget_group",
  "llm_budget_hint",
  "llm_budget_peers_hint",
  "llm_field_budget_allocation",
  "llm_field_budget_ceiling",
  "llm_field_budget_hours",
  "llm_field_budget_peers",
  "llm_field_budget_time",
  "llm_field_budget_weekday",
  "llm_field_budget_zone"
 ],
 "_llmOutputModeOptions": [
  "llm_output_mode_options_default"
 ]
};

const REMOVED_FALLBACKS = [
 "(select peer)",
 "(error loading servers)",
 "(none)",
 "Kind (LLM-API protocol)",
 "Address",
 "Monitoring endpoint",
 "Hardware",
 "Max concurrent models",
 "Max concurrent sessions (0 = unlimited)",
 "Session slots (0 = derive from GPU data)",
 "Hard limit: engine slots are a physical limit",
 "Off (default): an operator start may go over the slots and the overage is recorded. On: it waits for a free engine. Workers wait either way.",
 "Verifier slots (empty = default, 0 = none)",
 "Verifier min free memory, MB (empty = default, 0 = off)",
 "Verifier context, MB (0 = no suggestion)",
 "Scheduling priority (0–100)",
 "Tags",
 "Observer peer (datawatch-stats)",
 "Free peers self-register via REST. Detach by selecting (none).",
 "Models on this node",
 "Browse marketplace",
 "ComputeNodes are anywhere local LLM workloads run. The LLM registry (S2) routes calls through Nodes via ordered failover.",
 "No ComputeNodes yet. Add one below or run datawatch-stats --datawatch <this-daemon> on a remote host to auto-register.",
 "Auto-created by the daemon (e.g. seeded from cfg.yaml or migrated). Edit to convert to operator-managed.",
 "auto",
 "Deprecated Kind — see migration banner above",
 "Undrain this node — resume placing work on it",
 "Undrain",
 "Drain this node — stop placing new work on it",
 "Drain",
 "Edit",
 "Live monitoring detail",
 "Remove this ComputeNode",
 "Backend versions",
 "Loading backend versions…",
 "Add ComputeNode",
 "Until (optional — open-ended)",
 "Reason (optional)",
 "Cancel",
 "No models match your search.",
 "Pick variant →",
 "Kind",
 "Model",
 "ComputeNodes (multi-select; ordered failover)",
 "API key reference",
 "(unchanged — key set{prefix})",
 "Leave blank to keep the current key. Type a new value to replace it.",
 "Timeout seconds (0 = adapter default)",
 "Max in-flight autonomous sessions (0 = unlimited)",
 "Plan tier (empty = unset)",
 "The daemon's autonomous.plan_tier_max_inflight table caps inflight per tier; an explicit max_inflight > 0 wins; otherwise no tier cap (unlimited).",
 "Allowed fall-through target",
 "When capacity fall-through is on and a worker's requested pool is full, the daemon may run it on this LLM instead.",
 "Allowed uses (plan, task, check, helper; empty = default for the kind)",
 "Automated work datawatch may pick this entry for; anything else is refused. Your own sessions are not limited.",
 "Workload roles (comma-separated; empty = none)",
 "Roles this entry serves. If several enabled entries claim one role, the first by name wins and a warning is shown.",
 "LLMs are named definitions (kind, model, ordered ComputeNode failover). Consumers route through the dispatcher with adapter-specific protocols. Adapters today: ollama, openwebui, opencode, claude.",
 "No LLMs yet. Add one below — or set ollama.host / openwebui.url in cfg.yaml and restart for auto-migration.",
 "Edit form / YAML / test before save",
 "Remove this LLM",
 "▾ In use…",
 "Add LLM",
 "Budget",
 "A dollar ceiling for one window. Pick either a rolling window in hours or a weekly window; an empty ceiling removes the budget.",
 "Budget ceiling (USD per window; empty = no budget)",
 "Rolling window (hours, 1–720)",
 "Weekly window starts on",
 "Weekly window time (24h HH:MM, default 00:00)",
 "Weekly window time zone (IANA name, default UTC)",
 "Show share of plan allocation (an estimate)",
 "Peer window (comma-separated peer names)",
 "Federation peer spend is off for every peer unless the peer is listed here.",
 "Billing group",
 "Billing mode",
 "api",
 "allowance",
 "local"
];

const NEW_OLD_TEXTS = [
 "Undrain node-two",
 "Drain node-one",
 "Edit node-one",
 "Details for node-one",
 "Delete node-one",
 "cap=2",
 "gone-peer (currently attached)",
 "peer-a (shape A)",
 "OS",
 "Arch",
 "GPU vendor",
 "GPU model",
 "GPU count",
 "RAM GB",
 "CPU cores",
 "gpu, high-memory…",
 "fast, coding…",
 "Kind is immutable; delete + recreate to change",
 "Free-text label grouping LLM entries that share a billing account / plan",
 "(default)",
 "(unchanged — key set)",
 "+ Add LLM",
 "+ Add ComputeNode"
];

const SAME_AS_ENGLISH = {
 "build_compute_node_form_os": {
  "de": "abbreviation OS is the same word",
  "fr": "abbreviation OS is the same word",
  "ja": "abbreviation OS is the same word"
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
  const sb = buildSandbox({ byId: byId || {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.fetch = () => Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}), text: () => Promise.resolve('') });
  sb.servedModelsBlockHtml = () => '';
  sb.loadServedModels = () => {};
  return sb;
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
  return new RegExp('>\\s*(?:' + forms + ')\\s*<|(?:placeholder|title|aria-label|alt)="(?:' + forms + ')"|<option[^>]*>\\s*(?:' + forms + ')\\s*</option>').test(html);
}

function unexpectedEnglish(html, texts) {
  return texts.filter(t => showsText(html, t));
}

const NODE_ONE = { name: 'node-one', kind: 'ollama', address: 'h:1', auto_created: true, tags: ['gpu'], declared_capacity: { max_concurrent_models: 2 }, observer_peer: 'gone-peer' };
const NODE_TWO = { name: 'node-two', kind: 'ssh', address: 'h:2', drained: true, disabled: true };
const LLM_ONE = { name: 'llm-one', kind: 'ollama', auto_created: true, api_key_ref_present: true, role_warnings: ['warn'], tags: ['x'], billing_mode: 'api' };

async function nodesPanel(b) {
  const out = [];
  for (const nodes of [[NODE_ONE, NODE_TWO], []]) {
    const panel = makeStubElement();
    const sb = boot(b, { computeNodesPanel: panel });
    sb.apiFetch = (u) => Promise.resolve(/health/.test(u) ? { held_tasks: 3 } : { nodes });
    sb.loadComputeNodesPanel();
    await flushAsync();
    out.push(String(panel.innerHTML));
  }
  return out.join('\n');
}

function nodeForm(b) {
  const sb = boot(b);
  sb._freeObserversCache = [{ name: 'peer-a', shape: 'A' }, { name: 'peer-b' }];
  return sb.buildComputeNodeForm(NODE_ONE) + '\n' + sb.buildComputeNodeForm({ kind: 'openai-compat' });
}

function drainForm(b) {
  return boot(b).computeDrainFormHTML('node-one');
}

function catalog(b) {
  const out = [];
  for (const q of ['', 'zzz-no-match']) {
    const list = makeStubElement();
    const sb = boot(b, { ollamaCatalogList: list, ollamaSearchInput: { value: q } });
    sb._ollamaCatalogData = [{ name: 'llama3', description: 'd', license: 'MIT', url: 'https://x.invalid' }];
    sb.renderOllamaCatalog();
    out.push(String(list.innerHTML));
  }
  return out.join('\n');
}

function llmForm(b) {
  const sb = boot(b);
  sb._computeNodesCache = [{ name: 'node-one', kind: 'ollama' }];
  return sb.buildLLMForm(LLM_ONE) + '\n' + sb.buildLLMForm({ name: 'llm-two', kind: 'claude-code' });
}

function budgetGroup(b) {
  return boot(b).buildLLMBudgetGroup(LLM_ONE);
}

async function llmsPanel(b) {
  const out = [];
  for (const llms of [[LLM_ONE], []]) {
    const panel = makeStubElement();
    const sb = boot(b, { llmsPanel: panel });
    sb._loadComputeNodesCache = () => Promise.resolve([]);
    sb.apiFetch = () => Promise.resolve({ llms });
    sb.loadLLMsPanel();
    await flushAsync();
    out.push(String(panel.innerHTML));
  }
  return out.join('\n');
}

function outputModes(b) {
  const sb = boot(b);
  return sb._llmOutputModeOptions('claude-code', '') + '\n' + sb._llmOutputModeOptions('ollama', 'chat');
}

async function proxyPeer(b) {
  const out = [];
  for (const fail of [false, true]) {
    const sel = makeStubElement();
    const sb = boot(b, { computeProxyPeer: sel });
    sb.apiFetch = () => (fail ? Promise.reject(new Error('down')) : Promise.resolve({ servers: [] }));
    sb._loadComputeProxyPeerSelect();
    await flushAsync();
    out.push(String(sel.innerHTML));
  }
  return out.join('\n');
}

const RENDERERS = {
  loadComputeNodesPanel: nodesPanel,
  buildComputeNodeForm: nodeForm,
  computeDrainFormHTML: drainForm,
  renderOllamaCatalog: catalog,
  buildLLMForm: llmForm,
  buildLLMBudgetGroup: budgetGroup,
  loadLLMsPanel: llmsPanel,
  _llmOutputModeOptions: outputModes,
  _loadComputeProxyPeerSelect: proxyPeer,
};

async function pullMessages(b, tasks) {
  const seen = [];
  const sb = boot(b);
  sb.window._activePullTasks = {};
  sb.pushToAlertDock = (msg, type) => { seen.push({ msg, type }); };
  sb.refreshOllamaModelsList = () => {};
  for (const task of tasks) {
    sb.apiFetch = () => Promise.resolve(task);
    sb.pollPullTask('id1');
    await flushAsync();
  }
  return seen;
}

const PULL_TASKS = [
  { status: 'in_progress', progress: 0.5, model: 'm1', node_name: 'n1' },
  { status: 'done', model: 'm1', node_name: 'n1' },
  { status: 'failed', model: 'm1', node_name: 'n1', error: 'disk full' },
  { status: 'failed', model: 'm1', node_name: 'n1' },
];

const PLAN_TIER_ID = ['api'];
const ALL_OLD = REMOVED_FALLBACKS.concat(NEW_OLD_TEXTS).filter(t => !PLAN_TIER_ID.includes(t));

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the node and LLM forms use is in the five bundles with the old English and the same placeholders', () => {
  const bundles = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const [key, english] of NEW_KEYS) {
    assert.equal(bundles.en[key], english, 'English value of ' + key);
    for (const lang of LANGS) {
      assert.ok(typeof bundles[lang][key] === 'string' && bundles[lang][key] !== '', key + ' missing in ' + lang);
      assert.equal(placeholders(bundles[lang][key]), placeholders(english), key + ' placeholders in ' + lang);
      if (lang !== 'en' && bundles[lang][key] === english) {
        assert.ok(SAME_AS_ENGLISH[key] && SAME_AS_ENGLISH[key][lang], key + ' is still English in ' + lang);
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) assert.ok(typeof bundles[lang][key] === 'string' && bundles[lang][key] !== '', key + ' missing in ' + lang);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('each form draws every text through the bundle: a marker for each key and no old English', async () => {
  for (const [fn, render] of Object.entries(RENDERERS)) {
    const html = String(await render(pseudo())).replace(/<!--[\s\S]*?-->/g, '');
    for (const key of KEYS_OF[fn]) assert.ok(html.includes('⟦' + key + '⟧'), fn + ' lacks the marker of ' + key);
    assert.deepEqual(unexpectedEnglish(html, ALL_OLD), [], fn + ' draws old English');
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a bundle with empty values shows no English fallback in the node and LLM forms', async () => {
  for (const [fn, render] of Object.entries(RENDERERS)) {
    const html = String(await render(emptyBundle())).replace(/<!--[\s\S]*?-->/g, '');
    assert.deepEqual(unexpectedEnglish(html, ALL_OLD), [], fn + ' kept an English fallback');
  }
  const budget = budgetGroup(emptyBundle());
  assert.ok(budget.includes('<option value="api" selected></option>') && budget.includes('<option value="allowance"></option>') && budget.includes('<option value="local"></option>'), 'a billing mode option kept its English fallback');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the English bundle draws the same words as before for the texts that were bare literals', async () => {
  const b = bundle('en');
  const nodes = await nodesPanel(b);
  for (const t of ['aria-label="Undrain node-two"', 'aria-label="Drain node-one"', 'aria-label="Edit node-one"', 'aria-label="Details for node-one"', 'aria-label="Delete node-one"', '>cap=2<']) {
    assert.ok(nodes.includes(t), 'English panel lacks: ' + t);
  }
  const form = nodeForm(b);
  for (const t of ['>peer-b</option>', 'gone-peer (currently attached)', 'peer-a (shape A)', 'placeholder="OS"', 'placeholder="Arch"', 'placeholder="GPU vendor"', 'placeholder="GPU model"', 'placeholder="gpu, high-memory…"']) {
    assert.ok(form.includes(t), 'English node form lacks: ' + t);
  }
  assert.ok(llmForm(b).includes('title="Kind is immutable; delete + recreate to change"'));
  assert.ok(llmForm(b).includes('placeholder="fast, coding…"'));
  assert.ok(budgetGroup(b).includes('title="Free-text label grouping LLM entries that share a billing account / plan"'));
  assert.ok(outputModes(b).includes('>(default)</option>'));
  const msgs = (await pullMessages(b, PULL_TASKS)).map(m => m.msg);
  assert.deepEqual(msgs, ['🔽 Pulling m1 on n1 (50%)', '✅ Pulled m1 on n1', '❌ Pull failed m1: disk full', '❌ Pull failed m1: unknown']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the pull progress messages come from the bundle with their arguments in order', async () => {
  const seen = await pullMessages(pseudo(), PULL_TASKS);
  assert.deepEqual(seen.map(m => m.type), ['info', 'success', 'error', 'error']);
  assert.equal(seen[0].msg, '⟦poll_pull_task_pulling⟧ %1$s %2$s %3$s'.replace('%1$s', 'm1').replace('%2$s', 'n1').replace('%3$s', '50'));
  assert.equal(seen[1].msg, '⟦poll_pull_task_pulled⟧ m1 n1');
  assert.equal(seen[2].msg, '⟦poll_pull_task_pull_failed⟧ m1 disk full');
  assert.equal(seen[3].msg, '⟦poll_pull_task_pull_failed⟧ m1 ⟦poll_pull_task_unknown⟧');
  for (const m of await pullMessages(emptyBundle(), PULL_TASKS)) {
    assert.ok(!/Pulling|Pulled|Pull failed|unknown/.test(m.msg), 'English left in ' + m.msg);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a pull poll with no task answers nothing and a finished pull refreshes the node model list', async () => {
  const sb = boot(pseudo());
  const writes = [];
  const refreshed = [];
  const alerts = [];
  sb.window._activePullTasks = new Proxy({}, { set(o, k, v) { writes.push(k); o[k] = v; return true; } });
  sb.pushToAlertDock = (msg) => { alerts.push(msg); };
  sb.refreshOllamaModelsList = (node) => { refreshed.push(node); };
  sb.apiFetch = () => Promise.resolve(null);
  sb.pollPullTask('id9');
  await flushAsync();
  assert.deepEqual(writes.slice(), []);
  assert.deepEqual(alerts.slice(), []);
  sb.apiFetch = () => Promise.resolve({ status: 'done', model: 'm1', node_name: 'node-one' });
  sb.pollPullTask('id9');
  await flushAsync();
  assert.deepEqual(refreshed.slice(), ['node-one']);
  assert.equal(alerts.length, 1);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the drained node line reads its text from the bundle only', async () => {
  for (const [name, b, want] of [['pseudo', pseudo(), '⟦compute_drain_held⟧ 3'], ['empty', emptyBundle(), '']]) {
    const held = { textContent: 'unset', style: {} };
    const panel = makeStubElement();
    const sb = boot(b, { computeNodesPanel: panel, 'drainHeld-node-two': held });
    sb.apiFetch = (u) => Promise.resolve(/health/.test(u) ? { held_tasks: 3 } : { nodes: [NODE_TWO] });
    sb.loadComputeNodesPanel();
    await flushAsync();
    assert.equal(held.textContent, want, name);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the real German bundle three texts per kind are German in the right order', async () => {
  const de = bundle('de');
  const nodes = await nodesPanel(de);
  assert.ok(nodes.includes('aria-label="node-one bearbeiten"'), 'German edit label');
  assert.ok(nodes.includes('aria-label="Ausladung von node-two aufheben"'), 'German undrain label');
  assert.ok(nodes.includes('Kapazität=2'), 'German capacity text');
  const form = nodeForm(de);
  assert.ok(form.includes('gone-peer (aktuell angebunden)') && form.includes('peer-a (Form A)'), 'German node form options');
  assert.ok(form.includes('placeholder="Architektur"') && form.includes('placeholder="GPU-Hersteller"'), 'German hardware placeholders');
  const msgs = (await pullMessages(de, PULL_TASKS)).map(m => m.msg);
  assert.deepEqual(msgs, ['🔽 m1 wird auf n1 geladen (50%)', '✅ m1 auf n1 geladen', '❌ Laden von m1 fehlgeschlagen: disk full', '❌ Laden von m1 fehlgeschlagen: unbekannt']);
  const ja = (await pullMessages(bundle('ja'), PULL_TASKS)).map(m => m.msg);
  assert.equal(ja[0], '🔽 n1 で m1 を取得中（50%）', 'Japanese puts the node before the model');
  assert.ok(outputModes(de).includes('>(Standard)</option>'));
  assert.ok(llmForm(de).includes('title="Die Art ist unveränderlich; zum Ändern löschen und neu anlegen"'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the functions of this card that hold no text keep their behaviour', () => {
  const sb = boot(pseudo(), { fe_llm_compute_nodes: { selectedOptions: [] } });
  const sel = makeStubElement();
  const fallback = { style: { display: '' } };
  sb.populateModelSelect(sel, ['m1', 'm<2'], fallback);
  assert.equal(sel.innerHTML, '<option value="m1">m1</option><option value="m&lt;2">m&lt;2</option>');
  assert.equal(fallback.style.display, 'none');
  assert.equal(sb.computeDetailSkipRedraw({ verifier_slots: 2 }, { value: '3' }, false), true);
  assert.equal(sb.computeDetailSkipRedraw({ verifier_slots: 2 }, { value: '2' }, false), false);
  assert.equal(sb.computeDetailSkipRedraw({}, null, true), false);
  const cell = sb._llmModelRateCell({ input_per_1k: 0.5 });
  assert.ok(cell.includes('<td') && cell.includes('data-rate='));
  const out = sb.collectLLMForm({ name: 'llm-one', api_key_ref_present: true });
  assert.equal(out.name, 'llm-one');
  assert.equal(out.compute_nodes.length, 0);
});
