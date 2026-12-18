const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const fs = require('fs');
const { vm, buildSandbox, loadScript, makeStubElement } = require('./testutil_browser_stub');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const bundle = (l) => JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', l + '.json'), 'utf8'));
const NEW_ENGLISH = {"render_stats_data_cpu_load": "CPU Load", "render_stats_data_cpu_load_cores": "%1$s / %2$s cores", "render_stats_data_disk": "Disk", "render_stats_data_swap": "Swap", "render_stats_data_gpu_name": "GPU %1$s", "render_stats_data_gpu_vram": "GPU VRAM", "render_stats_data_network_datawatch": "Network (datawatch)", "render_stats_data_network_system": "Network (system)", "render_stats_data_tmux_sessions": "%1$s sessions", "render_stats_data_tmux_orphans": "(%1$s orphan)", "render_stats_data_copy_upgrade_command_tip": "Click to copy upgrade command", "render_stats_data_upgrade": "Upgrade:", "render_stats_data_click_to_copy": "Click to copy", "render_stats_data_hooks_active": "active", "render_stats_data_hooks_inactive": "inactive", "render_stats_data_backend": "Backend", "render_stats_data_embedder": "Embedder", "render_stats_data_encryption": "Encryption", "render_stats_data_encrypted": "encrypted", "render_stats_data_plaintext": "plaintext", "render_stats_data_runs": "Runs", "render_stats_data_pass": "Pass", "render_stats_data_regressions": "Regressions", "render_stats_data_band": "Band %1$s", "render_stats_data_of_max": "of %1$s max", "render_stats_data_ebpf_degraded": "eBPF Degraded", "render_stats_data_ebpf_not_active": "eBPF enabled but not active", "render_stats_data_ebpf_active": "eBPF active — per-session network tracking", "render_stats_data_session_backend": "Backend: %1$s", "render_stats_data_session_pid": "PID: %1$s", "render_stats_data_session_memory": "Memory: %1$s", "render_stats_data_session_cpu": "CPU: %1$s%", "render_stats_data_session_network_rates": "Network: ↓ %1$s ↑ %2$s", "render_stats_data_session_network_no_data": "Network: eBPF tracking (no data yet)", "render_stats_data_session_network_enable_ebpf": "Network: enable eBPF for per-session tracking", "render_stats_data_sessions_in_store": "%1$s sessions in store", "render_stats_data_seconds_ago": "%1$ss ago", "render_stats_data_minutes_ago": "%1$sm ago", "render_stats_data_hours_ago": "%1$sh ago", "render_stats_data_connections_short": "%1$s conn", "render_stats_data_messages_in_out": "%1$s in / %2$s out", "render_stats_data_active_sessions": "Active sessions", "render_stats_data_total_sessions": "Total sessions", "render_stats_data_avg_duration": "Avg duration", "render_stats_data_avg_prompts_per_session": "Avg prompts/session", "render_stats_data_endpoint": "Endpoint", "render_stats_data_connections": "Connections", "render_stats_data_requests_in": "Requests in", "render_stats_data_responses_out": "Responses out", "render_stats_data_data_in": "Data in", "render_stats_data_data_out": "Data out", "render_stats_data_errors": "Errors", "render_stats_data_last_activity": "Last activity", "render_stats_data_inactive": "Inactive:", "render_stats_data_live_updates": "Live — updates every 5s", "render_stats_data_copied": "copied!", "render_observer_view_memory_browser": "Memory Browser", "render_observer_view_memory_scopes": "Memory Scopes", "render_observer_view_memory_maintenance": "Memory Maintenance", "render_observer_view_scheduled_events": "Scheduled Events", "render_observer_view_global_cooldown": "Global Cooldown", "render_observer_view_session_analytics": "Session Analytics", "render_observer_view_audit_log": "Audit Log", "render_observer_view_knowledge_graph": "Knowledge Graph", "render_observer_view_daemon_log": "Daemon Log", "render_observer_view_ebpf_per_process_net": "eBPF (per-process net)", "render_observer_view_installed_plugins": "Installed plugins", "render_observer_view_federated_peers": "Federated peers", "render_observer_view_cluster_nodes": "Cluster nodes", "render_observer_view_mcp_channel_bridge": "MCP channel bridge", "render_observer_view_help": "help", "render_observer_view_channel_bridge_diagnostics": "Channel bridge diagnostics", "render_observer_view_refresh": "refresh", "render_observer_view_communication_backends": "Communication backends", "render_observer_view_search_memories": "Search memories…", "render_observer_view_all_roles": "All roles", "render_observer_view_role_session": "Session", "render_observer_view_role_learning": "Learning", "render_observer_view_role_chunks": "Chunks", "render_observer_view_all_time": "All time", "render_observer_view_last_7_days": "Last 7 days", "render_observer_view_last_30_days": "Last 30 days", "render_observer_view_last_90_days": "Last 90 days", "render_observer_view_search": "Search", "render_observer_view_list": "List", "render_observer_view_export": "Export", "render_observer_view_download_json_backup": "Download JSON backup", "render_observer_view_recall_walks_every_scope": "Recall walks every scope layer top-down and merges the hits — the dropdown below isn't a recall filter, it's the default target when you promote an entry. See <a href=\"/diagrams.html#docs/memory.md\" target=\"_blank\" rel=\"noopener\">docs/memory.md</a> for the full model.", "render_observer_view_loading_inventory": "Loading inventory…", "render_observer_view_persona": "persona", "render_observer_view_project_dir": "project dir", "render_observer_view_similarity_stale_eviction": "Similarity-stale eviction", "render_observer_view_eviction_description": "Drops rows that never surface in any search and are older than the cutoff. Manual + pinned rows exempt.", "render_observer_view_days": "days", "render_observer_view_dry_run": "Dry-run", "render_observer_view_apply": "Apply", "render_observer_view_delete_eviction_candidates": "Actually delete eviction candidates", "render_observer_view_spellcheck": "Spellcheck", "render_observer_view_spellcheck_description": "Conservative Levenshtein-based suggestions on text. Never rewrites — preview only.", "render_observer_view_paste_text_to_check": "Paste text to check…", "render_observer_view_run_spellcheck": "Run spellcheck", "render_observer_view_extract_facts": "Extract facts", "render_observer_view_extract_description": "Heuristic schema-free SVO triple extraction. Useful for KG pre-population.", "render_observer_view_paste_text_to_extract": "Paste text to extract triples from…", "render_observer_view_extract_triples": "Extract triples", "render_observer_view_schema_version": "Schema version", "render_observer_view_schema_description": "Highest schema_version row applied to the active memory backend.", "render_observer_view_check_schema": "Check schema", "render_observer_view_newest": "Newest", "render_observer_view_older": "Older", "load_observer_peers_all": "All", "load_observer_peers_agents": "Agents", "load_observer_peers_standalone": "Standalone", "load_observer_peers_cluster": "Cluster", "load_observer_peers_cross_host_tip": "local + every peer with cross-peer caller attribution", "load_observer_peers_cross_host_view": "Cross-host view", "load_observer_peers_deploy_hint": "deploy <code>datawatch-stats --datawatch &lt;url&gt; --name &lt;peer&gt;</code> on a remote host, or spawn an autonomous worker (it auto-peers). %1$s", "load_observer_peers_docs": "docs", "load_observer_peers_no_peers_match": "no peers match the \"%1$s\" filter", "load_observer_peers_never_pushed": "never pushed", "load_observer_peers_last_push": "last push %1$s", "load_observer_peers_shape_agent": "agent", "load_observer_peers_shape_standalone": "standalone", "load_observer_peers_shape_cluster": "cluster", "load_observer_peers_shape_unknown": "shape %1$s", "load_observer_peers_last_snapshot": "Last snapshot", "load_observer_peers_remove_peer_tip": "Remove peer (rotates token; peer auto-re-registers)", "load_observer_peers_primary": "(primary %1$s)", "load_observer_peers_primary_shape": "(primary %1$s; shape %2$s)", "load_observer_peers_observers_one": "%1$s observer", "load_observer_peers_observers_other": "%1$s observers", "load_observer_peers_primaries_one": "%1$s primary", "load_observer_peers_primaries_other": "%1$s primaries", "load_observer_peers_registry_off": "peer registry off", "load_observer_peers_registry_unavailable": "peer registry unavailable", "load_observer_peers_enable_hint": "enable with <code>observer.peers.allow_register: true</code>"};
const REUSED_KEYS = ["stats_not_available", "stats_row_memory", "stats_row_download", "stats_row_upload", "stats_row_goroutines", "stats_row_open_fds", "stats_row_uptime", "stats_row_http", "stats_row_https", "stats_row_mcp_sse", "stats_row_tmux", "stats_row_version", "stats_row_hooks", "stats_row_tokens_saved", "stats_row_avg_savings", "stats_row_commands", "stats_label_enabled", "stats_label_disabled", "stats_label_online", "stats_label_offline", "stats_row_status", "stats_row_total", "stats_row_manual", "stats_row_sessions", "stats_row_learnings", "stats_row_db_size", "stats_row_host", "stats_row_models", "stats_row_disk_used", "stats_row_running", "stats_row_vram_used", "stats_section_system", "memory_recall", "obs_peer_no_peers", "obs_backend_health", "obs_certificates", "obs_envelopes", "obs_peer_resources", "obs_add_memory", "obs_add_memory_placeholder", "obs_add_memory_tags_placeholder", "ebpf_network_traffic", "monitor_section_observer_peers", "peer_group_by_node", "peer_group_by_node_tip", "peer_group_unbound", "observer_attached_to", "observer_free", "observer_free_tooltip"];
const SAME_AS_ENGLISH = {"render_stats_data_swap": {"langs": ["de", "es", "fr"], "reason": "Swap is the name of the operating-system feature in every language of the app"}, "render_stats_data_gpu_name": {"langs": ["de", "es", "fr", "ja"], "reason": "the technical word GPU plus a placeholder"}, "render_stats_data_gpu_vram": {"langs": ["ja"], "reason": "the technical word VRAM"}, "render_stats_data_tmux_sessions": {"langs": ["fr"], "reason": "French uses the same word session"}, "render_stats_data_upgrade": {"langs": ["de"], "reason": "German uses the loan word Upgrade"}, "render_stats_data_backend": {"langs": ["de", "es", "fr"], "reason": "Backend is the loan word used by the existing bundles"}, "render_stats_data_embedder": {"langs": ["de", "es", "fr"], "reason": "Embedder is a technical term"}, "render_stats_data_band": {"langs": ["de"], "reason": "Band is also the German word"}, "render_stats_data_session_backend": {"langs": ["de", "es"], "reason": "the loan word Backend and a placeholder"}, "render_stats_data_session_pid": {"langs": ["de", "es", "ja"], "reason": "the abbreviation PID and a placeholder"}, "render_stats_data_session_cpu": {"langs": ["de", "es", "ja"], "reason": "the abbreviation CPU, a placeholder and a percent sign"}, "render_observer_view_role_session": {"langs": ["fr"], "reason": "French uses the same word Session"}, "render_observer_view_role_chunks": {"langs": ["de"], "reason": "Chunks is a technical term"}, "render_observer_view_persona": {"langs": ["es", "fr"], "reason": "persona is the same word in Spanish and French"}, "load_observer_peers_agents": {"langs": ["fr"], "reason": "French uses the same word Agents"}, "load_observer_peers_cluster": {"langs": ["de", "fr"], "reason": "Cluster is the same word in German and French"}, "load_observer_peers_docs": {"langs": ["fr"], "reason": "docs is the abbreviation used in French"}, "load_observer_peers_shape_agent": {"langs": ["fr"], "reason": "French uses the same word agent"}, "load_observer_peers_shape_cluster": {"langs": ["fr"], "reason": "cluster is the same word in French"}};

