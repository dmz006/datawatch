---
docs:
  index: true
  topics: [git, push, secret scan, pre-push gate, detectors, allow-list, shadow mode, enforce, false positive, fingerprint]
exec_steps:
  - tool: secret_scan_config_get
    description: Read the current pre-push secret scan config: effective mode, detector list, and the allow-list (paths + fingerprints)
    args: {}
    read_only: true
  - tool: get_alerts
    description: Find recorded shadow findings and enforce refusals — warn alerts titled "…pre-push secret finding(s) (shadow mode)" or "…not pushed", body is the redacted findings summary
    args: {}
    read_only: true
  - tool: secret_scan_config_set
    description: Allow-list a false positive by path or fingerprint (clears that finding), and/or set the mode (off/shadow/enforce). Takes effect on the next push attempt, no restart needed
    args: {mode: "{{params.mode}}", allow_list_paths: "{{params.allow_list_paths}}", allow_list_fingerprints: "{{params.allow_list_fingerprints}}"}
    read_only: false
---

# Secret scan push gate

The **secret scan push gate** is the daemon's pre-push check for secret
material. Before datawatch pushes anything — an Automaton's push-on-complete,
the ship step, the pull-request push, a one-shot session's completion push, a
killed session's save push, a container worker's push, the worker pull-request
hook or a merge run's push — it
scans what the push would send and, per the configured **mode**, either records
the findings (shadow) or refuses the push (enforce). It is part of
[the outgoing check](#the-outgoing-check). A merge run's push always scans in
enforce mode, whatever the mode is set to.

It is on by default, in **shadow** mode: a fresh install scans, records and
alerts on findings, and does not refuse a push because of one, except a merge run's push.

## What is scanned

For each push attempt to a remote (default `origin`):

- **The commits the push would deliver**: those reachable from the pushed
  commit and from nothing the remote itself lists. The branch being pushed is
  what is scanned, whatever is checked out. Local `refs/remotes` tracking refs
  are not trusted for this, and replace refs are ignored.
- **The lines those commits *add***, with file path and line number. For a
  merge commit these are the lines that are in none of its parents, which is
  where conflict resolutions are. Git attributes and textconv settings cannot
  hide a file's content.
- **Commit objects** (message, author, committer), **annotated tag objects**
  (message, tagger), **new file names** and **destination ref names**. A
  finding in a name is reported as `(file name)` or `(ref name)`, so the name
  is not printed.
- **The built-in detectors**, unless a shorter list is configured:

| Detector | Matches |
|---|---|
| `private_key` | PEM private key blocks (`-----BEGIN … PRIVATE KEY…-----`) |
| `aws_access_key` | AWS access key IDs (`AKIA`/`ASIA`/`ABIA`/`ACCA`/`A3T…` + 16 chars) |
| `github_token` | GitHub tokens (`ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_` + 20–255 chars) |
| `generic_token` | High-entropy values assigned to key-ish names (`api_key`, `token`, `secret`, `password`, …), also with a prefix joined by `_` (such as `DEPLOY_TOKEN`); an entropy gate keeps short obvious placeholders like `aaaaaaaaaaaaaaaa` from matching. The gate measures name and value together, so a long, varied name can still report a placeholder |
| `slack_token` | Slack tokens (`xoxb-`, `xoxp-`, …) |

An **unknown detector name is a hard error at scan time**, not a silent
no-op: in `shadow` and `enforce` the scan cannot run, so the push is
**refused** (`check_failed`) until the list is fixed.

## The outgoing check

Every push datawatch makes goes through one check, in this order:

1. **The project's own check**, when the project declares one: a
   `check-outgoing` target in its top-level makefile (`GNUmakefile`,
   `makefile` or `Makefile`; a target that exists only in an included file is
   not seen). datawatch reads and runs it **from the base commit** — the head
   of the remote's default branch — in a temporary copy of that commit, so a
   branch that edits or removes the check is still judged by the base copy. It
   runs whatever the secret scan mode is.
2. **The secret scan**, per `git.secret_scan.mode` (a merge run's push: always enforce).
3. **The push**, of the checked object ids only. A branch that moved during the
   check, `push.followTags` and submodule recursion add nothing.

**A check that cannot run refuses the push** (`check_failed`): the remote
cannot be read, the remote has more than one push address, the base commit
cannot be fetched, the diff is too large (more than 5000 commits or 256 MB),
a new file name holds a tab or line break, the scan fails, or the project's
target exits non-zero or runs longer than 10 minutes. When the project
declares `check-outgoing` on the pushed branch or on its local default branch
but the remote's default branch does not have it, there is no trusted copy and
the push is refused: put the target on the remote's default branch first (by
hand, since completion never pushes it).

The target receives these environment variables:

| Variable | Content |
|---|---|
| `OUTGOING_MANIFEST_DIR` | a private temporary directory with `added.txt` (one added line per line) and `added.idx` (commit, path, line, `text` or `binary` for the same line number), `commits/<id>` and `tags/<id>` (raw objects), `files.tsv` (commit, new file name), `refs.tsv` (destination ref, old id, new id) and `identities.tsv` (object id, role, name, email) |
| `OUTGOING_PROJECT_DIR` | the project's main working tree, also for a linked worktree, where files that are never committed live |

Variables naming a token, secret or password, and the terminal-server, make and
shell option variables, are removed. When the target fails, the end of its
output is shown in the push warning and the alert, so **a check must not print
what it matched**: print the place and the kind of finding only.

**Container workers.** A worker runs the check for its one push inside the
container, with the parent's push and secret scan settings. The target gets an
empty `OUTGOING_PROJECT_DIR` there: files that are never committed stay on the
project owner's machine, and a file the task writes into its own clone does not
stand in for one. The worker image needs `git`, and `make` and whatever the
target uses; if the target cannot run, nothing is pushed and the worker's
result says why. Nothing is pushed from a container at teardown.

A refused push has `push_state: not_pushed` and a `push_warning` with the
reason. The failure kinds are `check_failed`, `secret_found` and
`default_branch_refused`.

### This repository's check

datawatch's own repository declares `make check-outgoing`
(`scripts/check-outgoing.sh`). It applies the local-environment leak classes
(private addresses, home paths, email addresses and the private pattern list)
to everything in the manifest, refuses any author, committer or tagger address
that is not in `scripts/leak-check.allowed-emails`, and refuses a placeholder
address before that list is read: an address at `example.com`, `example.org` or
`example.net`, a subdomain of any of the three, or a `.invalid` domain, even
where the list would admit it. The finding names the object and the
role only. It **requires**
`.leak-patterns.local` in the main working tree with at least one pattern
(`make leak-patterns-init` creates it). Its output names places and classes,
never matched text; a file or ref name that matches is shown by number. To run
the same checks by hand before a push of your own (nothing is sent):

```
make outgoing-check REF=HEAD DEST=refs/heads/my-branch
```

## Modes, and the shadow-first rollout

`git.secret_scan.mode` decides what a push does with a finding (a merge run's push always scans in enforce mode):

| Mode | Behaviour |
|---|---|
| `off` | No scan at all; the push proceeds exactly as the gate did not exist. |
| `shadow` **(default; an unset mode reads shadow)** | The scan runs. Findings are logged, recorded on the PRD/session and one warn alert is raised — then the push proceeds. |
| `enforce` | Any finding that is not allow-listed **refuses the push before it runs**. The remote is left untouched and the local commit is kept exactly where it is. |

A value other than `off`, `shadow` or `enforce` is **refused on every write
surface** (REST, MCP, comm/CLI) with an error naming the allowed values —
it can never be stored.

**Shadow-first rollout.** The safe order to bring the gate into a new
repository:

1. **Start in `shadow`** (the default). Nothing is blocked; you only learn
   what the gate would have blocked.
2. **Read the findings** — the alert dock, the PRD's push warning and
   decisions list (see *Where findings are recorded*).
3. **Clear the false positives** into the allow-list (paths or
   fingerprints, see *Clearing a false positive*).
4. **Switch to `enforce`** once every recorded finding is either real (the
   secret is rotated and the line removed) or allow-listed. A config change
   is read live on every push attempt — it applies on the **next push, no
   restart needed**.

## Configuring

In the daemon config (e.g. `~/.datawatch/config.yaml`):

```yaml
git:
  secret_scan:
    mode: shadow                       # off | shadow | enforce (unset = shadow)
    detectors:                         # empty/omitted = all built-ins
      - private_key
      - aws_access_key
      - github_token
      - generic_token
      - slack_token
    allow_list:
      paths:                           # path globs; matches are skipped entirely
        - vendor                       # a bare directory name matches any path inside it
        - testdata
        - "fixtures/*"                 # or a glob matched against the repository-relative path
      fingerprints:                    # 16-hex short or 64-hex full sha256 of the matched material
        - "3f9c2ab041de77a5"
```

Key behaviour:

- `mode` unset or empty reads as `shadow` (the first-release default).
- `detectors` empty or omitted reads as **all built-ins**; an empty value
  written at runtime resets it to all built-ins.
- `allow_list.paths` are matched with `path.Match` against the
  repository-relative path, and a **bare directory name** (e.g. `vendor`)
  also matches any path *inside* that directory — the usual intent.
- `allow_list.fingerprints` are the fingerprints a finding carries: the
  **short 16-hex** form (shown on every finding) or the **full 64-hex**
  sha256 digest of the matched material. Each entry must be 16- or
  64-char hex — the write paths validate and reject anything else.
  Only the hash is stored; the secret itself is never written to the
  allow-list.

Every write surface works and takes effect on the next push attempt:

| Surface | How |
|---|---|
| config file | the `git.secret_scan` block above |
| REST | `PUT /api/config` with key `git.secret_scan.mode`, `git.secret_scan.detectors`, `git.secret_scan.allow_list.paths`, `git.secret_scan.allow_list.fingerprints` |
| MCP | `secret_scan_config_get` (read) and `secret_scan_config_set` (write; requires `mcp.allow_self_config: true`); the generic `config_set` with the same keys too |
| comm / CLI | `datawatch configure git.secret_scan.mode=enforce` |

## What a refusal looks like (enforce)

In `enforce` mode, when a finding is not allow-listed the push is **not
attempted at all**:

- the remote is untouched, and the local commit stays on the branch —
  nothing is rolled back or rewritten;
- the recorded reason has the shape

  ```
  secret scan (enforce mode): 2 secret finding(s): private_key keys/prod.example.pem:1 (fingerprint 3f9c2ab041de77a5); github_token .env.example:12 (fingerprint 9d41be07aa12c8e3) refuses the push to origin/feature/example
  ```

- on **PRD work** the PRD record shows `push_state: not_pushed`, the same
  redacted text in `push_warning`, a `git_not_pushed` decision row with it
  as the note, and one operator alert at **warn** level
  ("Automaton \<id\> not pushed", reason as body);
- on a **one-shot session** the session record shows `push_state:
  not_pushed` plus the `push_warning`, and one warn alert as well.

In `shadow` mode the same finding **does not block**: the push proceeds,
the PRD gains a `git_secret_scan_shadow` decision row with the redacted
summary as its note, the session record's `push_warning` reads "pushed;
pre-push secret scan (shadow mode) reported: …", and one warn alert is
raised ("… N pre-push secret finding(s) (shadow mode)").

## Where recorded findings are

A finding carries exactly five fields — **detector, commit SHA, file path,
line number, and the short 16-hex fingerprint** — and those are the only
fields that appear anywhere:

1. **The alert dock** (and REST `GET /api/alerts`): one warn alert per push
   attempt with findings; the body is the redacted summary (count, then per
   finding detector, `path:line`, fingerprint).
2. **The PRD record**: `git.push_warning` holds the last attempt's summary
   and the decisions list carries the `git_secret_scan_shadow` /
   `git_not_pushed` rows, newest last.
3. **The session record**: the `push_warning` field (one-shot and teardown
   pushes).
4. **The daemon log**: the same redacted summary on the scan, refusal and
   recording lines.

## Clearing a false positive

Two allow-list entries, two different scopes:

- **A path** (`allow_list.paths`) — the whole file or directory is never
  scanned. Right for vendored code and test fixture trees, e.g. `vendor`
  or `testdata`. Anything added under that path later stays exempt.
- **A fingerprint** (`allow_list.fingerprints`) — only *that one match* is
  suppressed. Right for a single known-benign value (a public demo key, a
  committed test token). The fingerprint is the hash of the exact matched
  material: if the material changes, the fingerprint changes and the
  finding comes back.

Steps:

1. Read the finding (alert, PRD, or session record) and copy its
   **16-hex fingerprint** — or note the file path.
2. Add it, e.g. via any write surface:
   `datawatch configure git.secret_scan.allow_list.fingerprints=3f9c2ab041de77a5`
   or `datawatch configure git.secret_scan.allow_list.paths=testdata`
   (comma-separated lists append the standard way the config patch splits
   CSV values; the MCP `secret_scan_config_set` tool takes the same fields).
3. Push again. The commits are still unpushed, so they are scanned again —
   and the allow-listed finding is now dropped, while every other finding
   still surfaces. Note that writing one of these list keys **replaces**
   the current list: when you add an entry, pass the existing ones along
   with it (the MCP `secret_scan_config_set` tool, by contrast, leaves a
   field you don't provide untouched).

Prefer the narrowest entry that works: a fingerprint exempts one line, a
path exempts a tree.

## What the gate never does

- **Never holds or prints the matched secret.** The finding struct has no
  field for it, and the summary rendered into logs, alerts, PRD and
  session records only reuses the redacted fields (detector, commit,
  `path:line`, fingerprint). The allow-list stores hashes only.
- **Never touches the commit.** A refusal is a refusal: no rollback, no
  amend, no force-push; the local branch is exactly where it was.
- **Never lets a push go when the scan could not run.** In `shadow` and
  `enforce` a scan error (for example, an unknown detector name) refuses the
  push as `check_failed`; no finding is invented from an error.
- **Never scans pushed history.** Only what the remote does not have yet;
  once a commit is pushed it is out of scope.
- **Never reads large-file or submodule content.** Only the lines a commit
  adds for them (the pointer) are scanned.

See also: [`secrets-manager.md`](secrets-manager.md) (where secrets should
live) and
[`alerts-and-notifications.md`](alerts-and-notifications.md) (the alert
dock that carries the findings).
