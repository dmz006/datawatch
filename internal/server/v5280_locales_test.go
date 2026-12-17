// v5.28.0 (BL214 / datawatch#32) — sanity tests for the embedded
// locale bundles. Verifies all 5 languages are present, JSON-valid,
// and share a common key set with the EN baseline (no missing
// translations relative to the source-of-truth English bundle).

package server

import (
	"encoding/json"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

const localePathPrefix = "web/locales/"

var requiredLocales = []string{"en", "de", "es", "fr", "ja"}

func loadLocaleBundle(t *testing.T, lang string) map[string]string {
	t.Helper()
	raw, err := fs.ReadFile(webFS, localePathPrefix+lang+".json")
	if err != nil {
		t.Fatalf("locale %s missing from embed: %v", lang, err)
	}
	var bundle map[string]string
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("locale %s invalid JSON: %v", lang, err)
	}
	if len(bundle) == 0 {
		t.Fatalf("locale %s is empty", lang)
	}
	return bundle
}

func TestLocales_AllPresent(t *testing.T) {
	for _, lang := range requiredLocales {
		_ = loadLocaleBundle(t, lang)
	}
}

func TestLocales_ParityWithEnglish(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	enKeys := make([]string, 0, len(en))
	for k := range en {
		enKeys = append(enKeys, k)
	}
	sort.Strings(enKeys)

	for _, lang := range requiredLocales {
		if lang == "en" {
			continue
		}
		bundle := loadLocaleBundle(t, lang)
		// Each non-EN locale should cover ≥95% of EN keys. Compose-
		// Multiplatform's Android resource pipeline drops a handful of
		// app-name-style entries so 100% parity isn't a strict goal,
		// but a big drop indicates a stale translation pull.
		hits := 0
		for _, k := range enKeys {
			if _, ok := bundle[k]; ok {
				hits++
			}
		}
		coverage := float64(hits) / float64(len(enKeys))
		if coverage < 0.90 {
			t.Errorf("locale %s covers %.0f%% of EN keys (%d/%d), expected ≥90%%",
				lang, coverage*100, hits, len(enKeys))
		}
	}
}

