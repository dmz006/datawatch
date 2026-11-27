#!/usr/bin/env bash
# scripts/restart-matrix/states-planning.sh — restart matrix, planning paths.
#
# Planning by a terminal-session planner, which is how Claude and pi plan. The
# fake shell backend plays the planner and the plan review, as it plays every
# role (see rm_write_fake_backend in lib.sh). Same protocol and record format as
# states-session.sh.
#
#   planning-done-while-down  the planner writes its plan while no daemon runs
#   planning-cut-off          the planner dies while no daemon runs and leaves a
#                             half-written plan file
#   planning-between-rounds   the plan checks asked for a second planner round,
#                             which waits in the queue
#   planning-repeated         four restarts, each of which loses the planner
#   plan-review-running       the plan is saved and its review is still running
#   random-moments            one Automaton from planning to completion, with the
#                             daemon restarted at random moments (RM_SEED)
#
# Planning on a direct model backend is not covered: it is not an approved way
# to plan.
#
# Usage:
#   scripts/restart-matrix/states-planning.sh [--strict] [--only NAME[,NAME]] [--list] [--keep]

set -uo pipefail
unset TMUX TMUX_TMPDIR # an ambient multiplexer never leaks into the sandbox

PL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
. "$PL_DIR/lib.sh"
# shellcheck source=states-session.sh
. "$PL_DIR/states-session.sh" # sc_* helpers
# shellcheck source=states-other.sh
. "$PL_DIR/states-other.sh" # ot_* helpers

PL_ALL_STATES=(planning-done-while-down planning-cut-off planning-between-rounds planning-repeated plan-review-running random-moments)

# ------------------------------------------------------------------ helpers ----

# pl_watch_start PRD — records every status PRD takes, so a state can tell that
# it never left the planning path for draft, failed, blocked or held.
pl_watch_start() {
  PL_SEEN="$RM_SB/status.seen"
  : >"$PL_SEEN"
  (
    local last="" cur
    while [[ ! -e "$RM_SB/watch.stop" && -d "$RM_SB" ]]; do
      cur="$(rm_prd_status "$1" 2>/dev/null)"
      if [[ -n "$cur" && "$cur" != "$last" ]]; then
        echo "$cur" >>"$PL_SEEN"
        last="$cur"
      fi
      sleep 0.5
    done
  ) &
  PL_WATCH_PID=$!
}

pl_watch_stop() {
  : >"$RM_SB/watch.stop"
  wait "$PL_WATCH_PID" 2>/dev/null || true
}

# pl_check_never_set_back — fails when the Automaton was ever failed, held,
# blocked or sent back to draft after planning began.
pl_check_never_set_back() {
  local bad
  bad="$(awk '/^planning$/ {began = 1} began && /^(draft|failed|held|blocked|cancelled)$/' "$PL_SEEN" | paste -sd, -)"
  rm_check "never_failed_or_set_back" "$([[ -z "$bad" ]] && echo 0 || echo 1)" "statuses seen: $(paste -sd, - <"$PL_SEEN")"
}

pl_story_count() { rm_prd_json "$1" | jq -r '[(.prd // .).stories[]?] | length' 2>/dev/null; }

pl_planned() { sc_prd_status_in "$1" needs_review approved; }

# pl_planner_tmux PRD — the multiplexer session of PRD's recorded planner.
pl_planner_tmux() {
  local id
  id="$(rm_prd_json "$1" | jq -r '(.prd // .).planner_session_id // empty')"
  [[ -n "$id" ]] || return 1
  rm_session_rows | jq -r --arg id "$id" '[.[]? | select(.id == $id or .full_id == $id) | .tmux_session][0] // empty'
}

# pl_end_planner — ends the one sandbox session named in PL_PLANNER_TMUX, as a
# crash of that planner would. Runs while the daemon is down.
pl_end_planner() {
  [[ -n "${PL_PLANNER_TMUX:-}" ]] && rm_tmux kill-session -t "=$PL_PLANNER_TMUX" 2>/dev/null
  return 0
}

