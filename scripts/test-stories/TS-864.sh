#!/usr/bin/env bash
# TS-864 — Projects timeline: a release plan is listed in All, opens to its themes, and its Automation item opens to its Automata
# tags: surface:pwa feature:projects-cards conflict:pwa-pwa
# pwa-script: pwa/projects-release-plan-timeline.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-864"
story_preflight "surface:pwa feature:projects-cards conflict:pwa-pwa" || return 0

run_pwa_story "projects-release-plan-timeline"
