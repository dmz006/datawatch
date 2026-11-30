# Parity draft for datawatch-app: allowed uses on a model entry

File only; no issue has been opened.

## What the daemon does
Each LLM entry has `uses`, a list of `plan`, `task`, `check`, `helper`. Empty
means the default for its kind: claude-code, pi and pi-prompt get plan, task
and check; ollama gets helper; every other kind gets nothing. Automated work
the entry does not allow is refused with a reason that starts
`model use refused:`. A session the operator starts is not limited.

## What the app needs
- LLM edit screen: an **Allowed uses** field (comma-separated), shown from the
  entry's `uses`. Always send the list on save; `[]` restores the default.
- Hint text: "Automated work this entry may do: plan, task, check, helper.
  Empty = the default for its kind."
- An update that does not carry `uses` must not clear it (the daemon keeps it).
- Show the refusal reason wherever a task, planning failure or verdict reason
  is already shown. No new screen.

## API
`GET /api/llms`, `GET|PUT /api/llms/{name}`, `POST /api/llms`: `uses`.
