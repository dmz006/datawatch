// Release plan groups on the Projects timeline: open on demand, All lists them,
// no 40-row cut-off. Source: operator design 2026-11-27 B (one view, filters).

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript, makeStubElement, flushAsync } = require('./testutil_browser_stub');

const APP = path.join(__dirname, 'app.js');
const DAY = 86400000;
const iso = ms => new Date(ms).toISOString();
const NOW = Date.now();
const ago = d => iso(NOW - d * DAY);

function load(handler) {
  const view = makeStubElement(() => {});
  view.insertAdjacentHTML = () => {};
  const sandbox = buildSandbox({ byId: { automataPanel: view, view } });
  const calls = [];
  sandbox.fetch = url => {
    const u = String(url);
    const ok = body => Promise.resolve({ ok: true, status: 200, statusText: '', json: () => Promise.resolve(body), text: () => Promise.resolve(JSON.stringify(body)) });
    if (u.includes('/timeline')) { calls.push(u); return Promise.resolve(handler(u)).then(ok); }
    if (u.includes('/history')) return ok({ items: [] });
    if (u.includes('/rollup')) return ok({});
    if (u.includes('/api/projects')) return ok([{ name: 'acme' }]);
    return ok([]);
  };
  vm.createContext(sandbox);
  loadScript(APP, sandbox);
  sandbox._i18n.bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));
  vm.runInContext("state.activeView = 'autonomous'; _automataState.tab = 'projects'; _projectsState.selected = 'acme'; _projectsState.list = [{ name: 'acme' }]", sandbox);
  return { sb: sandbox, calls };
}

const planRow = (id, o = {}) => Object.assign({ kind: 'release_plan', id, title: 'Plan ' + id, state: 'planned', first: ago(20), last: ago(2), running: false, has_children: true, children_count: 3, status: 'running', release: '' }, o);
const arcRow = (id) => ({ kind: 'arc', id, title: 'Arc ' + id, state: 'active', first: ago(30), last: ago(2), running: false, has_children: true, children_count: 1 });
const heldRow = (id, theme, o = {}) => Object.assign({ kind: 'automation', id, title: 'Held ' + id, theme, state: 'completed', first: ago(10), last: ago(4), running: false, has_children: true, children_count: 1 }, o);
const taskRow = (id, theme, o = {}) => Object.assign({ kind: 'task', id, title: 'Item ' + id, theme, state: 'completed', first: ago(9), last: ago(5), running: false, has_children: false, children_count: 0 }, o);

const planHandler = u => {
  if (u.includes('level=automata&parent=p1')) {
    return { rows: [heldRow('h1', 't1'), taskRow('i2', 't2')], themes: [{ id: 't1', name: 'Design work', items: 1 }, { id: 't2', name: 'Build work', items: 1 }], next_cursor: '' };
  }
  if (u.includes('level=arcs')) return { rows: [planRow('p1'), arcRow('a1')] };
  return { rows: [] };
};

