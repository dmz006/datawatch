#!/usr/bin/env node
/**
 * Settings: the two retired post-ship registry rows say they are retired.
 * tags: surface:pwa feature:settings-registry-retired group:settings
 * Source: HQ-34 — the two registry settings say they are retired.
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
