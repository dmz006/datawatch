// TS-884, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const SAME_IN_GERMAN = {
  render_dashboard_view_dashboard: 'the word is Dashboard in German too (the shipped value)',
  render_dashboard_view_live_ws: 'a technical status tag (live websocket)',
  dashboard_help_tip: 'an existing key whose de value is still English; this card does not change it',
};

const KEYS = [
  'render_dashboard_view_dashboard', 'render_dashboard_view_live_ws', 'render_dashboard_view_card', 'dashboard_help_tip', 'progress_help_label',
  'action_edit', 'action_done', 'action_delete', 'dash_build_grid_add_card', 'dash_render_smoke_click_run_to_expand',
  'dash_render_smoke_tests_passed', 'dash_render_smoke_tests_failed', 'dash_render_smoke_tests_skipped', 'dash_render_smoke_pending',
  'dash_render_smoke_none', 'dash_render_smoke_no_runs', 'projects_gantt_status_failed', 'projects_gantt_status_running',
  'draw_gantt_now', 'dash_render_tree_active_sessions', 'load_acme_health_card_expires_in', 'load_acme_health_card_issuing',
  'load_acme_health_card_not_issued', 'load_peer_resource_overview_no_snapshot',
  'open_add_server_from_picker_access_token_required', 'open_add_server_from_picker_paste_your_access_token', 'skills_btn_connect',
  'sessions_filters_tag_clear_all',
];
const SAME_IN_OTHERS = ['render_dashboard_view_dashboard', 'render_dashboard_view_live_ws', 'dashboard_help_tip'];
const placeholders = (v) => (String(v).match(/%\d+\$s/g) || []).sort().join(',');

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);

