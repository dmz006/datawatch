package statusmodel

// table is built once from the per-level functions below.
var table = buildTable()

// Table returns a copy of every row.
func Table() []Entry { return append([]Entry(nil), table...) }

func buildTable() []Entry {
	var out []Entry
	for _, rows := range [][]Entry{
		planRows(), automationRows(), memberRows(), automatonRows(), storyRows(), taskRows(), sessionRows(),
	} {
		out = append(out, rows...)
	}
	return out
}

// builder collects the rows of one level.
type builder struct {
	level Level
	rows  []Entry
}

// add records one source of a code.
func (b *builder) add(engine string, cause Cause, code string, kind Kind, text string) {
	b.rows = append(b.rows, Entry{
		Level: b.level, Code: code, Kind: kind, Engine: engine, Cause: cause,
		WordingKey: "status." + string(b.level) + "." + code, Text: text,
	})
}

// value records the row of an engine value on its own.
func (b *builder) value(engine, code string, kind Kind, text string) {
	b.add(engine, Cause{}, code, kind, text)
}

// cannotTell records that the level's facts cannot be read.
func (b *builder) cannotTell() {
	b.add(NoEngineValue, fact(FactUnreadable), "cannot_tell", KindStopped, textCannotTell)
}

// Only the Automaton stores a value for built-and-unproved; other levels have to establish it.
func (b *builder) proofStates() {
	engine, cause := NoEngineValue, fact(FactBuiltAwaitingProof)
	if b.level == LevelAutomaton {
		engine, cause = "built_awaiting_proof", Cause{}
	}
	b.add(engine, cause, "built_awaiting_proof", KindWaiting, "Built, awaiting proof")
	b.add(NoEngineValue, fact(FactUsedRedoneResult), "awaiting_recheck", KindWaiting, "{last}, awaiting recheck")
}

func fact(v string) Cause     { return Cause{Set: CauseFact, Value: v} }
func wait(v string) Cause     { return Cause{Set: CauseWait, Value: v} }
func laneFill(v string) Cause { return Cause{Set: CauseLaneFill, Value: v} }
func occupant(v string) Cause { return Cause{Set: CauseLaneOccupant, Value: v} }
func stall(v string) Cause    { return Cause{Set: CauseStall, Value: v} }
func cursor(v string) Cause   { return Cause{Set: CauseCursor, Value: v} }
func verify(v string) Cause   { return Cause{Set: CauseVerify, Value: v} }
func budget(v string) Cause   { return Cause{Set: CauseBudgetAction, Value: v} }
func merge(v string) Cause    { return Cause{Set: CauseMerge, Value: v} }
func landing(v string) Cause  { return Cause{Set: CauseLanding, Value: v} }
func outcome(v string) Cause  { return Cause{Set: CauseOutcome, Value: v} }
func item(v string) Cause     { return Cause{Set: CausePendingItem, Value: v} }

// Texts used by more than one row.
const (
	textCannotTell  = "Cannot tell: {what}"
	textCompleted   = "Completed: {delivered}"
	textCancelled   = "Cancelled"
	textClosedEarly = "Closed before proof was required"
	textBlocked     = "Blocked: {reason}; way out: {way_out}"
	textFailed      = "Failed: {reason}; way out: {way_out}"
	textPaused      = "Paused: {reason}; way out: resume it"
	textRunning     = "Running"
	// textActivity is the activity of a step: the work path names it.
	textActivity      = "{activity}"
	textAwaitingMerge = "All tasks done, awaiting a merge of the branch"
	textDrainedNode   = "Blocked: every candidate node is drained, in maintenance, unhealthy or denies this work, " +
		"{reason}; way out: {way_out}"
	textBranchKept    = "Completed: branch kept unmerged by decision, {reason}"
	textDropped       = "Dropped: {reason}"
	textOperatorPause = "Paused: the operator has paused new work, {reason}; way out: resume new work"
)

// noProof records that a saved completion with nothing to prove it reads as
// closed before proof was required.
func (b *builder) noProof(engine string) {
	b.add(engine, fact(FactNoProof), "closed_before_proof", KindEnded, textClosedEarly)
}

