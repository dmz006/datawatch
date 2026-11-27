package main

import (
	"strings"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// Two distinct "effort" concepts meet in autonomousSpawn:
//
//  1. session.Effort (BL41) — datawatch's legacy thoroughness hint
//     (quick/normal/thorough), sent as the "effort" key of the
//     /api/sessions/start body. For claude-code the session manager maps
//     it to --effort low/medium/high when no claude level is named.
//  2. claude's own --effort reasoning level (low/medium/high/xhigh/max),
//     sent as the "claude_effort" key and applied by session.Manager.Start
//     via backend.SetEffort.
//
// The autonomous Effort enum feeds both. The claude_effort key is the
// authoritative one for claude-code (it keeps max and xhigh, which the
// BL41 vocabulary cannot say); the BL41 "effort" value is unchanged.

// mapAutonomousEffortToSession translates an autonomous Effort to the
// BL41 session.Effort thoroughness vocabulary (concept 1 above).
//
// v5.26.11 — translate autonomous.Effort enum
// (low/medium/high/max) to session.EffortLevels enum
// (quick/normal/thorough) before POSTing to /api/sessions/start.
// /api/sessions/start rejects unknown values with "invalid
// effort: must be one of quick, normal, thorough" — every
// PRD with the default `low` effort tripped this and tasks
// went straight to TaskFailed without ever spawning a session.
// The autonomous Effort already lists the session-side aliases
// (quick/normal/thorough) so explicit operator picks pass
// through unchanged.
func mapAutonomousEffortToSession(e autonomouspkg.Effort) string {
	switch e {
	case autonomouspkg.EffortLow, autonomouspkg.EffortQuick:
		return "quick"
	case autonomouspkg.EffortMedium, autonomouspkg.EffortNormal:
		return "normal"
	case autonomouspkg.EffortHigh, autonomouspkg.EffortMax, autonomouspkg.EffortThorough:
		return "thorough"
	}
	return "" // empty → daemon falls back to session.default_effort
}

// mapAutonomousEffortToClaude translates an autonomous Effort to the
// claude CLI's --effort vocabulary (concept 2 above; the same set
// handleClaudeEfforts advertises: low|medium|high|xhigh|max). The
// legacy BL41 aliases map onto their nearest claude level. "xhigh" has
// no autonomous constant but passes through so an operator who typed it
// gets it. Empty or unknown returns "" — no flag; never invent a value.
func mapAutonomousEffortToClaude(e autonomouspkg.Effort) string {
	switch e {
	case autonomouspkg.EffortLow, autonomouspkg.EffortQuick:
		return "low"
	case autonomouspkg.EffortMedium, autonomouspkg.EffortNormal:
		return "medium"
	case autonomouspkg.EffortHigh, autonomouspkg.EffortThorough:
		return "high"
	case autonomouspkg.EffortMax:
		return "max"
	case "xhigh":
		return "xhigh"
	}
	return ""
}

// autonomousClaudeEffortApplies reports whether the effective backend
// for an autonomous spawn is claude-code, i.e. whether a claude_effort
// key (concept 2 above) should be added to the session-start body.
// reqBackend wins when set; otherwise defaultBackend (cfg.Session.LLMBackend)
// decides, with empty meaning the config default, claude-code.
func autonomousClaudeEffortApplies(reqBackend, defaultBackend string) bool {
	b := strings.TrimSpace(reqBackend)
	if b == "" {
		b = strings.TrimSpace(defaultBackend)
		if b == "" {
			return true
		}
	}
	return b == "claude-code"
}

// Autonomous session names carry a kind prefix. Four kinds exist;
// the first three live inline in main.go and are deliberately left
// as is:
//
//   - "autonomous:decompose"                 — plan decomposition
//   - "autonomous:verify:" + task.ID         — per-task verification
//   - "autonomous:guardrail:" + req.UnitID   — per-unit guardrail (the
//     previously undocumented fourth kind)
//   - "autonomous:task:" + title             — task execution (this file,
//     and the agent-virtual session in main.go)
//
// Only the task kind is built at two call sites, so it gets the helper
// below.
const autonomousTaskSessionPrefix = "autonomous:task:"

// autonomousTaskSessionName returns the "task"-kind autonomous session
// name: the kind prefix plus the task title.
func autonomousTaskSessionName(title string) string {
	return autonomousTaskSessionPrefix + title
}

// buildAutonomousSessionBody builds the /api/sessions/start request body
// for autonomousSpawn's local-session path. spec is the fully decorated
// task text; defaultBackend is cfg.Session.LLMBackend.
func buildAutonomousSessionBody(req autonomouspkg.SpawnRequest, spec, defaultBackend string) map[string]any {
	sessionBody := map[string]any{
		"task":            spec,
		"project_dir":     req.ProjectDir,
		"project_profile": req.ProjectProfile,
		"backend":         req.Backend,
		"name":            autonomousTaskSessionName(req.Title),
		"effort":          mapAutonomousEffortToSession(req.Effort),
		"permission_mode": req.PermissionMode,
		"model":           req.Model,
		"thinking_level":  req.ThinkingLevel, // empty = session manager's pi.thinking_level config applies
		"lsp_language":    req.LSPLanguage,
		"one_shot":        true,
		"prd_id":          req.PRDID,
		"task_id":         req.TaskID,
		"story_id":        req.StoryID, // BL385 Phase 4 — memory scope routing
		// PRD-owned worker: keep its tmux commands off the production server.
		"scrub_tmux_env": true,
	}
	// Owner stamped at start: Automaton, task and the worker role.
	workerAttr(req).apply(sessionBody)
	// Write scope (auto-commit leak fix): the task's effective write
	// directories. The session manager uses them to stage only in-scope
	// files for the automatic pre-session snapshot and completion commit
	// instead of `git add -A` across the whole repo.
	if len(req.WriteScope) > 0 {
		sessionBody["write_scope"] = req.WriteScope
	}
	// Held compute node: the capacity lease granted this task a node, so the
	// session starts there, with the backend it was admitted on. Absent when
	// no node was held, and the session resolves its node as before.
	if req.ComputeNode != "" {
		sessionBody["compute_node"] = req.ComputeNode
		// The scheduler's node is advisory: the spawn handler re-places it
		// when the node has left the entry's compute_nodes list.
		sessionBody["compute_node_advisory"] = true
	}
	// Bare task title, so the completion commit can use it without
	// parsing the "autonomous:"-prefixed name.
	if req.Title != "" {
		sessionBody["task_title"] = req.Title
	}
	// Real claude --effort pass-through (additive to "effort" above).
	// session.Manager.Start applies ClaudeEffort via an interface check
	// (SetEffort(string)) that only the claude-code backend implements,
	// so it would be a harmless no-op elsewhere — gating keeps request
	// bodies for other backends unchanged.
	//
	// KNOWN LIMITATION (pre-existing for the REST claude_effort field,
	// not fixed here): llm.Get returns a shared singleton claude-code
	// Backend, so SetEffort is sticky across sessions — a later session
	// sent without claude_effort inherits the previous level.
	if autonomousClaudeEffortApplies(req.Backend, defaultBackend) {
		if ce := mapAutonomousEffortToClaude(req.Effort); ce != "" {
			sessionBody["claude_effort"] = ce
		}
	}
	// Applied worker profile: only the claude-code launch applies one, and it
	// is passed per launch (never set on the shared backend).
	if req.WorkerProfileApplied && autonomousClaudeEffortApplies(req.Backend, defaultBackend) {
		sessionBody["worker_profile"] = req.WorkerProfile
	}
	// Git (PRD-owned git sessions): when the PRD has git settings (prd.Git
	// populated or a project profile), forward StartOptions.Git=true so the
	// session manager runs git activity — pre-session snapshot, checkpoint
	// tag and the completion commit — because PRDs are development work.
	// Absent for PRDs without git settings, so existing flows are unchanged.
	if req.Git {
		sessionBody["git"] = true
	}
	// Worktree mode (SkipDirtyCapture means ProjectDir is an Automaton-owned
	// linked worktree): Start must refuse a missing or non-worktree
	// directory instead of creating and initialising it. The refusal
	// reaches the executor as the spawn error.
	if req.SkipDirtyCapture {
		sessionBody["require_existing_worktree"] = true
	}
	return sessionBody
}

// isLightweightHarnessKind (2026-10-15, live-validated) reports whether a
// resolved backend kind is one where the heavy standard task harness
// (CHECKPOINT PROTOCOL + completion/commit instructions,
// see buildLightweightOrFullHarnessBlock)
// has been empirically shown to hurt rather than help. Confirmed live: a
// task that stalled at "awaiting_input" with zero tool calls under the
// full boilerplate completed the identical work correctly, end to end, in
// about a minute, once the boilerplate was replaced with a one-line
// equivalent. Scoped narrowly to the two backends this was actually
// tested against — claude-code has shown no evidence the heavy harness
// hurts it and keeps today's unchanged behavior.
func isLightweightHarnessKind(kind string) bool {
	return kind == "opencode" || kind == "opencode-acp"
}

// finishSignalInstruction tells a Claude or pi worker how to signal that it
// believes it is finished (session.FinishSignalEnv). A worker whose
// environment does not name the file only prints the completion line.
const finishSignalInstruction = "When the work is finished and the environment variable DATAWATCH_FINISH_FILE is set, " +
	"run this as your last command, with your own words: echo \"what you did, in one line\" > \"$DATAWATCH_FINISH_FILE\" " +
	"It tells datawatch that you believe you are finished, so its checks start at once; it does not mark the work done. " +
	"Never run it before the work is finished."

// tuiTaskSuffix is what is typed after a task delivered into a worker's TUI.
func tuiTaskSuffix() string {
	return "\n\n" + finishSignalInstruction +
		"\n\nWhen you have fully completed this task, output the following line as your final response (plain text, not in a code block):\nDATAWATCH_COMPLETE: <one-sentence summary of what was done, used as the commit message>"
}

// buildLightweightOrFullHarnessBlock returns the checkpoint+completion
// instructions appended to every one-shot task spec. The full block (long
// form) explains WHY each step matters and gives the full protocol;
// the lightweight form keeps only the essential directive, for backends
// where the long form has been shown to consume enough of a small model's
// attention to make it state a plan and then stop without ever calling a
// tool. Neither form asks the worker to commit its own work: commits are
// made automatically when the worker finishes, and the one-line summary
// on the DATAWATCH_COMPLETE line becomes the commit message. The old
// "before you finish, check your own commit" self-check was deliberately
// dropped (operator-raised 2026-10-15): it's redundant harness weight,
// not new coverage — the verifier (taskProducedNoOutput
// in verifier_diff.go) already catches an empty diff after the fact, and
// the existing RetryHint mechanism already feeds that back as a revision
// on the next attempt.
func buildLightweightOrFullHarnessBlock(lightweight bool) string {
	if lightweight {
		return "\n\n---\n" +
			"Checkpoint every 5-10 min: write CHECKPOINT.md (steps done/now/remaining). " +
			"Then keep working immediately in the same turn — do not stop or wait. " +
			"CHECKPOINT.md must not be committed. " +
			"Do not run git add or git commit — your work is committed automatically when you finish. " +
			"Finish with a line: DATAWATCH_COMPLETE: <one-line plain-text summary of what you did> — that summary becomes the commit message.\n" +
			"---"
	}
	return "\n\n---\n" +
		"CHECKPOINT PROTOCOL (required every 5–10 minutes of work):\n" +
		"1. Write/update CHECKPOINT.md in the working directory with:\n" +
		"   - Timestamp, task title, steps completed, current step, steps remaining.\n" +
		"2. If the memory_remember MCP tool is available, call it:\n" +
		"   memory_remember(\"task checkpoint\", \"<title>: done=<X>, now=<Y>, remaining=<Z>\")\n" +
		"These checkpoints let work resume from the last save point if this session is reset.\n" +
		"A checkpoint is a SAVE, not a STOP: immediately after writing one, continue working " +
		"on the next step in the SAME turn — do not end your turn or wait for a response. " +
		"No one is watching this session to resume it after a pause; if you stop here, the task " +
		"stalls and fails. Keep going until the task is fully done and you emit DATAWATCH_COMPLETE. " +
		"CHECKPOINT.md is scratch state and is excluded from the deliverable; do not run " +
		"git add or git commit yourself — your work is committed automatically when you " +
		"emit DATAWATCH_COMPLETE. " +
		finishSignalInstruction + " " +
		"Finish with a line: DATAWATCH_COMPLETE: <one-line plain-text summary of what you did> — that summary becomes the commit message.\n" +
		"---"
}
