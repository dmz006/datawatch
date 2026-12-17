// TS-877, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
// Opens the PWA in German and fails on any header element whose title, aria-label or text is still English.
import { runStory, connectToPWA, screenshot, saveLog } from './lib.mjs';

const HEADER = [
  { id: 'serverPickerBtn', attrs: { 'aria-label': { key: 'header_server_button_label', fill: 'server' }, title: { server: true } }, oldEnglish: { 'aria-label': 'Server: This server', title: 'This server' } },
  { id: 'serverPickerName', text: { server: true }, oldEnglish: { text: 'This server' } },
  { id: 'headerScopeBtn', attrs: { 'aria-label': 'header_scope_button_label_all', title: 'header_scope_button_label_all' }, oldEnglish: { 'aria-label': 'Scope: All', title: 'Scope: All' } },
  { id: 'headerIdentityBtn', attrs: { title: 'header_identity_button_title', 'aria-label': 'header_identity_button_label' }, oldEnglish: { title: 'Operator Identity Wizard', 'aria-label': 'Identity wizard' } },
  { id: 'headerHelpLink', attrs: { title: 'navigate_open_documentation_for_view', 'aria-label': 'progress_help_label' }, oldEnglish: { title: 'Open documentation for this view', 'aria-label': 'Help' } },
  { id: 'headerSearchBtn', attrs: { title: 'navigate_toggle_search_filters', 'aria-label': 'header_search_button_label' }, oldEnglish: { title: 'Toggle search & filters', 'aria-label': 'Toggle search' } },
  { id: 'headerPauseBtn', attrs: { title: 'pause_badge_title_idle', 'aria-label': 'pause_badge_title_idle' }, oldEnglish: { title: 'Pause automation work', 'aria-label': 'Pause automation work' } },
  { id: 'headerAlertPill', countSuffix: true, attrs: { title: 'alert_pill_tip' }, oldEnglish: { title: 'Alert dock — click to expand' } },
  { id: 'headerRefreshSpinner', attrs: { title: 'projects_card_refreshing', 'aria-label': 'branch_refresh_state_label' }, oldEnglish: { title: 'Refreshing…', 'aria-label': 'Refreshing' } },
  { id: 'headerFullscreenBtn', attrs: { title: 'apply_pwa_expanded_expand_window', 'aria-label': 'apply_pwa_expanded_expand_window' }, oldEnglish: { title: 'Expand window', 'aria-label': 'Expand window' } },
  { id: 'headerInstallBtn', attrs: { title: 'header_install_button_label', 'aria-label': 'header_install_button_label' }, oldEnglish: { title: 'Install app', 'aria-label': 'Install app' } },
  { id: 'statusDot', attrs: { title: 'status_connected' }, oldEnglish: { title: 'Long-press to reconnect + check for app update' } },
  { id: 'newSessionFab', attrs: { title: 'fab_new_session', 'aria-label': 'sessions_fab_new' }, oldEnglish: { title: 'Start a new session', 'aria-label': 'New session' } },
];

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.waitForFunction(() => document.getElementById('statusDot') && document.getElementById('statusDot').title !== 'Long-press to reconnect + check for app update', null, { timeout: 20000 });

  const got = await page.evaluate(async (rows) => {
    const [en, de] = await Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json())));
    return {
      en, de,
      shown: rows.map((r) => {
        const el = document.getElementById(r.id);
        const out = { id: r.id, found: !!el };
        if (el) {
          out.attrs = {};
          for (const a of Object.keys(r.attrs || {})) out.attrs[a] = el.getAttribute(a);
          out.text = (el.textContent || '').trim();
        }
        return out;
      }),
    };
  }, HEADER);
  await saveLog('header-de', JSON.stringify(got.shown, null, 2));
  await screenshot(page, '01-header-de');

  const server = got.shown.find((x) => x.id === 'serverPickerName').text;
  const expected = (spec) => {
    if (spec.server) return server;
    const v = got.de[spec.key || spec];
    return spec.fill ? v.replace('%1$s', server) : v;
  };
  const bad = [];
  if (!server) bad.push('#serverPickerName shows no server name');
  HEADER.forEach((r, i) => {
    const s = got.shown[i];
    if (!s.found) { bad.push(`#${r.id}: element not found`); return; }
    for (const [a, spec] of Object.entries(r.attrs || {})) {
      const want = expected(spec);
      if (typeof want !== 'string' || want === '') { bad.push(`#${r.id} ${a}: no German value for ${JSON.stringify(spec)}`); continue; }
      const shown = r.countSuffix ? s.attrs[a].replace(/ \(\d+\)$/, '') : s.attrs[a];
      if (r.oldEnglish[a] === shown) bad.push(`#${r.id} ${a} is still the English "${s.attrs[a]}"`);
      else if (shown !== want) bad.push(`#${r.id} ${a} = "${s.attrs[a]}", want the German "${want}"`);
    }
    if (r.text) {
      if (r.oldEnglish.text === s.text) bad.push(`#${r.id} text is still the English "${s.text}"`);
      else if (s.text !== expected(r.text)) bad.push(`#${r.id} text = "${s.text}", want "${expected(r.text)}"`);
    }
  });
  if (bad.length) throw new Error(`header elements still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-877 ok: ${HEADER.length} header elements show German title, aria-label and server name`);
});
