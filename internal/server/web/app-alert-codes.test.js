const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const EN = require('./locales/en.json');
const DE = Object.assign({}, EN, {
  daemon_alert_external_title: '%1$s',
  daemon_alert_external_body: '%2$s',
  daemon_alert_test_disk_title: 'Festplatte %1$s ist voll',
  daemon_alert_test_disk_body: 'Nur noch %2$s frei',
});

function load(bundle) {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox._i18n.bundle = bundle;
  sandbox.__toasts = [];
  vm.runInContext('showToast = function (m, level) { __toasts.push(m); };', sandbox);
  return sandbox;
}

function frame(sandbox, data) {
  sandbox.__frame = { type: 'alert', data };
  vm.runInContext('handleMessage(__frame)', sandbox);
}

function run(sandbox, code, vars) {
  Object.assign(sandbox, vars || {});
  return vm.runInContext(code, sandbox);
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('an alert frame shows the toast in the language of the bundle', () => {
  const s = load(DE);
  frame(s, { id: 'a1', code: 'external', args: ['Hallo', 'Welt'], level: 'warn', prompt: false, read: false });
  frame(s, { id: 'a2', code: 'test_disk', args: ['/data', '2 GB'], level: 'error', prompt: false, read: false });
  assert.deepEqual(s.__toasts, ['Hallo', 'Festplatte /data ist voll']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a frame with a code the bundle lacks shows the key', () => {
  const s = load(DE);
  frame(s, { id: 'a3', code: 'no_such_alert', args: [], level: 'info', prompt: false, read: false });
  assert.deepEqual(s.__toasts, ['daemon_alert_no_such_alert_title']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a frame without a code shows no toast and counts nothing', () => {
  const s = load(DE);
  const before = run(s, 'state.alertUnread');
  frame(s, { id: 'old', title: 'An old sentence', body: 'x', level: 'info' });
  frame(s, { id: 'empty', code: '', args: [], level: 'info' });
  frame(s, { id: 'num', code: 7, args: [], level: 'info' });
  assert.deepEqual(s.__toasts, []);
  assert.equal(run(s, 'state.alertUnread'), before);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the toast text is cut at 60 characters with an ellipsis', () => {
  const s = load(DE);
  const long = 'x'.repeat(80);
  frame(s, { id: 'a4', code: 'external', args: [long, ''], level: 'info', prompt: false, read: false });
  frame(s, { id: 'a5', code: 'external', args: ['y'.repeat(60), ''], level: 'info', prompt: false, read: false });
  assert.equal(s.__toasts[0], 'x'.repeat(57) + '…');
  assert.equal(s.__toasts[1], 'y'.repeat(60));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('alertText fills the args once and returns null without a string code', () => {
  const s = load(DE);
  const text = run(s, "alertText({ code: 'test_disk', args: ['%2$s', 'x'] })");
  assert.equal(text.title, 'Festplatte %2$s ist voll');
  assert.equal(text.body, 'Nur noch x frei');
  for (const bad of ['null', '{}', "{ code: '' }", '{ code: 3 }', "{ title: 'old' }"]) {
    assert.equal(run(s, `alertText(${bad})`), null, bad);
  }
  assert.equal(run(s, "alertText({ code: 'external' }).title"), '');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the alert card shows the translated title and body, and no body line when the body is empty', () => {
  const s = load(DE);
  const html = run(s, "renderAlertCard({ id: 'c1', level: 'warn', code: 'test_disk', args: ['/data', '2 GB'], created_at: '2026-01-01T00:00:00Z' }, 'running', true, [])");
  assert.match(html, /alert-row-title[^>]*>Festplatte \/data ist voll</);
  assert.match(html, /alert-row-body[^>]*>Nur noch 2 GB frei</);
  const bare = run(s, "renderAlertCard({ id: 'c2', level: 'info', code: 'external', args: ['Nur Titel', ''], created_at: '2026-01-01T00:00:00Z' }, 'running', true, [])");
  assert.match(bare, /Nur Titel/);
  assert.doesNotMatch(bare, /alert-row-body/);
  assert.equal(run(s, "renderAlertCard({ id: 'c3', level: 'info', title: 'old', created_at: '2026-01-01T00:00:00Z' }, 'running', true, [])"), '');
});

const ROWS = [
  { id: 'r1', level: 'error', code: 'test_disk', args: ['/data', '2 GB'], prompt: false, source: 'system', read: false, created_at: '2026-01-01T00:00:02Z' },
  { id: 'r2', level: 'info', code: 'external', args: ['Disk is fine', 'plenty of room'], prompt: false, source: 'system', read: false, created_at: '2026-01-01T00:00:01Z' },
  { id: 'r3', level: 'info', title: 'An old sentence', body: 'no code', source: 'system', read: false, created_at: '2026-01-01T00:00:00Z' },
];

function systemTab(s, search) {
  s.__data = { alerts: ROWS };
  run(s, `state.sessions = []; window._alertsTabSel = 'system'; _alertsCurrentFilter().search = ${JSON.stringify(search)};`);
  return run(s, '_alertsBuildHtml({ data: __data, cmds: [], hasMore: false, total: 3 })');
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the alert rows show the translation and draw no row for a record without a code', () => {
  const s = load(DE);
  const html = systemTab(s, '');
  assert.match(html, /Festplatte \/data ist voll/);
  assert.match(html, /Nur noch 2 GB frei/);
  assert.match(html, /Disk is fine/);
  assert.doesNotMatch(html, /An old sentence/);
  assert.equal((html.match(/alert-row-title/g) || []).length, 2, 'one row per record that has a code');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('an alert row with an empty body draws its title and no body line', () => {
  const s = load(DE);
  s.__data = { alerts: [{ id: 'e1', level: 'info', code: 'external', args: ['Nur Titel', ''], prompt: false, source: 'system', read: false, created_at: '2026-01-01T00:00:00Z' }] };
  run(s, "state.sessions = []; window._alertsTabSel = 'system'; _alertsCurrentFilter().search = '';");
  const html = run(s, '_alertsBuildHtml({ data: __data, cmds: [], hasMore: false, total: 1 })');
  assert.match(html, /Nur Titel/);
  assert.doesNotMatch(html, /alert-row-body/);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the search box matches the translated title and body, not the English catalog', () => {
  const s = load(DE);
  const german = systemTab(s, 'festplatte');
  assert.match(german, /Festplatte \/data ist voll/);
  assert.doesNotMatch(german, /Disk is fine/);
  const inBody = systemTab(s, 'nur noch');
  assert.match(inBody, /Festplatte \/data ist voll/);
  const english = systemTab(s, 'disk space');
  assert.doesNotMatch(english, /Festplatte/);
  assert.doesNotMatch(english, /Disk is fine/);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the prompt category comes from the prompt flag, never from the title words', () => {
  const s = load(Object.assign({}, DE, { daemon_alert_test_wait_title: 'Waiting for you, needs input' }));
  assert.equal(run(s, "_alertCategory({ level: 'info', code: 'test_wait', args: [], prompt: false }, '')"), 'info');
  assert.equal(run(s, "_alertCategory({ level: 'info', code: 'external', args: ['ok', ''], prompt: true }, '')"), 'prompt');
  assert.equal(run(s, "_alertCategory({ level: 'warn', code: 'external', args: ['ok', ''] }, 'waiting_input')"), 'prompt');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the decision wait question id is args[3] of automation_waiting_for_you and nothing else', () => {
  const s = load(DE);
  const id = code => run(s, `_alertDecisionWaitQuestionId({ code: ${JSON.stringify(code)}, args: ['n', 'i', 'm', 'q-77', 'note'], body: 'to question q-1: x' })`);
  assert.equal(id('automation_waiting_for_you'), 'q-77');
  assert.equal(id('external'), '');
  assert.equal(run(s, "_alertDecisionWaitQuestionId({ code: 'automation_waiting_for_you', args: [] })"), '');
  assert.equal(run(s, "_alertDecisionWaitQuestionId({ code: 'automation_waiting_for_you', args: ['n', 'i', 'm', 4] })"), '');
  assert.equal(run(s, '_alertDecisionWaitQuestionId(null)'), '');
});
