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

// proofStates records the two states no engine value exists for yet: built
// and not yet proved, and waiting for a recheck.
func (b *builder) proofStates() {
	b.add(NoEngineValue, fact(FactBuiltAwaitingProof), "built_awaiting_proof", KindWaiting, "Built, awaiting proof")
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
)

func planRows() []Entry {
	b := &builder{level: LevelPlan}
	b.value("open", "open", KindWaiting, "Recorded, awaiting planning")
	b.value("planned", "planned", KindWaiting, "Planned, awaiting start")
	b.value("in_progress", "in_progress", KindDoing, "In progress")
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("shipped", "completed_shipped", KindEnded, textCompleted)
	b.value("done", "completed", KindEnded, textCompleted)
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
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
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
	// A running member covers a running and a paused Automaton, so it does
	// not read "Running".
	b.value("running", "in_progress", KindDoing, "In progress")
	b.add("running", cursor("waiting_for_operator"), "awaiting_operator_answer", KindWaiting,
		"Question asked, awaiting an answer from the operator")
	b.value("completed", "completed", KindEnded, textCompleted)
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("skipped", "skipped", KindEnded, "Skipped by {who}")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.cannotTell()
	return b.rows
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

	// Closed records. Lane fill's work_closed refuses a start of closed work
	// and changes nothing about what the record is.
	b.value("completed", "completed", KindEnded, textCompleted)
	b.add("completed", laneFill("work_closed"), "completed", KindEnded, textCompleted)
	b.add("completed", fact(FactNoProof), "closed_before_proof", KindEnded, textClosedEarly)
	b.value("rejected", "rejected", KindEnded, "Rejected")
	b.add("rejected", laneFill("work_closed"), "rejected", KindEnded, "Rejected")
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.add("cancelled", laneFill("work_closed"), "cancelled", KindEnded, textCancelled)
	b.add("cancelled", fact(FactEndReasonDelivered), "cancelled", KindEnded, textCancelled)
	b.value("archived", "closed_before_proof", KindEnded, textClosedEarly)
	b.add("archived", laneFill("work_closed"), "closed_before_proof", KindEnded, textClosedEarly)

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
		"All tasks done, awaiting a merge of the branch")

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

	b.proofStates()
	b.cannotTell()
	return b.rows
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
	b.value("in_progress", "building", KindDoing, "Building")
	verifiedRows(b)
	b.value("blocked", "blocked", KindStopped, textBlocked)
	b.value("failed", "failed", KindStopped, textFailed)
	b.value("cancelled", "cancelled", KindEnded, textCancelled)
	b.proofStates()
	b.cannotTell()
	return b.rows
}

// verifiedRows words a completed task or story: verified is not the end.
func verifiedRows(b *builder) {
	b.value("completed", "verified_awaiting_next", KindWaiting, "Verified, awaiting {next}")
	b.add("completed", fact(FactDeliveryRecorded), "completed", KindEnded, textCompleted)
	b.add("completed", fact(FactNoProof), "closed_before_proof", KindEnded, textClosedEarly)
}

func taskRows() []Entry {
	b := &builder{level: LevelTask}
	b.value("pending", "awaiting_pickup", KindWaiting, "{last}, awaiting pickup")
	b.value("queued", "queued_awaiting_pickup", KindWaiting, "{last}, awaiting pickup")
	for _, q := range []struct{ status, prefix string }{{"pending", "pending"}, {"queued", "queued"}} {
		b.add(q.status, wait("dependencies"), q.prefix+"_awaiting_dependencies", KindWaiting,
			"Not started, awaiting unfinished dependencies: {next}")
		b.add(q.status, wait("automaton_not_started"), q.prefix+"_awaiting_automaton_start", KindWaiting,
			"Not started, awaiting the start of its Automaton")
		b.add(q.status, wait("automaton_paused"), q.prefix+"_automaton_paused", KindStopped,
			"Paused: its Automaton is paused, so no new tasks start; way out: resume the Automaton")
		b.add(q.status, wait("next_in_line"), q.prefix+"_ready", KindWaiting, "Ready, awaiting its turn to start")
	}

	b.value("in_progress", "building", KindDoing, "Building")
	b.value("running_tests", "running_checks", KindDoing, "Running checks")
	b.value("verifying", "verifying", KindDoing, "Verifying")
	b.add("verifying", verify("waiting_for_verifier"), "awaiting_verifier", KindWaiting,
		"Built, awaiting a verifier: {reason}")

	// waiting_capacity is worded from its cause. With no cause that is
	// recognised there is nothing true to say about the wait.
	const capacity = "waiting_capacity"
	b.value(capacity, "cannot_tell", KindStopped, textCannotTell)
	waiting := func(cause, code, text string) { b.add(capacity, wait(cause), code, KindWaiting, text) }
	waiting("pool_full", "awaiting_capacity_pool_full", "Admitted, awaiting capacity: {reason}")
	waiting("node_busy", "awaiting_capacity_node_busy", "Admitted, awaiting capacity on a node: {reason}")
	waiting("rate_ceiling", "awaiting_rate_window", "Admitted, awaiting room under a rate ceiling: {reason}")
	waiting("backoff", "awaiting_backoff_end", "Admitted, awaiting the end of a back-off: {reason}")
	waiting("budget", "awaiting_budget_window", "Admitted, awaiting room in the budget window: {reason}")
	waiting("global_cooldown", "awaiting_cooldown_end", "Admitted, awaiting the end of the global cooldown: {reason}")
	waiting("tree_lock", "awaiting_tree_lock", "Admitted, awaiting a working-tree lock: {reason}")
	waiting("await_external", "awaiting_external_condition", "Parked, awaiting an external condition: {reason}")
	waiting("await_decision", "awaiting_parked_decision", "Parked, awaiting an operator decision: {reason}")
	b.add(capacity, wait("node_drained_or_denied"), "node_drained_or_denied", KindStopped,
		"Blocked: every candidate node is drained, in maintenance or denies this work, {reason}; way out: {way_out}")

	b.value("waiting_decision", "awaiting_decision", KindWaiting, "Not started, awaiting an operator decision: {next}")

	// A not-started task held until another task's branch is merged.
	for _, h := range []struct{ status, code string }{
		{"pending", "pending_awaiting_task_merge"},
		{"queued", "queued_awaiting_task_merge"},
		{capacity, "admitted_awaiting_task_merge"},
		{"waiting_decision", "decision_wait_awaiting_task_merge"},
	} {
		b.add(h.status, merge(MergeHoldNote), h.code, KindWaiting, "Not started, awaiting a task merge: {reason}")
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
