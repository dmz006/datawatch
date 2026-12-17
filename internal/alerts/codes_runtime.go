package alerts

var (
	CodeObserverEbpfProbeUnavailable = NewCode("observer_ebpf_probe_unavailable", "eBPF probe unavailable",
		"kprobe load failed; network metrics will use /proc-only (reduced resolution). Check CAP_BPF capability.")
	CodeObserverPeerSilent = NewCode("observer_peer_silent", "Observer peer silent: %1$s",
		"Peer \"%1$s\" has not pushed stats for %2$s (threshold %3$s). Last push: %4$s.",
		"peer", "silent_for", "threshold", "last_push")
	CodeObserverPeerRecovered = NewCode("observer_peer_recovered", "Observer peer recovered: %1$s",
		"Peer \"%1$s\" is pushing stats again.",
		"peer")
	CodePinkeeperRepinned = NewCode("pinkeeper_repinned", "Repinned %1$s on %2$s — it had been evicted",
		"Ollama on node %2$s had no %1$s loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned.",
		"model", "node")
	CodePinkeeperRepinnedReplaced = NewCode("pinkeeper_repinned_replaced", "Repinned %1$s on %2$s — it had been evicted",
		"Ollama on node %2$s had no %1$s loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned. It had been replaced by %3$s.",
		"model", "node", "replaced_by")
	CodePipelineExecutorPanic = NewCode("pipeline_executor_panic", "Pipeline executor panic",
		"pipeline %1$s (%2$s): %3$s",
		"pipeline", "name", "detail")
	CodePipelinePausedTerminalLost = NewCode("pipeline_paused_terminal_lost", "Pipeline paused",
		"pipeline %1$s (%2$s) was paused: %3$s. Nothing more is started.",
		"pipeline", "name", "reason")
	CodePipelinePausedAfterRestart = NewCode("pipeline_paused_after_restart", "Pipeline paused",
		"pipeline %1$s (%2$s) was paused after a restart: %3$s. Nothing more is started.",
		"pipeline", "name", "reason")
	CodePipelineTaskFailed = NewCode("pipeline_task_failed", "Pipeline task failed",
		"task %1$s in pipeline %2$s failed (session %3$s: %4$s)",
		"task", "name", "session", "state")
	CodePipelineTaskNotStartedNotSaved = NewCode("pipeline_task_not_started_not_saved", "Pipeline task not started",
		"task %1$s in pipeline %2$s (%3$s) was not started: its launch could not be saved: %4$s",
		"task", "pipeline", "name", "detail")
	CodePipelineTaskNotStarted = NewCode("pipeline_task_not_started", "Pipeline task not started",
		"task %1$s in pipeline %2$s (%3$s) was not started: %4$s",
		"task", "pipeline", "name", "detail")
	CodePluginInvocationFailed = NewCode("plugin_invocation_failed", "Plugin invocation failed",
		"plugin \"%1$s\" hook \"%2$s\": %3$s",
		"plugin", "hook", "detail")
	CodePluginServiceDown = NewCode("plugin_service_down", "Plugin %1$s is down",
		"The %1$s service failed %2$s health checks in a row (the limit is %3$s) and datawatch is treating it as down. Next: confirm the %1$s service is running and reachable from this machine, then wait for the recovery alert.",
		"plugin", "failures", "threshold")
	CodePluginServiceBackUp = NewCode("plugin_service_back_up", "Plugin %1$s is back up",
		"The %1$s service passed its health check again after %2$s failed checks. Next: nothing to do — the service is back up.",
		"plugin", "failures")
	CodePluginServiceTokenRejected = NewCode("plugin_service_token_rejected", "Plugin %1$s token rejected",
		"The %1$s service answered the %2$s with HTTP %3$s (authenticating or authorisation refused). Next: check the %1$s token in Settings and update it if it has expired.",
		"plugin", "source", "status")
	CodePluginServiceTokenAccepted = NewCode("plugin_service_token_accepted", "Plugin %1$s token accepted again",
		"The %1$s service accepted its token again. Next: nothing to do — the earlier refusal has cleared.",
		"plugin")
	CodePluginServiceBacklogGrowing = NewCode("plugin_service_backlog_growing", "Plugin %1$s backlog is growing",
		"The %1$s enrichment backlog has risen %2$s pulls in a row (by at least %3$s items per pull) and now holds %4$s pending. Next: open %1$s in Settings and check its processing rate and queue, or raise its worker count.",
		"plugin", "rises", "min_rise", "pending")
	CodePluginServiceBacklogStopped = NewCode("plugin_service_backlog_stopped", "Plugin %1$s backlog stopped rising",
		"The %1$s enrichment backlog stopped rising — the latest pull shows %2$s pending. Next: nothing to do — the backlog condition is lifted.",
		"plugin", "pending")
	CodePluginServiceModelNodeUnreachable = NewCode("plugin_service_model_node_unreachable", "Plugin %1$s model node unreachable",
		"The Ollama node running %2$s for %1$s did not answer its reachability check. Next: confirm the Ollama service on that node is running and that the model %2$s is loaded there.",
		"plugin", "model")
	CodePluginServiceModelNodeReachable = NewCode("plugin_service_model_node_reachable", "Plugin %1$s model node is reachable again",
		"The Ollama node running %2$s for %1$s is answering again. Next: nothing to do — the node is reachable.",
		"plugin", "model")
	CodeAcmeAccountRegistered = NewCode("acme_account_registered", "ACME account registered",
		"%1$s",
		"directory")
	CodeAcmeOrderFailed = NewCode("acme_order_failed", "ACME order failed: %1$s",
		"%2$s",
		"domain", "detail")
	CodeAcmeCertificateIssued = NewCode("acme_certificate_issued", "ACME certificate issued: %1$s",
		"expires %2$s",
		"name", "expires")
	CodeAcmeCertificateHotSwapped = NewCode("acme_certificate_hot_swapped", "ACME certificate applied without a restart (hot_swap)",
		"the TLS listener reloads the cert from disk on its next handshake")
	CodeAcmeHotSwapPathChange = NewCode("acme_hot_swap_path_change", "ACME hot_swap enabled, but this is a cert-path change",
		"a running listener can't hot-reload a path it isn't watching -- restarting once; subsequent renewals at this same path won't need to")
	CodeAcmeCertificateRestartNeeded = NewCode("acme_certificate_restart_needed", "ACME certificate written, manual restart needed",
		"no restart callback was configured for this Manager")
	CodeSessionClaudeCliScreensChanged = NewCode("session_claude_cli_screens_changed", "Claude Code %1$s: recorded screens no longer read as before",
		"The installed Claude Code version text changed to \"%1$s\" and %2$s recorded pane capture(s) no longer read the way they were recorded, so prompt-ready and task delivery may misread this version's screen: %3$s. The agent was not updated or touched.",
		"tool", "count", "failures")
	CodeSessionFilterMatch = NewCode("session_filter_match", "[%1$s] filter match",
		"%2$s",
		"session", "value")
	CodeSessionMessageNotDelivered = NewCode("session_message_not_delivered", "Message not delivered: %1$s has said it is finished",
		"Not delivered to session %2$s (via %3$s): \"%4$s\". The one-shot worker has said it is finished and its session is ending. Send it to another session.",
		"name", "session", "source", "preview")
	CodeSessionOneShotNotPushed = NewCode("session_one_shot_not_pushed", "One-shot %1$s not pushed",
		"%2$s",
		"session", "reason")
	CodeSessionNotPushedBeforeTeardown = NewCode("session_not_pushed_before_teardown", "Session %1$s not pushed before teardown",
		"%2$s",
		"session", "reason")
	CodeSessionPrePushSecretFindings = NewCode("session_pre_push_secret_findings", "Session %1$s: %2$s pre-push secret finding(s) (shadow mode)",
		"%3$s",
		"session", "count", "summary")
	CodeSessionRtkBlockLeft = NewCode("session_rtk_block_left", "Datawatch block left in %1$s",
		"%2$s still contains an old datawatch block (RTK, cross-session or memory instructions) that datawatch no longer writes. It was not removed automatically because removal is not provably lossless — %3$s. Remove the block by hand if you do not want it.",
		"files", "directory", "reasons")
	CodeSessionStartupDialogLeft = NewCode("session_startup_dialog_left", "%1$s",
		"session %2$s",
		"title", "session")
	CodeSessionsEndedAtStart = NewCode("sessions_ended_at_start", "%1$s session(s) found dead at daemon start",
		"%2$s",
		"count", "lines")
	CodeSessionsLostTerminal = NewCode("sessions_lost_terminal", "%1$s session(s) lost their terminal",
		"%2$s\nNone is run again by itself. To run one again: datawatch session restart <id>",
		"count", "lines")
	CodeSessionsSilent = NewCode("sessions_silent", "%1$s running session(s) silent for more than %2$s",
		"%3$s",
		"count", "threshold", "lines")
	CodeEvaluationRunClosed = NewCode("evaluation_run_closed", "Evaluation run closed",
		"Run %1$s of suite \"%2$s\" was cut off by a restart and the suite could not be loaded: %3$s",
		"run", "suite", "detail")
	CodeEvaluationRunRanAgain = NewCode("evaluation_run_ran_again", "Evaluation run ran again",
		"Run %1$s of suite \"%2$s\" was cut off by a restart and the suite changed, so it ran again as %3$s",
		"run", "suite", "new_run")
	CodeEvaluationRunPaused = NewCode("evaluation_run_paused", "Evaluation run paused",
		"Run %1$s of suite \"%2$s\" is paused: %3$s. Run the suite again to start a new run.",
		"run", "suite", "reason")
	CodeInboundQueueUnreadable = NewCode("inbound_queue_unreadable", "Saved inbound items could not be read",
		"%1$s could not be read (%2$s). It was kept as %3$s and the queue started empty.",
		"path", "detail", "kept_as")
	CodeInboundItemPaused = NewCode("inbound_item_paused", "Saved inbound item paused",
		"Item %1$s in %2$s is paused: %3$s.",
		"item", "path", "reason")
	CodeInboundItemSetAside = NewCode("inbound_item_set_aside", "Saved inbound item set aside",
		"Item %1$s in %2$s is set aside: %3$s.",
		"item", "path", "reason")
)
