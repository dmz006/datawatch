# scripts/restart-matrix/lib-service.sh — the real service layout, sourced by
# lib.sh when RM_LAYOUT=service. The sandbox daemon runs as its own TRANSIENT
# user unit and its multiplexer server as another, the layout the installed
# service uses, so a restart is what the service manager really does.
#
# What it makes, per sandbox, and nothing else:
#   dwrs-<id>-tmux.service  a multiplexer server on the sandbox socket
#   dwrs-<id>-d.service     the sandbox binary on the sandbox config
# No unit file is written. Each unit carries its own memory, processor, task and
# run-time limits (a unit does not inherit the caller's), and the operator's data
# folder is made inaccessible to it (RM_PROTECT_DIR). Both units are stopped by
# exact name on every exit path and then verified gone.
#
# RM_KILL_MODE is the unit's KillMode. RM_STOP_SIGNAL=TERM is the service
# manager's restart; KILL kills the daemon (the whole unit under control-group)
# and Restart=on-failure brings it back. States that change the world while the
# daemon is down are not available here: a transient unit is gone once stopped.

RM_UNIT_RUNTIME_SEC="${RM_UNIT_RUNTIME_SEC:-900}"
RM_PROTECT_DIR="${RM_PROTECT_DIR:-$HOME/.datawatch}"

