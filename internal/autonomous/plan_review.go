// Plan review — a one-shot LLM judgment over the freshly decomposed PRD
// plan (spec vs. stories/tasks), recorded on the PRD and optionally
// blocking Manager.Approve depending on the configured mode.
//
// Modes (plan_review_mode, empty default = "off"):
//   - "off"   — runPlanReview is a no-op; PRD.PlanReview stays nil;
//     Approve is never affected. (The 2026-10-17 baseline: no
//     pre-approval review exists at all — this task adds it.)
//   - "warn"  — runs + persists the verdict + a Decision row, but is
//     never a decompose nor an approval failure.
//   - "block" — runs + persists; if the latest verdict has ok: false
//     (and was produced, i.e. not a reviewer outage) Approve refuses
//     with the summary. A reviewer outage (ReviewerFailed=true) is
//     recorded as evidence and displayed, but is NOT an approval
//     blocker — an outage must never wedge the operator's gate.
//
// A bad or unparseable reviewer response degrades to
// verdict.ReviewerFailed=true and ok:false with a "reviewer failed /
// unparseable verdict" summary; a missing backend falls back like the
// decompose/guardrail wiring (askCompatible → "ollama").
package autonomous

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

// Finding categories (bounded set; the reviewer is instructed to use
// only these — an unknown category is still recorded verbatim so an
// operator can see what the reviewer said).
const (
	PlanReviewCategoryMissing             = "missing"
	PlanReviewCategoryWeakened            = "weakened"
	PlanReviewCategoryTooLarge            = "too_large"
	PlanReviewCategoryWrongDependency     = "wrong_dependency"
	PlanReviewCategoryFragileVerification = "fragile_verification"
	PlanReviewCategoryOutOfScope          = "out_of_scope"
)

// Plan-review modes.
const (
	PlanReviewModeOff   = "off"
	PlanReviewModeWarn  = "warn"
	PlanReviewModeBlock = "block"
)

// normalizePlanReviewMode lower-cases/ trims the raw configured mode and
// maps everything unrecognized (including empty) to "off". The
// operator-facing validity check is validPlanReviewMode: internal/config
// rejects typos at load time so a misspelling cannot silently disable a
// warn/block gate.
func normalizePlanReviewMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case PlanReviewModeWarn:
		return PlanReviewModeWarn
	case PlanReviewModeBlock:
		return PlanReviewModeBlock
	default:
		return PlanReviewModeOff
	}
}

// validPlanReviewMode reports whether s is an acceptable value for
// plan_review_mode: empty or one of off/warn/block (case/trimmable).
func validPlanReviewMode(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", PlanReviewModeOff, PlanReviewModeWarn, PlanReviewModeBlock:
		return true
	}
	return false
}

// ValidPlanReviewMode is the exported form of validPlanReviewMode for the
// operator-facing config surfaces (REST PUT /api/config, MCP, comm, CLI)
// that must reject an unknown mode as a client error instead of silently
// normalizing it to off.
func ValidPlanReviewMode(s string) bool {
	return validPlanReviewMode(s)
}

// PlanFinding is one concrete problem the reviewer located in the plan.
// TaskID/TaskTitle identify the task when the finding is task-scoped
// (category "missing" is plan-scoped and may leave both empty).
type PlanFinding struct {
	TaskID    string `json:"task_id,omitempty"`
	TaskTitle string `json:"task_title,omitempty"`
	Category  string `json:"category,omitempty"` // one of the PlanReviewCategory* constants
	Detail    string `json:"detail,omitempty"`
}

// PlanReviewTask is the bounded per-task projection of a decomposed task
// that goes to the reviewer (plan projection input, not the store shape).
type PlanReviewTask struct {
	ID                 string   `json:"id,omitempty"`
	Title              string   `json:"title,omitempty"`
	Spec               string   `json:"spec,omitempty"`
	DependsOn          []string `json:"depends_on,omitempty"`
	Kind               string   `json:"kind,omitempty"`
	VerificationScript string   `json:"verification_script,omitempty"`
}

// PlanReviewStory is the bounded per-story projection.
type PlanReviewStory struct {
	Title string           `json:"title,omitempty"`
	Tasks []PlanReviewTask `json:"tasks,omitempty"`
}

