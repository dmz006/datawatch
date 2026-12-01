package session

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/platformcontext"
	"github.com/dmz006/datawatch/internal/secfile"
)

// Tracker manages the per-session git-tracked folder.
type Tracker struct {
	sessionDir string // e.g. ~/.datawatch/sessions/hal9000-a3f2
	session    *Session
	encKey     []byte // optional: encrypts tracker files when set (secure_tracking: full)

	hygieneOnce sync.Once // guards ensureRepoHygiene (once per Tracker instance)
}

// NewTracker creates and initializes the session tracking folder.
// Creates the directory, initializes git, writes initial files, makes first commit.
func NewTracker(dataDir string, sess *Session) (*Tracker, error) {
	sessionDir := filepath.Join(dataDir, "sessions", sess.FullID)
	t := &Tracker{sessionDir: sessionDir, session: sess}

	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}

	// Initialize git repo
	if err := t.git("init", "-b", "main"); err != nil {
		// Try without -b for older git versions
		if err2 := t.git("init"); err2 != nil {
			return nil, fmt.Errorf("git init: %w", err2)
		}
	}

	// Configure git identity for the repo (local only)
	_ = t.git("config", "user.email", "datawatch@localhost")
	_ = t.git("config", "user.name", "datawatch")

	// Disable auto-gc and keep output.log out of history before the first commit.
	t.hygieneOnce.Do(t.ensureRepoHygiene)

	// Write initial files
	if err := t.writeInitialFiles(); err != nil {
		return nil, fmt.Errorf("write initial files: %w", err)
	}

	// First commit
	if err := t.commitAll("session: start — " + truncateStr(sess.Task, 60)); err != nil {
		return nil, fmt.Errorf("initial commit: %w", err)
	}

	return t, nil
}

// ResumeTracker opens an existing tracker without re-initializing.
func ResumeTracker(dataDir string, sess *Session) *Tracker {
	return &Tracker{
		sessionDir: filepath.Join(dataDir, "sessions", sess.FullID),
		session:    sess,
	}
}

// SetEncKey enables encryption for tracker file writes.
// When set, appendFile and writeSessionJSON encrypt content before writing.
func (t *Tracker) SetEncKey(key []byte) { t.encKey = key }

// RecordStateChange appends to timeline.md, updates README and session.json, commits.
func (t *Tracker) RecordStateChange(from, to State) error {
	event := fmt.Sprintf("%s | state-change | %s → %s", timestamp(), from, to)
	if err := t.appendTimeline(event); err != nil {
		return err
	}
	t.session.State = to
	refuseUnproven(t.session)
	t.session.UpdatedAt = time.Now()
	if err := t.updateReadme(); err != nil {
		return err
	}
	if err := t.writeSessionJSON(); err != nil {
		return err
	}
	return t.commitAll(fmt.Sprintf("session: state %s→%s", from, to))
}

// RecordNeedsInput appends to conversation.md and timeline.md, commits.
func (t *Tracker) RecordNeedsInput(prompt string) error {
	backend := t.session.BackendFamily
	if backend == "" {
		backend = "LLM"
	}
	entry := fmt.Sprintf("\n## [%s] %s needs input\n\n```\n%s\n```\n", timestamp(), backend, prompt)
	if err := t.appendFile("conversation.md", entry); err != nil {
		return err
	}
	if err := t.appendTimeline(fmt.Sprintf("%s | needs-input | %s", timestamp(), truncateStr(prompt, 80))); err != nil {
		return err
	}
	if err := t.updateReadme(); err != nil {
		return err
	}
	return t.commitAll("session: waiting for input — " + truncateStr(prompt, 50))
}

// RecordUIPrompt appends exactly one timestamped ui-prompt line to
// timeline.md (recognised or cleared), in the style of RecordNeedsInput.
// Callers invoke it at most once per occurrence — the screen-capture tick
// that recognises the prompt and the tick that clears it — never per tick.
func (t *Tracker) RecordUIPrompt(kind, selected, event string) error {
	line := fmt.Sprintf("%s | ui-prompt | %s | kind=%s", timestamp(), event, kind)
	if selected != "" {
		line += " | selected=" + truncateStr(selected, 60)
	}
	if err := t.appendTimeline(line); err != nil {
		return err
	}
	if err := t.updateReadme(); err != nil {
		return err
	}
	return t.commitAll("session: " + event)
}

