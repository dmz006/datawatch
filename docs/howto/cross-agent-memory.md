---
docs:
  index: true
  topics: [memory, kg, mempalace, cross-session, scopes, prd-shared, story-shared, lifecycle, harvest, archive, subprocess]
exec_params:
  - {name: project_dir, required: true, description: "Project directory the memory belongs to"}
  - {name: text, required: true, description: "Memory text to remember"}
  - {name: query, required: false, description: "Recall query — defaults to a few words from text"}
exec_steps:
  - tool: memory_remember
    description: Persist the memory into the spatial store
    args:
      project_dir: "{{params.project_dir}}"
      text: "{{params.text}}"
    read_only: false
  - tool: memory_recall
    description: Verify retrieval works
    args:
      query: "{{params.query}}"
      top_k: 3
    read_only: true
---
# How-to: Cross-agent memory

Use the spatial memory structures (wings, rooms, halls, shelves) +
the temporal knowledge graph to share context across sessions, agents,
and federated peers. Sessions remember what other sessions discovered
last week; agents on different hosts see the same memory pool.

## What it is

Two coupled subsystems:

- **Episodic memory** — vector-indexed text chunks. Saved with
  metadata (source session, timestamp, tags). Retrieval via semantic
  search.
- **Knowledge graph** — entity-relationship triples
  `(subject, predicate, object, validity_window)`. Used for facts
  that have shape (who reports to whom; which service depends on
  which database).

Both share the spatial schema (floor / wing / room / hall / shelf /
box) inherited from mempalace, which improves recall by ~34pp over
flat indexes.

## Base requirements

- `datawatch start` — daemon up.
- Memory backend configured:
  - **SQLite** (default, pure-Go, zero setup). Fine up to ~100k
    entries.
  - **PostgreSQL + pgvector** (recommended >100k or for multi-host
    federation). Needs Postgres 14+ + pgvector extension.
- Embedding backend:
  - **Ollama** with `nomic-embed-text` or `mxbai-embed-large` (free,
    local). The embedding model must be pulled before use — run
    `ollama pull nomic-embed-text`. See [ollama-marketplace.md](ollama-marketplace.md)
    for browsing and pulling models via the Compute Node marketplace.
  - **OpenAI** `text-embedding-3-small` (paid, low cost).
  - For registering Ollama as an LLM backend (required before
    `embedder.backend ollama` is usable), see [llm-registry.md](llm-registry.md).

> **Pre-conditions**: An embedding backend (Ollama with a pulled embedding model, or OpenAI) must be configured before memory recall/save works. See [ollama-marketplace.md](ollama-marketplace.md) to pull an embedding model onto a Compute Node, and [llm-registry.md](llm-registry.md) to register Ollama as an LLM backend.

## Setup

### SQLite + Ollama (default, free)

```sh
ollama pull nomic-embed-text

datawatch config set memory.enabled true
datawatch config set memory.backend sqlite
# Memory text is encrypted when the daemon runs with --secure (no memory setting for it)
datawatch config set memory.embedder ollama
datawatch config set memory.embedder_model nomic-embed-text
datawatch reload
```

### PostgreSQL + pgvector (multi-host)

```sh
# Assume Postgres reachable at $PGURL with pgvector installed.
datawatch config set memory.backend postgres
datawatch config set memory.postgres_url '${secret:PG_URL}'
datawatch reload
```

Federated peers must point at the same memory backend (or use
[`federated-observer.md`](federated-observer.md) to push summaries between separate
backends).

## Two happy paths

### 4a. Happy path — CLI