rm_unit_base() {
  local id
  id="$(printf '%s-%s' "${RM_ROOT##*/}" "${RM_SB##*/}" | tr -cd 'A-Za-z0-9-')"
  printf 'dwrs-%s' "$id"
}

# rm_unit_check UNIT — only units this harness named may ever be touched.
rm_unit_check() { [[ "$1" =~ ^dwrs-[A-Za-z0-9-]+(-d|-tmux)\.service$ ]] || rm_die "refusing to touch unit '$1'"; }

rm_unit_prop() { systemctl --user show -p "$2" --value "$1" 2>/dev/null; }

rm_unit_limits() {
  printf '%s\n' -p MemoryMax=4G -p MemorySwapMax=0 -p CPUQuota=200% -p TasksMax=600 \
    -p "RuntimeMaxSec=$RM_UNIT_RUNTIME_SEC" -p "InaccessiblePaths=-$RM_PROTECT_DIR" \
    -p IPAddressDeny=any -p IPAddressAllow=localhost
}

rm_unit_main_is_new() { # UNIT OLD_PID
  local now
  now="$(rm_unit_prop "$1" MainPID)"
  [[ -n "$now" && "$now" != 0 && "$now" != "$2" ]]
}

rm_launch_daemon() {
  local bin base unit tmux_unit limits=()
  bin="$(rm_find_binary)"
  base="$(rm_unit_base)"
  unit="$base-d.service"
  tmux_unit="$base-tmux.service"
  rm_unit_check "$unit"
  rm_unit_check "$tmux_unit"
  RM_UNIT="$unit" # recorded first: a trap that fires mid-launch must still stop both
  RM_TMUX_UNIT="$tmux_unit"
  mapfile -t limits < <(rm_unit_limits)
  mkdir -p "$RM_SB/home"
  systemd-run --user --quiet --collect --unit="$tmux_unit" --service-type=forking "${limits[@]}" \
    --setenv=HOME="$RM_SB/home" --setenv=TMUX_TMPDIR="$RM_TMUX" --setenv=PATH=/usr/bin:/bin --setenv=SHELL=/bin/bash \
    /usr/bin/tmux new-session -d -s dwrs-keepalive || { rm_log "could not start $tmux_unit"; return 1; }
  systemd-run --user --quiet --collect --unit="$unit" --service-type=simple "${limits[@]}" \
    -p "KillMode=$RM_KILL_MODE" -p Restart=on-failure -p RestartSec=2 -p TimeoutStopSec=90 \
    -p "StandardOutput=append:$RM_DAEMON_LOG" -p "StandardError=append:$RM_DAEMON_LOG" \
    --setenv=HOME="$RM_SB/home" --setenv=TMUX_TMPDIR="$RM_TMUX" --setenv=PATH=/usr/bin:/bin --setenv=SHELL=/bin/bash \
    --setenv=DATAWATCH_CHANNEL_BIN="$RM_CHANNEL_STUB" \
    "$bin" --config "$RM_CONFIG" start --foreground || { rm_log "could not start $unit"; return 1; } # daemon-cleanup-ok: rm_install_traps (every state script, EXIT/INT/TERM/HUP) calls rm_sandbox_down below, which stops this unit by exact name; RuntimeMaxSec ends it regardless
  if ! rm_wait_until 45 rm_healthy; then
    rm_log "sandbox unit did not answer health: $(rm_unit_prop "$unit" ActiveState) $(rm_unit_prop "$unit" Result); log tail:"
    tail -20 "$RM_DAEMON_LOG" >&2
    return 1
  fi
  RM_DAEMON_PID="$(rm_unit_prop "$unit" MainPID)"
  echo "$RM_DAEMON_PID" >"$RM_PIDFILE"
  rm_check_token_enforced || { rm_log "the sandbox unit is not enforcing the server token"; return 1; }
}

rm_daemon_restart() {
  local pid="$RM_DAEMON_PID" t0=$SECONDS who=main
  [[ -z "${RM_DOWNTIME:-}${RM_WHILE_DOWN:-}" ]] || rm_die "this state needs the daemon held down: not available with RM_LAYOUT=service"
  rm_unit_check "$RM_UNIT"
  rm_verify_sandbox_pid "$pid" || rm_die "recorded pid '$pid' is not this sandbox's live daemon; refusing to restart it"
  RM_RESTART_OLD_PID="$pid"
  RM_RESTART_CHILDREN="$(rm_direct_children "$pid" | paste -sd' ' -)"
  case "$RM_STOP_SIGNAL" in
    TERM) systemctl --user restart "$RM_UNIT" || return 1 ;;
    KILL)
      [[ "$RM_KILL_MODE" == control-group ]] && who=all
      systemctl --user kill --kill-whom="$who" --signal=SIGKILL "$RM_UNIT" || return 1
      ;;
    *) rm_die "RM_STOP_SIGNAL must be TERM or KILL (got '$RM_STOP_SIGNAL')" ;;
  esac
  rm_wait_until 100 rm_unit_main_is_new "$RM_UNIT" "$pid" || { rm_log "the unit did not come back: $(rm_unit_prop "$RM_UNIT" ActiveState)"; return 1; }
  RM_RESTART_TERM_CLEAN=true
  kill -0 "$pid" 2>/dev/null && RM_RESTART_TERM_CLEAN=false
  rm_wait_until 45 rm_healthy || return 1
  rm_check_token_enforced || { rm_log "the restarted unit is not enforcing the server token"; return 1; }
  RM_DAEMON_PID="$(rm_unit_prop "$RM_UNIT" MainPID)"
  RM_RESTART_NEW_PID="$RM_DAEMON_PID"
  RM_RESTART_DOWN_SECONDS=$((SECONDS - t0))
  rm_log "sandbox unit restarted ($RM_STOP_SIGNAL, KillMode=$RM_KILL_MODE): pid $pid -> $RM_DAEMON_PID"
}

rm_unit_gone() { [[ "$(rm_unit_prop "$1" ActiveState)" =~ ^(inactive|failed|)$ ]]; }

rm_sandbox_down() {
  local s u
  if [[ -n "${RM_TMUX:-}" && -d "$RM_TMUX" ]]; then
    while IFS= read -r s; do
      [[ -n "$s" && "$s" != dwrs-keepalive ]] && rm_tmux kill-session -t "=$s" 2>/dev/null || true
    done < <(rm_tmux list-sessions -F '#{session_name}' 2>/dev/null)
  fi
  for u in "${RM_UNIT:-}" "${RM_TMUX_UNIT:-}"; do
    [[ -n "$u" ]] || continue
    rm_unit_check "$u"
    systemctl --user stop "$u" 2>/dev/null || true
    systemctl --user reset-failed "$u" 2>/dev/null || true
    rm_wait_until 30 rm_unit_gone "$u" || rm_log "WARNING: unit $u is still $(rm_unit_prop "$u" ActiveState)"
  done
  RM_UNIT=""
  RM_TMUX_UNIT=""
  rm_node_stub_stop
  RM_DAEMON_PID=""
}
