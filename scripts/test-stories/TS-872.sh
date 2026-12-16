#!/usr/bin/env bash
# TS-872 — PWA scroll mode on a full-screen session: Page Up and Page Down reach the program, leaving sends no Escape
# tags: surface:pwa feature:pwa conflict:pwa
# pwa-script: pwa/TS-872.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-872"
story_preflight "surface:pwa feature:pwa conflict:pwa" || return 0

run_pwa_story "TS-872"
