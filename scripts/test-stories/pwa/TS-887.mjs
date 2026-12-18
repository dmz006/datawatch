// TS-887, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const SAME_IN_GERMAN = [];

const CARDS = [
  ['comms', 'render_settings_view_authentication'],
  ['comms', 'render_settings_view_communication_configuration'],
  ['comms', 'render_settings_view_proxy_resilience'],
  ['comms', 'render_settings_view_routing_rules'],
  ['comms', 'render_settings_view_push_notifications'],
  ['compute', 'render_settings_view_cost_rates_usd_1k_tokens'],
  ['compute', 'render_settings_view_usage_billing'],
  ['compute', 'render_settings_view_cluster_profiles'],
  ['compute', 'render_settings_view_container_workers'],
  ['compute', 'render_settings_view_detection_filters'],
  ['compute', 'render_settings_view_saved_commands'],
  ['compute', 'render_settings_view_alert_rules'],
  ['compute', 'render_settings_view_output_filters'],
  ['compute', 'render_settings_view_exit_hooks'],
  ['compute', 'render_settings_view_work_queue'],
  ['general', 'render_settings_view_notifications'],
  ['general', 'render_settings_view_session_templates'],
  ['general', 'render_settings_view_device_aliases'],
  ['general', 'render_settings_view_backend_artifact_lifecycle'],
  ['automata', 'render_settings_view_project_profiles'],
  ['automata', 'render_settings_view_pipeline_manager'],
  ['automata', 'render_settings_view_automata_orchestrator'],
  ['automata', 'render_settings_view_autonomous_config'],
  ['plugins', 'render_settings_view_plugin_manager'],
];
const PLACEHOLDERS = [
  ['comms', 'render_settings_view_token_for_this_browser_session', true],
  ['compute', 'render_settings_view_name_eg_approve', false],
  ['compute', 'render_settings_view_command_text_eg_y', false],
  ['compute', 'render_settings_view_name_eg_high_cpu', false],
  ['compute', 'render_settings_view_threshold_eg_90', false],
  ['compute', 'render_settings_view_window_seconds_default_60', false],
];
const WORKER_FIELDS = [
  ['image_prefix', 'load_agents_config_image_prefix', 'load_agents_config_registry_path_prepended_image_names'],
  ['image_tag', 'load_agents_config_image_tag', 'load_agents_config_tag_pulled_empty_falls_back'],
  ['docker_bin', 'load_agents_config_docker_binary', 'load_agents_config_default_docker_set_podman_rootless'],
  ['kubectl_bin', 'load_agents_config_kubectl_binary', 'load_agents_config_default_kubectl_set_oc_openshift'],
  ['callback_url', 'load_agents_config_callback_url', 'load_agents_config_url_workers_dial_home_to'],
  ['bootstrap_token_ttl_seconds', 'load_agents_config_bootstrap_token_ttl_s', 'load_agents_config_how_long_bootstrap_tokens_stay_valid'],
  ['worker_bootstrap_deadline_seconds', 'load_agents_config_worker_bootstrap_deadline_s', 'load_agents_config_hard_cap_on_time_worker_has'],
];
const ABOUT_TEXTS = [
  'render_settings_view_ai_orchestration',
  'render_settings_view_openapi_spec',
  'render_settings_view_system_documentation_diagrams',
  'render_settings_view_load_resources',
  'render_settings_view_load_prompts',
  'render_settings_view_auto_refresh_every_30s_read_only',
];

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);
const norm = (s) => s.replace(/\s+/g, ' ').trim();

