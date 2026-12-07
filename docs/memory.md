# Episodic Memory System

> Added in v1.3.0

Datawatch's episodic memory provides vector-indexed project knowledge with
semantic search and automatic task learnings extraction. Sessions build
institutional knowledge over time — every completed task, manual note, and
extracted learning becomes searchable context for future work.

## Design

### Architecture

```
┌─────────────────────────────────────────────────┐
│                  Datawatch Daemon                │
│                                                  │
│  ┌──────────┐  ┌───────────┐  ┌──────────────┐  │
│  │ Embedder │  │ Retriever │  │   Chunker    │  │
│  │(Ollama/  │←─│ (search + │←─│ (split long  │  │
│  │ OpenAI)  │  │  save)    │  │  output)     │  │
│  └──────────┘  └─────┬─────┘  └──────────────┘  │
│                      │                           │
│  ┌───────────────────┴───────────────────────┐   │
│  │              Vector Store                  │   │
│  │  SQLite (default) or PostgreSQL+pgvector   │   │
│  └────────────────────────────────────────────┘   │
└──────────────────────────────────────────────────┘
```

### Memory Flow

```
┌─────────────────────────────────────────────────────────────┐
│                     Session Lifecycle                        │
│                                                              │
│  1. Session starts                                           │
│     └─→ (future: auto-retrieve relevant past context)        │
│                                                              │
│  2. LLM processes prompt (running state)                     │
│     └─→ Response generated                                   │
│                                                              │
│  3. running → waiting_input transition                       │
│     ├─→ Capture response (recent terminal text)              │
│     ├─→ Store as session.LastResponse                        │
│     ├─→ Broadcast via WS (response message type)             │
│     ├─→ Update alert body with response content              │
│     └─→ If memory enabled: embed & save prompt+response      │
│                                                              │
│  4. Session completes                                        │
│     ├─→ If auto_save: embed & save session summary           │
│     └─→ If learnings_enabled: extract & save learnings       │
│                                                              │
│  5. User queries (any time, any channel)                     │
│     ├─→ recall: semantic vector search                       │
│     ├─→ memories: list recent                                │
│     ├─→ learnings: list/search learnings                     │
│     ├─→ copy: get last response                              │
│     └─→ remember/forget: manual CRUD                         │
└─────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────┐
│                    Embedding Pipeline                        │
│                                                              │
│  Text ──→ Embedder (Ollama/OpenAI) ──→ float32[] vector     │
│                                            │                 │
│                                            ▼                 │
│                                    ┌──────────────┐          │
│                                    │ Vector Store  │          │
│                                    │ (SQLite or    │          │
│                                    │  PostgreSQL)  │          │
│                                    └──────┬───────┘          │
│                                           │                  │
│  Query ──→ Embed ──→ Cosine Similarity ──→ Top-K results    │
└─────────────────────────────────────────────────────────────┘
```

### Components

- **Embedder**: Converts text into vector embeddings. Supports Ollama (free, local,
  default) and OpenAI (better quality, paid). Uses cosine similarity for matching.

- **Store**: Persists memories with their embeddings. SQLite backend uses pure Go
  (`modernc.org/sqlite`) — no cgo, no root privileges needed. PostgreSQL+pgvector
  backend available for enterprise deployments with existing database infrastructure.

- **Retriever**: Orchestrates embedding + storage. Handles auto-save on session
  completion, semantic search, and learning extraction.

- **Chunker**: Splits long session outputs into overlapping ~500-word segments for
  granular retrieval. Ensures that relevant sections of large outputs are findable
  even when the full output is thousands of lines.

### Memory Types

| Role | Source | Description |
|------|--------|-------------|
| `session` | Auto-save on completion and on captured responses | Start of the task, the session id, and a completion line or the prompt and response |
| `manual` | `remember:` command | User-created notes and context |
| `learning` | Auto-extracted on completion | Key decisions, patterns, and gotchas |
| `output_chunk` | Auto-indexed on completion | Searchable segments of session output |

