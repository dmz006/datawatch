# datawatch Master Test Cookbook

**How to update**: Run `bash scripts/run-tests.sh` from the repo root. The runner is now self-contained — it creates a working directory outside the repo (`../datawatch-<id>/`), sources every `scripts/test-stories/TS-NNN.sh` in order, writes evidence under `../datawatch-<id>/evidence/`, deletes the dir on success (kept on failure), and prints a results summary. Commit changes by editing this file directly — there is no longer an automatic sync-back step.

**No setup required.** The test runner manages its own working dir.
- Runner: `scripts/run-tests.sh` (in this repo, self-contained)
- Story implementations: `scripts/test-stories/TS-NNN.sh` (in this repo, one file per story)
- Shared helpers: `scripts/test-stories/lib.sh` (env, `api`, `save_evidence`, `assert_json`, `ok`/`ko`/`skip`, fixtures)
- Working dir: `../datawatch-<id>/` — auto-created per run, auto-deleted on success
- Data dir: `../datawatch-<id>/.datawatch-test-<pid>/` — unique per invocation (hash = shell PID)
- Evidence: `../datawatch-<id>/evidence/TS-NNN/` — kept when a story fails
- Canonical docs (this file + `v7.0.0/plan.md` + `v7.0.0/cookbook.md`): `docs/testing/` (commit directly)

**Adding / editing a story**
1. Edit or create `scripts/test-stories/TS-NNN.sh` (see `lib.sh` for available helpers).
2. The script must set `RESULT=pass|fail|skip` before returning.
3. Add or update the row in this cookbook so the catalog stays in sync.
4. Run `bash scripts/run-tests.sh --story=TS-NNN` to validate locally.

**Parallel run isolation**: Each invocation automatically gets a unique `TEST_RUN_HASH` (from `$$`) so data dirs don't collide. For full port isolation between parallel runs, set `TEST_PORT_OFFSET=<N>` (shifts all daemon ports by N) or override `TEST_BASE`/`TEST_TLS` directly:
```bash
# Two parallel runs on different port sets:
TEST_PORT_OFFSET=0 bash run-tests.sh  &  # ports 18080/18443/18081/18433
TEST_PORT_OFFSET=10 bash run-tests.sh &  # ports 18090/18453/18091/18443
```

**Monitor live**: Open the dashboard at `https://localhost:8443` — the **🔬 Smoke Run** card shows real-time progress while `release-smoke.sh` or `run-tests.sh` runs. The card polls `GET /api/smoke/progress` and shows a selectable list of run envelopes written to `~/.datawatch/smoke-runs/`. Add it via Edit → Add Card → Smoke Run.

---

## Test Environment

### Infrastructure

| Component | Value |
|-----------|-------|
| LLM backend (default) | Ollama at `http://datawatch:11434`, model: `qwen3:1.7b` |
| LLM backend (Claude) | Requires `CLAUDE_API_KEY` env var; uses `claude-haiku-4-5` with `quick` effort |
| Memory embedder | Ollama `nomic-embed-text` at `http://datawatch:11434` |
| Signal | Account `+18435409771`, group: `YOJtFDXm8WQCjna6dVGTOM8b4+aINRx4D4QgQ8Nmo54=`, config: `/home/<user>/.local/share/signal-cli` |
| Kubernetes | `kubectl --context=testing` (3-node cluster) — use `import-kubectl-context.sh` to inject |
| GitHub | Via local `gh` CLI authenticated to operator account; test repos created with random names + deleted on cleanup |
| PWA testing | Chrome headless via CDP (`pwa_cdp.py`) — auto-detected in `run-tests.sh`; falls back to API-only if Chrome unavailable |
| KeePass | NOT AVAILABLE — `keepassxc-cli` not installed |
| 1Password | NOT AVAILABLE — `op` CLI not installed |
| ntfy | NOT AVAILABLE by default — set `TEST_NTFY_TOPIC` to enable TS-099 |
| Slack / Discord / Telegram / Matrix / Twilio / Email | NOT CONFIGURED — always skip |

### Credential Management (Secrets-Driven Architecture)

**Isolation model**: Test daemon (ports 18xxx) runs completely isolated from production (8xxx). All external service credentials are injected via secrets manager at startup.

**GitHub credentials**:
- Master script creates random private test repo: `gh repo create datawatch-test-<timestamp> --private`
- Repo deleted during cleanup: `gh repo delete --confirm`
- Test code uses local `gh` CLI with operator's authenticated account
- No hardcoded GitHub PATs in test scripts

**Claude credentials** (major releases only, via `CLAUDE_API_KEY` env):
```bash
# Before running tests:
export CLAUDE_API_KEY="sk-ant-..."
bash scripts/run-tests.sh

# At daemon startup:
# - Config includes claude block with api_key_ref: ${secret:claude-test-api-key}
# - Secrets manager injects CLAUDE_API_KEY automatically
```

**Kubernetes credentials**:
```bash
# Import kubectl context to test daemon:
./scripts/import-kubectl-context.sh --context=testing --target-daemon=http://localhost:18080 --token=$TEST_TOKEN

# Kubectl config retrieved from secrets during test setup
```

**Auth Import/Export Utilities**:
- `scripts/import-kubectl-context.sh` — export K8s context to secrets
- `scripts/import-claude-credentials.sh` — import Claude API key to secrets
- `scripts/export-ssh-pubkey.sh` — export SSH public key for agent auth

**PID Validation** (prevents accidental production daemon kill):
- All test daemon kill commands validate: PID exists AND process listens on port 18080 (not 8080)
- `_validate_test_daemon_pid()` helper ensures kill targets correct daemon

### Cannot Be Tested

The following items are excluded from automated runs. Gaps are documented, not hidden.

- **KeePass backend** (`[conflict:keepassxc]`): `keepassxc-cli` not installed. TS-058 always skips.
- **1Password backend** (`[conflict:op]`): `op` CLI not installed. TS-059 always skips.
- **ntfy** (`[conflict:ntfy]`): `TEST_NTFY_TOPIC` not set. TS-099 skips unless the env var is provided at runtime.
- **Slack, Discord, Telegram, Matrix, Twilio, Email comm backends**: Not configured. T9 stubs always skip.
- **K8s full deployment** (TS-172, TS-173, TS-174, TS-176): Requires full Helm deployment workflow — skip in unit runs; namespace/configmap/probe-pod/configmap-shape stories (TS-170, TS-171, TS-175, TS-177) run normally against `kubectl --context=testing`.
- **T11 PWA stories**: Fully integrated into `run-tests.sh` via `pwa_cdp.py` (Chrome DevTools Protocol). Chrome headless starts automatically on port `CHROME_DEBUG_PORT` (default 19222). If Chrome is not available, each test falls back to an API-only assertion. Suppress with `--skip-conflict=pwa`.

---

## Latest Run Summary

| Field | Value |
|-------|-------|
| Version | — |
| Date | — |
| Pass | 0 |
| Skip | 0 |
| Fail | 0 |
| Total | 0 |
| Coverage | 0% |

---

## Story Status

