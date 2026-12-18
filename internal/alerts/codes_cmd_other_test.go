package alerts

import (
	"regexp"
	"testing"
)

type oldCmdOtherAlert struct {
	code  *Code
	args  []string
	title string
	body  string
}

func oldCmdOtherAlerts() []oldCmdOtherAlert {
	const (
		judgeTail   = "backends tried so far: claude-code, "
		attempts    = "backend claude-code, started 2026-12-17T10:00:00Z: timed out after 10m0s of running (limit 10m0s); backend ollama, started 2026-12-17T10:10:00Z: no capacity slot within the wait, the judge did not run"
		restartHead = "The daemon stopped while schedule s1 was being typed. The command may or may not have arrived, so it is not typed again. "
		offHead     = "Delivery requests are off"
	)
	return []oldCmdOtherAlert{
		{CodeJudgeTimedOutRetry, []string{"au1", "claude-code", "10m0s", "10m0s", "claude-code", "10m0s", "ollama"},
			"judge timed out for Automaton au1",
			"judge for Automaton au1 timed out on backend claude-code after 10m0s of running (limit 10m0s); " + judgeTail + "10m0s in total; retrying on backend ollama, the next one in the judge policy"},
		{CodeJudgeTimedOutRetryWaited, []string{"au1", "claude-code", "10m0s", "10m0s", "2m0s", "claude-code", "12m0s", "ollama"},
			"judge timed out for Automaton au1",
			"judge for Automaton au1 timed out on backend claude-code after 10m0s of running (limit 10m0s, waited 2m0s for a capacity slot); " + judgeTail + "12m0s in total; retrying on backend ollama, the next one in the judge policy"},
		{CodeJudgeTimedOutReview, []string{"au1", "claude-code", "10m0s", "10m0s", "claude-code", "10m0s"},
			"judge timed out for Automaton au1",
			"judge for Automaton au1 timed out on backend claude-code after 10m0s of running (limit 10m0s); " + judgeTail + "10m0s in total; no backend is left in the judge policy, so the Automaton needs review"},
		{CodeJudgeTimedOutReviewWaited, []string{"au1", "claude-code", "10m0s", "10m0s", "2m0s", "claude-code", "12m0s"},
			"judge timed out for Automaton au1",
			"judge for Automaton au1 timed out on backend claude-code after 10m0s of running (limit 10m0s, waited 2m0s for a capacity slot); " + judgeTail + "12m0s in total; no backend is left in the judge policy, so the Automaton needs review"},
		{CodeJudgeHeldUnfinished, []string{"au1", "claude-code, ollama", "20m0s", attempts},
			"Automaton au1 needs review: the judge did not finish on any backend tried: timed out or no capacity slot",
			"Automaton au1 needs review: the judge did not finish on any backend tried: timed out or no capacity slot (claude-code, ollama), 20m0s in total. Nothing was approved or passed. Attempts: " + attempts},
		{CodeJudgeHeldTimedOut, []string{"au1", "claude-code", "10m0s", "backend claude-code, started 2026-12-17T10:00:00Z: timed out after 10m0s of running (limit 10m0s)"},
			"Automaton au1 needs review: the judge timed out on every backend tried",
			"Automaton au1 needs review: the judge timed out on every backend tried (claude-code), 10m0s in total. Nothing was approved or passed. Attempts: backend claude-code, started 2026-12-17T10:00:00Z: timed out after 10m0s of running (limit 10m0s)"},
		{CodeVerifierSessionIdle, []string{"prd1", "s-1", "claude-code", "opus", "worker session went idle (session=s-1, backend=claude-code, model=opus, idle 10m0s > limit 5m0s)"},
			"Verifier session idle without completion",
			"prd=prd1 session=s-1 backend=claude-code model=opus: worker session went idle (session=s-1, backend=claude-code, model=opus, idle 10m0s > limit 5m0s)"},
		{CodeScheduleCommandsNotRun, []string{"3", "a: x\nb: y"},
			"3 scheduled commands did not run",
			"datawatch ended these schedules without delivering them. Check the sessions, and create again any still wanted.\na: x\nb: y"},
		{CodeScheduleCommandNotRun, []string{"nightly", "s1", "claude-1", "failed", "its session ended (complete)"},
			"Scheduled command did not run: nightly",
			"Schedule s1 (session claude-1) is now failed: its session ended (complete). Check the session, and create it again if it is still wanted."},
		{CodeScheduleCommandNotRunNamed, []string{"nightly", "s1", "builder", "failed", "its session ended (complete)"},
			"Scheduled command did not run: nightly",
			"Schedule s1 (session named builder) is now failed: its session ended (complete). Check the session, and create it again if it is still wanted."},
		{CodeScheduleTaskPaused, []string{"nightly", "s1", "claude-1", "screen not readable"},
			"Task paused, not shown to have arrived: nightly",
			"Schedule s1 (session claude-1): screen not readable. The session cannot read complete. Check it: if the task is not there, send it yourself (datawatch closes this entry once the task shows on screen) or cancel the schedule; if the work is done, set the session state."},
		{CodeScheduleTaskPausedNamed, []string{"nightly", "s1", "builder", "screen not readable"},
			"Task paused, not shown to have arrived: nightly",
			"Schedule s1 (session named builder): screen not readable. The session cannot read complete. Check it: if the task is not there, send it yourself (datawatch closes this entry once the task shows on screen) or cancel the schedule; if the work is done, set the session state."},
		{CodeScheduleMessageWaiting, []string{"nightly", "s1", "claude-1", "input box not empty"},
			"Message waiting for the input box: nightly",
			"Schedule s1 (session claude-1) has not been typed: input box not empty. datawatch types it once the input box is known to be empty; a recurring schedule is typed once, not once for each fire it missed. Where datawatch cannot tell for this agent it keeps waiting: send the text yourself and cancel the schedule."},
		{CodeScheduleMessageWaitingNamed, []string{"nightly", "s1", "builder", "input box not empty"},
			"Message waiting for the input box: nightly",
			"Schedule s1 (session named builder) has not been typed: input box not empty. datawatch types it once the input box is known to be empty; a recurring schedule is typed once, not once for each fire it missed. Where datawatch cannot tell for this agent it keeps waiting: send the text yourself and cancel the schedule."},
		{CodeScheduleSendFailed, []string{"nightly", "s1", "2", "exit status 1", "2026-12-18 09:30"},
			"Scheduled command send failed: nightly",
			"Sending schedule s1 failed (2 in a row): exit status 1. It stays scheduled; next fire 2026-12-18 09:30."},
		{CodeScheduleCutOffFailed, []string{"nightly", "s1"},
			"Scheduled command cut off by a restart: nightly",
			restartHead + "It is now failed. Check the session, and create it again if the command did not arrive."},
		{CodeScheduleCutOffPending, []string{"nightly", "s1"},
			"Scheduled command cut off by a restart: nightly",
			restartHead + "It stays scheduled for its next fire. Check the session if this fire mattered."},
		{CodeScheduleCutOffDone, []string{"nightly", "s1"},
			"Scheduled command cut off by a restart: nightly",
			restartHead + "It has no further fire. Check the session if this fire mattered."},
		{CodeScheduleWaitingForSession, []string{"nightly", "s1", "builder"},
			"Schedule is waiting for a session: nightly",
			`Schedule s1 sends a command to the session named "builder", and no live session has that name. It stays scheduled and goes to the next live session with that name: a recurring schedule skips the fires it misses, any other is sent once that session can take it. Cancel the schedule if it is no longer wanted.`},
		{CodeScheduleSpawnGaveUpWaiting, []string{"nightly", "s1", "gave up waiting for capacity after 12 hours"},
			"Scheduled spawn gave up waiting for capacity: nightly",
			"Schedule s1 is a one-time schedule and was refused for capacity until its wait limit ran out (gave up waiting for capacity after 12 hours). It is now failed. Re-create it to run it again, or raise schedule.one_time_max_wait_hours."},
		{CodeScheduleSpawnGaveUp, []string{"nightly", "s1", "5", "tmux exploded"},
			"Scheduled spawn gave up: nightly",
			"Schedule s1 could not start its session 5 times in a row (tmux exploded). The re-arm policy gave up, so it stays failed until you re-create or re-enable it."},
		{CodeScheduleSpawnWaiting, []string{"nightly", "s1", "3", "max sessions (20) reached", "09:30:15"},
			"Scheduled spawn is waiting for capacity: nightly",
			"Schedule s1 has been refused 3 times in a row (max sessions (20) reached). It stays scheduled and retries with backoff; next try 09:30:15."},
		{CodeScheduleSpawnFailed, []string{"nightly", "s1", "2", "tmux exploded"},
			"Scheduled spawn failed: nightly",
			"Schedule s1 could not start its session (2 in a row): tmux exploded — it will retry."},
		{CodeScheduleSpawnFailedRearmed, []string{"nightly", "s1", "2", "tmux exploded", "2026-12-18 09:30"},
			"Scheduled spawn failed: nightly",
			"Schedule s1 could not start its session (2 in a row): tmux exploded — it will retry at 2026-12-18 09:30."},
		{CodeAutomataWaitingForCapacity, []string{"task-long", "au1", "45m0s", "no free slot"},
			"Automata waiting for capacity",
			"Task task-long (Automaton au1) has waited 45m0s: no free slot"},
		{CodeCapacityOperatorOverLimit, []string{"start-1", "llm:claude-code is 1 over its limit of 1; node:a is 2 over its limit of 4"},
			"Operator session started over a capacity limit",
			"Session start-1 was admitted as an operator start: llm:claude-code is 1 over its limit of 1; node:a is 2 over its limit of 4. Autonomous work waits until the pool is back under its limit."},
		{CodeCapacityOperatorOverSessionCap, []string{"2", "20", "3"},
			"Operator session started above the session cap",
			"An operator session started 2 above session.max_sessions (20), using the operator allowance of 3 slots (autonomous.capacity_operator_reserve_host). Autonomous work does not use it and waits."},
		{CodeCapacityPoolOverLimitAfterRestart, []string{"llm:pi-prompt", "8", "3"},
			"Pool over its limit after the restart",
			"llm:pi-prompt holds 8 sessions against a limit of 3 after the restart re-adopted running work. The sessions keep running; new work waits until the pool is back under its limit."},
		{CodeCapacitySlotFreed, []string{"llm:claude-code", "Task t1 (au1)", "the session ended"},
			"Capacity slot freed",
			"Freed a llm:claude-code slot held by Task t1 (au1): the session ended"},
		{CodeCapacitySlotFreedPiPrompt, []string{"Task t1 (au1)", "the session ended"},
			"Capacity slot freed",
			"Freed a pi-prompt worker (llm:pi-prompt) slot held by Task t1 (au1): the session ended"},
		{CodeRulesChangedForManySessions, []string{"51"},
			"Rules changed for many sessions",
			"51 sessions still wait for a rules request."},
		{CodeDeliveryRequestStoreRepaired, []string{"datawatch repaired the delivery request store. Every file as it was is kept in /d/requests.repaired. Nothing was marked done by the repair. Older work queue items are as their files were."},
			"Delivery request store repaired",
			"datawatch repaired the delivery request store. Every file as it was is kept in /d/requests.repaired. Nothing was marked done by the repair. Older work queue items are as their files were."},
		{CodeDeliveryRequestsOff, []string{"/d/requests", "bad manifest"},
			offHead,
			"The delivery request store in /d/requests cannot be used or repaired safely. Nothing in it was changed. Delivery requests are off, and so is the work queue if it had moved there. Everything else runs. Reason: bad manifest"},
		{CodeDeliveryRequestsOffKey, []string{"no key"},
			offHead,
			"datawatch cannot use the delivery store key. Delivery requests are off, and so is the delivery check, whose records that key seals. Done-when lists are unavailable, and so is the work queue if it had moved into queue.d. Nothing under queue.d or delivery was changed. Everything else runs. Reason: no key"},
		{CodeRateLimitFallbackNotStarted, []string{"ab12", "backup", "backend refused"},
			"Rate-limit fallback not started",
			`session ab12 was not moved to profile "backup": backend refused`},
		{CodeSupervisorLoopReviewNeeded, []string{"wake", "the step was cut off by a restart"},
			"Supervisor loop: review needed",
			"wake: the step was cut off by a restart"},
		{CodeSupervisorSpawnFailed, []string{"proj", "schedule sp1 failed"},
			"Supervisor spawn failed",
			"project proj: schedule sp1 failed"},
		{CodeSupervisorSpawnFailedNoDetail, []string{"proj"},
			"Supervisor spawn failed",
			"project proj: a supervisor spawn schedule went to the failed state"},
		{CodePipelineShipped, []string{"demo", "demo v1 shipped to production"},
			"shipped demo",
			"demo v1 shipped to production"},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdOtherCodesRenderTheOldText(t *testing.T) {
	old := oldCmdOtherAlerts()
	if len(old) != 39 {
		t.Fatalf("the old-text table holds %d codes, want 39", len(old))
	}
	for _, o := range old {
		title, body, ok := Render(o.code.Name(), o.args)
		if !ok || title != o.title || body != o.body {
			t.Errorf("%s: Render = %q, %q, %v; the old alert was %q, %q", o.code.Name(), title, body, ok, o.title, o.body)
		}
		nt, nb := o.code.Notice(LevelWarn, o.args...).Text()
		if nt != o.title || nb != o.body {
			t.Errorf("%s: Notice.Text = %q, %q", o.code.Name(), nt, nb)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdOtherNoticeRefusesOneArgTooFew(t *testing.T) {
	for _, o := range oldCmdOtherAlerts() {
		short := o.args[:len(o.args)-1]
		mustPanic(t, o.code.Name()+" with one arg too few", func() { o.code.Notice(LevelInfo, short...) })
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdOtherPromptFlagFollowsTheOldTitlePattern(t *testing.T) {
	pattern := regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)
	prompts := 0
	for _, o := range oldCmdOtherAlerts() {
		want := pattern.MatchString(o.title)
		if o.code.IsPrompt() != want {
			t.Errorf("%s: IsPrompt = %v, the old title %q matched the pattern: %v", o.code.Name(), o.code.IsPrompt(), o.title, want)
		}
		if want {
			prompts++
		}
	}
	if prompts != 6 {
		t.Errorf("%d codes match the pattern, want 6 (schedule message waiting x2, waiting for a session, spawn gave up waiting, spawn waiting, Automata waiting for capacity)", prompts)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdOtherCodeNamesAreStable(t *testing.T) {
	registered := map[string]bool{}
	for _, c := range Registered() {
		registered[c.Name()] = true
	}
	for _, o := range oldCmdOtherAlerts() {
		if !registered[o.code.Name()] {
			t.Errorf("code %q is not registered", o.code.Name())
		}
	}
	want := []string{
		"automata_waiting_for_capacity", "capacity_operator_over_limit", "capacity_operator_over_session_cap",
		"capacity_pool_over_limit_after_restart", "capacity_slot_freed", "capacity_slot_freed_pi_prompt",
		"delivery_request_store_repaired", "delivery_requests_off", "delivery_requests_off_key", "judge_held_timed_out",
		"judge_held_unfinished", "judge_timed_out_retry", "judge_timed_out_retry_waited", "judge_timed_out_review",
		"judge_timed_out_review_waited", "pipeline_shipped", "rate_limit_fallback_not_started", "rules_changed_for_many_sessions",
		"schedule_command_not_run", "schedule_command_not_run_named", "schedule_commands_not_run", "schedule_cut_off_done",
		"schedule_cut_off_failed", "schedule_cut_off_pending", "schedule_message_waiting", "schedule_message_waiting_named",
		"schedule_send_failed", "schedule_spawn_failed", "schedule_spawn_failed_rearmed", "schedule_spawn_gave_up",
		"schedule_spawn_gave_up_waiting", "schedule_spawn_waiting", "schedule_task_paused", "schedule_task_paused_named",
		"schedule_waiting_for_session", "supervisor_loop_review_needed", "supervisor_spawn_failed",
		"supervisor_spawn_failed_no_detail", "verifier_session_idle",
	}
	if len(want) != 39 {
		t.Fatalf("the name list holds %d names, want 39", len(want))
	}
	for _, name := range want {
		if !registered[name] {
			t.Errorf("code %q is not registered", name)
		}
	}
}
