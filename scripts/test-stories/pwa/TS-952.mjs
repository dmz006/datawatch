// Source: ledger-intent.tsv 10-F049 item 2 (Capacity card pool summary line), story TS-952.

import { runPerfStory, openPWA, check } from './perf-lib.mjs';

const POOLS = [{ name: 'host', limit: 9, held: 2, external: 0 }];

runPerfStory(async (page) => {
  await openPWA(page);
  await page.setViewportSize({ width: 390, height: 844 });

  check(await page.evaluate(() => typeof window.capacityCardHtml === 'function'),
    'window.capacityCardHtml must exist in the PWA (feature present)');

  const cases = [
    { label: 'named node', cap: { pools: POOLS, pool_summary: { free_slots: 7, next_node: 'gpu1' } },
      want: 'Free worker slots: 7; next worker node: gpu1' },
    { label: 'empty node', cap: { pools: POOLS, pool_summary: { free_slots: 0, next_node: '' } },
      want: 'Free worker slots: 0; next worker node: none' },
    { label: 'no pool_summary', cap: { pools: POOLS }, want: null },
  ];

  const reports = await page.evaluate((list) => {
    return list.map(c => {
      const el = document.createElement('div');
      el.style.width = '360px';
      el.style.overflow = 'hidden';
      el.innerHTML = window.capacityCardHtml(c.cap, { showEmpty: true });
      document.body.appendChild(el);
      const nodes = el.querySelectorAll('.cap-pool-summary');
      const text = nodes.length ? nodes[0].textContent.trim() : null;
      const overflow = el.scrollWidth - el.clientWidth;
      const above = nodes.length
        ? !!(nodes[0].compareDocumentPosition(el.querySelector('.cap-pool') || el) & Node.DOCUMENT_POSITION_FOLLOWING)
        : true;
      el.remove();
      return { label: c.label, count: nodes.length, text, overflow, above };
    });
  }, cases);

  for (let i = 0; i < cases.length; i++) {
    const want = cases[i].want;
    const r = reports[i];
    if (want === null) {
      check(r.count === 0, `${r.label}: no .cap-pool-summary element when pool_summary is absent (found ${r.count})`);
    } else {
      check(r.count === 1, `${r.label}: exactly one .cap-pool-summary element (found ${r.count})`);
      check(r.text === want, `${r.label}: text is "${want}" (got "${r.text}")`);
      check(r.above === true, `${r.label}: summary sits above the pools`);
    }
    check((r.overflow || 0) <= 2, `${r.label}: no horizontal overflow at 360px (overflow=${r.overflow})`);
  }

  console.log(`TS-952: ${cases.length} cases OK → PASS`);
});
