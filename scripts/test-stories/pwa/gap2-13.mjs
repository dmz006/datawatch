// GAP2-13 — the Capacity card's pool summary line (free worker slots and the
// next worker node), rendered in a real browser through the production path
// window.capacityCardHtml -> capacityPoolSummaryHtml.
//
// The deterministic unit proof lives in internal/server/web/app-capacity-pool-summary.test.js.
// This story checks the rendered text of .cap-pool-summary on the card, at a
// phone width, for a named node, an empty node, and a body without pool_summary.
//
// Exit 0 pass / 1 fail / 2 skip (runPerfStory rules).
//   bash scripts/e2e-pwa.sh gap2-13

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

  console.log(`gap2-13: ${cases.length} cases OK → PASS`);
});
