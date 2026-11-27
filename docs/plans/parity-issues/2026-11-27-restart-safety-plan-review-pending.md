# Mobile parity: a plan review that has not finished

**Date:** 2026-11-27. **Status:** draft, not filed.

## Change in the daemon and web app

- `plan_review` on an Automaton can read `pending: true`: the plan is saved and
  its review has not finished. `ok` is `false` while it is pending.
- Approval is refused while it is pending, in `warn` and `block` mode.
- The web app shows "Plan review running" in a neutral colour (locale key
  `prd_plan_review_pending`, in en, de, es, fr and ja).
- No new endpoint or setting.

## Needed in the mobile app

- Show a pending verdict as running, never as failed.
- Show the server's refusal text if approval is tried while it is pending.
