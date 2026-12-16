// BL24 — LLM-driven PRD → stories+tasks planning.
//
// The LLM is asked to return JSON shaped like:
//   {
//     "title": "...",
//     "stories": [
//       {
//         "title": "...",
//         "description": "...",
//         "depends_on": ["story-id-or-title"],
//         "tasks": [
//           {"title": "...", "spec": "...", "depends_on": ["task-id-or-title"]}
//         ]
//       }
//     ]
//   }
//
// We tolerate fenced code blocks, smart quotes, and trailing single-
// line comments — common LLM JSON-output pathologies that nightwire
// also handles in prd_builder.py.

package autonomous

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// planWriteFilesRuleBullet is the Rules bullet, shared by both planning
// prompts, that tells the planner to declare files for write tasks and to
// mark read-only tasks. The verb list is written out here because
// planWriteTaskVerbs is a slice; decompose_write_files_rule_test.go checks
// every verb in the slice appears in both prompts. The marker is the
// planReadOnlyMarker constant so the prompt and the plan-coverage check
// stay in step. No percent sign: PlanningPrompt goes through fmt.Sprintf.
const planWriteFilesRuleBullet = `- Every task whose title starts with a write verb (Write, Add, Update, Create,
  Fix, Bump, Implement, Document, Register, Wire, Make, Move, Replace, Rename,
  Extend, Remove) must list in its "files" the repo-relative paths it will
  change. A task changing no files must start its spec with the line
  ` + planReadOnlyMarker + ` followed by a reason; gates, smoke tests, suite runs, evals,
  installs and investigations are read-only and take that line.
`

// planFullFilePathRuleBullet is the Rules bullet, shared by both planning
// prompts, that tells the planner to write every file path in full. The
// plan-coverage structural lint (plan_coverage_findings.go) extracts
// file-name tokens that stop at whitespace, so a path split by a space or
// shortened with an ellipsis is reported as a file that exists nowhere. The
// marker sentence 'must be written exactly as its real repo-relative path'
// is asserted by the verification script and must stay on one line. No
// percent sign: PlanningPrompt goes through fmt.Sprintf.
const planFullFilePathRuleBullet = `- Every file named anywhere in a task title, spec or files list must be written exactly as its real repo-relative path, the full path in one piece. No space inside a file name, no ellipsis, no abbreviation, no truncation, and no wrapping part of a path into prose. A long hyphenated file name is spelled out completely. A file whose name would need a space is given a hyphenated name by whoever creates it instead. A spec may never carry a display form of a path: a severed name such as 'docs/plans/2026-11-16-re' or a report path written as prose is a defect, because the plan-coverage structural lint extracts file-name tokens that stop at whitespace and reports the fragment as a file that exists neither in the tree nor in an earlier task's files_generated.
`

// planReadOnlyFlagRuleBullet is the Rules bullet, shared by both planning
// prompts, that tells the planner when to set the task-level read_only
// flag. It is the structured counterpart of the READ-ONLY: spec line in
// planWriteFilesRuleBullet and no percent sign: PlanningPrompt goes
// through fmt.Sprintf.
const planReadOnlyFlagRuleBullet = `- "read_only" (optional boolean): set it to true only for a task that
  changes no files (a gate, smoke test, suite run, eval, install or
  investigation), and give such a task an empty "files" list. A task that
  writes, edits, creates, moves or removes any file must omit "read_only"
  or set it false. When unsure, omit it. A read-only task is never planned
  with a file to write: if its only output is a report, it declares that
  one path in "report_path" under .datawatch/reports/ and keeps "files" empty.
`

// planProjectPathRuleBullet is the Rules bullet, shared by both planning
// prompts, that keeps every path a spec names inside the project directory.
// No percent sign: PlanningPrompt goes through fmt.Sprintf.
const planProjectPathRuleBullet = `- No spec line names a path outside the project directory: write every path
  repo-relative (no absolute path, no home folder, no "..").
`

// planReleaseVersionRuleBullet is the Rules bullet, shared by both planning
// prompts, that limits the release-version rewrite to the release itself.
// No percent sign: PlanningPrompt goes through fmt.Sprintf.
const planReleaseVersionRuleBullet = `- Release tasks never contain a fixed version number. The release version is
  taken at merge time as the next patch above main; write 'next patch above
  main' in task titles, specs and descriptions for the release version only,
  and do not repeat a number even if a revision note or earlier plan used one.
  Keep the version numbers of other things (Python, libraries, tools) exactly
  as written; 'the next patch above main' never replaces them.
`

