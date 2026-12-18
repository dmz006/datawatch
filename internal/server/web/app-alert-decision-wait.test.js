const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const EN = require('./locales/en.json');
const DE = require('./locales/de.json');

function load(bundle) {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox._i18n.bundle = bundle;
  return sandbox;
}

const STORED = {
  id: 'al7', level: 'warn', code: 'automation_waiting_for_you', prompt: true, read: false, created_at: new Date().toISOString(),
  args: ['Nightly', 'au1', 'm1', 'q-9', 'Pick a colour?'],
};

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('a stored decision wait alert gives its question id from args[3] and counts as a prompt', () => {
  const sb = load(EN);
  assert.equal(sb._alertDecisionWaitQuestionId(STORED), 'q-9');
  assert.equal(sb._alertCategory(STORED, 'unknown'), 'prompt');
  const swapped = Object.assign({}, STORED, { args: ['Nightly', 'au1', 'q-9', 'm1', 'Pick a colour?'] });
  assert.notEqual(sb._alertDecisionWaitQuestionId(swapped), 'q-9');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
test('the decision wait alert is shown from the locale keys in English and German with its values', () => {
  const en = load(EN).renderAlertCard(STORED, 'unknown', true, []);
  assert.match(en, /Automation waiting for you/);
  assert.match(en, /member m1 is waiting for your answer to question q-9: Pick a colour\?/);
  assert.match(en, /data-answer-question="q-9"/);
  const de = load(DE).renderAlertCard(STORED, 'unknown', true, []);
  assert.match(de, /Automation wartet auf dich/);
  assert.match(de, /Mitglied m1 wartet auf deine Antwort auf Frage q-9: Pick a colour\?/);
  assert.doesNotMatch(de, /%\d\$s/);
});
