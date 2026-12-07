// Every key the web app writes through PUT /api/config is one the daemon stores,
// or is on the named list of keys it does not store. Both lists live in
// ../testdata/web_config_keys.json; web_config_keys_test.go sends them to the
// real handler, so neither list can drift from the daemon.
//
// After adding a setting, add its key to "stored" in that file, or rewrite the
// file with: WEB_CONFIG_KEYS_UPDATE=1 node --test <this file>

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const LIST = path.join(__dirname, '..', 'testdata', 'web_config_keys.json');
const CONFIG_GO = path.join(__dirname, '..', '..', 'config', 'config.go');

// Strings shaped like a setting key that are never sent to PUT /api/config.
const NOT_A_WRITE = new Set([
  // Standard task packs save through /api/packs/config and /api/packs/inputs.
  'packs.enabled', 'packs.active', 'packs.inputs.level', 'packs.inputs.pack',
  'packs.inputs.key', 'packs.inputs.values',
  // Saves through /api/autonomous/decompose-lint/config.
  'autonomous.decompose_lint',
  // A button, and translation keys.
  'whisper.test_button',
  'mcp.resources.tab', 'mcp.resources.templates', 'mcp.resources.empty', 'mcp.resources.read',
  'mcp.sampling.tab', 'mcp.sampling.empty', 'mcp.sampling.latency',
  'mcp.prompts.tab', 'mcp.prompts.copy', 'mcp.prompts.empty', 'mcp.prompts.get', 'mcp.prompts.name',
]);

// Field types that draw something but do not save their own key here.
const NO_WRITE_TYPES = new Set([
  'group', 'html', 'button', 'readonly', 'acme_cert_source', 'decompose_lint',
  'task_template_modes', 'release_section', 'rules_context_card',
  'platform_context_card', 'supervisor_wake_card', 'worker_profile_in_force',
]);