| Sprint | TS-ID | Title | Tags | Status | Last Run | Notes |
|--------|-------|-------|------|--------|----------|-------|
| T1 | TS-001 | Health endpoint on test port returns ok + version | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-002 | Version matches expected | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-003 | 401 without token on /api/stats | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-004 | 200 with correct token on /api/stats | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-005 | TLS cert auto-generated | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-006 | GET /api/config returns structured config | surface:api feature:bootstrap feature:config | ✅ ready | — | — |
| T1 | TS-007 | GET /api/stats returns full snapshot | surface:api feature:bootstrap | ✅ ready | — | — |
| T1 | TS-008 | GET /api/diagnose returns result array | surface:api feature:bootstrap | ✅ ready | — | — |
| T2 | TS-010 | POST /api/autonomous/prds creates Automaton | surface:api feature:sessions feature:automata | ✅ ready | — | — |
| T2 | TS-011 | GET /api/sessions returns array | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-012 | hook-event Start returns 200 | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-013 | hook-event Activity returns 200 | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-014 | hook-event Stop returns 200 | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-015 | GET /api/channel/history shape | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-016 | POST /api/channel/reply returns 200 | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-017 | PUT /api/config session.recent_session_minutes round-trip | surface:api feature:sessions feature:config | ✅ ready | — | — |
| T2 | TS-018 | GET /api/stats session_stats present | surface:api feature:sessions | ✅ ready | — | — |
| T2 | TS-019 | DELETE /api/autonomous/prds/{id} hard delete (Automaton) | surface:api feature:sessions feature:automata | ✅ ready | — | — |
| T3 | TS-020 | POST /api/autonomous/prds creates Automaton with backend field | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-021 | GET /api/autonomous/prds/{id} Automaton round-trip | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-022 | GET /api/autonomous/prds/{id}/children empty array | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-023 | PUT /api/autonomous/prds/{id} title update | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-024 | POST /api/autonomous/prds/{id}/decompose | surface:api feature:automata conflict:llm | ✅ ready | — | — |
| T3 | TS-025 | POST /api/autonomous/prds/{id}/set_llm round-trip (backend + decomposition_profile) | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-026 | Project profile create + attach to Automaton | surface:api feature:automata conflict:llm | ✅ ready | — | — |
| T3 | TS-027 | Cluster profile create + attach to Automaton | surface:api feature:automata | ✅ ready | — | — |
| T3 | TS-028 | PUT /api/autonomous/config per_story_approval round-trip | surface:api feature:automata feature:config | ✅ ready | — | — |
| T3 | TS-029 | DELETE Automaton + profiles cleanup | surface:api feature:automata | ✅ ready | — | — |
| T4 | TS-030 | GET /api/council/personas returns array | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-031 | POST /api/council/personas creates persona | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-032 | GET /api/council/personas/{id} round-trip | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-033 | POST /api/council/run returns id | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-034 | POST /api/council/cancel/{council_id} returns 200/404 | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-035 | GET /api/stats comm_stats council entry | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-036 | PUT /api/council/personas/{id} role update | surface:api feature:council | ✅ ready | — | — |
| T4 | TS-037 | DELETE /api/council/personas/{id} returns 204 | surface:api feature:council | ✅ ready | — | — |
| T5 | TS-040 | GET /api/memory/stats enabled + count | surface:api feature:memory | ✅ ready | — | — |
| T5 | TS-041 | POST /api/memory/save returns id | surface:api feature:memory | ✅ ready | — | — |
| T5 | TS-042 | GET /api/memory/list contains saved id | surface:api feature:memory | ✅ ready | — | — |
| T5 | TS-043 | MCP memory_recall finds saved text | surface:api surface:mcp feature:memory | ✅ ready | — | — |
| T5 | TS-044 | DELETE /api/memory/{id} returns 200 | surface:api feature:memory | ✅ ready | — | — |
| T5 | TS-045 | GET /api/memory/kg/stats returns shape | surface:api feature:kg | ✅ ready | — | — |
| T5 | TS-046 | POST /api/memory/kg/add returns id | surface:api feature:kg | ✅ ready | — | — |
| T5 | TS-047 | GET /api/memory/kg?entity= returns triple | surface:api feature:kg | ✅ ready | — | — |
| T5 | TS-048 | MCP kg_query entity non-empty result | surface:api surface:mcp feature:kg | ✅ ready | — | — |
| T5 | TS-049 | DELETE /api/memory/kg/{id} or stats decrement | surface:api feature:kg | ✅ ready | — | — |
| T6 | TS-050 | GET /api/secrets/vault/status shape | surface:api feature:secrets | ✅ ready | — | — |
| T6 | TS-051 | POST /api/secrets creates secret | surface:api feature:secrets | ✅ ready | — | — |
| T6 | TS-052 | GET /api/secrets contains test-secret | surface:api feature:secrets | ✅ ready | — | — |
| T6 | TS-053 | GET /api/secrets/{id} name + backend present | surface:api feature:secrets | ✅ ready | — | — |
| T6 | TS-054 | DELETE /api/secrets/{id} returns 200 | surface:api feature:secrets | ✅ ready | — | — |
| T6 | TS-055 | GET /api/config mcp.enabled present | surface:api feature:config | ✅ ready | — | — |
| T6 | TS-056 | PUT /api/config skip_permissions round-trip | surface:api feature:config | ✅ ready | — | — |
| T6 | TS-057 | PUT /api/config autonomous.enabled round-trip | surface:api feature:config | ✅ ready | — | — |
| T6 | TS-058 | keepass config section present | surface:api feature:secrets feature:config conflict:keepassxc | ✅ ready | — | always skip — keepassxc-cli not installed |
| T6 | TS-059 | 1Password config section present | surface:api feature:secrets feature:config conflict:op | ✅ ready | — | always skip — op CLI not installed |
| T7 | TS-060 | GET /api/plugins returns array | surface:api feature:plugins | ✅ ready | — | — |
| T7 | TS-061 | GET /api/tooling/status returns shape | surface:api feature:plugins | ✅ ready | — | — |
| T7 | TS-062 | GET /api/skills/registries returns array | surface:api feature:skills | ✅ ready | — | — |
| T7 | TS-063 | GET /api/skills returns array | surface:api feature:skills | ✅ ready | — | — |
| T7 | TS-064 | MCP memory_recall via POST /api/mcp/call | surface:api surface:mcp feature:mcp | ✅ ready | — | — |
| T7 | TS-065 | GET /api/mcp/docs >= 30 tools | surface:api surface:mcp feature:mcp | ✅ ready | — | — |
| T7 | TS-066 | GET /api/autonomous/scan/config shape | surface:api feature:automata | ✅ ready | — | — |
| T7 | TS-067 | GET /api/templates array shape | surface:api feature:plugins | ✅ ready | — | — |
| T8 | TS-070 | GET /api/mcp/tools count >= 30 | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-071 | POST /api/mcp/call memory_recall result shape | surface:mcp feature:mcp feature:memory | ✅ ready | — | — |
| T8 | TS-072 | MCP tool annotations.readOnlyHint field | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-073 | GET /api/mcp/resources count >= 5 | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-074 | GET /api/mcp/resources/read?uri=datawatch://version | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-075 | GET /api/mcp/resources/read?uri=datawatch://sessions | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-076 | GET /api/mcp/resources/templates count >= 4 | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-077 | GET /api/mcp/prompts count >= 5 | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-078 | POST /api/mcp/prompts/get analyze-session messages array | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-079 | POST /api/mcp/sample structured response | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-080 | POST /api/mcp/elicit structured response | surface:mcp feature:mcp | ✅ ready | — | — |
| T8 | TS-081 | Channel bridge discovers same tool count | surface:mcp feature:mcp | ✅ ready | — | — |
| T9 | TS-090 | DNS comm backend enable round-trip | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-091 | POST /api/test/message !status via DNS | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-092 | GET /api/stats DNS entry enabled:true | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-093 | DNS comm backend disable restore | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-094 | Start local webhook listener | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-095 | Webhook comm backend enable round-trip | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-096 | POST /api/test/message triggers webhook | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-097 | GET /api/stats Webhook msg_sent >= 1 | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-098 | Webhook comm backend disable restore | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-099 | ntfy comm send + stats | surface:comms feature:comms conflict:ntfy | ✅ ready | — | — |
| T9 | TS-100 | Signal comm send + stats | surface:comms feature:comms conflict:signal | ✅ ready | — | — |
| T9 | TS-101 | !help via POST /api/test/message | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-102 | !sessions via POST /api/test/message | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-103 | !status via POST /api/test/message | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-104 | !alert list via POST /api/test/message | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-105 | !memory recall via POST /api/test/message | surface:comms feature:comms feature:memory | ✅ ready | — | — |
| T9 | TS-106 | GET /api/commands list | surface:comms feature:comms | ✅ ready | — | — |
| T9 | TS-107 | GET /api/stats comm_stats Web/MCP present | surface:comms feature:comms | ✅ ready | — | — |
| T10 | TS-110 | CLI: version matches TEST_VERSION | surface:cli feature:cli | ✅ ready | — | — |
| T10 | TS-111 | CLI: status returns running | surface:cli feature:cli | ✅ ready | — | — |
| T10 | TS-112 | CLI: sessions list exits 0 | surface:cli feature:cli feature:sessions | ✅ ready | — | — |
| T10 | TS-113 | CLI: config get server.port | surface:cli feature:cli feature:config | ✅ ready | — | — |
| T10 | TS-114 | CLI: config set + verify + restore | surface:cli feature:cli feature:config | ✅ ready | — | — |
| T10 | TS-115 | CLI: update --check exits 0 | surface:cli feature:cli | ✅ ready | — | — |
| T10 | TS-116 | CLI: plugins list exits 0 | surface:cli feature:cli feature:plugins | ✅ ready | — | — |
| T10 | TS-117 | CLI: secrets list exits 0 | surface:cli feature:cli feature:secrets | ✅ ready | — | — |
| T10 | TS-118 | CLI: agents list exits 0 | surface:cli feature:cli feature:automata | ✅ ready | — | — |
| T10 | TS-119 | CLI: mcp resources list exits 0 | surface:cli feature:cli feature:mcp | ✅ ready | — | — |
| T10 | TS-120 | CLI: mcp prompts list exits 0 | surface:cli feature:cli feature:mcp | ✅ ready | — | — |
| T10 | TS-121 | CLI: diagnose exits 0 | surface:cli feature:cli | ✅ ready | — | — |
| T11 | TS-130 | PWA: auth token set, no 401s in console | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-131 | PWA: Sessions panel renders | surface:pwa feature:pwa feature:sessions conflict:pwa | ✅ ready | — | — |
| T11 | TS-132 | PWA: Stats panel shows live data | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-133 | PWA: New session form visible | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-134 | PWA: WebSocket connects | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-135 | PWA: Alerts panel renders | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-136 | PWA: Settings panel opens | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-137 | PWA: Config PUT via settings | surface:pwa feature:pwa feature:config conflict:pwa | ✅ ready | — | — |
| T11 | TS-138 | PWA: MCP tools panel >= 30 tools | surface:pwa feature:pwa feature:mcp conflict:pwa | ✅ ready | — | — |
| T11 | TS-139 | PWA: Council personas panel renders | surface:pwa feature:pwa feature:council conflict:pwa | ✅ ready | — | — |
| T11 | TS-140 | PWA: Automata list renders | surface:pwa feature:pwa feature:automata conflict:pwa | ✅ ready | — | — |
| T11 | TS-141 | PWA: Secrets panel renders | surface:pwa feature:pwa feature:secrets conflict:pwa | ✅ ready | — | — |
| T11 | TS-142 | PWA: Plugins panel renders | surface:pwa feature:pwa feature:plugins conflict:pwa | ✅ ready | — | — |
| T11 | TS-143 | PWA: Full page load no console errors | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T11 | TS-144 | PWA: Dashboard panel renders smoke cards | surface:pwa feature:pwa feature:bootstrap conflict:pwa | ✅ ready | — | — |
| T11 | TS-145 | PWA: LLM edit panel shows session field toggles | surface:pwa feature:pwa feature:config conflict:pwa | ✅ ready | — | — |
| T11 | TS-146 | PWA: Guardrail library list renders | surface:pwa feature:pwa feature:automata conflict:pwa | ✅ ready | — | — |
| T11 | TS-147 | PWA: Voice button hidden when whisper not configured (BL314) | surface:pwa feature:pwa feature:voice conflict:pwa | ✅ ready | — | — |
| T11 | TS-148 | PWA: Dashboard nav hidden when autonomous disabled (BL313) | surface:pwa feature:pwa feature:automata conflict:pwa | ✅ ready | — | — |
| T11 | TS-149 | PWA: Expand window entry in the More menu above 600 px; install prompt wired (BL315) | surface:pwa feature:pwa conflict:pwa | ✅ ready | — | — |
| T12 | TS-150 | Filters CRUD round-trip | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-151 | Schedules CRUD round-trip | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-152 | GET /api/observer/peers shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-153 | GET /api/identity shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-154 | PATCH /api/identity role round-trip | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-155 | GET /api/algorithm phases shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-156 | Algorithm start + advance phases | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-157 | GET /api/evals/suites shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-158 | POST /api/evals/run result | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-159 | GET /api/compute/nodes shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-160 | GET /api/cost/rates shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-161 | GET /api/observer/peers shape (duplicate parity check) | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-162 | GET /api/routing-rules shape | surface:api feature:parity | ✅ ready | — | — |
| T12 | TS-163 | GET /api/orchestrator/graphs shape or 404 | surface:api feature:parity | ✅ ready | — | — |
| T13 | TS-164 | Second isolated daemon health check | surface:docker feature:bootstrap | ✅ ready | — | — |
| T13 | TS-165 | Session creation in isolated instance | surface:docker feature:sessions | ✅ ready | — | — |
| T13 | TS-166 | Memory save in isolated instance | surface:docker feature:memory | ✅ ready | — | — |
| T13 | TS-167 | Config GET in isolated instance | surface:docker feature:config | ✅ ready | — | — |
| T13 | TS-168 | Stop + restart: memory persists | surface:docker feature:memory | ✅ ready | — | — |
| T13 | TS-169 | Isolated stats shows separate uptime | surface:docker feature:bootstrap | ✅ ready | — | — |
| T13 | TS-170 | Stop: data dir persists on disk | surface:docker feature:bootstrap | ✅ ready | — | — |
| T13 | TS-171 | Cleanup docker-sim data dir | surface:docker feature:bootstrap | ✅ ready | — | — |
| T14 | TS-172 | kubectl create namespace datawatch-e2e | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-173 | Apply k8s deployment manifest | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-174 | Pods reach Running state | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-175 | Health via port-forward | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-176 | Session creation via forwarded port | surface:k8s feature:k8s feature:sessions conflict:k8s | ✅ ready | — | — |
| T14 | TS-177 | GET configmaps shape | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-178 | kubectl delete namespace datawatch-e2e | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T14 | TS-179 | Verify namespace gone | surface:k8s feature:k8s conflict:k8s | ✅ ready | — | — |
| T15 | TS-180 | Sessions 7-surface parity | surface:api surface:cli surface:mcp surface:comms feature:parity feature:sessions | ✅ ready | — | — |
| T15 | TS-181 | Memory 7-surface parity | surface:api surface:mcp surface:comms feature:parity feature:memory | ✅ ready | — | — |
| T15 | TS-182 | Config parity matrix (5 key fields) | surface:api surface:cli feature:parity feature:config | ✅ ready | — | — |
| T15 | TS-183 | Hook event parity (4 backends) | surface:api feature:parity feature:sessions | ✅ ready | — | — |
| T15 | TS-184 | Comm verb parity (5 verbs) | surface:comms feature:parity | ✅ ready | — | — |
| T15 | TS-185 | Locale completeness (5 files) | surface:pwa feature:parity feature:locale | ✅ ready | — | — |
| T15 | TS-186 | Config alignment YAML vs REST | surface:api feature:parity feature:config | ✅ ready | — | — |
| T15 | TS-187 | Comm backend config parity (11 backends) | surface:api surface:comms feature:parity | ✅ ready | — | — |
| T15 | TS-188 | MCP tool count parity (bridge vs REST) | surface:mcp feature:parity feature:mcp | ✅ ready | — | — |
| T15 | TS-189 | PWA Settings parity (7 sections) | surface:pwa feature:parity conflict:pwa | ✅ ready | — | — |
| T15 | TS-190 | Comm stats parity all enabled backends | surface:comms feature:parity feature:comms | ✅ ready | — | — |
| T16 | TS-200 | Howto: setup-and-install | surface:api feature:howto feature:bootstrap | ✅ ready | — | — |
| T16 | TS-201 | Howto: chat-and-llm-quickstart | surface:api feature:howto conflict:llm | ✅ ready | — | — |
| T16 | TS-202 | Howto: sessions-deep-dive | surface:api feature:howto feature:sessions | ✅ ready | — | — |
| T16 | TS-203 | Howto: autonomous-planning | surface:api feature:howto feature:automata | ✅ ready | — | — |
| T16 | TS-204 | Howto: autonomous-review-approve | surface:api feature:howto feature:automata | ✅ ready | — | — |
| T16 | TS-205 | Howto: council-mode | surface:api feature:howto feature:council | ✅ ready | — | — |
| T16 | TS-206 | Howto: cross-agent-memory | surface:api surface:mcp feature:howto feature:memory feature:kg | ✅ ready | — | — |
| T16 | TS-207 | Howto: secrets-manager | surface:api feature:howto feature:secrets | ✅ ready | — | — |
| T16 | TS-208 | Howto: comm-channels | surface:comms feature:howto feature:comms | ✅ ready | — | — |
| T16 | TS-209 | Howto: alerts-and-notifications | surface:api surface:comms feature:howto | ✅ ready | — | — |
| T16 | TS-210 | Howto: claude-hooks | surface:api feature:howto feature:sessions | ✅ ready | — | — |
| T16 | TS-211 | Howto: mcp-tools | surface:mcp feature:howto feature:mcp | ✅ ready | — | — |
| T16 | TS-212 | Howto: docs-as-mcp | surface:mcp feature:howto feature:mcp | ✅ ready | — | — |
| T16 | TS-213 | Howto: daemon-operations | surface:api feature:howto feature:bootstrap | ✅ ready | — | — |
| T16 | TS-214 | Howto: llm-registry | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-215 | Howto: profiles | surface:api feature:howto feature:automata | ✅ ready | — | — |
| T16 | TS-216 | Howto: pipeline-chaining | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-217 | Howto: skills-sync | surface:api feature:howto feature:skills | ✅ ready | — | — |
| T16 | TS-218 | Howto: push-notifications | surface:api feature:howto feature:comms | ✅ ready | — | — |
| T16 | TS-219 | Howto: identity-and-telos | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-220 | Howto: algorithm-mode | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-221 | Howto: evals | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-222 | Howto: federated-observer | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-223 | Howto: compute-nodes | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-224 | Howto: container-workers | surface:api feature:howto feature:automata | ✅ ready | — | — |
| T16 | TS-225 | Howto: tailscale-mesh | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-226 | Howto: ollama-marketplace | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-227 | Howto: automaton-dag-orchestrator | surface:api feature:howto feature:automata | ✅ ready | — | — |
| T16 | TS-228 | Howto: channel-state-engine | surface:api feature:howto feature:sessions | ✅ ready | — | — |
| T16 | TS-229 | Howto: voice-input | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-230 | Howto: v7-compute-migration | surface:api feature:howto | ✅ ready | — | — |
| T16 | TS-231 | Howto: screenshots (if any) | surface:api feature:howto | ✅ ready | — | — |
| T17 | TS-240 | Journey: research (memory + KG + MCP) | surface:api surface:mcp feature:journey feature:memory feature:kg | ✅ ready | — | — |
| T17 | TS-241 | Journey: autonomous (Automaton lifecycle) | surface:api feature:journey feature:automata | ✅ ready | — | — |
| T17 | TS-242 | Journey: monitoring (webhook + comm stats) | surface:api surface:comms feature:journey feature:comms | ✅ ready | — | — |
| T17 | TS-243 | Journey: secrets (create + ref + delete) | surface:api feature:journey feature:secrets | ✅ ready | — | — |
| T17 | TS-244 | Journey: council (2 personas + run + cancel) | surface:api feature:journey feature:council | ✅ ready | — | — |
| T17 | TS-245 | Journey: update check shape | surface:api feature:journey | ✅ ready | — | — |
| T17 | TS-246 | Journey: identity + algorithm | surface:api feature:journey | ✅ ready | — | — |
| T17 | TS-247 | Journey: MCP tools (recall + kg_query) | surface:mcp feature:journey feature:mcp feature:memory feature:kg | ✅ ready | — | — |
| T17 | TS-248 | Journey: schedule lifecycle | surface:api feature:journey | ✅ ready | — | — |
| T17 | TS-249 | Journey: full session lifecycle | surface:api surface:comms feature:journey feature:sessions | ✅ ready | — | — |
| T18 | TS-250 | GET /api/splash/info returns hostname+version | surface:api feature:bootstrap | ✅ ready | — | — |
| T18 | TS-251 | GET /api/openapi.yaml returns valid YAML with openapi: 3.0.x | surface:api feature:bootstrap | ✅ ready | — | — |
| T18 | TS-252 | GET /api/docs returns Swagger HTML (200) | surface:api feature:bootstrap | ✅ ready | — | — |
| T18 | TS-253 | GET /api/cooldown returns {active, until} shape | surface:api feature:config | ✅ ready | — | — |
| T18 | TS-254 | POST /api/cooldown set + GET verify + DELETE clear | surface:api feature:config | ✅ ready | — | — |
| T18 | TS-255 | GET /api/devices returns array (push device registry) | surface:api feature:config | ✅ ready | — | — |
| T18 | TS-256 | POST /api/devices/register shape round-trip | surface:api feature:config | ✅ ready | — | — |
| T18 | TS-257 | GET /api/federation/sessions returns {primary:[]} shape | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-258 | GET /api/marketplace/ollama/catalog returns catalog array | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-259 | GET /api/openwebui/models returns array | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-260 | GET /api/orchestrator/verdicts returns {verdicts:[]} shape | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-261 | GET /api/proxy/ missing-server-name 400/error | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-262 | GET /api/templates returns array | surface:api feature:plugins | ✅ ready | — | — |
| T18 | TS-263 | POST /api/templates creates; GET retrieves; DELETE removes | surface:api feature:plugins | ✅ ready | — | — |
| T18 | TS-264 | POST /api/assist endpoint exists (405 on GET) | surface:api feature:parity | ✅ ready | — | — |
| T18 | TS-265 | GET /api/splash/logo 404 is acceptable | surface:api feature:bootstrap | ✅ ready | — | — |
| T18 | TS-266 | GET /api/servers + GET /api/servers/health shape | surface:api feature:parity | ✅ ready | — | — |
| T19 | TS-270 | algorithm_list via MCP returns array | surface:mcp feature:mcp feature:algorithm | ✅ ready | — | — |
| T19 | TS-271 | algorithm_start + algorithm_get via MCP | surface:mcp feature:mcp feature:algorithm | ✅ ready | — | — |
| T19 | TS-272 | autonomous_config_get + autonomous_config_set round-trip via MCP | surface:mcp feature:mcp feature:automata | ✅ ready | — | — |
| T19 | TS-273 | autonomous_status via MCP returns {enabled,...} shape | surface:mcp feature:mcp feature:automata | ✅ ready | — | — |
| T19 | TS-274 | autonomous_type_list via MCP returns array | surface:mcp feature:mcp feature:automata | ✅ ready | — | — |
| T19 | TS-275 | backends_list via MCP returns {llm:[...]} shape | surface:mcp feature:mcp feature:config | ✅ ready | — | — |
| T19 | TS-276 | compute_node_list via MCP returns array | surface:mcp feature:mcp feature:compute | ✅ ready | — | — |
| T19 | TS-277 | compute_node_add + compute_node_get + compute_node_delete CRUD via MCP | surface:mcp feature:mcp feature:compute | ✅ ready | — | — |
| T19 | TS-278 | cooldown_status + cooldown_set + cooldown_clear via MCP | surface:mcp feature:mcp feature:config | ✅ ready | — | — |
| T19 | TS-279 | cost_rates + cost_summary shape via MCP | surface:mcp feature:mcp feature:config | ✅ ready | — | — |
| T19 | TS-280 | council_config_get + council_config_set round-trip via MCP | surface:mcp feature:mcp feature:council | ✅ ready | — | — |
| T19 | TS-281 | daemon_logs via MCP returns log lines array | surface:mcp feature:mcp feature:bootstrap | ✅ ready | — | — |
| T19 | TS-282 | detection_config_get + detection_config_set round-trip via MCP | surface:mcp feature:mcp feature:sessions | ✅ ready | — | — |
| T19 | TS-283 | dns_channel_config_get + dns_channel_config_set round-trip via MCP | surface:mcp feature:mcp feature:comms | ✅ ready | — | — |
| T19 | TS-284 | docs_search for "sessions" returns results with howto refs | surface:mcp feature:mcp feature:howto | ✅ ready | — | — |
| T19 | TS-285 | docs_list_howtos returns >=20 howtos | surface:mcp feature:mcp feature:howto | ✅ ready | — | — |
| T19 | TS-286 | docs_read for "daemon-operations" returns content | surface:mcp feature:mcp feature:howto | ✅ ready | — | — |
| T19 | TS-287 | docs_apply for curated howto exec_steps executes via MCP | surface:mcp feature:mcp feature:howto | ✅ ready | — | — |
| T19 | TS-288 | eval_list_suites + eval_run smoke suite shape via MCP | surface:mcp feature:mcp feature:evals | ✅ ready | — | — |
| T19 | TS-289 | federation_meta_peers + federation_sessions shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-290 | guardrail_library_list + guardrail_profile CRUD via MCP | surface:mcp feature:mcp feature:automata | ✅ ready | — | — |
| T19 | TS-291 | llm_list + llm_get + llm_enable/disable round-trip via MCP | surface:mcp feature:mcp feature:config | ✅ ready | — | — |
| T19 | TS-292 | marketplace_ollama_catalog + marketplace_pull_task shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-293 | memory_scope_recall + memory_scope_borrow + memory_scope_seed via MCP | surface:mcp feature:mcp feature:memory | ✅ ready | — | — |
| T19 | TS-294 | observer_config_get + observer_peers_list + observer_stats via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-295 | orchestrator_config_get + orchestrator_graph_list + orchestrator_verdicts via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-296 | pipeline_list + pipeline_start + pipeline_status shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-297 | routing_rules_list + routing_rules_test shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-298 | tailscale_status + tailscale_nodes shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-299 | telemetry_list + telemetry_get shape via MCP | surface:mcp feature:mcp feature:parity | ✅ ready | — | — |
| T19 | TS-300 | tooling_status + tooling_gitignore + tooling_cleanup shape via MCP | surface:mcp feature:mcp feature:plugins | ✅ ready | — | — |
| T20 | TS-310 | datawatch autonomous list exits 0 | surface:cli feature:cli feature:automata | ✅ ready | — | — |
| T20 | TS-311 | datawatch autonomous template-list exits 0 | surface:cli feature:cli feature:automata | ✅ ready | — | — |
| T20 | TS-312 | datawatch algorithm list exits 0 | surface:cli feature:cli feature:algorithm | ✅ ready | — | — |
| T20 | TS-313 | datawatch compute list exits 0 | surface:cli feature:cli feature:compute | ✅ ready | — | — |
| T20 | TS-314 | datawatch compute add + show + delete CRUD round-trip | surface:cli feature:cli feature:compute | ✅ ready | — | — |
| T20 | TS-315 | datawatch council list exits 0 | surface:cli feature:cli feature:council | ✅ ready | — | — |
| T20 | TS-316 | datawatch llm list exits 0 | surface:cli feature:cli feature:config | ✅ ready | — | — |
| T20 | TS-317 | datawatch llm add + show + delete round-trip | surface:cli feature:cli feature:config | ✅ ready | — | — |
| T20 | TS-318 | datawatch routing-rules list exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-319 | datawatch routing-rules test exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-320 | datawatch rtk check exits 0 | surface:cli feature:cli | ✅ ready | — | — |
| T20 | TS-321 | datawatch tailscale status exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-322 | datawatch evals runs exits 0 | surface:cli feature:cli feature:evals | ✅ ready | — | — |
| T20 | TS-323 | datawatch pipeline list exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-324 | datawatch memory list exits 0 | surface:cli feature:cli feature:memory | ✅ ready | — | — |
| T20 | TS-325 | datawatch memory recall "test query" exits 0 | surface:cli feature:cli feature:memory | ✅ ready | — | — |
| T20 | TS-326 | datawatch secrets list exits 0 | surface:cli feature:cli feature:secrets | ✅ ready | — | — |
| T20 | TS-327 | datawatch secrets set + get + delete CRUD round-trip | surface:cli feature:cli feature:secrets | ✅ ready | — | — |
| T20 | TS-328 | datawatch observer peers list exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-329 | datawatch orchestrator graphs list exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-330 | datawatch skills list exits 0 | surface:cli feature:cli feature:skills | ✅ ready | — | — |
| T20 | TS-331 | datawatch skills registry list exits 0 | surface:cli feature:cli feature:skills | ✅ ready | — | — |
| T20 | TS-332 | datawatch plugins list exits 0 | surface:cli feature:cli feature:plugins | ✅ ready | — | — |
| T20 | TS-333 | datawatch identity show exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-334 | datawatch identity configure shape check exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-335 | datawatch schedule list exits 0 | surface:cli feature:cli feature:schedules | ✅ ready | — | — |
| T20 | TS-336 | datawatch filter list exits 0 | surface:cli feature:cli feature:filters | ✅ ready | — | — |
| T20 | TS-337 | datawatch cost summary exits 0 | surface:cli feature:cli feature:config | ✅ ready | — | — |
| T20 | TS-338 | datawatch analytics exits 0 | surface:cli feature:cli feature:parity | ✅ ready | — | — |
| T20 | TS-339 | datawatch tooling status exits 0 | surface:cli feature:cli feature:plugins | ✅ ready | — | — |
| T20 | TS-340 | datawatch about exits 0 (version + credits) | surface:cli feature:cli feature:bootstrap | ✅ ready | — | — |
| T21 | TS-350 | docs_search "enable memory sqlite" returns result with howto ref | surface:mcp feature:mcp feature:howto feature:memory | ✅ ready | — | — |
| T21 | TS-351 | docs_list_howtos contains cross-agent-memory | surface:mcp feature:mcp feature:howto feature:memory | ✅ ready | — | — |
| T21 | TS-352 | docs_read "cross-agent-memory" returns content with exec_steps | surface:mcp feature:mcp feature:howto feature:memory | ✅ ready | — | — |
| T21 | TS-353 | docs_apply executes steps and returns 200/OK per step | surface:mcp feature:mcp feature:howto feature:memory | ✅ ready | — | — |
| T21 | TS-354 | POST /api/assist "how do I configure sqlite memory" returns guidance | surface:api feature:parity feature:howto | ✅ ready | — | — |
| T22 | TS-360 | GET /api/smoke/progress returns 204 when no run active | surface:api feature:bootstrap | ✅ ready | — | — |
| T22 | TS-361 | Running release-smoke.sh writes progress JSON before first section | surface:api feature:bootstrap | ✅ ready | — | — |
| T22 | TS-362 | Progress JSON has correct shape (version/started_at/active/sections/...) | surface:api feature:bootstrap | ✅ ready | — | — |
| T22 | TS-363 | After smoke completes, active=false in progress JSON | surface:api feature:bootstrap | ✅ ready | — | — |
| T22 | TS-364 | DELETE /api/smoke/progress removes file, next GET returns 204 | surface:api feature:bootstrap | ✅ ready | — | — |
| T23 | TS-365 | POST /api/sessions/{id}/input sends text with Enter | surface:api feature:sessions | ✅ ready | — | — |
| T23 | TS-366 | GET /api/autonomous/guardrails returns library array | surface:api feature:automata | ✅ ready | — | — |
| T23 | TS-367 | POST /api/autonomous/guardrail-profiles creates profile | surface:api feature:automata | ✅ ready | — | — |
| T23 | TS-368 | GET /api/autonomous/guardrail-profiles/{id} round-trip | surface:api feature:automata | ✅ ready | — | — |
| T23 | TS-369 | PUT /api/autonomous/guardrail-profiles/{id} updates profile | surface:api feature:automata | ✅ ready | — | — |
| T23 | TS-370 | DELETE /api/autonomous/guardrail-profiles/{id} returns 200 | surface:api feature:automata | ✅ ready | — | — |
| T24 | TS-371 | LLM add with session fields round-trip | surface:api feature:config | ✅ ready | — | — |
| T24 | TS-372 | LLM PATCH session field update | surface:api feature:config | ✅ ready | — | — |
| T24 | TS-373 | datawatch secrets import github exits 0 | surface:cli feature:cli feature:secrets | ✅ ready | — | — |
| T24 | TS-374 | datawatch secrets import claude exits 0 | surface:cli feature:cli feature:secrets | ✅ ready | — | — |
| T24 | TS-375 | GET /api/sessions/{id}/telemetry returns shape | surface:api feature:sessions feature:automata | ✅ ready | — | — |
| T25 | TS-376 | LLM enable toggle skips pretest for session-backend kinds (aider/goose/shell) | surface:api feature:config | ✅ ready | — | — |
| T25 | TS-377 | LLM enable toggle runs pretest for inference kinds (ollama/openwebui) | surface:api feature:config | ✅ ready | — | — |
| T25 | TS-378 | GET /api/evals returns {runs:[{id,name,status,score,created_at}]} shape | surface:api feature:evals | ✅ ready | — | — |
| T25 | TS-379 | GET /api/memory/search returns [] JSON (not 500) when embedder unavailable | surface:api feature:memory | ✅ ready | — | — |
| T25 | TS-380 | POST /api/autonomous/prds/{id}/decompose respects effort timeout (high→15min) | surface:api feature:automata conflict:llm | ✅ ready | — | — |
| T25 | TS-381 | GET /api/push/<topic> streams SSE events (ntfy-compat) | surface:api feature:push | ✅ ready | — | — |
| T25 | TS-382 | POST /api/push/<topic> publishes event to subscribers | surface:api feature:push | ✅ ready | — | — |
| T25 | TS-383 | GET /.well-known/unifiedpush returns discovery doc with version:1 | surface:api feature:push | ✅ ready | — | — |
| T25 | TS-384 | POST /api/push/register stores endpoint idempotent by client_id | surface:api feature:push | ✅ ready | — | — |
| T25 | TS-385 | PWA /locales/en.json, de.json, es.json, fr.json, ja.json all load 200 | surface:pwa feature:locale | ✅ ready | — | — |
| T25 | TS-386 | PWA locale switcher persists selection and reloads with translated strings | surface:pwa feature:locale | ✅ ready | — | — |
| T26 | TS-387 | POST /api/servers creates entry, GET /api/servers returns it | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-388 | GET /api/servers/{name} returns single entry; 404 on unknown | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-389 | PUT /api/servers/{name} updates URL+token; change visible on next GET | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-390 | DELETE /api/servers/{name} returns 200; GET returns 404 | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-391 | POST /api/servers/{name}/test returns {ok:true} for live local server | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-392 | GET /api/alerts/aggregated returns array with server field per item | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-393 | GET /api/autonomous/prds/aggregated returns array with server field per item | surface:api feature:multi-server | ✅ ready | — | — |
| T26 | TS-394 | datawatch server list exits 0 | surface:cli feature:multi-server feature:cli | ✅ ready | — | — |
| T26 | TS-395 | datawatch server add --name smoke-remote --url ... exits 0 | surface:cli feature:multi-server feature:cli | ✅ ready | — | — |
| T26 | TS-396 | server_list MCP tool returns array | surface:mcp feature:multi-server | ✅ ready | — | — |
| T26 | TS-397 | GET /api/mcp/prompts returns 10 prompts with name+description+arguments | surface:api feature:mcp-prompts | ✅ ready | — | — |
| T26 | TS-398 | POST /api/mcp/prompts/get with name=diagnose-system returns messages array | surface:api feature:mcp-prompts | ✅ ready | — | — |
| T26 | TS-399 | datawatch mcp prompts list exits 0 and lists 10 entries | surface:cli feature:mcp-prompts feature:cli | ✅ ready | — | — |
| T27 | TS-400 | GET /api/dashboard/layout returns valid JSON shape | surface:api feature:dashboard | ✅ ready | — | — |
| T27 | TS-401 | PUT /api/dashboard/layout round-trips (save + reload preserves cards) | surface:api feature:dashboard | ✅ ready | — | — |
| T27 | TS-402 | POST /api/sessions/{id}/hook-event accepts PostToolUse payload | surface:api feature:sessions feature:hooks | ✅ ready | — | — |
| T27 | TS-403 | GET /api/sessions/{id}/status returns hook_health + state fields | surface:api feature:sessions feature:hooks | ✅ ready | — | — |
| T27 | TS-404 | GET /api/smoke/progress returns {active,version,sections} shape when smoke running | surface:api feature:dashboard | ✅ ready | — | — |
| T27 | TS-405 | GET /api/mcp/resources returns array with ≥5 entries each having uri field | surface:api feature:mcp-resources | ✅ ready | — | — |
| T27 | TS-406 | GET /api/mcp/resources/read?uri=datawatch://version returns text content | surface:api feature:mcp-resources | ✅ ready | — | — |
| T27 | TS-407 | GET /api/mcp/resources/templates returns array with uriTemplate field | surface:api feature:mcp-resources | ✅ ready | — | — |
| T27 | TS-408 | POST /api/mcp/sample with trigger=morning_briefing returns ok:true or error:sampling not supported | surface:api feature:mcp-sampling | ✅ ready | — | — |
| T27 | TS-409 | POST /api/mcp/elicit with schema=approval returns form shape or error:elicitation not supported | surface:api feature:mcp-elicitation | ✅ ready | — | — |
| T28 | TS-410 | POST /api/compute/nodes creates entry, GET /api/compute/nodes returns it | surface:api feature:compute | ✅ ready | — | — |
| T28 | TS-411 | DELETE /api/compute/nodes/{name} returns 200; GET returns 404 | surface:api feature:compute | ✅ ready | — | — |
| T28 | TS-412 | GET /api/compute/nodes/{name}/models?kind=ollama returns {models:[],kind,node} shape | surface:api feature:compute | ✅ ready | — | — |
| T28 | TS-413 | GET /api/observer/peers/free returns array (free peers with no bound compute node) | surface:api feature:compute feature:observer | ✅ ready | — | — |
| T28 | TS-414 | GET /api/observer/peers/by-node returns {by_node:{},unbound:[]} shape | surface:api feature:observer | ✅ ready | — | — |
| T28 | TS-415 | GET /api/llms returns {llms:[]} or array with llm entries | surface:api feature:llm-registry | ✅ ready | — | — |
| T28 | TS-416 | POST /api/llms creates entry; GET /api/llms/{name} round-trips | surface:api feature:llm-registry | ✅ ready | — | — |
| T28 | TS-417 | GET /api/llms/{name}/in_use returns {bindings:[]} shape | surface:api feature:llm-registry | ✅ ready | — | — |
| T28 | TS-418 | POST /api/llms/{name}/refresh_models returns 200 | surface:api feature:llm-registry | ✅ ready | — | — |
| T28 | TS-419 | GET /api/marketplace/ollama/catalog returns array with name+tags fields | surface:api feature:compute | ✅ ready | — | — |
| T29 | TS-420 | GET /api/migration/compute-kinds returns {nodes:[],supported:[]} shape | surface:api feature:compute | ✅ ready | — | — |
| T29 | TS-421 | GET /api/secrets returns list shape (name+scopes, no values) | surface:api feature:secrets | ✅ ready | — | — |
| T29 | TS-422 | POST /api/secrets/{name} sets secret; DELETE /api/secrets/{name} removes it | surface:api feature:secrets | ✅ ready | — | — |
| T29 | TS-423 | POST /api/sessions/set_llm_ref updates session llm_ref binding | surface:api feature:sessions feature:llm-registry | ✅ ready | — | — |
| T29 | TS-424 | GET /api/federation/meta-peers returns {by_node:{},unbound:[]} shape | surface:api feature:observer | ✅ ready | — | — |
| T29 | TS-425 | GET /api/mcp/sampling-log returns array (may be empty) | surface:api feature:mcp-sampling | ✅ ready | — | — |
| T29 | TS-426 | datawatch llm list exits 0 | surface:cli feature:llm-registry feature:cli | ✅ ready | — | — |
| T29 | TS-427 | datawatch compute node list exits 0 | surface:cli feature:compute feature:cli | ✅ ready | — | — |
| T30 | TS-428 | GET /api/mcp/tools returns ≥50 tools with name field | surface:api feature:mcp-tools | ✅ ready | — | — |
| T30 | TS-429 | POST /api/mcp/call with tool=get_version returns version string | surface:api feature:mcp-tools | ✅ ready | — | — |
| T30 | TS-430 | GET /api/evals returns {runs:[{id,name,status}]} shape (or empty runs array) | surface:api feature:evals | ✅ ready | — | — |
| T30 | TS-431 | PATCH /api/compute/nodes/{name}/enabled toggles enabled field | surface:api feature:compute | ✅ ready | — | — |
| T30 | TS-432 | docs_search "compute node" returns result referencing compute-nodes howto | surface:mcp feature:mcp feature:howto feature:compute | ✅ ready | — | — |
| T30 | TS-433 | docs_search "mcp sampling" returns result referencing mcp-sampling howto | surface:mcp feature:mcp feature:howto feature:mcp-sampling | ✅ ready | — | — |
| T30 | TS-434 | docs_list_howtos contains dashboard and compute-nodes and mcp-sampling | surface:mcp feature:mcp feature:howto | ✅ ready | — | — |
| T30 | TS-435 | GET /api/secrets/{name}/exists returns {exists:true|false} without leaking value | surface:api feature:secrets | ✅ ready | — | — |
| T31 | TS-436 | POST /api/sessions/start with llm=claude-code sets llm_ref on returned session | surface:api feature:sessions | ✅ ready | — | conflict:llm |
| T31 | TS-437 | POST /api/sessions/start with llm+compute_node sets both llm_ref and compute_node_ref | surface:api feature:sessions feature:compute | ✅ ready | — | conflict:llm |
| T31 | TS-438 | POST /api/sessions/start with compute_node only returns 400 with operator-readable error | surface:api feature:sessions | ✅ ready | — | conflict:llm |
| T31 | TS-439 | POST /api/sessions/start with disabled LLM returns 400 | surface:api feature:sessions feature:llm-registry | ✅ ready | — | conflict:llm |
| T31 | TS-440 | GET /api/sessions response has backend_family field (not llm_backend) | surface:api feature:sessions | ✅ ready | — | — |
| T31 | TS-441 | POST /api/sessions/set_llm_ref updates llm_ref in-place; GET reflects new value immediately | surface:api feature:sessions feature:llm-registry | ✅ ready | — | conflict:llm |
| T31 | TS-442 | start_session MCP tool with llm param returns session with llm_ref set | surface:mcp feature:sessions | ✅ ready | — | conflict:llm |
| T31 | TS-443 | datawatch session new --llm shell "test" exits 0 and prints "Session started." | surface:cli feature:sessions feature:cli | ✅ ready | — | — |
| T31 | TS-444 | datawatch session new --llm ollama --compute datawatch-ollama exits 0 and prints ComputeNode line | surface:cli feature:sessions feature:compute feature:cli | ✅ ready | — | conflict:llm |
| T31 | TS-445 | GET /api/sessions response for CLI-created session has backend_family field matching LLM kind | surface:cli surface:api feature:sessions feature:cli | ✅ ready | — | — |
| T31 | TS-446 | comm new:llm=claude-code:<task> creates session with llm_ref set (checked via REST) | surface:comm feature:sessions | ✅ ready | — | conflict:llm conflict:signal |
| T31 | TS-447 | 5 locale bundles contain session_llm_ref_title and session_compute_ref_title keys | surface:locale feature:sessions | ✅ ready | — | — |
| T31 | TS-448 | 5 locale bundles contain new_session_v7_llm_label and new_session_v7_compute_label keys | surface:locale feature:sessions | ✅ ready | — | — |
| T31 | TS-449 | docs_search "compute_node_ref session llm_ref" returns sessions-deep-dive.md in hits | surface:mcp feature:sessions feature:howto | ✅ ready | — | — |
| T32 | TS-450 | GET /api/observer/peers response includes entry with is_self:true | surface:api feature:observer | ✅ ready | — | — |
| T32 | TS-451 | GET /api/observer/peers entries carry compute_node field (present, may be empty string) | surface:api feature:observer feature:compute | ✅ ready | — | — |
| T32 | TS-452 | GET /api/observer/peers/free returns array (may be empty) | surface:api feature:observer | ✅ ready | — | — |
| T32 | TS-453 | GET /api/observer/peers/by-node returns {by_node:{},unbound:[]} shape | surface:api feature:observer feature:compute | ✅ ready | — | — |
| T32 | TS-454 | GET /api/federation/meta-peers returns valid JSON shape | surface:api feature:observer | ✅ ready | — | — |
| T32 | TS-455 | PUT /api/compute/nodes/{name}/observer-peer sets observer_peer on node | surface:api feature:observer feature:compute | ✅ ready | — | — |
| T32 | TS-456 | DELETE /api/compute/nodes/{name}/observer-peer clears observer_peer binding | surface:api feature:observer feature:compute | ✅ ready | — | — |
| T32 | TS-457 | observer_peers_free MCP tool returns array | surface:mcp feature:observer | ✅ ready | — | — |
| T32 | TS-458 | observer_peers_by_node MCP tool returns by_node+unbound shape | surface:mcp feature:observer | ✅ ready | — | — |
| T32 | TS-459 | federation_meta_peers MCP tool returns valid shape | surface:mcp feature:observer | ✅ ready | — | — |
| T32 | TS-460 | compute_node_attach_observer MCP tool sets observer_peer field | surface:mcp feature:observer feature:compute | ✅ ready | — | — |
| T32 | TS-461 | datawatch compute node observer-free exits 0 | surface:cli feature:observer feature:cli | ✅ ready | — | — |
| T32 | TS-462 | datawatch compute node observer-by-node exits 0 | surface:cli feature:observer feature:cli | ✅ ready | — | — |
| T32 | TS-463 | 5 locale bundles have observer_peers_by_node (or equivalent grouping) keys | surface:locale feature:observer | ✅ ready | — | — |
| T33 | TS-464 | POST /api/autonomous/prds/{id}/plan returns 200 (alias for /decompose) | surface:api feature:automata | ✅ ready | — | — |
| T33 | TS-465 | POST /api/autonomous/prds/{id}/decompose still returns 200 (back-compat alias) | surface:api feature:automata | ✅ ready | — | — |
| T33 | TS-466 | autonomous_prd_decompose MCP tool accepts planning_backend parameter | surface:mcp feature:automata | ✅ ready | — | — |
| T33 | TS-467 | datawatch autonomous prd-plan --help shows prd-plan as canonical command | surface:cli feature:automata feature:cli | ✅ ready | — | — |
| T33 | TS-468 | datawatch autonomous prd-decompose exits 0 (back-compat alias) | surface:cli feature:automata feature:cli | ✅ ready | — | — |
| T33 | TS-469 | GET /api/autonomous/config returns planning_backend key (not decomposition_backend) | surface:api feature:automata | ✅ ready | — | — |
| T33 | TS-470 | YAML autonomous.planning_backend is accepted by config reload | surface:locale feature:automata | ✅ ready | — | — |
| T33 | TS-471 | docs_search "autonomous planning prd-plan" returns autonomous-planning.md | surface:mcp feature:automata feature:howto | ✅ ready | — | — |
| T33 | TS-472 | GET /api/autonomous/prds returns array with status field (not decomposing) | surface:api feature:automata | ✅ ready | — | — |
| T33 | TS-473 | autonomous_prd_list MCP tool returns array | surface:mcp feature:automata | ✅ ready | — | — |
| T33 | TS-474 | datawatch autonomous list exits 0 | surface:cli feature:automata feature:cli | ✅ ready | — | — |
| T33 | TS-475 | 5 locale bundles contain lifecycle_hint_plan key (v7 planning label) | surface:locale feature:automata | ✅ ready | — | — |
| T33 | TS-476 | POST /api/autonomous/prds/{id}/approve returns 200 or 400-approval-required shape | surface:api feature:automata | ✅ ready | — | — |
| T33 | TS-477 | autonomous_prd_approve MCP tool returns error or success shape | surface:mcp feature:automata | ✅ ready | — | — |
| T34 | TS-478 | GET /api/llms/{name}/in_use returns {bindings:[]} shape | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-479 | POST /api/llms/{name}/reassign returns 200 with count field | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-480 | POST /api/llms/{name}/force_delete deletes LLM even with active bindings | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-481 | DELETE /api/llms/{name} returns 409 when active bindings exist | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-482 | POST /api/llms/{name}/refresh_models returns 200 | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-483 | GET /api/llms/{name} response has models array (not single model field) | surface:api feature:llm-registry | ✅ ready | — | — |
| T34 | TS-484 | llm_in_use MCP tool returns bindings shape | surface:mcp feature:llm-registry | ✅ ready | — | — |
| T34 | TS-485 | llm_refresh_models MCP tool returns 200 | surface:mcp feature:llm-registry | ✅ ready | — | — |
| T34 | TS-486 | llm_add_model MCP tool adds model to LLM's models list | surface:mcp feature:llm-registry | ✅ ready | — | — |
| T34 | TS-487 | llm_list_models MCP tool returns models array | surface:mcp feature:llm-registry | ✅ ready | — | — |
| T34 | TS-488 | datawatch llm in-use <name> exits 0 | surface:cli feature:llm-registry feature:cli | ✅ ready | — | — |
| T34 | TS-489 | datawatch llm models list <name> exits 0 | surface:cli feature:llm-registry feature:cli | ✅ ready | — | — |
| T34 | TS-490 | datawatch llm refresh-models <name> exits 0 | surface:cli feature:llm-registry feature:cli | ✅ ready | — | — |
| T34 | TS-491 | 5 locale bundles contain llm_field_enabled_models key | surface:locale feature:llm-registry | ✅ ready | — | — |
| T34 | TS-492 | 5 locale bundles contain llm_in_use_empty key | surface:locale feature:llm-registry | ✅ ready | — | — |
| T34 | TS-493 | docs_search "llm in-use enabled models" returns llm-registry.md in hits | surface:mcp feature:llm-registry feature:howto | ✅ ready | — | — |
| T34 | TS-494 | GET /api/autonomous/prds with type=operational returns filterable results | surface:api feature:automata | ✅ ready | — | — |
| T34 | TS-495 | autonomous_prd_set_type MCP tool sets type field on PRD (fixed proxyJSON bug) | surface:mcp feature:automata | ✅ ready | — | — |
| T34 | TS-496 | autonomous_prd_set_guided_mode MCP tool toggles guided_mode | surface:mcp feature:automata | ✅ ready | — | — |
| T34 | TS-497 | autonomous_prd_set_skills MCP tool sets skills list on PRD | surface:mcp feature:automata | ✅ ready | — | — |
| T34 | TS-498 | autonomous_prd_set_llm MCP tool sets backend+effort on PRD (fixed proxyJSON bug) | surface:mcp feature:automata | ✅ ready | — | — |
| T34 | TS-499 | autonomous_type_list MCP tool returns 4 built-in types (software/research/operational/personal) | surface:mcp feature:automata | ✅ ready | — | — |
| T35 | TS-500 | GET /api/observer/peers/by-node returns by_node+unbound shape | surface:api feature:observer feature:compute | ✅ ready | — | — |
| T35 | TS-501 | datawatch-stats --diag runs 6 probes and exits 0 | surface:cli feature:compute | ✅ ready | — | — |
| T35 | TS-502 | datawatch-stats --datawatch url1,url2 accepts comma-separated parent URLs | surface:cli feature:compute | ✅ ready | — | — |
| T35 | TS-503 | DATAWATCH_PARENTS env var accepted by datawatch-stats | surface:cli feature:compute | ✅ ready | — | — |
| T35 | TS-504 | GET /api/compute/nodes/{name}/detail returns 200 or 503 (never 500) | surface:api feature:compute | ✅ ready | — | — |
| T35 | TS-505 | PUT /api/compute/nodes/{name}/observer-peer sets observer_peer field | surface:api feature:compute feature:observer | ✅ ready | — | — |
| T35 | TS-506 | DELETE /api/compute/nodes/{name}/observer-peer clears observer_peer field | surface:api feature:compute feature:observer | ✅ ready | — | — |
| T35 | TS-507 | PATCH /api/compute/nodes/{name}/enabled toggles node enabled state | surface:api feature:compute | ✅ ready | — | — |
| T35 | TS-508 | datawatch compute node list exits 0 | surface:cli feature:compute feature:cli | ✅ ready | — | — |
| T35 | TS-509 | datawatch compute node observer-free exits 0 and returns JSON | surface:cli feature:compute feature:cli | ✅ ready | — | — |
| T35 | TS-510 | compute_node_list MCP tool returns nodes array | surface:mcp feature:compute | ✅ ready | — | — |
| T35 | TS-511 | compute_node_health MCP tool returns health shape for known node | surface:mcp feature:compute | ✅ ready | — | — |
| T35 | TS-512 | GET /api/push/health returns 200 (push subsystem up) | surface:api feature:push | ✅ ready | — | — |
| T35 | TS-513 | GET /.well-known/unifiedpush returns discovery document shape | surface:api feature:push | ✅ ready | — | — |
| T35 | TS-514 | POST /api/push/register accepts device registration payload | surface:api feature:push | ✅ ready | — | — |
| T35 | TS-515 | 5 locale bundles contain push_topic_alerts key | surface:locale feature:push | ✅ ready | — | — |
| T35 | TS-516 | docs_search "datawatch-stats diag multi-parent" returns compute-nodes.md | surface:mcp feature:compute feature:howto | ✅ ready | — | — |
| T35 | TS-517 | docs_search "push notification session waiting input" returns push-notifications.md | surface:mcp feature:push feature:howto | ✅ ready | — | — |
| T35 | TS-518 | GET /api/migration/compute-kinds returns {nodes:[],supported:[]} shape | surface:api feature:compute | ✅ ready | — | — |
| T35 | TS-519 | GET /api/compute/nodes/{name} response has auto_tags field separate from tags | surface:api feature:compute | ✅ ready | — | — |
| T36 | TS-520 | POST /api/memory/scopes/borrow borrows memory from another scope | surface:api feature:memory | ✅ ready | — | — |
| T36 | TS-521 | POST /api/memory/scopes/seed seeds a scope with initial memories | surface:api feature:memory | ✅ ready | — | — |
| T36 | TS-522 | POST /api/memory/scopes/promote promotes session-local memory to project scope | surface:api feature:memory | ✅ ready | — | — |
| T36 | TS-523 | GET /api/memory/scopes/recall returns memories for requested scope | surface:api feature:memory | ✅ ready | — | — |
| T36 | TS-524 | memory_scope_borrow MCP tool accepts scope+query params | surface:mcp feature:memory | ✅ ready | — | — |
| T36 | TS-525 | memory_scope_promote MCP tool promotes entry to wider scope | surface:mcp feature:memory | ✅ ready | — | — |
| T36 | TS-526 | datawatch memory scope recall --scope project exits 0 | surface:cli feature:memory feature:cli | ✅ ready | — | — |
| T36 | TS-527 | GET /api/secrets/vault/status returns {backend,connected} shape | surface:api feature:secrets | ✅ ready | — | — |
| T36 | TS-528 | GET /api/secrets returns list with scopes field per entry | surface:api feature:secrets | ✅ ready | — | — |
| T36 | TS-529 | POST /api/council/run returns {id,status:running,events_path} shape | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-530 | GET /api/council/runs/{id}/events returns SSE stream or 404 | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-531 | POST /api/council/runs/{id}/cancel returns 200 | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-532 | council_run MCP tool returns id+status shape | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-533 | council_run_cancel MCP tool returns 200 | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-534 | council_persona_oneshot MCP tool returns response text | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-535 | council_persona_draft_start MCP tool creates draft with draft_id | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-536 | council_persona_draft_list MCP tool returns drafts array | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-537 | datawatch council personas exits 0 | surface:cli feature:council feature:cli | ✅ ready | — | — |
| T36 | TS-538 | datawatch council run --async exits 0 and returns run ID | surface:cli feature:council feature:cli | ✅ ready | — | — |
| T36 | TS-539 | GET /api/mcp/tools returns channel bridge tools (dynamic proxy) | surface:api feature:mcp-tools | ✅ ready | — | — |
| T36 | TS-540 | POST /api/mcp/call with tool=get_version returns version string | surface:api feature:mcp-tools | ✅ ready | — | — |
| T36 | TS-541 | POST /api/sessions/{id}/hook-event with PostToolUse payload returns 200 | surface:api feature:sessions feature:hooks | ✅ ready | — | — |
| T36 | TS-542 | GET /api/sessions/{id}/status returns hook_health + state + panels shape | surface:api feature:sessions feature:hooks | ✅ ready | — | — |
| T36 | TS-543 | POST /api/sessions/{id}/hook-event with SessionStart returns 200 | surface:api feature:sessions feature:hooks | ✅ ready | — | — |
| T36 | TS-544 | POST /api/council/personas creates persona with name+llm fields | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-545 | GET /api/council/personas returns personas array | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-546 | docs_search "council async run SSE" returns council-mode.md | surface:mcp feature:council feature:howto | ✅ ready | — | — |
| T36 | TS-547 | docs_search "memory scope hierarchy borrow" returns cross-agent-memory.md | surface:mcp feature:memory feature:howto | ✅ ready | — | — |
| T36 | TS-548 | docs_search "vault secrets backend" returns secrets-manager.md | surface:mcp feature:secrets feature:howto | ✅ ready | — | — |
| T36 | TS-549 | docs_search "channel bridge dynamic proxy" returns mcp-tools.md | surface:mcp feature:mcp-tools feature:howto | ✅ ready | — | — |
| T36 | TS-550 | docs_search "hook event session status" returns sessions-deep-dive.md | surface:mcp feature:sessions feature:howto | ✅ ready | — | — |
| T36 | TS-551 | GET /api/council/config returns config shape with llm_ref field | surface:api feature:council | ✅ ready | — | — |
| T36 | TS-552 | council_config_get MCP tool returns llm_ref+max_parallel fields | surface:mcp feature:council | ✅ ready | — | — |
| T36 | TS-553 | datawatch memory recall "test query" exits 0 | surface:cli feature:memory feature:cli | ✅ ready | — | — |
| T36 | TS-554 | memory_recall MCP tool returns hits array | surface:mcp feature:memory | ✅ ready | — | — |
| T36 | TS-555 | docs_list_howtos returns at least 30 howto paths | surface:mcp feature:howto | ✅ ready | — | — |
| T37 | TS-556 | All TS-001 to TS-555 pass or skip with no blocking failures (full suite) | surface:all feature:all | ✅ ready | ⛔ blocking | — |
| T37 | TS-557 | release-smoke.sh exits 0 with 0 failures | surface:smoke feature:all | ✅ ready | ⛔ blocking | — |
| T37 | TS-558 | docs/testing/master-cookbook.md has no planned stories with status ✅ ready | surface:docs | ✅ ready | — | — |
| T37 | TS-559 | rtk go test ./... passes (all unit tests green) | surface:build | ✅ ready | ⛔ blocking | — |
| T37 | TS-560 | node --check internal/server/web/app.js exits 0 (no JS syntax errors) | surface:build | ✅ ready | ⛔ blocking | — |
| T37 | TS-561 | 5 locale bundles are valid JSON and have equal key counts | surface:locale | ✅ ready | ⛔ blocking | — |
| T37 | TS-562 | docs-index-gen runs without errors (2600+ chunks indexed) | surface:docs | ✅ ready | — | — |
| T37 | TS-563 | scripts/release-smoke.sh §42 howto-existence guard passes for mcp-sampling.md and mcp-elicitation.md | surface:smoke | ✅ ready | — | — |
| T38 | TS-564 | GET /api/federation/peers returns [] on fresh install | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-565 | POST /api/federation/peers creates peer with federation-peer default caps | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-566 | POST /api/federation/peers/{name}/test returns {ok,latency_ms,version} | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-567 | GET /api/federation/groups returns {builtins:[13 items],custom:[]} | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-568 | POST /api/federation/groups creates custom group, persists across reload | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-569 | DELETE /api/federation/groups/monitor returns 403 (builtin protected) | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-570 | Peer token with sessions:list cap → GET /api/sessions returns 200 | surface:api feature:federation feature:cbac | ✅ ready | — | — |
| T38 | TS-571 | Peer token without sessions:write → POST /api/sessions/start returns 403 | surface:api feature:federation feature:cbac | ✅ ready | — | — |
| T38 | TS-572 | Peer token without comm:write → POST /api/mcp/call returns 403 | surface:api feature:federation feature:cbac | ✅ ready | — | — |
| T38 | TS-573 | Unknown token → GET /api/sessions returns 401 | surface:api feature:federation feature:cbac | ✅ ready | — | — |
| T38 | TS-574 | GET /api/federation/sessions fans out to runtime-registered federated peers | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-575 | POST /api/sessions/peer-alpha/sess-123/input proxies to peer /api/sessions/sess-123/input | surface:api feature:federation | ✅ ready | — | — |
| T38 | TS-576 | federation_peer_list MCP tool returns [] on fresh install | surface:mcp feature:federation | ✅ ready | — | — |
| T38 | TS-577 | federation_peer_add MCP tool creates peer | surface:mcp feature:federation | ✅ ready | — | — |
| T38 | TS-578 | federation_peer_test MCP tool returns ok/latency shape | surface:mcp feature:federation | ✅ ready | — | — |
| T38 | TS-579 | federation_group_list MCP tool returns builtin groups | surface:mcp feature:federation | ✅ ready | — | — |
| T38 | TS-580 | federation_group_add MCP tool creates custom group | surface:mcp feature:federation | ✅ ready | — | — |
| T38 | TS-581 | datawatch federation peer list exits 0 | surface:cli feature:federation feature:cli | ✅ ready | — | — |
| T38 | TS-582 | datawatch federation peer add exits 0 | surface:cli feature:federation feature:cli | ✅ ready | — | — |
| T38 | TS-583 | datawatch federation peer delete exits 0 | surface:cli feature:federation feature:cli | ✅ ready | — | — |
| T38 | TS-584 | datawatch federation group list exits 0 | surface:cli feature:federation feature:cli | ✅ ready | — | — |
| T38 | TS-585 | datawatch federation group add exits 0 | surface:cli feature:federation feature:cli | ✅ ready | — | — |
| T38 | TS-586 | "federation peers" comm command returns peer list | surface:comm feature:federation | ✅ ready | — | — |
| T38 | TS-587 | "federation peer add name url" comm command registers peer | surface:comm feature:federation | ✅ ready | — | — |
| T38 | TS-588 | "federation groups" comm command returns group list | surface:comm feature:federation | ✅ ready | — | — |
| T38 | TS-589 | Observer tab shows Federation Peers card with registered peers list | surface:pwa feature:federation | ✅ ready | — | — |
| T38 | TS-590 | Add peer modal in PWA creates peer and refreshes list | surface:pwa feature:federation | ✅ ready | — | — |
| T38 | TS-591 | Peer token viewer → Federation Peers card is read-only (no add/delete buttons) | surface:pwa feature:federation feature:cbac | ✅ ready | — | — |
| T38 | TS-592 | 5 locale bundles contain federation_peers_title key | surface:locale feature:federation | ✅ ready | — | — |
| T38 | TS-593 | 5 locale bundles contain federation_cap_group_label key | surface:locale feature:federation | ✅ ready | — | — |
| T38 | TS-594 | docs_search "federation peer capabilities" returns federation-cbac.md | surface:mcp feature:federation feature:howto | ✅ ready | — | — |
| T39 | TS-595 | GET /api/sessions/aggregated includes entries from federation peers | surface:api feature:multiserver | ✅ ready | — | — |
| T39 | TS-596 | GET /api/autonomous/prds/aggregated includes entries from federation peers | surface:api feature:multiserver | ✅ ready | — | — |
| T39 | TS-597 | GET /api/alerts/aggregated includes entries from federation peers | surface:api feature:multiserver | ✅ ready | — | — |
| T39 | TS-598 | Each aggregated item has server field populated | surface:api feature:multiserver | ✅ ready | — | — |
| T39 | TS-599 | PWA server picker shows federation peers with distinct icon | surface:pwa feature:multiserver | ✅ ready | — | — |
| T39 | TS-600 | PWA Sessions All mode shows cards from federation peers with server badge | surface:pwa feature:multiserver | ✅ ready | — | — |
| T39 | TS-601 | PWA input on remote session proxies through /api/sessions/{peer}/{id}/input | surface:pwa feature:multiserver | ✅ ready | — | — |
| T39 | TS-602 | PWA Automata All mode shows PRDs from federation peers | surface:pwa feature:multiserver | ✅ ready | — | — |
| T39 | TS-603 | PWA Alerts All mode shows alerts from federation peers | surface:pwa feature:multiserver | ✅ ready | — | — |
| T39 | TS-604 | list_sessions MCP tool result includes server field on each item | surface:mcp feature:multiserver | ✅ ready | — | — |
| T39 | TS-605 | datawatch session list --all-servers includes remote sessions | surface:cli feature:multiserver feature:cli | ✅ ready | — | — |
| T39 | TS-606 | "sessions all" comm command returns aggregated list with server field | surface:comm feature:multiserver | ✅ ready | — | — |
| T39 | TS-607 | 5 locale bundles contain server_picker_federation_peer key | surface:locale feature:multiserver | ✅ ready | — | — |
| T39 | TS-608 | 5 locale bundles contain session_server_badge key | surface:locale feature:multiserver | ✅ ready | — | — |
| T40 | TS-609 | POST compute node routing:direct succeeds; GET shows routing field | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-610 | POST routing:teleportation (invalid) returns 400 | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-611 | POST routing:docker-network missing image field returns 400 | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-612 | POST routing:docker-network creates Docker network after probe | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-613 | POST routing:docker-network launches container on probe with auto_start | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-614 | Health re-probe on docker-network node does not spawn extra container | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-615 | GET /detail on docker-network node returns container_running field | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-616 | DELETE docker-network node tears down container | surface:api feature:routing group:routing-v8 parallel:ok conflict:docker | ✅ ready | — | — |
| T40 | TS-617 | POST routing:datawatch-proxy missing peer field returns 400 | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-618 | POST routing:datawatch-proxy node succeeds against registered peer | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-619 | Peer daemon /api/proxy/llm/{name} route is reachable | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-620 | v8.0 smoke: daemon health returns 200 with status:ok | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | ⛔ blocking | — |
| T40 | TS-621 | v8.0 smoke: compute node REST CRUD includes routing field | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-622 | v8.0 smoke: MCP SSE connects without 401 | surface:mcp feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-623 | v8.0 smoke: PWA root returns HTML with Datawatch title | surface:pwa feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-624 | v8.0 smoke: unknown token on MCP SSE returns 401 | surface:mcp feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-625 | POST compute node with probe=skip query param skips connectivity check | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T40 | TS-626 | POST routing:k8s-sidecar returns 400 (not yet supported) | surface:api feature:routing group:routing-v8 parallel:ok | ✅ ready | — | — |
| T41 | TS-627 | GET /api/alert-rules returns 200 and rules array | surface:api feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-628 | POST /api/alert-rules creates rule; GET confirms it; DELETE cleans up | surface:api feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-629 | datawatch alert-rules list exits 0 | surface:cli feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-630 | datawatch alert-rules add exits 0; delete cleans up | surface:cli feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-631 | POST /api/alert-rules/{name}/enable and /disable return ok | surface:api feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-632 | GET /api/alert-rules/firings returns 200 and firings array | surface:api feature:alert-rules group:alert-rules-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-633 | GET /api/plugins/browse?registry=community returns 200 | surface:api feature:plugin-install group:community-registry-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-634 | datawatch plugins browse-registry exits with usage if no registry arg | surface:cli feature:plugin-install group:community-registry-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-635 | datawatch skills registry list includes community registry | surface:cli feature:community-registry group:community-registry-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-636 | GET /api/skills/registries returns community as first registry entry | surface:api feature:community-registry group:community-registry-v8.1 parallel:ok | ✅ ready | — | — |
| T41 | TS-637 | Sessions view renders list of active sessions | surface:pwa feature:sessions group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-638 | Alerts view renders alert feed | surface:pwa feature:alerts group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-639 | Settings General tab reachable | surface:pwa feature:config group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-640 | Settings LLM tab: backend list visible | surface:pwa feature:config group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-641 | Settings Comms tab reachable | surface:pwa feature:config group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-642 | Settings Automata tab reachable | surface:pwa feature:config group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-643 | Observer view loads without error | surface:pwa feature:observer group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-644 | Autonomous/Automata view renders | surface:pwa feature:automata group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-645 | Dashboard stat strip visible | surface:pwa feature:bootstrap group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T41 | TS-646 | Dark/light theme toggle persists across reload | surface:pwa feature:config group:pwa-v8.8 conflict:pwa | ✅ ready | — | — |
| T42 | TS-647 | GET /api/config goose section includes provider, model, api_key_ref, channel_enabled fields | surface:api feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-648 | PUT /api/config {goose.provider:"anthropic"} round-trips: GET returns anthropic | surface:api feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-649 | PUT /api/config {goose.model:"claude-sonnet-4-6"} round-trips via GET | surface:api feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-650 | PUT /api/config {goose.channel_enabled:true} round-trips: GET returns true | surface:api feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-651 | config_set MCP tool goose.provider=openai updates config (requires allow_self_config) | surface:mcp feature:goose group:goose conflict:selfconfig | ✅ ready | — | — |
| T42 | TS-652 | datawatch config set goose.model gpt-4o exits 0; GET /api/config confirms value | surface:cli feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-653 | Settings UI LLM tab shows Goose (Block) section with 6 fields (enabled/binary/provider/model/api_key_ref/channel_enabled) | surface:pwa feature:goose group:goose | ✅ ready | — | — |
| T42 | TS-654 | goose backend unit tests: 22 tests pass (providerKeyEnvVar, shellQuote, gooseEnvPrefix all branches, setters) | surface:unit feature:goose group:goose parallel:ok | ✅ ready | — | — |
| T42 | TS-655 | goose session launched with provider/model set injects GOOSE_PROVIDER, GOOSE_MODEL env vars | surface:live feature:goose group:goose conflict:goose-installed | 📋 pending-live | — | requires goose binary |
| T42 | TS-656 | goose-prompt session with provider+api_key_ref completes DATAWATCH_COMPLETE detection | surface:live feature:goose group:goose conflict:goose-installed | 📋 pending-live | — | requires goose binary + valid API key |
| T42 | TS-657 | goose session with channel_enabled=true has GOOSE_MCP__DATAWATCH__* in env | surface:live feature:goose group:goose conflict:goose-installed | 📋 pending-live | — | requires goose binary |
| T43 | TS-658 | GET /api/config vision section includes enabled, backend, endpoint, api_key, model, default_prompt, max_image_bytes | surface:api feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-659 | PUT /api/config {vision.enabled:true, vision.backend:"ollama", vision.model:"llava"} round-trips via GET | surface:api feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-660 | config_set MCP tool vision.model=moondream updates config | surface:mcp feature:vision group:vision conflict:selfconfig | ✅ ready | — | — |
| T43 | TS-661 | datawatch config set vision.backend openai exits 0; GET confirms value | surface:cli feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-662 | Settings UI LLM tab shows Vision section with 7 fields (enabled/backend/endpoint/api_key/model/default_prompt/max_image_bytes) | surface:pwa feature:vision group:vision | ✅ ready | — | — |
| T43 | TS-663 | vision service unit tests: 10 tests pass (New validation, Describe size limit/unknown backend, ollama happy/non-200/empty, openai happy/empty-choices/non-200) | surface:unit feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-664 | POST /api/vision/describe unit tests: 6 tests pass (503 no visioner, 405 wrong method, 200+JSON, 400 missing field, 502 error, mime coverage) | surface:unit feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-665 | skills manifest unit tests: 4 tests pass (accepts_images true/false/default, no Extra leak) | surface:unit feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-666 | router vision injection unit tests: 5 tests pass (remember: injection, plain text, non-command regression) | surface:unit feature:vision group:vision parallel:ok | ✅ ready | — | — |
| T43 | TS-667 | POST /api/vision/describe with real ollama+llava returns non-empty description for a PNG | surface:live feature:vision group:vision conflict:ollama-llava | 📋 pending-live | — | requires ollama with llava model |
| T43 | TS-668 | send image attachment via comms channel; session output contains [image: <description>] prefix | surface:live feature:vision group:vision conflict:ollama-llava | 📋 pending-live | — | requires running daemon + vision enabled + comms channel with image support |
| T43 | TS-669 | skill with accepts_images:true receives image context injected into task text | surface:live feature:vision group:vision conflict:ollama-llava | 📋 pending-live | — | requires running daemon + vision enabled + skill with accepts_images:true |
| T43 | TS-670 | POST /api/council/run with image_path prepends description to all persona proposals | surface:live feature:vision group:vision conflict:ollama-llava | 📋 pending-live | — | requires running daemon + vision enabled + valid local image path |

