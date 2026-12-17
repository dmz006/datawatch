'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub.js');

const SOURCE = 'AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals';

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

function load(byId) {
  const sandbox = buildSandbox({ byId: byId || {} });
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  return sandbox;
}

function useBundle(sb, lang) {
  sb.window._i18n.bundle = bundle(lang);
  sb.window._i18n.fallback = bundle('en');
  sb.window._i18n.current = lang;
  sb.window._i18n.ready = true;
}

function fakeEl(attrs, text, allowHTML) {
  const el = { attrs: Object.assign({}, attrs), text, writes: [] };
  el.getAttribute = n => (n in el.attrs ? el.attrs[n] : null);
  el.hasAttribute = n => n in el.attrs;
  el.setAttribute = (n, v) => { el.attrs[n] = v; el.writes.push('@' + n); };
  el.removeAttribute = n => { delete el.attrs[n]; };
  Object.defineProperty(el, 'textContent', {
    get() { return el.text; },
    set(v) { el.text = v; el.writes.push('text'); },
  });
  Object.defineProperty(el, 'title', {
    get() { return el.attrs.title || ''; },
    set(v) { el.attrs.title = v; el.writes.push('@title'); },
  });
  Object.defineProperty(el, 'innerHTML', { get() { return ''; }, set() { if (!allowHTML) throw new Error('innerHTML written'); } });
  Object.defineProperty(el, 'outerHTML', { get() { return ''; }, set() { throw new Error('outerHTML written'); } });
  el.insertAdjacentHTML = () => { throw new Error('insertAdjacentHTML called'); };
  el.style = {};
  el.dataset = {};
  el.classList = { add() {}, remove() {}, toggle() {}, contains() { return false; } };
  el.querySelector = () => null;
  el.querySelectorAll = () => [];
  el.addEventListener = () => {};
  el.appendChild = () => {};
  el.remove = () => {};
  el.focus = () => {};
  return el;
}

function rootOf(els) {
  return {
    querySelectorAll(sel) {
      const names = sel.split(',').map(s => s.trim().replace(/^\[|\]$/g, ''));
      return els.filter(e => names.some(n => n in e.attrs));
    },
  };
}

function decode(s) {
  return s.replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"');
}

