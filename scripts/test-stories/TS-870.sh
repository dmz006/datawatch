#!/usr/bin/env bash
# TS-870 — PWA post-ship hook editor: a new hook offers no registry_row and starts as parity_issue; a chosen built-in survives a kind toggle
# tags: surface:pwa feature:post-ship-hooks conflict:pwa
# pwa-script: pwa/TS-870.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-870"
story_preflight "surface:pwa feature:post-ship-hooks conflict:pwa" || return 0

run_pwa_story "TS-870"
