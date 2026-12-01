# Parity: a schedule that started a session reads "started" (datawatch-app)

Draft only; no issue filed.

## Server behaviour

- `GET /api/schedules` and `GET /api/schedule`: a `spawn` or `new_session`
  schedule with no further fire has `state: "started"` (before: `"done"`). This
  is a new value of `state`. `?state=done` no longer lists these;
  `?state=started` does. `done` now means only a command that was typed.
- New read-only fields on spawn and new-session entries, also on recurring ones
  that are still `pending`: `started_session_id`, `started_session_state` (that
  session's state, or `unknown`) and `started_session_note` (set when the command
  was not run, with the reason, has not been typed yet, or reported nothing).
- A new one-time `shell` session ends `complete` or `failed` by its command's
  exit. Its session record has `one_time_shell`; `one_time_shell.held` is why the
  command was not run, and it is also a pending held schedule (`kind:
  "held_input"`, `rearm_state: "waiting_input_box"`, `last_error`).

## Mobile client

- Treat `started` as its own state. Do not show it with the success colour or
  the word "done", and do not drop the row as unknown.
- Show a line that links `started_session_id` and shows
  `started_session_state`, with the note when set. Colour `failed` as an error;
  colour `complete` as success only when there is no note.
- New string in en, de, es, fr and ja (web key `schedule_started_session`).
