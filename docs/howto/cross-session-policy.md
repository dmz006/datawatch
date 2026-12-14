---
docs:
  index: true
  topics: [sessions, memory, federation, security, claude-code]
exec_params: []
exec_steps: []
---
# How-to: Cross-Session Communication Rule

A short policy section datawatch writes into the untracked
`CLAUDE.local.md` of spawned claude-code sessions' project directories,
steering the LLM toward datawatch's own audited memory/discussion/reply
tools instead of Claude Code's native session-to-session messaging, for
anything that should be audited or might cross a host/container boundary.

## What it is

Claude Code's own native cross-session messaging
(`SendMessage`/`ListAgents`) only works between sessions sharing one
Claude Code install on one machine, and nothing it sends is recorded
anywhere datawatch's own audit trail can see. A future session
reading the policy may be on a different host or in a different
container than the session that wrote it — this rule exists so the
LLM reaches for datawatch's federation-aware, audited tools first for
anything durable or sensitive, while leaving ephemeral same-host
chatter alone.

The injected section covers five tools:

| Tool | Purpose |
|------|---------|
| `memory_remember` / `memory_recall` | Save/retrieve durable facts and decisions |
| `memory_discussion_write` / `memory_discussion_recall` | A shared, cross-host discussion scope, synced to registered peers |
| `discussion_subscribe` | Get new discussion entries pushed to this session instead of polling |
| `reply_to_parent` | Reply to the session that spawned this one |
| `memory_handoff` | Pass a task-completion summary to the next task in the same story |

It is **not** an absolute ban on native messaging — the policy text
itself says ephemeral, same-host coordination nobody needs to audit
or retrieve later is still fine without going through datawatch.

## Base requirements

- `datawatch` daemon running.
- Applies to **claude-code sessions only** — the policy is written to
  `CLAUDE.local.md`, which Claude Code reads alongside the project's
  `CLAUDE.md`. Other backends get no equivalent section (there's no
  native cross-session messaging concept to steer away from on those
  backends).

## Setup

On by default (`cross_session.enabled: true`). Disable it if you'd
rather spawned sessions not receive this guidance:

```yaml
# ~/.datawatch/datawatch.yaml
cross_session:
  enabled: false
```

Same key works from `PUT /api/config`, the MCP `config_set` tool, and
Settings → Cross-Session Communication Rule in the PWA.

## How delivery works

The project's own `CLAUDE.md` and `AGENT.md` are never written by
datawatch. When a claude-code session starts in a project directory:

1. The policy section is written to that directory's `CLAUDE.local.md`
   if `cross_session.enabled` is true, and the section is removed from it if
   it is false (the file is deleted
   only when nothing else is left). `CLAUDE.local.md` is untracked, so the policy never lands
   in a commit.
2. Each write replaces the earlier policy text in that file; the policy
   is never duplicated on a later session's spawn.
3. Other backends receive no cross-session section.

```sh
# Confirm the policy landed in a project's CLAUDE.local.md.
grep -A2 "Cross-Session Communication Rule" <project_dir>/CLAUDE.local.md
```

## Diagram

```
  New claude-code session spawns in <project_dir>
         │
         ▼
  WriteSessionGuardrails(templatePath, sess, opts)
         │
         ├─ session tracking folder: CLAUDE.md written from the template
         │   (memory section kept only if memory.enabled)
         │
         └─ <project_dir>/CLAUDE.local.md (untracked)
               → cross_session.enabled?  write this policy
                                         : remove it
               (RTK, memory and platform context sections go to the
                same file, each under its own flag)
```

## Common pitfalls

- **Policy doesn't appear in CLAUDE.local.md.** Confirm the session's
  backend is actually `claude-code` — other backends get no
  cross-session section. Also confirm `cross_session.enabled` wasn't
  turned off, and that the project directory is writable.
- **I turned it off but it's still in CLAUDE.local.md.** Disabling the
  config flag removes the section at the next session start. Until
  then, delete the section from `CLAUDE.local.md` by hand.
- **Older datawatch versions wrote into `CLAUDE.md`.** At daemon start
  the cleanup removes a leftover "Cross-Session Communication Rule"
  block from a tracked rules file, once per file, but only when removing
  it is provably safe. An uncommitted change on a tracked file that cannot be
  removed safely raises an alert. A cross-session block that is committed, or
  in an untracked file, is left without an alert unless the file also holds an
  RTK block. Remove such blocks by hand.
- **A session ignored the policy and used native `SendMessage`
  anyway.** This is guidance text injected into the LLM's own context,
  not an enforced technical control — there's no code path that blocks
  native cross-session messaging. If a session's task genuinely needs
  cross-host coordination and it reached for the wrong tool, that's a
  model-following-instructions issue, not a config bug.

## See also

- [howto/cross-agent-memory](cross-agent-memory.md) — the Memory Use
  Rule section this mirrors.
- [howto/audit-logging](audit-logging.md) — where datawatch's own
  tool calls (not the LLM's own messages) actually land in an audit
  trail.
- [datawatch-definitions](../datawatch-definitions.md)