// PlanReviewRequest is exactly what the reviewer receives: PRDID, the
// (bounded) original spec, and the bounded plan projection.
type PlanReviewRequest struct {
	PRDID   string            `json:"prd_id"`
	Spec    string            `json:"spec,omitempty"`
	Stories []PlanReviewStory `json:"stories,omitempty"`
}

// Bounded-size caps for the request projection (a giant plan must not
// turn the review into a several-hundred-KB prompt).
const (
	planReviewSpecMax       = 8000
	planReviewTitleMax      = 200
	planReviewTaskSpecMax   = 4000
	planReviewFindingMaxLen = 500
)

// buildPlanReviewRequest projects a PRD (+ stored stories) into the
// bounded reviewer request. Story/task order is preserved.
func buildPlanReviewRequest(prd *PRD, stories []Story) PlanReviewRequest {
	req := PlanReviewRequest{PRDID: prd.ID, Spec: truncate(prd.Spec, planReviewSpecMax)}
	for _, s := range stories {
		ps := PlanReviewStory{Title: truncate(s.Title, planReviewTitleMax)}
		for _, t := range s.Tasks {
			pt := PlanReviewTask{
				ID:                 t.ID,
				Title:              truncate(t.Title, planReviewTitleMax),
				Spec:               truncate(t.Spec, planReviewTaskSpecMax),
				DependsOn:          t.DependsOn,
				Kind:               t.Kind,
				VerificationScript: truncate(t.VerificationScript, planReviewTaskSpecMax),
			}
			if len(t.DependsOn) == 0 {
				pt.DependsOn = nil
			}
			ps.Tasks = append(ps.Tasks, pt)
		}
		if len(ps.Tasks) == 0 {
			ps.Tasks = nil
		}
		req.Stories = append(req.Stories, ps)
	}
	if len(req.Stories) == 0 {
		req.Stories = nil
	}
	return req
}

// PlanReviewVerdict is the persisted result of one review (latest wins —
// re-running ReviewPlan or re-decomposing REPLACES it).
type PlanReviewVerdict struct {
	// Ok is the reviewer's overall judgment: true = plan is faithful and
	// correctly scoped; false = the reviewer found blocking-grade gaps
	// (see Findings).
	Ok bool `json:"ok"`
	// Severity — low | medium | high (empty allowed; informational).
	Severity string `json:"severity,omitempty"`
	// Summary — the reviewer's overall one-line note.
	Summary string `json:"summary,omitempty"`
	// Findings — concrete problems. Nil for an ok:true verdict.
	Findings []PlanFinding `json:"findings,omitempty"`
	// Backend / Model — the reviewer identity actually used (set by the
	// daemon-side fn; informational).
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
	// Mode — the configured mode at the time this verdict was produced.
	Mode string `json:"mode,omitempty"`
	// At — decision time.
	At time.Time `json:"at"`
	// Prompt/Response sizes of the reviewer LLM call (bounded input was
	// the prompt; the raw answer was the response).
	PromptChars   int `json:"prompt_chars,omitempty"`
	ResponseChars int `json:"response_chars,omitempty"`
	// Reviewer spend (0 when the backend response does not expose it —
	// /api/ask answers do not today). The automation budget policy reads
	// these off the verdict's PRD for its PRD-level cost accounting.
	TokensIn   int     `json:"tokens_in,omitempty"`
	TokensOut  int     `json:"tokens_out,omitempty"`
	EstCostUSD float64 `json:"est_cost_usd,omitempty"`
	// ReviewerFailed distinguishes "the review call itself failed or
	// returned something we could not parse" from a genuine bad verdict:
	// true means the verdict above is a placeholder (ok defaults false)
	// and Approve must NOT treat it as a blocking judgment.
	ReviewerFailed bool `json:"reviewer_failed,omitempty"`
	// Held is true when the reviewer did not finish on any backend in the
	// judge policy (every attempt timed out or lacked a capacity slot). The
	// verdict is then a blocking-grade placeholder, not a judgment of the
	// plan: the Automaton stays in needs_review, lane fill does not approve
	// it, and block mode refuses approval until a re-run replaces it.
	Held bool `json:"held,omitempty"`
	// Pending is true from the moment the plan is saved until its review
	// finishes. Approval is refused while it is set, and a restart that
	// interrupted the review runs it again.
	Pending bool `json:"pending,omitempty"`
}

