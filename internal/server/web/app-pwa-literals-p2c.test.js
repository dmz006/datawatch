'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { makeStubElement, buildSandbox, loadScript, flushAsync } = require('./testutil_browser_stub.js');

const LANGS = ['en', 'de', 'es', 'fr', 'ja'];

const NEW_KEYS = [
  ["prd_panel_body_html_children", "Children"],
  ["render_prd_row_from", "from %1$s"],
  ["render_prd_row_llm", "LLM: %1$s"],
  ["render_prd_row_inherit", "inherit"],
  ["render_prd_row_parent_automaton_task", "parent automaton %1$s task %2$s"],
  ["render_prd_row_parent", "parent %1$s"],
  ["render_prd_row_recursion_depth_from_root", "recursion depth from a root automaton"],
  ["render_prd_row_depth", "depth %1$s"],
  ["render_prd_row_no_stories_yet", "no stories yet"],
  ["render_prd_row_decisions_log", "Decisions log (%1$s)"],
  ["render_prd_row_block", "%1$s block"],
  ["render_prd_row_verdict_one", "%1$s verdict"],
  ["render_prd_row_verdict_other", "%1$s verdicts"],
  ["render_prd_row_scroll_to_this_automaton", "Scroll to this automaton's row"],
  ["render_prd_row_no_title", "(no title)"],
  ["render_prd_row_depth_stories_tasks", "depth %1$s · %2$ss/%3$st"],
  ["render_prd_row_children", "Children (%1$s)"],
  ["render_prd_row_stories_tasks_decisions", "%1$s stories · %2$s tasks · %3$s decisions"],
  ["render_story_approve_this_story", "Approve this story"],
  ["render_story_reject_this_story", "Reject this story"],
  ["render_story_edit_title_description", "Edit title + description"],
  ["render_story_edit_planned_files", "Edit planned files"],
  ["render_story_override_execution_profile", "Override execution profile (current: %1$s)"],
  ["render_story_override_llm_for_this_story_set", "Override LLM for this story (set)"],
  ["render_story_override_llm_for_this_story", "Override LLM for this story"],
  ["render_story_remove_this_story_and_its_tasks", "Remove this story and its tasks"],
  ["render_story_per_story_execution_profile_override", "Per-story execution profile override"],
  ["render_story_prof", "prof: %1$s"],
  ["render_story_per_story_llm_override", "Per-story LLM override"],
  ["render_story_files", "Files:"],
  ["render_story_conflicts_with_story", "conflicts with story %1$s"],
  ["render_story_collapse_story", "Collapse story"],
  ["render_story_expand_story", "Expand story"],
  ["render_story_rejected", "rejected: %1$s"],
  ["render_story_read_only_extras_active", "%1$s active"],
  ["render_story_read_only_extras_progress", "Progress: %1$s/%2$s tasks · %3$s%"],
  ["render_story_read_only_extras_more", "+%1$s more"],
  ["render_story_read_only_extras_open_worker_session", "Open the worker session that ran this story"],
  ["render_story_read_only_extras_session", "Session"],
  ["render_story_read_only_extras_open_session_status_tab", "Open session Status tab"],
  ["render_task_edit_spec_llm", "Edit spec + LLM"],
  ["render_task_override_llm_queued_task", "Override LLM (queued task)"],
  ["render_task_dir", "dir: %1$s"],
  ["render_task_vfy", "vfy: %1$s"],
  ["render_task_this_task_spec_is_child_automaton", "this task spec is a child automaton spec; executor will Plan + Approve + Run"],
  ["render_task_spawn", "spawn"],
  ["render_task_child", "child"],
  ["render_task_add_planned_files", "Add planned files"],
  ["render_task_collapse", "Collapse"],
  ["render_task_expand", "Expand"],
  ["prd_action_planning_started", "Planning started…"],
  ["prd_action_planning", "Planning…"],
  ["prd_action_action_failed", "Automaton action failed: %1$s"],
  ["prd_action_action_ok", "Automaton action ok"],
  ["render_lifecycle_strip_re_plan", "Re-plan"],
  ["render_lifecycle_strip_clone_to_template", "Clone to Template…"],
  ["render_lifecycle_strip_set_llm", "Set LLM…"],
  ["open_prd_create_modal_project_directory_local_checkout", "— project directory (local checkout) —"],
  ["open_prd_create_modal_local_service_instance_daemon_side", "— Local service instance (daemon-side) —"],
  ["open_prd_create_modal_click_to_browse", "Click to browse"],
  ["open_prd_create_modal_planning_model_optional", "Planning model (optional)"],
  ["open_prd_create_modal_spec_required", "Spec required"],
  ["open_prd_create_modal_prd_created", "Automaton created"],
  ["open_prd_create_modal_create_failed", "Create failed: %1$s"],
  ["open_prd_edit_task_modal_task_updated", "Task updated"],
  ["open_prd_set_story_llm_modal_story_llm_saved", "Story LLM saved"],
  ["render_prd_wait_reason_why_planner_queued", "Why the planner is queued (set by a requeue or capacity wait)"],
  ["open_prd_set_llm_modal_execution_backend_task_sessions", "Execution backend (task sessions)"],
  ["open_prd_set_llm_modal_planning_backend_decompose", "Planning backend (decompose)"],
  ["open_prd_set_llm_modal_planning_llm_any_configured_backend", "Planning LLM (any configured backend)"],
  ["open_prd_set_llm_modal_prd_llm_updated", "Automaton LLM updated"]
];

