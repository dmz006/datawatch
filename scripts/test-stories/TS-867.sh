#!/usr/bin/env bash
# TS-867 — PWA plan page: Remove and Move to another plan on Automaton, Automation and finding rows, and the put-back after a refused move
# tags: surface:pwa feature:pwa conflict:pwa
# pwa-script: pwa/TS-867.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-867"
story_preflight "surface:pwa feature:pwa conflict:pwa" || return 0

run_pwa_story "TS-867"
