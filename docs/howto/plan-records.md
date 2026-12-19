---
docs:
  index: true
  topics: [autonomous, plan-records, registry-rows, findings, projects, import, release-plans, themes, archive, migration, unattributed]
exec_params: []
exec_steps:
  - tool: get_config
    description: Read the plan records settings (master switch, write-through and import conflict policy)
    args: {section: "autonomous"}
    read_only: true
  - tool: plan_record_list
    description: List the plan records, newest first
    args: {}
    read_only: true
  - tool: plan_unattributed_list
    description: List the Automata no release plan holds, with the release and theme the migration rules suggest
    args: {}
    read_only: true
  - tool: plan_row_plan_list
    description: List the plans the plans migration made from registry rows, before converting them
    args: {}
    read_only: true
---
# How-to: plan records, release plans, registry rows and findings kept by datawatch

A **plan record** is a *plan* (the thing you are working on, which links down
to Automations and Automata), one item of the plans registry (a *registry row*)
or one problem raised by an Automaton or an operator (a *finding*), kept by the daemon
instead of as a numbered line in `docs/plans/README.md` or an entry in a
findings file. Operators and Automata read and change the same records through
the same surfaces. Terms are in
[datawatch-definitions.md](../datawatch-definitions.md#plan-records).

A plan can be a **release plan**: a plan *is* a release, its Automata are
grouped inside it by **themes**, and registry rows and findings are items that
link into a plan, never plans of their own. Release plans, the release
migration, the row-plan conversion, archive and restore, and the unattributed
list each have their own section below, with the web, REST, MCP, CLI and chat
forms side by side.

This guide covers what a record holds, how to name one, the surfaces,
importing the old files, what happens when an Automaton ships, release plans
and themes, the release migration, the row-plan conversion, archive and
restore, the unattributed list, the settings, and how to turn it off.

## What a record holds

| Field | Meaning |
|---|---|
| `title` | The human name. Unique inside one project (case-insensitive, trimmed). |
| `id` | A short readable id, unique in the installation. |
| `uid` | An identifier that never changes. |
| `kind` | `plan`, `registry_row` or `finding`. |
| `project` | The registered project alias the record belongs to. Fixed when the record is created. |
| `state` | Registry rows: `open`, `planned`, `in_progress`, `blocked`, `shipped`, `done`, `deferred`, `cancelled`. Findings: `open`, `triaged`, `fixed`, `wontfix`, `duplicate`. |
| `body` | The notes. |
| `legacy_number` | The old registry row number, when the record came from the registry file. |
| `shipped_by`, `shipped_version` | The Automaton id and version that shipped a row. |
| `raised_by` | The Automaton id that raised a finding. |
| `goal`, `order` | Plans only. The goal text, and the priority order (lowest runs first). |
| `automations`, `automata`, `findings` | Plans only. The ids the plan links down to, in display order. They change through the link calls, never by editing the record body. |
| `links`, `aliases` | Links, and older titles that still find the record. |
| `needs_review`, `review_reason` | Set by an import when a conflict was resolved for you. |
| `plan_kind`, `release`, `themes` | Plans only. `plan_kind` is empty (an ordinary plan) or `release`; `release` is the release label a release plan stands for; `themes` groups the plan's items. See *Release plans and themes*. |
| `archived`, `archived_at`, `archive_reason` | Plans only. Set while a plan is archived. See *Archiving a plan*. |

Records are never deleted. Closing one is a state change, and a closed record
still resolves. A plan you no longer want in the lists is *archived*, which is
also reversible and deletes nothing.

## Naming a record

Every surface takes a **reference**. It is tried in this order: id, uid,
`row <number>` (`row-<number>` in a URL), exact title, an older title, an
unambiguous title prefix. A reference that matches more than one record is not
guessed: REST answers 409, the CLI exits non-zero, and each lists the
candidates so you can repeat the call with an id.

## The surfaces

| Surface | How |
|---|---|
| REST | `GET` and `POST /api/plan-records/registry-rows` and `/api/plan-records/findings`; `GET` and `PUT` on `.../{ref}`; `GET /api/plan-records/search?q=`; `POST /api/plan-records/import[?dry_run=true]`. List filters: `project`, `state` (one state, or a comma-separated list), `legacy_number`, `limit` (default 50, most 500), `offset`. There is no delete route. Reads need `autonomous:read`, writes `autonomous:write`. |
| MCP | `plan_record_list`, `plan_record_get`, `plan_record_create`, `plan_record_update`, `plan_record_search`, `plan_record_import`. `list` and `search` take `state`, one state or a comma-separated list of them. |
| CLI | `datawatch plan-record list\|get\|create\|update\|search\|import` (alias `plan-records`). `import` previews by default; add `--dry-run=false` to write. The `list` and `search` `--state` filter takes one state, or a comma-separated list of them. |
| Chat | `autonomous plan-records [registry-row\|finding] [project=P] [state=S[,S...]]`, `autonomous plan-record get <ref>`, `create <json>`, `update <ref> <json>`, `search <text>`, `import [dry-run] [project=P] [source=S] [policy=P]`. Lists and searches reply with the ten best lines, title first. |
| Plans read API | `GET /api/projects/{name}/plans`, `GET /api/projects/{name}/overview-summary`, `GET /api/plans/{ref}/automata`, `GET /api/plans/{ref}/tasks`, `GET /api/plan-records/browse`. See *Reading plans* below. |
| Plans write API | `POST /api/plans` (create), `PATCH /api/plans/{ref}` (rename, edit goal), `PUT /api/plans/order`, `PUT /api/plans/{ref}/automata/order`, `POST /api/plans/{ref}/attach` and `POST /api/plans/{ref}/detach` (kind `automaton`, `automation` or `finding`). MCP `plan_create`, `plan_rename`, `plan_edit`, `plan_reorder`, `plan_reorder_automata`, `plan_attach`, `plan_detach`. CLI `datawatch plans list\|create\|rename\|edit\|reorder\|reorder-automata\|attach\|detach`. Chat `autonomous plan list\|new\|rename\|edit\|move\|attach\|detach`. See *Ordering and linking plans* below. |
| Plans roll-up | `GET /api/plans/rollup?project=&dry_run=true` (preview) and `POST /api/plans/rollup` (apply), MCP `plan_rollup`, CLI `datawatch plans rollup [--project P] [--dry-run] [--json]`, chat `autonomous plan rollup [dry-run] [project=P]`. See *Rolling plan status up from the work* below. |
| Release plans | `GET`, `PUT` and `POST /api/plans/{ref}/themes`, `POST /api/plans/{ref}/archive` and `/restore`, `GET /api/plans/unattributed`, `POST /api/plans/{ref}/attach` with `ids`, `POST /api/plans/migrate` with `mode` `release`, `GET` and `POST /api/plans/migrate/row-plans`, and `GET /api/projects/{name}/plans?archived=`. MCP `plan_theme_list`, `plan_theme_set`, `plan_archive`, `plan_restore`, `plan_unattributed_list`, `plan_attach_bulk`, `plan_row_plan_list`, `plan_row_plan_convert`, and `plan_create` and `plan_migrate` with their release forms. CLI `datawatch plan theme list\|add\|rename\|remove\|place\|unplace\|reorder\|reorder-items`, `archive`, `restore`, `unattributed`, `attach` (several ids), `migrate --release`, `row-plans list\|convert`. Chat `autonomous plan themes\|theme\|archive\|restore\|unattributed\|attach\|migrate release`. Web: the release controls of the Plans sub-tab. See *Release plans and themes* and the sections after it. |
| Plans migration | `POST /api/plans/migrate` with `{"apply": bool}`, MCP `plan_migrate`, CLI `datawatch plans migrate [--apply]` (prints the server summary line verbatim, then lists each kind, including the *needs review* and *history without an Automaton* sections), chat `autonomous plan-migrate [apply]`. See *Building plans from arcs and rows* below. |
| PWA | On the project page of the Projects sub-tab: the **Plans** page sub-tab (the Plans browser, see *The Plans browser* below), the **Records** page sub-tab (a search box, a kind filter, a multi-select state chip set and **Load more** over every registry row and finding, each with its plan and Automata as links) and, under Records, the **Registry and findings** section: Registry rows and Findings views, a multi-select state chip set (no chip picked means all states, several picked match *any* of them, **All** clears the set), a detail panel to change the title, state, notes and the linked Automaton, **New record**, and **Import archive…** with a preview before anything is written. The state picks are remembered in this browser, separately for the Records sub-tab and the Registry and findings section. The sections hide themselves when plan records are off. |

Each created or changed record writes one `plan_record_created` or
`plan_record_updated` audit event; a real import writes one
`plan_record_imported` summary event.

## Creating and changing records

A new record needs a `kind`, a registered `project` alias and a `title`. The
daemon gives it its own id (never the old row number) and a uid, sets the
dates, and starts it in state `open`. A title already used in the same project
is refused; the same title in another project is fine. Project, kind and
`legacy_number` cannot be changed afterwards. Renaming a record keeps the old
title as an older title that still finds it.

```sh
# CLI: a registry row, then a finding
datawatch plan-record create --kind registry-row --project datawatch \
  --title "Plan records in the registry" --state planned --body "Keep rows in datawatch."
datawatch plan-record create --kind finding --project datawatch \
  --title "Import skipped a row" --raised-by <automaton-id>

# CLI: change by title, id or row number; flags you leave out are untouched
datawatch plan-record update "Plan records in the registry" --state in_progress
datawatch plan-record update "row 412" --title "Plan records, step one" --state shipped
```

On REST send the same fields as JSON: `POST /api/plan-records/registry-rows`
with `{"project":"datawatch","title":"...","state":"planned"}`, then
`PUT /api/plan-records/registry-rows/{ref}` with only the fields to change.
Over MCP use `plan_record_create` and `plan_record_update`
(`{"kind":"registry-row","ref":"row 412","state":"shipped"}`). In chat send
`autonomous plan-record create <json>` or `autonomous plan-record update <ref>
<json>`. In the web app use **New record** or open a record in the detail
panel.

## Finding a record

Use whatever you remember. `datawatch plan-record get "row 412"`,
`get plan-records-in-the-registry` (an id), `get "Plan records in"` (a title
prefix) and `get "Old title"` (an older title) all reach the same record when
the match is unique. When two projects use the same title, add `--project`
(`project` on the other surfaces) to choose. `datawatch plan-record search
<words>` looks through titles, older titles and notes, with title hits first,
and `list` filters by `project`, `state` (one state, or a comma-separated
list of them) or `legacy_number`; `search` takes the same filters along with
the words. A state the kind does not accept is refused with a message naming
the states it does.

## Importing the old files

The import reads the numbered rows of `docs/plans/README.md` and the findings
files (`docs/plans/**/*findings*.md` by default; the REST body field
`findings_glob` overrides it) of a registered project and creates one record
each.

1. Preview first: `datawatch plan-record import --project datawatch`, REST
   `POST /api/plan-records/import?dry_run=true`, or **Preview import** in the PWA.
   Read the counts (to create, unchanged, changed, conflicts, skipped) and each
   conflict.
2. Apply: `datawatch plan-record import --project datawatch --dry-run=false`,
   REST without `dry_run`, or **Apply import**.

The import only reads: the files stay in place as the archive. It is
idempotent, keyed by project, kind and `legacy_number` (rows) or
`legacy_source` (findings), so a second run creates nothing; when a source
changed since the first run it reports the record as changed and updates it
only when nobody edited the record in between. The project must be a
registered alias (an unknown one is refused with a message to register it
first) whose directory sits under an allowed project root. The default
project is `datawatch`; `source` is `registry`, `findings` or `all`.

The **conflict policy** applies to every conflict in a run: `suffix` (default)
appends ` (row <n>)` or ` (<file>)` and flags the record `needs_review`,
`rename` takes a new title from the caller, `skip` leaves the record out.
After an import, look through the records for the **Needs review** mark (`needs_review` true) and check each one.

## What happens when an Automaton ships

The merge pipeline's `registry_row` post-ship hook normally edits the registry
file. With **write-through** on, it records the shipped row as a plan record
instead and never touches the README:

- It looks for an existing registry row in the Automaton's project: first by
  the row number its row pattern carries, then by the pattern text and the
  Automaton title (exact title or an older title).
- A match is moved to `shipped` and gets `shipped_by` (the Automaton id) and
  `shipped_version`. No match creates a new registry row titled by the
  Automaton. The change is made by the actor `merge-pipeline`.
- A failed write fails the hook with a redacted message. It never falls back
  to editing the README.
- With write-through off (the default), or when no record store is wired, the
  hook behaves exactly as before.

**The supervisor.** With write-through on, a supervisor or any other Automaton
that needs to add or change a row does it through the `plan_record_*` tools:
`plan_record_search` or `plan_record_get` to find the row by title, id or
`row <n>`, then `plan_record_update` (or `plan_record_create` when there is
none) to set the state, the notes and `shipped_by`. It does not edit
`docs/plans/README.md`. With write-through off, the README stays the place to
edit and the tools are only for reading and for records you keep on purpose.
Only the operator turns the setting on or off.

Write-through changes only the registry-row hook. It does not write record
changes back into the plans files, and the files are not updated when a record
is edited by hand.

## Plans: links and order

A plan links down: plan, then Automation, then Automaton, then tasks. A finding
attaches to a plan or to an Automaton. Rules that are easy to trip over:

- **A link is never overwritten.** An Automaton or Automation already linked to
  a different plan is refused (the reply names the plan holding it), and so is a
  finding already attached elsewhere. Detach it first, then attach it again.
- **Order is a priority.** The lowest `order` runs first. Reordering plans, or
  the Automata inside one plan, is its own change and writes a
  `plan_record_reordered` audit event; attaching and detaching write
  `plan_record_linked` and `plan_record_unlinked`.
- A plan can exist with no Automaton yet. It then shows in the *backlog*.
- **Each link remembers a title and a state.** Attaching stores the Automaton's
  or Automation's title and state at that moment; the plan status roll-up is
  derived from those stored states (see *Rolling plan status up from the work*).
- Older records have none of these fields and load unchanged.

## Release plans and themes

A **release plan** is a plan with `plan_kind` `release` and a `release` label
(for example the version it stands for). It is still a plan: it links down to
Automations and Automata in the same way, so a release is the plan its
Automata are attached to. Everything in this section and the five after it
(the migration, the row-plan conversion, archive and restore, and the
unattributed list) builds on that one idea.

**What is a plan and what is an item.** A plan is a release. Inside it, work is
grouped in themes. Registry rows and findings are *items* that link into a
plan: a registry row link, a backlog item or an attached finding. An item is
never a plan. That is why a registry row no longer gets a plan of its own (see
*Converting the row-plans*).

- **One release plan per release.** A project can have only one release plan for a
  label (compared like titles: case-insensitive, trimmed). A second one is
  refused with a message naming the plan that already holds the label. The
  release migration names the plans it makes `Release <label>`.
- **Themes group items inside the plan.** A theme is a named group in a release
  plan. It only groups Automata and Automations the plan already holds; it never
  adds one. An item is in at most one theme, and placing it in another theme
  moves it. Theme names are unique in the plan (case-insensitive).
- **Themes are not links.** Detaching an Automaton or Automation from the plan
  also takes it out of its theme. Removing a theme keeps its items in the plan,
  *unplaced*. The themes view lists each theme in order with its Automata first,
  then its Automations, and then the unplaced items.
- **Themes are created empty.** They are added with the theme calls (or by the
  release migration), not when the plan is created. Limits: 50 themes per plan
  and 100 characters per theme name.
- **Only a release plan has themes.** A theme call on an ordinary plan is refused
  with a message saying the plan is not a release plan.
- Each theme change (create, rename, remove, place, unplace, reorder) writes one
  audit event. The store calls it `plan_record_theme_changed`; the daemon's audit
  log shows it as `plan_record_updated`, and `theme_op` in the details says
  which change it was.

### How the migration chooses a theme

The release migration, and the suggestions on the unattributed list, place an
Automaton in a theme with one table. The rows are tried in this order and the
**first row that matches decides**: tags first, then the title of the
Automaton's Automation, then the Automaton's own title. A tag rule matches a tag
exactly (any case). A title rule matches when the words of any phrase appear
together, in order, in the title. Nothing matched means the item is attached
*unplaced*, and your own mark always wins over the table.

| Order | Looks at | Words or tags | Theme |
|---|---|---|---|
| 1 | tag | `security`, `encryption`, `secrets`, `crypto`, `tls` | Security and encryption |
| 2 | tag | `mobile`, `android`, `ios`, `iphone`, `app` | Mobile and the app |
| 3 | tag | `release`, `tests`, `testing`, `e2e`, `ci` | Release tooling and tests |
| 4 | tag | `automata`, `automation`, `autonomous`, `projects`, `plans`, `core` | Core automation and projects |
| 5 | Automation title | `security`, `encryption`, `secrets`, `vault`, `tls`, `certificate` | Security and encryption |
| 6 | Automation title | `mobile`, `android`, `ios`, `iphone`, `companion app` | Mobile and the app |
| 7 | Automation title | `release`, `tests`, `testing`, `e2e`, `smoke`, `changelog` | Release tooling and tests |
| 8 | Automation title | `automata`, `automaton`, `automation`, `projects`, `project`, `plans`, `plan` | Core automation and projects |
| 9 | Automaton title | `security`, `encryption`, `encrypt`, `secret`, `secrets`, `vault`, `tls`, `cve`, `certificate` | Security and encryption |
| 10 | Automaton title | `mobile`, `android`, `ios`, `iphone`, `companion app` | Mobile and the app |
| 11 | Automaton title | `release`, `tests`, `test`, `e2e`, `smoke`, `changelog`, `goreleaser` | Release tooling and tests |
| 12 | Automaton title | `automata`, `automaton`, `automation`, `projects`, `project`, `plans`, `plan`, `decompose`, `executor` | Core automation and projects |

The four themes are created in that display order, then any theme of your own
that a mark names, alphabetically. An Automation (a chain) is filed by its own
title, treated as the Automation title in rows 5 to 8.

### Working with release plans from any surface

Every surface calls the same server code, so a release plan behaves the same
from the web app, REST, MCP, the CLI and chat. A plan is named by its id or
title and a theme by its id or name. The calls need `autonomous:read` (the
reads) or `autonomous:write` (the changes) for a federated peer, and answer 404
while plan records are off.

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| See the themes | **Themes** section of an open release plan | `GET /api/plans/{ref}/themes` | `plan_theme_list` | `datawatch plan theme list <plan>` | `autonomous plan themes <plan>` |
| Create a release plan by hand | not in the web app (the release migration makes them) | `POST /api/plans` `{project, title, plan_kind: "release", release}` | `plan_create` with `plan_kind` and `release` | not in the CLI (use `plan migrate --release`) | not in chat (use `plan migrate release`) |
| Add a theme | **Add theme** | `POST /api/plans/{ref}/themes` `{action: "create", name}` | `plan_theme_set` `action` `create` | `plan theme add <plan> <name>` | `plan theme add <plan> <name...>` |
| Rename a theme | the theme name field | same, `{action: "rename", theme, name}` | `action` `rename` | `plan theme rename <plan> <theme> <new-name>` | `plan theme rename <plan> <theme> <new name...>` |
| Remove a theme | **Delete** on the theme | same, `{action: "delete", theme}` | `action` `delete` | `plan theme remove <plan> <theme>` | `plan theme remove <plan> <theme>` |
| Place an item in a theme | **Place in theme** on the item | same, `{action: "place", theme, kind, id}` | `action` `place` | `plan theme place <plan> <theme> --automaton ID` (or `--automation ID`) | `plan theme place <plan> <theme> automaton <id>` |
| Take an item out of its theme | **Unplace** | same, `{action: "unplace", kind, id}` | `action` `unplace` | `plan theme unplace <plan> --automaton ID` | `plan theme unplace <plan> automaton <id>` |
| Reorder the themes | up and down arrows on a theme | same, `{action: "reorder", themes: [...]}` | `action` `reorder` | `plan theme reorder <plan> <theme>...` | `plan theme reorder <plan> <theme>...` |
| Reorder the items in a theme | not in the web app | same, `{action: "reorder_items", theme, kind, items: [...]}` | `action` `reorder_items` | `plan theme reorder-items <plan> <theme> --kind automaton <id>...` | `plan theme reorder-items <plan> <theme> automaton <id>...` |
| Set the whole layout in one call | every theme edit in the web app is saved this way | `PUT /api/plans/{ref}/themes` `{themes: [{name, automata, automations}]}` | not in MCP (one change per call) | not in the CLI | not in chat |

```
datawatch plan theme add "Release 11.0" Plans          # add an empty theme
datawatch plan attach "Release 11.0" --automaton a1 --automaton a2 --theme Plans
datawatch plan theme list "Release 11.0"               # themes, items, unplaced
datawatch plan theme place "Release 11.0" Plans --automaton a3
datawatch plan theme reorder "Release 11.0" Plans Security
```

- `reorder` and `reorder_items` must list every theme (or every item of that
  kind in the theme) exactly once, first to run first. A missing or repeated
  entry fails the whole call and changes nothing.
- The `PUT` layout lists every theme of the plan in order. A theme left out is
  removed (its items stay in the plan, unplaced), an item no theme lists is
  unplaced, and an item the plan does not hold fails the whole request before
  anything is written.
- **In chat**, a theme is named by its id, or by its name when it is one word.
- **A bulk attach reports each id.** See *The unattributed list*.
- The answer to every theme change is the plan's themes after it, so you can see
  the result without a second call.

## Migrating Automata to release plans

The release migration files a project's Automata (and Automations) under two
release plans: the current release and the next one. It is how an existing
project gets its release plans, themes and attachments in one reviewed step. It
never deletes anything and never moves an Automaton that another plan already
holds.

**Before you start.** Plan records must be on (`autonomous.plan_records.enabled`),
the project must be a registered alias, and you need `autonomous:write` if you
call it as a federated peer. The two release labels default to `10.0` (current)
and `11.0` (next); give your own labels to change them. The next label must
come after the current one and both must start with a major number.

**How it files work.** For every Automaton and Automation of the project:

- Held for after the current release, planned for the next release (its
  release label has the next release's major number or more), or marked by you
  for it: goes to the **next** release plan.
- Shipped in a release at or above the major number before the current one, or
  planned and not held (draft, planning, approved, running, blocked, paused,
  queued and the like): goes to the **current** release plan.
- Shipped before that, shipped with no release recorded, or in a state that is
  neither shipped nor planned (cancelled, failed): **skipped**, with the reason.
  Mark it to file it anyway.
- Then the theme table above picks its theme, or your mark does.

### Step by step

1. **Preview.** Nothing is written.

   ```
   datawatch plan migrate --release --project datawatch
   ```

   The reply prints the two release labels, the counts, every line, and a
   **preview id**. The same preview is REST `POST /api/plans/migrate` with
   `{"mode": "release", "project": "datawatch"}`, MCP `plan_migrate` with
   `mode` `release` and `project`, chat `autonomous plan migrate release
   project=datawatch`, and in the web app **Preview migration** in the Release
   migration panel of the project's Plans sub-tab (the panel asks for the next
   release label).

2. **Read the lists.** Each line names the item, its release and its theme.

   | List | Meaning |
   |---|---|
   | `created` | The release plans and themes the run would make. A plan that already exists is not here. |
   | `attached` | The Automata and Automations it would attach, with the release, the theme and `theme_source` (`rule` or `mark`). |
   | `unplaced` | Attached items no rule matched and no mark placed. They join the plan with no theme; place them by hand afterwards. |
   | `conflicts` | Items it will not move: already held by another plan (the holder is named), a mark naming a release that is not one of the two labels, a bad theme in a mark, or a release plan title that is taken by a record that is not the release plan. |
   | `unchanged` | Release plans that already exist, and items already on the right plan. |
   | `skipped` | Items outside both releases, with the reason. |

   A conflict is yours to settle, never forced: detach the Automaton from the
   other plan (`datawatch plans detach`) and preview again, or leave it.

3. **Mark items.** A mark overrides where one Automaton goes and which theme it
   joins. It is a JSON object of Automaton id to `{release, theme}`; either
   field can be left out. The release must be one of the two labels.

   ```
   datawatch plan migrate --release --project datawatch \
     --marks '{"a1b2c3d4":{"release":"11.0","theme":"Plans"}}'
   ```

   REST and MCP take the same object as `marks`. Chat has no marks. A mark
   changes the preview, so run the preview again with the marks and read it
   before you approve. The CLI prints the exact command to approve, marks
   included.

4. **Approve with the preview id.** The written run needs `apply` and the
   preview id of the preview you read:

   ```
   datawatch plan migrate --release --project datawatch --apply --preview-id <id>
   ```

   REST `{"mode": "release", "project": "datawatch", "apply": true,
   "preview_id": "<id>"}`; MCP `plan_migrate` with `apply` true and
   `preview_id`; chat `autonomous plan migrate release approve <preview-id>
   project=datawatch`; web **Approve migration**. Give the same labels and
   marks you previewed with.

   - **No id, no write.** Without the id the CLI prints the preview and refuses,
     chat and MCP refuse before anything is sent, and REST answers 400.
   - **A stale id is refused.** If the plans, the Automata or your marks changed
     since the preview, the id no longer matches and the daemon answers 409
     before writing anything. Preview again and read it again.

5. **Run it again and see nothing change.** A second preview lists the plans
   and the items under `unchanged`, and its `created` and `attached` lists are
   empty. A second approval of that preview changes nothing, so the migration
   is safe to repeat as work is added. Items it skipped or left in conflict
   stay where they were until you mark or detach them.

### The migration at a glance

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| Preview | **Preview migration** | `POST /api/plans/migrate` `{mode: "release", project, current_release?, next_release?, marks?}` | `plan_migrate` `mode` `release` | `plan migrate --release --project P [--current-release R] [--next-release R] [--marks JSON]` | `plan migrate release project=P [current=R] [next=R]` |
| Approve | **Approve migration** | same, plus `apply: true` and `preview_id` | `plan_migrate` with `apply` and `preview_id` | `plan migrate --release --project P --apply --preview-id ID` | `plan migrate release approve <preview-id> project=P [current=R] [next=R]` |

The written run audits every change (a plan, a theme, an attach and a theme
placement) as the store action `plan_record_release_migrated`; the daemon's audit
log shows it as `plan_record_updated`, and the details carry `actor`, `op`
(`create_plan`, `create_theme`, `attach` or `place`) and `project`.

## Converting the row-plans

The earlier plans migration (*Building plans from arcs and rows*) made one plan
for each registry row that named an Automaton or Automation, titled `Plan: <row
text>` and carrying a `migrated-from` link naming the row. Those **row-plans**
were a stop-gap: a registry row is an item, not a plan. The conversion replaces
each one with an item of a release plan and archives it.

- A row-plan is recognised by its source marker *and* the title form, never by
  title alone, so an ordinary plan whose title starts with `Plan: ` is left
  alone.
- **A row-plan holding Automata** becomes a **registry row link** on the release
  plan that holds those Automata (the first by plan order when they sit on
  several; the others are reported as `other_release_plans`).
- **A row-plan holding none** becomes a **backlog item** of the current release
  plan (default label `10.0`, or the `current_release` you give).
- The converted row-plan is **archived** with a reason naming the conversion, so
  it leaves the default plan lists; restore brings it back.
- A row-plan **waits** and is left alone when its Automata are not all on a
  release plan yet, or when it also holds Automations, findings or other rows
  nothing else holds. Run the release migration first. The conversion never
  moves an Automaton.

### Walkthrough

1. **Run the release migration first**, so the Automata are on release plans.
2. **List the row-plans** (read-only) to see what exists.
3. **Preview the conversion.** It writes nothing and returns a preview id.
4. **Read the preview**: `link_rows` (rows that become links), `backlog_items`
   (rows that become backlog items), `waiting` (left alone, with the reason),
   `conflicts`, and `unchanged` (already archived). Check the *waiting* list,
   any `other_release_plans` notes, and the release chosen for backlog items.
5. **Approve with the preview id.** A missing id is refused (400) and a stale
   one is refused (409), both before anything is written.
6. **Run it again.** The converted row-plans are archived, so a second preview
   lists them under `unchanged` and a second approval changes nothing.

Nothing is deleted: rows, findings, Automata and the row-plan files all stay.

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| List the row-plans | not a separate list (the preview shows them) | `GET /api/plans/migrate/row-plans?project=` | `plan_row_plan_list` | `datawatch plan row-plans list [--project P]` | not in chat |
| Preview | **Preview row-plans migration** | `POST /api/plans/migrate/row-plans` `{project?, current_release?}` | `plan_row_plan_convert` (`apply` false) | `plan row-plans convert [--project P] [--current-release R]` | not in chat |
| Approve | **Approve** | same, plus `apply: true` and `preview_id` | `plan_row_plan_convert` with `apply` and `preview_id` | `plan row-plans convert ... --apply --preview-id ID` | not in chat |

The conversion has no chat verb; use the CLI, MCP, REST or the web app. Each
change is audited as the store action `plan_record_row_plans_converted`; the
daemon's audit log shows it as `plan_record_updated`, with `op` (`link_row`,
`add_backlog_item` or `archive`), the row-plan, the row and the release plan in
the details.