await runStory(async (page) => {
  let configMode = 'real';
  let putMode = 'ok';
  let orphans = [];
  const puts = [];
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });
  await page.route('**/api/config', (route) => {
    const req = route.request();
    const json = (status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    if (req.method() === 'PUT') {
      puts.push(req.postData());
      return putMode === 'fail' ? json(500, { error: 'injected failure' }) : json(200, {});
    }
    if (req.method() === 'GET' && configMode === 'empty') return json(200, null);
    return route.fallback();
  });
  await page.route('**/api/stats', async (route) => {
    const res = await route.fetch();
    const body = await res.json().catch(() => ({}));
    body.orphaned_tmux = orphans;
    return route.fulfill({ response: res, json: body });
  });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];

  const ownTexts = (group, attr) => page.evaluate(([g, a]) => {
    const own = (el) => [...el.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent).join('').replace(/\s+/g, ' ').trim();
    const out = [];
    document.querySelectorAll(`.settings-section[data-group="${g}"] *`).forEach((el) => {
      const text = a ? (el.getAttribute(a) || '').replace(/\s+/g, ' ').trim() : own(el);
      if (text) out.push({ text, shown: el.getClientRects().length > 0 });
    });
    return out;
  }, [group, attr || null]);

  const check = async (what, group, key, { attr = null, args = [], mustBeShown = true } = {}) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = norm(fill(de[key], args));
    const all = await ownTexts(group, attr);
    const hits = all.filter((x) => x.text === want);
    seen.push({ what, key, want, hits: hits.length });
    if (!hits.length || (mustBeShown && !hits.some((x) => x.shown))) bad.push(`${what}: tab ${group} does not show the German "${want}" (${key})`);
    if (de[key] === en[key]) {
      if (!SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
    } else if (all.some((x) => x.text === norm(fill(en[key], args)))) {
      bad.push(`${what}: tab ${group} still shows the English "${norm(fill(en[key], args))}" (${key})`);
    }
  };
  const toast = async (what, key, args, { prefix = false } = {}) => {
    await page.waitForFunction(() => window._alertDock.alerts.length > 0, null, { timeout: 10000 });
    const got = await page.evaluate(() => window._alertDock.alerts[0].message);
    const want = prefix ? de[key].split('%1$s')[0] : fill(de[key], args);
    seen.push({ what, key, got });
    if (prefix ? (!got.startsWith(want) || want === en[key].split('%1$s')[0]) : got !== want) bad.push(`${what}: shows "${got}", want the German "${want}" (${key})`);
    await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  };
  const tab = async (id) => {
    await page.click(`.settings-tab-btn[data-tab="${id}"]`);
    await page.waitForFunction((g) => [...document.querySelectorAll(`.settings-section[data-group="${g}"]`)].some((s) => s.getClientRects().length > 0), id, { timeout: 10000 });
  };

  await navigateTo(page, 'settings');
  await page.waitForSelector('.settings-tab-btn[data-tab="comms"]', { timeout: 15000 });

  for (const g of ['comms', 'compute', 'general', 'automata', 'plugins']) {
    await tab(g);
    if (g === 'compute') await page.waitForSelector('#agentsCfg_image_prefix', { state: 'attached', timeout: 15000 });
    for (const [group, key] of CARDS.filter((c) => c[0] === g)) await check(`card title (${group})`, group, key);
    for (const [group, key, shown] of PLACEHOLDERS.filter((p) => p[0] === g)) await check(`placeholder (${group})`, group, key, { attr: 'placeholder', mustBeShown: shown });
    await screenshot(page, `0-${g}-de`);
  }

  await tab('compute');
  for (const [id, labelKey, hintKey] of WORKER_FIELDS) {
    await check(`container workers: label of ${id}`, 'compute', labelKey);
    await check(`container workers: hint of ${id}`, 'compute', hintKey);
    await check(`container workers: placeholder of ${id}`, 'compute', hintKey, { attr: 'placeholder' });
  }
  const intro = await page.evaluate(() => {
    const body = document.getElementById('settings-sec-gc_agents');
    return body ? body.firstElementChild.textContent.replace(/\s+/g, ' ').trim() : '';
  });
  const wantIntro = norm(de.render_settings_view_config_for_ephemeral_container_workers + ' ' + de.render_settings_view_some_keys_need_daemon_restart.replace('{reload}', '/api/reload'));
  seen.push({ what: 'container workers: intro', key: 'render_settings_view_config_for_ephemeral_container_workers', got: intro });
  if (intro !== wantIntro) bad.push(`container workers: intro shows "${intro}", want the German "${wantIntro}"`);
  await page.evaluate(() => document.getElementById('settings-sec-gc_agents').scrollIntoView());
  await screenshot(page, '1-container-workers-de');

  putMode = 'ok';
  await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  await page.click('#agentsConfigPanel button[onclick="saveAgentsConfig()"]');
  await toast('container workers: saved', 'save_agents_config_container_worker_config_saved');
  putMode = 'fail';
  await page.click('#agentsConfigPanel button[onclick="saveAgentsConfig()"]');
  await toast('container workers: save refused by the daemon', 'common_save_failed_detail', null, { prefix: true });
  putMode = 'ok';
  configMode = 'empty';
  await page.evaluate(() => window.loadAgentsConfig());
  await page.waitForFunction((t) => document.getElementById('agentsConfigPanel').textContent.trim() === t, de.load_agents_config_load_failed, { timeout: 10000 })
    .catch(async () => bad.push(`container workers: load failure shows "${await page.$eval('#agentsConfigPanel', (e) => e.textContent.trim())}", want the German "${de.load_agents_config_load_failed}"`));
  configMode = 'real';
  await page.evaluate(() => window.loadAgentsConfig());
  await page.waitForSelector('#agentsCfg_image_prefix', { state: 'attached', timeout: 10000 });

  await tab('about');
  await page.waitForSelector('#aboutOrphanedTmux', { state: 'attached', timeout: 15000 });
  for (const key of ABOUT_TEXTS) await check('about', 'about', key);
  const aboutText = () => page.evaluate(() => document.getElementById('aboutOrphanedTmux').textContent.replace(/\s+/g, ' ').trim());
  await page.evaluate(() => window.loadAboutOrphanedTmux());
  await page.waitForFunction((t) => document.getElementById('aboutOrphanedTmux').textContent.includes(t), de.load_about_orphaned_tmux_no_orphan_sessions_detected, { timeout: 10000 })
    .catch(async () => bad.push(`about: no orphan sessions shows "${await aboutText()}", want the German "${de.load_about_orphaned_tmux_no_orphan_sessions_detected}"`));
  orphans = ['cs-orphan-one'];
  await page.evaluate(() => window.loadAboutOrphanedTmux());
  await page.waitForFunction(() => document.getElementById('aboutOrphanedTmux').textContent.includes('cs-orphan-one'), null, { timeout: 10000 });
  const kill = await page.$eval('#aboutOrphanedTmux button', (e) => e.textContent.trim());
  seen.push({ what: 'about: kill orphaned button', key: 'load_about_orphaned_tmux_kill_all_orphaned', got: kill });
  const wantKill = `${de.load_about_orphaned_tmux_kill_all_orphaned} (1)`;
  if (kill !== wantKill) bad.push(`about: the kill button shows "${kill}", want the German "${wantKill}"`);
  await page.evaluate(() => document.getElementById('aboutOrphanedTmux').scrollIntoView());
  await screenshot(page, '2-about-de');

  await saveLog('settings-view-de', JSON.stringify({ seen, puts: puts.length }, null, 2));
  if (!puts.length) bad.push('no PUT /api/config was made by the Container Workers save');
  if (bad.length) throw new Error(`settings view still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-887 ok: ${seen.length} texts of the settings view show German`);
});
