#!/usr/bin/env bash
# Restart while a fresh Claude worker is busy: its untyped task is paused, never delivered or complete.
# Then, on the same daemon: unused session IDs, the final-message read and a lost terminal server.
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
import json, os, select, sys, time
if "--version" in sys.argv:
    print("2.1.335 (Claude Code)")
    sys.exit(0)
if sys.argv[1:2] == ["mcp"]:
    sys.exit(0)
base = os.environ["RCL_DIR"]
interactive = os.path.exists(base + "/interactive")
if interactive and "--session-id" in sys.argv:
    uid = sys.argv[sys.argv.index("--session-id") + 1]
    folder = os.path.join(base, "home", ".claude", "projects", "smoke")
    os.makedirs(folder, exist_ok=True)
    with open(os.path.join(folder, uid + ".jsonl"), "w") as f:
        f.write(json.dumps({"type": "assistant", "timestamp": time.strftime("%Y-%m-%dT%H:%M:%S.999Z", time.gmtime()),
                            "message": {"id": "m1", "content": [{"type": "text", "text": "final answer of " + uid}]}}) + "\n")
rule = "─" * 60
busy = ["● Stop hook feedback", "· Tinkering… (27s)", rule, "❯ ", rule,
        "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"]
done = ["  DATAWATCH_COMPLETE: startup check finished", rule, "❯ ", rule, "  ? for shortcuts"]
def draw(lines):
    sys.stdout.write("\x1b[2J\x1b[H" + "\r\n".join(lines) + "\r\n")
    sys.stdout.flush()
idle = ["● ready", rule, "❯ ", rule, "  ? for shortcuts"]
draw(idle if interactive else busy)
finished = interactive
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
  env -u TMUX -u TMUX_TMPDIR -u DATAWATCH_TOKEN -u DATAWATCH_SESSION_ID -u CLAUDE_CONFIG_DIR \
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

# A long-used install: every short ID but five is held by a session folder or a Claude transcript.
touch "$BASE_DIR/interactive"
FREE=$(python3 - "$BASE_DIR" <<'PY'
import os, sys, uuid
base = sys.argv[1]
history = os.path.join(base, "home", ".claude", "projects", "history")
os.makedirs(history, exist_ok=True)
have = {n.rsplit("-", 1)[-1] for n in os.listdir(base + "/data/sessions")}
spare = [i for i in ("%04x" % ((n * 4099 + 11) % 65536) for n in range(64)) if i not in have]
free, transcript_only = spare[:5], set(spare[5:25])
for i in ("%04x" % n for n in range(65536)):
    if i in have or i in free:
        continue
    if i in transcript_only:
        open(history + "/" + str(uuid.uuid5(uuid.NAMESPACE_DNS, "smoke-" + i)) + ".jsonl", "w").close()
    else:
        os.mkdir(base + "/data/sessions/smoke-" + i)
print(" ".join(free))
PY
)
begin() {
  api -X POST "$URL/api/sessions/start" -d "$(jq -nc --arg d "$BASE_DIR/repos/web" --arg b "$1" '{task:"",project_dir:$d,backend:$b,model:(if $b=="shell" then "" else "sonnet" end),name:("lost-"+$b)}')" | jq -r '.full_id // empty'
}
CL=$(begin claude-code)
SH=$(begin shell)
REUSED=""
for id in "$CL" "$SH"; do
  [[ -n "$id" && " $FREE " == *" ${id##*-} "* ]] || REUSED+=" '${id:-no session}'"
done
if [[ -z "$REUSED" ]]; then pass "new sessions take only IDs nothing earlier held"; else fail "a new session did not take an unused ID:$REUSED (unused: $FREE)"; fi

response() { api "$URL/api/sessions/response?id=$1"; }
own_answer() { response "$CL" | jq -e '.kind == "final_message" and (.response | startswith("final answer of "))' >/dev/null 2>&1; }
if await 30 own_answer; then pass "the response read gives the Claude session's own final message"; else fail "the response read: $(response "$CL" | head -c 300)"; fi
if response "$SH" | jq -e '.kind == "none" and .response == "" and (.reason | length > 0)' >/dev/null 2>&1; then
  pass "a shell session's response read is empty with a reason"
else
  fail "a shell session's response read: $(response "$SH" | head -c 300)"
fi

SOCK="$BASE_DIR/tm/tmux-$(id -u)/default"
[[ -S "$SOCK" ]] || fail "no throwaway terminal server socket at $SOCK"
sleep 5
[[ -S "$SOCK" ]] && env -u TMUX tmux -S "$SOCK" kill-server 2>/dev/null
lost() { SID="$1" record | jq -e '.state == "failed" and .terminal_lost == true' >/dev/null 2>&1; }
both_lost() { lost "$CL" && lost "$SH"; }
if await 45 both_lost; then pass "sessions whose terminal server vanished read failed, never complete"; else fail "after the terminal server vanished: $(SID="$CL" record | jq -c '{state,terminal_lost,end_note}') $(SID="$SH" record | jq -c '{state,terminal_lost,end_note}')"; fi
listed() { api "$URL/api/alerts" | jq -e --arg a "${CL##*-}" --arg b "${SH##*-}" '[(if type=="array" then . else .alerts end)[] | select(.title | endswith("lost their terminal"))] | length == 1 and (.[0].body | contains("[" + $a + "]") and contains("[" + $b + "]"))' >/dev/null 2>&1; }
if await 20 listed; then pass "one alert lists every session that lost its terminal"; else fail "no single alert lists them: $(api "$URL/api/alerts" | head -c 400)"; fi
[[ "$FAILS" -eq 0 ]]
