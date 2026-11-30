#!/usr/bin/env bash
# scripts/dependency-outdated_test.sh — runs only '--list-pins' (no network) against the real repo.
# Run: bash scripts/dependency-outdated_test.sh
set -uo pipefail
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT"
S=scripts/dependency-outdated.sh
fails=0
ok()   { echo "PASS: $1"; }
bad()  { echo "FAIL: $1" >&2; fails=$((fails+1)); }

bash -n "$S" || { echo "syntax error" >&2; exit 1; }
before="$(git status --porcelain)"
out="$(mktemp)"; err="$(mktemp)"
trap 'rm -f "$out" "$err"' EXIT
bash "$S" --list-pins >"$out" 2>"$err"; rc=$?

# A pin without a version comment is an error line on stderr plus a non-zero exit — never anything else.
if [[ $rc -eq 0 ]]; then ok "exit 0"
elif [[ $rc -eq 1 ]] && ! grep -qv '^error: ' "$err" && [[ -s "$err" ]]; then ok "non-zero exit only with error lines on stderr"
else bad "unexpected exit $rc / stderr: $(cat "$err")"; fi

jq -e . "$out" >/dev/null 2>&1 && ok "every line is JSON" || bad "non-JSON output"
for eco in gomod docker github-actions; do
    n="$(jq -c "select(.ecosystem==\"$eco\")" "$out" | wc -l)"
    [[ $n -gt 0 ]] && ok "$eco present ($n)" || bad "$eco missing"
done
badact="$(jq -c 'select(.ecosystem=="github-actions") | select((.hash|test("^[0-9a-f]{40}$")|not) or ((.version//"")==""))' "$out")"
[[ -z "$badact" ]] && ok "actions have 40-char hash and version" || bad "bad action lines: $badact"
jq -e 'select(.ecosystem=="docker" and .unresolved_arg==true)' "$out" >/dev/null 2>&1 \
    && ok "unresolved_arg reported" || bad "no unresolved_arg line"

# Tags derived from ARG resolve using the same-file ARG defaults: every golang
# pin must carry a digit tag, a present from_args, and no unresolved_arg.
gall="$(jq -c 'select(.ecosystem=="docker" and .image=="golang")' "$out")"
notag="$(jq -c 'select(.ecosystem=="docker" and .image=="golang" and ((.tag|test("^[0-9]"))|not))' "$out")"
noargs="$(jq -c 'select(.ecosystem=="docker" and .image=="golang" and ((.from_args//[]|length)==0))' "$out")"
gunres="$(jq -c 'select(.ecosystem=="docker" and .image=="golang" and (.unresolved_arg==true))' "$out")"
if [[ -n "$gall" && -z "$notag" && -z "$noargs" && -z "$gunres" ]]; then
    ok "arg-derived golang pins resolve (digit tag, from_args present, no unresolved_arg)"
else
    bad "golang pins: total=$(echo "$gall" | grep -c .) no-digit-tag=$(echo "$notag" | grep -c .) no-from_args=$(echo "$noargs" | grep -c .) unresolved=$(echo "$gunres" | grep -c .)"
fi

# Refs that mention the project's own registry are never resolved upstream.
regall="$(jq -c 'select(.ecosystem=="docker" and ((.ref//"")|contains("${REGISTRY}")))' "$out")"
regbad="$(jq -c 'select(.ecosystem=="docker" and ((.ref//"")|contains("${REGISTRY}")) and ((.unresolved_arg//false)==false))' "$out")"
if [[ -n "$regall" && -z "$regbad" ]]; then
    ok 'refs containing ${REGISTRY} remain unresolved_arg'
else
    bad "registry refs: total=$(echo "$regall" | grep -c .) not-unresolved=$(echo "$regbad" | grep -c .)"
fi

# Quoted ARG defaults (ARG NAME="1.2" or ARG NAME='1.2') must lose exactly one matching
# pair of surrounding quotes; an empty default after that is no default. The real
# Dockerfiles carry no quoted defaults, so test arg_default directly: source just that
# function out of the script and run it against a temporary Dockerfile.
dfq="$(mktemp)"
cat > "$dfq" <<'DFQEOF'
ARG DD="1.2"
ARG SS='3.4'
ARG EQ=""
ARG PLAIN=5.6
DFQEOF
. <(sed -n '/^arg_default()/,/^}/p' "$S")
if [[ "$(arg_default "$dfq" DD)" == "DD=1.2" \
    && "$(arg_default "$dfq" SS)" == "SS=3.4" \
    && -z "$(arg_default "$dfq" EQ)" \
    && "$(arg_default "$dfq" PLAIN)" == "PLAIN=5.6" ]]; then
    ok "quoted ARG defaults lose one matching quote pair (empty default = no default)"
else
    bad "quoted ARG defaults: DD='$(arg_default "$dfq" DD)' SS='$(arg_default "$dfq" SS)' EQ='$(arg_default "$dfq" EQ)' PLAIN='$(arg_default "$dfq" PLAIN)'"
fi
rm -f "$dfq"

[[ "$(git status --porcelain)" == "$before" ]] && ok "read-only (git status unchanged)" || bad "git status changed"

[[ $fails -eq 0 ]] && echo "all passed" || { echo "$fails failed" >&2; exit 1; }
