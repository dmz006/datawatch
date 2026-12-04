# Parity: mark done on a task a restart cut off (datawatch-app)

Draft only; no issue filed.

## Server behaviour

A task whose `failure_reason.source` is `restart-cut-off-hold` is held for the
operator. `POST /api/autonomous/prds/{id}/resolve_task_review` with action
`accept` from the operator completes it on their word; `retry` and `cancel` work
as for any held task. With the question channel on, a question offers the same
three answers (`accept`, `retry`, `cancel`).

## Mobile client

- On such a task show "It already happened: mark done" beside Retry and Cancel.
- Confirm first: datawatch runs no check on the task and does not run it again.
- New strings in en, de, es, fr and ja.