### How It Works

1. **On session completion** (when `auto_save` is enabled):
   - The first 200 characters of the task (ending in `…` when cut), the session id and a summary are embedded and stored. The whole task is not copied into memory; it stays in the session's own record
   - Session output is chunked and each chunk is embedded for granular search
   - If `learnings_enabled`, key decisions are extracted and stored separately

2. **On session start** (future enhancement):
   - The new task text is embedded and searched against existing memories
   - Top-K relevant memories are injected as context for the LLM

3. **On demand** via commands:
   - `remember:` saves manual notes with embeddings
   - `recall:` performs semantic search across all memory types
   - `memories` lists recent entries
   - `learnings` shows extracted task learnings

### v5.27.0 — Full mempalace alignment (Go-native)

| Feature | Module | Behaviour |
|---------|--------|-----------|
| Auto-tagging on save | `room_detector.go` | `AutoTagFull` derives wing/room/hall + floor/shelf/box from project_dir + content keywords. Operator overrides always win. |
| Full spatial schema | `store.go` migration | 6 axes: floor / wing / room / hall / shelf / box. All additive, default `''`. |
| Memory pinning | `pinned` column + L1 boost | Operator-marked rows always surface in L1 critical-facts regardless of vector rank. `POST /api/memory/pin`. |
| Pre-save normalization | `normalize.go` | NFC + whitespace collapse + fancy-quote folding so dedup catches drift. |
| Query sanitization | `query_sanitizer.go` | 10 OWASP-LLM01 patterns redacted before embedder. Wired into every Recall path. |
| Conversation-window stitching | `conversation_window.go` | `StitchSessionWindow(hitID, before, after)` returns hit + N neighbours from the same session. |
| Repair self-check | `repair.go` | Reports missing embeddings, empty content, detached closets, content-sha duplicates. Optional inline re-embed. |
| Similarity-stale eviction | `sweeper.go` + `last_hit_at` column | `Store.SweepStale(d, dryRun)` drops rows that never surfaced in any query. Manual + pinned rows exempt. `POST /api/memory/sweep_stale`. |
| Periodic refine sweep | `refine_sweep.go` | Walks old session/output_chunk rows, asks the supplied LLM to compress, replaces in place. |
| Schema-free fact extraction | `general_extractor.go` | `ExtractFacts(ctx, text, llm)` returns SVO triples via heuristics first, optional LLM fallback. `POST /api/memory/extract_facts`. |
| Spellcheck | `spellcheck.go` | Conservative Levenshtein-based suggestions on an English + datawatch-domain dictionary. Never rewrites. `POST /api/memory/spellcheck`. |
| Convo miners | `convo_miner.go` | Slack JSON / IRC log / mbox email parsers. Each row gets `Source: "channel:slack/irc/email"`. |
| Corpus origin | `Memory.Source` field | Auto-populated from role when not explicit. Surfaces in REST + MCP payloads. |
| Wake-up bundle composer | `GET /api/memory/wakeup` | Returns the L0+L1+L4+L5 composed bundle on demand for smoke + operator inspection. |
| Schema version tracking | `schema_version` table | Per-backend; idempotent inserts; surfaces via `MemoryAPI.SchemaVersion()`. |

All Go-native — no Python runtime dependency. See `docs/plans/RELEASE-NOTES-v5.27.0.md` for the full alignment narrative.

### v8.13.3 — LLM-optional memory (Ollama-offline resilience)

