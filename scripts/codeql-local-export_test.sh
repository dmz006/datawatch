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

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks"
export_tracked_files "$repo" "$dest"
[ "$(cat "$dest/a.txt")" = "edited-a" ] || fail "a.txt is not the edited working-tree copy"
[ "$(cat "$dest/sub/b.txt")" = "tracked-b" ] || fail "sub/b.txt not copied"
[ ! -e "$dest/ignored" ] || fail "ignored folder was copied"
[ ! -e "$dest/untracked" ] || fail "untracked folder was copied"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks"
git rm -q --cached c.txt
git -c user.name=t -c user.email=t@example.invalid commit -q -m untrack
export_tracked_files "$repo" "$dest"
[ ! -e "$dest/c.txt" ] || fail "a file no longer tracked survived the second export"
[ -f "$dest/a.txt" ] || fail "second export lost a.txt"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks"
if export_tracked_files "$work/not-a-checkout" "$work/nothing" 2>/dev/null; then
  fail "an export of a folder git does not track reported success"
fi
[ ! -e "$work/nothing" ] || [ -z "$(ls -A "$work/nothing")" ] || fail "a failed export left files behind"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks"
empty="$work/empty"
mkdir -p "$empty"
git -C "$empty" init -q
if export_tracked_files "$empty" "$work/empty-export" 2>/dev/null; then
  fail "an export of a checkout that tracks nothing reported success"
fi

# Stand-in CodeQL CLI: records what it was asked to scan and writes a SARIF file.
stub="$work/bin"
mkdir -p "$stub"
cat > "$stub/codeql" <<'STUB'
#!/usr/bin/env bash
case "$1" in
  version) echo 2.27.7 ;;
  database)
    db="$3"; src=""; out=""
    for a in "$@"; do
      case "$a" in
        --source-root=*) src="${a#--source-root=}" ;;
        --output=*) out="${a#--output=}" ;;
      esac
    done
    if [ "$2" = create ]; then
      mkdir -p "$db" "$STUB_RECORD"
      printf '%s\n' "$src" > "$STUB_RECORD/source-root"
      (cd "$src" && find . -type f | sed 's|^\./||' | sort) > "$STUB_RECORD/files"
    else
      [ -z "${STUB_FAIL_ANALYZE:-}" ] || exit 1
      printf '{"version":"2.1.0","runs":[]}' > "$out"
    fi
    ;;
esac
exit 0
STUB
chmod +x "$stub/codeql"

# A checkout holding the script under test, one tracked file and one ignored folder.
make_checkout() {
  local dir="$1"
  mkdir -p "$dir/scripts/lib"
  cp "$ROOT/scripts/codeql-local.sh" "$ROOT/scripts/codeql_local_report.py" "$dir/scripts/"
  cp "$ROOT/scripts/lib/tracked_export.sh" "$dir/scripts/lib/"
  printf 'package main\n' > "$dir/main.go"
  printf 'ignored/\n' > "$dir/.gitignore"
  mkdir -p "$dir/ignored"
  printf 'package x\n' > "$dir/ignored/x.go"
  (cd "$dir" && git init -q && git add -A && git -c user.name=t -c user.email=t@example.invalid commit -q -m init)
}

# Runs the script of the checkout at $1 with CodeQL home $2; sets rc, and the
# stand-in's record of the create step goes to $2.rec.
run_codeql_local() {
  local dir="$1" home="$2"
  rc=0
  mkdir -p "$home.rec"
  (cd "$work" && env -u TMUX -u TMUX_PANE -u TMUX_TMPDIR STUB_RECORD="$home.rec" \
     DATAWATCH_CODEQL_HOME="$home" PATH="$stub:$PATH" \
     bash "$dir/scripts/codeql-local.sh" --languages go >"$home.log" 2>&1) || rc=$?
}

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks" (ignored and untracked folders are never scanned)
a="$work/a"
make_checkout "$a/repo"
run_codeql_local "$a/repo" "$a/home"
[ "$rc" -eq 0 ] || fail "codeql-local.sh on a checkout exited $rc: $(tail -3 "$a/home.log")"
grep -qx 'main.go' "$a/home.rec/files" || fail "the scanned copy lacks the tracked main.go"
grep -qx 'internal/docsindex/assets/docs-bm25-index.json' "$a/home.rec/files" || fail "the scanned copy lacks the embed placeholder"
! grep -q '^ignored/' "$a/home.rec/files" || fail "an ignored folder was scanned"
[ "$(cat "$a/home.rec/source-root")" = "$a/home/export" ] || fail "the scan did not read the export copy"
[ ! -e "$a/home/db/go" ] || fail "the database survived a successful analyze"
[ ! -e "$a/home/export" ] || fail "the export copy survived the run"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "The scan reads a copy of the files git tracks" (ignored and untracked folders are never scanned)
b="$work/b"
make_checkout "$b/repo"
snap="$b/repo/.datawatch/validate/head"
mkdir -p "$snap/scripts/lib"
cp "$ROOT/scripts/codeql-local.sh" "$ROOT/scripts/codeql_local_report.py" "$snap/scripts/"
cp "$ROOT/scripts/lib/tracked_export.sh" "$snap/scripts/lib/"
printf 'package main\n' > "$snap/snap.go"
run_codeql_local "$snap" "$b/home"
[ "$rc" -eq 0 ] || fail "codeql-local.sh on a snapshot under an ignored folder exited $rc: $(tail -3 "$b/home.log")"
grep -qx 'snap.go' "$b/home.rec/files" || fail "a snapshot under an ignored folder was scanned empty"
[ "$(cat "$b/home.rec/source-root")" = "$snap" ] || fail "a snapshot under an ignored folder was not scanned in place"

# Source: docs/howto/codeql-local-scan.md, "Prerequisites": "a database that fails is kept and its path is printed"
c="$work/c"
make_checkout "$c/repo"
export STUB_FAIL_ANALYZE=1
run_codeql_local "$c/repo" "$c/home"
unset STUB_FAIL_ANALYZE
[ "$rc" -eq 4 ] || fail "a failed analyze exited $rc, not 4"
[ -d "$c/home/db/go" ] || fail "a database whose analyze failed was removed"
[ ! -e "$c/home/export" ] || fail "the export copy survived a failed run"

cd "$ROOT"
bash -n scripts/codeql-local.sh || fail "scripts/codeql-local.sh has a syntax error"
bash scripts/codeql-local.sh --help >/dev/null || fail "--help does not exit 0"

echo "codeql-local-export_test: OK"
