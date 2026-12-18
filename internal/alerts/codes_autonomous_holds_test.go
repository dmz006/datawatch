package alerts

import (
	"reflect"
	"regexp"
	"testing"
)

type holdsCase struct {
	code  *Code
	name  string
	args  []string
	title string
	body  string
}

const (
	oldDecisionReason = "automaton=p1 task=t1 question=q-1 session=s-1 reason="
	oldKeepWorker     = "Nothing starts the task again until you force-reset it, which clears the count. Answer the operator question for the task, or cancel it."
	oldBootAction     = "resume it with the resume action (REST POST on the automaton resume endpoint, MCP autonomous_prd_resume, CLI, chat command or the PWA Resume button)"
	oldLostTail       = "Read the session's output and the project's changes, then: datawatch autonomous resolve-review p1 --task t1 --action "
	oldNeedsReviewEnd = "Ways to act: retry the task, change its spec, change its worker, narrow its scope to fewer files, or cancel it."
	oldNoRetryEnd     = "Ways to act: change the task so it can be verified (give it files to write, a verification script, or a changeable spec), or cancel it."
	oldIDs            = "Automaton: p1 (Plan)\nTask: t1 (Task)\n"
	oldPathsLead      = "Automaton p1 (Plan), task t1 (Task): "
)

