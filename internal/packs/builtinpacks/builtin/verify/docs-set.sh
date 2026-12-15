#!/usr/bin/env bash
# Verification for the docs-set standard task. A project keeps its own set
# of documents, so only the ones it tracks or the change touched are checked.
set -u
top="$(git rev-parse --show-toplevel 2>/dev/null)" || {
  printf '%s\n' "not a git repository: cannot tell which documents the change touched"
  exit 1
}
cd "$top" || exit 1
fail=0
say() { printf '%s\n' "$*"; }

for f in docs/README.md docs/operations.md docs/datawatch-definitions.md; do
  if git cat-file -e "HEAD:$f" 2>/dev/null && [ ! -s "$f" ]; then
    say "missing or empty file: $f"
    fail=1
  fi
done

# On the default branch itself only its remote copy can show where the work started.
current="$(git symbolic-ref -q --short HEAD || true)"
named="$(git symbolic-ref -q --short refs/remotes/origin/HEAD || true)"
ref=""
for b in ${named#origin/} main master; do
  if [ "$b" != "$current" ] && git rev-parse -q --verify "refs/heads/$b^{commit}" >/dev/null; then
    ref="refs/heads/$b"
  elif git rev-parse -q --verify "refs/remotes/origin/$b^{commit}" >/dev/null; then
    ref="refs/remotes/origin/$b"
  else
    continue
  fi
  break
done

if ! git rev-parse -q --verify "HEAD^{commit}" >/dev/null; then
  base="$(git hash-object -t tree /dev/null)"
elif [ -z "$ref" ] || ! base="$(git merge-base HEAD "$ref")"; then
  base=HEAD
fi

touched=0
while IFS= read -r -d '' f; do
  touched=1
done < <(git diff -z --name-only --no-renames "$base" -- docs; git ls-files -z --others --exclude-standard -- docs)
if [ "$touched" -eq 0 ]; then
  say "the change touched nothing under docs/: no document was added, changed or removed"
  exit 1
fi

while IFS= read -r -d '' f; do
  if [ ! -s "$f" ]; then
    say "empty document: $f"
    fail=1
  fi
done < <(git diff -z --name-only --no-renames --diff-filter=d "$base" -- docs; git ls-files -z --others --exclude-standard -- docs)
exit $fail
