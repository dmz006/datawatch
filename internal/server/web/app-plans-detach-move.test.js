const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript, makeStubElement, flushAsync } = require('./testutil_browser_stub');

const APP_JS = path.join(__dirname, 'app.js');
const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = lang => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));

function plan(id, extra = {}) {
  return { title: 'Plan ' + id, id, uid: 'u-' + id, goal: '', state: 'open', order: 1,
    progress: { done: 0, total: 3, percent: 0 }, points: 0, automation_ids: [], automaton_ids: [], finding_count: 0, ...extra };
}

function load(opts = {}) {
  const view = makeStubElement(() => {});
  view.insertAdjacentHTML = () => {};
  const list = { innerHTML: '' };
  const sb = buildSandbox({ byId: { automataPanel: view, view, plansBrowserList: list } });
  const world = {
    plans: opts.plans || [plan('src', { automation_ids: ['chain-1'] }), plan('dst')],
    backlog: opts.backlog || [],
    automata: { src: ['a1', 'a2', 'a3'], dst: [] },
    themes: opts.themes || { themes: [], unplaced: [] },
    fail: opts.fail || (() => null),
    reply: opts.reply || (() => undefined),
    pageSize: opts.pageSize || 500,
  };
  const calls = [];
  const answer = (status, b) => Promise.resolve({ ok: status < 300, status, statusText: '', json: () => Promise.resolve(b), text: () => Promise.resolve(JSON.stringify(b)) });
  sb.fetch = (url, o) => {
    const u = String(url);
    o = o || {};
    const call = { url: u, method: o.method || 'GET', body: o.body ? JSON.parse(o.body) : null };
    const planRoute = u.startsWith('/api/plans') || u.includes('/plans?') || u.startsWith('/api/plan-records/browse');
    if (!planRoute) {
      if (u.includes('/api/projects') && !u.includes('/rollup') && !u.includes('/history') && !u.includes('/overview-summary')) return answer(200, [{ name: 'acme', dir: '/work/acme' }]);
      if (u.includes('/history')) return answer(200, { items: [], gantt: [] });
      return answer(200, {});
    }
    calls.push(call);
    const refused = world.fail(call);
    if (refused) return answer(409, { error: refused });
    const scripted = world.reply(call);
    if (scripted !== undefined) return answer(200, scripted);
    let m;
    if (u.includes('/plans?')) {
      const off = Number((u.match(/[?&]offset=(\d+)/) || [])[1] || 0);
      const boff = Number((u.match(/backlog_offset=(\d+)/) || [])[1] || 0);
      return answer(200, { plans: world.plans.slice(off, off + world.pageSize), page: { total: world.plans.length },
        backlog: { plans: world.backlog.slice(boff, boff + world.pageSize), page: { total: world.backlog.length } } });
    }
    if (u.startsWith('/api/plans/unattributed')) return answer(200, { automata: [], page: { total: 0 } });
    if (u.startsWith('/api/plan-records/browse')) {
      return answer(200, { records: [
        { title: 'Search misses aliases', id: 'f1', kind: 'finding', state: 'open', plan_id: 'src', automaton_ids: [] },
        { title: 'Passkey registry row', id: 'r1', kind: 'registry_row', state: 'open', plan_id: 'src', automaton_ids: [] },
      ] });
    }
    if ((m = u.match(/^\/api\/plans\/([^/]+)\/automata\?limit=500(?:&offset=(\d+))?$/))) {
      const all = world.automata[m[1]] || [];
      const off = Number(m[2] || 0);
      return answer(200, { automata: all.slice(off, off + world.pageSize).map(id => ({ id, title: 'Automaton ' + id, run: 'held', points: 0 })), page: { total: all.length } });
    }
    if ((m = u.match(/^\/api\/plans\/([^/]+)\/automata\/order$/))) {
      world.automata[m[1]] = call.body.automata.slice();
      return answer(200, {});
    }
    if (/\/themes$/.test(u) && call.method === 'GET') return answer(200, world.themes);
    if ((m = u.match(/^\/api\/plans\/([^/]+)\/(attach|detach)$/)) && call.body.kind === 'automaton') {
      const ids = world.automata[m[1]].filter(x => x !== call.body.id);
      world.automata[m[1]] = m[2] === 'attach' ? ids.concat(call.body.id) : ids;
    }
    return answer(200, {});
  };
  vm.createContext(sb);
  loadScript(APP_JS, sb);
  sb._i18n.bundle = bundle('en');
  vm.runInContext("state.activeView = 'autonomous'; _automataState.tab = 'projects'", sb);
  return { sb, list, world, calls };
}

