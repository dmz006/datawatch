#!/usr/bin/env bash
# TS-878 — PWA story and task dialogs of an Automaton in German: the nine converted dialogs, prompts and toasts show the German values, none the old English
# tags: surface:pwa feature:i18n-story-dialogs
# pwa-script: pwa/TS-878.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-878"
story_preflight "surface:pwa feature:i18n-story-dialogs" || return 0

run_pwa_story "TS-878"
