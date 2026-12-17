package alerts

const (
	capMergeBlockedTitle   = "Automaton merge blocked"
	capMergeBlockedLead    = "Task \"%1$s\" is finished but not merged. "
	capPlacementTitle      = "Task deferred: model %1$s was not loaded on node %2$s"
	capPlacementLead       = "Placement declined loading %1$s on %2$s (missing_model policy \"%3$s\")."
	capPlacementEnd        = " The task fails from here; raise the node's memory or disk, set the model size in compute_placement, or switch missing_model to auto_load to let admission load it anyway."
	capModelNotServedTitle = "Automaton model not served by any node"
	capModelNotServedLead  = "Automaton: %1$s\nPinned: %2$s\n%3$s\n"
	capHostLoadLead        = "Load average %1$s is above %2$s (%3$s x cores) for %4$s minute(s). Mode: %5$s."
	capUnlandedTitle       = "Pending Automaton branches above threshold"
	capUnlandedEnd         = " Review them under unlanded work in Housekeeping, or with `datawatch autonomous unlanded-work`."
	capUnlandedOldest      = " The oldest is %3$s, last commit %4$s ago."
	capFinishedWorkLead    = "%1$s Automaton(s) have finished work that is not on the default branch:\n%2$s"
	capFinishedWorkTitle   = "Finished work waiting to land: %1$s"
)

