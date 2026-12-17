#!/usr/bin/env bash
# TS-877 — PWA header in German: the title, aria-label and server name of the 12 header and button elements are German, none is the old English
# tags: surface:pwa feature:i18n-header
# pwa-script: pwa/TS-877.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-877"
story_preflight "surface:pwa feature:i18n-header" || return 0

run_pwa_story "TS-877"
