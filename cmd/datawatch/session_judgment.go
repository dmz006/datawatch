package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/pilog"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

// decomposeSessionName is the sessionName the PRD decompose one-shot
// session runs under. runOneShotJSONSessionWithEffort keys its
// decompose-only waiting_input handling off it.
const decomposeSessionName = "autonomous:decompose"

// resolveAskCompatibleKind maps a raw backend string to (askKind, model,
// err): if raw is a named LLM in the registry, its kind is returned,
// otherwise raw itself is returned as the kind. If the resolved kind is
// not ask-compatible, an error is returned — but kind is still the REAL
// resolved kind, never "", so a caller that needs to know what it
// actually was can still see it even on the error path.
//
// B124 (2026-10-12) — found live: this function was a closure inline in
// decomposeFn's setup, originally returning ("", "", err) on the
// not-ask-compatible branch, which was fine for its one original
// caller (decomposeFn, which only ever checks err). When verify/
// guardrail routing (needsSessionJudgment) started reusing this same
// closure to learn whether a configured backend had real tool access,
// discarding err (as both call sites already did) silently turned into
// "the kind was always empty," which made isInferenceSessionKind("")
// always false — so every verify/guardrail call configured for a
// tool-capable backend silently fell through to the old ollama
// default, with no error and no log line, for the entire time this bug
// was live. Returning the real kind alongside the error fixes every
// existing caller's actual need (decomposeFn and resolveVerifierCandidates
// both already check err explicitly) while finally giving
// needsSessionJudgment what it always needed. Extracted to a package-
// level function, with reg and askCompatible passed in rather than
// closed over, specifically so this exact contract is independently
// testable — the inline closure version never was, which is why a unit
// test using an idealized fake (one that happened to always return the
// real kind) passed while the real closure's bug shipped anyway.
func resolveAskCompatibleKind(reg *inference.Registry, raw string, askCompatible func(string) bool) (kind, model string, err error) {
	if reg != nil {
		if llm, regErr := reg.Get(raw); regErr == nil && !llm.Disabled {
			kind = string(llm.Kind)
			model = llm.Model
			if !askCompatible(kind) {
				return kind, model, fmt.Errorf("backend %q has kind %q which does not support headless calls via /api/ask", raw, kind)
			}
			return kind, model, nil
		}
	}
	// Raw adapter type string (not in named registry).
	return raw, "", nil
}

// needsSessionJudgment (B124 — filed debugging why BL416's verifier never
// got real tool access despite being pointed at a tool-capable backend)
// reports whether a verify/guardrail call for the resolved backend kind
// should run as a real one-shot tool-using session instead of a
// text-only /api/ask call. True only when the kind has no ask adapter
// (inference.IsSessionBackendKind — claude-code, opencode, goose, aider,
// gemini, shell) AND there is a real project directory to run it in: a
// session-only kind with no project_dir (a headless PRD, no worktree)
// has nowhere to spawn into and must still fall back to the text-only
// path, same as before this change.
//
// kind and isSessionKind are passed in rather than closed over so this
// decision is a pure, independently testable function — same rationale
// resolveVerifierBackendModel's own doc comment already gives.
func needsSessionJudgment(kind, projectDir string, isSessionKind func(string) bool) bool {
	return projectDir != "" && isSessionKind(kind)
}

// isInferenceSessionKind reports whether kind names a backend with real
// tool/file access — fully data-driven off llm.ToolCapable (see that
// interface's doc comment for why this replaced a hand-maintained
// switch of kind-name literals, B124). Any kind not registered in the
// llm package at all (ask-compatible chat kinds like ollama/openwebui,
// or the cloud "claude" API kind) is never tool-capable by definition —
// they have no llm.Backend entry to query.
func isInferenceSessionKind(kind string) bool {
	b, err := llm.Get(kind)
	if err != nil {
		return false
	}
	tc, ok := b.(llm.ToolCapable)
	return ok && tc.HasToolAccess()
}

// sessionJudgmentTask (B124) wraps an existing /api/ask-style judgment
// prompt — one that already ends in an inline "reply with JSON" request
// — for delivery to a one-shot tool-using session instead: tells the
// session it has real file/tool access in projectDir and to write that
// same JSON to outputFile rather than reply inline. The judgment prompt
// text itself (what to verify, the diff, the security preamble) is
// reused byte-for-byte from the existing /api/ask path — only the
// delivery and result-capture mechanism changes.
func sessionJudgmentTask(prompt, projectDir, outputFile string) string {
	return prompt + "\n\n" +
		"You are running as a one-shot coding session inside " + projectDir +
		" with real file and tool access — use it. Read the files the diff" +
		" touched, and run the project's own build/lint/test commands if" +
		" that would ground your verdict, before deciding. Do not take the" +
		" diff's or spec's own claims at face value when you can check them.\n\n" +
		"Do NOT reply with the JSON directly — this is not a chat. Instead" +
		" write EXACTLY that JSON object (no markdown fences, no extra" +
		" prose, no explanation) to this file:\n" + outputFile
}

