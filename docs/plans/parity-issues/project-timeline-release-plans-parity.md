# [parity] Project timeline shows release plans as groups that open on demand (datawatch-app follow-up)

**Not filed.** Draft written 2026-12-01; the issue belongs on the `dmz006/datawatch-app` repository and is for the operator to file. Writing this file changes no mobile code.

**Android and iPhone are tracked here, not changed here.**

## What changed in datawatch

The Projects timeline now lists each release plan as one row beside the arcs. Opening the row loads its items, grouped under their themes, one page at a time. Nothing else on the timeline is re-read when a plan opens. The All view shows release plans with the arcs, and the plan size limit is now 2000 items.

- Web: a `release_plan` row expands with `level=automata&parent=<plan id>`; its items carry `theme` and the reply carries `themes` (id, name, items). A theme name heads each group. The old 40-row cut-off is gone; each level pages with **Load more**.
- REST `GET /api/projects/{name}/timeline`: row kinds `release_plan` and `automation` added; `theme` on rows; `themes` on the plan-items reply; the plan id is accepted as `parent`. The OpenAPI description is updated to match.
- Held Automations under a plan (kind `automation`) open with `level=automata&parent=<automation id>`, as an arc does.
- No new setting. The timeline stays a read; nothing is stored.

## What the mobile app needs

- A project timeline that shows release-plan rows next to arcs, with a row kind it does not know yet drawn as a plain group and not dropped.
- On open, one call with `level=automata&parent=<plan id>`, then `limit`/`cursor` for more; group the items by `theme`, using the reply's `themes` names. Do not reload the top level when a plan opens.
- Strings: none are new in datawatch for this change; the theme headers are the server's own names.

## Surfaces

| Surface | Touched |
|---|---|
| Web app | Yes |
| REST | Yes (read-only timeline: kinds, `theme`, `themes`, plan `parent`) |
| MCP, CLI, comm | Same read as REST (`project_timeline`, `projects timeline`, `project timeline`); no new flags in this change |
| YAML, config | No |
| Android, iPhone | Not changed here; tracked in datawatch-app |