// RecordInputSent appends the user's response to conversation.md, commits.
// source identifies where the input came from (e.g. "signal", "web", "mcp", "filter", "schedule").
func (t *Tracker) RecordInputSent(input, source string) error {
	sourceLabel := ""
	if source != "" {
		sourceLabel = fmt.Sprintf(" (via %s)", source)
	}
	heading := "User response" + sourceLabel
	if id, ok := filterSourceID(source); ok {
		heading = "Typed by output filter " + id + " (not the operator)"
	}
	entry := fmt.Sprintf("\n## [%s] %s\n\n```\n%s\n```\n", timestamp(), heading, input)
	if err := t.appendFile("conversation.md", entry); err != nil {
		return err
	}
	timelineSource := ""
	if source != "" {
		timelineSource = " | source:" + source
	}
	if err := t.appendTimeline(fmt.Sprintf("%s | input-sent%s | %s", timestamp(), timelineSource, truncateStr(input, 80))); err != nil {
		return err
	}
	return t.commitAll("session: input sent")
}

// RecordNotDelivered records a message datawatch refused to send. what is the
// one line the record shows of it.
func (t *Tracker) RecordNotDelivered(what, source string) error {
	if err := t.appendTimeline(fmt.Sprintf("%s | input-not-delivered | source:%s | the worker said it is finished | %s", timestamp(), source, what)); err != nil {
		return err
	}
	return t.commitAll("session: input not delivered")
}

// RecordRequestTyped records that datawatch typed a request's text. line says
// which request and nothing of its words.
func (t *Tracker) RecordRequestTyped(line string) error {
	entry := fmt.Sprintf("\n## [%s] Typed by datawatch (not the operator)\n\n%s\n", timestamp(), line)
	if err := t.appendFile("conversation.md", entry); err != nil {
		return err
	}
	if err := t.appendTimeline(fmt.Sprintf("%s | %s", timestamp(), line)); err != nil {
		return err
	}
	return t.commitAll("session: " + line)
}

// RecordComplete marks the session done, makes final commit. The timeline line
// carries no attribution; use RecordCompleteWithReason where the end is known.
func (t *Tracker) RecordComplete(finalState State) error {
	return t.RecordCompleteWithReason(finalState, EndReason{})
}

// RecordCompleteWithReason is RecordComplete, plus the `by=<caller> | reason=<text>`
// fields on the timeline line when why is set. Existing timeline readers split on
// " | " and treat everything after the event as detail, so the extra fields are
// safe to append.
func (t *Tracker) RecordCompleteWithReason(finalState State, why EndReason) error {
	t.session.State = finalState
	refuseUnproven(t.session)
	finalState = t.session.State
	t.session.UpdatedAt = time.Now()
	if err := t.updateReadme(); err != nil {
		return err
	}
	if err := t.writeSessionJSON(); err != nil {
		return err
	}
	line := fmt.Sprintf("%s | %s | session ended", timestamp(), finalState)
	if why != (EndReason{}) {
		line += fmt.Sprintf(" | by=%s | reason=%s", timelineField(why.Caller), timelineField(why.Reason))
	}
	if err := t.appendTimeline(line); err != nil {
		return err
	}
	return t.commitAll(fmt.Sprintf("session: %s", finalState))
}

