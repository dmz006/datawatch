'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript, makeStubElement } = require('./testutil_browser_stub');

const BACKDROP = 'sessionsSheetBackdrop';
const bundle = (lang) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));

function loadApp() {
  let html = '';
  let painted = null;
  let moved = [];
  const node = () => {
    const n = makeStubElement();
    n.id = BACKDROP;
    n.parentNode = { replaceChild(next) { painted = next; } };
    n.remove = () => { moved = moved.filter((m) => m !== n); };
    return n;
  };
  const view = makeStubElement((v) => {
    html = v;
    moved = [];
    painted = v.includes(`id="${BACKDROP}"`) ? node() : null;
  });
  view.appendChild = (n) => { if (n.id === BACKDROP) moved.push(n); };
  const sb = buildSandbox({ byId: { view } });
  const byId = sb.document.getElementById;
  sb.document.getElementById = (id) => (id === BACKDROP ? painted || moved[0] || null : byId(id));
  const live = { keydown: new Set(), click: new Set() };
  sb.document.addEventListener = (type, fn) => { if (live[type]) live[type].add(fn); };
  sb.document.removeEventListener = (type, fn) => { if (live[type]) live[type].delete(fn); };
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb._i18n.bundle = bundle('en');
  vm.runInContext(`
    state.sessions = [
      { id: 'a', state: 'running',       hostname: 'n1', project_dir: '/p', backend_family: 'claude-code', tags: [] },
      { id: 'b', state: 'waiting_input', hostname: 'n2', project_dir: '/p', backend_family: 'claude-code', tags: [] },
    ];
    state.activeView = 'sessions'; state.showHistory = true; state.sessionStateChip = 'all';
    state.sessionFilter = ''; state.sessionTreeView = false;
    state._filtersCollapsed = false; state.sessionGroupBy = null;
    state.sessionsViewMode = 'list'; state._sessionsSheetOpen = false;
  `, sb);
  sb.renderSessionsView();
  const run = (code) => vm.runInContext(code, sb);
  const onclick = (re) => {
    const m = re.exec(html);
    assert.ok(m, `no element matches ${re}`);
    return m[1];
  };
  return {
    sb, run, live, onclick,
    view: () => html,
    onScreen: () => (html.includes(`id="${BACKDROP}"`) ? 1 : 0) + moved.length,
    tapFilters: () => run(onclick(/id="sessionsFiltersBtn" onclick="([^"]+)"/)),
  };
}

const PATHS = {
  'the Filters button again': (app) => app.tapFilters(),
  'the close button': (app) => app.run(app.onclick(/class="sessions-sheet-close" onclick="([^"]+)"/)),
  'Escape': (app) => [...app.live.keydown].forEach((fn) => fn({ key: 'Escape' })),
  'a tap on the backdrop': (app) => {
    const code = app.onclick(/id="sessionsSheetBackdrop" onclick="([^"]+)"/);
    const backdrop = app.sb.document.getElementById(BACKDROP);
    app.sb.event = { target: backdrop, currentTarget: backdrop };
    app.run(code);
  },
  'a tap outside the panel': (app) => [...app.live.click].forEach((fn) => fn({ target: { closest: () => null } })),
};

const CASES = {
  'on a freshly opened sheet': (app) => app.tapFilters(),
  'after two list refreshes': (app) => {
    app.tapFilters();
    app.sb.renderSessionsView();
    app.sb.renderSessionsView();
  },
  'after leaving the Sessions view and coming back': (app) => {
    app.tapFilters();
    app.sb.navigate('alerts');
    app.sb.navigate('sessions');
    app.tapFilters();
  },
  'after opening, closing and opening again': (app) => {
    app.tapFilters();
    app.run('sessionsFiltersClose()');
    app.tapFilters();
  },
  'after a chip in the sheet was changed': (app) => {
    app.tapFilters();
    app.sb.setSessionStateChip('running');
  },
  'after a language switch': (app) => {
    app.tapFilters();
    app.sb._i18n.bundle = bundle('de');
    app.sb.renderSessionsView();
  },
};

for (const [when, arrange] of Object.entries(CASES)) {
  for (const [how, close] of Object.entries(PATHS)) {
    // Source: docs/howto/sessions-tiles-and-grouping.md, "The Filters sheet": The same button toggles it closed again — and so does a tap outside the sheet, its close button, or Escape
    test(`${how} closes the sheet ${when}`, () => {
      const app = loadApp();
      arrange(app);
      assert.equal(app.run('state._sessionsSheetOpen'), true);
      assert.equal(app.onScreen(), 1);
      close(app);
      assert.equal(app.run('state._sessionsSheetOpen'), false);
      assert.equal(app.run('state._sessionsSheetListening'), false);
      assert.equal(app.live.click.size + app.live.keydown.size, 0);
      assert.equal(app.onScreen(), 0, 'the sheet is still on screen');
      assert.match(app.view(), /id="sessionsFiltersBtn"[^>]*aria-expanded="false"/);
    });
  }
}

// Source: docs/howto/sessions-tiles-and-grouping.md, "The Filters sheet": While the sheet is open it is never redrawn out from under you
test('a list refresh keeps the open sheet as the same node', () => {
  const app = loadApp();
  app.tapFilters();
  const before = app.sb.document.getElementById(BACKDROP);
  app.sb.renderSessionsView();
  assert.equal(app.sb.document.getElementById(BACKDROP), before);
  assert.equal(app.onScreen(), 1);
});
