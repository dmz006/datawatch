'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');
const { installFakeDom } = require('./testutil_fake_dom');

const WEB = __dirname;
const W = 400;
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = (lang) => JSON.parse(fs.readFileSync(path.join(WEB, 'locales', lang + '.json'), 'utf8'));
// Remove HTML comments until none is left, so a nested opener cannot survive one pass.
const stripComments = (s) => { let prev; do { prev = s; s = s.replace(/<!--[\s\S]*?-->/g, ''); } while (s !== prev); return s; };
const INDEX = stripComments(fs.readFileSync(path.join(WEB, 'index.html'), 'utf8'));
const MARKUP = INDEX.slice(INDEX.indexOf('<header class="header">'), INDEX.indexOf('</header>') + '</header>'.length)
  + INDEX.slice(INDEX.indexOf('<div id="headerOverflowMenu"'), INDEX.indexOf('</div>', INDEX.indexOf('<div id="headerOverflowMenu"')) + '</div>'.length);
const NO_ENTRIES_MARKUP = MARKUP
  .replace(/<button type="button" id="headerOverflowIdentity"[\s\S]*?<\/button>/, '')
  .replace(/<a id="headerOverflowHelp"[\s\S]*?<\/a>/, '')
  .replace(/<button type="button" id="headerOverflowExpand"[\s\S]*?<\/button>/, '');

function load(width, opts) {
  opts = opts || {};
  const sandbox = buildSandbox();
  const dom = installFakeDom(sandbox, {});
  const media = { width, listeners: [] };
  sandbox.matchMedia = (q) => {
    const m = /max-width:\s*(\d+)px/.exec(q);
    const mn = /min-width:\s*(\d+)px/.exec(q);
    return {
      get matches() { return mn ? media.width >= Number(mn[1]) : !!m && media.width <= Number(m[1]); },
      addEventListener(type, fn) { media.listeners.push(fn); },
    };
  };
  sandbox.document.querySelector = (sel) => dom.body.querySelector(sel);
  sandbox.URLSearchParams = URLSearchParams;
  vm.createContext(sandbox);
  loadScript(path.join(WEB, 'app.js'), sandbox);
  sandbox.window._i18n.bundle = bundle('en');
  sandbox.window._i18n.fallback = bundle('en');
  sandbox.window._i18n.current = 'en';
  sandbox.window._i18n.ready = true;
  dom.body.innerHTML = opts.markup === undefined ? MARKUP : opts.markup;
  if (opts.strict) sandbox.document.getElementById = (id) => dom.byId(id);
  if (opts.hideEntries) {
    const lookup = sandbox.document.getElementById;
    sandbox.document.getElementById = (id) => (id === 'headerOverflowIdentity' || id === 'headerOverflowHelp' ? null : lookup(id));
  }
  const h = { sb: sandbox, dom, media };
  h.header = dom.body.querySelector('.header');
  h.btn = dom.byId('headerOverflowBtn');
  h.menu = dom.byId('headerOverflowMenu');
  h.identity = dom.byId('headerOverflowIdentity');
  h.help = dom.byId('headerOverflowHelp');
  if (h.menu) h.menu.hidden = true;
  h.opened = [];
  vm.runInContext('renderProjectsView = function () {}; renderAutonomousView = function () {};', sandbox);
  vm.runInContext('openIdentityWizard = function () { globalThis.__identityCalls = (globalThis.__identityCalls || 0) + 1; };', sandbox);
  return h;
}

