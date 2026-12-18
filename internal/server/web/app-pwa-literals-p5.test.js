'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

const NEW_KEYS = [
  ['alias_create_alias_and_server_required', 'Alias and server are required'],
  ['alias_create_alias_created', 'Alias created'],
  ['alias_delete_alias_deleted', 'Alias deleted'],
  ['kg_add_triple_all_required', 'Subject, predicate, object all required'],
  ['kg_add_triple_triple_added', 'Triple added'],
  ['kg_query_triples_one', '%1$s triple'],
  ['kg_query_triples_other', '%1$s triples'],
  ['load_device_aliases_panel_add', 'Add'],
  ['load_device_aliases_panel_add_alias', '+ Add alias'],
  ['load_device_aliases_panel_alias_short_name', 'Alias (short name)'],
  ['load_device_aliases_panel_failed_to_load', 'Failed to load device aliases.'],
  ['load_device_aliases_panel_no_aliases', 'No aliases — add one above or via YAML %1$s.'],
  ['load_device_aliases_panel_server_name', 'Server name'],
  ['load_kg_panel_add_triple', 'Add triple'],
  ['load_kg_panel_entity_to_query', 'Entity to query…'],
  ['load_kg_panel_object', 'Object'],
  ['load_kg_panel_predicate', 'Predicate'],
  ['load_kg_panel_query', 'Query'],
  ['load_kg_panel_subject', 'Subject'],
  ['load_push_panel_register', 'Register'],
  ['load_push_panel_register_endpoint', 'Register endpoint'],
  ['load_push_panel_registrations', 'Registrations (%1$s)'],
  ['push_register_endpoint_url_required', 'Endpoint URL required'],
  ['push_register_registered', 'Registered'],
  ['push_send_test_test_notification_sent', 'Test notification sent'],
  ['push_unregister_unregistered', 'Unregistered'],
  ['test_and_enable_memory_cannot_enable', 'Cannot enable memory: %1$s'],
  ['test_and_enable_memory_memory_enabled', 'Memory enabled (%1$s, %2$sd)'],
  ['test_and_enable_memory_testing_before_enabling', 'Testing Ollama before enabling memory…'],
  ['test_memory_connection_ollama_ok', 'Ollama OK: %1$s (%2$sd vectors)'],
  ['test_memory_connection_ollama_test_failed', 'Ollama test failed: %1$s'],
  ['test_memory_connection_test_failed', 'Test failed: %1$s'],
  ['test_memory_connection_testing_ollama_embedding', 'Testing Ollama embedding…'],
];

const REUSED_KEYS = ['push_registered', 'push_not_registered', 'push_test_btn', 'state_querying', 'kg_no_triples_for_entity'];

const OLD_FALLBACKS = [
  'Push notifications active', 'Push notifications not configured', 'Send test notification', 'Querying…',
  'No triples found for this entity.',
];

const SAME_AS_ENGLISH = {};

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function placeholders(s) {
  return (String(s).match(/%\d+\$[sdv]/g) || []).sort().join(',');
}

function pseudo() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = placeholders(en[k]);
    out[k] = '⟦' + k + '⟧' + (ph ? ' ' + ph.split(',').join(' ') : '');
  }
  return out;
}

function boot(bundleObj) {
  const toasts = [];
  const calls = [];
  let reply = () => Promise.resolve({});
  const ids = {
    pushNotificationsPanel: { innerHTML: '' }, pushEndpointInput: { value: '' },
    deviceAliasesList: { innerHTML: '' }, aliasName: { value: '' }, aliasServer: { value: '' },
    kgPanel: { innerHTML: '' }, kgResults: { innerHTML: '', textContent: '' }, kgEntityInput: { value: 'e1' },
    kgSubject: { value: '' }, kgPredicate: { value: '' }, kgObject: { value: '' },
  };
  const sandbox = buildSandbox({ byId: ids });
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox.window._i18n.bundle = bundleObj;
  sandbox.window._i18n.fallback = {};
  sandbox.window._i18n.ready = true;
  sandbox.showToast = (msg, type) => { toasts.push({ msg, type }); };
  sandbox.saveGeneralField = () => {};
  sandbox.apiFetch = (url) => { calls.push(url); return reply(url); };
  sandbox.state = sandbox.state || {};
  return { sb: sandbox, ids, toasts, calls, reply: (f) => { reply = f; } };
}

const loose = (old) => new RegExp('(?<![A-Za-z_])' + old.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![A-Za-z_])');

const tick = () => new Promise(r => setImmediate(r));