function pageElements() {
  const html = fs.readFileSync(path.join(__dirname, 'index.html'), 'utf8').replace(/<!--[\s\S]*?-->/g, '');
  const tag = /<([a-zA-Z][a-zA-Z0-9]*)\b((?:[^>"']|"[^"]*"|'[^']*')*)>/g;
  const out = [];
  let m;
  while ((m = tag.exec(html))) {
    const attrs = {};
    const a = /([a-zA-Z_:][-\w:.]*)(?:="([^"]*)")?/g;
    let am;
    while ((am = a.exec(m[2]))) attrs[am[1]] = am[2] === undefined ? '' : decode(am[2]);
    const after = html.slice(tag.lastIndex);
    const textMatch = /^([^<]*)</.exec(after);
    const text = textMatch ? decode(textMatch[1]).trim() : '';
    out.push(fakeEl(attrs, text));
  }
  return out.filter(e => e.attrs.id || e.attrs.title !== undefined || e.attrs['aria-label'] !== undefined || 'data-i18n' in e.attrs || 'data-i18n-attrs' in e.attrs);
}

const HEADER = {
  serverPickerBtn: { 'aria-label': 'header_server_button_label_local', title: 'server_local_label' },
  headerScopeBtn: { 'aria-label': 'header_scope_button_label_all', title: 'header_scope_button_label_all' },
  headerIdentityBtn: { title: 'header_identity_button_title', 'aria-label': 'header_identity_button_label' },
  headerHelpLink: { title: 'navigate_open_documentation_for_view', 'aria-label': 'progress_help_label' },
  headerSearchBtn: { title: 'navigate_toggle_search_filters', 'aria-label': 'header_search_button_label' },
  headerPauseBtn: { title: 'pause_badge_title_idle', 'aria-label': 'pause_badge_title_idle' },
  headerAlertPill: { title: 'alert_pill_tip' },
  headerRefreshSpinner: { title: 'projects_card_refreshing', 'aria-label': 'branch_refresh_state_label' },
  headerFullscreenBtn: { title: 'apply_pwa_expanded_expand_window', 'aria-label': 'apply_pwa_expanded_expand_window' },
  headerInstallBtn: { title: 'header_install_button_label', 'aria-label': 'header_install_button_label' },
  statusDot: { title: 'header_status_dot_title' },
  newSessionFab: { title: 'fab_new_session', 'aria-label': 'sessions_fab_new' },
};

const SAME_AS_ENGLISH_IN_DE = new Set(['nav_observer', 'nav_dashboard']);

const NEW_KEYS = {
  apply_pwa_expanded_expand_window: 'Expand window',
  apply_pwa_expanded_restore_window_size: 'Restore window size',
  automata_sync_fab_new_template: 'New template',
  header_identity_button_label: 'Identity wizard',
  header_identity_button_title: 'Operator Identity Wizard',
  header_install_button_label: 'Install app',
  header_scope_button_label_all: 'Scope: All',
  header_search_button_label: 'Toggle search',
  header_server_button_label_local: 'Server: This server',
  header_status_dot_title: 'Long-press to reconnect + check for app update',
  navigate_open_documentation_for_view: 'Open documentation for this view',
  navigate_toggle_automata_filters: 'Toggle Automata filters',
  navigate_toggle_search_filters: 'Toggle search & filters',
  ws_state_label_offline: 'Offline',
  ws_state_label_reconnecting_attempt: 'Reconnecting (attempt %1$s)',
  common_saved: 'Saved',
  common_saved_detail: 'Saved: %1$s',
  common_save_failed: 'Save failed',
  common_save_failed_detail: 'Save failed: %1$s',
  common_delete_failed: 'Delete failed',
  common_delete_failed_detail: 'Delete failed: %1$s',
  common_deleted: 'Deleted',
  common_toggle_failed: 'Toggle failed',
  common_failed_detail: 'Failed: %1$s',
  common_test_failed_detail: 'Test failed: %1$s',
  common_error_detail: 'Error: %1$s',
  common_cancel_failed: 'Cancel failed',
  common_copied: 'Copied',
  common_copied_to_clipboard: 'Copied to clipboard',
  common_enter_project_directory: 'Enter a project directory',
};

function placeholders(s) {
  return (s.match(/%\d+\$[sd]/g) || []).sort();
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs sets two attributes of one element from the bundle, through setAttribute only', () => {
  const sb = load();
  sb.window._i18n.bundle = { key_a: 'Eins', key_b: 'Zwei' };
  const el = fakeEl({ 'data-i18n-attrs': 'title:key_a;aria-label:key_b' });
  sb.applyI18nDOM(rootOf([el]));
  assert.equal(el.attrs.title, 'Eins');
  assert.equal(el.attrs['aria-label'], 'Zwei');
  assert.deepEqual(el.writes, ['@title', '@aria-label']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs combines with data-i18n so one element gets its text and its attributes', () => {
  const sb = load();
  sb.window._i18n.bundle = { key_a: 'Eins', key_b: 'Zwei', key_c: 'Drei' };
  const el = fakeEl({ 'data-i18n': 'key_c', 'data-i18n-attrs': 'title:key_a;aria-label:key_b' }, 'old');
  sb.applyI18nDOM(rootOf([el]));
  assert.equal(el.text, 'Drei');
  assert.equal(el.attrs.title, 'Eins');
  assert.equal(el.attrs['aria-label'], 'Zwei');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs ignores spaces, empty parts, a part with no colon, no attribute or no key', () => {
  const sb = load();
  sb.window._i18n.bundle = { key_a: 'Eins', key_b: 'Zwei', key_x: 'X' };
  const el = fakeEl({ 'data-i18n-attrs': ' title : key_a ; ; aria-label:key_b;placeholder;alt: ;:key_x;noColon ' });
  sb.applyI18nDOM(rootOf([el]));
  assert.equal(el.attrs.title, 'Eins');
  assert.equal(el.attrs['aria-label'], 'Zwei');
  assert.deepEqual(el.writes, ['@title', '@aria-label']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs ignores a part with no colon even when its text minus the last letter names an allowed attribute', () => {
  const sb = load();
  sb.window._i18n.bundle = { altt: 'X', titlex: 'Y' };
  const el = fakeEl({ 'data-i18n-attrs': 'altt;titlex' });
  sb.applyI18nDOM(rootOf([el]));
  assert.deepEqual(el.writes, []);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs writes each of title, aria-label, placeholder and alt', () => {
  const sb = load();
  sb.window._i18n.bundle = { k: 'Wert' };
  const el = fakeEl({ 'data-i18n-attrs': 'title:k;aria-label:k;placeholder:k;alt:k' });
  sb.applyI18nDOM(rootOf([el]));
  assert.deepEqual(el.writes, ['@title', '@aria-label', '@placeholder', '@alt']);
  ['title', 'aria-label', 'placeholder', 'alt'].forEach(n => assert.equal(el.attrs[n], 'Wert'));
});

['onclick', 'href', 'src', 'style', 'srcdoc', 'value', 'onload'].forEach(name => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  test(`data-i18n-attrs never writes the ${name} attribute`, () => {
    const sb = load();
    sb.window._i18n.bundle = { k: 'javascript:alert(1)' };
    const el = fakeEl({ 'data-i18n-attrs': `${name}:k` });
    sb.applyI18nDOM(rootOf([el]));
    assert.deepEqual(el.writes, []);
    assert.equal(name in el.attrs, false);
  });
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs never writes a translation as markup', () => {
  const sb = load();
  sb.window._i18n.bundle = { k: '<img src=x onerror=alert(1)>' };
  const el = fakeEl({ 'data-i18n': 'k', 'data-i18n-attrs': 'title:k' });
  assert.doesNotThrow(() => sb.applyI18nDOM(rootOf([el])));
  assert.equal(el.text, '<img src=x onerror=alert(1)>');
  assert.equal(el.attrs.title, '<img src=x onerror=alert(1)>');
  assert.deepEqual(el.writes, ['text', '@title']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n-attrs with an unknown key shows the key', () => {
  const sb = load();
  const el = fakeEl({ 'data-i18n-attrs': 'title:no_such_key_anywhere' });
  sb.applyI18nDOM(rootOf([el]));
  assert.equal(el.attrs.title, 'no_such_key_anywhere');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('data-i18n with data-i18n-attr still translates the one named attribute and not the text', () => {
  const sb = load();
  sb.window._i18n.bundle = { k: 'Titel' };
  const el = fakeEl({ 'data-i18n': 'k', 'data-i18n-attr': 'title' }, 'keep');
  sb.applyI18nDOM(rootOf([el]));
  assert.deepEqual(el.writes, ['@title']);
  assert.equal(el.text, 'keep');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('applyI18nDOM is idempotent and follows a language switch', () => {
  const sb = load();
  const el = fakeEl({ 'data-i18n-attrs': 'title:k;aria-label:k2' });
  const root = rootOf([el]);
  sb.window._i18n.bundle = { k: 'Titel', k2: 'Etikett' };
  sb.applyI18nDOM(root);
  sb.applyI18nDOM(root);
  assert.equal(el.attrs.title, 'Titel');
  assert.equal(el.attrs['aria-label'], 'Etikett');
  sb.window._i18n.bundle = { k: 'Título', k2: 'Etiqueta' };
  sb.applyI18nDOM(root);
  assert.equal(el.attrs.title, 'Título');
  assert.equal(el.attrs['aria-label'], 'Etiqueta');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('under the German bundle every header element of index.html shows its German attributes and text', () => {
  const sb = load();
  useBundle(sb, 'de');
  const de = bundle('de');
  const els = pageElements();
  const byId = {};
  els.forEach(e => { if (e.attrs.id) byId[e.attrs.id] = e; });
  const english = els.map(e => ({ title: e.attrs.title, label: e.attrs['aria-label'], text: e.text }));
  sb.applyI18nDOM(rootOf(els));
  Object.keys(HEADER).forEach(id => {
    const el = byId[id];
    assert.ok(el, `index.html has no element #${id}`);
    Object.keys(HEADER[id]).forEach(attr => {
      const key = HEADER[id][attr];
      assert.equal(el.attrs[attr], de[key], `#${id} ${attr} is not the German value of ${key}`);
    });
  });
  assert.equal(byId.serverPickerName.text, de.server_local_label);
  els.forEach((el, i) => {
    const id = el.attrs.id || el.attrs['data-i18n'] || el.attrs.class;
    if (SAME_AS_ENGLISH_IN_DE.has(el.attrs['data-i18n'])) return;
    if (english[i].title !== undefined) assert.notEqual(el.attrs.title, english[i].title, `${id} keeps the English title`);
    if (english[i].label !== undefined) assert.notEqual(el.attrs['aria-label'], english[i].label, `${id} keeps the English aria-label`);
  });
  assert.notEqual(byId.serverPickerName.text, 'This server');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('under the Spanish bundle the header buttons change again', () => {
  const sb = load();
  useBundle(sb, 'de');
  const els = pageElements();
  sb.applyI18nDOM(rootOf(els));
  useBundle(sb, 'es');
  sb.applyI18nDOM(rootOf(els));
  const es = bundle('es');
  const search = els.find(e => e.attrs.id === 'headerSearchBtn');
  assert.equal(search.attrs.title, es.navigate_toggle_search_filters);
  assert.equal(search.attrs['aria-label'], es.header_search_button_label);
});

function recordingIds() {
  const ids = ['headerSearchBtn', 'headerHelpLink', 'newSessionFab', 'serverPickerBtn', 'headerScopeBtn', 'serverPickerName', 'serverPickerDot', 'headerFullscreenBtn', 'statusDot'];
  const byId = {};
  ids.forEach(i => { byId[i] = fakeEl({}, '', i === 'headerFullscreenBtn'); });
  return byId;
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('navigate writes the search, help and new-session titles from the German bundle', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  const de = bundle('de');
  sb.navigate('sessions');
  assert.equal(byId.headerSearchBtn.attrs.title, de.navigate_toggle_search_filters);
  assert.equal(byId.headerHelpLink.attrs.title, de.navigate_open_documentation_for_view);
  assert.equal(byId.newSessionFab.attrs.title, de.fab_new_session);
  assert.equal(byId.newSessionFab.attrs['aria-label'], de.sessions_fab_new);
  sb.navigate('alerts');
  assert.equal(byId.headerHelpLink.attrs.title, de.alerts_help_tip);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('navigate shows the Automata filter title from the German bundle on the Automata view', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  sb.navigate('autonomous');
  assert.equal(byId.headerSearchBtn.attrs.title, bundle('de').navigate_toggle_automata_filters);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the shared new-session button follows the Automata sub-tab in the German bundle', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  const de = bundle('de');
  sb._automataSyncFab('templates');
  assert.equal(byId.newSessionFab.attrs.title, de.fab_new_template);
  assert.equal(byId.newSessionFab.attrs['aria-label'], de.automata_sync_fab_new_template);
  sb._automataSyncFab('automation');
  assert.equal(byId.newSessionFab.attrs['aria-label'], de.automation_new);
  sb._automataSyncFab('automata');
  assert.equal(byId.newSessionFab.attrs.title, de.fab_launch_auto);
  assert.equal(byId.newSessionFab.attrs['aria-label'], de.fab_launch_auto);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the scope and server buttons are written from the German bundle', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  const de = bundle('de');
  sb.renderScopeButton();
  assert.equal(byId.headerScopeBtn.attrs['aria-label'], 'Bereich: ' + de.header_scope_all);
  sb.renderServerDropdown();
  assert.equal(byId.serverPickerBtn.attrs['aria-label'], 'Server: ' + de.server_local_label);
  assert.equal(byId.serverPickerBtn.attrs.title, de.server_local_label);
  assert.equal(byId.serverPickerName.text, de.server_local_label);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the server button label and unreachable suffix are written from the Spanish bundle for a peer and for All', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'es');
  const es = bundle('es');
  vm.runInContext("state.activeServer = 'peer1'; state.servers = [{ name: 'peer1', label: 'Peer One' }]; _serverReachability['peer1'] = false;", sb);
  sb.renderServerDropdown();
  assert.equal(byId.serverPickerBtn.attrs['aria-label'], 'Servidor: Peer One ' + es.server_dropdown_unreachable);
  assert.equal(byId.serverPickerBtn.attrs.title, 'Peer One ' + es.server_dropdown_unreachable);
  vm.runInContext("state.activeServer = ''; _localHostname = 'box1';", sb);
  sb.renderServerDropdown();
  assert.equal(byId.serverPickerBtn.attrs.title, 'box1');
  assert.equal(byId.serverPickerName.text, 'box1');
  vm.runInContext("state.activeServer = 'all';", sb);
  sb.renderServerDropdown();
  assert.equal(byId.serverPickerBtn.attrs.title, es.server_dropdown_all);
  sb.window._i18n.bundle = Object.assign({}, es, { server_all_label: 'Todos' });
  sb.renderServerDropdown();
  assert.equal(byId.serverPickerName.text, 'Todos');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the expand-window button title is written from the German bundle in both states and again when the bundle is ready', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  const de = bundle('de');
  vm.runInContext('_pwaExpanded = true; _applyPwaExpanded();', sb);
  assert.equal(byId.headerFullscreenBtn.attrs.title, de.apply_pwa_expanded_restore_window_size);
  vm.runInContext('_pwaExpanded = false; _applyPwaExpanded();', sb);
  assert.equal(byId.headerFullscreenBtn.attrs.title, de.apply_pwa_expanded_expand_window);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the expand-window title stays English before the bundle loads and is repainted when it is ready', async () => {
  const byId = recordingIds();
  const sb = load(byId);
  sb.fetch = (url) => {
    const m = /\/locales\/([a-z]+)\.json/.exec(String(url));
    return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(bundle(m[1])) });
  };
  sb.localStorage.setItem('datawatch.locale', 'de');
  vm.runInContext('_pwaExpanded = true; _applyPwaExpanded();', sb);
  assert.equal(byId.headerFullscreenBtn.attrs.title, 'Restore window size');
  await sb.initI18n();
  assert.equal(byId.headerFullscreenBtn.attrs.title, bundle('de').apply_pwa_expanded_restore_window_size);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the connection dot title is written from the German bundle for each connection state', () => {
  const byId = recordingIds();
  const sb = load(byId);
  useBundle(sb, 'de');
  const de = bundle('de');
  vm.runInContext('state.connected = true; state.reconnectAttempt = 0;', sb);
  sb.navigator.onLine = true;
  sb.updateStatusDot();
  assert.equal(byId.statusDot.attrs.title, de.status_connected);
  vm.runInContext('state.connected = false; state.reconnectAttempt = 3;', sb);
  sb.updateStatusDot();
  assert.equal(byId.statusDot.attrs.title, de.ws_state_label_reconnecting_attempt.replace('%1$s', '3'));
  sb.navigator.onLine = false;
  sb.updateStatusDot();
  assert.equal(byId.statusDot.attrs.title, de.ws_state_label_offline);
});

Object.keys(NEW_KEYS).forEach(key => {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  test(`locale key ${key} is in all five bundles with the English value, the same placeholders and a translation`, () => {
    const en = bundle('en');
    assert.equal(en[key], NEW_KEYS[key]);
    LANGS.forEach(lang => {
      const b = bundle(lang);
      assert.equal(typeof b[key], 'string', `${lang}.json lacks ${key}`);
      assert.ok(b[key].length > 0, `${lang}.json has an empty ${key}`);
      assert.deepEqual(placeholders(b[key]), placeholders(en[key]), `${lang}.json changes the placeholders of ${key}`);
      if (lang !== 'en') assert.notEqual(b[key], en[key], `${lang}.json carries the English value of ${key}`);
    });
  });
});
