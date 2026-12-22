#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HELPER="$ROOT/scripts/lib/tracked_export.sh"

fail() { echo "codeql-local-export_test: FAIL: $1" >&2; exit 1; }

[ -f "$HELPER" ] || fail "missing $HELPER"
. "$HELPER"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

repo="$work/repo"
dest="$work/export"
mkdir -p "$repo"
cd "$repo"
git init -q
git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m init
printf 'tracked-a\n' > a.txt
mkdir -p sub
printf 'tracked-b\n' > sub/b.txt
printf 'gone\n' > c.txt
printf 'ignored/\n' > .gitignore
git add a.txt sub/b.txt c.txt .gitignore
git -c user.name=t -c user.email=t@example.invalid commit -q -m tracked
printf 'edited-a\n' > a.txt
mkdir -p ignored untracked
printf 'package x\n' > ignored/x.go
printf 'scratch\n' > untracked/u.txt

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "Disk and time." (the scan reads a copy of the tracked files)
export_tracked_files "$repo" "$dest"
[ "$(cat "$dest/a.txt")" = "edited-a" ] || fail "a.txt is not the edited working-tree copy"
[ "$(cat "$dest/sub/b.txt")" = "tracked-b" ] || fail "sub/b.txt not copied"
[ ! -e "$dest/ignored" ] || fail "ignored folder was copied"
[ ! -e "$dest/untracked" ] || fail "untracked folder was copied"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "Disk and time." (a second run leaves no file that is no longer tracked)
git rm -q --cached c.txt
git -c user.name=t -c user.email=t@example.invalid commit -q -m untrack
export_tracked_files "$repo" "$dest"
[ ! -e "$dest/c.txt" ] || fail "a file no longer tracked survived the second export"
[ -f "$dest/a.txt" ] || fail "second export lost a.txt"

cd "$ROOT"
bash -n scripts/codeql-local.sh || fail "scripts/codeql-local.sh has a syntax error"
bash scripts/codeql-local.sh --help >/dev/null || fail "--help does not exit 0"

echo "codeql-local-export_test: OK"
