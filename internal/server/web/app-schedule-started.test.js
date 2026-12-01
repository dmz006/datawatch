// A schedule that started a session reads "started" in the schedule list, not
// as a success, and its row names the session (as a link) with that session's
// own result.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = (l) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'));

function loadApp() {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  const en = bundle('en');
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: en, fallback: en }) + ';', sandbox);
  return sandbox;
}

const line = (sb, sc) => vm.runInContext(`_scheduleStartedLine(${JSON.stringify(sc)})`, sb);

test('the started-session line exists in all five locales, translated', () => {
  for (const l of LOCALES) assert.ok(bundle(l).schedule_started_session, `${l} lacks schedule_started_session`);
  for (const l of LOCALES.filter(x => x !== 'en')) {
    assert.notEqual(bundle(l).schedule_started_session, bundle('en').schedule_started_session, l);
  }
});

test('it links the session and shows its result; only complete and failed are coloured', () => {
  const sb = loadApp();
  const row = (result, note) => line(sb, { state: 'started', started_session_id: 'host-ab12', started_session_state: result, started_session_note: note });
  const bad = row('failed');
  assert.match(bad, /navigate\('session-detail',(&#39;|'|&quot;)host-ab12/);
  assert.match(bad, />host-ab12<\/a>/);
  assert.match(bad, /failed/);
  assert.match(bad, /var\(--error\)/);
  assert.match(row('complete'), /var\(--success\)/);
  for (const r of ['running', 'waiting_input', 'unknown']) assert.doesNotMatch(row(r), /var\(--success\)/, r);
  // A command that did not run is never shown in the success colour.
  const unrun = row('complete', 'its task was never typed');
  assert.match(unrun, /its task was never typed/);
  assert.doesNotMatch(unrun, /var\(--success\)/);
});

test('no line without a started session, and everything is escaped', () => {
  const sb = loadApp();
  assert.equal(line(sb, { state: 'done' }), '');
  const out = line(sb, { started_session_id: 'a<b>', started_session_state: '<img>', started_session_note: '"<x>' });
  assert.doesNotMatch(out, /<img>|<x>|a<b>/);
});

test('the list row carries the line and the state is never recoloured as success', async () => {
  const sb = loadApp();
  const el = { innerHTML: '' };
  sb.__el = el;
  sb.__items = [{ id: 's1', type: 'spawn', state: 'started', command: 'exit 7', session_id: '', created_at: '2030-01-01T00:00:00Z',
    started_session_id: 'host-ab12', started_session_state: 'failed' }];
  vm.runInContext(`document.getElementById = (id) => id === 'schedulesList' ? __el : null; apiFetch = () => Promise.resolve(__items); loadSchedulesList();`, sb);
  await new Promise(r => setImmediate(r));
  assert.match(el.innerHTML, /host-ab12<\/a>/);
  assert.match(el.innerHTML, />started<\/span>/);
  assert.doesNotMatch(el.innerHTML, /var\(--success\)/);
});