// runOneShotJSONSession (B124) spawns a one-shot coding session to carry
// out sessionTask — which must itself instruct the session to write its
// JSON result to outputFile — and returns that file's content once
// ready. Extracted from decomposeFnSession (Option B, v8.21.0), which
// proved this exact spawn / poll-output-file-first / kill-on-return
// shape for decompose; this generalizes it so the verify/guardrail
// session path (see needsSessionJudgment) can reuse it rather than
// duplicate it.
//
// scratchRelocateName is the stable basename this session's output is
// relocated to under the PRD's scratch dir (see
// autonomouspkg.RelocateProjectFile/ScratchDir) once written — callers
// MUST use a name unique to their own call site (e.g.
// "decompose-output.json", "verify-<taskID>.json") so concurrent
// sessions for the same PRD never collide on the same relocated file.
func runOneShotJSONSession(cfg *config.Config, prdID, projectDir, backend, model, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, launchTags launchTags) (string, error) {
	content, _, err := runOneShotJSONSessionCaptureID(cfg, prdID, projectDir, backend, model, "", sessionName, sessionTask, outputFile, scratchRelocateName, timeout, launchTags)
	return content, err
}

// runOneShotJSONSessionWithEffort is runOneShotJSONSession plus the
// session's effort (a /api/sessions/start effort value: quick / normal /
// thorough). Empty effort omits the field, so the request body is
// identical to runOneShotJSONSession's and the daemon's
// session.default_effort applies.
// sessionOneShotTimeoutMessage is the operator-visible text for a one-shot
// judgment session that exceeded its limit. Operators acting on it need the
// backend, the exact model and the limit to debug a local-model timeout, so
// all four are named. An empty model means the backend default was used and
// prints as "model=" — that is the truth, so no placeholder is substituted.
func sessionOneShotTimeoutMessage(sessionName, sessionID, backend, model string, timeout time.Duration) string {
	return fmt.Sprintf("%s session %s (backend=%s, model=%s) timed out after %v", sessionName, sessionID, backend, model, timeout)
}

// node is the compute node the session starts on ("" leaves placement to the
// session, as it always has); a judge passes the node its lease holds.
func runOneShotJSONSessionWithEffort(cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, node string, launchTags launchTags) (string, error) {
	content, _, err := runOneShotJSONSessionWithReader(cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, autonomouspkg.RelocateProjectFile, node, launchTags)
	return content, err
}

// runOneShotJSONSessionAttr is runOneShotJSONSession with the session's owner
// stamped at start (the decompose launcher).
func runOneShotJSONSessionAttr(attr sessionAttr, cfg *config.Config, prdID, projectDir, backend, model, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, launchTags launchTags) (string, error) {
	content, _, err := runOneShotJSONSessionWithReaderAttr(attr, cfg, prdID, projectDir, backend, model, "", sessionName, sessionTask, outputFile, scratchRelocateName, timeout, autonomouspkg.RelocateProjectFile, "", launchTags)
	return content, err
}

// runOneShotJSONSessionWithEffortAttr is runOneShotJSONSessionWithEffort with
// the session's owner stamped at start (the verification launcher).
func runOneShotJSONSessionWithEffortAttr(attr sessionAttr, cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, node string, launchTags launchTags) (string, error) {
	content, _, err := runOneShotJSONSessionWithReaderAttr(attr, cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, autonomouspkg.RelocateProjectFile, node, launchTags)
	return content, err
}

// runOneShotJudgeSessionCaptureIDAttr is runOneShotJudgeSessionCaptureID with
// the session's owner stamped at start (the guardrail, rules-review and
// plan-review launcher).
func runOneShotJudgeSessionCaptureIDAttr(attr sessionAttr, cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, node string, launchTags launchTags) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithReaderAttr(attr, cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, peekJudgeOutput, node, launchTags)
}

// runOneShotJSONSessionCaptureID is runOneShotJSONSessionWithEffort that also
// returns the id of the session it spawned. sessionID is set as soon as the
// start request succeeds and is returned on every later path (success,
// timeout, failed/killed/cancelled, waiting-input stall and idle error), so a
// caller can name the session even when the judgment failed. It stays empty
// only when no session was started.
func runOneShotJSONSessionCaptureID(cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, launchTags launchTags) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithReader(cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, autonomouspkg.RelocateProjectFile, "", launchTags)
}

// runOneShotJudgeSessionCaptureID is runOneShotJSONSessionCaptureID for a
// guardrail judgment whose output file must outlive the read. It differs only
// in how the output is read: the project-directory file is peeked (see
// peekJudgeOutput), so it is never deleted here. The content is still copied
// to the scratch dir under scratchRelocateName so the durable copy exists. The
// caller removes the project file with autonomouspkg.RemoveJudgeOutputFile
// once the verdict is recorded.
func runOneShotJudgeSessionCaptureID(cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, node string, launchTags launchTags) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithReader(cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, peekJudgeOutput, node, launchTags)
}

