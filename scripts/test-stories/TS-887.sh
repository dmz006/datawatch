#!/usr/bin/env bash
# TS-887 — PWA Settings in German: card titles, placeholders, the Container Workers form and the About block show the German values, none the old English
# tags: surface:pwa feature:i18n-settings-view
# pwa-script: pwa/TS-887.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-887"
story_preflight "surface:pwa feature:i18n-settings-view" || return 0

run_pwa_story "TS-887"
