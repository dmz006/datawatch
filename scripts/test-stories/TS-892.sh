#!/usr/bin/env bash
# TS-892 — PWA Settings in German: the Comms and Compute tab field labels and two backend popups show the whole German text, none the old English
# tags: surface:pwa feature:i18n-settings-field-tables
# pwa-script: pwa/TS-892.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-892"
story_preflight "surface:pwa feature:i18n-settings-field-tables" || return 0

run_pwa_story "TS-892"