function sections() {
  const struct = /^type Config struct \{\n([\s\S]*?)^\}/m.exec(fs.readFileSync(CONFIG_GO, 'utf8'));
  return new Set([...struct[1].matchAll(/yaml:"([a-z_0-9]+)/g)].map(m => m[1]));
}

// literalKeys finds every quoted "section.name" in the web scripts. A literal
// ending in a dot is the front of a built key; computedKeys covers those.
function literalKeys() {
  const known = sections();
  const out = new Set();
  for (const f of fs.readdirSync(__dirname)) {
    if (!f.endsWith('.js') || f.endsWith('.test.js')) continue;
    for (const line of fs.readFileSync(path.join(__dirname, f), 'utf8').split('\n')) {
      if (/^\s*(\/\/|\*)/.test(line)) continue;
      for (const m of line.matchAll(/(['"`])([a-z_0-9]+(?:\.[A-Za-z_0-9]+)+)\1/g)) {
        if (known.has(m[2].split('.')[0]) && !m[2].endsWith('.md')) out.add(m[2]);
      }
    }
  }
  return out;
}

// inlineBodyKeys reads the property names of every object written out in place
// as the body of a PUT /api/config, so a wrong body shape is seen too.
function inlineBodyKeys() {
  const src = fs.readFileSync(path.join(__dirname, 'app.js'), 'utf8');
  const out = new Set();
  for (const call of src.matchAll(/['"]\/api\/config['"]\)?,\s*\{[^;]{0,300}?JSON\.stringify\(\{/g)) {
    if (!/method:\s*'PUT'/.test(call[0])) continue;
    let depth = 1;
    let top = '';
    for (let i = call.index + call[0].length; depth > 0; i++) {
      const c = src[i];
      if ('{[('.includes(c)) depth++;
      else if ('}])'.includes(c)) depth--;
      else if (depth === 1) top += c;
      if (c === '[' && depth === 2) top += '[';
    }
    for (const part of top.split(',')) {
      const name = part.split(':')[0].trim().replace(/^['"]|['"]$/g, '');
      if (name && !name.startsWith('[') && !name.startsWith('...')) out.add(name);
    }
  }
  return out;
}

function loadApp() {
  const sb = buildSandbox();
  vm.createContext(sb);
  for (const f of ['app-packs-settings-fields.js', 'app-git-hosts.js', 'app.js']) {
    loadScript(path.join(__dirname, f), sb);
  }
  return sb;
}

function read(sb, expr) {
  return JSON.parse(vm.runInContext(`JSON.stringify(${expr})`, sb));
}

function fieldKeys(sb) {
  const fields = read(sb, '[].concat(COMMS_CONFIG_FIELDS, GENERAL_CONFIG_FIELDS, LLM_CONFIG_FIELDS)'
    + '.flatMap(s => s.fields).concat(PLUGIN_SERVICES_FIELDS)');
  return new Set(fields
    .filter(f => f.key && !f.key.startsWith('_') && !NO_WRITE_TYPES.has(f.type))
    .map(f => f.key));
}

// sentBy runs one of the web app's own save functions and returns the keys of
// the PUT /api/config bodies it sends.
function sentBy(sb, script) {
  const keys = [];
  const record = (url, opts) => {
    if (String(url).endsWith('/api/config') && opts && opts.method === 'PUT') {
      keys.push(...Object.keys(JSON.parse(opts.body)));
    }
    return new Promise(() => {});
  };
  sb.fetch = record;
  sb.apiFetch = record;
  sb._apiPath = p => p;
  sb.tokenHeader = () => ({});
  sb.showToast = () => {};
  sb.document.querySelectorAll = () => [];
  sb.document.getElementById = () => ({ value: '1', checked: true, type: 'text', style: {} });
  vm.runInContext(script, sb);
  assert.ok(keys.length > 0, `${script} sent no PUT /api/config`);
  return keys;
}

// drivenKeys covers the controls whose keys are put together while saving.
function drivenKeys(sb) {
  const out = new Set();
  const run = script => sentBy(sb, script).forEach(k => out.add(k));
  // Communication channels, and the LLM kinds that still use the popup.
  const popups = read(sb, 'Object.keys(BACKEND_FIELDS).concat(Object.entries(LLM_CFG_SECTION)'
    + '.filter(([n]) => !_llmSessionBackendKinds.has(n)).map(([, s]) => s))');
  for (const s of popups) {
    run(`saveBackendConfig(${JSON.stringify(s)})`);
    run(`toggleBackend(${JSON.stringify(s)}, true)`);
  }
  run('saveAgentsConfig()');
  run('saveDetTiming()');
  run("setActiveLLM('claude-code')");
  return out;
}

// computedKeys: one example of each key built from a name the operator or the
// daemon supplies.
function computedKeys(sb) {
  const out = [
    'autonomous.task_templates.mode.example',
    'autonomous.merge_pipeline.projects.example.conflict_policy',
    'autonomous.merge_pipeline.projects.example.conflict_model',
    'autonomous.merge_pipeline.projects.example.release_approval.minor',
    'autonomous.supervisor_loop.wake.enabled',
    'autonomous.supervisor_loop.wake.session',
    'autonomous.supervisor_loop.wake.kinds',
    'autonomous.supervisor_loop.wake.coalesce_seconds',
    'autonomous.supervisor_loop.wake.fallback_interval_minutes',
    'plugins.services.per_service.example',
    'detection.prompt_patterns', 'detection.completion_patterns',
    'detection.rate_limit_patterns', 'detection.input_needed_patterns',
  ];
  for (const f of read(sb, 'USAGE_BILLING_FIELDS')) out.push('usage.billing.example.' + f);
  return out;
}

function webKeys() {
  const sb = loadApp();
  const all = new Set([
    ...literalKeys(), ...inlineBodyKeys(), ...fieldKeys(sb), ...computedKeys(sb), ...drivenKeys(sb),
  ]);
  return [...all].filter(k => !NOT_A_WRITE.has(k)).sort();
}

test('every key the web app writes is stored by the daemon, or is on the named list', () => {
  const list = JSON.parse(fs.readFileSync(LIST, 'utf8'));
  const unstored = Object.keys(list.unstored);
  const keys = webKeys();
  if (process.env.WEB_CONFIG_KEYS_UPDATE) {
    list.stored = keys.filter(k => !unstored.includes(k));
    fs.writeFileSync(LIST, JSON.stringify(list, null, 2) + '\n');
  }
  const listed = new Set([...list.stored, ...unstored]);
  assert.deepEqual(keys.filter(k => !listed.has(k)), [],
    'keys the web app writes that are on neither list in testdata/web_config_keys.json');
  const written = new Set(keys);
  assert.deepEqual([...listed].filter(k => !written.has(k)), [],
    'keys listed in testdata/web_config_keys.json that the web app no longer writes');
});

test('the Proxy card sends the setting name as the body key', () => {
  const sb = loadApp();
  assert.deepEqual(sentBy(sb, "toggleProxySetting('proxy.enabled', true)"), ['proxy.enabled']);
  assert.deepEqual(sentBy(sb, "updateProxySetting('proxy.health_interval', '30')"), ['proxy.health_interval']);
});

test('the Git hosts card sends the list under git.hosts', () => {
  const sb = loadApp();
  assert.deepEqual(sentBy(sb, "_gitHostsGroups = [{ name: 'gh', kind: 'github' }]; saveGitHosts()"), ['git.hosts']);
});

test('the config editor sends only the values that were edited', () => {
  const sb = loadApp();
  const loaded = { server: { port: 8080, token: '***' }, in_force: { a: 1 }, proxy: { enabled: false } };
  const edited = { server: { port: 8080, token: '***' }, in_force: { a: 1 }, proxy: { enabled: true } };
  sb.__loaded = loaded;
  const script = 'window._configViewerData = __loaded; saveConfigViewerEdit()';
  const record = [];
  sb.apiFetch = (url, opts) => { record.push(JSON.parse(opts.body)); return new Promise(() => {}); };
  sb.document.getElementById = () => ({ value: JSON.stringify(edited), style: {} });
  vm.runInContext(script, sb);
  assert.deepEqual(record, [{ 'proxy.enabled': true }]);
});
