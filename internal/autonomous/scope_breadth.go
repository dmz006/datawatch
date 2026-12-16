package autonomous

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/classifier"
)

// ScopeBreadthQuestion is the closed question put to the classifier. The
// option set is fixed.
const ScopeBreadthQuestion = "Question: is the change this task asks for one coherent change, " +
	"or does it bundle several separable units of work?"

var scopeBreadthOptions = []string{
	"One coherent change.",
	"Bundles multiple separable units.",
}

// ScopeBreadthStem builds the stem from the task text (spec and, when known,
// the failing verification summary).
func ScopeBreadthStem(taskText string) string {
	return taskText + "\n\n" + ScopeBreadthQuestion
}

// ScopeBreadthFingerprint derives the calibration fingerprint of the scope
// question from the verifier fingerprint of the same model and node. The prompt
// hash covers the scope question, so the scope classifier has its own
// calibration set and a verifier calibration is never reused for it.
func ScopeBreadthFingerprint(base classifier.Fingerprint) classifier.Fingerprint {
	fp := classifier.NewFingerprint(base.Model, base.Quantization, base.Node, ScopeBreadthQuestion, "")
	fp.TemplateHash = base.TemplateHash
	return fp
}

// ScopeBreadthResult is the outcome of one scope-breadth read. TooBroad is only
// ever true on a clean, calibrated B read. Any failure leaves it false and
// fills InfraNote; a scope-breadth failure never blocks anything.
type ScopeBreadthResult struct {
	TooBroad  bool
	InfraNote string
	Scores    map[string]float64
}

// ScopeBreadthRun runs one read for a failed task's text on the classify-mode
// verification LLM (backend and model) that serves the task.
type ScopeBreadthRun func(ctx context.Context, backend, model, taskText string) ScopeBreadthResult

// ClassifyScopeBreadth asks the closed question through rt's classifier. The
// runtime's Fingerprint must already be the scope fingerprint.
func ClassifyScopeBreadth(ctx context.Context, rt ClassifyRuntime, taskText string) ScopeBreadthResult {
	note := func(format string, a ...any) ScopeBreadthResult {
		return ScopeBreadthResult{InfraNote: "scope-breadth: " + fmt.Sprintf(format, a...)}
	}
	if rt.Client == nil || rt.Calibration == nil {
		return note("no classifier runtime")
	}
	rec, err := rt.Calibration.Require(rt.Fingerprint)
	if err != nil {
		return note("calibration: %v", err)
	}
	r, err := rt.Client.Classify(ctx, classifier.Request{
		Node: rt.Route.Node, Model: rt.Route.Model, Mode: rt.Path,
		Stem: ScopeBreadthStem(taskText), Options: scopeBreadthOptions})
	if err != nil {
		return note("read failed: %v", err)
	}
	if r == nil {
		return note("read returned no result")
	}
	pA, ok := r.Probabilities["A"]
	if !ok {
		return note("read carried no score for the coherent option")
	}
	c := strings.ToUpper(strings.TrimSpace(r.Chosen))
	if c != "A" && c != "B" {
		return note("read abstained")
	}
	out := ScopeBreadthResult{Scores: copyProbs(r.Probabilities)}
	out.TooBroad = c == "B" && !rec.Pass(pA)
	return out
}

// scopeBreadth is the manager's wiring for the scope-breadth call site.
type scopeBreadth struct {
	enabled func() bool
	run     ScopeBreadthRun
}

// SetScopeBreadth wires the scope-breadth classifier. enabled reads the
// autonomous.scope_breadth_enabled key live (default off). A nil enabled or run
// disables the call site.
func (m *Manager) SetScopeBreadth(enabled func() bool, run ScopeBreadthRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled == nil || run == nil {
		m.scopeBreadth = nil
		return
	}
	m.scopeBreadth = &scopeBreadth{enabled: enabled, run: run}
}

// scopeBreadthFor runs the scope-breadth read for a failed verification. It
// applies only to a content-category failure, only when the key is on, and only
// when the classifier is wired. The read goes to the task's own verification
// LLM, and only when that entry is in classify mode. It never blocks and never
// returns an error: a read that could not finish yields (false, note) and the
// note is recorded on the PRD as a scope_breadth_infra decision; a finished read
// is recorded as a scope_breadth decision.
func (m *Manager) scopeBreadthFor(ctx context.Context, prd *PRD, t *Task, vr VerificationResult) (tooBroad bool, note string) {
	if vr.OK || orContentCategory(vr.Category) != FailureCategoryContent {
		return false, ""
	}
	m.mu.Lock()
	sb := m.scopeBreadth
	gc := m.guardrailClassify
	cfg := m.cfg
	m.mu.Unlock()
	if sb == nil || !sb.enabled() {
		return false, ""
	}
	var lookup VerificationModeLookup
	if gc != nil {
		lookup = gc.lookup
	}
	llm, err := ResolveVerificationLLMWithMode(prd, t, m.AutomationForPRD(prd), cfg, lookup)
	switch {
	case err != nil:
		return m.scopeBreadthInfra(prd, t, "scope-breadth: "+err.Error())
	case llm.Backend == "":
		return m.scopeBreadthInfra(prd, t, "scope-breadth: the verification llm has no backend")
	case llm.Mode != VerifierModeClassify:
		return m.scopeBreadthInfra(prd, t, "scope-breadth: the verification llm is not in classify mode")
	}
	text := strings.TrimSpace(t.Spec)
	if vr.Summary != "" {
		text += "\n\nVerification finding: " + vr.Summary
	}
	res := sb.run(ctx, llm.Backend, llm.Model, text)
	if res.InfraNote != "" {
		return m.scopeBreadthInfra(prd, t, res.InfraNote)
	}
	m.recordScopeBreadthDecision(prd, Decision{
		At: time.Now(), Kind: "scope_breadth", Actor: "autonomous",
		Note: fmt.Sprintf("unit=%s too_broad=%t", t.ID, res.TooBroad),
	})
	return res.TooBroad, ""
}

func (m *Manager) scopeBreadthInfra(prd *PRD, t *Task, infraNote string) (bool, string) {
	m.recordScopeBreadthDecision(prd, Decision{
		At: time.Now(), Kind: "scope_breadth_infra", Actor: "autonomous",
		Note: fmt.Sprintf("unit=%s %s", t.ID, infraNote), FailureCategory: "infra",
	})
	return false, infraNote
}

func (m *Manager) recordScopeBreadthDecision(prd *PRD, d Decision) {
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, d)
	})
	if err := m.store.SavePRD(prd); err != nil {
		log.Printf("[autonomous] prd=%s save scope-breadth decision: %v", prd.ID, err)
	}
}