// timelineField keeps one timeline value on one line: a newline in a reason
// would start a new timeline entry.
func timelineField(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// RecordRateLimit records that the session is paused due to API rate limiting.
// resetAt is the time when the limit resets (may be zero if unknown).
func (t *Tracker) RecordRateLimit(resetAt time.Time) error {
	var resetStr string
	if resetAt.IsZero() {
		resetStr = "unknown"
	} else {
		resetStr = resetAt.Format(time.RFC3339)
	}
	event := fmt.Sprintf("%s | rate-limited | resets at %s", timestamp(), resetStr)
	if err := t.appendTimeline(event); err != nil {
		return err
	}
	if err := t.updateReadme(); err != nil {
		return err
	}
	return t.commitAll("session: rate limited — waiting for quota reset")
}

// RecordResume records that the session is resuming after a rate limit.
func (t *Tracker) RecordResume() error {
	event := fmt.Sprintf("%s | resumed | rate limit reset", timestamp())
	if err := t.appendTimeline(event); err != nil {
		return err
	}
	return t.commitAll("session: resumed after rate limit reset")
}

// GuardrailsOptions controls which sections are included in session guardrails.
type GuardrailsOptions struct {
	MemoryEnabled bool
	RTKEnabled    bool
	// WriteRulesFiles (rtk.write_rules_files) is the single gate for every
	// write the tracker makes into the project's own rules file (AGENT.md or
	// CLAUDE.md): creating it, refreshing its "# Session Guardrails" header,
	// and appending the memory, RTK and cross-session sections. Off by
	// default: the tracker then never opens that file for writing, and the
	// RTK, memory and cross-session text goes to the untracked CLAUDE.local.md
	// instead. On restores the legacy in-place merge.
	WriteRulesFiles     bool
	CrossSessionEnabled bool
	// PlatformContextEnabled upserts the versioned platform context section
	// into the project's rules file.
	PlatformContextEnabled bool
	// PlatformContextText is the section body (text plus optional operator
	// note). Empty falls back to the bare platform context text.
	PlatformContextText string
}

func (o GuardrailsOptions) platformContextBody() string {
	if o.PlatformContextText != "" {
		return o.PlatformContextText
	}
	return platformcontext.PlatformContext
}

// WriteSessionGuardrails writes a guardrails file to the session tracking folder.
// For claude-code sessions the project's own CLAUDE.md / AGENT.md is left alone
// unless opts.WriteRulesFiles is on (the legacy merge: refresh the header, add
// the memory, RTK and cross-session sections, create the file when missing);
// otherwise the RTK, memory and cross-session text is delivered through the
// untracked CLAUDE.local.md, like the platform context.
// Template variables: SessionID, Hostname, StartedAt, Task, ProjectDir, TrackingDir.
func (t *Tracker) WriteSessionGuardrails(templatePath string, sess *Session, opts ...GuardrailsOptions) error {
	var opt GuardrailsOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	isClaudeCode := sess.BackendFamily == "claude-code"

	// Determine guardrails filename: claude-code reads CLAUDE.md; all others use AGENT.md.
	guardrailsFile := "AGENT.md"
	if isClaudeCode {
		guardrailsFile = "CLAUDE.md"
	}

	// Read template (try backend-specific, then generic)
	tmplBytes, err := os.ReadFile(templatePath)
	if err != nil {
		tmplBytes = []byte(minimalSessionGuardrails(sess))
	}

	// Simple token replacement
	content := string(tmplBytes)
	content = strings.ReplaceAll(content, "{{.SessionID}}", sess.FullID)
	content = strings.ReplaceAll(content, "{{.Hostname}}", sess.Hostname)
	content = strings.ReplaceAll(content, "{{.StartedAt}}", sess.CreatedAt.Format(time.RFC3339))
	content = strings.ReplaceAll(content, "{{.Task}}", sess.Task)
	content = strings.ReplaceAll(content, "{{.ProjectDir}}", sess.ProjectDir)
	content = strings.ReplaceAll(content, "{{.TrackingDir}}", t.sessionDir)

	// Remove memory section from template if memory is not enabled
	if !opt.MemoryEnabled {
		if idx := strings.Index(content, "## Memory & Knowledge"); idx >= 0 {
			endIdx := strings.Index(content[idx+1:], "\n## ")
			if endIdx > 0 {
				content = content[:idx] + content[idx+1+endIdx:]
			}
		}
	}

	// Write to session tracking folder (always full template)
	if err := os.WriteFile(filepath.Join(t.sessionDir, guardrailsFile), []byte(content), 0644); err != nil {
		return err
	}

	// For project dir: merge sections into existing file (don't overwrite)
	if isClaudeCode && sess.ProjectDir != "" && sess.ProjectDir != t.sessionDir {
		targetFile := filepath.Join(sess.ProjectDir, "CLAUDE.md")
		// Prefer AGENT.md if it exists
		if agentPath := filepath.Join(sess.ProjectDir, "AGENT.md"); fileExists(agentPath) {
			targetFile = agentPath
		}

		// Legacy merge into the tracked rules file: only when
		// rtk.write_rules_files is on. By default this branch does not run, so
		// a session start never modifies or creates AGENT.md / CLAUDE.md.
		if opt.WriteRulesFiles && fileExists(targetFile) {
			// File exists — merge missing sections
			existing, _ := os.ReadFile(targetFile)
			existingStr := string(existing)
			modified := false

			// Operator-reported: claude-code itself noticed a contradiction
			// and stopped mid-task to ask which job was real. Root cause:
			// the "# Session Guardrails" header (Session: X | Task: Y) is
			// stamped once by whichever session first creates this file
			// and was never refreshed for later sessions sharing the same
			// project_dir — so a task-execution session could inherit a
			// much-earlier decompose session's stale "you are decomposing
			// a feature request" instructions, directly contradicting the
			// real task delivered via the live prompt. Replace the header
			// block (up to the next top-level heading) with a fresh one
			// for the current session on every write, not just on create.
			if startIdx := strings.Index(existingStr, "# Session Guardrails"); startIdx >= 0 {
				rest := existingStr[startIdx+len("# Session Guardrails"):]
				block := existingStr[startIdx:]
				if endOffset := strings.Index(rest, "\n# "); endOffset >= 0 {
					block = existingStr[startIdx : startIdx+len("# Session Guardrails")+endOffset]
				}
				freshHeader := strings.TrimSpace(minimalSessionGuardrails(sess))
				if strings.TrimSpace(block) != freshHeader {
					existingStr = existingStr[:startIdx] + freshHeader + "\n" + existingStr[startIdx+len(block):]
					modified = true
				}
			}

			// Add memory section if enabled and not present
			if opt.MemoryEnabled && !strings.Contains(existingStr, "Memory & Knowledge") && !strings.Contains(existingStr, "memory_recall") {
				existingStr += "\n\n" + memoryInstructions()
				modified = true
			}

			// Legacy RTK delivery: append to the tracked rules file.
			if opt.RTKEnabled {
				if !strings.Contains(existingStr, "rtk-instructions") && !strings.Contains(existingStr, "RTK (Rust Token Killer)") {
					existingStr += "\n\n" + rtkInstructions()
					modified = true
				}
			}

			// Add Cross-Session Communication Rule if enabled and not present.
			if opt.CrossSessionEnabled && !strings.Contains(existingStr, "cross-session-communication-rule") {
				existingStr += "\n\n" + crossSessionCommunicationRule()
				modified = true
			}

			if modified {
				os.WriteFile(targetFile, []byte(existingStr), 0644) //nolint:errcheck
			}
		} else if opt.WriteRulesFiles {
			// No file exists — write the full template
			os.WriteFile(targetFile, []byte(content), 0644) //nolint:errcheck
		}

		// Nothing above ever opens the rules file unless rtk.write_rules_files
		// is on. Otherwise the RTK, memory and cross-session blocks live in
		// the untracked CLAUDE.local.md beside the platform context. The
		// RTKInstructionsDelivered flag records that the RTK text is in place
		// by either channel; when the legacy merge is on, the local blocks are
		// removed so the text is not delivered twice.
		sess.RTKInstructionsDelivered = false
		if opt.WriteRulesFiles {
			platformcontext.RemoveRTKLocalFile(sess.ProjectDir)          //nolint:errcheck
			platformcontext.RemoveMemoryLocalFile(sess.ProjectDir)       //nolint:errcheck
			platformcontext.RemoveCrossSessionLocalFile(sess.ProjectDir) //nolint:errcheck
			if opt.RTKEnabled {
				// True when the block is present in the rules file after the
				// write, whether it was just appended or was already there.
				final, rerr := os.ReadFile(targetFile)
				sess.RTKInstructionsDelivered = rerr == nil && (strings.Contains(string(final), "rtk-instructions") || strings.Contains(string(final), "RTK (Rust Token Killer)"))
			}
		} else {
			if opt.RTKEnabled {
				_, werr := platformcontext.WriteRTKLocalFile(sess.ProjectDir, rtkInstructions())
				sess.RTKInstructionsDelivered = werr == nil
			} else {
				platformcontext.RemoveRTKLocalFile(sess.ProjectDir) //nolint:errcheck
			}
			if opt.MemoryEnabled {
				platformcontext.WriteMemoryLocalFile(sess.ProjectDir, memoryInstructions()) //nolint:errcheck
			} else {
				platformcontext.RemoveMemoryLocalFile(sess.ProjectDir) //nolint:errcheck
			}
			if opt.CrossSessionEnabled {
				platformcontext.WriteCrossSessionLocalFile(sess.ProjectDir, crossSessionCommunicationRule()) //nolint:errcheck
			} else {
				platformcontext.RemoveCrossSessionLocalFile(sess.ProjectDir) //nolint:errcheck
			}
		}

		// The platform context block never goes into a tracked project file:
		// it lives in the untracked CLAUDE.local.md. The flag records whether
		// the local file is in place so delivery can fall back when it is not.
		sess.PlatformContextLocalFile = false
		if opt.PlatformContextEnabled {
			_, werr := platformcontext.WritePlatformContextLocalFile(sess.ProjectDir, opt.platformContextBody(), platformcontext.PlatformContextVersion)
			sess.PlatformContextLocalFile = werr == nil
		} else {
			platformcontext.RemovePlatformContextLocalFile(sess.ProjectDir) //nolint:errcheck
		}
	}

	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// memoryInstructions returns the memory section to append to existing CLAUDE.md/AGENT.md.
func memoryInstructions() string {
	return `# Memory & Knowledge (datawatch)

Use the datawatch memory system proactively during this session.

## Before starting work
- Use ` + "`memory_recall`" + ` to check if similar work has been done
- Use ` + "`kg_query`" + ` to understand entity relationships
- Use ` + "`research_sessions`" + ` for deep cross-session search

## During work
- Use ` + "`memory_remember`" + ` to save key decisions and patterns
- Use ` + "`kg_add`" + ` to record relationships

## When asked about project history
Always check memory first with ` + "`memory_recall`" + ` before answering from training data.

## Available tools
| Tool | Purpose |
|------|---------|
| ` + "`memory_recall`" + ` | Semantic search across project memories |
| ` + "`memory_remember`" + ` | Save decisions, patterns, context |
| ` + "`kg_query`" + ` | Entity relationship queries |
| ` + "`kg_add`" + ` | Record new relationships |
| ` + "`research_sessions`" + ` | Cross-session research |
| ` + "`copy_response`" + ` | Last LLM response from any session |
| ` + "`get_prompt`" + ` | Last user prompt from any session |`
}

// rtkInstructions returns the RTK section to append to existing CLAUDE.md/AGENT.md.
func rtkInstructions() string {
	return `<!-- rtk-instructions -->
# RTK (Rust Token Killer) - Token-Optimized Commands

**Always prefix commands with ` + "`rtk`" + `**. If RTK has a dedicated filter, it uses it.
If not, it passes through unchanged. This means RTK is always safe to use.

` + "```bash" + `
# Always use rtk prefix, even in chains:
rtk go build && rtk go test ./...
rtk cargo build
rtk git status && rtk git diff
rtk git log
` + "```" + `

**Key savings:** Build 80-90%, Test 90-99%, Git 59-80%, Files 60-75%.
Run ` + "`rtk gain`" + ` to view token savings statistics.
<!-- /rtk-instructions -->`
}

// crossSessionCommunicationRule returns the Cross-Session
// Communication Rule section to append to existing CLAUDE.md/AGENT.md
// (operator policy, 2026-10-09). Mirrors the Memory Use Rule's shape:
// steer the LLM toward datawatch's own audited tools instead of
// Claude Code's own native session-to-session messaging, for anything
// that should be audited or might cross a host/container boundary.
func crossSessionCommunicationRule() string {
	return `<!-- cross-session-communication-rule -->
# Cross-Session Communication Rule (datawatch)

A future session reading this may be on a different host or in a
different container than the session that wrote it. Claude Code's own
native session-to-session messaging (SendMessage/ListAgents) only
works between sessions sharing one Claude Code install on one
machine, and it is not recorded anywhere datawatch's own audit trail
can see. For anything that should be audited, or anything that might
need to reach a session on another host, use datawatch's own tools
instead — they are federation-aware and every write lands in
` + "`audit.log`" + `.

## Use datawatch's tools for

- **Durable facts, decisions, or context another session should
  inherit** — ` + "`memory_remember`" + ` to save, ` + "`memory_recall`" + ` to retrieve.
- **A running conversation between two or more sessions, including
  ones on other hosts** — ` + "`memory_discussion_write`" + `/
  ` + "`memory_discussion_recall`" + ` (synced to the discussion's registered
  peers automatically); ` + "`discussion_subscribe`" + ` to get new entries
  pushed to you instead of polling.
- **Replying to the session that spawned you** — ` + "`reply_to_parent`" + `,
  not a raw SendMessage back up the chain.
- **Handing a finished task's findings to the next task in the same
  story** — ` + "`memory_handoff`" + `.

## Available tools

| Tool | Purpose |
|------|---------|
| ` + "`memory_discussion_write`" + ` | Write to a shared, cross-host discussion scope |
| ` + "`memory_discussion_recall`" + ` | Read a discussion scope, optionally by semantic query |
| ` + "`discussion_subscribe`" + ` | Get new discussion entries pushed to this session |
| ` + "`reply_to_parent`" + ` | Reply to the session that spawned this one |
| ` + "`memory_handoff`" + ` | Pass a task-completion summary to the next task in the story |

## When native cross-session messaging is still fine

Ephemeral, same-host coordination that nobody needs to audit or
retrieve later — e.g. "is session X still running?" — doesn't need to
go through datawatch. The rule is about anything durable, auditable,
or that might cross a host boundary, not every message between
sessions.
<!-- /cross-session-communication-rule -->`
}

func minimalSessionGuardrails(sess *Session) string {
	return fmt.Sprintf(`# Session Guardrails

Session: %s | Task: %s

## Constraints
- Work only within: %s
- Do not run git add or git commit — your work is committed automatically when you finish
- If rate limited: output DATAWATCH_RATE_LIMITED: resets at <time>
- If needing input: output DATAWATCH_NEEDS_INPUT: <question>
- Any CPU-load or stress step a task asks for — a busy loop, a stress test, a load or soak test, or any other command that pins the CPU — must be bounded before it runs: run it niced (nice -n 19) so it yields to the system's other work; use at most a quarter of the cores (cap the worker count at nproc/4, minimum one); give it its own hard timeout (a bounded `+"`timeout <duration> ...`"+` wrapper) so it always dies on its own; clean up its children with a trap on EXIT INT TERM so no orphaned load survives; and it must never outlive its owning task — when the task ends, the load ends with it. Automaton plans tasks to leave the host as it found it, so an unbounded load step is a defect in the plan.
- Design choice for the operator: when the task and the code cannot settle a design choice that only the operator can make, you may print the marker `+"`DATAWATCH_QUESTION:`"+` followed by one line of JSON with the keys question, options, recommendation, default and blocked. Set blocked to true only when the task cannot go on without the answer; otherwise keep working on the rest of the task. The daemon acts on that line only when the operator has turned the worker marker on, so keep using the needs-input line for anything that is not a design choice.
- When done: output DATAWATCH_COMPLETE: <summary>
`, sess.FullID, sess.Task, sess.ProjectDir)
}

// ReadTimeline returns the raw lines of timeline.md (excluding the header section).
// Lines beginning with "#" or "---" or blank are skipped.
func (t *Tracker) ReadTimeline() ([]string, error) {
	data, err := os.ReadFile(filepath.Join(t.sessionDir, "timeline.md"))
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "Format:") {
			continue
		}
		lines = append(lines, trimmed)
	}
	return lines, nil
}