async function drive(bundleObj) {
  const h = boot(bundleObj);
  const drawn = [];
  const grab = () => {
    for (const id of ['pushNotificationsPanel', 'deviceAliasesList', 'kgPanel', 'kgResults']) {
      const e = h.ids[id];
      drawn.push(String(e.innerHTML || '') + String(e.textContent || ''));
    }
  };
  h.reply(() => Promise.resolve({ registrations: [{ id: 'r1', endpoint: 'https://x' }], aliases: [], success: true, model: 'm1', dimensions: 7, triples: [] }));
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  h.sb.loadKgPanel();
  await tick();
  grab();
  h.reply((url) => Promise.resolve(url.includes('device-aliases') ? [{ alias: 'a', server: 's' }] : { registrations: [], triples: [{ subject: 's', predicate: 'p', object: 'o' }], success: true, model: 'm1', dimensions: 7 }));
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7, triples: [{ subject: 's', predicate: 'p', object: 'o' }] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7, triples: [{ subject: 's', predicate: 'p', object: 'o' }, { subject: 's2', predicate: 'p', object: 'o' }] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, triples: [] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.sb.pushRegister();
  h.sb.aliasCreate();
  h.sb.kgAddTriple();
  h.ids.pushEndpointInput.value = 'https://up.example.com/UP';
  h.ids.aliasName.value = 'a';
  h.ids.aliasServer.value = 's';
  h.ids.kgSubject.value = 's';
  h.ids.kgPredicate.value = 'p';
  h.ids.kgObject.value = 'o';
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7 }));
  h.sb.pushRegister();
  h.sb.pushUnregister('r1');
  h.sb.pushSendTest();
  h.sb.aliasCreate();
  h.sb.aliasDelete('a');
  h.sb.kgAddTriple();
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  await tick();
  h.reply(() => Promise.resolve({ success: false, error: 'e1' }));
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  await tick();
  h.reply(() => Promise.reject(new Error('a1')));
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  await tick();
  grab();
  return { h, seen: h.toasts.map(x => x.msg).concat(drawn).join('\n') };
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the push, memory test, alias and graph panels use is in the five bundles with the old English and the same placeholders', () => {
  const en = bundle('en');
  for (const [key, old] of NEW_KEYS) {
    assert.equal(en[key], old, key + ' keeps the old English byte for byte');
    for (const lang of LANGS) {
      const b = bundle(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' has ' + key);
      assert.equal(placeholders(b[key]), placeholders(old), lang + ' ' + key + ' placeholders');
      if (lang !== 'en' && b[key] === old) {
        assert.ok(SAME_AS_ENGLISH[lang] && SAME_AS_ENGLISH[lang][key], lang + ' ' + key + ' is English');
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) assert.ok(typeof bundle(lang)[key] === 'string', lang + ' has the reused key ' + key);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the toasts and panel text of the push, memory test, alias and graph code come from the bundle and show no English', async () => {
  const { seen } = await drive(pseudo());
  for (const [key] of NEW_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' is drawn through t()');
  }
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (plain.length > 6) assert.ok(!loose(plain).test(seen), 'old English still drawn: ' + plain);
  }
  const blank = {};
  for (const k of Object.keys(bundle('en'))) blank[k] = '';
  const bare = (await drive(blank)).seen;
  for (const old of OLD_FALLBACKS) assert.ok(!loose(old).test(bare), 'an English fallback is left: ' + old);
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (plain.length > 6) assert.ok(!loose(plain).test(bare), 'old English still drawn: ' + plain);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the toasts and the labels of the panels are German and the arguments keep their order', async () => {
  const de = bundle('de');
  const { h, seen } = await drive(de);
  const msgs = h.toasts.map(x => x.msg);
  assert.ok(msgs.includes('Ollama OK: m1 (7d Vektoren)'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Ollama-Test fehlgeschlagen: e1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Test fehlgeschlagen: a1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Gedächtnis aktiviert (m1, 7d)'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Gedächtnis kann nicht aktiviert werden: e1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Gedächtnis kann nicht aktiviert werden: a1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Endpunkt-URL erforderlich'), JSON.stringify(msgs));
  assert.ok(seen.includes('1 Triple'), 'one triple');
  assert.ok(seen.includes('2 Triples'), 'two triples');
  assert.ok(seen.includes('Registrierungen (1)'), 'registrations count');
  assert.ok(seen.includes('<code>device_aliases</code>'), 'the code word stays marked up');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a missing field in the alias or triple form shows the translated toast and sends nothing', async () => {
  const h = boot(bundle('de'));
  h.reply(() => Promise.resolve({}));
  const forms = [
    [{ aliasName: 'a', aliasServer: '' }, 'aliasCreate'],
    [{ aliasName: '', aliasServer: 's' }, 'aliasCreate'],
    [{ kgSubject: '', kgPredicate: 'p', kgObject: 'o' }, 'kgAddTriple'],
    [{ kgSubject: 's', kgPredicate: '', kgObject: 'o' }, 'kgAddTriple'],
    [{ kgSubject: 's', kgPredicate: 'p', kgObject: '' }, 'kgAddTriple'],
  ];
  for (const [vals, fn] of forms) {
    for (const [id, v] of Object.entries(vals)) h.ids[id].value = v;
    h.sb[fn]();
  }
  await tick();
  assert.equal(h.calls.length, 0, JSON.stringify(h.calls));
  assert.deepEqual(h.toasts.map(x => x.msg), [
    'Alias und Server sind erforderlich', 'Alias und Server sind erforderlich',
    'Subjekt, Prädikat und Objekt sind erforderlich', 'Subjekt, Prädikat und Objekt sind erforderlich',
    'Subjekt, Prädikat und Objekt sind erforderlich',
  ]);
});