async function open(rig, id = 'src') {
  await rig.sb._projectsLoad();
  vm.runInContext("_projectsState.selected = 'acme'", rig.sb);
  await rig.sb._plansBrowserLoadSelected();
  await rig.sb.plansBrowserToggle(id);
  await flushAsync();
  rig.calls.length = 0;
}
const html = rig => rig.sb.plansBrowserListHTML(vm.runInContext('_plansBrowser', rig.sb));
const unescape = s => s.replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
function row(rig, attr, id) {
  const h = html(rig);
  const at = h.indexOf(`${attr}="${id}"`);
  assert.ok(at >= 0, `no row ${attr}=${id}`);
  return h.slice(at, h.indexOf('</div>', at));
}
function button(fragment, cls) {
  const m = fragment.match(new RegExp(`<button[^>]*class="btn-secondary ${cls}"[^>]*>`));
  return m ? m[0] : null;
}
async function click(rig, fragment, cls) {
  const b = button(fragment, cls);
  assert.ok(b, `no ${cls} button in ${fragment}`);
  assert.doesNotMatch(b, / disabled/, `${cls} is disabled`);
  const code = unescape(b.match(/onclick="([^"]*)"/)[1]);
  await vm.runInContext(`(function(){ ${code.replace(/^(.*?);return false;$/, 'return $1;')} })()`, rig.sb);
  await flushAsync();
}
function pick(rig, fragment, value) {
  const code = unescape(fragment.match(/<select[^>]*onchange="([^"]*)"/)[1]);
  vm.runInContext(`(function(){ ${code} }).call({ value: ${JSON.stringify(value)} })`, rig.sb);
}
async function move(rig, attr, id, to = 'dst') {
  await click(rig, row(rig, attr, id), 'plans-row-move');
  pick(rig, row(rig, attr, id), to);
  await click(rig, row(rig, attr, id), 'plans-row-move-go');
}
const posts = rig => rig.calls.filter(c => c.method === 'POST').map(c => [c.url, c.body]);
const notice = rig => vm.runInContext('_plansBrowser.notice', rig.sb);
const refuseAttachTo = (id, msg) => c => (c.method === 'POST' && c.url === `/api/plans/${id}/attach` ? msg : null);

const KINDS = [
  { kind: 'automaton', attr: 'data-automaton', id: 'a2' },
  { kind: 'automation', attr: 'data-automation', id: 'chain-1' },
  { kind: 'finding', attr: 'data-record', id: 'f1' },
];

for (const k of KINDS) {
  // Source: docs/howto/plan-records.md, "The Plans browser": Remove detaches the item from the plan, at once and without a confirmation.
  test(`Remove on a ${k.kind} row detaches it from the open plan and nothing else`, async () => {
    const rig = load();
    await open(rig);
    rig.sb.confirm = () => { throw new Error('asked for a confirmation'); };
    await click(rig, row(rig, k.attr, k.id), 'plans-row-remove');
    assert.deepEqual(posts(rig), [['/api/plans/src/detach', { kind: k.kind, id: k.id }]]);
    assert.equal(notice(rig), '');
  });

  // Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
  test(`Move on a ${k.kind} row sends detach, then attach to the chosen plan`, async () => {
    const rig = load();
    await open(rig);
    await move(rig, k.attr, k.id);
    assert.deepEqual(posts(rig), [
      ['/api/plans/src/detach', { kind: k.kind, id: k.id }],
      ['/api/plans/dst/attach', { kind: k.kind, id: k.id }],
    ]);
    assert.equal(notice(rig), '');
    assert.doesNotMatch(html(rig), /plans-row-move-go/, 'the chooser closes');
  });
}

