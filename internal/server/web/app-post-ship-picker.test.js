// Source: docs/howto/post-ship-hooks.md, built-ins: registry_row is not offered for a new or
// kind-changed hook, and a saved registry_row hook keeps it.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const LOCALES_DIR = path.join(__dirname, 'locales');

function loadApp() {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  sandbox._i18n.bundle = JSON.parse(fs.readFileSync(path.join(LOCALES_DIR, 'en.json'), 'utf8'));
  return sandbox;
}

function run(sandbox, code) {
  return vm.runInContext(code, sandbox);
}

function offersRegistryRow(html) {
  return html.includes('value="registry_row"');
}

test('a new hook is added with a built-in other than registry_row', () => {
  const sandbox = loadApp();
  run(sandbox, 'window._postShipHooks = []; addPostShipHook();');
  const hook = run(sandbox, 'window._postShipHooks[0]');
  assert.equal(hook.kind, 'builtin');
  assert.notEqual(hook.builtin, 'registry_row');
  assert.equal(hook.builtin, 'parity_issue');
});

test('a new hook row does not offer the registry_row option', () => {
  const sandbox = loadApp();
  run(sandbox, 'window._postShipHooks = []; addPostShipHook();');
  const html = run(sandbox, '_postShipRowHTML(window._postShipHooks[0], 0)');
  assert.equal(offersRegistryRow(html), false);
  assert.ok(html.includes('value="parity_issue" selected'));
});

test('changing a hook to builtin kind defaults to parity_issue, not registry_row', () => {
  const sandbox = loadApp();
  run(sandbox, "window._postShipHooks = [{ name: 'x', kind: 'command', command: 'echo hi', enabled: true }];");
  run(sandbox, "_postShipSetKind(0, 'builtin');");
  const hook = run(sandbox, 'window._postShipHooks[0]');
  assert.equal(hook.kind, 'builtin');
  assert.equal(hook.builtin, 'parity_issue');
  const html = run(sandbox, '_postShipRowHTML(window._postShipHooks[0], 0)');
  assert.equal(offersRegistryRow(html), false);
});

test('a saved registry_row hook still shows registry_row, selected', () => {
  const sandbox = loadApp();
  run(sandbox, "window._postShipHooks = [{ name: 'old', kind: 'builtin', builtin: 'registry_row', command: '', enabled: true }];");
  const html = run(sandbox, '_postShipRowHTML(window._postShipHooks[0], 0)');
  assert.ok(html.includes('value="registry_row" selected'));
  assert.equal(run(sandbox, 'window._postShipHooks[0].builtin'), 'registry_row');
});

test('a hook switched to command and back keeps its built-in, except registry_row', () => {
  const sandbox = loadApp();
  for (const [before, after] of [['notify', 'notify'], ['mark_completed', 'mark_completed'], ['registry_row', 'parity_issue']]) {
    run(sandbox, `window._postShipHooks = [{ name: 'h', kind: 'builtin', builtin: '${before}', command: '', enabled: true }];`);
    run(sandbox, "_postShipSetKind(0, 'command'); _postShipSetKind(0, 'builtin');");
    assert.equal(run(sandbox, 'window._postShipHooks[0].builtin'), after);
  }
});