```sh
# 1. Save a fact.
datawatch memory save \
  --content "We use 'eq' as a verb for kubectl in this team" \
  --tags vocabulary,k8s \
  --room operator-context

# 2. Search.
datawatch memory search "what do we call kubectl"
#  → 0.84 │ We use 'eq' as a verb for kubectl in this team
#         │   tags: vocabulary, k8s
#         │   room: operator-context

# 3. Recall — search + return only the top match formatted for an LLM.
datawatch memory recall "kubectl vocabulary"
#  → "We use 'eq' as a verb for kubectl in this team"

# 4. Knowledge graph — add a triple.
datawatch kg add operator owns datawatch-host-kona

# 5. Query.
datawatch kg query --subject operator
#  → operator owns datawatch-host-kona
#    operator owns lab-east-cluster

# 6. List rooms (spatial schema).
datawatch memory rooms
#  → operator-context     78 entries
#    project-datawatch    412 entries
#    incident-2026-04-30  23 entries
```

### 4b. Happy path — PWA

1. Bottom nav → **Observer** → scroll to **Knowledge Graph** card.
2. The card lists recent triples; filter by subject / predicate.
3. To add a triple: **+ Add triple** → modal with subject /
   predicate / object inputs. **Save**.
4. For episodic memory: inside any session detail, type inline:
   - `remember: <fact>` — saves the surrounding context as memory.
   - `recall: <topic>` — searches + injects the top match into the
     LLM's context.
   - `kg add (subject, predicate, object)` — adds a triple.
5. The session's chat tab shows these inline commands as system
   bubbles with the result.

## Other channels

### 5a. Mobile (Compose Multiplatform)

Observer → Knowledge Graph card with the same add / filter flow.
In-session inline `remember:` / `recall:` / `kg add` work identically.

### 5b. REST

```sh
# Save.
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"content":"...","tags":["..."],"room":"..."}' \
  $BASE/api/memory/save

# Search.
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/memory/search?q=kubectl%20vocabulary&limit=5"

# Recall (top match formatted).
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/memory/recall?q=kubectl"

# KG triples.
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/kg/triples?subject=operator"
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"subject":"operator","predicate":"owns","object":"datawatch-host-kona"}' \
  $BASE/api/kg/add
```

### 5c. MCP

Tools: `memory_remember`, `memory_recall`, `memory_search`,
`memory_rooms`, `kg_query`, `kg_add`, `research_sessions` (deep
cross-session search).

This is one of the highest-value MCP surfaces — every coordinator LLM
should call `memory_recall` before planning, `memory_remember` after
deciding.

### 5d. Comm channel

| Verb | Example |
|---|---|
| `remember <fact>` | Saves to operator-context room. |
| `recall <query>` | Returns the top match. |
| `kg query subject=<x>` | Returns matching triples. |

In-session inline commands (`remember:`, `recall:`, `kg add`) work in
chat sessions exactly as they do in the PWA.

### 5e. YAML

```yaml
memory:
  enabled: true
  backend: sqlite                     # or postgres
  postgres_url: ${secret:PG_URL}
  # No encryption keys here: memory content and summary are encrypted
  # (XChaCha20-Poly1305) when the daemon runs with --secure.

embedder:
  backend: ollama                      # or openai / openai_compat
  model: nomic-embed-text
  ollama_url: http://localhost:11434

kg:
  enabled: true
  validity_window_default: 90d
```

## Diagram

```
   Session A (claude-code)            Session B (ollama, different host)
        │                                       │
        │ remember: <fact>                     │ recall: <query>
        ▼                                       │
  ┌──────────────────┐                          │
  │ Episodic memory  │ ◄────────────────────────┘
  │  (sqlite or pg)  │
  └──────────┬───────┘
             │ embed via Ollama / OpenAI
             ▼
        Vector index
             │
             ▼
        Cross-session retrieval

   Knowledge graph (triples) lives alongside; queried separately.
```

## Memory scope hierarchy

Beyond flat recall/remember, the daemon organizes memory into a
**6-scope hierarchy** (v8.29.0+) that lets agents share context across
sessions, stories, and PRDs while keeping session-private notes separate.

```
[1] persona-global          ← shared across all projects for a persona
  └─ [2] persona-in-project ← persona's memory within a specific project
       └─ [3] project-shared ← all agents on a project see this
            └─ [4] prd-shared     ← all tasks within one PRD  (NEW v8.29.0)
                 └─ [5] story-shared ← all tasks within one story (NEW v8.29.0)
                      └─ [6] session-local ← private to the current session
```

