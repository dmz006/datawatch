// TS-908, source docs/howto/automation-tab.md "## Opening it, the remembered sub-tab and saved links": header Search opens and closes the Automata filter bar; the Automata tab strip has no Filter button.
import { runStory, connectToPWA, screenshot, waitForSplash } from './lib.mjs';

const WIDTHS = [320, 360, 400, 480, 1280];
const OPEN_AT = new Set([360, 480]);
const SHOTS = { 320: '01-strip-320', 360: '02-filter-open-360', 400: '03-strip-400', 480: '04-filter-open-480', 1280: '05-strip-1280' };
const STRIP = ['automataSelectBtn', 'automataHistoryBtn', 'automataWatchFilterBtn'];

function check(ok, message) {
  if (!ok) throw new Error(message);
}

async function openAutomata(page) {
  await page.evaluate(() => {
    window.navigate('autonomous');
    window.switchAutomataTab('automata');
  });
  await page.waitForFunction(() => state.activeView === 'autonomous' && _automataState.tab === 'automata', null, { timeout: 10000 });
  await page.waitForFunction(() => getComputedStyle(document.getElementById('automataHistoryBtn')).display !== 'none', null, { timeout: 10000 });
}

const barDisplay = (page) => page.evaluate(() => {
  const bar = document.getElementById('automataFilterBar');
  return bar ? getComputedStyle(bar).display : null;
});

async function measure(page) {
  return page.evaluate((ids) => {
    const out = { buttons: {} };
    for (const id of ids.concat(['headerSearchBtn'])) {
      const el = document.getElementById(id);
      if (!el) { out.buttons[id] = null; continue; }
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      out.buttons[id] = { shown: cs.display !== 'none' && r.width > 0, w: Math.round(r.width), h: Math.round(r.height) };
    }
    out.filterBtn = !!document.getElementById('automataFilterBtn');
    const bar = document.querySelector('.automata-tabs-bar');
    out.stripScrollWidth = bar.scrollWidth;
    out.stripClientWidth = bar.clientWidth;
    out.pageOverflowX = document.documentElement.scrollWidth - document.documentElement.clientWidth;
    const h = document.querySelector('.header');
    let lo = -Infinity;
    let hi = Infinity;
    for (const el of h.children) {
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      if (cs.display === 'none' || r.width === 0 || r.height === 0) continue;
      lo = Math.max(lo, r.top);
      hi = Math.min(hi, r.bottom);
    }
    out.headerBand = Math.round(hi - lo);
    return out;
  }, STRIP);
}

async function stripButtonSizes(page, vw, want) {
  await page.setViewportSize({ width: vw, height: 800 });
  await openAutomata(page);
  const m = await measure(page);
  for (const id of STRIP) {
    const b = m.buttons[id];
    check(b && b.shown && want(b), `${vw}px: ${id} is ${b && b.w}x${b && b.h}`);
  }
  return STRIP.map((id) => `${m.buttons[id].w}x${m.buttons[id].h}`).join(' ');
}

async function stripChecks(page, log) {
  for (const vw of WIDTHS) {
    await page.setViewportSize({ width: vw, height: 800 });
    await openAutomata(page);
    if (await barDisplay(page) === 'flex') await page.click('#headerSearchBtn');
    check(await barDisplay(page) === 'none', `${vw}px: the filter bar is open before the first tap`);

    const m = await measure(page);
    check(!m.filterBtn, `${vw}px: the strip still has #automataFilterBtn`);
    for (const id of STRIP) check(m.buttons[id] && m.buttons[id].shown, `${vw}px: ${id} is not shown in the strip`);
    check(m.headerBand > 0, `${vw}px: the header children do not share one row (common band ${m.headerBand}px)`);
    check(m.pageOverflowX <= 0, `${vw}px: the page scrolls sideways by ${m.pageOverflowX}px`);
    for (const id of STRIP) {
      const b = m.buttons[id];
      check(b.w >= 44 && b.h >= 44, `${vw}px: ${id} is ${b.w}x${b.h} on a touch screen, want at least 44x44`);
    }
    log.push(`touch ${vw}px strip scrollWidth ${m.stripScrollWidth} clientWidth ${m.stripClientWidth} headerBand ${m.headerBand} pageOverflowX ${m.pageOverflowX}`);

    await page.click('#headerSearchBtn');
    check(await barDisplay(page) === 'flex', `${vw}px: the first header Search tap does not open #automataFilterBar`);
    if (OPEN_AT.has(vw)) await screenshot(page, SHOTS[vw]);
    await page.click('#headerSearchBtn');
    check(await barDisplay(page) === 'none', `${vw}px: the second header Search tap does not close #automataFilterBar`);
    if (!OPEN_AT.has(vw)) await screenshot(page, SHOTS[vw]);

    if (vw === 360) {
      await page.click('#headerSearchBtn');
      check(await barDisplay(page) === 'flex', '360px: the bar is not open before the reload');
      await page.reload({ waitUntil: 'domcontentloaded' });
      await waitForSplash(page);
      await hideToasts(page);
      await openAutomata(page);
      check(await barDisplay(page) === 'flex', '360px: the open filter bar did not survive a reload');
      await page.click('#headerSearchBtn');
    }
  }
}

const hideToasts = (page) => page.addStyleTag({ content: '.toast-container { display: none !important; }' });

async function ready(page) {
  await connectToPWA(page);
  await hideToasts(page);
}

await runStory(async (page) => {
  await ready(page);
  const log = [];
  log.push(`mouse 360px strip buttons ${await stripButtonSizes(page, 360, (b) => b.w === 40 && b.h === 40)}`);
  log.push(`mouse 1280px strip buttons ${await stripButtonSizes(page, 1280, (b) => b.w === 32 && b.h === 28)}`);

  const context = await page.context().browser().newContext({ ignoreHTTPSErrors: true, viewport: { width: 390, height: 800 }, isMobile: true, hasTouch: true });
  const touch = await context.newPage();
  await ready(touch);
  await stripChecks(touch, log);
  await context.close();
  for (const line of log) console.log(`TS-908 measure: ${line}`);
  console.log(`TS-908 ok: the Automata strip has Select, History and Watch and no Filter button at ${WIDTHS.join(', ')} px, header Search opens and closes the filter bar on each width, the open bar survives a reload, the header is one row and the page does not scroll sideways`);
});
