// TS-897, source docs/datawatch-definitions.md "Server selector" and docs/howto/multi-servers.md "Phone-width header": the header selector layout, the state dot and the hold gestures.
import { runStory, connectToPWA, screenshot, env } from './lib.mjs';

const W = 400;
const WIDTHS = [320, 360, 390, W, W + 1, 430];
const PILLS = [{ name: '0', n: 0 }, { name: '12', n: 12 }, { name: '99', n: 99 }, { name: '100', n: 100 }, { name: '123', n: 123 }, { name: 'muted', muted: true }];
const pillText = (pill) => (pill.muted ? '\u{1F515} muted' : `\u{1F514} ${pill.n > 99 ? '99+' : pill.n}`);
const NOT_CONTROLS = new Set(['headerTitle', 'headerRefreshSpinner', 'wsStateChip']);
const AUTOMATA_OPEN = () => false;

function check(ok, message) {
  if (!ok) throw new Error(message);
}

async function api(page, method, p, body) {
  const r = await page.request.fetch(env.tls + p, {
    method,
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${env.token}` },
    data: body === undefined ? undefined : JSON.stringify(body),
    ignoreHTTPSErrors: true,
  });
  const text = await r.text();
  let parsed = text;
  try { parsed = text ? JSON.parse(text) : null; } catch { /* plain text */ }
  return { status: r.status(), body: parsed };
}

function mustOK(res, what) {
  if (res.status < 200 || res.status > 299) throw new Error(`${what}: HTTP ${res.status} ${JSON.stringify(res.body).slice(0, 200)}`);
  return res.body;
}

async function setPill(page, pill) {
  await page.evaluate((p) => {
    const dock = window._alertDock;
    dock.muted = !!p.muted;
    dock.alerts = p.n ? [{ ts: Date.now(), type: 'info', message: 'story alert', key: 'story', n: p.n }] : [];
    window.renderAlertPill();
  }, pill);
}

async function goTo(page, where, sessionId) {
  const view = where === 'session' ? 'session-detail' : (where === 'automata' ? 'autonomous' : 'sessions');
  await page.evaluate(([v, id]) => { if (v === 'session-detail') window.navigate(v, id); else window.navigate(v); }, [view, sessionId]);
  await page.waitForFunction((v) => state.activeView === v, view, { timeout: 10000 });
  await page.waitForFunction(() => getComputedStyle(document.getElementById('headerRefreshSpinner')).display === 'none', null, { timeout: 15000 });
}

async function setPaused(page, paused) {
  if (paused) mustOK(await api(page, 'POST', '/api/pause', { scope: 'global', reason: 'TS-897 header fit', actor: 'web' }), 'pause');
  else mustOK(await api(page, 'POST', '/api/pause/resume', { all: true, actor: 'web' }), 'resume');
  await page.evaluate(() => window.pauseRefresh());
  await page.waitForFunction((want) => (document.getElementById('headerPauseLabel').textContent !== '') === want, paused, { timeout: 10000 });
}

function measureHeader() {
  const h = document.querySelector('.header');
  const hr = h.getBoundingClientRect();
  const kids = [];
  for (const el of h.children) {
    const cs = getComputedStyle(el);
    const r = el.getBoundingClientRect();
    if (cs.display === 'none' || cs.visibility === 'hidden' || r.width === 0 || r.height === 0) continue;
    const g = document.createRange();
    g.selectNodeContents(el);
    const tops = new Set(Array.from(g.getClientRects()).map((q) => Math.round(q.top)));
    kids.push({ id: el.id || el.className || el.tagName, left: r.left, right: r.right, width: r.width, height: r.height, textW: g.getBoundingClientRect().width, lines: tops.size });
  }
  const pauseBtn = document.getElementById('headerPauseBtn');
  const pauseLabel = document.getElementById('headerPauseLabel');
  const pauseStyle = getComputedStyle(pauseBtn);
  const pillEl = document.getElementById('headerAlertPill');
  return {
    kids,
    pill: pillEl ? pillEl.textContent : null,
    pause: {
      labelDisplay: getComputedStyle(pauseLabel).display,
      labelText: pauseLabel.textContent,
      label: pauseBtn.getAttribute('aria-label'),
      title: pauseBtn.title,
      color: pauseStyle.color,
      opacity: pauseStyle.opacity,
    },
    height: hr.height,
    scrollWidth: h.scrollWidth,
    clientWidth: h.clientWidth,
    docScrollWidth: document.documentElement.scrollWidth,
    docClientWidth: document.documentElement.clientWidth,
    hasStatusDot: !!document.getElementById('statusDot'),
  };
}

function violations(m, width, pillCase, where, paused, bundles) {
  const pillName = pillCase.name;
  const bad = [];
  const controls = m.kids.filter((k) => !NOT_CONTROLS.has(k.id));
  for (const k of controls) {
    if (k.width < 43.5 || k.height < 43.5) bad.push(`${k.id} is ${k.width.toFixed(1)}x${k.height.toFixed(1)}`);
    if (k.left < -0.5 || k.right > width + 0.5) bad.push(`${k.id} is outside the screen (${k.left.toFixed(1)}..${k.right.toFixed(1)} of ${width})`);
  }
  if (m.scrollWidth > m.clientWidth) bad.push(`the header scrolls sideways (${m.scrollWidth} > ${m.clientWidth})`);
  if (m.docScrollWidth > m.docClientWidth) bad.push(`the page scrolls sideways (${m.docScrollWidth} > ${m.docClientWidth})`);
  const pill = m.kids.find((k) => k.id === 'headerAlertPill');
  if (!pill) bad.push('the alert pill is not shown');
  else if (pill.lines !== 1 || pill.textW > pill.width - 2) bad.push(`the pill text does not fit its box (pill ${pill.width.toFixed(1)}, text ${pill.textW.toFixed(1)}, lines ${pill.lines}) at ${pillName}`);
  const last = controls[controls.length - 1];
  if (!last || last.id !== 'serverPickerBtn') bad.push(`the last control is ${last && last.id}, not serverPickerBtn`);
  if (m.hasStatusDot) bad.push('#statusDot exists');
  const ids = controls.map((k) => k.id);
  const narrowAutomata = where === 'automata' && width <= W;
  if (!ids.includes('headerOverflowBtn')) bad.push('the More button is not in the row');
  if (ids.includes('headerIdentityBtn') || ids.includes('headerHelpLink')) bad.push('Identity or Help is still in the row');
  if (narrowAutomata) {
    const pb = controls.find((k) => k.id === 'headerPauseBtn');
    if (!pb || pb.width > 44.5 || pb.height > 44.5) bad.push(`the pause button is not the 44x44 icon (${pb && pb.width.toFixed(1)}x${pb && pb.height.toFixed(1)})`);
  }
  if (width <= 600 && m.pause.labelDisplay !== 'none') bad.push('the pause word is still shown at 600 px or narrower');
  if (width > 600 && paused && (m.pause.labelDisplay === 'none' || m.pause.labelText !== bundles.en.pause_badge_paused)) bad.push(`the Paused word is not shown (${m.pause.labelDisplay}, "${m.pause.labelText}")`);
  if (paused && m.pause.label !== bundles.en.pause_badge_title_paused) bad.push(`the paused button name is "${m.pause.label}"`);
  if (paused && m.pause.title !== bundles.en.pause_badge_title_paused) bad.push(`the paused button tooltip is "${m.pause.title}"`);
  if (m.pill !== pillText(pillCase)) bad.push(`the pill reads "${m.pill}", want "${pillText(pillCase)}"`);
  return bad;
}

await runStory(async (page) => {
  await page.addInitScript(() => {
    window.__online = true;
    Object.defineProperty(navigator, 'onLine', { get: () => window.__online, configurable: true });
    const Native = window.WebSocket;
    window.__sockets = [];
    window.WebSocket = class extends Native {
      constructor(...a) { super(...a); window.__sockets.push(this); }
    };
  });
  await page.setViewportSize({ width: 390, height: 800 });
  await connectToPWA(page);
  await page.addStyleTag({ content: '.toast-container { display: none !important; }' });
  await page.waitForFunction(() => window.__sockets.some((s) => s.readyState === 1) && state.connected === true, null, { timeout: 20000 });

  const bundles = await page.evaluate(async () => {
    const [en, de] = await Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json())));
    return { en, de };
  });
  const sockets = () => page.evaluate(() => window.__sockets.length);
  const dotState = () => page.evaluate(() => {
    const dot = document.getElementById('serverPickerDot');
    const chip = document.getElementById('wsStateChip');
    const btn = document.getElementById('serverPickerBtn');
    return {
      ws: dot.getAttribute('data-ws'),
      title: dot.getAttribute('title'),
      color: getComputedStyle(dot).backgroundColor,
      anim: getComputedStyle(dot).animationName,
      chip: chip ? chip.textContent : null,
      chipBeforeButton: chip ? chip.nextElementSibling === btn : null,
      chipInHeader: chip ? chip.parentElement === document.querySelector('.header') : null,
    };
  });
  const token = (name) => page.evaluate((n) => {
    const probe = document.createElement('i');
    probe.style.background = `var(${n})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return c;
  }, name);

  const success = await token('--success');
  const warning = await token('--warning');
  const error = await token('--error');
  check(new Set([success, warning, error]).size === 3, `the success, warning and error colours are not three different colours: ${success} ${warning} ${error}`);

  const connected = await dotState();
  check(connected.ws === 'connected' && connected.color === success && connected.chip === null, `connected: ${JSON.stringify(connected)}, want green and no chip`);
  check(connected.title === bundles.en.status_connected, `connected dot title is ${connected.title}`);
  await screenshot(page, '10-dot-connected');

  await page.evaluate(() => { window.__online = false; updateStatusDot(); });
  const offline = await dotState();
  check(offline.ws === 'offline' && offline.color === error, `offline: ${JSON.stringify(offline)}, want the error colour`);
  check(offline.chip === bundles.en.ws_state_label_offline && offline.chipBeforeButton && offline.chipInHeader, `offline chip: ${JSON.stringify(offline)}`);
  await screenshot(page, '11-dot-offline');

  await page.evaluate(() => { window.__online = true; state.connected = false; state.reconnectAttempt = 2; updateStatusDot(); });
  const retry = await dotState();
  check(retry.ws === 'reconnecting' && retry.color === warning && retry.anim === 'ws-dot-pulse', `reconnecting: ${JSON.stringify(retry)}, want the warning colour pulsing`);
  check(retry.chip === bundles.en.update_status_dot_retry.replace('%1$s', '2') && retry.chipBeforeButton, `retry chip: ${JSON.stringify(retry)}`);
  await screenshot(page, '12-dot-reconnecting');

  const before = await sockets();
  await page.evaluate(() => { state.connected = true; state.reconnectAttempt = 0; state.ws.close(); });
  await page.waitForFunction((n) => window.__sockets.length > n && state.connected === true && !document.getElementById('wsStateChip'), before, { timeout: 20000 });
  const back = await dotState();
  check(back.ws === 'connected' && back.color === success && back.chip === null, `after a real reconnect: ${JSON.stringify(back)}`);

  const others = await page.evaluate(() => {
    const dot = document.getElementById('serverPickerDot');
    const out = {};
    for (const cls of ['is-peer', 'is-all', 'is-down']) {
      dot.className = 'header-server-dot ' + cls;
      out[cls] = getComputedStyle(dot).backgroundColor;
    }
    dot.className = 'header-server-dot is-down';
    return out;
  });
  check(others['is-down'] === warning, `an unreachable peer is not the warning colour: ${others['is-down']}`);
  for (const cls of ['is-peer', 'is-all']) {
    check(![success, warning, error].includes(others[cls]), `${cls} looks like a state colour: ${others[cls]}`);
  }
  await screenshot(page, '13-dot-unreachable-peer');
  await page.evaluate(() => { document.getElementById('serverPickerDot').className = 'header-server-dot is-local'; });

  const selectorCenter = async () => {
    const box = await page.locator('#serverPickerBtn').boundingBox();
    return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  };
  const pickerOpen = () => page.evaluate(() => !!document.getElementById('serverPickerModal'));

  const s0 = await sockets();
  let c = await selectorCenter();
  await page.mouse.move(c.x, c.y);
  await page.mouse.down();
  await page.waitForTimeout(700);
  await page.mouse.up();
  await page.waitForFunction((n) => window.__sockets.length > n, s0, { timeout: 10000 });
  const toasted = await page.evaluate(() => window._alertDock.alerts.map((a) => String(a.message)));
  check(toasted.some((m) => m.includes('Refreshing server connection')), `no refresh toast after the hold: ${JSON.stringify(toasted)}`);
  check(!(await pickerOpen()), 'the hold opened the Servers window');
  await page.waitForFunction(() => state.connected === true, null, { timeout: 20000 });

  const s1 = await sockets();
  await page.waitForTimeout(1100);
  c = await selectorCenter();
  await page.mouse.click(c.x, c.y);
  await page.waitForSelector('#serverPickerModal', { state: 'visible', timeout: 5000 });
  check((await sockets()) === s1, 'a tap reconnected');
  await screenshot(page, '20-servers-window');
  const lineText = await page.textContent('#serverPickerConnState');
  check(lineText === bundles.en.status_connected, `the state line reads ${lineText}`);

  await Promise.all([
    page.waitForFunction((n) => window.__sockets.length > n, s1, { timeout: 10000 }),
    page.click('#serverPickerModal [data-picker-action="reconnect"]'),
  ]);
  check(!(await pickerOpen()), 'the Reconnect row left the window open');
  await page.waitForFunction(() => state.connected === true, null, { timeout: 20000 });

  await page.evaluate(() => { window._debugLog.push({ ts: '00:00:00', type: 'WS', msg: 'ts897 marker event' }); });
  c = await selectorCenter();
  await page.mouse.click(c.x, c.y);
  await page.waitForSelector('#serverPickerModal', { state: 'visible', timeout: 5000 });
  await page.click('#serverPickerModal [data-picker-action="diagnostic"]');
  await page.waitForSelector('#debugPanel', { state: 'visible', timeout: 5000 });
  check(!(await pickerOpen()), 'the Diagnostic console row left the window open');
  const panel = await page.textContent('#debugPanel');
  check(panel.includes('ts897 marker event') && panel.includes(bundles.en.show_debug_panel_clear) && panel.includes(bundles.en.show_debug_panel_copy_json), `the console shows ${panel.slice(0, 120)}`);
  await page.evaluate(() => document.getElementById('debugPanel').remove());

  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction((want) => !!(window._i18n && window._i18n.ready && window._i18n.bundle && window._i18n.bundle.server_picker_reconnect_row === want), bundles.de.server_picker_reconnect_row, { timeout: 20000 });
  await page.waitForFunction(() => state.connected === true, null, { timeout: 20000 });
  c = await selectorCenter();
  await page.mouse.click(c.x, c.y);
  await page.waitForSelector('#serverPickerModal', { state: 'visible', timeout: 5000 });
  const rowsDe = await page.evaluate(() => ['reconnect', 'diagnostic'].map((a) => document.querySelector(`#serverPickerModal [data-picker-action="${a}"] .server-picker-row-label`).textContent));
  check(rowsDe[0] === bundles.de.server_picker_reconnect_row && rowsDe[1] === bundles.de.server_picker_diagnostic_row, `German rows read ${JSON.stringify(rowsDe)}`);
  check(rowsDe[0] !== bundles.en.server_picker_reconnect_row, 'the German row is the English text');
  await screenshot(page, '21-servers-window-de');
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'en'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => window._i18n && window._i18n.ready && state.connected === true, null, { timeout: 20000 });

  const started = mustOK(await api(page, 'POST', '/api/sessions/start', {
    task: 'ts897-header-fixture', name: 'ts897-session', backend: 'shell',
    project_dir: process.env.TMPDIR || '/tmp', effort: 'quick',
  }), 'start session');
  const sid = started.full_id || started.id;
  const open = [];
  const looks = {};
  let cases = 0;
  let height = null;
  try {
    for (const paused of [false, true]) {
      await setPaused(page, paused);
      for (const w of WIDTHS) {
        await page.setViewportSize({ width: w, height: 800 });
        for (const where of ['sessions', 'session', 'automata']) {
          await goTo(page, where, sid);
          for (const pill of PILLS) {
            await setPill(page, pill);
            const m = await page.evaluate(measureHeader);
            const label = `${where} at ${w}px, ${paused ? 'paused' : 'not paused'}, pill ${pill.name}`;
            const bad = violations(m, w, pill, where, paused, bundles);
            if (height === null) height = m.height;
            if (m.height !== height) bad.push(`the header is ${m.height}px high, not ${height}px`);
            if (bad.length) {
              if (where === 'automata' && AUTOMATA_OPEN(w, pill.name)) {
                open.push(`${label}: ${bad.join('; ')}`);
                continue;
              }
              throw new Error(`${label}: ${bad.join('; ')}`);
            }
            cases++;
            if (pill.name === '12' && !paused) await screenshot(page, `30-${where}-${w}`);
            if (where === 'automata' && w === 360 && pill.name === '12') {
              looks[paused ? 'paused' : 'idle'] = m.pause;
              if (paused) await screenshot(page, '32-automata-360-paused-icon');
            }
            if (where === 'automata' && w === 360 && !paused && pill.name === '99') await screenshot(page, '33-pill-99');
            if (where === 'automata' && w === 360 && !paused && pill.name === '100') await screenshot(page, '34-pill-99plus');
            if (pill.name === '123' && paused && w === 320 && where === 'sessions') await screenshot(page, '31-pill-123-paused-320');
          }
        }
      }
    }
    check(looks.idle && looks.paused, 'the pause button was not read idle and paused at 360px');
    check(looks.idle.color !== looks.paused.color && looks.idle.opacity !== looks.paused.opacity, `the narrow pause icon looks the same idle (${looks.idle.color}, ${looks.idle.opacity}) and paused (${looks.paused.color}, ${looks.paused.opacity})`);
    check(looks.idle.label === bundles.en.pause_badge_title_idle, `the idle pause button name is ${looks.idle.label}`);

    await setPaused(page, false);
    await page.setViewportSize({ width: 360, height: 800 });
    await goTo(page, 'automata', sid);
    await setPill(page, PILLS[1]);
    const menuState = () => page.evaluate(() => {
      const menu = document.getElementById('headerOverflowMenu');
      const btn = document.getElementById('headerOverflowBtn');
      const r = menu.getBoundingClientRect();
      return {
        shown: !menu.hidden && getComputedStyle(menu).display !== 'none',
        expanded: btn.getAttribute('aria-expanded'),
        entries: Array.from(menu.querySelectorAll('.header-overflow-item')).map((e) => ({ id: e.id, text: e.textContent, h: e.getBoundingClientRect().height })),
        active: document.activeElement && document.activeElement.id,
        inside: r.left >= 0 && r.right <= window.innerWidth,
      };
    });
    const btnBox = await page.locator('#headerOverflowBtn').boundingBox();
    check(btnBox.width >= 43.5 && btnBox.height >= 43.5, `the More button is ${btnBox.width}x${btnBox.height}`);
    check(!(await menuState()).shown, 'the More menu is open before any tap');
    await page.click('#headerOverflowBtn');
    let ms = await menuState();
    check(ms.shown && ms.expanded === 'true' && ms.inside, `after a tap: ${JSON.stringify(ms)}`);
    check(ms.entries.filter((e) => e.h > 0).map((e) => e.text).join('|') === `${bundles.en.header_identity_button_title}|${bundles.en.navigate_open_documentation_for_view}`, `the menu entries are ${JSON.stringify(ms.entries)}`);
    check(ms.entries.filter((e) => e.h > 0).every((e) => e.h >= 43.5), `an entry is under 44px high: ${JSON.stringify(ms.entries)}`);
    check(ms.active === 'headerOverflowIdentity', `focus is on ${ms.active}, not the first entry`);
    await screenshot(page, '35-automata-360-more-menu');
    await page.keyboard.press('Escape');
    ms = await menuState();
    check(!ms.shown && ms.expanded === 'false' && ms.active === 'headerOverflowBtn', `after Escape: ${JSON.stringify(ms)}`);
    await page.click('#headerOverflowBtn');
    await page.mouse.click(180, 400);
    ms = await menuState();
    check(!ms.shown && ms.expanded === 'false', `after a tap outside: ${JSON.stringify(ms)}`);
    await page.focus('#headerOverflowBtn');
    await page.keyboard.press('Enter');
    check((await menuState()).shown, 'Enter on the More button did not open the menu');
    await page.keyboard.press('Escape');
    await page.focus('#headerOverflowBtn');
    await page.keyboard.press('Space');
    check((await menuState()).shown, 'Space on the More button did not open the menu');
    await page.keyboard.press('Escape');

    await goTo(page, 'sessions', sid);
    await page.click('#headerOverflowBtn');
    ms = await menuState();
    check(ms.shown && ms.entries.filter((e) => e.h > 0).map((e) => e.text).join('|') === `${bundles.en.header_identity_button_title}|${bundles.en.navigate_open_documentation_for_view}`, `on Sessions the menu entries are ${JSON.stringify(ms.entries)}`);
    await page.keyboard.press('Escape');
    check(!(await menuState()).shown, 'Escape did not close the More menu on Sessions');
    await goTo(page, 'automata', sid);

    await page.click('#headerOverflowBtn');
    const rowHelp = await page.evaluate(() => document.getElementById('headerHelpLink').href);
    const menuHelp = await page.evaluate(() => { const a = document.getElementById('headerOverflowHelp'); return { href: a.href, target: a.target, rel: a.rel }; });
    check(menuHelp.href === rowHelp && menuHelp.target === '_blank' && menuHelp.rel === 'noopener', `the Help entry is ${JSON.stringify(menuHelp)}, the row link ${rowHelp}`);
    for (const [tab, anchor] of [['projects', 'automata'], ['automation', 'automation']]) {
      await page.evaluate((t) => window.switchAutomataTab(t), tab);
      const pair = await page.evaluate(() => ({ row: document.getElementById('headerHelpLink').href, menu: document.getElementById('headerOverflowHelp').href }));
      check(pair.menu === pair.row && pair.menu.endsWith(`#${anchor}`), `on the ${tab} sub-tab the Help entry is ${pair.menu} and the row link ${pair.row}, want #${anchor}`);
    }
    await page.evaluate(() => { document.getElementById('headerOverflowHelp').addEventListener('click', (e) => e.preventDefault(), { once: true }); });
    await page.click('#headerOverflowHelp');
    check(!(await menuState()).shown, 'choosing Help left the menu open');

    await page.click('#headerOverflowBtn');
    await page.click('#headerOverflowIdentity');
    await page.waitForSelector('#identityWizardModal', { state: 'visible', timeout: 10000 });
    check(!(await menuState()).shown, 'choosing Identity left the menu open');
    await page.evaluate(() => document.getElementById('identityWizardModal').remove());

    await page.click('#headerOverflowBtn');
    await goTo(page, 'sessions', sid);
    check(!(await menuState()).shown, 'leaving Automata left the menu open');
    await goTo(page, 'automata', sid);
    await page.click('#headerOverflowBtn');
    await page.setViewportSize({ width: W + 1, height: 800 });
    check(await page.locator('#headerOverflowBtn').isVisible(), 'the More button is hidden at W+1');
    await page.keyboard.press('Escape');
    await page.setViewportSize({ width: 360, height: 800 });

    for (const [where, vw] of [['automata', 320], ['sessions', 320], ['automata', 1280], ['sessions', 1280]]) {
      await page.setViewportSize({ width: vw, height: 800 });
      await goTo(page, where, sid);
      for (const pill of [PILLS[2], PILLS[3]]) {
        await setPill(page, pill);
        const text = await page.textContent('#headerAlertPill');
        check(text === pillText(pill), `${where} at ${vw}px, pill ${pill.name}: the pill reads "${text}", want "${pillText(pill)}"`);
        const tip = await page.getAttribute('#headerAlertPill', 'title');
        check(tip.endsWith(`(${pill.n})`), `${where} at ${vw}px: the tooltip is "${tip}", want the exact ${pill.n}`);
      }
    }
  } finally {
    await setPaused(page, false).catch(() => {});
    await api(page, 'POST', '/api/sessions/delete', { id: sid }).catch(() => {});
  }
  for (const line of open) console.log(`TS-897 open (Automata, waits for the operator): ${line}`);
  console.log(`TS-897 ok: the selector is the last control and its dot shows connected, reconnecting and offline (chip before the button), a 700 ms hold reconnects without opening the Servers window, a tap opens it with the state line, Reconnect and Diagnostic console rows (also in German), and the header fits ${cases} cases at 320 to 430 px with ${open.length} Automata cases open, and on every page Identity and Help are in a More menu that opens by tap, Enter and Space and closes by Escape, an outside tap, a choice and a page change, the alert count stops at 99+ and at 600 px and narrower on every page the Paused word is the pause icon`);
});