Recall walks from [6] up to [1] and merges results. A subprocess session
(opencode, Goose, or an executor task) writing `memory_remember` with no
`scope=` argument defaults to **session-local [6]** — it never pollutes
higher scopes by accident.

Use **borrow** to read a higher scope without polluting it. Use
**seed** to copy curated entries into a lower scope. Use **promote**
to surface a session discovery into a shared scope (adds a breadcrumb
so provenance is traceable). Use **save** to write directly to any
named scope.

### Scope reference

| # | Scope | Shared between | Backend tuple | Subprocess default? |
|---|-------|---------------|--------------|-------------------|
| 1 | `persona-global` | All projects, this persona | `("", persona, "")` | — |
| 2 | `persona-in-project` | All sessions in project, this persona | `(projectDir, persona, "")` | — |
| 3 | `project-shared` | All sessions in project | `(projectDir, "", "")` | — |
| 4 | `prd-shared` | All tasks in one PRD | `(projectDir, "prd/<id>", "")` | — |
| 5 | `story-shared` | All tasks in one story | `(projectDir, "story/<id>", "")` | — |
| 6 | `session-local` | This session only | `(projectDir, "", sessionID)` | ✅ default write |

### Scoped memory for autonomous tasks (BL385+)

When the executor spawns a task as a subprocess MCP session
(`datawatch mcp --caller-session-id=X --caller-prd-id=Y --caller-story-id=Z`),
memory routing changes automatically:

- `memory_remember` (no `scope=`) → writes to **session-local** for session X
- `memory_recall` → walks the full 6-layer hierarchy bottom-up
- Global destructive ops (`memory_sweep_stale`, `memory_import`) → blocked

**Write to a scope explicitly from within a task:**

```
# Persist a learning that sibling and successor tasks in this story will see:
memory_remember scope=story-shared story_id=<your_story_id> project=<project_dir>
  text="Approach X works; approach Y fails at scale because of Z"
  role=learning

# Write a finding that retry tasks of this PRD will seed automatically:
memory_remember scope=prd-shared prd_id=<your_prd_id> project=<project_dir>
  text="API rate-limit hit on endpoint /v2/items — add exponential backoff"
  role=verifier-finding

# Recall relevant context (walks all 6 layers, returns merged results):
memory_recall query="rate limit retry patterns" project=<project_dir>
```

**New endpoints (v8.29.0):**

```sh
# Write to any scope directly (REST):
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"scope":"prd-shared","project_dir":"/home/<user>/web","prd_id":"abc123","text":"...","role":"learning"}' \
  $BASE/api/memory/scopes/save

# Bulk-delete a scope (e.g. on PRD cleanup):
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"scope":"prd-shared","project_dir":"/home/<user>/web","prd_id":"abc123"}' \
  $BASE/api/memory/scopes/delete
```

---

### PRD memory lifecycle (BL386+)

Memories now have a managed lifecycle across the full PRD run:

```
Task spawned
  └─ [auto-seed] project-shared + prd-shared + story-shared → session-local
       Task runs
         ├─ writes session-local (default) and explicit scopes
         └─ Task completes
              └─ [harvest] session-local matching role_filter → story-shared or prd-shared

All tasks complete → PRD complete
  ├─ [auto-report] memory_prd_report generated on PRD record
  └─ PRD deleted
       ├─ [archive] matching memories → project-shared (breadcrumb: archived_from_prd)
       └─ [scope_delete] purge prd-shared + story-shared

New PRD created
  └─ [archive-import] seed prd-shared from prior PRD's archived memories
```

**Enable warm-start seeding on a PRD:**

```
autonomous_prd_set_memory_seed id=<prd_id> enabled=true max_per_scope=20
  role_filter=learning,decision,pattern
```

The executor then seeds each task's session-local from project-shared,
prd-shared, and story-shared before the task starts work.

