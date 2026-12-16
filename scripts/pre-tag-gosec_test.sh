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

stub_gosec '{"Golang errors":{"internal/broken/x.go":[{"line":3,"column":1,"error":"could not import example.invalid/pkg (missing)"}]},"Issues":[],"Stats":{"files":5,"lines":100,"nosec":0,"found":0}}'
run_step
check "package load error: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"
check "package load error: output names the error" "$(printf '%s' "$OUT" | grep -q 'could not import example.invalid/pkg'; echo $?)"

# Below the baseline count, so only a load error can fail the step.
stub_gosec '{"Golang errors":{},"Issues":[],"Stats":{"files":5,"lines":100,"nosec":0,"found":0}}'
run_step
check "no package error: exit zero" "$([ "$RC" -eq 0 ]; echo $?)"
check "no package error: baseline diff still printed" "$(printf '%s' "$OUT" | grep -q 'live=0'; echo $?)"

# A fixture under testdata never loads, so it must not fail the step.
stub_gosec '{"Golang errors":{"scripts/x/testdata/fixture/y.go":[{"line":1,"column":1,"error":"undefined: Z"}]},"Issues":[],"Stats":{"files":5,"lines":100,"nosec":0,"found":0}}'
run_step
check "testdata-only load error: exit zero" "$([ "$RC" -eq 0 ]; echo $?)"

stub_count() {
    local errors="${2-}"
    [ -n "$errors" ] || errors='{}'
    stub_gosec "$(python3 -I -c 'import json,sys; n=json.load(open(sys.argv[1]))["total"]+int(sys.argv[2]); print(json.dumps({"Golang errors": json.loads(sys.argv[3]), "Issues": [{"rule_id": "G703", "file": "x.go", "line": "1", "details": "x", "code": "x"}] * n, "Stats": {"files": 5, "lines": 100, "nosec": 0, "found": n}}))' .gosec-baseline.json "$1" "$errors")"
}
TOTAL="$(python3 -I -c 'import json; print(json.load(open(".gosec-baseline.json"))["total"])')"

# Source: docs/security-review.md, "gosec baseline: one count for the scan that loads every package": a finding over the baseline fails the step, whichever package it is in
stub_count 0
run_step
check "count at the baseline: exit zero" "$([ "$RC" -eq 0 ]; echo $?)"
check "count at the baseline: counts equal" "$(printf '%s' "$OUT" | grep -q "live=$TOTAL  baseline=$TOTAL"; echo $?)"
check "count at the baseline: no net-new and no lowering notice" "$(printf '%s' "$OUT" | grep -qE 'net-new|consider lowering'; [ $? -ne 0 ]; echo $?)"

stub_count 1
run_step
check "one more than the baseline: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"
check "one more than the baseline: names the excess" "$(printf '%s' "$OUT" | grep -q "1 net-new findings exceed baseline $TOTAL"; echo $?)"

stub_count 49
run_step
check "many more than the baseline: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"
check "many more than the baseline: names the excess" "$(printf '%s' "$OUT" | grep -q "49 net-new findings exceed baseline $TOTAL"; echo $?)"

stub_count -1
run_step
check "one fewer than the baseline: exit zero" "$([ "$RC" -eq 0 ]; echo $?)"
check "one fewer than the baseline: lowering notice" "$(printf '%s' "$OUT" | grep -q 'consider lowering the baseline'; echo $?)"

stub_count 0 '{"cmd/datawatch/main.go":[{"line":3,"column":1,"error":"could not import example.invalid/pkg (no metadata for example.invalid/pkg)"}]}'
run_step
check "load error with a count at the baseline: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"

# An early return must not leave the report file or the work folder in TMPDIR.
printf '#!/bin/sh\ncase "$*" in *gosec_go_dir*) exit 1;; esac\nexec "%s" "$@"\n' "$(command -v python3)" > "$TMP/bin/python3"; chmod +x "$TMP/bin/python3"
mkdir -p "$TMP/leak"
TMPDIR="$TMP/leak" run_step
check "go dir error: exit non-zero" "$([ "$RC" -ne 0 ]; echo $?)"
check "go dir error: no temp files left" "$([ -z "$(ls -A "$TMP/leak")" ]; echo $?)"
rm -f "$TMP/bin/python3"

echo "failures: $fail_count"
[ "$fail_count" -eq 0 ]
