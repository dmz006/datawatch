---
docs:
  index: true
  topics: [llm, registry, compute, inference, v7]
exec_params:
  - name: name
    description: LLM name (e.g. my-ollama, claude-api, gpu-box)
    required: true
  - name: kind
    description: "LLM kind: ollama | openwebui | opencode | claude | claude-code | aider | goose | gemini | shell"
    required: true
  - name: model
    description: Model name (e.g. llama3.1:8b, claude-sonnet-5)
    required: false
    default: ""
exec_steps:
  - tool: llm_add
    description: Register the LLM in the registry
    args:
      name: "{{params.name}}"
      kind: "{{params.kind}}"
      model: "{{params.model}}"
    read_only: false
  - tool: llm_test
    description: Send a one-shot reachability probe through the new LLM
    args:
      name: "{{params.name}}"
    read_only: true
---
# How-to: LLM Registry (v7.0.0)

One registry. Every LLM — local inference engines, cloud APIs, and
coding-agent backends — defined by name, routed by the dispatcher.

## What it is

The LLM registry is the single source of truth for every language
model datawatch can reach. Each entry is a named definition:

```
name     — the identifier consumers use (sessions, Council, /api/ask, Automata)
kind     — the protocol adapter (ollama, openwebui, claude, claude-code, …)
models[] — per-node model assignments ({node, model} pairs)
compute_nodes — ordered failover list of Compute Node names
```

Before v7, every backend had its own config block (`cfg.ollama`,
`cfg.aider`, …) and separate mental model. In v7 they collapse here:
Settings → Compute → LLM Configuration.

> **Auto-registered LLMs**: The daemon automatically registers a `claude-code` entry (kind `claude-code`) at startup if the `claude` binary is on PATH. No manual `llm add` step is needed for Claude Code sessions. Other kinds (`ollama`, `claude`, `aider`, etc.) must be registered explicitly. Use `GET /api/llms` (plural) or `datawatch llm list` to see what is currently registered, including any auto-registered entries.

### LLM kinds

| Kind | Protocol | Compute nodes needed | Typical use |
|---|---|---|---|
| `ollama` | Ollama HTTP API | Yes | Local GPU / homelab inference |
| `openwebui` | OpenWebUI HTTP API | Yes | OpenWebUI front-end proxy |
| `opencode` | Ollama-compatible wrapper | Yes | opencode session backend |
| `claude` | Anthropic API (cloud) | No | Cloud inference, Council |
| `claude-code` | tmux session agent | No | AI coding assistant sessions |
| `opencode-acp` | tmux session agent | Optional | opencode ACP sessions |
| `opencode-prompt` | tmux session agent | Optional | opencode prompt sessions |
| `aider` | tmux session agent | Optional | aider coding assistant |
| `goose` | tmux session agent | Optional | goose coding assistant |
| `gemini` | tmux session agent | Optional | Gemini coding assistant |
| `shell` | tmux session / shell script | Optional | Custom shell automation |

**Inference kinds** (`ollama`, `openwebui`, `opencode`, `claude`) go
through the dispatcher for one-shot calls (Council debates, `/api/ask`,
agent spawning). **Session-backend kinds** (`claude-code`, `aider`,
`goose`, etc.) own a tmux session end-to-end; the registry holds their
binary path, model selection, and console preferences.

### EnabledModel — per-node model pairs

The `models[]` list on an LLM entry holds `{node, model}` pairs. Each
pair pins one model name to one Compute Node. The dispatcher consults
this list when routing a call: it picks the first reachable node that
has a matching pair. For SaaS kinds (`claude`, `gemini`) the `node`
field is empty — only `model` matters.

Example (multi-node Ollama):

```json
{
  "name": "my-ollama",
  "kind": "ollama",
  "compute_nodes": ["gpu-primary", "gpu-secondary"],
  "models": [
    {"node": "gpu-primary",   "model": "qwen3:32b"},
    {"node": "gpu-secondary", "model": "llama3.1:8b"}
  ]
}
```

If `gpu-primary` is unreachable, the dispatcher falls to
`gpu-secondary` and uses `llama3.1:8b` there.

### AutoAddModels

When `auto_add_models: true`, the daemon's model-refresh loop
automatically appends newly-discovered models from the LLM's Compute
Nodes to the `models[]` list. Useful for Ollama boxes where you
frequently `ollama pull` new models and want the registry to stay
current without manual edits.

### Back-compat: single Model field

Entries written by older versions (or via older REST clients) may have
a flat `model` string instead of `models[]`. The daemon expands it on
load: if `model` is non-empty and `models` is absent, it creates one
`{node, model}` pair per Compute Node (or one pair with no node for
SaaS kinds). REST `POST`/`PUT` handlers apply the same expansion.
Removing a model from the chat command, the command line or an agent tool also clears `model` when it names the removed model and no remaining `models` entry uses it, so the removal is not undone by this expansion.

