#!/usr/bin/env bash
# TS-874 — PWA daemon replies: a notification frame with only a code and values shows the translated text in the alert dock
# tags: surface:pwa feature:daemon-replies conflict:pwa
# pwa-script: pwa/TS-874.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-874"
story_preflight "surface:pwa feature:daemon-replies conflict:pwa" || return 0

run_pwa_story "TS-874"
