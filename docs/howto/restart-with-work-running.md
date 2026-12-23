# Restart with work running

When the daemon restarts, two settings decide what happens to Automata:

- `autonomous.restart_policy` covers Automata with tasks running.
- `autonomous.planning_restart_policy` covers an Automaton that is still in
  planning, meaning its decompose is still running.

Beyond those two, there is no setting to choose: a task that was **verifying**,
the guardrail **judgment** on a finished Automaton, and the **verification or
final gate script** are all picked back up by the restarted daemon instead of
being redone. See [Verifying, judging, and verification scripts](#verifying-judging-and-verification-scripts)
below.

This page covers the planning setting. For running tasks, see
[operations.md](../operations.md) (restart policy values).

## Current status

At boot the daemon decides what to do with each Automaton in planning from the
planner session it recorded and what that session left behind:

- the planner session is still alive → a reader is attached to it and its
  output file, and when the planner writes its plan the decompose completes as
  if the restart had not happened. The reader waits as long as the planner had
  (`autonomous.planning_timeout_seconds`);
- the planner ended and left a complete plan → that plan goes on through the
  planning run at boot. This also covers a plan the daemon had already read when
  it stopped: it is recovered from the copy under the data folder, so a round
  that finished is not run again;
- nothing usable survives → planning is started again, as often as restarts
  interrupt it. A half-written plan file is removed first.

A recovered or re-attached plan goes through the same checks as any other. When
a check asks for another planner round (the plan lint in `enforce` mode, or a
plan check with retry budget left), that round runs, with the findings in its
prompt. One case differs: a re-attached or recovered plan that cannot be parsed
records a content failure and returns the Automaton to `draft`.

Only the finished round of the interrupted run is recovered from the data
folder. A copy that an earlier run or an earlier version left there is not used;
that run is planned again. A round that datawatch 9.187.42 had already read is
planned again too.

**Only the current run saves a plan.** A plan is saved only by the latest
planning run of an Automaton, and only while the Automaton is in `planning`.
Cancel ends the planner session, which frees its slot, and starts no other.
Reject, reset and delete do not stop a planner that is already running:
it runs until it ends, and the daemon saves nothing from that run. The same
holds for the earlier of two plan runs; whoever asked for it gets an error that
says the planning run ended. A restarted round that waits for the operator pause
ends when the Automaton is cancelled, rejected, reset or deleted, and plans
nothing after the resume.

One limit: a planner session writes its answer to a file in the project folder
that is named after the exact request. A later run that sends the identical
request (an unchanged spec and prompt) in the same folder can take the answer an
earlier planner wrote there. After changing the spec the file name differs. To
be sure of a fresh answer without changing the spec, wait for the old planner
session to end, or end it, before planning again. Cancel ends it for you.

A further planner round that a restart carries on, including the replacement of
a re-attached planner that ended without a plan, is a start the engine makes: it
waits while the operator pause is on and while the automatic capacity blocks
apply.

Restarts no longer use up the automatic planning limit. Repeated restarts can
keep starting planners; no limit reliably stops this. On SIGTERM/SIGINT, a
launch refused by the stop is not booked as a planning failure and does not save
a plan the checks refused.

**The plan review.** With `autonomous.plan_review_mode` on, the plan is saved
with a review verdict marked `pending`. Approval is refused until the review
finishes, in every mode; as before, an unavailable reviewer does not block
approval. A restart that interrupts the review runs it again; the
planner does not run again. A review result is saved only for the plan it
was started for: if the Automaton is reset or deleted, or planned again, while
a review is still running, that review's result is dropped and logged, and the
new plan keeps its own `pending` review.

These rules are for planner sessions (Claude and pi). Planning on a direct model
backend is a request held inside the daemon and is not an approved way to plan.

## The three values

| Value | What the name says |
|-------|-----------------------------------------------------------|
| `reattach` (default) | Keeps planning running across the restart. |
| `restart` | Restarts planning after the restart. |
| `draft` | Resets the Automaton to draft. |

**As built, all three values behave as `reattach`.** The boot path reads the
setting only to name it in the recorded decision. Whether `restart` and `draft`
should act again, or be removed, is held for an operator decision.

An unset or unrecognised value reads as `reattach`. The write paths (REST, CLI,
MCP, comm channel and the PWA Settings select) refuse any value other than the
three above, and name the valid values in the refusal.

## How to set it

| Method | How |
|--------|-----|
| **YAML** | In `~/.datawatch/config.yaml`, under `autonomous:`, set `planning_restart_policy: reattach` (or `restart` or `draft`). |
| **CLI** | `datawatch autonomous config-set '{"planning_restart_policy":"restart"}'` |
| **Web UI** | PWA Settings, **Automata** tab, *Autonomous Automata planning* card — the **Planning restart policy** select with the three values `reattach`, `restart`, `draft`. Its localized help text (the `settings_planning_restart_policy*` keys in `internal/server/web/locales/*.json`) describes the values and links here. |
| **REST API** | `PUT /api/config` with `{"autonomous.planning_restart_policy": "draft"}` |
| **MCP** | `autonomous_config_set` with `planning_restart_policy` set to `reattach`, `restart` or `draft`. |
| **Comm channel** | `configure autonomous.planning_restart_policy=restart` |

The value is saved at once; the boot path reads it at the next restart, as
described under [Current status](#current-status).

## Choosing a value

Leave it at `reattach`. The other two values change nothing today (see above).

## Reading the recorded decision

Every planning outcome the daemon takes at boot — the automatic planning
restart included — is one entry in the loop status' `boot_resume` array, in
the order the boot-resume scan took them:

- `prd_id` — the Automaton's id;
- `outcome` — `planning_reattached` for a reader attached to a live planner,
  `planning_restarted` for planning started again, `planning_ingested` for a
  plan recovered from the planner's output, `backoff_restored` for a usage
  back-off flag read back from disk (no `prd_id`; see
  [Across a daemon restart](automata-capacity.md#across-a-daemon-restart));
- `reason` — what the planner session left behind, the policy value for a
  restarted run, and how many live planner sessions with no reader were ended;
- `at` — when the daemon took it.

When an Automaton's backend is backed off at boot, its entry's `reason` ends
with a sentence saying new session starts for that backend wait in the capacity
queue and live sessions are left alone.

The array is empty until the daemon has restarted with a planning Automaton
in flight, and it lives for the life of the daemon process that booted; the
durable copy is the daemon log line
(`[autonomous] boot-resume: prd=<id> was planning on restart: <reason>
(action=<action>)`).

| Method | How |
|--------|-----|
| **REST API** | `GET /api/autonomous/status` — the `boot_resume` array in the body. |
| **MCP** | `autonomous_loop_status` — the `boot_resume` array. |
| **CLI** | `datawatch autonomous status` — JSON, the `boot_resume` array. |

An entry for the automatic restart looks like:

```json
{
  "prd_id": "a1b2c3d4",
  "outcome": "planning_restarted",
  "age_seconds": 0,
  "reason": "the planner session is gone, so the Automaton stays in planning and the decompose is started again; policy=reattach; the Automaton stays in planning and the decompose is started again. No live planner session was left without a reader.",
  "at": "2026-11-09T06:12:41Z"
}
```

## Verifying, judging, and verification scripts

These three cases have no setting: the restarted daemon always picks them back
up, one step at a time.

**A task still verifying on a live verifier session.** The task keeps its
worker session and its worker result. If the verifier session itself survived
the restart and its agent had started, the daemon re-attaches to it — a new waiter reads the session and
its verdict file, and the verdict that lands completes or fails the task. The
verifier is not started a second time, the worker is not reset, and no retry
is counted. If that waiter gets no readable verdict, within
`autonomous.verification_timeout_seconds` of the restart, the task can go back
to `pending` and the worker can run again. A verdict left by a verifier that
ended while the daemon was down, written since the task's current run started,
is used again; the project does not need to ignore `.verify-output-*.json`.
If the project's files changed in between, the verifier can instead be asked
under a different result file name: it runs a second time and the second
verdict decides. The worker is not run again and no retry is counted.

**A worker that finished while the daemon was down** is not run again. Its task
goes to its checks when its output holds its completion line, also when a
`pi-prompt` worker left its shell open, or when its terminal is gone and it had
[shown it was done](sessions-deep-dive.md#a-session-whose-terminal-is-lost),
for example with its finish signal. Neither completes the task by itself.

Only when nothing usable survives (no live session, no verdict on disk) does
the daemon fall back to the old behaviour: a finished worker is re-verified
once, and a task with no worker result is reset to `pending`, unless a
[restart cut its worker off](#a-worker-a-restart-cut-off) or its
[terminal was lost](#a-worker-whose-terminal-was-lost).

**A guardrail judgment in flight** — for example the completion guardrail
judging a finished Automaton — resumes the same way: re-attach to the live
judgment session, or read the verdict it left, or re-judge once. A judgment
is never run twice for the same decision.

**The verification or final gate script.** It is no longer a child of the
daemon process: it runs detached, and its run (process, start time, output,
exit code, whether the result was delivered) is kept in a durable run record.
At boot the daemon does not re-run it:

- the recorded process is still running → the daemon waits on it and takes
  its result when it ends;
- the process ended while the daemon was down and its exit code is in the
  record, not yet delivered → the result is used once, as the script result;
- the record is missing or stale (or an earlier attempt of the same script
  left an undelivered run) → the script runs from the start, exactly once;
  an undelivered, unfinished run left behind is retired first, so its
  verdict is never consumed.

The script's timeout is enforced from its recorded start time, so a script
that outlives the daemon still ends on time even across the restart.

**A final gate survives a stop of the daemon.** The final gate (the script or
command that runs the whole verification at the end of an Automaton) keeps its
own run record, one per check and project directory, in the same run root as
the verification scripts. A final gate task that was running when the daemon
went down is not failed and does not use a retry: at boot it is put back to
`pending` with no failure, and its gate run re-attaches to the record — it waits
on a live gate, or takes a finished result once. A daemon that is only stopping
never turns a gate into a failure: the gate keeps running and the next attempt
picks it up.

The gate runs in its own session, so it is not a child of the daemon. On start
the daemon looks for the record of the same check in the same project and
re-attaches to the live gate by the saved process id and start time, or, when
the gate ended while the daemon was down, reads the gate's result file once. It
starts a new run only when no usable record is left.

The shipped systemd unit (`install/systemd/datawatch.service`) sets
`KillMode=process`, so a `systemctl stop` or `restart` ends only the daemon and
leaves the gate (and any verifier) running in the unit's control group. If you
run your own unit file, add the same line, or the service manager ends the gate
with the daemon.

**One retry for a gate killed by a signal after a restart.** If a final gate is
still killed by a signal and the daemon started less than five minutes before
the kill, the Automaton reruns the gate once. This retry is outside the task's
retry budget and counts no attempt; the task records that it was used
(`gate_restart_retry_used`), the decision log names the daemon restart as the
cause, and the gate report notes the retry. A second signal kill, a kill more
than five minutes after the daemon started, a timeout and a nonzero exit code
are real failures and go through the normal failure path.

A run is only waited on while its process is genuinely the script: the daemon
checks the process table for the same start time as the record. If that start
time cannot be read, or is implausibly large, the process is not trusted and
the run is handled as one whose process is gone (never as a live one), so a
recycled process id is not mistaken for the script.

The checks that follow a verdict survive a restart too. The verdict is saved
before the first of them starts, the task is not stored as `completed` until
the last has finished, and after a restart only the unfinished ones run (see
[A task still verifying at restart](autonomous-recovery.md#a-task-still-verifying-at-restart)).
Two checks compare with a picture taken before the work: the read-only check
(the project tree) and the quality gate (the test baseline). Both are saved on
the task before its worker is launched (`pre_work` in the raw JSON). After a
restart the read-only check still compares with the saved tree, and a task the
restart interrupted keeps its saved baseline until it completes or you reset
it, so its own work is never part of what it is compared with. A task launched
by an older daemon has no saved picture.

Test results held only in memory are lost at a restart, so the command runs again
and datawatch says so: a cut-off gate run on the task's history, a task
folder's baseline on the task's history, and the run baseline (taken in the
Automaton's own folder when its run starts or resumes) in the Automaton's
Decisions log.

Release check 80 restarts a sandbox daemon in every matrix state, with a clean
stop and with a hard kill, ending what the shipped unit (`KillMode=process`)
ends. No state is skipped. The older
[`restart-matrix-findings.md`](../plans/restart-matrix-findings.md) report,
which has scripts rerun from scratch and a live verifier session not adopted,
describes the daemon as it was when that report was measured.

A verifier or guardrail judge session is taken over only if its agent had
started. A hard kill while one is starting leaves a session with no agent in
it: the new daemon ends it and starts a new one.

A task with a stated reason for having no verification script whose worker
changed nothing is judged by the AI verifier, told to read the project. It is
told when this was not the first worker: a replacement worker can find the
earlier worker's files already there and change nothing. The daemon records
each worker launch on the task before it starts it (`worker_launches` in the
raw JSON). A launch an older daemon was cut off in is not recorded.

The read-only report is `GET /api/autonomous/restart-interruptions` (also the `restart_interruptions` MCP tool, `datawatch autonomous restart-interruptions`, and the chat verb `autonomous restart-interruptions`): the same lists it names in the refusal, plus `needs_force`, which is set while any of them is in flight. A non-forced restart is refused while `needs_force` is set, and every refusal below reuses the report as is.

## A worker a restart cut off

A restart cuts an Automaton worker off in two ways: datawatch finds its terminal
gone when it starts, or datawatch ended the worker itself when it stopped
(`session.kill_sessions_on_exit`). Running such a task again could do an action
twice, so datawatch first settles it from its own records: when it typed the
task, the worker's finish signal, result and output, and its commit. A daemon
that is stopping books nothing about the worker it ends; the next start decides.
This also holds for a paused Automaton, whose worker is settled when it runs
again, and for a later attempt of a task whose earlier attempt committed.

| What the records say | What datawatch does |
|---|---|
| **It finished**: the worker had [shown it was done](sessions-deep-dive.md#a-session-whose-terminal-is-lost), or its output holds its completion line | The task goes to its checks and is marked done when they pass. The worker is not run again. |
| **It did not happen**: datawatch had not begun to type the task into the worker | The task is run again as a fresh run that is told so. The Automaton's decision history records it and one alert, **Automaton task run again: its worker was cut off before it did anything**, says why. |
| **The records cannot say** (anything else; a commit alone does not show the work finished) | The task pauses (`review_needed`, failure source `restart-cut-off-hold`). One alert, **Automaton task paused: its worker lost its terminal**, says what was recorded. With [`autonomous.questions.enabled`](decision-queue.md) on, one question is raised at once with the same facts and the three actions below. |

A task datawatch types into a Claude Code worker and has not seen arrive is never
counted done, also with the completion auto-commit on: a completion line or a
commit does not stand in for it, and only your own word does.

For a paused task you have three actions. Read the session's output and the
project's changes, then choose by answering the question, with the buttons on the
task in the web app, or from a command:

```bash
# It already happened: mark it done
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action accept
# Run it again
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action retry
# Cancel it
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action cancel
```

- **Mark it done** completes the task on your word. datawatch runs none of the
  [Accept checks](failure-escalation.md#what-accept-checks), commits nothing for
  it and does not run it again. Only you can do it: the same `accept` from a
  session still needs the checks. Your answer to the question counts as yours
  from the web app, from chat and from
  `datawatch question answer <question-id> --option accept`. Run inside a
  session, or sent for a session or peer, that answer is theirs and needs the
  checks.
- **Run it again** starts a fresh worker whose prompt says what was cut off and
  what was recorded. It can repeat what the earlier worker did.
- **Cancel** ends the task; tasks that depend on it do not run.

With the question channel off there is no question; the alert names the three
actions. The other surfaces are listed under
[the operator actions](failure-escalation.md#the-operator-actions).

## A worker whose terminal was lost

An Automaton task whose worker lost its terminal while datawatch was running,
before it showed it was done, is paused. Nothing shows what the worker had
already done, so the task is not verified, not completed and not run again. Its
status is `review_needed`, and one alert, **Automaton task paused: its worker
lost its terminal**, names the Automaton, the task and the session. Read the
session's output and the project's changes, then decide:

```bash
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action retry
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action cancel
```

`retry` runs the task again, which can repeat what the lost worker did. The
other surfaces are listed under
[the operator actions](failure-escalation.md#the-operator-actions).

Two cases are not paused:

- **The worker had shown it was done** before the terminal went: the task goes
  to its checks and the worker is not run again.
- **datawatch had not begun to type the task** into the worker: nothing was
  done, so the task is run again as a failed launch, within its retry budget.
  The task's error says that it is run again and why.

## Waiting for running final gates

A final gate can run for many minutes. A graceful restart or stop therefore
waits for the gates running at that moment before the daemon exits.

- **What is waited for.** The final gate checks running now. The interruption
  report lists them as `running_gates` (check, Automaton, task, process id) and
  `running_gate_count`; both are always present, the list empty when none.
- **How long.** Up to `autonomous.gate_drain_minutes` (default `10`; `0` = do
  not wait; a negative value is refused). The daemon polls until the last gate
  ends, and holds new gates back while it waits.
- **When the wait runs out.** The daemon exits anyway. Nothing is signalled or
  killed: the unfinished gates keep running and re-attach at the next start
  (see [Verifying, judging, and verification scripts](#verifying-judging-and-verification-scripts)).
  The log line gives how many gates it waited for and how many were still
  running.
- **What a restart interrupted.** The restart refusal that the CLI
  (`datawatch restart`) prints, and the report from
  `datawatch autonomous restart-interruptions`, list the running gates under
  "running gates". A gate still running when the wait ends is left running and
  is re-attached at the next start.
- **The REST answer.** `POST /api/restart` returns `gates_waited` (gates this
  restart waits for) and `gates_interrupted` (gates left running at once because
  the wait is off).
- **Setting it.** YAML `autonomous.gate_drain_minutes`; CLI
  `datawatch autonomous config-set '{"gate_drain_minutes":20}'`; REST
  `PUT /api/config` with `{"autonomous.gate_drain_minutes": 20}`; MCP
  `autonomous_config_set`; comm channel `configure autonomous.gate_drain_minutes=20`;
  and the PWA Settings **Automata** tab daemon task settings.

The wait is separate from `autonomous.restart_policy`, which decides when a
restart starts; this wait happens just before exit.

## Forcing a restart past running work

A restart that would interrupt running Automata work is refused unless it is
forced. The refusal names what would be interrupted: the planning Automata,
the verifying tasks, the running judges, the running tasks, the running final
gates and the live sessions, with their ids and the restart policy in force. Nothing is stopped.

| Surface | Refused without force | Force |
|---------|-----------------------|-------|
| CLI | `datawatch restart` prints the report and exits non-zero | `datawatch restart --force` |
| REST | `POST /api/restart` answers 409 with the report | `POST /api/restart?force=true` or `{"force": true}` |
| MCP | `restart_daemon` returns an error result carrying the report | `restart_daemon` with `force=true` |
| Messaging channels | `restart` replies with the report | `restart force` |
| Web UI | The Restart button (Settings → About) sends `POST /api/restart` without force, so it reports the refusal as a failed restart | No force option; restart from a surface that can force instead |

When nothing that would be interrupted is running, every surface restarts as it
did before, with no force needed. The restart policy (`autonomous.restart_policy`)
still applies to a forced restart.

## Checking the value

`GET /api/config` returns the stored value as `planning_restart_policy` in the
`autonomous` block. The `datawatch autonomous config-get` command reads the
autonomous manager config and does not show this key.
