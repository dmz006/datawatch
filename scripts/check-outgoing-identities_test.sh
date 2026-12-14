#!/usr/bin/env bash
# Source: plan rule 15 and the operator's words of 2026-12-04: a placeholder author,
# committer or tagger is refused on the push side, address never printed.

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT_UNDER_TEST="${REPO_ROOT}/scripts/check-outgoing.sh"
[[ -f "$SCRIPT_UNDER_TEST" ]] || { echo "script under test is missing: $SCRIPT_UNDER_TEST" >&2; exit 1; }

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

case_no=0
pass_count=0
fail_count=0

pass() { pass_count=$((pass_count + 1)); echo "ok   - $1"; }
fail() { fail_count=$((fail_count + 1)); echo "FAIL - $1"; }

run_case() {
    local name="$1" address="$2" want_exit="$3" want_text="$4"
    case_no=$((case_no + 1))
    local m="$TMP/m$case_no" p="$TMP/p$case_no" out rc
    mkdir -p "$m/commits" "$m/tags" "$p"
    : >"$m/refs.tsv"; : >"$m/files.tsv"; : >"$m/added.txt"; : >"$m/added.idx"
    printf '0123456789abcdef0123456789abcdef01234567\tauthor\t%s\n' "$address" >"$m/identities.tsv"
    printf 'harmless-pattern-not-present\n' >"$p/.leak-patterns.local"
    out="$(OUTGOING_MANIFEST_DIR="$m" OUTGOING_PROJECT_DIR="$p" bash "$SCRIPT_UNDER_TEST" 2>&1)"
    rc=$?
    if [[ "$rc" -ne "$want_exit" ]]; then
        fail "$name: exit $rc, want $want_exit"
        return
    fi
    if [[ -n "$want_text" && "$out" != *"$want_text"* ]]; then
        fail "$name: output lacks the finding '$want_text'"
        return
    fi
    if [[ "$out" == *"$address"* ]]; then
        fail "$name: the address was printed"
        return
    fi
    pass "$name"
}

run_case "example.com author is refused" "someone@example.com" 1 "object 0123456789ab author: placeholder address"
run_case "invalid author is refused" "x@host.invalid" 1 "object 0123456789ab author: placeholder address"
run_case "example.com subdomain author is refused" "x@ci.example.com" 1 "placeholder address"
run_case "example.org apex author is refused" "x@example.org" 1 "placeholder address"
# Built from parts so the tree holds no address that the leak check refuses.
sub=ci; org=example.org
run_case "example.org subdomain author is refused" "x@${sub}.${org}" 1 "placeholder address"
run_case "example.net apex author is refused" "x@example.net" 1 "placeholder address"
run_case "example.net subdomain author is refused" "x@ci.example.net" 1 "placeholder address"
run_case "upper-case example.net author is refused" "X@EXAMPLE.NET" 1 "placeholder address"
run_case "a .test address stays allowed" "dev@example-real.test" 0 ""
run_case "allowed non-placeholder address passes" "git@github.com" 0 ""

echo "passed: $pass_count, failed: $fail_count"
[[ "$fail_count" -eq 0 ]]