## What migrated from v6

If you upgraded from v6, the daemon auto-created one registry entry per
populated backend block on first start. Auto-created entries are tagged
internally as `auto`. See [`v7-compute-migration.md`](v7-compute-migration.md)
for the full migration table and verification steps.

## Base requirements

- `datawatch start` — daemon up (v7.0.0).
- For `ollama` / `openwebui` / `opencode` kinds: at least one Compute
  Node registered. See [`compute-nodes.md`](compute-nodes.md).
- For `claude` kind: an Anthropic API key (literal or `${secret:name}`
  reference — see [`secrets-manager.md`](secrets-manager.md)).
- For session-backend kinds (`claude-code`, `aider`, …): the relevant
  binary on PATH on the Compute Node host.

## Setup

### Add a local inference LLM (Ollama)

```sh
# Register the Compute Node first (if not already present).
datawatch compute add gpu-box --url http://192.0.2.36:11434

# Add the LLM, pointing at that node.
datawatch llm add my-ollama \
  --kind ollama \
  --compute-nodes gpu-box \
  --model llama3.1:8b

# Verify reachability.
datawatch llm test my-ollama
```

(Example URL only; the real node URL lives in your operator config and is
not committed to this repository.)


### Add a cloud inference LLM (Anthropic)

```sh
# Store the API key in secrets (recommended over inline literal).
datawatch secrets set ANTHROPIC_KEY "sk-ant-..."

# Register the LLM — no compute-nodes for SaaS kinds.
datawatch llm add claude-api \
  --kind claude \
  --model claude-sonnet-5 \
  --api-key-ref '${secret:ANTHROPIC_KEY}'

datawatch llm test claude-api
```

### Add a coding-agent LLM (claude-code)

```sh
# claude-code has no compute nodes — it resolves against the local binary.
datawatch llm add claude-code \
  --kind claude-code

# Optionally specify a model list (presented to users in the session wizard).
datawatch llm models add claude-code --model claude-opus-4-5
datawatch llm models add claude-code --model claude-sonnet-5
```

## Set the billing mode of an LLM

Each LLM entry carries a `billing_mode` that says how it is paid for:

| Value | Meaning |
|---|---|
| `api` | Metered: each call is billed per token. |
| `allowance` | A flat plan allowance that resets on a schedule; calls draw on it. |
| `local` | Local inference on your own hardware, no per-call charge. |

Leave it empty and the daemon resolves it in this order: the entry's own
value, then the `usage.billing` profile for the entry's kind (`bundled_plan`
reads as `allowance`, `api_metered` as `api`, `free_local` as `local`), then the
kind default (`claude-code` is `allowance`; `ollama`, `openwebui` and `shell`
are `local`; everything else is `api`).