// planRulesAppliedRuleBullet is the Rules bullet, shared by both planning
// prompts, that asks for the per-task rules checklist. No percent sign:
// PlanningPrompt goes through fmt.Sprintf.
const planRulesAppliedRuleBullet = `- "rules_applied": for every task list the sections of the project's rules
  file the task must follow (for example parity, documentation, tests,
  localization, versioning, security, configuration), using the section
  names from the rules file or the rules digest. Use an empty list only for
  a read-only task.
`

// planWorkerProfileRuleBullet is the Rules bullet, shared by both planning
// prompts, that tells the planner how a task names the worker profile it
// needs (a tool or an MCP server). It names the profile line that
// applyWorkerProfileLines reads back out of the spec. No percent sign:
// PlanningPrompt goes through fmt.Sprintf.
const planWorkerProfileRuleBullet = `- A task that needs a tool or an MCP server names its profile with the line
  'worker_profile: datawatch-tools' in its spec, and no other profile line is needed.
`

// PlanningPrompt is the system+user prompt prefix the LLM sees.
// Operators can override via autonomous.planning_prompt config.
const PlanningPrompt = `You are planning a feature request into a structured Product Requirements Document with stories and tasks.

Return ONLY a JSON object with this shape:
{
  "title": "<short feature title>",
  "stories": [
    {
      "title": "<story title>",
      "description": "<one-paragraph description>",
      "files": ["<repo-relative path>", "..."],
      "depends_on": [],
      "tasks": [
        {
          "title": "<task title>",
          "spec": "<concrete instructions for one worker session>",
          "files": ["<repo-relative path>", "..."],
          "depends_on": [],
          "read_only": false, // optional boolean, see the read_only rule below
          "report_path": "", // optional string: only valid on a read_only task; the one report under .datawatch/reports/ it may write
          "rules_applied": ["<rules section name>", "..."],
          "kind": "<smoke|final_gate>" // optional, see the kind rule below
        }
      ]
    }
  ]
}

Rules:
- depends_on lists either story or task titles that must complete first.
- Each task's spec must be self-contained — the worker won't see other tasks.
- Aim for 1-3 stories per PRD, 1-5 tasks per story. Prefer fewer, well-scoped tasks.
- "kind" (optional): tag a task that is a live smoke test with "smoke",
  and the task that verifies the whole feature end-to-end as a final gate
  with "final_gate". Ordinary tasks should omit the field (or use "").
- "files" (Phase 4, v5.26.67): list repo-relative paths each story or
  task is expected to touch. Include both code and docs/test files.
  Empty array is valid when paths are unknown ahead of time. Do NOT
  invent paths that obviously can't exist.
` + planWriteFilesRuleBullet + planFullFilePathRuleBullet + planReadOnlyFlagRuleBullet + planRulesAppliedRuleBullet + planWorkerProfileRuleBullet + planProjectPathRuleBullet + `- Verification scripts must check only the files their unit of work
  changes (e.g. list them from 'git diff --name-only' plus the untracked
  files, or name them explicitly) and must never run gofmt or a similar
  formatter over a whole package or directory — unrelated files that
  were already unformatted would fail the task.
  Exclude the daemon-generated artefact folders docs/plans/drafts/,
  docs/plans/parity-issues/ and docs/plans/reports/ and the file
  CHANGELOG.md from any changed-file check. Write each per-task script to
  check only what that task added, and keep it safe to rerun on the
  cumulative tree (the final gate reruns it with every earlier task's
  files present): never hold the whole changed set to a fixed allow-list.
- Never write a literal absolute path to a system binary (e.g. /usr/bin/foo
  or /bin/bar) in a task spec. Refer to standard system tools by command
  name only (e.g. "the time command") and have the task resolve them at
  runtime via "command -v <name>" / $PATH, with a graceful fallback if
  unavailable. Any literal absolute path in a spec must be one the task
  will actually read or write under the PRD's allowed directories.
` + planReleaseVersionRuleBullet + `- Do not include markdown fences. Return raw JSON only.

Feature request:
%s
`