## Registry rows and backlog items in a plan

Besides Automata and Automations a plan can hold two more kinds of item, each by
the uid of the record it names:

- A **registry row link** ties a registry row to the plan. The same row may be
  linked from more than one plan.
- A **backlog item** is a registry row or a finding that has no Automaton yet,
  held by the plan. A finding already attached to another plan is refused.

They are items inside a plan, never plans. A record is held in one plan either as
a row link or as a backlog item, not both. From a row you can ask which plans
link or hold it, and from a plan you can list its rows and backlog items in the
order they were added. The row-plan conversion is the operator way to create
them today (see the previous section); a plan's findings are attached with the
attach calls under *Ordering and linking plans*.

## Archiving a plan

Archiving takes a plan out of the default plan lists, the backlog, search
results and the project overview counts. It is only a mark (`archived`, with the
time and an optional reason of at most 1000 characters): the plan's file stays on
disk, and every link it holds (Automata, Automations, findings, registry rows,
themes) and its `order` stay as they were. Nothing else changes: no Automaton,
Automation, registry row, finding or setting is touched, and an Automaton or
Automation is never hidden from a title search because its plan is archived.
**Archive and restore never delete anything.**

- **Restore** clears the mark. The plan returns to the place its `order` gave it.
- **Both are idempotent.** Archiving an archived plan, or restoring one that is
  not archived, changes nothing and writes no audit event. The answer says
  `changed: false`.
