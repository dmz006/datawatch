// TS-903, source docs/howto/multi-servers.md "Phone-width header": the More menu is on every page and width and holds Identity and Help.
import { runStory, connectToPWA, screenshot, env } from './lib.mjs';

const WIDTHS = [320, 360, 400, 480, 1280];
const NARROW = 480;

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

async function goTo(page, where, sessionId) {
  const view = where === 'session' ? 'session-detail' : (where === 'automata' ? 'autonomous' : (where === 'settings' ? 'settings' : 'sessions'));
  await page.evaluate(([v, id]) => { if (v === 'session-detail') window.navigate(v, id); else window.navigate(v); }, [view, sessionId]);
  await page.waitForFunction((v) => state.activeView === v, view, { timeout: 10000 });
  await page.waitForFunction(() => getComputedStyle(document.getElementById('headerRefreshSpinner')).display === 'none', null, { timeout: 15000 });
}

function measureHeader() {
  const h = document.querySelector('.header');
  const hr = h.getBoundingClientRect();
  const kids = [];
  for (const el of h.children) {
    const cs = getComputedStyle(el);
    const r = el.getBoundingClientRect();
    if (cs.display === 'none' || cs.visibility === 'hidden' || r.width === 0 || r.height === 0) continue;
    kids.push({ id: el.id || el.className || el.tagName, left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height });
  }
  const more = document.getElementById('headerOverflowBtn');
  const help = document.getElementById('headerOverflowHelp');
  const identity = document.getElementById('headerOverflowIdentity');
  return {
    kids,
    height: hr.height,
    headerTop: hr.top,
    headerBottom: hr.bottom,
    scrollWidth: h.scrollWidth,
    clientWidth: h.clientWidth,
    docScrollWidth: document.documentElement.scrollWidth,
    docClientWidth: document.documentElement.clientWidth,
    moreHidden: more.hidden,
    helpHidden: help ? help.hidden : null,
    identityExists: !!identity,
  };
}

function rowViolations(m, width) {
  const bad = [];
  const ids = m.kids.map((k) => k.id);
  for (const k of m.kids) {
    if (k.top < m.headerTop - 0.5 || k.bottom > m.headerBottom + 0.5) bad.push(`${k.id} sits outside the one header row (${k.top.toFixed(1)}..${k.bottom.toFixed(1)} of ${m.headerTop.toFixed(1)}..${m.headerBottom.toFixed(1)})`);
    if (k.left < -0.5 || k.right > width + 0.5) bad.push(`${k.id} is outside the screen (${k.left.toFixed(1)}..${k.right.toFixed(1)} of ${width})`);
  }
  if (!ids.includes('headerOverflowBtn')) bad.push('the More button is not in the row');
  if (ids.includes('headerIdentityBtn') || ids.includes('headerHelpLink')) bad.push('Identity or Help is still in the row');
  const more = m.kids.find((k) => k.id === 'headerOverflowBtn');
  if (more && (more.width < 43.5 || more.height < 43.5)) bad.push(`the More button is ${more.width.toFixed(1)}x${more.height.toFixed(1)}`);
  const last = m.kids[m.kids.length - 1];
  if (!last || last.id !== 'serverPickerBtn') bad.push(`the last control is ${last && last.id}, not serverPickerBtn`);
  if (m.scrollWidth > m.clientWidth) bad.push(`the header scrolls sideways (${m.scrollWidth} > ${m.clientWidth})`);
  if (m.docScrollWidth > m.docClientWidth) bad.push(`the page scrolls sideways (${m.docScrollWidth} > ${m.docClientWidth})`);
  if (m.moreHidden) bad.push('the More button is hidden');
  return bad;
}