// PlanReviewFn is the daemon-side reviewer entry point (wired via
// Manager.SetPlanReview; the concrete implementation lives in
// cmd/datawatch/main.go and calls the configured backend).
type PlanReviewFn func(ctx context.Context, req PlanReviewRequest) (PlanReviewVerdict, error)

// runPlanReview runs the configured plan review on a freshly decomposed
// PRD (or on ReviewPlan's explicit re-run). It NEVER fails its caller:
// every failure mode is represented by a recorded verdict.
//
// The caller passes the store-fresh (Get) PRD; runPlanReview re-saves via
// savePlanReview. stories come from the just-decomposed plan (identical
// to what the store holds post-persist). actor is the explicit caller
// (e.g. "operator" / UI) when re-running via ReviewPlan; empty at
// decompose time.
func (m *Manager) runPlanReview(prd *PRD, stories []Story, actor string) *PlanReviewVerdict {
	return m.runPlanReviewFor(prd, stories, actor, 0)
}

// runPlanReviewFor is runPlanReview for the planning run that saved the plan
// (run). A review that belongs to no run (run 0: ReviewPlan, or a review a
// restart resumes) saves only while its stored review is the one it began from.
func (m *Manager) runPlanReviewFor(prd *PRD, stories []Story, actor string, run uint64) *PlanReviewVerdict {
	if prd == nil {
		return nil
	}
	mode := m.effectivePlanReviewMode(prd)
	if mode == PlanReviewModeOff {
		return nil
	}
	start := m.planReviewStartOf(prd.ID, run)
	req := buildPlanReviewRequest(prd, stories)
	if m.planReview == nil {
		// Mode explicitly asked for a review but no reviewer is wired:
		// degraded 'skipped' verdict (recorded so the operator sees the
		// gap), never a decompose/review failure.
		verdict := PlanReviewVerdict{
			Ok:             false,
			Severity:       "low",
			Summary:        "plan review skipped: no reviewer configured (mode " + mode + ")",
			Mode:           mode,
			At:             time.Now(),
			ReviewerFailed: true,
		}
		log.Printf("[autonomous] plan-review: mode %q requested but no reviewer wired; skipping (prd %s)", mode, prd.ID)
		m.savePlanReview(prd, &verdict, actor, start)
		return &verdict
	}
	verdict, err := m.planReview(context.Background(), req)
	if m.stopping.Load() && (err != nil || verdict.ReviewerFailed) {
		// The daemon's stop broke the review, not the reviewer. Recording an
		// outage would let the unchecked plan be approved; the pending verdict
		// stays and the next start reviews the plan.
		return nil
	}
	if err != nil {
		// Reviewer outage: record, do not block approval.
		verdict = PlanReviewVerdict{
			Ok:             false,
			Severity:       "medium",
			Summary:        "reviewer failed: " + err.Error(),
			Mode:           mode,
			At:             time.Now(),
			ReviewerFailed: true,
			PromptChars:    len(req.Spec),
		}
		m.savePlanReview(prd, &verdict, actor, start)
		return &verdict
	}
	// A zero / empty non-ok verdict is unparseable-by-construction:
	// treat it like a reviewer failure (the daemon-side fn already
	// marks truly-unparseable output; this is the belt-and-braces case
	// where it slipped through).
	if !verdict.Ok && !verdict.ReviewerFailed && len(verdict.Findings) == 0 && verdict.Summary == "" {
		verdict = PlanReviewVerdict{
			Ok:             false,
			Severity:       "medium",
			Summary:        "reviewer returned an empty verdict; treated as unparseable",
			Mode:           mode,
			At:             time.Now(),
			ReviewerFailed: true,
			PromptChars:    len(req.Spec),
		}
		m.savePlanReview(prd, &verdict, actor, start)
		return &verdict
	}
	verdict.Mode = mode
	if verdict.At.IsZero() {
		verdict.At = time.Now()
	}
	m.savePlanReview(prd, &verdict, actor, start)
	return &verdict
}

// planReviewStart is the stored review a plan review began from, and the
// planning run that saved the plan it reviews (0: none).
type planReviewStart struct {
	run uint64
	has bool
	at  time.Time
}

