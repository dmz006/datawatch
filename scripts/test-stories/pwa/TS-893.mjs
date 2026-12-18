// TS-893, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, screenshot, saveLog } from './lib.mjs';

const EDIT = 'ts893-edit';
const RUN = 'ts893-run';
const KID = 'ts893-kid';
const SAME_IN_GERMAN = [];
const REFUSED = 'Error: {"error":"injected failure"}';

const prdEdit = {
  id: EDIT, title: 'Row story', spec: 'Seeded Automaton for the German row story.', status: 'needs_review',
  stories: [{
    id: 's1', title: 'First story', description: 'A description', status: 'pending', files: ['a.go', 'c.go'],
    backend: 'claude-code', effort: 'high', model: 'm1', rejected_reason: 'too big',
    tasks: [{
      id: 't1', title: 'First task', status: 'pending', spec: 'Do it.', files: ['b.go'], project_dir: '/srv/x', read_only: true,
      spawn_prd: true, child_prd_id: 'kid1', kind: 'smoke', verification_backend: 'vb', backend: 'claude-code',
    }],
  }, {
    id: 's3', title: 'Third story', description: 'Another', status: 'pending', files: ['a.go'],
    tasks: [{ id: 't3', title: 'Third task', status: 'pending', spec: 'Do it too.' }],
  }],
};
const prdRun = {
  id: RUN, title: 'Running story', spec: 'Seeded running Automaton.', status: 'running',
  stories: [{
    id: 's2', title: 'Active story', status: 'in_progress', execution_profile: 'fast',
    tasks: [
      { id: 't4', title: 'Done task', status: 'completed', spec: 'Done.', files_touched: ['x.go'], session_id: 'abcd1234ef' },
      { id: 't5', title: 'Verifying task', status: 'verifying', spec: 'Check.' },
      { id: 't6', title: 'Failed task', status: 'failed', spec: 'Broke.', error: 'boom', verification: { ok: false, summary: 'no good', severity: 'high' } },
    ],
  }, {
    id: 's4', title: 'Awaiting story', status: 'awaiting_approval',
    tasks: [{ id: 't7', title: 'Awaiting task', status: 'awaiting_approval', spec: 'Wait.' }],
  }],
};
const prds = [prdEdit, prdRun];

const ROW_PRD = {
  id: 'ts893-row', title: '', spec: 'Row.', status: 'needs_review', backend: 'claude-code', effort: 'high', model: 'm1',
  depth: 2, parent_prd_id: 'ts893-parent', parent_task_id: 'pt1', template_of: 'tpl1', quality_gate_status: 'invalid', server: 'peer1',
  wait_reason: 'capacity', plan_review: { ok: false, summary: 'weak plan' },
  decisions: [{ at: 'x', note: 'n' }],
  stories: [],
};
const ROW_PRD2 = {
  id: 'ts893-row2', title: 'Conflicting stories', spec: 'Row.', status: 'needs_review',
  stories: [
    { id: 's1', title: 'One', status: 'pending', files: ['a.go'], tasks: [] },
    { id: 's3', title: 'Three', status: 'pending', files: ['a.go'], tasks: [] },
  ],
};
const ROW_KIDS = [
  { id: 'kid-a', title: 'Kid A', status: 'running', stories: [{ id: 'k1', verdicts: [{ outcome: 'block' }] }] },
  { id: 'kid-b', title: 'Kid B', status: 'running', stories: [{ id: 'k2', verdicts: [{ outcome: 'pass' }] }] },
  { id: 'kid-c', title: 'Kid C', status: 'running', stories: [{ id: 'k3', verdicts: [{ outcome: 'pass' }, { outcome: 'pass' }] }] },
];

