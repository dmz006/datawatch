#!/usr/bin/env bash
# TS-862 — PWA: a paused task row says it is not typed again
# tags: surface:pwa feature:schedules conflict:pwa-pwa
# pwa-script: pwa/TS-862.mjs
# See pwa/TS-862.mjs header.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-862"
story_preflight "surface:pwa feature:schedules conflict:pwa-pwa" || return 0

run_pwa_story "TS-862"
