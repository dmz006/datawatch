---
title: "How to: Merge shadow"
description: "What the four merge shadow settings enable, their defaults and the values they accept, every way they are set, where the shadow state is read (REST, MCP, CLI, comm channel, PWA card) and what the daemon never does"
last_updated: "2026-11-17"
topics:
  - merge
  - shadow
  - pipeline
  - release
  - ship
  - automata
  - autonomous
  - settings
  - api
  - mcp
  - cli
  - comm
  - pwa
---

# How to: Merge shadow

The merge shadow settings control the **finish-time shadow merge plan**: when the
supervisor runs an Automaton's release, the daemon writes a *plan* describing what the
merge would do (release size, version, changelog heading, README line, registry row,
conflicts, gates, parity-issue flag) with `applied` stuck at `false`, and keeps the
plan in the shadow store. The three keys live in one settings block, are on by
default, and can be set from YAML, the API, MCP, the command line, the comm channel
or the web UI. The plan, and (once they are stored) the comparisons — and the
agreement streak read from them — are read — never acted on — from the REST
route, the MCP tool, the CLI and the comm channel; see "Where the shadow state
is read" below.

There are two shadows. The **finish-time plan** (most of this page) is a quick
estimate made when an Automaton finishes. The **shadow of a hand merge** is the
one that counts before you turn datawatch's merging on:
[Shadowing a hand merge](#shadowing-a-hand-merge).

## Shadowing a hand merge

While merging is off you merge by hand. Record the shipped state with source
`merge_step`, the **release commit** that holds the work, and the result of each
lint and test step of the merge pipeline as your hand merge ran it:

```bash
datawatch autonomous shipped record <id> --source merge_step \
  --release v1.2.4 --commit <release commit> \
  --hand-check lint=pass --hand-check build=pass --hand-check go-test=pass
```

MCP `autonomous_shipped_record` takes `hand_checks`, the comm verb takes
`hand_checks=lint=pass,build=pass`, and REST takes a `hand_checks` map. Each
result is `pass`, `fail` or `skip`.

The **default branch** of a shadow and of the report is the one a merge run
uses: the project record's `default_branch`, else what `origin/HEAD` names,
else `main`; never the checked-out branch.

The daemon then builds the same merge with **the engine its own merge runs
use**, in shadow mode:

- from the hand merge's own base and branch tip, read from the recorded commit
  (along the default branch, the merge commit that brought the branch in; the commit before it
  is the base). A fast-forwarded merge, or a release that carried a second merge,
  cannot be rebuilt, and the stored shadow says so;
- in a disposable copy of the project under the data directory, with a bare
  remote of its own. The copy holds the history of the hand merge's base,
  branch tip and release commit, the default branch at the base, the merged branch at the
  tip and the tags the base already had (a tag of a tag is left out); no other
  branch or tag. The copy's git settings name neither your repository nor its
  remote. git over ssh is switched off for its commands;
- running the recorded pipeline's **lint, test, version and changelog**
  command steps, and the base commit's `check-outgoing` target. They take as
  long as a real run's. **One shadow runs at a time** in a daemon, a hand
  merge's and a finish-time plan's alike; the next one waits, and stays queued.

**Command steps of any other kind** (`custom`, `ship`, `deploy`, `tag`,
`post_ship_hook`) are not run. A merge whose pipeline has such a step **never
matches**, and neither does one with **any step left out for a missing make
target**, built-in steps among them, or whose `check_branch_versions` or
`validate_release_bump` step did not run. Result 4 names the step and why.

#### Memory and time limit

A shadow starts each of its commands in a **systemd scope of its own**: the
merge engine's git, the copy, the push checks, the selection rule's git, the
pipeline's check commands and the base commit's `check-outgoing`.

| What | Limit |
|---|---|
| Memory | **16 GiB** and no swap for the processes of one command that stay in its scope, whatever process group or session they move to |
| Over the memory limit | the kernel stops processes of that command, and the command **reads as failed with that reason**, even if it then exits 0 |
| At its time limit | the processes in the command's scope are stopped: a git command after 10 minutes, a check after its step's `timeout`, `check-outgoing` after 10 minutes. If datawatch itself is gone, systemd ends the scope shortly after the longest time the command could have had |
| Left running | what a check leaves running in its scope when it ends is stopped, and reported under result 7 |
| Git also | **2 GiB** of data memory for each git process of the merge engine, the copy and the push checks (`ulimit -d`) |

So that ordinary tools stay in the scope, **a command is not given** the
variables that lead to a service outside it: `XDG_RUNTIME_DIR` and the D-Bus
addresses (tmux uses them to put each pane in a scope of its own), the
variables a service gets from systemd, the display variables, `TMUX`,
`SSH_AUTH_SOCK`, `DOCKER_HOST`, `DOCKER_CONTEXT` and `CONTAINER_HOST`. A command also gets a
`TMUX_TMPDIR` of its own unless a private one was already set for it, so tmux
without a socket name starts a server inside the scope. A tmux session a check
starts therefore stays under the limit.

**Code that makes limits like this one**, as datawatch's own `go test` does,
gets none inside a check: datawatch's limit refuses to make a scope from a
process that is already in a command's scope. It goes by the control group, so
setting the variables again does not change it. What those tests start stays in
the check's scope; a test that needs a scope of its own skips, or runs its
sandbox shadow with a test stand-in. A passing test step therefore does not
show that those limit tests ran. (Code from before this rule asks `systemd-run`
for its scope, which is refused as below.)

**Refused tools.** `systemd-run`, `docker`, `docker-compose`, `podman` and
`nerdctl` ask a service outside the scope to run work. For each one on a
command's search path, the command finds a stand-in first. The stand-in runs
nothing. A command that called one **reads as failed with that reason**, even
if it ignored the answer and exited 0, and result 7 names the tool, so a shadow
in which one was asked for **never reads matched**. This includes a harmless
call such as `docker --version`. Merely looking a tool up (`command -v`) is not
a call. A command is also given a `DOCKER_HOST` and `CONTAINER_HOST` where
nothing listens: a container tool started by its full path, or a program that
reads those variables, does not reach an engine that way. Such a try fails but
is not named; it shows only if the command reports it.

So **a hand merge whose checks need a container cannot match.** In this
project's intended pipeline that is a merge for which the parity check builds
an image (a change to a Dockerfile, the container workflow or the accepted-risk
list).

**This does not hold everything. It is not a sandbox.** The commands run as the
daemon's user. Work runs with no such limit, while the result can still read
matched, when a command:

- finds the user manager itself (it sets `XDG_RUNTIME_DIR` again, or names the
  socket) and asks it for a unit by another way than a refused name:
  `systemctl`, the message bus, or `systemd-run` by its full path or from a
  search path the command set anew;
- names a container engine itself: its socket, `-H`, `--context default` or a
  new `DOCKER_HOST`, with the tool's full path or a search path set anew, or
  with a program or library that does not go through a refused name;
- reaches another service that is already running: a tmux server by its socket
  path, or the default one if it drops `TMUX_TMPDIR`; a scheduler; a cluster
  (`kubectl`); a login to this machine over ssh; and, when datawatch runs as
  root, the system manager;
- raises the memory limit of its own scope, which its user may write, or moves
  itself into another control group that user may write.

**One shadow, with room.** One shadow runs at a time. A hand-merge shadow, and
a finish-time plan whose gates will run, **do not start unless the machine has
at least 24 GiB of memory available** (the 16 GiB limit of one command and a
margin of 8 GiB; swap is not counted). Otherwise the shadow is stored as one
that could not run, with the amounts. This is checked once, at the start:
nothing is reserved, and other work on the machine can take the memory later.
A hand-merge shadow that could not run is run again when you record the same
commit again.

The 16 GiB is set to hold this project's own whole `go test`: in three runs of
it, four packages at once under exactly this limit, the peak was between about
4.2 and 5.5 GB with no process stopped. Its lint and release smoke steps were
not measured, and a host with more cores may use more.

**It needs Linux with systemd 254 or newer** and a systemd user manager (the
system manager when datawatch runs as root). Where the limit cannot be put in
force, **a hand-merge shadow runs none of the project's commands**: it is stored
as one that could not run, with the reason, and so never matches. The git reads
that queue it still run.

What else the limit does **not** cover:

- it is per command, not a total for the daemon or the machine;
- the daemon's own memory, which holds what some git commands print;
- **disk**: there is no quota or free-space check. The copy holds the fetched
  history and its checkouts, and a check's output goes to a file with no cap
  until the step ends;
- the reads the turn-on report makes when you open it, and the git reads that
  queue a hand-merge shadow;
- the lock is the daemon's own: another datawatch on the same machine has its
  own;
- merge runs that are not shadows.

Why the copy is made as it is: in a **shallow clone with very many tags**,
pushing every tag into a repository that is not cut at the same place makes
git's receiving side use memory that grows with the square of the number of
tags times the length of the history. The copy is therefore built without any
push: the commits are fetched by id, the tags are written as refs over copied
tag objects, and the copy's remote is a file copy that is cut at the same
place, so a push from the copy to it, such as one a check command makes, has
nothing to work out. A check command that pushes from the copy into a **new**
repository of its own can still meet this; the memory limit then stops it.

The merge engine asks, sends, deploys and calls nothing in a shadow. The
shadow's run is kept with the merge run records, marked as a shadow. A shadow
runs whether or not merging is switched on.
`autonomous.merge_shadow.enabled: false` stops it.

**It is not a sandbox.** The checks come from the work being merged. They run as
the daemon's user and can read or change whatever that user can, by any path or
address they know or find. A push, tag or removed branch that reaches your
repository or its remote is reported; other changes are not seen.

### The seven results

| # | Result | Matches when |
|---|---|---|
| 1 | selection | the merge selection rule would have merged exactly the commit you merged, with its acceptance or review pass recorded **before** your merge (an operator pause and your own shipped record are set aside) |
| 2 | content | the two final trees are the same, apart from the date on the README release line, changelog heading dates and the generated docs index |
| 3 | version | same number and size, and neither side made a tag |
| 4 | checks | the pipeline has a lint and a test step; every one ran in the shadow, and each has your recorded result and agrees with it. A skipped or missing check never matches; neither does a pipeline with a command step the shadow does not run, a step left out for a missing make target, or a built-in check that did not run; a datawatch pass where yours failed is serious. A check that skips itself and exits successfully counts as passed |
| 5 | conflicts | the same files conflicted and the results are equal. When datawatch **would ask** you, the merge neither counts nor breaks the run of matches (results 2, 3, 4 and 6 are then not compared) |
| 6 | leak | the push would move the default branch only, with no tag; the secret scan (enforced here whatever its mode) finds nothing; the project's `check-outgoing` target, taken from the base commit, ran and passed and reported a private pattern count above zero in the form `N private pattern(s) loaded`. A project whose base commit has no `check-outgoing` target reads **not compared** ("not run: the project has no check-outgoing target"), unless the push would be refused or the secret scan finds something, which differs. Not compared is not a match |
| 7 | side effects | no command pushed, tagged or moved a ref in the copy or wrote into its checkout; no change to branches, tags, added worktrees or remote refs of your repository is laid to the shadow; no process was left running. Changes others made meanwhile are listed apart. Other writes to your files are not seen |

A merge **matches** only when all seven do. It is **waiting** when everything
compared matches and your check results are not recorded yet, and **running**
until the shadow ends. Anything else **differs**, including a shadow that could
not run or that a daemon restart interrupted. Recording the same commit again
stores new hand results; it also runs an interrupted or failed shadow again. A
finished shadow is never run again.

### Release wording

A hand merge usually writes its own changelog text and README release sentence.
By default (`release_text: strict`) that is a content difference. With
`release_text: ignore` in the pipeline's `shadow` block, the one changelog
section added for the release and the wording of the README release line are
left out; everything else is still compared. Changing it restarts the count.

### The count, and the turn-on report

```bash
datawatch autonomous merge-shadow report
```

The count is the newest shadowed hand merges that matched, in a row, against
`autonomous.merge_shadow.agreement_streak`. "Would ask" is passed over. Any
other result ends it. So does a change to the merge pipeline (record or file),
to the conflict policy or any `autonomous.merge_pipeline` setting, or to the
pipeline's check files on the default branch. Only shadows of hand merges count; finish-time
plans and earlier comparisons never do.

datawatch sees only hand merges that have a stored shadow. A hand merge with
none (the shadow switched off, the state never recorded as `merge_step`, or the
shadow not stored) must not be counted across, so:

- the run goes on only where a shadowed merge **starts at the very commit the
  one before it recorded**;
- it counts only while the default branch here, and its remote-tracking copy, hold
  **nothing after the newest recorded commit**; otherwise the count is 0.

Any other commit in between ends the run, because it cannot be told whether it
was a hand merge with no shadow. **So record each hand merge after its
release's last commit on the default branch, naming that commit.** Commits on the remote
that your checkout has not fetched are not seen: check the list against your
releases before you turn merging on.

The report shows the count, one block per merge with the seven results, what is
eligible now and every excluded branch with its reason, what the next run would
push, everything merging would do outside a run, what is still to apply, the
planted faults the product's tests require to be held, and how to turn merging
off. It is the same text on the CLI, the comm channel
(`autonomous merge-shadow report`), MCP (`autonomous_merge_shadow_status`,
`turn_on.lines`), REST (`turn_on` on `GET /api/autonomous/merge/shadow`) and the
web **Merge shadow** card. **Turning merging on is your decision**; nothing
turns it on for you.

## What the merge shadow does — and what it never does

**Does:**

- Write one shadow merge plan per finished Automaton at the supervisor's release:
  the release size (`patch`, `minor`, `major` or `none`, from the Automaton's own
  release size or its kind), the next version computed from the base ref's
  version, the changelog heading and body from the Automaton's changelog draft
  file in its branch, else from its changelog entry task (strict format, empty
  otherwise — nothing is invented), with the source named in the plan, the README
  line, the registry row, and the parity-issue flag. An Automaton with neither a
  release size nor a kind takes both from the changelog heading.
- When no plan can be made, store one that says why (`plan_not_made`). A base
  version that cannot be read blocks the plan with `base_version_unread`.
- Settle merge conflicts in a **throwaway trial worktree** outside the project
  tree, uncommitted (`--no-commit --no-ff`), then remove the scratch tree; the
  conflicts, each with its file class, resolution and resolver, are recorded in
  the plan. No branch, tag or ref is ever created or moved and nothing is pushed.
- Run each gate under the same scope limit as a hand-merge shadow's commands,
  with the same gaps ([Memory and time limit](#memory-and-time-limit)), and wait
  for its turn: one shadow of either kind runs at a time. A gate over the limit
  fails with that reason. Where the limit cannot be put in force, the gates are
  recorded `skipped` with the reason and their commands are not run; the plan is
  still made, and its git then runs without a limit. Where it can, a plan does
  not start without the same room in memory, and the stored `plan_not_made`
  says so.
- Record each gate of the trial merge with its status — `pass`, `fail`,
  `timeout`, `skipped`, or `intermittent` (a test gate that failed first and
  passed when rerun) — and its duration, and each finding with a code and
  whether it blocks.
- Run the plan's checks before the trial merge: an Automaton task branch that
  holds commits the work branch does not blocks the plan with
  `unmerged_task_branch`, a recorded review verdict that names a commit other
  than the branch head blocks it with `review_stale`, and when either does the
  trial merge and every gate are then recorded as skipped
  (see "The plan's checks and gates" below).

**Never does:**

- Apply the release, bump the version, move main, create a tag, or push — the
  plan is a record, never a queue, and there is no second path back to the plan
  to apply it.
- Block, retry or fail the Automaton because a gate failed.
- Be a write surface for the operator: every read below is read-only, nothing
  is filed into the defect queue, and no gate, approval or automation consumes
  the comparison. Filing the recorded candidates into the defect queue is a
  separate job (see "What you still review" below).

A trial removes its own worktree however it ends. If the daemon stops while a
trial is running, the next start removes what was left under
`merge-shadow-scratch` in the data directory, before any new trial can begin: it
unregisters each trial worktree from its repository and deletes the trial
folder. It deletes nothing else in that folder and no other worktree of the
repository; as at the end of every trial, `git worktree prune` also forgets
registrations whose folder is already gone. The removed folders are logged and
written to the audit log as `autonomous_merge_trial_sweep`. There is no setting
for this.

## The plan's checks and gates

The plan does more than the trial merge. These checks run before it and inside
the gates — each is the replay of an event the phase's first tests meet again
(the autonomy handover plan, Phase 4):

**Unmerged task branch — `unmerged_task_branch` (blocks).** The first step of
the plan is the Automaton's own task branches: the ones named after the work
branch (`<branch>--tasks-…`). A task branch holding commits the work branch does
not blocks the plan with one finding per such branch, and the trial merge is not
run — every gate is recorded as `skipped` with the reason. That is the event
where a task branch is never merged back, replayed as a defect instead of being
discovered after ship.

**Stray root file — `stray_root_file` (blocks).** A check of an Automaton branch
as a merge candidate: one blocking finding per file the branch adds to the
repository root that the base ref does not track in its root tree, dotfiles
included. It catches the stray tracked file that would otherwise ride into the
merge at the repository root.

**Intermittent test gate — `intermittent` (a status, not a failure).** The
`test` gate that fails on its first run is run once more. When the rerun
passes, the gate is recorded `intermittent` with the detail `intermittent:
passed on rerun` — the first five lines of the failing run are kept as the
gate's finding — and it does not block the plan. When the rerun does not pass,
the first failure stands, with the rerun's status noted in the detail. A test
that fails and then passes is a real intermittent failure (a race, an unbounded
wait, a shared resource or a timing assumption), never "load": the gate names
it, the daemon files a defect record against it — the test name, the failure
message, the first lines of the failing output and the date, one record per
test name and commit (repeated runs at the same commit do not add records) —
and raises one alert titled with the test name. The record appears on every
surface that lists defects: the Housekeeping repairs card, REST, MCP, CLI and
comm ([the Housekeeping repairs howto](automaton-housekeeping-repairs.md)).
Fix it at the root — the race, the unbounded wait, the shared resource or the
timing assumption — in the test or the code it exercises: a passing rerun is
not a fix, and it is never repaired by a retry, a longer sleep, loading the
machine up before the run, or excluding the test. How to prove the fix (the
repeated run under the race detector) is in
[testing.md](../testing.md#proving-an-intermittent-test-fix). For the
comparison with the supervisor's own merge, an `intermittent` test gate counts
as a pass: a plain `pass` in the supervisor's gate record and an `intermittent`
gate in the plan agree, and a `fail` or `timeout` on either side still
differs. The plan's gate detail names the flaky tests (`flaky tests: …`), so the
flake stays visible next to the pass.

**Pinned lint tool — `lint_tool_unavailable` (blocks).** When the trial merge's
CI workflow pins a golangci-lint version, the `lint` gate runs that version, not
the copy on the host. The daemon looks in its own tools folder
(`<data dir>/tools/golangci-lint/<version>/`), then at the `PATH` binary when it
already reports the pinned version, and otherwise installs the pinned version
into the tools folder (`go install`, one install at a time, under a file lock,
bounded by a ten minute limit) and puts that folder first on `PATH` for the
gate. The gate's detail records the pinned version and which binary ran, and
from where (`tools folder`, `PATH` or `installed`). The host tool updater may
keep the host copy current without changing what the gate runs. When the pinned
version cannot be provided (no `go`, no network, the install failed, no data
directory) the gate fails with one blocking `lint_tool_unavailable` finding that
names the reason; `lint_version_mismatch` is raised only when the binary that
ran still differs from the pin.

**Lint version pin — `lint_version_mismatch` (blocks).** The `lint` gate records
the local golangci-lint version against the version the trial merge's CI
workflow pins — the `version` of a `golangci/golangci-lint-action` step in
`.github/workflows/ci.yaml`, a `v`-prefix aside. A difference fails the gate
with one blocking finding; a local version that cannot be determined counts as
a mismatch. With a pin the gate checks the binary it ran, as described above.
A CI workflow that pins nothing — no workflow, no such step, no `version` key —
or one that cannot be read, leaves the gate's status unchanged and adds only the
local version (and, when the pin could not be read, the reason) to the gate's
detail. It is the answer to the lint that differs between
local and CI.

**Plans-link gate — `check-plans-links`.** The gate runner runs the project's
make target of a given name — build, lint and test are the standard three in
the trial merge — and any other target can be run the same way, such as the
plans-link checker `check-plans-links`. A broken plan link fails that gate, and
the gate output reports only the count of broken targets; the checker never
names them. It is the answer to the broken plan link: a link that cannot resolve
keeps the merge from passing its gate.

**Review of an older commit — `review_stale` (blocks).** When a review verdict
on the work branch is recorded with the plan, the same step-0 run checks it
against the branch head: a verdict that names no commit, one that names a commit
the repository does not have, or one that names a commit other than the branch
head blocks the plan with a single `review_stale` finding — the review
examined some other commit, so its verdict says nothing about the work the
merge would land — and the trial merge and every gate are recorded as skipped.
A review of the current head produces no finding, and the check changes nothing
in the repository. It is the replay of the review that passed on a branch that
did not yet carry its fix.

**Failing tests named in the `test` gate.** When the `test` gate fails, its
detail names the failing tests — parsed from the run's `go test -json` output,
in the order they failed — and the first non-empty output line of the first
failing test (its first assertion), kept next to the original detail (e.g. `exit status 1`). A run that produced no JSON,
or none that failed, keeps its original detail unchanged. It is the answer to
the stale settings-count test: a test that fails because its expected count is
out of date fails the gate with its name and its assertion in the plan, not
lost in a wall of output.

**Hung gate suite — the timeout kills the whole process group.** Each gate's
process starts in its own process group, and every process the gate starts
inherits that group (on unix; elsewhere the timeout kills the gate's process
only, as before). When the gate's timeout ends, the whole group is killed, so
a hung PWA suite — one stuck on a browser or a server, and whatever it spawned
— ends together with the gate and nothing it started survives it; the gate is
recorded `timeout`. It is the replay of the PWA test suite that hangs: the gate
can only end by its timeout, and after it ends the suite is gone.

**Version bump that is not safe to run twice.** The planned version is derived
from the default branch's version and the release size alone — a pure function
of those two inputs, and a base that is not a plain `X.Y.Z` version (or a size
that is not `patch`, `minor` or `major`) is refused, nothing is guessed. The
trial tree's own version is only ever compared against the result, never used
to compute it: planning twice over the same base and size gives the same
planned version, and a trial tree that already carries the bump is reported as
already at planned (with the version files that differ from the planned
version — or hold no version at all — listed as stale). A bump applied twice
therefore cannot move the version twice.

## Where the shadow state is read

All five surfaces proxy one daemon endpoint and read — none of them writes.
Each also carries the [turn-on report](#the-count-and-the-turn-on-report) on
shadowed hand merges (REST `turn_on`, CLI `merge-shadow report`, comm
`autonomous merge-shadow report`). The per-size counts and the `streak` field in
the table below are the older finish-time comparisons, which never count toward
turning merging on:

| Surface | What it reads |
| --- | --- |
| **REST** | `GET /api/autonomous/merge/shadow` (read capability required; `405` with `Allow: GET` for any other method) → `projects[]`, each with `plans` (the stored shadow plans), `comparisons` (the stored shadow comparisons), `counts` (per release size `patch`, `minor`, `major`, `none`: matched and different comparison counts) and `streak` (`length` the most recent consecutive zero-major-difference comparisons, `total`, `threshold` and `met`; absent for a project with no stored comparisons). An empty `projects` list is the valid empty state, not an error. |
| **MCP** | `autonomous_merge_shadow_status` — read-only; the same answer, with an optional `project` argument to restrict it to one project. |
| **CLI** | `datawatch autonomous merge-shadow status` — matched and different counts per release size, plus `agreement streak N of T (met|not met, C compared)` per project, or `no merge shadow comparison exists yet` while nothing is stored; `datawatch autonomous merge-shadow compare <automaton-id>` — that Automaton's comparison: matched, different, not-compared, then each difference with its field, severity, planned value and landed value (or `No merge shadow comparison exists for Automaton <id>`). |
| **Comm channel** | `autonomous merge-shadow` — one summary line: `Merge shadow: patch 4 matched, 1 different; minor …; major …; none …; streak: a 2/3 not met, b 4/3 met`; `No merge comparisons yet` while nothing is stored. It takes no arguments. |
| **PWA** | The **Merge shadow** card on the **Events** tab (the Setup and policy sub-tab was removed): matched and different per release size, summed over all projects (plain figures — the card carries no links of its own). Rendered only when the shadow is enabled **and** at least one comparison has been stored — otherwise the card is absent from the page, which is the expected state, not a failure. |

**Why the comparison reads can come back empty.** The post-ship flow does not
persist a comparison record yet: the hook persists the **defect candidates**, and
the `merge-comparisons/` store exists in the code with nothing in the production
flow writing to it (see "What is still yours to do" in
[merge-pipeline.md](merge-pipeline.md#what-is-still-yours-to-do)). Until that
wiring lands, every comparison read above returns nothing: the `comparisons`
lists and `counts` stay empty, the CLI answers "no comparison … exists", the
comm channel answers `No merge comparisons yet`, and the PWA card stays hidden.
The stored **plans** are already listed per project on every surface. The defect
**candidates** have no operator-facing read at all yet — they are the JSON file
under the data directory (`<data directory>/defect-candidates/<automaton id>.json`).

## The four settings

All four keys live under `autonomous.merge_shadow` and are **on by default** —
the block behaves as if the defaults were written. An unset block and a block set
to its defaults are indistinguishable.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `autonomous.merge_shadow.enabled` | bool | `true` (when unset) | Master switch: when `true` the supervisor's release step runs the shadow plan and a `merge_step` shipped record [shadows the hand merge](#shadowing-a-hand-merge); when `false` neither happens. It is not a mode — there is no `on` state. |
| `autonomous.merge_shadow.gate_timeout` | duration | `20m` | The wait budget each gate of the throwaway trial merge may use before giving up — a per-gate budget, not a cap across all gates. When the budget ends, the gate's whole process group is killed (unix), so a hung suite leaves no children behind (see "Hung gate suite" in the checks section). A value that is not a positive Go duration is refused with the problem named on every write surface (nothing is written); a stored value that fails to parse falls back to the default at read time. |
| `autonomous.merge_shadow.plan_keep` | int | `200` | How many shadow merge plans are kept per project; anything older than the newest N is pruned. Values below `1` fall back to the default. |
| `autonomous.merge_shadow.agreement_streak` | int | `5` | The agreement streak threshold: the number of most-recent consecutive stored comparisons a project needs — with **no major difference** in any of them — before its streak reads `met`. It is the machine-readable form of the handover evidence bar, counted continuously. A value below `1` is refused on write; a stored value below `1` falls back to the default at read time. |

### How the streak is counted

- A comparison **breaks the streak** only when it holds at least one **major**
  difference (wrong or missing version, a planned heading, README line, registry
  row or parity issue that did not land, a planned gate missing from or different
  in the manual gate record). A comparison that differs only in **minor** detail
  does not break it.
- `length` counts the most recent consecutive zero-major-difference comparisons
  of a project, newest first; `total` is the number of stored comparisons
  counted. `met` is `length >= threshold`, with `threshold` the configured value
  in effect (the default `5` when unset). A project with no stored comparisons
  has no streak at all — every read surface shows none for it.
- The streak is a read, not a gate: nothing is approved, switched or filed on
  the strength of it, and it resets silently when a major difference lands.

## Where the settings can be set

The settings are the same no matter which path writes them — one settings
block, one place it is read back from:

| Path | How |
| --- | --- |
| **YAML** | `config.yaml` → `autonomous.merge_shadow.enabled`, `autonomous.merge_shadow.gate_timeout`, `autonomous.merge_shadow.plan_keep`, `autonomous.merge_shadow.agreement_streak` |
| **REST** | `PUT /api/config` with any of the three keys (the `GET /api/config` read returns the merged default for each) |
| **MCP** | The generic `config_set` tool, with the key `autonomous.merge_shadow.<key>` and its value. The shadow has no dedicated MCP setter; `get_config` reads it back. |
| **CLI** | `datawatch config set autonomous.merge_shadow.enabled true|false` and friends |
| **Comm channel** | `configure autonomous.merge_shadow.enabled=false`, `configure autonomous.merge_shadow.gate_timeout=1m`, `configure autonomous.merge_shadow.plan_keep=50` |
| **Web UI** | Settings → Automation → **Merge shadow** group: one toggle (`enabled`) and two fields (`gate_timeout`, `plan_keep`). The state read above lives on the **Merge shadow** card on the **Events** tab |

## Reading the counts on each surface

The counts are tallied per release size, in the fixed order `patch`, `minor`,
`major`, `none`. One comparison is counted once: it is **different** when it
holds at least one difference, and **matched** otherwise. The tally is the
number of comparisons, not the number of fields.

- **REST** — `counts` on each project: `{"patch": {"matched": 4, "different": 1}, …}`.
  Nothing is summed; add the projects yourself.
- **MCP** — the same per-project `counts`; pass `project` to read one project.
- **CLI `status`** — one line per size, summed over all projects. Every size is
  printed, so a zero is visible.
- **CLI `compare <automaton-id>`** — one Automaton only. It prints its `matched`,
  `different` and `not_compared` field counts, then each difference as
  `<field> [<severity>]: planned “…”, landed “…”`. A missing landed value shows
  as `(missing)`.
- **Comm** — one line, `Merge shadow: patch 4 matched, 1 different; …; streak: a 2/3 not met, b 4/3 met` (the `streak:>` part only when at least one project has a stored comparison).
- **PWA card** — the same per-size figures, summed over every project, shown only
  when the shadow is enabled and at least one comparison is stored. The card
  carries no agreement streak.

The `streak` on the REST, MCP and CLI surfaces is per project and uses the same
rule on every one (same function, same threshold, same zero-major-difference
test): `met` is the streak length reaching `autonomous.merge_shadow.agreement_streak`.

Read the empty states as facts, not faults. `projects: []`, `no merge shadow
comparison exists yet`, `No merge comparisons yet`, and a missing card all mean
the same thing today: no comparison is stored.

## From a difference to a defect candidate

Each difference the grader finds becomes one **defect candidate**. The steps:

1. **Grade.** Each field is compared with the landed value read from the default
   branch's ref. A difference is **major** when a version is wrong or missing, a
   planned changelog heading, README line or registry row landed nowhere, a
   required parity issue did not land, or a planned gate is absent from or
   different in the manual gate record. It is **minor** when a heading, README
   line or registry row drifted in wording, or a parity issue landed although
   the plan did not require one.
2. **Record.** The candidate carries its Automaton, field, planned value, landed
   value, severity, release size, status `candidate` and creation time. Its key is
   derived from that content, so the same difference is stored once.
3. **Stop there.** The candidate is written to
   `<data directory>/defect-candidates/<automaton id>.json` and nothing else. It
   is not filed into the defect queue, it does not alert, and it does not hold or
   block anything. Filing is the defect intake's job, and no read surface shows
   candidates yet.

Two lines cannot yet produce a difference from the shipped flow, so a silent
match there is not evidence. The parity-issue line compares the plan's flag with
itself, so a required parity issue that never landed is not caught. The gate line
has no manual gate record in that flow, so gates are counted as *not compared*,
never as failures. Count these as known blind spots when you grade a merge by
hand.

## Switching from shadow to on

What you read before turning datawatch's merging on is the
[turn-on report](#the-count-and-the-turn-on-report).

The shadow itself has no `on` state: `autonomous.merge_shadow.enabled` is only a
switch for writing the plan. The shadow-to-on decision belongs to the **release
approval modes** of Phase 4 of the
[autonomy handover plan](../plans/2026-11-03-autonomy-handover-plan.md). Those
modes (`auto`, `ask`, `manual`, one per release size) are designed and filed as a
draft; **no approval-mode setting exists yet**. Until they land, the daemon's merge
runs in shadow beside the supervisor's manual merge, and nothing is switched.

The handover plan sets the switch's terms, recorded here so the evidence is read
the same way every time:

- **Evidence bar.** Ten merges where the daemon's plan equals the manual merge or
  is better, at least two with conflicts, at least two with PWA changes, and no
  blocking comparison defect.
- **Who decides.** The supervisor validates the checks and reports the
  comparison. Patch and minor modes are the supervisor's to move toward `auto` as
  the daemon improves. The major mode stays `ask` unless the operator changes it.
- **Record.** Each mode change is kept as a decision with its evidence.
- **Falling back.** After a switch, a size drops back to `ask` on a failed
  validator, a red release CI within its window, or a merge that needed a manual
  fix. The daemon raises an alert and files a defect.

Before you use that bar, know its limit: the comparison records are not stored
yet, so the evidence has to come from the stored plans and the defect candidates
in the data directory. Check the plan against the manual merge by hand until the
comparison reads show data.

## Do not confuse

- **Merge shadow (`autonomous.merge_shadow.*`)** — the shadow merge plan: what,
  recorded, `applied` stuck at `false`. This page.
- **Merge pending (`autonomous.automation.merge_pending_*`)** — the live
  *alert* that a finished Automaton's merge has not landed on main. It is a
  different settings block with a different job
  (see [automation-tab.md](automation-tab.md)).
- **Merge pipeline (`autonomous.merge_pipeline.*`)** — the *real* merge: the
  steps that move the release. The shadow plan reads the pipeline's steps to
  know what would happen (see [merge-pipeline.md](merge-pipeline.md#the-shadow-merge-plan)).

## What you still review

The merge shadow never applies, files or blocks — so the review is on you. Read
the stored plan for any finished Automaton (REST, MCP, the CLI `compare` or the
comm channel; the PWA card shows the comparison, not the plan), then review:

- Every difference the shadow comparison grades — that is the contract with the
  manual merge; the comparison is evidence, not a gate.
- Every defect candidate in the data directory's
  `defect-candidates/<automaton id>.json` — the candidates have no read surface
  today, and filing them into the defect queue is a separate job.
- The plan's findings that name a test to watch or a merge to fix: the
  `intermittent` gate (a test that failed and passed on rerun is still a
  test to watch), the failing tests named in a failed `test`
  gate's detail (a stale expected count is a test to fix before the next merge),
  and the blocking `unmerged_task_branch`, `stray_root_file`,
  `lint_version_mismatch`, `lint_tool_unavailable` and `review_stale` findings (a `review_stale` review
  is a verdict on an older commit — the current head is not reviewed yet, so
  review it before the merge lands) (see
  [The plan's checks and gates](#the-plans-checks-and-gates)).
- The parity-issue and gate lines in the plan, per
  [merge-pipeline.md](merge-pipeline.md#what-is-still-yours-to-do).
- The fact that comparison records are not persisted yet — the comparison
  surfaces above stay empty until that lands; the plan is the one read that
  already works.
- Whether the Phase 4 evidence bar is met before you step out of the loop entirely —
  the shadow is how you collect that evidence
  ([2026-11-03-autonomy-handover-plan.md](../plans/2026-11-03-autonomy-handover-plan.md),
  Phase 4).

## Related

- [merge-pipeline.md](merge-pipeline.md) — the walkthrough; the shadow merge plan in
  `merge` and the settings block it reads.
- [api/autonomous.md](../api/autonomous.md) — the autonomy endpoints the daemon
  exposes (the shadow state is `GET /api/autonomous/merge/shadow` beside the
  merge reads).
- [the merge-shadow settings block](../datawatch-definitions.md#merge-shadow) — the
  settings block as a reference.
- [the autonomy-handover plan](../plans/2026-11-03-autonomy-handover-plan.md) — the
  shadow → on → off handover that these settings serve (Phase 4).
