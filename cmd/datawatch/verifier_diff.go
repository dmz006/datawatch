package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
)

// waitingInputStallThreshold is how many consecutive ticks (each 3s in the
// verify wait loop, so ~9s) of session.StateWaitingInput a one-shot task
// session must show before it's treated as genuinely stuck asking an
// interactive question — not a momentary disclaimer-prompt flicker (see
// claude_auto_accept_disclaimer) — and killed for retry. Found live on PRD
// a2833a5e (v8.36.1): every autonomous task session is one_shot=true and
// expected to reach DATAWATCH_COMPLETE without ever needing a human to
// answer a prompt, so sustained StateWaitingInput here always means stuck.
const waitingInputStallThreshold = 3

// waitingInputTick advances the debounce counter the verify wait loop uses
// to decide whether a one-shot session's StateWaitingInput has become a
// genuine stall: consecutiveTicks resets to 0 on any other state (so a
// flicker back to Running before the threshold doesn't count towards it),
// and increments while StateWaitingInput persists. stalled reports whether
// the threshold was just crossed on this tick.
func waitingInputTick(consecutiveTicks int, state session.State) (newTicks int, stalled bool) {
	if state != session.StateWaitingInput {
		return 0, false
	}
	newTicks = consecutiveTicks + 1
	return newTicks, newTicks >= waitingInputStallThreshold
}

// ensureProjectDirOwnGitRepo (v8.36.7) gives projectDir its own git repo
// when git's upward repo discovery from inside it would otherwise fall
// through all the way to homeDir — found live on PRD a2833a5e: a project
// dir with no .git of its own doesn't make `git -C projectDir rev-parse
// HEAD` fail, it silently returns the nearest ANCESTOR repo's SHA instead.
// When a worker later ran `git add -A` (every one-shot task's checkpoint
// protocol instructs this) from inside that project dir, it staged
// relative to that ancestor repo's root — and when the ancestor turned out
// to be the operator's own home directory, it began staging the entire
// home directory (.gnupg, .kube, .docker, .claude.json, ...) before being
// caught and killed. Only intervenes in that specific dangerous case;
// a project dir intentionally nested inside some other real repo (whose
// discovered toplevel is anything other than exactly homeDir) is left
// untouched. runGit is injected so tests don't need a real git binary
// side effect beyond a temp dir; production passes the real exec runner.
func ensureProjectDirOwnGitRepo(ctx context.Context, projectDir, homeDir string, runGit func(ctx context.Context, args ...string) ([]byte, error)) {
	if projectDir == "" || homeDir == "" {
		return
	}
	top, err := runGit(ctx, "-C", projectDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return
	}
	if strings.TrimSpace(string(top)) != filepath.Clean(homeDir) {
		return
	}
	_, _ = runGit(ctx, "init", projectDir)
	_, _ = runGit(ctx, "-C", projectDir, "config", "user.email", "datawatch@localhost")
	_, _ = runGit(ctx, "-C", projectDir, "config", "user.name", "datawatch")
}

// execGit runs git with the given args, used as ensureProjectDirOwnGitRepo's
// production runGit implementation.
func execGit(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "git", args...).Output()
}

// askFailureReason (v8.36.10) distinguishes a /api/ask proxy call that
// itself failed (non-2xx status, or a {"error": "..."} body — no "answer"
// field at all) from one that succeeded and produced text worth trying to
// parse as the model's own (possibly malformed) answer. Found live: a
// verifier call against a real-sized diff hit /api/ask's own 300s Ollama
// timeout ("context deadline exceeded") under real node contention, and
// the resulting {"error": "..."} response — which was never a model
// answer to begin with — got silently treated as "the model returned text
// that didn't parse", reported as the misleading "verifier: unparseable
// response" with zero indication anything had actually timed out.
func askFailureReason(statusCode int, body []byte) (reason string, failed bool) {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	if statusCode == http.StatusOK && e.Error == "" {
		return "", false
	}
	if e.Error != "" {
		return e.Error, true
	}
	return fmt.Sprintf("HTTP %d", statusCode), true
}

