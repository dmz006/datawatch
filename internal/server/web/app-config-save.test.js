// Source: docs/config-reference.yaml (session.llm_backend options) and docs/operations.md
// ("Settings the general settings route does not store": other keys are still stored).

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub');

function element(extra) {
  return Object.assign({ innerHTML: '', textContent: '', value: '', style: {}, dataset: {}, children: [], childNodes: [],
    classList: { add() {}, remove() {}, contains: () => false },
    appendChild() {}, removeChild() {}, remove() {}, setAttribute() {},
    addEventListener() {}, removeEventListener() {}, getContext: () => null }, extra);
}

function loadApp(respond, byId) {
  const sb = buildSandbox({ byId });
  sb.__puts = [];
  sb.fetch = (url, opts) => {
    const method = (opts && opts.method) || 'GET';
    if (method === 'PUT') sb.__puts.push(JSON.parse(opts.body));
    const { status = 200, body = {} } = respond(method, url) || { status: 404 };
    return Promise.resolve({
      ok: status < 400, status, statusText: String(status),
      json: () => Promise.resolve(body), text: () => Promise.resolve(JSON.stringify(body)),
    });
  };
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.showToast = () => {};
  return sb;
}

async function defaultBackendOptions(stored) {
  const card = element();
  const routes = {
    '/api/config': { session: { llm_backend: stored } },
    '/api/llms': { llms: [{ name: 'my-ollama' }] },
    '/api/info': { available_backends: ['claude-code', 'ollama'] },
  };
  const sb = loadApp((method, url) => routes[url] && { body: routes[url] }, { gcfg_dw: card });
  sb.loadGeneralConfig();
  await flushAsync();
  const select = /<select[^>]*saveGeneralField\('session\.llm_backend'[^>]*>([\s\S]*?)<\/select>/.exec(card.innerHTML);
  assert.ok(select, 'the Default LLM backend dropdown rendered');
  return [...select[1].matchAll(/<option value="([^"]*)"([^>]*)>/g)].map(o => ({
    value: o[1], selected: /\bselected\b/.test(o[2]), disabled: /\bdisabled\b/.test(o[2]),
  }));
}

test('Default LLM backend offers the adapter names, not the names of LLM entries', async () => {
  const options = await defaultBackendOptions('claude-code');
  assert.deepEqual(options.map(o => o.value), ['claude-code', 'ollama']);
  assert.deepEqual(options.filter(o => o.selected).map(o => o.value), ['claude-code']);
});

test('Default LLM backend shows a stored name that is no adapter, without offering it', async () => {
  const options = await defaultBackendOptions('my-ollama');
  assert.deepEqual(options.filter(o => !o.disabled).map(o => o.value), ['claude-code', 'ollama']);
  assert.deepEqual(options.filter(o => o.selected), [{ value: 'my-ollama', selected: true, disabled: true }]);
});

// A daemon that stores every key it knows and answers 400 when any other key is sent.
async function openEditor() {
  const stored = { server: { port: 8080 }, proxy: { enabled: false } };
  const els = {
    configViewerBody: element(), configViewerTextarea: element({ style: { display: 'none' } }),
    configViewerResult: element(), configViewerEditBtn: element(), configViewerSaveBtn: element(),
  };
  let sb;
  const respond = (method, url) => {
    if (url !== '/api/config') return undefined;
    if (method === 'GET') return { body: JSON.parse(JSON.stringify(stored)) };
    let status = 200;
    for (const [key, v] of Object.entries(sb.__puts.at(-1))) {
      const [section, name] = key.split('.');
      if (stored[section] && name in stored[section]) stored[section][name] = v;
      else status = 400;
    }
    return { status };
  };
  sb = loadApp(respond, els);
  sb.loadConfigViewer();
  await flushAsync();
  sb.toggleConfigViewerEdit();
  const save = async doc => {
    els.configViewerTextarea.value = JSON.stringify(doc);
    sb.saveConfigViewerEdit();
    await flushAsync();
  };
  return { sb, els, stored, save };
}

test('after a partly refused save, putting a value back is sent to the daemon', async () => {
  const { sb, els, stored, save } = await openEditor();
  const refused = { server: { port: 9999 }, proxy: { enabled: false }, nosuch: { key: 1 } };
  await save(refused);
  assert.equal(stored.server.port, 9999);
  assert.equal(els.configViewerTextarea.value, JSON.stringify(refused), 'the text being edited is kept');

  await save({ server: { port: 8080 }, proxy: { enabled: false } });
  assert.deepEqual(sb.__puts.at(-1), { 'server.port': 8080 });
  assert.equal(stored.server.port, 8080);
});

test('after a partly refused save, Cancel shows what the daemon stored', async () => {
  const { sb, els, save } = await openEditor();
  await save({ server: { port: 9999 }, proxy: { enabled: false }, nosuch: { key: 1 } });
  sb.toggleConfigViewerEdit();
  await flushAsync();
  assert.equal(JSON.parse(els.configViewerBody.textContent).server.port, 9999);
});