// operatorPause words work under way that an operator pause covers: what has
// started goes on, and nothing new starts.
func (b *builder) operatorPause(engine string) {
	b.add(engine, fact(FactOperatorPause), "running_operator_paused", KindStopped, textOperatorPause)
	b.add(engine, fact(FactOperatorPauseInFlight), "running_finishing_in_flight", KindDoing,
		"Finishing work already started; the operator has paused new work")
}

func planRows() []Entry {
	b := &builder{level: LevelPlan}
	b.value("open", "open", KindWaiting, "Recorded, awaiting planning")
	b.value("planned", "planned", KindWaiting, "Planned, awaiting start")
	b.value("in_progress", "in_progress", KindDoing, "In progress")
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("shipped", "completed_shipped", KindEnded, textCompleted)
	b.value("done", "completed", KindEnded, textCompleted)
	b.noProof("shipped")
	b.noProof("done")
	b.value("deferred", "deferred", KindStopped, "Held: deferred, {reason}; way out: {way_out}")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.cannotTell()
	return b.rows
}

func automationRows() []Entry {
	b := &builder{level: LevelAutomation}
	b.value("draft", "draft", KindWaiting, "Drafted, awaiting activation")
	b.value("active", "running", KindDoing, textRunning)
	// A budget hold keeps the Automation active.
	b.add("active", budget("held"), "running_budget_held", KindWaiting,
		"Running, awaiting the budget to allow the next member: {reason}")
	b.value("paused", "paused", KindStopped, textPaused)
	b.add("paused", budget("paused"), "paused_budget", KindStopped,
		"Paused: by the budget policy, {reason}; way out: {way_out}")
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.add("blocked", budget("blocked"), "blocked_budget", KindStopped,
		"Blocked: by the budget policy, {reason}; way out: {way_out}")
	b.value("completed", "completed", KindEnded, textCompleted)
	b.noProof("completed")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.operatorPause("active")
	// No cursor moves until the operator answers a decision wait.
	b.add("active", cursor("waiting_for_operator"), "running_awaiting_operator_answer", KindWaiting,
		"Question asked, awaiting an answer from the operator")
	// An insert held for the operator. A paused or blocked Automation says its
	// own stop first.
	b.add("draft", fact(FactPendingInsert), "draft_insert_pending", KindWaiting,
		"Insert held, awaiting the operator's approval: {next}")
	b.add("active", fact(FactPendingInsert), "running_insert_pending", KindWaiting,
		"Insert held while members run, awaiting the operator's approval: {next}")
	b.add("paused", fact(FactPendingInsert), "paused_insert_pending", KindStopped,
		"Paused: {reason}, and an insert is held ({next}); way out: resume it, and approve the insert")
	b.add("blocked", fact(FactPendingInsert), "blocked_insert_pending", KindStopped,
		"Blocked: {reason}, and an insert is held ({next}); way out: {way_out}, and approve the insert")
	b.cannotTell()
	return b.rows
}

func memberRows() []Entry {
	b := &builder{level: LevelMember}
	b.value("pending", "pending", KindWaiting, "Not started, awaiting its turn")
	b.add("pending", cursor("waiting_for_slot"), "pending_awaiting_slot", KindWaiting,
		"Not started, awaiting a free slot")
	b.add("pending", cursor("waiting_for_stage"), "pending_awaiting_stage", KindWaiting,
		"Not started, awaiting an earlier stage: {next}")
	for _, p := range []struct{ state, code, text string }{
		{"waiting", "pending_awaiting_item_automaton",
			"Not started, awaiting an Automaton to be attached to its pending item: {next}"},
		{"attached", "pending_item_attached", "Automaton attached to its pending item, awaiting its turn"},
		{"done", "pending_item_done", "Pending item done, awaiting the Automation to pass it"},
	} {
		b.add("pending", item(p.state), p.code, KindWaiting, p.text)
	}
	// The row of a PendingInsert itself: it is not in the graph yet.
	b.add("pending", fact(FactPendingInsert), "insert_awaiting_approval", KindWaiting,
		"Insert held, awaiting approval by the operator: {reason}")
	runningMemberRows(b)
	b.value("completed", "completed", KindEnded, textCompleted)
	b.noProof("completed")
	// Software path: the member's Automaton has a branch still to be landed.
	b.add("completed", landing("pending"), "completed_awaiting_merge", KindWaiting, textAwaitingMerge)
	b.add("completed", landing("kept"), "completed_branch_kept", KindEnded, textBranchKept)
	b.add("completed", landing("dropped"), "completed_branch_dropped", KindEnded, textDropped)
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("skipped", "skipped", KindEnded, "Skipped by {who}")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	// A member mirrors one Automaton, so it shows these two states too.
	b.proofStates()
	b.cannotTell()
	return b.rows
}

