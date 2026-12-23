---
docs:
  index: true
  topics: [mcp, tools, automation, integrations]
exec_params: []
exec_steps:
  - tool: get_version
    description: Confirm the MCP surface is reachable + report the daemon version
    args: {}
    read_only: true
  - tool: list_sessions
    description: Smoke the most-used MCP tool against the live registry
    args: {}
    read_only: true
  - tool: get_alerts
    description: Show any pending operator alerts (none = healthy)
    args: {}
    read_only: true
---
# How-to: MCP tools — drive datawatch from Claude / Cursor / any MCP host

Datawatch exposes its operator surface as MCP tools — every REST
endpoint has a matching MCP tool name. Wire datawatch into your AI
client of choice and the LLM can call session_start, secrets_get,
council_run, observer_envelopes, etc. directly.

## What it is

The Model Context Protocol (MCP) is Anthropic's open spec for
LLM-to-tool wiring. Datawatch ships an MCP server that:

- Speaks stdio MCP (for claude-code MCP, Cursor, opencode-acp).
- Mirrors every REST endpoint as a typed tool.
- Audit-logs every invocation through the same path as REST + CLI.

Live tool catalogue at `https://localhost:8443/api/mcp/docs`.
It lists every tool the daemon has registered.

## Base requirements

- `datawatch start` — daemon up.
- An MCP host (any of):
  - **claude-code MCP** — Claude Code CLI.
  - **Cursor** — IDE with MCP support.
  - **opencode-acp** — opencode's ACP protocol bridges into MCP.
  - **Custom** — anything that speaks stdio MCP.

## Setup

In `~/.datawatch/datawatch.yaml`:

```yaml
mcp:
  enabled: true                       # default: true
  per_tool_acl:                       # optional; default: every tool exposed
    secrets_get: [session:approved]
    council_run: [operator]
```

`datawatch reload` to apply.

For the MCP host, point at the daemon's stdio entry:

```json
{
  "mcpServers": {
    "datawatch": {
      "command": "datawatch",
      "args": ["mcp"],
      "env": {
        "DATAWATCH_TOKEN": "<your bearer>",
        "DATAWATCH_URL": "https://localhost:8443"
      }
    }
  }
}
```

(In claude-code: `claude mcp add datawatch -- datawatch mcp`.)

## Two happy paths

### 4a. Happy path — CLI

```sh
# 1. Confirm the MCP server is reachable + lists tools.
datawatch mcp list
#  → 47 tools exposed:
#      session_start, session_get, session_list, ...
#      secrets_list, secrets_get, secrets_set, ...
#      council_personas, council_run, ...
#      observer_envelopes, observer_peers, ...

# 2. Inspect a tool's schema.
datawatch mcp docs session_start
#  → name: session_start
#    args: { backend: string, task: string, project_dir?: string,
#            profile?: string, model?: string, effort?: string }
#    returns: Session object

# 3. Invoke a tool one-shot from CLI (debugging / scripting).
datawatch mcp call session_list '{}'
#  → [ { full_id: "...", state: "running", ... }, ... ]

datawatch mcp call session_start \
  '{"backend":"ollama","task":"hello","project_dir":"/tmp"}'
```

### 4b. Happy path — PWA

The PWA isn't an MCP host (it's the operator's UI); it links to the
catalogue:

1. Settings → About → **MCP Tools** row → click `/api/mcp/docs`.
2. The catalogue page lists every tool with name + args schema +
   return shape + a "try" button.
3. Try button opens a JSON-args editor; submit invokes the tool
   against the daemon and shows the response inline. Audit-logged
   like any other call.

## Lifecycle event subscriptions (BL427)

`autonomous_subscribe`, `autonomous_unsubscribe` and
`autonomous_subscriptions` manage persisted Automaton (PRD/task)
lifecycle-event subscriptions: when an event fires, the daemon delivers it to
the subscription's sink.

| Tool | Proxies | Purpose |
|---|---|---|
| `autonomous_subscribe` | `POST /api/autonomous/subscriptions` | Register a subscription: `kinds` (e.g. `task.session_started,prd.blocked`) and/or `level` (`prd`|`task`), optional `prd_id`/`task_id` scope, `sink_type` + `sink_target` (`comm`, `session`, `topic`, `alert`), optional `action_text` (send_input into a session sink), `one_shot`, `coalesce`, `expires_in_seconds` |
| `autonomous_unsubscribe` | `DELETE /api/autonomous/subscriptions/{id}` | Remove one subscription by id (404 for unknown ids) |
| `autonomous_subscriptions` | `GET /api/autonomous/subscriptions` | List subscriptions, optional `owner` filter |