**Enable harvest on completion:**

```
autonomous_prd_set_memory_harvest id=<prd_id> enabled=true
  promote_to=story-shared role_filter=learning,decision max=50
```

When a task reaches `completed`, session-local memories matching `role_filter`
are copied to `story-shared` (or `prd-shared` if `promote_to=prd-shared`).

**Archive-on-delete strategies:**

| Strategy | Behavior |
|----------|----------|
| `keep` | Memories stay as orphaned scopes (default — existing behavior) |
| `purge` | All memories in the scope are deleted immediately |
| `archive` | Qualifying memories promoted to project-shared with breadcrumb, then scope purged |

```
# Delete a PRD and archive its learnings:
autonomous prd delete <id> memory_strategy=archive archive_role_filter=learning,decision

# Or via REST:
DELETE /api/autonomous/prds/{id}
  body: {"memory_strategy":"archive","archive_role_filter":["learning","decision"]}
```

**Archive import — seed a new PRD from a prior PRD's archived memories:**

```
# Preview what would be imported (dry run):
memory_archive_import project=<dir> source_prd_id=<old_id> target_prd_id=<new_id>
  role_filter=learning dry_run=true

# Perform the import:
memory_archive_import project=<dir> source_prd_id=<old_id> target_prd_id=<new_id>
  role_filter=learning max=30
```

**Generate a PRD learning report:**

```
memory_prd_report prd_id=<id> project=<dir> format=markdown
# Returns a markdown summary of everything the PRD learned, grouped by scope.

# REST:
GET /api/autonomous/prds/{id}/memory-report?include_scopes=prd-shared,story-shared&format=markdown
```

**Check what scopes have data:**

```
memory_scope_inventory project=<dir>
# Returns counts per scope: prd-shared by PRD ID, story-shared by story ID, session-local by session ID
```

---

### Cross-PRD knowledge transfer (BL387+)

**`from_prds` — inherit live prd-shared from an existing PRD:**

```
# When creating a new PRD, seed it from another PRD's live prd-shared scope:
autonomous_prd_create ... memory_seed.from_prds=<prd_id_a>,<prd_id_b>
```

The decomposer will also query project-shared before generating task specs,
injecting the top-15 memories as a `prior-context` block in the prompt.

**`from_archives` — inherit archived memories from a completed/deleted PRD:**

```yaml
# In PRD config:
memory_seed:
  from_archives:
    - prd_id: "0fb4e302"
      role_filter: ["learning", "decision"]
      max: 20
```

**Verifier feedback loop (automatic):**
When a task fails verification, the verifier's findings are written to
`prd-shared` with `role=verifier-finding`. Retry tasks are seeded with
these findings automatically (if `memory_seed.enabled`), so the retry
session knows exactly what went wrong without reading a transcript.

**Child PRD inheritance (automatic):**
Child PRDs spawned from a task inherit the parent PRD's `prd-shared`
memories at instantiation. No config needed — it happens at spawn time.

---

### 4a. CLI

```sh
# Recall — walk layers from persona-global down to session-local.
datawatch memory scope recall \
  --persona alice \
  --project /home/<user>/web \
  --session sess1

# Borrow — read another scope as read-only context (doesn't mutate it).
datawatch memory scope borrow \
  --scope project-shared \
  --project /home/<user>/web \
  --top-k 5

# Seed — copy N entries from a higher scope into a lower one.
datawatch memory scope seed \
  --from-scope project-shared --from-project /home/<user>/web \
  --to-scope session-local --to-project /home/<user>/marketing \
  --to-session marketing-sess \
  --content-substring "branding"

# Promote — move a session discovery into a shared scope.
datawatch memory scope promote \
  --memory-id 42 \
  --from-scope session-local --from-project /home/<user>/web --from-session sess1 \
  --to-scope project-shared --to-project /home/<user>/web \
  --persona alice
```

### 5b. REST

