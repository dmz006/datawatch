#!/usr/bin/env bash
# TS-886 — PWA sessions, new session, scheduling, directory browser, chat and Automaton detail in German: the converted texts show the German values, none the old English
# tags: surface:pwa feature:i18n-sessions-views
# pwa-script: pwa/TS-886.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-886"
story_preflight "surface:pwa feature:i18n-sessions-views" || return 0

run_pwa_story "TS-886"
