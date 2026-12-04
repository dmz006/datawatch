#!/usr/bin/env bash
# Restart while a fresh Claude worker is busy: its untyped task is paused, never delivered or complete.
# Throwaway daemon and multiplexer, a script stands in for Claude Code. Exit 0 pass, 1 fail, 2 skip.
set -uo pipefail
unset TMUX TMUX_TMPDIR

BIN="${DATAWATCH_BIN:-./datawatch}"
[[ -x "$BIN" ]] || { echo "SKIP: no datawatch binary at $BIN"; exit 2; }
BIN="$(cd "$(dirname "$BIN")" && pwd)/$(basename "$BIN")"
CHANNEL="${DATAWATCH_CHANNEL_BIN:-$(dirname "$BIN")/datawatch-channel}"
[[ -x "$CHANNEL" ]] || CHANNEL="$(command -v datawatch-channel || true)"
[[ -x "$CHANNEL" ]] || { echo "SKIP: no datawatch-channel binary beside the daemon or on PATH"; exit 2; }
for t in python3 tmux git curl jq; do
  command -v "$t" >/dev/null 2>&1 || { echo "SKIP: $t not found"; exit 2; }
done

BASE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/rcl.XXXXXX")" || exit 1
mkdir -p "$BASE_DIR"/{home,data,bin,tm,repos/web}
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
TOKEN=restart-claim-token
TASK="Add a line to README.md saying hello ZQCLAIM4417."
DPID=""
FAILS=0