- **Only plans can be archived.** Registry rows and findings cannot.
- **A protected plan is refused.** A caller can name one plan (usually the
  current release plan); while that plan holds Automata, archiving it is
  refused (409, naming the plan and how many Automata it holds).
- **Asking for archived plans.** Lists, search, the backlog, release plan lists
  and the project overview leave archived plans out unless the call includes
  them or asks for archived ones only. The overview reports how many archived
  plans the project has (`counts.plans.archived`).
- Each real change writes one `plan_record_archived` or `plan_record_restored`
  audit event with the actor, the Automata count and the plan's order (an
  archive also carries the reason).

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| Archive | **Archive** on the plan, with an optional reason | `POST /api/plans/{ref}/archive` `{reason?, protected_plan?}` | `plan_archive` (`plan`, `reason`, `protected_plan`) | `datawatch plan archive <plan> [--reason TEXT] [--protect PLAN]` | `autonomous plan archive <plan> [protect=<plan>] [reason...]` |
| Restore | **Restore** on an archived plan | `POST /api/plans/{ref}/restore` | `plan_restore` | `datawatch plan restore <plan>` | `autonomous plan restore <plan>` |
| List live, with or only archived plans | the archived filter: live plans, with archived plans, archived only | `GET /api/projects/{name}/plans?archived=exclude\|include\|only` | not in MCP | not in the CLI (name an archived plan by id or title to restore it) | not in chat |

