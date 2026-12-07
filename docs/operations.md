# Operations Guide — datawatch

---

## Configuration Methods

All settings in this guide can be changed through any of these methods:

| Method | Example |
|--------|---------|
| **YAML config** | Edit `~/.datawatch/config.yaml` directly |
| **Interactive wizard** | `datawatch setup signal`, `datawatch setup web`, etc. |
| **Web UI** | Settings tab in the PWA (saves via REST API) |
| **REST API** | `PUT /api/config` with JSON body |
| **Chat commands** | `setup signal`, `setup web` from messaging channels |

Changes to most settings take effect immediately. Some (host, port, TLS) require a daemon restart — the web UI shows a restart hint when needed.

---

## 1. Service Management

### System service (Linux, installed with root)

```bash
# Start the daemon
sudo systemctl start datawatch

# Stop the daemon
sudo systemctl stop datawatch

# Restart the daemon (picks up config changes)
sudo systemctl restart datawatch

# Check daemon status
sudo systemctl status datawatch

# Enable automatic start on boot
sudo systemctl enable datawatch

# Disable automatic start on boot
sudo systemctl disable datawatch

# Follow live logs
journalctl -u datawatch -f

# Show last 100 log lines
journalctl -u datawatch -n 100

# Show logs since last boot
journalctl -u datawatch -b
```

### User service (Linux, no root required)

```bash
# Start the daemon
systemctl --user start datawatch

# Stop the daemon
systemctl --user stop datawatch

# Restart the daemon
systemctl --user restart datawatch

# Check daemon status
systemctl --user status datawatch

# Enable automatic start at login
systemctl --user enable datawatch

# Dedicated tmux server that hosts every session (installed alongside
# datawatch.service by install.sh). It has its own cgroup and Restart=always,
# so sessions survive daemon restarts and are not tied to any login session.
systemctl --user status datawatch-tmux
TMUX_TMPDIR=~/.datawatch/tmux tmux ls    # plain `tmux ls` won't show sessions

# Follow live logs
journalctl --user -u datawatch -f

# Show last 100 log lines
journalctl --user -u datawatch -n 100
```

Note: For user services to start at boot (without login), enable lingering:
```bash
sudo loginctl enable-linger $USER
```

**Keeping scripts away from the live tmux server.** PRD workers, verifiers and guardrails run with `TMUX` and `TMUX_TMPDIR` removed. Scripts and tests must never run `tmux kill-server` or `tmux kill-session -a` except against an explicit `-S` throwaway socket or under `env -u TMUX -u TMUX_TMPDIR`; setting `TMUX_TMPDIR` alone is not enough. `scripts/check-no-unscoped-tmux.sh` enforces this in `make lint`, in CI and at decompose time. See [testing.md](testing.md#tmux-safety-rules-for-tests-and-scripts).

**The worker tmux kill guard (`autonomous.tmux_kill_guard`, default on).** The environment scrub keeps a worker from reaching the live tmux server by accident, but a worker can still run a bare `tmux kill-server` against the default socket. When the guard is on, the daemon writes a guard `tmux` into `<data_dir>/tmux-guard/` and puts that directory first on the `PATH` of every worker, verifier and judge pane, on first launch and on restart. The pane shell is shared by every backend, so one guard covers claude, pi and opencode alike. The guard refuses the server kill, and the session kill with `-a`, unless the call names a throwaway socket with `-S <path>` or `-L <name>`; a `-S` path under the daemon's own tmux socket directory and `-L default` are still refused, and so is a `TMUX_TMPDIR=...` prefix on its own. It prints `tmux kill guard: refused ...` and exits 1; every other tmux call runs the real tmux unchanged. It stops the accident and the careless call, not a caller that runs the real tmux binary by its absolute path. Operator sessions are never guarded. Set it with `autonomous.tmux_kill_guard` in the config file, `PUT /api/config`, the MCP `config_set` tool, `datawatch config set autonomous.tmux_kill_guard false`, the chat `configure` verb, or the **Worker tmux kill guard** switch in the web app Settings. Tests: `tests/integration/tmux_scoped_kill_regression.sh` and `tests/integration/unsafe_tmux_call_check_negative.sh` (both run in `make test`).

**Which settings are live and which need a restart.** Most settings apply as soon as they are saved. A short list is read once when the daemon starts: `server.host`, `server.port`, the `server.tls*` keys, the `acme.*` keys, `mcp.enabled`, `mcp.sse_*`, `mcp.public_url`, `mcp.tls_enabled`, `mcp.resource_subscriptions`, `dns_channel.*`, `signal.account_number`, `signal.group_id`, `database.*`, `agents.*` and `pin_check_seconds`. `PUT /api/config` now answers with two lists next to `status`: `applied` (saved keys that took effect now) and `requires_restart` (saved keys that wait for a restart); a key the daemon refused to store is in neither. `datawatch config set` and the MCP `config_set` tool print the result, for example `Set server.port = 9090 (saved; restart the daemon to apply: server.port)`. In the web app Settings, a save that returns `requires_restart` keys shows a toast and a **Restart needed (n)** badge that restarts the daemon when pressed. The daemon logs the same list once at start (`[config] settings apply as soon as they are saved, except these, which need a restart: ...`). The reload reply (`POST /api/reload`) keeps its own `requires_restart` list; it names the same kind of keys but is written separately, so check both when a key is missing from one. The comm channel `configure` reply still ends "Restart may be required."; that wording is generic and does not say which keys need it.

**A key that is not a setting is refused.** When `PUT /api/config` names a key it cannot store, it answers HTTP 400 with `status` `error`, an `error` sentence and the list `unknown_keys`. The other keys in the same request are still stored and listed under `applied` or `requires_restart`, except any listed under `skipped` (`server.token`, `mcp.token`, a task routing key that fails validation, an `observer.pull.default_interval_s` below 5 or a negative `observer.pull.default_timeout_s`). An unknown `delivery.*` or `tracing.backends.*` key can be ignored and listed under `applied`, and an unknown `projects_defaults.*`, `autonomous.tags.placement.*` or `autonomous.requirements.min_ollama.*` key refuses the whole request. `datawatch config set` and the MCP `config_set` tool return the daemon's reply as an error, the chat `configure` verb answers `Configure failed:` with it, and the web app reports a failed save.

**Settings the general settings route does not store.** Some Settings controls in the web app write keys that `PUT /api/config` does not store, so they report a failed save: the Tailscale keys (`tailscale.enabled`, `.coordinator_url`, `.auth_key`, `.api_key`, `.image`), `session.summarizer.model`, `session.file_service_root`, `session.splash_tagline`, `session.splash_logo_path`, `onboarding_report.enabled`, `.include_next_steps`, `.disabled_checks`, `web_search.cache_enabled`, `web_search.cache_ttl_seconds`, `vision.max_image_bytes`, and the Matrix channel's `matrix.device_id` and `matrix.device_name` (when filled in). Change these in the config file and restart the daemon. Saving the Signal channel dialog also reports a failure, because it sends `signal.enabled`, which is not a setting; its other fields are stored. In each case the other keys of the same save are stored: for example, the branding card stores the two splash times although it reports that the save failed.

**Smoke checks must not copy operator configuration or data into the repository.** A smoke task verifies a build or installation, and it does that against a **synthetic, throwaway environment**: configuration and data are written fresh into a temp directory (`mktemp -d`) or a scratch folder outside the repository — a minimal `datawatch.yaml` with placeholder values under a throwaway `$HOME`-style home (e.g. `SCRATCH=$(mktemp -d)`, then `HOME=$SCRATCH/home`), fake credentials, and an ephemeral port — and the daemon runs pointed at that. The task never `cp`s, `rsync`s, symlinks, or "snapshots" the operator's real home config directory (`$HOME/.config`), real `datawatch.yaml`, secrets, or database files into the tree: those may carry channel tokens, credentials and private history, and anything under version control is a leak by construction. Two things enforce this: a decompose-time lint (the smoke-config lint, wired into plan lint next to the scope lint and honoring the `scope_lint` mode) rejects a smoke/live-check task whose spec pairs a copy verb with an operator-data target, and `scripts/check-no-config-copies.sh` (optional `<base-ref>` argument) fails the change set when a changed path looks like a configuration or credential copy (`*.bak`/`*.orig`, `.env*`, `datawatch.yaml.*`/`config.yaml.*`, nested `.datawatch/` paths, `id_rsa*`/`*.pem`/`credentials*` and similar). When authoring a smoke task, start from the `smoke-check-task` template (`templates/smoke-check-task.md`); the full rule, setup pattern and definition of done are in [the testing guide](testing.md#smoke-checks-the-no-config-copy-rule-smoke-check-task).

**Finding and ending leftover test daemons.** If a job has left one of the daemons it started from a throwaway config under a temp path alive (a sandbox daemon under the temp dir, an end-to-end daemon from a `datawatch-<hex>` run folder), `env -u TMUX -u TMUX_TMPDIR bash scripts/check-no-leftover-test-daemons.sh check <baseline>` (or `make check-leftover-daemons LEFTOVER_BASELINE=<snapshot>`) reports it — PID, age, config path, listening TCP ports; with the default empty baseline that is every live test daemon at that moment, including the daemons of other sessions on a shared host, and the report says so. A daemon is named as a test daemon only while its live command line carries `start --foreground --config <path>` under temp or run-folder space, so your own daemon and any multiplexer server are never in that list. To end one that a job of yours owns: if it still serves its API, end the sessions it started through that API first; then re-read its `/proc/<pid>/cmdline` to confirm the throwaway config, signal that single recorded PID (SIGTERM first, SIGKILL only if it does not exit within a few seconds), and confirm the process is gone and its ports are closed — never by name pattern. The static audit `scripts/check-test-daemon-cleanup.sh` (`make check-test-daemons`, part of `make lint`) enforces the same duty on every script, and the full rules — including the marker scope and the mid-run baseline behaviour — are in [the testing guide](testing.md#test-daemon-cleanup-rules).

### Direct invocation

```bash
# Start daemon (background, PID written to ~/.datawatch/daemon.pid)
datawatch start

# Stop daemon (sends SIGTERM, removes PID file)
datawatch stop

# Stop daemon and kill all active sessions
datawatch stop --sessions

# Start in foreground (log to stdout, no PID file)
datawatch start --foreground

# Start in foreground with verbose logging
datawatch start --foreground --verbose

# Start with encrypted config (requires --foreground for interactive password)
datawatch --secure start --foreground

# Start with a custom config file
datawatch start --config /path/to/config.yaml
```

**Daemon mode details:**
- Logs are written to `~/.datawatch/daemon.log`
- PID is written to `~/.datawatch/daemon.pid`
- **PID lock:** On startup, datawatch checks `daemon.pid` — if the PID is still running, it refuses to start a second instance. This prevents multiple daemons from competing for the same sessions and Signal connection.
- Use `datawatch stop` to send SIGTERM gracefully
- Background daemon mode cannot prompt for the `--secure` password. Use `--foreground`, or set `DATAWATCH_SECURE_PASSWORD` in the service environment (see [encryption.md](encryption.md) for what that exposes)

---

## 2. Upgrading

### Check for updates

```bash
# Check only — prints latest version and whether an upgrade is available
datawatch update --check

# Download and install the latest version
datawatch update
```

`datawatch update` queries the GitHub releases API and, if a newer version is found, runs `go install github.com/dmz006/datawatch/cmd/datawatch@vX.Y.Z`. The binary is replaced in-place; the running daemon is unaffected until it is restarted.

### In-place upgrade procedure

```bash
# 1. Check what version is running and what's available
datawatch update --check

# 2. Stop the daemon gracefully (preserves tmux sessions)
datawatch stop
# or: sudo systemctl stop datawatch

# 3. Install the new binary
datawatch update

# 4. Restart the daemon
datawatch start
# or: sudo systemctl start datawatch
```

Active tmux sessions survive the daemon restart — they are independent OS processes. Sessions in `running` or `waiting_input` state continue uninterrupted, and the daemon re-attaches to them on startup. The exact guarantees, and the cases that do not hold, are in [Restart safety](#restart-safety) below.

### Restart safety

A restart (`systemctl --user restart datawatch`, `datawatch restart`, or a stop and start) does not require waiting for work to finish first, for the tmux-backed sessions that are the default. The table states what is verified and what enforces it.

The first two rows were observed on sandbox daemons during the restart audit, by signalling the daemon and relaunching it. The systemd unit path was not exercised there. The live test is the check to re-run on any daemon before relying on them. The release build has not yet been run through that live test, so the lease and subprocess rows are confirmed by unit tests only until it is.

The restart matrix (`scripts/restart-matrix.sh`, see [The restart matrix](#the-restart-matrix)) is the test that enforces the in-flight rows below. It restarts a throwaway daemon with one unit of autonomous work in each state and records what became of it; the release smoke runs it with `--strict` for the states that must survive.

| What survives a restart | Status | Enforced by |
|---|---|---|
| tmux pane and the LLM process inside it | Verified. The pane and process stay up across the restart. | `TestBL462_DaemonRestartSurvivesLive` (opt-in, below) |
| Session state and output monitoring | Verified. A live session stays `running` or `waiting_input`, and its log keeps growing after the restart (the output pipe is re-attached). | `TestBL462_DaemonRestartSurvivesLive` (opt-in, below) |
| Capacity-ledger lease for a PRD task on a live session | Fixed. A task in `verifying` on a live session has its lease re-adopted at boot, so the host pool counts it. Before the fix, the lease was dropped and the pool undercounted. | Unit tests `TestAdoptRestoresLeaseOverLimitWithoutWaiting`, `TestAdoptIsIdempotent` and `TestCapacity_BootResumeReadoptsLiveTaskLease`. The live test does not check leases. |
| Task completion and verification | Observed. A PRD task that was `verifying` on a live session ran to completion after two daemon restarts in the audit. | Live audit only. The live test does not check task completion. |
| Task whose worker is running | Verified on a sandbox daemon. The worker session is re-attached, the task keeps its session and capacity lease, and the worker is not started again. | Restart matrix state `worker-running` |
| Task waiting for capacity, or parked on an external condition | Verified on a sandbox daemon. The wait is rebuilt at boot from the live holder session; the task is admitted or released once and the worker runs once. The variant where a parked task gives up its host slot and waits for re-admission behind another task is not exercised. | Restart matrix states `waiting-capacity`, `waiting-external` |
| Two workers placed on different compute nodes | Verified on a sandbox daemon. Each node pool still holds its one worker, every lease keeps the node it was placed on and none is flagged `node_unknown`, and the worker sessions and processes are the same and are not started again. | Restart matrix state `worker-node-placement` |
| Task whose worker finished while it was verifying | Fixed in this tree. The task stays `verifying` with its worker session and result; no retry is counted and the worker is not run again, and a live verifier session whose agent started is adopted. The verdict a verifier left before it ended while the daemon was down is used; if the project's files changed in between, the verification can instead run again and the second verdict decides. The checks after a saved verdict also survive a restart, and only the unfinished ones run. | Unit tests for the boot-resume verifier paths (`internal/autonomous`); matrix state `verify-session` pending re-run |
| Task's verification or final-gate script running | Fixed in this tree. The script is no longer a daemon child: it runs detached with a durable run record (pid and start time, output, exit code, delivered flag). A restart does not re-run it — at boot the daemon waits on it if its process is alive, consumes its exit code once if it ended while the daemon was down, or runs it from the start once if no usable record is left. An undelivered run left by an earlier attempt is retired first, so no version of the script is run twice. A final gate has its own record per check and project directory, so a running gate task is put back to `pending` with no failure and re-attaches at boot; a gate killed by a signal within five minutes of the daemon starting is rerun once outside the retry budget. The matrix states below still record the pre-fix measurement (the script re-run from the start) until they are re-run on this tree. | Unit tests for the script boot-pickup paths (`internal/autonomous`); matrix states `verify-script`, `verify-script-mid`, `final-gate` pending re-run |
| Automation with active branches | Verified on a sandbox daemon. Both cursors come back, a branch with a live worker is kept, a branch that was verifying is verified once, and the join is released. | Restart matrix state `automation-branches` |
| Scheduled job that came due while the daemon was down | Verified on a sandbox daemon. The job fires once after boot and is marked done. | Restart matrix state `scheduled-due` |
| Open WebSocket clients | Verified on a sandbox daemon. Clients reconnect on their own and get a full session snapshot first. Events emitted while the daemon was down are not replayed, so clients must not assume gap-free delivery. | Restart matrix state `websocket-clients` |
| Git commit in flight | Verified for the task-start snapshot commit only. Git removes its own index lock on TERM, the task is reset to pending, and the commit is made once by the new run. A merge, a push and the commit of a worker's output are not measured. | Restart matrix state `git-operation` |
| Task whose `pi-prompt` worker finished while the daemon was down (its shell stays open) | The task goes to its checks and the worker is not run again. Verified on a sandbox daemon with a stand-in `pi` binary; before the fix the worker ran twice. A session record lost in a hard kill and rebuilt keeps the session's output readable (unit test). | Restart matrix state `finished-while-down` |
| Task whose first worker launch was held, so its pane holds only a bare shell | **Verified once on a sandbox daemon, after the fix.** The bare shell is ended at boot and the task runs again on a new session, with no retry counted. The run before the fix failed: the bare shell was kept as the live session. A `--strict` rerun is still owed. | Restart matrix state `restart-during-launch` (recorded FAIL before the fix; one run after it passed 10 of 10; see `docs/plans/restart-matrix-findings.md`) |

**A launch interrupted by a restart.** A worker whose agent never started before the restart (its pane holds only a bare shell, and its output shows no finished work) is not adopted. At boot the daemon ends that shell and resets the task to pending with the reason `session never started`. No retry is counted, and the task is launched once more. A task that was `verifying` on such a session is requeued the same way. A live session is adopted only once its agent has started, which the daemon checks by looking for the agent process, a channel-ready event, a delivered task or a first assistant turn, sampling three times a second apart so a snapshot taken between ticks is not read as a bare shell.

**Start-confirm bound for launched and adopted sessions.** A claude-code worker has one start-confirm bound whether the daemon launched it or adopted it after a restart: `autonomous.session_start_confirm_seconds`, default 120 seconds, measured from the last evidence of life. For an adopted worker that is the latest update, channel event or log write the session left before the restart; when none is known, the clock starts at the task's launch time. A launched worker has no evidence of life until its first sign of work, so its clock starts at the first check that finds it silent. If the session is still in `waiting_input` with no assistant output past that limit, it is ended and the start counts as a failure against the start retry budget: two requeues, then the task fails. Once a first assistant turn appears, the bound no longer applies. Other backends are not held to it, because their start cannot be confirmed from the assistant marker.

**Restart guard, then policy.** Every restart request — `POST /api/restart`, the `restart_daemon` tool, `datawatch restart`, or the chat `restart` command — first runs the interruption guard: when a planning Automaton, a verifying task, a running judge, a running task or a live session would be interrupted and the request does not carry force, the restart is **refused on that surface** and nothing is restarted — REST answers 409 with the report and how to force, the CLI prints the report and exits non-zero, the MCP tool answers an error with the report, and the chat command answers the report inline. A request that carries force — or one that would interrupt nothing — then applies `autonomous.restart_policy`, and whatever the policy, the log, the REST reply and the tool reply all carry what the restart interrupted. `GET /api/autonomous/restart-interruptions`, the `restart_interruptions` tool, `datawatch autonomous restart-interruptions` and the chat verb `autonomous restart-interruptions` read the same report without restarting. The Web UI's Restart button (and the auto-restart after a config change) sends no force, so while work is in flight it lands on this refusal too; how to force on each surface is in [howto/restart-with-work-running.md](howto/restart-with-work-running.md#forcing-a-restart-past-running-work).

| `autonomous.restart_policy` | What the restart does |
|---|---|
| `immediate` (default) | Restarts at once, as before the setting existed. |
| `wait_quiet` | Waits up to `autonomous.restart_quiet_timeout_seconds` (default 600) for zero running tasks. If the wait runs out, `autonomous.restart_on_timeout` decides: `proceed` (default) restarts anyway, `abort` cancels the restart and logs why. |
| `drain` | Stops new tasks from starting (a task not yet started waits at the door of the executor), lets the running ones finish, then restarts. A drain has no configured timeout, only a 6-hour safety cap; when the cap ends the drain, the restart is cancelled and new tasks start again. |

The systemctl restart path is not changed; the policy only decides whether and when it runs. The ACME renewal restart keeps the plain restart. A task counts as interrupted only in its `in_progress`, `running_tests` or `verifying` states; queued, waiting and pending tasks are not interrupted. Live sessions are counted too, though tmux sessions survive a restart (see the table above).

**Shutdown drain.** On a stop, the daemon first waits (at most 6 seconds) for the HTTP server to shut down, so no new launch arrives over HTTP. It then refuses new session launches and gives each launch still running a fixed grace of 15 seconds (`shutdownLaunchGrace` in `cmd/datawatch/shutdown_launch.go`; it is not a config key). A launch still running after that is rolled back, and the daemon logs `[session] rolled back launch <id>` for each one. The rollback's own settle wait (about 2 seconds) comes on top, so the stop stays well inside the 90-second default systemd stop timeout.

**Stop-sender attribution and its test.** At startup the daemon prints the previous run's stop cause (`previous shutdown: signal <name> from <command> <pid> at <time>`). When the kernel does not report the sender, the sender is found by scanning the process table. The test for that scan (`TestSignalChildProcScan`, in `internal/shutdowncause`) is hermetic: it scans only its own child processes, so an unrelated host process with a matching command line, such as a service-stop command on a shared machine, can no longer be picked as the sender and fail the test. If the test fails with a sender that is not its own child, treat it as a real attribution defect. Do not retry it and do not blame load. How to run it: see [Running the process-scan tests](howto/testing-against-a-running-daemon.md#running-the-process-scan-tests).

#### Processes a session leaves behind

When any worker session ends (finished, cancelled, failed or killed), the daemon looks for processes the worker started and left running (test runs, servers, helper scripts) and ends them. This is automatic; there is no setting to turn it on.

- **Evidence, never names.** A process is the session's only if `/proc` shows proof: its working directory, executable or script lies in the session's worktree or scratch folder, its ancestry reaches the session, or its environment carries the session id. Path proof counts only for a process whose parent is init or the daemon's own parent (a user service manager), so a shell or editor of yours that sits in the folder under another parent is left alone. A shell or editor that was itself orphaned (parent is init or the daemon's parent) while its working directory is in the worktree matches path proof and can be ended.
- **Exact pid, re-checked.** Each match is ended by pid. The evidence and the process start time are re-read just before every signal, so a reused pid cannot hit an unrelated process.
- **What you see.** One decision `session_end_reap` on the task (count and short commands, never the environment), recorded only when the session is bound to a task, and one audit entry `session_end_reap` (`N ended, M survived`), written whenever anything was found; a session with no task produces only the audit entry. The audit entry holds the ended count, the survivor count and the commands of the ended processes, joined by `; `. Nothing is written when nothing was found. A session with no project folder is skipped.
- **Review.** Leftovers from before this change are not cleaned up; end them by hand after checking their pids. A process that survives its signal is only counted under `survivors` in the audit entry; its pid and command are not recorded. When `survivors` is above zero (even if the ended count is zero), look for the surviving processes in the session worktree or scratch folder by hand (for example with `ps` and `ls -l /proc/<pid>/cwd`).

#### What a restart does to running work

This section is for the operator: what happens to an Automaton's running tasks when the daemon restarts.

- **Launch refusal while draining.** While the daemon is shutting down it refuses new session launches. An Automaton task whose launch is refused this way is not counted as an attempt. It goes back to waiting, and when the daemon is up again the launch is made once more. No retry counter moves and the task's `Attempts` list gets no new entry.
- **Adoption.** If a live session for the task is still running after the restart, the daemon adopts it instead of starting a second one. The task keeps its session and its attempt number, and no counter changes. A session that was started with a clean-restart request is not adopted over; it is ended first.
- **Worktree protection.** A worktree that holds uncommitted changes and is owned by a live session is never reset. The reset is refused, the refusal is written to the Automaton's decisions, and the session is left running.
- **Duplicate-session rule.** If two live sessions match one task, the older one is kept and the newer one is ended. Set `autonomous.duplicate_session_keep` to `newer` to keep the newer one instead; any other value means `older`. A session is counted as ended only after a fresh listing shows it gone. The decision (which was kept, which ended, why) is recorded once on the task, in the Automaton's decisions and in the audit log.
- **Attempt records.** Each attempt records the session it used (`session_id`, `tmux_session`) and why it ended (`end_reason`), so a restart can be told apart from a failure when you read the history.
- **Restart policy values.** `autonomous.restart_policy` is `immediate` (default, restart at once), `wait_quiet` (wait up to `autonomous.restart_quiet_timeout_seconds` for no running tasks, then `autonomous.restart_on_timeout` decides `proceed` or `abort`) or `drain` (stop new tasks starting, let running ones finish, then restart; 6-hour safety cap).
- **Planning restart values.** `autonomous.planning_restart_policy` takes `reattach` (default), `restart` or `draft`; any other value is refused on every write path (YAML, the CLI `autonomous config-set`, the MCP config, REST, the comm channel `configure`, and the PWA Settings **Planning restart policy** select on the Automata tab). **As built, all three behave as `reattach`**: the boot path reads the setting only to name it in the recorded decision. After a restart a live planner is re-attached, a finished plan goes on through its checks, and a lost planner is started again. Restarts no longer use up the automatic planning limit. Repeated restarts can keep starting planners; no limit reliably stops this. See [howto/restart-with-work-running.md](howto/restart-with-work-running.md).
- **Running gates.** The report also lists the final gate checks running now (`running_gates`, `running_gate_count`: the check, Automaton, task and process id; the list is always present and empty when none). Before the daemon exits on a restart or on SIGTERM/SIGINT it waits up to `autonomous.gate_drain_minutes` (default 10; 0 = do not wait) for those gates to finish, polling until the last one ends, and holds new gates back while it waits. The wait is bounded: when it times out the daemon exits anyway, the unfinished gates keep running in their own sessions and are re-attached on the next start, and nothing is signalled or killed. The log line gives how many gates it waited for and how many were still running. `POST /api/restart` answers with `gates_waited` (the gates the restart waits for) and `gates_interrupted` (the gates left running at once because the wait is off).
- **Restart retry for a final gate.** A final gate killed by a signal less than five minutes after the daemon started is rerun once, because that kill is taken to come from the restart. The retry is outside the task's retry budget and counts no attempt; the task records it (`gate_restart_retry_used`), the decision log names the daemon restart as the cause, and the gate report notes it. A second signal kill, a later kill, a timeout and a nonzero exit code go through the normal failure path.
- **Interruption report.** Every restart request reports what it would interrupt — planning Automata, verifying tasks, running judges, running tasks and live sessions, with their ids and counts — in the log and in the REST and tool reply, and the report carries `needs_force`, set while any of those are in flight. `GET /api/autonomous/restart-interruptions` reads the same report without restarting; the CLI, MCP and chat refusals reuse it verbatim.

**What planning used to be, and what it is now.** A PRD whose decompose was running used to be reset to `draft` and its decompose session ended. By the operator decision of 2026-11-08 (recorded in `docs/plans/restart-matrix-findings.md`) it stays in `planning`: boot re-attaches a reader to a live planner session; a planner that ended leaving a complete plan, or a round the daemon had already read, goes on through the plan checks, and a further planner round runs when a check asks for one; otherwise planning is started again. A plan whose review had not finished is not approvable, and the review is picked up again.

**What the audit left as an operator choice, and how this tree resolves it.** `docs/plans/restart-matrix-findings.md` recorded one open choice — daemon-run verification scripts — and one case where part of the work is redone (the in-flight verifier). Both are resolved in this tree; the matrix states and the release-smoke skips below still record the pre-fix measurement, so until they are re-run on this tree treat the rows as fixed in code, not yet matrix-verified:

- **Verification scripts, including final-gate scripts.** They no longer run as a direct child of the daemon with no record. They run detached and keep a durable run record — pid and start time, output, exit code, and a delivered flag, stored under the data dir (`verify-runs`). A restart does not re-run them: at boot the daemon waits on the run while its process is alive, consumes its exit code once if it ended while the daemon was down, and runs the script from the start only where no usable record is left. An undelivered run left by an earlier attempt is retired first, so the script is never delivered twice. A script that is slow or has effects that cannot be repeated can now survive a restart. **Final gates** keep one record per check and project directory (a `gate-<hash>` directory in the same run root): a final gate task found running at boot goes back to `pending` with no failure and no retry counted, and the gate re-attaches to its record — it waits on a live run or takes a finished result once. A daemon that is stopping reports the gate as interrupted, never as failed. **One restart retry:** a gate killed by a signal when the daemon started less than five minutes earlier is rerun once, outside the task's retry budget (the task's `gate_restart_retry_used` flag records it, the decision log names the restart, and the gate report notes it); a second signal kill, a later kill, a timeout and a nonzero exit are real failures. A recorded process is trusted only when its start time read from the process table matches the record; an unreadable or implausibly large start time makes it untrusted, so a recycled pid is never waited on as if it were the script.
- **The in-flight verifier.** A task verifying through a live verifier session keeps its worker, retry count and session count — and the daemon now adopts the verifier: it attaches a fresh waiter to the live verifier session, if its agent started (one whose agent never started is ended and a new one started). If that session ended while the daemon was down and left a verdict, that verdict is the outcome. If the project's files changed in between, a second verifier can instead run under a different result file name, and its verdict decides. The attached waiter is bounded by `autonomous.verification_timeout_seconds`, the no-progress watchdog and the run cap, all counted from the restart. If it gets no readable verdict, the task can go back to `pending` and the worker can run again. The start-up check takes the newest `.verify-output-<task id>-*.json` in the task's folder written since the task's current run started; another task's file is not read. The daemon log shows `re-attached to verifier session <id>`.
- **Guardrail judgment in flight.** Same shape: the daemon attaches to the live judgment and consumes a verdict file it left, and re-judges once only if neither is usable, without ending the already-verified work beside it.

**Tasks that were mid-run.** A task whose worker session is alive is not interrupted: the daemon re-attaches to the session at boot and the executor waits on it. A task that had no session yet (for example one inside its start-of-task commit) is reset to pending at boot and starts once, since there is nothing to re-attach to.

**Workers a restart cut off.** A worker found gone at start, or ended by the stopping daemon (`session.kill_sessions_on_exit`), is settled from datawatch's records: finished work goes to its checks, a task never typed is run again and says so (decision and warning alert), and otherwise the task is held for you with three actions: it already happened (mark done), run again, cancel. It is not an infrastructure retry. See [howto/restart-with-work-running.md](howto/restart-with-work-running.md#a-worker-a-restart-cut-off).

**Tasks that were verifying.** A task whose worker had finished and whose result was not yet recorded is kept at boot. Where a live verifier session is alive, or a verdict file from an ended one is left, the daemon reads that result instead of re-running the verification — the order is above. The worker session is not ended and no retry is counted. Reading the worker's recorded output for the completion marker depends on the shared output cleaner keeping every real line between two terminal escape sequences; it now does.

**KillMode.** The shipped systemd unit (`install/systemd/datawatch.service`) sets `KillMode=process`, so a stop or restart ends only the daemon and leaves the rest of the unit's control group running — a final gate or verification script keeps going and is re-attached at boot from its durable record (see above). Workers, verifiers and planners live in a multiplexer server outside the daemon's tree and are not affected either way. Before this change the unit used the default `KillMode=control-group`, which sent TERM to every process in the group; a unit file installed earlier, or written by hand, still does until it gets the `KillMode=process` line (reinstall the unit and run `systemctl daemon-reload`). Under `control-group`, a process the daemon starts directly (a git command, for example) is ended, so its work starts again, and a gate that the group TERM reaches takes the signal-kill path (one rerun within five minutes of the daemon starting). With a restart that signals only the daemon process (`datawatch restart`, a `KillMode=process` unit), a still-running direct child is orphaned; where that child is a recorded live verification script run (its record's pid and start time still match), the daemon waits on it rather than re-running, so the script still runs once. The matrix simulates the control-group case by sending TERM to the daemon and to its direct children by pid (`RM_KILL_MODE`); it is a stand-in, not the service manager, and covers TERM only (not a crash, a kill signal, an out-of-memory kill or a reboot).

**Subprocess sessions** (`subprocess: true`, no tmux pane). A subprocess session records its process ID and exit status in its session directory. At boot, the daemon re-attaches to a subprocess that is still running and keeps the session `running` until the process exits, then records the exit status. If the process ended while the daemon was down, the recorded status is used. The session is marked `failed` only when the process is gone and no exit status was recorded. This restart behaviour is fixed but not yet confirmed by the live test. With the shipped unit's `KillMode=process` a systemd stop or restart signals the daemon alone; under the older default `KillMode=control-group` it kills the daemon's child processes too, so a subprocess survives only a restart that signals the daemon process alone. While the daemon drives a subprocess session, from the moment it starts until its process returns, the daemon holds that session in its in-memory **runner registry**, and a session it re-attaches at boot is held there again until the watcher finishes. The registry is not persisted, so after a restart it holds only the sessions this daemon is driving now. See **Gone session records and the shared live judgement**, below.

**Gone session records and the shared live judgement.** A session record is judged by one shared rule, not by whichever single signal a caller happens to check. The rule gives one of four answers:

| Judgement | Meaning |
|---|---|
| `ended` | The record is already in a final state (`complete`, `failed` or `killed`). Nothing more is done to it. |
| `foreign` | The record belongs to another host. This daemon cannot judge it, so it never finalises or re-labels it. |
| `live` | Something still drives the session: its terminal pane exists, its backend launch is still running, the daemon holds a runner for it (the runner registry above), its recorded subprocess still runs the session's task, or it is a session the daemon's own report path ends (a virtual backend, or a session bound to an agent). Any one of these is enough. |
| `gone` | The record is not in a final state and none of the signs above is present. |

A terminal pane list that fails for any reason other than the plain "no server running" answer is never read as every pane being gone: the caller is told the listing failed and judges nothing from it.

A `gone` record is first judged by what its run left: a failed launch or a Claude Code exit with an error in this launch's output log ends `failed`, and a `pi`, `pi-prompt`, one-time shell, one-shot script shell or `subprocess` run ends `complete` only with its own success result and `failed` otherwise, also with none ([runs that need proof](howto/sessions-deep-dive.md#runs-that-need-proof)). Every route that notices a gone terminal asks the same list. For any other record with none of those, the finaliser decides from the tail of the record's own output log, after terminal escape sequences are stripped. If the last non-empty line begins with `DATAWATCH_COMPLETE:`, the session finished its work and the record becomes `complete`. Anything else, including an empty or missing log, or a completion line followed by more output, means the process vanished before finishing and the record becomes `killed`. Either way the record also gets `ended_at` (the time it was finalised) and `end_note` (`process gone, finalised`). Every other end path writes the same two fields too (a kill leaves `killed by <caller>: <reason>`, a session that ended on its own leaves `session process exited: complete` or `failed`), and the first end wins. A final state is sticky, so a record finalised this way is never re-judged. Who or what ended a session is still recorded in the daemon journal and the session's `timeline.md`, as before.

**The finaliser.** The pass that applies this rule runs in two parts, records first and saved folders second:

- **Records.** Each record the daemon holds in `running`, `waiting_input`, `stalled` or `rate_limited` is judged. A `gone` record is re-checked against the terminal client immediately before it is written, then saved as a copy with its new state, `ended_at` and `end_note`; its `claude_alive` flag is cleared, its monitor is stopped, and the usual state-change handling runs as for any other state change. The record, its `output.log` and its project folder are kept. `live`, `foreign` and already final records are left alone.
- **Folders.** Each `<data_dir>/sessions/<id>/session.json` still saying one of those four states is judged. When the daemon holds a record for the id, the record decides: a live, foreign or still-gone record leaves the folder alone, and a final record has its state, `ended_at` and `end_note` copied in. When the daemon holds no record (never stored, or archived), the folder is judged by its own saved fields: it is left alone while its terminal pane exists or its recorded subprocess still runs the task, and a folder from another host is never judged; otherwise it is finalised from the tail of its own `output.log` by the rule above. Only `session.json` is rewritten, through a temporary file and a rename; every other file in the folder stays as it was. A `session.json` that cannot be read or parsed is skipped and counted, and never stops the pass.

Both parts take one terminal listing. When it fails for any reason other than "no server running", that part finalises nothing. A run keeps one summary in memory, replaced by the next run: the time, the number of records and folders finalised, the number left as they were, and whether the listing worked for both parts. A run that finalises anything writes one `[finalise]` line to the daemon journal with the two counts and nothing else; a run that finalises nothing is silent. The finaliser loop runs once as soon as the daemon has resumed its sessions, then after every interval. The interval is the setting `session.finalise_interval_minutes` (whole minutes, default 10). It is read again on each cycle, so a change applies without a restart; zero turns scheduled runs off (the loop re-reads it once a minute) and the start-up run still happens. A negative value in the config file falls back to 10, and a negative value sent to the config API is ignored. The loop ends when the daemon shuts down.

Set the interval from the Settings page (General, **Sessions**, *Session finalise interval (min)*), with `datawatch config set session.finalise_interval_minutes <minutes>`, with the `config_set` MCP tool (it needs `mcp.allow_self_config`, which is on by default), with a PUT to `/api/config` (`{"session.finalise_interval_minutes": 5}`), from chat with `configure session.finalise_interval_minutes=5`, or in the `session:` block of `config.yaml` (see `config-reference.yaml`). `GET /api/config` returns the current value under `session.finalise_interval_minutes`.

> **Operator review.** The daemon now starts the finaliser, so gone records and folders are finalised and carry `ended_at` and `end_note`. One thing is not finished and three need a look from you:
>
> - **Nothing shows the last run (not finished).** The summary of the last run is kept in memory only. No REST endpoint, MCP tool, CLI command, chat command or part of the PWA returns it, and the PWA does not yet show `end_note` on a session (the string `Process gone, finalised` is in all five language files but nothing uses it yet). The only trace of a run is the `[finalise]` line in the daemon journal, written when a run finalises something.
> - **Check that a session you are still using is never finalised.** Chat-mode and other non-pane sessions are not registered as runners yet, so only subprocess sessions count as held by a runner. Watch the journal for `[finalise]` lines after the first scheduled run on a busy daemon, and look at any session you attached to by hand.
> - **Check the notifications.** A finalised record goes through the usual state-change handling, so a `killed` or `complete` record from the finaliser alerts as any session ending does. Confirm that is what you want; setting the interval to 0 stops the scheduled runs but not the start-up run.
> - **Check the first run after a restart.** It runs right after the daemon resumes its sessions, so a session whose pane is only slow to come back could be finalised as `killed` (its output has no completion line). If you see that, tell the maintainers; there is no setting for a start-up delay.
>
> The restart check in [Sessions not resuming after restart](#sessions-not-resuming-after-restart-tmux-sessions-gone) still runs first and still marks a missing pane `failed`. The finaliser never changes a record already in a final state, so it acts on records that check does not reach: a record still `running` after its pane or process went away while the daemon stayed up, and a saved folder the daemon holds no record for.

**Encrypted sessions** (`--secure`). Not covered by this guarantee. At boot the daemon connects the encrypted output pipe again for each session still going (running, waiting for input, rate limited or stalled, with its terminal open), and new output is added to the same `output.log.enc`. What a session prints while the daemon is down is not recorded, so a `pi` run that ends in that time reads `failed`: its success line is not in the log. A stop or restart saves the output the daemon still holds in memory; a daemon that is killed or crashes, or that restarts after a scheduled auto-update, can lose up to 4 KB per session.

**Long task text and no-override restarts.** Restarting a session is no longer limited by how long its task text is. The claude-code backend, and the aider and goose-prompt one-shot paths, deliver the task through a scratch file that the typed command reads, so the full text is not typed inline. A no-override restart of a resumed conversation therefore no longer resends the original task. If a tmux command still fails, the returned and logged error now carries tmux's own stderr text (for example `command too long`) instead of a bare exit status.

#### The restart matrix

`scripts/restart-matrix.sh` is the test that enforces the table above. It puts one unit of autonomous work into each of fourteen states, restarts a sandbox daemon, and records session ids, process ids, retry counts, duplicates, lost output and work redone, before and after. Each state runs against its own throwaway daemon (generated config, own data dir, free ports, TLS off, own multiplexer socket directory). The server token is always on: each sandbox gets its own throwaway token, in its config and on every API and WebSocket call, and a start or restart fails unless the daemon refuses a call without it and accepts one with it. It refuses to start when a target matches the production daemon, its ports or its data directory, and it never touches them. No real model is used: planner, worker, verifier and guardrail judge are one fake backend, so the matrix measures the daemon's restart handling, not model behaviour.

```bash
scripts/restart-matrix.sh --list                      # state names
scripts/restart-matrix.sh --strict                    # exit 1 if any state fails
scripts/restart-matrix.sh --strict --only worker-running,scheduled-due
RM_KILL_MODE=process scripts/restart-matrix.sh --only verify-script   # daemon pid only
```

Set `DATAWATCH_BIN` to a daemon binary built from the tree under test. A full run takes about 25 minutes. The per-state result, the measured cells and the open choices are in `docs/plans/restart-matrix-findings.md`.

`scripts/release-smoke.sh` runs the matrix as section 80, in its own sandboxes and never against production.

When the smoke targets an external daemon (`DW_BASE`), it also upserts its run at that daemon's smoke progress endpoint (`/api/smoke/progress`, the one the card polls), so the dashboard Smoke Run card shows the run on the daemon an operator watches. A default run's throwaway test daemon is not posted.

It runs `--strict` for **every** state the matrix lists, once with a clean stop and once with a hard kill (`RM_STOP_SIGNAL=KILL`), and skips none: a state that does not survive fails the section. `SMOKE_RESTART_SIGNALS=TERM` runs the clean stop only, `SMOKE_RESTART_MATRIX=0` turns the section off, and `SMOKE_RESTART_TIMEOUT` bounds each run (default 900 seconds). `scripts/restart-matrix.sh` also takes `RM_LAYOUT=service`, which runs the sandbox daemon and its multiplexer server as throwaway user units with their own limits. The table above predates the planning states; take current results from a run.

**Confirming on a live daemon.** `TestBL462_DaemonRestartSurvivesLive` in `internal/session/restart_safety_live_test.go` restarts a daemon and checks that a live probe session survives it. It is skipped unless `DW_LIVE_RESTART_TEST=1` is set, so `go test ./...` does not run it. It needs `DW_BASE` set to the daemon under test, and it must run on the daemon's host with the same `TMUX_TMPDIR`. The default restart path is `systemctl --user restart datawatch`. Use `DW_LIVE_RESTART_CMD` only for a sandbox daemon that systemd does not manage. Run it against a sandbox, never against production.

**Still to review (operator).** The following are decided, not yet verified fact:

1. **Planning on a live daemon.** The planning boot path is covered by deterministic tests and by the sandbox matrix states (`planning`, `planning-done-while-down`, `planning-cut-off`, `planning-between-rounds`, `planning-repeated`, `plan-review-running`, `random-moments`). No live deploy restart has confirmed it yet.
4. **Verification scripts, final gates, and the in-flight verifier.** Fixed in this tree and no longer an open choice: scripts run detached with durable run records (boot waits on a live one, consumes an ended one, or runs once if nothing usable survives, and retires any undelivered run from an earlier attempt first), and a live in-flight verifier whose agent started is adopted. Release check 80 runs those matrix states on sandbox daemons with the shipped `KillMode=process`, none skipped. One case is open: a verdict left by a verifier that ended while the daemon was down is not reused unless git ignores `.verify-output-*.json`, so the verifier runs again (see [restart-with-work-running.md](howto/restart-with-work-running.md#verifying-judging-and-verification-scripts)). Still owed: confirm on the in-use build that a restart neither re-runs a still-running verification script nor starts a second verifier.
4. **The restart force guard.** The refusal of a non-forced restart while work would be interrupted, and the forced paths on each surface — `POST /api/restart?force=true` (or a `{"force": true}` body), `datawatch restart --force`, `restart_daemon` with `force=true`, and `restart force` on the messaging channel — are in the tree and unit-tested, but a live confirmation on the build in use that each surface refuses while work runs, that a forced restart then still applies `autonomous.restart_policy`, and that the Web UI's non-forcing Restart button reports the refusal, is still owed.
5. **The gate drain wait.** The wait for running final gates (`autonomous.gate_drain_minutes`, default 10, 0 = off), the `running_gates` report fields and the `gates_waited` / `gates_interrupted` restart answer are in the tree, unit-tested and covered by fake-based scenario tests (`internal/autonomous/gate_restart_scenarios_test.go`: gate survives a restart and re-attaches, the drain waits and times out, the restart retry runs once, a late kill is a failure), but those tests use a temp project, a fake gate script and a fake clock; no live restart with a gate running has confirmed that the daemon waits, exits at the limit with the gate still running, and that the gate re-attaches at the next start. Decide whether 10 minutes suits your longest final gate; a gate longer than the setting is left running, not stopped.

#### Long prompts in the matrix sandbox

The matrix sandbox uses the fake shell backend with a script path. A long decompose prompt therefore reaches the sandbox without a launch error, even when it is longer than the tmux send-keys limit. The script receives the task text as a file; see [Shell tasks longer than the send-keys limit](llm-backends.md#shell-tasks-longer-than-the-send-keys-limit).

### Capacity fall-through

`autonomous.capacity_fallthrough` is off by default. It is read live, so changing it needs no restart: tasks already waiting for capacity pick up a change on their next wait pass (about a second). Turning it off does not move a task already admitted on an alternate. To see what happened, query `audit_query` for `autonomous_capacity_admitted` entries with `fall_through` set. Review before turning it on: fall-through can move an explicitly chosen backend's task to another backend, which changes cost and model. See [howto/automata-capacity.md](howto/automata-capacity.md#pool-fall-through).

### Daemon restart and in-flight Automata

Automata (PRDs) do **not** silently resume across a daemon restart. The daemon only auto-resumes a PRD that was in `running` state when it stopped, and only if that work still looks fresh: the PRD's newest recorded activity must be within `autonomous.resume_max_age_seconds` (default 3600 — one hour; set `0` to never auto-resume, `-1` for no age limit), and the PRD's project directory must still exist on disk (a removed temp workspace means the work cannot continue in place). A PRD that fails either check is **parked**: it is set to `blocked` with a plain-English reason, an operator alert is raised, and it does **not** run. A PRD still in `planning` state (decompose in flight when the daemon stopped) is no longer reset to `draft`: at boot the daemon re-attaches a reader to the live planner session and its output file, ingests the complete plan if the planner session ended, and restarts planning once if nothing usable survives — the operator decision (2026-11-08) is recorded in [plans/restart-matrix-findings.md](plans/restart-matrix-findings.md) and the plan then proceeds to review as usual. A `failed` PRD is recovered only when all of its failed tasks were killed by the daemon with no recorded result.

**What the startup log says.** Each decision is printed as it happens and summarized at the end:

```
[autonomous] boot-resume: prd=a1b2c3 resumed age=412s reason=last activity 412 seconds ago is within the 3600-second resume limit and its project directory still exists
[autonomous] boot-resume: prd=d4e5f6 parked age=86400s reason=last activity was 86400 seconds ago ...
[autonomous] boot-resume: resumed 1, parked 1
```

**Seeing what the last restart did.** The per-PRD boot-resume report for the current boot — outcome (`resumed` or `parked`), activity age in seconds, and the reason — is on the loop status: `GET /api/autonomous/status` (field `boot_resume`), the same data `datawatch autonomous status` prints, and as the `boot_resume` array on the loop-state JSON. A parked PRD also shows its reason as its blocked reason on its card in the PWA Automata view.

**Resuming a parked PRD by hand.**

1. Read the blocked reason first (PWA Automata card, or the `boot_resume` entry above). It names exactly why the PRD was held.
2. If the reason is a missing project directory but the project still exists at another path, re-point the PRD at the live directory (PRD settings in the PWA detail view) — the gate checks the directory at startup only, but the executor also needs it to exist while the work runs.
3. Open the blocked PRD in the PWA and use **Retry** on the stopped task(s) in its stories. Retrying a failed or blocked task is allowed while the PRD is blocked, re-queues it to pending, moves the PRD back to `running`, and the executor picks it up — completed work is kept.
4. From a bare daemon or a shell, kick the executor the same way: `datawatch autonomous prd-run <id>` (`POST /api/autonomous/prds/<id>/run`) once the PRD is back in a runnable state.
5. If the work is stale or no longer wanted, or the project directory is genuinely gone, do not resume: cancel the PRD (PWA or `DELETE /api/autonomous/prds/<id>`) so it stops showing as blocked.

If you routinely see PRDs parked for age, either raise `autonomous.resume_max_age_seconds` (or set it to `-1`) or resume them by hand within the window; if they are parked for the missing-directory reason, the projects were in a temp location that did not survive the restart — give long-running Automata a stable project directory.

**Orphan worker sessions.** The orphan sweep never ends a live task worker session that a non-terminal task is bound to, so a worker that is still working on its task keeps running through a restart and through the sweep. Sessions are matched by their short id on both sides, so the id form the session list reports does not matter. A live worker that no non-terminal task is bound to is reported the first time the sweep sees it and is ended only after it has stayed unbound longer than `autonomous.orphan_grace_seconds` (default `300`; unset or `0` uses the default). The grace period is measured from when the sweep first saw the session, so a worker that gets bound to a task again within the period is left alone. When the session list and the tasks store session ids in different forms, the sweep logs one line that starts `orphan-sweep: session id form check:` and names both forms with an example of each. The line is logged at most once per daemon run, so it can appear again after a restart. It is a self-check only: it does not change which sessions are ended, and on its own it is not a reason to stop the daemon.

**Stuck Automaton.** An Automaton that stays `running` with every task finished, no live worker, verifier or guardrail session and no executor is caught by the stuck-running watchdog. After `autonomous.stuck_running_seconds` (default `900`; `0` or a negative value uses the default) it re-runs the completion rollup once, which is a normal completion review (a moved branch head or edited rules text means a new review, and a `pass` or `warn` completes the Automaton; an unchanged head reuses the stored verdict and records a `guardrail_reuse` entry); when every task is completed or cancelled (at least one completed) that first step is an advance: it records a `stuck_running_cancelled_advance` decision naming the skipped cancelled tasks and runs the completion review without touching any session; if the Automaton is still stuck after a second full bound it moves to `blocked`, with a `stuck_running_blocked` decision, an `autonomous_stuck_running_blocked` audit entry and the status event. The bound is read on every pass, so changing it needs no restart. See [autonomous recovery](howto/autonomous-recovery.md#stuck-running-watchdog).

**Compute node of a surviving worker.** When the daemon restarts, a surviving pi-prompt worker is re-adopted on the compute node it was placed on. The node comes from the node recorded when the worker was placed. When none was recorded, it comes from the worker's own endpoint, matched against the compute node's address field - never from the worker's name and never from a DNS lookup. The node pools therefore show one worker per node before and after a restart. A worker whose node cannot be determined holds no node. It is shown as `node_unknown` on its lease in `GET /api/capacity` (also in `capacity_status` over MCP, and as `node unknown` in the status text) instead of being counted on a default node. If you see it, check the compute node's address field.

### What the supervisor loop closes, and when

The supervisor loop's `close_finished_records` step (on by default) closes the records of Automata that reached a terminal state, once per idle pass. What it closes, and when:

- **Completed and rejected** Automata are archived on the next idle pass. There is no grace for them.
- **Cancelled** Automata are archived only after the grace `autonomous.archive_grace_minutes` has passed since their most recent cancel. The default is 60; set `0` to archive at once. (The older `supervisor_loop.archive_cancelled_after_minutes` key is still accepted on every surface, but it no longer drives the step.) The grace exists so a cancelled branch can still be inspected, or re-cancelled to push the archive back, before the record disappears — re-cancelling moves the start of the grace to the latest cancel.
- **A finished Automaton — completed, rejected or cancelled — whose branch holds commits that are not on the base branch** (main when no base branch is set) is **never archived by the loop**, no matter how long the grace has passed. It stays until you archive it, its work is merged, or its branch is deleted. The check is read-only and conservative: when it cannot determine the branch's state (no base repository, a git error, or an unknown comparison) it keeps the record — only a branch that is gone, or a branch with nothing ahead of base, lets the record go. For completed and rejected Automata you can release that guard with `autonomous.archive_keep_unmerged: false` (unset reads `true`); a cancelled Automaton keeps its guard either way (see *Keep unmerged branch work on archive* below).

Your own archive is unaffected by the grace rules above and works at any time, from any surface — but it is refused, like the loop's, while the Automaton's **landing record** is still `pending` and its branch has not landed (a branch whose tip is an ancestor of the default branch, by `merge-base --is-ancestor`, and holds a recorded commit of one of its tasks that is not cancelled, counts as landed whether it was merged by the pipeline, the shipped record call or by hand: the check passes and the record is updated to `landed` with the merge commit; a branch with commits not in the default branch stays not landed and archive is still refused; the branch must have shipped, or keep or drop recorded for its landing; see *Automaton worktree cleanup* below). The two paths are told apart on the record: a loop archive is recorded with the actor `supervisor-loop`, an operator archive with the actor `operator`. The step's run record says what a pass did: how many finished records it closed, how many cancelled Automata it held within the grace, and how many it kept for unmerged branch work, split by the state kept (cancelled, completed, rejected). See [the supervisor loop how-to](howto/supervisor-loop.md) for every step and setting.

### Data compatibility

datawatch data files (the session records under `sessions.d/` — the legacy single `sessions.json` is read only for migration — and `schedule.json`, `commands.json`, `filters.json`, `alerts.json`) use a flat JSON schema. Fields are added forwards-compatibly; the daemon ignores unknown fields from older schema versions.

**Encrypted stores (`--secure` mode):** The encryption formats (`DWDAT2\n` XChaCha20-Poly1305 and legacy `DWDAT1\n` AES-256-GCM) are stable. The derived key (Argon2id with salt embedded in config header) is deterministic — the same password always yields the same key across versions. Upgrading does not require re-encrypting data files. Legacy v1 files are read transparently.

### Rolling back

If you need to downgrade:

```bash
# Install a specific version
go install github.com/dmz006/datawatch/cmd/datawatch@v0.3.0

# Restart
datawatch start
```

Data files written by a newer version are generally readable by older versions (unknown fields are dropped). Exception: if a major version bump explicitly changes the schema, the CHANGELOG will note it.

---

## 3. CLI Session Management (without Signal)

All Signal commands are also available directly from the CLI. These commands connect to the local daemon's data directory and do not require Signal connectivity.

```bash
# List all sessions with status (shows name, backend, state)
datawatch session list

# Start a new claude-code session (uses current directory)
datawatch session new "build a REST API in Go"

# Start with a name, explicit directory, and backend
datawatch session new --name "api work" --dir ~/projects/api --backend aider "build a REST API"

# Name the model (and optionally effort) for a claude-code session
datawatch session new --model sonnet --effort normal "build a REST API"

# Show recent output from a session
datawatch session status a3f2

# Get the last 50 lines of output
datawatch session tail a3f2 --lines 50

# Send input to a session waiting for a prompt
datawatch session send a3f2 "yes, continue"

# Rename a session at any time
datawatch session rename a3f2 "api refactor"

# Terminate a session
datawatch session kill a3f2

# Kill all running sessions on this host
datawatch session stop-all

# Print the tmux attach command for a session
datawatch session attach a3f2
# Prints: tmux attach -t cs-myhost-a3f2
# (or TMUX_TMPDIR=~/.datawatch/tmux tmux attach -t cs-myhost-a3f2 when
# sessions run on the dedicated datawatch-tmux.service socket)
# Run that command to get a full terminal in the session
```

The `--config` flag works with all session subcommands:

```bash
datawatch session list --config /path/to/config.yaml
```

**A claude-code start must name a model.** Under the explicit-model policy the daemon will not launch a `claude-code` session with no model set — it refuses before any tracker, session record or tmux pane is created, and never runs the session under the operator's account default (which on some installs is a premium, Opus-class model). A direct start with no model of its own resolves one first: the request's model, then the LLM row's model, then the global autonomous planning model when its backend is `claude-code`; the refusal fires only when all are empty, and its message lists every place a model can be named. Start with an LLM entry that names the model (`--llm`), for example a registry entry whose backend is `claude-code` and whose model is `sonnet` or `haiku`; a model named this way is the one the session record shows and the one passed to the CLI as `--model`. Other backends are unaffected. See [howto/explicit-model-policy.md](howto/explicit-model-policy.md).

### Command Library

```bash
# Save a named reusable command
datawatch cmd add approve "yes"
datawatch cmd add deny "no"
datawatch cmd add skip "skip"

# List all saved commands
datawatch cmd list

# Delete a saved command
datawatch cmd delete approve
```

Saved commands are stored at `~/.datawatch/commands.json` and can be referenced in sessions by name.

### Seeding Defaults

```bash
# Pre-populate default commands and output filters
datawatch seed
```

`datawatch seed` writes a curated set of common commands and output filter rules to
`commands.json` and `filters.json`. It is safe to run on an existing installation —
it only adds entries that do not already exist.

---

## 4. Configuration

Full `~/.datawatch/config.yaml` with all fields and example values:

```yaml
# Identifies this machine in Signal messages and session IDs.
# Auto-detected from OS hostname if not set.
hostname: hal9000

# Root directory for sessions.json, logs/, and config.
# Default: ~/.datawatch
data_dir: ~/.datawatch

signal:
  # Your Signal phone number in E.164 format.
  account_number: +12125551234

  # Signal group ID in base64 format.
  # Get it from: signal-cli -u +12125551234 listGroups
  group_id: abc123base64groupid==

  # signal-cli data directory containing account keys and identity.
  # Default: ~/.local/share/signal-cli
  config_dir: ~/.local/share/signal-cli

  # Name shown in Signal's Settings → Linked Devices list.
  # Default: hostname
  device_name: hal9000

session:
  # Maximum number of concurrent claude-code sessions.
  # Default: 10
  max_sessions: 10

  # Seconds of idle output before declaring a session is waiting for input.
  # Lower values = faster detection; higher values = fewer false positives.
  # Default: 10
  input_idle_timeout: 10
  liveness_window_seconds: 120          # 0 = built-in default (120); negative refused
  liveness_idle_timeout_overrides: {}   # e.g. {pi: 30, goose: 0}; unknown backend names refused

  # Default number of lines returned by tail and status commands.
  # Default: 20
  tail_lines: 20

  # Path to the claude-code binary. Can be an absolute path or a PATH-relative name.
  # Default: claude
  claude_code_bin: /usr/local/bin/claude

  # Active LLM backend. Must match a registered backend name.
  # Available: claude-code, aider, goose, gemini, opencode, shell
  # Default: claude-code
  llm_backend: claude-code

  # Default project directory for sessions started via messaging commands.
  # Sessions started via CLI or PWA use the directory selected at session creation.
  # Default: ~/.datawatch/workspace
  default_project_dir: ~/projects

  # Pass --dangerously-skip-permissions to claude-code, bypassing permission prompts.
  # Useful for headless/unattended sessions. Use with caution.
  # Default: false
  skip_permissions: false

  # Claude Code interstitial-prompt dismissal (the “Want to autocompact at 400k
  # tokens instead?” question and other recognised safe-to-dismiss prompts).
  # Master switch: when false datawatch never sends a key for these prompts.
  # Default: true
  dismiss_ui_prompts: true

  # Seconds to wait after a prompt is recognised before sending the safe
  # dismissal key (Esc, never Enter on a choice). 0 = send at once.
  # Default: 5
  ui_prompt_dismiss_delay_seconds: 5

  # Seconds after the last dismissal key before another key may be sent for
  # the same still-visible prompt. Default: 30
  ui_prompt_clear_bound_seconds: 30

  # How many dismissal keys to try before flagging the session to the
  # operator (question channel). Default: 2
  ui_prompt_max_attempts: 2

  # Kill all active sessions when the daemon exits (SIGINT/SIGTERM).
  # If false, sessions continue running in tmux after the daemon stops.
  # An Automaton worker ended this way is settled from records at the next
  # start (docs/howto/restart-with-work-running.md, "A worker a restart cut off").
  # Default: false
  kill_sessions_on_exit: false

  # Restrict the web UI file browser to this directory tree.
  # Users cannot navigate above this path when choosing a project directory.
  # Leave empty to allow browsing the entire filesystem.
  # Default: "" (no restriction)
  root_path: ~/projects

update:
  # Enable automatic background updates.
  # When enabled, the daemon checks for a new release on the configured schedule
  # and replaces the running binary in-place.
  # Default: false
  enabled: false

  # How often to check for updates. Options: hourly, daily, weekly.
  # Default: daily
  schedule: daily

  # Time of day to perform the update check (24-hour HH:MM).
  # Only used when schedule is "daily" or "weekly".
  # Default: "03:00"
  time_of_day: "03:00"

server:
  # Enable the HTTP/WebSocket server for the PWA.
  # Default: true
  enabled: true

  # Bind address. Use 0.0.0.0 for all interfaces (including Tailscale).
  # Use a specific IP to bind only on that interface.
  # Default: 0.0.0.0
  host: 0.0.0.0

  # HTTP/WebSocket listen port.
  # Default: 8080
  port: 8080

  # Optional bearer token for PWA authentication.
  # Empty string = no authentication (rely on Tailscale for network security).
  # Default: "" (no auth)
  token: ""

  # Optional TLS certificate path.
  # Leave empty for plain HTTP (Tailscale provides encryption at the network layer).
  tls_cert: ""

  # Optional TLS key path.
  tls_key: ""

mcp:
  # Enable MCP server (stdio transport) for Cursor, Claude Desktop, VS Code.
  # Default: true
  enabled: true

  # Enable HTTP/SSE transport for remote AI clients.
  # Default: false
  sse_enabled: false

  # Bind address for the SSE server.
  # Default: 127.0.0.1 (localhost only — set to 0.0.0.0 for remote AI agents)
  sse_host: "127.0.0.1"

  # Listen port for the SSE server.
  # Default: 8081
  sse_port: 8081

  # Public base URL advertised to SSE clients (the "endpoint" event).
  # Set when sse_host is localhost behind a TLS-terminating reverse proxy.
  # Default: "" (advertise <scheme>://<sse_host>:<sse_port>)
  public_url: ""

  # Bearer token for SSE connections. Empty = no auth.
  # Default: ""
  token: ""

  tls_enabled: false
  tls_auto_generate: true

  # Maximum retries when a per-session MCP channel server fails to connect.
  # The daemon retries with exponential backoff before marking the channel unavailable.
  # Default: 3
  max_retries: 3

dns_channel:
  # Enable the DNS covert channel backend.
  # Default: false
  enabled: false

  # Operating mode: "server" (authoritative DNS) or "client" (query via resolver).
  mode: server

  # Domain name for DNS queries. Must match your DNS zone delegation.
  domain: ctl.example.com

  # Server: bind address for the DNS server.
  # Default: ":53"
  listen: ":15353"

  # Client: upstream resolver address (IP:port).
  upstream: "8.8.8.8:53"

  # Shared secret for HMAC-SHA256 query authentication.
  # Must match on both server and client.
  secret: "your-shared-secret-here"

  # Response TTL in seconds. 0 = non-cacheable.
  # Default: 0
  ttl: 0

  # Maximum response size in bytes.
  # Default: 512
  max_response_size: 512

  # Client polling interval (Go duration string).
  # Default: "5s"
  poll_interval: "5s"

  # Per-IP rate limit: max queries per IP per minute.
  # Default: 30. Set to -1 to disable.
  rate_limit: 30

servers:
  # Remote datawatch server connections. Added via: datawatch setup server
  # Use --server <name> flag to target a specific remote server.
  - name: ""         # Short identifier, e.g. "nas" or "workstation"
    url: ""          # Base URL of the remote instance, e.g. http://203.0.113.10:8080
    token: ""        # Bearer token for that remote server
    enabled: true
```

### Session liveness keys

`session.liveness_window_seconds` (default 120; `0` means the default) is how long an
alive print-mode worker may stay silent before its session shows `stalled`.
`session.liveness_idle_timeout_overrides` maps a backend name or family to its
input-idle timeout in seconds; an explicit `0` turns the silence flip off for that
backend, and an unknown backend name or a negative value is refused. Both keys are
carried by the YAML file, REST config routes, MCP `config_set`, `datawatch config set`,
the comm `configure` command and the web Settings page. See `docs/backend-state.md`.

```bash
datawatch config set session.liveness_window_seconds 180
datawatch config set session.liveness_idle_timeout_overrides '{"pi": 30, "goose": 0}'
```


**Note on `--secure` mode:** When started with `datawatch --secure start`, the
config file (`DWATCH3`) and a defined set of data stores are encrypted with
XChaCha20-Poly1305: the session records in `sessions.d/` and the session archive,
`schedule.json`, `commands.json`, `filters.json`, `alerts.json`, the federation,
compute, LLM, skills and channel-routing registries, plan records, session output
(`output.log.enc`), the application log and the memory `content` and `summary`
fields. **It is not every file.** Token and credential files, the Automaton store,
spend files, the tracker files in each session folder, audit and trace logs and
the TLS private keys are still plain, and a running secure daemon appears to write
`config.yaml` back unencrypted after a runtime settings change (found by reading
the code, not yet reproduced). The encryption key is derived from your passphrase
using Argon2id with a salt embedded in the encrypted config header. Set the
`DATAWATCH_SECURE_PASSWORD` environment variable for non-interactive restarts; it
is then readable by the same user through the process environment. Use disk-level
encryption for anything `--secure` does not cover. See
[docs/encryption.md](encryption.md) for the full list and the
[encryption audit](plans/2026-11-13-encryption-audit.md) for the evidence.

**Minimum viable config** (everything else uses defaults):

```yaml
signal:
  account_number: +12125551234
  group_id: abc123base64groupid==
```

### Task scope lint

Before an Automaton task spawns, the scope lint checks the task's spec and
planned files against the Automaton's read and write directories. Set the mode
with `autonomous.scope_lint` in the config file, in the PWA under Settings →
Automate → Task scope lint, or with `autonomous_config_set` over MCP.

| Mode | What it does |
|---|---|
| `off` | Skips the lint. No problems are recorded, and no scope warnings are produced at plan time. |
| `warn` | Lints the task and records each problem as a `scope_lint_warn` decision, then spawns the task anyway. |
| `enforce` | Blocks the task with a `scope:` error and does not spawn it. This is the default. |

An empty or unrecognised value is treated as `enforce`, so an existing
configuration keeps blocking.

**Placeholder and quoted patterns are never flagged.** In every mode the lint
ignores template and glob syntax (`<name>`, `{x}`, `*`, `$NAME`, `~user`) and a
path that sits inside a quoted search pattern, such as `grep '/home/<user>/.ssh'`.
A task that only mentions such text is not blocked.

**Remedies.** A lint message names the token, the line and one of two fixes:

- *A spec path outside the allowed directories:* edit the task spec to remove
  or quote the path, or widen the PRD read dirs if the task really needs to
  read it.
- *A planned file outside the writable directories:* remove the file from the
  task's files, or widen the PRD write dirs.

**Failed Automatons.** When a task fails only because the scope lint rejected
its spec, the failed Automaton still accepts a spec edit for that one task. Use
the task spec edit surface (`autonomous_prd_edit_task` over MCP, or the
`edit_task` REST route). Correct the spec, then retry the task. You do not need to
widen the PRD dirs or recreate the Automaton. Other failed tasks, and completed
tasks in any status, stay locked.

---

### Usage calculator

The usage calculator advises how many lanes the weekly provider allowance can
carry. It never stops or slows a lane. Keys live under `usage.calculator.`;
`usage.calculator.variant` (kept for compatibility; the PWA now always draws the one usage calculator card with its three graphs),
`policy`, `safety_points` (default 5), `cost_per_task_points`, `baseline_per_24h`,
`max_lanes`, `reset_weekday`, `reset_time`, `reset_zone` (a zone name, never a
fixed offset) and `keeper` (the federation peer that keeps the shared
readings). Settings apply without a restart.

| Method | How |
|--------|-----|
| **YAML config** | `usage.calculator.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch config set usage.calculator.<key> <value>`; `datawatch usage advice` |
| **Web UI** | The usage page (one card: a verdict sentence and three fixed-size graphs — weekly allowance, pace line, burn per day), the same three graphs on the Resources sub-tab and as dashboard cards; every setting is in Settings → General → Automata |
| **REST API** | `PUT /api/config` with `{"usage.calculator.<key>": value}`; `GET /api/usage/advice` |
| **Comm channel** | `configure usage.calculator.<key>=<value>`; `usage advice` |

See [howto/usage-calculator.md](howto/usage-calculator.md).

Automatic lane count (`usage.calculator.auto_lanes`, off by default) is the
opt-in that lets the daemon apply the advice itself: a loop that runs at daemon
start and hourly sets the Claude lanes' in-flight cap to the advice's lanes
plus one per open Automaton at or above `auto_lanes_special_priority` (default
1), never more than the week average allows (see
[what special items still do](howto/usage-calculator.md#automatic-lane-count)),
never above `auto_lanes_max` (1 to 8, default 2) and never below one —
`datawatch usage auto-lanes status` / `set`, or `GET /api/usage/autolanes`.

### Automata Resources restyle: operator review

The Resources, Progress and costs and Housekeeping sub-tabs of Settings → Automata
now use one card style. No setting, endpoint, CLI verb, MCP tool or comm verb
changed. Before relying on the restyle, check each sub-tab by eye and in the
four non-English locales (de, es, fr, ja): a raw translation key on screen is a
missing translation and a defect. The full checklist is in
[howto/automata-resources.md](howto/automata-resources.md#operator-review-after-the-restyle).
Nothing in this review changes a setting.

### Burn guard

The burn guard compares the projected weekly burn with the usage calculator's
pace line every `interval_minutes` (or the entry's own plan and target) and,
while the projection runs over by more than `margin_points`, applies a ladder of
responses (`lower_inflight`, `route_entry`, `route_cheaper_model`,
`hold_entry`; the legacy first-version names `route_pi_prompt` and `hold_claude`
are still accepted and normalize to the entry names) and steps back when the
projection is under the line. By default it guards one entry, `claude-code`;
`usage.burn_guard.entries` guards any number of paid LLM entries, each with its
own `usage_source`, `plan` (`flat` or `metered`), `period_target`, `model`,
`ladder`, `held_models`, `route_to`, `route_cheaper_model` and `points_per_usd`.
Keys live under `usage.burn_guard.`: `enabled` (default true),
`interval_minutes` (60), `margin_points` (2), `ladder` (default
`lower_inflight`, `route_entry`, `hold_entry`), `step_back` (true),
`max_projection_gap_points` (25; 0 never compares the guard and advice
projections, 0 to 100),
`ask_on_change` (false: the guard alerts once per change and raises no question;
true: it also keeps at most one open question),
`cache_write_points_per_million` (0.373), `cache_read_points_per_million`
(0.0069), `refit_on_reading` (true), `effort_ceiling` and `retry_limit_claude`
(2), and `entries` (unset: the single `claude-code` entry above). Settings
apply without a restart. The effort ceiling is set per Automation,
not through the config keys. The guard acts on an entry when its [billing
mode](#llm-billing-mode) is `allowance` (the default for `claude-code`) or the
entry has a dollar budget; for an `api` or `local` entry without one it releases
its rungs and reports `off`. See [howto/burn-guard.md](howto/burn-guard.md#which-llms-it-guards).

The **pace_line policy** for the weekly and the window usage sits beside the ladder in the same block: `mode` (`off`, `shadow`, `on`; an unset mode reads `shadow` — shadow first, then on), `week_tolerance` (default 2, whole number 0 to 10; how many points the week reading may run over the pace line and still be ok), `points_to_week_factor` (default 1.3, 1 to 10; one point of ledger burn counts as this many points of the weekly allowance), `window_percent_per_point` (default 4, 1 to 25; one point burned is this percent of the current window), `window_stop_percent` (default 85, 50 to 95; a window is over at this percent used) and `reading_freshness_minutes` (default 60, whole number 1 to 1440; a reading older than this is stale and the guard asks for a fresh one). The window anchors are fixed behavior, not a setting: windows end at 02:00, 07:00 and 12:00, then every 5 hours. All six keys are readable and writable on the same surfaces as the rest of the block, and one invalid value rejects the whole change, leaving the stored settings unchanged. In mode `on` the policy holds new work at the window pause line and at the weekly pace line, lifts the hold when the reading drops or the window or the week resets, and never holds running work, operator sessions or supervisor sessions; the default mode `shadow` computes and records each decision with its evidence in the `pace` block of the guard status and in `burn_guard_pace.jsonl` without touching admission. See [the policy's full description](howto/burn-guard.md#the-pace_line-policy-the-weekly-and-window-guard).

| Method | How |
|--------|-----|
| **YAML config** | `usage.burn_guard.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch config set usage.burn_guard.<key> <value>`; `datawatch usage burn-guard status|run|config`; `datawatch automation set-effort-ceiling <id> docs=low` |
| **Web UI** | Settings → General → Automata → Usage burn guard (the burn guard card on the usage page is read-only and links there); the **Burn guard** stat card on the usage page and in the Monitor panel |
| **REST API** | `PUT /api/config` with `{"usage.burn_guard.<key>": value}`; `GET /api/usage/burn-guard`, `GET`/`PUT /api/usage/burn-guard/config`, `POST /api/usage/burn-guard/run` |
| **MCP** | `burn_guard_*` tools; `automation_set_effort_ceiling` |
| **Comm channel** | `configure usage.burn_guard.<key>=<value>`; `usage burn-guard`; `automation set-effort-ceiling` |

See [howto/burn-guard.md](howto/burn-guard.md).

### Agent tracing

Tracing records what agents did: tool calls and results, model requests, state
changes, capability and permission decisions, loop warnings and errors, for every
backend, in a store under the data directory. It is on at the `summary` level by
default and only records; it never changes how an agent runs. Keys live under
`tracing.`: `mode` (`off`, `summary` default, `full`), `arg_cap_bytes` (512),
`retention_days` (0 = keep forever, the default; a positive number of days
has the daemon prune once a day) and `backends` (per-backend on/off; a backend
not listed is on). An invalid value is refused with an error naming the
allowed values. Deleting a session also deletes its trace — matched on the
exact session id, best effort (a trace error is logged, never fails the
deletion); ended, killed or archived sessions keep their trace.

Watch it on the Monitor tab (Tracing card: stored sessions and events, error
events, events written, failed writes, pruned by retention, last event age), at
`GET /api/trace/stats`, in the `trace_*` fields of `GET /api/stats` and in the
Prometheus series `datawatch_trace_events_total`, `datawatch_trace_append_errors_total`,
`datawatch_trace_stored_events` and `datawatch_trace_stored_sessions`. A rising
failed-write count means the trace folder is not writable or the disk is full.

| Method | How |
|--------|-----|
| **YAML config** | `tracing.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch config set tracing.<key> <value>`; `datawatch trace session|automaton|rollup|coverage` |
| **Web UI** | Settings > Tracing; the Trace sub-tab under a session's Status tab and the Trace tab of an Automaton; the Tracing card on the Monitor tab |
| **REST API** | `PUT /api/config` with `{"tracing.<key>": value}`; `GET /api/trace/session/{id}`, `/api/trace/automaton/{id}`, `/api/trace/rollup`, `/api/trace/coverage`, `/api/trace/stats` |
| **MCP** | `trace_session`, `trace_automaton`, `trace_rollup`, `trace_coverage`, `trace_stats` |
| **Comm channel** | `trace session <id>`, `trace automaton <id>`, `trace rollup`, `trace coverage`; `configure tracing.<key>=<value>` |

See [howto/agent-tracing.md](howto/agent-tracing.md).

### Cost report

The cost report is a token-first report of the daemon's recorded sessions: for a window and a grouping it counts the sessions and shows tokens in/out first, and a USD estimate only where configured cost rates cover every backend in the group (tokens only, and `rate_configured` false, where a rate is missing). It estimates from rates you configure; it never bills, and where no rate covers a group there is no figure, not a zero. Where a provider has a `usage.billing` profile — e.g. a `bundled_plan` with a `monthly_price` — its rows are labeled **"bundled plan — API-equivalent, not billed"**: the money figure is the API-equivalent (an equivalence, not a charge), with the usage points it represents and its share of the monthly price; providers with no profile read back with the "(assumed)" label and an ordinary estimate. The groupings are `automaton` (the default), `automation`, `backend`, `release` (with `units` — shipped units — per row; work not yet shipped lands under `unreleased`) and `week` (weeks start at `week_start`, Monday or Sunday). An absent `until` is now; an absent `since` is `default_window_days` back (7). The figures rest on the 31-day ledger of recorded sessions — spend older than that is visible only through lifetime totals (`retention_days` and `lifetime_fallback` in the report body). With `include_peer_spend: false` (the default) the report shows your daemon's spend and not what federation peers report. Keys live under `cost_report.`: `default_group_by` (`automaton`), `default_window_days` (7), `show_usd_estimates` (true), `week_start` (`monday`), `include_peer_spend` (false); the billing profiles live under `usage.billing.<provider>.` (see [api/cost.md](api/cost.md#billing-profiles-usagebilling)). Settings apply without a restart; a bad value through a write surface is refused naming the key, and a bad value written by hand into the YAML reads the default. An Automaton's row counts all of its sessions (worker, verification, rules-review, decompose and guardrail sessions, retries included) from a spend ledger that keeps attribution after sessions are deleted, with sessions, tool calls and time beside the tokens; the same row is `cost` on an Automaton read (`GET /api/autonomous/prds/{id}`). Sessions older than this change have no attribution and stay uncounted. The checks status carries an `attribution` object that flags Automaton-launched sessions missing the stamp. The ledger records each session's role (`worker`, `decompose`, `rules_review`, `verification`, `guardrail`, or `other`) and keeps 31 days; a missing row means no activity in the 7-day default window, not zero spend, and spend older than the ledger is reported as unknown. Cache tokens read beside in/out tokens, and on a bundled plan the dollar figure is labeled API-equivalent, not billed. Local-model sessions (pi and ollama) record their own tokens: the daemon reads them from the end of the session's output log (the trailing 4 MB, where the backend wrote its usage counts) and the report shows them as **local tokens**, a unit of their own that is never priced and never added to Claude tokens. A local session whose backend wrote no token counts is shown as not reported (`tokens_not_reported_sessions`), not as zero. **Still to review (operator):** sessions recorded before this change show zero local tokens, and those rows are not backfilled; a session whose output log has rotated or was trimmed past the last 4 MB reads as fewer tokens than it used. The Automaton detail Overview (PWA) and the merge report show the same cost. The operator guide is [howto/cost-report.md](howto/cost-report.md).

| Method | How |
|--------|-----|
| **YAML config** | `cost_report.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch cost report [--group-by automaton\|automation\|backend\|release\|week] [--since <t>] [--until <t>] [--format json]`; `datawatch config set cost_report.<key> <value>` |
| **Web UI** | The **Cost report** card on the dashboard; the **Overview** of an Automaton's detail view (its tokens, time, sessions and tool calls); Settings → Cost Report for the five keys |
| **REST API** | `GET /api/cost/report?group_by=<g>&since=<t>&until=<t>`; `PUT /api/config` with `{"cost_report.<key>": value}`; the block reads back on `GET /api/config` |
| **MCP** | `cost_report` (read-only); `config_set` with `key: cost_report.<key>` |
| **Comm channel** | `cost report [group_by=<g>] [since=<t>] [until=<t>]`; `configure cost_report.<key>=<value>` |

#### Usage charts and the combined usage report

Beside the report, three read-only views draw the same recorded spend and the task attempts over time: **cost over time** (`GET /api/cost/series`, grouped by Automaton, project or model, bucketed by hour or day), **tool usage** (`GET /api/cost/tool-usage`, the same grouping, with a count of tool calls per group and never a tool name, because the ledger records only a count per session) and **retries and failure categories** (`GET /api/cost/failures`, grouped by project, Automation or Automaton, counted per week and per category). The cost view keeps billing units apart exactly as the report does: money is a separate line per unit (dollars on an `api` entry, points and percent on an `allowance` entry, nothing on a `local` entry) and is never added across units; with no rate or monthly price set, or `show_usd_estimates` off, only tokens are drawn. The same 31-day ledger limit applies, and a window that reaches past it reports the spend as unknown, not zero. Retries count each task once and restart when a task is reset, so the figure is a floor. Every failed, stalled or cancelled attempt is given its failure category when it is recorded, and the daemon fills in older blank ones with one background backfill pass at each start (it logs `attempt_category_backfill: report {...}` and is not gated by a setting). An attempt is left `uncategorized` only when it has no end reason, summary or verifier issue; the payload counts those as `uncategorized_attempts`. See [howto/failed-attempt-cost.md](howto/failed-attempt-cost.md#failure-categories).

The combined usage report joins the three bodies: `datawatch cost charts [--group-by <g>] [--window <d>] [--json]`, the comm channel `cost charts [group_by=<g>] [window=<d>]` and the read-only MCP `cost_charts` tool (`analytics:read`). A grouping one view does not know leaves that view on its default and the report says so. The Automata page shows the four titled chart cards (cost over time, tool usage, retries and failure categories, combined report) in the cost area of its **Progress and cost** tab, each with its own controls row — grouping, window, tokens-or-money, plus a **Series** choice (top 5, 10, 20 or All, 10 by default) that draws the chosen groups by total and folds the rest into one **Other** line or row so nothing is dropped; the cost and tool-usage legends show or hide a series in that card without a new request, and series are named by their label, an Automaton's title rather than its id. A card with no data or no view is not drawn and its reason and next action appear at the top of the **Events** tab. There is no new setting: the views read the existing `cost_report.*` keys and each LLM entry's `billing_mode`; the Series choice and the hidden series are page state, not settings. Reading guidance: [howto/cost-report.md](howto/cost-report.md#the-chart-cards-on-the-automata-page); reference: [api/cost.md](api/cost.md#cost-series-get-apicostseries).

| Surface | How |
|--------|-----|
| **CLI** | `datawatch cost charts [--group-by automaton\|project\|model\|automation] [--window 7d] [--json]` |
| **Web UI** | The four chart cards on the Automata page, **Progress and cost** tab; grouping, window and tokens-or-money controls above them, repeated on each card with a Series (top-N) control |
| **REST API** | `GET /api/cost/series`, `GET /api/cost/tool-usage`, `GET /api/cost/failures` |
| **MCP** | `cost_charts` (read-only) |
| **Comm channel** | `cost charts [group_by=<g>] [window=<d>]` |

**Still to review (operator):** the cards were built from tests and the REST bodies, not checked on a live daemon with real spend. Confirm on the **Progress and cost** tab that the card order and placement suit you, that a bundled-plan entry and an `api` entry draw as separate money charts with the right unit labels, that a hidden card's reason shows in **Events**, that the Series choice folds the groups you expect into the **Other** line or row and that the legend tiles hide and restore their series, and that the legend and tables name your Automata by title, not by id. The `model` grouping is the backend name (the ledger records no finer model name), and the web UI offers Project, Automation and Automaton only.

### Dashboard series cards

The **Lane utilization**, **Throughput forecast** and **Verifier health** cards are opt-in: add them from Edit → Add Card. They read `GET /api/dashboard/series/lane-utilization?window=<duration>` (default `24h`, from `1h` to `168h`), `GET /api/dashboard/series/throughput-forecast?days=<n>` (default `30`, from `1` to `365`) and `GET /api/dashboard/series/verifier-health?window=<duration>` (default `24h`, from `1m` to `168h`). Anything outside those bounds is a `400`. The lane and verifier endpoints need `dashboard:read`; the forecast needs `autonomous:read`, as the progress trend does. All three are read-only. A card with no data stays hidden and says why in one line. The forecast reports `throughput_per_day` (completions per active day over the 24 hours before each snapshot); verifier health reports waits, runs and a pass rate per node (the passing verifier results over all results logged for that node in the window; `null` for a node with none, kept in memory so it starts empty with the daemon). None of them has a setting of its own.

Three more series endpoints feed the Release train, Review backlog and Defects per day dashboard cards (added in Edit → Add Card; they stay out of the default layout and each card stays hidden until its window holds data, with the one-line reason on the card when `dashboard.hide_inactive_cards` is off). All three are `autonomous:read` and read-only: `GET /api/dashboard/series/release-train?days=<n>` (tags cut, CI state and deploy state from the ship status and the repository CI watch), `GET /api/dashboard/series/review-backlog?limit=<n>` (plans waiting for a decision and held questions, each with its age, oldest first) and `GET /api/dashboard/series/defects-per-day?days=<n>` (defects found and fixed per UTC day from the defect intake log; a fix is a tiny fix applied without error). `days` runs from `1` to `90` (default `14`) and `limit` from `1` to `200` (default `50`); anything outside is a `400`. When there is nothing to show, `empty` is true and `empty_reason_key` names the one-line reason the card stays hidden. None of them has a setting of its own. Each of the six series cards (lane utilization, throughput forecast, verifier health, release train, review backlog, defects per day) shows four lines when it has data: what it is for, its state, the reason it is empty when it is, and the next action for the operator.

### Dashboard work map and lane pulse

The **Network** and **Work map** cards read `GET /api/dashboard/work-map`, and the **Lane pulse** card reads `GET /api/dashboard/lane-pulse?window=<duration>` (default `6h`, from `1m` to `168h`; anything else is a `400`). Both are read-only: they change no session, lane or usage state, and they need the `dashboard:read` scope. The work map answers `503` only on a daemon with neither a session store nor a trace store; with no trace store it still answers, and the card says so.

The lane pulse's burn panel reads the usage calculator's advice, so it follows the `usage.calculator.*` keys (see the usage calculator how-to). With the calculator off or unset, the panel shows a reason code instead of a level; the card itself still draws the lane traces.

| Method | How |
|--------|-----|
| **YAML config** | None. Both endpoints have no settings of their own. The burn panel reads `usage.calculator.*`. |
| **CLI** | None. Use the REST endpoints. |
| **Web UI** | The **Network**, **Work map** and **Lane pulse** cards on the dashboard. A card is hidden from the grid until its data is present, unless `dashboard.hide_inactive_cards` is off. |
| **REST API** | `GET /api/dashboard/work-map`; `GET /api/dashboard/lane-pulse?window=<duration>` |
| **MCP** | None. |
| **Comm channel** | None. |

A client that reads these endpoints must treat the burn block as points only; the endpoints never return dollar figures.

### Worker start-up size

Each worker attempt records the size of the starting context it was launched with
(estimated at launch: one token per four bytes). Those records feed three read-only
views: the cost report's **start-up tables** by profile and by role, the
`worker_startup` block of the stats snapshot, and the usage calculator's
**start-up advice line** (which names the profile with the largest average). No
setting controls them: they only report. Attempts from before sizes were captured
show as no data, not zero.

| Method | How |
|--------|-----|
| **CLI** | `datawatch stats` (the worker startup section, by profile and by role); `datawatch cost report` shows the tables with `--format json` |
| **REST API** | `GET /api/stats` (`worker_startup.average_startup_tokens_by_profile` and `..._by_role`); `GET /api/cost/report` (`startup_by_profile`, `startup_by_role`); `GET /api/usage/advice` (`startup` when data exists) |
| **MCP** | `get_stats`, `cost_report`, `usage_advice` (read-only) |
| **Comm channel** | `usage advice` |

Reading guidance and field meanings: [howto/cost-report.md](howto/cost-report.md#the-start-up-tables), [howto/usage-calculator.md](howto/usage-calculator.md#the-start-up-advice-line).

### Project automation policy

The project automation policy is the per-project tier of the three policy tiers the daemon resolves every Automaton setting through: an Automaton's own settings over **the project** over the daemon's defaults. The block lives under `projects.<alias>.policy` in `~/.datawatch/config.yaml`, and it is optional per key — an absent key inherits the daemon's own value, so a project with no policy reads exactly as before, and nothing changes until you set a key. The keys cover the plan checks (`plan_coverage_check`, `plan_coverage_min_ratio`, `plan_review_mode`, `scope_lint`), retry & escalation (`retry_policy`, `retry_ceiling_total`, `auto_fix_retries`, `infra_retry_escalate_after`, `failure_escalation`), git defaults (`default_auto_pr`, `parallel_read_only_tasks`, `parallel_worktree_per_task`), lane limits (`max_concurrent_tasks`, `plan_tier_max_inflight`, `lane_fill_gpu_lanes`, `lane_fill_claude_lanes`), and `uncommitted_work_policy` / `uncommitted_work_scope` and `burn_guard_ask_on_change`. Timeouts, cadences, backend and model selection and the worktree base stay daemon-wide until a per-project form is asked for. A value the daemon refuses is refused with the reason and lands nowhere, and a write never touches the daemon tier. The operator guide is [howto/project-automation-policy.md](howto/project-automation-policy.md).

| Method | How |
|--------|-----|
| **YAML config** | `projects.<alias>.policy.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch projects policy show <name> [--effective] [--automaton <id>]`; `datawatch projects policy set <name> <key> <value>`; `datawatch projects policy unset <name> <key>` |
| **Web UI** | Settings → Automata → **Project policy**: one row per key with the effective value, a precedence badge (Automaton / Project / Daemon) and a set / *inherit (clear)* control |
| **REST API** | `GET /api/projects` (stored block on each entry); `GET /api/projects/{name}/policy/effective?automaton=<id>` (every setting with value and source tier); `POST /api/projects` with the `policy` field (validated upsert) |
| **MCP** | `project_upsert` with the `policy` argument; `project_policy_effective(name)` with the optional `automaton` argument |
| **Comm channel** | `project policy <name> [automaton]` (read) |

### Memory ceiling

A verification run is held to a memory ceiling so one run cannot starve the host. The ceiling is a share of the host memory, kept between a floor and a cap:

| Setting | Meaning | Default |
|---|---|---|
| `resource_limits.memory_share_percent` | Share of the host memory a run may use, 1 to 100 | 50 |
| `resource_limits.memory_floor_mb` | Lowest ceiling, whole MB | 2048 |
| `resource_limits.memory_cap_mb` | Highest ceiling, whole MB; the floor may not be above it | 16384 |

The ceiling is the share of host memory, raised to the floor if it falls below it and lowered to the cap if it goes above it. A worker pane and a verification run both get it.

**Overrides.** A project sets `memory_limit` in its project policy; a task kind sets an entry in `autonomous.memory_limit_by_kind`. Each value is a whole number of MB or the word `none`. `none` opts that project or task kind out of a ceiling. An empty value uses the default above.

**Reading the status.** The `memory_ceiling` object of `GET /api/autonomous/status` and the `autonomous_status` MCP tool shows:

- `effective_mb`: the ceiling in MB, or `0` when there is none.
- `source`: where it came from: `default`, `project`, `task_kind`, or `none` (no ceiling settings are installed).
- `enforcement_path`: how it is held: `scope` (a systemd user scope around the worker's shell), `watchdog` (a daemon check of the pane's memory use through `/proc`), or `none`.
- `share_percent`, `floor_mb` and `cap_mb`: the settings the default comes from.

The status describes a run with no project or task kind override, so an opt-out shows only in a worker session's own `ceiling_path` and `ceiling_mb`.

**When a ceiling stops work.** The process group is ended and the task attempt fails with the reason "the process used more memory than the limit". Two things are written: a `resource_ceiling_kill` entry in Events (the task, the process name, the peak and the ceiling, both in MB) and a warning alert, "Task stopped: memory ceiling exceeded". The first such failure is retried like any other. A second failure in a row moves the Automaton task to review instead of retrying a third time; see the [retry policy howto](howto/retry-policy.md#memory-ceiling-failures).

**Hosts without systemd.** With no systemd user scope, the watchdog holds the ceiling if `/proc` is readable. With neither, the run starts with no ceiling and `enforcement_path` reads `none`. No Events entry is written for that case, so check the worker session's `ceiling_path` to see it.

| Surface | How |
|---|---|
| **Web UI** | Settings > General > datawatch: Memory share, Memory floor and Memory cap, each with a **?** help link to this section |
| **CLI** | `datawatch config set resource_limits.memory_share_percent <n>` (likewise the floor and cap) |
| **REST API** | `PUT /api/config` with the `resource_limits` keys |
| **MCP** | `config_set`; `autonomous_status` for the effective ceiling |
| **Comm channel** | `configure resource_limits.memory_share_percent=<n>` |

### Verification lint gate

After a task's or story's verification script passes, datawatch lints the Go
packages the branch changed against its merge base with `main` by running
`golangci-lint run <packages>` from the project directory. Findings, or a linter
that is missing from `PATH` or cannot start, block the unit with a `lint-gate`
verdict and a non-retryable `content` failure reason; the message (starting
`lint gate failed`) is appended to the script output. Units with no Go change,
no project directory, or a project directory that is not a git work tree skip
the gate. When the same task or story later passes the gate, its `lint-gate`
block is lifted (decision `lint_gate_lifted`); a skipped gate lifts nothing, and
a lint pass is never a review pass. There is no setting for it: make sure every worker node has
`golangci-lint` installed. Details are in
[the verification-scripts how-to](howto/automaton-verification-scripts.md#7-the-verification-lint-gate).

### Orphan judge and verifier slots

Each capacity tick frees pi-prompt (`llm:pi-prompt`) slots held by a `judge:` or `verify:` holder that has no live session and no node lease, or whose Automaton is merged, cancelled or failed with no live session. A holder with a live session is never freed, a lease younger than the slot reconcile grace is left alone, and no session is ever ended: only the ledger slot is released. The grace is `autonomous.capacity_slot_reconcile_grace_seconds` (default 60, minimum 10, `0` = 60); it is read live and settable from the Web settings page, `datawatch config set`, `PUT /api/config`, the comm `configure` verb and the MCP `autonomous_config_set` tool. Each freed slot writes one `[capacity] reaped leaked lease` journal line, raises one `Capacity slot freed` alert (once per freed slot) and increments the reaped-leases metric. Review: a repeating alert for one Automaton means a judge or verifier started without a node lease; a grace set too short for a slow admission shows the same way. See [howto/automata-capacity.md](howto/automata-capacity.md#orphan-judge-and-verifier-slots).

### Worker slot at verification

When a task's worker session ends, its worker's capacity slot is released, and the verifier takes a slot of its own. The slot is not handed over (see [The worker slot at verification](howto/automata-capacity.md#the-worker-slot-at-verification)). A task shows `verifying` from the moment its worker has started, so the worker lease stays held while that session runs, except while the task is parked on a question or an outside wait (see [Parked and resumed workers](howto/automata-capacity.md#the-worker-slot-at-verification)). For an operator this means a task whose verification is running no longer holds a worker lease, so the lane it used is free for the next task. There is no setting for this; it applies on every build that carries the change.

**Still to review (operator).** The behaviour is confirmed by unit tests only (`internal/autonomous`: `verifying_lease_release_test.go`, `capacity_handoff_test.go`, `judge_capacity_verifier_test.go`), not on a live daemon. Confirm on the build in use, with a one-slot LLM pool: a second task starts while the first is verifying, and the first task's verifier runs once a verifier slot frees. Also confirm that a waiting verifier shows in the capacity status like any other waiting request. The node-balancing story test `TestTwoPiWorkersHoldDifferentNodes` (`cmd/datawatch/node_balancing_story_test.go`) models this: its stand-in worker holds its node while the worker session runs and frees it when the session ends, instead of holding the node through verification. Two code leftovers remain for a later change: `Manager.HandoffVerifyLease` and `judgeHandoff` in `internal/autonomous/capacity.go` have no production caller, and the test `TestNoVerifierPoolKeepsHandOver` keeps its old name although it now checks a fresh lease.

### Verifier node limit

Verifier runs take a lease on the node's own **verifier pool**, not the pool of the workers they check. Each compute node that hosts a local engine gets one verifier slot by default — one verifier at a time in its own pool, running alongside the executor's sessions — so a verification no longer queues behind the worker count on the node. A node that hosts no local engine, or one whose `verifier_slots` is set to `0`, has no verifier pool: a verifier for that node leases its executor pool (the node's `session_slots` / `max_concurrent_sessions` limit) exactly as before. The verifier pool never raises the executor's limit; the two coexist under their own caps, and a node with one GPU runs one verifier at a time by default.

Three per-node keys control the pool; see the [compute node howto](howto/compute-nodes.md#verifier-slots) for operator guidance:

- `verifier_slots` — verifier count on the node. Unset = `1` on a node that hosts a local engine, `0` on one that does not; `0` set explicitly means “no verifier runs here.”
- `verifier_min_free_mem_mb` — free GPU memory (MB) the node must still have before a new verifier slot starts. Unset = `1024`; `0` turns the check off. Below the floor a new verifier is placed on another eligible node instead, and the per-pool state shows the wait with a “verifier headroom” reason. A node whose GPU figures cannot be read is not gated.
- `verifier_context_mb` — context memory (MB) one verifier slot holds, used only for the advice figure (`suggested_verifier_slots` in the node detail): free GPU memory divided by this value, whole slots. `0` = unknown, so no figure. The figure is advice only: nothing applies it and it never raises any limit.

The keys are set the same way as `session_slots`: the PWA node form, `datawatch compute node add|update <name> --verifier-slots N --verifier-min-free-mem-mb N --verifier-context-mb N`, REST `POST /api/compute/nodes` / `PUT /api/compute/nodes/{name}` (`null` leaves a field unset), the MCP `compute_node_add` / `compute_node_update` tools, and the comm channel `compute node add|update` kv pairs. `GET /api/compute/nodes/{name}/detail` reports the settings, the slots in force (`verifier_slots_effective`), the last headroom verdict (`headroom_ok`, `headroom_reason`) and the advice figure when set. Negative values are rejected when the daemon loads the config and when a node is saved over any surface.

**Raising the limit above one needs a measurement.** One verifier per node is the default and needs no measurement. A `verifier_slots` value above 1 is accepted, and kept in force, only while the node has a fresh headroom measurement that supports it. Two gates read the one measurement store: the write gate (saving a node with `verifier_slots` above 1 is refused with the node, the measured free memory and the shortfall) and the admission gate (the capacity sync holds a node's verifier pool at 1 and logs the reason while the measurement does not support the configured count). Both read the same two settings, `autonomous.verifier_headroom_max_age_hours` (default 24 hours; `0` or unset reads 24) and `autonomous.verifier_min_free_mem_mb` (default 1024; `0` turns the check off), through one accessor each, so a change reaches both gates with no restart. The store is held in daemon memory only: a restart clears it and every node returns to one verifier until it is measured again. The operator steps, the refusal messages and the idle-only and pull-allowed-model rules are in [howto/compute-nodes.md → Raising verifiers above one](howto/compute-nodes.md#raising-verifiers-above-one-the-measured-headroom-check).

Assessment: the limit should not rise on a guess. One slot is the right default while the GPU is the bottleneck, because a second concurrent judge slows both runs. It becomes too tight only when verifiers spend a large share of their time waiting rather than running. When that shows, raise `verifier_slots` on the node (or add `verifier_slots` to a second node) and re-measure.

Read `verifier` in `GET /api/capacity` (also `capacity_status` over MCP and the CLI status text, and the `datawatch_verifier_*` Prometheus counters). Raise the limit only if the average queue wait (`wait_avg_seconds`) stays well above the average run time (`run_avg_seconds`, for example wait over half of run) across a representative window, and the node has idle GPU headroom while verifiers queue. If waits are short, or `infra`, `watchdog` and `timeout` counts are high, a higher limit would not help: fix the failures first.

### Verifier throughput

Verification is the throughput limit of the Automata pipeline, so the verifier path has five bounds — four enforced guards plus the configured hard run cap — and a set of counters. Assessment of how many verifiers a node should run is in [Verifier node limit](#verifier-node-limit).

**No-progress watchdog.** A verifier session that shows no output file, no change in its pane output, no live runner process and no held capacity slot for `autonomous.verifier_no_progress_timeout_seconds` (default 900, fifteen minutes; unset or non-positive uses the default) is ended instead of waiting out the long verifier timeout. Any of these — an output file, a pane change, a live runner process, a held capacity slot — resets the timer, the first pane capture is only the baseline, and time spent waiting for a capacity slot never counts against the limit. The end is recorded as a failed verification whose summary reads `verifier no-progress watchdog: no output file or pane activity for <limit>`, and it is counted under `watchdog` in the verifier counters below. Because the trip classifies as an infra failure, repeated hangs on one task escalate that task's next verification to the fallback backend (see the **Infra-failure escalation** paragraph below).

**Hard run cap.** One verifier session is bounded by `autonomous.verifier_max_run_seconds` (default 2700, forty-five minutes): a total wall-clock limit on a single run, so a verifier that keeps producing output — and therefore never trips the no-progress watchdog above — still cannot hold a verifier slot for hours while other work waits. An explicit `0` means no cap and is kept as `0`; the field has no `omitempty`, so the explicit zero round-trips through YAML as an explicit key. A negative value is refused when the daemon loads the config, and the error names `autonomous.verifier_max_run_seconds`. Raise the cap when a verification legitimately takes longer than the default; set `0` only if you accept that one verifier may hold its slot as long as it needs. The key is settable from every autonomous config surface — the config file, the Web settings page, `datawatch config set autonomous.verifier_max_run_seconds <n>`, `PUT /api/config`, the comm `configure` verb and the MCP `autonomous_config_set` tool — and every surface refuses a negative or non-whole value. The cap is enforced: the verifier poll loop adds each interval to an accumulated run time counted from the verifier's capacity grant (time spent waiting for a slot is left out), ignores progress signals, and ends the session when the total reaches the cap. The verifier's capacity lease is freed at once, a `verifier_run_cap` decision and an `autonomous.verifier_run_cap` audit record are written, the attempt ends with reason `verifier_max_run`, and the verification is retried once on the next backend in the verifier policy order (no retry on a single-backend policy or when the retry was already spent). A cut run is not a failed task: it is verifier infrastructure trouble, not a judgment about the task's work. A cap end is counted under the `run_cap` category, not `infra`; the capacity API's `verifier` object reports the cap in effect as `run_cap_seconds` and the count as `run_cap_ends`, and the status text line shows `run_cap N` once N is above zero. The value is read when a verifier session starts. See [implementation.md — Verifier run cap](implementation.md#verifier-run-cap-autonomousverifier_max_run_seconds) and [howto/automaton-verifier-run-cap.md](howto/automaton-verifier-run-cap.md).

**Lease reaper.** The capacity lease reaper never frees the lease of a verifier that is still running. A verifier lease is judged by the verifier session it started, and while the verifier is registered as running it stays live whatever the bound worker session or the lease age says. Leases whose verifier session has finished, and leaked leases with no live holder, are still reclaimed, so a pool never goes over its limit while verifiers run.

**Restart reconcile.** When the daemon starts it lists the verifier sessions that survived the restart and reconciles them against the task store: verifiers of a task that no longer awaits verification are ended, when several verifiers exist for one task the newest is kept and the others ended, and a single surviving verifier is adopted and its lease re-bound to it. Running the reconcile again changes nothing.

**Infra-failure escalation.** After `autonomous.verifier_infra_escalation_threshold` consecutive infra verifier failures on one task (default 2), the next verification of that task runs on `autonomous.fallback_verification_backend` (default the Claude backend, `claude-code`). The escalation is per task only: the count lives on the task, a pass or content result resets it, the end of the escalated run resets it, and other tasks keep using the configured verifier. It does nothing when the fallback equals the configured backend. Each escalation is recorded as a `verifier_escalation` decision on the PRD, as an `autonomous.verifier_escalation` entry in the audit log, and under `escalated` in the counters.

All three keys can be read and set through the autonomous config on REST, MCP (`autonomous_config_set`), the CLI and the PWA settings.

**Failure escalation and held tasks.** A failing task moves to the next worker on its ladder after each failed attempt. After `max_failures` failed attempts (default 3) it is held in `review_needed` for operator review instead of failing outright; `enabled: false` restores the retry-then-fail behaviour. A failure that no other attempt can fix is held without the rest of the budget: when the verifier fails the task because no files changed and the task writes nothing (read-only, or no planned files), when the task's verification script is missing from the worktree, or when the same failure summary (case and surrounding whitespace apart) has already failed twice. With the policy on, that failure records the attempt carrying the operator-readable reason (`no_retry_reason` on the attempt and on the held-task entry of the Automaton status view; `FailureReason` source `no-retry-hold`), holds the task in `review_needed` at once with no further attempt, and raises one error-level alert titled *Automaton task needs review (no retry)* that names the Automaton, the task, the reason, the last worker and the ways to act: change the task so it can be verified (give it files to write, a verification script, or a changeable spec), or cancel it. It resolves through the same `resolve_task_review` actions as a retry-limit hold, and with `enabled: false` the check does not run at all — every failure takes the ordinary retry, then fail path. Each field resolves task override, then Automaton override, then the daemon default (`autonomous.failure_escalation.{enabled,max_failures,steps}`). A failed task's worst case is now several cheap starts plus the strong ones, not up to three full cold starts (a task session's median starting context is around 85,000 tokens, of which the MCP tool definitions are about 36,000), and the attempt order, the `review_needed` hold and its report are unchanged. Attempt cost is set in the same block, daemon-wide only: `autonomous.first_attempt` maps a task kind (`implementation`, `docs`, `note`, `final_gate`) to the backend and model that kind's first attempts run on (unset kinds keep the normal resolution), `autonomous.first_attempt_escalate_after_failures` (default 1, range 0–20) is how many failures before the pair stops applying, and `autonomous.retry_resume_max_context_tokens` (default 150000, range 0–2000000) caps how much prior context a retry may resume (0 = every retry is a fresh session). When a task's attempt failed verification and its worker session is still open — `claude-code` is the only backend that can resume — the next attempt can resume that session and receive one line (a retry marker plus the failure summary, capped at 4,000 characters) instead of a fresh session with the full retry prompt; each attempt record after the first states whether it resumed and why, and a held task's review entry shows the last attempt's values (`last_resumed`, `last_resume_reason`). One shared validator refuses an unknown kind, a model-less entry for a backend that needs one, and out-of-range numbers, naming the key each time. A model-less `claude-code` entry is accepted: at launch, an attempt that resolves to no model on that backend starts on the daemon default model (`sonnet`, or `haiku` for a mechanical task type) instead of the backend's built-in or the account's default, and this same explicit-model rule applies to verifiers, guardrail judges (an unconfigured claude-code judge now starts on `sonnet` instead of being blocked) and planners — see [howto/explicit-model-policy.md](howto/explicit-model-policy.md). The ladder and the usage back-off interact: while a back-off flag holds a step's backend, that step is **skipped for the attempt** — the escalation never starts a new session on the held backend — and the attempt runs on the task's normally resolved worker (whose own start is admitted like any other; a later attempt re-selects the step and re-consults the flag), with the step, the model and every skip recorded on the attempt record and in the decision log as a `failure_escalation` entry naming the step's backend and model. The operator guide is [howto/failure-escalation.md](howto/failure-escalation.md).

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.failure_escalation:` with `enabled`, `max_failures` and `steps` |
| **CLI** | `datawatch autonomous failure-escalation show\|set\|clear <automaton> [--task <task>]`; `datawatch autonomous resolve-review <automaton> --task <task> --action retry\|cancel`; `datawatch autonomous status` lists held tasks under `review_needed`; `datawatch config set autonomous.failure_escalation.max_failures 4` |
| **Web UI** | Settings → Automata → Autonomous block (enable, failures before review, steps); Automaton detail → Overview (override editor); each task row (held badge, attempts, report, and the Retry, Edit spec and retry, Change worker, Narrow scope and Cancel task actions) |
| **REST API** | `PUT /api/config` with `autonomous.failure_escalation.enabled`, `.max_failures` or `.steps` (a JSON array or `backend:model[@attempts],...`); `POST /api/autonomous/prds/{id}/set_failure_escalation` with `{"task_id","policy"}`; `POST /api/autonomous/prds/{id}/resolve_task_review` with `{"task_id","action","spec","backend","model","effort","files","note"}` |
| **Comm channel** | `configure autonomous.failure_escalation.max_failures=4`; `autonomous set-failure-escalation <automaton> [task] clear \| enabled=false max_failures=4 steps=...`; `autonomous review-task <automaton> <task> retry\|cancel [key=value ...]`; `autonomous status` names each held task |
| **MCP** | `autonomous_prd_set_failure_escalation`, `autonomous_prd_resolve_task_review`, `autonomous_status` (`review_needed`), `config_set` |

**Defaults and the retry count.** Escalation is on by default. A task gets `max_failures` failed attempts (default 3) before it is held, where the old behaviour was one attempt plus `autonomous.auto_fix_retries` (default 1, so two attempts) before the task was marked failed. An Automaton with no settings of its own therefore gets one more attempt than before, and a task that uses them up waits for the operator instead of failing. A held task keeps its attempts and its report, and its Automaton shows as blocked until the operator retries or cancels the task. To restore the old behaviour, set `autonomous.failure_escalation.enabled: false` (or `datawatch config set autonomous.failure_escalation.enabled false`); the retry count is then `autonomous.auto_fix_retries` again. The operator guide is [howto/failure-escalation.md](howto/failure-escalation.md).

**Counters.** `GET /api/capacity` carries a `verifier` object (`capacity_status` over MCP returns it too) with `runs`, queue wait and run time totals, averages and maxima in seconds, `categories` (`pass`, `content`, `infra`, `watchdog`, `timeout`, `capacity`, `escalated`), `watchdog_ends`, `escalations` and `since`. The CLI and comm channel status text adds one line, for example `verifiers: 12 runs, avg wait 38s, avg run 6m, infra 3, watchdog 1`, or `verifiers: no runs yet`. Prometheus exposes `datawatch_verifier_runs_total{category}`, `datawatch_verifier_wait_seconds_total` and `datawatch_verifier_run_seconds_total`. The aggregates are kept since the daemon started.

### Worker session profiles

Worker, verifier, judge and the session-kind starts (a supervisor or planner role, a review kind, a one-shot) **start small**: each starts with a starting context and a tool set **chosen for the job it is about to do**, from a **profile** — which [MCP servers](mcp.md) the session can use (none, the datawatch server only, or a named list), which tools it gets (all, or an allow-list), whether skills are on, the level of starting context (minimal, digest or full — the task's spec and constraints, the project's rules at that level, the daemon's own platform context), and the model and effort the session runs on. Four built-in profiles ship (`minimal`, `digest`, `full`, `datawatch-tools`), and every role, task kind and session kind ships a default — the **planner (role and session kind) on `full`**, the **worker, the verifier and implementation, docs and final-gate tasks, and the operator_interactive sessions on `digest`**, the **supervisor session on `datawatch-tools`**, and the **judge and `note`-kind tasks, and the scheduled_command, one_shot and review sessions on `minimal`** — so every job gets the smallest that works, with `full` one setting away on the task, the Automaton, the project or daemon-wide. **A lean start is small, not blind.** A session that starts on a profile with an MCP selection launches with `ENABLE_TOOL_SEARCH=true` typed into the pane before the binary — not an argument, so an empty search of its command line is the wrong probe, not evidence it is absent — and the profile's tool server's tools (for the lean supervisor, the datawatch tools) stay discoverable by name through in-session tool search while the standing tool list stays small (see [checking a lean session](howto/worker-session-profiles.md#checking-a-lean-session)). A profile that cannot apply is never dropped silently: the session starts anyway, with the full harness, and the **fallback reason** — an unknown profile name, or a selection that cannot resolve for this session — lands on the session record; the fallback sticks, so a resume or a restart of a session that fell back keeps it profile-less (see [what a fallback reason means](howto/worker-session-profiles.md#what-a-fallback-reason-means)).

**In the code, tested:** the profiles and their fields, the default table, the config keys with their refusals on set, the `worker_profile` field on a task and an Automaton, the planner's spec-line marker, the resolution rule itself (by name, task → Automaton → project → daemon → kind → role, including the unknown-name fallback and its recorded decision), the deterministic starting-context builder (fixed section order — role, profile, constraints, rules digest at `digest` and above, full rules at `full`, task last — byte-identical for the same role and profile, written as `worker-starting-context.md` and appended to the launch's prompt), the per-session MCP config writer (`worker-mcp.json` in the session's working directory: mode `0600`, atomic, deterministic bytes; a `list` entry missing from the daemon's own configuration fails and names every missing one before anything is written), the profile's application in the Claude Code launcher (that one launch gets the pinned MCP config, the tool allow-list, the skills switch, the starting context and `ENABLE_TOOL_SEARCH=true` when the profile has an MCP selection; a launch with no profile is byte-identical to before), the fallback record (a profile that cannot apply starts the session with the full harness and lands its reason on the session record; a resume or a restart of a session that fell back keeps it profile-less), and the "not applied" record (one outcome per field on the session's start record — mcp, tools, skills, context, model, effort, in that order — each field a backend cannot honour marked with the reason "backend cannot honour this field", while the session still gets everything its task needs). **Wired at the Automaton's own session launches and at the session-kind starts.** Worker, verifier and judge sessions start under the profile their role and task kind resolve to; a start you run resolves its own layers — a named `worker_profile_name` first, then the daemon-wide name, then the kind row its launch facts name (a supervisor or planner role, a review kind, a one-shot start) — and a plain start with no name and no such launch fact starts the full harness, exactly as before. The attempt record carries the profile name the worker started under and the size of its starting context (an attempt under no named profile carries both empty and records no size; the size is the estimate from the generated context, source `estimated`, and `reported` when a runner reports it), read from the [cost report](howto/cost-report.md), the `worker_startup` stats block and the usage advice line; a retry, a ladder hop and a verifier on the same role-profile launch share the deterministic prefix the model provider's prompt cache reuses. A profile chooses the starting context and the tool and MCP sets — never the spec, constraints or verification — so what a task finishes is unchanged. The baseline this change works against, measured by the operator on 2026-11-08: a task session starts at a median of about **85,000 tokens** of context (13 turns median, 8,000 output tokens), a bare `claude -p` in a task-like folder is about **64,000 by default and 28,000 with the MCP servers off**, so the MCP tool definitions are about **36,000 tokens, roughly 56%, of every session start**.

| Method | How |
|--------|-----|
| **YAML** | the profile block under `autonomous.` in `~/.datawatch/config.yaml`: `worker_profiles` (the profiles you define, keyed by name), `worker_profile_defaults` for `role` and `kind`, and `worker_profile` (the daemon-wide name) |
| **Web UI** | the **Worker session profiles** group in Settings: the daemon-wide name (empty clears it), a select per role, task kind and session kind, and the user profiles as one JSON object (empty clears them) — each field saved when it changes, refused with its reason if invalid; the New Session form's **Worker profile** select — built-ins plus your profiles, or Auto — names the profile a specific start should take and posts it to `POST /api/sessions/start` as `worker_profile_name`; and the **Profile in force** section: one row per role, task kind and session kind — the profile it starts with and the tier that set it |
| **REST API** | `PUT /api/config` with the `autonomous.worker_profiles`, `autonomous.worker_profile_defaults` and `autonomous.worker_profile` keys, read back on `GET /api/config`; `POST /api/autonomous/prds/{id}/set_worker_profile` sets one Automaton's profile name (a name neither built in nor in `autonomous.worker_profiles` is refused, empty clears the override) |
| **Comm channel** | `configure autonomous.worker_profiles=<json>`, `configure autonomous.worker_profile_defaults=<json>` and `configure autonomous.worker_profile=<name>`; `configure help` and `configure list` name the three keys, and a bare key answers with its one-line help plus the profile in force for each role, task kind and session kind |
| **CLI** | `datawatch config set` on `worker_profile`, `worker_profiles`, `worker_profile_defaults.role` and `worker_profile_defaults.kind` (`kind` takes task-kind and session-kind keys), read back with `datawatch config get` on the same keys — checked against a local copy of the config before anything is sent, and any other `worker_profile*` key is refused as unknown; the same read prints the profile in force for each role, task kind and session kind after the key values |
| **MCP** | `config_set` with the three keys; `get_config section=autonomous` reads them as set; `worker_profile_status` reports the built-in names, the built-in role and kind defaults, the profile in force for each role, task kind and session kind (its `in_force` block: scope, key, profile, tier and reason) and the latest start-up averages; `autonomous_prd_set_worker_profile` sets one Automaton's profile |

Resolution is **by profile name, in this order** — the first name that is set wins: **task → Automaton → project → daemon-wide** (the `autonomous.worker_profile` setting, if you set one) → the **kind default (task kind or session kind)** → the **role default** (the `role` and `kind` keys of `autonomous.worker_profile_defaults` when you have set them, the built-in defaults otherwise); a tier that is set but empty is just unset, and a profile you define once is used by every role, task kind, session kind or task that names it. A session you start resolves the same rule at its own layer: a name for that start (the New Session form's **Worker profile** select, or `worker_profile_name` on `POST /api/sessions/start`) → the daemon-wide name → the session-kind default. A profile name the daemon does not know is refused on set, naming the valid ones; the one place the rule itself handles a name — a name set on a task or an Automaton that is not present when the rule runs — applies the role's default and records the decision (requested, applied, reason). On a start, an unknown `worker_profile_name` does not refuse the start: the session starts with the full harness and the reason (`unknown worker profile "<name>"; full harness applied`) lands on the session record.

Every part of this is live now: the Automaton's own launches (worker, verifier and judge) and the session-kind starts resolve the profile in the order above and apply it at the start; the set and the read of the settings are wired on all six surfaces above, each running the same refusals on set; and a profile a session could not take is recorded, not silent. The `worker_profile: <name>` line the planner writes into a task's spec sets the name on the **task's own field** (a value already on that field is never overridden by a spec line); because the task tier outranks the ones below it, that line **does** override a profile the Automaton, the project or the daemon-wide setting carries, for that one task only — the Automaton and its other tasks keep their profiles. The six surfaces above are the ones a datawatch user sets and reads this on, right beside every other autonomous setting; the per-surface tool names and their read-backs in the table, the read-back of the profile in force per role and per task kind with the tier that set it, and the field values of the four built-ins as they apply on your backends are operator-review items on first sight (a role under-equipped on your fleet gets a `worker_profile: <name>` spec line on one task, or a change to `autonomous.worker_profile_defaults` for the rest). Re-measure the starting context on your own fleet against the 85,000-token baseline before you price anything. The operator guide is [howto/worker-session-profiles.md](howto/worker-session-profiles.md), and the reference is in [config-reference.yaml](config-reference.yaml) (the `autonomous.` block) and [implementation.md](implementation.md) (the profile-settings section).

### Infrastructure retry

**Stalled pi worker (pi-prompt sessions).** A `DATAWATCH_PI_FAILED` line in a session's output log fails the attempt at once, without waiting for the silence limit, and raises a "Task session failed" error alert with the runner evidence on the task. If the line also says `Request timed out`, the failure is classed `model_unresponsive`: the task is requeued after the back-off without using an attempt, at most 3 times in a row (`model_unresponsive_retries` on the task; `infra_retry_count` is untouched; `autonomous.infra_retry.categories` and `exhausted_action` do not apply). Three consecutive such failures on one compute node raise one error alert, "Compute node model unresponsive", naming the node and model; a success on the node resets the count, and a daemon restart clears it. Before a pi worker starts on a compute node, the daemon probes the node's model with a one-token chat request (20-second limit); a failed probe means no session is started, the node is marked unhealthy with the probe error (shown as `unhealthy` / `unhealthy_reason` on its pool in `GET /api/capacity`, and skipped by placement), and the launch is deferred through the same `model_unresponsive` requeue. A passing probe clears the mark; a daemon restart also clears it. The threshold, the cap and the probe are fixed, not settings. See [howto/infrastructure-retry.md](howto/infrastructure-retry.md).

A task that fails because the machinery around it failed, not because of its own work, is retried on a back-off schedule and the failure is not counted against the task. Four failure classes qualify: `spawn_error` (the worker could not be started), `storage_write` (the device is full, the quota is used up or the file system is read-only), `session_killed_before_delivery` (the worker session ended before the task reached it) and `daemon_restart` (the daemon restarted while the task ran; a [worker the restart cut off](howto/restart-with-work-running.md#a-worker-a-restart-cut-off) is not retried this way). A session that never started keeps its own start budget and is never classified here, and a throttle from the model provider is never retried by this feature. By default a task gets 3 tries with delays of 1, 5 and 9 minutes (15 minutes in all). While it waits, the task shows `infrastructure retry n of max at <time> (<class>)`, and the retry is recorded on the task (`infra_retries`) and as an `infra_retry` decision on the Automaton.

When the tries run out, `autonomous.infra_retry.exhausted_action` decides. `hold` (the default) parks the task in `review_needed` with the cause on it, raises one error-level alert titled "Automaton task held after infrastructure retries" and, when `autonomous.infra_retry.raise_question` and `autonomous.questions.enabled` are both on, one operator question that offers retry or cancel; answering it, or resolving the task review, retries with a fresh set of tries or cancels. `count` books one ordinary failed attempt and the task follows the failure escalation path. Dependents that failed behind an infrastructure failure are marked with the chain's root and return to pending on their own once the root is no longer failed, cancelled or held (`autonomous.infra_retry.retry_dependents`); the general rule is wider — any dependent that failed only behind its dependency is requeued by the executor in the same step that the dependency reaches `completed`, whether that failure was an infrastructure one or a content or scope one, so dependents are never reset by hand when a retried dependency completes. A retry caused by a daemon restart waits no longer than the first delay. The operator guide is [howto/infrastructure-retry.md](howto/infrastructure-retry.md).

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.infra_retry:` with `enabled`, `max_tries`, `backoff_seconds`, `categories`, `exhausted_action`, `retry_dependents` and `raise_question` |
| **CLI** | `datawatch autonomous infra-retries [automaton] [--limit N] [--json]` shows the policy in effect and the retried or held tasks; `datawatch config set autonomous.infra_retry.max_tries 5`; a held task is decided with `datawatch autonomous resolve-review <automaton> --task <task> --action retry\|cancel` |
| **Web UI** | Settings → General → Autonomous (the seven keys); the Infrastructure retries card on the Automation view; the `Retry n of max` and held badges on each task row in the Automaton detail |
| **REST API** | `GET /api/autonomous/infra-retries` with `automaton` and `limit` (1 to 1000, default 50); `PUT /api/config` with `autonomous.infra_retry.<key>` (the two lists take a JSON array or a comma list); `GET /api/config` shows the block with defaults filled in |
| **Comm channel** | `autonomous infra-retries [automaton] [limit]`; `configure autonomous.infra_retry.max_tries=5`; a held task is decided with `autonomous review-task <automaton> <task> retry\|cancel` |
| **MCP** | `autonomous_infra_retries` (read-only), `autonomous_config_set` with the `infra_retry_*` arguments, `config_set`, `autonomous_prd_resolve_task_review` |

| Key | Default | Allowed values and effect |
|-----|---------|---------------------------|
| `autonomous.infra_retry.enabled` | `true` | `true` or `false`. `false` makes an infrastructure failure an ordinary failure. |
| `autonomous.infra_retry.max_tries` | `3` | Whole number from 1 to 1000. Tries a task gets in a row before the exhausted action applies. |
| `autonomous.infra_retry.backoff_seconds` | `[60, 300, 540]` | List of whole seconds (0 to 604800 each, at most 1000 entries), as a JSON array or comma list. The delay before each retry; the last entry repeats. `[]` means retry with no delay. |
| `autonomous.infra_retry.categories` | all four classes | Any of `spawn_error`, `storage_write`, `session_killed_before_delivery`, `daemon_restart`, as a JSON array or comma list. A class left out takes the ordinary failure path; `[]` retries none. |
| `autonomous.infra_retry.exhausted_action` | `hold` | `hold` holds the task for the operator; `count` counts it as one ordinary failed attempt. |
| `autonomous.infra_retry.retry_dependents` | `true` | `true` or `false`. Marks dependents failed behind an infrastructure failure and returns them to pending when the root recovers. |
| `autonomous.infra_retry.raise_question` | `true` | `true` or `false`. Raises an operator question when a task is held; needs `autonomous.questions.enabled`. |

A bad value sent through `PUT /api/config` (400), MCP, the CLI, the comm channel or the web app is refused and nothing is written; the refusal names the key and the valid values. A bad value written by hand into `config.yaml` is not checked on load: a try limit below 1 reads as 3, an unknown `exhausted_action` reads as `hold`, a negative delay waits no time and an unknown class is never retried. Changes made through the write surfaces apply at once, with no restart.

### Attempt cap

A task keeps a total count of the attempts the daemon has started for it, across failures, cancels, resets, review retries and daemon restarts, so a model that cancels and retries a task cannot loop for ever. The failure ladder (`autonomous.failure_escalation`) still counts failed attempts since the last operator action and starts over on every reset; the attempt count never starts over except through the operator's force reset. The first `autonomous.attempt_cap.free_attempts` attempts start at once and each later attempt waits the next delay of `autonomous.attempt_cap.backoff_minutes` after the previous attempt ended (a cancel counts as an end). The wait applies to automatic retries and to resets and retries made by sessions: the operator's own retry or reset starts at once, still counts toward the cap, and the automatic retries that follow it still wait. At `autonomous.attempt_cap.max_total` the task is held in `review_needed` with the failure source `attempt-cap-hold`, one error alert "Automaton task reached its attempt cap" is raised and, when `autonomous.questions.enabled` is on, one question offers to clear the count and run again or cancel (the default is to stay held). A review retry, a plain reset and a force reset made by a session do not start a held task. The operator's force reset (`reset_task` with `force`, made as the operator) clears the count and the hold, writes an `attempt_cap_cleared` decision and an audit entry with `clears_attempt_count`. A start that failed on the infrastructure and is retried, a session that never started, a restart and a session adopted after a restart are not counted. At the first start after the cap shipped, a one-time sweep sets every task's count to its recorded attempt history (completed tasks too, marker file `attempt-count-seeded` in the data directory) and holds each unfinished task over the cap in the usual way, raising one error alert and ONE grouped question per Automaton (asked by `attempt-cap-seed`) that lists its held tasks: the operator's clear answer force-resets all of them and runs the Automaton, a session's answer clears nothing, keeping them held is the default. Tasks in progress, running tests or verifying, and tasks of an Automaton that is held, finished, cancelled, archived or not yet approved, are counted but not held; they meet the cap at the next attempt gate. The operator guide is [howto/attempt-cap.md](howto/attempt-cap.md).

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.attempt_cap:` with `enabled`, `max_total`, `free_attempts` and `backoff_minutes`; a project's `policy:` block takes `attempt_cap` |
| **CLI** | `datawatch config set autonomous.attempt_cap.max_total 8`; `datawatch autonomous tasks <id>` shows `attempts_total`; `datawatch autonomous prd-reset-task <id> <task> --force --reason "why"` is the operator's force reset; one that does not come from the web app raises an alert (`audit.safeguard_alert`) |
| **Web UI** | Settings → Automata → Attempt cap; the project policy field **Attempt cap**; each task row shows the count, the hold and the wait, and a held task has a **Force reset** button |
| **REST API** | `PUT /api/config` with the dotted keys; `GET /api/config` shows the block under `autonomous.attempt_cap`; tasks carry `attempts_total`, `attempt_cap_held`, `attempt_not_before`; `POST /api/autonomous/prds/{id}/reset_task` with `force` |
| **Comm channel** | `configure autonomous.attempt_cap.max_total=8`; `autonomous reset-task <id> <task> force reason <text>` |
| **MCP** | `autonomous_config_set` with the `attempt_cap_*` arguments, `config_set`, `autonomous_prd_get`, `autonomous_prd_tasks`, `autonomous_prd_reset_task` with `force` |

| Key | Default | Allowed values and effect |
|-----|---------|---------------------------|
| `autonomous.attempt_cap.enabled` | `true` | `true` or `false`. `false` restores the earlier behaviour: only the failure ladder limits a task. |
| `autonomous.attempt_cap.max_total` | `6` | Whole number from 1 to 1000. Attempts a task may be started for in all. |
| `autonomous.attempt_cap.free_attempts` | `3` | Whole number from 1 to 1000. Attempts that start at once. |
| `autonomous.attempt_cap.backoff_minutes` | `[5, 15, 45]` | List of whole minutes (0 to 10080 each, at most 100 entries), as a JSON array or a comma list; the last entry repeats; an empty list means no wait. |

A bad value is refused and nothing is written; the refusal names the key.

### Completion review block recovery

When an Automaton's work is done, the completion review judges it against the operator's rules before it is reported finished. A block whose problem is with the work itself is content: `autonomous.auto_fix_retries` (default 1, 0 turns it off) is the number of content auto-fix retries each Automaton gets. Each retry is one corrective task created from the review's findings; the retry budget is consumed only after that task exists, and the total retry ceiling (`autonomous.retry_ceiling_total`) applies on top of the per-category budgets.

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.auto_fix_retries` |
| **CLI** | `datawatch config set autonomous.auto_fix_retries 3` |
| **Web UI** | Settings → General → Autonomous → "Auto-fix retries"; the Auto-fix retries input on each Automaton's Overview |
| **REST API** | `PUT /api/config` with `{"autonomous.auto_fix_retries": 3}`; reads back under `autonomous.auto_fix_retries` on `GET /api/config` and in the autonomous config |
| **Comm channel** | `configure autonomous.auto_fix_retries=3` |
| **MCP** | `autonomous_config_set` with `auto_fix_retries: 3` |

A bad value is never applied: a negative whole number (for example -2) or non-numeric text is refused and not written — the response is still ok and `GET /api/config` answers with the previous value; the comm channel replies the refusal message when the daemon names one, otherwise the same silent no-op as REST. A hand-written `config.yaml` value that is not a whole number is rejected on load, and a negative whole number that does ship through the YAML is treated as 0, which turns content auto-fix off.

**The three outcomes.** When the completion review blocks a done Automaton for content, one of these happens:

1. **A fix task is created.** A corrective story and task are synthesized on the same Automaton from the review's findings, one retry is consumed, and the Automaton runs on with the new work. If the corrective story sits under an approval hold (auto-approval off), the Automaton waits in `needs_review` until the approval is given.
2. **A fix task could not be created.** The corrective story or task could not be synthesized. The Automaton is held in `needs_review` with the findings attached — not blocked and not running. A blocked Automaton would reject the structural edit, so the hold is the state that lets the operator fix it: read the findings, add a corrective task with the normal add-task call, approve it and let it run.
3. **The retries are spent.** All `autonomous.auto_fix_retries` corrective tasks have already run and the review still blocks. The Automaton is again held in `needs_review` with the findings attached. The manual path is unaffected by the budget: the operator or supervisor adds the corrective task with the normal add-task call and approves it; only the automatic fixing is capped at `auto_fix_retries` retries.

In outcomes 2 and 3 the Automaton is `needs_review`, not `blocked` and not running: the review's findings are attached so the operator sees what was found, and lane fill does not self-approve and auto-run a held Automaton — an approval is what moves it along.

### Cancelled Automata whose work already merged

An Automaton cancelled after its branch merged shows as **Completed** in every count, list and chip once it carries a shipped record (there is no separate Shipped label or bucket), but its stored status stays `cancelled` until migrated; a record with no shipped record still reads Cancelled. Run `datawatch autonomous completed-migrate --dry-run`, read each reason, then run it for real (`--limit N` to go in steps, `--id <id>` for one record). Records without a shipped record or a merge proof stay cancelled. A real run is refused (409) while a final gate runs; no session is touched and the completion time is the merge time, not now. There is no setting and no automatic run, and no surface to undo it. See [howto/automata-completed-migration.md](howto/automata-completed-migration.md).

### Blocked or needs-review Automaton: fix, commit, rejudge

When the completion review has blocked an Automaton, or holds it in `needs_review` after the retries were spent (or with auto-fix turned off), and the fix is already in the work, you do not need to cancel the Automaton, add a task and reset it. Re-run the review on the new work instead:

1. **Commit the fix on the Automaton's branch.** The rejudge looks at the branch head, so the fix must be a new commit on the branch the Automaton works on. Uncommitted changes in the working tree are not seen.
2. **Run the rejudge.** Use the MCP tool `autonomous_prd_rejudge(id="<automaton id>")`, or the REST call `POST /api/autonomous/prds/<id>/rejudge?view=compact`. No body is needed; the actor is recorded as the operator. A rejudge is a fresh completion review of the current head commit, not a lookup of the old answer, and it accepts cancelled tasks (skipped) when at least one task completed. The compact reply's `message` says which happened: `a new review ran on commit <sha>`, or `the stored verdict was reused` because the head commit and the rules text are unchanged since it was made. The web app's Retry and Reroute buttons show that message in the notice.
3. **Read the result.**
   - `pass` — the blocked reason is cleared and the Automaton completes.
   - `block` — the Automaton stays `blocked` (or held) with the reason set from the new verdict. Read the findings, fix what they name, commit, and rejudge again.
   - No verdict (the judge errored or returned nothing) — the call returns an error and the Automaton keeps its previous reason. Check the judge's backend and try again.

**The decision log.** Each rejudge adds a `guardrail_rejudge` entry, attributed to the operator, that says whether a verdict was produced and what it was, names the commit it judged (`judged_commit_sha`) and says whether a stored verdict was reused (`verdict_reused`). When a new review ran, the verdict itself is recorded as a `guardrail_verdict`, and the entry's note starts `new review ran on commit <sha>`. When the stored verdict was reused, `verdict_reused` is `true`, the note says the head commit and the rules text are unchanged since the stored verdict was made and that no new review ran, and no `guardrail_verdict` is recorded: the stored verdict keeps its own time, commit and fingerprint and is not appended to the Automaton's verdict list again. The completion review the daemon runs on its own does the same, recording a `guardrail_reuse` entry in place of a duplicate verdict. When no verdict was produced, the entry still names the head commit and `verdict_reused` is false. Read them with `autonomous_prd_get`, or with `GET /api/autonomous/prds/<id>` and look at the decision list. A rejudge on a branch head that has moved since the stored verdict shows a new verdict. A rejudge replays the stored verdict only when the review head, the judge inputs (the judge policy and the guardrail's rules and prompt) and the rules text are all unchanged, and the judge verdict cache is on (it is on by default); otherwise a fresh verdict is recorded. The review head is the real head of the Automaton's own working tree, read from its project directory; the commit recorded by the latest task attempt is used only when that head cannot be read. The rules text is tracked as a fingerprint stored on the verdict (`rules_fingerprint`): with the default `base_commit` source it covers the rules and context files as committed at the base commit, and with the `worktree` source their names and contents in the project directory. A stored verdict with no fingerprint, recorded before the fingerprint existed, is judged again once. The same happens when the project has no rules or context file. With the cache off, the judge runs again on every rejudge.

**A judge timeout hold.** An Automaton in `needs_review` with reason `judge_timeout_hold` (the judge timed out on every backend; the review state reads `timed_out` and says the work was *not judged*) accepts the rejudge, or `prd-run`, once all its tasks are completed or cancelled. It needs no new commit — the review replays on the same head, never from the cache. If it times out again the Automaton stays held. The timed-out attempts keep the judge session id and the last 4 KB of its output for diagnosis. For a large change the limit each attempt gets is the scaled one (`autonomous.judge_timeout_per_thousand_lines_seconds`); see [howto/judge-policy.md](howto/judge-policy.md#the-time-limit) before raising the base `autonomous.judge_timeout_seconds`.

**When the head is unchanged.** If no new commit has landed on the branch since the held verdict was made, the rejudge is refused before any judge runs, and nothing is recorded. The error reads `branch head "<sha>" is unchanged since the held verdict was made; new commits are needed before a rejudge`. The fix is not on the branch yet. Commit it, check that the branch head has moved, and run the rejudge again. Do not reset tasks to force a rerun; a rejudge does not need one.

The head compared here is the same real working-tree head the review uses, so a fix committed by hand, not only by a task attempt, lets the rejudge through. This refusal applies to a held Automaton. A plain `blocked` Automaton is not refused on an unchanged head: with the judge verdict cache on, the stored verdict is replayed when the rules text is also unchanged and the verdict recorded a fingerprint, and the judge runs fresh otherwise and whenever the cache is off.

### Verification-script preflight

Four text-only checks for planner-written verification and final-gate scripts
(shell syntax, helper shell mismatch, piped `grep -q` under `pipefail`, and a
non-cumulative allowed-file list) run on every decompose-lint pass and when a
task edit sets a verification script. Every finding is `block`: in `enforce`
mode it sends the plan back to the planner; in `shadow` it is recorded; with
decompose lint `off` the preflight still runs once and records what it finds.
An edit's findings are reported, never enforced. There is no configuration key
for the preflight and the dry run does not include it. A separate `warn` rule,
`fixed_calendar_date_in_test`, flags a test-writing task whose spec holds a
fixed `YYYY-MM-DD` date. Rule ids and fixes:
[howto/automaton-verification-scripts.md](howto/automaton-verification-scripts.md#5a-preflight-checks-for-planner-written-scripts).
**Operator review:** the preflight severity is fixed at `block` with no
off switch; confirm that suits your planners.

### Read-only task without a verification script or report path

A read-only task declares that it changes no files, so the only output it
can produce is a check it runs for itself or a report it writes. When it
has neither — no `verification_script` and no `report_path` — it **cannot
pass**: the verifier's verdict for a task that leaves no diff is
"no changes detected (diff empty and no new files); task produced no
output", a medium-severity failure, and with no script to run and no report
to read there is nothing for a re-attempt to fix. The failure ladder just
reproduces the same failure until the task is held for review and the
Automaton is blocked. So datawatch refuses that shape of task at planning
time and accepts a declared report as the task's output at verification
time. A report written under the `.datawatch/` folder is git-ignored and
stays on the local machine — it is never committed and does not count as
uncommitted work.

**The planning refusals.** Two deterministic checks, no LLM, both refuse a
read-only task that declares neither a verification script nor a report
path under `.datawatch/reports/`. "Read-only" means the `read_only` flag,
or a spec whose first non-empty line begins with `READ-ONLY:`; no task kind is
exempt:

- The **decompose lint rule `read_only_unverifiable`** (`block`): it fires
  during decompose and, in `enforce` mode, blocks the decompose and feeds
  the message back to the decomposer — give the task a verification script
  (its own checks, without modifying the tree) or a report path under
  `.datawatch/reports/` where it can record its verdict.
- The **plan-coverage structural finding `readonly_unverifiable`**: the
  same condition checked at Approve. In `block` mode (the default) it
  blocks approval; the operator either fixes the plan or acknowledges
  exactly that failing surface with a note, as in the
  [plan-requirement coverage gate](#plan-requirement-coverage-gate-autonomousplan_coverage_check)
  section below.

To fix the plan, add either a `verification_script` or a `report_path` to
the task. The path must be a clean repo-relative path under
`.datawatch/reports/`, and a `verification_script`, when used, must name
one repo-relative script file — a command string is not one, and the
verifier's pre-start check rejects it as exactly the thing it is not: a
file. The built-in final-gate standard task already ships in the report shape:
its spec says to write its verdict to `.datawatch/reports/<feature>-final-
gate.txt`, `report_path` names the same file, and the template carries **no**
verification script — a read-only task verified by exactly one output, the
report itself. (A planner-written `final_gate` is different: the decompose
lint blocks it unless it carries a verification script, a
`verification_script_reason` or a report path. The companion version-note task
is a note the verifier reads rather than runs, and it carries no verification
script either.)

**The verifier's acceptance rule.** When a read-only task that declares a
report path finishes with no tree changes, the verifier looks for the
report instead of failing it: the file must exist under the tree as a
regular, non-empty file — checked by lstat, so a symlink or a directory is
refused — and the path must be a valid one. If it does, the verdict is OK
("read-only task produced no tree changes; declared report … exists and is
non-empty", severity `low`). A declared report that is absent or empty, or
a path that is invalid, fails the attempt and names the report path. The
task's own `verification_script`, when present, is still run and must exit
0 — a failing script fails the task even with a good report. A task that
did produce real changes does not use this rule; the usual verification
path handles its diff.

**Recovering a blocked Automaton — make the task verifiable.** While the
Automaton is blocked the held task can be patched in place. Edit-task
patches the held task while it is held — its `spec`, its read-only mark, its
`report_path`, its `verification_script` and its `verification_script_reason`,
in one or more calls — and retry (action `retry`) then
requeues it, carrying the same optional mark and report path along with any
spec, worker or file-scope change. Both check everything before anything is
written, so a refused change leaves the task held: a `report_path` is only
accepted when the task is read-only *after* the change (already flagged, or
flagged in the same call), and a task that ends read-only must end with no
planned files. While the Automaton is blocked only a failed, blocked, or
held (`review_needed`) task can be edited — you patch the stuck task, not
its pending siblings. Every surface offers both, edit-task and then retry:

```sh
# CLI — edit the held task, then retry it
# (edit-task: prd-edit-task; retry: resolve-review)
datawatch autonomous prd-edit-task <automaton-id> --task <task-id> \
  --read-only --report-path .datawatch/reports/ci-audit.txt
datawatch autonomous resolve-review <automaton-id> --task <task-id> --action retry \
  --note "report holds the verdict"

# REST
curl -sX POST http://localhost:7433/api/autonomous/prds/<automaton-id>/edit_task \
  -H "Content-Type: application/json" \
  -d '{"task_id":"<task-id>","read_only":true,"report_path":".datawatch/reports/ci-audit.txt","actor":"operator"}'
curl -sX POST http://localhost:7433/api/autonomous/prds/<automaton-id>/resolve_task_review \
  -H "Content-Type: application/json" \
  -d '{"task_id":"<task-id>","action":"retry","note":"report holds the verdict","actor":"operator"}'
```

MCP: `autonomous_prd_edit_task(id="<automaton-id>", task_id="<task-id>",
read_only=true, report_path=".datawatch/reports/ci-audit.txt")`, then
`autonomous_prd_resolve_task_review(id="<automaton-id>",
task_id="<task-id>", action="retry", note="report holds the verdict")`. The
retry carries the same `spec`, `read_only`, `report_path`, `files` and worker
fields, so the fix can instead be made in the retry alone — the note is
recorded on the decision log and given to the next attempt.
Comm channel: `autonomous edit-task <automaton> <task> read_only=true
report_path=.datawatch/reports/ci-audit.txt [new-spec…]`, then
`autonomous review-task <automaton> <task> retry note=...`.

**Fixing a task whose verification script is wrong or missing.** A script that
is a command string, breaks after earlier tasks land, or was never written no
longer needs a re-decompose: edit the held task's script in place, then retry
it. `verification_script` must be one repo-relative script file (a command
string, absolute path, `..` path, the project root or an unclean path such as
`./scripts/verify.sh` is refused and nothing is stored); the file is also added
to the task's generated files. `verification_script_reason` states why a task
needs no script and may be sent alone or with a script. A task with a reason
and no script whose worker changed nothing is never passed without a verifier:
the AI verifier judges it, on its first worker too. So is a read-only task
with a report and no script.

```sh
datawatch autonomous prd-edit-task <automaton-id> --task <task-id> \
  --verification-script scripts/verify-docs.sh
datawatch autonomous prd-edit-task <automaton-id> --task <task-id> \
  --verification-script-reason "documentation-only change; no behavior to run"
```

MCP: `autonomous_prd_edit_task(..., verification_script="scripts/verify-docs.sh")`.
Comm channel: `autonomous edit-task <automaton> <task>
verification_script=scripts/verify-docs.sh` or
`verification_script_reason="documentation-only change"` (a reason with spaces
goes in double quotes; an unclosed quote is an error). In the web app, use the
**Verification script** and **Script exemption reason** fields of the task
editor. The script file itself must already exist in the project; this edit
records the path, it does not create the file.

**Cancelling the held task is terminal.** `cancel` records the operator's
decision with the reason "cancelled after operator review" (your note, when
given, appended), marks the task cancelled, and reopens a blocked
Automaton — its status goes back to running and the blocked reason is
cleared — so the next run can roll up what remains. Dependent tasks fail,
tasks already running are not interrupted, and when every other task is
already in a terminal state the rollup walks the Automaton through its
completion review and on to completion without the held task. This is the
close-out surface: it is a cancellation *with a reason*, and it counts for
the completion rollup. Stopping a task while it runs (with no reason
given) is not: it merely ends the task's work, the blocked Automaton keeps
its hold, and a cancellation made while other tasks of the Automaton are
still open also leaves the hold in place.

**The launcher's own files.** When the worker-session launcher starts a
session it writes its own files into the project root — `worker-mcp.json`
and `worker-starting-context.md` — and appends its marked sections to
`AGENT.md` (or the project's `CLAUDE.md`) while the session runs. They are
launcher artifacts, not the task's work:

- **The read-only check never counts them.** An untracked root copy of
  `worker-mcp.json` or `worker-starting-context.md` does not fail the
  read-only tree check or hold the task, and the launcher's own files are
  not treated as evidence that a read-only task failed to produce its
  declared report. A read-only task in a directory that also hosts
  worker-launcher sessions needs no `.git/info/exclude` or `.gitignore`
  entry for them, and there is no opt-out to add one. The match is the
  exact name at the repository root, though: a launcher-named file you
  track, or a same-named file in a subfolder, is still a change the task
  made.
- **The snapshot and the staging skip them.** The attempt snapshot and the
  automatic-commit staging skip both root names by name, whether or not
  the repository tracks them (skip reason `launcher`).
- **Before the branch merges, the daemon settles them.** A rules file
  whose committed diff is only the daemon's marked sections is restored to
  the base content (a real edit in the same file is stripped around and
  kept), and a committed root launcher file is removed only when the merge
  target has no such file at all — a launcher-named file that belongs to
  the target state, or a same-named file in a subfolder, is kept.

The launcher files themselves — their shape, their modes, and where the
launcher writes them — are documented in the
[worker-session-profiles guide](howto/worker-session-profiles.md); the
checks and cleanups that act on them are documented in the
[uncommitted-work check guide](howto/automaton-uncommitted-work.md) and the
[parallel-tasks guide](howto/automaton-parallel-tasks.md).


### Model routing

An Automaton worker that asks for a model runs on a compute node, and a model no node serves used to fail the task much later with a model-not-found error from the engine. Model routing refuses that earlier, when the model is pinned. It applies to a worker or verifier model that runs on a local engine reached through a compute node; a hosted backend such as `claude-code` is never checked. The operator guide is [howto/model-routing.md](howto/model-routing.md).

**What you see when a pin is refused.** Pinning a model on an Automaton, a story or a task (or setting a verifier model), or pinning a task or story to a node, answers with the refusal text and stores nothing. REST answers 400 with the text as the body, and the CLI, the comm channel and the web app show the same text. It names the model and every node checked, with a reason for each:

```
no registered node serves model "ollama/qwen3:27b"; nodes checked: gpu-1 (serves 2 models, none is ollama/qwen3:27b), gpu-2 (could not read models: connection refused)
```

`serves 2 models, none is ...` means the node answered and the model is not on it: pull the model there, or pick another. `could not read models: ...` means the node did not answer; `autonomous.model_routing.unknown_node_policy` decides whether such a node counts as serving (`assume_serves`, the default) or not (`assume_not`). A pin to a node that is not a registered compute node is refused in either mode. Unless `autonomous.model_routing.alert_on_refusal` is off, each refusal also raises one error-level alert titled "Automaton model not served by any node". With `autonomous.model_routing.refusal_mode` set to `warn` the pin is applied instead, a `model_not_served_warning` decision is added to the Automaton and the alert is raised at warning level.

**Read which models a node serves.** `GET /api/compute/served-models` (optional `node`, `model`, `backend`, `refresh=true`), the `compute_served_models` MCP tool, `datawatch compute node served-models [name] [--model M] [--refresh] [--json]`, the comm verb `compute node models [name] [model=<m>] [refresh]`, and the Served models block on each node row in the web app. Each node shows its models, whether the list is fresh or kept, and how old the kept copy is; a node that could not be read says why. Passing `model` also returns the answer a pin of that model would get.

**Tune the cache age.** Each node's list is kept for `autonomous.model_routing.served_models_cache_seconds` (300 by default); a failed read is kept for the same time. If a model you just pulled is not seen, press Refresh or pass `refresh=true`. If it keeps happening, set the age to a lower number, or to `0` to read the node on every pin, at the cost of a read per pin. A longer age saves reads on a busy daemon but delays seeing a change on a node. `autonomous.model_routing.probe_timeout_seconds` (8 by default, at least 1) bounds one read, so a node that is down delays a pin by at most that long.

**Verification follows the worker.** With `autonomous.model_routing.verifier_follows_worker_node` on (the default), a task's verification job runs on the node its worker ran on and waits for that node rather than move. When it cannot follow, it is placed normally and a `verifier_node_not_followed` decision gives the reason.

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.model_routing:` with `refusal_mode`, `served_models_cache_seconds`, `verifier_follows_worker_node`, `unknown_node_policy`, `probe_timeout_seconds`, `alert_on_refusal` |
| **CLI** | `datawatch config set autonomous.model_routing.served_models_cache_seconds 60`; `datawatch compute node served-models`; `datawatch autonomous prd-set-task-node <automaton-id> --task <task-id> --node <node>` |
| **Web UI** | Settings → General → Autonomous (the six keys); Served models on each node row; Pin to node on the task and story editors |
| **REST API** | `GET /api/compute/served-models`; `PUT /api/config` with `autonomous.model_routing.<key>`; `POST /api/autonomous/prds/{id}/set_task_node` and `set_story_node` |
| **Comm channel** | `compute node models`; `autonomous set-task-node <automaton> <task> <node\|clear>`; `configure autonomous.model_routing.refusal_mode=warn` |
| **MCP** | `compute_served_models` (read-only), `autonomous_prd_set_task_node`, `autonomous_prd_set_story_node`, `autonomous_config_set` with the `model_routing_*` arguments, `config_set` |

| Key | Default | Allowed values and effect |
|-----|---------|---------------------------|
| `autonomous.model_routing.refusal_mode` | `refuse` | `refuse` or `warn`. What happens when a pinned model is served by no registered node. |
| `autonomous.model_routing.served_models_cache_seconds` | `300` | Whole number >= 0. How long a node's served models are kept; `0` reads the node every time. |
| `autonomous.model_routing.verifier_follows_worker_node` | `true` | `true` or `false`. Run the verification job on the worker's node and wait for it. |
| `autonomous.model_routing.unknown_node_policy` | `assume_serves` | `assume_serves` or `assume_not`. How a node whose models cannot be read counts. |
| `autonomous.model_routing.probe_timeout_seconds` | `8` | Whole number >= 1. How long one read of a node's models may take. |
| `autonomous.model_routing.alert_on_refusal` | `true` | `true` or `false`. Raise an alert when a pin is refused or applied with a warning. |

A bad value sent through `PUT /api/config` (400), MCP, the CLI, the comm channel or the web app is refused and nothing is written; a bad value typed by hand into `config.yaml` stops the file loading, with an error naming the key.

---

### Generated artefacts

The seven `autonomous.generated_artefacts` switches (`change_record`, `gate_report`, `changelog_draft`, `parity_draft`, `tracker_rows`, `registry_row`, `combined_docs_task`) decide which documents an Automaton drafts from its change record when it completes. Unset means on. Change one with `datawatch config set autonomous.generated_artefacts.gate_report false`, `PUT /api/config`, `config_set`, the comm channel or Settings > Automata > "Generated artefacts"; a change reaches a running daemon without a restart. Turning `change_record` off leaves the other artefacts with nothing to draw from. A file a person edited is never overwritten. When the record carries a ledger-backed cost summary, the gate report gains a `Cost` section: the sessions, the token and tool-call counts, the span of time, and — when one exists — the API-equivalent estimate with its label, plus the ledger's window and unknown-spend notes. Generated artefacts never carry machine-specific names: the session ids are printed bare (the `<host>-` or `<host>:` prefix stripped, the segment after the last separator kept) and the ledger notes are scrubbed (the local hostname replaced by `host`, absolute paths reduced to their final element). **Still to review (operator):** reports written before that stripping — on disk, on a branch or in git history — may still carry the private hostname; regenerating now writes the bare form, but a file a person edited is never overwritten and committed history keeps what was written. See [howto/generated-artefacts.md](howto/generated-artefacts.md).

The change record counts from the merge base with main (the diff the merge would apply), so changes that arrived through a merge of main are no longer counted as the Automaton's own; `base_ref` and `base_how` (`merge_base` or `task_start`) say which base was used, and the drafts carry a `Base: merge base (<short sha>)` line. **Still to review (operator):** records and drafts written before this change count from the task-start ref and may over-count; a regenerate rewrites unedited files, while a file a person edited keeps its old counts until a person takes the new ones over.

---

### Automaton branch refresh

An Automaton branch can fall far behind its base while it runs. With `autonomous.branch_refresh_enabled: true` the daemon merges the base branch into the Automaton's branch in the gap between tasks, when the branch is at least `autonomous.branch_refresh_behind_limit` commits behind (default 5; 0 reads as 5) and no task is running in that worktree. Both keys are in `docs/config-reference.yaml`; the feature is off by default. A clean merge adds a `branch_refresh` entry to the Automaton's Decisions. A conflict leaves the branch as it was, stops refreshing for that Automaton and raises one question asked by `branch-refresh`. The per-Automaton override (`branch_refresh_override`) is set with the Branch refresh card on the Automaton page, `datawatch autonomous branch-refresh <id> enabled|disabled|inherit`, chat `autonomous branch-refresh`, MCP `autonomous_prd_set_branch_refresh`, or `POST /api/autonomous/prds/{id}/branch-refresh` (`enabled` true, false or null), and the Automaton `GET` reply carries `branch_refresh`, `branch_refresh_override` and `branch_refresh_enabled`. Answering the conflict question applies your choice at once: *retry later* allows refreshing again, *resolve by hand* and *leave the branch alone* keep it stopped; setting the per-Automaton override again (any value) also resets the stop, and each is written to the Decisions list. `datawatch autonomous branch-refresh-stats` (chat `autonomous branch-refresh-stats`, MCP `autonomous_branch_refresh_stats`, `GET /api/autonomous/branch-refresh/stats`, the `datawatch_branch_refresh_automata{result}` and `datawatch_branch_refresh_stopped` gauges) shows how many Automata ended each way and how many are stopped. Walkthrough: [howto/automaton-branch-refresh.md](howto/automaton-branch-refresh.md).

### Automaton project link

Which project an Automaton counts toward in every project roll-up is decided by its explicit project link first, then its Automation's link, its parent's project and its directory (see *Project membership* in [datawatch-definitions.md](datawatch-definitions.md)). Set or clear one Automaton's link from Automaton settings (**Project**), `POST /api/autonomous/prds/{id}/set_project`, `datawatch autonomous prd-set-project <id> <project|clear>`, MCP `autonomous_prd_set_project`, or chat `automaton project <id> <name|clear>`; an unknown project name is refused with the configured names. The Automaton `GET` reply carries `project` and `project_source`.

Operators on the web app filter by project and plan with the header **scope button** (Automata view); the choice lives in the browser (`dw_scope`), not in daemon config, so no setting or restart is involved. See [howto/projects-tab.md](howto/projects-tab.md#the-header-scope-button).

To link the Automata that existed before the link, run the backfill: `datawatch autonomous project-link-backfill` is a dry run that prints what it would link; add `--apply` to write (REST `POST /api/autonomous/project-link-backfill` with `{"apply":true}`, MCP `autonomous_project_link_backfill`, chat `automaton project-backfill [apply]`; `GET` on the REST path returns the last report). It matches only the `datawatch` project, never changes an Automaton that already has a link, and lists the rest as skipped. At daemon start it runs once as a dry run; with `autonomous.project_link_backfill_apply: true` (default `false`, in `docs/config-reference.yaml`) the start-up run is applied and a `project_link_backfill.done` marker in the autonomous data directory stops later starts from applying it again (it is written only when every write succeeded; delete it to allow another start-up apply). Each link written is a decision-log entry on the Automaton. Only Automaton records are read and written; no session is touched. Walkthrough: [howto/projects-tab.md](howto/projects-tab.md#link-existing-automata-in-one-pass).

### Merge pipeline

Each project has a merge pipeline: the ordered steps that take finished branches to shipped. The daemon picks it from the project's repository file (`.datawatch/merge-pipeline.yaml` by default), else a record it keeps for the project, else the built-in pipeline; `autonomous.merge_pipeline.source_order` sets the order and `fallback_on_bad_file` (`record` by default) says what is used when the file is unusable. Read what is in effect, and why, with `datawatch autonomous merge-pipeline show`, the `autonomous_merge_pipeline_get` tool, the chat verb `autonomous merge-pipeline` or Settings > Automation > Merge pipeline. Check a pipeline without saving it with `validate`; a pipeline that does not validate is refused with every problem named. Before a release leaves the machine, the built-in `validate-release-bump` step runs five read-only checks on the bump (version variables equal, changelog heading, one step above the last tag, tag not taken, README `Current release:` line); any failure stops the run before the push and names each check that failed, and the result is kept on the run as `validator`. Check a bump by hand with `bash scripts/verify-release-bump.sh`. On a conflict, `conflict_policy` (default `mechanical_and_model`) resolves additive hunks mechanically, then asks the `conflict_model` (a registry entry; empty means none) for the rest. The proposal is worked out in a scratch worktree and kept only if the pipeline's test step passes on it; otherwise the project is unchanged and the operator is asked. A pipeline that bumps the version needs `version_files`. The operator guide is [howto/merge-pipeline.md](howto/merge-pipeline.md).

Release approval is now a setting, one mode per size of release, under `autonomous.merge_pipeline.release_approval`: `patch`, `minor` and `major`, each `auto` (with the checks passing, ships without waiting), `ask` (asks the operator one yes/no question before it ships) or `manual` (left for the operator to ship, nothing asked). The defaults are patch `auto`, minor `auto`, major `ask` — a major release is never shipped quietly, and a release whose size cannot be read resolves to `ask` rather than being shipped. An unset size inherits the project's `autonomous.merge_pipeline.projects.<project>.release_approval`, then the global value, then that default; a mode outside the three is refused with the key named, and `null` for a size clears it back to inheriting. The read answers show where the inheritance lands: `GET /api/autonomous/merge-pipeline` carries `release_approval_in_effect` (the resolved mode per size for the project), its text answers add a `Release approval: patch …, minor …, major …` line, and `GET /api/config` reads the block's effective `release_approval` back. The global value is set with `datawatch config set autonomous.merge_pipeline.release_approval.<size> <mode>`, `PUT /api/config`, MCP `config_set`, the comm channel `configure` (any other mode is refused with the key named before it is stored) or the three Release approval fields of the PWA's Automation settings page; one project's value goes under `autonomous.merge_pipeline.projects.<project>.release_approval.<size>` (or over MCP through the `merge_pipeline_release_approval_patch|minor|major` arguments of `autonomous_config_set` with `merge_pipeline_project`). The PWA's Merge pipeline card shows the mode in effect per size, and choosing a mode there saves that project's override. The daemon's merge run honours the mode through a release gate that applies it to every step that leaves the machine (tag, push, deploy, post-ship hooks), decided once per run before the first of them: a failed check holds the release for a person in any mode and is never asked about; `auto` ships with the checks passing; `ask` raises one yes/no "Ship this release?" question in the operator's question channel and the run ships only on a yes — a re-run for the same project, Automaton and size finds that question rather than raising a second one; `manual` holds and raises nothing; a question that cannot be raised fails the run short of the ship. **Operator review:** moving a size toward `auto` — above all `major`, which stays the operator's unless the operator changes it — is a decision to make deliberately and record with its evidence; the daemon's merge run now honours these modes, so `auto` means it ships that size without anyone — with the checks passing.

**Merge lock.** Merge runs into the same base repository are serialized: a run takes a lock on the repository before it starts and releases it when it ends, and a second run into that repository is refused with the holding run named. The lock is kept in `merge-locks.json` in the daemon store directory and survives a restart; a resumed run takes its own lock back. If that file is unreadable or corrupt, merge runs are refused until it is repaired or restored from a backup. There is no setting for the lock. Details: [howto/merge-pipeline.md](howto/merge-pipeline.md#the-merge-lock-one-merge-per-repository).

**Which branch.** A run merges into, and pushes, the project's default branch: the `default_branch` of its project record, else what `origin/HEAD` names, else `main`. The branch that is checked out never decides it; a run is refused unless that same branch is checked out. Where this section says main, it means that branch.

**Release version.** A branch ships as main: a branch is refused by the merge-version check before anything merges if it set a version of its own (or if the two version files disagree), and the release version is the next patch above main, computed after the merge by the `set-release-version` step. It is written into the files named in `version_files`, recorded on the run as `release_version`, added to the changelog heading, and named in the tag. The push is fast-forward-only: it refuses to push a head that would rewrite the remote and says so. If the remote's main moved since the merge, the run undoes its own work and redoes from the rebase step (up to three times), so the version is recomputed from the moved main. A run whose branches are all already in main releases nothing new: the release steps (version, changelog heading, README line, bump commit, tag, validator, push) are recorded as `skipped` and the deploy step still runs. The release steps are safe to run twice — a step that finds its work already done succeeds as a no-op — and a release tag that has been moved to another commit fails the `tag-release` step and is named; it is never moved. The release approval mode per size is a setting (see Release approval above); the size the pipeline steps today is patch. Details: [howto/merge-pipeline.md](howto/merge-pipeline.md#how-the-release-version-is-chosen).

**Release size.** How much a merge steps the project's version (`patch`, `minor`, `major` or `none`) is resolved per Automaton, most specific first: an explicit `release_size` on the Automaton (an explicit major applies under any `major_trigger`); then a completed Automation marked `milestone` steps major when `major_trigger` is `milestone`; then the `release_size_map` entry for the Automaton's kind; then the built-in (kind `feature` steps minor, kind `bug` steps patch, other kinds step no version). The size is never inferred from a diff, and a major is never inferred from a kind. An Automaton marked `breaking_change` is reported as one whose merge must go through the major approval mode whatever step it lands on. The keys are the release keys of `autonomous.merge_pipeline`, each overridable per project under `autonomous.merge_pipeline.projects.<project>`: `release_size_map` (built-in `feature: minor`, `bug: patch`), `major_trigger` (`manual` the default; `milestone` or `never`), `release_cadence` (`per_merge` the only accepted value — `batch` and `manual` are refused as not available yet) and `version_scheme` (`semver` the only accepted value — any other name is refused likewise). In this release the keys and the record flags are stored and resolved; the merge runner's version-bump step consuming the resolved size, and the release approval modes the `breaking_change` flag points at, are wired in the work that follows, so nothing set here changes a ship's bump until then.

**Shadow merge plan (Phase 4, shadow mode).** The daemon can also *plan* a finished Automaton's merge without doing it: one plan per Automaton with the release size (`patch`, `minor`, `major` or `none`), the version the bump step would set, the changelog heading and body drawn only from the Automaton's own changelog entry task (strict `## [version] - YYYY-MM-DD` heading plus a non-empty body; otherwise empty with source `missing` — nothing is invented), the README line, registry row and parity-issue flag, each conflict with its file class and resolution, each gate with its status (`pass`, `fail`, `timeout`, `skipped`, or `intermittent` — a test gate that failed first and passed when rerun, its failing lines kept as the finding and not blocking) and duration, and each finding with a code (`trial_merge_failed`, `conflict_unresolved`, `gate_fail` or `gate_timeout`, `changelog_missing`, `unmerged_task_branch`, `stray_root_file`, `lint_version_mismatch`, `lint_tool_unavailable`, `review_stale`) and whether it blocks. Before the trial merge the plan step checks the Automaton's own task branches: one named after the work branch (`<branch>--tasks-…`) holding commits the work branch does not blocks the plan with `unmerged_task_branch`, a recorded review verdict that names no commit, a commit the repository does not have, or a commit other than the branch head blocks it with `review_stale` (the verdict says nothing about the work the merge would land), and when any blocks the trial merge and every gate are recorded as skipped. The `test` gate that fails first is rerun once and, when it then passes, is recorded `intermittent`; when the `test` gate fails, its detail names the failing tests parsed from the run's `go test -json` output (in failure order) and the first assertion line of the first failing test, kept next to the original detail; the `lint` gate compares the local golangci-lint with the version the trial merge's CI workflow pins and fails with `lint_version_mismatch` on a difference; each gate's process starts in its own process group (unix) and the gate's timeout kills the whole group, so a hung PWA test suite — and everything it spawned — ends with the gate and nothing survives it; the planned version is derived from the default branch's version and the release size alone (a base that is not plain `X.Y.Z` is refused), and a trial tree that already carries the bump is reported as already at planned rather than bumped again, so a bump cannot be applied twice; the gate runner also runs any other make target of the project as a gate — the plans-link checker (`check-plans-links`) included, where a broken plan link fails the gate and the output reports only the count of broken targets; and the stray root file check (`stray_root_file`) flags one blocking finding per file the branch adds to the repository root that the base ref does not track. What each check does is in [howto/merge-shadow.md](howto/merge-shadow.md#the-plans-checks-and-gates). A plan is a record, not a queue: every stored plan has `applied` set to `false`, the store refuses a plan marked applied, and the trial merge that finds the conflicts runs in a throwaway worktree outside the project's tree, uncommitted (`--no-commit --no-ff`), with the scratch tree removed on every exit path — no branch, tag or ref is created or moved and nothing is pushed. One plan file per Automaton at `<data dir>/merge-plans/<id>.json`, written atomically (temp + rename); reads list the newest first and per-project retention prunes to the newest N (N ≥ 1). When the merge has landed and the shipped record is written for the Automaton, the daemon runs the shadow comparison in the background (time-boxed at two minutes; the ship path never waits on it, and a failure is logged and dropped): absent a stored plan it does nothing; with one it reads the landed state from the plan's base ref (or `main`) with `git show <ref>:<path>` — never the working tree — (the first `## ` heading of `CHANGELOG.md`, the `var Version` line of each pipeline version file, the `Current release` line of `README.md` matching the planned version, and the registry table row naming the Automaton, from the pipeline's post-ship registry file (with its `{project}` placeholder filled in) or `docs/plans/README.md` when the pipeline names none), grades each difference major (a version wrong or missing, a planned heading, README line or registry row landing nowhere, a required parity issue landing nowhere, or a gate absent from the supervisor's manual gate record when one is supplied) or minor (wording drift on the heading, README line or registry row, or a parity issue landing where the plan did not require one), and records each difference as a defect candidate under `<data dir>/defect-candidates/` (status `candidate`, content-derived key, idempotent by content, one file per Automaton, temp + rename; filing into the defect queue is a separate job; the `merge-comparisons/` store exists in the code but the post-ship flow does not write to it yet — the comparison itself is computed in memory and only its differences are persisted). [The plan, the comparison and the candidates are read-only state](howto/merge-shadow.md#where-the-shadow-state-is-read): REST `GET /api/autonomous/merge/shadow`, the `autonomous_merge_shadow_status` MCP tool, `datawatch autonomous merge-shadow status|compare <automaton-id>`, the comm verb `autonomous merge-shadow`, and the Merge shadow card on the Automation Setup and policy sub-tab. The stored **plans** are listed per project on every surface today; the **comparison** reads stay empty until the `merge-comparisons/` store wiring lands (the card is hidden meanwhile, the CLI answers “no merge shadow comparison exists”), and the defect candidates have no read surface at all — they are the JSON in the data directory you file into the defect queue. The supervisor's manual merge stays the source of truth, and every difference the comparison grades is a defect to review; an `intermittent` gate is a test to watch, a failed `test` gate's detail names the failing test and its first assertion (a stale expected count is a test to fix), and the blocking findings (`unmerged_task_branch`, `stray_root_file`, `lint_version_mismatch`, `lint_tool_unavailable`, `review_stale`) name what keeps the plan from being one the daemon would act on. The release approval modes, the daemon's push and tag, and conflict resolution by file class are separate parts of the same Phase 4 build (plan `plans/2026-11-03-autonomy-handover-plan.md`) and are not settings until they land. Four settings do govern the plan: `autonomous.merge_shadow.enabled` (on unless set to `false`), `autonomous.merge_shadow.gate_timeout` (the Go-duration budget each trial-merge gate may wait, default `20m`), `autonomous.merge_shadow.plan_keep` (how many plans are kept per project, default `200`) and `autonomous.merge_shadow.agreement_streak` (the agreement streak threshold — how many most-recent consecutive stored comparisons with no major difference read `met`, default `5` — exposed as `streak` on the REST, MCP, CLI and comm reads). Set them with `datawatch config set autonomous.merge_shadow.<key> …`, `PUT /api/config`, the comm channel's `configure`, or Settings > Automation > Merge shadow; the walkthrough is [howto/merge-shadow.md](howto/merge-shadow.md).

**Leftover merge trials.** A trial removes its own worktree however it ends. At start, before any new trial can begin, the daemon removes the trial folders a stopped daemon left under `<data dir>/merge-shadow-scratch`, unregistering each worktree from its repository first, and writes the audit event `autonomous_merge_trial_sweep` naming them. No setting governs it.

### Intermittent tests and load patterns

Tests are deterministic; a test that fails and then passes is a defect, not load. The merge check reruns a failed `test` gate once: a pass on rerun is recorded `intermittent`, files one defect record per test and commit, raises one alert named for the test, and does not block the merge (see [housekeeping repairs](howto/automaton-housekeeping-repairs.md) and [merge shadow](howto/merge-shadow.md)). The old CPU load test is removed; `make check-no-load-patterns` (also part of `make lint`) fails on any busy-loop or stress pattern in tests ([testing](testing.md#no-load-patterns-in-tests)). Operator review: every intermittent defect still needs a root-cause fix.

### Defect queue

`autonomous.defect_queue` tunes how incoming defects are grouped into batch Automata and which changes qualify for the one-task tiny-fix lane. It is on by default (`enabled: true`). `batch.size_cap` (default 5) caps defects per batch; `batch.grouping_keys` (default `project_area, shared_files, shared_surfaces`), `batch.allow_unrelated` (default false) and `batch.priority_rule` (`highest_member` or `first_member`) decide what shares a batch. `tiny_fix.enabled`, `tiny_fix.max_files` (default 3), `tiny_fix.allowed_path_globs`, `tiny_fix.allowed_kinds` and `tiny_fix.operator_visible_path_globs` decide which changes take the tiny-fix lane; an operator-visible change never does. Per-project overrides go under `autonomous.defect_queue.projects.<project>.<batch|tiny_fix key>`. A bad value sent through `PUT /api/config`, MCP, the CLI, the comm channel or the web settings is refused with the key named and nothing is written; a bad value written by hand into `config.yaml` is rejected on load. Intake decisions are appended to `defect_intake_decisions.jsonl` in the data directory; that file is the audit trail and needs no cleanup. Full walkthrough and the key table: [howto/automata-defect-queue.md](howto/automata-defect-queue.md).

### Post-ship hooks

Post-ship hooks are the small steps a project runs after a merge pipeline's push step succeeds: the built-ins `registry_row` (mark the project's registry row shipped), `parity_issue` (file a parity issue in a companion repository), `tag` (tag the release, skipping when the tag exists), `notify` (send a message through the daemon's notifier) and `mark_completed` (mark the Automaton whose branch just shipped Completed, with the release, merge commit and merge time, and record its landing as `landed` with the merge commit; it needs no target and is safe to repeat), or any shell command, in a list of at most 20 in run order. Off by default at two levels — the block's `enabled` switch and each hook's — and a failed hook never blocks or fails the ship: its failure is recorded on its own step with the detail redacted, the run keeps the result the pipeline's steps set, and the later hooks still run. Every enabled hook is one step of kind `post_ship_hook` in the merge run record (`pipeline_runs` of `GET /api/autonomous/merge`, the PWA's merge status view); when the run belongs to an Automaton each failed hook also appends one triage note (source `post_ship`) to that Automaton's triage record. The block is global, under `autonomous.merge_pipeline.post_ship`, and the daemon never guesses an empty target.

| Method | How |
|---|---|
| **YAML** | `autonomous.merge_pipeline.post_ship:` in `~/.datawatch/config.yaml` — `enabled`, `hooks` and the five target keys |
| **CLI** | `datawatch autonomous merge-pipeline post-ship set <key> <value>`; read with `post-ship show` |
| **Web UI** | Settings → the **Merge pipeline** card → the **Post-ship hooks** card directly below it |
| **REST API** | `PUT /api/config` with e.g. `{"autonomous.merge_pipeline.post_ship.enabled": true}`; read with `GET /api/config` |
| **Comm channel** | `configure autonomous.merge_pipeline.post_ship.<key>=<value>` |

The operator guide is [howto/post-ship-hooks.md](howto/post-ship-hooks.md).

### Deploy after ship

After a release ships the daemon can build, install, restart and health check itself. Every step is a setting under `autonomous.deploy` (`build_command`, `install_command`, `binary_path`, `restart_command`, `health_check`, `drain_timeout` default `10m`, `health_timeout` default `2m`) and an empty one does nothing, so nothing deploys until you set it up. The outcomes are done, skipped (nothing configured), deferred (final-gate tasks still running after `drain_timeout`), rolled back (the new binary failed its health check, lost a session or lost a capacity lease, so the previous binary is restored, the daemon restarts again and you are asked) and `rollback_failed` (the restore or the second restart failed; no further automatic action, and you are asked). The operator guide is [howto/deploy-after-ship.md](howto/deploy-after-ship.md).

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` > `autonomous:` > `deploy:` |
| **CLI** | `datawatch config set autonomous.deploy.<key> <value>`; `datawatch autonomous deploy show`; `datawatch autonomous deploy run` |
| **Web UI** | Settings > Automation > **Deploy** card (settings, last outcome, **Run now**) |
| **REST API** | `PUT /api/config` with `{"autonomous.deploy.<key>": "value"}`; `GET /api/autonomous/deploy`; `POST /api/autonomous/deploy/run` |
| **Comm channel** | `configure autonomous.deploy.<key>=<value>`; `autonomous deploy [show]`; `autonomous deploy run` |

**Merge run and deploy run requests are off by default** (`autonomous.merge_deploy_run_enabled`). While off, `POST /api/autonomous/merge/run` and `POST /api/autonomous/deploy/run` (and every deploy run action that sends the second) answer 403 naming the setting and write a `merge_deploy_run_refused` audit entry; reads stay available. A script or schedule that calls either route must have the setting turned on first. It also holds the supervisor loop's merge and deploy jobs (by hand or in a daemon pass, as the operator pause does) and the retry of a deferred deploy at daemon start; it does not hold finishing a deploy a restart interrupted. See [the definition](datawatch-definitions.md#autonomous-merge-deploy-run-enabled).

### Onboarding report

`datawatch automation onboarding-report` (also the PWA card, the `onboarding_report` tool, the chat verb `onboarding-report` and `GET /api/automation/onboarding-report`) lists what is configured, what is missing and what to try next. It runs six checks (`backends`, `models`, `projects`, `channels`, `memory`, `merge_pipeline`) and reads only configuration; it changes nothing. `onboarding_report.enabled` (default on) turns it off, `onboarding_report.disabled_checks` leaves chosen checks out, and `onboarding_report.include_next_steps` (default on) adds the suggestions. Change these three in the config file and restart the daemon. The operator guide is [howto/onboarding-report.md](howto/onboarding-report.md).

### Automation requirements report

`datawatch automation requirements-report` (same text by default, or `--format json`; the MCP tool `automation_requirements_report`, the chat verb `requirements-report [text|json]`, `GET /api/automation/requirements-report` — `?format=text` for plain text, and the PWA view) answers: *can this daemon run the Automata it is configured to run?* It is a report, not a gate: it changes nothing and blocks nothing.

It shows, from one shared renderer so every surface prints the same text:

- **What is required and what is configured** — at least one execution backend plus a planning and a verification backend; Claude and the local model pool are each optional, but at least one of the two providers must be configured.
- **The capability minimums** — the built-in per-capability floor (currently `classification_verdict`: Ollama 0.35.0 or newer for the `/v1/systemone` decision endpoint) plus the operator overrides under `autonomous.requirements.min_ollama.<capability>`. Each known compute node is then checked against the effective minimum: it *meets* it, *fails* it, or its version is *unknown* — an unparseable version fails closed and the capability is unusable on that node until a recheck proves it back at or above the minimum.
- **Per node** (`datawatch compute node versions <name>`, the MCP tool `compute_node_backend_versions`, `GET /api/compute/nodes/<name>/versions`, the chat verb `node-versions <name>`) — the node's kind, address, backend and reported version, and the minimums applied to that per-capability version. A node name that is not in the registry is refused (404).

**Override behaviour.** A key under `autonomous.requirements.min_ollama` overrides the built-in floor for that capability; an *empty* value clears the floor (the capability becomes version-agnostic); an unknown capability, an empty key, or a value that is not a dotted semantic version (e.g. `0.35.0`) is refused — a 400 on the write surfaces and nothing is written. All write surfaces (`PUT /api/config` with `autonomous.requirements.min_ollama.<capability>`, `datawatch config set`, the MCP `autonomous_config_set` / `config_set` tools, the comm `configure` verb, and the PWA settings) validate with the same rule, and changes apply without a restart. The operator guide is [howto/automation-requirements.md](howto/automation-requirements.md); the implementation notes are in [implementation.md](implementation.md).

### Model pull consent

The model-pull consent gate decides which models may be downloaded — both the compute-node model pull and the marketplace task pull must pass it before anything is pulled. It is **default-deny**:

- A model may be pulled when it is listed with `allowed: true`; or
- it is unlisted and its publisher is on the publisher list (a listed entry's `publisher`, else the leading `publisher/model` segment of the name; a plain name carries no publisher).

Everything else is refused, and the refusal names what to set (`autonomous.model_pull_consent.models` or `autonomous.model_pull_consent.publishers`). A listed entry with `allowed: false` is an explicit refusal and its `note` travels with the refusal, for example `refused: model "big-model-65b" is denied by operator — too large for the pool`. Matching is case-insensitive and ignores the `:tag` suffix: a listed `gpt-oss` matches a pull of `gpt-oss:20b`. The policy is read at pull time, so changes apply without a restart.

**Pulls and node certificates.** Consent decides what may be pulled; it does not decide how the node is trusted. A pull to an `https://` node always checks the node's certificate: it must verify against the system roots, plus the node's `tls_ca_file` when set, and match its `tls_cert_fingerprint` when pinned. There is no per-node off switch for pull verification — `verify_tls` is kept for configuration compatibility and `tls_insecure_skip_verify` (probes only) never applies to a pull. For a node whose certificate the system does not trust, set `tls_ca_file` or `tls_cert_fingerprint` on the node; see [howto/compute-nodes.md](howto/compute-nodes.md#verify-the-certificate-on-model-pulls).

**The set is complete.** Every write surface *replaces* the stored policy, it does not append: read what you have, compose the whole new list, write it back.

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `autonomous.model_pull_consent:` with `models` (list of `{name, allowed, note}`) and `publishers` (list of names) |
| **CLI** | `datawatch automation model-consent get` shows the policy; `datawatch automation model-consent set --model gpt-oss:120b --deny big-model-65b --publisher mistralai` stores the complete list (repeatable flags; `--deny` marks a listed refusal); `datawatch automation model-consent set --clear` empties the policy, after which every pull is denied |
| **Web UI** | Settings → \"Model pull consent\" — a checkbox per model (name + optional note) and chips to add or remove publishers; Save stores the composed list |
| **REST API** | `GET /api/automation/model-consent` (models with `allowed`/`note`, `publishers`, `decision_rule`); `PUT /api/automation/model-consent` with the complete policy — audited as `model_pull_consent_changed` |
| **Comm channel** | `autonomous model-pull-consent-get`; `autonomous model-pull-consent-set model=gpt-oss:120b [deny=big-model-65b] [publisher=mistralai]` or `autonomous model-pull-consent-set clear` (a refusal carries a trailing `note=`) |
| **MCP** | `automation_model_pull_consent_get`; `automation_model_pull_consent_set` with `models` (JSON array of model-name strings or `{name, allowed, note}` objects) and `publishers` (JSON array of names) |
| **Config key** | `datawatch config set autonomous.model_pull_consent '{"models":[{"name":"gpt-oss:120b","allowed":true}],"publishers":["mistralai"]}'` stores the whole policy (the keys `.models` and `.publishers` on their own are refused) — a bad entry rejects the whole `PUT /api/config` (400), as on every other write surface |
| **Allowed values** | Model names are non-empty strings; duplicate model names (case-insensitive, tag-ignoring) and empty publisher entries are refused on every write surface. A refusal of *one* key never writes anything. |

**A refusal in practice.** Every surface returns the gate's own reason, which names the policy keys to set. With no policy stored, a pull of an unlisted model is refused with:

```
refusing to pull model "big-model-65b": no model-pull consent is configured and
nothing is pulled without an explicit allow — list this model in
autonomous.model_pull_consent.models with "allowed": true, or allow its publisher
in autonomous.model_pull_consent.publishers
```

A listed refusal carries its note in the reason (`allowed: false` entries, e.g. the `--deny` CLI form which stores `denied by operator` as the note). The operator guide is [howto/model-pull-consent.md](howto/model-pull-consent.md).

### Git hosts

`git.hosts` is the list of git hosts the daemon may push to: one entry per host (a GitHub, a GitLab, a Gitea, a Bitbucket, or a plain git remote) with its `kind`, `base_url` (required for the self-hosted kinds), `credential_source` (`host_login` default, `vault`, or `broker`), `vault_secret` (the vault entry **name** holding the token, when the source is `vault`), and `sign_tags`/`signing_key` for signed tags. The list is validated at config load — every problem in the list is reported together, and one invalid entry fails the load. It is the credential and host model the autonomy handover plan builds the daemon's own push-and-tag on (Phase 4). With this change the daemon's per-host git work is implemented behind it — it can open a PR on GitHub and a merge request on GitLab (a GitLab Automaton used to hit a not-implemented stub; it now opens the MR via `glab mr create`), create issues on both via `gh issue create` / `glab issue create`, create releases on both via `gh release create` / `glab release create`, and clone and push to every kind (for GitLab HTTPS remotes, git's local credential helper is set to `glab auth git-credential`, so the push rides the `glab` host login; the plain-git kinds push over plain `git`; on those kinds pull requests, issues and releases stay manual — there is no forge API, and the daemon says so instead of attempting it). The per-project release-and-merge loop that consumes the host list is the follow-up; until it lands the live surfaces are the config block, the two REST reads, the PWA settings card, the field and list writes (below), and those per-host operations, all already in use. Two consumers of the list are live: the **repo CI watch** lists a watched repository's runs through the host when its origin resolves to one of your `github`/`gitlab` entries (read-only — the watch never reruns, cancels or deletes a host-listed run, and a `pending` run there never becomes `hung` because the listing has no start time), and the **post-ship `parity_issue` hook** files the companion issue through the host when the merge pipeline's runner carries the project's remote and your host list (today the daemon's supervisor path runs with a plain runner, so the issue still goes out with `gh issue create` — the host wiring is the Phase 4 follow-up). Every completed facade operation against a host is also written to the operator audit log as one `host_git_operation` entry (host name and kind, the operation, the repository, the ref or title, and the credential source; a token is never part of the entry, and an audit-write failure never fails the operation itself) — read it in the [Audit & Access Logging](howto/audit-logging.md) howto.

**Per-host operations.**

- `github` — `gh pr create` (PR URL), `gh issue create` (issue URL), `gh release create <tag>` (release URL), list a ref's runs with `gh run list --repo <owner/name> --branch <ref>` (the repo CI watch's read; 15-second bound)
- `gitlab` — `glab mr create` (MR URL), `glab issue create` (issue URL), `glab release create <tag>` (release URL), clone/push via the `glab` credential helper (SSH unchanged), list a ref's pipelines with `glab api projects/<owner%2Fname>/pipelines?ref=<ref>` (the repo CI watch's read; 15-second bound)
- `gitea` / `bitbucket` / `git` — clone/push via plain `git`; PR, issue and release return the explicit "no forge API integration; open the change in the host's web interface" answer, and the CI-run list is not attempted (the watch records the host as unavailable for listing)

Every CLI call is bounded (30-second cap), runs with the credential source's environment slice, and never stores or logs a token. GitLab token minting is still unimplemented (the broker's mint flow is GitHub-only).

**Write.**

| Method | How |
|--------|-----|
| **YAML** | `config.yaml` → `git:` → `hosts:` — the block with per-field comments in [config-reference.yaml](config-reference.yaml); the **whole-list write** — how a host is created, renamed or removed (here, on the card, or the `git.hosts` list key on REST) |
| **Web / PWA** | Settings → General → **Git hosts** card ([howto](howto/connect-git-host.md)) — Add / Remove / **Save git hosts**: local validation of the whole list first (a failure names the host number and the reason), then one `PUT /api/config` of the `git.hosts` list — the same whole-list write; the editor stays off until the config loads, so a save can never overwrite a list the operator never saw |
| **REST** | `PUT /api/config` with `git.hosts` (a JSON array — the whole list) or one or more `git.hosts.<name>.<field>` keys (field edits to an existing host; the patch is judged atomically over the final list — a single write can set `credential_source: vault` together with its `vault_secret`; an unknown host or field, a bad kind or a non-boolean `sign_tags` refuses the whole write, nothing is applied) |
| **CLI** | `datawatch config set git.hosts.<name>.<field> <value>` — the field write through the daemon; the reply echoes the key, never the value; a `credential_source` or `vault_secret` change prints the host's readiness result |
| **Comm channel** | `configure git.hosts.<name>.<field>=<value>` — the same field write; the reply names the key, never the stored value |

**Read.**

| Method | How |
|--------|-----|
| **CLI** | `datawatch config get git` (or `datawatch config get git.hosts`) — the block with defaults applied (`credential_source` read back as `host_login` when empty); **`datawatch git-hosts`** — every configured host with its readiness, against the daemon (the source of truth for the applied config) |
| **REST API** | `GET /api/git/hosts` — every host with its **live readiness**: `kind`, the credential source, the vault secret name, plus `logged_in`, `account`, `scopes` and the `has_repo_scope`/`has_workflow_scope` (github) or `has_api_scope` (gitlab) booleans, and `problem` + `fix_command` when something is missing. All readiness reads are read-only and bounded by a 15-second deadline. `GET /api/config` reads the raw block. Both require the config-read federation capability |
| **Web / PWA** | the **Git hosts card** in Settings → General — the same list with each host's readiness row (state, account, scope status), the plain-language problem and fix command when present |
| **MCP** | `get_config` with `section: git` returns the `git` block, hosts list included; **`git_hosts_status`** (no arguments) returns every configured host with its readiness — the same data as `GET /api/git/hosts` |
| **Comm channel** | **`configure git.hosts list`** — every host's name, kind, credential source and vault entry name; never a token. The generic `config` reads also carry the block |

**Test one host.** `POST /api/git/hosts/<name>/test` (REST), the MCP tool **`git_hosts_test name=<name>`**, the **Test connection** button on the PWA card (by the host's saved name — a new or renamed host must be saved first), or the comm channel's REST passthrough where one exists — all the same answer. It first runs the readiness check (a readiness problem returns `ok: false` with the problem and the `fix_command` and stops), then one live probe under the same 15-second deadline — `gh api user` for github, `glab api user` for gitlab, `git ls-remote` for the other kinds — and reports the account connected as. An unknown name is a 404 (a tool error on MCP).

**Token rule.** No surface returns a token: the vault credential appears only as its entry name (`vault_secret`), a `vault`-sourced host's token is placed only in the one host command's environment (`GH_TOKEN` / `GITLAB_TOKEN` / `DATAWATCH_GIT_TOKEN`), and any token-shaped value or `user:password@` credential that reaches an answer is written out as `[redacted]`. Creating or rotating the vault entry itself is the [secrets](howto/secrets-manager.md) surface.

**Rotating a vault credential.** Rotate the entry in the vault under the same name and the host is unchanged — the config stores the name, not the value. Pointing the host at a different entry is now a one-field write (`vault_secret` field key, any write channel above) rather than a list edit.

**Removing a host.** Remove its entry from the `hosts:` list — a whole-list write (the `git:` block in YAML, or the `git.hosts` key on `PUT /api/config`); a dotted key cannot remove a host, it can only address one that exists. An unconfigured name immediately becomes a 404 on the readiness and test reads.

**Review items for the operator.** No release-and-merge loop consumes `git.hosts` yet — `sign_tags`/`signing_key` are configured but unused in a shipping path until the daemon push-and-tag lands (the signed-tag host primitive exists — a tag created against a host with `sign_tags: true` is signed with `git tag -s`; an empty `signing_key` omits `-u` and leaves the key to git's own configuration, the daemon performs no refusal — nothing in a shipping path calls it yet; the follow-up in [plans/2026-11-03-autonomy-handover-plan.md](plans/2026-11-03-autonomy-handover-plan.md), Phase 4); the repo CI watch's host path is read-only (no rerun, cancel, deletion, and no `hung` state — the listing has no start time); the `parity_issue` hook's host routing is live only when the pipeline runner carries the host (today its issues go out with `gh issue create`); the plain-git kinds (`gitea`, `bitbucket`, `git`) have no forge API, so pull requests, issues and releases on them are manual; GitLab token minting is unimplemented (broker mint is GitHub-only); the PWA card's Test connection runs by saved name, and the card has no `sign_tags`/`signing_key` fields (preserved from the loaded config on save; a host added from the card starts with signing off); and the two REST reads authenticate as config-read, so deciding whether the connection test deserves its own capability gate is open. See [howto/git-hosts.md](howto/git-hosts.md) and [howto/connect-git-host.md](howto/connect-git-host.md).

### Ownership ledger

`<data_dir>/ownership/` holds the ownership ledger, the record of what datawatch creates: one JSON file for each recorded thing, naming it, the machine and repository it is in, what owns it, when it ends and its state (`alive`, `ended`, `removed` or `work_to_keep`). With encryption on, each file is sealed; only the kind, state, ids and dates stay readable. Every write is in the audit log as `ownership_row_created` or `ownership_row_updated`. The daemon opens the ledger when the web server is enabled. Without a ledger, work is created as before and nothing is recorded. Recorded in it: Automaton and task work trees and branches when they are made; the temporary files and folders made for a session and its commit-guard folder; new session folders and new Automaton scratch folders in the data folder (the folders of datawatch's own supervisor and acceptance reviews are recorded as kept until released); each per-session tool server entry datawatch adds to Claude's MCP list; and, for each merge run, its folders, work trees, branches, release tag marker and leftover processes, and for each memory-limited command, its temporary folders and scope. A row is marked removed when a check finds the thing removed: a session folder when the retention clean-up deletes it, a tool server entry when datawatch removes it, a merge-run or command row when its run or command closes or when the next run clears up after a killed one; a removal that failed, and a process still running at that point, keep their rows. One removal rests on the ledger: when a session ends, temporary files and folders known only from the ledger (made before the last daemon start) are removed with `autonomous.automation.cleanup_mode` `on`, listed in the daemon log with `report` and left with `off`. When the ledger opens, a folder or a file that does not end in `.json` is ignored, and a row file that cannot be read, has no id or uid, or is not named after its uid plus `.json` is logged and skipped; neither stops the ledger from opening. Nothing else is removed because of it. It is not the capacity ledger. A row ends by its end rule: with its owner (`owner_end`); a set number of days after its owner ends (`days_after_owner_end`, with the days set above zero); when the Automation it belongs to is completed or dropped (`automation_completed_or_dropped`); or only when the operator releases it (`operator_releases`). Nothing is recorded with the Automation rule yet.

## 5. Signal Account Management

### Find your group ID

```bash
# List all joined Signal groups
signal-cli -u +12125551234 listGroups
# Output:
# Id: abc123base64groupid==  Name: AI Control  Active: true  Members: +12125551234, +19175559876
```

### List linked devices

```bash
signal-cli -u +12125551234 listDevices
# Output:
# Device 1 (primary): iPhone, last seen: 2026-03-24
# Device 2: hal9000, last seen: 2026-03-25
# Device 3: nas, last seen: 2026-03-25
```

### Remove a linked device

```bash
signal-cli -u +12125551234 removeDevice --deviceId 3
```

### Re-link a device (after removal or key rotation)

```bash
# Interactive re-link with QR in terminal
datawatch link

# Or using signal-cli directly
signal-cli --config ~/.local/share/signal-cli link -n myhost
```

### Unregister from Signal entirely

```bash
signal-cli -u +12125551234 unregister
```

---

## 6. Backup and Recovery

### What to back up

| Path | Contents | Importance |
|---|---|---|
| `~/.datawatch/config.yaml` | All daemon configuration | Critical — required to restart |
| `~/.datawatch/sessions.json` | Session state and history | Important — lose this and running sessions can't be resumed |
| `~/.local/share/signal-cli/` | Signal account keys and identity | Critical — lose this and you must re-link from scratch |
| `~/.datawatch/identity.yaml` and `~/.datawatch/identity-backups/` | The operator identity and the daemon's own timestamped copies of it | Important — it is injected into every session; the backups are what bring it back after a bad save |
| `~/.datawatch/logs/` | Session output logs | Nice to have — historical output |
| `~/.datawatch/status-history.log` | When statuses changed (see [Status history](#status-history)) | Nice to have — cannot be rebuilt |
| `~/.datawatch/result_store.json` | Results that agents and jobs stored (see [Result store versions](#result-store-versions)) | Important if your jobs pass results through it |

Autonomous Automata state lives as plain JSONL files under the autonomous data directory: `prds.jsonl` (Automata) and, alongside it, `automations.jsonl` (Automations — named groups of Automata with next-step edges). Both are captured automatically by any backup of that directory.

**Automation advance and idle alert.** An active Automation starts its next Automaton by itself when the current one reaches a terminal state; after a daemon restart it reconciles once boot-resume has finished (a member that finished while the daemon was down advances, a running one is left alone). `autonomous.automation.idle_alert_minutes` (default `0` = off, whole minutes) raises one alert when an active Automation has had no member running that long; it is read live, so changing it needs no restart. See [howto/automation-queue-advance.md](howto/automation-queue-advance.md).

**Progress engine settings.** Every parameter of the progress engine is a configuration key, changed live with no restart. A bad value is rejected (HTTP 400, or an error on load) and nothing is written.

| Key | Default | Meaning |
|---|---|---|
| `autonomous.progress.lanes` | `0` (= 5) | Parallel lanes of Automata the utilization figures assume. Whole number >= 0. |
| `autonomous.progress.inactive_gap_hours` | `0` (= 3) | Hours without activity that count as an inactive window. Number >= 0. |
| `autonomous.progress.backlog_path` | `docs/plans/README.md` | Backlog file. A relative path resolves against `autonomous.worktree_base_repo` when set, else the daemon working directory. |
| `autonomous.progress.since` | empty | First day counted, `YYYY-MM-DD`; empty = the first record's creation date. |
| `autonomous.progress.snapshot_retention_days` | `0` (= 90) | Days saved progress snapshots are kept. Whole number >= 0. |

Each key is reachable through all five configuration methods (MCP agents use `config_set` with the same keys, or the `progress_lanes`, `progress_inactive_gap_hours`, `progress_backlog_path`, `progress_since` and `progress_snapshot_retention_days` arguments of `autonomous_config_set`):

| Key | YAML (`autonomous.progress:` block) | CLI | Web UI (Settings → General → Autonomous) | REST | Chat |
|---|---|---|---|---|---|
| `autonomous.progress.lanes` | `lanes: 5` | `datawatch config set autonomous.progress.lanes 5` | *Progress lanes* | `PUT /api/config` `{"autonomous.progress.lanes": 5}` | `configure autonomous.progress.lanes=5` |
| `autonomous.progress.inactive_gap_hours` | `inactive_gap_hours: 3` | `datawatch config set autonomous.progress.inactive_gap_hours 3` | *Progress inactive gap* | `PUT /api/config` `{"autonomous.progress.inactive_gap_hours": 3}` | `configure autonomous.progress.inactive_gap_hours=3` |
| `autonomous.progress.backlog_path` | `backlog_path: docs/plans/README.md` | `datawatch config set autonomous.progress.backlog_path docs/plans/README.md` | *Progress backlog file* | `PUT /api/config` `{"autonomous.progress.backlog_path": "docs/plans/README.md"}` | `configure autonomous.progress.backlog_path=docs/plans/README.md` |
| `autonomous.progress.since` | `since: "2026-09-01"` | `datawatch config set autonomous.progress.since 2026-09-01` | *Progress start date* | `PUT /api/config` `{"autonomous.progress.since": "2026-09-01"}` | `configure autonomous.progress.since=2026-09-01` |
| `autonomous.progress.snapshot_retention_days` | `snapshot_retention_days: 90` | `datawatch config set autonomous.progress.snapshot_retention_days 90` | *Progress snapshot retention* | `PUT /api/config` `{"autonomous.progress.snapshot_retention_days": 90}` | `configure autonomous.progress.snapshot_retention_days=90` |

**Archive settings.** `autonomous.archive.retention_days` (default `0` = 30) is how many days old a completed, shipped or cancelled Automaton must be before it is archived; a negative number is rejected (HTTP 400, or an error on load). `autonomous.archive.enabled` (default `true`) lets the daemon archive on its own; `false` means only the explicit migration command archives. Both are changed live and reachable everywhere:

| Key | YAML (`autonomous.archive:` block) | CLI | Web UI (Settings → General → Autonomous) | REST | Chat |
|---|---|---|---|---|---|
| `autonomous.archive.retention_days` | `retention_days: 30` | `datawatch config set autonomous.archive.retention_days 30` | *Archive retention* | `PUT /api/config` `{"autonomous.archive.retention_days": 30}` | `configure autonomous.archive.retention_days=30` |
| `autonomous.archive.enabled` | `enabled: true` | `datawatch config set autonomous.archive.enabled true` | *Archive finished Automata automatically* | `PUT /api/config` `{"autonomous.archive.enabled": true}` | `configure autonomous.archive.enabled=true` |

MCP agents use `config_set` with the same keys, or the `archive_retention_days` and `archive_enabled` arguments of `autonomous_config_set`.

**What the archive does.** A finished Automaton (completed, shipped or cancelled, with its last update older than the retention) is otherwise read in full at every start. The archive moves its bulky parts into one file, `<data dir>/autonomous/archive/<id>.json`: the decision log, every task's session history, long task errors, the generated memory report and the raw judge text. The live record keeps its identity, status, timestamps, counts, shipped state, tags, links, and every story and task with its id, title, status and short fields, plus an `archive` marker. Counts, list rows, cost and the summary index read the same as before. No data is deleted: the live record and the archive file together hold everything the original held, and restoring puts it back byte for byte.

An Automaton with a running task, an open session, or a completed record whose branch is not merged is skipped, never forced. The daemon archives on its own at low frequency when `autonomous.archive.enabled` is true, and never while an Automaton write is in progress; it only reads and rewrites record files and never touches a session.

| Surface | How |
|---|---|
| Dry-run report (nothing written) | `datawatch autonomous archive` (or `--dry-run`), `POST /api/autonomous/archive`, MCP `autonomous_archive`, chat `autonomous archive` |
| Archive now | `datawatch autonomous archive --apply`, `POST /api/autonomous/archive` with `{"dry_run": false}`, MCP `autonomous_archive` with `dry_run=false` |
| Read one archive | `datawatch autonomous archive --id <id>`, `GET /api/autonomous/prds/{id}/archive`, MCP `autonomous_prd_archive` |

An apply run first copies every touched record (the record file and its side files) to `<data dir>/autonomous/archive-backups/<time>/` and checks each copy by size and SHA-256; if one copy does not verify it stops before changing anything. It then archives one Automaton at a time, checking each archive before rewriting the live record, so an interrupt leaves every record at its old or new generation. A second run finds nothing more to do. Backups are kept; delete them yourself once you are satisfied.

**Project roll-up and read speed.** The project roll-up (`GET /api/projects/{name}/rollup`, MCP `project_rollup`, `datawatch projects show`), the project timeline, History and the progress counts are read from an in-memory summary of each Automaton kept by the store, not from copies of the full records, so a read does not slow down as Automata gain spec and task text. The summary is rebuilt from the store on start and kept current on every write. The finished roll-up is cached per project, window and store revision, with the project configuration and the Automation list part of the key: a repeat read does no work, and a write to any Automaton, a project change or an Automation change rebuilds it on the next read (concurrent first reads of one key share one build). Points are worked out once per store revision, and the read-only merge proof is remembered per work branch, so a read runs no git for an Automaton whose proof is known. It adds no configuration key, no stored state and no endpoint, needs no restart, and the response shape is unchanged; `generated_at` is the build time. See [howto/projects-tab.md](howto/projects-tab.md#4-read-the-roll-up).

**Project timeline.** The per-project read of when each plan, Automaton and task started and finished (`GET /api/projects/{name}/timeline`, MCP `project_timeline`, `datawatch projects timeline`, chat `project timeline`) is a pure read: no configuration key, no state, nothing stored, so nothing to change live and nothing that needs a restart. It needs autonomous enabled (503 otherwise) and, for a federated peer, the autonomous read capability. It returns one level per call, paged with `limit` (1 to 200, default 50) and `cursor`, so a large project is read in small pages; `focus` returns one plan's Automata and tasks in one unpaged reply. Each row also carries its `start`, `end`, `status` (completed, running, waiting, blocked, failed or cancelled) and `release`; task rows carry `depends_on`, and Automata-level and `focus` replies carry `edges`, the chain between Automata. The status, spans, dependency order and edges are worked out on each read from the Automaton summary (see *Project roll-up and read speed*), so nothing is stored and no setting changes them. The web app's Projects Gantt and Focus view draw it; the expanded rows are remembered per browser in local storage (`cs_projects_gantt_expanded_<project>`) and so is the dependency-edge choice (`cs_projects_gantt_edges`: `on`, `all` or `off`), nothing daemon-side. See [howto/projects-tab.md](howto/projects-tab.md#the-project-timeline).

**Timeline chart.** The interval chart of the Automata (the Gantt-style view across all projects — every task as a bar with its start and end, blocked and waiting intervals, the today marker and the projected finish) is a pure read: no configuration key, no state, nothing stored when it is read, and therefore nothing to change live and nothing that needs a restart. It needs autonomous enabled (the route answers 503 when autonomous is off) and, for a federated peer, the autonomous read capability. Every surface — `GET /api/autonomous/timeline`, MCP `autonomous_timeline`, `datawatch autonomous timeline` (with `--json` for the raw body), and the `timeline` comm channel command — decodes the exact same object, so the surfaces can never disagree. See [howto/automata-timeline.md](howto/automata-timeline.md).

### Status history

The daemon appends status changes to `<data dir>/status-history.log` (by default `~/.datawatch/status-history.log`), encrypted when encryption is on. Include it in your backups. There is no setting, and no screen, command or API reads it yet.

| Object | What is recorded |
|---|---|
| Automaton, story, task | created, status change, removed |
| Automation and its members | created, status change, removed, and changes to the path between members |
| Plan | created, state change, archived, order change |
| Session | state change |

For Automata, stories, tasks, Automations and plans an entry is written after the change itself is saved. A session record is written to disk later (see session.store_flush_interval, 1 second by default), so after a crash the history can be one step ahead of the session. If the history cannot be written, the change is kept and the daemon logs a warning. Objects that already existed when recording began get no entry until they next change.

**Nothing rotates or prunes the file yet**, and the daemon keeps all of it in memory. With titles of 50 characters a task status change takes about 480 bytes (520 encrypted), so 100 changes add about 48 KB (52 KB). Longer titles take more.

If the file is damaged, or was written with a different encryption setting from the current one, the daemon warns `status history is off` at start and runs without recording. Rename the file and restart to begin a new one.

### Result store versions

The agent result store is `<data dir>/result_store.json` (by default under `~/.datawatch/`). Before each save the daemon or command copies the file as it stood to `result_store.json.ver-<number>` next to it and keeps the last five. The copies hold the payloads in plain JSON, readable only by the account that runs datawatch.

To get lost entries back:

1. Stop the daemon and anything else that writes results. Every put, delete and expiry is a save, and five saves are enough to push the good copy out.
2. List the copies with `ls -l ~/.datawatch/result_store.json.ver-*`. A copy's time is when that state was replaced.
3. Run `datawatch result restore <number>`, then check with `datawatch result list`.
4. Start the daemon again.

The state you replaced is kept as the newest version, so the restore can be undone the same way. A restore is not written to the audit log. If a save cannot write its copy (for example on a full disk), the change is not saved.

### Identity backups

The daemon protects the operator identity (`identity.yaml` in the data
directory) on its own. You do not schedule anything; this is what it does and
where to look.

- **Location.** `identity-backups/` next to `identity.yaml`, by default
  `~/.datawatch/identity-backups/`. The folder is created on the first backup
  (mode `0700`); each file is mode `0600`. One file per backup, named
  `identity-<UTC timestamp>.yaml` with the time to the millisecond, for example
  `identity-20261029T101500.000Z.yaml`. Names sort oldest to newest. Two backups
  in the same millisecond get a `_001`, `_002` suffix.
- **When a backup is made.** Before every write that replaces `identity.yaml`:
  a save from any surface, a Reset and a Restore. Nothing is made when the
  current file is missing or has no content, or when it matches the newest
  backup apart from its `updated_at` line. If the backup cannot be written
  the daemon does not write the identity, and the save fails with an error.
- **Retention.** The newest `identity.backups_to_keep` files are kept and older
  ones are removed at the next write. Default 10, minimum 1; a lower or
  non-numeric value is refused (`PUT /api/config` answers 400). The key is
  live, so a change needs no restart. Set it like any configuration key (YAML
  `identity.backups_to_keep`, `datawatch config set identity.backups_to_keep 20`,
  `PUT /api/config`, `configure identity.backups_to_keep=20` in chat, or
  Settings → Automata → Identity in the PWA). A lower number removes the surplus
  at the next write, not at once.
- **Empty-write refusal.** A save with no content over a saved identity is
  refused with HTTP 409 `identity_wipe_refused` and recorded in the audit log
  (action `identity_set_refused`); Reset (`POST /api/identity/reset`,
  `datawatch identity reset`, the PWA Reset button, MCP `reset_identity`) is
  the only way to clear it, and keeps a backup. Restores and resets are audited
  as `identity_restore` and `identity_reset`.
- **Restore.** `datawatch identity backups` lists them and
  `datawatch identity restore [--backup <name>]` brings one back. The same is on
  the PWA (Settings → Automata → Identity → Restore), MCP (`identity_backups`,
  `restore_identity`), REST (`GET /api/identity/backups`,
  `POST /api/identity/restore`) and chat (`identity backups`,
  `identity restore <name|latest>`). A restore backs up the identity it
  replaces, so it can be undone. See
  [howto/identity-and-telos](howto/identity-and-telos.md#backups-restore-and-the-empty-write-guard).
- **Restore by hand.** With the daemon stopped, copy the chosen file over
  `identity.yaml` and start the daemon again:

  ```bash
  systemctl --user stop datawatch
  cp ~/.datawatch/identity-backups/identity-20261028T080000.000Z.yaml ~/.datawatch/identity.yaml
  chmod 600 ~/.datawatch/identity.yaml
  systemctl --user start datawatch
  datawatch identity get
  ```

  Stopping the daemon first matters: a running daemon rewrites the file on its
  next save, and a copy made during a save can be lost. If the daemon uses a
  different data directory, use that one.
- **In your own backups.** The `tar` backup below takes `identity-backups/` with
  the rest of `~/.datawatch/`. The folder only holds the last few identities
  the daemon saw, so keep a copy elsewhere of a backup you want to keep for
  good.

### Backup command

```bash
tar czf datawatch-backup-$(date +%Y%m%d).tar.gz \
  ~/.datawatch/ \
  ~/.local/share/signal-cli/
```

### Restore on a new machine

1. Install dependencies: `signal-cli`, Java 17+, `tmux`, `claude` (claude-code CLI), `datawatch`

2. Restore the backup:
   ```bash
   tar xzf datawatch-backup-20260325.tar.gz -C ~/
   ```

3. Verify the restored config points to the correct paths:
   ```bash
   cat ~/.datawatch/config.yaml
   ```

4. Start the daemon:
   ```bash
   datawatch start
   ```

5. Verify it connects to Signal:
   ```bash
   journalctl --user -u datawatch -f
   # Look for: "subscribed to Signal messages"
   ```

Note: Sessions that were `running` on the old machine will be marked `failed` on resume because their tmux sessions no longer exist. This is expected.

---

## 7. Troubleshooting

### signal-cli not found in PATH

**Symptom:** `datawatch start` fails with `signal-cli: executable file not found in $PATH`

**Fix:**
```bash
# Check if signal-cli is installed
which signal-cli

# If not found, install it:
wget https://github.com/AsamK/signal-cli/releases/latest/download/signal-cli.tar.gz
tar xf signal-cli.tar.gz
sudo mv signal-cli-*/bin/signal-cli /usr/local/bin/
sudo mv signal-cli-*/lib/ /usr/local/lib/signal-cli/

# For systemd services, the PATH may differ from your shell PATH
# Add to the service override:
sudo systemctl edit datawatch
# Add:
# [Service]
# Environment=PATH=/usr/local/bin:/usr/bin:/bin
```

### Java not installed or wrong version

**Symptom:** signal-cli starts but immediately exits, or shows `UnsupportedClassVersionError`

**Fix:**
```bash
# Check Java version
java -version
# Need: java version "17" or higher

# Install Java 17+ (Ubuntu/Debian)
sudo apt-get install openjdk-17-jre-headless

# Install Java 17+ (Fedora/RHEL)
sudo dnf install java-17-openjdk

# Install Java 17+ (macOS)
brew install openjdk@17

# Set JAVA_HOME if multiple versions installed
export JAVA_HOME=/usr/lib/jvm/java-17-openjdk-amd64
```

### QR code appears but scanning fails

**Symptom:** QR is displayed, Signal scanner reads it, but linking fails or times out

**Possible causes and fixes:**

1. **signal-cli config directory permissions:**
   ```bash
   ls -la ~/.local/share/signal-cli/
   # Should be owned by your user with 700 permissions
   chmod 700 ~/.local/share/signal-cli/
   ```

2. **Clock skew:** Signal is sensitive to time drift. Check your system clock:
   ```bash
   timedatectl status
   # Ensure NTP is synchronized
   sudo timedatectl set-ntp true
   ```

3. **QR code expired:** The sgnl:// link expires after a few minutes. Run `datawatch link` again and scan immediately.

4. **Wrong Signal account:** Ensure the account number in `config.yaml` matches the Signal account you're scanning with.

### Sessions not resuming after restart (tmux sessions gone)

**Symptom:** After `systemctl restart datawatch`, all sessions show as `failed`

**Explanation:** This is expected behavior. When the daemon restarts, it checks whether the tmux session for each `running`/`waiting_input` session still exists. If the machine was rebooted or tmux was killed, those sessions are gone and are marked `failed`. The restart check is separate from the finaliser: it runs first, and a restart still marks these sessions `failed`. The finaliser, which the daemon starts right after that check and then re-runs every `session.finalise_interval_minutes`, never changes a record already in a final state. It finalises other gone records as `complete` (its output ends with `DATAWATCH_COMPLETE:`) or `killed` (anything else), with `ended_at` and `end_note`. A terminal lost while the daemon runs also ends the session `failed` unless it had shown it was done, with one alert listing every one found: see [A session whose terminal is lost](howto/sessions-deep-dive.md#a-session-whose-terminal-is-lost). See [Gone session records and the shared live judgement](#restart-safety).

**Prevention:**
- Use tmux server persistence plugins (e.g. `tmux-resurrect`) to restore tmux sessions across reboots
- Only restart the daemon, not the whole machine, to preserve running sessions
- For the daemon itself: `systemctl restart datawatch` preserves tmux sessions; only a machine reboot or `tmux kill-server` loses them. Which restart cases are covered, and which are not, is in [Restart safety](#restart-safety)

### Planning not restored after daemon restart (PRD was mid-decompose)

**Symptom:** The daemon restarted while a PRD was in `planning` state.

**Expected:** The PRD stays in `planning`. At boot the daemon re-attaches a reader to the live planner session, or takes a finished plan through its checks, or starts planning again. A further planner waits while the operator pause is on.

**If the PRD went to `draft` instead:** read its last decompose failure. A re-attached or recovered plan that cannot be parsed returns the PRD to `draft`; plan it again with `datawatch autonomous prd-plan <id>`.

### PWA can't connect (port, firewall, Tailscale)

**Symptom:** Browser shows "ERR_CONNECTION_REFUSED" or WebSocket fails to connect

**Diagnostic steps:**

```bash
# 1. Verify the daemon is running and listening
systemctl --user status datawatch
curl http://localhost:8080/api/health

# 2. Check the port is open
ss -tlnp | grep 8080

# 3. Find your Tailscale IP
tailscale ip -4

# 4. Test connectivity from the phone (via Tailscale)
# On the server:
curl http://$(tailscale ip -4):8080/api/health

# 5. Check for firewall rules blocking the port
sudo ufw status
# If firewall is active, allow the port on the Tailscale interface:
sudo ufw allow in on tailscale0 to any port 8080

# 6. Verify Tailscale is connected on both devices
tailscale status
```

### claude-code not found (PATH in service environment)

**Symptom:** Session starts, tmux session is created, but immediately transitions to `failed`. Logs show `claude: command not found`.

**Cause:** systemd services have a restricted PATH. The `claude` binary may be in a location not on the service's PATH (e.g. `~/.local/bin`, `~/.npm/bin`, `/usr/local/bin`).

**Fix:**

Option 1 — Set the full path in config:
```yaml
session:
  claude_code_bin: ~/.local/bin/claude
```

Option 2 — Add the PATH to the systemd service:
```bash
systemctl --user edit datawatch
# Add:
# [Service]
# Environment=PATH=~/.local/bin:/usr/local/bin:/usr/bin:/bin
```

### Group ID not found / wrong format

**Symptom:** Daemon starts, no errors, but Signal messages are ignored

**Diagnosis:**
```bash
# List all groups your account knows about
signal-cli --config ~/.local/share/signal-cli -u +12125551234 listGroups
```

**Common issues:**
- Group ID in config is missing the trailing `==` (base64 padding) — copy the full ID from `listGroups` output
- Using the wrong account number — the phone number must match the account that joined the group
- The device is not yet linked — run `datawatch link` and scan the QR

### Multiple machines replying (expected behavior explanation)

**Symptom:** You send `list` and receive two or more replies from different machines

**This is expected behavior.** Each machine running `datawatch` in the same Signal group will receive and process `list` commands independently, replying with its own sessions. Each reply is prefixed with `[hostname]` so you know which machine is responding.

To send a command to a specific machine's session, use the hostname-prefixed ID:
```
status myhost-a3f2
send myhost-a3f2: yes
```

Short IDs (`a3f2`) work if only one machine has a session with that ID. If both machines have a session `a3f2`, the command is ambiguous — each machine will act on its own `a3f2` session.

---

### Auto-commit refused

**Symptom:** An automatic commit fails with an error beginning `auto-commit refused:`, prefixed with the repository directory:

```
~/project: auto-commit refused: 12504 files staged exceeds the limit of 10000 (MaxStagedFiles). Narrow the write scope (read_dirs/write_dirs) so the commit stages fewer files, or point the project directory at a repository rather than a home directory.
```

**What it means:** The commit would have staged more files than the staged-file limit allows (`MaxStagedFiles`, default 10000). Datawatch refused rather than commit a whole directory tree. The usual cause is a session write scope that covers a directory holding a large number of files, most often caches, dependency trees, or model weights inside the project directory.

**Datawatch does not stage anything when it refuses.** Nothing is added to the index, so there is nothing to unstage and no partial commit exists.

**How to fix it:**

1. **Narrow the write scope.** Set the session's `read_dirs` and `write_dirs` to the directories the work actually touches, so the commit's files are the ones the session changed.
2. **Move out-of-tree assets out of the project directory.** Keep caches (`.cache`, `.gradle`, `node_modules`, build output) and model weights (`*.gguf`, `*.safetensors`, and similar) in a location outside the project directory, and reference them by absolute path.
3. **Check the project directory.** If it is your home directory, the log also carries a prominent home-directory warning. Point the project directory at the repository for the work instead.

Retry the commit after the change. The guard evaluates each automatic commit against the current working tree.

### Automatic commit refused in a non-project directory

**Symptom:** A session ends without a commit, and the audit log carries a single line saying the automatic commit was refused because the directory is not a project. The refusal is not retried.

**What it means:** Automatic commits are refused for the home directory, a filesystem root, or a directory that has no repository and no project marker. Datawatch will not create or commit into such a directory.

**How to fix it:** Point the session's project directory at the repository or project folder for the work (or initialise a repository there), then start the session again.

### Worker commit fails with "the harness commits after validation"

**Symptom:** A `git commit` run inside a session, or another git operation that updates a ref, fails with a message saying the harness commits after validation.

**What it means:** In the repository of the session's project folder, and in every worktree of it, this is expected. Only the harness commits, and only after the session's validation passes. Other repositories are not restricted. If git is refused in an unrelated repository, the project folder was probably not in a git repository when the session started: the guard then refuses everywhere, and the daemon log has a `commit guard` line saying so. The refusal is enforced by hooks in a harness-owned temporary directory outside the worktree. Those hooks are removed at session end. When the daemon adopts sessions on startup, it also removes leftover ones, but only those it can prove are its own and dead. What is refused, how the repository's own hooks run and what the guard does not stop are listed in [implementation.md](implementation.md) (*Automatic commit staging guard*).

**How to fix it:** Nothing is needed. Leave the changes in the working tree and finish the task; the harness commits after validation. If validation fails, no commit is made, so fix the failure and let the session complete again.

---

## 8. Monitoring

### Health and Readiness (Kubernetes probes)

| Method | How |
|--------|-----|
| **REST API** | `GET /healthz` (liveness), `GET /readyz` (readiness) — both public, no auth |
| **Web UI** | Settings → Monitor tab → Infrastructure card shows bound interfaces |
| **Comm channel** | `stats` command includes session count and uptime |
| **CLI** | `curl http://localhost:8080/healthz` |

```bash
# Liveness probe — returns 200 if the HTTP server is responding
curl http://localhost:8080/healthz
# Response: {"status":"ok"}

# Readiness probe — returns 200 when the daemon is fully operational
curl http://localhost:8080/readyz
# Response: {"status":"ready","active_sessions":3}
# Returns 503 if session store is not loaded or backends are not connected
```

Both endpoints are public (no auth required) and follow the Kubernetes probe convention.

### Legacy health check

```bash
curl http://localhost:8080/api/health
# Response: {"status":"ok","uptime":"1h23m4s","version":"1.1.0"}
```

### Prometheus Metrics

| Method | How |
|--------|-----|
| **REST API** | `GET /metrics` — Prometheus text format, public, no auth |
| **Web UI** | Settings → Monitor tab → all stats cards (CPU, Memory, Disk, GPU, Daemon, RTK) |
| **Comm channel** | `stats` command returns CPU, memory, disk summary |
| **Grafana** | Add Prometheus data source pointing to `http://datawatch-host:8080/metrics` |

```bash
curl http://localhost:8080/metrics
```

Returns Prometheus text format with gauges, counters, and histograms:

| Metric | Type | Description |
|--------|------|-------------|
| `datawatch_sessions_active` | gauge | Active sessions (labels: backend, state) |
| `datawatch_sessions_total` | counter | Total sessions created (labels: backend) |
| `datawatch_cpu_usage_percent` | gauge | CPU usage |
| `datawatch_memory_usage_bytes` | gauge | Memory usage |
| `datawatch_messages_total` | counter | Messages sent/received (labels: channel, direction) |
| `datawatch_uptime_seconds` | gauge | Daemon uptime |

### Daemon info

```bash
curl http://localhost:8080/api/info
# Response: {"hostname":"hal9000","version":"0.1.0","sessions":3,"uptime":"1h23m4s"}
```

### Session list via API

```bash
curl http://localhost:8080/api/sessions | jq '.[] | {id,state,task}'
```

`?view=summary` returns a compact list (long text fields truncated,
only the newest ended sessions kept); `?states=active` and
`?since=<RFC3339|unix>` narrow it further. See
[api/sessions.md](api/sessions.md#compact-session-list-viewsummary).
Each summary row also carries the session's chips — its own `tags`, the
inherited `inherited_tags` and the placement `system_tags` (see
[howto/automata-tags.md](howto/automata-tags.md#placement-tags-the-system-tags))
— which is what lets the PWA draw the placement chips on the session cards
at first load of the Sessions page, without a fetch of each full record.
The placement chip paints from the tag name, so it shows even before the
tag registry has loaded. The summary rows and the legacy session list records
always carry the `system_tags` key, as an empty array (`"system_tags": []`)
when the session holds no placement tag, never as a missing key or null
(pinned for the summary row and the list record by
`internal/server/session_summary_row_empty_system_tags_test.go`). An explicit
empty array removes the placement chip from the Sessions tile. A row or push
that omits the key keeps the chip the page already holds (older servers). A
page reload always agrees with the server. Example query:

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8080/api/sessions?view=summary&states=active" | jq '.[] | {id,state,task}'
```

**Operator review still owed:** the datawatch-app parity drafts for this
family are tracked in this repo, and their filing states differ — the row
shape at first load
([plans/parity-issues/2026-11-08-sessions-system-tags-chips-first-load-parity.md](plans/parity-issues/2026-11-08-sessions-system-tags-chips-first-load-parity.md))
is **filed as datawatch-app issue
#401** (https://github.com/dmz006/datawatch-app/issues/401), the PWA
drawing discipline
([plans/parity-issues/2026-11-08-sessions-tag-chips-drawing-discipline-parity.md](plans/parity-issues/2026-11-08-sessions-tag-chips-drawing-discipline-parity.md))
is **filed as datawatch-app issue
#402** (https://github.com/dmz006/datawatch-app/issues/402), while the
removal half
([plans/parity-issues/2026-11-08-sessions-empty-system-tags-removal-parity.md](plans/parity-issues/2026-11-08-sessions-empty-system-tags-removal-parity.md))
and the settled empty-list contract for every row shape
([plans/parity-issues/2026-11-08-summary-row-empty-system-tags-parity.md](plans/parity-issues/2026-11-08-summary-row-empty-system-tags-parity.md))
remain **drafts, not filed** — the operator opens those two on the app
tracker when ready (a new issue or a follow-up comment on #401/#402, the
operator's call). Since the summary-row change that made `system_tags`
always-present, with an empty array meaning "no placement tags now", one
draft still carries the pre-change wire description: the first-load draft
behind issue #401 still describes the summary-row field as optional (a
session without placement tags "serializes exactly as before", and its
REST surface row still says `omitempty`) — correct that sentence and that
surface row to the settled rule before the operator comments on or
revisits #401. The drawing-discipline draft (issue #402) already states
the settled rule: a row that omits the key keeps the chips already held,
and an explicit empty array removes them. The removal draft was rewritten
to the settled rule in favour of the earlier draft that asserted the
per-shape split (summary rows omitting the key; full records alone sending
`[]`), and the empty-list contract draft restates the settled rule and
records what this work leaves on the app side. What remains on the app
side is one re-statement, not new functionality: the acceptance criteria
of #401 and #402 should be re-stated against the settled rule — chips
present at first draw, an empty `system_tags` on any row shape clears
them, and a key-less row (older server) never adds chips — including the
case of a tile that loses its last placement tag. Nothing on this daemon
is open: no setting and no migration, the behavior is implemented and
pinned, and the CHANGELOG already records it.

### Allowed project roots

A project directory that comes from a request or a stored record is only
used when it lies under an allowed root. This covers a session start (REST,
MCP, chat, the CLI and a PRD task), an Automaton created with an explicit
`project_dir` (and a per-task `project_dir`), the pipeline and quality-gate
test runner's working directory, and the git guard's own path handling. The
rule is always on, with or without an API token.

Allowed roots are:

1. the PRD worktree base, `autonomous.worktree_dir` (default
   `~/.datawatch/prd-worktrees`), the folder the daemon creates PRD worktrees in;
2. the workspace root: `session.workspace_root` when set, otherwise the
   default workspace folder `~/workspace` (the `workspace` folder in the
   daemon user's home directory). Setting `session.workspace_root` replaces
   the default; it does not add to it;
3. every folder listed in `server.allowed_project_roots` (absolute paths, a
   leading `~` is allowed, no filesystem root). Nothing else widens the set.

Sessions, Automata with an explicit `project_dir` and test runs under
`~/workspace` therefore work without any configuration. For repositories that
live elsewhere, set `session.workspace_root` to their parent folder, or list
them in `server.allowed_project_roots`.

`..` segments and symlinks, including a dangling link, are resolved before
the check, so a link inside a root that points outside it is refused, as is a
missing path that a dangling link would create outside the roots. A refused
directory returns an error that names the roots (REST answers 400). A
relative `project_dir` is joined under `session.workspace_root` when that is
set, or under the daemon's working directory when it is not (the default
`~/workspace` folder is an allowed root but not a base for relative paths), and
checked the same way. The daemon's
own `session.default_project_dir` is configuration, not request input, so it
is used as is.

Changes apply live; no restart is needed.

| Key | YAML (`server:` block) | CLI | Web UI (Settings → General → Sessions) | REST | Chat |
|---|---|---|---|---|---|
| `server.allowed_project_roots` | `allowed_project_roots: [/srv/projects, ~/work]` | `datawatch config set server.allowed_project_roots /srv/projects,~/work` | *Extra allowed project roots (comma-separated)* | `PUT /api/config` `{"server.allowed_project_roots": ["/srv/projects", "~/work"]}` | `configure server.allowed_project_roots=/srv/projects,~/work` |

MCP agents can use `config_set` with the same key and a comma-separated value.

### Payload settings for low-bandwidth clients

These `server.*` settings tune the compact session list, the WebSocket
streams and API compression used by phones and other low-bandwidth
clients. Every one is read from the live config, so a change applies
without a restart (WebSocket defaults apply without a reconnect). The
recommended client flow is in
[api/mobile-surface.md](api/mobile-surface.md#low-bandwidth-client-flow).

| Key | Default | Meaning |
|---|---|---|
| `server.session_summary_terminal_limit` | `50` | Ended (complete / failed / killed) sessions kept by `GET /api/sessions?view=summary`, newest first; `0` = no cap. The unfiltered list is never capped. |
| `server.session_summary_text_chars` | `200` | Characters kept of `task`, `prompt_context`, `last_response` and `last_summary_long` in the summary view and in summary `session_state` frames (minimum 20). |
| `server.ws_session_list_default` | `full` | WebSocket session-list mode for clients that send no `hello`: `full` or `delta`. |
| `server.ws_output_scope_default` | `all` | WebSocket terminal-output mode for clients that send no `output` in `hello`: `all` or `subscribed`. Keep `all` while the web app is in use. |
| `server.api_gzip` | `true` | Gzip `/api/*` JSON responses for clients sending `Accept-Encoding: gzip`. |
| `server.api_gzip_min_bytes` | `1024` | Only bodies larger than this are compressed. |

Each key is reachable through all five configuration methods:

| Key | YAML (`server:` block) | CLI | Web UI (Settings → General → Sessions) | REST | Chat |
|---|---|---|---|---|---|
| `server.session_summary_terminal_limit` | `session_summary_terminal_limit: 50` | `datawatch config set server.session_summary_terminal_limit 50` | *Session summary: ended sessions kept (0 = all)* | `PUT /api/config` `{"server.session_summary_terminal_limit": 50}` | `configure server.session_summary_terminal_limit=50` |
| `server.session_summary_text_chars` | `session_summary_text_chars: 200` | `datawatch config set server.session_summary_text_chars 200` | *Session summary: text length (chars)* | `PUT /api/config` `{"server.session_summary_text_chars": 200}` | `configure server.session_summary_text_chars=200` |
| `server.ws_session_list_default` | `ws_session_list_default: full` | `datawatch config set server.ws_session_list_default delta` | *Live session updates (clients without hello)* | `PUT /api/config` `{"server.ws_session_list_default": "delta"}` | `configure server.ws_session_list_default=delta` |
| `server.ws_output_scope_default` | `ws_output_scope_default: all` | `datawatch config set server.ws_output_scope_default subscribed` | *Live terminal output (clients without hello)* | `PUT /api/config` `{"server.ws_output_scope_default": "subscribed"}` | `configure server.ws_output_scope_default=subscribed` |
| `server.api_gzip` | `api_gzip: true` | `datawatch config set server.api_gzip false` | *Compress API responses (gzip)* | `PUT /api/config` `{"server.api_gzip": false}` | `configure server.api_gzip=false` |
| `server.api_gzip_min_bytes` | `api_gzip_min_bytes: 1024` | `datawatch config set server.api_gzip_min_bytes 4096` | *API compression threshold (bytes)* | `PUT /api/config` `{"server.api_gzip_min_bytes": 4096}` | `configure server.api_gzip_min_bytes=4096` |

MCP agents can use `config_set` with the same keys. `GET /api/info`
lists what the daemon supports in its `capabilities` array (for example
`sessions.view_summary`, `alerts.count`, `ws.hello`, and `api.gzip`
while compression is on).

### Session output via API

```bash
curl "http://localhost:8080/api/output?id=a3f2&n=50"
```

### Check log files directly

```bash
# Tail the output log for session a3f2
tail -f ~/.datawatch/logs/myhost-a3f2.log

# Show last 50 lines
tail -n 50 ~/.datawatch/logs/myhost-a3f2.log

# Count sessions in sessions.json
jq 'length' ~/.datawatch/sessions.json

# Show all session states
jq '.[] | {id, state, task}' ~/.datawatch/sessions.json
```

### Secret scan

The daemon counts every pre-push secret scan (the choke point every push
goes through) in memory since daemon start: the scan, each finding, each
shadow-mode report (scan found something, the push still proceeded) and
each enforce-mode refusal (the push was refused, the remote untouched). A
scan that errored internally still counts as a run with zero findings, and
off mode records nothing because it never runs a scan. The counters reset
on daemon restart; the block is omitted from the stats JSON entirely when
the daemon has never scanned.

| Field | Meaning |
|-------|---------|
| `runs` | secret scans that actually executed (shadow or enforce) |
| `findings` | findings across all scans (each finding in each scan) |
| `shadow_reports` | shadow-mode scans that found something and reported it (push proceeded) |
| `refusals` | enforce-mode scans that refused the push |
| `last_run_at` | time of the most recent scan (RFC 3339; zero time when never) |
| `last_refusal_at` | time of the most recent enforce refusal (zero time when never) |

**Where to see it.**

| Surface | How |
|---------|-----|
| **REST (dedicated)** | `GET /api/git/secret-scan/stats` — `{mode, stats: {runs, findings, shadow_reports, refusals, last_run_at, last_refusal_at}}`; `mode` is the effective `git.secret_scan.mode`, and the counters are in-memory since daemon start (reset on restart). Read-only; needs the health read capability from a federation peer |
| **REST** | `GET /api/stats` — `secret_scan` block with the fields above (absent when the daemon never scanned) |
| **MCP** | `secret_scan_stats` for the counters (mirrors the dedicated endpoint, no parameters); `secret_scan_config_get` / `secret_scan_config_set` for the config; the `get_stats` tool, which proxies `GET /api/stats` |
| **Web UI** | N/A — there is no dedicated card; the Monitor tab does not render this block (a Prometheus counter and a PWA card are intentionally not provided in this change) |
| **Comm channel** | N/A — the `stats` command reports its fixed CPU/memory/disk/session summary only and does not include this block |

```bash
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/git/secret-scan/stats
# {"mode":"shadow","stats":{"runs":4,"findings":1,"shadow_reports":1,"refusals":0,
#  "last_run_at":"2026-11-01T10:12:05Z","last_refusal_at":"0001-01-01T00:00:00Z"}}

curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/stats | \
  jq '.secret_scan'
# {"runs":4,"findings":1,"shadow_reports":1,"refusals":0,
#  "last_run_at":"2026-11-01T10:12:05Z","last_refusal_at":"0001-01-01T00:00:00Z"}
```

---

## 9. Log Levels

```bash
# Info logging (default) — startup, session state changes, errors
datawatch start

# Debug logging (verbose) — all Signal messages, JSON-RPC traffic, monitor events
datawatch start --verbose
```

When running as a systemd service, adjust the service override to add `--verbose`:

```bash
systemctl --user edit datawatch
```

Add:
```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/datawatch start --verbose --config ~/.datawatch/config.yaml
```

Then:
```bash
systemctl --user daemon-reload
systemctl --user restart datawatch
journalctl --user -u datawatch -f
```

---

## Audit & Access Logging

Two append-only JSON-lines logs under `data_dir`:

- **`audit.log`** — operator action log: session/config/etc. state
  changes (`start`, `kill`, `send_input`, `configure`, `rollback`,
  `schedule`, ...). Query: `GET /api/audit` or the `audit_query` MCP
  tool.
- **`access.log`** — every HTTP request/response, auth failure, and
  WebSocket connect/disconnect, from all of CLI, REST, and MCP (all
  three are HTTP clients against the same `/api/*` surface behind one
  auth middleware, so this one log covers all three). Query:
  `GET /api/audit/access` or the `audit_access_query` MCP tool, both
  taking `actor`, `action`, `since`, `until`, `limit`.

Neither log ever records the `Authorization` header or a token/nonce
value — only request metadata (method, path, status, remote IP, user
agent) and the resolved principal (`admin`, `session-scoped`,
`peer:<name>`, `proxy:<name>`, `observer-peer:<name>`, or
`unauthenticated`).

**Retention**: `audit.retention_days` (default 30; negative = never
prune) applies to both logs, pruned at daemon startup and every 24h.

**SIEM forwarding**: set `audit.cef_mirror_enabled: true` to
additionally write a CEF-formatted line (`audit.log.cef`,
`access.log.cef`) alongside every entry — point your Splunk/QRadar/
ArcSight/Sentinel forwarder at the `.cef` file. The JSON-lines file
stays the one the daemon's own REST/MCP query surface reads.

**Metrics**: `datawatch_access_log_events_total{action,principal_kind}`
(Prometheus, `/metrics`) and `access_log_events_total`/
`access_log_auth_failures_total` on `GET /api/stats` (in-process
counts, reset on restart — the Prometheus counter is the durable one).

Example — find every successful connection and auth failure from a new
IP in the last day:
```bash
curl -s "$DATAWATCH_API_URL/api/audit/access?action=http_access&since=$(date -u -d '1 day ago' +%Y-%m-%dT%H:%M:%SZ)" \
  -H "Authorization: Bearer $DATAWATCH_TOKEN" | jq -r '.entries[].details.remote_ip' | sort -u
curl -s "$DATAWATCH_API_URL/api/audit/access?action=auth_failure" \
  -H "Authorization: Bearer $DATAWATCH_TOKEN" | jq '.entries'
```

**Cross-hop attribution (federation)**: when a request to this daemon
was forwarded by another datawatch daemon acting as a federation peer
— LLM delegation (`ProxyRouter`), `/api/proxy/{name}/...`, or
`/remote/{name}/...` — a `peer:<name>` entry only tells you which peer
presented the request, not who behind that peer actually initiated it.
If the forwarding daemon sent a verified `X-Datawatch-Hop-Chain`
header, the entry also carries `details.origin_actor` (who initiated
it, e.g. `admin` or `session-scoped`, on the forwarding daemon) and the
full `details.hop_chain` (every daemon the request passed through).
The chain is HMAC-signed per hop using each pair of daemons' existing
shared peer bearer token — not new asymmetric keys — and verified
hop-by-hop: each daemon checks only the link signed with the token it
directly shares with its sender, not the whole chain back to the
origin. A chain that fails verification is dropped (never trusted,
never rejected) and logged as `details.hop_chain_invalid: true`; a
peer running an older version that doesn't send a chain at all just
gets the plain `peer:<name>` attribution, same as before this existed.
```bash
curl -s "$DATAWATCH_API_URL/api/audit/access?action=http_access" \
  -H "Authorization: Bearer $DATAWATCH_TOKEN" \
  | jq '.entries[] | select(.details.origin_actor != null) | {actor, origin_actor: .details.origin_actor, hop_chain: .details.hop_chain}'
```

---

## 7. Network Security

### Listener Overview

datawatch exposes multiple network services. Each should be configured for the deployment environment.

| Service | Default Bind | Default Port | Auth | TLS | Purpose |
|---------|--------------|--------------|------|-----|---------|
| HTTP/PWA | `0.0.0.0` | 8080 | Optional token | Optional | Web UI, REST API, WebSocket |
| MCP SSE | `127.0.0.1` | 8081 | Optional token | Optional | AI agent tool server |
| DNS Channel | `:53` | 53 | HMAC-SHA256 | N/A (DNS) | Covert command channel |
| GitHub Webhook | `127.0.0.1` | 9001 | HMAC-SHA256 | No | GitHub event receiver |
| Generic Webhook | `127.0.0.1` | 9002 | Optional token | No | HTTP POST task receiver |
| Twilio Webhook | `127.0.0.1` | 9003 | None built-in | No | SMS receiver |
| Per-session MCP | `127.0.0.1` | Random | None | No | Internal claude-code channels |

### Recommended: Localhost + Reverse Proxy

For production deployments, bind all services to `127.0.0.1` and use a reverse proxy (nginx, caddy, Tailscale) for external access:

```yaml
server:
  host: "127.0.0.1"    # PWA only via reverse proxy or Tailscale
  port: 8080
  token: "strong-random-token-here"

mcp:
  sse_host: "127.0.0.1"  # AI agents on same machine
  sse_port: 8081
  token: "mcp-auth-token"
  # Required when remote MCP clients reach SSE through the proxy:
  # (example value only; your real proxy URL lives in your operator config
  # and is not committed to this repository)
  public_url: "https://proxy-host.example.net:8081"
```

The MCP SSE transport tells each client where to POST messages (the
`endpoint` event). By default that URL is built from the bind address, so
a server bound to `127.0.0.1` behind a proxy would point remote clients at
their own localhost. Set `mcp.public_url` to the URL clients actually use
to reach the proxy (for example the `tailscale serve --https=8081` URL) and
the server advertises that instead. Changing it requires a daemon restart.

The value is empty, or an absolute `http` or `https` URL with a host and no
user-info, query or fragment; surrounding whitespace and trailing slashes are
ignored. An invalid value is rejected with a 400 by the REST API (and so by the
CLI, MCP `config_set` and chat), and an invalid value in a hand-edited YAML
file is ignored with a warning at SSE start, so the bind address is advertised.

| Access method | How to set `mcp.public_url` |
|---|---|
| YAML | `mcp.public_url: "https://proxy-host.example.net:8081"` in `~/.datawatch/config.yaml` |
| CLI | `datawatch config set mcp.public_url https://proxy-host.example.net:8081` |
| Web UI | Settings → Comms → MCP Server → "SSE public URL (reverse proxy)" |
| REST API | `PUT /api/config` with `{"mcp.public_url": "https://proxy-host.example.net:8081"}`; read it from `GET /api/config` (`mcp.public_url`). MCP `config_set` uses the same path. |
| Comm channel | `configure mcp.public_url=https://proxy-host.example.net:8081` |

### Unauthenticated listener startup warning

At every start, the daemon checks every listener it is about to serve and
logs one warning line per listener that is **enabled, not token-protected,
and bound to a non-loopback address**. Covered listeners and their tokens:

| Listener | Token / secret that silences the warning |
|---|---|
| `rest` (Web UI + REST API, `server.host:server.port`) | `server.token` |
| `rest_tls` (`server.host:<TLS port>` when `server.tls_enabled`) | `server.ttls` |
| `mcp_sse` (`mcp.sse_host:mcp.sse_port`) | `mcp.token` (or `server.token` when `mcp.token` is empty) |
| `proxy_sandbox` (`server.proxy_sandbox_port`) | `server.token` (same gate as `rest`); warns when the port is set, the address is non-loopback, and `server.token` is empty |
| `webhook` | `webhook.token` |
| `github_webhook` | `github_webhook.secret` |

The `twilio_webhook` listener has no built-in authentication, so the daemon
never warns for it.

**Preferred fixes — protect or un-expose the listener:**

- Set the listener's token (`server.token`, `server.ttls`, `mcp.token`,
  `webhook.token`, `github_webhook.secret`).
- Bind the listener to loopback (`server.host: "127.0.0.1"`,
  `mcp.sse_host: "127.0.0.1"`) and expose it through a reverse proxy, as
  in the Recommended deployment above. A listener bound only to
  `127.0.0.1` (or `::1` / `localhost`) never produces the warning, with or
  without a token.

**Or acknowledge it** — if exposing the listener open is deliberate (for
example an air-gapped LAN dashboard), set
`server.acknowledge_unauthenticated: true`. That silences the warning and
sets the `acknowledged` flag on the matching entries of the `/api/health`
`listeners` array and the `listener_*` diagnose checks. It does **not**
change the bind address, the token, or the warning condition itself: with
it set, an exposed, unauthenticated listener is still exposed — the flag
only records that you reviewed it. Default is `false`.

| Access method | How to set `server.acknowledge_unauthenticated` |
|---|---|
| YAML | `server.acknowledge_unauthenticated: true` in `~/.datawatch/config.yaml` |
| CLI | `datawatch config set server.acknowledge_unauthenticated true` |
| Web UI | Settings → General → Web Server → “Acknowledge unauthenticated listeners” |
| REST API | `PUT /api/config` with `{"server.acknowledge_unauthenticated": true}`; read it back from `GET /api/config` (`server.acknowledge_unauthenticated`) |
| Comm channel | `configure server.acknowledge_unauthenticated=true` |

The per-listener posture is inspectable without logging in: `GET
/api/health` (no auth) returns a `listeners` array of
`{name, enabled, auth_required, loopback, acknowledged}` — posture only,
never bind addresses or token values — and `GET /api/diagnose` (auth
required) carries one informational `listener_<name>` check per listener
with detail `address=… enabled=… auth_required=… loopback=…
acknowledged=… exposed=…`.

### DNS Channel (Public-Facing)

The DNS service is designed to be the **only publicly exposed** listener. All other services should be bound to localhost or behind a VPN.

**Security features:**
- **HMAC-SHA256 authentication** — every query must include a valid signature
- **Nonce replay protection** — bounded store (10K entries, 5-minute TTL)
- **Per-IP rate limiting** — default 30 queries/IP/minute (configurable)
- **Uniform REFUSED response** — invalid auth, wrong domain, non-TXT queries, and rate-exceeded all return identical `REFUSED` responses (no information leakage)
- **No recursion** — the server does not resolve queries for other domains

**Recommended DNS deployment:**

```yaml
dns_channel:
  enabled: true
  mode: server
  domain: ctl.example.com
  listen: "0.0.0.0:53"       # public-facing
  secret: "$(openssl rand -hex 32)"  # 64-char random secret
  rate_limit: 30              # per-IP per-minute
  max_response_size: 512
```

**Firewall rules (iptables example):**

```bash
# Allow DNS on port 53 (UDP + TCP)
iptables -A INPUT -p udp --dport 53 -j ACCEPT
iptables -A INPUT -p tcp --dport 53 -j ACCEPT

# Block all other datawatch ports from external access
iptables -A INPUT -p tcp --dport 8080 -s 127.0.0.0/8 -j ACCEPT
iptables -A INPUT -p tcp --dport 8080 -j DROP
iptables -A INPUT -p tcp --dport 8081 -s 127.0.0.0/8 -j ACCEPT
iptables -A INPUT -p tcp --dport 8081 -j DROP
```

**With Tailscale (recommended):**

```bash
# Bind HTTP to Tailscale interface only
server:
  host: "100.x.y.z"   # Your Tailscale IP
  port: 8080
  token: "your-token"

# DNS on public interface
dns_channel:
  listen: "0.0.0.0:53"
```

### Webhook Security

Webhooks default to `127.0.0.1` and require a reverse proxy or tunnel for external access:

```yaml
# GitHub: always set a webhook secret
github_webhook:
  addr: "127.0.0.1:9001"
  secret: "github-webhook-secret"

# Generic webhook: set a bearer token
webhook:
  addr: "127.0.0.1:9002"
  token: "webhook-bearer-token"

# Twilio: use behind a reverse proxy with IP allowlisting
twilio:
  webhook_addr: "127.0.0.1:9003"
```

For external access, use a reverse proxy or `ngrok`/`cloudflared` tunnel.

### PWA Install (Add to Home Screen)

> **Full PWA setup guide:** See [pwa-setup.md](pwa-setup.md) for complete instructions including TLS configuration, CA certificate installation, and standalone mode checklist.

Datawatch is a Progressive Web App. When installed to your home screen, it runs in
standalone mode (no browser address bar, full-screen app experience).

**Requirements for standalone mode:**
- **HTTPS** — Chrome requires HTTPS for service worker registration (except localhost).
  Without a service worker, "Add to Home Screen" creates a browser shortcut, not a standalone app.
- **PNG icons** — Chrome Android requires PNG icons (192x192 and 512x512) in the manifest.
  SVG-only manifests may fall back to browser mode.

**To enable standalone PWA on your network:**

1. Enable TLS in datawatch:
   ```yaml
   server:
     tls: true
     tls_auto_generate: true
   ```
2. Navigate to `https://your-host:8080` on your phone
3. Accept the self-signed certificate warning
4. Tap the browser menu (three dots) → "Add to Home Screen" or "Install app"
5. The app will launch in standalone mode (no address bar)

**If using Tailscale:** Access via `https://your-host.your-tailnet.example.net:8080` —
Tailscale provides valid HTTPS certificates automatically.

**Tab navigation in standalone mode:** Use the bottom navigation bar built into
datawatch (Sessions, New, Alerts, Settings) — the browser tab bar is hidden.

---

### Chrome Push Notifications (Android / HTTP)

Chrome on Android blocks notification permissions on non-HTTPS sites. If you see
"Notifications blocked" when trying to enable push notifications, use one of these fixes:

**Option A: Enable TLS in datawatch (recommended)**
```yaml
server:
  tls: true
  tls_auto_generate: true  # auto-generates self-signed cert
```
Or via comm channel: `configure server.tls=true`

Access via `https://your-host:8080` and accept the certificate warning once.

**Option B: Tailscale HTTPS**

If using Tailscale, access via the auto-HTTPS URL:
```
https://your-host.your-tailnet.example.net:8080
```
Tailscale provides valid certs automatically.

**Option C: Install CA certificate on your device**

When using self-signed TLS (`tls_auto_generate: true`), install the CA cert so your browser trusts it. In the web UI: Settings > Comms > Web Server > **Download CA Certificate (.crt)**. Or visit: `https://your-host:8443/api/cert?format=der`

**Android:**
1. Download the .crt file from the link above
2. Settings → Security & privacy → More security & privacy → Encryption & credentials → Install a certificate → CA certificate
3. Select the downloaded file, confirm install

**iPhone/iPad:**
1. Download the .pem file (use the "PEM format" link or `https://your-host:8443/api/cert`)
2. Settings → General → VPN & Device Management → tap the downloaded profile → Install
3. Settings → General → About → Certificate Trust Settings → enable full trust for the datawatch certificate

**Option D: Chrome flag override (quick workaround, no TLS needed)**

1. On Android Chrome, navigate to `chrome://flags`
2. Search for **Insecure origins treated as secure**
3. Add your datawatch URL: `http://your-host.example.com:8080`
4. Set to **Enabled**, relaunch Chrome
5. Navigate back to datawatch — notification permission prompt will now appear

> **Note:** Options A–C also enable service worker registration for PWA install-to-homescreen.

### Service worker on a self-signed certificate

When you browse the PWA with the self-signed certificate (`server.tls_auto_generate: true`) and accept the certificate warning, the browser rejects service worker registration because the origin's TLS is not trusted. That is expected, not a failure: the browser console shows one info line beginning "Service worker is off on this origin" (a quiet `console.info`, at most once per page load — not an error). The app works normally; only the offline cache, push and install-to-home-screen are unavailable on that origin.

To enable the service worker, use a certificate the browser trusts:

- **Install the daemon's CA certificate** into the OS/browser trust store —
  Settings > Comms > Web Server > **Download CA Certificate**, or
  `https://your-host:8443/api/cert?format=der` (the per-device install steps
  above, *Option C: Install CA certificate on your device*). Or
- **Use the native ACME / Let's Encrypt path** already documented in
  [Native ACME / Let's Encrypt](#native-acme--lets-encrypt-bl397) below. Or
- **Browse via `https://localhost:8443`** — the browser trusts localhost,
  so the service worker registers there without extra steps.

Then hard-reload the page (or run `forcePWAUpdate()` in the browser console)
and the service worker registers normally.

### PWA updates on a datawatch release

An installed PWA picks up a new datawatch release without manual cache
clearing:

- The service worker is registered at **`/sw.js?v=<release>`** — a distinct
  worker URL per release — and its cache name is derived from the same
  version, so each release owns its own cache. The page registers the
  versioned URL at once, from the release number stamped into its own HTML,
  and never the bare URL while any release number is known; an unchanged
  release therefore installs no new worker.
- When a new release is installed, the new worker activates, purges the
  older caches and takes over the open tabs: the page reloads **at most once
  per upgrade**, and only when you are not mid-thing (typing in an input,
  the terminal focused, an unsent draft, or still active within the last 30
  seconds).
- If you are mid-thing the reload is deferred: an "Update available — tap to
  reload" banner appears at the bottom of the page, only when the release
  the page was loaded with differs from the release the daemon reports, and
  reloads as soon as you go idle (once per browser tab session). Tap the
  banner's **Reload** button to apply it immediately.
- The manual escape hatch for a stuck cache is still `forcePWAUpdate()` in
  the browser console (unregisters the service worker, drops its caches and
  reloads with bypass).
- On origins where the service worker cannot register (for example a
  self-signed certificate the browser does not trust — see the section
  above), the PWA behaves as a plain web app and a normal reload is
  enough.

---

### Prompt and Input Logging

**Important:** Session prompts and user inputs are logged in alert messages, session tracking files, and communication channel notifications. This means any text typed into a session prompt — including responses to AI tool-approval dialogs — is visible in:

- Alert history (`datawatch alerts`)
- Communication channel messages (Signal, Telegram, etc.)
- Session tracking folder (`conversation.md`, `timeline.md`)
- Web UI alert panel

**Never type passwords, API keys, or secrets directly into AI session prompts.** Instead:
- Use environment variables (`export MY_API_KEY=...`)
- Use secrets managers or credential stores
- Configure credentials in config files (encrypted with `--secure`)
- Use `.env` files that are gitignored

This is good security practice for AI coding in general — AI assistants may log, transmit, or include prompt text in API calls.

### TLS Configuration

Both the HTTP server and MCP SSE server support TLS:

```yaml
server:
  tls: true
  tls_cert: "/path/to/cert.pem"    # omit for auto-generated self-signed
  tls_key: "/path/to/key.pem"

mcp:
  tls_enabled: true
  tls_cert: "/path/to/cert.pem"
  tls_key: "/path/to/key.pem"
```

When `tls_auto_generate` is true (default), self-signed certificates are generated in `{data_dir}/tls/` if no cert/key paths are provided.

### Native ACME / Let's Encrypt (BL397)

For a public deployment with a real hostname, datawatch can obtain and
auto-renew a browser-trusted certificate itself — no external tool
(Caddy, certbot) and no DNS management. The daemon performs the full
ACME HTTP-01 handshake, writes the issued cert alongside the existing
`{data_dir}/tls/` auto-cert location, and renews automatically.

```yaml
acme:
  enabled: true
  endpoint: staging              # staging (default, untrusted certs,
                                  # safe to test against) | production
  domains:
    - datawatch.example.com      # one or more names on ONE cert
  method: http01                 # http01 (no DNS management) | dns01
                                  # (wildcard support, needs a provider token)
  renewal_days: 30               # renew when <= N days of life remain
  retry:
    interval_minutes: 30
    max_consecutive_failures: 5
  apply:
    update_mcp_cert: true        # also point mcp.tls_cert/tls_key at it
    hot_swap: false              # true = most renewals apply with zero
                                  # downtime (see "Cert apply" below)
```

**What `http01` requires**: one A/AAAA record for each domain pointing
at this host, and **inbound TCP/80 reachable from the public internet**
— Let's Encrypt's validator connects to port 80 specifically, which is
not the same as `server.port` (default `8080`; the existing dual-port
model only *redirects* 8080→8443, it doesn't bind port 80). To actually
satisfy HTTP-01 you need either:
- `server.port: 80` directly (root, or `setcap cap_net_bind_service=+ep`
  on the binary if running as an unprivileged user), or
- an external port-forward from 80 to whatever `server.port` is.

**What `dns01` requires** (no port 80 needed — use this for wildcards,
or when port 80 genuinely can't be opened): a zone-scoped DNS provider
API token. Only Cloudflare is wired in this build:

```yaml
acme:
  method: dns01
  dns01:
    provider: cloudflare
    token_secret: "${secret:cf-zone-edit-token}"  # Zone > DNS > Edit on
                                                     # ONE zone — never the
                                                     # account-global key
    zone_id: "..."                                  # reference only
```

Store the token via the secrets manager (`datawatch secret set
cf-zone-edit-token <token>` or the PWA Secrets card) — `token_secret` is
a `${secret:name}` reference, same convention as every other credential
in this codebase. The resolved token is held only in memory; `config.yaml`
always keeps the unresolved reference, even across renewals.

**Workflow**: start with `endpoint: staging` (Let's Encrypt's staging
directory — generous rate limits, but the cert itself isn't browser
trusted) to verify the whole flow works, then flip to
`endpoint: production` for a real cert. Each endpoint is tracked as a
**separate ACME account registration** — switching endpoints re-registers
automatically (same underlying account key, new registration), so no
manual account reset is needed. Note that flipping `endpoint` alone
doesn't force a new order — the existing cert isn't due for renewal yet —
run `datawatch acme renew` explicitly after the flip.

**Cert apply**: by default, applying a new/renewed cert writes the PEM,
updates `server.tls_cert`/`tls_key` (and MCP's, if `apply.update_mcp_cert`),
and restarts the daemon — one short window per issue/renewal (roughly
every 90 days). Set `apply.hot_swap: true` to apply with **zero
downtime** instead: the TLS listener reloads the cert from disk on its
next handshake when the file's mtime changes, no restart. The one
exception is the very first switch to ACME (or the first-ever issue),
where the cert *path* itself is changing — a running listener can't
hot-reload a path it was never watching, so that one restart still
happens regardless of `hot_swap`.

**Other surfaces**: `GET/POST /api/acme/{status,renew,verify}`; MCP tools
`acme_status`/`acme_renew`/`acme_issuer_log`; CLI
`datawatch acme status|renew|verify`; comm verb
`!acme status|renew|verify`; PWA Settings → Web Server card's
certificate-source selector (Self-signed | Custom | Let's Encrypt), with
a validation-method picker when Let's Encrypt is selected.

Full design, the operator-interview decision log, and the real bugs
found during live verification: `docs/plans/historical-plans/2026-10-06-bl397-native-acme-letsencrypt.md`.

### APNs Push Notifications (BL397 Phase 4 / BL335)

The daemon can send push notifications directly to registered iOS
devices via Apple's APNs provider API — closing the gap where device
registration (`POST /api/devices/register`, `kind: apns`) worked but
nothing ever actually sent a push.

```yaml
push:
  apns:
    enabled: true
    key_id: "ABC1234567"        # from the Apple Developer portal
    team_id: "TEAM123456"
    bundle_id: "com.example.YourApp"
    key_secret: "${secret:apns-auth-key}"  # the .p8 key's PEM contents
    # key_path: "/path/to/AuthKey_ABC1234567.p8"  # alternative to key_secret
    sandbox: false               # true for TestFlight / development builds
```

Either `key_secret` (a `${secret:name}` reference holding the raw `.p8`
PEM — the Auth Key is a long-lived credential, treat it the same as any
other secret) or `key_path` (a file on disk) works; `key_secret` takes
precedence if both are set.

**Dispatch**: every new alert automatically fans out to every registered
`kind: apns` device — same trigger point the existing FCM/UnifiedPush
path uses. A device that returns Apple's `410 Unregistered` (app
uninstalled, token rotated) is automatically pruned from the registry.

**Test send**: `POST /api/push/apns/test` (optional `{"device_id":
"..."}` to target one device, omit for all) or
`datawatch push apns-test [--device-id <id>]` — useful for verifying the
key/config is correct without waiting for a real alert.

**Sandbox vs. production**: each device's own `apns_environment`
(`"production"` or `"development"`, sent by the app at
`POST /api/devices/register` and refreshed on every re-registration —
GH#183) decides which host that device's pushes go to:
`api.sandbox.push.apple.com` for `"development"` (TestFlight and Xcode
debug builds), `api.push.apple.com` for `"production"` (App Store
builds). This is per-device because a daemon can have both kinds of
builds registered at once. `push.apns.sandbox: true` only sets the
fallback used for a device that never sent `apns_environment` at all
(devices registered before this field existed) — it is not a daemon-wide
switch once devices report their own environment.

### Encryption at Rest

When `--secure` mode is enabled, the config file and the stores listed in
[encryption.md](encryption.md) are encrypted with XChaCha20-Poly1305; the rest of
the data directory is not (that page has the plain-today list, the items that
cannot be encrypted, and the open items for the operator).
Set `DATAWATCH_SECURE_PASSWORD` as an environment variable for automatic restarts.
Back up `config.yaml`: it holds the salt, and there is no password-change or
key-rotation command.

### Interface Configuration Summary

Every listener's bind address is fully configurable:

| Config Key | Field | Controls |
|------------|-------|----------|
| `server.host` | HTTP/PWA bind interface | `0.0.0.0` / `127.0.0.1` / specific IP |
| `server.port` | HTTP/PWA port | Any port number |
| `mcp.sse_host` | MCP SSE bind interface | `0.0.0.0` / `127.0.0.1` / specific IP |
| `mcp.sse_port` | MCP SSE port | Any port number |
| `mcp.public_url` | URL advertised to MCP SSE clients | Reverse-proxy URL, or empty for the bind address |
| `dns_channel.listen` | DNS bind address | `host:port` format |
| `github_webhook.addr` | GitHub webhook bind | `host:port` format |
| `webhook.addr` | Generic webhook bind | `host:port` format |
| `twilio.webhook_addr` | Twilio webhook bind | `host:port` format |

### Generic Webhook Image Attachments

`POST /task` on the generic webhook listener (`webhook.addr`, default
`127.0.0.1:9002`) accepts an optional `image_url` field. A
`data:<mime>;base64,...` value always works. A plain local file path is
**disabled by default** — set `webhook.image_dir` to the one directory
you want this feature allowed to read from:

```yaml
webhook:
  image_dir: "~/datawatch-webhook-images"
```

Only paths resolving inside that directory are accepted; anything else
(including `../` traversal attempts) is rejected. Before this existed,
`image_url` accepted **any** path the daemon process could read, with no
restriction at all — and this listener's bearer token is itself optional
(`webhook.token` unset means no auth), so any caller able to reach the
listener could read any file. If you were relying on local-path image
attachments before upgrading, set `webhook.image_dir` to get the feature
back, scoped.

### Outbound Mobile Push Endpoint Validation

`POST /api/push/register` lets a mobile client register an endpoint the
daemon delivers push notifications to. By default the daemon:

- Always refuses loopback, link-local, and cloud-metadata addresses — no
  configuration can allow these.
- Requires `https://` for the registered endpoint.
- Allows private-range addresses (RFC1918, Tailscale CGNAT `100.64.0.0/10`,
  IPv6 ULA) — this is deliberate, since that's where most self-hosted push
  distributors (ntfy, Gotify) actually run.

If your self-hosted push distributor runs over plain `http://` on your
LAN (common for a local ntfy instance with no TLS in front of it), set:

```yaml
push:
  allow_insecure_endpoints: true
```

If you want to additionally lock the daemon down so it can *only* push to
public internet addresses (e.g. a hosted ntfy/UnifiedPush provider, never
anything on your own network), set:

```yaml
push:
  block_private_endpoints: true
```

Both default `false`. If push notifications stop arriving after an
upgrade and you run a self-hosted distributor, check these two settings
first before anything else — see `internal/server/push_ssrf.go`'s header
comment for the full design rationale if you need to dig further.

### Remote PWA Proxy Sandbox Origin

Viewing a federation peer's own PWA (the "PWA" link next to a server in
Settings → Servers, or `GET /remote/{name}/`) is served from a **second
listener**, bound to `server.proxy_sandbox_port` (default `8444`) on the
same host and TLS cert as the main server — a genuinely separate browser
origin from your own dashboard, not just a different path. This exists
because the PWA authenticates every API call with a token read from
`localStorage`, not a cookie: without origin separation, a malicious or
compromised peer's proxied JS could read that token directly out of
`localStorage` and act with your full daemon privileges. A different
origin has its own, naturally separate `localStorage`, so there is
nothing for proxied content to steal regardless of what its JS does.

`GET /remote/{name}/` on the **main** origin now only 301-redirects to
the sandbox origin (old bookmarks/links still work); it never serves
proxied content itself. If `server.proxy_sandbox_port` is `0` or
negative, the sandbox listener is disabled and viewing a remote peer's
PWA becomes unavailable — it does **not** fall back to the old,
same-origin behavior. If a firewall or port conflict prevents the
sandbox port from binding, the daemon logs a warning and starts
normally otherwise; check the startup log for `proxy sandbox listener`
if the "PWA" link stops working after an upgrade.

The sandbox origin's own CSP names your main dashboard's origin in
`frame-ancestors` (computed per-request from whatever hostname you used
to reach it, so it works the same over localhost, a LAN IP, or a
Tailscale name) rather than `'self'` — it is only ever meant to be
embedded by your own daemon, never anyone else. See
`docs/plans/historical-plans/2026-10-03-bl394-security-findings-review.md` §6 for the
full design writeup, including why this needed a second origin rather
than CSP or iframe sandboxing alone.

**Embedded viewer:** the "PWA" link opens the peer's dashboard inline
(a modal, with an "↗ New tab" link and an expand toggle, for the cases
where you want a full separate window instead) rather than only
switching tabs. The embedded dashboard authenticates its own API calls
with a short-lived (1 hour), single-peer-scoped token — minted only
after your own login already succeeded, valid for nothing except
proxying to that one peer, and never the real admin token, so a
compromised peer's JS reading it out of the sandbox origin's storage
can't reach anything beyond that one peer for longer than an hour. One
small, known, cosmetic gap: the embedded view's own staleness check
(`/api/health`) always 401s, since that endpoint is intentionally
unauthenticated on the main origin but the proxy path requires auth for
its whole surface — harmless, just means that one version-mismatch
reload guard doesn't fire for a proxied view. See
`docs/plans/historical-plans/2026-10-03-bl394-security-findings-review.md` §6a for the
full writeup, including four more bugs (a missing CSP `frame-src`, the
token-passing gaps above, and a pre-existing `Accept-Encoding` bug that
silently corrupted every proxied script) found only by actually driving
a real browser against this feature.

### OWASP ZAP workflow and GitHub API throttling

The `owasp-zap` workflow runs after the Release workflow completes and scans
the daemon's PWA and API surfaces with OWASP ZAP. Its last step, **Attach
ZAP reports to GitHub release**, uploads the baseline and API-scan HTML
reports to the GitHub release page for the tag being released. That step only
runs for a real release tag — branch refs are normalized away and ignored, so
a main-branch run never passes a tag name to the upload.

The attach step uses the installation's GitHub token, and GitHub can throttle
that token at times — it answers that the installation token has been
throttled, rather than serving the upload. When that happens the step retries
a bounded number of times with a growing wait (30s, 60s, 120s, 240s, never
sleeping less than until the reported reset), retrying only when the response
indicates throttling. If the token is still throttled after all attempts, the
step logs a warning and the run stays green — the **scan result is what
counts**, and the reports remain available from the run's `owasp-zap-reports`
artifact, which GitHub retains for 90 days. An attach failure unrelated to
throttling still fails the run, and a scan finding above the accepted
thresholds still fails the run; only the release attach is tolerated.

To attach the reports yourself, download the `owasp-zap-reports` run artifact
and re-upload with:

```bash
gh release upload <release-tag> report_pwa-baseline.html report_api-scan.html --clobber
```

or simply re-run the workflow later, once GitHub has lifted the throttling
on the installation token — the attach step will then complete normally.

### Trivy install in the CI workflows

The "Install Trivy" step that feeds the container scans (release,
containers, image-refresh) used to be an inline
`curl -sfL …/trivy/main/contrib/install.sh | sh`. A bad fetch can finish
the step without an error, leaving the worker with no Trivy: a blocking
scan step then fails with `trivy: command not found`, and a non-blocking
one (trailing `|| true`) silently skips the scan. That shape was found in
a 2026-11-09 release run.

The hardened installer is `scripts/ci-install-trivy.sh <tag> <install-dir>`:

- pulls the install script **for the pinned version tag**, off
  `aquasecurity/trivy/<tag>/contrib/install.sh` — never off the moving
  `main` branch;
- downloads it into a temp file first and runs `sh` over that file — no
  pipe-to-shell — then cleans the file up;
- retries the download 5 times, 10 s apart, on any error, with a 20 s
  connect and a 120 s total timeout;
- on a persistent failure, exits non-zero with curl's status and names the
  failing URL on stderr (for example `error: failed to download Trivy
  install script (curl exit status 22): <url>`) and leaves the install
  directory empty — the step fails loudly instead of the pipeline
  discovering the gap at scan time, or never.

Coverage: `bash scripts/tests/ci-install-trivy_test.sh` (fake curl; success,
persistent-failure and usage-error paths).

**Staging-scan failures (agent-base).** When the image-refresh blocking scan of the agent-base staging image fails, fix it on `main` in `docker/dockerfiles/Dockerfile.agent-base`, `security/accepted-risks.yml` (then `python3 scripts/gen_trivyignore.py`) and `docs/security-review.md`; the next daily run picks it up with no release. Operator review: confirm the next run promotes agent-base and renew or remove untraced entries at their 30-day cap. See [howto/container-image-refresh.md](howto/container-image-refresh.md#staging-scan-failures-on-agent-base).

**Single pin.** The Trivy version lives only in `scripts/trivy-version.txt`
(one `vX.Y.Z` tag, currently `v0.73.0`). The eight "Install Trivy" steps in
`release.yaml` (2), `containers.yaml` (2) and `image-refresh.yaml` (4) run
`bash scripts/ci-install-trivy.sh "$(cat scripts/trivy-version.txt)" /usr/local/bin`;
no workflow holds a `TRIVY_VERSION:` value or a literal tag. To bump Trivy,
edit that one file. The tag is `v0.73.0`, the newer of the two values the
workflows used to carry (the container build had `v0.70.0`): the three
workflows scan the same shipped images, so they now share one scanner version.
The vulnerability database is refreshed on every run regardless of the pin;
a new Trivy release can change scan results and turn a blocking release job
red, which is why a bump is a deliberate edit.

**Helm in the kind smoke workflow.** `kind-smoke.yaml` no longer pipes the
moving `get-helm-3` script into `bash`. It runs
`sudo bash scripts/ci-install-helm.sh "$(cat scripts/helm-version.txt)" /usr/local/bin`.
The Helm tag is pinned in `scripts/helm-version.txt` (currently `v3.17.3`); the
script downloads that release archive from `get.helm.sh` to a temp file (5
retries, 10 s apart, 20 s connect and 120 s total timeouts), unpacks only
`linux-amd64/helm`, and on a persistent failure exits non-zero naming curl's
status and the URL. Coverage: `bash scripts/tests/ci-install-helm_test.sh`. The
Helm pin is separate from the Trivy pin and `check-trivy-version-single.sh` does
not cover it; the archive checksum is not verified.

`bash scripts/check-trivy-version-single.sh` enforces this (bad or missing
version file, a literal pin in a workflow, an installer caller that never reads
the file); its coverage is
`bash scripts/tests/check-trivy-version-single_test.sh`.

The guard runs in `make lint` and `ci.yaml`. Full write-up in
[howto/container-image-refresh.md](howto/container-image-refresh.md)
(§ "How CI installs Trivy").

### Code scanning upload in the Release workflow

In `.github/workflows/release.yaml` three jobs upload a SARIF report to GitHub
Code Scanning: `gosec baseline-diff` (category `gosec`) and the `build-base`
and `build-agents` image jobs (Trivy reports, one per image). Each upload is a
courtesy copy of a result a scan step has already judged; none is a release
gate.

- **Up to four attempts.** Each upload is tried up to four times, waiting 60,
  180 and 300 seconds between attempts, which covers GitHub's rate-limit
  answer. The upload action does not report why it failed, so a retry happens
  on any failure, not only on that answer.
- **Never blocking.** Every attempt sets `continue-on-error`, so a failed
  attempt never fails the job or holds up goreleaser or the image pushes. If
  all four fail, a final step logs a warning ("upload failed on every
  attempt") and the run goes on.
- **Gates unchanged.** The gosec baseline check still fails the run on a
  net-new finding, and the Trivy scan steps still fail the run on a net-new
  HIGH/CRITICAL finding. The `actions/upload-artifact` copies of the SARIF
  files (`gosec-results`, and `trivy-<image>-sarif` for each image; 90-day
  retention) stay available when the upload fails.
- **Missing results.** A release whose upload gave up has no new entry in Code
  Scanning for that run. That is not a clean scan. Read the warning on the
  upload step, download the SARIF artifact from the run, or re-run the workflow
  once the limit has lifted.
- **Guard.** `scripts/check-sarif-upload-nonblocking.py` reads the workflow
  files (it never changes them) and fails if any `upload-sarif` step is
  blocking (R1), if a job has fewer than three upload steps (R2), if a
  publishing job (goreleaser, an image push, or `gh release upload`) depends
  on a job with a blocking upload (R3), or if the gosec baseline gate stops
  being blocking in `release.yaml` (R4). Run it with `make check-sarif-upload`;
  it is part of `make lint`. Its fixture test,
  `tests/test-sarif-upload-nonblocking.sh`, is part of `make test`. Workflows
  other than `release.yaml` currently have no SARIF upload steps.
- **Not configurable.** The wait lengths and attempt count are fixed in the
  workflow file, not in a daemon setting.

**Operator review:** (1) decide whether a SARIF upload that fails all four
attempts should raise an alert; today it is only a warning on the step.
(2) The guard's minimum is three upload steps per job while the workflow uses
four; confirm that is the intended slack. (3) The guard needs Python 3 with
PyYAML wherever `make lint` runs; it stops with an error if PyYAML is missing.

### Dependency updates: security-only Dependabot and the weekly Automation

Dependabot opens **security** pull requests only. Every ecosystem in
`.github/dependabot.yml` (`gomod`, `docker`, `github-actions`) sets
`open-pull-requests-limit: 0`, which switches off version-update pull requests
but not security updates. Version updates come from one weekly Automation, once
it is switched on, that moves all dependencies together, including Docker `FROM` lines built from build
arguments that Dependabot cannot see.

`make lint` runs `make check-dependabot-security-only`
(`scripts/check-dependabot-security-only.sh`, plus its test script), which fails
when a limit is missing or non-zero, an ecosystem is missing, or an `ignore:`
key appears. Run it alone after editing the file.

Operator review still needed: keep "Dependabot security updates" enabled in the
hosting settings, confirm the weekly Automation is approved and active, and
close any version-update pull requests that were open before the change.

The Automation is off by default and needs `scripts/dependency-outdated.sh` and
`scripts/dependency-update-summary.py` in the repository. It is tuned with
`autonomous.automation.dependency_update.enabled`
(default `false`), `.schedule` (default `monday 05:00`, `weekday HH:MM` in the
daemon's local time) and `.max_majors` (default 5, range 0-20). Set them in the
PWA Settings, with `datawatch config set`, the chat `configure` verb, or MCP
`config_set`; read status (settings, next run, last run and outcome) with the
MCP tool `dependency_update_status`. Each run is reported on the Automata Events
tab as one `check` row (none when nothing was updated); an alert is raised only
when a run needs the operator (a dropped or failed update, a major waiting on a
protected paths decision, a run that could not start, or an updated Automaton
waiting for review). See
[howto/automation-dependency-update.md](howto/automation-dependency-update.md).

### Build-host toolchain freshness check

`scripts/check-toolchain.sh` compares the development tools installed on the
machine that builds datawatch with the newest stable release: Go, `gosec`,
`govulncheck`, `gitleaks`, `golangci-lint`, `trivy` and `goreleaser`. It is
development tooling for the build host, not a daemon feature: the daemon never
runs it, it has no setting in `config.yaml` or Settings, and it has no REST,
MCP, CLI, chat or web app surface. It is separate from the weekly dependency
update above, which updates the repository's dependencies and never touches the
tools on the build host.

Run it by hand: `make check-toolchain` (or `bash scripts/check-toolchain.sh`). The tool list is
`toolchain.yaml` at the repository root (name, version command, a `sed`
expression that reads the version, and where the newest version comes from:
the go.dev download feed, the latest GitHub release, or the Go module proxy).
The Go target is the `go` directive of `go.mod`, read each time, so the check
follows the repository's Go line.

It is read-only: it runs only each tool's version command, makes HTTPS reads
(`go.dev`, `api.github.com`, `proxy.golang.org`; an optional `GITHUB_TOKEN` is
sent to `api.github.com` only) and writes nothing outside a temporary folder it
removes on exit. It prints a table of tool, installed version, newest version
and status, then one `note:` line on standard error per source it could not
read.

| Status | Meaning |
|---|---|
| `CURRENT` | Installed equals the newest, or is newer. |
| `PATCH-BEHIND` | A tool other than Go, same major and minor, older patch. Informational. |
| `BEHIND` | A tool other than Go, a minor or major behind. |
| `GO-BEHIND` | Go is older than the newest stable patch of the `go.mod` line. |
| `MISSING` | The tool is not on `PATH`. Reported, never fatal. |
| `UNREACHABLE` | The newest or the installed version could not be read or parsed. |

Exit code `1` when Go is `GO-BEHIND` or any tool is `BEHIND`; `0` in every
other case, including `UNREACHABLE` and `MISSING`. A network error never makes
the check fail, so an offline host looks clean: read the table, not only the
exit code. `BEHIND` covers every listed tool, not only the security scanners,
and one minor behind counts for a `0.x` tool such as `trivy`.

A tool built from source without version stamping (it prints `Version: dev` or
`version is set by build process`) cannot be compared and shows `UNREACHABLE`
with a note naming its version command. Rebuild it from a tagged release with
its version stamped, or install a release binary.

`scripts/check-toolchain_test.sh` tests it without the network or the real
tools: a `TOOLCHAIN_FIXTURE_DIR` folder supplies the newest versions, fake tool
scripts on a private `PATH` supply the installed ones, and the six scenarios
(Go one patch behind, all current, sources unreachable, a tool missing, a minor
behind, a patch behind) each assert the printed row and the exit code. Run it
with `bash scripts/check-toolchain_test.sh` after editing the script or
`toolchain.yaml`.

`make check-toolchain` runs the same script and belongs to the local pre-tag
run; `make build`, `make lint`, the merge gates and CI do not call it, so
nothing enforces it until someone runs it. Run it daily from cron, a systemd
timer or a `datawatch schedule spawn` schedule, and update Go as described in
[howto/build-host-toolchain.md](howto/build-host-toolchain.md).
Operator review still needed: whether `BEHIND` should fail for every listed tool
or only for the security scanners and Go, and whether it should join the merge
helper. Reference:
[howto/toolchain-freshness-check.md](howto/toolchain-freshness-check.md).

### Whole-tree local-environment leak check

`scripts/check-no-local-leaks.sh` enforces the `AGENT.md` rule "No
local-environment leaks in git" across the whole tracked tree at once: a
value tied to one operator's machine — a private or internal IP address, an
absolute home-directory path, a personal email address, or a machine-specific
token the operator lists in the local patterns file — must not land in a
tracked file. It is development tooling for the repository, not a daemon
feature: the daemon never runs it, it has no setting in `config.yaml` or
Settings, and it has no REST, MCP, CLI, chat or web app surface.

It scans four classes — `address` (private/internal/link-local IPv4, ULA and
tailnet IPv6, MagicDNS hostnames), `home` (absolute home paths for any user),
`email` (anything not on `scripts/leak-check.allowed-emails`) and `local`
(fixed strings from the gitignored `.leak-patterns.local` at the repository
root, seeded with `make leak-patterns-init`). The generic patterns are
configuration under `scripts/` and are written self-clean so the pattern file
never matches itself. In a git work tree the tracked files are scanned; binary
files and paths in `scripts/leak-check.exclude` are skipped. An absent or
empty `.leak-patterns.local` prints `local patterns: skipped` and carries on —
never an error.

The report is CI-safe by design: one line per finding, `path:line: class`,
then a per-class count summary, and nothing else — the matched text is never
printed, so the output is safe in CI logs or a commit message. Exit `0` clean,
`1` findings, `2` usage or configuration error. Run it with `make check-leaks`
or `bash scripts/check-no-local-leaks.sh [root]`; `make check-leaks` also runs the generated reports folder scan (`make check-generated-reports-leaks`), which scans every tracked and untracked report under `docs/plans/reports` with the same classes — the untracked surface the tree check cannot see — and the report generators already strip the host prefix from session ids they render (details in the reference).

It is wired into three gates: the pre-commit chain
(`hooks/pre-commit-leak-check`, the middle step of the
`hooks/pre-commit-docs-sync` chain; the commit is refused on any finding and
there is no escape hatch), `make lint` (via `check-leaks`), and
`scripts/release-smoke.sh` before a release is cut (skippable only with the
operator-owned `DW_SKIP_LOCAL_LEAKS_CHECK=1`). A finding is fixed by replacing
the value with a placeholder, moving it to operator config or an environment
variable, or scrubbing peer/node names with `scripts/scrub-peer-names.sh`
(dry-run emits `path: N` counts only, never the names). Commit messages, issue
and PR comment text are outside the tree and are not scanned; the narrower
last-commit diff check covers that surface.

Operator review still needed: keep `.leak-patterns.local` seeded on every
machine that builds or commits the repository — until it exists the `local`
class is silently inactive there — and keep the pre-commit chain installed so
the gate is not only `make lint`. The generated reports folder scan runs only
as part of `make check-leaks`/`make lint`: the pre-commit hook and the
release smoke run the whole-tree check alone, so run `make lint` (or
`make check-generated-reports-leaks`) before publishing or citing a generated
report, and discard stale reports under `docs/plans/reports` rather than
letting them accumulate. Reference:
[howto/local-env-leak-check.md](howto/local-env-leak-check.md).

### gofmt format check

`scripts/check-gofmt.sh` audits the Go tree before it is formatted, not after.

- **What it checks.** `gofmt -l cmd internal` lists the Go files under `cmd/`
  and `internal/` that are not gofmt-formatted. Files with a `Code generated`
  header (first five lines) and anything under a `testdata/` or `vendor/`
  path are excluded from the report.
- **Outcome.** Any remaining offender is listed with its fix command
  (`gofmt -w <file>`) and the script exits 1. A clean tree prints OK and
  exits 0. `gofmt` missing from `PATH` is a FAIL telling the operator to
  install the Go toolchain.
- **Read-only.** The script never writes or formats; fixing is separate
  (`gofmt -w <file>`, or `make fmt` for the whole tree).
- **Where it runs.** As the `check-gofmt` target in the `Makefile`, and as
  one of the checks in the `lint` target (after `check-plans-links` and the
  other `check-*` guards, before `golangci-lint run`). `make help` lists it
  among the local pre-tag checks that run on the build host before a tag is
  pushed. As a CI step: the `test + lint` job in `.github/workflows/ci.yaml`
  runs `bash scripts/check-gofmt.sh` on every push to `main` and every pull
  request. It is not part of `make test` (no test script in `tests/` covers
  it yet).
- **Not configurable.** The audited trees (`cmd`, `internal`) and the
  exclusions are fixed in the script, not in a daemon setting. No REST, MCP,
  CLI, chat or PWA surface exists for it.

**Operator review:** the check only audits `cmd/` and `internal/`;
extend the `gofmt -l` argument list if new top-level trees appear. See
[howto/gofmt-check.md](howto/gofmt-check.md).

### no-PWA-when-spec-forbids guard

`scripts/check-no-pwa-when-spec-forbids.sh <spec-file> [base-ref]` refuses a
change set that touches `internal/server/web/app.js` when the task spec
forbids a PWA change. It was added after a real Automaton branch (e19b0001,
daemon-side priority stall wake) modified the PWA although its own spec
forbade any PWA change. It is development tooling for the repository, not a
daemon feature: the daemon never runs it, it has no setting in `config.yaml`
or Settings, and it has no REST, MCP, CLI, chat or web app surface.

- **What it checks.** The spec is lowercased and matched as substrings
  against a closed list of five phrases — `no pwa change`, `no pwa part`,
  `forbade any pwa change`, `forbids any pwa change`, `must not change the
  pwa`. Only then is the change set examined: `git diff --name-only` against
  the base ref (default the merge base of `HEAD` and `main`, or an explicit
  second argument), which covers committed and working-tree changes alike, is
  failed on when the exact path `internal/server/web/app.js` appears in it.
  Other PWA files (`style.css`, `index.html`, the locale bundles) do not trip
  it.
- **Outcome.** Exit `0` when the spec does not forbid a PWA change or `app.js`
  is untouched; exit `1` printing exactly `forbidden PWA change:
  internal/server/web/app.js` on stderr; exit `2` on a wrong argument count,
  a missing spec file, an undeterminable default base ref, or a failed
  `git diff`. The guard is read-only — it never reverts or edits anything; a
  refusal is fixed by reworking the branch so the PWA is untouched, or by
  amending the spec if the PWA work is actually wanted.
- **Where it runs.** Run it by hand against a branch's spec file and the base
  ref it branched from. Its self-test, `tests/test-no-pwa-when-spec-forbids.sh`
  (a throwaway `mktemp -d` git repo, four cases asserting the exit code and
  the exact stderr line), is one of the entries in the `test:` target of the
  `Makefile` (`make test`). It is not part of `make lint`, the local pre-tag
  run, or any CI workflow job.
- **Not configurable.** The phrase list, the audited path and the default
  base ref are fixed in the script. Extend the `grep -qx` match list if the
  intent is "no PWA file at all", and the phrase list plus a self-test case
  if specs express the prohibition differently.

**Operator review:** the guard fails only on the exact path
`internal/server/web/app.js` and only on the five fixed phrases, and nothing
runs it automatically against a real branch — decide whether it should join
a decomposition lint, a verification step or the merge helper, and whether
the `app.js`-only scope is the bar. The offending branch, `automaton/e19b0001`,
still changes `app.js` (the `'priority_stall'` line in the Events lifecycle
filter) against a spec that says `no PWA change` — keeping or removing that
line is the operator's call at merge, and the guard fails it (exit 1) until
resolved. See
[howto/no-pwa-when-spec-forbids.md](howto/no-pwa-when-spec-forbids.md) and
the gate evidence in
[9c8f0001 final gate](plans/reports/archive/2026-11/9c8f0001-final-gate.md).

---

## 8. Web UI Features

### Alert Format

Alert titles follow the format `hostname: name [id]: event` (e.g.
`peer-d: myproject [a1b2]: running → waiting_input`). Toast notifications in the
web UI show a truncated title only (no body text); the full alert with prompt context
is available in the Alerts tab.

For claude-code sessions with an active MCP channel, console-based state detection is
suppressed after the channel connects (`channel_ready: true`). This eliminates the
rapid `running ↔ waiting_input` cycling caused by screen-scraping Claude's animated
terminal. See `docs/claude-channel.md` for details.

### Alerts quick reply answers the operator question

On the web app, every quick reply — the **Quick reply** dropdown on a
prompt alert, the session-detail Yes/No/Stop chips, the session quick
commands, and the card quick commands — first goes through an
open-question gate before its text would be typed into a session:

- The session has an open question and the reply matches one of its
  options (option id or label, case-insensitive, plus the approve/yes and
  reject/no synonyms) → the reply **answers that question** through the
  same path as the question card (`POST /api/questions/{id}/answer`,
  surface `pwa`); the question is recorded as answered (visible in the
  question list and its history, with who answered and the surface), the
  confirmation names the chosen option and shows what was sent, and the
  session resumes. Before the fix
  the reply was typed as text into the session (`send <id>: <text>`), so
  the question stayed open.
- The session has an open question but the reply matches none of its
  options → the reply is refused with a plain toast naming the pressed
  label and the question's options; nothing is sent anywhere.
- The session has more than one open question → the reply is refused and
  points to the Questions card in the Automation view.
- The session has no open question → the reply is typed into the session
  exactly as before (session input; for the alert dropdown, the
  `send <id>: <text>` command).

No setting or endpoint is added; the three toast strings ship in the five
web-app locales (`en`, `es`, `fr`, `de`, `ja`). See
[`howto/alerts-and-notifications.md`](howto/alerts-and-notifications.md),
[`howto/operator-questions-answering.md`](howto/operator-questions-answering.md#quick-replies-answer-the-sessions-question)
and the [Quick reply](glossary.md#quick-reply) glossary entry.

**Messaging channels.** `send <id>: <text>` from a messaging channel
uses the same gate when the text is a saved command (`!name`/`/name`),
an approve/reject word, or an option id/label of the session's open
question: one open question with one matching option → answered
(surface `comm:<channel>`, reply `question answered`); no single match
or several open questions → `quick reply refused` with the options or
question ids, nothing sent; no open question or ordinary text → typed
into the session as before. Waiting-input alerts now hint
`Reply: send <id>: <answer>  answers: …` when the session has exactly
one open question, and fall back to the saved command list otherwise.
See [`howto/alerts-and-notifications.md`](howto/alerts-and-notifications.md#messaging-channel-quick-replies).

**Still needs operator review:**

- Messaging channels: if the daemon's questions API is unreachable the
  router silently falls back to typing the text into the session;
  confirm that fallback is acceptable.
- A plain `yes`/`no` sent to a session with an open question now answers
  the question instead of typing the word; confirm on a live channel.
- Mobile parity: the Android and iPhone apps do not have this
  quick-reply→question routing yet; file or link the datawatch-app
  parity issue.
- Confirm the answered/refused toasts read well on a real device (the
  behavior itself is covered by the web-app test suite).
- The parity-status row for this change marks Android and iPhone as not
  built; update it once the companion-app parity issue lands.

### Phone page layout (all views)

At phone width (a viewport of 600 px or less, or a touch screen) every
top-level PWA page shares the Sessions list's geometry: one 12 px side
gutter, full-width cards (12 px 14 px padding, 8 px gap) and no sideways
page scroll. The Dashboard stat bar wraps with each counter kept whole and
the burn-rate summary on its own line, and the filter and control rows
wrap instead of overflowing. The values are the CSS custom properties
`--phone-gutter`, `--phone-card-padding` and `--phone-gap` in
`internal/server/web/style.css`.

There is no config, API or migration and desktop layout is unchanged.
Because the PWA is embedded in the daemon binary, rebuild and restart the
daemon and hard-refresh the PWA tab to serve it. Operator how-to:
[`howto/navigation-mobile-fit.md`](howto/navigation-mobile-fit.md#page-layout-at-phone-width).

### Alerts tab (help link, state row, refresh)

The PWA's Alerts tab was tidied for a narrow phone viewport (operator
report with a screenshot from Chrome on Android, 2026-11-12). The
post-change state:

- **Help link.** The `?` help link no longer lives in the Alerts tab
  itself — the standalone row at the top-right first, then the list's
  meta row, both mis-rendered on narrow touch viewports. It is now the
  **Help** entry in the header's More menu (⋯), like every other view:
  on the Alerts tab it points at
  [`howto/alerts-and-notifications.md`](howto/alerts-and-notifications.md)
  (opened in a new tab) with the tooltip "Open the Alerts howto —
  explains alert rules, quick replies, and notifications"; on other
  views it keeps the generic "Open documentation for this view"
  destination. There is no second `?` inside the Alerts content.
- **State row.** The list's meta row now appears only when it has
  something to say: `Cached`, a small `Loading…` while a refresh runs,
  or the `Data may be out of date` marker. The ticking "Last updated N
  s ago" counter and its one-second timer are gone. On the Alerts list
  the stale marker shows when the last refresh failed or the data is
  older than a fixed 2 minutes (Alerts polls every 30 s; other list
  cards keep the 5-minute rule).
- **Tab labels and heading counts.** The sub-tabs are labelled
  **Active sessions**, **Historical sessions**, and **System alerts**;
  the button numbers count sessions (or system alerts) while the
  heading counts alerts in the selected tab (e.g. "5 alerts in 3
  active sessions") and matches the `all` chip.
- **Row layout.** Alert cards and session headers wrap (flex-wrap +
  overflow-wrap), so long messages and session names break within the
  card instead of clipping on a phone.
- **Refresh.** `↻` triggers one immediate refetch through the Alerts
  list loader; the card repaints in place (cached rows stay, the fetch
  runs behind them) instead of rebuilding the whole view. No new
  endpoint and no new setting.

There is no config and no migration: because the PWA is embedded in
the daemon binary, rebuild and restart the daemon and hard-refresh the
PWA tab to serve the new layout.

### Suppress Toasts for Active Session

**Config key:** `server.suppress_active_toasts` (default: `true`)

When enabled, toast notifications about a session's state changes (e.g. "running → waiting_input") are hidden while you are actively viewing that session's detail page. This reduces notification noise when you're already watching the output.

The setting is stored server-side in the config file and applies across all browsers/devices.

### Auto-Restart on Config Save

**Config key:** `server.auto_restart_on_config` (default: `false`)

When enabled, the daemon automatically restarts after saving configuration changes that require a restart (host, port, TLS, MCP binds). If the config is encrypted and `DATAWATCH_SECURE_PASSWORD` is not set, the restart is skipped with a warning toast.

**Why most config changes don't trigger a restart even when this is on:** the daemon hot-applies the majority of config keys via `applyConfigPatch` — LLM toggles, comm-channel routing, autonomous knobs, memory settings, plugins. Only keys in the `RESTART_FIELDS` set genuinely can't hot-reload (port bind, TLS cert path, MCP server start). When you save one of those with auto-restart on, the daemon restarts; when you save anything else, the change applies live and the toggle stays silent — that's by design, not a bug.

**Subsystem hot-reload (v5.27.2 — operator-asked).** `POST /api/reload?subsystem=<name>` hot-reloads a specific subsystem without restarting the daemon. Registered names: `config` (full hot-reload), `filters` (invalidate FilterEngine regex cache), `memory` (refresh memory adapter caches). Reachable through every parity surface:

```bash
# CLI
datawatch reload                # full config reload (default)
datawatch reload filters        # subsystem-specific

# REST
curl -X POST 'https://localhost:8443/api/reload?subsystem=filters' \
  -H "Authorization: Bearer $TOKEN"

# MCP (any IDE client)
{ "name": "reload", "arguments": { "subsystem": "filters" } }

# Comm channel (Signal / Telegram / etc.)
reload filters
```

### Email notifications: recipient and test notes

The `email` backend sends to the recipient named in the send; with none, it uses the configured `email.to`. A recipient or sender containing a newline is refused before any SMTP connection, so that failure is immediate rather than a timeout. If an email test appears to hang, check that it uses the local fake SMTP server (`startFakeSMTPServer` in `internal/messaging/backends/email/backend_test.go`) and not a real host. Details: [`messaging-backends.md`](messaging-backends.md) § Email.

### Claude Auto-Accept Disclaimer (v5.27.2)

**Config key:** `session.claude_auto_accept_disclaimer` (default: `false`)

When enabled, datawatch detects claude-code's startup disclaimer / "trust this folder" / "Loading development channels" prompts and auto-accepts them by sending the appropriate confirmation key (Enter for plain confirms; "1\n" for the numbered "Yes, I trust this folder" menu).

The detection mirrors the PRD-automation pattern: the prompt is recognised via `FilterActionDetectPrompt`, marked as `waiting_input`, and 750 ms later the auto-response is sent. Only fires when the active backend is `claude-code` and the flag is on; the existing operator-side trust-prompt review path is unaffected when the flag is off.

```bash
# Enable via CLI
datawatch config set session.claude_auto_accept_disclaimer true
datawatch reload                # apply (the flag is read at runtime so reload picks it up)

# Reachable through every parity surface — REST PUT /api/config,
# MCP config_set, comm `configure session.claude_auto_accept_disclaimer true`,
# PWA Settings → LLM → Auto-accept startup disclaimer toggle.
```

### Claude Code interstitial prompt dismissal

**Config keys:** `session.dismiss_ui_prompts` (default: `true`),
`session.ui_prompt_dismiss_delay_seconds` (default: `5`, 0 = send at once),
`session.ui_prompt_clear_bound_seconds` (default: `30`, minimum 1),
`session.ui_prompt_max_attempts` (default: `2`, minimum 1)

Claude Code pauses mid-session on interstitial prompts — the documented
threshold question is *“Want to autocompact at 400k tokens instead?”* with the
**Autocompact at 400k** / **Keep auto (1m tokens)** options, where pressing
Enter confirms the highlighted row and changes a setting. These sit on the
session’s input path: a lane blocked on the prompt looks healthy while it idles,
holding its slot, until a supervisor watch flags it as silent.
datawatch recognises the known prompt shapes on a claude-code pane (a small,
explicit per-kind table matched on the pane’s last 20 non-empty lines after
ANSI stripping; when in doubt it classifies *none*) and dismisses them with the
one safe key for that kind — **Esc** (“not now”), never Enter on a choice that
would change a setting (Enter and every other key are outside the closed
safe-key allow-list).

The dismissal is bounded and reversible:

| Behaviour | Setting |
|---|---|
| Wait before the first key | `ui_prompt_dismiss_delay_seconds` (default 5 s) |
| Gap between keys to the same still-visible prompt | `ui_prompt_clear_bound_seconds` (default 30 s) |
| Keys per prompt-occurrence before flagging you | `ui_prompt_max_attempts` (default 2) |
| Master switch | `dismiss_ui_prompts` (`false` = never send a key) |

When the prompt survives the attempt budget, `dismiss_ui_prompts` is off, or a
key is refused by the allow-list, the session is **flagged as
waiting-for-input** the way any other blocked input is: it shows up in the
usual session list / PWA `waiting_input` state, and an operator question is
raised describing the prompt and the captured tail of the pane so you can
dismiss it by hand. Every outcome is audited
(`ui_prompt_dismissed` / `ui_prompt_not_cleared` / `ui_prompt_refused`, with
kind, key and option), and counters appear as the `ui_prompts` block in the
stats API plus the `datawatch_ui_prompt_dismissals_total` Prometheus counter, so you can
watch how often the daemon is dismissing these on your behalf.

```bash
# Turn auto-dismissal off for a host (or one lane via the PWA) —
# prompts then escalate to the operator question instead of being dismissed.
datawatch config set session.dismiss_ui_prompts false

# Reachable through every parity surface — REST PUT /api/config,
# MCP config_set, comm `configure session.dismiss_ui_prompts=false`,
# PWA Settings → Session → Claude interstitial prompts (the four rows).
```

### ANSI Terminal (xterm.js)

Session output is rendered in a real terminal emulator (xterm.js) with full ANSI color and TUI support. TUI applications like `top`, `htop`, and interactive LLM UIs (claude, opencode) render correctly with cursor positioning, colors, and scrollback.

The terminal auto-fits to the container width and supports 5000-line scrollback. If xterm.js fails to load, output falls back to plain-text rendering.

**Full-height session page:** the session detail view fills the whole area between the header and the keyboard-aware bottom of the screen — it is a single non-scrolling flex column, the terminal (or Channel/Status content) takes all the space above the input bar, and the input bar is the last element on the page with no blank band reserved below it, for local and peer sessions alike. The sizing uses flex and viewport units rather than fixed pixel heights, so a window resize or browser zoom re-fits the terminal automatically, and the page stays above the software keyboard and the iOS safe-area insets on phones.

**Click-to-type:** You can click directly on the terminal area and type — keystrokes are sent to the tmux session in real time. This works for interactive prompts, shell commands, and any input the running process expects. The input bar below the terminal also sends text, but direct typing in the terminal is often faster for short responses.

**Anti-clobber typing hold (v8.9.17+):** When an agent or automation sends a message into an active session, the daemon checks whether you are actively typing in the xterm terminal. If TTY activity was detected within the last 30 seconds, the message is held until you pause (up to 90 seconds, then it sends anyway so no message is ever lost). Multiple messages that arrive while you are typing queue up in order — the first message waits for the idle gap, subsequent queued messages flush immediately after without re-waiting. This prevents agent pushes from clobbering mid-keystroke operator input when multiple sessions are running in parallel.

**Line-printing renderer lock (v8.9.20+):** datawatch writes `"tui": "default"` into its scoped claude settings at startup (`<dataDir>/.claude/settings.json`). This pins the claude-code renderer to line-printing mode so tmux scrollback and `pipe-pane` capture continue to work correctly. Without this, Anthropic's server-side `tengu_pewter_brook` flag can switch claude-code sessions into an alternate-screen mode (`\e[?1049h`) that bypasses the tmux scrollback buffer and breaks `pipe-pane` capture.

**Planned change (design only):** per-turn chunked output capture is designed to replace reliance on tmux scrollback for session history. It is not implemented. Until it ships, the renderer lock, `pipe-pane` capture and the 5000-line xterm.js scrollback above describe actual behavior, and operators should keep treating `output.log` as the source of truth. The design, with open questions that still need operator review, is in [`plans/2026-10-14-turn-chunked-session-history.md`](plans/2026-10-14-turn-chunked-session-history.md).

**Known issue:** The web terminal display occasionally gets out of sync with the actual tmux pane content (blank screen, frozen output, or garbled rendering). If this happens, navigate back to the session list and re-enter the session, or refresh the browser page. This resets the screen capture and xterm.js state. Pull requests to improve terminal sync reliability are welcome.

### Scheduled Prompts

Schedule commands to be sent to sessions at a future time or when a session enters the waiting-for-input state.

**Natural language time:** "in 30 minutes", "at 14:00", "tomorrow at 9am", "next wednesday at 2pm"

View and manage schedules in:
- **Session detail** — inline pending schedules with cancel buttons
- **Sessions page** — badge showing pending schedule count with dropdown
- **Settings** — collapsible paginated list of all scheduled events

**Restarts and refused starts.** Schedules are saved on every change and survive a daemon restart. A scheduled spawn that is refused for capacity (full session cap, global cooldown, draining daemon, capacity wait timeout) is never marked failed: it stays pending and retries with a doubling pause (`schedule.rearm_backoff_seconds` to `schedule.rearm_backoff_max_seconds`), never later than its next scheduled time, and raises one warn alert after 5 waits in a row. A one-time schedule waits only for `schedule.one_time_max_wait_hours` (default 12) from its first refusal, then fails with the reason and an error alert. Any other start failure follows `schedule.rearm_mode` (`next_fire`, `backoff`, `stay_failed`); when the policy gives up the schedule stays failed and an error alert is raised. Each list shows the next fire, last result and re-arm state. See [howto/schedule-rearm](howto/schedule-rearm.md).

### Detection Filters

Prompt, completion, rate-limit, and input-needed patterns are configurable via the `detection` config section. Defaults match the built-in patterns; customize per deployment via config file or API.

### System Statistics

Statistics are collected every 5 seconds and streamed to the web UI in real-time via WebSocket.

**Metrics collected:**

| Category | Metric | Source | Root Required |
|----------|--------|--------|---------------|
| CPU | Load average (1/5/15 min), core count | `/proc/loadavg` | No |
| Memory | Total, used, available, swap | `/proc/meminfo` | No |
| Disk | Total, used, free (data_dir partition) | `syscall.Statfs` | No |
| GPU | Name, temperature, utilization, VRAM | `nvidia-smi` exec | No |
| Network | Total RX/TX bytes (all interfaces) | `/proc/net/dev` | No |
| Daemon | RSS, goroutines, open FDs | `/proc/self/statm`, `/proc/self/fd` | No |
| Sessions | Active/total count | Session store | No |
| Per-session | Memory (RSS + children), uptime | `/proc/<pid>/statm`, `pgrep` | No |
| Tmux | Session count, orphaned sessions | `tmux list-sessions` | No |
| Uptime | Daemon uptime | Internal timer | No |
| Interfaces | Bound network interfaces | Config | No |

**API endpoints:**
- `GET /api/stats` — latest snapshot (all metrics above)
- `GET /api/stats?history=N` — last N minutes of time-series data (ring buffer, 720 entries max)
- `POST /api/stats/kill-orphans` — kill orphaned tmux sessions
- `WS stats` message — real-time broadcast on every collection cycle

**Web UI:** Settings → System Statistics shows a live dashboard with auto-updating cards.
No manual refresh needed — data streams via WebSocket every 5 seconds.

**Messaging:** `stats` command returns a text summary (CPU, memory, disk, sessions, GPU).

**Finished one-shot sessions:** a one-shot whose command has ended but whose session
never reached complete is closed automatically at startup and every minute (it runs
the normal completion step, closes its pane, removes its task file). Settings → About →
*Finished one-shot sessions* lists any still open and cleans them up on demand
(`GET`/`POST /api/sessions/finished-oneshots`). A one-shot started by hand commits only
after its `--validate` commands pass. Finished session folders are deleted after
`session.session_retention_days` (default 30).

**Two Automata on one tree:** starting an Automaton is refused while another one is
running on the same project tree. Run them one at a time, or give one its own worktree.

**RTK Token Savings:** When `rtk.enabled: true` and RTK is installed, the stats dashboard
includes token savings metrics: total commands compressed, total tokens saved, and average
savings percentage. RTK auto-initializes hooks on supported backends (claude-code, gemini,
aider) if `rtk.auto_init: true`. See `rtk` section in `docs/config-reference.yaml`.

**Future:** Per-session network/CPU via eBPF (see `docs/plans/2026-03-30-ebpf-stats.md`).

### Rate-Limit Auto-Recovery

When a session hits a rate limit, datawatch automatically:
1. Detects the rate limit via console output patterns
2. Selects the "wait" option in Claude's rate limit menu
3. Creates a **persisted scheduled command** to resume after the limit resets
4. The schedule survives daemon restarts (stored in `schedule.json`)
5. At the scheduled time, sends a resume message with context from `PAUSED.md`

This is a key differentiator — no other tool recovers from rate limits automatically.

### Backend Profiles and Fallback Chains

Named profiles allow different accounts/API keys for the same backend.

| Method | How |
|--------|-----|
| **YAML** | `profiles:` section + `session.fallback_chain:` in `config.yaml` |
| **Web UI** | Settings → General → **Profiles & Fallback** card; New Session → **Profile dropdown** |
| **REST API** | `GET /api/profiles`, `POST /api/profiles`, `DELETE /api/profiles?name=X` |
| **Comm channel** | `configure session.fallback_chain=claude-personal,gemini-backup`; `new claude-personal: <task>` |

```yaml
profiles:
  claude-work:
    backend: claude-code
  claude-personal:
    backend: claude-code
    env:
      ANTHROPIC_API_KEY: "sk-ant-..."

session:
  fallback_chain: ["claude-personal", "gemini-fallback"]
```

When the primary backend hits a rate limit, datawatch auto-switches to the next profile in the chain.

### Voice Input (Whisper Transcription)

Voice messages sent via Telegram or Signal are automatically transcribed to text using
OpenAI Whisper, then processed as normal commands.

| Method | How |
|--------|-----|
| **YAML** | `whisper:` section in `config.yaml` |
| **CLI** | `datawatch config set whisper.model small`, `datawatch config set whisper.chunk_seconds 120`, `datawatch config set whisper.timeout_seconds 0` |
| **Web UI** | Settings → General → **Voice Input (Whisper)** card |
| **REST API** | `PUT /api/config` with `{"whisper.enabled": true, "whisper.model": "small", "whisper.chunk_seconds": 120}` |
| **Comm channel** | `configure whisper.enabled=true`, `configure whisper.language=es`, `configure whisper.chunk_seconds=120` |

**Requirements:** Python venv with `openai-whisper`, ffmpeg on PATH.

```yaml
whisper:
  enabled: true
  model: base        # tiny/base/small/medium/large
  language: en       # ISO 639-1 code, or "auto" for detection
  venv_path: .venv   # path to Python venv
  chunk_seconds: 120 # local whisper: split audio longer than this (0 = off, else >= 30)
```

**Long recordings.** The local whisper backend splits audio longer than
`whisper.chunk_seconds` (default 120, `0` turns it off, otherwise 30 or more) and
transcribes it slice by slice, so memory stays flat. PCM WAV is split in pure Go;
other formats need `ffmpeg` and are sent whole when it is missing. Hosts with 8 GiB
of RAM or less should use the `small` or `base` model. A failed transcription
returns HTTP 502 with a `cause` (`timeout`, `killed`, `out_of_memory`,
`ffmpeg_missing`, `backend_error`) and a `hint`, and writes a `[voice] transcribe
failed:` log line; the PWA keeps the recording with Retry and Discard. See
[howto/voice-input.md](howto/voice-input.md#long-recordings-and-memory-local-whisper).

99 languages supported. Per-user language preferences are planned for the multi-user access control feature.

See [setup.md](setup.md#optional-set-up-voice-input-whisper) for installation and
[messaging-backends.md](messaging-backends.md#voice-input-whisper-transcription) for details.

### Image attachments on session input (vision describe)

When a session input (PWA image send, WebSocket `send:`, or REST
`POST /api/sessions/send`) carries an `[image:<path>]` tag, the daemon describes the file
with the vision backend before typing the text into the session. Three
properties matter operationally:

- **Every describe call is bounded.** Each call runs for at most
  `vision.describe_timeout_seconds` (0 or negative = 5 s default),
  enforced on the caller side, so a hung or slow vision backend cannot
  stall a send longer than you allow. The value is read on every send —
  no restart needed.
- **The terminal cannot freeze.** Image sends over a WebSocket are
  expanded on the connection's input worker, keeping the socket's read
  loop (and the terminal) responsive; a later plain send to the same
  session *over the same connection* waits for the still-expanding image
  send instead of overtaking it (the wait is per WebSocket connection —
  a different client socket is not part of it). If the PWA appears to
  wait on a send, the wait is the describe
  taking its full budget — give it more (or less) room with
  `vision.describe_timeout_seconds` (0 or negative reverts to the 5 s
  default).
- **A last-tag fallback ends in one space.** When the `[image:<path>]` tag
  is the last thing in the text and its describe took the bare path (no
  vision backend, or the timeout, error and empty-description fallbacks),
  the delivered `@<path>` reference ends in exactly one space. That space
  terminates the session's `@` file reference, so the file autocomplete
  closes and a single Enter sends the message instead of the first Enter
  being spent dismissing the open completion. A tag followed by any text is
  unchanged (the following text supplies the separation), and with the same tag
  twice only the last occurrence takes the space — a successful
  description carries no trailing space.

**Fallback:** if the describe times out, errors, returns empty, or
`vision.enabled` is false, the tag is delivered as a bare `@<path>`
instead — the message is never dropped, and a vision-capable model reads
the file itself. An **unreadable file is not a fallback case**: a file
that is missing, unreadable by the daemon, or outside the file-service
root is never described, and the tag is delivered as the literal
`[image:<path>]` — unchanged (pinned by
`TestExpandImageTags_FileNotFound` and
`TestExpandImageTags_PathOutsideRoot`).

| Method | How |
|--------|-----|
| **YAML** | `vision.describe_timeout_seconds` in `datawatch.yaml` |
| **Web UI** | web app Settings → LLM → Vision (Image Descriptions) → Describe timeout |
| **CLI** | `datawatch config set vision.describe_timeout_seconds 15` |
| **REST API** | `PUT /api/config` with `{"vision.describe_timeout_seconds": 15}` |
| **Comm channel** | `configure vision.describe_timeout_seconds=15` |

**Symptom → cause:** a session received `@<path>` where you expected a
description → the describe timed out or failed (vision disabled, backend
down, or the 5 s default too short for your model). A session that got
the literal `[image:<path>]` tag instead → the describe never ran
because the file was missing, unreadable, or outside the file-service
root. Check the backend and the path, then either raise
`describe_timeout_seconds` or accept the `@<path>` fallback. See the
Vision System entry in [datawatch-definitions.md](datawatch-definitions.md)
and [howto/sessions-deep-dive.md](howto/sessions-deep-dive.md) (section 5g).

**Still to review (operator).** The behaviors above are deliberate,
not bugs, and none is guarded anywhere else — confirm they fit your
workflow before relying on them: (1) for an unreadable file the model
receives the literal `[image:<path>]` tag; only the `@<path>` form is
picked up by a model's own `@` file-reading, so a model without that
capability may not act on the tag at all — verify paths the PWA uploads
are readable by the daemon; (2) the send-ordering wait is per WebSocket
connection, so two clients sending to the same session can interleave —
serialise from one client if order matters; (3) a last-tag `@<path>`
fallback ends in exactly one space on purpose — it closes the session's
`@` completion so one Enter sends; confirm nothing downstream compares the
typed session input byte for byte before deciding to send.

### Message submission to a session (paste wait and Enter retry)

Every text sent into a tmux-backed session (the PWA input bar and image
send, `POST /api/sessions/send`, the MCP `send_input` tool, `datawatch
session send`, and comm channel `send`) ends with the same delivery
sequence, so a message that Claude Code folds into a `[Pasted text #N +M
lines]` placeholder is submitted instead of being left unsent in the input
box:

1. The text is typed literally (chunked above the tmux argument limit),
   then the daemon waits `session.schedule_settle_ms` (default 200 ms,
   scaled up for many chunks).
2. The daemon polls the visible pane every 50 ms, for at most 1.5 s, until
   the paste placeholder or the last 24 characters of the last line show up
   near the input prompt. On timeout, or if the pane cannot be read, it
   goes on to Enter anyway.
3. One Enter is sent.
4. For input that showed a placeholder, contains a newline, or is longer
   than 200 bytes, the daemon re-reads the pane 400 ms later. If the
   placeholder or the text is still in the last six non-empty lines on a
   prompt line and no assistant output follows it, it sends another Enter,
   at most two more. It never sends an Enter once the placeholder is gone
   or the assistant is active.

Short single-line input without a placeholder gets one Enter and no
re-check. An empty payload is a bare Enter with no polling.

What to know when operating it:

- **No new configuration.** The 1.5 s wait, the 50 ms poll, the 400 ms
  re-check, the two-retry cap and the 24-character tail are fixed
  constants in `internal/session/paste_submit.go`, not config keys. The
  only tunable is `session.schedule_settle_ms`, unchanged.
- **A send that exhausts its retries still reports success.** The text did
  reach the terminal, so `SendInput` returns no error and the input count
  still increments; the message simply remains in the input box. The
  daemon does not alert on this. This is different from a task-prompt
  delivery, which has its own bounded wait for assistant activity and
  fails with "prompt not submitted" (see `task_delivery_window_seconds` and
  `task_delivery_attempts`).
- **Detection is text-based.** Retrying relies on the placeholder text
  (`[Pasted text #`), the ❯ prompt or the input-box frame in the captured
  pane. A TUI that renders its input differently gets the single Enter
  after the 1.5 s wait and no retry.
- **Chat-mode ollama sessions are untouched.** Their input goes through the
  daemon's own conversation manager, not tmux, so none of this applies.
- **Cost.** A long or pasted send holds the sending goroutine for up to
  about 1.5 s plus 0.8 s of re-checks (two pane re-reads at most after the
  first Enter), on top of the settle delay.

See [howto/sessions-deep-dive.md](howto/sessions-deep-dive.md#5h-how-a-sent-message-is-submitted)
for the operator-facing description and what to do when a message is still
unsent.

### Task delivery to a Claude session (what the daemon checks on screen)

A Claude session started with a task gets that task typed into its input box by
the daemon, once. Two things start the delivery, and they share one claim so the
task is typed once whichever comes first: the channel bridge's ready call, and
the daemon's own trigger, which runs 20 s after the session starts if no ready
call has claimed it (a session whose bridge never reports ready, or whose ready
call is lost, still gets its task). It applies to every Claude session with a
task, one-shot or not.

The daemon decides from the screen, not from the session state name. The box is
ready when all of these hold:

- no choice dialog is open (the development-channels notice, the folder trust
  prompt, an MCP prompt or any numbered choice);
- the agent is not working: no spinner line, no running tool line, no
  `esc to interrupt` in the footer;
- the input row holds nothing but a suggestion. The suggestion text is never
  inspected, so a new Claude Code version with other wording still works. A row
  that holds a `[Pasted text #N +M lines]` chip, or the start of the task itself,
  is an unsent task and is never pasted over;
- a session that reads `running` is also treated as idle only once the screen has
  stood still for a second (running is also what a working agent reads);
  `waiting_input` needs no extra wait.

The typed text is then verified by echo and the Enter is re-sent when the box
still holds it (see the section above). When no attempt finds a ready box within
`session.task_delivery_window_seconds` × `session.task_delivery_attempts`, the
session is ended and the failure says what the last screen showed, for example
`last screen: a startup dialog was still waiting for an answer`, `the agent was
working, not at an empty prompt` or `the input box already holds text, so nothing
more was typed`. The Automaton task shows that reason; it no longer reads
"worker stalled". The recorded panes the tests run against are in
`internal/session/testdata/delivery`.

### Browser Auto-Refresh

When the daemon is updated and restarted, connected browsers automatically reload to
pick up new JavaScript/CSS assets. The daemon version is included in WebSocket `sessions`
messages; if the client detects a version mismatch after reconnecting, it triggers
`location.reload()`.

### Proxy Mode (Multi-Machine Management)

When remote servers are configured, datawatch acts as a proxy relay:

| Feature | How it works |
|---------|-------------|
| **Aggregated list** | `list` command shows sessions from all servers |
| **Auto-routing** | `send a3f2: yes` finds which server owns the session |
| **Explicit routing** | `new: @prod: task` creates on a specific remote |
| **WS relay** | Selecting a remote in web UI proxies all API calls + WS |
| **CLI** | `datawatch --server prod session list` targets a specific remote |

**Setup:** Add remote servers via `datawatch setup server` or edit `config.yaml`:

```yaml
servers:
  - name: prod
    url: http://203.0.113.10:8080
    token: "bearer-token"
    enabled: true
```

**Monitoring:**
- `GET /api/servers` — lists all configured remotes with health status
- `GET /api/sessions/aggregated` — sessions from all remotes, tagged with `server` field
- Web UI header server icon button (the shared server selector in the fixed app header, which opens the Servers window; remote servers registered via Settings → Comms → Servers) switches between instances — and with the in-place fix (recorded in [CHANGELOG.md](../CHANGELOG.md) [Unreleased] → Fixed, found 2026-11-08; implemented in this tree's `internal/server/web/app.js`, `selectServer`, with PWA tests; live verification still pending) the switch takes effect on the page you're on: selecting a federated entry re-renders the current view (Sessions, Alerts, Automata, Observer, Settings, Dashboard — the Dashboard per panel, see item 2 of the "Still to review (operator)" checklist further down this section) in place against that instance and updates its "Showing: <name>" line, with the **This server** entry and **All servers** returning the page the same way — the Observer and Settings views have no **All servers** form and are deliberately not re-rendered by it. The picked entry is also remembered per browser (this browser's local storage, not on the daemon): a reload or later visit opens on the same entry, with the boot fetch round running against it, and a saved peer that has since been removed, disabled, or cannot be validated against `/api/servers` within a short bound falls back to **All servers** (and keeps it); with local storage blocked the choice stays in memory for the page's lifetime. Full behaviour is in [howto/multi-servers.md](howto/multi-servers.md#switch-between-servers-header-server-button).

Choosing a federated host in the header server icon button on the **About** tab, or on the other Settings tabs, switches the page to that host: **About** then shows that host's version, build and status, and the other Settings tabs show that host's data. Choosing **This server** returns the page to this server.

**Troubleshooting:**
- If a remote is unreachable, `list` skips it (5s timeout per server)
- Session discovery cache refreshes every 30 seconds
- Check remote health: `curl http://remote:8080/healthz`
- Verify token: proxy injects `Authorization: Bearer <token>` on all forwarded requests

See [setup.md](setup.md#optional-set-up-proxy-mode-multi-machine) for full setup and [architecture.md](architecture.md#proxy-mode-architecture) for flow diagrams. PWA dropdown behaviour (entries, **Showing:** line, no-op re-selection) is described in [howto/multi-servers.md](howto/multi-servers.md#switch-between-servers-header-server-button).

**Still to review (operator).** The in-place switch is client-side PWA behaviour (`selectServer` in `internal/server/web/app.js`), not a daemon contract, and the changelog entry for this fix records that no live verification had been run when it was recorded — so confirm it on the build in use before relying on it. In this source tree the fix is present: `selectServer` re-renders the tab you're on (`_rerenderActiveViewForServerSwitch`, covering Sessions, Alerts, Automata, Observer, Settings and Dashboard; the Automata re-render spans the whole tab, so the **Automation** sub-tab follows the selection too), and the PWA tests exercise the re-render. Confirm each point on a two-host setup:

1. **The build in use carries the fix.** It lives in the PWA, not the daemon. A browser still serving a pre-fix `app.js` can keep the previous server's data on the tab you're on until you navigate away and back — the tabs most worth watching, given the operator's report, are **Automata**, **Observer** and **Dashboard**; refresh the PWA after deploying the new daemon and confirm the in-place switch.
2. **In-place switch on all six views.** Standing on each of Sessions, Alerts, Automata, Observer, Settings and Dashboard, pick a federated host and confirm the tab follows the dropdown in place — the **Showing: <name>** line names the host you picked and the list is that host's data (the previous server's list is cleared before the redraw, so it cannot linger) — then confirm the **This server** entry (labelled with the daemon's hostname) and **All servers** return the page the same way (the Observer and Settings views have no **All servers** form and are deliberately not re-rendered by it), and that re-picking the active entry changes nothing (no refetch, no scroll/filter reset). On the **Dashboard** the re-render is per panel, not one list: the **Automata** and **Cost** panels are the ones that aggregate under **All servers** (`GET /api/autonomous/prds/aggregated`, `GET /api/cost/aggregated`) and the rest have no aggregated variant, so verify each panel shows the host you picked and its **Showing: <name>** line updates.
3. **The Automata tab's Automation sub-tab.** The re-render path covers it in this tree, but confirm it live if you rely on it — it was the point least confirmed in the operator's 2026-11-08 report.
4. **Unreachable remote.** If a tab shows an error or no data after a dropdown change, the remote itself is the first thing to suspect — the dropdown marks a down peer with a "(unreachable)" suffix (still selectable) and the federated error panel offers a "Back to <local hostname>" button rather than leaving the previous server's data behind. While a remote is the active server, one-tap returns to local are available: the clickable 🌐 <name> indicator on the Sessions toolbar (it appears while the remote is active and clicking it returns to local; it sits on the Tree/History line below the one-line toolbar, which is behind the header's 🔍 search-&-filters toggle — turn it on if the line is not visible; it is the `.server-indicator` chip in `renderSessionsView`, pinned in `internal/server/web/app-select-server-controls.test.js`) and the **Back to <local hostname>** button on that server's row in Settings → Comms → Remote Servers.
5. **The remembered server choice.** This is also client-side PWA behaviour, not a daemon contract (save on every real selection and the boot restore in `internal/server/web/app.js` — `_serverChoiceSave` / `_serverChoiceSettleBoot`, pinned in `internal/server/web/app-header-server-server button.test.js` and `internal/server/web/app-server-choice-persist.test.js`), and no live verification had been run for it as of this writing. On the build in use, on a two-host setup: pick a federated host, reload the page, and confirm the tab opens on that host (not **All servers**, not **This server**) with one fetch round of boot traffic against it — no second refresh round; pick **All servers** and repeat; then remove or disable the peer while its choice is saved and confirm the PWA starts on **All servers** and does not keep re-offering the stale peer on the next reload. In a browser profile with local storage blocked, confirm the choice still follows you page-to-page within the visit but does not survive a reload.
6. **Mobile parity for the remembered choice.** The PWA now persists the header choice per browser (the local-storage key `dw_server_choice`), where the Android and iOS clients do not yet; per this project's Mobile-Parity Rule an operator-visible PWA change needs a `datawatch-app` issue or comment — tracked at [datawatch-app#482](https://github.com/dmz006/datawatch-app/issues/482) ("Remember the header server server choice"), which already carries the mobile acceptance criteria: remember the chosen server entry (All, this server, or a peer name) across app restarts, restore it before the first data load, fall back to All when the saved peer is no longer in the server list, no new strings and no locale change. If a fix or follow-up to that behaviour ships in datawatch (e.g. the settle-bound fix below), comment #482 with the version, what changed, and the refreshed acceptance criteria before release; the mobile clients must not ship the server button from memory of the PWA before #482 is closed.

### Configure via Chat Commands

All comm channel backends (Signal, Telegram, Discord, Slack, etc.) support the `configure` command to change settings without the web UI:

```
configure list                          — show all configurable keys
configure session.console_cols=120      — set a value
configure session.llm_backend=aider     — change LLM backend
configure rtk.enabled=true              — enable RTK
configure whisper.enabled=true          — enable voice input
```

Changes are applied via the REST API (`PUT /api/config`) and saved to `config.yaml`. Some settings (host, port, TLS) require a daemon restart. A key that is not a setting is refused: the reply starts `Configure failed:` and names it.

### A fault in the Telegram, Discord, Slack or Matrix router

If the router for one of these backends panics on its own thread of work, the daemon catches it, logs `[<Backend>] router panic (recovered): ...` with a stack trace, then `<Backend> router error: ...`, and keeps running. That router has ended: restart the daemon to read messages from that backend again.

For Telegram and Slack this covers handling an incoming message. Discord handles each message outside the router's thread. A panic there is caught on its own: the daemon logs `[discord] message handler panic (recovered): ...` with a stack trace and goes on reading later messages. The Matrix library catches a panic raised while it processes a message by itself.

### Test Message Endpoint

`POST /api/test/message` simulates an incoming comm channel message through the router. This enables testing all chat commands without needing actual Signal/Telegram connections:

```bash
# Test help command
curl -X POST http://localhost:8080/api/test/message \
  -H 'Content-Type: application/json' \
  -d '{"text":"help"}'

# Test session creation
curl -X POST http://localhost:8080/api/test/message \
  -H 'Content-Type: application/json' \
  -d '{"text":"new: echo hello"}'

# Test configure
curl -X POST http://localhost:8080/api/test/message \
  -H 'Content-Type: application/json' \
  -d '{"text":"configure list"}'
```

Returns `{"input":"...","responses":[...],"count":N}` with the exact responses the router would send to the messaging backend.

Supported commands: `help`, `list`, `status <id>`, `tail <id>`, `send <id>: <msg>`, `kill <id>`, `new: <task>`, `version`, `stats`, `alerts`, `configure`, `schedule`, `setup`, `update check`.

### MCP Channel Cleanup

A claude-code session's own channel entry, `datawatch-<hostname>-<id>`, lives
in its private launch file `<data_dir>/launch/<tmux session>/channel-mcp.json`
and is passed to Claude with `--mcp-config`. It is not written into Claude's
user-level config (`~/.claude.json`, or `$CLAUDE_CONFIG_DIR/.claude.json`),
which every Claude process of the same user reads: a session started from it
would load every other session's entry and its tool list. If the file cannot
be written, that one session gets a user-level entry the old way and a warning
in the daemon log.

Earlier daemon versions did write one user-level entry per session. The cleanup
removes what they left, on daemon start and again, in the background, after each
claude-code launch. It reads the names in the user-level config (it does not
write the file and does not run `claude mcp list`) and removes with
`claude mcp remove <name> -s user` an entry only when all of these hold:

- its name is `datawatch-<this daemon's hostname>-<hex id>`, or this daemon's
  data folder recorded it in `<data_dir>/channel-mcp-registrations.json`;
- no session start in this daemon run has registered it;
- the daemon does not know a live session with that id (a session in a terminal
  state is not live);
- no running process on the host names it in a `server:<name>` argument (the
  sessions of another daemon on the same host).

The same cleanup also removes the legacy global `datawatch` entry that this
data folder recorded, and with the native bridge a recorded `datawatch*` entry
that still runs `channel.js`. Those two still use `claude mcp list`, which
connects to every MCP server in the list: one unreachable server holds that
call for its connect timeout.

**What stays:** entries with another hostname, any other name starting with
`datawatch-`, the global `datawatch` entry when no record names it, and your
own servers. Remove one by hand: `claude mcp remove <name> -s user`. To see
what is configured, run `claude mcp list` (it connects to every server, so it
can take a while); do not print the config file itself, it holds tokens.

The cleanup runs beside the start, so the daemon answers while it is still
running. A removal is ended after 30 seconds, and a list call after 2 minutes;
a stop or restart of the daemon ends the running call and the processes it
started. What was not removed is tried again at the next launch or start. A
daemon that is killed outright (SIGKILL or a crash) cannot end a running call.

### MCP config files the daemon writes

The daemon maintains the `.mcp.json` files a session's MCP host reads, so every
session sees the `datawatch` bridge (and any `session.extra_mcp_servers` entries):

- **Per-session** — `<data_dir>/launch/<tmux session>/session-mcp.json`
(folder `0700`, file `0600`), written at session start and removed when the
session ends, for sessions that are not claude-code and for claude-code
sessions whose profile selects `datawatch`. Sessions sharing a project dir
share nothing here. `<project_dir>/.mcp.json` gets only the
`session.extra_mcp_servers` entries (operator-added entries are preserved).
A session that is not claude-code has the file's path in
`DATAWATCH_MCP_CONFIG`, in the environment of the program it starts.
- **Instance-level** — `<data_dir>/.mcp.json`, refreshed at each session
launch so it tracks the current bridge and carries a current scoped
credential; not tied to a specific session. Its `datawatch` entry is
removed when no live session remains, or when the daemon shuts down.

The daemon's files are `0600`. The **per-session** file carries the starting session's **scoped, short-lived credential** as `DATAWATCH_TOKEN` — default grant: the `session-default` capability group ([howto/federation-cbac](howto/federation-cbac.md)) — and **never** the daemon's own `server.token`. The credential is minted at session start, persisted `0600` under the data directory (a running session's bridge keeps working across a daemon restart), and revoked when the session ends or is killed. If minting fails, or no token store is wired, the entry gets no `DATAWATCH_TOKEN` at all.

The **instance-level** file no longer carries the daemon's long-lived
admin `server.token` either. Its `DATAWATCH_TOKEN` is the **instance-
scoped, expiring credential**: the same `session-default` capability group
by default (override: `session.capabilities`; [howto/federation-cbac](howto/federation-cbac.md)),
valid about an hour. Each session launch refreshes it — the existing
token is reused while more than half its lifetime remains, and re-minted
on the next launch once it is down to the last half (even before it
would expire) — so repeated launches do not stack credentials and the
file tracks the current bridge (JS→Go) without admin exposure. When no
live session remains — the last one ends, or the daemon shuts down — the
credential is revoked and the `datawatch` entry (with the file, if it was
the only server) is removed, so no credential sits on disk while the
daemon is idle. A failed mint removes the entry rather than leaving a
stale credential; there is deliberately **no fallback** to the long-lived
token. A stale entry still holding the daemon's admin token from an
earlier daemon is dropped at daemon startup (the startup line says the
stale server credential was removed from the instance `.mcp.json`; the
token value is never logged), and it is never written again. (The old
user-scope (`~/.mcp.json`) sweep is deprecated in favour of the
data-directory instance-level write.)

**Operator review — flag for you:**
1. No daemon token is written into a project folder. A `datawatch` entry an earlier daemon left in a project's `.mcp.json` is removed at the next launch in that folder; in folders where no session starts again, delete it by hand. Automatic commits and attempt snapshots never take such a file.
2. A helper that reads `DATAWATCH_TOKEN` out of a project's or the instance's `.mcp.json` no longer works as a way to a long-lived admin bearer: the project file has no token, and the instance token is dead once the last session ends or its lifetime runs out. Give those workflows their own operator-managed credential: the daemon's bearer in your own MCP host config, or a federation peer token, with the capabilities they need.

Operator-managed configs — `~/.cursor/mcp.json`, `claude mcp add` entries, an IDE-side `mcp.json` — are unaffected and still authenticate with the daemon's bearer or a peer token.

### MCP transport diagnostics (connection drops, stream health)

Every MCP SSE stream is observed: the daemon logs one `STREAM OPEN` / `STREAM CLOSE`
line pair per stream (duration, write count, bytes, idle time at close, and the first
write/flush error if one occurred), so client disconnects, middlebox kills,
and server-side write failures are distinguishable from the daemon log alone. The
stdio MCP entry points (`datawatch mcp`) log their listener start and stop reason
(client disconnect / error / recovered panic). Failed tool handlers no longer kill
the bridge process — a panic returns an `isError` result and the session keeps
serving.

- **Keepalive:** the SSE stream pings every 10 s so idle read timeouts in proxies or
  clients do not silently kill held-open streams.
- **Timeout profile:** `ReadTimeout` 30 s / `IdleTimeout` 120 s, `WriteTimeout`
  deliberately unset (it is the only stdlib deadline that can kill an in-flight SSE
  stream); the exact profile is printed at serve start.
- **Verbose per-request logging:** set `DATAWATCH_MCP_DEBUG=1` on the daemon or
  bridge process.
- **`DATAWATCH_MCP_DEBUG` and the stream lines are log-channel output only** — the
  stdio MCP server's stdout stays strict JSON-RPC; recovery/diagnostic messages go
  to stderr, so no line outside the protocol can corrupt a client's stream.

### Self-config: what sessions may change about this daemon

The builtin capability group **`self-config`** is the ability of a session or a
connected agent to change this daemon's own non-secret configuration at runtime
(`config:write`, `autonomous:write`, `observers:write`, `llms:write`, `usage:write`
— nothing under `secrets:` or `federation:`, no identity or daemon control).
The operator-facing switch for the whole group is `mcp.allow_self_config`: it is
the group, surfaced as one field. **Default: enabled** — absent
`mcp.allow_self_config` means on; an explicit `false` disables it.

While disabled:

- every MCP configuration-write tool refuses with `permission denied: self-modify is disabled (mcp.allow_self_config: false) — remove the explicit false (the default is enabled) and restart to enable`;
- the built-in `session-default` capability grant no longer includes the group, so a spawned session's credentials cannot write config at all, and chat-channel `configure` for a configuration key is refused (the refusal is audit-logged, surface `comm`);
- operators keep full control: YAML, `datawatch config set`, the Web UI
  (Settings → General → **Self-config**), and `PUT /api/config` all still work, because those act with the operator credential, not a session grant.

Two protections never go away:

- **Bootstrap protection.** `config_set` with key `mcp.allow_self_config` is refused on the MCP surface, whatever the alias's state: `refused: mcp.allow_self_config is bootstrap-protected; edit the YAML directly to change it`. On the other session surfaces the key is only reachable by a credential that holds `config:write` itself — and disabling the alias is exactly what removes that from the default grant — so a closed gate can never be re-opened by the sessions it used to cover. Re-enabling is a deliberate operator act: edit the YAML (remove the `false` or set `true`) and restart.
- **Audit is never gated.** One record per configuration-write attempt, from
  every session-facing surface — the MCP config-write tools (surfaces `mcp`),
  `PUT /api/config` (`rest`), chat `configure` (`comm`) — allowed **and**
  (recorded on by default, `mcp.self_config_audit_denied`) refused, with the
  refusal reason. Fields: time, surface, tool, keys, redacted values, acting
  credential, allowed, reason. Reads: the MCP tool `self_config_audit`
  (`limit` 1–1000, default 100), `datawatch audit self-config`, `GET
  /api/audit/self-config`, the card on the PWA, or the file itself — JSONL at
  `mcp.self_config_audit_path` (default
  `<data dir>/audit/config-self-modify.jsonl`).

Hardening, strongest first, is walked through in
[`howto/self-config-capability.md`](howto/self-config-capability.md): close the
gate (`allow_self_config: false`) and restart; remove the group from the
`session-default` grant entirely (`session.capabilities: ["session-default"]`
in the same YAML, an explicit list always wins); define a narrower
custom group (for example only `llms:write`); grant that to the one session
(or the sessions of the one daemon) that needs it (`session.capabilities`). Definitions: [datawatch-definitions.md#self-config](datawatch-definitions.md#self-config).


### Sensitive writes: what sessions and peers may not do

Next to the `self-config` group sits a second, independent switch for a
smaller set of high-impact MCP tools, the **sensitive write** class. The
setting is `mcp.allow_sensitive_writes`. **Default: enabled** — the key is
absent from a fresh config and absent reads as on, so nothing changes until an
operator sets an explicit `false`.

The class: `secret_set`, `secret_delete`, `secret_get` (it returns the secret
value, so it is gated although it only reads), the identity writers
(`set_identity`, `update_identity`, `configure_identity`, `restore_identity`,
`reset_identity`), daemon control (`restart_daemon`, `reload`), and
`plugin_install`, `plugin_run_subcommand`, `send_input`, `start_session`,
`tailscale_acl_push`, `tailscale_auth_key` and `acme_renew`. Listing secret
names, checking that one exists, the vault status and the secret scan
statistics are not in it.

While `mcp.allow_sensitive_writes: false`:

- a session credential or a federation peer that calls one of those tools gets
  `tool <name> is refused: sensitive writes are disabled for sessions and peers (mcp.allow_sensitive_writes is false). An operator can re-enable them by setting mcp.allow_sensitive_writes to true (or removing the key) in the datawatch config.`;
- the operator is unaffected: the Web UI, `PUT /api/config`, the CLI and an
  admin MCP caller never reach the gate;
- the switch is independent of `mcp.allow_self_config`, in both directions.

**Audit.** Every call to a sensitive tool from a session or peer is recorded in
the same audit stream as configuration writes (file `mcp.self_config_audit_path`,
the `self_config_audit` tool, `datawatch audit self-config`,
`GET /api/audit/self-config`, and the CEF/syslog sink when one is configured)
with `class: "sensitive"`; configuration-write records carry `class: "config"`.
A sensitive record keeps the argument **names** and drops every value, because
secret material in an argument cannot be recognised by its name. Refusals are
recorded under `mcp.self_config_audit_denied` like all other refusals. The
audit is written outside the gate: a refusal is visible in the trail.

**Changing it.** Any operator surface can set it:

- Web UI: Settings → General → **Self-config** card → **Allow sensitive writes**
  (the help text is translated in the five locales);
- CLI: `datawatch config set mcp.allow_sensitive_writes false` (sent as a JSON
  boolean, like `mcp.allow_self_config`; `datawatch config set --help` names
  both keys), and `datawatch config get mcp.allow_sensitive_writes` to read it
  back;
- REST: `PUT /api/config` with `{"mcp.allow_sensitive_writes": false}`;
  `GET /api/config` returns the effective boolean under `mcp`;
- comm channel: `configure mcp.allow_sensitive_writes=false`; `configure list`
  names the key. The reply ends "Restart may be required." — generic wording of
  the verb; this key is applied live;
- MCP read-back: `get_config` with `section=mcp` reports
  `allow_sensitive_writes` next to `allow_self_config`, each as its effective
  on/off state (an unset key reads on);
- YAML: edit the `mcp:` block and restart.

A change through the Web UI, CLI, REST or comm channel is applied to the
running daemon and saved to the config file. The gate reads the setting on
every call, so no restart is needed. Re-enabling is setting `true`, or removing
the key from the YAML and restarting. Write exactly `true` or `false`: the
daemon reads `true`, `yes` and `1` as on and any other text (`True`, `on`) as
off.

**Operator review before relying on it.** These points follow from how the
setting is wired today and need an operator decision or a follow-up:

1. A session can change the switch. `config_set` goes through
   `PUT /api/config`, which now handles `mcp.allow_sensitive_writes`, and unlike
   `mcp.allow_self_config` the key is not named in the bootstrap protection. While
   `mcp.allow_self_config` is on (the default), a session holding `config:write`
   can set the key back to `true`, so `false` alone does not keep a
   self-configuring session out of the class. Decide whether the key should be
   bootstrap-protected like `allow_self_config`; until then, pair
   `allow_sensitive_writes: false` with `allow_self_config: false` when the
   goal is operator-only control. The attempt is audited as a `config` record.
2. The Web UI row sits in the Self-config card and is translated in the five
   locales, and the OpenAPI spec now describes the field. No mobile parity
   issue for the new toggle exists in this repository, so Android and iPhone
   clients do not show it yet; file one with the datawatch-app project before
   telling operators it is available on mobile.
3. The gate sits in the MCP tool-handler chain only. The REST and comm-channel
   routes that do the same things (for example a secret write over REST or
   `send_input` over a comm channel) do not pass through this switch; this
   change did not examine them, so check them before treating `false` as a
   complete lock-down.
4. The daemon's own MCP server reads the live setting. A separate stdio MCP
   process started with `datawatch mcp` loads the config file when it starts, so
   it picks up a saved change only after that process restarts. This was read
   from the code, not exercised end to end.
5. The refusal and audit wording above is the code's current text; confirm it
   before it is quoted in operator runbooks.
6. The comm `configure` confirmation for this key still ends "Restart may be
   required.", although the change is applied to the running daemon. The text
   is shared by every key the verb sets; decide whether it should say "applied"
   for keys that need no restart, and verify with `get_config section=mcp` or
   `datawatch config get mcp.allow_sensitive_writes` until then.
7. The new help and read-back text (`configure list`, `datawatch config set
   --help`, the `get_config` description) was checked against the code and its
   tests, not against a running daemon with a real comm channel attached.

Walk-through and a sample audit record:
[`howto/self-config-capability.md`](howto/self-config-capability.md#sensitive-writes-a-separate-switch).
Definition: [datawatch-definitions.md#sensitive-writes](datawatch-definitions.md#sensitive-writes).

---

## Chat Mode and Output Modes

Sessions can display in three output modes, configurable per-backend:

| Mode | Display | Best for |
|------|---------|----------|
| `terminal` | xterm.js interactive terminal (capture-pane) | Claude Code, OpenCode TUI apps |
| `log` | Formatted log viewer (color-coded status lines) | Headless/script backends |
| `chat` | Rich chat UI (message bubbles, streaming, memory commands) | Ollama, OpenWebUI, OpenCode-ACP |

### Defaults

| Backend | Default output_mode |
|---------|-------------------|
| Ollama | `chat` (chat only; there is no `output_mode` setting for Ollama) |
| OpenWebUI | `chat` |
| OpenCode-ACP | `chat` |
| Claude Code | `terminal` |
| OpenCode | `terminal` |
| All others | `terminal` |

### Configure per-backend

**Web UI:** Settings > LLM backend > Output mode dropdown (terminal / log / chat). Ollama has no dropdown: its sessions are always chat.

**API:**
```bash
curl -X PUT http://localhost:8080/api/config \
  -H 'Content-Type: application/json' \
  -d '{"openwebui.output_mode": "chat"}'
```

**Comm channel:** `configure openwebui.output_mode=chat`

**Config file:**
```yaml
openwebui:
  output_mode: chat
opencode_acp:
  output_mode: chat
```

---

## Prompt Detection and Debounce

Datawatch monitors sessions for idle prompts to detect when an LLM is waiting for user input. Two configurable timers prevent false positives and notification floods:

### `detection.prompt_debounce` (default: 3 seconds)

After a prompt pattern is first detected, datawatch waits this many seconds before transitioning to `waiting_input`. If new output arrives during this window, the timer resets. This prevents false alerts during LLM thinking pauses (e.g., Claude between tool calls).

### `detection.notify_cooldown` (default: 15 seconds)

Minimum time between repeated "needs input" notifications for the same session. Even if the session oscillates between `running` and `waiting_input`, only one notification is sent per cooldown window.

### `detection.alert_settle` (default: 45 seconds)

A "needs input" alert or push is only sent once the session has stayed in `waiting_input` for this long. If it goes back to `running` first (a pause, a long tool call), the alert is dropped. Set higher to be quieter.

### `detection.alert_repeat` (default: 300 seconds)

An identical "needs input" alert for the same session (same prompt, no new input from you in between) is not sent again within this window. A new prompt, or a prompt after you reply, alerts normally.

### Configure

```bash
# API
curl -X PUT http://localhost:8080/api/config \
  -d '{"detection.prompt_debounce": 5, "detection.notify_cooldown": 30}'

# Comm channel
configure detection.prompt_debounce=5

# Config file
detection:
  prompt_debounce: 5
  notify_cooldown: 30
```

### Chat-mode sessions skip terminal detection

Sessions with `output_mode: chat` skip tmux capture-pane and idle timeout prompt detection entirely. Chat sessions use their conversation manager for state — the tmux pane is a fallback log, not the interactive surface.

## Rate-limit detection: the built-in per-backend table

Rate-limit (throttle) detection no longer starts from a generic list of phrases
that applies to every backend. The built-in matching is a table in the daemon,
keyed by backend family (`internal/session/rate_limit_lines.go`), and a phrase
counts only when the backend's own throttle line begins with it (after
surrounding whitespace is trimmed). A line that merely quotes a phrase in the
middle of a sentence — a log, an echoed command, a doc paragraph — never
pauses a backend. The shared `DATAWATCH_RATE_LIMITED:` protocol line is the one
rule that applies to every backend, also line-start only.

### This is a deliberate decision

- **The table replaces the generic list.** The former built-in default for
  `detection.rate_limit_patterns` was removed from `config.DefaultDetection()`;
  the field is now unset out of the box. The table lives in code, next to the
  fixtures that justify each entry (`testdata/rate_limit_lines/`), because a
  phrase is only trustworthy together with the backend that prints it and the
  line it was captured from. A flat editable list cannot carry that
  association.
- **Operator patterns still work.** If you set `detection.rate_limit_patterns`
  (globally or per LLM, from the file, `PUT /api/config`, a comm channel or
  Settings → Detection Filters), your list replaces the built-in table and is
  applied as before: a flat, case-insensitive substring match anywhere on the
  line, for every backend. Clear the list and the built-in table applies again.
- **Saving the settings card does not bring the generic list back.** The card
  shows no phrases and a note that the built-in table applies while no list is
  set. Only a pattern you add yourself is written to the config.
- **Adding a phrase for a backend.** Record the line in
  `testdata/rate_limit_lines/<backend>.txt` with its source in the directory
  README, then add the phrase to the table; a test checks both directions.
  Backends with no captured line rely on the protocol line or on an operator
  list until one is recorded.

After an upgrade the usage back-off status reports the pattern fingerprint as
stale until it is rechecked (`POST /api/usage-backoff/recheck`).

---

## PWA connection stability (cellular / Tailscale)

The PWA keeps its WebSocket healthy on flaky links (cellular handoffs, carrier NAT, Tailscale roaming) without hammering the daemon.

### Reconnect behavior

- **Jittered exponential backoff.** After a drop the PWA retries with a 1 s base delay doubling up to a 30 s cap, using full jitter (each delay is random in `0..current cap`) so many clients do not reconnect in lockstep.
- **15 s stability window.** The attempt counter resets only after a connection has stayed up for 15 s. A link that connects and drops again inside the window keeps its backoff growing instead of restarting at 1 s.
- **Immediate retry on recovery signals.** The browser `online` event and the tab becoming visible again both cancel the pending backoff timer and retry right away.
- **No timers while hidden.** A hidden tab schedules no reconnect or heartbeat timers; it resumes on the visibility event.

### Heartbeat and stale detection

The PWA sends a heartbeat every 15 s and treats the socket as stale after 35 s without any inbound traffic, then closes it and reconnects. Carrier NATs commonly drop idle TCP mappings after 30 s or less, so a quiet socket can be dead without the browser noticing; the 15 s heartbeat keeps the mapping alive and the 35 s threshold catches a half-open connection within roughly two missed beats.

### Connection-state indicator

The dot on the header server selector shows one of: **connected** (green), **reconnecting** (amber, pulsing, with the current attempt count), or **offline** (red, browser reports no network). The tooltip carries the detail, and the **Servers** window shows the same state in words. Holding the selector for about 600 ms reconnects and checks for an app update.

### Update-available banner

When the daemon reports a different version than the loaded page, the PWA shows a single tap-to-reload banner. It never reloads the page automatically while the user is typing, has the terminal focused, or has an unsent draft; it reloads on its own only when none of those apply.

### Incremental resync

After a reconnect the PWA makes one `GET /api/sessions` request and sends one subscribe for the open session, rather than reloading every view. Terminal content already on screen is kept.

### Diagnosing with the access log

Each WebSocket open and close is recorded as a `ws_connect` / `ws_disconnect` access-log event. Query them with the `audit_access_query` MCP tool (or the audit access endpoint) filtered on those actions and look at the timing per client:

- A burst of `ws_connect` / `ws_disconnect` pairs spaced about 30-35 s apart points to a NAT idle timeout or stale-detection cycle.
- Pairs spaced at the backoff steps (about 1, 2, 4, 8 s up to 30 s) mean the client is correctly backing off against a network that is down.
- Many connects per second from one client would indicate a regression in the backoff.

---

## Session Reconnect on Daemon Restart

When the daemon restarts, running sessions in tmux survive but in-memory backend state is lost. Datawatch automatically reconnects:

### How it works

1. On session launch, backend connection state is saved to `backend_state.json` in the session's tracking directory
2. On daemon startup, `ReconnectBackends()` scans all running sessions
3. For each session with saved state:
   - **ACP**: probes HTTP server, re-registers state map, re-subscribes to SSE event stream
   - **Ollama**: restores conversation history into conversation manager
   - **OpenWebUI**: restores conversation history into conversation manager
4. If the tmux session no longer exists, the session is marked complete

### What's preserved

| Backend | Preserved across restart |
|---------|------------------------|
| ACP | HTTP port, session ID, SSE subscription |
| Ollama | Host, model, full conversation history |
| OpenWebUI | URL, model, API key, full conversation history |

### Cleanup

`backend_state.json` is automatically deleted when a session completes, fails, or is killed.

---

## Claude model defaults

Every Claude Code command datawatch launches carries an explicit model —
there is no fall-through to the operator's Claude account default and no
silent upgrade. When no launch layer names a model, the daemon names one:

- **`sonnet`** — the daemon default for a worker, verifier, judge, or
  planner launch whose model is empty after every resolution layer.
- **`haiku`** — the daemon's model for autonomous mechanical work: docs,
  changelogs, parity-issue drafts, bounded load steps, version notes, locale
  strings, and formatting cleanup.

An Opus-class model runs only when the operator explicitly names one at the
session, task, story, PRD, automation, or config-line level (see [Autonomous
PRD LLM Configuration](#autonomous-prd-llm-configuration) for the PRD and
planner pairs). A direct Claude Code start first falls back from the request's
model to the LLM row's model, then the global planning model. A launch whose model is still empty after every
layer is refused up front — before any tracker, session record, or tmux pane
is created — with the reason `claude-code launch refused: no explicit model
set`; name a model (e.g. `sonnet` or `haiku`) at the closest layer and try
again. The session record holds exactly the value passed to the CLI as
`--model`, so you can verify what ran from the session list, PWA, or REST.
See the [Claude model defaults how-to](howto/claude-model-defaults.md) and
the [explicit-model policy](howto/explicit-model-policy.md).

## Autonomous PRD LLM Configuration

Autonomous PRDs use two separate backends:

| Role | Config | Description |
|------|--------|-------------|
| **Planning** (decompose) | `autonomous.planning_backend` (global) or `decomposition_profile` (per-PRD, takes priority) | Any configured LLM. `opencode`/`claude-code` spawn a full session with codebase tool access; `ollama`/`openwebui` run headless via `/api/ask`. |
| **Execution** (task sessions) | `backend` per-PRD | Spawns interactive coding sessions. Any registered backend: `opencode`, `claude-code`, `goose`, `aider`, etc. |

**Global planning backend** (applies to all PRDs that don't set `decomposition_profile`):

```yaml
autonomous:
  planning_backend: "opencode"    # any configured LLM; opencode/claude-code get full codebase tool access
  planning_effort: "thorough"
```

**Per-PRD settings** — use the PWA Settings modal (Settings button on any PRD in the detail view), the MCP tool, CLI, or REST API. Per-PRD `decomposition_profile` takes priority over the global setting.

MCP:
```
autonomous_prd_set_llm(
  id="<prd-id>",
  backend="opencode",              # task execution (any session backend)
  decomposition_profile="opencode", # planning (overrides global; any LLM)
  effort="thorough"
)
```

CLI:
```bash
datawatch autonomous prd-set-llm <id> --backend opencode --decomposition-profile opencode --effort thorough
```

REST API (also used by Android / iPhone clients):
```bash
curl -sX POST http://localhost:7433/api/autonomous/prds/<id>/set_llm \
  -H "Content-Type: application/json" \
  -d '{"backend":"opencode","decomposition_profile":"opencode","effort":"thorough"}'
```

**Planning requeue — changing the planning backend while the PRD is still
planning.** A planning run is capacity-gated like a task: on a saturated pool
the PRD sits in `planning` with a visible wait reason naming the pool it
waits on. Changing the decomposition pair (`decomposition_profile`,
`decomposition_model`) while the run is **still queued** retargets that run's
single queue entry in place to the pool the new pair resolves to — the PRD
stays in `planning`, the wait reason now names the new pool, and no new
attempt starts (the decompose retry budget is untouched, the wait budget is
not reset). The reply carries a `planning` object:

```json
{
  "prd": { "…": "…" },
  "planning": {
    "outcome": "requeued",
    "old_backend": "ollama",
    "new_backend": "opencode",
    "old_pools": ["llm:ollama"],
    "new_pools": ["llm:opencode"],
    "reason": "queued planning run re-queued on llm:opencode"
  }
}
```

`outcome` is `requeued` (moved in the queue), `deferred_to_next_run` (the run
already started and holds a live lease — it is left alone, wait for it to
finish or cancel it; the new pair applies to the next planning run) or
`unchanged` (nothing to move — the resolved pair is unchanged, no live
planning run, or the queue entry already sits on the target pool). The
`old_*` / `new_*` fields and `reason`
appear whenever the answer is not a plain requeue. Re-targeting an entry that
already carries the desired placement is a no-op, so changing the pair twice
leaves exactly one queue entry and no leaked capacity. `decompose` (alias
`plan`) is the restart-decompose path: re-calling it while the planning run is
still queued re-queues that same run on the pool the current profile resolves
to (the reply carries the `planning` object) instead of starting a second
run; while the run is already started it answers plainly that the run is in
progress and was left alone. Cancelling or rejecting the PRD still drops a
queued planner at once ("decompose cancelled", not consuming the retry
budget). Cancel also ends a planner session that is already running.

**Guardrail judge LLM** — `guardrail_backend` / `guardrail_model` choose
the LLM that judges guardrail/verification results, per Automaton
(`set_llm`) or per task (`set_task_llm`). Resolution: task →
Automaton → global `autonomous.verification_backend` / `verification_model`. These two keys are
presence-aware: leave a key out to keep the current value, send `""`
to clear it. Setting only guardrail keys does not change the worker
`backend` / `effort` / `model` / `decomposition_profile`.

```
# MCP
autonomous_prd_set_llm(id="<prd-id>", guardrail_backend="ollama", guardrail_model="qwen3.8:27b")
autonomous_prd_set_task_llm(id="<prd-id>", task_id="<task-id>", guardrail_backend="")   # clear

# CLI
datawatch autonomous prd-set-llm <id> --guardrail-backend ollama --guardrail-model qwen3.8:27b
datawatch autonomous prd-set-task-llm <id> --task <task-id> --guardrail-model ""

# Comm channel
autonomous set-llm <id> guardrail_backend=ollama guardrail_model=qwen3.8:27b
autonomous set-task-llm <id> <task-id> guardrail_backend=ollama

# REST
curl -sX POST http://localhost:7433/api/autonomous/prds/<id>/set_llm \
  -H "Content-Type: application/json" \
  -d '{"guardrail_backend":"ollama","guardrail_model":"qwen3.8:27b"}'
```

**Accepted while** — task-level and story-level LLM override calls are
accepted while the Automaton's status matches one of
`autonomous.task_override_statuses` (default: `needs_review`,
`revisions_asked`, `cancelled`, `blocked` — v9.5.5 adds `blocked`:
repointing the next retry's LLM on a blocked Automaton used to be refused with
`status "blocked" is locked`). Change the set with
`datawatch config set autonomous.task_override_statuses blocked,running`
(or REST `PUT /api/config {"autonomous.task_override_statuses":["blocked","running"]}`,
MCP `autonomous_config_set`, or comm channel
`configure autonomous.task_override_statuses=blocked,running`). Unknown
status names are rejected with a 400 that lists the known statuses; an
empty list restores the 4-item default.

**Overriding unstarted tasks while the Automaton is still running
(`autonomous.override_queued_tasks`)** — by default (unset reads as `true`;
set it explicitly to `false` to restore the classic refusal) the status gate
above is not the end of the story: when it refuses — most often because the
PRD is `running` and the target task has not started yet — the override call
is still accepted, but it applies **only to tasks that have not started**
(`pending`, `queued`, `waiting_capacity`, `waiting_decision`,
`awaiting_approval`, or never scheduled). A task that is `waiting_capacity`
gets its queued capacity request re-targeted to the pool the new backend and
model resolve to, and is reported with `capacity_moved: true`. This holds even
when the task's stored backend already matches the new one (it may be queued on
another pool through inheritance or an earlier fall-through), and a
fall-through note recorded for the old request is cleared when the request
moves. Started tasks
(running, running tests, verifying), finished tasks (completed, failed,
cancelled) and parked ones (blocked, waiting for review) are never modified
— they are reported as left alone with the reason, and the override will take
effect on their next run. A task-level call aimed at a task that already
started or finished is not refused either — it answers 2xx with the task
reported in `left_alone` (its record is left exactly as it was). Example:

```json
{
  "prd": { "…": "…" },
  "override": {
    "changed": [
      { "task_id": "t2", "reason": "not started: the override takes effect when the task runs; its queued capacity request was retargeted to the new pool", "capacity_moved": true }
    ],
    "left_alone": [
      { "task_id": "t1", "reason": "task is running; the override takes no effect while it runs" }
    ]
  }
}
```

The `override` object is present **only** in this queued mode: a
classic-accepted call (status in `task_override_statuses`) and a refused call
(setting disabled) return the plain PRD view, exactly as before. Turn the
mode off with `datawatch config set autonomous.override_queued_tasks false`
(or REST `PUT /api/config {"autonomous.override_queued_tasks": false}`, MCP
`autonomous_config_set`, comm channel
`configure autonomous.override_queued_tasks=false`).

Automaton-level `set_llm` worker-pair changes are accepted while the Automaton
is not `completed`; on a `running` Automaton they are applied per task under
the same queued rule above (unstarted tasks changed, started tasks left alone
and reported), and they are refused only when `override_queued_tasks` is off
or there is no unstarted task to reach. Automaton-level guardrail / verification
LLM setters are not affected by either setting.

```bash
# Re-point one unstarted task while its PRD is running (default mode)
# CLI
datawatch autonomous prd-set-task-llm <id> --task <task-id> --backend ollama --model qwen3.8:27b
# MCP
autonomous_prd_set_task_llm(id="<id>", task_id="<task-id>", backend="ollama", model="qwen3.8:27b")
# REST
curl -sX POST http://localhost:7433/api/autonomous/prds/<id>/set_task_llm \
  -H "Content-Type: application/json" \
  -d '{"task_id":"<task-id>","backend":"ollama","model":"qwen3.8:27b"}'
# Comm channel
autonomous set-task-llm <id> <task-id> backend=ollama model=qwen3.8:27b
```

**Verification LLM** — `verification_backend` / `verification_model` /
`verification_effort` choose the LLM that verifies a task's work, per
task, per story or per Automaton. Resolution: task → story → Automaton
→ Automation → global `autonomous.verification_backend` / `verification_model` /
`verification_effort`; a backend set at any per-unit level bypasses the
`autonomous.verification_backends` pool. Verifier sessions are bounded by `autonomous.verification_timeout_seconds` (default 30m). Guardrail judge sessions are bounded by `autonomous.judge_timeout_seconds` (default 30m, counted from the judge's start, not from any wait for a capacity slot). A judge that times out moves to the next backend in `autonomous.judge_policy`, one attempt each; when every backend has timed out, the PRD needs review (`needs_review`, with a `judge-timeout` reason) and an error alert lists every attempt. When the Automaton branch has more than `autonomous.judge_size_threshold_lines` changed lines against its merge base (added plus deleted, lock files left out; default 400, `0` = off), the judge tries `claude-code` first and the other backends follow in their usual order, still one attempt each; in `balance` mode the load still decides and the order only breaks ties. The Automaton decision log names the rule and the line count, and a judge that times out on every backend still holds the Automaton. See `docs/howto/judge-policy.md`. If a `verifier(session):` or `guardrail(session):` failure names `backend=`, `model=` and `timed out after X`, raise that key rather than treating the model's output as a judgment. Same presence rules: omit to
keep, `""` to clear. The task's `verification` result records
`verifier_backend` / `verifier_model` / `verifier_effort` /
`verifier_source` (`task`, `story`, `prd` for the Automaton level,
`automation`, `global` or `pool`). The task itself records
`executor_source` (`task`, `story`, `prd`, `automation` or `global`): the
level that supplied the backend it ran on.

Judge prompt size: `autonomous.judge_prompt_file_threshold_lines` (default 300; 0 turns the file route off) hands a longer judge prompt to the judge as a file, and `autonomous.judge_delivery_wait_per_thousand_lines_seconds` (default 60) adds delivery wait per 1000 prompt lines; see `docs/howto/automation-tab.md`.

**Automation model defaults.** An Automation can carry its own default
execution, verification and planning LLM for the member Automata it runs.
The Automation level sits between the Automaton and the global default for
the execution backend, model and effort and for the verification LLM; backend
and model come from the same level, and effort resolves independently. The
planning pair (`planning_backend`, `planning_model`) is used only when a member
is decomposed, and unset means the global planning backend. These are runtime
data on each Automation rather than config keys: set them with
`POST /api/automations/{id}/set_llm` and `/set_verification_llm`, the MCP tools
`automation_set_llm` and `automation_set_verification_llm`, `datawatch
automation set-llm` and `set-verification-llm`, or the comm verbs
`automation set-llm` and `automation set-verification-llm`, while the
Automation is draft, active, paused or blocked. Omitted fields are kept,
empty ones are cleared, and `expected_version` is optional. Full reference:
[`api/autonomous.md`](api/autonomous.md).

```
# MCP
autonomous_prd_set_task_verification_llm(id="<prd-id>", task_id="<task-id>", verification_backend="claude-code", verification_model="opus")
autonomous_prd_set_story_verification_llm(id="<prd-id>", story_id="<story-id>", verification_backend="ollama")
autonomous_prd_set_verification_llm(id="<prd-id>", verification_effort="")   # clear

# CLI
datawatch autonomous prd-set-task-verification-llm <id> --task <task-id> --backend claude-code --model opus
datawatch autonomous prd-set-story-verification-llm <id> --story <story-id> --backend ollama
datawatch autonomous prd-set-verification-llm <id> --effort ""

# Comm channel
autonomous set-task-verification-llm <id> <task-id> backend=claude-code model=opus
autonomous set-story-verification-llm <id> <story-id> backend=ollama
autonomous set-verification-llm <id> effort=

# REST
curl -sX POST http://localhost:7433/api/autonomous/prds/<id>/set_task_verification_llm \
  -H "Content-Type: application/json" \
  -d '{"task_id":"<task-id>","verification_backend":"claude-code","verification_model":"opus"}'
```

PWA: the task **Edit**, story **LLM** and Automaton **Set LLM** modals
each have a *Verification LLM* row; the task's verification result
shows **Judged by**.

`verification_script`, `files_generated` and `files_touched` are
filled in by the system and are read-only; view them with
`autonomous_prd_get` / `prd-get` / `autonomous get`.

**Typical setup for opencode-based PRDs:**

1. Configure a global planning backend in `config.yaml` (`autonomous.planning_backend: opencode`)
2. Create the PRD — decompose will spawn an opencode session that reads the codebase before writing the plan
3. Or set per-PRD via PWA Settings modal → "Planning backend" dropdown → pick any configured LLM
4. Decompose → Review → Approve → Run

### Plan requirement coverage gate (autonomous.plan_coverage_check)

Before an Automaton is Approved for its first `Run`, datawatch runs a
**deterministic, no-LLM** plan-requirement coverage check and stores the result
on the PRD as the `plan_coverage` record. It is computed at decompose and
recomputed when the plan's stories or tasks change (see
[after you change the plan](howto/plan-coverage-filters.md#after-you-change-the-plan)). It is a function of the spec text and
the plan text — the same inputs always produce the same report — so nothing
about it varies from run to run the way a model judgment would.

**What the report contains.** The settings the PRD was pinned to (gate `mode`
and `plan_coverage_min_ratio` when the report was computed), the report (the covered /
missing / weakened requirement counts and each unmatched requirement with its
verdict — `covered`, `missing` or `weak`), any **structural findings** (a
dangling `DependsOn`, a dependency cycle, a plan entry with no file provenance,
a step with no verification reason, a bad tracker-ID name, a write task that
declares no files, or a read-only task that is neither verifiable by script
nor by report), and — when one
exists — the operator `ack` `{by, at, note, fingerprint}`.

**How the `unresolved_file` finding is determined.** File-reference
recognition is deliberately conservative so plan prose is not mistaken for
paths:

- **Bare file names resolve by tree search.** A bare name (no directory
  component, e.g. `executor.go`) passes when a file with that base name exists
  *anywhere* under the project tree — it does not need to sit at a specific
  directory.
- **A file name is one piece, up to the first space.** Names are extracted
  from the spec and the plan as single tokens, so a path broken across a line
  or written as a truncated fragment (`docs/plans/2026-11-16-re`) is read as a
  name of its own. A fragment is a different name from the full path: the
  file-list matching is by exact name, so declaring the full path elsewhere in
  the plan does not satisfy it, and unless something creates the fragment as
  written it is still reported. This is why both planning prompts carry the
  fixed full-file-path rule (see
  [the decompose-lint how-to](howto/automaton-decompose-lint.md#the-full-file-path-rule-is-always-enforced-too)).
- **Prose is not a file.** Tokens without a known file extension, dotted code
  identifiers (`json.Unmarshal`, `GuardrailVerdict.Issues`) and
  slash-separated prose lists (`absent/null/empty`, `task/story/PRD`) are not
  treated as file references and never surface as `unresolved_file` findings.
  A slash-separated token counts as a path only if its last segment carries a
  known file extension or its first segment names an existing directory.
- **Untracked runtime files are ignored.** Runtime artifacts such as
  `output.log` (like other `*.log`, `*.pid`, `*.tmp`, `*.out` files) are not
  flagged when they are absent from the tree — they are usually produced at
  run time, not checked in.
- **Declared outputs count as existing.** A file listed in the `FilesGenerated` of the same task, or of any task in the referencing story or an
  earlier story, satisfies the reference — the plan may name a file a task is
  about to create. (A file a *later* task generates still counts as a miss at
  the earlier reference point.)
- **Real gaps are still reported.** A file path under an existing directory
that does not exist in the tree and is not generated by any same-or-earlier
task or story is still flagged as `unresolved_file`, so genuinely broken file
references keep failing the report.

**The `write_task_without_files` finding.** A task whose title starts with a
write verb — `Write`, `Add`, `Update`, `Create`, `Fix`, `Bump`, `Implement`,
`Document`, `Register`, `Wire`, `Make`, `Move`, `Replace`, `Rename`, `Extend` or
`Remove` — is expected to change files, so its `files` list must say which. The
finding is raised when all of these hold:

- the first word of the title is one of those write verbs;
- the task's `files` list is empty (the generated-files list does not count; it
  is verification output, not a declaration of what the task changes);
- the first non-empty line of the task spec does not begin with `READ-ONLY:`;
- the task is not a smoke or final-gate task, and its title does not contain
  one of the gate phrases `final gate`, `stability gate`, `suite run`, `eval`,
  `install` or `investigation` (whole words, matched on the title only).

To fix it, either add the files the task will change to its `files` list, or make
the first line of the spec `READ-ONLY:` when the task really changes nothing. Put
a reason after the marker; the check looks only at the marker, so the reason is
for the reader and is not enforced. In `block` mode the finding blocks approval like any other
finding, and the operator clears it with the existing acknowledgement path
below, with a note. In `warn` mode it is stored and shown while approval
proceeds, and `off` records it only. See
[autonomous planning](howto/autonomous-planning.md#declaring-files-for-write-tasks)
for the planner side.

**A report fails in two ways**, and both stop approval in `block` mode:
the covered/extractable requirement ratio is below `plan_coverage_min_ratio`, or
any structural finding is present (findings fail the report regardless of ratio).

**The three modes** (`autonomous.plan_coverage_check`, default **block**):

| Mode | Behavior on a failing report |
|---|---|
| `block` (default) | Approve is **blocked** until the operator acknowledges that exact failing surface. |
| `warn` | The failing report is stored and shown on the PRD; **approval proceeds**. |
| `off` | No gating; the report is still recorded for visibility. |

**Reading the stored report on a `needs_review` PRD.**

```sh
# CLI — pretty-print the stored plan_coverage record
# (mode, min_ratio, report, findings, ack)
datawatch autonomous prd-coverage <id>

# REST — full PRD detail carries the plan_coverage field
curl -sX GET http://localhost:7433/api/autonomous/prds/<id>?detail=full

# MCP — the full detail exposes the plan_coverage record
autonomous_prd_get(id="<prd-id>", level="full")
```

In the **PWA**, open the PRD; the coverage panel shows the status line —
"Plan covers the spec requirements" (pass), "Plan coverage below threshold —
warning mode" (`warn`), or "Plan coverage below threshold — blocked mode"
(`block`) — next to the covered/missing requirement list and any findings.

**warn vs block in practice.** In `warn` mode you see the same failing report
in the panel, but Approve is enabled and the PRD moves on — the coverage gap is
informational. In `block` mode the same report locks Approve: the panel shows
the failing surface and an **Acknowledge** control instead of letting Approve
through. `off` behaves like `warn` but the report is purely for the record.
Lane fill honours the same lock: a `needs_review` Automaton whose stored
record fails in `block` mode without a covering acknowledgment is refused the
ready slot as `plan_coverage_blocked` — it is not started and left stuck at the
gate, and lane fill never acknowledges on the operator's behalf.

**Clearing a block.** Edit, add or remove stories or tasks so nothing fails
(the report is recomputed), decompose again, or acknowledge the report.

**Acknowledging a failing report (the `block`-mode override).** To unblock
Approve without fixing the plan, an operator acknowledges the *exact* failing
surface. Every surface requires a **non-empty note** (the justification) and an
actor identity. The ack is **bound to the stored report's fingerprint** — a
stable hash of the unmatched requirements + findings at the time it was recorded —
so it cannot silently cover a *different* failure surface: if the plan changes
after an ack, the fingerprint no longer matches and a fresh ack is required.

```sh
# CLI — note is required (non-empty); actor defaults to "operator"
datawatch autonomous prd-ack-coverage <id> --actor alice --note "step 3 covers this via the shared helper, acknowledged for this release"

# MCP — id + non-empty note
autonomous_prd_plan_coverage_acknowledge(id="<prd-id>", note="...")
```

```sh
# REST POST
# -H "Authorization: Bearer <token>" -H "Content-Type: application/json"
curl -sX POST http://localhost:7433/api/autonomous/prds/<id>/plan_coverage/acknowledge \
  -d '{"actor":"alice","note":"acknowledged for this release"}'
```

In the **PWA** the PRD coverage panel exposes an **Acknowledge** control: type
the note, submit, and the panel switches to "Acknowledged: <actor> — <note>".
Approval is then allowed.

**Why this is deterministic (no LLM).** The coverage check and the structural
findings are pure string-level functions of the spec and the plan: no model
call, no filesystem access, no clock in the verdict. That means the report on a
`needs_review` PRD is exactly reproducible — reading it again, or re-running the
decompose from the same spec + plan, gives the same covered/missing/weakened
counts, the same findings, and the same fingerprint. The only judgment in the
flow is the operator's own acknowledgement, which is why that step requires an
actor and a non-empty note and is pinned to the failing surface.

**Changing the settings.** Both keys are hot-applied (no restart) and reachable
on every parity surface that carries `autonomous.*` config: YAML `config.yaml`,
REST `PUT /api/config`, REST `GET/PUT /api/autonomous/config`, MCP
`autonomous_config_set`, CLI `datawatch config set autonomous.plan_coverage_check=…`
/ `autonomous.plan_coverage_min_ratio=…`, comm `configure
autonomous.plan_coverage_check=…`, and the PWA Settings fields. A report is
pinned to the settings **in force when it was computed** (at decompose, or at
a later change to the plan's stories or tasks): changing a mode or ratio alone
does not re-evaluate a stored report and does not undo an ack. The ack is bound
to the report's fingerprint, not to the live settings.

### Plan coverage filters

**Why the filters exist.** Before the filters, every plan's coverage report
carried 20 to 50 findings for files the plan itself creates — new source
files, tests, docs — plus scattered words from the spec that the extractor
counted as missing requirements. Every plan therefore needed a manual
acknowledgement for noise instead of for real gaps. Two filters remove the
two kinds of noise. Both are **on by default**, both only shape what the
gate *reports*, and neither hides a finding that is genuine.

**Filter 1 — a file the plan creates is not a missing file**
(`autonomous.plan_coverage_suppress_created_files`, on by default). A file
that a task's title or spec says it creates, adds, writes or generates, or
that is new in the plan's own file list, is not reported as a missing file:
it is the plan's own output, not a reference to something that should
already exist. The allowance has one limit — the file's parent folder has
to exist or be created by the plan. A path whose parent folder does not
exist and no task creates still produces the missing-file finding, so a
reference into a folder that nothing builds is never silently skipped.

**Filter 2 — only scoped sentences count as requirements**
(`autonomous.plan_coverage_scoped_requirements`, on by default). The gate
extracts requirements from the sections named by
`autonomous.plan_coverage_requirement_sections` (default: the **scope** and
**constraint** sections), and within those sections a path or config key
counts only through the numbered item, obligation sentence or test sentence
that holds it. Loose file names, backend names and quoted phrases no longer
count as requirements by themselves, and a sentence shorter than
`autonomous.plan_coverage_min_requirement_chars` characters (default 30) is
dropped before the ratio is computed. A spec that carries none of the named
sections falls back to the whole spec, so the filter never shrinks a spec
that did not label its sections.

**The four settings.**

| Key | Default | Meaning |
|---|---|---|
| `autonomous.plan_coverage_suppress_created_files` | on | A file a task says it creates, adds, writes or generates, or that is new in the plan's own file list, is not a missing-file finding while its parent folder exists or is created by the plan; a path in a folder nothing creates is still a finding. |
| `autonomous.plan_coverage_scoped_requirements` | on | Requirements are extracted only from the sections named by `autonomous.plan_coverage_requirement_sections`; a path or key counts only through the sentence that holds it; a spec with none of the named sections falls back to the whole spec. |
| `autonomous.plan_coverage_requirement_sections` | `scope,constraints` | The comma-separated section names whose sentences count as requirements. Names are trimmed and lowercased, duplicates and blanks are dropped, and an empty list restores the default. |
| `autonomous.plan_coverage_min_requirement_chars` | `30` (0 or negative reads 30) | The shortest sentence, in characters, that counts as a requirement; shorter sentences are dropped from the report. |

**The five access methods** (same surfaces as the gate mode and the minimum
ratio):

| Method | How (one key shown; the same shape works for all four) |
|---|---|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `plan_coverage_suppress_created_files: false` (or `plan_coverage_scoped_requirements`, `plan_coverage_requirement_sections`, `plan_coverage_min_requirement_chars`) |
| **CLI** | `datawatch config set autonomous.plan_coverage_suppress_created_files=false` |
| **Web UI** | Settings → General → Autonomous → the four *Plan coverage: …* rows (two toggles, the section-name text row, the shortest-requirement number row) |
| **REST API** | `PUT /api/config` with the `autonomous.<key>` dot-path, e.g. `plan_coverage_min_requirement_chars: 60`; `GET /api/autonomous/config` shows the current values |
| **Comm channel** | `configure autonomous.plan_coverage_suppress_created_files=false` |

**Where to see it.**

| Where | What |
|---|---|
| Web UI, plan coverage panel | The status line, the covered/missing requirement list, the findings, and the *suppressed* counts — the created-file findings and the requirements each filter withheld — with the filters the report was computed under. |
| Web UI, Settings | The four *Plan coverage: …* rows and their help links. |
| REST | `GET /api/autonomous/prds/{id}/plan_coverage` — the stored record with the `suppressed` counts and the pinned `filters`. |
| MCP | `autonomous_prd_plan_coverage_get` — the same stored record. |
| CLI | `datawatch autonomous prd-coverage <id>` — the mode/ratio it was pinned to, the report, the findings, the suppressed counts and the ack (if any). |
| Chat | `autonomous plan-coverage <id>` — the same read on the comm channel. |

**Facts that keep the report honest.**

- The suppressed count is shown on the plan — panel, CLI, REST and MCP — so
  you always see how much the filters withheld. It is **not** part of the
  acknowledgement fingerprint: an acknowledgement of a genuine failing
  surface stays valid when only the suppressed count or the filter
  settings change.
- The record pins the filters at compute time, exactly like the gate mode
  and the minimum ratio: the stored report carries the four setting values
  it was computed under, so a config change after the fact cannot
  re-interpret an already-stored report.
- A genuine finding uses the same acknowledgement path as before: a finding
  the filters did not suppress still blocks Approve in `block` mode and is
  cleared only with the actor and a non-empty note, bound to the report's
  fingerprint.

**Turning a filter off.** Both booleans are on when the key is absent: set
`autonomous.plan_coverage_suppress_created_files` to `false` to report
missing files again with no allowance, and
`autonomous.plan_coverage_scoped_requirements` to `false` to extract
requirements from the whole spec again (with the standalone-token pass
restored). Tighten or widen what counts as a requirement with
`autonomous.plan_coverage_requirement_sections` (an empty list restores
`scope,constraints`) and `autonomous.plan_coverage_min_requirement_chars`
(0 or negative restores 30). All four apply the **next time a report is
computed** (decompose, or a change to the plan's stories or tasks): until
then a stored report keeps the values it was computed with.

### Session idle timeout (autonomous.session_idle_timeout_seconds)

This bounds how long one autonomous worker or verifier session may sit
idle before datawatch gives up on it. The default is 900 seconds (15
minutes).

- **What it watches:** a worker task session or a verifier one-shot
  session whose state is `waiting_input` or `idle` and that has no live
  child process.
- **When it fires:** the session has stayed in that state with no live
  child process for longer than the bound.
- **What you see:**
  - a datawatch alert for the session;
  - the task failure reason `session idle without completion`, naming
    the session id, backend and model;
  - the task is retried through the existing `auto_fix_retries` budget.
    Once that budget is spent, the task stays failed like any other
    failed task.
- **Setting it:** `autonomous.session_idle_timeout_seconds` in
  `config.yaml`, or through the web settings card, the REST
  `autonomous.*` config endpoints, or the MCP `autonomous_config_set`
  tool. A value of `0` means "use the default 900".

```yaml
autonomous:
  session_idle_timeout_seconds: 900
```

### Descendant-only stall bound (autonomous.descendant_stall_seconds)

This bounds how long a pi backend worker may show no sign of life while
its only liveness is a work child it started. The default is 2700 seconds
(45 minutes). It only applies to one-shot `pi` workers — a `pi` run writes
nothing to its log until it finishes, so the usual log-based stall check
does not reach it, and the exit-silence check does not cover the case
where the runner has exited but a child it started (a build, a test) is
still alive.

- **What it watches:** a running worker attempt for which the descendant
  process tree is readable, where a live descendant of the work is present,
  and the last write to the session log, and the newest file in the
  worker's working directory, both older than the bound. Any newer
  evidence resets the clock.
- **When it fires:** the live descendant count stays above zero while the
  most recent log write and workdir file are both older than the bound.
- **What happens when it fires:**
  - the attempt's session is ended by the descendant-only stall detector;
  - the work descendants that attempt was waiting for are cleaned up:
    they get a 5-second grace period, then a real kernel signal, and only
    where the process still carries the identity it was recorded with —
    a recycled process id is never signalled. Which ones needed the
    escalation, and which stayed alive, are recorded on the task along
    with the pane tail;
  - a `Task worker descendant-only stall` alert fires naming the PRD,
    the task and the measured reason, and the attempt ends as an
    infrastructure failure;
  - the task is retried through the existing `auto_fix_retries` budget,
    and stays failed like any other failed task once that budget is
    spent.
- **Setting it:** `autonomous.descendant_stall_seconds` in `config.yaml`,
or via any other settings surface (settings card, CLI `config set`,
comm channel `configure`, REST config `PUT`, MCP `autonomous_config_set`).
A value of `0` or below means "use the default 2700" — the setting
can never be accidentally disabled.

```yaml
autonomous:
  descendant_stall_seconds: 2700
```

### Worker idle nudge (autonomous.worker_idle_nudge_seconds, autonomous.worker_idle_nudge_stall_seconds)

A claude-code worker that finishes a turn without printing its completion
marker gets one nudge before the session idle timeout applies.

- **`autonomous.worker_idle_nudge_seconds`** (default 180): how long the
  worker may sit idle with no output before it is nudged once. Only work
  children block a nudge: a process the worker's runner started, such as a
  build or a test run. The runner itself, and the session's own channel and
  MCP servers, do not block it, so an idle worker that has only its own
  servers running is still nudged.
- **Adopted sessions:** a worker adopted after a daemon restart is nudged on
  the same schedule and under the same work-child rule as a fresh one.
- **`autonomous.worker_idle_nudge_stall_seconds`** (default 600): how long,
  counted from the nudge, the worker may stay silent before it is treated as
  stalled and retried through the existing `auto_fix_retries` budget.
- **Visibility:** each nudge is recorded on the task (`nudge_events`,
  `nudge_count`). Each `nudge_events` entry carries `session_id`, the session
  the nudge was typed into, and `outcome`: `sent` when it is typed, then
  `answered` (the worker printed its completion marker or fresh output
  followed) or `stalled` (the worker stayed silent past the stall window).
  `autonomous_status` reports `nudges_total`, `nudge_tasks` and
  `nudges_by_backend`.
- **Wait-start line:** when a claude-code worker finishes its turn, the
  journal gets one `post-turn wait start` line with the session, the task,
  the backend family, `nudge applies=yes|no|pending` (`pending` while the
  session is not yet visible), the nudge and stall windows, the session idle
  limit and `persisted nudge=true|false`. Example:
  `[autonomous] post-turn wait start: session <session> task <automaton>/<task>: backend family claude-code, nudge applies=yes, nudge window 3m0s, stall window 10m0s, session idle limit 15m0s, persisted nudge=false`.
- **Nudge and outcome lines:** `idle worker <session> task <automaton>/<task>: nudge N sent after D idle`
  when the nudge is typed, then `nudge answered by completion marker`, `nudge answered by new output`
  or `nudge answered by session completion`. A stall logs `still silent for D after nudge; ending session for retry`.
- **Idle-detector end reason:** when the session idle detector ends a worker,
  the end reason finishes with the nudge history of that session: `no nudge sent`,
  or `nudge N sent at <time>, outcome <sent|answered|stalled>`. An event with no
  outcome yet reads as `sent`.
- **Nudge window not shorter than the idle limit:** while the session idle
  detector is on, if `worker_idle_nudge_seconds` is not smaller than the
  session idle limit, each wait logs one `post-turn wait warning` line at its start. The idle
  detector can then end the worker before the nudge is sent. Lower the nudge
  window, or raise the idle limit, to clear it.
- **Effective values on the config read:** `GET /api/config` (the `autonomous`
  section, also MCP `get_config` with `section: autonomous`) returns two
  read-only keys, `worker_idle_nudge_effective_seconds` and
  `worker_idle_nudge_stall_effective_seconds`, the windows the daemon applies.
  Unset or non-positive settings read as the defaults (180 and 600).
- **Setting them:** `config.yaml`, the web settings card, `PUT /api/config`,
  MCP `autonomous_config_set`, or the `configure` chat command. Hot-applied;
  `0` means "use the default".

```yaml
autonomous:
  worker_idle_nudge_seconds: 180
  worker_idle_nudge_stall_seconds: 600
```

See [howto/autonomous-recovery](howto/autonomous-recovery.md).

---

## Autonomous Plan Review before approval (optional, off by default)

An optional second opinion sits between decompose and your approval:
a one-shot, non-interactive LLM judge looks at the Automaton's plan (spec vs.
decomposed stories/tasks) and records a verdict on the Automaton. **This is
off by default** — with the keys unset, datawatch behaves exactly as
before: no LLM verdict call, no effect on approval.

**Keys** (all under `autonomous:`):

| Key | Default | Meaning |
|-----|---------|---------|
| `plan_review_backend` | `""` (off) | LLM that does the review. Any configured LLM, same rules as `planning_backend`. |
| `plan_review_model` | `""` | Model for the reviewer; empty = the backend's own default. |
| `plan_review_mode` | `""` (= off) | `off` / `warn` / `block`. Unknown values are a config error — a typo cannot silently disable a gate. |
| `smoke_verification_backend` | `""` | LLM that verifies the plan's own smoke task (see below). Empty = no split. |
| `smoke_verification_model` | `""` | Model for that verifier; empty = backend default. |

Set them any surface: `~/.datawatch/config.yaml`, REST `PUT /api/config`
(dot-path keys), MCP `autonomous_config_set`, comm channel
`configure autonomous.plan_review_mode=warn`, CLI
`datawatch config set autonomous.plan_review_mode warn`, or the PWA
Settings (Autonomous section).

### Modes

- **off** (default): the review does not run; nothing is recorded; approval is unaffected.
- **warn**: the review runs after decompose; the verdict (`ok`, findings,
  summary, cost/tokens) is recorded on the Automaton and shown in the PWA, REST
  and MCP; approval is always still allowed — the verdict is advisory.
- **block**: a verdict with `ok: false` refuses `approve`
  (`POST /api/autonomous/prds/{id}/approve`) with the finding categories
  and the reviewer's summary. Approval stays refused until the verdict is
  **replaced** — re-run the review until it passes, or re-decompose. There
  is no force-approve bypass: the point of block mode is that the gate
  works.

### What the reviewer sees and judges

The reviewer gets a **bounded projection** of the plan — the spec plus
story/task titles, task specs, dependencies, kinds and verification
scripts, each field length-capped (it never sees the whole repository).
It judges: faithfulness to the spec, completeness (nothing important
missing), task size/verifiability, dependency ordering, acceptance
criteria that can actually be checked, and in/out-of-scope work. It
reports findings only — it does not re-plan. Each finding carries a
bounded category (`missing`, `weakened`, `too_large`,
`wrong_dependency`, `fragile_verification`, `out_of_scope`) and one
actionable sentence; `high` severity is the approval-blocking grade.
The Automaton content goes to the reviewer inside a neutralized data block so a
spec string cannot inject instructions into the prompt.

### Reviewer outage — record only, never block

If the reviewer call fails or returns an unparseable verdict, the
recorded verdict carries `reviewer_failed: true` (the PWA shows an error-
styled "reviewer failed — outage, not a plan failure" panel). In every
mode, an outage verdict **never blocks approval**: the reviewer's
availability must not wedge your approval gate. Re-run the review once
the backend is back.

### Re-running (works in every mode)

- **PWA**: the re-run button in the Automaton detail's plan-review panel.
- **REST**: `POST /api/autonomous/prds/{id}/plan-review` (body
  `{actor?, note?}`; the response is the updated Automaton with the new
  verdict).
- **MCP**: `autonomous_prd_plan_review`.
- **Comm channel**: `autonomous plan-review <id> [note]`.
- **CLI**: `datawatch autonomous prd-plan-review <id> [note]` (alias `plan-review`).

Only the **latest verdict counts** — a re-run or a re-decompose *replaces*
the previous one, so a blocked Automaton unblocks itself as soon as one review
run passes. In mode `off` a re-run is a no-op that returns the Automaton as
stored. Each verdict also appends a `plan_review` decision row to the Automaton's
decision log (the PWA decision list shows it with the reviewer's
summary) and emits an SSE update on the Automaton channel.

### Reviewer cost and tokens

The verdict records `est_cost_usd`, `tokens_in` / `tokens_out` when the
backend reports spend (one-shot backends usually don't — the fields are
0 in that case); the automation budget policy reads these off the verdict
for Automaton-level cost accounting. The PWA shows the line
"cost: $… · in/out tokens" only when present.

### Smoke / final-gate verifier split

When the plan contains a task **that is itself the smoke verification**,
decompose tags it `kind: "smoke"` (the terminal verification task is
`kind: "final_gate"` and runs the script itself). The judge for that smoke
task can be a *different* LLM — the verifier — set via
`autonomous.smoke_verification_backend` / `..._model`. These two keys are
the **default surface only**: an explicit per-task verifier
(`set-task-verification-llm`, including a deliberate `""` clear) always
wins and survives re-decompose (the bulk apply never clobbers a filled
slot). Titles like "smokescreen" are not smoke tasks — matching is
word-boundary (`smoke`, `final gate`, `final-gate`) plus the explicit
`kind` tag. The PWA shows a kind chip + the resolved verifier LLM on
those tasks.

### Mobile parity

Android/iOS equivalents (verdict panel, re-run button, long
approve-rejection toast, the three settings fields, task kind chips) are
tracked in [dmz006/datawatch-app#266](https://github.com/dmz006/datawatch-app/issues/266).


### Session start confirm timeout (autonomous.session_start_confirm_seconds)

This bounds how long a claude-code autonomous session may sit in
`waiting_input` with no sign of work after it has started. The default
is 120 seconds (2 minutes). It exists because a session whose process is
alive but that never actually begins working looks healthy to the plain
idle detector and would otherwise sit there indefinitely.

A sign of work is any of: an assistant turn, a tool call in progress or
finished (including a spinner), a process the worker started, a change in
the pane, or a channel event after the task was delivered. Assistant output
is not the only proof. A worker in one long silent tool call is not ended.

- **What it watches:** a claude-code task session that has started (the
  process is running) but shows no sign of work — it is still in
  `waiting_input` instead of getting to work.
- **When it fires:** the session stayed in that state with no sign of work
  for longer than the bound. The clock restarts at each sign of work, so a
  worker whose tool line or spinner is still on screen is not ended.
- **Launched and adopted workers:** one clock serves both. It is measured from
  the last evidence of life (its last update, channel event or log write), not
  from the moment the daemon adopted the worker. A worker the daemon launched
  has no evidence of life until its first sign of work, so its clock starts at
  the first check that finds it silent.
- **While a tool call runs:** the session shows as `running` (the busy
  probe), not `waiting_input`, while the pane shows the agent working.
- **What you see:**
  - a datawatch alert naming the session, with the last 20 lines of the
    session transcript included so you can see why it never got going;
  - the task failure reason `session never started`.
- **Start-failure budget:** up to 2 start failures are retried
  automatically before the task stays failed and is left for an operator.
  This budget is separate from `auto_fix_retries`, which covers retries
  after the verifier rejects finished work.
- **Setting it:** `autonomous.session_start_confirm_seconds` in
  `config.yaml`, or through the web settings card, the REST `autonomous.*`
  config endpoints, the MCP `autonomous_config_set` tool, the
  `datawatch config set` CLI, or a comm channel
  (`configure autonomous.session_start_confirm_seconds=<seconds>`). A value
  of `0` means "use the default 120".

```yaml
autonomous:
  session_start_confirm_seconds: 120
```

---

## Tag browser settings (autonomous.tags)

The **List / Tiles / Compact** toggle, the **Group by** select, the collapsed
groups and the show-more paging on the Automata and Automation lists are
browser-only: they are kept in local storage on each device and are not
daemon settings. Nothing under `autonomous.tags` controls them, and they
are not in `GET /api/config`. To reset them, clear the site data for the PWA
(keys `dw_list_mode_<scope>`, `dw_list_group_<scope>`, `dw_list_collapsed_<scope>`).
See [howto/automata-tags.md](howto/automata-tags.md#display-mode-and-group-by-automata-and-automation-lists).

The Sessions page follows the same rule (`cs_sessions_view_mode`, `cs_sessions_saved_views`, the lineage-tree flag `cs_session_tree_view`, the **Status** chip set under `cs_session_state_chips` and the **Backend** chip set under `cs_session_backend_sel`; a single status pick stored by an older build under `cs_session_state_chip` is read in as that one chip; `cs_sessions_collapsed_groups` for folded groups): no daemon setting. A stale or malformed saved value (left over from an older version or hand-edited local storage) never breaks the page: each saved Sessions setting is validated when read, and an unrecognized value is dropped and the default applies, so no site-data reset is needed. With no grouping, a saved tree flag applies to **List** only and choosing any mode from the **List / Tiles / Compact** view mode buttons clears it, so Tiles and Compact never look like List; if a device still shows list rows in those modes, hard-reload the PWA onto the current build, and clear `cs_session_tree_view` in the site data only as a last resort. Grouped by **node** or **Automaton**, it makes one extra read-only call to `/api/sessions/aggregated` to place federation peers' sessions under their own node; if peers look missing there, check the peer connection (`datawatch federation peer list`) rather than a setting. See [howto/sessions-tiles-and-grouping.md](howto/sessions-tiles-and-grouping.md#the-node-axis-in-the-web-ui).

The Automata list has two views. The **attention view** shows the Automata that
need an operator now; the **tag browser** shows the tag tree, with a count per
tag. The `autonomous.tags` block sets which view opens first, which statuses
count as needing attention, how selected tags combine, and how the shared tag
registry syncs between federated daemons.

| Key | Default | What it does |
|---|---|---|
| `autonomous.tags.default_view` | `auto` | `auto` opens the attention view when at least one Automaton needs attention, otherwise the tag browser. `attention` always opens the attention view. `tags` always opens the tag browser. |
| `autonomous.tags.attention_statuses` | `[blocked, needs_review, paused]` | The Automaton statuses that place an Automaton in the attention group. Valid statuses are `draft`, `planning`, `needs_review`, `approved`, `revisions_asked`, `running`, `completed`, `rejected`, `cancelled`, `archived`, `blocked`, `failed` and `paused`. Any other entry is refused; an empty list takes the default statuses. The default includes `paused`, so a paused Automaton is in the attention group unless you remove it from the list. An Automaton with a task held for operator review is in the attention group whatever the list says. |
| `autonomous.tags.default_match_mode` | `any` | How several selected tags combine. `any` widens the list to Automata carrying at least one selected tag. `all` narrows it to Automata carrying every selected tag. |
| `autonomous.tags.direct_counts_visible` | `false` | When `true`, each tag shows its direct count (Automata tagged with that tag itself) as a tooltip beside its subtree count. |
| `autonomous.tags.registry_keeper` | `""` | The federation peer name of the daemon that keeps the shared tag registry. Empty means standalone: this daemon keeps its own tags and nothing syncs. Set it to this daemon's own name to keep the registry, or to another federation peer's name to follow that keeper. Both take effect at once, with no restart. |
| `autonomous.tags.registry_sync_seconds` | `30` | How often, in whole seconds, the shared tag registry syncs with the keeper. Minimum 5. |

**Access methods**

| Method | How |
|--------|-----|
| **YAML** | Edit `~/.datawatch/config.yaml` → `autonomous:` → `tags:` (the six keys above) |
| **CLI** | `datawatch config set autonomous.tags.<name> <value>`; read one with `datawatch config get autonomous.tags.<name>` |
| **Web UI** | Settings → General → Automata → "Autonomous Automata planning" card → **Tag browser** group |
| **REST API** | `PUT /api/config` with `{"autonomous.tags.<name>": <value>}`; read with `GET /api/config` (the values sit under `autonomous.tags`) |
| **Comm channel** | `configure autonomous.tags.<name>=<value>` |
| **MCP** | `config_set` with key `autonomous.tags.<name>` (requires `mcp.allow_self_config=true`) |

Every key is settable on every surface above. An invalid value is refused on
every surface with the same message, for example
`autonomous.tags.default_match_mode: must be any or all`, and nothing is written.

```yaml
autonomous:
  tags:
    default_view: auto
    attention_statuses: [blocked, needs_review, paused]
    default_match_mode: any
    direct_counts_visible: false
    registry_keeper: ""
    registry_sync_seconds: 30
```

**Shared registry state on disk.** A peer keeps the last copy of the keeper's
tags in `tag-registry.json` in the autonomous data directory, so a restart does
not lose the copy a stale peer is showing. The keeper's own tags stay in the
normal `tags.jsonl` store. The registry needs the keeper to be a federation peer
of the daemon that follows it; a keeper name that is not a federation peer leaves
the follower stale. See [howto/automata-tag-registry.md](howto/automata-tag-registry.md)
for the operator steps and [flow/tag-registry-sync-flow.md](flow/tag-registry-sync-flow.md)
for the sync paths.

**Sessions Tags filter (display-only).** The PWA's Sessions page keeps its tag
filter in the **Filters** sheet. Each tag is one chip under its axis group
(Kind, Role, Lane, Compute node, Project, Your tags, Other), with a search box
and a **Show all** control; the per-Automaton, per-stage and per-task tags
have no chip (an Automaton is picked from the **Find an Automaton** picker),
and the selected tags — together with the picked **Status** and **Backend** chips — show as removable chips in the row above the list, with a **Clear all** that empties all three groups at once (both the **Status** and the **Backend** chip groups are multi-select sets: several picks match any of the picked values, a second tap on an active chip removes exactly that one, and the group's **All** chip clears the whole group). Every chip
and picker item leads with the readable name — operator tag name, project or
folder name, node name, Automaton title — with the id only as small secondary
text, and **unnamed** with the id when a name cannot be resolved; a raw id is
never the primary text and filtering keys on the tag's value as before. The
**Compute node** group is per node: one entry per local host (under its real
hostname) or federated peer (under its registered peer name), built from the
sessions in the list rather than the tag inventory — a peer's sessions carry no
`compute:` tag at all and an alias of one host merges — and the entry is never
"local" or "all". Chip counts are the sessions in the list currently loaded in the browser, not the
`/api/sessions/tags` inventory counts, so a tag can show a smaller number than
the inventory. Session cards render per-record tags whose value is a bare id
(`automaton:xxxxxxxx` and friends) as the axis word alone — the chip reads
**Automaton** — with the full tag in the tooltip, so no card shows a raw id. This is a display-only change: it reads no `autonomous.tags`
key, changes no tag, stored selection or filter result, and needs no migration
or restart — a refreshed PWA shows the new filter. The tag filter rows
elsewhere are unchanged. See
[howto/sessions-tiles-and-grouping.md](howto/sessions-tiles-and-grouping.md#the-tags-filter)
and [howto/automata-tags.md](howto/automata-tags.md) for the operator view.

**Still to review (operator).** The Status/Backend multi-select behaviour described above is client-side PWA behaviour (`internal/server/web/app.js`), pinned by the PWA tests `app-sessions-filters-chips.test.js` and `app-sessions-filters-sheet.test.js`, but confirmed by code and tests only — the commits that shipped it record no live verification. Confirm on the build in use, in a running browser: pick two Status chips and the list keeps sessions matching *either* state; tap an active chip again and exactly that chip (and that state only) drops; **All** clears the group (active while nothing is picked); the same holds for the **Backend** group with the free-text search box untouched; the row above the list shows the picked Status and Backend values beside the selected tags, each removable with its ✕, and **Clear all** empties all three groups; and a device upgraded from an older build keeps its single stored status pick (it is read in as that one chip).

**Role list file.** At start the daemon reads `<data dir>/roles.json` if it
exists (roles of your own, added to the built-in ones). A file it cannot read
or parse stops the start with `open role list: ...`. No command writes this
file yet.

**Rules requests.** With the delivery check on, the daemon keeps
`<data dir>/delivery-rules/` (`rules_enabled`, `rules_start_mark.json`:
session IDs and rule version hashes, not rule text; not encrypted). If only
one of the two files is there, or the mark cannot be read, no rules request is
made and the log says `[delivery] rules: ...`. The first look after the
upgrade records the rules and makes no request, so nothing is typed into
sessions that are already running. Later, an edit of a registered project's
rules file makes a request for each running supervisor session in that
folder. A pause stops the typing, not the request. See
[Rules changes](howto/requests.md#rules-changes).

**Placement tags on every session start (operator check).** A session
started through `POST /api/sessions/start` (REST, the MCP `start_session`
tool or `datawatch session new`) now carries the full set of axes that
apply to it: the node it ran on — for a session that ran locally and
stored no node, the local node, so the tag reads `compute:local` — and
the backend, lane and project it records. A start with launch facts
(`launch_role`, `launch_kind`, `launch_stage`, `launch_automaton`) also
carries the recorded launch role, kind and stage and the Automaton (and
its Automation) it names; a role that is not in the
[role list](datawatch-definitions.md#role-list), or an unknown kind, is
refused with 400 before the session starts. Tagging is best-effort: a failure is logged
and the session stays usable without its tags. The daemon's start hook
applies the same stamp on its own start paths — scheduled starts and
comm-channel starts — so no start path is left with a partial set. A
session that belongs to no Automaton carries no `automaton:` or
`automation:` tag: the operator's supervisor session, started with
`launch_role: supervisor`, keeps `role:supervisor` plus compute, backend,
lane and project and nothing on the automaton axis. A restart re-runs
the same stamp: `RestartSession` and the restart path that reuses a
completed or failed session's ID now re-derive the tags from the
session's record, so a restarted session keeps the role, kind, stage and
automaton axes its record holds without a sweep; a restart that fails
changes no tags. An **existing session
with no recorded launch facts keeps exactly the tags it had before**:
the sweep's session pass falls back to the derivation it always used
(role and kind from the session name, no node fallback), so a pass over
such sessions leaves them unchanged and the daemon never invents an axis
the record does not carry. See
[howto/automata-tags.md](howto/automata-tags.md#stamping-re-stamping-and-the-startup-backfill)
for the axis list.

**Still needs your review — confirm on a live daemon:**

- **Old plain sessions stay as they are.** Sessions started before this
  change that carry neither an Automaton nor any system tag are left
  untouched by the tag sweep; the full set applies to sessions started
  from now on, and to existing sessions the sweep covers, rebuilt from
  their stored facts.
- **The `compute:local` value.** A local session that stored no node is
  tagged `compute:local` — on a new start and on a session that records
  launch facts. Confirm that naming is what you expect to see in
  filters, counts and the Sessions Tags menu.
- **The restart re-stamp.** Covered by unit tests, not yet seen on a
  live daemon: after restarting a session that records launch facts,
  confirm its tags match the record (role, kind, stage, automaton) and
  that a restart which fails leaves its tags untouched.
- **Roll-forward, never hand-edited.** If a session later gains launch
  facts, run `datawatch autonomous tags sweep --dry-run` first to see
  exactly which sessions would change, then the sweep without `--dry-run`
  to apply it — the tags are system tags and the registry refuses manual
  rename or delete of them.

---

## Quality gate (test baseline + regression check)

An Automaton can carry a quality gate: a test command that runs once as a
baseline before the first task, then again after each task. The gate compares
the two runs by failing test name and reports a regression, an improvement,
or no change. Set it per Automaton (`quality_gates` on the Automaton, or
`autonomous.default_quality_gates` for every Automaton that sets none).

**Where the command runs.** `test_command` is ONE shell string, run through
`sh -c` in the Automaton's project directory (the task's own directory when a
task sets one). Compound commands work, for example
`go test ./... && node --test internal/server/web/*.test.js`. The same
applies to `pipeline.quality_gates.test_command`. `timeout` is in seconds;
`0` means no limit.

### Valid and invalid runs

Every run is classified before it is trusted. A run is **invalid** when any
of these is true:

- **Could not start** — the project directory is missing, there is no `sh`,
  or the command string is empty.
- **Timed out** — the command was killed at the configured timeout.
- **Non-zero exit, no named failing test** — the run ended with an error but
  did not name a single failing test. That is a build, setup or environment
  problem (a missing generated file, a compile error), not a test failure.
- **No tests found** — the output held no recognizable tests.

A run that finished, found tests and names some failing ones is **valid**,
even when those failures were already there before the work started.

### What an invalid baseline does

The baseline is validated at two moments: when the gate is set (creating the
Automaton with a gate, or changing it later) and when the Automaton starts.
An invalid baseline is recorded on the Automaton as
`quality_gate_status: "invalid"` with the plain-language reason in
`quality_gate_invalid_reason`, plus a `quality_gate_invalid` entry in the
decision log, and the daemon logs a warning. Setting a usable command later
clears the stale verdict.

**An invalid gate never blocks.** From then on the gate only warns: it does
not fail a task, does not trigger an auto-fix retry, and is not counted as a
pass or a regression, whatever `block_on_regression` or `gate_disagreement`
say. An unusable run is always reported as an *invalid gate*, never as a
regression.

The web UI shows an amber "Quality gate invalid" badge with the reason on the
Automaton card and the Automata list row, and the Monitor's quality-gate card
gets an invalid line with the count.

### Regression: compared by test name

The gate compares the set of failing test *names*, not counts. A test that
fails now and did not fail in the baseline is a regression even when the
total number of failures is unchanged. Tests that failed in the baseline and
pass now are reported as `IMPROVED`.

A regression is **confirmed by one re-run** before it is reported:

- For a plain `go test` command, only the new failing tests are re-run, in
  their packages.
- For any other command (compound commands, `node --test`, `pytest`), the
  whole command is re-run once.

Only the tests that fail again, by name, count as the regression and are
listed in `failing_tests`. If none fails again the result is `STABLE` (an
intermittent failure, the kind the test-rerun gate records as `intermittent`).
If the re-run itself is unusable, the gate is invalid, not a regression.

### gate_disagreement (default `warn`)

When the task's own verifier **passed** but the gate found a confirmed
regression from a **valid** baseline, `autonomous.gate_disagreement` decides
what happens:

| Value | Outcome |
|---|---|
| `warn` (default) | The task completes. The disagreement is recorded on the task (`gate_disagreement`) and as a `gate_disagreement` decision-log entry, with a logged warning. |
| `block` | The task fails with a `gate_disagreement: …` error that names the new failing tests. It is not auto-fix retried. |

Only `warn` and `block` are accepted; any other value is rejected when it is
written (REST answers `400`). The policy applies to a valid-baseline
regression only. For an invalid gate the task still records
`gate_disagreement` with `gate_invalid: true`, and nothing is blocked under
either value. With `warn`, an Automaton whose `block_on_regression` is on
still fails the task and retries it as before.

### Setting gate_disagreement, per surface

| Surface | How |
|---|---|
| REST | `PUT /api/config` with `{"autonomous.gate_disagreement": "block"}`; read it back from `GET /api/config` (`autonomous.gate_disagreement`). `PUT /api/autonomous/config` accepts `gate_disagreement`. |
| MCP | `autonomous_config_set` with parameter `gate_disagreement` (`autonomous_config_get` returns it) |
| CLI | `datawatch autonomous config-set '{"gate_disagreement":"block"}'` (`config-get` shows it) |
| Comm | `configure autonomous.gate_disagreement=block` |
| PWA | Settings → General → Autonomous: "When the gate disagrees with a passing verifier" (warn / block) |
| YAML | `autonomous.gate_disagreement: warn` in `~/.datawatch/config.yaml` |

On the Automaton JSON (`GET /api/autonomous/prds/{id}`) look at
`quality_gate_status` and `quality_gate_invalid_reason`; on a task, at
`gate_disagreement` (`verifier_ok`, `gate_regression`, `gate_invalid`,
`policy`, `summary`) and `quality_gate_result`.

### Gate scope (`autonomous.default_quality_gates.scope`, `quality_gates.scope`)

Gate scope steers how much of the suite a gate task runs, independently of
the disagreement policy above. Values: `full` (the built-in default — the
configured command runs unchanged), `touched-plus-smoke` (the touched
packages plus their one-level importers, plus the smoke set) and `touched`
(touched packages plus one-level importers). An Automaton's unset scope
resolves to the global default, then to `full`; the resolved value and its
source (`automaton` / `global` / `default`) are recorded on the run as the
`scope` and `scope_source` fields of `quality_gate_result.scope_plan`
(see `docs/howto/quality-gate-scope.md`).

**Touched packages** are every package with a changed file; **importers**
are packages importing a touched package directly (second level is not
walked). The **smoke set** is `autonomous.default_quality_gates.smoke_packages`
(or the per-Automaton `quality_gates.smoke_packages`), falling back to the
built-in list in `internal/config` (aliased as
`internal/pipeline` for the planner): `./internal/autonomous/...`,
`./internal/config`, `./internal/pipeline`, `./internal/server/...`,
`./internal/mcp/...`, `./internal/observer/...`, `./internal/audit`,
`./internal/metrics`. The gate rewrites `go test <flags> ./...` to the
scoped package list; anything it cannot compute, and any command that is
not a rewritable `go test ... ./...`, falls back to the full command for
that run and is recorded in `scope_plan` (`full_reason` /
`fallback_reason`). Module-level files (`go.mod`, `go.sum`, `go.work`,
`go.work.sum`), changed files outside any Go package, a project with no
`go.mod` in its folder or above any changed file, and a mapping failure all
force the full run. `go vet` runs over the same package set and its
new findings count as regressions; pre-existing vet findings, and failures
in packages that did not run, do not.

Guarantees that hold at every scope:

- **The final gate task always runs the full suite** — the last
  non-terminal task of an Automaton (or any task tagged as the final gate),
  whatever the resolved scope is.
- **Failures that cannot be attributed are not reported as regressions** —
  the baseline and current run are both restricted to the same package set,
  so a pre-existing failure in a run-omitted package is not a new
  failing test. An invalid run (could not classify: startup failure,
  timeout, no named tests) is warn-only at every scope, exactly as it is
  at `full`.

**Where set and read (scope + smoke_packages):**

- **YAML** — `autonomous.default_quality_gates.scope` (string) and
  `autonomous.default_quality_gates.smoke_packages` (list of Go package
  patterns); load with an unrecognized scope value is refused. See
  `config.reference.yaml`.
- **REST** — `PUT /api/config` (both keys; `smoke_packages` accepts a list
  or a comma-separated string), read back from `GET /api/config`. Per
  Automaton: `POST /api/autonomous/prds/{id}/set_quality_gates` also takes
  `scope` and `smoke_packages` (anything other than the three values is a
  400; empty inherits the global/default), read back from
  `GET /api/autonomous/prds/{id}` (`quality_gates.{scope,smoke_packages}`).
  Every task that had a gate run carries
  `quality_gate_result.scope_plan` on `GET /api/autonomous/prds/{id}` and
  in every task list; see `docs/api-mcp-mapping.md` for the field list.
- **MCP** — `autonomous_config_set` takes `quality_gates_scope` and
  `quality_gates_smoke_packages` (both optional, forwarded only when
  supplied; unrecognized scope values are rejected); `autonomous_prd_set_quality_gates`
  takes `scope` and `smoke_packages`. See `docs/mcp.md`.
- **CLI** — `datawatch autonomous config-set
  '{"default_quality_gates":{"scope":"touched-plus-smoke","smoke_packages":["internal/pipeline"]}}'`;
  `datawatch autonomous config-get` shows both keys; `--help` names the
  example. There is no per-Automaton CLI flag — use REST or MCP.
- **comm** — `configure autonomous.default_quality_gates.scope=<value>` and
  `configure autonomous.default_quality_gates.smoke_packages=a/b,c/d` (both
  keys are listed in `configure help` / `configure list`); per-Automaton
  override with `autonomous set-quality-gates <id> [scope=...] [smoke_packages=a,b]`.
- **PWA** — Settings → General → the autonomous quality-gate card: a
  quality-gate-scope selector (empty = inherit, i.e. `full`) and a
  smoke-packages box (comma-separated, saved as a list); keys
  `autonomous.default_quality_gates.scope` /
  `autonomous.default_quality_gates.smoke_packages` (locale keys
  `settings_gate_scope`, `settings_gate_scope_hint`). Each Automaton's
  tasks render `scope_plan` under the task (locale keys
  `prd_task_gate_scope`, `prd_task_gate_scope_full`). There is no
  per-Automaton scope editor in the PWA — set it via REST, MCP or comm.

**In the datawatch source tree** the default stays `full` — the scoped
scopes are implemented, tested and surfaced on every surface above, but the
new default is not flipped until the operator confirms the suggested smoke
set in `docs/plans/2026-10-23-quality-gate-scope.md`.

**Mobile parity:** the mobile app does not render the new fields yet and
must not break on them; the brief is
`docs/plans/2026-10-23-datawatch-app-gate-scope-note.md`. See
`docs/parity-status.md` (the gate-scope row) for the tracked state.

Full walkthrough (scopes, override order, `scope_plan` fields, fallback
reasons, confirming the smoke set): `docs/howto/quality-gate-scope.md`.

### Pi worker observability (progress, heartbeat, loop detection)

Pi-based autonomous workers (interactive `pi` and the `pi-prompt` one-shot
backend) are watched through the worker's own session log. Pi writes that
log natively as a stream of JSON lines (its session JSON mode); datawatch
only ever *reads* it — it never parses the pane.

**Progress.** While a pi task is running, the wait loop re-reads the log
about every 30 seconds (`cmd/datawatch/progress_refresh.go` over
`internal/pilog`) and turns it into a progress snapshot: last event time,
assistant-turn count, per-tool call counts, the last tool call and its
arguments, the last text/thinking summary (truncated to 200 characters),
and token counts. That snapshot is what you see in the PWA PRD task
progress block and in the task objects of the REST/MCP PRD views (the
`progress` and `looping_warning` fields, present only on the task that
is running right now). Nothing here requires operator action; it exists
so a running pi worker can be told "working" from "stuck" without
opening the pane.

**Heartbeat.** Liveness is judged from the worker's own activity: the
log still being written (or its newest event being recent), a live runner
child process, a busy backend, or a recently changed file in the task's
work directory. When *none* of those signals of life is present for
longer than `autonomous.stale_task_seconds` (falling back to
`session.stale_timeout_seconds`), the worker is stopped as an
infrastructure failure (`worker stalled: no output, no children, no file
changes for N seconds (stale_task_seconds=...)`) and retried through its
existing `auto_fix_retries` budget — even though the pane may still show
output that looks like it worked. One-shot `pi-prompt` runs skip the
log-mtime part of this check by design: `pi --print` writes its log only
when it finishes, so the mtime gate would report false stalls; the other
signals still apply. `autonomous.session_idle_timeout_seconds` (above)
covers a different case — a session that went idle instead of dying.

**Stall evidence.** When a stalled pi worker is stopped, the stop is
recorded with the runner's evidence and the task error carries a summary
tail, for example `(pi exited with status 1; node gpu-box; model qwen3.8:27b;
last: ...)`, capped at 300 characters. The evidence is taken from the pane;
when the pane is empty (a one-shot `pi` run's pane is gone once it exits) it
is taken from the session `output.log` (last 40 non-empty lines, control
sequences removed). The task still matches the stalled error, so retries use
the same budget. See
[howto/autonomous-recovery.md](howto/autonomous-recovery.md#reading-why-a-worker-stalled).

**Loop detection and rescue.** A worker that repeats one action over and
over is caught at two levels, both from the same log:

1. **Streak warning (always on).** The same tool call with identical
   arguments seen unchanged across three consecutive ~30 s progress
   refreshes (about a minute of spinning) adds a `looping suspected`
   warning to the task. Arguments that evolve (a growing offset, new
   content) break the streak, so only genuine repetition trips it.
2. **Live detection (tunable).** The detector looks at the worker's last
   `autonomous.loop_detect_turns` assistant turns (default 3) and fires
   when that window shows **announcing without acting** (a turn claims a
   next action but calls no tool) or **repeating** the identical tool call
   with identical arguments. A finding triggers the loop rescue, once per
   loop: the finding is recorded, a `task.looping` event is emitted, the
   task carries a `looping` status, and — for an interactive pi worker — a
   corrective message is sent into the session; for a one-shot `pi-prompt`
   worker the run is stopped and retried with the loop hint attached.

**Settings.**

- `autonomous.loop_detect_turns` — the window N above. `0` turns loop
  detection **off** (the streak warning and the heartbeat keep working);
  positive N compares the last N turns; negative values are rejected at
  every write edge (REST, MCP, CLI, comm channel). Set it in `config.yaml`,
  through web settings (Settings → Autonomous card, "Worker loop
  detection window"), or `datawatch config set autonomous.loop_detect_turns 5`.
- `pi.thinking_level` — pi's own `--thinking` level, passed on every pi
  worker launch (pi-prompt one-shots and pi sessions). `""` (default) =
  don't pass the flag and use pi's model default; allowed levels are
  `off`, `minimal`, `low`, `medium`, `high`. Per-task, per-story and
  per-PRD thinking-LLM overrides ("Set LLM" / thinking-LLM rows) take
  precedence over this global default. Set it in `config.yaml` (`pi:`
  section) or web settings (Settings → *Pi (worker backend)* card).

```yaml
pi:
  thinking_level: ""        # off|minimal|low|medium|high; empty = pi model default
autonomous:
  loop_detect_turns: 3     # 0 = loop detection off; default 3
```

---

### Task attempt limits (autonomous.task_max_attempt_seconds, autonomous.task_no_progress_seconds)

Two optional bounds on a single autonomous task attempt. Both are off by
default (`0`); when enabled and exceeded, the worker is stopped and the
attempt fails, then the normal retry budget (`auto_fix_retries` / the PRD's
retry policy) handles a retry exactly like any other failed attempt.

- **`task_max_attempt_seconds`** — a hard wall-clock cap on one attempt,
  regardless of activity. If the attempt is still running when it expires,
  it is stopped with a max-attempt failure reason. Recommended: `5400`
  (90 minutes).
- **`task_no_progress_seconds`** — how long an attempt may go *without
  progress* before it is stopped. It fails with the text
  `no progress for N seconds: no output, no file changes, no commits`. A
  change in any of the following counts as progress:
  - terminal output growth;
  - a changed tracked or untracked file in the work directory (harness
    scratch files are ignored);
  - a new commit;
  - a live child process using CPU.

  Recommended: `1800` (30 minutes).

**Work is never discarded.** Before the worker is stopped, any
uncommitted work is saved to a ref (the same mechanism as
`preserve_attempt_work`), so the next retry can build on it instead of
starting from scratch.

**Setting them:** any of the usual autonomous config surfaces —
`config.yaml`, the web settings card, the REST `autonomous.*` config
endpoints, the CLI, the comm channel, or the MCP `autonomous_config_set`
tool.

```yaml
autonomous:
  task_max_attempt_seconds: 5400   # wall-clock cap on one attempt; 0 = off
  task_no_progress_seconds: 1800   # stop after N seconds with no output, file changes, commits, or CPU-using child; 0 = off
```

---

## Autonomous Prompt Injection Protection

When using autonomous PRDs with user-supplied specs (especially via federation peers, comm channels, or operator-created tasks), enable the injection guard to detect and optionally block known prompt injection patterns before they reach the LLM:

```yaml
autonomous:
  injection_guard: true       # log hits on every create/edit
  block_on_injection: true    # reject suspicious input with HTTP 400 (optional)
```

**Data-boundary tags** — regardless of the guard flag, all three LLM call sites (PRD decomposition, task verification, guardrail invocation) always wrap user-supplied content in `<user_data>` XML tags and prefix prompts with a security preamble that instructs the model to treat the content as data, not instructions.

**Federation trust notice** — when a PRD was submitted by a remote federation peer (`autonomous.owner_peer` is set), both the verifier and guardrail prompts include an explicit untrusted-origin notice. This applies automatically; no additional configuration is needed.

**Prometheus metric** — `datawatch_injection_guard_hits_total` counts all scanner hits (raised whether blocking or warn-only) for dashboarding and alerting.

---

## Undeclared Edit Mode (`autonomous.undeclared_edit_mode`)

> **Hardening note.** The checker's git runner now uses a fixed command prefix,
> an allow-list of subcommands and a root-resolved folder check (see
> [file-drift-guardrail.md](howto/file-drift-guardrail.md#how-the-checker-runs-git)).
> No setting changed. Operator review: a refused subcommand shows as
> `git subcommand ... not allowed` in the daemon log.

Every autonomous task, in direct and in worktree mode, is checked after
verification for **undeclared edits**: files the task's own worker
committed in `<pre-task SHA>..HEAD` that were clean before the task started
and are in neither the task's planned `files` nor its generated files. In
worktree mode, commits brought in from the base branch, what datawatch
itself wrote to ignore files and the rules file, and its tree lock
`.datawatch/tree.lock` are not reported, and a read-only task is not
checked (it shares the Automaton's worktree).
Pre-existing uncommitted files it swept in belong to `drift_mode` (see
[docs/howto/file-drift-guardrail.md](howto/file-drift-guardrail.md)), and a
file is never reported by both. The check never reverts or modifies
anything; it decides only what *happens* to the task:

| Value | Behavior on a finding |
|---|---|
| `off` | The check does nothing: nothing is recorded or alerted. |
| `warn` (default) | The finding is recorded on the task (`undeclared_edits`, lines summed across retries), appended as an `undeclared_edit_detected` decision, audited, logged and raised as a warn-level alert. The task continues and completes normally. |
| `block` | The task is set to **Blocked** with error `undeclared_edit: <files>` and the Automaton stops walking its tasks. |

Only `off`, `warn` and `block` are accepted. `PUT /api/config` and
`PUT /api/autonomous/config` reject anything else with HTTP 400; a bad value
that is stored another way (hand-edited YAML) resolves to `warn`, never `off`.

**How the checks run git.** The file drift check and this check run git read-only (`diff`, `log`, `show`, `rev-parse`) with `-c core.fsmonitor=false`, `-c core.hooksPath=` and `--no-optional-locks`, and `git diff` also gets `--no-ext-diff`, so a program that a project's own git configuration names (a file-system monitor, a hooks directory or an external diff program) is never started by the check. A project folder that is empty, contains a NUL byte, is relative, starts with a dash or is not an existing directory is refused (`invalid git directory`) and git is not run; that task gets no finding from the check. There is no setting for this and the modes above are unchanged. Operator review: a project that relied on a custom `core.fsmonitor` or diff program to change what the check sees now gets plain git state. See [howto/file-drift-guardrail.md](howto/file-drift-guardrail.md#how-the-checker-runs-git).

### Reading and writing it

| Surface | Read | Write |
|---|---|---|
| **CLI** | `datawatch config get autonomous.undeclared_edit_mode` | `datawatch config set autonomous.undeclared_edit_mode block` |
| **REST** | `GET /api/config` (key `autonomous.undeclared_edit_mode`, `"warn"` when unset); `GET /api/autonomous/config` | `PUT /api/config` with `{"autonomous.undeclared_edit_mode":"block"}`, or `PUT /api/autonomous/config` with `{"undeclared_edit_mode":"block"}` |
| **MCP** | `autonomous_config_get` | `autonomous_config_set` with `{"undeclared_edit_mode":"block"}` |
| **Comm chat** | `configure` (no args) lists the key | `configure autonomous.undeclared_edit_mode=block` |
| **Web (PWA)** | Settings → Autonomous Automata planning → **Undeclared edit mode** | Same select: `off`, `warn` or `block` |
| **YAML** | `autonomous.undeclared_edit_mode:` in `~/.datawatch/config.yaml` | Set it under `autonomous:` |

---

## Repairing a Failed Automaton in Place

A failed Automaton is no longer a dead end. It accepts the same structural
edits as one that is waiting in `needs_review`:

- add a task, or remove a task;
- add a story, remove a story, or edit a story;
- repair task dependencies;
- request a revision.

**Completed task specs stay immutable.** Only tasks that have not completed
can be edited or removed; a finished task keeps the spec it ran with. On a
failed Automaton the text of a task can be edited only when that task failed
the pre-spawn scope lint; a task that failed for any other reason keeps its
spec, so fix it by adding a task and resetting the failed one instead.
Requesting a revision moves the Automaton to `revisions_asked`.

A running or completed Automaton still refuses these edits.

**Resetting a task reopens the Automaton.** Resetting a task on a failed
Automaton moves the Automaton back to `running`. A task added while the
Automaton was failed does not start by itself: it runs once a reset has
reopened the Automaton.

**Dependents that failed behind a recovering dependency need no manual
reset.** When a task reaches `completed`, the executor requeues every
dependent whose only failure was that dependency — whether the dependency's
failure was an infrastructure one or a content or scope one — in the same
step. A manual `reset_task` on such dependents is only for dependents that
failed for their own reasons, or that still wait on another dependency that
is failed, cancelled, blocked or held. While the Automaton is itself
`held` (for example the root parked for its infrastructure-retry review),
this requeue is deferred until the Automaton is running again and the
dependency is no longer failed; the hold is resolved by reviewing the root,
never by resetting the dependent.

### Recipe: a failure caused only by a final gate or a small formatting check

When every real task passed and the Automaton failed only because a final
gate or a small formatting check rejected the result:

1. Add a fix task that corrects exactly what the gate reported, using the
   gate's own findings as the task text.
2. Reset the failed task. This reopens the Automaton as `running`.
3. Run the Automaton. The fix task runs, then the gate runs again.

Cancelling is no longer needed for this. Cancelling archives the Automaton
and discards the progress the other tasks already made; repairing in place
keeps it. Use the same steps on every surface: the Automata page, the
`autonomous` CLI commands, the REST task and story endpoints, the chat
verbs, or the `autonomous_prd_add_task`, `autonomous_prd_reset_task` and
`autonomous_prd_run` MCP tools.

### The cancel reply

A cancel returns two counts about the Automaton's sessions:

| Field | Meaning |
|---|---|
| `killed_sessions` | The number of sessions the cancel ended. |
| `killed_live_sessions` | How many of those sessions were still live when the cancel began. |
| `task_worktree_cleanup` | Present when the Automaton had task worktrees or branches: how many were removed, how many were kept and why. See [Task worktrees and task branches](howto/automaton-worktree-cleanup.md#task-worktrees-and-task-branches). |

When `killed_sessions` is above zero and `killed_live_sessions` is `0`, the
cancel only touched sessions that had already ended, so nothing running was
interrupted.

### Archive grace for cancelled Automata (`autonomous.archive_grace_minutes`)

After a cancel, the supervisor loop archives the Automaton only after a
grace period, so there is time to inspect it or repair and reuse it first.

| Value | Behavior |
|---|---|
| a whole number of minutes (default `60`) | A cancelled Automaton is kept that long before it is archived. |
| `0` | A cancelled Automaton is archived at once. |
| negative or not a whole number | Refused, on every surface, with an error that names the rule. |

It is read on every supervisor pass, so a change needs no restart.

| Surface | How to set it |
|---|---|
| **config file** | Under the `autonomous:` block, set `archive_grace_minutes: 60`. |
| **REST** | `GET /api/config` reads `autonomous.archive_grace_minutes`; `PUT /api/config` with `{"autonomous.archive_grace_minutes":30}` writes it. `PUT /api/autonomous/config` takes `{"archive_grace_minutes":30}`. |
| **CLI** | `datawatch config set autonomous.archive_grace_minutes 30` (read with `datawatch config get autonomous.archive_grace_minutes`). |
| **Comm channel** | `configure autonomous.archive_grace_minutes=30` |
| **MCP** | `config_set` with the key `autonomous.archive_grace_minutes`, or `autonomous_config_set` with `{"archive_grace_minutes":30}`; read with `autonomous_config_get`. |
| **Web** | Settings, Autonomous Automata planning card, field "Archive grace for cancelled Automata (min, 0=at once)". |

See [howto/autonomous-recovery](howto/autonomous-recovery.md).

### Keep unmerged branch work on archive (`autonomous.archive_keep_unmerged`)

The supervisor loop's close step never archives a finished Automaton whose branch still holds commits that are not on the base branch — a cancelled one no matter what, and a completed or rejected one while this key is on (unset reads `true`). Turn it off and a completed or rejected Automaton with an unmerged branch is archived in the pass it reaches its state; a cancelled Automaton is still kept.

| Value | Behavior |
|---|---|
| `true` (default; unset reads `true`) | Completed and rejected Automata whose branch holds unmerged commits are kept, like a cancelled one, until the branch is merged, is deleted, or the Automaton is archived by you. |
| `false` | Completed and rejected Automata are archived in the pass even with an unmerged branch; the guard on a cancelled Automaton is unchanged. |
| not a boolean | Not written; the stored value (or the unset default) keeps applying. |

It is read on every supervisor pass, so a change needs no restart.

| Surface | How to set it |
|---|---|
| **config file** | Under the `autonomous:` block, set `archive_keep_unmerged: false`. |
| **REST** | `GET /api/config` reads `autonomous.archive_keep_unmerged`; `PUT /api/config` with `{"autonomous.archive_keep_unmerged": false}` writes it. `PUT /api/autonomous/config` takes `{"archive_keep_unmerged": false}`. |
| **CLI** | `datawatch config set autonomous.archive_keep_unmerged false` (read with `datawatch config get autonomous.archive_keep_unmerged`). |
| **Comm channel** | `configure autonomous.archive_keep_unmerged=false` |
| **MCP** | `config_set` with the key `autonomous.archive_keep_unmerged`; read it with `config_get` or `autonomous_config_get`. |
| **Web** | No field yet; set it from one of the surfaces above. |

An archived Automaton whose branch still has commits ahead is picked up by the supervisor watch's `archived_unmerged` finding (see [automation-supervisor-watch](howto/automation-supervisor-watch.md)); the remedy the finding names is carrying the work forward into a new draft on that branch, or merging it first. The same branch shows up in the **unlanded work** list (the archived Automaton branches whose commits are not on the default branch, each with a landed, superseded or needs-a-decision recommendation), where you can keep it, archive-branch it, or delete its worktree — see [howto/automaton-worktree-cleanup](howto/automaton-worktree-cleanup.md#unlanded-branches-finished-work-that-never-reached-the-default-branch).

---

## Decompose output and daemon aborts (SIGABRT, core dump)

### The 2026-11-18 abort

The daemon aborted with SIGABRT and a core dump right after reading a
Claude decompose session's output. Cause: the decompose-lint rule
`script_invokes_known_flag` resolves a verification script's commands and
probes their help; before the fix its fallback was to run the command's
**bare prefix** (no arguments, no flags) as a third attempt after `--help`
and `-h` — with no working directory, no process group and an unbounded
output buffer. A long-running or streaming command in that position ran
until the daemon's memory was exhausted and the Go runtime aborted the
process. The full cause analysis is in
`.datawatch/reports/decompose-abort-cause.md` (tracked with the fix).

### What changed

- **The help probe is bounded.** It runs `prefix --help` only — never `-h`,
  never the bare prefix — in a fresh scratch working directory, in its own
  process group (killed whole when the timeout fires), under a 5-second
  timeout, with its combined output capped at 64 KiB and its pipe wait
  bounded (2 seconds). A command that does not resolve, a probe that times
  out, fails or prints nothing, and short flags are all skipped — the rule
  skips on uncertainty rather than guessing. See
  [howto/automaton-decompose-lint.md](howto/automaton-decompose-lint.md).
- **A bad decompose output fails the Automaton, not the daemon.** The raw
  output is refused above 8 MiB before it is parsed; the parse-plus-lint
  step — shared by the sync and streaming decompose paths and the
  re-attached planner ingest — runs under a panic guard, so a Go panic in
  the parser or the lint is recovered and returned as the named failure
  `decompose output unparseable: <reason>` (output length plus a 200-byte
  head). See
  [howto/automaton-decompose-lint.md](howto/automaton-decompose-lint.md).
- **It is a written verdict, never an infra retry.** The failure is the
  Automaton's planning failure, source `decompose-parse`, category
  `invalid-response`, `retryable: false`, outside the `infra` budget. A
  reply that is not valid JSON is first retried once within the content
  budget, with the failure and what is needed shown to the planner; an
  empty reply, a reply over the size bound and a parser panic are not
  retried, and neither is a re-attached planner ingest. On a give-up the Automaton rolls back to
  `draft` with the exact failure text kept as its last decompose failure
  (`last_decompose_failure`), one warning alert is raised, and the daemon
  keeps running — nothing restarts it. The raw output is kept at
  `<data>/autonomous/scratch/<prd-id>/decompose-output.json.failed`
  (a collision suffix if one already exists) for inspection. Two adjacent
  sources are different: a decompose **LLM call** that fails before
  producing output is source `decompose-llm`, category `infra` (the
  ordinary infra-retry path), and a store **persistence** failure is source
  `decompose-persist`, category `infra`, retryable. The operator view —
  including how to fix it (re-run the decompose or revise the spec) — is in
  [howto/decompose-async.md](howto/decompose-async.md) ("When the decompose
  output cannot be parsed"). See
  [howto/retry-policy.md](howto/retry-policy.md).
- **The journal keeps the daemon's stderr.** Before this fix the daemon
  redirected its stderr (fd 2) into `<data>/daemon-crash.log` at start, so
  from boot on the service journal received nothing from the daemon and its
  ordinary log lines landed in the crash log. Stderr is now left untouched —
  the journal (and every other stderr consumer) keeps receiving everything —
  and the runtime's fatal crash output is additionally written to the crash
  log (Go 1.23+ `debug.SetCrashOutput`). The practical difference: look in
  the journal (`journalctl -u datawatch`) for the daemon's ordinary log
  lines, and in `<data>/daemon-crash.log` for the per-start header and the
  crash dumps only.

### When the daemon still dies silently

1. `<data>/daemon-crash.log` — the daemon runs with `GOTRACEBACK=crash` and
   registers this file for the runtime's fatal crash output at start; a Go
   fatal error (the SIGABRT class) leaves its full dump here, appended under
   a per-start header line `=== datawatch vX started pid=… at … ===`, so
   crashes from different process starts are distinguishable. Stderr itself
   is left untouched, so the service journal keeps receiving everything the
   runtime prints on a fatal error alongside this file copy.
2. `coredumpctl list`, then `coredumpctl info <pid>` — the core behind the
   SIGABRT, when the host keeps cores. (The 2026-11-18 host had no
   `coredumpctl` installed, which is why the abort first surfaced as the
   daemon vanishing.)

### What `status 6/ABRT` with no Go panic text meant before the fix

Before the stderr fix, the daemon redirected its stderr (fd 2) into
`<data>/daemon-crash.log` at start, so the service journal had no stderr
stream from the daemon at all. When the Go runtime aborted the process, the
only trace in the journal was systemd's exit line — `status=6/ABRT`
(signal 6, SIGABRT). That combination — an abort status and *no* Go panic
text anywhere in the journal — is how you recognize a hard runtime abort
(out of memory, concurrent map writes, the SIGABRT class) rather than an
ordinary error: the fatal message the runtime prints went to the crash log
file, and the journal, with no stream wired up, had nothing else to show. On
the 2026-11-18 host there was no `coredumpctl` either, so the daemon looked
as if it had simply vanished. After the fix, both the journal and
`<data>/daemon-crash.log` carry the runtime's fatal text, so an abort is
readable from either one.

### What to attach when reporting a crash

1. The daemon version — `datawatch version`, or the
   `=== datawatch vX started pid=… at … ===` header line in the crash log.
2. The crash log around the affected start — the tail of
   `<data>/daemon-crash.log` from the `=== datawatch … started pid=<pid>`
   line matching the death; it holds the runtime's full fatal dump (all
   goroutines, the daemon runs with `GOTRACEBACK=crash`).
3. The journal around the death — `journalctl -u datawatch --since <time>`,
   which now carries the daemon's ordinary log lines and the runtime's fatal
   text plus the exit status (`status=6/ABRT` for an abort).
4. The core, when the host keeps cores — `coredumpctl list`, then
   `coredumpctl info <pid>` for the backtrace (attach the output, or the
   core itself if you can transfer it).
5. If a decompose was in flight — the `decompose-output.json.failed`
   artifact from the Automaton's scratch directory and the Automaton's id,
   so the unparseable plan can be reproduced (see
   [howto/decompose-async.md](howto/decompose-async.md)).

---

## Notification Routing Across Comm Channels

Every comm channel you enable (Signal, Telegram, Discord, Slack, Matrix,
`imap_mcp`, ntfy, email, generic webhook) receives the **same**
session-lifecycle notification broadcast by default — task started,
waiting for input, completed, or failed. This has always been true;
what's easy to miss is that it applies identically to every channel,
including ones you enabled for a different reason (e.g. `imap_mcp` for
inbound email commands) — if the channel is enabled, it gets the
broadcast too, with no separate per-category toggle.

```yaml
notify_exclude:
  - imap_mcp   # stays enabled for inbound commands, opted out of the broadcast
  - ntfy
```

Found 2026-10-10: an operator was surprised by `imap_mcp` emails that, it
turned out, had always been sent — they'd simply always bounced before a
separate outbound-recipient bug (B110) was fixed, so this was the first
time that channel's share of the existing broadcast actually arrived.
`notify_exclude` (Settings → Comms → Notifications in the PWA) lets you
keep a channel enabled for whatever else you use it for while opting it
out of this specific broadcast — inbound commands on an excluded channel
are unaffected. Checked fresh on every send, so a config change applies
without a restart.

---

## Autonomous External GitHub Actions

Two autonomous-PRD mechanisms call out to GitHub on the operator's own
`gh` credentials, without an explicit per-call confirmation step — worth
knowing both exist before enabling them:

- **Auto-PR on completion** — when a `ProjectProfile`'s `Git.AutoPR` is
  set, a worker session's branch is pushed and a PR opened automatically
  when its session ends (`internal/agents/post_session.go`).
- **`file_upstream_issue` project rule action** (BL406 Phase 4) — a
  configured `autonomous.scan.project_rules` entry with
  `action: file_upstream_issue` files a real issue in the repo named by
  its `upstream_target` (resolved against `autonomous.upstream_repos`)
  whenever that rule's finding fires — at task, story, or PRD
  completion, per the rule's own `granularity`.

Both use the same `gh`-CLI-backed provider (`internal/git`), so they
need `gh auth login` already run on the daemon host — the same
credential the operator uses interactively. Neither mechanism asks for
confirmation before acting; review a project rule's `action` field (or
a profile's `Git.AutoPR`) before enabling it on a PRD whose task specs
you don't fully trust.

---

## Guided Mode and the Per-Task Approval Gate

Setting `guided_mode: true` on a PRD (`POST .../set_guided_mode`, the PRD
Settings checkbox, or the New-Automaton wizard checkbox) pauses the
executor before every task and waits for an explicit approval before it
runs — `POST .../approve_task` (REST), `autonomous_prd_approve_task`
(MCP), `autonomous approve-task <prd-id> <task-id>` (comm), or the
Approve button on a task row showing the ⏸ glyph in the PWA. A gated
task sits in `awaiting_approval` status and is skipped by the run loop
until approved; approving one task does not auto-approve the rest. This
is independent of the existing per-story approval gate
(`per_story_approval`) — a PRD can use either, both, or neither.

Before v9.0.17 this checkbox had no effect at all (tracked as B111): the
set-side plumbing existed across every surface, but nothing in the
executor ever read the flag. It is useful specifically as a checkpoint
against decomposer scope drift — see AGENT.md's "Decomposer Scope-Drift
Rule" (BL384) for when to reach for it, and the `scope_drift` project
rule below for an automated detector covering the same failure mode.

Internally, the flag is now `GuidedModeSource` (`""` off, `operator`
real today, `council`/`guardrail_auto` declared but not yet
differentiated — `council` falls back to `operator` with a logged
reason until BL405 Phase 8 ships a real council-consensus mechanism).
The boolean wire format (`guided_mode: true/false`) is unchanged on
every surface; there is no separate "source" field to set.

### `scope_drift` project rule (opt-in, B112)

A built-in `scope_drift` entry in `autonomous.scan.project_rules` flags
a task spec containing code-creation language ("Implement ...", "Write
code for ...", "Create .go files ...") whenever the parent PRD's own
spec declares doc-only/no-code-changes work. Like every project rule,
it is **not** enabled by default — a normal
PRD with no such constraint saying "Implement X" is expected work, not
drift, so defaulting it on would false-positive constantly. See
`docs/config-reference.yaml`'s `scan.project_rules` for the commented-out
example to copy in; run `autonomous_prd_scan` after decomposition and
before approving any task to check it.

---

## PRD Git-Worktree Isolation + Completion PR (BL407, all phases)

By default, a PRD with no explicit `project_dir`/`project_profile`/
`cluster_profile` runs directly in whatever directory the daemon
process itself happens to be in — fine for an operator typing
commands, risky for an autonomous loop about to run unattended against
a real backlog (uncommitted/in-progress work in that directory is
exposed to every task's worker).

Setting `autonomous.worktree_base_repo` to a real git repo path (e.g.
this checkout, for self-build/dogfooding work) changes that default:
every future PRD meeting the condition above gets its own `git
worktree` under `autonomous.worktree_dir` (default
`~/.datawatch/prd-worktrees/<prd-id>/`), checked out on its own branch
(`automaton/<prd-id>-<slug>`) sharing the base repo's `.git` object
store — cheap, and isolated at the filesystem/git level. This is
automatic once configured, not a per-PRD opt-in: an operator who sets
this once gets the safety default for every PRD going forward without
having to remember to ask for it each time. A PRD that already sets an
explicit `project_dir` is left alone (explicit always wins). Task
sessions always commit automatically now, in every mode — the
worktree case is no longer a special case (`session.auto_git_commit` is
deprecated and ignored everywhere) — the whole point of the branch is
to be reviewable, which breaks silently if nothing ever gets committed
onto it.

Worktrees are also made buildable the moment they exist: when a PRD
worktree is created or reused, the daemon ensures
`internal/docsindex/assets/docs-bm25-index.json` exists in repos that
contain `internal/docsindex`, writing the same `{}` placeholder
`make docs-index` writes — and only when the file is missing (an
already-generated index is never touched), while the file stays
git-ignored (falling back to the worktree's own `info/exclude` file if
the ignore rule is absent) and is never staged or committed. The
consequence of the placeholder: a daemon binary built inside the
worktree runs with an empty docs search until `make docs-index` is
actually run there.

The worktree is created once, at first `Run()`, and is idempotent
across a daemon restart mid-run. Setting `PRD.Git.AutoPR` to `true` (per-PRD, defaults false — or set
`autonomous.default_auto_pr: true` to start every future PRD with it
already on; see `docs/config-reference.yaml`) makes a
successfully-completed worktree-mode
PRD push its branch and open a real PR automatically — one PR per PRD,
not one per task — then release the local worktree directory. The
worktree is removed only when `autonomous.automation.cleanup_mode` is `on`
and nothing in it would be lost; the work branch stays. See
[The Automaton worktree after the pull request](howto/automaton-worktree-cleanup.md#the-automaton-worktree-after-the-pull-request). A
push or PR failure is logged and recorded on the PRD (check its
Decisions) but never fails the run; the worktree is left in place for
inspection whenever that happens, and whenever `AutoPR` is left false.
This is the same category of unconfirmed GitHub action as "Autonomous
External GitHub Actions" above — review before enabling on a PRD whose
task specs you don't fully trust. Set it (or the base-branch override)
on an existing PRD via `POST /api/autonomous/prds/{id}/set_git`, the
`autonomous_prd_set_git` MCP tool, `datawatch autonomous prd-set-git
<id> on|off [--base-branch <name>]`, or the PWA's PRD Settings → Git
section. See `docs/plans/2026-10-10-prd-git-workflow.md`.

A `cluster_profile` PRD gets the same `Git.AutoPR` behavior, but the
mechanics differ: there's no local worktree for the parent to push
from (the worker runs in its own container/pod), so the **worker**
commits and pushes its own branch itself, using the same git token the
parent minted it to clone with, then reports the branch + commit SHA
back on completion. That push follows the parent's settings, sent with the
worker's bootstrap: the Automaton's own push-on-complete value, else
`git.push_on_complete` (`never` and `default_branch` push nothing), and the
parent's `git.secret_scan`. It pushes a work branch only (never `main`,
`master`, the remote's default branch or the project profile's own branch) and
runs the [outgoing check](howto/secret-scan-push-gate.md#the-outgoing-check)
inside the worker. The project's `check-outgoing` target gets no project
working tree there, so a check that needs a file that is never committed
refuses. When nothing is pushed the worker's result says `not pushed:` and why,
no branch is reported and no pull request is opened. A worker that received no
push settings pushes nothing, and the worker's own sessions never push. These
rules are in the worker's datawatch build: a worker image built from an earlier
version does not have them, so rebuild the agent images. The parent only ever opens the PR from that
reported branch — it never attempts a local push for cluster-dispatched
work. Everything else (review-before-enabling, non-fatal on failure,
Decision-logged) is identical to worktree mode.

As of Phase 4, cluster mode gets the same dedicated per-PRD
`automaton/<prd-id>-<slug>` branch worktree mode always has — the
dispatching worker clones the Project Profile's repo on its own
default branch, then creates the PRD's branch locally (`git checkout
-b`) rather than landing on whatever branch the Project Profile's
`git.branch` names. Two or more tasks on the same cluster-dispatched
PRD requesting that same branch concurrently is expected (one PR per
PRD) and handled by waiting, not failing: a second task's dispatch
waits for the first task's agent to finish before it gets its turn —
shown as the task's normal capacity-wait state — rather than being
rejected outright.

**Out of scope, named so it isn't lost**: everything above covers the
*final* diff — the branch push + PR at PRD completion. It does not
cover interim session output/telemetry durability *during* a run for a
container/cluster-dispatched PRD — that path is still pull-only today
(`forwardSessionToAgent` live-proxies every output request; nothing
durable accumulates on the orchestrating daemon), so an abrupt
container death before a clean session-end loses the transcript with
no forensic record. That's a separate, not-yet-designed F-2
container-hardening concern — see
`docs/plans/2026-10-04-f2-session-worker-isolation.md` §11 for the
operator's push-primary/poll-fallback direction for it.

---

## Pushing finished work to the remote

Datawatch commits finished work to a git branch; what happens to those
local commits afterwards is controlled by one policy: `git.push_on_complete`
(plus `git.push_remote`, the remote name, default `origin`). It is read
from the live config on every push attempt, so changing it at runtime
applies to the next push without a restart.

### Setting it (daemon-wide)

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `git:` block — `push_on_complete: never \| branch \| default_branch`, `push_remote: origin`, `push_before_teardown: false` (opt-in save push when a session is killed) |
| **CLI** | `datawatch config set git.push_on_complete branch` |
| **Web UI** | Settings → General → *Push finished work to the remote* (select) and *Push remote name* (text) |
| **REST API** | `PUT /api/config` with `{"git.push_on_complete": "branch"}`; read back via `GET /api/config` (the `git` block also reports the effective values) |
| **Comm channel** | `configure git.push_on_complete=branch`, `configure git.push_remote=origin` |
| **MCP** | `config_set` with key `git.push_on_complete` (or `git.push_remote`) |

### Overriding it for one automaton

A PRD can override the daemon-wide policy (`prd.Git.PushOnComplete`). An
empty/absent override means *inherit the daemon setting*. An override that
is present always wins over the daemon's `git.push_on_complete`; the
remote name always comes from `git.push_remote`.

| Method | How |
|--------|-----|
| **CLI** | `datawatch autonomous prd-set-git <id> on\|off --push-on-complete never\|branch\|default_branch\|inherit` (`inherit` clears the override; omit the flag to leave it unchanged) |
| **Web UI** | PRD Settings → Git → *Push on complete* (Inherit daemon setting / never / branch / default_branch), with a live *Push state* line below it |
| **REST API** | `POST /api/autonomous/prds/{id}/set_git` with `{"push_on_complete": "branch"}` (`""` clears it) |
| **MCP** | `autonomous_prd_set_git` with `push_on_complete` (omit the argument to leave the override unchanged) |

### The three policies

| Value | Behaviour |
|-------|-----------|
| `never` | No push at all. The finished commit stays in the local checkout; nothing is pushed and no push state or alert is recorded. |
| `branch` (default) | The finished work branch is pushed to `<remote>/<branch>` with upstream tracking. For PRD work this happens after each *validated* task, and again once at completion; a repeat push of an already-up-to-date branch is a no-op. When the branch is the remote's default branch (or `main` or `master`) nothing is pushed. |
| `default_branch` | **Pushes nothing.** Finishing work never moves the remote's default branch. At completion the Automaton or session is recorded as `not_pushed` with that reason and one alert is raised; the work reaches the default branch through a merge. |

Empty or an unrecognised value behaves as `branch`.

### When a push happens

- **PRD work, `branch`** — after each task that passes validation, and once more when the PRD completes. Per-PRD serialised; repeated calls are safe.
- **PRD work, `default_branch`** — nothing is pushed; the refusal is recorded once, at completion.
- **One-shot (non-PRD) sessions** — right after the session's own validated commit, per the same policy, subject to the session having ended with a commit.
- **Before teardown (last-resort save)** — when a session is killed with `git.push_before_teardown` on (it is **off by default**: a kill pushes nothing unless you turn it on), committed-but-unpushed work is pushed first so the commits survive. For a session the push carries only the session's *own* commits: when another local branch also holds some of the unpushed commits (a task branch cut from a local main that is ahead of the remote), nothing is pushed and the session record says `not pushed: ... not this session's own ... push them yourself`. Turn it on with `datawatch config set git.push_before_teardown true`, `configure git.push_before_teardown=true`, `PUT /api/config`, the MCP `config_set` tool, or Settings → General → *Push a killed session's own commits*. This step only ever pushes a *work branch*: at teardown time the final gates' outcome is unknown, so if the current branch *is* the remote's default branch it is deliberately not pushed — the commits stay local with a `not pushed` note. It never runs under `never`, and it is strictly best-effort: a failure does not block the teardown.
- **Worker container teardown** — nothing is pushed. A push made by a command run into the container would skip the outgoing check. The Docker driver reads how many commits never reached the remote; when there are any (or it cannot tell), the agent's `teardown_push` report and the teardown alert say they were not pushed and go with the container. The Kubernetes driver cannot look inside the worker. The worker's own checked push at the end of its task is the only way its commits leave.

### What no completion push does

No push datawatch makes because work finished or a session ended (the harness
push, the ship step, the pull-request push, the one-shot push, the teardown
save and the worker pull-request hook) moves the remote's default branch, and
none creates or pushes a tag. A configured `push.followTags` in the repository
does not add tags to a datawatch push. Every push datawatch makes also goes
through the [outgoing check](howto/secret-scan-push-gate.md#the-outgoing-check),
which refuses the push when a check does not pass or cannot run.

### The never-force rule

Every push datawatch performs — completion, teardown, worker — is a plain
fast-forward-only push. The push helpers have no force option at all, so
`git.push_on_complete` can never rewrite or destroy history on the remote.
If the local branch has diverged (non-fast-forward), that push simply
fails and is treated as a failed push (below).

### What a push failure looks like

A push failure (no remote, authentication, non-fast-forward, timeout)
**never fails the work**: the local commit is kept exactly as it was, the
session/PRD keeps its own completion state, and the push record is:

- **PRD** — `git.push_state: "not_pushed"` plus a human-readable
  `git.push_warning: "not pushed: <reason>"`, visible in
  `datawatch autonomous prd-get <id>`, in `GET
  /api/autonomous/prds/{id}` (and the list/summary responses, which also
  carry `push_state`/`push_warning` at the top level), and in the MCP
  automaton read tools.
- **Web UI** — a warning-styled **⚠ Not pushed** chip on the PRD, with the
  reason as the tooltip; on success the chip shows **Pushed** with the
  pushed ref and short SHA, also repeated in PRD Settings → Git.
- **Alert** — one operator alert (warn level) naming the PRD/session and
  the reason.

### Where to see pushed / not-pushed

| Location | What you see |
|----------|-------------|
| **Web UI** | PRD list row and PRD detail: **Pushed** (ref + SHA) or **⚠ Not pushed** (reason) chip; PRD Settings → Git repeats the state |
| **CLI** | `datawatch autonomous prd-get <id>` → `git.push_state`, `git.pushed_sha`/`pushed_ref` (success) or `git.push_warning` (failure) |
| **REST API** | `GET /api/autonomous/prds` and `GET /api/autonomous/prds/{id}` → `git.push_state`, `git.push_warning` |
| **MCP** | The automaton list/detail tools carry `push_state` (and `push_warning` for a refused push) |
| **Alerts** | One warn-level alert per failed push with the reason |

---

## Unattended release push and tag (`autonomous.push_and_tag`)

> **Status in this build.** The push and tag machinery, the three settings, the
> refusal rule, the audit record shape and the tests are in place, but the
> daemon's ship path does not call the push and tag code yet. Turning
> `autonomous.push_and_tag` on stores the setting and nothing is pushed or tagged
> by the daemon. See the *Status in this build* section of the how-to.

By default datawatch never touches a release: the work branch is pushed as
usual and the branch, the version bump, the tag and the release are
published by the one person who owns shipping. Turning on the three release
settings is what changes that. See
[`docs/howto/release-push-and-tag.md`](howto/release-push-and-tag.md).

| Setting | Default | Meaning |
|---------|---------|---------|
| `autonomous.push_and_tag` | `false` | When `true`, after an Automaton finishes and ships, the daemon pushes the release commit to the default branch, pushes the release tag, and then watches the release CI for `git.release_ci_window_minutes`. When `false`, nothing release-related is ever pushed and the tag stays local. |
| `autonomous.release_path` | `direct_push` | How the release is published when `push_and_tag` is on: `direct_push` (push the release commit, then the tag) or `pull_request` (push the release branch, open a pull request into the default branch, poll its checks for `git.release_ci_window_minutes`, and merge only when every check succeeded; a failed or still-pending check set leaves the pull request open and unmerged). |
| `git.release_ci_window_minutes` | `60` (when unset) | How long the release CI is waited for after the release push. |

### The secret-scan refusal rule

The pre-push secret scan
([`docs/howto/secret-scan-push-gate.md`](howto/secret-scan-push-gate.md))
covers more than the work branch when `autonomous.push_and_tag` is on: it
also runs over the release commit before that commit may be pushed to the
default branch. With the scan in `enforce` mode, a finding that is not
allow-listed **refuses the release push** (commit not published, tag still
local) and records one audit entry whose **only** credential detail is the
credential source label that the daemon used — a token or key itself never
appears in that entry or anywhere else. The tag can be pushed on its own
after the finding is cleared or allow-listed. When the scan is `off`, the
distinct audit entry for that refusal is not written and the gate is
skipped.

### The audit entry

Each unattended release push or tag — and each refusal — is an audit entry
carrying: the event type, the project, the ref (branch or tag name), the
short SHA of the commit, the credential source label, and the outcome
(`pushed` / `refused` and the reason, such as a finding count). The entry
contains no token, key or other credential value.

### Changing the settings

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` block — `push_and_tag: true`, `release_path: direct_push \| pull_request`; `git:` block — `release_ci_window_minutes: 60` |
| **CLI** | `datawatch config set autonomous.push_and_tag true`, `datawatch config set autonomous.release_path direct_push`, `datawatch config set git.release_ci_window_minutes 30`; read back with `datawatch config get` (there is no `datawatch release` subcommand) |
| **Web UI** | Settings page, next to the git settings: the *Push and tag finished releases* switch, the *Release path* select and the *CI window (minutes)* field, plus a `Last release:` line shown only when a release record exists (none is recorded in this build) |
| **REST API** | `PUT /api/config` with `{"autonomous.push_and_tag": true}`; read the values with `GET /api/config` (nested under `autonomous` and `git`). There is no per-project release-status endpoint |
| **Comm channel** | `configure autonomous.push_and_tag=true` |
| **MCP** | `config_set` with key `autonomous.push_and_tag` / `autonomous.release_path` / `git.release_ci_window_minutes`; read with the `release_push_status` tool |

`autonomous.push_and_tag` and `autonomous.release_path` are read live on
ship (a runtime change applies to the next release, no restart); a value
other than the allowed ones is refused by the daemon.

---

## Session git opt-in (`git` true/false at start, `session.git_default`)

Every session start can opt the session in or out of git activity in
its project directory. This is the mechanism that makes a session's
output reviewable and rewritable: checkpoint tags around the work, a
pre-session snapshot for PRD task sessions, and a gated completion
commit.

### `git: true` — what the session does in the project tree

1. **Repo setup (only if needed).** If the project directory is not yet
   a git repository, one is initialized there (branch `main`, committer
   identity `datawatch <datawatch@localhost>`) so the steps below have
   something to commit to.
2. **Pre-session snapshot (PRD-owned task sessions only).** The tree
   state at launch is committed (message starts `pre-session: <task`),
   so the work the session is about to do can always be told apart from
   what was already there. Ad-hoc one-shot sessions without a PRD owner
   never get a snapshot commit — an operator's in-flight work is not
   something a session should own.
3. **Checkpoint tags.** An annotated tag `datawatch-pre-<session id>` is
   placed before the session runs and `datawatch-post-<session id>`
   after it finishes. These are the handles for review and rollback:
   - `git diff datawatch-pre-<id> datawatch-post-<id>` shows exactly
     what the session changed.
   - `POST /api/sessions/<id>/rollback` (or the `session_rollback` MCP
     tool) resets the tree back to the pre-session state. It refuses
     while uncommitted changes exist unless you pass `{"force": true}`.
4. **Completion commit.** When the session signals completion, its work
   is committed exactly once, message built from the session's
   completion summary (falling back to the task title):
   - A PRD-owned session is gated by the PRD's own verifier before it
     reaches the commit.
   - An ad-hoc one-shot without a PRD owner commits only after its
     declared validation commands all pass; with none declared the
     commit is skipped and the reason is logged.
   - Staging is scoped to the session's write directories — files
     elsewhere in the same tree are never swept in. If the session has
     no write scope, only the files changed during that run are staged,
     and a log warning names them. The protection rules, the
     `autonomous.snapshot_never_stage` patterns (including the launcher-file
     and daemon-section exclusions) and the task's
     `skipped_snapshot_paths` skip record are documented in
     [howto/autonomous.md](howto/autonomous.md).

### `git: false` — what the session does

Nothing to git, full stop: no `git init`, no snapshot commit, no
checkpoint tags, and no completion commit — on any path (completion
watcher, one-shot reaper, daemon restart) that would otherwise try to
commit a finished session. This is the safe setting for a tree you
don't want the daemon touching.

### What the default is on each surface

| Start surface | Default |
|---|---|
| PRD task session spawned by the autonomous executor | Git on when the PRD has git settings (a non-empty PRD git block — provider/URL/branches/Auto PR — or a project profile); off otherwise |
| Any other start request that omits `git` | `session.git_default` (default **false**) |
| Any start request with an explicit `git: true` / `git: false` | The explicit value always wins |

So PRD task sessions are git-enabled out of the box when the PRD is set
up with git; everything else (MCP, schedules, chat, API, PWA) is
git-less unless it asks for it explicitly or you flip the daemon-wide
default.

### `session.git_default`

The daemon-wide default for the `git` field when a start request does
not set it:

```yaml
session:
  git_default: false   # default: sessions started without git leave the tree alone
```

- `git_default: true` — every session started without an explicit `git`
  field runs under git (repo setup, pre-session snapshot for PRD task
  sessions, checkpoint tags, gated completion commit). Useful when your
  one-shots come from MCP, schedules, or chat and you want the completion
  commit in history.
- `git_default: false` (default) — keeps the historical behaviour:
  sessions started without a `git` field touch git in no way.
- An explicit `git: true` or `git: false` in the start request always
  beats the setting, in both directions.
- Change it like any other setting: `config.yaml`, the PWA settings
  surface, or the REST config API (key `session.git_default`). It is
  read at session start, so the new value applies to sessions started
  after the change — no restart needed.

---

## Project-tree write serialization (one writer per tree)

When more than one Automaton can touch the same working tree, datawatch
serializes writes per tree. This exists because concurrent PRDs running
workers in one tree interleave commits and diffs — the 2026-10-13 incident
saw three Automata do exactly that, producing cross-contaminated changes
and release-version drift in one checkout.

### What gets serialized, and what still runs in parallel

**Serialized:** task runs whose canonical tree resolves to the same key.
In direct mode that means the main checkout, any subdirectory of it, and
every linked worktree of the same git repository — the lock key is the
repo's shared base, so a linked worktree of your main branch serializes
against the main checkout. An ancestor (parent) Automaton that spawned
the running one is exempt — it is waiting on its child, not competing
with it.

**Still in parallel:** Automata on different trees (different checkout
roots, different worktrees, or different non-git directories) — the
mechanism is per-tree, not global. Worktree-mode Automata (per-PRD
`automaton.git.branch`) each key on their own worktree, so they run in
parallel with each other and with other branches. Capacity admission
(`autonomous.capacity.*`) is a separate gate on top.

### What you see

- A task blocked on the tree lock shows a wait reason:
  `tree lock: <tree> held by task <id> (PRD <id>) since <time>`, and it
  resumes when the holder releases (auto-wait works at the task level).
- Starting an Automaton whose tree is already held by a running one is
  refused with `tree busy: PRD <id> is already running on this tree; run
  one PRD per direct tree or use worktree mode`. The Automaton stays in
  an approvable state; re-kick it after the first one completes. Known
gap: there is no PRD-level auto-wait/auto-resume yet — a refused loser
  sits in `approved` until re-kicked (live-confirmed on 2026-10-18, see
  `tests/live-smoke/REPORT.md`).
- If you enabled `autonomous.refuse_dirty_tree_start`, a task whose tree
  has uncommitted changes is refused at admission with the dirty-file
  count and the options (commit or stash, `git clean`, or set the key
  back to `false`).

### Inspecting and unblocking the lock

- The lock file is at `<canonical-tree>/.datawatch/tree.lock`. Its JSON
  names the holder task, the Automaton and the acquisition time — that is
  who holds it and since when.
- It is git-ignored (`.datawatch/`), so a held lock never dirties `git
  status`.
- Normal case: an orphaned lock is reclaimed automatically once its
  holder task is gone or terminal (bounded reclaim attempts; a 30-second
  grace protects a fresh-but-unreadable record from being reclaimed
  mid-write). No operator action needed.
- Force-clear: if you are certain the holder is dead (daemon crash
  mid-write, corrupted task record) and the tree is wedged, delete
  `.datawatch/tree.lock` in the canonical tree; the next task re-creates
  it. Destructive — only when you can confirm no live worker is mid-commit.

### `refuse_dirty_tree_start` — the tradeoff

- **On:** a task in a dirty tree is refused at admission instead of
  starting. Catches the "previous run left cruft behind" state before
  any work begins, at the cost of requiring you to commit/stash/`git
  clean` before re-kicking.
- **Off (default):** tasks start regardless of tree state; the
  foreign-file drift guard after verification remains the after-the-fact
  detector for unexplained changes.
- The lock is advisory: it serializes only datawatch's own task writers.
  A human hand-editing the tree while an Automaton runs is outside the
  lock's scope — if that happens regularly, worktree mode (below) is the
  fix, not a setting.

### Worktree mode as the parallelism escape hatch

Want more than one Automaton on the same repo without waiting? Use
worktree mode (per-PRD `automaton.git.branch`) — each gets its own
worktree and the per-tree lock keys on each worktree's own path, so
there is no cross-worktree contention. The 2026-10-18 live smoke
verified this exactly: two PRDs on distinct trees ran concurrently for
the full duration while a third PRD on the shared tree was correctly
serialized (evidence: `tests/live-smoke/EVIDENCE/20261019-1637/`).

Reproduce the smoke: `bash tests/live-smoke/tree-serialization-smoke.sh`
against an isolated scratch daemon (never your production daemon).

---

## Ancestor CLAUDE.md files hidden from Automaton workers

**Symptom.** Claude Code loads every `CLAUDE.md` it finds walking up from
its working directory. A worker running in a PRD worktree (or in the main
checkout) therefore also read parent-directory files such as another
session's guardrails (`Session: ... | Task: ...`). The worker then took the
foreign task line as its own instruction, stopped, and asked which task to
do, which the daemon reports as "worker stopped and asked an interactive
question instead of completing the one-shot task".

**Mechanism.** The claude-code backend passes the launched `claude` a
per-worker `--settings` flag carrying the `claudeMdExcludes` setting:

```
claude ... --settings '{"claudeMdExcludes":["/abs/parent/CLAUDE.md", ...]}'
```

The list is computed at launch: every existing `CLAUDE.md` in a strict
ancestor directory of the worker's project directory, as absolute paths.
The project directory's own `CLAUDE.md` and the user-level
`~/.claude/CLAUDE.md` are never listed, so they still load. The
alternatives were rejected: `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` also drops the
project's own and the user-level file (workers rely on the worktree's timing
and completion rules), and `--bare` also disables auth, hooks and
auto-memory. No fallback file was needed.

**Verification.** Checked against Claude Code 2.1.306 (the version
installed when this was built) with `claude -p` and a scratch parent/child
`CLAUDE.md` pair carrying unique markers: with the exclude, the parent
marker disappeared and the child's, the worktree's and the user-level files
still loaded; with the env var everything disappeared. Not tested: glob
patterns (explicit paths only) and how `--settings` merges with the project's
own settings files. Findings: `docs/plans/ancestor-claude-md-findings.md`.
Unit tests are listed in `docs/testing-tracker.md`.

**Which launches.** Every launch of a session that belongs to an Automaton
(`Start` and `Restart`), in both PRD-worktree mode and main-checkout mode,
including resumed launches. Interactive and other non-Automaton sessions are
never touched: the flag is set explicitly on each launch, so a stale
setting cannot leak from a previous worker into an interactive session.
Only the claude-code backend is affected.

**Confirm it.** Look at the session's launch command (the `claude ...` line
at the top of the session's tmux pane or log). A worker shows
`--settings '{"claudeMdExcludes":[...]}'` naming each ancestor
`CLAUDE.md`; an interactive session shows no `--settings` flag. A worker
with no ancestor `CLAUDE.md` files also shows none.

---

## Compute-node queue (max_engines_per_node)

A compute node can only run so many local models at once. Each node has a
capacity pool named `node:<name>`. For a node that hosts a local engine, the
limit is its slot count. The operator's `session_slots` on the node wins when it
is set. Otherwise the count comes from
the node's observer GPU data: one slot per GPU, limited by the free GPU memory
against the size of the model it serves. Memory in use by any other program on
the GPU lowers the count, because it is subtracted from the free memory.
A node with no observer GPU data divides its free system memory by the size of
the model it serves, with a floor of one slot. A node with neither GPU data nor
system memory data falls back to `autonomous.max_engines_per_node` (default
`1`; values below `1` are clamped to `1`). The node's own
`max_concurrent_sessions` still acts as a ceiling when it is set and smaller.

A node that hosts no local engine takes its limit from `max_concurrent_sessions`
alone, as it always has: 0 means unlimited, and no observer count is used.
`session_slots` has no effect on such a node.

A node's slots are soft by default: an operator start over them is admitted and
its lease records the overage, because how many models an engine runs at once is
up to the user's hardware. Workers still wait for a free slot. Set `hard_limit`
on the node (`datawatch compute node update <name> --hard-limit`) when its
engine truly cannot take more; an operator start then waits for a free engine too.

Running workers are not counted out when free memory shrinks. The count never
falls below the number of workers already holding the node, but that floor is
capped at the node's GPU count, so a node running more workers than it has GPUs
reads a limit below the held count. The workers keep running; new work waits
until the held count falls below the limit.

The count is re-read every 10 seconds, so a change takes effect without a
restart. The node detail (`GET /api/compute/nodes/{name}/detail`) carries
`session_slots`, the operator's override (0 = derive), and `derived_slots`, the
count in effect (the node's pool limit).

### What is gated

Only sessions whose model runs on a local engine on that node are gated: the
`pi`, `pi-prompt`, `ollama`, `opencode` and `opencode-acp` backends, when the
model's provider prefix (the text before the first `/`) names the node. Hosted
backends such as `claude-code` are never gated by this setting, and neither is
a model with no provider prefix.

### Waiting for node

When a node's pool is full, a session that needs it does not start. Its task
shows as `waiting_capacity`, and the wait reason names the node, for example:

```
waiting for node alpha: 1/1 engines in use, held by task-42
```

The `GET /api/capacity` response lists each `node:<name>` pool with its
`limit`, `held`, `queue_depth` (how many requests wait on that pool) and
`holder` (the IDs occupying its slots). The wait ends when a slot frees. It
is bounded by `autonomous.capacity_wait_timeout_seconds`, and it needs
capacity admission on (`autonomous.capacity_enabled`, on by default).

### Draining a node for maintenance

Before touching a node — a kernel or driver update, an Ollama upgrade, a
reboot — drain it, so that while the work already running there finishes, no
new work lands on the node:

```sh
datawatch compute node drain gpu-1 --until 2026-11-04T06:00:00Z --reason "Ollama upgrade"
# maintenance…
datawatch compute node undrain gpu-1
```

The same operation is on REST (`POST` / `DELETE /api/compute/nodes/gpu-1/drain`),
MCP (`compute_node_drain` / `compute_node_undrain`), the comm channel
(`compute node drain gpu-1 until=… reason=…`) and the **Compute** page of the
PWA. While a node is drained it takes no new work — the placement gate skips
drained, consumer-denied and maintenance nodes and the wait reason says so
(`drained`) — while its running work completes; the `node:gpu-1` pool in
`GET /api/capacity` reports `drained` alongside the tasks still holding it.
A drain given an end time ends on its own when it passes; an open-ended drain
stays until an explicit undrain. The state lives in the node registry
(`~/.datawatch/compute/nodes.json`), not in `config.yaml`. The full how-to,
with every surface, is [howto/compute-nodes.md → Draining a node for
maintenance](howto/compute-nodes.md#draining-a-node-for-maintenance).

**Headroom on demand.** `POST /api/compute/nodes/{name}/headroom` (MCP `compute_node_headroom_measure`, CLI `datawatch compute headroom measure <node>`, comm `compute headroom measure <node>`) measures a node's free memory now and stores it. `GET .../headroom` (MCP `compute_node_headroom_get`, CLI `datawatch compute headroom get <node>`, comm `compute headroom <node>`) reads the stored measurement with its age, freshness and the verifier cap it supports. The measurement runs only when asked, only on a node that holds no lease (a busy node is refused with 409), and only with a model the operator's model-pull consent allows (403 otherwise). The probe model is the smallest pull-allowed model the node serves, ordered by the size in the model tag (for example `4b`), then the name; models whose tag carries no size sort last. A node with no observer data is refused with 502. The reply carries `free_mb`, `per_request_mb`, `resident_model`, `measured_at`, `age_seconds`, `fresh`, `min_free_mb`, `max_age_hours` and `supported_cap`; the PWA shows the same figures in the **Headroom** card of the node detail, with a **Measure now** button. While a node's configured verifier count is above 1 the daemon also re-measures it on its own every few minutes when it holds no lease. The age and floor the view reports are the same `autonomous.verifier_headroom_max_age_hours` and `autonomous.verifier_min_free_mem_mb` the write gate and the admission gate use. The operator guide is [howto/compute-nodes.md → Raising verifiers above one](howto/compute-nodes.md#raising-verifiers-above-one-the-measured-headroom-check).

### Node placement and restart ordering

Three rules keep a compute node from running more sessions than its limit and
keep a restart from handing a resumed worker's slot to new work. All three are on
by default and apply to the next admission with no restart.

- **A node is never over-admitted.** A verifier or judge whose model is pooled
  across two or more nodes is placed on the least loaded node that has room, or
  it waits. A session that survives onto a node already at its limit (a resumed
  worker) is counted against that node, so new work sees the node as full and
  waits, yet the node's pool never reads over its limit. Turn off with
  `autonomous.capacity_strict_node_limit: false`.
- **A pooled model counts by node.** An LLM's `max_inflight` counts the sessions
  on each node only up to that node's own limit, so sessions piled on one busy node
  do not use up slots a free node could take. Turn off with
  `autonomous.capacity_count_pool_by_node: false`, after which every session counts
  once.
- **After a restart, resumed workers come first.** The daemon holds new
  requests until it has adopted the work that was running before the restart, then
  places them. The hold ends by itself after `autonomous.capacity_adoption_wait_seconds`
  (default 30, `0` also reads as 30), and no node is treated as healthy until the first
  read of the compute node list. Turn off with `autonomous.capacity_adopt_before_admit: false`.

Change any of them from the PWA Settings (capacity section), `PUT /api/config`,
`datawatch config set autonomous.<key> <value>`, the MCP `config_set` tool or the
chat `configure` verb. `GET /api/capacity` shows a node's `overflow` count when
sessions are running on it beyond its limit.

### Queue priority

When a slot frees, waiting requests are granted in this order:

1. **Verifier and guardrail sessions** for a task that already has finished
   work. They go first so finished work is checked and released.
2. **Workers**: ordinary task sessions.
3. **Planners**: planning and decomposition sessions. They wait behind workers
   and verifiers, so a PRD waiting on a busy node does not start extra
   planning work past the limit.

Within the same role, the existing order applies: higher PRD priority, then
waiters that have aged past the override window, then model affinity on the
node, then the least-recently-served PRD, then first in, first out.

### Setting it

```bash
datawatch autonomous config-set '{"max_engines_per_node":2}'
```

The same key is available in `config.yaml`, `PUT /api/config`, the MCP
`autonomous_config_set` tool, and the comm `configure` command
(`configure autonomous.max_engines_per_node=2`). The full
key list is in `docs/config-reference.yaml`. Raising the value lets more local
sessions run on each node at once. It does not change how many hosted-backend
sessions run.

---

## Host load alert (autonomous.host_load_alert)

When the host is overloaded, running Automata slow down and can time out. The
daemon watches the load average once a minute. When it stays above `multiple`
times the core count for `minutes` minutes, it raises one warning alert for that
episode, titled "Host load high: Automata may be slowed". The alert names the
busiest process groups and says whether each belongs to a worktree or scratch
folder of a running or an ended session. The episode ends when the load drops
back under the limit; the next breach alerts again.

| Setting | Values | Default |
|---|---|---|
| `autonomous.host_load_alert.mode` | `off`, `alert`, `reap` | `alert` |
| `autonomous.host_load_alert.multiple` | number >= 0 | `1.5` |
| `autonomous.host_load_alert.minutes` | whole number >= 0 | `10` |

`off` turns the check off. `alert` only reports. `reap` also ends processes of
ended sessions that the orphan reaper's evidence rule proves belong to the
session; it works by exact process id, never by name, and never touches a running
session. A `0` multiple or minutes reads as the default; negative values and an
unknown mode are refused everywhere.

```bash
datawatch autonomous config-set --host-load-alert-mode reap --host-load-alert-multiple 2 --host-load-alert-minutes 15
datawatch autonomous config-set '{"host_load_alert":{"mode":"off"}}'
```

The same settings are in `config.yaml`, `PUT /api/config`
(`autonomous.host_load_alert.mode` and the two others), the MCP
`autonomous_config_set` tool (`host_load_alert_mode`, `host_load_alert_multiple`,
`host_load_alert_minutes`), the comm `configure` command
(`configure autonomous.host_load_alert.mode=reap`) and Settings > General >
Autonomous in the PWA. A change applies on the next minute, with no restart.
Read the effective settings from the chat channel with `autonomous host-load`;
it reports the mode, the limit and the duration in plain text and changes
nothing.

Note for the operator: the alert names the 5 busiest process groups — there may
be more on the host; attribution only covers processes whose evidence points
into a worktree or scratch folder of a session this daemon knows; `reap` acts
only when the check raises its alert, at the first sustained breach after it
was switched on; and the load check's reap keeps **no record** — there is no
`session_end_reap` audit entry, task decision or `survivors` count for it, so
a `session_end_reap` record always refers to a session end — a process that
ignores the end signal survives it without being counted, so check the room
(`ps` and `ls -l /proc/<pid>/cwd`) after a load-check reap. See
[howto/host-load-check.md](howto/host-load-check.md).

---

## Pinning a model on a GPU node

Ollama keeps a limited set of models loaded on each node. A request for a
different model can unload the one your builds rely on. Datawatch's own
callers (ask, session summaries, memory helpers) and hand-started ollama
sessions can do this without anyone noticing. A pin stops it.

A pin has three parts:

| Setting | Scope | Default | Effect |
|---|---|---|---|
| `node_pinned_model` | per compute node | empty (no pin) | Requests with no explicit model run on the pin. An explicit request for the same model runs on it. An explicit request for a different model is refused. |
| `allow_model_swap` | per compute node | `false` | Lets an explicit request for a different model run on the node and replace the pin. Ignored when the node has no pin. |
| `pin_check_seconds` | global | `300` | How often the pin keeper checks that each pinned node still has its model loaded. If the model was evicted, the keeper loads it again and raises a warning alert. `0` turns the keeper off. |

The refusal and the default-model rule apply to every request as soon as the
pin is saved. The keeper reads the node again before each check, so clearing or
changing a pin takes effect at the next check, and so does deleting the node.
A load that is already under way finishes first. Check loops are started at
daemon boot, one for each node that had a pin then, so after you change
`pin_check_seconds` or add a first pin to a node, restart the daemon.
On a systemd install, use `systemctl --user restart datawatch`.

### Pin a model on a GPU node

Pick the node and the model it must keep. The model name is the Ollama tag,
for example `qwen3.8-64k:27b`.

```bash
datawatch compute node update gpu-1 --kind ollama --address http://gpu-1:11434 \
  --pinned-model qwen3.8-64k:27b
```

`compute node update` replaces the whole node record. Pass `--pinned-model`
every time you update the node, or the pin is cleared. The same change works
through the other surfaces:

- REST: `PUT /api/compute/nodes/gpu-1` with `"node_pinned_model": "qwen3.8-64k:27b"`
- MCP: `compute_node_update` with `node_pinned_model`
- Comm channel: `compute node update gpu-1 kind=ollama node_pinned_model=qwen3.8-64k:27b`
- PWA: open gpu-1 in the Compute panel and edit it. Set **Pinned model** and **Allow explicit requests to swap the pinned model**.

Check it with `datawatch compute node get gpu-1`, or the MCP `compute_node_get` tool.
A whitespace-only pinned model is rejected with a 400 error.

### Allow a model swap

Set `allow_model_swap` only when you want an explicit request for another
model to take over the node. Without it, that request is refused.

```bash
datawatch compute node update gpu-1 --kind ollama --address http://gpu-1:11434 \
  --pinned-model qwen3.8-64k:27b --allow-model-swap
```

Requests with no model still run on the pinned model. To turn the swap off,
run the update again without `--allow-model-swap`. Omitting the flag resets it
to `false`.

Caveat: the keeper does not know about `allow_model_swap`. After a swap, the
next keeper check finds the pinned model missing and loads it again. That can
evict the model the swap brought in. If swaps need to stay in place, set
`pin_check_seconds` to `0` while you use them, and restore the value after.

### Turn the keeper off

Setting `pin_check_seconds` to `0` stops the re-pin loop. The pins still apply
to requests, so requests for other models are still refused unless the node
allows swaps.

```bash
datawatch compute pin config-set --seconds 0    # off
datawatch compute pin config-set --seconds 300  # back to the default
```

Equivalent calls: comm channel `compute pin 0`, REST
`PUT /api/config {"pin_check_seconds": 0}`, MCP `compute_pin_settings` with
`pin_check_seconds: 0`. A value is a whole number of seconds, 0 or more.
Read the current value with `datawatch compute pin config-get`, the comm
channel's `compute pin`, or MCP `compute_pin_settings` with no argument.
Restart the daemon after changing it.

### Warnings

- **Collision warning.** When two different model names that each run on the
  same ollama node are configured, the daemon warns at startup, on every config
  write, and in the config and capacity responses. The warning means a call to
  one model can evict the other.
- **Repin alert.** When the keeper reloads a pinned model that was evicted, it
  raises a warning alert titled "Repinned … it had been evicted". A repeating
  alert means something on the node keeps loading other models. Pin the
  caller's model explicitly, or find the caller.

## Model placement (when the routed node does not have the model)

Pinning keeps the model you want on a node; placement decides what happens
when the routed node does not have the model you *want routed to it*. The
planner looks at the node's free memory and free disk (each reduced by the
headroom keys below), the model's size in GB, and node-level conditions —
a node that is disabled, in a maintenance window, or pinned to another
model is never picked, and the planner never writes to the node, loads a
model or sends a message. It only names the node.

Keys live under `compute_placement.` (flat block at the top level of the
config object, beside `compute_nodes`):

| Key | Default | Meaning |
|---|---|---|
| `missing_model` | `ask` | `ask` records a one-shot placement ask and waits for the operator to approve (pull + load) or deny; `auto_load` pulls and loads without asking; `refuse` never loads (the refusal is audited). |
| `mem_headroom_pct` | `10` | Whole percent (0–100) of free memory kept out of reach: the model must fit, and this much free memory must be left over. |
| `disk_headroom_gb` | `5` | Whole GB of free disk kept out of reach: the model must fit, and this much free disk must be left over. |
| `ask_timeout_minutes` | `30` | How long an ask may wait for an answer before it expires (a refusal, not an approval). `0` = no timeout. |
| `assume_model_size_gb` | `0` | GB assumed for a model the node carries but the daemon is not told the size of (`0` = unknown). Affects the estimate only. |

All five are read at decision time: a change from any surface applies at
the next placement decision, no restart needed.

The ask itself is one-shot and pending-only everywhere it is listed:

- The queue (`GET /api/compute/placements` → `{asks:[…], pending:N}`,
  MCP `compute_placement_list`, `datawatch compute placements list`,
  comm `compute placement list`, PWA Settings → General →
  **Compute placements**) shows only asks that still need an answer.
- An answer is approve or deny — `POST /api/compute/placements/{id}/approve`
  or `/deny` (needs `compute:write`; the list needs `compute:list`), MCP
  `compute_placement_answer` with `decision: approve|deny`,
  `datawatch compute placements approve|deny <id>`, comm
  `compute placement approve|deny <id>`, or the PWA Approve / Deny buttons.
- An ask that gets an answer leaves the queue immediately (it stays
  readable on the daemon for the history). Approve starts the pull and
  load; deny refuses the placement. An ask that is never answered passes
  `ask_timeout_minutes` and expires — a refusal with `decided_by: timeout`,
  never an approval. A closed ask (approved, denied or expired) cannot be
  re-decided: a second answer attempt is refused (HTTP 409).
- Every step is audited: `placement_asked` (CEF 88), `placement_approved`
  (89), `placement_denied` (90), `placement_loaded` (91) and
  `placement_refused` (92). See [howto/audit-logging.md](howto/audit-logging.md).

| Method | How |
|--------|-----|
| **YAML config** | `compute_placement.*` in `~/.datawatch/config.yaml` |
| **CLI** | `datawatch compute placements list\|approve \<id\>\|deny \<id\>`; `datawatch compute placements config-get\|config-set --missing-model X --mem-headroom-pct N --disk-headroom-gb N --ask-timeout-minutes N --assume-model-size-gb N` |
| **Web UI** | Settings → General → **Compute placements** card: the policy select, the four number fields, and the pending queue with Approve / Deny |
| **REST API** | `GET /api/compute/placements`; `POST /api/compute/placements/{id}/approve` and `/deny`; `PUT /api/config` with `{"compute_placement.missing_model": "ask"}` etc.; the block reads back on `GET /api/config` |
| **MCP** | `compute_placement_list`, `compute_placement_answer` (`id`, `decision`); `get_config` / `config_set` with key `compute_placement.<key>` |
| **Comm channel** | `compute placement list\|approve \<id\>\|deny \<id\>`; `configure compute_placement.<key>=<value>`; the alert names the ask id so a reply like `compute placement approve ask-<id>` settles it |

See [howto/compute-placement-ask.md](howto/compute-placement-ask.md) for the
glossary entries (model placement, placement policy, pending placement ask,
placement refusal) and the worked walkthrough.

## Per-LLM concurrency limits and plan tiers

Each LLM registry entry carries a concurrency cap for its `llm:<name>`
pool. Where it comes from, in precedence order:

1. **`max_inflight` > 0** on the LLM entry (explicit operator override);
2. **`plan_tier` + the `autonomous.plan_tier_max_inflight` table** — the
   entry's subscription tier (`unset`, `pro`, `max_5x`, `max_20x`, `api`)
   mapped to a cap (default table: `pro: 1`, `max_5x: 2`, `max_20x: 4`,
   `api: 0` / unlimited);
3. **kind default** — 1 in-flight for subscription kinds (claude-code and
   the other non-local, non-API kinds), unlimited for local
   Ollama/OpenWebUI kinds (those stay governed by the `node:` pools and
   `max_engines_per_node`) and for dollar-metered API kinds.

The table is **operator policy, not a technical limit** — tune it to what
your subscription plans actually allow, in one place:

```yaml
autonomous:
  plan_tier_max_inflight:
    pro: 1        # one concurrent session
    max_5x: 2     # the plan tolerates two
    max_20x: 4
    api: 0        # unlimited (cap dollars with a per-LLM budget instead)
```

An explicit `max_inflight` on the entry always beats the tier (a cap set
by mistake on one entry does not leak into every entry of that tier). The
caps count simultaneous autonomous inflight sessions per LLM; they are not
a rate limit, and they are only enforced when `autonomous.capacity_enabled`
is on (default). Setting `max_inflight` and `plan_tier` to the same value
is harmless (same limit, one source). Every value is visible: `GET /api/llms`
and `GET /api/capacity` each carry `effective_max_inflight` plus
`inflight_source` (`explicit` / `plan_tier` / `kind`), so you can see which
rule is actually applying.

### Setting it

| Channel | How |
|---|---|
| YAML | `autonomous.plan_tier_max_inflight: {...}` (see above) |
| PWA | Settings → Compute → LLM edit: *Plan tier* and *Max in flight* fields |
| REST | `PUT /api/llms/{name}` with `plan_tier` and/or `max_inflight`; `GET /api/llms` to read them back |
| MCP | `llm_update` / `llm_add`; `capacity_status` to see the effective limit |
| CLI | `datawatch llm update <name> ...` (tier and explicit cap) |

An unknown tier or a negative cap is a config error: the daemon refuses to
start and names the key.

---

## Parking a task while waiting on an external condition

A worker sitting on a long external event — a CI run, a deploy finishing,
an upstream review — would otherwise pin its capacity slot (and, while it
has work to do, its project-tree lock) for the whole wait. Instead, the
worker emits one marker line and stops:

```
DATAWATCH_AWAIT_EXTERNAL: CI run on the branch
```

What the operator sees after:

- **The slot frees immediately.** The task returns its capacity lease the
  moment the marker is detected, so queued tasks move forward instead of
  waiting behind a parked one. It is then re-admitted through the normal
  bounded capacity wait (`capacity_wait_timeout_seconds`); when the slot
  comes back, the parked session is re-prompted ("[automaton await-external]
  Your await-external cycle is complete …") and continues on the **same
  session** with its full context — no fresh spawn, and no retry or failure
  is counted.
- **The wait is visible, not a stall.** The task's `wait_reason` carries the
  `await_external` sub-reason with the operator's condition (e.g. `await_external:
  CI run on the branch`) on every status surface; the one-shot kill paths
  (waiting-input, idle, stale-log) are suspended while parked, so the task
  is neither killed nor auto-retried for waiting.
- **The tree lock follows the work.** The project-tree write lock is
  released with the slot — *unless the tree has uncommitted changes or
  commits not reachable from a remote-tracking ref*, i.e. the branch is
  ahead of its remote. Unpushed work keeps the lock (a sibling on the same
  tree could still interleave), fully pushed-and-clean releases it so other
  trees' work is not blocked by a parked task.
- **Timeouts and restarts are safe.** Re-admission failure leaves the task
  lease-free in its wait state and hands it back to the normal retry
  machinery. A daemon restart re-adopts a parked task whose session
  survived (or re-queues it if the session is dead), so a parked task never
  leaks a slot across restarts.
- **Every cycle is audited.** `autonomous_idle_wait_release` records which
  capacity pools the task's lease was released from, plus the tree key
  unlocked on the same cycle — a `null` tree key means the tree was held
  for unpushed work.

If the await-external cycle itself fails, the task is handed back to the
normal retry machinery — it is never silently counted as a task failure.

---

## Per-LLM dollar-window budget

A budget caps how many dollars autonomous work may spend on one LLM inside
a window. It complements the in-flight caps above: the caps limit how many
sessions run at once, the budget limits how much they may cost over time.
An LLM with no budget is never limited by dollars.

**Window styles.** Pick exactly one per LLM:

- **Rolling** (`hours`, 1 to 720): the trailing N hours. Spend ages out one
  entry at a time, so the window never "resets"; it frees up as old spend
  leaves it.
- **Weekly** (`weekday`, optional `time` as 24h `HH:MM`, default `00:00`,
  and optional `zone`, an IANA zone, default UTC): the window starts at that
  weekday and clock time and ends seven calendar days later. The clock time
  is kept across a daylight-saving change. Use this to line the budget up
  with a provider's weekly reset.

A budget needs `ceiling_usd` greater than zero and one window style.
Setting both styles, neither, or an unknown weekday or zone is rejected
before anything is stored.

### Setting it

| Channel | How |
|---|---|
| PWA | Settings > Compute > LLM edit: the budget fields (ceiling, rolling hours or weekly weekday/time/zone, allocation estimate, peers); the Capacity card shows spend, window end and the full state; the allocation table is in Settings > Autonomous |
| REST | `PUT /api/llms/{name}` with a `budget` object. It replaces the whole object, is kept when the member is absent, and is cleared by `null` or `{}` |
| MCP | `llm_add` / `llm_update` with a `budget` object |
| CLI | `datawatch llm add\|update <name> --budget-ceiling-usd 50 --budget-hours 168` (or `--budget-weekday monday --budget-time 09:00 --budget-zone America/New_York`); `--clear-budget` removes it |

Reading it back, on every surface, gives the same fields:

| Channel | How |
|---|---|
| REST | `GET /api/budget` (every budgeted LLM) or `GET /api/budget?llm=<name>` (one; 404 when it has no budget); the `budgets` array of `GET /api/capacity` and `GET /api/autonomous/status` |
| MCP | `budget_status` (optional `llm`); `capacity_status` |
| CLI | `datawatch budget status [--llm NAME]` |
| Comm | `budget [status] [<llm>]` |

Each entry shows spend, ceiling, remaining dollars, the window, when it
rolls over (`rolls_over_at`) and `full`.

The budget reads each LLM's [billing mode](#llm-billing-mode): `api` compares
dollars, `allowance` behaves as before, and **`local` has no budget** — a `local`
entry never makes admission wait, is left out of the status lists above
(`GET /api/budget`, the `budgets` array of `GET /api/capacity`, `budget_status`,
`datawatch budget status`, `budget`), and `GET /api/budget?llm=<name>` returns 404
for it. Its stored `budget` object is kept and counts again if the mode changes.

### What "budget window full" means

Once an LLM's spend in the window reaches its ceiling, autonomous work that
needs that LLM waits instead of failing. The task shows
`waiting_capacity` with a reason such as
`budget window full: spent $50.12 of $50.00 ceiling; window rolls over at
2026-10-26T09:00:00Z`. The wait uses no retry and burns no failure count.
Only the `llm:` pool is gated: operator-started interactive sessions are
never held back, and other LLMs keep running.

The wait ends by itself. Admission re-checks on the capacity wait loop's
next poll, so as soon as the window rolls over (weekly) or enough old spend
ages out (rolling), the task is admitted and starts. Nothing needs to be
cleared or re-run. If the task waits longer than
`autonomous.capacity_wait_timeout_seconds`, the normal capacity-wait timeout
applies. Each time a window fills and each time it frees up, an audit event
is recorded once (`autonomous_budget_ceiling_wait`,
`autonomous_budget_window_resumed`).

The check happens when work is admitted, not while it runs, and admission
cannot know in advance what a task will cost. Work already admitted when
the ceiling is crossed runs to completion and can overshoot the ceiling.
Set the ceiling a little below the figure you must not exceed.

#### Automation budget policy at member start

An Automation with a budget policy checks it before it starts any member,
including the entry member on activation and a whole fork. What happens when
the check refuses depends on why:

- **Dollar ceiling reached.** The cursor stays on the member that was about to
  start and nothing starts. If the window's reset time is known (a day, week or
  month window the daemon defines itself, or a reset time parsed from a
  rate-limit message) and `on_breach` is `pause`, the Automation pauses and
  resumes by itself at that time. If the reset time is unknown (a lifetime
  window with no parsed reset) or `on_breach` is `block`, the Automation is
  blocked and waits for you. A warn alert is raised either way, once per
  breach, and the breach is audited (`automation_budget_breach`).
- **Pacing or start estimate.** This is a hold, not a breach: the Automation
  stays active with the cursor on the member, one `budget_hold` decision is
  recorded, and the periodic check retries until the pace or estimate allows
  the start.
- **allocation_pct estimate.** Never pauses or blocks; it is only a labelled
  estimate.

At the reset time the daemon checks the policy again. If the Automation may
start it resumes (actor `budget`, audited as `automation_budget_resumed`, with
an info alert). If the ceiling is still reached it is moved to blocked once, so
a pause never loops. A blocked Automation never resumes by itself: raise the
ceiling or wait for the window, then resume it. Resume re-checks the policy and
refuses with a 409 that carries the reason while the ceiling is still reached.
Another daemon's usage counts toward a ceiling only for peers you opted in, and
that is not confirmed automatically.

### Where spend comes from

The daemon records the cost of every session on the LLM as it is reported,
priced at the configured API rates, and keeps it in a ledger under
`<data_dir>/autonomous/`. The ledger survives a daemon restart; entries
older than 31 days are dropped. It counts this daemon's sessions only,
unless peers are opted in (below).

Every autonomous launcher (workers, verifiers, rules-review, planner and
decompose sessions) stamps the session with its Automaton and task, and the
ledger entry carries that attribution with the session's tokens, active time
and tool calls. Per-Automaton cost in the [cost report](howto/cost-report.md)
therefore covers all of an Automaton's sessions, and deleting a session does
not remove its entry. Sessions that ran before this change have no
attribution and stay under `unattributed`.

In the Automaton grouping, spend with no Automaton id is split by role. Spend
whose role is `supervisor` (or another known non-Automaton role) shows under
**Supervisor and other**: it is real, owned work run outside any Automaton.
Only spend with no Automaton id and no role (blank, or `other`) stays under
`unattributed`. See
[the howto](howto/cost-report.md#supervisor-and-other-and-unattributed).

The checks status also reports an `attribution` check: how many
Automaton-launched ledger sessions carry no automaton id (`unattributed`, with
their `session_ids`). Read it when an Automaton's cost looks low; a non-zero
count means a launcher is not stamping its sessions. See
[the howto](howto/cost-report.md#checking-for-unattributed-sessions).

### The allocation estimate

Set `allocation_pct: true` on the budget to add an estimated
share-of-allocation figure to the status. It is this daemon's spend in the
window divided by a notional dollar allocation that **you** declare per plan
tier in `autonomous.plan_tier_allocation_usd` (for example
`{max_5x: 100}`), with the LLM's `plan_tier` choosing the entry. It is
always marked estimated, appears only when the tier and the allocation are
both set, and **never blocks or throttles anything**; only `ceiling_usd`
does. The table is operator policy, not a provider-published figure; the
default is empty.

### Counting a peer's spend

By default only this daemon's own spend counts. If the same account is also
used from another datawatch, name that peer in the budget's `peer_window`
(CLI: `--budget-peer-window peerA,peerB`). Listing a peer is the explicit
opt-in: only listed peers are asked, periodically in the background (never on
the admission path), for their own spend through `GET /api/budget/usage`, which reports local spend
only, so two daemons that count each other never count the same dollars
twice. The status shows one line per peer with its spend and whether it is
counted, and why not (`not opted in`, `not registered`, `unreachable`).

A peer that cannot be reached is skipped, not treated as full: the local
spend alone decides, and the failure is logged once per outage. The
fingerprint exchange (below) can help you decide which peers truly share the
account, but it never changes this list: it stays your explicit choice.

## Automation spending limit

An Automation can carry a spending limit: a dollar ceiling over a window.
It complements the per-LLM budget above. The per-LLM budget caps what one
LLM may cost across everything; the Automation limit caps what one chain of
Automata may cost, whichever LLMs they use. Both apply, and the tighter one
decides. An Automation with no limit is never stopped by dollars.

### What it covers

The limit counts the cost of every member Automaton of the Automation: the
sessions that did the tasks, the planning (decompose) sessions and the
verification and judge sessions. A member that is itself a nested Automation
counts the same way, down through its own members. Each session's cost is
counted once even if it is reachable twice. The figures come from the same
spend ledger the per-LLM budget uses, so there is no second set of numbers to
reconcile. Set `backend` on the limit to count only one LLM's spend; leave it
empty to count every member's spend.

A member can carry its own limit as well. It narrows the Automation's limit
and counts only that member's spend; it never widens it. When both apply, the
one with the least room left decides.

### Setting it

| Channel | How |
|---|---|
| REST | `POST /api/automations/{id}/set_budget` with the policy fields (below), `expected_version`, `actor` and `reason`; `member_id` targets one member's limit; `clear: true` removes the limit |
| MCP | `automation_set_budget` |
| CLI | `datawatch automation set-budget <id> --ceiling-type dollar --ceiling-value 40 --window week --pacing even` (add `--member <id>` for one member; `--clear` removes it) |
| Comm | `automation set-budget <id> ceiling_type=dollar ceiling_value=40 window=week pacing=even` (`member=<id>`; `clear=true`) |

The fields replace the whole limit each time. `ceiling_type` is `dollar` (the
only type that can stop work) or `allocation_pct` (an estimate, see below),
`ceiling_value` is above zero, and `window` is `automation` (the whole life of
the Automation), `day`, `week` or `month`. Optional: `pacing` (`none` or
`even`), `on_breach` (`pause`, the default, or `block`), `backend`,
`allocation_estimate`, `peer_window`, and the reset anchors `reset_time`
(24h `HH:MM`), `reset_weekday`, `reset_day` (1 to 28) and `reset_zone`.
A member's expected cost is set with `estimated_cost_usd` together with
`member_id`. Setting a limit does not change the Automation's status. It can
be set on a draft, active, paused or blocked Automation, and on a member that
has not finished.

Read it back from `GET /api/automations/{id}`, `automation_get`,
`datawatch automation get <id>` or the comm command `automation status <id>`.
Each Automation row of the autonomous status carries the same `budget` view
with `spent_usd` and a short `ceiling_display` such as `$12.40 of $40.00
(week)`. The view shows spend, ceiling, remaining dollars, the window, when it
resets or that the reset time is unknown, what a breach will do, and any
pacing hold.

### Windows and when they reset

A `day`, `week` or `month` window is one the daemon defines itself. It starts
at the most recent reset and ends at the next. Unless you set anchors, a day
resets at local midnight, a week on Monday and a month on the first, in the
daemon's time zone. Set `reset_time`, `reset_weekday`, `reset_day` and
`reset_zone` to line the window up with a provider's reset. The `automation`
window never resets: it covers the whole life of the Automation.

### Pacing

`pacing: none` (the default) lets spend run up to the ceiling at any speed.
`pacing: even` spreads the ceiling across the window: if spend is already
ahead of an even spread, no new member starts until the window has caught up.
Pacing needs a window that ends, so it does nothing on the `automation`
window. A pacing hold is not a breach. The Automation stays active, one
decision is recorded, and the periodic check retries.

A member with a declared expected cost is held the same way when starting it
would take spend past the ceiling. Without a declared cost a member starts
whenever spend is below the ceiling, except that a member being resumed uses
the spend it already had as its estimate.

### What happens on a breach

The ceiling is checked before any member starts: when the Automation is
activated, when it moves on to the next member, and before a whole fork
starts. It is also checked before a task of a member starts a new session.
Work already running when the ceiling is crossed is never cut off and runs to
completion, so spend can end a little above the ceiling. Set the ceiling a
little below the figure you must not exceed.

When the ceiling is reached:

- **The reset time is known** (a day, week or month window, or a reset time
  parsed from a provider's rate-limit message) and `on_breach` is `pause`.
  The Automation pauses and resumes by itself at the reset, with no action
  from you. If the ceiling is still reached when the time comes, it is
  blocked instead, once, so a pause never loops.
- **The reset time is unknown** (the `automation` window with no parsed
  reset), or `on_breach` is `block`. The Automation is blocked and waits for
  you. Raise the ceiling or wait for your own budget to refill, then resume
  it. Resume checks the limit again and is refused with the reason while the
  ceiling is still reached.
- **Either way** an alert is raised once for the breach, the breach is
  recorded in the audit trail, and the Automation's decision log says why.
  Its current state (paused or blocked, since when, and the time it will
  resume if it will) is in the `state` field of the budget view.

### The estimate

Set `allocation_estimate: true` to add an estimated share-of-allocation
figure. It divides the spend by a notional dollar allocation you declare per
plan tier in `autonomous.plan_tier_allocation_usd`. It is always labelled
estimated, it is off by default, and it never pauses or blocks anything. A
limit of type `allocation_pct` behaves the same way: it only shows the
estimate. Only a `dollar` ceiling stops work.

### Counting another daemon's usage

By default only this daemon's spend counts. If another datawatch spends on the
same account, name that peer in `peer_window` (and set `backend`, because peer
usage is reported per LLM). Only the peers you name are asked, and only for
their own local spend, so two daemons that count each other never count the
same dollars twice. Nothing writes to the list: even a confirmed fingerprint
match (below) does not add the peer to it, so it stays your explicit choice,
and the status says so beside every counted peer. A peer that cannot be
reached is skipped and counts as zero, so a peer outage never stalls your
work.

---

## Resource fingerprint exchange between federated peers

When two daemons both opt the other in, they periodically exchange **hashes**
of their shared-resource fingerprints and flag a hit as a **pending match** —
you decide, nothing is automatic:

- **Confirm** — the two daemons hold the *same underlying resource*. For a
  compute node, this starts counting the peer's admitted work against your
  admission capacity (one shared pool, not two); rejecting it again removes
  the count.
- **Reject** — the resources stay separate. A reject also undoes a prior
  confirm, and the record then stays rejected.

What's compared: the **compute node's own identity** as reported by the node
itself (its GPU UUID, or the cloud instance ID the platform reports) and the
**billing-group label** you set on LLM entries that bill against one shared
account (the LLM's `billing_group` — a label, up to 64 characters, empty = no
group). Node hostname, IP address and node names are never part of the
comparison, and a node with no resolvable identity is skipped rather than
matched against a guess.

### Opting a peer in

The flag is `fingerprint_sync` on the peer record. Opt-in is **per peer, on
both sides** — here you opt the peer in *and* you must be opted in on the
peer's own record of you; the default is `false` in both directions. The
daemon also has to carry the `federation:fingerprint` capability (full-control
set only) — a peer token without it cannot read the exchange endpoint at all.

- **PWA**: Settings → Federation Peers → the opt-in toggle on the peer form,
or the checkbox when adding a peer.
- **CLI**: `datawatch federation peer add --name beta --url … --fingerprint-sync` /
  `datawatch federation peer update beta --fingerprint-sync` — `--fingerprint-sync=false`
  turns it off again (never send an empty value to "reset" it; unset means
  unchanged).
- **Comms**: `federation peer fingerprint <name> on|off`.
- **MCP**: `federation_peer_add` / `federation_peer_update` with `fingerprint_sync`.
- **REST**: `POST /api/federation/peers` / `PUT /api/federation/peers/<name>` with `fingerprint_sync`.

To label an LLM entry: PWA Settings → Compute → the billing-group field on
the LLM entry; `datawatch llm add|update … --billing-group <label>`; comms
`llm add|update … billing_group=<label>`; or `llm_update` / `llm_add`
(`billing_group`). Use the **same label on both daemons** for the entry that
bills against the shared account.

### Seeing matches and deciding

A match appears as `pending` after the next reconciliation pass (the default
interval is about 10 minutes, so not seconds). Where to act:

- **PWA**: the pending panel in Settings → Federation Peers shows one row per
  match (kind, both resource names) with *Confirm* / *Reject*; confirmed
  matches stay listed (collapsed) and each row keeps a *Reject*.
- **CLI**: `datawatch federation fingerprint list [--state pending|confirmed|rejected]`,
  … `confirm <id>`, `reject <id>` — the id is the one in the first column.
- **Comms**: `federation fingerprint list [state]`, `federation fingerprint confirm <id>`,
  `reject <id>` — an unknown id gets the usage line back, nothing is sent.
- **MCP**: `federation_fingerprint_matches` (list), `federation_fingerprint_confirm`,
  `federation_fingerprint_reject`.
- **REST**: `GET /api/federation/fingerprint-matches`,
  …/{id}/confirm`, `/reject` (the decision routes echo back the updated record).

Every confirm/reject is written to the audit log (`fingerprint_match_decision`).

### What you are (not) sending

The exchange never sends **raw values** — node names, addresses, the
billing-group label, tokens, credentials, *never*. What goes on the wire are
**per-peer-pair hashes**: the same value hashes to a different string for
each peer pair, and each side's label/identity is hashed on its own daemon
before it leaves. Neither side can reverse one hash into the other side's
value, and a peer can't tell whether two of your entries share a label unless
you confirm a match yourself.

### Limits you should know about

- A peer that is unreachable when the exchange runs is **skipped, not
  treated as full**: the local decision alone proceeds, and the failure is
  logged once per outage — a peer outage never stalls your daemon.
- The **billing-group hash only proves that two daemons carry the same
  label**; it does not prove the accounts are actually shared. Use it as a
  strong hint to verify, not as verification itself.
- A pending match is inert: only a confirmed one starts counting the peer's
  admitted hold against local capacity.
- This is not a new budget: confirming a shared node changes admission
  (capacity), and a confirmed shared billing account is something you then
  choose to add to a budget's `peer_window` yourself. The list never
  changes on its own.

The full operator walkthrough and security walkthrough, with a
recommended two-daemon live test, is in `docs/howto/federation-fingerprint.md`.

---

## Capacity visibility and audit trail

Every task that waits says why, in the same words on every surface, and the
waits, admissions, usage back-offs and budget transitions are written to the
audit log.

**Reading a wait.** `autonomous_status` (REST `GET /api/autonomous/status`)
lists queued tasks under `queue` and running tasks under `holdings`;
`GET /api/capacity` (MCP `capacity_status`, `datawatch capacity`, the `capacity`
chat command) adds pools, holders, back-off flags and per-LLM budgets. The
Automata task detail and the session Status tab show the same reason with a
cause label (pool full, node busy, back-off, budget, cool-down, awaiting
external, tree lock) and the time the wait ends, when known. The PWA Capacity
card shows pools with limits and holders, back-off flags, and budget spend
bars; its allocation share is an estimate and never blocks anything.

**Back-off flags across a restart.** Usage back-off flags are saved to
`<data_dir>/autonomous/backoff.json` (mode 0600) on every set, clear and
expiry and once more on shutdown, and reinstalled at daemon start before the
boot-resume pass, so a restart does not release work into a limit that is still
in force. Expired flags are dropped; a corrupt file is logged and ignored. Each
restored flag writes a boot-resume entry (`backoff_restored`), a warning alert
(**Back-off restored after restart**) and an `autonomous_usage_backoff_restored`
audit event. Restoring never ends or signals a session. The review reserve is
separate: while a restored flag is up, the review roles (guardrail judges,
verifiers, planning) still get their bounded admission path on that backend,
built from `autonomous.backoff_reserve_for_review` (default
`1`; `0` disables it) and `autonomous.backoff_reserve_tokens_per_hour`
(default `0` = no one-hour token budget), settable from any config surface
(YAML, REST, MCP, CLI, comm, PWA — see docs/howto/usage-backoff.md). The reserve's own state — the rolling
token stamps and its in-flight verdicts — is in memory only and does not
survive a restart. Deleting the file while
the daemon is stopped forgets all flags; clear a single flag with
`datawatch usage-backoff clear <backend>` instead.

**Still to review (operator).** The restore is unit-tested and wired into the
start and shutdown paths, but not yet confirmed on a live daemon: set a flag
(`datawatch usage-backoff set claude-code 30`), restart with
`systemctl --user restart datawatch`, and check that `datawatch usage-backoff
status` still lists it, that the alert and the `backoff_restored` boot-resume
entry appear, and that a queued task for that backend shows a `backoff:` wait
and no running session was touched. Also confirm that a hard kill (no shutdown
flush) still restores the last flag written by a set or clear, and decide
whether a flag restored with an unknown reset time should keep its original
window or restart the maximum wait.

**Reading the history.** Eleven actions record the capacity and budget
machinery: `autonomous_capacity_wait`, `autonomous_capacity_admitted`,
`autonomous_usage_backoff_set`, `autonomous_usage_backoff_cleared`,
`autonomous_usage_backoff_auto_cleared`, `autonomous_usage_backoff_restored`,
`autonomous_usage_backoff_reserve_admitted`,
`autonomous_usage_backoff_reserve_refused`,
`autonomous_budget_ceiling_wait`,
`autonomous_budget_window_resumed` and `autonomous_budget_window_rollover`.
Each is written once per change, not once per poll. All four surfaces take
the same filters (`actor`, `action`, `subject`, `session_id`, `since`,
`until`, `limit`), and an `action` ending in `*` is a prefix match:

```bash
datawatch audit --action 'autonomous_budget_*' --subject claude-code --limit 20
```

REST `GET /api/audit`, MCP `audit_query` and the `audit` chat command
(`audit action=autonomous_budget_* subject=claude-code`) take the same
filters. The full table of causes, example texts, actors, subjects and values
is in [howto/automata-capacity.md](howto/automata-capacity.md).

---

## Priority by kind and defect intake (`autonomous.priority_by_kind`, `autonomous.defect_intake_automation`)

Where an Automaton lines up in the capacity queue is decided by three rules, in order: the **explicit pin** on the Automaton (a priority set directly on the record; it always wins, including an explicit 0), then the **kind table** (`autonomous.priority_by_kind`, read through the Automaton's effective kind), then **0**. The rule that set the priority is recorded on the record as `priority_source`: `explicit`, `kind` or `default`. The web app shows a priority badge with the source and a tooltip.

The shipped table is bug=80, maintenance=70, feature=20, other=0; `other` is the fallback row a kind with no row of its own resolves to. Setting a kind names it exactly as given (a 0 holds it at the back) and kinds you leave out keep their shipped value; values are integers ≥ 0 only — a non-number, a fraction or a boolean is refused and nothing is written. `{}` or an empty string clears the table back to the shipped defaults. Both keys are read live; no restart.

| Key | Default | Meaning |
|---|---|---|
| `autonomous.priority_by_kind` | absent (shipped table: bug=80, maintenance=70, feature=20, other=0) | The kind → capacity-queue priority table. Integer values ≥ 0; a non-number, a fraction or a boolean is refused and stored nowhere. `{}` or the empty string clears it back to the shipped defaults. The full guide is [howto/autonomous-priority-by-kind.md](howto/autonomous-priority-by-kind.md). |
| `autonomous.defect_intake_automation` | empty (off) | The Automation that new kind:bug defect filings are offered to. Empty records the filing as `not_configured` and offers it to nothing — it is never guessed. Only kind-bug filings are handled; any other kind is recorded as `skipped`. The outcome lands on the Automaton as `defect_intake {outcome, automation, message, at}` with `outcome` one of `offered`, `not_configured`, `skipped`, `error`, and intake never fails or blocks the filing. |

The per-Automaton pin has no CLI subcommand (the related `datawatch session priority <id> <n>` sets a *session's* queue priority, not an Automaton's); use REST `POST /api/autonomous/prds/{id}/set_priority` or the MCP `autonomous_prd_set_priority` tool.

### Surfaces

| Surface | Read the settings | Change the settings | Pin one Automaton |
|---|---|---|---|
| REST | `GET /api/autonomous/config`, `GET /api/autonomous/prds/{id}` (`priority`, `priority_source`, `defect_intake`) | `PUT /api/autonomous/config`, `PUT /api/config` | `POST /api/autonomous/prds/{id}/set_priority` |
| MCP | `autonomous_config_get`, `autonomous_prd_get` | `autonomous_config_set` | `autonomous_prd_set_priority` |
| CLI | `datawatch autonomous config-get` | `datawatch autonomous config-set '{"priority_by_kind":{...}}'`, `datawatch config set autonomous.defect_intake_automation <name>` | — |
| Comm channel | — | `configure autonomous.priority_by_kind=bug=90,other=0`, `configure autonomous.defect_intake_automation=<name>` | — |
| PWA | Automaton record (priority badge with source tooltip) | Settings, the `autonomous.priority_by_kind` and `autonomous.defect_intake_automation` fields | — |

---

## Lane fill (`autonomous.lane_fill`)

Lane fill keeps the GPU and Claude lanes busy. On every poll the planner looks at the lanes and the queue and decides what each idle lane should start. It is in **shadow** mode by default: it records every decision it would make and starts nothing. Switch `autonomous.lane_fill.mode` to `on` only after the shadow comparison in [howto/automation-lane-fill.md](howto/automation-lane-fill.md) has passed.

**Finished or stalled Automaton.** A lane is held only by a running Automaton with live work: a live worker, test, verifier or judge session, a capacity lease still held, a task starting, or a verified task's merge still inside its window. One that has finished its tasks (waiting on the completion review), has no startable task, or whose task-branch merge has been pending past `autonomous.lane_fill.stalled_merge_minutes` with no progress does not occupy its lane and is shown as waiting with its reason; it is listed in the status `waiting` list with `wait_reason` and `reason_code` (`waiting_review_merge`, `merge_stalled`, `no_task_startable`), and its lane is left idle for the next eligible work. Lane fill never starts a second run of a waiting Automaton. A stalled merge follows the mode: `shadow` records it as a decision only; `on` raises one "Task merge stalled" warning alert and retries the merge (a merge held for the operator is alerted, never retried). See [howto/automation-lane-fill.md](howto/automation-lane-fill.md#a-running-automaton-with-no-live-work).

**Verifier-wait lane.** A lane whose occupant is running but all of its work is stalled waiting on a verification slot is not idle: the status shows it as `state: "waiting_verifier"` with `waiting_on_verifier: true` and the `wait_reason` from the wait queue, the lane line reads "waiting on verifier: <reason>", and the idle-lane alert names the wait and its reason before it fires. With `autonomous.lane_fill.count_verifier_wait` on (the default) such a Claude lane counts available, because the waiting occupant is not spending Claude usage; `false` keeps it busy. In shadow mode this counts nothing as a start and records a would-start, as with every other lane fill decision. See [howto/automation-lane-fill.md](howto/automation-lane-fill.md).

| Key | Default | Meaning |
|---|---|---|
| `autonomous.lane_fill.mode` | `shadow` | `off` (nothing runs), `shadow` (decide and record, start nothing) or `on` (carry the decisions out). |
| `autonomous.lane_fill.gpu_mode`, `autonomous.lane_fill.claude_mode` | empty | The mode for one lane kind. Empty inherits `mode`, so both kinds read shadow by default. Only the decisions of a kind whose mode is `on` are carried out; a kind set to `off` plans and records nothing for its lanes; the other kind is unaffected. Set it back to `shadow` and execution stops on the next poll, with no restart and without touching anything already started. Each change of a kind's effective mode writes a `lane_fill_mode` audit entry (kind, old mode, new mode). The status `modes` object (`{"gpu": ..., "claude": ...}`) shows the mode in effect per kind, and `mode` stays the base mode. Automata lane fill refuses are never started in any mode. |
| `autonomous.lane_fill.stale_after_hours` | `72` | Hours an Automaton may go without a change before lane fill calls it stale and does not start it. `0` turns the rule off. |
| `autonomous.lane_fill.host_down_after_minutes` | `10` | Minutes a pool host may stay unreachable before lane fill treats it as down and judges the lanes from the readable hosts; it is then listed under `evidence.degraded`, not as a blocker. `0` never treats an unreachable host as down. A host that holds work or has a lane placed on it always blocks. |
| `autonomous.lane_fill.stalled_merge_minutes` | `30` | Minutes a verified task's merge into the Automaton branch may stay pending without progress before the Automaton stops holding its lane; with mode `on` the stalled merge is alerted once and retried. `0` turns the rule off (a pending merge keeps the lane). |
| `autonomous.lane_fill.require_confirmed_proposal` | `true` | An implementation Automaton is taken only when its proposal file carries a `Confirmed: yes` line. The proposal is the `docs/plans/<name>.md` path that its title or spec names on an explicit proposal field or line — a path that is merely mentioned names no proposal, and the plan folder's README is never one. Research, operational, personal and defect Automata, and an Automaton whose title or spec states that its own job is to write the proposal, are exempt; an Automaton that writes a proposal is never gated on the `Confirmed: yes` line of the proposal it is producing. `false` turns the rule off. |
| `autonomous.lane_fill.check_main_carries` | `true` | An Automaton whose work the default branch already has is skipped. |
| `autonomous.lane_fill.require_worktree` | `true` | An Automaton with a recorded worktree is taken only when the worktree is real and registered. |
| `autonomous.lane_fill.lane_counts_from_caps` | `true` | The lane count of a type is the sum of the in-flight caps of its enabled LLM entries. `false` uses `gpu_lanes` and `claude_lanes` as written. |
| `autonomous.lane_fill.gpu_lanes` | `2` | GPU lanes on the local model pool. |
| `autonomous.lane_fill.claude_lanes` | `3` | Claude lanes. `0` means none. |
| `autonomous.lane_fill.idle_alert_minutes` | `30` | How long a lane may sit idle with eligible work waiting before one alert. `0` turns the alert off. |
| `autonomous.lane_fill.decompose_ahead_min` | `2` | Decomposed Automata kept ready per lane type. |
| `autonomous.lane_fill.poll_seconds` | `60` | Seconds between planner polls. Values below 5 are raised to 5. |
| `autonomous.lane_fill.gpu_backend` | `pi-prompt` | Backend the GPU lanes run. |
| `autonomous.lane_fill.gpu_model` | empty | Model the GPU lanes run. Empty leaves it to the backend. |
| `autonomous.lane_fill.claude_backend` | `claude-code` | Backend the Claude lanes run. |

Every key is read live. Mode and threshold changes apply on the next poll, with no restart. A bad value is refused and nothing is written.

**Lane preference.** Each Automaton has a lane preference, `gpu`, `claude` or `any` (the default). It is stored on the Automaton, and the planner honours `gpu` and `claude` exactly. Set it per Automaton: REST `POST /api/autonomous/prds/{id}/set_lane_preference`, MCP `autonomous_prd_set_lane_preference`, CLI `datawatch autonomous prd-set-lane-preference <id> gpu|claude|any`, comm `autonomous set-lane-preference <prd-id> gpu|claude|any`, or the Lane preference select in the Automaton settings form.

### Lane fill surfaces

| Surface | Read the status | Change the mode or a threshold | Set a lane preference |
|---|---|---|---|
| REST | `GET /api/autonomous/lane-fill?limit=N` (`limit` 1 to 1000, default 50) | `PUT /api/config` with the `autonomous.lane_fill.*` key | `POST /api/autonomous/prds/{id}/set_lane_preference` |
| MCP | `autonomous_lane_fill_status` | `autonomous_config_set` with `lane_fill_mode` and the other `lane_fill_*` arguments | `autonomous_prd_set_lane_preference` |
| CLI | `datawatch autonomous lane-fill [--limit N] [--json]` | `datawatch config set autonomous.lane_fill.mode on` | `datawatch autonomous prd-set-lane-preference <id> gpu\|claude\|any` |
| Comm channel | `autonomous lane-fill [limit]` | `configure autonomous.lane_fill.mode=on` | `autonomous set-lane-preference <prd-id> gpu\|claude\|any` |
| PWA | Automata tab, Automation sub-tab, the **Lane fill** card (reloads every 5 seconds) | Settings → General → Autonomous, the Lane fill fields | Automaton settings form, **Lane preference** select |

**Shipped work never runs.** `autonomous.shipped_refusal` (default `on`, applies live) makes the daemon refuse to start, approve or decompose an Automaton whose own record has a release and a merge commit, and any archived, cancelled, completed or rejected one. Every lane fill poll marks queued shipped work delivered (completed, never cancelled) and keeps the reason on the Automaton. Run `shadow` first to see what it would refuse in the daemon log; `off` turns it back off. A built Automaton (`built_awaiting_proof`) is refused in every mode, and force does not lift it; reset it to draft to run it again. To run shipped work anyway use `datawatch autonomous prd-run <id> --force --reason "..."`; the force is audited and covers only that merge commit. See the [how-to](howto/automation-lane-fill.md#shipped-work-never-runs). An Automation that reaches a member whose own record already shipped skips it and goes on to the next member on every node (the member ends `completed` with outcome `already_shipped`, with a `member_delivered` decision and an audit entry); it blocks with a clear message only when a later member builds on that member's branch.

**Closed work carries an outcome.** `autonomous.closed_outcome_archive` (default `on`, applies live) makes the archive step refuse a finished Automaton with no outcome the daemon can prove from its record, one whose outcome is `held` or whose hold is not met, and one whose spec declares a hold with no recorded outcome; cancel, reject and archive record `delivered` (a shipped record), `dropped` (a rejection, or a cancel with work left undone) or the operator's explicit class (`delivered`, `superseded`, `dropped`, `held`, with `delivered_via` naming the twin or the replacement) in the same step. The supervisor loop's close step keeps what it cannot label and counts it in its detail; it never archives running, planning, paused, held or queued work. The deploy-after-ship step writes a deploy record (version, time, host, health result) onto every Automaton shipped in the release it deployed. `autonomous.closed_outcome_check` (default `shadow`) runs the standing check: no outcome, completed with no shipped record, shipped with no deploy record on a host that deploys after ship, deployed version older than shipped, and delivered work whose intent proof no longer holds (re-run once a day). Read it with `GET /api/autonomous/outcome-check`, MCP `autonomous_outcome_check`, `datawatch autonomous outcome-check`, chat `autonomous outcome-check` or the Closed work check card on the Housekeeping sub-tab. See [howto/closed-work-outcome.md](howto/closed-work-outcome.md).

**Eligibility reasons.** Before a queued Automaton gets a lane, lane fill checks eleven rules and the first that refuses it gives the `eligibility_reason` on the `blocked` decision: `operator_hold` (an operator put the Automaton on hold; release it to clear), `held`, `sequenced_after_unshipped`, `stale`, `proposal_not_confirmed`, `proposal_missing`, `main_carries_work`, `worktree_invalid`, `already_shipped` (the Automaton's own record carries a release and a merge commit: it never starts and the daemon marks it delivered; see the shipped-work rule below), `operator_pause` (the operator has paused new work, globally or for the Automaton's project; resume it to clear) or `plan_coverage_blocked` (a `needs_review` Automaton whose stored plan-coverage record fails the approve gate in `block` mode with no covering acknowledgment; lane fill refuses it up front, takes the next eligible Automaton instead, and never acknowledges on the operator's behalf — the only remedies are a re-decompose with a plan that covers the spec or an explicit acknowledgment of exactly that failing surface (`AcknowledgePlanCoverage`); see the [plan requirement coverage gate](#plan-requirement-coverage-gate-autonomousplan_coverage_check) above). The two proposal rules apply only to an implementation Automaton whose title or spec names the proposal on an explicit proposal field or line; research, operational, personal and defect Automata are exempt, and so is any Automaton whose title or spec states that its own job is to write the proposal — it is never gated on the `Confirmed: yes` line of the proposal it is producing. A refused Automaton is never started in any mode, and it no longer counts as eligible work, so the supervisor watch's `idle_lane_eligible_work` finding does not fire for it and the lane's own idle alert does not fire either: a lane whose whole waiting queue is refused shows the `blocked <id>: <reason>` line as its newest decision and keeps no idle alert — that is the refusal rules working (for example, a lane left idle by a single
`plan_coverage_blocked` Automaton), not a stuck lane; a lane that also has an
eligible Automaton still starts it on the next poll. A check that cannot be made (git or the filesystem cannot be read) gives no answer and never refuses. What each reason means and how to clear it is in [howto/automation-lane-fill.md](howto/automation-lane-fill.md).

**Lane counts.** With `lane_counts_from_caps` on, the number of lanes of a type follows the LLM concurrency caps, the same ones the capacity pools use: a Claude backend capped at one session gets one Claude lane however high `claude_lanes` is. The configured count is kept when an enabled entry on that backend is unlimited, when no enabled entry runs that backend, or when the configured count is `0`. The status `lane_counts` object shows `configured`, `effective` and `source` (`llm_caps` or `config`); the CLI prints `Lane counts: gpu 2 of 2 (config), claude 1 of 3 (LLM caps)`. Raise the cap on the LLM entry to get more lanes.

**Pool evidence and node certificates.** Lane fill reads the loaded models of each pool host over `/api/ps`. A registered compute node on https is read with the node's own certificate settings (`tls_ca_file`, `tls_cert_fingerprint` or `tls_insecure_skip_verify`). If the certificate is not trusted, `evidence.error` names the node and says which of the three to set; the address is not shown, and the GPU lanes stay blocked rather than being reported idle until the node is fixed. An unreachable node that holds no work and has been down for `host_down_after_minutes` is instead listed under `evidence.degraded`, and the lanes are judged from the other nodes. See [howto/compute-nodes.md](howto/compute-nodes.md).

**Turning it on, GPU first.** Both lane kinds ship in shadow. Compare lane fill's decisions with the supervisor's own checks for a full day, then set `autonomous.lane_fill.gpu_mode` to `on`, watch, and only then set `claude_mode` to `on`. To go back, set the kind to `shadow`; it takes effect on the next poll and leaves started work alone. The full procedure is in [howto/automation-lane-fill.md](howto/automation-lane-fill.md).

**What the status shows.** Each lane with its occupant or its blocker, the queued eligible counts for GPU and Claude work, the pool evidence (active GPU sessions and loaded models, or the error when a pool host could not be read), the newest decisions with whether each was executed, the idle-lane alerts, and the `waiting` list: every running Automaton that holds no live work, with its reason code (`waiting_review_merge`, `merge_stalled`, `no_task_startable`). A waiting Automaton's lane shows idle. In shadow mode a decision with `executed: false` is a would-start and must not be read as a start.

**Restart.** The decision history (up to 1000 decisions) is kept in a file in the autonomous data directory and reloads after a restart. Nothing is decided until boot recovery has finished, so Automata that were running are not read as idle lanes. A started Automaton is never started a second time. Idle timers start again after a restart, so an idle lane alerts only after a full threshold from the restart.

**What lane fill never does.** It never merges finished work. It never judges design or difficulty. It never holds GPU work because of Claude usage limits, since GPU lanes cost no Claude usage and the planner does not read usage or budget. It never starts an Automaton that is held (a `HOLD` line, "do not run", "sequenced last", or "sequenced after" an unfinished Automaton). It adds no second start path: every start in `on` mode goes through the normal admission, approval and quality-gate rules.

**Known gaps before `on`.** The plan's open questions are still open: whether `on` mode may approve a review-pending Automaton through the approve call (the shipped code does for the ones the gates let through; a review-pending Automaton the coverage gate blocks is refused as `plan_coverage_blocked` instead of being started and left stuck), whether an Automaton on a backend other than the GPU or Claude backend counts toward lane occupancy, and the default Claude lane count and alert minutes. Answer them before switching to `on`.

---

## Create-time overlap check and shadow mode (`autonomous.automation.create_search_mode`)

When an Automaton is created, the daemon can check whether an existing Automaton, a plans-registry row or an unmerged Automaton branch already covers the same work, and report any match as an overlap warning. The check never blocks a create and never changes what it finds. The full guide is [howto/automaton-search-before-create.md](howto/automaton-search-before-create.md); the data flow is [flow/automaton-create-overlap-flow.md](flow/automaton-create-overlap-flow.md).

| Key | Default | Meaning |
|---|---|---|
| `autonomous.automation.create_search_mode` | `shadow` | `off` (no check), `shadow` (check and record in the audit log; the create reply is unchanged) or `on` (check and add `overlap_warnings` to the create reply). |
| `autonomous.automation.create_search_threshold` | `0.5` | Score a match must reach, above 0 and at most 1. A match also needs at least three shared words. |

Both keys are read on every create, so a change applies at once with no restart. A bad value is refused and nothing is written.

**Shadow mode.** It is the default so you can test the matching on real work before anyone sees a warning. Each create writes one audit entry with the action `automaton_create_search`, the new Automaton as its subject, and the mode and the warnings the check would have shown (an empty list when it found none). Read them with `datawatch audit --action automaton_create_search`, then compare each one with what the supervisor did with that Automaton: right warning, noise, or missed. Raise the threshold for noise, lower it for misses, and switch to `on` when both are low enough.

**Reading overlaps by hand.** `GET /api/autonomous/overlap?title=...&spec=...`, `datawatch autonomous overlap`, the comm verb `autonomous overlap <text>` and the MCP tool `autonomous_overlap_search` run the same search at any time, in every mode, and write nothing.

**If the check fails.** A source that cannot be read becomes an `unavailable` warning and the others still run. If the whole search fails, the daemon logs one `[overlap]` line and the create replies as if the mode were `off`. A failure never fails a create.

---

## Repo CI watch (`autonomous.automation.repo_ci_watch`)

Repo CI watch stands over the repository's CI: on every poll it reads the head of `main` (or the default branch) and the newest `tag_count` release-shaped tags (`v<M>.<m>.<p>`) across every workflow that ran on those head commits, keeps one record per run, and classifies each run as `none`, `infra`, `security`, `policy`, `code_or_test`, `judging` or `hung`. In `on` mode only, it takes the budgeted actions: at most one rerun of an `infra` run per run id (while the infra retry budget holds), one cancel of a run that hung, and the retention deletion of superseded runs named by a green record. It is **off** by default. The full behaviour, the classification rules, the shadow-mode comparison and the never-does list are in [howto/automation-repo-ci-watch.md](howto/automation-repo-ci-watch.md).

| Key | Default | Meaning |
|---|---|---|
| `autonomous.automation.repo_ci_watch.mode` | `off` | `off`, `shadow` (decide and record everything, write nothing, no alert) or `on` (the actions are taken, budgeted). |
| `autonomous.automation.repo_ci_watch.repos` | empty | Absolute paths of the repositories to watch; empty means nothing is watched. |
| `autonomous.automation.repo_ci_watch.poll_seconds` | `300` (unset or `0` reads `300`) | Seconds between polls; below 60 is refused on write (minimum 60). |
| `autonomous.automation.repo_ci_watch.alert_minutes` | `30` | How long a non-green run may sit before the once-per-episode alert; `0` turns the alert off. |
| `autonomous.automation.repo_ci_watch.tag_count` | `5` | Newest release tags covered per poll; `0` means none. |
| `autonomous.automation.repo_ci_watch.hung_after_minutes` | `60` | Minutes a run may stay pending before it is hung (minimum 1). |
| `autonomous.automation.repo_ci_watch.security_workflows` | empty | Workflow names classified `security` (record-only, never rerun). No names are shipped: unset or empty means no run is classified `security`, and each recorded run carries a note saying that none are named. |
| `autonomous.automation.repo_ci_watch.delete_superseded` | `report` | `report` (name the superseded runs, do not delete) or `delete` (in `on` mode the pass issues the retention deletions, on the later pass). |

Every key is read live; a bad value is refused on write by every path (unknown `mode`, non-absolute repository path, `poll_seconds` below 60, negative `alert_minutes` or `tag_count`, `hung_after_minutes` below 1) and nothing is written. The infra retry budget is the Manager's `RetryPolicy["infra"]` (`retry_policy.infra`); **unset reads 0 — no automatic reruns at all**, and a rerun is at most once per run id, shared across the repository·ref·workflow while the budget holds; a rerun that errors is not counted as spent.

**`security` and `policy` runs are record-only.** A failed security workflow is evidence, not a flake: the pass never reruns it, and not even as a would-rerun in shadow mode. The record carries the classification and the run URL, so the operator sees which security workflows are failing, on which ref, and for how long. `policy` is a judge verdict — at most one judge call per poll, on the first non-green run it meets; the verdict is cached per run id and never re-judged — and, like `security`, record-only. The other verdict, `code_or_test`, means the defect is in code or test and only the owner of the change can fix it: no automatic action either. `judging` is the transient state of a non-green run that had no verdict in this pass (the judge call was already spent, or failed) — not a verdict, and a later poll settles it.

**The one alert.** Once a non-green run has sat for `alert_minutes` (default 30; `0` turns the alert off), measured from its first-seen stamp, the pass raises exactly one alert per episode, naming the repository, ref, workflow, run, classification, first-seen stamp and run URL. The alert is stamped on the record as `alerted_at`, which is what keeps it once-per-episode. The alert raises in `on` mode only — shadow mode records its would-dos and raises no alert.

**Shadow mode records and never acts.** No rerun posts, no cancel posts, no deletions, no alert — the would-do lines on the record are the whole surface, and the read interfaces are identical in every mode.

**The automatic actions (on mode, budgeted).** At most one rerun of an `infra` run per run id, while the infra retry budget (`retry_policy.infra`; unset reads 0 — no automatic reruns at all) still has one for that repository·ref·workflow. One cancel of a run pending for more than `hung_after_minutes`, checked not-already-cancelled before the cancel is posted. Superseded-run deletions only when `delete_superseded` is `delete`, addressed by the recorded run ID, issued on the pass after the green record named the runs — never in shadow, and never on the pass that named them.

### Repo CI watch surfaces

| Surface | Read the state | Notes |
|---|---|---|
| REST | `GET /api/autonomous/repo-ci-watch?repo=…&status=…` | body: mode, alert_minutes, repos, last_poll_at, records newest first; the status filter accepts `green`, `failing`, `pending`, `hung`, `rerunning`, `superseded` — anything else is a 400 naming the values; an empty match is 200 with an empty list |
| MCP | `autonomous_repo_ci_watch` (read-only; `repo` / `status` filters) | same body as the GET route |
| CLI | `datawatch autonomous repo-ci-watch [--repo …] [--status …] [--json]` | table: repository, ref, workflow, status, classification, first seen, alerted |
| Comm channel | `autonomous repo-ci-watch` (alias `repo_ci_watch`) | mode line, then one line per record: repo, ref, workflow, status, classification, run URL; no arguments |
| Security failure reports | `security_failure_list`, `datawatch autonomous security-failure` and `autonomous security-failure` (alias `security_failure`) | the reports of failed `security` runs: see [Security failure report: stop and report](#security-failure-report-stop-and-report) |
| PWA | Automata tab, the **Repo CI watch** status line at the top of the tab | mode, failing/pending counts, last-poll age; refreshes every 30 s; hidden if the endpoint is unavailable |

Change the mode or a threshold: `PUT /api/config` (or Settings → General → Autonomous in the PWA) with the `autonomous.automation.repo_ci_watch.*` key, or `datawatch config set autonomous.automation.repo_ci_watch.mode shadow`, or `configure autonomous.automation.repo_ci_watch.mode=shadow` on the comm channel. Every change applies on the next poll — no restart.

**Restart.** The record history is in `<data-dir>/autonomous/repo_ci_watch.jsonl` and reloads after a restart. Records survive a stop (`mode: off` and a restart both keep the full history readable on every surface). A hung run's age is read from the CI run's own start time, so a restart does not reset the hung clock. A rerun or cancel in flight before the restart is not re-issued after it.

**What the watch never does.** It never merges, never starts or holds Automata — it watches the repository's CI runs, not the queue. It never reruns a `security` or `policy` run, in any mode, and never as a would-do. It never posts a second cancel for a run that is already resolving. It never issues a deletion in `off`, `shadow` or `report`, and never one on the pass that named the run. It never re-judges a run that already carries a verdict, and never re-alerts an already-alerted episode. It never spends retry budget it does not have. In shadow it writes nothing: the records and the would-do text are the whole surface, and no alert is raised. The shadow-mode comparison to do before `on` is in [howto/automation-repo-ci-watch.md](howto/automation-repo-ci-watch.md).

---

## Security failure report: stop and report

When a security check fails because of a dependency, the coordinator stops the Automaton line the failing commit belongs to and stores a **security failure report** for the run, instead of fixing the finding or documenting it away. The pass reads the repo CI watch's records: runs that are `failing`, classified `security` and on a workflow in `autonomous.automation.repo_ci_watch.security_workflows`. For each new run it reads the failed log (`gh run view <run> --log-failed`), reads the advisory identifier and the dependency from it, looks the advisory up, checks `security/accepted-risks.yml` for an entry with the same identifier, and finds the Automaton whose last completed task ended on the run's commit. A run is assessed once; a run that already carries a report is never assessed or alerted again. The full walk-through is in [howto/automation-security-failure.md](howto/automation-security-failure.md).

| Key | Default | Meaning |
|---|---|---|
| `autonomous.automation.security_failure.mode` | `shadow` (unset or empty reads `shadow`) | `off` (nothing is read, stored or stopped), `shadow` (the report is stored and a stop is only recorded as a would-do; nothing is stopped and no alert is raised) or `on` (the linked Automaton is stopped and one alert is raised at once). Any other value is refused on every write path. |

The security workflow set is read from `autonomous.automation.repo_ci_watch.security_workflows` and the alert time from the existing `autonomous.automation.triage_alert_minutes`; there is no other security failure key. With no workflow names set, no run is assessed, so an empty list of security failure reports does not mean the security workflows are green. The repo CI watch must itself be in `shadow` or `on` for there to be any failed security runs to read. Change the mode with `PUT /api/config`, `datawatch config set autonomous.automation.security_failure.mode on`, the `config_set` MCP tool, `configure autonomous.automation.security_failure.mode=on` on the comm channel, or Settings → General → Autonomous in the PWA. It applies on the next poll — no restart.

**The recommendation.** `upgrade` (a fixed version is known, whatever the registry says), `keep` (no fix, and the registry holds an entry for the advisory), `keep_no_entry` (no fix, and no entry: the operator adds one through the registry) or `unknown` (no fix, and the lookup or the registry read failed). There is no age or waiting clock: an advisory published an hour ago is acted on exactly like one published a year ago, and a missing publication date reads `unknown`.

**The action.** `stopped` (mode `on`, a dependency or CVE failure, and an Automaton line carries the commit: the Automaton is moved to blocked with the reason `security_failure_block`, and its triage record carries the report), `would_stop` (the same in `shadow`: one would-do line on the watch record, nothing stopped) or `report_only` (not a dependency failure, or no Automaton carries the commit; the note says which).

### Security failure report surfaces

| Surface | Read the report | Notes |
|---|---|---|
| REST | `GET /api/autonomous/security-failures?repo=…&status=…` | a JSON list, newest first; each entry has the run's identity (`repo`, `ref_kind`, `ref_name`, `workflow`, `run_id`, `run_url`, `status`) and the report under `report`; the status filter takes the repo CI watch states and anything else is a 400 naming them; an empty match is 200 with an empty list; GET only |
| MCP | `security_failure_list` (read-only; `repo` / `status` filters) | same list as the GET route |
| CLI | `datawatch autonomous security-failure [--repo …] [--status …] [--json]` | table: repository, ref, workflow, run, status, dependency, advisory, recommendation, action; without `--status` only open reports (watch status neither `green` nor `superseded`) |
| Comm channel | `autonomous security-failure [run-id]` (alias `security_failure`) | with no argument, the open reports as the CLI table; with a run id, the full report of that run, or a not-found reply |
| PWA | Automata tab → Automation view → Inbox sub-tab, the **Security failure** card beside the triage card | one block per report; refreshes every few seconds; hidden if the endpoint is unavailable |

**Accepting a risk is the operator's act.** The coordinator never writes a suppression: it does not touch `security/accepted-risks.yml`, the generated `.trivyignore` or the generated container table in `docs/security-review.md`. To accept a risk, add the entry to `security/accepted-risks.yml` and run `make security-registry-gen`, which validates the registry and regenerates both generated files. `make lint` runs `scripts/check-no-direct-ignore-writes.sh`, which fails when either generated file differs from what the registry produces. The coordinator never reruns a security run, in any mode, and never cancels or deletes one. It never resumes or restarts the Automaton it stopped.

**Restart.** The reports live on the repo CI watch records and reload with them. An Automaton that was stopped stays blocked across a restart.

---

## Supervisor loop (`autonomous.supervisor_loop`)

The supervisor loop keeps every Automaton moving. See [howto/supervisor-loop.md](howto/supervisor-loop.md) for what each step and job does and every setting.

| Where | What |
|---|---|
| REST | `GET /api/supervisor-loop/stats` — `enabled`, `jobs`, `jobs_enabled`, `runs`, `runs_ok`, `runs_validator_failed`, `runs_escalated`, `runs_error`, `retries`, `last_run_age_seconds` (-1 when no run is stored) |
| MCP / CLI / comm | `supervisor_loop_stats`, `datawatch supervisor-loop stats [--json]`, `supervisor stats` |
| Monitor tab | the **Supervisor loop** card, live over the stats broadcast (`supervisor_loop_*` fields); escalated and error counts above zero show as a warning |
| Prometheus | `datawatch_supervisor_loop_runs{outcome}`, `datawatch_supervisor_loop_jobs_enabled`, `datawatch_supervisor_loop_last_run_age_seconds` |

A rising `escalated` or `error` count, or a `last_run_age_seconds` far above the loop's pass interval, is the sign to read `GET /api/supervisor-loop/runs` and tune the model job's backend or model.

## Supervisor watch (`autonomous.automation.supervisor_watch`)

The supervisor watch is the daemon-side version of the supervisor script (`scripts/supervisor-watch.py`). On every coordinator poll, with no model call, it runs nineteen checks — twelve that the script also runs, `priority_stall` and `backlog`, which both the script and the watch now report, plus `worktree_not_registered`, `verify_script_not_executable`, `main_checkout_automaton`, `archived_unmerged` and `work_area_fallback`, which only the watch has and the comparison therefore shows as *only the watch* — and keeps one finding per kind and subject. The script also checks things the watch does not yet (an unreachable model host, node balancing, capacity lease holds, placement, commits ahead of origin); see [howto/automation-supervisor-watch.md](howto/automation-supervisor-watch.md) for the differences to expect in the comparison. The kinds are `tmux_restart`, `daemon_inactive`, `model_not_resident`, `task_failed`, `task_review_needed`, `automaton_not_merged`, `archived_unmerged`, `idle_lane_eligible_work`, `worktree_no_gomod`, `worktree_not_registered`, `worktree_silent`, `verify_script_not_executable`, `main_checkout_dirty`, `main_checkout_automaton`, `ci_red`, `ci_stuck`, `priority_stall`, `backlog` and `work_area_fallback`; each is explained in plain words in [howto/automation-supervisor-watch.md](howto/automation-supervisor-watch.md). The watch is report-only in every mode: it never merges, starts, holds, cancels or retries an Automaton and never restarts a service. A check that cannot tell (a probe that failed, a node that cannot be reached) reports nothing. A finding closes by itself when its check stops reporting it, and re-opens in place, keeping its first-seen time, if the problem returns.

**A priority stall line.** A `priority_stall` line — in an alert or in any read — means a priority-eligible Automaton (at or above `priority_floor`) has waited past `stall_threshold_minutes` for a lane to take it, and the watch is only reporting it; it never acts on its own. The decision is yours: clear a lane for it, adjust the floor or threshold, or leave the queue as it is if the wait is deliberate. Shadow mode behaves the same for this kind as for every other kind: the finding is marked *would alert* once it has been open for `alert_minutes`, and no alert is raised. The per-priority-band wait stats — how many Automata wait in each of the three fixed bands, the band's oldest wait and how many of its waiters have stalled — ride on the same reads: the `priority_bands` key in the REST list and stats bodies, a line in the CLI and comm verb, the rows on the PWA inbox and monitor cards.

| Key | Default | Meaning |
|---|---|---|
| `autonomous.automation.supervisor_watch.mode` | `shadow` (unset or empty reads `shadow`) | `off` (the pass does nothing), `shadow` (everything runs and is recorded, a finding open for the alert time is marked would-alert, no alert is raised) or `on` (the alert is raised, once per episode). |
| `autonomous.automation.supervisor_watch.alert_minutes` | `30` | How long a finding may stay open before its one alert; `0` turns the alert off; negative is refused. |
| `autonomous.automation.supervisor_watch.silent_minutes` | `60` | How long an Automaton with a task in progress may show no activity before `worktree_silent`; negative is refused. |
| `autonomous.automation.supervisor_watch.stall_threshold_minutes` | `30` | How long a queued Automaton at or above the priority floor may wait before a `priority_stall`; `0` is legal; negative is refused. |
| `autonomous.automation.supervisor_watch.priority_floor` | `80` | The priority at or above which a queued Automaton counts for `priority_stall`; `0` is legal (every queued Automaton qualifies); negative is refused. |
| `autonomous.automation.supervisor_watch.stall_wake` | `true` | Whether the daemon publishes one `priority_stall` event per stalled Automaton per blocker, which can wake the supervisor when the supervisor event wake is on. `false` stops the event; the finding and the read stay. The wake is not held back by `shadow`; `mode` `off` stops it. |
| `autonomous.automation.supervisor_watch.poll_seconds` | `60` (unset or `0` reads `60`) | The interval the script record's freshness is judged against (stale at three times this); below 60 is refused (minimum 60). |
| `autonomous.automation.supervisor_watch.script_output_path` | empty | The file the supervisor script writes with `--record`; empty means no comparison. |
| `autonomous.automation.supervisor_watch.tmux_restart_baseline` | empty | The starting point `tmux_restart` compares against; empty means that check reports nothing. |
| `autonomous.automation.supervisor_watch.main_checkout` | empty | The main checkout inspected for `main_checkout_dirty`; empty turns that check off. |
| `autonomous.automation.supervisor_watch.working_model` | empty | The model every registered compute node should keep loaded, checked by `model_not_resident`; empty means no working model is set and that check reports nothing. |

Every key is read live; a bad value is refused on every write path (unknown mode, negative minute threshold, `poll_seconds` below 60, a path or model name that is not text) and nothing is written. Change a key with `PUT /api/config` (or Settings → General in the PWA), `datawatch config set autonomous.automation.supervisor_watch.alert_minutes 15`, or `configure autonomous.automation.supervisor_watch.alert_minutes=15` on the comm channel; each change applies on the next pass, no restart.

**Shadow mode records and never acts.** It runs every check, records the findings, writes the triage-record note for a finding about one Automaton the first time it is seen, and marks a finding `would alert` once it has been open for `alert_minutes`. It raises no alert. It ships first so you can compare it with the script before you rely on it.

**Trying it in a sandbox.** `bash scripts/supervisor-watch-sandbox-check.sh` builds this tree, starts a throwaway daemon (shared daemon-library traps, scratch `HOME`, `server.proxy_sandbox_port: 0` so it never binds the production proxy port) and shows the watch raise `main_checkout_dirty` live in shadow. It touches no other daemon.

**The comparison record.** With `script_output_path` set, each pass compares its own kind-and-subject findings with the script's record file and stores the result: what only the watch raised, what only the script raised, and whether they agreed. The last 500 comparisons are kept, with a per-day tally; a day counts toward **days of full agreement** only when it had a comparison and every one agreed. A script record that is missing, unreadable or older than three times `poll_seconds` records no comparison at all — unavailable is never a disagreement. Run the script with `--record` more often than that window, or raise `poll_seconds`. Retire the script after one full calendar day of agreement with a recent last poll.

**The one alert.** In `on` mode a finding open for longer than `alert_minutes` raises exactly one warning alert per episode; the title names the kind and the subject and the body carries the finding's line and how long it has been open. The alert time is stamped on the finding (`alerted_at`), which keeps it to one, including across a restart. A finding that resolves and returns is a new episode. The alert reaches your chat channels through the existing alert fan-out.

**Priority stall wake.** When an Automaton at or above `priority_floor` has waited past `stall_threshold_minutes`, the watch pass publishes one `priority_stall` event naming the one blocker (`lane_full`, `plan_coverage_blocked`, `held`, `stale`, `proposal_not_confirmed`, `judge_timed_out`, `merge_pending` or `other_refusal`) and the one action that clears it. It repeats only when the blocker changes or after the stall clears; the memory is in process, so a restart wakes once more per stalled Automaton. The current stalls are read with `GET /api/autonomous/priority-stalls`, the `priority_stalls` MCP tool or `datawatch autonomous priority-stalls`; the read never wakes, approves, runs or acknowledges anything. See [howto/automation-supervisor-watch.md](howto/automation-supervisor-watch.md#priority-stall-wakes-the-supervisor) for the blockers, the one action each names and the defaults to review.

### Supervisor watch surfaces

| Surface | Read the state | Notes |
|---|---|---|
| REST | `GET /api/autonomous/supervisor-watch` | body: `mode`, `last_poll_at`, `findings` (open first, then most recently seen first), `comparison`, `priority_bands` (the per-band wait stats below); no parameters; 405 for any other method, 503 while the autonomous engine is disabled |
| MCP | `supervisor_watch_list` (read-only, no arguments) | same body as the GET route; an argument is refused |
| CLI | `datawatch autonomous supervisor-watch [--json]` | the mode, the last poll, one line per finding (kind, state, last seen, the operator line), one line per prioritization band that waits something (waiting count, oldest wait, stalled count), then the comparison summary; `--json` prints the body untouched |
| Comm channel | `autonomous supervisor-watch` (alias `supervisor_watch`) | the same lines as the CLI; no arguments |
| PWA | Automation view → Inbox sub-tab, the **Supervisor watch** card | mode, last-poll age, up to twenty open findings, one line per prioritization band that waits something, the comparison line; refreshes every 30 s; hidden if the endpoint is unavailable |

Per-band wait stats ride on the same read: the waiting Automata grouped into three fixed prioritization bands — **high** (80 or more), **medium** (50 through 79) and **low** (below 50) — each with how many of its Automata are waiting, the band's oldest wait in whole minutes and how many of the band's waiters also satisfy the watch's priority-stall rule. The bands are fixed, and a band with no waiting is omitted (an empty list means no waiting in any band).

### Supervisor watch monitoring

| Where | What |
|---|---|
| REST | `GET /api/autonomous/supervisor-watch/stats` — `mode`, `last_poll_at`, `last_poll_age_seconds` (-1 when it never polled), `findings_open` (includes the next two), `findings_would_alert`, `findings_alerted`, `findings_resolved`, `agreed_days`, `priority_bands` (the same per-band wait lines) |
| MCP | `supervisor_watch_stats` (read-only, no arguments) — the same object |
| Stats snapshot | `supervisor_watch_mode`, `supervisor_watch_findings_open`, `supervisor_watch_findings_would_alert`, `supervisor_watch_findings_alerted`, `supervisor_watch_last_poll_age_seconds`, `supervisor_watch_agreed_days`, and `supervisor_watch_priority_bands` (the per-band wait lines) on the WS stats broadcast |
| Web UI | Settings → Monitor → **Supervisor watch** | mode, open findings, would-alert, alerted, last poll age, days of full agreement, and one line per prioritization band that waits something — live over the stats broadcast. |
| Prometheus | `GET /metrics` → `datawatch_supervisor_watch_findings{state}`, `datawatch_supervisor_watch_agreed_days`, `datawatch_supervisor_watch_last_poll_age_seconds` |

**The triage note is written in shadow too.** The one thing shadow writes beyond the watch's own records is the triage-record note for an Automaton-scoped finding; it is text on a record the daemon already keeps, changes no state and raises no alert. `mode: off` stops it.

**Restart.** The findings are in `<data-dir>/autonomous/supervisor_watch.jsonl` and the comparison history in `<data-dir>/autonomous/supervisor_watch_comparisons.json`; both reload after a restart, and `mode: off` keeps them readable too.

**What the watch never does.** It never calls a model, never merges, never starts, holds, cancels or retries an Automaton, never restarts a service or reloads a model, and never writes to a repository, the CI service or a worktree. It never alerts in `shadow` or twice in one episode, never turns an unknown into a finding, and never counts a missing or stale script record as a disagreement.

---

### Housekeeping repairs: task chain

The `autonomous.housekeeping_repairs.task_chain` group (default `report`) has three repairs for stuck task chains: a task that failed only because a dependency failed is reset once the dependency is done (plain reset, never force); a final gate that failed on a stale gitignored docs mirror runs `make sync-docs` in the Automaton worktree and is retried once; a leaked marker or stray file that blocks a finish is removed with `git clean -f` only when it is untracked and inside the Automaton worktree, then the task is retried once. Each refuses, records a skipped entry and raises one alert when the cause is ambiguous, a second retry would be needed, or the file is tracked. The daemon runs the three repairs on the supervisor loop's schedule; the group defaults to `report`, so each records what it would do and changes nothing until the mode is `on`. The group setting is accepted from the config file and on every config set path (`config set` on the CLI, `PUT /api/config`, MCP `config_set`, the comm `configure` verb and Settings in the web UI). Never merges, ships, ends a session, or changes a model. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md).

### Housekeeping repairs: advance and judge

The `autonomous.housekeeping_repairs.advance_judge` group (default `report`) has three repairs for finished and review-blocked Automata: a running Automaton with every task finished is advanced to its next state by the normal completion step once the grace has passed (skipped while a live run holds it); an Automaton blocked by the rules review with no repair task gets one repair task made once from the review's real findings (add a task carrying them, then a plain reset) and the fact is recorded so it is never made again; an Automaton waiting to merge or ready to merge is only reported. Each refuses, records a skipped entry and raises one alert when a task is not finished, the judge repair was already made once, or the review recorded no findings. The daemon runs the pass, and each of the three makes at most one finding per Automaton from a single check of its state (finished tasks, a task in a final failed state, and the judge flag never mix in one finding). The group defaults to `report`, so each records what it would do and changes nothing until the mode is `on`. The group setting is accepted from the config file and on every config set path (`config set` on the CLI, `PUT /api/config`, MCP `config_set`, the comm `configure` verb and Settings in the web UI). Never merges, ships, ends a session, or changes a model. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md).

### Housekeeping repairs: lane fill

The `autonomous.housekeeping_repairs.lane_fill` group (default `report`) has a lane fill repair: a lane that is idle while eligible work waits gets the next eligible Automaton started through the normal run path once the grace has passed. It never changes a model or backend, and never starts a held Automaton (an operator hold, see [howto/automaton-hold.md](howto/automaton-hold.md)). It refuses, records a skipped entry and raises one alert when no eligible work exists, capacity is full, the lane is at its inflight cap, the usage guard is paused, or the only waiting Automata need a backend the lane may not use. In `report` it records what it would start and starts nothing. The repair is written and tested; the daemon does not build it yet, so turning the group to `on` runs the group's lane-count correction but does not start any Automaton. The group setting is accepted from the config file and on every config set path (`config set` on the CLI, `PUT /api/config`, MCP `config_set`, the comm `configure` verb and Settings in the web UI). To undo a start, pause or cancel the started Automaton from the Automata page. Never merges, ships, ends a session, or changes a model. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md) and [howto/automation-lane-fill.md](howto/automation-lane-fill.md).

### Housekeeping repairs: leftovers

The `autonomous.housekeeping_repairs.leftovers` group (default `report`) also has three release repairs for what a finished Automaton leaves behind: its capacity lease, its worktree and its tmux name. Each acts on one leftover and only when the safe-to-delete check passes: the Automaton is finished, holds no uncommitted work, has no unlanded commits and has no live session; the facts are read again just before the release. When any fails or the check cannot be answered, the repair refuses, records a skipped entry and raises one alert. It can only release one lease, remove one worktree or release one tmux name, and never kills, ends or signals a session, merges, ships, changes a model or backend, or touches a security workflow. The repairs are written and tested; the daemon does not build them yet, so turning the group to `on` runs the group's disk cleanup sweep but not the release repairs. Before turning the group to `on`, confirm you accept the worktree removal; the group also holds the disk cleanup sweep. To undo, start the Automaton again from the Automata page (a lease is taken again and a worktree recreated); a released tmux name is free to reuse. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md).

### Housekeeping repairs: planning

The `autonomous.housekeeping_repairs.planning` group (default `report`) has a planning repair for a draft Automaton with no stories whose recorded planning failure is not retryable. When every spec lint finding on it is one the daemon can reword, then once the grace has passed it rewrites the spec with the suggestions, applies it as a revision and plans again, exactly as the planning question's *Fix the wording and plan again* answer does; the draft is re-checked just before acting. A finding the daemon cannot reword (a private address, a worktree path) is refused as an unsafe finding with one alert and the spec is left alone; a retryable failure is never touched. In `report` it records what it would do and changes nothing. Before turning the group to `on`, confirm you accept the daemon rewriting a spec without you. To undo, edit the spec back from the Automaton's detail view and plan again. Never touches a session, merges, ships, or changes a model or backend. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md) and the *Planning failures* section below.

### Housekeeping repairs: reading the view

Read what the repairs would do and did with `GET /api/autonomous/housekeeping-repairs` (MCP `housekeeping_repairs`, CLI `datawatch autonomous housekeeping-repairs [--json]`, chat `autonomous housekeeping-repairs`, or the **Housekeeping repairs** card on the Automation view's Housekeeping sub-tab, refreshed every 30 seconds). Per group (`task_chain`, `advance_judge`, `lane_fill`, `leftovers`, `planning`, `unarchive`) it shows the mode in effect (`off`, `report` or `on`), `would` (what a report-mode pass would do), `did` (what an on-mode pass did), `failed` and `skipped_unsafe`; each entry says what was found, what was done and how to undo it. The view is read-only: it repairs nothing, raises no alert and changes no mode (change a mode with config set, key `autonomous.housekeeping_repairs.<group>`). A federated peer needs the autonomous read capability. With the default `report` modes the pass records `would` entries as it sees findings; a group in `on` repairs and records `did`, `failed` and `skipped_unsafe` entries. A `would` or `skipped_unsafe` case is listed and logged once, and again only when what it says changes (what was found, what was done or its kind) or after a pass no longer found it and it came back; a restart does not list it again. In `on` every attempt is recorded. See [howto/automaton-housekeeping-repairs.md](howto/automaton-housekeeping-repairs.md).

### Finished work never sits unmerged

`autonomous.finished_work` (default `on`, applies live; `shadow` records only, `off` disables) keeps finished Automaton work from being lost or left unowned. Archive and cancel refuse an Automaton whose branch holds commits not on the default branch unless a keep or drop landing decision is recorded (REST body or query, `autonomous_prd_cancel` `decision`/`reason`, `prd-cancel --decision --reason`, chat `autonomous cancel <id> keep <reason>`, a PWA prompt). The idle tick runs a bounded sweep (at most 100 branch comparisons per pass, at most every ten minutes, resuming after the last Automaton it reached) that gives work older than 24 hours an owner and one question, offers code-complete work for landing, and asks again on a left-alone branch's re-ask date (14 days; 3 days for "I will land it"); a daily digest alert lists what waits; a weekly audit reads every Automaton and writes one decision record per ISO week. Read it with `GET /api/autonomous/finished-work` (MCP `autonomous_finished_work`, CLI `datawatch autonomous finished-work`, chat `autonomous finished-work`) and run it with `POST /api/autonomous/finished-work/run` (`autonomous_finished_work_run`, `finished-work run sweep|audit`), which an existing weekly audit schedule can call too. A keep or drop decision covers the commit it was made at: once the branch moves past it, a new decision is needed. The closed outcome rule applies as well, and one cancel or archive request can carry both an outcome and a landing decision. A refused archive, repair or merge step is held in the refusal ledger instead of being retried every pass. Guide: [howto/finished-work.md](howto/finished-work.md).

### Dormant features and the refusal ledger

`GET /api/autonomous/dormant-features` (MCP `autonomous_dormant_features`, CLI `datawatch autonomous dormant-features [--json]`, chat `autonomous dormant-features`) lists every shipped Automata setting that is off or in shadow mode, with its default, a one-sentence purpose and whether a record shows it was ever exercised. The rows cover the scan fix loop, the scan rules grader, the scope breadth check, the default quality gates, the remote branch reap, notification forwarding, the merge-until-conflict loop job, the merge pending mode, the notification webhook, the supervisor loop event wake, the Automata background loop, merge and deploy runs and the housekeeping cleanup mode. The read makes no model call, never changes a setting, and never lists a setting that decides which LLM, route, judge, verifier, repository or credential is used; it takes no arguments. The housekeeping repairs read also carries `refusals` (refused Automaton steps, one entry per Automaton and step with a repeat count, newest first, bounded to 500) and `finished_work` (finished-work sweep findings, newest first, bounded to 200); both are empty lists, never null. The ledger and the findings store exist and are readable, but the archive, repair and merge steps do not yet record into the ledger and the sweep step that records findings is not yet in the daemon, so both lists stay empty until that wiring lands.


## Triage records (failed and blocked Automata)

The autonomous engine keeps one triage record per **failed** or **blocked** Automaton, so an operator can see what failed, when it has been sitting, how much retry budget is left, and whether the triage alert has fired — from every surface at once. The record is a **read**: filling it starts, retries and edits nothing.

**What the pass does, and when.** A triage pass runs on every coordinator tick (~60 s, the same idle tick as the rest of autonomous). It reads the live Automaton list once and then, per Automaton: fills a fresh record (identity, failed-task block, retry budget, notes) for each `failed` or `blocked` Automaton, refreshes the record if one is already kept, and clears the record if the Automaton is in any other state. So a record is kept while the Automaton stays failed or blocked, refreshed with each pass, and gone once it leaves that state. `first_seen_at` is taken from the Automaton's own status timestamp, so it survives refreshes. The failed-task error and the session end reason are each truncated to 2000 chars by the pass.

**The triage alert.** Once a record has been sitting failed or blocked for `autonomous.automation.triage_alert_minutes` (default 30; `0` turns the alert off), the engine raises one triage alert per episode through the existing lifecycle alert sink (the same path the lane-fill idle alert uses). The alert names the Automaton, its Automation, the state, the failed task (if any), how long it has been sitting, and the retry budgets, and states plainly that the Automaton **is failed (or blocked) and waiting for operator triage** — triage is a read for the operator, not a re-runner. The alert is audited and stamped on the record as `alerted_at`.

**The one key it has.**

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.triage_alert_minutes` | How long a failed/blocked record sits before the triage alert fires; `0` turns the alert off | 30 | whole number ≥ 0 (negative or non-whole values refused) |

Keep `30` for the default half-hour; set `0` to keep the records and the pass but silence the alert. The live value is also what the read body returns as `alert_minutes`, so every surface shows the threshold actually in force. Set it with `datawatch config set autonomous.automation.triage_alert_minutes 30`, `PUT /api/config` with the key, or comm `configure autonomous.automation.triage_alert_minutes=0`. The value is read live; the change applies to the next pass.

**What a record contains.**

| Part | Source |
|---|---|
| Identity | `prd_id` and `prd_title` (when it has one), `automation_id`, `automation_name`, `member_id`, `status` (`failed`\|`blocked`) |
| Failed task | `task_id`, `task_title` (when one exists), `error` (truncated), `blocked_reason` (the block reason shown on the card: the Automaton's own block reason when it set one, else a reason derived from the facts on the Automaton — see `reason_source`; empty for failed records), `reason_source` (where a blocked record's reason came from: `blocked_reason` — the Automaton set it itself; `verdict` — the latest block guardrail verdict's note, or the latest blocked Decision's note; `task_error` — a task's error text, or the reason its session ended; `task_review` — a task is held for operator review; `none` — no reason was recorded; absent on failed records), plus `session_end_reason` (truncated) |
| Timing | `first_seen_at` (the Automaton's own status timestamp), `updated_at` (last pass refresh), `alerted_at` (set when the alert fires). `alert_minutes` is on the read body beside `records`, not on the record |
| Retry budget | The engine's existing budget for all four categories — `infra`, `content`, `scope`, `policy`, each with `limit`, `used`, `left` — plus `ceiling_total` and `ceiling_left`, the overall auto-retry ceiling when one is set (0 when there is none). **Informational only**: the pass neither spends nor resets any of it. |
| Notes | An append-only list (`at`, `source`, `text`) grown over the life of the record |

**Surfaces.**

| Surface | Entry point |
|---|---|
| REST | `GET /api/autonomous/triage` (filters: `automation_id`, `prd_id`, `status=failed\|blocked`) |
| MCP | `autonomous_triage` (same filters; proxies the read route; federated peers need the autonomous read capability) |
| CLI | `datawatch autonomous triage [--automation <id>] [--prd <id>] [--status failed\|blocked] [--json]` |
| Comm channel | `autonomous triage [automation-id]` (one optional positional argument, the automation id) |
| PWA | Triage card in the Automaton detail view (reloads with the view) and the needs-attention card on the Automations Inbox (the blocked card shows the whole reason, a line naming where it came from, and one concrete next step — see the howto) |
| Mobile/wear | The same REST contract, documented in `docs/api/mobile-surface.md` |

A read that matches nothing is an empty list, not an error. The full field documentation and JSON shape are in `docs/api/autonomous.md` (section *Triage records*); the schema is `TriageList`/`TriageRecord` in the OpenAPI spec (both files carry it).

**What triage never does.** It never starts or restarts anything: the pass is a reader, and the alert names what failed and what is left, then stops. It never touches the retry budget, which it only reports. It never edits a task, a spec or a status — no task reset, no status flip, no spec rewrite. It never alerts twice for the same episode and never alerts at all when the key is `0`. And it never invents a second budget or alert system: the alert reuses the existing lifecycle alert sink, and the only knob is `autonomous.automation.triage_alert_minutes`.

---

## Held Automata (`held` status — operator hold)

An operator hold is a deliberate pause: the operator puts an Automaton on hold for a reason they choose, for example *until after the release*. A held Automaton waits **by operator decision** — it is not blocked, not failed and not waiting for review; nothing starts it, and its tasks keep their state. Held is its own count: it never enters the blocked, waiting or running totals, and the Held group is never a queue the daemon drains.

**Config: not applicable.** There is no configuration key for the held state — nothing to enable, no threshold, no budget, no key that changes which statuses a hold may start from. A hold stands, gets extended or is released only by an operator action; the daemon's periodic expiry tick only marks an `until` that has passed and raises the one `Hold expired` alert for it.

**What a hold records.** `reason` (required when placing, at most 500 characters), optional `condition` (free text shown to the operator — never evaluated), optional `until` (an RFC 3339 time, a date such as `2026-12-01` = end of that day UTC, or a duration such as `72h`), who set it, and when. A hold is allowed from `draft`, `needs_review`, `approved`, `revisions_asked`, `paused`, `blocked` and `failed`; the daemon refuses it from `planning`, `running`, `completed`, `rejected`, `cancelled` and `archived`. Running hold on an Automaton that is already held **extends** it: a field you give replaces the stored one, a field you leave out is kept. A release returns the Automaton to the status it had when it was held (a blocked one gets its blocked reason back) — and still starts nothing; the normal paths pick it up from there.

**The five actions on every operator surface.**

| Action | REST | CLI | Comm channel | MCP | Web app |
|---|---|---|---|---|---|
| Hold / extend | `POST /api/autonomous/prds/{id}/hold` — body `{reason, condition, until, actor}`; one route for both | `datawatch autonomous prd-hold <id> --reason <text> [--condition <text>] [--until <time>] [--actor <name>]` | `autonomous hold <id> <reason words> [until=<value>] [condition=<words>]` | `autonomous_prd_hold` | **Hold** on an Automaton card, or **Extend** on a held card (the same dialog) |
| Release | `POST /api/autonomous/prds/{id}/release_hold` — body `{note, actor}` | `datawatch autonomous prd-release-hold <id> [--note <text>] [--actor <name>]` | `autonomous release-hold <id> [note]` | `autonomous_prd_release_hold` | **Release** on a held card, or per-row in the **Held Automata** Inbox group |
| Read the held group | `GET /api/autonomous/held` — expired first, then soonest `until`, then oldest hold | `datawatch autonomous held` | `autonomous held` | `autonomous_held` | the **Held Automata** Inbox group, the `held` status in the list, the `held` progress column |
| Hold migration — dry run | `POST /api/autonomous/held/migrate` with `{dry_run: true}` (or no `ids`) — lists the look-alikes, changes nothing | `datawatch autonomous held-migrate --dry-run` | `autonomous held-migrate dry_run=true` | `autonomous_held_migrate` with no `ids` | — |
| Hold migration — real run | the same route with `{ids: […], reason: "…", condition?, until?}` — `reason` is yours, never generated | `datawatch autonomous held-migrate --id <id> [--id <id>…] --reason <text> [--condition <text>] [--until <time>]` | `autonomous held-migrate id=… [id=…] reason=… [condition=…] [until=…]` | `autonomous_held_migrate` with `ids` and your `reason` | the **Hold** dialog above, per Automaton |

A real migration run is refused while a final gate is running and skips, with a reason, any id that is missing, already held, or not blocked or failed. The three look-alike rules: a failed Eval run / eval-measurement, parked design work, and a blocked reason that says hold or *until after*. Read the dry run first; the ids you choose are the only ones held.

**Where a held Automaton is shown.** The **Held Automata** group (Inbox and the Automaton view's held tiles), Triage rows marked *Held by the operator* (triage still reads — holding is not a triage action), the `held` column of Progress, the dashboard's Held & blocked line, and the `held` count in status reads. Attention lists report a held Automaton rather than acting on it.

**What never touches a held Automaton.** Nothing auto-starts it. Lane fill skips it, the executor does not run it (a hold that lands mid-task stops the next step), the supervisor loop does not push it, housekeeping repairs never change it, no retry budget applies, and answering a question does not resume it. The only write paths are the five routes above — no loop, housekeeping step, lane fill or boot pass places, extends or releases a hold.

The full how-to — what a hold records, operations, expiry, the held group, what stays away, and the hold migration's three rules — is [howto/automaton-hold.md](howto/automaton-hold.md).

## Automation parallelism, decision waits and stage gating

Four optional Automation features shape how branches run. All are off or unlimited by default and need no restart; an update that omits a field keeps its stored value.

| Feature | Field | Status shows | Operator action |
|---|---|---|---|
| Branch chain | members between a fork and join, `on_complete` only | `branch_chains` | A failed chain member fails its branch; the join's `on_branch_failure` decides |
| Max parallel | `max_parallel` on the Automation or a fork (0 = no limit) | `waiting_for_slot` | None; waiting members start in member order as slots free |
| Decision wait | member `kind` `decision_wait` with a `question` | `waiting_for_operator` | Answer the question in the Inbox or with `datawatch question answer` |
| Stage gate | `stage_gate` on the Automation | `waiting_for_stage` | Finish or skip the earlier stage's members |

Set the Automation limit and the gate on create or update (`max_parallel`, `stage_gate`), or change either on a running Automation with its own call, which changes only that field and takes effect at once (raising the limit or turning the gate off starts waiting members; lowering the limit never stops a running one):

| Action | REST | MCP | CLI | Chat |
|---|---|---|---|---|
| Limit members running at once | `POST /api/automations/{id}/set_max_parallel` | `automation_set_max_parallel` | `datawatch automation set-max-parallel <id> --max-parallel <n>` | `automation set-max-parallel <id> <n>` |
| Stage gate on or off | `POST /api/automations/{id}/set_stage_gate` | `automation_set_stage_gate` | `datawatch automation set-stage-gate <id> --stage-gate=<true\|false>` | `automation set-stage-gate <id> on\|off` |
| Add a decision wait | `POST /api/automations/{id}/insert_member` with `member.question` | `automation_insert_member` with `question` | `datawatch automation insert <id> --kind decision-wait --question <text> --reason <why>` | `automation insert <id> decision-wait <question> \| <reason>` |

A daemon restart keeps waiting, held and decision-wait members in place and re-links the one open question to its member. A decision wait needs `autonomous.questions.enabled`; without it the question cannot be raised. A blocked member of an earlier stage keeps holding the later stage until it is resumed or skipped. See [howto/automation-chains.md](howto/automation-chains.md) and the glossary entries in [datawatch-definitions.md](datawatch-definitions.md).

Reading the status: `waiting_for_slot`, `waiting_for_stage` and `waiting_for_operator` are waits, not failures, and raise no failure alert; only a decision wait raises the "Automation waiting for you" alert. Setting `max_parallel` to 0 or omitting it removes the limit; turning `stage_gate` off releases held members at once.

## Merge-pending check (finished Automata whose branch is not on main)

When an Automaton finishes, its work lives on its own branch (`automaton/<id>`) in the worktree base repository (`worktree_base_repo`). Nothing about finishing puts that work on `main`, so a completed Automaton can look done while its commits are still only on the branch. The merge-pending check compares each finished Automaton's branch with `main` — completed and built, awaiting proof, Automata always, and archived, `needs_review`, `blocked` and `failed` Automata too while `merge_pending_include_terminal` is on (the default) — so an operator can see which finished Automata are waiting to be merged, from every surface at once. The check is a **read**: it never merges, deletes or pushes anything, and it is **off by default**.

**The five states.** The check asks git, read-only, how many commits the branch has that `main` does not (`git rev-list --count main..branch`), whether each of those commits' patches is already on `main` (`git cherry`), and whether each commit's subject line appears in `main`'s log. It then reports one state:

| State | Meaning | Record and alert |
|---|---|---|
| `merged` | Every commit on the branch has its patch and its subject line on `main` | None |
| `pending` | At least one commit's patch is not on `main` and at least one subject line is not on `main` either: the work has not been merged | Merge-pending record and, after the threshold, one alert (`on` mode only) |
| `needs_look` | The patch and subject checks disagree, so the check cannot say whether the work landed | None. A prompt for the operator to compare the branch by hand |
| `empty` | The branch has no commits that are not on `main` (nothing ahead, or already contained in `main`) | None |
| `unknown` | The branch could not be compared: no `worktree_base_repo` is configured, the branch or `main` is missing, or git failed or timed out | None. The previous state is left alone and the reason is logged once per distinct failure |

**The needs-a-look caveat.** A commit whose patch changed while it was merged shows as `needs_look`, not as `pending`. The check identifies merged work by matching a commit's patch **and** its subject line against `main`. Suppose a commit was merged, but the patch that landed differs from the one on the branch, for example because a conflict was fixed by hand or the commit was edited on the way in. Its subject line is on `main` but its patch is not, which is exactly the case the check cannot settle either way, so it reports `needs_look` instead of calling the work unmerged. The opposite mismatch (every patch is on `main` but a subject line was reworded) is also `needs_look`. Treat `needs_look` as a request to compare the branch and `main` yourself; the check raises no alert for it. The cost of this choice is that a branch whose work really is unmerged, but which reuses subject lines already on `main`, is also shown as `needs_look`.

**The modes.** `autonomous.automation.merge_pending_mode` takes three values:

| Value | What it does |
|---|---|
| `off` (default) | The check does not run. Git is never called, nothing is recorded, and the merge reads return empty lists. A missing key reads as `off`. |
| `shadow` | The check runs on every coordinator tick and only records what it would have done. No merge-pending record is written, no alert is raised, and a leftover merge-pending record is cleared. |
| `on` | The check runs, a `pending` Automaton gets a merge-pending record (shown as a `merge_pending` status in its triage record, with the branch and `commits_ahead`), and one alert is raised per episode after the threshold. |

**Shadow mode and what it records.** Shadow mode is the way to find out how the check judges your own branches before it can alert anyone. On each tick, for every covered Automaton with a work branch, the check writes one shadow decision: the Automaton id and name, the Automaton's own state (`automaton_state`: completed, archived, needs_review, blocked or failed), the branch, the state, `commits_ahead`, and `would_alert`, which says whether an alert would have fired by now given `merge_pending_alert_minutes` (always false when that is `0`). A decision identical to the newest one for the same Automaton is not written again; it only raises that entry's `repeat_count` and moves `last_seen_at`, so a quiet poll adds no new rows. The history is bounded at 1000 entries, newest first, and is kept in `merge_shadow_decisions.json` beside the other autonomous stores, so it survives a daemon restart. Read it with the merge read (`shadow_decisions`). Outside shadow mode the list is returned empty.

**The shadow counters and leaving shadow mode.** The merge read also returns two counters over the whole persisted history (not only the kept 1000 rows): `shadow_decisions_total`, how many shadow decisions have been made, and `shadow_decisions_false`, how many `would_alert` decisions were later found false — their episode ended with the branch `empty` or `needs_look` instead of `merged`, so the alert they stood for would have been a false one (that decision is marked `found_false`). No new decisions accumulate while the mode is `off` (the counters keep the value the shadow run left them at), and both are still reported in `on` mode, so after the switch you can still see how the shadow run went. A **clean shadow window** is a period with a real number of decisions in which `shadow_decisions_false` stayed at 0 (or only rose for cases you checked and accept). After a clean window, switch to `on`; the switch applies on the next tick. The daemon does not switch for you: the default stays `off`, and moving to `on` is an operator decision.

**Terminal states (`merge_pending_include_terminal`).** Archived, `needs_review`, `blocked` and `failed` Automata can also leave work on a branch that never reaches `main`. While `autonomous.automation.merge_pending_include_terminal` is on (default; an unset key reads true) the check covers them the same way as completed and built, awaiting proof, Automata, in shadow and in `on` mode. Their alert names the Automaton, its state and the branch, and is raised once per episode (a repeated tick never raises a second one). Their episode is kept in daemon memory rather than in a triage record, and a `failed` or `blocked` Automaton's existing triage record is left untouched. Set the key to `false` to keep the check to completed and built, awaiting proof, Automata only. It is a regular config key: the YAML config file, `PUT /api/config`, the MCP tool `autonomous_config_set` (`automation_merge_pending_include_terminal`), `datawatch config set`, the comm `configure` verb and the PWA Settings toggle all read and write it, and it is read live like the other two keys.

**The alert and when it fires.** In `on` mode, when a finished Automaton is `pending`, the check writes a merge-pending record stamped with the time it was first seen. Once that record has stood for `autonomous.automation.merge_pending_alert_minutes` (default 30), one `warn` alert is raised through the existing alert sink, the same path the triage alert uses. The alert is titled "Automaton `<name>` merge pending (`<state>`, branch `<branch>`)" and its body names the Automaton and its id, its state, the work branch, how many commits are not on `main`, the Automation it is a member of (when it is), how long it has been waiting, and states that nothing has been merged, deleted or pushed. The time of the alert is stamped on the record (`alerted_at`). It fires **once per episode**: it does not repeat while the Automaton stays pending. An episode ends when the branch leaves `pending`, whether it was merged (`merged`) or ended up `empty` or `needs_look`; the record is then cleared and a later pending episode alerts again. `0` turns the alert off: the record is still written and shown, but no alert is ever raised. A branch that is `unknown` changes nothing, neither starting nor ending an episode.

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.merge_pending_mode` | Whether the check is off, records only (shadow) or on | `off` | `off`, `shadow`, `on` (an empty string or any other word is refused on every write surface) |
| `autonomous.automation.merge_pending_alert_minutes` | How long a pending branch may wait before the one alert | 30 | whole number ≥ 0 (`0` = alert off; negative or non-whole values refused) |
| `autonomous.automation.merge_pending_include_terminal` | Also cover archived, needs_review, blocked and failed Automata | `true` (an unset key reads true) | `true`, `false` |

Set them with `datawatch config set autonomous.automation.merge_pending_mode shadow`, `PUT /api/config` with the key, comm `configure autonomous.automation.merge_pending_mode=shadow`, the MCP tool `autonomous_config_set`, or the PWA Settings fields. They are read live; a change applies to the next tick, with no restart. The check needs `worktree_base_repo` to be set: without it every branch is `unknown`.

**The safe-to-delete report.** The report answers a different question: which Automata work branches and worktrees can be cleaned up. It looks at every local `automaton/*` branch in the worktree base repository (the base branch and the branch checked out in the main checkout are skipped) and sorts each into one of two lists:

| List | Which branches | Fields |
|---|---|---|
| `safe` | State `merged` (reason "all commits on main") or `empty` (reason "no commits ahead of main"), and the worktree, if any, has no uncommitted changes | `branch`, `worktree` (empty when none), `reason`, `commits`, `dirty_check_skipped` (present only when true: the uncommitted-changes check was skipped on this one because the Automaton is still running) |
| `held` | State `pending`, `needs_look` or `unknown`; or a `merged` or `empty` branch whose worktree has uncommitted changes (`dirty`) | `branch`, `worktree`, `state`, `dirty`, `note` |

`held_dirty` counts the branches that are safe by state but held back only because of uncommitted changes in their worktree. The daemon's own untracked, unedited generated documents (with their hash files) are not counted as uncommitted changes. The report is computed with git, but not on every read: the daemon keeps each result in memory for **60 seconds**, keyed by the worktree base repository, and serves it on every read within that lifetime — so a read only does git work when the result is absent or past its lifetime. A read that misses the lifetime returns the stored result at once, with `stale` set to `true`, and starts one background refresh (bounded at 60 seconds); further reads in the same window start none and also get the stored result. A refresh that fails does not lose the reader its data: the last good result is still served and the failure is counted. The result carries `computed_at` (UTC, when it was computed) so a reader knows what it is looking at, and it works in every mode, including `off`; it needs only `worktree_base_repo`. **The report never deletes anything.** It does not delete a branch, remove a worktree, push, reset, check out or merge, and there is no surface that acts on it. Cleaning up a branch or worktree is a separate step: you carry it out yourself, or you switch on the Automaton worktree cleanup described in the next section, which applies a retention window and a per-pass limit on top of this report. Read `safe` as "the check found nothing to lose", not as an instruction, and use `needs_look` entries in `held` as the reminder to look first.

**Observing it.** The daemon records three counters for it in the system stats (omitted when they read zero): `safe_delete_last_ms` (the most recent computation, in milliseconds), `safe_delete_slow_reports` (computations that took longer than the 3-second warning threshold) and `safe_delete_refresh_failures` (failed cold reads and background refreshes). Every slow computation logs exactly one warning line with the duration, the threshold and the number of worktrees in the list — never a repository, branch or worktree name or path. A background refresh that fails is logged separately: its line names the worktree base repository, with its path, and the cause of the error. Watch `safe_delete_refresh_failures` to spot a worktree base repository whose git is misbehaving (the report still serves the last good result), and `safe_delete_slow_reports` to spot a repository with so many worktrees that the computation slows down.

**Surfaces.**

| Surface | Merge state | Safe-to-delete report |
|---|---|---|
| REST | `GET /api/autonomous/merge` | `GET /api/autonomous/safe-to-delete` |
| MCP | `autonomous_merge` | `autonomous_safe_to_delete` |
| CLI | `datawatch autonomous merge [--json]` | `datawatch autonomous safe-to-delete [--json]` |
| Comm channel | `autonomous merge` | `autonomous safe-to-delete` |
| PWA | Merge badge on a finished Automaton's detail view and on its Automation card (`pending` and `needs_look` only) | Safe-to-delete card under the event stream on the Automata Events sub-tab, refreshed every 60 seconds; shows the computed-at time and a stale badge when the daemon marks the result stale |
| Mobile/wear | The same REST contract, documented in `docs/api/mobile-surface.md` | Same |

Both reads are GET-only (any other method is 405), answer 503 while Automata are disabled, and need the autonomous read capability when called by a federated peer. The merge state is served from the daemon's last comparison, so a read never runs git and an Automaton not compared yet reads `unknown`. The full field documentation and JSON shapes are in `docs/api/autonomous.md` (section *Merge state and safe-to-delete report*), and the walk-through for reading them is in `docs/howto/automation-tab.md`.

**What the merge-pending check never does.** It never merges a branch, deletes a branch, removes a worktree, pushes, resets or checks anything out: every git command it issues is a read. It never alerts in `off` or `shadow` mode, never alerts twice for one episode, and never alerts for `merged`, `empty`, `needs_look` or `unknown`. It never changes an Automaton's own status or fields; the only thing it writes is the merge-pending record in `on` mode (an in-memory episode for the non-completed states) and the shadow history in `shadow` mode.

---

## Merged work stays finished across a daemon restart

What to expect after a deploy restart: an Automaton whose record carries a merge time (`merged_at`) and a merge commit (`merge_commit`) and whose branch is contained in main is finished as **Completed** on daemon restart and at run start, when every task has ended (completed, failed or cancelled). It is not re-run, and its rules-review judge is not started again — a restart no longer spends a judging session on an empty diff. An Automaton whose `merge_commit` is not in main still gets its judge: the check is a read-only `merge-base --is-ancestor` containment test against the project's base branch, and a missing record, missing repository or git failure changes nothing, so the normal run path still runs. The completed record gets one decision-log line of kind `merged_branch_finish` ("Automaton finished because its merge commit is already in main; no further work or review was started."). There is no setting to turn this off and nothing to configure: it reads only the shipped record fields already described in the [shipped state how-to](howto/automata-shipped-status.md#8-merged-work-stays-finished-across-a-daemon-restart), and already completed, cancelled or archived records are left alone. In the Events feed and decision log you should see the `merged_branch_finish` line for each Automaton this applies to, and no judging session after a restart for one.

---

## Automaton worktree cleanup (finished work branches, worktrees and daemon temp files)

An Automaton that runs in worktree mode works on its own branch (`automaton/<id>`) in its own worktree under the worktree base repository (`autonomous.worktree_base_repo`), and its worker sessions leave scratch files in the daemon's temporary directory. The cleanup removes what a finished Automaton no longer needs, and only what it is certain it can lose nothing by removing, and watches the disks involved. It is not tied to one repository: it reads the worktree base repository from the config, takes the branch an Automaton's work must be on from that Automaton's own base branch or, failing that, from the default branch the remote records for the repository (`origin/HEAD`), and works for a project whose default branch is `master`, `trunk` or any other name. The operator guide is [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md).

**Two passes.** The **worktrees** pass removes a finished (completed or cancelled) Automaton's work branch and worktree when it ends and again on the coordinator's periodic sweep. The **temp files** pass removes the scratch files and directories the daemon's own worker sessions created in the temporary directory, when the session ends and again on a periodic sweep. The removal at the end of the Automaton or session is the **owner** path; the sweep is the **net**. The status keeps the two apart so you can see whether the net finds real work. The daemon removes only temp folders it recorded, so Go build cache (`go-build`) and Trivy scan-cache folders in the temporary directory are yours to remove.

**The safety criteria (worktrees).** An entry is removed only if all of these hold, each re-checked at removal time: the Automaton is completed, cancelled or archived (archived only while `cleanup_archived` is on) in the store now; no Automaton that has not finished points at the worktree or the branch (`needed_by_record`); no live session or live lease uses the worktree; the worktree has no uncommitted changes the cleanup cannot explain — untracked harness files of the daemon's own tooling and backends (`.mcp.json`, `.aider.conf.yml`, `.aider.chat.history.md`, `.aider.tags.cache.*`, `.goose/`, `.gemini/`, `.opencode/`, `opencode.json`, the injected skills folder and launcher files, and the per-session MCP discovery file) do not count, and anything the cleanup cannot name as harness, or any changed tracked file, holds; nor do the daemon's own untracked, unedited generated documents (gate report, parity issue draft and drafts, each with its hash file), proved by the generated marker and recorded hash rather than by name, checked again before they are deleted with the tree and listed in `resolved_files`; every commit on the branch is on the base branch (and if the base branch cannot be worked out, nothing is removed); the branch is at least `cleanup_retention_hours` old (an unknown age counts as young; the release an Automaton makes when it completes or is cancelled skips only this age check, because the age counts from that moment); and it is neither the main checkout nor the base branch. Only branches in the `automaton/` namespace are considered. Removal is `git worktree remove` (strict by default; `--force` only in that harness-file case, where a strict removal would refuse and the resolved files are recorded as `resolved_files` on the removal and in its audit entry) then `git branch -d`, never `-D`; a refusal leaves the entry in place and records the error. Every removal is written to the Automaton's triage record and the audit log.

**The safety criteria (temp files).** A path is removed only if its name starts with `datawatch-` and sits inside the temporary directory, the daemon recorded creating that exact path for a session, that session is known not to be alive, and it ended at least `cleanup_retention_hours` ago. Unrecorded prefixed names are skipped as foreign, an unknown session counts as alive, symbolic links are never followed or removed, and the sweep reads only the record of this daemon process, so it leaves scratch from an earlier process alone (with `cleanup_mode` `on`, a session's own end removes what the ownership ledger lists for it). The pass lists the temporary directory itself and never what is inside the folders there. A path the file system refuses — unreadable while walking, or a refused removal — is left in place and counted as **skipped (reason `unreadable`)**, not as a failure; any other error is still recorded.

**The modes.** `autonomous.automation.cleanup_mode`:

| Value | What it does |
|---|---|
| `off` | No cleanup git command is run and the temporary directory is not scanned. The disk check still runs. |
| `report` (default) | Every check runs and each pass records what it would remove; nothing is removed. An unset key and any unrecognized value read as `report`. |
| `on` | The passes remove what passes every check, at most `cleanup_max_removals_per_pass` per pass. |

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.cleanup_mode` | Whether the cleanup is off, reports only or removes | `report` | `off`, `report`, `on` (anything else is refused on every write surface) |
| `autonomous.automation.cleanup_archived` | Whether archived Automata count as finished for cleanup; a cleared worktree of an Automaton is created again at its next plan or run in any case | `true` | `true`, `false` |
| `autonomous.automation.cleanup_retention_hours` | How long finished work must have sat before it can be removed | 24 | whole number ≥ 1 |
| `autonomous.automation.cleanup_max_removals_per_pass` | The most entries one pass removes; the rest wait for the next pass and count as would-remove | 10 | whole number ≥ 1 |
| `autonomous.automation.disk_alert_percent` | Disk usage percent on the worktree disk that raises the disk alert | 85 | whole number 1–100 |

One threshold is fixed, not a key: the temp-folder disk always alerts at **80%** or lower, whichever is lower of `disk_alert_percent` and 80 (at the default 85 the effective temp-disk threshold is 80), while the worktree disk keeps the value you set.

Set them with `datawatch config set autonomous.automation.cleanup_mode on`, `PUT /api/config` or `PUT /api/autonomous/config`, comm `configure autonomous.automation.cleanup_mode=on`, the MCP tool `config_set`, or the PWA Settings fields. They are read live; a change applies on the next poll with no restart.

**The four cleanup passes (branch reaper, worktree cleanup, remote reap, temp sweep).** Guarantees: nothing with unmerged work is ever deleted, and every deleted branch is backed up first. The **branch reaper** reports with `datawatch autonomous branch-reap` and acts with `branch-reap-run` (a 503 now means only that `autonomous.worktree_base_repo` is unset). The **remote reap** is controlled by `autonomous.remote_reap_enabled` (default false: **report only**, nothing on origin is deleted) and `autonomous.remote_reap_retention_days` (default 30; a branch must be merged and that many whole days old); the run actions are `datawatch autonomous remote-reap-run`, MCP `autonomous_remote_reap_run` and `POST /api/autonomous/remote-reap/run`, and it never runs on a timer. The operator's one action per worktree skip: `dirty` — commit the work or discard the held files; `held` — follow the entry's release action (re-run if the work is on the default branch, merge first if not); `commits_not_on_base` — merge the branch to the default branch; `no_base_branch` — set the base branch; `permission_denied` — use Fix permissions; `fresh`, `live_session`, `live_lease` and the per-pass limit — wait. The **temp sweep** skips an unreadable folder (reason `unreadable`) instead of failing; fix the permissions or mount. See [howto/automation-cleanup-passes.md](howto/automation-cleanup-passes.md).

**The disk alert.** The daemon reads the usage of the disk holding the worktree base repository and of the disk holding the daemon's temporary directory on start and on every coordinator poll, in every mode including `off`. The worktree disk is checked against `disk_alert_percent`; the temp disk against the lower of that value and the fixed 80. While either is at or above its own threshold the daemon raises one warning alert, at most once an hour, naming every over-threshold disk with its usage; while the temp disk is the one over, the alert body also lists the **biggest folders directly in the temp folder** (top five), each with its approximate size and whether a live process holds it — which is what points you at what is eating the space while you decide what to keep. The time of the last alert is kept across restarts. The alert never removes anything, and its wording says so. A disk that cannot be measured has no reading and cannot alert.

**The no-space gate reason (temporary folder full).** The same full-temp condition speaks in one place outside the cleanup: the Automaton's final gate, which the daemon runs as the **script gate**. When a gate check exits non-zero and its captured output says the storage it wrote to ran out — `no space left on device`, `ENOSPC` or `disk quota exceeded`, in any casing — the task's failure reason reads **temporary folder full**, not the exit code. The daemon's infra-retry classifier matches that exact text and maps it to the `storage_write` class (the device is full, the quota is used up, or the file system is read-only), so the task takes the infra-retry path — a back-off schedule, recorded on the task (`infra_retries`) and as an `infra_retry` decision on the Automaton — instead of being counted against it as a failed test: a no-space failure at the gate is treated as an **infrastructure storage shortage**, not a content or test failure, and the retry is not counted against the task. A gate killed by a signal, a gate that never ran and a gate that hit its deadline keep their own reasons, so only a real no-space exit reads this way. When a daemon restart leaves a finished gate result to consume, the same reason comes out of the stored result, so the classification does not change across the restart. The reason itself removes nothing; it is only the label on the failure and the route into the retry path.

**Status.** One read on every surface:

| Surface | How |
|---|---|
| REST | `GET /api/autonomous/cleanup` |
| MCP | `autonomous_cleanup_status` |
| CLI | `datawatch autonomous cleanup [--json]` |
| Comm channel | `autonomous cleanup` |
| PWA | **Cleanup** card under the event stream on the Automata Events sub-tab, refreshed every 30 seconds |
| Mobile/wear | The same REST contract, described in `docs/api/openapi.yaml` |

The read is GET-only (any other method is 405), answers 503 while Automata are disabled, and needs the autonomous read capability when called by a federated peer. It serves the daemon's in-memory status, so a read never runs git or scans a disk; the status is also saved to `cleanup_status.json` beside the other autonomous stores so the last run survives a restart. Each pass reports its `mode`, `last_run`, `removed`, `would_remove`, `skipped`, `failed`, `bytes_freed`, `last_error` and the owner-versus-net split; the status adds `last_worktree_skips` (the worktrees pass's latest held entries: `branch`, `worktree`, `reason`, `detail`, and where present the held `files` and the `release_action` that frees the hold), the two disk readings (each with its own `threshold` and `alert` flag), `disk_alert_percent`, `disk_alert`, `last_disk_alert_at`, and — while the temp disk is at or above its threshold — `biggest_temp_folders` (top five folders directly in the temp folder with `path`, `size`, `held`, `liveness_known`; absent otherwise). The full field documentation is in `docs/api/openapi.yaml`.

**Moving from report to on.** Run in `report` until a few finished Automata have gone through; read `would_remove`, `skipped` (including the `last_worktree_skips` held entries and their `release_action` lines) and the safe-to-delete report above to confirm the pass would remove only what you are happy to lose; keep the per-pass limit small for the first `on` passes; then set the mode to `on`. Nothing removed comes back, so the checks come first. **Still to review (operator):** two things a quiet status does not show — a removal that resolved harness files (a work tree whose only untracked files were the backends' harness files is now removed with `--force`, those files on the removal and in its audit entry as `resolved_files`, so check the audit for the first `on` passes if any worker intentionally leaves an untracked, harness-named file you want to keep) and `unreadable` temp paths (counted as skipped, not as failures, so an error-free pass can still be holding paths the sweep cannot reach — look for one if the temp disk grows while the temp pass reports zero failures).

**What the cleanup never does.** It never removes a branch with commits that are not on the base branch, a worktree still holding a changed tracked file or an untracked file it cannot name as harness, anything belonging to a running or unfinished Automaton, a branch outside `automaton/`, or a path outside the daemon's own scratch files. It removes a work tree with `--force` only in that harness-file case and never deletes a branch with `-D`, never follows a symbolic link, and the disk alert never removes anything in any mode. In `off` mode nothing is removed and nothing is scanned; only the disk reading and its alert still run.

**The landing record gates archive.** Every Automaton record that carries a work branch carries a **landing record** (`landing` on the record) with the state `pending` (set by the daemon when the branch is created), `landed` (set by the `mark_completed` post-ship hook when the branch ships, naming the merge commit), `kept` or `dropped` (an operator decision with an actor and a reason; refused when the branch is already `landed`). A `pending` landing whose branch tip is an ancestor of the default branch (`merge-base --is-ancestor`) and holds a recorded commit of one of its tasks that is not cancelled is treated as landed, whether the merge came from the pipeline, the shipped record call or a hand merge: the archive check passes and the record is updated to `landed` with the merge commit. A branch with commits not in the default branch stays not landed. While the landing is still `pending` and not landed that way, **Archiving the Automaton is refused on every surface**, the branch named in the error: merge it, or record keep or drop for its landing. Records without a landing (no branch, or a record that predates the landing record and was never migrated) archive as before, and a one-time **landing migration** (`MigrateLanding`) backfills a `pending` record for every archived Automaton whose branch git cannot prove merged on the default branch — idempotent, no status or decision changed, and it skips rather than guesses when the default branch is unknown. The record rides on every Automaton read, and keep/drop are on every operator surface: `POST /api/autonomous/prds/{id}/landing/keep|drop` (REST), `datawatch autonomous prd-landing-keep|drop <id> --reason <text>` (CLI), `autonomous_landing_keep`/`autonomous_landing_drop` (MCP), `autonomous landing keep|drop <id> <reason…>` (chat), and the Keep/Drop buttons in the landing block of the Automaton's Overview sub-tab (PWA). The migration has no operator command: the daemon runs it once at start, in the background (`StartLandingMigration`): it logs the count it marked, raises one operator alert (*Archived Automata with unlanded branches*) when that count is above zero, and writes a done marker (`landing_migration.done` in the autonomous data directory) after a pass with no errors so it never runs again; a pass that hit an error, such as an unknown default branch, is retried at the next start. The full walkthrough is in [howto/landing-record.md](howto/landing-record.md) and [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md) ("The landing record").

---

**Skipped by reason, permission errors and unlanded branches.** The worktrees pass of the cleanup status adds `skipped_by_reason` (a count per reason, with `permission_denied` for removals the file system refused) and one `permission_issue` record for those refusals: `count`, `paths`, a plain `why` (a build or test left read-only files), `fixable` (an affected folder still exists) and `hidden` (every affected folder is already gone, so there is nothing to do). The safe fix restores owner write permission only, inside the worktree base, never following links; it removes nothing, and it checks containment on each requested path before any file-system call (an outside path is refused with the same text whether or not it exists). Separately, a read-only **unlanded work** review lists archived Automata whose `automaton/<id>` branch has commits not on the default branch (`landed`, `superseded` or `needs_decision`, compared by commit content), with the actions **Keep** (recorded in `unlanded-keep.json` in the state directory), **Archive branch** (moves it to `refs/archive/<branch>`) and **Delete worktree** (explicit confirm, git bundle backup under `<worktree base>/backups` written and verified before anything is removed; the bundle covers the branch's commits, so uncommitted work in the worktree is not in the backup and is gone on a forced delete — a branch to review before deleting it). The uncommitted-work **diff** and **commit** work on one worktree inside the worktree base and stage exactly the listed files. Their surfaces: the **Unlanded work** card, the **Commit** button on the Housekeeping sub-tab and the **Fix permissions** button inside the Cleanup card on the Events sub-tab (REST `/api/autonomous/unlanded-work[/keep|/archive-branch|/delete-worktree]`, `/api/autonomous/uncommitted-work/diff` and `/commit`, `/api/autonomous/cleanup/fix-permissions`); the unlanded list also has the CLI `datawatch autonomous unlanded-work`, the comm verb `autonomous unlanded-work` and the read-only MCP tool `autonomous_unlanded_work`; `scripts/branch-audit.py` flags an archived branch with work not on main as `UNLANDED`. Each read of the unlanded list also returns a `counts` block: `total`, `by_state` (`landed`, `pending` = superseded, `live`, `unlanded` = needs decision), `by_age` (`under_one_day`, `under_one_week`, `older`, by last commit) and `oldest_pending`; the CLI and chat reply print it as `Counts:`, `Age:` and `Oldest pending:` lines before the rows. A daily alert watches the pending (`superseded`) branches: once per calendar day, when their count is strictly above `autonomous.unlanded_alert_threshold` (default 3; 0 alerts on any) and `autonomous.unlanded_alert_enabled` is on (default true), it raises one `warn` alert naming the oldest pending branch and its age; the last-alerted day is kept in `unlanded_alert.json`, so a restart the same day does not repeat it. See [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md) and [howto/automaton-uncommitted-work.md](howto/automaton-uncommitted-work.md).

**Task sub-branch reaper (backup first, then remove).** A separate reaper removes the *task* sub-branches (`worktree_branch`, one per task in parallel mode) of Automata whose work has settled, once per pass, in a repository. It first works out each Automaton's landing state from git alone — **landed** (work branch exists and every commit of it is on the base branch by content, `git cherry`), **dropped** (work branch gone) or **pending** (work branch still carries commits not on base; a comparison git cannot answer reads as pending) — and skips pending Automata whole. A task sub-branch is removed only when every commit of it is contained in the Automaton's work branch (landed case) or the base branch; even one uncontained commit keeps it with a plain reason, and a git error keeps it too. If a merge is in progress (`MERGE_HEAD` in any of the Automata's working directories) the pass ends early and removes nothing. Before any removal the reaper writes a backup ref `refs/datawatch/reap-backup/<branch>/<Unix seconds>` (ref-unsafe branch-name characters become dashes), and only then deletes the branch with `git branch -D` — the one forced delete in this area, permitted because the backup ref exists; a failed backup means the branch is not deleted, and a failed deletion leaves the backup ref restorable. A restore recreates the branch from the newest backup ref for that name (it errors without creating anything when no backup ref exists). Backup refs older than `autonomous.reaped_branch_backup_days` whole days (unset or 0 reads the default **30**; negative is refused on every write surface as a config error) are pruned; refs whose name does not end in a numeric timestamp are never pruned, and pruning closes the restore window for that branch. Set the retention with `datawatch config set autonomous.reaped_branch_backup_days 45`, `PUT /api/config` or `PUT /api/autonomous/config`, comm `configure autonomous.reaped_branch_backup_days=45`, `config_set` or the PWA Settings field "Reaped Automaton branch backup kept (days; 0 or unset = 30)"; `GET /api/config` reports the effective value under `autonomous`. **Operator surface:** `GET /api/autonomous/branch-reap` (the report: `reaped`, `waiting`, `backups`, `backup_days`, `computed_at`; 503 while the base repo is unset), `POST /api/autonomous/branch-reap/run` (one pass; takes no body; a second concurrent pass answers 409) and `POST /api/autonomous/branch-reap/restore` (one branch from its newest backup ref; a branch that was never reaped answers 404) — the two `POST`s need the autonomous write capability from a federated peer; the CLI `datawatch autonomous branch-reap [--json]`, `branch-reap-run [--json]` and `branch-reap-restore <branch> [--json]` (each prints the shared wording, `--json` the raw body); the MCP tools `autonomous_branch_reap`, `autonomous_branch_reap_run` and `autonomous_branch_reap_restore`; the comm verbs `autonomous branch-reap` and `autonomous branch-reap-restore <branch>` (no pass verb); and the PWA **Branch reaper** card on the Automata Events sub-tab (under the cleanup card), which lists the would-be-reaped and held branches with a **Restore** button per branch and no run button. **Still needs review:** nothing runs a reap pass on a timer and the backup-ref expiry has no caller yet, so the refs accumulate until something prunes them, and a **Keep** record on an unlanded branch (`unlanded-keep.json`) does not suppress the reaper. **Live-daemon wiring (found 2026-11-18, fixed):** until the fix, a running daemon answered 503 — `the autonomous manager does not expose the branch reaper` — on all three of the routes above **even when** `autonomous.worktree_base_repo` was set, because the daemon's API wrapper did not carry the reaper's methods; the CLI, MCP, comm and PWA surfaces all failed with it, which is why the repository kept piling up finished Automata while cleanup lagged. The daemon now wires the reaper in with the routes, so the 503 means only that the base repo is unset; on a daemon upgraded across that window, expect a backlog — read the report, run the pass once the list reads as expected, and spot-check a restore before trusting it at scale. See [howto/automaton-worktree-cleanup.md](howto/automaton-worktree-cleanup.md) (*The task sub-branch reaper*).

## Automaton uncommitted-work check (a task is complete only when its work is committed)

An Automaton that commits its own work (it has git settings and either a worktree branch or declared write directories) used to be able to mark a task complete while the task's files sat uncommitted in the worktree. A merge of the branch then shipped without them. The uncommitted-work check looks at the worktree at two moments and, when it finds uncommitted work, commits what belongs to the task, or holds and asks. It is not tied to one repository: it runs `git status` in the Automaton's own worktree and works for any project. An Automaton that does not commit is not checked. The operator guide is [howto/automaton-uncommitted-work.md](howto/automaton-uncommitted-work.md).

**The two checks.** The **per-task** check runs after a task has passed verification and the quality gate and before it is marked complete. It reads `git status` (untracked files included), drops the daemon's own scratch files — the two untracked root launcher files `worker-mcp.json` and `worker-starting-context.md` among them — and anything the staging guard refuses to commit, narrows the list by the scope, and stages and commits the files the task declared (its planned and generated files, and anything under its write directories) by name with the message `task(<short id>): <title>`, never with `-A` or `.` and never skipping commit hooks. A declared path that git ignores (`git check-ignore`) and that is not in the index (`git ls-files --cached` is empty for it), such as a file under `.datawatch/`, is left out of the commit instead of failing it and holding the Automaton; a tracked path is always staged whatever its ignore status, and when git cannot answer the ignore query nothing is left out, so the real git error surfaces. The list of uncommitted files the hold, the question and the before-finished check are built from is filtered before any hold is considered: files the repository's own ignore rules ignore and that are not in the index are dropped (kept when git cannot answer, the conservative side), a tracked file whose only difference from HEAD is the daemon's own marked sections — session guardrails header, memory, RTK, cross-session and platform context — is dropped, and a newly created file whose whole content is those sections is dropped too; a file that also carries a real edit is counted. A task whose only dirt is such files completes without a hold and opens no question. It then looks again; if the commit failed or files remain, the policy decides. Files outside the task's declared files are listed and never committed by this check. The **before-finished** check runs once in the roll-up, when every task is done: it reads the whole worktree (the scope does not apply), commits nothing, and under `hold` stops the Automaton from reaching `completed`, so it is never listed as merge ready. It no longer counts an unedited generated artefact the daemon itself wrote — an artefact (gate report, changelog draft, parity draft, tracker rows or registry row) that still carries its marker line, has no `<!-- edited -->` line, and whose body still matches the hash the daemon recorded in its sidecar when it last wrote it — together with its sidecar file — so an Automaton whose only dirt is what the daemon generated completes and is merge-ready as usual, while an artefact a person edited counts and holds exactly like any other file; the per-task check is unchanged. It needs a local worktree (a work branch, a project directory and no cluster profile). If git cannot read the status, either check is skipped.

**The completion marker file.** A worker writes `DATAWATCH_COMPLETE` at the root of its worktree to say it is done. The daemon treats that file, `CHECKPOINT.md` and the advisory tree lock as its own marker files, not work. New worktrees exclude `/DATAWATCH_COMPLETE` through the worktree's `info/exclude` (the repository `.gitignore` lists it too); both checks skip the marker files whatever git reports and add a sentence naming the skipped files to the question text and blocked reason; and just before the finished check the daemon deletes the one regular file `DATAWATCH_COMPLETE` at the root of a finished Automaton's worktree (a directory, a link or a same-named file in a subfolder is left alone). A worktree holding only a marker is not held; a marker plus a real file is held for the real file only. At daemon start the daemon also answers every older open `uncommitted_work` question whose files are all marker files with the `ignore` option, as actor `autonomous`, and records an `uncommitted_work_resolved` decision; `ignore` touches no file and only clears the hold, and a question listing any real file is left for the operator. No new setting, endpoint, CLI command, comm verb or MCP tool is involved, so there is nothing to configure for this behavior.

**Ignored files and injected sections — what to review.** A declared file that git ignores and does not track (such as a report under `.datawatch/reports/`) is skipped by the task commit: it is never force-staged (`git add -f` is not used), it does not fail the commit, and when the task is held or warned the hold reason carries the note `skipped because it is git-ignored: <list>`. When every declared file is ignored, no commit is made and nothing is left staged. Ignored, untracked files and daemon-injected-only rules files (such as an `AGENT.md` whose only change is the daemon's marked sections) are also left out of the uncommitted-work list. None of this adds a setting, endpoint, CLI command, comm verb or MCP tool; it applies to the next task that finishes. Operator review: an Automaton held *before* this change for such a file keeps its open `uncommitted_work` question — the start-up sweep answers only marker-file questions — so check the **Automata uncommitted work** card and answer those with `ignore` (or `retry`). A generated file that must travel with the work has to be listed outside the ignored `.datawatch/` folder, at a path the repository does not ignore; a file listed under `.datawatch/` stays local and is not shipped with the branch. Review: a commit failure in the hold reason now carries up to 1000 characters (was 300), so the exit status and git output are no longer cut off.

**Launcher artifacts — what to review.** The two files the session launcher drops into a working directory root at session start — `worker-mcp.json` (the session's own, deterministic MCP config) and `worker-starting-context.md` (its deterministic starting-context block) — are launcher artifacts, not a task's work: they are the daemon's own and are excluded from the task's read-only check (the uncommitted-work lists and that dirty check count only the untracked root copies — a tracked root file that carries a launcher name, and a same-named file in a subfolder, are still treated as changes; the match is the exact name at the repository root), and the attempt snapshot and the automatic-commit staging skip both root names by name, whether or not the repository tracks them (skip reason `launcher`). No new setting; it applies to the next task that finishes. Operator review: a task branch that committed one of these files under an earlier version has already merged it, and landed history is never rewritten — if you see `worker-mcp.json` or `worker-starting-context.md` on a merged branch or in a release, review it or remove it yourself; and note the corner above — if your repository itself tracks a root `worker-mcp.json` or `worker-starting-context.md`, the checks still count changes to it as the task's work, but the automatic-commit staging and the attempt snapshot will never stage it (a task that needs that exact path must be given a different name). Neither file replaces anything you configure: a session's profile and MCP mode come from the [worker session profiles](howto/worker-session-profiles.md), and the launcher's own config artifact is the `worker-mcp.json` it writes per session.

**Pre-merge cleanup: daemon sections and launcher files.** Before a task branch is merged into the Automaton's work branch, the daemon settles the daemon-side files on it: a rules file (the root `AGENT.md` or `CLAUDE.md`) whose only difference from the base commit is the daemon's marked sections is restored to the base content — or, when it carries a real edit too, the marked sections are stripped and the edit kept (a section counts as the daemon's only when its lines are exactly what the daemon writes; other text between its markers, under its headings or after an unclosed marker is kept); and a launcher file committed at the branch's root is removed **only when the merge target has none of that file** (present at the branch tip, absent at the base commit). It goes through the branch's ordinary `git add` / `git rm` / `git commit` path, so the branch advances by one plain cleanup commit (`Strip daemon sections from <file> before merge`, `Remove launcher files <names> before merge`) and a branch with nothing of the sort is not advanced at all. A rules or launcher file with uncommitted changes beyond what the cleanup would touch is an error and the merge does not run. The howto is [howto/automaton-parallel-tasks.md](howto/automaton-parallel-tasks.md) (*Before a task branch merges*).

**The policy and the scope.**

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.uncommitted_work_policy` | What happens when work is found uncommitted | `hold` | `hold`, `warn`, `off` (anything else is refused on every write surface; an unset key reads `hold`) |
| `autonomous.automation.uncommitted_work_scope` | Which files the per-task check counts | `task_files` | `task_files`, `worktree` (anything else is refused on every write surface; an unset key reads `task_files`) |

`hold` parks the task as blocked (or, at the finished check, blocks the Automaton) with the reason and the files and raises one question; the task consumes no automatic-retry budget and books no failed attempt (the launch gets an attempt record with `end_reason` `check_refused`, which no counter reads). `warn` still commits a task's declared files but, for anything left, only records a decision, an audit event and a warning alert, and lets the task or Automaton complete. `off` does no check and no commit attempt. `task_files` leaves out files that were already modified or untracked before the task started; `worktree` counts every uncommitted file.

**Changing them.**

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous.automation.uncommitted_work_policy` and `uncommitted_work_scope` |
| **CLI** | `datawatch config set autonomous.automation.uncommitted_work_policy warn` |
| **Web UI** | Settings → General → Automata settings → **Uncommitted-work check** |
| **REST API** | `PUT /api/config` with `{"autonomous.automation.uncommitted_work_policy": "warn"}`, or `PUT /api/autonomous/config` with the `automation` object; `GET /api/config` shows the effective value |
| **Comm channel** | `configure autonomous.automation.uncommitted_work_policy=warn` |

The MCP tool `config_set` takes the same dotted keys; `autonomous_config_set` takes `automation_uncommitted_work_policy` and `automation_uncommitted_work_scope`. They are read live; a change applies to the next task that finishes, with no restart.

**The question.** A hold raises one question, label `uncommitted_work`, with the options `commit`, `discard` and `retry` and the default `hold` (nothing changes until it is answered). It lists at most the first 20 files and marks the ones outside the task's declared files. The recommended answer is `commit` when every file is inside the declared files and `retry` otherwise. Only the question the hold itself names is acted on: an answer to a stale question, and a withdrawn or expired question, change nothing and keep the hold. **commit** stages and commits exactly the listed files that are still uncommitted, then completes the task (re-checking the tree first and holding again under the policy if files remain) or lets the Automaton roll up again. **discard** restores the listed tracked files from the last commit and deletes the listed untracked files, only those, refusing everything if one path lies outside the task directory or inside `.git`, then runs the task again or lets the Automaton roll up again. **retry** touches no file. If a commit or discard cannot be done the hold stays, a warning alert is raised and a fresh question is raised.

**Status.** One read on every surface:

| Surface | How |
|---|---|
| REST | `GET /api/autonomous/uncommitted-work` (optional `?automaton=<id>`) |
| MCP | `autonomous_uncommitted_work` (read-only; optional `automaton` argument) |
| CLI | `datawatch autonomous uncommitted-work [--automaton <id>] [--json]` |
| Comm channel | `autonomous uncommitted-work [automaton-id]` |
| PWA | **Automata uncommitted work** card on the Automation Housekeeping sub-tab, refreshed every 30 seconds; a chip on a held task; a banner on a held Automaton |
| Mobile/wear | The same REST contract, described in `docs/api/openapi.yaml` |

The read is GET-only (any other method is 405), answers 503 while Automata are disabled, and needs the autonomous read capability when called by a federated peer. It is built from the hold records stored on each task and Automaton and runs no git command. It returns `policy`, `scope` and `held`, a list that is empty (never null) when nothing is held; each entry has `automaton_id`, `name`, `task_id`, `task_title` (absent for a whole-worktree hold), `kind` (`task` or `worktree`), `files`, `outside_scope`, `reason`, `question_id` and `held_at`. The hold also appears as `uncommitted_work` on the held task in the task list and on the Automaton summary. The full field documentation is in `docs/api/openapi.yaml`.

**Audit events and decisions.** Every step is written to the audit log and to the Automaton's decision log.

| Moment | Audit event | Decision kind |
|---|---|---|
| A task or Automaton is held | `autonomous_uncommitted_work_held` | `uncommitted_work_held` |
| The `warn` policy records a warning | `autonomous_uncommitted_work_warned` | `uncommitted_work_warned` |
| An operator answer is acted on | `autonomous_uncommitted_work_resolved` | `uncommitted_work_resolved` |
| Files were discarded | — | `uncommitted_work_discarded` |
| A commit answer failed | — | `uncommitted_work_commit_failed` |
| A discard was refused (a path outside the task directory, or no directory) | — | `uncommitted_work_discard_refused` |
| A discard failed | — | `uncommitted_work_discard_failed` |
| The held task could not be run again | — | `uncommitted_work_resolve_failed` |

The audit details carry the Automaton id, the task id when there is one, the files, the files outside the declared files and the cause (the resolved event carries the chosen option, the actor and the question id instead). The held and warned moments also raise a warning alert (*Uncommitted work held* and *Uncommitted work warning*); a failed commit or discard raises *Uncommitted work not resolved*. A held task carries the failure source `uncommitted-work-hold`, and an Automaton blocked by the finished check carries the blocked reason `uncommitted_work`.

**Path guard.** Paths read from `git status` pass one shared relative-path guard (non-empty, no NUL byte, relative, inside the directory after cleaning) before they are joined onto the worktree; absolute and `..`-escaping paths are skipped. It covers the daemon-only-change checks and the task-commit file list, and changes nothing for valid in-tree paths.

**What the check never does.** It never commits a file outside a task's declared files by itself, never stages with `-A` or `.`, never skips commit hooks, never pushes or merges, and never discards anything but the exact files of a hold the operator chose to discard. The status read never runs git and never changes anything. In `off` it does not look at the worktree at all.

---

## Checks and ship steps (what runs around an Automaton and after a release)

The daemon runs four report-only checks around an Automaton's work — the pre-start verifier, the plan rules, the after-done checklist and the registry check — and, when a release is finished, three ship steps: push, tag and CI watch. Every one has a mode, `off`, `shadow` (record only) or `on` (the default), and a project can override the global values. Findings and outcomes are recorded on the Automaton's triage record and read back, newest first, from the two status reads. Neither read changes anything. The operator guide is [howto/automata-checks-and-ship.md](howto/automata-checks-and-ship.md); the terms are defined in [datawatch-definitions.md](datawatch-definitions.md#checks). The pre-start verifier does not refuse a task only for a missing verification script when the spec accounts for it: a verbatim block is written to the script path first, and a spec that tells the worker to create the script lets the task start, with the post-task verification failing it if the file was never written. Both leave a decision on the Automaton (`verifier_materialize`, `verifier_prestart_task_created`); see [howto/automaton-verification-scripts.md](howto/automaton-verification-scripts.md#a-script-that-does-not-exist-yet).

**The five access methods.**

| Task | YAML | CLI | Web UI | REST | Chat |
|---|---|---|---|---|---|
| Read the checks and their findings | n/a | `datawatch autonomous checks [--prd ID] [--project-dir DIR] [--json]` | Automation view, Overview, *Automata checks* card | `GET /api/autonomous/checks[?prd_id=ID&project_dir=DIR]` | `autonomous checks [automaton-id]` |
| Read the ship steps and their outcomes | n/a | `datawatch autonomous ship [--prd ID] [--project-dir DIR] [--json]` | Automation view, Overview, *Automata ship status* card | `GET /api/autonomous/ship[?prd_id=ID&project_dir=DIR]` | `autonomous ship [automaton-id]` |
| Read what a restart now would interrupt | n/a | `datawatch autonomous restart-interruptions [--json]` | n/a | `GET /api/autonomous/restart-interruptions` | `autonomous restart-interruptions` |
| Set a check mode | `autonomous.checks.pre_start_verifier`, `plan_rules`, `after_done`, `registry_readme` (each `off`, `shadow` or `on`); `autonomous.checks.block_when_missing` (`true` or `false`) | `datawatch config set autonomous.checks.plan_rules shadow` | Settings, General, Automata settings, *Checks* | `PUT /api/config` with `autonomous.checks.plan_rules` | `configure autonomous.checks.plan_rules=shadow` |
| Set a ship step | `autonomous.ship.push`, `tag`, `ci_watch` (each `off`, `shadow` or `on`); `tag_format`, `remote`, `ci_workflows` | `datawatch config set autonomous.ship.tag shadow` | Settings, General, Automata settings, *Ship steps* | `PUT /api/config` with `autonomous.ship.tag` | `configure autonomous.ship.tag=shadow` |

MCP agents use `checks_status` and `ship_status` (both read-only, the same objects as the REST reads) and `config_set` for the settings. A value other than `off`, `shadow` or `on`, a non-boolean `block_when_missing`, or a `tag_format` without the `{version}` placeholder is refused and nothing is changed. The two cards read the same routes and poll every 30 seconds.

## Rules and context for planning

When the daemon plans an Automaton it points the planner at the project's rules file and context files, adds the same pointer to each worker and verification prompt, and, for a backend that cannot read files, adds a short rules digest. Every worker prompt that carries that pointer also carries a short, fixed no-checkpoints rule: checkpoint, progress-note and status entries in `AGENT.md`, `CLAUDE.md` or the configured rules file are written only by the operator and the supervisor, and a worker that needs a progress note writes it to `CHECKPOINT.md` at the root of its working directory instead. The planning prompt decompose uses does not carry the rule, and a retried task is never given the pointer or the rule twice. The names, the digest mode and the size limit are settings under `autonomous.rules_context`, with a per-project override; a planning record on each Automaton shows which files were used (names, hashes, sizes, missing files), never their content. The planner also gives each task a rules checklist; a task whose checklist misses an area it touches gets an advisory *rules checklist gap* finding. The walkthrough is [howto/automata-rules-and-context.md](howto/automata-rules-and-context.md); the terms are in [datawatch-definitions.md](datawatch-definitions.md#rules-and-context).

| Task | YAML | CLI | Web UI | REST | Chat |
|---|---|---|---|---|---|
| Read the settings and a planning record | n/a | `datawatch autonomous rules-context [--prd ID] [--project-dir DIR] [--json]` | Settings, General, *Rules and context*; Automaton detail, *Planning record* | `GET /api/autonomous/rules-context[?prd=ID&project_dir=DIR]` | `autonomous rules [automaton-id]` |
| Change them | `autonomous.rules_context.rules_file`, `context_files`, `digest_mode`, `digest_max_bytes`, `projects` | `datawatch autonomous rules-context set --rules-file RULES.md --context-file STATE.md [--project-dir DIR]` | Settings, General, *Rules and context* | `PUT /api/autonomous/rules-context` | `autonomous rules set <key> <value> [project-dir]` |

MCP agents use `rules_context_status` (read-only) and `rules_context_set`. A file name that is absolute or contains `..`, more than eight context files, a digest mode other than `off`, `no_tools` or `all`, or a size outside 512 to 65536 is refused and nothing is written. Changes apply to the next Automaton that is decomposed, with no restart.

---

## Decompose lint mode and rules (`autonomous.decompose_lint`)

Every fresh decomposition is linted before the plan is stored. The mode
(`autonomous.decompose_lint.mode`) is **`shadow` unless you set it**: the
thirty-rule built-in pack (twenty-four `block`, six `warn`) runs and the
findings are recorded, but the plan is never sent back. Set `mode: enforce` and,
while a `block` finding remains, the planner is re-run with the findings fed
back, up to `autonomous.decompose_lint.max_retries` (default 2, cap 5). `off`
runs no lint and records nothing. Read the stored findings of an Automaton
(`datawatch autonomous lint findings <id>`).

Each finding names the task, the rule id and the offending line; a
verification-script rule also names the script. To stop one rule blocking, set
it to `warn` with a same-id operator rule or list it in `disabled_rules`; to
stop the whole lint blocking, leave `mode: shadow`. The rule list and fixes are in
[howto/automaton-decompose-lint.md](howto/automaton-decompose-lint.md#3-the-rule-pack-that-ships)
and
[howto/automaton-verification-scripts.md](howto/automaton-verification-scripts.md#5-how-the-lint-reports-a-finding-and-how-to-fix-each-rule).

---

## Merge-only Automata and nothing to document

A merge-only Automaton (its spec only lands, merges or rebases existing branches) has no docs set task, and the plan shows that skip. For any other Automaton, a docs set task whose attempts end with an empty diff while every other task of its story completed is finished as nothing to document, if the AI verifier agrees there is nothing to document, instead of being held after three tries. If the verifier says no, or cannot answer, the task is held. When it agrees you see the task as completed, not held. No manual cancel of the docs set task is needed any more. To read why, open the task and read its recorded note: it holds the verifier summary that explained the empty diff. Any other docs set failure is still held for operator review. See [howto/automata-standard-tasks.md](howto/automata-standard-tasks.md#merge-only-automata-and-the-nothing-to-document-outcome).

## Standard task modes (`autonomous.task_templates.mode`)

Every decomposed story gets the built-in pack's closing tasks — the ones the project has a place for — appended, and `autonomous.task_templates.mode` — a global map of **template id → mode**, not per-project — decides who performs each appended task: **`llm`** — a worker session runs it, verifier included, like any other task (the default for `docs_set`; also the default for `final_gate`, though the daemon's script gate performs it — see below); **`daemon`** — the daemon performs the task itself and completes it, spending no model session and running no verifier (the default for `changelog_entry`, `parity_issue_draft`, `bounded_load_step` and `version_bump_left_to_merge`); **`off`** — the standard task is not appended to the story at all. In daemon mode, `changelog_entry` and `parity_issue_draft` write their generated artefact with the same edit-protection rules as the generated-artefacts feature: a file already edited, or a kind switched off in the generated-artefact settings, is skipped with the reason recorded in the task's decision note, and the task still completes; a write it cannot make (for example no project directory) marks the task failed. `bounded_load_step` and `version_bump_left_to_merge` write nothing — their spec text is recorded as the story's decision note. A daemon-run task shows in the story record as completed with its decision note, and has **no worker session** in the session list; the structural checks (decompose lint, per-task verification script, report, file tokens) skip it, because a handler performs it, not a judge.

**Merge-only Automata skip the docs set task.** When the Automaton's spec only merges, rebases, resolves conflicts on or lands an existing finished branch and adds no new work, the `docs_set` standard task is not appended to any story. The rule is detected from the spec text (`IsMergeOnlySpec`), so a spec that carries any work verb (add, implement, create, write, fix, build) keeps its docs task. While decompose lint is `shadow` or `enforce`, the daemon log gets `docs set task skipped: merge-only Automaton` for each merge-only spec at decompose time, even when the `docs_set` task was already off. With decompose lint `off` no standard task is applied and no such line is written. Every other standard task, including `final_gate`, is applied as usual. Operators: if a merge-only spec genuinely needs a docs change, reword the spec to name that work so the docs task is kept.

**The `final_gate` exception — no session at all, whichever mode is set.** When the executor reaches a task of kind `final_gate`, the daemon itself runs the **script gate**, and `llm` no longer means a session performs it. The gate resolves its checks by strict preference, and a higher step takes the whole run: the task's own `verification_script` (when it is a path under `.datawatch/verify/`; a valid path whose file is missing fails the gate) — it runs alone; else the project gate command (the project's `policy project_gate_command`, else the global `autonomous.project_gate_command` when set) — it runs alone; else **every** verification script the other tasks of **every story of the Automaton** declare (standard-task tasks and other final gates skipped), in story order, until the first failure. There is **one** final gate per Automaton: the pack applies it once, to the last story, depending on every task, and a `final_gate` the planner placed on an earlier story is silently dropped when the pack is applied (no lint rule rejects it).

The first two steps replace the story scripts rather than adding to them; the last runs all the scripts it finds. Every script it runs must live under the project's `.datawatch/verify/`, and a symlink that leads outside it is refused. It runs the checks in order, all inside one shared deadline — `autonomous.script_gate_timeout_seconds`, default **900** seconds, `0` for no cap, a negative value refused on write — and when the deadline hits the running check's whole process group is killed. Each check's output goes into its own report section, and the report — every section plus the final verdict — is written once, when the run ends, to the task's report path: the template-appended gate's `.datawatch/reports/\<feature\>-final-gate.txt`, or `.datawatch/reports/final-gate.txt` for a custom gate task that carries no path. A clean pass completes the task; a failed check, a timeout, or a gate the daemon could not run at all is a **failed task with the reason named** — a gate with nothing runnable is a visible failure, not an unclosed story — and a decision record is added either way. The mode still matters for the gate: valid values are `llm` (the default) or `off` — `daemon` is refused on write — and `off` means the Automaton has no closing gate at all. The walkthrough is the [script-gate section of the decompose-lint how-to](howto/automaton-decompose-lint.md#the-script-gate-the-final-gate-no-longer-spends-a-session).

**Reading each task's real mode.** The Automata → **Templates** → **Standard tasks** sub-tab draws each task's **mode** as it is resolved (`llm`, `daemon` or `off`), so what it shows is what the decomposer applies. It has **no runner column yet**: a `final_gate` on `llm` still shows `llm` there, while its runner is the script gate. Read `runner` on the CLI (`datawatch autonomous standard-tasks`), REST (`GET /api/autonomous/standard-tasks`), MCP (`autonomous_standard_tasks`) or the comm channel (`standard tasks`). The runner values are described in [howto/automata-standard-tasks.md](howto/automata-standard-tasks.md#the-runner-column).

**Choosing the write that does not clobber the rest.** There are two write paths, and only one of them is block-scoped. The **per-template mode keys** — `autonomous.task_templates.mode.<id>` over `PUT /api/config`, `datawatch config set autonomous.task_templates.mode.<id> <mode>` on the CLI, `configure autonomous.task_templates.mode.<id>=<mode>` on chat or comm, the MCP `autonomous_config_set` `task_templates_mode`, or the per-template select in Settings — **merge one mode onto the stored mode map**: an id you leave out keeps its mode, and `enabled`, `templates` and `projects` are untouched. The **decompose-lint config surface** (the MCP `autonomous_decompose_lint_config_set` tool, `PUT /api/autonomous/decompose-lint/config`, and the decompose-lint card in Settings) replaces the `task_templates` block **whole when it is sent**: the decompose-lint card sends back the `task_templates` block it loaded when the card was opened, with only its enabled checkbox changed, so `mode`, `templates` and `projects` survive a save. A change another client made to that block after the card loaded is overwritten by the save, so reopen the card before saving. The other decompose-lint write surfaces (REST, MCP and CLI) still replace the whole block when they send it, so a hand-written block that carries only some of the fields resets the rest. If you write the block through REST, MCP or CLI, read the live config, change the mode map in the returned `task_templates` block, and write that whole block back. There is no per-project mode; the `projects` map only switches template application on or off per project.

| Task | YAML | CLI | Web UI | REST | Chat |
|---|---|---|---|---|---|
| Read the current modes and block | `autonomous.task_templates.mode.<id>` | `datawatch autonomous lint config` | Settings, decompose-lint settings | `GET /api/autonomous/decompose-lint/config` | `autonomous lint config` |
| Change one standard task's mode | the `mode` entry per id under `autonomous.task_templates` (an id you do not write keeps its mode) | `datawatch config set autonomous.task_templates.mode.<id> daemon` | the per-template select in Settings — saves that one template's mode | `PUT /api/config` with `{"autonomous.task_templates.mode.<id>": "<mode>"}` — or the whole `autonomous.task_templates.mode` map, which replaces the *map* and leaves `enabled`, `templates`, `projects` alone | `configure autonomous.task_templates.mode.<id>=<mode>`, or the MCP `autonomous_config_set` with `task_templates_mode` (JSON object or `id=mode` pairs) — merges one id at a time |

The walkthrough is [howto/automaton-decompose-lint.md](howto/automaton-decompose-lint.md#template-mode-who-runs-the-task) and [its script-gate section](howto/automaton-decompose-lint.md#the-script-gate-the-final-gate-no-longer-spends-a-session); the terms, including the daemon-mode behavior of each template and the script gate, are in [datawatch-definitions.md](datawatch-definitions.md#decompose-lint).

---

## Planning failures (a draft that could not be planned)

An Automaton whose planning gave up is a draft with no stories; the
reason is recorded on it, not lost. Read the record before you retry:
it names the rule, the exact phrases (at most 20), the category,
whether it can be retried, the retry counts per category and the budget
of that category.

- **Release numbers are corrected by the daemon.** If a fixed release
  number is the only content failure of a plan, the daemon rewrites it to
  "the release" or "the next patch above main" and logs one `auto_correct`
  decision line (`old -> new`, with story and task) instead of failing.
  It does so only when every other plan check passes on the corrected
  plan. Only the Automaton's own release version is rewritten; a Python,
  Go or library version, a pin, a path or an image tag stays as written.
  Operator review: an Automaton that really must name such a version in a
  release task is no longer flagged, so check those specs by hand.
- **A non-retryable failure raises one warning alert**, "Automaton could
  not be planned: <title>", once per recorded failure, and survives a
  restart without repeating. A retryable failure raises nothing until its
  retry budget is spent.
- **A plan with a fixable field is a content failure, not a terminal
  one.** When the planner wrote valid JSON the parser cannot accept — a
  task's `verification` value that is a number, boolean or array, or a
  malformed `verification` object — the daemon records it as a `content`
  category failure (rule `decompose-parse`) and retries planning within the
  content budget (the auto-fix retries, one at the default configuration),
  carrying the parse error — it names the offending field and task — back to
  the planner as the next attempt's guidance. It never consumes infra retry
  budget. A reply that is not valid JSON takes the same retry, and the
  guidance adds what is needed (one valid JSON object of the shape the prompt
  names, with nothing around it); once that is spent it ends as the terminal
  invalid-response failure. An empty reply, a reply over the size bound and a
  parser panic take no retry. A spent budget on a fixable field leaves a
  non-retryable `content` record on the usual alert and question path.
  A `verification` value that is a plain string is accepted as an
  unverified result (`ok` false, the string as its summary) rather than
  rejected; a missing value or `null` means "no verification result".
- **A reword question is asked when the daemon can fix every finding.**
  Answer **Fix the wording and plan again** to rewrite the spec with the
  spec lint's suggestions and plan again, or **Leave it** (the default) to
  change nothing. A spec with a private address or a worktree path needs
  your hand: the alert is raised and no question is asked.
- **The planner's prompt carries a forbidden-pattern list** (fixed release
  number, tracker id, system path, private address, worktree path) after
  the decompose guidance; it is not configurable. Both planning prompts
  also carry the fixed **full-file-path rule** — every file named in a
  task title, spec or files list is written as its full repo-relative
  path, in one piece, with no ellipsis, abbreviation, truncation or prose
  wrapping — because the structural check extracts file names up to the
  first space and a severed name is reported as a missing file.
- **The daemon can re-plan a stuck draft by itself.** The `autonomous.housekeeping_repairs.planning` group (default `report`) does what the reword question's fix answer does, for a draft with no stories whose non-retryable failure the daemon can reword; in `report` it only records it. See *Housekeeping repairs: planning* above.
- Nothing here touches, kills or signals a session. The retry budget is the existing `retry_policy`; the planning repair group is the only setting for the daemon's own re-plan.

Details and the question's wording: [howto/automaton-decompose-lint.md](howto/automaton-decompose-lint.md#6a-planning-failures-what-you-see-what-the-daemon-fixes-what-it-asks).

## Gate repair (`autonomous.gate_repair.mode`)

When the script gate of an Automaton final gate fails for a cause the daemon owns, the gate repair engine works it out **of band, after the verdict is in**: it classifies the failure, and in `on` mode applies the safe repair and re-runs the gate once. Its result never changes the gate's verdict — the gate still ended failed in every case — and it never guesses. The mode is read live from the config on each failed gate, so a `configure` change applies to the next failure with no restart. The walkthrough is [howto/automaton-gate-repair.md](howto/automaton-gate-repair.md); the terms are in [datawatch-definitions.md](datawatch-definitions.md#gate-repair).

**The failure classes and their repairs (checked in this order).**

| Class | What failed | The repair in `on` mode |
|---|---|---|
| `later_story_script` | a script this story's tasks may not edit yet — a later story owns it | reset: the gate run is reset to run again; nothing is created now, the gate passes when that later story lands |
| `docs_mirror_stale` | the built-in docs mirror was stale | run `make sync-docs` in the task's work tree, re-run the gate (the record's `after` is the `make sync-docs` output; there is no `before`) |
| `allowed_list_rejects` | the script's own allowed-file list refused one of the files the task declares | add the file to that list in the script, re-run |
| `tracker_id_css_hex` | a tracker id in one story matched a CSS hex-color constant in another | narrow that story's id pattern, re-run |
| `pipe_sigpipe` | a pipe closed before the command ran, or a command missing | stop the broken pipe or call, re-run |
| `restart_killed` | the gate itself was healthy but the daemon restarted and killed it | re-run it (it was killed, not failed) — the only re-run outside the repair budget |
| `unknown` | a new or unclear cause | nothing: one held operator question (or a warning alert, when questions are disabled) |

**The budget and the hard limits.** Each task may spend its repair budget **once per class**; the budget is spent only when a repair succeeds (a spent budget holds one operator question; a repair that fails spends nothing, raises no question, and the gate stays failed), the ledger is stored under the daemon's data directory (default `~/.datawatch/gate_repair_budget.json`) and survives restarts. Edits touch only files under the project's `.datawatch/verify/`; each record keeps its repair text (the `before`/`after` pair of the script edit, the `make sync-docs` output of the mirror rebuild — the one step outside that folder, which only refreshes the gitignored mirror). The engine never merges, ships, deletes, ends or signals, and never changes a model, backend or security workflow. `restart_killed` and `later_story_script` edit no file at all. One question per failed gate and class; while one is open it is not raised again. In `report` mode nothing is spent and nothing is edited — it classifies, records the would-be repair and raises one warning alert, "Gate repair found" (an `unknown` class is recorded the same way, with the same alert); in `on`, a spent budget, an `unknown` class or a refused repair is recorded as held, raises the held question, and raises the "Gate repair held" warning alert (that alert also fires when the question can't be raised); an applied repair raises no alert — its record and decision line are enough. With the mode `off` the engine does not run at all.

Nothing here changes what a failed task means: the operator's failed-gate path, the retry budget and the verifier are untouched, and a spent budget or an `unknown` class is one held operator question, never a retry loop and never a guess.

**The access methods.**

| Task | YAML | CLI | Web UI | REST | Chat |
|---|---|---|---|---|---|
| Set the mode | `autonomous.gate_repair.mode` (`off`, `report` or `on`; default `report`) in `~/.datawatch/config.yaml` | `datawatch config set autonomous.gate_repair.mode on` | Settings → General → Automata settings → **Gate repair** (mode select); the Automation page card (housekeeping sub-tab) selects between `report` and `on` (`off` is set in Settings) | `PUT /api/config` with `{"autonomous.gate_repair.mode": "on"}` | `configure autonomous.gate_repair.mode=on` |
| Read the mode, the records (newest first) and the budget | n/a | `datawatch autonomous gate-repair status [--json]` | Automation page (housekeeping sub-tab) → **Gate repair** card: the mode in effect, the recent findings (cause, repair, before/after) and the spent repair budget | `GET /api/autonomous/gate-repair` | `autonomous gate-repair status` |
| Run the engine now — one pass over every failed gate, or one failed gate | n/a — the mode is what a run honors | `datawatch autonomous gate-repair run [--automaton ID --task ID] [--json]` | Automation page (housekeeping sub-tab) → **Gate repair** card → **Run now** (one pass) | `POST /api/autonomous/gate-repair/run` — empty body: one pass; both `automaton_id` and `task_id`: one gate; exactly one is refused with 400 | `autonomous gate-repair run [automaton=ID task=ID]` |

A run is the same engine path as the out-of-band work after a failure: it honors the live mode (in `report` it only records what it would do and changes nothing; in `on` it applies the safe repair and re-runs the gate once), spends the same repair budget, writes the same records and decision lines, and is bound by the same hard limits. It answers with the run outcome(s) and a fresh status read, and it never changes the mode. The earlier plural read — `GET /api/autonomous/gate-repairs`, the `gate_repairs` MCP tool, `datawatch autonomous gate-repairs`, `autonomous gate-repairs` in chat — still answers the same object; the singular surfaces above are the current ones and the only ones with the run verb (operator review: whether the plural alias stays).

MCP agents read with the `autonomous_gate_repair_status` tool (no arguments, read-only — reading never repairs anything, raises an alert or changes a mode), run the engine with `autonomous_gate_repair_run` (both `automaton_id` and `task_id` to repair one failed gate, neither for one pass; exactly one is refused) and change the mode with `config_set` on the key `autonomous.gate_repair.mode`. A mode other than `off`, `report` or `on` is refused on every write surface, naming the key and the valid values, and nothing is changed. The read route is GET-only (any other method is 405), the read needs the autonomous read capability when called by a federated peer, the run route needs the autonomous run capability, and both routes answer 503 until the engine is wired.

**Where to see it.**

| Surface | How |
|---|---|
| REST | `GET /api/autonomous/gate-repair` — `mode`, `budget` (one entry per spent task/class) and `records`, newest first, each with the failure class, what it would do or did, the undo (the `before`/`after` text pair when a script changed) and the held question; `POST /api/autonomous/gate-repair/run` — one pass or one gate, answering the run outcome(s) and a fresh status |
| MCP | `autonomous_gate_repair_status` (same object, read-only, no arguments) and `autonomous_gate_repair_run` (both ids or neither) |
| CLI | `datawatch autonomous gate-repair status`: the mode, the budget in lines, each record below it; `datawatch autonomous gate-repair run`: the run's outcomes then the fresh status; `--json` for the object |
| Comm channel | `autonomous gate-repair status`: the same lines, budget then records; `autonomous gate-repair run [automaton=ID task=ID]`: the run's outcomes then the fresh status |
| Web UI | Automation page → **Gate repair** card: the mode in effect (with a mode select), the recent findings (cause, repair, before/after), the spent repair budget and a **Run now** button that runs one pass |

## Model request progress (a hung request told from a slow one)

A worker or verifier session can wait a long time on one model request, and a hung request looks the same from outside as a slow one. When the session's model runs on a registered compute node, the daemon watches the request and reports whether the node still shows signs of work. It is observation only: it makes no model call and never ends a worker, retries on another backend or unloads a model. The walkthrough is [howto/model-request-progress.md](howto/model-request-progress.md).

**What it reads.** On every poll (`autonomous.request_watch.poll_seconds`, default 30) the daemon asks the node for its running-models listing and, when the node has an attached observer and `use_gpu_signal` is on, for its GPU activity. A change in the listing, or a GPU at or above `gpu_busy_percent`, is progress. Only Ollama nodes have a signal source today. A session is watched only when it is running or waiting for input, its model runs on a registered compute node, and it is the worker of an in-progress task or the verifier of a task.

**The states and the summary.** `generating` (`waiting on a model request: generating`), `idle` (`waiting on a model request: no progress for N minutes`), `unreachable` (`waiting on a model request: node unreachable, no progress for N minutes`) and `unknown` before the first sample. A request is over the threshold when the time without progress reaches `no_progress_minutes`; an unreachable node counts only while `unreachable_counts` is on.

**At the threshold.** One warning alert ("Automaton model request is not progressing", `raise_alert`) and one operator question (`raise_question`, needs `autonomous.questions.enabled`) that offers the choices in `remediation_options`: `keep_waiting` (always offered and always the default), `end_worker`, `retry_other_backend` and `unload_reload_model`. The question is not blocking and does not park or change the task; answering it only records the choice as a `request_watch_answer` decision, and the operator acts by hand. Both are raised once per episode, and an open question is withdrawn when the request recovers or the session ends.

**Keys.** All under `autonomous.request_watch`, read live with no restart:

| Key | Default | Accepted values |
|---|---|---|
| `enabled` | `true` | `true`, `false` |
| `poll_seconds` | `30` | whole number, 1 or more |
| `no_progress_minutes` | `30` | whole number, 1 or more |
| `observe_workers` | `true` | `true`, `false` |
| `observe_verifiers` | `true` | `true`, `false` |
| `use_gpu_signal` | `true` | `true`, `false` |
| `gpu_busy_percent` | `10` | whole number, 1 to 100 |
| `unreachable_counts` | `true` | `true`, `false` |
| `raise_alert` | `true` | `true`, `false` |
| `raise_question` | `true` | `true`, `false` |
| `remediation_options` | unset (all four) | any of `keep_waiting`, `end_worker`, `retry_other_backend`, `unload_reload_model`; an explicit empty list offers `keep_waiting` only |

A bad value is refused on every write surface, naming the key and the valid values, and nothing is written.

**Changing them.**

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous.request_watch` with any of the eleven keys (see `docs/config-reference.yaml`) |
| **CLI** | `datawatch config set autonomous.request_watch.no_progress_minutes 45` |
| **Web UI** | Settings → General → Automata settings → **Model request watch** |
| **REST API** | `PUT /api/config` with `{"autonomous.request_watch.no_progress_minutes": 45}`; `GET /api/config` shows the block under `autonomous.request_watch` with defaults filled in |
| **Comm channel** | `configure autonomous.request_watch.no_progress_minutes=45` |

The MCP tool `config_set` takes the same dotted keys; `autonomous_config_set` takes `request_watch_enabled`, `request_watch_poll_seconds`, `request_watch_no_progress_minutes`, `request_watch_observe_workers`, `request_watch_observe_verifiers`, `request_watch_use_gpu_signal`, `request_watch_gpu_busy_percent`, `request_watch_unreachable_counts`, `request_watch_raise_alert`, `request_watch_raise_question` and `request_watch_remediation_options`.

**Where to see it.**

| Surface | How |
|---|---|
| REST | `GET /api/autonomous/request-watch` (optional `session` and `automaton` query parameters) |
| MCP | `autonomous_request_watch` (read-only; optional `session` and `automaton` arguments) |
| CLI | `datawatch autonomous request-watch [--session ID] [--automaton ID] [--json]` |
| Comm channel | `autonomous request-watch [session <id> \| automaton <id>]` |
| Web UI | **Automata model request progress** card on the Automata Events tab (hidden while nothing is watched), refreshed every 10 seconds; a chip on each watched session row, the session detail header and the task row |

The read is GET-only (any other method is 405), needs the autonomous read capability when called by a federated peer, and answers 503 until the watch is wired. It returns `enabled`, `poll_seconds`, `no_progress_minutes` and `observations`; each observation carries `session_id`, `automaton_id`, `task_id`, `role`, `node`, `model`, `state`, `last_change`, `no_progress_seconds`, `last_poll`, `over_threshold`, `error` (left out when empty) and `summary`. With the watch off the list is empty.

**Limits.** A large model can take many minutes to give a first response, and until then it reads as `idle`; raise `no_progress_minutes` for slow hardware and attach an observer to the node so GPU activity can show the work. The time without progress starts at the first poll that sees the session.

## Automaton protected paths (a task may not change the rules without a decision)

A worker can edit any file inside the project, including the file that holds the project's rules, the code owners file and the workflow files, and the review that should catch it used to read the rules from the same tree the worker changed. Protected paths close that gap with two parts: a **gate** that, after a worker attempt, compares the task's directory with the base commit and acts when a protected path changed that the Automaton is not authorised for, and a **base-commit rules read** that gives the rules review the rules as they were before the work started. Neither is tied to one repository: the gate runs read-only git in the task's own directory and works for any project. Worker progress notes no longer reach the gate in the ordinary case either: every worker prompt that gets its rules and context block also gets a short, fixed rule that the Checkpoints sections of the rules files are operator- and supervisor-only and that a worker progress note belongs in `CHECKPOINT.md` ([worker progress notes no longer touch the rules file](howto/automaton-protected-paths.md#worker-progress-notes-no-longer-touch-the-rules-file)). The gate also covers the rule's failure mode: a worker that appends a checkpoint entry to the rules file anyway is not held when that entry is the file's entire change since the base commit — the gate strips the entry out of the file and records a `protected_paths_checkpoint_reverted` decision — and a change that goes beyond the entry is still held the same way (see [the checkpoint-entry revert](howto/automaton-protected-paths.md#the-checkpoint-entry-revert)). The operator guide is [howto/automaton-protected-paths.md](howto/automaton-protected-paths.md).

**The three keys.**

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.protected_paths` | The paths a task may not change without a decision | The project rules file (`autonomous.rules_file`, `AGENT.md` when unset), `CODEOWNERS`, `.github/workflows/` | A list of repository-relative files, directories (trailing slash or `/**`) and globs (`*`, `?`, `[ ]`; a `*` never crosses a slash); at most 100 entries of at most 256 bytes; an absolute entry or a `..` segment is refused; an empty list reads the default; an explicit list replaces the default entirely |
| `autonomous.automation.protected_paths_action` | What happens when a task changes a protected path | `hold` | `hold`, `warn`, `block`, `off` (anything else is refused on every write surface; an unset key reads `hold`) |
| `autonomous.automation.rules_review_source` | Where the rules review reads the project rules | `base_commit` | `base_commit`, `worktree` (anything else is refused on every write surface; an unset key reads `base_commit`) |

`hold` parks the task as blocked with the changed paths and raises one question; the task consumes no automatic-retry budget and books no failed attempt (the launch gets an attempt record with `failed_check` `protected_paths`, which no counter reads). `warn` records a decision, an audit event and a warning alert and lets the task go on. `block` parks the task as blocked with the error `protected_path_blocked: <paths>` and raises no question. `off` does no check. Apart from the [checkpoint-entry revert](howto/automaton-protected-paths.md#the-checkpoint-entry-revert) — a worker's own checkpoint entry, stripped from a rules file when it is the file's entire change since the base commit — the gate never reverts, resets, amends or rewrites anything. `base_commit` gives the judge the rules and context files as they were at the Automaton's base commit; `worktree` tells it to read them from the working directory. The rules review itself runs only when `rules-review` is in the Automaton's guardrail list.

**Changing the settings.**

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `automation:` → `protected_paths`, `protected_paths_action` and `rules_review_source` |
| **CLI** | `datawatch config set autonomous.automation.protected_paths_action warn` (and `datawatch config set autonomous.automation.protected_paths "AGENT.md,ops/"`) |
| **Web UI** | Settings → General → Automata settings → **Protected paths** |
| **REST API** | `PUT /api/config` with `{"autonomous.automation.protected_paths_action": "warn"}` (the list takes a JSON array or one comma-separated string), or `PUT /api/autonomous/config` with the `automation` object; `GET /api/config` shows the effective values, the list being the one in effect |
| **Comm channel** | `configure autonomous.automation.protected_paths_action=warn` |

The MCP tool `config_set` takes the same dotted keys. A value that is not allowed is refused with an error naming the allowed words or the offending entry, and nothing is written. All three are read live; a change applies to the next task that finishes an attempt, with no restart.

**What the gate compares.** It resolves the base commit for the task (the commit recorded before its first attempt, then before its latest attempt, then the merge-base of its directory and the Automaton's base branch, each checked to be a commit and an ancestor of the head) and takes the union of `git diff --name-only --no-renames <base>` and the untracked files. A file that was already modified or untracked before the task started is left out unless a commit made since the base touched it, or its content or staged entry differs from the record the daemon took before the task's first worker (a SHA-256 per protected path, with the daemon's own rules-file sections set aside; kept across retries and restarts; for a task that was held on protected paths, through every reset until the check passes or the change is approved). A recorded file that was put back to the base text or deleted counts too. A task with no record leaves such a file out unless a commit touched it. It runs in direct mode and in worktree mode, whatever the verifier said, after the verification result is stored and before the file-drift checks. When the base commit or the changed files cannot be read, it records a `protected_paths_check_skipped` decision, raises a warning alert and lets the task continue. The daemon's own write into the rules file is checked like any other change.

**The question.** A hold raises one question, label `protected_paths`, with the options `approve`, `reject` and `change_spec` (labels *Approve this change*, *Reject it* and *Change the spec*) and the default `hold` (nothing changes until it is answered). It lists at most the first 20 paths and carries no recommendation. Only the question the hold itself names is acted on: an answer to a stale question, and a withdrawn or expired question, change nothing and keep the hold. **approve** adds the paths to the task's approved paths and completes the task (the approval is for this task only and never changes the Automaton's authorised paths). **reject** restores each listed path to its content at the base commit, removes a path the task added, commits that as a new commit `task(<short id>): restore protected paths`, then runs the task again with a note that the paths must not change; it refuses everything if a path lies outside the task directory or had uncommitted work before the task started (that file has to be restored by hand), never rewrites history and uses no retry budget. **change_spec** keeps the task blocked until its instructions are edited and it is reset. If a restore cannot be done the hold stays, a warning alert is raised and a fresh question is raised.

**Authorised paths.** One Automaton can be authorised for some protected paths in advance. The list replaces the current one and an empty list clears it; entries follow the same three forms and the same limits as the protected list. A path under it passes in every action and the first use is recorded as a `protected_paths_authorised` decision. Authorising does not answer a task that is already held.

| Method | How |
|--------|-----|
| **REST API** | `POST /api/autonomous/prds/{id}/set_authorized_paths` with `{"paths": ["RULES.md", "ops/"]}`; the answer is the updated Automaton with `authorized_paths` when any are set |
| **MCP** | `autonomous_prd_set_authorized_paths` with `id` and `paths` (an empty array clears the list) |
| **CLI** | `datawatch autonomous authorize-paths <automaton-id> --path RULES.md --path ops/` or `--clear` |
| **Comm channel** | `autonomous authorize-paths <automaton-id> <path> [<path>...]` or `autonomous authorize-paths <automaton-id> clear` |
| **Web UI** | The Automaton's detail page → **Authorised paths** card |

**Where to see.**

| Location | What you see |
|----------|-------------|
| **Web UI** | Automation view → Overview sub-tab → **Automata protected paths** card, refreshed every 30 seconds; a **Protected paths (N)** chip on a held task; a banner on a held Automaton |
| **REST API** | `GET /api/autonomous/protected-paths` (optional `?automaton=<id>`) → `action`, `rules_source`, `paths`, `held[]`, `authorized[]` |
| **MCP** | `autonomous_protected_paths` (read-only; optional `automaton` argument) |
| **CLI** | `datawatch autonomous protected-paths [--automaton <id>] [--json]` |
| **Comm channel** | `autonomous protected-paths [automaton-id]` |
| **Audit log** | Events listed below |
| **Automaton decision log** | Decisions listed below |
| **Alerts** | Warning alerts *Protected paths held*, *Protected paths warning*, *Protected paths blocked*, *Protected paths check skipped* and *Protected paths not restored* |

The read is GET-only (any other method is 405), answers 503 while Automata are disabled, and needs the autonomous read capability when called by a federated peer. It is built from the hold records stored on each task and the authorised list stored on each Automaton and runs no git command. It returns `action`, `rules_source`, `paths`, `held` and `authorized`; `paths`, `held` and `authorized` are empty lists, never null. A `held` entry has `automaton_id`, `automaton_title`, `task_id`, `task_title`, `paths`, `action`, `reason`, `question_id`, `since`, `base_commit` and `awaiting_spec_change`; an `authorized` entry has `automaton_id`, `automaton_title` and `paths`. The hold also appears as `protected_path_hold` on the held task in the task list, the approved paths as `approved_protected_paths`, and the authorised list as `authorized_paths` on the Automaton. The full field documentation is in `docs/api/openapi.yaml`.

| Moment | Audit event | Decision kind |
|---|---|---|
| A task is held | `autonomous_protected_paths_held` | `protected_paths_held` |
| The `warn` action records a finding | `autonomous_protected_paths_warned` | `protected_paths_warned` |
| The `block` action parks a task | `autonomous_protected_paths_blocked` | `protected_paths_blocked` |
| An operator answer is acted on | `autonomous_protected_paths_answered` | `protected_paths_approved`, `protected_paths_rejected` or `protected_paths_spec_change_requested` |
| An answer did not match the hold | — | `protected_paths_answer_ignored`, `protected_paths_answer_invalid` |
| An Automaton's authorised list is set | `autonomous_protected_paths_authorised_set` | `protected_paths_authorised_set` |
| A task changed a path the authorised list covers | — | `protected_paths_authorised` |
| The gate stripped a worker's checkpoint entry from the rules file | — | `protected_paths_checkpoint_reverted` |
| The check could not run | — | `protected_paths_check_skipped` |
| The rules review fell back to the working tree | — | `rules_review_source_fallback` |

The audit details carry the Automaton id, the task id, the paths and the base commit (the answered event carries the chosen option, the actor and the question id as well). A held task carries the task error `protected_path: <paths>`, a blocked one `protected_path_blocked: <paths>`.

**Known limits.** In direct mode a change made by the operator or by a parallel task in the same tree during the task can be attributed to it. A file that was dirty before the task started is not attributed unless a commit made since the base touched it. When the base commit cannot be resolved the gate skips with a warning and the rules review reads the working tree for that run; both are recorded.

**What the gate never does.** Apart from the [checkpoint-entry revert](howto/automaton-protected-paths.md#the-checkpoint-entry-revert) — a worker's own checkpoint entry, stripped from a rules file when it is the file's entire change since the base commit — it never reverts, resets, amends or rewrites a change by itself, never pushes or merges, and never changes the list, the action or an authorised list on its own. Only the **reject** answer puts files back, only the exact paths of the hold, in a new commit. The status read never runs git and never changes anything. In `off` it does not look at the tree at all.

---

## Automaton pending items (work with no Automaton yet)

A **pending item** is a named piece of work that has no Automaton yet. An Automation can carry it as a member, in its place in the chain. When the chain reaches it the Automation **holds** there; attaching an Automaton converts the member in place into an ordinary Automaton member and the Automation carries on. The daemon keeps its own registry of pending items, a JSON file in the Automaton store directory, and never reads one out of a document you maintain. It works for any project: nothing in it assumes a numbering sequence, a file name or the layout of any repository. The operator guide is [howto/automaton-pending-items.md](howto/automaton-pending-items.md).

**The item.** Each item has `id` (eight hex characters, generated by the daemon), `ref` (an optional outside label), `title`, `state` (`waiting`, `attached` or `done`; `done` is final), `source` (`internal` or `file`), `automaton_id` (set on attach) and the times `created_at`, `updated_at`, `attached_at` and `done_at`. A member that carries an item has kind `pending_item` and the item's id, and no Automaton id; after an attach it is an ordinary Automaton member that keeps the item id as provenance.

**The settings.** All nine live under `autonomous.automation.`, are read live and take effect with no restart. A value that is not allowed is refused on every write surface with an error that names the allowed words, and nothing is written. A column setting is a header name (matched without regard to case) or a 1-based column number.

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.pending_item_policy` | Hold at a waiting item, or skip it | `hold` | `hold`, `skip` (an unset or unknown value reads `hold`) |
| `autonomous.automation.pending_item_auto_resume` | Resume a blocked Automation when an Automaton is attached | `true` | `true`, `false` |
| `autonomous.automation.pending_item_source.path` | The file registry to read; empty means none | empty | A file path |
| `autonomous.automation.pending_item_source.id_pattern` | Which id cells count as items | `^\S+$` | A valid regular expression, at most 512 characters |
| `autonomous.automation.pending_item_source.id_column` | The id column | `1` | A header name or a number from 1 |
| `autonomous.automation.pending_item_source.title_column` | The title column | `2` | A header name or a number from 1 |
| `autonomous.automation.pending_item_source.state_column` | The state column; empty means the table has none | empty | A header name or a number from 1 |
| `autonomous.automation.pending_item_source.done_values` | State words that mean the item is done | `done`, `closed`, `shipped` | A list of non-blank words, compared without regard to case |
| `autonomous.automation.pending_item_source.on_missing_row` | What to do with a file item whose row disappeared | `keep` | `keep`, `drop` |

**Changing the settings.**

| Method | How |
|---|---|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `automation:` → `pending_item_policy`, `pending_item_auto_resume` and a `pending_item_source:` block with `path`, `id_pattern`, `id_column`, `title_column`, `state_column`, `done_values` (a list) and `on_missing_row` |
| **CLI** | `datawatch config set autonomous.automation.pending_item_policy skip`; a list is written as comma separated words, for example `datawatch config set autonomous.automation.pending_item_source.done_values done,closed` |
| **Web UI** | Settings → General → Automata settings → **Pending items** (one field for each of the nine settings, each with a help link) |
| **REST API** | `PUT /api/config` with `{"autonomous.automation.pending_item_policy": "skip"}`, or `PUT /api/autonomous/config` with the `automation` object (`pending_item_policy`, `pending_item_auto_resume` and a `pending_item_source` object); `GET /api/config` shows the effective value |
| **Comm channel** | `configure autonomous.automation.pending_item_policy=skip` |

The MCP tool `config_set` takes the same dotted keys; `autonomous_config_set` takes the matching `automation_pending_item_*` arguments.

**Holding.** With policy `hold`, an Automation whose cursor reaches a waiting item member becomes `blocked` with a reason that names the item and holds there; every later member stays behind it. It ends when an Automaton is attached, when the item turns `done` (the member is passed over), when the member is skipped or removed, or at once under policy `skip`, which passes over the member on its complete edge and leaves the item `waiting`. A member whose item has vanished from the registry also holds, with a reason that says so. With `pending_item_auto_resume` off an attach converts the member but leaves the Automation blocked, and the attach reply says so in `notes`.

**The file registry.** With `pending_item_source.path` set, the daemon reads the pipe tables of that file: a relative path may not leave the project directory by `..` or a symbolic link, and the file must be a regular file of at most 2 MiB. It reads the file when it starts and when asked (the refresh action); it does not poll, and it never writes to the file. A row becomes a `waiting` item with source `file` and `ref` set to its id cell when its id matches `id_pattern` and its title is not empty; a row already in a done state is added as `done`. A changed title updates the item; a done state moves it to `done` and releases an Automation held on it. For an item whose row has gone, `on_missing_row` decides: `keep` leaves it, `drop` removes it only while it is `waiting` and belongs to no Automation. An item recorded through the daemon (source `internal`) is never touched by a read. A file that cannot be read is reported in the reply's `error` and leaves the registry as it was. With no path set, the refresh reports `configured: false` and changes nothing.

**Reading and changing the registry.**

| Surface | Read | Change |
|---|---|---|
| REST | `GET /api/autonomous/pending-items` (optional `?state=` and `?automation_id=`) | `POST /api/autonomous/pending-items`, `POST /api/autonomous/pending-items/{id}/attach`, `POST /api/autonomous/pending-items/refresh`; `POST /api/automations/{id}/insert_member` with `pending_item_id` puts an item in an Automation |
| MCP | `autonomous_pending_items` (read-only) | `autonomous_pending_item_add`, `autonomous_pending_item_attach`, `autonomous_pending_items_refresh`; `automation_insert_member` with `pending_item_id` |
| CLI | `datawatch autonomous pending-items [--state S] [--automation ID] [--json]` | `datawatch autonomous pending-item-add`, `pending-item-attach`, `pending-items-refresh`; `datawatch automation insert <id> --pending-item <item>` |
| Comm channel | `autonomous pending-items [state] [automation-id]` | `autonomous pending-item-add`, `autonomous pending-item-attach`, `autonomous pending-items-refresh`; `automation insert <id> pending_item=<item> <reason>` |
| PWA | **Pending items** card on the Automation Overview sub-tab, refreshed every 30 seconds | Add form, **Attach Automaton** control and **Read the file registry now** button on the same card |

The routes answer 503 while Automata are disabled and need the autonomous read capability (GET) or write capability (POST) when called by a federated peer; any other method is a 405. An unknown `state` is refused with `400:`, a blank title, a title over 300 characters or an attach without `automaton_id` with `400:`, an unknown item or Automaton with `404:`, and an attach of an item that is not waiting, of an Automaton that is a template, a child Automaton, already attached to an item or already in an Automation (or an insert of an item that is not waiting, or already in another Automation) with `409:`. The field documentation is in `docs/api/openapi.yaml`.

**Where to see.**

| Location | What you see |
|---|---|
| **Web UI** | Overview sub-tab → **Pending items** card; the badge *Waiting for an Automaton* on a held member on the pipeline strip |
| **REST API** | `GET /api/autonomous/pending-items` → `policy`, `auto_resume`, `source`, `last_refresh`, `items[]`, `held[]` |
| **MCP** | `autonomous_pending_items` |
| **CLI** | `datawatch autonomous pending-items` |
| **Comm channel** | `autonomous pending-items` reply |
| **Audit log** | `create`, `attach` and `refresh` entries on `pending_item` |

---

## Child inheritance (a child Automaton starts from its parent)

A child Automaton (one a running Automaton spawns for a task, a fix Automaton filed from a scan, or a defect filed with a parent) starts from its parent's setup instead of from nothing. The full how-to is [howto/automaton-child-inheritance.md](howto/automaton-child-inheritance.md).

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.child_inherit` | Whether a child inherits from its parent at creation | `true` (an unset key reads `true`) | `true`, `false` (any other value is refused with 400 on `PUT /api/config`) |

**What is inherited**, each only where the creation gave no value of its own: the project link and the project's repository directory (never a worktree path), the parent's Automation (the child joins it right after the parent, through the normal insert, so held inserts and `agent_insert_policy` apply), backend and model as a pair, verification backend and model, tags, and priority. A Sonnet or Haiku parent never gives a child an Opus or Fable model; the pair is clamped to the parent's entry.

**What is recorded.** One `child_inherit` decision on the child names the parent, what was inherited, what was clamped and what was skipped. It is written once per child; a second pass changes nothing. Inheritance never fails a creation.

**Turning it off.** `datawatch config set autonomous.automation.child_inherit false`, `PUT /api/config`, or comm `configure autonomous.automation.child_inherit=false`. `false` copies nothing and records nothing. The key is read when each child is created, so a change applies to the next child with no restart and does not touch existing children.

---

## Merged-member policy (a member Automaton cancelled after its work shipped)

When a member Automaton of an Automation ends cancelled, the Automation has no `on_complete` edge to follow and becomes `blocked`. That is right when the member's work never landed and wrong when it did: the member's branch (`automaton/<id>`) is already merged into the project's default branch and only the Automaton was cancelled afterwards. The merged-member policy decides what the Automation does in that case. When a member ends cancelled or completed, the coordinator asks read-only git whether the member's branch is merged on the default branch, and if it is, `autonomous.automation.merged_member_policy` chooses the outcome. A branch that is not merged, has no commits ahead of the default branch, or whose state git cannot read always keeps the blocked outcome, whatever the policy. The check never merges, deletes, pushes or checks out a branch.

**The three values.**

| Value | What it does |
|---|---|
| `completed` (default) | The member counts as completed and the Automation follows its `on_complete` edge. One info alert, "Automaton advanced on a merged member", names the Automaton, the member, the branch and the proving commit |
| `manual` | The Automation stays blocked, as before, and the block reason carries the merge proof so the operator can resume it or skip the member |
| `block` | Exactly the behaviour before the key existed: the Automation stays blocked and no git runs |

| Key | Meaning | Default | Allowed |
|---|---|---|---|
| `autonomous.automation.merged_member_policy` | What an Automation does when a cancelled member's work is already merged | `completed` | `completed`, `manual`, `block` (an empty string or any other word is refused on every write surface; an absent key reads as `completed`) |

Set it with `datawatch config set autonomous.automation.merged_member_policy manual`, `PUT /api/config` with the key, comm `configure autonomous.automation.merged_member_policy=manual`, the MCP tool `autonomous_config_set` (`automation_merged_member_policy`), or the PWA field **Automaton merged-member policy** under Settings, General, Automate. The key is read live; a change applies to the next member that ends, with no restart. The proof needs `worktree_base_repo` to be set: without it nothing can be proved and every cancelled member keeps the blocked outcome.

**The project's own default branch.** The proof does not assume `main`. It resolves the default branch per project from git: the symbolic ref of the base repository's remote `HEAD` (`refs/remotes/origin/HEAD`), and, if that gives no answer, the branch currently checked out in the base repository. A slash-named default branch such as `release/1.0` is kept whole. If neither answers, the state is unknown and the Automation stays blocked. The comparison itself is the one the merge-pending check uses (patch match through `git cherry` plus a commit-subject check), and the proving commit is the branch tip when the tip is on the default branch, otherwise the default-branch commit that carries the same patch as the tip.

**What is recorded.** Each time the proof took part in a member's end, the Automation's decision log gets one `merged_member` entry and the audit trail gets one `automation_merged_member` entry. Both carry the member, the branch, the default branch, the proving commit, the policy and the outcome: `advanced` (the Automation moved on) or `blocked` (it stayed for the operator).

**Reopening a member.** Running a cancelled, blocked or failed member again while the Automation is blocked on it, whatever the reason, resumes the Automation: the member goes back to `running`, the Automation back to `active`, and a `reopened` decision is recorded. On a fork, an ended branch member is also followed while the branch's join still waits, and a join blocked by its branches waits for it again. If the Automation is blocked for another cause while the join waits (a budget block, for example), the member is followed and the Automation stays blocked until it is resumed. A reopened member never revives an Automation that is cancelled, completed or paused. See [automation-merged-member.md](howto/automation-merged-member.md), section 6.

**Surfaces.**

| Surface | Merged-member decisions |
|---|---|
| REST | `GET /api/automations/merged-members` (every Automation), `GET /api/automations/{id}/merged-members` (one) |
| MCP | `automation_merged_members` (optional `id`) |
| CLI | `datawatch autonomous merged-members [automation-id] [--json]` |
| Comm channel | `autonomous merged-members [automation-id]` (newest first, at most ten lines) |
| PWA | **Automaton merged-member decisions** block on the Automation detail view, and a one-line entry in its decision log |
| Mobile/wear | The same REST contract |

The reads are GET-only (any other method is 405), answer 503 while Automata are disabled, and need the autonomous read capability when called by a federated peer. The full field documentation is in `docs/api/autonomous.md` (section *Merged-member decisions*), the walk-through is in `docs/howto/automation-merged-member.md`, and the decision as a diagram is in `docs/flow/automation-merged-member-flow.md`.

**What the merged-member policy never does.** It never merges a branch, deletes a branch, removes a worktree, pushes, resets or checks anything out: every git command it issues is a read. It never changes the outcome for a branch that is not proved merged. It never runs git at all under `block`.

---

## Automata progress dashboard

A read-only view of how far the Automata have got and roughly when the rest
will be done: counts by kind (feature, bug, other), throughput and worker
utilization per **active** day, lead time, the work left split into **known**
(Automata that exist) and **estimated** (backlog rows not filed yet, Automata
with no tasks yet), and a completion range in active days with the method behind
each figure. Stretches with no activity are left out of every rate and listed,
never hidden. Lead time is shown but never feeds an estimate. Anything that
could not be measured reads *not measured*, not zero. Operator guide:
[howto/automata-progress.md](howto/automata-progress.md).

**Inputs.** The Automata store; the backlog table (`autonomous.progress.backlog_path`,
default `docs/plans/README.md`), where `{kind=feature|bug|other}` and
`{phases=N}` in an item cell set a row's kind and how many Automata it becomes;
and, optionally, `operator-wait-windows.tsv` in the same folder as the backlog
file (tab separated: start, end, kind, reason) for stretches to leave out. A
missing backlog or waits file is not an error.

**Data written.** `progress-snapshots.jsonl` in the Automata data directory, one
snapshot a day (UTC) plus one each time an Automaton completes, pruned after
`autonomous.progress.snapshot_retention_days`. Back it up with the other
Automata files if you want the trend history kept.

**The five access methods.**

| Task | YAML | CLI | Web UI | REST | Chat |
|---|---|---|---|---|---|
| Read the numbers | n/a | `datawatch autonomous progress [--automation ID] [--tag ID] [--since DATE] [--until DATE] [--json]` | Automata tab, *Progress* card | `GET /api/autonomous/progress` | `progress [automation=ID] [tag=ID] [since=DATE] [until=DATE]` |
| Read the trend | n/a | `datawatch autonomous progress-trend [--days N] [--json]` | Trend section of the card | `GET /api/autonomous/progress/trend?days=N` | `progress trend [days]` |
| Set an Automaton kind | n/a | `datawatch autonomous prd-set-kind ID KIND`, `prd-create --kind KIND` | Automaton settings, *Kind* | `POST /api/autonomous/prds/{id}/set_kind` | `autonomous set-kind ID KIND` |
| Change a setting | `autonomous.progress.*` | `datawatch config set autonomous.progress.lanes 5` | Settings, General, Autonomous | `PUT /api/config` | `configure autonomous.progress.lanes=5` |

MCP agents use `autonomous_progress`, `autonomous_progress_trend` (both
read-only), `autonomous_prd_set_kind`, and `config_set`. All surfaces return or
print the same object. The settings keys and their defaults are in the table
under *Progress engine settings* in the backup section above and in
`docs/config-reference.yaml`.

**Where to see it.**

| Where | What |
|---|---|
| Web UI, Automata tab | The *Progress* card; shows the last good data with a stale notice when a refresh fails. |
| CLI and chat | The status table as text. |
| REST and MCP | The JSON object, for dashboards and scripts. |
| Android and iOS | Not yet. |

---

## Operator questions

A channel for the operator's own decisions that the Automata and the rest of the
system should be able to point at: one operator question is one decision,
recorded when it is raised and kept until it is answered or withdrawn — there
is no deadline. Raising never blocks the asker. An answer is **immutable**: a
changed mind is a new answer that supersedes the old one, and both stay in the
log. The answer quote is stored exactly as received, with its SHA-256
recorded alongside, so a decision can always be shown back word-for-word with
proof of the bytes. API reference: [api/autonomous](api/autonomous.md#operator-question-channel).

**Enabled by config.** Off by default behind `autonomous.questions.enabled`.
All six endpoints answer `503` naming the switch while it is off; the switch
is read live on every request, so `PUT /api/config` turns the channel on or
off without a restart. While the switch is off, none of the notification
routes below fire at all — no WebSocket message, no messaging line, no
alert, no event, no session line.

**Notifications (step 2 of the channel).** Once the switch is on, three
optional toggles decide what the operator hears (all three default on when
the key is absent — the keys are `autonomous.questions.notify_messaging`,
`autonomous.questions.notify_alert` and `autonomous.questions.return_path`,
all readable/writable through the same config routes as the switch):

| Toggle | Default | When it fires | What lands |
|---|---|---|---|
| `notify_messaging` | on | every raise | one line in each active messaging group (the `[hostname] question <id> — <label>`, a `(high priority)` marker, the text, the numbered options, and the REST + PWA answer routes); a missing comm backend is a silent no-op |
| `notify_alert` | on | every raise **with `priority: high`** | one warning-level alert in `GET /api/alerts`, titled `Operator question raised (high priority): <id> — <label>`; normal-priority raises never alert |
| `return_path` | on | an answer on a question raised with `return_path: true` (and a `session_id`) | exactly one `DATAWATCH_ANSWER: {…}` line delivered into that session through its input path — the JSON carries the question id, answer id, chosen option, the verbatim quote (JSON-escaped, never multi-line), actor, timestamp. The payload is exactly these six fields — `question_id`, `answer_id`, `chosen_option`, `quote`, `actor`, `at` — and the line is fired exactly once per answer (a superseding answer fires its own). |

The WebSocket `question_raised` message to connected PWA/hub clients needs
no toggle — it rides the always-on hub once the raise is stored. The
**default return path is always the events-plus-polling path**: the
`question_raised` message, the lifecycle events `question.answered` and
`question.withdrawn` (in the closed kinds set, so a lifecycle subscription
with `filter.kinds` may name them — exactly-once delivery, re-fired at
startup for any recorded-but-never-delivered event), and polling
`GET /api/questions/{id}`, which answers `answer_count`,
`current_answer_id` and the standing answer's summary (verbatim
quote, actor, surface) in one read. The session line above is an
**opt-in per question** on top of that, not the default: a question raised
without `return_path: true` (or a daemon with no router wired for the line)
never gets it, and a lost delivery is one daemon warning, never a retry.
How-to: [howto/operator-questions-notifications](howto/operator-questions-notifications.md).
**Answering (this step):** open the queue, pick an option or type your words, and read the record back — from every surface: [howto/operator-questions-answering](howto/operator-questions-answering.md).

**Body caps.** Raising: 64 KiB. Answer: 64 KiB plus a 16 KiB quote cap.

**Secrets.** An answer whose text looks like a secret is refused `422`, is
never stored, and the response never echoes any part of the submitted text —
`error` is the fixed phrase `matched: secret pattern` (not the name of the
specific rule that matched) and `suggestion` names the two safe routes (the
datawatch secrets store via `${secret:name}`, or the filesystem). The matched
rule's name goes into the `question_answer_refused` audit entry instead — and
the submitted text goes nowhere (not the response, not the audit log, not any
session log). Well-formed `${secret:name}` references pass the scan.

**Six endpoints, four verbs + one switch.**

| Endpoint | What it does |
|---|---|
| `POST /api/questions` | Raise a question: `text`, 2 to 20 options with unique ids, a `default` (an option or `hold`), a `context` (`none`, `prd`, `task`, `proposal`, `registry_row`) with its matching link; `asker_kind` defaults to `operator` |
| `GET /api/questions` | List newest first: `?state=`, `?context=`, `?asker=` (exact on `asked_by`), `?text=` (case-insensitive substring over question text, option labels and tradeoffs, and answer quotes), `?limit=` (default 100, capped 1000) |
| `GET /api/questions/{id}` | One question (state, `priority`, `return_path` on the record) + `answer_count` + `current_answer_id` + the standing answer's summary (`answer`, or `null` while it has no answer) — the asker's polling read |
| `POST /api/questions/{id}/answer` | Record an answer: `chosen_option_id` and/or a non-blank `quote`; `supersedes` for a changed mind; `surface` (`pwa`/`android`/`ios`/`cli`/`rest`/`mcp`/`comm:<channel>`), `source_message_id`, `actor` |
| `POST /api/questions/{id}/withdraw` | Withdraw an open question (`reason`, `actor`); `409` when it has already moved on |
| `GET /api/questions/{id}/answers` | The full answer log, oldest first, each answer with its derived superseded flags, plus `current_answer_id` |

**The access methods.**

| Task | YAML | REST | MCP | CLI / comm | PWA / Android / iOS |
|---|---|---|---|---|---|
| Toggle the channel | `autonomous.questions.enabled` | `PUT /api/config` | `config_set` (the generic config tool — wired; round-trip pinned in `internal/mcp/questions_config_surface_test.go`) | `datawatch config set autonomous.questions.enabled true\|false` (wired; round-trip pinned in `cmd/datawatch/questions_config_surface_test.go`); comm `configure autonomous.questions.enabled=true` (wired — the key is in the comm `configure` key set) | Settings → General toggle, labeled in all five locales (`settings_automata_questions_enabled`), round-trip covered by `internal/server/questions_settings_locale_test.go` |
| Raise | n/a | `POST /api/questions` | `question_raise` (registered) | `datawatch question raise --text … --option id=label …` (no comm raise verb yet) | the Automation tab's queue card lists open questions; the raise form is not in the PWA or the companion apps yet |
| List / read | n/a | `GET /api/questions`, `GET /api/questions/{id}` | `question_list`, `question_get` | `datawatch question list …`, `datawatch question show <id>`; comm `question list`, `question show <id>` | the Automation tab's queue card, with search |
| Answer | n/a | `POST /api/questions/{id}/answer` | `question_answer` | `datawatch question answer <id> --option <id> [--text "…"]`; comm `question answer <id> <N\|option id> [quote…]` (and the bare-reply rule when exactly one question is open) | **Answer** on a row — pick an option or type the quote — in the Automation tab's queue card |
| Withdraw | n/a | `POST /api/questions/{id}/withdraw` | `question_withdraw` | `datawatch question withdraw <id> --reason …` (no comm withdraw verb yet) | not in the PWA or the companion apps yet — CLI / MCP / REST |
| Answer log | n/a | `GET /api/questions/{id}/answers` | `question_get` (the standing answer's summary); the full log is the REST route | `datawatch question show <id>` (the standing answer); the full log is the REST route | the queue card's **History** — full log with the **Current** / **Superseded** markers |

Parity, per AGENT.md's rule, per cell above: the switch, the six REST routes and
the PWA queue card (Automation tab: queue search, answer sheet, history with the
answer log) are wired; the MCP question tools (`question_raise`, `question_list`,
`question_get`, `question_answer`, `question_withdraw` — mappings in
[api-mcp-mapping](api-mcp-mapping.md#operator-questions)) and the CLI / comm
verbs (`datawatch question …`; comm `question list` / `show` / `answer` + the
bare-reply rule) are wired too. The companion apps (Android / iOS) still owe the
queue view (list, raise, answer) — tracked in
[parity-status](parity-status.md) ([datawatch-app#283](https://github.com/dmz006/datawatch-app/issues/283)).

**Answering by surface** — the queue, the options, your words, and the record:

| Surface | How you answer |
|---|---|
| **PWA** | Automation tab → *Operator questions* card → **Answer** on a row — pick an option or type your words in the quote field → submit; **History** for the answer log (the earlier answers stay, marked *Superseded by …*) |
| **CLI** | `datawatch question answer <id> --option <id> [--text "…"]`; `datawatch question withdraw <id> --reason …` removes an open question |
| **MCP** | `question_answer` — `chosen_option_id` (or `null`) and/or `quote`; `question_withdraw` while it is still open |
| **Comm channel** | `question answer <id> <option number or id> [quote…]`; with exactly one open question a bare reply also works (first word the option number, or the whole message an exact option label) |
| **REST API** | `POST /api/questions/{id}/answer` with `{"chosen_option_id": "proceed", "quote": "…"}` |

**Access control (federation).** Reads need the autonomous read capability
(`autonomous:read`); raising, answering and withdrawing need the autonomous
write capability (`autonomous:write`). A federated peer without the
capability gets `403`; the capability rows are `fedCap` in the peer definition.

**Storage.** One append-only JSON-lines file per host, `questions.jsonl` under
the data directory (questions, answers and withdrawals as separate lines). It
never loses or rewrites a line — superseded answers are derived on read from
the log, not deleted. Back it up with the rest of the data directory.

**Audit.** Every mutation is an audit event, all keyed on the question id and
kept forever: `question_raised`; `question_answered` (the quote verbatim,
with its SHA-256); `answer_superseded` (a later answer replaced an earlier
one — both quotes kept verbatim); `question_withdrawn`; `question_expired`
(a reserved state for external question sources that have deadlines — this
channel has none, so it never fires here); and `question_answer_refused`
(a secret refusal — the name of the matched rule only, never any part of the
answer text). A crash or restart is recovered by replaying the append-only
JSONL store, which is the store's own mechanism, not a separate audit entry.
See the audit section of the API reference above.

**Where to see it.**

| Where | What |
|---|---|
| REST | The six endpoints above — every state, the whole answer log, the same JSON for every caller. |
| Config | The one switch (`autonomous.questions.enabled`), via YAML, `PUT /api/config`, MCP `config_set` (round-trip pinned in `internal/mcp/questions_config_surface_test.go`), `datawatch config set` (round-trip pinned in `cmd/datawatch/questions_config_surface_test.go`), comm `configure`, or the PWA Settings → General toggle (all five locales). |
| MCP / CLI / comm | The switch and the verbs both work there: MCP `config_set` plus the `question_*` tools, `datawatch question list \| show \| answer \| withdraw \| raise` and `datawatch config set`, and comm `question list / show / answer` (plus the bare-reply rule) and `configure` — all on the same object. |
| Android and iOS | Not yet — the queue view (list, raise, answer) is not built in the companion apps yet. Tracked in [parity-status](parity-status.md) and [datawatch-app#283](https://github.com/dmz006/datawatch-app/issues/283). |

**Monitoring (B7), n/a per item, with reasons.** This step's parity line is
config + REST only (step 1 of the plan), so there is no channel `SystemStats`
field, no `GET /api/<subsystem>/stats` endpoint for it, no channel stats MCP
tool, no Monitor card, and no comm stats command. In the meantime, every
mutation lands in the audit log under its question CEF action
(`question_raised`, `question_answered`, `answer_superseded`,
`question_withdrawn`, `question_answer_refused`), and queue and state counts
are queryable through `GET /api/questions` with its `state`, `context`,
`asker` and `limit` filters. The queue view and the surface verbs shipped
with this channel (see the answering how-to above); what is deferred here is
the channel's own statistics wiring, and that is the reason recorded for
deferring monitoring.

---

## Decision gate

A task whose spec names an [operator decision](howto/automaton-operator-decisions.md) id (`q-` followed by at least 20 lowercase hex characters) does not start until that decision is answered. The gate is the check that does this. It reads the question store, so it only sees decisions raised through the [operator question channel](#operator-questions): keep `autonomous.questions.enabled` on whenever the gate is on. How-to for operators: [howto/automaton-operator-decisions.md](howto/automaton-operator-decisions.md). API reference: [api/autonomous](api/autonomous.md#operator-decisions-get-apiautonomousdecisions).

**Holds.** Before a pending or queued task starts, the gate checks each decision id the spec names. An answered decision passes. An open one holds the task. A withdrawn or expired one holds it too, since it has no answer, and so does an id the store does not know. A held task has the status `waiting_decision` and a `wait_reason` sentence naming the decision (for an open one, with the first 160 characters of the question). It has not started and is not counted as a failure or a retry. Tasks that depend on it wait behind it, and the Automaton stays running while it waits. An answer wakes the Automaton at once; a 30-second re-check covers a withdrawal, a cancelled task and an answer that lands between the check and the wait. When every decision the spec names is answered the task goes back to `pending` by itself and `wait_reason` clears. Turning the gate off, or setting the mode to `shadow`, also sends a held task back to `pending` on the next check. A task whose spec names no decision is never affected, and the separate text `HOLD` line rule is untouched.

**Shadow mode.** The gate ships in `shadow`: it works out which tasks it would hold and holds none. For each such task it adds one `decision_gate_shadow` entry to the Automaton's decision log (note: `would hold: <reason> (task <id>)`), once per task and reason, however many times it checks. Shadow mode raises no alert and changes no task status. Read the entries on `GET /api/autonomous/prds/{id}` (the `decisions` array) or on the Decisions tab of the Automaton, and switch the mode to `on` when they match what you expect. Going back to `shadow` is the way to stop all holds without turning the gate off.

**The alert.** When a task first enters the hold (mode `on` only) the daemon raises one warning alert titled `Automaton task waiting for a decision`. The body names the Automaton (id and title), the task (id and title), the reason, and says the task starts by itself once the decision is answered. It goes through the same alert sink as the other Automaton alerts, so it reaches the alert list, connected clients and the configured routes. It is raised when the task enters the hold, not on each later check and not when the reason text changes while the task stays held; a task released and held again raises it again. Nothing is raised when no alert sink is wired.

**Config.** Two keys under `autonomous.questions`, read at the moment a task is about to start, so a change needs no restart:

| Key | Default | Allowed |
|---|---|---|
| `autonomous.questions.decision_gate` | on when absent | `true` or `false` |
| `autonomous.questions.decision_gate_mode` | `shadow` when empty | `shadow` or `on`; anything else is refused with 400 and nothing changes |

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `questions:` → `decision_gate` and `decision_gate_mode` |
| **CLI** | `datawatch config set autonomous.questions.decision_gate_mode on`; `datawatch config set autonomous.questions.decision_gate false` |
| **Web UI** | Settings → **Autonomous Automata planning** → *Hold a task on an unanswered decision it names* and *Decision gate mode* |
| **REST API** | `PUT /api/config` with `{"autonomous.questions.decision_gate_mode": "on"}` or `{"autonomous.questions.decision_gate": false}` |
| **Comm channel** | `configure autonomous.questions.decision_gate_mode=on` |
| **MCP** | `config_set` with the key and value |

**Where to see it.**

| Location | What you see |
|----------|-------------|
| **Web UI** | the Decisions card on the Automaton detail; *Waiting for a decision* and the reason under a held task; the alert |
| **REST API** | `GET /api/autonomous/decisions`; `status` and `wait_reason` per task on `GET /api/autonomous/prds/{id}`; `decision_gate_shadow` entries in its `decisions` log |
| **MCP** | `autonomous_decisions` |
| **CLI** | `datawatch autonomous decisions [automaton-id] [--state ...] [--limit N] [--json]` |
| **Comm channel** | `autonomous decisions [automaton-id]` |

**Access control.** The read needs the autonomous read capability when called by a federated peer. The gate and the config keys are local to the daemon that runs the Automaton.

**Monitoring: n/a, with reasons.** The gate adds no subsystem with a state of its own to gauge: a held task is visible as a task status, the shadow record is on the decision log and the one alert covers the first hold.

## Decision records

Operator how-to: [howto/automaton-decision-records.md](howto/automaton-decision-records.md). The settings live under `autonomous.decisions.*` and are read when they are used, so a change needs no restart. The defaults are safe: records are on, the folder watch is off (`folder` empty), clarity checks warn, and the document status line rewrite only reports.

**The folder.** `autonomous.decisions.folder` names a directory of decision files. Only the daemon reads it: give it read access for the daemon's user and nothing wider, and do not point it at a folder other tools write secrets into. The daemon never writes to the folder. It reads files up to 64 KB, at most 200 per scan, matching `folder_glob`, and a file it cannot use is skipped with a message on `GET /api/autonomous/decision-records`.

**Editing documents.** With `doc_status_mode` set to `on`, an answer edits a file under `doc_root` (the daemon's working directory when empty). Paths on a record must stay inside `doc_root`. The recommended path is to leave the mode on `report` until you have reviewed the changes it reports on a few answers, then switch to `on` and review each applied change with `git diff`.

**Follow-ups.** `follow_ups` is empty by default, so nothing runs after an answer. Each entry you add lets an operator start a template or open an Automaton by name.

## Worker questions

A worker session of an Automaton can ask the operator a design question by printing one line in its output: `DATAWATCH_QUESTION:` followed by a single line of JSON (`question`, `options`, `recommendation`, `default`, `blocked`, and optionally `label` and `risk`). The daemon stores it as an ordinary [operator question](#operator-questions) asked by `worker-<short session id>`, linked to the session and its task, and announces it like any other raise. A line with `"blocked": true` also parks the task on the question until it is decided. How-to: [howto/operator-questions-workers](howto/operator-questions-workers.md). API reference: [api/autonomous](api/autonomous.md#worker-questions).

**Two switches, both off by default.** The marker is acted on only while `autonomous.questions.enabled` and `autonomous.questions.worker_marker` are both `true`. Both are read live at each marker line, so a change needs no restart. With either off the line is ignored like other output.

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `questions:` → `worker_marker: true` |
| **CLI** | `datawatch config set autonomous.questions.worker_marker true` |
| **Web UI** | Settings → **Autonomous Automata planning** → *Let a worker raise a question with a marker in its output* |
| **REST API** | `PUT /api/config` with `{"autonomous.questions.worker_marker": true}` |
| **Comm channel** | `configure autonomous.questions.worker_marker=true` |
| **MCP** | `config_set` with key `autonomous.questions.worker_marker` and value `true` |

**What the daemon does with a marker line.**

| Line | Result |
|---|---|
| Valid | One question is stored (`source: "marker"`, `blocking` from `blocked`, `source_line_sha256` the hash of the line) and announced. The same line read again while its question is open raises nothing new. |
| Invalid (malformed, too long, a blank question, fewer than two options, a repeated option id, an unknown label or risk, a `default` or `recommendation` naming no option) | Nothing is stored or announced. The audit log gets `question_marker_refused` with the session id, a reason category and the SHA-256 of the line, never the line text. |
| Not a question (the marker in the middle of a sentence, or followed by a placeholder) | Dropped silently. |

**A blocked task.** While a blocking question is open, its task is waiting with the reason `await_decision: <question id>`: its capacity slot is returned, its project-tree lock is released unless the tree holds unpushed work, and no retry or failure is counted. The worker session keeps running. A question that is not blocking leaves the task running.

**How a task resumes.** Supervisor and coordinator ticks read `GET /api/questions` with `state` `open`, and `answered` or `withdrawn` for the resume pass, and **never read the terminal**. The coordinator tick reads the answered and withdrawn questions through the same question read, re-admits each parked task whose question was decided, re-claims the tree lock if the park released it, and sends the worker one `[automaton decision]` line carrying the decision (or saying the question was withdrawn and no default was applied). A task is resumed once per answer; a superseding answer becomes the new current answer without a second resume.

**Access methods for worker questions.**

| Surface | See the open questions | Answer |
|---|---|---|
| **REST API** | `GET /api/questions?state=open`; `GET /api/questions/{id}` | `POST /api/questions/{id}/answer` with `chosen_option_id` and/or `quote` |
| **MCP** | `question_list` with `state: open`; `question_get` | `question_answer` |
| **CLI** | `datawatch autonomous decisions --state open` (read only) | n/a: no CLI verb answers a question; use REST, MCP or the Web UI |
| **Comm channel** | `autonomous decisions` (read only, newest ten); the raise announcement names the id | n/a: no chat verb answers a question; use REST, MCP or the Web UI |
| **Web UI** | Automation view → *Operator questions* card; the task's waiting reason on the Automaton | **Answer** on the row. The Automaton's decision log shows the answer id on an answer entry as a link that opens the quote, the chosen option, the actor and the time |

**Not covered yet.** One-shot print-mode backends are not asked on their behalf: a run that prints its result and exits cannot be paused and then prompted with the decision, and this step adds no handling for it. A non-blocking question's answer is stored but not sent into the worker's session.

**Monitoring: n/a, with reasons.** The worker marker adds no subsystem with a state of its own to gauge. A raised question is on `GET /api/questions`, a parked task is visible as its waiting reason, and a refused line is an audit entry (`question_marker_refused`); there is no separate stats field, endpoint, tool, card or command for it.

**Watching it.** The marker has its own counters, since daemon start: lines raised as questions, repeats of a question still open, lines refused, tasks parked on a blocking question and tasks resumed. Read them from `GET /api/questions/stats` (MCP `question_stats`), from the *Worker Questions* card on the Monitor tab (shown once any counter is above zero), from the stats snapshot (`worker_questions_*`), or from the `datawatch_worker_questions_total{outcome=…}` Prometheus metric. A rising `refused` count means workers are printing marker lines that fail their checks; each refusal is in the audit log as `question_marker_refused` with the session, the reason category and a hash of the line, never the text.

## Held-state questions (`autonomous.questions.held_mode`)

The daemon raises its own [operator question](#operator-questions) when an Automaton sits in a held state waiting on a decision the daemon will not make: `blocked`, `review_held` (failure-escalation review hold), `revision_requested`, `awaiting_decision` or `pending_insert`. Every question carries the state's real actions as options (resume, retry, retry stronger, change spec, cancel, approve-insert / reject-insert) plus the **hold** option, which is always the default, and a fixed-table recommendation (keyed on the state and the failure category — never a model). The question is blocking, asked by the daemon, and its answer is routed into the existing action paths: the failure-escalation review resolution, the approve / resume paths, and the operator-only pending insert approval.

**Three modes, shadow by default.** `autonomous.questions.held_mode` is `off` (no detection, no writes), `shadow` (the pass computes each held Automaton and records one append-only note per (item, state) on the Automaton's record — no question is raised) or `on` (one question per held (item, state), deduped by a stable key that survives a restart). It lives under the operator-question switch: with `autonomous.questions.enabled` off the pass raises nothing and the report answers 503, naming the switch. Reading the report works either way; every entry carries the question's own text (what is being asked), and shadow is what you should run first, so the would-be questions — each with its own text and its recommendation — are logged next to what the Automaton actually did, and only then switch to `on`.

**Second key: `autonomous.questions.held_states`.** The held state ids the pass covers, in the list order `blocked, review_held, revision_requested, awaiting_decision, pending_insert`. Absent (no list) means all five; an explicit empty list means none; an unknown id is refused on write.

**What happens around a question.** An open question is auto-withdrawn by the daemon when the held state clears, with the cleared state named in the reason. An answer that names a state the item already left is refused, recorded once as a `stale` decision entry with the full answer, and closes the question; nothing runs. Free-text answers (no option) are recorded and treated as hold. Every answer lands exactly once — a decision entry on the Automaton with the quoted words, actor, surface, chosen option and result (`applied`, `recorded`, `refused` or `stale`) — so an answered question applied once is not re-applied if read again.

**Config surfaces.**

| Method | How |
|--------|-----|
| **YAML** | `~/.datawatch/config.yaml` → `autonomous:` → `questions:` → `held_mode: shadow`, `held_states: [...]` |
| **CLI** | `datawatch config set autonomous.questions.held_mode on`; report: `datawatch question held [--prd <id>] [--state <held state id>] [--json]` |
| **Web UI** | Settings → Autonomous Automata planning (held-question mode + held states, next to the operator-question rows); the *Held-question* card on the Automation view (Inbox sub-tab) shows the mode badge, the open held entries with the question's own text, their recommendations and defaults, a link that opens the Automaton detail, and, in shadow, the would-be holds |
| **REST API** | `PUT /api/config` with `{"autonomous.questions.held_mode": "on"}`; report `GET /api/autonomous/held-questions[?prd_id=<id>&state=<held state id>]` (read-only, 405 on non-GET) |
| **Comm channel** | `configure autonomous.questions.held_mode=on`; `question held [prd <id> \| state <held state id>]` (read-only); answer with `question answer <id> <option> [quote…]` |
| **MCP** | `config_set` with keys `autonomous.questions.held_mode` / `.held_states`; report `autonomous_held_questions` (optional `prd_id`, `state`); answer with `question_answer` |

How-to: [howto/automaton-held-state-questions](howto/automaton-held-state-questions.md). Definition: [datawatch-definitions](datawatch-definitions.md) (*Held-state question*).

## Terminal Performance

### xterm.js load time

The terminal loads session content in ~30-80ms:

- **TailOutput** reads only the last 64KB of the log file (not the entire file)
- **Initial pane_capture** sent synchronously on WebSocket subscribe
- **Pending capture buffer** catches captures that arrive before terminal initializes

### Output batching

Real-time output lines are batched per session at 100ms intervals before broadcasting via WebSocket. This reduces message count from 300+ to ~2-5 per batch, preventing send channel saturation.

### Live-update delivery

The PWA draws each `pane_capture` frame at most every 33 ms. A frame that arrives inside that window is held and drawn by a 40 ms trailing timer, so the newest frame always reaches the terminal (the daemon only resends a pane when it changes, so a dropped frame would otherwise leave the view stale).

- While the terminal is scrolled up, the newest frame is held instead of drawn and a **Jump to live** button appears. Clicking it, typing, sending input, or scrolling back to the bottom scrolls to the end and draws the held frame.
- If an open session view receives no `pane_capture` frame for 30 s, the 20 s WebSocket watchdog tick re-sends `subscribe` so the daemon sends a fresh frame.
- Regression story: `TS-798` (`feature:terminal-live-update`) in `docs/testing/v9.0.0/cookbook.md`.

### Crash resilience

- `pane_capture` writes wrapped in try/catch with auto-recovery
- ResizeObserver cleaned up on terminal dispose (prevents memory leak)
- Frame rate capped at ~30fps to prevent xterm.js buffer overload

## Managing Automata lifecycle event subscriptions (Unreleased — Phases 3–4 of [plans/2026-10-13-prd-lifecycle-events.md](plans/2026-10-13-prd-lifecycle-events.md))

**Operator workflow: no config, no restart.** Subscriptions are *data*, not config: create them from any surface, change them at any time, and the daemon's subscription engine re-attaches to the store immediately (`OnChanged`) — there is nothing to restart and nothing to restart-safe. The same is true of the *notify set* (below): changing which event kinds notify is data on the Automaton and its profile, not config. The only lifecycle-related *config* is `autonomous.notify.default_events` (the global set, below — changed once, applies at daemon start) and `autonomous.notify.pending_events_max` (the per-queue size of the pending-events queue, below).

### Default change: which kinds notify now (and how to turn it off)

This release lands the **notify set**: three tiers, an Automaton's own `notify_events` list, its guardrail profile's `notify_events` list, and finally the global `autonomous.notify.default_events`. The first non-empty tier decides the kinds; a subscription's filter can only narrow that set, never widen it. Two behaviour changes:

1. **The global default is now the five-kind baseline** — `prd.needs_review`, `prd.blocked`, `prd.failed`, `prd.completed`, `prd.cancelled` — instead of an empty set. Automata and profiles without their own list will now notify on those five kinds (where before nothing fired from the global tier).
2. **Opt-in kinds are gated** — `task.session_started` / `task.session_cleared` / `scope_warning` / `guardrail_warn`, the supervisor kinds `automaton.stuck_running` / `automaton.merge_ready` / `automaton.tasks_done_or_cancelled` / `task.capacity_wait_too_long` / `burn_guard.rung_changed` / `judge.verdict_block` / `judge.verdict_warn` / `judge.verdict_pass` / `task.final_gate_failed` (and every task-level kind) fire only when the Automaton's resolved set includes them. A subscription on `task.session_started` for an Automaton that was not given that kind does nothing until the kind is added. `burn_guard.rung_changed` has no Automaton, so only the global tier can allow it.

### Supervisor events: what emits them and what they cost

The supervisor kinds ride on passes the daemon already runs, so enabling them adds no polling: the stuck-running watchdog (the orphan-sweep tick) records `automaton.stuck_running` and `automaton.tasks_done_or_cancelled`, the merge-pending pass records `automaton.merge_ready`, the same tick sweeps capacity waits for `task.capacity_wait_too_long`, the burn guard's tick reports `burn_guard.rung_changed`, and the judge verdict and final-gate paths emit `judge.verdict_*` and `task.final_gate_failed` after their own save. The condition kinds are edge-triggered (once per episode, re-armed when the condition clears), so a stuck Automaton produces one event, not one per sweep. Nothing here changes behaviour: a stuck Automaton is still re-fired and then blocked by the watchdog as before, a blocking verdict still blocks, a failed gate still fails; the events only add delivery.

One setting feeds them: the capacity-wait threshold is half of `autonomous.capacity_wait_timeout_seconds` (default 4 h, so the event fires after 2 h of waiting); lowering the timeout lowers the threshold with it. The condition and capacity state lives in memory, so after a daemon restart a condition that still holds fires once more on the first pass that sees it.

The kinds come from one in-daemon registry with a description and group per kind; a plugin may register its own kinds and sink types at start-up (reference: [api/autonomous.md](api/autonomous.md#lifecycle-event-kinds)). The registry is listed by REST `GET /api/autonomous/event-kinds`, the MCP tool `autonomous_event_kinds`, the CLI `datawatch autonomous event-kinds [--group G] [--json]` and the comm verb `autonomous event-kinds [group=<g>]`. The web subscription form loads its kind checkboxes from the same route and falls back to its built-in list if the call fails; the Automaton notify-event pickers still carry a built-in copy, so a kind a plugin registers shows in the subscription form but not in those pickers.

**Previewing a filter.** `POST /api/autonomous/subscriptions/preview` (autonomous read capability; stores nothing) counts what a filter would have matched in the last 24 hours. Its `kinds` are the Events log's own kinds (`watch`, `decision`, `retry`, `check`, `cleanup`, `alert`, `error`), counted from the Events log, or any lifecycle kind `GET /api/autonomous/event-kinds` lists, counted from the lifecycle events this daemon has recorded since it started (the answer's `lifecycle_since` says when recording began). It does not apply the notify set, and `project` narrows the Events log kinds only. **Review before relying on it:** the lifecycle count covers only the time since the daemon started, so right after a restart a low count may mean a short history, not a quiet day.

**MCP resource subscriptions (off by default).** `mcp.resource_subscriptions` (restart to apply) lets an MCP client call `resources/subscribe` on `datawatch://events/lifecycle?kinds=…&level=…` and receive `notifications/resources/updated` per matching event. It is one more consumer of the same dispatcher a stored subscription uses: same filter, kinds and notify-set gate, nothing written to the subscription store, at most 32 per MCP session, and no change to existing delivery with the setting on or off. With it off the server does not advertise `subscribe` and refuses the call. Set it in the `mcp:` block, Settings → General → MCP Server, `PUT /api/config`, `datawatch config set mcp.resource_subscriptions true` or comm `configure`; reference: [mcp.md](mcp.md#resource-subscriptions).

**Turning it off — by scope:**

- **One Automaton (keep everything else).** Give it an explicit list that excludes the unwanted kinds — the list *replaces* the inherited one, it does not delete from it: `datawatch autonomous prd-set-notify-events <id> prd.blocked` (from now on only `prd.blocked` notifies for this Automaton). Note: at the Automaton tier and the profile tier, an empty list (or `inherit`) means *inherit the next tier*, not off — only the global tier can express "no kinds" (`default_events: []`).
- **One profile (every Automaton that uses it).** `datawatch guardrail profile update <id> --notify-events prd.blocked,prd.failed` (or `--notify-events inherit` to return the profile to the global tier).
- **The whole daemon.** Set the global tier to an explicit empty list — in `~/.datawatch/config.yaml` under `autonomous.notify`, `default_events: []`, or `PUT /api/config` with the JSON body `{"autonomous.notify.default_events": []}` (a JSON-array value; a comma-separated string value with nothing after the comma also clears, but the empty array is the explicit form). Unsetting the key restores the five-kind baseline.
- **One sink.** Delete the subscription (`datawatch autonomous unsubscribe <id>`), or filter it down to kinds the resolved set still allows — the filter is applied *after* the gate, so narrowing a subscription never restores a kind that is not in the resolved set.

Check where any Automaton stands with `datawatch autonomous prd-get <id>` — `notify_events` (its own list), `notify_events_effective` (the resolved kinds) and `notify_events_effective.source` (`automaton` | `profile` | `global`). `datawatch autonomous status` shows the global tier plus the per-Automaton overrides (capped at 100, first in ID order when there are more). Every change is audit-logged as `autonomous_notify_events_changed` with the old and new list.

Full walkthrough with examples for CLI, comm, MCP, REST and PWA: the how-to [howto/automaton-lifecycle-subscriptions.md](howto/automaton-lifecycle-subscriptions.md) (§ *Choosing which events notify*) and [howto/guardrail-library.md](howto/guardrail-library.md) (§ *Notify events on a profile*).

### What is where

- Storage: `<data_dir>/lifecycle_subscriptions.json` — secfile-encrypted at rest (same treatment as `channel_routing.json`), modeled on the discussion-subscription store. Back up with the data dir; re-apply after migration.
- Audit: create/update/test/delete are audit-logged. Per-event *delivery* is not audited (high-frequency, same convention as discussion `subscribe` deliveries) — the daemon log is the delivery ledger (`lifecycle-sub` lines).
- Engine: in-daemon, wired in `cmd/datawatch/main.go` (store → engine → REST/MCP/CLI/comm all hit the same store). REST returns **503** in a context where the engine is not wired (unit-test / stripped-down daemons).

### Managing — every surface

- **CLI** — `datawatch autonomous subscribe` (repeatable `--on <kind>`, `--level prd|task`, `--prd`, `--task`, `--sink`, `--target`, `--send`, `--one-shot[=false]`, `--coalesce`, `--expires <seconds>`) · `datawatch autonomous unsubscribe <id>` · `datawatch autonomous subscriptions [--owner <owner>]` · `datawatch autonomous subscription-update <id> …` (same flags as `subscribe`; replaces the configuration) · `datawatch autonomous subscription-test <id>` · `datawatch autonomous events --queue <name> [--since <cursor>] [--limit n] [--json]`.
- **MCP** — `autonomous_subscribe`, `autonomous_unsubscribe`, `autonomous_subscriptions`, `autonomous_subscription_update`, `autonomous_subscription_test`, `autonomous_events_pending`. The MCP server holds no state; it proxies the daemon's REST on loopback, so the daemon store remains the single source of truth across host restarts.
- **Comm channel** — `autonomous subscribe <kinds…> [prd=<id>] [task=<id>]`, `autonomous subscriptions`, `autonomous unsubscribe <id>`, `autonomous subscription-update <id> key=value…`, `autonomous subscription-test <id>`, `autonomous events [queue=<name>] [since=<cursor>]`. Owner-scoped: the calling channel is both the owner and the sink target; a channel can only ever see, change, test and remove *its own* records, and read only the queues its own subscriptions feed.
- **REST** — `GET/POST /api/autonomous/subscriptions` (optional `?owner=`), `PUT /api/autonomous/subscriptions/{id}` (replace the mutable fields → `200` + the record), `POST /api/autonomous/subscriptions/{id}/test` (→ `200 {"ok","sink","error"}`), `DELETE /api/autonomous/subscriptions/{id}`, `GET /api/autonomous/events?queue=<name>&since=<cursor>&limit=<n>`; auth `autonomous:read` (list, events) / `autonomous:write` (create, update, test, delete); `400` malformed/unknown kind (or a missing `queue` / non-numeric `since` / `limit` on events), `404` unknown id, `503` engine not wired.
- **PWA** — Automaton detail → **Subscriptions** tab: lists the subscriptions that apply to that Automaton (scoped to it, or unscoped and so firing for every Automaton) with **Add subscription**, **Edit**, **Test** and **Delete**. The tab loads on open and after each change and does not poll. It shows "Lifecycle subscriptions are disabled on this server." when the engine is not wired (`503`).

### Session-sink delivery order (what the operator should expect)

A one-shot is different: it is typed, never sent over the bridge, kept and retried until it is typed, and listed for review if its outcome is unknown. See [one-time messages to a session](howto/automaton-lifecycle-subscriptions.md#one-time-messages-to-a-session). For a repeating subscription it is bridge first, then typed text: if the target session has a channel bridge with a local port, the daemon POSTs the message to `http://127.0.0.1:<port>/send` (5 s timeout). On port 0, POST error, or no bridge, it types the text into the session via `SendInput` with source tag **`lifecycle-sub`** — visible in the session input history so you can distinguish daemon-typed text from operator-typed text. The `send_input` action (up to 4096 chars) applies only to session sinks.

### Semantics

- **One-shot** — removed only after *successful* delivery. A session one-shot keeps its message and retries (30 s, then up to every 5 minutes) until typed; a failed webhook or peer one-shot stays armed. The daemon never blocks on a dead target.
- **Expiry** — `expires_at` is enforced by the janitor; the record stops matching once the timestamp elapses.
- **Coalesce** — human-facing sink deliveries (comm/alert) are batched in quiet windows rather than one message per event.
- **Delivery** — each subscription has its own bounded in-memory queue (depth 256) and goroutine; emitting an event never blocks on a subscriber. A subscriber whose queue is full misses events of its own (per-subscriber dropped counter, at most one rate-limited log warning per subscriber per 10 seconds: `lifecycle subscriber <id> queue full: dropped <kind> …`); every other subscriber keeps receiving, and the emitting Automaton is unaffected.
- **Update** — `PUT` replaces filter, sink, action, `coalesce`, `one_shot` and `expires_at` wholesale: a field left out is cleared, so send the full desired configuration. The id and creation time are kept, and the engine re-attaches immediately.
- **Test-fire** — delivers one synthetic `prd.updated` event whose text starts with `[test] ` to just that subscription's sink, through the same sink wiring a real event uses. It never types the `send_input` action text, never consumes a one-shot and bypasses coalescing, so it is safe to run against a live rule. The reply is `{"ok":true,"sink":"<type>"}` or `{"ok":false,"sink":"<type>","error":"…"}` (for example `sink not available` when that delivery path is not wired in this daemon). Test-fire is audit-logged.

### Pending-events queue (`mcp_queue` sink) and polling

Clients that cannot receive pushes (a generic MCP host, a script) poll instead. Procedure:

1. Create a subscription with sink type `mcp_queue`; the sink target is the **queue name** (letters, digits and `. _ : -`, at most 64 characters). Several subscriptions may feed one queue.
2. Poll `autonomous_events_pending(queue, since_cursor?, limit?)` (or `GET /api/autonomous/events?queue=<name>&since=<cursor>`). The first call uses cursor `0`.
3. Process `events` (oldest first), then pass the returned `next_cursor` back as `since_cursor` on the next poll. Each call returns `{"events":[...],"next_cursor":<n>,"dropped":<bool>}`; `events` is always an array and `limit` defaults to 50, capped at 200.
4. If `dropped` is `true`, events you had not yet read were evicted because the queue was full — re-sync from the daemon's own state (for example `autonomous_prd_get`) rather than assuming a complete history.

Queue contents are **in memory only**: they are bounded per queue, cursors restart at 1 when the daemon restarts, and nothing in a queue survives a restart (the subscription itself does). Deleting the last subscription that feeds a queue also discards its retained events. Size the bound with `autonomous.notify.pending_events_max` (default `500`, values below 1 fall back to 500; read and set it with `datawatch config get|set` or `config_set`; applied at daemon start). The oldest events are evicted first.

### Verification & troubleshooting

- `datawatch autonomous subscriptions` (+ `--owner`) — the live list is the state of truth.
- Confirm an injection actually typed text: check the target session's input history for the `lifecycle-sub` source tag.
- `503` → engine not wired in that context (see above); unknown-kind rejection at creation ("not a known event kind") → use the full kind — e.g. **`prd.updated`**, *not* the `prd_updated` shorthand, which currently maps to `task.prd_updated` and is rejected at validation (known gap — see the design doc's Phase 3 notes).
- A `webhook` or `peer` subscription is refused while its switch is off. Both switches ship off; see [Outbound webhook sink and peer forwarding](#outbound-webhook-sink-and-peer-forwarding-ships-disabled).
- A test-fire that reports `ok:false` names the cause in `error`; check the sink's own prerequisites (a comm router configured, the target session exists, topic publishing wired).
- A poll that always returns no events: confirm a subscription with sink type `mcp_queue` and the *same queue name* exists (`datawatch autonomous subscriptions`), and that you are not passing a `since` cursor from before a daemon restart (cursors restart at 1).
- A `lifecycle subscriber <id> queue full: dropped <kind>` line in the daemon log: one subscriber's queue was full while it was busy — only *that* subscription missed events (and its own dropped counter carries the total) while everything else kept receiving. One such line is a transient slow sink; a steady stream against the same id means that sink is permanently slower than the event rate (the 256-deep queue and the 10-second warning cadence are fixed, not settings — speed up or re-target that sink).

**Checklist record:** `docs/config-reference.yaml` — `autonomous.notify.pending_events_max` documented; localization — the Subscriptions tab strings are in all five locale bundles; version — Unreleased (final number set at merge); Mobile-Parity — app-side UI tracked in [plans/2026-10-21-datawatch-app-lifecycle-subscriptions-note.md](plans/2026-10-21-datawatch-app-lifecycle-subscriptions-note.md);
 full checklist outcome recorded in the design doc's Phase 3 and Phase 4 bullets.


### Built-in lifecycle sinks (what delivers an event, and where)

Two groups of built-in sinks receive Automaton lifecycle events. Both sit behind the same gate: an event is delivered only when its kind is in the Automaton's resolved notify set (the Automaton's own `notify_events`, else its guardrail profile's, else `autonomous.notify.default_events`; the shipped global default is the five-kind baseline). A subscription's filter can only narrow that set. A test-fire event is never gated.

**The daemon's own sinks (always installed, no subscription needed).** At start-up the daemon subscribes one handler to every notify kind (`InstallLifecycleSinks`, `internal/autonomous/lifecycle_sinks.go`, wired in `cmd/datawatch/main.go`). Per matched event:

| Sink | What it does | Where it shows |
|---|---|---|
| Comm fan-out | Collects the event's one-line text per Automaton, and after a quiet window of 5 seconds with no further event for that Automaton sends **one** message holding every line (events with no Automaton share one `global` bucket). The send goes to every configured messaging router, ntfy and email, except the backends named in `notify_exclude` (re-read on each send, so a change applies without a restart). | The messaging channels |
| Alert | Writes one alert per event, at once: title is the event kind, body is the one-line text, level `error` for kinds ending `.failed`, `.blocked` or `.rejected`, otherwise `warn`. The alert belongs to no session. Unlike other such alerts it is not also sent to the messaging channels, because the comm fan-out already sends its text. | The **System alerts** tab of the Alerts view, `GET /api/alerts` |
| Topic | Pushes the same text at once, tagged `lifecycle`, to the topic `alerts` and, for an event with an Automaton, to the topic `automaton-<id>`. A registered mobile push endpoint receives one push per event (sent as topic `alerts`), not one per topic. | Push topic subscribers and registered mobile push endpoints |

All three run for every matched event. Only the messaging text is coalesced: five events for one Automaton inside the quiet window make five alerts, five topic events and one chat message. An Alert-type subscription (below) is separate: its alert is sent to the messaging channels like other alerts that belong to no session, and an event it matches is recorded in Alerts twice, once by each sink.

**Subscription sinks (one per stored subscription).** `datawatch autonomous subscribe --sink <type>` (also REST, MCP and chat) chooses where one subscription delivers:

| Sink type | Target | Delivery |
|---|---|---|
| `comm` | the owner's channel | message through the comm routers, coalesced when `coalesce` is on |
| `session` | a session name | channel bridge first, then typed text (see *Session-sink delivery order*); the only sink that accepts a `send_input` action |
| `topic` | a push topic | one push per event |
| `alert` | none | one alert per event |
| `mcp_queue` | a queue name | appended to an in-memory queue that a client polls (see *Pending-events queue*) |
| `webhook`, `peer` | a URL, a peer name | off by default; see the next section |

Every subscription has its own bounded queue and goroutine, so a slow target never blocks the Automaton or another subscription. A one-shot subscription is removed only after a successful delivery. Test-fire (`POST /api/autonomous/subscriptions/{id}/test`, `autonomous_subscription_test`, `datawatch autonomous subscription-test`) sends one `[test] ` event to just that sink and reports `ok` or the error.

**Checklist record (built-in sinks):** tests are listed in `docs/testing-tracker.md` (*Built-in lifecycle sinks*), all Validated: No; `docs/config-reference.yaml` carries `autonomous.notify.default_events`, `autonomous.notify.pending_events_max` and `notify_exclude`; no new setting; the datawatch-app parity for subscriptions is in `docs/plans/2026-10-21-datawatch-app-lifecycle-subscriptions-note.md`.

### Outbound webhook sink and peer forwarding (ships disabled)

Two sinks send Automaton lifecycle events out of this daemon. **Both ship disabled.** `autonomous.notify.webhook.enabled` and `autonomous.notify.forwarding.enabled` default to `false`. While a switch is off, a subscription with that sink is refused at creation, and any such subscription already stored delivers nothing. Subscriptions with the other sinks are not affected. The operator-facing guide is [howto/automaton-lifecycle-webhooks.md](howto/automaton-lifecycle-webhooks.md). The design, and the values still pending confirmation, are in [plans/2026-10-23-lifecycle-outbound-webhook-and-forwarding-proposal.md](plans/2026-10-23-lifecycle-outbound-webhook-and-forwarding-proposal.md).

**Enable and set the allow-list, on any of the five access methods:**

| Method | Enable the webhook sink | Set the webhook allow-list | Enable peer forwarding |
|---|---|---|---|
| YAML (`config.yaml`) | `autonomous.notify.webhook.enabled: true` | `autonomous.notify.webhook.allow_hosts: [hooks.example.net, hooks.example.net:8443]` | `autonomous.notify.forwarding.enabled: true` |
| CLI | `datawatch config set autonomous.notify.webhook.enabled true` | `datawatch config set autonomous.notify.webhook.allow_hosts hooks.example.net,hooks.example.net:8443` | `datawatch config set autonomous.notify.forwarding.enabled true` |
| Web UI (Settings → Comms → Notifications) | *Outbound webhook sink: enabled* toggle | *Webhook allow-list (host or host:port)* field | *Peer forwarding of lifecycle events: enabled* toggle |
| REST (`PUT /api/config`) | `{"autonomous.notify.webhook.enabled": true}` | `{"autonomous.notify.webhook.allow_hosts": ["hooks.example.net"]}` | `{"autonomous.notify.forwarding.enabled": true}` |
| Comm channel | `configure autonomous.notify.webhook.enabled=true` | `configure autonomous.notify.webhook.allow_hosts=hooks.example.net,hooks.example.net:8443` | `configure autonomous.notify.forwarding.enabled=true` |

The allow-list is the only list of hosts that may receive a webhook. Each entry is an exact host or an exact `host:port`, case-insensitive, with no scheme, path, wildcard or user name. It is checked at creation and on every delivery. An empty list means nothing can receive an event. A change applies to the next event with no restart; the YAML file is read when the daemon starts. Every other key (`max_attempts`, `backoff_seconds`, `jitter_percent`, `attempt_timeout_seconds`, `max_body_bytes`, `signature_tolerance_seconds`, and for forwarding `max_hops` and the retry keys) is in [config-reference.yaml](config-reference.yaml). A value below 1 means the default.

**Signing secret.** The signing key lives in the secrets vault: `datawatch secrets set <name> <value>`. A webhook subscription names it as `${secret:name}`. A literal value is refused at creation. The reference is resolved on every delivery, so a rotation applies to the next event. The resolved value is never stored, logged, audited or returned.

**Subscribe.** `datawatch autonomous subscribe --on <kind> --sink webhook --target https://<host>/<path> --secret-ref '${secret:name}'` for a webhook, or `--sink peer --target <registered-peer-name>` for a peer (no secret). The same sink types are accepted by the MCP tools, REST, the comm verb and the PWA Subscriptions tab.

**Delivery.** A webhook is signed with HMAC-SHA256 (`X-Datawatch-Signature: t=<unix>,v1=<hex>`), with `X-Datawatch-Delivery` and `X-Datawatch-Event` headers. A failed attempt is retried: 5 attempts in total, delays of 1, 4, 16 and 64 seconds with ±20 % jitter, a 10-second limit per attempt. Network errors, timeouts, `408`, `429` and `5xx` are retried; other `4xx`, `3xx` (redirects are not followed) and an over-size payload (64 KiB) are not. Peer forwarding uses the same schedule. A delivery that is dropped raises one error-level alert (*Lifecycle webhook delivery failed* or *Lifecycle peer forward failed*) and writes a final audit record. There is no outbox for a peer that stays offline.

**SSRF guard.** A webhook URL must be `https`; `http` is accepted only for an allow-listed host. Loopback, link-local, unspecified, multicast, private (RFC 1918 and unique-local) and Tailscale CGNAT addresses are refused unless their host is on the allow-list. Cloud metadata addresses (`169.254.169.254`, `fd00:ec2::254`) are refused even when allow-listed, pending the operator's confirmation. The resolved address is checked again at connect time, on every attempt.

**Audit actions.** The JSON-lines audit log (`audit.log`) and, when the CEF mirror is enabled, `audit.log.cef` carry these actions:

| JSON-lines action | CEF name | Written |
|---|---|---|
| `autonomous_lifecycle_webhook_delivery` | `AutonomousLifecycleWebhookDelivery` | Each webhook attempt, and each refused or skipped delivery |
| `autonomous_lifecycle_webhook_failed` | `AutonomousLifecycleWebhookFailed` | Once per dropped webhook delivery |
| `autonomous_lifecycle_forward_delivery` | `AutonomousLifecycleForwardDelivery` | Each peer forward attempt, and the final outcome |
| `autonomous_lifecycle_forward_receive` | `AutonomousLifecycleForwardReceive` | Each forwarded request this daemon answers, accepted or refused (and, once the peer event subscription is started, each event it reads and each refusal or stop, with `direction: read`) |

**Peer name and peer filter.** An accepted forward is published locally with `peer` set to the registered name of the authenticated sending peer; the payload's own `peer` is overwritten, even with an empty name. A forward delivered by an admin caller has no `peer`. A subscription filter field `peer` (REST `filter.peer`; MCP resource URI parameter `peer`) matches only events with that peer name, and a locally originated event never matches it. A malformed name is refused at creation. The CLI, comm verb, `autonomous_subscribe` tool and PWA form do not yet expose it.

**A peer that is down.** A peer that hangs or refuses connections never blocks local delivery: all local sinks receive each local event once, in the normal time, and the forwarder's retries run on their own schedule. When the peer returns, forwarding resumes without a restart. Events dropped while it was away are not replayed.

**Peer event subscription.** The pull direction, `internal/autonomous/lifecycle_peer_subscription.go`, reads a registered peer's `GET /api/autonomous/events` with the peer's bearer token (one goroutine per peer, per-read timeout, the shared backoff, a `401` or `403` stops it). It is refused before any request unless the peer is an enabled federation peer with `autonomous:read` and a token; each refusal writes one `autonomous_lifecycle_forward_receive` audit record with `direction: read` and raises one alert (*Lifecycle peer subscription failed*). It reads lifecycle events only, drops events the peer itself received as forwarded, and follows `autonomous.notify.forwarding.enabled`. It runs only while `autonomous.notify.forwarding.peer_events` (default `false`) is on as well. `datawatch autonomous peer-events start <peer> <queue>` starts a read, `stop <peer>` ends it and `status` lists the peers being read; the same exist as the `autonomous peer-events` comm verb, `GET /api/autonomous/peer-events` with `POST .../start` and `POST .../stop`, and the `autonomous_peer_events` and `autonomous_peer_events_control` MCP tools. A start that is refused says why and starts nothing, and a read lasts until it is stopped or the daemon restarts.

**Receiving endpoint.** A peer forwards to `POST /api/autonomous/events/forward` with the peer's bearer token and a signature. The answers are `202` (accepted and re-emitted locally), `400` (malformed or over the size cap), `401` (token or signature missing or wrong), `403` (the sending peer lacks `autonomous:write`), `409` (a loop rule refused it: this host is the origin, is already in the visited list, or the hop cap was reached), and `503` (forwarding is off here or the engine is not wired). The sender retries `5xx` and does not retry `4xx` or `409`. A forwarded event is never forwarded on.

**Checklist record (outbound webhook sink and peer forwarding):**
`docs/config-reference.yaml` — every `autonomous.notify.webhook.*` and `autonomous.notify.forwarding.*` key is documented, with the defaults and "pending operator confirmation" marked; localization — the Notifications settings and the subscription form strings are in all five locale bundles (en, de, es, fr, ja); version — Unreleased (final number set at merge); Mobile-Parity — the app-side subscription UI stays tracked in [plans/2026-10-21-datawatch-app-lifecycle-subscriptions-note.md](plans/2026-10-21-datawatch-app-lifecycle-subscriptions-note.md), and the new sink types reach mobile clients through the same REST contract (`POST` and `PUT /api/autonomous/subscriptions` with `sink.type` `webhook` or `peer`, and `sink.secret_ref`). Test coverage is in [testing-tracker.md](testing-tracker.md).

## Classification verdicts

Verification and guardrail judging has two modes, set per LLM with `verification_mode`: `generate` (default, the judge writes a verdict that is parsed) and `classify` (the judge's option probabilities decide). Walkthrough for operators: [howto/classification-verdicts.md](howto/classification-verdicts.md).

**CLI.** `datawatch llm classifier status` shows the verification mode of every LLM, the capability probes and the calibration status. `publishers` lists the allowlist, `add-publisher <name> --confirm` adds one (refused without `--confirm`; audited), `verdicts <automaton> [--task <id>] [--low-confidence]` lists an Automaton's verdict records and `review <automaton> <task> retry|cancel` decides a low-confidence block. The same reads exist as MCP `llm_classifier`, REST `/api/llm/classifier*` and chat `llm classifier ...`.

**Tunables.** Every other `classifier.*` key is read on each call and set with `PUT /api/config`, `datawatch config set classifier.<key>=<value>`, chat `configure classifier.<key>=<value>` or Settings → Classifier in the web app (five locales). A zero reads as the default. Defaults: `timeout_seconds` 30, `top_logprobs` 10, `abstain_margin` 0.10, `min_probability` 0.50, `min_option_mass` 0.50, `rotate_options` false, `thinking_off_models` `["qwen3"]`, `probe_ttl_seconds` 600, `probe_timeout_seconds` 5, and under `calibration`: `test_fraction` 0.30, `split_seed` `classifier-calibration`, `min_fit_samples` 20, `false_pass_weight` 5, `rotation_bias_threshold` 0.10, `rotation_flip_threshold` 0.10. Flow: [flow/classification-verdict-flow.md](flow/classification-verdict-flow.md).

**Keys.** `classifier.publisher_allowlist` (default empty; add with the confirmation step, audited, not settable through `PUT /api/config`), `autonomous.verification_record_scores` (default true; keeps the score vector and route on results) and `autonomous.scope_breadth_enabled` (default false). All are in [config-reference.yaml](config-reference.yaml).

**Before classify mode works** the judge model's publisher is on the allowlist, the node passes its capability probe for the read path, and a fresh calibration exists for the model, quantization and node. `datawatch llm classifier status` shows all three.

**Failure behaviour.** Fail closed: missing scores, a timeout, a transport error, an abstain or a stale calibration becomes a block with an infra category (retried as infrastructure, not counted against the task). A block is never downgraded and there is no silent fallback to generate mode. A block the classifier reached through low confidence is flagged and waits for a manual decision (`llm classifier review`).

**Web app.** The LLM settings view has a Verification mode selector; the verdict shows the route (node, model, read path) and the score vector. Every string is in all five locales.

## Session and PRD storage layout

The session store and the Automaton (PRD) store write only what changed. Before this change every update rewrote the whole `sessions.json` and `prds.jsonl`; 200 channel events over 4,000 sessions wrote 8.0 GiB. The same burst now writes about 106 KB. Design and measurements: [plans/2026-10-23-session-store-write-amplification.md](plans/2026-10-23-session-store-write-amplification.md).

### Coalesced writer and flush interval

A session change marks the session dirty and wakes one background writer. The writer waits one flush interval, then writes every dirty session in one batch, so 200 changes inside the interval cost one write per changed session. `session.store_flush_interval` sets the interval in milliseconds (default 1000). `0` writes on every change. A change is at risk for at most one interval if the process is killed; a clean stop, a restart and a re-exec flush synchronously first.

### Per-session records

```
<data_dir>/sessions.d/LAYOUT                      marker; its presence selects this layout
<data_dir>/sessions.d/p.<FullID>.rec              one session, compact JSON
<data_dir>/sessions.d/x.<sha256 of FullID>.rec    same, for a FullID with unusual characters or a long one
<data_dir>/sessions/<FullID>/session.json         per-session working data (unchanged)
<data_dir>/sessions/<FullID>/fields/<field>.txt   full text of a truncated field
<data_dir>/sessions-archive.jsonl                 archived sessions
```

Each record is written alone through a temp file, fsync and rename, so a crash leaves each record at its old or new version and never half written. A record that cannot be read is skipped with a warning and restored from `sessions/<FullID>/session.json` when that file exists.

### Per-PRD records and side files

```
<data_dir>/autonomous/prds/LAYOUT                         marker
<data_dir>/autonomous/prds/<id>.json                      one PRD with its stories and tasks
<data_dir>/autonomous/prds/<id>.files/<sha256>.txt        side file for large text
<data_dir>/autonomous/prds/<id>.decisions.jsonl     decision log entries the 200-entry cap moved out of the record
```

Only PRDs changed since the last write are written, and a record whose bytes are unchanged is skipped. Text longer than `session.store_side_file_cap_kb` (default 64 KB) moves to a content-addressed side file and the record keeps a `datawatch-side-file:v1:<hash>` reference that is resolved on load, so the API shows the full text. Bulky output fields (judge output, task output, checkpoints, transcripts, errors, specs) move to a side file above 4 KB. Text over 32 MB is cut and ends with `[datawatch: truncated, <n> bytes dropped at the <limit> byte limit]`. Changing a PRD no longer rewrites the learnings, profile, tag or retry-profile files.

An Automaton's record keeps the newest 200 entries of its decision log. When a save would leave more, the oldest ones are first appended to `<id>.decisions.jsonl` beside the record, one JSON line each, oldest first and each once, and only then dropped from the record, so none is lost; the record and every screen show the same 200 entries as before. If the file cannot be written, the save fails and the entries stay in the record until it can. Deleting the Automaton deletes the file; archiving does not touch it. Each once also holds after a save that failed or was interrupted; a half-written last line stays on a line of its own, for a reader to skip. After a restart or a failed append, lines already written are recognised in the last 400 lines of the file: if interrupted saves appended more than that since the record was last written, entries can repeat; and an entry identical in every field, its time included, to one of those lines is taken as already written. In a running daemon, two entries identical in every field are both written: lines already written are matched by their position, not only by their content. The file is plain text with the same file mode as the record. In the old whole-file format there is no history file and the cap works as before. Nothing reads the file yet (no screen, command, route or tool), and entries dropped before this history existed cannot be recovered.

### Backups made during migration

On the first start of a build with these stores, each old file is converted once:

| Old file | Backup | New layout |
|---|---|---|
| `sessions.json` | `sessions.json.pre-records.bak` | `sessions.d/` |
| `autonomous/prds.jsonl` | `autonomous/prds.jsonl.pre-records.bak` | `autonomous/prds/` |

The migration copies the old file to the backup (an existing backup is never overwritten; a later copy gets `.1`, `.2`), writes every record, reads them back and requires the same sessions or PRDs, writes the `LAYOUT` marker last, and only then removes the old file. A failure before the marker leaves the old file in place and the daemon on the old format; the next start retries. An old file found next to an existing layout is imported for the entries the layout lacks, then renamed `.imported`.

To roll back to an older daemon: stop the daemon, copy the backup over `sessions.json` (or `prds.jsonl`), and remove `sessions.d/` (or `autonomous/prds/`). Sessions and PRDs created after the migration are not in the backup.

### Archive

Every hour, and once at start, a finished session (complete, failed or killed) that has not been updated for `session.store_archive_after_days` days (default 14, `0` turns archiving off) moves from the active store to `sessions-archive.jsonl`. Running and waiting sessions are never archived.

- The file is append-only: one JSON line per session, with its id and update time readable and the record after them. Restoring appends a tombstone line. Nothing in it is rewritten or deleted.
- The daemon keeps only an index of id to file offset in memory, so an archive of thousands of sessions costs little.
- Archived sessions stay readable. `GET /api/sessions/<id>` falls back to the archive. `GET /api/sessions?history=1` and `?q=<text>` add archived sessions to the list, newest first, with paging (up to 500 per request); the web UI History view reloads the list to include them. The default list and `active=1` never include them.
- Restore moves a session back to the active store and out of the archive index (`Manager.RestoreArchivedSession`, used by the server code and the tests). There is no REST, CLI or comm-channel command for it yet.
- A torn last line (a crash during append) is ignored on load.

### Field size cap and truncation markers

A session text field (task, prompts, summaries and similar) longer than `session.store_field_cap_kb` KB (default 256) is stored in its record cut at the cap and ending with

```
[truncated <n> bytes, full text in side file sessions/<FullID>/fields/<field>.txt]
```

The full text is in that side file, written before the record. The in-memory session keeps the full text; a session loaded after a restart shows the cut text and the marker. `0` disables the cap.

### Encryption

When the store has an encryption key (secure mode), each session record and each archive line is encrypted on its own, the same as `sessions.json` was; the archive keeps only the id and update time in clear. The `LAYOUT` markers are plain text and hold no session data. An encrypted `sessions.json` is read with the key during migration and its backup stays encrypted. An archive line encrypted with a key the daemon does not have is reported as unreadable instead of being skipped silently. Session field side files are encrypted the same way. PRD records and PRD side files are plain JSON and text, as `prds.jsonl` was.

### Configuration keys

| Key | Default | Meaning |
|---|---|---|
| `session.store_flush_interval` | `1000` | Milliseconds the writer batches session changes; `0` writes on every change. Applies live. |
| `session.store_archive_after_days` | `14` | Days after its last update that a finished session is archived; `0` turns it off. Applies live. |
| `session.store_field_cap_kb` | `256` | Largest session text field kept inline, in KB. Applies to later writes. |
| `session.store_side_file_cap_kb` | `64` | PRD text above this many KB goes to a side file. A PRD is rewritten with the new value when it next changes. |

All four are available in `config.yaml`, the web UI Settings, `datawatch config set`, the comm channel `configure` command, MCP `config_set` and `PUT /api/config`.

### Secret scan before push

`git.secret_scan.mode` is `shadow` by default: the scan runs before an Automaton's branch is pushed, records findings and lets the push go. `enforce` refuses a push with a finding that is not allow-listed, and `off` disables the scan. Detector names and allow-list fingerprints are validated on every write, so a typo is refused instead of weakening the gate. Details and the false-positive procedure: [secret scan push gate](howto/secret-scan-push-gate.md).

### Secret scan default for the first release

The default remains `shadow` for the first release. That is a decision, not a gap. The scanner has a false-positive rate that the allow-list procedure in the how-to only becomes easy to apply once an operator has seen real findings. In `shadow` the scan records its findings, raises one warn alert per push, and writes its audit and counter data without ever refusing a push — so a fresh install cannot have an Automaton or a one-shot session stalled by a false positive. The hard gate is one setting away; `enforce` is the same value on every write surface:

| Surface | Set `git.secret_scan.mode` to `enforce` |
|---|---|
| YAML (config file) | the `mode: enforce` line inside the `git.secret_scan` block |
| CLI | `datawatch config set git.secret_scan.mode enforce` (the generic `config set` command; there is no dedicated secret-scan subcommand) |
| Web UI Settings | the **Pre-push secret scan mode** select on the git settings card (`off` / `shadow` / `enforce`) |
| REST | `PUT /api/config` with key `git.secret_scan.mode` |
| comm channel | `configure git.secret_scan.mode=enforce` |

**Where to see.** The *Secret scan* subsection under [8. Monitoring](#8-monitoring) documents the counters (`runs`, `findings`, `shadow_reports`, `refusals`, …) on `GET /api/git/secret-scan/stats`, in the `secret_scan` block of `GET /api/stats`, and on the MCP `secret_scan_stats` tool, together with the per-push audit events (`secret_scan_shadow` when shadow records a finding, `secret_scan_refused` when enforce refuses) in the JSON-lines and CEF audit logs.

**Revisiting the default.** Deciding whether to change the default is the operator's call and would be a separate change for a later release. The criterion, using the monitoring above: the `secret_scan` stats and audit events show a sustained period of shadow reports in which every report was either a true positive or resolved by the allow-list procedure, with refusals for known-good content at zero. Until that shows up, `shadow` remains the safe default for a fresh install.
## Splash dwell settings (`ui.splash_min_seconds`, `ui.splash_min_seconds_new_version`)

Two settings control how long the PWA splash screen (the logo screen) stays on screen when it is shown.

### When the splash is shown

The splash is shown only when one of these is true for that browser and origin (the decision is kept in the browser's `localStorage` under `cs_splash_time` and `cs_splash_version`):

- **First visit** — the browser has no record of the splash being shown.
- **New version** — the daemon's version differs from the version the splash last showed for.
- **> 24 hours** — more than 24 hours have elapsed since the splash was last shown.

- **An unfinished hold** — the previous page was navigated away from before its splash hold finished (for example the one worker navigation after a release change). The next load shows the same splash again and holds it in full. A hold that runs out, or that you dismiss with a tap, click or key, counts as shown.

Otherwise the splash is removed immediately on connect, with no dwell and no fade.

### How long it stays

Once the connection is up and the gating above allows the splash, it stays for the configured minimum dwell, then fades out (700 ms):

- **`ui.splash_min_seconds`** — dwell for the ordinary show (first visit or > 24 hours). Default **6** seconds.
- **`ui.splash_min_seconds_new_version`** — dwell when the splash is shown because the daemon's version changed. Default **9** seconds.

Both keys take a whole number of seconds from **0 to 60**, and **`0` keeps the legacy timing** (the fixed 3000 ms window measured from page start) instead of a configured dwell. Values outside the range or not a whole number are refused with the key named, and nothing is changed. A change takes effect on the next splash show — no daemon restart is needed, because the PWA reads the current `GET /api/config` value at the moment the gating decision runs.

### Early dismiss

Once the window is connected to the daemon, a tap, a click, or any keypress dismisses the splash early: the fade starts immediately and the splash is removed, without waiting out the dwell. The first such input wins; the dismiss cannot be triggered again by a second input on the same splash. Before the connection is up, the settings still apply to the dwell timing once it connects.

### Version line

When the splash is shown for a new version, the version line now carries the **previous** version (the one the splash last showed for) instead of only the current one. On an ordinary show the line is unchanged.

### Surfaces

| Surface | How |
|---|---|
| YAML | `ui.splash_min_seconds`, `ui.splash_min_seconds_new_version` under `ui:` in `config.yaml` |
| CLI | `datawatch config set ui.splash_min_seconds 8` (and the `_new_version` key the same way) |
| REST | `PUT /api/config` with the key and a whole number 0–60; `GET /api/config` reports both under `ui` with the defaults when unset |
| MCP | the config-set tool with the same two keys |
| Comm channel | `configure ui.splash_min_seconds=8` |
| Web settings | two fields in the PWA settings view, with the same 0–60 floor and ceiling |

### Configuration keys

| Key | Default | Meaning |
|---|---|---|
| `ui.splash_min_seconds` | `6` | Minimum seconds the splash stays on screen for an ordinary show (first visit or > 24 h). `0` keeps the legacy 3000 ms timing. Whole number 0–60. |
| `ui.splash_min_seconds_new_version` | `9` | Minimum seconds the splash stays when shown for a new daemon version. `0` keeps the legacy timing. Whole number 0–60. |

### Android / iPhone

The mobile apps (datawatch-app) do not yet mirror these dwell settings. The parity issue asking them to adopt the two dwell timetables is filed at `docs/plans/parity-issues/splash-dwell-settings.md`.

## Planning routing and retry ladder

Planning routing chooses the planner for each Automaton decompose by rule. It is off by default and ships with no rules; the example rules in `docs/config-reference.yaml` are comments, not active. Every change is validated first and a bad config is rejected with nothing applied. Rules are walked in order and the first match wins; an Automaton's own planning fields always win over routing.

| Method | How |
|---|---|
| YAML | `autonomous.planning_routing` in `datawatch.yaml` (`enabled`, `shadow`, `rules`, `ladders`, `classes`) |
| CLI | `datawatch autonomous planning-routing get \| set \| test \| scorecard` |
| Web UI | Settings, Automata section, **Automata planning routing** card |
| REST API | `GET`/`PUT /api/autonomous/planning-routing`, `POST .../test`, `GET .../scorecard?window=7d` |
| Comm channel | `autonomous planning-routing show \| test \| scorecard` |
| MCP | `planning_routing_get`, `planning_routing_set`, `planning_routing_test`, `planning_scorecard` |

**Roll out in shadow mode first.** Set `enabled: true` and `shadow: true`; the routed decision is recorded for every decompose and the planner does not change. Read the would-route counts in the scorecard, compare them with what you expect, then set `shadow: false`. The scorecard and its gate report carry counts, planner names and rule and class names only, never plan or finding text. The full guide is [howto/automata-planning-routing.md](howto/automata-planning-routing.md).

## Task-type routing table

Task routing picks the worker and verification LLM for each task by its type (documentation, locale strings, code and so on) when the planner decomposes an Automaton or a task is added. It is off by default. The most specific LLM choice always wins: a task LLM set by an operator, then a story LLM, then an Automaton LLM, then the table, then the global default. A task edited by hand, a started task and a task with a live session are never rewritten, and applying never touches a session. Switching the active profile affects only tasks created afterwards. Whichever level wins the chain, a `claude-code` backend that ends up with no model starts on the daemon default model (`sonnet`; `haiku` for the mechanical task types) rather than the backend's built-in default — [howto/explicit-model-policy.md](howto/explicit-model-policy.md).

| Surface | Access |
|---|---|
| YAML | `autonomous.task_routing` in `datawatch.yaml` (`enabled`, `active_profile`, `profiles`) |
| REST | `/api/autonomous/task-routing` (GET, PUT), `.../profiles` (GET, POST), `.../profiles/{name}` (DELETE), `.../profiles/{name}/export`, `.../profiles/import`, `.../active-profile` (PUT), `/api/autonomous/prds/{id}/task-routing` and `.../task-routing/dry-run`; `PUT /api/config` still accepts `autonomous.task_routing.*` |
| MCP | `task_routing_get`, `task_routing_set`, `task_routing_profile_list`, `_save`, `_activate`, `_delete`, `_export`, `_import`, `task_routing_automaton`, `task_routing_dry_run`; `get_config` and `config_set` also work |
| CLI | `datawatch autonomous task-routing show\|set\|profile\|automaton\|dry-run` |
| Comm | `autonomous task-routing show\|profile list\|profile use <name>\|automaton <id>\|dry-run <id> [profile]` |
| Web | Settings, Automata tab, Task routing card; per-task routing column in the Automaton detail view |

Routing never overwrites a hand-set task, story or Automaton LLM (on a normal run, add-task or re-decompose), and switching the active profile spares running and already-routed tasks. Reads use the autonomous read permission and writes the autonomous write permission (federated callers: the autonomous-read and config-write capabilities on the MCP tools). Switching, saving or deleting a profile changes only tasks created afterwards and never touches a session.

A bad block is rejected whole (an unknown backend or model is refused against the live LLM registry); a row naming an Opus or Fable model needs `allow_premium_model` on that row. Through `PUT /api/config` a refused routing key is skipped, not stored: the reply is HTTP 200 with `skipped`, `skipped_reason` and `skipped_problems` (each problem names its profile and row), and MCP `config_set`, `datawatch config set` and the chat `configure` verb report `not stored:` instead of a confirmation. The dedicated routing routes return 400 on a bad table. Each task records its routing result and the Automaton's decision log gets a `task_routing` entry. The full guide is [howto/automata-task-routing.md](howto/automata-task-routing.md).

Five guarantees hold on every surface: a hand-set LLM is never overwritten, switching the active profile affects only tasks created afterwards, an unknown backend or model is refused naming the profile and row, an Opus or Fable row needs `allow_premium_model`, and the three `autonomous.task_routing` config keys are settable on REST, MCP, the chat `configure` verb, the CLI and the Settings page with the same validation (see [the guarantees](howto/automata-task-routing.md#the-routing-guarantees)).

**Operator review.** Turn routing on only after checking the shipped `default` profile's backends and models suit your nodes (it names `pi-prompt` with `ollama/qwen3.8:27b` and `claude-code` with `sonnet`). Run a dry run on a draft Automaton first. Still open: the chat channel cannot save, delete, import, export or edit profiles (only `profile use`), by design to keep chat replies short, so confirm that is acceptable; the dry run is meant for drafts and its result on an already-decomposed Automaton is worth a manual check; the German, Spanish, French and Japanese strings for the Settings card and detail column were added with the English ones and have not had a native-speaker review; a re-decompose after a profile switch re-routes router-routed tasks that have not started, which is intended but worth confirming for in-flight Automata; `PUT /api/config` answers 200 for a skipped routing key, so a script that checks only the status code will miss a refused block and must read `skipped`; and the REST API reference and the CLI reference do not yet list the new routes and command group (`docs/mcp.md` and `docs/api-mcp-mapping.md` now do).

## Plugin services: lifecycle semantics

The [plugins guide](plugins.md) is the concept reference for service-kind plugins; this section is the operations contract for them — who owns the process, what the daemon does and never does.

### Who owns the process

- **attach_only (the default stance).** You own the process: systemd, Docker, or a shell started it, and only you can stop it. datawatch owns *observation* — the health probe against the manifest's `health_path`, the widget pulls, the events. A probe failure never sends a signal to the process; it raises an event and waits for you.
- **managed.** datawatch owns the process as a supervised child of the daemon: it starts the manifest's `entry` with its `args`, injects the connection auth, probes health, restarts per `restart_policy` (bounded by the restart budget), and stops it on request. A clean exit (0) under `on-failure` is read as *you stopped it on purpose* — a state that is "stopped", not "crashed".

The manifest's `lifecycle.supported_modes` is the **ceiling**: the operator's choice (`plugins.managed` or `plugins.services.per_service.<name>.lifecycle_mode`) can never force a mode the manifest did not declare. A manifest without a `lifecycle` block, or with only `attach_only`, can be attached to but is never spawned.

### States and transitions you will see on the card

| | attach_only | managed |
|---|---|---|
| states | `up` / `down` (last probe) | `stopped`, `starting`, `healthy`, `unhealthy`, `restarting`, `crashed`, `stopping`, `failed` |
| "down" means | the health path is not answering 2xx | the child is not running and (per policy) no restart is in flight |
| who brings it back | **you** — the daemon's alert tells you to confirm the service | the daemon — per the manifest policy, until the budget is spent, then `failed` |

### The daemon's hard limits (operations contract)

1. datawatch **never** kills a managed child on the operator's behalf in attach_only mode — it reports.
2. datawatch **never** hot-loops a crashing service: a streak of failures without reaching healthy spends the restart budget → `failed` + event; the operator re-starts after fixing the cause.
3. datawatch **never** echoes a service token or vault secret value: all read surfaces (PWA, REST, MCP, CLI) show names only.
4. datawatch **never** requires the service to know it exists — attach_only is pure out-bound probing; managed is spawn + supervise, nothing more special inside the process.
5. datawatch **never** keeps widget history — only the latest value per widget is stored and shown.

### Secrets and tokens in operation

- The **connection bearer** is a named vault secret: the manifest references it as `${secret:<name>}` (a literal credential in the manifest is refused), and the daemon resolves the reference on every probe, so a vault-side rotation is picked up on the next probe without a manifest edit.
- **Service tokens** — the credential a service *presents to the daemon* (e.g. imap-mcp resolving a scoped secret) — are minted by the operator in a real terminal (`datawatch secrets mint-service-token <name> --desc "…"`), never via an agent or a transcript-capturing shell: the printed line is the only plaintext. `list-service-tokens` shows names only; `revoke-service-token <name>` drops the credential.
- **Widget push tokens** are separate again: minted against the plugin (`/api/plugins/<name>/widgets/token`), returned once, and verified only on that plugin's push route.
- Read surfaces (PWA, REST, MCP) show the *names* of every family — values are never echoed.
- **No token source wired:** a service-kind plugin installed while no plugin token source is wired used to crash the daemon at start (a typed-nil model-use source). It now starts normally; model-node events are skipped and `GET /api/plugins/<name>/models` returns `503 plugins not available` until the source is wired. Check `daemon_logs` after a start with a service plugin installed, and expect no model-use card data until then.

The how-to in [docs/howto/imap-mcp-service.md](howto/imap-mcp-service.md) walks the store → attach → rotate loop.

### Events and the operator's next action

Four conditions (each one alert + one audit entry per **transition**, never per probe):

| Condition | Raised | Operator's move (the alert's "Next") |
|---|---|---|
| `service_down` | health probe fails N in a row | confirm the service is running and reachable *from the daemon's host*; wait for the "back up" cleared alert |
| `token_rejected` | a probe or a widget pull answers 401/403 | check the service token in Settings; re-mint/rotate and point the service at the new value |
| `enrichment_backlog_growing` | the reported backlog rises N consecutive pulls by ≥ the minimum rise | open the service, read its rate/queue, raise its worker count; clears on a flat/falling pull |
| `model_node_unreachable` | an Ollama node the service depends on stops answering | confirm that node is up and the model is loaded; wait for the "reachable again" alert |

### Threshold knobs

All under `plugins.services` (YAML / `PUT /api/config` / PWA Settings / CLI), with defaults and floors as in [plugins.md](plugins.md#thresholds-the-settings-that-matter): probe interval (default 60 s, minimum 5 — below is refused at load), backlog streak, node-load ratio, and the small-model boundaries. Per-plugin overrides exist for the lifecycle mode only (`per_service.<name>.lifecycle_mode`) and the `plugins.managed` opt-in list; both sit beside these keys in the same config surface.

**Related:** [plugins.md](plugins.md) · [howto/imap-mcp-service.md](howto/imap-mcp-service.md) · [mcp.md](mcp.md) — `plugin_service_*`, `plugin_widget_*`, `plugin_token_*` tools

---

## Discussion ID validation

Every discussion route (`/api/memory/discussion/*`, `/api/files/discussions/<id>`) accepts only IDs of 1 to 128 characters made of ASCII letters, digits, `.`, `_` and `-`; `.` and `..` are rejected. Other IDs get HTTP 400 `invalid discussion id`. Before upgrading, list existing IDs (`GET /api/memory/discussion`) and rename any that use other characters. See [Discussion scopes](howto/discussion-scopes.md) and [File service](howto/file-service.md).

Building a path into the discussion folder goes through one helper, `discussionFolderPath` (`internal/server/discussion_folder.go`), and every production route uses it for the join: the discussion scope, sync and file-service handlers (`internal/server/bl332_discussion_scope.go`, `internal/server/bl332_discussion_sync.go`, `internal/server/bl333_file_service.go`) no longer join the ID into a path inline. The helper validates the ID, refuses anything carrying a `/`, a `\`, or exactly `.`/`..`, and verifies at the join itself that the cleaned result is a direct child of the cleaned base folder (`<data_dir>/discussions` for WAL files, `<file_service_root>/discussions` for the file service); it is unit-tested against traversal IDs. Because the containment check sits visibly where the path is built, the code scanner sees the guard on the data flow — which is what the high `go/path-injection` alert (#768, the last open high alert on main) requires ; GitHub no longer reports it open (read 2026-12-14 against main `fd590e880c`). Day-to-day nothing changes: a valid ID behaves exactly as before, and a malformed or traversal ID is refused with 400 before any file is touched.

**Operator review still owed:**

1. **Client parity is not filed yet.** Android and iOS still send unvalidated discussion ids and treat the plain-text 400 as a generic failure; the tracked draft in [plans/parity-issues/2026-11-08-discussion-folder-helper-parity.md](plans/parity-issues/2026-11-08-discussion-folder-helper-parity.md) records the client-side gap and stays unfiled until the operator opens the issue on the app tracker.
2. **Rename legacy folders if any.** Discussion folders created before the ID rule that use other characters remain on disk but are unreachable through the API; list existing IDs (`GET /api/memory/discussion`) and rename any that do not pass the rule.

Note: `/api/push/<topic>` is not a discussion route. It does not apply this rule; it only rejects an empty topic or one containing a slash.

## Open code scanning alerts: closed on main

Closed: on 2026-12-14, read against main `fd590e880c`, GitHub code scanning reported 0 open alerts, so none of the alerts below is open.

The eleven high or critical code scanning alerts that were open on main — the path and command injection findings in `internal/autonomous` (the file-drift checker's git calls, the daemon-section and daemon-ignore file reads, and the cleanup status paths), the model-pull certificate finding in `internal/compute` (alert 848), and the allocation-size findings in the plans release API's themes layout — plus the PWA-side findings: the project section card title tag strip in `internal/server/web/app.js` became a fixed-point strip that leaves no live tag-shaped span (alert 849), the Compute node and LLM edit form field values and the **Browse marketplace** button handler render escaped so a quote- or angle-bracket-carrying value is displayed as text, not live markup (alert 850), and two PWA test lines the scanner had flagged (the Projects Focus date-range assertion and the Settings task-routing row-select assertions) were rewritten without the flagged patterns. The gate run on the next push still reported twelve alerts open on the same spots: the engine's data-flow check only accepts a fix when the guard sits on the flagged path itself, and the first pass's guards there were shared helpers and caller-side pre-checks upstream of the flagged functions. The second pass inlines the guard into those functions — `defaultDriftGitRunner` in `file_drift.go` (the project-folder shape checks and the hardened options run in the runner, before git is started), `isDaemonIgnoreChange` and `classifyTaskCommitPaths` in `uncommitted_work.go`, `daemonSectionsOnlyChange` and `daemonSectionsOnlyUntracked` in `daemon_sections_status.go` (the file to read must resolve inside the resolved project folder plus the separator), and `FixCleanupPermissions` in `cleanup_status.go` (the containment prefix check on the cleaned path before `os.Lstat`) — closes the last `app.js` spot (the compute node kind migration dialog's reselect handler now escapes the node name with `escJsAttr`), and rewrites four more flagged test lines in `app-task-routing.test.js`, `app-plan-records.test.js`, `app-automata-phone-strips.test.js` and in `app-codeql-dom.test.js`'s own decode and assertion helpers to plain-text checks that still assert the exact rendered markup. For affected operators the behavior is unchanged: valid paths, folders and names act exactly as before, and invalid ones are rejected exactly as before. `internal/server/web/app-codeql-dom.test.js` pins the `app.js` fixes.

**Operator review still owed:**

1. **Name the trust on every `https://` node before its next pull.** Model pulls now always verify the node's certificate. A node with a self-signed or private-CA certificate fails its pulls until `tls_ca_file` or `tls_cert_fingerprint` is set on it — `verify_tls` and `tls_insecure_skip_verify` no longer apply to a pull. List your nodes (`datawatch compute nodes` or the PWA Compute tab) and set the trust; the pull error names the fix: `node <name>: certificate verification failed: ...; trust the certificate with tls_ca_file or tls_cert_fingerprint`. See [howto/compute-nodes.md](howto/compute-nodes.md#verify-the-certificate-on-model-pulls).

Final barrier pass: the session card quick-command select in `internal/server/web/app.js` is now built with `createElement` and `textContent` instead of an HTML string, so a command name or label is displayed as text and never parsed as markup. What an operator sees is unchanged. **Operator review still owed:** open a session card's quick-command list once in the PWA to confirm every command still shows and runs.

Run the same checks before a push with [CodeQL local scan](howto/codeql-local-scan.md) instead of waiting for the gate; if an alert is dismissed in code scanning rather than fixed, follow the workflow contract and record the dismissal's reason in the accepted-risks registry (`security/accepted-risks.yml`) — the gate itself never reads that file: it only fails on alerts the code-scanning API still reports as open, high or critical.

## Observer peer silence alert (`observer.peers.silent_alert_minutes`)

The daemon checks every registered observer peer once a minute (its own row is skipped). A peer that has not pushed for longer than the threshold raises one warning system alert, "Observer peer silent: <name>", per outage; when it pushes again, one info alert, "Observer peer recovered: <name>", follows. A peer that never pushed is measured from its registration time. This replaces the old numeric badge on the PWA Settings nav button, which no longer exists; per-peer "Stale (age)" and "Never pushed" notes now sit on the peer rows in the Observer list.

| Key | Default | What it does |
|-----|---------|--------------|
| `observer.peers.silent_alert_minutes` | `5` | Whole minutes of silence before the alert. `0` turns the watcher off. |

Set it from PWA Settings (Observer), `datawatch config set`, the MCP `config_set` tool, or the comm channel `configure observer.peers.silent_alert_minutes=<n>`. Read it back with `config get observer.peers.silent_alert_minutes`. See [howto/federated-observer](howto/federated-observer.md) for the operator walkthrough.

### Android / iPhone

The mobile apps still need to drop the stale badge and add the per-peer note; see `docs/plans/parity-issues/20070001.md`.

## Observer pull: reading a stale peer

A pulled peer that fails to answer is marked `stale` with a `stale_reason` (`timeout`, `error`, `forbidden`, `not_permitted`, `bad_payload` or `unknown`) and keeps that state until a fetch succeeds. Each row's last attempt time (`last_attempt_at`, shown in the `pull` object of `GET /api/observer/peers`) is published with the outcome of that attempt, so the time and the reason always describe the same fetch. A fetch still in flight does not change either value.

To check a stale peer, read `GET /api/observer/pull` or `datawatch observer pull status` and then:

1. `timeout` or `error`: check the peer's API is reachable from this daemon and raise the peer's `observer_pull_timeout_s` if the peer is slow to answer.
2. `forbidden`: the peer answered 401/403. Check the peer's bearer token in the federation peer entry.
3. `not_permitted`: the token lacks `observers:read`. No request is sent; fix the token's capability on the peer.
4. `bad_payload`: the peer's `/api/observer/stats?v=2` body did not decode. Check the peer's daemon version.

See [howto/federated-observer](howto/federated-observer.md#pull-mode) for setup and the push/pull comparison.

## Peer TLS (verify by default)

Every outbound connection the daemon makes to a registered peer — remote servers (`servers:` / proxy mode) and federation peers — **verifies the peer's TLS certificate against the system trust store by default**. An `https://` peer with a trusted-CA certificate works with no extra setting; a peer with a self-signed or private-CA certificate fails the TLS handshake until one of the per-peer options below is set.

Per-peer options (all independent — every other peer keeps full verification):

- `tls_cert_fingerprint` — pin the peer's leaf certificate: the SHA-256 of that one certificate, 64 hex characters (colons and spaces ignored). With a pin, the chain is **not** checked and the leaf must match. A malformed value is rejected when saved (REST `400`, CLI error), and the pin **wins over** `tls_skip_verify` — the two cannot both be set (CLI refuses locally, REST returns `400`). The pin stops matching when the peer's leaf changes (renewal, re-issue): the peer then goes unreachable until the pin is updated. Derive it with `openssl s_client -connect <host:port>` to save the leaf, then `openssl x509 -noout -fingerprint -sha256 -in <leaf.pem>`.
- `tls_skip_verify: true` — turn verification off for that peer only (self-signed/local-dev peer on a trusted network). Saving or seeding such a peer is announced three ways: the create/update response carries a `warnings` array (`POST /api/servers/{name}/test` and the federation `test` endpoint do too), the daemon logs the one line `<name>: this peer's certificate is not verified (tls_skip_verify is set); set tls_cert_fingerprint to pin its leaf certificate instead`, and it emits a warn-level system alert titled **Peer certificate not verified** — at most once per peer per daemon run (a startup sweep also covers peers that were already seeded or stored, so they warn exactly once per run).

Surfaces that set it:

| Surface | How |
|---------|-----|
| PWA | Settings → Comms → Servers Add/Edit form: **Skip TLS certificate verification** checkbox (warning line: "TLS certificate verification is disabled for this server — use only on a trusted network.") + **Certificate fingerprint (pin)** field, mutually exclusive in the form; the Observer → Federation Peers card's add/edit peer form carries the same pair |
| CLI | `datawatch server add/update --tls-skip-verify \| --tls-cert-fingerprint <64-hex>`; `datawatch federation peer add/update` take the same flags (`--tls-cert-fingerprint` is unrelated to `--fingerprint-sync`; on update, omitting `--tls-cert-fingerprint` leaves the pin unchanged) |
| REST | `tls_cert_fingerprint` / `tls_skip_verify` in the `POST`/`PUT` body on `/api/servers` and `/api/federation/peers`; pin + skip together or a malformed pin → `400` |
| MCP | `server_add`, `server_update`, `federation_peer_add`, `federation_peer_update` accept `tls_cert_fingerprint` (the skip flag is `tls_skip_verify`) |
| YAML | `tls_cert_fingerprint` or `tls_skip_verify` on the `servers:` entry (restart required; builtins are read-only in the UI) |

**Operator review before rolling out:** peers you reached before by trusting their CA only in the browser are not covered — the daemon's own proxy and health calls need the CA in the daemon's system trust store, a pin, or the explicit skip. Prefer the pin (or a trusted CA) over `tls_skip_verify`; every skipped, unpinned peer shows up in the Alerts tab as **Peer certificate not verified**, which is the review queue. A pinned peer needs its pin refreshed when the peer's leaf certificate changes. See [howto/multi-servers.md](howto/multi-servers.md#peer-tls-verified-by-default) for the walkthrough, and [howto/peer-tls-verification](howto/peer-tls-verification.md) for the cross-link reference covering all three peer links.

## Observer push TLS (verify by default)

Observer pushes — a worker's Shape A push into its parent, and the primary → root federation push (`observer.federation`) — now verify the counterpart's TLS certificate. Before this change the worker push ran with certificate checking off unconditionally.

| Channel | Knob | Effect |
|---------|------|--------|
| Worker push (`https://` parent) | *(none)* | Parent's leaf verified against the system trust store; one startup notice says so. |
| | `DATAWATCH_PARENT_CERT_FINGERPRINT` (hex SHA-256 of the parent's leaf) | The chain is not checked and the leaf must match; a malformed pin fails closed. **The pin wins over the opt-out.** The parent already injects this variable into container workers for the bootstrap channel. |
| | `DATAWATCH_OBSERVER_PUSH_INSECURE=1\|true\|yes\|on` | Explicit opt-out, honored only when no pin is set; startup warning names the parent host (never tokens). |
| Federation push | `observer.federation.insecure: true` | Still skips verification, but the daemon prints `[observer/federation] WARNING: TLS certificate verification is SKIPPED for the federation root <url>…` at startup (no pin knob; trust the root's certificate instead). |

What does not change: the bootstrap channel's existing unverified fallback for a TLS-less parent, and `datawatch-stats` (a separate binary with its own `--insecure-tls`).

**Operator review before upgrading a fleet:** a peer that pushed to a self-signed or private-CA `https://` parent was working only because verification was off; after the upgrade the push fails the TLS handshake unless the parent's leaf fingerprint is pinned or the opt-out is set. A primary pushing into a self-signed root needs the root's certificate in the system trust store, or the (warned) `observer.federation.insecure: true`. The walkthrough with the openssl derivation is in [howto/federated-observer → Push-channel TLS (verified by default)](howto/federated-observer.md#push-channel-tls-verified-by-default), with the cross-link reference in [howto/peer-tls-verification](howto/peer-tls-verification.md).

## LLM billing mode

Each LLM entry carries a `billing_mode`: `api` (metered), `allowance` (a bundled
plan allowance) or `local` (local inference). Empty resolves from the usage
billing profile. Set it in `config.yaml` (`billing_mode:` on the entry), on the
Settings page, with `PUT /api/config` (`llms.<name>.billing_mode`; `GET
/api/config` lists each entry under `llms`), on `POST`/`PUT /api/llms`, with the
comm channel `llm add|update … billing_mode=<mode>`, with the MCP tools
`llm_add` / `llm_update` (read back with `llm_get` / `llm_list`), or with
`datawatch config set llms.<name>.billing_mode <mode>`. Every path refuses an
unknown value with the same message, and `datawatch llm add|update` takes
`--billing-mode`. Empty resolves in order: the entry's own value, the
`usage.billing` profile for its kind (`bundled_plan` → `allowance`,
`api_metered` → `api`, `free_local` → `local`), then the kind default
(`claude-code` allowance; `ollama`, `openwebui`, `shell` local; else `api`).
On load the daemon writes the resolved value onto every entry that has none
(behavior unchanged; an entry with a value is never touched, a second run
changes nothing).

The resolved mode is read by four things:

| Reader | `api` | `allowance` | `local` |
|---|---|---|---|
| Cost report (`GET /api/cost/report`, `datawatch cost report`, MCP `cost_report`, comm `cost report`) | Dollars | Points and percent of the plan's price | Tokens and time only |
| Dollar budget (`GET /api/budget`, `budget_status`) | Compares dollars | As before | No budget applies |
| Burn guard (`usage.burn_guard.*`) | Not guarded unless the entry has a dollar budget | Guarded as before | Not guarded unless the entry has a dollar budget |
| Usage page (`GET /api/usage/advice`, field `unit_labels`) | `usage_unit_dollars` | `usage_unit_points` | `none` |

The cost report reads the entry's value **before** the `usage.billing` profile's
`mode`; the profile still supplies `monthly_price`, `plan` and the reset. The
report never sums dollars and points: each row and the report body carry
`unit_totals` / `totals_by_unit`, one total per unit. The burn guard watches the
`claude-code` backend, and an entry with no registry row counts as the
`claude-code` allowance. The usage advice payload carries one unit label key per
backend (`unit_labels`, keyed by LLM name; `usage_unit_dollars` and
`usage_unit_points` are locale keys in all five locales, `none` has no label); the
the web usage calculator card and the three dashboard graph cards do not read it yet. See
[howto/llm-registry.md](howto/llm-registry.md#what-the-billing-mode-changes),
[howto/cost-report.md](howto/cost-report.md#dollars-and-points-are-never-added-together),
[howto/burn-guard.md](howto/burn-guard.md#which-llms-it-guards) and
[howto/usage-calculator.md](howto/usage-calculator.md#unit-labels-on-the-usage-page).

## Skills coverage check

Run `bash scripts/skills-coverage-check.sh` before a release and after any change that adds or removes an MCP tool, how-to, route, command or setting. It prints `ok: skills coverage` or one `FAIL:` line per drift and exits non-zero. Fix a drift by updating `docs/skills/inventory.yaml` and `docs/skills/coverage-matrix.yaml`. `docs/skills/registry-skills.txt` is refreshed by hand from the connected registry's skill list. Its failure-mode tests run with `bash tests/ci/test-skills-coverage-check.sh`. Operator guide: [howto/skills-sync.md](howto/skills-sync.md).


## Plan records: store and import

The plans-and-backlog records that used to live as numbered rows in `docs/plans/README.md` and as findings files are held by a file-backed store, with an importer that reads the old files. The day-to-day guide is [howto/plan-records.md](howto/plan-records.md); terms are in [datawatch-definitions.md](datawatch-definitions.md#plan-records).

**Current reach.** Records are available on REST (`/api/plan-records/...`), MCP (`plan_record_list`, `_get`, `_create`, `_update`, `_search`, `_import`), the CLI (`datawatch plan-record`), the chat verbs (`autonomous plan-records`, `autonomous plan-record ...`) and the Plan records section of the Projects page in the web app. Configuration is `autonomous.plan_records.enabled` (default on), `write_through` (default off) and `import_conflict_policy` (default `suffix`). `docs/plans/README.md` and the findings files stay the archive; the import never writes to them. Android and iPhone do not have the view yet; track it in datawatch-app.

**List filter.** The state filter of the list routes — `state` on `registry-rows`, `findings`, `search` and `browse`, and `status` (case-insensitive) on the PRD list — takes one state, or a comma-separated list of them. Without a `kind`, `browse` and `search` admit a state of either vocabulary; with a `kind`, only the states of that kind. A state no vocabulary knows is refused with a 400 naming the valid states. A state query without a comma is one exact state, admitted as-is without trim or case fold: padded tokens are trimmed only in a comma-separated list.

**Storage.** One JSON file per record under `<data dir>/plan-records/<kind>/<uid>.json`, written through a temporary file and an atomic rename. The files are the source of truth; the index is rebuilt from them when the store opens. With secure mode on, every record is sealed with the same file sealing the other per-record data files use. Only `kind`, `project`, `state`, `id`, `uid`, `legacy_number`, `created_at`, `updated_at` and `closed_at` stay readable without the key; the title, body and every other field exist only in the sealed payload.

**Import rules.** The project must be a registered project alias (an unknown alias is refused with a message to register it first), and its directory must sit under an allowed project root (`server.allowed_project_roots` plus the built-in roots). The default project is `datawatch`. Rows and findings are imported read-only and idempotently; the conflict policy (`suffix`, `rename`, `skip`) applies to every conflict in one pass, and the setting `import_conflict_policy` is used when the call names none. A dry run (CLI default; REST `?dry_run=true`) writes nothing. A real run writes one summary audit event, `plan_record_imported`.

**Audit.** Each create and each update writes `plan_record_created` or `plan_record_updated` with the actor; the registry hook writes as `merge-pipeline`.

**Write-through at ship time.** With `autonomous.plan_records.write_through` on and the record store wired, the merge pipeline's `registry_row` post-ship hook marks the matching registry row `shipped` (found by row number, then by title or older title in the project) or creates one, and does not edit the registry README. A write failure fails the hook with a redacted message and does not fall back to the README. With the setting off, the hook edits the README as before. The setting does not mirror hand edits of a record into the plans files. Check the hook result in the merge run when a shipped row is missing.

**Derived project field.** Automaton and Automation reads carry a read-only `project` field derived from the registered project aliases. It is computed per read and never stored; with no matching alias the field is omitted. Progress counting by project is unchanged: a record with no project still counts under the none key.

**Plans (links, migration, read API).** Plans are records of kind `plan`, stored like the others, with `goal`, `order` and the link lists `automations`, `automata` and `findings`. No new setting: the plans routes follow `autonomous.plan_records.enabled` and answer 404 while it is off. A link is never overwritten (`ErrLinkConflict`, a refusal naming the holder); link and order changes write `plan_record_linked`, `plan_record_unlinked` and `plan_record_reordered`. `datawatch plans migrate` (REST `POST /api/plans/migrate`, MCP `plan_migrate`, chat `autonomous plan-migrate`) previews by default; `--apply` writes plans from the plans and registry rows, each tagged `migrated-from` so a rerun is a no-op, and writes one `plan_record_imported` event with subject `plans migrate`. The CLI prints the server summary line verbatim (created, linked, already present, history without an Automaton, needs review, conflicts) and then lists each kind, with a section headed `Needs review (N, not made into plans):` and the existing `History without an Automaton (N, not made into plans):` section; `--json` is unchanged and carries `needs_review`. A needs-review row is never written — give it a name (or a resolvable Automaton/Automation link) and rerun the migration; it is listed again on every run until then. It deletes no plan, row or config key. The read routes (`/api/projects/{name}/plans`, `overview-summary`, `/api/plans/{ref}/automata`, `.../tasks`, `/api/plan-records/browse`) read the summary index, which is kept in step on every write, so they stay fast at thousands of records; only `.../tasks` opens Automaton records. Writes go through `POST /api/plans`, `PATCH /api/plans/{ref}`, `PUT /api/plans/order`, `PUT /api/plans/{ref}/automata/order` and `POST /api/plans/{ref}/attach|detach` (MCP `plan_create`, `plan_rename`, `plan_edit`, `plan_reorder`, `plan_reorder_automata`, `plan_attach`, `plan_detach`; CLI `datawatch plans`; chat `autonomous plan`); they need `autonomous:write` for a federated peer. `PATCH /api/plans/{ref}` renames a plan (one line, at most 100 characters, unique in the project; a clash is 409 naming the other record; the old title stays as an older title) and/or sets its goal (at most 2000 characters, empty clears it); it writes `plan_renamed` and `plan_goal_edited` with the old and new value and the actor, and the whole request is checked before anything is written. No new setting. Not in MCP: the read routes. Android and iPhone do not have the Plans view yet; track it in datawatch-app. The plans route and the roll-up `arcs` field are deprecated and still answer, now with a `plans` list added.

**Release plans, themes, archive and the approval-gated migrations.** A plan can be a release plan (`plan_kind` `release` with a `release` label): a plan is a release, themes group its Automata and Automations inside it, and registry rows and findings are items that link into a plan (registry row links, backlog items, attached findings), never plans of their own. There is no new setting: every route below follows `autonomous.plan_records.enabled` and answers 404 while it is off, a read needs `autonomous:read` and a change needs `autonomous:write` for a federated peer. The operator surfaces are REST (`GET`, `PUT` and `POST /api/plans/{ref}/themes`, `POST /api/plans/{ref}/archive` and `/restore`, `GET /api/plans/unattributed`, `POST /api/plans/{ref}/attach` with `ids`, `POST /api/plans/migrate` with `mode` `release`, `GET` and `POST /api/plans/migrate/row-plans`, and `archived=` on `GET /api/projects/{name}/plans`), MCP (`plan_theme_list`, `plan_theme_set`, `plan_archive`, `plan_restore`, `plan_unattributed_list`, `plan_attach_bulk`, `plan_row_plan_list`, `plan_row_plan_convert`, and the release forms of `plan_create` and `plan_migrate`), the CLI (`datawatch plan theme|archive|restore|unattributed|attach|migrate --release|row-plans`), chat (`autonomous plan themes|theme|archive|restore|unattributed|attach|migrate release`; the row-plan conversion has no chat verb) and the release controls of the Plans sub-tab in the web app. The mapping is in [api-mcp-mapping.md](api-mcp-mapping.md#release-plans-themes-archive-and-migration-every-surface), the commands in [commands.md](commands.md#datawatch-plan-release-plan-commands) and the walkthroughs in [plan records](howto/plan-records.md#release-plans-and-themes).

*Archive.* Archive and restore mark a plan `archived` (with `archived_at` and an optional reason of up to 1000 characters). Archiving keeps the plan's file, links, themes and order and never touches an Automaton, Automation, registry row, finding or setting; nothing is deleted, restore clears the mark and the plan returns to the place its order gave it. The default plan lists, the backlog, search and the overview counts leave archived plans out; `archived=include` or `archived=only` on the project plans list (and the web app's archived filter) shows them, and the overview reports `counts.plans.archived`. Both calls are idempotent (a repeat answers `changed: false` and writes no audit event), only plans can be archived, and a caller can name one protected plan (usually the current release plan) that is refused with a 409 while it holds Automata. Audit: `plan_record_archived` and `plan_record_restored` (actor, automata_held, order, and the reason on an archive).

*Approval-gated migrations.* Two calls move many things at once and are gated by an approval: the release migration (`POST /api/plans/migrate` with `mode` `release`) files a project's Automata under the current and next release plans (default labels `10.0` and `11.0`, or the labels the caller gives) and the row-plan conversion (`POST /api/plans/migrate/row-plans`) turns the registry-row plans the earlier plans migration made into registry row links and backlog items and archives them. Both preview by default and return a `preview_id`, a stable hash of what the preview shows. A written run needs `apply` plus that id: a missing id is refused with 400, an id that no longer matches (the plans, the Automata or the operator marks changed since the preview) is refused with 409, and in both cases nothing is written. The CLI prints the preview and refuses `--apply` without `--preview-id`, and chat and MCP refuse before anything is sent. A run holds a lock, so two approvals cannot interleave. An Automaton or Automation another plan already holds is reported as a conflict and never moved; items outside both releases are skipped with a reason; nothing is deleted; a second approved run changes nothing. Operator marks (`marks`, REST, MCP and CLI only) override the target release and theme of one Automaton and are part of what the preview id covers. Audit: each written change is recorded under the store actions `plan_record_release_migrated` and `plan_record_row_plans_converted` (details: actor, `op`, project) and each theme change under `plan_record_theme_changed` (details: `theme_op`); the daemon's audit log shows these three as `plan_record_updated`, so read `op` or `theme_op` in the details to tell them apart.

*Limits and rules.* Themes: at most 50 per plan, names up to 100 characters and unique case-insensitively; an item is in at most one theme; detaching an item removes it from its theme; removing a theme leaves its items unplaced; only a release plan has themes. A project has one release plan per label, and a second is refused naming the holder. A plan holds at most 2000 Automata, 2000 Automations and 2000 findings (one more is refused, `too many automata (max 2000)`). A bulk attach takes up to 2000 ids and answers one result line per id, so a refused id never stops the others. A record is held by a plan as a registry row link or as a backlog item, not both, and a finding attached to another plan is refused. A row-plan is recognised by its source marker plus the title form, never by title alone; one whose Automata are not all on a release plan yet waits. The release plan, theme, row link, backlog item and archive fields are optional, so older records load unchanged.

*Operator review.* Before approving the release migration read its `conflicts`, `unplaced` and `skipped` lists and the two release labels; before approving the row-plan conversion read `waiting`, `other_release_plans` and the release the backlog items go to. Release plans are created by hand only over REST and MCP; the CLI, chat and web app get them through the release migration. Android and iPhone do not have release plans, themes, the migrations or the archive yet; track it in datawatch-app. Rollback: restore an archived plan to bring it back; detach an Automaton (`datawatch plans detach`) to undo an attach; the migrations delete nothing, so there is nothing to recover.

**Plan status roll-up.** A plan's `state` is derived from the Automata and Automations linked to it: none linked leaves the plan alone; any failed or blocked item gives `blocked`; otherwise any running item gives `open`; every item shipped gives `shipped`; every item finished gives `done`; anything else (some waiting, held, or built and not yet landed) gives `open`. No new setting and no new route family beyond `GET /api/plans/rollup?project=&dry_run=true` (preview; `dry_run=false` on GET is a 400) and `POST /api/plans/rollup` `{project?, dry_run?}` (apply), MCP `plan_rollup`, CLI `datawatch plans rollup [--project P] [--dry-run] [--json]` and chat `autonomous plan rollup [dry-run] [project=P]`; apply needs `autonomous:write` for a federated peer, preview `autonomous:read`, and both follow `autonomous.plan_records.enabled` (404 while off). A plan carries `set_by_hand` while its status was written by hand and nothing is linked; once work is linked the roll-up replaces that status and keeps the old value as `hand_state` (a note), and a plan on hold is only reported with `set_by_hand_kept` and not changed. Each write sets or clears `closed_at` as the status closes or reopens and writes one `plan_record_rolled_up` audit event with the actor `rollup` (old status, new status, reason). **Input.** The roll-up reads the state recorded on each plan link (`link_info`: the title and state seen at attach, and `shipped` when the merge pipeline records the Automaton as shipped), not the live Automaton, so a link that failed or started running after it was attached keeps its old state until it is attached again. **Triggers.** (1) A once-a-day reconcile of every plan, started with the daemon: the first run is 24 hours after start and a restart resets the clock; its log line is `[plans] daily reconcile changed N plan status(es)` and a failure logs `[warn] plan reconcile: ...`. (2) The write-through registry hook, which after it records an Automaton as shipped rolls up the plan that Automaton is linked to (needs `autonomous.plan_records.write_through` on; an unlinked Automaton changes nothing and the hook result is unaffected). (3) An operator or script call of the routes above. **Open points for the operator.** The daily run is not stopped by `autonomous.plan_records.enabled`; a plan's title and goal can be edited (`PATCH /api/plans/{ref}`) but no surface edits its status, so nothing sets or clears `set_by_hand` outside the store; the daily run does not refresh link states from live Automata and does not run at start; see [howto/plan-records.md](howto/plan-records.md#still-for-the-operator-to-review).

**Rollback.** Set `autonomous.plan_records.enabled` to `false` to answer every route with 404 and hide the section; records stay on disk. The switch gates the routes only: the store is still open, so the once-a-day plan reconcile keeps rolling plan statuses up while it is off, and the roll-up routes answer 404 until it is back on. Nothing already written is undone; the `plan_record_rolled_up` audit events show each change and its old status. Turn `write_through` off to send the registry hook back to the README. Removing the `plan-records` directory under the data dir discards every record; the original files are untouched and a new import rebuilds them. Rows shipped by write-through while it was on exist only as records, so import or copy them back by hand before discarding the directory.

## Projects Overview sub-tabs (web app)

Under **Automata → Projects**, choosing **Overview** in the picker shows the cross-project in-flight sub-tabs (Inbox, Automations, Resources, Progress and cost, Housekeeping) in a strip styled like the project page sub-tabs. Each sub-tab responds to a click or tap, shows its own body, and is remembered in the browser value `cs_projects_subtab` (shared with the project page sub-tabs; restored after a refresh when it names an Overview sub-tab). Nothing is stored or served by the daemon: no setting, no REST, MCP, CLI or chat form, and no address for an Overview sub-tab. If an operator reports dead Overview sub-tabs, check the browser has loaded the current web app (hard refresh) and that browser storage is not blocked (a blocked store only loses the memory, not the clicks). Android and iPhone are not covered by this change; track parity in datawatch-app. See [howto/projects-tab.md](howto/projects-tab.md#the-overview-sub-tabs).

## Projects page at phone width (web app)

On a phone (600 px or less) the **Automata → Projects** page must not scroll sideways. Only the page sub-tab strip scrolls horizontally; the picker row wraps, long event, card and directory text wraps, and wide `pre` and table content scrolls inside its own box. If an operator reports a sideways-scrolling Projects page (first seen on the Events page sub-tab), hard refresh so the browser loads the current `style.css` and `app.js`, then check for content that is not in a Projects container class. The check is covered by `internal/server/web/app-projects-phone-overflow.test.js`. Nothing is stored or served by the daemon: no setting, REST, MCP, CLI or chat form. Android and iPhone are not covered; track parity in datawatch-app. See [howto/projects-tab.md](howto/projects-tab.md#for-the-operator-to-review).

## Pre-tag run (`make pre-tag`)

`make pre-tag` runs `scripts/pre-tag.sh`: the release gates that CI would otherwise find after the tag, run locally in CI order, stopping at the first failure. In CI, the Go test suite (`go test ./... -count=1`) runs in the tag release workflow only: `.github/workflows/release.yaml` has a job `go test` after `lint + build`, with a 45-minute limit, and goreleaser waits for it. `.github/workflows/ci.yaml` does not run it. This run still runs it before the tag, so run it before every tag; CI still runs lint, the build and the security and release jobs. The step list and knobs are in [release-checklist.md](release-checklist.md#4a-pre-tag-run-local-gates-before-the-tag).

- **Record.** Every run, pass or fail, appends `<sha> <iso-date> steps=<n> result=<pass|fail> seconds=<total>` to `.datawatch/pre-tag-record` (override with `PRE_TAG_RECORD_FILE`). The file is git-ignored. A dry run (`PRE_TAG_DRY_RUN=1`) writes nothing.
- **Missing tools.** A step whose tool is absent prints `SKIP [step]: <tool> not found` and does not fail the run. Install `golangci-lint`, `govulncheck`, `gosec`, `gitleaks`, `goreleaser`, `docker` and `python3` on the build host or those gates are not checked.
- **Agent-base image and Trivy scan.** The `docker-agent-base` step runs only when a Dockerfile, the containers workflow or `security/accepted-risks.yml` differs from the last tag (always, when no tag exists); otherwise it prints its own `SKIP` line and passes. When it runs, it builds the agent-base image from `docker/dockerfiles/Dockerfile.agent-base`, and if `trivy` is installed it scans the image (`--severity HIGH,CRITICAL`, honoring `.trivyignore`, a finding fails the step). Before the scan the script creates a **throwaway, isolated scan cache** directory under the operator's temp space — `mktemp -d`, never a fixed shared path — and exports it as `TRIVY_CACHE_DIR`; traps on `EXIT`, `INT` and `TERM` remove that directory on every exit path (normal finish, a failing scan, or Ctrl-C / SIGINT / SIGTERM), so the scan neither reuses a shared cache nor leaves a folder behind in the temp directory. The cache is fresh on each run, so the scan re-fetches what it needs instead of reusing a warmed shared cache — that is the trade-off for leaving nothing behind. If `trivy` is not on PATH the scan is skipped with a message and the step still passes; no cache directory is created.
- **Slow steps.** `slow-opt-in` runs `make test-tmp-guard`, `make test-cross-build` (all five release targets build), the perf rollup check and the busy-loop checks. Each is niced, limited to a quarter of the CPUs (at least one), killed after `PRE_TAG_SLOW_TIMEOUT` seconds (default 21600) and killed if the script is interrupted.
- **Test daemons.** `go test` runs with `TMUX` and `TMUX_TMPDIR` removed; the runner starts no daemon of its own.
- **Tests.** `tests/test-pre-tag.sh` runs in `make test`.


## Phone layout merge review

Review this before relying on the web app on a phone. The change is layout only: no setting, REST, MCP, CLI or comm form, and desktop layout is unchanged. Android and iPhone are not covered; track parity in datawatch-app.

- **Every page shares one phone layout.** At 600 px or less, or on a touch screen, Sessions, Automata (every sub-tab, an Automaton's page and the form), Projects, Alerts, Observer, Dashboard and Settings use the same side gutter, card width, card padding and gap, and the same page width. No page may scroll sideways; only a tab strip or a wide box (such as the Gantt chart) scrolls inside itself. The three spacing values are `--phone-gutter`, `--phone-card-padding` and `--phone-gap` in `style.css`. See [howto/navigation-mobile-fit.md](howto/navigation-mobile-fit.md#page-layout-at-phone-width).
- **Merged late, after main moved on.** The phone layout branch was merged after main had taken several other Automaton merges, so it was brought up to date with main and the result re-checked, and its test was then updated so it fails if the change is lost (`internal/server/web/app-phone-layout-consistency.test.js`, plus the Projects phone overflow test).
- **Conflicts resolved in the merge.** Six files conflicted and were resolved by keeping both sides: `CHANGELOG.md`, `docs/datawatch-definitions.md`, `docs/howto/README.md`, `docs/operations.md`, `internal/server/web/app.js` and `internal/server/web/style.css`. Read these once more: the shared `phone-page` class is still on every page root in `app.js`, the phone rules in `style.css` are present once and not doubled, and the other sides' entries in the four text files are all still there.
- **Page checks on a phone.** Hard refresh first so the browser loads the current `style.css` and `app.js`. At 360, 390 and 412 px check each page: Sessions, each Automata sub-tab (Projects, Automation, Automata, Events, Templates), Alerts, Observer, Dashboard and Settings. On each, confirm the same side margins as Sessions, full-width cards, no sideways page scroll, and a tab strip that scrolls on its own line. On the Dashboard confirm the counters wrap with each value whole, the burn-rate line sits on its own line and the cards fill one column. Then compare against desktop width and confirm it looks as before.
- **Docs re-read after the merge.** The navigation, dashboard, Sessions tiles and grouping, how-to index and definitions pages read correctly; the Dashboard phone section was brought in line with the shared layout.

### Supervisor fresh sessions

A supervisor session is replaced by a fresh one when its context size or age
passes the per-project limit (`supervisor_fresh_sessions` in the config
reference). The order is fixed: start the new session with the handover,
confirm it answers, end the old one. The restart is recorded step by step, so
a daemon stop mid-restart resumes from the recorded step and never starts a
second session; a new session that never answers fails the restart, leaves the
old session running and raises an alert. A failed spawn schedule alerts you and
starts a supervisor. `supervisor-setup run` is idempotent and repairs a missing
schedule. Review after changes: the named model (Sonnet or Haiku only), promoted
`standing_rule` commits, filed `product_defect` Automata, and any
`correction.repeated` finding. See
[howto/supervisor-fresh-sessions](howto/supervisor-fresh-sessions.md).
---

## Standard-task packs: what is wired and what is not

Packs are installable, versioned folders of standard tasks and Automaton templates. The
rules are described in [howto/automata-standard-tasks.md](howto/automata-standard-tasks.md#managing-packs-on-each-surface);
this section is the operator checklist for the state of the code today.

**Config (`packs`).** `packs.enabled` (default `false`) and `packs.active` (default
`["builtin"]`) are read from the config file and are settable through
`PUT /api/packs/config`, the `packs_setting_set` MCP tool, `datawatch packs enable|disable`,
the `packs setting` chat command and the web Settings > General > Standard task packs
card. Every write is validated: `packs.active` is refused (400) when it holds an empty
name, a repeat or a name that is neither `builtin` nor installed, and switching `enabled`
from off to on is refused (409) when no skills registry source is connected and enabled
("packs need at least one connected skills registry source; connect one in the skills
registry settings"). A hand edit of the config file skips both checks. Turning packs on
changes no task by itself yet (see "Not wired yet").

**Which list applies (`packs.ActivePacks`).** With `packs.enabled: false` the answer is
`["builtin"]`. With it on, the first non-empty list of Automaton, project, global
(`packs.active`) is used, never merged; all empty gives `["builtin"]`. An Automaton's
own list is the `packs` field, set through `SetPacks` (trimmed, unique, order kept). No
surface sets it yet, and the project config entry has no `packs` key, so a per-project
list is not available.

**Install root and trust file.** The install root is `<data dir>/packs`. Packs install
to `<name>/<version>/` inside it, and `trust.json` (acceptance records) and `inputs.json`
(saved pack inputs) sit beside them. A missing trust file means no records. A corrupt file
is an error, not an empty store, so it is never silently ignored. **Include the install
root in any backup you take of the data folder.** Removing a pack deletes that version's
folder and trust record only; it leaves `packs.active`, Automata, tasks and traces alone.

**Registry flags.** Two flags on a skills registry source matter to packs, and both are
in the registry store: `first_party` (set on the community registry by default) and
`auto_accept_packs` (off by default). Auto-accept only ever records a version whose diff
adds no tool, script or file scope; a widening version waits for an operator acceptance.

**Working now:** list, install, accept and remove, the setting (with its checks) and
inputs, on REST, MCP, CLI and chat; the web has the setting and inputs fields, plus the
Packs sub-tab shell (enabled state, Enable link, registry link). Every
write needs the config-write permission (also over federation).

**Not wired yet (flag before relying on packs):**

1. The resolver is not given `packs.ActivePacks`, so `packs.active` and installed packs do
   not yet change the standard-task list, and the Automaton `packs` field is stored but
   nothing reads it when tasks are resolved.
2. The first-party acceptance, version-diff and auto-accept functions have no daemon
   caller. A first-party source is never accepted in practice until a caller registers it.
3. The web shows no installed-pack list, install, accept or remove, and its inputs form has
   no Automaton level. The Packs sub-tab has install/accept, change-summary, auto-accept
   switch and usage-table scripts, but its shell renders none of them, and the usage script
   is not loaded by the page.
4. Remove does not drop the pack from `packs.active`; the next write of the list is
   refused until the name is taken out.
5. The datawatch app (Android and iPhone) does not show packs.
6. The pack attribution read side is partly wired, and no writer is wired. Trace
   roll-ups group by `pack_name` and `pack_version`, and the audit query accepts a
   `pack_name` filter. The trace `pack` parameter that the MCP tools send is ignored by
   the REST routes. The per-pack usage summary (`packs.UsageByPack`) and the cost
   report's pack breakdown are not called by any surface. `GET /api/packs/usage`, which
   the Packs sub-tab's usage script reads, is not a registered route.

**Pack inputs.** `packs.ResolveInputs` resolves each declared input in the order
Automaton, project, global, then the declared default; a required input with no value is
an error. A secret input accepts only a `${secret:NAME}` vault reference
(`packs.CheckSecretInput`), and `packs.RedactInputs` masks any other secret value as
`***`. A daemon-run standard task stores its redacted inputs as `pack_inputs` when it is
created and keeps them for life. Inputs can now be saved at the global, project and
Automaton levels (replacing that scope; names must be declared by the pack; a secret input
accepts only `${secret:NAME}`), but task creation passes no stored values, the built-in
pack declares none, so `pack_inputs` is empty today and a saved value changes nothing yet.
No secret value is ever stored on a task. Flag before relying on it. See
[howto/automata-standard-tasks.md](howto/automata-standard-tasks.md#pack-inputs-how-values-resolve-secrets-and-what-a-task-records).

**Pack attribution on a running daemon.** Nothing writes the pack name yet. The
`builtin` stamp helpers (`autonomous.StampBuiltinPack` and
`autonomous.BuiltinStandardTaskTraceEvent`) have no production caller, and no
production code writes a `pack_name` detail on an audit entry. So the audit `pack_name`
filter returns nothing, and trace roll-ups by `pack_name` show only unattributed events,
until a writer ships. Do not expect filtered audit results from it. Every existing event
and entry has no pack name and groups as unattributed. Query them with the trace
roll-up (`GET /api/trace/rollup?dimension=pack_name`) and the audit query
(`pack_name=<name>`) once a writer is wired. See
[howto/agent-tracing.md](howto/agent-tracing.md) and
[howto/automata-standard-tasks.md](howto/automata-standard-tasks.md#pack-attribution-traces-audit-and-cost).

**The `builtin` name and the fixture folders.** `builtin` means the task and template
definitions embedded in the binary from `internal/packs/builtinpacks/builtin/`. They are
embedded as data files and written out and loaded on first use, not read from an
install folder. The built-in standard-task list is produced by the pack resolver
(`packs.ResolveTaskList`) for the `feature` kind only; the apply step does not filter by
kind, so every Automaton kind receives the same list.

Two pack folders under `internal/packs/testdata/` are test data only and are not
embedded: `standard-tasks-pack/` (a copy of the standard tasks) and `fixture-one-kind/`
(one extra task for the `feature` kind, used to check the resolver's kind filter).
Nothing on a running daemon reads either folder, and the real standard-tasks pack comes
from the community registry, not from this repository.

**Review owed by the operator:** decide whether the per-project pack list is wanted and
where it lives (the config key was dropped); decide where the installed-pack list and the
install, accept and remove actions live in the web UI, and whether they need a parity
issue for the app; decide whether removing an active pack should refuse or update
`packs.active`; decide when task creation reads `inputs.json`; and confirm that a
first-party source's acceptance is taken at enable time (the planned behaviour). Also
decide whether the code comment on `PacksBuiltinName` (`internal/config/packs_config.go`),
which says the builtin pack "ships inside the binary", should name the compiled-in
task-template defaults explicitly; this docs set does not edit Go source.