// SessionDir returns the path to the session's tracking folder.
func (t *Tracker) SessionDir() string {
	return t.sessionDir
}

// OutputLogPath returns the path to the session's output log file.
// This is where tmux pipe-pane should write output.
func (t *Tracker) OutputLogPath() string {
	return filepath.Join(t.sessionDir, "output.log")
}

// writeInitialFiles creates all the initial tracking files.
func (t *Tracker) writeInitialFiles() error {
	files := map[string]string{
		"task.md":         t.renderTask(),
		"README.md":       t.renderReadme(),
		"conversation.md": t.renderConversationHeader(),
		"timeline.md":     t.renderTimelineHeader(),
		"output.log":      "",
	}

	for name, content := range files {
		path := filepath.Join(t.sessionDir, name)
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}

	// Write proper session.json
	return t.writeSessionJSON()
}

func (t *Tracker) renderTask() string {
	return fmt.Sprintf("# Task\n\n**Session:** `%s`  \n**Created:** %s  \n**Host:** %s\n\n## Description\n\n%s\n",
		t.session.FullID,
		t.session.CreatedAt.Format(time.RFC3339),
		t.session.Hostname,
		t.session.Task,
	)
}

func (t *Tracker) renderReadme() string {
	return fmt.Sprintf(`# Session %s

| Field | Value |
|-------|-------|
| ID | %s |
| Host | %s |
| State | %s |
| Created | %s |
| Updated | %s |
| Tmux | %s |

## Task

%s

## Files

| File | Description |
|------|-------------|
| task.md | Original task description |
| output.log | Full claude-code output (live; kept on disk, NOT committed to git history) |
| conversation.md | Human-readable Q&A history |
| timeline.md | Timestamped event log |
| session.json | Machine-readable session state |

## Git History

All state changes, inputs, and conversation updates are tracked as git commits.
Live output (output.log) is intentionally excluded from history to keep the repo small.
View with: `+"`git log --oneline`"+`
`,
		t.session.FullID,
		t.session.FullID,
		t.session.Hostname,
		t.session.State,
		t.session.CreatedAt.Format(time.RFC3339),
		t.session.UpdatedAt.Format(time.RFC3339),
		t.session.TmuxSession,
		t.session.Task,
	)
}

