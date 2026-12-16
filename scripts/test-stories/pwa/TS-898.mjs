// TS-898 — PWA Settings: the "Dependency update enabled" switch
//
// The Automata settings tab carries a toggle for
// autonomous.automation.dependency_update.enabled. The default is off, so a
// fresh installation shows the switch off and schedules no run. This story
// drives the switch in the browser and checks the effect on the daemon:
//   - the switch row exists with its label and a help title,
//   - the switch shows the state the daemon reports (off when the key is false),
//   - switching it on makes GET /api/config read true,
//   - switching it off again makes GET /api/config read false.
// Runs against the sandbox daemon only (TEST_HTTP / TEST_TOKEN). The original
// value is restored at the end.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog, env } from './lib.mjs';
import https from 'node:https';

const sandboxAgent = new https.Agent({ rejectUnauthorized: false });
const API = env.tls;

// api issues one REST call to the sandbox TLS port and answers { ok, status, json(), text() } like fetch.
function api(path, { method = 'GET', headers: h = {}, body } = {}) {
  return new Promise((resolve, reject) => {
    if (body) h = { ...h, 'Content-Length': Buffer.byteLength(body) };
    const req = https.request(new URL(path, API), { method, headers: h, agent: sandboxAgent }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const text = Buffer.concat(chunks).toString('utf8');
        resolve({ ok: res.statusCode >= 200 && res.statusCode < 300, status: res.statusCode, json: async () => JSON.parse(text || '{}'), text: async () => text });
      });
    });
    req.on('error', reject);
    if (body) req.write(body);
    req.end();
  });
}

const KEY = 'autonomous.automation.dependency_update.enabled';
const LABEL = 'Dependency update enabled';
const headers = { 'Content-Type': 'application/json', Authorization: `Bearer ${env.token}` };

async function readEnabled() {
  const r = await api('/api/config', { headers });
  if (!r.ok) throw new Error(`GET /api/config -> ${r.status}`);
  const cfg = await r.json();
  const du = (cfg.autonomous && cfg.autonomous.automation && cfg.autonomous.automation.dependency_update) || {};
  return du.enabled === true;
}
async function writeEnabled(v) {
  const body = JSON.stringify({ autonomous: { automation: { dependency_update: { enabled: v } } } });
  const r = await api('/api/config', { method: 'PUT', headers, body });
  if (!r.ok) throw new Error(`PUT /api/config ${KEY}=${v} -> ${r.status}`);
}
async function waitFor(fn, what, timeout = 8000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    if (await fn()) return;
    await new Promise((r) => setTimeout(r, 250));
  }
  throw new Error(`timed out waiting for ${what}`);
}

// switchRow returns the row element of the Dependency update switch.
const rowFinder = (label) => {
  for (const l of document.querySelectorAll('.settings-label')) {
    if (l.textContent.trim() === label) return l.closest('.settings-row');
  }
  return null;
};

await runStory(async (page) => {
  const original = await readEnabled();
  try {
    await writeEnabled(false);

    await page.goto(env.http, { waitUntil: 'domcontentloaded' });
    await page.evaluate(() => localStorage.setItem('cs_settings_tab', 'automata'));
    await connectToPWA(page);
    await navigateTo(page, 'settings');
    await page.evaluate(() => window.switchSettingsTab && window.switchSettingsTab('automata'));

    await page.waitForFunction(rowFinder, LABEL, { timeout: 10000 }).catch(() => {});
    const info = await page.evaluate((label) => {
      const find = new Function('return ' + rowFinder.toString())();
      const row = find(label);
      if (!row) return null;
      const label_el = row.querySelector('.settings-label');
      const input = row.querySelector('input[type="checkbox"]');
      return { help: label_el.getAttribute('title') || '', checked: !!(input && input.checked) };
    }, LABEL);
    await saveLog('switch-row', JSON.stringify(info));
    await screenshot(page, '01-switch-off');
    if (!info) throw new Error(`no settings row labelled "${LABEL}"`);
    if (!info.help) throw new Error('switch row has no help title');
    if (info.checked) throw new Error('switch is on while the daemon reads false');

    // Switch on through the page; the change handler writes the key.
    await page.evaluate((label) => {
      const find = new Function('return ' + rowFinder.toString())();
      find(label).querySelector('input[type="checkbox"]').click();
    }, LABEL);
    await waitFor(() => readEnabled(), `${KEY} to read true after switching on`);
    await screenshot(page, '02-switch-on');

    // Switch off again; GET /api/config reads false.
    await page.evaluate((label) => {
      const find = new Function('return ' + rowFinder.toString())();
      find(label).querySelector('input[type="checkbox"]').click();
    }, LABEL);
    await waitFor(async () => !(await readEnabled()), `${KEY} to read false after switching off`);
    await screenshot(page, '03-switch-off-again');
    await saveLog('result', 'dependency update switch rendered off and round-tripped through GET/PUT /api/config');
  } finally {
    await writeEnabled(original).catch(() => {});
  }
});
