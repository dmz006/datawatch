package alerts

var (
	CodeAgentTeardownPushFailed = NewCode("agent_teardown_push_failed",
		"Agent teardown push failed",
		`agent %1$s (project %2$s): teardown push did not land (attempted=%3$s, branch="%4$s", unpushed=%5$s) — %6$s`,
		"agent", "project", "attempted", "branch", "unpushed", "reason")

	CodeSessionStarted = NewCode("session_started",
		"%1$s: started (%2$s)", "%3$s",
		"session", "backend", "task")

	CodePeerCertificateNotVerified = NewCode("peer_certificate_not_verified",
		"Peer certificate not verified",
		"%1$s: this peer's certificate is not verified (tls_skip_verify is set); set tls_cert_fingerprint to pin its leaf certificate instead",
		"peer")

	CodeTaskAttemptLimitHit = NewCode("task_attempt_limit_hit",
		"Task attempt limit hit",
		"session=%1$s prd=%2$s task=%3$s: %4$s",
		"session", "automaton", "task", "detail")

	CodeTaskSessionIdle = NewCode("task_session_idle",
		"Task session idle without completion",
		"prd=%1$s task=%2$s: %3$s",
		"automaton", "task", "reason")

	CodeTaskSessionFailed = NewCode("task_session_failed",
		"Task session failed",
		"prd=%1$s task=%2$s: %3$s",
		"automaton", "task", "reason")

	CodeTaskSessionExitedSilently = NewCode("task_session_exited_silently",
		"Task session exited silently",
		"prd=%1$s task=%2$s: %3$s",
		"automaton", "task", "reason")

	CodeTaskWorkerDescendantStall = NewCode("task_worker_descendant_stall",
		"Task worker descendant-only stall",
		"prd=%1$s task=%2$s: %3$s",
		"automaton", "task", "reason")

	CodeSessionUIPromptEscalationFailed = NewCode("session_ui_prompt_escalation_failed",
		"ui prompt escalation for %1$s failed",
		"the escalation handler panicked: %2$s",
		"session", "detail").AsPrompt()

	CodeAlertRuleFired = NewCode("alert_rule_fired",
		"alert-rule: %1$s",
		`alert-rule "%1$s": %2$s=%3$s %4$s %5$s (envelope=%6$s)`,
		"rule", "metric", "value", "operator", "threshold", "envelope")

	CodeAlertRuleScaledUp = NewCode("alert_rule_scaled_up",
		"alert-rule: %1$s",
		`[scale_up] alert-rule "%1$s": %2$s=%3$s %4$s %5$s (envelope=%6$s) — added %7$s instance(s) on "%8$s"`,
		"rule", "metric", "value", "operator", "threshold", "envelope", "amount", "target")

	CodeAlertRuleScaledDown = NewCode("alert_rule_scaled_down",
		"alert-rule: %1$s",
		`[scale_down] alert-rule "%1$s": %2$s=%3$s %4$s %5$s (envelope=%6$s) — removed %7$s instance(s) on "%8$s"`,
		"rule", "metric", "value", "operator", "threshold", "envelope", "amount", "target")

	CodeSessionWaitingForInput = NewCode("session_waiting_for_input",
		"%1$s: waiting for input", "%2$s",
		"session", "prompt").AsPrompt()

	CodeSessionClaudeProcessExited = NewCode("session_claude_process_exited",
		"%1$s: Claude process exited",
		`Session "%2$s" appears active but the Claude process is no longer running in the tmux pane.`,
		"session", "name")

	CodeSessionStateChanged = NewCode("session_state_changed",
		"%1$s: %2$s → %3$s", "%4$s",
		"session", "from", "to", "detail")
)
