package alerts

import (
	"regexp"
	"testing"
)

type cmdMainCase struct {
	code     *Code
	name     string
	args     []string
	title    string
	body     string
	oldTitle string
}

func cmdMainCases() []cmdMainCase {
	return []cmdMainCase{
		{CodeAgentTeardownPushFailed, "agent_teardown_push_failed",
			[]string{"agt-1", "web", "true", "feat/x", "3", "push rejected"},
			"Agent teardown push failed",
			`agent agt-1 (project web): teardown push did not land (attempted=true, branch="feat/x", unpushed=3) — push rejected`,
			"Agent teardown push failed"},
		{CodeSessionStarted, "session_started",
			[]string{"host: fix [ab12]", "claude-code", "fix the build"},
			"host: fix [ab12]: started (claude-code)", "fix the build",
			"host: fix [ab12]: started (claude-code)"},
		{CodePeerCertificateNotVerified, "peer_certificate_not_verified",
			[]string{"node-b"},
			"Peer certificate not verified",
			"node-b: this peer's certificate is not verified (tls_skip_verify is set); set tls_cert_fingerprint to pin its leaf certificate instead",
			"Peer certificate not verified"},
		{CodeTaskAttemptLimitHit, "task_attempt_limit_hit",
			[]string{"sess-1", "prd-9", "Write tests", "attempt limit of 5 reached"},
			"Task attempt limit hit",
			"session=sess-1 prd=prd-9 task=Write tests: attempt limit of 5 reached",
			"Task attempt limit hit"},
		{CodeTaskSessionIdle, "task_session_idle",
			[]string{"prd-9", "Write tests", "session idle"},
			"Task session idle without completion", "prd=prd-9 task=Write tests: session idle",
			"Task session idle without completion"},
		{CodeTaskSessionFailed, "task_session_failed",
			[]string{"prd-9", "Write tests", "pi reported a failure line in the output log"},
			"Task session failed", "prd=prd-9 task=Write tests: pi reported a failure line in the output log",
			"Task session failed"},
		{CodeTaskSessionExitedSilently, "task_session_exited_silently",
			[]string{"prd-9", "Write tests", "runner gone"},
			"Task session exited silently", "prd=prd-9 task=Write tests: runner gone",
			"Task session exited silently"},
		{CodeTaskWorkerDescendantStall, "task_worker_descendant_stall",
			[]string{"prd-9", "Write tests", "only descendants active"},
			"Task worker descendant-only stall", "prd=prd-9 task=Write tests: only descendants active",
			"Task worker descendant-only stall"},
		{CodeSessionUIPromptEscalationFailed, "session_ui_prompt_escalation_failed",
			[]string{"host-ab12", "boom"},
			"ui prompt escalation for host-ab12 failed", "the escalation handler panicked: boom",
			"ui prompt escalation for host-ab12 failed"},
		{CodeAlertRuleFired, "alert_rule_fired",
			[]string{"hot", "cpu_pct", "90.00", ">", "50.00", "env-1"},
			"alert-rule: hot", `alert-rule "hot": cpu_pct=90.00 > 50.00 (envelope=env-1)`,
			"alert-rule: hot"},
		{CodeAlertRuleScaledUp, "alert_rule_scaled_up",
			[]string{"hot", "cpu_pct", "90.00", ">", "50.00", "env-1", "2", "node-a"},
			"alert-rule: hot", `[scale_up] alert-rule "hot": cpu_pct=90.00 > 50.00 (envelope=env-1) — added 2 instance(s) on "node-a"`,
			"alert-rule: hot"},
		{CodeAlertRuleScaledDown, "alert_rule_scaled_down",
			[]string{"hot", "cpu_pct", "90.00", ">", "50.00", "env-1", "2", "node-a"},
			"alert-rule: hot", `[scale_down] alert-rule "hot": cpu_pct=90.00 > 50.00 (envelope=env-1) — removed 2 instance(s) on "node-a"`,
			"alert-rule: hot"},
		{CodeSessionWaitingForInput, "session_waiting_for_input",
			[]string{"host: fix [ab12]", "Proceed? (y/n)"},
			"host: fix [ab12]: waiting for input", "Proceed? (y/n)",
			"host: fix [ab12]: waiting for input"},
		{CodeSessionClaudeProcessExited, "session_claude_process_exited",
			[]string{"host: fix [ab12]", "fix"},
			"host: fix [ab12]: Claude process exited",
			`Session "fix" appears active but the Claude process is no longer running in the tmux pane.`,
			"host: fix [ab12]: Claude process exited"},
		{CodeSessionStateChanged, "session_state_changed",
			[]string{"host: fix [ab12]", "running", "failed", "launch failed: no tmux"},
			"host: fix [ab12]: running → failed", "launch failed: no tmux",
			"host: fix [ab12]: running → failed"},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdMainAlertCodesRenderTheOldSentenceByteForByte(t *testing.T) {
	for _, c := range cmdMainCases() {
		title, body, ok := Render(c.name, c.args)
		if !ok || title != c.title || body != c.body {
			t.Errorf("%s: Render = %q / %q (ok %v), want %q / %q", c.name, title, body, ok, c.title, c.body)
		}
		if c.code.Name() != c.name {
			t.Errorf("%s: the code is named %q", c.name, c.code.Name())
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdMainAlertCodesArePromptsExactlyWhereTheOldTitleSaidSo(t *testing.T) {
	old := regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)
	for _, c := range cmdMainCases() {
		if want := old.MatchString(c.oldTitle); c.code.IsPrompt() != want {
			t.Errorf("%s: prompt = %v, old title %q matched = %v", c.name, c.code.IsPrompt(), c.oldTitle, want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCmdMainAlertCodesRefuseOneArgTooFew(t *testing.T) {
	for _, c := range cmdMainCases() {
		mustPanic(t, c.name, func() { c.code.Notice(LevelWarn, c.args[:len(c.args)-1]...) })
		n := c.code.Notice(LevelError, c.args...)
		if n.Code() != c.name || n.Level() != LevelError || len(n.Args()) != len(c.args) {
			t.Errorf("%s: notice = %q %q %v", c.name, n.Code(), n.Level(), n.Args())
		}
	}
}