func holdsCases() []holdsCase {
	return []holdsCase{
		{CodeAutomatonDecisionPromptOnScreen, "automaton_decision_prompt_on_screen", []string{"p1", "t1", "q-1", "s-1"},
			"Automaton decision not delivered yet",
			oldDecisionReason + "prompt_on_screen. Nothing was typed because the session shows a prompt or its screen cannot be read. datawatch tries again while the task stays with this worker session and no later question takes over; retries pause while the Automaton is held or the autonomous loop is off. If it stops trying, you get a 'review needed' alert for this question."},
		{CodeAutomatonDecisionOtherQuestionOpen, "automaton_decision_other_question_open", []string{"p1", "t1", "q-1", "s-1", "q-0"},
			"Automaton decision not delivered yet",
			oldDecisionReason + "other_question_open. The task also waits for question q-0, which is still open. This decision is typed after that one is decided or expires, or listed as 'review needed' if the worker can no longer get it. Answer or withdraw that question."},
		{CodeAutomatonDecisionEarlierLineUnfinished, "automaton_decision_earlier_line_unfinished", []string{"p1", "t1", "q-1", "s-1", "q-0"},
			"Automaton decision not delivered yet",
			oldDecisionReason + "earlier_line_unfinished. The line for question q-0 is not typed yet. This decision is typed after it, or listed as 'review needed' if the worker can no longer get it."},
		{CodeAutomatonDecisionReviewNeeded, "automaton_decision_review_needed", []string{"p1", "t1", "q-1", "s-1", "send_error"},
			"Automaton decision: review needed",
			"review needed: automaton=p1 task=t1 question=q-1 session=s-1 reason=send_error. datawatch cannot tell that this worker got the decision, or must not type it now, and will not type it again. Check the session and send the decision yourself if it is missing."},
		{CodeAutomatonNotRunning, "automaton_not_running", []string{"p1", "no worker"},
			"Automaton not running", "Automaton p1: no worker"},
		{CodeAutomatonTaskAttemptCap, "automaton_task_attempt_cap", []string{"p1", "Plan", "t1", "Task", "5", "4", "claude/sonnet"},
			"Automaton task reached its attempt cap",
			oldIDs + "Attempts started: 5 of 4\nLast worker: claude/sonnet\n" + oldKeepWorker},
		{CodeAutomatonTaskAttemptCapNoWorker, "automaton_task_attempt_cap_no_worker", []string{"p1", "Plan", "t1", "Task", "5", "4"},
			"Automaton task reached its attempt cap",
			oldIDs + "Attempts started: 5 of 4\nLast worker: none recorded\n" + oldKeepWorker},
		{CodeAutomatonTasksHeldAtAttemptCap, "automaton_tasks_held_at_attempt_cap", []string{"p1", "Plan", "2", "4", "Task (t1, 5 attempts)"},
			"Automaton tasks held at the attempt cap",
			"Automaton: p1 (Plan)\nTasks held: 2 (attempt cap 4): Task (t1, 5 attempts)\nThese tasks ran before the cap existed and their history already shows more attempts than the cap allows. Nothing starts them again until you answer the operator question for the Automaton, or force-reset a task."},
		{CodeAutomatonBootResumeParked, "automaton_boot_resume_parked", []string{"p1", "Plan", "the directory is gone"},
			"Automaton parked at boot resume",
			"Automaton p1 \"Plan\" was left running before the daemon restarted and did not auto-resume. Reason: the directory is gone. To run it again, " + oldBootAction + "."},
		{CodeAutomatonBootResumeParkedFailed, "automaton_boot_resume_parked_failed", []string{"p1", "Plan", "the directory is gone"},
			"Automaton parked at boot resume",
			"Automaton p1 \"Plan\" was left running or failed before the daemon restarted and did not auto-resume. Reason: the directory is gone. To run it again, " + oldBootAction + "."},
		{CodeAutomatonTaskWaitingForDecision, "automaton_task_waiting_for_decision", []string{"p1", "Plan", "t1", "Task", "question q-1"},
			"Automaton task waiting for a decision",
			oldIDs + "Waiting on: question q-1\nThe task starts by itself once the decision is answered."},
		{CodeAutomatonTaskNeedsReview, "automaton_task_needs_review", []string{"p1", "Plan", "t1", "Task", "3", "claude/sonnet"},
			"Automaton task needs review",
			oldIDs + "Failed attempts: 3\nLast worker: claude/sonnet\n" + oldNeedsReviewEnd},
		{CodeAutomatonTaskNeedsReviewNoWorker, "automaton_task_needs_review_no_worker", []string{"p1", "Plan", "t1", "Task", "3"},
			"Automaton task needs review",
			oldIDs + "Failed attempts: 3\nLast worker: none recorded\n" + oldNeedsReviewEnd},
		{CodeAutomatonTaskRunAgain, "automaton_task_run_again", []string{"p1", "Plan", "t1", "Task", "session gone"},
			"Automaton task run again: its worker was cut off before it did anything",
			oldIDs + "It is run again as a fresh run: session gone."},
		{CodeAutomatonTaskTerminalLost, "automaton_task_terminal_lost", []string{"p1", "Plan", "t1", "Task", "s-1"},
			"Automaton task paused: its worker lost its terminal",
			oldIDs + "The task is not verified, completed or run again: the worker's terminal was lost before it reported a result (session s-1); running it again could repeat what it already did.\n" + oldLostTail + "retry|cancel"},
		{CodeAutomatonTaskRestartCutOff, "automaton_task_restart_cut_off", []string{"p1", "Plan", "t1", "Task", "s-1", "2 commits"},
			"Automaton task paused: its worker lost its terminal",
			oldIDs + "The task is not verified, completed or run again: the worker's terminal was lost in a restart before it reported a result (session s-1); running it again could repeat what it already did.\nWhat datawatch recorded: 2 commits.\n" + oldLostTail + "accept (it already happened: mark it done) | retry (run it again) | cancel"},
		{CodeAutomatonTaskRestartCutOffNoRecords, "automaton_task_restart_cut_off_no_records", []string{"p1", "Plan", "t1", "Task", "s-1"},
			"Automaton task paused: its worker lost its terminal",
			oldIDs + "The task is not verified, completed or run again: the worker's terminal was lost in a restart before it reported a result (session s-1); running it again could repeat what it already did.\n" + oldLostTail + "accept (it already happened: mark it done) | retry (run it again) | cancel"},
		{CodeUndeclaredEditDetected, "undeclared_edit_detected", []string{"p1", "t1", "a.go, b.go"},
			"Undeclared edit detected", "prd p1 task t1: a.go, b.go"},
		{CodeAutomatonHoldExpired, "automaton_hold_expired", []string{"Plan", "waiting for a review"},
			"Automaton hold expired",
			"Automaton \"Plan\" was on hold (reason: waiting for a review); its hold-until time has passed. The Automaton stays held and is ready to review: release the hold, or give it a new hold-until time."},
		{CodeAutomatonTaskInfraRetryHold, "automaton_task_infra_retry_hold", []string{"p1", "Plan", "t1", "Task", "spawn_error", "no disk", "3"},
			"Automaton task held after infrastructure retries",
			oldIDs + "Infrastructure failure: spawn_error\nCause: no disk\nInfrastructure retries used: 3\nWays to act: retry the task now, which starts it with a fresh set of retries, or cancel it. Answer the operator question for the task, or resolve the task review."},
		{CodeAutomatonTaskNoRetry, "automaton_task_no_retry", []string{"p1", "Plan", "t1", "Task", "the task has nothing to verify", "claude/sonnet"},
			"Automaton task needs review (no retry)",
			oldIDs + "No retry — the task has nothing to verify\nLast worker: claude/sonnet\n" + oldNoRetryEnd},
		{CodeAutomatonTaskNoRetryNoWorker, "automaton_task_no_retry_no_worker", []string{"p1", "Plan", "t1", "Task", "the task has nothing to verify"},
			"Automaton task needs review (no retry)",
			oldIDs + "No retry — the task has nothing to verify\nLast worker: none recorded\n" + oldNoRetryEnd},
		{CodeAutomatonPlanningFailed, "automaton_planning_failed", []string{"Plan", "scope", "no-abs-paths", "boom"},
			"Automaton could not be planned: Plan", "Planning failed (scope, rule no-abs-paths): boom"},
		{CodeAutomatonPlanningFailedPhrases, "automaton_planning_failed_phrases", []string{"Plan", "scope", "no-abs-paths", "boom", "/usr/bin/x; /opt/y"},
			"Automaton could not be planned: Plan", "Planning failed (scope, rule no-abs-paths): boom\nPhrases: /usr/bin/x; /opt/y"},
		{CodeAutomatonPlanningHeld, "automaton_planning_held", []string{"p1", "Plan", "3"},
			"Automaton held: planning kept failing",
			"Automaton: p1 (Plan)\nthe engine started planning 3 times without an accepted plan; plan it by hand, or release the hold to let the engine try again."},
		{CodeProtectedPathsRestoreNoDirectory, "protected_paths_restore_no_directory", []string{"p1", "Plan", "t1", "Task", "a.go, b.go"},
			"Protected paths not restored",
			oldPathsLead + "the paths were not restored: the task has no directory. The hold stays. Paths: a.go, b.go"},
		{CodeProtectedPathsRestoreNoBaseCommit, "protected_paths_restore_no_base_commit", []string{"p1", "Plan", "t1", "Task", "a.go, b.go"},
			"Protected paths not restored",
			oldPathsLead + "the paths were not restored: the hold has no base commit. The hold stays. Paths: a.go, b.go"},
		{CodeProtectedPathsRestoreFailed, "protected_paths_restore_failed", []string{"p1", "Plan", "t1", "Task", "git failed", "a.go, b.go"},
			"Protected paths not restored",
			oldPathsLead + "the paths were not restored: git failed. The hold stays. Paths: a.go, b.go"},
		{CodeProtectedPathsRestoreCommitFailed, "protected_paths_restore_commit_failed", []string{"p1", "Plan", "t1", "Task", "git failed", "a.go, b.go"},
			"Protected paths not restored",
			oldPathsLead + "the restore could not be committed: git failed. The hold stays. Paths: a.go, b.go"},
		{CodeProtectedPathsRestoreRerunFailed, "protected_paths_restore_rerun_failed", []string{"p1", "Plan", "t1", "Task", "save failed", "a.go, b.go"},
			"Protected paths not restored",
			oldPathsLead + "the task could not be run again: save failed. The hold stays. Paths: a.go, b.go"},
		{CodeProtectedPathsCheckSkipped, "protected_paths_check_skipped", []string{"p1", "Plan", "t1", "Task", "git is missing"},
			"Protected paths check skipped",
			oldPathsLead + "the protected paths check did not run: git is missing"},
		{CodeProtectedPathsHeld, "protected_paths_held", []string{"p1", "Plan", "t1", "Task", "a.go, b.go"},
			"Protected paths held",
			oldPathsLead + "the commit changed protected paths: a.go, b.go"},
		{CodeProtectedPathsWarning, "protected_paths_warning", []string{"p1", "Plan", "t1", "Task", "a.go, b.go"},
			"Protected paths warning",
			oldPathsLead + "the commit changed protected paths: a.go, b.go"},
		{CodeProtectedPathsBlocked, "protected_paths_blocked", []string{"p1", "Plan", "t1", "Task", "a.go, b.go"},
			"Protected paths blocked",
			oldPathsLead + "the commit changed protected paths: a.go, b.go"},
		{CodeUncommittedWorkNotResolved, "uncommitted_work_not_resolved", []string{"p1", "Plan", "t1", "Task", "the commit failed", "a.go, b.go"},
			"Uncommitted work not resolved",
			oldPathsLead + "the commit failed. The hold stays. Files: a.go, b.go"},
		{CodeUncommittedWorkNotResolvedAutomaton, "uncommitted_work_not_resolved_automaton", []string{"p1", "Plan", "the commit failed", "a.go, b.go"},
			"Uncommitted work not resolved",
			"Automaton p1 (Plan): the commit failed. The hold stays. Files: a.go, b.go"},
		{CodeUncommittedWorkHeld, "uncommitted_work_held", []string{"p1", "Plan", "t1", "Task", "files outside the task scope", "a.go, b.go"},
			"Uncommitted work held",
			oldPathsLead + "files outside the task scope. Files: a.go, b.go"},
		{CodeUncommittedWorkHeldAutomaton, "uncommitted_work_held_automaton", []string{"p1", "Plan", "files outside the task scope", "a.go, b.go"},
			"Uncommitted work held",
			"Automaton p1 (Plan): files outside the task scope. Files: a.go, b.go"},
		{CodeUncommittedWorkWarning, "uncommitted_work_warning", []string{"p1", "Plan", "t1", "Task", "files outside the task scope", "a.go, b.go"},
			"Uncommitted work warning",
			oldPathsLead + "files outside the task scope. Files: a.go, b.go"},
		{CodeUncommittedWorkWarningAutomaton, "uncommitted_work_warning_automaton", []string{"p1", "Plan", "files outside the task scope", "a.go, b.go"},
			"Uncommitted work warning",
			"Automaton p1 (Plan): files outside the task scope. Files: a.go, b.go"},
		{CodeSessionUIPromptBlocked, "session_ui_prompt_blocked", []string{"s-1", "claude", "t1", "trust", " (cursor on Yes)", "2 dismiss key(s) were sent and the prompt is still on screen", "the question channel is off"},
			"Session s-1 is blocked on a UI prompt and needs operator attention",
			"Automaton escalation: session s-1 (backend claude, task t1) is parked on an interstitial UI prompt of kind \"trust\" (cursor on Yes).\nWhat the daemon did: 2 dismiss key(s) were sent and the prompt is still on screen\nAnswer the prompt in the session's pane; the daemon will not press any key on it.\n(The question channel could not carry this escalation: the question channel is off.)"},
		{CodeAutomatonTaskVerifierNoVerdict, "automaton_task_verifier_no_verdict", []string{"p1", "Plan", "t1", "Task", "no verdict", "2"},
			"Automaton task held: no verdict from the verifier",
			oldIDs + "Cause: no verdict\nVerifier-only retries used: 2\nThe worker's commit is kept and was never judged. Ways to act: accept the result after checking it, retry the task (this runs the worker again), or cancel it."},
		{CodeAutomatonProjectDirNotWorktree, "automaton_project_dir_not_worktree", []string{"p1", "Plan", "t1", "Task", "/work/p1", "not a git worktree"},
			"Automaton project directory is not a worktree",
			oldIDs + "Project directory: /work/p1\nFailed check: not a git worktree\nWays to act: repair the directory, for example by re-adding it with git worktree add, and run the Automaton again."},
	}
}