// PlanningPromptSession is the task delivered to a one-shot coding session
// when decompose_backend is a session-capable backend (claude-code, opencode …).
// First %s = scope block (see ScopeBlock).
// Second %s = absolute path of the JSON output file.
// Third %s = the raw PRD spec (feature request text).
const PlanningPromptSession = `You are decomposing a feature request into a structured Product Requirements Document.

%s
The project directory above is the ONLY place this work happens. Every task you
write must be doable inside the directories above; never tell a worker to work in
another repository or directory, and use paths relative to the project directory.
If the feature request names another repository or URL, treat it as a subject to
research (web or read-only), not as a place to work.

Before writing the plan, explore the project to understand what already exists —
read files that are relevant to the feature request (source code, config, docs,
or whatever the spec calls for).

IMPORTANT: follow the feature request faithfully.
- If the spec asks for research, research.
- If the spec asks for implementation, explore source code.
- Do NOT use prior planning documents, historical PRD outputs, or other
  decomposition artifacts as a substitute for what the spec asks for. Those are
  records of past work, not instructions for this task.
- Base the decomposition on the feature request below and what you observe in
  the project — not on what previous plans happened to produce.

After exploring, write the decomposition as raw JSON to this file:
%s

The JSON must follow this schema exactly:
{
  "title": "<short feature title>",
  "stories": [
    {
      "title": "<story title>",
      "description": "<one-paragraph description>",
      "files": ["<repo-relative path>", "..."],
      "depends_on": [],
      "verification_script": "<repo-relative path to an executable verification script you wrote, or empty string — see the Verification scripts section below>",
      "files_generated": ["<repo-relative path>", "..."],
      "tasks": [
        {
          "title": "<task title>",
          "spec": "<concrete instructions for one worker session — include file paths and context from your exploration>",
          "files": ["<repo-relative path>", "..."],
          "depends_on": [],
          "verification_script": "<repo-relative path to an executable verification script you wrote, or empty string — see the Verification scripts section below>",
          "files_generated": ["<repo-relative path>", "..."],
          "read_only": false, // optional boolean — true only for a task that changes no files, see the read_only rule below
          "report_path": "", // optional string — only valid on a read_only task: the one report under .datawatch/reports/ it may write, with files empty
          "rules_applied": ["<rules section name>", "..."],
          "kind": "<smoke|final_gate>" // optional — "smoke" for a live smoke-test task, "final_gate" for the end-to-end verification task
        }
      ]
    }
  ]
}

Rules:
- depends_on lists either story or task titles that must complete first.
- Each task spec must be self-contained — the worker won't see other tasks.
- Aim for 1-3 stories per PRD, 1-5 tasks per story. Prefer fewer, well-scoped tasks.
- "kind" (optional): tag a task that is a live smoke test with "smoke",
  and the task that verifies the whole feature end-to-end as a final gate
  with "final_gate". Ordinary tasks should omit the field (or use "").
- verification_script / files_generated (B124/BL416): these two fields are
  part of this schema, not optional extras — fill them in per any
  "Verification scripts" instructions appended below. An empty string for
  verification_script is only correct for a unit with no applicable
  check (e.g. a pure-research story producing no files); every unit that
  touches real files should have one.
` + planWriteFilesRuleBullet + planFullFilePathRuleBullet + planReadOnlyFlagRuleBullet + planRulesAppliedRuleBullet + planWorkerProfileRuleBullet + planProjectPathRuleBullet + `- Verification scripts must check only the files their unit of work
  changes (e.g. list them from 'git diff --name-only' plus the untracked
  files, or name them explicitly) and must never run gofmt or a similar
  formatter over a whole package or directory — unrelated files that
  were already unformatted would fail the task.
  Exclude the daemon-generated artefact folders docs/plans/drafts/,
  docs/plans/parity-issues/ and docs/plans/reports/ and the file
  CHANGELOG.md from any changed-file check. Write each per-task script to
  check only what that task added, and keep it safe to rerun on the
  cumulative tree (the final gate reruns it with every earlier task's
  files present): never hold the whole changed set to a fixed allow-list.
- Never write a literal absolute path to a system binary (e.g. /usr/bin/foo
  or /bin/bar) in a task spec. Refer to standard system tools by command
  name only (e.g. "the time command") and have the task resolve them at
  runtime via "command -v <name>" / $PATH, with a graceful fallback if
  unavailable. Any literal absolute path in a spec must be one the task
  will actually read or write under the directories above.
` + planReleaseVersionRuleBullet + `- Write ONLY raw JSON to the file — no markdown fences, no explanatory prose.

Feature request:
%s
`

