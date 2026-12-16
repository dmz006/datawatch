// TS-872 — PWA scroll mode on a full-screen session: Page Up and Page Down reach the program, leaving sends no Escape
//
// A full-screen program (the alternate screen) keeps no tmux scrollback, so
// scroll mode must not open tmux copy-mode over it. This story drives that in
// the browser against the sandbox daemon:
//   - an interactive shell session runs a small program that switches to the
//     alternate screen and logs every byte it reads from the terminal,
//   - the scroll button is clicked: nothing reaches the program,
//   - Page Up and Page Down are clicked: the program reads exactly the
//     Page Up and Page Down keys,
//   - Exit Scroll is clicked: the scroll bar goes away and the program reads
//     nothing more (in particular no Escape).
// Runs against the sandbox daemon only (TEST_HTTP / TEST_TOKEN); it refuses
// ports 8080 and 8443, never starts or stops a daemon, and removes the
// session it created at the end. TMUX and TMUX_TMPDIR are dropped from this
// process so nothing inherits them.
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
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
const PAGE_UP = '\x1b[5~';
const PAGE_DOWN = '\x1b[6~';

async function waitFor(fn, what, timeout = 15000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    if (await fn()) return;
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`timed out waiting for ${what}`);
}

const pause = (ms) => new Promise((r) => setTimeout(r, ms));
const show = (s) => JSON.stringify(s);

await runStory(async (page) => {
  await connectToPWA(page);
  // A fresh sandbox daemon shows a migration toast over the toolbar; let clicks through it.
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const api = (route, body) => page.evaluate(async ({ route, body, headers }) => {
    const r = await fetch(route, { method: 'POST', headers, body: JSON.stringify(body) });
    const text = await r.text();
    let json = {};
    try { json = JSON.parse(text); } catch { /* not JSON */ }
    return { ok: r.ok, status: r.status, json, text };
  }, { route, body, headers });

  const dir = await mkdtemp(path.join(os.tmpdir(), 'ts872-'));
  const keysLog = path.join(dir, 'keys.log');
  const read = () => readFile(keysLog, 'latin1').catch(() => null);
  let id = '';
  try {
    const started = await api('/api/sessions/start', { backend: 'shell', name: 'ts-872-fullscreen', project_dir: dir });
    id = started.json.full_id || started.json.id;
    if (!started.ok || !id) throw new Error(`session start failed: ${started.status} ${started.text}`);
    const shortId = started.json.id || id;
    await page.waitForFunction(
      (sid) => ((typeof state !== 'undefined' && state.sessions) || []).some((s) => (s.full_id === sid || s.id === sid) && s.state === 'waiting_input'),
      id, { timeout: 45000 });

    // The program: alternate screen on, raw terminal, every byte read is appended to the log.
    const program = `python3 -c "import os,tty;tty.setraw(0);print('\\x1b[?1049hFULLSCREEN-READY',end='',flush=True);f=open('${keysLog}','ab',0);[f.write(os.read(0,64)) for _ in iter(int,1)]"`;
    const sent = await api('/api/sessions/send', { session_id: id, text: program, source: 'api' });
    if (!sent.ok) throw new Error(`typing the program failed: ${sent.status} ${sent.text}`);
    await waitFor(async () => (await read()) !== null, 'the program to start reading');

    // The daemon sees the alternate screen once it answers a copy-mode request with the full-screen reply.
    await waitFor(async () => {
      const r = await api('/api/command', { text: `tmux-copy-mode ${shortId}` });
      return /Full-screen app/.test(r.json.result || '');
    }, 'the daemon to see the alternate screen');
    if ((await read()) !== '') throw new Error(`the program read input before any scroll click: ${show(await read())}`);

    await page.evaluate((sid) => window.navigate('session-detail', sid), id);
    await page.waitForSelector('#scrollModeBtn', { timeout: 20000 });
    await screenshot(page, '01-full-screen-session');

    await page.click('#scrollModeBtn');
    await page.waitForSelector('#scrollBar .scroll-bar-btn', { timeout: 5000 });
    await pause(1200);
    const afterEnter = await read();
    await saveLog('after-enter', show(afterEnter));
    if (afterEnter !== '') throw new Error(`entering scroll mode sent input to the full-screen program: ${show(afterEnter)}`);

    await page.click('#scrollBar .scroll-bar-btn:has-text("Page Up")');
    await waitFor(async () => (await read()) === PAGE_UP, `the program to read Page Up (read ${show(await read())})`);
    await page.click('#scrollBar .scroll-bar-btn:has-text("Page Down")');
    await waitFor(async () => (await read()) === PAGE_UP + PAGE_DOWN, `the program to read Page Down (read ${show(await read())})`);
    await screenshot(page, '02-after-page-keys');

    await page.click('#scrollBar .scroll-bar-esc');
    await waitFor(() => page.evaluate(() => !document.getElementById('scrollBar') && !state._scrollMode), 'scroll mode to end');
    await pause(1500);
    const afterExit = await read();
    await saveLog('after-exit', show(afterExit));
    if (afterExit !== PAGE_UP + PAGE_DOWN) throw new Error(`leaving scroll mode sent input to the full-screen program: ${show(afterExit)}`);
    await screenshot(page, '03-after-exit');

    await saveLog('result', 'Page Up and Page Down reached the full-screen program; entering and leaving scroll mode sent it nothing');
  } finally {
    if (id) await api('/api/sessions/delete', { id }).catch(() => {});
    await rm(dir, { recursive: true, force: true }).catch(() => {});
  }
});