func (t *Tracker) renderConversationHeader() string {
	return fmt.Sprintf("# Conversation — Session %s\n\nTask: %s  \nStarted: %s\n\n---\n",
		t.session.FullID, t.session.Task, t.session.CreatedAt.Format(time.RFC3339))
}

func (t *Tracker) renderTimelineHeader() string {
	return fmt.Sprintf("# Timeline — Session %s\n\nFormat: timestamp | event-type | details\n\n---\n\n%s | created | task: %s\n",
		t.session.FullID,
		timestamp(),
		truncateStr(t.session.Task, 80),
	)
}

func (t *Tracker) updateReadme() error {
	content := t.renderReadme()
	return os.WriteFile(filepath.Join(t.sessionDir, "README.md"), []byte(content), 0644)
}

func (t *Tracker) writeSessionJSON() error {
	data, err := marshalSession(t.session)
	if err != nil {
		return err
	}
	if t.encKey != nil {
		data, err = secfile.Encrypt(data, t.encKey)
		if err != nil {
			return fmt.Errorf("encrypt session.json: %w", err)
		}
	}
	return os.WriteFile(filepath.Join(t.sessionDir, "session.json"), data, 0644)
}

func (t *Tracker) appendTimeline(line string) error {
	return t.appendFile("timeline.md", line+"\n")
}

