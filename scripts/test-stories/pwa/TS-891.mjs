// TS-891, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog, env } from './lib.mjs';

const NODE = 'ts891-node';
const LLM = 'ts891-llm';
const SAME_IN_GERMAN = [];

const NODE_ROW = [
  ['text', 'compute_drain_btn'],
  ['title', 'compute_drain_btn_title'],
  ['aria-label', 'load_compute_nodes_panel_drain_node', [NODE]],
  ['title', 'compute_edit_btn_title'],
  ['aria-label', 'load_compute_nodes_panel_edit_node', [NODE]],
  ['title', 'compute_detail_btn_title'],
  ['aria-label', 'load_compute_nodes_panel_details_for_node', [NODE]],
  ['title', 'compute_delete_btn_title'],
  ['aria-label', 'load_compute_nodes_panel_delete_node', [NODE]],
  ['text', 'load_compute_nodes_panel_cap', ['—']],
  ['text', 'node_backend_versions'],
];
const DRAIN_FORM = ['compute_drain_until_label', 'compute_drain_reason_label', 'compute_drain_apply', 'compute_drain_cancel'];
const NODE_FORM = [
  ['text', 'compute_field_kind'],
  ['text', 'compute_field_address'],
  ['text', 'compute_field_monitoring'],
  ['text', 'compute_hardware_section'],
  ['placeholder', 'build_compute_node_form_arch'],
  ['placeholder', 'build_compute_node_form_gpu_vendor'],
  ['placeholder', 'build_compute_node_form_gpu_model'],
  ['placeholder', 'compute_hw_gpu_count_ph'],
  ['placeholder', 'compute_hw_cpu_ph'],
  ['text', 'compute_field_max_models'],
  ['text', 'compute_field_hard_limit'],
  ['text', 'compute_hard_limit_hint'],
  ['text', 'compute_field_verifier_slots'],
  ['text', 'compute_field_verifier_min_free_mem_mb'],
  ['text', 'compute_field_verifier_context_mb'],
  ['text', 'compute_field_priority'],
  ['text', 'compute_field_tags'],
  ['placeholder', 'build_compute_node_form_gpu_high_memory'],
  ['text', 'compute_field_observer_peer'],
  ['text', 'compute_observer_none', [], { mustBeShown: false }],
  ['text', 'compute_observer_hint'],
  ['text', 'compute_field_models'],
  ['text', 'compute_models_browse', [], { prefix: '+ ' }],
];
const LLM_FORM = [
  ['text', 'llm_field_kind'],
  ['title', 'build_llm_form_kind_is_immutable_delete_recreate'],
  ['text', 'llm_field_model'],
  ['text', 'llm_field_compute_nodes'],
  ['text', 'llm_field_api_key_ref'],
  ['text', 'llm_field_timeout'],
  ['text', 'llm_field_plan_tier'],
  ['text', 'llm_plan_tier_hint'],
  ['text', 'llm_field_uses'],
  ['text', 'llm_uses_hint'],
  ['text', 'llm_field_roles'],
  ['text', 'llm_roles_hint'],
  ['text', 'llm_field_tags'],
  ['placeholder', 'build_llm_form_fast_coding'],
  ['text', 'llm_budget_hint'],
  ['text', 'llm_field_budget_ceiling'],
  ['text', 'llm_field_budget_hours'],
  ['text', 'llm_field_budget_weekday'],
  ['text', 'llm_field_budget_time'],
  ['text', 'llm_field_budget_zone'],
  ['text', 'llm_field_budget_allocation'],
  ['text', 'llm_field_budget_peers'],
  ['text', 'llm_budget_peers_hint'],
  ['text', 'llm_billing_group_label'],
  ['title', 'build_llm_budget_group_free_text_label_grouping_llm'],
  ['text', 'billing_mode_label'],
];

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);
const norm = (s) => s.replace(/\s+/g, ' ').trim();

