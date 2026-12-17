// TS-876 — PWA: the update overlay and the About update line read the active locale bundle
// Source: recorded decision q-18f1d907fc124bc28106 (2026-12-16): code and value, translated in every language;
// card FX-TR-UPDATE-RESTART: the update screens get a non-English browser story, and an unknown phase passes through untranslated.
import https from 'node:https';
import { runStory, connectToPWA, navigateTo, waitForSplash, screenshot, env, sandboxTlsAgent } from './lib.mjs';

const LANG = 'de';

function getJson(pathname) {
  return new Promise((resolve, reject) => {
    const req = https.get(new URL(pathname, env.tls), { agent: sandboxTlsAgent(), headers: { Authorization: `Bearer ${env.token}` } }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        if (res.statusCode !== 200) return reject(new Error(`GET ${pathname} -> ${res.statusCode}`));
        try {
          resolve(JSON.parse(Buffer.concat(chunks).toString('utf8')));
        } catch (e) {
          reject(new Error(`GET ${pathname} is not JSON: ${e.message}`));
        }
      });
    });
    req.on('error', reject);
    req.setTimeout(30000, () => req.destroy(new Error(`GET ${pathname} timed out`)));
  });
}

// The story computes expected strings itself, filling the %N$s slots the way the app's t() does (app.js:258).
function fill(s, vars) {
  return s.replace(/%(\d+)\$[sd]/g, (_, n) => String(vars[Number(n) - 1]));
}

function check(ok, message) {
  if (!ok) throw new Error(message);
}

const line = (b, resp) => resp === null
  ? b.settings_check_failed
  : resp.status === 'update_available'
    ? fill(b.update_available_line, [resp.latest_version, resp.current_version])
    : fill(b.update_up_to_date_line, [resp.current_version]);

await runStory(async (page) => {
  await connectToPWA(page);
  // A fresh daemon's startup notices lie over the tabs and buttons and would take the clicks.
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const bundle = await getJson(`/locales/${LANG}.json`);
  const en = await getJson('/locales/en.json');

  try {
    // The app's picker persists the locale to localStorage and reloads; do the same so the bundle loads.
    await page.evaluate((lang) => localStorage.setItem('datawatch.locale', lang), LANG);
    await page.reload({ waitUntil: 'domcontentloaded' });
    await waitForSplash(page);
    // t() answers English until the locale bundle is in; gate on the app's own ready flag.
    await page.waitForFunction(() => window._i18n?.ready === true, null, { timeout: 15000 });

    // Create and read in one page call: the app's WS-open path removes a self-update
    // overlay it can see, so no app tick may run between the two.
    const texts = await page.evaluate((d) => {
      handleUpdateProgress(d);
      return {
        title: document.getElementById('updTitle')?.textContent,
        phase: document.getElementById('updPhase')?.textContent,
        meta: document.getElementById('updMeta')?.textContent,
      };
    }, { version: '1.2.3', phase: 'downloading', downloaded: 512 * 1024, total: 1024 * 1024 });
    const wantTitle = fill(bundle.update_overlay_title, ['v1.2.3']);
    check(texts.title === wantTitle, `overlay title is ${JSON.stringify(texts.title)}, want ${JSON.stringify(wantTitle)}`);
    check(texts.phase === bundle.update_phase_downloading,
      `overlay phase is ${JSON.stringify(texts.phase)}, want ${JSON.stringify(bundle.update_phase_downloading)}`);
    const wantMeta = fill(bundle.update_progress_pct, ['50', '512.0 KB', '1.0 MB']);
    check(texts.meta === wantMeta, `overlay meta is ${JSON.stringify(texts.meta)}, want ${JSON.stringify(wantMeta)}`);
    check(bundle.update_phase_downloading !== en.update_phase_downloading,
      `the ${LANG} bundle matches English; the story needs a real translation`);
    await screenshot(page, '01-overlay-downloading');

    // app.js:2348 — an unknown phase passes through untranslated; no locale key is invented for it.
    const weirdPhase = await page.evaluate(() => {
      handleUpdateProgress({ version: '1', phase: 'weird' });
      return document.getElementById('updPhase')?.textContent;
    });
    check(weirdPhase === 'weird', `unknown phase shows ${JSON.stringify(weirdPhase)}, want "weird"`);
    await screenshot(page, '02-overlay-weird-phase');

    // The failed frame keeps the Go error in the meta line (data, untranslated); only the phase word comes from the bundle.
    const failed = await page.evaluate(() => {
      handleUpdateProgress({ version: '1', phase: 'failed', code: 'update_failed', args: ['boom: no such release'] });
      return {
        phase: document.getElementById('updPhase')?.textContent,
        meta: document.getElementById('updMeta')?.textContent,
      };
    });
    check(failed.phase === bundle.update_phase_failed,
      `failed phase is ${JSON.stringify(failed.phase)}, want ${JSON.stringify(bundle.update_phase_failed)}`);
    check(failed.meta === 'boom: no such release', `failed meta is ${JSON.stringify(failed.meta)}, want the Go error text`);
    await screenshot(page, '03-overlay-failed');

    await page.evaluate(() => document.getElementById('updateProgressOverlay')?.remove());

    await navigateTo(page, 'settings');
    await page.click('.settings-tab-btn[data-tab="about"]');
    let resp = null;
    try { resp = await getJson('/api/update/check'); } catch { resp = null; }
    const want = line(bundle, resp);
    const english = line(en, resp);
    check(want !== english, `the ${LANG} check line matches English; the story needs a real translation`);

    await page.click('#aboutUpdate button[onclick="checkForUpdate()"]');
    await page.waitForFunction((exp) => document.getElementById('aboutUpdate')?.textContent.includes(exp), want, { timeout: 30000 });
    const aboutText = (await page.evaluate(() => document.getElementById('aboutUpdate').textContent)).trim();
    check(aboutText.includes(want), `About line is ${JSON.stringify(aboutText)}, want ${JSON.stringify(want)}`);
    check(!aboutText.includes(english), `About line is English, not ${LANG}: ${JSON.stringify(aboutText)}`);
    await screenshot(page, '04-about-update-line');
  } finally {
    // Later stories share this daemon.
    await page.evaluate(() => localStorage.removeItem('datawatch.locale')).catch(() => {});
  }
});