// oneShotLaunchClass is the admission class of a one-shot session the daemon
// starts for itself: the supervisor class for a supervisor-loop job, the
// worker class for every Automaton session (decompose, verify, judge), which
// the manager admitted on the ledger before it launched.
func oneShotLaunchClass(t launchTags) capacity.Class {
	if t.Role == "supervisor" {
		return capacity.ClassSupervisor
	}
	return capacity.ClassWorker
}

// launchTags is the optional launch placement tagging a caller wants the
// one-shot session started with (docs/plans/
// 2026-11-06-automata-pages-redesign.md, section 12: tag every
// Automata-launched session — worker, verifier, planner, judge — with its
// role, kind, Automaton and stage). Each empty field is simply absent from
// the /api/sessions/start request, so a zero value posts exactly the body
// callers sent before this feature existed, and the daemon applies no launch
// tags at all.
type launchTags struct {
	Role      string // launch_role:      worker|verifier|planner|judge|supervisor
	Kind      string // launch_kind:      task|decompose|review|rejudge|auto-fix
	Automaton string // launch_automaton: the PRD's Automaton id
	Stage     string // launch_stage:     the Automaton stage the session serves
	// Profile is the applied worker profile for a verifier or judge launch
	// (claude-code only; the daemon ignores it for other backends). Nil posts
	// no worker_profile, so the launch is the plain, non-profile one.
	Profile *workerprofile.WorkerProfile
}

// The builders below name the exact launch tags each one-shot site posts —
// one per call site of the runOneShotJSONSession* family — so the table
// test in cmd/datawatch/launch_tags_test.go can pin each site's role, kind
// and Automaton and a future caller cannot silently lose its tags
// (docs/plans/2026-11-06-automata-pages-redesign.md, section 12: "anything
// we can tag should be tagged").

// launchTagsForDecompose tags the planner's one-shot decompose session
// (main.go's decomposeFnSession): role planner, kind decompose, the PRD's
// Automaton id. No stage — decompose is the Automaton's own planning, not
// one task inside a story.
func launchTagsForDecompose(prdID string) launchTags {
	return launchTags{Role: "planner", Kind: "decompose", Automaton: prdID}
}

// launchTagsForVerify tags the one-shot verifier session (main.go's
// verifier closure): role verifier, kind task, with the judged task's story
// as the stage.
func launchTagsForVerify(prdID, storyID string) launchTags {
	return launchTags{Role: "verifier", Kind: "task", Automaton: prdID, Stage: storyID}
}

// launchTagsForJudge tags the guardrail judge's one-shot session (main.go's
// autonomousGuardrailAttempt): role judge, kind review for the rules review
// and the per-unit guardrail judges — kind rejudge when the invocation is a
// re-judgment of the same rules-review decision
// (autonomous.RejudgeCompletionGuardrail). Automaton is the PRD's id.
func launchTagsForJudge(prdID string, rejudge bool) launchTags {
	kind := "review"
	if rejudge {
		kind = "rejudge"
	}
	return launchTags{Role: "judge", Kind: kind, Automaton: prdID}
}

// withSessionProfile resolves the verifier or judge worker profile and, when
// one is applied, sets it on the launch so the session start carries it, the
// way the worker's does. A nil manager, or nothing configured, leaves the
// launch unchanged. prd and task may be nil.
func withSessionProfile(m *autonomouspkg.Manager, tags launchTags, role string, prd *autonomouspkg.PRD, task *autonomouspkg.Task) launchTags {
	if m == nil {
		return tags
	}
	if p, ok := m.ResolveSessionProfile(role, prd, task); ok {
		tags.Profile = &p
	}
	return tags
}

// launchTagsForSupervisorLoop tags the supervisor loop's one-shot session
// (supervisor_loop_models_wire.go): role supervisor. The supervisor serves
// the whole autonomous system rather than one Automaton, so it carries no
// Automaton — section 12's "no Automaton" for the supervisor loop.
func launchTagsForSupervisorLoop() launchTags {
	return launchTags{Role: "supervisor"}
}

// judgeOutputReader reads a one-shot session's output file from projectDir
// and returns its content and whether it was ready. It may copy the content to
// scratchDir/destName; it decides whether the project-directory file survives.
type judgeOutputReader func(projectDir, srcName, scratchDir, destName string) (string, bool)

// peekJudgeOutput is the judgment reader: it reads srcName without removing it
// and copies the content to scratchDir/destName. Unlike
// autonomouspkg.RelocateProjectFile, the project copy is left in place. A
// missing or empty source is "not ready". A failed scratch write is ignored,
// as RelocateProjectFile ignores it, so the content still reaches the caller.
func peekJudgeOutput(projectDir, srcName, scratchDir, destName string) (string, bool) {
	content, ok := autonomouspkg.PeekProjectFile(projectDir, srcName)
	if !ok {
		return "", false
	}
	if scratchDir != "" && destName != "" {
		dst := filepath.Join(scratchDir, destName)
		_ = os.WriteFile(dst, []byte(content), 0o600) // #nosec G304 G703 -- scratchDir/destName are built from internal identifiers (data dir + PRD/task IDs), not external input
	}
	return content, true
}

