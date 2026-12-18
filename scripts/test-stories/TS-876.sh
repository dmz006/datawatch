#!/usr/bin/env bash
# TS-876 — PWA update overlay and About update line read the active locale bundle, never English
# tags: surface:pwa feature:pwa conflict:pwa
# pwa-script: pwa/TS-876.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-876"
story_preflight "surface:pwa feature:pwa conflict:pwa" || return 0

run_pwa_story "TS-876"
