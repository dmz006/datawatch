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
  ["council_save_cfg_retention_must_be_0", "retention must be >= 0"],
  ["council_save_cfg_saved", "✓ saved"],
  ["council_run_council_done_rounds", "Council done — %1$s rounds"],
  ["council_run_council_start_failed", "Council start failed"],
  ["council_open_live_watch_personas", "%1$s personas"],
  ["council_open_live_watch_connected", "● connected"],
  ["council_open_live_watch_run_started", "▶ run started — mode=%1$s, personas=%2$s, max_parallel=%3$s"],
  ["council_open_live_watch_round_started", "── round %1$s ──"],
  ["council_open_live_watch_persona_responding", "  ⏳ %1$s responding..."],
  ["council_open_live_watch_persona_error", "  ✗ %1$s ERROR: %2$s"],
  ["council_open_live_watch_round_completed", "── round %1$s done ──"],
  ["council_open_live_watch_synthesizing", "◆ synthesizing..."],
  ["council_open_live_watch_run_completed", "✅ run completed"],
  ["council_open_live_watch_run_cancelled", "✕ run cancelled"],
  ["council_open_live_watch_consensus", "CONSENSUS"],
  ["council_open_live_watch_dissent", "DISSENT"],
  ["council_open_live_watch_sse_connection_lost", "⚠ SSE connection lost (will not auto-reconnect; refresh to re-subscribe)"],
  ["council_open_live_watch_sse_not_supported", "⚠ SSE not supported in this browser: %1$s"],
  ["council_cancel_run_cancel_council_run", "Cancel council run %1$s?"],
  ["council_cancel_run_cancel_requested", "Cancel requested"],
  ["council_view_run_round", "Round %1$s"],
  ["council_open_personas_view_remove_persona", "Remove persona"],
  ["council_open_personas_view_no_personas_loaded", "no personas loaded"],
  ["council_open_personas_view_default_ollama_if_configured", "(default — ollama if configured)"],
  ["council_open_personas_view_role_one_line_summary", "role (one-line summary)"],
  ["council_open_personas_view_system_prompt_full_directive", "system_prompt (full directive)"],
  ["council_open_personas_view_name_placeholder", "e.g. cost-watcher"],
  ["council_open_personas_view_role_placeholder", "e.g. Cost / budget impact"],
  ["council_open_personas_view_prompt_placeholder", "You are a ... For the proposal, ..."],
  ["council_edit_persona_persona_not_found", "persona not found: %1$s"],
  ["council_edit_persona_edit_failed", "edit failed"],
  ["council_edit_persona_save_persona_updated", "✓ Persona updated"],
  ["council_reinterview_persona_confirm", "Re-interview will rewrite \"%1$s\" via the LLM wizard. The current prompt will be replaced after you save. Continue?"],
  ["council_reinterview_persona_start_failed", "Re-interview start failed"],
  ["council_reinterview_persona_lookup_failed", "Re-interview lookup failed"],
  ["council_remove_persona_confirm", "Remove persona \"%1$s\"? Deletes the YAML and prevents daemon restart from recreating it."],
  ["council_remove_persona_removed", "Removed persona \"%1$s\""],
  ["council_wizard_start_persona_name_required", "Persona name required before launching AI-assist"],
  ["council_wizard_start_ai_assist_start_failed", "AI-assist start failed"],
  ["council_wizard_steps_q_focus", "What's their focus area / domain expertise?"],
  ["council_wizard_steps_ph_focus", "e.g. k8s networking, PII regulations, perf budgets"],
  ["council_wizard_steps_q_stance", "What stance do they take in debate?"],
  ["council_wizard_steps_ph_stance", "e.g. challenger, advocate, skeptic, pragmatic"],
  ["council_wizard_steps_q_tone", "What's their tone?"],
  ["council_wizard_steps_ph_tone", "e.g. blunt and concise; formal but warm; SRE-style dry humor"],
  ["council_wizard_steps_q_anti_patterns", "What should they push back on most?"],
  ["council_wizard_steps_ph_anti_patterns", "e.g. complexity creep, weak auth boundaries, unbounded queues"],
  ["council_wizard_steps_q_examples", "What kinds of proposals would they engage with?"],
  ["council_wizard_steps_ph_examples", "e.g. caching layers, auth-flow rewrites, retention policies"],
  ["render_council_wizard_step_question_of", "Question %1$s of %2$s"],
  ["council_wizard_refine_answer_type_instruction", "Type a refine instruction first"],
  ["council_wizard_refine_answer_asking_the_llm", "⏳ asking the LLM…"],
  ["council_wizard_refine_answer_no_response", "(no response)"],
  ["council_wizard_refine_answer_refine_failed", "Refine failed"],
  ["council_wizard_kick_draft_asking_the_llm_to_draft", "⏳ Asking the LLM to draft your persona…"],
  ["council_wizard_kick_draft_this_can_take", "This can take 5–60 seconds depending on backend."],
  ["council_wizard_kick_draft_persona_draft_failed", "Persona draft failed"],
  ["render_council_wizard_tune_tags", "tags:"],
  ["render_council_wizard_tune_title_tune_save", "%1$s — tune & save"],
  ["council_wizard_save_persona_saved", "✓ Persona saved"],
  ["council_add_persona_from_form_name_system_prompt_required", "name + system_prompt required"],
  ["council_add_persona_from_form_added_persona", "Added persona \"%1$s\""]
];

