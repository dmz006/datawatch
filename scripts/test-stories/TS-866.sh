#!/usr/bin/env bash
# TS-866 — PWA settings saves: Default LLM backend, a Proxy setting, the Git hosts list and the config editor are stored
# tags: surface:pwa feature:pwa conflict:pwa
# pwa-script: pwa/TS-866.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-866"
story_preflight "surface:pwa feature:pwa conflict:pwa" || return 0

run_pwa_story "TS-866"
