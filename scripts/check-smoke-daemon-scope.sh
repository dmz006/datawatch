#!/usr/bin/env bash
# check-smoke-daemon-scope.sh — release-smoke.sh must end only its own daemon:
# a signalled run inside a runner must leave the runner's daemon alive.
set -uo pipefail

REPO_DIR=$(cd "$(dirname "$0")/.." && pwd)
SCRATCH=$(mktemp -d "${TMPDIR:-/tmp}/smoke-daemon-scope.XXXXXX") || exit 1
FAILS=0

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; FAILS=$((FAILS + 1)); }
alive() {
  local st
  [[ -n "${1:-}" ]] || return 1
  st=$(sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | cut -c1)
  [[ -n "$st" && "$st" != Z ]]
}
wait_pidfile() {
  local i
  for i in $(seq 1 240); do
    [[ -s "$1" ]] && return 0
    sleep 0.5
  done
  return 1
}

cat > "$SCRATCH/fake-datawatch" <<'FAKE'
#!/usr/bin/env bash
echo $$ > "$FAKE_DW_PIDFILE"
exec python3 -c 'import time; time.sleep(600)' "$@"
FAKE
chmod +x "$SCRATCH/fake-datawatch"

SMOKE_ENV=(
  DW_SKIP_TIDY_CHECK=1 DW_SKIP_DOCS_CHECK=1 DW_SKIP_INTERNAL_REFS_CHECK=1
  DW_SKIP_LOCAL_LEAKS_CHECK=1 DW_SKIP_VERSION_BUMP_CHECK=1
  DW_SKIP_DOCKERFILE_GO_VERSION_CHECK=1 DW_SKIP_UNSAFE_TMUX_CALLS_CHECK=1
  DW_SKIP_DOCS_AS_MCP_CHECK=1
  DATAWATCH_BIN="$SCRATCH/fake-datawatch"
)

echo "== standalone run: no daemon state inherited =="
(
  unset TD_STATE_DIR TD_OWNER
  export FAKE_DW_PIDFILE="$SCRATCH/standalone.pid"
  env -u TMUX -u TMUX_TMPDIR "${SMOKE_ENV[@]}" bash "$REPO_DIR/scripts/release-smoke.sh" \
    >"$SCRATCH/standalone.log" 2>&1
)
if wait_pidfile "$SCRATCH/standalone.pid"; then
  if alive "$(cat "$SCRATCH/standalone.pid")"; then
    fail "standalone: its fake daemon $(cat "$SCRATCH/standalone.pid") survived the run"
  else
    pass "standalone: its fake daemon ended with the run"
  fi
else
  fail "standalone: the smoke never started its daemon (see $SCRATCH/standalone.log)"
fi

echo "== nested run: runner holds its own daemon in the shared state dir =="
export TD_STATE_DIR="$SCRATCH/runner-state"
mkdir -p "$TD_STATE_DIR"
# shellcheck source=/dev/null
source "$REPO_DIR/scripts/test-daemon-lib.sh"
td_install_traps "$@"
python3 -c 'import time; time.sleep(600)' "$SCRATCH/sentinel.yaml" &
SENTINEL=$!
td_track_pid "$SENTINEL" "$SCRATCH/sentinel.yaml"

export FAKE_DW_PIDFILE="$SCRATCH/nested.pid"
env -u TMUX -u TMUX_TMPDIR "${SMOKE_ENV[@]}" bash "$REPO_DIR/scripts/release-smoke.sh" \
  >"$SCRATCH/nested.log" 2>&1 &
NESTED=$!
if wait_pidfile "$SCRATCH/nested.pid"; then
  kill -TERM "$NESTED" 2>/dev/null || true
else
  fail "nested: the smoke never started its daemon (see $SCRATCH/nested.log)"
fi
wait "$NESTED" 2>/dev/null
if [[ -s "$SCRATCH/nested.pid" ]] && alive "$(cat "$SCRATCH/nested.pid")"; then
  fail "nested: its own fake daemon $(cat "$SCRATCH/nested.pid") survived the signal"
else
  pass "nested: its own fake daemon ended on the signal"
fi
if alive "$SENTINEL"; then
  pass "nested: the runner's daemon $SENTINEL survived the smoke run"
else
  fail "nested: the runner's daemon $SENTINEL was ended by the smoke run"
fi

td_stop_one "$SENTINEL" >/dev/null 2>&1 || true
rm -rf "$SCRATCH"

echo "Summary: $FAILS fail"
[[ $FAILS -eq 0 ]]
