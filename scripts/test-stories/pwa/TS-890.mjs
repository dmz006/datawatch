// TS-890, source AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals.
import { runStory, connectToPWA, navigateTo, screenshot, saveLog } from './lib.mjs';

const PREFIXES = ['render_stats_data_', 'render_observer_view_', 'load_observer_peers_'];
const RAW_KEYS = ['load_observer_peers_deploy_hint', 'load_observer_peers_enable_hint', 'render_observer_view_recall_walks_every_scope'];

const SAME_IN_LANG = {
  load_observer_peers_cluster: { de: 'Cluster is the German word too', fr: 'Cluster is the French word too' },
  render_observer_view_role_chunks: { de: 'Chunks is a technical term in German' },
  render_stats_data_backend: { de: 'Backend is the loan word of the German bundle', es: 'Backend is the loan word of the Spanish bundle', fr: 'Backend is the loan word of the French bundle' },
  render_stats_data_band: { de: 'Band is a German word' },
  render_stats_data_embedder: { de: 'Embedder is a technical term', es: 'Embedder is a technical term', fr: 'Embedder is a technical term' },
  render_stats_data_gpu_name: { de: 'the technical word GPU and a name', es: 'the technical word GPU and a name', fr: 'the technical word GPU and a name', ja: 'the technical word GPU and a name' },
  render_stats_data_gpu_vram: { ja: 'the technical word VRAM' },
  render_stats_data_session_backend: { de: 'the loan word Backend and a name', es: 'the loan word Backend and a name' },
  render_stats_data_session_cpu: { de: 'the abbreviation CPU and a number', es: 'the abbreviation CPU and a number', ja: 'the abbreviation CPU and a number' },
  render_stats_data_session_pid: { de: 'the abbreviation PID and a number', es: 'the abbreviation PID and a number', ja: 'the abbreviation PID and a number' },
  render_stats_data_swap: { de: 'Swap is the name of the operating-system feature', es: 'Swap is the name of the operating-system feature', fr: 'Swap is the name of the operating-system feature' },
  render_stats_data_tmux_sessions: { fr: 'French uses the same word session' },
  render_stats_data_upgrade: { de: 'German uses the loan word Upgrade' },
  load_observer_peers_agents: { fr: 'agents is the French word too' },
  load_observer_peers_docs: { fr: 'docs is the usual short word in French too' },
  load_observer_peers_shape_agent: { fr: 'agent is the French word too' },
  load_observer_peers_shape_cluster: { fr: 'cluster is the French word too' },
  render_observer_view_persona: { es: 'persona is the Spanish word', fr: 'persona is the French word' },
  render_observer_view_role_session: { fr: 'session is the French word too' },
};

const placeholders = (v) => (String(v).match(/%\d+\$s/g) || []).sort().join(',');
const escText = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const rxFor = (value, key) => {
  let s = RAW_KEYS.includes(key) ? value : escText(value);
  s = s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  s = s.replace(/%\d+\\\$s/g, '[^<>]*?').replace(/"/g, '(?:"|&quot;)');
  return new RegExp(s);
};
const englishLeft = (hay, english, key) => {
  const e = RAW_KEYS.includes(key) ? english : escText(english);
  if (/%\d+\$s/.test(e)) return rxFor(english, key).test(hay);
  return /\s/.test(e.trim()) ? hay.includes(e) : (hay.includes('>' + e + '<') || hay.includes('"' + e + '"') || hay.includes('>' + e + ' ') || hay.includes(' ' + e + '<'));
};

