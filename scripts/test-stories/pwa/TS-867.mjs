#!/usr/bin/env node
// Source: docs/howto/plan-records.md, "The Plans browser": each Automaton, Automation and finding row has Remove and Move to another plan.
// Source: docs/howto/plan-records.md, "Rolling plan status up from the work": a set by hand badge shows when the status was written by hand and nothing is linked; built work reads Built, awaiting proof.
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { env, screenshot } from './lib.mjs';
import { runPerfStory, openPWA, check, skipStory } from './perf-lib.mjs';

const RUN = Date.now().toString(36);
const PROJECT = `plan-move-${RUN}`;
let client;

async function api(method, pathAndQuery, body) {
  const r = await client.fetch(env.tls + pathAndQuery, {
    method,
    headers: { Authorization: `Bearer ${env.token}` },
    data: body,
  });
  const text = await r.text();
  if (!r.ok()) throw new Error(`${method} ${pathAndQuery} -> ${r.status()}: ${text.slice(0, 200)}`);
  try { return JSON.parse(text); } catch { return text; }
}

const made = { automata: [] };

async function newPlan(title) {
  const { plan } = await api('POST', '/api/plans', { project: PROJECT, title: `${title} ${RUN}` });
  return plan.id;
}
const attach = (plan, kind, id) => api('POST', `/api/plans/${encodeURIComponent(plan)}/attach`, { kind, id });
const automataOf = async (plan) => (await api('GET', `/api/plans/${encodeURIComponent(plan)}/automata`)).automata.map((a) => a.id);
const automationsOf = async (plan) => {
  const r = await api('GET', `/api/plans/${encodeURIComponent(plan)}/themes`);
  return r.unplaced.filter((i) => i.kind === 'automation').map((i) => i.id);
};
const findingsOf = async (plan) => {
  const r = await api('GET', `/api/plan-records/browse?project=${PROJECT}&kind=finding&limit=500`);
  return (r.records || []).filter((f) => f.plan_id === plan).map((f) => f.id);
};

async function seed() {
  const dir = path.join(process.env.TEST_DATA, 'prd-worktrees', PROJECT);
  await mkdir(dir, { recursive: true });
  await api('POST', '/api/projects', { name: PROJECT, dir });
  const automata = [];
  for (const n of ['one', 'two', 'three', 'four', 'member']) {
    const title = `Step ${n} ${RUN}`;
    const prd = await api('POST', '/api/autonomous/prds', { spec: title, title, project_dir: dir });
    automata.push(prd.id);
    made.automata.push(prd.id);
  }
  const member = automata.pop();
  const chains = [];
  for (const n of ['removed', 'moved']) {
    const a = await api('POST', '/api/automations', {
      name: `Chain ${n} ${RUN}`, project_dir: dir,
      members: chains.length ? [] : [{ id: 'aaaa0001', prd_id: member }],
    });
    chains.push(a.id);
  }
  const src = await newPlan('Source plan');
  const dst = await newPlan('Target plan');
  const old = await newPlan('Archived plan');
  await api('POST', `/api/plans/${encodeURIComponent(old)}/archive`, { reason: 'story' });
  for (const id of automata) await attach(src, 'automaton', id);
  for (const id of chains) await attach(src, 'automation', id);
  const findings = [];
  for (const n of ['removed', 'moved']) {
    const r = await api('POST', '/api/plan-records/findings', { project: PROJECT, title: `Finding ${n} ${RUN}` });
    const id = (r.record || r.finding || r).id;
    findings.push(id);
    await attach(src, 'finding', id);
  }
  return { src, dst, old, automata, chains, findings };
}

async function cleanup() {
  for (const id of made.automata) await api('DELETE', `/api/autonomous/prds/${encodeURIComponent(id)}`).catch(() => {});
  await api('DELETE', `/api/projects/${PROJECT}`).catch(() => {});
}