---

## T44 — v8.25.0 Automata UI improvements (BUG-A, BUG-B, spec expand, status graphs, cancel, View Sessions)

| T-Sprint | Story ID | Description | Tags | Status | Notes |
|---|---|---|---|---|---|
| T44 | TS-671 | PWA: automata list "Stories & tasks" task click does not collapse panel (BUG-A) | surface:pwa feature:automata conflict:pwa | 📋 pending | Open automata list → expand "Stories & tasks" on a card → click a task row → panel must remain open |
| T44 | TS-672 | PWA: automata detail Stories tab task expand works on first click (BUG-B) | surface:pwa feature:automata conflict:pwa | 📋 pending | Open automaton detail → Stories tab → click ▶ triangle on a task → must expand immediately without navigating away |
| T44 | TS-673 | PWA: automata detail header spec expand — "show full" shows complete spec inline | surface:pwa feature:automata conflict:pwa | 📋 pending | Create automaton with spec > 280 chars → open detail → header shows truncated spec + "show full" link → click "show full" → full spec appears; "collapse" restores truncated view |
| T44 | TS-674 | API: GET /api/autonomous/prds/{id} — stories field present and each story has status field (TS-700 regression guard) | surface:api feature:automata | ✅ ready | Covered by autonomous_story_status_test.go TS-700/TS-701; listed here for master-cookbook traceability |
| T44 | TS-675 | PWA: automata detail header status graphs visible when status=running | surface:pwa feature:automata conflict:pwa | 📋 pending | Create + decompose + approve + run an automaton (requires LLM) → while running: header shows progress card with decompose indicator, story count, task count, per-story progress bars |
| T44 | TS-676 | PWA: automata detail status graphs compute row populated when observer envelope present | surface:api feature:automata feature:compute | 📋 pending | Status graphs row shows CPU%/RSS for active story when GET /api/observer/envelopes returns matching session_id |
| T44 | TS-677 | PWA: automata detail Cancel button visible in toolbar when status=running | surface:pwa feature:automata conflict:pwa | 📋 pending | While automaton is running: Cancel button must be visible in the persistent header toolbar (not only in the active session card) |
| T44 | TS-678 | PWA: automata detail ⋯ Edit dropdown contains "View Sessions" item | surface:pwa feature:automata conflict:pwa | 📋 pending | Open any automaton detail → click ⋯ Edit → dropdown must contain "→ View Sessions" item |
| T44 | TS-679 | Locale: all 8 new v8.25.0 keys present in all 5 bundles (TestLocales guard) | surface:unit feature:locale | ✅ ready | Covered by v5280_locales_test.go mustHave slice — automata_sg_*, automata_spec_*, automata_actions_view_sessions |

