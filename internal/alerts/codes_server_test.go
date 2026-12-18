package alerts

import (
	"regexp"
	"testing"
)

type serverCodeRow struct {
	code      *Code
	args      []string
	wantTitle string
	wantBody  string
}

const (
	oldSafeguardTail = "\nTarget: pause global\nReason: no reason given\nCaller: actor none claimed, treated as operator, address 127.0.0.1:41234, user agent curl/8.0, local API credential or none\nIt did not come from the web app and not from a session credential. If this was not you, look at the audit log entry for this action."
	oldSessionsTail  = " 4 running session(s) were left alone."
)

var serverCodeRows = []serverCodeRow{
	{CodeOperatorQuestionRaised, []string{"q-1", "Which branch?"},
		"Operator question raised (high priority): q-1", "Which branch?"},
	{CodeOperatorQuestionRaisedOptions, []string{"q-1", "Which branch?", "main / dev"},
		"Operator question raised (high priority): q-1", "Which branch?  Options: main / dev"},
	{CodeOperatorQuestionRaisedLabelled, []string{"q-1", "Deploy", "Which branch?"},
		"Operator question raised (high priority): q-1 — Deploy", "Which branch?"},
	{CodeOperatorQuestionRaisedLabelledOptions, []string{"q-1", "Deploy", "Which branch?", "main / dev"},
		"Operator question raised (high priority): q-1 — Deploy", "Which branch?  Options: main / dev"},
	{CodeBurnGuardStep, []string{"climb", "lower_inflight", "Burn guard stepped up to rung 1 of 3"},
		"Burn guard: climb lower_inflight", "Burn guard stepped up to rung 1 of 3"},
	{CodeBurnGuardStepSessions, []string{"climb", "lower_inflight", "Burn guard stepped up to rung 1 of 3", "4"},
		"Burn guard: climb lower_inflight", "Burn guard stepped up to rung 1 of 3" + oldSessionsTail},
	{CodeBurnGuardStepEntry, []string{"step_back", "none", "claude-code", "Burn guard stepped back from rung 2"},
		"Burn guard: step_back none (claude-code)", "Burn guard stepped back from rung 2"},
	{CodeBurnGuardStepEntrySessions, []string{"step_back", "none", "claude-code", "Burn guard stepped back from rung 2", "4"},
		"Burn guard: step_back none (claude-code)", "Burn guard stepped back from rung 2" + oldSessionsTail},
	{CodeBurnGuardPaceHold, []string{"week", "claude-code", "week estimate 96.0% is over the pace line"},
		"Burn guard pace hold: week (claude-code)", "week estimate 96.0% is over the pace line"},
	{CodeBurnGuardPaceHoldSessions, []string{"week", "claude-code", "week estimate 96.0% is over the pace line", "4"},
		"Burn guard pace hold: week (claude-code)", "week estimate 96.0% is over the pace line" + oldSessionsTail},
	{CodeBurnGuardPaceRelease, []string{"claude-code", "under the window pause line"},
		"Burn guard pace release (claude-code)", "under the window pause line"},
	{CodeBurnGuardPaceReleaseSessions, []string{"claude-code", "under the window pause line", "4"},
		"Burn guard pace release (claude-code)", "under the window pause line" + oldSessionsTail},
	{CodeVaultRecovered, []string{"https://vault.example:8200"},
		"Vault recovered", "Vault at https://vault.example:8200 is reachable again."},
	{CodeVaultUnreachable, []string{"https://vault.example:8200", "60", "connection refused"},
		"Vault unreachable", "Vault at https://vault.example:8200 has been unreachable for 60 seconds or more.\nLast error: connection refused"},
	{CodeFederationPeerUnreachable, []string{"lab-2", "https://lab-2:8443", "dial tcp: refused"},
		"Federation peer unreachable: lab-2",
		"Peer \"lab-2\" (https://lab-2:8443) failed health check: dial tcp: refused\n\nIf the peer's IP changed, update its URL with:\n  datawatch server update lab-2 --url <new-url>\n\nTip: use a Tailscale MagicDNS hostname to survive IP churn."},
	{CodeFederationPeerRecovered, []string{"lab-2", "https://lab-2:8443"},
		"Federation peer recovered: lab-2", "Peer \"lab-2\" (https://lab-2:8443) is reachable again."},
	{CodeDiscussionEntryNotDelivered, []string{"d-1", "lab-2", "7", "peer refused"},
		"Discussion entry not delivered to a peer",
		"discussion=d-1 peer=lab-2 entry=7: peer refused. datawatch does not send it again. Further failures for this discussion and peer are only logged until a send works."},
	{CodePauseResumedByScript, []string{"pause global", "no reason given", "none claimed, treated as operator", "127.0.0.1:41234", "curl/8.0", "local API credential or none"},
		"Pause resumed by a script or CLI caller, not the web app",
		"Action: pause resume (new work admitted again)" + oldSafeguardTail},
	{CodeAttemptCountResetByScript, []string{"pause global", "no reason given", "none claimed, treated as operator", "127.0.0.1:41234", "curl/8.0", "local API credential or none"},
		"Attempt count force reset by a script or CLI caller, not the web app",
		"Action: attempt count force reset (the task's attempt count was cleared)" + oldSafeguardTail},
	{CodeShippedWorkForceRunByScript, []string{"pause global", "no reason given", "none claimed, treated as operator", "127.0.0.1:41234", "curl/8.0", "local API credential or none"},
		"Shipped work force run by a script or CLI caller, not the web app",
		"Action: force run of work that already shipped" + oldSafeguardTail},
	{CodeSafeguardLoweredByScript, []string{"other_action", "pause global", "no reason given", "none claimed, treated as operator", "127.0.0.1:41234", "curl/8.0", "local API credential or none"},
		"Safeguard lowered by a script or CLI caller, not the web app",
		"Action: other_action" + oldSafeguardTail},
}

