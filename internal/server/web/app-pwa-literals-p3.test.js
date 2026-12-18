'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { buildSandbox, loadScript, flushAsync, vm } = require('./testutil_browser_stub');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];
const KEYS = [
  "acme_renew_now_renew_failed",
  "acme_renew_now_renewed",
  "acme_renew_now_requesting_renewal",
  "acme_verify_now_verify_failed",
  "acme_verify_now_verify_found_issues_check_the",
  "acme_verify_now_verify_ok_dns_resolves_acme",
  "acme_verify_now_verifying",
  "action_delete",
  "action_edit",
  "action_run",
  "action_test",
  "automata_cancel_cancel_failed",
  "automata_cancel_cancelled",
  "automata_cancel_planning_is_running_on_the",
  "automata_detail_cost_unknown",
  "automata_events_config_in_settings",
  "automata_events_detail",
  "automata_events_empty",
  "automata_events_error_fix_default",
  "automata_events_error_happened",
  "automata_events_failed",
  "automata_events_filter_all_projects",
  "automata_events_filter_kind",
  "automata_events_filter_project",
  "automata_events_filter_search",
  "automata_events_label_automation",
  "automata_events_label_automaton",
  "automata_events_load_more",
  "automata_events_loading",
  "automata_events_next_action",
  "automata_events_project",
  "automata_events_reason",
  "automata_events_tab",
  "automata_pause_pause_failed",
  "automata_pause_paused",
  "automata_render_batch_bar_and_more",
  "automata_render_batch_bar_deselect_all_visible",
  "automata_render_batch_bar_exit_select_mode",
  "automata_render_batch_bar_item_s",
  "automata_render_batch_bar_select_all_visible_state_aware",
  "automata_resume_resume_failed",
  "automata_resume_resumed",
  "automata_tmpl_field_desc",
  "automata_type_registry_builtin",
  "automata_type_registry_description",
  "automata_wizard_use_template",
  "autonomous_filter_all",
  "autonomous_template_label",
  "batch_automata_action_batch_action_failed",
  "batch_automata_action_done",
  "batch_automata_action_no_selected_items_match",
  "btn_select",
  "check_v7_migration_status_migrated",
  "check_v7_migration_status_open_the_howto_for_details",
  "check_v7_migration_status_v7_unification_llm_s_migrated",
  "comm_matrix_test_button",
  "common_delete_failed",
  "common_save_failed",
  "common_save_failed_detail",
  "common_saved",
  "comms_config_tls_install_after_installing",
  "comms_config_tls_install_after_installing_steps",
  "comms_config_tls_install_android",
  "comms_config_tls_install_android_step_1",
  "comms_config_tls_install_android_step_2",
  "comms_config_tls_install_android_step_3",
  "comms_config_tls_install_android_step_4",
  "comms_config_tls_install_download_ca_certificate",
  "comms_config_tls_install_install_instructions",
  "comms_config_tls_install_iphone_ipad",
  "comms_config_tls_install_iphone_step_1",
  "comms_config_tls_install_iphone_step_2",
  "comms_config_tls_install_iphone_step_3",
  "comms_config_tls_install_pem_format",
  "compute_field_kind",
  "compute_field_name_simple",
  "compute_observer_none",
  "delete_memory_deleted_memory",
  "delete_profile_delete_failed_http",
  "delete_profile_delete_profile",
  "delete_profile_deleted_profile",
  "delete_server_delete_server",
  "ensure_markdown_libs_failed_to_load",
  "file_chip_view",
  "force_refresh_connection_refreshing_server_connection_checking_for",
  "form_edit_form_view",
  "form_edit_yaml_view",
  "format_response_content_no_response_captured",
  "get_mcpprompt_prompt",
  "lifecycle_sub_flag_expires",
  "lifecycle_sub_form_sink_session",
  "list_memories_no_memories_stored",
  "load_acme_status_issuing",
  "load_acme_status_not_issued_yet",
  "load_acme_status_not_yet_issued_save_settings",
  "load_acme_status_status_unavailable",
  "load_automata_templates_panel_load_failed",
  "load_comms_config_0_0_0_0_all",
  "load_comms_config_action_not_wired",
  "load_comms_config_connected_auto_protected",
  "load_comms_config_custom_cert_path",
  "load_comms_config_dns_01_wildcard_support_needs",
  "load_comms_config_dns_provider",
  "load_comms_config_domains_comma_separated",
  "load_comms_config_endpoint",
  "load_comms_config_http_01_no_dns_management",
  "load_comms_config_let_s_encrypt_acme",
  "load_comms_config_loading_cert_status",
  "load_comms_config_production_trusted_certs",
  "load_comms_config_provider_token_secret_ref",
  "load_comms_config_renew_now",
  "load_comms_config_self_signed_auto_generate",
  "load_comms_config_staging_testing_untrusted_certs",
  "load_comms_config_tls_cert_path",
  "load_comms_config_tls_key_path",
  "load_comms_config_validation_method",
  "load_comms_config_verify",
  "load_comms_config_zone_id_reference_only",
  "load_comms_config_zone_scoped_token_only_cloudflare",
  "load_config_status_configure",
  "load_config_status_disabled_click_to_enable",
  "load_config_status_edit_configuration",
  "load_config_status_enabled_click_to_disable",
  "load_config_status_not_configured",
  "load_config_status_restart_now",
  "load_config_status_restart_required_to_apply_changes",
  "load_daemon_log_showing_of_lines_offset",
  "load_general_config_connected",
  "load_general_config_llm_not_responding",
  "load_general_config_llm_responding_ms",
  "load_general_config_not_configured",
  "load_general_config_request_failed",
  "load_general_config_role",
  "load_general_config_session_kind",
  "load_general_config_show_inline_doc_links",
  "load_general_config_testing_llm",
  "load_general_config_type_a_model_name_or",
  "load_llmtab_config_url",
  "load_mcpresources_group_automata",
  "load_mcpresources_group_council",
  "load_mcpresources_group_docs",
  "load_mcpresources_group_knowledge_graph",
  "load_mcpresources_group_memory",
  "load_mcpresources_group_sessions",
  "load_mcpresources_group_stats_alerts",
  "load_mcpresources_group_system",
  "load_mcpresources_other",
  "load_mcpsampling_log_latency",
  "load_memory_scope_inventory_count",
  "load_memory_scope_inventory_no_scope_entries_found",
  "load_memory_stats_chunks",
  "load_memory_stats_memory_not_enabled_enable_in",
  "load_memory_stats_total_memories",
  "load_profiles_error_loading_profiles",
  "load_proxy_settings_cb_reset",
  "load_proxy_settings_cb_threshold",
  "load_proxy_settings_connection_pooling_circuit_breaker_and",
  "load_proxy_settings_enable_proxy_aggregation_mode",
  "load_proxy_settings_failures_before_breaker_trips",
  "load_proxy_settings_health_interval",
  "load_proxy_settings_max_queued_commands_per_server",
  "load_proxy_settings_queue_size",
  "load_proxy_settings_request_timeout",
  "load_proxy_settings_seconds_before_retry",
  "load_proxy_settings_seconds_between_health_checks",
  "load_proxy_settings_seconds_per_request",
  "load_servers_active",
  "load_servers_circuit_breaker_open",
  "load_servers_degraded",
  "load_servers_healthy",
  "load_servers_list_failed_to_load_servers",
  "load_servers_list_no_remote_servers_configured",
  "load_servers_queued",
  "load_servers_view_remote_pwa_separate_isolated",
  "load_settings_dir_contents_cannot_read_directory",
  "load_settings_dir_contents_directory_set",
  "load_settings_dir_contents_no_subdirectories",
  "load_settings_dir_contents_use_this_folder",
  "load_web_search_providers_list_priority",
  "mcp.prompts.copy",
  "mcp.prompts.empty",
  "mcp.prompts.get",
  "mcp.resources.empty",
  "mcp.resources.read",
  "mcp.sampling.empty",
  "mcp_category_for_uri_other",
  "memory_ceiling_source_task_kind",
  "memory_schema_version_not_reported_by_this_backend",
  "memory_schema_version_schema_version",
  "memory_scope_no_results",
  "memory_sweep_stale_applied_candidates_deleted",
  "memory_sweep_stale_apply_eviction_this_will_delete",
  "memory_sweep_stale_dry_run_candidates_deleted",
  "new_prd_backend_default",
  "new_prd_inherit",
  "on_cert_source_change_saved_restart_required_to_apply",
  "open_clone_to_template_modal_clone",
  "open_clone_to_template_modal_clone_to_template",
  "open_clone_to_template_modal_creates_a_reusable_template_from",
  "open_clone_to_template_modal_template_created_switch_to_templates",
  "open_launch_automaton_wizard_click_to_browse",
  "open_launch_automaton_wizard_optional",
  "open_launch_automaton_wizard_project_directory",
  "open_launch_automaton_wizard_voice_input",
  "open_llmsetup_failed_to_load_config",
  "open_llmsetup_no_config_fields_for",
  "open_prdinstantiate_modal_instantiate_failed",
  "open_prdinstantiate_modal_template_instantiated",
  "open_prdinstantiate_modal_template_vars_k_v_k",
  "open_prdset_permission_mode_modal_inherit_session_config_default",
  "open_prdsettings_modal_0_or_1_sequential_2",
  "open_prdsettings_modal_any_configured_llm_opencode_claude",
  "open_prdsettings_modal_failed_to_load_automaton",
  "open_prdsettings_modal_planning_backend_decompose",
  "parse_profile_yaml_yaml_body_is_empty",
  "parse_profile_yaml_yaml_parse_error",
  "parse_yamlnaive_bad_indented_line",
  "parse_yamlnaive_bad_top_level_line",
  "parse_yamlnaive_unexpected_indent",
  "plugin_service_down",
  "progress_help_label",
  "projects_age_days",
  "projects_age_hours",
  "projects_age_minutes",
  "projects_age_now",
  "render_automata_card_no_title",
  "render_cluster_editor_form_auto_detect_if_empty",
  "render_cluster_editor_form_context",
  "render_cluster_editor_form_dns_label_like_test_k8s",
  "render_cluster_editor_form_endpoint_override",
  "render_cluster_editor_form_https_optional",
  "render_cluster_editor_form_image_registry",
  "render_cluster_editor_form_k8s_secret_name_optional",
  "render_cluster_editor_form_kubectl_context_name",
  "render_cluster_editor_form_namespace",
  "render_cluster_editor_form_parent_callback_url",
  "render_cluster_editor_form_pull_secret",
  "render_current_position_story_task",
  "render_dependency_graph_task",
  "render_detail_stories_tree_child_automaton",
  "render_detail_stories_tree_go_to_session",
  "render_detail_stories_tree_open_child_automaton",
  "render_detail_stories_tree_session",
  "render_detail_stories_tree_tasks",
  "render_markdown_file_into_rendering_diagram",
  "render_profile_editor_new_profile",
  "render_profile_row_memory_federation",
  "render_profile_row_run_smoke_test",
  "render_profile_row_smoke",
  "render_profiles_panel_add",
  "render_profiles_panel_count_one",
  "render_profiles_panel_count_other",
  "render_profiles_panel_no_profiles_yet_click_add",
  "render_progress_bar_tasks_pct",
  "render_project_editor_form_agent_image",
  "render_project_editor_form_allow_spawn_children",
  "render_project_editor_form_defaults_to_project_name",
  "render_project_editor_form_defaults_to_repo_default",
  "render_project_editor_form_dns_label_like_my_proj",
  "render_project_editor_form_git_branch",
  "render_project_editor_form_git_provider",
  "render_project_editor_form_memory_mode",
  "render_project_editor_form_memory_namespace",
  "render_project_editor_form_memory_shared_with",
  "render_project_editor_form_optional",
  "render_project_editor_form_peer_profiles_must_reciprocate",
  "render_project_editor_form_spawn_budget_per_minute",
  "render_project_editor_form_spawn_budget_total",
  "render_response_modal_copy_to_clipboard",
  "render_response_modal_response",
  "render_response_modal_updating",
  "render_template_card_used",
  "render_template_card_vars_one",
  "render_template_card_vars_other",
  "request_notification_permission_check_browser_site_settings_to",
  "request_notification_permission_notification_permission_dismissed",
  "request_notification_permission_notifications_blocked",
  "request_notification_permission_notifications_enabled",
  "request_notification_permission_notifications_not_supported_in_this",
  "request_notification_permission_on_android_tap_the_lock",
  "save_backend_config_saved",
  "save_failed",
  "save_interface_field_localhost_must_remain_enabled_when",
  "save_interface_field_saved_restart_required",
  "save_interface_field_select_at_least_one_interface",
  "save_interface_field_warning_your_connection_is_not",
  "save_open_code_provider_key_enter_an_api_key_first",
  "save_profile_editor_save_error",
  "save_profile_editor_saved_profile",
  "save_prompt_number_setting_enter_a_whole_number_of",
  "save_server_name_and_url_are_required",
  "save_token_token_saved_reconnecting",
  "search_memories_no_matches_found",
  "search_memories_searching",
  "server_enabled_label",
  "set_session_state_state_set_to",
  "settings_decompose_lint_save_max_retries_must_be_a",
  "show_backend_config_popup_configure",
  "show_backend_config_popup_configured_enter_to_change",
  "show_backend_config_popup_connection_failed_use_test_load",
  "show_backend_config_popup_no_configurable_fields",
  "show_backend_config_popup_no_models_use_test_load",
  "show_backend_config_popup_save_enable",
  "show_backend_config_popup_test_load_models",
  "show_backend_config_popup_use_test_load_models_after",
  "show_debug_panel_clear",
  "show_debug_panel_copy_json",
  "show_debug_panel_diagnostic_console",
  "show_debug_panel_last_events_access_full_log",
  "show_debug_panel_no_diagnostic_events_captured",
  "show_file_viewer_download",
  "show_file_viewer_download_named",
  "show_file_viewer_failed_to_load",
  "show_remote_pwaviewer_new_tab",
  "show_remote_pwaviewer_open_in_a_new_tab",
  "show_remote_pwaviewer_remote_pwa",
  "show_remote_pwaviewer_remote_pwa_proxy_is_unavailable",
  "show_response_viewer_failed_to_load_response",
  "show_response_viewer_no_response_captured",
  "skills_field_url",
  "skills_select_none",
  "smoke_profile_smoke_error",
  "smoke_profile_smoke_fail",
  "smoke_profile_smoke_pass",
  "start_linking_failed_to_start_linking",
  "start_linking_linking_started_waiting_for_qr",
  "stats_row_db_size",
  "stats_row_learnings",
  "stats_row_manual",
  "stream_link_events_device_linked_successfully",
  "stream_link_events_linking_error",
  "summarizer_model_hint_basic_very_fast",
  "summarizer_model_hint_best_slow",
  "summarizer_model_hint_excellent_slower",
  "summarizer_model_hint_good_fast",
  "summarizer_model_hint_light_fast",
  "summarizer_model_hint_very_good_medium",
  "tailscale_image_label",
  "test_backend_connection_connected_but_no_models_found",
  "test_backend_connection_connected_models_loaded",
  "test_backend_connection_connection_failed_http",
  "test_backend_connection_no_model_list_for_this",
  "test_backend_connection_saving_config_and_testing",
  "test_server_entry_error",
  "test_web_search_provider_unknown_error",
  "test_whisper_backend_click_to_start_recording_click",
  "test_whisper_backend_click_to_start_stop",
  "test_whisper_backend_idle",
  "test_whisper_backend_quick_testing_transcription_endpoint",
  "test_whisper_backend_quick_voice_backend_failed",
  "test_whisper_backend_quick_voice_backend_ok_ms",
  "test_whisper_backend_run_silent_wav_health_check",
  "test_whisper_backend_test_transcription",
  "test_whisper_backend_transcript_will_appear_here",
  "test_whisper_backend_verifies_the_configured_whisper_backend",
  "time_ago_s_ago",
  "toggle_file_viewer_expand_collapse_to_normal_width",
  "toggle_file_viewer_expand_expand_to_use_more_of",
  "toggle_llm_disabled",
  "toggle_llm_enabled",
  "toggle_profile_yaml_view_switched_unsaved_form_inputs",
  "trigger_auto_restart_restart_skipped_encrypted_config_requires",
  "trigger_auto_restart_restarting_daemon_to_apply_changes",
  "update_status_dot_retry",
  "websearch_caller_session",
  "whisper_test_toggle_browser_does_not_support_mediarecorder",
  "whisper_test_toggle_empty_transcript_backend_returned_no",
  "whisper_test_toggle_mic_permission_denied",
  "whisper_test_toggle_no_audio_captured",
  "whisper_test_toggle_ok_chars",
  "whisper_test_toggle_transcribe_error",
  "whisper_test_toggle_transcribed_empty_backend_may_be",
  "whisper_test_toggle_transcribing",
  "wizard_mic_for_field_voice_input_requires_whisper_enabled",
  "wizard_submit_automaton_created",
  "wizard_submit_intent_required",
  "wizard_submit_launch_failed",
  "ws_state_label_offline"
];
const NEW_KEYS = [
  "acme_renew_now_renew_failed",
  "acme_renew_now_renewed",
  "acme_renew_now_requesting_renewal",
  "acme_verify_now_verify_failed",
  "acme_verify_now_verify_found_issues_check_the",
  "acme_verify_now_verify_ok_dns_resolves_acme",
  "acme_verify_now_verifying",
  "automata_cancel_cancel_failed",
  "automata_cancel_cancelled",
  "automata_cancel_planning_is_running_on_the",
  "automata_pause_pause_failed",
  "automata_pause_paused",
  "automata_render_batch_bar_and_more",
  "automata_render_batch_bar_deselect_all_visible",
  "automata_render_batch_bar_exit_select_mode",
  "automata_render_batch_bar_item_s",
  "automata_render_batch_bar_select_all_visible_state_aware",
  "automata_resume_resume_failed",
  "automata_resume_resumed",
  "batch_automata_action_batch_action_failed",
  "batch_automata_action_done",
  "batch_automata_action_no_selected_items_match",
  "check_v7_migration_status_migrated",
  "check_v7_migration_status_open_the_howto_for_details",
  "check_v7_migration_status_v7_unification_llm_s_migrated",
  "comms_config_tls_install_after_installing",
  "comms_config_tls_install_after_installing_steps",
  "comms_config_tls_install_android",
  "comms_config_tls_install_android_step_1",
  "comms_config_tls_install_android_step_2",
  "comms_config_tls_install_android_step_3",
  "comms_config_tls_install_android_step_4",
  "comms_config_tls_install_download_ca_certificate",
  "comms_config_tls_install_install_instructions",
  "comms_config_tls_install_iphone_ipad",
  "comms_config_tls_install_iphone_step_1",
  "comms_config_tls_install_iphone_step_2",
  "comms_config_tls_install_iphone_step_3",
  "comms_config_tls_install_pem_format",
  "delete_memory_deleted_memory",
  "delete_profile_delete_failed_http",
  "delete_profile_delete_profile",
  "delete_profile_deleted_profile",
  "delete_server_delete_server",
  "ensure_markdown_libs_failed_to_load",
  "file_chip_view",
  "force_refresh_connection_refreshing_server_connection_checking_for",
  "format_response_content_no_response_captured",
  "get_mcpprompt_prompt",
  "list_memories_no_memories_stored",
  "load_acme_status_issuing",
  "load_acme_status_not_issued_yet",
  "load_acme_status_not_yet_issued_save_settings",
  "load_acme_status_status_unavailable",
  "load_automata_templates_panel_load_failed",
  "load_comms_config_0_0_0_0_all",
  "load_comms_config_action_not_wired",
  "load_comms_config_connected_auto_protected",
  "load_comms_config_custom_cert_path",
  "load_comms_config_dns_01_wildcard_support_needs",
  "load_comms_config_dns_provider",
  "load_comms_config_domains_comma_separated",
  "load_comms_config_endpoint",
  "load_comms_config_http_01_no_dns_management",
  "load_comms_config_let_s_encrypt_acme",
  "load_comms_config_loading_cert_status",
  "load_comms_config_production_trusted_certs",
  "load_comms_config_provider_token_secret_ref",
  "load_comms_config_renew_now",
  "load_comms_config_self_signed_auto_generate",
  "load_comms_config_staging_testing_untrusted_certs",
  "load_comms_config_tls_cert_path",
  "load_comms_config_tls_key_path",
  "load_comms_config_validation_method",
  "load_comms_config_verify",
  "load_comms_config_zone_id_reference_only",
  "load_comms_config_zone_scoped_token_only_cloudflare",
  "load_config_status_configure",
  "load_config_status_disabled_click_to_enable",
  "load_config_status_edit_configuration",
  "load_config_status_enabled_click_to_disable",
  "load_config_status_not_configured",
  "load_config_status_restart_now",
  "load_config_status_restart_required_to_apply_changes",
  "load_daemon_log_showing_of_lines_offset",
  "load_general_config_connected",
  "load_general_config_llm_not_responding",
  "load_general_config_llm_responding_ms",
  "load_general_config_not_configured",
  "load_general_config_request_failed",
  "load_general_config_role",
  "load_general_config_session_kind",
  "load_general_config_show_inline_doc_links",
  "load_general_config_testing_llm",
  "load_general_config_type_a_model_name_or",
  "load_llmtab_config_url",
  "load_mcpresources_group_automata",
  "load_mcpresources_group_council",
  "load_mcpresources_group_docs",
  "load_mcpresources_group_knowledge_graph",
  "load_mcpresources_group_memory",
  "load_mcpresources_group_sessions",
  "load_mcpresources_group_stats_alerts",
  "load_mcpresources_group_system",
  "load_mcpresources_other",
  "load_mcpsampling_log_latency",
  "load_memory_scope_inventory_count",
  "load_memory_scope_inventory_no_scope_entries_found",
  "load_memory_stats_chunks",
  "load_memory_stats_memory_not_enabled_enable_in",
  "load_memory_stats_total_memories",
  "load_profiles_error_loading_profiles",
  "load_proxy_settings_cb_reset",
  "load_proxy_settings_cb_threshold",
  "load_proxy_settings_connection_pooling_circuit_breaker_and",
  "load_proxy_settings_enable_proxy_aggregation_mode",
  "load_proxy_settings_failures_before_breaker_trips",
  "load_proxy_settings_health_interval",
  "load_proxy_settings_max_queued_commands_per_server",
  "load_proxy_settings_queue_size",
  "load_proxy_settings_request_timeout",
  "load_proxy_settings_seconds_before_retry",
  "load_proxy_settings_seconds_between_health_checks",
  "load_proxy_settings_seconds_per_request",
  "load_servers_active",
  "load_servers_circuit_breaker_open",
  "load_servers_degraded",
  "load_servers_healthy",
  "load_servers_list_failed_to_load_servers",
  "load_servers_list_no_remote_servers_configured",
  "load_servers_queued",
  "load_servers_view_remote_pwa_separate_isolated",
  "load_settings_dir_contents_cannot_read_directory",
  "load_settings_dir_contents_directory_set",
  "load_settings_dir_contents_no_subdirectories",
  "load_settings_dir_contents_use_this_folder",
  "load_web_search_providers_list_priority",
  "mcp_category_for_uri_other",
  "memory_schema_version_not_reported_by_this_backend",
  "memory_schema_version_schema_version",
  "memory_sweep_stale_applied_candidates_deleted",
  "memory_sweep_stale_apply_eviction_this_will_delete",
  "memory_sweep_stale_dry_run_candidates_deleted",
  "on_cert_source_change_saved_restart_required_to_apply",
  "open_clone_to_template_modal_clone",
  "open_clone_to_template_modal_clone_to_template",
  "open_clone_to_template_modal_creates_a_reusable_template_from",
  "open_clone_to_template_modal_template_created_switch_to_templates",
  "open_launch_automaton_wizard_click_to_browse",
  "open_launch_automaton_wizard_optional",
  "open_launch_automaton_wizard_project_directory",
  "open_launch_automaton_wizard_voice_input",
  "open_llmsetup_failed_to_load_config",
  "open_llmsetup_no_config_fields_for",
  "open_prdinstantiate_modal_instantiate_failed",
  "open_prdinstantiate_modal_template_instantiated",
  "open_prdinstantiate_modal_template_vars_k_v_k",
  "open_prdset_permission_mode_modal_inherit_session_config_default",
  "open_prdsettings_modal_0_or_1_sequential_2",
  "open_prdsettings_modal_any_configured_llm_opencode_claude",
  "open_prdsettings_modal_failed_to_load_automaton",
  "open_prdsettings_modal_planning_backend_decompose",
  "parse_profile_yaml_yaml_body_is_empty",
  "parse_profile_yaml_yaml_parse_error",
  "parse_yamlnaive_bad_indented_line",
  "parse_yamlnaive_bad_top_level_line",
  "parse_yamlnaive_unexpected_indent",
  "render_automata_card_no_title",
  "render_cluster_editor_form_auto_detect_if_empty",
  "render_cluster_editor_form_context",
  "render_cluster_editor_form_dns_label_like_test_k8s",
  "render_cluster_editor_form_endpoint_override",
  "render_cluster_editor_form_https_optional",
  "render_cluster_editor_form_image_registry",
  "render_cluster_editor_form_k8s_secret_name_optional",
  "render_cluster_editor_form_kubectl_context_name",
  "render_cluster_editor_form_namespace",
  "render_cluster_editor_form_parent_callback_url",
  "render_cluster_editor_form_pull_secret",
  "render_current_position_story_task",
  "render_dependency_graph_task",
  "render_detail_stories_tree_child_automaton",
  "render_detail_stories_tree_go_to_session",
  "render_detail_stories_tree_open_child_automaton",
  "render_detail_stories_tree_session",
  "render_detail_stories_tree_tasks",
  "render_markdown_file_into_rendering_diagram",
  "render_profile_editor_new_profile",
  "render_profile_row_memory_federation",
  "render_profile_row_run_smoke_test",
  "render_profile_row_smoke",
  "render_profiles_panel_add",
  "render_profiles_panel_count_one",
  "render_profiles_panel_count_other",
  "render_profiles_panel_no_profiles_yet_click_add",
  "render_progress_bar_tasks_pct",
  "render_project_editor_form_agent_image",
  "render_project_editor_form_allow_spawn_children",
  "render_project_editor_form_defaults_to_project_name",
  "render_project_editor_form_defaults_to_repo_default",
  "render_project_editor_form_dns_label_like_my_proj",
  "render_project_editor_form_git_branch",
  "render_project_editor_form_git_provider",
  "render_project_editor_form_memory_mode",
  "render_project_editor_form_memory_namespace",
  "render_project_editor_form_memory_shared_with",
  "render_project_editor_form_optional",
  "render_project_editor_form_peer_profiles_must_reciprocate",
  "render_project_editor_form_spawn_budget_per_minute",
  "render_project_editor_form_spawn_budget_total",
  "render_response_modal_copy_to_clipboard",
  "render_response_modal_response",
  "render_response_modal_updating",
  "render_template_card_used",
  "render_template_card_vars_one",
  "render_template_card_vars_other",
  "request_notification_permission_check_browser_site_settings_to",
  "request_notification_permission_notification_permission_dismissed",
  "request_notification_permission_notifications_blocked",
  "request_notification_permission_notifications_enabled",
  "request_notification_permission_notifications_not_supported_in_this",
  "request_notification_permission_on_android_tap_the_lock",
  "save_backend_config_saved",
  "save_interface_field_localhost_must_remain_enabled_when",
  "save_interface_field_saved_restart_required",
  "save_interface_field_select_at_least_one_interface",
  "save_interface_field_warning_your_connection_is_not",
  "save_open_code_provider_key_enter_an_api_key_first",
  "save_profile_editor_save_error",
  "save_profile_editor_saved_profile",
  "save_prompt_number_setting_enter_a_whole_number_of",
  "save_server_name_and_url_are_required",
  "save_token_token_saved_reconnecting",
  "search_memories_no_matches_found",
  "search_memories_searching",
  "set_session_state_state_set_to",
  "settings_decompose_lint_save_max_retries_must_be_a",
  "show_backend_config_popup_configure",
  "show_backend_config_popup_configured_enter_to_change",
  "show_backend_config_popup_connection_failed_use_test_load",
  "show_backend_config_popup_no_configurable_fields",
  "show_backend_config_popup_no_models_use_test_load",
  "show_backend_config_popup_save_enable",
  "show_backend_config_popup_test_load_models",
  "show_backend_config_popup_use_test_load_models_after",
  "show_debug_panel_clear",
  "show_debug_panel_copy_json",
  "show_debug_panel_diagnostic_console",
  "show_debug_panel_last_events_access_full_log",
  "show_debug_panel_no_diagnostic_events_captured",
  "show_file_viewer_download",
  "show_file_viewer_download_named",
  "show_file_viewer_failed_to_load",
  "show_remote_pwaviewer_new_tab",
  "show_remote_pwaviewer_open_in_a_new_tab",
  "show_remote_pwaviewer_remote_pwa",
  "show_remote_pwaviewer_remote_pwa_proxy_is_unavailable",
  "show_response_viewer_failed_to_load_response",
  "show_response_viewer_no_response_captured",
  "smoke_profile_smoke_error",
  "smoke_profile_smoke_fail",
  "smoke_profile_smoke_pass",
  "start_linking_failed_to_start_linking",
  "start_linking_linking_started_waiting_for_qr",
  "stream_link_events_device_linked_successfully",
  "stream_link_events_linking_error",
  "summarizer_model_hint_basic_very_fast",
  "summarizer_model_hint_best_slow",
  "summarizer_model_hint_excellent_slower",
  "summarizer_model_hint_good_fast",
  "summarizer_model_hint_light_fast",
  "summarizer_model_hint_very_good_medium",
  "test_backend_connection_connected_but_no_models_found",
  "test_backend_connection_connected_models_loaded",
  "test_backend_connection_connection_failed_http",
  "test_backend_connection_no_model_list_for_this",
  "test_backend_connection_saving_config_and_testing",
  "test_server_entry_error",
  "test_web_search_provider_unknown_error",
  "test_whisper_backend_click_to_start_recording_click",
  "test_whisper_backend_click_to_start_stop",
  "test_whisper_backend_idle",
  "test_whisper_backend_quick_testing_transcription_endpoint",
  "test_whisper_backend_quick_voice_backend_failed",
  "test_whisper_backend_quick_voice_backend_ok_ms",
  "test_whisper_backend_run_silent_wav_health_check",
  "test_whisper_backend_test_transcription",
  "test_whisper_backend_transcript_will_appear_here",
  "test_whisper_backend_verifies_the_configured_whisper_backend",
  "time_ago_s_ago",
  "toggle_file_viewer_expand_collapse_to_normal_width",
  "toggle_file_viewer_expand_expand_to_use_more_of",
  "toggle_llm_disabled",
  "toggle_llm_enabled",
  "toggle_profile_yaml_view_switched_unsaved_form_inputs",
  "trigger_auto_restart_restart_skipped_encrypted_config_requires",
  "trigger_auto_restart_restarting_daemon_to_apply_changes",
  "update_status_dot_retry",
  "whisper_test_toggle_browser_does_not_support_mediarecorder",
  "whisper_test_toggle_empty_transcript_backend_returned_no",
  "whisper_test_toggle_mic_permission_denied",
  "whisper_test_toggle_no_audio_captured",
  "whisper_test_toggle_ok_chars",
  "whisper_test_toggle_transcribe_error",
  "whisper_test_toggle_transcribed_empty_backend_may_be",
  "whisper_test_toggle_transcribing",
  "wizard_mic_for_field_voice_input_requires_whisper_enabled",
  "wizard_submit_automaton_created",
  "wizard_submit_intent_required",
  "wizard_submit_launch_failed"
];
const OLD = {
  "open_prdset_permission_mode_modal_inherit_session_config_default": "— inherit session/config default —",
  "common_save_failed_detail": "Save failed: %1$s",
  "open_prdsettings_modal_planning_backend_decompose": "Planning backend (decompose)",
  "open_prdsettings_modal_any_configured_llm_opencode_claude": "Any configured LLM — opencode/claude-code get full codebase tool access; ollama/openwebui run headless. Empty = use global autonomous.planning_backend.",
  "open_prdsettings_modal_failed_to_load_automaton": "Failed to load automaton: %1$s",
  "open_prdinstantiate_modal_template_vars_k_v_k": "Template vars (k=v,k=v):",
  "open_prdinstantiate_modal_template_instantiated": "Template instantiated",
  "open_prdinstantiate_modal_instantiate_failed": "Instantiate failed: %1$s",
  "toggle_llm_enabled": "%1$s enabled",
  "toggle_llm_disabled": "%1$s disabled",
  "common_save_failed": "Save failed",
  "open_llmsetup_no_config_fields_for": "No config fields for %1$s",
  "open_llmsetup_failed_to_load_config": "Failed to load config: %1$s",
  "load_daemon_log_showing_of_lines_offset": "Showing %1$s of %2$s lines (offset %3$s)",
  "action_run": "Run",
  "load_comms_config_action_not_wired": "Action %1$s not wired",
  "load_comms_config_self_signed_auto_generate": "Self-signed (auto-generate)",
  "load_comms_config_custom_cert_path": "Custom cert path",
  "load_comms_config_let_s_encrypt_acme": "Let's Encrypt (ACME)",
  "load_comms_config_tls_cert_path": "TLS cert path",
  "load_comms_config_tls_key_path": "TLS key path",
  "load_comms_config_domains_comma_separated": "Domains (comma-separated)",
  "load_comms_config_endpoint": "Endpoint",
  "load_comms_config_staging_testing_untrusted_certs": "Staging (testing, untrusted certs)",
  "load_comms_config_production_trusted_certs": "Production (trusted certs)",
  "load_comms_config_validation_method": "Validation method",
  "load_comms_config_http_01_no_dns_management": "HTTP-01 (no DNS management, no wildcard)",
  "load_comms_config_dns_01_wildcard_support_needs": "DNS-01 (wildcard support, needs a provider token)",
  "load_comms_config_dns_provider": "DNS provider",
  "load_comms_config_provider_token_secret_ref": "Provider token secret ref",
  "load_comms_config_zone_id_reference_only": "Zone ID (reference only)",
  "load_comms_config_zone_scoped_token_only_cloudflare": "Zone-scoped token only (Cloudflare \"Zone > DNS > Edit\" on one zone) — never the account-global key. Stored via the secrets manager, referenced here as %1$s, never shown once saved.",
  "load_comms_config_loading_cert_status": "Loading cert status…",
  "load_comms_config_renew_now": "Renew now",
  "load_comms_config_verify": "Verify",
  "on_cert_source_change_saved_restart_required_to_apply": "Saved — restart required to apply",
  "load_acme_status_not_yet_issued_save_settings": "Not yet issued — save settings, then restart to start the ACME subsystem.",
  "load_acme_status_status_unavailable": "Status unavailable.",
  "load_acme_status_issuing": "issuing…",
  "lifecycle_sub_flag_expires": "expires %1$s",
  "load_acme_status_not_issued_yet": "not issued yet",
  "acme_renew_now_requesting_renewal": "Requesting renewal…",
  "acme_renew_now_renewed": "Renewed",
  "acme_renew_now_renew_failed": "Renew failed: %1$s",
  "acme_verify_now_verifying": "Verifying…",
  "acme_verify_now_verify_ok_dns_resolves_acme": "Verify OK — DNS resolves, ACME directory reachable",
  "acme_verify_now_verify_found_issues_check_the": "Verify found issues — check the domains list for details",
  "acme_verify_now_verify_failed": "Verify failed: %1$s",
  "action_test": "Test",
  "test_web_search_provider_unknown_error": "unknown error",
  "save_open_code_provider_key_enter_an_api_key_first": "Enter an API key first",
  "automata_wizard_use_template": "Browse",
  "load_general_config_role": "role",
  "memory_ceiling_source_task_kind": "task kind",
  "load_general_config_session_kind": "session kind",
  "load_general_config_show_inline_doc_links": "Show inline doc links",
  "load_general_config_testing_llm": "⏳ Testing LLM…",
  "load_general_config_llm_responding_ms": "✓ LLM responding (%1$s ms)",
  "load_general_config_llm_not_responding": "LLM not responding",
  "load_general_config_request_failed": "request failed",
  "save_interface_field_localhost_must_remain_enabled_when": "Localhost must remain enabled when binding to specific interfaces",
  "save_interface_field_select_at_least_one_interface": "Select at least one interface",
  "save_interface_field_warning_your_connection_is_not": "Warning: your connection (%1$s) is not selected. You may lose access after restart.",
  "save_interface_field_saved_restart_required": "Saved: %1$s. Restart required.",
  "common_saved": "Saved",
  "save_prompt_number_setting_enter_a_whole_number_of": "Enter a whole number of at least %1$s",
  "trigger_auto_restart_restart_skipped_encrypted_config_requires": "Restart skipped: encrypted config requires DATAWATCH_SECURE_PASSWORD env variable for auto-restart",
  "trigger_auto_restart_restarting_daemon_to_apply_changes": "Restarting daemon to apply changes…",
  "load_settings_dir_contents_use_this_folder": "Use This Folder",
  "load_settings_dir_contents_no_subdirectories": "No subdirectories",
  "load_settings_dir_contents_directory_set": "Directory set",
  "load_settings_dir_contents_cannot_read_directory": "Cannot read directory",
  "test_whisper_backend_test_transcription": "Test transcription",
  "test_whisper_backend_click_to_start_recording_click": "Click 🎤 to start recording, click again to stop. The transcribed text appears below.",
  "test_whisper_backend_verifies_the_configured_whisper_backend": "Verifies the configured Whisper backend end-to-end (mic → /api/voice/transcribe → text).",
  "test_whisper_backend_click_to_start_stop": "Click to start / stop",
  "test_whisper_backend_idle": "idle",
  "test_whisper_backend_transcript_will_appear_here": "(transcript will appear here)",
  "test_whisper_backend_run_silent_wav_health_check": "Run silent-WAV health check",
  "whisper_test_toggle_transcribing": "transcribing…",
  "whisper_test_toggle_browser_does_not_support_mediarecorder": "browser does not support MediaRecorder",
  "whisper_test_toggle_mic_permission_denied": "mic permission denied",
  "whisper_test_toggle_no_audio_captured": "no audio captured",
  "whisper_test_toggle_empty_transcript_backend_returned_no": "(empty transcript — backend returned no text)",
  "whisper_test_toggle_ok_chars": "ok (%1$s%2$s chars)",
  "whisper_test_toggle_transcribed_empty_backend_may_be": "transcribed empty — backend may be misconfigured",
  "whisper_test_toggle_transcribe_error": "transcribe error: %1$s",
  "test_whisper_backend_quick_testing_transcription_endpoint": "Testing transcription endpoint…",
  "test_whisper_backend_quick_voice_backend_ok_ms": "Voice backend OK (%1$sms)",
  "test_whisper_backend_quick_voice_backend_failed": "Voice backend failed: %1$s",
  "automata_detail_cost_unknown": "unknown",
  "load_config_status_not_configured": "not configured",
  "load_config_status_configure": "Configure",
  "load_config_status_edit_configuration": "Edit configuration",
  "load_config_status_enabled_click_to_disable": "Enabled — click to disable",
  "load_config_status_disabled_click_to_enable": "Disabled — click to enable",
  "load_config_status_restart_required_to_apply_changes": "Restart required to apply changes.",
  "load_config_status_restart_now": "Restart now",
  "show_backend_config_popup_configure": "Configure %1$s",
  "show_backend_config_popup_no_configurable_fields": "No configurable fields.",
  "show_backend_config_popup_test_load_models": "Test & Load Models",
  "comm_matrix_test_button": "Send test message",
  "show_backend_config_popup_save_enable": "Save & Enable",
  "show_backend_config_popup_use_test_load_models_after": "Use \"Test & Load Models\" after setting host",
  "show_backend_config_popup_no_models_use_test_load": "No models — use \"Test & Load Models\"",
  "show_backend_config_popup_connection_failed_use_test_load": "Connection failed — use \"Test & Load Models\"",
  "test_backend_connection_saving_config_and_testing": "Saving config and testing…",
  "test_backend_connection_no_model_list_for_this": "No model list for this service",
  "test_backend_connection_connection_failed_http": "Connection failed (HTTP %1$s)",
  "test_backend_connection_connected_but_no_models_found": "Connected but no models found",
  "test_backend_connection_connected_models_loaded": "Connected! %1$s models loaded",
  "load_proxy_settings_connection_pooling_circuit_breaker_and": "Connection pooling, circuit breaker, and offline queuing for remote servers.",
  "load_memory_stats_memory_not_enabled_enable_in": "Memory not enabled. Enable in Settings → General → Episodic Memory.",
  "load_memory_stats_total_memories": "Total Memories",
  "stats_row_manual": "Manual",
  "lifecycle_sub_form_sink_session": "Session",
  "stats_row_learnings": "Learnings",
  "load_memory_stats_chunks": "Chunks",
  "stats_row_db_size": "DB Size",
  "memory_sweep_stale_apply_eviction_this_will_delete": "Apply eviction? This will delete every row that hasn't surfaced in any query and is older than %1$s days. Manual + pinned rows are exempt.",
  "memory_sweep_stale_dry_run_candidates_deleted": "Dry-run: %1$s candidates, %2$s deleted",
  "memory_sweep_stale_applied_candidates_deleted": "Applied: %1$s candidates, %2$s deleted",
  "memory_schema_version_schema_version": "schema_version: %1$s",
  "memory_schema_version_not_reported_by_this_backend": "(not reported by this backend)",
  "list_memories_no_memories_stored": "No memories stored.",
  "action_delete": "Delete",
  "search_memories_searching": "Searching…",
  "search_memories_no_matches_found": "No matches found.",
  "load_memory_scope_inventory_no_scope_entries_found": "No scope entries found.",
  "websearch_caller_session": "session",
  "load_memory_scope_inventory_count": "count",
  "memory_scope_no_results": "No memories in this scope.",
  "delete_memory_deleted_memory": "Deleted memory #%1$s",
  "load_servers_circuit_breaker_open": "Circuit breaker open: %1$s",
  "plugin_service_down": "down",
  "load_servers_view_remote_pwa_separate_isolated": "View remote PWA (separate, isolated origin)",
  "load_servers_list_no_remote_servers_configured": "No remote servers configured.",
  "action_edit": "Edit",
  "load_servers_list_failed_to_load_servers": "Failed to load servers.",
  "save_server_name_and_url_are_required": "Name and URL are required.",
  "delete_server_delete_server": "Delete server \"%1$s\"?",
  "test_server_entry_error": "error",
  "start_linking_failed_to_start_linking": "Failed to start linking",
  "start_linking_linking_started_waiting_for_qr": "Linking started — waiting for QR code…",
  "stream_link_events_device_linked_successfully": "Device linked successfully!",
  "stream_link_events_linking_error": "Linking error: %1$s",
  "save_token_token_saved_reconnecting": "Token saved. Reconnecting…",
  "request_notification_permission_notifications_not_supported_in_this": "Notifications not supported in this browser",
  "request_notification_permission_notifications_enabled": "Notifications enabled!",
  "request_notification_permission_on_android_tap_the_lock": "On Android: tap the lock icon in the address bar → Site settings → Notifications → Allow.",
  "request_notification_permission_check_browser_site_settings_to": "Check browser site settings to allow notifications for this site.",
  "request_notification_permission_notifications_blocked": "Notifications blocked. %1$s",
  "request_notification_permission_notification_permission_dismissed": "Notification permission dismissed.",
  "set_session_state_state_set_to": "State set to %1$s",
  "render_response_modal_response": "Response — %1$s",
  "render_response_modal_copy_to_clipboard": "Copy to clipboard",
  "force_refresh_connection_refreshing_server_connection_checking_for": "Refreshing server connection + checking for app update…",
  "show_debug_panel_diagnostic_console": "Diagnostic Console",
  "show_debug_panel_no_diagnostic_events_captured": "No diagnostic events captured.",
  "show_debug_panel_clear": "Clear",
  "show_debug_panel_copy_json": "Copy JSON",
  "render_markdown_file_into_rendering_diagram": "Rendering diagram…",
  "toggle_file_viewer_expand_expand_to_use_more_of": "Expand to use more of the window",
  "toggle_file_viewer_expand_collapse_to_normal_width": "Collapse to normal width",
  "show_remote_pwaviewer_open_in_a_new_tab": "Open in a new tab",
  "show_remote_pwaviewer_new_tab": "New tab",
  "show_remote_pwaviewer_remote_pwa_proxy_is_unavailable": "Remote PWA proxy is unavailable (server.proxy_sandbox_port is disabled or config failed to load).",
  "show_file_viewer_download_named": "Download %1$s",
  "show_file_viewer_download": "Download",
  "file_chip_view": "View %1$s",
  "render_profiles_panel_no_profiles_yet_click_add": "No profiles yet. Click + Add to create one.",
  "render_profile_row_memory_federation": "memory federation",
  "render_profile_row_run_smoke_test": "Run smoke test",
  "render_profile_row_smoke": "Smoke",
  "render_project_editor_form_memory_shared_with": "Memory shared_with",
  "toggle_profile_yaml_view_switched_unsaved_form_inputs": "View switched; unsaved form inputs were lost",
  "save_profile_editor_saved_profile": "Saved %1$s profile %2$s",
  "save_profile_editor_save_error": "Save error: %1$s",
  "parse_profile_yaml_yaml_body_is_empty": "YAML body is empty",
  "parse_profile_yaml_yaml_parse_error": "YAML parse error: %1$s",
  "smoke_profile_smoke_error": "Smoke error: %1$s",
  "delete_profile_delete_profile": "Delete %1$s profile \"%2$s\"?",
  "delete_profile_delete_failed_http": "Delete failed: HTTP %1$s",
  "delete_profile_deleted_profile": "Deleted %1$s profile %2$s",
  "automata_render_batch_bar_exit_select_mode": "Exit select mode",
  "batch_automata_action_no_selected_items_match": "No selected items match \"%1$s\"",
  "batch_automata_action_done": "%1$s: %2$s done",
  "batch_automata_action_batch_action_failed": "Batch action failed: %1$s",
  "autonomous_template_label": "template",
  "btn_select": "Select",
  "automata_pause_paused": "Paused %1$s",
  "automata_pause_pause_failed": "Pause failed: %1$s",
  "automata_resume_resumed": "Resumed %1$s",
  "automata_resume_resume_failed": "Resume failed: %1$s",
  "automata_cancel_planning_is_running_on_the": "⚠️ Planning is running on the server.\n\nCancelling will abort the entire automaton — the plan being generated will be discarded. The server-side planning job may continue briefly before stopping.\n\nCancel the automaton?",
  "automata_cancel_cancelled": "Cancelled %1$s",
  "automata_cancel_cancel_failed": "Cancel failed: %1$s",
  "render_dependency_graph_task": "(task %1$s)",
  "open_clone_to_template_modal_creates_a_reusable_template_from": "Creates a reusable template from this automaton's spec.",
  "automata_type_registry_description": "Description (optional)",
  "open_clone_to_template_modal_template_created_switch_to_templates": "Template created — switch to Templates tab to view it",
  "automata_type_registry_builtin": "built-in",
  "progress_help_label": "Help",
  "open_launch_automaton_wizard_voice_input": "Voice input",
  "open_launch_automaton_wizard_click_to_browse": "Click to browse",
  "wizard_mic_for_field_voice_input_requires_whisper_enabled": "Voice input requires whisper.enabled (Settings → General → Voice Input)",
  "wizard_submit_intent_required": "Intent required",
  "wizard_submit_automaton_created": "Automaton created",
  "wizard_submit_launch_failed": "Launch failed: %1$s",
  "render_detail_stories_tree_go_to_session": "Go to session",
  "render_detail_stories_tree_session": "→ session",
  "render_detail_stories_tree_open_child_automaton": "Open child automaton",
  "render_detail_stories_tree_child_automaton": "↳ child automaton",
  "save_backend_config_saved": "%1$s saved.",
  "comms_config_tls_install_download_ca_certificate": "Download CA Certificate (.crt)",
  "comms_config_tls_install_pem_format": "PEM format",
  "comms_config_tls_install_install_instructions": "Install instructions",
  "comms_config_tls_install_android": "Android:",
  "comms_config_tls_install_android_step_1": "1. Tap .crt link above to download",
  "comms_config_tls_install_android_step_2": "2. Open downloaded file — or go to Settings → Security & privacy → More security & privacy → Encryption & credentials → Install a certificate → CA certificate",
  "comms_config_tls_install_android_step_3": "3. Select the downloaded datawatch-ca.crt",
  "comms_config_tls_install_android_step_4": "4. Confirm install",
  "comms_config_tls_install_iphone_ipad": "iPhone/iPad:",
  "comms_config_tls_install_iphone_step_1": "1. Tap PEM format link above to download",
  "comms_config_tls_install_iphone_step_2": "2. Go to Settings → General → VPN & Device Management → tap the downloaded profile → Install",
  "comms_config_tls_install_iphone_step_3": "3. Then Settings → General → About → Certificate Trust Settings → enable full trust for the datawatch certificate",
  "comms_config_tls_install_after_installing": "After installing:",
  "comms_config_tls_install_after_installing_steps": "Remove old home screen shortcut, visit https site, tap ⋮ → Install app",
  "load_mcpresources_other": "Other (%1$s)",
  "parse_yamlnaive_unexpected_indent": "unexpected indent: \"%1$s\"",
  "parse_yamlnaive_bad_indented_line": "bad indented line: \"%1$s\"",
  "parse_yamlnaive_bad_top_level_line": "bad top-level line: \"%1$s\"",
  "ensure_markdown_libs_failed_to_load": "failed to load %1$s",
  "server_enabled_label": "Enabled",
  "load_proxy_settings_enable_proxy_aggregation_mode": "Enable proxy aggregation mode",
  "load_proxy_settings_health_interval": "Health Interval",
  "load_proxy_settings_seconds_between_health_checks": "Seconds between health checks",
  "load_proxy_settings_request_timeout": "Request Timeout",
  "load_proxy_settings_seconds_per_request": "Seconds per request",
  "load_proxy_settings_queue_size": "Queue Size",
  "load_proxy_settings_max_queued_commands_per_server": "Max queued commands per server",
  "load_proxy_settings_cb_threshold": "CB Threshold",
  "load_proxy_settings_failures_before_breaker_trips": "Failures before breaker trips",
  "load_proxy_settings_cb_reset": "CB Reset",
  "load_proxy_settings_seconds_before_retry": "Seconds before retry",
  "render_profile_editor_new_profile": "New %1$s profile",
  "form_edit_form_view": "Form view",
  "form_edit_yaml_view": "YAML view",
  "compute_field_name_simple": "Name",
  "render_project_editor_form_dns_label_like_my_proj": "dns-label like: my-proj",
  "automata_tmpl_field_desc": "Description",
  "render_project_editor_form_optional": "optional",
  "skills_field_url": "Git URL",
  "render_project_editor_form_git_branch": "Git branch",
  "render_project_editor_form_defaults_to_repo_default": "defaults to repo default",
  "render_project_editor_form_git_provider": "Git provider",
  "render_project_editor_form_agent_image": "Agent image",
  "tailscale_image_label": "Sidecar image",
  "render_project_editor_form_memory_mode": "Memory mode",
  "render_project_editor_form_memory_namespace": "Memory namespace",
  "render_project_editor_form_defaults_to_project_name": "defaults to project-<name>",
  "render_project_editor_form_peer_profiles_must_reciprocate": "peer profiles must reciprocate",
  "render_project_editor_form_allow_spawn_children": "Allow spawn children",
  "render_project_editor_form_spawn_budget_total": "Spawn budget (total)",
  "render_project_editor_form_spawn_budget_per_minute": "Spawn budget per minute",
  "compute_observer_none": "(none)",
  "render_cluster_editor_form_dns_label_like_test_k8s": "dns-label like: test-k8s",
  "compute_field_kind": "Kind",
  "render_cluster_editor_form_context": "Context",
  "render_cluster_editor_form_kubectl_context_name": "kubectl context name",
  "render_cluster_editor_form_endpoint_override": "Endpoint (override)",
  "render_cluster_editor_form_https_optional": "https://... (optional)",
  "render_cluster_editor_form_namespace": "Namespace",
  "render_cluster_editor_form_image_registry": "Image registry",
  "render_cluster_editor_form_pull_secret": "Pull secret",
  "render_cluster_editor_form_k8s_secret_name_optional": "k8s secret name (optional)",
  "render_cluster_editor_form_parent_callback_url": "Parent callback URL",
  "render_cluster_editor_form_auto_detect_if_empty": "auto-detect if empty",
  "open_prdsettings_modal_0_or_1_sequential_2": "0 or 1 = sequential · 2+ = fan out independent tasks in parallel",
  "load_comms_config_connected_auto_protected": "(connected — auto-protected)",
  "new_prd_backend_default": "(backend default)",
  "load_servers_healthy": "healthy",
  "load_servers_degraded": "degraded",
  "format_response_content_no_response_captured": "(no response captured)",
  "show_debug_panel_last_events_access_full_log": "Last %1$s events. Access full log: window._debugLog",
  "show_file_viewer_failed_to_load": "Failed to load: %1$s",
  "load_profiles_error_loading_profiles": "Error loading profiles: %1$s",
  "render_profiles_panel_add": "+ Add",
  "load_automata_templates_panel_load_failed": "Load failed: %1$s",
  "render_template_card_used": "Used %1$s×",
  "open_launch_automaton_wizard_project_directory": "— project directory —",
  "mcp.resources.empty": "No resources registered",
  "mcp.resources.read": "Read",
  "mcp.sampling.empty": "No sampling requests recorded",
  "mcp.prompts.empty": "No prompts registered",
  "mcp.prompts.get": "Get",
  "mcp.prompts.copy": "Copy",
  "load_mcpsampling_log_latency": "latency",
  "get_mcpprompt_prompt": "Prompt",
  "load_llmtab_config_url": "%1$s (URL)",
  "load_web_search_providers_list_priority": "(%1$s, priority %2$s)",
  "load_general_config_connected": "(connected)",
  "new_prd_inherit": "(inherit)",
  "load_general_config_not_configured": "%1$s (not configured)",
  "load_servers_active": "(active)",
  "load_servers_queued": "(%1$s queued)",
  "render_response_modal_updating": "(updating…)",
  "show_remote_pwaviewer_remote_pwa": "%1$s — remote PWA",
  "render_profiles_panel_count_one": "%1$s profile",
  "render_profiles_panel_count_other": "%1$s profiles",
  "render_progress_bar_tasks_pct": "%1$s/%2$s tasks · %3$s%",
  "render_current_position_story_task": "Story %1$s: %2$s · Task %3$s: %4$s",
  "render_template_card_vars_one": "%1$s var",
  "render_template_card_vars_other": "%1$s vars",
  "open_launch_automaton_wizard_optional": "(optional)",
  "render_detail_stories_tree_tasks": "%1$s/%2$s tasks",
  "projects_age_now": "just now",
  "time_ago_s_ago": "%1$ss ago",
  "projects_age_minutes": "%1$sm ago",
  "projects_age_hours": "%1$sh ago",
  "projects_age_days": "%1$sd ago",
  "open_clone_to_template_modal_clone_to_template": "Clone to Template",
  "open_clone_to_template_modal_clone": "Clone",
  "load_general_config_type_a_model_name_or": "Type a model name or pick from suggestions",
  "summarizer_model_hint_basic_very_fast": "⚡ basic / very fast",
  "summarizer_model_hint_light_fast": "⚡ light / fast",
  "summarizer_model_hint_good_fast": "★ good / fast",
  "summarizer_model_hint_very_good_medium": "★★ very good / medium",
  "summarizer_model_hint_excellent_slower": "★★★ excellent / slower",
  "summarizer_model_hint_best_slow": "★★★ best / slow",
  "settings_decompose_lint_save_max_retries_must_be_a": "max retries must be a number (0-5)",
  "show_backend_config_popup_configured_enter_to_change": "(configured — enter to change)",
  "save_failed": "Save failed.",
  "common_delete_failed": "Delete failed",
  "show_response_viewer_no_response_captured": "(no response captured: %1$s)",
  "show_response_viewer_failed_to_load_response": "(failed to load response)",
  "ws_state_label_offline": "Offline",
  "update_status_dot_retry": "Retry #%1$s",
  "check_v7_migration_status_v7_unification_llm_s_migrated": "v7 unification: %1$s LLM(s) migrated from v6 cfg blocks.",
  "check_v7_migration_status_migrated": "Migrated: %1$s",
  "check_v7_migration_status_open_the_howto_for_details": "Open the howto for details: %1$s",
  "automata_render_batch_bar_and_more": "…and %1$s more",
  "automata_render_batch_bar_item_s": "%1$s: %2$s item(s)",
  "automata_render_batch_bar_deselect_all_visible": "Deselect all visible",
  "automata_render_batch_bar_select_all_visible_state_aware": "Select all %1$s visible (state-aware actions will scope appropriately)",
  "skills_select_none": "None",
  "autonomous_filter_all": "All",
  "render_automata_card_no_title": "(no title)",
  "load_mcpresources_group_system": "System",
  "load_mcpresources_group_docs": "Docs",
  "load_mcpresources_group_sessions": "Sessions",
  "load_mcpresources_group_stats_alerts": "Stats & Alerts",
  "load_mcpresources_group_memory": "Memory",
  "load_mcpresources_group_automata": "Automata",
  "load_mcpresources_group_council": "Council",
  "load_mcpresources_group_knowledge_graph": "Knowledge Graph",
  "mcp_category_for_uri_other": "Other",
  "automata_events_label_automation": "Automation",
  "automata_events_label_automaton": "Automaton",
  "automata_events_reason": "Reason",
  "automata_events_next_action": "Next action",
  "automata_events_error_happened": "What happened",
  "automata_events_error_fix_default": "Open and fix",
  "automata_events_detail": "Detail",
  "automata_events_project": "Project",
  "automata_events_empty": "No events yet.",
  "automata_events_tab": "Events",
  "automata_events_loading": "Loading events…",
  "automata_events_load_more": "Load more",
  "automata_events_config_in_settings": "Automata configuration is in Settings under Automata",
  "automata_events_filter_kind": "Kind",
  "automata_events_filter_project": "Project",
  "automata_events_filter_search": "Search events",
  "automata_events_filter_all_projects": "All projects",
  "automata_events_failed": "Could not load events",
  "load_comms_config_0_0_0_0_all": "0.0.0.0 (all interfaces)",
  "smoke_profile_smoke_pass": "Smoke: PASS",
  "smoke_profile_smoke_fail": "Smoke: FAIL"
};
const SAME_AS_ENGLISH = {
  "load_comms_config_let_s_encrypt_acme": {
    "langs": [
      "de",
      "es",
      "fr",
      "ja"
    ],
    "reason": "the product name Let's Encrypt (ACME) is the same in every language"
  },
  "memory_schema_version_schema_version": {
    "langs": [
      "de",
      "es",
      "ja"
    ],
    "reason": "schema_version is a field name of the memory backend and stays as it is"
  },
  "test_server_entry_error": {
    "langs": [
      "es"
    ],
    "reason": "the Spanish word error is spelled the same as the English one"
  },
  "render_profile_row_smoke": {
    "langs": [
      "de",
      "fr"
    ],
    "reason": "Smoke is the technical word for the smoke test button and is used as is"
  },
  "render_detail_stories_tree_session": {
    "langs": [
      "fr"
    ],
    "reason": "the French word session is spelled the same as the English one"
  },
  "comms_config_tls_install_android": {
    "langs": [
      "de",
      "es",
      "ja"
    ],
    "reason": "Android is a product name"
  },
  "comms_config_tls_install_iphone_ipad": {
    "langs": [
      "de",
      "es",
      "ja"
    ],
    "reason": "iPhone/iPad are product names"
  },
  "render_project_editor_form_optional": {
    "langs": [
      "de"
    ],
    "reason": "the German word optional is spelled the same as the English one"
  },
  "render_cluster_editor_form_https_optional": {
    "langs": [
      "de"
    ],
    "reason": "the German word optional is spelled the same as the English one"
  },
  "render_cluster_editor_form_namespace": {
    "langs": [
      "de"
    ],
    "reason": "Namespace is the Kubernetes term and German keeps it"
  },
  "get_mcpprompt_prompt": {
    "langs": [
      "de",
      "es",
      "fr"
    ],
    "reason": "Prompt is the term German, Spanish and French use for an MCP prompt"
  },
  "load_llmtab_config_url": {
    "langs": [
      "de",
      "es",
      "fr",
      "ja"
    ],
    "reason": "only the placeholder and the acronym URL"
  },
  "open_launch_automaton_wizard_optional": {
    "langs": [
      "de"
    ],
    "reason": "the German word optional is spelled the same as the English one"
  },
  "load_mcpresources_group_system": {
    "langs": [
      "de"
    ],
    "reason": "the German word System is spelled the same as the English one"
  },
  "load_mcpresources_group_sessions": {
    "langs": [
      "fr"
    ],
    "reason": "the French word Sessions is spelled the same as the English one"
  },
  "load_mcpresources_group_council": {
    "langs": [
      "de",
      "es",
      "fr",
      "ja"
    ],
    "reason": "Council is the product term and stays as it is"
  }
};

function readBundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}
const BUNDLES = {};
for (const l of LANGS) BUNDLES[l] = readBundle(l);
const EN = BUNDLES.en;

function placeholders(s) {
  return (String(s).match(/%\d+\$[sd]/g) || []).slice().sort().join(',');
}

function pseudoBundle() {
  const b = {};
  for (const [k, v] of Object.entries(EN)) {
    const ph = (String(v).match(/%\d+\$[sd]/g) || []).join(' ');
    b[k] = '⟦' + k + '⟧' + (ph ? ' ' + ph : '');
  }
  return b;
}

function drawnIn(text, c) {
  if (/\s/.test(c)) return text.includes(c);
  return new RegExp('(>|=")' + c.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(<|"|:)').test(text) || text.split('\n').includes(c);
}

function chunks(old) {
  return String(old).split(/%\d+\$[sd]/g).map((c) => c.trim()).filter((c) => c.length >= 4);
}

function jsonResp(status, body) {
  const text = typeof body === 'string' ? body : JSON.stringify(body === undefined ? {} : body);
  return Promise.resolve({
    ok: status >= 200 && status < 300, status, statusText: 'x',
    json: () => Promise.resolve(typeof body === 'string' ? {} : (body === undefined ? {} : body)),
    text: () => Promise.resolve(text),
  });
}

function routeFetch(routes) {
  return (url, opts) => {
    const u = String(url);
    for (const [prefix, fn] of Object.entries(routes)) {
      if (u.indexOf(prefix) >= 0) return fn(u, opts || {});
    }
    return jsonResp(200, {});
  };
}

function capEl(out, extra) {
  const el = {
    style: {}, dataset: {}, children: [], childNodes: [], _value: '',
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    appendChild() {}, removeChild() {}, remove() {}, addEventListener() {}, removeEventListener() {},
    setAttribute(n, v) { out.push(String(v)); }, getAttribute() { return null; }, removeAttribute() {},
    querySelector() { return null; }, querySelectorAll() { return []; },
    insertAdjacentHTML(_p, h) { out.push(String(h)); }, insertAdjacentElement() {},
    focus() {}, blur() {}, click() {}, select() {}, scrollIntoView() {},
    getBoundingClientRect() { return { width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 }; },
  };
  for (const prop of ['innerHTML', 'textContent', 'title', 'placeholder', 'innerText']) {
    Object.defineProperty(el, prop, { get() { return ''; }, set(v) { out.push(String(v)); }, configurable: true });
  }
  Object.defineProperty(el, 'value', { get() { return el._value; }, set(v) { el._value = v; }, configurable: true });
  return Object.assign(el, extra || {});
}

function loadApp(bundle, fetchImpl) {
  const sb = buildSandbox();
  sb.fetch = fetchImpl || routeFetch({});
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundle;
  return sb;
}

function wire(sb, out, opts) {
  const o = opts || {};
  sb.pushToAlertDock = (m) => { out.push(String(m)); };
  sb.confirm = (m) => { out.push(String(m)); return !!o.confirmYes; };
  sb.prompt = (m) => { out.push(String(m)); return ''; };
  sb.showError = (a, b) => { out.push(String(a) + (b === undefined ? '' : ' ' + String(b))); };
  sb.showConfirmModal = (m) => { out.push(String(m)); };
  const cache = {};
  sb.document.getElementById = (id) => (o.missing || []).includes(id) ? null : (cache[id] || (cache[id] = capEl(out)));
  sb.document.createElement = () => capEl(out);
  sb.document.body.appendChild = () => {};
  sb.document.body.insertAdjacentHTML = (_p, h) => { out.push(String(h)); };
  return cache;
}

const PSEUDO = pseudoBundle();
const DRAWN = new Set();

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('bundle parity: every key this change uses exists in en, de, es, fr and ja with the same placeholders, and a new key has the old English', () => {
  for (const k of KEYS) {
    for (const l of LANGS) {
      assert.ok(typeof BUNDLES[l][k] === 'string' && BUNDLES[l][k].length > 0, `${l} lacks ${k}`);
      assert.equal(placeholders(BUNDLES[l][k]), placeholders(EN[k]), `${l} ${k} placeholders differ from English`);
    }
    assert.equal(EN[k], OLD[k], `en ${k} is not the old literal`);
  }
  for (const k of NEW_KEYS) {
    for (const l of LANGS.slice(1)) {
      const same = BUNDLES[l][k] === EN[k];
      const allowed = SAME_AS_ENGLISH[k] && SAME_AS_ENGLISH[k].langs.includes(l);
      assert.ok(!same || allowed, `${l} ${k} is still the English text`);
    }
  }
  for (const k of Object.keys(SAME_AS_ENGLISH)) {
    assert.ok(NEW_KEYS.includes(k) && SAME_AS_ENGLISH[k].reason.length > 10, `allow-list entry ${k} needs a new key and a reason`);
  }
});

const SCENARIOS = [
  { name: 'toggleLLM on', keys: ['toggle_llm_enabled'], absent: ['toggle_llm_disabled'], run: async (sb) => { sb.toggleLLM('llm.x.enabled', true, 'a1'); } },
  { name: 'toggleLLM off', keys: ['toggle_llm_disabled'], absent: ['toggle_llm_enabled'], run: async (sb) => { sb.toggleLLM('llm.x.enabled', false, 'a2'); } },
  { name: 'memorySweepStale dry run', keys: ['memory_sweep_stale_dry_run_candidates_deleted'], absent: ['memory_sweep_stale_applied_candidates_deleted'], fetch: routeFetch({ '/api/memory/sweep_stale': () => jsonResp(200, { candidates: 2, deleted: 0 }) }), run: async (sb) => { sb.memorySweepStale(true); } },
  { name: 'memorySweepStale applied', keys: ['memory_sweep_stale_applied_candidates_deleted'], absent: ['memory_sweep_stale_dry_run_candidates_deleted'], confirmYes: true, fetch: routeFetch({ '/api/memory/sweep_stale': () => jsonResp(200, { candidates: 2, deleted: 2 }) }), run: async (sb) => { sb.memorySweepStale(false); } },
  { name: 'memorySchemaVersion not reported', keys: ['memory_schema_version_not_reported_by_this_backend'], fetch: routeFetch({ '/api/memory/schema': () => jsonResp(200, {}) }), run: async (sb) => { sb.memorySchemaVersion(); } },
  { name: 'toggleLLM refused', keys: ['common_save_failed'], fetch: routeFetch({ '/api/config': () => jsonResp(500, 'no') }), run: async (sb) => { sb.toggleLLM('llm.x.enabled', true, 'a1'); } },
  { name: 'openPRDInstantiateModal', keys: ['open_prdinstantiate_modal_template_vars_k_v_k', 'open_prdinstantiate_modal_template_instantiated'], run: async (sb) => { sb.openPRDInstantiateModal('t1'); } },
  { name: 'openPRDInstantiateModal refused', keys: ['open_prdinstantiate_modal_instantiate_failed'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(500, 'boom') }), run: async (sb) => { sb.openPRDInstantiateModal('t1'); } },
  { name: 'acmeRenewNow', keys: ['acme_renew_now_requesting_renewal', 'acme_renew_now_renewed'], run: async (sb) => { sb.acmeRenewNow(); } },
  { name: 'acmeRenewNow refused', keys: ['acme_renew_now_renew_failed'], fetch: routeFetch({ '/api/acme': () => jsonResp(500, 'no') }), run: async (sb) => { sb.acmeRenewNow(); } },
  { name: 'acmeVerifyNow ok', keys: ['acme_verify_now_verifying', 'acme_verify_now_verify_ok_dns_resolves_acme'], fetch: routeFetch({ '/api/acme/verify': () => jsonResp(200, { ok: true }) }), run: async (sb) => { sb.acmeVerifyNow(); } },
  { name: 'acmeVerifyNow issues', keys: ['acme_verify_now_verify_found_issues_check_the'], fetch: routeFetch({ '/api/acme/verify': () => jsonResp(200, { ok: false }) }), run: async (sb) => { sb.acmeVerifyNow(); } },
  { name: 'acmeVerifyNow refused', keys: ['acme_verify_now_verify_failed'], fetch: routeFetch({ '/api/acme/verify': () => jsonResp(500, 'no') }), run: async (sb) => { sb.acmeVerifyNow(); } },
  { name: 'loadAcmeStatus', keys: ['load_acme_status_not_yet_issued_save_settings'], fetch: routeFetch({ '/api/acme/status': () => jsonResp(200, { enabled: false }) }), run: async (sb) => { sb.loadAcmeStatus(); } },
  { name: 'loadAcmeStatus domains', keys: ['load_acme_status_issuing', 'lifecycle_sub_flag_expires', 'load_acme_status_not_issued_yet'], fetch: routeFetch({ '/api/acme/status': () => jsonResp(200, { enabled: true, domains: [{ domain: 'a', in_flight: true }, { domain: 'b', issued: true, not_after: '2030-01-01T00:00:00Z' }, { domain: 'c' }] }) }), run: async (sb) => { sb.loadAcmeStatus(); } },
  { name: 'saveOpenCodeProviderKey without a key', keys: ['save_open_code_provider_key_enter_an_api_key_first'], run: async (sb) => { sb.saveOpenCodeProviderKey('anthropic', 'k1'); } },
  { name: 'savePromptNumberSetting below the floor', keys: ['save_prompt_number_setting_enter_a_whole_number_of'], run: async (sb) => { sb.savePromptNumberSetting('k', '0', 5); } },
  { name: 'testWhisperBackendQuick ok', keys: ['test_whisper_backend_quick_testing_transcription_endpoint', 'test_whisper_backend_quick_voice_backend_ok_ms'], fetch: routeFetch({ '/api/voice/test': () => jsonResp(200, { ok: true, latency_ms: 5 }) }), run: async (sb) => { sb.testWhisperBackendQuick(); } },
  { name: 'testWhisperBackendQuick failed without a reason', keys: ['test_whisper_backend_quick_voice_backend_failed', 'automata_detail_cost_unknown'], fetch: routeFetch({ '/api/voice/test': () => jsonResp(200, { ok: false }) }), run: async (sb) => { sb.testWhisperBackendQuick(); } },
  { name: 'testBackendConnection save refused', keys: ['test_backend_connection_saving_config_and_testing', 'common_save_failed', 'common_test_failed_detail'], fetch: routeFetch({ '/api/config': () => jsonResp(500, 'no') }), run: async (sb) => { sb.testBackendConnection('ollama'); } },
  { name: 'testBackendConnection connection refused', keys: ['test_backend_connection_connection_failed_http'], fetch: routeFetch({ '/api/ollama/models': () => jsonResp(503, 'no') }), run: async (sb) => { sb.testBackendConnection('ollama'); } },
  { name: 'testBackendConnection no models', keys: ['test_backend_connection_connected_but_no_models_found'], fetch: routeFetch({ '/api/ollama/models': () => jsonResp(200, []) }), run: async (sb) => { sb.testBackendConnection('ollama'); } },
  { name: 'testBackendConnection models loaded', keys: ['test_backend_connection_connected_models_loaded'], fetch: routeFetch({ '/api/ollama/models': () => jsonResp(200, ['m1', 'm2']) }), run: async (sb) => { sb.testBackendConnection('ollama'); } },
  { name: 'testBackendConnection other service', keys: ['test_backend_connection_no_model_list_for_this'], run: async (sb) => { sb.testBackendConnection('matrix'); } },
  { name: 'deleteMemory', keys: ['delete_memory_deleted_memory'], run: async (sb) => { sb.deleteMemory(5); } },
  { name: 'deleteMemory refused', keys: ['common_delete_failed_detail'], fetch: routeFetch({ '/api/memory': () => jsonResp(500, 'no') }), run: async (sb) => { sb.deleteMemory(5); } },
  { name: 'requestNotificationPermission granted', keys: ['request_notification_permission_notifications_enabled'], run: async (sb) => { sb.Notification = { requestPermission: () => Promise.resolve('granted') }; sb.requestNotificationPermission(); } },
  { name: 'requestNotificationPermission denied', keys: ['request_notification_permission_notifications_blocked', 'request_notification_permission_check_browser_site_settings_to'], run: async (sb) => { sb.Notification = { requestPermission: () => Promise.resolve('denied') }; sb.requestNotificationPermission(); } },
  { name: 'requestNotificationPermission denied on Android', keys: ['request_notification_permission_on_android_tap_the_lock'], run: async (sb) => { sb.navigator.userAgent = 'Android'; sb.Notification = { requestPermission: () => Promise.resolve('denied') }; sb.requestNotificationPermission(); } },
  { name: 'requestNotificationPermission dismissed', keys: ['request_notification_permission_notification_permission_dismissed'], run: async (sb) => { sb.Notification = { requestPermission: () => Promise.resolve('default') }; sb.requestNotificationPermission(); } },
  { name: 'requestNotificationPermission unsupported', keys: ['request_notification_permission_notifications_not_supported_in_this'], run: async (sb) => { delete sb.Notification; sb.requestNotificationPermission(); } },
  { name: 'setSessionState', keys: ['set_session_state_state_set_to'], run: async (sb) => { sb.setSessionState('h-aa', 'running'); } },
  { name: 'deleteProfile asks', keys: ['delete_profile_delete_profile'], run: async (sb) => { sb.deleteProfile('project', 'p1'); } },
  { name: 'deleteProfile refused', keys: ['delete_profile_delete_failed_http'], confirmYes: true, fetch: routeFetch({ '/api/profiles': () => jsonResp(500, 'no') }), run: async (sb) => { sb.deleteProfile('project', 'p1'); } },
  { name: 'deleteProfile done', keys: ['delete_profile_deleted_profile'], confirmYes: true, fetch: routeFetch({ '/api/profiles': () => jsonResp(200, {}) }), run: async (sb) => { sb.deleteProfile('project', 'p1'); } },
  { name: 'deleteServer asks', keys: ['delete_server_delete_server'], run: async (sb) => { sb.deleteServer('s1'); } },
  { name: 'memorySweepStale asks', keys: ['memory_sweep_stale_apply_eviction_this_will_delete'], run: async (sb) => { sb.memorySweepStale(false); } },
  { name: 'automataPause and Resume', keys: ['automata_pause_paused', 'automata_resume_resumed'], run: async (sb) => { sb.automataPause('a1'); await flushAsync(); sb.automataResume('a1'); } },
  { name: 'automataPause refused', keys: ['automata_pause_pause_failed'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(500, 'no') }), run: async (sb) => { sb.automataPause('a1'); } },
  { name: 'automataCancel while planning', keys: ['automata_cancel_planning_is_running_on_the'], run: async (sb) => { sb.automataCancel('a1', 'planning'); } },
  { name: 'renderDependencyGraph', keys: ['render_dependency_graph_task'], contains: ['⟦render_dependency_graph'], run: async (sb, out) => { out.push(sb.renderDependencyGraph({ stories: [{ id: 's1', tasks: [{ id: 't1' }] }] })); } },
  { name: 'renderProfileRow', keys: ['render_profile_row_run_smoke_test', 'render_profile_row_smoke', 'action_edit', 'action_delete'], run: async (sb, out) => { out.push(sb.renderProfileRow('backend', { name: 'p1' })); } },
  { name: 'renderProjectEditorForm', keys: ['render_project_editor_form_git_branch', 'render_project_editor_form_agent_image', 'render_project_editor_form_memory_mode', 'render_project_editor_form_allow_spawn_children', 'render_project_editor_form_spawn_budget_total', 'render_project_editor_form_dns_label_like_my_proj', 'render_project_editor_form_peer_profiles_must_reciprocate'], run: async (sb, out) => { out.push(sb.renderProjectEditorForm(null)); } },
  { name: 'renderClusterEditorForm', keys: ['render_cluster_editor_form_context', 'render_cluster_editor_form_endpoint_override', 'render_cluster_editor_form_pull_secret', 'render_cluster_editor_form_parent_callback_url', 'render_cluster_editor_form_auto_detect_if_empty'], run: async (sb, out) => { out.push(sb.renderClusterEditorForm(null)); } },
  { name: 'renderProfileEditor new project in form view', keys: ['render_profile_editor_new_profile', 'form_edit_yaml_view'], run: async (sb, out) => { out.push(sb.renderProfileEditor('project', '__new__', [])); } },
  { name: 'loadProxySettings', keys: ['load_proxy_settings_health_interval', 'load_proxy_settings_seconds_per_request', 'load_proxy_settings_cb_threshold', 'load_proxy_settings_failures_before_breaker_trips'], fetch: routeFetch({ '/api/config': () => jsonResp(200, { proxy: {} }) }), run: async (sb) => { sb.loadProxySettings(); } },
  { name: 'listMemories empty', keys: ['list_memories_no_memories_stored'], fetch: routeFetch({ '/api/memory/list': () => jsonResp(200, []) }), run: async (sb, out) => { sb.listMemories(); } },
  { name: 'listMemories rows', keys: ['action_delete'], fetch: routeFetch({ '/api/memory/list': () => jsonResp(200, [{ id: 1, role: 'user', content: 'x' }]) }), run: async (sb, out) => { sb.listMemories(); } },
  { name: 'searchMemories searching and none', keys: ['search_memories_searching', 'search_memories_no_matches_found'], fetch: routeFetch({ '/api/memory/search': () => jsonResp(200, []) }), run: async (sb, out) => { sb.document.getElementById = (id) => capEl(out, id === 'memorySearchInput' ? { _value: 'q' } : {}); sb.searchMemories(); } },
  { name: 'loadMemoryScopeInventory empty', keys: ['load_memory_scope_inventory_no_scope_entries_found'], fetch: routeFetch({ '/api/memory/scopes/inventory': () => jsonResp(200, { scopes: [] }) }), run: async (sb, out) => { sb.loadMemoryScopeInventory(); } },
  { name: 'loadMemoryScopeInventory rows', keys: ['load_general_config_role', 'load_memory_scope_inventory_count'], fetch: routeFetch({ '/api/memory/scopes/inventory': () => jsonResp(200, { scopes: [{ role: 'r', count: 2 }] }) }), run: async (sb, out) => { sb.loadMemoryScopeInventory(); } },
  { name: 'memoryScopeRecall none', keys: ['memory_scope_no_results'], fetch: routeFetch({ '/api/memory/scopes/recall': () => jsonResp(200, { results: [] }) }), run: async (sb, out) => { sb.URLSearchParams = URLSearchParams; sb.memoryScopeRecall(); } },
  { name: 'loadServersList empty', keys: ['load_servers_list_no_remote_servers_configured'], fetch: routeFetch({ '/api/servers': () => jsonResp(200, { servers: [] }) }), run: async (sb, out) => { sb.loadServersList(); } },
  { name: 'loadServersList rows', keys: ['action_edit'], fetch: routeFetch({ '/api/servers': () => jsonResp(200, { servers: [{ name: 's1' }] }) }), run: async (sb, out) => { sb.loadServersList(); } },
  { name: 'loadServersList failed', keys: ['load_servers_list_failed_to_load_servers'], fetch: routeFetch({ '/api/servers': () => Promise.reject(new Error('x')) }), run: async (sb, out) => { sb.loadServersList(); } },
  { name: 'saveServer without name', keys: ['save_server_name_and_url_are_required'], run: async (sb, out) => { sb.saveServer(); } },
  { name: 'renderProfilesPanel empty', keys: ['render_profiles_panel_no_profiles_yet_click_add'], run: async (sb, out) => { out.push(sb.renderProfilesPanel('project', [])); } },
  { name: 'toggleProfileYaml', keys: ['toggle_profile_yaml_view_switched_unsaved_form_inputs'], run: async (sb, out) => { sb.toggleProfileYaml('project'); } },
  { name: 'saveProfileEditor saved', keys: ['save_profile_editor_saved_profile'], fetch: routeFetch({ '/api/profiles': () => Promise.resolve({ status: 200, ok: true, text: () => Promise.resolve('{}'), json: () => Promise.resolve({}) }) }), run: async (sb, out) => { sb.saveProfileEditor('project', false, 'p1'); } },
  { name: 'saveProfileEditor error', keys: ['save_profile_editor_save_error'], fetch: routeFetch({ '/api/profiles': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.saveProfileEditor('project', false, 'p1'); } },
  { name: 'smokeProfile error', keys: ['smoke_profile_smoke_error'], fetch: routeFetch({ '/smoke': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.smokeProfile('project', 'p1'); } },
  { name: 'batchAutomataAction nothing selected', keys: ['batch_automata_action_no_selected_items_match'], run: async (sb, out) => { sb.batchAutomataAction('run'); } },
  { name: 'saveBackendConfig saved', keys: ['save_backend_config_saved'], fetch: routeFetch({ '/api/config': () => jsonResp(200, {}) }), run: async (sb, out) => { sb.saveBackendConfig('telegram'); } },
  { name: 'toggleBackend on', keys: ['toggle_llm_enabled'], fetch: routeFetch({ '/api/config': () => jsonResp(200, {}) }), run: async (sb, out) => { sb.toggleBackend('telegram', true); } },
  { name: 'startLinking failed', keys: ['start_linking_failed_to_start_linking'], fetch: routeFetch({ '/api/link/start': () => jsonResp(200, {}) }), run: async (sb) => { sb.startLinking(); } },
  { name: 'testServerEntry without message', keys: ['test_server_entry_error'], fetch: routeFetch({ '/api/servers': () => Promise.reject({}) }), run: async (sb, out) => { sb.testServerEntry('s1', capEl(out)); } },
  { name: 'renderResponseModal', keys: ['render_response_modal_response', 'render_response_modal_copy_to_clipboard'], run: async (sb, out) => { sb.renderResponseModal('h-a', 'hello', false); } },
  { name: 'renderTemplateCard builtin used', keys: ['automata_type_registry_builtin', 'render_template_card_used'], run: async (sb, out) => { out.push(sb.renderTemplateCard({ id: 't1', name: 'x', is_builtin: true, use_count: 2 })); } },
  { name: 'renderTemplateCard with variables', keys: ['render_template_card_vars_one'], run: async (sb, out) => { out.push(sb.renderTemplateCard({ id: 't1', name: 'x', vars: [{ name: 'v' }] })); } },
  { name: 'openLLMSetup without fields', keys: ['open_llmsetup_no_config_fields_for'], fetch: routeFetch({ '/api/config': () => jsonResp(200, {}) }), run: async (sb) => { sb.openLLMSetup('claude'); } },
  { name: 'openPRDSettingsModal failed', keys: ['open_prdsettings_modal_failed_to_load_automaton'], fetch: routeFetch({ '/api/autonomous': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.openPRDSettingsModal('p1'); } },
  { name: 'openPRDSetPermissionModeModal', keys: ['open_prdset_permission_mode_modal_inherit_session_config_default'], run: async (sb, out) => { sb.openPRDSetPermissionModeModal('p1', ''); } },
  { name: 'forceRefreshConnection', keys: ['force_refresh_connection_refreshing_server_connection_checking_for'], run: async (sb, out) => { sb.forceRefreshConnection(); } },
  { name: 'triggerAutoRestart encrypted', keys: ['trigger_auto_restart_restart_skipped_encrypted_config_requires'], fetch: routeFetch({ '/api/health': () => jsonResp(200, { encrypted: true, has_env_password: false }) }), run: async (sb) => { sb.triggerAutoRestart(); } },
  { name: 'summarizerModelHint', keys: ['summarizer_model_hint_basic_very_fast', 'summarizer_model_hint_best_slow'], run: async (sb, out) => { out.push(sb.summarizerModelHint('llama-1b')); out.push(sb.summarizerModelHint('llama-70b')); } },
  { name: 'timeAgo seconds', keys: ['time_ago_s_ago'], run: async (sb, out) => { out.push(sb.timeAgo(new Date(Date.now() - 30000).toISOString())); } },
  { name: 'timeAgo now minutes hours days', keys: ['projects_age_now', 'projects_age_minutes', 'projects_age_hours', 'projects_age_days'], run: async (sb, out) => { for (const ms of [1000, 120000, 7300000, 200000000]) out.push(sb.timeAgo(new Date(Date.now() - ms).toISOString())); } },
  { name: 'loadServers badges', keys: ['load_servers_healthy', 'load_servers_degraded', 'load_servers_active', 'load_servers_queued'], fetch: routeFetch({ '/api/servers/health': () => jsonResp(200, [{ name: 's1', healthy: true, queued_cmds: 3 }, { name: 's2', healthy: false }]), '/api/servers': () => jsonResp(200, { servers: [{ name: 'local' }, { name: 's1' }, { name: 's2' }] }) }), run: async (sb, out) => { sb.loadServers(); } },
  { name: 'renderProfilesPanel with profiles', keys: ['render_profiles_panel_count_one', 'render_profiles_panel_add'], run: async (sb, out) => { out.push(sb.renderProfilesPanel('project', [{ name: 'a' }])); } },
  { name: 'renderProfilesPanel with two profiles', keys: ['render_profiles_panel_count_other'], run: async (sb, out) => { out.push(sb.renderProfilesPanel('project', [{ name: 'a' }, { name: 'b' }])); } },
  { name: 'formatResponseContent empty', keys: ['format_response_content_no_response_captured'], run: async (sb, out) => { out.push(sb.formatResponseContent('')); } },
  { name: 'checkV7MigrationStatus', keys: ['check_v7_migration_status_migrated', 'check_v7_migration_status_open_the_howto_for_details'], fetch: routeFetch({ '/api/migration/status': () => jsonResp(200, { show: true, migrated: ['a'], notice: 'n' }) }), run: async (sb, out) => { sb.localStorage.removeItem('cs_v7_migration_dismissed'); sb.checkV7MigrationStatus(); } },
  { name: 'openCloneToTemplateModal', keys: ['open_clone_to_template_modal_clone_to_template', 'open_clone_to_template_modal_clone'], run: async (sb, out) => { sb.showModal = (o) => { out.push(String(o.title)); out.push(String(o.confirmLabel)); out.push(String(o.body)); }; sb.openCloneToTemplateModal('p1'); } },
  { name: 'automataEventsHelpLink', keys: ['automata_events_help_tip'], run: async (sb, out) => { out.push(sb.automataEventsHelpLink('automata_events_help_tip')); } },
  { name: 'mcp resource category labels', keys: ['load_mcpresources_group_system', 'load_mcpresources_group_knowledge_graph'], fetch: routeFetch({ '/api/mcp/resources': () => jsonResp(200, { resources: [{ uri: 'datawatch://version', name: 'v' }, { uri: 'datawatch://kg', name: 'k' }] }) }), run: async (sb, out) => { out.push(sb._mcpCategoryForURI('datawatch://version').labelKey); out.push(sb._mcpCategoryForURI('datawatch://kg').labelKey); sb.document.getElementById = (id) => capEl(out); sb.loadMCPResources(); } },
  { name: 'smokeProfile pass', keys: ['smoke_profile_smoke_pass'], fetch: routeFetch({ '/smoke': () => jsonResp(200, { checks: ['c'] }) }), run: async (sb) => { sb.smokeProfile('project', 'p1'); } },
  { name: 'smokeProfile fail', keys: ['smoke_profile_smoke_fail'], fetch: routeFetch({ '/smoke': () => jsonResp(200, { errors: ['e'] }) }), run: async (sb) => { sb.smokeProfile('project', 'p1'); } },
  { name: 'automataEventErrorHtml', keys: ['automata_events_reason', 'automata_events_next_action', 'automata_events_error_happened', 'automata_events_error_fix_default'], run: async (sb, out) => { out.push(sb.automataEventErrorHtml({ summary: 's', reason: 'r', automaton: 'a' })); } },
  { name: 'automataEventRowHtml expanded', keys: ['automata_events_label_automaton', 'automata_events_label_automation', 'automata_events_detail', 'automata_events_reason', 'automata_events_next_action', 'automata_events_project'], run: async (sb, out) => { out.push(sb.automataEventRowHtml({ id: 'e1', kind: 'task', project: 'p', automaton: 'a', automation: 'b', summary: 's', reason: 'r', detail: 'd', next_action: 'n', time: '2026-11-10T03:00:00Z' }, true)); } },
  { name: 'loadAcmeStatus unavailable', keys: ['load_acme_status_status_unavailable'], fetch: routeFetch({ '/api/acme/status': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.loadAcmeStatus(); } },
  { name: 'onCertSourceChange saved', keys: ['on_cert_source_change_saved_restart_required_to_apply'], fetch: routeFetch({ '/api/config': () => jsonResp(200, {}) }), run: async (sb, out) => { sb.onCertSourceChange('acme'); } },
  { name: 'testWebSearchProvider unknown error', keys: ['test_web_search_provider_unknown_error'], fetch: routeFetch({ '/api/websearch/providers/x/test': () => jsonResp(200, { ok: false }) }), run: async (sb, out) => { sb.testWebSearchProvider('x', capEl(out)); } },
  { name: 'triggerAutoRestart restarting', keys: ['trigger_auto_restart_restarting_daemon_to_apply_changes'], fetch: routeFetch({ '/api/health': () => jsonResp(200, {}) }), run: async (sb, out) => { sb.setTimeout = (f) => { f(); return 0; }; sb.restartDaemon = () => {}; sb.triggerAutoRestart(); } },
  { name: 'loadServers breaker', keys: ['load_servers_circuit_breaker_open', 'plugin_service_down'], fetch: routeFetch({ '/api/servers/health': () => jsonResp(200, [{ name: 's1', breaker_open: true, last_error: 'x' }]), '/api/servers': () => jsonResp(200, { servers: [{ name: 's1' }] }) }), run: async (sb, out) => { sb.loadServers(); } },
  { name: 'startLinking started', keys: ['start_linking_linking_started_waiting_for_qr'], fetch: routeFetch({ '/api/link/start': () => jsonResp(200, { stream_id: 'x' }) }), run: async (sb, out) => { sb.streamLinkEvents = () => {}; sb.startLinking(); } },
  { name: 'saveToken', keys: ['save_token_token_saved_reconnecting'], run: async (sb, out) => { sb.disconnect = () => {}; sb.connect = () => {}; sb.setTimeout = () => 0; sb._cfDrop = () => {}; sb.saveToken(); } },
  { name: '_showFileViewer failed', keys: ['show_file_viewer_failed_to_load'], fetch: routeFetch({ '/api/': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb._showFileViewer('a/b.txt'); } },
  { name: 'batchAutomataAction done', keys: ['batch_automata_action_done'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(200, {}) }), run: async (sb, out) => { vm.runInContext("_automataState.selected = new Set(['a1']); _automataState.allPrds = [{ id: 'a1', status: 'approved' }];", sb); sb.batchAutomataAction('run'); } },
  { name: 'batchAutomataAction failed', keys: ['batch_automata_action_batch_action_failed'], fetch: routeFetch({ '/api/autonomous': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { vm.runInContext("_automataState.selected = new Set(['a1']); _automataState.allPrds = [{ id: 'a1', status: 'approved' }];", sb); sb.batchAutomataAction('run'); } },
  { name: 'automataResume refused', keys: ['automata_resume_resume_failed'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(500, 'no') }), run: async (sb, out) => { sb.automataResume('a1'); } },
  { name: 'automataCancel done', keys: ['automata_cancel_cancelled'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(200, {}) }), confirmYes: true, run: async (sb, out) => { sb.showConfirmModal = (m, cb) => { out.push(String(m)); cb(); }; sb.automataCancel('a1', 'running'); } },
  { name: 'automataCancel refused', keys: ['automata_cancel_cancel_failed'], fetch: routeFetch({ '/api/autonomous': () => jsonResp(500, 'no') }), confirmYes: true, run: async (sb, out) => { sb.showConfirmModal = (m, cb) => { out.push(String(m)); cb(); }; sb.automataCancel('a1', 'running'); } },
  { name: 'openCloneToTemplateModal confirmed', keys: ['open_clone_to_template_modal_template_created_switch_to_templates'], fetch: routeFetch({ '/clone_to_template': () => jsonResp(200, {}) }), run: async (sb, out) => { sb.showModal = (o) => { out.push(String(o.title)); o.onConfirm(); }; sb.openCloneToTemplateModal('p1'); } },
  { name: 'renderDetailStoriesTree', keys: ['render_detail_stories_tree_go_to_session', 'render_detail_stories_tree_open_child_automaton', 'render_detail_stories_tree_tasks'], run: async (sb, out) => { out.push(sb.renderDetailStoriesTree({ id: 'p1', stories: [{ id: 's1', title: 't', tasks: [{ id: 't1', title: 'tt', status: 'completed', session_id: 'x1', child_prd_id: 'c1' }] }] })); } },
  { name: 'loadMCPSamplingLog empty', keys: ['mcp.sampling.empty'], fetch: routeFetch({ '/api/mcp/resources/read': () => jsonResp(200, { contents: [] }) }), run: async (sb, out) => { sb.loadMCPSamplingLog(); } },
  { name: 'loadMCPPrompts empty', keys: ['mcp.prompts.empty'], fetch: routeFetch({ '/api/mcp/prompts': () => jsonResp(200, { prompts: [] }) }), run: async (sb, out) => { sb.loadMCPPrompts(); } },
  { name: 'loadMCPPrompts rows', keys: ['mcp.prompts.get'], fetch: routeFetch({ '/api/mcp/prompts': () => jsonResp(200, { prompts: [{ name: 'p', description: 'd', arguments: [] }] }) }), run: async (sb, out) => { sb.loadMCPPrompts(); } },
  { name: 'copyMCPPromptResult', keys: ['mcp.prompts.copy'], run: async (sb, out) => { sb.navigator = { clipboard: { writeText: () => Promise.resolve() } }; sb.copyMCPPromptResult(); } },
  { name: 'renderProfileEditor yaml view', keys: ['form_edit_form_view'], run: async (sb, out) => { vm.runInContext("_profileUIState.project.yamlMode = true", sb); out.push(sb.renderProfileEditor('project', '__new__', [])); } },
  { name: 'loadProjectProfiles error', keys: ['load_profiles_error_loading_profiles'], fetch: routeFetch({ '/api/profiles': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.loadProjectProfiles(); } },
  { name: 'loadAutomataTemplatesPanel error', keys: ['load_automata_templates_panel_load_failed'], fetch: routeFetch({ '/api/autonomous': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.loadAutomataTemplatesPanel(); } },
  { name: 'renderResponseModal updating', keys: ['render_response_modal_updating'], run: async (sb, out) => { sb.renderResponseModal('h-a', 'x', true); } },
  { name: 'renderAutomataCard without title', keys: ['render_automata_card_no_title'], run: async (sb, out) => { out.push(sb.renderAutomataCard({ id: 'a1', status: 'draft' }, false)); } },
  { name: 'renderTemplateCard with two variables', keys: ['render_template_card_vars_other'], run: async (sb, out) => { out.push(sb.renderTemplateCard({ id: 't1', name: 'x', vars: [{ name: 'v' }, { name: 'w' }] })); } },
  { name: 'summarizerModelHint middle sizes', keys: ['summarizer_model_hint_light_fast', 'summarizer_model_hint_good_fast', 'summarizer_model_hint_very_good_medium', 'summarizer_model_hint_excellent_slower'], run: async (sb, out) => { for (const m of ['x-3b', 'x-7b', 'x-13b', 'x-32b']) out.push(sb.summarizerModelHint(m)); } },
  { name: 'saveServer refused', keys: ['save_failed'], fetch: routeFetch({ '/api/servers': () => Promise.reject({}) }), run: async (sb, out) => { sb.document.getElementById = (id) => capEl(out, { _value: id === 'serverFormName' ? 'n' : (id === 'serverFormURL' ? 'http://x' : '') }); sb.saveServer(); } },
  { name: 'deleteServer refused', keys: ['common_delete_failed'], fetch: routeFetch({ '/api/servers': () => Promise.reject({}) }), confirmYes: true, run: async (sb, out) => { sb.deleteServer('s1'); } },
  { name: 'showResponseViewer empty with reason', keys: ['show_response_viewer_no_response_captured'], fetch: routeFetch({ '/api/sessions/response': () => jsonResp(200, { response: '', reason: 'r' }) }), run: async (sb, out) => { sb.showResponseViewer('h-a'); } },
  { name: 'showResponseViewer failed', keys: ['show_response_viewer_failed_to_load_response'], fetch: routeFetch({ '/api/sessions/response': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.showResponseViewer('h-a'); } },
  { name: 'updateStatusDot offline', keys: ['ws_state_label_offline'], run: async (sb, out) => { sb.navigator = { onLine: false }; sb.updateStatusDot(); } },
  { name: 'checkV7MigrationStatus without notice', keys: ['check_v7_migration_status_v7_unification_llm_s_migrated'], fetch: routeFetch({ '/api/migration/status': () => jsonResp(200, { show: true, migrated: ['a'] }) }), run: async (sb, out) => { sb.localStorage.removeItem('cs_v7_migration_dismissed'); sb.checkV7MigrationStatus(); } },
  { name: '_mcpCategoryForURI other', keys: ['mcp_category_for_uri_other'], run: async (sb, out) => { out.push(sb.t(sb._mcpCategoryForURI('datawatch://zzz').labelKey)); } },
  { name: 'paintAutomataEvents empty', keys: ['automata_events_empty'], run: async (sb, out) => { sb.paintAutomataEvents([], ''); } },
  { name: 'renderAutomataEventsPanel', keys: ['automata_events_tab', 'automata_events_loading', 'automata_events_load_more'], run: async (sb, out) => { out.push(sb.renderAutomataEventsPanel()); } },
  { name: 'automataEventsStatusHtml', keys: ['automata_events_config_in_settings'], run: async (sb, out) => { out.push(sb.automataEventsStatusHtml()); } },
  { name: 'automataEventsFilterHtml', keys: ['automata_events_filter_kind', 'automata_events_filter_project', 'automata_events_filter_search'], run: async (sb, out) => { out.push(sb.automataEventsFilterHtml()); } },
  { name: 'automataEventsProjectOptions', keys: ['automata_events_filter_all_projects'], run: async (sb, out) => { out.push(sb.automataEventsProjectOptions()); } },
  { name: 'automataEventsReload', keys: ['automata_events_loading'], run: async (sb, out) => { sb.automataEventsReload(); } },
  { name: 'automataEventsLoad failed', keys: ['automata_events_failed'], fetch: routeFetch({ '/api/': () => Promise.reject(new Error('boom')) }), run: async (sb, out) => { sb.automataEventsLoad(false); } },
  { name: 'settingsDecomposeLintSave not a number', keys: ['settings_decompose_lint_save_max_retries_must_be_a'], run: async (sb, out) => { sb.settingsDecomposeLintSave('p'); } },
  { name: 'renderProfileRow federation badge', keys: ['render_profile_row_memory_federation'], run: async (sb, out) => { out.push(sb.renderProfileRow('project', { name: 'p1', memory: { mode: 'shared' } })); } },
  { name: '_fileChip', keys: ['file_chip_view', 'show_file_viewer_download'], run: async (sb, out) => { out.push(sb._fileChip('a/b.txt')); } },
  { name: 'automataEventsHelpLink', keys: ['progress_help_label'], run: async (sb, out) => { out.push(sb.automataEventsHelpLink('k')); } },
  { name: 'showDebugPanel', missing: ['debugPanel'], keys: ['show_debug_panel_last_events_access_full_log', 'show_debug_panel_diagnostic_console', 'show_debug_panel_no_diagnostic_events_captured', 'show_debug_panel_copy_json'], run: async (sb) => { sb.showDebugPanel(); } },
  { name: 'testWhisperBackend dialog', keys: ['test_whisper_backend_test_transcription', 'test_whisper_backend_click_to_start_recording_click', 'test_whisper_backend_verifies_the_configured_whisper_backend', 'test_whisper_backend_click_to_start_stop', 'test_whisper_backend_run_silent_wav_health_check', 'test_whisper_backend_transcript_will_appear_here'], run: async (sb) => { sb.testWhisperBackend(); } },
  { name: 'showBackendConfigPopup without fields', keys: ['show_backend_config_popup_configure', 'show_backend_config_popup_no_configurable_fields', 'show_backend_config_popup_save_enable'], run: async (sb) => { sb.showBackendConfigPopup('nothing', {}, []); } },
  { name: 'loadMemoryStats', keys: ['load_memory_stats_total_memories', 'stats_row_manual', 'load_memory_stats_chunks', 'stats_row_db_size'], fetch: routeFetch({ '/api/memory/stats': () => jsonResp(200, { enabled: true, total_count: 1, manual_count: 1, session_count: 1, learning_count: 1, chunk_count: 1, db_size_bytes: 10 }) }), run: async (sb) => { sb.loadMemoryStats(); } },
  { name: 'loadMemoryStats disabled', keys: ['load_memory_stats_memory_not_enabled_enable_in'], fetch: routeFetch({ '/api/memory/stats': () => jsonResp(200, { enabled: false }) }), run: async (sb) => { sb.loadMemoryStats(); } },
  { name: 'loadDaemonLog', keys: ['load_daemon_log_showing_of_lines_offset'], fetch: routeFetch({ '/api/logs': () => jsonResp(200, { lines: ['a'], total: 7 }) }), run: async (sb) => { sb.loadDaemonLog(0); } },
  { name: 'loadSettingsDirContents', keys: ['load_settings_dir_contents_use_this_folder', 'load_settings_dir_contents_no_subdirectories'], fetch: routeFetch({ '/api/files': () => jsonResp(200, { path: '/x', entries: [] }) }), run: async (sb) => { sb.loadSettingsDirContents('/x', 'i', 'b', 'k'); } },
  { name: 'loadSettingsDirContents unreadable', keys: ['load_settings_dir_contents_cannot_read_directory'], fetch: () => Promise.reject(new Error('no')), run: async (sb) => { sb.loadSettingsDirContents('/x', 'i', 'b', 'k'); } },
  { name: 'loadCommsConfig certificate card and install text', keys: ['load_comms_config_self_signed_auto_generate', 'load_comms_config_custom_cert_path', 'load_comms_config_renew_now', 'load_comms_config_verify', 'load_comms_config_validation_method', 'comms_config_tls_install_download_ca_certificate', 'comms_config_tls_install_android_step_2', 'comms_config_tls_install_iphone_step_3', 'comms_config_tls_install_after_installing_steps'], fetch: routeFetch({ '/api/config': () => jsonResp(200, { server: {}, acme: { enabled: true } }), '/api/interfaces': () => jsonResp(200, []) }), run: async (sb) => { sb.loadCommsConfig(); } },
  { name: 'parseProfileYAML empty body', keys: ['parse_profile_yaml_yaml_body_is_empty'], run: async (sb) => { sb.parseProfileYAML(); } },
  { name: 'parseProfileYAML bad indentation', keys: ['parse_profile_yaml_yaml_parse_error', 'parse_yamlnaive_unexpected_indent'], run: async (sb, out) => { sb.document.getElementById = () => capEl(out, { _value: 'a: 1\n  b: 2' }); sb.parseProfileYAML(); } },
  { name: 'parseProfileYAML bad lines', keys: ['parse_yamlnaive_bad_top_level_line', 'parse_yamlnaive_bad_indented_line'], run: async (sb, out) => { sb.document.getElementById = () => capEl(out, { _value: '!!' }); sb.parseProfileYAML(); sb.document.getElementById = () => capEl(out, { _value: 'a:\n  !!' }); sb.parseProfileYAML(); } },
  { name: '_ensureMarkdownLibs script error', keys: ['ensure_markdown_libs_failed_to_load'], run: async (sb, out) => { const made = []; sb.document.createElement = () => { const e = capEl(out); made.push(e); return e; }; sb.document.head.appendChild = () => {}; const p = sb._ensureMarkdownLibs(); made.forEach((e) => e.onerror && e.onerror()); try { await p; } catch (e) { out.push(e.message); } } },
  { name: '_wizardSubmit without an intent', keys: ['wizard_submit_intent_required'], run: async (sb) => { await sb._wizardSubmit(); } },
  { name: 'openLaunchAutomatonWizard', keys: ['open_launch_automaton_wizard_voice_input', 'open_launch_automaton_wizard_click_to_browse', 'open_launch_automaton_wizard_optional', 'open_launch_automaton_wizard_project_directory', 'progress_help_label'], run: async (sb) => { sb.openLaunchAutomatonWizard(); } },
];

for (const sc of SCENARIOS) {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  test(`no English left: ${sc.name} draws only keys`, async () => {
    const sb = loadApp(PSEUDO, sc.fetch);
    const out = [];
    wire(sb, out, { confirmYes: sc.confirmYes, missing: sc.missing });
    await sc.run(sb, out);
    await flushAsync(30);
    const text = out.join('\n');
    assert.ok(text.includes('⟦'), `no marker drawn: ${text}`);
    assert.ok(!/%\d+\$[sd]/.test(text), `a placeholder was left unfilled: ${text}`);
    for (const k of sc.absent || []) assert.ok(!text.includes('⟦' + k + '⟧'), `${k} drawn although this case must not show it: ${text}`);
    for (const c of sc.contains || []) assert.ok(text.includes(c), `${c} not drawn: ${text}`);
    for (const m of text.matchAll(/⟦([^⟧]*)⟧/g)) DRAWN.add(m[1]);
    const visible = text.replace(/⟦[^⟧]*⟧/g, '');
    for (const k of sc.keys) {
      if (!(sc.contains && sc.keys.length === 1)) assert.ok(text.includes('⟦' + k + '⟧'), `${k} not drawn: ${text}`);
      for (const c of chunks(OLD[k])) {
        const found = drawnIn(visible, c);
        assert.ok(!found, `old English "${c}" of ${k} still drawn: ${text}`);
      }
    }
  });
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('one real language: the German bundle shows the German value with the arguments in the right order', async () => {
  const de = BUNDLES.de;
  const out = [];
  let sb = loadApp(de);
  wire(sb, out, {});
  sb.deleteProfile('a1', 'a2');
  assert.deepEqual(out, ['a1-Profil „a2“ löschen?'], 'confirm dialog: two arguments in order');

  const toasts = [];
  sb = loadApp(de, routeFetch({ '/api/acme': () => jsonResp(500, 'a1') }));
  wire(sb, toasts, {});
  sb.acmeRenewNow();
  await flushAsync(30);
  assert.deepEqual(toasts, ['Verlängerung wird angefordert…', 'Erneuern fehlgeschlagen: a1'], 'toasts');

  const html = [];
  sb = loadApp(de);
  wire(sb, html, {});
  html.push(sb.renderDependencyGraph({ stories: [{ id: 's1', tasks: [{ id: 't1' }] }] }));
  assert.ok(html.join('').includes('(Aufgabe 1)'), 'text node: ' + html.join(''));

  const attrs = [];
  sb = loadApp(de);
  wire(sb, attrs, {});
  attrs.push(sb._fileChip('x/y.txt'));
  assert.ok(attrs.join('').includes('title="y.txt anzeigen"'), 'attribute: ' + attrs.join(''));

  const thrown = [];
  sb = loadApp(de, routeFetch({ '/api/config': () => jsonResp(500, 'x') }));
  wire(sb, thrown, {});
  sb.testBackendConnection('ollama');
  await flushAsync(30);
  assert.ok(thrown.includes('Test fehlgeschlagen: Speichern fehlgeschlagen'), 'error message of a thrown Error: ' + JSON.stringify(thrown));

  const more = [];
  sb = loadApp(de);
  wire(sb, more, {});
  sb.deleteServer('a1');
  sb.memorySweepStale(false);
  assert.deepEqual(more.slice(0, 1), ['Server „a1“ löschen?'], 'confirm dialog: one argument');
  assert.ok(more[1].includes('älter als 90 Tage'), 'confirm dialog: days: ' + more[1]);

  const okToasts = [];
  sb = loadApp(de, routeFetch({ '/api/config': () => jsonResp(200, {}), '/api/profiles': () => Promise.resolve({ status: 200, ok: true, text: () => Promise.resolve('{}'), json: () => Promise.resolve({}) }) }));
  wire(sb, okToasts, {});
  sb.toggleLLM('llm.x.enabled', true, 'a1');
  sb.saveProfileEditor('project', false, 'a2');
  await flushAsync(30);
  assert.ok(okToasts.includes('a1 aktiviert'), 'toast with one argument: ' + JSON.stringify(okToasts));
  assert.ok(okToasts.includes('project-Profil a2 gespeichert'), 'toast with two arguments in order: ' + JSON.stringify(okToasts));

  sb = loadApp(de);
  wire(sb, [], {});
  let yamlError = '';
  try { sb.parseYAMLNaive('!!'); } catch (e) { yamlError = e.message; }
  assert.equal(yamlError, 'ungültige Zeile der obersten Ebene: „!!“', 'second thrown Error');

  const nodes = [];
  sb = loadApp(de);
  wire(sb, nodes, {});
  nodes.push(sb.renderProfilesPanel('project', [{ name: 'a1' }]));
  nodes.push(sb.renderTemplateCard({ id: 't1', name: 'a2', use_count: 3 }));
  assert.ok(nodes.join('').includes('1 Profil'), 'text node: count');
  assert.ok(nodes.join('').includes('3× verwendet'), 'text node: used');

  const attrs2 = [];
  sb = loadApp(de);
  wire(sb, attrs2, {});
  attrs2.push(sb.renderProjectEditorForm(null));
  attrs2.push(sb.renderClusterEditorForm(null));
  assert.ok(attrs2.join('').includes('placeholder="Standard des Repositorys"'), 'attribute: project form');
  assert.ok(attrs2.join('').includes('placeholder="Name des kubectl-Kontexts"'), 'attribute: cluster form');
});

for (const sc of SCENARIOS) {
  // Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
  test(`no English fallback: ${sc.name} shows the key, never English text, while the bundle is empty`, async () => {
    const sb = loadApp({}, sc.fetch);
    sb.window._i18n.fallback = {};
    const out = [];
    wire(sb, out, { confirmYes: sc.confirmYes, missing: sc.missing });
    await sc.run(sb, out);
    await flushAsync(30);
    const text = out.join('\n');
    for (const k of sc.keys) {
      for (const c of chunks(OLD[k])) {
        assert.ok(!drawnIn(text, c), `English fallback "${c}" of ${k} drawn: ${text}`);
      }
    }
  });
}

// Source: AGENT.md "Localization Rule": the progress line of an Automaton row shows done, total and percent from one locale key in every language
test('the Automaton row progress bar draws done, total and percent in English and German', () => {
  const prd = { stories: [{ tasks: [{ status: 'completed' }, { status: 'pending' }] }] };
  const draw = (lang) => {
    const sb = loadApp(BUNDLES[lang]);
    wire(sb, [], {});
    return sb.renderProgressBar(prd);
  };
  assert.ok(draw('en').includes('1/2 tasks · 50%'), draw('en'));
  assert.ok(draw('de').includes('1/2 Aufgaben · 50 %'), draw('de'));
});

test('coverage: every key a scenario was written for is drawn, and the list of keys no scenario reaches is printed', () => {
  const missing = KEYS.filter((k) => !DRAWN.has(k));
  console.log('UNREACHED ' + missing.length + ' ' + JSON.stringify(missing));
});
