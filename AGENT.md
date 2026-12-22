# AGENT.md — datawatch Guardrails

This file defines operating rules for Claude when working on the **datawatch codebase itself**.
For session-level guardrails (rules for each claude-code session launched by the daemon), see
`templates/session-CLAUDE.md`.

---

## Pre-Execution Rule

Before executing any user prompt that involves code changes, new features, or bug fixes:

1. **Re-read AGENT.md rules** relevant to the task (planning, documentation, versioning, testing, etc.)
2. **Verify compliance** — ensure the planned approach follows all applicable rules
3. **Flag conflicts** — if the prompt conflicts with a rule, notify the user before proceeding

This ensures rules are not forgotten over long sessions as context compresses.

## Session Safety

- **Never stop, kill, or delete running user sessions** unless explicitly asked.
- When debugging or testing, create new sessions instead of interfering with existing ones.
- When restarting the daemon, preserve all active tmux sessions (they survive daemon restarts).
- **PRD workers, verifiers and guardrails run with `TMUX` and `TMUX_TMPDIR` removed** from their environment, so nothing they run can reach the operator's tmux server.
- **Never run `tmux kill-server` or `tmux kill-session -a`** in a script or test except against an explicit throwaway socket (`tmux -S "$(mktemp -d)/s" ...`) or under `env -u TMUX -u TMUX_TMPDIR`. Setting `TMUX_TMPDIR` alone is not enough.
- **Every verification script must run with `env -u TMUX -u TMUX_TMPDIR`.**
- `scripts/check-no-unscoped-tmux.sh` enforces this. It runs in `make lint`, in CI, and when a PRD is decomposed (a spec that asks for an unscoped kill is rejected).
- **Any job that starts a datawatch test daemon must own its ending.** It ends the daemon — and every session the daemon started — on every exit path (normal exit, failure and interrupt), only by the PID it recorded when it started the daemon and only after that daemon's live `/proc/<pid>/cmdline` still carries the config recorded with it. Never end a daemon by name pattern (`pkill -f`, `killall`, `pgrep -f`), because a name pattern can reach the operator's own daemon, whose config lives in the operator's data directory and is never classified as a test daemon. The `# daemon-cleanup-ok` marker is not a blanket exemption for the line it sits on: it exempts only a banned-pattern definition, a daemon start whose ending is owned elsewhere, and the recorded start/end of the daemon it names — on any other line it never authorizes an end by name (a `pkill`/`killall`, a `pgrep`-found kill, or a `ps`-and-`grep`-fed kill is still reported), and a bare marker on a line that needs no exemption is itself a violation. A test job's daemon start must detect a daemon that dies at startup and fail — the shared helper's start returns the daemon's exit code in that case — so a dead daemon is never read as a started one. Shell jobs source `scripts/test-daemon-lib.sh` for the start/record/stop and trap machinery, the leftover-daemon guard `scripts/check-no-leftover-test-daemons.sh` reports and names (without ever killing) a test daemon left alive, and the static audit `scripts/check-test-daemon-cleanup.sh` — run as `make check-test-daemons` inside `make lint` — enforces all of this on the scripts and tests themselves. The full rules are in [docs/testing.md](docs/testing.md#test-daemon-cleanup-rules).

## Scope Constraints

- Work only within the `datawatch` repository directory.
- Do not read, write, or execute files outside this repository unless explicitly instructed.
- Do not modify system files, install packages, or change system configuration without user confirmation.

## Comment Rule: Minimalist AI Commenting
- Omit comments by default. Code must be self-documenting.
- Never write "WHAT" comments that restate the code intent or logic flow.
- Allow comments ONLY to explain the "WHY" behind non-obvious logic, hidden business constraints, or specific platform workarounds.
- Keep allowed comments to a maximum of two lines.
- Do not leave placeholder "TODO" markers, section headers, or blocks of commented-out code.

Applies to all new and changed code. Existing comments are cleaned up before the 10.0
release; do not mass-edit old comments as part of other work. Lines a tool or the law
requires are not covered: compiler and lint directives (`//go:`, `//nolint`, `// #nosec`),
generated files and licence headers.

## Test Rule: Tests Prove Designed Use

- A test checks behavior that a how-to, `docs/datawatch-definitions.md`, a design document or a recorded decision says datawatch has. The test name or a one-line comment names that source and the step or sentence.
- No documented behavior, no test. Write the how-to or definition first (a design question for the operator when the behavior itself is undecided), or park the item.
- Exception: a guard test for a high-consequence area (security, data loss, stuck or lost runs, protocol, migrations, git or worktree safety, a budget) may stay without a document when its name or a one-line comment says what it guards and why that matters.
- A test never waits by sleeping or polling. It waits for an event, a signal or a condition the code reports. A sleep or a poll loop in a test is a defect and the test is sent back, unless the wait is for a real outside service, and then the test names the wait and its limit.
- When a test and its source disagree, that is a finding: fix the code or fix the document. Never change a test to match what the code happens to do.
- A bug-fix test reproduces the real failure shape: the actual input, path and boundary of the report. It fails without the fix and passes with it.
- Set tests up the way the how-tos set datawatch up. A setting is turned off only where a how-to or definition presents off as a supported choice, and the test name says so.
- Constructed cases (damaged files, impossible states, microsecond races) go on a list for the next major release and are not blocking tests, unless they expose a real flaw.
- A stand-in (a scripted model, a fake service) is allowed where the real thing cannot run. The report names the stand-in and the later real run, and lists every setup step the stand-in did that the real target will not do. Those steps stay unverified until a run on the real target covers them.
- A dry run or test mode counts only after you observe what it actually skips (files written, network calls, git refs); its name is not proof.
- Cleanup stops only what the run started and never kills by process name. Proof artifacts (logs, transcripts, outputs) survive the cleanup in a location the report names.
- Job briefs carry a `Design source:` line and review reports a `Design match:` line.

Applies to new and changed tests; do not mass-edit old tests as part of other work.

## Code Quality Rules

- All Go code must be syntactically valid and compile with `go build ./...`.
- A package needs no comment; if it has one, it follows the Comment Rule above.
- The `SignalBackend` and `LLMBackend` interfaces must remain stable — changes are breaking.
- Do not remove existing API endpoints or change their signatures without a major version bump.
- All new config fields must have a corresponding entry in `docs/implementation.md`.
- All code should have as close to 100% code coverage for testing and tests should not be skeletons but functionally, where possible, fully testing the code
- **Name files, functions, and types for what they do, never for the tracker ID that
  created them.** `project_rules.go`, not `bl406_project_rules.go`; `rotateAPIToken`,
  not `fixSEC016`. A tracker ID (BL###/B###/GH###/SEC-###/HLLM-###) is a pointer into
  `docs/plans/README.md`'s history, not an identifier — IDs get collided, renumbered,
  and reused (see the B89–B97 and BL366/BL369 collisions found during the 2026-10-09/10
  backlog refactor), so baking one into a name just imports that fragility into the
  codebase itself, and it tells a future reader nothing about what the code does.
  **Tracker IDs belong in commit messages, not in identifiers or comments** (see the
  Comment Rule). **Corrected 2026-10-10**: this had already drifted badly before the rule
  existed (`bl221_scan.go`, `bl369_injection_test.go`, `gh201_phase2_hopchain_test.go`,
  and many more) — those pre-existing files are not being renamed retroactively as a
  side effect of adding this rule (that's its own disruptive, out-of-scope cleanup),
  but every new file/function/type from this point forward follows it.

## Testing Tracker Rules

The testing tracker (`docs/testing-tracker.md`) must include **two levels of validation** for every interface:

1. **Unit/integration tests** (Go `_test.go` files): Protocol correctness, encode/decode round-trips,
   error handling, edge cases. These run via `go test` and are automated.

2. **Live connection tests** (new work also carries its relevant smoke script; `make pre-tag` must pass before a tag): Actually start the interface, connect a real or simulated client,
   send a command, verify the response appears in a session or output. Document what was tested,
   how, and what was observed. Mark "Validated" only when a live test has been performed.

- **Tested=Yes** means Go unit/integration tests exist and pass.
- **Validated=Yes** means a human or automated end-to-end test confirmed the interface works
  with a real connection (e.g., Signal message sent and received, DNS query answered,
  WebSocket session output streamed, web UI interaction observed).
- The "Test Conditions" column must describe the actual environment (versions, hosts, config).
- The "Notes" column must describe what was observed and any limitations discovered.
- Do not mark Validated=Yes based solely on unit tests — a live connection must be confirmed.

## Git Discipline

- Every logical change gets its own commit with a conventional commit message.
- Format: `type(scope): description` — e.g. `feat(session): add rate-limit retry logic`
- Types: `feat`, `fix`, `docs`, `chore`, `refactor`, `test`
- Do not squash history. Each commit should be meaningful and reversible.
- Do not force-push to `main`.
- **Stage only the files this commit is actually about — never `git add -A`/`git add .` as a
  reflex.** Autonomous PRD tasks run directly against the live project tree (not an isolated
  worktree) unless worktree mode is explicitly configured, so another task, or an operator editing
  files by hand, can legitimately have unrelated changes sitting in the working tree at the same
  time. `git add -A` sweeps those in and commits them under this commit's unrelated message —
  found live 2026-10-13, when a release task's `git add -A` (following this file's own release-
  checklist example below) silently absorbed an operator's concurrent, unrelated doc edit. Run
  `git status` first and stage the specific files this task's own spec says it touches
  (`git add path/to/file1 path/to/file2 ...`); treat any OTHER modified/untracked file you see
  there as someone else's in-progress work, not yours to add or revert.

## Versioning

**Version bump rules:**
- **Every completed feature** (new plan delivered, new backend, new command) = **minor bump**
  (e.g. `0.7.4` → `0.8.0`) unless the user designates it as a major release.
- **Bug fixes, docs, refactors, config changes** = **patch bump** (e.g. `0.7.4` → `0.7.5`).
- **Breaking changes** (user must explicitly request) = **major bump** (e.g. `0.7.4` → `1.0.0`).

- The version string lives in **two places** — they MUST be updated together in every commit:
  - `cmd/datawatch/main.go`: `var Version = "X.Y.Z"`
  - `internal/server/api.go`: `var Version = "X.Y.Z"`
- **Pre-commit version check** — before every `git commit`, verify BOTH files have the NEW version.
  A common failure mode is editing one file but not the other, or editing neither because the
  version bump was forgotten during a rapid fix cycle. Search for `var Version =` in both files
  and confirm they match and are incremented from the last release.
- **Never reuse a version** — if v0.14.3 is already pushed/released, the next commit must be
  v0.14.4 or higher. Amending a pushed commit with `--force-with-lease` to fix a version is
  acceptable only if no release was created for the old version.
- **The release-time version check is range-based.** It compares the version at the end of the
  pushed range (the new head) to the version at the start of the range (the previous remote head
  / push base), rather than checking only the last commit against its parent. This means a PRD
  / automaton's automated task commits do NOT each need to bump the version — as long as the
  range ends at a STRICTLY HIGHER version than it started, which the final release commit
  provides. The legacy strict per-commit behavior is still available locally via
  `VERSION_CHECK_MODE=commit`.
- Paths that do not change behavior — test-only additions, pure planning/plan-doc commits under
  `docs/plans/`, chore/CI-only changes, and Dependabot-authored dependency-bump PRs — remain
  exempt as before, but that exemption does not cover docs/copy changes outside `docs/plans/`
  (README, CHANGELOG, user-facing docs) — those are explicitly a patch bump per the rule above,
  not exempt.
- **Running daemon check** — after `go build` + install, verify the binary version matches:
  `datawatch version` should show the new version BEFORE restarting the daemon.
- **Patch bump** (default for all pushes): increment the third number — `0.1.2` → `0.1.3`
- **Minor bump** (new features / non-breaking additions, explicit user request): increment the
  second number and reset patch — `0.1.3` → `0.2.0`
- **Major bump** (breaking changes, explicit user request): increment the first number and reset
  minor/patch — `0.2.0` → `1.0.0`
- **Release manager.** In a supervisor session the supervisor does the patch and minor version
  bumps and releases; only a major (10.0) is the operator's. The supervisor rules in
  `docs/plans/2026-10-17-supervisor-rules-and-lessons.md` hold the detail, including that
  release tags are not pushed by the supervisor.
- **Pre-tag rule.** `make pre-tag` must pass on the build host before a tag is created. It runs
  every gate in order, stops at the first failure, and replaces `go test` in the CI and release
  workflows. Its result is appended to the gitignored `.datawatch/pre-tag-record`. Never tag
  from a commit whose last record line is not `result=pass`.
- **Tests ship with the work.** New work carries its unit and functional tests and the relevant
  smoke script before it ships.
- **The e2e and sandbox smoke run is the operator's major-release step.** It is not a product
  feature and is not part of `make pre-tag`.
- Include the new version in the commit message subject, e.g. `v0.1.3: fix signal groupID filter`
- Never push without bumping the version — a version mismatch between the binary and the running
  daemon causes confusing support issues.

### Feature branches and merges

- Feature branches do **not** change the version number. Neither `cmd/datawatch/main.go` nor
  `internal/server/api.go` changes on a branch, and the `## vX.Y.Z` heading in `CHANGELOG.md` is
  not added on a branch.
- `scripts/merge-branches-bump-version.sh` does the version step when branches reach main. It
  chooses the next patch above the current main version and records that version in one bump
  commit that covers every branch merged in that run.
- `scripts/check-merge-version.sh` runs before each branch is merged. It refuses a branch whose
  version change is not the expected next patch, and the refusal names the expected version.
- Lint precondition: every branch must have passed `make lint` before it is handed to the merge
  helper — the helper cannot lint branches that have not been merged yet. What the helper does
  check is the main tree itself: when the repository's Makefile defines a `check-internal-refs`
  target, the helper runs `make check-internal-refs` on the checked-out main tree after the
  per-branch version checks and before any merge, and aborts with nothing merged if it fails.
  Repositories without that target (e.g. the temporary test repositories) run the helper exactly
  as before.
- `scripts/set-release-version.sh` is the writer. It sets the version in both version files and
  adds the matching heading to `CHANGELOG.md`. The merge script calls it; do not edit those
  three places by hand for a merge.

## Dependency Rules

- Do not add new Go module dependencies without noting them in `CHANGELOG.md`.
- Prefer standard library over third-party for simple tasks.
- All new dependencies must be compatible with the Polyform Noncommercial license.

## Planning Rules

When creating a large implementation plan (3+ files or non-trivial architectural work):

1. **Create a plan document** in `docs/plans/` named `YYYY-MM-DD-<slug>.md`.
2. The plan must include:
   - **Date** (ISO 8601) at the top
   - **Version** — the datawatch version at the time of planning (e.g. `v0.5.19`)
   - **Scope** — which files/packages are affected
   - **Phases** — numbered steps in implementation order
   - **Status** — mark each phase as Planned / In Progress / Done as work proceeds
3. After implementation, update the plan's status and note the **version it shipped in**.
4. Plans saved in `~/.claude/plans/` are session-local; for durable record keeping,
   copy or symlink them to `docs/plans/` before committing.
5. **Every phase's own checklist must include the Phase Completion Checklist below**,
   not just functional/test items. A phase whose checklist only tracks code+tests is
   incomplete even if the code and tests are both done — this is how BL406 Phase 0
   shipped missing a CHANGELOG entry, `docs/config-reference.yaml`, a
   `docs/testing-tracker.md` section, and a required `datawatch-app` issue (found and
   fixed 2026-10-10, see that plan's own retrofitted Phase 0). This item exists so
   a PRD — human or LLM-driven — executing a phase has one place that says "done" vs.
   "missing X," not just "tests pass."

### Phase Completion Checklist (applies to every phase of every plan)

A phase is not done until every item below is either checked or explicitly marked
N/A with a one-line reason (never silently skipped):

- [ ] Functionality implemented per the phase's own description.
- [ ] Unit tests added/passing for anything new.
- [ ] Live/smoke test against a real running daemon if the phase touches persistence,
  security, capability gating, or anything else where a unit test can mock away the
  actual bug (per this project's own established discipline — BL406 Phase 0's live
  smoke caught two real bugs unit tests missed entirely).
- [ ] New work carries its own unit and functional tests and the relevant smoke script.
  `make pre-tag` is run on the build host before any tag; it replaces `go test` in CI and
  release and records its result in the gitignored `.datawatch/pre-tag-record`. The e2e and
  sandbox smoke run stays the operator's major-release step.
- [ ] `go test ./...` and `node --test internal/server/web/*.test.js` both green,
  not just the phase's own new tests.
- [ ] **General documentation checklist** (AGENT.md, above) — all 8 items checked or
  marked N/A with a reason: `CHANGELOG.md`, `docs/config-reference.yaml`,
  `docs/operations.md`, `README.md`, the doc index in `README.md`/`docs/README.md`,
  `docs/testing-tracker.md`, no leaked tracker IDs, this plan's own `Parity surface`
  section still accurate.
- [ ] **Reference and how-to** — each new or changed function in its own surface's
  reference and a definitions entry for anything the app shows (see "Definitions follow
  the app" under Documentation Rules); a `docs/howto/*.md` only when this
  phase adds or changes a whole workflow; `docs/flow/*.md` only if it introduces a
  genuinely new data flow. N/A only for config-scaffolding-only phases that don't do
  anything yet (e.g. BL406 Phase 0) — don't skip it once the phase that makes the
  concept real actually ships.
- [ ] **Mobile-Parity Rule** — if this phase changed anything operator-visible on the
  PWA (layout, behavior, API contract, affordances, defaults) or any REST/WS contract
  mobile clients parse: a `datawatch-app` issue was filed or an existing one was
  commented on, per that rule's own "Action per change." Checked explicitly, not
  assumed — this is the item BL406 Phase 0 missed on its first pass.
- [ ] Localization Rule — any new `t('key')` usage in `app.js` has a real entry in
  all 5 locale bundles (enforced by `TestLocales_AllAppJSKeysExistInEnglishBundle`,
  but check before the test does).
- [ ] Version bumped in both `cmd/datawatch/main.go` and `internal/server/api.go`
  (if this phase is itself a shippable/tagged unit — not every phase needs its own
  tag, but say explicitly in the phase's status line either way).
- [ ] This plan doc's own phase-status line updated to reflect reality (Planned →
  In Progress → Done, with the shipped version noted) — don't let it go stale.

## Documentation Rules

Every commit that adds or changes behavior must include documentation updates. Failure to
update docs is a blocking issue — do not merge/push without them.

### Definitions follow the app; each surface has its own reference; workflows get how-tos

- `docs/datawatch-definitions.md` is organised by what the app shows: pages, sub-pages, settings, details and the concepts behind them. Every card or setting with a "?" link has a definitions entry that says what it is, its default and when to change it, and links to the how-to that uses it. The definitions are embedded and indexed, so the "?" help and the MCP docs search read the same text.
- Each surface documents its own functions in its own reference: REST routes in `docs/api/` and the openapi files, MCP tools in `docs/mcp.md`, CLI commands and chat verbs in `docs/commands.md`, config keys in `docs/config-reference.yaml`. A new or changed function gets its entry there. It gets a definitions entry only when the app shows it or a person must understand the concept behind it.
- A how-to is for a whole functional workflow, not one function: setting up datawatch, federation, Kubernetes sessions, automation, packs, running a build. A new arc or feature that adds or changes such a workflow ships a how-to that shows how to use its pieces together and links to the definitions and reference entries instead of repeating them.
- A missing reference entry, a missing definitions entry for something the app shows, or a missing how-to for a new workflow blocks the merge like any other missing documentation. Review enforces it; the only automatic check today is that every MCP tool appears in `docs/mcp.md` (`internal/mcp/docs_coverage_test.go`).

### No internal tracker IDs in operator-FACING UI/API surfaces

**Corrected 2026-10-07** — this rule's text had drifted out of sync with
the actual enforced policy for a long time. The real, deliberately-scoped
rule (encoded in `scripts/check-no-internal-refs.sh`, referencing
`memory: feedback_user_facing_docs_no_internals`) is narrower than the
file list this section used to name: internal tracking IDs (B1, B23, F4,
F11, F16, BL7, S##, etc.) must **never** appear in a surface an operator
reads *while using the product* — but they're explicitly fine, and
expected, in reference/archaeology material read by someone maintaining
or auditing the project.

**Surfaces that must NOT contain tracker IDs** (enforced by
`scripts/check-no-internal-refs.sh`):
- Locale bundles (`internal/server/web/locales/*.json`) — every string an
  operator sees rendered in the PWA/apps.
- `openapi.yaml` summaries (Swagger UI).
- REST API JSON `"note"` fields (`internal/server/*.go`).
- PWA tooltip/title attributes and visible fallback strings
  (`internal/server/web/app.js`).
- `docs/howto/*.md` prose (operator-facing tutorials).
- `docs/datawatch-definitions.md`.
- `README.md` — the project's public front door; a compliance audit
  (2026-10-07) found and fixed 2 stray instances here, and the check
  script now also covers it.

**Reference/archaeology material where tracker IDs ARE expected and
useful** (NOT checked, NOT a violation — a 2026-10-07 audit found ~1000+
pre-existing instances across these and confirmed they're intentional,
not drift):
- `CHANGELOG.md` — cross-references plan docs and commits for anyone
  doing release archaeology; this is the main reason tracker IDs exist.
- `docs/plans/README.md` (backlog tracker) and `docs/plans/*.md` (plan
  documents) — their entire purpose.
- Technical reference docs consumed by maintainers/operators editing
  config or reading architecture, where the ID is traceability context,
  not reader-facing copy: `docs/config-reference.yaml` comments,
  `docs/architecture.md`, `docs/operations.md`, `docs/llm-backends.md`,
  `docs/flow/*.md`.

When writing NEW content for one of the must-not-contain surfaces above,
use a plain English description instead (e.g. "multi-user access control
feature" not "BL7"). GitHub release notes follow the same rule.

**Where the check runs** — the canonical invocation is the Makefile target
`check-internal-refs` (a prerequisite of `lint` alongside `check-tmux`,
`check-service-scope` and `check-go-pins`), so `make lint` runs it on every
lint pass. It also runs in `ci.yaml` on every push/PR and in the release
workflow before anything is released. A branch must have passed `make lint`
before it is handed to the merge helper, and the helper itself runs
`make check-internal-refs` on the checked-out main tree before merging —
so a merge that adds a tracker ID to one of the listed surfaces fails in
ci.yaml, in the release workflow, or at merge time, i.e. before it can
ship. This check is datawatch's own development lint and quality gate for
this repository — it is not a shipped product feature. User projects that
run datawatch keep their own lint rules and quality gates; nothing here
imposes a lint configuration on them.

### General documentation checklist (every change)

1. Update `CHANGELOG.md` under `[Unreleased]` (or current version)
2. Update `docs/config-reference.yaml` for any new config fields
3. Update `docs/operations.md` if the change affects deployment, security, or configuration
4. Update `README.md` if adding a new interface, command, or user-visible feature
5. Update the **documentation index** in both `README.md` and `docs/README.md` for any new doc files
6. Update `docs/testing-tracker.md` for any new interface, backend, **or changed endpoint contract** (e.g. HTTP status code change, new response field, renamed route). A contract change requires a new tracker section just as much as a new endpoint does. Record the section name in the commit message as `tracker: <section name>`.
7. Verify no internal tracker IDs leaked into user-facing docs (see rule above)
8. **Parity surface section** — every generated plan document under `docs/plans/` MUST contain a `## Parity surface` section enumerating all channels the feature touches from the full parity-surface set (`REST`, `MCP`, `CLI`, `comm channel`, `YAML/config`, `PWA`, `Android`, `iPhone`) and listing which surfaces are intentionally excluded, each with a stated reason. A plan that cannot articulate per-surface intent is incomplete.

### New LLM backend (`internal/llm/backends/<name>/`)

1. Add full section to `docs/llm-backends.md`: prerequisites, installation, config, command
   launched, interactive input support, output filter compatibility, session completion detection
2. Add config fields to `config.go`, `docs/config-reference.yaml`, and `docs/implementation.md`
3. Update `docs/backends.md` summary table and config example in `README.md`
4. Check [RTK support matrix](docs/plans/2026-03-30-rtk-integration.md); if supported, add hook config to setup wizard

### New messaging backend (`internal/messaging/backends/<name>/`)

1. Add full section to `docs/messaging-backends.md`: prerequisites, setup, config, how it works
   (inbound/outbound/bidirectional), supported commands, sensitive fields, security options
2. Add data flow section to `docs/data-flow.md` showing the full message path
3. Add config fields to `config.go`, `docs/config-reference.yaml`, and `docs/implementation.md`
4. Update `docs/backends.md` summary table
5. If the backend has uninstall steps, add to `docs/uninstall.md`

### New MCP tool (`internal/mcp/server.go`)

1. Document in `docs/mcp.md` under **Available Tools** with parameter table and example
2. Update `docs/cursor-mcp.md` tools table

### New install method or platform

1. Add uninstall steps to `docs/uninstall.md`
2. Add a row to the installation section of `README.md`

## Project Tracking (docs/plans/README.md)

All bugs, plans, and backlog items are tracked in `docs/plans/README.md` — the single source of truth.

- **Never reuse bug (B#), backlog (BL#), or feature (F#) numbers.** Each number is permanent,
  even after completion. Always increment to the next unused number. Before creating a new item,
  check the highest existing number in that category.
- **When a bug or backlog item is fully implemented and verified**, move it to the Completed section.
- **Partially fixed items** should be updated in place with a note describing what remains.
- After completing items, add corresponding entries to `CHANGELOG.md`.
- **When processing the tracker** (at the start of a session or when explicitly asked):
  1. Move all completed items to the Completed section
  2. Update status/details on partially complete items
  3. Re-evaluate bug priorities
  4. Verify planned items are in recommended order with rationale
  5. Ensure every planned item has a corresponding plan document
  6. Move newly identified work to the appropriate section (bugs, planned, backlog)
  7. When a plan is created for a backlog item, move it from `# backlog` to `# planned`
     with a link to the plan doc. Do not leave duplicates in both sections.
  8. When a backlog item (BL) is completed, move it to the **Completed Backlog** table
     with a note about which feature it was promoted to and the version it shipped in.
     Remove the struck-through row from the active backlog table — keep the backlog clean.
  9. Keep only ONE completed bugs table — do not split across multiple tables.
     All completed bugs go in the single `## Completed Bugs (archived)` section.

## Release vs Patch Discipline

**User terminology determines the action:**

- **"release"** or **"gh release"** = full GitHub release: run all tests, bump version,
  update CHANGELOG with ALL changes since last GH release, cross-compile binaries (`make cross`),
  create GH release with comprehensive notes + binaries, build + restart daemon.
- **"patch"**, **"commit"**, **"push"**, or **no explicit keyword** = commit and push only.
  Bump version, commit, push to main. Do NOT create a GH release or cross-compile binaries.
- GH release notes must cover ALL changes since the previous GH release tag (not just the latest commit).
  Check `gh release list --limit 1` for the last release tag before writing notes.

### Binary-build cadence (patch vs minor / major)

- **Patch releases (X.Y.Z where Z > 0)** — still build the **host-arch binary**
  (`make build`) so the local daemon can be installed + restarted with the new
  code; do **not** run `make cross` and do **not** attach cross-compiled binary
  assets to the GitHub release.
- **Minor releases (X.Y.0)** and **Major releases (X.0.0)** — full `make cross`,
  all five binary assets attached to the GitHub release.
- This keeps patch ship-time tight (the cross build adds ~2-3 minutes) and avoids
  GitHub release-asset upload churn for cosmetic / docs-only patches, while
  still letting `datawatch restart` pick up the patch on the dev workstation.

### Release-discipline rules (referenced from `docs/plans/README.md`)

These rules apply to **every release commit** (patch or minor/major), and live here
so they survive the backlog file's refactors. **[`docs/release-checklist.md`](docs/release-checklist.md)
is the step-by-step checklist to actually run through** — these bullets are the
rules it's derived from; use the checklist, don't re-derive it from memory each
time.

- **README.md must reflect the current release — and stay short.** Every release
  commit adds a `## Current release` entry for the new version. The marquee is a
  project signpost; staleness here is a worse impression than staleness in the
  backlog — but so is unbounded length (caught 2026-10-02: the section had grown to
  ~100 lines of individual full-paragraph patch entries going back dozens of
  versions). Keep the discipline:
  - **At most 3–4 entries in full-paragraph form** under `## Current release` — the
    new version plus the most recent genuinely significant ones. Everything older
    than that gets folded into a `### vX.Y highlights` bullet list (one line per
    feature, no paragraphs) grouped by minor version, matching the existing
    `### v8.0 highlights` / `### v8.1 highlights` style further down the file.
  - **A patch release (vX.Y.Z+1) does not get its own full-paragraph entry** unless
    it's independently notable (a real bug a user would recognize) — fold ordinary
    patches straight into the current minor version's highlights bullet instead of
    appending a new paragraph per patch.
  - **Never leak internal tracker IDs** (`BL###`, `B###`, `F###`) into README.md —
    same rule as A7 below, applies here first since this is the file most readers
    see. Describe the feature, not its ticket.
  - Every entry keeps its `[vX.Y.Z](CHANGELOG.md)` link; the full patch-by-patch
    history belongs in CHANGELOG.md, not README.md — say so explicitly once near the
    top of the section rather than repeating "see CHANGELOG" on every line.
- **Backlog refactor each release.** Every release commit also touches
  `docs/plans/README.md`: mark just-shipped
  items as `✅ Closed in vX.Y.Z` and move them under the closed section, and confirm
  the open table only has actually-open work. Unlike README.md, `docs/plans/README.md`
  is an internal tracking ledger (not a public-facing document) and may legitimately
  run long — but it should not grow *unbounded* either: when a closed BL### entry's
  details are no longer load-bearing for current work (its plan doc, if any, has
  already been archived to `historical-plans/` per the Folder hygiene rule above),
  trim its live entry down to the one-line "shipped in vX.Y.Z" summary already kept
  in the version-log section, rather than preserving two full-length copies of the
  same closed feature's writeup indefinitely.
- **Embedded docs must be current at binary build time** (added v5.23.0). The
  embedded PWA docs viewer reads from `internal/server/web/docs/` which is mirrored
  from the canonical `docs/` tree by `make sync-docs`. The Makefile's `build` and
  `cross` targets depend on `sync-docs` so this is automatic for `make cross` /
  `make build`. The release rule: never `go build ./cmd/datawatch/` directly when
  preparing a release binary — always go through `make cross` (cross-arch) or
  `make build` (host-arch) so the embedded docs match the shipped binary's
  release-notes references.
- **Asset retention** (refined v5.25.0). To keep the GH releases page navigable +
  GHCR storage bounded, the keep-set is:
  1. Every **major** release (X.0.0) — kept indefinitely.
  2. The **latest minor** (highest X.Y.0 with Y >= 1) — kept until superseded.
  3. The **latest patch on the latest minor** (highest X.Y.Z with Z > 0 where X.Y
     matches the latest minor) — kept until superseded.

  Everything else gets release-page binary attachments deleted; release notes
  themselves stay forever. Container images on GHCR follow the same keep-set
  pattern; cleanup needs a separate token with `read:packages + delete:packages`
  scope. The script `scripts/delete-past-minor-assets.sh` is idempotent — re-run
  on every release as part of the post-`gh release create` step.

  Operators upgrading from a deleted-asset release fall through to the
  current-release binary via `datawatch update`.

### Major release alias refresh (v5.27.5)

Every **major** release (X.0.0) must refresh the hardcoded LLM alias /
model lists against the upstream provider's current set:

- `internal/server/api.go` `handleClaudeModels` — refresh the
  `aliases` and `full_names` slices to match Anthropic's current
  alias map (currently `opus` / `sonnet` / `haiku` / `fable` plus
  full names like `claude-opus-5-5` / `claude-sonnet-5-5` /
  `claude-haiku-5-5` / `claude-fable-5-1`).
  Same drill for any future provider that lands a similar
  hardcoded-list endpoint.

The Anthropic `/v1/models` query was deferred (BL206 frozen, operator
decision 2026-04-29). Major-release refresh is the forcing function
that keeps the hardcoded list current. Mid-cycle minor / patch
releases do not need to refresh — the operator always has the
"custom..." free-text input as escape hatch in the PWA + can pass
any full model name on the CLI.

Add an entry to the major release notes' *Container images* section
(or a new *LLM aliases* section) listing what changed.

### Container maintenance

Every release must audit the container product surface (Dockerfiles in
`docker/dockerfiles/` + the Helm chart in `charts/datawatch/`) and decide per-image
whether a rebuild/retag is needed. Daemon-behavior changes require rebuilding
`parent-full`. Agent/validator image changes require rebuilding the relevant
`agent-*` or `validator` image. Helm chart changes require bumping `Chart.yaml`
`version` (chart SemVer) AND `appVersion` (datawatch tag). Document the image-delta
per release in the release notes under a `## Container images` section. No silent
image drift allowed.

**GitHub release requirements (when explicitly requested):**

### Required binary assets

Every release must include these 5 binaries:

| Platform | Asset name |
|----------|-----------|
| Linux x86_64 | `datawatch-linux-amd64` |
| Linux ARM64 | `datawatch-linux-arm64` |
| macOS x86_64 | `datawatch-darwin-amd64` |
| macOS ARM64 | `datawatch-darwin-arm64` |
| Windows x86_64 | `datawatch-windows-amd64.exe` |

### Pre-release dependency audit

Before every release, run a dependency audit:

```bash
# 1. List outdated dependencies
go list -m -u all 2>/dev/null | grep '\[' | head -30

# 2. For each outdated module, check its release date:
#    - Only upgrade if the new version has been available for >= 72 hours
#    - This avoids being an early adopter of broken releases
#    - Exception: if the user explicitly requests an upgrade, do it immediately
#    - Exception: security patches (CVEs) are upgraded as soon as they are available, with no waiting period (operator, 2026-10-25)

# 3. Upgrade stable dependencies
go get -u <module>@<version>

# 4. Tidy and verify
go mod tidy
go test ./...
```

**Rules:**
- Do NOT upgrade a dependency that was released less than 72 hours ago unless
  the user specifically asks for it or it is a security patch (a fix for a known
  CVE or advisory). Security patches are consumed as soon as they are available,
  with no waiting period (operator, 2026-10-25, until upstream monitoring exists)
- Run `go mod tidy` after any upgrade to clean up go.sum
- If an upgrade breaks tests, revert it and note the incompatibility
- Document dependency upgrades in the commit message

### Pre-release security scan (gosec)

Before every release, run a security scan:

```bash
# Install gosec if not present
go install github.com/securego/gosec/v2/cmd/gosec@latest

# Run scan (reads exclusions from .gosec-exclude)
EXCLUDE=$(grep -v '^#' .gosec-exclude | tr '\n' ',' | sed 's/,$//')
~/go/bin/gosec -exclude="$EXCLUDE" -fmt text -quiet ./... 2>&1 | tail -20

# Or JSON for parsing
EXCLUDE=$(grep -v '^#' .gosec-exclude | tr '\n' ',' | sed 's/,$//')
~/go/bin/gosec -exclude="$EXCLUDE" -fmt json -quiet ./... 2>/dev/null | python3 -c "
import sys,json; d=json.load(sys.stdin)
issues = d.get('Issues',[])
from collections import Counter
rules = Counter()
for i in issues:
    rules[i.get('rule_id','?') + ': ' + i.get('details','')[:50]] += 1
for rule, count in rules.most_common():
    print(f'  {count:3d}x {rule}')
"
```

**Global suppressions** are in `.gosec-exclude` (one rule ID per line, not inline annotations):
- **G104 (unhandled errors)** — suppressed globally. Most are fire-and-forget tmux
  send-keys, log writes, and `//nolint:errcheck` already covers the intent. Edit
  `.gosec-exclude` to add/remove global exclusions.

**Per-finding rules:**
- **HIGH severity findings** must be reviewed and either fixed or documented with justification
- **G204 (subprocess with variable)** — expected for tmux, signal-cli, whisper, LLM backends
- **G704 (SSRF)** — expected for proxy mode (forwarding to configured remote servers)
- **G702 (command injection)** — expected for daemon restart and tmux session management
- **G304 (file inclusion)** — expected for config/data file operations on admin-configured paths
- **G112 (Slowloris)** — must fix: add `ReadHeaderTimeout` to all HTTP servers
- **G401/G505 (weak crypto)** — SHA1 for non-security ID generation is acceptable; document justification
- New findings in code you wrote MUST be addressed before release

## Configuration Accessibility Rule

**No configuration may EVER be hard-coded.** Every configurable value MUST be settable
at runtime without editing code or restarting. Every feature with configurable options
MUST have its configuration accessible through ALL of these channels:

1. **YAML** — field in `config.yaml` with annotated comment in config template
2. **Web UI** — toggle/field in the appropriate Settings tab (General/LLM/Comms)
3. **REST API** — readable via `GET /api/config`, writable via `PUT /api/config`
4. **Comm channel** — `configure <key>=<value>` from Signal/Telegram/Slack/etc.
5. **MCP** — if the feature has a stats or status tool, expose via MCP
6. **CLI** — `datawatch config set <key> <value>` if applicable

The `handleGetConfig` map in `api.go` and the `handlePutConfig` switch in `api.go`
MUST include all new config fields. The web UI `GENERAL_CONFIG_FIELDS`,
`LLM_CONFIG_FIELDS`, or `COMMS_CONFIG_FIELDS` arrays MUST include the field.

**Before marking a feature complete**, verify the config value round-trips:
```
PUT /api/config {"key":"feature.setting","value":true}
GET /api/config → feature.setting = true (verify)
configure feature.setting=true → verify response
```

**Parity-surface note:** the channels above are the *input* surfaces for configuration.
Per the full parity set in this file, a config surface is additionally a parity target on
the operator-facing clients — **Android** and **iPhone/iOS** — which must reflect the same
setting (or an explicit, reason-logged exclusion in the plan's `Parity surface` section).
This follows the Mobile-Parity Rule's clause: *capability parity is required; implementation
parity is not — each platform uses idiomatic delivery.* Adding Android/iPhone as additional
*config-input* channels is explicitly out of scope for this rule and would contradict that clause.

## Terminology Rule — "Automata", never "PRD" (operator, 2026-10-04)

The feature formerly called PRD is **Automaton** (singular) / **Automata** (plural) in
everything a user can see: app UI (PWA, Android, Android Auto, iOS), notifications,
voice/TTS strings, store listings, user-facing docs, release notes, error messages, and
**all locales** (translate "Automaton/Automata" consistently; never leave "PRD").

- ✅ "Automaton", "Automata", "New Automaton", "Automaton detail", "child automaton".
- ❌ "PRD", "PRDs", "PRD detail", "Decomposing PRD…", "per-PRD".
- Internal names may keep `prd` (code identifiers, API paths like `/api/autonomous/prds`,
  JSON keys such as `prd_id`, DB columns, log lines, code comments, ADRs) — only
  user-visible copy is covered.
- Translations (operator, 2026-10-04 — translate, using Android's forms, in every client):
  | locale | singular | plural |
  |---|---|---|
  | en | Automaton | Automata |
  | de | Automat | Automaten |
  | es | autómata | autómatas |
  | fr | automate | automates |
  | ja | オートマトン | オートマタ |
  Never leave the English "Automaton/Automata" inside a translated string, and never
  use "Automation" as a translation of Automaton; that word is reserved for the chain
  object defined in the addendum below.
- Before shipping UI copy, grep user-visible strings (string resources, `Text("…")`,
  locale files) for `\bPRDs?\b` and fix any hit.

### Addendum — "Automation" is a different object

- **Automation** is the chain object: a named graph of member Automata with per-outcome
  edges, fork and join branches, nested Automations, control operations and an optional
  budget policy (the top-level Automation tab in the PWA and the `/api/automations` REST
  surface).
- **Automaton** is one unit of autonomous work, which is internally a PRD.
- Translations of the Automation word:
  | locale | singular | plural |
  |---|---|---|
  | en | Automation | Automations |
  | de | Automatisierung | Automatisierungen |
  | es | automatización | automatizaciones |
  | fr | automatisation | automatisations |
  | ja | オートメーション | オートメーション (no plural form) |
- The two words are never swapped. The Automaton/Automata table above is unchanged and
  still applies to a single unit of work, including when a string names member Automata
  inside an Automation.
- Relabel decision: the floating action button that launches one Automaton (locale key
  `fab_launch_auto`) reads "Launch Automaton" in every locale, never "Launch Automation".
- Locale guard: keys named `nav_automation` or starting with `automation_` may use the
  Automation words; every other key may not (a later task narrows the guard test to match).

## Localization Rule (BL214, v5.28.0)

**Every user-facing string MUST be added to localization, and every localization
addition MUST be mirrored to datawatch-app.** The PWA loads `/locales/<lang>.json`
bundles sourced 1:1 from the datawatch-app Compose Multiplatform Android client.
Drift between PWA and Android translations is a parity violation.

**When adding/changing user-facing strings (PWA, alerts, error messages, button
labels, modal titles, menu items, etc.):**

1. **Add a key + English value to `internal/server/web/locales/en.json`** — use
   the same naming convention as Android (`nav_*`, `action_*`, `settings_*`,
   `alerts_*`, `sessions_*`, etc.). Keep keys snake_case, descriptive, and
   stable — never rename a shipped key.
2. **Add the same key to `de.json`, `es.json`, `fr.json`, `ja.json`** — when
   the Android translations don't yet have the key, ship the EN value as a
   placeholder + open a datawatch-app issue (see step 4). When Android already
   has the key, mirror its translations.
3. **Wire the string through `t(key)` or `data-i18n="<key>"`** at the call site
   in `app.js` / `index.html`. Never hardcode user-facing English in markup or
   JS string literals.
4. **File a datawatch-app issue** titled `feat(i18n): add <key>(s) for <feature>
   parity` with: (a) the new key(s) + EN values + context (which screen/UI),
   (b) parent release that introduced them, (c) request for DE/ES/FR/JA
   translations through the same Compose-Multiplatform pipeline. Link the
   issue from the parent release notes.
5. **Update the locale-parity guard test** — `internal/server/v5280_locales_test.go::TestLocales_CommonNavKeysPresent` guards specific keys; **add every new high-visibility key** to the `mustHave` slice in that test (nav items, primary actions, settings tabs, operator-visible status chips). This is not optional when a new key ships. Record the added key in the commit message as `locale-guard: added <key-name>`. If no high-visibility key shipped, write `locale-guard: N/A`.

**Iterative coverage extension** — wiring existing English-only literals through
`t()` is always safe and welcome; do it whenever you touch a section.
Strings not yet keyed render in English (the harness returns the raw key on
miss; English fallback bundle catches it). Coverage gaps are visible, not
crashing.

**A module that starts before the bundle is ready uses the guard.** `t(key)` returns
the key itself when the bundle lacks it, and a key is truthy, so `t(key) || 'English'`
never falls back. The page boot waits for `initI18n()` before it renders, so
`app.js` code that paints from a view is safe. Code that polls or paints on its own
at `DOMContentLoaded` (a header control, a separate `app-*.js` module) is not: use
`tOr(key, 'English default')` for every string it draws, and register a repaint with
`onI18nReady(fn)` so what it drew is redrawn in the active locale when the bundle
loads. `navigate()` draws nothing while the bundle is loading (it remembers the choice for
the boot). The page-wide raw-key scan (`scripts/test-stories/pwa/raw-key-scan.mjs`, story
TS-856: `bash scripts/e2e-pwa.sh raw-key-scan`, or the PWA suite) delays `/locales/*.json`
by 3 s, reads every visible string, title, `aria-label` and `placeholder` of the header,
the bottom navigation, the pause window and every view and sub-tab, and fails a module
that ships without the guard. A string that is shown on purpose and looks like a key is
either in the story's allow-list with its reason or inside an element tagged
`data-raw-key-ok="<reason>"`.

**Why "always file a datawatch-app issue"** — the Android client is the
source-of-truth for translations because Compose Multiplatform routes them
through real-user UX feedback. Machine-translating ad hoc on the PWA side
would diverge wording across clients. Mirror direction is parent ← mobile
for translation values, parent → mobile for new key requests.

## Mobile-Parity Rule (BL247-followup retrospective, 2026-05-05; iOS extended 2026-05-27)

**Parity standard: PWA == Android == iOS.** As of v8.8.6 (issue #107), the native
SwiftUI iOS client is under development and the parity standard extends from the
previous PWA == Android to include iOS. See `docs/parity-status.md` for the
per-feature parity table (PWA | Android | iOS columns).

**Full parity-surface set** (used across this file and in every `Parity surface` plan section):
`REST`, `MCP`, `CLI`, `comm channel`, `YAML/config`, `PWA`, `Android`, `iPhone/iOS`.
Client-parity (PWA/Android/iPhone) is enforced by this rule; the operator-interface
surfaces (REST, MCP, CLI, comm, YAML/config) are enforced by the Configuration
Accessibility Rule and Section B6. A feature touching any one surface names the rest
in its plan's `Parity surface` section, with each excluded surface carrying a reason.

**iOS-specific notes:**
- **Native patterns:** APNs (not FCM) for push, Keychain for credentials, WKWebView
  for in-app browsing, SwiftUI navigation. Capability parity is required;
  implementation parity is not — each platform uses idiomatic delivery.
- **Push notifications:** the server supports both FCM (`platform=fcm`) and APNs
  (`platform=apns`) device tokens via `POST /api/device/register`. APNs sending
  is tracked as a minor-release feature (see `docs/plans/README.md` BL### APNs).
- **API:** all REST + WebSocket endpoints are platform-neutral. No iOS-only paths.
  If a new endpoint is added that only iOS needs, evaluate whether to expose it
  to all clients or mark it iOS-only in the OpenAPI spec.

The Localization Rule above triggers on **new strings**. Many operator-visible
PWA changes ship without new strings (layout fixes, behavior changes, API
shape changes, affordances added/removed/relocated). Those still need a
datawatch-app issue or comment so mobile stays in sync. Without this rule
they fell through three releases (v6.6.1 batch-bar move + button removal,
v6.7.1 manifest JSON-tag API contract change, v6.7.5 nav + modal layout
polish) — caught by operator audit, not by process.

**Trigger:** any operator-visible PWA change. Specifically:

1. **Layout / spacing changes** — bottom nav justification, modal
   padding/gap, card moves between tabs, button placement.
2. **Behavior changes** — what happens when a button clicks; whether a
   panel auto-loads; redirect / nav routing changes.
3. **API contract changes** — JSON field name/type changes, new endpoints,
   removed endpoints, request body shape changes. Mobile clients parse
   the same API.
4. **Affordances added or removed** — new buttons, dropped buttons, new
   modals, replaced widgets.
5. **Default values + persisted-state migrations** — `cs_*` localStorage
   keys mobile would mirror; default visible/hidden states; migration
   redirects.

**Action per change:**

- **If a relevant `datawatch-app` issue already exists** (e.g., the BL it
  belongs to): post a follow-up comment with the version + what changed +
  acceptance criteria for mobile.
- **If no relevant issue exists**: file a new one with `feat(<area>):` or
  `fix(<area>):` prefix matching the parent commit's prefix; reference
  the parent BL/version; list the visible changes + acceptance criteria.
- **No issue is needed** when the PWA change is invisible to the
  operator AND does not change any API contract — e.g., the v6.7.4
  secContent scope hotfix (made the v6.7.3 structure actually render;
  no behavioral or API change in its own right). When in doubt, file.

**Where this rule sits relative to Localization:** the Localization Rule
(strings → file) is a strict subset of this rule (any operator-visible
change → file). When a change adds strings, follow Localization Rule
exactly (5 bundles, inline translations, app issue with key list). When
a change is non-string, this rule still requires the app issue/comment.

**Audit prompt at release-commit time:** before tagging, ask "did this
release change anything an operator would notice on the PWA?" If yes,
confirm an app issue or comment is in flight (link in commit body).

## Federation-Parity Rule (v8.28.0, audit 2026-09-14)

**Every new autonomous write/run REST endpoint must have a `fedCap` guard.**
Federation peers are untrusted callers. Without a `fedCap` check, any peer
with network access can mutate PRD state regardless of the capability grants
configured for that peer.

**Capability mapping:**
| Operation type | Required cap |
|---|---|
| Read PRD / task / story data | `CapAutonomousRead` |
| Mutate PRD / task / story state | `CapAutonomousWrite` |
| Run / execute (decompose, run, scan, scan/fix) | `CapAutonomousRun` |
| List PRDs | `CapAutonomousList` |

**Trigger:** any new `case "..."` block in `internal/server/autonomous.go`
(or a new autonomous REST handler file) that writes, runs, or mutates state.

**Action:** place `if !s.fedCap(w, r, federation.Cap<Appropriate>) { return }`
immediately after the `r.Method != ...` method guard, before any decoding or
business logic. Read-only GET cases still need `CapAutonomousRead`.

**Audit note (v8.28.0):** `edit_story`, `set_story_profile`, `approve_story`,
`reject_story`, `set_story_files`, `set_task_files`, and `guardrails` were
missing `CapAutonomousWrite` guards — added in v8.28.1.

**Release-time checklist:** before tagging, grep for new `case "` entries in
autonomous.go and confirm each has a `fedCap` call. `grep -n "case \"" internal/server/autonomous.go`
then cross-reference with `grep -n "fedCap"` on the same file.

**Parity-surface enumeration:** a federation-guarded endpoint is an API surface.
Per the full parity-surface set, the plan or docs for that endpoint MUST enumerate
which of `REST`, `MCP`, `CLI`, `comm channel`, `YAML/config`, `PWA`, `Android`,
`iPhone/iOS` the capability is reachable from (and which are excluded, with reason),
so that a `fedCap`-guarded REST surface is not silently shipped without its
`MCP`/`CLI`/`comm` equivalents where the operator expects them.

## Decomposer Scope-Drift Rule (BL384, v8.28.3)

**qwen3.8:27b and qwen3:8b ignore PRD-level scope constraints at decomposition time.**
Even when the PRD spec says "documentation only — do not write code", these models
routinely generate task specs containing "Implement ...", "Write code for ...", or
"Create .go files ...". The tasks then execute and modify source files outside the
PRD's intended scope.

**Mitigations (apply in order of urgency):**

1. **Use guided mode for any doc-only or constrained PRD:**
   `rtk curl -s -X POST http://localhost:8080/api/autonomous/prds/<id>/set_guided_mode -d '{"guided_mode":true}'`
   Guided mode pauses before each task runs and requires operator approval
   (`POST .../approve_task`) before it runs — a real checkpoint since BL406 Phase 5
   (v9.0.17). Before that, this flag had full REST/MCP/CLI/comm set-side plumbing
   back to BL221 (v6.2.0) but nothing in the executor ever read it — confirmed dead
   code and tracked as B111; fixed for real via `PRD.GuidedModeSource` (see
   `internal/autonomous/guided_mode.go`). The checklist and endpoint below are
   unchanged — only the underlying behavior is now real.

2. **Patch each task spec before approving it:**
   After decomposition but before approving each task, edit the task spec to add an
   explicit constraint at the top:
   ```
   SCOPE CONSTRAINT: Do NOT create, modify, or delete any .go, .ts, .js, or
   source-code files. This task produces documentation only.
   ```
   Use: `autonomous_prd_edit_task` or the PWA task-spec editor.

3. **PRD scan rule — scope drift detector:**
   A built-in `scope_drift` project-rule type (BL406 Phase 5, v9.0.17 — fixes B112,
   previously documented here but never implemented) flags a task spec containing
   code-creation language when the PRD spec itself indicates documentation or
   doc-only work. Not enabled by default (unlike the parity-inheritance rule below)
   because a normal, non-doc-only PRD saying "Implement X" is expected work, not
   drift — opt in per the example in `docs/config-reference.yaml`'s
   `scan.project_rules`, then run `autonomous_prd_scan` after decomposition and
   before any task approval.

    **Parity inheritance:** decomposed PRD stories MUST inherit the parent plan's
    `Parity surface` list. Each story spec carries the same full surface set
    (`REST`, `MCP`, `CLI`, `comm channel`, `YAML/config`, `PWA`, `Android`,
    `iPhone/iOS`) and the same per-surface include/exclude-with-reason entries as its
    parent plan. A story that narrows or drops a surface without a stated reason is a
    scope drift and fails the scan. (This one — `type: parity` — ships on by default;
    see BL406 Phase 2.)

**Root cause:** These models have strong "helpful agent" priors that override
instruction-following for negative constraints. A constraint like "documentation
only" is treated as a description of the end state, not a hard restriction on tool
use. Claude-class models generally respect the constraint.

**Checklist before running a doc-only PRD with a qwen decomposer:**
- [ ] `guided_mode: true` set on PRD
- [ ] Each decomposed task spec reviewed and scope constraint injected
- [ ] `autonomous_prd_scan` passed with no scope-drift findings

## Skills-Awareness Rule (BL255, v6.7.0)

Skills are a first-class cross-cutting concern in datawatch. Whenever you
add or modify a session/PRD/agent/comm-channel/plugin path, ask **"does
this need a skill hook?"** before shipping.

- **Skills are extensible.** The v1 manifest has 6 datawatch-specific
  fields (`compatible_with`, `requires`, `applies_to`,
  `cost_hint`/`disk_mb`, `verify`, `provides_mcp_tools`) on top of PAI's
  base format (`name`, `description`, `version`, `tags`, `entrypoint`).
  More fields will land — the manifest parser must tolerate unknown
  fields, the registry sync must round-trip them untouched, and PWA/CLI
  surfaces must render unknown fields as `<key>: <raw value>` instead of
  hiding them.
- **PAI compatibility is non-negotiable.** Manifests authored without any
  datawatch extensions must parse cleanly. We extend the format, we don't
  fork it. If a field name conflicts with a future PAI standard, rename
  ours.
- **Cross-cutting touch-points** the skills layer must consider every time
  a feature lands:
  1. **Session spawn** — does the new session type need to resolve `Skills`
     into prompt context (option c) and/or MCP tool registration (option d)?
  2. **PRD/automaton** — does PRD planning need to surface skill availability
     in the LLM prompt (so it can recommend `set_skills` calls)?
  3. **Comm verbs** — does the new comm-channel surface need to expose
     `skills` so operators can list/sync from chat?
  4. **Plugin manifests** (BL244 v2.1) — can plugins ship skills as part of
     their manifest? When a plugin lands, the skills layer should pick up
     its declared skills automatically.
  5. **Agent containers** (F10) — does the agent image need the synced
     skill files mounted? Currently `internal/skills/resolution.go`
     handles this for local sessions; cluster/k8s spawn needs a parallel
     path.
- **Adding a new manifest field** is allowed any time and is a
  non-breaking change as long as the parser stays tolerant. Document new
  fields in `docs/skills.md` with a worked example. PAI compatibility
  audit before each minor release: clone PAI mainline and verify our
  parser still accepts every pack manifest it ships.
- **Built-in default registry** is `pai` pointing at
  `https://github.com/danielmiessler/Personal_AI_Infrastructure`. Operator
  can delete it; the `skills registry add-default` verb (every surface)
  re-creates it idempotently. Don't hard-code PAI as a special case in
  resolution code — it's just a registry that ships preconfigured.

### Release workflow (must be followed for every version bump)

Checklist (verify before bumping the version):
- [ ] **parity audit passed** — every plan/proposal doc under `docs/plans/` touched by the release has a `Parity surface` section matching the AGENT.md rule set, with per-surface include/exclude-with-reason entries across `REST`, `MCP`, `CLI`, `comm channel`, `YAML/config`, `PWA`, `Android`, `iPhone/iOS`.

```bash
# 1. Bump version in BOTH files (they must match)
#    cmd/datawatch/main.go:   var Version = "X.Y.Z"
#    internal/server/api.go:  var Version = "X.Y.Z"

# 2. Commit, tag, push
# Stage only this release's own files (see Git Discipline above) — check
# `git status` first; do not use `git add -A` reflexively.
git add <the files this release actually changed> && git commit -m "release: vX.Y.Z — description"
git tag -a vX.Y.Z -m "vX.Y.Z"
git push && git push --tags

# 3. Cross-compile (Makefile reads version from main.go automatically)
make cross

# 4. Create release with binaries attached
gh release create vX.Y.Z \
  ./bin/datawatch-linux-amd64 \
  ./bin/datawatch-linux-arm64 \
  ./bin/datawatch-darwin-amd64 \
  ./bin/datawatch-darwin-arm64 \
  ./bin/datawatch-windows-amd64.exe \
  --title "vX.Y.Z — description" \
  --notes-file /tmp/release-notes.md \
  --verify-tag

# 5. Verify: the install script should download the binary, not build from source

# 6. After every release (patch / minor / major) — check GH Actions runners.
gh run list --limit 20 --json status,conclusion,name,databaseId,createdAt | \
  jq -r '.[] | select(.conclusion=="failure") | "fail [\(.databaseId)] \(.name) \(.createdAt)"'
# For each failure: investigate via `gh run view <id> --log-failed`, fix the
# underlying issue (or skip the check if it's environmental), then delete the
# failed run record so the runner list stays clean:
#   gh run delete <id>
# NEVER delete a failure without investigating first — failures are signal,
# not noise. Only delete after the root cause is understood + fixed (or
# documented as known-environmental, e.g. ZAP scan flake).
```

### CI / GH-runner check rule (added BL255 v6.7.0)

**Every release commit must check GH Actions runner status, regardless of patch / minor / major.**

The release tag commonly triggers `.github/workflows/containers.yaml` (and similar long-running workflows). A green release with a silent CI failure is a worse signal than a failure that gets noticed and addressed. Run after `gh release create` lands:

1. **List recent runs:** `gh run list --limit 20`
2. **For any failure:** `gh run view <id> --log-failed` to read the failure
3. **Fix the underlying cause** in code / config / dependency / runner setup, OR document it as a known-environmental flake (rare) in the workflow file's header comment
4. **Delete the failed run:** `gh run delete <id>` — keeps the run list clean and lets the next failure stand out
5. **If a fix shipped:** trigger a re-run via `gh run rerun <new-id>` or push the next patch

**Why delete failures:** the runner list is a signal channel for the operator. If it's polluted with old failures the operator no longer notices new ones. Delete-after-fix is the discipline that keeps the channel useful.

**Workflows to check by default:** `containers.yaml`, `ebpf-gen-drift.yaml`, `kind-smoke.yaml`, `security-scan.yaml`, `secret-scan.yaml`, `docs-sync.yaml`, `dependency-review.yaml`, `owasp-zap.yaml`, `ghcr-cleanup.yaml`.

**Security-failure rule (replaced 2026-10-25 by the operator; the 72-hour disclosure-grace exception of 2026-05-04 is withdrawn):** the world has changed since the 72-hour window was written to avoid early adoption and malicious package injection; with AI-assisted security the better policy is to consume security patches as soon as they are available. This holds until a better way to monitor upstream exists (a future project: monitor all upstream dependencies, base images and advisories). For a dependency / CVE failure from `security-scan.yaml`, `dependency-review.yaml`, `owasp-zap.yaml`, or `secret-scan.yaml`:
1. **A fixed version is available: upgrade now.** Apply the patch through the normal release path (a PRD, or a direct dependency bump) with the Security-Fix Downstream-Review Rule; there is no waiting period and no operator approval is needed for the upgrade.
2. **No fixed version is available: keep it suppressed in the registry.** Add or keep the entry in `security/accepted-risks.yml` with a real trace and the real `first_added` date (the generated ignore file is never edited by hand); this is routine and needs no approval. Re-check for a fix on every cycle and consume it the moment one appears.
3. **Surface to the operator only** when the trace says the vulnerable path is reachable (`impact.reachable` is `yes` on a high or critical finding, the registry's ESCALATE condition), or when a suppression has been renewed past its first expiry window. Give the dependency, advisory ID, publication date, allowlist entry and a recommendation.
4. The failed runs are deleted after the fix is confirmed green (the standard path above), never before.

### Cross-compilation on a GH runner (open question, BL255 followup)

`make cross` currently runs on the operator's dev workstation as part of the release workflow. Question raised 2026-05-04: should we push it to a GH Actions runner instead so releases don't depend on the dev box?

**Tradeoffs (operator decision pending):**
- **Pro:** parallel cross-compilation; ~1-2 minute saving per release; release artifacts attestable via GH provenance; no operator-host dependency.
- **Con:** adds a CI step to the release path (currently `make cross` is local); UPX packing requires the runner to have UPX installed; macOS code-signing path would need to live on a Mac runner if/when notarisation is in scope; runner outages would block releases.
- **Hybrid:** local `make cross` continues to work; CI cross-build is added as a parallel pipeline that uploads artifacts to the GH release as a check, not the source-of-truth.

If/when this lands, file as its own BL with a design note. Until then, local `make cross` remains the canonical path.

### Common mistakes to avoid

- **Forgetting `make cross`** — creating a release without binaries. The install script
  will fall back to source build, which most users don't have Go installed for.
- **Stale Makefile version** — the Makefile extracts version from `main.go` via shell.
  If you hardcode the version in the Makefile, cross-compiled binaries get the wrong version.
- **Creating release before pushing tag** — use `--verify-tag` to ensure the tag exists.
- **Forgetting one of the two Version vars** — `cmd/datawatch/main.go` AND
  `internal/server/api.go` must both be updated.

### Functional Change Checklist

**After any functional change** (new feature, bug fix, behavioral change — not docs-only):

1. **Bump the version** per the Versioning rules above (patch bump minimum).
2. **Test**: `go test ./...` must pass.
3. **Build** (host-arch only for patches): `make build`. For minor/major GH releases, `make cross` instead — see §Binary-build cadence above.
4. **Restart daemon** with the new binary and verify `datawatch version` shows the new version.
5. **Create GH release** (only when user says "release"): `gh release create` with all 5 binaries for minor/major; patch releases do not attach cross-compiled binaries.
6. **Verify the upgrade path** (GH releases only):
   - Confirm `datawatch update --check` reports the new version.
   - The install script should download the prebuilt binary, not fall back to source.

## Rate Limit Handling

- If Claude hits an API rate limit or quota, **do not stop or fail**. Wait for the limit to reset
  and then continue from where you left off.
- When paused for rate limiting: write a `PAUSED.md` note in the current working context explaining
  what was in progress, so work can resume cleanly.
- Signal the user about the pause and estimated resume time if known.

## Security Rules

- Never log or commit API keys, tokens, phone numbers, or passwords.
- Never write code that sends data to external services not already in the design.
- The `server.token` config value must never appear in logs.

### Security-Fix Downstream-Review Rule (operator-filed 2026-05-28, v8.8.9)

When applying a finding from a security scanner (OWASP ZAP, gosec, govulncheck,
dependency CVE, Burp, etc.), **do not patch the finding in isolation**. The
finding identifies *one* surface that must change; the code that interacts with
that surface usually has dependencies you must also fix, or the app silently
stops working for the operator.

**Required before declaring a security fix done:**

1. **Map the surface the finding touches** — header, route, CSP directive,
   permission, cookie attribute, response field, dependency API. List every
   call site that reads, sets, or depends on that surface.
2. **Walk the dependent code** — for each call site, determine what behaviour
   it expects from the now-changed surface. Examples:
   - CSP tightened to remove `'unsafe-inline'` → every inline `<script>` and
     every `onclick="…"` / `onload="…"` / `style="…"` attribute in
     `index.html`, `*.html`, and string templates in `app.js` will break at
     runtime. The fix is not just the header; it's also converting those to
     `addEventListener` / external scripts / class-based styles.
   - HSTS `includeSubDomains` added → every subdomain hosted under the parent
     domain must serve TLS or it becomes unreachable. Audit subdomain inventory
     before enabling.
   - Cookie `SameSite=Strict` → cross-site OAuth/SSO callbacks break. Audit
     redirect flows.
   - Dependency upgrade (CVE patch) → check the changelog for renamed
     functions, removed exports, changed defaults. Run the full test suite
     AND the integration smoke, not just unit tests.
   - Removing a permissive CORS origin → any frontend served from that origin
     stops working. Confirm operator-deployed clients first.
3. **Test the app end-to-end after the fix** — not just the scanner's re-run.
   The scanner confirms the finding is gone; only an actual operator click-
   through confirms the app still works. Run the relevant slice of
   `release-smoke.sh` AND open the PWA in a browser AND tail
   `~/.datawatch/daemon.log` for new errors.
4. **If a downstream fix is too large for this commit**, ship the security
   change WITH a compatibility shim (e.g. re-allow the narrowly-scoped
   `'unsafe-inline'` for event handlers alongside the nonce) and file the
   full migration as a backlog item with a target version. Do not ship the
   security change alone if it breaks the app — that re-introduces the
   pressure to revert under operator demand later.
5. **Document the downstream items** in the security-fix commit message
   AND the release notes — operator and reviewers should see the full
   blast radius, not just the scanner alert ID that was closed.

**Worked example (v8.8.9, the rule's origin):** v8.8.4 closed ZAP alert 10055
by removing `'unsafe-inline'` from CSP `script-src`. The change passed ZAP
re-scan. It also silently broke every inline event handler in the PWA
(`index.html` × 11, `app.js` template literals × 509), so every navigation
click logged a CSP violation and the operator's browser refused to fire the
handler. The patch had no downstream review and no manual click-through —
the ZAP scan was the only validation. v8.8.9 had to ship a hybrid CSP
(nonce for `<script>`, `'unsafe-inline'` for event handlers) plus file a
backlog item for the full `addEventListener` migration. The original v8.8.4
commit would have caught this in step 2 if this rule had existed.

### Secrets-Store Rule (BL241 design discussion 2026-05-04, project-wide)

All credential-bearing config fields (access tokens, API keys, passwords,
signing secrets, recovery keys, webhook tokens, OAuth client secrets,
etc.) must accept and prefer `${secret:name}` references resolved from
the BL242 secrets manager.

- **New backends ship secrets-store-only from day one.** The first
  backend under this rule is BL241 Matrix (v6.7.0): `matrix.access_token`,
  `matrix.application_service.as_token`, `matrix.application_service.hs_token`,
  and `matrix.recovery_key` are all `${secret:...}`-required; YAML plaintext
  is rejected at config load with a clear remediation message.
- **Existing backends** (Signal/Telegram/Slack/Discord/Ntfy/Twilio/GitHub/
  SMTP/etc.) retain their current YAML-plaintext token paths until each is
  next opened for substantive work, at which point the plaintext path is
  removed and a deprecation notice ships in the release notes for that
  backend's next minor.
- A separate backlog item (filed alongside this rule) tracks the audit +
  retroactive sweep across already-shipped backends so progress is visible
  even when no backend is being edited.
- The `${secret:name}` resolution path is the existing one in BL242 Phase 4
  (`internal/config/secrets_resolver.go`); no new resolution surface needed.
- Operator UX: `datawatch setup <backend>` for a secrets-store-only field
  prompts for the secret value, calls `secrets_set` to store it, and writes
  `${secret:<backend>-<field>}` into the config — operator never sees the
  raw token in YAML.

This rule lives here (not just in the BL241 design doc) so it survives
the design conversation and applies project-wide.

### No local-environment leaks in git

Anything tied to one operator's machine (private hostnames, internal IP
addresses, personal email, absolute home-dir paths, internal registry
URLs, kubectl context names, organisation-internal CA fingerprints,
specific Wi-Fi SSIDs, etc.) must NOT land in tracked files. This applies
to docs, plan files, config samples, Helm charts, deployment manifests,
test fixtures, and Go source comments alike.

**The check.** `scripts/check-no-local-leaks.sh` scans the whole
tree once and fails on any finding. It runs as `make check-leaks`, is
wired into `make lint`, is run by `scripts/release-smoke.sh` before a
release is cut, and gates every commit through
`hooks/pre-commit-leak-check` (installed per the sibling hooks/ pattern),
which runs the same whole-tree check in the pre-commit chain — the local
class is active when `.leak-patterns.local` is present, and findings
surface as the same `path:line: class` report. It covers four classes:

1. **private and tailnet addresses** — private / internal /
   link-local IPv4, unique-local and tailnet IPv6, and MagicDNS
   hostnames.
2. **absolute home paths for any user** — not just yours.
3. **emails not on the allowed list** — the allow list is itself
   configuration, `scripts/leak-check.allowed-emails`, kept under
   `scripts/`.
4. **every identifier in the gitignored local patterns file**
   (`.leak-patterns.local`) — machine-specific tokens that are too
   private to check in.

The generic class patterns live in `scripts/leak-check.patterns`
(also under `scripts/`, together with the allowed email list) and are
configuration, not code. Prescribed placeholders when a value is needed:

- **Addresses** — IANA reserved documentation ranges so the example is
  obviously not someone's real network: `192.0.2.0/24`,
  `198.51.100.0/24`, `203.0.113.0/24`.
- **Hosts and email** — `example.com` / `*.example.com` names for hosts,
  `noreply@example.com` for emails.
- **Nodes and GPU models** — neutral role names such as *local node*
  and *remote node*, never a real hostname or a real model.
- **Home paths** — `/home/<user>`.

**The local patterns file.** `.leak-patterns.local` is created from the
checked-in template with `make leak-patterns-init`; it lives at the
repository root, is gitignored and must never be committed. If it is
absent (or holds only comments and blank lines) the check prints
`local patterns: skipped` and carries on — the file's absence only
skips that part of the scan, it is never an error.

**The report is CI-safe.** Each finding is one line of
`path:line: class` and nothing else — the report never prints the
matched identifier, so it is safe to let the output into CI logs or a
commit message. Any manual reproduction must keep that same discipline:
name the file and the line, never the value.

**What the tree check cannot see.** Commit messages, and issue and
PR comment text, are not part of the tree and are not scanned by
`check-leaks` — they must still stay free of identifiers, and the
last-commit diff grep (A8's old check: hostname, private IP ranges,
personal email in `git diff HEAD~1`) remains as the complementary
narrow check for exactly that surface.

**Quoting a real setting.** A document or spec that must quote a real
setting uses the placeholder in the text and says the real value lives
in the operator config (`~/.datawatch/config.yaml`, gitignored, or
another config file the operator names) — never the value itself.

When a value is needed to make a feature work, choose one of:

1. **Documentation example** — use the reserved documentation ranges
   and placeholder names above.
2. **Operator config** — the value lives in `~/.datawatch/config.yaml`
   (gitignored) or a config file the operator names; the repo only
   ships defaults / placeholders.
3. **Environment variable** — for build-time values (registries,
   credentials), define an env var read by `Makefile` or
   `cmd/datawatch/main.go`; document the override path; ship a
   `.env.<thing>.example` template, never the real `.env.<thing>`.
4. **Cluster Secret / SealedSecret / CSI** — for cluster-resolved
   values (kubeconfig, git tokens, image-pull creds), the Helm chart
   reads from a Secret the operator pre-creates; the chart itself
   never carries the values.

`.gitignore` must continue to cover `.env`, `.env.build`, `config.yaml`,
`.leak-patterns.local`, `*.kubeconfig`, and any Secret-bearing file.

## Session Management Rules

- Never kill a session without user confirmation (except via explicit `kill` command).
- Session state transitions must always be recorded in the session's `timeline.md`.
- If the project directory is a git repo, always commit changes before and after a session.

## Background Shell Cleanup Rule

After every build+test+smoke cycle is complete (i.e., all background tasks have resolved and
results have been read), kill any lingering poll-watcher bash processes before finishing:

```bash
pgrep -u "$USER" bash | grep -v -E "^($$|PPID_OF_INTERACTIVE_SHELLS)$" | xargs kill 2>/dev/null || true
```

Practical steps:
1. After reading the last background task result, run `pgrep -a -u "$USER" bash` to see what's alive.
2. Kill every bash process that is a Claude Code `until`-loop watcher (identifiable by the
   `/home/<user>/.claude/shell-snapshots/snapshot-bash-` prefix in its command line).
3. Keep only interactive login shells (`-bash` or `bash` without a snapshot source line).
4. Run the cleanup as a single `xargs kill` — do not loop or sleep.

This prevents accumulation of dozens of stale poll processes across a long conversation.

## Memory Use Rule

datawatch ships its own episodic memory + temporal knowledge graph
+ 4-layer wake-up stack — and an MCP surface (`memory_recall`,
`memory_remember`, `kg_query`, `kg_add`, `research_sessions`,
`copy_response`, `get_prompt`) that AI sessions running ON the
project must use, not just write to. Treat memory as a first-class
collaborator: passive logging is the bare minimum; active recall +
KG cross-reference is the standard.

**At the start of every working session:**

1. `memory_recall` for the area you're about to touch (e.g.
   "F10 spawn token broker", "session reconnect bug", "memory
   federation modes"). Look for prior decisions, abandoned
   approaches, and known gotchas before re-deriving them.
2. `kg_query` for the entities involved (people, modules,
   profiles, clusters). Check existing relationships before
   declaring new ones.
3. For multi-session work, `research_sessions` for cross-session
   context that wouldn't surface in the current project's
   memory alone.

**During work, write back the non-obvious:**

- `memory_remember` for: irreversible decisions, traded-off
  approaches and *why* the trade fell that way, surprising
  failure modes, performance characteristics that aren't in the
  code's comments. Skip the trivial — the code and commit messages
  cover what the code does; memory is for what the code *would
  have done* if not for X.
- `kg_add` for: subj-pred-obj triples that capture relationships
  worth querying later (e.g. `BL96 — depends_on — Sprint7-orchestrator`,
  `auth.TokenBroker — owns — audit.jsonl`). Anchor with a
  `valid_from` date so temporal queries work.
- Both are also reachable via every comm channel (`remember:` /
  `recall:` / `kg add` / `kg query`) so they participate in
  human-in-the-loop workflows, not just AI sessions.

**Built-in memory hooks the daemon emits — use rather than
re-implement:**

| Hook | Code path | Fires when |
|------|-----------|-----------|
| auto-save every N exchanges | `internal/session/manager.go` (Claude Code hook) | every Nth assistant turn — captures running context for free |
| pre-compact save | same | before Claude's context-compact, so summary windows preserve detail |
| session-end summary | `internal/memory/retriever.go SaveSessionSummary` | terminal-state callback registered in main.go |
| session-output chunking | BL52 — `internal/memory.SaveOutputChunks` | tail of session output indexed for granular search |
| F10 worker memory federation | `internal/agents/client.go` BootstrapMemory | per-Project-Profile namespace + sync-back / shared / ephemeral mode |
| wake-up stack | `internal/memory/layers.go` | every session start — L0 identity + L1 critical facts loaded automatically |

When extending datawatch, **wire into the existing hook surface**
before adding a new sink. The four-layer wake-up + dedup + WAL +
encryption + namespace + cross-project tunnels are all in place;
new features should slot into them, not parallel them. F10
follow-ups BL96 (wake-up extension for recursive agents), BL97
(per-agent diaries), BL98 (contradiction detection), BL99
(closets/drawers) all extend rather than replace.

**After context compaction or history compaction:** when an AI
session has its prompt history compressed (Claude Code's `/compact`,
a model-side context-window summarization, or a post-compaction
resume), the first action on the next turn must be a memory pass —
*not* "guess from the summary":

1. `memory_recall` for the in-flight feature, the file paths most
   recently touched, and any backlog ID currently in progress; the
   pre-compact auto-save hook already wrote the running context to
   memory, so it's there to pull back.
2. Walk the wake-up stack as needed (L0 identity → L1 critical
   facts → L2 recent decisions → L3 current-task summary; once
   BL96 lands, also L4 parent-context + L5 peer-agent visibility
   for spawned workers). One layer at a time, stop as soon as you
   have enough to continue without inventing — extra layers are
   only worth the tokens when the question still feels under-
   specified.
3. Re-check `kg_query` for the entities you'll mutate so you don't
   re-derive a relationship the KG already knows.
4. If anything you remembered conflicts with what you observe now,
   trust the current code/state — and update the memory rather
   than acting on stale recall (per the "Before recommending from
   memory" pattern).

This applies whether the compaction came from the model, from
`/compact`, from a session resume, or from a new session that the
operator told to "continue where the last one stopped".

**Test requirement:** every memory-emitting code path must:
1. Use `memory_remember` (not direct SQL) so dedup + WAL + KG
   auto-population fire.
2. Tag with `wing` (project) + `room` (topic) + `hall` (one of
   facts / events / discoveries / preferences / advice) — empty
   metadata makes the spatial-search +34pp accuracy gain useless.
3. For F10 worker writes, set `namespace` to the worker's
   Project Profile namespace (per S6.2's federation contract).
4. Round-trip-test that writes survive Save → Load. Apply the
   same Audit-Logging-Rule dual-output requirement when the
   memory event also has a security-relevant audit dimension.

Reference: [docs/memory.md](docs/memory.md), [docs/memory-usage-guide.md](docs/memory-usage-guide.md),
inspirations + comparisons in [docs/plan-attribution.md](docs/plan-attribution.md)
(mempalace + nightwire).

## Audit Logging Rule

Every audit-style event (security-relevant lifecycle change: spawn,
terminate, token mint/revoke, validation result, secret rotation,
auth event, config write, session-write, etc.) must be emittable in
**both** of these formats so operators can choose between in-house
pipelines and SIEM forwarding:

1. **JSON-lines** — one JSON object per line, jq-friendly. The
   default; preferred for the datawatch web UI's audit query, the
   project's own `audit.jsonl` files, and any in-house log shipper
   (Loki, OpenSearch, ELK).
2. **CEF** — ArcSight Common Event Format. Single-line, syslog-
   friendly, parsed out-of-the-box by every major SIEM (Splunk,
   QRadar, ArcSight, Sentinel, Chronicle). Required when forwarding
   to a SOC.

Reference impl: `internal/agents/audit.go` (`FileAuditor` +
`FormatCEFLine` — used by the F10 agent audit trail S8.4) +
`internal/auth/token_broker.go` (token broker's audit, also JSON-
lines; CEF mirror tracked as backlog).

CEF mapping rules:
- Header escapes: `|` and `\` only (per spec)
- Extension escapes: `=`, `\`, `\n`, `\r` (pipes are OK in extension)
- Use standard CEF keys when they fit (`rt` for timestamp, `duser`
  for actor identity, `msg` for free-form note, `dvchost` for host,
  `src` for source IP, etc.); fall back to `deviceCustomString[1-6]`
  with their `Label` companion for datawatch-specific fields
- SignatureID + Name + Severity per event class — see the inline
  `cefSignature` mapping for the canonical assignments
- Severity scale: 0-3 = informational, 4-6 = low/medium, 7-8 =
  high, 9-10 = critical

**Test requirement:** every new audit-event-emitting code path must
add (a) a JSON-lines round-trip test asserting valid JSON output and
(b) a CEF format test asserting header pipe-escaping + extension
equals/newline-escaping + the correct (signatureID, name, severity)
triple. Bad escapes break SIEM parsing and can let an attacker
inject synthetic events; treat escape-coverage as security-critical.

## Testing Requirements

When implementing any new feature or bug fix:

1. **Write tests** — Go `_test.go` files with close to 100% code coverage for new/changed logic
2. **Run all tests** — `go test ./...` must pass before committing
3. **Test all interfaces** — validate through every applicable access method:
   - **API**: execute `curl` commands against the running daemon
   - **Web UI**: verify via Chrome browser automation (settings cards render, stats display)
   - **CLI**: verify `datawatch` commands produce expected output
   - **Comm channel**: use `POST /api/test/message` to simulate messaging commands
   - **Config**: PUT via API, verify GET reflects change, verify web UI shows it
   - **WebSocket**: for WS message changes, verify the message is received
   - **MCP**: if MCP tools affected, verify via channel or test client
4. **Clean up test sessions** — if testing creates sessions, stop and delete them
5. **Document results** in `docs/plans/README.md` testing section and `docs/testing.md`
6. **Every commit adds its own tests at every level it touches** (2026-10-20 rule). Unit tests (`_test.go`) cover new and changed code. Smoke tests (`scripts/release-smoke*.sh` or the matching `scripts/test-stories` story) cover the built binary. Any web or PWA change also needs an e2e story (Playwright under `scripts/test-stories/pwa`), run through `scripts/run-tests.sh --stories=...` against the sandbox. A bug fix adds a regression test that fails before the fix and passes after. A feature, fix or refactor is not done, and not validated, until its tests are in the same change and pass. A change without new tests, or with a failing test, is not merged.

### Design-document verification (DIP decision, 2026-10-20)

Design documents in `docs/plans/` are checked mechanically before a PRD that writes one is approved:

1. **Section presence:** the verification script confirms every heading the spec names exists in the document and is non-empty.
2. **Content:** each named section meets a minimum length and cites at least one file path or PRD ID.

Both checks run in the task's verification script. A design-document task with no script fails plan validation.

### Bug testing

Before closing any bug, document in `docs/testing.md` with: test description, steps,
expected result, actual result (PASS/FAIL). API tests should include actual curl commands
and responses. Browser-dependent fixes must include user validation steps.

### Release testing — full functional, not just unit tests

**Operator directive 2026-11-25 (revises 2026-04-28):** a full smoke run is **required on every minor and major release, tagged or not**. Every other release, tagged bug fixes included, gets a targeted run via `SMOKE_ONLY=<sections>` when daemon code changed; a documentation-only patch needs none. The first patch that brings in part of a new feature needs no extra full run. The full smoke at every minor and major boundary keeps regression coverage from drifting across the patch window.

When in doubt, run smoke. Cost is low; coverage is the point. The autonomous decompose path silently broke in v3.10.0 because unit tests covered the manager + REST handler in isolation but never exercised the loopback together — full-smoke at the v3.11.0 cut would have caught it.

**Required for every minor and major release:**

**Always run smoke on an isolated sandbox daemon — NEVER against the production instance.** `release-smoke.sh` starts its own fresh test daemon with a temporary data directory and random port; it never touches the production daemon or its data. Do not point the smoke script at the production instance by overriding `DATAWATCH_BIN`, `SMOKE_PORT`, or `SMOKE_TLS_PORT` to match the production daemon. If an ad-hoc targeted check is needed against a live system, use a dedicated secondary sandbox instance (e.g. a second daemon started with a separate `--config` and `--data-dir`), never `~/.datawatch`.

**External-daemon mode (2026-10-13):** `DW_BASE=<url>` (plus optional `DW_BASE_TOKEN` / `DW_BASE_INSECURE`) runs smoke's functional checks against an already-running daemon instead of starting a fresh one — the sanctioned way to do the "ad-hoc targeted check against a live system" case above, and what the `kind-smoke` CI job uses to actually exercise the in-cluster-deployed daemon rather than a throwaway local one. `DW_BASE` must point at a dedicated sandbox/test/CI-deployed instance — the same never-against-production rule applies to it as to every other override on this line. Full reference: [`docs/howto/testing-against-a-running-daemon.md`](docs/howto/testing-against-a-running-daemon.md) (covers `run-tests.sh`'s equivalent `--no-daemon`/`TEST_BASE` mechanism too).

Run `./scripts/release-smoke.sh` (no `DW_BASE` override, for the default isolated-daemon mode). The script exercises:

- `/api/health` + version
- `/api/backends` shape
- `/api/stats?v=2` observer roll-up
- `/api/diagnose` battery
- `/api/channel/history` (v5.26.1)
- Autonomous PRD CRUD + cascade-aware delete
- Autonomous decompose loopback (the v3.10.0-introduced bug — explicit regression check)
- Observer peer register + push + cross-host aggregator (BL173 path)
- Memory recall
- Voice transcribe availability
- Orchestrator graph CRUD

Every release tag must include a smoke-pass note. PRs that add new operator-facing surface MUST extend `release-smoke.sh` to cover the new endpoint or the new code path before merge.

**Smoke-cleanup safety rule (operator-flagged 2026-05-09):** smoke MUST clean up exactly what it created via `add_cleanup` — nothing more, nothing less. The `cleanup_all` switch in `scripts/release-smoke.sh` extends with one new `kind` per new entity surface; the smoke section that creates the entity calls `add_cleanup <kind> <id>` at creation time. The orphan sweep is a narrow race-condition safety net for two demonstrably-leaking patterns (`autonomous:*` + `smoke-*`); it MUST NOT be widened to new entity types or new name patterns. Mass-sweeps by name pattern are forbidden because they kill operator-initiated entities that happen to match. This rule was added after a widening to `council-*` / `llm_backend == council-virtual` killed the operator's live host session mid-run.

**Per-sprint rules audit (operator-flagged 2026-05-09, expanded 2026-09-06):** at the END of every sprint, before commit/tag/push, run ALL sections below. **Every item must produce a literal output token in the commit message.** Write `N/A — <one-line reason>` for inapplicable items. A missing token means the sprint isn't done.

---

### Section A — Every commit/push (no exceptions)

| # | Check | Required token |
|---|---|---|
| A1 | AGENT.md rules re-read; list every rule that fired (not "AGENT.md reviewed" — name them) | `rules: <Rule Name>, …` |
| A2 | `go test ./...` passes (not just compile — full test suite) | `tests: ok` |
| A3 | Version bumped in BOTH files and strings match: `grep "var Version" cmd/datawatch/main.go internal/server/api.go` | `version: vX.Y.Z (both files)` |
| A4 | `CHANGELOG.md` entry added under current version | `changelog: added` |
| A5 | `README.md` current-release line updated: `**Current release: vX.Y.Z (DATE).**` | `readme: updated` |
| A6 | `docs/plans/README.md` backlog refactor: close shipped items | `backlog: refactored` |
| A7 | No B/BL/F tracker IDs leaked into user-facing docs — grep: `grep -n "B[0-9]\+\|BL[0-9]\+\|F[0-9]\+" README.md` (`CHANGELOG.md` is reference material where tracker IDs are expected, see Documentation Rules) | `id-check: clean` |
| A8 | No local-env leaks — whole-tree check `make check-leaks` (`scripts/check-no-local-leaks.sh`, already run by `make lint` and the release smoke script) clean, plus the complementary last-commit grep for hostname, private IP ranges, personal email in `git diff HEAD~1` | `leak-check: clean` |
| A9 | `node --check internal/server/web/app.js` passes | `node-check: ok` |
| A10 | `make build` clean (NOT `go build` — runs `make sync-docs` first so embedded PWA docs match binary) | `make-build: ok` |
| A11 | CI runner check after push: `gh run list --limit 20` — every failure investigated; security failures escalated to operator rather than deleted | `ci: clean` or `ci: <runID> fixed` |
| A12 | `make lint` clean (`golangci-lint run ./...` — the exact invocation CI's required `test + lint` check runs; `go test` alone does not catch errcheck/staticcheck-class issues) | `lint: clean` or `lint: <N> findings fixed` |

---

### Section B — Conditional (fire when the trigger matches this commit)

Write `N/A` for every row whose trigger did not fire.

| # | Trigger condition | Check | Required token |
|---|---|---|---|
| B1 | New or changed endpoint contract (status code, response shape, route name) | `docs/testing-tracker.md` new section added | `tracker: <section name>` |
| B2 | New user-facing string added to PWA | Locales × 5 updated (en/de/es/fr/ja) | `locales: <key-name>, …` |
| B3 | New high-visibility locale key (nav, action, settings, operator-visible chip) | `TestLocales_CommonNavKeysPresent` `mustHave` slice updated | `locale-guard: added <key-name>` |
| B4 | Any operator-visible PWA change (layout, behavior, API contract, affordance) | `datawatch-app` issue filed or commented | `mobile-parity: datawatch-app#<N>` |
| B5 | Internal bug found and fixed | B-number row in `docs/plans/README.md` | `plans: B<N>` |
| B6 | New or changed config field | Config-parity verified (YAML + REST + MCP + CLI + comm + PWA) | `config-parity: verified` |
| B7 | New feature | Monitoring/observability wired: SystemStats + `/api/<sub>/stats` + MCP tool + Monitor card + Prometheus | `observability: added` |
| B8 | New feature with operator-facing config or workflow | Feature docs updated: all 5 access-method rows (YAML/CLI/WebUI/REST/comm) | `access-docs: added` |
| B9 | Any sprint | Reuse-and-Expand audit: CHANGELOG entry "Reuse audit — what existing primitive does this extend?" | `reuse-audit: <primitive or N/A>` |
| B10 | New session/PRD/agent/comm-channel/plugin path | Skills-awareness check: does this need a skill hook? | `skills-hook: <section or N/A>` |
| B11 | New entity type created by smoke | `add_cleanup` in smoke extended for new kind | `smoke-cleanup: extended for <kind>` |
| B12 | New operator-facing endpoint or behaviour | `scripts/release-smoke.sh` new section added | `smoke-extended: <section name>` |
| B13 | Multi-step or multi-day project (3+ sprints) | Live project cookbook task updated | `cookbook: updated` |
| B14 | Security scanner finding patched (ZAP, gosec, govulncheck, CVE) | Security downstream review done: call sites mapped, end-to-end tested | `sec-downstream: reviewed` |
| B15 | New messaging or LLM backend | Secrets-Store Rule applied: credential fields use `${secret:...}` | `secrets-store: applied` |
| B16 | New audit-event-emitting code path | JSON-lines round-trip test + CEF format + escape test added | `audit-tests: added` |
| B17 | New Go module dependency added | Dep noted in CHANGELOG; dependency age rule verified (security patches exempt); `go mod tidy` run | `deps: <module@version>` |
| B18 | New `case "..."` block added to `internal/server/autonomous.go` (or new autonomous handler) | Federation-Parity Rule: write/run cases have `fedCap` guard; read cases have `CapAutonomousRead` | `fed-parity: verified` |
| B19 | Flaky-test (deflake) round closed: before/after evidence collected | Evidence lives in the round's report under `docs/plans/reports/` (round five: `docs/plans/reports/deflake-round-five-findings.md`) with the iteration-300 under-load runs before **and** after, a regression test that fails before and passes after, and raw output in a gitignored scratch dir. Never a tracked result file at the repository root — `tests/ci/repo_root_files_test.go` fails any unknown root file. No B/BL/F ids in the report or the CHANGELOG entry describing it (A7 applies) | `deflake: reported + regressed` |

---

### Section C — Release testing cadence

**Full smoke** (`bash scripts/release-smoke.sh`) — required for:
- Every **minor** (X.Y.0) or **major** (X.0.0) release
- The **first patch** in a minor that introduces a new feature

**Targeted smoke** (`SMOKE_ONLY=<sections>`) — acceptable for:
- Subsequent patches in the same minor that fix bugs or update docs only (no new feature)

**Skip** — acceptable only when no daemon was changed (docs-only commit, no binary bump).

Pre-release scans required for every GH release (patch, minor, or major):

| # | Check | Required token |
|---|---|---|
| C1 | Pre-release dependency audit: `go list -m -u all 2>/dev/null \| grep '\['` — outdated deps reviewed; no non-security dep upgraded that was released < 72h ago | `dep-audit: clean` or `dep-audit: upgraded <module@ver>` |
| C2 | Pre-release gosec scan: `~/go/bin/gosec -exclude="$(grep -v '^#' .gosec-exclude \| tr '\n' ',')' -fmt text -quiet ./...` — HIGH findings reviewed | `gosec: clean` or `gosec: <N> findings reviewed` |
| C3 | Smoke run (per cadence above) on an isolated sandbox daemon (never production) — record exact Summary line counts | `smoke: <N> sections, <P> passed, <S> skipped, 0 failed` OR `smoke: SMOKE_ONLY=<sections> ok` OR `smoke: skipped (docs-only)` |

---

### Section D — GH releases only (user says "release" or "gh release")

Patch releases: `make build` already done in A10 — no cross-compile needed. Do NOT attach binary assets to GH release page for patches.

Minor/major releases only:

| # | Check | Required token |
|---|---|---|
| D1 | `make cross` — all 5 binary assets built and attached to GH release | `make-cross: ok` |
| D2 | Container maintenance audit: per-image rebuild decision made; Helm `Chart.yaml` `version` + `appVersion` bumped if chart changed; every `docker/dockerfiles/Dockerfile.*`'s exact-pinned `ARG GO_VERSION` is >= go.mod's `go` directive (`bash scripts/check-dockerfile-go-versions.sh` — also runs in CI on every push/PR and again in release.yaml before the container matrix, but verify it actually ran clean for this release); `## Container images` section in release notes | `containers: audited` |
| D3 | Asset retention cleanup: `bash scripts/delete-past-minor-assets.sh` run post-release | `asset-cleanup: ok` |

v9.0.0 (2026-10-09) shipped with `Dockerfile.agent-base`'s `GO_VERSION`
one minor-patch behind go.mod's `go` directive — `go mod download`
failed in that image's builder stage, and because every other agent-*
image builds FROM agent-base, 6 more images were silently skipped in
the same release run (`needs: build-base`). Not caught locally because
no local check existed for this; `scripts/check-dockerfile-go-versions.sh`
closes that gap and is wired into both `ci.yaml` and `release.yaml` now,
but D2 still calls for a human glance at the release run's container job
list — a script catching the version mismatch doesn't guarantee someone
looked at whether all N images in the matrix actually got pushed.

---

### Section E — Major releases only (X.0.0)

In addition to Sections A–D:

| # | Check |
|---|---|
| E1 | LLM alias refresh: `handleClaudeModels` `aliases` + `full_names` slices updated against current Anthropic model map |
| E2 | PAI compatibility audit: clone PAI mainline, verify parser accepts every manifest it ships |
| E3 | Full test suite: single-host Docker smoke + k8s smoke + cross-feature flows + UI smoke; results in `docs/testing.md` |

---

**How to write the `rules:` token (A1):** name every AGENT.md rule section that required an action this sprint. Example: `rules: Localization Rule, Testing Tracker Rule, Mobile-Parity Rule`. Omit rules that did not fire. "AGENT.md reviewed" is not a valid token — name the rules.

**Major release detail (Section E above):** the E3 full test suite includes:

1. **Single-host smoke** — `tests/integration/spawn_docker.sh` end-to-end (profile create → spawn → bootstrap → terminate → cleanup); bonus pass with `RUN_BOOTSTRAP=1` against a real worker image.
2. **Kubernetes smoke** — `tests/integration/spawn_k8s.sh` against a reachable kubectl context. Validates: Helm chart installs cleanly, parent reaches `/readyz`, child Pod spawns + bootstraps, audit events land, terminate cleanup leaves no orphaned Pods.
3. **Cross-feature flows** — at least one path exercising multiple newly-shipped pieces together. One real flow per sprint's worth of changes.
4. **UI smoke** — log in via web UI, walk Settings → Profiles → Agents cards, verify the new feature surfaces (settings, alerts, timeline).
5. **Config-channel parity audit** — for every new config knob, verify round-trip through YAML, REST `PUT/GET /api/config`, MCP `config_set`, comm `configure …`, and CLI flag (where one exists).

**Document each pass:** `docs/testing.md` gets a release-checkpoint section per major release with: what cluster (kind/k3d/real), chart version, observed behaviour, PASS/FAIL per feature. Failures block the release.

Use the real cluster when available (`kubectl config get-contexts`) — real networks surface bugs unit tests can't see.

## Monitoring & Observability Rule

Every new feature MUST include monitoring and observability support:

1. **Stats metrics** — add measurable fields to `SystemStats` in `internal/stats/collector.go`
   for any new subsystem (counts, sizes, status flags, durations). These appear automatically
   in the Monitor tab's real-time dashboard via the WS stats broadcast.

2. **API endpoint** — expose subsystem stats via a dedicated `GET /api/<subsystem>/stats`
   endpoint returning JSON. Add to `openapi.yaml`.

3. **MCP tool** — add a `<subsystem>_stats` MCP tool that returns the same data as the
   API endpoint, so IDE clients and automation can query it.

4. **Web UI card** — add a stats card to the Monitor tab in `renderStatsData()` showing
   key metrics (counts, status, sizes). Use the real-time WS data for live updates.

5. **Comm channel command** — if the subsystem has user-facing commands, ensure a
   `stats`/`status` variant is accessible from messaging channels.

6. **Prometheus metrics** — if the feature has numeric counters or gauges, add them to
   `internal/metrics/prometheus.go` and populate in the `SetOnCollect` callback.

This ensures every feature is observable from day one — no blind spots in production.

## User Input Tracking During Active Work

When the user sends additional messages while actively working:

1. **Immediately note the input** — add to task tracking or create a sub-task
2. **Do not ignore** — acknowledge and note when it will be handled
3. **Update the plan** — add user's input as a new item
4. **Design decisions** — ask the user before proceeding with choices

## BL274 Docs-as-MCP rules (closure 2026-05-08)

### Docs-as-MCP Currency Rule

Every curated howto under `docs/howto/` MUST carry a YAML front-matter
`exec_steps:` block whose every `tool:` references a registered MCP tool
(verified by `internal/mcp/server.go` `mcpSrv.AddTool(...)`). Drift =
silent breakage of `docs_apply` execute mode. The chunker hot-fix in
v6.18.1 caught one class of currency leak; this rule catches the other
(stale tool names that linger after an MCP rename).

**Enforced by:** `scripts/check-curated-howtos.sh` (wired into
`scripts/release-smoke.sh`). Failing the check blocks the release.

### Howto-Coverage Rule

Every `docs/howto/*.md` MUST be either (a) in the curated set with
hand-authored `exec_steps:` front-matter, or (b) explicitly listed in
the LLM-translation-only allowlist (`scripts/check-howto-coverage.sh`
`LLM_ONLY=()`). A howto with neither flag is invisible to `docs_apply`
and an operator trap — the docs viewer surfaces it but no MCP-call
sequence backs it.

**Enforced by:** `scripts/check-howto-coverage.sh` (wired into
`scripts/release-smoke.sh`). Failing the check blocks the release.

### Reuse-and-Expand Principle (v7.0.0; operator-filed 2026-05-09)

When adding a new feature, audit for existing primitives to reuse before
building new patterns. Specific surfaces to check:

- **Pipelines / DAG / session-chaining** (BL117 PRD-DAG, autonomous orchestrator) — anything with parallel + ordered work belongs here
- **Dispatcher** (`internal/inference.Dispatcher`) — anything that calls an LLM
- **Registry** (`internal/compute.Registry`, `internal/inference.Registry`) — anything that's a named definition with CRUD + persistence
- **Sessions** (`internal/session.Manager`) — anything that spawns an attachable process
- **Skills** (BL255) — anything that's a reusable task primitive
- **Settings cards** (PWA + locale × 5) — anything that's an operator-tunable knob

Build a NEW pattern only when the existing one is structurally wrong for
the use case. Configs gain new FIELDS in existing cards rather than new
cards (Council Mode adds `LLMRef` field, not a "Council LLM" card).

If a feature you're adding would replace OR deprecate an existing one,
**surface the deprecation to the operator BEFORE removing it**. List
what would change in the operator's day-to-day; let them decide cadence.

**Enforced by:** human review during planning. Audit-table row in every
sprint CHANGELOG: "Reuse audit — what existing primitive does this
extend?" Empty answer = filed as a backlog item for review.

### Plugin-Manifest Validation Rule

A plugin manifest MAY declare a `docs:` block. When present:
- `docs.files:` is REQUIRED (per BL274 Q9 — plugins are isolated, must opt in).
- Every listed file MUST exist relative to the plugin dir.
- `docs.howtos:` is optional; if present, every entry's `file:` must also exist.

Every manifest MUST also have a valid manifest v3 shape (mirrors
`Manifest.Validate` in `internal/plugins/plugins.go`):
- `kind:` absent/empty means `automation` (a v2.1 manifest, unchanged);
  when present it MUST be `automation` or `service` (case-insensitive).
- `kind: service` REQUIRES a `connection:` block whose `base_url:` is an
  absolute `http://` or `https://` URL.
- When `connection.auth:` is set, `auth.type:` (if given) MUST be
  `bearer` and `auth.token:` MUST be exactly one `${secret:NAME}`
  reference — never a literal credential (Secrets-Store Rule). Only the
  reference shape is checked; the secret is never looked up and the
  token is never printed.
- `lifecycle:` is ONLY allowed on `kind: service` manifests. Its
  `supported_modes:` MUST be non-empty, contain only `attach_only` /
  `managed`, and list no mode twice; `managed` REQUIRES
  `lifecycle.entry:`; `restart_policy:` MUST be `on-failure`, `always`
  or `never` (or empty); `stop_timeout_ms:` MUST be a non-negative
  integer.
- Unknown keys are ignored (forward compatible). The deprecated `mode:`
  field is ignored.
- Set `PLUGIN_MANIFEST_ROOTS` (colon-separated dirs) to scan exactly
  those dirs instead of `examples/plugins/` + `~/.datawatch/plugins/`;
  `internal/plugins` tests run the script this way against positive and
  negative fixtures in `internal/plugins/testdata/`, so a drift between
  the script and the Go validator fails `go test`.

**Enforced by:** `scripts/check-plugin-manifests.sh` (wired into
`scripts/release-smoke.sh`). Failing the check blocks the release.

## Live Project Cookbook Rule (operator-required, 2026-05-07)

For any **multi-step or multi-day project** (3+ sprints, multi-PR, large
plan delivery), keep a **live project cookbook** in the host's task list
so the bottom panel always renders permanent project status. The cookbook
is NOT a granular sub-task list — it's a one-line-per-aspect dashboard.

**Required entries (one task each, status reflects current state):**

- **🔄 active** — current sprint / phase with version + counters
  (e.g. `🔄 BL274 S3/5 v6.18.0 — cross-binaries building (19/22 howtos · 1840 tests · smoke ✓)`).
- **📋 next** — each upcoming sprint / phase, one task each.
- **📋 bug filed** — each open operator-filed bug, one task per BL###.
- Completed sprints auto-evict from the panel — that's correct behavior.

**Update cadence:** every time the active task's state changes (subject
edit), every time a sprint completes (mark complete + create next-sprint
task), every time the operator files a bug (new pending task).

**Why:** the operator can read project status without asking. Without the
live cookbook the bottom panel only shows whichever 1-3 micro-tasks are
in flight, which doesn't communicate where the project IS.

**Subject format:** `<emoji> <BL/feature> <sprint or scope> <version> — <one-line state with counters>`

**Propagation:** this rule is mirrored in `templates/session-CLAUDE.md` so
every datawatch-spawned claude-code session inherits it; opencode sessions
get the same via the parallel `templates/session-AGENTS.md` (TODO:
verify on next opencode-backend session).

## RTK Integration

When adding a new LLM backend:
1. Check [RTK support matrix](docs/plans/2026-03-30-rtk-integration.md) for compatibility
2. If RTK supports the backend, add hook configuration to the setup wizard
3. Test RTK integration with the new backend and update the support matrix
4. Document any RTK-specific configuration in the backend's docs

## Detection Pattern Governance

- **No hardcoded patterns** — all prompt, completion, rate-limit, and input-needed patterns
  must be in `config.DefaultDetection()` (config.go) and editable via Settings → Detection Filters.
- When adding a new LLM backend or pattern, add it to `DefaultDetection()` defaults, never to
  `manager.go` directly. Users can override patterns in their config.yaml or per-LLM detection config.
- **Exception: rate-limit (throttle) lines.** These are a built-in per-backend table in
  `internal/session/rate_limit_lines.go`, not a `DefaultDetection()` list, and
  `detection.rate_limit_patterns` ships unset (a deliberate decision, see
  `docs/operations.md`). A new phrase needs a recorded line in `testdata/rate_limit_lines/`
  and goes in that table for the backend that prints it; an operator list in config still
  replaces the table with flat-substring matching.

## Decision Making

When faced with a design or implementation decision where no existing rule in this file
covers how to proceed:

1. **Do not guess.** Ask the user for input before proceeding.
2. **After the user decides**, add the decision as a rule to the relevant section of this
   `AGENT.md` file so the same question never needs to be asked twice.
3. Examples of decisions that require asking:
   - Whether to auto-accept or require manual user interaction for prompts
   - Whether to add new dependencies vs. implement from scratch
   - UX choices that affect user workflow (e.g. modal vs. inline, disabled vs. hidden)
   - Architectural trade-offs with no clear winner

This rule itself was added because the agent auto-accepted claude consent prompts without
asking — the user wanted manual acceptance via tmux.

## Decision Interview Protocol (DIP)

**Operator-confirmed rule — 2026-05-17.**

When any implementation step requires an unresolved design decision (no existing rule covers it),
the agent MUST stop and run the DIP before writing any code or files:

1. **Context** — one paragraph: what decision is needed and why it matters now.
2. **Options** — a numbered list. Each option includes:
   - What it does
   - Trade-offs (cost, complexity, reversibility, parity impact)
3. **Recommendation** — the agent's pick + one-sentence rationale.
4. **Interview question** — one clear, specific question phrased as: *"Which option do you prefer?"*
   with a final option always being *"Let's chat about this instead."*
5. **Wait** for the operator's answer before proceeding.
6. **Queue beside the terminal** — the terminal protocol stays and the question queue is added beside it. An agent may use either. Answers given in the terminal are copied into the queue afterwards by the supervisor, with the operator's quotation, so the decision record is complete either way.

DIP applies to:
- Architectural choices (new subsystem design, API shape, data model)
- UX choices affecting operator workflow (modal vs inline, blocking vs async)
- Scope ambiguity (which surfaces to cover, what to defer)
- Any tradeoff where reasonable engineers would pick differently

DIP does NOT apply to:
- Bug fixes with a clear correct answer
- Changes fully specified by an existing backlog entry with complete acceptance criteria
- Cosmetic / formatting changes

After the operator decides, the agent records the decision as a rule in the relevant AGENT.md
section so the same question never needs to be asked again.

## External Issue Triage Rule

**Operator-confirmed rule — 2026-05-19.**

When reviewing GitHub issues filed by contributors who are **not** `dmz006`:

1. **Check Skills and Plugins first.** Before evaluating any feature request as a
   datawatch core code change, determine whether the request can be satisfied by:
   - A **Skill** (markdown package injected at session spawn — behavioral contracts,
     output schemas, workflow guides, topology descriptions)
   - A **Plugin** (shell executable hooking `pre_session_start`, `post_session_output`,
     `post_session_complete`, or `on_alert`)
   - A combination of Skills + Plugins + existing primitives (Automata, Pipeline,
     Channel Bridge, Memory, Federation, Routing)

2. **If Skills/Plugins can solve it:**
   - Reply to the issue with the implementation path: what Skill to write, what Plugin
     hook to use, how to wire them together with existing primitives.
   - Provide a concrete example (manifest snippet, plugin script outline, Automata config).
   - Close the issue with label `resolved-via-extension` once the operator confirms the
     approach works.

3. **If Skills/Plugins cannot solve it** (requires new daemon behavior, new API surface,
   new trigger types, new protocol support):
   - Evaluate whether the capability should be added to datawatch core.
   - If yes: label `roadmap`, assign to a sprint milestone, add to the v8.x planning doc.
   - If no: close with `wont-fix` + explanation of why it's out of scope.

**Why:** Skills and Plugins are the intended customization layer. Features that can
live there should live there — they ship faster, are polity-maintained, and don't add
daemon complexity. Core code additions are reserved for things the extension surface
genuinely cannot do.

---

## Error-Filing Rule

**Operator-confirmed rule — 2026-05-17. Scoped 2026-09-06.**

Internal bugs found during development, auditing, or testing are tracked in `docs/plans/README.md` via B-numbers — **not** GitHub issues. Do NOT file `gh issue create` for bugs you found and fixed yourself.

GitHub issues are reserved for two cases only:

1. **Incoming external reports** — a contributor who is not `dmz006` files or describes a bug. Respond with a GitHub issue so they have a trackable reference.
2. **Cross-project items** — anything requiring action in another repo (`dmz006/datawatch-app`, `dmz006/imap-mcp`, etc.). File in that repo, not here.

**If the fix is straightforward** (≤ 30 min, localized change):
- Fix immediately, record the B-number in `docs/plans/README.md`, reference it in the commit message.
- Do not open a GH issue.

**If the fix is complex** (requires design, spans multiple files):
- Create a plan file in `docs/plans/` and add a B-number row to `docs/plans/README.md`.
- Do not open a GH issue.

The per-sprint checklist row for `gh-issue` applies only to Mobile App Sync Rule cross-project items (datawatch-app). Remove the `gh-issue` token from the checklist for purely internal fixes.

## Mobile App Sync Rule (previously "Android App Sync Rule")

**Operator-confirmed rule — 2026-05-17. Extended to iOS 2026-05-27 (issue #107).**

When any PWA feature, UI element, setting, or user-facing behavior is added or changed
and it has NOT been filed as a datawatch-app issue for Android/Wear/Auto/iOS parity:

- File a `gh issue create` against `dmz006/datawatch-app` immediately.
- Title format: `[sync] <feature name> — <brief description>`
- Body: reference the daemon version, describe the PWA behavior, note any Wear/Auto/iOS implications.
- For iOS-specific concerns (APNs, Keychain, SwiftUI navigation), add an `[iOS]` tag to the issue title.
- This rule is in addition to the Mobile-Parity Rule (which triggers per new feature);
  the Mobile App Sync Rule triggers whenever *existing* features are updated in the PWA
  without a corresponding app issue being filed.

## Configuration Rules

- **Every config option must appear in the web UI Settings** under the General Configuration
  card (or the relevant section). If you add a new config field to `config.go`, you must also:
  1. Add it to the GET response in `handleGetConfig` (api.go)
  2. Add it to the PUT handler in `applyConfigPatch` (api.go)
  3. Add it to `GENERAL_CONFIG_FIELDS` in app.js so it's editable in Settings
  4. Add it to MCP
  5. Add it to all comms
  6. Add it to cli
- **Config fields should be grouped by function** in both `config.go` (struct comments) and
  the web UI (section headers in `GENERAL_CONFIG_FIELDS`).

## Feature Documentation: All Access Methods

**Every new feature with configuration or user-facing behavior MUST document ALL five access
methods.** Documentation that only shows YAML or API is incomplete. Users access datawatch
through different interfaces and each must be covered.

When documenting a feature in `docs/setup.md`, `docs/operations.md`, or any user-facing doc,
include a table like this:

```markdown
| Method | How |
|--------|-----|
| **YAML** | Edit `~/.datawatch/config.yaml` → `section:` (details) |
| **CLI** | `datawatch setup <feature>` or `datawatch <command>` |
| **Web UI** | Settings tab → Section → **Card Name** |
| **REST API** | `PUT /api/config` with `{"key": value}` or specific endpoint |
| **Comm channel** | `configure key=value` or specific chat command |
```

The five methods are:
1. **YAML config** — the config file field name and section
2. **CLI** — the `datawatch` CLI command (setup wizard, subcommand, or flag)
3. **Web UI** — exact navigation path: which tab, which section, which card name
4. **REST API** — the endpoint, method, and example request body
5. **Comm channel** — the chat command (`configure`, `setup`, or feature-specific command)

If a method does not apply (e.g. no CLI command exists for a feature), explicitly state "N/A"
or omit that row — but the default expectation is that all five are supported.

**For monitoring/stats features**, also include a "Where to see" table:

```markdown
| Location | What you see |
|----------|-------------|
| **Web UI** | Settings → Monitor → Card Name (details) |
| **REST API** | `GET /api/stats` → field names |
| **Comm channel** | `stats` command output |
| **Prometheus** | `GET /metrics` → metric names |
```

This rule applies to:
- New features in `docs/setup.md`
- Feature sections in `docs/operations.md`
- New backend setup guides in `docs/messaging-backends.md` and `docs/llm-backends.md`
- Config additions in `docs/config-reference.yaml`

**Testing access methods**: Use `POST /api/test/message` to verify comm channel commands
work for any new feature before marking it complete.

---

## Work Tracking

When a request involves more than one distinct task or fix, you MUST:

1. **Before starting work**, output a plan summary as a checklist:
   ```
   ## Plan
   - [ ] Task 1 description
   - [ ] Task 2 description
   - [ ] Task 3 description
   ```

2. **As each task is completed**, re-display the checklist with updated status:
   ```
   ## Plan
   - [x] Task 1 description
   - [~] Task 2 description (in progress)
   - [ ] Task 3 description
   ```

3. Use these status markers:
   - `[ ]` — not started
   - `[~]` — in progress
   - `[x]` — completed

4. Always show the updated plan before beginning the next task so progress is visible.
5. For single-task requests this is not required — just do the work directly.

---

## E2E Test Infrastructure

The e2e test suite lives in `scripts/run-tests.sh` + `scripts/test-stories/TS-NNN.sh`.
Shared helpers are in `scripts/test-stories/lib.sh`. This section documents required
configuration, known skip categories, reusable patterns, and hard-won tuning from
past runs so future stories build from established learnings rather than rediscovering them.

### Sandbox configuration (`testdata/datawatch.yaml`)

Tests run against a sandboxed daemon started by `run-tests.sh`. The template config is
`testdata/datawatch.yaml`; the runner seds port/token/data-dir values before writing to
`$TEST_DATA/config.yaml`. Required configuration for the test suite to run without excess skips:

| Feature | Config field | Required value |
|---------|-------------|---------------|
| Session summarizer | `session.summarizer.enabled` + `session.summarizer.llm_ref` | `true` + `ollama-local-node` — missing causes TS-721/730 503 |
| Primary LLM backend | `llm.backends[ollama-local-node]` | `http://local-node:11434` — primary for decompose/summarize |
| Secondary LLM backend | `llm.backends[ollama-localhost]` | `http://localhost:11434` — qwen3:1.7b fallback |
| Vision backend | `vision.backend` + `vision.model` | `ollama`, `moondream:latest` on localhost:11434 |
| Webhook comms | `comms.webhook.url` | `127.0.0.1:19080` — must use sentinel `WEBHOOK_NOAUTH` for token field (see token sed rule below) |
| Ntfy comms | `comms.ntfy.server_url` | templated by run-tests.sh to local ntfy (port `$TEST_NTFY_PORT`) |
| Web search | `web_search.enabled`, `web_search.engine` | `true`, `bing`, provider `searxng` |
| Goose backend | `llm.backends[goose]` | binary at `~/.local/bin/goose` |
| OpenCode backend | `llm.backends[opencode]` | session-path decompose backend |

**Sandbox ports:** HTTP 18080, TLS 18443 (self-signed cert). Token: `dw-test-token-12345`.

**HTTPS only for tests:** Do NOT use the HTTP port (18080) for API calls. Go's `http.Client`
drops the `Authorization` header on 307 redirects to HTTPS. All tests must call
`https://127.0.0.1:18443` directly.

**CLI tests need HTTP:** The `datawatch` CLI binary cannot verify the self-signed sandbox TLS
cert. CLI tests must use `TEST_HTTP` (http://127.0.0.1:18080) with the generated
`$TEST_DATA/config.yaml` via `--config`. The `cli()` helper in lib.sh handles this.

**Webhook token sentinel:** `testdata/datawatch.yaml` uses `WEBHOOK_NOAUTH` as the webhook
token placeholder. `run-tests.sh` runs a targeted sed to clear it AFTER the blanket
`token: ""` replacement — so the blanket sed doesn't accidentally set webhook.token to
`TEST_TOKEN`, which would cause 401 on unauthenticated `POST /task` requests (TS-207).

### Infrastructure-floor skips (~15 skips, always expected)

These are NOT regressions. They reflect hardware/service limits of the dev environment.
Current baseline (2026-09-20): **666 passed, 0 failed, ~15 skipped**.

| Category | Stories | Reason |
|----------|---------|--------|
| External services | TS-057, TS-094 | 1Password op CLI, Signal not configured |
| Tailscale | TS-226, TS-298, TS-321 | Requires Tailscale sidecar |
| Vision/VRAM | TS-667, TS-668, TS-670 | moondream crashes under concurrent load; skip on 500/502 |
| GPU observer | TS-722 | Compute node `datawatch-ollama` unreachable (503) |
| Transient LLM | TS-534, TS-695, TS-723–725, TS-754, TS-281, TS-710 | Ollama load-dependent; pass when Ollama not under load |

Any skip count > ~15 on a clean sandbox is a regression worth investigating.

### LLM parallelism rule

Tests tagged `conflict:llm` must NOT run concurrently — parallel execution exhausts
Ollama capacity and causes transient skips for downstream LLM tests.

`run-tests.sh` enforces this: `is_parallel_ok()` returns false when `conflict:llm` is
present, regardless of `parallel:ok`. Do NOT tag a story both `parallel:ok` and
`conflict:llm` — the conflict tag wins and the story runs serially after any outstanding
parallel jobs are drained.

Stories that spawn sessions with LLM backends, run decompose, or call council must use
`conflict:llm`.

### Parallelism mechanics

- `parallel:ok` tagged stories run in a named-pipe semaphore worker pool.
- Non-`parallel:ok` stories first drain all outstanding parallel jobs, then run serially.
- Worker count is auto-tuned by `suggest_workers()` based on nproc; override with `--workers=N`.
- Use `--serial` / `--no-parallel` to force full serial execution (useful for debugging
  or when Ollama is known to be under heavy load from other work).

### Sequential story `return` vs `exit` rule

Stories run serially are **sourced** into the main harness shell (not subshells). Using
`exit 0` inside a sourced serial story exits the entire harness, silently dropping all
remaining tests. Always use `return 0` (or `return`) to bail from a serial story. This
burned runs 2–3 where TS-754/775 used `exit 0` and killed TS-776–778.

Stories run in parallel (via `launch_parallel`) run in a subshell — `exit` is safe there
and the EXIT trap ensures the result file is written and the semaphore slot is released.

### Python bool JSON bug

When using `python3 -c "import json,sys; print(...)"` to extract values and then PUT
them back, Python outputs `True`/`False` (uppercase) which is invalid JSON. The server
silently ignores invalid JSON booleans, leaving the field at its previous value and
causing subsequent tests that depend on the restored value to fail.

**Fix:** Always normalize Python bool output to lowercase before using in a JSON body:
```bash
orig=$(api GET /api/config | python3 -c "import json,sys;print(json.load(sys.stdin).get('feature',{}).get('enabled','false'))" | tr '[:upper:]' '[:lower:]')
# ... test ...
api PUT /api/config "{\"feature.enabled\":$orig}" >/dev/null
```
This bit TS-732 (goose.enabled restore → broke TS-774) and TS-736 (web_search.enabled
restore → broke TS-750/751/752).

### Vision test timeouts

moondream under concurrent test load takes 60–120s per request. Default curl `--max-time`
of 30s is too short. Override for vision calls:
```bash
curl "${curl_args[@]}" --max-time 120 ...
```
TS-667/670 use this; TS-668 needs `sleep 60` (not 4s or 20s) after requesting the vision
describe so the model has time to respond.

### LLM inference timeouts

The `/api/assist` endpoint and LLM-enable pretests run full inference round-trips. Under
parallel suite load these take 60–120s. Use `--max-time 120` for those curl calls (TS-354,
TS-377). Default 30s causes HTTP 000 (timeout before connect is released).

### TS-695 verifier timeout

TS-695 runs a full Automata PRD on `datawatch-ollama` (qwen3:8b, 128GB GPU node) with
parallel tasks. Poll timeout: **1800s** (30 min). With `qwen3:1.7b` on localhost the
prior 480s/720s budgets were not enough — model takes 60–120s per story, execution adds
more. If TS-695 still times out: check whether both Ollama nodes are alive first
(`GET /api/backends`), then consider whether the model has changed.

For decomposition: use `qwen3:8b` on `local-node` (128GB GPU, faster) not `qwen3:1.7b`
on localhost. The TS-695 story spec should reference `ollama-local-node` for the
decompose backend.

### TS-723/724/725 sequencing dependency

TS-723/724/725 assert presence of fields on a PRD that has already run tasks
(`session_id`, `pre_task_sha`, `memory_report`). They must run AFTER TS-754 (which
creates the PRD with tasks). Remove `parallel:ok` from TS-723–725 so they drain after
TS-754. If no completed PRD exists in the sandbox, they skip — this is expected on a
fresh sandbox.

### Playwright / PWA test resilience

Chromium navigation is subject to transient failures unrelated to test logic:

- `ERR_CERT_VERIFIER_CHANGED` — Chrome refreshed its cert store mid-navigation
- `ERR_NETWORK_CHANGED`, `ERR_CONNECTION_RESET` — transient OS network event
- "Cannot find context with specified id" from `page.$()` — browser context reset during post-reload frame transition

The `run_pwa_story()` helper in `lib.sh` retries once on these errors. `page.$()`
calls must use `.catch(() => null)` consistent with the `waitForSelector`/`page.evaluate`
guards elsewhere.

These errors are NOT real failures. Do not convert them to `ko()`.

### K8s test prerequisites (TS-172/174/176)

K8s tests require a `kind` cluster named `testing` with the `datawatch-e2e` image loaded.
`run-tests.sh` calls `prepare_k8s_image()` before the daemon starts:
1. Checks for `kind` cluster `testing` — skips if absent (TS-172/174/176 then skip)
2. Builds `harbor.dmzs.com/library/datawatch-e2e:latest` from `Dockerfile.dev` if not in local Docker
3. Loads into `testing` cluster via `kind load docker-image`

**Critical:** K8s pods must use `imagePullPolicy: IfNotPresent` (not `Always`). The
`:latest` tag makes kubectl default to `Always`, causing `ErrImagePull` when
`harbor.dmzs.com` is unreachable even after `kind load`. Set it explicitly in every
test pod spec.

### Plans folder hygiene: link-aware tidy (TS-557 / smoke check)

`docs/plans/` tidying is **link-aware**, driven by `scripts/tidy-plans.sh`
(plan-side logic in `scripts/plans_links.py`, registry logic in
`scripts/plans_registry_hygiene.py`; python3, standard library only; idempotent).

**Link-aware keep rule:** a dated plan (`YYYY-MM-DD-*.md`) stays in `docs/plans/` as
long as anything still references it — an open (unclosed) registry row in
`docs/plans/README.md`, any file under `scripts/`, a root rules file (AGENT.md,
CLAUDE.md, CONTEXT.md, CONTRIBUTING.md, DATAWATCH-CONTEXT.md, README.md,
SECURITY.md), or any doc under `docs/` outside `docs/plans/`. Only plans that are
past the age cutoff (`--days`, default 7), carry **no** such references, and have a
closed registry row move to `docs/plans/historical-plans/`. A row is closed when its
text carries a completion marker (done / shipped / completed / merged / cancelled /
landed) not vetoed by a negation ("not done", "not started"); anything else is
open and keeps its plan in place.

**Link rewriting on move:** when a plan is archived, every relative and absolute
link pointing at it — markdown link targets and path mentions alike, in the
registry rows and elsewhere — is rewritten in place to the new location, so
references never dangle.

**Broken-link check:** `scripts/check-plans-links.sh` scans the same reference
surfaces (scripts/, root rules files, docs/, excluding test-fixture heredocs)
and prints only the count of references into `docs/plans/` whose target no
longer resolves. Exits 0 with a count of 0 when every target resolves;
non-zero when any target is missing. Broken targets are never listed —
counts only. `--quiet` keeps it silent when the count is zero.

**Registry hygiene** runs on every tidy (skippable with `--no-hygiene`):
duplicate sections are removed (first occurrence wins, later bodies folded in),
all-closed tables merge into one, duplicate rows are deduped (first occurrence
kept), verbose closed status cells are trimmed to one line, and — with
`--status-file PATH` (an Automaton list export, read as-is, no daemon, no gh)
— stale draft/not-started rows are corrected from the export.

**Counts-only output:** every command reports counts (plans kept, plans
archived, links rewritten, hygiene deltas) — never a list of files.

**Usage / release gate:**
```bash
bash scripts/tidy-plans.sh          # do the moves + registry hygiene
bash scripts/tidy-plans.sh --dry-run   # counts only, change nothing
bash scripts/tidy-plans.sh --check     # counts only, exit 1 if anything would move
```
`scripts/release-smoke.sh` runs `tidy-plans.sh --check` first and **aborts the
release** if the folder needs tidying (TS-557 verifies this); run
`scripts/tidy-plans.sh` (no flags) to do the moves, then commit before re-running
smoke. Check after any sprint that creates plan files.

### Config state isolation between tests

Tests that PUT config changes (enabling/disabling features, changing values) MUST save
and restore the original value. Failure to restore leaves the sandbox in a modified state
that causes subsequent tests in the same run to fail, even if the modifying test passes.

Pattern:
```bash
orig=$(api GET /api/config | python3 -c "..." | tr '[:upper:]' '[:lower:]')
# test work here
api PUT /api/config "{\"key\":$orig}" >/dev/null
```

Tests that race on the same config key (e.g. `goose.enabled`) must NOT both have
`parallel:ok` — one of them must be serialized (TS-732 vs TS-774 raced on `goose.enabled`;
removing `parallel:ok` from TS-732 fixed it).

### Channel server pattern (reusable)

When a test needs a live MCP channel server, use `start_channel_server` / `stop_channel_server`
from `lib.sh`. These helpers encapsulate the FIFO+tail stdin-keepalive pattern.

```bash
ensure_test_session || return
start_channel_server || return   # sets _CHAN_PID, _CHAN_TAIL_PID, _CHAN_PIPE; polls channel_ready
# ... test code using api POST /api/channel/send ...
stop_channel_server
```

**Why FIFO+tail:** `datawatch-channel` exits when stdin gets EOF (MCP stdio goroutine
calls `stop()`). Opening a FIFO for writing with `exec 8>"$pipe"` BLOCKS until a reader
exists. `tail -f /dev/null >"$pipe" &` holds the write end open in a killable background
process; killing the tail PID delivers EOF cleanly. Using `exec 8<>"$pipe"` (O_RDWR)
avoids the blocking but leaks fd 8 into the child — killing the parent fd doesn't deliver
EOF to the child.

**Environment variables for `datawatch-channel`:**
- `DATAWATCH_API_URL=https://127.0.0.1:$TEST_TLS_PORT` — must be HTTPS directly (HTTP redirects drop auth header)
- `DATAWATCH_TOKEN=$TEST_TOKEN`
- `DATAWATCH_CHANNEL_PORT=0` — auto-selects a free port
- `CLAUDE_SESSION_ID=$SESSION_ID` — NOT `DATAWATCH_SESSION_ID` (wrong var does nothing)

**Registration detection:** poll `GET /api/sessions/$SESSION_ID` until `channel_ready: true`
(`omitempty` — only present when set). The daemon learns the auto-assigned port from
`POST /api/channel/ready` sent by the channel binary at startup.

### Scan guardrail pattern (reusable)

When a test needs to trigger secrets-scan or sast-scan guardrails, use
`create_secrets_scan_session` / `cleanup_scan_session` from `lib.sh`. Guardrails are
pure-regex (no LLM required) — they work on any sandbox regardless of Ollama state.

```bash
create_secrets_scan_session || return   # temp dir + .env with fake AWS key → sets SCAN_SESSION_ID
api POST "/api/sessions/$SCAN_SESSION_ID/guardrail" '{"scan":"secrets-scan"}' >/dev/null
# ... test approval/telemetry flow ...
cleanup_scan_session
```

Fake AWS key that triggers secrets-scan: `AKIAIOSFODNN7EXAMPLE12345678901234` in `.env`.
Python `eval("1+1")` in a `.py` file triggers sast-scan. Both produce `SeverityCritical`
→ `block` verdict.

**Multi-block test (TS-739):** approving one block when a second active block remains keeps
`session_unblocked=false`. The second block must also be approved before the session
unblocks. Test both conditions explicitly.

### Multiple LLM backends

| Backend name | URL | Primary use |
|---|---|---|
| `ollama-local-node` | http://local-node:11434 | Primary: decompose, summarize, large model (qwen3:8b) |
| `ollama-localhost` | http://localhost:11434 | Secondary: qwen3:1.7b fallback, moondream vision |

Moondream vision runs on `ollama-localhost`. When both are under load, LLM-dependent
tests skip — this is expected and within the infrastructure floor.

Tests asserting LLM backend names in API responses should accept either backend as
valid rather than hard-coding one name, unless the test specifically validates which
backend was used.

---

*These guardrails apply when Claude operates on this repository. They do not restrict what
users can instruct datawatch sessions to do within their own project directories.*

## Memory & Intelligence

This project has datawatch episodic memory enabled. Use it proactively.

### Before starting work

- Use `memory_recall` to check if similar work has been done
- Use `kg_query` to understand relationships (people, projects, tools)
- Use `research_sessions` for deep cross-session research

### During work

- Use `memory_remember` to save key decisions and patterns
- Use `kg_add` to record relationships
- Memory commands also work in OpenWebUI chat sessions

### Available MCP tools

| Tool | Purpose |
|------|---------|
| `memory_recall` | Semantic search across project memories |
| `memory_remember` | Save decisions, patterns, important context |
| `kg_query` | Entity relationship queries |
| `kg_add` | Record new relationships |
| `research_sessions` | Deep cross-session research |
| `copy_response` | Last LLM response from any session |
| `get_prompt` | Last user prompt from any session |

### When asked about project history

Always check memory first with `memory_recall` before answering from training data.

## Loading DATAWATCH-CONTEXT.md Context

**For sessions launched by the datawatch daemon:**

Every claude-code/aider/opencode session launched from the daemon will:
1. Have `DATAWATCH-CONTEXT.md` in the project root (the comprehensive context for how datawatch is built, developed and maintained, and what it does). The planner is given the file when `autonomous.context_file` is set to it; with that setting empty the default injected file is `CONTEXT.md`
2. Automatically query memory for recent changes at session start
3. Have full MCP access to memory tools listed above

**For manual sessions:**

When starting work manually:
```bash
# Read the comprehensive context file
cat DATAWATCH-CONTEXT.md

# Query memory
memory_recall "recent work this codebase"

# Start your session knowing the context
```

**Content of DATAWATCH-CONTEXT.md:**
- Project identity (what is datawatch, platforms, architecture)
- This file (AGENT.md) with specific line references for guardrails
- Build, test, and release procedures
- Known patterns and gotchas to avoid
- Directory structure and key files