// extractJSON (v8.36.8) recovers a JSON object from raw LLM output that
// isn't itself pure JSON. Every "reply with STRICT JSON only" prompt in
// this codebase (verifier, guardrail, scan grader, orchestrator guardrail)
// used to feed the model's raw answer straight into json.Unmarshal and
// treat ANY deviation as an outright failure — found live retrying PRD
// a2833a5e: two different tasks both failed verification with "verifier:
// unparseable response" against a real (large, markdown-heavy) diff, while
// a synthetic small-diff probe against the same model came back as clean
// JSON both times. Models routinely wrap JSON in a markdown code fence, a
// leading/trailing prose sentence, or — for reasoning models — a
// <think>...</think> preamble, despite explicit instructions not to.
// Strips a ```json fence when present, otherwise falls back to the span
// from the first '{' to the last '}' in the text; returns the input
// unchanged if it already looks like bare JSON or no such span exists.
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && s[0] == '{' && s[len(s)-1] == '}' {
		return s
	}
	if i := strings.Index(s, "```"); i >= 0 {
		rest := strings.TrimPrefix(s[i+3:], "json")
		rest = strings.TrimPrefix(rest, "\n")
		if j := strings.Index(rest, "```"); j >= 0 {
			if fenced := strings.TrimSpace(rest[:j]); fenced != "" {
				s = fenced
			}
		}
	}
	if len(s) > 1 && s[0] == '{' && s[len(s)-1] == '}' {
		return s
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// verifierCandidate is one resolved (backend, kind, model) option to try
// for the verifier's capacity admission, in the order they should be tried.
type verifierCandidate struct {
	backend string
	kind    string
	model   string
}

// resolveVerifierCandidates (v8.36.9) resolves an ordered list of ask-
// compatible options to try for verifier/guardrail capacity when multiple
// autonomous.verification_backends are configured — see that field's doc
// comment (config.AutonomousConfig) for why this exists: a claude-code PRD's
// verifier otherwise always falls back to one hardcoded default backend,
// which can be blocked indefinitely by unrelated local GPU contention on
// that single node. Skips any entry that isn't ask-compatible (session-only
// backends have no single-shot ask adapter regardless of configuration).
// Each candidate uses its own registry-resolved default model, not any
// single configured VerificationModel — forcing one model across
// heterogeneous nodes isn't safe.
func resolveVerifierCandidates(backends []string, resolveAskBackend func(raw string) (kind, model string, err error), askCompatible func(kind string) bool) []verifierCandidate {
	var out []verifierCandidate
	for _, b := range backends {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		kind, model, err := resolveAskBackend(b)
		if err != nil || !askCompatible(kind) {
			continue
		}
		out = append(out, verifierCandidate{backend: b, kind: kind, model: model})
	}
	return out
}

// resolveVerifierBackendModel decides which backend+model the verifier
// should use, and whether that call needs a real tool-using session
// instead of a text-only /api/ask call. v8.36.0 — previously this always
// fell back to a hardcoded "ollama" (and whatever model that resolved to
// daemon-wide) when verification_backend/model were unconfigured,
// ignoring the PRD's own backend entirely — so a Claude-backed PRD's work
// still got judged by whatever the global Ollama default happened to be
// (often a small model picked for other purposes). Default to the PRD's
// own backend/model instead when unconfigured.
//
// B124 (2026-10-12) — found live debugging why BL416's verifier never got
// real tool access: this function's own doc comment used to say
// session-only kinds (claude-code, opencode-acp, ...) "can never serve
// this call" and fall through to "ollama" — true for a bare /api/ask
// call, since those kinds have no inference-dispatcher adapter, but it
// turned a configured tool-capable backend into a silent downgrade to
// whatever ollama happened to be, with no warning anywhere. When the
// resolved kind is session-only AND there is a real projectDir to spawn
// into, useSession=true instead of downgrading — the caller routes that
// case through runOneShotJSONSession (a real one-shot tool-using session)
// rather than /api/ask. A session-only kind with no projectDir (a
// headless PRD, no worktree) has nowhere to spawn into and still
// downgrades to ollama, same as before this change — but see the
// "no project_dir" case's logged warning at the call site.
//
// resolveAskBackend, askCompatible and isSessionKind are passed in rather
// than closed over so this decision logic is a pure, independently
// testable function.
func resolveVerifierBackendModel(
	cfgBackend, cfgModel, prdBackend, prdModel, projectDir string,
	resolveAskBackend func(raw string) (kind, model string, err error),
	askCompatible func(kind string) bool,
	isSessionKind func(kind string) bool,
) (vbackend, vkind, verifyModel string, useSession bool) {
	return resolveVerifierBackendModelWithSessionModel(cfgBackend, cfgModel, prdBackend, prdModel, projectDir, "",
		resolveAskBackend, askCompatible, isSessionKind)
}

// resolveVerifierBackendModelWithSessionModel is resolveVerifierBackendModel
// plus one parameter, sessionModel: a model explicitly chosen FOR
// cfgBackend at a per-unit level (a task / story / Automaton verification
// override). The B124 follow-up below refuses to carry cfgModel into a
// session call because the flat global VerificationModel is an
// ask-compatible name that a session backend may reject — but a per-unit
// override's model was picked together with its backend, so when the
// call ends up session-routed on that backend it is the right model to
// use. Empty sessionModel (the global path) is exactly
// resolveVerifierBackendModel. It never applies when the backend was
// downgraded to ollama (useSession is false then).
func resolveVerifierBackendModelWithSessionModel(
	cfgBackend, cfgModel, prdBackend, prdModel, projectDir, sessionModel string,
	resolveAskBackend func(raw string) (kind, model string, err error),
	askCompatible func(kind string) bool,
	isSessionKind func(kind string) bool,
) (vbackend, vkind, verifyModel string, useSession bool) {
	usingPRDBackend := false
	vbackend = cfgBackend
	if vbackend == "" {
		vbackend = prdBackend
		usingPRDBackend = vbackend != ""
	}
	if vbackend == "" {
		vbackend = "ollama"
	}
	var vmodel string
	vkind, vmodel, _ = resolveAskBackend(vbackend)
	if !askCompatible(vkind) {
		if needsSessionJudgment(vkind, projectDir, isSessionKind) {
			useSession = true
		} else {
			vbackend = "ollama"
			usingPRDBackend = false
			vkind, vmodel, _ = resolveAskBackend(vbackend)
		}
	}
	// B124 follow-up (v9.0.45) — cfgModel (VerificationModel) is an
	// ask-compatible model name (e.g. an Ollama model like
	// "qwen3.8:27b") and must never be applied to a session-based call:
	// found live, a real claude-code verify session rejected it outright
	// ("There's an issue with the selected model (qwen3.8:27b)...") and
	// hung until the session timeout killed it. A session call instead
	// prefers the PRD's own model when one is explicitly configured
	// there (it's at least a model the PRD's own backend understands),
	// otherwise the backend's own registry-default model (vmodel, e.g.
	// claude-code's configured "opus").
	if useSession {
		if sessionModel != "" {
			verifyModel = sessionModel
		} else if usingPRDBackend && prdModel != "" {
			verifyModel = prdModel
		} else {
			verifyModel = vmodel
		}
		return vbackend, vkind, verifyModel, useSession
	}
	verifyModel = cfgModel
	if verifyModel == "" {
		if usingPRDBackend && prdModel != "" {
			verifyModel = prdModel
		} else {
			verifyModel = vmodel
		}
	}
	return vbackend, vkind, verifyModel, useSession
}

// gitWorkingTreeDiffSince returns the diff of UNCOMMITTED changes to tracked
// files that were modified at or after `since` — evidence the worker
// specifically produced during this task's own run, not a leftover from an
// earlier task, and not a concurrent unrelated edit to the same project_dir
// made before this task started.
//
// This is the signal a commit-range diff (`git diff preTaskSHA..HEAD`) cannot
// see: a worker that edits an already-tracked file without committing —
// the normal case when session.auto_git_commit is off, the operator default —
// leaves HEAD unmoved, so the commit-range diff is always empty even after
// real work. An unscoped `git diff HEAD` fixes that but overcorrects: it
// shows EVERY uncommitted change in the whole repo regardless of when it
// happened, so once any earlier task (or an unrelated concurrent edit to the
// same project_dir) leaves one uncommitted tracked-file change, every
// following task's verification sees that same stale diff as "its" evidence
// and can pass having done nothing — observed live on PRD 0fb4e302
// (2026-09-27): with the unscoped version, task 4 ("eval DAG node") and task
// 5 ("red-team pipeline") both passed verification within seconds of
// spawning, against a diff that was actually this file's own uncommitted
// source edits, not their target markdown files (which were untouched).
// Scoping by mtime-since-task-start closes that: a change made before the
// task's own StartedAt cannot be evidence of this task's work.
// Returns both the diff bytes and the names list (the latter also used by
// the FilesTouched-recording caller so it doesn't have to re-derive the
// same mtime-scoped file set with a second pass).
func gitWorkingTreeDiffSince(ctx context.Context, projectDir string, since time.Time) ([]byte, []string, error) {
	changed, err := gitNameList(ctx, projectDir, "diff", "--name-only", "-z", "--relative", "HEAD")
	if err != nil {
		return nil, nil, err
	}
	var recent []string
	for _, f := range changed {
		fi, statErr := os.Stat(filepath.Join(projectDir, f))
		if statErr != nil {
			continue // deleted since; nothing to show for it
		}
		if !fi.ModTime().Before(since) {
			recent = append(recent, f)
		}
	}
	if len(recent) == 0 {
		return nil, nil, nil
	}
	args := append([]string{"-C", projectDir, "diff", "HEAD", "--"}, recent...)
	diff, err := exec.CommandContext(ctx, "git", args...).Output()
	return diff, recent, err
}

// The saved list holds unusual names as git quotes them; planned names are plain.
// Decoding here leaves the saved list valid for tasks already running.
func preTaskUntrackedSet(files []string) map[string]struct{} {
	set := make(map[string]struct{}, len(files))
	for _, f := range files {
		if strings.HasPrefix(f, `"`) {
			if name, err := strconv.Unquote(f); err == nil {
				f = name
			}
		}
		set[f] = struct{}{}
	}
	return set
}

// Callers pass -z: otherwise git quotes unusual names, which then match no file.
func gitNameList(ctx context.Context, dir string, args ...string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// The names only feed the touched-files record, so only a failed patch is an error.
func committedTaskDiff(ctx context.Context, dir, preSHA string) (diff []byte, names []string, err error) {
	diff, err = exec.CommandContext(ctx, "git", "-C", dir, "diff", "--relative", preSHA+"..HEAD").Output()
	if err != nil {
		return nil, nil, err
	}
	names, _ = gitNameList(ctx, dir, "diff", "--name-only", "-z", "--relative", preSHA+"..HEAD")
	return diff, names, nil
}

// priorAttemptWorkLanded collects the committed diff produced by an earlier
// attempt's commits (identified by SHA) that are still reachable from the
// current HEAD. Each non-empty sha that is reachable (a merge-base ancestor
// of HEAD) contributes its `git show` patch to diff, concatenated in the
// given order, and its `git show --name-only` changed-file names to names
// (deduped, empty lines dropped). Non-reachable shas — work that was rolled
// back or rewritten away — are skipped entirely. ok is true when at least
// one reachable sha produced a non-empty diff. baseSHA is accepted for
// sanity: if non-empty and not itself an ancestor of HEAD, return ok=false
// (the commit the attempt was based on is gone, so none of its work on top
// of it can be meaningful evidence either).
func priorAttemptWorkLanded(ctx context.Context, dir, baseSHA string, commitSHAs []string) (diff []byte, names []string, ok bool) {
	isAncestor := func(sha string) bool {
		cmd := exec.CommandContext(ctx, "git", "-C", dir, "merge-base", "--is-ancestor", sha, "HEAD")
		return cmd.Run() == nil
	}

	if baseSHA != "" && !isAncestor(baseSHA) {
		return nil, nil, false
	}

	seen := make(map[string]struct{})
	for _, sha := range commitSHAs {
		if sha == "" {
			continue
		}
		if !isAncestor(sha) {
			continue
		}
		d, err := exec.CommandContext(ctx, "git", "-C", dir, "show", "--format=", "--relative", sha).Output()
		if err == nil && len(d) > 0 {
			diff = append(diff, d...)
		}
		n, err := gitNameList(ctx, dir, "show", "--format=", "--name-only", "-z", "--relative", sha)
		if err == nil {
			for _, name := range n {
				if _, dup := seen[name]; dup {
					continue
				}
				seen[name] = struct{}{}
				names = append(names, name)
			}
		}
	}

	return diff, names, len(diff) > 0
}

// resolveEmptyDiffWithPriorWork is the pure decision the verifier makes
// when its per-attempt evidence bundle (committed diff, working-tree diff,
// new untracked files, overwritten files) came back completely empty, i.e.
// taskProducedNoOutput is about to fire. If this is a retry (at least one
// attempt commit SHA recorded) AND priorAttemptWorkLanded confirmed one of
// those shas is reachable from HEAD with a non-empty diff (an earlier
// attempt already committed the real work and it is still in HEAD), the
// empty diff is explained by the retry — fall through to normal
// verification with the prior attempt's diff as evidence. In every other
// case (first attempt, no attempt commits, or prior commits rolled back /
// unreachable) it returns false and the verifier behaves exactly as before
// (no-output failure, harness-crash check included).
func resolveEmptyDiffWithPriorWork(perAttemptEmpty, hasAttemptCommitSHAs, priorWorkLanded bool) bool {
	return perAttemptEmpty && hasAttemptCommitSHAs && priorWorkLanded
}

// taskProducedNoOutput reports whether none of the verifier's evidence
// signals found anything: no committed diff, no uncommitted diff against a
// tracked file made during this task's run, no new untracked file, and no
// pre-existing untracked file the task's planned outputs say it touched.
func taskProducedNoOutput(committedDiff, workingDiff []byte, newUntrackedFiles, overwrittenFilesSections []string) bool {
	return len(committedDiff) == 0 && len(workingDiff) == 0 &&
		len(newUntrackedFiles) == 0 && len(overwrittenFilesSections) == 0
}

// harnessCrashSignatures (2026-10-15, live incident) — lines an opencode
// non-interactive `run` invocation can print to its own stdout, with exit
// code 0, after the harness itself crashed mid-session rather than the
// model judging anything. Confirmed live across 3 independent task
// failures the same night (BL427 Phase 2, BL431 Phase 1, BL464) — all
// three produced an empty diff, and all three session logs show the
// model made real tool calls (Read/Grep) before this line appeared and
// the wrapper script's unconditional completion echo fired right after.
// Without this check, a harness crash is misclassified as Category
// "content" ("the model tried and found nothing to do") instead of
// "infra" ("the mechanism itself never finished its job") — see
// FailureReason's doc comment for the taxonomy. Misclassifying it as
// content means BL410's retry budget never kicks in, and the task is
// held exhausted after one attempt instead of being retried as an infra
// blip. Extend this list as new opencode/harness crash signatures are
// confirmed live; do not add speculative entries.
var harnessCrashSignatures = []string{
	"no user query found in messages",
}

// detectHarnessCrash tails a task's session output looking for a known
// harness-crash signature (see harnessCrashSignatures). Returns the
// matched line, or "" if none is found or the output can't be read —
// best-effort only, never fails verification on its own.
func detectHarnessCrash(tailOutput func(sessionID string, n int) (string, error), sessionID string) string {
	if tailOutput == nil || sessionID == "" {
		return ""
	}
	out, err := tailOutput(sessionID, 400)
	if err != nil || out == "" {
		return ""
	}
	lower := strings.ToLower(out)
	for _, sig := range harnessCrashSignatures {
		if idx := strings.Index(lower, strings.ToLower(sig)); idx != -1 {
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(strings.ToLower(line), strings.ToLower(sig)) {
					return strings.TrimSpace(line)
				}
			}
			return sig
		}
	}
	return ""
}

// dedupeFiles merges several file-path lists (the verifier's distinct
// evidence sources — committed diff, working-tree diff, new untracked
// files, overwritten pre-existing files) into one sorted, deduplicated
// list for RecordTaskFilesTouched. Order of the inputs doesn't matter to
// the caller; a stable sorted order just makes the persisted value
// diff-friendly across repeated verifications of the same task.
func dedupeFiles(lists ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, l := range lists {
		for _, f := range l {
			if f == "" {
				continue
			}
			if _, ok := seen[f]; ok {
				continue
			}
			seen[f] = struct{}{}
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// parseVerifierReply reads a verifier's reply as a verdict. A reply that is not
// JSON, or JSON with no "ok" field, carries no verdict and is an error: reading
// it as ok=false would count it against the work and run the worker again.
func parseVerifierReply(reply string) (autonomouspkg.VerificationResult, error) {
	var v autonomouspkg.VerificationResult
	raw := []byte(extractJSON(reply))
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, err
	}
	var has struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &has); err != nil || has.OK == nil {
		return v, errors.New(`the reply has no "ok" field`)
	}
	return v, nil
}
