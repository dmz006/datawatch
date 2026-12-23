---
docs:
  index: true
  topics: [sessions, tmux, lifecycle]
exec_params:
  - {name: llm, required: true, description: "LLM registry name (e.g. claude-code, my-ollama). Use 'datawatch llm list' to see options."}
  - {name: task, required: true, description: "Initial task / prompt for the session"}
  - {name: project_dir, required: false, default: ".", description: "Working directory"}
  - {name: compute_node, required: false, description: "Compute node name override (must be in the LLM's node list if set)"}
exec_steps:
  - tool: list_sessions
    description: Inventory current sessions before adding a new one
    args: {}
    read_only: true
  - tool: start_session
    description: Spawn the new session with the chosen LLM
    args:
      llm: "{{params.llm}}"
      task: "{{params.task}}"
      project_dir: "{{params.project_dir}}"
    read_only: false
  - tool: session_timeline
    description: Verify the new session is producing events
    args: {}
    read_only: true
---
# How-to: Sessions — deep dive

Long-lived AI work units. Backed by tmux on disk; xterm.js streamed in
the PWA; rich event channel alongside the raw terminal; remembers
itself across daemon restarts. This walkthrough covers what a session
is made of, how it survives a restart, and where to look when it
misbehaves.

## What it is

A directory under `~/.datawatch/sessions/<full_id>/` containing:

```
output.log     ← full append-only tmux output (ANSI preserved)
session.json   ← session metadata (state, last-channel-event, ...)
tracking/      ← per-input record kept by the Tracker
wakeup.log     ← what was injected into L0/L1 layers at start
```

The four hex characters that end a `<full_id>` belong to one session only. A
new session never takes an ID that an earlier one left a record, a session
folder or a Claude Code transcript under; if none is left, the start fails and
says so.

A `cs-<full_id>` tmux session attaches to `output.log` via `tmux
pipe-pane`. The LLM runs inside that tmux session.

> **Planned, not shipped:** session history today depends on this
> `pipe-pane` capture and on tmux scrollback. A design pass is approved
> to capture output per turn in chunks so history no longer relies on
> scrollback. Nothing has changed yet: `output.log` stays the full
> append-only record, and the troubleshooting steps below still apply.
> See the [design document](../plans/2026-10-14-turn-chunked-session-history.md)
> (status: needs review) and the backlog row in
> [`docs/plans/README.md`](../plans/README.md). Operator review is still
> needed on its open questions, for example whether the index is encrypted
> for `--secure` sessions and where turn history appears in the PWA.