// DecomposeRequest captures the LLM call inputs.
type DecomposeRequest struct {
	Spec       string
	Backend    string // empty = caller default
	Model      string // empty = backend default; passed to session-based decompose path
	Effort     Effort
	ProjectDir string // for session-based decompose path
	ScopeBlock string // boundary contract rendered by ScopeBlock
	PRDID      string // links the planning session to its PRD so boot-resume can clean it up
	// TimeoutSeconds, when > 0, overrides the effort-scaled default
	// timeout used by decomposeFn (5 min normal, 15 min high/max).
	// Set from autonomous.planning_timeout_seconds config.
	TimeoutSeconds int
	// OnPlannerSpawned, when set, is called once the session-based planner
	// has been created — after the start request succeeds and before the
	// reader starts waiting on the output. It receives the spawned session id
	// and the output file path the planner writes to. A spawn that fails
	// never calls it. decomposeAdmitted wires it to RecordPlannerSession when
	// the caller leaves it nil. Callers that do not spawn a planner ignore it.
	OnPlannerSpawned func(sessionID, outputFile string)
	// run is the planning run the request belongs to (planning_current_run.go);
	// 0: none.
	run uint64
}

// DecomposeFn is the indirection that lets tests inject a fake LLM
// while production wires through to /api/ask or a session.Manager.Start.
type DecomposeFn func(req DecomposeRequest) (jsonResponse string, err error)

// validateParsedPlan rejects a parsed decompose result that cannot
// become a runnable PRD: no stories at all, or stories with no task in
// any of them. ParsePlanning accepts valid JSON regardless of content,
// so a finished decompose must pass this check before its stories are
// stored.
func validateParsedPlan(stories []Story) error {
	if len(stories) == 0 {
		return fmt.Errorf("decompose output contained no stories")
	}
	for _, s := range stories {
		if len(s.Tasks) > 0 {
			return nil
		}
	}
	return fmt.Errorf("decompose output contained %d stories but none had any tasks", len(stories))
}

// normalizeReadOnlyTasks keeps the read_only flag a decomposed task carries
// only when it is consistent: a task that also lists files it will change
// is not read-only, so the flag is cleared and the task takes the tree
// lock as before. report_path follows the same rule — it is only valid
// on a read_only task, so it is kept when the flag stands and cleared
// when the flag is cleared or absent. It reports how many flags it
// cleared.
func normalizeReadOnlyTasks(stories []Story) int {
	cleared := 0
	for si := range stories {
		for ti := range stories[si].Tasks {
			t := &stories[si].Tasks[ti]
			if t.ReadOnly && len(t.FilesPlanned) > 0 {
				t.ReadOnly = false
				cleared++
			}
			if !t.ReadOnly {
				t.ReportPath = ""
			}
		}
	}
	return cleared
}

const (
	rulesAppliedMaxEntries = 24
	rulesAppliedMaxBytes   = 64
)

// normalizeRulesApplied trims, lower-cases and whitespace-collapses each
// entry, drops empties and duplicates, keeps order, and caps the list at
// rulesAppliedMaxEntries entries of at most rulesAppliedMaxBytes bytes.
func normalizeRulesApplied(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range in {
		e = strings.ToLower(strings.Join(strings.Fields(e), " "))
		if len(e) > rulesAppliedMaxBytes {
			e = e[:rulesAppliedMaxBytes]
			for !utf8.ValidString(e) {
				e = e[:len(e)-1]
			}
			e = strings.TrimSpace(e)
		}
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
		if len(out) == rulesAppliedMaxEntries {
			break
		}
	}
	return out
}

// MaxDecomposeOutputBytes bounds the decompose output ParsePlanning will
// read. A plan is a few KiB of JSON; anything past this bound is not a plan
// and is refused before it is cleaned or parsed.
const MaxDecomposeOutputBytes = 8 << 20

// decomposeOutputUnparseablePrefix starts the text of every
// DecomposeOutputError, exactly.
const decomposeOutputUnparseablePrefix = "decompose output unparseable: "