func (t *Tracker) appendFile(name, content string) error {
	path := filepath.Join(t.sessionDir, name)
	if t.encKey != nil {
		// Read-decrypt-append-encrypt-write for encrypted files
		existing := []byte{}
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			if secfile.IsEncrypted(data) {
				existing, err = secfile.Decrypt(data, t.encKey)
				if err != nil {
					return fmt.Errorf("decrypt %s for append: %w", name, err)
				}
			} else {
				existing = data
			}
		}
		combined := append(existing, []byte(content)...)
		enc, err := secfile.Encrypt(combined, t.encKey)
		if err != nil {
			return fmt.Errorf("encrypt %s: %w", name, err)
		}
		return os.WriteFile(path, enc, 0644) // #nosec G703 -- path derived from operator-controlled data directory
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck
	_, err = f.WriteString(content)
	return err
}

func (t *Tracker) git(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = t.sessionDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

// outputLogExcludes are the live-output paths that must never be committed.
var outputLogExcludes = []string{"output.log", "output.log.enc", "output.log.pipe", "*.pipe"}

// ensureRepoHygiene makes the tracker repo safe to commit to from inside the
// daemon. Idempotent; callers go through hygieneOnce.
//
// BL420 — on 2026-10-13 git's implicit auto-gc (triggered by `git commit`)
// spawned a ~108GB pack-objects inside the datawatch.service cgroup while
// repacking unbounded output.log blobs, and the OOM killer took down the
// whole daemon. So: auto-gc is disabled, any explicit gc is memory-bounded,
// and output.log (read only from disk, never from history) is untracked.
func (t *Tracker) ensureRepoHygiene() {
	for _, kv := range [][2]string{
		{"gc.auto", "0"},
		{"gc.autoDetach", "false"},
		{"pack.windowMemory", "64m"},
		{"pack.threads", "1"},
		{"core.bigFileThreshold", "16m"},
	} {
		_ = t.git("config", kv[0], kv[1])
	}

	// Exclude live output via .git/info/exclude so tracked contents don't change.
	excludePath := filepath.Join(t.sessionDir, ".git", "info", "exclude")
	existing, _ := os.ReadFile(excludePath)
	have := map[string]bool{}
	for _, line := range strings.Split(string(existing), "\n") {
		have[strings.TrimSpace(line)] = true
	}
	var missing strings.Builder
	for _, pat := range outputLogExcludes {
		if !have[pat] {
			missing.WriteString(pat + "\n")
		}
	}
	if missing.Len() > 0 {
		if err := os.MkdirAll(filepath.Dir(excludePath), 0755); err == nil {
			prefix := ""
			if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
				prefix = "\n"
			}
			if f, err := os.OpenFile(excludePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
				_, _ = f.WriteString(prefix + missing.String())
				_ = f.Close()
			}
		}
	}

	// Pre-fix repos tracked output.log; drop it from the index (file stays on disk).
	cmd := exec.Command("git", "ls-files", "--", "output.log", "output.log.enc")
	cmd.Dir = t.sessionDir
	if out, err := cmd.Output(); err == nil && len(strings.TrimSpace(string(out))) > 0 {
		_ = t.git("rm", "--cached", "--ignore-unmatch", "-q", "--", "output.log", "output.log.enc")
	}
}

func (t *Tracker) commitAll(message string) error {
	// Resumed trackers get their repo fixed up on first commit.
	t.hygieneOnce.Do(t.ensureRepoHygiene)

	// Stage all changes
	if err := t.git("add", "-A"); err != nil {
		return err
	}
	// Check if there is anything to commit
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = t.sessionDir
	out, _ := cmd.Output()
	if len(strings.TrimSpace(string(out))) == 0 {
		return nil // nothing to commit
	}
	return t.git("commit", "-m", message, "--allow-empty")
}

func marshalSession(sess *Session) ([]byte, error) {
	return json.MarshalIndent(sess, "", "  ")
}

func timestamp() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