```sh
BASE=https://localhost:8443; TOKEN=$(cat ~/.datawatch/token)

# Recall
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/memory/scopes/recall?persona=alice&project=/home/<user>/web&session=sess1"

# Borrow
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/memory/scopes/borrow?scope=project-shared&project=/home/<user>/web&top_k=5"

# Seed
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"from":{"scope":"project-shared","project":"/home/<user>/web"},"to":{"scope":"session-local","project":"/home/<user>/mkt","session":"mkt-1"},"content_substring":"branding"}' \
  $BASE/api/memory/scopes/seed

# Promote
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"memory_id":42,"from":{"scope":"session-local","project":"/home/<user>/web","session":"sess1"},"to":{"scope":"project-shared","project":"/home/<user>/web"},"persona":"alice"}' \
  $BASE/api/memory/scopes/promote
```

### 5c. MCP

```json
{ "tool": "memory_scope_recall", "args": { "persona": "alice", "project": "/home/<user>/web", "session": "sess1" } }
{ "tool": "memory_scope_borrow", "args": { "scope": "project-shared", "project": "/home/<user>/web", "top_k": 5 } }
{ "tool": "memory_scope_seed",   "args": { "from_scope": "project-shared", "from_project": "/home/<user>/web", "to_scope": "session-local", "to_project": "/home/<user>/mkt", "to_session": "mkt-1" } }
{ "tool": "memory_scope_promote","args": { "memory_id": 42, "from_scope": "session-local", "from_project": "/home/<user>/web", "from_session": "sess1", "to_scope": "project-shared", "to_project": "/home/<user>/web" } }
```

### 5d. Comm

```
memory scope recall persona=alice project=/home/<user>/web session=sess1
memory scope borrow scope=project-shared project=/home/<user>/web
memory scope seed from-scope=project-shared from-project=/home/<user>/web to-scope=session-local to-project=/home/<user>/mkt to-session=mkt-1
memory scope promote memory-id=42 from-scope=session-local from-project=/home/<user>/web from-session=sess1 to-scope=project-shared to-project=/home/<user>/web
```

### New scope commands (v8.29.0+)

#### CLI

```sh
# Write directly to a named scope:
datawatch memory scope save \
  --scope prd-shared --project /home/<user>/web --prd-id abc123 \
  --text "Found that X approach works" --role learning

# Delete an entire scope (e.g. after PRD archived):
datawatch memory scope delete \
  --scope prd-shared --project /home/<user>/web --prd-id abc123

# Inventory: list all scopes with data:
datawatch memory scope inventory --project /home/<user>/web

# Archive import: seed new PRD from archived memories of prior PRD:
datawatch memory archive-import \
  --project /home/<user>/web --source-prd old123 --target-prd new456 \
  --role-filter learning --dry-run

# Harvest: promote session learnings to story-shared:
datawatch memory harvest \
  --session sess1 --project /home/<user>/web \
  --promote-to story-shared --story-id story1 \
  --role-filter learning,decision --dry-run

# PRD learning report:
datawatch memory prd-report --prd-id abc123 --project /home/<user>/web --format markdown
```

#### REST

```sh
# Save to scope
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"scope":"prd-shared","project_dir":"/home/<user>/web","prd_id":"abc123","text":"...","role":"learning"}' \
  $BASE/api/memory/scopes/save

# Delete scope
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"scope":"prd-shared","project_dir":"/home/<user>/web","prd_id":"abc123"}' \
  $BASE/api/memory/scopes/delete

# Archive import
curl -sk -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"project_dir":"/home/<user>/web","source_prd_id":"old123","target_prd_id":"new456","role_filter":["learning"],"dry_run":true}' \
  $BASE/api/memory/scopes/archive-import

# Scope inventory
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/memory/scopes/inventory?project=/home/<user>/web"

# PRD report
curl -sk -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/autonomous/prds/abc123/memory-report?format=markdown"
```

#### MCP