// runningMemberRows words a running member. The engine value covers an
// Automaton or nested Automation in any state, so on its own it cannot say
// what is happening: the row comes from what the member mirrors.
func runningMemberRows(b *builder) {
	b.value("running", "cannot_tell", KindStopped, textCannotTell)
	b.add("running", cursor("waiting_for_operator"), "awaiting_operator_answer", KindWaiting,
		"Question asked, awaiting an answer from the operator")
	b.add("running", fact(FactJoinBranchesOpen), "join_awaiting_branches", KindWaiting,
		"Branches started, awaiting unfinished branches: {next}")
	b.operatorPause("running")

	row := func(set CauseSet, status, code string, kind Kind, text string) {
		b.add("running", Cause{Set: set, Value: status}, code, kind, text)
	}
	const working = "In progress"
	automaton := func(status, code string, kind Kind, text string) {
		row(CauseMemberAutomaton, status, code, kind, text)
	}
	automaton("running", "in_progress", KindDoing, working)
	automaton("active", "in_progress", KindDoing, working)
	automaton("planning", "running_automaton_planning", KindDoing, "Planning")
	automaton("draft", "running_automaton_draft", KindWaiting, "Member started, awaiting planning of its Automaton")
	automaton("needs_review", "running_automaton_needs_review", KindWaiting, "Automaton planned, awaiting review")
	automaton("revisions_asked", "running_automaton_revisions_asked", KindWaiting, "Revision requested, awaiting new planning")
	automaton("approved", "running_automaton_approved", KindWaiting, "Automaton approved, awaiting start")
	automaton("built_awaiting_proof", "running_automaton_built_awaiting_proof", KindWaiting,
		"Automaton built, awaiting proof")
	automaton("completed", "running_automaton_completed", KindWaiting,
		"Automaton completed, awaiting {next}")
	automaton("paused", "running_automaton_paused", KindStopped,
		"Paused: its Automaton is paused, so no new tasks start; way out: resume the Automaton")
	automaton("held", "running_automaton_held", KindStopped,
		"Held: its Automaton is on hold, {reason}; way out: release the hold")
	automaton("blocked", "running_automaton_blocked", KindStopped,
		"Blocked: its Automaton is blocked, {reason}; way out: {way_out}")
	automaton("failed", "running_automaton_failed", KindStopped,
		"Failed: its Automaton failed, {reason}; way out: {way_out}")
	automaton("rejected", "running_automaton_rejected", KindStopped,
		"Blocked: its Automaton was rejected, {reason}; way out: {way_out}")
	automaton("cancelled", "running_automaton_cancelled", KindStopped,
		"Blocked: its Automaton was cancelled, {reason}; way out: {way_out}")
	automaton("archived", "running_automaton_archived", KindStopped,
		"Blocked: its Automaton is archived, {reason}; way out: {way_out}")

	nested := func(status, code string, kind Kind, text string) {
		row(CauseMemberAutomation, status, code, kind, text)
	}
	nested("active", "in_progress", KindDoing, working)
	nested("draft", "running_nested_draft", KindWaiting, "Member started, awaiting activation of its nested Automation")
	nested("completed", "running_nested_completed", KindWaiting, "Nested Automation completed, awaiting {next}")
	nested("paused", "running_nested_paused", KindStopped,
		"Paused: its nested Automation is paused, {reason}; way out: resume it")
	nested("blocked", "running_nested_blocked", KindStopped,
		"Blocked: its nested Automation is blocked, {reason}; way out: {way_out}")
	nested("cancelled", "running_nested_cancelled", KindStopped,
		"Blocked: its nested Automation was cancelled, {reason}; way out: {way_out}")
}

