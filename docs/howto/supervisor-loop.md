---
docs:
  index: true
  topics: [autonomous, automation, supervisor loop, escalation, jobs, runs, settings, eval, models]
exec_steps:
  - tool: supervisor_loop_jobs
    description: Read the supervisor loop's jobs, with each model job's style, backend and model and each job's last outcome
    args: {}
    read_only: true
  - tool: supervisor_loop_runs
    description: Read the newest run records, optionally for one job or one outcome
    args: {}
    read_only: true
---

# Supervisor loop

The **supervisor loop** is the daemon's standing loop that keeps every Automaton
moving, so you do not have to type the next command. Each pass runs a set of
mechanical steps, which make no model call, and three model jobs, which ask a
model one narrow question and check the answer. Every run leaves a run record you
can read. The [Supervisor loop entry](../datawatch-definitions.md#supervisor-loop)
defines each setting.

## What it does

### The mechanical steps (no model)

A pass runs each enabled step once, in this order. A step that fails is recorded
and is not tried again in the same pass.

| Step | What it does |
|---|---|
| `close_finished_records` | Closes the records of Automata that have finished: completed and rejected ones are archived on the next idle pass; a cancelled one is archived once the `autonomous.archive_grace_minutes` grace has passed since its most recent cancel (0 archives it at once; the older `supervisor_loop.archive_cancelled_after_minutes` key is still accepted on every surface but no longer drives this step); and a finished one — completed, rejected or cancelled — whose branch still holds commits that are not on the base branch is kept until you archive it, its work is merged, or its branch is deleted. The branch check is read-only and conservative: when it cannot tell the branch's state it keeps the record, so only a branch that is gone or a branch with nothing ahead of base lets the record go. `autonomous.archive_keep_unmerged` (unset reads `true`) turns that guard off for completed and rejected records only; a cancelled one keeps its guard whatever it says. None of these archives goes through while the Automaton's **landing record** is still `pending` — its branch must have shipped (`landed`), or keep or drop recorded for its landing (see [Automaton worktree cleanup](automaton-worktree-cleanup.md#the-landing-record)). The loop's archives are recorded with the actor `supervisor-loop`; your own archive is unaffected by the grace rules and is recorded with the actor `operator`, but is refused on a `pending` landing like the loop's. |
| `deploy_after_ship` | Runs your deploy step once for each newly shipped release. With no deploy step configured it records "not configured" and does nothing. |
| `retry_failed_infra` | Retries tasks that were held after the infrastructure retries ran out, a failed worker launch included, so such a hold can be lifted within a minute of being set. The retry runs the task the way your own retry does. It happens once for each task: a task that is held again stays for you, also after a daemon restart, until you retry or reset it yourself. |
| `cleanup_sweep` | Runs the cleanup sweep for leftover worktrees and scratch files, and raises the disk alert when it is due. |
| `apply_answers` | Applies the answers you already gave to the held questions that are waiting on them. An answer is never applied twice. |
| `lane_count` | Moves the lane count toward the wanted count, never outside your minimum and maximum. With the maximum at 0 it moves nothing. |
| `start_next_chain_step` | Starts the next Automaton in a chain when the one before it is done. |
| `run_merge_until_conflict` | Runs the merge pipeline, one run per Automaton, over the work the [merge selection rule](landing-record.md#what-datawatch-may-merge) picks, until a merge conflicts or a run does not push (a held or unpushed run is listed as not merged, never counted as merged); keeps the newest conflict for you to see and lists each branch it left out, with why. |

### The merge and deploy steps are held by default

`run_merge_until_conflict` and `deploy_after_ship` start a merge and a deploy, so
two things hold them, in the daemon's own passes and when you run one by hand,
whatever the step's `enabled` setting says:

- the [merge run and deploy run switch](../datawatch-definitions.md#autonomous-merge-deploy-run-enabled),
  `autonomous.merge_deploy_run_enabled`, which is `false` by default;
- the operator pause on the repository.

A hand run of a held job runs nothing and answers with the reason (HTTP 403 for
the switch, 409 for a pause). In a daemon pass the run record is `ok` and its
result starts `held:`. A hold is not a failure: nothing is retried, escalated or
alerted. Refusals are written to the audit log as `merge_deploy_run_refused`:
every hand run, and for daemon passes once each time a hold starts or its reason
changes.

Before you turn the switch on, check what is waiting: the merge step takes every
branch the merge status lists as pending, and the deploy step can deploy the
newest shipped release on its next pass.

### The model jobs

Each model job asks a model for one thing and checks the answer before using it.

| Job | What it asks for | The check |
|---|---|---|
| `draft_spec` | A draft specification, as stories and tasks | The answer must be valid JSON in the decompose shape, every task needs a spec and a files list, and no name may contain a tracker identifier. |
| `classify_ci_failure` | The class of a failed CI run | The answer must be exactly one of `infra`, `flaky_test`, `test_failure`, `build_error`, `lint`, `dependency` or `unknown`. |
| `pick_backend` | Which backend should take a task | The answer must be exactly one of the candidate backends it was given. |

A job runs in one of two **styles**: `oneshot` (a single call, the default) or
`session` (a full session). If you set no backend and model for a job it uses the
decision assistant's configured model. If there is none, the job **escalates to
you at once**; it never falls back to a hosted model on its own.

## Settings and defaults

In the config file the keys sit in the `autonomous.supervisor_loop` block, and each
key is a flat dotted name that keeps the full `supervisor_loop.` prefix, for example
`"supervisor_loop.lane_count.max": 4`. A key without the prefix, such as
`lane_count.max`, is rejected as an unknown setting and the default is used.
Everywhere else they are written `autonomous.supervisor_loop.<key>`. Each one has an entry in
the [definitions](../datawatch-definitions.md#supervisor-loop).

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `true` | Master switch for the whole loop. |
| `<step>.enabled` (for each of the eight steps) | `true` | Turns one mechanical step on or off. |
| `<job>.style` (for each model job) | `oneshot` | `oneshot` or `session`. |
| `<job>.backend` | empty | The backend for the job. Empty uses the decision assistant's. |
| `<job>.model` | empty | The model for the job. Empty uses the decision assistant's. |
| `validator_retries` | `2` | Extra attempts after an answer fails its check. |
| `escalate_after_failures` | `2` | Failed attempts in one run before you are asked. |
| `run_retention` | `500` | How many recent run records are kept. |
| `archive_cancelled_after_minutes` | `60` | The grace, in minutes, before a cancelled Automaton is archived, measured from its most recent cancel. `0` archives it at once. Still accepted on every surface, but the close step reads `autonomous.archive_grace_minutes` (same default, same rules); this key no longer drives the step. |
| `autonomous.archive_keep_unmerged` | `true` | An autonomous-level key the close step reads: `false` lets the step archive a completed or rejected Automaton whose branch holds commits that are not on the base; a cancelled Automaton keeps its guard either way. Unset reads `true`. Set it with `datawatch config set autonomous.archive_keep_unmerged false`. |
| `lane_count.min` | `0` | The lowest lane count the loop may set. |
| `lane_count.max` | `0` | The highest lane count the loop may set. `0` means no bounds, so the lane count step moves nothing. |
| `wake.enabled` | `false` | Turns the event wake on: a listed event starts a pass at once instead of waiting for the scheduled check, which stays as the fallback. Off by default, so nothing changes until you turn it on. |
| `wake.kinds` | the default list | The event kinds that wake the supervisor: a blocked Automaton, a task needing review, a failed task or final gate, every judge verdict, all tasks done or cancelled, an Automaton stuck running, a long capacity wait, a burn guard rung change and a priority stall (a high-priority Automaton waiting past the stall threshold; see [Priority stall wakes the supervisor](automation-supervisor-watch.md#priority-stall-wakes-the-supervisor)). Each must be a kind a subscription can filter on; written comma-separated over the CLI and the comm channel. `datawatch autonomous event-kinds` lists every valid kind and marks the ones in the default list. |
| `wake.coalesce_seconds` | `30` | The quiet window after a wake: events arriving within it fold into the same pass. `0` to `3600`; `0` wakes on every event. |
| `wake.fallback_interval_minutes` | `20` | Minutes between scheduled passes while the wake is on, `1` to `1440`. Events run passes in between; with the wake off the scheduled check runs on every idle tick. Read live. |
| `wake.session` | empty | The designated supervisor session: the full or short id of the one session a wake may type into. Empty designates none, so nothing is typed. See [Which session a wake types into](#which-session-a-wake-types-into). |

## Event wake

By default the supervisor loop runs only on its schedule. Turn on
`wake.enabled` and a listed lifecycle event starts a pass at once instead of
waiting for the next scheduled check. The schedule stays as the fallback, run
every `wake.fallback_interval_minutes`, so a missed event is still caught.

How it behaves:

- Enabling it registers a built-in subscription set named `supervisor-wake`, one
  subscription per kind in `wake.kinds`. Nothing is registered while the wake is
  off, and none of your own stored subscriptions are touched.
- Events arriving within `wake.coalesce_seconds` of each other are folded into
  one pass. Only one pass runs at a time; events that arrive during a pass are
  queued and handled by the next one.
- Each wake runs the loop's mechanical steps at once and, if the
  [designated supervisor session](#which-session-a-wake-types-into) can take input,
  types a line such as `supervisor wake: task.failed automaton=<id> task=<id>` into
  it. Otherwise the pass still runs and the line
  [waits](#when-the-line-cannot-be-typed).
- The registration follows the setting live: switching `wake.enabled` or changing
  the kinds or quiet window takes effect within a few seconds, with no restart.
- The scheduled check is the fallback: while the wake is on it runs a pass every
  `wake.fallback_interval_minutes`, and each scheduled pass is counted in the
  status.
- The wake status shows when an event wake last typed its line and when the last
  scheduled check ran, with a count of each, and how many passes event wakes ran.
  If no wake line has been typed for more than an hour, the status says so. If
  `pass_count` is still rising, events are arriving but no line is being typed:
  check the wake target and the alerts. If it is not, the kinds list may be too
  narrow, or nothing you subscribed to has happened.

### When the line cannot be typed

A wake line counts as delivered only when the send worked.

- **Nothing was typed** (no session is designated, the designated one cannot take
  input, a prompt is on its screen or the screen cannot be read): the line waits.
  datawatch tries again after 30 seconds, then less often, at most every 5
  minutes, and also with the next wake. It types only into the session designated
  at that moment, all waiting lines together, once. A retry does not run the
  supervisor pass again. You get one warning alert for each wait. At most 200
  lines wait; beyond that the oldest is dropped and logged.
- **The send failed in any other way** (the text may be in the session, for
  example when a prompt appeared while it was being typed): it is not typed
  again. You get an error alert that says *review needed* and shows the line.

A wake is saved as soon as it arrives, in `supervisor_wake_memory.json` in the
data folder (encrypted in secure mode), so it survives a change of the wake
settings, including turning the wake off and on, and a daemon restart. A wake
that a restart caught in its quiet window or its pass goes through both again.
A save that fails is logged each time, and what was not saved is lost at a
restart. If the file cannot be loaded at start, datawatch keeps it unchanged as
`supervisor_wake_memory.json.damaged-<time>`, saves to a new file and raises an
error alert; the wakes in the old file are not typed. If it cannot be renamed,
it is left as it is, nothing is saved, and the alert says so.

The wake status keeps two counts apart. `event_count` (with `last_event`) counts
event wakes whose line was typed: a line that waits, for a refused send or
because no session is designated, is counted when a retry types it, and a send
that needs review or a repeat that types nothing is not counted. `pass_count`
counts the supervisor passes that event wakes ran, whether or not a line was
typed; a retry runs no pass. With no session designated, `event_count` stays at
zero while `pass_count` rises.

### Which session a wake types into

Every typed line costs a model turn, so a wake types into one session only: the
one you designate in `wake.session`. A session launched with the supervisor role,
or carrying the `role:supervisor` tag, is **not** a target by that alone (build
and landing sessions use that role too).

```sh
datawatch supervisor-loop wake --session <session-id>   # designate
datawatch supervisor-loop wake --session ''             # designate none
```

On the comm channel: `supervisor wake set session=<id>` (`session=none` clears
it). Supervisor set-up only adds schedules and starts no session, so it
designates nothing; designate your long-lived supervisor session yourself, and
designate again if you replace it with a new session.

The designated session gets a line only while all of these hold:

- it is running or waiting for input;
- its output can be read and does not **end** with a `DATAWATCH_COMPLETE:` line.
  What Claude Code draws on its own below that line does not count (status lines,
  the input box, a slash command it answers itself such as `/effort`, and its
  idle compaction notes); later input, an answer, a tool call or other output
  does;
- the line says something new: the same batch is not typed twice into a session
  within `wake.fallback_interval_minutes`, and `priority_stall` entries are typed
  only when the list of stalled Automata or their blockers has changed since the
  session was last told, however long ago. A stall entry names its blocker.

What was already typed is saved in the same file, so a daemon restart does not
make it new again.

The wake status shows the designated session, the **target** (the session a wake
would type into now, or none) and **why**.

For the whole path (choosing events, subscribing to a peer, extension
registration, MCP resource subscriptions and what a peer forwards), see
[The event-driven supervisor](automaton-event-driven-supervisor.md).

Review before relying on it: the wake is off by default and nothing turns it on
for you. Check that the kinds list matches the states you want a pass for.
After switching it on, cause one of those events and confirm the status shows an
event wake.

Change the settings and read the status on any surface:

| Surface | Settings and status |
|---|---|
| Web UI | **Settings → Automata → Supervisor wake**; the status line sits in the same group. |
| CLI | `datawatch supervisor-loop wake` shows the status; add `--enabled=true`, `--kinds A,B`, `--coalesce-seconds N`, `--fallback-interval-minutes N` or `--session ID` to set. |
| REST API | `GET /api/supervisor-loop/wake` for the status; write the `autonomous.supervisor_loop.wake.*` keys with `PUT /api/config`. |
| MCP | `supervisor_loop_stats` returns a `wake` object; write the keys with `config_set`. |
| Comm channel | `supervisor wake` or `supervisor wake status`; `supervisor wake set key=value ...` to change. |
| YAML | The `"supervisor_loop.wake.*"` keys in the `autonomous.supervisor_loop` block; see `docs/config-reference.yaml`. |

## Access methods

| Method | How |
|---|---|
| YAML | Edit the `autonomous.supervisor_loop` block in your config file; see `docs/config-reference.yaml`. Example: `"supervisor_loop.lane_count.max": 4` (quote the key and keep the `supervisor_loop.` prefix). |
| CLI | `datawatch config set autonomous.supervisor_loop.enabled false`. Read with `datawatch supervisor-loop jobs` and `datawatch supervisor-loop runs`; run one job with `datawatch supervisor-loop run <job>`; show or set the event wake with `datawatch supervisor-loop wake`. |
| Web UI | **Settings → Automata → Supervisor loop** to change settings. The **Supervisor loop** card on the **Setup** sub-tab of the **Automation** view shows the jobs and runs. |
| REST API | `PUT /api/config` with the `autonomous.supervisor_loop.*` key. `GET /api/supervisor-loop/jobs`, `GET /api/supervisor-loop/runs`, `GET /api/supervisor-loop/wake`, `POST /api/supervisor-loop/jobs/<job>/run`, `POST /api/supervisor-loop/eval`. |
| Comm channel | `configure autonomous.supervisor_loop.enabled=false` to change a setting. `supervisor jobs`, `supervisor runs`, `supervisor stats`, `supervisor wake` and `supervisor run job=<job>` to read and run. |

MCP clients use `config_set` for settings and the five `supervisor_loop_*` tools
listed in the [MCP reference](../mcp.md).

## Where to see

| Surface | Where |
|---|---|
| Web UI card | The **Supervisor loop** card on the **Setup** sub-tab of the **Automation** view: jobs (name, style, backend, model, last outcome, escalations) and recent runs. |
| REST runs route | `GET /api/supervisor-loop/runs` (filters `job`, `outcome`, `limit`). The jobs are at `GET /api/supervisor-loop/jobs`. |
| CLI runs command | `datawatch supervisor-loop runs [--job NAME] [--outcome RESULT] [--limit N] [--json]` |
| MCP tool | `supervisor_loop_runs` (and `supervisor_loop_jobs`) |
| Comm verb | `supervisor runs [job=NAME] [outcome=RESULT] [limit=N]` |
| Monitor numbers | The **Supervisor loop** card on the **Monitor** tab; `GET /api/supervisor-loop/stats`; `datawatch supervisor-loop stats`; the MCP tool `supervisor_loop_stats`; `supervisor stats` on the comm channel. Prometheus: `datawatch_supervisor_loop_runs{outcome}`, `datawatch_supervisor_loop_jobs_enabled`, `datawatch_supervisor_loop_last_run_age_seconds`. |

## Reading a run record

A run record shows the job, its style, backend and model, and then:

- **Outcome.** `ok` means the answer passed its check. `validator_failed` means
  every attempt failed its check and the retries ran out. `escalated` means the
  failed attempts reached `escalate_after_failures` and you were asked. `error`
  means the call itself failed, for example no model was reachable or none was set.
- **Validator failures.** The reason each rejected answer failed, such as "tracker
  ID in task name" or "class is not one of ...". The same reason repeating tells
  you what the model keeps getting wrong.
- **Retries.** How many extra attempts the job needed. A job that passes on the
  first try shows none.
- **Escalations.** How many times the job was handed to you.
- **Duration.** How long the run took, in milliseconds. A slow model shows here.

## After a daemon restart

datawatch saves each loop step when it starts and when it ends, and each event
wake run with its finished steps and its queued follow-up.

- A wake run cut off by a restart carries on once the event wake is registered
  again. It skips the steps it had finished.
- A cut-off close finished records, retry failed infrastructure, cleanup sweep or
  lane count step is safe to repeat. It runs again, and the run history says so.
- A cut-off deploy after ship, apply answers, start next chain step or run merge
  until conflict step may already have acted. It is paused: you get an alert, the
  run history says so, and later passes record it as held. A cut-off wake run
  waits too, with its follow-up. Check what the step did, then run it once with
  `datawatch supervisor-loop run <step>`. That ends the pause and the waiting run
  carries on with its next step.
- A cut-off wake line is not typed again. You get an alert.
- A cut-off model job is reported in the run history and is not run again.

## Tuning

- **Change a job's model.** Set `<job>.backend` and `<job>.model`, for example
  `datawatch config set autonomous.supervisor_loop.classify_ci_failure.model <model>`.
  The next run uses it.
- **Change a job's style.** Set `<job>.style` to `session` when a one-shot call is
  too thin for the job, or back to `oneshot` for speed.
- **Change the retry count.** Raise `validator_retries` when a good model fails the
  check now and then, or lower it to stop sooner. Keep `escalate_after_failures`
  at or below the number of attempts (`validator_retries` plus one), or a job will
  run out of retries before it ever asks you.
- **Read the signs.** Many validator failures with one model: try a stronger model
  or the `session` style. Escalations right away with an empty reason: no model is
  set for that job. Long durations with passing runs: try a smaller model.

## Running the eval

The eval compares models on a model job using stored cases, each marked as one
the model should pass or one it should fail. It reports, per model, the cases,
how many passed, the validator failures, retries, median and maximum duration and
escalations. It tells you which model to give each job.

```
datawatch supervisor-loop eval --job classify_ci_failure --model <model-a> --model <model-b>
```

The job is `draft_spec`, `classify_ci_failure` or `pick_backend`. Use `--cases
<dir>` to point at your own cases (a relative directory holding `<job>/*.json`)
and `--format json` for the raw result. The same eval is `POST
/api/supervisor-loop/eval` and the MCP tool `supervisor_loop_eval`. If none of the
models you list can be reached, it fails and names each one; it never invents a
result.
