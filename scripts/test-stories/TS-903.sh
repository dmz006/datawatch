#!/usr/bin/env bash
# tags: surface:pwa feature:header-more-menu-every-page conflict:pwa
# pwa-script: pwa/TS-903.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-903"
story_preflight "surface:pwa feature:header-more-menu-every-page conflict:pwa" || return 0

run_pwa_story "TS-903"
