package alerts

import (
	"reflect"
	"regexp"
	"testing"
)

type runtimeCase struct {
	code  *Code
	name  string
	args  []string
	title string
	body  string
}

func runtimeCases() []runtimeCase {
	return []runtimeCase{
		{CodeObserverEbpfProbeUnavailable, "observer_ebpf_probe_unavailable", []string{},
			"eBPF probe unavailable",
			"kprobe load failed; network metrics will use /proc-only (reduced resolution). Check CAP_BPF capability."},
		{CodeObserverPeerSilent, "observer_peer_silent", []string{"edge-1", "5m0s", "3m0s", "2026-12-17T10:00:00Z"},
			"Observer peer silent: edge-1",
			"Peer \"edge-1\" has not pushed stats for 5m0s (threshold 3m0s). Last push: 2026-12-17T10:00:00Z."},
		{CodeObserverPeerRecovered, "observer_peer_recovered", []string{"edge-1"},
			"Observer peer recovered: edge-1",
			"Peer \"edge-1\" is pushing stats again."},
		{CodePinkeeperRepinned, "pinkeeper_repinned", []string{"llama3", "gpu-1"},
			"Repinned llama3 on gpu-1 — it had been evicted",
			"Ollama on node gpu-1 had no llama3 loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned."},
		{CodePinkeeperRepinnedReplaced, "pinkeeper_repinned_replaced", []string{"llama3", "gpu-1", "mistral, phi"},
			"Repinned llama3 on gpu-1 — it had been evicted",
			"Ollama on node gpu-1 had no llama3 loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned. It had been replaced by mistral, phi."},
		{CodePipelineExecutorPanic, "pipeline_executor_panic", []string{"pl-1", "Nightly", "boom"},
			"Pipeline executor panic",
			"pipeline pl-1 (Nightly): boom"},
		{CodePipelinePausedTerminalLost, "pipeline_paused_terminal_lost", []string{"pl-1", "Nightly", "the worker lost its terminal"},
			"Pipeline paused",
			"pipeline pl-1 (Nightly) was paused: the worker lost its terminal. Nothing more is started."},
		{CodePipelinePausedAfterRestart, "pipeline_paused_after_restart", []string{"pl-1", "Nightly", "a task had no session"},
			"Pipeline paused",
			"pipeline pl-1 (Nightly) was paused after a restart: a task had no session. Nothing more is started."},
		{CodePipelineTaskFailed, "pipeline_task_failed", []string{"tk-1", "Nightly", "s-9", "killed"},
			"Pipeline task failed",
			"task tk-1 in pipeline Nightly failed (session s-9: killed)"},
		{CodePipelineTaskNotStartedNotSaved, "pipeline_task_not_started_not_saved", []string{"tk-1", "pl-1", "Nightly", "disk full"},
			"Pipeline task not started",
			"task tk-1 in pipeline pl-1 (Nightly) was not started: its launch could not be saved: disk full"},
		{CodePipelineTaskNotStarted, "pipeline_task_not_started", []string{"tk-1", "pl-1", "Nightly", "no model is set"},
			"Pipeline task not started",
			"task tk-1 in pipeline pl-1 (Nightly) was not started: no model is set"},
		{CodePluginInvocationFailed, "plugin_invocation_failed", []string{"scanner", "on_output", "timeout"},
			"Plugin invocation failed",
			"plugin \"scanner\" hook \"on_output\": timeout"},
		{CodePluginServiceDown, "plugin_service_down", []string{"memos", "3", "3"},
			"Plugin memos is down",
			"The memos service failed 3 health checks in a row (the limit is 3) and datawatch is treating it as down. Next: confirm the memos service is running and reachable from this machine, then wait for the recovery alert."},
		{CodePluginServiceBackUp, "plugin_service_back_up", []string{"memos", "3"},
			"Plugin memos is back up",
			"The memos service passed its health check again after 3 failed checks. Next: nothing to do — the service is back up."},
		{CodePluginServiceTokenRejected, "plugin_service_token_rejected", []string{"memos", "probe", "401"},
			"Plugin memos token rejected",
			"The memos service answered the probe with HTTP 401 (authenticating or authorisation refused). Next: check the memos token in Settings and update it if it has expired."},
		{CodePluginServiceTokenAccepted, "plugin_service_token_accepted", []string{"memos"},
			"Plugin memos token accepted again",
			"The memos service accepted its token again. Next: nothing to do — the earlier refusal has cleared."},
		{CodePluginServiceBacklogGrowing, "plugin_service_backlog_growing", []string{"memos", "3", "1", "40"},
			"Plugin memos backlog is growing",
			"The memos enrichment backlog has risen 3 pulls in a row (by at least 1 items per pull) and now holds 40 pending. Next: open memos in Settings and check its processing rate and queue, or raise its worker count."},
		{CodePluginServiceBacklogStopped, "plugin_service_backlog_stopped", []string{"memos", "12"},
			"Plugin memos backlog stopped rising",
			"The memos enrichment backlog stopped rising — the latest pull shows 12 pending. Next: nothing to do — the backlog condition is lifted."},
		{CodePluginServiceModelNodeUnreachable, "plugin_service_model_node_unreachable", []string{"memos", "llama3"},
			"Plugin memos model node unreachable",
			"The Ollama node running llama3 for memos did not answer its reachability check. Next: confirm the Ollama service on that node is running and that the model llama3 is loaded there."},
		{CodePluginServiceModelNodeReachable, "plugin_service_model_node_reachable", []string{"memos", "llama3"},
			"Plugin memos model node is reachable again",
			"The Ollama node running llama3 for memos is answering again. Next: nothing to do — the node is reachable."},
		{CodeAcmeAccountRegistered, "acme_account_registered", []string{"https://acme.example/dir"},
			"ACME account registered",
			"https://acme.example/dir"},
		{CodeAcmeOrderFailed, "acme_order_failed", []string{"dw.example.com", "rate limited"},
			"ACME order failed: dw.example.com",
			"rate limited"},
		{CodeAcmeCertificateIssued, "acme_certificate_issued", []string{"dw.example.com", "2027-03-01T00:00:00Z"},
			"ACME certificate issued: dw.example.com",
			"expires 2027-03-01T00:00:00Z"},
		{CodeAcmeCertificateHotSwapped, "acme_certificate_hot_swapped", []string{},
			"ACME certificate applied without a restart (hot_swap)",
			"the TLS listener reloads the cert from disk on its next handshake"},
		{CodeAcmeHotSwapPathChange, "acme_hot_swap_path_change", []string{},
			"ACME hot_swap enabled, but this is a cert-path change",
			"a running listener can't hot-reload a path it isn't watching -- restarting once; subsequent renewals at this same path won't need to"},
		{CodeAcmeCertificateRestartNeeded, "acme_certificate_restart_needed", []string{},
			"ACME certificate written, manual restart needed",
			"no restart callback was configured for this Manager"},
		{CodeSessionClaudeCliScreensChanged, "session_claude_cli_screens_changed", []string{"claude 9.9.9", "2", "trust-dialog; ready-prompt"},
			"Claude Code claude 9.9.9: recorded screens no longer read as before",
			"The installed Claude Code version text changed to \"claude 9.9.9\" and 2 recorded pane capture(s) no longer read the way they were recorded, so prompt-ready and task delivery may misread this version's screen: trust-dialog; ready-prompt. The agent was not updated or touched."},
		{CodeSessionFilterMatch, "session_filter_match", []string{"ab12", "build finished"},
			"[ab12] filter match",
			"build finished"},
		{CodeSessionMessageNotDelivered, "session_message_not_delivered", []string{"worker-1", "ab12", "operator", "please retry"},
			"Message not delivered: worker-1 has said it is finished",
			"Not delivered to session ab12 (via operator): \"please retry\". The one-shot worker has said it is finished and its session is ending. Send it to another session."},
		{CodeSessionOneShotNotPushed, "session_one_shot_not_pushed", []string{"ab12", "remote rejected the push"},
			"One-shot ab12 not pushed",
			"remote rejected the push"},
		{CodeSessionNotPushedBeforeTeardown, "session_not_pushed_before_teardown", []string{"ab12", "no remote is set"},
			"Session ab12 not pushed before teardown",
			"no remote is set"},
		{CodeSessionPrePushSecretFindings, "session_pre_push_secret_findings", []string{"ab12", "2", "aws-key at a.go:3; token at b.go:9"},
			"Session ab12: 2 pre-push secret finding(s) (shadow mode)",
			"aws-key at a.go:3; token at b.go:9"},
		{CodeSessionRtkBlockLeft, "session_rtk_block_left", []string{"AGENTS.md and CLAUDE.md", "/work/app", "AGENTS.md: edited by hand; CLAUDE.md: not tracked"},
			"Datawatch block left in AGENTS.md and CLAUDE.md",
			"/work/app still contains an old datawatch block (RTK, cross-session or memory instructions) that datawatch no longer writes. It was not removed automatically because removal is not provably lossless — AGENTS.md: edited by hand; CLAUDE.md: not tracked. Remove the block by hand if you do not want it."},
		{CodeSessionStartupDialogLeft, "session_startup_dialog_left", []string{"start-up dialog still up after 2 answers; answer it yourself", "Worker [ab12]"},
			"start-up dialog still up after 2 answers; answer it yourself",
			"session Worker [ab12]"},
		{CodeSessionsEndedAtStart, "sessions_ended_at_start", []string{"2", "w1 [ab12]: was running, now failed: its process is gone\nab13: was running, now failed: its process is gone"},
			"2 session(s) found dead at daemon start",
			"w1 [ab12]: was running, now failed: its process is gone\nab13: was running, now failed: its process is gone"},
		{CodeSessionsLostTerminal, "sessions_lost_terminal", []string{"1", "w1 [ab12]: was running, now failed: its terminal is gone"},
			"1 session(s) lost their terminal",
			"w1 [ab12]: was running, now failed: its terminal is gone\nNone is run again by itself. To run one again: datawatch session restart <id>"},
		{CodeSessionsSilent, "sessions_silent", []string{"1", "30m0s", "w1 [ab12]: running, no output or event since 2026-12-17 09:00"},
			"1 running session(s) silent for more than 30m0s",
			"w1 [ab12]: running, no output or event since 2026-12-17 09:00"},
		{CodeEvaluationRunClosed, "evaluation_run_closed", []string{"r-1", "smoke", "no such suite"},
			"Evaluation run closed",
			"Run r-1 of suite \"smoke\" was cut off by a restart and the suite could not be loaded: no such suite"},
		{CodeEvaluationRunRanAgain, "evaluation_run_ran_again", []string{"r-1", "smoke", "r-2"},
			"Evaluation run ran again",
			"Run r-1 of suite \"smoke\" was cut off by a restart and the suite changed, so it ran again as r-2"},
		{CodeEvaluationRunPaused, "evaluation_run_paused", []string{"r-1", "smoke", "restart cut it off at case \"deploy\", which runs a command that may already have run; running it again could act twice"},
			"Evaluation run paused",
			"Run r-1 of suite \"smoke\" is paused: restart cut it off at case \"deploy\", which runs a command that may already have run; running it again could act twice. Run the suite again to start a new run."},
		{CodeInboundQueueUnreadable, "inbound_queue_unreadable", []string{"/data/inbound.json", "unexpected end of JSON input", "/data/inbound.json.unreadable"},
			"Saved inbound items could not be read",
			"/data/inbound.json could not be read (unexpected end of JSON input). It was kept as /data/inbound.json.unreadable and the queue started empty."},
		{CodeInboundItemPaused, "inbound_item_paused", []string{"it-1", "/data/inbound.json", "its data could not be read"},
			"Saved inbound item paused",
			"Item it-1 in /data/inbound.json is paused: its data could not be read."},
		{CodeInboundItemSetAside, "inbound_item_set_aside", []string{"it-1", "/data/inbound.json", "its data could not be read"},
			"Saved inbound item set aside",
			"Item it-1 in /data/inbound.json is set aside: its data could not be read."},
	}
}

