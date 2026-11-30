'use strict';

// The alerts quick reply posts `send <short>: <text>` to /api/command, which
// answers a refused send with HTTP 200 and a result starting "Error:". The
// page shows that as an error, never as "Sent".

const test = require('node:test');
const assert = require('node:assert');
const vm = require('node:vm');
const path = require('node:path');
const { buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub');

async function quickSend(result) {
  const sb = buildSandbox({ byId: {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  const toasts = [];
  sb.fetch = (url) => {
    const body = String(url).indexOf('/api/command') === 0 ? { result } : { count: 0, questions: [] };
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

test('alerts quick reply: a refused send is shown as an error, not as sent', async () => {
  const toasts = await quickSend('Error: not typed: for a reason');
  assert.ok(toasts.some(([m, t]) => t === 'error' && m === 'Error: not typed: for a reason'),
    'the refusal is shown as an error: ' + JSON.stringify(toasts));
  assert.ok(!toasts.some(([m]) => m.indexOf('Sent') === 0), 'nothing says Sent: ' + JSON.stringify(toasts));
});

test('alerts quick reply: an accepted send is shown as sent', async () => {
  const toasts = await quickSend('[abc] Input sent.');
  assert.ok(toasts.some(([m]) => m === 'Sent: Stop'), 'says Sent: ' + JSON.stringify(toasts));
  assert.ok(!toasts.some(([, t]) => t === 'error'), 'no error toast: ' + JSON.stringify(toasts));
});
