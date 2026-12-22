#!/usr/bin/env bash
# Stand-in: thin wrapper forwarding to the PWA runner for pwa/rel-hq34-b4-52.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-898"
story_preflight "surface:pwa feature:settings-registry-retired" || return 0

run_pwa_story "rel-hq34-b4-52"
