# Mobile parity note: mark on tasks datawatch appends

- **Issue:** not filed (file only)
- **Repo:** dmz006/datawatch-app

## What changed in datawatch (unreleased)

Task objects (`GET /api/autonomous/prds/{id}`) may carry `daemon_added: true`: datawatch appended the task from a standard task, and the plan check reports no missing verification script and no unresolved file for it. The field is response-only. No request sets it, and editing the task removes it.

## App surface requested

None. The web app does not show the field. An app that ignores it behaves as before.

## Parity surface

REST: response field only. MCP, CLI, comm channel: see the task as REST returns it; no new input. YAML/config: none (no setting). PWA, Android, iPhone: excluded, nothing is shown or set.
