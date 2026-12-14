'use strict';
// Source: docs/howto/automata-timeline.md, release plans filter.

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { buildSandbox, loadScript, flushAsync, vm } = require('./testutil_browser_stub.js');

const auto = (id, title, project) => ({ id, title, project, kind: 'automaton', tags: [], status: 'running', stages: [] });
const DATA = {
  today: '2026-11-09T12:00:00Z',
  projects: [
    { project: 'alpha', automata: [auto('a', 'Loose one', 'alpha'), auto('b', 'Held one', 'alpha')] },
    { project: 'beta', automata: [auto('c', 'Held two', 'beta')] },
  ],
  release_plans: [{ id: 'r1', title: 'Ten <x>', release: '10.0', state: 'open', automaton_ids: ['b', 'c'] }],
};

function sandbox() {
  const calls = [];
  const box = buildSandbox();
  vm.createContext(box);
  loadScript(path.join(__dirname, 'app.js'), box);
  box._i18n.bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', 'en.json'), 'utf8'));
  box.apiFetch = url => { calls.push(url); return Promise.resolve(DATA); };
  return { box, calls };
}
const html = (box, data) => {
  box.__data = data;
  return vm.runInContext('window.timelineCardHtml({ status: "ok", data: __data, filters: window._timelineCardState.filters })', box);
};
const checkbox = out => (out.match(/<input[^>]*data-tl-filter="release_plans"[^>]*>/) || [''])[0];

test('TestTimelineRelease: the box is unchecked at first and no parameter is sent', async () => {
  const { box, calls } = sandbox();
  const tag = checkbox(html(box, DATA));
  assert.ok(tag.includes('type="checkbox"'), 'a checkbox in the filter bar');
  assert.ok(!/\schecked/.test(tag), 'unchecked');
  assert.ok(html(box, DATA).includes('Release plans'), 'labelled');
  await vm.runInContext('window.loadTimelineCard(true)', box);
  await flushAsync();
  assert.ok(!calls.some(u => u.includes('release_plans')), calls.join(' '));
});

test('TestTimelineRelease: checking the box sends the parameter and stays checked', async () => {
  const { box, calls } = sandbox();
  vm.runInContext('window._timelineCardFilter("release_plans", "true")', box);
  await flushAsync();
  assert.ok(calls.some(u => u === '/api/autonomous/timeline?release_plans=true'), calls.join(' '));
  assert.ok(/\schecked/.test(checkbox(html(box, DATA))), 'kept');
  vm.runInContext('window._timelineCardFilter("release_plans", "")', box);
  await flushAsync();
  assert.equal(calls[calls.length - 1], '/api/autonomous/timeline');
});

test('TestTimelineRelease: headings group each project before its other Automata', () => {
  const { box } = sandbox();
  assert.ok(!html(box, DATA).includes('timeline-release-plan'), 'no heading with the box unchecked');
  vm.runInContext('window._timelineCardState.filters.release_plans = "true"', box);
  const out = html(box, DATA);
  const at = s => { const i = out.indexOf(s); assert.ok(i >= 0, s); return i; };
  const alpha = at('data-project="alpha"'), beta = at('data-project="beta"');
  const heads = [...out.matchAll(/class="timeline-release-plan" data-release-plan="r1"/g)].map(m => m.index);
  assert.equal(heads.length, 2);
  assert.ok(alpha < heads[0] && heads[0] < at('data-automaton-id="b"'));
  assert.ok(at('data-automaton-id="b"') < at('data-automaton-id="a"'), 'held before the other');
  assert.ok(at('data-automaton-id="a"') < beta && beta < heads[1] && heads[1] < at('data-automaton-id="c"'));
  assert.ok(out.includes('Ten &lt;x&gt; (10.0)'), 'title and release, escaped');
  assert.equal([...out.matchAll(/data-automaton-id=/g)].length, 3, 'each once');
});

test('TestTimelineRelease: without plans there is no heading, and a hidden Automaton brings none', () => {
  const { box } = sandbox();
  vm.runInContext('window._timelineCardState.filters.release_plans = "true"', box);
  assert.ok(!html(box, { today: DATA.today, projects: DATA.projects }).includes('timeline-release-plan'));
  vm.runInContext('window._timelineCardState.filters.automation = "Loose one"', box);
  assert.ok(!html(box, DATA).includes('timeline-release-plan'));
});