## Products

A **product** groups registered projects, so that work across them can be read as one thing. It is its own record in the plan record store: a title (unique among products), a goal, the projects that belong to it, relations between two of those projects and, optionally, a release plan as its roadmap.

- **A project is in one product at most.** Adding a project another product holds is refused with 409 and names that product; remove the project there first.
- **Projects must be registered.** A name that is not a registered project is refused with 400. A project that was unregistered later stays in its product until the product's project list is edited.
- **Relations are data only.** Each names two different projects of the product and a kind: `parity`, `integration` or `depends_on`, with an optional note. Nothing acts on them. Removing a project that a relation names is refused unless the same call removes the relation.
- **The roadmap is a release plan.** Give its id, uid or title; a plan that is not a release plan is refused.
- **A product has no status.** Its status is derived from its plans, never stored, and no status answer is built yet, so none is shown.
- **Archiving** takes a product out of the default list and keeps its projects; an archived product can still be edited. Each change writes an audit event under the real caller (`admin-token`, `session:<id>` or `peer:<name>`); a name the body gives for itself is not used, and the surface the call came in on is not kept with the product.

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| Create | no screen yet | `POST /api/products` `{title, goal?, projects?, relations?, roadmap_plan?}` | `product_create` | none yet | none yet |
| Show one | no screen yet | `GET /api/products/get?ref=<id, uid or title>` | `product_get` | none yet | none yet |
| List | no screen yet | `GET /api/products?include_archived=1\|archived_only=1` | `product_list` | none yet | none yet |
| Change | no screen yet | `POST /api/products/update` `{ref, title?, goal?, projects?, relations?, roadmap_plan?}` | `product_update` | none yet | none yet |
| Archive | no screen yet | `POST /api/products/archive` `{ref, reason?}` | `product_archive` | none yet | none yet |