const REUSED_KEYS = [
  "automata_status_cancelled",
  "automata_status_completed",
  "btn_close",
  "common_cancel_failed",
  "common_save_failed",
  "council_ai_backend",
  "council_ai_hint",
  "council_btn_detail",
  "council_btn_run",
  "council_cancel_btn",
  "council_cfg_backends_error",
  "council_cfg_backends_label",
  "council_cfg_backends_none",
  "council_cfg_firehose_label",
  "council_cfg_llm_ref_label",
  "council_cfg_max_parallel_label",
  "council_cfg_retention_hint",
  "council_cfg_retention_label",
  "council_cfg_save_btn",
  "council_cfg_section",
  "council_consensus",
  "council_dissent",
  "council_intro",
  "council_mode_debate",
  "council_mode_quick",
  "council_no_rounds",
  "council_note_label",
  "council_persona_add_btn",
  "council_persona_add_title",
  "council_persona_backend_default",
  "council_persona_backend_label",
  "council_persona_edit_btn",
  "council_persona_edit_btn_title",
  "council_persona_edit_intro",
  "council_persona_edit_title",
  "council_persona_model_label",
  "council_persona_reinterview_btn",
  "council_persona_reinterview_btn_title",
  "council_personas_count",
  "council_personas_modal_hint",
  "council_personas_modal_title",
  "council_personas_view_btn",
  "council_personas_view_title",
  "council_proposal_ph",
  "council_proposal_required",
  "council_recent",
  "council_rendering",
  "council_rounds_count",
  "council_running",
  "council_status_running",
  "council_wizard_back_btn",
  "council_wizard_btn_title",
  "council_wizard_cancel_btn",
  "council_wizard_chat_hint",
  "council_wizard_done_btn",
  "council_wizard_next_btn",
  "council_wizard_refine_btn",
  "council_wizard_refine_ph",
  "council_wizard_save_btn",
  "council_wizard_title",
  "council_wizard_tune_btn",
  "council_wizard_tune_intro",
  "council_wizard_tune_ph"
];

const OLD_FALLBACKS = [
  "AI backend",
  "Add Persona",
  "Ask the LLM to help with this answer (e.g., \"give me 3 example phrasings\")",
  "Backend pool — LLMs available for per-persona assignment below",
  "Comm firehose — push every persona response to channels (default: milestones only)",
  "Council done — ",
  "Council personas",
  "Council started — watching live…",
  "Council subsystem config",
  "Debate (3 rounds)",
  "Drafted persona below. Edit directly OR ask the LLM to revise via the chat box.",
  "Edit any persona YAML directly at ~/.datawatch/council/personas/<name>.yaml. The Add form below writes a new YAML there. Removing a persona deletes its YAML AND records the name so daemon restarts don't recreate it; restore a default later via the CLI.",
  "Edit persona",
  "Edit prompt directly",
  "Edit the persona directly. Save replaces the current one with the same name.",
  "Failed to load LLM registry.",
  "LLM registry entry for debates (e.g. ollama)",
  "Launch the AI-assisted persona interview",
  "Live: GC ticker re-reads on next 24h sweep. Default 7.",
  "Multi-persona structured debate. Pick personas, type a proposal, and run.",
  "No LLM registry entries configured yet.",
  "No rounds recorded.",
  "Per-round persona concurrency (0 = serial, default 2)",
  "Persona interview",
  "Persona-wizard draft retention (days; 0 disables auto-GC)",
  "Proposal text required",
  "Proposal text...",
  "Quick (1 round)",
  "Re-run AI interview to rewrite this persona",
  "Recent Runs",
  "Refine via chat",
  "Run Council",
  "Save Persona",
  "Tip: type your answer, OR ask the LLM for help by clicking 💬 Refine below.",
  "Type the prompt manually below, use 🎤, OR pick a backend and click 🤖 for an AI-assisted interview.",
  "View / edit / add persona YAMLs at ~/.datawatch/council/personas/",
  "View / edit / add personas",
  "e.g. \"make it more skeptical\" / \"shorter\" / \"add an example about retries\"",
  "— council default —",
  "✨ Draft persona",
  "🤖 Re-interview"
];

