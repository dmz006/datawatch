// TS-895 — emptying the budget ceiling means "remove this budget", so the whole
// budget_policy must clear (not a zero stub) and stay cleared after a reload.
import https from 'node:https';
import { runStory, connectToPWA, screenshot, saveLog, env } from './lib.mjs';

// The sandbox serves a self-signed cert, so only this dedicated agent (not the
// whole process) skips TLS verification for the API calls to its origin.
const sandboxAgent = new https.Agent({ rejectUnauthorized: false });

function sandboxRequest(method, path, body) {
  return new Promise((resolve, reject) => {
    const data = body === undefined ? null : JSON.stringify(body);
    const headers = { Authorization: `Bearer ${env.token}` };
    if (data !== null) {
      headers['Content-Type'] = 'application/json';
      headers['Content-Length'] = Buffer.byteLength(data);
    }
    const req = https.request(new URL(path, env.tls), { method, headers, agent: sandboxAgent }, (res) => {
      let text = '';
      res.on('data', (c) => { text += c; });
      res.on('end', () => resolve({ status: res.statusCode, ok: res.statusCode < 300, text }));
    });
    req.on('error', reject);
    if (data !== null) req.write(data);
    req.end();
  });
}

function check(cond, msg) {
  if (!cond) throw new Error(msg);
}

async function api(method, path, body) {
  const res = await sandboxRequest(method, path, body);
  if (!res.ok) throw new Error(`${method} ${path} -> HTTP ${res.status}: ${res.text.slice(0, 200)}`);
  return res.text ? JSON.parse(res.text) : null;
}

// The dialog's save is a fire-and-forget control op; poll the API until the
// budget_policy is actually gone before asserting on it.
async function pollCleared(automationId, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const got = await api('GET', `/api/automations/${automationId}`);
    if (got.budget_policy == null) return got;
    if (Date.now() > deadline) throw new Error(`budget_policy still set after clearing: ${JSON.stringify(got.budget_policy)}`);
    await new Promise((r) => setTimeout(r, 250));
  }
}

const SFX = Date.now().toString(36);
const setBudgetBtn = '#automationControls button[data-op="set_budget"]';
const budgetSectionSel = '#automationFormBudget';
const budgetValueSel = '#automationBudgetValue';
const confirmBtnSel = '#genericModalConfirmBtn';

// Read the ceiling value even when the section is closed (no budget => closed),
// so the empty field is visible evidence instead of a "visible" wait that times out.
function budgetFieldValue() {
  // Runs in the page: keep it self-contained (no module-scope references).
  // getElementById takes the id WITHOUT a leading '#'.
  const el = document.getElementById('automationBudgetValue');
  return el ? el.value : '<missing>';
}

async function openAutomationDetail(page, id) {
  await page.evaluate((automationId) => window.openAutomationLink(automationId), id);
  await page.waitForSelector(setBudgetBtn, { state: 'visible', timeout: 20000 });
}

async function openBudgetDialog(page) {
  await page.click(setBudgetBtn);
  await page.waitForSelector(budgetSectionSel, { state: 'attached', timeout: 10000 });
}

await runStory(async (page) => {
  let automationId = null;
  try {
    // Seed a real budget first: the story's precondition is a dialog with a value to empty.
    const auto = await api('POST', '/api/automations', { name: `ts864-budget-${SFX}`, members: [] });
    automationId = auto.id;
    check(auto && auto.id, 'automation create returned no id');

    // set_budget is a strict CAS (loadForControl: a.Version != expected -> 409),
    // so read the record's current version before the first write, as the PWA does.
    const fresh = await api('GET', `/api/automations/${automationId}`);
    check(Number.isInteger(fresh.version) && fresh.version >= 1,
      `expected a current version on the new record, got ${JSON.stringify(fresh.version)}`);

    await api('POST', `/api/automations/${automationId}/set_budget`, {
      ceiling_type: 'dollar', ceiling_value: 5, window: 'day', pacing: 'even', on_breach: 'pause',
      expected_version: fresh.version, actor: 'operator', reason: 'ts864 fixture',
    });
    const seeded = await api('GET', `/api/automations/${automationId}`);
    check(seeded.budget_policy && seeded.budget_policy.ceiling_type === 'dollar' && seeded.budget_policy.ceiling_value === 5,
      `seed expected a dollar/5 budget, got ${JSON.stringify(seeded.budget_policy)}`);
    await saveLog('01-seeded', JSON.stringify(seeded.budget_policy, null, 2));

    // Drive the real dialog to empty the ceiling and save — the gesture under test.
    await page.goto(env.http, { waitUntil: 'domcontentloaded' });
    await connectToPWA(page);
    await openAutomationDetail(page, automationId);
    await screenshot(page, '02-detail');

    await openBudgetDialog(page);
    // The ceiling is pre-filled from the policy (dollar/5).
    check(String(await page.inputValue(budgetValueSel)) === '5',
      `budget dialog pre-filled with ${JSON.stringify(await page.inputValue(budgetValueSel))}, expected 5`);
    await screenshot(page, '03-dialog-filled');

    // Empty the ceiling — the operator's "remove this budget" gesture.
    await page.evaluate(() => {
      const el = document.getElementById('automationBudgetValue');
      if (!el) throw new Error('budget value input not found in the dialog');
      el.value = '';
      el.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await page.click(confirmBtnSel);
    // The dialog removes itself once the save is dispatched.
    await page.waitForFunction(() => document.getElementById('genericModal') === null, null, { timeout: 10000 });
    await screenshot(page, '04-after-save');

    // Assert the operator's clear removed the whole policy, not a zero stub.
    const cleared = await pollCleared(automationId);
    await saveLog('05-cleared', JSON.stringify(cleared, null, 2));

    // 4. Reload: the cleared state survives; the operator sees an empty budget.
    await connectToPWA(page);
    await openAutomationDetail(page, automationId);
    await openBudgetDialog(page);
    const afterReload = await page.evaluate(budgetFieldValue);
    check(String(afterReload) === '', `after reload the budget ceiling should be empty, got ${JSON.stringify(afterReload)}`);
    await screenshot(page, '06-reload-empty');
  } finally {
    if (automationId) {
      await sandboxRequest('DELETE', `/api/automations/${automationId}`).catch(() => {});
    }
  }
});