---

## T45 — v9.0.0 Memory Lifecycle, Executor Resilience, Per-Story LLM, Per-Guardrail Approve

| T-Sprint | Story ID | Description | Tags | Status | Notes |
|---|---|---|---|---|---|
| T45 | TS-680 | POST /api/memory/scopes/save writes a memory to a named scope (BL385) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-681 | POST /api/memory/scopes/delete removes scoped entry by id (BL385) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-682 | GET /api/memory/scopes/inventory returns scope row counts dict (BL386 Phase 5) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-683 | POST /api/memory/scopes/archive-import accepts valid request (BL386 Phase 3) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-684 | GET /api/autonomous/prds/{id}/memory-report returns prd_id field (BL386/BL387) | surface:api feature:memory feature:automata group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-685 | DELETE /api/autonomous/prds/{id}?memory_strategy=archive deletes with archive (BL386) | surface:api feature:memory feature:automata group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-686 | GET /api/memory/scopes/recall with prd_id param returns 200 (BL385 enhanced recall) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-687 | POST /api/autonomous/prds with memory_seed.from_prds cross-seeding accepted (BL387) | surface:api feature:memory feature:automata group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-688 | POST /api/sessions/{id}/guardrail/{name}/approve returns 200 or 404 (v8.33.3) | surface:api feature:guardrail group:guardrail-approve-v9 parallel:ok | ✅ ready | — |
| T45 | TS-689 | executor_resume_test.go: 4 TestExecutorResume tests pass (v8.33.8) | surface:unit feature:automata group:executor-resume-v9 parallel:ok | ✅ ready | — |
| T45 | TS-690 | PATCH /api/autonomous/prds/{id} set_story_llm action accepted (BL381) | surface:api feature:automata group:per-story-llm-v9 parallel:ok | ✅ ready | — |
| T45 | TS-691 | scoped save + recall round-trip: content written via save then found via recall (BL385) | surface:api feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-692 | autonomous_prd_set_story_llm MCP tool exists and is callable (BL381) | surface:mcp feature:automata group:per-story-llm-v9 parallel:ok | ✅ ready | — |
| T45 | TS-693 | memory_scope_recall MCP tool accepts prd_id parameter (BL385) | surface:mcp feature:memory group:memory-lifecycle-v9 parallel:ok | ✅ ready | — |
| T45 | TS-694 | memory-scope PWA dashboard tile visible when memory is enabled (BL387 Phase 3) | surface:pwa feature:memory group:memory-lifecycle-v9 conflict:pwa | 📋 pending | needs pwa/TS-694.mjs |

