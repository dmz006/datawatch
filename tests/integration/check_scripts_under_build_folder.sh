#!/usr/bin/env bash
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT INT TERM
KS="kill-""server"
FAILS=0
fail() { echo "FAIL $1" >&2; FAILS=$((FAILS + 1)); }
pass() { echo "PASS $1"; }

make_repo() {
    mkdir -p "$1/scripts"
    cp "$ROOT/scripts/check-unsafe-tmux-calls.sh" "$1/scripts/"
}

run_checker() {
    rc=0
    out="$(cd "$1" && bash scripts/check-unsafe-tmux-calls.sh 2>&1)" || rc=$?
}

R="$WORK/build/repo"

# Source: scripts/check-unsafe-tmux-calls.sh, "SCAN_TARGET": a directory is scanned recursively, so a checkout under a build folder is still scanned.
make_repo "$R"
printf '#!/usr/bin/env bash\ntmux %s\n' "$KS" >"$R/scripts/bad.sh"
run_checker "$R"
if [[ $rc -eq 1 && "$out" == *"scripts/bad.sh:2:"* ]]; then
    pass "(a) unsafe script in a checkout under a build folder is flagged and named"
else
    fail "(a) unsafe script in a checkout under a build folder: exit $rc, output: $out"
fi

# Source: scripts/check-unsafe-tmux-calls.sh, "SCAN_TARGET": a directory is scanned recursively, so a checkout under a build folder is still scanned.
rm -rf "$R"
make_repo "$R"
printf '#!/usr/bin/env bash\ntmux list-sessions\n' >"$R/scripts/ok.sh"
run_checker "$R"
if [[ $rc -eq 0 && "$out" == *"in 1 shell file(s)"* ]]; then
    pass "(b) clean script in a checkout under a build folder passes"
else
    fail "(b) clean script in a checkout under a build folder: exit $rc, output: $out"
fi

# Source: recorded defect decision, "Needed": the path exclusion applies to the repository's own build output folder, not to any parent path.
rm -rf "$R"
make_repo "$R"
printf '#!/usr/bin/env bash\ntmux list-sessions\n' >"$R/scripts/ok.sh"
for d in build vendor node_modules sub/build sub/vendor sub/node_modules; do
    mkdir -p "$R/scripts/$d"
    printf '#!/usr/bin/env bash\ntmux %s\n' "$KS" >"$R/scripts/$d/bad.sh"
done
run_checker "$R"
if [[ $rc -eq 0 && "$out" == *"in 1 shell file(s)"* ]]; then
    pass "(c) build, vendor and node_modules folders below the scan target are skipped"
else
    fail "(c) build, vendor and node_modules folders below the scan target: exit $rc, output: $out"
fi
rc=0
out="$(cd "$R" && bash scripts/check-unsafe-tmux-calls.sh scripts// 2>&1)" || rc=$?
if [[ $rc -eq 0 && "$out" == *"in 1 shell file(s)"* ]]; then
    pass "(c) the same folders are skipped when the scan target has a trailing slash"
else
    fail "(c) the same folders with a trailing-slash scan target: exit $rc, output: $out"
fi

# Source: scripts/check-unsafe-tmux-calls.sh, "SCAN_TARGET": a directory is scanned recursively.
mkdir -p "$WORK/stub"
printf '#!/usr/bin/env bash\nprintf %%s "$1" >"$FIND_ARG"\n' >"$WORK/stub/find"
chmod +x "$WORK/stub/find"
out="$(cd "$R" && FIND_ARG="$WORK/find.arg" PATH="$WORK/stub:$PATH" bash scripts/check-unsafe-tmux-calls.sh / 2>&1)"
if [[ "$(cat "$WORK/find.arg" 2>/dev/null)" == "/" ]]; then
    pass "(e) the scan target / is searched as /"
else
    fail "(e) the scan target /: find was given '$(cat "$WORK/find.arg" 2>/dev/null)', output: $out"
fi

# Source: recorded defect decision, "Needed": the path exclusion applies to the repository's own build output folder, not to any parent path.
rm -rf "$WORK/build" "$WORK/other"
mkdir -p "$WORK/other"
if git clone -q --local "$ROOT" "$WORK/build/repo" && git clone -q --local "$ROOT" "$WORK/other/repo"; then
    # Plant one violation in each clone, so a script that checks nothing cannot pass both runs.
    for r in "$WORK/build/repo" "$WORK/other/repo"; do
        printf '# planted\n' >"$r/docs/howto/zz-planted.md"
        printf 'planted BL1\n' >>"$r/README.md"
    done
    for s in check-howto-coverage.sh check-no-internal-refs.sh; do
        rc_b=0
        (cd "$WORK/build/repo" && bash "scripts/$s" >/dev/null 2>&1) || rc_b=$?
        rc_o=0
        (cd "$WORK/other/repo" && bash "scripts/$s" >/dev/null 2>&1) || rc_o=$?
        if [[ $rc_b -eq 1 && $rc_o -eq 1 ]]; then
            pass "(d) $s: exit $rc_b under a build folder and under another folder"
        else
            fail "(d) $s: exit $rc_b under a build folder, $rc_o under another folder"
        fi
    done
else
    fail "(d) git clone --local of the repository failed"
fi

if ((FAILS > 0)); then
    echo "check_scripts_under_build_folder: $FAILS failure(s)" >&2
    exit 1
fi
echo "check_scripts_under_build_folder: ok"
