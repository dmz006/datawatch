# Claude Code Channel Integration

datawatch supports two distinct communication modes when running claude-code sessions:
**channel mode** (MCP channel) and **console mode** (tmux direct I/O). Understanding
the difference matters for automation, permission handling, and troubleshooting.

---

## Runtime requirements (channel mode only)

> **Note:** the daemon binary itself is fully self-contained.

datawatch supports **two implementations** of the MCP bridge for channel mode.
The daemon prefers the Go bridge when available; the Node.js bridge stays as
a fallback for backward compatibility.

### Preferred — native Go bridge (`datawatch-channel`, BL174)

A small (~7-8 MB) Go binary that speaks the same wire contract as the JS
bridge. **No Node.js required.** Resolution order:

1. `$DATAWATCH_CHANNEL_BIN` explicit override.
2. `<data_dir>/channel/datawatch-channel`.
3. `datawatch-channel` next to the running `datawatch` binary.
4. `datawatch-channel` on `PATH`.

Install: download the matching `datawatch-channel-<os>-<arch>` from the
[release page](https://github.com/dmz006/datawatch/releases) and drop it next
to `datawatch` (or symlink into `~/.local/bin/`). The daemon picks it up on
restart and prints `[channel] using native Go bridge: <path>`.

**Inside the agent-base / parent-full / agent-claude containers** the
binary is bundled at `/usr/local/bin/datawatch-channel` automatically
(v4.3.0+). No operator action needed — channel mode works inside the
container with no Node.js installed.

### Fallback — embedded Node.js bridge (`channel.js`)

When no Go binary is found, datawatch extracts the embedded `channel.js` into
`<data_dir>/channel/` and runs it under Node.js. This requires:

- **Node.js** ≥ 18 with **npm** on `PATH` (or `DATAWATCH_NODE_BIN`).
- Network access on first start so `npm install` can fetch
  `@modelcontextprotocol/sdk`.

If neither path is available, the daemon prints a clear `[warn]` line at
startup and the session fails to launch with channel mode. Two recoveries:

1. Pre-install the JS path with the dedicated CLI:

   ```bash
   datawatch setup channel
   ```

   Probes for node + npm, runs the extract + `npm install` up-front, and prints
   what's missing if anything.

2. Or disable channel mode in config (`session.claude_channel_enabled: false`).
   Console mode still works fully — you just lose the MCP-based permission relay
   and structured tool callbacks.

---

## Two Modes: Channel vs Console

### Console mode (tmux)

Every claude-code session always runs inside a tmux window. The tmux pane is where
the actual `claude` process lives — it has a real TTY, renders Claude's interactive
UI, and receives raw keyboard input via `tmux send-keys`.

Console mode is the **only** path for:

- **Folder trust/permission prompts** — the very first time claude-code accesses a new
  directory it shows a numbered menu asking whether you trust the folder. This prompt
  is rendered in the terminal UI and must be answered by sending `1` (or `Enter`) to
  the tmux pane. It cannot be answered over the MCP channel.
- **Auth dialogs** — `claude auth login`, browser-based OAuth callbacks, and similar
  flows require terminal interaction.
- **Raw terminal input** — anything that requires a real TTY (password prompts from
  subprocesses, `vim`, interactive shells spawned by Claude).
- **Session resume prompts** — if Claude's conversation history has grown large, it
  may ask before continuing; this appears in the terminal.

datawatch detects these console prompts via the idle-detection system and marks the
session as `waiting_input`. Once the MCP channel connects (`channel_ready: true`),
console-based detection is suppressed and the channel is the sole state authority.
You respond via `send <id>: 1` (Signal/Telegram/etc.) or the web UI quick-input
buttons, which pipe the reply back through `tmux send-keys`.

### Channel mode (MCP channel, `--dangerously-load-development-channels`)

When `channel_enabled: true` is set, each session gets its own **per-session MCP
channel server** on a random port. The session is launched with:

```
claude --dangerously-load-development-channels server:datawatch --add-dir <dir>
```

This loads the datawatch MCP channel server as a development channel. Claude receives
an experimental `claude/channel` capability and can communicate bidirectionally with
datawatch over MCP protocol — independently of the terminal.

**Per-session architecture:** Each session's channel server binds to a random available
port, eliminating port conflicts and enabling true multi-session support. The global
Neither a global nor a per-session registration (`claude mcp add`) is written any more:
a session's channel server is its own entry in its private launch file, passed with
`--mcp-config`, so channel servers are scoped to individual sessions. If a channel server fails to start, datawatch
automatically retries up to `mcp.max_retries` times (default: 3) with exponential
backoff.

Channel mode enables:

- **Tool-use notifications** — Claude proactively sends messages to datawatch when it
  runs tools, completes work, or needs guidance, without waiting for a terminal prompt.
- **Bash/shell tool output** — results from Claude's `bash` tool, file edits, grep
  searches, and all other tool executions flow through the channel as structured MCP
  notifications, giving datawatch a clean, ANSI-free view of what Claude is doing.
- **Reply routing** — messages sent from Signal/Telegram/the web UI are delivered to
  Claude via the `reply` MCP tool, routing around the terminal entirely. Claude
  processes them as task continuations without any tmux input.
- **Rate-limit signalling** — Claude can signal `DATAWATCH_RATE_LIMITED: resets at
  <time>` over the channel, letting datawatch schedule an automatic retry.
- **Session completion** — Claude sends `DATAWATCH_COMPLETE: <summary>` over the
  channel when a task finishes.

---

### Channel messages and the native bridge

Claude Code takes channel messages only from a server that declares the
`claude/channel` capability when it starts. The native Go bridge did not declare it,
so with that bridge Claude Code skipped every channel message, while the daemon's send
to the bridge succeeded. It now declares it, as the Node.js bridge already did.

**This changes what reaches every Claude session that uses the Go bridge.** Messages
the daemon posts to the bridge, such as lifecycle session subscriptions and the web
Channel tab, now arrive in Claude as new input. They are not typed into the terminal,
so the checks on typed input (for example, not typing while a permission prompt is
open) do not apply to them. A successful send still proves only that the bridge took
the message, not that Claude acted on it. The permission-relay capability
(`claude/channel/permission`) is not declared by the Go bridge.

## What goes where: quick reference

| Interaction | Console (tmux) | Channel (MCP) |
|---|---|---|
| Folder trust prompt (first run per dir) | **Yes — only here** | No |
| Dev-channels consent prompt (first run w/ `channel_enabled`) | **Yes — only here** | No |
| Auth / OAuth dialogs | **Yes — only here** | No |
| Tool execution output (bash, edit, grep…) | Rendered in tmux UI | **Also here (clean)** |
| Claude's task reply/commentary | Rendered in tmux UI | **Also here (structured)** |
| `send <id>: <msg>` from messaging backends | **Piped via tmux** | **Piped via reply tool** |
| Rate-limit detection | Idle timeout + pattern | **Channel signal** |
| Task-complete detection | `DATAWATCH_COMPLETE` pattern | **Channel signal** |
| State detection (running / waiting_input) | Before channel connects | **After channel connects** |

> **Note:** The console and channel run in parallel — they are not mutually exclusive.
> Channel mode adds a second communication path on top of the normal tmux session.
> Responses sent from datawatch go to whichever path Claude is listening on at the
> time; in practice this is the channel for mid-task messages and the tmux pane for
> initial permission prompts.

---

## State detection: console vs channel

Session state detection (tracking `running` → `waiting_input` transitions) uses
different strategies depending on whether the MCP channel is connected:

### Before channel connects (`channel_ready: false`)

During session startup — before Claude has answered the trust/consent prompts and
the MCP channel has called `/api/channel/ready` — datawatch uses **console-based
state detection**:

- **Screen capture** (`StartScreenCapture`): every 200ms, captures the tmux pane
  and matches prompt patterns in the last 10 non-empty lines.
- **Filter engine** (`detect_prompt` filters): matches prompt patterns in live
  output lines and calls `MarkWaitingInput` immediately.
- **Idle timeout**: falls back to checking the last output line after the configured
  idle timeout (default 10s).

These detectors create state-change alerts and mark the session as `waiting_input`
so the startup prompts (folder trust, dev-channels consent) are surfaced to
messaging channels and the web UI.

### After channel connects (`channel_ready: true`)

Once the MCP channel server calls `/api/channel/ready`, datawatch sets
`channel_ready: true` on the session and **suppresses all console-based state
detection**:

- Screen capture continues running (for terminal display in the web UI) but skips
  prompt pattern matching and state transitions.
- Filter engine `detect_prompt` actions are skipped for the session.
- The `waiting_input → running` flip in `monitorOutput` is skipped.

The MCP channel becomes the **sole authority** for state information. This
eliminates the noise from screen-scraping Claude's animated terminal UI, which
previously caused rapid `running ↔ waiting_input` cycling from permission prompt
patterns appearing transiently on screen.

State transitions that are **not** suppressed:
- `SendInput` (user sends input) still transitions `waiting_input → running`.
- Completion detection (`DATAWATCH_COMPLETE` pattern) still works via screen capture.
- tmux session death detection still works.

---

## One-time prompts (console only)

Two prompts appear exactly once per environment and require console interaction:

### 1. Folder trust prompt

Appears the **first time** `claude` accesses a given directory:

```
Quick safety check: Is this a project you created or one you trust?
  ❯ 1. Yes, I trust this folder
    2. No, exit

Enter to confirm · Esc to cancel
```

**How to handle:**
- datawatch detects this via the `trust this folder` / `Enter to confirm` prompt
  patterns and marks the session `waiting_input`.
- Reply with `send <id>: 1` (or press `Enter` via the web UI quick-input button).
- After trusting once, the folder is remembered by claude-code and the prompt will
  not appear again for that directory.

### 2. Development channels consent prompt

Appears the **first time** `--dangerously-load-development-channels` is used:

```
I am using this for local development
Loading development channels…
```

**How to handle:**
- datawatch detects this via the `I am using this for local development` pattern and
  marks the session `waiting_input`.
- Reply with `send <id>: ` (blank Enter) or use the `[Enter]` quick-input button.
- After confirming once, the consent is remembered across sessions.

To have both startup prompts accepted automatically, turn on the launcher's
auto-accept (`auto_accept_disclaimer` on the Claude Code LLM entry). Output
filters cannot answer them: a filter may never answer a permission, safety or
confirmation prompt.

---

## Prerequisites

Channel mode requires **Node.js ≥ 18** in `PATH`. The channel server uses ESM modules
with top-level `await`, which requires Node 18+.

**Check your version:**
```bash
node --version   # must be v18.0.0 or higher
```

**Install Node.js if missing:**
```bash
# Debian / Ubuntu
sudo apt install nodejs npm

# macOS (Homebrew)
brew install node

# Or download from https://nodejs.org/en/download
```

If Node.js is not found when `channel_enabled: true` is set, datawatch will print a
warning and skip channel registration. Claude will still launch in interactive mode,
but the MCP channel will not be available. Set `channel_enabled: false` in config
to suppress the warning.

---

## Enabling channel mode

In `~/.datawatch/config.yaml`:

```yaml
session:
  llm_backend: claude-code
  channel_enabled: true
```

Then start (or restart) `datawatch`. On startup, when `channel_enabled: true` is set,
datawatch automatically:

1. Checks that `node` ≥ 18 is available in PATH (warns and skips if not)
2. Extracts the bundled channel server to `~/.datawatch/channel/channel.js`

No manual `npm install`, `npm run build`, or `claude mcp add` step is needed — the
channel server is embedded in the datawatch binary. There is no longer a global MCP
registration step; each session starts its own channel server on a random port when
it launches.

---

## Session mode badge

The web UI shows a mode badge on each session card and in the session detail header:

| Badge | Mode | Meaning |
|---|---|---|
| `tmux` | Console only | Standard mode; all I/O through tmux |
| `ch` | Channel | claude-code with MCP channel enabled |
| `acp` | ACP | opencode with ACP API enabled |

In channel mode, Claude's replies appear in the output area as amber-highlighted
channel reply lines (distinct from raw tmux terminal output).

> **opencode-acp uses the same amber rendering.** When `llm_backend: opencode-acp`
> is active, opencode's SSE text replies are broadcast as `channel_reply` WebSocket
> messages and displayed with the same visual treatment. No MCP or Node.js is required
> for the ACP path — it communicates directly over HTTP/SSE.

---

## Troubleshooting

### Claude isn't receiving my messages in channel mode

1. Check that the per-session channel server started: look for `channel server started on port XXXXX` in the daemon log.
2. Verify `DATAWATCH_API_URL` points to the running datawatch server.
3. Each session uses a random port — check the session's log or daemon output for the assigned port. If channel startup fails, datawatch retries up to `mcp.max_retries` times.

### The folder trust prompt isn't being detected

The session must go idle (no output for the configured idle timeout, default 2s) before
datawatch checks for prompt patterns. If the prompt appears and then more output follows
immediately, the idle check may miss it.

With the `detect_prompt` filter action (seeded by `datawatch seed`), prompt patterns
are detected immediately on each output line without waiting for idle timeout.
Run `datawatch seed` if you haven't already.

### I see the trust prompt every time

The trust prompt appears per directory. If your `project_dir` varies (e.g. a temp path)
Claude will prompt for each one. Use a stable project directory path, or turn on the
launcher's auto-accept (see "Development channels consent prompt" above) if you're in a
controlled environment.

### Channel messages appear but terminal output is garbled

The channel and tmux pane carry the same information but in different formats. The tmux
pane renders Claude's full interactive UI (with ANSI colours, spinner, etc.) while the
channel delivers clean UTF-8 text. If both are shown together in the web UI output area,
you may see duplicated or interleaved content — this is expected; the channel reply lines
(amber border) are the canonical structured output.