var oldPromptPattern = regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesAutonomousHoldsRenderTheOldTitleAndBody(t *testing.T) {
	for _, c := range holdsCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.code == nil {
				t.Fatal("code is not declared")
			}
			if c.code.Name() != c.name {
				t.Fatalf("code name = %q, want %q", c.code.Name(), c.name)
			}
			if got := c.code.ArgNames(); len(got) != len(c.args) {
				t.Fatalf("code takes %d args %v, the table has %d", len(got), got, len(c.args))
			}
			title, body, ok := Render(c.name, c.args)
			if !ok {
				t.Fatalf("Render(%q) refused %d args", c.name, len(c.args))
			}
			if title != c.title {
				t.Errorf("title = %q\nwant    %q", title, c.title)
			}
			if body != c.body {
				t.Errorf("body = %q\nwant    %q", body, c.body)
			}
			n := c.code.Notice(LevelWarn, c.args...)
			if nt, nb := n.Text(); nt != c.title || nb != c.body {
				t.Errorf("Notice.Text = %q, %q", nt, nb)
			}
			if !reflect.DeepEqual(n.Args(), c.args) {
				t.Errorf("Notice.Args = %q", n.Args())
			}
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesAutonomousHoldsRefuseOneArgTooFew(t *testing.T) {
	for _, c := range holdsCases() {
		t.Run(c.name, func(t *testing.T) {
			mustPanic(t, "one arg short", func() { c.code.Notice(LevelWarn, c.args[:len(c.args)-1]...) })
			mustPanic(t, "one arg over", func() { c.code.Notice(LevelWarn, append(append([]string{}, c.args...), "extra")...) })
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesAutonomousHoldsPromptFlagFollowsTheOldTitle(t *testing.T) {
	wantPrompt := map[string]bool{
		"automaton_task_waiting_for_decision": true,
		"session_ui_prompt_blocked":           true,
	}
	seen := map[string]bool{}
	for _, c := range holdsCases() {
		seen[c.name] = true
		matched := oldPromptPattern.MatchString(c.title)
		if matched != wantPrompt[c.name] {
			t.Errorf("%s: the old title %q matches the prompt pattern = %v, the table expects %v", c.name, c.title, matched, wantPrompt[c.name])
		}
		if c.code.IsPrompt() != matched {
			t.Errorf("%s: IsPrompt = %v, the old title matches = %v", c.name, c.code.IsPrompt(), matched)
		}
	}
	for name := range wantPrompt {
		if !seen[name] {
			t.Errorf("prompt code %s is not in the table", name)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesAutonomousHoldsAreRegistered(t *testing.T) {
	registered := map[string]*Code{}
	for _, c := range Registered() {
		registered[c.Name()] = c
	}
	for _, c := range holdsCases() {
		if registered[c.name] != c.code {
			t.Errorf("%s is not the registered code", c.name)
		}
	}
}
