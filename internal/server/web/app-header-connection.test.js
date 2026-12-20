'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');
const { installFakeDom } = require('./testutil_fake_dom');

const WEB = __dirname;
const bundle = (lang) => JSON.parse(fs.readFileSync(path.join(WEB, 'locales', lang + '.json'), 'utf8'));
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

function useBundle(sb, lang) {
  sb.window._i18n.bundle = bundle(lang);
  sb.window._i18n.fallback = bundle('en');
  sb.window._i18n.current = lang;
  sb.window._i18n.ready = true;
}

function load(lang) {
  const sandbox = buildSandbox();
  const dom = installFakeDom(sandbox, {});
  const stubbed = sandbox.document.getElementById;
  const absentWhenUnmade = new Set(['wsStateChip', 'serverPickerConnState', 'debugPanel', 'statusDot', 'serverPickerModal', 'serverPickerDot', 'serverPickerBtn']);
  sandbox.document.getElementById = (id) => dom.byId(id) || (absentWhenUnmade.has(id) ? null : stubbed(id));
  const clock = { now: 0, seq: 0, timers: [] };
  sandbox.setTimeout = (fn, ms) => { const id = ++clock.seq; clock.timers.push({ id, fn, at: clock.now + (ms || 0) }); return id; };
  sandbox.clearTimeout = (id) => { clock.timers = clock.timers.filter(t => t.id !== id); };
  sandbox.URLSearchParams = URLSearchParams;
  vm.createContext(sandbox);
  loadScript(path.join(WEB, 'app.js'), sandbox);
  useBundle(sandbox, lang || 'en');

  const mk = (tag, id, cls) => {
    const e = dom.makeEl(tag);
    if (id) e.setAttribute('id', id);
    if (cls) e.setAttribute('class', cls);
    return e;
  };
  const header = mk('header', '', 'header');
  header.insertBefore = (c, ref) => {
    c.parentNode = header; c.removed = false;
    const i = header.children.indexOf(ref);
    if (i < 0) header.children.push(c); else header.children.splice(i, 0, c);
    return c;
  };
  dom.body.appendChild(header);
  const btn = mk('button', 'serverPickerBtn', 'header-server-btn');
  btn.setAttribute('onclick', 'openServerPickerModal()');
  btn.closest = (sel) => (sel === '#serverPickerBtn' ? btn : null);
  const dot = mk('span', 'serverPickerDot', 'header-server-dot is-local');
  dot.closest = (sel) => (sel === '#serverPickerBtn' ? btn : null);
  const nm = mk('span', 'serverPickerName', 'header-server-name');
  btn.appendChild(dot);
  btn.appendChild(nm);
  header.appendChild(mk('span', 'headerTitle', 'header-title'));
  header.appendChild(btn);

  const calls = { reconnect: 0 };
  sandbox.forceRefreshConnection = () => { calls.reconnect++; };
  sandbox.showToast = () => {};
  sandbox._ensureLocalHostname = () => {};
  sandbox._probePickerReachability = () => {};
  vm.runInContext('state.servers = { servers: [] }; state.activeServer = null; state.activeView = "sessions";', sandbox);

  const advance = (ms) => {
    const end = clock.now + ms;
    for (;;) {
      const due = clock.timers.filter(t => t.at <= end).sort((a, b) => a.at - b.at || a.id - b.id)[0];
      if (!due) break;
      clock.timers = clock.timers.filter(t => t !== due);
      clock.now = due.at;
      due.fn();
    }
    clock.now = end;
  };
  return { sb: sandbox, dom, header, btn, dot, calls, advance, mk };
}

const setState = (h, connected, attempt, online) => {
  vm.runInContext(`state.connected = ${connected}; state.reconnectAttempt = ${attempt};`, h.sb);
  h.sb.navigator.onLine = online;
  h.sb.updateStatusDot();
};

const pointer = (h, type, target, x, y) => h.dom.fire(type, { target, clientX: x || 0, clientY: y || 0 });

