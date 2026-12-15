#!/usr/bin/env bash
# Operator decision of 2026-11-14 (design piece 34): the release workflow runs go test on a tag.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WF="${1:-$ROOT/.github/workflows/release.yaml}"
MIN_TIMEOUT=45
want="$(sed -n 's/^s_go_test() { \(.*\); }$/\1/p' "$ROOT/scripts/pre-tag.sh")"
[[ -n "$want" ]] || { echo "FAIL: cannot read s_go_test from scripts/pre-tag.sh" >&2; exit 1; }
python3 -I - "$WF" "$want" "$MIN_TIMEOUT" <<'PY'
import sys, yaml
wf, want, min_t = sys.argv[1], sys.argv[2], int(sys.argv[3])
jobs = yaml.safe_load(open(wf)).get("jobs", {})
def needs(j):
    n = jobs.get(j, {}).get("needs", [])
    return [n] if isinstance(n, str) else n
errs = []
job = jobs.get("go-test")
if job is None:
    errs.append("no job named go-test")
else:
    if "test" not in needs("go-test"):
        errs.append("go-test does not need the test job")
    t = job.get("timeout-minutes")
    if not isinstance(t, int) or t < min_t:
        errs.append("go-test timeout-minutes %r is below %d" % (t, min_t))
    if "if" in job or "continue-on-error" in job:
        errs.append("go-test job has an if or continue-on-error key")
    runs = [s for s in job.get("steps", []) if str(s.get("run", "")).strip() == want]
    if not runs:
        errs.append("go-test has no step running exactly: " + want)
    elif any("if" in s or "continue-on-error" in s for s in runs):
        errs.append("go-test run step has an if or continue-on-error key")
    if "go-test" not in needs("goreleaser"):
        errs.append("goreleaser does not need go-test")
    if "if" in jobs.get("goreleaser", {}):
        errs.append("goreleaser has an if key, so it can run after go-test fails")
for e in errs:
    print("FAIL: " + e, file=sys.stderr)
if errs:
    sys.exit(1)
print("PASS: go-test job needs test, timeout >= %d, runs `%s`, gates goreleaser" % (min_t, want))
PY