func automatonRows() []Entry {
	b := &builder{level: LevelAutomaton}
	b.value("draft", "draft", KindWaiting, "Drafted, awaiting planning")
	b.value("planning", "planning", KindDoing, "Planning")
	b.value("needs_review", "needs_review", KindWaiting, "Planned, awaiting review")
	b.value("approved", "approved", KindWaiting, "Approved, awaiting start")
	b.value("revisions_asked", "revisions_asked", KindWaiting, "Revision requested, awaiting new planning")
	b.value("active", "running", KindDoing, textRunning)
	b.value("running", "running", KindDoing, textRunning)
	b.value("paused", "paused", KindStopped, "Paused: no new tasks start; way out: resume it")
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)

	const textHeld = "Held: {reason}; way out: release the hold"
	b.value("held", "held", KindStopped, textHeld)
	b.add("held", laneFill("operator_hold"), "held", KindStopped, textHeld)
	b.add(NoEngineValue, fact(FactUnplanned), "held_unplanned", KindStopped,
		"Held: not under an approved plan; way out: put it under an approved plan")

	// Closed records. Lane fill's work_closed refuses a start of closed work
	// and changes nothing about what the record is.
	b.value("completed", "completed", KindEnded, textCompleted)
	b.add("completed", laneFill("work_closed"), "completed", KindEnded, textCompleted)
	b.noProof("completed")
	// Software path: what became of the Automaton's branch. Kept is a
	// recorded decision, with its reason, to leave the branch unmerged.
	b.add("completed", landing("pending"), "completed_awaiting_merge", KindWaiting, textAwaitingMerge)
	b.add("completed", landing("landed"), "completed", KindEnded, textCompleted)
	b.add("completed", landing("kept"), "completed_branch_kept", KindEnded, textBranchKept)
	b.add("completed", landing("dropped"), "completed_branch_dropped", KindEnded, textDropped)
	b.value("rejected", "rejected", KindEnded, "Rejected")
	b.add("rejected", laneFill("work_closed"), "rejected", KindEnded, "Rejected")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.add("cancelled", laneFill("work_closed"), "cancelled", KindEnded, textCancelled)
	b.add("cancelled", fact(FactEndReasonDelivered), "cancelled", KindEnded, textCancelled)
	b.value("archived", "closed_before_proof", KindEnded, textClosedEarly)
	b.add("archived", laneFill("work_closed"), "closed_before_proof", KindEnded, textClosedEarly)
	// An archived record shows its saved outcome where that says what
	// happened. A saved delivered with no proof is only a claim, and held does
	// not say how the work ended.
	b.add("archived", outcome("superseded"), "superseded", KindEnded, "Superseded: {reason}")
	b.add("archived", outcome("dropped"), "dropped", KindEnded, textDropped)
	b.add("archived", outcome("delivered"), "closed_before_proof", KindEnded, textClosedEarly)
	b.add("archived", outcome("held"), "closed_before_proof", KindEnded, textClosedEarly)

	// Queued work: what lane fill and the stall detector say keeps it from
	// starting. Each queued status has its own codes.
	for _, q := range []struct{ status, last string }{
		{"draft", "Drafted"}, {"needs_review", "Planned"}, {"approved", "Approved"},
	} {
		queuedRows(b, q.status)
		laneFullRow(b, q.status, q.last)
	}
	// The stall detector also reports a full lane on these two.
	laneFullRow(b, "planning", "Planning started")
	laneFullRow(b, "revisions_asked", "Revision requested")

	// Only a needs_review Automaton can have these.
	const textCoverage = "Blocked: the plan coverage check failed and nobody has acknowledged it, {reason}; " +
		"way out: acknowledge the failure or plan again"
	b.add("needs_review", laneFill("plan_coverage_blocked"), "needs_review_plan_coverage_blocked", KindStopped, textCoverage)
	b.add("needs_review", stall("plan_coverage_blocked"), "needs_review_plan_coverage_blocked", KindStopped, textCoverage)
	b.add("needs_review", stall("judge_timed_out"), "needs_review_judge_timed_out", KindStopped,
		"Held: the judge timed out on every backend; way out: run the judge again")
	b.add("needs_review", stall("merge_pending"), "needs_review_awaiting_merge", KindWaiting,
		textAwaitingMerge)

	// Why a running Automaton does not occupy its lane. A task that counts as
	// finished here may have failed or been cancelled.
	b.add("running", occupant("waiting_review_merge"), "running_awaiting_completion_review", KindWaiting,
		"No task left to run, awaiting the completion review")
	b.add("running", occupant("merge_stalled"), "running_merge_stalled", KindStopped,
		"Blocked: a task-branch merge has made no progress, {reason}; way out: merge the branch")
	b.add("running", occupant("no_task_startable"), "running_no_task_startable", KindStopped,
		"Blocked: no task can start now, {reason}; way out: {way_out}")
	b.add("running", merge("merge_blocked"), "running_merge_blocked", KindStopped,
		"Blocked: the merge of a finished task cannot proceed, {reason}; way out: {way_out}")

	// A running Automaton that is only waiting.
	b.operatorPause("running")
	b.add("running", verify("waiting_for_verifier"), "running_awaiting_verifier", KindWaiting,
		"{last}, awaiting a verifier: {reason}")
	planningWaitRows(b)

	b.proofStates()
	b.cannotTell()
	return b.rows
}

