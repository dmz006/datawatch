---
docs:
  index: true
  topics: [merge, pipeline, ship, hooks, parity, registry, automata, autonomous]
exec_params:
  - {name: project, required: false, description: "Project name; leave empty for the daemon-wide values"}
exec_steps:
  - tool: autonomous_merge_pipeline_get
    description: Read the pipeline in effect for the project, where it came from and why; the post_ship block shows whether it is on, how many hooks are defined and the names of the ones that would run
    args: {project: "{{params.project}}"}
    read_only: true
---
# How-to: Post-ship hooks

Post-ship hooks are the small steps a project runs after the ship is done —
after merge, version bump, tag, push and deploy have all succeeded. They finish
what a project does by hand today: filing a
parity issue in its companion repository, tagging the release where the project
wants it tagged, or notifying people.

They attach to the [merge pipeline](merge-pipeline.md): a project that lists no
hooks, or leaves them disabled, ships exactly as it does today. Hooks run only
after the pipeline's push step has succeeded. A hook that fails never blocks or
fails the ship — the ship is done — its failure is recorded on the hook's step
with its detail redacted, the run keeps the result the pipeline's steps set,
and the later hooks still run.

## Enabling

Post-ship hooks are off by default. Two switches gate each hook:

1. The card's own switch, `autonomous.merge_pipeline.post_ship.enabled` — off by
   default, it turns the whole block off.
2. Each hook's own switch in the list — a listed hook does nothing until you
   switch it on; a disabled hook produces no step in the run at all.

Nothing turns on by being mentioned: a built-in whose target setting is empty
fails its step with the missing setting named, and the daemon never guesses a
registry file, a repository or a message body.

## The hook list

The hook list is one array, `autonomous.merge_pipeline.post_ship.hooks`, in run
order. Each entry has:

| Field | Meaning |
|---|---|
| `name` | A label for the hook, shown in the run record. |
| `builtin` | One of the five built-in actions, or empty for a command hook. |
| `command` | Any shell command line, or empty for a built-in hook. Give this or `builtin`, never both. |
| `enabled` | The hook's own switch. Off by default. |

In the PWA — the **Post-ship hooks** card in Settings, the card directly
below the **Merge pipeline** card — you add hooks one at a
time, set each to a built-in or a command, order them with the up and down
buttons and toggle each one, then press **Save hooks** to send the whole list.
The daemon re-checks every rule on the way in — the name, exactly one of
built-in or command, a target for an enabled built-in, and the maximum of 20
hooks — and its error message comes back as a toast if the list is not
acceptable.

The five built-ins (`registry_row` is retired and writes nothing; see its row):

| Built-in | What it does |
|---|---|
| `registry_row` | Retired. It writes no registry row and no plan record: the README table and HISTORY.md are generated exports, and shipped work is recorded by release. A hook list that still names it loads, and the step is recorded as skipped, saying the built-in is retired. |
| `parity_issue` | Opens a parity issue in the companion repository, titled by the title template, with the notify template as its body. Where it is filed: through the ship runner the merge pipeline wired (today `gh issue create`), or — when the daemon resolves the project's remote to a configured [git host](git-hosts.md) and hands that host to the pipeline (the `github` or `gitlab` kinds) — through the host's own issue creation (`gh` / `glab`). A host-filed issue is one of the operations the daemon audit-logs as `host_git_operation`. |
| `tag` | Tags the release `vVERSION`; skips rather than fails when the tag already exists. |
| `notify` | Sends the rendered message through the daemon's notifier (its alert channel); the step fails rather than drops the message when no notifier is wired. |
| `mark_completed` | Marks the Automaton whose branch just shipped **Completed**, with the release, the merge commit and the merge time, and records its branch's **landing** as `landed` with the merge commit. Needs no target setting. Safe to repeat: an Automaton that is already Completed is left alone, and a landing record that already names the commit is left alone. It never cancels anything and never touches a session. |

The editor does not offer `registry_row` for a new hook, or for a hook whose kind is
changed to built-in. A new hook starts as `parity_issue`. A hook switched back to
built-in keeps the one it had, or gets `parity_issue` if it had none or had
`registry_row`. A saved hook that already uses `registry_row` still shows it and
saves unchanged.

