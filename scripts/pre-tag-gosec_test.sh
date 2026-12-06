#!/usr/bin/env bash
# Source: plan 03-plan.md rule 8 and feature 07-F043 (a check that cannot run fails).

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT" || exit 1

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin"

fail_count=0
check() {
    if [ "$2" -eq 0 ]; then echo "PASS: $1"; else echo "FAIL: $1"; fail_count=$((fail_count + 1)); fi
}

stub_gosec() {
    printf '%s\n' "$1" > "$TMP/report.json"
    printf '#!/bin/sh\ncat "%s"\n' "$TMP/report.json" > "$TMP/bin/gosec"
    chmod +x "$TMP/bin/gosec"
}

run_step() {
    OUT="$(PATH="$TMP/bin:$PATH" PRE_TAG_ONLY=gosec PRE_TAG_RECORD_FILE="$TMP/record" \
        bash scripts/pre-tag.sh 2>&1)"
    RC=$?
}

# Case 1: no issues but one package gosec could not load: the step fails and names it.
stub_gosec '{"Golang errors":{"internal/broken/x.go":[{"line":3,"column":1,"error":"could not import example.invalid/pkg (missing)"}]},"Issues":[],"Stats":{"files":5,"lines":100,"nosec":0,"found":0}}'
run_step
check "package load error: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"
check "package load error: output names the error" "$(printf '%s' "$OUT" | grep -q 'could not import example.invalid/pkg'; echo $?)"

# Case 2: same report with no package error: below baseline, so the step passes.
stub_gosec '{"Golang errors":{},"Issues":[],"Stats":{"files":5,"lines":100,"nosec":0,"found":0}}'
run_step
check "no package error: exit zero" "$([ "$RC" -eq 0 ]; echo $?)"
check "no package error: baseline diff still printed" "$(printf '%s' "$OUT" | grep -q 'live=0'; echo $?)"

echo "failures: $fail_count"
[ "$fail_count" -eq 0 ]
