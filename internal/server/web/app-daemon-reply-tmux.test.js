const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const CODES = {
  copy_mode_entered: ['ab12'],
  page_up_sent: ['ab12'],
  page_down_sent: ['ab12'],
  key_sent: ['ab12', 'C-b ['],
  key_send_failed: ['Up', 'exit status 1'],
};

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

function fill(text, args) {
  return args.reduce((t, a, i) => t.replace('%' + (i + 1) + '$s', a), text);
}

const en = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));

for (const lang of ['en', 'de', 'es', 'fr', 'ja']) {
  const bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
  for (const [code, args] of Object.entries(CODES)) {
    // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
    test('tmux reply ' + code + ' shows the ' + lang + ' text with its args', () => {
      const key = 'daemon_reply_' + code;
      assert.equal(typeof bundle[key], 'string', lang + ' has the key');
      const out = shown(loadApp(bundle), { code, args });
      assert.deepEqual(out, [fill(bundle[key], args)]);
      for (const a of args) assert.ok(out[0].includes(a), 'the arg ' + a + ' is in the text');
      if (lang !== 'en') assert.notEqual(out[0], fill(en[key], args), 'not the English text');
      assert.ok(!out[0].includes(key), 'not the raw key');
    });
  }
}
