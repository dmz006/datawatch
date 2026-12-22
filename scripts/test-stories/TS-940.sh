#!/usr/bin/env bash
# TS-940 — PWA Sessions: the Filters sheet closes by every path
# tags: surface:pwa feature:sessions
# pwa-script: pwa/TS-940.mjs
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
CURRENT_STORY="TS-940"
story_preflight "surface:pwa feature:sessions" || return 0

_ts940_tmux="${TMUX-}"; _ts940_tmux_set="${TMUX+x}"
_ts940_tmpdir="${TMUX_TMPDIR-}"; _ts940_tmpdir_set="${TMUX_TMPDIR+x}"
unset TMUX TMUX_TMPDIR
run_pwa_story "TS-940"
[[ -n "$_ts940_tmux_set" ]] && export TMUX="$_ts940_tmux"
[[ -n "$_ts940_tmpdir_set" ]] && export TMUX_TMPDIR="$_ts940_tmpdir"
unset _ts940_tmux _ts940_tmux_set _ts940_tmpdir _ts940_tmpdir_set
