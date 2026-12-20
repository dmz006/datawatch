#!/usr/bin/env bash
# tags: surface:pwa feature:header-selector conflict:pwa
# pwa-script: pwa/TS-897.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-897"
story_preflight "surface:pwa feature:header-selector conflict:pwa" || return 0

run_pwa_story "TS-897"