// judgeAskBody is the /api/ask request a judge sends on the ask path. kind is
// the backend the judgment is routed to, llm the named LLM entry when it
// differs from kind, and model the explicit model. node pins the call to the
// compute node the judge's lease holds ("" leaves the entry's node order alone).
func judgeAskBody(question, kind, llm, model, node string) map[string]any {
	body := map[string]any{"question": question, "backend": kind}
	if llm != "" && llm != kind {
		body["llm"] = llm
	}
	if model != "" {
		body["model"] = model
	}
	if node != "" {
		body["compute_node"] = node
	}
	return body
}

// verifierWatchdogTripError is the error a tripped verifier no-progress
// watchdog raises. It is a *autonomous.VerifierIdleError — not just the
// OneShotNoOutputError text spelling — so the executor's idle retry path
// (autonomous.IsVerifierIdleError in verifyRetryingIdle) sees the typed
// error and treats the trip as a verifier incident to retry on a fresh
// verifier instead of counting a worker failure against Task.Attempts.
func verifierWatchdogTripError(limit time.Duration) error {
	return autonomouspkg.NewVerifierIdleError(limit)
}

// verifierSessionNamePrefix is the sessionName prefix of the PRD task
// verifier one-shot session ("autonomous:verify:<task id>").
const verifierSessionNamePrefix = "autonomous:verify"

// oneShotPollInterval is the period at which the one-shot wait loop polls
// the session. Tests shorten it; production keeps the 3-second cadence.
var oneShotPollInterval = 3 * time.Second

// oneShotClock is the clock the verifier run cap reads on every poll. Tests
// inject a fake clock; production reads the wall clock.
var oneShotClock = time.Now

// sessionPaneMarker returns a fingerprint of the session's captured pane
// output tail, or "" when it cannot be read. A read failure yields an
// unchanged marker, which counts as no activity.
func sessionPaneMarker(cfg *config.Config, id string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loopbackBaseURL(cfg)+"/api/output?n=50&id="+url.QueryEscape(id), nil)
	if err != nil {
		return ""
	}
	if cfg.Server.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// judgeLiveSession, when set, returns the id of a guardrail-judge session
// that is still running and is named exactly sessionName, or "" when none
// is live (wireCapacity sets it from the session manager's live-session
// listing). runOneShotJSONSessionWithReader consults it for judge session
// names before it would POST /api/sessions/start and reuses (adopts) the
// live session instead of spawning a second one — the daemon-restart
// double-spawn guard: the capacity ledger is in-memory, so a restart drops
// the in-flight judge's lease while the judge session itself survives.
// Tests set a fake; nil means "no adopt, spawn as before".
var judgeLiveSession func(sessionName string) string

// verifierLiveSession, when set, returns the id of a task-verifier one-shot
// session ("autonomous:verify:<task id>") that is still running under exactly
// sessionName, or "" when none is live (wireCapacity sets it from the session
// manager's live-session listing). runOneShotJSONSessionWithSpawnHook consults
// it for verifier names before it would POST /api/sessions/start and reuses
// (adopts) the live session instead of spawning a second one — the same
// daemon-restart double-spawn guard as judgeLiveSession: the manager's
// in-memory waiter for the verifier does not survive a restart, while the
// tmux session does. Tests set a fake; nil means "no adopt, spawn as before".
var verifierLiveSession func(sessionName string) string

// runOneShotJSONSessionWithReader is the spawn / poll / kill body shared by
// runOneShotJSONSessionCaptureID and runOneShotJudgeSessionCaptureID. readOutput
// decides how the output file is read, and whether it is removed from the
// project directory.
func runOneShotJSONSessionWithReader(cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, readOutput judgeOutputReader, node string, launchTags launchTags) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithReaderAttr(sessionAttr{}, cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, readOutput, node, launchTags)
}

// runOneShotJSONSessionWithReaderAttr is runOneShotJSONSessionWithReader that
// stamps attr (Automaton id, task id, spend role) onto the session at start.
func runOneShotJSONSessionWithReaderAttr(attr sessionAttr, cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, readOutput judgeOutputReader, node string, launchTags launchTags) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithSpawnHookAttr(attr, cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, readOutput, node, launchTags, nil)
}

// runOneShotJSONSessionWithSpawnHook is runOneShotJSONSessionWithReader plus
// onSpawned, called with the session id as soon as the start request succeeds
// and before the reader starts waiting on the output. A failed spawn never
// calls it. A nil onSpawned makes this exactly runOneShotJSONSessionWithReader.
func runOneShotJSONSessionWithSpawnHook(cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, readOutput judgeOutputReader, node string, launchTags launchTags, onSpawned func(sessionID string)) (content string, sessionID string, err error) {
	return runOneShotJSONSessionWithSpawnHookAttr(sessionAttr{}, cfg, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName, timeout, readOutput, node, launchTags, onSpawned)
}

