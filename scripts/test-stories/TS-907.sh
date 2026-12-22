#!/usr/bin/env bash
# tags: surface:pwa feature:header-pause-icon-narrow conflict:pwa
# pwa-script: pwa/TS-907.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-907"
story_preflight "surface:pwa feature:header-pause-icon-narrow conflict:pwa" || return 0

run_pwa_story "TS-907"
