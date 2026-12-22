#!/usr/bin/env bash
# tags: surface:pwa feature:header-automata-strip-filter-off conflict:pwa
# pwa-script: pwa/TS-908.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-908"
story_preflight "surface:pwa feature:header-automata-strip-filter-off conflict:pwa" || return 0

run_pwa_story "TS-908"
