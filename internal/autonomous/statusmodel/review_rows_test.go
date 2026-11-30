package statusmodel_test

// The rows the review of the first table asked for. The coverage tests cannot
// require them: their facts have no engine constant, or one cause is worded
// at several levels and statuses.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	sm "github.com/dmz006/datawatch/internal/autonomous/statusmodel"
)

type wantRow struct {
	level  sm.Level
	engine string
	set    sm.CauseSet
	cause  string
	code   string
	kind   sm.Kind
}

func missingRows(table []sm.Entry, rows []wantRow) []string {
	var out []string
	for _, w := range rows {
		if !has(table, func(e sm.Entry) bool {
			return e.Level == w.level && e.Engine == w.engine && e.Cause == (sm.Cause{Set: w.set, Value: w.cause}) &&
				e.Code == w.code && e.Kind == w.kind
		}) {
			out = append(out, fmt.Sprintf("%s %q %s %q -> %s (%s)", w.level, w.engine, w.set, w.cause, w.code, w.kind))
		}
	}
	return out
}

func checkRows(t *testing.T, rows []wantRow) {
	t.Helper()
	if m := missingRows(sm.Table(), rows); len(m) > 0 {
		t.Errorf("%d rows are missing:\n%s", len(m), strings.Join(m, "\n"))
	}
}

const (
	doing   = sm.KindDoing
	waiting = sm.KindWaiting
	stopped = sm.KindStopped
	ended   = sm.KindEnded
)

func fromFact(level sm.Level, engine, f, code string, kind sm.Kind) wantRow {
	return wantRow{level, engine, sm.CauseFact, f, code, kind}
}

// B1: every wait stored as text has a row where it is stored.
func TestStoredTextWaitRows(t *testing.T) {
	var rows []wantRow
	capacityRow := func(c autonomous.WaitCause, code string, kind sm.Kind) {
		rows = append(rows, wantRow{sm.LevelTask, "waiting_capacity", sm.CauseWait, string(c), code, kind})
	}
	capacityRow(autonomous.WaitCauseOperatorPause, "paused_by_operator", stopped)
	capacityRow(autonomous.WaitCausePlacementApproval, "awaiting_placement_approval", waiting)
	capacityRow(autonomous.WaitCauseNoNodeLeased, "awaiting_node_lease", waiting)
	capacityRow(autonomous.WaitCauseAutomationBudget, "awaiting_automation_budget", waiting)
	capacityRow(autonomous.WaitCauseModelLoad, "loading_model", doing)
	capacityRow(autonomous.WaitCauseSlotReserved, "awaiting_reserved_slot", waiting)
	capacityRow(autonomous.WaitCauseAdoptionPending, "awaiting_restart_adoption", waiting)
	capacityRow(autonomous.WaitCauseGPUBusy, "awaiting_gpu_load", waiting)
	capacityRow(autonomous.WaitCauseSharedNode, "awaiting_shared_node", waiting)
	capacityRow(autonomous.WaitCauseNoCandidateNode, "awaiting_candidate_node", waiting)
	capacityRow(autonomous.WaitCauseSessionCap, "awaiting_session_cap", waiting)
	capacityRow(autonomous.WaitCauseWorkspaceLock, "awaiting_workspace_lock", waiting)
	capacityRow(autonomous.WaitCauseDaemonDraining, "awaiting_daemon_restart", waiting)
	rows = append(rows,
		fromFact(sm.LevelTask, "waiting_capacity", sm.FactResumeAwaitingSlot, "resume_awaiting_slot", waiting),
		wantRow{sm.LevelTask, "waiting_decision", sm.CauseWait, string(autonomous.WaitCauseClaudeRetryLimit), "claude_retry_limit_held", stopped})
	for _, s := range unfinished {
		prefix := string(s)
		if s == autonomous.TaskWaitingCapacity {
			prefix = "admitted"
		}
		rows = append(rows,
			wantRow{sm.LevelTask, string(s), sm.CauseWait, string(autonomous.WaitCauseAttemptBackoff), prefix + "_awaiting_attempt_backoff", waiting},
			wantRow{sm.LevelTask, string(s), sm.CauseWait, string(autonomous.WaitCauseInfraRetry), prefix + "_awaiting_infra_retry", waiting})
	}
	// A queued planner stores its wait on the Automaton.
	for c, code := range map[autonomous.WaitCause]string{
		autonomous.WaitCauseOperatorPause:       "planning_paused_by_operator",
		autonomous.WaitCausePoolFull:            "planning_awaiting_capacity_pool_full",
		autonomous.WaitCauseNodeBusy:            "planning_awaiting_capacity_node_busy",
		autonomous.WaitCauseRateCeiling:         "planning_awaiting_rate_window",
		autonomous.WaitCauseBackoff:             "planning_awaiting_backoff_end",
		autonomous.WaitCauseBudget:              "planning_awaiting_budget_window",
		autonomous.WaitCauseGPUBusy:             "planning_awaiting_gpu_load",
		autonomous.WaitCauseSharedNode:          "planning_awaiting_shared_node",
		autonomous.WaitCauseAdoptionPending:     "planning_awaiting_restart_adoption",
		autonomous.WaitCauseNoCandidateNode:     "planning_awaiting_candidate_node",
		autonomous.WaitCauseNodeDrainedOrDenied: "planning_node_drained_or_denied",
	} {
		kind := waiting
		if c == autonomous.WaitCauseOperatorPause || c == autonomous.WaitCauseNodeDrainedOrDenied {
			kind = stopped
		}
		rows = append(rows, wantRow{sm.LevelAutomaton, "planning", sm.CauseWait, string(c), code, kind})
	}
	rows = append(rows, wantRow{sm.LevelAutomaton, "running", sm.CauseVerify, autonomous.VerifyStateWaitingForVerifier,
		"running_awaiting_verifier", waiting})
	rows = append(rows, wantRow{sm.LevelAutomation, "active", sm.CauseCursor, autonomous.CursorStatusWaitingForOperator,
		"running_awaiting_operator_answer", waiting})
	checkRows(t, rows)
}