The same surface over CLI (handy for one-off setups from a shell):

```
datawatch autonomous subscribe --task <id> --on session_started \
  --send "Task started, build is running." --sink session --target <session-id> --one-shot
datawatch autonomous subscribe --on prd.blocked --sink comm --target my-router
datawatch autonomous subscriptions [--owner operator]
datawatch autonomous unsubscribe <id>
```

The CLI's `--on` shorthand words map to task kinds (`session_started` →
`task.session_started`); full kinds pass through. `--send` is the
send_input action (session sinks only) and is one-shot by default when `--task`
is given.

## Other channels

### 5a. Mobile (Compose Multiplatform)

Same `/api/mcp/docs` link in Settings → About. View-only — no
in-app MCP host.

### 5b. REST

```sh
# Catalogue.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/mcp/docs

# Invoke a tool one-shot.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"task":"hello","backend":"ollama","project_dir":"/tmp"}' \
  $BASE/api/mcp/session_start
```

REST `POST /api/mcp/<tool>` accepts the tool's args as JSON body and
returns the same response the MCP host would see. Useful as a
non-stdio path for clients that can't speak MCP directly.

### 5c. MCP — the operator-canonical surface

```jsonc
// Inside an MCP host like claude-code or Cursor:
// (operator types) "List my running datawatch sessions, then start one against ollama with task 'hello'"

// (LLM calls) session_list({})
//   → returns array of sessions
// (LLM calls) session_start({"backend":"ollama","task":"hello","project_dir":"/tmp"})
//   → returns the new session object
// (LLM responds with summary)
```

Tool names follow `<resource>_<verb>` (e.g. `session_start`,
`secrets_get`, `council_run`, `observer_envelopes`,
`autonomous_decompose`).

### 5d. Comm channel

```
You: mcp list
Bot: 47 tools available; full catalogue at https://your-host/api/mcp/docs

You: mcp call session_list {}
Bot: <returns formatted list>
```

`mcp call` is operator-gated to private chats (sensitive tools shouldn't
fire from group rooms).

### 5e. YAML

`mcp.*` block:

```yaml
mcp:
  enabled: true
  per_tool_acl:                       # default: empty = all tools open
    secrets_get:    [session:approved, cli:operator]
    secrets_set:    [cli:operator]
    council_run:    [operator]
    sessions_kill:  [cli:operator, plugin:scheduler]
  rate_limit_per_caller: 60           # invocations per minute per caller
```

ACL rules use the same scope syntax as the secrets manager
(`plugin:<name>`, `session:<state>`, `cli:operator`, `chat:<channel>`).

## Diagram

```
  ┌──────────────────────┐    ┌──────────────────────┐
  │ MCP host             │    │ MCP host             │
  │  (claude-code, Cursor│    │  (custom)            │
  │   opencode-acp)      │    │                      │
  └─────────┬────────────┘    └──────────┬───────────┘
            │ stdio MCP                  │ stdio MCP
            └──────────┬─────────────────┘
                       ▼
             ┌──────────────────────┐
             │ datawatch mcp server │
             │  (47+ tools)         │
             └──────────┬───────────┘
                        │ same audit-log + ACL as REST
                        ▼
             ┌──────────────────────┐
             │ Daemon core          │
             │ (sessions / secrets /│
             │  council / observer  │
             │  / automata / ...)   │
             └──────────────────────┘
```

## Channel bridge — dynamic MCP proxy

The `datawatch-channel` binary bridges the daemon's MCP tools into Claude
Code (and any other MCP-aware host). Since v7.0.0 it operates as a
**fully dynamic proxy** — it no longer contains hardcoded tool stubs.

### How it works

On connection, the bridge calls `GET /api/mcp/tools` to discover every
tool the daemon currently exposes, then registers forwarding handlers
that call `POST /api/mcp/call`. Any new daemon tool automatically appears
in Claude Code sessions with zero bridge changes.

```
Claude Code ←── MCP ──→ datawatch-channel ←── REST ──→ daemon
                          GET /api/mcp/tools        (discover)
                          POST /api/mcp/call         (dispatch)
```

### Auto-install

The daemon auto-installs `datawatch-channel` from the release asset at
startup if it isn't already present:

