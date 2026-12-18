---
docs:
  index: true
  topics: [retry, autonomous, automata, guardrails]
exec_params:
  - {name: automaton_id, required: true, description: "Automaton ID to inspect current retry-policy settings for"}
exec_steps:
  - tool: retry_profile_list
    description: List all named retry profiles
    args: {}
  - tool: autonomous_prd_get
    description: Retrieve the Automaton's current retry-policy fields (retry_profile, retry_policy, retry_ceiling_total, content_auto_fix_enabled, auto_fix_skip_approval)
    args: {id: "{{params.automaton_id}}"}
---
# How-to: Retry Policy

Datawatch classifies every PRD-lifecycle failure by category and
applies a bounded, configurable retry policy per category, instead of
treating every failure identically.

## Why this exists

A guardrail or verifier call can fail two very different ways:

- **The mechanism itself failed** — a session timed out, crashed, or
  returned garbage. No real judgment ever ran. Retrying is usually the
  right move.
- **The mechanism ran and found a real problem** — a verifier or
  guardrail actually judged the work and found it lacking. That's
  working as designed, not a malfunction.

Before this, both cases produced an identical block outcome and
required the same manual operator intervention. Now they're
classified and handled differently.

## The four categories

| Category | Meaning |
|---|---|
| `infra` | The judging/executing mechanism itself never completed its job (session timeout/crash, an LLM call that failed before producing output, a stalled worker). Retrying the identical call against a healthy session would likely produce a different outcome. A response that was written but cannot be parsed as JSON is the terminal `invalid-response` class, not `infra`; the exceptions are a plan that parses but has a field the planner can fix and a reply that is not valid JSON, which both take the `decompose-parse` content retry described below, the second ending as `invalid-response` once that retry is spent. |
| `content` | The mechanism ran to completion and produced a real judgment — the work itself was found deficient. |
| `scope` | The spec itself violates a structural constraint before any worker/judge acts on content. Retrying the identical spec unchanged reproduces the identical violation. |
| `policy` | An operator-configured gate (e.g. a quality-gate regression) deliberately intervened by design. |

There is one more category that appears on planning-failure records but never on a retry budget: **`invalid-response`** — the mechanism produced a response that the daemon could not use, and re-running it the same way would only reproduce it. A decompose whose *output* is too large to parse, is empty, or makes the parser panic is recorded with source `decompose-parse` and category `invalid-response`: terminal, `retryable: false`, outside the `infra` budget, with no retry. A reply that is not valid JSON takes one content retry first (see below) and is recorded the same way only once that retry is spent. The contrast that matters for decompose: a decompose **LLM call** that fails before producing output is source `decompose-llm`, category `infra`, and takes the ordinary infra-retry path — the session died, so a healthy one may do better; but a decompose that **wrote a plan the daemon cannot parse** is a written verdict, and the PRD rolls back to `draft` with the raw output kept for inspection (see [decompose-async.md](decompose-async.md) "When the decompose output cannot be parsed").

## Default behavior

- `infra`: retried automatically, up to 4 times by default. The first
  2 retries keep your exact configured backend/model; retries beyond
  that fall back to the global default (your config may have been
  what was wrong).
- `content`: auto-corrective retry is enabled by default — a
  content-category block feeds its own findings back as a hint and
  retries, the same way task verification already does. Falls back to
  `auto_fix_retries` when no explicit budget is set.
- `scope`: no auto-retry by default (0) — an unchanged structurally
  invalid spec reproduces the identical violation.
- `policy`: same fallback as `content`.
- A **ceiling** caps total retries across every category for one
  PRD's whole lifecycle — default **5**. If a normal PRD fails more
  than that, the spec probably needs updating, or datawatch itself has
  a bug — not something one more retry fixes. Work that genuinely
  needs many iterations (e.g. a CVE test-and-fix PRD) should raise its
  own ceiling explicitly.

## Priority resolution

Same shape as guardrail resolution ([guardrail-library.md](guardrail-library.md)):

1. **Explicit per-Automaton override** (`retry_policy` set directly on
   the Automaton)
