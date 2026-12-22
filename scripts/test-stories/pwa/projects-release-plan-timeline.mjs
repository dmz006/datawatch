#!/usr/bin/env node
// Source: docs/howto/plan-records.md, "Release plans and themes"; operator design 2026-11-27 B (one view).
// Seeds through the REST routes of the runner's sandbox daemon; the timeline reads are not stubbed.
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { env, screenshot } from './lib.mjs';
import { runPerfStory, openPWA, check, skipStory } from './perf-lib.mjs';

const RUN = Date.now().toString(36);
const PROJECT = `gantt-plan-${RUN}`;
const PLAN_TITLE = `Release 10.0 ${RUN}`;
const AUTOMATION = `Chain ${RUN}`;
const THEMES = ['Design work', 'Build work'];
const TITLES = { single: `Single ${RUN}`, first: `Chain first ${RUN}`, second: `Chain second ${RUN}` };

// The browser context's request client accepts the sandbox's self-signed certificate; node's fetch does not.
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

async function seed() {
  // The data dir's worktree base is an allowed project root wherever the checkout and HOME are.
  const dir = path.join(process.env.TEST_DATA, 'prd-worktrees', PROJECT);
  await mkdir(dir, { recursive: true });
  await api('POST', '/api/projects', { name: PROJECT, dir });

  const ids = {};
  for (const [key, title] of Object.entries(TITLES)) {
    const prd = await api('POST', '/api/autonomous/prds', { spec: title, title, project_dir: dir });
    ids[key] = prd.id;
    made.automata.push(prd.id);
  }
  const automation = await api('POST', '/api/automations', {
    name: AUTOMATION,
    project_dir: dir,
    members: [
      { id: 'aaaa0001', prd_id: ids.first, on_complete: 'aaaa0002' },
      { id: 'aaaa0002', prd_id: ids.second },
    ],
  });

  const { plan } = await api('POST', '/api/plans', {
    project: PROJECT, title: PLAN_TITLE, plan_kind: 'release', release: '10.0',
  });
  const ref = encodeURIComponent(plan.id);
  for (const name of THEMES) await api('POST', `/api/plans/${ref}/themes`, { action: 'create', name });
  await api('POST', `/api/plans/${ref}/attach`, { kind: 'automaton', id: ids.single, theme: THEMES[0] });
  await api('POST', `/api/plans/${ref}/attach`, { kind: 'automation', id: automation.id, theme: THEMES[1] });
  return { planId: plan.id, automationId: automation.id, ids };
}

async function cleanup() {
  for (const id of made.automata) await api('DELETE', `/api/autonomous/prds/${encodeURIComponent(id)}`).catch(() => {});
  await api('DELETE', `/api/projects/${PROJECT}`).catch(() => {});
}

await runPerfStory(async (page) => {
  if (!process.env.TEST_DATA) await skipStory('TEST_DATA is not set; run through scripts/run-tests.sh');
  const errors = [];
  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  client = page.request;
  try {
    const { planId, automationId, ids } = await seed();
    const row = (key) => page.locator(`#projectGantt .project-gantt-row[data-key="${key}"]`);
    const shown = (locator, what) => locator.waitFor({ state: 'visible', timeout: 30000 })
      .catch(() => { throw new Error(`not shown: ${what}`); });

    await openPWA(page, { timeout: 60000 });
    // A fresh daemon's error toast lies over the buttons and takes their clicks.
    await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
    await page.evaluate(() => { window.navigate('projects'); });
    await page.locator(`#projectsPicker option[value="${PROJECT}"]`).waitFor({ state: 'attached', timeout: 60000 });
    await page.selectOption('#projectsPicker', PROJECT);
    await page.click('.projects-subtab[data-projects-subtab="gantt"]');

    const planRow = row(`plan:${planId}`);
    await shown(planRow, 'the release plan row in the All view');
    check((await planRow.getAttribute('data-kind')) === 'release_plan', 'the plan row is a release plan row');
    check((await planRow.innerText()).includes(PLAN_TITLE), 'the plan row shows the plan title');

    await planRow.locator('.project-gantt-toggle').click({ timeout: 10000 });
    for (const name of THEMES) {
      await shown(page.locator('#projectGantt .project-gantt-row[data-kind="theme"]', { hasText: name }), `theme header "${name}"`);
    }
    await shown(row(`auto:${ids.single}`), 'the Automaton item of the plan');
    const automationRow = row(`held:${automationId}`);
    await shown(automationRow, 'the Automation item of the plan');

    await automationRow.locator('.project-gantt-toggle').click({ timeout: 10000 })
      .catch(() => { throw new Error('the Automation item cannot be opened to its two Automata'); });
    for (const key of ['first', 'second']) {
      const member = row(`auto:${ids[key]}`);
      await shown(member, `Automaton "${TITLES[key]}" of the Automation item`);
      check((await member.innerText()).includes(TITLES[key]), `the member row shows "${TITLES[key]}"`);
    }
    // The same Automation is also one of the project's plans, so its Automata
    // are opened from both places and only the plan's opening names the plan.
    await api('PUT', `/api/projects/${PROJECT}/arcs`, { arcs: [{ automation_id: automationId }] });
    await page.reload({ waitUntil: 'load' });
    await page.evaluate(() => { window.navigate('projects'); });
    await page.locator(`#projectsPicker option[value="${PROJECT}"]`).waitFor({ state: 'attached', timeout: 60000 });
    await page.selectOption('#projectsPicker', PROJECT);
    await page.click('.projects-subtab[data-projects-subtab="gantt"]');

    const planRow2 = row(`plan:${planId}`);
    await shown(planRow2, 'the release plan row after the reload');
    const expanded = async (r) => (await r.locator('.project-gantt-toggle').getAttribute('aria-expanded')) === 'true';
    if (!(await expanded(planRow2))) await planRow2.locator('.project-gantt-toggle').click({ timeout: 10000 });
    const automationRow2 = row(`held:${automationId}`);
    await shown(automationRow2, 'the Automation item after the reload');
    if (!(await expanded(automationRow2))) await automationRow2.locator('.project-gantt-toggle').click({ timeout: 10000 });
    const memberUnderPlan = row(`auto:${ids.first}`);
    await shown(memberUnderPlan, 'the never-started member opened under the release plan');
    check((await memberUnderPlan.locator('.project-gantt-bar').count()) === 0, 'the never-started member draws no bar under the release plan');
    check((await memberUnderPlan.locator('.project-gantt-planned').count()) === 1, 'the never-started member reads as planned under the release plan');
    if (await expanded(automationRow2)) {
      await automationRow2.locator('.project-gantt-toggle').click({ timeout: 10000 });
      await memberUnderPlan.waitFor({ state: 'hidden', timeout: 10000 });
    }
    const arcRow = row(`arc:${automationId}`);
    await shown(arcRow, 'the same Automation opened as one of the project plans');
    if (!(await expanded(arcRow))) await arcRow.locator('.project-gantt-toggle').click({ timeout: 10000 });
    const memberUnderArc = row(`auto:${ids.first}`);
    await shown(memberUnderArc, 'the never-started member opened under the project plan');
    check((await memberUnderArc.locator('.project-gantt-bar').count()) === 1, 'the member keeps its created-time bar under the project plan');

    await screenshot(page, 'release-plan-timeline');
    check(errors.length === 0, `no page errors (got: ${errors.slice(0, 3).join(' | ')})`);
  } finally {
    await cleanup();
  }
});
