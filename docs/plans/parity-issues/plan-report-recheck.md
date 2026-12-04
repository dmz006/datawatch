# Mobile parity note: plan coverage report follows plan changes

- **Issue:** not filed (file only)
- **Repo:** dmz006/datawatch-app

## What changed in datawatch (unreleased)

The `plan_coverage` record of an Automaton is recomputed when its stories or tasks change, so an app that edits a plan should re-read the Automaton afterwards. Three server texts now also name editing the plan as a remedy: the Approve refusal, the lane fill `plan_coverage_blocked` reason and the priority stall remedy.

## App surface requested

None new. Re-read the Automaton after a story or task change and show the server texts as sent.

## Parity surface

REST, MCP, CLI, comm channel: no new input or field. YAML/config: none. PWA: no new control; the panel already redraws after an edit.