Reads need `autonomous:read` and changes `autonomous:write`. In an update, a field left out keeps its value and a list is replaced whole; an empty list clears it. A refused call changes nothing.

## The unattributed list

An **unattributed Automaton** is an Automaton that no release plan holds. The
list shows each one with the release and theme the migration's own rules would
file it under, so you can see what a migration would do and attach the work
yourself, one Automaton or many at a time. It only reads: it files nothing.

Each row carries the title, id, state, project and tags, plus
`suggested_release`, `suggested_theme` and `suggested_theme_source` when a rule
files it. An Automaton that an ordinary (not release) plan already holds shows
that plan as `holding_plan`: it cannot join a release plan until you detach it
from the plan that holds it, because a link is never overwritten. An Automaton
on an archived release plan counts as unattributed again. Pass the current and
next release labels to get suggestions against your own labels; the answer pages
with `limit` and `offset`.

**Attaching one Automaton** is the ordinary attach call. **Attaching many**
(up to 2000 ids per call) is the same call with a list: it answers with one
result line per id, `attached`, `already_attached`, `refused` (linked to a
different plan: the holder is named and nothing changes), `not_found`,
`placement_failed` or `failed`, and one refused id never stops the others. With
a theme, every attached item is placed in it; the theme must already exist in
the release plan. The CLI exits non-zero when any id was not attached.

| To | Web app | REST | MCP | CLI | Chat |
|---|---|---|---|---|---|
| List the unattributed Automata | the **Unattributed** chip and **Show unattributed** on the Plans sub-tab | `GET /api/plans/unattributed?project=&current_release=&next_release=&limit=&offset=` | `plan_unattributed_list` | `datawatch plan unattributed [--project P] [--current-release R] [--next-release R] [--limit N] [--offset N]` | `autonomous plan unattributed [project=P] [current=R] [next=R]` |
| Attach one Automaton | **Attach** on the row, choosing a release plan | `POST /api/plans/{ref}/attach` `{kind: "automaton", id}` | `plan_attach` | `datawatch plan attach <plan> --automaton ID` | `autonomous plan attach <plan> automaton <id>` |
| Attach many, optionally into a theme | tick rows or **Select all**, choose a release plan and optional theme, **Bulk attach** | `POST /api/plans/{ref}/attach` `{kind, ids: [...], theme?}` | `plan_attach_bulk` (`plan`, `ids`, `kind`, `theme`) | `plan attach <plan> --automaton a1 --automaton a2,a3 [--theme T]` | `plan attach <plan> automaton <id> <id>... [theme=T]` |

```
datawatch plan unattributed --project datawatch
datawatch plan attach "Release 11.0" --automaton a1 --automaton a2,a3 --theme Plans
```

The web app's bulk attach lists each refused row below the table with the
server's reason. Attaching and detaching write `plan_record_linked` and
`plan_record_unlinked` audit events as before.

## The warning for an Automaton with no plan

datawatch warns about an Automaton that no plan is linked to. It only warns:
approving, running, landing and releasing work as before, and nothing is held.
It covers Automata only, not tasks or sessions, and templates are left out. An
Automaton counts as linked when any plan holds it, release plan or not. Plan
records must be on; while they are off nothing is raised.

- **A new Automaton** gets one finding and one warn alert, `Automaton not linked
  to a plan`, which names it, its id and the attach command.
- **The finding** is titled `Automaton <id> is not linked to a plan` and is
  attached to the Automaton. There is one per Automaton, ever.
- **A daily pass** (also run when the daemon starts) raises a finding that is
  missing, with no alert. It sets the finding to `fixed` once the Automaton is
  linked, and reopens a `fixed` one if it is unlinked again. A finding you close
  as `wontfix` or `duplicate` is left alone.
- **A deleted Automaton's finding** is closed as `wontfix` by the next daily
  pass, if nobody has closed it and it still carries the title and the closing
  text the pass wrote. A finding you wrote or rewrote stays open. Nothing is
  closed while there are no Automata at all, or for an Automaton whose saved
  record is still on disk but could not be loaded. A close that fails is tried
  again by the next pass.
- **The first run** over Automata you already had raises one finding for each
  and one summary alert, `Automata not linked to a plan`, with the count. It is
  not sent again after a restart.
- **An Automaton with no project** cannot hold a finding. It is still alerted
  and counted, and gets its finding once it has a project.

```
datawatch plan attach <plan> --automaton <id>
```

## The model

Work is linked down in one chain: **plan**, then **Automation**, then
**Automata**, then tasks. A plan is the registry record of what you are working
on; an Automation is a named chain of Automata; an Automaton is one unit of
autonomous work. A finding attaches to a plan or to an Automaton. The word
*record* is only for what is stored (a plan, a registry row or a finding) and
for the **Records** page sub-tab of the project page.

## Settings

All under `autonomous.plan_records.`; change them with `PUT /api/config`,
`datawatch config set`, the chat `configure` verb or the MCP `config_set`
tool. They take effect at once, and a bad value is refused. In the PWA they
are in **Settings → Automata**.

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `true` | Master switch. While `false` every `/api/plan-records` route answers 404 and the PWA section hides. |
| `write_through` | `false` | Make the `registry_row` post-ship hook record the shipped row as a plan record. |
| `import_conflict_policy` | `suffix` | `suffix`, `rename` or `skip`; used when an import names no policy. |

## Storage and security

One JSON file per record under `<data dir>/plan-records/<kind>/<uid>.json`,
written through a temporary file and an atomic rename; the index is rebuilt
from the files when the store opens. With secure mode on, each record is
sealed with the same file sealing the other per-record data files use.
Exactly these fields stay readable without the key, so records can still be
filtered: `kind`, `project`, `state`, `id`, `uid`, `legacy_number`, and the
dates `created_at`, `updated_at` and `closed_at`. Everything else (title,
notes, older titles, links, Automaton ids, review fields, legacy source and
shipped version) is only inside the sealed payload. Without secure mode the
files are plain JSON. See [encryption](../encryption.md).

