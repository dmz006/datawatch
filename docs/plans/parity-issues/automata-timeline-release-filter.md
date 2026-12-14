# [parity] Automata timeline: the release plans filter (datawatch-app follow-up)

**Not filed.** This is the tracked draft for the `dmz006/datawatch-app` repository.

**Android and iPhone are tracked here, not changed here.**

## What changed in datawatch

The timeline has a filter for release plans, off until turned on.

- REST: `GET /api/autonomous/timeline?release_plans=true` adds `release_plans[]` with `id`, `title`, `release`, `state` and `automaton_ids` (only Automata that are in the chart). Without the parameter the answer is unchanged. With plan records off the key is absent.
- MCP: `autonomous_timeline` argument `release_plans`. CLI: `datawatch autonomous timeline --release-plans`. Chat: `timeline release_plans=on`.
- Web: a **Release plans** checkbox in the Automaton Timeline card's filter bar. Checked, each project shows a heading per plan (title and release) with its Automata under it, then the other Automata.

There is no new setting.

## What the mobile app needs

- A "Release plans" switch on its Automata timeline, off at first, that sends `release_plans=true`.
- The same grouping: within a project, a heading per plan and its Automata, then the rest. No bar for the plan.
- The string `timeline_card_filter_release_plans` is in all five web locales; reuse the wording.