// planningWaitRows words a planner that is not planning yet: the wait is
// stored on the Automaton.
func planningWaitRows(b *builder) {
	b.add("planning", wait("operator_pause"), "planning_paused_by_operator", KindStopped, textOperatorPause)
	b.add("planning", wait("node_drained_or_denied"), "planning_node_drained_or_denied", KindStopped, textDrainedNode)
	for _, w := range ledgerWaits {
		b.add("planning", wait(w.cause), "planning_"+w.suffix, KindWaiting, "Planning started, awaiting "+w.next)
	}
}

// ledgerWaits are the waits the capacity ledger gives a task or a planner
// alike. Only a full pool and a busy node are a wait for capacity.
var ledgerWaits = []struct{ cause, suffix, next string }{
	{"pool_full", "awaiting_capacity_pool_full", "capacity: {reason}"},
	{"node_busy", "awaiting_capacity_node_busy", "capacity on a node: {reason}"},
	{"rate_ceiling", "awaiting_rate_window", "room under a rate ceiling: {reason}"},
	{"backoff", "awaiting_backoff_end", "the end of a back-off: {reason}"},
	{"budget", "awaiting_budget_window", "room in the budget window: {reason}"},
	{"gpu_busy", "awaiting_gpu_load", "a lower GPU load on the node: {reason}"},
	{"shared_node", "awaiting_shared_node", "room on a node shared with a peer: {reason}"},
	{"adoption_pending", "awaiting_restart_adoption", "the adoption of work resumed after a restart: {reason}"},
	{"no_candidate_node", "awaiting_candidate_node", "a candidate node that can take it: {reason}"},
}

// queuedRows adds the refusals that can keep a draft, needs_review or
// approved Automaton from starting.
func queuedRows(b *builder, status string) {
	stopped := func(suffix, text string, causes ...Cause) {
		for _, c := range causes {
			b.add(status, c, status+"_"+suffix, KindStopped, text)
		}
	}
	stopped("held", "Held: {reason}; way out: {way_out}", laneFill("held"), stall("held"))
	stopped("sequenced_after_unshipped", "Held: sequenced after work that has not shipped, {reason}; way out: {way_out}",
		laneFill("sequenced_after_unshipped"))
	stopped("stale", "Held: not touched for too long, {reason}; way out: refresh it or plan it again",
		laneFill("stale"), stall("stale"))
	stopped("proposal_not_confirmed", "Held: its proposal is not confirmed, {reason}; way out: confirm the proposal",
		laneFill("proposal_not_confirmed"), stall("proposal_not_confirmed"))
	stopped("proposal_missing", "Held: no proposal can be read, {reason}; way out: {way_out}",
		laneFill("proposal_missing"))
	stopped("main_carries_work", "Held: the base branch already carries this work, {reason}; way out: {way_out}",
		laneFill("main_carries_work"))
	stopped("worktree_invalid", "Held: its recorded worktree cannot be used, {reason}; way out: {way_out}",
		laneFill("worktree_invalid"))
	stopped("operator_pause", "Paused: the operator has paused new work, {reason}; way out: resume new work",
		laneFill("operator_pause"))
	stopped("other_refusal", "Held: {reason}; way out: clear the reason named", stall("other_refusal"))
	b.add(status, laneFill("already_shipped"), status+"_already_shipped", KindWaiting,
		"Shipped record found, awaiting the closing of this record: {reason}")
}

