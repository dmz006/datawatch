package alerts

import (
	"regexp"
	"testing"
)

type oldAlert struct {
	code  *Code
	args  []string
	title string
	body  string
}

func oldAutomationLifecycleAlerts() []oldAlert {
	const wakeTail = " wake(s) wait. datawatch keeps trying, into the designated supervisor session only, while the wake is on. Waiting wakes are saved and kept across a daemon restart (a save that fails is logged), the oldest are dropped beyond 200, and nothing is tried while the wake is turned off. First: "
	const diskTail = ". Free space on that disk; the alert never removes anything — the Automaton cleanup paths (worktrees, session temp files) are the ones that remove."
	return []oldAlert{
		{CodeAutomationBudgetPaused, []string{"Nightly", "au1", "budget day ceiling reached", "2026-12-17T10:00:00Z"},
			"Automation paused: budget reached", `Automation "Nightly" (au1) is paused: budget day ceiling reached. It resumes by itself at 2026-12-17T10:00:00Z.`},
		{CodeAutomationBudgetResumed, []string{"Nightly", "au1", "day"},
			"Automation resumed: budget available", `Automation "Nightly" (au1) resumed by itself: the budget window reset and the day ceiling no longer stops it.`},
		{CodeAutomationCompleted, []string{"Nightly", "Build"},
			"Automation completed", `Automation "Nightly" completed: Build finished with no on_complete edge`},
		{CodeAutomationBlocked, []string{"Nightly", "au1", "member m2 failed"},
			"Automation blocked", `Automation "Nightly" (au1): member m2 failed`},
		{CodeAutomationBlockedTask, []string{"Nightly", "au1", "member m2 failed", "Failed task: Build (id t1)\nTask error: boom"},
			"Automation blocked", "Automation \"Nightly\" (au1): member m2 failed\n\nFailed task: Build (id t1)\nTask error: boom"},
		{CodeAutomationIdle, []string{"Nightly", "au1", "42"},
			"Automation Nightly idle", "Automation Nightly (au1) has been idle for 42 minutes with no member running."},
		{CodeAutomationWaitingForYou, []string{"Nightly", "au1", "m1", "q-9", "Pick a colour?"},
			"Automation waiting for you", "Automation \"Nightly\" (au1): member m1 is waiting for your answer to question q-9: Pick a colour?\nOnly this branch waits; the Automation is not blocked and its other branches keep running."},
		{CodeAutomatonCleanupDiskUnnamed, nil,
			"Disk almost full (Automaton cleanup)", "Automaton cleanup: a disk the Automaton worktrees and the daemon's temp folder live on is at or above its low-space threshold; free space there. The alert never removes anything — the cleanup paths do."},
		{CodeAutomatonCleanupDiskFull, []string{"the disk holding the Automaton worktree base /w is at 91% (threshold 85%)"},
			"Disk almost full (Automaton cleanup)", "Automaton cleanup: the disk holding the Automaton worktree base /w is at 91% (threshold 85%)" + diskTail},
		{CodeAutomatonCleanupDiskFullFolders, []string{"the disk holding the daemon's temp folder /t is at 96%", " /t/a — about 1.0 GiB — no running process holds it;"},
			"Disk almost full (Automaton cleanup)", "Automaton cleanup: the disk holding the daemon's temp folder /t is at 96%" + diskTail + " The biggest folders inside the temp folder right now: /t/a — about 1.0 GiB — no running process holds it;"},
		{CodeLifecycleOneshotUnsaved, []string{"sub1", "claude-1"},
			"Subscription delivery not typed yet", "subscription=sub1 session=claude-1. The message could not be saved, so nothing was typed. datawatch holds it in memory and tries again; a daemon restart before a save works would lose it."},
		{CodeLifecycleOneshotWaiting, []string{"sub1", "claude-1", "the session is busy"},
			"Subscription delivery not typed yet", "subscription=sub1 session=claude-1 reason=the session is busy. Nothing was typed. datawatch keeps the message and tries again until it can type it into this session. Delete the subscription to cancel it."},
		{CodeLifecycleOneshotReview, []string{"sub1", "claude-1", "daemon stopped"},
			"Subscription delivery: review needed", "review needed: subscription=sub1 session=claude-1 reason=daemon stopped. datawatch cannot tell that the session got this one-time message and does not send it again. Check the session; delete the subscription when done."},
		{CodeLifecycleSessionUnsure, []string{"sub1", "claude-1"},
			"Subscription delivery: review needed", "review needed: subscription=sub1 session=claude-1. The send failed after keys were sent, so datawatch does not send it again. Check the session."},
		{CodeLifecycleSendPaused, []string{"sub1", "webhook", "interrupted"},
			"Subscription paused: send outcome unknown", "subscription=sub1 sink=webhook reason=interrupted. datawatch stopped while it was making this one-time call and cannot tell that it arrived, so it does not make it again. Check the receiver; delete the subscription when done."},
		{CodeLifecyclePeerForwardFailed, []string{"sub1", "peer-a", "3", "connection refused"},
			"Lifecycle peer forward failed", "Subscription sub1: forwarding to peer peer-a was dropped after 3 attempt(s): connection refused"},
		{CodeLifecycleWebhookFailed, []string{"sub1", "hooks.example.net", "4", "status 500"},
			"Lifecycle webhook delivery failed", "Subscription sub1: delivery to hooks.example.net was dropped after 4 attempt(s): status 500"},
		{CodeLifecyclePeerEventRefused, []string{"peer-a", "status 403"},
			"Lifecycle peer subscription failed", "Reading events from peer peer-a was refused: status 403"},
		{CodeLifecyclePeerEventUnauthorized, []string{"peer-a", "status 401"},
			"Lifecycle peer subscription failed", "Peer peer-a no longer accepts this daemon's token or grant; the subscription stopped: status 401"},
		{CodeLifecyclePeerEventRetrying, []string{"peer-a", "5", "timeout"},
			"Lifecycle peer subscription failed", "Reading events from peer peer-a failed 5 times in a row; it keeps retrying: timeout"},
		{CodeSupervisorWakeReviewNeeded, []string{"claude-1", "[task t1] finished"},
			"Supervisor wake: review needed", "review needed: session=claude-1: [task t1] finished. datawatch cannot tell that the session got this wake and will not type it again."},
		{CodeSupervisorWakeWaitingNoSession, []string{"2", "[task t1] finished"},
			"Supervisor wake not delivered yet", "no supervisor session can take input now. Nothing was typed; 2" + wakeTail + "[task t1] finished. See datawatch supervisor-loop wake."},
		{CodeSupervisorWakeWaitingCannotSave, []string{"2", "[task t1] finished"},
			"Supervisor wake not delivered yet", "datawatch cannot save its work under way. Nothing was typed; 2" + wakeTail + "[task t1] finished. See datawatch supervisor-loop wake."},
		{CodeSupervisorWakeWaitingSessionPrompt, []string{"claude-1", "2", "[task t1] finished"},
			"Supervisor wake not delivered yet", "session claude-1 shows a prompt or its screen cannot be read. Nothing was typed; 2" + wakeTail + "[task t1] finished. See datawatch supervisor-loop wake."},
		{CodeSupervisorWakeWaitingSessionFinished, []string{"claude-1", "2", "[task t1] finished"},
			"Supervisor wake not delivered yet", "session claude-1 has said it is finished. Nothing was typed; 2" + wakeTail + "[task t1] finished. See datawatch supervisor-loop wake."},
		{CodeSupervisorWakeMemorySetAside, []string{"bad key", "/data/wake.memory.aside"},
			"Supervisor wake: saved wakes could not be read", "the saved wake memory could not be loaded: bad key. The file is kept unchanged as /data/wake.memory.aside. Its waiting wakes are not typed, and a wake typed before can be typed once more. New wakes are saved again."},
		{CodeSupervisorWakeMemoryLeftInPlace, []string{"bad key", "permission denied"},
			"Supervisor wake: saved wakes could not be read", "the saved wake memory could not be loaded: bad key. It could not be set aside (permission denied), so it is left unchanged and wakes are not saved: a restart will lose them."},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAutomationLifecycleCodesRenderTheOldText(t *testing.T) {
	old := oldAutomationLifecycleAlerts()
	if len(old) != 27 {
		t.Fatalf("the old-text table holds %d codes, want 27", len(old))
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
func TestAutomationLifecycleNoticeRefusesOneArgTooFew(t *testing.T) {
	for _, o := range oldAutomationLifecycleAlerts() {
		if len(o.args) == 0 {
			mustPanic(t, o.code.Name()+" with one arg over", func() { o.code.Notice(LevelInfo, "x") })
			continue
		}
		short := o.args[:len(o.args)-1]
		mustPanic(t, o.code.Name()+" with one arg too few", func() { o.code.Notice(LevelInfo, short...) })
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAutomationLifecyclePromptFlagFollowsTheOldTitlePattern(t *testing.T) {
	pattern := regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)
	for _, o := range oldAutomationLifecycleAlerts() {
		if want := pattern.MatchString(o.title); o.code.IsPrompt() != want {
			t.Errorf("%s: IsPrompt = %v, the old title %q matched the pattern: %v", o.code.Name(), o.code.IsPrompt(), o.title, want)
		}
	}
	if !CodeAutomationWaitingForYou.IsPrompt() {
		t.Error("automation_waiting_for_you must be a prompt: the web app reads its question id from it")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAutomationWaitingForYouIsAContractWithTheWebApp(t *testing.T) {
	want := []string{"automation_name", "automation_id", "member", "question_id", "note"}
	got := CodeAutomationWaitingForYou.ArgNames()
	if CodeAutomationWaitingForYou.Name() != "automation_waiting_for_you" || len(got) != len(want) {
		t.Fatalf("code %q args %v, want automation_waiting_for_you %v", CodeAutomationWaitingForYou.Name(), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("arg %d is %q, the web app reads %q", i, got[i], want[i])
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAutomationLifecycleCodeNamesAreStable(t *testing.T) {
	want := []string{
		"automation_blocked", "automation_blocked_task", "automation_budget_paused", "automation_budget_resumed", "automation_completed", "automation_idle",
		"automation_waiting_for_you", "automaton_cleanup_disk_full", "automaton_cleanup_disk_full_folders", "automaton_cleanup_disk_unnamed",
		"lifecycle_oneshot_review", "lifecycle_oneshot_unsaved", "lifecycle_oneshot_waiting", "lifecycle_peer_event_refused",
		"lifecycle_peer_event_retrying", "lifecycle_peer_event_unauthorized", "lifecycle_peer_forward_failed", "lifecycle_send_paused",
		"lifecycle_session_unsure", "lifecycle_webhook_failed", "supervisor_wake_memory_left_in_place", "supervisor_wake_memory_set_aside",
		"supervisor_wake_review_needed", "supervisor_wake_waiting_cannot_save", "supervisor_wake_waiting_no_session",
		"supervisor_wake_waiting_session_finished", "supervisor_wake_waiting_session_prompt",
	}
	registered := map[string]bool{}
	for _, c := range Registered() {
		registered[c.Name()] = true
	}
	for _, name := range want {
		if !registered[name] {
			t.Errorf("code %q is not registered", name)
		}
	}
	for _, o := range oldAutomationLifecycleAlerts() {
		found := false
		for _, name := range want {
			found = found || name == o.code.Name()
		}
		if !found {
			t.Errorf("code %q is not on the list of this set", o.code.Name())
		}
	}
}