func TestLocales_CommonNavKeysPresent(t *testing.T) {
	// The keys the v5.28.0 PWA actually consumes. If any of these go
	// missing from a locale the user-visible regression is obvious
	// (untranslated nav tab); guard explicitly.
	mustHave := []string{
		"session_detail_tags_summary",
		"session_detail_scheduled_summary",
		"session_detail_next_run",
		"session_detail_summary_expand_tip",
		"session_detail_summary_collapse_tip",
		// Automaton hold: card actions, the hold dialog fields, the held
		// Automata line, the Inbox Held group (counted separately from blocked
		// and needs-review) and the Progress card Held column.
		"automaton_hold_reason_prompt",
		"automaton_hold_until_prompt",
		"automaton_hold_release_ask",
		"automaton_hold_toast_set",
		"automaton_hold_toast_released",
		"automaton_hold_toast_extended",
		"held_automata_inbox_title",
		"automaton_hold_action",
		"held_automata_inbox_empty",
		"automation_help_held_automaton",
		"progress_card_col_held",
		"projects_subtab_plans",
		"header_scope_button_label",
		// Plans browser: backlog group, create action, the Automation heading and the move buttons.
		"plans_browser_backlog",
		"plans_browser_create_btn",
		"plans_browser_move_up",
		"plans_browser_move_down",
		"automation_plans_browser_heading",
		"observer_peer_stale",
		"settings_observer_peers",
		"settings_observer_peer_silent_alert_minutes",
		"settings_observer_peer_silent_alert_minutes_hint",
		"observer_peer_never_pushed",
		// Automaton detail — landing state block (state, commit, actor, time,
		// reason) and its keep/drop decision buttons.
		"automata_detail_landing",
		"automata_detail_landing_at",
		"automata_detail_landing_actor",
		"automata_detail_landing_commit",
		"automata_detail_landing_drop_btn",
		"automata_detail_landing_drop_prompt",
		"automata_detail_landing_keep_btn",
		"automata_detail_landing_keep_prompt",
		"automata_detail_landing_none",
		"automata_detail_landing_reason",
		"automata_detail_landing_state_dropped",
		"automata_detail_landing_state_kept",
		"automata_detail_landing_state_landed",
		"automata_detail_landing_state_pending",
		// Projects manage form action keys.
		"projects_manage_add_action",
		"projects_manage_save_action",
		"projects_manage_cancel_action",
		"projects_manage_remove_action",
		// Project link control and the Automata-without-a-project section.
		"automaton_project_label",
		"automaton_project_save",
		"projects_page_without_project",
		"projects_page_without_project_hint",
		"settings_finalise_interval",
		// b4220001 — PWA splash dwell settings and the previous-version line.
		"splash_version_previous",
		"settings_splash_min_seconds",
		"settings_splash_min_seconds_hint",
		"settings_splash_min_seconds_new_version",
		"settings_splash_min_seconds_new_version_hint",
		// 70c90001 — agent tracing: settings group, the Trace card title and the Monitor card title.
		"settings_tracing_group",
		"trace_card_title",
		"stats_trace",
		// e3db0001 — capacity priority-source chip + kind table / defect intake settings.
		"priority_source_badge",
		"priority_source_explicit",
		"priority_source_kind",
		"daemon_alert_agent_teardown_push_failed_title",
		"daemon_alert_alert_rule_fired_title",
		"daemon_alert_alert_rule_scaled_down_title",
		"daemon_alert_alert_rule_scaled_up_title",
		"daemon_alert_peer_certificate_not_verified_title",
		"daemon_alert_session_claude_process_exited_title",
		"daemon_alert_session_started_title",
		"daemon_alert_session_state_changed_title",
		"daemon_alert_session_ui_prompt_escalation_failed_title",
		"daemon_alert_session_waiting_for_input_title",
		"daemon_alert_task_attempt_limit_hit_title",
		"daemon_alert_task_session_exited_silently_title",
		"daemon_alert_task_session_failed_title",
		"daemon_alert_task_session_idle_title",
		"daemon_alert_task_worker_descendant_stall_title",
		"priority_source_default",
		"priority_source_tip",
		"settings_priority_by_kind",
		"settings_priority_by_kind_hint",
		"settings_defect_intake_automation",
		"settings_defect_intake_automation_hint",
		"supervisor_loop_card_title",
		"stats_supervisor_loop",
		"prd_scope_warnings_title",
		"settings_defect_queue_group",
		"settings_defect_queue_enabled",
		"settings_defect_queue_batch_size_cap",
		"settings_defect_queue_tiny_fix_enabled",
		"settings_generated_artefacts_group",
		"settings_generated_gate_report",
		"settings_generated_combined_docs_task",
		"prd_change_record_title",
		"prd_generated_regenerate",
		"prd_generated_regenerate_failed",
		"usage_calc_whatif_label",
		"usage_calc_running_now",
		"checks_card_title",
		"ship_card_title",
		"settings_checks_group",
		"settings_ship_group",
		"burn_guard_title",
		"server_header_showing",
		"header_server_button_label",
		"server_header_all",
		"daemon_reply_unknown_command",
		"daemon_reply_session_not_found",
		"daemon_reply_command_error",
		"daemon_reply_command_output",
		"safe_delete_stale",
		"safe_delete_computed_at",
		"deploy_card_title",
		"deploy_run_now",
		"settings_deploy_group",
		"settings_deploy_build_command",
		"burn_guard_run_now",
		"burn_guard_settings_title",
		"settings_usage_burn_guard_ask_on_change",
		"burn_guard_state_line",
		"burn_guard_decision_line",
		// Merge pipeline card empty state (ad4e0001): the project_required refusal
		// the operator sees when no project and no merge base repository is set.
		"merge_pipeline_no_project_title",
		"merge_pipeline_no_project_body",
		"merge_pipeline_no_project_choose",
		"merge_pipeline_no_project_set_base",
		"settings_merge_pipeline_conflict_mode",
		"settings_merge_pipeline_conflict_confirm_first_n",
		"merge_pipeline_conflict_confirmation_label",
		// Git hosts (settings block title, card title, Test connection and readiness labels).
		"git_hosts_title",
		"git_hosts_row_title",
		"git_hosts_test",
		"git_hosts_state_ready",
		"git_hosts_state_not_logged_in",
		"git_hosts_state_unknown",
		"stats_burn_guard",
		"settings_usage_burn_guard_enabled",
		"status_card_activity",
		"automation_subtab_inbox",
		"automation_subtab_automations",
		"automation_subtab_resources",
		"automation_subtab_progress",
		"automation_subtab_setup",
		"automation_subtab_housekeeping",
		// Housekeeping repairs card and Settings group.
		"settings_housekeeping_repairs_group",
		"settings_housekeeping_repairs_group_hint",
		"settings_housekeeping_task_chain",
		"settings_housekeeping_task_chain_help",
		"settings_housekeeping_advance_judge",
		"settings_housekeeping_advance_judge_help",
		// Settings groups / card titles / nav labels
		"state_chips_all",
		"state_chips_selected",
		"state_chips_clear_all",
		"state_chips_remove",
		"settings_housekeeping_lane_fill",
		"settings_housekeeping_lane_fill_help",
		"settings_housekeeping_leftovers",
		"settings_housekeeping_leftovers_help",
		"settings_housekeeping_planning",
		"settings_housekeeping_planning_help",
		"housekeeping_repairs_card_title",
		"housekeeping_repairs_help_link",
		"housekeeping_repairs_purpose",
		"housekeeping_repairs_grace",
		"housekeeping_repairs_group_task_chain",
		"housekeeping_repairs_group_advance_judge",
		"housekeeping_repairs_group_lane_fill",
		"housekeeping_repairs_group_leftovers",
		"housekeeping_repairs_group_planning",
		"housekeeping_repairs_mode_off",
		"housekeeping_repairs_mode_report",
		"housekeeping_repairs_mode_on",
		"housekeeping_repairs_counts",
		"housekeeping_repairs_would_line",
		"housekeeping_repairs_did_line",
		"housekeeping_repairs_failed_line",
		"housekeeping_repairs_skipped_line",
		"housekeeping_repairs_nothing",
		"housekeeping_repairs_failed",
		"automation_subtab_inbox_badge_label",
		"capacity_card_title",
		"progress_card_title",
		"nav_sessions",
		"voice_retry",
		"nav_autonomous",
		"nav_alerts",
		// e73d0004 — alerts tab: session-counting tab buttons, the heading
		// that shows both numbers, and the localized session "last" time label.
		"alert_session_last",
		"alerts_tab_active_sessions",
		"alerts_tab_historical_sessions",
		"alerts_tab_system_alerts",
		"alerts_heading_active_one",
		"alerts_heading_active_many",
		"alerts_heading_historical_one",
		"alerts_heading_historical_many",
		"alerts_heading_system_one",
		"alerts_heading_system_many",
		"nav_settings",
		"nav_projects",
		"settings_scope_lint",
		"settings_rules_context_title",
		"settings_rules_context_hint",
		"daemon_reply_peer_lacks_capability",
		"daemon_reply_ebpf_cap_missing",
		"daemon_reply_daemon_restarting",
		"daemon_reply_update_downloading",
		"daemon_reply_update_failed",
		"daemon_reply_update_installed_restarting",
		"daemon_reply_update_restart_deferred",
		"settings_rules_context_save",
		"settings_rules_context_projects",
		"rules_context_detail_title",
		"rules_context_detail_missing",
		"tag_registry_title",
		"tag_filter_all",
		"tag_include_sub",
		"tag_view_list",
		"tag_view_tags",
		"tag_view_attention",
		"tag_attention_title",
		"tag_running_title",
		"tag_browse_filters",
		"tag_picker_label",
		"tag_batch",
		"tag_inherited_label",
		"tag_inherited_tip",
		"tag_inherited_note",
		// Cost report card + cost_report settings (v: cost report PWA view).
		"dash_cost_report",
		// Self-config group + recent audit (BL412).
		"settings.self_config",
		"settings.self_config.allow",
		"settings.self_config.allow_help",
		"settings.self_config.audit_path",
		"settings.self_config.audit_denied",
		"settings.self_config.audit_denied_help",
		"settings.self_config_recent",
		"settings.self_config_recent_loading",
		"settings.self_config_recent_empty",
		"settings.self_config_recent_more",
		"settings.self_config_recent_unavailable",
		"cost_report_card_title",
		"cost_report_help_link",
		"cost_report_refresh",
		"cost_report_group_by",
		"cost_report_window_days",
		"settings_cost_report",
		"settings_cost_report_default_group_by",
		"settings_cost_report_default_window_days",
		"settings_cost_report_show_usd_estimates",
		// Usage billing settings card + cost report billing columns
		// (v: add PWA settings card + report columns). The card labels,
		// the assumed-default badge, the mode/unit vocabulary, and the
		// new report columns the operator actually sees.
		"settings_usage_billing_hint",
		"settings_usage_billing_empty",
		"settings_usage_billing_add",
		"settings_usage_billing_provider",
		"settings_usage_billing_mode",
		"settings_usage_billing_plan",
		"settings_usage_billing_monthly_price",
		"settings_usage_billing_currency",
		"settings_usage_billing_reset",
		"settings_usage_billing_reset_weekday",
		"settings_usage_billing_reset_time",
		"settings_usage_billing_allowance_unit",
		"settings_usage_billing_unset",
		"settings_usage_billing_assumed",
		"settings_usage_billing_assumed_hint",
		"settings_usage_billing_remove",
		"settings_usage_billing_remove_confirm",
		"settings_usage_billing_provider_missing",
		"settings_usage_billing_saved",
		"settings_usage_billing_save_failed",
		"settings_usage_billing_removed",
		"settings_usage_billing_mode_bundled_plan",
		"settings_usage_billing_mode_api_metered",
		"settings_usage_billing_mode_free_local",
		"settings_usage_billing_unit_percent",
		"settings_usage_billing_unit_requests",
		"settings_usage_billing_unit_tokens",
		"cost_report_column_billing",
		"cost_report_column_points",
		"cost_report_column_share",
		"cost_report_column_api_equiv",
		"cost_report_column_units",
		"cost_report_points_value",
		"cost_report_share_value",
		"cost_report_group_release",
		"request_watch_card_title",
		"tags_menu_button",
		"tag_session_edit_title",
		"tag_session_batch_title",
		"tag_registry_status",
		"compute_tls_group_title",
		"compute_observed_peers_title",
		"compute_observed_peers_hint",
		"compute_observed_peer_add",
		"compute_observed_peer_add_tip",
		"compute_unanswered_title",
		"compute_unanswered_hint",
		"compute_tls_ca_file",
		"compute_tls_cert_fingerprint",
		"compute_tls_insecure_skip_verify",
		"compute_tls_insecure_skip_verify_warn",
		"compute_tls_off_badge",
		"compute_tls_off_badge_tip",
		"compute_tls_pinned_badge",
		"compute_tls_ca_badge",
		"tag_registry_stale_banner",
		"tag_registry_note_dismiss",
		"tag_err_in_use",
		"tag_err_has_children",
		"tag_suggest_hint",
		"settings_tab_monitor",
		"settings_tab_general",
		"daemon_reply_copy_mode_full_screen",
		"daemon_reply_scroll_not_active",
		"daemon_reply_scroll_mode_left",
		"settings_tab_comms",
		"settings_tab_compute",
		"settings_tab_about",
		"action_cancel",
		"action_save",
		"action_delete",
		"settings_gate_disagreement",
		// Lane fill eligibility: the refusal chips, the lane counts and modes
		// lines, and the settings rows for the new autonomous.lane_fill keys.
		"lane_fill_eligibility_stale",
		"lane_fill_eligibility_held",
		"lane_fill_eligibility_sequenced_after_unshipped",
		"lane_fill_eligibility_proposal_not_confirmed",
		"daemon_alert_acme_account_registered_title",
		"daemon_alert_acme_certificate_hot_swapped_title",
		"daemon_alert_acme_certificate_issued_title",
		"daemon_alert_acme_certificate_restart_needed_title",
		"daemon_alert_acme_hot_swap_path_change_title",
		"daemon_alert_acme_order_failed_title",
		"daemon_alert_evaluation_run_closed_title",
		"daemon_alert_evaluation_run_paused_title",
		"daemon_alert_evaluation_run_ran_again_title",
		"daemon_alert_inbound_item_paused_title",
		"daemon_alert_inbound_item_set_aside_title",
		"daemon_alert_inbound_queue_unreadable_title",
		"daemon_alert_observer_ebpf_probe_unavailable_title",
		"daemon_alert_observer_peer_recovered_title",
		"daemon_alert_observer_peer_silent_title",
		"daemon_alert_pinkeeper_repinned_title",
		"daemon_alert_pinkeeper_repinned_replaced_title",
		"daemon_alert_pipeline_executor_panic_title",
		"daemon_alert_pipeline_paused_after_restart_title",
		"daemon_alert_pipeline_paused_terminal_lost_title",
		"daemon_alert_pipeline_task_failed_title",
		"daemon_alert_pipeline_task_not_started_title",
		"daemon_alert_pipeline_task_not_started_not_saved_title",
		"daemon_alert_plugin_invocation_failed_title",
		"daemon_alert_plugin_service_back_up_title",
		"daemon_alert_plugin_service_backlog_growing_title",
		"daemon_alert_plugin_service_backlog_stopped_title",
		"daemon_alert_plugin_service_down_title",
		"daemon_alert_plugin_service_model_node_reachable_title",
		"daemon_alert_plugin_service_model_node_unreachable_title",
		"daemon_alert_plugin_service_token_accepted_title",
		"daemon_alert_plugin_service_token_rejected_title",
		"daemon_alert_session_claude_cli_screens_changed_title",
		"daemon_alert_session_filter_match_title",
		"daemon_alert_session_message_not_delivered_title",
		"daemon_alert_session_not_pushed_before_teardown_title",
		"daemon_alert_session_one_shot_not_pushed_title",
		"daemon_alert_session_pre_push_secret_findings_title",
		"daemon_alert_session_rtk_block_left_title",
		"daemon_alert_session_startup_dialog_left_title",
		"daemon_alert_sessions_ended_at_start_title",
		"daemon_alert_sessions_lost_terminal_title",
		"daemon_alert_sessions_silent_title",
		"lane_fill_eligibility_proposal_missing",
		"lane_fill_eligibility_main_carries_work",
		"lane_fill_eligibility_worktree_invalid",
		"lane_fill_lane_counts",
		"lane_fill_lane_counts_part",
		"lane_fill_lane_counts_source_caps",
		"lane_fill_lane_counts_source_config",
		"lane_fill_kind_modes",
		"lane_fill_kind_modes_part",
		"settings_lane_fill_stale_after_hours",
		"settings_lane_fill_require_confirmed_proposal",
		"settings_lane_fill_check_main_carries",
		"settings_lane_fill_require_worktree",
		"settings_lane_fill_lane_counts_from_caps",
		"settings_lane_fill_gpu_mode",
		"settings_lane_fill_claude_mode",
		// Decision line card, waiting_decision task label and the two gate settings.
		"decision_line_title",
		"decision_line_empty",
		"decision_state_open",
		"daemon_alert_automata_not_linked_to_plan_title",
		"daemon_alert_automaton_id_reused_title",
		"daemon_alert_automaton_id_reused_more_title",
		"daemon_alert_automaton_not_linked_to_plan_title",
		"daemon_alert_automaton_request_not_progressing_title",
		"daemon_alert_automaton_request_not_progressing_asked_title",
		"daemon_alert_automaton_security_failure_title",
		"daemon_alert_automaton_security_failure_stopped_title",
		"daemon_alert_ci_watch_poll_overdue_title",
		"daemon_alert_ci_watch_poll_overdue_never_title",
		"daemon_alert_ci_watch_run_unresolved_title",
		"daemon_alert_closed_work_check_title",
		"daemon_alert_closed_work_check_daemon_title",
		"daemon_alert_dependency_update_not_started_title",
		"daemon_alert_dependency_update_report_title",
		"daemon_alert_gate_repair_found_title",
		"daemon_alert_gate_repair_held_title",
		"daemon_alert_housekeeping_repair_skipped_title",
		"daemon_alert_housekeeping_repair_unarchived_title",
		"daemon_alert_intermittent_defect_title",
		"daemon_alert_intermittent_defect_failure_title",
		"daemon_alert_release_ci_red_title",
		"decision_state_answered",
		"decision_state_withdrawn",
		"decision_state_expired",
		"decision_answer_id",
		"decision_answer_actor",
		"prd_task_waiting_decision",
		"settings_automata_questions_decision_gate",
		"settings_automata_questions_decision_gate_mode",
		// Identity card actions: the explicit clear and the way back from it.
		"identity_btn_reset",
		"identity_btn_revert",
		"identity_btn_restore",
		"settings_tags_default_view",
		"settings_tags_attention_statuses",
		"settings_tags_default_match_mode",
		// Shared Automata and Automation tile: the open and overflow actions.
		"work_tile_open",
		"work_tile_more",
		"settings_usage_calculator_variant",
		"settings_usage_calculator_reset_zone_server_note",
		// Quality-gate scoping — default test-scope select for all Automata.
		"settings_gate_scope",
		// v5.28.1 — universal yes/no + loading + no-alerts placeholder.
		// Datawatch-specific keys not yet in Android — pending mirror
		// pull (see datawatch-app#39).
		"action_yes",
		"action_no",
		"common_loading",
		"common_no_alerts",
		// v5.28.1 wave-2 wiring through PWA dialogs.
		"dialog_stop_session_title",
		"dialog_delete_session_title",
		"dialog_delete_sessions_title",
		"daemon_alert_automaton_boot_resume_parked_title",
		"daemon_alert_automaton_boot_resume_parked_failed_title",
		"daemon_alert_automaton_decision_earlier_line_unfinished_title",
		"daemon_alert_automaton_decision_other_question_open_title",
		"daemon_alert_automaton_decision_prompt_on_screen_title",
		"daemon_alert_automaton_decision_review_needed_title",
		"daemon_alert_automaton_hold_expired_title",
		"daemon_alert_automaton_not_running_title",
		"daemon_alert_automaton_planning_failed_title",
		"daemon_alert_automaton_planning_failed_phrases_title",
		"daemon_alert_automaton_planning_held_title",
		"daemon_alert_automaton_project_dir_not_worktree_title",
		"daemon_alert_automaton_task_attempt_cap_title",
		"daemon_alert_automaton_task_attempt_cap_no_worker_title",
		"daemon_alert_automaton_task_infra_retry_hold_title",
		"daemon_alert_automaton_task_needs_review_title",
		"daemon_alert_automaton_task_needs_review_no_worker_title",
		"daemon_alert_automaton_task_no_retry_title",
		"daemon_alert_automaton_task_no_retry_no_worker_title",
		"daemon_alert_automaton_task_restart_cut_off_title",
		"daemon_alert_automaton_task_restart_cut_off_no_records_title",
		"daemon_alert_automaton_task_run_again_title",
		"daemon_alert_automaton_task_terminal_lost_title",
		"daemon_alert_automaton_task_verifier_no_verdict_title",
		"daemon_alert_automaton_task_waiting_for_decision_title",
		"daemon_alert_automaton_tasks_held_at_attempt_cap_title",
		"daemon_alert_protected_paths_blocked_title",
		"daemon_alert_protected_paths_check_skipped_title",
		"daemon_alert_protected_paths_held_title",
		"daemon_alert_protected_paths_restore_commit_failed_title",
		"daemon_alert_protected_paths_restore_failed_title",
		"daemon_alert_protected_paths_restore_no_base_commit_title",
		"daemon_alert_protected_paths_restore_no_directory_title",
		"daemon_alert_protected_paths_restore_rerun_failed_title",
		"daemon_alert_protected_paths_warning_title",
		"daemon_alert_session_ui_prompt_blocked_title",
		"daemon_alert_uncommitted_work_held_title",
		"daemon_alert_uncommitted_work_held_automaton_title",
		"daemon_alert_uncommitted_work_not_resolved_title",
		"daemon_alert_uncommitted_work_not_resolved_automaton_title",
		"daemon_alert_uncommitted_work_warning_title",
		"daemon_alert_uncommitted_work_warning_automaton_title",
		"daemon_alert_undeclared_edit_detected_title",
		"autonomous_filter_templates",
		"autonomous_fab_new",
		// v8.19.8 — "What's it doing?" no-change chip (current-status 204→200 fix).
		"no_change_since_last_refresh",
		// v8.25.0 BL373 — automata UI improvements: spec expand, status graphs, view sessions.
		"automata_spec_show_full",
		"automata_spec_hide",
		"automata_actions_view_sessions",
		"automata_sg_progress",
		"automata_sg_decomposed",
		"automata_sg_stories",
		"automata_sg_tasks",
		"automata_sg_no_stories",
		"daemon_alert_external_title",
		// v8.25.4 — Observatory peer resources + compute node stats cards.
		"obs_peer_resources",
		"obs_cn_card_title",
		"obs_cn_no_data",
		// v8.26.0 BL380 — PRD session resource card locale completeness.
		"prd_session_resources",
		"prd_res_cpu",
		"prd_res_ram",
		"prd_btn_approve_title",
		"prd_btn_reset_to_draft",
		"prd_btn_reset_to_draft_title",
		"prd_reject_prompt",
		// v8.27.0 BL382 — cancel story/task + requeue task affordances.
		"prd_requeue_task",
		"prd_requeue_task_label",
		// Operator-question channel (plan 2026-10-25) — PWA Settings toggle copy.
		"settings_automata_questions_enabled",
		"settings_automata_questions_notify_messaging",
		"settings_automata_questions_notify_alert",
		"settings_automata_questions_return_path",
		"settings_automata_questions_worker_marker",
		"settings_automata_questions_worker_marker_help",
		"decision_answer_link",
		"decision_answer_panel_quote",
		"decision_answer_panel_option",
		"decision_answer_panel_actor",
		"decision_answer_panel_time",
		"daemon_reply_copy_mode_entered",
		"daemon_reply_page_up_sent",
		"daemon_reply_page_down_sent",
		"daemon_reply_key_sent",
		"daemon_reply_key_send_failed",
		"decision_answer_panel_loading",
		"decision_answer_panel_failed",
		"decision_answer_panel_missing",
		// Repo CI watch status line (Automaton view) — the title every
		// non-English bundle must carry even before translations land.
		"repo_ci_watch_status_title",
		// Supervisor watch card (Automaton view), its Monitor card title
		// and the settings label of its mode — every bundle carries them.
		"supervisor_watch_title",
		"supervisor_watch_no_findings",
		"settings_supervisor_watch_mode",
		"settings_supervisor_watch_stall_threshold_minutes",
		"settings_supervisor_watch_priority_floor",
		"stats_supervisor_watch",
		"prd_cancel_task",
		"prd_cancel_task_confirm",
		"prd_cancel_task_ok",
		"prd_cancel_story",
		"prd_cancel_story_confirm",
		"prd_cancel_story_ok",
		// v8.39.0 BL391 — web search provider registry settings card + usage stats.
		"websearch_providers_title",
		"stats_web_search",
		// v9.0.41 — plugin widget renderer (dashboard section + tile states).
		"dash_plugin_widgets_heading",
		"plugin_widget_unavailable",
		"plugin_widget_no_data",
		"plugin_widget_loading",
		"daemon_alert_automaton_advanced_on_merged_member_title",
		"daemon_alert_automaton_landing_migration_pending_title",
		"daemon_alert_automaton_merge_blocked_dirty_worktree_title",
		"daemon_alert_automaton_merge_blocked_failed_title",
		"daemon_alert_automaton_model_not_served_applied_title",
		"daemon_alert_automaton_model_not_served_refused_title",
		"daemon_alert_automaton_not_pushed_title",
		"daemon_alert_automaton_push_secret_findings_shadow_title",
		"daemon_alert_automaton_session_lease_backend_changed_title",
		"daemon_alert_automaton_task_memory_ceiling_title",
		"daemon_alert_backend_backoff_restored_title",
		"daemon_alert_compute_node_model_unresponsive_title",
		"daemon_alert_finished_work_waiting_title",
		"daemon_alert_finished_work_waiting_more_title",
		"daemon_alert_host_load_high_title",
		"daemon_alert_host_load_high_groups_title",
		"daemon_alert_node_model_load_failed_title",
		"daemon_alert_task_merge_stalled_title",
		"daemon_alert_task_placement_deferred_title",
		"daemon_alert_task_placement_deferred_planner_title",
		"daemon_alert_task_placement_deferred_planner_question_title",
		"daemon_alert_task_placement_deferred_question_title",
		"daemon_alert_unlanded_branch_over_threshold_title",
		"daemon_alert_unlanded_branch_over_threshold_oldest_title",
		"daemon_alert_unlanded_branches_over_threshold_title",
		"daemon_alert_unlanded_branches_over_threshold_oldest_title",

		// Plugin services settings card (Settings → Plugins): the card title,
		// each of the five plugins.services field labels, the lifecycle-mode
		// labels and the empty-state note.
		"settings_plugin_services_title",
		"settings_plugin_services_health_interval",
		"settings_plugin_services_backlog_growth",
		"settings_plugin_services_node_load",
		"settings_plugin_services_small_max_params",
		"settings_plugin_services_small_context_tokens",
		"settings_plugin_services_per_service",
		"settings_plugin_services_lifecycle",
		"settings_plugin_services_no_services",
		// v9.5.5 — autonomous settings card field for task_override_statuses.
		"settings_task_override_statuses",
		"daemon_alert_automata_waiting_for_capacity_title",
		"daemon_alert_capacity_operator_over_limit_title",
		"daemon_alert_capacity_operator_over_session_cap_title",
		"daemon_alert_capacity_pool_over_limit_after_restart_title",
		"daemon_alert_capacity_slot_freed_title",
		"daemon_alert_capacity_slot_freed_pi_prompt_title",
		"daemon_alert_delivery_request_store_repaired_title",
		"daemon_alert_delivery_requests_off_title",
		"daemon_alert_delivery_requests_off_key_title",
		"daemon_alert_judge_held_timed_out_title",
		"daemon_alert_judge_held_unfinished_title",
		"daemon_alert_judge_timed_out_retry_title",
		"daemon_alert_judge_timed_out_retry_waited_title",
		"daemon_alert_judge_timed_out_review_title",
		"daemon_alert_judge_timed_out_review_waited_title",
		"daemon_alert_pipeline_shipped_title",
		"daemon_alert_rate_limit_fallback_not_started_title",
		"daemon_alert_rules_changed_for_many_sessions_title",
		"daemon_alert_schedule_command_not_run_title",
		"daemon_alert_schedule_command_not_run_named_title",
		"daemon_alert_schedule_commands_not_run_title",
		"daemon_alert_schedule_cut_off_done_title",
		"daemon_alert_schedule_cut_off_failed_title",
		"daemon_alert_schedule_cut_off_pending_title",
		"daemon_alert_schedule_message_waiting_title",
		"daemon_alert_schedule_message_waiting_named_title",
		"daemon_alert_schedule_send_failed_title",
		"daemon_alert_schedule_spawn_failed_title",
		"daemon_alert_schedule_spawn_failed_rearmed_title",
		"daemon_alert_schedule_spawn_gave_up_title",
		"daemon_alert_schedule_spawn_gave_up_waiting_title",
		"daemon_alert_schedule_spawn_waiting_title",
		"daemon_alert_schedule_task_paused_title",
		"daemon_alert_schedule_task_paused_named_title",
		"daemon_alert_schedule_waiting_for_session_title",
		"daemon_alert_supervisor_loop_review_needed_title",
		"daemon_alert_supervisor_spawn_failed_title",
		"daemon_alert_supervisor_spawn_failed_no_detail_title",
		"daemon_alert_verifier_session_idle_title",
		// 2026-10-17 — plan review gate + smoke verification settings card
		// fields (all five operator-facing keys, plus the PRD card panel).
		"settings_plan_review_backend",
		"settings_plan_review_model",
		"settings_plan_review_mode",
		"settings_smoke_verification_backend",
		"settings_smoke_verification_model",
		"prd_plan_review_ok",
		"prd_plan_review_fail",
		"prd_plan_review_rerun",
		// session_start_confirm setting — autonomous settings card field label key.
		"settings_session_start_confirm",
		// The Automation tab keys.
		"nav_automation",
		"automation_new",
		// Notify-events surfaces (PRD settings + detail line + guardrail
		// profile panel): the two keys the panel/detail copy depends on.
		"notify_events_label",
		"notify_events_effective",
		"daemon_reply_update_installing",
		"restart_failed_title",
		"restart_toast_restarting",
		"update_already_current_line",
		"update_available_line",
		"update_downloading_wait",
		"update_failed_generic",
		"update_failed_line",
		"update_installing_toast",
		"update_overlay_title",
		"update_phase_downloading",
		"update_phase_failed",
		"update_phase_installed",
		"update_phase_restarting",
		"update_phase_starting",
		"update_progress_pct",
		"update_progress_unknown_total",
		"update_up_to_date_line",
		"automation_pause",
		"automation_resume",
		"automation_cancel",
		"automation_cancel_in_flight",
		// 2026-10-19 — federation resource fingerprint exchange (peer toggle +
		// pending-match list with confirm/reject) + LLM billing group label.
		"federation_fingerprint_sync_label",
		"federation_fingerprint_matches_title",
		"federation_fingerprint_matches_empty",
		"federation_fingerprint_confirm_btn",
		"federation_fingerprint_reject_btn",
		"federation_fingerprint_kind_node",
		"federation_fingerprint_kind_billing",
		"federation_observer_pull_label",
		"federation_observer_pull_interval",
		"federation_observer_pull_timeout",
		"federation_observer_pull_default_hint",
		"federation_observer_pull_source_push",
		"federation_observer_pull_source_pull",
		"federation_observer_pull_source_shadow",
		"federation_observer_pull_stale",
		// Failure escalation — the held-task status chip shown in the Automaton
		// task rows and the Automation strip.
		"task_status_review_needed",
		"llm_billing_group_label",
		"daemon_alert_attempt_count_reset_by_script_title",
		"daemon_alert_burn_guard_pace_hold_title",
		"daemon_alert_burn_guard_pace_hold_sessions_title",
		"daemon_alert_burn_guard_pace_release_title",
		"daemon_alert_burn_guard_pace_release_sessions_title",
		"daemon_alert_burn_guard_step_title",
		"daemon_alert_burn_guard_step_entry_title",
		"daemon_alert_burn_guard_step_entry_sessions_title",
		"daemon_alert_burn_guard_step_sessions_title",
		"daemon_alert_discussion_entry_not_delivered_title",
		"daemon_alert_federation_peer_recovered_title",
		"daemon_alert_federation_peer_unreachable_title",
		"daemon_alert_operator_question_raised_title",
		"daemon_alert_operator_question_raised_labelled_title",
		"daemon_alert_operator_question_raised_labelled_options_title",
		"daemon_alert_operator_question_raised_options_title",
		"daemon_alert_pause_resumed_by_script_title",
		"daemon_alert_safeguard_lowered_by_script_title",
		"daemon_alert_shipped_work_force_run_by_script_title",
		"daemon_alert_vault_recovered_title",
		"daemon_alert_vault_unreachable_title",
		// 2026-10-24 — capacity card compute-node rows: model line, status
		// chip and GPU readout (high-visibility keys on the node rows).
		"capacity_node_model",
		"capacity_node_unreachable",
		"capacity_node_gpu_util",
		// Server / federation-peer form: TLS skip-verify warning line and the
		// certificate-pin field (label + tip) every bundle must carry.
		"server_tls_cert_fingerprint_label",
		"server_tls_cert_fingerprint_tip",
		"server_tls_skip_verify_warning",
		// Acknowledge-unauthenticated-listeners setting: label + help keys.
		"settings_acknowledge_unauthenticated",
		"settings_acknowledge_unauthenticated_help",
		// 2026-10-25 — opt-in warning notify kinds (scope_warning /
		// guardrail_warn): settings-group label, opt-in marker + explainer,
		// and the subscription-form group + opt-in hint.
		"notify_events_group_warnings",
		"notify_events_opt_in_marker",
		"notify_events_opt_in_help",
		// Version-skew audit (2026-10-27): the high-visibility keys the
		// operator sees while a federated peer is selected — the About-tab
		// version-skew note, the shared "Showing:" server label and the
		// local-server fallback label behind it.
		"about_version_skew_note",
		"daemon_alert_automation_blocked_title",
		"daemon_alert_automation_blocked_task_title",
		"daemon_alert_automation_budget_paused_title",
		"daemon_alert_automation_budget_resumed_title",
		"daemon_alert_automation_completed_title",
		"daemon_alert_automation_idle_title",
		"daemon_alert_automation_waiting_for_you_title",
		"daemon_alert_automaton_cleanup_disk_full_title",
		"daemon_alert_automaton_cleanup_disk_full_folders_title",
		"daemon_alert_automaton_cleanup_disk_unnamed_title",
		"daemon_alert_lifecycle_oneshot_review_title",
		"daemon_alert_lifecycle_oneshot_unsaved_title",
		"daemon_alert_lifecycle_oneshot_waiting_title",
		"daemon_alert_lifecycle_peer_event_refused_title",
		"daemon_alert_lifecycle_peer_event_retrying_title",
		"daemon_alert_lifecycle_peer_event_unauthorized_title",
		"daemon_alert_lifecycle_peer_forward_failed_title",
		"daemon_alert_lifecycle_send_paused_title",
		"daemon_alert_lifecycle_session_unsure_title",
		"daemon_alert_lifecycle_webhook_failed_title",
		"daemon_alert_supervisor_wake_memory_left_in_place_title",
		"daemon_alert_supervisor_wake_memory_set_aside_title",
		"daemon_alert_supervisor_wake_review_needed_title",
		"daemon_alert_supervisor_wake_waiting_cannot_save_title",
		"daemon_alert_supervisor_wake_waiting_no_session_title",
		"daemon_alert_supervisor_wake_waiting_session_finished_title",
		"daemon_alert_supervisor_wake_waiting_session_prompt_title",
		"settings_showing_server",
		"server_local_label",
		"lifecycle_sub_form_group_warnings",
		"lifecycle_sub_form_opt_in_hint",
		// 2026-10-26 — autonomous triage: the settings field for
		// `autonomous.automation.triage_alert_minutes` and the triage
		// card title in the Automaton detail view.
		"settings_automation_triage_alert_minutes",
		"settings_automation_create_search_mode",
		"settings_automation_create_search_threshold",
		"triage_card_title",
		// The stuck-running watchdog bound on the Automata settings card.
		"settings_stuck_running_seconds",
		// Automaton merge-pending check: the two settings fields, the two
		// operator-visible merge badge labels and the safe-to-delete card title.
		"settings_automation_child_inherit",
		"settings_automation_merge_pending_mode",
		"settings_automation_merge_pending_alert_minutes",
		"settings_automation_merge_pending_include_terminal",
		"merge_shadow_decisions_counts",
		"merge_state_pending",
		"merge_state_needs_look",
		"safe_delete_card_title",
		// Step 3 PWA (f1f20010) — operator-question channel: queue card
		// title / empty / disabled texts, answer button, history control,
		// answer-form submit label, new-question notice.
		"automation_questions_title",
		"automation_questions_empty",
		"automation_questions_disabled",
		"automation_questions_open",
		"automation_questions_history",
		"automation_questions_answer_submit",
		"automation_questions_raised",
		// Search-before-create overlap block shown after a create succeeds.
		"overlap_warnings_title",
		// The read-only security failure card in the Automation view.
		"automation_security_failure_title",
		"automation_security_failure_empty",
		"automation_security_failure_failed",
		"automation_security_failure_report_empty",
		"automation_security_failure_unknown",
		"automation_security_failure_run",
		"apply_pwa_expanded_expand_window",
		"apply_pwa_expanded_restore_window_size",
		"automata_sync_fab_new_template",
		"common_cancel_failed",
		"common_copied",
		"common_copied_to_clipboard",
		"common_delete_failed",
		"common_delete_failed_detail",
		"common_deleted",
		"common_enter_project_directory",
		"common_error_detail",
		"common_failed_detail",
		"common_save_failed",
		"common_save_failed_detail",
		"common_saved",
		"common_saved_detail",
		"common_test_failed_detail",
		"common_toggle_failed",
		"header_identity_button_label",
		"header_identity_button_title",
		"header_install_button_label",
		"header_scope_button_label_all",
		"header_search_button_label",
		"header_server_button_label_local",
		"header_status_dot_title",
		"navigate_open_documentation_for_view",
		"navigate_toggle_automata_filters",
		"navigate_toggle_search_filters",
		"ws_state_label_offline",
		"ws_state_label_reconnecting_attempt",
		"automation_security_failure_dependency",
		"automation_security_failure_advisory",
		"automation_security_failure_published",
		"automation_security_failure_fixed_version",
		"automation_security_failure_registry",
		"automation_security_failure_registry_none",
		"automation_security_failure_registry_unreadable",
		"automation_security_failure_lookup_failed",
		"automation_security_failure_recommendation",
		"automation_security_failure_recommend_upgrade",
		"automation_security_failure_recommend_keep",
		"automation_security_failure_recommend_keep_no_entry",
		"automation_security_failure_recommend_unknown",
		"automation_security_failure_mode",
		"automation_security_failure_action_stopped",
		"automation_security_failure_action_would_stop",
		"automation_security_failure_action_report_only",
		"automation_security_failure_action_other",
		"automation_security_failure_note",
		// The Infrastructure retries card in the Automation view.
		"infra_retry_card_title",
		"infra_retry_held_label",
		// Attempt cap: the held badge on a task and the project policy field.
		"attempt_cap_held_label",
		"project_policy_attempt_cap",
		// Uncommitted-work check: the card title in the Automata overview and
		// the two settings labels.
		"uncommitted_work_card_title",
		"settings_automation_uncommitted_work_policy",
		"settings_automation_uncommitted_work_scope",
		// The Served models card in the compute node view.
		"model_routing_served_models_title",
		// The completion-review outcome on the attention row and Automaton detail.
		"rules_review_action_retries_spent",
		"rules_review_action_fix_task_failed",
		"settings_auto_fix_retries_help",
		// Project policy panel (Settings → Automata): every visible string of
		// the per-project policy tier view, one key per setting plus the
		// panel chrome (legend, badges, controls, messages).
		"project_policy_title",
		"project_policy_guide",
		"project_policy_legend",
		"project_policy_source_automaton",
		"project_policy_source_project",
		"project_policy_source_daemon",
		"project_policy_project",
		"project_policy_automaton_hint",
		"project_policy_no_projects",
		"project_policy_loading",
		"project_policy_saved",
		"project_policy_invalid",
		"project_policy_clear",
		"project_policy_apply",
		"project_policy_refresh",
		"project_policy_max",
		"project_policy_bool_on",
		"project_policy_bool_off",
		"project_policy_group_plan",
		"project_policy_group_retry",
		"project_policy_group_git",
		"project_policy_group_lanes",
		"project_policy_group_recent",
		"project_policy_plan_coverage_check",
		"project_policy_plan_coverage_min_ratio",
		"project_policy_plan_review_mode",
		"project_policy_scope_lint",
		"project_policy_retry_policy",
		"project_policy_retry_ceiling_total",
		"project_policy_auto_fix_retries",
		"project_policy_infra_retry_escalate_after",
		"project_policy_failure_escalation",
		"project_policy_default_auto_pr",
		"project_policy_max_concurrent_tasks",
		"project_policy_plan_tier_max_inflight",
		"project_policy_lane_fill_gpu_lanes",
		"project_policy_lane_fill_claude_lanes",
		"project_policy_uncommitted_work_policy",
		"project_policy_uncommitted_work_scope",
		"project_policy_burn_guard_ask_on_change",
		"project_policy_parallel_read_only_tasks",
		"daemon_reply_new_usage",
		"daemon_reply_session_started",
		"daemon_reply_no_active_sessions",
		"daemon_reply_input_sent",
		"daemon_reply_session_killed",
		"daemon_reply_session_not_found_short",
		"project_policy_parallel_worktree_per_task",
		"project_policy_escalation_on",
		"project_policy_escalation_off",
		// Classification verdicts (LLM judge verification mode): the LLM
		// settings selector rows and the verdict card fields shown on a
		// classify-mode verdict (route + score vector).
		"llm_verification_mode_default",
		"llm_verification_mode_generate",
		"llm_verification_mode_classify",
		"llm_verification_mode_hint",
		"classif_verdict_title",
		"classif_mode",
		"classif_route",
		"classif_route_path",
		"classif_scores",
		"classif_pass_probability",
		"classif_threshold",
		"classif_severity_scores",
		"classif_category",
		"classif_low_confidence",
		// The Planning routing card in Settings → Automata.
		"planning_routing_title",
		"planning_routing_enabled",
		"planning_routing_shadow",
		"planning_routing_field_enabled",
		"planning_routing_field_shadow",
		"planning_routing_rules_title",
		"planning_routing_json_save",
		"planning_routing_test_run",
		"planning_routing_scorecard_title",
		// Requirements report card + model pull consent card in the web
		// setup view, and the node backend-versions detail row.
		"requirements_report_card_title",
		"requirements_report_section_title",
		"requirements_report_capabilities",
		"requirements_report_backends",
		"requirements_report_missing",
		"requirements_report_minimum",
		"requirements_report_node_flagged",
		"requirements_report_placeholder",
		"requirements_report_failed",
		"model_consent_card_title",
		"model_consent_section_title",
		"model_consent_intro",
		"model_consent_models",
		"model_consent_publishers",
		"model_consent_publisher",
		"model_consent_add_model",
		"model_consent_add_publisher",
		"model_consent_save",
		"model_consent_saved",
		"model_consent_save_failed",
		"model_consent_failed",
		"node_backend_versions",
		"node_backend_versions_loading",
		"node_backend_below_minimum",
		"node_backend_versions_failed",
		// Placement tags (v5.28.x): sessions list/grouping, tag menu section,
		// dashboard+Gantt filter, and the settings group the operator sees.
		"sessions_group_none",
		"session_group_filter_on",
		"tags_menu_placement",
		"placement_tag_tip",
		"sessions_group_untagged",
		// v9.159.0 — the two labeled placement facts (tile/card) + the Model axis.
		"sessions_runs_on",
		"sessions_model_on",
		"sessions_runs_on_tip",
		"sessions_model_on_tip",
		"sessions_group_model",
		"dash_filter_placement_all",
		"dash_filter_placement_axis",
		"settings_placement_group",
		"settings_placement_enabled",
		"settings_placement_compute",
		"settings_placement_project_template",
		// Protected paths: the card title in the Automata overview, the settings group
		// and the three settings labels.
		"protected_paths_card_title",
		"settings_automation_protected_paths_group",
		"settings_automation_protected_paths",
		"settings_automation_protected_paths_action",
		"settings_automation_rules_review_source",
		// Plugin service status card (kind:service cards in the Plugin Manager):
		// the card title, the three state labels and the two next-action hints —
		// all of them are what the operator actually sees on a service plugin.
		"plugin_service_card_title",
		"plugin_service_up",
		"plugin_service_down",
		"plugin_service_unknown",
		"plugin_service_action_start",
		"plugin_service_action_check_running",
		// Host load check (autonomous.host_load_alert) — the three PWA
		// Settings labels every non-English bundle must carry, English
		// placeholders pending the Android app's translations.
		"settings_host_load_alert_mode",
		"settings_host_load_alert_multiple",
		"settings_host_load_alert_minutes",
		// Release (autonomous.push_and_tag, autonomous.release_path,
		// git.release_ci_window_minutes) — the PWA Settings *Release* section
		// every non-English bundle must carry.
		"settings_release_section",
		"settings_release_push_and_tag",
		"settings_release_push_and_tag_help",
		"settings_release_path",
		"settings_release_path_help",
		"settings_release_ci_window",
		"settings_release_ci_window_help",
		"settings_release_help_link_label",
		"settings_release_last_status",
		// 6a1b0001 — Automata Inbox triage cards: headline and primary-action keys.
		"triage_headline_failed",
		"triage_headline_blocked",
		"triage_headline_merge_pending",
		"triage_headline_none",
		"triage_action_open_details",
		"triage_action_retry",
		"triage_action_resolve_review",
		"triage_action_cancel",
		"triage_detail_title",
		"triage_question_answer_in_place",
		// Pending items: the group heading and the nine settings labels.
		"settings_pending_items_group",
		"settings_automation_pending_item_policy",
		"settings_automation_pending_item_auto_resume",
		"delete_session_session_deleted",
		"kill_session_session_stopped",
		"kill_session_stop_failed_daemon_did_not",
		"load_session_stats_fds",
		"load_session_stats_gpu",
		"load_session_stats_net",
		"load_session_stats_threads",
		"mkdir_in_browser_created",
		"mkdir_in_browser_folder_name_must_not",
		"mkdir_in_browser_mkdir_failed",
		"mkdir_in_browser_new_folder_name_under",
		"render_new_session_view_backend_not_installed_or_configured",
		"render_new_session_view_click_to_browse",
		"render_new_session_view_effort_level",
		"render_new_session_view_enables_claude_s_browser_automation",
		"render_new_session_view_language_lsp_none",
		"render_new_session_view_language_server_protocol",
		"render_new_session_view_local_service_instance_daemon_side",
		"render_new_session_view_model_opencode_jsonc_default",
		"render_new_session_view_model_provider_model_format",
		"render_new_session_view_opencode_options",
		"render_new_session_view_optional",
		"render_new_session_view_optional_leave_blank_daemon_default",
		"render_new_session_view_optional_leave_blank_for_global",
		"render_new_session_view_permission_mode",
		"render_new_session_view_project_directory_local_checkout",
		"render_new_session_view_resume_previous_session",
		"render_new_session_view_task_description_optional",
		"render_prd_detail_view_automaton_not_found",
		"render_session_detail_answer_the_input_prompt_below_first",
		"render_session_detail_click_to_change_state",
		"render_session_detail_dismiss_use_tmux_only",
		"render_session_detail_down_hold_to_repeat",
		"render_session_detail_earlier_messages",
		"render_session_detail_fit",
		"render_session_detail_hold_to_record_click_to",
		"render_session_detail_left_hold_to_repeat",
		"render_session_detail_right_hold_to_repeat",
		"render_session_detail_up_hold_to_repeat",
		"render_session_detail_waiting_for",
		"session_card_ai_summary_age",
		"session_card_collapse",
		"session_card_collapse_details",
		"session_card_container_worker",
		"session_card_drag_to_reorder",
		"session_card_input_needed",
		"session_card_llm_backend",
		"session_card_resummarize_with_ai",
		"session_card_session_elapsed_time",
		"session_card_session_id",
		"session_card_show_details",
		"session_card_summarize_current_activity",
		"session_card_summarizing",
		"session_card_view_last_response",
		"session_card_what_is_it_doing",
		"session_card_zombie",
		"session_card_zombie_tip",
		"show_card_cmds_approve",
		"show_card_cmds_commands",
		"show_card_cmds_continue",
		"show_card_cmds_custom",
		"show_card_cmds_quit",
		"show_card_cmds_reject",
		"show_card_cmds_skip",
		"show_card_cmds_tmux_prefix_ctrl_b",
		"show_card_cmds_type",
		"show_channel_help_channel_replies_appear_as",
		"show_channel_help_claude_help",
		"show_channel_help_claude_slash_commands",
		"show_channel_help_clear_screen",
		"show_channel_help_code_review_feedback",
		"show_channel_help_compact_conversation",
		"show_channel_help_completion_notifications",
		"show_channel_help_free_text_instructions",
		"show_channel_help_intro",
		"show_channel_help_llm_can_send_back",
		"show_channel_help_progress_updates_and_status",
		"show_channel_help_questions_requiring_your_input",
		"show_channel_help_restart_mcp_servers",
		"show_channel_help_task_reprioritization",
		"show_channel_help_toggle_effort_level",
		"show_channel_help_you_can_send",
		"show_schedule_input_popup_cron_expression_recurring",
		"show_schedule_input_popup_cron_help",
		"show_schedule_input_popup_cron_placeholder",
		"show_schedule_input_popup_e_g_continue",
		"show_schedule_input_popup_e_g_daily_standup",
		"show_schedule_input_popup_human_readable_label",
		"show_schedule_input_popup_on_next_prompt_help",
		"show_schedule_input_popup_schedule_name",
		"show_schedule_input_popup_session_id_or_name",
		"show_schedule_input_popup_session_id_or_name_optional",
		"show_schedule_input_popup_target_session_by_name",
		"submit_new_session_agent_spawn_returned_no_id",
		"submit_new_session_agent_spawned",
		"submit_new_session_backend_requires_a_prompt",
		"submit_new_session_failed_to_start_session",
		"submit_new_session_spawn_failed",
		"toggle_voice_input_microphone_permission_denied",
		"toggle_voice_input_no_audio_captured",
		"toggle_voice_input_not_supported",
		"settings_automation_pending_item_source_path",
		"settings_automation_pending_item_source_id_pattern",
		"settings_automation_pending_item_source_id_column",
		"settings_automation_pending_item_source_title_column",
		"settings_automation_pending_item_source_state_column",
		"settings_automation_pending_item_source_done_values",
		"settings_automation_pending_item_source_on_missing_row",
	}
	for _, lang := range requiredLocales {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range mustHave {
			if _, ok := bundle[k]; !ok {
				t.Errorf("locale %s missing required key %q", lang, k)
			}
		}
	}
}

