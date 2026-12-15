// TS-870, source docs/howto/post-ship-hooks.md, built-ins: no registry_row for a new hook, and a kind toggle keeps the built-in.
// Never clicks Save, so the sandbox daemon's saved hook list is not changed for later stories.
import { runStory, connectToPWA, navigateTo, screenshot } from './lib.mjs';

const LIST = '#post_ship_hooks_list';

await runStory(async (page) => {
  await connectToPWA(page);
  await navigateTo(page, 'settings');
  await page.evaluate(() => window.switchSettingsTab('automata'));
  await page.waitForSelector(LIST, { state: 'attached', timeout: 20000 });

  await page.click(`${LIST} ~ div button[onclick="addPostShipHook()"]`, { timeout: 5000 });
  const row = page.locator(`${LIST} > div`).last();
  const builtinSel = row.locator('select[onchange^="_postShipSetBuiltin"]');
  await builtinSel.waitFor({ state: 'visible', timeout: 5000 });

  const values = await builtinSel.locator('option').evaluateAll((opts) => opts.map((o) => o.value));
  if (values.includes('registry_row')) throw new Error('new hook offers registry_row');
  const chosen = await builtinSel.inputValue();
  if (chosen !== 'parity_issue') throw new Error(`new hook starts as ${chosen}, expected parity_issue`);
  await screenshot(page, '01-new-hook');

  if (!values.includes('notify')) throw new Error('builtin list has no notify option');
  await builtinSel.selectOption('notify');
  const kindSel = row.locator('select[onchange^="_postShipSetKind"]');
  await kindSel.selectOption('command');
  await kindSel.selectOption('builtin');
  const kept = await row.locator('select[onchange^="_postShipSetBuiltin"]').inputValue();
  if (kept !== 'notify') throw new Error(`kind toggle lost the built-in: now ${kept}, expected notify`);
  await screenshot(page, '02-kept-after-toggle');

  console.log('TS-870 ok: no registry_row offered; new hook parity_issue; notify kept across a kind toggle');
});
