// TS-885, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const SAME_IN_GERMAN = [];

const fill = (v, args = []) => args.reduce((s, a, i) => s.split('%' + (i + 1) + '$s').join(a), v);

await runStory(async (page) => {
  const state = { memory: 'ok', aliases: [], registrations: [{ id: 'reg1', endpoint: 'https://up.example.com/UP?token=ts885' }], triples: [] };
  const calls = [];
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const json = (route, status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  await page.route('**/api/push/**', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (req.method() !== 'GET') calls.push(req.method() + ' ' + p);
    if (p === '/api/push/register' && req.method() === 'GET') return json(route, 200, { registrations: state.registrations });
    if (p === '/api/push/unregister') { state.registrations = []; return json(route, 200, {}); }
    return json(route, 200, {});
  });
  await page.route('**/api/device-aliases**', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (req.method() === 'GET') return state.aliases === null ? json(route, 500, { error: 'injected failure' }) : json(route, 200, state.aliases);
    calls.push(req.method() + ' ' + p);
    if (req.method() === 'POST') state.aliases = [{ alias: 'ts885', server: 'srv885' }];
    if (req.method() === 'DELETE') state.aliases = [];
    return json(route, 200, {});
  });
  await page.route('**/api/config**', (route) => {
    const req = route.request();
    if (req.method() === 'GET') return route.fallback();
    calls.push(req.method() + ' ' + new URL(req.url()).pathname);
    return json(route, 200, {});
  });
  await page.route('**/api/memory/test', (route) => {
    if (state.memory === 'ok') return json(route, 200, { success: true, model: 'nomic-embed', dimensions: 768 });
    if (state.memory === 'fail') return json(route, 200, { success: false, error: 'no route to ollama' });
    return json(route, 500, { error: 'injected failure' });
  });
  await page.route('**/api/memory/kg/**', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (p.endsWith('/add')) { calls.push('POST ' + p); state.triples = [{ subject: 'ts885', predicate: 'is', object: 'tested' }]; return json(route, 200, {}); }
    return json(route, 200, state.triples);
  });

  const [en, de] = await page.evaluate(() => Promise.all(['en', 'de'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const bad = [];
  const seen = [];
  const same = (what, got, key, args) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = fill(de[key], args).trim();
    seen.push({ what, key, got });
    if (got !== want) bad.push(`${what}: shows "${got}", want the German "${want}" (${key})`);
    else if (de[key] === en[key] && !SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
  };
  const clearToasts = () => page.evaluate(() => { window._alertDock.alerts.length = 0; });
  const toast = async (what, key, args, { prefix = false } = {}) => {
    if (typeof de[key] !== 'string') { bad.push(`${what}: ${key} is not in the German bundle`); return; }
    const want = prefix ? de[key].split('%1$s')[0] : fill(de[key], args);
    const match = prefix ? (m) => m.startsWith(want) : (m) => m === want;
    const found = await page.waitForFunction(([w, pre]) => window._alertDock.alerts.some((a) => (pre ? a.message.startsWith(w) : a.message === w)), [want, prefix], { timeout: 5000 }).then(() => true, () => false);
    const msgs = await page.evaluate(() => window._alertDock.alerts.map((a) => a.message));
    seen.push({ what, key, got: msgs.find(match) || msgs });
    if (!found) bad.push(`${what}: no toast shows the German "${want}" (${key}); toasts: ${JSON.stringify(msgs)}`);
    else if (de[key] === en[key] && !SAME_IN_GERMAN.includes(key)) bad.push(`${what}: ${key} is the English text in de`);
    await clearToasts();
  };
  const text = (sel) => page.$eval(sel, (e) => e.textContent.trim());
  const attr = (sel, a) => page.$eval(sel, (e, n) => e.getAttribute(n), a);

  await navigateTo(page, 'settings');

  await page.evaluate(() => window.switchSettingsTab('comms'));
  await page.waitForSelector('#pushEndpointInput', { timeout: 10000 });
  const status = await text('#pushNotificationsPanel > div');
  const wantStatus = `${de.push_registered} (1)`;
  seen.push({ what: 'push status', key: 'push_registered', got: status });
  if (status !== wantStatus) bad.push(`push status: shows "${status}", want "${wantStatus}"`);
  same('push heading', await text('#pushNotificationsPanel div[style*="uppercase"]'), 'load_push_panel_register_endpoint', []);
  same('push register button', await text('#pushNotificationsPanel button.btn-primary'), 'load_push_panel_register', []);
  same('push test button', await text('#pushNotificationsPanel button.btn-secondary'), 'push_test_btn', []);
  const regHeading = await page.$$eval('#pushNotificationsPanel div[style*="uppercase"]', (els) => els[1] && els[1].textContent.trim());
  same('push registrations heading', regHeading || '', 'load_push_panel_registrations', ['1']);
  await screenshot(page, '01-push-de');
  await clearToasts();
  await page.click('#pushNotificationsPanel button.btn-primary');
  await toast('push register without url', 'push_register_endpoint_url_required');
  await page.fill('#pushEndpointInput', 'https://up.example.com/UP?token=new885');
  await page.click('#pushNotificationsPanel button.btn-primary');
  await toast('push registered', 'push_register_registered');
  await page.click('#pushNotificationsPanel button.btn-secondary');
  await toast('push test sent', 'push_send_test_test_notification_sent');
  await page.waitForSelector('#pushNotificationsPanel button.btn-icon', { timeout: 10000 });
  await page.click('#pushNotificationsPanel button.btn-icon');
  await toast('push unregistered', 'push_unregister_unregistered');
  await page.waitForFunction(() => /./.test((document.querySelector('#pushNotificationsPanel > div') || {}).textContent || ''), null, { timeout: 10000 });
  same('push status when none', await text('#pushNotificationsPanel > div'), 'push_not_registered', []);

  await page.evaluate(() => window.switchSettingsTab('general'));
  await page.waitForSelector('#aliasName', { state: 'attached', timeout: 10000 });
  same('alias summary', await text('#deviceAliasesList summary'), 'load_device_aliases_panel_add_alias', []);
  same('alias name placeholder', await attr('#aliasName', 'placeholder'), 'load_device_aliases_panel_alias_short_name', []);
  same('alias server placeholder', await attr('#aliasServer', 'placeholder'), 'load_device_aliases_panel_server_name', []);
  same('alias add button', await text('#deviceAliasesList button.btn-primary'), 'load_device_aliases_panel_add', []);
  const empty = await text('#deviceAliasesList details + div');
  same('alias empty note', empty, 'load_device_aliases_panel_no_aliases', ['device_aliases']);
  await page.click('#deviceAliasesList summary');
  await screenshot(page, '02-aliases-de');
  await clearToasts();
  await page.click('#deviceAliasesList button.btn-primary');
  await toast('alias without fields', 'alias_create_alias_and_server_required');
  await page.fill('#aliasName', 'ts885');
  await page.fill('#aliasServer', 'srv885');
  await page.click('#deviceAliasesList button.btn-primary');
  await toast('alias created', 'alias_create_alias_created');
  await page.waitForSelector('#deviceAliasesList code', { timeout: 10000 });
  await page.click('#deviceAliasesList button.btn-icon');
  await toast('alias deleted', 'alias_delete_alias_deleted');
  state.aliases = null;
  await page.evaluate(() => window.loadDeviceAliasesPanel());
  await page.waitForFunction(() => /./.test((document.getElementById('deviceAliasesList') || {}).textContent || '') && !document.querySelector('#deviceAliasesList details'), null, { timeout: 10000 });
  same('alias load failure', await text('#deviceAliasesList'), 'load_device_aliases_panel_failed_to_load', []);

  let testBtn = null;
  const where = [];
  for (const tab of ['general', 'plugins', 'comms', 'compute', 'automata']) {
    await page.evaluate((t) => window.switchSettingsTab(t), tab);
    const btn = await page.$('button[onclick="testMemoryConnection()"]');
    if (!btn) continue;
    where.push(tab + (await btn.isVisible() ? ':visible' : ':hidden:' + await btn.evaluate((e) => { const c = e.closest('[id^="settings-sec-"]'); return c ? c.id + ' display=' + getComputedStyle(c).display : 'no section'; })));
    if (await btn.isVisible()) { testBtn = btn; break; }
  }
  if (!testBtn) throw new Error('the memory Test button is not visible on any settings tab: ' + where.join(', '));
  await testBtn.scrollIntoViewIfNeeded();
  const both = async (what, first, second) => {
    const want = (key, args, prefix) => (prefix ? de[key].split('%1$s')[0] : fill(de[key], args));
    const rows = [first, second].map(([key, args, prefix]) => ({ key, w: want(key, args, prefix), prefix: !!prefix }));
    const found = await page.waitForFunction((rs) => rs.every((r) => window._alertDock.alerts.some((a) => (r.prefix ? a.message.startsWith(r.w) : a.message === r.w))), rows, { timeout: 5000 }).then(() => true, () => false);
    const msgs = await page.evaluate(() => window._alertDock.alerts.map((a) => a.message));
    seen.push({ what, keys: rows.map((r) => r.key), got: msgs });
    if (!found) bad.push(`${what}: the toasts ${JSON.stringify(msgs)} do not hold the German ${JSON.stringify(rows.map((r) => r.w))}`);
    for (const r of rows) if (de[r.key] === en[r.key]) bad.push(`${what}: ${r.key} is the English text in de`);
    await clearToasts();
  };
  await clearToasts();
  await testBtn.click();
  await both('memory test ok', ['test_memory_connection_testing_ollama_embedding', []], ['test_memory_connection_ollama_ok', ['nomic-embed', '768']]);
  state.memory = 'fail';
  await testBtn.click();
  await both('memory test failed', ['test_memory_connection_testing_ollama_embedding', []], ['test_memory_connection_ollama_test_failed', ['no route to ollama']]);
  state.memory = 'error';
  await testBtn.click();
  await both('memory test unreachable', ['test_memory_connection_testing_ollama_embedding', []], ['test_memory_connection_test_failed', [], true]);
  await page.evaluate(() => {
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.id = 'ts885MemoryBox';
    document.body.appendChild(box);
  });
  state.memory = 'fail';
  await page.evaluate(() => { const b = document.getElementById('ts885MemoryBox'); b.checked = true; window.testAndEnableMemory(b); });
  await both('memory cannot enable', ['test_and_enable_memory_testing_before_enabling', []], ['test_and_enable_memory_cannot_enable', ['no route to ollama']]);
  state.memory = 'ok';
  await page.evaluate(() => { const b = document.getElementById('ts885MemoryBox'); b.checked = true; window.testAndEnableMemory(b); });
  await both('memory enabled', ['test_and_enable_memory_testing_before_enabling', []], ['test_and_enable_memory_memory_enabled', ['nomic-embed', '768']]);

  await navigateTo(page, 'observer');
  await page.waitForSelector('#kgEntityInput', { state: 'attached', timeout: 15000 });
  same('kg entity placeholder', await attr('#kgEntityInput', 'placeholder'), 'load_kg_panel_entity_to_query', []);
  same('kg query button', await text('#kgPanel button.btn-primary'), 'load_kg_panel_query', []);
  same('kg subject placeholder', await attr('#kgSubject', 'placeholder'), 'load_kg_panel_subject', []);
  same('kg predicate placeholder', await attr('#kgPredicate', 'placeholder'), 'load_kg_panel_predicate', []);
  same('kg object placeholder', await attr('#kgObject', 'placeholder'), 'load_kg_panel_object', []);
  same('kg add button', await text('#kgPanel button.btn-secondary'), 'load_kg_panel_add_triple', []);
  await clearToasts();
  await page.click('#kgPanel button.btn-secondary');
  await toast('kg add without fields', 'kg_add_triple_all_required');
  await page.fill('#kgEntityInput', 'ts885');
  await page.click('#kgPanel button.btn-primary');
  await page.waitForFunction(() => /./.test((document.getElementById('kgResults') || {}).textContent || '') && document.getElementById('kgResults').textContent !== window.t('state_querying'), null, { timeout: 10000 });
  same('kg no triples', await text('#kgResults'), 'kg_no_triples_for_entity', []);
  await page.fill('#kgSubject', 'ts885');
  await page.fill('#kgPredicate', 'is');
  await page.fill('#kgObject', 'tested');
  await page.click('#kgPanel button.btn-secondary');
  await toast('kg triple added', 'kg_add_triple_triple_added');
  await page.waitForSelector('#kgResults .obs-kg-triple', { timeout: 10000 });
  same('kg one triple', (await text('#kgResults > div')), 'kg_query_triples_one', ['1']);
  state.triples = [{ subject: 'a', predicate: 'b', object: 'c' }, { subject: 'd', predicate: 'e', object: 'f' }];
  await page.click('#kgPanel button.btn-primary');
  await page.waitForFunction(() => document.querySelectorAll('#kgResults .obs-kg-triple').length === 2, null, { timeout: 10000 });
  same('kg two triples', (await text('#kgResults > div')), 'kg_query_triples_other', ['2']);
  await screenshot(page, '03-kg-de');

  await saveLog('panels-de', JSON.stringify({ calls, seen }, null, 2));
  if (bad.length) throw new Error(`panel texts still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-885 ok: ${seen.length} texts of the push, memory test, device alias and knowledge graph panels show the German values`);
});
