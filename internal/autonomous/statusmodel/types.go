// Package statusmodel is the one table of status kinds, codes and English
// wording for every engine status value and wait cause, at every level. It
// holds names and wording only: it reads no record and decides no state. It
// imports neither internal/autonomous nor internal/session, because they
// import it; engine values are therefore written here as plain strings, and
// the package test reads their constants from the source.
package statusmodel

// Level is what a status describes.
type Level string

// The eight levels. The project level has no engine value, so the table has
// no entry for it.
const (
	LevelProject    Level = "project"
	LevelPlan       Level = "plan"
	LevelAutomation Level = "automation"
	LevelMember     Level = "member"
	LevelAutomaton  Level = "automaton"
	LevelStory      Level = "story"
	LevelTask       Level = "task"
	LevelSession    Level = "session"
)

// Kind is which of the four sorts of status an entry is.
type Kind string

// The four kinds.
const (
	// KindDoing names the activity under way.
	KindDoing Kind = "doing"
	// KindWaiting reads "<just did>, awaiting <next>": it names what is
	// awaited.
	KindWaiting Kind = "waiting"
	// KindStopped reads "Held / Blocked / Failed / Paused: <reason and way
	// out>", or "Cannot tell: <what>" when the facts cannot be read.
	KindStopped Kind = "stopped"
	// KindEnded is a final state.
	KindEnded Kind = "ended"
)

// CauseSet names the family of constants a cause value comes from. The same
// value (for example "held") means different things in different sets.
type CauseSet string

// The cause sets. All but CauseFact name constants in internal/autonomous.
const (
	// CauseWait: the WaitCause constants.
	CauseWait CauseSet = "wait"
	// CauseLaneFill: the LaneFillReason refusal codes.
	CauseLaneFill CauseSet = "lane_fill"
	// CauseLaneOccupant: the LaneOcc waiting-lane codes.
	CauseLaneOccupant CauseSet = "lane_occupant"
	// CauseStall: the StallBlocker codes of the priority stall detector.
	CauseStall CauseSet = "stall"
	// CauseCursor: the CursorStatus values of an Automation's live cursor.
	CauseCursor CauseSet = "cursor"
	// CauseVerify: the verify states of a task in verification.
	CauseVerify CauseSet = "verify"
	// CauseBudgetAction: the BudgetAction values of an Automation's budget
	// state.
	CauseBudgetAction CauseSet = "budget_action"
	// CauseMerge: what keeps a task or an Automaton waiting on a merge. This
	// set belongs to the software path.
	CauseMerge CauseSet = "merge"
	// CauseLanding: the LandingState values of an Automaton's branch. This
	// set belongs to the software path.
	CauseLanding CauseSet = "landing"
	// CauseOutcome: the Outcome classes saved on a closed record.
	CauseOutcome CauseSet = "closed_outcome"
	// CauseMemberAutomaton: the status of the Automaton a running member
	// mirrors.
	CauseMemberAutomaton CauseSet = "member_automaton"
	// CauseMemberAutomation: the status of the nested Automation a running
	// member mirrors.
	CauseMemberAutomation CauseSet = "member_automation"
	// CausePendingItem: the PendingItemState of a not-started pending item
	// member.
	CausePendingItem CauseSet = "pending_item"
	// CauseFact: a fact about the record that no engine constant names. The
	// Fact values below are its whole list.
	CauseFact CauseSet = "fact"
)

// SoftwarePathActivity is the built-in software path's word for the activity
// of a story or task in progress. It fills {activity} on that path only: every
// other work path gives the word in its own data.
const SoftwarePathActivity = "Building"