| Feature | Module | Behaviour |
|---------|--------|-----------|
| Keyword fallback in Recall | `retriever.go` | When `Embed()` fails (Ollama offline/unreachable), `Recall`, `RecallAll`, `RecallInNamespaces`, and `RetrieveContext` fall back to LIKE-based keyword search. Results have `Similarity=0` to signal keyword-match vs. semantic rank. |
| `TextSearchableBackend` interface | `backend.go` + `store.go` | Optional interface the SQLite `Store` satisfies: `SearchByText(projectDir, query, topK)`, `SearchAllByText(query, topK)`, `SearchInNamespacesByText(namespaces, query, topK)`, `ListUnembedded(n)`. PG store can add later without breaking anything. |
| Save without vector | `retriever.go` | `Remember`, `SaveLearning`, `SaveSessionSummary`, and `SaveOutputChunks` already saved without a vector when embedding failed — this is unchanged. The key fix: `SaveOutputChunks` no longer *skips* chunks on embed error; it saves them as searchable text. |
| `LazyReembed(batchSize)` | `retriever.go` | Back-fills embedding vectors for rows stored without one (`embedding IS NULL`). Call after detecting Ollama is back online. Returns count of newly embedded memories. |

**Degradation model:** when Ollama is offline, memory fully degrades to keyword search rather than returning errors or empty results. When Ollama returns, call `LazyReembed` to promote keyword-only rows to semantic-searchable.

```go
// Example: periodic lazy re-embed after LLM health-check passes
if ollamaHealthy {
    n, _ := retriever.LazyReembed(50)   // embed up to 50 pending per tick
    if n > 0 { log.Printf("[memory] lazy-reembed: %d rows promoted", n) }
}
```

## Configuration

### YAML Config

```yaml
memory:
  enabled: true                    # Enable the memory system
  backend: sqlite                  # "sqlite" (default) or "postgres"
  db_path: ""                      # SQLite path (default: ~/.datawatch/memory.db)
  postgres_url: ""                 # PostgreSQL URL (enterprise only)
  embedder: ollama                 # "ollama" (default) or "openai"
  embedder_model: nomic-embed-text # Embedding model name
  embedder_host: ""                # Embedder API URL (default: same as ollama.host)
  openai_key: ""                   # OpenAI API key (only for embedder=openai)
  dimensions: 0                    # Vector dimensions (0 = auto-detect)
  top_k: 5                         # Results per search query
  auto_save: true                  # Save summaries on session completion
  learnings_enabled: true          # Extract task learnings on completion
  retention_days: 0                # Auto-prune after N days (0 = keep forever)
```

### Access Methods

| Method | How |
|--------|-----|
| **YAML** | `memory:` section in `config.yaml` |
| **Web UI** | Settings → General → Episodic Memory |
| **CLI** | `configure memory.enabled=true` |
| **Comm channel** | `configure memory.enabled=true` from Signal/Telegram/etc. |
| **REST API** | `PUT /api/config` with key `memory.enabled` |

### Backend Options

#### SQLite (Default)

- **Requirements**: None — pure Go implementation, no cgo, no root
- **Best for**: Single-machine deployments, personal use, development
- **Storage**: Single file at `~/.datawatch/memory.db`
- **Performance**: Handles thousands of memories easily; search is in-memory cosine similarity

#### PostgreSQL + pgvector (Enterprise)