// decomposeOutputHeadBytes is how much of the raw output a
// DecomposeOutputError keeps for the operator.
const decomposeOutputHeadBytes = 200

// ErrDecomposeOutputUnparseable is the sentinel every DecomposeOutputError
// matches with errors.Is: the decompose output could not be parsed, was empty
// after cleaning, was over MaxDecomposeOutputBytes, or made the parse or the
// lint pass panic. Output that is not valid JSON takes the content retry; the
// other three are terminal.
var ErrDecomposeOutputUnparseable = errors.New("decompose output unparseable")

// DecomposeOutputError is the typed failure for a decompose output that
// cannot become a plan. Its text starts with "decompose output unparseable: "
// followed by the reason. It matches ErrDecomposeOutputUnparseable with
// errors.Is and can be read with errors.As. A panic, an over-size output and
// an empty output are terminal; output that is not valid JSON takes the
// content retry.
type DecomposeOutputError struct {
	// Reason says why the output could not be used.
	Reason string
	// Length is the byte length of the raw output.
	Length int
	// Head is the first bytes of the raw output, truncated.
	Head string

	invalidJSON bool
}

func (e *DecomposeOutputError) retriesAsContent() bool { return e.invalidJSON }

// Error returns "decompose output unparseable: <reason>".
func (e *DecomposeOutputError) Error() string {
	return decomposeOutputUnparseablePrefix + e.Reason
}

// Is makes errors.Is(err, ErrDecomposeOutputUnparseable) true.
func (e *DecomposeOutputError) Is(target error) bool {
	return target == ErrDecomposeOutputUnparseable
}

// newDecomposeOutputError builds the named error for raw. The reason carries
// the raw length and a truncated head, never the whole output.
func newDecomposeOutputError(reason, raw string) *DecomposeOutputError {
	head := raw
	if len(head) > decomposeOutputHeadBytes {
		head = strings.ToValidUTF8(head[:decomposeOutputHeadBytes], "") + "…"
	}
	return &DecomposeOutputError{
		Reason: fmt.Sprintf("%s (length=%d, head=%q)", reason, len(raw), head),
		Length: len(raw),
		Head:   head,
	}
}

// guardDecomposeOutput runs fn, the parse-plus-lint step of a decompose
// path, and converts a Go panic into the named DecomposeOutputError, so a bad
// plan fails the one Automaton instead of aborting the daemon.
func guardDecomposeOutput(raw string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = newDecomposeOutputError(fmt.Sprintf("panic while parsing or linting: %v", r), raw)
		}
	}()
	return fn()
}

// plainStory and plainTask are alias copies of Story and Task whose
// unmarshaling is not customized: storyWire and taskWire mask one field
// each with a raw capture — the exact widening pattern of
// verificationResultWire in tolerant_issues.go — so the masked field can
// be re-decoded with its own rules.
type plainStory Story
type plainTask Task

// taskWire decodes a plan task with its "verification" value kept as a
// raw JSON message so ParsePlanning can decide what it means; the outer
// field masks plainTask's typed copy, which stays zero until converted.
type taskWire struct {
	plainTask
	Verification *json.RawMessage `json:"verification"`
}

// storyWire decodes a plan story; its Tasks field masks the alias's task
// slice so every task arrives as a taskWire.
type storyWire struct {
	plainStory
	Tasks []taskWire `json:"tasks"`
}

// taskVerificationFromWire converts the raw "verification" value a plan
// puts on one task into the typed result. An absent value or JSON null
// leaves it nil; an object decodes strictly into a VerificationResult
// exactly as a direct decode does (a malformed object stays a hard
// error). A JSON string is accepted as an unverified result's summary:
// OK stays false and the string becomes the Summary — the same shape as
// verificationSummaryOnly in no_retry_hold.go. Any other value (number,
// bool, array) is a parse error that names both the field and the task.
func taskVerificationFromWire(raw *json.RawMessage, taskTitle string) (*VerificationResult, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(*raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '{' {
		v := &VerificationResult{}
		if err := json.Unmarshal(trimmed, v); err != nil {
			return nil, fmt.Errorf("plan field \"verification\" of task %q: %v", taskTitle, err)
		}
		return v, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, fmt.Errorf("plan field \"verification\" of task %q: %v", taskTitle, err)
		}
		return &VerificationResult{OK: false, Summary: s}, nil
	}
	return nil, fmt.Errorf("plan field \"verification\" of task %q must be an object or a string", taskTitle)
}

