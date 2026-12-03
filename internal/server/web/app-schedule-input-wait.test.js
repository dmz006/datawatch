// A command held because the session's input box is not free says so, with the
// reason, in the schedule list, in all five locales.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const KEYS = ['schedule_rearm_waiting_input', 'schedule_result_held', 'schedule_rearm_not_typed'];
const bundle = (l) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'));

test('the waiting-for-the-input-box strings are translated in all five locales', () => {
  for (const l of ['en', 'de', 'es', 'fr', 'ja']) {
    for (const k of KEYS) {
      assert.ok(bundle(l)[k], `${l} lacks ${k}`);
      if (l !== 'en') assert.notEqual(bundle(l)[k], bundle('en')[k], `${l} ${k} is a copy of English`);
    }
  }
});

test('a held schedule row says it waits and why', () => {
  const sb = buildSandbox();
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  const en = bundle('en');
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: en, fallback: en }) + ';', sb);
  const out = vm.runInContext(`_scheduleRearmSummary(${JSON.stringify({
    state: 'pending', rearm_state: 'waiting_input_box', last_fire_result: 'held',
    last_error: 'the input box holds unsent text',
  })})`, sb);
  assert.match(out, /Waiting for the input box/);
  assert.match(out, /the input box holds unsent text/);
});

// docs/api/sessions.md "Task delivery on launch": a paused task is never typed.
test('a paused task row does not say it waits for the input box', () => {
  const sb = buildSandbox();
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  const en = bundle('en');
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: en, fallback: en }) + ';', sb);
  const out = vm.runInContext(`_scheduleRearmSummary(${JSON.stringify({
    state: 'pending', rearm_state: 'waiting_input_box', last_fire_result: 'held', not_typed_again: true,
  })})`, sb);
  assert.match(out, /not typed again/);
  assert.doesNotMatch(out, /Waiting for the input box/);
});
