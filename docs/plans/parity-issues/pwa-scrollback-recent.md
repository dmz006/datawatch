Draft only. No issue has been filed on any tracker.

# [sync] Scroll mode on a full-screen session: Page Up/Down go to the app, and leaving scroll mode uses a new command

## What changed in the daemon

- The WebSocket `command` texts `tmux-copy-mode <id>`, `tmux-page-up <id>` and
  `tmux-page-down <id>` now check whether the session's pane is on the
  terminal's alternate screen (a full-screen program such as Claude Code's
  agents view). tmux keeps no history for that screen.
  - `tmux-copy-mode`: on the alternate screen the daemon does not enter
    copy-mode and answers `[<id>] Full-screen app: Page Up / Page Down go to the app`.
  - `tmux-page-up` / `tmux-page-down`: on the alternate screen the daemon sends
    Page Up / Page Down to the program. A pane that is already in copy-mode
    keeps the copy-mode scroll.
  - Any other pane behaves as before.
- New command text `tmux-scroll-exit <id>`: cancels copy-mode only when the
  pane is in it; otherwise it does nothing and answers `[<id>] not in scroll mode`.

## Affected area

- The Android and iPhone session terminal's scroll mode (datawatch-app). When
  it leaves scroll mode it must send `tmux-scroll-exit <id>` instead of
  `sendkey <id>: Escape`; otherwise Escape reaches a full-screen program (in
  Claude Code, Escape interrupts the running turn).

## Expected behaviour

- The same Page Up / Page Down buttons and the same command texts as before.
- No new label, no new field, no new route, no new setting.