2. **Named retry profile** assigned to the Automaton (`retry_profile`)
3. **Global config** (`autonomous.retry_policy`)

## What happens on a retry

- **`infra`**: the exact same guardrail/verifier call is retried, with
  no changes — see "Default behavior" above for how many times and
  with which backend/model. A task verification that fails through a
  fault of the verifier is retried on its own, without the worker: see
  [infrastructure-retry.md](infrastructure-retry.md#when-the-verifier-is-at-fault).
- **`content`, at task or story level**: the block's own findings
  (`GuardrailVerdict.Issues`) are fed back as a hint, and the existing
  unit (task or story) is respawned with that hint — the same
  mechanism task verification already uses for `RetryHint`, not a new
  one.
- **`content`, at PRD-completion level** (e.g. `rules-review`, the
  deterministic project-rules check): there's no single task to
  respawn, so a new story + task are synthesized and appended **to
  the same Automaton** — never a new one — with a spec built directly
  from the verdict's findings. When `auto_fix_skip_approval` is true
  (the default), this synthesized work bypasses per-story approval
  entirely and runs unattended; when false, it enters
  `awaiting_approval` exactly like normal decompose output. Once it
  completes, the PRD-completion check re-fires automatically.
- **`infra`/`scope`, during decompose itself** (the planning LLM call
  failing — source `decompose-llm`, category `infra` — or a tooled plan
  skipping a required verification script): the SAME retry budget and
  categories apply here too — decompose is not a separate mechanism. The
  failed attempt's own error text is fed into the next attempt's prompt
  ("Your previous attempt failed: ..."), the same single-use-hint
  lifecycle a task's `RetryHint` already uses. The Automaton stays
  visibly `planning` while this happens. A decompose output that **does**
  come back but cannot be used is different: it is never an infra retry,
  because the model wrote the plan and the daemon simply cannot use it.
  An output that is over the size bound, is empty or makes the parser
  panic is source `decompose-parse`, category `invalid-response` —
  terminal, no retry. A reply that is not valid JSON takes the content
  retry described below. Only a genuinely exhausted
  decompose attempt rolls it back to `draft` for an operator to
  revise. `scope`'s default budget of 0 means a verification-script
  violation still fails on the first attempt by default — an
  unchanged spec reproduces the identical violation, so retrying it
  automatically wouldn't help. A plan that is valid JSON but has a field
  the planner can fix (for example a `verification` value that is a
  number, a boolean, an array or a malformed object) is the content side
  of decompose: it is a `content`-category retry (rule `decompose-parse`)
  that spends the content budget — one retry at the default
  configuration — and the parse error naming the offending field and
  task is the hint carried back to the planner on the next attempt. It
  is never an infra retry. A reply that is not valid JSON takes the same
  content retry: it is retried once within the content budget (one retry
  at the default configuration), and the retry prompt carries the failure
  and what is needed (one valid JSON object of the shape the prompt names,
  with nothing before or after it) back to the planner. When that budget
  is spent the Automaton fails with category `invalid-response`, source
  `decompose-parse`, not retryable, rolled back to `draft`. An empty
  reply, a reply over the size bound and a parser panic stay the terminal
  `invalid-response` class and take no retry, and a re-attached planner
  ingest is not retried. There is no
  judgment-verdict auto-fix at this stage (no judgment verdict exists
  there); the content behavior in decompose is the parse retry alone.

## Memory ceiling failures

An attempt that is stopped for passing its memory ceiling is retried like any other failure. If the next attempt is also stopped for it, the Automaton task is not retried a third time: it moves to review with the reason "the process used more memory than the limit", and an alert is raised. Raise the ceiling (or set `memory_limit` for the project or task kind), then resume the task. See [Memory ceiling](../operations.md#memory-ceiling).

## When a retry budget is finally exhausted

A failure that genuinely never gets fixed — not one that self-heals
on a later retry — writes a `Learning` entry recording the category
and the detail of what kept failing. Retrieve these the same way you'd
retrieve any other learning:

```
autonomous_learnings id=<automaton-id>
memory_learnings
```

A transient failure that succeeds on a later retry writes nothing —
only genuine exhaustion is recorded, so this stays a signal, not noise.

## Managing retry profiles

A retry profile is a named, reusable policy — not just budget numbers,
but behavior: the ceiling, the infra escalation threshold, whether
content auto-fix is enabled, and whether synthesized corrective work
skips approval.

### CLI

```sh
# List profiles.
datawatch retry profile list

# Create.
datawatch retry profile create --name cve-work \
  --description "many iterations expected" \
  --budgets "infra=10,content=10" --ceiling-total 30

# Get one profile.
datawatch retry profile get <id>

# Update a profile.
datawatch retry profile update <id> --budgets "infra=5" --ceiling-total 20

# Delete a profile.
datawatch retry profile delete <id>

# Assign a profile (or explicit overrides) to an Automaton.
datawatch retry automaton set <automaton-id> --profile cve-work
datawatch retry automaton set <automaton-id> \
  --policy "infra=4,content=1" --ceiling-total 10 \
  --content-auto-fix=true --auto-fix-skip-approval=true
```

### REST

```sh
BASE=https://localhost:8443

# List profiles.
curl -sk $BASE/api/autonomous/retry_profiles

# Create.
curl -sk -X POST -H "Content-Type: application/json" \
  -d '{"name":"cve-work","description":"many iterations expected","budgets":{"infra":10,"content":10},"ceiling_total":30}' \
  $BASE/api/autonomous/retry_profiles

# Get / Update / Delete.
curl -sk $BASE/api/autonomous/retry_profiles/<id>
curl -sk -X PUT -H "Content-Type: application/json" \
  -d '{"name":"cve-work","budgets":{"infra":5},"ceiling_total":20}' \
  $BASE/api/autonomous/retry_profiles/<id>
curl -sk -X DELETE $BASE/api/autonomous/retry_profiles/<id>
```

### MCP

```
retry_profile_list                 → list profiles
retry_profile_create               → create (name + budgets_json + ceiling_total + ...)
retry_profile_get                  → get one profile by id
retry_profile_update               → update name / budgets / ceiling / behavior
retry_profile_delete               → delete by id
per_automaton_retry_policy_set     → set per-Automaton override
```

### Comm channel

```
You: retry profile list
Bot: [{"id":"a1b2","name":"cve-work","budgets":{"infra":10,"content":10},"ceiling_total":30}]

You: retry profile create cve-work infra=10,content=10 ceiling=30
Bot: {"id":"a1b2","name":"cve-work","budgets":{"infra":10,"content":10},"ceiling_total":30}

You: retry profile get a1b2
Bot: {"id":"a1b2","name":"cve-work",...}

You: retry profile delete a1b2
Bot: deleted

You: retry automaton set <id> profile=cve-work policy=infra=4 ceiling=10
Bot: {"id":"<id>","retry_profile":"cve-work","retry_policy":{"infra":4},"retry_ceiling_total":10}
```

### PWA

Settings → **Automate** → **Retry Profiles** — lists all profiles with
their budgets; click **New Profile** to create, × to delete.

### YAML

Global defaults in `~/.datawatch/config.yaml`:

```yaml
autonomous:
  retry_policy:
    infra: 4
    scope: 0
  retry_ceiling_total: 5
  infra_retry_escalate_after: 2
  content_auto_fix_enabled: true
  auto_fix_skip_approval: true
```

Per-Automaton override stored in the Automaton record (set via any
surface above — see the CLI section for the explicit-vs-profile
precedence rule in practice).

## See also

- [guardrail-library.md](guardrail-library.md) — the sibling guardrail-resolution mechanism this mirrors
- [autonomous-planning.md](autonomous-planning.md) — Automaton lifecycle
- [failed-attempt-cost.md](failed-attempt-cost.md) — what a failed attempt costs, the first-attempt worker, resuming a retry and the attempt-cost settings
- [api/autonomous.md](../api/autonomous.md) — REST reference
