---
docs:
  index: true
  topics: [autonomous, prd, automation, shipped, completed, migration, release, backfill, counts, dashboard]
exec_params:
  - {name: id, required: true, description: "The Automaton (PRD) or Automation id to act on"}
  - {name: release, required: false, description: "Release the work was merged into, e.g. v1.2.0"}
  - {name: commit, required: true, description: "The merge commit on the default branch (required — it is what makes the record shipped)"}
  - {name: merged_at, required: false, description: "Merge time, RFC 3339 (default now)"}
  - {name: source, required: false, description: "Where the record came from: merge_step or backfill (default backfill)"}
  - {name: automation, required: false, description: "Record an Automation instead of a PRD: true or false (default false)"}
  - {name: dry_run, required: false, description: "Backfill or migration: scan and compute the report without writing: true or false (default false)"}
  - {name: limit, required: false, description: "Migration: most records one run moves to Completed, oldest first; 0 = no limit (default 0)"}
exec_steps:
  - tool: autonomous_shipped_record
    description: Record the shipped state of an Automaton (PRD) or an Automation
    args:
      id: "{{params.id}}"
      release: "{{params.release}}"
      commit: "{{params.commit}}"
      source: "{{params.source}}"
      automation: "{{params.automation}}"
    read_only: false
  - tool: autonomous_shipped_backfill
    description: Run one shipped-state backfill pass over the base repository's default-branch merge history
    args:
      dry_run: "{{params.dry_run}}"
    read_only: false
  - tool: autonomous_completed_migrate
    description: Move cancelled Automata (and Automations) whose work is already merged to Completed; run with dry_run first
    args:
      id: "{{params.id}}"
      dry_run: "{{params.dry_run}}"
      limit: "{{params.limit}}"
    read_only: false
  - tool: autonomous_shipped_counts
    description: Read the per-status shipped counts (PRD + Automation buckets) under the in-force autonomous.shipped settings
    args: {}
    read_only: true
  - tool: config_set
    description: Adjust one autonomous.shipped.* setting (enabled, show_chip, filter_default, count_separately, backfill_on_start)
    args: {}
    read_only: false
---

# How-to: Finished work reads Completed

Finished work reads **Completed**. When the work was merged code, the record
also carries release details, and **Shipped** is only the name of that
release detail and of the record shown when you hover the Completed chip. It
is not a status, and no chip, badge or count says "Shipped".

## 1. When you need it

Every Automaton (PRD) and Automation that has finished carries its stored
status — `completed`, `cancelled`, and so on. The **shipped** state answers a
question the status does not: **has the work actually landed on the default
branch, and in which release?** A PRD can complete before anything merges;
a cancelled Automaton can still have its work merged. Shipped is the answer,
and it is independent:

- **shipped is not a status, and it has no label of its own.** Recording
  shipped state never touches the stored status. Wherever a status is shown,
  a record that carries shipped state reads **Completed** — the work
  finished, so it is never shown as Cancelled. A cancelled Automaton whose
  branch merged stays `cancelled` in the store (until the
  [Completed migration](automata-completed-migration.md) moves it) and
  displays and counts as **Completed**. Release, merge time and merge commit
  stay available as detail fields.
- A record **is shipped** when it carries a non-empty **merge commit**
  (`merge_commit`). That field is the whole test.
- Each record keeps four shipped fields with the story of how the work
  landed:

  | Field | Meaning |
  |-------|---------|
  | `merged_in_release` | the release the work landed in, e.g. `v1.2.0` |
  | `merged_at` | when it merged (RFC 3339; unset when the time is unknown) |
  | `merge_commit` | the default-branch merge commit — **non-empty is what makes the record shipped** |
  | `shipped_source` | where the record came from: `merge_step` or `backfill` |

- **idempotent per commit.** Recording the same commit again is a no-op that
  leaves the stored fields, the revision and the updated time alone. A
  different commit overwrites all four fields.

## 2. How shipped shows up

While `autonomous.shipped.enabled` holds, a record that carries shipped state
displays as **Completed** and counts in the **completed** bucket together
with the records whose stored status is `completed` — across the counts, the
list views, the web app chip and every read surface. There is **no second
"shipped" bucket**, no "Shipped" chip text and no Shipped filter badge. A
cancelled-and-shipped Automaton is `cancelled` in the store and `completed`
in every view, the progress numbers and the timeline included. Two records do
not read Completed although they are shipped: one on **hold**, and one you
forced to run again past its shipped record, until it ends. Turn `enabled` off and every record folds back into its
stored status; the shipped fields stay on the record and only the display
changes.