## T46 — v9.0.0 Parallel LLM Execution (BL370)

| Sprint | TS# | Description | Tags | Status | Notes |
|--------|-----|-------------|------|--------|-------|
| T46 | TS-695 | BL370: parallel Automata with two Ollama compute nodes; simultaneous health+detail stats from both mid-run | surface:api feature:automata feature:compute group:parallel-llm-v9 conflict:llm parallel:ok | ✅ ready | Requires TEST_OLLAMA_HOST + TEST_OLLAMA2_HOST (two Ollama servers); skips if node B unreachable |

## T47 — v9.0.0 B102–B106 UI Features

| Sprint | TS# | Description | Tags | Status | Notes |
|--------|-----|-------------|------|--------|-------|
| T47 | TS-696 | B102: session detail returns valid JSON after hook Stop; files_touched shape correct | surface:api feature:sessions group:b102-files-touched-v9 parallel:ok | ✅ ready | No LLM needed |
| T47 | TS-697 | B106: GET /api/files/download?inline=1 returns content without Content-Disposition attachment header | surface:api feature:files group:b106-file-viewer-v9 parallel:ok | ✅ ready | Requires root_path-accessible file |
| T47 | TS-698 | B106: GET /api/files/download (no inline) returns Content-Disposition: attachment header | surface:api feature:files group:b106-file-viewer-v9 parallel:ok | ✅ ready | — |
| T47 | TS-699 | B103: POST /api/autonomous/prds/{id}/decompose/stream SSE endpoint reachable (202 or 200) | surface:api feature:automata group:b103-live-updates-v9 parallel:ok | ✅ ready | No LLM needed |
| T47 | TS-700 | B104: GET /api/autonomous/prds/{id} detail response has status field | surface:api feature:automata group:b104-status-parity-v9 parallel:ok | ✅ ready | — |
| T47 | TS-701 | B105: GET /api/autonomous/prds list includes completed items; ?status= filter accepted | surface:api feature:automata group:b105-filter-badges-v9 parallel:ok | ✅ ready | — |
| T47 | TS-702 | B102: PRD stories/tasks have files field when LLM decompose ran | surface:api feature:automata group:b102-files-touched-v9 conflict:llm parallel:ok | ✅ ready | conflict:llm for full check |
| T47 | TS-703 | B104/B105: automata status locale keys present in all 5 locale bundles | surface:locale feature:automata group:b104-status-parity-v9 parallel:ok | ✅ ready | Keys may be added in future sprint |
| T47 | TS-704 | B106: _showFileViewer and _fileChip functions present in app.js (static check) | surface:pwa feature:automata group:b106-file-viewer-v9 parallel:ok | ✅ ready | Static analysis — no server needed |
| T47 | TS-705 | B102: files_touched paths are absolute (start with /) after hook Stop in git repo | surface:api feature:sessions group:b102-files-touched-v9 parallel:ok | ✅ ready | Uses repo root as project_dir |
| T47 | TS-779 | Full Automaton lifecycle: decompose→approve→run→verify→complete; asserts no task ever has two live sessions across a retry (2026-09-22 session-leak regression guard) | surface:api feature:automata feature:journey conflict:llm | ✅ ready | — | See docs/flow/task-session-reconcile-flow.md |
| T47 | TS-780 | Automaton directory scope: set_dirs round-trip (write_dirs/read_dirs) and relative-dir rejection | surface:api feature:automata | ✅ ready | — | Scope boundary for workers and planner |
| T47 | TS-781 | detection.alert_settle / alert_repeat config round-trip (REST) | surface:api feature:config | ✅ ready | — | Needs-input alert gating |
| T47 | TS-782 | Capacity surface: GET /api/capacity shape, capacity config round-trip, node max_concurrent_sessions -> pool limit, PRD priority | surface:api feature:automata feature:capacity feature:config conflict:llm | ✅ ready | — | See docs/howto/automata-capacity.md |
| T47 | TS-783 | Two Automata on a capacity-1 node: peak 1 lease, no capacity failures, both terminal | surface:api feature:automata feature:capacity conflict:llm | ✅ ready | Ollama at TEST_OLLAMA_HOST with qwen3:8b | See docs/flow/automata-capacity-flow.md |

