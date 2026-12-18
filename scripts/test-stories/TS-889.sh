#!/usr/bin/env bash
# TS-889 — PWA general settings labels in German: every converted label shows its whole German value, none the old English
# tags: surface:pwa feature:i18n-general-settings
# pwa-script: pwa/TS-889.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-889"
story_preflight "surface:pwa feature:i18n-general-settings" || return 0

run_pwa_story "TS-889"
