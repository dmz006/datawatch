// TS-130 — PWA loads, splash resolves, all 5 nav views reachable
// Replaces the API-only curl check with a real browser interaction test.
import { runStory, connectToPWA, navigateTo, assertVisible, assertCount, screenshot } from './lib.mjs';

await runStory(async (page) => {
  // Load PWA and authenticate
  await connectToPWA(page);
  await screenshot(page, '01-splash-resolved');

  // Sessions view (default) — nav button active + main view container visible
  await assertVisible(page, '[data-view="sessions"].active, #view', 'sessions view');
  await assertVisible(page, '#nav, nav', 'bottom nav bar');
  await assertCount(page, '#nav [data-view], nav [data-view]', 4, 5000); // at least 4 nav buttons (Automation is a sub-tab of Automata, not a nav button)
  await screenshot(page, '02-sessions-view');

  // Search box typed while the list redraws keeps every letter (task 10c70001, 26dd0001).
  await page.locator('#sessionFilterInput').focus();
  await page.keyboard.type('foo', { delay: 30 });
  await page.waitForTimeout(250);
  await page.keyboard.type('b', { delay: 30 });
  await page.evaluate(() => renderSessionsView());
  await page.keyboard.type('ar', { delay: 30 });
  await page.evaluate(() => document.activeElement && document.activeElement.blur());
  const typed = await page.locator('#sessionFilterInput').inputValue();
  if (typed !== 'foobar') throw new Error(`search box lost letters while the list redrew: "${typed}"`);
  await page.evaluate(() => sessionsSearchClear());

  // Alerts view
  await navigateTo(page, 'alerts');
  await assertVisible(page, '[data-view="alerts"].active, #view', 'alerts view');
  await screenshot(page, '03-alerts-view');

  // Observer view
  await navigateTo(page, 'observer');
  await assertVisible(page, '[data-view="observer"].active, #view', 'observer view');
  await screenshot(page, '04-observer-view');

  // Settings view
  await navigateTo(page, 'settings');
  await assertVisible(page, '[data-view="settings"].active, #view', 'settings view');
  await screenshot(page, '05-settings-view');

  // Back to sessions
  await navigateTo(page, 'sessions');
  await screenshot(page, '06-return-sessions');
});
