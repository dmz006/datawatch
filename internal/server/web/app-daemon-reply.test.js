const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');

function loadApp(bundle) {
  const sandbox = buildSandbox();
  vmmod.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  sandbox._i18n.bundle = bundle;
  sandbox._i18n.fallback = {};
  return sandbox;
}

function shown(s, data, activeSession, activeView) {
  s._alertDock.alerts.length = 0;
  if (activeSession) {
    vmmod.runInContext('state.activeView = ' + JSON.stringify(activeView || 'session-detail') + '; state.activeSession = ' + JSON.stringify(activeSession), s);
  }
  s._frame = { type: 'notification', data };
  vmmod.runInContext('handleMessage(_frame)', s);
  return Array.from(s._alertDock.alerts, (a) => a.message);
}

const DE = { daemon_reply_session_not_found: 'Sitzung %1$s nicht gefunden' };

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a notification with a known code shows the translated text with its args', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: 'session_not_found', args: ['ab12'] }), ['Sitzung ab12 nicht gefunden']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a notification with a message and no code shows nothing', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { message: 'Session ab12 not found' }), []);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a notification with a code and a different message shows the translation, never the message', () => {
  const s = loadApp(DE);
  const out = shown(s, { message: 'Some other English sentence', code: 'session_not_found', args: ['ab12'] });
  assert.deepEqual(out, ['Sitzung ab12 nicht gefunden']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a notification with a code that needs no args shows the translated text without a crash', () => {
  const s = loadApp({ daemon_reply_unknown_command: 'Unbekannter Befehl.' });
  assert.deepEqual(shown(s, { code: 'unknown_command', args: [] }), ['Unbekannter Befehl.']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the open session suppression matches an exact element of args, not a substring', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: 'session_not_found', args: ['ab12'] }, 'host-ab12'), [], 'the open session is named by an arg: suppressed');
  assert.deepEqual(shown(s, { code: 'session_not_found', args: ['xab12x'] }, 'host-ab12'), ['Sitzung xab12x nicht gefunden'],
    'an arg that only contains the id is not the open session: shown');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('args that are not a list are ignored, not spread into the placeholders', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: 'session_not_found', args: 'ab12' }), ['Sitzung  nicht gefunden']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a code that is not a string shows nothing', () => {
  const s = loadApp(DE);
  const out = shown(s, { code: { toString() { return 'session_not_found'; } }, args: ['ab12'] });
  assert.deepEqual(out, []);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a notification with an empty code shows nothing', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: '', args: [] }), []);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the open session suppression applies only while its detail view is open', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: 'session_not_found', args: ['ab12'] }, 'host-ab12', 'sessions'), ['Sitzung ab12 nicht gefunden']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('args that are a string never suppress the toast for the open session', () => {
  const s = loadApp(DE);
  assert.deepEqual(shown(s, { code: 'session_not_found', args: 'ab12' }, 'host-ab12'), ['Sitzung  nicht gefunden']);
});
