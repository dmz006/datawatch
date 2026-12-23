#!/usr/bin/env bash

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
SANDBOX_LIB="${SANDBOX_LIB:-scripts/lib/sandbox.sh}"
[[ -f "$SANDBOX_LIB" ]] || { echo "FAIL helper source missing: $SANDBOX_LIB" >&2; exit 1; }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT INT TERM

mkdir -p "$WORK/bin" "$WORK/home/.datawatch/tmux/below" "$WORK/systmp/tmux-1000" "$WORK/a" "$WORK/b"
CALLS="$WORK/calls.log"
ERRLOG="$WORK/err.log"
cat >"$WORK/bin/tmux" <<STUB
#!/bin/sh
printf '%s\n' "TMUX=\${TMUX-unset} \$*" >> "$CALLS"
case " \$* " in *" has-session "*) exit 1 ;; esac
exit 0
STUB
chmod 755 "$WORK/bin/tmux"

export PATH="$WORK/bin:$PATH"
export HOME="$WORK/home"
export TMPDIR="$WORK/systmp"
unset TMUX TMUX_PANE

source "$SANDBOX_LIB"

if [[ "$(command -v tmux)" != "$WORK/bin/tmux" ]]; then
    echo "FAIL the stand-in is not the first tmux on PATH; refusing to run" >&2
    exit 1
fi

FAILS=0
SEEN=0
fail() { echo "  FAIL $1" >&2; FAILS=$((FAILS + 1)); }

report() {
    if ((FAILS == SEEN)); then echo "  ok $1"; fi
    SEEN=$FAILS
}

run_helper() {
    : >"$CALLS"
    set +e
    ("$@") >/dev/null 2>"$ERRLOG"
    RC=$?
    set -e
    ERR="$(cat "$ERRLOG")"
    CALLED="$(cat "$CALLS")"
}

expect_passed() {
    local label="$1" want="$2"; shift 2
    run_helper "$@"
    [[ $RC -eq 0 ]] || fail "$label: exit $RC, want 0 ($ERR)"
    [[ "$CALLED" == "$want" ]] || fail "$label: tmux got '$CALLED', want '$want'"
}

expect_refused() {
    local label="$1" message="$2"; shift 2
    run_helper "$@"
    [[ $RC -ne 0 ]] || fail "$label: exit 0, want refusal"
    [[ -z "$CALLED" ]] || fail "$label: reached tmux ($CALLED)"
    [[ "$ERR" == *"sandbox.sh: refused: $message"* ]] || fail "$label: no refusal message ($ERR)"
}

A="$WORK/a"
PIN="TMUX=unset -S $A/tmux-$(id -u)/default"
START_CALLS="$PIN has-session -t s1
$PIN new-session -d -s s1 -c $A"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": only against an explicit throwaway socket.
expect_passed "start" "$START_CALLS" sandbox_tmux_start "$A" s1
report "(1) start addresses only its own scratch socket"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": never kill-server except against an explicit throwaway socket.
expect_passed "stop server" "$PIN kill-server" sandbox_tmux_stop_server "$A"
report "(2) stop_server kills only the server on its own scratch socket"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": only against an explicit throwaway socket.
expect_passed "stop session" "$PIN kill-session -t s1" sandbox_tmux_stop_session "$A" s1
report "(3) stop_session kills only the named session on its own scratch socket"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": only against an explicit throwaway socket.
expect_passed "sessions" "$PIN list-sessions" sandbox_tmux_sessions "$A"
report "(4) sessions lists only its own scratch socket"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": tmux prefers TMUX when it is set, so it can still reach the live server.
(
    export TMUX="$WORK/live/default,1,0"
    expect_passed "start with TMUX set" "$START_CALLS" sandbox_tmux_start "$A" s1
    expect_passed "stop server with TMUX set" "$PIN kill-server" sandbox_tmux_stop_server "$A"
    expect_passed "stop session with TMUX set" "$PIN kill-session -t s1" sandbox_tmux_stop_session "$A" s1
    expect_passed "sessions with TMUX set" "$PIN list-sessions" sandbox_tmux_sessions "$A"
    exit $((FAILS - SEEN))
) && INHERITED=0 || INHERITED=$?
FAILS=$((FAILS + INHERITED))
report "(5) an inherited TMUX never reaches tmux"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": only against an explicit throwaway socket.
for dir in "" "$WORK/absent" "$HOME/.datawatch/tmux" "$HOME/.datawatch/tmux/below" "$TMPDIR" "$TMPDIR/tmux-1000"; do
    expect_refused "start '$dir'" "" sandbox_tmux_start "$dir" s1
    expect_refused "stop server '$dir'" "" sandbox_tmux_stop_server "$dir"
    expect_refused "stop session '$dir'" "" sandbox_tmux_stop_session "$dir" s1
    expect_refused "sessions '$dir'" "" sandbox_tmux_sessions "$dir"
done
report "(6) unsafe folders are refused before tmux is called"

# Source: docs/testing.md, "tmux Safety Rules for Tests and Scripts": only against an explicit throwaway socket.
expect_refused "start without a session" "usage: sandbox_tmux_start <dir> <session>" sandbox_tmux_start "$A"
expect_refused "stop session without a session" "usage: sandbox_tmux_stop_session <dir> <session>" sandbox_tmux_stop_session "$A"
report "(7) a missing session name is refused before tmux is called"

if ((FAILS > 0)); then
    echo "sandbox_helpers_scoped_regression: $FAILS failure(s)" >&2
    exit 1
fi
echo "sandbox_helpers_scoped_regression: ok"
