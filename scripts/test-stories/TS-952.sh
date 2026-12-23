#!/usr/bin/env bash
# tags: surface:pwa feature:capacity-pool-summary conflict:pwa
# pwa-script: pwa/TS-952.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-952"
story_preflight "surface:pwa feature:capacity-pool-summary conflict:pwa" || return 0

run_pwa_story "TS-952"