In the web app the chip on a shipped record reads **Completed** (the same
label as the Completed status, in every language); hovering it shows the
release, merge time and merge commit when the record has a merge commit.
The Automata and Automations filter bars carry no Shipped badge: shipped
records are inside the **Completed** badge and its count. The detail views'
separate shipped line is gone — the release detail rides on the chip hover
and on the record's `merged_in_release`, `merged_at`, `merge_commit` and
`shipped_source` fields, which a read returns only for a record that
carries a merge commit.

## 3. Configuration

Five keys, one block — the whole surface is described by them:

```yaml
autonomous:
  shipped:
    enabled: true            # master switch for shipped-state recording and display (default)
    show_chip: true          # render the shipped chip on shipped items (default)
    filter_default: all      # the shipped-state views open on: all (default) | shipped | unshipped
    count_separately: true   # kept for compatibility; no longer creates a separate Shipped bucket (default)
    backfill_on_start: false # run the release backfill at daemon startup (default off)
```

Every value is refused on write if it is not one of the legal ones, and a
blank `filter_default` reads as `all`. Set them in the config file under
`autonomous.shipped:` and restart the daemon. `PUT /api/config`,
`datawatch config set`, the `config_set` MCP tool and the chat `configure` verb
do not store these keys and refuse them. They are daemon-wide: there is no
per-Automaton override.

`count_separately` is still accepted and still validated, but it no longer
changes anything: shipped records always count under Completed while
`enabled` holds, and there is no separate Shipped bucket to turn on or off.

You do not need to set any of them: everything ships on except
`backfill_on_start`, which is off so a daemon start never writes records by
itself.

## 4. Recording shipped state — a real example

An Automaton `a1b2c3d4` finished, its `automaton/a1b2c3d4` branch merged to
the default branch as commit `9f8e7d6…`, and the release is `v1.2.0`.

### CLI

```
$ datawatch autonomous shipped record a1b2c3d4 \
    --release v1.2.0 --commit 9f8e7d6c5… --source merge_step \
    --at 2026-11-01T10:30:00Z
```

`--release`, `--commit` are the core of the call; `--commit` is required,
`--at` defaults to now, `--source` defaults to `backfill` (use
`merge_step` when you record the moment the work landed). Add `--automation`
to record an Automation instead of a PRD:

```
$ datawatch automation shipped <automation id> --release v1.2.0 --commit 9f8e7d6c5…
```

### REST

```
POST /api/autonomous/prds/a1b2c3d4/shipped
Content-Type: application/json

{"merged_in_release":"v1.2.0","merged_at":"2026-11-01T10:30:00Z",
 "merge_commit":"9f8e7d6c5…","source":"merge_step"}
```

