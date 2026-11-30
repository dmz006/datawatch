// Where the web app shows an estimate beside the figure that can restrict jobs, it says
// which is which; an unknown figure reads "unknown", never 0.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');
const { workedExampleBody } = require('./usage-calculator-fixture');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const KEYS = ['usage_calc_job_limit', 'burn_guard_job_limit'];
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

test('the burn guard card says which figure can restrict jobs', () => {
  const card = jl => run('window.burnGuardCardHtml(_body, {}, {})', { enabled: true, state: 'idle', level: 0,
    last_projection: { projected: 709.2, line: 0.1, margin: 5, over_by: 614.2, job_limit: jl } });
  const html = card({ points_per_hour: 0.12, projected: 21.1, over_by: -73.9 });
  assert.ok(html.includes('data-burn-guard="job-limit"') && html.includes(before('burn_guard_job_limit')), html);
  assert.ok(html.includes('21.1') && html.includes('-73.9') && html.includes('709.2'), 'both figures');
  const unknown = card({ unknown: true });
  const line = unknown.slice(unknown.indexOf('data-burn-guard="job-limit"')).split('</div>')[0];
  assert.ok(line.includes(EN.usage_calc_unknown) && !/\b0(\.0)?%/.test(line), line);
});

test('the usage page says which figure can restrict jobs', () => {
  const body = workedExampleBody({ advice: { job_limit: { burn_per_24h: 2.96, projected_end: 21.1 } } });
  const views = ['window.usageCalcFrameHtml(_body, {})', 'window.usageCalcCardForType("usage-burn", _body.advice)'];
  for (const expr of views) {
    const html = run(expr, body);
    assert.ok(html.includes(before('usage_calc_job_limit')) && html.includes('21.1'), expr + html);
  }
  const unknown = workedExampleBody({ advice: { job_limit: { unknown: true } } });
  const html = run(views[0], unknown);
  assert.ok(html.includes(EN.usage_calc_job_limit.split('%1$s')[0]), html);
});

test('the strings exist in the five languages', () => {
  for (const l of LOCALES) {
    const b = bundle(l);
    for (const k of KEYS) assert.ok(b[k], `${l} ${k}`);
  }
});