const STRIP_REVIEW = [
  ['text', 'prd_step_review'], ['text', 'prd_step_approve'], ['text', 'prd_step_run'], ['text', 'prd_step_done'],
  ['text', 'lifecycle_hint_needs_review'],
  ['title', 'prd_step_planned_title'], ['title', 'prd_step_review_progress'],
];
const STORY_EDIT = [
  ['title', 'render_story_edit_title_description'],
  ['title', 'render_story_edit_planned_files'],
  ['title', 'render_story_override_llm_for_this_story_set'],
  ['title', 'render_story_remove_this_story_and_its_tasks'],
  ['title', 'render_story_override_execution_profile', ['@render_prd_row_inherit']],
  ['title', 'render_story_per_story_llm_override'],
  ['text', 'render_story_files'],
  ['text', 'render_story_rejected', ['too big']],
];
const TASK_EDIT = [
  ['title', 'render_task_edit_spec_llm'],
  ['title', 'prd_task_projdir_badge_title'],
  ['text', 'render_task_dir', ['/srv/x']],
  ['title', 'prd_task_read_only_badge_tip'],
  ['text', 'prd_task_read_only_badge'],
  ['title', 'prd_task_kind_tip'],
  ['title', 'prd_task_smoke_verifier_tip'],
  ['text', 'render_task_vfy', ['vb']],
  ['title', 'render_task_this_task_spec_is_child_automaton'],
  ['text', 'render_task_spawn'],
  ['text', 'render_task_child'],
];
const RUN_STORY = [
  ['text', 'render_story_read_only_extras_progress', ['1', '3', '33'], { partial: true }],
  ['text', 'render_story_read_only_extras_active', ['1']],
  ['title', 'render_story_per_story_execution_profile_override'],
  ['text', 'render_story_prof', ['fast']],
  ['title', 'render_story_read_only_extras_open_worker_session'],
  ['title', 'render_story_read_only_extras_open_session_status_tab'],
  ['title', 'prd_task_view_session'],
  ['text', 'prd_task_error', [], { partial: true }],
  ['text', 'prd_task_verification', [], { partial: true }],
];
const AWAITING = [
  ['title', 'render_story_approve_this_story'],
  ['title', 'render_story_reject_this_story'],
  ['title', 'prd_task_approve'],
  ['text', 'action_approve'],
];
const CREATE_DIALOG = [
  ['text', 'prd_new_title'], ['text', 'prd_new_title_label'], ['placeholder', 'prd_new_title_ph'],
  ['text', 'prd_new_spec_label'], ['text', 'prd_new_parent_label'], ['title', 'prd_new_parent_help'],
  ['text', 'new_session_profile_label'], ['text', 'prd_new_effort_label'],
  ['text', 'open_prd_create_modal_planning_model_optional', [], { mustBeShown: false }], ['text', 'prd_new_planning_label'], ['text', 'prd_new_planning_hint'],
  ['text', 'btn_cancel'], ['text', 'btn_create'],
];
const TASK_DIALOG = [
  ['text', 'prd_spec_label'], ['text', 'prd_task_llm_hint'], ['text', 'prd_new_effort_label'], ['text', 'btn_cancel'], ['text', 'btn_save'],
];
const STORY_LLM_DIALOG = [
  ['text', 'prd_set_story_llm_title'], ['text', 'prd_story_llm_hint'], ['text', 'prd_new_effort_label'], ['text', 'btn_cancel'], ['text', 'btn_save'],
];
const LLM_DIALOG = [
  ['text', 'prd_set_llm_title'], ['text', 'prd_set_llm_hint'], ['text', 'prd_new_effort_label'],
  ['text', 'open_prd_set_llm_modal_execution_backend_task_sessions'], ['text', 'open_prd_set_llm_modal_planning_backend_decompose'],
  ['text', 'btn_cancel'], ['text', 'btn_save'],
];
const ROW = [
  ['text', 'render_prd_row_from', ['tpl1']],
  ['title', 'render_prd_row_parent_automaton_task', ['ts893-parent', 'pt1']],
  ['text', 'render_prd_row_parent', ['ts893-parent']],
  ['title', 'render_prd_row_recursion_depth_from_root'],
  ['text', 'render_prd_row_depth', ['2']],
  ['text', 'prd_gate_invalid'],
  ['title', 'dash_expand_session'],
  ['text', 'render_prd_row_no_title'],
  ['text', 'render_prd_row_stories_tasks_decisions', ['0', '0', '1']],
  ['title', 'render_prd_wait_reason_why_planner_queued'],
  ['text', 'prd_plan_review_fail'],
  ['title', 'prd_plan_review_rerun_tip'],
  ['text', 'prd_plan_review_rerun'],
  ['text', 'prd_stories_tasks'],
  ['text', 'render_prd_row_no_stories_yet'],
  ['text', 'render_prd_row_decisions_log', ['1']],
  ['text', 'render_prd_row_children', ['3']],
  ['title', 'render_prd_row_scroll_to_this_automaton'],
  ['title', 'render_story_conflicts_with_story', ['s1']],
  ['text', 'render_prd_row_block', ['1']],
  ['text', 'render_prd_row_verdict_one', ['1']],
  ['text', 'render_prd_row_verdict_other', ['2']],
];

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);
const norm = (s) => s.replace(/\s+/g, ' ').trim();