// The CauseFact values. Whoever uses the table has to establish the fact;
// only the Automaton level stores built-and-unproved as an engine value.
const (
	// FactUnreadable: the facts needed for a status cannot be read.
	FactUnreadable = "facts_unreadable"
	// FactBuiltAwaitingProof: the work is built and not yet proved.
	FactBuiltAwaitingProof = "built_awaiting_proof"
	// FactUsedRedoneResult: the work used a result that was then redone.
	FactUsedRedoneResult = "used_redone_result"
	// FactDeliveryRecorded: what a verified task or story was for has been
	// delivered, so it has ended.
	FactDeliveryRecorded = "delivery_recorded"
	// FactNoProof: the record says completed and holds no proof.
	FactNoProof = "completed_with_no_proof"
	// FactEndReasonDelivered: a cancelled record whose saved end reason is
	// "delivered".
	FactEndReasonDelivered = "end_reason_delivered"
	// FactCheckPassed: a check ran on the work and passed
	// (autonomous.CheckPassed; for a story, on every one of its tasks). A
	// completed value alone does not say so.
	FactCheckPassed = "check_passed"
	// FactOperatorPause: an operator pause (internal/pause) covers the work
	// and nothing of it has a live session.
	FactOperatorPause = "operator_pause"
	// FactOperatorPauseInFlight: an operator pause covers the work, and work
	// already started still has a live session.
	FactOperatorPauseInFlight = "operator_pause_in_flight"
	// FactPendingInsert: the Automation holds a PendingInsert that waits for
	// the operator's approval. On a member row it is that insert itself.
	FactPendingInsert = "pending_insert"
	// FactJoinBranchesOpen: a running join member still has unfinished
	// branches.
	FactJoinBranchesOpen = "join_branches_open"
	// FactResumeAwaitingSlot: a parked task has what it was parked for and
	// waits for a slot (autonomous.ResumeSlotWait). Its wait reason keeps
	// the park prefix, so ask this before the reason's WaitCause.
	FactResumeAwaitingSlot = "resume_awaiting_slot"
	// FactUnplanned: no approved plan lists the Automaton.
	FactUnplanned = "not_under_approved_plan"
)

// Cause is why an engine value is worded the way an entry words it. The zero
// Cause means the engine value alone.
type Cause struct {
	Set   CauseSet `json:"set,omitempty"`
	Value string   `json:"value,omitempty"`
}

// NoEngineValue marks an entry for a state the engine has no value for yet.
const NoEngineValue = ""

// Entry is one row of the table. Within a level one code means one thing: two
// rows with the same level and code have the same kind, wording key and text.
// A code comes from one engine value only, except "running" at the automaton
// level (the engine value "active" is a legacy alias of "running"),
// "closed_before_proof" and "cannot_tell". One engine value may have several
// codes, told apart by cause.
//
// The legacy Automaton value active takes no row with a cause: look such a
// record up as running.
//
// A wait stored as text is told apart by autonomous.StatusWaitCause, whose
// WaitCause is the cause value of CauseWait. autonomous.ClassifyWaitReason
// gives the API's cause values, which are fewer and coarser: the table is not
// looked up by them. A stored reason whose cause has no
// row at that status reads cannot_tell. So does a reason with no known cause,
// except on waiting_decision, where it is the decision gate's own sentence and
// the value's own row applies; a planning Automaton with any stored reason is
// not planning yet and never takes its own row. The causes attempt_backoff and
// infra_retry leave the status unchanged, so the reason is looked at on every
// unfinished task.
//
// Where several rows could apply, FactNoProof is asked before any CauseLanding
// row: a completion with nothing to prove it reads closed before proof was
// required whatever became of its branch. For a pending or queued task,
// FactOperatorPause is asked before its queue cause, so paused work never reads
// ready.
//
// Codes are the same for every work path. Text is English. A name in braces is
// filled in at run time: {activity} the work path's word for the step under
// way, {last} what was just done, {next} what is awaited, {reason} the
// recorded reason, {way_out} what clears it, {who} who acted, {delivered}
// what was delivered, {what} what cannot be told. A {reason} that was never saved stays
// blank: no words are made up in its place.
type Entry struct {
	Level Level  `json:"level"`
	Code  string `json:"code"`
	Kind  Kind   `json:"kind"`
	// Engine is the engine status value the row comes from, after any
	// normalization of old stored values, or NoEngineValue.
	Engine     string `json:"engine,omitempty"`
	Cause      Cause  `json:"cause"`
	WordingKey string `json:"wording_key"`
	Text       string `json:"text"`
}