func laneFullRow(b *builder, status, last string) {
	b.add(status, stall("lane_full"), status+"_awaiting_lane", KindWaiting, last+", awaiting a free lane")
}

func storyRows() []Entry {
	b := &builder{level: LevelStory}
	b.value("pending", "awaiting_pickup", KindWaiting, "{last}, awaiting pickup")
	b.value("awaiting_approval", "awaiting_approval", KindWaiting, "Not started, awaiting approval")
	b.value("in_progress", "in_progress", KindDoing, textActivity)
	b.operatorPause("in_progress")
	verifiedRows(b)
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.proofStates()
	b.cannotTell()
	return b.rows
}

// verifiedRows words a completed task or story: neither completed nor
// verified is the end. Some tasks complete with no check at all, so the value
// alone does not say verified.
func verifiedRows(b *builder) {
	b.value("completed", "finished_awaiting_next", KindWaiting, "{last}, awaiting {next}")
	b.add("completed", fact(FactCheckPassed), "verified_awaiting_next", KindWaiting, "Verified, awaiting {next}")
	b.add("completed", fact(FactDeliveryRecorded), "completed", KindEnded, textCompleted)
	b.noProof("completed")
}

func taskRows() []Entry {
	b := &builder{level: LevelTask}
	b.value("pending", "awaiting_pickup", KindWaiting, "{last}, awaiting pickup")
	b.value("queued", "queued_awaiting_pickup", KindWaiting, "{last}, awaiting pickup")
	for _, q := range []struct{ status, prefix string }{{"pending", "pending"}, {"queued", "queued"}} {
		b.add(q.status, wait("dependencies"), q.prefix+"_awaiting_dependencies", KindWaiting,
			"Not started, awaiting unfinished dependencies: {next}")
		b.add(q.status, fact(FactOperatorPause), q.prefix+"_paused_by_operator", KindStopped, textOperatorPause)
		b.add(q.status, wait("automaton_not_started"), q.prefix+"_awaiting_automaton_start", KindWaiting,
			"Not started, awaiting the start of its Automaton")
		b.add(q.status, wait("automaton_paused"), q.prefix+"_automaton_paused", KindStopped,
			"Paused: its Automaton is paused, so no new tasks start; way out: resume the Automaton")
		b.add(q.status, wait("next_in_line"), q.prefix+"_ready", KindWaiting, "Ready, awaiting its turn to start")
	}

	b.value("in_progress", "in_progress", KindDoing, textActivity)
	b.value("running_tests", "running_checks", KindDoing, "Running checks")
	b.value("verifying", "verifying", KindDoing, "Verifying")
	b.add("verifying", verify("waiting_for_verifier"), "awaiting_verifier", KindWaiting,
		"{last}, awaiting a verifier: {reason}")

	// waiting_capacity is worded from its cause. With no cause that is
	// recognised there is nothing true to say about the wait.
	const capacity = "waiting_capacity"
	b.value(capacity, "cannot_tell", KindStopped, textCannotTell)
	waiting := func(cause, code, text string) { b.add(capacity, wait(cause), code, KindWaiting, text) }
	for _, w := range ledgerWaits {
		waiting(w.cause, w.suffix, "Admitted, awaiting "+w.next)
	}
	waiting("global_cooldown", "awaiting_cooldown_end", "Admitted, awaiting the end of the global cooldown: {reason}")
	waiting("tree_lock", "awaiting_tree_lock", "Admitted, awaiting a working-tree lock: {reason}")
	waiting("await_external", "awaiting_external_condition", "Parked, awaiting an external condition: {reason}")
	waiting("await_decision", "awaiting_parked_decision", "Parked, awaiting an operator decision: {reason}")
	b.add(capacity, wait("node_drained_or_denied"), "node_drained_or_denied", KindStopped, textDrainedNode)
	b.add(capacity, wait("operator_pause"), "paused_by_operator", KindStopped, textOperatorPause)
	waiting("automation_budget", "awaiting_automation_budget",
		"Admitted, awaiting room under the Automation's budget ceiling: {reason}")
	waiting("placement_approval", "awaiting_placement_approval",
		"Admitted, awaiting the operator's approval to load a model: {reason}")
	waiting("no_node_leased", "awaiting_node_lease", "Admitted, awaiting a compute node of its LLM entry: {reason}")
	b.add(capacity, wait("model_load"), "loading_model", KindDoing, "Loading a model onto a node")
	waiting("slot_reserved", "awaiting_reserved_slot",
		"Admitted, awaiting a slot (the last one is held for queued workers): {reason}")
	waiting("session_cap", "awaiting_session_cap", "Admitted, awaiting a free session under the session limit: {reason}")
	waiting("workspace_lock", "awaiting_workspace_lock", "Admitted, awaiting a workspace lock: {reason}")
	waiting("daemon_draining", "awaiting_daemon_restart",
		"Admitted, awaiting a daemon that is not shutting down: {reason}")
	b.add(capacity, fact(FactResumeAwaitingSlot), "resume_awaiting_slot", KindWaiting,
		"{last}, awaiting a slot to go on: {reason}")
	retryWaitRows(b)
	b.add("waiting_decision", wait("claude_retry_limit"), "claude_retry_limit_held", KindStopped,
		"Held: the Claude retries are used up and no other backend is available, {reason}; "+
			"way out: route it to another backend, raise the retry limit, or cancel it")

	b.value("waiting_decision", "awaiting_decision", KindWaiting, "Not started, awaiting an operator decision: {next}")

	// A not-started task held until another task's branch is merged.
	for _, h := range []struct{ status, code string }{
		{"pending", "pending_awaiting_task_merge"},
		{"queued", "queued_awaiting_task_merge"},
		{capacity, "admitted_awaiting_task_merge"},
		{"waiting_decision", "decision_wait_awaiting_task_merge"},
	} {
		b.add(h.status, wait("task_merge"), h.code, KindWaiting, "Not started, awaiting a task merge: {reason}")
	}

	b.value("awaiting_approval", "awaiting_approval", KindWaiting, "Not started, awaiting approval")
	b.value("review_needed", "review_needed", KindStopped, "Held: {reason}; way out: retry or cancel it")
	b.add("review_needed", merge("held"), "review_needed_merge_held", KindStopped,
		"Held: its merge is held for the operator, {reason}; way out: {way_out}")
	verifiedRows(b)
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.proofStates()
	b.cannotTell()
	return b.rows
}

