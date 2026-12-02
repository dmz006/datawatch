#!/bin/bash
# Test: section 7j (F10 agent lifecycle) of scripts/release-smoke.sh starts its
# probe agent only when SMOKE_ONLY selects 7j (docs/testing.md, SMOKE_ONLY
# paragraph: a skipped section does nothing).
#
# The 7j body and the H/ok/ko/skip helpers are extracted from the real script
# and evaluated with a stand-in curl (the daemon: a POST /api/agents runs a
# probe container through the stand-in docker) and a stand-in docker that
# records every call. No daemon, container runtime or network is used.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SMOKE="$HERE/../release-smoke.sh"

if [[ ! -f "$SMOKE" ]]; then
  echo "FAIL: $SMOKE not found" >&2
  exit 1
fi

FAILURES=0
pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1" >&2; FAILURES=$((FAILURES + 1)); }

extract_body() {
  awk -v id="$1" '
    $0 ~ ("^H \"" id "\\. ") {grab=1; next}
    grab && /^H "/ {exit}
    grab {print}
  ' "$SMOKE"
}

extract_helpers() {
  awk '
    /^SMOKE_ONLY="\$SMOKE_ONLY/ {print; next}
    /^SECTION_SKIP=0/ {print; next}
    /^H\(\) \{/ {inblock=1}
    inblock {print; if ($0 == "}") inblock=0; next}
    /^ok\(\) \{/ {print; next}
    /^ko\(\) \{/ {print; next}
    /^skip\(\) \{/ {print; next}
  ' "$SMOKE"
}

PROBE_BODY="$(extract_body "7j")"
HELPERS="$(extract_helpers)"

if [[ -n "$PROBE_BODY" ]] && grep -qF '/api/agents' <<<"$PROBE_BODY" \
   && grep -qF 'H() {' <<<"$HELPERS" \
   && grep -qF 'ok() {' <<<"$HELPERS" \
   && grep -qF 'ko() {' <<<"$HELPERS" \
   && grep -qF 'skip() {' <<<"$HELPERS"; then
  pass "extraction: 7j section body and H/ok/ko/skip pulled from release-smoke.sh"
else
  fail "extraction: could not pull section 7j or the helpers from release-smoke.sh"
fi

case_setup() {
  CASE_DIR="$(mktemp -d)"
  # shellcheck disable=SC2064 # intentional: bake the path in now
  trap "rm -rf -- $(printf '%q' "$CASE_DIR")" EXIT

  mkdir -p "$CASE_DIR/bin" "$CASE_DIR/home" "$CASE_DIR/data"

  cat > "$CASE_DIR/bin/docker" <<'EOF'
#!/bin/bash
# stand-in docker: record the call, start nothing
printf '%s\n' "$*" >> "${FAKE_DOCKER_LOG:?}"
EOF

  cat > "$CASE_DIR/bin/curl" <<'EOF'
#!/bin/bash
# stand-in daemon: record each request; POST /api/agents starts a probe
# container through docker, as the real daemon does on spawn
args=("$@")
method=GET
for ((i = 0; i < ${#args[@]}; i++)); do
  if [[ "${args[i]}" == "-X" ]]; then method="${args[i+1]}"; fi
done
url="${args[${#args[@]}-1]}"
printf '%s %s\n' "$method" "$url" >> "${FAKE_CURL_LOG:?}"
case "$method $url" in
  "GET "*/api/agents)
    if [[ -e "${FAKE_AGENT_STATE:?}" ]]; then
      echo '{"agents":[{"id":"agt-smoke-1"}]}'
    else
      echo '{"agents":[]}'
    fi ;;
  "POST "*/api/agents)
    : > "$FAKE_AGENT_STATE"
    docker run probe
    echo '{"agent":{"id":"agt-smoke-1"}}' ;;
  "DELETE "*/api/agents/*)
    echo 204 ;;
esac
EOF
  chmod 0755 "$CASE_DIR/bin/docker" "$CASE_DIR/bin/curl"

  DOCKER_LOG="$CASE_DIR/docker.log"
  CURL_LOG="$CASE_DIR/curl.log"
  : > "$DOCKER_LOG"
  : > "$CURL_LOG"
  FAKE_DOCKER_LOG="$DOCKER_LOG"
  FAKE_CURL_LOG="$CURL_LOG"
  FAKE_AGENT_STATE="$CASE_DIR/agent-state"
  export FAKE_DOCKER_LOG FAKE_CURL_LOG FAKE_AGENT_STATE

  PATH="$CASE_DIR/bin:$PATH"
  export PATH
  HOME="$CASE_DIR/home"
  export HOME

  BASE="http://127.0.0.1:1"
  TOK="smoke-test-token"
  SMOKE_PROF="datawatch-smoke"
  SMOKE_CLUSTER="smoke-testing"
  EXTERNAL_DAEMON=0
  TEST_DATA_DIR="$CASE_DIR/data"
  curl_args=(-s -H "Authorization: Bearer $TOK")

  PASS=0
  FAIL=0
  SKIP=0

  _smoke_close_sec() { :; }
  _smoke_write_progress() { :; }

  eval "$HELPERS"
}

run_probe_section() {
  local out="$1"
  set +e
  {
    H "7j. F10 agent lifecycle"
    eval "$PROBE_BODY"
  } >"$out" 2>&1
  set -e
}

docker_calls() { wc -l < "$DOCKER_LOG" | tr -d ' '; }
curl_posts() { grep -c '^POST ' "$CURL_LOG" || true; }

# (a) SMOKE_ONLY selects another section: no probe agent is spawned, so the
# stand-in docker is never called and the section prints its skip line.
case_a_probe_skipped_for_other_section() {
  export SMOKE_ONLY="1"
  case_setup
  local out="$CASE_DIR/out.txt"
  run_probe_section "$out"

  if [[ "$(curl_posts)" -eq 0 ]]; then
    pass "A: SMOKE_ONLY=1 — no POST /api/agents"
  else
    fail "A: $(curl_posts) POST /api/agents though SMOKE_ONLY=1"
  fi
  if [[ "$(docker_calls)" -eq 0 ]]; then
    pass "A: SMOKE_ONLY=1 — stand-in docker never called"
  else
    fail "A: stand-in docker called $(docker_calls) time(s) though SMOKE_ONLY=1: $(tr '\n' ';' < "$DOCKER_LOG")"
  fi
  if grep -qF 'not in SMOKE_ONLY=1' "$out"; then
    pass "A: section printed its SMOKE_ONLY skip line"
  else
    fail "A: no SMOKE_ONLY skip line: $(tr -d '\n' < "$out" | head -c 200)"
  fi
}

# (b) Empty SMOKE_ONLY (full run) and (c) SMOKE_ONLY=7j: the probe is spawned
# once through docker and the section passes, as before.
probe_selected_case() {
  local only="$1"
  export SMOKE_ONLY="$only"
  case_setup
  local out="$CASE_DIR/out.txt"
  run_probe_section "$out"

  if [[ "$(curl_posts)" -eq 1 ]]; then
    pass "SMOKE_ONLY='$only' — one POST /api/agents"
  else
    fail "SMOKE_ONLY='$only' — $(curl_posts) POST /api/agents, want 1"
  fi
  if [[ "$(docker_calls)" -eq 1 ]]; then
    pass "SMOKE_ONLY='$only' — stand-in docker called once for the probe"
  else
    fail "SMOKE_ONLY='$only' — stand-in docker called $(docker_calls) time(s), want 1"
  fi
  if [[ "$FAIL" -eq 0 ]]; then
    pass "SMOKE_ONLY='$only' — no FAIL counted in section 7j"
  else
    fail "SMOKE_ONLY='$only' — FAIL=$FAIL in section 7j: $(tr -d '\n' < "$out" | head -c 300)"
  fi
}

case_b_probe_selected_by_empty_smoke_only() { probe_selected_case ""; }
case_c_probe_selected_by_own_id() { probe_selected_case "7j"; }

run_case() {
  local rc=0
  (
    FAILURES=0
    "$1"
    exit "$FAILURES"
  ) || rc=$?
  if (( rc > 0 )); then
    FAILURES=$((FAILURES + rc))
  fi
}

run_case case_a_probe_skipped_for_other_section
run_case case_b_probe_selected_by_empty_smoke_only
run_case case_c_probe_selected_by_own_id

echo ""
if (( FAILURES > 0 )); then
  echo "test failed: $FAILURES assertion(s) failed"
  exit 1
fi
echo "test passed: section 7j starts its probe agent only when SMOKE_ONLY selects it"
