// TS-907, source docs/howto/pause-new-work.md "Pause": the Pause control shows its word only on screens wider than 600 px; narrower it is the icon, whose colour and tooltip still say paused.
import { runStory, connectToPWA, screenshot, env } from './lib.mjs';

const WIDTHS = [320, 360, 400, 480, 481, 520, 599, 600, 601, 700, 1280];
const VIEWS = [{ name: 'sessions', view: 'sessions' }, { name: 'session', view: 'session-detail' }, { name: 'automata', view: 'autonomous' }, { name: 'settings', view: 'settings' }];
const SHOTS = { 320: '01-paused-320', 400: '02-paused-400', 480: '03-paused-480', 600: '04-paused-600', 601: '05-paused-601', 1280: '06-paused-1280' };

function check(ok, message) {
  if (!ok) throw new Error(message);
}

async function api(page, method, p, body) {
  const r = await page.request.fetch(env.tls + p, {
    method,
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${env.token}` },
    data: body === undefined ? undefined : JSON.stringify(body),
    ignoreHTTPSErrors: true,
  });
  const text = await r.text();
  let parsed = text;
  try { parsed = text ? JSON.parse(text) : null; } catch { /* plain text */ }
  return { status: r.status(), body: parsed };
}

function mustOK(res, what) {
  if (res.status < 200 || res.status > 299) throw new Error(`${what}: HTTP ${res.status} ${JSON.stringify(res.body).slice(0, 200)}`);
  return res.body;
}

async function setPaused(page, paused) {
  if (paused) mustOK(await api(page, 'POST', '/api/pause', { scope: 'global', reason: 'TS-907 pause icon', actor: 'web' }), 'pause');
  else mustOK(await api(page, 'POST', '/api/pause/resume', { all: true, actor: 'web' }), 'resume');
  await page.evaluate(() => window.pauseRefresh());
  await page.waitForFunction((want) => (document.getElementById('headerPauseLabel').textContent !== '') === want, paused, { timeout: 10000 });
}

async function goTo(page, view, sessionId) {
  await page.evaluate(([v, id]) => { if (v === 'session-detail') window.navigate(v, id); else window.navigate(v); }, [view, sessionId]);
  await page.waitForFunction((v) => state.activeView === v, view, { timeout: 10000 });
  await page.waitForFunction(() => getComputedStyle(document.getElementById('headerRefreshSpinner')).display === 'none', null, { timeout: 15000 });
}

function measurePause() {
  const btn = document.getElementById('headerPauseBtn');
  const label = document.getElementById('headerPauseLabel');
  const h = document.querySelector('.header');
  const r = btn.getBoundingClientRect();
  const cs = getComputedStyle(btn);
  return {
    width: r.width,
    height: r.height,
    labelDisplay: getComputedStyle(label).display,
    labelText: label.textContent,
    ariaLabel: btn.getAttribute('aria-label'),
    title: btn.title,
    color: cs.color,
    opacity: cs.opacity,
    headerHeight: Math.round(h.getBoundingClientRect().height),
    headerScroll: h.scrollWidth > h.clientWidth,
    headerNumbers: `${h.scrollWidth} > ${h.clientWidth}`,
    pageScroll: document.documentElement.scrollWidth > document.documentElement.clientWidth,
  };
}

await runStory(async (page) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await connectToPWA(page);
  await page.addStyleTag({ content: '.toast-container { display: none !important; }' });
  await page.waitForFunction(() => state.connected === true, null, { timeout: 20000 });

  const bundles = await page.evaluate(async () => {
    const en = await fetch('/locales/en.json', { cache: 'reload' }).then((r) => r.json());
    return { en };
  });

  const started = mustOK(await api(page, 'POST', '/api/sessions/start', {
    task: 'ts907-pause-icon', name: 'ts907-session', backend: 'shell',
    project_dir: process.env.TMPDIR || '/tmp', effort: 'quick',
  }), 'start session');
  const sid = started.full_id || started.id;
  const idleAt = {};
  let cases = 0;
  try {
    for (const paused of [true, false]) {
      await setPaused(page, paused);
      for (const w of WIDTHS) {
        await page.setViewportSize({ width: w, height: 800 });
        for (const v of VIEWS) {
          await goTo(page, v.view, sid);
          const m = await page.evaluate(measurePause);
          const where = `${v.name} at ${w}px, ${paused ? 'paused' : 'idle'}`;
          const bad = [];
          if (w <= 600 && m.labelDisplay !== 'none') bad.push(`the word is shown (${m.labelDisplay})`);
          if (w > 600 && paused && (m.labelDisplay === 'none' || m.labelText !== bundles.en.pause_badge_paused)) bad.push(`the Paused word is not shown (${m.labelDisplay}, "${m.labelText}")`);
          if (w > 600 && !paused && m.labelText !== '') bad.push(`the word reads "${m.labelText}" while idle`);
          if (w <= 600 && (Math.abs(m.width - 44) > 0.5 || Math.abs(m.height - 44) > 0.5)) bad.push(`the icon is ${m.width.toFixed(1)}x${m.height.toFixed(1)}`);
          if (paused && m.ariaLabel !== bundles.en.pause_badge_title_paused) bad.push(`the name is "${m.ariaLabel}"`);
          if (paused && m.title !== bundles.en.pause_badge_title_paused) bad.push(`the tooltip is "${m.title}"`);
          if (m.headerScroll) bad.push(`the header scrolls sideways (${m.headerNumbers})`);
          if (m.pageScroll) bad.push('the page scrolls sideways');
          if (m.headerHeight !== 56) bad.push(`the header is ${m.headerHeight}px high, not one 56px row`);
          if (bad.length) throw new Error(`${where}: ${bad.join('; ')}`);
          if (paused && v.name === 'sessions' && SHOTS[w]) await screenshot(page, SHOTS[w]);
          if (w === 320 || w === 600) {
            idleAt[`${w}-${v.name}-${paused ? 'paused' : 'idle'}`] = { color: m.color, opacity: m.opacity };
          }
          cases += 1;
        }
      }
    }
    for (const w of [320, 600]) {
      for (const v of VIEWS) {
        const p = idleAt[`${w}-${v.name}-paused`];
        const i = idleAt[`${w}-${v.name}-idle`];
        check(p && i && p.color !== i.color && p.opacity !== i.opacity, `at ${w}px on ${v.name} the icon looks the same idle (${i && i.color}, ${i && i.opacity}) and paused (${p && p.color}, ${p && p.opacity})`);
      }
    }
  } finally {
    await setPaused(page, false).catch(() => {});
    await api(page, 'POST', '/api/sessions/delete', { id: sid }).catch(() => {});
  }
  console.log(`TS-907 ok: the Pause word is hidden at 600 px and narrower and shown while paused at 601 and 1280 px on ${VIEWS.length} pages, the icon is 44x44 below 601 px, its colour and opacity tell paused from idle at 320 and 600 px, its name and tooltip are the paused sentence while paused, and the header is one row with no sideways scroll in ${cases} cases`);
});
