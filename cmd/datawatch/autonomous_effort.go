package main

import (
	"context"
	"encoding/json"
	"strings"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/sessionfacts"
	"github.com/dmz006/datawatch/internal/workarea"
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
// for autonomousSpawn's local-session path, as the session adapter posts it.
func buildAutonomousSessionBody(req autonomouspkg.SpawnRequest, spec, defaultBackend string) map[string]any {
	return startBody(startRequestFor(req, spec, defaultBackend), defaultBackend)
}

// startRequestFor turns an engine request into a start request. spec is the
// fully decorated task text; defaultBackend is cfg.Session.LLMBackend.
func startRequestFor(req autonomouspkg.SpawnRequest, spec, defaultBackend string) sessionfacts.StartRequest {
	attr := workerAttr(req)
	start := sessionfacts.StartRequest{
		Area:      workarea.Area{Place: workarea.Place{Machine: workarea.MachineLocal, Path: req.ProjectDir}},
		Task:      spec,
		Role:      attr.Role,
		Work:      sessionfacts.Work{AutomatonID: attr.AutomatonID, StoryID: req.StoryID, TaskID: attr.TaskID},
		OneShot:   true,
		Name:      autonomousTaskSessionName(req.Title),
		TaskTitle: req.Title,
		Resource: sessionfacts.Resource{
			Backend:       req.Backend,
			Model:         req.Model,
			Effort:        mapAutonomousEffortToSession(req.Effort),
			ThinkingLevel: req.ThinkingLevel,
			Node:          req.ComputeNode,
			// The scheduler's node may be replaced if it has left the entry's compute_nodes.
			NodeAdvisory:   req.ComputeNode != "",
			PermissionMode: req.PermissionMode,
			LSPLanguage:    req.LSPLanguage,
			ProjectProfile: req.ProjectProfile,
		},
		// An Automaton's worker keeps its tmux commands off the production server.
		Env: sessionfacts.Env{ScrubTmux: true},
		// An Automaton with git settings is development work, so its sessions do git activity.
		Git: req.Git,
		// Automatic commits then stage only the task's directories, not the whole repository.
		WriteScope: req.WriteScope,
		// An Automaton-owned worktree that is missing must be refused, never created.
		RequireExistingWorktree: req.SkipDirtyCapture,
	}
	// Only the claude-code launch takes an effort level or a worker profile.
	// The claude backend keeps the last level set, so a start with none inherits it.
	if autonomousClaudeEffortApplies(req.Backend, defaultBackend) {
		start.Resource.ClaudeEffort = mapAutonomousEffortToClaude(req.Effort)
		if req.WorkerProfileApplied {
			if profile, err := json.Marshal(req.WorkerProfile); err == nil {
				text := string(profile)
				start.Resource.WorkerProfile = &text
			}
		}
	}
	return start
}

// startLocalWorker starts a task's worker on this machine. The caller adds its
// snapshot of the work folder to the result.
func startLocalWorker(ctx context.Context, sessions sessionfacts.Sessions, req autonomouspkg.SpawnRequest, spec, defaultBackend string) (autonomouspkg.SpawnResult, error) {
	h, err := sessions.Start(ctx, startRequestFor(req, spec, defaultBackend))
	if err != nil {
		return autonomouspkg.SpawnResult{}, err
	}
	// A task records its worker by the short id.
	return autonomouspkg.SpawnResult{SessionID: h.ShortID, ComputeNode: h.Node, ProfileFallbackReason: h.ProfileFallbackReason}, nil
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
