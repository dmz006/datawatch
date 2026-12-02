# [sync] Council runs: running state and restart note shown, and a stuck run can be cancelled

Draft only. No issue has been filed on any tracker.

## Affected area

The council run list and run viewer in every client: the PWA (already updated), the Android and iOS apps (datawatch-app), plus the cancel action on a run shown as running.

## What changed in the daemon

- A council run that was cut off by a restart and cannot run again (no LLM configured, or none of its personas left) stays shown as running with a `note` saying why. Before this change, Cancel answered 404 for it. Now Cancel ends it: it is saved as cancelled, is not resumed at the next start, and stays cancelled after any later restart.
- The run list (`GET /api/council/runs`) and the run detail carry `running` and `note` on every run, (these two fields are not yet described in the council how-to or the openapi file).

## What the PWA already does

- Recent Runs rows: a `running` badge when the run is still running, and a `Note:` line under the row when the run has a note.
- Run viewer: `running` next to the mode and personas line, and a `Note:` line under it when the run has a note.
- Locale keys, present in all five locales (en, de, es, fr, ja):
  - `council_status_running`: "running" (en)
  - `council_note_label`: "Note" (en)

The note text itself comes from the daemon in English, as the REST and MCP responses already return it.

## Expected behavior in the apps

1. Run list: show a running run as running, and show its `note` when present.
2. Run detail: the same, next to the mode and personas.
3. Cancel: a run shown as running must accept Cancel, including a run that cannot restart. The daemon answers 200 for it and 404 only for a run that is no longer running.

## Compatibility

Older apps ignore the new fields. No setting is added.

## Tests

Daemon: `TestACutOffCouncilRunThatCannotRunAtAllCanBeCancelled` (both the no-LLM and no-personas cases). PWA: `app-council.test.js` case for a running run with a note. Live-daemon check of Cancel on a stuck run was not run.