var (
	CodeAutomatonSessionLeaseBackendChanged = NewCode("automaton_session_lease_backend_changed",
		"Resumed session leased from a different backend",
		"Automaton task %1$s: session %2$s was leased on backend %3$s but runs backend %4$s. The lease now follows the backend the session runs.",
		"task", "session", "configured", "actual")

	CodeAutomatonTaskMemoryCeiling = NewCode("automaton_task_memory_ceiling",
		"Task stopped: memory ceiling exceeded",
		"Task %1$s was stopped because %2$s used %3$s MB, over the %4$s MB ceiling.",
		"task", "process", "peak_mb", "ceiling_mb")

	CodeAutomatonModelNotServedRefused = NewCode("automaton_model_not_served_refused",
		capModelNotServedTitle,
		capModelNotServedLead+"The pin was refused and nothing changed.",
		"automaton", "unit", "verdict")

	CodeAutomatonModelNotServedApplied = NewCode("automaton_model_not_served_applied",
		capModelNotServedTitle,
		capModelNotServedLead+"The pin was applied anyway because model routing is set to warn.",
		"automaton", "unit", "verdict")

	CodeNodeModelLoadFailed = NewCode("node_model_load_failed",
		"Model %1$s failed to load on node %2$s",
		"Node %2$s could not make %1$s resident: %3$s. The task moves to another node of this LLM entry, or fails when no other node is left.",
		"model", "node", "detail")

	CodeComputeNodeModelUnresponsive = NewCode("compute_node_model_unresponsive",
		"Compute node model unresponsive",
		"Compute node %1$s, model %2$s: %3$s consecutive unresponsive failures.",
		"node", "model", "failures")

	CodeTaskPlacementDeferred = NewCode("task_placement_deferred",
		capPlacementTitle,
		capPlacementLead+capPlacementEnd,
		"model", "node", "policy")

	CodeTaskPlacementDeferredPlanner = NewCode("task_placement_deferred_planner",
		capPlacementTitle,
		capPlacementLead+" Planner: %4$s"+capPlacementEnd,
		"model", "node", "policy", "planner")

	CodeTaskPlacementDeferredQuestion = NewCode("task_placement_deferred_question",
		capPlacementTitle,
		capPlacementLead+capPlacementEnd+" The operator's question is %4$s.",
		"model", "node", "policy", "question")

	CodeTaskPlacementDeferredPlannerQuestion = NewCode("task_placement_deferred_planner_question",
		capPlacementTitle,
		capPlacementLead+" Planner: %4$s"+capPlacementEnd+" The operator's question is %5$s.",
		"model", "node", "policy", "planner", "question")

	CodeAutomatonMergeBlockedFailed = NewCode("automaton_merge_blocked_failed",
		capMergeBlockedTitle,
		capMergeBlockedLead+"%2$s. Fix the cause named above; the merge is retried automatically.",
		"task", "detail")

	CodeAutomatonMergeBlockedDirtyWorktree = NewCode("automaton_merge_blocked_dirty_worktree",
		capMergeBlockedTitle,
		capMergeBlockedLead+"The Automaton worktree %2$s has uncommitted edits to %3$s, so finished task branches cannot be merged into it. Commit or discard those edits in the worktree, then the merge is retried automatically.",
		"task", "dir", "files")

	CodeAutomatonAdvancedOnMergedMember = NewCode("automaton_advanced_on_merged_member",
		"Automaton advanced on a merged member",
		"Automaton \"%1$s\" moved on past member \"%2$s\": its branch %3$s is already merged on %4$s (proving commit %5$s), so the cancelled member counts as completed. Read the decisions with: autonomous merged-members %6$s.",
		"automation", "member", "branch", "base", "commit", "id")

	CodeTaskMergeStalled = NewCode("task_merge_stalled",
		"Task merge stalled: %1$s",
		"Automaton \"%2$s\": the merge of task \"%1$s\" into its Automaton branch has been pending %3$s, past the %4$s-minute stalled-merge threshold. %5$s.",
		"task", "automaton", "age", "threshold_minutes", "result")

	CodeHostLoadHigh = NewCode("host_load_high",
		"Host load high: Automata may be slowed",
		capHostLoadLead+" No process groups could be read.",
		"load", "limit", "multiple", "minutes", "mode")

	CodeHostLoadHighGroups = NewCode("host_load_high_groups",
		"Host load high: Automata may be slowed",
		capHostLoadLead+"%6$s",
		"load", "limit", "multiple", "minutes", "mode", "groups")

	CodeAutomatonLandingMigrationPending = NewCode("automaton_landing_migration_pending",
		"Archived Automata with unlanded branches",
		"The landing migration marked %1$s archived Automata pending: their branch is not on the default branch. Merge each branch, or record keep or drop for its landing.",
		"count")

	CodeBackendBackoffRestored = NewCode("backend_backoff_restored",
		"Back-off restored after restart",
		"Backend %1$s is still backed off until %2$s. Automaton work for it waits for the flag to clear; sessions already running on it were not touched.",
		"backend", "until")

	CodeAutomatonPushSecretFindingsShadow = NewCode("automaton_push_secret_findings_shadow",
		"Automaton %1$s: %2$s pre-push secret finding(s) (shadow mode)",
		"%3$s",
		"automaton", "count", "summary")

	CodeAutomatonNotPushed = NewCode("automaton_not_pushed",
		"Automaton %1$s not pushed",
		"%2$s",
		"automaton", "reason")

	CodeUnlandedBranchesOverThreshold = NewCode("unlanded_branches_over_threshold",
		capUnlandedTitle,
		"%1$s pending Automaton branches wait for cleanup (threshold %2$s)."+capUnlandedEnd,
		"pending", "threshold")

	CodeUnlandedBranchesOverThresholdOldest = NewCode("unlanded_branches_over_threshold_oldest",
		capUnlandedTitle,
		"%1$s pending Automaton branches wait for cleanup (threshold %2$s)."+capUnlandedOldest+capUnlandedEnd,
		"pending", "threshold", "oldest", "age")

	CodeUnlandedBranchOverThreshold = NewCode("unlanded_branch_over_threshold",
		capUnlandedTitle,
		"%1$s pending Automaton branch wait for cleanup (threshold %2$s)."+capUnlandedEnd,
		"pending", "threshold")

	CodeUnlandedBranchOverThresholdOldest = NewCode("unlanded_branch_over_threshold_oldest",
		capUnlandedTitle,
		"%1$s pending Automaton branch wait for cleanup (threshold %2$s)."+capUnlandedOldest+capUnlandedEnd,
		"pending", "threshold", "oldest", "age")

	CodeFinishedWorkWaiting = NewCode("finished_work_waiting",
		capFinishedWorkTitle,
		capFinishedWorkLead,
		"count", "rows").AsPrompt()

	CodeFinishedWorkWaitingMore = NewCode("finished_work_waiting_more",
		capFinishedWorkTitle,
		capFinishedWorkLead+"... and %3$s more (datawatch autonomous finished-work lists them all)\n",
		"count", "rows", "more").AsPrompt()
)
