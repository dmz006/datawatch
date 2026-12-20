---
docs:
  index: true
  topics: [merge, pipeline, conflict, release, ship, automata, autonomous]
exec_params:
  - {name: project, required: false, description: "Project name; leave empty for the merge base repository"}
exec_steps:
  - tool: autonomous_merge_pipeline_get
    description: Read the pipeline in effect for the project, where it came from and why, the conflict policy and model, the release approval modes in effect, and any per-project overrides
    args: {project: "{{params.project}}"}
    read_only: true
  - tool: autonomous_merge_pipeline_validate
    description: Check the project's repository pipeline file without saving anything; every problem is named
    args: {project: "{{params.project}}", file: "true"}
    read_only: true
---
# How-to: Merge pipeline

The merge pipeline is the ordered list of steps that takes finished branches to
shipped: checks, merge, version bump, changelog, tag, push and deploy. Every
project has one. You can keep it in a file in the project's own repository,
keep it as a record the daemon holds, or do neither and use the built-in
pipeline. This guide shows how to define it each way, which one wins, how to see
what is in effect, how merge conflicts are handled and who approves a release
before it ships.

In the web app the merge pipeline settings are in **Settings → General →
Automata**; they are no longer on the Automata pages. Only the place moved: the
same keys are available on all six surfaces (YAML, web app, CLI, REST, MCP and
the comm channel), and the old API keys (`autonomous.merge_pipeline.*`) still work
unchanged.

This how-to belongs to the tutorial and onboarding material. The
[onboarding report](onboarding-report.md) points at it when a project still uses
the built-in pipeline.

## What a pipeline looks like

A pipeline is a list of steps. Each step has a `name`, a `kind` and either a
shell `command` or a built-in `action`.

```yaml
steps:
  - name: test
    kind: test
    command: make test
    on_failure: stop
  - name: lint
    kind: lint
    command: make lint
    requires_make_target: lint
  - name: merge-branches
    kind: ship
    action: merge_branches
  - name: deploy
    kind: deploy
    action: deploy_latest
    on_failure: continue
```

| Field | Meaning |
|---|---|
| `name` | A label for the step, shown in the run record. |
| `kind` | `test`, `lint`, `version_bump`, `changelog`, `ship`, `tag`, `deploy`, `post_ship_hook` or `custom`. |
| `command` | A shell command line. Give this or `action`, never both. |
| `action` | A built-in: `rebase_onto_main`, `check_branch_versions`, `merge_branches`, `set_release_version`, `insert_changelog_heading`, `set_readme_release_line`, `commit_release_bump`, `tag_release`, `validate_release_bump`, `push_release` or `deploy_latest`. |
| `dir` | A folder inside the project to run in. Empty means the project root. |
| `on_failure` | `stop` (the default) ends the run at this step; `continue` records the failure and runs the next step. |
| `requires_make_target` | Run the step only if the project's Makefile defines that target. |
| `timeout` | How long the step may run. Empty uses the runner's default. |

A pipeline that does not validate is refused with every problem named, so you
fix them all in one pass.

## Who can make a step run

A step is a shell command the daemon runs on its own machine. Anyone who can set
the daemon's pipeline record or start a merge run can make the daemon run a
command, including a federation peer. Both need `autonomous:write`, so grant it
only to people and peers you would let run commands on that machine. A project
with a usable pipeline file in its own repository uses that file first, unless
you change the source order.

## Define a pipeline in a repository file

Commit a file named `.datawatch/merge-pipeline.yaml` in the project (the name is
a setting, see below). The pipeline then travels with the code and is reviewed
like any other change.

1. Write the steps as shown above.
2. Check the file before you rely on it:
   - CLI: `datawatch autonomous merge-pipeline validate --repo-file`
   - MCP: `autonomous_merge_pipeline_validate` with `file` set to `true`
   - Chat: `autonomous merge-pipeline validate file`
3. Read what is in effect (next section).

## Define a pipeline as a daemon record

Use a record when the repository cannot hold the file, or when you want one
pipeline kept by the daemon.

- CLI: `datawatch autonomous merge-pipeline set-record --from-file pipeline.yaml`
  (use `-` to read standard input)
- MCP: `autonomous_merge_pipeline_set_record` with `yaml` or `definition`
- Chat: `autonomous merge-pipeline set-record <pipeline as YAML or JSON>`
- PWA: Settings → General → Automata → Merge pipeline > Edit the daemon record

To remove it: `datawatch autonomous merge-pipeline clear-record`, the same tool
with `clear` set to `true`, or Remove record in the PWA.

## No project yet

Nothing above needs a registered project: a read without a project name uses
the merge base repository, and the pipeline resolves and runs inside it. When
neither a registered project nor a merge base repository is set, the read
answers HTTP 400 with the code `project_required` (a JSON body with
`code: "project_required"`).

In the PWA you never see a raw error: in Settings → General → Automata, the Merge
pipeline card shows an empty state instead. To fix it, choose a project in
the card's project field (or pass the project argument of the API call or
the MCP tool, or `--project` on the CLI), or set the merge base repository
with the `worktree_base_repo` setting (`autonomous.worktree_base_repo`) —
the empty state links to this section. That setting is a repository path the
operator points at the daemon's working root, so it has no PWA settings
field; every other surface can set it:

| Surface | How |
|---|---|
| YAML | `autonomous.worktree_base_repo: /path/to/base-repo` in `~/.datawatch/config.yaml` |
| CLI | `datawatch config set autonomous.worktree_base_repo /path/to/base-repo` |
| Web UI | N/A — no settings field (a repository path, not a settings entry); the empty state links here |
| REST API | `PUT /api/config` with `{"autonomous.worktree_base_repo": "/path/to/base-repo"}` |
| Comm channel | `configure autonomous.worktree_base_repo=/path/to/base-repo` |

Once it is set, the reads above — `datawatch autonomous merge-pipeline show`,
`autonomous_merge_pipeline_get`, `autonomous merge-pipeline` and the card —
resolve the pipeline in the base repository without a project name, and the
card's empty state becomes the pipeline itself.

## Which folder a run happens in

A merge run for a named project (`project` of
`POST /api/autonomous/merge/run`) happens in that project's registered folder:
the branches are merged there and the pipeline file is read there.

- A project with no registered folder runs in the merge base repository. So
  a run that names no project takes the Automaton's project; with no Automaton, or none for it, the merge base repository.
- The project named like the merge base repository's folder always runs in the
  merge base repository, also when another folder is registered for it.
- The merge base repository must be set, even for a project with its own
  folder. A pause on it, or on the folder of the run, answers HTTP 409. A pause
  set on a project's own folder while its run is under way does not stop that
  run's push.

