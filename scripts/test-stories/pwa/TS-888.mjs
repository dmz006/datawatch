// TS-888, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, screenshot, saveLog } from './lib.mjs';

const PRD = 'ts888-auto';
const GIB = 1073741824;
const NOW = Date.parse('2026-10-22T15:00:00Z');

const fillNamed = (v, vars = {}) => Object.keys(vars).reduce((s, k) => s.split('{' + k + '}').join(String(vars[k])), v);
const fillPositional = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(String(a)), v);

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

const NODE = (usage, name) => ({ pools: [{ name: 'node:' + name, limit: 4, held: 1, external: 0, usage }] });

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
  let notify = { source: 'automaton', events: ['prd.blocked', 'task.completed'] };
  await page.route('**/api/autonomous/prds/' + PRD, (route) => route.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ id: PRD, title: 'ts888 title', status: 'draft', stories: [], decisions: [], notify_events_effective: notify }),
  }));

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const expectWhole = (what, drawn, key, want, english) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    seen.push({ what, key, want });
    if (!drawn.includes(want)) bad.push(`${what}: the German "${want}" (${key}) is not drawn whole; drawn: ${JSON.stringify(drawn.slice(0, 40))}`);
    if (english !== want && drawn.some((d) => d.includes(english))) bad.push(`${what}: the English "${english}" (${key}) is still drawn`);
  };
  const named = (what, drawn, key, vars) => expectWhole(what, drawn, key, fillNamed(de[key], vars), fillNamed(en[key], vars));
  const positional = (what, drawn, key, args) => expectWhole(what, drawn, key, fillPositional(de[key], args), fillPositional(en[key], args));
  const plain = (what, drawn, key) => expectWhole(what, drawn, key, de[key], en[key]);
  const mount = (html) => page.evaluate((h) => {
    document.getElementById('ts888Host')?.remove();
    const host = document.createElement('div');
    host.id = 'ts888Host';
    host.style.cssText = 'position:fixed;top:0;left:0;right:0;bottom:0;overflow:auto;background:var(--bg,#fff);z-index:9999;padding:12px;';
    host.innerHTML = h;
    document.body.appendChild(host);
  }, html);
  const rowsOf = () => page.evaluate(() => Array.from(document.querySelectorAll('#ts888Host .cap-node-usage')).map((u) => ({
    title: u.getAttribute('title'),
    rows: Array.from(u.children).map((r) => r.textContent.replace(/\s+/g, ' ').trim()),
  })));
  const capacity = (usage, name) => page.evaluate(([c, now]) => window.capacityCardHtml(c, { now }), [NODE(usage, name), NOW]);

  await mount(await capacity({ state: 'pending' }, 'ts888-pending'));
  const pending = (await rowsOf())[0];
  plain('capacity node: checking', pending.rows, 'capacity_node_checking');
  plain('capacity node: usage hint', [pending.title], 'capacity_node_usage_hint');
  await mount(await capacity({ state: 'unreachable', models_supported: true, models: [] }, 'ts888-down'));
  plain('capacity node: unreachable', (await rowsOf())[0].rows, 'capacity_node_unreachable');
  await mount(await capacity({ state: 'ok', models_supported: true, models: [] }, 'ts888-empty'));
  const empty = (await rowsOf())[0];
  plain('capacity node: no model', empty.rows, 'capacity_node_no_model');
  plain('capacity node: no GPU data', empty.rows, 'capacity_node_no_gpu_data');
  await mount(await capacity({
    state: 'ok', models_supported: true,
    models: [
      { name: 'm888a', size_bytes: 3 * GIB, no_expiry: true },
      { name: 'm888b', size_bytes: 2 * GIB, expires_at: '2026-10-22T15:01:30Z' },
      { name: 'm888c', size_bytes: GIB, expires_at: '2026-10-22T14:00:00Z' },
    ],
    gpu: [{ name: 'gpu888', util_pct: 40, mem_used_bytes: 7 * GIB, mem_total_bytes: 80 * GIB }],
  }, 'ts888-busy'));
  const busy = (await rowsOf())[0];
  await screenshot(page, '01-capacity-node-usage-de');
  const model = de.capacity_node_model;
  const inMem = (g) => fillNamed(de.capacity_node_in_memory, { size: g });
  const row = (n, g, when) => `${model}: ${n} — ${inMem(g)} · ${when}`;
  const wholeRows = [
    ['model that stays loaded', row('m888a', '3.0 GiB', de.capacity_node_never_expires), 'capacity_node_never_expires', 'stays loaded'],
    ['model that expires', row('m888b', '2.0 GiB', fillNamed(de.capacity_node_expires, { time: '1m 30s' })), 'capacity_node_expires', 'expires in 1m 30s'],
    ['model expiring now', row('m888c', '1.0 GiB', de.capacity_node_expires_now), 'capacity_node_expires_now', 'expiring now'],
    ['GPU row', `gpu888 · ${fillNamed(de.capacity_node_gpu_util, { pct: 40 })} · ${fillNamed(de.capacity_node_gpu_mem, { used: '7.0 GiB', total: '80.0 GiB' })}`, 'capacity_node_gpu_mem', 'GPU memory 7.0 GiB of 80.0 GiB'],
  ];
  for (const [what, want, key, englishPart] of wholeRows) {
    seen.push({ what: 'capacity node: ' + what, key, want });
    if (!busy.rows.includes(want)) bad.push(`capacity node: ${what}: the German row "${want}" is not drawn whole; drawn: ${JSON.stringify(busy.rows)}`);
    if (busy.rows.some((r) => r.includes(englishPart))) bad.push(`capacity node: ${what}: the English "${englishPart}" is still drawn`);
  }

  await page.evaluate(() => { window._usageBackoff = { status: { holds: [] } }; });
  await mount(await page.evaluate(() => window.usageBackoffCardHtml()));
  const backoff = await page.$eval('#ts888Host', (el, src) => new Function('root', 'return (' + src + ')(root)')(el), shown.toString());
  await screenshot(page, '02-usage-backoff-card-de');
  for (const [what, key] of [
    ['usage back-off: title', 'usage_backoff_card_title'], ['usage back-off: backend', 'usage_backoff_backend'],
    ['usage back-off: minutes', 'usage_backoff_minutes'], ['usage back-off: models', 'usage_backoff_models'],
    ['usage back-off: models placeholder', 'usage_backoff_models_placeholder'], ['usage back-off: reason', 'usage_backoff_reason'],
    ['usage back-off: set', 'usage_backoff_set'], ['usage back-off: clear', 'usage_backoff_clear'], ['usage back-off: hint', 'usage_backoff_models_hint'],
  ]) plain(what, backoff, key);

  await mount(await page.evaluate(([n]) => window.progressCardHtml({
    status: 'ok', group: 'overall',
    data: { generated_at: new Date(n).toISOString(), totals: { prds: 7, tasks_left: 11, running: 1 }, completion: { sample_records: 5, sample_tasks: 6 } },
  }, { now: n }), [NOW]));
  const progress = await page.evaluate(() => ({
    buttons: Array.from(document.querySelectorAll('#ts888Host .progress-group-btn')).map((b) => b.textContent.trim()),
    purpose: document.querySelector('#ts888Host .progress-card-purpose')?.textContent.replace(/\s+/g, ' ').trim() || '',
    basis: document.querySelector('#ts888Host .progress-card-estimate-basis')?.textContent.trim() || '',
  }));
  await screenshot(page, '03-progress-card-de');
  plain('progress card: overall button', progress.buttons, 'progress_group_overall');
  plain('progress card: by project button', progress.buttons, 'progress_group_by_project');
  plain('progress card: by Automation button', progress.buttons, 'progress_group_by_automation');
  plain('progress card: by Automaton button', progress.buttons, 'progress_group_by_automaton');
  positional('progress card: estimate basis', [progress.basis], 'progress_estimate_basis', ['5', '6']);
  const wantPurpose = `${de.progress_purpose} ${de.progress_state_running} · ${fillPositional(de.progress_why_counts, ['7', '11'])} ${de.progress_next_pick}`;
  seen.push({ what: 'progress card: purpose line', key: 'progress_why_counts', want: wantPurpose });
  if (progress.purpose !== wantPurpose) bad.push(`progress card: purpose line is "${progress.purpose}", want the whole German "${wantPurpose}"`);

  for (const [source, key] of [['automaton', 'notify_events_source_automaton'], ['profile', 'notify_events_source_profile'], ['global', 'notify_events_source_global']]) {
    notify = { source, events: ['prd.blocked', 'task.completed'] };
    await page.evaluate((id) => window.renderPRDDetailView(id), PRD);
    await page.waitForFunction(() => document.querySelector('.prd-detail-header-v2'), null, { timeout: 15000 });
    const line = await page.evaluate((label) => {
      const s = Array.from(document.querySelectorAll('.prd-detail-header-v2 strong')).find((e) => e.textContent.trim() === label);
      return s ? s.parentElement.textContent.replace(/\s+/g, ' ').trim() : '';
    }, de.notify_events_label);
    if (source === 'profile') await screenshot(page, '04-automaton-notification-source-de');
    const want = `${de.notify_events_label}: prd.blocked, task.completed (${de[key]})`;
    seen.push({ what: 'Automaton detail: notification source ' + source, key, want });
    if (line !== want) bad.push(`Automaton detail: notification source ${source}: the line is "${line}", want the whole German "${want}"`);
    if (de[key] !== en[key] && line.includes(`(${en[key]})`)) bad.push(`Automaton detail: the English "${en[key]}" (${key}) is still drawn`);
  }

  await saveLog('wrapper-places-de', JSON.stringify(seen, null, 2));
  if (bad.length) throw new Error(`capacity node usage, usage back-off, progress card and Automaton notification source still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-888 ok: ${seen.length} texts of four views show German`);
});