const placeholders = (s) => (String(s).match(/%\d+\$[sd]/g) || []).sort();

function loadApp(bundleObj) {
  const sandbox = buildSandbox();
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  vm.runInContext('window._i18n = ' + JSON.stringify({ bundle: bundleObj, fallback: bundleObj }) + ';', sandbox);
  sandbox.scrollTo = () => {};
  return sandbox;
}
const run = (sb, code) => vm.runInContext(code, sb);
const settle = async () => { for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r)); };
const MARK = (k) => '\u27e6' + k + '\u27e7';
const pseudoBundle = () => {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) out[k] = MARK(k) + placeholders(en[k]).map(p => ' ' + p).join('');
  return out;
};
const bare = (html) => html.replace(/\u27e6[^\u27e7]*\u27e7/g, '').replace(/<!--[\s\S]*?-->/g, '');
const englishLeft = (left, english) => (/\s/.test(english.trim()) ? left.includes(english) : left.includes('>' + english + '<') || left.includes('"' + english + '"'));
const keysOf = (prefix) => Object.keys(NEW_ENGLISH).filter(k => k.startsWith(prefix));

const NOW_S = () => Math.floor(Date.now() / 1000);
const BASE_STATS = () => ({
  timestamp: Date.now(), cpu_load_avg_1: 1.5, cpu_cores: 4, mem_used: 1e9, mem_total: 2e9, disk_used: 1e9, disk_total: 4e9,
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
    { name: 'c2', enabled: true, type: 'infra', connections: 3, endpoint: 'ep', msg_recv: 1, msg_sent: 2, last_active: NOW_S() - 30, errors: 1 },
    { name: 'c3', enabled: true, type: 'messaging', msg_recv: 1, msg_sent: 2, last_active: NOW_S() - 600 },
    { name: 'c5', enabled: true, type: 'messaging', msg_recv: 1, msg_sent: 2, last_active: NOW_S() - 7300 },
    { name: 'c4', enabled: false, type: 'llm' },
  ],
});
function statsVariants(sb) {
  run(sb, "_expandedSessions.add('s1'); _expandedSessions.add('s2'); ['c1','c2','c3','c5'].forEach(c => _expandedChannels.add(c));");
  const variants = [
    {},
    { ebpf_active: true, rtk_update_available: false, rtk_hooks_active: false, memory_encrypted: false },
    { ebpf_enabled: false },
    { ebpf_message: '' },
    { memory_enabled: false, ollama_stats: { available: false, error: '' }, supervisor_watch_mode: '', supervisor_loop_jobs: 0, burn_guard_state: '', trace_enabled: false, gpu_name: '', gpu_error: 'probe boom' },
  ];
  let html = '';
  for (const v of variants) {
    const el = makeStubElement();
    el.closest = () => null;
    sb.__el = el;
    sb.__data = Object.assign(BASE_STATS(), v);
    run(sb, 'renderStatsData(__el, __data)');
    html += el.innerHTML;
  }
  return html;
}

