// TS-904, source docs/pwa-setup.md "Expand window entry": the Expand window entry of the More menu widens the app on wide screens, is absent at 600 px and narrower, and the header row has no expand button at any width.
import { runStory, connectToPWA, screenshot, waitForSplash } from './lib.mjs';

function check(ok, message) {
  if (!ok) throw new Error(message);
}

const appWidth = (page) => page.evaluate(() => document.querySelector('.app').getBoundingClientRect().width);

async function openMore(page) {
  await page.click('#headerOverflowBtn');
  await page.waitForFunction(() => !document.getElementById('headerOverflowMenu').hidden, null, { timeout: 5000 });
}

async function closeMore(page) {
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => document.getElementById('headerOverflowMenu').hidden, null, { timeout: 5000 });
}

async function entryShown(page) {
  return page.evaluate(() => {
    const e = document.getElementById('headerOverflowExpand');
    return !e.hidden && getComputedStyle(e).display !== 'none';
  });
}

async function headerOneRow(page) {
  return page.evaluate(() => {
    const h = document.querySelector('.header');
    const tops = [];
    for (const el of h.children) {
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      if (cs.display === 'none' || cs.visibility === 'hidden' || r.width === 0 || r.height === 0) continue;
      tops.push(r.top + r.height / 2);
    }
    tops.sort((a, b) => a - b);
    let rows = tops.length ? 1 : 0;
    for (let i = 1; i < tops.length; i++) if (tops[i] - tops[i - 1] > 12) rows += 1;
    const scrollsSideways = document.documentElement.scrollWidth > document.documentElement.clientWidth;
    return { rows, scrollsSideways, centres: tops.map((t) => Math.round(t)) };
  });
}

await runStory(async (page) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await connectToPWA(page);
  await page.addStyleTag({ content: '.toast-container { display: none !important; }' });
  await page.evaluate(() => window.navigate('sessions'));
  await page.waitForFunction(() => state.activeView === 'sessions', null, { timeout: 10000 });

  check(!(await page.locator('#headerFullscreenBtn').isVisible()), 'the row expand button is visible at 1280 px');
  await openMore(page);
  check(await entryShown(page), 'the Expand window entry is missing at 1280 px');
  check((await page.textContent('#headerOverflowExpand')).trim() === 'Expand window', 'the entry does not read Expand window before the first tap');
  const before = await appWidth(page);
  check(before <= 480, `the card is ${before} px wide before the tap, want at most 480`);
  await screenshot(page, '01-expand-1280');

  await page.click('#headerOverflowExpand');
  await page.waitForFunction(() => document.getElementById('headerOverflowMenu').hidden, null, { timeout: 5000 });
  await page.waitForFunction(() => document.documentElement.classList.contains('pwa-expanded'), null, { timeout: 5000 });
  const expanded = await appWidth(page);
  check(expanded > 480, `the page is ${expanded} px wide after the tap, want past 480`);
  await openMore(page);
  check((await page.textContent('#headerOverflowExpand')).trim() === 'Restore window size', 'the entry does not read Restore window size while expanded');
  await screenshot(page, '02-expanded-1280');
  await closeMore(page);

  await page.reload({ waitUntil: 'domcontentloaded', timeout: 20000 });
  await waitForSplash(page);
  await page.waitForFunction(() => state.connected === true, null, { timeout: 20000 });
  check((await appWidth(page)) > 480, 'the expanded state did not survive a reload');
  await openMore(page);
  check((await page.textContent('#headerOverflowExpand')).trim() === 'Restore window size', 'after a reload the entry does not read Restore window size');
  await page.click('#headerOverflowExpand');
  await page.waitForFunction(() => !document.documentElement.classList.contains('pwa-expanded'), null, { timeout: 5000 });
  check((await appWidth(page)) <= 480, 'the card did not return to 480 px on the second tap');

  await page.setViewportSize({ width: 601, height: 800 });
  await openMore(page);
  check(await entryShown(page), 'the Expand window entry is missing at 601 px');
  await screenshot(page, '05-entry-601');
  await closeMore(page);

  await page.setViewportSize({ width: 600, height: 800 });
  await page.waitForFunction(() => document.getElementById('headerOverflowExpand').hidden, null, { timeout: 5000 });
  check(!(await page.locator('#headerFullscreenBtn').isVisible()), 'the row expand button is visible at 600 px');

  for (const [w, shot] of [[480, '03-no-entry-480'], [360, null], [320, '04-no-entry-320']]) {
    await page.setViewportSize({ width: w, height: 800 });
    await openMore(page);
    check(!(await entryShown(page)), `the Expand window entry is shown at ${w} px`);
    const row = await headerOneRow(page);
    check(row.rows === 1, `the header is ${row.rows} rows at ${w} px, want one (centres ${row.centres})`);
    check(!row.scrollsSideways, `the page scrolls sideways at ${w} px`);
    if (shot) await screenshot(page, shot);
    await closeMore(page);
  }
  check(!(await page.locator('#headerFullscreenBtn').isVisible()), 'the row expand button is visible at 320 px');
  console.log('TS-904 ok: the More menu holds Expand window above 600 px only (absent at 600, 480, 360, 320), tapping it widens the card past 480 px and reads Restore window size, the expanded state survives a reload, the row has no expand button, and the header stays one row with no sideways scroll at 320 to 480 px');
});