var oldPromptTitleTest = regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestServerAlertCodesRenderTheOldSentences(t *testing.T) {
	for _, r := range serverCodeRows {
		title, body, ok := Render(r.code.Name(), r.args)
		if !ok || title != r.wantTitle || body != r.wantBody {
			t.Errorf("%s renders (%q, %q, %v), the old text is (%q, %q)", r.code.Name(), title, body, ok, r.wantTitle, r.wantBody)
		}
		n := r.code.Notice(LevelWarn, r.args...)
		if nt, nb := n.Text(); nt != r.wantTitle || nb != r.wantBody {
			t.Errorf("%s notice text = (%q, %q)", r.code.Name(), nt, nb)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestServerAlertCodesAreAllRegisteredAndRefuseAMissingArg(t *testing.T) {
	registered := map[string]bool{}
	for _, c := range Registered() {
		registered[c.Name()] = true
	}
	for _, r := range serverCodeRows {
		if !registered[r.code.Name()] {
			t.Errorf("%s is not registered", r.code.Name())
		}
		if len(r.args) != len(r.code.ArgNames()) {
			t.Errorf("%s: the row has %d args, the code names %d", r.code.Name(), len(r.args), len(r.code.ArgNames()))
		}
		mustPanic(t, r.code.Name()+" with one arg too few", func() { r.code.Notice(LevelWarn, r.args[:len(r.args)-1]...) })
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestServerAlertCodesPromptFlagMatchesTheOldTitleTest(t *testing.T) {
	for _, r := range serverCodeRows {
		if want := oldPromptTitleTest.MatchString(r.wantTitle); r.code.IsPrompt() != want {
			t.Errorf("%s: IsPrompt = %v, the old title test gave %v for %q", r.code.Name(), r.code.IsPrompt(), want, r.wantTitle)
		}
	}
}
