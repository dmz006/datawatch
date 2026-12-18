const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

function bundleOf(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function loadApp(bundle) {
  const sandbox = buildSandbox();
  vmmod.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  sandbox._i18n.bundle = bundle;
  sandbox._i18n.fallback = {};
  return sandbox;
}

function shown(s, data, activeSession) {
  s._alertDock.alerts.length = 0;
  if (activeSession) {
    vmmod.runInContext('state.activeView = "session-detail"; state.activeSession = ' + JSON.stringify(activeSession), s);
  }
  s._frame = { type: 'notification', data };
  vmmod.runInContext('handleMessage(_frame)', s);
  return Array.from(s._alertDock.alerts, (a) => a.message);
}

const CASES = [
  { code: 'new_usage', args: [], english: 'Usage: new: <task>' },
  { code: 'session_started', args: ['h1', 'ab12', 'fix the build', 'cs-h1-ab12'], english: '[h1][ab12] Started: fix the build\nTmux: cs-h1-ab12' },
  { code: 'no_active_sessions', args: [], english: 'No active sessions.' },
  { code: 'input_sent', args: ['ab12'], english: '[ab12] Input sent.' },
  { code: 'session_killed', args: ['ab12'], english: '[ab12] Killed.' },
  { code: 'session_not_found_short', args: [], english: 'Session not found.' },
];

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('each session command reply shows the text of the bundle it is read in, with its args, in all five languages', () => {
  for (const lang of LANGS) {
    const app = loadApp(bundleOf(lang));
    for (const c of CASES) {
      const out = shown(app, { code: c.code, args: c.args });
      assert.equal(out.length, 1, lang + ' ' + c.code + ' shows one toast');
      assert.notEqual(out[0], 'daemon_reply_' + c.code, lang + ' ' + c.code + ' shows the raw key');
      for (const a of c.args) assert.ok(out[0].includes(a), lang + ' ' + c.code + ' lost the value ' + a + ': ' + out[0]);
      if (lang === 'en') assert.equal(out[0], c.english);
      else assert.notEqual(out[0], c.english, lang + ' ' + c.code + ' still shows the English sentence');
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a session command reply frame with no code shows nothing, whatever message it holds', () => {
  const app = loadApp(bundleOf('de'));
  assert.deepEqual(shown(app, { message: '[ab12] Killed.' }), []);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the open session suppression still hides the input_sent frame of that session and shows another', () => {
  const app = loadApp(bundleOf('de'));
  assert.deepEqual(shown(app, { code: 'input_sent', args: ['ab12'] }, 'host-ab12'), []);
  assert.equal(shown(app, { code: 'input_sent', args: ['cd34'] }, 'host-ab12').length, 1);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the six session command codes are in every bundle with the same placeholders as the English', () => {
  const en = bundleOf('en');
  for (const c of CASES) {
    const key = 'daemon_reply_' + c.code;
    const want = (en[key].match(/%\d+\$s/g) || []).sort().join(',');
    for (const lang of LANGS) {
      const b = bundleOf(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' lacks ' + key);
      assert.equal((b[key].match(/%\d+\$s/g) || []).sort().join(','), want, lang + ' ' + key + ' placeholders');
    }
  }
});
