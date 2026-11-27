'use strict';
// env -u TMUX -u TMUX_TMPDIR node --test internal/server/web/app-done-when-review.test.js
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const dw = require('./app-done-when.js');

const view = rollup => ({ mode: 'report', hash: 'h1', list: { frozen_at: '2026-11-27T09:00:00Z', items: [] }, rollup });

test('unfinished work reported finished reads "finished, not accepted"', () => {
  const html = dw.tableHtml(view({ status: 'open', finished_not_accepted: true }));
  assert.ok(html.includes('finished, not accepted'));
  assert.ok(!dw.tableHtml(view({ status: 'open' })).includes('finished, not accepted'));
  const all = dw.allHtml({ overview: { lists: [{ request_id: 'r', status: 'open', finished_not_accepted: true, open_items: 1 }] } });
  assert.ok(all.includes('finished, not accepted'));
});

test('a change that waits for the operator says why, escaped', () => {
  const html = dw.tableHtml(view({ status: 'met_on_changed_list', for_operator: 'removed <k>' }));
  assert.ok(html.includes('removed &lt;k&gt;'));
  assert.ok(!html.includes('removed <k>'));
});

test('only a changed list offers reviewing the changes, with words and the hash', () => {
  assert.ok(dw.tableHtml(view({ status: 'met_on_changed_list' })).includes('data-dw-action="changes"'));
  assert.ok(!dw.tableHtml(view({ status: 'open' })).includes('data-dw-action="changes"'));
  assert.ok(dw.request('changes', 'r', 'changes', {}, 'h').error);
  assert.deepEqual(dw.request('changes', 'r', 'changes', { words: 'read them' }, 'h'),
    { path: '/api/acceptance/confirm', body: { id: 'r', actor: 'web', words: 'read them', item: 'changes', answer: 'yes', hash: 'h' } });
});

test('the reviewer model setting is on the settings card in all five locales', () => {
  assert.ok(fs.readFileSync(path.join(__dirname, 'app.js'), 'utf8').includes("key: 'acceptance.reviewer_model'"));
  for (const lang of ['en', 'de', 'es', 'fr', 'ja']) {
    const bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
    for (const k of ['settings_acceptance_reviewer_model', 'done_when_finished_not_accepted', 'done_when_for_operator', 'done_when_review_changes']) {
      assert.ok(bundle[k], `${lang} lacks ${k}`);
    }
  }
});