- **Requirements**: PostgreSQL 14+ (pgvector extension recommended but optional)
- **Best for**: Team deployments, shared knowledge bases, existing Postgres infrastructure
- **Storage**: Dedicated database with `memories`, `kg_entities`, `kg_triples` tables
- **Performance**: Application-side cosine similarity (pgvector native search planned)
- **Encryption**: XChaCha20-Poly1305 encryption of `content` and `summary` follows `--secure`, as on SQLite; import and export differ (see [encryption.md](encryption.md#memory-behaviour-to-know-about))

##### PostgreSQL Setup

```bash
# 1. Install PostgreSQL (if not already running)
sudo apt install postgresql-17

# 2. Install pgvector extension (recommended)
sudo apt install postgresql-17-pgvector

# 3. Create database and user
sudo -u postgres psql <<SQL
CREATE USER datawatch WITH PASSWORD 'datawatch';
CREATE DATABASE datawatch OWNER datawatch;
\c datawatch
CREATE EXTENSION IF NOT EXISTS vector;
GRANT ALL ON ALL TABLES IN SCHEMA public TO datawatch;
SQL

# 4. Verify connection
PGPASSWORD=datawatch psql -U datawatch -h 127.0.0.1 -d datawatch -c "SELECT 1;"

# 5. Verify pgvector
PGPASSWORD=datawatch psql -U datawatch -h 127.0.0.1 -d datawatch -c "SELECT * FROM pg_extension WHERE extname = 'vector';"
```

##### PostgreSQL Configuration

```yaml
memory:
  enabled: true
  backend: postgres
  postgres_url: "postgres://datawatch:datawatch@127.0.0.1:5432/datawatch"
  embedder_model: nomic-embed-text
```

All access methods work with PostgreSQL:

| Method | Command |
|--------|---------|
| **Web UI** | Settings → LLM → Episodic Memory → Backend: postgres |
| **Comm channel** | `configure memory.backend=postgres` then `configure memory.postgres_url=postgres://...` |
| **API** | `PUT /api/config {"key":"memory.backend","value":"postgres"}` |

##### What pgvector provides

Without pgvector, datawatch uses application-side cosine similarity (loads all
embeddings into memory, computes similarity in Go). This works well for thousands
of memories.

With pgvector, future versions will use native `ORDER BY embedding <=> $1`
queries for better performance at scale (millions of memories).

##### Migration between backends

To migrate from SQLite to PostgreSQL:
1. Export: `GET /api/memory/export` → saves JSON
2. Switch config to `backend: postgres` with `postgres_url`
3. Restart daemon
4. Import: `POST /api/memory/import` with the JSON file

### Embedding Providers

#### Ollama (Default)

- **Cost**: Free (runs locally)
- **Model**: `nomic-embed-text` (768 dimensions, good general purpose)
- **Latency**: ~50-200ms per embedding on GPU, ~500ms on CPU
- **Requirements**: Ollama running (same host as configured in `ollama.host`)

#### OpenAI

- **Cost**: ~$0.02 per million tokens
- **Model**: `text-embedding-3-small` (1536 dimensions, higher quality)
- **Latency**: ~100-300ms per embedding (network dependent)
- **Requirements**: OpenAI API key in `memory.openai_key`

## Usage

### Response Capture

Every time a prompt finishes (running to waiting_input), datawatch captures the
LLM's response from the tmux pane content. The `copy` command and
`copy_response` do not return it: they give the session's own final message, or
nothing with the reason. This captured response is:

- Stored on the session as `last_response`
- Broadcast to all WS clients via a `response` message
- Used as the alert body instead of raw screen scraping
- Saved to memory (if enabled) with the prompt for future recall

The `copy` command does not read this capture: it gives the session's own
[final message](howto/sessions-deep-dive.md#reading-a-sessions-final-message).

### Commands (from any comm channel or web UI)

```
copy                            get last LLM response (most recent session)
copy <id>                       get last response for a specific session
remember: always use --no-verify for this repo's pre-commit hooks
remember: the CI pipeline requires Go 1.22+
remember: prod database credentials are in Vault, not env vars

recall: pre-commit hooks
recall: CI requirements
recall: database credentials

memories          # list last 10 memories
memories 20       # list last 20 memories

forget 42         # delete memory #42

learnings         # list recent task learnings
learnings search: race condition   # search learnings semantically
```

### REST API

```bash
# Save a memory
POST /api/test/message
{"text": "remember: always run migrations before deploy"}

# Search memories
POST /api/test/message
{"text": "recall: deployment process"}

# List memories
POST /api/test/message
{"text": "memories"}

# Configure via API
PUT /api/config
{"key": "memory.enabled", "value": true}
```

### Web UI

In **Settings → General → Episodic Memory**:
- Toggle memory on/off
- Select storage backend (SQLite/PostgreSQL)
- Choose embedding provider (Ollama/OpenAI)
- Configure model, host, top-K, retention
- All changes save immediately via the API

## Data Storage

### SQLite Schema

```sql
CREATE TABLE memories (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT DEFAULT '',
  project_dir TEXT NOT NULL,
  content TEXT NOT NULL,
  summary TEXT DEFAULT '',
  role TEXT DEFAULT 'session',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  embedding BLOB  -- float32[] serialized as little-endian bytes
);
```

### Retention

Set `retention_days` to automatically prune old memories. Setting it to `0`
(default) keeps memories forever. Pruning runs on daemon startup.

## Files

| File | Purpose |
|------|---------|
| `internal/memory/embeddings.go` | Embedder interface, Ollama + OpenAI implementations, cosine similarity |
| `internal/memory/store.go` | SQLite vector store — CRUD, search, prune |
| `internal/memory/retriever.go` | High-level orchestration — remember, recall, auto-save |
| `internal/memory/chunker.go` | Text/line chunking for granular search |
| `internal/memory/adapter.go` | Bridge between memory package and router interface |
| `internal/config/config.go` | MemoryConfig struct and helpers |
| `internal/router/commands.go` | Command parsing for remember/recall/memories/forget/learnings |
| `internal/router/router.go` | Command handlers and MemoryRetriever interface |
| `internal/memory/api_adapter.go` | Bridge for REST API and MCP server interfaces |
| `internal/mcp/memory_tools.go` | MCP tools: memory_remember, memory_recall, memory_list, memory_forget, memory_stats, copy_response |
| `internal/stats/collector.go` | Memory metrics in SystemStats for real-time monitoring |

## MCP Tools

When memory is enabled, 6 MCP tools are registered:

| Tool | Description |
|------|-------------|
| `memory_remember` | Store a memory with vector embedding. Params: `text` (required), `project_dir` |
| `memory_recall` | Semantic search across all memories. Params: `query` (required) |
| `memory_list` | List recent memories. Params: `project_dir`, `n` (default 20) |
| `memory_forget` | Delete a memory by ID. Params: `id` (required) |
| `memory_stats` | Get memory system statistics (counts, DB size) |
| `copy_response` | Get a session's own final message, or nothing with the reason. Params: `session_id` (optional) |

## Monitoring

Memory metrics are included in the real-time stats broadcast (every 5s):

| Metric | Field | Description |
|--------|-------|-------------|
| Enabled | `memory_enabled` | Whether memory system is active |
| Backend | `memory_backend` | Storage backend (sqlite/postgres) |
| Embedder | `memory_embedder` | Embedding provider and model |
| Total | `memory_total_count` | Total memories across all projects |
| Manual | `memory_manual_count` | User-created memories |
| Session | `memory_session_count` | Auto-saved session summaries |
| Learning | `memory_learning_count` | Extracted task learnings |
| Chunks | `memory_chunk_count` | Output search chunks |
| DB Size | `memory_db_size_bytes` | Database file size |

These appear in:
- **Monitor tab** → Episodic Memory card (real-time)
- **Monitor tab** → Episodic Memory card + Memory Browser section
- **`/api/stats`** → `memory_*` fields in JSON response
- **`/api/memory/stats`** → dedicated stats endpoint
- **MCP** → `memory_stats` tool
- **Comm channel** → `stats` command includes memory info

## REST API

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/api/memory/stats` | GET | Memory system statistics |
| `/api/memory/list?project=&n=50` | GET | List recent memories |
| `/api/memory/search?q=<query>` | GET | Semantic search |
| `/api/memory/delete` | POST | Delete memory `{"id": N}` |
| `/api/sessions/response?id=<id>` | GET | Get the session's own final message, or `kind: none` with a reason |
| `/api/sessions/prompt?id=<id>` | GET | Get last user prompt |
| `/api/memory/export` | GET | Download all memories as JSON |
| `/api/memory/import` | POST | Upload JSON backup (dedup-aware) |
| `/api/memory/wal?n=50` | GET | View write-ahead log entries |
| `/api/memory/test` | GET | Test Ollama embedding connectivity |
| `/api/memory/kg/query?entity=` | GET | Query entity relationships |
| `/api/memory/kg/add` | POST | Add relationship triple |
| `/api/memory/kg/invalidate` | POST | End relationship validity |
| `/api/memory/kg/timeline?entity=` | GET | Entity timeline |
| `/api/memory/kg/stats` | GET | Knowledge graph statistics |
| `/api/ollama/stats` | GET | Remote Ollama server statistics |

## Advanced Features

### Retention Policies (BL47)

Per-role TTL pruning runs on daemon startup. Configure retention days globally
or per-role:

```yaml
memory:
  retention_days: 0               # Global (0 = forever)
  retention_session_days: 90      # Override for session summaries
  retention_chunk_days: 30        # Override for output chunks
  # Manual and learning memories kept forever by default
```

### Batch Reindex (BL51)

After changing the embedding model, re-embed all memories:

```
memories reindex
```

This runs asynchronously. Progress logged to daemon log. Available via MCP
`memory_reindex` tool.

### Conversation Mining (BL59)

Import conversation exports from other AI tools into memory:

- **Claude Code** — JSONL transcript format (auto-detected)
- **ChatGPT** — JSON export from settings
- **Generic** — JSON array of `[{"role":"user","content":"..."},...]`

Via API: `POST /api/memory/import` with JSON body.

### Claude Code Auto-Hooks (BL65/BL66)

When `memory.auto_hooks` is true (default when memory enabled), datawatch
automatically writes `.claude/settings.local.json` in the project dir before
launching Claude Code. This installs:

- **Save hook**: Every 15 messages, extracts recent exchanges and saves to memory
- **Pre-compact hook**: Before context compression, saves a short list of topics taken from your messages. When it finds no topic it saves nothing

The installer writes `.claude/settings.local.json` in the project. It installs
**nothing**, and says why in the daemon log (`[memory] ... not installed`), for a home
folder or user-level settings, for a linked `.claude` folder or settings file, and for
a file it cannot read and parse in full (a `//` comment or a trailing comma counts) or
cannot write. A file it can read keeps every setting, its numbers and its mode.

Configure:
```yaml
memory:
  auto_hooks: true            # Auto-install hooks per session
  hook_save_interval: 15      # Messages between saves
```

Hooks are per-project (not global). Existing user config is preserved.

### OpenWebUI Chat Memory Commands

In OpenWebUI/Ollama chat sessions, type memory commands directly in the chat:

```
remember: always use --no-verify on this repo
recall: pre-commit hooks
memories
kg add Alice works_on myproject
```

Commands are intercepted before reaching the LLM. Results appear as system
messages in the chat bubbles.

### Ollama Server Monitoring (BL71)

When `ollama.host` is configured, the Monitor tab shows live stats:
- Models installed (count + total disk)
- Running models with VRAM usage per model
- Server availability status

Available via `/api/ollama/stats` and MCP `ollama_stats` tool.

### Rich Chat UI (BL73)

OpenWebUI/Ollama chat sessions feature:
- Markdown rendering (code blocks, bold, italic, bullet lists)
- Typing indicator animation during streaming
- Code block syntax styling with monospace font

### Session Chaining / Pipelines (F15)

Chain tasks in a dependency DAG:

```
pipeline: analyze code -> write tests -> update docs
pipeline status
pipeline cancel pipe-12345
```

Tasks execute in dependency order. Independent tasks run in parallel (up to
`max_parallel` workers, default 3). Cycle detection prevents deadlocks.

### Quality Gates (BL28)

Run tests before and after sessions to detect regressions:

- **REGRESSION**: New test failures found → blocks completion
- **PREEXISTING**: Same failures as baseline → warns but allows
- **IMPROVED**: Fewer failures → reports improvement

---

<!-- BL279 see-also footer -->
## See also

- [datawatch-definitions](datawatch-definitions.md)
- [howto/cross-agent-memory](howto/cross-agent-memory.md)
- [memory-usage-guide](memory-usage-guide.md)
- [architecture-overview](architecture-overview.md)
- [api/memory](api/memory.md)