// B2: running work under an operator pause does not read running.
func TestOperatorPauseRows(t *testing.T) {
	var rows []wantRow
	for _, l := range []struct {
		level  sm.Level
		engine string
	}{{sm.LevelAutomaton, "running"}, {sm.LevelAutomation, "active"}, {sm.LevelMember, "running"}, {sm.LevelStory, "in_progress"}} {
		rows = append(rows,
			fromFact(l.level, l.engine, sm.FactOperatorPause, "running_operator_paused", stopped),
			fromFact(l.level, l.engine, sm.FactOperatorPauseInFlight, "running_finishing_in_flight", doing))
	}
	checkRows(t, rows)
}

// B3: completed work whose branch is not on the default branch does not just
// read completed (software path).
func TestLandingRows(t *testing.T) {
	landing := func(level sm.Level, state autonomous.LandingState, code string, kind sm.Kind) wantRow {
		return wantRow{level, "completed", sm.CauseLanding, string(state), code, kind}
	}
	checkRows(t, []wantRow{
		landing(sm.LevelAutomaton, autonomous.LandingPending, "completed_awaiting_merge", waiting),
		landing(sm.LevelAutomaton, autonomous.LandingLanded, "completed", ended),
		landing(sm.LevelAutomaton, autonomous.LandingKept, "completed_branch_kept", ended),
		landing(sm.LevelAutomaton, autonomous.LandingDropped, "completed_branch_dropped", ended),
		landing(sm.LevelMember, autonomous.LandingPending, "completed_awaiting_merge", waiting),
	})
}

// B4: a saved completion with no proof reads closed before proof was
// required, at every level that can hold one.
func TestNoProofRows(t *testing.T) {
	var rows []wantRow
	for _, l := range []struct {
		level   sm.Level
		engines []string
	}{
		{sm.LevelPlan, []string{"shipped", "done"}}, {sm.LevelAutomation, []string{"completed"}},
		{sm.LevelMember, []string{"completed"}}, {sm.LevelAutomaton, []string{"completed"}},
		{sm.LevelStory, []string{"completed"}}, {sm.LevelTask, []string{"completed"}},
	} {
		for _, engine := range l.engines {
			rows = append(rows, fromFact(l.level, engine, sm.FactNoProof, "closed_before_proof", ended))
		}
	}
	checkRows(t, rows)
}

// B5: a held insert is awaited by name.
func TestPendingInsertRows(t *testing.T) {
	ins := func(level sm.Level, engine, code string, kind sm.Kind) wantRow {
		return fromFact(level, engine, sm.FactPendingInsert, code, kind)
	}
	checkRows(t, []wantRow{
		ins(sm.LevelAutomation, "draft", "draft_insert_pending", waiting),
		ins(sm.LevelAutomation, "active", "running_insert_pending", waiting),
		ins(sm.LevelAutomation, "paused", "paused_insert_pending", stopped),
		ins(sm.LevelAutomation, "blocked", "blocked_insert_pending", stopped),
		ins(sm.LevelMember, "pending", "insert_awaiting_approval", waiting),
	})
}

