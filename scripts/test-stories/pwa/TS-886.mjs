// TS-886, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, screenshot, saveLog } from './lib.mjs';

const SESSION = {
  full_id: 'ts886-host-1', id: 'ts886', name: 'ts886 session', state: 'waiting_input', task: 'ts886 task',
  agent_id: 'ag886', llm_ref: 'm886', backend_family: 'claude-code', last_response: 'a reply',
};
const PRD = 'ts886-auto';

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);

const shown = (root) => {
  const out = [];
  const walk = (n) => {
    if (n.nodeType === 3) { const s = n.nodeValue.trim(); if (s) out.push(s); return; }
    if (n.nodeType !== 1) return;
    for (const a of ['title', 'placeholder', 'aria-label', 'alt']) { const v = n.getAttribute(a); if (v) out.push(v); }
    n.childNodes.forEach(walk);
  };
  walk(root);
  return out;
};

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
  await page.route((u) => u.pathname === '/api/sessions', (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify([SESSION]) });
  });
  await page.route('**/api/files**', (route) => route.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ path: '/ts886', entries: [{ name: 'ts886-sub', path: '/ts886/ts886-sub', is_dir: true }] }),
  }));
  await page.route('**/api/autonomous/prds/' + PRD, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }));

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const SAME_IN_GERMAN = ['show_schedule_input_popup_cron_placeholder'];
  const expectGerman = (what, drawn, key, args) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = fill(de[key], args);
    const english = fill(en[key], args);
    seen.push({ what, key, want });
    if (!drawn.includes(want)) bad.push(`${what}: the German "${want}" (${key}) is not drawn; drawn: ${JSON.stringify(drawn.slice(0, 60))}`);
    if (want !== english && drawn.includes(english)) bad.push(`${what}: the English "${english}" (${key}) is still drawn`);
    if (want === english && !SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} has the English text in de`);
  };
  const drawnIn = (selector) => page.$eval(selector, (el, src) => new Function('root', 'return (' + src + ')(root)')(el), shown.toString());

  await page.evaluate(() => window.navigate('sessions'));
  await page.evaluate((sess) => { state.sessions = [sess]; _sessionsSetViewMode('list'); }, SESSION);
  await page.waitForSelector('.session-card', { timeout: 15000 });
  const sessions = await drawnIn('#view');
  await screenshot(page, '01-sessions-de');
  expectGerman('session card: session id', sessions, 'session_card_session_id');
  expectGerman('session card: container worker', sessions, 'session_card_container_worker', ['ag886']);
  expectGerman('session card: LLM and backend', sessions, 'session_card_llm_backend', ['m886']);

  await page.evaluate(() => window.navigate('new'));
  await page.waitForSelector('#selectedDirDisplay', { timeout: 15000 });
  const newSession = await drawnIn('#view');
  await screenshot(page, '02-new-session-de');
  expectGerman('new session: task description', newSession, 'render_new_session_view_task_description_optional');
  expectGerman('new session: resume previous session', newSession, 'render_new_session_view_resume_previous_session');
  expectGerman('new session: click to browse', newSession, 'render_new_session_view_click_to_browse');

  await page.evaluate(() => window.openDirBrowser());
  await page.waitForSelector('#dirBrowserContent .dir-select-btn', { timeout: 10000 });
  const browser = await drawnIn('#dirBrowserContent');
  await screenshot(page, '03-directory-browser-de');
  expectGerman('directory browser: new folder', browser.map((s) => s.replace(/^[^A-Za-zÄÖÜäöü+]+/, '')), 'load_dir_contents_new_folder');
  expectGerman('directory browser: use this folder', browser.map((s) => s.replace(/^[^A-Za-zÄÖÜäöü+]+/, '')), 'load_dir_contents_use_this_folder');
  const asked = [];
  page.once('dialog', async (d) => { asked.push(d.message()); await d.dismiss(); });
  await page.click('#dirBrowserContent [data-mkdir]');
  if (asked.length !== 1) bad.push(`directory browser: ${asked.length} prompts, want 1`);
  else expectGerman('directory browser: new folder prompt', [asked[0]], 'mkdir_in_browser_new_folder_name_under', ['/ts886']);

  await page.evaluate(() => window.showScheduleInputPopup('ts886'));
  await page.waitForSelector('#schedInputCron', { timeout: 10000 });
  const schedule = await drawnIn('body');
  await screenshot(page, '04-schedule-popup-de');
  expectGerman('schedule popup: cron label', schedule, 'show_schedule_input_popup_cron_expression_recurring');
  expectGerman('schedule popup: cron placeholder', schedule, 'show_schedule_input_popup_cron_placeholder');
  expectGerman('schedule popup: session name placeholder', schedule, 'show_schedule_input_popup_session_id_or_name_optional');
  expectGerman('schedule popup: schedule name', schedule, 'show_schedule_input_popup_schedule_name');

  const chat = await page.evaluate(() => {
    const host = document.createElement('div');
    host.id = 'chatArea';
    document.body.appendChild(host);
    appendChatBubble('ts886-host-1', 'assistant', 'a reply that is long enough for the buttons');
    const out = [];
    host.querySelectorAll('.chat-action-btn').forEach((b) => out.push(b.textContent.trim()));
    host.remove();
    return out;
  });
  expectGerman('chat bubble: copy', chat, 'append_chat_bubble_copy');
  expectGerman('chat bubble: remember', chat, 'append_chat_bubble_remember');

  await page.evaluate((id) => window.renderPRDDetailView(id), PRD);
  await page.waitForSelector('#automataDetailBody', { timeout: 10000 });
  await page.waitForFunction(() => /Laden fehlgeschlagen|Failed to load/.test(document.getElementById('automataDetailBody').textContent), null, { timeout: 10000 });
  const detail = await drawnIn('#automataDetailBody');
  await screenshot(page, '05-automaton-not-found-de');
  expectGerman('Automaton detail: not found', detail, 'render_prd_detail_view_failed_to_load', ['Error: ' + de.render_prd_detail_view_automaton_not_found]);
  if (!/Automat/.test(de.render_prd_detail_view_automaton_not_found)) bad.push('Automaton detail: the German not-found text does not name the Automaton');
  if (detail.some((s) => /PRD/.test(s))) bad.push('Automaton detail: the not-found text says PRD');

  await saveLog('sessions-views-de', JSON.stringify(seen, null, 2));
  if (bad.length) throw new Error(`sessions, new session, scheduling, directory browser, chat and Automaton detail still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-886 ok: ${seen.length} texts of six views show German`);
});