const REUSED_KEYS = [
  "action_approve",
  "action_retry",
  "automata_open_to_load",
  "automata_task_foreign_file_drift",
  "automata_task_undeclared_edits",
  "autonomous_template_label",
  "btn_cancel",
  "btn_close",
  "btn_create",
  "btn_save",
  "common_enter_project_directory",
  "common_save_failed_detail",
  "dash_expand_session",
  "header_server_button_label",
  "lifecycle_hint_approve",
  "lifecycle_hint_archived",
  "lifecycle_hint_cancelled",
  "lifecycle_hint_completed",
  "lifecycle_hint_done",
  "lifecycle_hint_needs_review",
  "lifecycle_hint_plan",
  "lifecycle_hint_rejected",
  "lifecycle_hint_review",
  "lifecycle_hint_run",
  "lifecycle_hint_running",
  "new_session_cluster_label",
  "new_session_dir_label",
  "new_session_profile_label",
  "open_prd_set_story_profile_modal_story_id",
  "plan_review_approve_blocked_tip",
  "prd_action_archive",
  "prd_action_cancel",
  "prd_action_cancel_running",
  "prd_action_instantiate",
  "prd_action_permission",
  "prd_action_reject",
  "prd_action_repair_deps",
  "prd_action_request_revision",
  "prd_add_task_btn",
  "prd_approve_note_prompt",
  "prd_btn_delete",
  "prd_btn_edit",
  "prd_cancel_story",
  "prd_cancel_task",
  "prd_detail_revise",
  "prd_edit_task_title_prefix",
  "prd_files_touched_label",
  "prd_gate_invalid",
  "prd_gate_invalid_reason",
  "prd_new_backend_label",
  "prd_new_effort_label",
  "prd_new_model_label",
  "prd_new_parent_help",
  "prd_new_parent_label",
  "prd_new_planning_hint",
  "prd_new_planning_label",
  "prd_new_spec_label",
  "prd_new_spec_ph",
  "prd_new_title",
  "prd_new_title_label",
  "prd_new_title_ph",
  "prd_plan_review_fail",
  "prd_plan_review_ok",
  "prd_plan_review_pending",
  "prd_plan_review_rerun",
  "prd_plan_review_rerun_tip",
  "prd_reject_prompt",
  "prd_remove_task_running_hint",
  "prd_requeue_task",
  "prd_requeue_task_label",
  "prd_revision_prompt",
  "prd_set_llm_hint",
  "prd_set_llm_title",
  "prd_set_story_llm_title",
  "prd_skipped_snapshot_label",
  "prd_spec_label",
  "prd_status_cancelled",
  "prd_status_completed",
  "prd_status_rejected",
  "prd_step_approve",
  "prd_step_archive",
  "prd_step_done",
  "prd_step_plan",
  "prd_step_plan_first",
  "prd_step_planned_title",
  "prd_step_review",
  "prd_step_review_progress",
  "prd_step_run",
  "prd_step_run_planning",
  "prd_stories_tasks",
  "prd_story_llm_hint",
  "prd_task_approve",
  "prd_task_error",
  "prd_task_kind_tip",
  "prd_task_llm_hint",
  "prd_task_projdir_badge_title",
  "prd_task_read_only_badge",
  "prd_task_read_only_badge_tip",
  "prd_task_retry",
  "prd_task_smoke_verifier_tip",
  "prd_task_verification",
  "prd_task_view_session",
  "prd_task_waiting_capacity",
  "prd_task_waiting_decision",
  "prd_verif_source_automaton",
  "prd_verif_verifier_label",
  "session_detail_tab_status",
  "status_executor_label",
  "tag_picker_label"
];

const SAME_AS_ENGLISH = {
  "render_prd_row_llm": {"de": true, "es": true, "ja": true},
  "render_prd_row_parent": {"fr": true},
  "render_prd_row_verdict_one": {"fr": true},
  "render_prd_row_verdict_other": {"fr": true},
  "render_story_read_only_extras_session": {"fr": true}
};

const OLD_ENGLISH = [
  "%1$s",
  "%2$s",
  "%3$s",
  "Add a CACHE column to /api/stats",
  "Add planned files",
  "Add task",
  "Approval note (optional",
  "Approve",
  "Approve this story",
  "Approve this task",
  "Archive",
  "Archived",
  "Automaton LLM updated",
  "Automaton action failed",
  "Automaton action ok",
  "Automaton created",
  "Automaton-level worker LLM",
  "Backend",
  "Cancel",
  "Cancel running",
  "Cancel this story",
  "Cancel this task",
  "Cancelled",
  "Children",
  "Click to browse",
  "Clone to Template",
  "Close",
  "Cluster",
  "Collapse",
  "Collapse story",
  "Completed",
  "Create",
  "Create failed",
  "Decisions log",
  "Defaults to match Execution backend — pick a different one here only if you want decompose to plan with something else",
  "Delete",
  "Done",
  "Edit",
  "Edit planned files",
  "Edit spec + LLM",
  "Edit task",
  "Edit title + description",
  "Effort",
  "Enter a project directory",
  "Error",
  "Execution backend (task sessions",
  "Executor",
  "Expand",
  "Expand story",
  "Files",
  "Foreign file drift",
  "Gate baseline invalid — results are recorded but the gate never blocks",
  "Instantiate",
  "Judged by",
  "Left unstaged",
  "Local service instance (daemon-side",
  "Model (optional",
  "New Automaton",
  "Next: Plan — break your spec into stories + tasks",
  "Next: Review the plan and Approve / Reject / Revise",
  "Next: Run the approved automaton",
  "Open in Dashboard",
  "Open session Status tab",
  "Open the worker session that ran this story",
  "Open to load stories and tasks",
  "Optional. A child Automaton inherits project, priority and tags from its parent when child inheritance is on",
  "Override LLM (queued task",
  "Override LLM for this story",
  "Override LLM for this story (set",
  "Override execution profile (current",
  "PRD LLM updated",
  "PRD action ok",
  "PRD created",
  "Parent Automaton (optional",
  "Per-story LLM override",
  "Per-story LLM override — empty inherits from the Automaton then the global config. All tasks in this story inherit this unless they have their own override",
  "Per-story execution profile override",
  "Per-task LLM override — empty inherits automaton then global",
  "Per-task project dir override",
  "Permission",
  "Plan",
  "Plan first",
  "Plan ready — review the stories below and Approve / Reject / Revise",
  "Plan review blocked this approval",
  "Plan review failed",
  "Plan review passed",
  "Plan review running",
  "Planned",
  "Planning",
  "Planning LLM (any configured backend",
  "Planning backend (decompose",
  "Planning backend (decompose — ollama/openwebui only, empty = global default",
  "Planning model (optional",
  "Planning started",
  "Planning… review will become available shortly",
  "Profile",
  "Progress",
  "Project directory",
  "Quality gate invalid",
  "Re-plan",
  "Re-run",
  "Re-run review",
  "Re-run this task",
  "Read-only task: changes no files",
  "Reject",
  "Reject this story",
  "Rejected",
  "Rejection reason",
  "Remove this story and its tasks",
  "Remove this task (a running Automaton accepts a task that is not running and not queued",
  "Repair deps",
  "Request revision",
  "Reset task and retry",
  "Retry",
  "Review",
  "Review in progress",
  "Revise",
  "Run",
  "Run planning",
  "Run the configured reviewer on this plan again",
  "Running — Cancel below if needed",
  "Save",
  "Save failed",
  "Scroll to this automaton's row",
  "Server",
  "Session",
  "Set LLM",
  "Short headline",
  "Smoke verification LLM override for this task",
  "Smoke-verification target task",
  "Spec",
  "Spec required",
  "Spec — describe the feature in plain English",
  "Status",
  "Stories & tasks",
  "Story",
  "Story LLM override",
  "Story LLM saved",
  "Tags (optional",
  "Task updated",
  "Tasks without a per-task override inherit these values. Empty = fall back to the global session.llm_backend default",
  "Title (optional",
  "Touched",
  "Undeclared edits",
  "Verification",
  "View worker session",
  "Waiting for a decision",
  "Waiting for capacity",
  "What needs revision?",
  "Why the planner is queued (set by a requeue or capacity wait",
  "active",
  "automaton",
  "block",
  "child",
  "conflicts with story",
  "decisions",
  "depth",
  "dir",
  "from",
  "inherit",
  "more",
  "no stories yet",
  "no title",
  "parent",
  "parent automaton",
  "prof",
  "project directory (local checkout",
  "read-only",
  "recursion depth from a root automaton",
  "rejected",
  "spawn",
  "stories",
  "task",
  "tasks",
  "template",
  "this task spec is a child automaton spec; executor will Plan + Approve + Run",
  "verdict",
  "verdicts",
  "vfy",
  "✓ Completed",
  "✓ Done",
  "✗ Rejected"
];

