#!/usr/bin/env bash
# TS-894 — PWA Settings: the "Dependency update enabled" switch
# tags: surface:pwa feature:settings conflict:config conflict:pwa-pwa
# pwa-script: pwa/TS-894.mjs
#
# Drives autonomous.automation.dependency_update.enabled from the Automata
# settings tab in a real browser against the sandbox daemon: the switch row
# renders with its label and help title, it shows off while the daemon reads
# false, switching it on makes GET /api/config read true, and switching it off
# reads false again. The original value is restored at the end.
# See pwa/TS-894.mjs header.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-894"
story_preflight "surface:pwa feature:settings conflict:config conflict:pwa-pwa" || return 0

run_pwa_story "TS-894"
