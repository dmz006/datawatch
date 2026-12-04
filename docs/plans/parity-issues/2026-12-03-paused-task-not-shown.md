# Parity: a task paused because it is not shown to have arrived (datawatch-app)

Draft only; no issue filed.

## Server behaviour

- `GET /api/schedules`: a held session task can carry `not_typed_again: true`,
  with `rearm_state: waiting_input_box` and the reason in `last_error`. It is
  never typed by datawatch.
- One warning alert per paused task: `Task paused, not shown to have arrived`.
- The session keeps `task_delivery_unverified: true` and cannot read complete
  unless a person sets its state.

## Mobile client

- Do not describe a `not_typed_again` entry as waiting to be typed; show the
  reason, and offer cancel.
- The web app labels such a row "Paused: not shown to have arrived, not typed
  again" (locale key `schedule_rearm_not_typed`, en, de, es, fr, ja).
- No new setting, route or action.
