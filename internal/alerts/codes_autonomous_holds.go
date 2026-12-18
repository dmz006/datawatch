package alerts

const (
	holdsIDLines       = "Automaton: %1$s (%2$s)\nTask: %3$s (%4$s)\n"
	holdsPathsLead     = "Automaton %1$s (%2$s), task %3$s (%4$s): "
	holdsAutomatonLead = "Automaton %1$s (%2$s): "
	holdsDecisionIDs   = "automaton=%1$s task=%2$s question=%3$s session=%4$s reason="
	holdsDecisionTitle = "Automaton decision not delivered yet"
	holdsAttemptCap    = "Automaton task reached its attempt cap"
	holdsKeepCount     = "Nothing starts the task again until you force-reset it, which clears the count. Answer the operator question for the task, or cancel it."
	holdsBootTitle     = "Automaton parked at boot resume"
	holdsBootAction    = "resume it with the resume action (REST POST on the automaton resume endpoint, MCP autonomous_prd_resume, CLI, chat command or the PWA Resume button)"
	holdsNeedsReview   = "Automaton task needs review"
	holdsReviewEnd     = "Ways to act: retry the task, change its spec, change its worker, narrow its scope to fewer files, or cancel it."
	holdsNoRetryTitle  = "Automaton task needs review (no retry)"
	holdsNoRetryEnd    = "Ways to act: change the task so it can be verified (give it files to write, a verification script, or a changeable spec), or cancel it."
	holdsLostTitle     = "Automaton task paused: its worker lost its terminal"
	holdsLostHead      = holdsIDLines + "The task is not verified, completed or run again: "
	holdsLostTail      = "Read the session's output and the project's changes, then: datawatch autonomous resolve-review %1$s --task %3$s --action "
	holdsCutActions    = "accept (it already happened: mark it done) | retry (run it again) | cancel"
	holdsPlanFailTitle = "Automaton could not be planned: %1$s"
	holdsRestoreTitle  = "Protected paths not restored"
	holdsRestoreEnd    = ". The hold stays. Paths: "
	holdsUncommTitle   = "Uncommitted work not resolved"
)

