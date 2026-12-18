// TS-889, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const LABELS = [
  ['session.log_level', 'settings_session_log_level_label', "Log level"],
  ['server.auto_restart_on_config', 'settings_server_auto_restart_on_config_label', "Auto-restart on config save"],
  ['session.llm_backend', 'settings_session_llm_backend_label', "Default LLM backend"],
  ['update.enabled', 'server_enabled_label', "Enabled"],
  ['update.schedule', 'settings_update_schedule_label', "Schedule"],
  ['update.time_of_day', 'settings_update_time_of_day_label', "Time of day (HH:MM)"],
  ['session.max_sessions', 'settings_session_max_sessions_label', "Max concurrent sessions"],
  ['session.input_idle_timeout', 'settings_session_input_idle_timeout_label', "Input idle timeout (sec)"],
  ['session.tail_lines', 'settings_session_tail_lines_label', "Tail lines"],
  ['session.alert_context_lines', 'settings_session_alert_context_lines_label', "Alert context lines"],
  ['session.default_project_dir', 'settings_session_default_project_dir_label', "Default project dir"],
  ['session.root_path', 'settings_session_root_path_label', "File browser root path"],
  ['session.console_cols', 'settings_session_console_cols_label', "Default console width (cols)"],
  ['session.console_rows', 'settings_session_console_rows_label', "Default console height (rows)"],
  ['server.recent_session_minutes', 'settings_server_recent_session_minutes_label', "Recent session visibility (min)"],
  ['session.auto_git_init', 'new_session_auto_git_init', "Auto git init"],
  ['session.auto_git_commit', 'new_session_auto_git_commit', "Auto git commit"],
  ['session.kill_sessions_on_exit', 'settings_session_kill_sessions_on_exit_label', "Kill sessions on exit"],
  ['session.mcp_max_retries', 'settings_session_mcp_max_retries_label', "MCP auto-retry limit"],
  ['server.suppress_active_toasts', 'settings_server_suppress_active_toasts_label', "Suppress toasts for active session"],
  ['session.summarizer.model', 'settings_session_summarizer_model_label', "Summarizer model"],
  ['pipeline.max_parallel', 'settings_pipeline_max_parallel_label', "Max parallel tasks (0 = default 3)"],
  ['pipeline.default_backend', 'settings_pipeline_default_backend_label', "Default backend (empty = session default)"],
  ['results.schedule_history_limit', 'settings_results_schedule_history_limit_label', "Results kept per schedule (min 1, default 20)"],
  ['autonomous.enabled', 'settings_autonomous_enabled_label', "Enable autonomous loop"],
  ['autonomous.poll_interval_seconds', 'settings_autonomous_poll_interval_seconds_label', "Poll interval (sec)"],
  ['autonomous.planning_backend', 'settings_autonomous_planning_backend_label', "Planning backend"],
  ['autonomous.planning_model', 'settings_autonomous_planning_model_label', "Planning model"],
  ['autonomous.planning_timeout_seconds', 'settings_autonomous_planning_timeout_seconds_label', "Planning timeout (sec, 0=effort default)"],
  ['autonomous.verification_backend', 'task_routing_col_verification_backend', "Verification backend"],
  ['autonomous.verification_model', 'task_routing_col_verification_model', "Verification model"],
  ['autonomous.verification_backends', 'settings_autonomous_verification_backends_label', "Verification backends (load-balance, comma-separated)"],
  ['autonomous.security_scan', 'settings_autonomous_security_scan_label', "Run security scan before commit"],
  ['autonomous.security_scan_extensions', 'settings_autonomous_security_scan_extensions_label', "Security scan extensions (default .py, .pyw)"],
  ['autonomous.max_recursion_depth', 'settings_autonomous_max_recursion_depth_label', "Max recursion depth (0 disables spawn-automaton)"],
  ['autonomous.per_task_guardrails', 'settings_autonomous_per_task_guardrails_label', "Per-task guardrails"],
  ['autonomous.per_story_guardrails', 'settings_autonomous_per_story_guardrails_label', "Per-story guardrails"],
  ['autonomous.per_prd_guardrails', 'settings_autonomous_per_prd_guardrails_label', "Automaton completion guardrails"],
  ['autonomous.notify.forwarding.peer_events', 'settings_autonomous_notify_forwarding_peer_events_label', "Read a peer\'s lifecycle events (peer event subscriber)"],
  ['autonomous.infra_retry_escalate_after', 'settings_autonomous_infra_retry_escalate_after_label', "Infra retry: same-config attempts before escalating"],
  ['autonomous.content_auto_fix_enabled', 'settings_autonomous_content_auto_fix_enabled_label', "Content auto-fix enabled"],
  ['autonomous.auto_fix_skip_approval', 'settings_autonomous_auto_fix_skip_approval_label', "Auto-fix work skips approval"],
  ['autonomous.per_story_approval', 'settings_autonomous_per_story_approval_label', "Per-story approval gate (each story needs explicit approve)"],
  ['autonomous.continue_on_story_failure', 'settings_autonomous_continue_on_story_failure_label', "Continue past a failed story instead of halting (default: halt)"],
  ['orchestrator.enabled', 'settings_orchestrator_enabled_label', "Enable Automata-DAG orchestrator"],
  ['orchestrator.guardrail_backend', 'settings_orchestrator_guardrail_backend_label', "Guardrail backend"],
  ['orchestrator.guardrail_model', 'settings_orchestrator_guardrail_model_label', "Guardrail model"],
  ['orchestrator.guardrail_timeout_ms', 'settings_orchestrator_guardrail_timeout_ms_label', "Guardrail timeout (ms)"],
  ['plugins.enabled', 'settings_plugins_enabled_label', "Enable subprocess plugin framework"],
  ['plugins.dir', 'settings_plugins_dir_label', "Plugin discovery directory"],
  ['plugins.timeout_ms', 'settings_plugins_timeout_ms_label', "Invocation timeout (ms)"],
  ['whisper.enabled', 'settings_whisper_enabled_label', "Enable voice transcription"],
  ['whisper.backend', 'settings_whisper_backend_label', "Backend — openai / ollama / openwebui reuse the endpoint + API key already configured for that LLM backend"],
  ['whisper.model', 'settings_whisper_model_label', "Model (tiny/base/small/medium/large; or remote model name)"],
  ['whisper.language', 'settings_whisper_language_label', "Language — tracks PWA language (Settings → About). Override via CLI/YAML if needed."],
  ['whisper.venv_path', 'settings_whisper_venv_path_label', "Python venv path (local whisper only)"],
  ['whisper.timeout_seconds', 'settings_whisper_timeout_seconds_label', "Transcription deadline per request (sec; 0=automatic, otherwise 30 or more)"],
  ['whisper.chunk_seconds', 'settings_whisper_chunk_seconds_label', "Longest audio slice per local whisper run (sec; 0=no chunking, otherwise 30 or more)"],
  ['whisper.test_button', 'settings_whisper_test_button_label', "Test transcription endpoint"],
  ['session.schedule_settle_ms', 'settings_session_schedule_settle_ms_label', "Scheduled command settle (ms)"],
  ['autonomous.auto_approve_children', 'settings_autonomous_auto_approve_children_label', "Auto-approve spawned child Automata"],
  ['autonomous.retry_ceiling_total', 'settings_autonomous_retry_ceiling_total_label', "Retry ceiling (total, per Automaton)"],
  ['orchestrator.max_parallel_prds', 'settings_orchestrator_max_parallel_prds_label', "Max parallel Automata"],
];

