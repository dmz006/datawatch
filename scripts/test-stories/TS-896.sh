#!/usr/bin/env bash
# TS-896 — PWA daemon replies: a notification frame with the code session_not_found shows the German translated text in the alert dock
# tags: surface:pwa feature:daemon-replies conflict:pwa
# pwa-script: pwa/TS-896.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-896"
story_preflight "surface:pwa feature:daemon-replies conflict:pwa" || return 0

run_pwa_story "TS-896"