## Turning it off, and rollback

Set `autonomous.plan_records.enabled` to `false` (or leave `write_through` off
to keep the registry file as the hook's target). Records are kept on disk. The
switch hides the routes and the section but does not stop the once-a-day plan
status roll-up (see *Rolling plan status up from the work*); each status it
wrote is in the audit log as `plan_record_rolled_up` with the old status.
Removing the `plan-records` directory under the data dir discards every
record; the original files are never changed by an import, so re-importing
rebuilds them. One caveat: rows shipped by write-through while it was on exist
only as records, so copy them back into the registry file by hand before you
remove the directory.

## Still for the operator to review

Nothing here turns on by itself. These are yours to settle. The items from the roll-up,
rename and edit merge are also in
[the merge review](../plans/plan-rollup-rename-merge-review.md#operator-must-review) of
2026-11-20:

- **Records marked `needs_review`.** After the first real import, look through
  the records an import flagged and settle each one (rename, merge or accept).
- **Write-through.** `autonomous.plan_records.write_through` stays off until
  you turn it on. Decide when the registry hook should write records instead of
  editing `docs/plans/README.md`.
- **The old files.** `docs/plans/README.md` and the findings files stay in
  place as the read-only archive. Whether and when to clean them up is a later
  step you decide.
- **The arcs are deprecated, not removed.** After `datawatch plans migrate
  --apply` the project arcs still exist and still answer on
  `GET /api/projects/{name}/arcs`, the roll-up and `project_set_arcs`. Decide
  when the Projects page and your scripts move to the plans routes, and when the
  arcs may be cleared. Nothing deletes them for you.
- **Migration conflicts.** A title already taken by a record the migration did
  not make is left alone and listed as a conflict; rename one side by hand and
  run the migration again.
- **Migration needs-review rows.** Open rows with no derivable name are listed
  under *needs review* and are never created — not even on apply — and they are
  listed again on every run until they get a name. Give such a row a title (or
  a resolvable Automaton/Automation link) and run the migration again.
- **Backlog order.** Open rows with no Automaton and a derivable name become
  backlog plans ordered by their old row number. Check that this is the order
  you want.
- **The state chip sets.** The Plans browser, the Records sub-tab and the
  Registry and findings card now filter state with multi-select chip sets, and
  each remembers its picks in the browser that made them. Check that the chip
  labels — each state's name plus **All**, **Selected filters** and
  **Clear all** — read well in the languages you use.
- **The release migration, before you approve it.** Read the preview's
  `conflicts` (an Automaton another plan holds is never moved; detach it or
  leave it), `unplaced` (attached with no theme; place them by hand) and
  `skipped` (outside both releases; mark any you want filed) lists, and check
  the two release labels. The defaults are `10.0` and `11.0`; give your own
  labels if your releases are named differently. See *Migrating Automata to
  release plans*.
- **The row-plan conversion, before you approve it.** Read the `waiting` list,
  the `other_release_plans` notes and the release the backlog items go to
  (the current release label). See *Converting the row-plans*.
- **Building a release plan by hand.** Only REST and MCP (`plan_create` with
  `plan_kind` `release` and a `release` label) create one directly. The CLI, chat
  and the web app get release plans through the release migration. Decide whether
  you need a direct form on those surfaces.
- **Row links and backlog items.** The row-plan conversion is the only
  operator surface that creates them; there is no separate add, remove or list
  call for a plan's row links and backlog items yet.
- **Finding archived plans.** Only REST (`archived=` on the project plans list)
  and the web app's archived filter list archived plans. MCP, the CLI and chat
  list live plans, and an archived plan is restored by naming its id or title.
- **Audit names.** A theme change, a release migration change and a row-plan
  conversion change are written by the store under their own action names
  (`plan_record_theme_changed`, `plan_record_release_migrated`,
  `plan_record_row_plans_converted`), but the daemon's audit log records each as
  the generic `plan_record_updated`. Read `theme_op` or `op` in the details to
  tell them apart. Decide whether they should get their own audit actions.
- **Mobile apps.** Android and iPhone do not show plan records, release plans,
  themes, the migrations or the archive yet; that is tracked in the
  datawatch-app repository.
- **Editing a plan's status.** A plan's title and goal can be changed (see
  *Renaming a plan and editing its goal*), but no surface writes a plan's
  status after it is created. Decide where a status edit belongs.
- **Older titles pile up.** Every rename keeps the previous title as an older
  title so old references still resolve, and no surface removes one. Decide
  whether an older title should be removable, and whether another plan in the
  project may take a title an earlier plan used to have.
- **A rename does not rewrite text.** Notes, Automaton specs and chat history
  that quote the old title stay as written; they still resolve only through the
  older title. Decide whether a rename should offer to update them.
- **The roll-up sees recorded state, not live state.** See *Rolling plan status
  up from the work*. Decide whether the daily run should first refresh each
  link's state from the live Automata, and whether it should also run at daemon
  start.
- **Turning plan records off does not stop the daily roll-up.** The switch
  hides the routes and the section (404), but the daily run still rolls plan
  statuses up in the background. Decide whether the switch should stop it.
- **Ship-time roll-up needs write-through.** With `write_through` off, only the
  daily run and your own calls move a plan to `shipped`.

## If something looks wrong

- **404 from a plan record route, or the PWA section is missing.** Plan records
  are off: set `autonomous.plan_records.enabled` to `true`.
- **409 on a reference.** More than one record matches; repeat with an id.
- **Import refuses the project.** Register the alias first (Projects sub-tab or
  `datawatch projects upsert`), and check its directory is under an allowed
  project root.
- **A shipped row did not appear.** Check `write_through` is on and the hook
  result in the merge run; with it off the hook edits the README as before.
- **A theme call says the plan is not a release plan.** Themes belong to release
  plans. Create one with `plan_create` (`plan_kind` `release`) or run the
  release migration, which makes `Release <label>` plans for you.
- **A migration or conversion answers 400 about the preview id.** A written run
  needs the preview id of a preview you read. Run the preview, read it, then
  approve with that id.
- **A migration or conversion answers 409 about a stale preview.** The plans, the
  Automata or your marks changed since the preview. Run the preview again.
- **An Automaton is refused in an attach or listed under `conflicts`.** Another
  plan holds it and the reply names that plan. Detach it there first
  (`datawatch plans detach`), then attach it.
- **A plan vanished from the lists.** It may be archived. Ask for archived plans
  (`archived=include` on REST, the archived filter in the web app) and restore
  it; nothing was deleted.
- **Archive is refused for a protected plan.** The plan you named as protected
  still holds Automata. Choose another plan to archive, or detach its Automata
  first.
- **A state filter seems stuck or surprising.** Its picks are remembered in
  the browser that made them, separately for the Plans browser, the Records
  sub-tab and the registry card — on the browser, never the daemon, and in no
  other browser. Pick the group's **All** chip to clear the whole set; a
  picked chip clears itself when picked again.

## Building plans from arcs and rows

`datawatch plans migrate` prints the server summary line verbatim — created
(would create in a preview), linked, already present, history without an
Automaton, needs review and conflicts — and then lists each kind, with a
section headed `Needs review (N, not made into plans):` and the existing
`History without an Automaton (N, not made into plans):` section. `--json` is
unchanged and carries `needs_review`. For each conflict the answer also says
which plan or record already holds the item (`held_by`) and what the migration
would have changed (`would_change`); nothing of it is written. A second apply
changes nothing.

A plan groups work to come and links down to Automations and Automata. The
migration builds plans from what you already have:

- Every project arc becomes one plan: the title and goal come from its
  Automation, the arc priority becomes the plan order, the arc state
  (planned, active, done) becomes the plan state, and the plan links to that
  Automation.
- Every registry row whose text or links name an Automaton or Automation id
  becomes a plan linked to it, so long as a name can be derived (from the row,
  or from the named item); a row that names one but gives no name at all is
  listed under *needs review* instead. The plan is titled `Plan: <row title>`,
  because a title is unique inside a project and the row keeps its own. See
  *How a plan gets its title* below.
- Every open row that names none and has a derivable name becomes a backlog
  plan, ordered by its old row number. A closed row that names none is left
  out of the plans and listed under *history without an Automaton*.

It previews by default. Read the lists (would create, would link, left alone,
conflicts) and the two sections for the rows that never become plans (history
without an Automaton, needs review), then apply:

```
datawatch plans migrate            # preview, writes nothing
datawatch plans migrate --apply    # write
```

Every plan the migration makes carries a `migrated-from` link naming its source,
so a second apply finds it again and changes nothing. An Automaton or
Automation already linked to a plan is left where it is and reported as left
alone; a title already taken by a record the migration did not make is reported
as a conflict and left alone. No arc, row or config key is deleted. An apply
writes one audit event (`plan_record_imported`, subject `plans migrate`) besides
the event for each plan and link it writes.

### How a plan gets its title

Some registry rows hold a status note where the title should be, for example
`done, shipped in 9.5.92 (PRD 332c0001)`. The migration does not use such text
as a name. For each row it looks at the row's title text, then at its
`Description`, `Summary`, `Goal` or `Title` column if the row has one, and takes
the first one that reads like a name:

- Leading status words (`done`, `shipped`, `failed`, `blocked`, `not started`
  and the like) are dropped, so `Done: Fix the retry check` becomes
  `Plan: Fix the retry check`.
- The title is one line and at most 100 characters, `Plan: ` included.
- Text that is only a status note, or starts with a PRD id or a version, is not
  a title. If nothing in the row is a title but the row names an Automaton (or
  an Automation), the plan takes that one's own title, on one line, at most 100
  characters with `Plan: ` included. A description gives only its first clause, and the status column is never
  used. A row with neither a name nor a linked Automaton (or Automation) to
  take a name from is listed under `needs review` in the preview
  (`needs_review` in the result) and is not created on apply; give the row a
  title and run the migration again.
- The row's status is kept as the plan's status; a done row becomes a finished
  plan.

The command then prints a titles line, `titles derived N, from linked
Automaton K, fell back M`: how many of the plans this run makes got a title
from their row, how many took the title of the Automaton or Automation the row
names, and how many rows gave no name at all (the rows listed under
`needs review`, which are never created). A plan that already exists is never
renamed, and it is counted in none of them, so on a second run the first two
counts read 0. The fell-back count is the exception: because those rows were
never created, the next run lists them under `needs review` again and counts
them again, until a row gets a name.

## Reading plans

The plans read routes show a project as plans in priority order. They need
`autonomous:read`, answer 404 while plan records are off, and page every list
with `limit` (default 50, most 500) and `offset`.

- `GET /api/projects/{name}/plans` lists the plans that have at least one
  Automaton. Each row has the title, goal, state, progress (Automata done out of
  total, with a whole-number percent for a bar), points, the ids of its
  Automations and Automata, and a `next` marker. Plans with no Automaton yet are
  in the `backlog` group, which pages with `backlog_limit` and `backlog_offset`.
- `GET /api/projects/{name}/overview-summary` is the small answer for the top of
  the project overview: header, overall progress and points, one line per active
  plan with its state and progress, what is next, and counts of plans, registry
  rows and findings by state.
- `GET /api/plans/{ref}/automata` lists one plan's Automata in run order:
  completed first (oldest completion first), then built, then running, then next, then
  blocked, then held. Blocked and held Automata are shown and marked `skipped`;
  the next marker never lands on them.
- `GET /api/plans/{ref}/tasks` lists the plan's tasks. Call it when a plan is
  expanded. It is the one plans read that opens Automaton records, and only for
  the plan you asked about.
- `GET /api/plan-records/browse` lists every registry row and finding with the
  plan and Automata each links to. Filter with `q` (words in the title), `kind`,
  `state` and `project`. The `state` filter takes one state, or a
  comma-separated list of them; without a `kind` a state of either kind is
  admitted, with a `kind` only the states of that kind, and a state neither
  vocabulary knows is refused naming the valid states.

Points are usage points, never dollars; an Automaton with no figure counts as 0.
The lists read the plan-record summary index, so they stay fast with thousands of
records. The older `GET /api/projects/{name}/arcs` and the `arcs` field of the
roll-up still answer, with the same arcs data and a `plans` list added; they are
deprecated.

## The Plans browser

The **Plans** page sub-tab of a project shows plans in priority order, each with
its goal, state, a progress bar of finished Automata and its points, then a
**Backlog** group of plans with no Automaton yet. Open a plan to see its
Automations, its Automata in run order (with the **Next** marker, skipping
blocked and held Automata), its tasks (read only when the plan is opened, with
**Load more**), and the findings and registry rows linked to it with their old
row numbers. The up and down buttons reorder plans and a plan's Automata;
**Create plan** adds one, and the attach controls link an Automaton, an
Automation or a finding by id. A plan's status shows beside its title with a
**set by hand** badge when the status was written by hand and nothing is linked, and an open plan has
**Rename** and **Edit goal** (see *Renaming a plan and editing its goal*). The search box covers plan, Automaton, registry
row and finding titles and the state filter narrows by plan state — the state filter
is a multi-select chip set: no chip picked means all states, several picked mean a plan
matches *any* of the picked states, a second tap on a picked chip removes exactly that
one, and the group's **All** chip, active while nothing is picked, clears the whole set;
reordering is off while either is in use. The state picks are remembered in this
browser, separately from the other state filters. Which plans are expanded is remembered in this
browser only. The **Overview** page sub-tab starts with a summary (active
plans, what is next, counts), and the **Records** page sub-tab lists every
registry row and finding. The controls call the routes in the next section.

On an open plan, each Automaton, Automation and finding row has **Remove** and
**Move to another plan**. Registry rows have neither.

- **Remove** detaches the item from the plan, at once and without a confirmation.
  A refused detach changes nothing.
- **Move to another plan** offers every plan of the project that is not archived,
  except the one the item is in, including plans not loaded on the page yet.
  **Move** detaches the item and then attaches it to the chosen plan. If the
  detach is refused, nothing is attached.
- If the chosen plan refuses the item, the item is put back into the plan it came
  from, an Automaton at its earlier place in the run order, and an Automaton or
  Automation in its earlier theme. The refusal stays on the page. If putting it
  back fails too, both messages are shown and say the item is now in no plan.
- An Automation goes back last in the plan's list of Automations, and an item
  goes back last in its theme. A finding goes back attached to the plan itself,
  also when it was attached to one of the plan's Automata before.

For release plans the Plans browser adds, in order: a **Release** badge and the
release label on each release plan (release plans are listed first); a
**Themes** section inside an open release plan (add, rename, delete, place,
unplace and move themes, with the **Unplaced** group below); **Archive** (with a
reason) and **Restore**, and a filter that shows live plans, live plus archived
plans, or archived plans only; the **Unattributed** chip with **Show
unattributed**, per-row **Attach** and **Bulk attach**; the **Release migration**
panel (preview, read, approve); and the **Row-plans migration** panel. Each
control calls the same route as the other surfaces; the sections are described
in *Release plans and themes* and after it.

## Ordering and linking plans

Every change below is on the web app, REST, CLI, MCP and chat (reading the ordered list is not in MCP). A plan is named by its id or its title.
They need `autonomous:write` for a federated peer and answer 404 while plan
records are off.

| To | Web app | REST | CLI | MCP | Chat |
|---|---|---|---|---|---|
| See a project's plans | Plans sub-tab | `GET /api/projects/{name}/plans` | `datawatch plans list <project>` | not in MCP; `plan_record_list` lists the plan records | `autonomous plan list <project>` |
| Create a plan | **Create plan** | `POST /api/plans` `{project, title, goal}` | `datawatch plans create <project> <title> [--goal TEXT]` | `plan_create` | `autonomous plan new <project> <title...>` |
| Rename a plan | **Rename** on an open plan | `PATCH /api/plans/{ref}` `{title}` | `datawatch plans rename <plan> <new title>` | `plan_rename` | `autonomous plan rename <plan> <new title...>` |
| Edit a plan's goal | **Edit goal** on an open plan | `PATCH /api/plans/{ref}` `{goal}` | `datawatch plans edit <plan> --goal TEXT` | `plan_edit` | `autonomous plan edit <plan> goal <text...>` |
| Reorder plans | up and down buttons | `PUT /api/plans/order` `{plans: [...]}` | `datawatch plans reorder <plan>...` | `plan_reorder` | `autonomous plan move <project> <plan> <position>` |
| Reorder a plan's Automata | up and down buttons on an open plan | `PUT /api/plans/{ref}/automata/order` `{automata: [...]}` | `datawatch plans reorder-automata <plan> <automaton>...` | `plan_reorder_automata` | `autonomous plan move <plan> automaton <id> <position>` |
| Attach | **Attach** controls | `POST /api/plans/{ref}/attach` `{kind, id}` | `datawatch plans attach <plan> --automaton\|--automation\|--finding ID` | `plan_attach` | `autonomous plan attach <plan> <kind> <id>` |
| Detach | **Remove** on a row of an open plan (**Move to another plan** detaches, then attaches) | `POST /api/plans/{ref}/detach` `{kind, id}` | `datawatch plans detach <plan> --automaton\|--automation\|--finding ID` | `plan_detach` | `autonomous plan detach <plan> <kind> <id>` |

Reordering plans: the plans you list take positions 1 to n in that order and
every other plan follows in its old order. A plan that does not exist, or one
listed twice, fails the whole call and nothing changes. Reordering a plan's
Automata must list every Automaton of the plan once. The answer shows the run
order and the **next marker**. The next marker skips blocked and held Automata,
so moving a held Automaton to the front does not make it run next; it stays
shown, marked skipped, until it is released.

Attaching checks the id first: an unknown Automaton or Automation answers 404.
A link is never replaced. An Automaton or Automation already linked to another
plan, or a finding already attached elsewhere, answers 409 and names where it
is; detach it first, then attach it. Attaching the same item to the same plan
again changes nothing. A detach must name the plan the item is in, so it can
never reach into a different plan.

### Renaming a plan and editing its goal

A plan can be renamed and its goal edited from every surface in the table above.
Both go through one route, `PATCH /api/plans/{ref}`, whose body holds `title`,
`goal` or both; a field left out is left alone, and a request with neither is
400.

- **A title** is trimmed, must not be empty, is one line and is at most 100
  characters (characters, not bytes). A title that breaks that is 400. A title
  another record in the same project already uses is 409, and the message names
  the record that has it (`the title "Alpha" is already used in project acme by
  "Alpha" (alpha-1)`), the same as when a plan is created. Giving a plan the
  title it already has changes nothing.
- **The old title is kept as an older title**, so an old reference, a link in a
  note or `plan attach <old title>` still finds the plan. A change of letter case
  alone adds no older title.
- **A renamed plan keeps its name.** The plan is marked as titled by hand, so a
  rename survives a second `datawatch plans migrate --apply`: the migration
  leaves the title you chose and does not put the old one back.
- **A goal** is trimmed and is at most 2000 characters. An empty goal clears it
  (REST, CLI `--goal ""`, MCP and the web app; chat refuses an empty goal so a
  stray message cannot wipe one).
- The whole request is checked before anything is written: a bad goal does not
  leave a rename behind.
- Each change is written to the audit log (`plan_renamed`, `plan_goal_edited`)
  with the old and new value and who made it. A federated peer needs
  `autonomous:write`.

In the web app, open a plan on the Plans sub-tab. Its detail shows the status
and, when the status was written by hand and nothing is linked, a **set by hand**
badge (the same badge is on the plan's row in the list). **Rename** and **Edit goal** open one inline
editor each. The editor shows a character counter (100 for a title, 2000 for a
goal), refuses an empty, multi-line or over-long title as you type, and shows the
daemon's own message in place when it refuses, for example the plan that already
has the title. What you typed stays until you save or cancel; Enter saves a title
and Escape cancels.

`datawatch projects arcs <name>` and the `project_set_arcs` tool stay as
deprecated aliases. The CLI prints a note and runs the plans list; in chat,
`arcs` is accepted in place of `plan` (`autonomous arcs list <project>`).

## Rolling plan status up from the work

A plan's status follows the work linked to it. The roll-up looks at the state
last reported for each linked Automaton and Automation and derives the status:

| Linked work | Plan status |
|---|---|
| none linked | left alone (a status set by hand stays) |
| any item failed or blocked | `blocked` (it wins over running) |
| any item running | `open` |
| every item shipped | `shipped` |
| every item finished | `done` |
| anything else (some waiting, held, or built and not yet landed) | `open` |

Linked work decides. A status that someone set by hand is replaced by the roll-up
as soon as the plan has linked work, and the hand value is kept as a note
(`hand_state`), not as the status. Work that is built but not yet landed
(`built_awaiting_proof`, shown as **Built, awaiting proof**) is not next and does
not count as done, so a plan whose Automata are all built reads `open`. A plan on
hold stays on hold. A plan with nothing linked keeps the status written by hand.
A plan list marks it:
`datawatch plans list` and chat `plan list` print `(by hand)` after the status,
and REST and MCP carry `set_by_hand: true` next to `state` on the plan list, on
the plan header of the Automata and tasks reads, and on `plan_record_get` and
`plan_record_list`. A plan on hold is listed with what the roll-up would have
written (`set_by_hand_kept`) and changed nothing. Plans the daemon makes (a create,
a migration) are not by hand, so they roll up. The web app shows a **set by hand**
badge beside the status only on a plan with nothing linked.

| To | REST | CLI | MCP | Chat |
|---|---|---|---|---|
| Preview what would change | `GET /api/plans/rollup?project=&dry_run=true` | `datawatch plans rollup --dry-run [--project P]` | `plan_rollup` with `dry_run` true | `autonomous plan rollup dry-run [project=P]` |
| Apply it | `POST /api/plans/rollup` `{project?, dry_run?}` | `datawatch plans rollup [--project P]` | `plan_rollup` | `autonomous plan rollup [project=P]` |

A preview never writes: the GET route refuses `dry_run=false` with 400, and a
`POST` with `{"dry_run": true}` (or `?dry_run=true`) previews too. Without a
project every project is rolled up; a project must be a registered alias. Each
change in the answer names the plan (title first, then id), the status it has,
the status it gets and the reason; `changed` counts the plans written (or that
would be) and `kept` the plans on hold left alone. A plan that becomes closed
gets its closed time, and one that becomes open again loses it. Each write goes
to the audit log as `plan_record_rolled_up` with the actor `rollup`, carrying the
old status, the new one and the reason.

**What it reads.** The roll-up does not ask the running Automata. It reads the
state each link last had on the plan: the state seen when the Automaton or
Automation was attached, and `shipped` when the merge pipeline records the
Automaton as shipped. A link whose Automaton has since failed, blocked or
started running still counts with its old state until it is attached again or
ships. Run a preview before you trust a `blocked` or `open` answer, and attach
the item to the same plan again to refresh the state the plan holds about it.

**When it runs by itself.** Three triggers, and only these:

- The daemon rolls every plan up once a day. The 24 hours count from daemon
  start; there is no run at start, so a daemon restarted more than once a day
  never reaches it. The log line `[plans] daily reconcile changed N plan
  status(es)` appears only when something changed.
- When an Automaton is recorded as shipped, the plan it is linked to rolls up.
  This runs from the write-through registry hook, so it needs
  `autonomous.plan_records.write_through` on (see *What happens when an
  Automaton ships*). An Automaton that is not linked to a plan changes nothing.
- When you call the roll-up yourself, as in the table above.

A plan with no linked work is left alone on every trigger. The roll-up needs
`autonomous:write` for a federated peer to apply and `autonomous:read` to
preview, and answers 404 while plan records are off.
