// The burn guard card says that its projection is an estimate and restricts no job, whether or
// not it reads over; the note is in the five languages.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const KEY = 'burn_guard_estimate_restricts_nothing';
const bundle = l => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', `${l}.json`), 'utf8'));
const EN = bundle('en');

function card(over) {
  const sandbox = buildSandbox();
  sandbox.window.fetch = url => Promise.reject(new Error('filtered: ' + url));
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox._i18n.bundle = JSON.parse(JSON.stringify(EN));
  sandbox._body = { enabled: true, state: 'idle', level: 0,
    last_projection: { projected: 709.2, line: 0.1, margin: 5, over_by: over ? 614.2 : -10, over,
      job_limit: { points_per_hour: 0.12, projected: 21.1, over_by: -73.9 } } };
  return vm.runInContext('window.burnGuardCardHtml(_body, {}, {})', sandbox);
}

test('the burn guard card says its projection restricts no job, over target or not', () => {
  for (const over of [true, false]) {
    const html = card(over);
    assert.ok(html.includes('data-burn-guard="estimate-note"'), html);
    assert.ok(html.includes(EN[KEY]), html);
  }
});

test('the estimate note exists in the five languages', () => {
  for (const l of LOCALES) assert.ok(bundle(l)[KEY], `${l} ${KEY}`);
});
