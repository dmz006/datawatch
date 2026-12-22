#!/usr/bin/env node
/**
 * REL-HQ34-B4-52 — the two retired registry Settings rows say they are retired.
 * tags: surface:pwa feature:settings-registry-retired group:settings
 *
 * In REL-HQ34-B4-52 the registry_file and registry_row_pattern rows in the
 * Post-ship hooks card were retired — no ship reads them any more — and the
 * Settings card was reworded to say so:
 *   · both labels carry "(retired: no ship reads it)"
 *       (en.json settings_post_ship_registry_file /
 *        settings_post_ship_registry_row_pattern), and
 *   · both rows show the shared hint "Retired: no ship reads this field."
 *       (en.json settings_post_ship_registry_file_hint /
 *        settings_post_ship_registry_row_pattern_hint).
 *
 * Before the change the labels read "Registry file (the file whose row the
 * registry_row hook marks shipped; …)" / "Registry row pattern (the text that
 * must match exactly one row; …)" and the hints were "Relative to the project
 * root." / "The hook marks the matched row's status cell shipped with the
 * version." — so this story FAILS on the base and PASSES once the retired
 * wording is present.
 *
 * The Post-ship hooks card lives in the **Automata** settings tab (the fields
 * are under autonomous.merge_pipeline.post_ship.*), rendered by GENERAL_CONFIG
 * as one .settings-row per field (label <div class="settings-label"> + the
 * data-cfg-key <input> + a 10px hint <div>). We locate each row by its
 * data-cfg-key and assert on the row's label + hint text. Those texts are in
 * the DOM as soon as the card is rendered, regardless of which settings tab is
 * currently visible, so this story waits for the inputs to be *attached* (not
 * "visible") and, for a clean evidence screenshot, best-effort activates the
 * tab that actually hosts the card.
 *
 * Sandbox only: the base URL + token come from TEST_HTTP / TEST_TOKEN (set by
 * scripts/e2e-pwa.sh); it runs against the runner's isolated daemon, never the
 * production daemon.
 */
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const ROW_KEYS = [
  'autonomous.merge_pipeline.post_ship.registry_file',
  'autonomous.merge_pipeline.post_ship.registry_row_pattern',
];
const LABEL_NEEDLE = 'retired: no ship reads it';
const HINT_NEEDLE = 'retired: no ship reads this field';

await runStory(async (page) => {
  await connectToPWA(page);
  await navigateTo(page, 'settings');

  await page.waitForSelector(`input[data-cfg-key="${ROW_KEYS[0]}"]`, { state: 'attached', timeout: 20000 });

  await page.evaluate((key) => {
    if (typeof window.switchSettingsTab !== 'function') return;
    const sec = document.querySelector(`input[data-cfg-key="${key}"]`)?.closest('.settings-section');
    if (sec && sec.dataset.group) window.switchSettingsTab(sec.dataset.group);
  }, ROW_KEYS[0]).catch(() => {});

  const findings = await page.evaluate(
    ({ rowKeys, labelNeedle, hintNeedle }) => {
      const out = [];
      for (const key of rowKeys) {
        let label = '';
        let rowText = '';
        let present = false;
        for (const inp of document.querySelectorAll(`input[data-cfg-key="${key}"]`)) {
          const row = inp.closest('.settings-row');
          const labelEl = row ? row.querySelector('.settings-label') : null;
          const lt = (labelEl ? labelEl.textContent : '') || '';
          const rt = (row ? row.textContent : (inp.parentElement ? inp.parentElement.textContent : '')) || '';
          if (!present) { label = lt; rowText = rt; present = true; }
          if (lt.toLowerCase().includes(labelNeedle)) { label = lt; rowText = rt; break; }
        }
        if (!present) {
          out.push({ key, present: false, label: '', labelOk: false, hintOk: false });
          continue;
        }
        out.push({
          key,
          present: true,
          label,
          labelOk: label.toLowerCase().includes(labelNeedle),
          hintOk: rowText.toLowerCase().includes(hintNeedle),
        });
      }
      return out;
    },
    { rowKeys: ROW_KEYS, labelNeedle: LABEL_NEEDLE, hintNeedle: HINT_NEEDLE },
  );

  await saveLog('registry-retired-rows', JSON.stringify(findings, null, 2));
  await screenshot(page, 'registry-retired-rows');

  const failures = [];
  for (const f of findings) {
    if (!f.present) {
      failures.push(`${f.key}: the Settings row is not found in the Post-ship hooks card (card/config missing?)`);
      continue;
    }
    if (!f.labelOk) {
      failures.push(`${f.key}: label does not carry the retired wording (got "${f.label}", want one containing "${LABEL_NEEDLE}")`);
    }
    if (!f.hintOk) {
      failures.push(`${f.key}: row does not show the retired hint (want text containing "${HINT_NEEDLE}")`);
    }
  }

  if (failures.length) {
    await saveLog('result', 'FAIL:\n' + failures.join('\n'));
    throw new Error(failures.join('  |  '));
  }

  await saveLog(
    'result',
    'PASS: both registry rows (registry_file, registry_row_pattern) show the ' +
      'retired label + hint in the Post-ship hooks card (Automata settings tab)',
  );
});
