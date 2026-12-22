const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = (lang) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
const EN = bundle('en');
const KEYS = Object.keys(EN).filter((k) => k.startsWith('daemon_reply_'));
const ARGS = ['a1', 'a2', 'a3', 'a4'];

const sandbox = buildSandbox();
vmmod.createContext(sandbox);
loadScript(APP_JS, sandbox);

function shown(active, fallback, data) {
  sandbox._i18n.bundle = active;
  sandbox._i18n.fallback = fallback;
  sandbox._alertDock.alerts.length = 0;
  sandbox._frame = { type: 'notification', data };
  vmmod.runInContext('handleMessage(_frame)', sandbox);
  return Array.from(sandbox._alertDock.alerts, (a) => a.message);
}

const filled = (value) => value.replace(/%(\d+)\$s/g, (_, n) => ARGS[n - 1]);

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('every code shows the value of each real bundle with its args, never the raw key', () => {
  assert.ok(KEYS.length >= 26, 'en.json daemon_reply keys: ' + KEYS.length);
  for (const lang of LANGS) {
    const b = bundle(lang);
    for (const key of KEYS) {
      const got = shown(b, {}, { code: key.slice('daemon_reply_'.length), args: ARGS });
      assert.deepEqual(got, [filled(b[key])], lang + ' ' + key);
      assert.notEqual(got[0], key, lang + ' ' + key);
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a frame with no code shows nothing in every bundle', () => {
  for (const lang of LANGS) {
    assert.deepEqual(shown(bundle(lang), EN, { args: ARGS }), [], lang);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a key a language lacks shows the English bundle value', () => {
  for (const lang of LANGS.slice(1)) {
    for (const key of KEYS) {
      const b = bundle(lang);
      delete b[key];
      const got = shown(b, EN, { code: key.slice('daemon_reply_'.length), args: ARGS });
      assert.deepEqual(got, [filled(EN[key])], lang + ' ' + key);
    }
  }
});