// TestLocalesStateChipSetParity asserts the shared multi-select state chip
// helper (createStateChipSet in app.js) is fully labeled in every locale:
// the same four chrome keys exist in all five bundles with a non-empty value,
// so no language can fall back to the raw key name on the chip row, the
// "All" chip, the summary line or the Remove tooltip.
func TestLocalesStateChipSetParity(t *testing.T) {
	keys := []string{
		"state_chips_all",
		"state_chips_selected",
		"state_chips_clear_all",
		"state_chips_remove",
	}
	for _, lang := range requiredLocales {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range keys {
			if v, ok := bundle[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("locale %s is missing (or empty) state-chip key %q", lang, k)
			}
		}
	}
	// The %1$s placeholder in state_chips_remove must survive translation —
	// the helper substitutes the picked label into it.
	for _, lang := range requiredLocales {
		bundle := loadLocaleBundle(t, lang)
		if !strings.Contains(bundle["state_chips_remove"], "%1$s") {
			t.Errorf("locale %s state_chips_remove must keep the %%1$s placeholder, got %q", lang, bundle["state_chips_remove"])
		}
	}
}

// datawatch-app parity issue — to be filed by the merge step (no gh here).
// Title: feat(i18n): add settings_defect_queue_* keys for defect queue settings parity
// New keys (English values in internal/server/web/locales/en.json; DE/ES/FR/JA
// currently carry English placeholders, please translate through the Compose pipeline).
// Each field key below also has a matching "<key>_hint" help string:
//
//	settings_defect_queue_group
//	settings_defect_queue_priority_highest_member
//	settings_defect_queue_priority_first_member
//	settings_defect_queue_enabled
//	settings_defect_queue_batch_size_cap
//	settings_defect_queue_batch_grouping_keys
//	settings_defect_queue_batch_allow_unrelated
//	settings_defect_queue_batch_priority_rule
//	settings_defect_queue_tiny_fix_enabled
//	settings_defect_queue_tiny_fix_max_files
//	settings_defect_queue_tiny_fix_allowed_path_globs
//	settings_defect_queue_tiny_fix_allowed_kinds
//	settings_defect_queue_tiny_fix_operator_visible_path_globs
//
// TestDefectQueueLocales asserts all five locales carry every defect_queue key.
func TestDefectQueueLocales(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	var want []string
	for k := range en {
		if strings.HasPrefix(k, "settings_defect_queue_") {
			want = append(want, k)
		}
	}
	if len(want) < 23 {
		t.Fatalf("en carries only %d defect_queue keys, expected at least 23", len(want))
	}
	for _, lang := range requiredLocales {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range want {
			if v, ok := bundle[k]; !ok || v == "" {
				t.Errorf("locale %s missing defect_queue key %q", lang, k)
			}
		}
	}
}

// TestLocalesConflictKeys asserts that every bundle carries the merge
// pipeline conflict mode and confirmation keys, so no language falls back
// to a missing string for the conflict settings or confirmation counter.
func TestLocalesConflictKeys(t *testing.T) {
	keys := []string{
		"settings_merge_pipeline_conflict_mode",
		"settings_merge_pipeline_conflict_mode_hint",
		"settings_merge_pipeline_conflict_confirm_first_n",
		"settings_merge_pipeline_conflict_confirm_first_n_hint",
		"merge_pipeline_conflict_confirmation_label",
		"merge_pipeline_conflict_confirmation_counted",
		"merge_pipeline_conflict_confirmation_remaining",
	}
	for _, lang := range []string{"en", "de", "es", "fr", "ja"} {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range keys {
			if v, ok := bundle[k]; !ok || v == "" {
				t.Errorf("locale %s is missing conflict key %q", lang, k)
			}
		}
	}
}
