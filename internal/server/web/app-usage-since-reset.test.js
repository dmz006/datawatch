// Every burn the web app draws says what it is based on and since which reset,
// and a burn nothing measures reads "unknown", never 0.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');
const { workedExampleBody } = require('./usage-calculator-fixture');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const KEYS = ['usage_calc_basis_tokens', 'usage_calc_basis_readings', 'usage_calc_basis_reading',
  'usage_calc_basis_readings_and_tokens', 'usage_calc_basis_unknown', 'usage_calc_unknown',
  'usage_page_verdict_burn_unknown', 'burn_guard_tokens_since_reset'];
const bundle = l => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', `${l}.json`), 'utf8'));
const EN = bundle('en');

function run(expr, body) {
  const sandbox = buildSandbox();
  sandbox.window.fetch = url => Promise.reject(new Error('filtered: ' + url));
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox._i18n.bundle = JSON.parse(JSON.stringify(EN));
  delete sandbox.window._listLoaders.automation_usage;
  sandbox._body = body;
  return vm.runInContext(expr, sandbox);
}
const before = key => EN[key].split('%1$s')[0];

test('the page, the verdict and the burn card say what the burn is based on', () => {
  const body = workedExampleBody({ advice: { burn_basis: 'tokens' } });
  for (const expr of ['window.usageCalcFrameHtml(_body, {})', '_usageCalcVerdictHtml(_body, "pace-gauge")',
    'window.usageCalcCardForType("usage-burn", _body.advice)']) {
    assert.ok(run(expr, body).includes(before('usage_calc_basis_tokens')), expr);
  }
});

test('an estimated week shows its burn although it has no day totals', () => {
  const body = workedExampleBody({ advice: { estimated: true, daily: [], burn_basis: 'tokens' } });
  const html = run('window.usageCalcCardForType("usage-burn", _body.advice)', body);
  assert.ok(html.includes('data-card="burn"') && !html.includes('data-bar='), html);
});

test('an unknown burn reads unknown on every view, never a figure', () => {
  const body = workedExampleBody({ advice: {
    percent: 0, burn_unknown: true, burn_basis: 'unknown', verdict: '', verdict_avg: '', recent_fallback: true,
    recent_burn_per_24h: 0, week_avg_burn_per_24h: 0, projected_end_recent: 0, projected_end_avg: 0,
  } });
  const frame = run('window.usageCalcFrameHtml(_body, {})', body);
  assert.ok(frame.includes(EN.usage_page_verdict_burn_unknown.replace('%1$s', '0')), 'the sentence');
  const gauge = run('window.usageCalcRenderers["pace-gauge"](_body)', body);
  assert.ok(!gauge.includes('data-tick="recent"') && !gauge.includes('data-series="recent"'), 'no projection drawn');
  assert.ok(!gauge.includes(EN.usage_calc_gauge_recent.replace('%1$s', '0')), 'no projected figure');
  assert.ok(gauge.includes(EN.usage_calc_unknown));
  const card = run('window.usageCalcCardForType("usage-burn", _body.advice)', body);
  assert.ok(card.includes(EN.usage_calc_unknown) && !card.includes(EN.usage_page_burn_state.replace('%1$s', '0')), card);
});

test('the burn guard card says the basis, an unknown burn, and the figures of a period with no spend reading', () => {
  const card = p => run('window.burnGuardCardHtml(_body, {}, {})', { enabled: true, state: 'idle', level: 0, last_projection: p });
  const since = '2026-11-29T07:00:00-05:00';
  const known = card({ projected: 40, line: 0, margin: 5, over_by: -55, rate_basis: 'readings_and_tokens', last_reset: since });
  assert.ok(known.includes(before('usage_calc_basis_readings_and_tokens')));
  const unknown = card({ projected: 0, line: 0, margin: 5, over_by: -95, burn_unknown: true, rate_basis: 'unknown', last_reset: since });
  assert.ok(unknown.includes(EN.usage_calc_unknown) && !unknown.includes('-95'));
  const metered = card({ needs: 'reading', rate_basis: 'tokens', last_reset: since, tokens_since_reset: { used: 3, per_hour: 1, projected: 160 } });
  assert.ok(metered.includes('data-burn-guard="tokens-since-reset"') && metered.includes('160.0'));
});

test('the strings exist in the five languages', () => {
  for (const l of LOCALES) {
    const b = bundle(l);
    for (const k of KEYS) assert.ok(b[k], `${l} ${k}`);
  }
});