// ParsePlanning cleans common LLM JSON pathologies (fences,
// smart quotes, // comments) and unmarshals into a Story slice. Task
// objects may optionally carry a "kind" string ("smoke" / "final_gate" /
// anything else); it lands on Task.Kind, and an absent or unknown value
// is simply the empty/unknown string — never a parse error, so the
// parser stays tolerant of plans that omit the field. A task's
// "verification" may be the usual object (decoded strictly, unchanged) or
// a plain string summary of an unverified result; see
// taskVerificationFromWire for the full rule.
func ParsePlanning(raw string) (title string, stories []Story, err error) {
	// A written plan is a verdict: whatever is wrong with it, the parser
	// fails that one Automaton with the named error and never takes the
	// daemon down.
	defer func() {
		if r := recover(); r != nil {
			title, stories = "", nil
			err = newDecomposeOutputError(fmt.Sprintf("parser panic: %v", r), raw)
		}
	}()
	if len(raw) > MaxDecomposeOutputBytes {
		return "", nil, newDecomposeOutputError(
			fmt.Sprintf("output is %d bytes, over the %d byte limit", len(raw), MaxDecomposeOutputBytes), raw)
	}
	cleaned := cleanLLMJSON(raw)
	if cleaned == "" {
		return "", nil, newDecomposeOutputError("output is empty after cleaning", raw)
	}
	var doc struct {
		Title   string      `json:"title"`
		Stories []storyWire `json:"stories"`
	}
	if err := json.Unmarshal([]byte(cleaned), &doc); err != nil {
		perr := newDecomposeOutputError(fmt.Sprintf("parse: %v", err), cleaned)
		perr.invalidJSON = true
		return "", nil, perr
	}
	stories = make([]Story, len(doc.Stories))
	for si := range doc.Stories {
		sw := &doc.Stories[si]
		stories[si] = Story(sw.plainStory)
		stories[si].Tasks = make([]Task, len(sw.Tasks))
		for ti := range sw.Tasks {
			stories[si].Tasks[ti] = Task(sw.Tasks[ti].plainTask)
		}
	}
	// Tolerate models that emit task keys "name"/"description" instead of
	// "title"/"spec": backfill empty Title/Spec from the same cleaned input,
	// indexed the same way.
	var alt struct {
		Stories []struct {
			Tasks []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tasks"`
		} `json:"stories"`
	}
	// Backfill is best-effort: if the cleaned JSON parses into the
	// primary shape (above) but not the alt-key shape, keep the already
	// parsed fields and carry on rather than hard-failing.
	if err := json.Unmarshal([]byte(cleaned), &alt); err == nil {
		for si, story := range stories {
			for ti := range story.Tasks {
				if story.Tasks[ti].Title == "" && si < len(alt.Stories) && ti < len(alt.Stories[si].Tasks) {
					story.Tasks[ti].Title = alt.Stories[si].Tasks[ti].Name
				}
				if story.Tasks[ti].Spec == "" && si < len(alt.Stories) && ti < len(alt.Stories[si].Tasks) {
					story.Tasks[ti].Spec = alt.Stories[si].Tasks[ti].Description
				}
			}
			stories[si] = story
		}
	}
	for _, story := range stories {
		for ti, task := range story.Tasks {
			if task.Title == "" || task.Spec == "" {
				return "", nil, fmt.Errorf("task in story %q (index %d) has empty title or spec", story.ID, ti)
			}
		}
	}
	for si := range stories {
		for ti := range stories[si].Tasks {
			v, verr := taskVerificationFromWire(doc.Stories[si].Tasks[ti].Verification, stories[si].Tasks[ti].Title)
			if verr != nil {
				return "", nil, verr
			}
			stories[si].Tasks[ti].Verification = v
		}
	}
	for si := range stories {
		for ti := range stories[si].Tasks {
			t := &stories[si].Tasks[ti]
			t.RulesApplied = normalizeRulesApplied(t.RulesApplied)
			t.DaemonAdded = false
		}
	}
	applyWorkerProfileLines(stories)
	applyBackendLines(stories)
	return doc.Title, stories, nil
}

