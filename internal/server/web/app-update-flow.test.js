const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vmmod = require('vm');
const { buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const LANGS = ['de', 'es', 'fr', 'ja'];
const bundles = {};
for (const lang of ['en'].concat(LANGS)) {
  bundles[lang] = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function fill(s, vars) {
  return s.replace(/%(\d+)\$[sd]/g, (_, n) => String(vars[Number(n) - 1]));
}

function plain(x) {
  return JSON.parse(JSON.stringify(x));
}

function recorder() {
  const el = { textContent: '', className: '', innerHTML: '', style: {}, removed: false };
  el.classList = { add() {}, remove() {}, toggle() {}, contains() { return false; } };
  el.remove = () => { el.removed = true; };
  return el;
}

function loadApp(lang, byId) {
  const sandbox = buildSandbox({ byId: byId || {} });
  vmmod.createContext(sandbox);
  loadScript(APP_JS, sandbox);
  sandbox._i18n.bundle = bundles[lang];
  sandbox._i18n.fallback = {};
  sandbox._toasts = [];
  sandbox._errors = [];
  vmmod.runInContext('showToast = (m, k, d) => { _toasts.push([m, k, d]); }; showError = (title, body) => { _errors.push([title, body]); };', sandbox);
  return sandbox;
}

function overlay(lang, data) {
  const els = { updTitle: recorder(), updPhase: recorder(), updBarFill: recorder(), updMeta: recorder(), updateProgressOverlay: recorder() };
  const s = loadApp(lang, els);
  s._data = data;
  vmmod.runInContext('handleUpdateProgress(_data)', s);
  return els;
}

function answerWith(s, responses) {
  s.fetch = (url) => {
    const r = responses[url];
    if (r instanceof Error) return Promise.reject(r);
    return Promise.resolve(r.ok === false
      ? { ok: false, statusText: 'x', text: () => Promise.resolve(r.text) }
      : { ok: true, json: () => Promise.resolve(r.json) });
  };
}

for (const lang of LANGS) {
  const b = bundles[lang];

  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

  test('update overlay in ' + lang + ' shows the translated title, phase word and download lines', () => {
    const els = overlay(lang, { version: '1.2.3', phase: 'downloading', downloaded: 512 * 1024, total: 1024 * 1024 });
    assert.equal(els.updTitle.textContent, fill(b.update_overlay_title, ['v1.2.3']));
    assert.equal(els.updPhase.textContent, b.update_phase_downloading);
    assert.equal(els.updMeta.textContent, fill(b.update_progress_pct, ['50', '512.0 KB', '1.0 MB']));
    assert.notEqual(els.updPhase.textContent, bundles.en.update_phase_downloading);

    const unknown = overlay(lang, { version: '1.2.3', phase: 'starting', downloaded: 2048, total: 0 });
    assert.equal(unknown.updPhase.textContent, b.update_phase_starting);
    assert.equal(unknown.updMeta.textContent, fill(b.update_progress_unknown_total, ['2.0 KB']));
    // Source: app.js:2348 — an unknown phase passes through untranslated; no locale key is invented for it
    const weird = overlay(lang, { version: '1', phase: 'weird' });
    assert.equal(weird.updPhase.textContent, 'weird');
  });

  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

  test('update overlay in ' + lang + ' shows the installed, restarting and failed phases from the bundle', () => {
    const installed = overlay(lang, { version: '1.2.3', phase: 'installed' });
    assert.equal(installed.updPhase.textContent, b.update_phase_installed);
    assert.equal(installed.updMeta.textContent, b.update_installed_restarting);
    const restarting = overlay(lang, { version: '1.2.3', phase: 'restarting' });
    assert.equal(restarting.updPhase.textContent, b.update_phase_restarting);
    assert.equal(restarting.updMeta.textContent, b.update_daemon_restarting);
    const failed = overlay(lang, { version: '1.2.3', phase: 'failed', code: 'update_failed', args: ['disk full'] });
    assert.equal(failed.updPhase.textContent, b.update_phase_failed);
    assert.equal(failed.updMeta.textContent, 'disk full');
    const bare = overlay(lang, { version: '1.2.3', phase: 'failed' });
    assert.equal(bare.updMeta.textContent, b.update_failed_generic);
    const withError = overlay(lang, { version: '1.2.3', phase: 'failed', error: 'English sentence' });
    assert.equal(withError.updMeta.textContent, b.update_failed_generic, 'a frame error field is never shown');
  });

  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

  test('About card update check in ' + lang + ' shows the bundle text', async () => {
    const about = recorder();
    const s = loadApp(lang, { aboutUpdate: about });
    answerWith(s, { '/api/update/check': { json: { status: 'update_available', current_version: '1.0.0', latest_version: '2.0.0' } } });
    vmmod.runInContext('checkForUpdate()', s);
    await flushAsync();
    assert.ok(about.innerHTML.includes(fill(b.update_available_line, ['2.0.0', '1.0.0'])), about.innerHTML);
    assert.ok(about.innerHTML.includes('>' + b.settings_update + '</button>'), about.innerHTML);

    answerWith(s, { '/api/update/check': { json: { status: 'up_to_date', current_version: '1.0.0', latest_version: '1.0.0' } } });
    vmmod.runInContext('checkForUpdate()', s);
    await flushAsync();
    assert.ok(about.innerHTML.includes(fill(b.update_up_to_date_line, ['1.0.0'])), about.innerHTML);

    answerWith(s, { '/api/update/check': new Error('boom') });
    vmmod.runInContext('checkForUpdate()', s);
    await flushAsync();
    assert.ok(about.innerHTML.includes(b.settings_check_failed), about.innerHTML);
    assert.ok(!about.innerHTML.includes(bundles.en.settings_check_failed) || lang === 'en');
  });

  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

  test('About card update run in ' + lang + ' shows the downloading line, the installing toast and the failure from the bundle', async () => {
    const about = recorder();
    const s = loadApp(lang, { aboutUpdate: about });
    answerWith(s, { '/api/update': { json: { status: 'installing', version: '2.0.0', code: 'update_installing', args: ['2.0.0'] } } });
    vmmod.runInContext('runUpdate()', s);
    assert.ok(about.innerHTML.includes(b.update_downloading_wait), about.innerHTML);
    await flushAsync();
    assert.deepEqual(plain(s._toasts), [[fill(b.update_installing_toast, ['2.0.0']), 'info', 8000]]);

    s._toasts.length = 0;
    answerWith(s, { '/api/update': { json: { status: 'up_to_date', version: '2.0.0' } } });
    vmmod.runInContext('runUpdate()', s);
    await flushAsync();
    assert.ok(about.innerHTML.includes(fill(b.update_already_current_line, ['2.0.0'])), about.innerHTML);
    assert.deepEqual(plain(s._toasts), []);

    answerWith(s, { '/api/update': { ok: false, text: 'version check failed: offline' } });
    vmmod.runInContext('runUpdate()', s);
    await flushAsync();
    assert.ok(about.innerHTML.includes(fill(b.update_failed_line, ['version check failed: offline'])), about.innerHTML);
  });

  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

  test('restart in ' + lang + ' shows the bundle toast and the bundle failure title with the REST error text', async () => {
    const s = loadApp(lang);
    answerWith(s, { '/api/restart': { json: {} } });
    vmmod.runInContext('restartDaemon()', s);
    await flushAsync();
    assert.deepEqual(plain(s._toasts), [[b.restart_toast_restarting, 'info', 6000]]);

    s._toasts.length = 0;
    answerWith(s, { '/api/restart': { ok: false, text: 'restart not available' } });
    vmmod.runInContext('restartDaemon()', s);
    await flushAsync();
    assert.deepEqual(plain(s._errors), [[b.restart_failed_title, 'restart not available']]);
    assert.deepEqual(plain(s._toasts), []);
  });
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility

test('the five phases of the overlay are the five bundle keys, in English too', () => {
  for (const phase of ['starting', 'downloading', 'installed', 'restarting', 'failed']) {
    const els = overlay('en', { version: '1', phase });
    assert.equal(els.updPhase.textContent, bundles.en['update_phase_' + phase]);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the overlay builds its markup from empty slots and fills title and phase from the bundle', () => {
  const made = [];
  const els = { updTitle: recorder(), updPhase: recorder(), updBarFill: recorder(), updMeta: recorder() };
  const s = loadApp('de', els);
  s.document.getElementById = (id) => (id === 'updateProgressOverlay' ? null : els[id]);
  s.document.createElement = () => {
    const el = recorder();
    made.push(el);
    return el;
  };
  s._data = { version: '1.2.3', phase: 'downloading', downloaded: 0, total: 0 };
  vmmod.runInContext('handleUpdateProgress(_data)', s);
  assert.equal(made.length, 1);
  assert.ok(made[0].innerHTML.includes('id="updTitle"></span>'), made[0].innerHTML);
  assert.ok(made[0].innerHTML.includes('id="updPhase"></span>'), made[0].innerHTML);
  assert.ok(!made[0].innerHTML.includes('Updating to') && !made[0].innerHTML.includes('>starting<'), 'no English in the markup');
  assert.equal(els.updTitle.textContent, fill(bundles.de.update_overlay_title, ['v1.2.3']));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('an empty bundle value is shown empty: no English fallback is left in the update screens', async () => {
  const blank = Object.assign({}, bundles.de, { update_installed_restarting: '', update_daemon_restarting: '', settings_checking: '', settings_check_failed: '' });
  const els = { updTitle: recorder(), updPhase: recorder(), updBarFill: recorder(), updMeta: recorder(), updateProgressOverlay: recorder() };
  const s = loadApp('de', els);
  s._i18n.bundle = blank;
  s._data = { version: '1.2.3', phase: 'installed' };
  vmmod.runInContext('handleUpdateProgress(_data)', s);
  assert.equal(els.updMeta.textContent, '');
  s._data = { version: '1.2.3', phase: 'restarting' };
  vmmod.runInContext('handleUpdateProgress(_data)', s);
  assert.equal(els.updMeta.textContent, '');

  const about = recorder();
  const s2 = loadApp('de', { aboutUpdate: about });
  s2._i18n.bundle = blank;
  answerWith(s2, { '/api/update/check': { json: null } });
  vmmod.runInContext('checkForUpdate()', s2);
  assert.ok(!about.innerHTML.includes('Checking'), about.innerHTML);
  await flushAsync();
  assert.ok(!about.innerHTML.includes('Check failed'), about.innerHTML);
});