const NOW_ISO = () => new Date().toISOString();
const statsBase = () => ({
  timestamp: NOW_ISO(), cpu_load_avg_1: 1.5, cpu_cores: 4, mem_used: 1e9, mem_total: 2e9, disk_used: 1e9, disk_total: 4e9,
  swap_total: 1e9, swap_used: 1e8, gpu_name: 'gpuX', gpu_util_pct: 10, gpu_temp: 50, gpu_mem_total_mb: 100, gpu_mem_used_mb: 10,
  net_rx_bytes: 1000, net_tx_bytes: 2000, uptime_seconds: 100, hostname: 'hostX', daemon_rss_bytes: 1e6, goroutines: 3, open_fds: 4,
  daemon_version: '1.0', web_port: 8080, tls_enabled: true, tls_port: 8443, mcp_sse_port: 9000, tmux_sessions: 2, orphaned_tmux: ['o1'],
  rtk_installed: true, rtk_version: '0.1', rtk_update_available: true, rtk_latest_version: '0.2', rtk_hooks_active: true, rtk_total_saved: 5, rtk_avg_savings_pct: 50, rtk_total_commands: 2,
  memory_enabled: true, memory_encrypted: true, memory_key_fingerprint: 'fp', memory_backend: 'sqlite', memory_embedder: 'emb', memory_total_count: 1,
  ollama_stats: { available: true, host: 'oh', model_count: 1, total_size_bytes: 1, running_models: [{ name: 'mdl', size_vram: 1 }] },
  quality_gate_runs: 3, quality_gate_pass: 1, quality_gate_fail: 1, quality_gate_invalid: 1,
  worker_questions_raised: 1, supervisor_watch_mode: 'shadow',
  supervisor_watch_priority_bands: [{ band: 'high', waiting: 1, oldest_waiting_minutes: 2, stalled: 0 }, { band: 'urgent', waiting: 2, oldest_waiting_minutes: 3, stalled: 1 }],
  supervisor_loop_jobs: 3, burn_guard_state: 'ok', trace_enabled: true,
  active_sessions: 1, total_sessions: 5, ebpf_enabled: true, ebpf_active: false,
  session_stats: [
    { session_id: 's1', name: 'n1', backend: 'bk', state: 'running', rss_bytes: 2e6, uptime: '1m', pane_pid: 42, cpu_percent: 3, net_rx_bytes: 1, net_tx_bytes: 2 },
    { session_id: 's2', name: 'n2', backend: 'bk', state: 'running', rss_bytes: 2e6, uptime: '1m' },
  ],
  comm_stats: [
    { name: 'c1', enabled: true, type: 'llm', active_sessions: 1, total_sessions: 2, avg_duration_sec: 5, avg_prompts: 2 },
    { name: 'c2', enabled: true, type: 'infra', connections: 3, endpoint: 'ep', msg_recv: 1, msg_sent: 2, last_active: Math.floor(Date.now() / 1000) - 30, errors: 1 },
    { name: 'c3', enabled: true, type: 'messaging', msg_recv: 1, msg_sent: 2, last_active: Math.floor(Date.now() / 1000) - 600 },
    { name: 'c5', enabled: true, type: 'messaging', msg_recv: 1, msg_sent: 2, last_active: Math.floor(Date.now() / 1000) - 7300 },
    { name: 'c4', enabled: false, type: 'llm' },
  ],
});
const STATS_VARIANTS = [
  {},
  { ebpf_active: true, rtk_update_available: false, rtk_hooks_active: false, memory_encrypted: false },
  { ebpf_enabled: false },
  { ebpf_message: '' },
  { memory_enabled: false, ollama_stats: { available: false, error: '' }, supervisor_watch_mode: '', supervisor_loop_jobs: 0, burn_guard_state: '', trace_enabled: false, gpu_name: '', gpu_error: 'probe boom' },
];

const peerList = () => [
  { name: 'p1', shape: 'A', version: '1', last_push_at: new Date(Date.now() - 5000).toISOString() },
  { name: 'p2', shape: 'B', last_push_at: new Date(Date.now() - 600000).toISOString() },
  { name: 'p3', shape: 'C' },
  { name: 'p4', shape: 'Z', last_push_at: new Date(Date.now() - 30000).toISOString() },
];
const metaPeers = () => ({
  by_node: {
    n1: { observer_count: 1, primary_count: 2, observers: [{ peer: 'p1', primary: 'n1', shape: 'A' }] },
    n2: { observer_count: 2, primary_count: 1, observers: [{ peer: 'p2', primary: 'n2' }, { peer: 'p4', primary: 'n2' }] },
  },
  unbound: [{ peer: 'p3', primary: 'x' }],
});

