// Source: docs/howto/automation-chains.md, an update keeps what it is not sent,
// so an emptied budget on edit must go as null. A create sends no key.

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript, makeStubElement, flushAsync } = require('./testutil_browser_stub');

const POLICY = { ceiling_type: 'dollar', ceiling_value: 5, window: 'week', pacing: 'even', on_breach: 'block' };
const DRAFT = {
  id: 'dr000001', name: 'Draft chain', description: '', status: 'draft', version: 3, entry_member_id: 'm1',
  budget_policy: POLICY, members: [{ id: 'm1', prd_id: 'aaaaaaaa1111', status: 'pending' }],
};

function loadApp() {
  const view = makeStubElement();
  const sandbox = buildSandbox({
    byId: {
      view,
      automationFormName: { value: 'Chain' },
      automationFormDescription: { value: '' },
      automationFormReason: { value: '' },
      automationFormError: { innerHTML: '' },
      automationFormMembers: { innerHTML: '' },
      automationFormPicker: { innerHTML: '' },
      automationFormSaveBtn: { disabled: false },
      automationBudgetValue: { value: '' },
    },
  });
  const calls = [];
  sandbox.fetch = (url, opts) => {
    const method = (opts && opts.method) || 'GET';
    calls.push({ url, method, body: opts && opts.body ? JSON.parse(opts.body) : undefined });
    const body = url === '/api/autonomous/prds' ? { prds: [] } : (url === '/api/automations' && method === 'GET' ? [] : DRAFT);
    return Promise.resolve({
      ok: true, status: 200, statusText: '200',
      json: () => Promise.resolve(body), text: () => Promise.resolve(JSON.stringify(body)),
    });
  };
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  sandbox.__calls = calls;
  return sandbox;
}

const plain = value => JSON.parse(JSON.stringify(value));
const form = extra => Object.assign({ name: 'Chain', members: [{ id: 'm1', prd_id: 'aaaaaaaa1111' }] }, extra);

test('an edit with an emptied budget sends budget_policy null', () => {
  const sb = loadApp();
  const body = plain(sb.buildAutomationFormPayload(form({ base: DRAFT, expectedVersion: 3, budgetPolicy: null })));
  assert.ok('budget_policy' in body);
  assert.equal(body.budget_policy, null);
});

test('an edit of an Automation that had no budget sends no key', () => {
  const sb = loadApp();
  const base = Object.assign({}, DRAFT, { budget_policy: undefined });
  const body = plain(sb.buildAutomationFormPayload(form({ base, expectedVersion: 3, budgetPolicy: null })));
  assert.ok(!('budget_policy' in body));
});

test('a create with an empty budget sends no key', () => {
  const sb = loadApp();
  const body = plain(sb.buildAutomationFormPayload(form({ budgetPolicy: null })));
  assert.ok(!('budget_policy' in body));
});

test('saving an edit after emptying the ceiling puts budget_policy null', async () => {
  const sb = loadApp();
  sb.openAutomationForm(plain(DRAFT));
  await flushAsync();
  sb.automationFormDefaultsChanged();
  await sb.saveAutomationForm();
  await flushAsync();
  const put = sb.__calls.find(c => c.method === 'PUT');
  assert.ok(put, 'the edit was saved');
  assert.ok('budget_policy' in put.body);
  assert.equal(put.body.budget_policy, null);
});
