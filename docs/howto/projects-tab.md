---
docs:
  index: true
  topics: [projects, project-record, arcs, priority, state, target, lanes, weekly-share, retention, progress, history, timeline, project-link, project-membership, automata-without-a-project, backfill, set-project, project-source, loading, cache, retry, performance, header scope, scope button, scope modal, filter active]
exec_steps:
  - tool: project_list
    description: List the registered projects. Each entry carries its directory, its default backend and its stored policy. Read-only
    args: {}
    read_only: true
  - tool: project_rollup
    description: Read one project's roll-up. Plans in order with their Automata, task progress, cost in points and throughput over the window. Read-only
    args: {name: core-api, window: 7}
    read_only: true
  - tool: project_history
    description: Read one project's history, newest first, one page at a time. Finished and archived Automata, daily progress and Gantt rows. Read-only
    args: {name: core-api, limit: 20}
    read_only: true
  - tool: project_timeline
    description: Read when each plan, Automaton and task of one project started and finished, one level at a time (plans by default). Work still running has no last time. Read-only
    args: {name: core-api, level: arcs}
    read_only: true
  - tool: project_policy_effective
    description: Read the effective policy of one project and the tier that supplies each setting. Read-only
    args: {name: core-api}
    read_only: true
  - tool: project_upsert
    description: Set the record fields of a project. An absent record field (owner, target, lane defaults, weekly share, the description and the default backend) keeps its stored value; an explicit empty value clears the field you sent
    args: {name: core-api, dir: /srv/projects/core-api, owner: platform-team, target: {name: "Core API 2.0", definition_of_done: "All v1 endpoints served by v2 and the v1 routes removed"}, lane_defaults: {lane: gpu, backend: claude-code, model: qwen3.8:27b}, weekly_share: 40, branch_retention_days: 14}
  - tool: project_set_arcs
    description: Deprecated old name and plan list (arcs); the registry plan records replace it (see plan_migrate). Replace the ordered plan list of a project. The array order is the plan order; each plan has an automation id, a priority and a state (planned, active or done). Sending an empty list clears the plans
    args: {name: core-api, arcs: [{automation_id: a1b2c3d4, priority: 1, state: active}, {automation_id: e5f6a7b8, priority: 2, state: planned}]}
  - tool: autonomous_prd_set_project
    description: Set or clear the explicit project link of an Automaton. The project must be a configured project name; an empty project clears the link. Only the Automaton record changes and the change is written to its decision log
    args: {id: a1b2c3d4, project: core-api}
  - tool: autonomous_project_link_backfill
    description: Report which Automata with no project link belong to the datawatch project. The default is a dry run that writes nothing; pass apply true to write the links
    args: {apply: false}
    read_only: true
---

# How-to: the Projects sub-tab