await runPerfStory(async (page) => {
  if (!process.env.TEST_DATA) await skipStory('TEST_DATA is not set; run through scripts/run-tests.sh');
  const errors = [];
  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  page.on('dialog', (d) => { errors.push(`unexpected dialog: ${d.message()}`); d.dismiss(); });
  client = page.request;
  try {
    const s = await seed();
    const [a1, a2, a3, a4] = s.automata;
    const rowOf = (selector) => page.locator(`.plans-browser-plan[data-plan="${s.src}"] ${selector}`);
    const automaton = (id) => rowOf(`.plans-browser-automaton[data-automaton="${id}"]`);
    const automation = (id) => rowOf(`.plans-browser-automation[data-automation="${id}"]`);
    const finding = (id) => rowOf(`.plans-browser-linked[data-record="${id}"]`);
    const settled = () => page.waitForFunction(() => !_plansBrowser.rowBusy, null, { timeout: 30000 });
    const remove = async (row) => {
      await row.locator('.plans-row-remove').click({ timeout: 30000 });
      await row.waitFor({ state: 'detached', timeout: 30000 });
      await settled();
    };
    const choose = async (row) => {
      await row.locator('.plans-row-move').click({ timeout: 30000 });
      await row.locator('.plans-row-move-select').selectOption(s.dst, { timeout: 30000 });
    };
    const move = async (row) => {
      await choose(row);
      await row.locator('.plans-row-move-go').click({ timeout: 10000 });
      await row.waitFor({ state: 'detached', timeout: 30000 });
      await settled();
    };
    const same = (got, want, what) => check(JSON.stringify(got) === JSON.stringify(want), `${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);

    await openPWA(page, { timeout: 60000 });
    await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
    await page.evaluate(() => { window.navigate('projects'); });
    await page.locator(`#projectsPicker option[value="${PROJECT}"]`).waitFor({ state: 'attached', timeout: 60000 });
    await page.selectOption('#projectsPicker', PROJECT);
    await page.click('.projects-subtab[data-projects-subtab="plans"]');
    await page.locator(`.plans-browser-plan[data-plan="${s.src}"] .plans-browser-toggle`).click({ timeout: 30000 });
    await automaton(a1).waitFor({ state: 'visible', timeout: 30000 });

    await automaton(a1).locator('.plans-row-move').click();
    const select = automaton(a1).locator('.plans-row-move-select');
    await select.waitFor({ state: 'visible', timeout: 30000 });
    const offered = await select.locator('option').evaluateAll((os) => os.map((o) => o.value).filter(Boolean));
    same(offered, [s.dst], 'the chooser offers the other live plan only');

    const wide = page.viewportSize();
    await page.setViewportSize({ width: 360, height: 800 });
    const boxes = await automaton(a1).evaluate((el) => {
      const r = el.getBoundingClientRect();
      return [...el.querySelectorAll('.plans-browser-row-actions button, .plans-browser-row-actions select')]
        .map((c) => { const b = c.getBoundingClientRect(); return b.left >= r.left - 1 && b.right <= r.right + 1; });
    });
    check(boxes.length === 3 && boxes.every(Boolean), `at phone width the controls stay inside the row (${JSON.stringify(boxes)})`);
    check(await automaton(a1).evaluate((el) => el.scrollWidth <= el.clientWidth + 1), 'at phone width the row does not scroll sideways');
    await automaton(a1).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await screenshot(page, 'plan-row-move-phone');
    if (wide) await page.setViewportSize(wide);
    await automaton(a1).locator('.plans-row-move-cancel').click();

    await remove(automaton(a1));
    same(await automataOf(s.src), [a2, a3, a4], 'Remove detaches the Automaton');
    await move(automaton(a2));
    same(await automataOf(s.src), [a3, a4], 'Move takes the Automaton out of its plan');
    same(await automataOf(s.dst), [a2], 'Move attaches the Automaton to the chosen plan');

    const [c1, c2] = s.chains;
    await remove(automation(c1));
    same(await automationsOf(s.src), [c2], 'Remove detaches the Automation');
    await move(automation(c2));
    same(await automationsOf(s.dst), [c2], 'Move attaches the Automation to the chosen plan');

    const [f1, f2] = s.findings;
    await remove(finding(f1));
    same((await findingsOf(s.src)).filter((id) => s.findings.includes(id)), [f2], 'Remove detaches the finding');
    await move(finding(f2));
    same((await findingsOf(s.dst)).filter((id) => s.findings.includes(id)), [f2], 'Move attaches the finding to the chosen plan');

    const target = `/api/plans/${encodeURIComponent(s.dst)}/attach`;
    await page.route((u) => u.pathname === target, (route) => route.fulfill({
      status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'the story refuses this attach' }),
    }));
    await choose(automaton(a3));
    await automaton(a3).locator('.plans-row-move-go').click();
    const notice = page.locator('.plans-browser-notice');
    await notice.filter({ hasText: 'the story refuses this attach' }).waitFor({ state: 'visible', timeout: 30000 });
    await settled();
    check((await notice.innerText()).includes('It is back in its plan.'), 'the refusal says the Automaton is back');
    same(await automataOf(s.src), [a3, a4], 'a refused move leaves the Automaton at its earlier place');

    await screenshot(page, 'plan-row-move-refused');

    const bare = await newPlan('Hand status bare');
    const held = await newPlan('Hand status linked');
    const builtPrd = await api('POST', '/api/autonomous/prds', {
      spec: `Built ${RUN}`, title: `Built ${RUN}`, project_dir: path.join(process.env.TEST_DATA, 'prd-worktrees', PROJECT),
    });
    made.automata.push(builtPrd.id);
    await attach(held, 'automaton', builtPrd.id);
    const json = (route, body) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
    await page.route((u) => u.pathname === `/api/projects/${PROJECT}/plans`, async (route) => {
      const body = await (await route.fetch()).json();
      for (const pl of [...(body.plans || []), ...((body.backlog || {}).plans || [])]) if (pl.id === bare || pl.id === held) pl.set_by_hand = true;
      await json(route, body);
    });
    await page.route((u) => u.pathname === `/api/plans/${held}/automata`, async (route) => {
      const body = await (await route.fetch()).json();
      for (const a of body.automata || []) { a.state = 'built_awaiting_proof'; a.run = 'built'; }
      await json(route, body);
    });
    await page.evaluate(() => _plansBrowserLoad(false));
    const plan = (id) => page.locator(`.plans-browser-plan[data-plan="${id}"]`);
    await plan(held).waitFor({ state: 'visible', timeout: 30000 });
    await page.locator('.plans-browser-backlog-toggle').click({ timeout: 30000 });
    await plan(bare).locator('.plans-browser-by-hand').waitFor({ state: 'visible', timeout: 30000 });
    same(await plan(held).locator('.plans-browser-by-hand').count(), 0, 'a plan with linked work shows no set by hand badge');
    same(await plan(bare).locator('.plans-browser-by-hand').count(), 1, 'a plan with nothing linked shows the set by hand badge');
    await plan(held).locator('.plans-browser-toggle').click({ timeout: 30000 });
    const builtRun = plan(held).locator(`.plans-browser-automaton[data-automaton="${builtPrd.id}"] .plans-browser-run`);
    await builtRun.waitFor({ state: 'visible', timeout: 30000 });
    same((await builtRun.innerText()).trim(), 'Built, awaiting proof', 'a built Automaton row reads Built, awaiting proof and never a key');
    await builtRun.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await screenshot(page, 'plan-row-built-label');
    check(errors.length === 0, `no page errors (got: ${errors.slice(0, 3).join(' | ')})`);
  } finally {
    await cleanup();
  }
});
