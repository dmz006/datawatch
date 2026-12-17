#!/usr/bin/env bash
# TS-875 — PWA alerts: an alert is a code and values, and the alert dock and the Alerts tab show its translation
# tags: surface:pwa feature:alerts conflict:pwa
# pwa-script: pwa/TS-875.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-875"
story_preflight "surface:pwa feature:alerts conflict:pwa" || return 0

run_pwa_story "TS-875"
