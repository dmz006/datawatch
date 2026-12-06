// Source: docs/howto/list-tiles-and-grouping.md (group by); B4-35 L2: no Automaton or Automation row carries a node.
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

function load() {
  const sandbox = buildSandbox({ byId: {} });
  const store = {};
  sandbox.localStorage = {
    getItem: (k) => (k in store ? store[k] : null),
    setItem: (k, v) => { store[k] = String(v); },
    removeItem: (k) => { delete store[k]; },
  };
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox._i18n.bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));
  return sandbox;
}
const run = (sb, code) => vm.runInContext(code, sb);

for (const scope of ['automata', 'automation']) {
  test(`${scope} list does not offer group by node (its rows carry no node)`, () => {
    const html = run(load(), `_listControlsHTML('${scope}')`);
    assert.ok(!html.includes('value="node"'), 'node option offered');
    for (const by of ['tag', 'state', 'project']) assert.ok(html.includes(`value="${by}"`), by);
  });

  test(`${scope} list ignores a stored node grouping and refuses to set one`, () => {
    const sb = load();
    sb.localStorage.setItem('dw_list_group_' + scope, 'node');
    assert.equal(run(sb, `_listGroupGet('${scope}')`), 'none');
    assert.equal(run(sb, `_listGroupSet('${scope}', 'node')`), false);
  });
}

test('the session list still offers group by node', () => {
  const sb = load();
  assert.ok(run(sb, "_listControlsHTML('session')").includes('value="node"'));
  assert.equal(run(sb, "_listGroupSet('session', 'node')"), true);
});
