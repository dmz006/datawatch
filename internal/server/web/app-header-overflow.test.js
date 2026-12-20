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
const INDEX = fs.readFileSync(path.join(WEB, 'index.html'), 'utf8').replace(/<!--[\s\S]*?-->/g, '');
const STYLE = fs.readFileSync(path.join(WEB, 'style.css'), 'utf8').replace(new RegExp('/\\*[\\s\\S]*?\\*/', 'g'), '');
const MARKUP = INDEX.slice(INDEX.indexOf('<header class="header">'), INDEX.indexOf('</header>') + '</header>'.length)
  + INDEX.slice(INDEX.indexOf('<div id="headerOverflowMenu"'), INDEX.indexOf('</div>', INDEX.indexOf('<div id="headerOverflowMenu"')) + '</div>'.length);

function load(width, opts) {
  opts = opts || {};
  const sandbox = buildSandbox();
  const dom = installFakeDom(sandbox, {});
  const media = { width, listeners: [] };
  sandbox.matchMedia = (q) => {
    const m = /max-width:\s*(\d+)px/.exec(q);
    return {
      get matches() { return !!m && media.width <= Number(m[1]); },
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

// Source: docs/howto/multi-servers.md "Phone-width header": on the Automata page at 400 px and narrower, Identity and Help are in a More menu
test('overflow button and menu shown on Automata below W and hidden at W and above and on other pages', () => {
  const narrow = load(W);
  narrow.sb.navigate('autonomous');
  assert.ok(narrow.header.classList.contains('on-automata'), 'the header is marked as the Automata page');
  open(narrow);
  assert.ok(isOpen(narrow), `the menu opens at ${W}px on Automata`);
  assert.equal(narrow.btn.getAttribute('aria-expanded'), 'true');

  const wide = load(W + 1);
  wide.sb.navigate('autonomous');
  open(wide);
  assert.ok(!isOpen(wide), `the menu does not open at ${W + 1}px`);

  ['sessions', 'alerts', 'settings'].forEach((view) => {
    const h = load(W);
    h.sb.navigate(view);
    assert.ok(!h.header.classList.contains('on-automata'), `${view} is not marked as the Automata page`);
    open(h);
    assert.ok(!isOpen(h), `the menu does not open on ${view}`);
  });
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More button shows only on the Automata page at W px and narrower
test('the stylesheet hides the More button by default and shows it, with Identity and Help hidden, only in the W media block', () => {
  const rule = (sel) => {
    const at = STYLE.indexOf(sel + ' {');
    assert.ok(at >= 0, 'rule for ' + sel);
    return STYLE.slice(at, STYLE.indexOf('}', at));
  };
  assert.match(rule('.header > #headerOverflowBtn'), /display:\s*none/);
  const block = STYLE.slice(STYLE.indexOf(`@media (max-width: ${W}px) {\n  .header.on-automata`));
  const body = block.slice(0, block.indexOf('\n}'));
  assert.ok(body.length > 0, `a max-width ${W}px block names .header.on-automata`);
  assert.match(body, /\.header\.on-automata > #headerOverflowBtn \{ display: inline-flex; \}/);
  assert.match(body, /\.header\.on-automata > #headerIdentityBtn,\s*\.header\.on-automata > #headerHelpLink \{ display: none !important; \}/);
  assert.match(body, /\.header\.on-automata #headerPauseLabel \{ display: none; \}/);
  const tight = STYLE.slice(STYLE.indexOf('@media (max-width: 359px) {\n  .header.on-automata'));
  const tightBody = tight.slice(0, tight.indexOf('\n}'));
  assert.match(tightBody, /\.header\.on-automata \{ gap: 0; padding-left: 0; padding-right: 0; \}/);
  assert.match(tightBody, /\.header\.on-automata > #headerAlertPill \{ padding: 0 2px; font-size: 10px; \}/);
  const h = load(W);
  assert.equal(call(h, 'HEADER_OVERFLOW_QUERY'), `(max-width: ${W}px)`, 'the script and the stylesheet name the same width');
});

// Source: docs/howto/multi-servers.md "Phone-width header": one extra tap for Identity and Help on a phone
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
  assert.deepEqual(h.menu.children.map(c => c.id), ['headerOverflowIdentity', 'headerOverflowHelp'], 'two entries, Identity then Help');
  tap(h, h.btn);
  assert.ok(!isOpen(h), 'a second tap closes it');
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  call(h, 'toggleOverflowMenu()');
  assert.ok(isOpen(h), 'the keyboard path calls the same toggle');
});

// Source: docs/howto/multi-servers.md "Phone-width header": Escape closes the More menu and focus returns to its button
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

// Source: docs/howto/multi-servers.md "Phone-width header": a tap outside closes the More menu
test('outside tap closes and an inside tap on an entry does not leave it open', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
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

// Source: docs/howto/multi-servers.md "Phone-width header": choosing Identity in the More menu opens the Identity wizard
test('Identity entry closes the menu and calls openIdentityWizard once', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  tap(h, h.identity);
  assert.ok(!isOpen(h));
  assert.equal(identityCalls(h), 1);
  assert.equal(h.identity.textContent, bundle('en').header_identity_button_title);
  assert.equal(h.identity.getAttribute('data-i18n'), 'header_identity_button_title');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the Help entry opens the same page as the row's Help link
test('Help entry carries the same href and target as the row link on both Automata sub-tabs and closes the menu', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  const row = h.dom.byId('headerHelpLink');
  assert.equal(h.help.tagName, 'A');
  assert.equal(h.help.getAttribute('target'), '_blank');
  assert.equal(h.help.getAttribute('rel'), 'noopener');
  assert.equal(h.help.getAttribute('data-i18n'), 'navigate_open_documentation_for_view');
  const hrefs = [];
  ['projects', 'automation'].forEach((tab) => {
    call(h, `switchAutomataTab(${JSON.stringify(tab)})`);
    hrefs.push(h.help.href);
    assert.equal(h.help.href, row.href, `the menu link follows the row link on ${tab}`);
  });
  assert.notEqual(hrefs[0], hrefs[1], 'the two sub-tabs have different anchors');
  assert.match(hrefs[1], /#automation$/);
  open(h);
  tap(h, h.help);
  assert.ok(!isOpen(h));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu closes when the page leaves Automata
test('navigate away from Automata closes the menu', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  assert.ok(isOpen(h));
  h.sb.navigate('sessions');
  assert.ok(!isOpen(h));
  assert.ok(!h.header.classList.contains('on-automata'));
  assert.equal(h.btn.getAttribute('aria-expanded'), 'false');
  h.sb.navigate('autonomous');
  open(h);
  assert.ok(isOpen(h));
  h.sb.navigate('autonomous');
  assert.ok(!isOpen(h), 'a navigate() to the same page closes it too');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu closes when the window grows past 400 px
test('resize past W closes the menu', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  const before = h.media.listeners.length;
  open(h);
  assert.equal(h.media.listeners.length, before + 1, 'opening binds one width listener');
  h.media.width = W + 1;
  h.media.listeners.forEach(fn => fn({ matches: false }));
  assert.ok(!isOpen(h));
  h.media.width = W;
  h.media.listeners.forEach(fn => fn({ matches: true }));
  assert.ok(!isOpen(h), 'narrowing again does not reopen it');
});

// Source: docs/howto/multi-servers.md "Phone-width header": Identity and Help stay in the row above 400 px and on other pages
test('row Identity and Help still exist with their handlers', () => {
  const h = load(W);
  const identity = h.dom.byId('headerIdentityBtn');
  const help = h.dom.byId('headerHelpLink');
  assert.ok(identity && help, 'both stay in the header markup');
  assert.equal(identity.getAttribute('onclick'), 'openIdentityWizard()');
  assert.equal(identity.getAttribute('data-i18n-attrs'), 'title:header_identity_button_title;aria-label:header_identity_button_label');
  assert.equal(help.getAttribute('data-i18n-attrs'), 'title:navigate_open_documentation_for_view;aria-label:progress_help_label');
  h.sb.navigate('autonomous');
  assert.equal(identity.style.display, 'inline-flex', 'navigate still shows Identity on Automata');
  assert.equal(help.style.display, 'inline-flex', 'navigate still shows Help on Automata');
  call(h, 'document.getElementById("headerIdentityBtn")');
  call(h, identity.getAttribute('onclick'));
  assert.equal(identityCalls(h), 1);
  h.sb.navigate('sessions');
  assert.equal(identity.style.display, 'none');
  assert.equal(help.style.display, 'inline-flex', 'Help stays on Sessions at every width');
  const order = h.header.children.map(c => c.id);
  assert.ok(order.indexOf('headerHelpLink') < order.indexOf('headerOverflowBtn') && order.indexOf('headerOverflowBtn') < order.indexOf('headerSearchBtn'), 'More sits between Help and Search: ' + order.join(','));
  assert.ok(order.indexOf('headerScopeBtn') < order.indexOf('headerOverflowBtn'));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the alert count shows 99+ above 99, with the exact count in the tooltip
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

// Source: docs/howto/multi-servers.md "Phone-width header": the Paused word becomes the pause icon, with the full words as its accessible name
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

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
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

// Source: docs/howto/multi-servers.md "Phone-width header": the header keeps working while a part of the More menu is missing
test('the menu helpers neither throw nor act when header elements are missing', () => {
  const missing = load(W, { strict: true, markup: '' });
  call(missing, 'state.activeView = "autonomous"');
  assert.doesNotThrow(() => call(missing, '_headerOverflowSync(); closeOverflowMenu(); toggleOverflowMenu();'));
  assert.equal(call(missing, '_overflowMenuOpen'), true, 'the state opens even with no panel to show');
  assert.doesNotThrow(() => {
    missing.dom.fire('pointerdown', { target: missing.dom.body });
  });
  assert.equal(call(missing, '_overflowMenuOpen'), false, 'an outside press closes it with no button or panel');
  call(missing, 'toggleOverflowMenu()');
  assert.doesNotThrow(() => missing.dom.fire('keydown', { key: 'Escape' }));
  assert.equal(call(missing, '_overflowMenuOpen'), false, 'Escape closes it with no button to focus');

  const rowOnly = load(W, { strict: true, markup: '<a id="headerHelpLink" href="/row"></a>' });
  assert.doesNotThrow(() => call(rowOnly, '_headerOverflowSync()'));
  const menuOnly = load(W, { strict: true, markup: '<a id="headerOverflowHelp" href="/menu"></a>' });
  assert.doesNotThrow(() => call(menuOnly, '_headerOverflowSync()'));
  assert.equal(menuOnly.dom.byId('headerOverflowHelp').getAttribute('href'), '/menu', 'no row link: the menu address stays');
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu works where the browser has no change event for the width
test('a width query without addEventListener still opens the menu', () => {
  const h = load(W);
  h.sb.matchMedia = () => ({ matches: true });
  h.sb.navigate('autonomous');
  assert.doesNotThrow(() => open(h));
  assert.ok(isOpen(h));
});

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu binds one set of listeners
test('the press and key listeners bind once however often the menu opens', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  open(h);
  const down = h.dom.listenerCount('pointerdown');
  const keys = h.dom.listenerCount('keydown');
  const widths = h.media.listeners.length;
  tap(h, h.btn);
  open(h);
  assert.equal(h.dom.listenerCount('pointerdown'), down);
  assert.equal(h.dom.listenerCount('keydown'), keys);
  assert.equal(h.media.listeners.length, widths);
});

// Source: docs/howto/multi-servers.md "Phone-width header": a press or Escape does nothing while the More menu is closed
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

// Source: docs/howto/multi-servers.md "Phone-width header": the More menu opens even when it has no entries to focus
test('an empty panel opens without moving focus', () => {
  const h = load(W);
  h.sb.navigate('autonomous');
  h.menu.children = [];
  h.dom.doc.activeElement = h.dom.body;
  assert.doesNotThrow(() => open(h));
  assert.ok(isOpen(h));
  assert.equal(h.dom.active(), h.dom.body);
});

// Source: docs/howto/multi-servers.md "Phone-width header": a browser with no width query keeps Identity and Help in the row
test('with no width query the menu never opens', () => {
  const h = load(W);
  h.sb.matchMedia = undefined;
  h.sb.navigate('autonomous');
  assert.doesNotThrow(() => open(h));
  assert.ok(!isOpen(h));
});
