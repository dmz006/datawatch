---
docs:
  index: true
  topics: [hooks, claude, status, statusline]
exec_params:
  - {name: session_id, required: true, description: "Full session ID (hostname-id) to set up hooks for"}
exec_steps:
  - tool: session_get
    description: Confirm the session exists and is running
    args: {id: "{{params.session_id}}"}
    read_only: true
  - tool: session_hook_status
    description: Check whether hook scripts are already installed
    args: {id: "{{params.session_id}}"}
    read_only: true
---

# How-to: Claude Code hooks + Status board

The session detail's **Status** sub-tab renders a live "where is this
session right now" board fed by Claude Code's hook events. datawatch
auto-installs the hook scripts at session spawn (claude-code backend
only) and tears them down when the session ends. This howto covers
the auto-install behaviour, opt-out, manual setup, and how to extend
the Status board with richer payloads.

## What it is

Three Claude Code hooks (`Stop`, `PostToolUse`, `UserPromptSubmit`)
call a per-session endpoint on the daemon. The daemon stores the last
50 events per session and derives a board from the most-recent
`current_focus`, `sprint`, `tests`, and `git` payload fields. The
PWA's Status sub-tab polls this board and renders a card per field.

Additionally:
- When a `Stop` hook fires, the daemon's session state engine prefers
  it over screen-buffer pattern matching — faster, more accurate
  completion detection.
- `[sess] needs input` alerts are enriched with `last_prompt`,
  `last_assistant_text`, `last_tool`, and `idle_since` from the
  hook stream.
- Opencode sessions emit equivalent hook events through the same
  pipeline where opencode exposes compatible hooks.

## Base requirements

- `datawatch start` — daemon up.
- A `claude-code` session (auto-install is claude-code specific;
  other backends can use manual setup). The `claude-code` LLM backend
  must be registered before spawning the session — see
  [`llm-registry.md`](llm-registry.md). For an end-to-end session setup
  walkthrough, see [`chat-and-llm-quickstart.md`](chat-and-llm-quickstart.md).
- `session.auto_install_hooks` not set to `false` in
  `~/.datawatch/datawatch.yaml` (default: enabled).

## Setup

No manual setup required for claude-code sessions — auto-install
handles it. To **opt out** for a project:

```yaml
# ~/.datawatch/datawatch.yaml
session:
  auto_install_hooks: false
```

Or pass `--no-hooks` on `datawatch sessions start`.

## What auto-install will not touch