```json
{ "tool": "memory_scope_save",      "args": { "scope": "prd-shared", "project": "/home/<user>/web", "prd_id": "abc123", "text": "...", "role": "learning" } }
{ "tool": "memory_scope_delete",    "args": { "scope": "prd-shared", "project": "/home/<user>/web", "prd_id": "abc123" } }
{ "tool": "memory_scope_inventory", "args": { "project": "/home/<user>/web" } }
{ "tool": "memory_archive_import",  "args": { "project": "/home/<user>/web", "source_prd_id": "old123", "target_prd_id": "new456", "role_filter": ["learning"], "dry_run": true } }
{ "tool": "memory_harvest",         "args": { "session_id": "sess1", "project": "/home/<user>/web", "promote_to": "story-shared", "story_id": "story1", "role_filter": ["learning"] } }
{ "tool": "memory_handoff",         "args": { "summary": "Found X works; Y fails", "scope": "story-shared", "role": "handoff" } }
{ "tool": "memory_prd_report",      "args": { "prd_id": "abc123", "project": "/home/<user>/web", "format": "markdown" } }
```

#### Comm channel

```
memory scope save scope=prd-shared project=<dir> prd_id=<id> text=<text> role=learning
memory scope delete scope=prd-shared project=<dir> prd_id=<id>
memory scope inventory project=<dir>
memory archive-import project=<dir> source_prd_id=<old> target_prd_id=<new> role_filter=learning dry_run=true
memory harvest session_id=<id> project=<dir> promote_to=story-shared story_id=<id> role_filter=learning,decision
memory handoff summary=<text> scope=story-shared role=handoff
memory prd-report prd_id=<id> project=<dir> format=markdown
```

### Breadcrumbs

Both `seed` and `promote` append a breadcrumb to the destination entry:
```
_(seeded from project-shared:/home/<user>/web at 2026-05-09T14:32:00Z)_
_(promoted session-local → project-shared at 2026-05-09T14:32:00Z by alice)_
```

This makes provenance traceable when browsing the promoted scope — you
can always trace a memory back to the session that originally captured it.

## Common pitfalls

- **Embedder slow.** Ollama embedding is fast on a GPU, painfully
  slow on CPU. For >1k chunks, use OpenAI embeddings (cheap) or
  pre-warm Ollama with `ollama run nomic-embed-text`.
- **Encryption key lost.** With `--secure`, memory text is encrypted with a key
  derived from your `--secure` password and the salt in the `config.yaml`
  header. If you lose the password or that file, encrypted entries are
  unrecoverable. There is no key-rotation or password-change command; see
  [encryption](../encryption.md).
- **Federation across mismatched backends.** Two daemons on different
  memory backends won't share entries unless you configure observer
  push to forward summaries.
- **No room organization.** Saving everything to the default room
  becomes hard to recall. Use rooms / tags consistently from day one.
- **KG triples without validity window.** Default 90d; for permanent
  facts (org chart, infrastructure topology) set
  `--validity 999999d` or omit the validity check.

## Linked references

- See also: [`federated-observer.md`](federated-observer.md) — push
  memory summaries across hosts.
- See also: [`identity-and-telos.md`](identity-and-telos.md) — L0 layer
  is operator-fixed; memory provides L1-L3.
- See also: [`secrets-manager.md`](secrets-manager.md) — vault key
  storage.
- Architecture: `../architecture-overview.md` § Memory + KG.

## Screenshots needed (operator weekend pass)

- [ ] Observer → Knowledge Graph card with sample triples
- [ ] Add Triple modal
- [ ] In-session `remember:` round-trip showing system bubble
- [ ] In-session `recall:` returning top match
- [ ] CLI `datawatch memory rooms` output

---

## See also

- [datawatch-definitions](../datawatch-definitions.md)
- [howto/automata-memory-workflow](automata-memory-workflow.md) — end-to-end Automata memory workflow for operators and AI agents
- [howto/sessions-deep-dive](sessions-deep-dive.md)
- [memory](../memory.md)
- [api/memory](../api/memory.md)
- [architecture-overview](../architecture-overview.md)