---

## Bug Workflow

When a test fails, follow this workflow. The runner does steps 1–2 automatically.
Claude handles steps 3–6 while running tests.

### Step 1 — Failure captured

The runner writes every `ko()` to `runs/YYYY-MM-DD-NNN/failures.jsonl`:
```json
{"story":"TS-042","desc":"memory recall did not return stored entry","tags":"surface:api feature:memory","blocking":false,"evidence":"...","timestamp":"2026-05-13T..."}
```

Blocking failures also print `FAIL_BLOCKING` on stdout, triggering immediate pause if `--fail-fast-blocking` was set.

### Step 2 — Plan updated

Mark the story in `v7.0.0/plan.md` and this cookbook: `✅ ready` → `🔴 failed`.

### Step 3 — BL filed (agent-spawned)

For each entry in `failures.jsonl`, spawn or run an agent to file a backlog item:

**Classification rules:**
| Condition | Severity | BL label |
|-----------|----------|----------|
| `blocking:true` | P0 — release blocker | `bug:release-blocker` |
| auth/health/daemon | P1 — critical | `bug:critical` |
| feature regression | P2 — major | `bug:major` |
| parity gap | P2 — major | `parity-gap` |
| cosmetic/skip reason | P3 — minor | `bug:minor` |

**BL entry format:**
```
**BL###** — [TS-NNN failing: short description]

Surface: <from tags>
Feature: <from tags>
Blocking: yes/no
Evidence: docs/testing/runs/YYYY-MM-DD-NNN/evidence/TS-NNN/
Story: docs/testing/v7.0.0/plan.md#TS-NNN

Steps to reproduce:
  bash scripts/run-tests.sh --story=TS-NNN

Expected: <from plan.md story Expected section>
Actual: <from failures.jsonl desc field>
```

