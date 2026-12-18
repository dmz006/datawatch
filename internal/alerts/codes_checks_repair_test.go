package alerts

import (
	"regexp"
	"testing"
)

var promptTitleRe = regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)

type checksRepairCase struct {
	code      *Code
	args      []string
	wantTitle string
	wantBody  string
}

func checksRepairCases() []checksRepairCase {
	return []checksRepairCase{
		{CodeClosedWorkCheck, []string{"never shipped", "p1", "nothing landed"},
			"Closed work check: never shipped", "Automaton p1: nothing landed"},
		{CodeClosedWorkCheckDaemon, []string{"daemon older than shipped", "the daemon is older"},
			"Closed work check: daemon older than shipped", "daemon: the daemon is older"},
		{CodeDependencyUpdateNotStarted, []string{"2026-11-16 05:00 EST", "no worker is free"},
			"Dependency update could not start", "The weekly dependency update scheduled for 2026-11-16 05:00 EST could not start: no worker is free"},
		{CodeDependencyUpdateReport, []string{"Weekly", "one failed", "needs_attention"},
			"Dependency update: Weekly — one failed",
			`The weekly dependency update Automaton "Weekly" finished with outcome needs_attention (one failed). Open it to review the change or answer its question.`},
		{CodeGateRepairFound, []string{"a1 / t1", "missing_helper", "the helper is missing", "write the helper"},
			"Gate repair found: a1 / t1",
			`The gate failed with the "missing_helper" shape: the helper is missing. In report mode the engine would: write the helper. Nothing was changed.`},
		{CodeGateRepairHeld, []string{"a1 / t1", "unknown", "no known shape", "held: no known failure shape matched the gate output"},
			"Gate repair held: a1 / t1",
			`The gate failed with the "unknown" shape: no known shape. held: no known failure shape matched the gate output A person needs to look at it.`},
		{CodeHousekeepingRepairUnarchived, []string{"My Automaton", "automaton/a1", "3", "completed"},
			"Housekeeping repair unarchived an Automaton",
			`"My Automaton" was archived while branch automaton/a1 still carried 3 unlanded commit(s); it is back at completed. To undo, archive it again as the operator.`},
		{CodeHousekeepingRepairSkipped, []string{"lane-1", "stuck", "a lane is stuck", "it holds a live session"},
			"Housekeeping repair skipped: lane-1",
			"The stuck repair found a stuck state it will not touch on its own: a lane is stuck. Reason: it holds a live session. A person needs to look at it."},
		{CodeAutomatonIDReused, []string{"2", "docs/howto/id-reuse.md", "a1: record created 2026-12-01T00:00:00Z, but branch a1 dates from 2026-11-01T00:00:00Z (1 older item(s))\na2: record created 2026-12-02T00:00:00Z, but branch a2 dates from 2026-11-02T00:00:00Z (1 older item(s))"},
			"An Automaton id was issued more than once",
			"2 record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see docs/howto/id-reuse.md).\na1: record created 2026-12-01T00:00:00Z, but branch a1 dates from 2026-11-01T00:00:00Z (1 older item(s))\na2: record created 2026-12-02T00:00:00Z, but branch a2 dates from 2026-11-02T00:00:00Z (1 older item(s))"},
		{CodeAutomatonIDReusedMore, []string{"21", "docs/howto/id-reuse.md", "a1: record created x, but y dates from z (1 older item(s))", "1"},
			"An Automaton id was issued more than once",
			"21 record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see docs/howto/id-reuse.md).\na1: record created x, but y dates from z (1 older item(s))\n1 more are listed in the daemon log."},
		{CodeIntermittentDefect, []string{"TestFlaky", "abc123", "2026-12-01"},
			"TestFlaky",
			"This test failed on the first run of the merge shadow test gate and passed on the rerun, so the Automaton's merge is not blocked. It is a defect in the test or the code. Commit under test: abc123. Date: 2026-12-01. The record is on the Housekeeping repairs card."},
		{CodeIntermittentDefectFailure, []string{"TestFlaky", "abc123", "2026-12-01", "timeout after 5s"},
			"TestFlaky",
			"This test failed on the first run of the merge shadow test gate and passed on the rerun, so the Automaton's merge is not blocked. It is a defect in the test or the code. Commit under test: abc123. Date: 2026-12-01. Failure: timeout after 5s The record is on the Housekeeping repairs card."},
		{CodeAutomataNotLinkedToPlan, []string{"4", "datawatch autonomous plan-link <id> <plan>"},
			"Automata not linked to a plan",
			"4 Automata are not linked to a plan. Attach each with: datawatch autonomous plan-link <id> <plan>. Nothing is held."},
		{CodeAutomatonNotLinkedToPlan, []string{"Build it", "a1", "datawatch autonomous plan-link a1 <plan>"},
			"Automaton not linked to a plan",
			`Automaton "Build it" (a1) is not linked to a plan. Attach it with: datawatch autonomous plan-link a1 <plan>`},
		{CodeReleaseCIRed, []string{"alpha", "v1.2.3", "patch", "7", "abc123"},
			"Release CI red: alpha v1.2.3 (patch)",
			"Release v1.2.3 for project alpha went red 7 min after the push (commit abc123). The patch release approval is now ask for this project."},
		{CodeCIWatchRunUnresolved, []string{"owner/repo", "branch", "main", "ci", "failing", "99", "infra", "2026-12-01 10:00:00 UTC", "https://example.test/run/99"},
			"CI watch: owner/repo — branch main@ci/failing run 99 unresolved",
			"Automaton is watching the CI of owner/repo; run 99 (workflow ci, branch@main) has been failing with classification infra since 2026-12-01 10:00:00 UTC.\nRun: https://example.test/run/99\nThe watch cancels hung runs, reruns infra failures within the retry budget and deletes only runs a later green run superseded; it will not touch this run further until it is resolved, superseded or budget changes."},
		{CodeCIWatchPollOverdue, []string{"2026-12-01 10:00:00 UTC", "2026-12-01 09:00:00 UTC", "owner/a, owner/b"},
			"CI watch: repository poll overdue",
			"Automaton has not completed a CI poll of its watched repositories since 2026-12-01 10:00:00 UTC (last successful poll: 2026-12-01 09:00:00 UTC).\nRepositories: owner/a, owner/b\nThe watch cannot see new CI runs until a poll succeeds again; check the repository paths, their origin remotes and GitHub access."},
		{CodeCIWatchPollOverdueNever, []string{"2026-12-01 10:00:00 UTC", "owner/a"},
			"CI watch: repository poll overdue",
			"Automaton has not completed a CI poll of its watched repositories since 2026-12-01 10:00:00 UTC (last successful poll: never).\nRepositories: owner/a\nThe watch cannot see new CI runs until a poll succeeds again; check the repository paths, their origin remotes and GitHub access."},
		{CodeAutomatonRequestNotProgressing, []string{"Build it", "a1", "Write", "t1", "worker", "node-1", "model-1", "12 minutes", "10 minutes", "Keep waiting; Cancel the request"},
			"Automaton model request is not progressing",
			"Automaton: Build it (a1)\nTask: Write (t1)\nRole: worker\nNode: node-1\nModel: model-1\nNo progress for: 12 minutes (limit 10 minutes)\nWays to act: keep waiting, since a slow request may still finish. The options are: Keep waiting; Cancel the request. This release only reports the situation and performs nothing, so you act by hand."},
		{CodeAutomatonRequestNotProgressingAsked, []string{"Build it", "a1", "Write", "t1", "worker", "node-1", "model-1", "1 minute", "10 minutes"},
			"Automaton model request is not progressing",
			"Automaton: Build it (a1)\nTask: Write (t1)\nRole: worker\nNode: node-1\nModel: model-1\nNo progress for: 1 minute (limit 10 minutes)\nWays to act: keep waiting, since a slow request may still finish, or answer the operator question for the task. Answering only records your choice; this release performs nothing, so you act by hand."},
		{CodeAutomatonSecurityFailureStopped, []string{"Build it", "lodash", "abc123", "security.yml", "https://example.test/run/5", "lodash", "GHSA-1", "2026-11-01", "REG-1 (first added 2026-10-01, added 2026-10-02, expires 2027-01-01)", "Fixed version: 4.17.21\n", "Advisory lookup failed: timeout\n", "upgrade lodash", "\nNote: pinned"},
			`Automaton "Build it" stopped: security failure in lodash`,
			"Automaton \"Build it\" was stopped (blocked) because a security run failed on its commit abc123.\nWorkflow: security.yml\nRun: https://example.test/run/5\nDependency: lodash\nAdvisory: GHSA-1\nPublished: 2026-11-01\nRegistry entry: REG-1 (first added 2026-10-01, added 2026-10-02, expires 2027-01-01)\nFixed version: 4.17.21\nAdvisory lookup failed: timeout\nRecommendation: upgrade lodash\nNote: pinned"},
		{CodeAutomatonSecurityFailure, []string{"lodash", "security.yml", "abc123", "https://example.test/run/5", "unknown", "unknown", "unknown", "none", "", "", "upgrade lodash", ""},
			"Automaton security failure: lodash (security.yml)",
			"Automaton stopped nothing: a security run failed on commit abc123 and no Automaton was stopped.\nWorkflow: security.yml\nRun: https://example.test/run/5\nDependency: unknown\nAdvisory: unknown\nPublished: unknown\nRegistry entry: none\nRecommendation: upgrade lodash"},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesChecksRepairRenderTheOldSentences(t *testing.T) {
	for _, tc := range checksRepairCases() {
		title, body, ok := Render(tc.code.Name(), tc.args)
		if !ok {
			t.Errorf("%s: Render refused %d args", tc.code.Name(), len(tc.args))
			continue
		}
		if title != tc.wantTitle {
			t.Errorf("%s: title = %q, want %q", tc.code.Name(), title, tc.wantTitle)
		}
		if body != tc.wantBody {
			t.Errorf("%s: body = %q, want %q", tc.code.Name(), body, tc.wantBody)
		}
		n := tc.code.Notice(LevelWarn, tc.args...)
		if gt, gb := n.Text(); gt != tc.wantTitle || gb != tc.wantBody {
			t.Errorf("%s: Notice.Text() = %q, %q", tc.code.Name(), gt, gb)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesChecksRepairTakeExactlyTheirArgs(t *testing.T) {
	for _, tc := range checksRepairCases() {
		if got := len(tc.code.ArgNames()); got != len(tc.args) {
			t.Errorf("%s: takes %d args, the sample has %d", tc.code.Name(), got, len(tc.args))
		}
		short := tc.args[:len(tc.args)-1]
		mustPanic(t, tc.code.Name()+" with one arg too few", func() { tc.code.Notice(LevelWarn, short...) })
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesChecksRepairPromptFlagFollowsTheOldTitle(t *testing.T) {
	for _, tc := range checksRepairCases() {
		want := promptTitleRe.MatchString(tc.wantTitle)
		if got := tc.code.IsPrompt(); got != want {
			t.Errorf("%s: IsPrompt = %v, the old title %q matches the prompt pattern = %v", tc.code.Name(), got, tc.wantTitle, want)
		}
	}
}