// The calls the review marked wrong: what was verified, and what a running
// member is really doing.
func TestVerifiedAndRunningMemberRows(t *testing.T) {
	var rows []wantRow
	for _, level := range []sm.Level{sm.LevelStory, sm.LevelTask} {
		rows = append(rows,
			wantRow{level, "completed", "", "", "finished_awaiting_next", waiting},
			fromFact(level, "completed", sm.FactCheckPassed, "verified_awaiting_next", waiting))
	}
	over := func(set sm.CauseSet, status, code string, kind sm.Kind) {
		rows = append(rows, wantRow{sm.LevelMember, "running", set, status, code, kind})
	}
	// Alone, running says nothing about what the member is doing.
	rows = append(rows, wantRow{sm.LevelMember, "running", "", "", "cannot_tell", stopped})
	for status, w := range map[autonomous.PRDStatus]struct {
		code string
		kind sm.Kind
	}{
		autonomous.PRDRunning:        {"in_progress", doing},
		autonomous.PRDActive:         {"in_progress", doing},
		autonomous.PRDPlanning:       {"running_automaton_planning", doing},
		autonomous.PRDDraft:          {"running_automaton_draft", waiting},
		autonomous.PRDNeedsReview:    {"running_automaton_needs_review", waiting},
		autonomous.PRDRevisionsAsked: {"running_automaton_revisions_asked", waiting},
		autonomous.PRDApproved:       {"running_automaton_approved", waiting},
		autonomous.PRDCompleted:      {"running_automaton_completed", waiting},
		autonomous.PRDPaused:         {"running_automaton_paused", stopped},
		autonomous.PRDHeld:           {"running_automaton_held", stopped},
		autonomous.PRDBlocked:        {"running_automaton_blocked", stopped},
		autonomous.PRDFailed:         {"running_automaton_failed", stopped},
		autonomous.PRDRejected:       {"running_automaton_rejected", stopped},
		autonomous.PRDCancelled:      {"running_automaton_cancelled", stopped},
		autonomous.PRDArchived:       {"running_automaton_archived", stopped},
	} {
		over(sm.CauseMemberAutomaton, string(status), w.code, w.kind)
	}
	over(sm.CauseMemberAutomation, "active", "in_progress", doing)
	over(sm.CauseMemberAutomation, "draft", "running_nested_draft", waiting)
	over(sm.CauseMemberAutomation, "completed", "running_nested_completed", waiting)
	over(sm.CauseMemberAutomation, "paused", "running_nested_paused", stopped)
	over(sm.CauseMemberAutomation, "blocked", "running_nested_blocked", stopped)
	over(sm.CauseMemberAutomation, "cancelled", "running_nested_cancelled", stopped)
	rows = append(rows,
		fromFact(sm.LevelMember, "running", sm.FactJoinBranchesOpen, "join_awaiting_branches", waiting),
		wantRow{sm.LevelMember, "pending", sm.CausePendingItem, "waiting", "pending_awaiting_item_automaton", waiting},
		wantRow{sm.LevelMember, "pending", sm.CausePendingItem, "attached", "pending_item_attached", waiting},
		wantRow{sm.LevelMember, "pending", sm.CausePendingItem, "done", "pending_item_done", waiting},
		fromFact(sm.LevelMember, sm.NoEngineValue, sm.FactBuiltAwaitingProof, "built_awaiting_proof", waiting),
		fromFact(sm.LevelMember, sm.NoEngineValue, sm.FactUsedRedoneResult, "awaiting_recheck", waiting))
	checkRows(t, rows)
}

// An archived record shows the outcome saved on it where that says what
// happened. A saved delivered is an unproven claim of completion.
func TestArchivedOutcomeRows(t *testing.T) {
	for outcome, w := range map[string]struct{ code, text string }{
		autonomous.OutcomeSuperseded: {"superseded", "Superseded: {reason}"},
		autonomous.OutcomeDropped:    {"dropped", "Dropped: {reason}"},
		autonomous.OutcomeDelivered:  {"closed_before_proof", "Closed before proof was required"},
		autonomous.OutcomeHeld:       {"closed_before_proof", "Closed before proof was required"},
	} {
		e := one(t, sm.LevelAutomaton, "archived", sm.Cause{Set: sm.CauseOutcome, Value: outcome})
		if e.Code != w.code || e.Text != w.text || e.Kind != ended {
			t.Errorf("archived, saved %s = %s %s %q, want ended %s %q", outcome, e.Kind, e.Code, e.Text, w.code, w.text)
		}
	}
}

// The activity word of a step comes from the work path. No code and no story
// or task text carries the software path's word.
func TestActivityWordComesFromTheWorkPath(t *testing.T) {
	for _, level := range []sm.Level{sm.LevelStory, sm.LevelTask} {
		e := one(t, level, "in_progress", sm.Cause{})
		if e.Code != "in_progress" || e.Kind != doing || e.Text != "{activity}" {
			t.Errorf("%s in progress = %s %s %q, want doing in_progress {activity}", level, e.Kind, e.Code, e.Text)
		}
	}
	if sm.SoftwarePathActivity != "Building" {
		t.Errorf("the software path's word is %q", sm.SoftwarePathActivity)
	}
	for _, e := range sm.Table() {
		if strings.Contains(e.Code, "building") || strings.Contains(e.Text, "Building") {
			t.Errorf("%s %s says building: %q", e.Level, e.Code, e.Text)
		}
		// The owner's own state name is the one text that says built.
		if strings.Contains(e.Text, "Built") && e.Code != "built_awaiting_proof" {
			t.Errorf("%s %s says built: %q", e.Level, e.Code, e.Text)
		}
	}
}
