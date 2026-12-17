'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { buildSandbox, loadScript } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

const NEW_KEYS = [
  ['prd_story_approve_story_approved', 'Story approved'],
  ['prd_story_approve_approve_failed', 'Approve failed: %1$s'],
  ['prd_task_approve_task_approved', 'Task approved'],
  ['prd_story_reject_reject_reason_required', 'Reject reason (required):'],
  ['prd_story_reject_story_rejected', 'Story rejected'],
  ['prd_story_reject_reject_failed', 'Reject failed: %1$s'],
  ['open_prd_edit_story_files_modal_repo_relative_paths', 'Repo-relative paths, one per line. '],
  ['open_prd_edit_story_files_modal_story_files_saved', 'Story files saved'],
  ['open_prd_edit_task_files_modal_task_files_saved', 'Task files saved'],
  ['open_prd_set_story_profile_modal_inherit_automaton_default', '(inherit automaton default)'],
  ['open_prd_set_story_profile_modal_story_id', 'Story %1$s'],
  ['open_prd_set_story_profile_modal_story_profile_saved', 'Story profile saved'],
  ['open_prd_edit_story_modal_needs_title_or_description', 'Story needs at least a title or description'],
  ['open_prd_edit_story_modal_story_updated', 'Story updated'],
  ['open_prd_add_story_modal_title_required', 'Title required'],
  ['open_prd_add_story_modal_story_added', 'Story added'],
  ['open_prd_add_story_modal_add_failed', 'Add failed: %1$s'],
  ['open_prd_add_task_modal_task_added', 'Task added'],
];

const REUSED_KEYS = [
  'common_save_failed_detail', 'btn_close', 'btn_cancel', 'btn_save', 'btn_add',
  'prd_edit_story_files_title', 'prd_edit_task_files_title', 'prd_edit_files_hint_story', 'prd_edit_files_hint_task',
  'prd_set_story_profile_title', 'prd_set_story_profile_hint', 'prd_edit_story_title_prefix', 'prd_story_title_label',
  'prd_story_desc_label', 'prd_add_story_title', 'prd_new_title_label', 'prd_add_story_title_ph',
  'prd_add_task_title', 'prd_add_task_title_ph', 'prd_spec_label', 'prd_add_task_spec_ph',
];

const OLD_FALLBACKS = [
  'Edit story files', 'Edit task files', 'Close', 'Cancel', 'Save', 'Add', 'Override execution profile',
  'Up to 50 paths. Empty lines + leading/trailing whitespace get stripped.', 'Up to 50 paths.',
  'Edit story', 'Description', 'Add story', 'Add task', 'Short story title', 'Short task title', 'Spec',
  'Concrete instructions for the worker session — include file paths and context',
  "Empty = inherit the Automaton's default execution profile. A name overrides for this story only.", 'Title',
];

const SAME_AS_ENGLISH = {
  de: { open_prd_set_story_profile_modal_story_id: 'the German word for a story is Story' },
};

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function placeholders(s) {
  return (String(s).match(/%\d+\$[sdv]/g) || []).sort().join(',');
}

function pseudo() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = placeholders(en[k]);
    out[k] = '⟦' + k + '⟧' + (ph ? ' ' + ph.split(',').join(' ') : '');
  }
  return out;
}