// planReviewStartOf reads the review stored on prdID under the store lock.
func (m *Manager) planReviewStartOf(prdID string, run uint64) planReviewStart {
	s := planReviewStart{run: run}
	m.store.WithLock(func() {
		if p := m.store.prds[prdID]; p != nil && p.PlanReview != nil {
			s.has = true
			s.at = p.PlanReview.At
		}
	})
	return s
}

// matches reports whether v, the review stored now, is the one the review began
// from. A plan saved since then, or a review saved since then, has a new time.
func (s planReviewStart) matches(v *PlanReviewVerdict) bool {
	if v == nil {
		return !s.has
	}
	return s.has && v.At.Equal(s.at)
}

// savePlanReview persists the latest verdict on the PRD (+ one Decision
// row of kind "plan_review") and notifies the UI. The verdict row is
// always appended after the decompose row. actor, when non-empty, is
// recorded at the head of the decision Note.
//
// The result is dropped, and logged, unless the Automaton still exists, the
// review still belongs to the planning run that started it, and the stored
// review is still the one it began from. The check and the write happen under
// the store lock, so a delete or a newer plan cannot land between them.
func (m *Manager) savePlanReview(prd *PRD, verdict *PlanReviewVerdict, actor string, start planReviewStart) {
	note := verdict.Summary
	if actor != "" {
		note = actor + ": " + note
	}
	decision := Decision{
		At:             verdict.At,
		Kind:           "plan_review",
		Actor:          "autonomous",
		Backend:        verdict.Backend,
		Model:          verdict.Model,
		PromptChars:    verdict.PromptChars,
		ResponseChars:  verdict.ResponseChars,
		CostUSD:        verdict.EstCostUSD,
		VerdictOutcome: verdict.Outcome(),
		Note:           note,
	}
	saved, err := m.store.MutatePRDErr(prd.ID, func(p *PRD) bool {
		if !start.matches(p.PlanReview) || (start.run != 0 && !m.planRunLatest(p.ID, start.run)) {
			return false
		}
		p.PlanReview = verdict
		// The fields SavePRD would have set on this write.
		p.Decisions = trimDecisions(append(p.Decisions, decision))
		p.Rev++
		clearStaleBlockedReason(p)
		p.NotifyEventsEffective = nil
		return true
	})
	if err != nil {
		log.Printf("[autonomous] plan-review: save failed: %v", err)
	}
	if !saved {
		log.Printf("[autonomous] plan-review: dropped the result for prd %s: the Automaton was deleted, or its plan or planning run changed while the review ran", prd.ID)
		return
	}
	if cur, ok := m.store.GetPRD(prd.ID); ok {
		prd = cur
	}
	m.emitPRDStatus(prd, prd.Status, &decision, nil)
	// BL245 — SSE on the PRD channel so the UI re-fetches.
	m.EmitPRDUpdate(prd.ID)
}

// Outcome is the Decision-side outcome string for a verdict.
func (v *PlanReviewVerdict) Outcome() string {
	if v.ReviewerFailed {
		return "n/a"
	}
	if v.Ok {
		return "pass"
	}
	return "block"
}

// planReviewCategories returns the unique finding categories (first
// appearance order) for operator-facing summary strings (the Approve
// gate's error message).
func planReviewCategories(fs []PlanFinding) []string {
	seen := make(map[string]bool, len(fs))
	var out []string
	for _, f := range fs {
		if c := strings.TrimSpace(f.Category); c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// ReviewPlan re-runs the plan review for a stored PRD (an explicit
// operator/API action). Re-running (or re-decomposing) REPLACES the
// previous verdict, so a new ok:true verdict clears a blocking one.
//
// Skipped entirely when the mode normalizes to off (returns the PRD as
// stored); when no reviewer is wired and the mode asked for a review, a
// degraded 'skipped' verdict is recorded (never a failure).
func (m *Manager) ReviewPlan(prdID string, actor string) (*PRD, error) {
	pr, ok := m.store.GetPRD(prdID)
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if m.effectivePlanReviewMode(pr) == PlanReviewModeOff {
		return pr, nil // off: nothing to run, nothing to clear
	}
	stories := pr.Story // stored on the PRD (Decompose sets prd.Story)
	m.runPlanReview(pr, stories, actor)
	updated, ok := m.store.GetPRD(prdID)
	if !ok {
		return pr, nil
	}
	return updated, nil
}