const FALLBACKS = {
  "btn_close": "Close",
  "council_ai_backend": "AI backend",
  "council_ai_hint": "Type the prompt manually below, use 🎤, OR pick a backend and click 🤖 for an AI-assisted interview.",
  "council_btn_detail": "detail",
  "council_btn_run": "Run Council",
  "council_cancel_btn": "cancel",
  "council_cfg_backends_error": "Failed to load LLM registry.",
  "council_cfg_backends_label": "Backend pool — LLMs available for per-persona assignment below",
  "council_cfg_backends_none": "No LLM registry entries configured yet.",
  "council_cfg_firehose_label": "Comm firehose — push every persona response to channels (default: milestones only)",
  "council_cfg_llm_ref_label": "LLM registry entry for debates (e.g. ollama)",
  "council_cfg_max_parallel_label": "Per-round persona concurrency (0 = serial, default 2)",
  "council_cfg_retention_hint": "Live: GC ticker re-reads on next 24h sweep. Default 7.",
  "council_cfg_retention_label": "Persona-wizard draft retention (days; 0 disables auto-GC)",
  "council_cfg_save_btn": "Save",
  "council_cfg_section": "Council subsystem config",
  "council_consensus": "Consensus",
  "council_dissent": "Dissent",
  "council_intro": "Multi-persona structured debate. Pick personas, type a proposal, and run.",
  "council_mode_debate": "Debate (3 rounds)",
  "council_mode_quick": "Quick (1 round)",
  "council_no_rounds": "No rounds recorded.",
  "council_note_label": "Note",
  "council_persona_add_btn": "Add",
  "council_persona_add_title": "Add Persona",
  "council_persona_backend_default": "— council default —",
  "council_persona_backend_label": "Backend",
  "council_persona_edit_btn": "✎ Edit",
  "council_persona_edit_btn_title": "Edit prompt directly",
  "council_persona_edit_intro": "Edit the persona directly. Save replaces the current one with the same name.",
  "council_persona_edit_title": "Edit persona",
  "council_persona_model_label": "Model",
  "council_persona_reinterview_btn": "🤖 Re-interview",
  "council_persona_reinterview_btn_title": "Re-run AI interview to rewrite this persona",
  "council_personas_count": "personas",
  "council_personas_modal_hint": "Edit any persona YAML directly at ~/.datawatch/council/personas/<name>.yaml. The Add form below writes a new YAML there. Removing a persona deletes its YAML AND records the name so daemon restarts don't recreate it; restore a default later via the CLI.",
  "council_personas_modal_title": "Council personas",
  "council_personas_view_btn": "View / edit / add personas",
  "council_personas_view_title": "View / edit / add persona YAMLs at ~/.datawatch/council/personas/",
  "council_proposal_ph": "Proposal text...",
  "council_proposal_required": "Proposal text required",
  "council_recent": "Recent Runs",
  "council_rendering": "Rendering…",
  "council_rounds_count": "rounds",
  "council_running": "Council started — watching live…",
  "council_status_running": "running",
  "council_wizard_back_btn": "Back",
  "council_wizard_btn_title": "Launch the AI-assisted persona interview",
  "council_wizard_cancel_btn": "Cancel",
  "council_wizard_chat_hint": "Tip: type your answer, OR ask the LLM for help by clicking 💬 Refine below.",
  "council_wizard_done_btn": "✨ Draft persona",
  "council_wizard_next_btn": "Next →",
  "council_wizard_refine_btn": "Refine",
  "council_wizard_refine_ph": "Ask the LLM to help with this answer (e.g., \"give me 3 example phrasings\")",
  "council_wizard_save_btn": "Save Persona",
  "council_wizard_title": "Persona interview",
  "council_wizard_tune_btn": "Refine via chat",
  "council_wizard_tune_intro": "Drafted persona below. Edit directly OR ask the LLM to revise via the chat box.",
  "council_wizard_tune_ph": "e.g. \"make it more skeptical\" / \"shorter\" / \"add an example about retries\""
};