// retryWaitRows words the two waits an executor serves without changing the
// task's status. The stored reason says what is really happening.
func retryWaitRows(b *builder) {
	for _, s := range []struct{ status, prefix string }{
		{"pending", "pending"}, {"queued", "queued"}, {"in_progress", "in_progress"},
		{"running_tests", "running_tests"}, {"verifying", "verifying"}, {"waiting_capacity", "admitted"},
	} {
		b.add(s.status, wait("attempt_backoff"), s.prefix+"_awaiting_attempt_backoff", KindWaiting,
			"Attempt ended, awaiting the end of its back-off: {reason}")
		b.add(s.status, wait("infra_retry"), s.prefix+"_awaiting_infra_retry", KindWaiting,
			"Infrastructure failure recorded, awaiting the retry: {reason}")
	}
}

// sessionRows words a session. A session ending says nothing about its work.
func sessionRows() []Entry {
	b := &builder{level: LevelSession}
	b.value("running", "running", KindDoing, textRunning)
	b.value("waiting_input", "awaiting_input", KindWaiting, "{last}, awaiting input")
	b.value("rate_limited", "rate_limited", KindStopped, "Paused: the session is rate limited; way out: {way_out}")
	b.value("stalled", "stalled", KindStopped,
		"Cannot tell: whether the session is still working (its process has died, or it has been silent too long)")
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("complete", "ended", KindEnded, "Session ended")
	b.value("killed", "stopped_by", KindEnded, "Stopped by {who}")
	b.cannotTell()
	return b.rows
}