var (
	CodeAutomatonDecisionPromptOnScreen = NewCode("automaton_decision_prompt_on_screen", holdsDecisionTitle,
		holdsDecisionIDs+"prompt_on_screen. Nothing was typed because the session shows a prompt or its screen cannot be read. datawatch tries again while the task stays with this worker session and no later question takes over; retries pause while the Automaton is held or the autonomous loop is off. If it stops trying, you get a 'review needed' alert for this question.",
		"automaton", "task", "question", "session")
	CodeAutomatonDecisionOtherQuestionOpen = NewCode("automaton_decision_other_question_open", holdsDecisionTitle,
		holdsDecisionIDs+"other_question_open. The task also waits for question %5$s, which is still open. This decision is typed after that one is decided or expires, or listed as 'review needed' if the worker can no longer get it. Answer or withdraw that question.",
		"automaton", "task", "question", "session", "open_question")
	CodeAutomatonDecisionEarlierLineUnfinished = NewCode("automaton_decision_earlier_line_unfinished", holdsDecisionTitle,
		holdsDecisionIDs+"earlier_line_unfinished. The line for question %5$s is not typed yet. This decision is typed after it, or listed as 'review needed' if the worker can no longer get it.",
		"automaton", "task", "question", "session", "earlier_question")
	CodeAutomatonDecisionReviewNeeded = NewCode("automaton_decision_review_needed", "Automaton decision: review needed",
		"review needed: automaton=%1$s task=%2$s question=%3$s session=%4$s reason=%5$s. datawatch cannot tell that this worker got the decision, or must not type it now, and will not type it again. Check the session and send the decision yourself if it is missing.",
		"automaton", "task", "question", "session", "reason")
	CodeAutomatonNotRunning = NewCode("automaton_not_running", "Automaton not running",
		"Automaton %1$s: %2$s", "automaton", "reason")

	CodeAutomatonTaskAttemptCap = NewCode("automaton_task_attempt_cap", holdsAttemptCap,
		holdsIDLines+"Attempts started: %5$s of %6$s\nLast worker: %7$s\n"+holdsKeepCount,
		"automaton", "automaton_title", "task", "task_title", "attempts", "cap", "worker")
	CodeAutomatonTaskAttemptCapNoWorker = NewCode("automaton_task_attempt_cap_no_worker", holdsAttemptCap,
		holdsIDLines+"Attempts started: %5$s of %6$s\nLast worker: none recorded\n"+holdsKeepCount,
		"automaton", "automaton_title", "task", "task_title", "attempts", "cap")
	CodeAutomatonTasksHeldAtAttemptCap = NewCode("automaton_tasks_held_at_attempt_cap", "Automaton tasks held at the attempt cap",
		"Automaton: %1$s (%2$s)\nTasks held: %3$s (attempt cap %4$s): %5$s\nThese tasks ran before the cap existed and their history already shows more attempts than the cap allows. Nothing starts them again until you answer the operator question for the Automaton, or force-reset a task.",
		"automaton", "automaton_title", "held_count", "cap", "tasks")

	CodeAutomatonBootResumeParked = NewCode("automaton_boot_resume_parked", holdsBootTitle,
		"Automaton %1$s \"%2$s\" was left running before the daemon restarted and did not auto-resume. Reason: %3$s. To run it again, "+holdsBootAction+".",
		"automaton", "automaton_title", "reason")
	CodeAutomatonBootResumeParkedFailed = NewCode("automaton_boot_resume_parked_failed", holdsBootTitle,
		"Automaton %1$s \"%2$s\" was left running or failed before the daemon restarted and did not auto-resume. Reason: %3$s. To run it again, "+holdsBootAction+".",
		"automaton", "automaton_title", "reason")

	CodeAutomatonTaskWaitingForDecision = NewCode("automaton_task_waiting_for_decision", "Automaton task waiting for a decision",
		holdsIDLines+"Waiting on: %5$s\nThe task starts by itself once the decision is answered.",
		"automaton", "automaton_title", "task", "task_title", "waiting_on").AsPrompt()

	CodeAutomatonTaskNeedsReview = NewCode("automaton_task_needs_review", holdsNeedsReview,
		holdsIDLines+"Failed attempts: %5$s\nLast worker: %6$s\n"+holdsReviewEnd,
		"automaton", "automaton_title", "task", "task_title", "failures", "worker")
	CodeAutomatonTaskNeedsReviewNoWorker = NewCode("automaton_task_needs_review_no_worker", holdsNeedsReview,
		holdsIDLines+"Failed attempts: %5$s\nLast worker: none recorded\n"+holdsReviewEnd,
		"automaton", "automaton_title", "task", "task_title", "failures")
	CodeAutomatonTaskRunAgain = NewCode("automaton_task_run_again", "Automaton task run again: its worker was cut off before it did anything",
		holdsIDLines+"It is run again as a fresh run: %5$s.",
		"automaton", "automaton_title", "task", "task_title", "detail")

	CodeAutomatonTaskTerminalLost = NewCode("automaton_task_terminal_lost", holdsLostTitle,
		holdsLostHead+"the worker's terminal was lost before it reported a result (session %5$s); running it again could repeat what it already did.\n"+holdsLostTail+"retry|cancel",
		"automaton", "automaton_title", "task", "task_title", "session")
	CodeAutomatonTaskRestartCutOff = NewCode("automaton_task_restart_cut_off", holdsLostTitle,
		holdsLostHead+"the worker's terminal was lost in a restart before it reported a result (session %5$s); running it again could repeat what it already did.\nWhat datawatch recorded: %6$s.\n"+holdsLostTail+holdsCutActions,
		"automaton", "automaton_title", "task", "task_title", "session", "records")
	CodeAutomatonTaskRestartCutOffNoRecords = NewCode("automaton_task_restart_cut_off_no_records", holdsLostTitle,
		holdsLostHead+"the worker's terminal was lost in a restart before it reported a result (session %5$s); running it again could repeat what it already did.\n"+holdsLostTail+holdsCutActions,
		"automaton", "automaton_title", "task", "task_title", "session")

	CodeUndeclaredEditDetected = NewCode("undeclared_edit_detected", "Undeclared edit detected",
		"prd %1$s task %2$s: %3$s", "automaton", "task", "files")

	CodeAutomatonHoldExpired = NewCode("automaton_hold_expired", "Automaton hold expired",
		"Automaton \"%1$s\" was on hold (reason: %2$s); its hold-until time has passed. The Automaton stays held and is ready to review: release the hold, or give it a new hold-until time.",
		"automaton_title", "hold_reason")

	CodeAutomatonTaskInfraRetryHold = NewCode("automaton_task_infra_retry_hold", "Automaton task held after infrastructure retries",
		holdsIDLines+"Infrastructure failure: %5$s\nCause: %6$s\nInfrastructure retries used: %7$s\nWays to act: retry the task now, which starts it with a fresh set of retries, or cancel it. Answer the operator question for the task, or resolve the task review.",
		"automaton", "automaton_title", "task", "task_title", "class", "cause", "retries")

	CodeAutomatonTaskNoRetry = NewCode("automaton_task_no_retry", holdsNoRetryTitle,
		holdsIDLines+"No retry — %5$s\nLast worker: %6$s\n"+holdsNoRetryEnd,
		"automaton", "automaton_title", "task", "task_title", "reason", "worker")
	CodeAutomatonTaskNoRetryNoWorker = NewCode("automaton_task_no_retry_no_worker", holdsNoRetryTitle,
		holdsIDLines+"No retry — %5$s\nLast worker: none recorded\n"+holdsNoRetryEnd,
		"automaton", "automaton_title", "task", "task_title", "reason")

	CodeAutomatonPlanningFailed = NewCode("automaton_planning_failed", holdsPlanFailTitle,
		"Planning failed (%2$s, rule %3$s): %4$s",
		"automaton_title", "category", "rule", "detail")
	CodeAutomatonPlanningFailedPhrases = NewCode("automaton_planning_failed_phrases", holdsPlanFailTitle,
		"Planning failed (%2$s, rule %3$s): %4$s\nPhrases: %5$s",
		"automaton_title", "category", "rule", "detail", "phrases")
	CodeAutomatonPlanningHeld = NewCode("automaton_planning_held", "Automaton held: planning kept failing",
		"Automaton: %1$s (%2$s)\nthe engine started planning %3$s times without an accepted plan; plan it by hand, or release the hold to let the engine try again.",
		"automaton", "automaton_title", "starts")

	CodeProtectedPathsRestoreNoDirectory = NewCode("protected_paths_restore_no_directory", holdsRestoreTitle,
		holdsPathsLead+"the paths were not restored: the task has no directory"+holdsRestoreEnd+"%5$s",
		"automaton", "automaton_title", "task", "task_title", "paths")
	CodeProtectedPathsRestoreNoBaseCommit = NewCode("protected_paths_restore_no_base_commit", holdsRestoreTitle,
		holdsPathsLead+"the paths were not restored: the hold has no base commit"+holdsRestoreEnd+"%5$s",
		"automaton", "automaton_title", "task", "task_title", "paths")
	CodeProtectedPathsRestoreFailed = NewCode("protected_paths_restore_failed", holdsRestoreTitle,
		holdsPathsLead+"the paths were not restored: %5$s"+holdsRestoreEnd+"%6$s",
		"automaton", "automaton_title", "task", "task_title", "detail", "paths")
	CodeProtectedPathsRestoreCommitFailed = NewCode("protected_paths_restore_commit_failed", holdsRestoreTitle,
		holdsPathsLead+"the restore could not be committed: %5$s"+holdsRestoreEnd+"%6$s",
		"automaton", "automaton_title", "task", "task_title", "detail", "paths")
	CodeProtectedPathsRestoreRerunFailed = NewCode("protected_paths_restore_rerun_failed", holdsRestoreTitle,
		holdsPathsLead+"the task could not be run again: %5$s"+holdsRestoreEnd+"%6$s",
		"automaton", "automaton_title", "task", "task_title", "detail", "paths")
	CodeProtectedPathsCheckSkipped = NewCode("protected_paths_check_skipped", "Protected paths check skipped",
		holdsPathsLead+"the protected paths check did not run: %5$s",
		"automaton", "automaton_title", "task", "task_title", "reason")
	CodeProtectedPathsHeld = NewCode("protected_paths_held", "Protected paths held",
		holdsPathsLead+"the commit changed protected paths: %5$s",
		"automaton", "automaton_title", "task", "task_title", "paths")
	CodeProtectedPathsWarning = NewCode("protected_paths_warning", "Protected paths warning",
		holdsPathsLead+"the commit changed protected paths: %5$s",
		"automaton", "automaton_title", "task", "task_title", "paths")
	CodeProtectedPathsBlocked = NewCode("protected_paths_blocked", "Protected paths blocked",
		holdsPathsLead+"the commit changed protected paths: %5$s",
		"automaton", "automaton_title", "task", "task_title", "paths")

	CodeUncommittedWorkNotResolved = NewCode("uncommitted_work_not_resolved", holdsUncommTitle,
		holdsPathsLead+"%5$s. The hold stays. Files: %6$s",
		"automaton", "automaton_title", "task", "task_title", "cause", "files")
	CodeUncommittedWorkNotResolvedAutomaton = NewCode("uncommitted_work_not_resolved_automaton", holdsUncommTitle,
		holdsAutomatonLead+"%3$s. The hold stays. Files: %4$s",
		"automaton", "automaton_title", "cause", "files")
	CodeUncommittedWorkHeld = NewCode("uncommitted_work_held", "Uncommitted work held",
		holdsPathsLead+"%5$s. Files: %6$s",
		"automaton", "automaton_title", "task", "task_title", "cause", "files")
	CodeUncommittedWorkHeldAutomaton = NewCode("uncommitted_work_held_automaton", "Uncommitted work held",
		holdsAutomatonLead+"%3$s. Files: %4$s",
		"automaton", "automaton_title", "cause", "files")
	CodeUncommittedWorkWarning = NewCode("uncommitted_work_warning", "Uncommitted work warning",
		holdsPathsLead+"%5$s. Files: %6$s",
		"automaton", "automaton_title", "task", "task_title", "cause", "files")
	CodeUncommittedWorkWarningAutomaton = NewCode("uncommitted_work_warning_automaton", "Uncommitted work warning",
		holdsAutomatonLead+"%3$s. Files: %4$s",
		"automaton", "automaton_title", "cause", "files")

	CodeSessionUIPromptBlocked = NewCode("session_ui_prompt_blocked", "Session %1$s is blocked on a UI prompt and needs operator attention",
		"Automaton escalation: session %1$s (backend %2$s, task %3$s) is parked on an interstitial UI prompt of kind \"%4$s\"%5$s.\nWhat the daemon did: %6$s\nAnswer the prompt in the session's pane; the daemon will not press any key on it.\n(The question channel could not carry this escalation: %7$s.)",
		"session", "backend", "task", "kind", "cursor", "daemon_actions", "why").AsPrompt()

	CodeAutomatonTaskVerifierNoVerdict = NewCode("automaton_task_verifier_no_verdict", "Automaton task held: no verdict from the verifier",
		holdsIDLines+"Cause: %5$s\nVerifier-only retries used: %6$s\nThe worker's commit is kept and was never judged. Ways to act: accept the result after checking it, retry the task (this runs the worker again), or cancel it.",
		"automaton", "automaton_title", "task", "task_title", "cause", "retries")

	CodeAutomatonProjectDirNotWorktree = NewCode("automaton_project_dir_not_worktree", "Automaton project directory is not a worktree",
		holdsIDLines+"Project directory: %5$s\nFailed check: %6$s\nWays to act: repair the directory, for example by re-adding it with git worktree add, and run the Automaton again.",
		"automaton", "automaton_title", "task", "task_title", "directory", "reason")
)