await runStory(async (page) => {
  await page.addInitScript(() => {
    window.__online = true;
    Object.defineProperty(navigator, 'onLine', { get: () => window.__online, configurable: true });
    const Native = window.WebSocket;
    window.__sockets = [];
    window.WebSocket = class extends Native {
      constructor(...a) { super(...a); window.__sockets.push(this); }
    };
  });
  await page.setViewportSize({ width: 390, height: 800 });
  await connectToPWA(page);
  await page.addStyleTag({ content: '.toast-container { display: none !important; }' });
  await page.waitForFunction(() => window.__sockets.some((s) => s.readyState === 1) && state.connected === true, null, { timeout: 20000 });
  await page.waitForFunction(() => window._i18n && window._i18n.ready && state.connected === true, null, { timeout: 20000 });


  const started = mustOK(await api(page, 'POST', '/api/sessions/start', {
    task: 'ts903-more-menu-fixture', name: 'ts903-session', backend: 'shell',
    project_dir: process.env.TMPDIR || '/tmp', effort: 'quick',
  }), 'start session');
  const sid = started.full_id || started.id;
  const menuState = () => page.evaluate(() => {
    const menu = document.getElementById('headerOverflowMenu');
    const btn = document.getElementById('headerOverflowBtn');
    return {
      shown: !menu.hidden && getComputedStyle(menu).display !== 'none',
      expanded: btn.getAttribute('aria-expanded'),
      entries: Array.from(menu.querySelectorAll('.header-overflow-item')).filter((e) => getComputedStyle(e).display !== 'none').map((e) => e.id),
      active: document.activeElement && document.activeElement.id,
    };
  });
  const pages = ['sessions', 'session', 'automata', 'settings', 'new'];
  const height = {};
  try {
    for (const w of WIDTHS) {
      await page.setViewportSize({ width: w, height: 800 });
      for (const where of pages) {
        if (where === 'new') {
          await goTo(page, 'sessions', sid);
          await page.evaluate(() => window.openNewSessionModal());
        } else {
          await goTo(page, where, sid);
        }
        const label = `${where} at ${w}px`;
        const expand = w > 600 ? ['headerOverflowExpand'] : [];
        const m = await page.evaluate(measureHeader);
        const bad = rowViolations(m, w);
        if (height[w] === undefined) height[w] = m.height;
        if (m.height !== height[w]) bad.push(`the header is ${m.height}px high, not ${height[w]}px at ${w}px`);
        if (bad.length) throw new Error(`${label}: ${bad.join('; ')}`);
        const forced = await page.evaluate(() => ['headerIdentityBtn', 'headerHelpLink'].filter((id) => {
          const el = document.getElementById(id);
          const before = el.style.display;
          el.style.display = 'inline-flex';
          const shown = getComputedStyle(el).display !== 'none';
          el.style.display = before;
          return shown;
        }));
        check(forced.length === 0, `${label}: the stylesheet lets ${JSON.stringify(forced)} back into the row`);
        const btnBox = await page.locator('#headerOverflowBtn').boundingBox();
        check(btnBox && btnBox.width >= 43.5 && btnBox.height >= 43.5, `${label}: the More button box is ${JSON.stringify(btnBox)}`);
        if (where === 'new') {
          const shown = await page.evaluate(() => Array.from(document.querySelectorAll('.header-overflow-item')).filter((e) => getComputedStyle(e).display !== 'none').map((e) => e.id));
          check(JSON.stringify(shown) === JSON.stringify(['headerOverflowIdentity', ...expand]), `${label}: the menu entries are ${JSON.stringify(shown)}, want no Help entry`);
          if (w === 1280) await screenshot(page, '05-more-new-1280');
          await page.evaluate(() => window.closeNewSessionModal());
          const after = await page.evaluate(() => Array.from(document.querySelectorAll('.header-overflow-item')).filter((e) => getComputedStyle(e).display !== 'none').map((e) => e.id));
          check(JSON.stringify(after) === JSON.stringify(['headerOverflowIdentity', 'headerOverflowHelp', ...expand]), `${label}: after closing the panel the menu entries are ${JSON.stringify(after)}, want Identity and Help back`);
          continue;
        }

        await page.click('#headerOverflowBtn');
        let ms = await menuState();
        const wantIds = ['headerOverflowIdentity', 'headerOverflowHelp', ...expand];
        check(ms.shown && JSON.stringify(ms.entries) === JSON.stringify(wantIds), `${label}: the menu shows ${JSON.stringify(ms.entries)} after a tap, want ${JSON.stringify(wantIds)}`);
        check(ms.active === 'headerOverflowIdentity', `${label}: focus is on ${ms.active}`);
        if (where === 'automata' && w === 360) await screenshot(page, '02-more-open-360');
        if (where === 'sessions' && w === 320) await screenshot(page, '01-more-sessions-320');
        if (where === 'settings' && w === NARROW) await screenshot(page, '04-more-settings-480');
        if (where === 'automata' && w === 400) await screenshot(page, '03-more-automata-400');

        const attrs = await page.evaluate(() => {
          const a = document.getElementById('headerOverflowHelp');
          return { href: a.getAttribute('href'), target: a.getAttribute('target'), rel: a.getAttribute('rel') };
        });
        check(attrs.target === '_blank' && attrs.rel === 'noopener' && attrs.href && attrs.href.startsWith('/diagrams.html#'), `${label}: the Help entry is ${JSON.stringify(attrs)}`);

        await page.keyboard.press('Escape');
        ms = await menuState();
        check(!ms.shown && ms.expanded === 'false' && ms.active === 'headerOverflowBtn', `${label}: after Escape ${JSON.stringify(ms)}`);
        await page.click('#headerOverflowBtn');
        await page.mouse.click(Math.max(1, w - 4), 790);
        ms = await menuState();
        check(!ms.shown, `${label}: an outside tap did not close the menu`);
        await page.focus('#headerOverflowBtn');
        await page.keyboard.press('Enter');
        check((await menuState()).shown, `${label}: Enter did not open the menu`);
        await page.keyboard.press('Escape');
        await page.focus('#headerOverflowBtn');
        await page.keyboard.press('Space');
        check((await menuState()).shown, `${label}: Space did not open the menu`);
        await page.click('#headerOverflowIdentity');
        await page.waitForSelector('#identityWizardModal', { state: 'visible', timeout: 10000 });
        check(!(await menuState()).shown, `${label}: choosing Identity left the menu open`);
        await page.evaluate(() => document.getElementById('identityWizardModal').remove());
      }
    }
  } finally {
    await api(page, 'POST', '/api/sessions/delete', { id: sid }).catch(() => {});
  }
  console.log(`TS-903 ok: the More button is in the row on Sessions, a session page, Automata, Settings and New session at 320, 360, 400, 480 and 1280 px; it opens, closes and works by tap, Enter and Space; Identity opens the wizard; Help has the page address; New session has no Help entry.`);
});