await runStory(async (page) => {
  const state = { runs: null, deletes: [] };
  const now = Date.now();
  const mkRuns = () => [
    { id: 'r1', version: 'v9.9.1', type: 'smoke', pass: 3, fail: 1, active: false, pct: 40, updated_at: new Date(now).toISOString() },
    { id: 'r2', version: 'v9.9.2', type: 'e2e', pass: 5, fail: 0, active: false, pct: 25, updated_at: new Date(now).toISOString() },
    { id: 'r3', version: 'v9.9.3', type: 'smoke', pass: 9, fail: 0, active: false, pct: 100, updated_at: new Date(now).toISOString() },
  ];
  state.runs = mkRuns();
  const detail = { r1: { id: 'r1', pass: 3, fail: 1, skip: 1, total: 20, active: false, sections: [] },
    r2: { id: 'r2', pass: 5, fail: 0, skip: 0, total: 20, active: true, sections: [] },
    r3: { id: 'r3', pass: 9, fail: 0, skip: 0, total: 9, active: false, sections: [] } };

  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const json = (route, status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  await page.route('**/api/smoke/progress**', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (req.method() === 'DELETE') { state.deletes.push(p); state.runs = []; return json(route, 200, {}); }
    if (p === '/api/smoke/progress') return json(route, 200, state.runs);
    return json(route, 200, detail[p.split('/').pop()] || {});
  });
  await page.route('**/api/autonomous/prds?**', (route) => {
    const started = new Date(now - 30 * 60000).toISOString();
    return json(route, 200, [{ id: 'p884', title: 'ts884 automaton', status: 'running', stories: [{ id: 's1', tasks: [{ id: 't1', title: 'ts884 task', status: 'in_progress', started_at: started }] }] }]);
  });
  for (const u of ['**/api/autonomous/progress/trend*', '**/api/autonomous/shipped/counts*', '**/api/autonomous/release-tags*']) await page.route(u, (route) => json(route, 500, { error: 'injected failure' }));
  await page.route('**/api/sessions**', (route) => {
    if (new URL(route.request().url()).pathname !== '/api/sessions') return route.fallback();
    return json(route, 200, [{ id: 'ab84', full_id: 'ts884-ab84', name: 'ts884 session', state: 'running', backend: 'shell', hostname: 'ts884', task: 'ts884' }]);
  });
  await page.route('**/api/acme/status', (route) => json(route, 200, { enabled: true, domains: [
    { domain: 'issued.example', issued: true, not_after: new Date(now + 30 * 86400000 + 3600000).toISOString() },
    { domain: 'pending.example', in_flight: true },
    { domain: 'none.example', issued: false },
  ] }));
  await page.route('**/api/observer/peers', (route) => json(route, 200, { peers: [{ name: 'ts884-peer', shape: 'agent' }] }));
  await page.route('**/api/observer/peers/*/stats', (route) => json(route, 404, { error: 'no snapshot' }));

  const [en, de, es, fr, ja] = await page.evaluate(() => Promise.all(['en', 'de', 'es', 'fr', 'ja'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  for (const [lang, bundle] of [['de', de], ['es', es], ['fr', fr], ['ja', ja]]) {
    for (const key of KEYS) {
      if (typeof bundle[key] !== 'string' || bundle[key] === '') { bad.push(`${lang}: ${key} is missing`); continue; }
      if (placeholders(bundle[key]) !== placeholders(en[key])) bad.push(`${lang}: ${key} has the placeholders "${placeholders(bundle[key])}", English has "${placeholders(en[key])}"`);
      if (bundle[key] === en[key] && !SAME_IN_OTHERS.includes(key)) bad.push(`${lang}: ${key} is the English text`);
    }
  }
  const seen = [];
  const same = (what, got, key, args, { prefix = '', suffix = '' } = {}) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = prefix + fill(de[key], args) + suffix;
    seen.push({ what, key, got });
    if (got.trim() !== want) bad.push(`${what}: shows "${got.trim()}", want the German "${want}" (${key})`);
    else if (de[key] === en[key] && !SAME_IN_GERMAN[key]) bad.push(`${what}: ${key} is the English text in de`);
  };
  const text = (sel) => page.$eval(sel, (e) => e.textContent);
  const attr = (sel, a) => page.$eval(sel, (e, n) => e.getAttribute(n), a);

  await navigateTo(page, 'dashboard');
  await page.waitForSelector('#dashEditBtn', { timeout: 10000 });
  await page.waitForSelector('#dashCardGrid .dboard-card', { timeout: 15000 });
  same('dashboard title', await text('.dboard-stat-bar > span:first-child'), 'render_dashboard_view_dashboard', [], { prefix: '⬡ ' });
  same('dashboard live tag', await text('.dboard-stat-bar > span:nth-last-of-type(1)'), 'render_dashboard_view_live_ws', []);
  same('dashboard help tip', await attr('.dboard-stat-bar a[target="_blank"]', 'title'), 'dashboard_help_tip', []);
  same('dashboard help label', await attr('.dboard-stat-bar a[target="_blank"]', 'aria-label'), 'progress_help_label', []);
  same('dashboard edit button', await text('#dashEditBtn'), 'action_edit', [], { prefix: '✎ ' });
  await screenshot(page, '01-dashboard-de');

  await page.click('#dashEditBtn');
  same('dashboard edit mode button', await text('#dashEditBtn'), 'action_done', [], { prefix: '✓ ' });
  same('dashboard add card button', await text('#dashAddCardBtn'), 'render_dashboard_view_card', [], { prefix: '+ ' });
  await page.click('#dashAddCardBtn');
  await page.waitForSelector('#dashAddPanel', { timeout: 10000 });
  same('add card panel title', await text('#dashAddPanel > div > span'), 'dash_build_grid_add_card', []);
  await page.click('#dashAddPanel .dboard-add-item:not(.dboard-add-used)', { timeout: 10000 });
  await page.waitForSelector('#dashAddPanel', { state: 'detached', timeout: 5000 });
  await page.waitForSelector('#dashSmokeCard .dash-smoke-purpose', { timeout: 10000 });
  await page.waitForSelector('#dashGanttSvg', { state: 'attached', timeout: 10000 });
  await page.click('#dashEditBtn');
  same('dashboard edit button after editing', await text('#dashEditBtn'), 'action_edit', [], { prefix: '✎ ' });

  await page.waitForFunction(() => document.querySelectorAll('#dashSmokeCard button[title]').length >= 3, null, { timeout: 15000 });
  same('smoke delete run tooltip', await attr('#dashSmokeCard button[title]', 'title'), 'action_delete', []);
  const smokeTexts = await page.$$eval('#dashSmokeCard button', (bs) => bs.map((b) => b.textContent.trim()));
  seen.push({ what: 'smoke buttons', got: smokeTexts });
  const allText = async () => page.$eval('#dashSmokeCard', (e) => e.innerText);
  const listText = await allText();
  const wantExpand = '↑ ' + de.dash_render_smoke_click_run_to_expand;
  seen.push({ what: 'smoke hint', key: 'dash_render_smoke_click_run_to_expand', got: listText });
  if (!listText.includes(wantExpand)) bad.push(`smoke hint: the card shows "${listText}", want "${wantExpand}"`);

  const openRun = async (id, marker) => {
    await page.evaluate((i) => window._smokeSelectRun(i), id);
    await page.waitForFunction((m) => ((document.getElementById('dashSmokeCard') || {}).innerText || '').includes(m), marker, { timeout: 10000 });
  };
  await openRun('r1', '3✓ 1✗ 1⏭');
  let t1 = await allText();
  const wantFailed = '❌ ' + de.projects_gantt_status_failed;
  seen.push({ what: 'smoke failed run', got: t1 });
  if (!t1.includes(wantFailed)) bad.push(`smoke failed run: the card shows "${t1}", want "${wantFailed}"`);
  for (const [key, args] of [['dash_render_smoke_tests_passed', ['3']], ['dash_render_smoke_tests_failed', ['1']], ['dash_render_smoke_tests_skipped', ['1']], ['dash_render_smoke_pending', ['15']]]) {
    const w = fill(de[key], args);
    seen.push({ what: 'smoke ' + key, key, got: t1 });
    if (!t1.includes(w)) bad.push(`smoke ${key}: the card shows "${t1}", want "${w}"`);
    else if (de[key] === en[key]) bad.push(`smoke ${key} is the English text in de`);
  }
  await page.evaluate(() => window._smokSetFilter('pending'));
  const pendingText = await allText();
  const wantPending = '⏳ ' + fill(de.dash_render_smoke_pending, ['15']);
  seen.push({ what: 'smoke pending filter', key: 'dash_render_smoke_pending', got: pendingText });
  if (!pendingText.includes(wantPending)) bad.push(`smoke pending filter: the card shows "${pendingText}", want "${wantPending}"`);
  await page.$eval('#dashSmokeCard', (e) => e.scrollIntoView({ block: 'center' }));
  await screenshot(page, '02-smoke-de');

  await openRun('r2', '5✓ 0✗ 0⏭');
  await page.evaluate(() => window._smokSetFilter('active'));
  const t2 = await allText();
  const wantRunning = '🔄 ' + de.projects_gantt_status_running;
  seen.push({ what: 'smoke running run with an empty filter', got: t2 });
  if (!t2.includes(wantRunning)) bad.push(`smoke running run: the card shows "${t2}", want "${wantRunning}"`);
  if (!t2.includes(de.dash_render_smoke_none)) bad.push(`smoke empty filter: the card shows "${t2}", want "${de.dash_render_smoke_none}"`);

  await page.evaluate(() => window._smokSetFilter('all'));
  await openRun('r3', '9✓ 0✗ 0⏭');
  const t3 = await allText();
  const wantDone = '✅ ' + de.action_done;
  seen.push({ what: 'smoke finished run', got: t3 });
  if (!t3.includes(wantDone)) bad.push(`smoke finished run: the card shows "${t3}", want "${wantDone}"`);

  const delAllSel = '#dashSmokeCard button[onclick="_smokeDeleteAll()"]';
  await page.waitForSelector(delAllSel, { timeout: 10000 });
  const delAllText = (await text(delAllSel)).trim();
  seen.push({ what: 'smoke delete all', got: delAllText });
  if (delAllText !== de.sessions_filters_tag_clear_all) bad.push(`smoke delete all button reads "${delAllText}", want the German "${de.sessions_filters_tag_clear_all}"`);
  await page.click(delAllSel, { timeout: 10000 });
  await page.waitForFunction(() => /release-smoke\.sh/.test((document.getElementById('dashSmokeCard') || {}).innerText || ''), null, { timeout: 10000 });
  const noRuns = await page.$eval('#dashSmokeCard', (e) => e.innerText);
  const wantNoRuns = de.dash_render_smoke_no_runs.replace(/<[^>]+>/g, '');
  seen.push({ what: 'smoke no runs', key: 'dash_render_smoke_no_runs', got: noRuns });
  if (!noRuns.includes(wantNoRuns)) bad.push(`smoke no runs: the card shows "${noRuns}", want "${wantNoRuns}"`);

  await page.waitForSelector('#dashGanttSvg text', { state: 'attached', timeout: 20000 });
  const gantt = await page.$$eval('#dashGanttSvg text', (ts) => ts.map((x) => x.textContent));
  seen.push({ what: 'gantt labels', key: 'draw_gantt_now', got: gantt });
  if (!gantt.includes(de.draw_gantt_now)) bad.push(`gantt: the labels ${JSON.stringify(gantt)} do not hold the German "${de.draw_gantt_now}"`);
  await page.$eval('#dashGanttSvg', (e) => e.scrollIntoView({ block: 'center' }));
  await screenshot(page, '03-gantt-de');

  await page.evaluate(() => window.loadSessionsList());
  await page.waitForFunction(() => /ts884 session/.test((document.getElementById('dashCardGrid') || {}).textContent || ''), null, { timeout: 15000 });
  const tree = await page.$eval('#dashCardGrid', (e) => e.textContent);
  seen.push({ what: 'tree active sessions heading', key: 'dash_render_tree_active_sessions', got: 'in the grid text' });
  if (!tree.includes(de.dash_render_tree_active_sessions)) bad.push(`tree: the grid does not hold the German "${de.dash_render_tree_active_sessions}" above the running session`);
  if (de.dash_render_tree_active_sessions === en.dash_render_tree_active_sessions) bad.push('tree: dash_render_tree_active_sessions is the English text in de');
  await page.$eval('#dashCardGrid', (e) => e.scrollIntoView({ block: 'start' }));
  await screenshot(page, '03b-tree-de');

  await navigateTo(page, 'observer');
  await page.waitForSelector('#acmeHealthList div', { timeout: 15000 });
  const acme = await page.$$eval('#acmeHealthList > div', (ds) => ds.map((d) => d.textContent.replace(/\s+/g, ' ').trim()));
  const wantAcme = [
    ['issued.example', fill(de.load_acme_health_card_expires_in, ['30'])],
    ['pending.example', de.load_acme_health_card_issuing],
    ['none.example', de.load_acme_health_card_not_issued],
  ];
  seen.push({ what: 'certificates card', got: acme });
  for (const [domain, label] of wantAcme) {
    const row = acme.find((r) => r.includes(domain));
    if (!row || !row.includes(label)) bad.push(`certificates card: the row of ${domain} is "${row}", want it to hold "${label}"`);
  }
  await page.waitForSelector('#peerResourceList strong', { timeout: 15000 });
  const peers = await page.$eval('#peerResourceList', (e) => e.innerText);
  seen.push({ what: 'peer resource overview', key: 'load_peer_resource_overview_no_snapshot', got: peers });
  if (!peers.includes(de.load_peer_resource_overview_no_snapshot)) bad.push(`peer overview: shows "${peers}", want the German "${de.load_peer_resource_overview_no_snapshot}"`);
  await screenshot(page, '04-observer-de');

  await page.evaluate(() => { localStorage.removeItem('cs_token'); });
  await page.route('**/api/health', (route) => json(route, 200, { status: 'ok', auth_required: true }));
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#splashTokenInput', { timeout: 20000 });
  same('token prompt title', await text('#splash .splash-title'), 'open_add_server_from_picker_access_token_required', []);
  same('token prompt placeholder', await attr('#splashTokenInput', 'placeholder'), 'open_add_server_from_picker_paste_your_access_token', []);
  same('token prompt button', await text('#splash button.btn-primary'), 'skills_btn_connect', []);
  await screenshot(page, '05-token-prompt-de');

  await saveLog('dashboard-de', JSON.stringify({ deletes: state.deletes, seen }, null, 2));
  if (!state.deletes.includes('/api/smoke/progress')) bad.push('the smoke delete-all button did not call DELETE /api/smoke/progress');
  if (bad.length) throw new Error(`dashboard texts still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-884 ok: ${seen.length} texts of the dashboard, smoke card, timeline, tree, certificates card, peer overview and token prompt show the German values`);
});
