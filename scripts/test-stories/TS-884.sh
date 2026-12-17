#!/usr/bin/env bash
# TS-884 — PWA dashboard, smoke run card, timeline, certificates card, peer overview and token prompt in German: the converted texts show the German values, none the old English
# tags: surface:pwa feature:i18n-dashboard
# pwa-script: pwa/TS-884.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-884"
story_preflight "surface:pwa feature:i18n-dashboard" || return 0

run_pwa_story "TS-884"