States: `Running` (LLM processing), `WaitingInput` (paused, awaiting
your reply), `RateLimited` (auto-resumes), `Complete` / `Failed` /
`Killed` (terminal — sticky). See `channel-state-engine.md` for the
state-decision logic. A record whose process has vanished without ever
reaching a terminal state is a *gone* record; see
[Gone session records](#gone-session-records).

## Sessions that are really running

**Why a list could be wrong.** A session record is a saved file, and it only
changes when something updates it. If the process behind a session ended
without telling datawatch (the terminal was closed, the machine lost power, a
tool killed the process, or the daemon was down at the time), the record kept
saying `running`. The session list then showed sessions as running that had
nothing running behind them.

**What a live session is.** A session is live when something still drives it:
a terminal session or process exists for it, or the daemon holds a runner for
it. A session in `running`, `waiting_input`, `stalled` or `rate_limited` with
none of those is not really running. Sessions recorded by another host are not
judged here; that host's daemon owns them.

**What the finaliser does.** The finaliser looks at every record that is not in
a final state. If its terminal session and process are gone, the record is
first judged by [what the run left](#gone-session-records), which settles a run
that [needs proof](#runs-that-need-proof). Any other record that left nothing of
that kind is set to `killed`, or to `complete` when its output ends with the
completion marker, and gets the note `process gone, finalised` (`end_note`).
Either way it gets an end time (`ended_at`). The record and its output are kept,
so you can read what happened. Records that are live, belong to another host or are already in
a final state are left alone.

**When it runs.** Once when the daemon starts, then every
`session.finalise_interval_minutes` minutes (default 10). Setting it to `0`
turns the scheduled runs off; the start-up run still happens. A change applies
without a restart.

**Worked example.** A laptop sleeps mid-session and the terminal is closed.
Next morning the session list still says `running`. Within ten minutes of the
daemon's next run, or at once on start-up, the record changes:

```bash
datawatch sessions get a3f2 | jq '.state, .ended_at, .end_note'
# "killed"
# "2026-11-12T07:41:09Z"
# "process gone, finalised"
```

Read the session's output before you restart it. To run the check more often,
every 2 minutes:

```bash
datawatch config set session.finalise_interval_minutes 2
```

The details of how a record is judged and what each run covers follow below.

## How a one-shot Claude Code or pi worker says it is finished

A one-shot Claude Code or pi session has `DATAWATCH_FINISH_FILE` in its
environment. When the worker believes its work is finished it writes one line
to that file:

```bash
echo "wrote the report" > "$DATAWATCH_FINISH_FILE"
```

Automaton workers, and a task datawatch types into a one-shot pi window, are
told to do this. A one-shot Claude Code or `pi-prompt` session you start
yourself has the variable but is not told: put the instruction in its task if
you want it.
datawatch then ends the session the same way it does on a completion line, so
the checks start. **It does not mark the work done**: an Automaton task still
has to pass its checks.

- The session ends at once when a stop is recorded after the file is written:
  Claude Code's Stop hook, or datawatch itself reading the session as waiting
  for input (Claude Code and pi). A stop with no signal ends nothing. On a
  datawatch with a server token, Claude Code's own hook posts are refused, so
  only the second one applies.
- Otherwise it ends 30 seconds after the file is written.
- Until then an Automaton does not stop the worker as stuck or over an attempt
  limit.
- Reading the screen and the log for the completion line still works, and is
  the backup when a worker does not write the file.
- A file written while datawatch is stopped is acted on after it starts again.
  Starting the same session again removes the old file.

Interactive sessions get no such variable.

### No messages after the signal

From the moment the file is written until the session ends, the worker takes no
more messages: anything typed then would be lost with the session. Send the
message to another session.

- Refused: `session send` and the send API, the MCP send tools and
  `reply_to_parent`, chat commands and replies, the web terminal, quick replies,
  `sendkey` and the channel tab, schedules, output filters, discussion pushes,
  subscription pushes to a session, request text and reminders, and the lines
  datawatch types on its own (nudges, answers, wakes, exit hook notices).
  `session send` refuses even when the daemon is not running.
- The sender gets the reason: `not delivered: this one-shot worker has said it
  is finished and its session is ending; send the message to another session`.
  A schedule that fires is marked failed with that reason, and a new schedule for
  the session is refused. The answer to a discussion write lists the
  subscribers that will not get the push in `not_delivered`.
- The session's timeline gets an `input-not-delivered` line and the daemon
  raises a **Message not delivered** alert. Both show the start of the message
  (for a request, only its ID). The same text from the same sender is named
  once.
- This holds across a daemon restart.
- A message that arrived **before** the signal is not held back or waited for. If
  the worker is still working on it when it signals, the session ends as
  described above and that work stops where it is.
- Keys typed after `tmux attach` do not pass through datawatch and are not
  refused.

## An interactive session that reports its work done

A completion line such as `DATAWATCH_COMPLETE: wrote the report` ends a
one-shot session. It does not end an interactive one: that session goes to
`waiting_input` and takes your next instruction. While it works on a later turn
it reads `running`, even with the earlier line still on screen. The report
never turns it `complete`.

This is about Claude Code's own report. When Claude Code **quits**, the line its
launch command prints afterwards (`DATAWATCH_COMPLETE: claude done`) still
reads as before: with the terminal left open the session can switch between
`complete` and `running`, with an alert each time. End or restart it:

```bash
datawatch session kill a3f2
datawatch session restart a3f2
```

## Reading a session's final message

`GET /api/sessions/response?id=<id>`, the MCP `copy_response` tool, the chat
`copy` command and the web response viewer give the session's own final
message, read from the log its agent keeps: the Claude Code transcript, or the
pi session log. Screen text and summaries are never given in its place.

```bash
curl -sk -H "Authorization: Bearer $TOKEN" "$BASE/api/sessions/response?id=a3f2"
# {"kind":"final_message","response":"The tests pass now. ...","session_id":"a3f2"}
# {"kind":"none","reason":"datawatch cannot read a final message from a shell session","response":"","session_id":"b1c9"}
```

`kind` is `final_message` or `none`; with `none`, `reason` says why: the backend
keeps no log datawatch reads, or its log holds no finished message from this
session yet. A message that goes on to call a tool is not finished. The
record's `last_response` and alert bodies still carry recent terminal text.

## Gone session records

A session record can be left in `running` (or another non-final state)
after whatever drove it has vanished. datawatch judges that with one shared
rule instead of one signal per caller. A record is:

- **ended** — already `complete`, `failed` or `killed`; nothing more happens.
- **foreign** — recorded by another host; this daemon never finalises or
  re-labels it.
- **live** — something still drives it: its terminal pane exists, its backend
  launch is still running, the daemon holds a runner for it (subprocess
  sessions are registered when they start and when they are re-attached after
  a restart), its recorded subprocess still runs the task, or the daemon's own
  report path ends it (a virtual backend, or a session bound to an agent).
- **gone** — not final, and none of those signs is present.

Whatever notices that a record is **gone** first reads what the run left: the
reconciler, the log monitor, a daemon start or reconnect and the finaliser all
ask the same list. A launch that failed and a Claude Code exit with an error in
this launch's output log end `failed`, and a run that needs proof takes its own
result. The end note then says which. A session already ended, for example by
your kill, keeps that end.

#### Runs that need proof

These read `complete` only when something shows it:

| Run | Its proof |
|---|---|
| `pi`, `pi-prompt` | The success line its launch prints when pi exits 0, ending with this run's code. While pi is not shown to have ended, also a finish signal or a report line ([limits](../llm-backends.md#what-makes-a-pi-run-complete)). |
| [One-time shell](#one-time-shells) | Its verdict line for exit 0, with this run's code. |
| One-shot `shell` running a configured `shell_backend.script_path` with a task | The same kind of verdict line. |
| `subprocess` | Exit status 0. |

Once the terminal or process of such a run is gone, it ends `complete` with its
success result and `failed` otherwise: a failure result, or none at all,
whatever else it printed. A saved session folder with no record is judged the
same way, from the codes in its `session.json` and the result line in its
`output.log`. If datawatch looks before tmux has written that line to the log, a
run that succeeded reads failed. A state you set yourself still applies. A
`pi` run started before this upgrade has no code, so its plain success line
counts; a script shell started before it keeps the rule below until you restart
it.

For every other session with nothing of that kind, a daemon start reads a closed
terminal as `failed`, and so do the reconciler, the log monitor and a daemon
reconnect unless the run showed it was done (see
[A session whose terminal is lost](#a-session-whose-terminal-is-lost)). The
finaliser decides from the end of `output.log`. If the
last non-empty line (colour codes stripped) begins with `DATAWATCH_COMPLETE:`, the
record becomes `complete`. Otherwise it becomes `killed`: no marker, a marker
followed by more output, or an empty or missing log all read as the process
vanishing before it finished. The record also gets two fields in
`session.json` and the session JSON:

| Field | Value |
|---|---|
| `ended_at` | When the record was finalised. |
| `end_note` | `process gone, finalised` |

Every other end also writes both fields now: a kill leaves `killed by <caller>: <reason>`,
a session that ended on its own leaves `session process exited: complete` or
`session process exited: failed`. They are absent only while a session runs and
on records that ended before this was added. The daemon journal and the
session's `timeline.md` still hold the same story.

### A session whose terminal is lost

A terminal can vanish under a running session: the dedicated tmux server
crashes or is killed, or something closes the pane. Losing it never makes a
session `complete`. While datawatch runs, and when it reconnects, a session
still open at that point is judged by what it had already shown. It ends
`complete` only if:

- it had sent its finish signal;
- or this launch had printed its own success result, whatever came after it:
  `DATAWATCH_COMPLETE: claude done`, which datawatch's launch command prints
  when Claude Code exits with status 0, the success line of pi, or the verdict
  of a one-time or script shell command;
- or, for a session that needs no
  [result of its own](#runs-that-need-proof), the last non-empty line of its
  output begins with `DATAWATCH_COMPLETE:`.

A Claude Code task that datawatch types and has not seen arrive is not
completed by any of these. Otherwise the session ends `failed`, its record
carries `"terminal_lost": true`, and one alert, **N session(s) lost their
terminal**, lists every session found that way in the same pass. The
[finaliser](#the-finaliser), when it reaches the session first, counts only a
run's required proof or that last line, and ends the others `killed`.

A terminal found gone when datawatch starts reads `failed` with
`"lost_in_restart": true`, whatever the session had printed; only a
[run that needs proof](#runs-that-need-proof) reads `complete` there, on its
success result. A [pipeline](pipeline-chaining.md#after-a-restart) or an
[Automaton](restart-with-work-running.md#a-worker-a-restart-cut-off)
waiting on the session still counts what it had shown.

In an interactive `shell` session one typed `exit` only leaves the shell
datawatch started inside the terminal: the session stays open
(`waiting_input`). A second `exit` closes the terminal. There is no completion
line, so the session reads `failed`.

A terminal server that cannot be asked has not lost anything. When tmux cannot
be run, or its listing fails for another reason than no server running, no
session is ended and nothing is paused; datawatch looks again on its next pass.

datawatch does not run such a session again by itself: it cannot show what the
session had already done. Read its output, then, if you want it run again:

```bash
datawatch session restart <id>
```

A [pipeline](pipeline-chaining.md#after-a-restart) whose task session is lost
this way pauses and says which task, and an
[Automaton task](restart-with-work-running.md#a-worker-whose-terminal-was-lost)
pauses for your review.

### The finaliser

The finaliser is the pass that applies this rule. One run has two parts, in
this order:

1. **Records the daemon holds.** Every record still in `running`,
   `waiting_input`, `stalled` or `rate_limited` is judged. A `gone` record is
   finalised; a `live`, `foreign` or already final one is left as it is. The
   terminal pane is checked once more just before the write, so a pane that
   appeared in the meantime saves the record. The record, its `output.log` and
   its project folder are kept; only the state, `ended_at` and `end_note`
   change, and the daemon's own state-change handling runs as for any other
   change of state.
2. **Saved session folders.** Each `~/.datawatch/sessions/<id>/session.json`
   that still says one of those four states is finalised too, so a folder
   does not keep saying `running` after the process is gone.
   - If the daemon holds a record for that id, the record decides. A live,
     foreign or still-gone record leaves the folder alone, and a final record
     has its state, `ended_at` and `end_note` copied into the folder.
   - If the daemon holds no record (never stored, or archived), the folder
     is judged by what it saved: it is left alone while its terminal pane
     exists or its recorded subprocess still runs the task, and a folder from
     another host is never judged. Otherwise it is finalised from the end of
     its own `output.log` by the same rule as above.
   - Only `session.json` is rewritten (to a temporary file, then renamed over
     the old one). Every other file in the folder is left as it was, and a
     `session.json` that cannot be read is skipped and counted, never fatal.

A run does nothing when the terminal pane listing fails for any reason other
than "no server running": a broken listing is never read as every pane being
gone. The run keeps one summary in memory, replaced by the next run: when it
ran, how many records and folders it finalised, how many it left as they were,
and whether the pane listing worked for both parts. A run that finalises
something writes one line to the daemon journal with the counts and nothing
else.

Runs are scheduled by the finaliser loop. The daemon starts it right after it
resumes its sessions. It runs once as soon as it starts (the start-up run), then
again after each interval. The interval is the setting
`session.finalise_interval_minutes` (whole minutes, default 10). It is read again
on every cycle, so a change applies without a restart; zero switches scheduled
runs off, and the loop then only re-reads the interval once a minute. The
start-up run still happens at zero. A negative value in `config.yaml` falls back
to 10, and a negative value sent to the config API is ignored. The loop stops
when the daemon shuts down.

To change the interval, use any of these:

- **Settings page:** General, **Sessions**, *Session finalise interval (min)*.
- **CLI:** `datawatch config set session.finalise_interval_minutes 5`
- **Chat:** `configure session.finalise_interval_minutes=5`
- **MCP:** the `config_set` tool with `key` `session.finalise_interval_minutes`
  (it needs `mcp.allow_self_config`, which is on by default).
- **REST:** `PUT /api/config` with `{"session.finalise_interval_minutes": 5}`;
  `GET /api/config` shows the current value.
- **Config file:** `finalise_interval_minutes` under `session:`.

**What to check.** `datawatch sessions get <id> | jq '.state, .ended_at, .end_note'`
shows whether a record was finalised this way. A `killed` record with the end
note means the output did not end with a completion line; read
`output.log` before restarting it (`restart:<id>` spawns a fresh session seeded
from the prior one). For a folder, `jq '.state, .ended_at, .end_note'
~/.datawatch/sessions/<id>/session.json` shows the same three fields.

**Status today.** The daemon runs the finaliser: it starts at boot, runs on
the interval above, and finalises gone records and folders, so a finalised
record or folder carries `ended_at` and `end_note`. The restart check in
[operations — Restart safety](../operations.md#restart-safety) still runs first
and still marks a missing terminal pane `failed`; the finaliser never changes a
record that is already in a final state, so it covers the records that check
does not reach. Two things are not there yet. Nothing shows the last run's
summary (no REST, CLI, MCP or chat command and no part of the PWA), and the PWA
does not yet show `end_note` on a session, so the only trace of a run is the
`[finalise]` line in the daemon journal. And chat-mode and other non-pane
sessions are not registered as runners yet, so only subprocess sessions count
as held by a runner. Watch the journal after the first scheduled run on a busy
daemon to confirm that a session you are still using is not finalised.

## Ending finished idle sessions

An interactive session that reports done stays at `waiting_input`, so it keeps
its capacity slot until somebody ends it. The daemon can end it for you. This
is off by default.

A session started with a prompt is still interactive: the daemon delivering the
task does not make it a one-shot. It is a one-shot only when it was started as
one, when `session.one_shot_sessions` was on for a start through the API, or
when its backend name ends in `-prompt`. So a finished interactive worker is
ended only by the setting below. At 0, the default, the daemon never ends a
session for having finished, and it stays at `waiting_input` until somebody
ends it.

```bash
datawatch config set session.finished_idle_close_minutes 12   # suggested value
datawatch config set session.finished_idle_close_minutes 0    # off (default)
```

The same key works on the Settings page (General, **Sessions**, *End finished
idle sessions after*), with chat
`configure session.finished_idle_close_minutes=12`, the `config_set` MCP tool,
`PUT /api/config` and `finished_idle_close_minutes` under `session:` in the
config file. A change made through the first four applies at the next check,
without a restart; after editing the file, reload the daemon's configuration.

A session is ended only when it is **proven finished**. The daemon checks once a
minute, and every one of these must hold on every check for the whole period:

- it is an interactive claude-code session in `waiting_input`;
- its screen ends on its own `DATAWATCH_COMPLETE:` line (not the one quoted in
  its task), followed only by turn notes, Claude Code's own idle-compaction note
  and the input box;
- the screen shows no running shell, monitor or background agent, and no
  permission dialog;
- its hooks show no turn still running;
- no tmux client is attached, no child session is live, and no scheduled input
  is pending for it.

These are never ended this way: one-shot sessions (they end on their own), an
Automaton's sessions, supervisor and agent sessions, other backends, and a
restarted or resumed session that has had no input since (its screen replays
the old completion line). If the screen or the attached clients cannot be read,
the session is left alone.

A session that stops without printing its completion line is never ended by
this setting, however long it sits. A closing sentence such as "nothing left to
do", or a turn cut off by an API error, looks to the daemon like a session that
is waiting for an answer. A worker prompt must therefore tell the worker to
print the `DATAWATCH_COMPLETE:` line last on every way it can stop, not only
when all of its work is done.

The period runs from the first check that saw the present screen. New output, or
typing in the input box, starts it again, and so does a daemon restart. A web
page showing the session does not count as attached; typing in it does count as
a change.

**What to check.** The session ends as `complete`:

```bash
datawatch sessions get a3f2 | jq '.state, .completion_summary, .end_note'
```

`end_note` names the setting, and the daemon journal has one
`[session] ended ...` line. The record, `output.log` and the project folder are
kept, and `restart:<id>` brings the session back. As with a kill, what the pane
left running is ended, and unpushed commits follow
`git.push_before_teardown`.

## Model and permission mode stay with the session

Each start and restart passes its own `--model` and `--permission-mode`. A start
that names no mode runs in the claude-code mode configured when the daemon
started (a REST start first takes the claude-code LLM's current mode), and never
in the mode of the session launched before it. A restart runs in the session's
own recorded mode and model. A restarted record with no model passes no
`--model`; pi and goose sessions get their family's configured model.

## How a worker pane is capped

A pane that an Automaton task runs in is held to a memory ceiling. With a systemd user scope, the pane's shell starts inside that scope. Without one, the daemon watches the pane's processes through `/proc` and ends them if they pass the ceiling. With neither, the pane runs uncapped. The session records `ceiling_path` and `ceiling_mb`. Sessions you start yourself are not capped. See [Memory ceiling](../operations.md#memory-ceiling).

## Base requirements

- `datawatch start` — daemon up.
- `tmux` on PATH (every datawatch host needs it).
- At least one LLM configured in the registry (`datawatch llm list`).
  See [`llm-registry.md`](llm-registry.md) to set one up.

## v7 Session fields

v7.0 added two new orthogonal identifiers carried on every session object:

| Field | JSON key | Meaning |
|-------|----------|---------|
| `LLMRef` | `llm_ref` | LLM registry entry name used to start this session (e.g. `claude-code`). Present only when session was started via the v7 `llm` path. |
| `ComputeNodeRef` | `compute_node_ref` | Compute Node the session is bound to. Set when `compute_node` was specified or auto-resolved from the LLM's node list. |
| `BackendFamily` | `backend_family` | Adapter family string (`claude-code`, `ollama`, `opencode`, etc.). Renamed from `llm_backend` in v7.0-alpha.27. External tooling must read `backend_family`; the legacy `llm_backend` key is no longer emitted. |

**Migration note:** If you have scripts or apps reading `sess.llm_backend`, switch them to `sess.backend_family`. Stored `state.json` files from before alpha.27 load cleanly (the daemon accepts both on read), but all new writes use the new key.

## Setup

No setup beyond having a backend. Sessions spawn on demand.

### Project directories and allowed roots

A session may only start in a project directory that lies under an allowed
root. The roots are:

- the Automata worktree base, `autonomous.worktree_dir` (default
  `~/.datawatch/prd-worktrees`);
- the workspace root: `session.workspace_root` when set, otherwise the default
  workspace folder `~/workspace`;
- any folder listed in `server.allowed_project_roots`.

A session started in a folder under `~/workspace` works with no
configuration. The check applies to every way of starting a session (CLI,
REST, MCP, chat and Automaton tasks) and resolves `..` and symlinks first, so
a link that points outside the roots is refused.

A directory outside every root is refused with an error such as:

```
project dir refused: project directory is outside the allowed project roots: "/srv/app" (allowed roots: /home/<user>/.datawatch/prd-worktrees, /home/<user>/workspace; add a root with server.allowed_project_roots)
```

REST answers with a bad-request error. To widen the set, list the folder (or a parent of several
repositories) in `server.allowed_project_roots`, or set `session.workspace_root`
to the parent folder of your repositories; setting it replaces `~/workspace`
as the default. Changes apply without a restart:

```sh
datawatch config set server.allowed_project_roots /srv/projects,~/work
```

See [`operations.md`](../operations.md) "Allowed project roots" for the full rule.

## Two happy paths

### 4a. Happy path — CLI

```sh
# 1. Start a session using the v7 LLM registry.
#    --llm   → LLM registry name (replaces legacy --backend)
#    --compute → optional; must be in the LLM's compute_nodes list if set
SID=$(datawatch sessions start \
  --llm claude-code \
  --project-dir ~/work/foo \
  --task "Audit the auth module for input-validation gaps" 2>&1 \
  | grep -oP 'session \K[a-z0-9-]+')
echo "session: $SID"

# With an explicit compute node (failover override):
SID=$(datawatch sessions start \
  --llm my-ollama --compute gpu-box-1 \
  --task "Refactor the auth module" 2>&1 | grep -oP 'session \K[a-z0-9-]+')

# 2. Watch its state in real time.
watch -n 1 "datawatch sessions get $SID | jq '.state, .last_channel_event_at'"

# 3. Tail the output log (most reliable view of what's happening).
datawatch sessions tail $SID -f
# (or: tail -F ~/.datawatch/sessions/$SID/output.log)

# 4. Send input.
datawatch sessions input $SID "Start with the password reset flow"

# 5. Inspect via API — note v7 field names.
datawatch sessions get $SID | jq
#  → {"id":"abcd","full_id":"peer-d-abcd","state":"running",
#     "task":"...","llm_ref":"claude-code","compute_node_ref":"gpu-box-1",
#     "backend_family":"claude-code","last_channel_event_at":"..."}

# 6. Rebind LLM in-flight (surgical patch, safe while session is running):
datawatch sessions set-llm-ref $SID my-other-llm

# 7. Stop when done.
datawatch sessions kill $SID

# 8. After-the-fact inspection (terminal state):
ls ~/.datawatch/sessions/$SID/
cat ~/.datawatch/sessions/$SID/state.json | jq
tail -50 ~/.datawatch/sessions/$SID/output.log
```

### 4b. Happy path — PWA

1. PWA → bottom nav **Sessions**. The list shows every session this
   daemon knows about; new sessions go to the top by default.
2. **Narrow the list.** One toolbar line sits directly under the page
   heading, at every width — the control-by-control description is in
   [sessions-tiles-and-grouping](sessions-tiles-and-grouping.md#the-toolbar-row).
   In order: a **search box** that takes the free width of the line, a **Filters** button (a
   badge shows how many filters are active), a **Fold all** icon (only while a
   grouping is active and the list has groups to fold) and the three **List / Tiles / Compact** view mode
   buttons (icon buttons, the active one marked); your view choice is remembered on this device.
   - **Search** — narrows by a session's name, its id, its backend, its
     tag text and its state, so `claude`, `a1f2`, `automation:` or
     `waiting` all work. While a search is active the page shows an
     **N of M sessions** count (for example `3 of 21 sessions`).
   - **Filters** — one sheet holds every filter: a **Group by** select
     (none, or by State, Node, Model, Project, Tag, or Automaton), the
     **Views** bar (a name field, a **+ New view** button and the saved
     views as chips), a **Status** chip per real
     state (multi-select; **All** means no filter), a **watched only**
     toggle (list only the sessions you watch) and the **Backend** chips
     (when two or more backends are in use). When any session carries a
     tag, a **Tags** sub-section adds a tag search, per-tag chips with
     counts, an **any / all** match mode and a **Clear**. Selected values
     also show up as removable chips in the compact summary line above
     the list, together with a **Clear all**.
   - **Fold all** — folds or unfolds every group at once; it appears
     while a grouping is active and the visible list has foldable groups.
   - **Tree / History** — a line below the toolbar carries the **Tree**
     and **History (N)** buttons, and the 🌐 hostname chip while a remote
     server is active (click it to return to this server). That line is
     behind the header's 🔍 *search & filters* button (right side of the
     header bar): hidden by default, shown after you switch it on for
     this browser.
   - **Tags** (header icon button) — a separate surface for tags: its
     dropdown also carries a **Watched only** tick that drives the same
     watched-only list, and its **This session** section watches or un-watches
     the open session. See
     [`automata-tags.md`](automata-tags.md#the-header-tags-dropdown).
3. Click the **+** FAB → wizard:
   - **LLM** dropdown (populated from `/api/llms`; disabled entries
     filtered out; adapter kind shown in label).
   - **Compute Node** — cascading dropdown seeded from the chosen LLM's
     `compute_nodes` list. First entry labeled "(primary)"; subsequent
     "(failover N)". Shows "(any node OK)" when the LLM has no pinned
     list.
   - **Model** (populated from that LLM's enabled model list).
   - Task (free-text; one-paragraph task spec). A "— Insert saved
     command —" picker below the field lets you append an entry from
     your saved-command library instead of retyping it.
   - Project Profile (optional — picks workspace + git policy + skills).
   - Effort (only shown for backends that support it).
   - **Start**.
4. The wizard closes; the new session appears at the top of the list
   with state `running` + a green dot.
5. Click into the session card. The **meta-bar** shows:
   - ⚡ `<llm-name>` green badge (v7 LLM registry name, when set).
   - ⚙ `<compute-node>` purple badge (v7 Compute Node, when set).
   - Hover each for a tooltip explaining the v7 field.
   The session header has no time counter and no watch eye. Watching
   moved into the dropdown: open the Tags icon button in the header (the
   solid tag in the accent color, shown brighter while the dropdown is
   open) and, under
   **This session**, press **Watch this session** (or **Stop watching
   this session**). The same section has **Edit tags of this session**.

   The detail view is a **full-height page**: it fills exactly the space
   between the header and the keyboard-aware bottom of the screen, and
   the page itself does not scroll. The tab content takes all the
   space left above the input bar, and the input bar sits flush at that
   bottom — nothing is reserved below the input row (the earlier
   short-box layout left a blank band under it), for your own sessions
   and for a peer's alike. While
   the software keyboard is up the page stays above it and shrinks to
   match; the iOS home-indicator clearance is kept; resizing the window
   or re-zooming the browser re-fits the terminal to the new height with
   no refresh.

   **On a phone-width screen** the tag chips and the Scheduled list no
   longer sit open above the terminal. Two small icon buttons sit in the
   session header, next to the timeline and response buttons: a **tag**
   icon and a **clock** icon. Each carries a count badge: the tag icon
   shows how many tags the session has, the clock icon how many jobs are
   scheduled for it. A button whose count is zero is left out, so a
   session with no tags and nothing scheduled shows neither. Hover or
   long-press the clock to see a tooltip with the time the earliest
   scheduled job runs (the tag button's tooltip repeats its label, for
   example "Tags: 3"). Tap a button (or focus it and press Enter or
   Space) to open its list in place: the tag chips, or one row per
   scheduled job with its cancel control. Only one list is open at a
   time, so opening the second closes the first. The list closes when
   you tap the same icon again, tap anywhere outside the icon and the
   list, or press Escape. Both buttons are real buttons with an
   accessible name ("Tags: N", "Scheduled jobs: N") that expose their
   open or closed state (`aria-expanded`), so they work from the
   keyboard and with a screen reader. Both start closed, and the
   vertical space they free goes to the terminal above the input bar.
   Which list is open is kept only in the page's memory: it resets on a
   reload and when you open a session, and uses no browser storage key
   and no setting. On a wider screen nothing changes: the full chip rows
   and one row per scheduled job, each with its cancel control, show as
   before, there are no header icons, and the stop, history and notes
   controls keep their positions. This is a browser-side change with no
   API, CLI, MCP or comm-channel surface.

   It opens with three tabs:
   - **Tmux** — live xterm.js stream of the LLM's terminal. Read-only
     by default; tap the input bar to send commands. While the session
     is `waiting_input`, Yes/No/Stop quick-reply chips appear above the
     input bar — tap one to reply without typing. If the session has an
     open question, the chip answers that question's matching option
     instead of typing (and is refused when it matches no option or more
     than one question is open); see
     [`alerts-and-notifications.md`](alerts-and-notifications.md).
   - **Channel** — structured event bubble feed (MCP / ACP /
     chat_message). Native swipe-back through the 1000-entry buffer.
   - **Status** — two sub-tabs:
     - **Status** — hook-fed board: Current focus / Sprint / Tests /
       Git cards (populated when claude-code hook scripts are wired;
       see [`claude-hooks.md`](claude-hooks.md)).
     - **Stats** — CPU ring + RSS + threads + FDs + GPU (if observer
       plugin enabled). Sections layout: process metrics + memory +
       thread/FD counts + optional GPU row.
6. Scroll modes: `Aa ▾` font dropdown (A−, size, A+, Fit) + `📜
   Scroll` enters tmux scroll mode (Page Up / Page Down / ESC tied
   into tmux's scroll-back). When the session is showing a full-screen program (one that switches the terminal to its alternate screen, for example Claude Code's agents view), Page Up and Page Down are sent to that program, because tmux keeps no history for it; leaving scroll mode never sends Escape to the program.
7. State transitions appear as the badge updates (Running ↔
   WaitingInput ↔ Complete). The amber pulsing dot next to the badge
   means "no channel activity for >2 s" (early visual cue).
8. Stop with the **Stop** button in the toolbar.

## Other channels

### 5a. Mobile (Compose Multiplatform)

Same surface in the mobile companion. Tabs and scroll modes work
identically; the input bar uses the OS keyboard with auto-send-on-Enter
optional.

### 5b. REST

```sh
# Start — v7 LLM registry path.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"llm":"claude-code","task":"...","project_dir":"/home/<user>/workspace/myproject"}' \
  $BASE/api/sessions/start

# Start — with explicit compute node.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"llm":"my-ollama","compute_node":"gpu-box-1","task":"..."}' \
  $BASE/api/sessions/start

# List + filter.
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/sessions?state=running&llm=claude-code"

# Get by ID — note v7 field names in response.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/sessions/<full-id>
# → {"id":"...","backend_family":"claude-code","llm_ref":"claude-code",
#    "compute_node_ref":"gpu-box-1","state":"running",...}

# Rebind LLM in-place (safe while session is running).
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"id":"<full-id>","llm_ref":"my-other-llm"}' \
  $BASE/api/sessions/set_llm_ref

# Send input.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"id":"<full-id>","text":"..."}' $BASE/api/sessions/<full-id>/input

# Kill.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"id":"<full-id>"}' $BASE/api/sessions/kill
```

### 5c. MCP

Tools: `start_session`, `list_sessions`, `session_output`, `send_input`,
`kill_session`, `restart_session`.

`start_session` args: `{"llm": "<registry-name>", "task": "...",
"project_dir": "...", "compute_node": "?", "profile": "?"}`. Returns
the full session metadata including `llm_ref` and `compute_node_ref`.

When invoked from inside an existing session (e.g. claude-code
spawning a sub-session), the parent session ID is recorded so the
two are linked in the cross-session memory subsystem.

**A waiting prompt is for the operator.** While the target session shows
an approval, permission, safety or other confirmation prompt, or its screen
cannot be read, `send_input`, `send_saved_command` and `reply_to_parent` are
refused and the refusal is written to the audit log. Answer the prompt
yourself from the web app, a chat channel, the CLI or REST, or allow the
action in the session's permissions before the prompt appears. This stops
answers sent through these tools; it does not prove who answered, and an
agent with a shell can still reach a session another way.
Details: [MCP tools and waiting prompts](../datawatch-definitions.md#mcp-tools-and-waiting-prompts).

### 5d. Comm channel

| Verb | Example |
|---|---|
| `start: <task>` | Spawns a session using the channel's default LLM. |
| `new: llm=<name> [compute=<node>]: <task>` | v7 — picks a specific LLM (and optionally a Compute Node) for this session. |
| `<reply text>` | Continues the most recent session in this chat. |
| `state <id>` | Returns current state. |
| `stop:<id>` | Kills. |
| `restart:<id>` | Restarts a terminal-state session (spawns fresh, seeded from prior). |

Each channel adapter inherits a `session.default_llm` from config
unless overridden per-channel. The `new:` verb routes through the REST
loopback so the same validation (LLM enabled, compute node in list) runs
in one place.

### 5e. YAML

Per-session state at `~/.datawatch/sessions/<id>/state.json` is
operator-readable but daemon-managed — don't hand-edit (race-prone).

For per-spawn-defaults, use Project Profiles
(`~/.datawatch/profiles/projects/<name>.yaml` — see `profiles.md`).
For session templates (saved bundles of backend + effort + skills +
profile), use `~/.datawatch/session-templates/<name>.yaml`.

Session templates schema:

```yaml
name: audit-flow
llm: claude-code
effort: thorough
skills: [secrets-scan, sast]
profile: prod-audit
default_task: |
  Audit the codebase for ...
```

Apply: `datawatch sessions start --template audit-flow`.

### 5f. WebSocket push (mobile / external clients)

`GET /ws` (upgrade) takes the same Bearer token as REST. No subscribe frame
is needed for session-list updates.

**What changed.** The socket used to send every session on connect and
again on every change. On a daemon with about 4,000 sessions that was
about 35 MB per change, which is too much for a phone on a metered
connection. The daemon now sends only the sessions that belong in the
default view, and only what changed.

**The default view.** A session is in it when it is not finished, or when
it finished (complete, failed or killed) within the last
`server.recent_session_minutes` minutes (default 5; a value of 0 or less
also means 5). Finished sessions older than that are never sent over the
socket. Read them over REST instead, with the paged list (see
[list-endpoints-and-paging.md](list-endpoints-and-paging.md)).

**Before and after.** Measured with the hub byte-budget test on a
4,000-session fixture (40 sessions in the default view, each with about
2,500 to 3,000 characters of text). Sizes are the raw WebSocket message
sizes.

| Message | Before | After |
|---|---|---|
| Connect, legacy client (no `hello`) | `sessions` with every session: 35.8 MB | bounded `sessions` frame: 44.8 KB |
| Connect, window client (after `hello`) | not available | rows `sessions` frame: 20.2 KB, once |
| One session changes, window client | `sessions` 35.8 MB and `session_state` 9.0 KB | `session_state` 588 bytes |
| One session changes, legacy client | `sessions` 35.8 MB and `session_state` 9.0 KB | bounded `sessions` 44.8 KB and `session_state` 9.0 KB |
| 20 changes in a row, window client | 20 × 35.8 MB | 11.7 KB in total |

These numbers come from a test fixture, not a live daemon. A live daemon
with longer text or more active sessions sends larger frames. The test
fails any single WebSocket message over 300 KB, so that is the ceiling the
design holds to.

**Which mode you get.**

| Client | Sends in `hello` | On connect | On each change |
|---|---|---|---|
| Window form (new apps and the PWA) | `"session_list":"window"` | bounded legacy frame, then one rows frame after `hello_ack` | `session_state` for the changed session only |
| Legacy (no `hello`, or `full`) | nothing | bounded `sessions` frame | bounded `sessions` frame and the full `session_state` |
| Delta | `"session_list":"delta"` | no `sessions` frame | `session_state` or `session_removed` |

A bounded frame carries `data.more`, `data.total` and `data.window_minutes`.
Long text fields are cut to `server.session_summary_text_chars` and listed
in `truncated_fields`; the full text comes from `GET /api/sessions/{id}`.
The window form and the rest of the message shapes are specified in
[mobile-surface.md](../api/mobile-surface.md#low-bandwidth-client-flow).

**Operator settings.**

- `server.recent_session_minutes` sets the window (default 5). Clients read
  it from `window_minutes` and never hard-code it. `PUT /api/config` applies
  it without a restart.
- `server.session_summary_text_chars` sets how much text a cut field keeps
  (default 200).
- `server.ws_session_list_default` is the mode for clients that never say
  `hello`: `full` (the default) or `delta`. `window` is not valid here,
  because only a client that says `hello` can ask for it.

**Confirm it in a browser's network panel.**

1. Open the PWA in a browser, then open the browser's developer tools.
2. In the Network tab, filter for `WS`, click the `/ws` connection, and open
   its Messages pane (Chrome) or Frames pane (Firefox). Each row is one
   message, with its type and length.
3. On a daemon with about 4,000 sessions, expect a connect `sessions` frame
   of about 45 KB, then one `sessions` rows frame of about 20 KB after the
   client's `hello_ack`, then only small `session_state` rows (about 1 KB or
   less each). No further `sessions` frame should appear.
4. Toggle **Show history**. The history comes from a `GET
   /api/sessions?view=summary...` request in the Fetch/XHR filter, not from a
   new large WebSocket message.

The Playwright `wire` group checks these budgets
automatically against the seeded fixture. See
[testing/README.md](../testing/README.md).

### 5g. Image attachments in session input

You can send an image to a running session by putting `[image:<path>]`
in the input text — the PWA's attach control builds that tag from your
upload automatically, so all of the following work the same way:

```sh
# REST — path first uploaded via POST /api/files, or any file the daemon can read
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"session_id":"<full-id>","text":"what do you think about this?\n[image:/home/<user>/dw_attach_photo.jpg]"}' \
  $BASE/api/sessions/send
```

**What the daemon does with the tag.** Before the text is typed into
the session, every `[image:<path>]` is read from disk and described by
the vision backend (requires `vision.enabled: true`; see the Vision
System entry in [datawatch-definitions.md](../datawatch-definitions.md)),
and the tag becomes `[image: <description> | path: <path>]` — so the model
gets both the description and the path.

**Every describe call is bounded.** A single describe runs for at most
`vision.describe_timeout_seconds` (a value of 0 or less uses the 5-second
default), enforced on the caller side, so even a backend that ignores
cancellation cannot exceed it. The setting is read on every send — no
restart needed:

```sh
datawatch config set vision.describe_timeout_seconds 15
```

**What the message looks like when the describe fails.** If a call
times out, the backend errors, the description comes back empty, or there
is no vision service at all, the tag degrades to a bare `@<path>` in the
delivered text. The message is still delivered — nothing is dropped — and
a vision-capable model (for example Claude Code) can then read the file at
that path with its own image pipeline. An **unreadable file is a different
case**: a file that is missing, unreadable by the daemon, or outside the
file-service root is never described, and the original `[image:<path>]`
tag passes through **unchanged** — the delivered text carries the literal
tag, not `@<path>` (`TestExpandImageTags_FileNotFound` and
`TestExpandImageTags_PathOutsideRoot` in `internal/server/vision_test.go`
assert exactly this).

**The terminal cannot freeze.** Over a WebSocket, a send that carries an
image tag is expanded on the connection's input worker instead of in the
socket's read loop, so the terminal keeps rendering, scrolling and
typing while the describe runs. Order is preserved **per connection, per
session**: the worker and the wait both live on the WebSocket connection
(`client.inputQueue` + per-connection `inputPending` in
`internal/server/ws.go`), so a later plain send from the *same*
connection to the *same* session waits for the still-expanding image send
to finish rather than overtaking it, and sends to other sessions on that
connection are never blocked. A plain send from a **different** WebSocket
client to the same session is *not* awaited — the ordering guarantee does
not cross sockets. The REST `POST /api/sessions/send` endpoint runs inline, within the same bounded
timeout. If the PWA or terminal appears to wait on an image send, the
wait is the describe itself taking its full budget — cap it with
`vision.describe_timeout_seconds` if your backend is slow.

**Review before relying on it.** Two of the behaviors above are
deliberate, not bugs — check them against your workflow: (1) an unreadable
file arrives as the literal `[image:<path>]` tag, and only the `@<path>`
form is picked up by a model's own `@` file-reading — a model without that
capability sees a tag it may not understand (verify the file exists and is
readable by the daemon); (2) send order only ever waits *within one
WebSocket connection*, so multiple clients sending to the same session can
interleave.

### 5h. How a sent message is submitted

A message sent from the web app (or from REST, MCP, the CLI or a comm
channel) is typed into the session's terminal and then submitted with
Enter. A long, multi-line or image-bearing message is not typed
character by character: Claude Code folds it into a placeholder such as
`[Pasted text #1 +12 lines]` and needs a moment to take the paste in.
An Enter that arrives before that can be dropped, which used to leave the
message sitting in the input box, pasted but not sent. The daemon now
delivers in this order:

1. **Type the text**, in chunks if it is large, then pause for the settle
   delay (`session.schedule_settle_ms`, default 200 ms).
2. **Wait for the paste to show up.** The daemon reads the visible
   terminal for up to 1.5 seconds, until it sees the pasted placeholder
   or the end of your text next to the input prompt. If it never appears
   the daemon stops waiting and sends Enter anyway, so a slow or odd
   terminal never stalls a send.
3. **Press Enter once.**
4. **Check that it was accepted** (only for pasted, multi-line or longer
   messages). After about 0.4 seconds the daemon reads the terminal again.
   If the placeholder or your text is still in the input box and the
   assistant has not started working, it presses Enter again, at most two
   more times.
5. **Never press Enter again once it worked.** As soon as the placeholder
   is gone, or the assistant is active, the daemon stops. A first Enter
   that was accepted is exactly one submit, never a second empty message.

A short single-line message with no placeholder keeps the fast path: one
Enter after step 2, with no check afterwards. An empty message is a bare
Enter. These timings are fixed in the daemon; only the settle delay in
step 1 is an operator setting. No new setting, endpoint or field was
added, so the REST, MCP, CLI, comm channel and PWA send paths all behave
the same and nothing needs to change in how you call them.

**If a message still sits unsent.** After the two extra Enters the daemon
gives up quietly and the send itself still reports success, because the
text did reach the terminal. The message stays in the input box. Open the
session's terminal view and press Enter yourself. If this keeps happening on one backend, raise
`session.schedule_settle_ms` (for example to 500) and tell the team which
backend and which message size it affects.

## Diagram

```
       PWA / Mobile / CLI / Comm / REST / MCP
                        │
                        ▼
  ┌──────────────────────────────────────────┐
  │ Daemon                                    │
  │  ┌──────────────┐   ┌─────────────────┐  │
  │  │ Session store│   │ Channel-state   │  │
  │  │  state.json  │◄──┤  engine          │  │
  │  └──────────────┘   └─────────────────┘  │
  │       │                                   │
  │       │ tmux pipe-pane                    │
  │       ▼                                   │
  │  ┌──────────────────────────────────┐    │
  │  │ cs-<id> tmux session              │    │
  │  │   ┌────────────────────────────┐  │    │
  │  │   │ LLM (claude-code / ollama /│  │    │
  │  │   │  opencode / etc.)          │  │    │
  │  │   └────────────────────────────┘  │    │
  │  └──────────────────────────────────┘    │
  └──────────────────────────────────────────┘
              │
              ▼
       output.log (append-only, ANSI preserved)
```

## A Claude session left at a start-up dialog

**What you see.** A warn alert whose body names the session (`session lane-7
[a3f2]`), with one of these titles:

- `start-up dialog still up after 2 answers; answer it yourself`
- `start-up dialog still up when the start-up check ended; answer it yourself`

It appears in the alert list, the web app, `datawatch alerts` and your chat
channels. It quotes nothing from the screen.

**Why.** With `auto_accept_disclaimer` on for the `claude-code` LLM entry, the
start poller watches a new session for about 45 seconds. It makes at most 2
attempts on one screen: more keys to a Claude Code that acts on them late could
land on the next screen. The second title means the poller stopped watching with
a dialog still up; it may have answered it once or not at all. Other parts of
datawatch that watch the session are not limited by this and may still answer
it, so look at the screen before you type. Once the session shows its main prompt
or a turn in progress, its task has arrived, or it has ended, the start poller
and the responders that follow its output and state answer no more start-up
dialogs. In a one-shot worker session datawatch can still answer a start-up
dialog that is on the live screen.

**What to do.** Look at the session and answer the dialog yourself:

```bash
datawatch alerts --limit 5
datawatch session attach a3f2    # prints the tmux command that attaches
```

**Not covered.** There is one such alert for each session start, so a second
stuck dialog raises none. Nor is one raised for an unrecognised question or a
permission prompt, for a dialog first shown after the 45 seconds, with
auto-accept off, or after a daemon restart for sessions already starting. The
exact rules are in [definitions](../datawatch-definitions.md#startup-dialog-warning).

## A Claude session that quits at a declined start-up dialog

**What you see.** The session ends `failed`. One alert and the session's
`launch_failure` and `end_note` fields say why, for example:

```
launch failed: the agent exited at the start-up dialog "Settings Error" that
datawatch declined (sent Esc); no task was delivered; settings file(s) named by
the dialog: /path/to/project/.claude/settings.local.json (fix or move them, then
restart the session)
```

**Why.** With `auto_accept_disclaimer` on for the `claude-code` LLM entry,
datawatch answers a Claude Code start-up dialog about settings, updates or
permission modes with Esc only. It never picks "Fix with Claude" (which could
rewrite your file) or "Continue without these settings" (your choice to make).
When Claude Code quits on that Esc, the line the launch command prints
afterwards (`DATAWATCH_COMPLETE: claude done`) is not finished work. With the
setting off, datawatch sends nothing and the dialog waits for you.

**When a session is failed this way.** Only when all of these hold:

- datawatch declined the dialog on this start, within the last two minutes, and
  the screen showed its footer, `Enter to confirm · Esc to cancel`, as the last
  line with numbered choices right above it;
- the Claude channel is on, the session has a task, and it was never delivered;
- datawatch sent the session nothing but answers to start-up dialogs;
- Claude Code was not then seen at its input box or working;
- it has left: tmux says the terminal is gone, or the visible screen shows the
  exit line and only the terminal's own shell remains.

datawatch then closes that shell, commits nothing and does not bring the session
back. An Automaton task is retried as a launch failure and then held.

**What to do.** Fix or move the files the reason names (for Claude Code settings,
plain JSON with no comments), then restart the session:

```bash
datawatch alerts --limit 5          # the alert body is the reason
datawatch session restart a3f2
```

With the file unchanged, the restart meets the same dialog and fails again.

**Not covered.** Every other exit is handled as before, so such a session can
still be reported `complete`, and an interactive one can switch between
`complete` and `running` with an alert each time. In particular:

- the channel is off, or the session has no task;
- Claude Code quits without a declined dialog;
- the screen did not have the shape above (an update notice without that footer,
  unnumbered or boxed choices);
- anything was sent through datawatch, even one key;
- something is still on the terminal or running under its shell when datawatch
  looks (a wrapper script, a process left behind, a job your shell started), or
  the process list or tmux cannot be read. An interactive session is looked at
  again each time round and can still fail then; a one-shot is `complete` after
  the first look;
- more than two minutes have passed since the dialog;
- the task had been delivered;
- other agents.

An Automaton worker is never marked done without its task, also outside the
case above. See [When an Automaton worker never got its
task](#when-an-automaton-worker-never-got-its-task).

### When an Automaton worker never got its task

On a Claude channel launch datawatch types the task itself. When such a worker
ends and datawatch has no proof that the task arrived on **this** start, the task
is not verified and not done. It is retried as a [launch
failure](infrastructure-retry.md#what-counts-as-transient) and held when the
retries run out. Proof is the task seen on screen after datawatch typed it, or,
after a daemon restart mid-delivery, the task on screen or an answer recorded
since this start. A worker whose task is
[paused](#a-task-datawatch-cannot-show-arrived) is not ended for silence or
retried while the paused entry is open.
None of these stands in for it: that datawatch had started typing, a commit made
when the session ended, a screen captured on an earlier start, a finished
checkpoint file with a passing check, or the `DATAWATCH_COMPLETE: claude done`
line the launch command prints when Claude Code leaves.

A restart is a new start: the task has to arrive again. So a worker whose task
you typed yourself, or that you restarted and told to carry on while datawatch
never typed the task again, is retried too.

With the channel off the task is part of the launch command. Such a worker is
judged by what it left: a completion line of its own plus a commit or a stored
response. The launch command's exit line does not count as its own.

### A task datawatch cannot show arrived

A restart can catch a delivery half done. If datawatch then sees the agent
working with no sign of the task, the task unsent in the box, or no input box
for the whole delivery window, it cannot tell whether the task ran. It types
nothing and you get one alert, **Task paused, not shown to have arrived**.

1. Open the session and look at what it did.
2. If the task is not there, send it yourself. Once it shows above the input box
   datawatch marks it delivered and closes the paused entry.
3. If the work is already done, set the session state to complete yourself;
   nothing the session prints does that while the task is unverified.
4. To drop the entry, cancel the schedule (`datawatch session schedule list`,
   then `cancel <id>`). datawatch still does not type the task again.

Field details: [api/sessions.md](../api/sessions.md#task-delivery-on-launch).

### The check before datawatch types on its own

When Claude Code has left a session's terminal, what is there is a shell, which
would run typed text outside Claude Code's permission checks. Before typing a
task, a scheduled command, an output filter's input or a line it writes on its
own (automation messages and nudges, question answers, supervisor wake-ups,
exit-hook, subscription and reply-to-parent lines, the rate-limit resume line)
into a Claude session, datawatch looks for two signs:

- the visible screen shows the line printed after Claude Code exits: a line that
  reads `DATAWATCH_COMPLETE: claude done` after any leading spaces and non-ASCII
  marks such as `⎿` or `●`. When Claude Code exits with a status other than 0,
  the line is `DATAWATCH_CLAUDE_FAILED: claude exited with status N` instead,
  and it counts the same way. The session then ends **failed** and stays failed
  until you restart it, even when the failure happened while datawatch was down
  or restarting, and also after you close the leftover shell. Two known exceptions can still read complete:
  with `--secure`, a failure while datawatch is down or just after it restarts,
  followed by closing the shell at once; and a worker that signalled it was
  finished, then exited with an error and left a command running in the leftover
  shell;
- the terminal's own shell is the only thing reading the keyboard.

If either shows, that attempt types nothing.

**What the check does not do.** It does not know whether Claude Code is there.
It sees only what shows when it looks, and datawatch types whenever neither sign
shows. The typed text can still run in the shell later if Claude Code has
stopped reading the keyboard, or has exited under a wrapper script that did not
`exec` and is still in the foreground. The same can happen if Claude Code leaves
after the check, with job control off in the terminal's shell (datawatch's
fallback memory watchdog turns it off) once the exit line is no longer on
screen, or when neither the screen nor the process list can be read.

**Not checked at all:** what you send yourself; the MCP tools `send_input` and
`send_saved_command`, also when an AI session calls them; answers to start-up
dialogs; datawatch's own menu keys (the usage-limit answer, the MCP server
retry, dismissing Claude Code prompts, Enter); and the memory wake-up text,
which is typed without Enter.

**What a refusal does.**

- A task delivery that stays refused ends the session. The reason says the task
  was not typed again; an earlier attempt may already have typed it, so check
  what ran in that terminal.
- A restarted session that resumes its conversation and is already working
  never shows an empty prompt. When no ready prompt appears by the end of the
  last delivery attempt, task delivery reads
  the screen and asks the liveness check (process alive, output or channel
  activity within the liveness window). An active session whose screen shows
  work, with its input row on screen, is left running with nothing typed, even
  when text is already in its input box, and the daemon logs it. Unless its task
  is on screen above the input box, the task is then
  [paused](#a-task-datawatch-cannot-show-arrived): not marked delivered. A choice
  dialog, a rate-limit screen, a worker with no input row, a dead process or a
  session silent past the window is still ended. The one exception is text in the box
  that is not the task's, found at the end of the window while a schedule store
  is running: the task is held until the box is free and the session is left
  running.
- A refused scheduled command is marked failed and is not retried, and a
  recurring one stops. This includes a shell command you scheduled for a Claude
  session whose Claude Code has left.
- Because of how the exit line is matched, automated input is also refused while
  a running Claude Code shows such a line.

## Claude Code interstitial prompts — recognised and dismissed for you

A lane can sit blocked on a Claude Code interstitial prompt — a question, an idle notice or the autocompact threshold prompt — and look healthy the whole time. datawatch watches the terminal and takes the safe action itself instead of waiting:

1. **It recognises the prompt kind.** Claude Code interstitial prompts are a small, built-in, per-kind table (a fixed set of known kinds), not fuzzy text matching — today the table holds the autocompact threshold question ("Want to autocompact at 400k tokens instead?" with the Autocompact / Keep auto options and the "choose · confirm · Esc not now" hint line). Matching is deliberately strict: all of the prompt's anchor phrases plus its hint line must appear in the pane's last 20 non-empty lines (ANSI stripped), and when a capture is partial or in doubt the classifier returns *none* — a quoted prompt line in output, an idle prompt, or a startup dialog is never acted on.
2. **It dismisses with the safe key, never a blind Enter.** Each kind has one safe dismissal key. For prompts where Enter would pick a choice and change a setting (the autocompact question), the key sent is **Esc** — the "not now" / "dismiss" path — because a wrong Enter is worse than a missed dismissal. It only types when the prompt kind is known and its key is safe.
3. **It is bounded and auditable.** Three timing knobs bound how aggressively it acts, and a switch turns it all off:
   - `session.dismiss_ui_prompts` (default **on**) — the feature switch; `false` restores the old wait-for-you behaviour.
   - `session.ui_prompt_dismiss_delay_seconds` (default **5**) — settle wait after the prompt appears, before the dismissal key is sent, so a transient prompt the session itself resolves in time is left alone.
   - `session.ui_prompt_clear_bound_seconds` (default **30**) — how long datawatch will keep considering the prompt "the one it dismissed" before treating a re-appearance as a fresh prompt needing action.
   - `session.ui_prompt_max_attempts` (default **2**) — retries before the session is flagged for the operator instead of being spamming further keys. When the budget is spent and the prompt is still on screen, or the switch is off, the escalation goes to the operator through the question channel.
4. **When it can't clear it, it hands you the session.** A prompt that survives the retries (or one seen with the switch off) is escalated as an operator question describing the session and the prompt. The session transitions to `waiting_input` (its previous state is restored the moment the prompt clears), and the audit log records the outcome: `ui_prompt_dismissed` (prompt kind, session, key), `ui_prompt_not_cleared` after the budget, `ui_prompt_refused` if a key would not pass the safety allow-list. Counters show up in `ui_prompts` of `GET /api/stats` / the `get_stats` MCP tool and in the `datawatch_ui_prompt_dismissals_total` Prometheus metric.

Change any of the four from the PWA (Settings → Sessions), REST config, MCP `config_set`, `datawatch config set`, or the comm channel — e.g. `configure session.dismiss_ui_prompts=false` to hand the decision back to yourself. There is no per-kind pattern list to hand-edit: the kinds are a built-in table, and adding a new one is a code change with tests, not a config knob. See `datawatch-definitions.md` § Claude Code interstitial prompts.

## Where to look when something is wrong

### "State stuck on `waiting_input` but the session is producing output"

Most likely cause: `LastChannelEventAt` not bumping on output arrival.
Diagnostic walk in `channel-state-engine.md` § Step-by-step debug.

### "Splash never dismisses on session entry"

Open browser dev console. WS messages of type `pane_capture` with
non-empty `lines` should arrive within ~200 ms of subscribe. The
synthesized fallback ensures at least one frame fires; if it doesn't,
check daemon log for `pane_capture` errors.

### "No new lines arriving in `output.log`"

Pipe is broken:

```sh
tmux ls | grep cs-<id>             # confirm tmux session exists
tmux list-panes -t cs-<id>          # confirm pane
datawatch sessions repipe <id>      # manually re-establish the pipe
```

### "Session shows Complete but I'm still working in it"

Grep for the marker that fired the transition:

```sh
grep -n DATAWATCH_COMPLETE ~/.datawatch/sessions/<id>/output.log
```

If the marker fired legitimately, the session IS done from the
daemon's perspective — start a new one.

### "Two sessions both think they own the same tmux pane"

```sh
datawatch sessions list-orphans       # tmux panes with no session record
tmux ls | grep cs-                     # tmux sessions
```

Reconcile by killing the orphan: `tmux kill-session -t cs-<orphan-id>`.

## What a session is told about datawatch

Every session starts with a short platform context: what datawatch is, how its sessions, Automata and channels fit together, and where to look for help. It is delivered in one or both of two ways, depending on the backend:

- **Local file (claude-code).** datawatch writes the text into an **untracked `CLAUDE.local.md`** file in the session's project directory — **not** into `CLAUDE.md` or `AGENT.md`, which it never edits for the platform context. In a git repository the filename is added to the repository's `info/exclude` list, a per-clone ignore list that is itself not tracked, so the write never dirties `git status` and the file can never reach a commit. The marked block is kept up to date, and anything you wrote outside the block is left alone. If the project already tracks its own `CLAUDE.local.md`, datawatch refuses to write into it and that session gets the text as its **first prompt** instead.
- **First prompt (every other backend).** The text is placed at the start of the session's first prompt. This covers pi-prompt, aider, gemini, goose, goose-prompt, ollama, opencode, opencode-acp, opencode-prompt, openwebui, pi, shell and subprocess.

`platform_context_status` (MCP) shows, for one session, whether it is enabled, any project override, the text version and which delivery the session's backend uses (`rules_file`, `first_prompt` or `rules_file_and_first_prompt`).

**Turning it off.**

- Globally: set `platform_context.enabled: false` in the config, use the **Platform context** card in Settings, or send `configure platform_context enabled off` on a comm channel.
- Per project: set `platform_context_enabled: false` (or `true` to keep it on when the global value is off) in that project's policy. The project value wins over the global one.
- To add your own text instead, set `platform_context.note`.

A change applies to sessions started afterwards; a running session keeps what it already received.

**Where it is re-delivered.** When a session's conversation is compacted or cleared, the text would normally be lost. For **claude-code** datawatch installs a SessionStart hook (matching `compact` and `clear`) that prints the text again, so the session gets it back. **No other backend can be re-delivered after compaction**: the first-prompt text is sent once and is not repeated. That covers pi, pi-prompt, aider, gemini, goose, goose-prompt, ollama, opencode, opencode-acp, opencode-prompt, openwebui, shell and subprocess sessions. If one of these backends compacts a long session, restart the session or re-send what it needs.

## Common pitfalls
- **Editing `state.json` by hand.** Race-prone. Use the API.
- **Confusing `last_channel_event_at` with `updated_at`.** UpdatedAt
  is bumped by daemon-internal housekeeping (rate-limit timer,
  reconcile, etc.). LCE is the real activity signal.
- **Spawning without a profile.** Default LLM + workspace are
  fine for chat sessions, but for long-running work a Project Profile
  saves repeated config and gives the LLM cleaner context.
- **Killing a session while reading its output.** Safe — kill closes
  the pipe and marks state Killed; the log file stays for inspection.

## Live Task Tree + Status Tab Dashboard

The **Status** sub-tab now shows a live task tree populated from structured
telemetry. It updates in real-time via WebSocket `hook_update` events — no
manual refresh needed.

**Session types detected automatically:**

| Type | Source | Notes |
|------|--------|-------|
| `automata` | Sprint `prd_id` in telemetry | Links to Automata detail |
| `cc` | TodoWrite hook events | Task IDs start with `todo-` |
| `test-runner` | `tests` in telemetry | Pass/fail/skip counts |
| `generic` | Fallback | Shows raw task list |

**On-demand guardrail invocation** from the Status tab: use the
Commands dropdown → Guardrails group to run `sast-scan`, `secrets-scan`,
or `deps-scan` against the session's project directory. The verdict is
appended to the session's telemetry immediately.

```sh
# Via CLI
datawatch session guardrail <session-id> sast-scan

# Via REST
curl -X POST https://localhost:8443/api/sessions/<id>/guardrail \
     -H 'Authorization: Bearer TOKEN' \
     -d '{"name":"sast-scan"}'
```

**Sprint ancestry breadcrumb** — when `telemetry.sprint.prd_id` is
present, the task tree card shows a clickable breadcrumb linking to the
Automata detail view.

**Parent session link** — if `telemetry.parent_session_id` is set, a
link appears at the top of the Status pane to navigate to the spawning
session.

**Deep-link from Automata detail**: each story's worker session row now
has a "● Status" button that navigates directly to that session's Status
sub-tab.

## Linked references

- Channel state engine: [`channel-state-engine.md`](channel-state-engine.md)
- Profiles: [`profiles.md`](profiles.md)
- Architecture: `../architecture-overview.md`
- Guardrails: [`guardrail-library.md`](guardrail-library.md)
- See also: `daemon-operations.md` for restart + log management

## Screenshots

![Sessions list with its toolbar](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/sessions-filter.png)

![New-session wizard](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/sessions-new-wizard.png)

![Session detail — Tmux tab](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/session-detail-tmux.png)

Note: the Tmux tab is a full-height page. The terminal pane fills the space between the header and the keyboard-aware bottom of the screen, and the saved-commands row (with the tmux shortcut keys) and the “Send command or input…” input row sit flush at that bottom — there is no empty band below them. Resizing the window or zooming the browser re-fits the terminal pane without a reload.

![Session detail — Status tab (hook board)](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/session-detail-status.png)

![Session detail — Stats tab](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/session-detail-stats.png)

<!-- Screenshots still needed: Channel tab bubble feed, loading splash, stale-comms amber dot -->

---

## See also

- [datawatch-definitions](../datawatch-definitions.md)
- [howto/channel-state-engine](channel-state-engine.md)
- [howto/chat-and-llm-quickstart](chat-and-llm-quickstart.md)
- [howto/llm-registry](llm-registry.md)
- [howto/compute-nodes](compute-nodes.md)
- [howto/comm-channels](comm-channels.md)
- [howto/mcp-tools](mcp-tools.md)
- [architecture-overview](../architecture-overview.md)
- [api/sessions](../api/sessions.md)

## Letting a filter type into a session

Filters that type (`send_input`, `schedule`) are off until you turn them on, and
they never answer a permission or confirmation prompt.

1. Create it on purpose. It is saved turned off.
   - Web: **Settings → Output Filters → + Add Filter**, then confirm.
   - CLI: `datawatch filter add "waiting for the next batch" --action send_input --value "continue" --types-input`
   - REST: `POST /api/filters` with `allow_input: true`.
2. Turn the filter on in the list, or `datawatch filter toggle <id> --enable`.
3. Turn on the daemon switch: **Settings → Sessions → Let output filters type
   into sessions**, or `datawatch config set session.input_filters_enabled true`.

Each line it types starts with `[datawatch filter <id> typed this, not the
operator]`. To stop it, use `filter disable <id>` in chat, or turn the switch off;
what it had queued is then cancelled instead of typed. Full rules:
[Output filters that type into sessions](../datawatch-definitions.md#output-filters-that-type-into-sessions).

## Unsent text: when datawatch holds a message

Before datawatch, or another session, types into a terminal session, the agent's
input box must be **known to be empty**. If it holds text that has not been sent,
or datawatch cannot tell, nothing is typed. A person is never held: typing in your
own terminal or the web terminal, and messages you send from the web input, chat or
`datawatch session send` in your own shell, go through as before.

**Which sends are checked:** scheduled commands, output-filter input, automation
messages and nudges, task delivery, question answers, supervisor wake-ups,
exit-hook, subscription and rate-limit resume lines, the MCP server retry, the MCP
tools `send_input`, `send_saved_command` and `reply_to_parent`, discussion pushes,
request reminders and typed requests, and `datawatch session send` run inside a
datawatch session. The answer to a start-up dialog, which has no input box, is
not checked.

| Agent | Can datawatch tell? |
|---|---|
| `claude-code` | Yes, from the input box on screen. A bare cursor is empty. A dim suggestion is empty. datawatch starts Claude Code with `NO_COLOR=1`, which removes the dimming, so there only the CLI's own placeholders (`Try "…"` examples and the queued-message hints) count as empty. Any other grey suggestion looks exactly like typed text and **holds** the message. datawatch therefore starts its Claude Code sessions with `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false`, which stops Claude writing free-text suggestions there. It is set for that command only, so a `claude` you start yourself is unchanged, and a session already running when you upgrade keeps its old setting until it is restarted. |
| `pi` | Yes, from the input box on screen: empty is the cursor alone. |
| `pi-prompt` and other `-prompt` adapters, one-command sessions | No input box: always held. |
| Every other agent (`shell`, `opencode`, `goose`, `aider`, `gemini`, `ollama`, …) in a terminal | Cannot tell: always held. The one exception is a new one-time shell's own command ([below](#one-time-shells)). |
| Chat-mode sessions and agents fed over their own API | Nothing is typed into a terminal, so nothing is checked. |

datawatch also holds when no input box is on screen (a menu, a dialog, shell mode
`!`, an unrecognised screen) or the screen cannot be read.

**What happens to a held message.** It is a pending schedule with the state
`waiting_input_box` and the reason in `last_error`, listed by `schedule list`, the
MCP `schedule_list` tool, `GET /api/schedules`, the chat `schedule list` command
(which words it `last held (reason)`) and the web schedule list. A message sent once (not already a schedule) becomes one; the
same text waiting for the same session is kept only once, and a later message waits
behind it. datawatch tries every few seconds, types it once when the box is free,
keeps it across a restart, and raises one warn alert for each wait. The sender is
told: MCP tools answer that the message is held, `POST /api/sessions/send` answers
`202` with `held` and `schedule_id`, and the command line prints it. Cancel it with
the schedule commands. It also ends when its session ends. **For an agent datawatch
cannot read, a held message waits until you cancel it**: send the text yourself.

Some lines are not kept, because a later one replaces them: an idle nudge is sent at
a later look (and no stall is counted from a nudge that was never typed), and the
MCP server retry runs again on the next failure report. Supervisor wake-ups,
Automaton decision lines, one-time subscription messages, and request reminders
and typed requests keep their own retry.

### One-time shells

A temporary rule. A **new one-time shell** is the interactive `shell` session a
one-shot start has just opened to run its task: a one-shot spawn schedule, or a
`shell` start with `one_shot`. datawatch types the task there once, as a command:
it runs in a child shell (`bash -c`) and the session ends **complete** on exit 0
and **failed** otherwise. Only the verdict line datawatch adds, which carries a
code for that run, gives it a result: a `DATAWATCH_COMPLETE:` line the command
prints does not. No worker instructions are typed after the command. If the
terminal closes before a verdict, the session ends **failed**, whether that is
noticed at once, by a finaliser run or after a daemon restart; it can read
`stalled` for a short time first. A session you stop through datawatch reads
**killed**.

It is typed only while datawatch can show that nothing else has reached that
shell. Otherwise it is held like any other message, with the reason, and is never
typed from there; the session does not read complete for it. It is held when:

- anything was sent to the session first, through datawatch (a person's or another
  session's send, a scheduled command even if refused, web terminal keys,
  `sendkey`);
- someone attached to its terminal, even if they typed nothing and left;
- the screen shows more than the first prompt, or the recorded output shows
  something typed after it (also when erased or cleared). A window resize only
  redraws the prompt and does not hold it;
- no fresh prompt appears within the task delivery window
  (`session.task_delivery_window_seconds`);
- datawatch cannot check: the pane's shell (`$SHELL`) is not `bash`, or datawatch
  runs with `--secure` (it cannot read the output record as it is written);
- datawatch restarted before typing it, or the session was restarted (the
  command is not run again).

Input sent straight to tmux by another program is noticed by what it leaves on
the screen or in the output record. Automaton workers on `shell` are not covered:
their task is instructions, and stays held. A `shell` with a configured
`script_path` gets its task at launch, as before. A one-shot one now ends on its
own verdict only, which carries a code for the run: a `DATAWATCH_COMPLETE:` line
the script prints does not end it, and a terminal that closes without the
verdict leaves it **failed** ([runs that need proof](#runs-that-need-proof)).

**What a start schedule shows.** A spawn or new-session schedule with no further
fire reads `started`, not `done`, with the session it started and that session's
result (`started_session_id`, `started_session_state`, `started_session_note`).
This is on `GET /api/schedules` and `GET /api/schedule` (`?state=started` lists
them; `?state=done` no longer does), the web schedule list and
`datawatch schedule list` (with the daemon down the result is not read). A
recurring one stays `pending` and names its last session the same way, also in
the chat and MCP lists, which list only pending and failed schedules. A note says
when the command was not run. For other terminal tools a session can still read
`complete` after its held task was never typed; the schedule line then says so.

**What stops on upgrade.** These were typed before and now are held:

- A command scheduled into a `shell` session that is already open, including one
  a start has only just opened without a task, is never typed. It stays pending
  with the reason and an alert until you cancel it or its session ends.
- A one-time `shell` command runs only as described above. A spawn with
  `subprocess: true` runs the command without a terminal and still runs.
- Commands scheduled into any other terminal session that is not `claude-code`
  or `pi` (`opencode`, `goose`, `aider`, `gemini`, `ollama`, …) are held the
  same way, as the table says. Chat mode, and agents fed over their own API,
  are not checked.
- A Claude Code session that was already running keeps suggestions on until it
  is restarted. While a grey suggestion that datawatch cannot tell from typed
  text is in its box, scheduled commands and sends from other sessions wait.
  Restarting applies the setting, but ending the session **cancels** the held
  messages and other pending schedules aimed at its ID (with an alert); they do
  not move to the restarted session, so send them again. Schedules aimed at a
  session name are not cancelled.

**A task that waits.** Task delivery waits as long as the box holds text, and does
not end the session. While an Automaton worker's task waits like this, also across
a restart, the worker is not nudged, and the start check and idle stops leave it
alone; their clocks start again once the task is typed. Attempt limits you have
set (`autonomous.task_max_attempt_seconds`, `autonomous.task_no_progress_seconds`)
still apply. A task whose screen shows no input box at all is handled as before:
delivery gives up and ends the session.

**A one-shot worker that has said it is finished** is held nothing. A new message
to it is refused with that reason, also when an earlier one is already waiting. A
message that was waiting is not typed into it. If datawatch tries it before the
session has ended, its schedule fails with that reason; otherwise it ends with
the session, like any other pending schedule.

If other text appears in the box while datawatch is typing, Enter is not pressed:
nothing is submitted, the text stays in the box, and the send is reported as failed.
A key pressed in the instant between that last look and Enter cannot be seen.