The **Projects** sub-tab is where you look at one project as a whole. It gathers
the project's plans (the ordered Automations the project works through), the
Automata and sessions under each plan, progress in points, an expandable Gantt
timeline where an Automaton's bar spans its first task start to its last task
end, a focus view per Automation, the finished history, and the events that
belong to it. The policy and the merge pipeline that apply to it are no longer
displayed on the page: the link next to the project name opens the policy
section in Settings, and the merge pipeline reads from its group in the same
Automata settings card (see step 6 and [Precedence of the project
policy](#precedence-of-the-project-policy)). Use it to answer "where does this
project stand, what is next, and what did it cost" without opening each
Automation.

Projects is the first sub-tab of the **Automata** view, to the left of
**Automation**. The sub-tab order is **Projects**, **Automation**, **Automata**,
**Events**, **Templates**. It is not a tab of its own in the bottom navigation.

Once you pick a project, its page is split into its own strip of **page
sub-tabs** (labelled **Project sections** for screen readers), and only one body
shows at a time: **Overview**, **Plans**, **Records**, **Gantt**, **Unassigned**,
**History** and, when there is something to show, **Events**. They are the
sub-tabs of one project's page, not of the Automata view; this guide says "page
sub-tab" for them and "sub-tab" for **Projects** itself. See
[The page sub-tabs](#the-page-sub-tabs).

The sub-tab shows what the daemon holds and links to the Settings entries where
you change things. It also has a **Manage projects** block where you add, edit and
remove a project (its name, directory, description and default backend) without
leaving the page; see [Manage projects in the web app](#manage-projects-in-the-web-app).
The rest of the project record (owner, target, plans, lane defaults, weekly share,
branch retention, major trigger) is changed from the CLI, REST, MCP and the comm
channel, as shown below.

Four words are used in this guide for work, and only these four:

- **Automaton**: one unit of autonomous work.
- **Automata**: more than one Automaton.
- **Automation**: a named chain of Automata, run in order.
- **Plan**: the registry record of what you are working on. A plan links down:
  plan, then Automation, then Automata, then tasks. A finding attaches to a plan
  or to an Automaton. The word *record* is used only for what is stored (the
  registry rows and findings) and for the **Records** sub-tab. The older project
  plan list (arcs) is deprecated in favor of plan records: `datawatch plans migrate`
  previews plans built from that list and the registry rows, and `--apply` writes
  them; the older routes keep answering meanwhile. See
  [plan-records.md](plan-records.md#building-plans-from-arcs-and-rows).

```
Project  "core-api"
 ├─ Plan 1 priority 1  active   ── Automation a1b2c3d4 ── Automata ── tasks ── sessions
 ├─ Plan 2 priority 2  planned  ── Automation e5f6a7b8 ── Automata ── tasks ── sessions
 └─ Unassigned Automata (of this project, held by no plan)
```

## Base requirements

- A running daemon you can reach from the web app, the CLI, MCP or a comm channel.
- The Automata features enabled. The Projects sub-tab reads the autonomous store, so
  with Automata off the roll-up and history report "Automations are not
  available" (HTTP 503 on the API).
- At least one project registered as a **project alias**: a name, an absolute
  directory and, optionally, a default backend. Sessions and Automata refer to a
  project by its alias.
- Read access for the reads (the autonomous read capability for a federated
  peer), and write access for every change below.

## Setup

1. **Register the project.** Give it a name and an absolute directory. The alias
   is what every surface uses afterwards. In the web app you can do this with the
   **Manage projects** form on the Projects sub-tab (see
   [Manage projects in the web app](#manage-projects-in-the-web-app)); the CLI form is:

   ```bash
   datawatch projects upsert core-api --dir /srv/projects/core-api --backend claude-code --description "Public REST API"
   ```

   > `projects upsert` replaces the project's policy tier with the policy it is
   > sent, which is none. Use it to create the alias. To change one record field
   > later, use `datawatch projects set` or `datawatch projects arcs`, which keep
   > the stored policy. If the project has a policy you want to keep, set it with
   > the policy verbs in [project-automation-policy](project-automation-policy.md)
   > after you upsert.

2. **Open the sub-tab.** In the web app choose **Automata** in the bottom
   navigation, then **Projects**, the first sub-tab on the left. The old
   Projects link and the `#projects` address open the same sub-tab. The
   **Project** picker at the top lists **Overview** and every registered
   project. Pick `core-api`. On a phone the Automata sub-tab bar scrolls
   sideways; the header title reads **Projects** in its short form so it stays on
   one line (see
   [Tab strips at phone width](navigation-mobile-fit.md#tab-strips-at-phone-width)).
   The whole page also stays inside the screen width on a phone: the picker and
   the **Show empty** checkbox wrap onto their own line, long event lines, paths
   and card text wrap, and wide code or table content scrolls inside its own box
   instead of widening the page. Only the page sub-tab strip scrolls sideways.
   This picker is the header scope seen from inside the page (see
   [The header scope button](#the-header-scope-button)), so the Inbox count
   follows it too: with a project picked it counts only that project's items,
   and under **Overview** it counts all projects (see
   [What the Inbox counts](automation-tab.md#what-the-inbox-counts)).

3. **Fill in the record.** Set the owner, the target and the lane defaults, then
   the plans. Each step is shown in the walkthrough.

## The header scope button

The fixed app header carries a **scope button** (`id="headerScopeBtn"`, a funnel
icon) that replaces the old project and plan selectors. The scope is what the
Automata pages are filtered to: **All**, one **project**, or one **plan** of a
project (a plan is one of the project's plans; choosing it implies its project).
It sits next to the [server icon button](multi-servers.md#switch-between-servers-header-server-button)
in the same compact header, and the layout checks for both buttons are in the
[Operator review](multi-servers.md#operator-review) checklist on that page.

- **Where it shows.** Only on the **Automata** view, on every one of its
  sub-tabs (Projects, Automation, Automata, Events, Templates). On every other
  page it is hidden, and the scope you chose is kept while it is hidden.
- **The badge.** While a project or plan is chosen a small dot sits on the icon
  (its text, **Filter active**, is read out by screen readers); with **All**
  chosen there is no badge.
- **Its name.** The button's tooltip and accessible name read
  **Scope: \<label\>**, where the label is **All**, the project name, or
  *project / plan*. A plan is labelled with its Automation's name, else the
  title of the plan record that lists it, else its Automation id.
- **On a phone** only the icon (and the dot) show, so the header does not wrap.

### Choose a scope

Press the button to open the **Scope** window. It is a dialog like the server
window: keyboard focus moves into it (onto the active row), **Tab** stays inside,
and **Escape**, **Close** or a click outside closes it and returns focus to the
button. A **?** link in its title opens this page.

1. The first row is **All**.
2. Under **Project** is one row per registered project. A project with no plans
   is chosen at once and the window closes.
3. A project that has plans opens them under **Plan** when you pick it: **All
   plans** first (the project as a whole), then one row per plan. Choosing a plan
   row applies it and closes the window. When a plan scope is already active the
   window opens with that project's plans showing.
4. The current choice is marked, and a line at the bottom says the Templates
   sub-tab is shown for every project and plan.

While the project list is still loading the window shows a loading mark; if the
list cannot be read, the window says so and **All** still works.

### What the scope changes

| Scope | What changes |
|---|---|
| **All** | Nothing is filtered; pages are exactly as before |
| A project | The Projects pages (Overview, Plans, Records, Gantt, Unassigned, History, Events), the Automata list, the Events sub-tab, the Inbox and the Automations list show only that project's work |
| A project and a plan | The same, narrowed to the plan's Automation, its Automata and the plan records that list it. The plan has no unassigned Automata (the page says so), and the History page keeps only the plan's finished Automata, because the daily snapshots belong to the whole project |

When a project or plan is chosen, a **Filtered to \<scope\>** banner with a
**Clear** button sits at the top of each filtered page. **Clear** sets the scope
back to **All** at once, and so does the **All** row in the window.

Pages that are not per project are not filtered and say so in a one-line note,
shown only while a scope is active: the **Templates** sub-tab (**Templates are
shown for every project and plan.**) and the global Automation sub-tabs
(**Resources**, **Progress and cost** and **Housekeeping**: **This section
applies to every project and plan.**). Details for each page are in
[Automation tab](automation-tab.md#the-header-scope-on-the-automation-sub-tabs),
[Automata Events](automata-events.md#the-header-scope-and-the-events-stream) and
[Automata timeline](automata-timeline.md#the-header-scope-and-the-project-timeline).

### Remembered per device, and the address

The scope is remembered per browser (local storage key `dw_scope`; nothing is
stored on the daemon, and no setting or restart is involved). If local storage
is blocked, the scope lives in memory until you reload.

On the Projects sub-tab the scope also shows in the address, and an address can
set it:

| Address | Scope |
|---|---|
| `#projects/<name>` | The project, on its Overview page |
| `#projects/<name>/<subtab>` | The project, on that page (`plans`, `records`, `gantt`, `unassigned`, `history` or `events`) |
| `#projects/<name>?plan=<automation-id>` and `#projects/<name>/<subtab>?plan=<automation-id>` | The project narrowed to that plan, on that page |
| `#projects` | **All** (the cross-project Overview); opening it clears the scope |

The address is rewritten without adding a browser history entry whenever the
scope or the page sub-tab changes. A plan appears in the address only for the
project the page is showing. With no address at all, the remembered scope is
kept.

A saved project that has since been removed, or a plan that is no longer one of
the project's plans, falls back to **All** (or to the project, for a missing
plan) once the project list has loaded, and the fallback is saved. A project list
that fails to load never clears the scope.

### The in-page project picker stays in sync

The **Project** picker at the top of the Projects sub-tab is the same scope seen
from inside the page. Picking a project there sets the scope to that project (no
plan), and picking **Overview** sets it to **All**; picking a project or plan in
the header window changes the picker, the page and the address together. The
scope is the one source of truth, so the picker, the button's label and badge, the
banner and the address never disagree.

## Manage projects in the web app

**Manage projects** is a collapsible block on the Projects sub-tab, under the
project picker. It is open when there are no projects, while you edit one and when
an error is showing; otherwise it is collapsed.

| To do this | Do this |
|---|---|
| Add a project | Fill in **Name**, **Directory (absolute path)** and, if you want, **Description** and **Default backend**, then choose **Add project**. Name and directory are required; the page says "Enter a project name." or "Enter the project directory." when one is missing |
| Edit a project | Choose **Edit** on its row. The form switches to "Edit project <name>", with the name read-only and the stored directory, description and default backend pre-filled. Change what you want and choose **Save changes** — a new description is stored, taking the place of the old one in the list and the project page, and a directory or backend change never blanks it — or **Cancel** |
| Remove a project | Choose **Remove** on its row and confirm. Only the project record is removed. Running sessions and Automaton work are not stopped, and the directory is not touched |

After a save or a remove the list and the picker reload and the page shows
"Project <name> saved." or "Project <name> removed." If the daemon refuses the
change, its message is shown above the form and nothing is changed. Removing the
project you are viewing returns the picker to **Overview**.

Editing changes only the directory, default backend and
description, so its policy, plans, owner, target and other record fields keep
their stored values. The block is the web form of `POST /api/projects` and
`DELETE /api/projects/{name}`; the same actions are on the CLI, MCP and comm
channel below.

With no projects the picker area reads "No projects yet. Add your first project
with the form below." and the form is open, so setup starts there.

## Walkthrough: from an empty project to a working page

This walkthrough uses the CLI. Each step has the matching REST, MCP and comm
form under [All the options](#all-the-options).

### 1. Read the project record

```bash
datawatch projects get core-api
```

You see the directory, the default backend, the stored policy, the record fields
that are set and the plans. Nothing is written.

### 2. Set the record fields

Only the flags you pass change. Everything else keeps its stored value.

```bash
datawatch projects set core-api --owner platform-team --repository example-org/core-api --default-branch main
datawatch projects set core-api --target "Core API 2.0"
datawatch projects set core-api --weekly-share 40 --branch-retention-days 14 --major-trigger milestone
```

Expected output: the daemon's JSON answer `{"status":"ok","name":"core-api"}`.

`--target` sets the target **name**. The **definition of done** and the **lane
defaults** have no CLI flag yet; set them with REST or MCP (step 5).

### 3. Replace the plan list

> Deprecated: this older plan list (arcs) is replaced by the registry plan records. Run `datawatch plans migrate` to preview plans built from it; see [plan-records.md](plan-records.md#building-plans-from-arcs-and-rows). This step keeps working until you retire the older plan list.

A plan is an Automation in the project's order. `--set` takes `id:priority:state`
entries, comma-separated. The state is `planned`, `active` or `done`; an empty
state means `planned`. The lower priority runs first on the page.

```bash
datawatch projects arcs core-api --set a1b2c3d4:1:active,e5f6a7b8:2:planned
datawatch projects arcs core-api
```

The first command replaces the whole list; it does not add to it. The second
prints the stored plans in order. Send `--set` with an empty value to clear them.

### 4. Read the roll-up

```bash
datawatch projects show core-api
```

`show` prints the record followed by the roll-up: plans in order, the Automata
under each plan with their task progress, cost in points and throughput over the
last seven days. Ask for another window through REST or MCP (`window`, 1 to 365
days).

The roll-up is read from a short in-memory summary of each Automaton, not from
the full records, so how long it takes to open does not grow with the amount of
spec and task text an Automaton holds. The finished roll-up is also kept per
project and window, so a second read of the same project does no work. Any
change to an Automaton (a task finishing, a status change, an edit) rebuilds it
on the next read, and so does a change to the project's directory or plans or to
the Automation list. Nothing is configured for this: there is no setting to turn
it on or off, and the answer is the same as before. `generated_at` in the
response is the time the roll-up was last built, so a repeat read can show an
earlier time than now while nothing has changed. The timeline, History and
daily progress counts are read from the same summary.

Throughput counts an Automaton as finished when it is completed, when it is
cancelled or archived and its work branch is already on the project's default
branch, or when it carries a shipped record. Its finish time is the merge or ship
time when known, else its last update. A task counts from its own completion time
in the window, whatever the Automaton's final status, and never twice.

Costs are **points** from the billing profile, never API dollars. A project with
no priced Automaton shows the note that the backends are not on a bundled plan.

### The page opens at once and refreshes in the background

The Projects page does not wait for the daemon before it shows something. When
you open it, it draws the **last good data** for the project from this browser
straight away, then asks the daemon again in the background and redraws only
what changed.

- **A saved copy is on screen.** Each card that came from the saved copy carries
  a small **Refreshing…** line until the background request has finished. It is
  never presented as current while it is still being checked. When the answer
  arrives and nothing changed, nothing is redrawn.
- **Nothing saved yet.** The first time you open a project on a device, each
  card shows a grey loading placeholder until its own data arrives.
- **Every card loads on its own.** The plan cards, the Automata without a plan,
  the Automata without a project, the totals, the throughput, the Gantt and the
  Plan each have their own **loading state**. They all start at once, and a slow
  card never holds up the others.
- **A card that fails has its own retry.** A failed card shows a red error line
  with the reason and a **Retry** button on that card only. **Retry** sends the
  request for that one card again; the other cards keep what they show. Cards
  that already hold good data keep it on screen while a refresh is failing.

If the browser blocks its storage, the page still works; it simply loads on each
visit. Changing the project drops the saved roll-up of the project you left. See
[automata-tab-loading.md](automata-tab-loading.md) for the same behaviour on the
Automata list.

### How fast the roll-up is, and what keeps it fast

The roll-up is read from the daemon's summary of each Automaton and is cached
**per project**. The cache entry is for one project and one window, and it is
refreshed when **any member changes**: a task finishing, a status change or an
edit of any Automaton in the project, a change to the project's directory or
arcs, or a change to the Automation list. A project nobody touched is answered
from the cache without rebuilding.

The measured targets, for a daemon holding 700 Automata:

| Read | Target |
|---|---|
| Roll-up, warm (the same data as the last read, answered from the cache) | under 300 ms |
| Roll-up, cold (the first read after a change, rebuilt from the summary) | under 1.5 s |
| Automata list, default response | under 300 ms and 2 MB |

The targets are checked by the performance test and `scripts/perf-rollup-check.sh`,
which run against a generated store of 700 Automata with long decision logs and
task output, and also check that neither read hands out a full record. On a slow
host, set `PERF_ROLLUP_MULTIPLIER` to a number of 1 or more to scale the time
limits for that run; the size limit never scales.

### 5. Set the target, the definition of done and the lane defaults

These three live on the record and are written with one REST or MCP call. The
body keeps every other field you do not send.

```bash
curl -s -X POST http://localhost:8080/api/projects -H 'Content-Type: application/json' -d '{
  "name": "core-api",
  "dir": "/srv/projects/core-api",
  "target": {"name": "Core API 2.0", "definition_of_done": "All v1 endpoints served by v2 and the v1 routes removed"},
  "lane_defaults": {"lane": "gpu", "backend": "claude-code", "model": "qwen3.8:27b"}
}'
```

`lane_defaults.lane` takes the same values as an Automaton's lane preference:
`gpu`, `claude` or `any`. The backend and model are the defaults new work in the
project starts with.

### 6. Open the page in the web app

Choose **Automata**, then the **Projects** sub-tab, then `core-api`. The project
name and a strip of page sub-tabs sit at the top of the page; the blocks below
are spread across them, one page sub-tab at a time. The row with the project
name also carries an **Open the project automation policy in Settings** link:
it opens Settings on the Automata tab, expands the **Project policy** section
and scrolls it into view. The merge pipeline is read in the **Merge pipeline**
group of the same Automata settings card.

| Page sub-tab | Blocks on it | What they show |
|---|---|---|
| Overview | Header, Progress | Description, directory, default backend, owner, repository, default branch, target name, definition of done, lane defaults, weekly share; then tasks and Automata done, cost in points and throughput over the last seven days. A summary shows the active plans with their state and progress, what is next, and counts of plans, registry rows and findings (the counts link to the Plans and Records sub-tabs) |
| Plans | Plans browser, then the roll-up plans | **Plans browser:** plans in priority order, each with its goal, state, a progress bar of finished Automata and its points. The **up** and **down** buttons on a plan row move it and save the new order. Click a plan to open it: its Automations, then its Automata in run order (finished first by completion time, then running, next, blocked and held; the **Next** marker skips blocked and held Automata) with their own up and down buttons, a **Tasks** section that reads tasks only when you open it and has **Load more**, and the findings and registry rows linked to the plan with their old row numbers. A **Backlog** group after the plans holds plans with no Automaton yet, in old row number order. The search box looks through plan, Automaton, registry row and finding titles, the state filter narrows by plan state — it is a multi-select chip set: no chip picked means all states, several picked means a plan matches *any* of the picked states, a second tap on a picked chip removes exactly that one, and the group's **All** chip, active while nothing is picked, clears the whole set — and reordering is turned off while either is in use. The state picks are remembered in this browser, separately from the Records sub-tab and the registry card. Under each open plan, attach an Automaton, an Automation or a finding by id (a finding can also be picked from a list); a link held by another plan is refused with the holder named. **Create plan** at the top adds a plan with a title and a goal. Which plans and Tasks sections are open is remembered in this browser only. **Roll-up plans:** each plan with its priority, Automation id, state (Planned, Active, Done), a task bar and its points. Click a plan to open the Automata and sessions under it. An **active** plan opens by default |
| Records | Records browser, Registry and findings | Every registry row and finding of the project with the plan and Automata each links to. A search box, a kind filter, a multi-select state chip set (no chip picked means all states, several picked match *any* of them, **All** clears the set; the picks are remembered in this browser, separately from the Plans browser) and **Load more** narrow and page the list; a plan link opens the Plans sub-tab with that plan expanded. "Record" here names the stored registry rows and findings only; the work itself is always a plan, an Automation or an Automaton |
| Gantt | Gantt | One expandable timeline. It opens with one row per plan and a bar from the plan's first to its last task, coloured by its status (Completed, Running, Waiting, Blocked, Failed or Cancelled; a shipped Automaton reads Completed, whatever its record says). Each bar runs the row's own span — an Automaton from its first task start to its last task end — and work still running is drawn to now and reads "now". Hover or focus a bar for its status, dates and, for a shipped Automaton, its release. Click a row's arrow to open the Automata under the plan, and an Automaton's arrow to open its tasks; a plan with no activity yet reads **Planned** with no bar. Automata that no plan holds sit in the **Automata with no plan** group at the foot. The range selector offers **All time** (the default), 90, 30 and 7 days; **All time** fits the rows that are showing, expanded Automata and tasks included, with a 2 percent margin at each end, and the mouse wheel zooms and a drag pans the chart. Rows you open later are ordered by completion, then running and waiting work by start, with a task or Automaton below the ones it depends on. **Edges** draws thin arrows between the rows that are showing: from the end of a task to the start of each task that waits for it, and from an Automaton to the Automata that follow it. Hover a bar, or tab to it, to light its own edges and dim the rest. **Edges** turns the arrows off, and **All edges** (shown while they are on) lifts the cap of 120 drawn edges, beyond which only the edges of the hovered bar show. The choice is remembered in this browser only. Each plan row has a **Focus** button (see [Focus on one Automation](#focus-on-one-automation)). It reads the project timeline (see [The project timeline](#the-project-timeline)) one level at a time, so children load only when you expand a row. It draws every row it has loaded, with no fixed row cap, and a level with more children than one page has **Load more**. A **release plan** row (one per release plan, on the same timeline) opens on demand: opening it loads that plan's items grouped under their themes, and the top level is not read again. An item in no theme follows the themes under a **Not in a theme** header. The **All time** view lists the release plans with the arcs. On a wide browser it is capped at 720 pixels wide, left-aligned; on a phone the chart keeps a minimum width inside a sideways-scrolling frame and the label column stays visible |
| Unassigned | Unassigned Automata, Automata without a project | One card per Automaton: the plain title, a badge from its status (shipped and merged read a green **shipped**/**merged** badge; **active** blue, **planned** neutral, **failed** red; shipped and merged work never shows a cancelled badge), the time it was created as its age, and the project directory as a detail line, cut at 100 characters with the full path in a tooltip. The unassigned cards carry three actions: **Assign** (asks for a project name, suggesting the first configured one, and saves it to the Automaton with the same call the Automaton settings use, then reloads the roll-up), **Open** (the Automaton view) and **Dismiss** (hides just this card in this browser; it is remembered in the browser's local storage, key `cs_projects_unassigned_hidden`, not by the daemon, and the daemon keeps tracking the Automaton; a small **Undo** link below the list clears the hidden list). Below them, Automata with no project link and no directory match are listed once in a separate **Automata without a project** group (`without_project`), the same whichever project you open and not counted in any total (see [Which Automata belong to a project](#which-automata-belong-to-a-project)); those cards are read-only and keep **Open** only |
| History | History | Finished and archived Automata and daily progress snapshots, newest first, one card each. An Automaton card has a badge from its status (never cancelled for shipped or merged work), the plain title, the finished moment as its age, a "done/total tasks" detail and an **Open** action that opens the Automaton. A snapshot card has a neutral **snapshot** badge, the taken time as its title and age, and a "Progress on …: n of m tasks done" line. **Load more** at the foot pages the rest |
| Events | Notes, event stream | Notes for empty sections (no plans, no unassigned Automata), an Automaton with no sessions, a failed roll-up and a missing weekly share; below them, the event stream filtered to this project (the section's own note names the queue it reads) drawn as one card per event: a badge from the event kind, a readable title from the kind, the event time as the age, and the automation id and task id as detail lines when the event carries them. With **Show empty lines and sections** off, the empty or never-state notes are grouped into one summary line with a count; tick the checkbox to list them one per line (see [The show-empty checkbox](#the-show-empty-checkbox)). This page sub-tab is not in the strip while the project has no notes |

A page sub-tab that holds one block (Plans, Gantt, Unassigned, History) shows
that block directly, with no card around it. A page sub-tab that holds more than
one block — Progress on Overview, or the Notes and event stream sections on
Events — draws those blocks as collapsible cards
with a toggle in each header. Whether such a card is open or closed is
remembered per section in this browser, not by the daemon, so it differs between
browsers, and a browser that blocks storage starts with the defaults each time.
Collapsing only changes what is shown. On a wide browser the Gantt is capped at
720 pixels wide, left-aligned, so its text keeps its authored size instead of
growing with the window; on a phone it is unchanged. The cards cannot be hidden
or reordered.

**For the operator to review (timeline):** the operator decision of 2026-11-12 (rebuild
the Gantt as one expandable timeline with a focus view per Automation) is now in the
web app. The complaint from 2026-11-13 that a bar showed an Automaton longer than the
work took is fixed: an Automaton bar spans its first task start to its last task end
and is drawn to now while it runs, and a shipped Automaton reads **Completed** even
where its record says cancelled. Which rows are expanded is remembered per project in this browser's local
storage (key `cs_projects_gantt_expanded_<project>`), like the section state below, and has
no REST, MCP, CLI, chat or configuration form; a browser that blocks storage shows
everything collapsed. The old fixed 7, 30 and 90 day window and the history Gantt rows in
the page are gone (the range selector now defaults to **All time**); `GET /api/projects/{name}/history` still returns its `gantt` rows
for other clients. The mobile apps are not covered by this change and need a parity
check (see `docs/plans/parity-issues/`).

**For the operator to review:** the remembered open or closed state uses the
browser's local storage and has no REST, MCP, CLI, chat or configuration form.
The mobile apps are not covered by this change and need a parity check.

A row links to its Automaton view, and a session link opens the session. The
**Overview** choice in the project picker is the cross-project in-flight view,
not a project, and it has no project page sub-tabs. It has its own strip of
in-flight sub-tabs instead (see [The Overview sub-tabs](#the-overview-sub-tabs)).

#### The Overview sub-tabs

With **Overview** chosen in the picker, the page shows the cross-project in-flight
sub-tabs of the Automation view (Inbox, Automations, Resources, Progress and cost,
and Housekeeping) in a strip under the picker. The strip uses the
same look as the project page sub-tabs (the strip labelled Project sections), not
the look of the Automation view's own second row, and every sub-tab in it responds
to a click or tap.

- **Choosing one shows its body.** The sub-tab you choose is marked selected and its
  body replaces the previous one; the picker stays above the strip.
- **The Inbox badge stays live.** The count on the Inbox sub-tab is updated in place
  and still counts every project's items under Overview (see
  [What the Inbox counts](automation-tab.md#what-the-inbox-counts)).
- **Remembered.** The choice is kept in the same browser value as the project page
  sub-tabs (`cs_projects_subtab`) and is restored when you open Overview again,
  including after a refresh. A remembered value that is not an Overview sub-tab
  (for example a project page sub-tab such as Plans) is ignored and Inbox opens, and
  a browser that blocks storage opens the default sub-tab each time.
- **Not addressable.** There is no `#projects/<subtab>` address for an Overview
  sub-tab; the address stays `#projects`.
- **No daemon side.** It is a display rule of the web app: no setting, and no REST,
  MCP, CLI, chat or configuration form.

#### The page sub-tabs

- **Seven in a fixed order.** Overview, Plans, Records, Gantt, Unassigned, History
  and Events, left to right.
- **One body at a time.** Choose a page sub-tab to show its body; the others are
  not drawn. The strip scrolls sideways on a phone, so every sub-tab stays
  reachable on a narrow screen.
- **Picker and checkbox stay put.** The **Project** picker and the **Show empty
  lines and sections** checkbox sit above the strip and do not change when you
  switch page sub-tabs.
- **Events is hidden while empty.** The Events sub-tab is not in the strip while
  the project has nothing to show there.
- **No Policy page.** The policy and the merge pipeline no longer have a page
  sub-tab. The **Open the project automation policy in Settings** link in the
  row under the project name opens Settings on the Automata tab, expands the
  **Project policy** section and scrolls it into view; the merge pipeline is in
  the **Merge pipeline** group of the same Automata settings card. The
  effective policy is still *read* with the CLI, REST, MCP or chat
  ([project-automation-policy](project-automation-policy.md)).
- **The old Projects address opens Overview.** The old Projects link and the
  `#projects` address land on the Projects sub-tab with **Overview** chosen in the
  picker.
- **Remembered.** The page sub-tab you last chose is remembered per viewer in the
  browser (`cs_projects_subtab`), not by the daemon, so it has no REST, MCP, CLI,
  chat or configuration form. It applies to whichever project you open next, and a
  browser that blocks storage opens **Overview** each time.
- **Addressable.** The address of a page sub-tab is `#projects/<name>/<subtab>`,
  where `<subtab>` is `plans` (the old `arcs` still opens it), `records`, `gantt`, `unassigned`, `history` or
  `events`. `#projects/<name>` opens **Overview**, and so does an address that
  names an unknown page sub-tab — including the old `policy`, which falls back to
  **Overview**. Opening `#projects` with no project name keeps
  the remembered page sub-tab. Choosing a page sub-tab rewrites the address in
  place without adding a browser history entry.
- **Events falls back.** If the remembered or addressed page sub-tab is **Events**
  and the project has no notes, the page opens **Overview** instead.
- **Overview first.** The first thing a project page shows is the header and the
  progress, as before; the blocks that used to follow them on the same page are
  now one choice away.

#### The show-empty checkbox

**Show empty lines and sections**, the checkbox next to the project picker, is
off by default. While it is off the page draws only what has content: empty
header fields (an unset owner, repository, target or lane default), the
"none recorded" lines under a plan (plan documents, design documents, issues),
an empty Plans or Unassigned Automata section and an empty event stream are
left out. Tick it to see every line and section, with
"none recorded" or "no plans" shown where there is nothing yet. The choice is
remembered per viewer in the browser, not by the daemon, so it has no REST,
MCP, CLI, chat or configuration form, and a browser that blocks storage starts
hidden each time. Nothing is lost while it is off: a section that needs
attention still appears, and a missing weekly share is still counted in the
page's Events list whenever the project has a plan or an unassigned Automaton
that needs one.

**Empty lines in Events are grouped.** Some **Events** lines say only that
something is empty or has never happened: an Automaton with no sessions yet, a
plan with no Automata, no plans, no unassigned Automata, or a missing weekly
share. While the checkbox is off, the page does not list them one by one.
It folds them into a single summary line with a count, for example "3 empty or
not-started items hidden. Check Show empty lines and sections to list them."
The summary comes after the other lines. Tick the checkbox and each of those
lines is listed on its own, in the order it was found, with no summary line.
Lines that report something real, such as a roll-up that failed to load, are
always listed one per line and are never folded into the count. If a project
has only empty lines and the box is off, the **Events** page sub-tab shows just
the summary line.

#### Phone width

The Projects page fits the phone width on every page sub-tab, and on the
**Overview** cross-project view too. Nothing makes the page itself scroll
sideways: long lines (event lines, paths, titles and card text) wrap onto the
next line instead of running off the screen. The strip of page sub-tabs is the
one row that is wider than the screen, and it scrolls sideways inside its own
box, so every sub-tab stays reachable without moving the page. Wide content such
as the Gantt chart or a code block likewise scrolls inside its own frame. This is
a display rule of the web app only, with no setting and no REST, MCP, CLI, chat
or configuration form.

#### Cards, tiles and compact

Several sections on this page are built from one shared card renderer — the
project list of the **Overview** cross-project view (between the picker and the
automation board), the **Unassigned** and **Automata without a project** cards,
and the **History** and **Events** cards — and one three-button switch, labelled
**Projects view mode** for screen readers, chooses its shape:

- **Cards** — the full card: title, badge and age in the header, every detail
  line, and the actions in the footer.
- **Tiles** — a tight tile: title and badge, the age, at most two detail chips
  with a "+n" count for the rest, and the actions.
- **Compact** — one line: badge, title and age.

The toggle sits on the **Overview** cross-project view, above the project
cards. It also applies to the projects page cards on the same browser, which
read the same remembered mode, and switching it repaints the Projects page
while it is the active view. The choice is remembered per browser in the local
storage key `cs_projects_view_mode`, has no REST, MCP, CLI, chat or
configuration form, so it can differ between browsers; a browser that blocks
storage falls back to the default each time, and an unknown stored value
re-reads the default. The default follows the viewport: a phone (narrower than
600 pixels) opens **Compact**, and wider screens open **Cards**.

One badge per card. An explicit badge wins; otherwise a record's status gets
one — **shipped** and **merged** read a green badge, **active** blue,
**planned** neutral, **failed** red, and **cancelled** is struck through.
Shipped and merged work never gets a cancelled badge. Long titles and detail
values are cut at 100 characters, with the full value kept in a tooltip.

### 7. Read the history and the Gantt

```bash
datawatch projects history core-api --limit 20
```

Each page carries `next_cursor` when there is more. Pass it back with
`--cursor` to read the next page. The Gantt rows cover every matching Automaton
and are not paged. The web app no longer draws them; it draws the project
timeline below.

#### The project timeline

The timeline read answers "when did each plan, Automaton and task of this project
start and finish" without fetching every task up front. It is read from the
Automaton summary, so it stays quick however much text the Automata hold. It
returns one level at a time. Ask for the plans first, then ask only for the rows you open:

```bash
datawatch projects timeline core-api                                  # arcs
datawatch projects timeline core-api --level automata --parent <arc-id>
datawatch projects timeline core-api --level tasks --automaton <automaton-id>
datawatch projects timeline core-api --focus <arc-id>                 # one arc, everything under it
```

- **Plans** (the default): one row per plan, spanning the earliest start to the
  latest finish of its Automata and their tasks. A row of kind `unassigned`
  holds Automata that no plan holds (matched by project directory only as a
  fallback). `--parent none` lists those Automata.
- **Release plans**: a row of kind `release_plan` for each release plan. Ask
  `--level automata --parent <plan-id>` for its items: each has a `theme`, and the
  reply's `themes` list names them. A held Automation under the plan (kind
  `automation`) opens the same way with its own id; add
  `--release-plan <plan-id>` so that an Automaton that never started has no bar
  there too, also when the Automation is one of the project's plans.
- **Automata**: the Automata under one plan. **Tasks**: the tasks of one
  Automaton.
- **Focus**: one plan's Automata and all their tasks in a single reply. It is not
  paged.
- Each row has `first` and `last`. Work still running has `last` empty and
  `running` true, so a client draws it to now. A plan with no Automata or no
  recorded times has both empty. `has_children` and `children_count` say
  whether a row can be opened.
- Each row also has `start` (the same as `first`), `end` (empty while running),
  `status` (completed, running, waiting, blocked, failed or cancelled; a shipped
  Automaton reads completed whatever its record says, even a cancelled one, and
  its release is in `release`) and, on task rows, `depends_on`. An Automaton
  spans its first task start to its last task end across its tasks (while it is
  running the end stays empty and is drawn to now); an Automaton with no
  started task is read from its created time to its completion time. A task
  spans its start to its completion; a plan spans the earliest Automaton start
  to the latest Automaton end. Rows inside a plan are ordered by
  completion, then adjusted so a dependency sits above its dependent. Automata-level and
  focus replies also carry `edges`, a list of `{from, to, kind: "chain"}` taken
  from the Automation's member order and its on-complete, on-blocked and
  on-failed links, drawn through fork and join members.
- Levels other than focus are paged: `--limit` (1 to 200, default 50) and
  `--cursor` with the `next_cursor` of the previous page.
- Templates are left out. Reading needs the autonomous read capability, and the
  answer is 503 while Automata are disabled.

The timeline is a pure read. It has no configuration key and stores nothing. It
never signals, stops or ends a session or an Automaton.

**Which Automata belong to a plan, and to the project.** The explicit project link
on the Automaton comes first. Matching by project directory is only a fallback,
used when an Automaton carries no explicit link. An Automaton that no plan holds
sits in the `unassigned` group. A release plan holds an Automaton directly or
through an Automation it holds (the Automaton's own Automation link, else the
Automation's member list), and such an Automaton is not in that group.

The same read is available over REST, MCP and chat:

```bash
curl -s "$DATAWATCH/api/projects/core-api/timeline?level=arcs&limit=50"   # REST
# MCP: project_timeline {name: core-api, level: arcs}
# Chat: project timeline core-api level=arcs
```

Example chat reply (a running plan reads `now`):

```
core-api timeline (arcs, 2 of 2)
arc   Core API 2.0     2026-10-02 09:14 → now      active
arc   Docs refresh     2026-10-20 11:02 → 2026-11-03 16:40   done
```

REST and MCP return the same rows as JSON (`rows`, with `has_more` and
`next_cursor` when there is another page).

#### Focus on one Automation

**Focus** opens one Automation's own timeline on a page of its own: every Automaton
under it with every task, in one read of the timeline with `focus=<id>`, so nothing
is capped or paged. The range runs from the first task to the last, each end
extended by the same 2 percent margin the Gantt's **All time** uses; the header
reads "First task … – last task …" with the two ends of that displayed range —
the range ends, not the exact start and end of the first and last task, so each
can read up to a day earlier or later than the oldest or newest task's own date
depending on the range's width and your local calendar day. It has the same
presets, wheel zoom and drag pan as the Gantt, the same bars, hover highlight
and **Edges** toggle, and each Automaton can be collapsed with the state
remembered. An
Automation with nothing started reads "This Automation has no Automata or tasks yet.
It is planned." and is not an error. **Back** returns to the project page, or to the
Automation page when you came from its header. From the Automation page the Focus
button looks the Automation up in each project in turn and skips projects that do not
hold it. The page only reads; it stores nothing and sends no write.

### 8. Move work through the plans

When a plan starts, mark it active; when it is finished, mark it done. Replacing
the list is the only way to change the state, so send the whole list:

```bash
datawatch projects arcs core-api --set a1b2c3d4:1:done,e5f6a7b8:2:active,c9d0e1f2:3:planned
```

### Order and link plans

The **Plans** page sub-tab does this with buttons. The same changes are on every
other surface; a plan is named by its id or its title:

```bash
datawatch plans list core-api                        # plans in priority order, then the backlog
datawatch plans create core-api "Release 9.x" --goal "Ship the next minor"
datawatch plans reorder "Release 9.x" "Docs refresh" # these take positions 1 and 2
datawatch plans reorder-automata "Release 9.x" a1b2c3d4 e5f6a7b8
datawatch plans attach "Release 9.x" --automaton a1b2c3d4
datawatch plans detach "Release 9.x" --automaton a1b2c3d4
datawatch plans migrate                              # dry run: nothing is written
datawatch plans migrate --apply                      # build plans from the older plan list and registry rows
```

MCP has `plan_create`, `plan_reorder`, `plan_reorder_automata`, `plan_attach`,
`plan_detach` and `plan_migrate`; chat has `autonomous plan list|new|move|attach|detach`
and `autonomous plan-migrate [apply]`. A link held by another plan is refused and
the holder is named; detach first. The older `datawatch projects arcs`,
`project_set_arcs` and `PUT /api/projects/{name}/arcs` are deprecated aliases
that keep working. Full tables:
[plan-records.md](plan-records.md#ordering-and-linking-plans).

### Which Automata belong to a project

Every roll-up decides membership the same way: the project's page, its plans, the
Gantt rows, the History list, the daily progress snapshots, the cost and progress
grouping and the project filter in **Events**. An Automaton is placed in the
first project that matches, in this order:

1. **Its own project link**: the name of a configured project, set on the Automaton.
2. **The link of the Automation holding it.** A member without its own link
   inherits the Automation's link.
3. **Its parent Automaton's project**, found by the same two steps up the parent
   chain (a spawned child follows its parent; the walk is capped and cannot loop).
4. **Its directory.** The Automaton's project directory is matched to a project's
   directory. A git worktree maps to its repository, so work done in a worktree
   counts toward the project that owns the repository.

A link always wins over a directory match, so an Automaton linked to `core-api`
is never counted under another project because it ran in that project's folder.
A link naming a project that is not configured is ignored and the next step
applies. An Automaton a plan holds stays in that plan's project's roll-up as
before. An Automaton that resolves to another project is never in this one.
Template Automata are never counted.

An Automaton no step places is in the **Automata without a project** group.
Each appears there once with its own tasks, points and throughput. The group is
not part of any project's `total`, so a project's totals never include work that
belongs to nobody.

### Link an Automaton to a project

The link is the first thing the roll-up checks, so setting it is the surest way
to place an Automaton. The name must be a configured project; an unknown name is
refused and the message lists the configured names. An empty name clears the
link, and the Automaton is then placed by its Automation, its parent or its
directory. Each change is written to the Automaton's decision log and touches
only the Automaton record, never a session.

| Where | How |
|---|---|
| Web app | Open the Automaton, then **Settings**. The **Project** field says where the current project came from (set directly on this Automaton, from its Automation, from its parent Automaton, from its directory, or no project). Pick a project and choose **Save project**, or choose **Clear link** |
| REST | `POST /api/autonomous/prds/{id}/set_project` with `{"project":"core-api"}`; send `""` to clear. A 400 names the configured projects, a 404 means the Automaton is unknown |
| CLI | `datawatch autonomous prd-set-project <id> core-api`; use `""` or `clear` as the name to clear |
| MCP | `autonomous_prd_set_project` with `id` and `project` |
| Chat | `automaton project <id> <name>` or `automaton project <id> clear` (also `autonomous project ...`) |

The Automaton read reply (`GET /api/autonomous/prds/{id}`) carries `project`,
the project the Automaton belongs to, and `project_source`, how it was found:
`link`, `automation`, `parent`, `directory` or `none`.

### Link existing Automata in one pass

Automata created before the link existed have none. The **backfill** finds the
ones that belong to the `datawatch` project and links them. It matches only that
project: the project named `datawatch`, or, if none has that name, the first
configured project whose directory or repository is the datawatch repository.
It tries the Automation's project, then the parent's project, then the
repository directory (a worktree maps to its repository). An Automaton that
already has a link is never changed, a template is never touched, and an
Automaton that matches nothing is listed as skipped and left alone.

The default is a **dry run**: it produces the report and writes nothing.

```bash
datawatch autonomous project-link-backfill           # dry run: print the report table
datawatch autonomous project-link-backfill --apply   # write the links
```

The report lists each Automaton with its project, how it matched
(`automation`, `parent` or `directory`) and the result (would link, linked,
skipped with the reason, or failed), then the counts: scanned, matched, applied,
skipped and failed. A failure on one Automaton is recorded and the rest go on.
Each Automaton the backfill links gets one decision-log entry of kind
`project_link_backfill` (a link set by hand is `project_link_set`), so you can see
when and why it was placed. A second `--apply` finds nothing to do, because every
matched Automaton now carries a link.

The same pass is on REST (`POST /api/autonomous/project-link-backfill` with
`{"apply":true}`; omit `apply` or send `false` for a dry run; `GET` on the same
path returns the latest report, or 404 if none has run yet), MCP
(`autonomous_project_link_backfill`, `apply` true to write) and chat
(`automaton project-backfill`, or `automaton project-backfill apply`).

The daemon also runs it once at start. With
`autonomous.project_link_backfill_apply: false` (the default) that run is a dry
run only and the report is kept for `GET`. With `true` the run is applied, and
when every write succeeded the daemon writes a done marker
(`project_link_backfill.done` in the autonomous data directory) so later starts
only produce the dry-run report. To run it again after the marker exists, use the
CLI, REST, MCP or chat command above; delete the marker to let the start-up run
apply again. The setting is in `docs/config-reference.yaml`, and can be changed
with `datawatch config set autonomous.project_link_backfill_apply true`.

## Reading the fields

| Field | Where it is set | What it means | What the daemon does with it |
|---|---|---|---|
| `owner` | CLI `set --owner`, REST, MCP | Who owns the project | Shown on the page and by `show` |
| `repository` | CLI `set --repository`, REST, MCP | Source repository, for example `example-org/core-api` | Shown on the page |
| `default_branch` | CLI `set --default-branch`, REST, MCP | Default git branch | Shown on the page |
| `target.name` | CLI `set --target`, REST, MCP | The outcome the project works toward | Shown on the page |
| `target.definition_of_done` | REST, MCP | When the target counts as reached | Shown on the page |
| `lane_defaults` | REST, MCP | Lane, backend and model new work starts with | Shown on the page; not yet used to place new Automata |
| `arcs` | `projects arcs`, REST `PUT .../arcs`, MCP `project_set_arcs` | The ordered Automations. Array position is the order; `priority` and `state` are stored as sent | Drives the order of the plans on the page and the roll-up |
| `weekly_share` | CLI `set --weekly-share`, REST, MCP | Percent of the weekly usage budget the project should get (0 to 100) | **Stored and shown only.** No scheduler reads it yet |
| `branch_retention_days` | CLI `set --branch-retention-days`, REST, MCP | Days to keep finished Automaton branches | **Stored and shown only.** The worktree cleanup uses its own retention setting; see [automaton-worktree-cleanup](automaton-worktree-cleanup.md) |
| `major_trigger` | CLI `set --major-trigger`, REST, MCP | `manual`, `milestone` or `never` | **Stored and shown only.** The release decision reads the merge pipeline's major trigger, set per project with the merge pipeline settings; see [merge-pipeline](merge-pipeline.md) |

Set the weekly share and retention only as a record of intent until the matching
behaviour ships; the page will show the value you set.

### The `project` field on Automata and Automations

Automaton and Automation reads (REST list and detail) carry a read-only `project`
field. It is the registered project alias the record belongs to: the explicit
project profile when it names a registered alias, otherwise the longest registered
alias directory that contains the record's project directory. It is worked out on
every read from the aliases you register with `projects upsert`; nothing is stored,
so registering or removing an alias changes the field on the next read. When no
alias matches, the field is left out. See
[Derived project alias](../datawatch-definitions.md#derived-project-alias).

### Plan records on the project page

The **Records** sub-tab opens with a browser of every registry row and finding of the
project, read from `GET /api/plan-records/browse`. A search box, a kind filter and a state
filter narrow the list, and Load more pages it. The state filter is a multi-select chip set:
no chip picked means all states, several picked mean a record matches *any* of the picked
states, a second tap on a picked chip removes exactly that one, and the group's **All** chip,
active while nothing is picked, clears the whole set (the list is fetched with the picked
states as one comma-separated `state=` value). The picks are remembered in this browser,
separately from the Plans browser and the registry card. Each row shows its plan and Automata as links;
a link opens the Plans sub-tab with that plan expanded. The Registry and findings card sits
below the browser and is no longer on the other sub-tabs.

Below the browser, the project page lists the project's plan records: switch
between **Registry rows** and **Findings**, filter by state, search titles and
text, open one to change its title, state, notes or linked Automaton, create a
record, or preview and apply an import of the old plans files. Records are never
deleted; closing one is a state change. Full guide:
[plan-records.md](plan-records.md).

### Plan states

| State | Meaning on the page |
|---|---|
| `planned` | Not started. Shown first in the order, closed by default |
| `active` | In progress. Opened by default |
| `done` | Finished. Its Automata stay visible under it |

A plan with no Automata yet shows "Plan has no Automata yet" in Events.

### Defaults and inheritance

Every record field is optional. An absent field keeps what is stored; an empty
string clears a text field. The daemon-wide defaults for weekly share, retention
and major trigger live under `projects_defaults` in the configuration:

```bash
datawatch config set projects_defaults.branch_retention_days 14
datawatch config set projects_defaults.weekly_share_percent 25
datawatch config set projects_defaults.major_trigger manual
```

They are used when a project sets none of its own. Like the record values, they
are stored; see the note above.

## Precedence of the project policy

The policy of the project is applied, not displayed: the page links to it in
Settings (the **Project policy** section of the Automata settings card), and
the effective policy is *read* with the CLI, REST, MCP or chat. Each setting
resolves from the top down: the Automaton's own setting, then the project's
policy, then the daemon default. Read it for one Automaton with the
`automaton` argument, which adds that Automaton as the top tier. The full
reference is [project-automation-policy](project-automation-policy.md).

## All the options

### Web app

| Action | Where |
|---|---|
| Open the sub-tab | Bottom navigation **Automata**, then the **Projects** sub-tab (first, left of **Automation**); the old Projects link and `#projects` land here |
| Pick a project | **Project** picker at the top of the Projects sub-tab (**Overview** is the cross-project view), or the header **scope button**, which filters every Automata page to that project (and plan) — see [The header scope button](#the-header-scope-button) |
| Switch between the Overview sub-tabs (Inbox, Automations, ...) | With **Overview** picked, the strip under the picker; the choice is remembered in this browser |
| Filter by project and plan everywhere on Automata | Header **scope button** (funnel icon, Automata view only) opens the **Scope** window with **All**, a project and a plan; the dot on the icon and the *Filtered to …* banner show an active scope; **Clear** in the banner or **All** removes it; remembered in this browser (`dw_scope`) |
| Open a project (and plan) directly | Address `#projects/<name>`, or `#projects/<name>?plan=<automation-id>` for one plan; opening it sets the header scope. The last project you opened is remembered in this browser |
| Open a page sub-tab directly | Address `#projects/<name>/<subtab>` (add `?plan=<automation-id>` for a plan) with `plans` (the old `arcs` still works), `records`, `gantt`, `unassigned`, `history` or `events`; no sub-tab in the address opens **Overview**, and the old `policy` falls back to it |
| Switch between Overview, Plans, Records, Gantt, Unassigned, History and Events | The strip of page sub-tabs under the project name; the choice is remembered in this browser |
| Change the range of the Gantt | Gantt header: **All time**, 90, 30 or 7 days; wheel to zoom, drag to pan |
| Show or hide dependency edges | Gantt header **Edges** (on by default; also on the Focus page); **All edges** shows every drawn edge instead of the first 120; hover or tab to a bar to highlight its edges |
| Expand or collapse a Gantt row | The arrow at the left of a plan, an Automaton or the **Automata with no plan** group; **Load more** pages a long level |
| Focus on one Automation | **Focus** on a plan's Gantt row or card, or in the header of the Automation page; **Back** returns |
| Page through history | **Load more** at the foot of History |
| Change the shape of the project cards | The three-button **Cards** / **Tiles** / **Compact** toggle (labelled **Projects view mode**) on the **Overview** cross-project view; it also shapes the cards on **Unassigned**, **History** and **Events** in this browser; remembered in this browser (`cs_projects_view_mode`), compact by default below 600 pixels, cards otherwise |
| Assign an unassigned Automaton to a project | **Assign** on its card on **Unassigned**; asks for a project name and saves it to the Automaton with the same call the Automaton settings use, then reloads the roll-up |
| Hide or restore an unassigned card | **Dismiss** on the card hides it in this browser only (key `cs_projects_unassigned_hidden`); the **Undo** link below the list clears the hidden list; the daemon keeps tracking the Automaton either way |
| Change policy | **Settings → Automata → Project policy** (the **Open the project automation policy in Settings** link in the row under the project name opens the Automata tab, expands that section and scrolls to it) |
| Read the effective policy | The page no longer shows it: CLI `datawatch projects policy`, REST `GET /api/projects/{name}/policy/effective`, MCP `project_policy_effective`, chat `project policy <name> [automaton]` |
| Change the merge pipeline | **Settings → Automata**, the **Merge pipeline** group of the Automata settings card (the project page no longer links to it from the body; the header link goes to the policy section) |
| Add a project | **Manage projects** block under the picker: fill in the form, **Add project**. With no projects the form is already open |
| Edit a project's directory, description or default backend | **Manage projects**, **Edit** on the project's row, then **Save changes** |
| Remove a project | **Manage projects**, **Remove** on the project's row, then confirm. Only the record goes; sessions keep running |

The block edits the directory, description and default backend only. Plans,
target, lane defaults, owner and the numeric record fields are changed with the
surfaces below.

### REST

| Method and path | Purpose |
|---|---|
| `GET /api/projects` | List every project alias with its record |
| `GET /api/projects/{name}` | One project's record |
| `POST /api/projects` | Create or update an alias; absent record fields keep their stored value; invalid values return 400 and nothing is saved |
| `PUT /api/projects/{name}/arcs` | Replace the ordered plans (a bare array or `{"arcs": [...]}`); 404 for an unknown project |
| `GET /api/projects/{name}/rollup?window=7` | Roll-up: plans in order, Automata, tasks, points, throughput; `window` 1 to 365 days |
| `GET /api/projects/{name}/history?limit=50&cursor=…` | History page and Gantt rows |
| `GET /api/projects/{name}/timeline?level=arcs\|automata\|tasks&parent=…&release_plan=…&automaton=…&focus=…&limit=50&cursor=…` | One level of the project timeline: start, end, status and release per plan, Automaton and task, `depends_on` on tasks and `edges` between Automata; 400 for a bad level, limit, cursor or a missing `automaton`; 404 for an unknown project, plan or Automaton |
| `GET /api/projects/{name}/policy/effective?automaton=<id>` | Effective policy with the tier of each setting |
| `DELETE /api/projects/{name}` | Remove the alias; the directory is not touched |

Example, replace the plans:

```bash
curl -s -X PUT http://localhost:8080/api/projects/core-api/arcs -H 'Content-Type: application/json' -d '[
  {"automation_id":"a1b2c3d4","priority":1,"state":"active"},
  {"automation_id":"e5f6a7b8","priority":2,"state":"planned"}
]'
```

Example, read the roll-up over 30 days:

```bash
curl -s "http://localhost:8080/api/projects/core-api/rollup?window=30"
```

Writes need the autonomous write capability and reads need the autonomous read
capability; a federated peer is checked against the same two.

### MCP

| Tool | Parameters | Purpose |
|---|---|---|
| `project_list` | none | List the aliases and their records |
| `project_upsert` | `name`, `dir` (required); `default_backend`, `description`, `policy`, `owner`, `repository`, `default_branch`, `arcs`, `target`, `lane_defaults`, `weekly_share`, `branch_retention_days`, `major_trigger` | Create or update. The record fields (default backend, description, owner, repository, default branch, target, lane defaults, weekly share, retention, major trigger) keep their stored value when omitted; an explicit empty value clears the field you sent. `policy` is written as sent: a call without one clears the stored policy |
| `project_set_arcs` | `name`, `arcs` (required) | Replace the plans; `[]` clears them |
| `project_rollup` | `name`; `window` | The roll-up |
| `project_history` | `name`; `limit`, `cursor` | One history page |
| `project_timeline` | `name`; `level`, `parent`, `release_plan`, `automaton`, `focus`, `limit`, `cursor` | One level of the project timeline (plans by default) |
| `project_policy_effective` | `name`; `automaton` | Effective policy with tiers |
| `project_alias_delete` | `name` | Remove the alias |

Example call, set the plans:

```json
{
  "tool": "project_set_arcs",
  "arguments": {
    "name": "core-api",
    "arcs": [
      {"automation_id": "a1b2c3d4", "priority": 1, "state": "active"},
      {"automation_id": "e5f6a7b8", "priority": 2, "state": "planned"}
    ]
  }
}
```

### CLI

| Command | Purpose |
|---|---|
| `datawatch projects list` | List the aliases |
| `datawatch projects get <name>` | One alias and its record |
| `datawatch projects upsert <name> --dir <abs> [--backend …] [--description …]` | Create or update an alias (replaces the policy; see the note in Setup); a flag you do not pass keeps the stored value, an explicit empty value clears |
| `datawatch projects show <name> [--window N]` | Record plus roll-up |
| `datawatch projects set <name> [--owner …] [--repository …] [--default-branch …] [--target …] [--weekly-share N] [--branch-retention-days N] [--major-trigger …]` | Change only the flags you pass; the stored description, default backend, policy and record fields come along and are kept |
| `datawatch projects arcs <name>` | Print the plans in order |
| `datawatch projects arcs <name> --set id:priority:state,…` | Replace the plans; `--set ""` clears them |
| `datawatch projects history <name> [--limit N] [--cursor …]` | History page |
| `datawatch projects timeline <name> [--level arcs\|automata\|tasks] [--parent <arc>\|none] [--release-plan <id>] [--automaton <id>] [--focus <arc>\|none] [--limit N] [--cursor …]` | One level of the project timeline |
| `datawatch projects policy …` | Policy verbs; see [project-automation-policy](project-automation-policy.md) |
| `datawatch projects delete <name>` | Remove the alias; the directory is not touched |

Target definition of done and lane defaults are not CLI flags; use REST or MCP.

### Comm channel

Send these from Signal, Telegram or another connected channel:

| Command | Purpose |
|---|---|
| `project show <name>` | Record fields, one per line; `-` for unset |
| `project arcs <name>` | Plans in order |
| `project progress <name>` | Roll-up: tasks, points and throughput per plan |
| `project timeline <name> [level=arcs\|automata\|tasks] [parent=<arc>\|none] [release_plan=<id>] [automaton=<id>] [focus=<arc>\|none] [limit=<n>] [cursor=<c>]` | One line per row: kind, title, start and end (`now` while running), then `[status]`, `depends on …` and `release …` when present; Automaton chain edges follow as `from -> to (chain)` lines; a release plan's items are grouped under a `theme <name>` line; says how to continue when more rows exist |
| `project set <name> <field> <value>` | Set one field: `owner`, `repository`, `default_branch`, `description`, `default_backend`, `major_trigger`, `weekly_share`, `branch_retention_days` |
| `project policy <name> [automaton]` | Effective policy (see [project-automation-policy](project-automation-policy.md)) |

The comm channel does not replace plans, set the target, the definition of done or
the lane defaults. Use REST, MCP or the CLI for those.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| The Projects sub-tab says "No projects yet" | No alias is registered. Use the **Manage projects** form on the page, or run `datawatch projects upsert` (step 1) |
| **Add project** says "Enter a project name." or "Enter the project directory." | Both fields are required. The directory must be an absolute path |
| A save or remove shows an error above the form | The daemon refused the change and nothing was saved; read the message, fix the field and try again |
| `generated_at` in the roll-up is earlier than now | Expected. The roll-up is kept until an Automaton, the project's configuration or the Automation list changes; `generated_at` is when it was built. Change something and read again to see a new time |
| Roll-up shows "Could not load the roll-up" | The autonomous store is off or the alias is unknown. Check the daemon with `datawatch projects get <name>` |
| A block I used to see on the project page is missing | The page now shows one page sub-tab at a time. Find the block in the table under step 6 (for example the Gantt is on **Gantt**). The effective policy and the merge pipeline are no longer on the page: the link under the project name opens the policy section in Settings, and the merge pipeline is read in the **Merge pipeline** group of the same Automata settings card |
| There is no **Events** page sub-tab | It is left out of the strip while the project has no notes. An `#projects/<name>/events` address or a remembered **Events** choice opens **Overview** in that case |
| The page opens a page sub-tab I did not pick | The last choice is remembered in this browser. Choose **Overview**, or open `#projects/<name>`, which always opens **Overview** |
| A card on the project page shows a red error line with **Retry** | That one card failed to load; the others are unaffected. Press **Retry** on the card. If it keeps failing, check the daemon with `datawatch projects get <name>` |
| A card says **Refreshing…** | The page drew the last good data from this browser and is checking it with the daemon. It clears when the answer arrives; no action needed |
| A plan shows no Automata | Its Automation has no member Automata yet, or the Automata are of another project |
| An Automaton is missing from a project's page, or appears under a different one | Membership follows the order in [Which Automata belong to a project](#which-automata-belong-to-a-project). Its own link or its Automation's link beats its directory. Look for it under **Automata without a project** if nothing placed it, then set its link as in [Link an Automaton to a project](#link-an-automaton-to-a-project) |
| The backfill report lists an Automaton as skipped | It matched no datawatch source (Automation, parent or directory), or no project that is the datawatch project is configured. Link it by hand, or add the project first |
| `arcs` returns 400 "automation_id is required" or "duplicate automation_id" | Each plan needs a unique id; a plan whose state is not `planned`, `active` or `done` is refused |
| `set --weekly-share 150` is refused | Weekly share must be 0 to 100 |
| `set --branch-retention-days -1` is refused | Retention cannot be negative |
| The saved description is gone after a change | Every operator surface keeps a stored description the change does not mention: the **Manage projects** form pre-fills and re-sends it, and CLI `projects upsert`, CLI `projects set`, MCP `project_upsert` and the comm channel carry the stored one forward. The one writer that still replaces it is a raw REST `POST /api/projects` — it writes the description it is sent, blank when the field is missing (its `default_backend` the same way) — so a script of yours that updated the alias that way without the description is the usual suspect; restore it from the form, with `projects upsert --description`, comm `project set <name> description …` or MCP, and an explicit empty description is the deliberate clear |
| Policy disappeared after an `upsert` | `upsert` writes the policy it is sent, which is none; set the policy again with `datawatch projects policy set`, or use `set` and `arcs` for later changes |
| Plan documents, design documents or issues show "none recorded" | The plan record has no fields for them yet, so the page cannot show them. The plan section shows what the record holds |

## Limits in this release

- The record's weekly share, branch retention and major trigger are kept and
  shown. The scheduler, the worktree cleanup and the release decision do not read
  the project's own values yet.
- Lane defaults are recorded for new work but do not yet decide where an Automaton
  runs.
- The **Manage projects** block changes only the name, directory, description
  and default backend. Plans, target, lane defaults, owner and the numeric record
  fields go through REST, MCP, the CLI or the comm channel.

## For the operator to review

- **Phone-width containment (Events sub-tab).** The Projects page used to scroll
  sideways on a phone (seen on a project's Events page sub-tab). The page, toolbar,
  picker, cards and event lines now shrink to the viewport and wrap; only the page
  sub-tab strip scrolls. Confirm on a real phone (a project with long event lines,
  Events page sub-tab) that the page itself no longer scrolls sideways. Web app
  only; Android and iPhone are tracked in datawatch-app.
- **Grouped empty lines (Events sub-tab).** With **Show empty lines and sections**
  off, the empty or never-started notes on a project's Events page sub-tab are one
  summary line with a count. Confirm on a project with several empty notes that the
  summary count matches, that ticking the checkbox lists each note, and that a real
  problem (a failed roll-up) is never folded into the count. The summary text is
  translated in the German, Spanish, French and Japanese locales; have a native
  reader check the wording.
- **Mobile parity.** The Android and iPhone apps still show Projects as its own
  screen and a project as one screen. Moving Projects under Automata, matching
  page sub-tabs, and the Manage projects add, edit and remove controls are tracked
  in datawatch-app and are not part of this change.
- **Old links keep working.** The `#projects` and `#projects/<name>` addresses
  and the Projects link open the sub-tab, so bookmarks and the Settings help
  links stay valid. This page keeps its file name (`projects-tab.md`) for the
  same reason; rename it only if you also redirect the links that point here.
- **Plan records.** The project page has a Plan records section (registry rows
  and findings, state filter, search, detail edit, New record, Import archive…).
  It hides when `autonomous.plan_records.enabled` is false. Confirm that its
  position below Progress on **Overview** (the old link sections no longer
  follow it) is where you want it, and that
  the section label and the project label wording read well; see
  [plan-records.md](plan-records.md). Mobile apps do not have it yet.
- **Sub-tab order.** Projects, Automation, Automata, Events, Templates is the
  order shipped. Confirm it is the order you want before the next release.
- **Page sub-tab order and grouping.** Inside a project the strip reads Overview,
  Plans, Records, Gantt, Unassigned, History, Events (the 2026-11-12 decision "b - sub
  tabs", "the order is good"), since the **Policy** page was folded into
  Settings: the row under the project name links to the **Project policy**
  section, and the merge pipeline stays in its **Merge pipeline** group. The
  strip is not in the order the old single page listed its blocks (Gantt used
  to follow Unassigned). Header and Progress share **Overview**;
  the effective policy and the merge pipeline are no longer displayed on the
  page and are read with [project-automation-policy](project-automation-policy.md)
  or the Settings sections; confirm that grouping.
- **Events can be unreachable.** The **Events** page sub-tab appears only while the
  project has notes (empty sections, a missing weekly share, a failed roll-up). The
  event stream filtered to the project sits under those notes, so with no notes the
  stream has no page sub-tab to show it. Confirm that is intended.
- **Overview sub-tab strip look and memory.** Under **Overview** the in-flight
  sub-tabs now use the Projects strip look and share the one remembered value
  (`cs_projects_subtab`) with the project page sub-tabs. The two sets of names do
  not overlap, so a choice made in one place is ignored in the other and that side
  opens its default sub-tab (Overview sub-tab: Inbox; project page sub-tab:
  Overview), and picking in one place overwrites what the other remembered. The
  Overview choice is read once per page load. Confirm that sharing one value is
  acceptable (the alternative is a second browser value) and that the Overview
  strip should have no address of its own.
- **Remembered page sub-tab is global.** The remembered page sub-tab is one value
  per browser, not per project, so it carries over when you open another project.
- **Screenshots and translations.** This page has no screenshots of the old single
  page to replace. The seven page sub-tab labels and the "Project sections" label
  ship in the English, German, Spanish, French and Japanese locales, as do the
  card labels (Cards, Tiles, Compact, Assign, Dismiss, Undo, the badge words);
  a native speaker has not reviewed the four translations.
- **Dismiss is browser-local.** **Dismiss** on an unassigned card hides it in
  this browser only (key `cs_projects_unassigned_hidden`); it is not a REST,
  MCP, CLI, chat or configuration surface, the daemon keeps tracking the
  Automaton, and **Undo** clears the hidden list. Confirm that no operator
  expected a project-side removal, and that the wording and **Undo** behave as
  intended.
- **Empty-state link.** The empty Projects picker used to show an **Open Settings**
  button that went to Project policy. This page now describes the **Manage
  projects** form as the place to start, and the button is no longer listed.
  Confirm that is the intended behavior in the shipped web app.
- **Edit keeps the record.** The page says editing keeps the policy, plans, owner,
  target and other record fields. That follows the shipped form's behavior as
  documented in the change; confirm it on a project that has a policy and plans.
- **Description handling is aligned across the update surfaces.** Saving a new
  description from the **Manage projects** form updates the stored one, and the
  Manage projects list and the project page show it; a form change of the
  directory or backend never blanks the stored description, because the form
  pre-fills it and re-sends it. The CLI's `projects upsert` and `projects set`,
  MCP `project_upsert` and the comm channel all carry a stored description
  forward when a change sends none, and an explicit empty value is the
  intentional clear from those surfaces. The one writer that still replaces
  what it is sent is a raw REST `POST /api/projects` (its description and
  default backend are written as sent — an absent or empty value clears the
  stored one), so a script that updates the alias that way must send the
  description to keep it. The `policy` field is unchanged by this: it is
  still written as sent, and a CLI `upsert` or MCP `project_upsert` call
  without one still clears the tier. Confirm your update patterns against that.

- **Gantt edges and ordering (2026-11-12).** The Gantt now draws dependency edges, an
  **Edges** toggle and a hover highlight, fits **All time** to the visible rows, and orders
  late-loaded rows by completion with dependencies first. The cap of 120 edges and the 2
  percent margin are the shipped defaults, not settings. The edge choice is the browser
  key `cs_projects_gantt_edges` (`on`, `all` or `off`), a convenience only. The new labels
  (Edges, All edges, the six status words, Release) ship in the English, German, Spanish,
  French and Japanese locales; a native speaker has not reviewed the four translations.
  Android and iPhone do not draw edges yet; tracked in datawatch-app. Confirm the cap and
  the default of edges on, and check the edge routing on a project with many dependencies.

- **Focus header dates (2026-11-13).** The Focus header's "First task … – last
task …" line prints the two ends of the displayed range (the first task pulled
back and the last task pushed out by the 2 percent margin), not the exact dates
of the first and last task; each side can read up to a day off. Confirm that the
range-end wording is what you want under the "First task" and "last task"
words, rather than changing the label or the dates. The date format is the
browser's local `toLocaleDateString()`; the label ships in the five locales,
untranslated native review pending as with the other labels here.

- **The Automation link has no control.** Setting a link works on an Automaton
  from the web app, REST, MCP, the CLI and chat. An Automation also carries a
  `project` field that its members inherit, but no surface added with this change
  sets it. Confirm whether the operator wants one, or whether linking each
  Automaton is enough.
- **The backfill only knows `datawatch`.** It links Automata to the datawatch
  project and nothing else. Work belonging to other projects keeps resting on
  its directory until it is linked by hand. Check the dry-run report before
  turning on `autonomous.project_link_backfill_apply`, and confirm a project named
  `datawatch` (or one whose directory is the datawatch repository) is configured.
- **Roll-up behavior is from tests.** The order above, the backfill and the
  `without_project` group follow the resolver and its tests, not a check on a
  live daemon. Open a project that has worktree-based or spawned Automata and
  confirm the page, History and Events agree.
- **Mobile apps.** The Project field in Automaton settings and the
  *Automata without a project* group on the project page are web-only; the
  Android and iPhone apps need the matching control and must ignore the new
  `project_source` and `without_project` fields without error (tracked in
  datawatch-app).
- **Totals changed for some projects.** A project that used to count an
  Automaton by directory alone no longer does if that Automaton is linked to
  another project. Expect a project's totals to shift once links are set or the
  backfill is applied.

## Related

- [automation-tab.md](automation-tab.md): the Automation view, where the
  Automations of a project are listed and run
- [multi-servers.md](multi-servers.md#switch-between-servers-header-server-button): the
  neighbouring header server icon button, and the `## Operator review`
  checklist for the compact header
- [project-automation-policy.md](project-automation-policy.md): the project tier
  of the policy and its precedence
- [merge-pipeline.md](merge-pipeline.md): the merge pipeline and the major release
  trigger the release decision reads
- [automaton-worktree-cleanup.md](automaton-worktree-cleanup.md): the finished
  branch cleanup
- [automata-progress.md](automata-progress.md): progress across all projects
- [cost-report.md](cost-report.md): spend per Automaton, Automation and backend
- [../datawatch-definitions.md](../datawatch-definitions.md#projects-sub-tab): the
  glossary entries for the terms on this page