**Migration.** On upgrade the daemon writes the resolved value onto every entry
that has none, so nothing changes behavior: a cost report row reads the same
before and after. An entry that already has a value is never touched, and a
second load changes nothing. After it runs, each entry shows its mode in the
Settings page, `GET /api/llms`, `llm_list` and the YAML, and changing the
profile's `mode` no longer moves that entry. Details of the resolution are in
[What api, allowance and local mean](cost-report.md#what-api-allowance-and-local-mean).

```sh
datawatch llm add claude-api --kind claude --billing-mode api
datawatch llm update my-ollama --billing-mode local
# Omitting --billing-mode keeps the stored value.
datawatch config set llms.claude-api.billing_mode allowance
```

The same field is accepted by REST (`POST /api/llms`, `PUT /api/llms/{name}`,
`PUT /api/config` with `llms.<name>.billing_mode`), MCP (`llm_add`,
`llm_update`; read back with `llm_get` / `llm_list`), the comm channel
(`llm add|update <name> billing_mode=<mode>`, or `configure
llm.<name>.billing_mode=<mode>`), `config.yaml` and the Settings →
Compute → LLM edit form (**Billing mode**, in all five locales). Every path
refuses an unknown value with the same message naming the allowed values.

### Mixed totals are shown per unit

When one report row spans entries with different modes, for example a
`claude-code` entry on `allowance`, an `aider` entry on `api` and an `ollama`
entry on `local`, the cost report does not add them. The row reads `mixed`, has
no single money figure, and lists one total per unit: dollars for the `api`
entries, points for the `allowance` entries, and tokens and time only for the
`local` entries. The usage charts follow the same rule: cost over time draws one
chart per unit, each axis labelled with its unit, and the combined usage report
lists money per unit on its own line. See
[Dollars and points are never added together](cost-report.md#dollars-and-points-are-never-added-together).

### What the billing mode changes

The mode is read, not just stored. The entry's resolved value drives:

| Where | `api` | `allowance` | `local` |
|---|---|---|---|
| [Cost report](cost-report.md#dollars-and-points-are-never-added-together) | Figures in **dollars**; row reads `api_metered`. | Figures in **points** (and percent of the plan's price); row reads `bundled_plan`. | **Tokens and time only**; row reads `free_local`. |
| [Dollar budget](automata-capacity.md#per-llm-dollar-budget) | The budget compares dollars, as set. | Reads the budget as before. | **No budget applies**: a ceiling on the entry is kept but never read, and the LLM is left out of budget status. |
| [Burn guard](burn-guard.md#which-llms-it-guards) | Ignored, unless the entry has a dollar budget (`ceiling_usd` above 0). | Guarded, exactly as before. | Ignored, unless the entry has a dollar budget. |
| [Usage advice](usage-calculator.md#unit-labels-on-the-usage-page) (`unit_labels`; the web cards do not draw it yet) | Unit label `usage_unit_dollars`. | Unit label `usage_unit_points`. | No unit label (`none`). |

The cost report reads the entry's value **before** the `usage.billing`
profile's `mode`: set the entry and the profile's `mode` no longer matters for
that backend. The profile still supplies the rest (`monthly_price`, `plan`, the
reset, the allowance unit), so an `allowance` entry still needs a profile with a
`monthly_price` for the report to show points. See
[LLM billing mode](../operations.md#llm-billing-mode).

### The usage charts

The Automata page draws the combined usage report as four chart cards: cost over
time, tool usage, retries and failure categories, and the combined table. They
read the same resolved billing mode, so an `api` entry's spend is drawn in
dollars, an `allowance` entry's in points and a `local` entry's as tokens only.
The report is also available as `GET /api/cost/series`,
`GET /api/cost/tool-usage` and `GET /api/cost/failures`, `datawatch cost charts`,
the comm channel `cost charts` verb and the MCP `cost_charts` tool; see
[the chart cards](cost-report.md#the-chart-cards-on-the-automata-page).

### Parity

| Surface | Billing mode | Usage charts |
|---|---|---|
| **REST** | `billing_mode` on `POST /api/llms`, `PUT /api/llms/{name}` and `PUT /api/config`; returned by `GET /api/llms` and `GET /api/config` | `GET /api/cost/series`, `/tool-usage`, `/failures` |
| **MCP** | `llm_add`, `llm_update`; read back with `llm_get`, `llm_list` | `cost_charts` |
| **CLI** | `datawatch llm add\|update --billing-mode <mode>`; `datawatch config set llms.<name>.billing_mode <mode>` | `datawatch cost charts` |
| **Comm channel** | `llm add\|update <name> billing_mode=<mode>`; `configure llm.<name>.billing_mode=<mode>` | `cost charts` |
| **YAML / config** | `billing_mode:` on each entry under `llms` | No setting of its own; `cost_report.default_window_days` sets the default window |
| **PWA** | **Billing mode** on the Settings → Compute → LLM edit form | Four chart cards on the Automata page |
| **Android, iPhone** | Tracked in the parity issue | Tracked in the parity issue |

## Allowed uses: what automated work an entry may do

Each entry says which automated work datawatch may pick it for. datawatch
refuses everything else.

| Use | Work |
|---|---|
| `plan` | Planning an Automaton |
| `task` | Doing a task |
| `check` | Checking work: verifiers, guardrail judges, scan grading, the supervisor loop's model jobs, the merge conflict model |
| `helper` | Session summaries |

An entry with no `uses` list gets the default for its kind:

| Kind | Default |
|---|---|
| `claude-code`, `pi`, `pi-prompt` | `plan`, `task`, `check` |
| `ollama` | `helper` |
| Every other kind (`openwebui`, `opencode`, `opencode-acp`, `opencode-prompt`, `claude`, `aider`, `goose`, `gemini`, `shell`, `gemini-api`, `opencode-api`) | nothing |

**What a refusal does.** The work stops and names the entry, the use, what the
entry allows and the command that changes it. It starts with `model use
refused:`. It is not retried, and datawatch does not put another model in its
place. A refused task fails with that reason, a refused plan returns the
Automaton to draft, and a refused verifier or judge blocks the task. A blocked
entry in a verifier pool, a judge or verifier policy, a pool fall-through or
the lane fill pair is skipped, so an allowed entry in the same list is picked.
In a planning ladder, the ladder moves to its next planner.

**Rate-limit fallback.** `session.fallback_chain` is held to the same lists. A
session datawatch started for an Automaton or another automated job is not moved
to a profile whose backend does not allow its work. You get a **Rate-limit
fallback not started** alert on that session, with the refusal, and the session
stays rate limited.

**Schedules, pipelines and agent starts** need the `task` use:

- A scheduled session start (`spawn` or `new_session`), whoever made the
  schedule. A refused one starts nothing. The schedule stops as `failed` under
  every re-arm mode, with the refusal as its last error and an alert. Re-create
  it after you change the entry or the schedule.
- A pipeline task start, whoever started the pipeline. The pipeline stops as
  `failed` with the refusal as its error, you get a **Pipeline task not
  started** alert, and the task is not retried. Pipeline tasks run on
  `session.llm_backend`.
- A session an agent starts with its session's own credential, or with a
  supervisor credential: MCP
  `start_session` through the session's channel, `POST /api/sessions/start`,
  `new:` on `/api/command` or `/api/test/message`, and the web socket. The
  refusal is the reply; nothing starts. A different use named on the request
  does not replace `task`.

A start that runs only a command needs no use: a command schedule (text sent to
a live session), a `subprocess` schedule and any start on the `shell` backend.
When a start names an entry of the kind it runs, that entry's list decides;
otherwise both what it names and what it runs must allow `task`.

datawatch knows an agent by its credential. A call that uses the daemon's own
token, such as the `datawatch` command run inside a session, counts as yours.
So does a call another server forwards. Restarting an existing session is not
a start here, and neither is spawning a container worker (`agent_spawn`).

**Not limited:** a session you start yourself, your own `ask`, and Council runs.
Reading images has its own `vision.*` settings, not a registry entry, so no
list applies to it.

**Defaults that now need a choice.** With nothing configured, the planner, the
verifier and the guardrail judge fall back to `ollama`, which may only do
helper jobs. Point `autonomous.planning_backend` and
`autonomous.verification_backend` at an entry that allows the work, or add the
use to the entry you want.

**Change a list.** The new list applies to the next pick. No restart is needed.

| Surface | How |
|---|---|
| **CLI** | `datawatch llm update <name> --uses plan,task` (`--uses=` restores the kind's default; leaving the flag off keeps the list) |
| **REST API** | `PUT /api/llms/<name>` with `{"uses": ["check"]}` (`[]` restores the default; omit to keep) |
| **MCP** | `llm_update` or `llm_add` with `uses: ["plan","task"]` (an empty list restores the default) |
| **Comm channel** | `llm update <name> uses=plan,task` (`uses=` restores the default) |
| **YAML** | `uses: [plan, task]` on the entry in the `llms:` list |
| **PWA** | **Allowed uses** on the LLM edit form in Settings → Compute (empty restores the default) |
| **Android, iPhone** | Tracked in the parity issue |

## Tag roles on LLMs

A role is a workload label on a registry entry, such as `planning` or
`verification`. It lets a call site ask for "the LLM that does planning" and
leaves the choice of entry to the registry. Roles are an open set of strings;
they are trimmed, lower-cased and de-duplicated, and an empty role is refused.

```sh
# Tag at creation.
datawatch llm add big-gpu --kind ollama --role planning --role verification

# Change later. Omitting --role keeps the stored roles.
datawatch llm update big-gpu --role planning

# A single empty value clears them.
datawatch llm update big-gpu --role ""
```

The same `roles` list is accepted by REST (`POST /api/llms`, `PUT
/api/llms/{name}`), MCP (`llm_add`, `llm_update`), the comm channel
(`llm add|update <name> roles=planning,verification`; `roles=` clears) and the
Settings → Compute → LLM edit form.

### How a role resolves

1. **An explicit override wins.** A call site that names a backend or model
   uses it, and the role lookup is skipped.
2. **Otherwise the role lookup runs.** Only enabled entries count. One
   claimant is used. Several claimants are ambiguous: the first by name is
   used and a warning is raised.
3. **No claimant** leaves the call site on its normal default.

### The contention warning

The daemon checks roles every `autonomous.role_scan_interval_seconds` (300 by
default) and again on every LLM write. It warns when:

- two or more enabled entries claim one role (the warning names the role, the
  entries and the one being used), or
- roles that pointed at different entries at the previous check now resolve to
  the same one.

Warnings are advisory and are written to the audit log. Nothing is blocked.
`GET /api/llms` lists them under `status.role_warnings`, `GET /api/llms/{name}`
shows the ones that name that entry as `role_warnings`, and `GET /api/llm-roles`
returns the resolved table with them.

### The Workload Roles card

Settings → Automate has a Workload Roles card. It lists each claimed role and
the entry it resolves to, with the contention warnings beside it. It reads
`GET /api/llm-roles`, so it matches what the CLI and REST report.

## Dispatch by use case

Instead of one flat registry entry per backend, you can define **use-case entries** — named LLMs whose compute node order and model choices are optimized for a specific workload type. Routing rules, session templates, and Automata PRDs can then reference the use-case name rather than a specific model or node.

### Why it matters

A single `ollama-gpu-box` entry routes all workloads to the same node with the same model. A use-case entry lets you say: "coding requests go to a node with a coding-optimized model first; heavy reasoning goes to the highest-VRAM node only; fast triage uses the smallest model on the lowest-latency node."

### Pattern

```json
{
  "name": "llm-coding",
  "kind": "ollama",
  "model": "codestral:22b-q5_k_m",
  "compute_nodes": ["gpu-primary", "gpu-secondary"],
  "models": [
    {"node": "gpu-primary",   "model": "codestral:22b-q5_k_m"},
    {"node": "gpu-primary",   "model": "devstral:latest"},
    {"node": "gpu-primary",   "model": "qwen3-coder:30b"},
    {"node": "gpu-secondary", "model": "codestral:22b-q5_k_m"},
    {"node": "gpu-secondary", "model": "devstral:latest"}
  ]
}
```

The dispatcher tries `gpu-primary` first (in model-list order); falls to `gpu-secondary` only if `gpu-primary` is unreachable or busy. Models are chosen by the `{node, model}` pair — only pairs listed here are eligible.

### Recommended use-case entries

These names are conventions, not reserved identifiers. Adjust nodes and models to your hardware:

| Entry | Use case | Default model | Node order |
|---|---|---|---|
| `llm-coding` | Code generation, review | coding-optimized model (e.g. `codestral:22b`) | High-VRAM node → secondary |
| `llm-reasoning` | Deep analysis, architecture | largest available model | Highest-VRAM node only |
| `llm-chat` | General conversation | mid-size quality model (e.g. `mistral-small3:24b`) | Low-latency node → high-VRAM fallback |
| `llm-fast` | Quick responses, triage | smallest capable model (e.g. `qwen3:1.7b`) | Low-latency node → any fallback |
| `llm-embed` | Embeddings | embedding-specific model (e.g. `nomic-embed-text`) | Any node with the model |

### Hardware budget considerations

When building the `models[]` list, exclude model+node combinations where the model exceeds the node's VRAM. A model that won't fit causes Ollama to CPU-offload layers silently, which is slower than using a different node that can run it fully on GPU. For example, a 65GB model should not appear in the `models[]` list for a 32GB node — put it only in the entry for your high-VRAM node.

```json
{
  "name": "llm-reasoning",
  "kind": "ollama",
  "model": "gpt-oss:120b",
  "compute_nodes": ["blackwell-128gb"],
  "models": [
    {"node": "blackwell-128gb", "model": "gpt-oss:120b"},
    {"node": "blackwell-128gb", "model": "llama3.3:70b-q4_k_m"},
    {"node": "blackwell-128gb", "model": "mixtral:8x22b-q4_k_m"}
  ]
}
```

The 32 GB GPU (32GB) is intentionally absent from `llm-reasoning` — models that won't fit fully should fail over to a node that can run them, not partially offload to CPU.

### Selecting a use-case entry in routing rules

Routing rules can match on session context and select the target LLM by name:

```yaml
routing_rules:
  - name: coding-sessions
    match:
      session_tags: [coding]
    target_llm: llm-coding

  - name: analysis-sessions
    match:
      session_tags: [analysis, architecture]
    target_llm: llm-reasoning
```

Use-case entries are otherwise identical to any other LLM entry — they appear in `datawatch llm list`, can be referenced in Council personas, Automata PRDs, and session start requests (`llm: llm-coding`).

---

## Two happy paths

### 4a. Happy path — CLI

```sh
# 1. List what's registered.
datawatch llm list
#  → name            kind         enabled  models
#    claude-api      claude       yes      claude-sonnet-5
#    my-ollama       ollama       yes      llama3.1:8b  (node: gpu-box)
#    claude-code     claude-code  yes      —

# 2. Fetch one entry.
datawatch llm get my-ollama

# 3. Add a second model on the same node.
datawatch llm models add my-ollama \
  --node gpu-box \
  --model qwen3:32b

# 4. Enable auto-model discovery.
datawatch llm update my-ollama \
  --kind ollama \
  --compute-nodes gpu-box \
  --auto-add-models

# 5. Refresh the model list now (instead of waiting for the next poll).
datawatch llm refresh-models my-ollama

# 6. See what's currently bound to this LLM.
datawatch llm in-use my-ollama
#  → sessions: 2, automata: 0, personas: 0

# 7. Disable an LLM while the GPU box is offline.
datawatch llm disable my-ollama

# 8. Re-enable — optionally run a probe first.
datawatch llm enable my-ollama --pretest

# 9. Delete (blocked if active sessions are using it).
datawatch llm delete my-ollama
#  → 409 Conflict: blocked_by: [{kind:session, id:peer-d-7a3c, ...}]

# 10. Safe path: reassign bindings first, then delete.
datawatch llm reassign my-ollama --to-llm claude-api
datawatch llm delete my-ollama   # now succeeds

# 11. Force path: cancel active work and delete in one shot (destructive).
datawatch llm force-delete my-ollama
```

### 4b. Happy path — PWA

1. Settings → Compute → **LLM Configuration** card.

![LLM Configuration card — entries with kind badges, enabled toggles, action buttons](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/settings-llm.png)

2. Click **+ Add LLM**. Fill in:
   - **Name** — unique identifier (`my-ollama`, `claude-api`, …)
   - **Kind** — dropdown of all supported kinds
   - **Compute Nodes** — ordered failover list (local kinds only; hidden for SaaS kinds)
   - **Model** — starting model (you can add more per-node later)
   - **API Key** — literal or `${secret:name}` (cloud kinds only)
   - **Timeout** — override the adapter default (local: 300 s, cloud: 60 s; 0 = use default)
   - **Tags** — optional operator labels

![Add LLM modal — Name, Kind, ComputeNodes, Enabled Models, API key, Test and Save buttons](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/settings-llm-add.png)

3. Click **Save**. The entry appears in the list with an enabled toggle.

4. Click the toggle to enable or disable. When enabling, a one-shot
   reachability probe runs first; the toggle only flips if the probe
   succeeds. Probe result appears in the alert dock (bell icon).

![LLM list — aider disabled (grey toggle) alongside enabled (green) entries](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/settings-llm-toggle.png)

5. Click the pencil icon to open the Edit LLM form. The **Enabled Models**
   section shows `{node, model}` pairs with × to remove and **+ Add model**
   to pin a new pair. Click **Save** to apply changes. The Name, the
   `{node, model}` pairs and the API Key / Timeout values go into the form's
   `value` attributes HTML-escaped (`escHtml`), so a value that carries
   quotes or angle brackets is displayed as text and round-trips unchanged
   on re-save — never live markup or a live attribute (fixes the
   `xss-through-dom` finding in this form, alert 850; the alert is closed — see [operations.md](../operations.md#open-code-scanning-alerts-closed-on-main)).

![Edit LLM form — Enabled Models section showing node/model pairs, + Add model, Auto-enable toggle](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/settings-llm-detail.png)

6. **Delete** is blocked when active bindings exist. The modal shows active
   sessions/automata and a "Reassign to" dropdown. Pick the target LLM
   and click **Reassign + Delete**, or expand **Force delete** to terminate
   active work immediately.

![Delete blocked — active binding listed, Reassign to dropdown, Reassign + Delete button](https://raw.githubusercontent.com/dmz006/datawatch/main/docs/howto/screenshots/settings-llm-delete.png)

## Other channels

### 5a. Mobile (Compose Multiplatform)

Settings → Compute → LLM Configuration. Same CRUD as PWA. Enable
toggle with pretest. In-use list. Reassign before delete. Force-delete
with confirmation dialog.

### 5b. REST

```sh
BASE=https://localhost:8443
TOKEN=<your-auth-token>

# List all LLMs.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/llms | jq .

# Fetch one.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/llms/my-ollama | jq .

# Create.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "my-ollama",
    "kind": "ollama",
    "compute_nodes": ["gpu-box"],
    "models": [{"node": "gpu-box", "model": "llama3.1:8b"}]
  }' $BASE/api/llms

# Update (full replace).
curl -sk -X PUT -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"my-ollama","kind":"ollama","compute_nodes":["gpu-box"],
       "models":[{"node":"gpu-box","model":"qwen3:32b"}]}' \
  $BASE/api/llms/my-ollama

# Enable / disable.
curl -sk -X PATCH -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled":true,"pretest":true}' \
  $BASE/api/llms/my-ollama/enabled

# Run a one-shot test call.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"prompt":"Reply with OK to confirm reachability."}' \
  $BASE/api/llms/my-ollama/test | jq .

# Models — list.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/llms/my-ollama/models

# Models — add one. No route changes a single model: read the entry, change
# its model list and PUT the whole entry back. The PUT reads each pair over
# the stored pair in the same position, so a field you leave out of a pair
# (a rate, say) is kept from the pair that was there.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/llms/my-ollama \
  | jq '.models += [{"node":"gpu-box","model":"qwen3:32b"}]' \
  | curl -sk -X PUT -H "Authorization: Bearer $TOKEN" \
      -H "Content-Type: application/json" -d @- $BASE/api/llms/my-ollama

# Models — remove one: the same, leaving the pair out of the list. The pairs
# after it move up, so send every field of each, with null for no rate.
curl -sk -H "Authorization: Bearer $TOKEN" $BASE/api/llms/my-ollama \
  | jq '.models |= (map(select(.node != "gpu-box" or .model != "qwen3:32b"))
        | map({node: (.node // ""), model, in_per_k, out_per_k,
               cache_read_per_k, cache_write_per_k}))' \
  | curl -sk -X PUT -H "Authorization: Bearer $TOKEN" \
      -H "Content-Type: application/json" -d @- $BASE/api/llms/my-ollama

# Trigger model-list refresh.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  $BASE/api/llms/my-ollama/refresh_models

# In-use — see what's bound.
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/llms/my-ollama/in_use?page=1&size=10&filter=running" | jq .

# Reassign all bindings to another LLM.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"to_llm":"claude-api"}' \
  $BASE/api/llms/my-ollama/reassign

# Delete (409 if active bindings exist).
curl -sk -X DELETE -H "Authorization: Bearer $TOKEN" \
  $BASE/api/llms/my-ollama

# Force delete (terminates active work).
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"confirm":"yes I understand this terminates active work"}' \
  $BASE/api/llms/my-ollama/force_delete
```

### 5c. MCP

Tools available in every MCP host (Claude Code, Cursor, etc.):

| Tool | What it does |
|---|---|
| `llm_list` | List all LLMs |
| `llm_get` | Fetch one LLM by name |
| `llm_add` | Register a new LLM |
| `llm_update` | Replace an existing LLM |
| `llm_delete` | Remove an LLM (blocked if active bindings) |
| `llm_test` | Send a one-shot reachability probe |
| `llm_enable` | Enable an LLM (optional pretest) |
| `llm_disable` | Disable an LLM |
| `llm_in_use` | List sessions / Automata / personas bound to this LLM |
| `llm_add_model` | Add an enabled model (node + model pair) |
| `llm_remove_model` | Remove an enabled model |
| `llm_list_models` | List enabled models for an LLM |
| `llm_refresh_models` | Trigger model-list refresh from Compute Nodes |

Examples:

```
llm_list
llm_add  name=gpu-ollama kind=ollama compute_nodes=gpu-box model=llama3.1:8b
llm_test name=gpu-ollama
llm_enable name=gpu-ollama pretest=true
llm_in_use name=gpu-ollama filter=running page=1 size=10
llm_add_model llm=gpu-ollama node=gpu-box model=qwen3:32b
llm_remove_model llm=gpu-ollama node=gpu-box model=llama3.1:8b
llm_refresh_models name=gpu-ollama
```

### 5d. Comm channel

| Verb | Example | Effect |
|---|---|---|
| `llm list` | `llm list` | Returns all LLM names + kinds |
| `llm get <name>` | `llm get my-ollama` | Returns one entry |
| `llm add <name> <kind>` | `llm add gpu-box ollama` | Creates minimal entry |
| `llm test <name>` | `llm test claude-api` | Runs reachability probe, returns result |
| `llm enable <name>` | `llm enable my-ollama` | Enables (with pretest) |
| `llm disable <name>` | `llm disable my-ollama` | Disables |
| `llm delete <name>` | `llm delete my-ollama` | Deletes (blocked if active) |
| `llm in-use <name>` | `llm in-use my-ollama` | Returns binding summary |

### 5e. YAML

LLM entries live in `~/.datawatch/inference/llms.json` (managed by the
daemon — do not hand-edit while the daemon is running). To pre-seed
entries before first start or in a deployment, write the file before
launching:

```json
[
  {
    "name": "my-ollama",
    "kind": "ollama",
    "compute_nodes": ["gpu-box"],
    "models": [
      {"node": "gpu-box", "model": "llama3.1:8b"}
    ],
    "auto_add_models": true
  },
  {
    "name": "claude-api",
    "kind": "claude",
    "models": [{"model": "claude-sonnet-5"}],
    "api_key_ref": "${secret:ANTHROPIC_KEY}",
    "cost_per_1k_input": 0.003,
    "cost_per_1k_output": 0.015
  }
]
```

`api_key_ref` accepts two forms. The preferred form is a `${secret:name}`
reference into the secrets store, resolved at call time via the secrets
store (never written to disk in resolved form): because it is re-resolved on
every call, a rotated secret takes effect from the next call — no restart,
no config edit. If the secret is missing, the call fails with an error that
names the secret and the LLM entry and never prints a value, and every
resolution is audit-logged (entry name, secret name, outcome — never the
value). The reference must be the whole value: exactly `${secret:name}`,
with no surrounding text. A literal key still works, but the reference form
is preferred. See [howto/secrets-manager](secrets-manager.md) § “Keeping LLM
API keys out of configuration” for the full setup.

## Block-on-delete and the reassign flow

Deleting an LLM that has active sessions, running Automata, or bound
personas returns `409 Conflict` with a `blocked_by` list:

```json
{
  "blocked_by": [
    {"kind":"session","id":"peer-d-7a3c","name":"my-session","state":"running"},
    {"kind":"automata","id":"prd-001","title":"Deploy feature X","state":"planning"}
  ]
}
```

Two resolution paths:

**Reassign (recommended)** — migrates all bindings to a different LLM.
Running sessions pick up the change on their next LLM call; sessions in
`waiting_input` or `planning` state switch immediately.

```sh
datawatch llm reassign my-ollama --to-llm claude-api
# optionally pin to a specific model in the target LLM:
datawatch llm reassign my-ollama --to-llm claude-api --to-model claude-haiku-3
```

**Force delete** — cancels all active work and deletes in one shot.
Requires an explicit confirmation string to prevent accidents:

```sh
datawatch llm force-delete my-ollama
# The CLI sends: {"confirm":"yes I understand this terminates active work"}
```

## Diagram

```
  Consumer (Council / /api/ask / Session start / Automata)
                      │
                      │ resolve by LLM name
                      ▼
          ┌──────────────────────┐
          │    LLM Registry      │
          │  name / kind / models│
          │  compute_nodes[]     │
          └──────────┬───────────┘
                     │ first reachable node (left-to-right failover)
                     ▼
          ┌──────────────────────┐
          │   Dispatcher         │
          │   adapter per kind   │
          └──────────┬───────────┘
                     │
          ┌──────────┴───────────┐
          │                      │
          ▼                      ▼
  Compute Node A          Compute Node B
  (ollama/openwebui/…)    (fallback)
```

For session-backend kinds (`claude-code`, `aider`, …) the dispatcher
does not make a network call — it resolves the binary path and model
selection stored in the LLM entry, then the session manager spawns the
tmux process.

## Common pitfalls

- **`model use refused`.** The entry's allowed uses do not include this work.
  See [Allowed uses](#allowed-uses-what-automated-work-an-entry-may-do).
- **LLM disabled.** Trying to start a session with a disabled LLM
  returns `"llm <name> is disabled (toggle on in Settings → Compute →
  LLMs)"`. Enable it with `datawatch llm enable <name>`.
- **No Compute Nodes for a local kind.** Adding an `ollama` LLM with
  no `compute_nodes` means the dispatcher has nowhere to route. Add at
  least one Compute Node to `compute_nodes`.
- **Model not in `models[]`.** If the dispatcher finds the node but
  not the model, the call fails. Either add the pair with
  `llm models add` or enable `auto_add_models` and run
  `llm refresh-models`.
- **`api_key_ref` with wrong secret name.** The LLM will test as
  reachable if the network is OK, but calls fail at runtime when the
  secret can't resolve; the failure names the secret and the LLM entry
  and never prints a value. Verify with `datawatch secrets get <name>`.
- **Delete blocked by stale session.** A session stuck in `running`
  after its tmux pane died will still show as a binding. Kill the
  stale session first (`datawatch sessions kill <id>`), then delete
  the LLM.
- **Auto-migration name collision.** If you manually added an entry
  named `ollama-default` before upgrading, the v6→v7 migration skips
  it. Check that your manual entry has the correct `kind` and
  `compute_nodes`. See [`v7-compute-migration.md`](v7-compute-migration.md).

## Screenshots needed (operator weekend pass)

- [ ] LLM Configuration card — full list with enabled toggles and kind badges
- [ ] Add LLM modal — kind dropdown open showing all 11 kinds
- [ ] LLM detail drawer — Models tab with {node, model} pairs and Refresh button
- [ ] LLM detail drawer — In-use tab with paginated binding list
- [ ] Delete blocked — inline reassign prompt with target LLM dropdown
- [ ] Enable toggle flip — probe spinner then green enabled state
- [ ] CLI `datawatch llm list` output

---

## See also

- [datawatch-definitions](../datawatch-definitions.md)
- [howto/v7-compute-migration](v7-compute-migration.md)
- [howto/compute-nodes](compute-nodes.md)
- [howto/cost-report](cost-report.md) — billing mode and the usage charts
- [howto/secrets-manager](secrets-manager.md)
- [howto/council-mode](council-mode.md)
- [howto/chat-and-llm-quickstart](chat-and-llm-quickstart.md)
- [api/openapi.yaml](../api/openapi.yaml) — the `/api/llms` routes