const call = (h, code) => vm.runInContext(code, h.sb);
const identityCalls = (h) => h.sb.__identityCalls || 0;
const tap = (h, el) => {
  h.dom.fire('pointerdown', { target: el });
  const code = el.getAttribute('onclick');
  if (code) call(h, code);
};
const open = (h) => tap(h, h.btn);
const isOpen = (h) => h.menu.hidden === false;
const entryIds = (h) => call(h, '_headerOverflowEntries().map(e => e.id).join(",")');

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu is on every page and width and holds Identity and Help.
test('More is in the row and opens its menu on every page at 320 and 1280 px', () => {
  [320, 1280].forEach((width) => {
    ['sessions', 'alerts', 'settings', 'autonomous'].forEach((view) => {
      const h = load(width);
      h.sb.navigate(view);
      assert.ok(!h.btn.hidden, `More is shown on ${view} at ${width}px`);
      open(h);
      assert.ok(isOpen(h), `the menu opens on ${view} at ${width}px`);
      assert.equal(h.btn.getAttribute('aria-expanded'), 'true');
    });
  });
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu is on every page and width and holds Identity and Help.
test('the menu lists Identity first and Help second, and the Automata page is still marked', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  assert.ok(h.header.classList.contains('on-automata'), 'the header is marked as the Automata page');
  assert.equal(entryIds(h), 'headerOverflowIdentity,headerOverflowHelp');
  h.sb.navigate('sessions');
  assert.ok(!h.header.classList.contains('on-automata'), 'Sessions is not marked as the Automata page');
  assert.equal(entryIds(h), 'headerOverflowIdentity,headerOverflowHelp', 'Identity and Help are on Sessions too');
  h.menu.children.forEach(c => assert.ok(c.id === 'headerOverflowIdentity' || c.id === 'headerOverflowHelp' || c.id === 'headerOverflowExpand'));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu is on every page and width and holds Identity and Help.
test('menu opens by click and by Enter and Space and moves focus to Identity', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  assert.equal(h.btn.tagName, 'BUTTON', 'a real button, so Enter and Space click it');
  assert.equal(h.btn.getAttribute('type'), 'button');
  assert.equal(h.btn.getAttribute('aria-haspopup'), 'true');
  assert.equal(h.btn.getAttribute('aria-controls'), 'headerOverflowMenu');
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  open(h);
  assert.ok(isOpen(h));
  assert.equal(h.dom.active(), h.identity, 'focus moved to the first entry, Identity');
  assert.deepEqual(h.menu.children.map(c => c.id), ['headerOverflowIdentity', 'headerOverflowHelp', 'headerOverflowExpand'], 'Identity, Help, then Expand window');
  tap(h, h.btn);
  assert.ok(!isOpen(h), 'a second tap closes it');
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  call(h, 'toggleOverflowMenu()');
  assert.ok(isOpen(h), 'the keyboard path calls the same toggle');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu holds Identity on every page and opens the Identity wizard.
test('Identity entry on Sessions closes the menu and calls openIdentityWizard once', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  open(h);
  tap(h, h.identity);
  assert.ok(!isOpen(h));
  assert.equal(identityCalls(h), 1);
  assert.equal(h.identity.textContent, bundle('en').header_identity_button_title);
  assert.equal(h.identity.getAttribute('data-i18n'), 'header_identity_button_title');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu holds Help, which opens the address of the page.
test('Help entry carries the address and title of each page, opens in a new tab and is absent on New session', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  assert.equal(h.help.tagName, 'A');
  assert.equal(h.help.hidden, false);
  assert.match(h.help.href, /#sessions-list$/);
  assert.equal(h.help.getAttribute('target'), '_blank');
  assert.equal(h.help.getAttribute('rel'), 'noopener');
  assert.equal(h.help.title, bundle('en').navigate_open_documentation_for_view);
  h.sb.navigate('alerts');
  assert.match(h.help.href, /alerts-and-notifications\.md$/);
  assert.equal(h.help.title, bundle('en').alerts_help_tip, 'Alerts uses its own tooltip');
  h.sb.navigate('sessions');
  call(h, 'document.body.classList.add("new-session-active")');
  call(h, '_headerOverflowSync()');
  assert.equal(h.help.hidden, true, 'New session has no Help entry');
  assert.equal(entryIds(h), 'headerOverflowIdentity');
  call(h, 'document.body.classList.remove("new-session-active")');
  call(h, '_headerOverflowSync()');
  assert.equal(h.help.hidden, false, 'Help comes back when the New session panel closes');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu takes the Help address from the page, not from the hidden row link.
test('the menu Help address does not follow the row link', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  const row = h.dom.byId('headerHelpLink');
  row.href = '/row-copy';
  call(h, '_headerOverflowSync()');
  assert.match(h.help.href, /#sessions-list$/, 'the menu takes its address from the page map');
  assert.equal(call(h, '_headerHelpTarget("sessions").href'), h.help.href);
});

// Source: docs/howto/multi-servers.md "Phone-width header": the Help entry on Automata follows the sub-tab, as the row link did.
test('the Help entry follows the Automata sub-tab and closes the menu when chosen', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  const hrefs = [];
  ['projects', 'automation'].forEach((tab) => {
    call(h, `switchAutomataTab(${JSON.stringify(tab)})`);
    hrefs.push(h.help.href);
    assert.equal(h.help.href, call(h, '_headerHelpTarget("autonomous").href'), `the menu link follows the page map on ${tab}`);
  });
  assert.notEqual(hrefs[0], hrefs[1], 'the two sub-tabs have different anchors');
  assert.match(hrefs[1], /#automation$/);
  open(h);
  tap(h, h.help);
  assert.ok(!isOpen(h));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More button is hidden only when the page has no entry.
test('More is hidden on a page with no entries and the menu does not open', () => {
  const h = load(W, { markup: NO_ENTRIES_MARKUP, hideEntries: true });
  h.sb.navigate('sessions');
  assert.equal(h.btn.hidden, true, 'no Identity and no Help: More is hidden');
  assert.equal(entryIds(h), '');
  open(h);
  assert.ok(!isOpen(h), 'a hidden More does not open');
});

// Source: docs/howto/multi-servers.md "Phone-width header": Escape closes the More menu and focus returns to its button.
test('Escape closes and returns focus', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  h.dom.fire('keydown', { key: 'Tab' });
  assert.ok(isOpen(h), 'another key leaves it open');
  h.dom.fire('keydown', { key: 'Escape' });
  assert.ok(!isOpen(h));
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  assert.equal(h.dom.active(), h.btn, 'focus is back on the More button');
});

// Source: docs/howto/multi-servers.md "Phone-width header": a tap outside closes the More menu.
test('outside tap closes and an inside tap on an entry does not leave it open', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  open(h);
  h.dom.fire('pointerdown', { target: h.menu });
  assert.ok(isOpen(h), 'a press on the panel itself keeps it open');
  const outside = h.dom.body.querySelector('.header-title') || h.header;
  h.dom.fire('pointerdown', { target: outside });
  assert.ok(!isOpen(h), 'a press outside closes it');
  open(h);
  tap(h, h.help);
  assert.ok(!isOpen(h), 'choosing Help closes it');
});

// Source: docs/howto/multi-servers.md "Phone-width header": a page change closes the More menu.
test('navigate to another page closes the menu', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  assert.ok(isOpen(h));
  h.sb.navigate('settings');
  assert.ok(!isOpen(h));
  assert.ok(!h.header.classList.contains('on-automata'));
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  h.sb.navigate('autonomous');
  open(h);
  assert.ok(isOpen(h));
  h.sb.navigate('autonomous');
  assert.ok(!isOpen(h), 'a navigate() to the same page closes it too');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu binds one set of listeners however often it opens.
test('the press and key listeners bind once however often the menu opens', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  open(h);
  const down = h.dom.listenerCount('pointerdown');
  const keys = h.dom.listenerCount('keydown');
  tap(h, h.btn);
  open(h);
  assert.equal(h.dom.listenerCount('pointerdown'), down);
  assert.equal(h.dom.listenerCount('keydown'), keys);
});

// Source: docs/howto/multi-servers.md "Phone-width header": a press or Escape does nothing while the More menu is closed.
test('an outside press or Escape with the menu closed leaves everything alone', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  tap(h, h.btn);
  h.menu.hidden = false;
  h.dom.doc.activeElement = h.dom.body;
  h.dom.fire('pointerdown', { target: h.dom.body });
  assert.equal(h.menu.hidden, false, 'a press outside does not touch a menu the script did not open');
  h.dom.fire('keydown', { key: 'Escape' });
  assert.equal(h.dom.active(), h.dom.body, 'Escape does not move focus while closed');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu opens even when it has no entries to focus.
test('an empty panel opens without moving focus', () => {
  const h = load(W);
  h.sb.navigate('sessions');
  h.menu.children = [];
  h.dom.doc.activeElement = h.dom.body;
  assert.doesNotThrow(() => open(h));
  assert.ok(isOpen(h));
  assert.equal(h.dom.active(), h.dom.body);
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu works without a width query, since it no longer depends on one.
test('the menu opens with no width query available', () => {
  const h = load(W);
  h.sb.matchMedia = undefined;
  h.sb.navigate('sessions');
  assert.doesNotThrow(() => open(h));
  assert.ok(isOpen(h));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the row Identity and Help stay in the markup with their handlers, and the menu does not use them.
test('row Identity and Help stay in the markup with their handlers and Automata no longer shows Identity in the row', () => {
  const h = load(W);
  const identity = h.dom.byId('headerIdentityBtn');
  const help = h.dom.byId('headerHelpLink');
  assert.ok(identity && help, 'both stay in the header markup');
  assert.equal(identity.getAttribute('onclick'), 'openIdentityWizard()');
  assert.equal(identity.getAttribute('data-i18n-attrs'), 'title:header_identity_button_title;aria-label:header_identity_button_label');
  assert.equal(help.getAttribute('data-i18n-attrs'), 'title:navigate_open_documentation_for_view;aria-label:progress_help_label');
  h.sb.navigate('autonomous');
  assert.notEqual(identity.style.display, 'inline-flex', 'navigate does not show the row Identity button on Automata');
  call(h, identity.getAttribute('onclick'));
  assert.equal(identityCalls(h), 1);
  const order = h.header.children.map(c => c.id);
  assert.ok(order.indexOf('headerHelpLink') < order.indexOf('headerOverflowBtn') && order.indexOf('headerOverflowBtn') < order.indexOf('headerSearchBtn'), 'More sits between Help and Search: ' + order.join(','));
  assert.ok(order.indexOf('headerScopeBtn') < order.indexOf('headerOverflowBtn'));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the alert count shows 99+ above 99, with the exact count in the tooltip.
test('count above 99 shows 99+ (0, 12, 99, 100, 123, 5000) in the header pill and in the legacy slot, the tooltip keeps the exact number, muted unchanged', () => {
  const h = load(390);
  const pill = h.dom.byId('headerAlertPill');
  const slot = h.dom.makeEl('span');
  slot.setAttribute('id', 'alertPillSlot');
  h.dom.body.appendChild(slot);
  const draw = (n, muted) => {
    call(h, `window._alertDock.alerts = ${n ? JSON.stringify([{ n }]) : '[]'}; window._alertDock.muted = ${!!muted};`);
    h.sb.renderAlertPill();
  };
  const want = { 0: '0', 12: '12', 99: '99', 100: '99+', 123: '99+', 5000: '99+' };
  Object.keys(want).forEach((n) => {
    draw(Number(n));
    assert.equal(pill.textContent, `\u{1F514} ${want[n]}`, `pill at ${n}`);
    assert.equal(slot.textContent, `\u{1F514} ${want[n]}`, `slot at ${n}`);
    if (Number(n)) assert.ok(pill.title.endsWith(`(${n})`), `tooltip keeps ${n}: ${pill.title}`);
    if (Number(n)) assert.ok(slot.title.endsWith(`(${n})`));
  });
  draw(5000, true);
  assert.equal(pill.textContent, '\u{1F515} ' + bundle('en').alert_dock_muted_short);
  assert.equal(slot.textContent, '\u{1F515} ' + bundle('en').alert_dock_muted_short);
});

// Source: docs/howto/multi-servers.md "Phone-width header": the Paused word becomes the pause icon, with the full words as its accessible name.
test('paused word hidden by the narrow rule keeps the text and the accessible name', () => {
  const sandbox = buildSandbox();
  const dom = installFakeDom(sandbox, {});
  sandbox.t = (k) => k;
  sandbox.escHtml = (s) => String(s);
  vm.createContext(sandbox);
  loadScript(path.join(WEB, 'app-pause.js'), sandbox);
  dom.body.innerHTML = '<button id="headerPauseBtn" class="header-pause-btn">x<span id="headerPauseLabel"></span></button>';
  const btn = dom.byId('headerPauseBtn');
  const label = dom.byId('headerPauseLabel');
  sandbox.window._pause = { state: { paused: true, global: { reason: 'r' } } };
  sandbox.window.pauseRepaintAll();
  assert.equal(label.textContent, 'Paused', 'the word stays in the DOM');
  assert.equal(btn.getAttribute('aria-label'), 'New work is paused', 'the paused sentence is the accessible name');
  assert.equal(btn.title, btn.getAttribute('aria-label'));
  assert.equal(btn.style.opacity, '1');
  assert.equal(btn.style.color, 'var(--warning,#f59e0b)');
  sandbox.window._pause = { state: { paused: false } };
  sandbox.window.pauseRepaintAll();
  assert.equal(label.textContent, '');
  assert.equal(btn.style.opacity, '0.5');
  assert.equal(btn.style.color, 'inherit', 'idle and paused differ in colour and opacity');
});

// Source: docs/howto/multi-servers.md "Phone-width header": every user-facing string is a locale key shown through t().
test('locale parity: the More button key exists in the five bundles, English is More actions and the others differ', () => {
  const en = bundle('en');
  assert.equal(en.header_overflow_button_label, 'More actions');
  LANGS.forEach((lang) => {
    const b = bundle(lang);
    assert.equal(typeof b.header_overflow_button_label, 'string', `${lang}.json lacks header_overflow_button_label`);
    assert.ok(b.header_overflow_button_label.trim().length > 0);
    if (lang !== 'en') assert.notEqual(b.header_overflow_button_label, en.header_overflow_button_label, `${lang}.json carries the English value`);
  });
  const h = load(W);
  assert.equal(h.btn.getAttribute('data-i18n-attrs'), 'title:header_overflow_button_label;aria-label:header_overflow_button_label');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu does nothing and throws nothing when header elements are missing.
test('the menu helpers neither throw nor act when header elements are missing', () => {
  const missing = load(W, { strict: true, markup: '' });
  call(missing, 'state.activeView = "autonomous"');
  assert.doesNotThrow(() => call(missing, '_headerOverflowSync(); closeOverflowMenu(); toggleOverflowMenu();'));
  assert.equal(call(missing, '_overflowMenuOpen'), false, 'no entry, so nothing opens');
  assert.doesNotThrow(() => {
    missing.dom.fire('pointerdown', { target: missing.dom.body });
  });
  assert.doesNotThrow(() => missing.dom.fire('keydown', { key: 'Escape' }));
  assert.equal(call(missing, '_overflowMenuOpen'), false);

  const rowOnly = load(W, { strict: true, markup: '<a id="headerHelpLink" href="/row"></a>' });
  assert.doesNotThrow(() => call(rowOnly, '_headerOverflowSync()'));
  const menuOnly = load(W, { strict: true, markup: '<a id="headerOverflowHelp" href="/menu"></a>' });
  assert.doesNotThrow(() => call(menuOnly, '_headerOverflowSync()'));
  assert.equal(menuOnly.dom.byId('headerOverflowHelp').getAttribute('href'), '/menu', 'no page map entry for the default view: the menu address stays');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the row Help link and the More menu entry show the same page address.
test('the row Help link carries the same address as the menu entry on each page and Automata sub-tab', () => {
  const h = load(W);
  const row = h.dom.byId('headerHelpLink');
  ['sessions', 'alerts', 'settings'].forEach((view) => {
    h.sb.navigate(view);
    assert.equal(row.href, h.help.href, `${view}: the row and the menu agree`);
  });
  h.sb.navigate('autonomous');
  ['projects', 'automation'].forEach((tab) => {
    call(h, `switchAutomataTab(${JSON.stringify(tab)})`);
    assert.equal(row.href, h.help.href, `Automata ${tab}: the row and the menu agree`);
  });
});

// Source: docs/pwa-setup.md "Expand window entry": the Expand window entry of the More menu widens the app on wide screens.
test('Expand window is a More entry after Help only above 600 px', () => {
  const h = load(700);
  h.sb.navigate('sessions');
  const entry = h.dom.byId('headerOverflowExpand');
  assert.equal(entryIds(h), 'headerOverflowIdentity,headerOverflowHelp,headerOverflowExpand');
  assert.equal(entry.hidden, false);
  [600, 480, 360, 320].forEach((width) => {
    h.media.width = width;
    h.media.listeners.forEach(fn => fn());
    assert.equal(entryIds(h), 'headerOverflowIdentity,headerOverflowHelp', `no Expand window entry at ${width}px`);
    assert.equal(entry.hidden, true, `the entry is hidden at ${width}px`);
  });
  h.media.width = 601;
  h.media.listeners.forEach(fn => fn());
  assert.equal(entry.hidden, false, 'the entry comes back at 601px');
  assert.equal(entryIds(h), 'headerOverflowIdentity,headerOverflowHelp,headerOverflowExpand');
});

// Source: docs/pwa-setup.md "Expand window entry": the Expand window entry of the More menu widens the app on wide screens.
test('choosing Expand window closes the menu and calls toggleFullscreen once', () => {
  const h = load(700);
  h.sb.navigate('sessions');
  call(h, 'globalThis.__fsCalls = 0; toggleFullscreen = function () { globalThis.__fsCalls += 1; };');
  open(h);
  tap(h, h.dom.byId('headerOverflowExpand'));
  assert.ok(!isOpen(h), 'the menu closes');
  assert.equal(h.sb.__fsCalls, 1, 'toggleFullscreen runs once');
});

// Source: docs/pwa-setup.md "Expand window entry": the Expand window entry reads Restore window size while the window is expanded.
test('the Expand window entry label follows the expanded state', () => {
  const h = load(700);
  h.sb.navigate('sessions');
  call(h, '_applyPwaExpanded()');
  const entry = h.dom.byId('headerOverflowExpand');
  assert.equal(entry.textContent, bundle('en').apply_pwa_expanded_expand_window);
  assert.equal(entry.dataset.i18n, 'apply_pwa_expanded_expand_window');
  open(h);
  tap(h, entry);
  assert.equal(entry.textContent, bundle('en').apply_pwa_expanded_restore_window_size);
  assert.equal(entry.dataset.i18n, 'apply_pwa_expanded_restore_window_size');
  open(h);
  tap(h, entry);
  assert.equal(entry.textContent, bundle('en').apply_pwa_expanded_expand_window);
});

// Source: docs/pwa-setup.md "Expand window entry": the page still loads on a browser with no width query, one that returns nothing, or one that cannot listen for changes.
test('app.js loads with no width query, one that returns nothing, or one with no change listener', () => {
  [undefined, () => undefined, () => ({ matches: true })].forEach((mm) => {
    const sandbox = buildSandbox();
    installFakeDom(sandbox, {});
    sandbox.matchMedia = mm;
    vm.createContext(sandbox);
    assert.doesNotThrow(() => loadScript(path.join(WEB, 'app.js'), sandbox));
    assert.equal(typeof sandbox.toggleFullscreen, 'function');
    assert.doesNotThrow(() => vm.runInContext('_headerOverflowSync()', sandbox));
  });
});