test('a release plan row opens by level and its top level is not refetched', async () => {
  const { sb, calls } = load(planHandler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  const top = calls.filter(u => u.includes('level=arcs') || !u.includes('parent='));
  assert.equal(top.length, 1, 'the arcs level is read once, on load');
  assert.ok(calls.some(u => u.includes('level=automata&parent=p1')), 'opening the plan reads its items by parent');
  assert.equal(calls.filter(u => u.includes('level=arcs')).length, 1);
});

test('opening a plan draws its themes as group headers and its items under them', async () => {
  const { sb } = load(planHandler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  const html = sb._projectGanttInnerHTML(sb._projectsGanttGet());
  assert.ok(html.includes('Design work') && html.includes('Build work'), 'theme headers from the reply');
  assert.ok(html.includes('Held h1') && html.includes('Item i2'), 'items under the plan');
});

test('the All view (no plan scope) lists release plans with the arcs', async () => {
  const { sb } = load(planHandler);
  await sb._projectsLoadGantt();
  await flushAsync();
  const html = sb._projectGanttInnerHTML(sb._projectsGanttGet());
  assert.ok(html.includes('data-kind="release_plan"'), 'a release plan row is drawn in All');
  assert.ok(html.includes('data-kind="arc"'), 'arcs are still drawn in All');
});

test('the timeline draws every loaded row with no 40-row cut-off', async () => {
  const rows = [];
  for (let i = 0; i < 55; i++) rows.push(arcRow('r' + i));
  const { sb } = load(() => ({ rows }));
  await sb._projectsLoadGantt();
  await flushAsync();
  const html = sb._projectGanttInnerHTML(sb._projectsGanttGet());
  assert.equal((html.match(/data-kind="arc"/g) || []).length, 55);
  assert.doesNotMatch(html, /Showing 40 of 55/);
});

test('an unplaced item gets its own header after the last theme, not the theme above it', async () => {
  const handler = u => {
    if (u.includes('level=automata&parent=p1')) {
      return { rows: [heldRow('h1', 't1'), taskRow('i2', '')], themes: [{ id: 't1', name: 'Design work', items: 1 }], next_cursor: '' };
    }
    return planHandler(u);
  };
  const { sb } = load(handler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  const html = sb._projectGanttInnerHTML(sb._projectsGanttGet());
  const design = html.indexOf('Design work');
  const held = html.indexOf('Held h1');
  const unplaced = html.indexOf('Not in a theme');
  const item = html.indexOf('Item i2');
  assert.ok(design >= 0 && held > design && unplaced > held && item > unplaced, 'unplaced item follows its own header');
});

test('a plan with no themes shows no unplaced header', async () => {
  const handler = u => {
    if (u.includes('level=automata&parent=p1')) {
      return { rows: [taskRow('i2', '')], themes: [], next_cursor: '' };
    }
    return planHandler(u);
  };
  const { sb } = load(handler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  const html = sb._projectGanttInnerHTML(sb._projectsGanttGet());
  assert.ok(html.includes('Item i2'));
  assert.doesNotMatch(html, /Not in a theme/);
});

test('an Automation item opens by its own id', async () => {
  const { sb, calls } = load(planHandler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  await sb.projectsGanttToggle('held:h1');
  await flushAsync();
  assert.ok(calls.some(u => u.includes('level=automata&parent=h1')), 'opening an Automation item reads its Automata');
});

// Source: docs/datawatch-definitions.md, Project timeline: release_plan says which release plan the Automation was opened in.
test('TestReleaseRows: an Automation item sends the release plan it was opened in, also for its next page', async () => {
  const handler = u => {
    if (u.includes('parent=h1')) return { rows: [taskRow('m1', '')], next_cursor: u.includes('cursor=') ? '' : 'c2' };
    return planHandler(u);
  };
  const { sb, calls } = load(handler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  await sb.projectsGanttToggle('held:h1');
  await flushAsync();
  await sb.projectsGanttMore('held:h1');
  await flushAsync();
  const held = calls.filter(u => u.includes('parent=h1'));
  assert.equal(held.length, 2);
  for (const u of held) assert.match(u, /[?&]release_plan=p1(&|$)/);
});

// Source: docs/datawatch-definitions.md, Project timeline: only an Automation opened in a release plan names it.
test('TestReleaseRows: a plan row and a release plan send no release_plan', async () => {
  const { sb, calls } = load(planHandler);
  await sb._projectsLoadGantt();
  await flushAsync();
  await sb.projectsGanttToggle('plan:p1');
  await flushAsync();
  await sb.projectsGanttToggle('arc:a1');
  await flushAsync();
  assert.ok(calls.some(u => u.includes('parent=a1')), 'the plan row was opened');
  assert.deepEqual(calls.filter(u => u.includes('release_plan=')), []);
});
