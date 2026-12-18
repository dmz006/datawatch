const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const CODES = ['copy_mode_full_screen', 'scroll_not_active', 'scroll_mode_left'];

function loadApp(bundle) {
  const sandbox = buildSandbox();
  vmmod.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  sandbox._i18n.bundle = bundle;
  sandbox._i18n.fallback = {};
  return sandbox;
}

function shown(s, data) {
  s._alertDock.alerts.length = 0;
  s._frame = { type: 'notification', data };
  vmmod.runInContext('handleMessage(_frame)', s);
  return Array.from(s._alertDock.alerts, (a) => a.message);
}

const en = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));

for (const lang of ['en', 'de', 'es', 'fr', 'ja']) {
  const bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
  for (const code of CODES) {
    // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
    test('scroll reply ' + code + ' shows the ' + lang + ' text with the session id', () => {
      assert.equal(typeof bundle['daemon_reply_' + code], 'string', lang + ' has the key');
      const s = loadApp(bundle);
      const out = shown(s, { code, args: ['ab12'] });
      const want = bundle['daemon_reply_' + code].replace('%1$s', 'ab12');
      assert.deepEqual(out, [want]);
      assert.ok(out[0].includes('ab12'), 'the id is in the text');
      if (lang !== 'en') {
        assert.notEqual(out[0], en['daemon_reply_' + code].replace('%1$s', 'ab12'), 'not the English text');
      }
    });
  }
}
