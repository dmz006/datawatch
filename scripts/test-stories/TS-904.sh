#!/usr/bin/env bash
# tags: surface:pwa feature:header-more-expand-window conflict:pwa
# pwa-script: pwa/TS-904.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-904"
story_preflight "surface:pwa feature:header-more-expand-window conflict:pwa" || return 0

run_pwa_story "TS-904"
