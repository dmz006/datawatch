import os from 'node:os';
import { runStory, connectToPWA, screenshot, saveLog, env } from './lib.mjs';

delete process.env.TMUX;
delete process.env.TMUX_TMPDIR;

for (const base of [env.http, env.tls]) {
  const port = new URL(base).port;
  if (port === '8080' || port === '8443') {
    throw new Error(`refusing to run against production port ${port}: ${base}`);
  }
}

const headers = { 'Content-Type': 'application/json', Authorization: `Bearer ${env.token}` };
const BACKDROP = '#sessionsSheetBackdrop';
const BUTTON = '#sessionsFiltersBtn';

const WIDTHS = [
  { width: 320, height: 640, paths: ['button', 'x', 'backdrop'], refresh: 'stalled' },
  { width: 400, height: 800, paths: ['button', 'x', 'backdrop'], refresh: 'running' },
  { width: 1280, height: 800, paths: ['button', 'x', 'escape', 'outside'], refresh: 'waiting_input' },
];

// Source: docs/howto/sessions-tiles-and-grouping.md, "The Filters sheet": The same button toggles it closed again — and so does a tap outside the sheet, its close button, or Escape
await runStory(async (page) => {
  await connectToPWA(page);

  const api = (path, body) => page.evaluate(async ({ path, body, headers }) => {
    const r = await fetch(path, { method: 'POST', headers, body: JSON.stringify(body) });
    const text = await r.text();
    let json = {};
    try { json = JSON.parse(text); } catch { /* not JSON */ }
    return { ok: r.ok, status: r.status, json, text };
  }, { path, body, headers });

  const inState = (id, want) => page.waitForFunction(
    ({ id, want }) => ((typeof state !== 'undefined' && state.sessions) || []).some((s) => s.full_id === id && (!want || s.state === want)),
    { id, want }, { timeout: 45000 });

  const created = [];
  const done = [];
  try {
    for (const name of ['ts-940-one', 'ts-940-two']) {
      const r = await api('/api/sessions/start', {
        task: 'bash --norc', name, backend: 'shell', project_dir: os.tmpdir(), effort: 'quick',
      });
      const id = r.json.full_id || r.json.id;
      if (!r.ok || !id) throw new Error(`session start ${name} failed: ${r.status} ${r.text}`);
      created.push(id);
    }
    for (const id of created) await inState(id, 'waiting_input');

    await page.evaluate(() => {
      localStorage.setItem('datawatch.locale', 'en');
      localStorage.setItem('cs_sessions_view_mode', 'list');
      localStorage.setItem('cs_active_view', 'sessions');
    });

    const openSessions = async () => {
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.waitForFunction(() => typeof state !== 'undefined' && state.sessions.length >= 2, null, { timeout: 20000 });
      await page.evaluate(() => navigate('sessions'));
      await page.waitForSelector('.session-card', { state: 'visible' });
    };

    const tapAtButton = async () => {
      const box = await page.evaluate((sel) => document.querySelector(sel).getBoundingClientRect().toJSON(), BUTTON);
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    };

    const open = async () => {
      await page.click(BUTTON);
      await page.waitForSelector(`${BACKDROP} .sessions-sheet`, { state: 'visible' });
    };

    const close = {
      button: tapAtButton,
      x: () => page.click('.sessions-sheet-close'),
      escape: () => page.keyboard.press('Escape'),
      backdrop: () => page.mouse.click(5, 5),
      outside: () => page.mouse.click(40, 400),
    };

    const assertClosed = async (what) => {
      try {
        await page.waitForSelector(BACKDROP, { state: 'detached', timeout: 3000 });
      } catch {
        await screenshot(page, 'failed-still-open');
        throw new Error(`the sheet is still on screen after ${what}`);
      }
      const expanded = await page.getAttribute(BUTTON, 'aria-expanded');
      if (expanded !== 'false') throw new Error(`aria-expanded=${expanded} after ${what}`);
      await page.click('.session-card .task', { timeout: 5000 });
      await page.waitForFunction(() => state.activeView === 'session-detail', null, { timeout: 5000 });
      await page.evaluate(() => navigate('sessions'));
      await page.waitForSelector('.session-card', { state: 'visible' });
      done.push(what);
    };

    for (const vp of WIDTHS) {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await openSessions();
      for (const path of vp.paths) {
        await open();
        if (path === 'button' && vp.width === 320) await screenshot(page, '01-open-320');
        if (path === 'button' && vp.width === 1280) await screenshot(page, '03-open-1280');
        await close[path]();
        await assertClosed(`${path} at ${vp.width}px`);
        if (path === 'button' && vp.width === 320) await screenshot(page, '02-closed-320');
        if (path === 'button' && vp.width === 1280) await screenshot(page, '04-closed-1280');
      }

      await open();
      const target = created[1];
      const set = await api('/api/sessions/state', { id: target, state: vp.refresh });
      if (!set.ok) throw new Error(`set state failed: ${set.status} ${set.text}`);
      await inState(target, vp.refresh);
      await page.click('.sessions-sheet-close');
      await assertClosed(`close button after a live refresh at ${vp.width}px`);
    }

    await saveLog('result', done.join('\n'));
  } finally {
    await page.evaluate(() => { try { localStorage.removeItem('datawatch.locale'); localStorage.removeItem('cs_sessions_view_mode'); } catch { /* ignore */ } }).catch(() => {});
    for (const id of created) await api('/api/sessions/delete', { id }).catch(() => {});
  }
});
