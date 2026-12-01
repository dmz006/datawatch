# Input boxes, empty and not (recorded)

Real `tmux capture-pane -e -p` screens of the two approved agents, recorded
2026-11-27 with Claude Code 2.1.332 and the installed pi, each run in a sandbox
with no network, an empty home folder and its own tmux server. Where an agent
had to be mid-turn, its model address was a local socket that never answers.
Only home paths are replaced.

Both agents hide the terminal's own cursor and draw it as one reverse-video
cell (SGR 7). Typed text is plain. `claude-nocolor-*` is Claude as datawatch
launches it (`NO_COLOR=1`): there Claude draws its placeholder with no dimming
at all, so `claude-nocolor-queued-placeholder` differs from
`claude-nocolor-typed-home` only in its words. `claude-colour-*` is Claude
without `NO_COLOR`: the placeholder is dim (SGR 2) after the cursor cell.