const MIN_DRAWN = {
  "automata_status_cancelled": 2,
  "automata_status_completed": 1,
  "btn_close": 2,
  "common_cancel_failed": 1,
  "common_save_failed": 3,
  "council_add_persona_from_form_added_persona": 1,
  "council_add_persona_from_form_name_system_prompt_required": 2,
  "council_ai_backend": 6,
  "council_ai_hint": 6,
  "council_btn_detail": 4,
  "council_btn_run": 4,
  "council_cancel_btn": 4,
  "council_cancel_run_cancel_council_run": 2,
  "council_cancel_run_cancel_requested": 1,
  "council_cfg_backends_error": 1,
  "council_cfg_backends_label": 4,
  "council_cfg_backends_none": 5,
  "council_cfg_firehose_label": 4,
  "council_cfg_llm_ref_label": 4,
  "council_cfg_max_parallel_label": 4,
  "council_cfg_retention_hint": 4,
  "council_cfg_retention_label": 4,
  "council_cfg_save_btn": 4,
  "council_cfg_section": 4,
  "council_consensus": 1,
  "council_dissent": 1,
  "council_edit_persona_edit_failed": 1,
  "council_edit_persona_persona_not_found": 2,
  "council_edit_persona_save_persona_updated": 1,
  "council_intro": 4,
  "council_mode_debate": 4,
  "council_mode_quick": 4,
  "council_no_rounds": 1,
  "council_note_label": 5,
  "council_open_live_watch_connected": 1,
  "council_open_live_watch_consensus": 1,
  "council_open_live_watch_dissent": 1,
  "council_open_live_watch_persona_error": 1,
  "council_open_live_watch_persona_responding": 1,
  "council_open_live_watch_personas": 4,
  "council_open_live_watch_round_completed": 1,
  "council_open_live_watch_round_started": 1,
  "council_open_live_watch_run_cancelled": 1,
  "council_open_live_watch_run_completed": 1,
  "council_open_live_watch_run_started": 1,
  "council_open_live_watch_sse_connection_lost": 1,
  "council_open_live_watch_sse_not_supported": 1,
  "council_open_live_watch_synthesizing": 1,
  "council_open_personas_view_default_ollama_if_configured": 6,
  "council_open_personas_view_name_placeholder": 6,
  "council_open_personas_view_no_personas_loaded": 1,
  "council_open_personas_view_prompt_placeholder": 6,
  "council_open_personas_view_remove_persona": 5,
  "council_open_personas_view_role_one_line_summary": 6,
  "council_open_personas_view_role_placeholder": 6,
  "council_open_personas_view_system_prompt_full_directive": 6,
  "council_persona_add_btn": 6,
  "council_persona_add_title": 6,
  "council_persona_backend_default": 1,
  "council_persona_backend_label": 1,
  "council_persona_edit_btn": 5,
  "council_persona_edit_btn_title": 5,
  "council_persona_edit_intro": 1,
  "council_persona_edit_title": 1,
  "council_persona_model_label": 1,
  "council_persona_reinterview_btn": 5,
  "council_persona_reinterview_btn_title": 5,
  "council_personas_count": 4,
  "council_personas_modal_hint": 6,
  "council_personas_modal_title": 6,
  "council_personas_view_btn": 4,
  "council_personas_view_title": 4,
  "council_proposal_ph": 4,
  "council_proposal_required": 1,
  "council_recent": 4,
  "council_reinterview_persona_confirm": 2,
  "council_reinterview_persona_lookup_failed": 1,
  "council_reinterview_persona_start_failed": 1,
  "council_remove_persona_confirm": 1,
  "council_remove_persona_removed": 1,
  "council_rendering": 6,
  "council_rounds_count": 4,
  "council_run_council_done_rounds": 1,
  "council_run_council_start_failed": 1,
  "council_running": 3,
  "council_save_cfg_retention_must_be_0": 2,
  "council_save_cfg_saved": 1,
  "council_status_running": 9,
  "council_view_run_round": 1,
  "council_wizard_back_btn": 7,
  "council_wizard_btn_title": 6,
  "council_wizard_cancel_btn": 10,
  "council_wizard_chat_hint": 7,
  "council_wizard_done_btn": 1,
  "council_wizard_kick_draft_asking_the_llm_to_draft": 2,
  "council_wizard_kick_draft_persona_draft_failed": 1,
  "council_wizard_kick_draft_this_can_take": 2,
  "council_wizard_next_btn": 6,
  "council_wizard_refine_answer_asking_the_llm": 2,
  "council_wizard_refine_answer_no_response": 1,
  "council_wizard_refine_answer_refine_failed": 2,
  "council_wizard_refine_answer_type_instruction": 2,
  "council_wizard_refine_btn": 7,
  "council_wizard_refine_ph": 7,
  "council_wizard_save_btn": 3,
  "council_wizard_save_persona_saved": 1,
  "council_wizard_start_ai_assist_start_failed": 1,
  "council_wizard_start_persona_name_required": 1,
  "council_wizard_steps_ph_anti_patterns": 1,
  "council_wizard_steps_ph_examples": 1,
  "council_wizard_steps_ph_focus": 3,
  "council_wizard_steps_ph_stance": 1,
  "council_wizard_steps_ph_tone": 1,
  "council_wizard_steps_q_anti_patterns": 1,
  "council_wizard_steps_q_examples": 1,
  "council_wizard_steps_q_focus": 3,
  "council_wizard_steps_q_stance": 1,
  "council_wizard_steps_q_tone": 1,
  "council_wizard_title": 11,
  "council_wizard_tune_btn": 2,
  "council_wizard_tune_intro": 2,
  "council_wizard_tune_ph": 2,
  "render_council_wizard_step_question_of": 7,
  "render_council_wizard_tune_tags": 2,
  "render_council_wizard_tune_title_tune_save": 2
};