await runStory(async (page) => {
  const posts = [];
  let postMode = 'ok';
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
  await page.route('**/api/autonomous/prds**', (route) => {
    const req = route.request();
    const u = new URL(req.url());
    const json = (status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    if (req.method() === 'POST') {
      posts.push(u.pathname);
      return postMode === 'fail' ? json(500, { error: 'injected failure' }) : json(200, { id: 'ts893-new' });
    }
    if (u.pathname === '/api/autonomous/prds') return json(200, { prds, total: prds.length });
    const one = prds.find((p) => u.pathname === '/api/autonomous/prds/' + p.id);
    return one ? json(200, one) : route.fallback();
  });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];

  const ownTexts = (scope, attr) => page.evaluate(([sel, a]) => {
    const own = (el) => [...el.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent).join('').replace(/\s+/g, ' ').trim();
    const out = [];
    document.querySelectorAll(`${sel}, ${sel} *`).forEach((el) => {
      const text = a ? (el.getAttribute(a) || '').replace(/\s+/g, ' ').trim() : own(el);
      if (text) out.push({ text, shown: el.getClientRects().length > 0 });
    });
    return out;
  }, [scope, attr || null]);

  const check = async (what, scope, key, { attr = null, args = [], mustBeShown = true, prefix = '', partial = false } = {}) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    args = args.map((a) => (typeof a === 'string' && a.startsWith('@') ? de[a.slice(1)] : a));
    const want = norm(prefix + fill(de[key], args));
    const all = await ownTexts(scope, attr);
    const exact = all.filter((x) => (partial ? x.text.includes(want) : x.text === want || x.text.replace(/^\S{1,3}\s/, '') === want || x.text.replace(/\s\S{1,3}$/, '') === want));
    seen.push({ what, key, want, hits: exact.length });
    if (!exact.length || (mustBeShown && !exact.some((x) => x.shown))) bad.push(`${what}: ${scope} does not show the German "${want}" (${key})`);
    if (de[key] === en[key]) {
      if (!SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
    } else {
      const eng = norm(prefix + fill(en[key], args));
      if (all.some((x) => (partial ? x.text.includes(eng) : x.text === eng || x.text.endsWith(' ' + eng)))) bad.push(`${what}: ${scope} still shows the English "${eng}" (${key})`);
    }
  };
  const checkAll = async (what, scope, list, opts = {}) => {
    for (const [kind, key, args, own] of list) await check(`${what}: ${key}`, scope, key, { attr: kind === 'text' ? null : kind, args: args || [], ...opts, ...own });
  };
  const toast = async (what, key, args = []) => {
    const arrived = await page.waitForFunction(() => window._alertDock.alerts.length > 0, null, { timeout: 8000 }).then(() => true, () => false);
    if (!arrived) { bad.push(`${what}: no toast arrived (${key})`); return; }
    const got = await page.evaluate(() => window._alertDock.alerts[0].message);
    const want = fill(de[key], args).trim();
    seen.push({ what, key, got });
    if (got !== want) bad.push(`${what}: shows "${got}", want the German "${want}" (${key})`);
    else if (de[key] === en[key] && !SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
    await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  };
  const clearToasts = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const openDetail = async (id) => {
    await page.evaluate(() => window.navigate('autonomous'));
    await page.evaluate((i) => window.renderPRDDetailView(i), id);
    await page.waitForSelector('#automataDetailBody .prd-detail-tabs .output-tab', { timeout: 15000 });
    await page.evaluate(() => window.switchAutomataDetailTab('stories'));
    await page.waitForSelector('#automataDetailBody .prd-story-card', { timeout: 10000 });
    await page.evaluate(() => {
      document.querySelectorAll('#automataDetailBody .prd-story-card, #automataDetailBody .prd-task-row').forEach((el) => {
        el.classList.add('expanded');
        el.querySelectorAll(':scope > .prd-story-body, :scope > .prd-task-expanded-body').forEach((b) => { b.hidden = false; });
      });
    });
  };
  const closeModal = () => page.evaluate(() => { const m = document.getElementById('prdModal'); if (m) m.remove(); });

  await openDetail(EDIT);
  await checkAll('strip', '#automataDetailBody .prd-detail-actions-row', STRIP_REVIEW, { mustBeShown: false });
  await checkAll('story', '#automataDetailBody .prd-story-card[data-story-id="s1"]', STORY_EDIT, { mustBeShown: false });
  await checkAll('task', '#automataDetailBody .prd-task-row[data-task-id="t1"]', TASK_EDIT, { mustBeShown: false });
  await check('task: planned files', '#automataDetailBody .prd-task-row[data-task-id="t3"]', 'render_task_add_planned_files', { attr: 'title', mustBeShown: false });
  await page.evaluate(() => document.querySelector('#automataDetailBody .prd-story-card').scrollIntoView());
  await screenshot(page, '01-stories-de');

  await page.click('#automataDetailBody .prd-task-row[data-task-id="t1"] .prd-task-edit-group button[onclick*="openPRDEditTaskModal"]');
  await page.waitForSelector('#prdModal', { timeout: 10000 });
  await checkAll('edit task dialog', '#prdModal', TASK_DIALOG);
  const taskTitle = await page.$eval('#prdModal .response-modal-header strong', (e) => e.textContent.trim());
  seen.push({ what: 'edit task dialog: title', key: 'prd_edit_task_title_prefix', got: taskTitle });
  if (taskTitle !== de.prd_edit_task_title_prefix + ' t1') bad.push(`edit task dialog: title shows "${taskTitle}", want the German "${de.prd_edit_task_title_prefix} t1"`);
  await screenshot(page, '02-edit-task-de');
  await clearToasts();
  await page.fill('#prdEditSpec', 'A new spec for the task.');
  await page.click('#prdModal button[type=submit]');
  await toast('edit task: saved', 'open_prd_edit_task_modal_task_updated');
  await closeModal();

  await page.click('#automataDetailBody .prd-story-card[data-story-id="s1"] .prd-story-edit-group button[onclick*="openPRDSetStoryLLMModal"]');
  await page.waitForSelector('#prdModal', { timeout: 10000 });
  await checkAll('story LLM dialog', '#prdModal', STORY_LLM_DIALOG);
  await clearToasts();
  await page.click('#prdModal button[type=submit]');
  await toast('story LLM: saved', 'open_prd_set_story_llm_modal_story_llm_saved');
  await closeModal();

  await openDetail(RUN);
  await checkAll('running story', '#automataDetailBody .prd-story-card[data-story-id="s2"]', RUN_STORY, { mustBeShown: false });
  await checkAll('awaiting story', '#automataDetailBody .prd-story-card[data-story-id="s4"]', AWAITING, { mustBeShown: false });
  await screenshot(page, '03-running-de');

  await page.evaluate(() => window.openPRDCreateModal());
  await page.waitForSelector('#prdModal', { timeout: 10000 });
  await checkAll('new Automaton dialog', '#prdModal', CREATE_DIALOG);
  await screenshot(page, '04-new-automaton-de');
  await clearToasts();
  await page.click('#prdModal button[type=submit]');
  await toast('new Automaton: spec required', 'open_prd_create_modal_spec_required');
  await page.fill('#prdNewSpec', 'A spec for the German story.');
  await page.evaluate(() => { newSessionState.selectedDir = '/srv/ts893'; });
  postMode = 'fail';
  await page.click('#prdModal button[type=submit]');
  await toast('new Automaton: refused by the daemon', 'open_prd_create_modal_create_failed', [REFUSED]);
  postMode = 'ok';
  await page.click('#prdModal button[type=submit]');
  await toast('new Automaton: created', 'open_prd_create_modal_prd_created');
  await closeModal();

  await clearToasts();
  postMode = 'fail';
  await page.evaluate((id) => window.prdAction(id, 'approve', 'POST', {}), EDIT);
  await toast('Automaton action: refused by the daemon', 'prd_action_action_failed', [REFUSED]);
  postMode = 'ok';
  await page.evaluate((id) => window.prdAction(id, 'approve', 'POST', {}), EDIT);
  await toast('Automaton action: done', 'prd_action_action_ok');

  await page.evaluate(() => window.openPRDSetLLMModal('ts893-edit', { backend: '', effort: '', model: '' }));
  await page.waitForSelector('#prdModal', { timeout: 10000 });
  await checkAll('Automaton LLM dialog', '#prdModal', LLM_DIALOG);
  await clearToasts();
  await page.click('#prdModal button[type=submit]');
  await toast('Automaton LLM: saved', 'open_prd_set_llm_modal_prd_llm_updated');
  await closeModal();

  await page.evaluate(([prd, prd2, kids]) => {
    state._prdChildIndex = { [prd.id]: kids };
    const mount = document.createElement('div');
    mount.id = 'ts893RowMount';
    mount.innerHTML = renderPRDRow(prd, {}) + renderPRDRow(prd2, {});
    document.body.appendChild(mount);
    mount.querySelectorAll('details').forEach((d) => { d.open = true; });
  }, [ROW_PRD, ROW_PRD2, ROW_KIDS]);
  await checkAll('legacy row', '#ts893RowMount', ROW, { mustBeShown: false });

  await saveLog('automaton-rows-de', JSON.stringify({ seen, posts }, null, 2));
  if (bad.length) throw new Error(`Automaton rows, stories, tasks and dialogs still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-893 ok: ${seen.length} texts of the Automaton rows, stories, tasks and dialogs show German`);
});
