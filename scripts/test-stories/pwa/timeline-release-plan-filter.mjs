#!/usr/bin/env node
// Source: docs/howto/automata-timeline.md, "Release plans".
// Seeds through the REST routes of the runner's sandbox daemon; the timeline reads are not stubbed.
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { env, screenshot } from './lib.mjs';
import { runPerfStory, openPWA, check, skipStory } from './perf-lib.mjs';

const RUN = Date.now().toString(36);
const PROJECT = `tl-plan-${RUN}`;
const PLAN_TITLE = `Ten ${RUN}`;
const AUTOMATION = `Chain ${RUN}`;

// The browser context's request client accepts the sandbox's self-signed certificate; node's fetch does not.
let client;

async function api(method, p, body) {
  const r = await client.fetch(env.tls + p, { method, headers: { Authorization: `Bearer ${env.token}` }, data: body });
  const text = await r.text();
  if (!r.ok()) throw new Error(`${method} ${p} -> ${r.status()}: ${text.slice(0, 200)}`);
  try { return JSON.parse(text); } catch { return text; }
}

const made = { automata: [] };

async function seed() {
  // The data dir's worktree base is an allowed project root wherever the checkout and HOME are.
  const dir = path.join(process.env.TEST_DATA, 'prd-worktrees', PROJECT);
  await mkdir(dir, { recursive: true });
  await api('POST', '/api/projects', { name: PROJECT, dir });

  const ids = {};
  for (const key of ['direct', 'chained', 'loose']) {
    const prd = await api('POST', '/api/autonomous/prds', { spec: `${key} ${RUN}`, title: `${key} ${RUN}`, project_dir: dir });
    ids[key] = prd.id;
    made.automata.push(prd.id);
  }
  const automation = await api('POST', '/api/automations', { name: AUTOMATION, project_dir: dir, members: [{ id: 'aaaa0001', prd_id: ids.chained }] });

  const { plan } = await api('POST', '/api/plans', { project: PROJECT, title: PLAN_TITLE, plan_kind: 'release', release: '10.0' });
  const ref = encodeURIComponent(plan.id);
  await api('POST', `/api/plans/${ref}/themes`, { action: 'create', name: 'Work' });
  await api('POST', `/api/plans/${ref}/attach`, { kind: 'automaton', id: ids.direct, theme: 'Work' });
  await api('POST', `/api/plans/${ref}/attach`, { kind: 'automation', id: automation.id, theme: 'Work' });
  return { planId: plan.id, ids };
}

async function cleanup() {
  for (const id of made.automata) await api('DELETE', `/api/autonomous/prds/${encodeURIComponent(id)}`).catch(() => {});
  await api('DELETE', `/api/projects/${PROJECT}`).catch(() => {});
}

await runPerfStory(async (page) => {
  if (!process.env.TEST_DATA) await skipStory('TEST_DATA is not set; run through scripts/run-tests.sh');
  client = page.request;
  const errors = [], urls = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('request', (r) => { if (r.url().includes('/api/autonomous/timeline')) urls.push(r.url().split('/api/')[1]); });
  try {
    const { planId, ids } = await seed();
    const off = await api('GET', '/api/autonomous/timeline');
    const on = await api('GET', '/api/autonomous/timeline?release_plans=true');
    check(!('release_plans' in off), 'REST off carries no release_plans key');
    const plan = (on.release_plans || []).find((p) => p.id === planId);
    check(!!plan, 'REST on lists the release plan');
    check(!!plan && plan.automaton_ids.includes(ids.direct), 'the directly held Automaton is in the plan ids');
    check(!!plan && plan.automaton_ids.includes(ids.chained), 'the Automation-held Automaton is in the plan ids');
    check(!!plan && !plan.automaton_ids.includes(ids.loose), 'the loose Automaton is not in the plan ids');

    await openPWA(page, { timeout: 60000 });
    // A fresh daemon's error toast lies over the buttons and takes their clicks.
    await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
    await page.evaluate(() => { window.navigate('dashboard'); });
    const card = page.locator('#dashTimelineCard');
    const box = card.locator('input[data-tl-filter="release_plans"]');
    await box.waitFor({ state: 'visible', timeout: 60000 });
    await card.locator(`[data-automaton-id="${ids.direct}"]`).first().waitFor({ timeout: 30000 });
    check(!(await box.isChecked()), 'unchecked at first');
    check((await card.locator('.timeline-release-plan').count()) === 0, 'no heading at first');
    check(!urls.some((u) => u.includes('release_plans')), 'no parameter while off');

    await box.check();
    // The sandbox may hold plans of earlier stories; this run's heading is the one with its title.
    const head = card.locator('.timeline-release-plan', { hasText: PLAN_TITLE });
    await head.first().waitFor({ timeout: 30000 });
    const text = await head.first().innerText();
    check(text.includes(`${PLAN_TITLE} (10.0)`), 'the heading shows the plan title and release');
    check((await head.locator(`[data-automaton-id="${ids.direct}"]`).count()) === 1, 'the direct Automaton is under the heading');
    check((await head.locator(`[data-automaton-id="${ids.chained}"]`).count()) === 1, 'the Automation-held Automaton is under the heading');
    check((await head.locator(`[data-automaton-id="${ids.loose}"]`).count()) === 0, 'the loose Automaton is not under the heading');
    check((await card.locator(`[data-automaton-id="${ids.loose}"]`).count()) === 1, 'the loose Automaton is still drawn');
    await page.waitForTimeout(3000);
    check(await box.isChecked(), 'still checked after repaints');

    await page.evaluate(() => { window.navigate('projects'); });
    await page.evaluate(() => { window.navigate('dashboard'); });
    await head.first().waitFor({ timeout: 30000 });
    check(await box.isChecked(), 'kept after leaving the dashboard and returning');

    await head.first().scrollIntoViewIfNeeded();
    await screenshot(page, 'timeline-release-plan-filter');
    await box.uncheck();
    await head.first().waitFor({ state: 'detached', timeout: 30000 });
    check(errors.length === 0, `no page errors (${errors.slice(0, 3).join(' | ')})`);
  } finally {
    await cleanup();
  }
});