function boot(bundleObj) {
  const toasts = [];
  const mounts = [];
  const prompts = [];
  const calls = [];
  let reply = () => Promise.resolve({});
  const ids = {
    prdStoryFilesText: { value: 'a.go' }, prdTaskFilesText: { value: 'b.go' }, prdSetStoryProfile: { value: '' },
    prdEditStoryTitle: { value: 'new title' }, prdEditStoryDesc: { value: 'd' },
    prdAddStoryTitle: { value: '' }, prdAddStoryDesc: { value: '' }, prdAddTaskTitle: { value: '' }, prdAddTaskSpec: { value: '' },
  };
  const sandbox = buildSandbox({ byId: ids });
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox.window._i18n.bundle = bundleObj;
  sandbox.window._i18n.fallback = {};
  sandbox.window._i18n.ready = true;
  sandbox.showToast = (msg, type) => { toasts.push({ msg, type }); };
  sandbox._prdMountModal = (html, onSubmit) => { mounts.push({ html, onSubmit }); };
  sandbox._prdCloseModal = () => {};
  sandbox._refreshAutomataOrPRD = () => {};
  sandbox.apiFetch = (url) => { calls.push(url); return reply(url); };
  sandbox.prompt = (msg) => { prompts.push(msg); return 'because'; };
  sandbox.state = sandbox.state || {};
  return { sb: sandbox, ids, toasts, mounts, prompts, calls, reply: (f) => { reply = f; } };
}


// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the story and task dialogs use is in the five bundles with the old English and the same placeholders', () => {
  const en = bundle('en');
  for (const [key, old] of NEW_KEYS) {
    assert.equal(en[key], old, key + ' keeps the old English byte for byte');
    for (const lang of LANGS) {
      const b = bundle(lang);
      assert.ok(typeof b[key] === 'string' && b[key] !== '', lang + ' has ' + key);
      assert.equal(placeholders(b[key]), placeholders(old), lang + ' ' + key + ' placeholders');
      if (lang !== 'en' && b[key] === old) {
        assert.ok(SAME_AS_ENGLISH[lang] && SAME_AS_ENGLISH[lang][key], lang + ' ' + key + ' is English');
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) assert.ok(typeof bundle(lang)[key] === 'string', lang + ' has the reused key ' + key);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the toasts, prompt and dialog text of the story and task dialogs come from the bundle and show no English', async () => {
  const run = async (bundleObj) => {
    const h = boot(bundleObj);
    h.reply(() => Promise.resolve({}));
    h.sb._prdStoryApprove('p', 's');
    h.sb._prdTaskApprove('p', 't');
    h.sb._prdStoryReject('p', 's');
    await new Promise(r => setImmediate(r));
    h.reply(() => Promise.reject(new Error('boom')));
    h.sb._prdStoryApprove('p', 's');
    h.sb._prdTaskApprove('p', 't');
    h.sb._prdStoryReject('p', 's');
    h.sb.openPRDEditStoryFilesModal('p', 's', ['x']);
    h.mounts[0].onSubmit();
    h.sb.openPRDEditTaskFilesModal('p', 't', ['x']);
    h.mounts[1].onSubmit();
    h.sb.openPRDSetStoryProfileModal('p', 's', '');
    h.mounts[2].onSubmit();
    h.sb.openPRDEditStoryModal('p', 's', 'old', 'old');
    h.ids.prdEditStoryTitle.value = '';
    h.ids.prdEditStoryDesc.value = '';
    h.mounts[3].onSubmit();
    h.ids.prdEditStoryTitle.value = 'new title';
    h.sb.openPRDAddStoryModal('p');
    h.mounts[4].onSubmit();
    h.ids.prdAddStoryTitle.value = 'a story';
    h.mounts[4].onSubmit();
    h.sb.openPRDAddTaskModal('p', 's');
    h.mounts[5].onSubmit();
    h.ids.prdAddTaskTitle.value = 'a task';
    h.mounts[5].onSubmit();
    await new Promise(r => setImmediate(r));
    h.reply(() => Promise.resolve({}));
    h.mounts[0].onSubmit();
    h.mounts[1].onSubmit();
    h.mounts[2].onSubmit();
    h.mounts[3].onSubmit();
    h.mounts[4].onSubmit();
    h.mounts[5].onSubmit();
    await new Promise(r => setImmediate(r));
    return h;
  };

  const marked = await run(pseudo());
  const seen = marked.toasts.map(x => x.msg).concat(marked.prompts, marked.mounts.map(m => m.html)).join('\n');
  for (const [key] of NEW_KEYS) {
    assert.ok(seen.includes('⟦' + key + '⟧'), key + ' is drawn through t()');
  }
  assert.ok(seen.includes('⟦common_save_failed_detail⟧'), 'the shared failure text is used');
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (plain.length > 6) assert.ok(!seen.includes(plain), 'old English still drawn: ' + plain);
  }

  const blank = {};
  for (const k of Object.keys(bundle('en'))) blank[k] = '';
  const empty = await run(Object.assign({}, blank));
  const bare = empty.toasts.map(x => x.msg).concat(empty.prompts, empty.mounts.map(m => m.html)).join('\n');
  const loose = (old) => new RegExp('(?<![A-Za-z_])' + old.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![A-Za-z])');
  for (const old of OLD_FALLBACKS) assert.ok(!loose(old).test(bare), 'an English fallback is left: ' + old);
  for (const [, old] of NEW_KEYS) {
    const plain = old.replace(/%\d\$s/g, '').trim();
    if (plain.length > 6) assert.ok(!bare.includes(plain), 'old English still drawn: ' + plain);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the toast, the prompt and the labels of the story dialogs are German', async () => {
  const de = bundle('de');
  const h = boot(de);
  h.reply(() => Promise.reject(new Error('a1')));
  h.sb._prdStoryApprove('p', 's');
  h.sb._prdStoryReject('p', 's');
  h.sb.openPRDAddStoryModal('p');
  h.mounts[0].onSubmit();
  h.sb.openPRDSetStoryProfileModal('p', 'S-7', '');
  await new Promise(r => setImmediate(r));
  const msgs = h.toasts.map(x => x.msg);
  assert.ok(msgs.includes('Genehmigen fehlgeschlagen: Error: a1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Ablehnen fehlgeschlagen: Error: a1'), JSON.stringify(msgs));
  assert.ok(msgs.includes('Titel erforderlich'), JSON.stringify(msgs));
  assert.equal(h.prompts[0], de.prd_story_reject_reject_reason_required);
  assert.ok(h.mounts[1].html.includes(de.open_prd_set_story_profile_modal_inherit_automaton_default));
  assert.ok(h.mounts[1].html.includes('Story S-7'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle every failure toast of the story and task dialogs shows its full text with the error', async () => {
  const h = boot(bundle('de'));
  h.reply(() => Promise.reject(new Error('a1')));
  h.sb._prdTaskApprove('p', 't');
  h.sb.openPRDEditStoryFilesModal('p', 's', ['x']);
  h.mounts[0].onSubmit();
  h.sb.openPRDEditTaskFilesModal('p', 't', ['x']);
  h.mounts[1].onSubmit();
  h.sb.openPRDSetStoryProfileModal('p', 's', '');
  h.mounts[2].onSubmit();
  h.sb.openPRDEditStoryModal('p', 's', 'old', 'old');
  h.mounts[3].onSubmit();
  h.sb.openPRDAddStoryModal('p');
  h.ids.prdAddStoryTitle.value = 'a story';
  h.mounts[4].onSubmit();
  h.sb.openPRDAddTaskModal('p', 's');
  h.ids.prdAddTaskTitle.value = 'a task';
  h.mounts[5].onSubmit();
  await new Promise(r => setImmediate(r));
  const save = 'Speichern fehlgeschlagen: Error: a1';
  const expected = [
    'Genehmigen fehlgeschlagen: Error: a1', save, save, save, save,
    'Hinzufügen fehlgeschlagen: Error: a1', 'Hinzufügen fehlgeschlagen: Error: a1',
  ];
  assert.deepEqual(h.toasts.map(x => x.msg).sort(), expected.slice().sort());
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the German bundle the add task dialog refuses an empty title with the German text', () => {
  const h = boot(bundle('de'));
  h.sb.openPRDAddTaskModal('p', 's');
  h.mounts[0].onSubmit();
  assert.deepEqual(h.toasts.map(x => x.msg), ['Titel erforderlich']);
  assert.deepEqual(h.calls, []);
});
