#!/usr/bin/env bash
# TS-871 — PWA Settings: the removed shared-cache sweep row is not drawn
# tags: surface:pwa feature:automaton-cleanup conflict:pwa-pwa
# pwa-script: pwa/TS-871.mjs
# See pwa/TS-871.mjs header.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-871"
story_preflight "surface:pwa feature:automaton-cleanup conflict:pwa-pwa" || return 0

run_pwa_story "TS-871"
