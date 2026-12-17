package alerts

import (
	"regexp"
	"testing"
)

type capMergeCase struct {
	code  *Code
	name  string
	args  []string
	title string
	body  string
}

const (
	oldPlacementLead = "Placement declined loading m1 on n1 (missing_model policy \"refuse\")."
	oldPlacementEnd  = " The task fails from here; raise the node's memory or disk, set the model size in compute_placement, or switch missing_model to auto_load to let admission load it anyway."
	oldMergeLead     = "Task \"Write it\" is finished but not merged. "
	oldUnlandedEnd   = " Review them under unlanded work in Housekeeping, or with `datawatch autonomous unlanded-work`."
	oldHostLoadLead  = "Load average 7.00 is above 6.00 (1.5 x cores) for 11 minute(s). Mode: alert."
	oldFinishedLead  = "2 Automaton(s) have finished work that is not on the default branch:\n- a x\n"
)

func capMergeCases() []capMergeCase {
	return []capMergeCase{
		{CodeAutomatonSessionLeaseBackendChanged, "automaton_session_lease_backend_changed", []string{"t1", "s1", "claude-code", "opencode"},
			"Resumed session leased from a different backend",
			"Automaton task t1: session s1 was leased on backend claude-code but runs backend opencode. The lease now follows the backend the session runs."},
		{CodeAutomatonTaskMemoryCeiling, "automaton_task_memory_ceiling", []string{"t9", "node", "900", "512"},
			"Task stopped: memory ceiling exceeded",
			"Task t9 was stopped because node used 900 MB, over the 512 MB ceiling."},
		{CodeAutomatonModelNotServedRefused, "automaton_model_not_served_refused", []string{"p1", "u1", "no node serves it"},
			"Automaton model not served by any node",
			"Automaton: p1\nPinned: u1\nno node serves it\nThe pin was refused and nothing changed."},
		{CodeAutomatonModelNotServedApplied, "automaton_model_not_served_applied", []string{"p1", "u1", "no node serves it"},
			"Automaton model not served by any node",
			"Automaton: p1\nPinned: u1\nno node serves it\nThe pin was applied anyway because model routing is set to warn."},
		{CodeNodeModelLoadFailed, "node_model_load_failed", []string{"m1", "n1", "out of memory"},
			"Model m1 failed to load on node n1",
			"Node n1 could not make m1 resident: out of memory. The task moves to another node of this LLM entry, or fails when no other node is left."},
		{CodeComputeNodeModelUnresponsive, "compute_node_model_unresponsive", []string{"n1", "m1", "3"},
			"Compute node model unresponsive",
			"Compute node n1, model m1: 3 consecutive unresponsive failures."},
		{CodeTaskPlacementDeferred, "task_placement_deferred", []string{"m1", "n1", "refuse"},
			"Task deferred: model m1 was not loaded on node n1", oldPlacementLead + oldPlacementEnd},
		{CodeTaskPlacementDeferredPlanner, "task_placement_deferred_planner", []string{"m1", "n1", "refuse", "a | b"},
			"Task deferred: model m1 was not loaded on node n1", oldPlacementLead + " Planner: a | b" + oldPlacementEnd},
		{CodeTaskPlacementDeferredQuestion, "task_placement_deferred_question", []string{"m1", "n1", "refuse", "q-1"},
			"Task deferred: model m1 was not loaded on node n1", oldPlacementLead + oldPlacementEnd + " The operator's question is q-1."},
		{CodeTaskPlacementDeferredPlannerQuestion, "task_placement_deferred_planner_question", []string{"m1", "n1", "refuse", "a | b", "q-1"},
			"Task deferred: model m1 was not loaded on node n1", oldPlacementLead + " Planner: a | b" + oldPlacementEnd + " The operator's question is q-1."},
		{CodeAutomatonMergeBlockedFailed, "automaton_merge_blocked_failed", []string{"Write it", "conflict in a.go"},
			"Automaton merge blocked", oldMergeLead + "conflict in a.go. Fix the cause named above; the merge is retried automatically."},
		{CodeAutomatonMergeBlockedDirtyWorktree, "automaton_merge_blocked_dirty_worktree", []string{"Write it", "/w", "a.go, b.go"},
			"Automaton merge blocked",
			oldMergeLead + "The Automaton worktree /w has uncommitted edits to a.go, b.go, so finished task branches cannot be merged into it. Commit or discard those edits in the worktree, then the merge is retried automatically."},
		{CodeAutomatonAdvancedOnMergedMember, "automaton_advanced_on_merged_member", []string{"Ship", "alpha", "automaton/x", "main", "abc1234", "a1"},
			"Automaton advanced on a merged member",
			"Automaton \"Ship\" moved on past member \"alpha\": its branch automaton/x is already merged on main (proving commit abc1234), so the cancelled member counts as completed. Read the decisions with: autonomous merged-members a1."},
		{CodeTaskMergeStalled, "task_merge_stalled", []string{"write it", "Plan", "31m0s", "30", "Retry merged 1 task(s)"},
			"Task merge stalled: write it",
			"Automaton \"Plan\": the merge of task \"write it\" into its Automaton branch has been pending 31m0s, past the 30-minute stalled-merge threshold. Retry merged 1 task(s)."},
		{CodeHostLoadHigh, "host_load_high", []string{"7.00", "6.00", "1.5", "11", "alert"},
			"Host load high: Automata may be slowed", oldHostLoadLead + " No process groups could be read."},
		{CodeHostLoadHighGroups, "host_load_high_groups", []string{"7.00", "6.00", "1.5", "11", "alert", "\n- group 10 (2 process(es), go): not in any Automaton worktree or scratch folder"},
			"Host load high: Automata may be slowed", oldHostLoadLead + "\n- group 10 (2 process(es), go): not in any Automaton worktree or scratch folder"},
		{CodeAutomatonLandingMigrationPending, "automaton_landing_migration_pending", []string{"4"},
			"Archived Automata with unlanded branches",
			"The landing migration marked 4 archived Automata pending: their branch is not on the default branch. Merge each branch, or record keep or drop for its landing."},
		{CodeBackendBackoffRestored, "backend_backoff_restored", []string{"opencode", "15:04 Dec 1"},
			"Back-off restored after restart",
			"Backend opencode is still backed off until 15:04 Dec 1. Automaton work for it waits for the flag to clear; sessions already running on it were not touched."},
		{CodeAutomatonPushSecretFindingsShadow, "automaton_push_secret_findings_shadow", []string{"p1", "2", "2 secret finding(s): aws_key"},
			"Automaton p1: 2 pre-push secret finding(s) (shadow mode)", "2 secret finding(s): aws_key"},
		{CodeAutomatonNotPushed, "automaton_not_pushed", []string{"p1", "authentication failed for origin"},
			"Automaton p1 not pushed", "authentication failed for origin"},
		{CodeUnlandedBranchesOverThreshold, "unlanded_branches_over_threshold", []string{"5", "3"},
			"Pending Automaton branches above threshold", "5 pending Automaton branches wait for cleanup (threshold 3)." + oldUnlandedEnd},
		{CodeUnlandedBranchesOverThresholdOldest, "unlanded_branches_over_threshold_oldest", []string{"5", "3", "automaton/e (Work e)", "5d 0h"},
			"Pending Automaton branches above threshold",
			"5 pending Automaton branches wait for cleanup (threshold 3). The oldest is automaton/e (Work e), last commit 5d 0h ago." + oldUnlandedEnd},
		{CodeUnlandedBranchOverThreshold, "unlanded_branch_over_threshold", []string{"1", "3"},
			"Pending Automaton branches above threshold", "1 pending Automaton branch wait for cleanup (threshold 3)." + oldUnlandedEnd},
		{CodeUnlandedBranchOverThresholdOldest, "unlanded_branch_over_threshold_oldest", []string{"1", "3", "automaton/e", "5d 0h"},
			"Pending Automaton branches above threshold",
			"1 pending Automaton branch wait for cleanup (threshold 3). The oldest is automaton/e, last commit 5d 0h ago." + oldUnlandedEnd},
		{CodeFinishedWorkWaiting, "finished_work_waiting", []string{"2", "- a x\n"},
			"Finished work waiting to land: 2", oldFinishedLead},
		{CodeFinishedWorkWaitingMore, "finished_work_waiting_more", []string{"2", "- a x\n", "3"},
			"Finished work waiting to land: 2", oldFinishedLead + "... and 3 more (datawatch autonomous finished-work lists them all)\n"},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCapacityMergeCodesRenderTheOldTitleAndBody(t *testing.T) {
	for _, tc := range capMergeCases() {
		if tc.code.Name() != tc.name {
			t.Errorf("code name = %q, want %q", tc.code.Name(), tc.name)
		}
		title, body, ok := Render(tc.name, tc.args)
		if !ok || title != tc.title || body != tc.body {
			t.Errorf("%s: Render = %q, %q (ok %v), want %q, %q", tc.name, title, body, ok, tc.title, tc.body)
		}
		nt, nb := tc.code.Notice(LevelWarn, tc.args...).Text()
		if nt != tc.title || nb != tc.body {
			t.Errorf("%s: Notice Text = %q, %q", tc.name, nt, nb)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCapacityMergeCodesRefuseOneArgTooFew(t *testing.T) {
	for _, tc := range capMergeCases() {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Notice with %d args did not panic", tc.name, len(tc.args)-1)
				}
			}()
			tc.code.Notice(LevelWarn, tc.args[:len(tc.args)-1]...)
		}()
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCapacityMergeCodesArePromptExactlyWhereTheOldTitleMatched(t *testing.T) {
	old := regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)
	for _, tc := range capMergeCases() {
		want := old.MatchString(tc.title)
		if tc.code.IsPrompt() != want {
			t.Errorf("%s: IsPrompt = %v, the old title %q matches the pattern: %v", tc.name, tc.code.IsPrompt(), tc.title, want)
		}
	}
}