var oldRuntimePromptPattern = regexp.MustCompile(`(?i)\b(needs input|prompt|waiting)\b`)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesRuntimeRenderTheOldTitleAndBody(t *testing.T) {
	for _, c := range runtimeCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.code == nil {
				t.Fatal("code is not declared")
			}
			if c.code.Name() != c.name {
				t.Fatalf("code name = %q, want %q", c.code.Name(), c.name)
			}
			if got := c.code.ArgNames(); len(got) != len(c.args) {
				t.Fatalf("code takes %d args %v, the table has %d", len(got), got, len(c.args))
			}
			title, body, ok := Render(c.name, c.args)
			if !ok {
				t.Fatalf("Render(%q) refused %d args", c.name, len(c.args))
			}
			if title != c.title {
				t.Errorf("title = %q\nwant    %q", title, c.title)
			}
			if body != c.body {
				t.Errorf("body = %q\nwant    %q", body, c.body)
			}
			n := c.code.Notice(LevelWarn, c.args...)
			if nt, nb := n.Text(); nt != c.title || nb != c.body {
				t.Errorf("Notice.Text = %q, %q", nt, nb)
			}
			if !reflect.DeepEqual(n.Args(), c.args) {
				t.Errorf("Notice.Args = %q", n.Args())
			}
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesRuntimeRefuseOneArgTooFewOrMany(t *testing.T) {
	for _, c := range runtimeCases() {
		if len(c.args) == 0 {
			t.Run(c.name, func(t *testing.T) {
				mustPanic(t, "one arg over", func() { c.code.Notice(LevelWarn, "extra") })
			})
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			mustPanic(t, "one arg short", func() { c.code.Notice(LevelWarn, c.args[:len(c.args)-1]...) })
			mustPanic(t, "one arg over", func() { c.code.Notice(LevelWarn, append(append([]string{}, c.args...), "extra")...) })
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesRuntimePromptFlagFollowsTheOldTitle(t *testing.T) {
	for _, c := range runtimeCases() {
		matched := oldRuntimePromptPattern.MatchString(c.title)
		if matched {
			t.Errorf("%s: the old title %q matches the prompt pattern; the table expects no prompt code in this set", c.name, c.title)
		}
		if c.code.IsPrompt() != matched {
			t.Errorf("%s: IsPrompt = %v, the old title matches = %v", c.name, c.code.IsPrompt(), matched)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesRuntimeAreRegistered(t *testing.T) {
	registered := map[string]*Code{}
	for _, c := range Registered() {
		registered[c.Name()] = c
	}
	for _, c := range runtimeCases() {
		if registered[c.name] != c.code {
			t.Errorf("%s is not the registered code", c.name)
		}
	}
}
