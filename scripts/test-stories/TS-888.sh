#!/usr/bin/env bash
# TS-888 — PWA capacity node usage rows, usage back-off card, progress card and Automaton notification source in German: the texts drawn through wrappers and tables show the German values
# tags: surface:pwa feature:i18n-wrapper-places
# pwa-script: pwa/TS-888.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-888"
story_preflight "surface:pwa feature:i18n-wrapper-places" || return 0

run_pwa_story "TS-888"