const HELPER_COUNTS = {
  "markerRows": {"planReviewFail": {"block": 1}},
  "emptyRows": {"rowTemplate": {"Foreign file drift": 1, "Undeclared edits": 1}, "rowNoLlm": {"Foreign file drift": 1, "Undeclared edits": 1}, "rowPanel": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyCollapsed": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyRunningCollapsed": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyOpen": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyRunningOpen": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyPlain": {"Foreign file drift": 1, "Undeclared edits": 1}, "storyAwaiting": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskRunning": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskFailed": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskAwaiting": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskCompleted": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskWaitCapacity": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskWaitDecision": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskCapHeld": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskEditable": {"Foreign file drift": 1, "Undeclared edits": 1}, "taskLocked": {"Foreign file drift": 1, "Undeclared edits": 1}, "planReviewFail": {"block": 1}},
  "markerModals": {"create": {"inherit": 1}, "setLlm": {"inherit": 2}, "editTask": {"inherit": 2}, "storyLlm": {"inherit": 2}},
  "emptyModals": {"create": {"inherit": 1}, "setLlm": {"Backend": 1, "Effort": 1, "Model (optional": 1, "Story": 1, "Verification": 1, "inherit": 3, "task": 2, "tasks": 1}, "editTask": {"Backend": 1, "Effort": 1, "Model (optional": 1, "Verification": 2, "dir": 3, "inherit": 5, "task": 6, "tasks": 2}, "storyLlm": {"Backend": 1, "Effort": 1, "Model (optional": 1, "Verification": 1, "inherit": 3, "task": 1, "tasks": 1}}
};

const REQUIRED = {
  "rowTemplate": ["header_server_button_label", "autonomous_template_label", "render_prd_row_from", "render_prd_row_llm", "render_prd_row_parent_automaton_task", "render_prd_row_parent", "render_prd_row_recursion_depth_from_root", "render_prd_row_depth", "prd_gate_invalid_reason", "prd_gate_invalid", "render_prd_row_stories_tasks_decisions", "render_prd_wait_reason_why_planner_queued", "prd_plan_review_ok", "prd_plan_review_rerun_tip", "prd_plan_review_rerun", "dash_expand_session", "prd_action_instantiate", "prd_stories_tasks", "render_story_expand_story", "render_story_per_story_llm_override", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_rejected", "render_task_expand", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn", "render_prd_row_decisions_log"],
  "rowNoLlm": ["render_prd_row_llm", "render_prd_row_inherit", "render_prd_row_stories_tasks_decisions", "render_prd_wait_reason_why_planner_queued", "prd_plan_review_ok", "prd_plan_review_rerun_tip", "prd_plan_review_rerun", "dash_expand_session", "prd_action_permission", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_detail_revise", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete", "prd_stories_tasks", "render_story_expand_story", "render_story_per_story_llm_override", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_rejected", "render_task_expand", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn", "render_prd_row_decisions_log"],
  "rowLegacy": ["header_server_button_label", "render_prd_row_from", "render_prd_row_llm", "render_prd_row_parent_automaton_task", "render_prd_row_parent", "render_prd_row_recursion_depth_from_root", "render_prd_row_depth", "prd_gate_invalid_reason", "prd_gate_invalid", "render_prd_row_no_title", "render_prd_row_stories_tasks_decisions", "render_prd_wait_reason_why_planner_queued", "prd_plan_review_ok", "prd_plan_review_rerun_tip", "prd_plan_review_rerun", "dash_expand_session", "prd_action_permission", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_detail_revise", "prd_btn_edit", "prd_btn_delete", "prd_stories_tasks", "render_prd_row_no_stories_yet", "render_prd_row_decisions_log", "render_prd_row_children", "render_prd_row_scroll_to_this_automaton", "render_prd_row_depth_stories_tasks", "render_prd_row_block", "render_prd_row_verdict_one", "render_prd_row_verdict_other"],
  "rowPanel": ["header_server_button_label", "render_prd_row_from", "render_prd_row_llm", "render_prd_row_parent_automaton_task", "render_prd_row_parent", "render_prd_row_recursion_depth_from_root", "render_prd_row_depth", "prd_gate_invalid_reason", "prd_gate_invalid", "render_prd_row_stories_tasks_decisions", "render_prd_wait_reason_why_planner_queued", "prd_plan_review_ok", "prd_plan_review_rerun_tip", "prd_plan_review_rerun", "dash_expand_session", "prd_action_permission", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_detail_revise", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete", "prd_stories_tasks", "render_story_expand_story", "render_story_per_story_llm_override", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_rejected", "render_task_expand", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn", "render_prd_row_decisions_log", "prd_panel_body_html_children"],
  "storyCollapsed": ["render_story_expand_story", "render_story_per_story_llm_override", "render_prd_row_llm", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_conflicts_with_story", "render_story_rejected", "render_task_expand", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn"],
  "storyRunningCollapsed": ["render_story_expand_story", "render_story_per_story_execution_profile_override", "render_story_prof", "render_story_per_story_llm_override", "render_prd_row_llm", "prd_cancel_story", "prd_action_cancel", "render_story_override_llm_for_this_story_set", "render_story_files", "render_story_rejected", "render_story_read_only_extras_progress", "render_story_read_only_extras_open_worker_session", "render_story_read_only_extras_session", "render_story_read_only_extras_open_session_status_tab", "session_detail_tab_status", "render_task_expand", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "render_task_override_llm_queued_task", "prd_task_error"],
  "storyOpen": ["render_story_collapse_story", "render_story_per_story_llm_override", "render_prd_row_llm", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_conflicts_with_story", "render_story_rejected", "render_task_collapse", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn"],
  "storyRunningOpen": ["render_story_collapse_story", "render_story_per_story_execution_profile_override", "render_story_prof", "render_story_per_story_llm_override", "render_prd_row_llm", "prd_cancel_story", "prd_action_cancel", "render_story_override_llm_for_this_story_set", "render_story_files", "render_story_rejected", "render_story_read_only_extras_progress", "render_story_read_only_extras_open_worker_session", "render_story_read_only_extras_session", "render_story_read_only_extras_open_session_status_tab", "session_detail_tab_status", "render_task_collapse", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "render_task_override_llm_queued_task", "prd_task_error"],
  "storyPlain": ["render_story_collapse_story", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_prd_row_inherit", "render_story_override_llm_for_this_story", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "prd_remove_task_running_hint", "prd_task_error", "prd_files_touched_label", "prd_add_task_btn"],
  "storyInheritLlm": ["render_story_collapse_story", "render_story_per_story_llm_override", "render_prd_row_llm", "render_prd_row_inherit", "render_story_edit_title_description", "render_story_edit_planned_files", "render_story_override_execution_profile", "render_story_override_llm_for_this_story_set", "render_story_remove_this_story_and_its_tasks", "render_story_files", "render_story_rejected", "prd_add_task_btn"],
  "storyAwaiting": ["render_story_collapse_story", "render_story_per_story_execution_profile_override", "render_story_prof", "render_story_per_story_llm_override", "render_prd_row_llm", "prd_cancel_story", "prd_action_cancel", "render_story_approve_this_story", "prd_step_approve", "render_story_reject_this_story", "prd_action_reject", "render_story_override_llm_for_this_story_set", "render_story_files", "render_story_rejected", "render_story_read_only_extras_progress", "prd_files_touched_label", "render_story_read_only_extras_open_worker_session", "render_story_read_only_extras_session", "render_story_read_only_extras_open_session_status_tab", "session_detail_tab_status", "render_task_collapse", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "render_task_override_llm_queued_task", "prd_task_error"],
  "taskRunning": ["render_task_collapse", "render_prd_row_llm", "render_prd_row_inherit", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "prd_task_error"],
  "taskFailed": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_task_retry", "action_retry", "render_task_edit_spec_llm", "render_story_edit_planned_files", "prd_remove_task_running_hint", "prd_task_error", "render_story_files", "render_task_add_planned_files"],
  "taskAwaiting": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_task_approve", "action_approve", "render_task_override_llm_queued_task", "prd_task_error"],
  "taskCompleted": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_requeue_task", "prd_requeue_task_label", "render_story_edit_planned_files", "prd_remove_task_running_hint", "prd_task_error", "prd_task_verification", "prd_verif_verifier_label", "prd_verif_source_automaton", "status_executor_label", "render_story_files", "render_task_add_planned_files", "prd_skipped_snapshot_label"],
  "taskWaitCapacity": ["render_task_collapse", "prd_task_waiting_capacity", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "render_task_override_llm_queued_task", "prd_task_error"],
  "taskWaitDecision": ["render_task_collapse", "prd_task_waiting_decision", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_override_llm_queued_task", "prd_task_error"],
  "taskCapHeld": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "render_story_edit_planned_files", "prd_remove_task_running_hint", "prd_task_error", "render_story_files", "render_task_add_planned_files"],
  "taskEditable": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "render_task_edit_spec_llm", "render_story_edit_planned_files", "prd_remove_task_running_hint", "prd_task_error", "render_story_files", "render_task_add_planned_files"],
  "taskLocked": ["render_task_collapse", "render_prd_row_llm", "prd_task_kind_tip", "prd_task_smoke_verifier_tip", "render_task_vfy", "prd_task_projdir_badge_title", "render_task_dir", "prd_task_read_only_badge_tip", "prd_task_read_only_badge", "render_task_this_task_spec_is_child_automaton", "render_task_spawn", "render_task_child", "prd_task_view_session", "automata_task_foreign_file_drift", "automata_task_undeclared_edits", "prd_cancel_task", "render_task_override_llm_queued_task", "prd_task_error", "render_story_files", "prd_files_touched_label"],
  "actionsdraft": ["prd_step_plan", "prd_action_permission", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete"],
  "actionsneeds_review": ["prd_action_permission", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_detail_revise", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete"],
  "actionsapproved": ["prd_action_permission", "prd_step_run", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete"],
  "actionsrunning": ["prd_action_cancel", "prd_btn_delete"],
  "actionsrevisions_asked": ["prd_step_plan", "prd_action_permission", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_detail_revise", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete"],
  "actionscancelled": ["prd_action_permission", "prd_btn_edit", "prd_action_repair_deps", "prd_btn_delete"],
  "actionsTemplate": ["prd_action_instantiate"],
  "lifedraft": ["lifecycle_hint_plan", "prd_step_run_planning", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeplanning": ["lifecycle_hint_plan", "prd_step_run_planning", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeplanned": ["lifecycle_hint_plan", "prd_step_run_planning", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeneeds_review": ["lifecycle_hint_needs_review", "prd_step_planned_title", "prd_step_plan", "prd_step_review_progress", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "liferevisions_asked": ["lifecycle_hint_plan", "prd_step_run_planning", "render_lifecycle_strip_re_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeapproved": ["lifecycle_hint_approve", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_approve_note_prompt", "prd_step_approve", "prd_reject_prompt", "prd_action_reject", "prd_revision_prompt", "prd_action_request_revision", "prd_step_run", "prd_step_done"],
  "lifeactive": ["lifecycle_hint_plan", "prd_step_run_planning", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "liferunning": ["lifecycle_hint_running", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_action_cancel_running", "prd_action_cancel", "prd_step_done"],
  "lifecompleted": ["lifecycle_hint_completed", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_status_completed", "prd_step_done", "prd_action_archive", "prd_step_archive"],
  "liferejected": ["lifecycle_hint_rejected", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_status_rejected", "prd_action_archive", "prd_step_archive"],
  "lifecancelled": ["lifecycle_hint_cancelled", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_status_cancelled", "prd_action_archive", "prd_step_archive"],
  "lifearchived": ["lifecycle_hint_archived", "prd_step_planned_title", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeblocked": ["lifecycle_hint_plan", "prd_step_run_planning", "prd_step_plan", "prd_step_review", "prd_step_approve", "prd_step_run", "prd_step_done"],
  "lifeTemplate": ["prd_action_instantiate"],
  "planReviewPending": ["prd_plan_review_pending", "prd_plan_review_rerun_tip", "prd_plan_review_rerun"],
  "planReviewFail": ["prd_plan_review_fail", "prd_plan_review_rerun_tip", "prd_plan_review_rerun"],
  "planReviewPass": ["prd_plan_review_ok", "prd_plan_review_rerun_tip", "prd_plan_review_rerun"],
  "panelClosed": ["automata_open_to_load"],
  "waitReason": ["render_prd_wait_reason_why_planner_queued"],
  "readOnly": ["render_story_read_only_extras_progress", "render_story_read_only_extras_active", "prd_files_touched_label", "render_story_read_only_extras_more", "render_story_read_only_extras_open_worker_session", "render_story_read_only_extras_session", "render_story_read_only_extras_open_session_status_tab", "session_detail_tab_status"]
};

const EXPECT_EN = {
  "rowTemplate": [">template</span>", ">from tpl</span>", ">LLM: cc / high / opus</span>", "title=\"parent automaton p0 task t0\">↗ parent p0</span>", "title=\"recursion depth from a root automaton\">depth 2</span>", "title=\"Server: node-b\"", ">1 stories · 1 tasks · 1 decisions<", "title=\"Why the planner is queued (set by a requeue or capacity wait)\"", ">Instantiate</button>"],
  "rowNoLlm": [">LLM: inherit / low</span>"],
  "rowLegacy": [">(no title)</div>", "no stories yet</em>", "Decisions log (1)", "Children (3)", ">1 block</span>", ">1 verdict</span>", ">2 verdicts</span>", "depth 1 · 1s/0t", ">(no title)</strong>"],
  "rowPanel": [">Children</summary>"],
  "storyCollapsed": ["title=\"Expand story\"", "title=\"Edit title + description\"", "title=\"Edit planned files\"", "title=\"Override execution profile (current: p1)\"", "title=\"Override LLM for this story (set)\"", "title=\"Remove this story and its tasks\"", "title=\"Per-story LLM override\">LLM: b / e / m</span>", ">Files:</span>", "title=\"conflicts with story s0\"", ">rejected: no</div>", "title=\"Expand\""],
  "storyRunningOpen": ["title=\"Per-story execution profile override\">prof: p1</span>"],
  "storyOpen": ["title=\"Collapse story\"", "title=\"Collapse\""],
  "storyPlain": ["title=\"Override execution profile (current: inherit)\"", "title=\"Override LLM for this story\""],
  "storyAwaiting": ["title=\"Approve this story\">&#10003; Approve</button>", "title=\"Reject this story\">&#10005; Reject</button>"],
  "taskEditable": ["title=\"Edit spec + LLM\"", "title=\"Add planned files\"", "title=\"Edit planned files\"", ">dir: /p</span>", ">vfy: vb / vm</span>", "title=\"this task spec is a child automaton spec; executor will Plan + Approve + Run\">&#8627; spawn</span>", "&rarr; child <code>", ">Files:</span>"],
  "taskLocked": ["title=\"Override LLM (queued task)\""],
  "actionsdraft": [">Plan</button>", ">LLM</button>", ">Edit</button>", ">Delete</button>", ">Repair deps</button>"],
  "actionsneeds_review": [">Approve</button>", ">Reject</button>", ">Revise</button>", "Approval note (optional)", "Rejection reason", "What needs revision?"],
  "actionsapproved": [">Run</button>"],
  "actionsrunning": [">Cancel</button>"],
  "liferevisions_asked": ["▶ Re-plan</button>"],
  "lifeapproved": ["title=\"Approve\">Approve</button>", "title=\"Request revision\"", "What needs revision?"],
  "waitReason": ["title=\"Why the planner is queued (set by a requeue or capacity wait)\">⏳ q<"],
  "readOnly": ["⟳ 1 active", "Progress: 0/15 tasks · 0% · ", "+3 more", "title=\"Open the worker session that ran this story\">&#8594; Session <code>", "&#9640; Status</a>", "title=\"Open session Status tab\""]
};

function bundle(lang) {
  return JSON.parse(fs.readFileSync(path.join(__dirname, 'locales', lang + '.json'), 'utf8'));
}

function placeholders(s) {
  return (String(s).match(/%\d+\$[sdv]|\{[a-z_]+\}/g) || []).sort().join(',');
}

function pseudo() {
  const en = bundle('en');
  const out = {};
  for (const k of Object.keys(en)) {
    const ph = (String(en[k]).match(/%\d+\$[sdv]/g) || []).sort();
    out[k] = '⟦' + k + '⟧' + (ph.length ? ' ' + ph.join(' ') : '');
  }
  return out;
}

function emptyBundle() {
  const out = {};
  for (const k of Object.keys(bundle('en'))) out[k] = '';
  return out;
}

function stubEl() {
  const e = Object.create(makeStubElement());
  let value = '';
  let text = '';
  Object.defineProperty(e, 'value', { get() { return value; }, set(v) { value = v; }, configurable: true });
  Object.defineProperty(e, 'textContent', { get() { return text; }, set(v) { text = v; }, configurable: true });
  e.insertAdjacentHTML = () => {};
  return e;
}

function boot(bundleObj, byId) {
  const sb = buildSandbox({ byId: byId || {} });
  vm.createContext(sb);
  loadScript(path.join(__dirname, 'app.js'), sb);
  sb.window._i18n.bundle = bundleObj;
  sb.window._i18n.fallback = {};
  sb.window._i18n.ready = true;
  sb.fetch = () => Promise.resolve({ ok: false, status: 404, json: () => Promise.resolve({}), text: () => Promise.resolve('') });
  return sb;
}

function decode(s) {
  return String(s).replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&middot;/g, '·').replace(/&amp;/g, '&');
}

function visibleTexts(html) {
  const clean = String(html).replace(/<!--[\s\S]*?-->/g, '').replace(/⟦[a-z0-9_]+⟧/g, '');
  const texts = clean.split(/<[^>]*>/).map(decode);
  for (const m of clean.matchAll(/\b(?:title|placeholder|aria-label|alt)="([^"]*)"/g)) texts.push(decode(m[1]));
  for (const m of clean.matchAll(/\bonclick="([^"]*)"/g)) {
    for (const q of decode(m[1]).matchAll(/"([^":,]* [^":,]*)"/g)) texts.push(q[1]);
  }
  return texts.filter(x => x.trim());
}

function englishCounts(html) {
  const texts = visibleTexts(html);
  const counts = {};
  for (const e of OLD_ENGLISH) {
    let n = 0;
    for (const x of texts) n += x.split(e).length - 1;
    if (n > 0) counts[e] = n;
  }
  return counts;
}

const ST_TASK = { id: 't1', title: 'Alpha one', status: 'pending', spec: 'do it', backend: 'b', effort: 'e', model: 'm', project_dir: '/p', verification_backend: 'vb', verification_model: 'vm', spawn_prd: true, child_prd_id: 'prd-c', session_id: 'sess-1234', files: ['a.go'], files_touched: ['b.go'], kind: 'smoke', foreign_file_drift: ['x'], undeclared_edits: ['y'], read_only: true, error: 'boom' };
const ST_STORY = { id: 's1', title: 'Beta one', status: 'pending', description: 'd', files: ['a.go', 'b.go'], tasks: [ST_TASK], execution_profile: 'p1', backend: 'b', effort: 'e', model: 'm', rejected_reason: 'no', verdicts: [] };
const ST_PRD = { id: 'prd-1', title: 'Feature', status: 'needs_review', is_template: true, template_of: 'tpl', backend: 'cc', effort: 'high', model: 'opus', parent_prd_id: 'p0', parent_task_id: 't0', depth: 2, quality_gate_status: 'invalid', server: 'node-b', decisions: [{ kind: 'plan', actor: 'op', note: 'n' }], stories: [ST_STORY], story_count: 1, task_count: 1, decision_count: 1, wait_reason: 'q', project_dir: '/p', plan_review: { ok: true, findings: [] } };
const CHILDREN = [
  { id: 'c1', title: '', status: 'running', depth: 1, stories: [{ verdicts: [{ outcome: 'block' }], tasks: [] }] },
  { id: 'c2', title: 'Child two', status: 'running', depth: 0, stories: [{ verdicts: [{ outcome: 'pass' }], tasks: [] }] },
  { id: 'c3', title: 'Child three', status: 'running', stories: [{ verdicts: [{ outcome: 'pass' }, { outcome: 'pass' }], tasks: [] }] },
];
function scenarios(b) {
  const sb = boot(b);
  const ST = vm.runInContext('state', sb);
  const PS = vm.runInContext('_prdPanelState', sb);
  ST._prdChildIndex = { 'prd-2': CHILDREN };
  PS.detail['prd-3'] = { prd: {}, children: '<i>kids</i>' };
  const out = {};
  const live = { ...ST_PRD, is_template: false };
  out.rowTemplate = sb.renderPRDRow(ST_PRD, {});
  out.rowNoLlm = sb.renderPRDRow({ ...live, backend: '', effort: 'low', model: '', template_of: '', parent_prd_id: '', depth: 0, quality_gate_status: '', server: '' }, {});
  out.rowLegacy = sb.renderPRDRow({ ...live, id: 'prd-2', title: '', stories: [], story_count: 0 }, {});
  out.rowPanel = sb.renderPRDRow({ ...live, id: 'prd-3' }, { panel: true });
  for (const [name, status, expanded] of [['Collapsed', 'pending', false], ['Open', 'running', true]]) {
    ST._prdStoryExpanded = { s1: expanded };
    ST._prdTaskExpanded = { t1: expanded };
    out['story' + name] = sb.renderStory({ ...live, status: 'needs_review' }, { ...ST_STORY, status, _conflictSet: { 'a.go': 's0' } });
    out['storyRunning' + name] = sb.renderStory({ ...live, status: 'running' }, { ...ST_STORY, status, tasks: [{ ...ST_TASK, files: [], files_touched: [] }] });
  }
  out.storyPlain = sb.renderStory({ ...live, status: 'needs_review' }, { ...ST_STORY, backend: '', effort: '', model: '', execution_profile: '', rejected_reason: '', _conflictSet: {} });
  out.storyInheritLlm = sb.renderStory({ ...live, status: 'needs_review' }, { ...ST_STORY, backend: '', effort: 'low', model: '', execution_profile: '', tasks: [] });
  out.storyAwaiting = sb.renderStory({ ...live, status: 'running' }, { ...ST_STORY, status: 'awaiting_approval' });
  const run = { ...live, status: 'running' };
  const T = (o) => ({ ...ST_TASK, files: [], files_touched: [], ...o });
  out.taskRunning = sb.renderTask(run, ST_STORY, T({ status: 'running', backend: '', effort: 'low', verification_backend: '', verification_model: 'vm' }), false);
  out.taskFailed = sb.renderTask(run, ST_STORY, T({ status: 'failed' }), true);
  out.taskAwaiting = sb.renderTask({ ...live, status: 'approved' }, ST_STORY, T({ status: 'awaiting_approval' }), false);
  out.taskCompleted = sb.renderTask(run, ST_STORY, T({ status: 'completed', executor_source: 'exec-x', skipped_snapshot_paths: [{ path: 'a/b.go', reason: 'generated' }], verification: { ok: false, severity: 'warn', summary: 'sum', issues: ['issue one'], verifier_backend: 'vb', verifier_model: 'vm', verifier_source: 'prd' } }), true);
  out.taskWaitCapacity = sb.renderTask(run, ST_STORY, T({ status: 'waiting_capacity', wait_reason: 'slot' }), false);
  out.taskWaitDecision = sb.renderTask(run, ST_STORY, T({ status: 'waiting_decision', wait_reason: 'ask' }), false);
  out.taskCapHeld = sb.renderTask({ ...live, status: 'needs_review' }, ST_STORY, T({ status: 'review_needed', attempt_cap_held: true }), true);
  out.taskEditable = sb.renderTask({ ...live, status: 'needs_review' }, ST_STORY, { ...ST_TASK, files: [], files_touched: [] }, true);
  out.taskLocked = sb.renderTask({ ...live, status: 'running' }, ST_STORY, ST_TASK, false);
  for (const status of ['draft', 'needs_review', 'approved', 'running', 'revisions_asked', 'cancelled'])  out['actions' + status] = sb.renderPRDActions({ ...live, status, story_count: 1, permission_mode: 'x' });
  out.actionsTemplate = sb.renderPRDActions(ST_PRD);
  for (const status of ['draft', 'planning', 'planned', 'needs_review', 'revisions_asked', 'approved', 'active', 'running', 'completed', 'rejected', 'cancelled', 'archived', 'blocked']) out['life' + status] = sb.renderLifecycleStrip({ ...live, status });
  out.lifeTemplate = sb.renderLifecycleStrip(ST_PRD);
  out.planReviewPending = sb.renderPRDPlanReview({ ...live, plan_review: { pending: true } });
  out.planReviewFail = sb.renderPRDPlanReview({ ...live, plan_review: { ok: false, summary: 'bad', mode: 'block', findings: [] } });
  out.planReviewPass = sb.renderPRDPlanReview(ST_PRD);
  PS.detail['prd-4'] = { prd: {}, error: 'boom' };
  PS.detail['prd-5'] = { loading: true };
  out.panelFailed = sb._prdPanelBodyHtml({ id: 'prd-4' }, () => '');
  out.panelLoading = sb._prdPanelBodyHtml({ id: 'prd-5' }, () => '');
  out.panelClosed = sb._prdPanelBodyHtml({ id: 'prd-6' }, () => '');
  out.waitReason = sb.renderPRDWaitReason(ST_PRD);
  out.readOnly = sb._renderStoryReadOnlyExtras({ ...ST_STORY, tasks: [{ ...ST_TASK, status: 'verifying' }].concat(Array.from({ length: 14 }, (_, i) => ({ ...ST_TASK, id: 'x' + i, files_touched: ['f' + i + '.go'] }))) });
  return out;
}

function mounts(sb) {
  const seen = [];
  sb._prdMountModal = (html, onSubmit) => { seen.push({ html, onSubmit }); };
  return seen;
}

function boot2(bundleObj) {
  const store = {};
  const byId = new Proxy(store, { get(t, id) { return t[id] || (t[id] = stubEl()); } });
  const sb = boot(bundleObj, byId);
  const toasts = [];
  sb.showToast = (m, type, ms) => { toasts.push({ m, type, ms }); };
  sb.ensureLLMModelLists = () => Promise.resolve();
  sb.window.modelRoutingNodesLoad = () => Promise.resolve();
  sb._tagsLoad = () => Promise.resolve();
  sb._refreshAutomataOrPRD = () => {};
  sb._prdCloseModal = () => {};
  return { sb, store, byId, toasts, modals: mounts(sb) };
}

async function toastsOf(r, apiFetch) {
  r.sb.apiFetch = apiFetch;
  r.toasts.length = 0;
  r.modals[r.modals.length - 1].onSubmit();
  await flushAsync();
  await flushAsync();
  return r.toasts.map(x => x.m + '|' + x.type + '|' + x.ms);
}

const ok = () => Promise.resolve({ id: 'p1' });
const nope = () => Promise.reject(new Error('nope'));

async function modalPages(b) {
  const out = { html: {}, toasts: {} };
  let r = boot2(b);
  r.sb.openPRDCreateModal('');
  await flushAsync(); await flushAsync();
  out.html.create = r.modals[0].html;
  r.toasts.length = 0;
  r.modals[0].onSubmit();
  out.toasts.createSpec = r.toasts.map(x => x.m);
  r.byId.prdNewSpec.value = 'a spec';
  r.byId.prdNewProfile.value = '__dir__';
  r.toasts.length = 0;
  r.modals[0].onSubmit();
  out.toasts.createDir = r.toasts.map(x => x.m);
  r.byId.selectedDirDisplay.textContent = '/proj';
  out.toasts.created = await toastsOf(r, ok);
  out.toasts.createFailed = await toastsOf(r, nope);

  r = boot2(b);
  r.sb.openPRDSetLLMModal('prd-1', {});
  await flushAsync(); await flushAsync();
  out.html.setLlm = r.modals[0].html;
  out.toasts.llmUpdated = await toastsOf(r, ok);
  out.toasts.llmFailed = await toastsOf(r, nope);

  r = boot2(b);
  r.byId.prdEditSpec.value = 'new spec';
  r.sb.openPRDEditTaskModal('prd-1', 't1', 'old spec', 'b', 'e', 'm', {}, '', false, '');
  await flushAsync(); await flushAsync();
  out.html.editTask = r.modals[0].html;
  out.toasts.taskUpdated = await toastsOf(r, ok);
  out.toasts.taskFailed = await toastsOf(r, nope);

  r = boot2(b);
  r.byId.prdStoryLLMBackend.value = 'other';
  r.sb.openPRDSetStoryLLMModal('prd-1', 's1', 'b', 'e', 'm', {}, '');
  await flushAsync(); await flushAsync();
  out.html.storyLlm = r.modals[0].html;
  out.toasts.storyLlmSaved = await toastsOf(r, ok);
  out.toasts.storyLlmFailed = await toastsOf(r, nope);
  return out;
}

async function actionToasts(b) {
  const out = {};
  const r = boot2(b);
  const plan = { disabled: false, style: {}, textContent: '▶ Planen', getAttribute: () => 'prdAction("prd-1",\'decompose\',\'POST\')' };
  const run = { disabled: false, style: {}, textContent: '▶ Run', getAttribute: () => 'prdAction("prd-1",\'run\',\'POST\')' };
  r.sb.document.querySelectorAll = () => [plan, run];
  r.sb._startDecomposeStream = () => {};
  r.sb.apiFetch = () => Promise.resolve({ stream_url: '/s' });
  r.sb.prdAction('prd-1', 'decompose', 'POST');
  await flushAsync();
  out.plan = { toasts: r.toasts.map(x => x.m), planBtn: plan.textContent, planDisabled: plan.disabled, runDisabled: run.disabled };
  const again = async (apiFetch, action, method) => {
    r.toasts.length = 0;
    r.sb.apiFetch = apiFetch;
    r.sb.prdAction('prd-1', action, method);
    await flushAsync();
    return r.toasts.map(x => x.m + '|' + x.type + '|' + x.ms);
  };
  out.planNoStream = await again(() => Promise.resolve({}), 'decompose', 'POST');
  out.planFailed = await again(() => Promise.reject('plan down'), 'decompose', 'POST');
  out.ok = await again(() => Promise.resolve({}), 'approve', 'POST');
  out.failed = await again(() => Promise.reject('approve down'), 'approve', 'POST');
  out.blocked = await again(() => Promise.reject('plan review blocks approval'), 'approve', 'POST');
  return out;
}

const KEY_NAMES = new Set(NEW_KEYS.map(([k]) => k).concat(REUSED_KEYS));

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('every key the Automaton rows, stories, tasks and action dialogs use is in the five bundles with the old English and the same placeholders', () => {
  const bundles = Object.fromEntries(LANGS.map(l => [l, bundle(l)]));
  for (const [key, english] of NEW_KEYS) {
    assert.equal(bundles.en[key], english, 'English value of ' + key);
    for (const lang of LANGS) {
      assert.ok(typeof bundles[lang][key] === 'string' && bundles[lang][key] !== '', key + ' missing in ' + lang);
      assert.equal(placeholders(bundles[lang][key]), placeholders(english), key + ' placeholders in ' + lang);
      if (lang !== 'en' && bundles[lang][key] === english) {
        assert.ok(SAME_AS_ENGLISH[key] && SAME_AS_ENGLISH[key][lang], key + ' is still English in ' + lang);
      }
    }
  }
  for (const key of REUSED_KEYS) {
    for (const lang of LANGS) assert.ok(typeof bundles[lang][key] === 'string' && bundles[lang][key] !== '', key + ' missing in ' + lang);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('each renderer draws every text through the bundle: a marker for each key and no old English', () => {
  const html = scenarios(pseudo());
  for (const [name, keys] of Object.entries(REQUIRED)) {
    assert.ok(html[name] !== undefined, 'no scenario ' + name);
    for (const key of keys) assert.ok(String(html[name]).includes('⟦' + key + '⟧'), name + ' lacks the marker of ' + key);
  }
  for (const [name, h] of Object.entries(html)) assert.deepEqual(englishCounts(h), HELPER_COUNTS.markerRows[name] || {}, name + ' draws old English');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a bundle with empty values shows no English fallback in any renderer', () => {
  for (const [name, h] of Object.entries(scenarios(emptyBundle()))) assert.deepEqual(englishCounts(h), HELPER_COUNTS.emptyRows[name] || {}, name + ' kept an English fallback');
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the English bundle draws the same words as before at every converted site', () => {
  const html = scenarios(bundle('en'));
  for (const [name, snippets] of Object.entries(EXPECT_EN)) {
    const shown = decode(html[name]);
    for (const s of snippets) assert.ok(shown.includes(s), name + ' lacks: ' + s);
  }
  assert.ok(html.lifeapproved.includes("'approve','note',&quot;Approval note (optional)&quot;)"));
  assert.ok(html.lifeapproved.includes("'reject','reason',&quot;Rejection reason&quot;)"));
  assert.ok(html.lifeapproved.includes("'request_revision','note',&quot;What needs revision?&quot;)"));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the four modals draw every text from the bundle and their toasts take their arguments in order', async () => {
  const m = await modalPages(pseudo());
  const need = {
    create: ['open_prd_create_modal_project_directory_local_checkout', 'open_prd_create_modal_local_service_instance_daemon_side', 'open_prd_create_modal_click_to_browse', 'open_prd_create_modal_planning_model_optional', 'tag_picker_label'],
    setLlm: ['open_prd_set_llm_modal_execution_backend_task_sessions', 'open_prd_set_llm_modal_planning_backend_decompose', 'open_prd_set_llm_modal_planning_llm_any_configured_backend', 'open_prd_create_modal_planning_model_optional'],
    storyLlm: ['open_prd_set_story_profile_modal_story_id'],
    editTask: [],
  };
  for (const [name, keys] of Object.entries(need)) {
    for (const key of keys) assert.ok(m.html[name].includes('⟦' + key + '⟧'), name + ' lacks the marker of ' + key);
  }
  for (const [name, h] of Object.entries(m.html)) assert.deepEqual(englishCounts(h), HELPER_COUNTS.markerModals[name] || {}, name + ' draws old English');
  const missing = pseudo();
  delete missing.tag_picker_label;
  const noTag = await modalPages(missing);
  assert.ok(!noTag.html.create.includes('Tags (optional)'));
  assert.deepEqual(m.toasts.createSpec, ['⟦open_prd_create_modal_spec_required⟧']);
  assert.deepEqual(m.toasts.createDir, ['⟦common_enter_project_directory⟧']);
  assert.deepEqual(m.toasts.created, ['⟦open_prd_create_modal_prd_created⟧|success|1500']);
  assert.deepEqual(m.toasts.createFailed, ['⟦open_prd_create_modal_create_failed⟧ Error: nope|error|3000']);
  assert.deepEqual(m.toasts.llmUpdated, ['⟦open_prd_set_llm_modal_prd_llm_updated⟧|success|1500']);
  assert.deepEqual(m.toasts.llmFailed, ['⟦common_save_failed_detail⟧ Error: nope|error|3000']);
  assert.deepEqual(m.toasts.taskUpdated, ['⟦open_prd_edit_task_modal_task_updated⟧|success|1500']);
  assert.deepEqual(m.toasts.taskFailed, ['⟦common_save_failed_detail⟧ Error: nope|error|6000']);
  assert.deepEqual(m.toasts.storyLlmSaved, ['⟦open_prd_set_story_llm_modal_story_llm_saved⟧|success|1500']);
  assert.deepEqual(m.toasts.storyLlmFailed, ['⟦common_save_failed_detail⟧ Error: nope|error|6000']);
  const emptyPages = await modalPages(emptyBundle());
  for (const [name, h] of Object.entries(emptyPages.html)) assert.deepEqual(englishCounts(h), HELPER_COUNTS.emptyModals[name] || {}, name + ' kept an English fallback');
  for (const [name, list] of Object.entries(emptyPages.toasts)) {
    for (const x of list) assert.equal(String(x).split('|')[0], '', name + ' kept English: ' + x);
  }
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the English bundle gives the modal texts and toasts their words', async () => {
  const m = await modalPages(bundle('en'));
  assert.deepEqual(m.toasts.createSpec, ['Spec required']);
  assert.deepEqual(m.toasts.createDir, ['Enter a project directory']);
  assert.deepEqual(m.toasts.created, ['Automaton created|success|1500']);
  assert.deepEqual(m.toasts.createFailed, ['Create failed: Error: nope|error|3000']);
  assert.deepEqual(m.toasts.llmUpdated, ['Automaton LLM updated|success|1500']);
  assert.deepEqual(m.toasts.llmFailed, ['Save failed: Error: nope|error|3000']);
  assert.deepEqual(m.toasts.taskUpdated, ['Task updated|success|1500']);
  assert.deepEqual(m.toasts.taskFailed, ['Save failed: Error: nope|error|6000']);
  assert.deepEqual(m.toasts.storyLlmSaved, ['Story LLM saved|success|1500']);
  assert.deepEqual(m.toasts.storyLlmFailed, ['Save failed: Error: nope|error|6000']);
  assert.ok(m.html.create.includes('— project directory (local checkout) —'));
  assert.ok(m.html.create.includes('— Local service instance (daemon-side) —'));
  assert.ok(m.html.create.includes('title="Click to browse"'));
  assert.ok(m.html.setLlm.includes('>Execution backend (task sessions)<'));
  assert.ok(m.html.setLlm.includes('>Planning backend (decompose)<'));
  assert.ok(m.html.setLlm.includes('>Planning LLM (any configured backend)<'));
  assert.equal((m.html.create.match(/>Planning model \(optional\)</g) || []).length, 1);
  assert.equal((m.html.setLlm.match(/>Planning model \(optional\)</g) || []).length, 1);
  assert.ok(m.html.storyLlm.includes('>Story s1<'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('a plan request announces itself from the bundle and the plan button is found without its English text', async () => {
  const a = await actionToasts(pseudo());
  assert.deepEqual(a.plan.toasts, ['⟦prd_action_planning_started⟧']);
  assert.equal(a.plan.planBtn, '⏳ ⟦prd_action_planning⟧');
  assert.equal(a.plan.planDisabled, true);
  assert.equal(a.plan.runDisabled, false);
  assert.deepEqual(a.planNoStream, ['⟦prd_step_plan⟧|success|1500']);
  assert.deepEqual(a.planFailed, ['⟦prd_action_action_failed⟧ plan down|error|3000']);
  assert.deepEqual(a.ok, ['⟦prd_action_action_ok⟧|success|1500']);
  assert.deepEqual(a.failed, ['⟦prd_action_action_failed⟧ approve down|error|3000']);
  assert.deepEqual(a.blocked, ['⟦plan_review_approve_blocked_tip⟧plan review blocks approval|error|8000']);
  const en = await actionToasts(bundle('en'));
  assert.deepEqual(en.plan.toasts, ['Planning started…']);
  assert.equal(en.plan.planBtn, '⏳ Planning…');
  assert.deepEqual(en.ok, ['Automaton action ok|success|1500']);
  assert.deepEqual(en.failed, ['Automaton action failed: approve down|error|3000']);
  const empty = await actionToasts(emptyBundle());
  assert.deepEqual([].concat(empty.plan.toasts, empty.ok, empty.failed), ['', '|success|1500', '|error|3000']);
  assert.equal(empty.plan.planBtn, '⏳ ');
  assert.deepEqual(empty.planNoStream, ['|success|1500']);
  assert.deepEqual(empty.planFailed, ['|error|3000']);
  assert.deepEqual(empty.blocked, ['plan review blocks approval|error|8000']);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('with the real German bundle the row, story, task and action texts are German with their arguments in order', () => {
  const de = bundle('de');
  const html = scenarios(de);
  const need = {
    rowTemplate: ['von tpl', 'Server: node-b', de.render_prd_row_parent_automaton_task.replace('%1$s', 'p0').replace('%2$s', 't0'), de.render_prd_row_stories_tasks_decisions.replace('%1$s', '1').replace('%2$s', '1').replace('%3$s', '1')],
    rowLegacy: [de.render_prd_row_stories_tasks_decisions.replace('%1$s', '0').replace('%2$s', '1').replace('%3$s', '1'), de.render_prd_row_decisions_log.replace('%1$s', '1'), de.render_prd_row_children.replace('%1$s', '3'), de.render_prd_row_verdict_one.replace('%1$s', '1'), de.render_prd_row_verdict_other.replace('%1$s', '2'), de.render_prd_row_depth_stories_tasks.replace('%1$s', '1').replace('%2$s', '1').replace('%3$s', '0')],
    storyCollapsed: [de.render_story_override_execution_profile.replace('%1$s', 'p1'), de.render_story_conflicts_with_story.replace('%1$s', 's0'), de.render_story_rejected.replace('%1$s', 'no')],
    taskEditable: [de.render_task_dir.replace('%1$s', '/p'), de.render_task_vfy.replace('%1$s', 'vb / vm')],
    actionsneeds_review: [de.prd_detail_revise, de.prd_btn_delete],
    readOnly: [de.render_story_read_only_extras_progress.replace('%1$s', '0').replace('%2$s', '15').replace('%3$s', '0')],
  };
  for (const [name, wants] of Object.entries(need)) {
    const shown = decode(html[name]);
    for (const w of wants) assert.ok(shown.includes(w), name + ' lacks the German text: ' + w);
  }
  assert.notEqual(de.render_prd_row_from, bundle('en').render_prd_row_from);
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the verdict badge picks the singular and the plural key by the count', () => {
  const html = scenarios(pseudo());
  assert.ok(html.rowLegacy.includes('⟦render_prd_row_verdict_one⟧ 1'));
  assert.ok(html.rowLegacy.includes('⟦render_prd_row_verdict_other⟧ 2'));
  assert.ok(html.rowLegacy.includes('⟦render_prd_row_block⟧ 1'));
});

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); never hardcode user-facing English in markup or JS string literals
test('the inherit word of the LLM badges comes from the bundle', () => {
  const b = Object.assign(pseudo(), { render_prd_row_llm: '%1$s', render_task_vfy: '%1$s', render_prd_row_inherit: '' });
  const html = scenarios(b);
  const shown = { rowNoLlm: '>low<', storyInheritLlm: '>low<', taskRunning: '>low / m<' };
  for (const [name, badge] of Object.entries(shown)) {
    assert.ok(html[name].includes(badge), name + ' badge shows only the effort and model');
    assert.ok(!/inherit/.test(visibleTexts(html[name]).join(' ').replace(/⟦[^⟧]*⟧/g, '')), name + ' still says inherit');
  }
  assert.ok(html.taskRunning.includes('>vm<'));
});