// Markup in every value, so a key drawn without escapeHtml leaves a raw <u> in the markup.
function pseudoHostile() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = placeholders(en[k]);
    out[k] = '⟦' + k + '⟧<u>"&' + (ph ? ' ' + ph.split(',').join(' ') : '');
  }
  return out;
}

async function drive(bundleObj) {
  const h = boot(bundleObj);
  const drawn = [];
  const grab = () => {
    for (const id of ['pushNotificationsPanel', 'deviceAliasesList', 'kgPanel', 'kgResults']) {
      const e = h.ids[id];
      drawn.push(String(e.innerHTML || '') + String(e.textContent || ''));
    }
  };
  h.reply(() => Promise.resolve({ registrations: [{ id: 'r1', endpoint: 'https://x' }], aliases: [], success: true, model: 'm1', dimensions: 7, triples: [] }));
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  h.sb.loadKgPanel();
  await tick();
  grab();
  h.reply((url) => Promise.resolve(url.includes('device-aliases') ? [{ alias: 'a', server: 's' }] : { registrations: [], triples: [{ subject: 's', predicate: 'p', object: 'o' }], success: true, model: 'm1', dimensions: 7 }));
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7, triples: [{ subject: 's', predicate: 'p', object: 'o' }] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7, triples: [{ subject: 's', predicate: 'p', object: 'o' }, { subject: 's2', predicate: 'p', object: 'o' }] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.reply(() => Promise.resolve({ success: true, triples: [] }));
  h.sb.kgQuery();
  await tick();
  grab();
  h.sb.pushRegister();
  h.sb.aliasCreate();
  h.sb.kgAddTriple();
  h.ids.pushEndpointInput.value = 'https://up.example.com/UP';
  h.ids.aliasName.value = 'a';
  h.ids.aliasServer.value = 's';
  h.ids.kgSubject.value = 's';
  h.ids.kgPredicate.value = 'p';
  h.ids.kgObject.value = 'o';
  h.reply(() => Promise.resolve({ success: true, model: 'm1', dimensions: 7 }));
  h.sb.pushRegister();
  h.sb.pushUnregister('r1');
  h.sb.pushSendTest();
  h.sb.aliasCreate();
  h.sb.aliasDelete('a');
  h.sb.kgAddTriple();
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  await tick();
  h.reply(() => Promise.resolve({ success: false, error: 'e1' }));
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  await tick();
  h.reply(() => Promise.reject(new Error('a1')));
  h.sb.testMemoryConnection();
  h.sb.testAndEnableMemory({ checked: true });
  h.sb.loadPushPanel();
  h.sb.loadDeviceAliasesPanel();
  await tick();
  grab();
  return { h, drawn, seen: h.toasts.map(x => x.msg).concat(drawn).join('\n') };
}


// Source: AGENT.md "Localization Rule" (translated text is shown through t() and escaped when drawn into markup)
test('every key drawn into markup is HTML-escaped', async () => {
  const { drawn } = await drive(pseudoHostile());
  const html = drawn.join('\n');
  const textContentKeys = ['state_querying', 'kg_no_triples_for_entity'];
  const missing = [];
  let checked = 0;
  for (const key of NEW_KEYS.map(x => x[0]).concat(REUSED_KEYS)) {
    if (textContentKeys.includes(key)) continue;
    if (!html.includes('⟦' + key + '⟧')) continue;
    checked++;
    if (!html.includes('⟦' + key + '⟧&lt;u&gt;&quot;&amp;')) missing.push(key);
  }
  assert.ok(checked >= 20, 'checked ' + checked);
  assert.deepEqual(missing, [], 'drawn without escaping');
  const rawAt = html.split('\n').join(' ').split('<u>').map((part, i, a) => i < a.length - 1 ? part.slice(-40) : null).filter(Boolean).filter(x => !textContentKeys.some(k => x.endsWith('⟦' + k + '⟧')));
  assert.deepEqual(rawAt, [], 'a raw <u> reached the markup');
});
