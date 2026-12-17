// TS-878, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, screenshot, saveLog } from './lib.mjs';

const EDIT = 'ts878-edit';
const RUN = 'ts878-run';
const prdEdit = {
  id: EDIT, title: 'Story dialogs', spec: 'Seeded Automaton for the German story dialogs.', status: 'needs_review',
  stories: [{
    id: 's1', title: 'First story', description: 'A description', status: 'pending', files: ['a.go'],
    tasks: [{ id: 't1', title: 'First task', status: 'pending', spec: 'Do it.', files: ['b.go'] }],
  }],
};
const prdRun = {
  id: RUN, title: 'Story approval', spec: 'Seeded Automaton waiting for approval.', status: 'running',
  stories: [{
    id: 's2', title: 'Awaiting story', status: 'awaiting_approval',
    tasks: [{ id: 't2', title: 'Awaiting task', status: 'awaiting_approval', spec: 'Do it.' }],
  }],
};

const SAME_IN_GERMAN = ['open_prd_set_story_profile_modal_story_id', 'prd_add_story_title', 'prd_add_story_title_ph', 'prd_add_task_title', 'prd_add_task_title_ph', 'prd_add_task_spec_ph', 'btn_add'];

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);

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
      return postMode === 'fail' ? json(500, { error: 'injected failure' }) : json(200, {});
    }
    if (u.pathname === '/api/autonomous/prds') return json(200, { prds: [prdEdit, prdRun] });
    const one = [prdEdit, prdRun].find((p) => u.pathname === '/api/autonomous/prds/' + p.id);
    return one ? json(200, one) : route.fallback();
  });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const same = (what, got, key, args) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = fill(de[key], args).trim();
    seen.push({ what, key, got });
    if (got !== want) bad.push(`${what}: shows "${got}", want the German "${want}" (${key})`);
    else if (de[key] === en[key] && !SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
  };
  const starts = (what, got, key) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const prefix = de[key].split('%1$s')[0];
    seen.push({ what, key, got });
    if (!got.startsWith(prefix) || prefix === en[key].split('%1$s')[0]) bad.push(`${what}: shows "${got}", want it to start with the German "${prefix}" (${key})`);
  };
  const toast = async (what, key, args, { prefix = false } = {}) => {
    await page.waitForFunction(() => window._alertDock.alerts.length > 0, null, { timeout: 10000 });
    const got = await page.evaluate(() => window._alertDock.alerts[0].message);
    prefix ? starts(what, got, key) : same(what, got, key, args);
    await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  };
  const clearToasts = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const text = (sel) => page.$eval(sel, (e) => e.textContent.trim());
  const submit = async () => { await clearToasts(); await page.click('#prdModal button[type=submit]'); };
  const closed = async (what) => {
    await page.waitForFunction(() => !document.getElementById('prdModal'), null, { timeout: 5000 }).catch(() => bad.push(`${what}: the dialog did not close`));
  };
  const openDetail = async (id) => {
    await page.evaluate(() => window.navigate('autonomous'));
    await page.evaluate((i) => window.renderPRDDetailView(i), id);
    await page.waitForSelector('#automataDetailBody .prd-detail-tabs .output-tab', { timeout: 15000 });
    await page.click('#automataDetailBody .prd-detail-tabs .output-tab[onclick="switchAutomataDetailTab(\'stories\')"]');
    await page.waitForSelector('#automataDetailBody .prd-story-card', { timeout: 10000 });
  };

  await openDetail(EDIT);
  await page.click('#automataDetailBody .prd-story-card-header');

  await page.click('button[onclick*="openPRDAddStoryModal"]');
  same('add story: title', await text('#prdModal .response-modal-header strong'), 'prd_add_story_title');
  same('add story: placeholder', await page.$eval('#prdAddStoryTitle', (e) => e.placeholder), 'prd_add_story_title_ph');
  await screenshot(page, '01-add-story-de');
  await submit();
  await toast('add story: empty title', 'open_prd_add_story_modal_title_required');
  await page.fill('#prdAddStoryTitle', 'New story');
  postMode = 'fail';
  await submit();
  await toast('add story: refused by the daemon', 'open_prd_add_story_modal_add_failed', null, { prefix: true });
  postMode = 'ok';
  await submit();
  await toast('add story: added', 'open_prd_add_story_modal_story_added');
  await closed('add story');

  await page.click('button[onclick*="openPRDEditStoryModal"]');
  const editTitle = await text('#prdModal .response-modal-header strong');
  seen.push({ what: 'edit story: title', key: 'prd_edit_story_title_prefix', got: editTitle });
  if (editTitle !== de.prd_edit_story_title_prefix + ' s1') bad.push(`edit story: title shows "${editTitle}", want the German "${de.prd_edit_story_title_prefix} s1"`);
  await page.fill('#prdEditStoryTitle', '');
  await page.fill('#prdEditStoryDesc', '');
  await submit();
  await toast('edit story: nothing left', 'open_prd_edit_story_modal_needs_title_or_description');
  await page.fill('#prdEditStoryTitle', 'Renamed story');
  await submit();
  await toast('edit story: updated', 'open_prd_edit_story_modal_story_updated');
  await closed('edit story');

  await page.click('.prd-story-card-header button[onclick*="openPRDEditStoryFilesModal"]');
  same('story files: title', await text('#prdModal .response-modal-header strong'), 'prd_edit_story_files_title');
  same('story files: label', await text('#prdModal label'), 'open_prd_edit_story_files_modal_repo_relative_paths', []);
  await screenshot(page, '02-story-files-de');
  await submit();
  await toast('story files: saved', 'open_prd_edit_story_files_modal_story_files_saved');
  await closed('story files');

  await page.click('button[onclick*="openPRDSetStoryProfileModal"]');
  same('story profile: title', await text('#prdModal .response-modal-header strong'), 'prd_set_story_profile_title');
  same('story profile: inherit option', await text('#prdSetStoryProfile option[value=""]'), 'open_prd_set_story_profile_modal_inherit_automaton_default');
  same('story profile: story id', await text('#prdModal label'), 'open_prd_set_story_profile_modal_story_id', ['s1']);
  await submit();
  await toast('story profile: saved', 'open_prd_set_story_profile_modal_story_profile_saved');
  await closed('story profile');

  await page.click('button[onclick*="openPRDAddTaskModal"]');
  same('add task: title', await text('#prdModal .response-modal-header strong'), 'prd_add_task_title');
  same('add task: spec placeholder', await page.$eval('#prdAddTaskSpec', (e) => e.placeholder), 'prd_add_task_spec_ph');
  await submit();
  await toast('add task: empty title', 'open_prd_add_story_modal_title_required');
  await page.fill('#prdAddTaskTitle', 'New task');
  postMode = 'fail';
  await submit();
  await toast('add task: refused by the daemon', 'open_prd_add_story_modal_add_failed', null, { prefix: true });
  postMode = 'ok';
  await submit();
  await toast('add task: added', 'open_prd_add_task_modal_task_added');
  await closed('add task');

  await page.click('button[onclick*="openPRDEditTaskFilesModal"]');
  same('task files: title', await text('#prdModal .response-modal-header strong'), 'prd_edit_task_files_title');
  same('task files: label', await text('#prdModal label'), 'open_prd_edit_story_files_modal_repo_relative_paths', []);
  await submit();
  await toast('task files: saved', 'open_prd_edit_task_files_modal_task_files_saved');
  await closed('task files');

  await openDetail(RUN);
  await clearToasts();
  await page.click('button[onclick*="_prdStoryApprove"]');
  await toast('approve story', 'prd_story_approve_story_approved');
  postMode = 'fail';
  await page.click('button[onclick*="_prdStoryApprove"]');
  await toast('approve story: refused by the daemon', 'prd_story_approve_approve_failed', null, { prefix: true });
  await page.click('button[onclick*="_prdTaskApprove"]');
  await toast('approve task: refused by the daemon', 'prd_story_approve_approve_failed', null, { prefix: true });
  postMode = 'ok';
  await page.click('button[onclick*="_prdTaskApprove"]');
  await toast('approve task', 'prd_task_approve_task_approved');

  const asked = [];
  page.once('dialog', async (d) => { asked.push(d.message()); await d.accept('not ready'); });
  await page.click('button[onclick*="_prdStoryReject"]');
  await toast('reject story', 'prd_story_reject_story_rejected');
  if (asked.length !== 1) bad.push(`reject story: ${asked.length} prompts, want 1`);
  else same('reject story: prompt', asked[0], 'prd_story_reject_reject_reason_required');
  postMode = 'fail';
  page.once('dialog', async (d) => { await d.accept('not ready'); });
  await page.click('button[onclick*="_prdStoryReject"]');
  await toast('reject story: refused by the daemon', 'prd_story_reject_reject_failed', null, { prefix: true });
  await screenshot(page, '03-approval-de');

  await saveLog('story-dialogs-de', JSON.stringify({ seen, posts }, null, 2));
  const wantPosts = ['add_story', 'edit_story', 'set_story_files', 'set_story_profile', 'add_task', 'set_task_files', 'approve_story', 'approve_task', 'reject_story'];
  for (const p of wantPosts) {
    if (!posts.some((x) => x.endsWith('/' + p))) bad.push(`no POST to ${p} was made`);
  }
  if (bad.length) throw new Error(`story and task dialogs still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-878 ok: ${seen.length} texts of the nine dialogs show German`);
});
