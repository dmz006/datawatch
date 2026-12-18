const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const BUNDLES = Object.fromEntries(LOCALES.map(l => [l, JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'))]));
const EN = BUNDLES.en;

const LABELS = [
 ["dw","session.log_level","settings_session_log_level_label","Log level"],
 ["dw","server.auto_restart_on_config","settings_server_auto_restart_on_config_label","Auto-restart on config save"],
 ["dw","session.llm_backend","settings_session_llm_backend_label","Default LLM backend"],
 ["autoupdate","update.enabled","server_enabled_label","Enabled"],
 ["autoupdate","update.schedule","settings_update_schedule_label","Schedule"],
 ["autoupdate","update.time_of_day","settings_update_time_of_day_label","Time of day (HH:MM)"],
 ["sess","session.max_sessions","settings_session_max_sessions_label","Max concurrent sessions"],
 ["sess","session.input_idle_timeout","settings_session_input_idle_timeout_label","Input idle timeout (sec)"],
 ["sess","session.tail_lines","settings_session_tail_lines_label","Tail lines"],
 ["sess","session.alert_context_lines","settings_session_alert_context_lines_label","Alert context lines"],
 ["sess","session.default_project_dir","settings_session_default_project_dir_label","Default project dir"],
 ["sess","session.root_path","settings_session_root_path_label","File browser root path"],
 ["sess","session.console_cols","settings_session_console_cols_label","Default console width (cols)"],
 ["sess","session.console_rows","settings_session_console_rows_label","Default console height (rows)"],
 ["sess","server.recent_session_minutes","settings_server_recent_session_minutes_label","Recent session visibility (min)"],
 ["sess","session.auto_git_init","new_session_auto_git_init","Auto git init"],
 ["sess","session.auto_git_commit","new_session_auto_git_commit","Auto git commit"],
 ["sess","session.kill_sessions_on_exit","settings_session_kill_sessions_on_exit_label","Kill sessions on exit"],
 ["sess","session.mcp_max_retries","settings_session_mcp_max_retries_label","MCP auto-retry limit"],
 ["sess","server.suppress_active_toasts","settings_server_suppress_active_toasts_label","Suppress toasts for active session"],
 ["summarizer","session.summarizer.model","settings_session_summarizer_model_label","Summarizer model"],
 ["pipeline","pipeline.max_parallel","settings_pipeline_max_parallel_label","Max parallel tasks (0 = default 3)"],
 ["pipeline","pipeline.default_backend","settings_pipeline_default_backend_label","Default backend (empty = session default)"],
 ["results","results.schedule_history_limit","settings_results_schedule_history_limit_label","Results kept per schedule (min 1, default 20)"],
 ["autonomous","autonomous.enabled","settings_autonomous_enabled_label","Enable autonomous loop"],
 ["autonomous","autonomous.poll_interval_seconds","settings_autonomous_poll_interval_seconds_label","Poll interval (sec)"],
 ["autonomous","autonomous.planning_backend","settings_autonomous_planning_backend_label","Planning backend"],
 ["autonomous","autonomous.planning_model","settings_autonomous_planning_model_label","Planning model"],
 ["autonomous","autonomous.planning_timeout_seconds","settings_autonomous_planning_timeout_seconds_label","Planning timeout (sec, 0=effort default)"],
 ["autonomous","autonomous.verification_backend","task_routing_col_verification_backend","Verification backend"],
 ["autonomous","autonomous.verification_model","task_routing_col_verification_model","Verification model"],
 ["autonomous","autonomous.verification_backends","settings_autonomous_verification_backends_label","Verification backends (load-balance, comma-separated)"],
 ["autonomous","autonomous.security_scan","settings_autonomous_security_scan_label","Run security scan before commit"],
 ["autonomous","autonomous.security_scan_extensions","settings_autonomous_security_scan_extensions_label","Security scan extensions (default .py, .pyw)"],
 ["autonomous","autonomous.max_recursion_depth","settings_autonomous_max_recursion_depth_label","Max recursion depth (0 disables spawn-automaton)"],
 ["autonomous","autonomous.per_task_guardrails","settings_autonomous_per_task_guardrails_label","Per-task guardrails"],
 ["autonomous","autonomous.per_story_guardrails","settings_autonomous_per_story_guardrails_label","Per-story guardrails"],
 ["autonomous","autonomous.per_prd_guardrails","settings_autonomous_per_prd_guardrails_label","Automaton completion guardrails"],
 ["autonomous","autonomous.notify.forwarding.peer_events","settings_autonomous_notify_forwarding_peer_events_label","Read a peer's lifecycle events (peer event subscriber)"],
 ["autonomous","autonomous.infra_retry_escalate_after","settings_autonomous_infra_retry_escalate_after_label","Infra retry: same-config attempts before escalating"],
 ["autonomous","autonomous.content_auto_fix_enabled","settings_autonomous_content_auto_fix_enabled_label","Content auto-fix enabled"],
 ["autonomous","autonomous.auto_fix_skip_approval","settings_autonomous_auto_fix_skip_approval_label","Auto-fix work skips approval"],
 ["autonomous","autonomous.per_story_approval","settings_autonomous_per_story_approval_label","Per-story approval gate (each story needs explicit approve)"],
 ["autonomous","autonomous.continue_on_story_failure","settings_autonomous_continue_on_story_failure_label","Continue past a failed story instead of halting (default: halt)"],
 ["orchestrator","orchestrator.enabled","settings_orchestrator_enabled_label","Enable Automata-DAG orchestrator"],
 ["orchestrator","orchestrator.guardrail_backend","settings_orchestrator_guardrail_backend_label","Guardrail backend"],
 ["orchestrator","orchestrator.guardrail_model","settings_orchestrator_guardrail_model_label","Guardrail model"],
 ["orchestrator","orchestrator.guardrail_timeout_ms","settings_orchestrator_guardrail_timeout_ms_label","Guardrail timeout (ms)"],
 ["plugins","plugins.enabled","settings_plugins_enabled_label","Enable subprocess plugin framework"],
 ["plugins","plugins.dir","settings_plugins_dir_label","Plugin discovery directory"],
 ["plugins","plugins.timeout_ms","settings_plugins_timeout_ms_label","Invocation timeout (ms)"],
 ["whisper","whisper.enabled","settings_whisper_enabled_label","Enable voice transcription"],
 ["whisper","whisper.backend","settings_whisper_backend_label","Backend — openai / ollama / openwebui reuse the endpoint + API key already configured for that LLM backend"],
 ["whisper","whisper.model","settings_whisper_model_label","Model (tiny/base/small/medium/large; or remote model name)"],
 ["whisper","whisper.language","settings_whisper_language_label","Language — tracks PWA language (Settings → About). Override via CLI/YAML if needed."],
 ["whisper","whisper.venv_path","settings_whisper_venv_path_label","Python venv path (local whisper only)"],
 ["whisper","whisper.timeout_seconds","settings_whisper_timeout_seconds_label","Transcription deadline per request (sec; 0=automatic, otherwise 30 or more)"],
 ["whisper","whisper.chunk_seconds","settings_whisper_chunk_seconds_label","Longest audio slice per local whisper run (sec; 0=no chunking, otherwise 30 or more)"],
 ["whisper","whisper.test_button","settings_whisper_test_button_label","Test transcription endpoint"],
 ["sess","session.schedule_settle_ms","settings_session_schedule_settle_ms_label","Scheduled command settle (ms)"],
 ["autonomous","autonomous.auto_approve_children","settings_autonomous_auto_approve_children_label","Auto-approve spawned child Automata"],
 ["autonomous","autonomous.retry_ceiling_total","settings_autonomous_retry_ceiling_total_label","Retry ceiling (total, per Automaton)"],
 ["orchestrator","orchestrator.max_parallel_prds","settings_orchestrator_max_parallel_prds_label","Max parallel Automata"]
];
const REUSED = ['server_enabled_label', 'new_session_auto_git_init', 'new_session_auto_git_commit', 'task_routing_col_verification_backend', 'task_routing_col_verification_model'];
const SAME_AS_ENGLISH = {
  'es:new_session_auto_git_init': 'git init is a command word',
  'fr:new_session_auto_git_init': 'git init is a command word',
  'es:new_session_auto_git_commit': 'git commit is a command word',
  'fr:new_session_auto_git_commit': 'git commit is a command word',
};

const ROW_MARK = { 'whisper.test_button': 'testWhisperBackend' };
const SECTION_IDS = [...new Set(LABELS.map(l => l[0]))];
const GENERAL_CFG = { session: { max_sessions: 4, log_level: 'info' }, whisper: { enabled: false, backend: 'whisper' }, autonomous: {}, orchestrator: {}, plugins: {}, update: {}, pipeline: {}, results: {} };

function makePanel() {
  return { innerHTML: '', style: {}, dataset: {}, children: [], childNodes: [], classList: { add() {}, remove() {}, contains: () => false },
    appendChild() {}, removeChild() {}, remove() {}, setAttribute() {}, addEventListener() {}, removeEventListener() {}, getContext: () => null };
}

function makeApp(bundle) {
  const panels = Object.fromEntries(SECTION_IDS.map(id => ['gcfg_' + id, makePanel()]));
  const sb = buildSandbox({ byId: panels });
  sb.fetch = (url) => {
    const body = url === '/api/config' ? GENERAL_CFG : (url === '/api/llms' ? { llms: [] } : (url === '/api/interfaces' ? [] : {}));
    return Promise.resolve({ ok: true, status: 200, statusText: '200', json: () => Promise.resolve(body), text: () => Promise.resolve(JSON.stringify(body)) });
  };
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb._i18n.bundle = bundle;
  sb._i18n.fallback = {};
  return { sb, panels };
}

async function drawn(bundle) {
  const { sb, panels } = makeApp(bundle);
  sb.loadGeneralConfig();
  await flushAsync();
  await flushAsync();
  return Object.fromEntries(Object.entries(panels).map(([id, p]) => [id.replace('gcfg_', ''), String(p.innerHTML)]));
}

const pseudo = () => Object.fromEntries(Object.entries(EN).map(([k, v]) => [k, '⟦' + k + '⟧']));
const rowOf = (html, marker) => {
  const at = html.indexOf(marker);
  const next = html.indexOf('settings-label', at + marker.length);
  return html.slice(at, next === -1 ? html.length : next);
};

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('bundle parity: every general settings label key is in five bundles with the old English as the English value', () => {
  assert.equal(LABELS.length, 63);
  for (const [, , key, old] of LABELS) {
    for (const l of LOCALES) assert.equal(typeof BUNDLES[l][key], 'string', `${l} lacks ${key}`);
    for (const l of LOCALES) assert.ok(BUNDLES[l][key].trim().length > 0, `${l}:${key} is empty`);
    assert.equal(EN[key], old, `en:${key} is not the old label`);
    for (const l of ['de', 'es', 'fr', 'ja']) {
      if (BUNDLES[l][key] === EN[key]) assert.ok(SAME_AS_ENGLISH[l + ':' + key], `${l}:${key} is English: "${EN[key]}"`);
    }
  }
  for (const l of LOCALES) {
    for (const [, , key] of LABELS) assert.ok(!/PRD|B30/.test(BUNDLES[l][key]), `${l}:${key} names PRD or a tracker id: "${BUNDLES[l][key]}"`);
  }
  const fresh = LABELS.filter(l => !REUSED.includes(l[2]));
  assert.equal(fresh.length, 58);
  assert.equal(new Set(LABELS.map(l => l[2])).size, 63);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('no English left: with a marker bundle every converted settings label is drawn as its marker and none as the old English', async () => {
  const html = await drawn(pseudo());
  for (const [sec, field, key, old] of LABELS) {
    const h = html[sec];
    assert.ok(h.length > 0, `section ${sec} drew nothing`);
    assert.ok(h.includes('⟦' + key + '⟧'), `${sec}/${field}: marker of ${key} is not drawn`);
    assert.ok(rowOf(h, '⟦' + key + '⟧').includes(ROW_MARK[field] || field), `${sec}/${field}: the label ${key} sits on another field's row`);
    assert.ok(!h.includes('>' + old + '<') && !h.includes(old + '<'), `${sec}/${field}: old English "${old}" is still drawn`);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('no English fallback: with an empty bundle none of the old English labels is drawn', async () => {
  const html = await drawn({});
  for (const [sec, field, , old] of LABELS) {
    const h = html[sec];
    assert.ok(h.length > 0, `section ${sec} drew nothing`);
    assert.ok(!h.includes(old), `${sec}/${field}: old English "${old}" is drawn from a fallback`);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('one real language: the German bundle draws German labels for a toggle, a number, a text and a read-only field', async () => {
  const html = await drawn(BUNDLES.de);
  const want = [
    ['dw', 'Log-Level'],
    ['autoupdate', 'Tageszeit (HH:MM)'],
    ['sess', 'Maximal gleichzeitige Sitzungen'],
    ['autonomous', 'Autonome Schleife aktivieren'],
    ['whisper', 'Sprache — folgt der PWA-Sprache (Einstellungen → Info). Bei Bedarf per CLI/YAML überschreiben.'],
    ['plugins', 'Zeitlimit für den Aufruf (ms)'],
    ['orchestrator', 'Maximal parallele Automaten'],
    ['autonomous', 'Erzeugte untergeordnete Automaten automatisch genehmigen'],
    ['autonomous', 'Obergrenze für Wiederholungen (gesamt, pro Automat)'],
    ['sess', 'Beruhigungszeit geplanter Befehle (ms)'],
  ];
  for (const [sec, text] of want) assert.ok(html[sec].includes(text), `${sec}: German "${text}" is not drawn`);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every language: the four non-English bundles draw their own label for every converted field', async () => {
  for (const l of ['de', 'es', 'fr', 'ja']) {
    const html = await drawn(BUNDLES[l]);
    for (const [sec, field, key] of LABELS) {
      const text = BUNDLES[l][key].replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/'/g, '&#39;').replace(/"/g, '&quot;');
      assert.ok(html[sec].includes(text), `${l}: ${sec}/${field}: "${BUNDLES[l][key]}" is not drawn`);
    }
  }
});
