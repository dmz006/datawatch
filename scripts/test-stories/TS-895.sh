#!/usr/bin/env bash
# TS-895 — PWA Automation budget: emptying the ceiling in the budget dialog clears the whole policy (the record's budget_policy goes away, not a zero-ceiling stub) and the cleared state survives a reload, so the operator sees an empty budget field, not a $0 budget
# tags: surface:pwa feature:automata conflict:pwa
# pwa-script: pwa/TS-895.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-895"
story_preflight "surface:pwa feature:automata conflict:pwa" || return 0

run_pwa_story "TS-895"