// backendLinePrefix is the key a task spec uses to name the worker backend it
// must run on. The key is case-sensitive.
const backendLinePrefix = "backend:"

// ParseBackendLine returns the backend name from the first line of spec that
// is exactly 'backend: <name>' once surrounding whitespace is trimmed. It
// reports false when no such line exists, or when the name is empty or holds
// internal whitespace.
func ParseBackendLine(spec string) (string, bool) {
	for _, line := range strings.Split(spec, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, backendLinePrefix) {
			continue
		}
		rest := line[len(backendLinePrefix):]
		if !strings.HasPrefix(rest, " ") {
			continue
		}
		name := strings.TrimSpace(rest)
		if name == "" || strings.ContainsAny(name, " \t") {
			continue
		}
		return name, true
	}
	return "", false
}

// applyBackendLines copies each task's backend line into its Backend field,
// the only way a planned task gets a backend of its own besides a "backend"
// key in the task JSON. A field that is already set keeps its value. A task
// that names no backend is left empty and inherits the story, then the
// Automaton setting, at run time.
func applyBackendLines(stories []Story) {
	for si := range stories {
		for ti := range stories[si].Tasks {
			t := &stories[si].Tasks[ti]
			if t.Backend != "" {
				continue
			}
			if name, ok := ParseBackendLine(t.Spec); ok {
				t.Backend = name
			}
		}
	}
}

// workerProfileLinePrefix is the key a task spec uses to name its worker
// profile. The key is case-sensitive.
const workerProfileLinePrefix = "worker_profile:"

// ParseWorkerProfileLine returns the profile name from the first line of spec
// that is exactly 'worker_profile: <name>' once surrounding whitespace is
// trimmed. It reports false when no such line exists, or when the name is
// empty or holds internal whitespace.
func ParseWorkerProfileLine(spec string) (string, bool) {
	for _, line := range strings.Split(spec, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, workerProfileLinePrefix) {
			continue
		}
		rest := line[len(workerProfileLinePrefix):]
		if !strings.HasPrefix(rest, " ") {
			continue
		}
		name := strings.TrimSpace(rest)
		if name == "" || strings.ContainsAny(name, " \t") {
			continue
		}
		return name, true
	}
	return "", false
}

// applyWorkerProfileLines copies each task's worker_profile line into its
// WorkerProfile field. A field that is already set keeps its value.
func applyWorkerProfileLines(stories []Story) {
	for si := range stories {
		for ti := range stories[si].Tasks {
			t := &stories[si].Tasks[ti]
			if t.WorkerProfile != "" {
				continue
			}
			if name, ok := ParseWorkerProfileLine(t.Spec); ok {
				t.WorkerProfile = name
			}
		}
	}
}

// cleanLLMJSON strips fences, replaces smart quotes, removes // comments.
// Ported from nightwire/prd_builder.py clean_json_string.
func cleanLLMJSON(s string) string {
	s = strings.TrimSpace(s)
	// Remove surrounding ``` json fences.
	s = regexp.MustCompile("^```(?:json)?\\s*").ReplaceAllString(s, "")
	s = regexp.MustCompile("\\s*```$").ReplaceAllString(s, "")
	// Smart quotes → straight quotes.
	s = strings.NewReplacer(
		"\u201c", "\"", "\u201d", "\"",
		"\u2018", "'", "\u2019", "'",
	).Replace(s)
	// Strip line-comments outside strings.
	var out strings.Builder
	for _, line := range strings.Split(s, "\n") {
		out.WriteString(stripLineComment(line))
		out.WriteByte('\n')
	}
	return strings.TrimSpace(out.String())
}

// stripLineComment removes `// foo` from a line, respecting in-string
// occurrences of `//` (e.g. URLs).
func stripLineComment(line string) string {
	inStr := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\\' && inStr && i+1 < len(line) {
			i++ // skip next
			continue
		}
		if ch == '"' {
			inStr = !inStr
			continue
		}
		if !inStr && ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			return strings.TrimRight(line[:i], " \t")
		}
	}
	return line
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// BL304 — backward-compat aliases so any external callers still compile.
// DecompositionPrompt is an alias for PlanningPrompt.
const DecompositionPrompt = PlanningPrompt

// ParseDecomposition is an alias for ParsePlanning.
func ParseDecomposition(raw string) (string, []Story, error) { return ParsePlanning(raw) }
