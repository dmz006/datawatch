package alerts

const (
	safeguardBodyTail = "\nTarget: %1$s\nReason: %2$s\nCaller: actor %3$s, address %4$s, user agent %5$s, %6$s\nIt did not come from the web app and not from a session credential. If this was not you, look at the audit log entry for this action."
)

var (
	CodeOperatorQuestionRaised = NewCode("operator_question_raised",
		"Operator question raised (high priority): %1$s", "%2$s",
		"question_id", "text")
	CodeOperatorQuestionRaisedOptions = NewCode("operator_question_raised_options",
		"Operator question raised (high priority): %1$s", "%2$s  Options: %3$s",
		"question_id", "text", "options")
	CodeOperatorQuestionRaisedLabelled = NewCode("operator_question_raised_labelled",
		"Operator question raised (high priority): %1$s — %2$s", "%3$s",
		"question_id", "label", "text")
	CodeOperatorQuestionRaisedLabelledOptions = NewCode("operator_question_raised_labelled_options",
		"Operator question raised (high priority): %1$s — %2$s", "%3$s  Options: %4$s",
		"question_id", "label", "text", "options")

	CodeBurnGuardStep = NewCode("burn_guard_step",
		"Burn guard: %1$s %2$s", "%3$s",
		"direction", "rung", "alert_text")
	CodeBurnGuardStepSessions = NewCode("burn_guard_step_sessions",
		"Burn guard: %1$s %2$s", "%3$s %4$s running session(s) were left alone.",
		"direction", "rung", "alert_text", "running")
	CodeBurnGuardStepEntry = NewCode("burn_guard_step_entry",
		"Burn guard: %1$s %2$s (%3$s)", "%4$s",
		"direction", "rung", "entry", "alert_text")
	CodeBurnGuardStepEntrySessions = NewCode("burn_guard_step_entry_sessions",
		"Burn guard: %1$s %2$s (%3$s)", "%4$s %5$s running session(s) were left alone.",
		"direction", "rung", "entry", "alert_text", "running")
	CodeBurnGuardPaceHold = NewCode("burn_guard_pace_hold",
		"Burn guard pace hold: %1$s (%2$s)", "%3$s",
		"rule", "llm", "reason")
	CodeBurnGuardPaceHoldSessions = NewCode("burn_guard_pace_hold_sessions",
		"Burn guard pace hold: %1$s (%2$s)", "%3$s %4$s running session(s) were left alone.",
		"rule", "llm", "reason", "running")
	CodeBurnGuardPaceRelease = NewCode("burn_guard_pace_release",
		"Burn guard pace release (%1$s)", "%2$s",
		"llm", "reason")
	CodeBurnGuardPaceReleaseSessions = NewCode("burn_guard_pace_release_sessions",
		"Burn guard pace release (%1$s)", "%2$s %3$s running session(s) were left alone.",
		"llm", "reason", "running")

	CodeVaultRecovered = NewCode("vault_recovered",
		"Vault recovered", "Vault at %1$s is reachable again.",
		"address")
	CodeVaultUnreachable = NewCode("vault_unreachable",
		"Vault unreachable", "Vault at %1$s has been unreachable for %2$s seconds or more.\nLast error: %3$s",
		"address", "seconds", "detail")

	CodeFederationPeerUnreachable = NewCode("federation_peer_unreachable",
		"Federation peer unreachable: %1$s",
		"Peer \"%1$s\" (%2$s) failed health check: %3$s\n\nIf the peer's IP changed, update its URL with:\n  datawatch server update %1$s --url <new-url>\n\nTip: use a Tailscale MagicDNS hostname to survive IP churn.",
		"peer", "url", "detail")
	CodeFederationPeerRecovered = NewCode("federation_peer_recovered",
		"Federation peer recovered: %1$s", "Peer \"%1$s\" (%2$s) is reachable again.",
		"peer", "url")

	CodeDiscussionEntryNotDelivered = NewCode("discussion_entry_not_delivered",
		"Discussion entry not delivered to a peer",
		"discussion=%1$s peer=%2$s entry=%3$s: %4$s. datawatch does not send it again. Further failures for this discussion and peer are only logged until a send works.",
		"discussion", "peer", "entry", "detail")

	CodePauseResumedByScript = NewCode("pause_resumed_by_script",
		"Pause resumed by a script or CLI caller, not the web app",
		"Action: pause resume (new work admitted again)"+safeguardBodyTail,
		"target", "reason", "claimed", "address", "user_agent", "credential")
	CodeAttemptCountResetByScript = NewCode("attempt_count_reset_by_script",
		"Attempt count force reset by a script or CLI caller, not the web app",
		"Action: attempt count force reset (the task's attempt count was cleared)"+safeguardBodyTail,
		"target", "reason", "claimed", "address", "user_agent", "credential")
	CodeShippedWorkForceRunByScript = NewCode("shipped_work_force_run_by_script",
		"Shipped work force run by a script or CLI caller, not the web app",
		"Action: force run of work that already shipped"+safeguardBodyTail,
		"target", "reason", "claimed", "address", "user_agent", "credential")
	CodeSafeguardLoweredByScript = NewCode("safeguard_lowered_by_script",
		"Safeguard lowered by a script or CLI caller, not the web app",
		"Action: %1$s\nTarget: %2$s\nReason: %3$s\nCaller: actor %4$s, address %5$s, user agent %6$s, %7$s\nIt did not come from the web app and not from a session credential. If this was not you, look at the audit log entry for this action.",
		"action", "target", "reason", "claimed", "address", "user_agent", "credential")
)
