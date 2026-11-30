// Ollama sessions are chat only. The LLM edit form offers no terminal or log
// output mode for an ollama entry, and the ollama settings entry has no
// output mode field. Other kinds keep their choices.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');

function loadApp() {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  return sandbox;
}

function modeValues(sandbox, kind) {
  const html = vm.runInContext(`_llmOutputModeOptions(${JSON.stringify(kind)}, '')`, sandbox);
  return [...html.matchAll(/<option value="([^"]*)"/g)].map((m) => m[1]);
}

test('ollama LLM entry offers only the default and chat', () => {
  const sb = loadApp();
  assert.deepEqual(modeValues(sb, 'ollama'), ['', 'chat']);
});

test('other LLM kinds keep terminal, log and chat', () => {
  const sb = loadApp();
  assert.deepEqual(modeValues(sb, 'openwebui'), ['', 'terminal', 'log', 'chat']);
  assert.deepEqual(modeValues(sb, 'opencode-acp'), ['', 'terminal', 'log', 'chat']);
});

test('ollama settings entry has no output mode field; aider keeps it', () => {
  const sb = loadApp();
  const keys = (name) => vm.runInContext(`LLM_FIELDS[${JSON.stringify(name)}].map(f => f.key)`, sb);
  assert.ok(!keys('ollama').includes('output_mode'));
  assert.ok(keys('ollama').includes('input_mode'));
  assert.ok(keys('aider').includes('output_mode'));
});
