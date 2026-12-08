---
docs:
  index: true
  topics: [autonomous, automata, automation, events, event log, supervisor watch, lane fill, infrastructure retries, checks, cleanup, safe to delete, repo ci watch, error, next action, quiet, header scope, project filter, plan filter]
---

# Automata Events

The **Events** tab is a sub-tab of the Automata view (after Projects,
Automation and Automata). It is one newest-first stream of what the daemon
watches and does for you: supervisor watch findings, lane fill decisions,
infrastructure retries, Automata check findings, the safe-to-delete and
cleanup state, the repo CI watch, and the errors the daemon recorded along
the way. The rows reflect the state the daemon holds when you read it —
the findings that are still open, the task that is still held, the latest
cleanup report — not a replay of past alerts.

## Event kinds

| Kind | What you see | Severity |
|------|-------------|----------|
| **watch** | One row per supervisor watch finding (open findings; a resolved finding is a quiet row) and the repo CI watch: a quiet "Repo CI watch is off" row that says how to turn it on, an "has not polled yet" row, or one warn row per failing or pending CI run with its run link | info; **warn** when an alert was raised or a CI run is failing/pending |
| **decision** | The recent lane fill planner decisions: start Automaton, decompose, decompose ahead, report merge, blocked, idle. A blocked decision is warn; an idle lane is a quiet row; a decision that ran with an error is an error row with the error as its detail | info; **warn** blocked; **error** on a decision error |
| **retry** | One row per task that was retried or is held after an infrastructure failure. A retried row says which failure class, attempt *n* of *m*, and when the next retry is due; a held row says how many retries were spent and what to do | info; **warn** when the task is held |
| **check** | The findings the Automata checks recorded, newest first; the reason names the check that wrote it | info |
| **cleanup** | One row per branch in the safe-to-delete report (safe rows; held rows, warn when the worktree has uncommitted changes) plus one cleanup status row covering both cleanup passes and the disk readings | info; **warn** held-for-dirty or disk alert; **error** when a pass recorded a failure |
| **alert** | Part of the kind vocabulary, reserved for daemon alerts; today the feeds report an alert as the **warn** severity of their own row rather than a separate alert row. The one exception is an expired operator hold: one warn alert row, "Hold expired: <title> is ready to review" (see [Put an Automaton on hold](automaton-hold.md#when-the-look-again-time-passes)) | **warn** for an expired hold |
| **error** | The raw errors the daemon recorded — from its error records and from the failure reasons on failed tasks — classified into what happened, why it matters and what to do next. A reviewed outcome ("content" failure) is a judgment, not an error, and does not appear here | **error**, or quiet **info** when harmless |

### Session event kinds (for subscriptions)

These four are lifecycle event kinds you can
[subscribe to](automaton-lifecycle-subscriptions.md#session-events). They are
not rows of this stream. Nothing raises them yet.

| Kind | Meaning |
|------|---------|
| `session.started` | A session started |
| `session.state_changed` | A session moved to a different state |
| `session.finish_signalled` | A session's worker signalled that it finished; the session has not ended yet |
| `session.ended` | A session ended |

Only a subscription that names the level `session` or one of these kinds
receives them. A subscription with an empty or other filter never does.

## Reading the stream

- Each row shows the time, the event kind, the project, and the owner: an
  **Automation** (the parent) and/or an **Automaton** (the child).
- Click a row to expand its detail, reason and next action.
- A **quiet** entry is a routine notice shown as one muted line with its
  reason. It needs no action.
- An **error** entry is shown as an alert with what happened, the reason,
  and a **Next action** button that opens the tab where you fix it
  (the Automaton's tab, or the Automation's tab when the event belongs to a
  chain).

### What a quiet entry means

A quiet row is background state, reported so you can see the daemon is
watching — not a problem. The quiet rows you will meet:

- a supervisor watch finding that has **resolved**,
- a lane that went **idle**,
- the **repo CI watch turned off** (the row also says how to turn it on),
- branches that are **safe to delete**,
- **harmless permission errors** — for example the daemon statting a worktree
  that was already removed, or a path the daemon does not need.

### What an error entry means

Each recorded raw error is classified into one of three cases:

| Case | Row | Next action |
|------|-----|-------------|
| **Harmless permission error** — a path the daemon does not need (a removed worktree, a directory it has no business reading) | quiet, info | none — the reason says why it is ignorable |
| **Permission denied** on a path the daemon does need (`permission denied`, `EACCES`, `EPERM`) | error | grant the daemon user access to the path in the error, then retry the step |
| **Any other failure** — including a source that reported failure with no message | error | open the daemon log for the full error, fix its cause, then retry the step |

The one-line summary is capped at 160 characters; the full raw text is in
the daemon log, and the row's reason carries the raw error alongside the
classification. The **Next action** button on an error row jumps to the
tab that owns the event, so you can look at the Automaton or Automation
directly.

## Filtering, searching and paging

**In the PWA**

- **Kind** chips toggle one or more event kinds on and off: no chip picked means every kind shows, several picked means an event matches *any* of the picked kinds, and a second tap on a picked chip removes exactly that one. They are multi-select, like the state chip sets on the Projects pages.
- **Project** narrows the list to one project; *All projects* clears it. While
  a header scope is active, the scope's project is used instead (see
  [the header scope](#the-header-scope-and-the-events-stream), below).
- **Search events** matches text in the summary, detail, project and the
  Automaton/Automation names, case-insensitively.
- **Load more** fetches the next page of older events.

**On a phone**

The Automata sub-tab bar, including **Events**, stays on one line and scrolls
sideways instead of wrapping; the active tab scrolls into view. See
[Automation tab](automation-tab.md) for the phone layout.

### The header scope and the Events stream

The Events sub-tab follows the **scope** you chose with the funnel button in the
header (see [The header scope button](projects-tab.md#the-header-scope-button)).
It is a display rule of the web app only; the REST, CLI and comm reads below
always return every event.

| Scope | What the Events sub-tab shows |
|---|---|
| **All** | Every project's events, narrowed only by the filters above. The **Project** filter works as before |
| A project | Only that project's events. The web app sends the project as the `project=` filter, so the count, the paging and **Load more** all follow that project. The **Project** filter shows the scope's project selected; while the scope is on, the scope wins over the filter, so clear the scope to look at another project |
| A project and a plan | The project's events, then only the rows that name the plan's Automation or one of its Automata. The daemon has no plan filter, so the page hides the other rows itself |

While a scope is active, the usual **Filtered to \<scope\>** banner with a
**Clear** button sits above the stream. **Clear**, or the **All** row of the
scope window, brings every project back.

**Paging note for a plan scope.** A plan hides most of a full page, so when the
visible rows come back short of a full page and older events remain, the page
reads the next pages by itself and merges them in, up to ten extra pages, so
the plan's rows are not stranded behind **Load more**. If the plan has few
events, the page can show fewer than a full page even though **Load more**
remains; press it to read further back. A project scope does not need this,
because the daemon already pages only that project's rows.

The cost chart entries that the Events stream shows at the top are not tied to
a project, so they are left out while a project or plan scope (or the Project
filter) is on.

**The Inbox follows the scope too.** The **Inbox** badge and its cards show only
the items of the scoped project (and plan); under **All** the badge counts everything
waiting on you to act. The read-only cards (the security failure report, the
supervisor watch findings) render but never count. See [What the Inbox counts](automation-tab.md#what-the-inbox-counts).

**On every other surface**

| Surface | Read | Parameters |
|---------|------|-----------|
| REST | `GET /api/autonomous/event-log` | `kind=` comma list of kinds (an unknown kind is a 400), `project=` exact project, `q=` case-insensitive text, `limit=` 1–200 (default 50), `before=` the previous page's `next_cursor` (a bad cursor is a 400) |
| CLI | `datawatch autonomous event-log` | `--kind` (repeatable or comma list), `--project`, `--q`, `--limit`, `--before`, `--json` for the raw body |
| Comm | `autonomous event-log` | `kind=watch,error`, `project=…`, `q=…`, `limit=` 1–10 (default 10), `before=` the cursor from the previous reply |

The REST body is `{"events": [...], "next_cursor": "...", "total": n}` —
`total` counts every event that matches the filters across all pages, and
`next_cursor` is empty on the last page. Pass that cursor back as `before`
to read the next page.

```
GET /api/autonomous/event-log?kind=error&limit=20
GET /api/autonomous/event-log?kind=watch,retry&project=datawatch&q=lane
datawatch autonomous event-log --kind retry --limit 10
```

## Empty lines on a project's Events page

The **Events** page sub-tab of a project on the Projects sub-tab (not this
stream) also lists short notes about the project. Notes that say only that
something is empty or has never happened, for example an Automaton with no
sessions yet, a plan with no Automata or a project with no plans, are grouped
into one summary line with a count while **Show empty lines and sections** is
off. Tick that checkbox to list them one per line. Notes that report something
real, such as a roll-up that failed to load, are always listed one per line.
The checkbox is remembered in this browser only. See
[The show-empty checkbox](projects-tab.md#the-show-empty-checkbox) for the full
rule.

## The weekly dependency update

A weekly dependency update run that updated something, or needs attention, shows as one `check` row naming the run and a one-line summary such as "2 updated, 1 dropped, 0 skipped". A run with nothing to update writes no row. Only a run that needs attention raises an alert, once per run: a dropped or failed update, a major waiting on a protected paths decision, or a run that could not start. An updated run alerts only while its Automaton waits for you.

## The cards that moved here

These cards now live in the Events stream instead of their own panels on the
Automation tab:

- **Supervisor watch** → `watch` rows
- **Recent decisions** (lane fill) → `decision` rows
- **Infrastructure retries** → `retry` rows
- **Automata checks** → `check` rows
- **Safe to delete** → `cleanup` rows, and the **Automaton safe-to-delete
  report** card under the stream
- **Cleanup status** → the one `cleanup` status row, and the **Automata
  cleanup status** card under the stream (it lists the worktrees the last
  pass skipped, by reason)

The repo CI watch's CI line is a `watch` row now too. Each moved card's
**?** link opens this page.

## Status cards on the Events tab

The Events tab also carries the status that used to sit on the removed
**Setup and policy** sub-tab. Each card stays hidden while it is off, empty or
has never run, so a quiet system shows only the stream:

- **Onboarding report**
- **Supervisor loop**: the recent runs and their escalation counts. It polls
  only while the Events tab is open, and stays hidden until the loop has run.
- **Merge shadow**
- **Release readiness**
- **Model request watch** (see [model-request-progress.md](model-request-progress.md))

A link under the cards opens Settings, where all Automata configuration now
lives: the merge pipeline, the decision records folder, and the usage reading
and extra credit forms (**Settings → General → Automata**).

## Related

- [Supervisor watch](automation-supervisor-watch.md) — the findings behind the `watch` rows
- [Lane fill](automation-lane-fill.md) — the decisions behind the `decision` rows
- [Put an Automaton on hold](automaton-hold.md) — the expired-hold row
- [Infrastructure retry](infrastructure-retry.md) — the holds behind the `retry` rows
- [Automata checks and ship](automata-checks-and-ship.md) — the checks behind the `check` rows
- [Worktree cleanup](automaton-worktree-cleanup.md) — the passes behind the `cleanup` rows
- [Automation tab](automation-tab.md) — where the moved cards used to live
