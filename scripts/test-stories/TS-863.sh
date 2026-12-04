#!/usr/bin/env bash
# TS-863 — the plan coverage report follows plan changes and gates approve
# Source: docs/howto/plan-coverage-filters.md "After you change the plan".
# tags: surface:api feature:automata conflict:llm
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-863"
story_preflight "surface:api feature:automata conflict:llm" || return 0

_story_ts_863() {
  if [[ "$(t3_check_autonomous)" != "yes" ]]; then skip "autonomous disabled"; return; fi
  local repo atm atm_id status="" i
  repo=$(mktemp -d "${TMPDIR:-/tmp}/ts863-repo-XXXXXX")
  git -C "$repo" init -q -b main
  echo "# ts863 fixture" > "$repo/README.md"
  git -C "$repo" add README.md
  git -C "$repo" -c user.email=ts863@example.invalid -c user.name=ts863 commit -qm init
  atm=$(api POST /api/autonomous/prds "{\"spec\":\"Notes review placeholder\",\"project_dir\":\"$repo\",\"backend\":\"ollama\",\"effort\":\"low\"}")
  atm_id=$(echo "$atm" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("id",""))' 2>/dev/null || echo "")
  if [[ -z "$atm_id" ]]; then ko "could not create Automaton: $(echo "$atm" | head -c 200)"; return; fi
  add_cleanup automaton "$atm_id"
  local base="/api/autonomous/prds/$atm_id"
  api POST "$base/decompose" '{}' >/dev/null
  for i in $(seq 1 100); do
    status=$(api GET "$base" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("status",""))' 2>/dev/null || echo "")
    [[ "$status" == "needs_review" ]] && break
    sleep 3
  done
  if [[ "$status" != "needs_review" ]]; then skip "decompose did not reach needs_review (status=$status)"; return; fi

  # Replace the planned stories with one task whose report is known.
  local resp story_id old_ids task_id
  resp=$(api POST "$base/add_story" '{"title":"Notes","description":"Notes."}')
  story_id=$(echo "$resp" | python3 -c 'import json,sys;print(json.load(sys.stdin)["stories"][-1]["id"])' 2>/dev/null || echo "")
  old_ids=$(echo "$resp" | python3 -c 'import json,sys;print(" ".join(s["id"] for s in json.load(sys.stdin)["stories"][:-1]))' 2>/dev/null || echo "")
  if [[ -z "$story_id" ]]; then ko "add_story returned no story id: $(echo "$resp" | head -c 200)"; return; fi
  for i in $old_ids; do api POST "$base/remove_story" "{\"story_id\":\"$i\"}" >/dev/null; done
  resp=$(api POST "$base/add_task" "{\"story_id\":\"$story_id\",\"title\":\"Review\",\"spec\":\"Review the notes.\"}")
  task_id=$(echo "$resp" | python3 -c 'import json,sys;print(json.load(sys.stdin)["stories"][-1]["tasks"][-1]["id"])' 2>/dev/null || echo "")
  if [[ -z "$task_id" ]]; then ko "add_task returned no task id: $(echo "$resp" | head -c 200)"; return; fi

  _ts863_kinds() {
    api GET "$base/plan_coverage" | python3 -c 'import json,sys
r=json.load(sys.stdin)["plan_coverage"]
print(r["mode"], ",".join(sorted({f.get("Kind") or f.get("kind") for f in r.get("findings") or []})) or "none")' 2>/dev/null
  }
  _ts863_expect() { # <step> <kinds>
    local got; got=$(_ts863_kinds)
    save_evidence TS-863 "$1.txt" "$got"
    [[ "$got" == "block $2" ]] && return 0
    ko "$1: report is '$got', want 'block $2'"; return 1
  }
  _ts863_refused() { # <step>
    local out; out=$(api_code POST "$base/approve" '{}')
    save_evidence TS-863 "$1.txt" "$out"
    if echo "$out" | grep -q '__HTTP_CODE_200__' || ! echo "$out" | grep -q 'plan-coverage gate'; then
      ko "$1: approve was not refused by the plan coverage gate: $(echo "$out" | head -c 200)"; return 1
    fi
  }
  _ts863_edit() { api POST "$base/edit_task" "{\"task_id\":\"$task_id\",$1}" >/dev/null; }

  _ts863_expect 1_added_without_reason missing_verification || return
  _ts863_refused 2_refused || return
  _ts863_edit '"verification_script_reason":"read check only"'
  _ts863_expect 3_reason_given none || return
  _ts863_edit '"new_spec":"Read internal/ts863-nothere/parser.go"'
  _ts863_expect 4_edit_fails unresolved_file || return
  _ts863_refused 5_refused || return
  _ts863_edit '"new_spec":"Review the notes."'
  _ts863_expect 6_edit_fixed none || return
  resp=$(api POST "$base/add_task" "{\"story_id\":\"$story_id\",\"title\":\"Look\",\"spec\":\"Look at the notes.\"}")
  local extra; extra=$(echo "$resp" | python3 -c 'import json,sys;print(json.load(sys.stdin)["stories"][-1]["tasks"][-1]["id"])' 2>/dev/null || echo "")
  _ts863_expect 7_add_fails missing_verification || return
  _ts863_refused 8_refused || return
  api POST "$base/remove_task" "{\"story_id\":\"$story_id\",\"task_id\":\"$extra\"}" >/dev/null
  _ts863_expect 9_removed none || return
  local code
  code=$(api_code POST "$base/approve" '{}' | grep -oP '__HTTP_CODE_\K[0-9]+' || echo 0)
  rm -rf "$repo"
  if [[ "$code" == "200" ]]; then ok "plan report followed edit, add and remove; approve refused while failing and accepted once fixed"; else ko "approve after the fix returned $code"; fi
}
_story_ts_863
