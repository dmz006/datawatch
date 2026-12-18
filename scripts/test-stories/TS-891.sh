#!/usr/bin/env bash
# TS-891 — PWA Settings in German: the compute node list, the node and LLM edit forms and the model pull messages show the German values, none the old English
# tags: surface:pwa feature:i18n-compute-llm-forms
# pwa-script: pwa/TS-891.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-891"
story_preflight "surface:pwa feature:i18n-compute-llm-forms" || return 0

run_pwa_story "TS-891"