// runOneShotJSONSessionWithSpawnHookAttr is runOneShotJSONSessionWithSpawnHook
// that also stamps attr onto the session at start.
func runOneShotJSONSessionWithSpawnHookAttr(attr sessionAttr, cfg *config.Config, prdID, projectDir, backend, model, effort, sessionName, sessionTask, outputFile, scratchRelocateName string, timeout time.Duration, readOutput judgeOutputReader, node string, launchTags launchTags, onSpawned func(sessionID string)) (content string, sessionID string, err error) {
	relocate := oneShotOutputReader(cfg, prdID, sessionName, projectDir, outputFile, scratchRelocateName, readOutput)
	// Restart-recovery: reuse output written by a previous attempt of
	// the exact same call (same outputFile name, derived by the caller
	// from its own content hash).
	if existingContent, ok := relocate(); ok {
		fmt.Printf("[%s] reusing prior output file %s (%d bytes)\n", sessionName, outputFile, len(existingContent))
		return existingContent, "", nil
	}
	_ = os.Remove(outputFile) // clear stale/empty output from an incomplete prior attempt

	// Adopt, never double-spawn (daemon restart): a guardrail-judge
	// session named exactly sessionName may still be running even though
	// the in-memory capacity lease is gone. Reuse that live session
	// instead of starting a second judge for the same unit — two judges
	// would double-bill the session cap and race on the same
	// content-addressed output file. Only judge session names (parseable
	// by judgeUnitFromSessionName) consult the hook; every other caller
	// keeps its spawn behavior. The adopted judge writes the same output
	// file this call's poll loop reads, and the deferred kill below still
	// ends the session when the call returns.
	var startOut struct {
		ID string `json:"id"`
	}
	adopted := false
	if judgeLiveSession != nil {
		if unitID, ok := judgeUnitFromSessionName(sessionName); ok && unitID != "" {
			if id := judgeLiveSession(sessionName); id != "" {
				startOut.ID = id
				adopted = true
			}
		}
	}
	// The verifier's adopt guard: a task-verifier session named exactly
	// sessionName may still be running after a daemon restart (its waiter
	// died with the daemon, the tmux session did not). Reuse that live
	// session instead of starting a second verifier for the same task — a
	// second verifier would double-spend the session cap and race on the
	// same content-addressed output file. Only verifier session names
	// (parseable by verifierTaskFromSessionName) consult this hook; every
	// other caller keeps its spawn behavior.
	if !adopted && verifierLiveSession != nil {
		if taskID, ok := verifierTaskFromSessionName(sessionName); ok && taskID != "" {
			if id := verifierLiveSession(sessionName); id != "" {
				startOut.ID = id
				adopted = true
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if !adopted {
		startReq := map[string]any{
			"task":        sessionTask,
			"project_dir": projectDir,
			"backend":     backend,
			"model":       model,
			"name":        sessionName,
			"one_shot":    true,
			"prd_id":      prdID,
			// Planning/judgment sessions must never stage or commit the repo.
			"skip_snapshot": true,
			// PRD-owned judgment session: keep its tmux commands off the
			// production server.
			"scrub_tmux_env": true,
		}
		if effort != "" {
			startReq["effort"] = effort
		}
		attr.apply(startReq)
		// A judge holding a node lease starts on that node, the same way a worker
		// does. Absent when no node is held, so the session places itself as before.
		if node != "" {
			startReq["compute_node"] = node
		}
		// Launch placement tags (docs/plans/2026-11-06-automata-pages-redesign.md
		// section 12): each is optional and posted only when non-empty, so a
		// caller that passes the zero value posts exactly the body it sent before
		// this feature — the daemon then applies no launch tags at all.
		if launchTags.Role != "" {
			startReq["launch_role"] = launchTags.Role
		}
		if launchTags.Kind != "" {
			startReq["launch_kind"] = launchTags.Kind
		}
		if launchTags.Automaton != "" {
			startReq["launch_automaton"] = launchTags.Automaton
		}
		if launchTags.Stage != "" {
			startReq["launch_stage"] = launchTags.Stage
		}
		if launchTags.Profile != nil {
			startReq["worker_profile"] = launchTags.Profile
		}
		body, _ := json.Marshal(startReq)

		// A full session cap is a wait, not a failure: retry until a slot
		// frees or the timeout expires.
		var rb []byte
		for {
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
				loopbackBaseURL(cfg)+"/api/sessions/start",
				bytes.NewReader(body))
			if err != nil {
				return "", "", err
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set(server.InternalLaunchHeader, server.InternalLaunchValue(oneShotLaunchClass(launchTags)))
			httpReq.Header.Set(server.InternalModelUseHeader, string(oneShotModelUse(sessionName)))
			if cfg.Server.Token != "" {
				httpReq.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
			}
			resp, err := http.DefaultClient.Do(httpReq)
			if err != nil {
				return "", "", fmt.Errorf("%s session start: %w", sessionName, err)
			}
			rb, _ = io.ReadAll(resp.Body)
			resp.Body.Close() //nolint:errcheck
			if resp.StatusCode == http.StatusOK {
				break
			}
			if !strings.Contains(string(rb), "max sessions") {
				return "", "", fmt.Errorf("%s session start: %s — %s", sessionName, resp.Status, string(rb))
			}
			fmt.Printf("[%s] waiting for a free session slot: %s\n", sessionName, strings.TrimSpace(string(rb)))
			select {
			case <-ctx.Done():
				return "", "", fmt.Errorf("%s session start: %w while waiting for capacity", sessionName, ctx.Err())
			case <-time.After(15 * time.Second):
			}
		}
		if err := json.Unmarshal(rb, &startOut); err != nil {
			return "", "", fmt.Errorf("%s session start: malformed JSON: %w", sessionName, err)
		}
		if startOut.ID == "" {
			return "", "", fmt.Errorf("%s session start: no id in response: %s", sessionName, string(rb))
		}
	}
	sessionID = startOut.ID
	if onSpawned != nil {
		onSpawned(sessionID)
	}
	if verifierSessionStarted != nil {
		verifierSessionStarted(sessionName, sessionID)
	}
	if judgeSessionStarted != nil {
		judgeSessionStarted(sessionName, sessionID)
	}
	if adopted {
		fmt.Printf("[%s] adopting live session %s (a verifier or judge with this name is already running — not spawning a second)\n", sessionName, startOut.ID)
	} else {
		fmt.Printf("[%s] spawned %s (backend=%s, output=%s)\n", sessionName, startOut.ID, backend, outputFile)
	}
	// Record the spawn time as soon as the session id is known: while the
	// daemon is still delivering the task within its delivery budget the
	// session can sit in waiting_input before the Claude main prompt is
	// ready, so the waiting_input stall check is exempt during that window
	// (see decomposeWaitingInputTick).
	spawnedAt := time.Now()

	return waitOneShotJSONSession(ctx, cfg, prdID, sessionName, backend, model, projectDir, outputFile, timeout, sessionID, spawnedAt, relocate)
}

// oneShotOutputReader returns the reader that polls a one-shot session's
// output: readOutput applied to the output file's base name under projectDir,
// with the scratch copy named scratchRelocateName under the PRD's scratch dir.
func oneShotOutputReader(cfg *config.Config, prdID, sessionName, projectDir, outputFile, scratchRelocateName string, readOutput judgeOutputReader) func() (string, bool) {
	scratchDir, scratchErr := autonomouspkg.ScratchDir(expandHome(cfg.DataDir), prdID)
	if scratchErr != nil {
		fmt.Printf("[%s] scratch dir for prd=%s: %v\n", sessionName, prdID, scratchErr)
	}
	return func() (string, bool) {
		return readOutput(projectDir, filepath.Base(outputFile), scratchDir, scratchRelocateName)
	}
}

// waitOneShotJSONSession is the wait half of runOneShotJSONSessionWithSpawnHook,
// shared with the planning reader that re-attaches to a planner session after a
// daemon restart (cmd/datawatch/planning_reattach.go). It polls session
// sessionID until its output file is ready (relocate reports it), the session
// reaches a terminal state, or ctx ends, and it kills the session on return.
// The completion rules are the same whichever caller waits. spawnedAt is when
// the session was known to be running; it anchors the waiting_input grace.
func waitOneShotJSONSession(ctx context.Context, cfg *config.Config, prdID, sessionName, backend, model, projectDir, outputFile string, timeout time.Duration, sessionID string, spawnedAt time.Time, relocate func() (string, bool)) (string, string, error) {
	startOut := struct {
		ID string `json:"id"`
	}{ID: sessionID}
	// Best-effort: kill the session when this function returns (handles
	// TUI sessions that land in waiting_input after writing the output).
	defer func() {
		killCtx, killCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer killCancel()
		killBody, _ := json.Marshal(map[string]string{"id": sessionID})
		killReq, err := http.NewRequestWithContext(killCtx, http.MethodPost,
			loopbackBaseURL(cfg)+"/api/sessions/kill", bytes.NewReader(killBody))
		if err != nil {
			return
		}
		killReq.Header.Set("Content-Type", "application/json")
		if cfg.Server.Token != "" {
			killReq.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
		}
		if r, err := http.DefaultClient.Do(killReq); err == nil {
			_ = r.Body.Close()
		}
		fmt.Printf("[%s] killed %s\n", sessionName, sessionID)
	}()

	// role names this session's job in the no-output error family, e.g.
	// "decompose" for the PRD planning session.
	role := strings.TrimPrefix(sessionName, "autonomous:")

	// Poll for session completion.
	tick := time.NewTicker(oneShotPollInterval)
	defer tick.Stop()
	waitingInputTicks := 0
	// Session idle detector (autonomous.session_idle_timeout_seconds):
	// idleSince is when the session was first seen parked in waiting_input in
	// the current unbroken run.
	idleLimit := time.Duration(config.NormalizeSessionIdleTimeoutSeconds(cfg.Autonomous.SessionIdleTimeoutSeconds)) * time.Second
	var idleSince time.Time
	// Verifier no-progress watchdog (autonomous.verifier_no_progress_timeout_seconds):
	// verifier sessions only; decompose and worker sessions are untouched.
	var verifierWatchdog *autonomouspkg.VerifierWatchdog
	var watchdogLimit time.Duration
	// Verifier run cap (autonomous.verifier_max_run_seconds): a progress-blind
	// ceiling on one verifier run's accumulated run time, excluding time spent
	// waiting for a capacity slot. Verifier sessions only.
	var verifierRunLimit *autonomouspkg.VerifierRunLimit
	if strings.HasPrefix(sessionName, verifierSessionNamePrefix) {
		watchdogLimit = time.Duration(config.NormalizeVerifierNoProgressTimeoutSeconds(cfg.Autonomous.VerifierNoProgressTimeoutSeconds)) * time.Second
		verifierWatchdog = autonomouspkg.NewVerifierWatchdog(spawnedAt, watchdogLimit)
		runCapSeconds := config.VerifierRunCapSeconds(cfg.Autonomous.VerifierMaxRunSeconds)
		verifierRunLimit = autonomouspkg.NewVerifierRunLimit(time.Duration(runCapSeconds) * time.Second)
	}
	for {
		select {
		case <-ctx.Done():
			return "", sessionID, &autonomouspkg.OneShotNoOutputError{Msg: sessionOneShotTimeoutMessage(sessionName, startOut.ID, backend, model, timeout), TimedOut: true}
		case <-tick.C:
			pollReq, err := http.NewRequestWithContext(ctx, http.MethodGet,
				loopbackBaseURL(cfg)+"/api/sessions/"+startOut.ID, nil)
			if err != nil {
				continue
			}
			if cfg.Server.Token != "" {
				pollReq.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
			}
			pollResp, err := http.DefaultClient.Do(pollReq)
			if err != nil {
				continue
			}
			pollBody, _ := io.ReadAll(pollResp.Body)
			pollResp.Body.Close() //nolint:errcheck

			var s struct {
				State       string `json:"state"`
				TmuxSession string `json:"tmux_session"`
				ProjectDir  string `json:"project_dir"`
				EndNote     string `json:"end_note"`
			}
			if err := json.Unmarshal(pollBody, &s); err != nil {
				continue
			}
			// Output-file-first: whenever the file exists and has
			// content, treat the call as done regardless of session
			// state — see decomposeFnSession's identical reasoning.
			if content, ok := relocate(); ok {
				fmt.Printf("[%s] %s state=%q, output file ready (%d bytes) — treating as complete\n", sessionName, startOut.ID, s.State, len(content))
				return content, sessionID, nil
			}
			if verifierWatchdog != nil {
				marker := sessionPaneMarker(cfg, startOut.ID)
				// v9.10.0 (BL419 D.1) + phase 1 (BL432): the watchdog now
				// decides on the full liveness signal set. The runner-side
				// probes all fail safe: no live runner process → not-alive
				// (never ends on that alone), unknown probe result or unset
				// server host → ActiveRequest=false (a probe failure is
				// "no evidence either way", never a kill or a save), and no
				// ledger view → SlotNone. When the watchdog ends the session
				// the log must identify exactly which signals it saw.
				now := time.Now()
				requestState := probeModelServerRequest(cfg.Ollama.Host, model)
				signals := autonomouspkg.ProgressSignals{
					Marker:        marker,
					RunnerAlive:   hasLiveChildProcess(s.TmuxSession, s.ProjectDir),
					ActiveRequest: requestState == modelServerRequestActive,
				}
				if taskID, ok := verifierTaskFromSessionName(sessionName); ok {
					if slotFn := verifierCapacitySlotState; slotFn != nil {
						signals.Slot = slotFn(autonomouspkg.VerifyHolder(taskID))
					}
				}
				if verifierWatchdog.Decide(now, signals) {
					runner := "not alive"
					if signals.RunnerAlive {
						runner = "alive"
					}
					request := "unknown"
					switch requestState {
					case modelServerRequestActive:
						request = "active"
					case modelServerRequestIdle:
						request = "idle"
					}
					slot := "none"
					switch signals.Slot {
					case autonomouspkg.SlotHeld:
						slot = "held"
					case autonomouspkg.SlotWaiting:
						slot = "waiting"
					}
					fmt.Printf("[%s] %s no progress for %v — no-progress watchdog ending session (runner: %v; model-server request: %v; capacity slot: %v; no output file, no pane change)\n",
						sessionName, startOut.ID, watchdogLimit, runner, request, slot)
					return "", sessionID, verifierWatchdogTripError(watchdogLimit)
				}
				// Run cap: decided on every poll with the same slot state the
				// watchdog saw, so waiting-for-slot time is excluded.
				runNow := oneShotClock()
				if verifierRunLimit.Decide(runNow, signals.Slot) {
					ran := verifierRunLimit.Elapsed(runNow)
					capSeconds := config.VerifierRunCapSeconds(cfg.Autonomous.VerifierMaxRunSeconds)
					fmt.Printf("[%s] %s run cap reached — ran %v, cap %ds (autonomous.verifier_max_run_seconds); ending session\n",
						sessionName, startOut.ID, ran, capSeconds)
					return "", sessionID, &autonomouspkg.OneShotNoOutputError{
						Msg: fmt.Sprintf("verifier session %s ended at its run cap: ran %v, cap %ds (autonomous.verifier_max_run_seconds)",
							startOut.ID, ran.Round(time.Second), capSeconds),
						RunCap:        true,
						RunCapElapsed: ran,
						RunCapSeconds: capSeconds,
					}
				}
			}
			// waiting_input debounce, mirroring the task executor's
			// stall check (see waitingInputTick). A one-shot decompose
			// session is never answered by a human, so a sustained
			// waiting_input is a stuck session: kill it (the deferred kill
			// above) and report the no-output family rather than polling
			// to the timeout. Scoped to claude-code like the executor:
			// other backends show a persistent prompt-looking status line
			// that would be misread as waiting_input.
			var stalled bool
			if sessionName == decomposeSessionName && backend == "claude-code" {
				// The decompose launch uses the same
				// session.task_delivery_window_seconds and
				// session.task_delivery_attempts keys as every other one-shot
				// session (decomposeDeliveryGrace wraps
				// cfg.Session.TaskDeliveryBudgetTotal(), nil-safe). The daemon
				// can still be delivering the task for the whole of that budget,
				// so waiting_input inside it is normal and must not fire the
				// stall check; failed/killed/cancelled states below still end the
				// wait at once.
				waitingInputTicks, stalled = decomposeWaitingInputTick(waitingInputTicks, session.State(s.State), time.Since(spawnedAt), decomposeDeliveryGrace(cfg))
			}
			if stalled {
				fmt.Printf("[%s] %s state=waiting_input for %d ticks — killing; one-shot session cannot answer\n", sessionName, startOut.ID, waitingInputTicks)
				return "", sessionID, &autonomouspkg.OneShotNoOutputError{Msg: fmt.Sprintf("one-shot %s session %s ended with state waiting_input without producing output (backend=%s, model=%q)", role, startOut.ID, backend, model)}
			}
			// Session idle detector: a one-shot verifier parked in
			// waiting_input with no work child of its runner past the budget
			// will never write its output. Returning here fires the
			// deferred kill above, and the infra error feeds the retry budget.
			if s.State != "waiting_input" {
				idleSince = time.Time{}
			} else {
				if idleSince.IsZero() {
					idleSince = time.Now()
				}
				if idleFor := time.Since(idleSince); idleFor > idleLimit {
					_, outputAge, _ := staleWorkerCheck(outputFile, idleLimit, time.Now())
					idleObs := autonomouspkg.SessionIdleObservation{
						SessionID:           startOut.ID,
						Backend:             backend,
						Model:               model,
						State:               s.State,
						IdleFor:             idleFor,
						OutputAge:           outputAge,
						LogLastEventAge:     piLogLastEventAge(backend, pilog.SessionsRoot(), projectDir, spawnedAt, time.Now()),
						HasLiveChildProcess: hasLiveChildProcess(s.TmuxSession, s.ProjectDir),
						Limit:               idleLimit,
					}
					if idleStalled, idleReason := idleObs.Stalled(); idleStalled {
						alertspkg.EmitSystem(alertspkg.LevelError, "Verifier session idle without completion",
							fmt.Sprintf("prd=%s session=%s backend=%s model=%s: %s", prdID, startOut.ID, backend, model, idleReason))
						return "", sessionID, autonomouspkg.SessionIdleError(idleObs)
					}
				}
			}
			switch s.State {
			case "complete":
				return "", sessionID, fmt.Errorf("%s session %s completed but output file %s not found (backend=%s, model=%q)", sessionName, startOut.ID, outputFile, backend, model)
			case "failed", "killed", "cancelled":
				// Give the output file one last chance: the session may
				// have written it in the same instant it was killed.
				time.Sleep(3 * time.Second)
				if content, ok := relocate(); ok {
					fmt.Printf("[%s] %s state=%q, output file appeared after kill (%d bytes)\n", sessionName, startOut.ID, s.State, len(content))
					return content, sessionID, nil
				}
				msg := fmt.Sprintf("one-shot %s session %s ended with state %s without producing output (backend=%s, model=%q)", role, startOut.ID, s.State, backend, model)
				// The session record says who ended it. A planner the operator
				// ended is not started again.
				operator := autonomouspkg.OperatorEndCaller(s.EndNote)
				if operator != "" {
					msg += ", ended by the operator (" + operator + ")"
				}
				return "", sessionID, &autonomouspkg.OneShotNoOutputError{Msg: msg, OperatorEndedBy: operator}
			}
		}
	}
}