const norm = (v) => String(v).replace(/\s+/g, ' ').trim();

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  for (const [field, key, old] of LABELS) {
    if (typeof de[key] !== 'string' || de[key] === '') { bad.push(`${field}: ${key} is missing from the German bundle`); continue; }
    if (en[key] !== old) bad.push(`${field}: the English value of ${key} is "${en[key]}", want "${old}"`);
    if (de[key] === en[key]) bad.push(`${field}: the German value of ${key} is the English text "${en[key]}"`);
    if (/PRD|B30/.test(en[key]) || /PRD|B30/.test(de[key])) bad.push(`${field}: ${key} names PRD or a tracker id`);
  }

  const ACTIONS = { 'whisper.test_button': 'testWhisperBackend' };
  const rowsOf = (fields) => page.evaluate((fs) => {
    const rows = [...document.querySelectorAll('.settings-row')];
    const out = {};
    for (const [field, action] of fs) {
      out[field] = rows.filter((r) => {
        const h = r.outerHTML;
        return h.includes("'" + field + "'") || h.includes('"' + field + '"') || (action && h.includes(action + "'"));
      }).map((r) => {
        const el = r.querySelector('.settings-label');
        if (!el) return null;
        const c = el.cloneNode(true);
        c.querySelectorAll('a, button, svg').forEach((n) => n.remove());
        return c.textContent;
      }).filter((x) => x !== null);
    }
    return out;
  }, fields);
  const fields = LABELS.map(([field]) => [field, ACTIONS[field] || '']);
  const drawn = {};
  await navigateTo(page, 'settings');
  await page.waitForSelector('#settingsTabs, [data-settings-tab], .settings-tabs', { state: 'attached', timeout: 15000 }).catch(() => {});
  for (const tab of ['general', 'plugins', 'comms', 'compute', 'automata']) {
    await page.evaluate((t) => window.switchSettingsTab(t), tab);
    for (let i = 0; i < 12; i++) {
      await page.waitForTimeout(500);
      const got = await rowsOf(fields);
      for (const [field, labels] of Object.entries(got)) if (labels.length) drawn[field] = labels.map(norm);
      if (LABELS.every(([field, key]) => (drawn[field] || []).includes(norm(de[key] || '')))) break;
    }
    if (tab === 'general') await screenshot(page, '01-general-settings-de');
  }
  await screenshot(page, '02-settings-de');

  const missing = [];
  for (const [field, key, old] of LABELS) {
    const want = norm(de[key] || '');
    const labels = drawn[field] || [];
    if (!labels.includes(want)) { missing.push(key); bad.push(`${field}: the German label "${want}" (${key}) is not the whole text of its row label; the row labels are ${JSON.stringify(labels)}`); }
    if (labels.includes(norm(old))) bad.push(`${field}: the English label "${old}" is still the label of its row`);
  }

  await saveLog('general-settings-labels-de', JSON.stringify({ labels: LABELS.length, drawn: Object.keys(drawn).length, missing }, null, 2));
  if (bad.length) throw new Error(`general settings labels still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-889 ok: ${LABELS.length} general settings labels show the whole German text, none the old English`);
});