`source` must be `merge_step` or `backfill`; the commit must be non-empty.
A `merge_step` record for a branch in the merge repository is checked: the
commit must be a commit id (full, or its first 7 or more hex characters; the
full id is stored), contain the Automaton's branch and, when there is a remote,
be on the remote's default branch. See
[What gets recorded after a push](landing-record.md#what-gets-recorded-after-a-push).
The 200 body is the record as stored. The Automation form is the same body
on `POST /api/automations/<id>/shipped`; its `merge_step` record is checked for
the commit and the remote when a member's branch is in the merge repository. A repeat with the same commit
returns 200 and changes nothing.

### MCP

The tool `autonomous_shipped_record` takes `id`, `merge_commit` (required),
`merged_in_release`, `merged_at`, `source` (`merge_step` or `backfill`) and
`automation` — `true` to record an Automation instead of a PRD. It calls the
same server endpoint, so it has the same idempotency, the same validation
and the same audit record.

### Comm channel

```
autonomous shipped-record a1b2c3d4 commit=9f8e7d6c5... release=v1.2.0 source=merge_step
autonomous shipped-record <automation id> commit=9f8e7d6c5... automation=true release=v1.2.0
```

### The merge helper (no operator at the keyboard)

`scripts/merge-branches-bump-version.sh` sources
`scripts/merge-shipped-record.sh`, and after the release bump commit it
records shipped state for every merged `automaton/<id>` branch best-effort
— the recording is `source=merge_step`, a failed record never fails a merge
that succeeded, and when a PRD's Automation has all non-skipped members
shipped the matching Automation is recorded too.

## 5. Reading the shipped state

### Counts

Every surface reads the same pair: per-status buckets for PRDs and for
Automations, computed under the in-force `autonomous.shipped` settings,
with those settings riding along.

```
$ datawatch autonomous shipped counts
```

```
GET /api/autonomous/shipped/counts
→ {
    "prds":        {"completed": 7, "cancelled": 1},
    "automations": {"completed": 3},
    "settings":    {"enabled": true, "show_chip": true,
                    "filter_default": "all", "count_separately": true}
  }
```

Shipped records are inside `completed` (here 4 stored-completed PRDs plus 3
that carry a shipped record); no `shipped` key is returned. MCP:
`autonomous_shipped_counts`. Comm:

```
autonomous shipped-counts
```

### The lists

- **PRDs** — `GET /api/autonomous/prds?shipped=true|false` (an explicit
  value wins; absent it, `autonomous.shipped.filter_default` decides).
  `status=…` matches the **displayed** status, so `status=completed` includes
  a cancelled record whose work landed, and `status=cancelled` does not.
  `status=shipped` is still accepted as a legacy alias that selects the
  records carrying shipped state. CLI: `datawatch autonomous list
  --shipped true`. MCP: `autonomous_prd_list` with `shipped: "true"` /
  `"false"` (or the legacy `status: "shipped,…"`).
- **Automations** — `GET /api/automations?shipped=true|false` applies the
  same selection to Automation records. CLI:
  `datawatch automation list --shipped true`. MCP: `automation_list` with
  `shipped`.

The rows carry the four shipped fields when they are present; a record
without shipped state simply lacks them.

### The dashboard card (server-served; companion-app parity pending)

The server fills a **system Shipped card** — present in the factory dashboard
layout, re-added if removed, cannot be deleted — with the live per-status
counts (shipped work counted under `completed`) and the in-force settings: `GET /api/dashboard/cards/shipped` (or the
`data` field of the `shipped` entry in `GET /api/dashboard/cards` / `PUT /api/dashboard/cards`).
The web app shows the Completed chip and the Completed badge counts, but
renders no card for this payload, so that endpoint is the surface an
operator reads it on;
the companion-app work that closes the PWA/Android/iOS gap is tracked in
the parity issue [`plans/2026-11-01-shipped-status-parity-issue.md`](../plans/2026-11-01-shipped-status-parity-issue.md).

## 6. Backfilling shipped state from merge history

Newer records are recorded as the work lands; older records were not.
**Backfill** is the recovery: one pass over the base repository's default
branch (the `MAIN_BRANCH` env var, or `main` when unset), reading its merge
commits:

- every merge commit naming an `automaton/<id>` branch records shipped state
  (`source=backfill`) on the matching Automaton (where one exists), with the
  release name and merge time recovered from the history (a version number,
  or the release heading);
- an Automation is marked when it has at least one non-skipped member whose
  non-skipped members are **all** shipped — the mark carries the latest of
  the members' merge facts;
- it never touches any status — a cancelled Automaton whose merge commit
  is on the branch is marked shipped while staying `cancelled`, and one
  with no merge stays plain cancelled (it is what `left_cancelled`
  counts);
- a record that already carries shipped state is counted, not
  re-recorded (idempotent);
- one bad record lands in the report's `errors` and the pass carries on.

### Dry run first

```
$ datawatch autonomous shipped backfill --dry-run
```

```
POST /api/autonomous/shipped/backfill?dry_run=true
```

A dry run scans and computes the report without writing a single record.
The report is the same in both modes: `prds_marked` and
`prds_would_mark_cancelled` both count what the pass would mark, so a dry
run and the real run agree on them:

```
{
  "prds_scanned": 42, "prds_marked": 3, "prds_would_mark_cancelled": 1,
  "prds_already_marked": 2, "automations_marked": 1, "left_cancelled": 1,
  "unmatched_ids": ["9d8e7f6a"],
  "errors": []
}
```

Run the real pass once the report looks right:

```
$ datawatch autonomous shipped backfill
```

MCP: `autonomous_shipped_backfill` (`dry_run` optional). Comm:

```
autonomous shipped-backfill dry_run=true
```

Two things worth remembering before you run it: it needs the repository
present on the machine that serves the daemon (a missing repository is a
400 on the run), and while `autonomous.shipped.enabled` is off it refuses
with the setting named. Turn `backfill_on_start` on if you want the same
pass to run at every daemon start.

## 7. Migrating cancelled-after-merge Automata to Completed

Before this change, a merged Automaton was often closed by cancelling it, so
a lot of finished work was stored as `cancelled`. Every view already
**displays** such a record as Completed (section 2), but its stored status was
still `cancelled`. The **completed migration** restores those records: it
moves each Automaton (or Automation) that ended cancelled but whose work is
already on the default branch to `completed`, using the merge time as the
completion time — never the time you ran it. Records with no merge evidence
stay cancelled, because that is what cancelled now means: abandoned work.

Run it with a dry run first, then for real:

```
$ datawatch autonomous completed-migrate --dry-run
$ datawatch autonomous completed-migrate --limit 20
$ datawatch autonomous completed-migrate --id a1b2c3d4
```

| Surface | Call |
|---------|------|
| REST | `POST /api/autonomous/completed/migrate` (`dry_run`, `limit`, `id` as query or JSON body) |
| MCP | `autonomous_completed_migrate` |
| CLI | `datawatch autonomous completed-migrate [--dry-run] [--limit N] [--id ID]` |
| Chat | `autonomous completed-migrate dry_run=true limit=N id=ID` |

How it behaves:

- **Dry run first.** `--dry-run` reports what would move and writes nothing;
  read each reason before the real run.
- **The limit.** `--limit N` moves at most N records per run, oldest first, so
  repeated runs make steady progress; `0` means no limit.
- **Idempotent.** A record already Completed is counted under
  `already_completed` and left alone, so running it again is safe.
- **One decision-log line per record.** Each moved record gets a
  `completed_migration` line saying what changed (the old status and the new
  one, with the completion time and merge commit), why (a shipped record, or
  the merge proof of its `automaton/<id>` branch), and how to undo it (set the
  status back to cancelled with the Automaton's cancel command).
- **Refused while a final gate runs.** A real run during a running final gate
  is refused with a 409; retry when the gate finishes. A dry run still reports,
  marked busy.
- **Never touches a session.** It does not start, stop, kill or signal any
  session, and no git command writes.

New merges need no migration: the daemon's merge pipeline has a
`mark_completed` post-ship step (see [Post-ship hooks](post-ship-hooks.md)),
and the merge helper script runs a `completed_mark` step after it records the
shipped state, so a merged Automaton ends Completed from the start. The full
walk-through is in [Show finished Automata as Completed](automata-completed-migration.md).

## 8. Merged work stays finished across a daemon restart

An Automaton whose record carries a merge time (`merged_at`) and a merge
commit (`merge_commit`) and whose branch is contained in main is finished as
**Completed** on daemon restart and at run start: the daemon completes it
without re-running its work, and its rules-review judge is not started
again, so a deploy restart no longer repeats judging on an empty diff. An
Automaton whose `merge_commit` is not in main still gets its judge: the
check is a read-only containment test, and any missing record, missing
repository or git error changes nothing, so the normal run path — with its
judge — still runs. The completed record gets one decision-log line (kind
`merged_branch_finish`) saying that no further work or review was started.
Already completed, cancelled or archived records are never touched by this
check. What to expect after a restart is in [operations.md](../operations.md#merged-work-stays-finished-across-a-daemon-restart).

## 9. What shipped does not do

- Recording shipped state does not change a stored status — recording and backfill both leave it
  alone (a shipped completed stays `completed`; a shipped cancelled stays
  `cancelled` in the store, though every view shows it as Completed). The
  separate [Completed migration](automata-completed-migration.md) is what
  moves a merged cancelled record's stored status to `completed`.
- It does not push, merge or move any branch: it records facts about
  merges that happened.
- It is not a per-record override: the settings are daemon-wide.
- It never fails a merge: the merge helper's recorded record is
  best-effort, and a failed record never fails a merge that succeeded.

## See also
- [Show finished Automata as Completed](automata-completed-migration.md) — the separate migration that moves a merged-but-cancelled record to `completed`

- [Autonomous planning](autonomous-planning.md) — the Automaton lifecycle the shipped state sits alongside
- [Automation chains](automation-chains.md) — the Automation records the shipped state covers
- [`config` reference: the `autonomous.shipped` block](../config-reference.yaml)
- [The shipped status definition](../datawatch-definitions.md#shipped)
- [Implementation notes](../implementation.md)
