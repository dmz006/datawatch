#!/usr/bin/env bash
# tags: surface:pwa feature:settings-registry-retired
# pwa-script: pwa/registry-settings-retired.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-898"
story_preflight "surface:pwa feature:settings-registry-retired" || return 0

run_pwa_story "registry-settings-retired"
