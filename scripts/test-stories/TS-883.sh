#!/usr/bin/env bash
# TS-883 — PWA settings, ACME and LLM toasts, profile delete and Automaton modals in German: the converted texts show the German values, none the old English
# tags: surface:pwa feature:i18n-settings-modals
# pwa-script: pwa/TS-883.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-883"
story_preflight "surface:pwa feature:i18n-settings-modals" || return 0

run_pwa_story "TS-883"