cleanup() {
  [[ -n "$DPID" ]] && kill "$DPID" 2>/dev/null && wait "$DPID" 2>/dev/null
  local sock
  sock="$BASE_DIR/tm/tmux-$(id -u)/default"
  [[ -S "$sock" ]] && env -u TMUX tmux -S "$sock" kill-server 2>/dev/null
  rm -rf "$BASE_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; FAILS=$((FAILS + 1)); }

cat >"$BASE_DIR/bin/claude" <<'PY'
#!/usr/bin/env python3
import os, select, sys, time
if "--version" in sys.argv:
    print("2.1.335 (Claude Code)")
    sys.exit(0)
if sys.argv[1:2] == ["mcp"]:
    sys.exit(0)
base = os.environ["RCL_DIR"]
rule = "─" * 60
busy = ["● Stop hook feedback", "· Tinkering… (27s)", rule, "❯ ", rule,
        "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"]
done = ["  DATAWATCH_COMPLETE: startup check finished", rule, "❯ ", rule, "  ? for shortcuts"]
def draw(lines):
    sys.stdout.write("\x1b[2J\x1b[H" + "\r\n".join(lines) + "\r\n")
    sys.stdout.flush()
draw(busy)
finished = False
while True:
    if select.select([sys.stdin], [], [], 0.5)[0]:
        data = os.read(sys.stdin.fileno(), 4096)
        if data:
            open(base + "/typed.log", "ab").write(data)
    if not finished and os.path.exists(base + "/finish"):
        draw(done)
        finished = True
PY
chmod +x "$BASE_DIR/bin/claude"

git -C "$BASE_DIR/repos/web" init -q -b main
echo "a made-up repository" >"$BASE_DIR/repos/web/README.md"
git -C "$BASE_DIR/repos/web" add README.md
git -C "$BASE_DIR/repos/web" -c user.name=smoke -c user.email=smoke@example.invalid commit -qm start

cat >"$BASE_DIR/config.yaml" <<EOF
hostname: smoke
data_dir: $BASE_DIR/data
server:
    enabled: true
    host: 127.0.0.1
    port: $PORT
    token: $TOKEN
    allowed_project_roots: [$BASE_DIR/repos]
    tls: false
    tls_enabled: false
mcp:
    enabled: true
    sse_enabled: false
session:
    llm_backend: claude-code
    default_project_dir: $BASE_DIR/repos
    root_path: $BASE_DIR
    reconcile_on_startup: false
memory:
    enabled: false
autonomous:
    enabled: false
update:
    enabled: false
EOF

api() {
  curl -s --max-time 20 -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" "$@"
}
URL="http://127.0.0.1:$PORT"

start_daemon() {
  env -u TMUX -u TMUX_TMPDIR -u DATAWATCH_TOKEN -u DATAWATCH_SESSION_ID \
    HOME="$BASE_DIR/home" TMUX_TMPDIR="$BASE_DIR/tm" RCL_DIR="$BASE_DIR" \
    PATH="$BASE_DIR/bin:$PATH" DATAWATCH_CHANNEL_BIN="$CHANNEL" \
    "$BIN" --config "$BASE_DIR/config.yaml" start --foreground >>"$BASE_DIR/daemon.log" 2>&1 &
  DPID=$!
  for _ in $(seq 1 240); do
    api -f "$URL/api/sessions" >/dev/null 2>&1 && return 0
    kill -0 "$DPID" 2>/dev/null || break
    sleep 0.5
  done
  echo "FAIL: the sandbox daemon did not start: $(tail -3 "$BASE_DIR/daemon.log" | tr '\n' ' ')"
  exit 1
}

record() { api "$URL/api/sessions" | jq -c --arg id "$SID" '(if type=="array" then . else .sessions end)[] | select(.full_id==$id)'; }
paused() { api "$URL/api/schedules" | jq -e --arg id "$SID" '[(if type=="array" then . else .schedules end)[] | select(.session_id==$id and .not_typed_again and .state=="pending")] | length == 1' >/dev/null 2>&1; }
alerted() { api "$URL/api/alerts" | jq -e '[(if type=="array" then . else .alerts end)[] | select(.title | startswith("Task paused, not shown to have arrived"))] | length >= 1' >/dev/null 2>&1; }
await() {
  local secs=$1
  shift
  for _ in $(seq 1 $((secs * 2))); do
    "$@" && return 0
    sleep 0.5
  done
  return 1
}
claimed() { record | jq -e '.task_delivery_unverified == true' >/dev/null 2>&1; }

start_daemon
STARTED=$(api -X POST "$URL/api/sessions/start" -d "$(jq -nc --arg t "$TASK" --arg d "$BASE_DIR/repos/web" '{task:$t,project_dir:$d,backend:"claude-code",model:"sonnet",name:"restart-claim",one_shot:true}')")
SID=$(jq -r '.full_id // empty' <<<"$STARTED" 2>/dev/null)
[[ -n "$SID" ]] || { echo "FAIL: the session did not start: ${STARTED:0:300}"; exit 1; }
await 60 claimed || { echo "FAIL: no delivery claim within 60s: $(record)"; exit 1; }
pass "a busy fresh worker holds an unverified delivery claim"

kill "$DPID"
wait "$DPID" 2>/dev/null
DPID=""
start_daemon

if await 30 paused; then pass "after the restart the task is listed as held, never typed again"; else fail "the task is not listed as paused: $(record)"; fi
if record | jq -e '.task_verified_at == null and .task_delivery_unverified == true' >/dev/null; then
  pass "the claim is not marked delivered"
else
  fail "the claim is marked delivered: $(record)"
fi
if await 75 alerted; then pass "an alert tells the operator the task is paused"; else fail "no alert for the paused task"; fi

touch "$BASE_DIR/finish"
sleep 45
STATE=$(record | jq -r .state)
if [[ -n "$STATE" && "$STATE" != "complete" ]]; then
  pass "a completion line does not complete the one-shot (state $STATE)"
else
  fail "the one-shot reads '$STATE' with a task nothing shows arrived"
fi
if grep -q ZQCLAIM4417 "$BASE_DIR/typed.log" 2>/dev/null; then
  fail "the task was typed again"
else
  pass "the task was not typed again"
fi
[[ "$FAILS" -eq 0 ]]