# pl_cut_off_planner — ends the planner and leaves a half-written plan behind.
pl_cut_off_planner() {
  pl_end_planner
  printf '%s' '{"title":"matrix plan","stories":[{"title":"matrix story","tasks":[{"ti' >"$PL_OUTPUT"
}

pl_findings_rounds() { grep -c 'findings=1' "$RM_CTRL/planner.starts" 2>/dev/null || echo 0; }

# pl_restart LABEL — before snapshot, restart, immediate-after snapshot.
pl_restart() { sc_restart_with_snapshots "$1"; }

pl_end() { # LABEL
  sc_finish "$1"
  pl_watch_stop
  sc_common_criteria "$SC_BEFORE" "$SC_AFTER_RESTART" "$SC_FINAL"
}

# pl_start_planning NAME DELAY — sandbox, one Automaton, planner running.
pl_start_planning() {
  local name="$1"
  sc_boot "$name"
  echo "$2" >"$RM_CTRL/planner_delay"
  sc_prd_new verify/quick.sh || { sc_abort_state "$name" "could not create the PRD"; return 1; }
  pl_watch_start "$SC_PRD"
  sc_plan_start
  rm_wait_until 90 sc_ctrl_at_least planner.starts 1 || {
    sc_abort_state "$name" "the planner session never started (PRD status: $(rm_prd_status "$SC_PRD"))"
    return 1
  }
  rm_wait_until 20 pl_planner_tmux "$SC_PRD"
  sleep 2 # the daemon records the planner just after it starts
  PL_PLANNER_TMUX="$(pl_planner_tmux "$SC_PRD")"
  [[ -n "$PL_PLANNER_TMUX" ]] || { sc_abort_state "$name" "the PRD records no planner session"; return 1; }
}

# ------------------------------------------------------------------ states ----

state_planning_done_while_down() {
  local name=planning-done-while-down
  rm_state_begin "$name" "the planner writes its plan while no daemon runs"
  pl_start_planning "$name" 15 || return
  RM_DOWNTIME=20 pl_restart "$name" || { sc_abort_state "$name" "sandbox daemon did not come back"; return; }
  rm_wait_until 90 pl_planned "$SC_PRD"
  pl_end "$name"
  rm_check "plan_written_while_down" "$(sc_ctrl_at_least planner.done 1 && echo 0 || echo 1)" "planner finished: $(rm_ctrl_count planner.done) time(s)"
  rm_check "plan_completes_unaided" "$(pl_planned "$SC_PRD" && echo 0 || echo 1)" "PRD status: $(rm_prd_status "$SC_PRD")"
  rm_check "planner_not_redone" "$([[ "$(rm_ctrl_count planner.starts)" == 1 ]] && echo 0 || echo 1)" "planner starts: $(rm_ctrl_count planner.starts)"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL"
}