function click(h, target) {
  const ev = { target, stopped: false, prevented: false, stopPropagation() { ev.stopped = true; }, stopImmediatePropagation() { ev.stopped = true; }, preventDefault() { ev.prevented = true; } };
  h.dom.fire('click', ev);
  if (!ev.stopped && target.dispatch) target.dispatch('click', ev);
  if (!ev.stopped && target.getAttribute && target.getAttribute('onclick')) vm.runInContext(target.getAttribute('onclick'), h.sb);
  return ev;
}

function boot(h) {
  h.dom.fire('DOMContentLoaded', {});
}

const pickerOpen = (h) => !!h.dom.byId('serverPickerModal');
const closePicker = (h) => vm.runInContext('closeServerPickerModal()', h.sb);

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('dot state: connected, reconnecting at attempt 3 and offline set data-ws and the title on the selector dot', () => {
  const h = load();
  const en = bundle('en');
  setState(h, true, 0, true);
  assert.equal(h.dot.getAttribute('data-ws'), 'connected');
  assert.equal(h.dot.getAttribute('title'), en.status_connected);
  setState(h, false, 3, true);
  assert.equal(h.dot.getAttribute('data-ws'), 'reconnecting');
  assert.equal(h.dot.getAttribute('title'), en.ws_state_label_reconnecting_attempt.replace('%1$s', '3'));
  setState(h, true, 0, false);
  assert.equal(h.dot.getAttribute('data-ws'), 'offline');
  assert.equal(h.dot.getAttribute('title'), en.ws_state_label_offline);
  assert.ok(!h.dot.className.split(/\s+/).some(c => ['connected', 'reconnecting', 'offline'].includes(c)), 'the state is never put in the class name');
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('dot state survives renderServerDropdown after a server switch and a navigation', () => {
  const h = load();
  setState(h, false, 2, true);
  vm.runInContext('state.activeServer = "all"; renderServerDropdown();', h.sb);
  assert.equal(h.dot.getAttribute('data-ws'), 'reconnecting');
  assert.ok(h.dot.className.includes('is-all'));
  vm.runInContext('state.activeServer = null; renderServerDropdown();', h.sb);
  assert.equal(h.dot.getAttribute('data-ws'), 'reconnecting');
  assert.ok(h.dot.className.includes('is-local'));
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('renderServerDropdown paints the state itself when nothing called updateStatusDot yet', () => {
  const h = load();
  vm.runInContext('state.connected = false; state.reconnectAttempt = 0;', h.sb);
  h.sb.navigator.onLine = false;
  assert.equal(h.dot.getAttribute('data-ws'), null);
  vm.runInContext('renderServerDropdown()', h.sb);
  assert.equal(h.dot.getAttribute('data-ws'), 'offline');
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('chip: made before the selector button while not connected, never inside it, gone when connected', () => {
  const h = load();
  const en = bundle('en');
  setState(h, true, 0, true);
  assert.equal(h.dom.byId('wsStateChip'), null, 'no chip while connected');
  setState(h, false, 3, true);
  let chip = h.dom.byId('wsStateChip');
  assert.ok(chip, 'chip exists while reconnecting');
  assert.equal(chip.textContent, en.update_status_dot_retry.replace('%1$s', '3'));
  assert.equal(chip.parentNode, h.header, 'the chip is a child of the header');
  assert.equal(h.header.children[h.header.children.indexOf(chip) + 1], h.btn, 'and the previous sibling of the button');
  assert.ok(!h.btn.contains(chip), 'never inside the button');
  setState(h, true, 0, false);
  chip = h.dom.byId('wsStateChip');
  assert.equal(chip.textContent, en.ws_state_label_offline);
  assert.equal(h.header.children.filter(c => c.id === 'wsStateChip').length, 1, 'one chip, reused');
  setState(h, true, 0, true);
  assert.equal(h.dom.byId('wsStateChip'), null, 'removed once connected');
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('long press: a 600 ms hold on the selector reconnects once', () => {
  const h = load();
  boot(h);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(599);
  assert.equal(h.calls.reconnect, 0);
  h.advance(1);
  assert.equal(h.calls.reconnect, 1);
  pointer(h, 'pointerup', h.btn, 10, 10);
  h.advance(5000);
  assert.equal(h.calls.reconnect, 1);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('tap: a 599 ms press then click opens the picker and does not reconnect', () => {
  const h = load();
  boot(h);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(599);
  pointer(h, 'pointerup', h.btn, 10, 10);
  click(h, h.btn);
  h.advance(5000);
  assert.equal(h.calls.reconnect, 0);
  assert.ok(pickerOpen(h));
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('move cancels: a move of 11 px cancels the hold, a move of 10 px does not', () => {
  const h = load();
  boot(h);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  pointer(h, 'pointermove', h.btn, 21, 10);
  h.advance(2000);
  assert.equal(h.calls.reconnect, 0);
  pointer(h, 'pointerup', h.btn, 21, 10);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  pointer(h, 'pointermove', h.btn, 20, 10);
  h.advance(700);
  assert.equal(h.calls.reconnect, 1);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('click after hold is consumed: the hold does not open the picker, a later tap does', () => {
  const h = load();
  boot(h);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(700);
  pointer(h, 'pointerup', h.btn, 10, 10);
  const other = h.mk('button', 'otherControl', '');
  h.header.appendChild(other);
  assert.equal(click(h, other).stopped, false, 'a click on another control is not swallowed');
  click(h, h.btn);
  assert.equal(h.calls.reconnect, 1);
  assert.ok(!pickerOpen(h), 'the click that ends a hold opens nothing');
  h.advance(3000);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(100);
  pointer(h, 'pointerup', h.btn, 10, 10);
  click(h, h.btn);
  assert.ok(pickerOpen(h), 'a later tap opens it');
  assert.equal(h.calls.reconnect, 1);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('swallow expiry: a hold that ends off the button leaves no click-eating listener, the next tap opens the picker', () => {
  const h = load();
  boot(h);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(700);
  assert.equal(h.calls.reconnect, 1);
  pointer(h, 'pointerup', h.btn, 10, 10);
  h.advance(1100);
  pointer(h, 'pointerdown', h.btn, 10, 10);
  h.advance(100);
  pointer(h, 'pointerup', h.btn, 10, 10);
  click(h, h.btn);
  assert.ok(pickerOpen(h), 'a tap after the swallow window expired opens the picker');
  assert.equal(h.calls.reconnect, 1);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('hold on the connection indicator: a click on the selector within a second still opens the picker', () => {
  const h = load();
  boot(h);
  const ind = h.mk('div', 'ind', 'connection-indicator');
  ind.closest = (sel) => (sel === '.connection-indicator' ? ind : null);
  pointer(h, 'pointerdown', ind, 5, 5);
  h.advance(600);
  assert.equal(h.calls.reconnect, 1);
  pointer(h, 'pointerup', ind, 5, 5);
  h.advance(500);
  click(h, h.btn);
  assert.ok(pickerOpen(h), 'an indicator hold does not arm the selector swallow');
  assert.equal(h.calls.reconnect, 1);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('contextmenu on the selector is prevented, on another element it is not', () => {
  const h = load();
  boot(h);
  const ev = { target: h.btn, prevented: false, preventDefault() { ev.prevented = true; } };
  h.dom.fire('contextmenu', ev);
  assert.equal(ev.prevented, true);
  const other = h.mk('div', 'other');
  other.closest = () => null;
  const ev2 = { target: other, prevented: false, preventDefault() { ev2.prevented = true; } };
  h.dom.fire('contextmenu', ev2);
  assert.equal(ev2.prevented, false);
});

// Source: docs/howto/multi-servers.md "Switch between servers (header server button)": hold the button about 600 ms (move less than 10 px) to reconnect; a tap opens the Servers window
test('connection indicator and toast Reconnect still reconnect', () => {
  const h = load();
  boot(h);
  const ind = h.mk('div', 'ind', 'connection-indicator');
  ind.closest = (sel) => (sel === '.connection-indicator' ? ind : null);
  pointer(h, 'pointerdown', ind, 5, 5);
  h.advance(599);
  assert.equal(h.calls.reconnect, 0);
  h.advance(1);
  assert.equal(h.calls.reconnect, 1);
  pointer(h, 'pointerup', ind, 5, 5);
  pointer(h, 'pointerdown', ind, 5, 5);
  pointer(h, 'pointermove', ind, 17, 5);
  h.advance(2000);
  assert.equal(h.calls.reconnect, 1, 'a move of 11 px cancels the indicator hold too');
  pointer(h, 'pointerup', ind, 17, 5);

  const container = h.mk('div', 'toasts', 'toast-container');
  container.insertBefore = (c) => container.appendChild(c);
  h.sb.document.querySelector = (sel) => (sel === '.toast-container' ? container : null);
  h.sb.showError('Disconnected', '__RECONNECT_BUTTON__');
  const rb = container.querySelector('.toast-error-reconnect');
  assert.ok(rb, 'the disconnect toast has its Reconnect button');
  rb.click();
  assert.equal(h.calls.reconnect, 2);
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('triple tap does nothing: three quick clicks on the selector never open the console', () => {
  const h = load();
  boot(h);
  for (let i = 0; i < 3; i++) { click(h, h.btn); h.advance(100); }
  assert.equal(h.dom.byId('debugPanel'), null);
  assert.equal(h.calls.reconnect, 0);
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('updateStatusDot with no dot or no selector button does not throw and makes no chip', () => {
  const h = load();
  h.header.children = [];
  h.sb.navigator.onLine = false;
  assert.doesNotThrow(() => h.sb.updateStatusDot());
  assert.equal(h.dom.byId('wsStateChip'), null);
  const h2 = load();
  h2.header.children = [];
  h2.header.appendChild(h2.dot);
  assert.doesNotThrow(() => setState(h2, true, 0, false));
  assert.equal(h2.dot.getAttribute('data-ws'), 'offline');
  assert.equal(h2.dom.byId('wsStateChip'), null, 'no selector button, so no chip is placed');
});
function rowText(modal, action) {
  return modal.querySelector('[data-picker-action="' + action + '"]').querySelector('.server-picker-row-label').textContent;
}

function openPicker(h) {
  vm.runInContext('openServerPickerModal()', h.sb);
  const modal = h.dom.byId('serverPickerModal');
  assert.ok(modal, 'the Servers window is open');
  return modal;
}

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('picker rows: the state line, then Reconnect, then Diagnostic console, then the server list', () => {
  const h = load();
  const en = bundle('en');
  setState(h, true, 0, true);
  const modal = openPicker(h);
  const html = modal.innerHTML;
  const at = (s) => html.indexOf(s);
  assert.ok(at('id="serverPickerConnState"') > 0, 'state line present');
  assert.ok(at('id="serverPickerConnState"') < at('data-picker-action="reconnect"'));
  assert.ok(at('data-picker-action="reconnect"') < at('data-picker-action="diagnostic"'));
  assert.ok(at('data-picker-action="diagnostic"') < at('id="serverPickerModalList"'));
  const line = h.dom.byId('serverPickerConnState');
  assert.equal(line.getAttribute('role'), 'status');
  assert.equal(line.textContent, en.status_connected);
  assert.equal(rowText(modal, 'reconnect'), 'Reconnect and check for update');
  assert.equal(rowText(modal, 'diagnostic'), 'Diagnostic console');
  assert.ok(h.dom.byId('serverPickerModalList').querySelectorAll('button').length >= 2, 'the server rows follow unchanged');
  assert.ok(h.dom.active() && h.dom.active().getAttribute('aria-current') === 'true', 'focus stays on the active server row');
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('picker state line reads Connected, Offline and Reconnecting (attempt 2) and follows updateStatusDot while open', () => {
  const h = load();
  setState(h, true, 0, true);
  openPicker(h);
  const line = () => h.dom.byId('serverPickerConnState').textContent;
  assert.equal(line(), 'Connected');
  setState(h, true, 0, false);
  assert.equal(line(), 'Offline');
  setState(h, false, 2, true);
  assert.equal(line(), 'Reconnecting (attempt 2)');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('picker rows and state line read from the German bundle', () => {
  const h = load('de');
  const de = bundle('de');
  setState(h, false, 2, true);
  const modal = openPicker(h);
  assert.equal(h.dom.byId('serverPickerConnState').textContent, de.ws_state_label_reconnecting_attempt.replace('%1$s', '2'));
  assert.equal(rowText(modal, 'reconnect'), de.server_picker_reconnect_row);
  assert.equal(rowText(modal, 'diagnostic'), de.server_picker_diagnostic_row);
  assert.notEqual(de.server_picker_reconnect_row, bundle('en').server_picker_reconnect_row);
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('picker Reconnect row closes the window and reconnects once', () => {
  const h = load();
  const modal = openPicker(h);
  const row = modal.querySelector('[data-picker-action="reconnect"]');
  vm.runInContext(row.getAttribute('onclick'), h.sb);
  assert.ok(!pickerOpen(h), 'the window closed');
  assert.equal(h.calls.reconnect, 1);
  assert.equal(h.dom.byId('debugPanel'), null);
});

// Source: docs/datawatch-definitions.md "Server selector": the dot shows the connection state, a hold reconnects and the Servers window lists the state and two rows
test('picker Diagnostic console row closes the window and opens #debugPanel with the logged events', () => {
  const h = load();
  const en = bundle('en');
  vm.runInContext('window._debugLog = [{ ts: "12:00:00", type: "WS", msg: "socket opened" }];', h.sb);
  const modal = openPicker(h);
  const row = modal.querySelector('[data-picker-action="diagnostic"]');
  vm.runInContext(row.getAttribute('onclick'), h.sb);
  assert.ok(!pickerOpen(h), 'the window closed');
  const panel = h.dom.byId('debugPanel');
  assert.ok(panel, 'the console is open');
  assert.ok(panel.innerHTML.includes('socket opened'));
  assert.ok(panel.innerHTML.includes(en.show_debug_panel_clear));
  assert.ok(panel.innerHTML.includes(en.show_debug_panel_copy_json));
  assert.equal(h.calls.reconnect, 0);
  closePicker(h);
});

// Source: docs/howto/multi-servers.md "Phone-width header": the header fits 320 to 430 px with every control a 44 px hit area
test('pill: renderAlertPill at 0, 12, 99, 100, 123 and muted writes the text and only state styles', () => {
  const h = load();
  const pill = h.mk('span', 'headerAlertPill', 'header-alert-pill');
  h.header.appendChild(pill);
  const draw = (alerts, muted) => {
    vm.runInContext(`window._alertDock.alerts = ${JSON.stringify(alerts)}; window._alertDock.muted = ${muted};`, h.sb);
    h.sb.renderAlertPill();
    return pill.textContent;
  };
  assert.equal(draw([], false), '\u{1F514} 0');
  assert.equal(draw([{ n: 12 }], false), '\u{1F514} 12');
  assert.equal(draw([{ n: 99 }], false), '\u{1F514} 99');
  assert.equal(draw([{ n: 100 }], false), '\u{1F514} 99+');
  assert.equal(draw([{ n: 100 }, { n: 23 }], false), '\u{1F514} 99+');
  assert.equal(draw([{ n: 3 }], true), '\u{1F515} ' + bundle('en').alert_dock_muted_short);
  const written = Object.keys(pill.style).sort();
  assert.deepEqual(written, ['background', 'borderColor', 'display', 'opacity'], 'the script writes state colours and display only: ' + written.join(','));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('locale parity: the two new keys exist in the five bundles with the same placeholders', () => {
  const en = bundle('en');
  assert.equal(en.server_picker_reconnect_row, 'Reconnect and check for update');
  assert.equal(en.server_picker_diagnostic_row, 'Diagnostic console');
  const ph = (s) => (String(s).match(/%\d+\$[sd]/g) || []).sort();
  ['server_picker_reconnect_row', 'server_picker_diagnostic_row'].forEach(key => {
    LANGS.forEach(lang => {
      const b = bundle(lang);
      assert.equal(typeof b[key], 'string', `${lang}.json lacks ${key}`);
      assert.ok(b[key].trim().length > 0, `${lang}.json has an empty ${key}`);
      assert.deepEqual(ph(b[key]), ph(en[key]), `${lang}.json changes the placeholders of ${key}`);
      if (lang !== 'en') assert.notEqual(b[key], en[key], `${lang}.json carries the English value of ${key}`);
    });
  });
  LANGS.forEach(lang => assert.equal(bundle(lang).header_status_dot_title, undefined, `${lang}.json still carries the removed dot title`));
});
