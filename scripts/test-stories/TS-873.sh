#!/usr/bin/env bash
# TS-873 — Dashboard Automaton Timeline card: the Release plans filter is off until turned on, then draws a heading per plan holding its Automata
# tags: surface:pwa feature:dashboard conflict:pwa-pwa
# pwa-script: pwa/timeline-release-plan-filter.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-873"
story_preflight "surface:pwa feature:dashboard conflict:pwa-pwa" || return 0

run_pwa_story "timeline-release-plan-filter"