await runStory(async (page) => {
  const state = { peers: 'ok' };
  await connectToPWA(page);
  await page.evaluate(() => { localStorage.setItem('datawatch.locale', 'de'); localStorage.removeItem('cs_peer_filter'); localStorage.removeItem('cs_peer_group_by_node'); });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!(window._i18n && window._i18n.ready), null, { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const json = (route, status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  await page.route('**/api/observer/peers', (route) => {
    if (state.peers === 'empty') return json(route, 200, { peers: [] });
    if (state.peers === 'onlyB') return json(route, 200, { peers: [{ name: 'q', shape: 'B', last_push_at: new Date().toISOString() }] });
    if (state.peers === 'bad') return json(route, 200, { peers: 5 });
    return json(route, 200, { peers: peerList() });
  });
  await page.route('**/api/compute/nodes', (route) => json(route, 200, { nodes: [{ name: 'node-a', observer_peer: 'p1' }] }));
  await page.route('**/api/federation/meta-peers', (route) => json(route, 200, metaPeers()));

  const [en, de, es, fr, ja] = await page.evaluate(() => Promise.all(['en', 'de', 'es', 'fr', 'ja'].map((l) => fetch('/locales/' + l + '.json', { cache: 'reload' }).then((r) => r.json()))));
  const KEYS = Object.keys(en).filter((k) => PREFIXES.some((p) => k.startsWith(p)));
  const bad = [];
  if (KEYS.length < 136) bad.push(`the English bundle holds ${KEYS.length} keys of the three functions, want at least 136`);
  for (const [lang, bundle] of [['de', de], ['es', es], ['fr', fr], ['ja', ja]]) {
    for (const key of KEYS) {
      if (typeof bundle[key] !== 'string' || bundle[key] === '') { bad.push(`${lang}: ${key} is missing`); continue; }
      if (placeholders(bundle[key]) !== placeholders(en[key])) bad.push(`${lang}: ${key} has the placeholders "${placeholders(bundle[key])}", English has "${placeholders(en[key])}"`);
      const allowed = (SAME_IN_LANG[key] || {})[lang];
      if (bundle[key] === en[key] && !allowed) bad.push(`${lang}: ${key} is the English text`);
      if (bundle[key] !== en[key] && allowed) bad.push(`${lang}: ${key} is listed as the same as English but differs`);
    }
  }

  if (bad.length) throw new Error(`observer and statistics texts are not in the bundles:\n  ${bad.join('\n  ')}`);

  const seen = new Set();
  const notEnglish = (what, hay, prefix) => {
    for (const key of KEYS.filter((k) => k.startsWith(prefix))) {
      if (de[key] === en[key]) continue;
      if (englishLeft(hay, en[key], key) && !rxFor(de[key], key).test(hay)) bad.push(`${what}: the English text of ${key} ("${en[key]}") is shown and the German text is not`);
    }
  };
  const fill = (v, args) => args.reduce((r, a, i) => r.split('%' + (i + 1) + '$s').join(String(a)), v);
  const exact = (what, hay, key, args) => {
    const want = escText(fill(de[key], args));
    if (!hay.includes(want)) bad.push(`${what}: the German text of ${key} with ${JSON.stringify(args)} ("${want}") is not shown in that order`);
  };
  const mustShow = (what, hay, keys) => {
    for (const key of keys) {
      if (!rxFor(de[key], key).test(hay)) bad.push(`${what}: the German text of ${key} ("${de[key]}") is not shown`);
      else seen.add(key);
    }
  };

  await page.route('**/api/stats', (route) => json(route, 200, statsBase()));
  await navigateTo(page, 'observer');
  await page.waitForSelector('#statsPanel .stat-card', { timeout: 20000 });
  await page.waitForSelector('#observerPeersList .obs-peer-item', { timeout: 20000 });
  await page.addStyleTag({ content: '.toast-container, .toast-container * { pointer-events: none !important; }' });

  const viewHtml = async () => page.$eval('#view', (e) => e.innerHTML);
  let hay = await viewHtml();
  const viewKeys = KEYS.filter((k) => k.startsWith('render_observer_view_'));
  const firstPaint = await page.evaluate(() => { window.renderObserverView(); return document.getElementById('view').innerHTML; });
  mustShow('observer view', hay, viewKeys.filter((k) => k !== 'render_observer_view_loading_inventory'));
  mustShow('observer view right after the first paint', firstPaint, ['render_observer_view_loading_inventory']);
  await page.waitForSelector('#statsPanel .stat-card', { timeout: 20000 });
  await page.waitForSelector('#observerPeersList .obs-peer-item', { timeout: 20000 });
  notEnglish('observer view', hay, 'render_observer_view_');
  mustShow('statistics card in the observer view', await page.$eval('#statsPanel', (e) => e.innerHTML), ['render_stats_data_cpu_load', 'render_stats_data_disk']);
  await page.$eval('#observerPeersList', (e) => e.scrollIntoView({ block: 'center' }));
  await screenshot(page, '01-observer-de');

  const peersHtml = async () => page.$eval('#observerPeersList', (e) => e.innerHTML);
  const peersAfter = async (action, marker) => {
    await action();
    await page.waitForFunction((m) => ((document.getElementById('observerPeersList') || {}).innerText || '').includes(m), marker, { timeout: 15000 });
    return peersHtml();
  };
  let peersAll = '';
  const flat = await peersHtml();
  peersAll += flat;
  mustShow('peers list', flat, ['load_observer_peers_all', 'load_observer_peers_agents', 'load_observer_peers_standalone', 'load_observer_peers_cluster', 'load_observer_peers_cross_host_tip', 'load_observer_peers_cross_host_view',
    'load_observer_peers_last_push', 'load_observer_peers_never_pushed', 'load_observer_peers_last_snapshot', 'load_observer_peers_remove_peer_tip', 'load_observer_peers_shape_agent', 'load_observer_peers_shape_standalone', 'load_observer_peers_shape_cluster', 'load_observer_peers_shape_unknown']);
  exact('peers list', flat, 'load_observer_peers_shape_unknown', ['Z']);
  const grouped = await peersAfter(() => page.click('#observerPeersList .filter-toggle-btn >> nth=4'), 'n1');
  peersAll += grouped;
  mustShow('peers list grouped by node', grouped, ['load_observer_peers_observers_one', 'load_observer_peers_observers_other', 'load_observer_peers_primaries_one', 'load_observer_peers_primaries_other', 'load_observer_peers_primary', 'load_observer_peers_primary_shape']);
  for (const [key, args] of [['load_observer_peers_primary_shape', ['n1', 'A']], ['load_observer_peers_primary', ['x']], ['load_observer_peers_observers_one', [1]], ['load_observer_peers_observers_other', [2]],
    ['load_observer_peers_primaries_other', [2]], ['load_observer_peers_primaries_one', [1]]]) exact('peers list grouped by node', grouped, key, args);
  await screenshot(page, '02-peers-grouped-de');
  await peersAfter(() => page.click('#observerPeersList .filter-toggle-btn >> nth=4'), 'p1');
  state.peers = 'onlyB';
  const noMatch = await peersAfter(() => page.click('#observerPeersList .filter-toggle-btn >> nth=1'), de.load_observer_peers_no_peers_match.split('%1$s')[0]);
  peersAll += noMatch;
  mustShow('peers list with a filter that matches nothing', noMatch, ['load_observer_peers_no_peers_match']);
  exact('peers list with a filter that matches nothing', noMatch, 'load_observer_peers_no_peers_match', ['A']);
  await page.evaluate(() => { localStorage.setItem('cs_peer_filter', 'all'); });
  state.peers = 'empty';
  const empty = await peersAfter(() => page.evaluate(() => window.loadObserverPeers()), de.load_observer_peers_docs);
  peersAll += empty;
  mustShow('peers list with no peers', empty, ['load_observer_peers_deploy_hint', 'load_observer_peers_docs']);
  await page.evaluate(() => {
    window.__realApiFetch = window.apiFetch;
    window.apiFetch = (u, o) => (String(u).indexOf('/api/observer/peers') === 0
      ? Promise.resolve({ get peers() { throw Object.assign(new Error('registry off'), { status: 503 }); } })
      : window.__realApiFetch(u, o));
  });
  const off = await peersAfter(() => page.evaluate(() => window.loadObserverPeers()), de.load_observer_peers_registry_off);
  peersAll += off;
  mustShow('peers list with the registry off', off, ['load_observer_peers_registry_off', 'load_observer_peers_enable_hint']);
  await page.evaluate(() => { window.apiFetch = window.__realApiFetch; });
  state.peers = 'bad';
  const unavailable = await peersAfter(() => page.evaluate(() => window.loadObserverPeers()), de.load_observer_peers_registry_unavailable);
  peersAll += unavailable;
  mustShow('peers list with an answer the page cannot read', unavailable, ['load_observer_peers_registry_unavailable']);
  notEnglish('peers list', peersAll, 'load_observer_peers_');
  state.peers = 'ok';
  await page.evaluate(() => window.loadObserverPeers());
  await page.waitForSelector('#observerPeersList .obs-peer-item', { timeout: 15000 });

  const variants = STATS_VARIANTS.map((v) => Object.assign(statsBase(), v));
  const statsHtml = await page.evaluate((vs) => {
    _expandedSessions.add('s1'); _expandedSessions.add('s2');
    ['c1', 'c2', 'c3', 'c5'].forEach((c) => _expandedChannels.add(c));
    let out = '';
    for (const v of vs) {
      const el = document.createElement('div');
      document.body.appendChild(el);
      window.renderStatsData(el, v);
      out += el.innerHTML;
      el.remove();
    }
    return out;
  }, variants);
  const statsKeys = KEYS.filter((k) => k.startsWith('render_stats_data_'));
  mustShow('statistics card', statsHtml, statsKeys.filter((k) => !['render_stats_data_copied'].includes(k)));
  notEnglish('statistics card', statsHtml, 'render_stats_data_');
  for (const [key, args] of [['render_stats_data_cpu_load_cores', ['1.50', 4]], ['render_stats_data_gpu_name', ['gpuX']], ['render_stats_data_tmux_sessions', [2]], ['render_stats_data_session_backend', ['bk']], ['render_stats_data_session_pid', [42]],
    ['render_stats_data_session_cpu', [3]], ['render_stats_data_sessions_in_store', [5]], ['render_stats_data_connections_short', [3]], ['render_stats_data_messages_in_out', [1, 2]], ['render_stats_data_band', ['urgent']]]) exact('statistics card', statsHtml, key, args);

  const copied = await page.evaluate(async (v) => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.resolve() }, configurable: true });
    const el = document.createElement('div');
    document.body.appendChild(el);
    window.renderStatsData(el, v);
    const badge = el.querySelector('.rtk-update-badge');
    badge.click();
    await new Promise((r) => setTimeout(r, 100));
    const txt = badge.textContent;
    el.remove();
    return txt;
  }, statsBase());
  if (copied !== de.render_stats_data_copied) bad.push(`copy badge: shows "${copied}" after the click, want the German "${de.render_stats_data_copied}"`);
  else seen.add('render_stats_data_copied');

  const notSeen = KEYS.filter((k) => !seen.has(k));
  for (const k of notSeen) bad.push(`${k} was never shown in German by any step`);
  await saveLog('observer-de', JSON.stringify({ keys: KEYS.length, seen: [...seen].sort() }, null, 2));
  if (bad.length) throw new Error(`observer and statistics texts still English or not German:\n  ${bad.join('\n  ')}`);
  console.log(`TS-890 ok: ${seen.size} of ${KEYS.length} keys of the statistics card, the observer view and the federated peers list were shown in German, none in English`);
});
