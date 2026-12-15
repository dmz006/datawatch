// TS-871 — Source: operator decision 2026-12-13 to remove the shared-cache sweep setting (CHANGELOG.md, v9.188.x entry).
// The Automata settings tab draws the cleanup_mode row and no row for autonomous.automation.cleanup_shared_cache_sweep.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog, env } from './lib.mjs';

// The select-type rows carry no data-cfg-key, so the control is found by its label.
const CONTROL_LABEL = 'Automaton cleanup (off, report or on';
const REMOVED = 'autonomous.automation.cleanup_shared_cache_sweep';

await runStory(async (page) => {
  await page.goto(env.http, { waitUntil: 'domcontentloaded' });
  await page.evaluate(() => localStorage.setItem('cs_settings_tab', 'automata'));
  await connectToPWA(page);
  await navigateTo(page, 'settings');
  await page.evaluate(() => window.switchSettingsTab && window.switchSettingsTab('automata'));

  // Wait for the control row before any absence check,
  // or the check can pass on a page that has not drawn the tab yet.
  const controlRow = page.locator('.settings-row', { has: page.locator('.settings-label', { hasText: CONTROL_LABEL }) }).first();
  await controlRow.waitFor({ state: 'attached', timeout: 15000 });
  // The proof screenshot must show the control row, not the top of the tab.
  await controlRow.scrollIntoViewIfNeeded();

  const seen = await page.evaluate((removed) => {
    const byKey = document.querySelectorAll(`[onchange*="${removed}"]`).length;
    const byLabel = [...document.querySelectorAll('.settings-row .settings-label')]
      .filter((el) => /Sweep shared temp caches/i.test(el.textContent)).length;
    return { byKey, byLabel };
  }, REMOVED);

  await saveLog('removed-row', JSON.stringify(seen));
  await screenshot(page, '01-automata-settings');
  if (seen.byKey !== 0) throw new Error(`the removed row is still drawn by key: ${seen.byKey} element(s)`);
  if (seen.byLabel !== 0) throw new Error(`the removed row is still drawn by its label: ${seen.byLabel} row(s)`);
  await saveLog('result', 'TS-871: cleanup_mode row renders and the removed shared-cache sweep row is not drawn');
});