state_planning_cut_off() {
  local name=planning-cut-off
  rm_state_begin "$name" "the planner dies while no daemon runs and leaves a half-written plan file"
  pl_start_planning "$name" 45 || return
  PL_OUTPUT="$(rm_prd_json "$SC_PRD" | jq -r '(.prd // .).planner_output_file // empty')"
  [[ "$PL_OUTPUT" == /* ]] || PL_OUTPUT="$RM_PROJECT/$PL_OUTPUT"
  echo 2 >"$RM_CTRL/planner_delay"
  RM_WHILE_DOWN=pl_cut_off_planner pl_restart "$name" || { sc_abort_state "$name" "sandbox daemon did not come back"; return; }
  rm_wait_until 120 pl_planned "$SC_PRD"
  pl_end "$name"
  rm_check "interrupted_planning_started_again" "$([[ "$(rm_ctrl_count planner.starts)" == 2 ]] && echo 0 || echo 1)" "planner starts: $(rm_ctrl_count planner.starts) (the lost one and one new one)"
  rm_check "plan_completes_unaided" "$(pl_planned "$SC_PRD" && echo 0 || echo 1)" "PRD status: $(rm_prd_status "$SC_PRD")"
  rm_check "plan_is_whole" "$([[ "$(pl_story_count "$SC_PRD")" == 1 ]] && echo 0 || echo 1)" "stories stored: $(pl_story_count "$SC_PRD")"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL"
}

# A plan the lint refuses, a second round that has to wait, and a restart during
# the wait: the failure seen on 2026-11-19. A usage back-off set while round 1
# runs holds round 2 in the queue, where a full capacity pool held it then.
state_planning_between_rounds() {
  local name=planning-between-rounds rounds_before
  rm_state_begin "$name" "the plan checks asked for a second planner round, which waits in the queue"
  export RM_LINT_ENFORCE=1
  sc_boot "$name"
  unset RM_LINT_ENFORCE
  echo 12 >"$RM_CTRL/planner_delay"
  sc_prd_new verify/quick.sh || { sc_abort_state "$name" "could not create the PRD"; return; }
  # The first plan runs the hosting CLI, which the lint refuses.
  jq '.stories[0].tasks[0].spec = "Open the PR with gh pr create after the checks pass"' "$RM_CTRL/plan.json" >"$RM_CTRL/plan.unchecked.json"
  pl_watch_start "$SC_PRD"
  sc_plan_start
  rm_wait_until 90 sc_ctrl_at_least planner.starts 1 || { sc_abort_state "$name" "the planner session never started"; return; }
  rm_api POST /api/usage-backoff '{"backend":"shell","minutes":30,"reason":"restart matrix: hold the second round"}' >/dev/null
  rm_wait_until 60 sc_ctrl_at_least planner.done 1 || { sc_abort_state "$name" "round 1 never finished"; return; }
  sleep 6 # the daemon reads round 1 and queues round 2
  rounds_before="$(rm_ctrl_count planner.starts)"
  rm_check "second_round_is_waiting" "$([[ "$rounds_before" == 1 && "$(rm_prd_status "$SC_PRD")" == planning ]] && echo 0 || echo 1)" "planner rounds started: $rounds_before; status: $(rm_prd_status "$SC_PRD")"

  echo 2 >"$RM_CTRL/planner_delay"
  pl_restart "$name" || { sc_abort_state "$name" "sandbox daemon did not come back"; return; }
  sleep 6
  rm_api DELETE /api/usage-backoff '{"backend":"shell"}' >/dev/null
  rm_wait_until 180 pl_planned "$SC_PRD"
  pl_end "$name"
  rm_check "plan_completes_unaided" "$(pl_planned "$SC_PRD" && echo 0 || echo 1)" "PRD status: $(rm_prd_status "$SC_PRD")"
  rm_check "finished_round_not_redone" "$([[ "$(rm_ctrl_count planner.starts)" == 2 ]] && echo 0 || echo 1)" "planner rounds: $(rm_ctrl_count planner.starts) (round 1 and round 2, once each)"
  rm_check "next_round_carries_findings" "$([[ "$(sed -n 2p "$RM_CTRL/planner.starts")" == *findings=1* ]] && echo 0 || echo 1)" "round after the restart: $(sed -n 2p "$RM_CTRL/planner.starts")"
  rm_check "refused_plan_not_saved" "$(rm_prd_json "$SC_PRD" | grep -q 'gh pr create after the checks' && echo 1 || echo 0)" "the stored plan is the checked one"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL"
}

state_planning_repeated() {
  local name=planning-repeated i starts
  rm_state_begin "$name" "four restarts in a row, each of which loses the planner"
  pl_start_planning "$name" 120 || return
  for i in 1 2 3 4; do
    starts="$(rm_ctrl_count planner.starts)"
    ((i == 4)) && echo 2 >"$RM_CTRL/planner_delay"
    RM_WHILE_DOWN=pl_end_planner pl_restart "$name" || { sc_abort_state "$name" "sandbox daemon did not come back (restart $i)"; return; }
    if ! rm_wait_until 90 sc_ctrl_at_least planner.starts $((starts + 1)); then
      pl_watch_stop
      sc_abort_state "$name" "no new planner after restart $i (PRD status: $(rm_prd_status "$SC_PRD"))"
      return
    fi
    ((i == 4)) && break
    sleep 3
    PL_PLANNER_TMUX="$(pl_planner_tmux "$SC_PRD")"
  done
  rm_wait_until 90 pl_planned "$SC_PRD"
  pl_end "$name"
  rm_check "plan_completes_unaided" "$(pl_planned "$SC_PRD" && echo 0 || echo 1)" "PRD status after 4 restarts: $(rm_prd_status "$SC_PRD")"
  rm_check "one_new_planner_per_restart" "$([[ "$(rm_ctrl_count planner.starts)" == 5 ]] && echo 0 || echo 1)" "planner starts: $(rm_ctrl_count planner.starts)"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL"
}

pl_approve() { rm_api POST "/api/autonomous/prds/$1/approve" '{"actor":"restart-matrix","note":"sandbox run"}'; }

state_plan_review_running() {
  local name=plan-review-running early
  rm_state_begin "$name" "the plan is saved and its review is still running"
  export RM_PLAN_REVIEW=1
  sc_boot "$name"
  unset RM_PLAN_REVIEW
  echo 2 >"$RM_CTRL/planner_delay"
  echo 40 >"$RM_CTRL/guardrail_delay"
  sc_prd_new verify/quick.sh || { sc_abort_state "$name" "could not create the PRD"; return; }
  pl_watch_start "$SC_PRD"
  sc_plan_start
  rm_wait_until 120 sc_ctrl_at_least guardrail.starts 1 || { sc_abort_state "$name" "the plan review never started (PRD status: $(rm_prd_status "$SC_PRD"))"; return; }
  sleep 3
  pl_restart "$name" || { sc_abort_state "$name" "sandbox daemon did not come back"; return; }
  early="$(pl_approve "$SC_PRD")"
  rm_check "unchecked_plan_not_approvable" "$(sc_prd_status_in "$SC_PRD" approved running completed && echo 1 || echo 0)" "approve right after the restart answered: $(head -c 220 <<<"$early")"
  local t=0
  while ((t < 150)) && ! rm_prd_json "$SC_PRD" | jq -e '(.prd // .).plan_review | .ok == true' >/dev/null 2>&1; do
    sleep 2
    t=$((t + 2))
  done
  pl_end "$name"
  rm_check "review_finishes_after_restart" "$(rm_prd_json "$SC_PRD" | jq -e '(.prd // .).plan_review | .ok == true' >/dev/null 2>&1 && echo 0 || echo 1)" "review: $(rm_prd_json "$SC_PRD" | jq -c '(.prd // .).plan_review | {ok, pending, reviewer_failed, summary}' 2>/dev/null)"
  rm_check "planner_not_redone" "$([[ "$(rm_ctrl_count planner.starts)" == 1 ]] && echo 0 || echo 1)" "planner starts: $(rm_ctrl_count planner.starts)"
  rm_check "review_not_run_twice" "$([[ "$(rm_ctrl_count guardrail.starts)" == 1 ]] && echo 0 || echo 1)" "review sessions started: $(rm_ctrl_count guardrail.starts)"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL"
}

state_random_moments() {
  local name=random-moments seed="${RM_SEED:-$RANDOM}" i wait_s downs="" ran=0
  rm_state_begin "$name" "one Automaton from planning to completion, restarted at random moments (RM_SEED=$seed)"
  RANDOM=$seed
  sc_boot "$name"
  echo 12 >"$RM_CTRL/planner_delay"
  echo 20 >"$RM_CTRL/worker_ticks"
  echo 12 >"$RM_CTRL/verifier_delay"
  sc_prd_new || { sc_abort_state "$name" "could not create the PRD"; return; }
  pl_watch_start "$SC_PRD"
  sc_plan_start
  rm_wait_until 90 sc_ctrl_at_least planner.starts 1 || { sc_abort_state "$name" "the planner session never started"; return; }
  SC_BEFORE="$RM_SNAP/$name.before.json"
  rm_snapshot "$name-before" "$SC_PRD" "$SC_BEFORE"
  for i in $(seq 1 "${RM_RANDOM_RESTARTS:-6}"); do
    wait_s=$((2 + RANDOM % 14))
    sleep "$wait_s"
    # the operator's one step: approve the finished plan and start it
    if ((!ran)) && pl_planned "$SC_PRD"; then
      ot_run "$SC_PRD"
      ran=1
      sleep $((RANDOM % 6))
    fi
    sc_task_status_in "$SC_PRD" completed && break
    downs+="${downs:+ }+${wait_s}s:$(rm_prd_status "$SC_PRD")/$(rm_task_field "$SC_PRD" status)"
    rm_daemon_restart || { sc_abort_state "$name" "sandbox daemon did not come back (restart $i)"; return; }
  done
  if ((!ran)); then
    rm_wait_until 180 pl_planned "$SC_PRD" && ot_run "$SC_PRD"
  fi
  sc_wait_settled "$SC_PRD" worker.done 300
  SC_AFTER_RESTART="$RM_SNAP/$name.after-restart.json"
  rm_snapshot "$name-after-restart" "$SC_PRD" "$SC_AFTER_RESTART"
  pl_end "$name"
  rm_check "completes_unaided" "$(sc_task_status_in "$SC_PRD" completed && echo 0 || echo 1)" "task status: $(rm_task_field "$SC_PRD" status); restarts at: ${downs:-none}"
  rm_check "planner_ran_once" "$([[ "$(rm_ctrl_count planner.starts)" == 1 ]] && echo 0 || echo 1)" "planner starts: $(rm_ctrl_count planner.starts)"
  rm_check "worker_ran_once" "$([[ "$(rm_ctrl_count worker.starts)" == 1 ]] && echo 0 || echo 1)" "worker starts: $(rm_ctrl_count worker.starts)"
  rm_check "verifier_ran_once" "$([[ "$(rm_ctrl_count verifier.starts)" == 1 ]] && echo 0 || echo 1)" "verifier starts: $(rm_ctrl_count verifier.starts)"
  pl_check_never_set_back
  rm_state_end "$SC_BEFORE" "$SC_FINAL" "seed $seed; restarts at: ${downs:-none}"
}

# --------------------------------------------------------------------- main ----

pl_main() {
  local strict=0 only="" list=0 arg s known states=()
  while (($#)); do
    arg="$1"
    shift
    case "$arg" in
      --strict) strict=1 ;;
      --keep) export RM_KEEP=1 ;;
      --list) list=1 ;;
      --only) only="${1:-}"; shift || true ;;
      --only=*) only="${arg#--only=}" ;;
      -h | --help) sed -n '2,/^$/p' "${BASH_SOURCE[0]}" | sed -E 's/^# ?//'; return 0 ;;
      *) rm_die "unknown argument: $arg (try --help)" ;;
    esac
  done
  if ((list)); then
    printf '%s\n' "${PL_ALL_STATES[@]}"
    return 0
  fi
  export RM_MODE=measure
  ((strict)) && RM_MODE=strict
  if [[ -n "$only" ]]; then
    IFS=, read -r -a states <<<"$only"
    for s in "${states[@]}"; do
      known=0
      for arg in "${PL_ALL_STATES[@]}"; do [[ "$s" == "$arg" ]] && known=1; done
      ((known)) || rm_die "unknown state: $s (known: ${PL_ALL_STATES[*]})"
    done
  else
    states=("${PL_ALL_STATES[@]}")
  fi
  rm_require_tools
  rm_init_root
  rm_install_traps # EXIT/INT/TERM/HUP — the sandbox is ended on every exit path
  printf 'restart matrix, planning states (%s mode), records: %s\n' "$RM_MODE" "$RM_REC"
  for s in "${states[@]}"; do
    "state_${s//-/_}"
    [[ -n "${RM_SB:-}" && -d "$RM_SB" ]] && : >"$RM_SB/watch.stop"
    rm_sandbox_finish
  done
  rm_write_summary
  if ((strict)) && (($(rm_total_failures) > 0)); then
    return 1
  fi
  return 0
}

# Run only when executed; sourcing this file just defines the scenarios.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  pl_main "$@"
  exit $?
fi
