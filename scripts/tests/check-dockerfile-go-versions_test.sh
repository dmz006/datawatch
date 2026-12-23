#!/usr/bin/env bash
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CHECK="$HERE/../check-dockerfile-go-versions.sh"

FAILURES=0
pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1" >&2; FAILURES=$((FAILURES + 1)); }

TMPROOT="$(mktemp -d)"
trap 'rm -rf "$TMPROOT"' EXIT

N=0
new_repo() {
  N=$((N + 1))
  local d="$TMPROOT/r$N"
  mkdir -p "$d"
  printf 'module example.test\n\ngo 1.26.12\n' > "$d/go.mod"
  git -C "$d" init -q
  printf '%s\n' "$d"
}

write_dockerfile() {
  mkdir -p "$(dirname "$1/$2")"
  printf 'ARG GO_VERSION=%s\nFROM golang:${GO_VERSION}-bookworm\n' "$3" > "$1/$2"
}

expect() {
  local want="$1" name="$2" repo="$3" needle="${4:-}" rc=0 out
  out="$(DOCKERFILE_CHECK_ROOT="$repo" bash "$CHECK" 2>&1)" || rc=$?
  if [[ "$want" == pass && $rc -ne 0 ]] || [[ "$want" == fail && $rc -eq 0 ]]; then
    fail "$name (expected $want, exit $rc)"
    return
  fi
  if [[ -n "$needle" && "$out" != *"$needle"* ]]; then
    fail "$name (output lacks '$needle')"
    return
  fi
  pass "$name"
}

# Source: scripts/check-dockerfile-go-versions.sh, header: "catches any tracked Dockerfile's exact-pinned `ARG GO_VERSION=X.Y.Z` falling behind go.mod's `go` directive"
r=$(new_repo)
write_dockerfile "$r" Dockerfile.dev 1.26.6
git -C "$r" add -A
expect fail "root Dockerfile.dev pinned below go.mod fails and is named" "$r" "Dockerfile.dev"

# Source: AGENT.md, "Section D — GH releases only": every docker/dockerfiles/Dockerfile.*'s exact-pinned ARG GO_VERSION is >= go.mod's go directive
r=$(new_repo)
write_dockerfile "$r" docker/dockerfiles/Dockerfile.x 1.26.6
git -C "$r" add -A
expect fail "docker/dockerfiles pin below go.mod still fails" "$r" "docker/dockerfiles/Dockerfile.x"

# Source: AGENT.md, "Section D — GH releases only": every docker/dockerfiles/Dockerfile.*'s exact-pinned ARG GO_VERSION is >= go.mod's go directive
r=$(new_repo)
write_dockerfile "$r" Dockerfile.dev 1.26.12
write_dockerfile "$r" docker/dockerfiles/Dockerfile.x 1.26.13
git -C "$r" add -A
expect pass "pins at or above go.mod pass" "$r"

# Source: scripts/check-dockerfile-go-versions.sh, header: "only exact three-component pins are checked here"
r=$(new_repo)
write_dockerfile "$r" Dockerfile.dev 1.26
git -C "$r" add -A
expect pass "two-part floating pin is skipped" "$r"

# Source: scripts/check-dockerfile-go-versions.sh, header: "catches any tracked Dockerfile's exact-pinned `ARG GO_VERSION=X.Y.Z` falling behind go.mod's `go` directive"
r=$(new_repo)
write_dockerfile "$r" Dockerfile.dev 1.26.12
git -C "$r" add -A
write_dockerfile "$r" Dockerfile.untracked 1.26.6
expect pass "a Dockerfile that is not tracked is not read" "$r"

# Source: scripts/check-dockerfile-go-versions.sh, list_dockerfiles: "not a git checkout; scanning every Dockerfile under"
r="$TMPROOT/plain"
mkdir -p "$r"
printf 'module example.test\n\ngo 1.26.12\n' > "$r/go.mod"
write_dockerfile "$r" Dockerfile.dev 1.26.6
expect fail "outside a git checkout the whole tree is scanned" "$r" "not a git checkout"

# Source: scripts/check-dockerfile-go-versions.sh, header: "catches any tracked Dockerfile's exact-pinned `ARG GO_VERSION=X.Y.Z` falling behind go.mod's `go` directive"
for p in Dockerfile sub/Dockerfile; do
  r=$(new_repo)
  write_dockerfile "$r" "$p" 1.26.6
  git -C "$r" add -A
  expect fail "$p pinned below go.mod fails and is named" "$r" "$p pins"
done

if [[ $FAILURES -gt 0 ]]; then
  echo "$FAILURES case(s) failed" >&2
  exit 1
fi
echo "all cases passed"
