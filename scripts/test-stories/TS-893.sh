#!/usr/bin/env bash
# TS-893 — PWA Automaton rows, stories, tasks and the New Automaton dialog in German: the converted texts show the German values, none the old English
# tags: surface:pwa feature:i18n-automaton-rows
# pwa-script: pwa/TS-893.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-893"
story_preflight "surface:pwa feature:i18n-automaton-rows" || return 0

run_pwa_story "TS-893"
