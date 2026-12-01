# Parity: show a message held for the input box (datawatch-app)

Draft only; no issue filed.

## Server behaviour

Nothing datawatch or another session sends is typed over unsent text. A held
message is a pending command schedule.

- `GET /api/schedules`: `rearm_state: "waiting_input_box"`,
  `last_fire_result: "held"`, the reason in `last_error`, `held_since`. A message
  that was not already a schedule has `kind: "held_input"` and `held_source`.
- `POST /api/sessions/send` from a sender that is not a person answers `202` with
  `{"ok": false, "held": true, "schedule_id": "...", "error": "..."}`.
- One warn alert per wait: "Message waiting for the input box: ...".

## Mobile client

- In the schedule list show "Waiting for the input box" with the reason, and keep
  cancel available.
- Treat `202` with `held` as accepted and waiting, not as sent and not as failed.
- Input a person types or sends in the app is not held.
- New strings in en, de, es, fr and ja.