// Source: docs/howto/plan-records.md, "The Plans browser": Registry rows have neither.
test('a registry row gets no Remove and no Move control', async () => {
  const rig = load();
  await open(rig);
  const r = row(rig, 'data-record', 'r1');
  assert.doesNotMatch(r, /plans-row-|<button/);
  assert.match(row(rig, 'data-record', 'f1'), /plans-row-remove/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived, except the one the item is in.
test('the chooser leaves out the current plan and archived plans', async () => {
  const rig = load({ plans: [plan('src'), plan('dst'), plan('old', { archived: true })], backlog: [plan('idea')] });
  await open(rig);
  vm.runInContext("_plansBrowser.archived = 'include'", rig.sb);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  const values = Array.from(row(rig, 'data-automaton', 'a1').matchAll(/<option value="([^"]*)"/g), m => m[1]);
  assert.deepEqual(values, ['', 'dst', 'idea']);
  assert.ok(rig.calls.every(c => !c.url.includes('archived=')), 'the read does not ask for archived plans');
});

// Source: docs/howto/plan-records.md, "The Plans browser": including plans not loaded on the page yet.
test('the chooser reads every page of plans and of the Backlog', async () => {
  const rig = load({ plans: [plan('src'), plan('p2'), plan('p3')], backlog: [plan('b1'), plan('b2')], pageSize: 1 });
  await open(rig);
  vm.runInContext("_plansBrowser.plans = _plansBrowser.plans.filter(p => p.id === 'src'); _plansBrowser.backlog = []", rig.sb);
  rig.world.automata.src = ['a1'];
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  const values = Array.from(row(rig, 'data-automaton', 'a1').matchAll(/<option value="([^"]*)"/g), m => m[1]);
  assert.deepEqual(values.sort(), ['', 'b1', 'b2', 'p2', 'p3']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived, except the one the item is in.
test('a project with no other plan says so and offers no Move button', async () => {
  const rig = load({ plans: [plan('src')] });
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  const r = row(rig, 'data-automaton', 'a1');
  assert.match(r, /This project has no other plan to move it to\./);
  assert.doesNotMatch(r, /plans-row-move-go|<select/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('Move cannot be pressed before a plan is chosen, and Cancel closes the chooser without a write', async () => {
  const rig = load();
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  assert.match(button(row(rig, 'data-automaton', 'a1'), 'plans-row-move-go'), / disabled/);
  await rig.sb.plansBrowserRowMoveGo();
  pick(rig, row(rig, 'data-automaton', 'a1'), 'dst');
  assert.match(row(rig, 'data-automaton', 'a1'), /<option value="dst" selected>/);
  assert.doesNotMatch(button(row(rig, 'data-automaton', 'a1'), 'plans-row-move-go'), / disabled/);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move-cancel');
  assert.doesNotMatch(html(rig), /plans-row-move-go/);
  assert.deepEqual(posts(rig), []);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move to another plan offers every plan of the project.
test('the chooser says it is loading, and shows the refusal when the plans cannot be read', async () => {
  let down = false;
  const rig = load({ fail: c => (down && c.url.includes('/plans?') ? 'plans are unreadable' : null) });
  await open(rig);
  down = true;
  const pending = rig.sb.plansBrowserRowMoveOpen('src', 'automaton', 'a1');
  assert.match(row(rig, 'data-automaton', 'a1'), /Loading/);
  await pending;
  assert.match(row(rig, 'data-automaton', 'a1'), /role="alert"[^>]*>Could not load plans: plans are unreadable/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move to another plan is on each Automaton, Automation and finding row.
test('the chooser opens on the clicked row only', async () => {
  const rig = load();
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  assert.match(row(rig, 'data-automaton', 'a1'), /plans-row-move-select/);
  assert.doesNotMatch(row(rig, 'data-automaton', 'a2'), /plans-row-move-select/);
  assert.doesNotMatch(row(rig, 'data-automation', 'chain-1'), /plans-row-move-select/);
  assert.equal((html(rig).match(/plans-row-move-select/g) || []).length, 1);
});

for (const k of KINDS) {
  // Source: docs/howto/plan-records.md, "The Plans browser": If the chosen plan refuses the item, the item is put back into the plan it came from.
  test(`a refused attach of a ${k.kind} puts it back and keeps the refusal on screen`, async () => {
    const rig = load({ fail: refuseAttachTo('dst', 'dst is closed for new work') });
    await open(rig);
    await move(rig, k.attr, k.id);
    assert.deepEqual(posts(rig), [
      ['/api/plans/src/detach', { kind: k.kind, id: k.id }],
      ['/api/plans/dst/attach', { kind: k.kind, id: k.id }],
      ['/api/plans/src/attach', { kind: k.kind, id: k.id }],
    ]);
    assert.match(html(rig), /role="alert"[^>]*>Not moved: dst is closed for new work It is back in its plan\.</);
  });
}

// Source: docs/howto/plan-records.md, "The Plans browser": put back into the plan it came from, an Automaton at its earlier place in the run order.
test('a refused attach puts an Automaton back at its earlier place with the order call', async () => {
  const rig = load({ fail: refuseAttachTo('dst', 'no') });
  await open(rig);
  await move(rig, 'data-automaton', 'a2');
  const put = rig.calls.filter(c => c.method === 'PUT');
  assert.deepEqual(put.map(c => [c.url, c.body]), [['/api/plans/src/automata/order', { automata: ['a1', 'a2', 'a3'] }]]);
  assert.deepEqual(rig.world.automata.src, ['a1', 'a2', 'a3']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": an Automaton at its earlier place in the run order.
test('an Automaton that was last needs no order call to go back', async () => {
  const rig = load({ fail: refuseAttachTo('dst', 'no') });
  await open(rig);
  await move(rig, 'data-automaton', 'a3');
  assert.ok(!rig.calls.some(c => c.method === 'PUT'));
  assert.deepEqual(rig.world.automata.src, ['a1', 'a2', 'a3']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": an Automaton at its earlier place in the run order.
test('the earlier place is read across every page of the plan\'s Automata', async () => {
  const rig = load({ fail: refuseAttachTo('dst', 'no') });
  await open(rig);
  rig.world.pageSize = 1;
  await move(rig, 'data-automaton', 'a2');
  assert.ok(rig.calls.some(c => c.url === '/api/plans/src/automata?limit=500&offset=2'), 'the third page is read');
  assert.deepEqual(rig.world.automata.src, ['a1', 'a2', 'a3']);
});

for (const k of KINDS.filter(x => x.kind !== 'finding')) {
  // Source: docs/howto/plan-records.md, "The Plans browser": put back ... an Automaton or Automation in its earlier theme.
  test(`a refused attach puts a ${k.kind} back into its earlier theme`, async () => {
    const themes = { themes: [
      { id: 'other-1', name: 'Other', items: [{ kind: k.kind === 'automaton' ? 'automation' : 'automaton', id: k.id }] },
      { id: 'login-2', name: 'Login', items: [{ kind: k.kind, id: k.id }] },
    ], unplaced: [] };
    const rig = load({ themes, fail: refuseAttachTo('dst', 'no'),
      plans: [plan('src', { plan_kind: 'release', release: '10.0', automation_ids: ['chain-1'] }), plan('dst')] });
    await open(rig);
    await move(rig, k.attr, k.id);
    assert.deepEqual(posts(rig).pop(), ['/api/plans/src/attach', { kind: k.kind, id: k.id, theme: 'login-2' }]);
  });
}

// Source: docs/howto/plan-records.md, "The Plans browser": put back into the plan it came from.
test('an unplaced item of a release plan goes back with no theme, and an ordinary plan is not asked for themes', async () => {
  const rel = load({ fail: refuseAttachTo('dst', 'no'),
    plans: [plan('src', { plan_kind: 'release', release: '10.0', automation_ids: ['chain-1'] }), plan('dst')] });
  await open(rel);
  await move(rel, 'data-automation', 'chain-1');
  assert.deepEqual(posts(rel).pop(), ['/api/plans/src/attach', { kind: 'automation', id: 'chain-1' }]);
  const ord = load();
  await open(ord);
  await move(ord, 'data-automation', 'chain-1');
  assert.ok(!ord.calls.some(c => c.url.endsWith('/themes')));
});

// Source: docs/howto/plan-records.md, "The Plans browser": If putting it back fails too, both messages are shown and say the item is now in no plan.
test('a failed put-back shows both refusals and says the item is in no plan', async () => {
  const rig = load({ fail: c => (c.method === 'POST' && c.url.endsWith('/attach') ? (c.url.includes('/dst/') ? 'dst refuses' : 'src refuses') : null) });
  await open(rig);
  await move(rig, 'data-automaton', 'a2');
  assert.match(html(rig), /role="alert"[^>]*>Not moved: dst refuses Putting it back failed too: src refuses It is now in no plan\.</);
  assert.equal(posts(rig).filter(p => p[0] === '/api/plans/src/attach').length, 1, 'with no theme to drop, the put-back is tried once');
  assert.ok(!rig.calls.some(c => c.method === 'PUT'), 'no order call for an item that is in no plan');
});

// Source: docs/howto/plan-records.md, "The Plans browser": put back into the plan it came from.
test('a theme that no longer exists does not leave the item outside its plan', async () => {
  const themes = { themes: [{ id: 'gone', name: 'Gone', items: [{ kind: 'automation', id: 'chain-1' }] }], unplaced: [] };
  const rig = load({ themes,
    plans: [plan('src', { plan_kind: 'release', release: '10.0', automation_ids: ['chain-1'] }), plan('dst')],
    fail: c => {
      if (c.method !== 'POST' || !c.url.endsWith('/attach')) return null;
      if (c.url.includes('/dst/')) return 'dst refuses';
      return c.body.theme ? 'theme gone not found' : null;
    } });
  await open(rig);
  await move(rig, 'data-automation', 'chain-1');
  assert.deepEqual(posts(rig).slice(2), [
    ['/api/plans/src/attach', { kind: 'automation', id: 'chain-1', theme: 'gone' }],
    ['/api/plans/src/attach', { kind: 'automation', id: 'chain-1' }],
  ]);
  assert.match(notice(rig), /It is back in its plan, but its earlier place could not be fully restored: theme gone not found$/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": If putting it back fails too, both messages are shown and say the item is now in no plan.
test('a put-back that fails with and without the theme says the item is in no plan', async () => {
  const themes = { themes: [{ id: 'login-2', name: 'Login', items: [{ kind: 'automation', id: 'chain-1' }] }], unplaced: [] };
  const rig = load({ themes,
    plans: [plan('src', { plan_kind: 'release', release: '10.0', automation_ids: ['chain-1'] }), plan('dst')],
    fail: c => (c.method === 'POST' && c.url.endsWith('/attach') ? (c.url.includes('/dst/') ? 'dst refuses' : c.body.theme ? 'first' : 'second') : null) });
  await open(rig);
  await move(rig, 'data-automation', 'chain-1');
  assert.equal(notice(rig), 'Not moved: dst refuses Putting it back failed too: second It is now in no plan.');
});

// Source: docs/howto/plan-records.md, "The Plans browser": put back into the plan it came from, an Automaton at its earlier place in the run order.
test('an order call that is refused says the Automaton is back but not at its place', async () => {
  const rig = load({ fail: c => {
    if (c.method === 'POST' && c.url === '/api/plans/dst/attach') return 'dst refuses';
    return c.method === 'PUT' ? 'order refused' : null;
  } });
  await open(rig);
  await move(rig, 'data-automaton', 'a1');
  assert.equal(notice(rig), 'Not moved: dst refuses It is back in its plan, but its earlier place could not be fully restored: order refused');
});

// Source: docs/howto/plan-records.md, "The Plans browser": If the detach is refused, nothing is attached.
test('a refused detach sends no attach and shows the refusal', async () => {
  const rig = load({ fail: c => (c.url === '/api/plans/src/detach' ? 'automaton is linked to polish' : null) });
  await open(rig);
  await move(rig, 'data-automaton', 'a2');
  assert.deepEqual(posts(rig), [['/api/plans/src/detach', { kind: 'automaton', id: 'a2' }]]);
  assert.match(html(rig), /The change was not saved: automaton is linked to polish/);
  assert.doesNotMatch(button(row(rig, 'data-automaton', 'a2'), 'plans-row-remove'), / disabled/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": A refused detach changes nothing.
test('a refused Remove shows the refusal, reloads nothing and leaves the controls usable', async () => {
  const rig = load({ fail: c => (c.url === '/api/plans/src/detach' ? 'not yours to detach' : null) });
  await open(rig);
  await click(rig, row(rig, 'data-record', 'f1'), 'plans-row-remove');
  assert.deepEqual(rig.calls.map(c => c.url), ['/api/plans/src/detach']);
  assert.match(html(rig), /The change was not saved: not yours to detach/);
  assert.doesNotMatch(button(row(rig, 'data-record', 'f1'), 'plans-row-remove'), / disabled/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": put back into the plan it came from.
test('when the earlier place cannot be read, nothing is detached', async () => {
  let down = false;
  const rig = load({ fail: c => (down && c.url.startsWith('/api/plans/src/automata?') ? 'order unreadable' : null) });
  await open(rig);
  down = true;
  await move(rig, 'data-automaton', 'a2');
  assert.deepEqual(posts(rig), []);
  assert.equal(notice(rig), 'The change was not saved: order unreadable');
});

// Source: docs/howto/plan-records.md, "Ordering and linking plans": Remove on a row of an open plan.
test('after a Remove the plans, the open plan, its linked records and the unattributed list are read again', async () => {
  const rig = load();
  await open(rig);
  vm.runInContext("_plansUnattributed = { status: 'ready', total: 0, rows: [], error: '' }", rig.sb);
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-remove');
  const gets = rig.calls.filter(c => c.method === 'GET').map(c => c.url);
  assert.ok(gets.some(u => u.startsWith('/api/projects/acme/plans?limit=50')), 'plans');
  assert.ok(gets.includes('/api/plans/src/automata?limit=500'), 'the open plan');
  assert.ok(gets.some(u => u.startsWith('/api/plan-records/browse')), 'linked records');
  assert.ok(gets.includes('/api/plans/unattributed?project=acme'), 'unattributed list');
  assert.doesNotMatch(html(rig), /data-automaton="a2"/);
});

// Source: docs/howto/plan-records.md, "Ordering and linking plans": Move to another plan detaches, then attaches.
test('after a Move both open plans are read again, and the unattributed list', async () => {
  const rig = load();
  await open(rig);
  await rig.sb.plansBrowserToggle('dst');
  await flushAsync();
  vm.runInContext("_plansUnattributed = { status: 'ready', total: 0, rows: [], error: '' }", rig.sb);
  rig.calls.length = 0;
  await move(rig, 'data-automaton', 'a2');
  const gets = rig.calls.filter(c => c.method === 'GET').map(c => c.url);
  assert.ok(gets.includes('/api/plans/dst/automata?limit=500'), 'the destination plan');
  assert.ok(gets.includes('/api/plans/unattributed?project=acme'), 'unattributed list');
  assert.equal((html(rig).match(/data-automaton="a2"/g) || []).length, 1, 'shown once, under the destination');
  assert.ok(html(rig).indexOf('data-automaton="a2"') > html(rig).indexOf('data-plan="dst"'));
});

// Source: docs/howto/plan-records.md, "Ordering and linking plans": Move to another plan detaches, then attaches.
test('a closed destination plan that was read before is read again when it is opened', async () => {
  const rig = load();
  await open(rig);
  await rig.sb.plansBrowserToggle('dst');
  await flushAsync();
  await rig.sb.plansBrowserToggle('dst');
  await move(rig, 'data-automaton', 'a2');
  rig.calls.length = 0;
  await rig.sb.plansBrowserToggle('dst');
  await flushAsync();
  assert.ok(rig.calls.some(c => c.url === '/api/plans/dst/automata?limit=500'));
});

// Source: docs/howto/plan-records.md, "The Plans browser": Remove detaches the item from the plan.
test('after a Remove from a release plan its themes are read again', async () => {
  const themes = { themes: [{ id: 'login-2', name: 'Login', items: [{ kind: 'automaton', id: 'a2', title: 'Automaton a2' }] }], unplaced: [] };
  const rig = load({ themes, plans: [plan('src', { plan_kind: 'release', release: '10.0' }), plan('dst')] });
  await open(rig);
  vm.runInContext("_plansThemesLocal('src')", rig.sb);
  rig.world.themes = { themes: [{ id: 'login-2', name: 'Login', items: [] }], unplaced: [] };
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-remove');
  assert.ok(rig.calls.some(c => c.method === 'GET' && c.url === '/api/plans/src/themes'));
  assert.doesNotMatch(html(rig), /data-item="a2"/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('while a Move is on its way the row controls are disabled and a second write is not sent', async () => {
  const rig = load();
  await open(rig);
  const real = rig.sb.fetch;
  let release;
  rig.sb.fetch = (url, o) => (String(url) === '/api/plans/src/detach' && !release ? new Promise(r => { release = () => r(real(url, o)); }) : real(url, o));
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-move');
  pick(rig, row(rig, 'data-automaton', 'a2'), 'dst');
  const going = rig.sb.plansBrowserRowMoveGo();
  await flushAsync();
  assert.match(button(row(rig, 'data-automaton', 'a1'), 'plans-row-remove'), / disabled/);
  assert.match(button(row(rig, 'data-automaton', 'a1'), 'plans-row-move'), / disabled/);
  assert.match(row(rig, 'data-automaton', 'a2'), /<select[^>]* disabled/);
  await rig.sb.plansBrowserRowRemove('src', 'automaton', 'a1');
  await rig.sb.plansBrowserRowMoveOpen('src', 'automaton', 'a1');
  rig.sb.plansBrowserRowMoveCancel();
  await rig.sb.plansBrowserRowMoveGo();
  assert.match(row(rig, 'data-automaton', 'a2'), /plans-row-move-select/);
  release();
  await going;
  assert.deepEqual(posts(rig), [
    ['/api/plans/src/detach', { kind: 'automaton', id: 'a2' }],
    ['/api/plans/dst/attach', { kind: 'automaton', id: 'a2' }],
  ]);
  assert.doesNotMatch(button(row(rig, 'data-automaton', 'a1'), 'plans-row-remove'), / disabled/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": If putting it back fails too, both messages are shown and say the item is now in no plan.
test('a failed put-back that ends after the operator left the project is raised as an alert', async () => {
  const rig = load({ fail: c => (c.method === 'POST' && c.url.endsWith('/attach') ? (c.url.includes('/dst/') ? 'dst refuses' : 'src refuses') : null) });
  await open(rig);
  const alerts = [];
  rig.sb.showToast = (msg, type) => alerts.push([msg, type]);
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-move');
  rig.sb.plansBrowserRowMovePick('dst');
  const going = rig.sb.plansBrowserRowMoveGo();
  vm.runInContext("_plansBrowser = _plansBrowserFresh('other')", rig.sb);
  await going;
  assert.deepEqual(alerts, [['Not moved: dst refuses Putting it back failed too: src refuses It is now in no plan.', 'error']]);
  assert.equal(notice(rig), '');
});

// Source: docs/howto/plan-records.md, "The Plans browser": each Automaton, Automation and finding row has Remove and Move to another plan.
test('the controls are labelled in all five languages, with no missing key and no PRD', () => {
  const keys = ['remove', 'move', 'move_choose', 'move_go', 'move_none', 'move_back', 'move_back_partly', 'move_lost'].map(k => 'plans_browser_row_' + k);
  for (const lang of LANGS) {
    const rig = load();
    rig.sb._i18n.bundle = bundle(lang);
    rig.sb._i18n.fallback = {};
    for (const key of keys) {
      const s = rig.sb.t(key, ['one', 'two']);
      assert.notEqual(s, key, `${lang} lacks ${key}`);
      assert.doesNotMatch(s, /\bPRDs?\b|%\d\$s/, `${lang} ${key}`);
      if (lang !== 'en') assert.notEqual(s, bundle('en')[key], `${lang} ${key} is the English text`);
    }
  }
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move to another plan is on each Automaton, Automation and finding row.
test('an Automation that shares its id with an Automaton does not show the Automaton row chooser', async () => {
  const rig = load({ plans: [plan('src', { automation_ids: ['a1'] }), plan('dst')] });
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  assert.match(row(rig, 'data-automaton', 'a1'), /plans-row-move-select/);
  assert.match(row(rig, 'data-automation', 'a1'), /plans-row-remove/);
  assert.doesNotMatch(row(rig, 'data-automation', 'a1'), /plans-row-move-select/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": except the one the item is in.
test('a chooser opened under one plan does not open on the same item listed under another open plan', async () => {
  const rig = load({ plans: [plan('src', { automation_ids: ['chain-1'] }), plan('dst', { automation_ids: ['chain-1'] })] });
  await open(rig);
  await rig.sb.plansBrowserToggle('dst');
  await flushAsync();
  await rig.sb.plansBrowserRowMoveOpen('src', 'automation', 'chain-1');
  assert.equal((html(rig).match(/plans-row-move-select/g) || []).length, 1);
});

// Source: docs/howto/plan-records.md, "The Plans browser": A finding goes back attached to the plan itself.
test('a finding of a release plan is detached without reading themes or the run order first', async () => {
  const rig = load({ plans: [plan('src', { plan_kind: 'release', release: '10.0' }), plan('dst')] });
  await open(rig);
  await click(rig, row(rig, 'data-record', 'f1'), 'plans-row-move');
  pick(rig, row(rig, 'data-record', 'f1'), 'dst');
  rig.calls.length = 0;
  await click(rig, row(rig, 'data-record', 'f1'), 'plans-row-move-go');
  assert.equal(rig.calls[0].url, '/api/plans/src/detach');
});

// Source: docs/howto/plan-records.md, "The Plans browser": an Automaton at its earlier place in the run order.
test('a complete first page of Automata is not followed by another read', async () => {
  const rig = load();
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-move');
  pick(rig, row(rig, 'data-automaton', 'a2'), 'dst');
  rig.calls.length = 0;
  await click(rig, row(rig, 'data-automaton', 'a2'), 'plans-row-move-go');
  const before = rig.calls.slice(0, rig.calls.findIndex(c => c.url === '/api/plans/src/detach'));
  assert.deepEqual(before.map(c => c.url), ['/api/plans/src/automata?limit=500&offset=0']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('a run order that ends before its reported total is read to its end and the Move goes on', async () => {
  let reads = 0;
  let scripted = false;
  const rig = load({ reply: c => {
    if (!scripted || !c.url.startsWith('/api/plans/src/automata?limit=500&offset=')) return undefined;
    if (++reads > 5) { scripted = false; return { automata: [{ id: 'runaway' }], page: { total: 0 } }; }
    return { automata: [], page: { total: 9 } };
  } });
  await open(rig);
  scripted = true;
  await move(rig, 'data-automaton', 'a2');
  assert.equal(reads, 1);
  assert.deepEqual(posts(rig).map(p => p[0]), ['/api/plans/src/detach', '/api/plans/dst/attach']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('an empty answer for the run order does not stop a Move', async () => {
  let scripted = false;
  const rig = load({ reply: c => (scripted && c.url.startsWith('/api/plans/src/automata?limit=500&offset=') ? null : undefined) });
  await open(rig);
  scripted = true;
  await move(rig, 'data-automaton', 'a2');
  assert.equal(notice(rig), '');
  assert.deepEqual(posts(rig).map(p => p[0]), ['/api/plans/src/detach', '/api/plans/dst/attach']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('a source plan that left the loaded list while the chooser was open can still give up its item', async () => {
  const rig = load();
  await open(rig);
  await click(rig, row(rig, 'data-automation', 'chain-1'), 'plans-row-move');
  pick(rig, row(rig, 'data-automation', 'chain-1'), 'dst');
  vm.runInContext('_plansBrowser.plans = []', rig.sb);
  await rig.sb.plansBrowserRowMoveGo();
  assert.equal(notice(rig), '');
  assert.deepEqual(posts(rig).map(p => p[0]), ['/api/plans/src/detach', '/api/plans/dst/attach']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('a destination that is remembered as open but was never read is read after the Move', async () => {
  const rig = load();
  await open(rig);
  vm.runInContext("_plansSetOpen('acme', 'dst', true)", rig.sb);
  await move(rig, 'data-automaton', 'a2');
  assert.equal(notice(rig), '');
  assert.ok(rig.calls.some(c => c.url === '/api/plans/dst/automata?limit=500'));
  assert.equal(vm.runInContext('_plansBrowser.rowBusy', rig.sb), false);
});

// Source: docs/howto/plan-records.md, "The Plans browser": A refused detach changes nothing.
test('a refused Remove repaints the row with usable controls', async () => {
  const rig = load({ fail: c => (c.url === '/api/plans/src/detach' ? 'no' : null) });
  await open(rig);
  await click(rig, row(rig, 'data-record', 'f1'), 'plans-row-remove');
  assert.match(rig.list.innerHTML, /plans-row-remove/);
  assert.doesNotMatch(rig.list.innerHTML, / disabled onclick="plansBrowserRowRemove/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived.
test('the chooser is painted on the page once the plans have been read', async () => {
  const rig = load();
  await open(rig);
  await rig.sb.plansBrowserRowMoveOpen('src', 'automaton', 'a1');
  assert.match(rig.list.innerHTML, /plans-row-move-select/);
});

// Source: docs/howto/plan-records.md, "The Plans browser": including plans not loaded on the page yet.
test('the chooser keeps reading the Backlog after the last page of plans', async () => {
  const rig = load({ plans: [plan('src')], backlog: [plan('b1'), plan('b2'), plan('b3')], pageSize: 1 });
  await open(rig);
  rig.world.automata.src = ['a1'];
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  const values = Array.from(row(rig, 'data-automaton', 'a1').matchAll(/<option value="([^"]*)"/g), m => m[1]);
  assert.deepEqual(values, ['', 'b1', 'b2', 'b3']);
});

// Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived.
test('a list of plans that fits one page is read once', async () => {
  const rig = load();
  await open(rig);
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  assert.equal(rig.calls.filter(c => c.url.includes('/plans?')).length, 1);
});

// Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived.
test('a list of plans that ends before its reported total is read to its end', async () => {
  let reads = 0;
  let scripted = false;
  const rig = load({ reply: c => {
    if (!scripted || !c.url.includes('/plans?')) return undefined;
    if (++reads > 5) return { plans: [], page: { total: 0 }, backlog: { plans: [], page: { total: 0 } } };
    return { plans: [], page: { total: 9 }, backlog: { plans: [], page: { total: 9 } } };
  } });
  await open(rig);
  scripted = true;
  await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
  assert.equal(reads, 1);
  assert.match(row(rig, 'data-automaton', 'a1'), /no other plan/);
});

for (const [what, body] of [
  ['an empty answer', null],
  ['an answer with no Backlog', { plans: [], page: { total: 0 } }],
]) {
  // Source: docs/howto/plan-records.md, "The Plans browser": offers every plan of the project that is not archived.
  test(`${what} from the plans route offers no plan and shows no error`, async () => {
    let scripted = false;
    const rig = load({ reply: c => (scripted && c.url.includes('/plans?') ? body : undefined) });
    await open(rig);
    scripted = true;
    await click(rig, row(rig, 'data-automaton', 'a1'), 'plans-row-move');
    assert.match(row(rig, 'data-automaton', 'a1'), /This project has no other plan to move it to\./);
  });
}

// Source: docs/howto/plan-records.md, "The Plans browser": Move to another plan offers every plan of the project.
test('plans that arrive after the chooser was cancelled paint nothing', async () => {
  const rig = load();
  await open(rig);
  let paints = 0;
  const real = rig.sb._plansBrowserPaint;
  rig.sb._plansBrowserPaint = () => { paints++; real(); };
  const pending = rig.sb.plansBrowserRowMoveOpen('src', 'automaton', 'a1');
  rig.sb.plansBrowserRowMoveCancel();
  const before = paints;
  await pending;
  assert.equal(paints, before);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move to another plan offers every plan of the project.
test('plans that arrive after the operator left the project paint nothing', async () => {
  const rig = load();
  await open(rig);
  let paints = 0;
  rig.sb._plansBrowserPaint = () => { paints++; };
  const pending = rig.sb.plansBrowserRowMoveOpen('src', 'automaton', 'a1');
  vm.runInContext("globalThis.__old = _plansBrowser; _plansBrowser = _plansBrowserFresh('other')", rig.sb);
  const before = paints;
  await pending;
  assert.equal(vm.runInContext('__old.rowMove.status', rig.sb), 'ready');
  assert.equal(paints, before);
});

// Source: docs/howto/plan-records.md, "The Plans browser": Move detaches the item and then attaches it to the chosen plan.
test('choosing or confirming a plan when no chooser is open does nothing', async () => {
  const rig = load();
  await open(rig);
  assert.doesNotThrow(() => rig.sb.plansBrowserRowMovePick('dst'));
  await assert.doesNotReject(() => rig.sb.plansBrowserRowMoveGo());
  assert.deepEqual(rig.calls, []);
});