datawatch keeps the files it creates out of your commits. It writes a
`.claude/sprint/.gitignore` that names only its own files, so they stay ignored also in a
folder that becomes a git repository later. When it creates `.claude/settings.json` and
there is no `.claude/.gitignore`, it writes one that names that settings file. In a git
repository it also lists its files in the repository's own `info/exclude` file. Your own
files in `.claude` are never ignored. See
[what can still be committed](#what-can-still-be-committed).

It installs **nothing**,
and says why in the daemon log (`[hookinstall] ... not installed`), when:

- the project folder is a home folder, or its `.claude` folder holds user-level
  settings (`~/.claude`, or the daemon's `CLAUDE_CONFIG_DIR`);
- the `.claude` folder, its `sprint` folder, `settings.json` or a file in `sprint`
  that datawatch writes is a link;
- `.claude/sprint` holds a `post-event.sh`, `platform-context.txt`, `.dw-env` or
  `.gitignore` that datawatch did not write (yours is not overwritten or excluded);
- an existing `settings.json` cannot be read and parsed in full: no permission, not
  plain JSON (a `//` comment or a trailing comma counts), bytes that are not UTF-8,
  text after the object, a key written twice, or `hooks` or one of its events in an
  unexpected shape;
- an existing `settings.json` that would have to change may not be written (the file
  is left alone and no hook file is installed; the `info/exclude` lines and an empty
  `.claude/sprint` folder may already have been made);
- the project tracks `.claude/settings.json` or one of the hook files in git;
- the project has its own `.claude/settings.json` that git does not ignore; or
- the folder has a `.git` that git cannot be asked about.

### What can still be committed

- **Hook entries in a `settings.json` that was already there**, in a folder that is not a
  repository and later becomes one. Git cannot ignore part of a file, and ignoring the
  whole file would keep your own settings out of your commits. This includes a file an
  earlier datawatch created. The entries hold the local path of the hook script, no token.
- A `settings.json` datawatch creates in a folder that has its own `.claude/.gitignore`,
  in the same later-repository case: your ignore file is not edited.
- Anything you add with `git add -f`.

**When datawatch does rewrite your file.** A `settings.json` that git ignores, or one in
a folder that is not in a git repository, gets the hook entries merged into it. Every
setting and number is kept, and the file's mode; the file is written whole, with its
keys sorted and its indentation standardised. Installed hooks stay after the session
ends.

Each session's hook events carry that session's own id (from `DATAWATCH_SESSION_ID`),
also when several sessions share a folder.

**On a daemon with an API token**, each Claude session carries a credential that is
good only for its own hook reports. datawatch puts it in the session's environment as
`DATAWATCH_HOOK_TOKEN`, never in the project folder, and the hook script sends it. The
session's own credential comes first: the script falls back to a `TOKEN` you export
yourself for the hook process only when the session has no credential of its own. The daemon refuses the session's own credential with `403` for
every other request, including another session's hook events, and revokes it when the session ends. Reports sent with it are not added to the
session's trace. A profile cannot set that name. A session started before the update has
no credential until it is restarted: until then, unless you export a `TOKEN` for the
hook process, the daemon answers `401` and the hook
script ignores the answer.

## Two happy paths

### 4a. Happy path — auto-install (default)

```sh
# 1. Start a claude-code session as normal.
SID=$(datawatch sessions start --llm claude-code \
  --task "refactor auth module" \
  --project-dir ~/work/myproject 2>&1 \
  | grep -oP 'session \K[a-z0-9-]+')

# 2. Daemon auto-installs hooks into <project_dir>/.claude/:
#      settings.json  — appends Stop/PostToolUse/UserPromptSubmit entries
#      sprint/post-event.sh  — the hook script (chmod +x)
#      sprint/.dw-env        — DAEMON_URL + SESSION_ID (chmod 600, no token)
#    Existing settings.json hooks are preserved; daemon entry appended
#    idempotently (detected by path, safe to re-install).

# 3. Watch the Status board update as the session works.
datawatch sessions status $SID
#  → current_focus: "refactoring CookieAuthMiddleware"
#    tests:  { pass: 12, fail: 0 }
#    git:    { branch: "feat/auth", dirty: true }
```

### 4b. Happy path — PWA

1. Start a session (Sessions → + FAB → LLM: claude-code → Start).
2. Open the session detail → **Status** tab.
3. As Claude Code runs, cards populate:
   - **Current focus** — task description from the most-recent hook
   - **Sprint** — sprint tree if your project maintains `state.json`
   - **Tests** — pass/fail/skip counts
   - **Git** — branch + dirty flag
4. Tab badge pulses amber if no hook activity for >2 s.

## Other channels

### 5a. Mobile (Compose Multiplatform)

Same Status sub-tab with the same card layout. Badge state matches
the PWA.

### 5b. REST

```sh
# POST a hook event (normally done by the hook scripts, not operators).
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"event":"Stop","payload":{"current_task":"tests green","tests":{"pass":14,"fail":0}}}' \
  $BASE/api/sessions/$SID/hook-event

# GET the derived status board.
curl -sk -H "Authorization: Bearer $TOKEN" \
  $BASE/api/sessions/$SID/status
#  → { "current_focus": "...", "sprint": {...}, "tests": {...}, "git": {...} }

# GET raw event stream (last 50).
curl -sk -H "Authorization: Bearer $TOKEN" \
  $BASE/api/sessions/$SID/hook-events
```

### 5c. MCP

Tools: `session_hook_status` (check install state), `session_post_hook_event`
(inject a test event), `session_status` (read the derived board).

### 5d. Comm channel

| Verb | Example |
|---|---|
| `session status <id>` | Returns the current board as a card. |

### 5e. YAML

```yaml
# ~/.datawatch/datawatch.yaml
session:
  auto_install_hooks: true       # default; set false to disable globally
  hook_script_dir: ""            # override: path to custom post-event.sh
```

## Manual setup

If auto-install is disabled or you need a custom hook script:

```json
// <project_dir>/.claude/settings.json (append to existing hooks)
{
  "hooks": {
    "Stop": [
      { "type": "command", "command": "/absolute/path/.claude/sprint/post-event.sh Stop" }
    ],
    "PostToolUse": [
      { "type": "command", "command": "/absolute/path/.claude/sprint/post-event.sh PostToolUse $TOOL_NAME" }
    ],
    "UserPromptSubmit": [
      { "type": "command", "command": "/absolute/path/.claude/sprint/post-event.sh UserPromptSubmit" }
    ]
  }
}
```

```bash
# <project_dir>/.claude/sprint/post-event.sh
#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/.dw-env"
# The session's own credential first, then a TOKEN you exported.
TOKEN="${DATAWATCH_HOOK_TOKEN:-${TOKEN:-}}"
EVENT="$1"; TOOL="${2:-}"
PAYLOAD='{}'
if [[ -f "$(dirname "$0")/state.json" ]]; then
  PAYLOAD=$(cat "$(dirname "$0")/state.json")
fi
curl -ks -X POST "${DAEMON_URL}/api/sessions/${SESSION_ID}/hook-event" \
  -H "Content-Type: application/json" \
  ${TOKEN:+-H "Authorization: Bearer ${TOKEN}"} \
  -d "{\"event\":\"${EVENT}\",\"tool\":\"${TOOL}\",\"payload\":${PAYLOAD}}" \
  >/dev/null 2>&1 || true
```

```bash
# <project_dir>/.claude/sprint/.dw-env  (chmod 600)
DAEMON_URL=https://localhost:8443
SESSION_ID=<full-session-id>
```

## Rich payload fields

The board renders a card for each field present in the payload:

| Field | Card | Example |
|---|---|---|
| `current_task` | Current focus | `"refactoring router"` |
| `sprint` | Sprint tree | full `.claude/sprint/state.json` |
| `tests` | Tests | `{"pass": 12, "fail": 0, "skip": 1}` |
| `git` | Git | `{"branch": "feat/x", "dirty": true}` |

Fields not present in the payload are omitted from the board.

Nothing in datawatch writes `.claude/sprint/state.json` or computes
`tests` / `git` for you. If your project wants those cards for an
ordinary session, your own hook script or project tooling has to supply
them.

## Automaton task sessions — Status detail without hooks

A session that runs an Automaton task gets its Status-tab detail from
datawatch's own task data, so it does not depend on a hook script at all.
`GET /api/sessions/<id>/status` returns an `automaton` object for these
sessions, and the PWA renders it as:

| Card | Filled from the task data |
|---|---|
| Current focus | task title, with the Automaton and story it belongs to and a collapsible task spec |
| Automaton | Automaton title and status, story, task status, what the task is waiting on, retries, last error |
| Tests | the verification result (passed / failed, severity, summary, issues) and the verifier backend and model |
| Git | base commit, files planned, files touched, files changed outside the task |
| Activity | the Automaton's most recent decisions, newest first |
| Cost | tokens in / out and estimated cost for the session |

**Hook payloads still win.** When a hook script does send
`current_task`, `sprint`, `tests` or `git`, the board shows those values
instead of the task data for that card. Cards with no hook value keep
showing the task data. Sessions that are not running an Automaton task
show only what hooks send.

Automaton claude-code task sessions take the same hook auto-install path
as interactive sessions, so the opt-out and pitfalls below apply to them
too.

Check it from the shell:

```bash
curl -sk -H "Authorization: Bearer $TOKEN" \
  https://localhost:8443/api/sessions/<session-id>/status | jq .automaton
```

An empty result means the session is not running an Automaton task.

## Structured telemetry payload

In addition to the status-board fields, hook payloads support a
richer structured schema that feeds the session telemetry endpoint
(`GET /api/sessions/{id}/telemetry`). All fields are optional;
include what you have.

```json
{
  "event": "Stop | PostToolUse | UserPromptSubmit | SubagentStop",
  "tool": "Bash | Read | Edit | ...",
  "payload": {
    "current_task": "implement story 3 task 2",
    "tool": "Bash",
    "file": "internal/server/hook_events.go",
    "sprint": {
      "name": "Sprint 1",
      "id": "s1",
      "automata": "my-feature-automata",
      "automata_id": "uuid",
      "task": "implement feature",
      "task_id": "t1"
    },
    "tasks": [
      {"id": "t1", "title": "Define schema", "status": "pending | in_progress | completed | failed"},
      {"id": "t2", "title": "Wire endpoint",  "status": "in_progress"}
    ],
    "tests": {"pass": 319, "fail": 0, "skip": 0},
    "progress": 75.0,
    "guardrail_verdicts": [
      {"guardrail": "sast-scan", "outcome": "pass | warn | block", "summary": "no issues"}
    ],
    "parent_session_id": "hostname-abcd"
  }
}
```

**Field notes:**

- **`tasks[]`** — array of task objects. The daemon merges by `id`
  across successive payloads; the client only needs to send current
  state. Daemon stamps `started_at`, `completed_at`, and
  `duration_ms` on status transitions (`pending → in_progress`,
  `in_progress → completed | failed`) — the hook script does not
  need to compute timings.
- **`sprint`** — maps to the Automata story hierarchy (Automaton →
  Story → Task). The `automata_id` + `task_id` fields allow
  drill-down from the telemetry board back to the originating
  Automaton.
- **`progress`** — float 0–100; the percent-complete estimate for
  the current sprint/session. Optional; omit if not tracked.
- **`guardrail_verdicts[]`** — one entry per guardrail check that
  ran in this event. The `outcome` field is `pass`, `warn`, or
  `block`. Replaced (not merged) on each event that carries them.
- **`parent_session_id`** — full session ID of the orchestrating
  session, when this session is a sub-agent spawned by another.
  Used to link telemetry across the session tree.
- **`file`** — the file being operated on in a `PostToolUse` event.
  Populated automatically by the hook script when `$TOOL_NAME` is
  a file-targeting tool.

## TodoWrite integration — automatic tasks[] from jq

The auto-installed `post-event.sh` reads Claude Code's `TodoWrite`
stdin (the JSON task list Claude maintains) and emits a `tasks[]`
array when `jq` is on PATH. No changes to your hook script needed;
install jq and the structured task list appears automatically in
the telemetry board.

If jq is not installed, the hook script falls back to omitting
`tasks[]` — the rest of the payload is unaffected.

To verify the integration is working:

```sh
datawatch session telemetry <id>
# → tasks: [{id: "t1", title: "...", status: "in_progress", started_at: "..."}]
```

See [`howto/session-telemetry.md`](session-telemetry.md) for end-to-end usage.

## Common pitfalls

- **Hooks not firing.** Check `chmod +x post-event.sh` and that
  the absolute path in `settings.json` is correct. Claude Code
  requires executable scripts.
- **`.dw-env` not found.** The script sources it relative to itself
  (`$(dirname "$0")/.dw-env`). Don't move `post-event.sh` without
  also moving `.dw-env`.
- **401 from the daemon.** On a daemon that requires a token, the hook
  script sends the session's own `DATAWATCH_HOOK_TOKEN`, and only when
  the session has none, a `TOKEN` you export for the hook process. A
  session started before the update, or `claude` run by hand in the
  folder, has no credential: restart the session from datawatch or export
  `TOKEN`. `.dw-env` never holds a token.
- **Opt-out globally but want it for one session.** Override per-spawn:
  `datawatch sessions start --hooks` (opposite of `--no-hooks`).

## Linked references

- See also: [`sessions-deep-dive.md`](sessions-deep-dive.md) — session detail tabs.
- See also: [`daemon-operations.md`](daemon-operations.md) — token rotation.
- Architecture: `../architecture-overview.md` § Hook pipeline.

## Screenshots

![Session detail — Status sub-tab (hook board: current focus, sprint, tests, git)](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/session-detail-status.png)

<!-- Screenshots still needed: Status tab with amber pulse badge (idle > 2s), CLI output -->

---

## See also

- [datawatch-definitions](../datawatch-definitions.md)
- [howto/sessions-deep-dive](sessions-deep-dive.md)
- [howto/daemon-operations](daemon-operations.md)
