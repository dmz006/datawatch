# Command Reference

All commands are sent as plain text messages in the configured Signal group,
or via any other enabled messaging backend (Telegram, Matrix, Discord, Slack, Twilio, DNS channel).

> **DNS channel note:** All commands below work over DNS except `attach` (requires interactive terminal)
> and `history` (response may exceed DNS size limits). DNS commands are encoded as TXT queries;
> see [messaging-backends.md](messaging-backends.md#dns-channel-covert) for the wire format.

---

## Session ID Format

Session IDs are 4 hexadecimal characters (e.g., `a3f2`). They are randomly generated when a session starts and are unique per hostname. The full session identifier is `<hostname>-<id>` (e.g., `myserver-a3f2`), but most commands accept the short 4-character form.

---

## Hostname Prefix

Every reply from `datawatch` is prefixed with `[hostname]` to identify which machine is responding. When multiple machines share a group, each machine replies to commands independently.

Example: `[laptop][a3f2] Started session for: write unit tests`

---

## Commands

### `new: <task>`

Start a new `claude-code` session with the given task description.

**Syntax:** `new: <task description>`

**Example:**
```
new: refactor the authentication module to use JWT
```

**Response:**
```
[myserver][a3f2] Started session for: refactor the authentication module to use JWT
Tmux: cs-myserver-a3f2
Attach: tmux attach -t cs-myserver-a3f2
```

**Notes:**
- Add `model=<name>` before the task to name the model: `new: model=sonnet: refactor auth`. An empty `model=` is rejected with a reply asking for a value. With no model, the daemon falls back to the LLM row's model, then the global planning model, and refuses a `claude-code` start only if all are empty (see [explicit model policy](howto/explicit-model-policy.md))
- The task is passed directly to `claude-code` as the prompt
- A tmux session is created named `cs-<hostname>-<id>`
- Output is logged to `~/.datawatch/logs/<hostname>-<id>.log`

---

### `list`

List all sessions on this machine and their current state.

**Syntax:** `list`

**Example:**
```
list
```

**Response:**
```
[myserver] Sessions:
  [a3f2] running         14:32:01
    Task: refactor the authentication module to use JWT
  [b7c1] waiting_input   14:45:22
    Task: add Docker support to the project
  [c9d0] complete        13:10:05
    Task: write unit tests for config module
```

**Session states:**
| State | Meaning |
|---|---|
| `running` | claude-code is actively working |
| `waiting_input` | claude-code is waiting for a response from you |
| `complete` | Session finished (tmux exited cleanly) |
| `failed` | Session ended unexpectedly |
| `killed` | Session was terminated with `kill` |

---

### `sessions groups [axis] [tag-prefix]`

Per-group count summary of the host's sessions over the same grouped read
the PWA Group-by picker, the MCP `list_sessions` params and the CLI
`--group-by` flag all share.

| Argument | Meaning |
|---|---|
| `axis` | Optional; defaults to `tag`. One of `tag`, `state`, `node`, `project`, `automaton`. Unknown axes are refused with `unknown axis "…" (supported: tag, state, node, project, automaton)`; more than two arguments is refused too. |
| `tag-prefix` | Optional, second argument. With the tag axis only: only tags with this prefix (e.g. `automation:`) form groups; the rest collect in the ungrouped group. Ignored on every other axis. |

**Examples and reply** (a `by <axis> — N session(s)` line, one line per
group, then a `totals:` line — under a `Sessions by <axis>` reply header):
```
sessions groups tag automation:
datawatch (Sessions by tag):
by tag, tag prefix "automation:" — 6 session(s)
  automation:lane-gpu  2 (complete×1, running×1)
  automation:lane-cpu  1 (complete×1)
  ungrouped  3 (failed×1, killed×1, running×1)
  totals: complete×2, failed×1, killed×1, running×1
```

On the `automaton` axis each Automaton line also carries its block
progress:

```
sessions groups automaton
datawatch (Sessions by automaton):
by automaton — 6 session(s)
  a12f0001  4 (complete×3, running×1)  [done 3/4]
  ungrouped  2 (failed×1, killed×1)  [done 2/2]
  totals: complete×3, failed×1, killed×1, running×1
```

See [`docs/howto/sessions-tiles-and-grouping.md`](howto/sessions-tiles-and-grouping.md)
for the full feature walk-through on every channel.

---

### `status <id>`

Show recent output from a session (last 20 lines by default).

**Syntax:** `status <id>`

**Example:**
```
status a3f2
```

**Response:**
```
[myserver][a3f2] State: running
Task: refactor the authentication module to use JWT
---
  Updating auth/jwt.go...
  Running tests...
  All tests passed.
  Creating commit...
```

---

### `tail <id> [n]`

Show the last N lines of a session's output log. Default is 20.

**Syntax:** `tail <id> [n]`

**Examples:**
```
tail a3f2
tail a3f2 50
tail a3f2 5
```

**Response:**
```
[myserver][a3f2] Last 50 lines:
<output lines>
```

---

### `send <id>: <message>`

Send input to a session that is waiting for a response.

**Syntax:** `send <id>: <your message>`

**Example:**
```
send b7c1: yes, proceed with the changes
```

**Response:**
```
[myserver][b7c1] Input sent.
```

**Notes:**
- The session must be in `waiting_input` state
- The input is sent to the tmux session as if you typed it at the terminal
- After sending, the session transitions back to `running`

---

### `kill <id>`

Terminate a session immediately.

**Syntax:** `kill <id>`

**Example:**
```
kill a3f2
```

**Response:**
```
[myserver][a3f2] Session killed.
```

**Notes:**
- This kills the tmux session, which terminates `claude-code`
- Session state is set to `killed`
- This action cannot be undone

---

### `attach <id>`

Get the tmux attach command to view the session interactively.

**Syntax:** `attach <id>`

**Example:**
```
attach a3f2
```

**Response:**
```
[myserver][a3f2] Run on myserver:
  tmux attach -t cs-myserver-a3f2
```

**Notes:**
- You must SSH into the host machine to attach
- Attaching lets you interact with claude-code directly from the terminal

---

### `help`

Show the command reference.

**Syntax:** `help`

**Response:**
```
[myserver] datawatch commands:
new: <task>       - start a new claude-code session
list              - list sessions + status
status <id>       - recent output from session
send <id>: <msg>  - send input to waiting session
kill <id>         - terminate session
tail <id> [n]     - last N lines of output (default 20)
attach <id>       - get tmux attach command
restart           - restart the datawatch daemon
setup <service>   - configure a backend (signal/telegram/discord/slack/matrix/twilio/ntfy/email/webhook/github/web)
copy [id]         - get last LLM response (default: most recent session)
prompt [id]       - get last user prompt sent to a session
remember: <text>  - save a memory for the current project
recall: <query>   - semantic search across memories
memories [n]      - list recent memories (default 10)
memories reindex  - re-embed all memories after model change
memories tunnels  - show cross-project room connections
forget <id>       - delete a memory by ID
learnings [search: <query>] - list or search task learnings
kg query <entity> - knowledge graph query entity relationships
kg add <s> <p> <o> - add a relationship triple
kg timeline <entity> - chronological entity history
kg stats          - knowledge graph statistics
pipeline: t1 -> t2 -> t3 - chain tasks in a pipeline
pipeline status [id] - show pipeline status
pipeline cancel <id> - cancel a pipeline
configure <key>=<val> - change a config setting at runtime
configure list    - list configurable keys
help              - show this help
```

`configure` with a key that is not a setting answers `Configure failed:` and names
the key in `unknown_keys`; nothing is stored for it.

---

### `copy [id]`

Get the last captured LLM response for a session.

**Syntax:** `copy` or `copy <session_id>`

**Example:**
```
copy
[myserver] Last response [a3f2]:
  **The auth module has been refactored to use JWT...**
```

**Notes:**
- If no ID given, uses the most recently updated session
- Uses rich markdown formatting on Slack/Discord/Telegram (code blocks, bold)
- Gives the session's own final message, from its Claude Code transcript or pi log; for any other backend, or when there is none yet, it says why instead

---

### `prompt [id]`

Get the last user prompt sent to a session.

**Syntax:** `prompt` or `prompt <session_id>`

---

### `remember: <text>`

Save a memory for the current project with vector embedding for semantic search.

**Syntax:** `remember: <text to remember>`

**Image attachment:** send `remember:` (with optional caption) alongside a photo/image. The vision service describes the image and the description is stored as the memory text: `remember: [image: <desc>] <caption>`. Requires `vision.enabled: true`.

**Example:**
```
remember: the CI pipeline requires Go 1.24 and golangci-lint must pass
[myserver] Saved memory #4
```

**Example (image attachment):**
```
remember: architecture diagram [+ image attached]
[myserver] Saved memory #5   ← stored as "remember: [image: three-tier diagram with Redis cache] architecture diagram"
```

---

### `recall: <query>`

Semantic search across all stored memories, ranked by similarity.

**Syntax:** `recall: <search query>`

**Example:**
```
recall: CI requirements
[myserver] Recall results:
  #4 [60%] manual: the CI pipeline requires Go 1.24 and golangci-lint must pass
  #5 [48%] manual: production deploys go through staging first
```

---

### `memories [n]`

List the N most recent memories (default 10).

**Subcommands:**
- `memories reindex` — re-embed all memories after changing the embedding model
- `memories tunnels` — show rooms that appear in multiple projects (cross-project links)

---

### `forget <id>`

Delete a memory by its numeric ID.

**Syntax:** `forget 42`

---

### `learnings [search: <query>]`

List or search task learnings extracted from completed sessions.

---

### `kg query <entity>`

Query the knowledge graph for all relationships involving an entity.

**Syntax:** `kg query Alice`

**Example:**
```
kg query Alice
[myserver] KG: Alice
  #1 Alice works_on datawatch (from 2026-04-09)
  #2 Alice uses Claude (from 2026-04-09)
```

---

### `kg add <subject> <predicate> <object>`

Add a relationship triple to the knowledge graph.

**Syntax:** `kg add Alice works_on datawatch`

---

### `kg timeline <entity>`

Get the chronological history of an entity's relationships.

---

### `kg stats`

Get knowledge graph statistics (entity count, triple count, active vs expired).

---

### `pipeline: <spec>`

Chain tasks in a pipeline DAG. Tasks execute in dependency order with parallelism.

**Syntax:** `pipeline: task1 -> task2 -> task3`

**Example:**
```
pipeline: analyze auth code -> write JWT middleware -> update tests
[myserver] Pipeline started: [pipe-12345] 3 tasks (0 done, 0 running, 3 pending)
```

**Subcommands:**
- `pipeline status` — list all pipelines
- `pipeline status <id>` — show specific pipeline
- `pipeline cancel <id>` — cancel a pipeline

**How it works:**
1. Each task in the chain runs as a separate datawatch session
2. Tasks execute in dependency order — task2 waits for task1 to complete
3. Up to 3 tasks run in parallel (configurable) when dependencies allow
4. If any task fails, the pipeline stops and remaining tasks are cancelled
5. Cycle detection prevents circular dependencies

**Examples:**
```
# Linear chain — each step waits for the previous
pipeline: read the auth module -> refactor to use JWT -> write integration tests

# Check status
pipeline status
[myserver] Pipelines:
  [pipe-42851] 3 tasks (1 done, 1 running, 1 pending)

# Check specific pipeline
pipeline status pipe-42851
[myserver] [pipe-42851] refactor auth: 3 tasks (1 done, 1 running, 1 pending)
  t1: read the auth module [completed] session a3f2
  t2: refactor to use JWT [running] session b7c1
  t3: write integration tests [pending]

# Cancel a running pipeline
pipeline cancel pipe-42851
[myserver] Pipeline pipe-42851 cancelled.
```

**Access methods:**
| Method | How |
|--------|-----|
| Comm channel | `pipeline: task1 -> task2 -> task3` |
| API | `POST /api/test/message` with `{"text": "pipeline: ..."}` |
| Web UI | (planned) |
| MCP | (planned) |

---

## Products

Products have no command and no chat verb yet. The five product operations (create, get, list, update, archive) are defined once and offered on the web API and as tools (see [mcp.md](mcp.md#product-tools)); the command line and chat adapters built from definitions carry none today, so each definition says they are not offered, for the reason that today's scope, actor and chat reading rules are not yet carried by the produced adapters. No command name is reserved.

## Delivery check

One list of the work that was not delivered or is not finished. It reports and blocks nothing. See [howto/delivery-check.md](howto/delivery-check.md).

```
delivery                          show the current report
delivery check                    run the check now and show the report
delivery ack <key…>|backlog       mark entries as seen; they stay listed
delivery accept <key…>|backlog|kind=<k> reason=<code> until=<date>
                                  let entries wait until a review date
delivery drop <key…>|backlog reason=<code>
                                  close failed or backlog entries
delivery test                     send a test message on every message channel
```

The command line has the same actions: `datawatch delivery status|check|ack|accept|drop|test-message`, with `--key`, `--kind`, `--state`, `--match-reason`, `--backlog`, `--reason`, `--until` and `--json`. `datawatch delivery check` exits 1 unless the result is green.

A review date is at most 30 days ahead. A date without a time means the end of that day (UTC), so the latest such date is 29 days after today. A reason is a code (a-z, 0-9, dot, dash, underscore). Alarms and clock-jump notices can only be acknowledged. The test message is limited to one a minute and 6 an hour.

---

### `acceptance`

"Done when" lists. The command exists only while `acceptance.mode` is `report`; otherwise a message that starts with the word is an ordinary message. They block nothing.

| Message | Does |
|---|---|
| `acceptance` | every list in short |
| `acceptance show <id>` | each item's result and the list hash (ids and results only on an encrypted install) |
| `acceptance confirm <id> <item> yes\|no <words>` | record your answer on a confirm item |
| `acceptance confirm <id> list yes\|no <list hash> <words>` | say whether the list covers the whole ask |
| `acceptance confirm <id> changes yes\|no <list hash> <words>` | review the changes made since the list was fixed |
| `acceptance accept <id> <item> <why>` | accept an item without proof (it never reads met) |
| `acceptance edit <id> <json>` | create or change a list |
| `acceptance freeze <id> <list hash>` | fix the list you read |
| `acceptance report` / `acceptance catalog` | the standing check; methods and default items |

See [howto/done-when.md](howto/done-when.md).

## Implicit Reply

If exactly one session on a machine is in `waiting_input` state, you can reply without specifying the session ID. Just type your response directly.

**Example:**

```
[myserver][b7c1] Needs input:
Found 3 existing migration files. Overwrite? [y/N]

Reply with: send b7c1: <your response>
```

You can simply reply:

```
y
```

And `datawatch` routes it to `b7c1` automatically.

If multiple sessions are waiting for input, the implicit reply is rejected and you must use the explicit `send <id>: <message>` format.

### `alerts [n]`

Show the last N alerts. Default is 5.

**Syntax:** `alerts [n]`

**Examples:**
```
alerts
alerts 10
```

**Response:**
```
[myserver] Last 5 alert(s):
  [a1b2] 14:30:01 INFO — Rate limit detected
    claude-code rate-limited; session a3f2 paused
  [c3d4] 14:28:44 WARN — Trust dialog
    Permission dialog detected in session b7c1
```

**Notes:**
- Alerts are also sent proactively to all messaging backends when they fire
- The full alert history is viewable in the Web UI Alerts tab
- When a session is waiting for input, the alert includes the last N non-empty lines of terminal output as context (default 10, configurable via `session.alert_context_lines`)

---

### `schedule list`

Every pending and failed schedule, one block each: id, target, next time and command, then a second line with the next fire, the last result with its reason, and the re-arm state (`retrying`, `waiting_capacity` or `gave_up`, with a count). A schedule refused for a full session cap shows `last deferred (max sessions (20) reached) · waiting_capacity x3`. See [howto/schedule-rearm](howto/schedule-rearm.md).

### `schedule-results`

Read the **scheduled-job result panel** — the same data the PWA panel and the `datawatch schedule-results` CLI show (this channel command is read-only; posting is done by the job itself with `datawatch schedule-results post`).

| Syntax | Description |
|---|---|
| `schedule-results` | One line per schedule: last status icon (✓ ok / ⚠ warn / ✗ error), one-line summary, elapsed time |
| `schedule-results list` | Same as above |
| `schedule-results <schedule_name>` | Recent history for that schedule, most recent first (up to 10 lines; the complete history is on the CLI/PWA) |
| `schedule-results history <schedule_name>` | Alias for the previous one |

Examples:
- `schedule-results` → all schedules and their most recent result
- `schedule-results imap-hourly-rules` → recent results for that one schedule

### Interstitial prompt settings via `configure`

Claude Code interstitial prompts (the *“Want to autocompact at 400k tokens instead?”* question, for instance) are recognised per-kind and dismissed with **Esc** by default (never Enter, which would confirm the highlighted option and can change a setting). They are bounded and audited, and all settings take effect immediately:

```
configure session.dismiss_ui_prompts=false       — never dismiss; flag the operator instead
configure session.ui_prompt_dismiss_delay_seconds=10   — wait 10 s before the first key
configure session.ui_prompt_clear_bound_seconds=60     — 60 s between keys per prompt
configure session.ui_prompt_max_attempts=3             — up to 3 keys per prompt
configure session.dismiss_ui_prompts     — show current value
```

Defaults when unset: `dismiss_ui_prompts=true`, delay 5 s, clear bound 30 s, 2 attempts. When the budget is spent (or dismissal is off), the session is flagged waiting-for-input and an operator question is raised with the captured screen tail. Counters show in the stats API under `ui_prompts`. See `docs/howto/sessions-deep-dive.md` and `docs/operations.md` for the full rules.

### Splash dwell settings via `configure`

Two settings control how long the PWA splash screen (logo screen) stays on screen, in whole seconds from 0 to 60; `0` keeps the legacy timing. They apply from the next splash show — no restart.

```
configure ui.splash_min_seconds=8                    # dwell for an ordinary show (first visit or > 24 h); default 6
configure ui.splash_min_seconds_new_version=15       # dwell when shown for a new version; default 9
```

Read the current value with `datawatch config get ui.splash_min_seconds` or `GET /api/config` (both keys under `ui`). Out-of-range or non-whole-number values are refused with the key named, and nothing changes. Once the window is connected, a tap, click, or keypress dismisses the splash early with the fade.

The same keys work through every other surface:

```
datawatch config set ui.splash_min_seconds 8
datawatch config set ui.splash_min_seconds_new_version 15
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \\
     -d '{"ui.splash_min_seconds": 8}' \\
     http://datawatch.local/api/config
# YAML:  ui:
#           splash_min_seconds: 8
#           splash_min_seconds_new_version: 15
```

MCP: `config_set` with key `ui.splash_min_seconds`. See operations.md → “Splash dwell settings” and implementation.md → “Splash dwell settings” for the full write-up.

### Git hosts via `configure`

The configured git hosts are listed and edited through `configure` — the operator never sees a token, only the vault entry *name*:

```
configure git.hosts list                              — every host: name, kind, credential source, vault entry name
configure git.hosts.<name>.<field>=<value>            — set one field of an existing host (key echoed back, value never)
curl -s http://datawatch.local/api/git/hosts          — the readiness list behind `list`
curl -s -X POST http://datawatch.local/api/git/hosts/<name>/test   — test one host's connection
```

`<field>` is one of `kind`, `base_url`, `credential_source`, `vault_secret`, `sign_tags`, `signing_key`; the host `<name>` must already be in the list (a dotted key never creates a host — that is a whole-list write in the config file or via `PUT /api/config`). Set `credential_source=vault` only in one write that also carries `vault_secret`, or set the `vault_secret` name first — a `vault` source with no secret name is invalid. The same rules and the per-host operations are documented in [howto/git-hosts.md](howto/git-hosts.md).

### `setup <service>`

Start an interactive setup wizard for a backend or subsystem. Can be sent from any connected messaging channel.

**Example:**
```
setup telegram
setup llm aider
setup session
setup mcp
```

**Response (first step):**
```
[myserver] Telegram Setup
...
Step 1/3: Enter bot token:
```

**Available services:**

*Messaging backends:* `signal`, `telegram`, `discord`, `slack`, `matrix`, `twilio`, `ntfy`, `email`, `webhook`, `github`, `web`, `server`

*LLM backends:* `llm claude-code`, `llm aider`, `llm goose`, `llm gemini`, `llm opencode`, `llm ollama`, `llm openwebui`, `llm shell`

*Session and MCP:* `session`, `mcp`

*Integrations:* `rtk` (RTK token savings), `ebpf` (per-session network tracking)

**Notes:**
- Signal setup cannot be performed over a messaging channel (QR code required). You will receive instructions to run `datawatch setup signal` on the host machine.
- Type `cancel` or `abort` at any prompt to exit the wizard.

### `autonomous subscribe <kinds|short-names> [prd=<id>] [task=<id>]`

Subscribe this comm channel to Automaton (PRD/task) lifecycle events
(BL427 phase 3). When a matching event fires, the daemon delivers it back
over this channel's comm sink, batched per Automaton during the quiet
window (coalesced by default).

**Syntax:** `autonomous subscribe <kinds> [prd=<id>] [task=<id>]`

- `<kinds>` — one or more event kinds, comma-separated. Shorthand words
  map to task kinds (`session_started` = `task.session_started`);
  full kinds pass through (`prd.blocked`, `task.completed`), and any
  other bare word is treated as a task status kind (`waiting_capacity`
  → `task.waiting_capacity`).
- `prd=<id>` / `task=<id>` — scope the subscription to one Automaton or
  one task.

**Example:**
```
autonomous subscribe session_started,prd.blocked prd=prd_a3f9
```
→ `subscribed sub_a3f2  kinds=task.session_started,prd.blocked  prd=prd_a3f9  sink=comm -> telegram:-1001234  coalesce=yes  (owner telegram:-1001234)`

Each channel's identity (`<backend>:<group-id>`) becomes both the sink
**target** and the **owner** — a channel receives the events it
subscribed to and manages only its own subscriptions.

### `autonomous subscriptions`

List this channel's lifecycle-event subscriptions (owner-scoped — you
never see other channels' subscriptions). One record per line:
```
sub_a3f2  kinds=task.session_started,prd.blocked  prd=prd_a3f9  sink=comm -> telegram:-1001234  coalesce=yes
```

### `autonomous event-kinds [group=<g>]`

List every lifecycle event kind a subscription can name, so you know what to
pass to `autonomous subscribe`. The reply is one heading per group
(`automaton`, `task`, `review`, `capacity`, `budget`, `session`) followed by one line per
kind: the kind, a `*` when it is in the default set that wakes the supervisor,
and its one-line description. A footer line explains the `*` whenever a listed
kind carries it.

- `group=<g>` — keep one group; the name is matched without regard to case. An
  unknown group is refused and the reply lists the groups the daemon has.

```
autonomous event-kinds group=capacity
```

The same listing is `datawatch autonomous event-kinds [--group G] [--json]` on
the CLI (`--json` prints the REST body instead), `GET /api/autonomous/event-kinds`
over REST and the `autonomous_event_kinds` MCP tool. It is read-only.

### `autonomous unsubscribe <id>`

Delete one of **this channel's** subscriptions. The id is verified
against this channel's owner-scoped list before the delete reaches the
deemon — a channel that created a subscription (or the daemon itself)
removes it:
```
autonomous unsubscribe sub_a3f2
```
→ `deleted sub_a3f2`

> The other `autonomous` verbs (status, list, plan-review, …) work from
> a comm channel the same way; this section documents the lifecycle
> subscription verbs. The CLI equivalents are
> `datawatch autonomous subscribe/unsubscribe/subscriptions` (richer
> flags, including session/topic/alert sinks).

### `automation set-budget <id> key=value...`

Set, replace or clear the spending limit of an Automation (a chain of
Automata), or of one of its members. It does not start, pause or resume
anything by itself. The arguments are `key=value` pairs; the policy keys
replace the whole limit.

**Syntax:**
```
automation set-budget <id> ceiling_type=dollar|allocation_pct ceiling_value=<n> window=automation|day|week|month
    [pacing=none|even] [on_breach=pause|block] [backend=<llm>] [allocation_estimate=true]
    [peer_window=<a,b>] [reset_time=HH:MM] [reset_weekday=<day>] [reset_day=1..28] [reset_zone=<zone>]
    [member=<id>] [estimated_cost_usd=<n>] [expected_version=<n>]
automation set-budget <id> clear=true [member=<id>] [expected_version=<n>]
```

- `ceiling_type`, `ceiling_value` and `window` are required together.
  Only a `dollar` ceiling can stop work; `allocation_pct` shows an estimate
  and never pauses or blocks.
- `on_breach` defaults to `pause`: the Automation pauses and resumes by
  itself at the window reset when the reset time is known, and is blocked
  until you resume it when the reset time is unknown. `block` always blocks.
  An alert is raised either way.
- `peer_window` names, comma separated, the other daemons whose usage counts
  toward the ceiling (off by default; no automatic confirmation that a peer
  shares the account).
- `member=<id>` targets that member's own limit; `estimated_cost_usd=<n>`
  with `member` declares its expected cost (0 removes it).
- `clear=true` removes the limit and cannot be combined with policy keys.
- `expected_version=<n>` must match the Automation's current version or the
  daemon refuses with a 409.

**Example:**
```
automation set-budget ab12cd34 ceiling_type=dollar ceiling_value=40 window=week on_breach=pause
```
→ `automation ab12cd34 (nightly build): Running, version 8, 3 members`
followed by the budget block: scope, `spent: $0.00 of $40.00 ceiling (week window)`, the
window, the reset time, `on breach: pauses and resumes by itself at the reset`, and one
line per counted peer.

The words after the name are the `status_detail` text of the reply ("Running",
or "Paused: <reason>; way out: resume it"); a reply from an older computer has
no block and the line says `status active` as before. The reply of an action
such as `pause <id>` or `resume <id>` says the same words in its closing
bracket, for example `(Running, version 9)`.

`automation status <id>` prints the same budget block. A mistake in the
arguments is answered with the usage line and nothing is sent to the daemon.

---

### `progress [automation=<id>] [tag=<id> ...] [tag_match=<any|all>] [since=<YYYY-MM-DD>] [until=<YYYY-MM-DD>]` / `progress trend [days] [tag=<id> ...] [tag_match=<any|all>]`

Show how far the Automata have got and when the rest should be done. Both
verbs are read-only and print the same text as `datawatch autonomous progress`
and `datawatch autonomous progress-trend`, built from the same object as
`GET /api/autonomous/progress`, `GET /api/autonomous/progress/trend` and the
`autonomous_progress` and `autonomous_progress_trend` MCP tools.

**Syntax:**
```
progress
progress tag=1a2b3c4d since=2026-10-01
progress automation=<id>
progress tag=4f5e6d7c tag=1a2b3c4d tag_match=all
progress trend 14
progress trend 14 tag=1a2b3c4d
```

(`1a2b3c4d` and `4f5e6d7c` stand for tag **ids** from `autonomous_tag_list`. `tag=<id>` also takes the tag's **name** (one word on the comm channel). A name several tags share is refused with their ids, and an unknown tag is refused with `tag not found`.)

- `automation=<id>` counts only the Automata of one Automation; `tag=<id>`
  counts only the Automata carrying the tag — repeat it to select several, and
  `tag_match=all` (the default is `any`) switches from “carries at least one”
  to “carries every one”. `since` is the first day counted and `until` the last
  (inclusive); both are `YYYY-MM-DD`. A mistake in the arguments is answered
  with the usage line and nothing is sent to the daemon.
- `progress trend [days]` reads the saved daily snapshots for the last `days`
  days (1 to 365, default 30) and says whether the completion range is
  converging, widening, flat or unknown; `tag=<id>` (repeatable) plus
  `tag_match=<any|all>` name the tag scope the reply reports.

**What the reply shows:**
- a header with the calendar days, the active days after the inactive windows
  are left out, and the number of lanes;
- one row each for feature, bug (and other, when it has any) and the total:
  Automata, done, running, waiting, blocked, tasks, done and left, work time,
  the median wall time of a finished Automaton and the mean time of a task;
- `LEFT`: the known work (Automata that exist) and the estimated work (rows
  not filed yet, Automata with no tasks yet) on separate lines, then the
  combined figure, labelled as an estimate;
- `ETA`: the completion range in active days with the method behind each
  figure and what drives the spread;
- `LEAD`, `WAITS` (every inactive window, never hidden) and the first 14
  backlog rows not filed yet, as plain item text.

Anything that has not been measured reads `not measured`, never zero.

---

### `llm models list|add|remove <name> [node=<n>] [model=<m>]`

List, add or remove the enabled models of an LLM entry. The command line has the same actions: `datawatch llm models list|add|remove`.

**Syntax:**
```
llm models list my-ollama
llm models add my-ollama node=gpu-1 model=qwen3:32b
llm models remove my-ollama model=qwen3:32b
llm models remove my-ollama node=gpu-1 model=qwen3:32b
```

- `model=<m>` is required for `add` and `remove`.
- `remove` with no `node` removes the model from every node; with `node=<n>` only from that node. The other models, and their nodes and prices, stay as they were.
- Removing a model also clears the older single `model` field when it names that model and no remaining entry uses it, so the removal is not undone.

### `compute node models [name] [model=<m>] [backend=<b>] [refresh]`

Show which models each compute node serves. Read-only; prints the same data as `GET /api/compute/served-models`, `datawatch compute node served-models` and the `compute_served_models` MCP tool.

**Syntax:**
```
compute node models
compute node models gpu-1
compute node models model=ollama/qwen3:27b
compute node models gpu-1 model=ollama/qwen3:27b backend=ollama refresh
```

- `name` limits the answer to one node; an unknown node is answered with an error.
- `model=<m>` adds the model check: whether a pin of that model would be accepted or refused, which nodes serve it, and the refusal message.
- `backend=<b>` narrows that check to one backend.
- `refresh` reads the nodes now instead of using the kept copy (kept for `autonomous.model_routing.served_models_cache_seconds`).
- The words may come in any order; a mistake is answered with the usage line and nothing is sent to the daemon.

**What the reply shows:** one block per node with its kind, then how many models it serves, whether the list is fresh or a kept copy and how old, and the models. A node whose models could not be read says so with the cause; a disabled node says it is disabled and is not read.

---

### `autonomous set-task-node <automaton-id> <task-id> <node|clear>` / `autonomous set-story-node <automaton-id> <story-id> <node|clear>`

Pin one task, or every task of a story that has no pin of its own, to a compute node, so its worker runs there. The word `clear` removes the pin. The pin is checked against the node's served models for the model the task resolves to: a node that does not serve it is refused with a message that names the model and the node (or applied with a warning when `autonomous.model_routing.refusal_mode` is `warn`), and a node that is not registered is refused in both modes. Same behaviour as `datawatch autonomous prd-set-task-node` and `prd-set-story-node`, `POST /api/autonomous/prds/{id}/set_task_node` and `set_story_node`, and the `autonomous_prd_set_task_node` and `autonomous_prd_set_story_node` MCP tools.

**Syntax:**
```
autonomous set-task-node <automaton-id> <task-id> gpu-1
autonomous set-story-node <automaton-id> <story-id> clear
```

Exactly four words are expected after `autonomous`; anything else is answered with the usage line.

The model routing settings are configuration keys, not commands: `configure autonomous.model_routing.refusal_mode=warn`, and the other `autonomous.model_routing.*` keys. See [howto/model-routing.md](howto/model-routing.md).
---

### `timeline [project=<dir>] [automaton=<id>] [stage=<id>] [kind=<kind>] [tag=<id>] [release_plans=on]`

Draw the Automata interval chart: when each member's work ran, what is
blocked now, and when the rest is projected to finish. Read-only, and built
from the same object as `GET /api/autonomous/timeline` and the
`autonomous_timeline` MCP tool; the CLI `datawatch autonomous timeline`
draws the text bars from that same object. See
[howto/automata-timeline.md](howto/automata-timeline.md).

**Syntax:**
```
timeline
timeline project=/srv/projects/gateway
timeline automaton=<id>
timeline kind=bug
timeline release_plans=on
```

- `project` narrows to the Automata of one project directory; `automaton` to
  one Automaton by id or title (titles with spaces work on the CLI and the MCP
  tool; on the comm channel the value must be a single word); `stage` to one
  stage by id or title; `kind` to the Automata of one kind; `tag` to the
  Automata carrying that tag, by its id or its name (an unknown tag is refused
  with `tag not found`). A mistake in the arguments is answered with the
  usage line and nothing is sent to the daemon.
- `release_plans=on` (off unless given; `off` is also accepted) groups each
  project's Automata under a heading per release plan, the others after them.
  The CLI flag is `--release-plans`.

**What the reply shows:**
- a header line with the chart date and the counts of projects, Automata,
  stages, members and blocked members;
- one line per Automaton: its state and how many of its members are done and
  blocked, then either the finished date or the projected finish date when
  the run has enough finished members to pace from.

---

### `federation fingerprint list [state]` / `federation fingerprint confirm <id>` / `federation fingerprint reject <id>`

List the **pending matches** this daemon found while reconciling resource fingerprints with its federation peers, and **decide** them yourself. A match means the two daemons appear to be holding the *same underlying resource* — a compute node (e.g. the same GPU), or an LLM entry billed to a shared account. **Confirm** makes those two resources one shared pool (for a compute node, the peer's admitted work now also counts against our admission capacity; rejecting again stops that). **Reject** keeps them as separate things (and undoes a prior confirmation). Nothing is confirmed automatically: a match stays pending until we decide.

```
federation fingerprint list [pending|confirmed|rejected]      # default: all states
federation fingerprint confirm <id>                            # shared pool from now on
federation fingerprint reject <id>                             # keep separate
```

→ `mm2f8c01  pending  node  local=node-a  peer=beta  peer_name=node-b`
followed by one line noting what confirm/reject do. A bad state word, or an unknown id, is replied with a usage line and nothing is sent to the daemon.

### `federation peer fingerprint <name> on|off`

Opt a peer **in or out** of the fingerprint exchange. The flag is `fingerprint_sync` on the peer record: per-peer, off by default, and it needs to be on **both sides** — we must also be opted in on that peer's own copy of us. (The LLM-entry side of the exchange is a label, not a toggle: set `billing_group=<label>` in `llm add|update`.)

```
federation peer fingerprint beta on
```
→ the peer's record in JSON, now with `fingerprint_sync: true`.

> The exchange never sends raw values — only per-peer-pair **hashes** of the node's own identity (or an LLM entry's billing-group label), keyed on the peer pair — so neither peer can learn our value from the other's hash, and a peer token without federation control capabilities cannot even read the exchange endpoint at all. See `docs/howto/federation-fingerprint.md`.

---

### `usage` / `usage advice` / `usage reading` / `usage extra` / `usage work` / `usage burn-guard`

The account **usage calculator** — the account's usage verdict, lane count, pace, policy and typed figures — the same data the REST, MCP and PWA surfaces show (design: `docs/plans/2026-10-23-usage-calculator-design.md`). Every reply stays within 50 columns and closes with the forms the operator can send back.

| Form | Meaning |
|---|---|
| `usage` | The advice for the configured variant, policy and lane count. Same as `usage advice`. |
| `usage advice [variant=V] [policy=P] [lanes=N]` | Advice for this one call. Overrides apply to this call only and are not saved. `lanes=N` is a what-if lane count (0 is valid). |
| `usage reading <percent> [session=N]` | Store a typed weekly percent (optionally a second session's percent), then show the refreshed advice. The daemon stamps the reading with the Claude lanes it sees running; a `lanes=N` on a reading is accepted from older callers and ignored. |
| `usage extra <points>` | Set the bought extra-credit points, then show the refreshed advice. |
| `usage work <points\|clear>` | Set (or clear) the typed remaining-work figure, then show the refreshed advice. When cleared, the per-task estimate stands in. |
| `usage burn-guard` | The burn guard's status, read-only: state, rung in force, projected percent against the pace line and margin, burn per hour, over or under target, and the last decision. Same data as `GET /api/usage/burn-guard`; run it or change its settings from the CLI, REST or MCP (`datawatch usage burn-guard run`, `config`). |

**Burn guard projection gap.** The comm channel sets the gap between the guard's projection and the usage advice with `configure usage.burn_guard.max_projection_gap_points=<n>`: a number from 0 to 100 (default 25; 0 never compares the two projections). The value is checked by the same rule as the REST config path and the CLI (`datawatch usage burn-guard config max_projection_gap_points=<n>`), and an invalid value is refused with `Refused:` and nothing is stored. The `usage burn-guard config` output shows the current value as `max_projection_gap_points`.

**Burn guard pace_line policy.** The same `configure usage.burn_guard.<key>=<value>` form (or `datawatch usage burn-guard config <key>=<value>`) sets the pace_line policy for the weekly and the window usage: `mode` (`off`, `shadow`, `on`; unset reads `shadow`), `week_tolerance` (0 to 10, default 2), `points_to_week_factor` (1 to 10, default 1.3), `window_percent_per_point` (1 to 25, default 4), `window_stop_percent` (50 to 95, default 85) and `reading_freshness_minutes` (1 to 1440, default 60). One invalid value rejects the whole change and nothing is stored; `usage burn-guard config` shows the current values. `mode` `on` holds new work at the window pause line and the weekly pace line; `shadow` only records what it would hold; `off` decides nothing. `usage burn-guard` shows the policy's mode, what is held and why. See `docs/howto/burn-guard.md` (section *The pace_line policy: the weekly and window guard*).

The `variant` / `policy` / `lanes` / `session` keys are case-insensitive; values pass through verbatim and the daemon validates them.

**Example:**
```
usage advice variant=lane-planner lanes=3
[myserver] usage advice
  … 50-column advice text …
  reply with one of:
    usage advice [variant=V] [policy=P] [lanes=N]
    usage reading <pct> [session=N]
    usage extra <pts>
    usage work <pts|clear>
    usage burn-guard
  lanes=N is a what-if, not saved.

usage reading 72.5 session=41
[myserver] usage reading
  reading stored: 72.5%
  … refreshed advice …
```

**Notes:**
- `usage` / `usage advice` are read-only and reflect the stored `usage.calculator.*` settings; set them with `configure usage.calculator.variant=…` or `configure usage.calculator.policy=…`. A per-call `variant=` / `policy=` saves nothing.
- `reading`, `extra` and `work` write first; the reply acknowledges the write, then shows the refreshed advice.
- A bare or unrecognized form answers with the grammar lines and touches nothing on the daemon.
- This is the comm-channel view of the calculator; it is separate from `usage_backoff` (the per-backend rate-limit hold).

### `identity` / `identity backups` / `identity restore <name|latest>`

Read and change the **operator identity** (role, north-star goals, current
projects, values, current focus, context notes) and bring an earlier one back.
Every write keeps a timestamped backup of the identity it replaces; the daemon
keeps the newest `identity.backups_to_keep` of them (default 10). See
[howto/identity-and-telos](howto/identity-and-telos.md#backups-restore-and-the-empty-write-guard).

| Form | Meaning |
|---|---|
| `identity` / `identity show` | The full identity as JSON. |
| `identity get [field]` | The whole identity, or one field (`role`, `north_star_goals`, `current_projects`, `values`, `current_focus`, `context_notes`); `not set` when empty. |
| `identity set <field> <value>` | Merge one field (comma-separated for the list fields). Other fields are kept. |
| `identity backups` | The saved backups, newest first: file name, local time, role and how many fields have content. `no backups yet` when there are none. |
| `identity restore <name>` | Bring the named backup back and show the restored identity. |
| `identity restore latest` | Bring back the newest backup that has content. |
| `identity configure` | Points at the PWA wizard and `datawatch identity configure`; chat is line-oriented, so no interview runs here. |

There is **no chat verb that clears the identity**. `identity reset` answers
with a pointer to `datawatch identity reset`, the PWA Reset button and the MCP
`reset_identity` tool, so one mistyped line cannot empty it. A restore first
backs up the identity it replaces, so `identity restore latest` also undoes a
reset or restore made elsewhere. `identity restore` with no name prints the
usage lines and changes nothing; an unknown name is reported with the daemon's
own error text.

**Example:**
```
identity backups
[myserver] identity backups
identity-20261029T101500.000Z.yaml  2026-10-29 06:15:00  platform engineer  5 fields
identity-20261028T080000.000Z.yaml  2026-10-28 04:00:00  platform engineer  3 fields

identity restore identity-20261028T080000.000Z.yaml
[myserver] identity restore identity-20261028T080000.000Z.yaml
{ "role": "platform engineer", … }
```

---

## Requests

A request is one saved thing that must happen, addressed to a role in a scope. See [howto/requests.md](howto/requests.md). Lists and replies hold identifiers, states, reason codes and a plain reading, never a request's words; only a request datawatch's own check proved reads "done". Only the holder's own session credential may take, accept, report or decline: chat uses the daemon's token, so those are refused from chat. Requests are for this computer only.

```
request [list] [state=<s>] [kind=<k>] [role=<r>] [scope=<id>] [holder=<s>]
request show <id>
request mine                      what a session holds (refused from chat)
request roles                     who holds which role
request role give session=<id> scope=<project> [force=true reason=<code>]
request role release scope=<project>
request create scope=<project> [role=<r>] [kind=ask] [key=<k>] [take_by=30m] [due=24h] ask=<words to the end>
request take|accept|report|decline <id>          the holder's calls
request reissue <id> reason=<code> [repeat_ok=true] [words=<words to the end>]
request drop <id> reason=<code> [words=<words to the end>]
request force <id> reason=<code> [to=<session>]  it may run twice
request accept-unproven <id> reason=<code> words=<words to the end>
request from-backlog <entry key> scope=<project> [ask=<words to the end>]
```

In chat, only `request` followed by one of these words (or `request` alone) is a command.

A request's role (default `supervisor`) is `session`, with the session scope, or a name from the [role list](datawatch-definitions.md#role-list). Only a project's supervisor can be given to a session, so a request to another role waits as `no_holder`.

The command line:

| Command | What it does |
|---|---|
| `datawatch request list [--state --kind --role --scope-kind --scope --holder]` | List requests |
| `datawatch request <id>` or `show <id>` | One request, without its content |
| `datawatch request mine` | What the calling session holds |
| `datawatch request roles` | Who holds which role |
| `datawatch request role give --session <id> --scope <project> [--force --reason <code>]` | Give a role |
| `datawatch request role release --scope <project>` | Release a role |
| `datawatch request create --scope <project> --ask <words> [--detail --param name=value --items <json> --project-dir --kind --role --scope-kind --key --after --take-by --due --source-type --source-id --host]` | Save a request |
| `datawatch request take <id>` | Fetch the content (holder only) |
| `datawatch request accept <id> [--code]` | The holder will do it |
| `datawatch request report <id> [--text --result-id --rules-version]` | The holder says it is finished; it is not thereby done |
| `datawatch request decline <id> --reason <code> [--text]` | The holder will not do it |
| `datawatch request reissue <id> --reason <code> [--repeat-ok --words]` | New request from a failed, expired or cancelled one |
| `datawatch request drop <id> --reason <code> [--words]` | Cancel or close |
| `datawatch request force <id> --reason <code> [--to-session --words]` | Move off its holder; it may run twice |
| `datawatch request accept-unproven <id> --reason <code> --words <words>` | Accept without proof |
| `datawatch request from-backlog <entry key> --scope <project> [--ask]` | Make a request from a backlog entry |
| `datawatch request settings` | The six request settings in force |

Only datawatch itself creates the kinds that close on receipt (`hello`, `answer`, `rules`). Create and reissue refuse them on every surface and give that reason.

`--json` prints the daemon's answer. The command line sends `DATAWATCH_TOKEN` when it is set (inside a session, the session's own credential), else the daemon's token. With `--server <name>` the command is refused and nothing is sent. There is no `seen` command: only a worker's own program reports that.

Settings (`datawatch config set delivery.<key> <value>`, chat `configure delivery.<key>=<value>`; read live): `request_take_by_seconds`, `request_due_seconds`, `reminder_interval_seconds` (0 = the default), `request_due_seconds_by_kind` (`ask=3600,bug=7200`), `reminders_per_session_hour` (default 2) and `reminders_per_host_hour` (default 20; 0 = no reminders). A negative value is refused. `config get delivery_requests` shows every value in force; `config get delivery.<key>` finds only a key that has been set.

## The work queue

With the delivery check on, the work queue is kept in the request store. `datawatch queue` commands and the standalone MCP queue tools need a running daemon. To go back to an older datawatch, stop the daemon and run `datawatch queue export` (`--plain` on a secure install; the file is then plain content). Who a claim is recorded for comes from the credential; `claimed_by` is not used. `queue complete` and `queue fail` with a request id (`r-…`) are the holder's report and decline.

## CLI Commands

In addition to the messaging interface, datawatch has a full CLI for local session management. These run against the data directory directly (or talk to the running daemon via HTTP).

### `datawatch start [flags]`

Start the datawatch daemon. By default, daemonizes (background process + PID file at `~/.datawatch/daemon.pid`). Use `--foreground` to run in the current terminal.

| Flag | Default | Description |
|---|---|---|
| `--foreground` | false | Run in the foreground (no daemonize, log to stdout) |
| `--llm-backend <name>` | config value | Override the active LLM backend for this run |
| `--host <addr>` | config value | Override HTTP server bind address |
| `--port <n>` | config value | Override HTTP server port |
| `--no-server` | false | Disable the HTTP/WebSocket PWA server |
| `--no-mcp` | false | Disable the MCP server |
| `--verbose` / `-v` | false | Enable debug logging |

**Notes:**
- With `--no-server` (or `server.enabled: false`) the daemon needs a messaging backend or the MCP SSE server to run. The chat `reload` command is refused then; restart to reload the config.
- In daemon mode, logs go to `~/.datawatch/daemon.log` and the PID is written to `~/.datawatch/daemon.pid`.
- With an encrypted config (`--secure`), use `--foreground` — daemon mode cannot prompt for a password.

### `datawatch update [--check]`

Check for and install updates.

| Flag | Description |
|---|---|
| `--check` | Only check; do not install |

Queries the GitHub releases API for the latest version tag. If a newer version is found and `--check` is not set, runs `go install github.com/dmz006/datawatch/cmd/datawatch@vX.Y.Z`.

### `datawatch status`

Show whether the daemon is running and list all active sessions.

```bash
datawatch status
```

Output:
- Daemon state: `running (PID 12345)` or `stopped`
- Table of active sessions: ID, STATE, BACKEND, UPDATED, NAME/TASK
- Sessions in `waiting_input` state are shown as `WAITING INPUT ⚠`

Falls back to the local session store if the daemon API is not reachable (e.g. running without the web server).

---

### `datawatch stop [flags]`

Stop a running datawatch daemon.

| Flag | Default | Description |
|---|---|---|
| `--sessions` | false | Also kill all active AI sessions before stopping |

Reads `~/.datawatch/daemon.pid` and sends SIGTERM to the daemon process.

### `datawatch restart`

Stop the running daemon and start a fresh one. Active AI sessions in their tmux windows are preserved.

Equivalent to `datawatch stop && datawatch start` but in a single command. The new daemon re-reads the config file.

While running Automata work would be interrupted (a planning Automaton, a verifying task, a running judge, a running task or a live session), the restart is refused. The command prints the interruption report and exits non-zero. Pass `--force` to restart anyway:

```bash
datawatch restart            # refused with the report while work runs
datawatch restart --force    # restart anyway
```

The `restart` command is also available via:
- **All messaging backends**: send `restart` to your Signal/Telegram/Discord/Slack/Matrix group; send `restart force` to restart past a refusal
- **Web UI**: Settings → About → Restart button (calls `POST /api/restart`)
- **MCP**: `restart_daemon` tool, with `force=true` to restart past a refusal

See [howto/restart-with-work-running.md](howto/restart-with-work-running.md#forcing-a-restart-past-running-work).

### `datawatch setup <service>`

Interactive wizard to configure a backend or subsystem. Available services:

**Messaging backends:**

| Service | Description |
|---|---|
| `signal` | Link a Signal account (delegates to `datawatch link`) |
| `server` | Add or update a remote datawatch server connection |
| `telegram` | Configure a Telegram bot |
| `discord` | Configure a Discord bot |
| `slack` | Configure a Slack app |
| `matrix` | Configure a Matrix bot |
| `twilio` | Configure Twilio SMS |
| `ntfy` | Configure ntfy push notifications |
| `email` | Configure SMTP email |
| `webhook` | Configure a generic HTTP webhook receiver |
| `github` | Configure a GitHub webhook receiver |
| `web` | Enable/disable the web UI and configure port/TLS |

**LLM backends:**

| Service | Description |
|---|---|
| `llm classifier status` | Verification mode of every LLM, capability probe status, calibration status and the publisher allowlist. Same data as `GET /api/llm/classifier`. |
| `llm classifier publishers` | List the publisher allowlist for classify-mode judge models. |
| `llm classifier add-publisher <name> confirm=true` | Add a publisher to the allowlist. Refused without `confirm=true`; every addition is audited. |
| `llm classifier verdicts <automaton> [task=<id>] [low]` | An Automaton's verdict records: mode, score vector, route and outcome. `low` keeps only low-confidence blocks. |
| `llm classifier review <automaton> <task> retry\|cancel [note=<text>]` | Decide a low-confidence block. It first checks that the task has one, then sends the decision the way `autonomous review-task` does. |
| `llm claude-code` || `llm claude-code` | Configure claude CLI binary and permission settings |
| `llm aider` | Configure aider (binary path, enable/disable) |
| `llm goose` | Configure goose (binary path, enable/disable) |
| `llm gemini` | Configure Gemini CLI (binary path, enable/disable) |
| `llm opencode` | Configure opencode (binary path, enable/disable) |
| `llm ollama` | Configure Ollama (model, host, enable/disable) |
| `llm openwebui` | Configure OpenWebUI (URL, model, API key, enable/disable) |
| `llm shell` | Configure shell script backend (script path, enable/disable) |

**Session and MCP:**

| Service | Description |
|---|---|
| `session` | Configure session defaults (LLM backend, max sessions, timeout, etc.) |
| `mcp` | Configure the MCP server (enable, SSE, port, TLS, token) |

The `setup` command is also available via any active messaging backend (Signal, Telegram, Discord, Slack, Matrix, etc.). Send `setup telegram` in your Signal group to start the Telegram setup wizard interactively. Send `setup llm aider` to configure the aider backend from any messaging channel.

### `datawatch test [--pr]`

Collect status and configuration details for all enabled interfaces, and optionally open a GitHub PR updating `docs/testing-tracker.md`.

| Flag | Description |
|---|---|
| `--pr` | Open a GitHub PR with collected interface details |

**Example:**
```bash
# Show interface status summary
datawatch test

# Collect details and open a GitHub PR updating testing-tracker
datawatch test --pr
```

**What it collects (non-sensitive details only):**
- Which interfaces are enabled/disabled
- Endpoints, binary paths, model names, hostnames — never tokens, passwords, or API keys
- Validation checklists for each enabled interface

**Notes:**
- Requires `gh` CLI for `--pr` (GitHub CLI)
- Phone numbers are partially masked (last 4 digits only)
- Tokens and secrets are never included in output or PRs

### `datawatch session list [flags]`

List all sessions, or the same list grouped. Without grouping flags this is
the flat list (see the `list` comm command above for the ungrouped view);
with `--group-by` the read goes through the daemon's grouped REST endpoint
and the CLI renders the full grouped view: group headers with count and
state mix, the group's sessions indented underneath, story blocks and
done/total progress on the automaton axis, and per-state totals at the end.

| Flag | Description |
|---|---|
| `--group-by` | Group the list by `tag`, `state`, `node`, `project` or `automaton`. Activates the grouped read. |
| `--tag-prefix` | With `--group-by tag`: only tags with this prefix (e.g. `automation:`) form groups; the rest collect in the ungrouped group. Ignored on every other axis. |
| `--all-servers` | Include sessions from all federation peers (`/api/sessions/aggregated`). |
| `--orphaned` | List only sessions whose parent id no longer exists. |
| `--name` | Filter by name glob (e.g. `worker-*, agent-?`). |
| `--state` | Filter by state: `running`, `waiting_input`, `rate_limited`, `complete`, `failed`, `killed`. |
| `--backend` | Filter by backend family (e.g. `opencode`, `claudecode`). |
| `--alive` | Filter by `claude_alive`: `true` or `false`. |
| `--json` | Output structured JSON. |
| `--summary` | Compact JSON list: long text fields truncated, only the newest finished sessions kept. |
| `--states` | Comma list of states to include (e.g. `running,waiting_input`); `active` = every non-finished state. |
| `--since` | Only sessions updated after this time (RFC3339 or unix seconds). |

**Examples:**
```bash
# All sessions, grouped by Automaton: block, story, done/total per block
datawatch session list --group-by automaton

# The tag axis narrowed to the automation: prefix
datawatch session list --group-by tag --tag-prefix automation:

# Per-node cut of the fleet
datawatch session list --group-by node
```

The grouped read is one REST endpoint (`GET /api/sessions?group_by=...&tag_prefix=...`) shared by the PWA Group-by picker, the MCP `list_sessions` params and the comm verb `sessions groups` — same groups, counts and state mixes everywhere.

### `datawatch session new [flags] <task>`

Start a new AI coding session.

| Flag | Description |
|---|---|
| `--dir` / `-d` | Project directory (default: current working directory) |
| `--name` / `-n` | Optional human-readable name for the session |
| `--backend` | LLM backend to use for this session (e.g. `claude-code`, `aider`) |
| `--launch-role` | Role the session plays: a name from the [role list](datawatch-definitions.md#role-list) (built in: `worker`, `verifier`, `planner`, `judge`, `supervisor`, `doer`, `watcher`). An unknown name is refused. Use `supervisor` for your supervisor session |

**Example:**
```bash
datawatch session new --name "auth refactor" --backend aider "refactor the auth module"
```

### `datawatch session rename <id> <name>`

Set or update the human-readable name for a session.

**Example:**
```bash
datawatch session rename a3f2 "auth refactor"
```

### `datawatch session stop-all`

Kill all running and waiting-input sessions on this host. Equivalent to calling `kill` on each active session.

When the daemon answers, each kill goes through it exactly like `session kill`, so the daemon records the session as killed. Only when the daemon does not answer does the command close the panes itself and write the saved store.

With `--server <name>` or `--url <base>` the command lists and kills the sessions of that datawatch, and never reads or closes anything on this host. If it does not answer, or refuses a kill, the command says so and exits with an error; a session is reported as killed only when that datawatch accepted the kill.

**Example:**
```bash
datawatch session stop-all
```

### `datawatch backend list`

List all registered LLM backends. The active backend (from config or `--llm-backend`) is marked with `*`.

**Example output:**
```
BACKEND      ACTIVE  VERSION
claude-code  *       1.2.3
aider                0.58.0
goose
```

### `datawatch --server <name> <command>`

Target a remote datawatch server for any CLI command. The server must be configured with `datawatch setup server`.

```bash
# List sessions on a remote server named "prod"
datawatch --server prod session list

# Start a session on remote "pi"
datawatch --server pi session new "fix the auth bug"

# Stop the remote daemon
datawatch --server prod stop --sessions
```

### `datawatch session schedule add <session-id> <command> [flags]`

Schedule a command to be sent to an existing session.

| Flag | Description |
|---|---|
| `--at` | When to run: `now`, `HH:MM` (24h), or RFC3339 timestamp. Default: on next input prompt |
| `--session-name` | Target session by name instead of positional ID |
| `--cron` | 5-field cron expression for recurring fires (e.g. `"*/5 * * * *"`) |
| `--schedule-name` | Human-readable label for lookup and cancel |

```bash
# Run when session next asks for input
datawatch session schedule add a3f2 "yes, continue"

# Run at 14:30 today
datawatch session schedule add a3f2 "run the tests" --at 14:30

# Recurring: ping the session every 5 minutes by name
datawatch schedule add --session-name worker "status update" --cron "*/5 * * * *" --schedule-name heartbeat
```

`schedule add`, `list` and `cancel` go through the running daemon. They read or write `schedule.json` directly only when the daemon is proven to be down, never on a secure install. See [the schedule how-to](howto/schedule-rearm.md#the-cli-and-the-running-daemon).

### `datawatch schedule spawn [flags]`

Schedule a fresh ephemeral session to spawn at a time or on a cron, independent of any running session. The spawned session is automatically terminated when it outputs `DATAWATCH_COMPLETE:`.

Includes **overlap guard**: if the previous spawn for this schedule is still running, the cron fire is skipped and `RunAt` advances to the next slot instead of stacking a concurrent run.

| Flag | Description |
|---|---|
| `--task` | Task prompt for the spawned AI session |
| `--shell` | Shell command to run (sets `--subprocess` automatically; no LLM required) |
| `--path` | Working directory (alias for `--dir`) |
| `--dir` | Working directory for the spawned session |
| `--backend` | LLM backend name (e.g. `claude-code`) |
| `--model` | Model name override |
| `--llm-ref` | Unified LLM registry reference (alternative to `--backend`) |
| `--effort` | Thoroughness: `quick`, `normal`, or `thorough` (claude-code: `--effort low`, `medium`, `high`) |
| `--cron` | 5-field cron for recurring spawns (e.g. `"0 * * * *"` for hourly) |
| `--at` | First fire time: `HH:MM` or RFC3339 |
| `--schedule-name` | Name for this schedule entry (for lookup/cancel) |
| `--name` | Human-readable name for each spawned session |
| `--one-shot` | Auto-terminate on `DATAWATCH_COMPLETE:` (default: true) |
| `--ephemeral` | Reap workspace directory when session is deleted |
| `--subprocess` | Run via `bash -c`; exit code signals completion. No Claude Code TUI. |

A recurring spawn (`--cron`) survives a failed start: if a fire cannot start its session (for example the
session cap is reached), the failure is recorded (`last_fire_result: failed`, `consecutive_failures`), a
system alert is raised on the first failure and daily after, and the schedule is re-armed for its next time.
A one-time spawn that fails to start is marked `failed`.

```bash
# Pure shell job — run imap-mcp rule engine hourly (no LLM needed)
datawatch schedule spawn \
  --cron "0 * * * *" \
  --path /home/<user>/workspace/imap-mcp \
  --schedule-name imap-hourly-rules \
  --shell "imap-mcp run-rules --config ~/workspace/dmz-imap.yaml"

# AI task — nightly report with Claude Code
datawatch schedule spawn \
  --cron "0 2 * * *" \
  --path /home/<user>/workspace/project \
  --backend claude-code \
  --schedule-name nightly-report \
  --task "Generate a summary of today's commits and open issues"

# Run once at a specific time
datawatch schedule spawn --at 23:00 --shell "rsync -avz /data /backup"
```

`schedule list` shows run history: FIRES / LAST-FIRE / LAST-RESULT columns (values: `spawned`, `skipped`, `failed`).

### `datawatch result [put | get | list | delete]`

The [agent result store](datawatch-definitions.md#agent-result-store): named JSON results that agents pass to each other.

| Subcommand | What it does |
|---|---|
| `datawatch result put <name> <json-object> [--ttl <seconds>]` | Store or replace an entry, through the running daemon |
| `datawatch result get <name>` | Print one entry. Reads the file, so no daemon is needed |
| `datawatch result list [--prefix <text>]` | List entries. Reads the file |
| `datawatch result delete <name>` | Delete one entry, through the running daemon |

### `datawatch schedule-results [list | history | post]`

Read and post the structured result panel for scheduled jobs — the same data the PWA result panel and the MCP `post_result` / `schedule_results_list` tools operate on.

| Subcommand | What it does |
|---|---|
| `datawatch schedule-results list` | Latest result per schedule: status, title, summary, posted time, retained count, recent-status sequence. `--json` prints the raw API response. |
| `datawatch schedule-results history \<schedule_name\>` | Full retained history for one schedule, oldest first (e.g. `datawatch schedule-results history "imap-mcp run-rules"`). |
| `datawatch schedule-results post …` | Post a structured result for a session (`POST /api/sessions/{id}/result`) |

`post` flags:

| Flag | Required | Description |
|---|---|---|
| `--title` | yes | Human-readable result title |
| `--status` | no (default `ok`) | `ok`, `warn`, or `error` |
| `--summary` | no | One-line summary |
| `--metrics` | no | JSON object of scalar metrics, e.g. `{"active_rules": 40}` |
| `--table` | no (repeatable) | JSON table: `{"title": "…", "columns": […], "rows": [[…]]}` |
| `--markdown` | no | Longer markdown report / findings section |
| `--file` | no | Seed the payload from a JSON file; individual flags override its fields |
| `--session` | outside a spawned session | Session to post for; defaults to `DATAWATCH_SESSION_ID` inside a spawned scheduled-job session |

```bash
# From inside a spawned scheduled-job session (no --session needed;
# the daemon injects DATAWATCH_SESSION_ID + DATAWATCH_RESULT_TOKEN):
datawatch schedule-results post \
  --title "40 active rules" \
  --status ok \
  --summary "2 messages actioned" \
  --metrics '{"active_rules": 40, "actioned": 2}' \
  --table '{"title":"Actions","columns":["action","count"],"rows":[["reply",1],["flag",1]]}'

# From outside, on behalf of a session (needs an operator token):
datawatch schedule-results post \
  --session host-a1b2 \
  --title "40 active rules" \
  --status ok \
  --file result.json

# Inspect what the panel is showing:
datawatch schedule-results list
datawatch schedule-results history nightly-report
```

Payload rules (enforced client-side before any request and re-checked by the daemon): `title` required; `status` one of `ok`/`warn`/`error`; `metrics` a flat object of scalars; at most 20 tables of 100 rows each; long strings are truncated with a `…(truncated)` marker; the whole payload must serialize to ≤ 64 KB. A session that belongs to a named schedule keeps its last N results (default 20, `results.schedule_history_limit`); every post also updates the session's status-board result slot.

### `datawatch session schedule list`

List all scheduled commands, including run history for spawn-type entries (FIRES, LAST-FIRE, LAST-RESULT columns).

### `datawatch session schedule cancel <schedule-id-or-name>`

Cancel a pending scheduled command by ID or schedule name.

### `datawatch session send <session-id> <text>`

Send text input directly to a session via the dedicated `POST /api/sessions/send` endpoint. Unlike the general command router, this bypasses text-command parsing so the text is always delivered as raw input.

```bash
datawatch session send a3f2 "yes, proceed"
```

When the daemon refuses the input, the command prints the reason and exits with an error.
It types into the session's terminal itself only when no answer comes back from the daemon, and never
for an Ollama or OpenWebUI session.

The text is typed into the session and then submitted with Enter. For a long or multi-line message the daemon first waits for the terminal to take in the paste and, if the text is still sitting in the input box after the Enter, presses Enter again (at most twice more). See [message submission](operations.md#message-submission-to-a-session-paste-wait-and-enter-retry).

### `datawatch cmd add <name> <command>`

Add a named command to the saved command library.

```bash
datawatch cmd add approve "yes"
datawatch cmd add reject "no"
datawatch cmd add abort $'\x03'   # Ctrl-C
```

### `datawatch cmd list`

List all saved commands.

### `datawatch cmd delete <name>`

Delete a saved command by name.

### `datawatch seed`

Pre-populate the command library and output filter store with useful defaults.

Seeded commands: `approve` (yes), `reject` (no), `enter` (newline), `continue`, `skip`, `abort` (Ctrl-C)

Seeded filters include common claude-code patterns:
- Prompt detection patterns (they only mark a session as waiting for input)
- Rate limit messages → alert
- Trust dialog → alert (no auto-approve)

No seeded filter types into a session.

Existing entries are never overwritten by `seed`.

### `datawatch filter`

```bash
datawatch filter list
datawatch filter add "build failed" --action alert --value "Build failed"
# A filter that types: confirm on purpose; it is created turned off.
datawatch filter add "waiting for the next batch" --action send_input --value "continue" --types-input
datawatch filter toggle <id> --enable
datawatch config set session.input_filters_enabled true
datawatch filter delete <id>
```

In chat: `filter list` and `filter disable <id>`. Rules for filters that type: [Output filters that type into sessions](datawatch-definitions.md#output-filters-that-type-into-sessions).

### `datawatch reload`

Hot-reload daemon config (BL17 — SIGHUP equivalent). Re-reads
`~/.datawatch/config.yaml` and re-applies messaging + LLM + observer
wiring without restarting the daemon. Use after `datawatch config set`
or after editing the YAML directly. For changes that aren't
hot-reloadable (port + log path), use `datawatch restart`.

```bash
datawatch reload
```

Posts to `/api/reload` on the running daemon. Same surface available
via the MCP `reload` tool and the SIGHUP signal.

### `datawatch git-hosts`

List every configured git host with its live readiness — against the
daemon (the applied config, defaults applied), which is the point of
difference from `datawatch config get git`. Each line shows the host
name, kind, base URL, credential source (a vault host shows the
secret's **name**, never its value), the readiness fields — logged in,
account, scopes, `sign_tags` — and, when login or scope is missing, a
`problem` with the `fix_command` to run. The same data is behind
`GET /api/git/hosts`, the MCP `git_hosts_status` tool and the comm
channel's `configure git.hosts list`. To change a host, use
`datawatch config set git.hosts.<name>.<field> <value>` (one field of
an existing host; the daemon refuses a rejected patch wholesale and
echoes the key back, never the stored value); to test a host's live
connection use the MCP `git_hosts_test` tool, the comm channel's REST
passthrough, or `POST /api/git/hosts/<name>/test`. Full walkthrough in
[howto/git-hosts.md](howto/git-hosts.md).

### `datawatch ask <question>`

Single-shot LLM ask — no tmux session, no log files. Returns the
answer to stdout. Routes through `/api/ask` which honors the
`autonomousGuardrail` redaction in autonomous-mode environments.

| Flag | Default | Description |
|---|---|---|
| `--backend` | `ollama` | `ollama` or `openwebui` |
| `--model` | (backend default) | Model name override |

### `datawatch assist <question>`

Like `ask` but routes through the rules engine first — applies
routing-rules, RTK token-savings logging, and project-context
auto-attach if a project profile maps the cwd.

### `datawatch identity <subcommand>`

Manage the operator identity through the running daemon (`/api/identity`). Every
write keeps a timestamped backup of the identity it replaces in the
`identity-backups` folder next to `identity.yaml`; `identity.backups_to_keep`
(default 10, minimum 1) sets how many are kept. A write that would replace a
saved identity with an empty one is refused by the daemon (HTTP 409,
`identity_wipe_refused`), and the CLI prints that sentence, says nothing was
written and points at `identity reset`.

| Subcommand | Description |
|---|---|
| `get [--field <name>]` | Print the identity, or one field. |
| `show` | Alias for `get`. |
| `set --field <name> --value <value>` | Merge one field (comma-separated for list fields); other fields are kept. |
| `edit` | Open `identity.yaml` in `$EDITOR`. |
| `configure` | Interactive six-step setup wizard. |
| `backups [--json]` | List the saved backups, newest first: name, local time, role, number of fields with content. `no backups yet` when there are none. `--json` prints the daemon's reply unchanged. |
| `restore [--backup <name>]` | Bring a backup back and print the restored identity. Without `--backup` (or with `--backup latest`) the newest backup with content is used. The identity being replaced is backed up first, so a restore can be undone. |
| `reset [--yes]` | Clear the identity on purpose; a backup is kept and `restore` undoes it. Without `--yes` you are asked to type `RESET`; anything else cancels and sends nothing. With no terminal on stdin `--yes` is required. |

```bash
datawatch identity backups
datawatch identity restore --backup identity-20261028T080000.000Z.yaml
datawatch identity reset --yes
```

Chat has the same list and restore (`identity backups`, `identity restore
<name|latest>`) but no reset; see [`identity`](#identity--identity-backups--identity-restore-namelatest).

### `datawatch autonomous <subcommand>`

PRD lifecycle — full CRUD parity with the REST + MCP surfaces.

| Subcommand | Description |
|---|---|
| `status` | One-shot status (running PRDs, child PRD count, max recursion depth, blocked PRDs, verdict counts). An Automaton whose completion review blocked it carries `rules_review_outcome`; `get <id>` (CLI `prd-get`) prints the same action line and finding bullets, and `prd-get` prints a `status: <words>` line and `prd-list` one `<title> (<id>): <words>` line per row that carries the `status_detail` block, on standard error beside the unchanged JSON (a row without the block prints no line), and a parked Automaton accepts add-task and a re-run |
| `config get/set` | Get / set autonomous engine config (max_recursion_depth, auto_approve_children, per_task_guardrails, per_story_guardrails) |
| `learnings` | List engine learnings (BL202) |
| `unlanded-work [--json]`, `unlanded-work keep <branch> [--note <text>]`, `unlanded-work archive-branch <branch>`, `unlanded-work delete-worktree <branch> --confirm` | List the archived Automaton branches whose commits are not on the default branch, each with a recommendation (landed, superseded or needs a decision), preceded by counts per landing state and age band and the oldest pending branch, and act on one: keep it, move it under the archive refs, or write a bundle backup and then delete its worktree and branch. Same as `GET /api/autonomous/unlanded-work` and the three `POST` actions; the list is also the `autonomous_unlanded_work` MCP tool (read-only) and the chat verb `autonomous unlanded-work [keep\|archive-branch\|delete-worktree <branch> [confirm]]`. See [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md) |
| `branch-reap [--json]` | The task sub-branch reaper's report: the branches a pass would reap (with the Automaton, the containment, the commit count, the backup ref) and a plain reason, the ones held back with the reason they were kept, every backup ref under `refs/datawatch/reap-backup/`, and the retention in days. A report — nothing is backed up, deleted or restored. `GET /api/autonomous/branch-reap`; also the `autonomous_branch_reap` MCP tool (read-only) and the chat verb `autonomous branch-reap`. See [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md) |
| `branch-reap-run [--json]` | Perform one branch reap pass: each listed task sub-branch is backed up to `refs/datawatch/reap-backup/` first and only then deleted; the Automata that are still pending, the branches that are not contained, and an in-progress merge are held and listed with a plain reason. A pass already running answers a conflict, not a silent skip. `POST /api/autonomous/branch-reap/run` (takes no body); also the `autonomous_branch_reap_run` MCP tool. There is no chat verb and no PWA run button |
| `branch-reap-restore <branch> [--json]` | Recreate one reaped task sub-branch from its newest backup ref (`<branch>` is the branch name from the `branch-reap` report; a branch that was never reaped is refused). `POST /api/autonomous/branch-reap/restore` with `{"branch": "..."}`; also the `autonomous_branch_reap_restore` MCP tool, the chat verb `autonomous branch-reap-restore <branch>`, and the **Restore** button on the PWA Branch reaper card (Automata → Events) |
| `standard-tasks [--project <dir-or-alias>] [--json]` | List the standard tasks the decomposer adds to each story — the built-in pack (changelog entry, parity-issue draft, docs set, bounded load-step rule, final gate, version note) with any operator overrides resolved for the `--project`: a table of `ID TITLE KIND ENABLED MODE RUNNER` (`mode` is `llm`, `daemon` or `off`; `runner` is `session`, `script gate`, `daemon` or `none`); `--json` prints the `GET /api/autonomous/standard-tasks[?project=…]` body `{enabled, tasks[]}` untouched. A read: nothing is written. Chat word: `standard tasks` (or `autonomous standard-tasks`) |
| `progress [--json] [--automation <id>] [--tag <id>]... [--tag-match any\|all] [--since <date>] [--until <date>]` | Automata progress: counts by kind, work left (known and estimated, shown separately), the completion range with its methods, lead time and inactive windows. `--tag` is repeatable and `--tag-match all` counts only Automata carrying every selected tag (any one by default). `--json` prints the `GET /api/autonomous/progress` body untouched; chat: `progress [automation=<id>] [tag=<id> ...] [tag_match=<any\|all>] [since=<date>] [until=<date>]` |
| `progress-trend [--days <n>] [--tag <id>]... [--tag-match any\|all] [--json]` | How the completion range moved over the saved daily snapshots (1 to 365 days, default 30); `--tag` is repeatable and scopes the tags the reply reports. `GET /api/autonomous/progress/trend`; chat: `progress trend [days] [tag=<id> ...] [tag_match=<any\|all>]` |
| `progress [--json] [--automation <id>] [--tag <id>] [--since <date>] [--until <date>]` | Automata progress: counts by kind, work left (known and estimated, shown separately), the completion range with its methods, lead time and inactive windows. `--json` prints the `GET /api/autonomous/progress` body untouched; chat: `progress [automation=<id>] [tag=<id>] [since=<date>]` |
| `progress-trend [--days <n>] [--json]` | How the completion range moved over the saved daily snapshots (1 to 365 days, default 30); `GET /api/autonomous/progress/trend`; chat: `progress trend [days]` |
| `timeline [--json] [--project <dir>] [--automaton <id>] [--stage <id>] [--kind <kind>] [--tag <id>] [--release-plans]` | Draw the Automata timeline as text bars: one line per member, every bar scaled to the same span — `#` work, `X` blocked time, `~` waiting time, `T` the today marker column, `P` the projected finish line; `--json` prints the `GET /api/autonomous/timeline` body untouched; `--release-plans` groups each project's Automata under their release plans; chat: `timeline [project=<dir>] [automaton=<id>] [stage=<id>] [kind=<kind>] [tag=<id>] [release_plans=on]`. See [howto/automata-timeline.md](howto/automata-timeline.md) |
| `lane-fill [--limit <n>] [--json]` | Lane fill: each GPU and Claude lane with what it is running or why it is idle, a `Lane counts:` line (effective, configured and source for each lane kind, for example `gpu 2 of 2 (config), claude 1 of 3 (LLM caps)`), a `Mode per lane kind:` line when a kind's mode differs from the base mode, the queued eligible counts, a `Waiting with no live work (their lane is left idle for the next eligible work)` block with one line per running Automaton that holds no live work (its reason code is `waiting_review_merge`, `merge_stalled` or `no_task_startable`), and the newest decisions; a decision that refused an Automaton shows its reason code in brackets in front of the reason text, for example `[stale] Automaton last updated 101 hours ago, older than the 72 hour stale limit` (`--limit` 1 to 1000, default 50). `--json` prints the `GET /api/autonomous/lane-fill` body untouched; a bad `--limit` is refused before anything is sent |
| `lane-utilization [--window <duration>] [--bucket <n>] [--decisions <n>] [--json]` | How the lanes were used over a window ending now: one line per lane with a 20-cell bar of busy share and the percent, an `[idle with eligible work ...]` marker for a lane that sat idle while work it could take was queued, the runs count and the mean queue wait; then the backend mix, a `Verifier slots:` line (total, in use, free) when a verifier pool has a limit, the lane fill mode with its newest decisions, and plan usage in points and tokens (never dollars). `--window` is a duration such as `6h`, `24h` or `7d` from 1h to 30d (default 24h), `--bucket` 1 to 288 (default 24), `--decisions` 1 to 20 (default 20). `--json` prints the `GET /api/autonomous/lane-utilization` body untouched; a bad flag is refused before anything is sent |
| `merge-shadow status` / `merge-shadow compare <automaton-id>` | Merge shadow (Phase 4, shadow mode): `status` prints the matched / different comparison counts per release size (`patch`, `minor`, `major`, `none`) summed over all projects, plus `agreement streak N of T (met|not met, C compared)` per project that has stored comparisons, or the one line `no merge shadow comparison exists yet`; `compare <automaton-id>` prints that Automaton's comparison — release size, matched / different / not-compared counts, and each difference as `<field> [<severity>]: planned “\<planned\>”, landed “\<landed\>”` — or `no merge shadow comparison exists for Automaton <id>`. Read-only: `GET /api/autonomous/merge/shadow`; chat: `autonomous merge-shadow` (one summary line with a `streak:` part, or `No merge comparisons yet`). Walkthrough: [howto/merge-shadow.md](howto/merge-shadow.md) |
| `triage [--automation <id>] [--prd <id>] [--status failed\|blocked] [--json]` | Triage records: one row per failed or blocked Automaton — identity, the failed task, first-seen and alarm times, the retry budgets shown as given, the notes, and the alarm threshold in `alert_minutes`. `--status` is `failed` or `blocked` (case-sensitive, refused locally for anything else); an empty list prints its own line. `--json` prints the `GET /api/autonomous/triage` body untouched; chat: `autonomous triage [automation-id]` (one optional positional argument, the automation id) |
| `decisions [automaton-id] [--prd <id>] [--state open\|answered\|withdrawn\|expired] [--limit <n>] [--json]` | Operator decisions, newest first: one line each with the id, the state, the question (cut to 120 characters) and, for an answered decision, the answer id, the actor and the quote verbatim; a task held on a decision is named on its line with its wait reason. The Automaton id is the argument or `--prd` (give it once). `--limit` is a positive number, default 100, a larger value is capped at 1000. `--json` prints the `GET /api/autonomous/decisions` body untouched; chat: `autonomous decisions [automaton-id]`. A read: nothing is written |
| chat: `decision-records [automaton-id]` / `decision-record <id>` / `decision-record create <json>` / `decision-record withdraw <id> [reason]` | Decision records over the chat channel (no CLI subcommand): the list holds at most the ten newest, one per line — the id, the question state, the title cut to 80 characters and, for an answered record, who answered and the quote cut to 120 characters; the single record shows it whole (title, situation, options with their trade-offs, the recommendation, the state, the answer, the document change report and the follow-up); `create` sends one JSON body (the same content fields as the REST create) and replies with the record id, the question id and any clarity warnings — a refusal replies with the findings; `withdraw` sends the optional reason and confirms. `GET/POST /api/autonomous/decision-records`, `GET /api/autonomous/decision-records/{id}`, `POST /api/autonomous/decision-records/{id}/withdraw` |
| `subscribe --on <kind> [--level prd|task] [--prd <id>] [--task <id>] --sink comm\|session\|topic\|alert --target <t> [--send <text>] [--one-shot] [--coalesce] [--expires <secs>]` | Subscribe to Automaton lifecycle events and route them to a sink (BL427 phase 3); `--on` is repeatable; shorthand words map to task kinds, full kinds pass through |
| `unsubscribe <id>` | Delete a lifecycle-event subscription by id (BL427 phase 3) |
| `subscriptions [--owner <owner>]` | List lifecycle-event subscriptions, optionally scoped to one owner (BL427 phase 3) |
| `prd list/get/create/decompose/edit/edit-task/delete/instantiate/run/cancel` | PRD CRUD (cancel + edit + delete added in v5.19.0); `prd-edit-task` also takes `--verification-script <path>` and `--verification-script-reason <text>`, and the chat verb is `autonomous edit-task <prd> <task> [verification_script=<path>] [verification_script_reason=<text>]` — see [howto/automaton-verification-scripts.md](howto/automaton-verification-scripts.md). Adding, editing or removing stories and tasks recomputes a stored plan coverage report, so Approve can become blocked or unblocked ([how-to](howto/plan-coverage-filters.md#after-you-change-the-plan)) |
| `prd approve/reject/request-revision` | BL191 Q1 review/approve gate (v5.2.0) |
| `prd-resume <id> [--note ...]` (alias `resume`) | Resume a paused PRD or one the boot-resume gate parked; chat: `autonomous resume <id> [note]`; REST `POST /api/autonomous/prds/{id}/resume` |
| `prd children` | List child PRDs spawned via SpawnPRD (v5.9.0, BL191 Q4) |
| `prd set-llm/set-task-llm` | Pin LLM backend/effort/model at PRD or task scope (v5.4.0, BL203). Worker and guardrail LLM changes are refused (HTTP 409) while the Automaton is planning; wait for the plan to finish. The story and task setters and the Automation `set_llm` (backend, model or effort) follow the same rule; for an Automation the refusal holds while any member Automaton is planning. A planning-LLM-only change is still accepted and requeues the plan. |
| `prd failure-escalation show\|set\|clear <id> [--task <task>]` | Show, set or clear the failure escalation override on an Automaton or one task. Chat: `autonomous set-failure-escalation <id> [task] clear \| enabled=true\|false max_failures=N steps=backend:model[@attempts],...`. REST `POST /api/autonomous/prds/{id}/set_failure_escalation` |
| `prd resolve-review <id> --task <task> --action retry\|cancel\|accept` | Retry (optionally with a new spec, worker, file scope, read-only mark, report path or note), cancel or accept a task held for operator review; accept on a [task a restart cut off](howto/restart-with-work-running.md#a-worker-a-restart-cut-off) marks it done on your word. Works while the Automaton is running other tasks; there is no wait and no second executor. Chat: `autonomous review-task <id> <task> retry\|cancel [backend=X] [model=Y] [effort=Z] [files=a,b] [read_only=true\|false] [report_path=<path>] [spec=...] [note=...]`. REST `POST /api/autonomous/prds/{id}/resolve_task_review` |
| `datawatch config set autonomous.failure_escalation.max_failures 4` | Daemon-wide failure escalation default (also `.enabled` and `.steps`). Chat: `configure autonomous.failure_escalation.max_failures=4` |
| `prd-set-task-verification-llm <id> --task <task>` / `prd-set-story-verification-llm <id> --story <story>` / `prd-set-verification-llm <id>` | Pick the LLM that verifies one task / every task in a story / the whole Automaton. Flags `--backend` / `--model` / `--effort`; omitted flags are unchanged, `--backend ""` clears. Precedence task > story > Automaton > global `autonomous.verification_*` (v9.0.70) |
| `prd-set-notify-events <prd-id> <kind,kind,...|inherit>` | Replace the Automaton's notify set — the list of lifecycle event kinds that produce notifications for it (Unreleased). Kinds are comma-separated; `inherit` (or an omitted/empty list) clears it back to the guardrail-profile tier, then the global `autonomous.notify.default_events`. Validates against the known kinds (`prd.updated` is not a valid kind). `POST /api/autonomous/prds/{id}/set_notify_events`; audit action `autonomous_notify_events_changed` |
| `tag-list [--include-sub] [--counts]` (alias `tags`) | List Automata tags as a tree (`parent_id`) with the number of Automata carrying each; `--counts` adds subtree and direct counts for Automata and sessions plus the untagged totals (the subtree count is the figure a tag browser shows); `GET /api/autonomous/tags[?counts=true]` |
| `tags repair [--from <file>]... [--apply] [--json]` (also under `tag-list repair`) | Tag repair: restore or merge the tag IDs that Automata, sessions or tag parents name and that have no record. A dry run unless `--apply`. `--from` reads saved copies of tag records. `POST /api/autonomous/tags/repair`. See [howto/automata-tags.md](howto/automata-tags.md) |
| `tags sweep [--dry-run] [--json]` (also under `tag-list sweep`) | Tag sweep: apply the in-force `tags.placement` settings to what already exists — re-derives the system tags of every Automata-owned session and object (automata, tasks, automations, templates, decision records, held questions) and writes only the ones that differ (a second run changes nothing). The operator's own tags are a separate field the sweep never reads or writes. `--dry-run` runs the full re-derivation and reports the would-be counts without writing anything; the reply is a per-kind tally of examined / changed / unchanged / failed, printed as one row per kind, and `--json` prints the `POST /api/autonomous/tags/sweep` body untouched; chat: `autonomous tags sweep [dry-run]` |
| `tag-create <name> [--parent <id>] [--color <hex>] [--description <text>]` | Create a tag, optionally nested under a parent; `POST /api/autonomous/tags` |
| `tag-rename <id> <new-name>`, `tag-color <id> <color>`, `tag-move <id> --parent <new-parent-id\|root>` | Edit a tag; `PATCH /api/autonomous/tags/{id}`. A move that would make a tag its own ancestor is refused; a *system* tag (one the daemon keeps, such as an auto tag) cannot be renamed or moved — only recolored |
| `tag-delete <id>` | Delete a tag; refused while it has child tags, refused while a system tag, and refused with a count while Automata still carry it |
| `tag-registry` | Show this daemon's shared tag registry status: role (standalone, keeper or peer), keeper, stale, last sync, revision, pending sync count, notes and last sync error; the `registry` field of `GET /api/autonomous/tags` |
| `tag-registry-dismiss <note-id>` | Dismiss one merge or removed-on-keeper note on this daemon; `POST /api/autonomous/tags/registry/notes/{id}/dismiss`. An unknown note is refused with 404 |
| `prd-set-tags <prd-id> [--tags <id1,id2,...>] [--primary <tag-id>]` | Replace the tags on an Automaton (an empty `--tags` value clears them) and/or set its primary tag, used for sorting (an empty `--primary` clears it). Give `--primary` alone to keep the tags; `POST /api/autonomous/prds/{id}/set_tags` |
| `session tags <session-id> --tags <id1,id2,...>` | Replace the tags a session carries itself (an empty `--tags` value clears them). Inherited tags come from the Automaton and are not set here; `POST /api/sessions/tags` |
| `attention` | List the Automata that need attention: the attention statuses (`blocked`, `needs_review`, `paused` by default) plus any with a task held for review; `GET /api/autonomous/attention`. When the completion review blocked an Automaton, its item carries `rules_review_outcome`: the CLI and chat print an action line (`fix task created`, `fix task failed`, `retries spent` or `auto-fix off`) with the retries spent of the budget, then each finding (the problem the completion review found) as a bullet; chat shows up to five findings and `+N more`. `--json` prints only the raw body. A parked Automaton accepts add-task and a re-run |
| `prd-set-kind <id> <feature\|bug\|other>` | Set the Automaton kind the progress figures count it under; an unknown kind is refused before anything is sent; `POST /api/autonomous/prds/{id}/set_kind` (body `{"kind": ...}`, an empty kind derives it again) |
| `prd-set-project <id> <project\|"">` | Link an Automaton to a configured project; an empty name or `clear` removes the link. An unknown name is refused and the message lists the configured projects; `POST /api/autonomous/prds/{id}/set_project` (body `{"project": ...}`) |
| `project-link-backfill [--apply]` | Report which Automata with no project link belong to the datawatch project (dry run by default, prints the table and the counts); `--apply` writes the links; `POST /api/autonomous/project-link-backfill` (body `{"apply": true}`). Config: `autonomous.project_link_backfill_apply` |
| `prd-create <spec> --kind <feature\|bug\|other>` | Give the kind at creation; omit it to derive the kind from the title and spec |
| `prd-set-lane-preference <id> <gpu\|claude\|any>` | Set which lane an Automaton may take; an unknown value is refused before anything is sent; `POST /api/autonomous/prds/{id}/set_lane_preference` (body `{"lane_preference": ...}`) |
| `prd-set-outcome <id> --outcome <delivered\|superseded\|dropped\|held> [--via <id>] [--note <text>] [--archive]` | Record how a finished Automaton ended; `--via` names the twin that delivered the work (it must carry a shipped record) or the replacement (required for superseded); `--archive` archives it in the same step; `POST /api/autonomous/prds/{id}/outcome` |
| `prd-cancel <id> [--outcome <class>] [--via <id>] [--note <text>]` | Cancel an Automaton and record its outcome in the same step; without `--outcome` the daemon derives it (delivered with a shipped record, dropped when its work was left unfinished) |
| `outcome-check [--run] [--json]` | The standing check of closed work: findings by kind, and the intent proof counts; `--run` runs it now; `GET`/`POST /api/autonomous/outcome-check` |
| `deploy-record --release <release> [--version V] [--host H] [--health passed\|failed\|unchecked] [--detail T] [--at RFC3339]` | Record a release deploy onto the Automata shipped in it; `POST /api/autonomous/deploy/record` |
| `prd-create <spec> --lane-preference <gpu\|claude\|any>` | Give the lane preference at creation; omit it to take any lane |
| `config-set '{"priority_by_kind":{"bug":90,"feature":10}}'` / `config-get` | The capacity-queue kind → priority table (`autonomous.priority_by_kind`): the shipped rows are bug=80, maintenance=70, feature=20, other=0; a kind you name is set exactly as given (a zero holds it at the back), a kind you leave out keeps its shipped value. Integer values ≥ 0 only — a non-number, a fraction or a boolean is refused. `{}` or the empty string clears the table back to the shipped defaults. The same key works via `datawatch config set autonomous.priority_by_kind '{"bug":90}'` and comm `configure autonomous.priority_by_kind=bug=90,maintenance=50`. `config-get` prints the effective table. [How-to](howto/autonomous-priority-by-kind.md) |
| `config-set '{"defect_intake_automation":"MyAutomation"}'` | Name the Automation that new kind:bug defect filings are offered to (`autonomous.defect_intake_automation`); empty by default (a filing then records `not_configured` and nothing is offered — never guessed). The outcome lands on the Automaton (`defect_intake.outcome`: `offered` \| `not_configured` \| `skipped` \| `error`). [How-to](howto/autonomous-priority-by-kind.md) |
| per-Automaton priority pin | No CLI subcommand: pin with MCP `autonomous_prd_set_priority id=<id> priority=<n>` or REST `POST /api/autonomous/prds/{id}/set_priority {"priority":<n>}` (or the Automaton's settings in the web app). The pin is recorded with `priority_source: explicit` and always wins for that Automaton, including an explicit 0; `autonomous_prd_get` reads back `priority` + `priority_source` (`explicit` \| `kind` \| `default`). The related `datawatch session priority <id> <n>` sets a *session's* queue priority, not an Automaton's. [How-to](howto/autonomous-priority-by-kind.md) |
| `prd-set-task-node <automaton-id> --task <task-id> --node <node>` | Pin one task to a compute node; an empty `--node` clears the pin. A node that does not serve the task's model is refused with a message naming the model and the node (or applied with a warning when `autonomous.model_routing.refusal_mode` is `warn`); `POST /api/autonomous/prds/{id}/set_task_node`; chat: `autonomous set-task-node <automaton> <task> <node\|clear>` |
| `prd-set-story-node <automaton-id> --story <story-id> --node <node>` | Pin every task of a story to a compute node (a task's own pin wins); an empty `--node` clears the pin; same checks; `POST /api/autonomous/prds/{id}/set_story_node`; chat: `autonomous set-story-node <automaton> <story> <node\|clear>` |
| `overlap [spec] [--title <t>] [--spec <s>] [--json]` | Search before create: the Automata, registry rows and unmerged branches that already cover a plan's title and spec, best match first. Give the spec as the argument or with `--spec`, and the title with `--title`; either one alone is enough. A read: nothing is written, and it runs in every create-search mode. `--json` prints the `GET /api/autonomous/overlap` body untouched; chat: `autonomous overlap <text>` (the text is the spec) |
| `archived-unmerged [--json]` | The archived-unmerged finder: the archived Automata whose work branch still holds commits that are not on the base branch, newest archive first — title, id, former status, branch and commits ahead, or the reason the comparison failed; a branch already carried is named with the draft it carried to. A read: git is only read, and nothing is deleted or merged. `GET /api/autonomous/archived-unmerged`; also the `archived_unmerged_list` MCP tool and the chat verb `autonomous archived-unmerged`. See [howto/automata-archive.md](howto/automata-archive.md) and the `archived_unmerged` finding in [howto/automation-supervisor-watch.md](howto/automation-supervisor-watch.md) |
| `archived-unmerged carry-forward <id> [--force] [--json]` | Carry an archived Automaton's unmerged work forward: creates a new draft — not approved, nothing run — with the archived record's title, spec and branch, linked back by `carried_from_id`, and prints it. The archived record and its branch are not changed and nothing is merged or deleted. Refused when the record is not archived, has no branch, the branch is gone or has nothing ahead of base, the comparison could not be made, or it was already carried (`--force` carries it again). `POST /api/autonomous/archived-unmerged/{id}/carry-forward` (body `{force, actor}`); also the `archived_unmerged_carry_forward` MCP tool and the chat verb `autonomous archived-unmerged carry-forward <id> [force]` |

Comm channels: `autonomous tags [counts]`, `tags sweep [dry-run]`, `attention`, `session-tags <session-id> <tag-id1,tag-id2,...>` (omit the list to clear), `set-primary <prd-id> <tag-id|none>`, `tag-create <name> [parent=<id>] [color=<hex>] [description=<text>]`,
`tag-rename <id> <new-name>`, `tag-move <id> <parent-id|root>`, `tag-color <id> <color>`,
`tag-delete <id>`, and `set-tags <prd-id> <tag-id1,tag-id2,...>` (omit the list to clear).
`tag-registry` shows the shared tag registry status and `tag-registry-dismiss <note-id>` dismisses one of its notes on this daemon.
The registry itself, and the feature-access table for its endpoints, are in [api/autonomous.md](api/autonomous.md#shared-tag-registry).
`set-notify-events <prd-id> [kind,kind,...|]` likewise sets the Automaton's notify set (omit the list to clear back to inherit); `status` includes the global notify tier and every Automaton's override.

The guardrail-profile notify tier is the same story one level up: `datawatch guardrail profile create --name <name> [--guardrails <list>] --notify-events kind,kind,...` / `datawatch guardrail profile update <id> --notify-events kind,kind,...` (`inherit` or an omitted value clears the tier back to the global default; on `update`, omitting leaves it unchanged), and comm `guardrail profile notify-events <id> <kind,kind,...|inherit>` (or an omitted list). See the how-to [howto/guardrail-library.md](howto/guardrail-library.md), section *Notify events on a profile*.

Comm channels for the progress figures: `progress [automation=<id>] [tag=<id> ...] [tag_match=<any|all>] [since=<YYYY-MM-DD>] [until=<YYYY-MM-DD>]`
and `progress trend [days] [tag=<id> ...] [tag_match=<any|all>]` (see their
own section above), and
`autonomous set-kind <prd-id> <feature|bug|other>` to set an Automaton kind.

Comm channel for the project link: `automaton project <id> <name|clear>` links an Automaton to a configured project (or clears the link), and `automaton project-backfill [apply]` reports which unlinked Automata belong to the datawatch project (`apply` writes the links). Both also work as `autonomous project ...` and `autonomous project-backfill ...`. See `docs/howto/projects-tab.md`.

Comm channel for the timeline chart: `timeline [project=<dir>] [automaton=<id>] [stage=<id>] [kind=<kind>] [tag=<id>] [release_plans=on]`
(see its own section above) replies with the summary the CLI draws its text
bars from: the counts line, then one line per Automaton with its done and
blocked members and its finished or projected date.

Comm channels for lane fill: `autonomous lane-fill [limit]` replies with the same lines as the CLI: one line per lane,
the lane counts line, the per-kind modes line when a kind's mode differs from the base mode, the queued
eligible counts, the same `Waiting with no live work` block when an Automaton is waiting, then the newest five decisions (`limit` is how many decisions are read). A decision that
refused an Automaton shows its reason code in brackets in front of the reason text, for example
`[held] ...`; the codes are `operator_hold`, `stale`, `held`, `sequenced_after_unshipped`, `proposal_not_confirmed`,
`proposal_missing`, `main_carries_work`, `worktree_invalid`, `plan_coverage_blocked` (a `needs_review` Automaton whose stored plan-coverage record fails the approve gate in `block` mode with no covering acknowledgment), `already_shipped` (the Automaton's own record already carries a release and a merge commit: it never starts and is marked delivered) and `operator_pause` (the operator has paused new work for it: it waits until the operator resumes). And
`autonomous set-lane-preference <prd-id> <gpu|claude|any>` sets the lane an Automaton may take.

Comm channel for lane utilization: `autonomous lane-utilization [window]` replies with a short summary of at most 15 lines: one line per lane with its busy percent and an `[IDLE with eligible work ...]` flag, the lane fill mode, the newest decision, and plan usage in points and tokens (never dollars). `window` is a duration such as `6h`, `24h` or `7d` from 1h to 30d (default 24h); a bad window is refused before anything is sent.

Comm channel for triage records: `autonomous triage [automation-id]` (one optional positional argument, the automation id) replies with one line per record (newest first) and the alert threshold; extra arguments are refused, the daemon's refusal (no manager) is passed through. The records are read: the daemon neither starts nor retries from one of them.

Comm channel for operator decisions: `autonomous decisions [automaton-id]` (one optional positional argument, the Automaton id) replies with the newest ten decisions, one line each, in the same text as the CLI; extra arguments get a usage reply. The decisions are read: nothing is answered or changed from this verb.

Comm channel for the overlap read: `autonomous overlap <text>` takes the spec of the plan you are about to create (everything after the verb) and replies with one line per warning, best match first, or `No overlaps found.`. It is a read and writes nothing; a bare `autonomous overlap` is refused with the usage line. The create-search mode and threshold are configuration keys, not commands: `datawatch config set autonomous.automation.create_search_mode=on` (or `shadow`, or `off`), and `autonomous.automation.create_search_threshold` (above 0, at most 1). In chat, `configure autonomous.automation.create_search_mode=on`.

Branch refresh: `datawatch autonomous branch-refresh <id> enabled|disabled|inherit` sets the per-Automaton override. `enabled` refreshes that Automaton's branch from main between tasks even when the daemon setting is off, `disabled` never refreshes it, `inherit` clears the override so the daemon setting applies; setting it also resets a refresh a merge conflict stopped. Chat: `autonomous branch-refresh <id> enabled|disabled|inherit`. The numbers across Automata: `datawatch autonomous branch-refresh-stats` (chat: `autonomous branch-refresh-stats`). The daemon settings are configuration keys, not commands: `datawatch config set autonomous.branch_refresh_enabled true` and `autonomous.branch_refresh_behind_limit 5`. In chat, `configure autonomous.branch_refresh_enabled=true`. See `docs/howto/automaton-branch-refresh.md`.

Lane fill settings are configuration keys, not commands: `datawatch config set autonomous.lane_fill.mode shadow` (or `on`, or `off`), and the other `autonomous.lane_fill.*` keys. In chat, `configure autonomous.lane_fill.mode=on`. `autonomous.lane_fill.stalled_merge_minutes` (whole number 0 or more, default 30, 0 = off) sets how long a verified task's merge may stay pending before its Automaton stops holding a lane; a negative, fractional or non-numeric value is refused. The keys and the surfaces are listed in the Lane fill section of `docs/operations.md`.

### `datawatch compute node served-models [name] [--model M] [--backend B] [--refresh] [--json]`

Show which models each compute node serves. One line per node: name, kind, number of models, `fresh` or `cached, <n>s old`, then the models. A node whose models could not be read says why; a disabled node is listed and not read. Reads `GET /api/compute/served-models`; chat: `compute node models`; MCP: `compute_served_models`.

| Flag | Description |
|---|---|
| `name` (argument) | Limit the answer to one node; an unknown node is an error |
| `--model M` | Also check whether the model would be accepted, and print the result (`allowed`, `refused` or `does not apply`), the message, and the nodes that serve it |
| `--backend B` | Narrow that check to one backend (default: every enabled node) |
| `--refresh` | Read the nodes now instead of using the kept copy |
| `--json` | Print the daemon's answer untouched |

```sh
datawatch compute node served-models
datawatch compute node served-models gpu-1 --model ollama/qwen3:27b --refresh
```

The cache age and the refusal behaviour are set with `datawatch config set autonomous.model_routing.<key> <value>`; see [howto/model-routing.md](howto/model-routing.md).

### `datawatch automation <subcommand>`

Automations: chains of Automata run one after another or in branches. Every
control takes `--actor`, `--reason` and `--expected-version`; a stale expected
version is refused with HTTP 409.

| Subcommand | Description |
|---|---|
| `import-graph <graph-id>` | Turn an orchestrator graph into a draft Automation (`--dry-run` previews it, nothing stored). The comm verb is `automation import-graph <graph-id> [dry-run]` |
| `list`, `get <id>` | List Automations; show one (members, edges, active cursors, budget) |
| `create`, `activate <id>` | Create a draft from JSON (`--goal "<text>"` says what the Automation is for; the planner and the workers of its members are given it); start a draft |
| `update <id>` | Update an Automation (name, description, goal (`--goal "<text>"`, `--goal ""` clears it), entry member, members, and the auto-tags override — `--auto-tags on\|off` plus `--auto-tags-automation-template` / `--auto-tags-stage-template` / `--auto-tags-kind-template`). An update changes only the flags that are set; `--description ""` and `--goal ""` clear those values |
| `pause`, `resume`, `cancel <id>` | Operator control (`cancel` requires `--cancel-in-flight true\|false`) |
| `skip`, `insert`, `remove`, `edges`, `approve` | Edit a running chain |
| `rename-stage <id> <from-stage> <to-stage>` | Rename every member occupying `from-stage` to `to-stage` in place (draft, active, paused or blocked). When auto tagging is on, the stage's auto-tag record follows the rename and operator tags are never touched; a missing or empty stage name is refused before any request. Comm: `automation rename-stage <id> <from-stage> <to-stage>`; REST `POST /api/automations/{id}/stages/rename` |
| `set-budget <id>` | Set, replace or clear the spending limit of the Automation, or of one member with `--member` |

`set-budget` flags: `--ceiling-type dollar|allocation_pct`, `--ceiling-value <n>`
and `--window automation|day|week|month` (required together); optional
`--pacing none|even`, `--on-breach pause|block`, `--backend <llm>`,
`--allocation-estimate`, `--peer-window a,b`, `--reset-time HH:MM`,
`--reset-weekday <day>`, `--reset-day 1..28`, `--reset-zone <zone>`;
`--member <id>` with `--estimated-cost-usd <n>` declares a member's expected
cost (0 removes it); `--clear` removes the limit and cannot be combined with
the policy flags. The flags are checked against each other before any request
is sent. On a breach the Automation pauses and resumes by itself at the window
reset when the reset time is known, and is blocked until you resume it when it
is unknown; an alert is raised either way. `--allocation-estimate` adds an
estimated figure that never pauses or blocks, and `--peer-window` counts only
the peers you name, with no automatic confirmation that they share the account.

```bash
datawatch automation set-budget ab12cd34 --ceiling-type dollar --ceiling-value 40 \
  --window week --pacing even --reset-weekday monday --reset-time 09:00
datawatch automation set-budget ab12cd34 --clear
```

### `datawatch observer <subcommand>`

Federated observer ops (BL180/BL171/BL172).

| Subcommand | Description |
|---|---|
| `stats` | Local observer stats (CPU, memory, top processes, ollama runtime tap) |
| `envelope <id>` | Single envelope by ID |
| `envelopes` | All envelopes (local) |
| `envelopes-all-peers` | Cross-host federation envelope view (v5.12.0, BL180) |
| `agent list/stats` | Agent worker observer roll-ups |
| `peer list/get/register/delete/stats` | Peer registry (BL172) |
| `config get/set` | Observer config (peer_threshold_ms, conn_correlator, peers.*, ebpf_enabled) |

### `datawatch orchestrator <subcommand>`

PRD-DAG orchestrator (BL117).

| Subcommand | Description |
|---|---|
| `graph create/get/list/run/cancel/plan` | DAG CRUD + execution |
| `verdicts <graph-id>` | Aggregate guardrail verdicts |
| `config get/set` | Orchestrator config |

**Deprecated:** `orchestrator create`, `orchestrator plan` and `orchestrator run` (CLI and comm channel) still work but print a deprecation notice; use `datawatch automation import-graph <graph-id>` instead.

### `datawatch agent <subcommand>`

Agent worker lifecycle (F10).

| Subcommand | Description |
|---|---|
| `spawn` | Spawn a worker (`--project-profile`, `--cluster-profile`, optional `--task`) |
| `list` | List every tracked agent + state |
| `show <id>` | Fetch one agent by ID |
| `logs <id>` | Tail container logs |
| `kill <id>` | Terminate an agent |

### `datawatch profile <subcommand>`

Project + cluster profile CRUD (F10 sprint 2).

| Subcommand | Description |
|---|---|
| `project list/create/update/delete/smoke` | Project profiles |
| `cluster list/create/update/delete/smoke` | Cluster profiles |

### `datawatch projects <subcommand>`

| Subcommand | Description |
|---|---|
| `list` | List the registered project aliases |
| `get <name>` | Show one alias and its record |
| `upsert <name> --dir <abs> [--backend …] [--description …]` | Register or update an alias. Sends no policy, so it clears the stored policy tier (set it back with `policy set`); `--description` and `--backend` set the stored values, and a flag you do not pass keeps the stored value — an explicit empty value clears it, the same as `set`. See [howto/projects-tab](howto/projects-tab.md) |
| `delete <name>` | Remove an alias; the directory is not touched |
| `policy show\|set\|unset` | The per-project policy tier; `policy show <name> --effective [--automaton <id>]` resolves each setting with its tier. See [howto/project-automation-policy](howto/project-automation-policy.md) |
| `show <name> [--window N]` | The record (description included) plus the roll-up: plans, Automata, tasks, points and throughput |
| `set <name> [--owner …] [--repository …] [--default-branch …] [--target …] [--weekly-share N] [--branch-retention-days N] [--major-trigger …]` | Change only the flags given; the other fields — description included — keep their stored value |
| `arcs <name> [--set id:priority:state,…]` | Print the plans in order, or replace them (`--set ""` clears). Deprecated old name and plan list (arcs): the registry plan records replace it, see `datawatch plans migrate [--apply]` and [howto/plan-records](howto/plan-records.md#building-plans-from-arcs-and-rows) |
| `history <name> [--limit N] [--cursor …]` | One page of finished Automata, daily progress and Gantt rows |
| `timeline <name> [--level arcs\|automata\|tasks] [--parent <arc>\|none] [--release-plan <id>] [--automaton <id>] [--focus <arc>\|none] [--limit N] [--cursor …]` | One level of the project timeline: start, end and status (completed, running, waiting, blocked, failed or cancelled) per plan, Automaton and task, with task dependencies and Automaton chain edges (the CLI prints the daemon reply unchanged; a release plan's items carry `theme`, and chat groups them under their theme; `--release-plan <id>` with `--level automata --parent <automation id>` reads the Automata of an Automation item inside that release plan, where one that never started has no bar); chat: `project timeline <name> [level=…] [parent=…] [release_plan=…] [automaton=…] [focus=…] [limit=…] [cursor=…]`. See [howto/projects-tab.md](howto/projects-tab.md#the-project-timeline) |

The target's definition of done and the lane defaults are set through REST or MCP
(`project_upsert`), not by a flag.

### `datawatch plans migrate [--apply]`

Builds plans from the project plans and the registry rows. Without `--apply` it
previews (would create, would link, left alone, conflicts) and writes nothing.
It deletes no plan, row or setting, and a second `--apply` changes nothing. Same
call on REST `POST /api/plans/migrate`, MCP `plan_migrate`, chat
`autonomous plan-migrate [apply]`. See
[howto/plan-records](howto/plan-records.md#building-plans-from-arcs-and-rows).

### `datawatch plans <subcommand>`

Order and link plans (the registry records of what you are working on).

| Subcommand | Description |
|---|---|
| `list <project> [--limit N] [--json]` | The project's plans in priority order, then the backlog |
| `create <project> <title> [--goal TEXT]` | Create a plan; it goes last in the plan order. A taken title is refused |
| `rename <plan> <new title>` | Give a plan a new title: one line, at most 100 characters, not used by another record in the project (a clash is refused and names the plan that has it). The old title keeps working as an older title |
| `edit <plan> --goal TEXT` | Set the plan's goal (at most 2000 characters); `--goal ""` clears it |
| `reorder <plan> [<plan>...]` | The plans you list take positions 1 to n; the rest follow in their old order. An unknown or repeated plan fails the call and changes nothing |
| `reorder-automata <plan> <automaton> [<automaton>...]` | Set the run order of a plan's Automata; name every Automaton of the plan once |
| `attach <plan> (--automaton ID \| --automation ID \| --finding REF)` | Link one item to a plan. A link held by another plan is refused and the holder is named |
| `detach <plan> (--automaton ID \| --automation ID \| --finding REF)` | Unlink an item from the plan that holds it |
| `migrate [--apply]` | Build plans from the older project plan list (arcs) and registry rows; see below |
| `rollup [--project P] [--dry-run] [--json]` | Derive each plan's status from its linked Automata and Automations and write it. `--dry-run` shows what would change and writes nothing. A status set by hand stays while the plan has no linked work; linked work replaces it (the old value is kept as `hand_state`). A plan on hold is listed and not changed; `list` marks a hand status `(by hand)` |

Same calls on REST (`POST /api/plans`, `PATCH /api/plans/{ref}`, `PUT /api/plans/order`, `PUT /api/plans/{ref}/automata/order`, `POST /api/plans/{ref}/attach|detach`), MCP (`plan_create`, `plan_rename`, `plan_edit`, `plan_reorder`, `plan_reorder_automata`, `plan_attach`, `plan_detach`) and chat (`autonomous plan list <project>`, `plan new <project> <title...>`, `plan rename <plan> <new title...>`, `plan edit <plan> goal <text...>`, `plan move <project> <plan> <position>`, `plan move <plan> automaton <id> <position>`, `plan attach|detach <plan> automaton|automation|finding <id>`, `plan rollup [dry-run] [project=P]`; `arcs` still works in place of `plan`). `rollup` is `GET /api/plans/rollup?dry_run=true` (preview) and `POST /api/plans/rollup` (apply) on REST and `plan_rollup` in MCP. See [howto/plan-records](howto/plan-records.md#ordering-and-linking-plans).

### `datawatch plan` release plan commands

`datawatch plan` is the same command as `datawatch plans`. A release plan stands
for one release and holds that release's Automata, grouped in themes.

| Subcommand | Description |
|---|---|
| `theme list <plan> [--json]` | A release plan's themes in order, the items in each, then the unplaced items |
| `theme add <plan> <name>` / `rename <plan> <theme> <new-name>` / `remove <plan> <theme>` | Add an empty theme, rename one, or remove one (its items stay in the plan, unplaced) |
| `theme place <plan> <theme> (--automaton ID \| --automation ID)` / `unplace <plan> (--automaton ID \| --automation ID)` | Put an item the plan holds into a theme, or take it out of its theme |
| `theme reorder <plan> <theme>...` / `reorder-items <plan> <theme> --kind automaton\|automation <id>...` | Set the theme order, or the order of one kind of item inside a theme; list every one once |
| `archive <plan> [--reason TEXT] [--protect PLAN]` | Archive a plan; a mark only, nothing is deleted. A protected plan that holds Automata is refused |
| `restore <plan>` | Clear the archive mark |
| `unattributed [--project P] [--current-release R] [--next-release R] [--limit N] [--offset N] [--json]` | The Automata no release plan holds, with the release and theme the rules suggest; one held by an ordinary plan names it |
| `attach <plan> --automaton ID... \| --automation ID... [--theme THEME]` | Attach several (repeat the flag or separate ids with commas), each with its own result line; an item attached to another plan is refused with the holder named and the command exits non-zero. One id and no theme is the older single attach |
| `migrate --release --project P [--current-release R] [--next-release R] [--marks JSON]` | File a project's Automata under release plans and themes. Previews and prints a preview id; writes nothing |
| `migrate --release --project P --apply --preview-id ID` | Write exactly that preview. With `--apply` and no `--preview-id` it prints the preview and refuses to write; a stale id is refused by the daemon |
| `row-plans list [--project P] [--json]` | The plans the plans migration made from registry rows |
| `row-plans convert [--project P] [--current-release R] [--apply --preview-id ID]` | Convert them into release plan items; previews, and writes only with `--apply` and the preview id. Each converted plan is archived, not deleted |

Same calls on REST (`GET` and `POST /api/plans/{ref}/themes`, `POST /api/plans/{ref}/archive|restore`, `GET /api/plans/unattributed`, `POST /api/plans/{ref}/attach` with `ids`, `POST /api/plans/migrate` with `mode` `release`, `GET` and `POST /api/plans/migrate/row-plans`), MCP (`plan_theme_list`, `plan_theme_set`, `plan_archive`, `plan_restore`, `plan_unattributed_list`, `plan_attach_bulk`, `plan_migrate`, `plan_row_plan_list`, `plan_row_plan_convert`) and chat (`autonomous plan themes <plan>`, `plan theme add|rename|remove|place|unplace|reorder|reorder-items <plan> ...`, `plan archive <plan> [protect=<plan>] [reason...]`, `plan restore <plan>`, `plan unattributed [project=P] [current=R] [next=R]`, `plan migrate release project=P [current=R] [next=R]`, `plan migrate release approve <preview-id> project=P`, `plan attach <plan> automaton|automation <id> <id>... [theme=T]`). The chat approve step carries the preview id and is refused without it. See [howto/plan-records](howto/plan-records.md#release-plans-and-themes).

A theme is named by its id, or in chat by its name when it is one word. The two
migrations (`migrate --release` and `row-plans convert`) preview by default, print
a preview id and write only when run again with `--apply --preview-id`; a missing
id is refused before anything is written and a stale id is refused by the
daemon, so preview again. `--marks` takes a JSON object of Automaton id to
`{"release","theme"}` and must be given to the approving run as it was to the
preview. `datawatch plan attach` with several ids exits non-zero when any id was
not attached. Archive and restore never delete anything.

#### Chat verbs for release plans (`autonomous plan ...`)

| Verb | What it does |
|---|---|
| `plan themes <plan>` | A release plan's themes in order, the items in each, then the unplaced items (a read) |
| `plan theme add <plan> <name...>` | Add an empty theme |
| `plan theme rename <plan> <theme> <new name...>` | Rename a theme |
| `plan theme remove <plan> <theme>` | Remove a theme; its items stay in the plan, unplaced |
| `plan theme place <plan> <theme> automaton\|automation <id>` | Put an item the plan holds into a theme |
| `plan theme unplace <plan> automaton\|automation <id>` | Take an item out of its theme |
| `plan theme reorder <plan> <theme> [<theme>...]` | Set the theme order (every theme once) |
| `plan theme reorder-items <plan> <theme> automaton\|automation <id> [<id>...]` | Set the order of one kind of item in a theme (every item once) |
| `plan archive <plan> [protect=<plan>] [reason...]` | Archive a plan (a mark only); a protected plan that holds Automata is refused |
| `plan restore <plan>` | Clear the archive mark |
| `plan unattributed [project=P] [current=R] [next=R]` | The Automata no release plan holds, with the release and theme the rules suggest (a read) |
| `plan attach <plan> automaton\|automation <id> [<id>...] [theme=T]` | Attach one or several; each id gets its own line and a refused id names the holder |
| `plan migrate release project=P [current=R] [next=R]` | Preview the release migration; prints the preview id and writes nothing |
| `plan migrate release approve <preview-id> project=P [current=R] [next=R]` | Write exactly that preview; refused without the id |

There is no chat verb for the row-plan conversion or for `--marks`; use the CLI,
MCP, REST or the web app for those. Every verb calls the same route as the other
surfaces, so the channel's sender checks come first and then the route's own
capability check. `arcs` is accepted in place of `plan`.

### `datawatch plan-record <subcommand>`

Plan records: registry rows and findings. Alias `plan-records`. Reads need `autonomous:read`, writes `autonomous:write`; a 404 for any of these routes means plan records are turned off (`autonomous.plan_records.enabled`). See [howto/plan-records](howto/plan-records.md).

| Subcommand | Description |
|---|---|
| `list [registry-row\|finding]` | One kind — both when left out — most recently updated first; `--project`, `--state`, `--limit` (the daemon returns 50 by default and 500 at most), `--offset`, `--json` |
| `get <ref>` | One record. `ref` is an id, a uid, `row-<n>` (the old row number), an exact or older title, or a unique title prefix; a title that matches more than one record prints the candidates and exits non-zero. `--kind`, `--project`, `--json` |
| `create` | `--kind registry-row\|finding`, `--project` and `--title` are required. Content: `--body` or `--body-file` (`-` for standard input), `--state`, `--legacy-number`, `--legacy-source`, `--shipped-by`, `--raised-by`, `--shipped-version`, `--needs-review`, `--review-reason`, `--link kind=ref` (repeatable) and `--alias` (repeatable). `--json` |
| `update <ref>` | A flag you leave out leaves that field alone. The same content flags as `create`, except `--legacy-number`/`--alias` in favour of `--add-alias` (repeatable). `project`, `kind` and the old row number cannot change; a rename keeps the old title as an alias |
| `search <text>` | Search both kinds by words; a title hit ranks above an older-title hit, which ranks above a body hit. Narrow with `--kind`, `--project`, `--state`, `--limit`, `--offset`, `--json` |
| `import` | Import a project's registry rows and findings files; previews by default, add `--dry-run=false` to write. `--project` (default `datawatch`), `--source registry\|findings\|all`, `--policy suffix\|rename\|skip`; conflicts land on the record as a review flag. `--json` |

The `--state` filter of `list` and `search` takes **one state or a comma-separated list** of them. The valid states depend on the kind: registry rows `open, planned, in_progress, blocked, shipped, done, deferred, cancelled`; findings `open, triaged, fixed, wontfix, duplicate`. A state a kind does not admit is refused with the valid names — with no `--kind`, a state that fits only one kind simply lists that one. Add `--json` to any subcommand for the raw daemon reply.

```
datawatch plan-record list --state open,in_progress
datawatch plan-record search widget --state open
datawatch plan-record import --dry-run=false
```

### `datawatch cooldown <subcommand>`

| Subcommand | Description |
|---|---|
| `status` | Current cooldown state (per-backend) |
| `set` | Force a cooldown |
| `clear` | Clear all cooldowns |

### `datawatch device-alias <subcommand>`

Mobile push-token registry (Issue #1).

| Subcommand | Description |
|---|---|
| `list` | List registered device aliases |
| `upsert` | Register / update an alias |

### `datawatch routing-rules <subcommand>`

| Subcommand | Description |
|---|---|
| `list` | List configured routing rules |
| `test <text>` | Dry-run a rule match |

### `datawatch template <subcommand>`

PRD template library (BL191 Q2).

| Subcommand | Description |
|---|---|
| `list` | List template PRDs |
| `upsert` | Create / update a template |

### `datawatch plugins <subcommand>` + `datawatch plugin <subcommand>`

Plugin framework (BL33, S7 v3.11.0).

| Subcommand | Description |
|---|---|
| `plugins list` | List discovered + enabled plugins |
| `plugins reload` | Reload `~/.datawatch/plugins/` |
| `plugin get <name>` | Plugin metadata + status |
| `plugin enable/disable <name>` | Enable / disable a plugin |
| `plugin test <name>` | Dry-run a plugin's hook against a fixture |

### `datawatch cost <subcommand>`

Per-session token accounting (BL6).

| Subcommand | Description |
|---|---|
| `summary` | Per-project / per-PRD cost roll-ups |
| `usage` | Raw token usage rows |
| `rates` | Operator-overridable price tables |

### `datawatch audit query [filters]`

Query the operator audit log (BL9, append-only JSONL or CEF).

### `datawatch audit self-config [--limit N]`

Query the self-config audit trail — one record per attempt to change the
daemon's own non-secret settings through an agent surface (config-write
MCP tools, session/peer REST config PUTs, comm `configure`), allowed and
(by default) denied, newest-first. Read-only; `--limit` caps entries
(default 100, max 1000). Same source as the PWA Settings → Self-config
card and `GET /api/audit/self-config`.

### `datawatch diagnose`

Run the daemon diagnostic battery (BL37): tmux availability, config
parse, port reachability, embedded-doc integrity, plugin discovery,
LLM-backend health, observer kprobe load.

### `datawatch alerts [n]`

List the last `n` alerts (default 20). Same source as the PWA Alerts
tab.

### `datawatch question <subcommand>`

The operator-question channel from the CLI (v9.33+): read and answer a
question an Automaton has raised. All of these speak the daemon's
`/api/questions` routes, so an answer here is the same record as one
over MCP, comm, or the PWA; while the `autonomous.questions.enabled`
switch is off the daemon 503s and names the switch.

| Subcommand | Description |
|---|---|
| `list [--state <state>] [--context <ctx>] [--asker <who>] [--text <search>] [--limit n] [--json]` | List the questions in a state (default `open`); print the answer log with `show` |
| `show <id>` | One question, its current answer (option id, verbatim quote, actor, surface) and the full answer log |
| `answer <id> (--option <option id> and/or --text <verbatim words>) [--supersedes <answer id>]` | Record an answer (option id and/or the operator's own words, verbatim, never trimmed); `--supersedes` names the standing answer a changed mind replaces |
| `withdraw <id> --reason <text>` | Withdraw an open question; the reason is recorded verbatim |
| `raise --text <text> --option id=label [..] [--default <option id or hold>]` | Raise a question to the Automaton's operator: name what it is about with the context flags (`--prd-id`, `--task-id`, `--proposal-path`, `--registry-row-key`), add a recommendation with `--recommend`/`--rationale`, and opt this question into the session line with `--return-path --session <id>` |

**Uncommitted-work questions and the completion marker.** A question raised by
the uncommitted-work check offers `commit`, `discard` and `retry` (answer with
`--option <id>`). The worker's `DATAWATCH_COMPLETE` marker file (and
`CHECKPOINT.md` and the advisory tree lock) is the daemon's own file, not work:
it is skipped by the check, so a worktree holding only a marker raises no
question, and one holding a marker plus a real file lists only the real file. The
question text then ends with a "Skipped the Automaton marker file ..." sentence.
An older open question whose only listed file is a marker is answered `ignore` by
the daemon itself (actor `autonomous`), so you will not see it waiting in
`question list`; a question that lists a real file is left for you. See
[howto/automaton-uncommitted-work.md](howto/automaton-uncommitted-work.md#the-completion-marker-file).

See [howto/operator-questions-answering.md](howto/operator-questions-answering.md)
for the full walkthrough and
[howto/operator-questions-notifications.md](howto/operator-questions-notifications.md)
for the notify/alert/return-path switches.

### `datawatch health [--url=<url>] [--endpoint=<path>] [--timeout=<sec>]`

One-shot health probe — used by container `HEALTHCHECK`. Defaults:
`http://127.0.0.1:8080/healthz`, 5 s timeout. Exits 0 / non-zero.

### `datawatch link`

Link a Signal account interactively. Delegates to `signal-cli link`
under the hood; prints a QR code in the terminal that the operator
scans on the primary device.

### `datawatch logs`

Tail `~/.datawatch/daemon.log` with deduplication and grouping.

### `datawatch rollback <session-id>`

Checkout the per-session pre-run git tag (BL12). Useful after a
failed autonomous run to undo all session edits in one step.

### `datawatch stale`

List sessions whose tmux pane has gone away but whose state hasn't
been reaped yet. Used by `datawatch session reconcile`.

### `datawatch export <kind>`

| Kind | Description |
|---|---|
| `memory` | Dump episodic memory + KG to JSONL (round-trips with `datawatch memory import`) |
| `sessions` | Dump session records |

### `datawatch config <subcommand>`

| Subcommand | Description |
|---|---|
| `init` | Generate a fresh `~/.datawatch/config.yaml` from defaults |
| `generate` | Print a fully-populated annotated config to stdout |
| `show` | Print the current parsed config |
| `get <key>` | Get a single config key (dot-path) |
| `set <key> <value>` | Set a single config key (dot-path); auto-reloads when the key is hot-reloadable |
| `edit` | Open `$EDITOR` on the config file |

`set` with a key that is not a setting fails with `HTTP 400` and the daemon's
reply, which names the key in `unknown_keys`.

### `datawatch test [--pr]`

Operator-canonical test runner — runs `go test ./...` with the same
flags CI uses, optionally formats output as a PR-comment markdown
table. Used by the `datawatch session start --before/--after-cmd`
gate examples.

### `datawatch session schedule add/list/cancel`

Schedule a saved-command send for a session at a future time (BL28).
See `datawatch cmd add` for saved-command authoring.

### `datawatch completion <shell>`

Generate shell completion scripts. Supported shells: `bash`, `zsh`, `fish`, `powershell`.

**Setup examples:**
```bash
# bash
source <(datawatch completion bash)

# zsh
source <(datawatch completion zsh)

# fish
datawatch completion fish | source

# powershell
datawatch completion powershell | Out-String | Invoke-Expression
```

To persist, add the `source` line to your shell profile (`~/.bashrc`, `~/.zshrc`, etc.).

---

## MCP Tools

The MCP server exposes the full feature set as tools for AI clients (Cursor, Claude Desktop, VS Code, etc.).

| Tool | Description |
|---|---|
| `list_sessions` | List all sessions on this host; optional `group_by` (`tag`/`state`/`node`/`project`/`automaton`) + `tag_prefix` return the grouped response (groups with count, state mix, members; automaton blocks with stories and done/total progress) |
| `start_session` | Start a new AI session (`task`, optional `project_dir`) |
| `session_output` | Last N lines of output (`session_id`, optional `lines`) |
| `session_timeline` | Structured event timeline (`session_id`) |
| `send_input` | Send text input to a waiting session |
| `kill_session` | Terminate a session |
| `rename_session` | Set a human-readable name (`session_id`, `name`) |
| `stop_all_sessions` | Kill all running/waiting sessions |
| `get_alerts` | List alerts, optionally filtered (`limit`, `session_id`) |
| `mark_alert_read` | Mark alert(s) as read (`id` or omit for all) |
| `restart_daemon` | Restart the daemon in-place |
| `get_version` | Current version + latest available check |
| `list_saved_commands` | List the saved command library |
| `send_saved_command` | Send a named saved command to a session |
| `schedule_add` | Schedule a command to an existing session (`session_id`/`session_name`, `command`, optional `run_at`, `cron_expr`, `schedule_name`) |
| `schedule_list` | List all pending scheduled commands (includes run history for spawn entries) |
| `schedule_cancel` | Cancel a scheduled command by ID or name |
| `schedule_spawn` | Schedule a fresh ephemeral session spawn (`task` or `shell`, `dir`, `backend`, `cron`, `schedule_name`) |
| `memory_remember` | Store a memory with vector embedding (`text`, optional `project_dir`) |
| `memory_recall` | Semantic search across memories (`query`) |
| `memory_list` | List recent memories (optional `project_dir`, `n`) |
| `memory_forget` | Delete a memory by ID (`id`) |
| `memory_stats` | Memory system statistics (counts, DB size, encryption status) |
| `memory_reindex` | Re-embed all memories after model change |
| `copy_response` | Get last LLM response (optional `session_id`) |
| `get_prompt` | Get last user prompt (optional `session_id`) |
| `kg_query` | Query entity relationships (`entity`, optional `as_of`) |
| `kg_add` | Add relationship triple (`subject`, `predicate`, `object`, optional `valid_from`) |
| `kg_invalidate` | End relationship validity (`subject`, `predicate`, `object`) |
| `kg_timeline` | Chronological entity history (`entity`) |
| `kg_stats` | Knowledge graph statistics |
| `ollama_stats` | Remote Ollama server stats (models, VRAM, running) |

MCP can be used via stdio (local IDE) or HTTP/SSE (remote). Configure with `datawatch setup mcp`.

---

## `datawatch session timeline <id>`

Show the structured event timeline for a session (state changes, inputs with source attribution, rate limits, etc.).

```bash
datawatch session timeline a3f2
```

Falls back to reading `timeline.md` directly if the daemon is not running.

---

## Multi-Machine Behavior

When multiple machines share a Signal group, each machine processes commands independently:

- `list` causes every machine to reply with its own sessions
- `status a3f2` is handled by the machine that has a session with ID `a3f2` — other machines ignore it
- `new: <task>` causes every machine to start a session (to target a specific machine, consider prefixing tasks with the hostname or using machine-specific groups)

See [multi-session.md](multi-session.md) for multi-machine coordination patterns.