### Step 4 — Fix (blocking bugs immediately, others queued)

**Blocking bug (`blocking:true`):** fix before continuing.
- Runner exits 2, halted at `$CURRENT_STORY`
- Fix the code, commit with `fix(BL###): ...`
- Update CHANGELOG, plan.md story status → 🔧 in-progress
- Rerun from where it stopped: `bash scripts/run-tests.sh --resume-from=TS-NNN`

**Non-blocking bug:** queue in backlog, continue running remaining stories.
- Runner continues automatically
- Fix in a follow-up commit after full run completes

### Step 5 — Retest

```bash
# Single story after fix
bash scripts/run-tests.sh --story=TS-NNN

# Resume from blocker after fix
bash scripts/run-tests.sh --resume-from=TS-NNN --fail-fast-blocking

# Full rerun
bash scripts/run-tests.sh
```

### Step 6 — Close

- Story status in plan.md + cookbook: `🔴 failed` → `✅ passed`
- Close or resolve BL entry with fix commit SHA + retest run date
- Update `CHANGELOG.md` entry for the release with the fixed BL numbers

---

## Runner Quick Reference

```bash
# Full run (all 40 sprints)
bash scripts/run-tests.sh

# Single story
bash scripts/run-tests.sh --story=TS-042

# Resume after fixing a blocker at TS-005
bash scripts/run-tests.sh --resume-from=TS-005

# Halt on first blocker (CI mode)
bash scripts/run-tests.sh --fail-fast-blocking

# Surface or feature slice
bash scripts/run-tests.sh --surface=api
bash scripts/run-tests.sh --feature=memory

# Specific sprint
bash scripts/run-tests.sh --sprint=T18
bash scripts/run-tests.sh --sprint=T19
bash scripts/run-tests.sh --sprint=T20

# Skip external-dependency tests
bash scripts/run-tests.sh --skip-conflict=llm --skip-conflict=signal --skip-conflict=tailscale

# Cost-gated tests (requires live LLM backend)
DW_MAJOR=1 bash scripts/run-tests.sh

# Exit codes
# 0 — all passed/skipped
# 1 — failures (non-blocking)
# 2 — blocking failure halted (fix + --resume-from)
```