await runStory(async (page) => {
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  let pull = { status: 'in_progress', progress: 0.5, model: 'llama3:8b', node_name: NODE };
  let catalog = [];
  let serversFail = true;
  await page.route('**/api/marketplace/ollama/tasks/**', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(pull) }));
  await page.route('**/api/marketplace/ollama/catalog', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ catalog }) }));
  await page.route('**/api/servers', (route) => (serversFail
    ? route.fulfill({ status: 500, contentType: 'text/plain', body: 'injected failure' })
    : route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ servers: [] }) })));

  const seeded = await page.evaluate(async ([token, node, llm]) => {
    const call = async (method, path, body) => {
      const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token }, body: JSON.stringify(body) });
      return r.status;
    };
    return [
      await call('POST', '/api/compute/nodes?probe=skip', { name: node, kind: 'ollama', address: 'http://127.0.0.1:1/' }),
      await call('POST', '/api/llms?probe=skip', { name: llm, kind: 'ollama', model: 'm1', compute_nodes: [node] }),
    ];
  }, [env.token, NODE, LLM]);
  if (seeded.some((s) => s !== 200)) throw new Error(`seeding the node and the LLM failed: ${seeded}`);

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];

  const ownTexts = (scope, attr) => page.evaluate(([sel, a]) => {
    const own = (el) => [...el.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent).join('').replace(/\s+/g, ' ').trim();
    const out = [];
    document.querySelectorAll(`${sel}, ${sel} *`).forEach((el) => {
      const text = a ? (el.getAttribute(a) || '').replace(/\s+/g, ' ').trim() : own(el);
      if (text) out.push({ text, shown: el.getClientRects().length > 0 });
    });
    return out;
  }, [scope, attr || null]);

  const check = async (what, scope, key, { attr = null, args = [], mustBeShown = true, prefix = '' } = {}) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = norm(prefix + fill(de[key], args));
    const all = await ownTexts(scope, attr);
    const hits = all.filter((x) => x.text === want);
    seen.push({ what, key, want, hits: hits.length });
    if (!hits.length || (mustBeShown && !hits.some((x) => x.shown))) bad.push(`${what}: ${scope} does not show the German "${want}" (${key})`);
    if (de[key] === en[key]) {
      if (!SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
    } else if (all.some((x) => x.text === norm(prefix + fill(en[key], args)))) {
      bad.push(`${what}: ${scope} still shows the English "${norm(prefix + fill(en[key], args))}" (${key})`);
    }
  };
  const checkAll = async (what, scope, list, opts = {}) => {
    for (const [kind, key, args, own] of list) await check(`${what}: ${key}`, scope, key, { attr: kind === 'text' ? null : kind, args: args || [], ...opts, ...own });
  };
  const alert = async (what, key, args) => {
    await page.waitForFunction(() => window._alertDock.alerts.length > 0, null, { timeout: 10000 });
    const got = await page.evaluate(() => window._alertDock.alerts[0].message);
    const want = fill(de[key], args);
    seen.push({ what, key, got });
    if (got !== want) bad.push(`${what}: shows "${got}", want the German "${want}" (${key})`);
    await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  };

  await navigateTo(page, 'settings');
  await page.waitForSelector('.settings-tab-btn[data-tab="compute"]', { timeout: 15000 });
  await page.click('.settings-tab-btn[data-tab="compute"]');
  await page.waitForSelector('#computeNodesPanel .compute-node-row', { timeout: 15000 });
  await page.waitForSelector('#llmsPanel details', { timeout: 15000 });
  await page.evaluate(([node, llm]) => {
    document.querySelectorAll('#computeNodesPanel details.compute-node-row').forEach((d) => { if (d.querySelector('strong').textContent === node) d.setAttribute('data-ts891', 'node'); });
    document.querySelectorAll('#llmsPanel details').forEach((d) => { if (d.querySelector('strong').textContent === llm) d.setAttribute('data-ts891', 'llm'); });
  }, [NODE, LLM]);
  await page.click('[data-ts891="node"] > summary strong');

  await check('node list: intro', '#computeNodesPanel', 'compute_intro');
  await check('node list: add button', '#computeNodesPanel', 'compute_add_title', { prefix: '+ ' });
  await checkAll('node row', '[data-ts891="node"]', NODE_ROW);
  await page.click('[data-ts891="node"] summary button[aria-label="' + fill(de.load_compute_nodes_panel_drain_node, [NODE]) + '"]');
  await page.waitForSelector('[data-ts891="node"] label', { state: 'visible', timeout: 10000 });
  for (const key of DRAIN_FORM) await check(`drain form: ${key}`, '[data-ts891="node"]', key);
  await page.evaluate(() => document.getElementById('computeNodesPanel').scrollIntoView());
  await screenshot(page, '0-node-list-de');

  await check('LLM list: intro', '#llmsPanel', 'llm_intro');
  await check('LLM list: add button', '#llmsPanel', 'llm_add_title', { prefix: '+ ' });
  await checkAll('LLM row', '[data-ts891="llm"]', [['title', 'llm_edit_btn_title'], ['title', 'llm_delete_btn_title']]);
  await page.evaluate(() => document.getElementById('llmsPanel').scrollIntoView());
  await screenshot(page, '1-llm-list-de');

  await page.click('[data-ts891="node"] summary button[aria-label="' + fill(de.load_compute_nodes_panel_edit_node, [NODE]) + '"]');
  await page.waitForSelector('#computeAddPanel #computeNodeRouting', { timeout: 10000 });
  await page.evaluate(() => { document.getElementById('computeNodeRouting').value = 'datawatch-proxy'; window.updateComputeRoutingForm(); });
  await page.waitForFunction((t) => document.getElementById('computeProxyPeer').textContent.includes(t), de.compute_proxy_peer_error, { timeout: 10000 })
    .catch(async () => bad.push(`proxy peer list: a failed load shows "${await page.$eval('#computeProxyPeer', (e) => e.textContent.trim())}", want the German "${de.compute_proxy_peer_error}"`));
  seen.push({ what: 'proxy peer list: failed load', key: 'compute_proxy_peer_error' });
  await page.evaluate(() => { const s = document.getElementById('computeProxyPeer'); delete s.dataset.loaded; s.innerHTML = ''; });
  serversFail = false;
  await page.evaluate(() => window.updateComputeRoutingForm());
  await page.waitForFunction((t) => document.getElementById('computeProxyPeer').textContent.includes(t), de.compute_proxy_peer_none, { timeout: 10000 })
    .catch(async () => bad.push(`proxy peer list: the empty choice shows "${await page.$eval('#computeProxyPeer', (e) => e.textContent.trim())}", want the German "${de.compute_proxy_peer_none}"`));
  seen.push({ what: 'proxy peer list: empty choice', key: 'compute_proxy_peer_none' });
  await page.click('#computeAddPanel button[onclick="_computeOpenYAMLForCurrent()"]');
  await page.waitForSelector('#formEditFormBody #fe_compute_kind', { timeout: 10000 });
  await checkAll('node form', '#formEditFormBody', NODE_FORM);
  await page.evaluate(() => document.getElementById('formEditFormBody').scrollIntoView());
  await screenshot(page, '2-node-form-de');
  await page.evaluate(() => document.getElementById('formEditPopup').remove());

  await page.click('[data-ts891="llm"] summary button[title="' + de.llm_edit_btn_title.trim() + '"]');
  await page.waitForSelector('#llmAddPanel', { timeout: 10000 });
  await check('LLM edit panel: default output mode', '#llmEditOutputMode', 'llm_output_mode_options_default', { mustBeShown: false });
  await page.click('#llmAddPanel button[onclick="_llmOpenYAMLForCurrent()"]');
  await page.waitForSelector('#formEditFormBody #fe_llm_kind, #formEditFormBody select', { timeout: 10000 });
  await checkAll('LLM form', '#formEditFormBody', LLM_FORM);
  await page.evaluate(() => document.getElementById('formEditFormBody').scrollIntoView());
  await screenshot(page, '3-llm-form-de');
  await page.evaluate(() => document.getElementById('formEditPopup').remove());

  await page.evaluate(() => { window._alertDock.alerts.length = 0; });
  await page.evaluate(() => window.pollPullTask('ts891-pull'));
  await alert('pull: in progress', 'poll_pull_task_pulling', ['llama3:8b', NODE, '50']);
  pull = { status: 'done', model: 'llama3:8b', node_name: NODE };
  await alert('pull: done', 'poll_pull_task_pulled', ['llama3:8b', NODE]);
  pull = { status: 'failed', model: 'llama3:8b', node_name: NODE, error: 'disk full' };
  await page.evaluate(() => window.pollPullTask('ts891-pull'));
  await alert('pull: failed', 'poll_pull_task_pull_failed', ['llama3:8b', 'disk full']);
  pull = { status: 'failed', model: 'llama3:8b', node_name: NODE };
  await page.evaluate(() => window.pollPullTask('ts891-pull'));
  await alert('pull: failed without a reason', 'poll_pull_task_pull_failed', ['llama3:8b', de.poll_pull_task_unknown]);

  await page.evaluate((n) => window.openOllamaMarketplace(n), NODE);
  await page.waitForSelector('#ollamaCatalogList', { timeout: 10000 });
  await check('marketplace: no match', '#ollamaCatalogList', 'ollama_no_results');
  catalog = [{ name: 'llama3', description: 'A model for the story.', license: 'MIT', url: 'https://ollama.com/library/llama3' }];
  await page.evaluate((n) => window.openOllamaMarketplace(n), NODE);
  await page.waitForFunction(() => document.querySelector('#ollamaCatalogList button'), null, { timeout: 10000 });
  await check('marketplace: pick a variant', '#ollamaCatalogList', 'ollama_pick_tag');

  await saveLog('compute-llm-forms-de', JSON.stringify({ seen }, null, 2));
  if (bad.length) throw new Error(`compute node and LLM forms still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-891 ok: ${seen.length} texts of the compute node and LLM forms show German`);
});