function observerView(bundleObj) {
  const sb = loadApp(bundleObj);
  const view = makeStubElement();
  sb.document.getElementById = (id) => (id === 'view' ? view : makeStubElement());
  run(sb, "['loadSystemStatsGrid','loadStatsPanel','listMemories','loadMemoryScopeInventory','loadSchedulesList','loadCooldownStatus','loadAnalyticsPanel','loadAuditPanel','loadKgPanel','renderObserverPeersCard','loadCommBackendsStatus'].forEach(n => { globalThis[n] = () => {}; }); renderObserverView();");
  return view.innerHTML;
}

const PEERS = () => ([
  { name: 'p1', shape: 'A', version: '1', last_push_at: new Date(Date.now() - 5000).toISOString() },
  { name: 'p2', shape: 'B', last_push_at: new Date(Date.now() - 600000).toISOString() },
  { name: 'p3', shape: 'C' },
  { name: 'p4', shape: 'Z', last_push_at: new Date(Date.now() - 30000).toISOString() },
]);
const META = () => ({
  by_node: {
    n1: { observer_count: 1, primary_count: 2, observers: [{ peer: 'p1', primary: 'n1', shape: 'A' }] },
    n2: { observer_count: 2, primary_count: 1, observers: [{ peer: 'p2', primary: 'n2' }, { peer: 'p4', primary: 'n2' }] },
  },
  unbound: [{ peer: 'p3', primary: 'x' }],
});
async function peersHtml(bundleObj, opts) {
  const sb = loadApp(bundleObj);
  const list = makeStubElement();
  sb.document.getElementById = (id) => (id === 'observerPeersList' ? list : makeStubElement());
  opts = opts || {};
  sb.__opts = opts;
  sb.__peers = opts.peers === undefined ? PEERS() : opts.peers;
  sb.__meta = META();
  run(sb, "localStorage.setItem('cs_peer_filter', __opts.filter || 'all'); localStorage.setItem('cs_peer_group_by_node', __opts.group ? '1' : '0');" +
    "apiFetch = (u) => { if (u.indexOf('/api/observer/peers') === 0 && __opts.failPeers) return Promise.reject(new Error('down')); if (u.indexOf('/api/observer/peers') === 0 && __opts.throwStatus) return Promise.resolve({ get peers() { throw Object.assign(new Error('x'), { status: __opts.throwStatus }); } }); if (u.indexOf('/api/observer/peers') === 0) return Promise.resolve({ peers: __peers }); if (u.indexOf('/api/compute/nodes') === 0) return Promise.resolve({ nodes: [{ name: 'node1', observer_peer: 'p1' }] }); if (u.indexOf('/api/federation/meta-peers') === 0) return Promise.resolve(__meta); return Promise.resolve({}); };" +
    "loadObserverPeers();");
  await settle();
  return list.innerHTML;
}
async function allPeersHtml(bundleObj) {
  let html = '';
  html += await peersHtml(bundleObj, {});
  html += await peersHtml(bundleObj, { group: true });
  html += await peersHtml(bundleObj, { peers: [] });
  html += await peersHtml(bundleObj, { filter: 'A', peers: [{ name: 'q', shape: 'B' }] });
  html += await peersHtml(bundleObj, { throwStatus: 503 });
  html += await peersHtml(bundleObj, { throwStatus: 500 });
  return html;
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key of the card is in all five bundles with the same placeholders, the old English, and a real translation', () => {
  const b = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const k of Object.keys(NEW_ENGLISH)) assert.equal(b.en[k], NEW_ENGLISH[k], 'English value of ' + k);
  for (const k of [...Object.keys(NEW_ENGLISH), ...REUSED_KEYS]) {
    for (const l of LANGS) assert.equal(typeof b[l][k], 'string', l + ' lacks ' + k);
    for (const l of LANGS.slice(1)) {
      assert.deepEqual(placeholders(b[l][k]), placeholders(b.en[k]), 'placeholders of ' + k + ' in ' + l);
      if (b[l][k] === b.en[k] && Object.prototype.hasOwnProperty.call(NEW_ENGLISH, k)) {
        const allow = SAME_AS_ENGLISH[k];
        assert.ok(allow && allow.langs.includes(l) && allow.reason, k + ' in ' + l + ' is the English text');
      }
    }
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the allow-list holds only keys whose value really is the same', () => {
  const b = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const [k, a] of Object.entries(SAME_AS_ENGLISH)) for (const l of a.langs) assert.equal(b[l][k], b.en[k], k + ' ' + l);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('renderStatsData draws a marker for every key of its card and none of the old English', () => {
  const sb = loadApp(pseudoBundle());
  const html = statsVariants(sb);
  for (const k of keysOf('render_stats_data_').filter(k => k !== 'render_stats_data_copied')) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  for (const k of ['stats_row_memory', 'stats_row_download', 'stats_row_upload', 'stats_row_http', 'stats_row_https', 'stats_row_tmux', 'stats_row_version', 'stats_row_hooks', 'stats_label_enabled', 'stats_label_online', 'stats_label_offline', 'stats_row_status', 'stats_row_total', 'stats_row_vram_used', 'stats_gpu_error_title', 'stats_daemon', 'stats_worker_questions_raised', 'stats_supervisor_watch_band_high', 'stats_supervisor_watch_band_row']) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  const left = bare(html);
  for (const k of keysOf('render_stats_data_').filter(k => k !== 'render_stats_data_copied')) {
    const english = NEW_ENGLISH[k].replace(/%\d+\$[sd]/g, '');
    if (english.trim().length > 4) assert.ok(!englishLeft(left, english), 'English left for ' + k + ': ' + english);
  }
  for (const english of ['CPU Load', 'Network (', 'Download', 'Upload', 'Goroutines', 'Hostname', 'Episodic Memory', 'Ollama Server', 'Quality Gates', 'Supervisor watch', 'Burn guard', 'Tracing', 'Chat Channels', 'LLM Backends', 'GPU probe failed', 'Stats not available', 'Quality gate invalid', 'Search Usage', 'Raised', 'Mode<', 'Open findings', 'Retries used', 'Climbs']) assert.ok(!left.includes(english), 'English left: ' + english);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('renderStatsData with the real English bundle draws the old English texts unchanged', () => {
  const sb = loadApp(bundle('en'));
  const html = statsVariants(sb);
  for (const text of ['>CPU Load<', '1.50 / 4 cores', '>Disk<', '>Swap<', '>GPU gpuX<', '>GPU VRAM<', 'Network (datawatch)', 'Network (system)', '\u2193 Download', '\u2191 Upload', '>2 sessions <span', '(1 orphan)',
    'title="Click to copy upgrade command"', '>Upgrade: <code', 'title="Click to copy"', '>active<', '>inactive<', '>Backend<', '>Embedder<', '>Encryption<', '>encrypted<', '>plaintext<',
    '>Runs<', '>Pass<', '>Regressions<', 'Band urgent', '</span> of 10 max', '>eBPF Degraded<', '\u25cf eBPF active \u2014 per-session network tracking', 'eBPF enabled but not active',
    '>Backend: bk', ' \u00b7 PID: 42', '>Memory: 2 MB', ' \u00b7 CPU: 3%', 'Network: \u2193 ', 'Network: eBPF tracking (no data yet)', 'Network: enable eBPF for per-session tracking', '5 sessions in store',
    '30s ago', '10m ago', '2h ago', '3 conn<', '1 in / 2 out<', '>Active sessions<', '>Total sessions<', '>Avg duration<', '>Avg prompts/session<', '>Endpoint<', '>Connections<', '>Requests in<', '>Responses out<', '>Data in<', '>Data out<', '>Errors<', '>Last activity<',
    'Inactive: </span>', '\u25cf Live \u2014 updates every 5s</div>', '>enabled<', '>online<']) {
    assert.ok(html.includes(text), 'English text changed or missing: ' + text);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a band the daemon names without a key reads Band plus its name, a known band reads its own label', () => {
  const sb = loadApp(bundle('en'));
  const html = statsVariants(sb);
  assert.ok(html.includes('>Band urgent<'), html);
  assert.ok(html.includes('>Band high (priority 80 or more)<'), html);
  assert.ok(html.includes('>1 waiting (oldest 2 min, 0 stalled)<'), html);
  const sbDe = loadApp(bundle('de'));
  assert.ok(statsVariants(sbDe).includes('1 wartend (\u00e4lteste 2 Min., 0 festgefahren)'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with an empty bundle value the removed English fallbacks do not come back', () => {
  const empty = {};
  for (const k of Object.keys(bundle('en'))) empty[k] = '';
  const sb = loadApp(empty);
  const html = statsVariants(sb);
  for (const english of ['GPU probe failed', 'Daemon', 'Hostname', 'Infrastructure', 'Version', 'RTK Token Savings', 'Episodic Memory', 'Ollama Server', 'Search Usage', 'Quality gate invalid', 'Quality Gates', 'Worker Questions', 'Raised', 'Supervisor watch', 'Supervisor loop', 'Burn guard', 'Tracing', 'Session Statistics', 'Sessions', 'Chat Channels', 'LLM Backends', 'offline', 'On', 'Off']) assert.ok(!englishLeft(html, english), 'fallback English came back: ' + english);
  const el = makeStubElement();
  sb.__el = el;
  run(sb, 'renderStatsData(__el, null)');
  assert.ok(!el.innerHTML.includes('Stats not available.'), el.innerHTML);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the copy-badge click shows the copied word for a moment, in the language of the bundle', async () => {
  for (const [l, word] of [['en', 'copied!'], ['de', 'kopiert!']]) {
    const sb = loadApp(bundle(l));
    const el = makeStubElement();
    el.closest = () => null;
    const handlers = [];
    el.querySelectorAll = () => [{ dataset: { cmd: 'curl x' }, textContent: 'orig', addEventListener: (ev, fn) => handlers.push(fn) }];
    sb.__el = el;
    sb.__data = BASE_STATS();
    run(sb, 'renderStatsData(__el, __data)');
    assert.equal(handlers.length, 1);
    const node = { dataset: { cmd: 'curl x' }, textContent: 'orig' };
    handlers[0].call(node);
    await settle();
    assert.equal(node.textContent, word);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('renderObserverView draws a marker for every key of its view and none of the old English', () => {
  const html = observerView(pseudoBundle());
  for (const k of keysOf('render_observer_view_')) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  for (const k of ['stats_section_system', 'stats_row_manual', 'memory_recall', 'ebpf_network_traffic', 'obs_backend_health', 'obs_certificates', 'obs_envelopes', 'obs_peer_resources', 'obs_add_memory', 'obs_add_memory_placeholder', 'obs_add_memory_tags_placeholder', 'monitor_section_observer_peers']) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  const left = bare(html);
  for (const k of keysOf('render_observer_view_')) assert.ok(!englishLeft(left, NEW_ENGLISH[k]), 'English left for ' + k);
  for (const english of ['System Statistics', 'Network Traffic', 'Backend Health', 'Certificates', 'Add a memory', 'Federated Peers', 'Tags (comma']) assert.ok(!left.includes(english), 'English left: ' + english);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('renderObserverView with the real English bundle draws the old English texts unchanged', () => {
  const html = observerView(bundle('en'));
  for (const text of ['System Statistics', 'Memory Browser', 'Memory Scopes', 'Memory Maintenance', 'Scheduled Events', 'Global Cooldown', 'Session Analytics', 'Audit Log', 'Knowledge Graph', 'Daemon Log', 'Federated Peers',
    '>eBPF (per-process net)</div>', '>Installed plugins</div>', '<span>Federated peers</span>', '<span>Cluster nodes</span>', '<span>MCP channel bridge</span>', '>help</a>', '<span>Channel bridge diagnostics</span>', '>refresh</button>', '>Communication backends</div>',
    'placeholder="Search memories\u2026"', '<option value="">All roles</option>', '<option value="manual">Manual</option>', '<option value="session">Session</option>', '<option value="learning">Learning</option>', '<option value="output_chunk">Chunks</option>',
    '<option value="">All time</option>', '<option value="7">Last 7 days</option>', '>Search</button>', '>List</button>', 'title="Download JSON backup">Export</button>',
    'Recall walks every scope layer top-down and merges the hits \u2014 the dropdown below isn\'t a recall filter, it\'s the default target when you promote an entry. See <a href="/diagrams.html#docs/memory.md" target="_blank" rel="noopener">docs/memory.md</a> for the full model.',
    'Loading inventory\u2026', 'placeholder="persona"', 'placeholder="project dir"', '>Recall</button>', 'Similarity-stale eviction <span', 'Drops rows that never surface in any search and are older than the cutoff. Manual + pinned rows exempt.',
    'placeholder="days"', '>Dry-run</button>', 'title="Actually delete eviction candidates">Apply</button>', 'Spellcheck <span', 'Conservative Levenshtein-based suggestions on text. Never rewrites \u2014 preview only.', 'placeholder="Paste text to check\u2026"', '>Run spellcheck</button>',
    'Extract facts <span', 'Heuristic schema-free SVO triple extraction. Useful for KG pre-population.', 'placeholder="Paste text to extract triples from\u2026"', '>Extract triples</button>', 'Schema version <span', 'Highest schema_version row applied to the active memory backend.', '>Check schema</button>', '>Newest</button>', '>Older</button>']) {
    assert.ok(html.includes(text), 'English text changed or missing: ' + text);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('loadObserverPeers draws a marker for every key of its list and none of the old English', async () => {
  const html = await allPeersHtml(pseudoBundle());
  for (const k of keysOf('load_observer_peers_')) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  for (const k of ['obs_peer_no_peers', 'peer_group_by_node', 'peer_group_by_node_tip', 'observer_attached_to', 'observer_free', 'observer_free_tooltip', 'peer_group_unbound', 'observer_peer_stale']) assert.ok(html.includes(MARK(k)), k + ' not drawn');
  for (const k of keysOf('load_observer_peers_').filter(k => !/_one$|_other$/.test(k))) {
    const english = NEW_ENGLISH[k].replace(/%\d+\$[sd]/g, '');
    if (english.trim().length > 4 && !/^<|^\(/.test(english)) assert.ok(!englishLeft(bare(html), english), 'English left for ' + k);
  }
  for (const english of ['no peers registered', 'Group by ComputeNode', 'Unbound peers', 'never pushed', 'last push', 'Cross-host view', 'peer registry', 'attached to ComputeNode', 'Last snapshot', 'Remove peer', '>Agents<', '>Standalone<']) assert.ok(!bare(html).includes(english), 'English left: ' + english);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('loadObserverPeers with the real English bundle draws the old English texts unchanged', async () => {
  const html = await allPeersHtml(bundle('en'));
  for (const text of ['All (4)', 'Agents (1)', 'Standalone (1)', 'Cluster (1)', 'title="local + every peer with cross-peer caller attribution"', '\u2194 Cross-host view', 'title="Group peers by their bound ComputeNode"', 'Group by ComputeNode',
    '<span style="opacity:0.7;">no peers registered</span> &middot; ', 'deploy <code>datawatch-stats --datawatch &lt;url&gt; --name &lt;peer&gt;</code> on a remote host, or spawn an autonomous worker (it auto-peers). <a href="/docs/api/observer-peers.md" style="color:var(--accent);">docs</a></span>',
    'no peers match the "A" filter', 'last push 5s ago', 'never pushed', '>agent<', '>standalone<', '>cluster<', '>shape Z<', 'title="Last snapshot"', 'title="Remove peer (rotates token; peer auto-re-registers)"', 'title="attached to ComputeNode"', 'title="no ComputeNode bound to this peer"', '>free<',
    '(primary n1; shape A)', '(primary n2)', '1 observer \u00b7 2 primaries', '2 observers \u00b7 1 primary', 'Unbound peers (no ComputeNode)', 'peer registry off', 'peer registry unavailable', 'enable with <code>observer.peers.allow_register: true</code>']) {
    assert.ok(html.includes(text), 'English text changed or missing: ' + text);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the real German bundle fills text nodes, attributes and arguments in the right order', async () => {
  const sb = loadApp(bundle('de'));
  const html = statsVariants(sb);
  for (const text of ['>CPU-Last<', '1.50 / 4 Kerne', '>Festplatte<', 'Netzwerk (datawatch)', '(1 verwaist)', 'title="Zum Kopieren klicken"', '>Verschl\u00fcsselung<', '>Backend: bk', 'Netzwerk: \u2193 1 B \u2191 2 B'.slice(0, 11), '5 Sitzungen im Speicher', 'vor 30 s', 'vor 10 Min.', 'vor 2 Std.', '3 Verb.', '1 ein / 2 aus', 'von max. 5'.slice(0, 7)]) {
    assert.ok(html.includes(text), 'German text missing: ' + text);
  }
  const peers = await allPeersHtml(bundle('de'));
  for (const text of ['Alle (4)', 'title="Letzter Snapshot"', 'Hostübergreifende Ansicht', 'keine Peers passen zum Filter \u201eA\u201c', '(prim\u00e4r n1; Form A)', 'letzte \u00dcbermittlung 5s ago', 'Peer-Registry aus']) assert.ok(peers.includes(text), 'German text missing: ' + text);
  for (const l of LANGS) {
    const out = loadApp(bundle(l)).window.t('load_observer_peers_primary_shape', ['a1', 'a2']);
    assert.ok(out.includes('a1') && out.includes('a2') && !/%\d\$/.test(out), l + ': ' + out);
    if (l === 'en') assert.ok(out.indexOf('a1') < out.indexOf('a2'));
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('an observer count of one reads singular and two or more read plural, for observers and primaries', async () => {
  const html = await peersHtml(bundle('en'), { group: true });
  assert.ok(html.includes('1 observer \u00b7 2 primaries<'), html);
  assert.ok(html.includes('2 observers \u00b7 1 primary<'), html);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a peer registry that answers 503 reads off and any other failure reads unavailable', async () => {
  const off = await peersHtml(bundle('en'), { throwStatus: 503 });
  const unavailable = await peersHtml(bundle('en'), { throwStatus: 500 });
  assert.ok(off.includes('>peer registry off<') && !off.includes('unavailable'), off);
  assert.ok(unavailable.includes('>peer registry unavailable<') && !unavailable.includes('registry off'), unavailable);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the network label, the hooks word and the memory words follow the state the daemon reports', () => {
  const one = (over) => {
    const sb = loadApp(bundle('en'));
    const el = makeStubElement();
    el.closest = () => null;
    sb.__el = el;
    sb.__data = Object.assign(BASE_STATS(), over);
    run(sb, 'renderStatsData(__el, __data)');
    return el.innerHTML;
  };
  const sys = one({ ebpf_active: false });
  assert.ok(sys.includes('Network (system)') && !sys.includes('Network (datawatch)'));
  const dw = one({ ebpf_active: true });
  assert.ok(dw.includes('Network (datawatch)') && !dw.includes('Network (system)'));
  assert.ok(one({ rtk_hooks_active: true }).includes('>active</span>') && !one({ rtk_hooks_active: true }).includes('>inactive</span>'));
  assert.ok(one({ rtk_hooks_active: false }).includes('>inactive</span>'));
  assert.ok(one({ memory_encrypted: true }).includes('>encrypted</span>') && !one({ memory_encrypted: true }).includes('plaintext'));
  assert.ok(one({ memory_encrypted: false }).includes('>plaintext</span>') && !one({ memory_encrypted: false }).includes('encrypted</span>'));
  assert.ok(one({ memory_enabled: true }).includes('>enabled</span>') && one({ memory_enabled: false }).includes('>disabled</span>'));
  assert.ok(one({ ollama_stats: { available: false, error: '' } }).includes('>offline</div>') && one({ ollama_stats: { available: false, error: 'boom' } }).includes('>boom</div>'));
  assert.ok(one({ ebpf_enabled: true, ebpf_active: false, ebpf_message: '' }).includes('eBPF enabled but not active') && one({ ebpf_enabled: true, ebpf_active: false, ebpf_message: 'kernel too old' }).includes('kernel too old'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a federated peer row names its shape in the language of the bundle, a bound node and a free peer differ, and a bucket shows its shape only when it has one', async () => {
  const html = await peersHtml(bundle('en'), { group: true });
  assert.ok(html.includes('(primary n1; shape A)') && html.includes('(primary n2)') && !html.includes('(primary n2; shape'), html);
  const flat = await peersHtml(bundle('en'), {});
  assert.ok(flat.includes('title="attached to ComputeNode"') && flat.includes('>free<'), flat);
  assert.ok(flat.includes('>shape Z<') && flat.includes('>agent<') && flat.includes('last push 5s ago') && flat.includes('>never pushed<'), flat);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a failed peers fetch on the local daemon shows the empty-state word of the bundle, and the stats card without a timestamp shows the unavailable word', async () => {
  const html = await peersHtml(pseudoBundle(), { failPeers: true });
  assert.ok(html.includes('<span style="opacity:0.85;">' + MARK('obs_peer_no_peers') + '</span>'), html);
  const en = await peersHtml(bundle('en'), { failPeers: true });
  assert.ok(en.includes('<span style="opacity:0.85;">no peers registered</span>'), en);
  const sb = loadApp(bundle('en'));
  const el = makeStubElement();
  sb.__el = el;
  run(sb, 'renderStatsData(__el, {})');
  assert.ok(el.innerHTML.includes('Stats not available.'), el.innerHTML);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the memory bar and the memory and ollama status rows take their words from the bundle', () => {
  const sb = loadApp(pseudoBundle());
  const el = makeStubElement();
  el.closest = () => null;
  sb.__el = el;
  sb.__data = BASE_STATS();
  run(sb, 'renderStatsData(__el, __data)');
  assert.ok(el.innerHTML.includes('<span class="stat-label">' + MARK('stats_row_memory') + '</span>'), 'the memory bar label');
  assert.equal(el.innerHTML.split(MARK('stats_row_status')).length - 1, 2, 'a status row in the memory card and one in the ollama card');
  const de = loadApp(bundle('de'));
  de.__el = el;
  de.__data = BASE_STATS();
  run(de, 'renderStatsData(__el, __data)');
  assert.ok(el.innerHTML.includes('<span class="stat-label">Speicher</span>'), 'the memory bar label in German');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('only the rows that name a fault are tinted, and a zero never is', () => {
  const sb = loadApp(bundle('en'));
  const el = makeStubElement();
  el.closest = () => null;
  sb.__el = el;
  sb.__data = Object.assign(BASE_STATS(), {
    worker_questions_raised: 1, worker_questions_refused: 2,
    supervisor_watch_findings_open: 3, supervisor_watch_findings_would_alert: 0, supervisor_watch_findings_alerted: 1,
    supervisor_loop_runs: 5, supervisor_loop_runs_escalated: 0, supervisor_loop_runs_error: 1,
    burn_guard_climbs: 4, burn_guard_errors: 1, burn_guard_over_by_points: 0,
    trace_events: 7, trace_append_errors_total: 2,
  });
  run(sb, 'renderStatsData(__el, __data)');
  const row = (label, value, color) => '>' + label + '</span><span style="color:' + color + ';">' + value + '</span>';
  const html = el.innerHTML;
  for (const [label, value, color] of [
    ['Raised', 1, 'var(--text)'], ['Refused', 2, 'var(--warning)'],
    ['Open findings', 3, 'var(--text)'], ['Would alert', 0, 'var(--text)'], ['Alerted', 1, 'var(--warning)'],
    ['Runs stored', 5, 'var(--text)'], ['Escalated', 0, 'var(--text)'], ['Error', 1, 'var(--warning)'],
    ['Climbs', 4, 'var(--text)'], ['Errors', 1, 'var(--warning)'], ['Over by (points)', 0, 'var(--text)'],
    ['Stored events', 7, 'var(--text)'], ['Failed writes', 2, 'var(--warning)'],
  ]) assert.ok(html.includes(row(label, value, color)), label + ' ' + value + ' ' + color);
  sb.__data = Object.assign(BASE_STATS(), { burn_guard_over_by_points: 1.5, supervisor_watch_findings_would_alert: 2, supervisor_loop_runs_escalated: 1 });
  run(sb, 'renderStatsData(__el, __data)');
  for (const [label, value] of [['Over by (points)', 1.5], ['Would alert', 2], ['Escalated', 1]]) assert.ok(el.innerHTML.includes(row(label, value, 'var(--warning)')), label);
  assert.ok(el.innerHTML.includes(row('Failed writes', 0, 'var(--text)')), 'a zero write-error count is not tinted');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with an empty bundle value the observer view and the peers list show nothing instead of the removed English', async () => {
  const empty = {};
  for (const k of Object.keys(bundle('en'))) empty[k] = '';
  const view = observerView(empty);
  for (const english of ['Network Traffic', 'Backend Health', 'Certificates', 'Envelopes', 'Peer Resources', 'Add a memory\u2026', 'Add', 'Tags (comma-separated, optional)', 'Federated Peers']) assert.ok(!englishLeft(bare(view), english), 'fallback English came back: ' + english);
  const peers = await allPeersHtml(empty);
  for (const english of ['Group peers by their bound ComputeNode', 'Group by ComputeNode', 'attached to ComputeNode', 'no ComputeNode bound to this peer', 'free', 'Unbound peers (no ComputeNode)', 'no peers registered']) assert.ok(!englishLeft(peers, english), 'fallback English came back: ' + english);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a translation that holds markup is shown as text in the peer age label and the pill labels', async () => {
  const b = bundle('en');
  b.load_observer_peers_never_pushed = '<b>never</b>';
  b.load_observer_peers_agents = '<i>agents</i>';
  const html = await peersHtml(b, {});
  assert.ok(html.includes('&lt;b&gt;never&lt;/b&gt;') && !html.includes('<b>never</b>'), html);
  assert.ok(html.includes('&lt;i&gt;agents&lt;/i&gt;') && !html.includes('<i>agents</i>'), html);
});
