// TS-896, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, screenshot } from './lib.mjs';

function check(ok, message) {
  if (!ok) throw new Error(message);
}

const fill = (s, args) => s.replace(/%(\d+)\$[sd]/g, (_, n) => (args[parseInt(n, 10) - 1] !== undefined ? String(args[parseInt(n, 10) - 1]) : ''));

await runStory(async (page) => {
  await page.addInitScript(() => {
    const Native = window.WebSocket;
    window.__sockets = [];
    window.WebSocket = class extends Native {
      constructor(...a) { super(...a); window.__sockets.push(this); }
    };
  });
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });

  const bundles = await page.evaluate(async () => {
    const [en, de] = await Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json())));
    return { en, de };
  });
  const key = 'daemon_reply_session_not_found';
  check(typeof bundles.en[key] === 'string' && typeof bundles.de[key] === 'string', `bundles lack ${key}`);
  await page.waitForFunction((want) => !!(window._i18n && window._i18n.ready && window._i18n.bundle && window._i18n.bundle.daemon_reply_session_not_found === want), bundles.de[key], { timeout: 20000 });
  await page.waitForFunction(() => window.__sockets.some((s) => s.readyState === 1), null, { timeout: 20000 });

  const shown = () => page.evaluate(() => (window._alertDock.alerts || []).map((a) => String(a.message)));
  const clear = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const push = (data) => page.evaluate((d) => {
    const ws = window.__sockets.filter((s) => s.readyState === 1).pop();
    ws.dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ type: 'notification', data: d }) }));
  }, data);
  const pushed = async (data) => {
    await clear();
    await push(data);
    await page.waitForFunction(() => window._alertDock.alerts.length >= 1, null, { timeout: 5000 });
    return shown();
  };

  const args = ['testhost-ab12'];
  const german = fill(bundles.de[key], args);
  const english = fill(bundles.en[key], args);
  check(german !== english, `the German and English text are the same: ${JSON.stringify(german)}`);
  check(german === 'Sitzung testhost-ab12 nicht gefunden', `de.json ${key} fills to ${JSON.stringify(german)}`);

  const withId = await pushed({ code: 'session_not_found', args });
  check(withId.length === 1 && withId[0] === german, `session_not_found frame shows ${JSON.stringify(withId)}, want ${JSON.stringify(german)}`);
  await screenshot(page, '01-session-not-found-de');

  const noId = await pushed({ code: 'session_not_found', args: [] });
  const bare = fill(bundles.de[key], []);
  check(noId.length === 1 && noId[0] === bare, `session_not_found frame with no id shows ${JSON.stringify(noId)}, want ${JSON.stringify(bare)}`);

  console.log(`TS-896 ok: a session_not_found frame shows "${german}" in the alert dock (not "${english}"), and without an id it shows "${bare}"`);
});
