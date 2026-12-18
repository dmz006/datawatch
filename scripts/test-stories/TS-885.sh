#!/usr/bin/env bash
# TS-885 — PWA push, memory test, device alias and knowledge graph panels in German: the converted texts and toasts show the German values, none the old English
# tags: surface:pwa feature:i18n-settings-panels
# pwa-script: pwa/TS-885.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-885"
story_preflight "surface:pwa feature:i18n-settings-panels" || return 0

run_pwa_story "TS-885"
