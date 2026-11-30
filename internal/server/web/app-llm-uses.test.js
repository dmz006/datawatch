// LLM entry "Allowed uses" field — PWA side. Both edit forms carry it and send
// a list; an empty field sends [] so the kind's default applies again.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

const appSrc = fs.readFileSync(path.join(__dirname, 'app.js'), 'utf8');

test('inline LLM form: collectLLMForm sends the uses list', () => {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox.__elems = { fe_llm_uses: { value: ' plan, task ' } };
  vm.runInContext('document.getElementById = function(id){ return __elems[id] || null; };', sandbox);
  const run = () => JSON.parse(vm.runInContext("JSON.stringify(collectLLMForm({name:'a', uses:['check']}))", sandbox));
  assert.deepStrictEqual(run().uses, ['plan', 'task']);
  sandbox.__elems.fe_llm_uses.value = '';
  assert.deepStrictEqual(run().uses, [], 'an empty field must send [] to restore the default');
});

test('both forms render the field from the record and the modal sends it', () => {
  assert.ok(/id="fe_llm_uses"/.test(appSrc), 'inline field missing');
  assert.ok(/id="llmEditUses"/.test(appSrc), 'modal field missing');
  assert.ok(/uses: parseLLMUses\(/.test(appSrc), 'modal payload does not send uses');
});

test('allowed uses keys exist in all five locale bundles', () => {
  for (const lang of ['en', 'de', 'es', 'fr', 'ja']) {
    const bundle = JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
    for (const key of ['llm_field_uses', 'llm_uses_hint']) assert.ok(bundle[key], lang + ' missing ' + key);
  }
});
