const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

function render(cap, lang = 'en') {
  const s = buildSandbox();
  vm.createContext(s);
  loadScript(path.join(__dirname, 'app.js'), s);
  s._i18n.bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
  s._cap = cap;
  return vm.runInContext('window.capacityCardHtml(_cap)', s);
}

const POOLS = [{ name: 'host', limit: 9, held: 2, external: 0 }];
const LINE = /<div class="cap-title cap-pool-summary">([^<]*)<\/div>/;

// Source: ledger-intent.tsv 10-F049 item 2, "total free slots and which node the next worker takes".
test('TestCapacityCardShowsPoolSummary', async t => {
  await t.test('the free-slot count and the node name show once, above the pools, in the locale', () => {
    const cap = { pools: POOLS, pool_summary: { free_slots: 7, next_node: 'gpu1' } };
    const html = render(cap);
    assert.equal((html.match(/cap-pool-summary/g) || []).length, 1, html);
    assert.equal((LINE.exec(html) || [])[1], 'Free worker slots: 7; next worker node: gpu1', html);
    assert.ok(html.indexOf('cap-pool-summary') < html.indexOf('class="cap-pool"'), 'summary must be above the pools: ' + html);
    assert.equal((LINE.exec(render(cap, 'de')) || [])[1], 'Freie Worker-Slots: 7; Knoten für den nächsten Worker: gpu1');
  });

  await t.test('an empty next_node shows the no-node text', () => {
    const html = render({ pools: POOLS, pool_summary: { free_slots: 0, next_node: '' } });
    assert.equal((LINE.exec(html) || [])[1], 'Free worker slots: 0; next worker node: none', html);
    const ja = render({ pools: POOLS, pool_summary: { free_slots: 0, next_node: '' } }, 'ja');
    assert.equal((LINE.exec(ja) || [])[1], '空きワーカースロット: 0、次のワーカーのノード: なし');
  });

  await t.test('a body without pool_summary renders the card with no summary line', () => {
    const html = render({ pools: POOLS });
    assert.ok(html.includes('2 / 9'), html);
    assert.ok(!html.includes('cap-pool-summary'), html);
  });

  await t.test('the node name is escaped', () => {
    const html = render({ pools: POOLS, pool_summary: { free_slots: 1, next_node: '<img src=x>' } });
    assert.ok(!html.includes('<img'), html);
    assert.ok(html.includes('&lt;img src=x&gt;'), html);
  });
});
