package alerts

const idReusedHead = "%1$s record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see %2$s).\n%3$s"

const requestNotProgressingHead = "Automaton: %1$s (%2$s)\nTask: %3$s (%4$s)\nRole: %5$s\nNode: %6$s\nModel: %7$s\nNo progress for: %8$s (limit %9$s)\nWays to act: keep waiting, since a slow request may still finish"

const intermittentDefectHead = "This test failed on the first run of the merge shadow test gate and passed on the rerun, so the Automaton's merge is not blocked. It is a defect in the test or the code. Commit under test: %2$s. Date: %3$s."

const ciWatchOverdueTail = "The watch cannot see new CI runs until a poll succeeds again; check the repository paths, their origin remotes and GitHub access."

var (
	CodeClosedWorkCheck = NewCode("closed_work_check",
		"Closed work check: %1$s", "Automaton %2$s: %3$s", "kind", "automaton", "detail")
	CodeClosedWorkCheckDaemon = NewCode("closed_work_check_daemon",
		"Closed work check: %1$s", "daemon: %2$s", "kind", "detail")
	CodeDependencyUpdateNotStarted = NewCode("dependency_update_not_started",
		"Dependency update could not start",
		"The weekly dependency update scheduled for %1$s could not start: %2$s", "scheduled_for", "reason")
	CodeDependencyUpdateReport = NewCode("dependency_update_report",
		"Dependency update: %1$s — %2$s",
		"The weekly dependency update Automaton \"%1$s\" finished with outcome %3$s (%2$s). Open it to review the change or answer its question.",
		"run_title", "summary", "outcome")
	CodeGateRepairFound = NewCode("gate_repair_found",
		"Gate repair found: %1$s",
		"The gate failed with the \"%2$s\" shape: %3$s. In report mode the engine would: %4$s. Nothing was changed.",
		"subject", "shape", "found", "would")
	CodeGateRepairHeld = NewCode("gate_repair_held",
		"Gate repair held: %1$s",
		"The gate failed with the \"%2$s\" shape: %3$s. %4$s A person needs to look at it.",
		"subject", "shape", "found", "done")
	CodeHousekeepingRepairUnarchived = NewCode("housekeeping_repair_unarchived",
		"Housekeeping repair unarchived an Automaton",
		"\"%1$s\" was archived while branch %2$s still carried %3$s unlanded commit(s); it is back at %4$s. To undo, archive it again as the operator.",
		"title", "branch", "commits", "restore_to")
	CodeHousekeepingRepairSkipped = NewCode("housekeeping_repair_skipped",
		"Housekeeping repair skipped: %1$s",
		"The %2$s repair found a stuck state it will not touch on its own: %3$s. Reason: %4$s. A person needs to look at it.",
		"subject", "group", "summary", "reason")
	CodeAutomatonIDReused = NewCode("automaton_id_reused",
		"An Automaton id was issued more than once", idReusedHead,
		"count", "doc", "records")
	CodeAutomatonIDReusedMore = NewCode("automaton_id_reused_more",
		"An Automaton id was issued more than once", idReusedHead+"\n%4$s more are listed in the daemon log.",
		"count", "doc", "records", "more")
	CodeIntermittentDefect = NewCode("intermittent_defect",
		"%1$s", intermittentDefectHead+" The record is on the Housekeeping repairs card.",
		"test", "commit", "date")
	CodeIntermittentDefectFailure = NewCode("intermittent_defect_failure",
		"%1$s", intermittentDefectHead+" Failure: %4$s The record is on the Housekeeping repairs card.",
		"test", "commit", "date", "failure")
	CodeAutomataNotLinkedToPlan = NewCode("automata_not_linked_to_plan",
		"Automata not linked to a plan",
		"%1$s Automata are not linked to a plan. Attach each with: %2$s. Nothing is held.",
		"count", "command")
	CodeAutomatonNotLinkedToPlan = NewCode("automaton_not_linked_to_plan",
		"Automaton not linked to a plan",
		"Automaton \"%1$s\" (%2$s) is not linked to a plan. Attach it with: %3$s",
		"name", "id", "command")
	CodeReleaseCIRed = NewCode("release_ci_red",
		"Release CI red: %1$s %2$s (%3$s)",
		"Release %2$s for project %1$s went red %4$s min after the push (commit %5$s). The %3$s release approval is now ask for this project.",
		"project", "tag", "size", "minutes", "commit")
	CodeCIWatchRunUnresolved = NewCode("ci_watch_run_unresolved",
		"CI watch: %1$s — %2$s %3$s@%4$s/%5$s run %6$s unresolved",
		"Automaton is watching the CI of %1$s; run %6$s (workflow %4$s, %2$s@%3$s) has been %5$s with classification %7$s since %8$s.\nRun: %9$s\nThe watch cancels hung runs, reruns infra failures within the retry budget and deletes only runs a later green run superseded; it will not touch this run further until it is resolved, superseded or budget changes.",
		"repo", "ref_kind", "ref_name", "workflow", "status", "run_id", "classification", "first_seen", "run_url")
	CodeCIWatchPollOverdue = NewCode("ci_watch_poll_overdue",
		"CI watch: repository poll overdue",
		"Automaton has not completed a CI poll of its watched repositories since %1$s (last successful poll: %2$s).\nRepositories: %3$s\n"+ciWatchOverdueTail,
		"since", "last_success", "repositories")
	CodeCIWatchPollOverdueNever = NewCode("ci_watch_poll_overdue_never",
		"CI watch: repository poll overdue",
		"Automaton has not completed a CI poll of its watched repositories since %1$s (last successful poll: never).\nRepositories: %2$s\n"+ciWatchOverdueTail,
		"since", "repositories")
	CodeAutomatonRequestNotProgressing = NewCode("automaton_request_not_progressing",
		"Automaton model request is not progressing",
		requestNotProgressingHead+". The options are: %10$s. This release only reports the situation and performs nothing, so you act by hand.",
		"automaton", "automaton_id", "task", "task_id", "role", "node", "model", "no_progress", "limit", "options")
	CodeAutomatonRequestNotProgressingAsked = NewCode("automaton_request_not_progressing_asked",
		"Automaton model request is not progressing",
		requestNotProgressingHead+", or answer the operator question for the task. Answering only records your choice; this release performs nothing, so you act by hand.",
		"automaton", "automaton_id", "task", "task_id", "role", "node", "model", "no_progress", "limit")
	CodeAutomatonSecurityFailureStopped = NewCode("automaton_security_failure_stopped",
		"Automaton \"%1$s\" stopped: security failure in %2$s",
		"Automaton \"%1$s\" was stopped (blocked) because a security run failed on its commit %3$s.\nWorkflow: %4$s\nRun: %5$s\nDependency: %6$s\nAdvisory: %7$s\nPublished: %8$s\nRegistry entry: %9$s\n%10$s%11$sRecommendation: %12$s%13$s",
		"name", "subject", "sha", "workflow", "run_url", "dependency", "advisory", "published", "registry", "fixed_version_line", "lookup_line", "recommendation", "note_line")
	CodeAutomatonSecurityFailure = NewCode("automaton_security_failure",
		"Automaton security failure: %1$s (%2$s)",
		"Automaton stopped nothing: a security run failed on commit %3$s and no Automaton was stopped.\nWorkflow: %2$s\nRun: %4$s\nDependency: %5$s\nAdvisory: %6$s\nPublished: %7$s\nRegistry entry: %8$s\n%9$s%10$sRecommendation: %11$s%12$s",
		"subject", "workflow", "sha", "run_url", "dependency", "advisory", "published", "registry", "fixed_version_line", "lookup_line", "recommendation", "note_line")
)
