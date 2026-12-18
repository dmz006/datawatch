#!/usr/bin/env bash
# tags: surface:pwa feature:i18n-observer
# pwa-script: pwa/TS-890.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-890"
story_preflight "surface:pwa feature:i18n-observer" || return 0

run_pwa_story "TS-890"
