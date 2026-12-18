// TS-875 — PWA: an alert is a code and values, and the alert dock and the Alerts tab show its translation
// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
import { runStory, connectToPWA, screenshot, env } from './lib.mjs';

function check(ok, message) {
  if (!ok) throw new Error(message);
}

await runStory(async (page) => {
  await page.addInitScript(() => {
    const Native = window.WebSocket;
    window.__sockets = [];
    window.WebSocket = class extends Native {
      constructor(...a) { super(...a); window.__sockets.push(this); }
    };
  });
  await connectToPWA(page);
  await page.waitForFunction(() => window.__sockets.some((s) => s.readyState === 1), null, { timeout: 20000 });

  const toasts = () => page.evaluate(() => (window._alertDock.alerts || []).map((a) => String(a.message)));
  const post = (path, body) => page.evaluate(async ([p, b, token]) => {
    const r = await fetch(p, { method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` }, body: JSON.stringify(b) });
    return { status: r.status, body: await r.json() };
  }, [path, body, env.token]);

  const made = await post('/api/alerts/create', { level: 'warn', title: 'Disk full', body: 'on /data' });
  check(made.status === 201, `POST /api/alerts/create answered ${made.status}`);
  check(made.body.code === 'external' && JSON.stringify(made.body.args) === '["Disk full","on /data"]', `answer = ${JSON.stringify(made.body)}`);
  check(!('title' in made.body) && !('body' in made.body), `answer still carries a sentence: ${JSON.stringify(made.body)}`);

  await page.waitForFunction(() => (window._alertDock.alerts || []).some((a) => String(a.message) === 'Disk full'), null, { timeout: 10000 })
    .catch(async () => { throw new Error(`the alert dock never showed Disk full: ${JSON.stringify(await toasts())}`); });
  const shown = await toasts();
  check(shown.includes('Disk full'), `the live alert frame shows ${JSON.stringify(shown)}`);
  await screenshot(page, '01-alert-dock');

  await page.evaluate(() => window._alertDock.alerts.length = 0);
  await page.evaluate(() => {
    const ws = window.__sockets.filter((s) => s.readyState === 1).pop();
    ws.dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ type: 'alert', data: { id: 'old1', level: 'info', title: 'old sentence', body: 'x', read: false } }) }));
  });
  const none = await toasts();
  check(none.length === 0, `an alert frame with no code showed ${JSON.stringify(none)}`);

  await page.evaluate(() => { window._alertsTabSel = 'system'; navigate('alerts'); });
  await page.waitForFunction(() => document.body.innerText.includes('Disk full'), null, { timeout: 10000 })
    .catch(async () => { throw new Error(`the Alerts tab never showed Disk full: ${(await page.evaluate(() => document.body.innerText)).slice(0, 300)}`); });
  const text = await page.evaluate(() => document.body.innerText);
  check(text.includes('on /data'), 'the Alerts tab row shows the body');
  check(!text.includes('daemon_alert_'), 'a raw alert key is on screen');
  await screenshot(page, '02-alerts-tab');

  console.log('TS-875 ok: an alert made through the daemon shows its translation in the alert dock and the Alerts tab; a frame with no code shows nothing');
});