`mark_completed` records nothing unless the remote's default branch contains the
merge commit, so a held or failed push leaves the landing pending. A merge run
records this itself after its push, with or without the hook (see
[The landing record](landing-record.md#what-gets-recorded-after-a-push)).

`mark_completed` is the daemon's own way to finish an Automaton after a ship,
so nobody cancels a merged Automaton by hand. It is the same outcome the merge
helper script reaches with its `completed_mark` step, and the one-off
[Completed migration](automata-completed-migration.md) reaches for older
records. Recording the landing as `landed` is what lets the Automaton be
archived afterwards: an Automaton whose branch has a **pending** landing
record is refused by Archive until it is `landed`, `kept` or `dropped` — see
[Automaton worktree cleanup](automaton-worktree-cleanup.md#the-landing-record). A run that belongs to no Automaton fails this hook's step with the reason named; the ship itself is already done.

## Note for the operator: where `parity_issue` files today

The host-routing path above becomes live only when the merge pipeline is run with the project's remote and your `git.hosts` list (which is how the facade finds the host that owns the companion repository). As of this change, the daemon's supervisor merge path still runs with a plain runner, so **`parity_issue` is filed with `gh issue create`** — a companion on a different git host than the project is not reached through that host yet. The capability (provider-neutral issue filing under the host's credential source, audit-logged as `host_git_operation`) is in, the wiring into the supervisor's runner is the follow-up alongside the [Phase 4 push-and-tag](git-hosts.md#what-is-not-here-yet-flagged-for-the-operator). A plain-git kind (`gitea`, `bitbucket`, `git`) has no issue filing: the daemon says so, and the hook step fails with that named.

## The built-in targets

Every target a built-in touches is a setting. The `post_ship` block is **global**:
one list and one set of targets for all projects, so unlike the other merge
pipeline keys it has no per-project (`projects.<project>.`) form. The
`{project}` and `{version}` placeholders in a template are substituted at run
time with the project name and the shipped version; any other `{placeholder}`
is left as written.

| Key | Used by | Meaning |
|---|---|---|
| `registry_file` | `registry_row` | Retired with the built-in; kept readable and no longer used by a ship. |
| `registry_row_pattern` | `registry_row` | Retired with the built-in; kept readable and no longer used by a ship. |
| `companion_repository` | `parity_issue` | The owner/name the issue is filed in — the companion, never the project that was merged. |
| `issue_title_template` | `parity_issue` | The issue's title. May contain `{project}` and `{version}`. |
| `notify_template` | `notify` | The message body. Also the parity issue's body when set — without it the issue gets a default one. May contain `{project}` and `{version}`. |

All keys live under `autonomous.merge_pipeline.post_ship` and can be set every
way below. The card's help links open the sections of this page.

| Method | How |
|---|---|
| **YAML** | Edit `~/.datawatch/config.yaml` → `autonomous.merge_pipeline.post_ship:` — `enabled`, `hooks` (the list) and the five target keys |
| **CLI** | `datawatch autonomous merge-pipeline post-ship set <key> <value>` (the `hooks` key takes its JSON text); read it back with `datawatch autonomous merge-pipeline post-ship show` |
| **Web UI** | Settings → the **Merge pipeline** card → the **Post-ship hooks** card directly below it |
| **REST API** | `PUT /api/config` with e.g. `{"autonomous.merge_pipeline.post_ship.enabled": true}`; read with `GET /api/config` |
| **Comm channel** | `configure autonomous.merge_pipeline.post_ship.<key>=<value>`; the `hooks` key takes its value as the list's JSON text |

The daemon re-validates every value on each of these surfaces, so a bad list
is refused with the problem named and nothing is written.

## Reading the results

Every enabled hook is one step in the merge run record — kind `post_ship_hook`,
with its name, start and end, result and a short account of what it did. The
run records show in the PWA's merge status view and come back from
`GET /api/autonomous/merge` (the `pipeline_runs` field). A failed hook's step carries its redacted
error, so the missing setting or the reason for the failure is readable in
the record; a hook that skips (an already-existing tag) reads as a success
with the reason.

When a run belongs to an Automaton, every failed hook also lands as one triage
note (source `post_ship`) on that Automaton's triage record, so whoever reads
the Automaton sees which hook failed without opening the merge run record.
A hook that succeeds or skips writes no note; when the run belongs to no
Automaton the hook failures live on the merge run record alone.

## See also

- [How-to: Merge pipeline](merge-pipeline.md) — the pipeline the hooks attach to.
- [Post-ship hooks](../datawatch-definitions.md#post-ship-hooks) — the glossary entry.
- [The post-ship hook flow](../flow/post-ship-hook-flow.md) — the ship, the hooks in order, the record.
- Settings → the **Merge pipeline** card → the **Post-ship hooks** card — where the block is edited in the PWA.