The supervisor watch shows a project that is still run in the merge base
repository instead of a folder of its own as a
[`work_area_fallback` finding](automation-supervisor-watch.md#what-the-watch-reports).

Some things do not follow the project's folder yet:

- Which Automata are ready to merge, and the record that one has landed, are
  read from the merge base repository.
- The supervisor loop runs the merge of each Automaton in the folder of the
  project the Automaton names, and in the merge base repository when it names
  none or that project has no folder.
- A push that a restart interrupted in another folder is recorded at the next
  run in that folder, not at daemon start.
- The `autonomous.deploy` settings are one set for the daemon: a deploy step
  of a run in another folder runs in that folder with those settings.

## Which one wins, and how to see it

The sources are tried in the order set by `autonomous.merge_pipeline.source_order`.
By default that is the repository file first, then the daemon record. The
built-in pipeline always applies last, so a project with neither still has a
pipeline.

If the repository file exists but cannot be used (it is unreadable, too large,
not valid YAML or fails validation), `autonomous.merge_pipeline.fallback_on_bad_file`
decides: `record` (the default) uses the daemon record, `default` uses the
built-in pipeline, `none` uses nothing and the merge run does not start. The
problem is always reported, whichever you choose.

To see the result:

- CLI: `datawatch autonomous merge-pipeline show [--project P]`
- MCP: `autonomous_merge_pipeline_get`
- Chat: `autonomous merge-pipeline`
- PWA: Settings → General → Automata → Merge pipeline

The answer names the source in effect (project file, daemon record or built-in
default), the reason in plain language, any problem found with the file even if
another source was used, the steps in order, the conflict policy and model. The
text answers (CLI, chat, MCP) also name the release approval modes in effect for
the project as a `Release approval: patch …, minor …, major …` line, and the
JSON body of `GET /api/autonomous/merge-pipeline` carries them as
`release_approval_in_effect`. The PWA card shows the same three modes under
Release approval, one select per size, and a change there is saved as that
project's override (see [Release approval modes](#release-approval-modes)).

## Choose the conflict policy

When merging a branch conflicts, `autonomous.merge_pipeline.conflict_policy`
says what happens:

| Policy | What happens |
|---|---|
| `stop_and_ask` | The merge is aborted, the project is unchanged and you are asked. |
| `mechanical` | Conflicts where both sides only added lines are resolved automatically. If anything else is left, the merge is aborted and you are asked. |
| `mechanical_and_model` (the default) | The mechanical step runs first, then a model proposes the rest. A proposal is used only if it passes the test step. Otherwise you are asked. |

A policy that needs a model falls back to `stop_and_ask` when no model is set or
the model cannot be reached; the show output says so.

## Choose the conflict model

`autonomous.merge_pipeline.conflict_model` names an entry in your LLM registry
(an entry name, not a model name: a value that names no enabled entry makes the
policy stop and ask, and the show output says so). A run sends the conflict to
that entry directly: an entry with an API is called as it is, and a
session-style entry (such as a `claude-code` one) runs as a one-shot session on
that entry and its model. The planner is never used, so the prompt carries no
planning text and no other model can answer. A session-style entry has tools;
the conflict text it reads comes from the repository, so choose the entry with
that in mind.

Leave it unset to use the built-in default name, which is the non-Opus daemon
default (`sonnet`); set it to an empty string for no model. A model the
operator names is always used as written — an operator who wants a premium
(Opus-class) model on the merge line pins one here. The setting never adds,
edits or removes a registry entry, so make sure the name you give exists. If
you run a model of your own, name that one.

See also [Explicit model policy](explicit-model-policy.md) — the daemon-wide
rule that a `claude-code` model is always one that was named, never the
backend's built-in (account) default.

## Per-file conflict rules

A pipeline (file or record) can say how a conflict in a particular file is
settled:

```yaml
conflict_rules:
  - {path: docs/reference.md, rule: keep_main}
  - {path: "docs/notes/*.md", rule: keep_both}
```

`path` is a file path, or a pattern for one folder level. The first rule that
matches wins. `keep_main` takes main's side of each conflicting hunk,
`keep_both` takes main's lines followed by the branch's, and `ask` always asks
you. Lines that did not conflict keep both sides' changes. A file no rule
matches keeps the handling of its [class](#conflict-classes), and anything left
unsettled asks. Rules apply under `mechanical` and `mechanical_and_model`;
**`stop_and_ask` ignores them, so under it they do nothing.** That includes a
`mechanical_and_model` setting that is acting as `stop_and_ask` because its model
is not available. A file that was deleted or renamed on one side is never
settled by a rule.

**`keep_main` silently drops the branch's side of every conflicting hunk.** For
a `CHANGELOG.md` rule, a line the branch added where main also added one is
gone from the result, with no question and no warning. Use it only for files
where losing the branch's side is acceptable.

## Conflict classes

Before any model is asked, a conflicted merge is settled mechanically, file by
file, by the rule of the file's class. The class comes from the file's path:

| Class | Files | Mechanical rule |
|---|---|---|
| `code` | any file not named by another class | settled only when every conflicting hunk has both sides only adding lines; both sides are kept |
| `document` | any `.md` file, and anything under `docs/` | the same additive rule as `code` |
| `changelog` | `CHANGELOG.md` | additive hunks keep both sides; a hunk that is not additive is left |
| `version_line` | the files named in `version_files` | a hunk that changes only a version number keeps the ours side; any other hunk is left |
| `readme_line` | `README.md` | the same rule as `version_line` |
| `locale` | the top-level `*.json` files under `internal/server/web/locales/` | keys added on either side are kept from both; a key changed on both sides keeps the ours value |
| `generated` | files under `internal/docsindex/assets/` and `internal/server/web/docs/` | the ours side is kept and the file is rebuilt from its sources, when the project has a docs-index target |

A conflict that no rule settles is left for the conflict policy: a model
proposal under `mechanical_and_model`, or your answer otherwise. Binary files
are never settled mechanically.

**`stop_and_ask` resolves nothing.** Under that policy the mechanical step does
not run and no model is asked. The merge is aborted, the project is left as it
was before the merge, and you are asked.

## Conflict mode

`autonomous.merge_pipeline.conflict_mode` says what a model proposal that passes
the test step does. The default is `shadow`.

| Mode | What happens |
|---|---|
| `shadow` (the default) | The model runs and its proposal is tested, then recorded on the merge attempt as computed. The project is never changed: it stays at its pre-merge commit. The counter is not touched. |
| `on` | A passing proposal is committed and the project fast-forwards to it. The conflict counter goes up for each applied code or document conflict. |

With `on`, the first N applied conflicts of a project are held for your
confirmation (see the next section). With confirmation off (N is 0), every
passing proposal is applied straight away.

Shadow mode is the way to see what the model would have done before you let it
change a project. Switch to `on` only after the recorded proposals look right.
The PWA card and `GET /api/autonomous/merge-pipeline` show the mode in effect.

## Confirm the first N model conflicts

`autonomous.merge_pipeline.conflict_confirm_first_n` is how many of a project's
first model-resolved conflicts wait for you to confirm them. The default is 5.
Setting it to 0 turns confirmation off, so `on` applies every passing proposal.
Confirmation is active only when the mode is `on` and N is above 0. The count is
kept per project, so each project gets its own N confirmations.

Only code and document conflicts are counted. A conflict settled by a mechanical
rule in the changelog, version, README, locale or generated classes is not
counted, and a mechanical settlement never asks you.

What the confirmation looks like: when a passing proposal falls within the first
N, the merge is aborted and the project is left at its pre-merge commit. You get
an operator question that names the branch, the files and the number of hunks
the model would change. The proposal is stored as pending until you answer it.
Confirming applies the stored proposal and counts it; until then, the project
does not change. Once N conflicts have been counted, later proposals are applied
without asking.

## Read the counter

The counter appears in the `conflict_confirmation` block of the merge pipeline
read. The same block is shown in four places:

- **CLI**: `datawatch autonomous merge-pipeline show` prints a
  `Conflict confirmation:` line after the pipeline text.
- **REST**: `GET /api/autonomous/merge-pipeline?project=NAME`, the
  `conflict_confirmation` object (see the [autonomous API](../api/autonomous.md)).
- **MCP**: `autonomous_merge_pipeline_get` returns the same line as its text
  answer, and the same object as its JSON body.
- **Card**: Settings → General → Automata → Merge pipeline shows
  `Conflict confirmations: <count> conflicts confirmed · <remaining>
  confirmations remaining`.

The block holds `mode` and `confirm_first_n` (the values in effect for the
project), `counted` (the conflicts counted so far), `remaining` (N minus counted,
never below zero), `enabled` (true only when the mode is `on` and N is above 0)
and `error`. When the counter cannot be read, `counted` and `remaining` are
`null` and `error` says why. The card then shows no count, and it shows nothing
at all while confirmation is off.

## Release approval modes

Release approval decides what happens to a prepared release before it leaves the
machine: the tag, the push and the deploy. The daemon's merge run prepares the
release in every mode — the branches are merged, the version is bumped, the
changelog is written and the commit is made. The mode decides who ships it.

### The three modes

| Mode | What the daemon does |
|---|---|
| `auto` | Runs the checks. When they pass, it ships the release and reports afterwards. Nobody is asked first. |
| `ask` | Prepares everything, raises one decision with the merge plan, and ships only after a yes. |
| `manual` | Prepares the release and reports. A person ships it. |

In every mode a failed check holds the release for a person to look at. It is
never shipped on a failed check, and "auto" never overrides that. See
[The release gate](#the-release-gate).

### The three sizes

Each size of release has its own mode, under one key per size: `patch`, `minor`
and `major`. Which size a given release is (patch, minor or major) is decided
elsewhere, by the release's own versioning. This setting does not choose the
size; it only says what to do with a release of each size.

### The defaults

| Size | Default mode |
|---|---|
| `patch` | `auto` |
| `minor` | `auto` |
| `major` | `ask` |

A major release is never shipped quietly. A release whose size cannot be read
resolves to `ask`, never to shipping.

### Resolution order

For each size, the mode in effect is the first one that is set:

1. the project's override, under `autonomous.merge_pipeline.projects.<project>.release_approval`;
2. the global value, under `autonomous.merge_pipeline.release_approval`;
3. the default in the table above.

A size left unset inherits. Sending `null` for a size clears the override and
the size inherits again.

### Set the mode on each surface

Each surface sets the same keys. A mode is only `auto`, `ask` or `manual`.

- **config.yaml** — the global modes, in the `autonomous.merge_pipeline` block:

  ```yaml
  autonomous:
    merge_pipeline:
      release_approval:
        patch: auto
        minor: auto
        major: ask
  ```

- **Web UI** — Settings → General → Automata, in the Merge pipeline group, has one field per size. Set the Major field to `ask` to change the global default. For one project, the Merge pipeline card has a Release approval select per size, and choosing a mode there saves that project's override.
- **REST API** — `PUT /api/config` with the dotted key:

  ```
  PUT /api/config
  {"autonomous.merge_pipeline.release_approval.major": "ask"}
  ```

- **Comm channel** — the `configure` verb:

  ```
  configure autonomous.merge_pipeline.release_approval.major=ask
  ```

- **MCP** — `autonomous_config_set` with the size argument. Add `merge_pipeline_project` to set it for one project only:

  ```
  autonomous_config_set(merge_pipeline_release_approval_minor="manual", merge_pipeline_project="myproject")
  ```

- **Command line** — `datawatch config set`:

  ```
  datawatch config set autonomous.merge_pipeline.release_approval.major ask
  ```

A value outside the three modes is refused on every surface, with the key named,
and nothing is stored. The same goes for a size that is not `patch`, `minor` or
`major`.

### Read the mode in effect

Read the modes that apply to a project, with the inheritance already resolved:

- **Merge pipeline view** — the Merge pipeline card in Settings → General → Automata shows the mode in effect for each size.
- **Command line and chat** — `datawatch autonomous merge-pipeline show [--project P]`, or the chat verb `autonomous merge-pipeline`. The text answer carries a `Release approval: patch …, minor …, major …` line.
- **MCP** — `autonomous_merge_pipeline_get`. Its answer carries `release_approval_in_effect`, the resolved mode for each size.
- **REST API** — `GET /api/autonomous/merge-pipeline?project=NAME` carries the same `release_approval_in_effect`. `GET /api/config` returns the effective `release_approval` block for the global settings.

For one project, the mode in effect is what the merge run will act on. Read it
before you change a size, because the project's own override wins over the
global value.

A project can also have its own mode for one size. For example, to leave the
defaults in place and make one project ship minor releases manually:

```yaml
autonomous:
  merge_pipeline:
    projects:
      myproject:
        release_approval:
          minor: manual
```

### Answer the decision

In `ask` mode the daemon raises one decision for the release, once per project,
Automaton and size. It appears as the question "Ship this release?", with the
merge plan in it: the project, the Automaton, the size, the version the release
would get, the branches it merges, the checks and their results, and the steps
that would leave the machine, in the order they would run.

Answer it with **yes (ship it)** to let the run ship the release, or **no (do not
ship)** to hold it. "No" is the default, so an unanswered decision never ships.
Answer it where questions are answered: the question list in the web UI, the chat
channel, or the `question_answer` MCP tool. In the question list it is a decision
raised by the daemon's release approval for the project, not a question another
person asked, and it has no route of its own — the ordinary question answer is the
only answer path, so nothing release-specific has to be called. A later answer
replaces an earlier one,
and only the current answer counts. A run that is re-run for the same release
finds the decision already raised rather than raising a second one.

### Changing a mode

Moving a size toward `auto` — above all `major`, which is `ask` by default — is a
decision to make deliberately and record with its evidence. In `auto` the daemon
ships that size on its own once the checks pass, and a failed check still holds
the release for a person in every mode.

## Starting a merge run

A run merges only what the [merge selection rule](landing-record.md#what-datawatch-may-merge)
picks: exactly one Automaton branch, held to the selected commit. Any other
request is recorded as a failed run that says why.

A merge run is started with `POST /api/autonomous/merge/run` (there is no CLI,
MCP, chat or web action for it). It is **off by default**: turn it on with
`datawatch config set autonomous.merge_deploy_run_enabled true`. While the
setting is off the request is refused with a message naming it and is written to
the audit log. When it is on, a run can push the release: `autonomous.push_and_tag`
does not stop it, and the [release gate](#the-release-gate) decides from the
release approval mode. The setting also holds the supervisor loop's merge step
(`run_merge_until_conflict`) and its deploy step (`deploy_after_ship`), as does
the operator pause; see
[the supervisor loop](supervisor-loop.md#the-merge-and-deploy-steps-are-held-by-default).
See
[the definition](../datawatch-definitions.md#autonomous-merge-deploy-run-enabled).

## The release gate

When the daemon's merge run prepares a release, a release gate stands between the prepared work and anything that leaves the machine. It applies to every leaving step — the `tag_release`, `push_release` and `deploy_latest` actions and the tag, deploy and post-ship-hook steps — and decides at most once per run, before the first of them runs; the decision is cached and applies to every later leaving step, so the run cannot answer the push differently from the tag.

What the gate keeps back is the leaving steps: the tag is not made, nothing is pushed and the deploy does not run. The preparation (the merge, the version bump, the changelog and the commit) happens only in the [scratch tree](#a-run-works-in-a-scratch-tree), so a held run leaves your main and your branches as they were. It is prepared and checked again by the next run, and no post-ship hook runs for it.

The checks are the ground rule, and the mode decides the rest:

- **A failed check never ships, in any mode, and never asks.** A "yes" against failed checks could only be honoured by shipping them, so the leaving steps are skipped and the run holds for a person to look at what failed.
- **`auto`** — with the checks passing, the leaving steps run as before and nothing is asked.
- **`ask`** — the gate raises one yes/no question, ending "Ship this release?", with the plan in it: the project, the Automaton, the size, the version it would get, the branches it merges, the checks and their results, and the leaving steps in the order they would run. The options are "yes (ship it)" and "no (do not ship)", and "no" is the default. The run ships only when the question is answered yes, and then its first leaving step records that it was approved by the operator, with the question id. A re-run for the same project, Automaton, size and selected commit finds the question already raised, answered or not, rather than raising a second one: the held release is built again, and ships if the answer is yes. A new commit on the branch is a new question. A changed mind replaces the earlier answer — only the current one counts.
- **`manual`** — the leaving steps are held for a person and no question is raised; the operator ships the release.

The gate never guesses: if the `ask` mode cannot raise its question, the leaving step fails and the run stops short of the ship.

Nothing in the run's record hides the hold. The steps the gate keeps back are still listed, skipped with the gate's note — the mode, the size (or "not read") and the reason — in the run's steps, in `pipeline_runs` of `GET /api/autonomous/merge` and the PWA's merge status view, beside the steps that did run.

## How a model proposal is tested before use

Your project is never touched while a model is working. For each conflict the
daemon:

1. Redoes the merge in a throwaway scratch worktree and resolves the additive
   hunks mechanically.
2. Sends the remaining conflicting hunks, as data, to the conflict model and
   accepts only a reply that is exactly one resolution for every hunk, with no
   conflict markers left.
3. Applies the proposal in the scratch tree and runs the pipeline's test step
   there.
4. Only if the test step passes does it commit the merge and move the project to
   it. On any failure, timeout, oversized prompt or unreadable reply, the scratch
   tree is thrown away, the project is unchanged and you are asked.

## Choose the release size

Every ship steps the project's version by one: `patch`, `minor` or `major` —
or steps no version at all (`none`). How much a merge steps is its
**release size**, and the daemon resolves it for each Automaton, most
specific layer first. The resolution is stored and readable now; the merge's
version step that applies it is wired in the work that follows, so until then
a set size does not change what a ship bumps (see the note at the top of
[release size and milestones](release-size-and-milestones.md)):

| Layer | What decides it |
|---|---|
| Explicit | The Automaton's own `release_size` (`patch`, `minor`, `major` or `none`). An explicit major applies under any `major_trigger`. |
| Milestone | The Automaton's Automation (plan) is marked `milestone`, its members are complete, and the project's `major_trigger` is `milestone`: the release steps major. |
| Kind map | The `release_size_map` entry for the Automaton's kind (the daemon labels Automata `feature`, `bug` or another kind of its own). A `major` entry is stored but never used: a major is never inferred from a kind. |
| Default | kind `feature` steps minor, kind `bug` steps patch, any other kind steps no version. |

The resolution never reads the diff and never infers a major: a major step
comes from an explicit `release_size: major`, or from a completed
`milestone` plan while `major_trigger` is `milestone`, or it does not
happen.

Separately from the size, an Automaton marked `breaking_change` is reported
as one whose merge must go through the major approval mode, whatever step it
lands on. That is how a breaking change stays visible to you even when it
ships as a patch.

The size and the flags are set on the records: `release_size` and
`breaking_change` on the Automaton record, `milestone` on the Automation
record; an unset record keeps the old behaviour. The keys the size is
resolved through are the release keys of `autonomous.merge_pipeline`, listed
in the settings table below.

> **Status** — the keys and flags are stored and resolved by the daemon in
> this release. The merge runner's version-bump step consuming the resolved
> size, and the release approval modes the `breaking_change` flag points at,
> are wired in the work that follows this one; until then, nothing you set
> here changes what a ship bumps.

## The merge lock: one merge per repository

Two merge runs must never ship into the same base repository at once. Before a
run starts, it takes a lock on its repository path; the lock is held for the
whole run, including the deploy step, and is released when the run ends,
whatever the result. The glossary entry is [Merge lock](../datawatch-definitions.md#merge-lock).

- **A second run is refused.** Its run record is marked failed, and its reason
  names the run that holds the lock, for example `another merge holds this
  repository: run <id> (Automaton <id>)`. `POST /api/autonomous/merge/run`
  answers HTTP 409 with that reason. Nothing is merged, and the holder is
  not touched. Wait for the holding run to finish, then start again.
- **The held lock is visible.** While a merge runs, the merge status shows the
  lock: `Merge lock held: run <id> for Automaton <id> (branches …) since <time>`.
  The same information is in the `merge_lock` field of `GET /api/autonomous/merge`
  (absent when nothing is held).
- **The lock survives a restart.** It is kept in `merge-locks.json` in the daemon
  store directory. After a daemon restart the lock still shows as held, with
  the same run, Automaton and branches it had before.
- **After a restart the same Automaton takes its lock back.** When the Automaton
  that held the lock starts its merge again for the same branches (the case
  after a daemon restart), the lock is handed back to it and the run is not
  refused by its own earlier lock. A different Automaton, or the same one with
  different branches, is refused like any other second run, unless the holder
  is provably gone.
- **A killed run does not keep the lock.** Another run takes it over only when
  the run that held it is provably gone: its process no longer exists, the
  daemon has replaced its own program since (a restart), or the machine has
  restarted; and nothing that run started is still working in its scratch
  folder. While something of it still runs, the refusal says so and names the
  process ids. A lock that records no owning process (written by an earlier
  version), or any case that cannot be proven, stays held: that includes a
  system with no `/proc`, where the run's leftover processes cannot be listed.
- **A broken lock file refuses merges; it never lets them run unlocked.** If
  `merge-locks.json` is unreadable or corrupt, every merge run is refused with a
  message that the lock store is unavailable. Repair the file or restore it from
  a backup in the daemon store directory, then start the run again. Deleting the
  file clears all locks, so only do that when you are sure no merge is running.

### Reading the lock

The lock is one of three things, and the surfaces show which:

| State | What it means | Where you see it |
|---|---|---|
| Held | A run is merging into the repository now. | `Merge lock held: run <id> for Automaton <id> (branches …) since <time>` on the merge status; `merge_lock` on `GET /api/autonomous/merge`. |
| Refused run | A run was started while the lock was held. Its record is `failed` and its reason names the holder. | The run's entry in `pipeline_runs` on the merge status. |
| Not held | No run holds the repository; the `merge_lock` field is absent. | Absence of the field and of the held line. |

The surfaces that show the lock and the last validator result are listed in
[Where to read the lock and the last result](#where-to-read-the-lock-and-the-last-result).

## Projects land independently, and a deploy waits

The merge lock is per project folder, so runs for different projects land at
the same time; only two runs for the same project exclude each other.

A deploy that restarts the daemon waits until no project is landing:

- `POST /api/autonomous/deploy/run` waits for every landing in progress to end,
  then runs. A second deploy while one runs or waits answers HTTP 409.
- While a deploy waits or runs, a new merge run waits for it to finish, and the
  supervisor loop skips its merge pass with the note `a deploy is running, so
  no merge was started`.
- The deploy step at the end of datawatch's own pipeline does the same: once
  the landing is recorded, the run waits for every other landing to end, and
  then deploys.
- A deploy step written as a command, and `deploy_after_ship`, wait the same
  way: each takes the gate alone before it runs.
- `GET /api/autonomous/deploy` reads `running: true` while any project is
  landing and while a deploy waits or runs.

## A run works in a scratch tree

Every merge run the daemon makes is isolated, whatever its pipeline says:

- The run adds a temporary worktree on a temporary branch
  (`datawatch-merge/<run>`) under the daemon data directory, and every step
  works there. Your checkout of main must be clean, as before.
- It starts from the remote's main. **A local main that holds a commit the
  remote does not is refused**, naming the commits: a push would send them with
  the run's own work.
- A rebase works on a copy. Your branch does not move while the run checks it.
- The push sends the exact commit the run checked. Just before it, the run
  checks again that the selected branch has not moved, that the Automaton is
  still eligible (a hold put on during the checks stops the push), that the
  [merge run switch](#starting-a-merge-run) is still on and that no operator
  pause covers the repository. A failed step stops the push even when its
  `on_failure` is `continue`.
- **Only after the remote is confirmed to contain that commit** do your local
  main (by fast-forward) and a rebased branch move. The run records this as the
  `update-local-main` step. The later steps, the deploy and the post-ship hooks
  among them, then work in your checkout.
- **Nothing is released before that confirmation.** The deploy step, the
  pipeline's own `tag`, `deploy` and post-ship-hook commands (wherever they are
  listed), the post-ship hooks and `mark_completed` all wait for it, whatever
  `on_failure` says. If the push reports success but the remote does not show
  the commit, or cannot be asked, the run fails and none of them runs. The
  built-in `tag_release` step makes a local tag that leaves together with main.
  (A run with nothing new still deploys, when the remote's main is the commit
  it stands on.)
- A run that fails before its push, is held or is refused leaves your main,
  your branches and your tags as they were. A tag it made is removed, but never
  one the remote has, and not while the remote cannot be asked. What a killed
  run left behind (worktree, temporary branches, an unpushed tag) is cleared by
  the next run.

If the push succeeded but local main cannot be moved (you edited the checkout
meanwhile), the step says so; your main is then only behind the remote.

### When the outcome of a push is lost

Before anything leaves, the run writes what the push will send (the commit, the
tag, the Automaton and where each merged branch goes) to
`datawatch-merge-pushes/` in the repository's git directory. When the push
reports an error, when the remote cannot be asked, or when the run or the
daemon dies, that entry is compared with the remote: right after a push error,
before the next merge run, before the supervisor loop lists what is waiting,
and when the daemon starts.

- **The remote has the commit:** the rebased branch and local main are moved to
  what was pushed, the local tag is made to match the remote's, and the landing
  is recorded. The deploy and post-ship hooks are **not** run afterwards; run
  them yourself if you need them. The same work is never released again: a run
  for it is refused, saying it was already pushed.
- **The branch changed after the push** (for example it has new commits): the
  repair still finishes. The branch is left as it is, and the landing is
  recorded for the tip that was pushed, which the pushed commit holds. Newer
  work on that branch was not part of the release; the run note and the
  Automaton's decision log say so, and the shipped Automaton is not selected
  again.
- **It does not, and the remote's main has not moved:** the push may still
  arrive, so the entry is kept (for up to a day). An unpushed tag is removed.
- **It does not, and main has moved:** it can no longer arrive; the entry goes.
- **The remote cannot be asked:** nothing is changed, and the tag is kept.

If a repair cannot be finished (for example your checkout blocks the
fast-forward, or the landing record cannot be written), the entry stays, the run record
shows the `reconcile-push` step with the reason, and it is tried again. Until
then a run for that work is refused. Reconciling records only what the remote
already holds, so it runs even while merge runs are switched off.

### What a check step can see and do

A command step (a check) runs in the scratch tree with an empty `HOME`, a
private tmux socket folder and no credential, daemon, git host or model account
variables. The build tools' caches stay shared. It is an environment, not a
sandbox: a command can still open any file the daemon's user can. These
variables tell it about the merge:

| Variable | Meaning |
|---|---|
| `MERGE_PROJECT_DIR` | Your own checkout, for files that are never committed (a private pattern list). |
| `MERGE_BASE_COMMIT` | The commit the merge is built on. |
| `MERGE_MAIN_BRANCH` | The main branch's name. |
| `MERGE_RELEASE_SIZE` | `patch`, `minor`, `major` or `none`. |
| `MERGE_RELEASE_VERSION` | The version the merge carries. |
| `MERGE_SHADOW` | `1` in a shadow run. |
| `MERGE_PROPOSAL` | `1` while the command judges a model's conflict proposal, before any release bump. |

A model's conflict proposal must pass every `lint` and `test` step of the
pipeline, and they run inside the merge step: give that step a `timeout` long
enough for all of them.

A command step must not change what is pushed. It fails if it commits, leaves
the scratch branch, or leaves the scratch tree other than it found it: a
changed, staged or untracked file counts, files your `.gitignore` ignores do
not. This holds for the checks of a model's conflict proposal too. Steps of
kind `version_bump` and `changelog` may write and commit; **the push still
needs a clean tree.** Processes a command leaves running are stopped when it
ends or times out. A command step that needs your credentials must be a `tag`,
`deploy` or post-ship hook step; the release gate decides about those, and they
run only after the push is confirmed.

Put checks of the finished candidate after `commit-release-bump` and before
`push-release`, so they test exactly what is pushed. Each step has its own
`timeout`; a whole run may take at most three hours.

### Shadow runs

The pipeline engine can also make a **shadow** run: a full run in a scratch tree
that changes and sends nothing. It moves no branch, tag or remote-tracking ref,
pushes nothing, raises no question, runs no hook or deploy, runs only command
steps of kind `test`, `lint`, `version_bump` and `changelog`, and calls no
model. Its push step runs the outgoing checks and records the refs and commits
it would send (`push_plan` on the run record). Recording the shipped state of a hand merge starts one: see
[Shadowing a hand merge](merge-shadow.md#shadowing-a-hand-merge). A pipeline's
`shadow` block tells it which uncommitted files its checks read:

```yaml
shadow:
  private_files: [.leak-patterns.local]   # copied into the shadow's copy
  check_files: [scripts, Makefile]        # a change restarts the matched count
  release_text: strict                    # or ignore
```

## The order inside the lock

Once a run holds the lock, it works through these steps in order. The
step names are the built-in ones listed in [The built-in pipeline](#the-built-in-pipeline) below.

1. **Rebase onto the latest main.** Main is fetched first when the project has
   a remote, and a copy of each branch is rebased onto it. A branch whose
   rebase conflicts is merged as it is, so the conflict policy and the
   [file rules](#per-file-conflict-rules) settle it or ask. (With no merge step
   in the pipeline, the conflicting rebase stops the run.)
2. **Check and merge the branches.** `check-branch-versions` must pass for every
   branch before anything merges; then `merge-branches` merges them in order.
3. **Compute the release version after the merge.** The version is main's
   version as it stands after the merge, plus the Automaton's
   [release size](#choose-the-release-size). The version is then fixed for the
   run.
4. **Make the release bump.** The version files, the changelog heading, the
   README line and one bump commit, then the release tag on that commit.
5. **Validate the bump.** The [release validator](#the-release-bump-validator)
   runs read-only before anything leaves the machine. A failing check stops the
   run here, so nothing is pushed.
6. **Push, fast-forward only.** The push refuses unless the remote's main is an
   ancestor of the local head. It never forces.
7. **Deploy.** A failure here does not fail the run.

The lock is released after the last step, whatever the result.

### Redo when main moved

If the push is refused because the remote's main moved while the run worked,
the run redoes itself rather than failing:

- the candidate in the scratch tree is moved to the remote's new main, and the
  run's tag is deleted;
- a local main holding a commit the remote does not stops the redo and fails
  the run;
- the steps run again from the rebase step, so every check runs again and the
  release version is computed from the moved main.

A run redoes at most **three times**. A fourth refusal fails the run with the
reason `main kept moving`. Each redo appears in the run record as a step named
`main-moved-redo-<n>`.

## Where to read the lock and the last result

Both the lock and the last release-validator result are on the merge status.
Read it on whichever surface you have:

| Surface | How to read it | Lock | Last validator result |
|---|---|---|---|
| PWA | The Merge pipeline card | The `Merge lock held: …` line | The validator line: pass or fail, the version, when it ran, and each failing check under it |
| REST | `GET /api/autonomous/merge` | `merge_lock` (absent when nothing is held) | `last_validator` (absent when no run has one) |
| MCP | `autonomous_merge` tool (read-only) | `merge_lock` | `last_validator` |
| Comm channel | `autonomous merge` | The `Merge lock held` line | The validator line |
| CLI | `datawatch autonomous merge` | The `Merge lock held` line | The validator line |

`last_validator` is the result of the newest run that reached the validate step,
with `pass`, `version`, `checked_at` and one entry per check (`name`, `pass`,
`detail`). A run that stopped before that step, or whose release steps were all
skipped, has none and is passed over, so the field shows the newest run that
has one, or is absent when no run has one.

Reading the status never changes anything: it merges nothing, deletes nothing
and pushes nothing.

## The built-in pipeline

When the file and the record are both empty for a project (or
`fallback_on_bad_file` is `default`), the built-in pipeline is in effect.
In order:

1. `rebase-onto-main` (`rebase_onto_main`) — bring each branch onto main, fetching main from the remote (if any) first. A branch already on main is left alone; the rebase of a conflicting branch stops the run with that branch untouched.
2. `check-branch-versions` (`check_branch_versions`) — run the project's merge-version check on every branch, nothing merged until each one passes.
3. `check-internal-refs` (`check_internal_refs`) — present only if the project's Makefile defines that target.
4. `merge-branches` (`merge_branches`) — merge each branch in order. A branch already contained in main is left in place and named as such in the step note. When every branch is already in main, the run has nothing new to release: the release steps 5 through 11 are each recorded as `skipped` (note `nothing new was released: every branch was already merged into main`), nothing is pushed, and the deploy step still runs.
5. `set-release-version` (`set_release_version`) — set the release version in every version file, after the merge. A file that already carries the run's version is left alone.
6. `add-changelog-heading` (`insert_changelog_heading`) — add the changelog heading for that version, and under it the Automaton's drafted entry, without its own heading. The entry is the file `docs/plans/drafts/<id>-changelog.md` when the merged work holds it; when there is no such file, it is rendered from the Automaton's stored change record (see [Generated artefacts](generated-artefacts.md)). The heading gets no text when there is neither, when `changelog_draft` is switched off and there is no file, or when the entry is over 64 KiB or holds a `## ` heading of its own after the first line. A file that is there is never replaced by the record. A changelog that already has a heading for that version is left alone.
7. `set-readme-release-line` (`set_readme_release_line`) — rewrite the version and date on the README's `Current release:` line to this release and today's date (UTC). The line must carry the shape `vX.Y.Z (YYYY-MM-DD)` — a line like `**Current release: v1.2.3 (2026-11-08).**` — or the step has nothing to rewrite and the run stops, naming the file and the missing shape. The rest of the line and file is left alone. A line that already names the version is left alone too. A README with the `Current release:` text but no such line stops the run and names the file; a project with no README, or none with that text, has the step [not run](#files-a-project-does-not-keep).
8. `commit-release-bump` (`commit_release_bump`) — one commit of the version files and, where the project keeps them, the changelog and the README; with nothing staged no commit is made.
9. `tag-release` (`tag_release`) — tag that commit with the new version. A tag already on that commit is left alone. A tag of that name pointing at another commit fails the step, naming the tag and both commits — the daemon never moves a release tag, so resolving it is an operator call.
10. `validate-release-bump` (`validate_release_bump`) — before anything leaves the machine, run the release-bump validator over the bump the earlier steps made (see [The release-bump validator](#the-release-bump-validator) below). A failing check fails this step and names each check that failed, so the push never runs. The result is kept on the run record as `validator`.
11. `push-release` (`push_release`) — push main, and the tag when the run made one; fast-forward only.
12. `deploy-latest` (`deploy_latest`) — run the deploy command; a failure does not fail the run (`on_failure: continue`).

### Files a project does not keep

The built-in pipeline does not stop a project that lacks a file one of its steps
works on. It records the step `skipped`, with a detail that begins `not run: `
and names what is missing, and goes on:

| Step | Not run when the project has |
|---|---|
| `check-branch-versions` | no `scripts/check-merge-version.sh` |
| `add-changelog-heading` (`insert_changelog_heading`) | no `CHANGELOG.md`, or none with a `## [Unreleased]` line |
| `set-readme-release-line` | no `README.md`, or none with the text `Current release:` |

For a missing changelog or README line, the matching validator check is recorded
as passed with the same `not run: ...` detail, and the release commit leaves that
file out. The other checks are unchanged.

- **It is judged on the commit the run builds on**, not on the folder you have
  open. A branch that deletes a file or line that commit has still fails, and an
  ignored local file does not count. A symbolic link counts as there.
- **Only the built-in pipeline skips**, including when it stands in for an
  unusable project file (`fallback_on_bad_file: default`). A step you name in
  your project's file or the daemon record fails as before.
- `set-release-version` still fails when no version files are named.

### Why every merge step is safe to run twice

**A step run twice changes nothing.** Each merge step checks what is already
done before it writes, so a second run never adds a second version bump, a
second changelog heading or a second commit. The release steps are safe to run twice: a step that finds its work already done — the version files already carry the version, the changelog already has the heading, the README line already names it, nothing is staged, the tag is already on that commit — succeeds as a no-op and leaves the files, the commit history and the tag list exactly as the earlier run left them. The one exception is a release tag someone moved to another commit: the tag step then fails and names both commits, and it is the operator who resolves the tag and re-runs.

### The release-bump validator

The `validate-release-bump` step runs after the bump commit and the release
tag exist, and before the push. The step calls `ValidateReleaseBump` in
[internal/mergepipeline/release_validator.go](../../internal/mergepipeline/release_validator.go),
which runs the five checks below and returns the result the run record keeps.
It only reads: it never writes a file, a tag or a remote. The glossary entry is
[Release validator](../datawatch-definitions.md#release-validator). Every check runs, even after one fails, so the result names each
check that failed. The five checks, in the order they run (the by-hand script
below names the third `one_step_above_last_tag` and compares with the newest
local `vX.Y.Z` tag instead):

| Check name | What it requires |
|---|---|
| `version_variables_equal` | Every file in `version_files` carries the same `X.Y.Z` in its `var Version = "..."` line. A file with no such line fails the check. `version_files` has no default: with an empty list this check fails rather than guessing (see [Settings](#settings)). |
| `changelog_heading_matches` | The first `## vX.Y.Z` heading in `CHANGELOG.md` is that version. Recorded as passed, not run, where the built-in pipeline [does not run the step](#files-a-project-does-not-keep). |
| `one_step_above_base` | In a daemon run: the version is exactly one patch, minor or major step above the version of the commit the merge is built on. Tags play no part, since most releases may have none. |
| `tag_not_taken` | The tag `vX.Y.Z` is not on `origin`, and any local tag of that name points at HEAD. If `origin` cannot be queried, the check fails. |
| `readme_line_matches` | The first `Current release:` line in `README.md` names that version. The check looks at the version only, not the date: a line that names the right version without the `(YYYY-MM-DD)` date still passes here — it is the `set-readme-release-line` step, not this validator, that requires the shape. Recorded as passed, not run, where the built-in pipeline [does not run the step](#files-a-project-does-not-keep). |

The run record keeps the whole result under `validator`: `pass`, `version`,
`checked_at`, and one entry per check with its `name`, `pass` and `detail`.
A run that stopped before this step has no `validator` field; a run whose release steps are all `skipped` (nothing new to release) has none either.

The same checks can be run by hand, read-only, from a repository checkout with
`bash scripts/verify-release-bump.sh`. It prints one `PASS` or `FAIL` line per
check, in the order above, and exits 0 only when all five pass. Set
`VERIFY_RELEASE_REMOTE` to query a remote other than `origin`; if that remote is
not configured, only local tags are checked and the tag line says so.

Reading the script's output:

- Each line starts with `PASS` or `FAIL`, then the check name, a colon and a
  detail, for example `PASS one_step_above_last_tag: v… is one step above the
  newest tag v…`. A `FAIL` line's detail says what to change.
- The five lines come in the table's order, and every check runs even after one
  fails, so a single run shows all the problems.
- The exit status is `0` only when all five lines are `PASS`; `1` means at least
  one check failed. Use the status in a script; read the lines for the reason.
- The check names are the same as the run record's `validator` checks, so a
  `FAIL` line here matches a failed entry in the run record.

The script does not read `version_files`. It always checks `cmd/datawatch/main.go`
and `internal/server/api.go`, so on a project whose version lives elsewhere it
can disagree with the validator step. Use it as a check on this repository, not
as a substitute for the pipeline step.

**For operator review:** the built-in pipeline's `version_files` default is
empty, so a fresh project that runs the built-in pipeline fails at
`set-release-version` until its version files are named. Whether the built-in
default should name files, and whether the script should read the setting, are
open decisions.

**For operator review too:** the `set-readme-release-line` step needs the
`Current release:` line to already carry the `vX.Y.Z (YYYY-MM-DD)` shape —
for example `**Current release: v1.2.3 (2026-11-08).**`. If the project's
README line has no date, the step stops the run until the line is fixed; a
line that only names a version still passes the `readme_line_matches`
validator, so the two surfaces do not agree. Review the README line before the
first run of the built-in pipeline.

A run whose release tag has been moved to another commit fails the `tag-release` step (the daemon never moves a release tag); resolving the tag — or re-running after it is dealt with — is an operator call.

## How the release version is chosen

A branch ships into main: the release version is not a number the branch
carries, it is resolved at merge time.

- **Before anything merges**, the `check-branch-versions` step runs the
  project's merge-version check (`scripts/check-merge-version.sh`, where the
  project has one) for each
  branch, against the version on main (M). A branch passes if it left the
  version as it was at the merge base, or if it already carries M with one
  more patch. One that sets some other version of its own is refused and
  nothing merges, and the two version files must agree on main and on the
  branch wherever they are read.
- **After the branches have merged**, the `set-release-version` step computes
  the release version from main as it stands at that point (the next release of
  the Automaton's size above M) and writes it into every `version_files` entry.
  It runs
  exactly once per run, so a run that redoes from the rebase step sets the
  version from the moved main.
- The version is then fixed for the run: the `add-changelog-heading` step
  adds a changelog heading for it, the `tag-release` step names it in the tag,
  and the run record keeps it as `release_version`.

**The size comes from the run's Automaton:** its own release size when set,
else its kind through the [release size map](#choose-the-release-size), else
the built-in sizes (feature is minor, bug is patch, other is none). The
[approval mode](#release-approval-modes) is the one for that size; a breaking
change takes the major mode. A size of `none` merges and pushes the work with
no version, changelog or tag (its approval mode is `ask`). A milestone
Automation does not yet raise a merge to major.

## Which releases are tagged

A pipeline with no `tag_release` step pushes main only; no tag leaves, even one
already in your repository. To tag only some releases, limit the step:

```yaml
- {name: tag-release, kind: tag, action: tag_release, tag_sizes: [minor, major]}
```

A release of another size is not tagged, and its push carries main only. A
patch that fixes a real bug cannot yet be told apart from any other patch.

## When main moves before the push

Another machine can land commits on the remote's main while a run is working.
The push step is fast-forward-only: it lists and fetches the remote's branch
first, and refuses to push unless that head is an ancestor of the commit it
sends,
so a push can only move the remote forward. The refusal says why — it names
the head of the branch on the remote and the local head, and says that
nothing was pushed. The run does not fail for that alone. It undoes its own
work and starts again:

- The scratch tree is moved to the remote's new main and the run's tag is
  deleted. Your local main does not move.
- The steps run again from the rebase step, so the release version is computed
  from the moved main, and the changelog heading and bump commit are made once.
- Each redo is a run step named `main-moved-redo-<n>`, with what it did. A run
  allows three redos. A fourth refusal fails the run with the reason
  `main kept moving`.

A local main that holds a commit the remote does not stops the redo, and the
run fails.

A redo can also end with nothing new to release: if main moved so that the
run's branches are already contained in it, the release steps are recorded as
`skipped` as above and the run finishes without a push.

## Move from shadow to on

A release size's merges are compared with the merges a person makes by hand
before the daemon ships that size on its own. The comparison records are the
evidence for the switch. This section says what that evidence must show, how
to read it on each surface, how a switch is recorded, what falls back after a
switch, and which parts are built now and which are still to come.

### The bar

Every release size (`patch`, `minor` and `major`) uses the same bar:

- at least 10 comparison records where the daemon's plan is equal to or better
  than the manual merge,
- at least 2 of those comparisons with conflicts,
- at least 2 of those comparisons with PWA changes,
- no comparison with a blocking defect.

The bar is fixed in this build. It cannot be changed in configuration yet.

### Read it on each surface

Each read gives one size's counts against the bar, the items still missing and
a Ready or Not ready flag. Ready means the bar is met. It does not change the
size's mode. Add a project to keep one project's comparisons only.

| Surface | How to read it |
|---|---|
| CLI | `datawatch merge-pipeline readiness --size patch\|minor\|major [--project P]` |
| REST | `GET /api/autonomous/release-readiness?size=patch\|minor\|major` with an optional `project` parameter |
| MCP | the `autonomous_release_readiness` tool, with `size` (required) and an optional `project` |
| Comm verb | `autonomous merge-pipeline release-readiness <patch\|minor\|major> [project]` |
| PWA | the Release readiness card on the Events tab (the Setup sub-tab was removed). It draws a size only once that size has at least one comparison record |

### Mode changes are recorded

Each release size has a release approval mode, set globally or for one project.
The modes are `auto`, `ask` and `manual`. Moving a size to on means setting its
mode to `auto`.

Every change to a size's mode is recorded as a decision that holds:

- who changed it: the requester and the surface the change came from (REST,
  MCP, CLI or comm),
- the old mode and the new mode,
- the evidence: that size's readiness counts at the time of the change.

Each change also emits a `release_mode_changed` audit event, which shows in
Events. Setting a size to the mode it already has is a no-op. Nothing is
recorded and no event is emitted.

### After a switch to on: falling back to ask (not built yet)

The intended design is that, after a size is set to `auto`, the daemon falls
back to `ask` for that size and raises an alert when:

- a validator fails,
- a release CI run goes red within the window, or
- a merge needed a manual fix.

None of this is in the build yet. The release gate does hold a run when one of
its release checks fails, in any mode. It does not change the size's mode and
it does not raise an alert. Nothing detects a red release CI within the window
or a manual fix. Until that work lands, a size set to `auto` stays `auto` after
a failure. Watch the card and Events after each switch.

### What is built and what is still to come

Built now:

- the bar and the readiness read on the CLI, REST, MCP, comm verb and PWA card,
- the decision record and the `release_mode_changed` audit event for each mode
  change made through the REST, MCP and comm surfaces,
- the release gate: a failed release check holds the run in any mode, `manual`
  holds for a person, and `ask` raises one decision question and ships only
  after a yes.

Still to come:

- the writer of the comparison records. No code in this build writes them yet,
  so the readiness read counts zero until that writer is wired,
- a configurable bar,
- the fall-back to `ask` and its alert.

The mode setting has no shadow value. A size's mode is `auto`, `ask` or
`manual`, so the switch is the change from one of the other two to `auto`.

### To move a size

1. Check the card, or `datawatch merge-pipeline readiness --size S`, until the
   size shows Ready. Read any blocking defect it reports first.
2. Set that size's mode to `auto` in the merge pipeline card or the Autonomous
   settings. Do this one size at a time. The change records its own evidence.
3. Watch Events and the release gate for the next releases of that size.

To move a size back, set its mode to `ask` or `manual`. That change is recorded
the same way. Keep the major size on `ask` unless a person decides otherwise.

## After the ship: post-ship hooks

Once the pipeline's push step succeeds, the daemon can run the post-ship
hooks a project has configured: mark its registry row shipped, file a parity
issue, tag the release or send a notification. The hooks are off by default
and a failed hook never blocks or fails the ship — the ship is already done.
The operator guide is [How-to: Post-ship hooks](post-ship-hooks.md).

## The shadow merge plan

Phase 4 of the autonomy handover (review and merge by the daemon) moves the merge from "the supervisor works it out by hand" to "the daemon works it out and only then acts", using the same shadow-first rule as every other handover: the daemon plans the merge, the supervisor does the real one, and the two are compared — every difference is a defect. The plan and the shadow comparison that grades it against the merge that actually landed both exist as of this step; the rest of the phase lands separately. Three settings govern it — `autonomous.merge_shadow.enabled` (on by default), `autonomous.merge_shadow.gate_timeout` (the Go-duration budget each trial-merge gate waits, default `20m`) and `autonomous.merge_shadow.plan_keep` (how many plans are kept per project, default `200`) — documented with their validation and every way of setting them in [howto/merge-shadow.md](merge-shadow.md).

### What a plan says

One shadow merge plan per Automaton, describing what its merge would do:

| Field | Meaning |
|---|---|
| Release size | `patch`, `minor`, `major` or `none`. |
| Planned version | The version the bump step would set. Empty when there is none. |
| Changelog heading and body | The entry drawn from the Automaton's own changelog entry task, or empty when it has none — nothing is invented. |
| Changelog source | The task the entry came from, or `missing` when no task carries a well-formed one. |
| README line, registry row, parity issue | The mechanical release edits the merge would make. Empty when there are none. |
| Conflicts | Each conflicting path with its file class, the resolution and who made it. |
| Gates | Each gate (build, lint, test) with its status — `pass`, `fail`, `timeout`, `skipped`, or `intermittent` (a test gate that failed first and passed when rerun: a real intermittent failure, never "load"; it does not block the plan, and the daemon files one defect record per test and commit and raises one alert named for the test — the [intermittent test gate](merge-shadow.md#the-plans-checks-and-gates)) — how long it took and its detail. |
| Findings | Each problem with a code — `trial_merge_failed`, `conflict_unresolved`, `gate_fail` or `gate_timeout`, `changelog_missing`, `unmerged_task_branch`, `stray_root_file`, `lint_version_mismatch`, `lint_tool_unavailable`, `review_stale` — a message and whether it blocks. |

Before the trial merge, the plan step also checks the Automaton's own task branches and, when one is recorded, its review verdict: a task branch named after the work branch (`<branch>--tasks-…`) holding commits the work branch does not blocks the plan with `unmerged_task_branch`, and a recorded review verdict that names a commit other than the branch head (or none at all) blocks it with `review_stale` — the verdict says nothing about the work the merge would land — and when any blocks the trial merge and every gate are recorded as skipped. The gates carry their own checks: the `test` gate that fails first is rerun once and, when it then passes, is recorded `intermittent` with the failing lines kept as the finding and not blocking, and a failed `test` gate names the failing tests (from the run's `go test -json`) and the first assertion line in its detail; the `lint` gate compares the local golangci-lint with the version the trial merge's CI workflow pins and fails with `lint_version_mismatch` on a difference; each gate's process starts in its own process group (unix) and the gate's timeout kills the whole group, so a hung PWA test suite — and everything it spawned — ends with the gate and nothing survives it; the planned version is derived from the default branch's version and the release size alone, and a trial tree that already carries the bump is reported as already at planned rather than bumped again; and the gate runner can run any other make target of the project as a gate — the plans-link checker (`check-plans-links`) runs that way, and a broken plan link fails it, with the output reporting only the count of broken targets. What each check does is in [howto/merge-shadow.md](merge-shadow.md#the-plans-checks-and-gates).

### What a plan never does

- It is never applied. Every stored plan has `applied` set to `false`, and the store refuses a plan marked applied — a shadow plan is a record, not a queue.
- It touches nothing in your project. The trial merge that finds the conflicts runs in a throwaway worktree outside the project's tree, does the merge without committing it, and the scratch tree is removed on every exit path. No branch, tag or ref is created or moved, and nothing is pushed.
- It invents nothing. The changelog text comes only from the Automaton's own changelog entry task when its output has the exact shape `## [version] - YYYY-MM-DD` with a non-empty body. Without one, the plan carries empty heading and body and the source `missing`.

### Where plans live

One plan per Automaton, as `merge-plans/<id>.json` under the daemon's data directory, written atomically (a temporary file renamed into place, so a crash never leaves a torn plan). Reads list the newest first, and a project's retention prunes the oldest plans beyond the most recent N (N is at least 1).

### How the shadow comparison runs

When the merge has landed and the shipped record has been written for the Automaton, the daemon starts the shadow comparison in the background. The ship path never waits on it: the comparison runs under a two-minute budget, and when that budget is spent, or the comparison fails for any other reason (an unresolvable base ref included), whatever it left behind is logged and dropped. The ship already happened and nothing about it changes.

- **Nothing without a plan.** Without a stored plan to compare — an Automaton that finished before reaching the plan step, or whose plan was pruned by retention — the comparison does no work at all: no git reads, no comparison record, no files written.
- **Read from the ref, never the tree.** The landed state is read from the default branch's ref — the plan's base ref, or `main` when the plan has none — with `git show <ref>:<path>`, so the comparison sees what landed, not your working tree, and uncommitted changes cannot skew it. It reads the first `## ` heading of `CHANGELOG.md`, the `var Version` line of every version file the pipeline names (a file that is not on the ref, or lacks the line, reads as *not found* and shows up as `(missing)` in the version side of the difference), the `Current release` line of `README.md` whose version matches the plan, and the registry table row naming the Automaton — from the pipeline's post-ship registry file with its `{project}` placeholder filled in, or `docs/plans/README.md` when the pipeline names none.
- **Not found is a fact, not an error.** A file or line that is absent reads as *not found* and feeds the comparison, not a failure of the read. In a file the project keeps, a planned artefact found nowhere is a difference.
- **What the project does not keep is not compared.** No difference is recorded, and the item counts as *not compared*, for: the changelog heading when there is no `CHANGELOG.md`; the README line when there is no `README.md` or it has no `Current release` text; the registry row when the registry file is absent and the pipeline names none; the version when the pipeline names no version files.
- **Differences are graded.** The plan and the landed state are compared field by field — version (every version file), changelog heading, README line, registry row, the parity-issue flag, and gate results. A difference is **major** when a version is wrong or missing, a planned heading, README line or registry row landed nowhere, a parity issue the plan required landed nowhere, or a planned gate is absent from the supervisor's manual gate record or present with a different result (only checked when that record is supplied — see below); **minor** when the heading, README line or registry row drifted in wording, or a parity issue landed where the plan did not require one.
- **The comparison itself is not stored yet.** The `merge-comparisons/` store (one JSON per Automaton under the daemon's data directory, a temporary file renamed into place) exists in the code, but the shipped post-ship flow does not call it: the only thing the hook persists is the defect candidates. Saving the full comparison record is an open gap an operator should note, not something that happens today.
- **Each difference leaves a defect candidate.** Every difference is recorded as a defect candidate on the Automaton: its severity, field, both values and the release size, with the status `candidate` and a content-derived identity key, stored as `defect-candidates/<id>.json` (one file per Automaton) under the data directory. The store is idempotent by content — re-running the comparison on an unchanged plan and landed state adds nothing — and a candidate is not yet a defect: filing it into the defect queue is a separate job.

**Two lines have no landed side yet, and why.** The parity-issue line compares the plan's flag against the plan's flag today, because the landed-side look-up of a filed parity issue is not wired — the hook passes the plan's own flag through, so that line reports *matched* without anything being checked, and a required parity issue that did not in fact land is not caught today either. The gate line has no landed side at all in the shipped flow: the manual gate record slot exists in the comparison, but the hook never fills it, so the gate field is counted as *not compared* rather than silently dropped — the record shows it as not compared, and a gate with a planned expectation but no recorded result is never treated as a failure. When a manual gate record *is* supplied, each planned gate absent from it, or present with a different result, becomes a **major** difference.

### What is still yours to do

The plan, the comparison and the defect candidates are read from the same daemon endpoint on five read-only operator surfaces: REST `GET /api/autonomous/merge/shadow`, the `autonomous_merge_shadow_status` MCP tool, `datawatch autonomous merge-shadow status` and `compare <automaton-id>`, the comm verb `autonomous merge-shadow`, and the Merge shadow card on the Events tab (walkthrough: [merge-shadow.md](merge-shadow.md#where-the-shadow-state-is-read)). The stored plan is on all of them today; the **comparison** reads stay empty until the store wiring above lands (the card stays hidden, the CLI answers “no merge shadow comparison exists”), and the defect candidates are not yet filed into the defect queue and still have no read surface at all — they are the JSON under the data directory. The rest of the phase — the release approval modes per size of release (each `automatic`, `ask` or `manual`), the daemon's own push and tag under a release path, conflict resolution by file class with the confirmation counter — lands in the same phase and is documented as it does. What you still review: every difference the comparison grades (each one names its field, both values and its severity), the parity-issue and gate lines that have no landed side yet (above), the plan's findings — the `intermittent` gate (a test that failed and passed on rerun is still a test to watch), the failing tests named in a failed `test` gate's detail, and the blocking `unmerged_task_branch`, `stray_root_file`, `lint_version_mismatch` and `review_stale` findings (a `review_stale` verdict is on an older commit — the current head is not reviewed yet) — the fact that the comparison record is not stored beyond the candidates, and whether the evidence bar below has been met before the supervisor steps out of the loop. Until the shadow comparison meets the evidence bar (ten merges where the daemon's plan equals the manual one or is better, including at least two with conflicts and two with PWA changes, no blocking comparison defect), the merge stays with the supervisor. The phase's modes, defaults and exit criteria are in [the autonomy handover plan](../plans/2026-11-03-autonomy-handover-plan.md), Phase 4.

## Settings

All keys are under `autonomous.merge_pipeline` and each can be overridden per
project under `autonomous.merge_pipeline.projects.<project>.<key>`.

| Key | Default | Meaning |
|---|---|---|
| `file_name` | `.datawatch/merge-pipeline.yaml` | the pipeline file looked for in each project |
| `source_order` | `file, record` | the sources tried, first to last |
| `fallback_on_bad_file` | `record` | what is used when the file exists but cannot be used |
| `conflict_policy` | `mechanical_and_model` | what happens when a merge conflicts |
| `conflict_model` | the non-Opus daemon default name (`sonnet`) | the model a policy that needs one asks for the rest of a conflict |
| `conflict_mode` | `shadow` | `shadow` records a model proposal and never applies it; `on` applies a passing proposal, after confirmation for the first N |
| `conflict_confirm_first_n` | `5` | how many of a project's first applied model conflicts wait for your confirmation; `0` turns confirmation off |
| `version_files` | none; a pipeline that bumps the version fails that step until you name the files that carry the version line | the project files the release-version step sets |
| `release_size_map` | `feature: minor`, `bug: patch` (built-in) | the kind-to-size entries of the release size; an entry adds to or overrides the built-in |
| `major_trigger` | `manual` | `manual`: a major is an explicit `release_size: major` only; `milestone`: a completed `milestone` Automation as well; `never`: a milestone never steps a major |
| `release_cadence` | `per_merge` | one release step per merged Automaton; `batch` and `manual` are named values that are refused as not available yet |
| `version_scheme` | `semver` | versions are numbered major.minor.patch; any other name is refused as not available yet |
| `release_approval` | patch `auto`, minor `auto`, major `ask` | one mode per release size, each `auto`, `ask` or `manual`; a project's `release_approval` takes precedence over the global one |

A `release_approval` mode outside `auto`, `ask` and `manual` is refused the same way. A `release_cadence` other than `per_merge`, a `version_scheme` other than
`semver`, a `major_trigger` outside the three, or a `release_size_map` value
outside `patch`, `minor`, `major`, `none` is refused on every write surface
with the key named, and nothing is written.

Set them with `datawatch config set`, the `autonomous_config_set` MCP tool (its
`merge_pipeline_*` arguments, and `merge_pipeline_release_approval_patch|minor|major` for a mode, with `merge_pipeline_project` for one project), the `configure` chat verb (a mode outside the three is refused with the key named before it is stored), or Settings →
General → Automata → Merge pipeline in the PWA — the card's one-select-per-size section writes that project's override, and the settings page's one-per-size fields write the global value. The four release size keys each have a `?`
link there that opens the [Release size](../datawatch-definitions.md#release-size)
entry in the definitions. The other keys open their own entries for the pipeline
in the same file.

These keys are the *pipeline* settings. The shadow merge plan above has its own
block — `autonomous.merge_shadow.enabled`, `autonomous.merge_shadow.gate_timeout`
and `autonomous.merge_shadow.plan_keep` — set the same ways and never overridden
per project; its defaults and rules are in [howto/merge-shadow.md](merge-shadow.md).
