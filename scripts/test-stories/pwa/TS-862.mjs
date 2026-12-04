// TS-862 — a paused task's schedule row says it is not typed again, not that it waits for the box.
//
// Seeds one pending schedule through REST and, because only a restart mid-delivery makes a paused
// row, adds its fields to the page's copy of the list (smoke section 96 makes a real one). Opens
// the Observer view's Scheduled Events list and reads the row. Sandbox daemon only (TEST_HTTP).
import { runStory, connectToPWA, navigateTo, screenshot, env, sandboxTlsAgent } from './lib.mjs';
import https from 'node:https';

const headers = { 'Content-Type': 'application/json', Authorization: `Bearer ${env.token}` };
const sandboxAgent = sandboxTlsAgent();

async function api(method, path, body) {
  const text = body ? JSON.stringify(body) : undefined;
  const h = text ? { ...headers, 'Content-Length': Buffer.byteLength(text) } : headers;
  const res = await new Promise((resolve, reject) => {
    const req = https.request(new URL(path, env.tls), { method, headers: h, agent: sandboxAgent }, (r) => {
      const chunks = [];
      r.on('data', (c) => chunks.push(c));
      r.on('end', () => resolve({ status: r.statusCode, text: Buffer.concat(chunks).toString('utf8') }));
    });
    req.on('error', reject);
    if (text) req.write(text);
    req.end();
  });
  if (res.status < 200 || res.status >= 300) throw new Error(`${method} ${path} -> ${res.status}`);
  return res.status === 204 ? null : JSON.parse(res.text);
}

await runStory(async (page) => {
  const { id } = await api('POST', '/api/schedules', {
    session_name: 'ts862-worker',
    command: 'ts862 paused probe',
    run_at: new Date(Date.now() + 24 * 3600 * 1000).toISOString(),
  });
  try {
    await page.route(/\/api\/schedules(\?[^/]*)?$/, async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      const res = await route.fetch();
      const items = (await res.json()).map((s) => (s.id !== id ? s : {
        ...s, not_typed_again: true, rearm_state: 'waiting_input_box', last_fire_result: 'held',
        last_error: 'datawatch cannot show that this task arrived',
      }));
      await route.fulfill({ response: res, json: items });
    });
    await connectToPWA(page);
    await navigateTo(page, 'observer');
    const row = page.locator('#schedulesList .obs-sched-row:has-text("ts862 paused probe")');
    await row.waitFor({ timeout: 15000 });
    const text = await row.innerText();
    await screenshot(page, 'ts862-paused-row');
    if (!text.includes('Paused: not shown to have arrived, not typed again') || text.includes('Waiting for the input box')) {
      throw new Error(`paused row: ${JSON.stringify(text)}`);
    }
  } finally {
    await api('DELETE', `/api/schedules?id=${encodeURIComponent(id)}`).catch(() => {});
  }
});
