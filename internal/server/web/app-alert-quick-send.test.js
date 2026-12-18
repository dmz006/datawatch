'use strict';

// A refused quick-reply send comes back from /api/command as HTTP 200 with
// failed true; the page shows an error, never "Sent".

const test = require('node:test');
const assert = require('node:assert');
const vm = require('node:vm');
const path = require('node:path');
const fs = require('node:fs');
const { buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub');

const EN = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));

async function quickSend(answer) {
  const sb = buildSandbox({ byId: {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: EN, fallback: EN }) + ';', sb);
  const toasts = [];
  sb.fetch = (url) => {
    const body = String(url).indexOf('/api/command') === 0 ? answer : { count: 0, questions: [] };
    return Promise.resolve({
      ok: true,
      status: 200,
      json: () => Promise.resolve(body),
      text: () => Promise.resolve(JSON.stringify(body)),
    });
  };
  sb.pushToAlertDock = (message, type) => { toasts.push([String(message), String(type)]); };
  sb.alertSendCmd('local-sess-abc', 'Stop');
  await flushAsync();
  return toasts;
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('alerts quick reply: a failed answer is shown as the translated error, not as sent', async () => {
  const toasts = await quickSend({ code: 'command_error', args: ['boom'], failed: true });
  assert.ok(toasts.some(([m, t]) => t === 'error' && m === 'Error: boom'),
    'the refusal is shown as an error: ' + JSON.stringify(toasts));
  assert.ok(!toasts.some(([m]) => m.indexOf('Sent') === 0), 'nothing says Sent: ' + JSON.stringify(toasts));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('alerts quick reply: an answer that did not fail is shown as sent', async () => {
  const toasts = await quickSend({ code: 'input_sent', args: ['ab12'], failed: false });
  assert.ok(toasts.some(([m]) => m === EN.alert_send_cmd_sent.replace('%1$s', 'Stop')), 'says Sent: ' + JSON.stringify(toasts));
  assert.ok(!toasts.some(([, t]) => t === 'error'), 'no error toast: ' + JSON.stringify(toasts));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('alerts quick reply: an answer with no code is an error and never sent', async () => {
  const toasts = await quickSend({ result: '[abc] Input sent.' });
  assert.ok(toasts.some(([, t]) => t === 'error'), 'an error toast: ' + JSON.stringify(toasts));
  assert.ok(!toasts.some(([m]) => m.indexOf('Sent') === 0), 'nothing says Sent: ' + JSON.stringify(toasts));
});