```
~/.datawatch/channel/datawatch-channel   ← auto-installed on first run
```

Run `datawatch setup channel` to force a reinstall. The daemon log shows:
```
[channel] installed datawatch-channel v7.x.x to ~/.datawatch/channel/
[channel] using Go bridge (dynamic proxy)
```

### Proxy endpoints (daemon-side)

| Endpoint | Description |
|---|---|
| `GET /api/mcp/tools` | Returns full tool manifest (all registered MCP tools) |
| `POST /api/mcp/call` | Dispatches a named tool call; returns result JSON |

Both are loopback-only and on the TLS bypass list (no token needed from `localhost`).

### Verifying the bridge is active

```sh
datawatch mcp status
# → bridge: Go dynamic proxy (v7.x.x)
#   tools discovered: 247

# From Claude Code:
# /mcp status  →  shows datawatch server connected with N tools
```

## Common pitfalls

- **MCP host can't find datawatch.** Verify `command` resolves to the
  binary on the host's PATH. `which datawatch` from the same shell
  the MCP host is started in.
- **Tool calls return 401.** `DATAWATCH_TOKEN` env var missing or
  wrong. First work out **which** file the bridge is using, because the two
  daemon-written `.mcp.json` variants carry different credentials:
  - For **your own MCP host config**, check whether the daemon's bearer was
    rotated or regenerated — then reset it via `datawatch token rotate`
    and update the host config.
  - For the **per-session** `<project_dir>/.mcp.json`, the token is that
    session's scoped, short-lived credential (it is **not** the long-lived
    `server.token`) and it is revoked when that session ends
    ([howto/federation-cbac](federation-cbac.md)). A 401 from a leftover
    file whose session is over is dead-credential behaviour: start a
    session (the daemon rewrites the file with the starting session's
    credential) or use a live session's bridge.
  - For the **instance-level** `<data_dir>/.mcp.json`, the token is an
    **instance-scoped, short-lived credential** (the `session-default`
    group by default, valid about an hour) — not the daemon's long-lived
    `server.token`, which is **no longer written there**. It is refreshed
    when a session starts and revoked when no live session remains (the
    file may even have been removed by then), so a 401 there means the
    credential expired or was revoked — or the daemon is not reachable.
    Start a session (the write is refreshed at launch) or use a
    live session's bridge; for standing access, point your own MCP host
    config at the daemon with the daemon's bearer or a federation peer
    token. `datawatch token rotate` no longer helps this file: the
    instance write does not use a rotated admin token. Do not write the
    daemon's `server.token` back into that file.
  Capability model: [howto/federation-cbac](federation-cbac.md).
- **ACL denies a call.** Daemon returns the denied scope set; check
  `mcp.per_tool_acl` and adjust.
- **Tool not in catalogue but in the docs.** A new tool was added;
  restart the MCP host so it re-fetches the catalogue.
- **Rate-limit hits.** Bump `rate_limit_per_caller` for known-safe
  callers (e.g. an autonomous executor that legitimately needs to
  fire many calls per minute).

Before a Claude session starts, the daemon removes its own stale `datawatch`
entry from the user-level MCP file (`~/.mcp.json`). An entry is stale when it
runs a `.js` bridge whose file no longer exists. The daemon does this only when
it runs with the default data folder (`~/.datawatch`); it never writes that
file otherwise and never touches other servers.

## Linked references

- See also: [`secrets-manager.md`](secrets-manager.md) — secrets ACL syntax.
- See also: [`autonomous-planning.md`](autonomous-planning.md) — `autonomous_*` tools.
- See also: [`council-mode.md`](council-mode.md) — `council_*` tools.
- Architecture: `../architecture-overview.md` § MCP server.
- Live catalogue: `https://localhost:8443/api/mcp/docs`.

## Screenshots needed (operator weekend pass)

- [ ] `/api/mcp/docs` rendered tool catalogue (PWA browser view)
- [ ] claude-code with datawatch MCP host wired (`claude mcp list` output)
- [ ] Cursor with datawatch MCP host configured (settings JSON)
- [ ] An LLM-driven session_start round-trip (LLM ⇄ MCP ⇄ daemon log)

---

## See also

- [datawatch-definitions](../datawatch-definitions.md)
- [howto/sessions-deep-dive](sessions-deep-dive.md)
- [howto/autonomous-planning](autonomous-planning.md)
- [api/sessions](../api/sessions.md)
- [mcp](../mcp.md)
