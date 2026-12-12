// TS-866 — PWA: four settings controls store what they save
// Source: docs/testing.md, "Settings saves that stored nothing": each control stores its setting.
import https from 'node:https';
import { runStory, connectToPWA, navigateTo, screenshot, env, sandboxTlsAgent } from './lib.mjs';

// The sandbox HTTP port redirects to TLS and the redirect drops the token, so ask TLS.
function getConfig() {
  return new Promise((resolve, reject) => {
    const options = { agent: sandboxTlsAgent(), headers: { Authorization: `Bearer ${env.token}` } };
    https.get(new URL('/api/config', env.tls), options, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        if (res.statusCode !== 200) return reject(new Error(`GET /api/config -> ${res.statusCode}`));
        resolve(JSON.parse(Buffer.concat(chunks).toString('utf8')));
      });
    }).on('error', reject);
  });
}

function check(ok, message) {
  if (!ok) throw new Error(message);
}

async function save(page, what, act) {
  const [res] = await Promise.all([
    page.waitForResponse(
      (r) => new URL(r.url()).pathname === '/api/config' && r.request().method() === 'PUT',
      { timeout: 10000 },
    ),
    act(),
  ]);
  check(res.ok(), `${what}: PUT /api/config answered ${res.status()} ${await res.text()}`);
  return res.request().postDataJSON();
}

const settingsTab = (page, id) => page.click(`.settings-tab-btn[data-tab="${id}"]`);

await runStory(async (page) => {
  const before = await getConfig();
  const backend = before.session.llm_backend === 'claude-code' ? 'shell' : 'claude-code';
  const proxyOn = !before.proxy.enabled;
  const tailLines = before.session.tail_lines + 3;
  const hostsBefore = before.git?.hosts || [];
  const host = 'ts866-host';

  try {
    await connectToPWA(page);
    // Startup notices of a fresh daemon lie over the tabs and buttons and would take the clicks.
    await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
    await navigateTo(page, 'settings');

    await settingsTab(page, 'general');
    await save(page, 'Default LLM backend', () =>
      page.selectOption('#gcfg_dw select[onchange*="session.llm_backend"]', backend));
    check((await getConfig()).session.llm_backend === backend, `Default LLM backend ${backend} was not stored`);
    await screenshot(page, '01-default-backend');

    await settingsTab(page, 'comms');
    await save(page, 'Proxy setting', () =>
      page.locator('#proxySettings .settings-row', { hasText: 'Enabled' }).first().locator('.toggle-slider').click());
    check((await getConfig()).proxy.enabled === proxyOn, `proxy.enabled ${proxyOn} was not stored`);
    await screenshot(page, '02-proxy');

    await settingsTab(page, 'general');
    await page.click('#gitHostsCard button[onclick="addGitHost()"]');
    await page.fill(`#gitHostsCard input[data-gh-idx="${hostsBefore.length}"][data-gh-field="name"]`, host);
    await save(page, 'Git hosts', () => page.click('#gitHostsCard button[onclick="saveGitHosts()"]'));
    const hosts = (await getConfig()).git?.hosts || [];
    check(hosts.some((h) => h.name === host && h.kind === 'github'), `git host was not stored: ${JSON.stringify(hosts)}`);
    await screenshot(page, '03-git-hosts');

    await settingsTab(page, 'about');
    await page.click('button[onclick="loadConfigViewer()"]');
    await page.waitForFunction(() => document.getElementById('configViewerBody')?.textContent.startsWith('{'));
    await page.click('#configViewerEditBtn');
    const doc = JSON.parse(await page.inputValue('#configViewerTextarea'));
    doc.session.tail_lines = tailLines;
    await page.fill('#configViewerTextarea', JSON.stringify(doc, null, 2));
    const sent = await save(page, 'config editor', () => page.click('#configViewerSaveBtn'));
    check(JSON.stringify(sent) === JSON.stringify({ 'session.tail_lines': tailLines }),
      `the config editor sent ${JSON.stringify(sent).slice(0, 300)}, want only the edited value`);
    await screenshot(page, '04-config-editor');

    const after = await getConfig();
    check(after.session.llm_backend === backend, 'Default LLM backend did not stay stored');
    check(after.proxy.enabled === proxyOn, 'proxy.enabled did not stay stored');
    check((after.git?.hosts || []).some((h) => h.name === host), 'the git host did not stay stored');
    check(after.session.tail_lines === tailLines, `session.tail_lines is ${after.session.tail_lines}, want ${tailLines}`);
  } finally {
    // Later stories share this daemon.
    await page.evaluate(async ({ token, patch }) => {
      await fetch('/api/config', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify(patch),
      });
    }, {
      token: env.token,
      patch: {
        'session.llm_backend': before.session.llm_backend,
        'proxy.enabled': before.proxy.enabled,
        'session.tail_lines': before.session.tail_lines,
        'git.hosts': hostsBefore,
      },
    }).catch((e) => console.error('restore failed:', e.message));
  }
});
