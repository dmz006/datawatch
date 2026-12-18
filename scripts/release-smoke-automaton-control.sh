#!/usr/bin/env bash
# Cancel during planning ends the planner, and a branch Automaton's stray committed file is flagged.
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

BASE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/actl.XXXXXX")" || exit 1
mkdir -p "$BASE_DIR"/{home,data,bin,tm,repos/web,worktrees}
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
TOKEN=automaton-control-token
DPID=""
FAILS=0

cleanup() {
  [[ -n "$DPID" ]] && kill "$DPID" 2>/dev/null && wait "$DPID" 2>/dev/null
  local sock
  sock="$BASE_DIR/tm/tmux-$(id -u)/default"
  [[ -S "$sock" ]] && env -u TMUX tmux -S "$sock" kill-server 2>/dev/null
  if [[ -n "${ACTL_KEEP:-}" ]]; then
    mkdir -p "$ACTL_KEEP" && cp "$BASE_DIR/daemon.log" "$BASE_DIR/agent.log" "$ACTL_KEEP"/ 2>/dev/null
  fi
  rm -rf "$BASE_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; FAILS=$((FAILS + 1)); }

cat >"$BASE_DIR/bin/claude" <<'PY'
#!/usr/bin/env python3
import json, os, re, select, subprocess, sys, time, tty
if "--version" in sys.argv:
    print("2.1.335 (Claude Code)")
    sys.exit(0)
if sys.argv[1:2] == ["mcp"]:
    sys.exit(0)
base = os.environ["ACTL_DIR"]
def log(msg):
    with open(base + "/agent.log", "a") as f:
        f.write("%s %d %s\n" % (time.strftime("%T"), os.getpid(), msg))
def draw(lines):
    sys.stdout.write("\x1b[2J\x1b[H" + "\r\n".join(lines) + "\r\n")
    sys.stdout.flush()
rule = "─" * 60
foot = "  ? for shortcuts"
def first_line(text):
    clean = re.sub(r"\x1b\[[0-9;~]*[A-Za-z]", "", text).replace("\r", "\n")
    return next((l.strip() for l in clean.split("\n") if l.strip()), "")[:50]
tty.setraw(sys.stdin.fileno())
draw([rule, "❯ ", rule, foot])
got = ""
quiet = 0
while quiet < 6:
    if select.select([sys.stdin], [], [], 0.5)[0]:
        data = os.read(sys.stdin.fileno(), 65536)
        if not data:
            break
        got += data.decode(errors="replace")
        quiet = 0
        draw([rule, "❯ " + first_line(got), rule, foot])
    elif "ZQACTL" in got:
        quiet += 1
# The daemon counts a typed task as arrived only when the screen shows its start.
sent = ["❯ " + first_line(got), "✻ Working…"]
busy = [rule, "❯ ", rule, "  esc to interrupt"]
draw(sent + busy)
time.sleep(10)
flat = got.replace("\r", "\n")
plan_out = re.search(r"(/\S*\.decompose-output-[0-9a-f]+\.json)", flat)
judge_out = re.search(r"(/\S*(?:verify|guardrail|judge|review)\S*\.json)", flat)
if plan_out:
    log("planner start " + plan_out.group(1))
    if "HANGPLAN" in flat:
        time.sleep(3600)
    plan = {"title": "stand-in plan", "stories": [{"title": "S1", "description": "ZQACTL one story", "files": ["declared.txt"],
            "tasks": [{"title": "Add the declared file ZQACTL", "spec": "ZQACTL STRAYWORK add declared.txt. Write the script to verify.sh and chmod +x verify.sh", "files": ["declared.txt"],
                       "files_generated": ["verify.sh"], "verification_script": "verify.sh"},
                      {"title": "Add the second file ZQACTL", "spec": "ZQACTL SECONDWORK add second.txt. Write the script to verify2.sh and chmod +x verify2.sh", "files": ["second.txt"],
                       "files_generated": ["verify2.sh"], "verification_script": "verify2.sh"}]}]}
    with open(plan_out.group(1), "w") as f:
        json.dump(plan, f)
elif judge_out:
    log("judge " + judge_out.group(1))
    with open(judge_out.group(1), "w") as f:
        json.dump({"ok": True, "outcome": "pass", "severity": "info", "summary": "stand-in pass", "issues": []}, f)
else:
    log("worker start " + os.getcwd())
    second = "SECONDWORK" in flat
    if second or "STRAYWORK" in flat:
        files = [("second.txt", "second\n"), ("verify2.sh", "#!/bin/sh\ntest -f second.txt\n")] if second else [
            ("declared.txt", "declared\n"), ("stray.txt", "one\ntwo\n"), ("verify.sh", "#!/bin/sh\ntest -f declared.txt\n")]
        for name, body in files:
            with open(name, "w") as f:
                f.write(body)
        os.chmod("verify2.sh" if second else "verify.sh", 0o755)
        subprocess.run(["git", "add", "-A"], check=False)
        subprocess.run(["git", "commit", "-qm", "stand-in work"], check=False)
    draw([sent[0], "● DATAWATCH_COMPLETE: stand-in done", rule, "❯ ", rule, foot])
time.sleep(3600)
PY
chmod +x "$BASE_DIR/bin/claude"

printf '[user]\n\tname = smoke\n\temail = smoke@standin.test\n' >"$BASE_DIR/home/.gitconfig"
g() { git -C "$BASE_DIR/repos/web" -c user.name=smoke -c user.email=smoke@standin.test "$@"; }
git -C "$BASE_DIR/repos/web" init -q -b main
echo "a made-up repository" >"$BASE_DIR/repos/web/README.md"
g add README.md
g commit -qm start

cat >"$BASE_DIR/config.yaml" <<EOF
hostname: smoke
data_dir: $BASE_DIR/data
server:
    enabled: true
    host: 127.0.0.1
    port: $PORT
    token: $TOKEN
    allowed_project_roots: [$BASE_DIR/repos, $BASE_DIR/worktrees]
    tls: false
    tls_enabled: false
mcp:
    enabled: false
    sse_enabled: false
session:
    llm_backend: claude-code
    default_project_dir: $BASE_DIR/repos
    root_path: $BASE_DIR
    max_sessions: 12
    reconcile_on_startup: false
    channel_enabled: false
memory:
    enabled: false
autonomous:
    enabled: true
    planning_backend: claude-code
    planning_model: sonnet
    verification_backend: claude-code
    verification_model: sonnet
    worktree_base_repo: $BASE_DIR/repos/web
    worktree_dir: $BASE_DIR/worktrees
    plan_coverage_check: "off"
update:
    enabled: false
EOF

api() {
  curl -s --max-time 30 -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" "$@"
}
URL="http://127.0.0.1:$PORT"

await() {
  local secs=$1
  shift
  for _ in $(seq 1 $((secs * 2))); do
    "$@" && return 0
    sleep 0.5
  done
  return 1
}

env -u TMUX -u TMUX_TMPDIR -u DATAWATCH_TOKEN -u DATAWATCH_SESSION_ID \
  HOME="$BASE_DIR/home" TMUX_TMPDIR="$BASE_DIR/tm" ACTL_DIR="$BASE_DIR" \
  PATH="$BASE_DIR/bin:$PATH" DATAWATCH_CHANNEL_BIN="$CHANNEL" \
  "$BIN" --config "$BASE_DIR/config.yaml" start --foreground >>"$BASE_DIR/daemon.log" 2>&1 &
DPID=$!
up() { api -f "$URL/api/sessions" >/dev/null 2>&1 || ! kill -0 "$DPID" 2>/dev/null; }
if ! await 240 up || ! kill -0 "$DPID" 2>/dev/null; then
  echo "FAIL: the sandbox daemon did not start: $(tail -3 "$BASE_DIR/daemon.log" | tr '\n' ' ')"
  exit 1
fi

prd() { api "$URL/api/autonomous/prds/$1"; }
planners() { api "$URL/api/sessions" | jq -r --arg p "$1" '[(if type=="array" then . else .sessions end)[] | select(.name=="autonomous:decompose" and .prd_id==$p)]'; }
live_planners() { planners "$1" | jq '[.[] | select(.state!="killed" and .state!="complete" and .state!="failed")] | length'; }
planner_count() { planners "$1" | jq length; }
planning_started() { [[ "$(live_planners "$1")" -ge 1 ]] && grep -q "planner start" "$BASE_DIR/agent.log" 2>/dev/null; }
planner_gone() { [[ "$(live_planners "$1")" == "0" ]]; }
lease_gone() { ! api "$URL/api/capacity" | grep -q "plan:$1"; }
create() {
  api -X POST "$URL/api/autonomous/prds" -d "$(jq -nc --arg s "$1" '{spec:$s,effort:"low",backend:"claude-code",model:"sonnet"}')" | jq -r '.id // empty'
}

ID=$(create "ZQACTL HANGPLAN add one small file")
[[ -n "$ID" ]] || { echo "FAIL: the planning Automaton was not created"; exit 1; }
api -X POST "$URL/api/autonomous/prds/$ID/plan" -d '{}' >"$BASE_DIR/plan.out" 2>&1 &
PLAN_PID=$!
if ! await 120 planning_started "$ID"; then
  echo "FAIL: no planner session started: $(prd "$ID" | head -c 300) $(tail -5 "$BASE_DIR/daemon.log" | tr '\n' ' ' | head -c 600)"
  exit 1
fi
PLANNER_PID=$(awk '/planner start/{p=$2} END{print p}' "$BASE_DIR/agent.log")
pass "a planner session is running for the planning Automaton"
api -X DELETE "$URL/api/autonomous/prds/$ID" >/dev/null
if await 30 planner_gone "$ID"; then pass "cancel ends the planner session"; else fail "the planner session is still live 30s after cancel: $(planners "$ID" | jq -c '[.[]|{id,state}]')"; fi
process_gone() { ! kill -0 "$PLANNER_PID" 2>/dev/null; }
if await 20 process_gone; then pass "the planner process is gone"; else fail "the planner process $PLANNER_PID still runs after cancel"; fi
if await 30 lease_gone "$ID"; then pass "the planner's capacity slot is released"; else fail "the planner slot is still held: $(api "$URL/api/capacity" | head -c 400)"; fi
sleep 45
if [[ "$(planner_count "$ID")" == "1" && "$(prd "$ID" | jq -r .status)" == "cancelled" ]]; then
  pass "no planner is started again and the Automaton stays cancelled"
else
  fail "planners=$(planner_count "$ID") status=$(prd "$ID" | jq -r .status)"
fi
kill "$PLAN_PID" 2>/dev/null
for sid in $(planners "$ID" | jq -r '.[] | select(.state!="killed" and .state!="complete" and .state!="failed") | .full_id'); do
  api -X POST "$URL/api/sessions/kill" -d "{\"id\":\"$sid\"}" >/dev/null
done

ID=$(create "ZQACTL add declared.txt")
[[ -n "$ID" ]] || { echo "FAIL: the branch Automaton was not created"; exit 1; }
api -X POST "$URL/api/autonomous/prds/$ID/plan" -d '{}' >"$BASE_DIR/plan2.out" 2>&1 &
PLAN_PID=$!
planned() { [[ "$(prd "$ID" | jq '[.stories[]?.tasks[]?]|length')" -ge 1 && "$(prd "$ID" | jq -r .status)" != "planning" ]]; }
if ! await 180 planned; then
  echo "FAIL: the stand-in plan was not saved: $(prd "$ID" | jq -c '{status,last_decompose_failure}') $(head -c 300 "$BASE_DIR/plan2.out")"
  exit 1
fi
[[ -n "$(prd "$ID" | jq -r '.git.branch // empty')" ]] || { echo "FAIL: the Automaton has no work branch"; exit 1; }
APPROVED=$(api -X POST "$URL/api/autonomous/prds/$ID/approve" -d '{}')
api -X POST "$URL/api/autonomous/prds/$ID/run" -d '{}' >"$BASE_DIR/run.out" 2>&1
first_task() { prd "$ID" | jq -c '[.stories[]?.tasks[]?] | map(select(.title | contains("ZQACTL")))[0]'; }
task_ended() { first_task | jq -e '.status | . == "completed" or . == "failed" or . == "blocked"' >/dev/null 2>&1; }
if ! await 240 task_ended; then
  echo "FAIL: the branch task did not end: $(first_task | head -c 600) approve=${APPROVED:0:200} run=$(head -c 200 "$BASE_DIR/run.out")"
  exit 1
fi
if first_task | jq -e '[.undeclared_edits[]?.path] == ["stray.txt"]' >/dev/null; then
  pass "the stray committed file is recorded on the task, declared and generated files are not"
else
  fail "undeclared_edits=$(first_task | jq -c .undeclared_edits) status=$(first_task | jq -r .status)"
fi
if first_task | jq -e '.status == "completed"' >/dev/null; then pass "in the default warn mode the task completes"; else fail "task: $(first_task | jq -c '{status,error}')"; fi
if prd "$ID" | jq -e '[.decisions[]? | select(.kind=="undeclared_edit_detected" and (.note|contains("stray.txt")))] | length == 1' >/dev/null; then
  pass "the Automaton records the finding"
else
  fail "no undeclared_edit_detected decision naming stray.txt"
fi
if api "$URL/api/alerts" | jq -e --arg p "$ID" '[(if type=="array" then . else .alerts end)[] | select(.code=="external" and .args[0]=="Undeclared edit detected" and ((.args[1] // "")|contains($p)))] | length >= 1' >/dev/null; then
  pass "an alert names the stray edit"
else
  fail "no 'Undeclared edit detected' alert"
fi
# Record 30060001 item 9: only the worker's own changes are flagged, also past datawatch's second snapshot.
second_task() { prd "$ID" | jq -c '[.stories[]?.tasks[]?] | map(select(.title | contains("second file")))[0]'; }
second_ended() { second_task | jq -e '.status | . == "completed" or . == "failed" or . == "blocked"' >/dev/null 2>&1; }
if ! await 240 second_ended; then
  echo "FAIL: the second branch task did not end: $(second_task | head -c 600)"
  exit 1
fi
if second_task | jq -e '.status == "completed" and ((.undeclared_edits // []) | length) == 0' >/dev/null; then
  pass "the next task is not blamed for datawatch's own snapshot and files"
else
  fail "second task: $(second_task | jq -c '{status,error,undeclared_edits}') snapshot=$(git -C "$BASE_DIR/repos/web" log --all --format=%s --name-only --grep='snapshot before task Add the second' | tr '\n' ' ')"
fi
api -X DELETE "$URL/api/autonomous/prds/$ID" >/dev/null
kill "$PLAN_PID" 2>/dev/null
[[ "$FAILS" -eq 0 ]]
