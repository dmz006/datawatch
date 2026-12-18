const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const LOCALES = ['en', 'de', 'es', 'fr', 'ja'];
const BUNDLES = Object.fromEntries(LOCALES.map(l => [l, JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'))]));
const EN = BUNDLES.en;

const SEEN = {
  capacity_node_checking: 'Checking...',
  capacity_node_unreachable: 'Unreachable',
  capacity_node_no_model: 'No model loaded',
  capacity_node_model: 'Model',
  capacity_node_in_memory: '{size} in memory',
  capacity_node_never_expires: 'stays loaded',
  capacity_node_expires_now: 'expiring now',
  capacity_node_expires: 'expires in {time}',
  capacity_node_gpu_util: 'GPU {pct}%',
  capacity_node_gpu_mem: 'GPU memory {used} of {total}',
  capacity_node_no_gpu_data: 'No GPU data from the observer',
  capacity_node_usage_hint: "Live figures from the node's model server and the observer, refreshed about every 15 seconds.",
  usage_backoff_card_title: 'Usage back-off',
  usage_backoff_backend: 'Backend',
  usage_backoff_minutes: 'Minutes',
  usage_backoff_models: 'Models (optional, comma separated)',
  usage_backoff_models_placeholder: 'empty = whole backend',
  usage_backoff_reason: 'Reason',
  usage_backoff_set: 'Set back-off',
  usage_backoff_clear: 'Clear',
  usage_backoff_models_hint: 'Name models to hold or clear only those models of the backend; leave empty for the whole backend.',
  progress_group_overall: 'Overall',
  progress_group_by_project: 'By project',
  progress_group_by_automation: 'By Automation',
  progress_group_by_automaton: 'By Automaton',
  progress_why_counts: '%1$s Automata, %2$s tasks left.',
  progress_estimate_basis: 'Estimate based on %1$s finished records and %2$s completed tasks.',
  notify_events_source_automaton: 'this Automaton',
  notify_events_source_profile: 'guardrail profile',
  notify_events_source_global: 'global default',
  lifecycle_sub_form_group_prd: 'Automaton status',
  lifecycle_sub_form_group_task: 'Task status',
  lifecycle_sub_form_group_other: 'Other',
  lifecycle_sub_form_group_warnings: 'Warnings (opt-in)',
};
const KEYS = Object.keys(SEEN);

const SEEN_NOT_FALLBACK = ['Checking…', 'PRD status', 'Live figures from the node\'s model server and the observer, refreshed about every 15 seconds.'];

const SAME_AS_ENGLISH = {
  'de:capacity_node_gpu_util': 'GPU is a technical word',
  'es:capacity_node_gpu_util': 'GPU is a technical word',
  'fr:capacity_node_gpu_util': 'GPU is a technical word',
  'ja:capacity_node_gpu_util': 'GPU is a technical word',
  'de:usage_backoff_backend': 'Backend is the word the German app uses',
  'es:usage_backoff_backend': 'Backend is the word the Spanish app uses',
  'fr:usage_backoff_backend': 'Backend is the word the French app uses',
  'fr:usage_backoff_minutes': 'Minutes is also the French word',
};

const placeholders = (s) => (String(s).match(/%\d+\$[sd]|\{[a-z]+\}/g) || []).sort().join(',');

function pseudoBundle() {
  return Object.fromEntries(Object.entries(EN).map(([k, v]) => [k, '⟦' + k + '⟧' + (String(v).match(/%\d+\$[sd]|\{[a-z]+\}/g) || []).join('')]));
}

function makeApp(bundle) {
  const sb = buildSandbox();
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundle;
  sb.window._i18n.fallback = {};
  return sb;
}

const NOW = Date.parse('2026-10-22T15:00:00Z');
const GIB = 1073741824;
const NODE = (usage) => ({ pools: [{ name: 'node:gpu1', limit: 2, held: 1, external: 0, usage }] });

const SCENARIOS = [
  {
    name: 'node usage while the probe is pending',
    keys: ['capacity_node_checking', 'capacity_node_usage_hint'],
    run: (sb) => sb.window.capacityCardHtml(NODE({ state: 'pending' }), { now: NOW }),
  },
  {
    name: 'node usage with an unreachable server',
    keys: ['capacity_node_unreachable'],
    run: (sb) => sb.window.capacityCardHtml(NODE({ state: 'unreachable', models_supported: true, models: [] }), { now: NOW }),
  },
  {
    name: 'node usage that is reachable with no model and no GPU data',
    keys: ['capacity_node_no_model', 'capacity_node_no_gpu_data'],
    run: (sb) => sb.window.capacityCardHtml(NODE({ state: 'ok', models_supported: true, models: [] }), { now: NOW }),
  },
  {
    name: 'node usage with a model that expires and one that stays',
    keys: ['capacity_node_model', 'capacity_node_in_memory', 'capacity_node_expires', 'capacity_node_never_expires', 'capacity_node_gpu_util', 'capacity_node_gpu_mem'],
    run: (sb) => sb.window.capacityCardHtml(NODE({
      state: 'ok', models_supported: true,
      models: [
        { name: 'm1', size_bytes: 7 * GIB, expires_at: '2026-10-22T16:00:00Z' },
        { name: 'm2', size_bytes: 8 * GIB, no_expiry: true },
      ],
      gpu: [{ name: 'H100', util_pct: 40, mem_used_bytes: 7 * GIB, mem_total_bytes: 80 * GIB }],
    }), { now: NOW }),
  },
  {
    name: 'node usage with a model that has just expired',
    keys: ['capacity_node_expires_now'],
    run: (sb) => sb.window.capacityCardHtml(NODE({
      state: 'ok', models_supported: true,
      models: [{ name: 'm1', size_bytes: GIB, expires_at: '2026-10-22T14:00:00Z' }],
    }), { now: NOW }),
  },
  {
    name: 'usage back-off card',
    keys: ['usage_backoff_card_title', 'usage_backoff_backend', 'usage_backoff_minutes', 'usage_backoff_models', 'usage_backoff_models_placeholder',
      'usage_backoff_reason', 'usage_backoff_set', 'usage_backoff_clear', 'usage_backoff_models_hint'],
    run: (sb) => { sb.window._usageBackoff = { status: { holds: [] } }; return sb.window.usageBackoffCardHtml(); },
  },
  {
    name: 'progress card group buttons',
    keys: ['progress_group_overall', 'progress_group_by_project', 'progress_group_by_automation', 'progress_group_by_automaton'],
    run: (sb) => sb._pcGroupSelector('overall'),
  },
  {
    name: 'progress card purpose and estimate basis',
    keys: ['progress_why_counts', 'progress_estimate_basis'],
    run: (sb) => sb._pcPurpose({ totals: { prds: 7, tasks_left: 11 } }, false) + sb._pcEstimateBasis({ completion: { sample_records: 5, sample_tasks: 6 } }),
  },
  ...['automaton', 'profile', 'global'].map(src => ({
    name: 'Automaton detail header, notification source ' + src,
    keys: ['notify_events_source_' + src],
    run: (sb) => sb._renderDetailHeader({ title: 'T', notify_events_effective: { source: src, events: ['prd.blocked'] } }, '', ''),
  })),
  {
    name: 'lifecycle subscription picker groups',
    keys: ['lifecycle_sub_form_group_prd', 'lifecycle_sub_form_group_task', 'lifecycle_sub_form_group_other', 'lifecycle_sub_form_group_warnings'],
    run: (sb) => JSON.stringify(sb._lifecycleSubBuiltinPickerGroups().map(g => g[0])),
  },
];

const KEYS_BY_LENGTH = [...KEYS].sort((a, b) => b.length - a.length);
const withoutKeys = (out) => KEYS_BY_LENGTH.reduce((acc, k) => acc.split(k).join(''), String(out));
const hasWord = (out, word) => new RegExp('(?<![A-Za-z])' + word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![A-Za-z])').test(withoutKeys(out));

const OLD_ENGLISH = [...Object.values(SEEN).filter(v => !/[{%]/.test(v)), ...SEEN_NOT_FALLBACK];

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('bundle parity: every key of the wrapper places is in five bundles with the same placeholders and the English the person saw', () => {
  for (const k of KEYS) {
    for (const l of LOCALES) {
      assert.equal(typeof BUNDLES[l][k], 'string', `${l} lacks ${k}`);
      assert.equal(placeholders(BUNDLES[l][k]), placeholders(EN[k]), `${l}:${k} placeholders differ from English`);
      if (l === 'en') continue;
      if (BUNDLES[l][k] === EN[k]) assert.ok(SAME_AS_ENGLISH[l + ':' + k], `${l}:${k} is English: "${EN[k]}"`);
    }
    assert.equal(EN[k], SEEN[k], `en:${k} is not the text a person saw`);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('no English left: with a pseudo bundle each wrapper place draws its keys as markers and none of the old English', () => {
  for (const sc of SCENARIOS) {
    const out = String(sc.run(makeApp(pseudoBundle())));
    for (const k of sc.keys) assert.ok(out.includes('⟦' + k + '⟧'), `${sc.name}: ${k} is not drawn`);
    for (const old of OLD_ENGLISH) assert.ok(!hasWord(out, old), `${sc.name}: old English "${old}" is still drawn`);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('no English fallback: with an empty bundle each wrapper place draws the key, not an English sentence', () => {
  for (const sc of SCENARIOS) {
    const out = String(sc.run(makeApp({})));
    for (const k of sc.keys) assert.ok(out.includes(k), `${sc.name}: ${k} is not drawn`);
    for (const old of OLD_ENGLISH) assert.ok(!hasWord(out, old), `${sc.name}: English "${old}" is drawn from a fallback`);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('one real language: the German bundle fills the wrapper places with the arguments in the right order', () => {
  const de = BUNDLES.de;
  const sb = () => makeApp(de);
  const cap = String(SCENARIOS[3].run(sb()));
  assert.ok(cap.includes('Modell: m1 — 7.0 GiB im Speicher'), cap);
  assert.ok(cap.includes('läuft in 1h 0m ab') || cap.includes('läuft in 60m 0s ab') || /läuft in [^<·]+ ab/.test(cap), cap);
  assert.ok(cap.includes('GPU-Speicher 7.0 GiB von 80.0 GiB'), 'used then total: ' + cap);
  assert.ok(cap.includes('GPU 40%'), cap);
  assert.ok(String(SCENARIOS[2].run(sb())).includes('Keine GPU-Daten vom Observer'));
  const back = String(SCENARIOS[5].run(sb()));
  assert.ok(back.includes('Nutzungs-Pause') && back.includes('Pause setzen') && back.includes('leer = ganzes Backend'), back);
  assert.ok(String(SCENARIOS[6].run(sb())).includes('Nach Projekt'));
  const prog = String(SCENARIOS[7].run(sb()));
  assert.ok(prog.includes('7 Automaten, 11 Aufgaben offen.'), 'first count then second: ' + prog);
  assert.ok(prog.includes('Schätzung auf Basis von 5 abgeschlossenen Datensätzen und 6 erledigten Aufgaben.'), prog);
  assert.ok(String(SCENARIOS[9].run(sb())).includes('Guardrail-Profil'));
  assert.ok(String(SCENARIOS[10].run(sb())).includes('globaler Standard'));
  const groups = JSON.parse(SCENARIOS[11].run(sb()));
  assert.deepEqual(groups, [de.lifecycle_sub_form_group_prd, 'Aufgabenstatus', de.lifecycle_sub_form_group_other, 'Warnungen (opt-in)']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every language: the four non-English bundles draw their own words in the wrapper places', () => {
  for (const l of ['de', 'es', 'fr', 'ja']) {
    for (const sc of SCENARIOS) {
      const out = String(sc.run(makeApp(BUNDLES[l])));
      for (const k of sc.keys) {
        const v = BUNDLES[l][k].replace(/%\d+\$[sd]|\{[a-z]+\}/g, '');
        const lead = v.split(/\s+/).filter(Boolean)[0] || v;
        assert.ok(out.includes(lead.replace(/&/g, '&amp;')) || out.includes(lead), `${l}: ${sc.name}: "${lead}" of ${k} is not drawn`);
      }
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('lifecycle groups: the picker lists each group label with its own event kinds and no empty entry', () => {
  const sb = makeApp(pseudoBundle());
  const groups = sb._lifecycleSubBuiltinPickerGroups();
  assert.equal(groups.length, 4);
  const kinds = JSON.parse(JSON.stringify(groups.flatMap(g => g[1].map(k => k.kind))));
  assert.ok(kinds.every(k => typeof k === 'string' && k.length > 0), 'a group kind is empty: ' + JSON.stringify(kinds));
  assert.deepEqual(kinds, JSON.parse(vm.runInContext('JSON.stringify(_LIFECYCLE_SUB_KINDS)', sb)));
  assert.equal(groups[0][1][0].kind, 'prd.draft');
  assert.equal(groups[3][1][groups[3][1].length - 1].kind, 'priority_stall');
});
