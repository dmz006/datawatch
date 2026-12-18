'use strict';

// Source: docs/api/sessions.md, the refusal of killed and failed for a live session.
// Stand-in: a browser stub for a real browser; no real browser run yet.

const test = require('node:test');
const assert = require('node:assert');
const vm = require('node:vm');
const path = require('node:path');
const fs = require('node:fs');
const { buildSandbox, loadScript, flushAsync, makeStubElement } = require('./testutil_browser_stub');

function loadApp() {
  const sb = buildSandbox({ byId: {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  return sb;
}

test('state menu: killed and failed are still offered', () => {
  const sb = loadApp();
  const made = [];
  sb.document.getElementById = () => null;
  sb.document.createElement = () => { const el = makeStubElement(); made.push(el); return el; };
  sb.showStateOverride('h-aa', makeStubElement());
  const html = made.map((el) => el.innerHTML).join('');
  for (const s of ['killed', 'failed']) {
    assert.ok(html.indexOf(`setSessionState('h-aa','${s}')`) >= 0, `${s} is offered: ${html}`);
  }
});

test('state menu: a refused change shows the daemon message', async () => {
  const sb = loadApp();
  const message = 'cannot set a running session to killed: use the kill action';
  const calls = [];
  const toasts = [];
  sb.fetch = (url, opts) => {
    if (String(url).indexOf('/api/sessions/state') !== 0) {
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({}), text: () => Promise.resolve('{}') });
    }
    calls.push(JSON.parse(opts.body));
    return Promise.resolve({ ok: false, status: 400, statusText: 'Bad Request', text: () => Promise.resolve(message) });
  };
  const bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));
  sb.window._i18n.bundle = bundle;
  sb.pushToAlertDock = (m, type) => { toasts.push([String(m), String(type)]); };
  sb.setSessionState('h-aa', 'killed');
  await flushAsync();
  assert.deepStrictEqual(calls, [{ id: 'h-aa', state: 'killed' }]);
  assert.ok(toasts.some(([m, t]) => t === 'error' && m === bundle.common_failed_detail.replace('%1$s', message)), JSON.stringify(toasts));
  assert.ok(!toasts.some(([m]) => m.indexOf(bundle.set_session_state_state_set_to.replace('%1$s', '')) === 0), JSON.stringify(toasts));
});
