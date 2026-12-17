// TS-874 — PWA: a daemon reply is a code and values, and the alert dock shows its translation
// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence.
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
  const clear = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const push = (data) => page.evaluate((d) => {
    const ws = window.__sockets.filter((s) => s.readyState === 1).pop();
    ws.dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ type: 'notification', data: d }) }));
  }, data);

  // The daemon's own answer to an unknown command carries a code and no sentence.
  const reply = await page.evaluate(async (token) => {
    const r = await fetch('/api/command', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ text: 'xyzzy' }),
    });
    return { status: r.status, body: await r.json() };
  }, env.token);
  check(reply.status === 200, `POST /api/command answered ${reply.status}`);
  check(reply.body.code === 'unknown_command', `code = ${JSON.stringify(reply.body)}`);
  check(!('result' in reply.body) && !('message' in reply.body), `answer still carries a sentence: ${JSON.stringify(reply.body)}`);

  await clear();
  await push({ code: reply.body.code, args: reply.body.args });
  const known = await toasts();
  check(known.length === 1 && known[0] === "Unknown command. Send 'help' for available commands.",
    `unknown_command frame shows ${JSON.stringify(known)}`);
  await screenshot(page, '01-unknown-command');

  await clear();
  await push({ code: 'command_output', args: ['[testhost-pr1] Copy mode entered'] });
  await push({ code: 'command_error', args: ['exit status 1'] });
  const tmux = await toasts();
  check(tmux.includes('[testhost-pr1] Copy mode entered'), `interim tmux reply shows ${JSON.stringify(tmux)}`);
  check(tmux.some((m) => m.includes('exit status 1')), `tmux error reply shows ${JSON.stringify(tmux)}`);
  await screenshot(page, '02-tmux-replies');

  await clear();
  await push({ message: 'old shape sentence' });
  await push({ code: '', args: [] });
  const none = await toasts();
  check(none.length === 0, `a frame with no code showed ${JSON.stringify(none)}`);

  console.log('TS-874 ok: unknown_command, command_output and command_error frames show their translation; a frame with no code shows nothing');
});