const SAME_AS_ENGLISH = {
  es: {
    council_open_live_watch_personas: 'the same word as the existing council_personas_count',
    council_open_live_watch_persona_error: 'ERROR is also the Spanish word',
  },
  fr: {
    council_open_live_watch_personas: 'the same word as the existing council_personas_count',
    council_open_live_watch_consensus: 'CONSENSUS is also the French word',
  },
};

const REUSED_ENGLISH_IN_BUNDLE = {
  de: ['council_cfg_llm_ref_label', 'council_cfg_backends_label', 'council_cfg_max_parallel_label', 'council_cfg_firehose_label', 'council_cfg_backends_none', 'council_cfg_backends_error', 'council_persona_backend_default', 'council_persona_backend_label', 'council_persona_model_label'],
  es: ['council_cfg_llm_ref_label', 'council_cfg_backends_label', 'council_cfg_max_parallel_label', 'council_cfg_firehose_label', 'council_cfg_backends_none', 'council_cfg_backends_error', 'council_persona_backend_default', 'council_persona_backend_label', 'council_persona_model_label', 'council_personas_count'],
  fr: ['council_cfg_llm_ref_label', 'council_cfg_backends_label', 'council_cfg_max_parallel_label', 'council_cfg_firehose_label', 'council_cfg_backends_none', 'council_cfg_backends_error', 'council_persona_backend_default', 'council_persona_backend_label', 'council_persona_model_label', 'council_personas_count', 'council_note_label', 'council_consensus', 'council_persona_reinterview_btn'],
  ja: ['council_cfg_llm_ref_label', 'council_cfg_backends_label', 'council_cfg_max_parallel_label', 'council_cfg_firehose_label', 'council_cfg_backends_none', 'council_cfg_backends_error', 'council_persona_backend_default', 'council_persona_backend_label', 'council_persona_model_label'],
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
  const errors = [];
  const modals = [];
  const confirms = [];
  const sources = [];
  const calls = [];
  const ids = {};
  let reply = () => Promise.resolve({});
  const sb = buildSandbox({});
  vm.createContext(sb);
  loadScript(APP_JS, sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.document.getElementById = (id) => (id.startsWith('councilLive-') ? null : (ids[id] || (ids[id] = capEl(seen))));
  sb.document.createElement = () => capEl(seen);
  sb.showToast = (msg, type) => { toasts.push({ msg, type }); };
  sb.showError = (msg, detail) => { errors.push({ msg, detail }); };
  sb.showModal = ({ title, body }) => { modals.push({ title, body }); };
  sb.closeModal = () => {};
  sb.confirm = (msg) => { confirms.push(msg); return true; };
  sb.ensureLLMModelLists = () => Promise.resolve();
  sb._ensureMarkdownLibs = () => Promise.resolve();
  sb._renderMarkdownFileInto = () => {};
  sb.refreshLLMModelField = () => {};
  sb.EventSource = function (url) { this.url = url; this.listeners = {}; this.addEventListener = (t, f) => { this.listeners[t] = f; }; this.close = () => {}; sources.push(this); };
  sb.apiFetch = (url, opts) => { calls.push({ url, opts: opts || {} }); return reply(url, opts || {}); };
  return {
    sb, ids, toasts, errors, modals, confirms, sources, seen, calls,
    reply: (f) => { reply = f; },
    text: () => [].concat(seen, toasts.map(x => x.msg), errors.map(x => x.msg + ' ' + (x.detail || '')), modals.map(x => x.title + ' ' + x.body), confirms).join('\n'),
  };
}

const PERSONAS = [{ name: 'p1', role: 'r1', system_prompt: 'sp1' }];
const RUN = { id: 'run-aaaaaaaa-1', mode: 'quick', personas: ['a', 'b'], rounds: [{ index: 0, responses: { p1: 'x' } }], running: true, cancelled: true, note: 'n1', proposal: 'prop1', consensus: 'c1', dissent: 'd1' };
const OK = (url, opts) => {
  if (url === '/api/council/personas' && !opts.method) return Promise.resolve(PERSONAS);
  if (url.startsWith('/api/council/runs?')) return Promise.resolve([RUN]);
  if (url === '/api/council/config') return Promise.resolve({ draft_retention_days: 3, backends: ['bk1'], max_parallel: 2 });
  if (url === '/api/council/run') return Promise.resolve({ id: 'run-live-1' });
  if (url.startsWith('/api/council/runs/') && !opts.method) return Promise.resolve(RUN);
  return Promise.resolve({ id: 'd1', current_step: 'focus', draft_persona: 'dp', draft_tags: 't1,t2', answer: '' });
};
const FAIL = () => Promise.reject(new Error('a1'));

const fire = (es, type, payload) => es.listeners[type]({ data: JSON.stringify(payload || {}) });

async function drive(bundleObj) {
  const h = boot(bundleObj);
  const sb = h.sb;
  const set = (id, v) => { (sb.document.getElementById(id)).value = v; };
  h.ids.councilLiveRuns = capEl(h.seen);
  h.reply(OK);

  sb.loadCouncilPanel();
  await tick();
  vm.runInContext('state._prdBackends = [{ name: "bk1" }]', sb);
  sb._councilRenderBackendsPicker(['bk1']);
  await tick();
  vm.runInContext('state._prdBackends = []', sb);
  sb._councilRenderBackendsPicker([]);
  await tick();
  const okLists = sb.ensureLLMModelLists;
  sb.ensureLLMModelLists = FAIL;
  sb._councilRenderBackendsPicker([]);
  await tick();
  sb.ensureLLMModelLists = okLists;

  set('councilCfgRetention', '-1');
  sb.councilSaveCfg();
  set('councilCfgRetention', 'abc');
  sb.councilSaveCfg();
  set('councilCfgRetention', '5');
  sb.councilSaveCfg();
  await tick();
  h.reply(FAIL);
  sb.councilSaveCfg();
  await tick();

  h.reply(OK);
  set('councilProposal', '');
  sb.councilRun();
  set('councilProposal', 'prop');
  sb.councilRun();
  await tick();
  h.reply((url, opts) => (url === '/api/council/run' ? Promise.resolve({ rounds: [1, 2] }) : OK(url, opts)));
  sb.councilRun();
  await tick();
  h.reply((url, opts) => (url === '/api/council/run' ? FAIL() : OK(url, opts)));
  sb.councilRun();
  await tick();
  h.reply(OK);

  sb.councilOpenLiveWatch('run-live-1', { mode: 'quick', personas: ['a', 'b'], proposal: 'prop' });
  const es1 = h.sources[h.sources.length - 1];
  fire(es1, 'hello');
  fire(es1, 'run_started', { mode: 'm1', personas: ['p1', 'p2'], max_parallel: 7 });
  fire(es1, 'round_started', { round: 2 });
  fire(es1, 'persona_responding', { persona: 'pa' });
  fire(es1, 'persona_response', { persona: 'pa', text: 't' });
  fire(es1, 'persona_error', { persona: 'pa', error: 'e1' });
  fire(es1, 'round_completed', { round: 2 });
  fire(es1, 'synthesis_started');
  fire(es1, 'run_completed', { consensus: 'c', dissent: 'd' });
  es1.onerror();
  sb.councilOpenLiveWatch('run-live-2', { mode: 'quick', personas: [], proposal: 'q' });
  const es2 = h.sources[h.sources.length - 1];
  fire(es2, 'run_cancelled');
  const realES = sb.EventSource;
  sb.EventSource = function () { throw new Error('e9'); };
  sb.councilOpenLiveWatch('run-live-3', {});
  sb.EventSource = realES;
  await tick();

  sb.councilCancelRun('run-aaaaaaaa-1');
  await tick();
  h.reply(FAIL);
  sb.councilCancelRun('run-aaaaaaaa-1');
  await tick();
  h.reply(OK);

  sb.councilViewRun('run-aaaaaaaa-1');
  await tick();
  h.reply((url, opts) => (url === '/api/council/runs/run-b' ? Promise.resolve({ id: 'run-b', proposal: 'q', rounds: [] }) : OK(url, opts)));
  sb.councilViewRun('run-b');
  await tick();
  h.reply(OK);

  sb.councilOpenPersonasView();
  await tick();
  h.reply((url, opts) => (url === '/api/council/personas' && !opts.method ? Promise.resolve([]) : OK(url, opts)));
  sb.councilOpenPersonasView();
  await tick();
  h.reply(OK);

  sb.councilEditPersona('p1');
  await tick();
  sb.councilEditPersona('zz');
  await tick();
  h.reply(FAIL);
  sb.councilEditPersona('p1');
  await tick();
  h.reply(OK);
  sb._councilEditPersonaSave('p1');
  await tick();
  h.reply(FAIL);
  sb._councilEditPersonaSave('p1');
  await tick();
  h.reply(OK);

  sb.councilReinterviewPersona('p1');
  await tick();
  sb.councilReinterviewPersona('zz');
  await tick();
  h.reply((url, opts) => (url === '/api/council/personas/draft' ? FAIL() : OK(url, opts)));
  sb.councilReinterviewPersona('p1');
  await tick();
  h.reply((url, opts) => (url === '/api/council/personas' && !opts.method ? FAIL() : OK(url, opts)));
  sb.councilReinterviewPersona('p1');
  await tick();
  h.reply(OK);

  sb.councilRemovePersona('p1');
  await tick();

  sb.councilWizardStart();
  set('newPersonaName', 'pn');
  sb.councilWizardStart();
  await tick();
  h.reply(FAIL);
  sb.councilWizardStart();
  await tick();
  h.reply(OK);

  for (const key of ['focus', 'stance', 'tone', 'anti_patterns', 'examples']) {
    sb.councilWizardState = { draftId: 'd1', step: key, history: {} };
    sb._renderCouncilWizardStep();
  }

  sb.councilWizardState = { draftId: 'd1', step: 'focus', history: {} };
  sb._councilWizardRefineAnswer();
  set('cwRefine', 'hi');
  h.reply(() => Promise.resolve({ answer: '' }));
  sb._councilWizardRefineAnswer();
  await tick();
  h.reply(FAIL);
  sb._councilWizardRefineAnswer();
  await tick();
  h.reply(OK);

  sb.councilWizardState = { draftId: 'd1', step: 'examples', history: {} };
  sb._councilWizardKickDraft();
  await tick();
  h.reply(FAIL);
  sb._councilWizardKickDraft();
  await tick();
  h.reply(OK);

  sb.councilWizardState = { draftId: 'd1', step: 'tune', history: {}, draft: { draft_persona: 'dp', draft_tags: 't1,t2' } };
  sb._renderCouncilWizardTune();
  sb._councilWizardTuneRefine();
  set('cwTuneInstr', 'x');
  h.reply(FAIL);
  sb._councilWizardTuneRefine();
  await tick();
  h.reply(OK);
  sb._councilWizardSave();
  await tick();
  h.reply(FAIL);
  sb._councilWizardSave();
  await tick();
  h.reply(OK);

  sb.councilAddPersonaFromForm();
  set('newPersonaName', '   ');
  set('newPersonaPrompt', 'sp');
  sb.councilAddPersonaFromForm();
  set('newPersonaName', 'x');
  set('newPersonaPrompt', 'sp');
  sb.councilAddPersonaFromForm();
  await tick();
  return { h, seen: h.text() };
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the council settings and wizard use is in the five bundles with the old English and the same placeholders', () => {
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
      assert.ok(typeof b[key] === 'string', lang + ' has the reused key ' + key);
      assert.equal(placeholders(b[key]), placeholders(en[key]), lang + ' ' + key + ' placeholders');
      if (lang !== 'en' && b[key] === en[key] && !(REUSED_ENGLISH_IN_BUNDLE[lang] || []).includes(key)) {
        assert.fail(lang + ' ' + key + ' is the English text');
      }
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the toasts, dialogs and text of the council settings and wizard come from the bundle and show no English', async () => {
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
  const bare = (await drive(blank())).seen;
  for (const old of OLD_FALLBACKS) assert.ok(!loose(old).test(bare), 'an English fallback is left: ' + old);
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (plain.length > 6 && plain.includes(' ')) assert.ok(!loose(plain).test(bare), 'old English still drawn: ' + plain);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the council toasts, dialogs and labels are German and the arguments keep their order', async () => {
  const { h, seen } = await drive(bundle('de'));
  const toasts = h.toasts.map(x => x.msg);
  const errors = h.errors.map(x => x.msg);
  assert.ok(toasts.includes('Abbruch angefordert'), JSON.stringify(toasts));
  assert.ok(toasts.includes('Council fertig — 2 Runden'), JSON.stringify(toasts));
  assert.ok(toasts.includes('Persona „p1“ entfernt'), JSON.stringify(toasts));
  assert.ok(toasts.includes('Persona „x“ hinzugefügt'), JSON.stringify(toasts));
  assert.ok(toasts.includes('✓ Persona gespeichert'), JSON.stringify(toasts));
  assert.ok(errors.includes('Council-Start fehlgeschlagen'), JSON.stringify(errors));
  assert.ok(errors.includes('Speichern fehlgeschlagen'), JSON.stringify(errors));
  assert.ok(errors.includes('Persona nicht gefunden: zz'), JSON.stringify(errors));
  assert.ok(errors.includes('Persona-Name erforderlich, bevor die KI-Unterstützung gestartet wird'), JSON.stringify(errors));
  assert.ok(h.confirms.includes('Council-Lauf run-aaaa abbrechen?'), JSON.stringify(h.confirms));
  assert.ok(h.confirms.includes('Das erneute Interview schreibt „p1“ über den LLM-Assistenten neu. Der aktuelle Prompt wird nach dem Speichern ersetzt. Fortfahren?'), JSON.stringify(h.confirms));
  assert.ok(seen.includes('▶ Lauf gestartet — Modus=m1, Personas=p1,p2, max_parallel=7'), 'run started args in order');
  assert.ok(seen.includes('── Runde 2 ──'), 'round started');
  assert.ok(seen.includes('  ✗ pa FEHLER: e1'), 'persona error args in order');
  assert.ok(seen.includes('2 Personas'), 'persona count');
  assert.ok(seen.includes('Frage 2 von 5'), 'wizard step 2 of 5');
  assert.ok(seen.includes('Frage 5 von 5'), 'wizard step 5 of 5');
  assert.ok(seen.includes('z. B. cost-watcher'), 'placeholder attribute');
  assert.ok(seen.includes('Runde 1'), 'round heading of the run viewer');
  assert.ok(seen.includes('Tags:'), 'tune tags label');
  const asked = h.calls.filter(c => c.url === '/api/ask').map(c => JSON.parse(c.opts.body).question);
  assert.ok(asked.length > 0 && asked.every(q => q.includes('Question: Was ist ihr Schwerpunkt / ihre Fachkompetenz?')), JSON.stringify(asked));
  assert.ok(seen.includes('🤖 Persona-Interview — anpassen &amp; speichern') || seen.includes('🤖 Persona-Interview — anpassen & speichern'), 'tune modal title');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('an empty bundle value never brings back the old English fallback of a reused key', async () => {
  for (const [key, old] of Object.entries(FALLBACKS)) {
    const b = pseudo();
    b[key] = '';
    const { seen } = await drive(b);
    const shown = seen.split('council/personas/').join('').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
    assert.ok(!loose(old.split('council/personas/').join('').replace(/%\d\$s/g, '').trim()).test(shown), key + ' shows its old English fallback: ' + old);
  }
});
