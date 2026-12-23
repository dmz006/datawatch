#!/usr/bin/env bash
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GUARD="$ROOT/scripts/check-clean-tree.sh"
fails=0
ok()  { echo "ok   - $1"; }
bad() { echo "FAIL - $1"; fails=$((fails+1)); }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

fixture() {
  local d="$WORK/$1"
  mkdir -p "$d/scripts"
  cp "$GUARD" "$d/scripts/check-clean-tree.sh"
  git -C "$d" init -q
  printf 'ignored.log\n' > "$d/.gitignore"
  printf '%s\n' "$d"
}

# Source: scripts/check-clean-tree.sh, "header": "CI-friendly guard for test runs that must not drop files into the repository tree."
d="$(fixture untracked)"
out="$(cd "$d" && bash scripts/check-clean-tree.sh -- sh -c 'echo x > new.txt' 2>&1)"; rc=$?
if [ "$rc" -ne 0 ] && echo "$out" | grep -q 'new.txt'; then ok "a new untracked file fails the run and is named"; else bad "a new untracked file fails the run and is named (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "header": "CI-friendly guard for test runs that must not drop files into the repository tree."
d="$(fixture ignored)"
out="$(cd "$d" && bash scripts/check-clean-tree.sh -- sh -c 'echo x > ignored.log' 2>&1)"; rc=$?
if [ "$rc" -ne 0 ] && echo "$out" | grep -q 'ignored.log'; then ok "a new git-ignored file fails the run and is named"; else bad "a new git-ignored file fails the run and is named (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "Behavior": "otherwise exits with the wrapped command's own exit code."
d="$(fixture clean)"
(cd "$d" && bash scripts/check-clean-tree.sh -- true >/dev/null 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then ok "a run that leaves nothing behind exits 0"; else bad "a run that leaves nothing behind exits 0 (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "Behavior": "otherwise exits with the wrapped command's own exit code."
d="$(fixture own-code)"
(cd "$d" && bash scripts/check-clean-tree.sh -- sh -c 'exit 3' >/dev/null 2>&1); rc=$?
if [ "$rc" -eq 3 ]; then ok "a clean run keeps the wrapped command's own exit code"; else bad "a clean run keeps the wrapped command's own exit code (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "Usage": "bash scripts/check-clean-tree.sh -- <command> [args...]"
d="$(fixture no-separator)"
out="$(cd "$d" && bash scripts/check-clean-tree.sh true 2>&1)"; rc=$?
if [ "$rc" -eq 2 ] && echo "$out" | grep -q 'usage:'; then ok "a call without -- exits 2 with the usage line"; else bad "a call without -- exits 2 with the usage line (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "header": "CI-friendly guard for test runs that must not drop files into the repository tree."
d="$(fixture pre-tag-wiring)"
BIN="$WORK/bin-pretag"; mkdir -p "$BIN"
printf '#!/bin/bash\necho x > leftover.txt\nexit 0\n' > "$BIN/go"; chmod +x "$BIN/go"
line="$(sed -n '/^s_go_test()/p' "$ROOT/scripts/pre-tag.sh")"
out="$(cd "$d" && PATH="$BIN:$PATH" bash -c "$line"'; s_go_test' 2>&1)"; rc=$?
if [ "$rc" -ne 0 ] && echo "$out" | grep -q 'leftover.txt'; then ok "the pre-tag go-test step fails when a test leaves a file"; else bad "the pre-tag go-test step fails when a test leaves a file (rc=$rc)"; fi

# Source: scripts/check-clean-tree.sh, "header": "CI-friendly guard for test runs that must not drop files into the repository tree."
mk="$(cd "$ROOT" && make -n test 2>/dev/null)"
if echo "$mk" | grep -q 'check-clean-tree.sh -- go test -timeout 20m ./...'; then ok "make test runs go test through the guard"; else bad "make test runs go test through the guard"; fi

echo "fails=$fails"
[ "$fails" -eq 0 ]
