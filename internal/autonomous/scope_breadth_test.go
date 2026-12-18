package autonomous

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/classifier"
	"github.com/dmz006/datawatch/internal/inference"
)

type scopeFake struct {
	r   *classifier.Result
	err error
	req classifier.Request
}

func (f *scopeFake) Classify(_ context.Context, req classifier.Request) (*classifier.Result, error) {
	f.req = req
	return f.r, f.err
}

func scopeRT(f *scopeFake, cal fakeCalib) ClassifyRuntime {
	return ClassifyRuntime{Client: f, Calibration: cal, Route: VerdictRoute{Node: "n", Model: "m"}, Path: classifier.PathNative}
}

var scopeCal = fakeCalib{rec: &classifier.Record{Threshold: 0.7}}

func TestScopeBreadthTooBroad(t *testing.T) {
	f := &scopeFake{r: res("B", map[string]float64{"A": 0.1, "B": 0.9})}
	r := ClassifyScopeBreadth(context.Background(), scopeRT(f, scopeCal), "spec")
	if !r.TooBroad || r.InfraNote != "" {
		t.Fatalf("got %+v", r)
	}
	if len(f.req.Options) != 2 || !strings.Contains(f.req.Stem, ScopeBreadthQuestion) {
		t.Fatalf("request %+v", f.req)
	}
}

func TestScopeBreadthCoherent(t *testing.T) {
	f := &scopeFake{r: res("A", map[string]float64{"A": 0.9, "B": 0.1})}
	if r := ClassifyScopeBreadth(context.Background(), scopeRT(f, scopeCal), "s"); r.TooBroad || r.InfraNote != "" {
		t.Fatalf("got %+v", r)
	}
}

func TestScopeBreadthFailuresLeaveFalseWithNote(t *testing.T) {
	cases := map[string]ClassifyRuntime{
		"error":     scopeRT(&scopeFake{err: errors.New("boom")}, scopeCal),
		"nil":       scopeRT(&scopeFake{}, scopeCal),
		"noscore":   scopeRT(&scopeFake{r: res("B", map[string]float64{"B": 1})}, scopeCal),
		"abstain":   scopeRT(&scopeFake{r: res("", map[string]float64{"A": 0.5, "B": 0.5})}, scopeCal),
		"stale":     scopeRT(&scopeFake{}, fakeCalib{err: &classifier.StaleError{Reason: "x"}}),
		"noruntime": {},
	}
	for name, rt := range cases {
		r := ClassifyScopeBreadth(context.Background(), rt, "s")
		if r.TooBroad || r.InfraNote == "" {
			t.Errorf("%s: got %+v", name, r)
		}
	}
}

func TestScopeBreadthFingerprintDiffers(t *testing.T) {
	base := classifier.NewFingerprint("m", "q", "n", "verifier prompt", "tmpl")
	if ScopeBreadthFingerprint(base).Hash() == base.Hash() {
		t.Fatal("scope fingerprint must differ from the verifier fingerprint")
	}
}

type scopeBreadthCall struct {
	backend, model, text string
}

type scopeBreadthRig struct {
	m     *Manager
	prd   *PRD
	task  *Task
	calls *[]scopeBreadthCall
	dir   string
}

func newScopeBreadthRig(t *testing.T, cfg Config, mode inference.VerificationMode, res ScopeBreadthResult) *scopeBreadthRig {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir, cfg, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	var calls []scopeBreadthCall
	m.SetGuardrailClassify(
		func(string, string) inference.VerificationMode { return mode },
		func(context.Context, string, string, string) VerificationResult { return VerificationResult{} })
	m.SetScopeBreadth(func() bool { return true }, func(_ context.Context, backend, model, text string) ScopeBreadthResult {
		calls = append(calls, scopeBreadthCall{backend, model, text})
		return res
	})
	prd, err := m.store.CreatePRD("spec", "", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	prd.Story = []Story{{ID: "s1", Tasks: []Task{{ID: "t1", Spec: "do things"}}}}
	if err := m.store.SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	return &scopeBreadthRig{m: m, prd: prd, task: &prd.Story[0].Tasks[0], calls: &calls, dir: dir}
}

func (r *scopeBreadthRig) decisions(t *testing.T, kind string) []Decision {
	t.Helper()
	p, ok := r.m.store.SnapshotPRD(r.prd.ID)
	if !ok {
		t.Fatalf("prd %s not in the store", r.prd.ID)
	}
	var out []Decision
	for _, d := range p.Decisions {
		if d.Kind == kind {
			out = append(out, d)
		}
	}
	return out
}

var scopeContentFailure = VerificationResult{OK: false, Summary: "bad"}

func TestScopeBreadthForGating(t *testing.T) {
	on := true
	r := newScopeBreadthRig(t, DefaultConfig(), inference.VerificationModeClassify, ScopeBreadthResult{TooBroad: true})
	r.m.SetScopeBreadth(func() bool { return on }, func(context.Context, string, string, string) ScopeBreadthResult {
		*r.calls = append(*r.calls, scopeBreadthCall{})
		return ScopeBreadthResult{TooBroad: true}
	})
	r.m.cfg.VerificationBackend = "cls"
	if tb, _ := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure); !tb || len(*r.calls) != 1 {
		t.Fatal("content failure should be classified")
	}
	if len(r.decisions(t, "scope_breadth")) != 1 {
		t.Fatal("the finished read should leave one decision")
	}
	if tb, _ := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, VerificationResult{OK: false, Category: "infra"}); tb || len(*r.calls) != 1 {
		t.Fatal("non-content failure must not call the classifier")
	}
	if tb, _ := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, VerificationResult{OK: true}); tb || len(*r.calls) != 1 {
		t.Fatal("pass must not call the classifier")
	}
	on = false
	if tb, _ := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure); tb || len(*r.calls) != 1 {
		t.Fatal("key off must not call the classifier")
	}
	if n := len(r.decisions(t, "scope_breadth")) + len(r.decisions(t, "scope_breadth_infra")); n != 1 {
		t.Fatalf("decisions after the gated calls = %d, want only the first read's", n)
	}
}

func TestScopeBreadthForInfraNoteRecorded(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "cls"
	r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{InfraNote: "scope-breadth: read failed: boom"})
	tb, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, VerificationResult{})
	infra := r.decisions(t, "scope_breadth_infra")
	if tb || note == "" || len(infra) != 1 || len(r.decisions(t, "scope_breadth")) != 0 {
		t.Fatalf("tb=%v note=%q infra=%+v", tb, note, infra)
	}
	if infra[0].FailureCategory != "infra" || !strings.Contains(infra[0].Note, "unit=t1") {
		t.Fatalf("infra decision = %+v", infra[0])
	}
}

func TestScopeBreadthUnwiredIsNoop(t *testing.T) {
	m := &Manager{}
	if tb, n := m.scopeBreadthFor(context.Background(), &PRD{}, &Task{}, VerificationResult{}); tb || n != "" {
		t.Fatal("unwired must be a no-op")
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check": the check reads through the task's classify-mode verification LLM and records each answer
func TestScopeBreadthForPassesTheResolvedVerificationLLMToTheRun(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		taskBackend, taskModel string
		globalBackend          string
		globalModel            string
		wantBackend, wantModel string
	}{
		{"task level", "task-llm", "task-model", "global-llm", "global-model", "task-llm", "task-model"},
		{"global only", "", "", "global-llm", "global-model", "global-llm", "global-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.VerificationBackend, cfg.VerificationModel = tc.globalBackend, tc.globalModel
			r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{})
			r.task.VerificationBackend, r.task.VerificationModel = tc.taskBackend, tc.taskModel
			r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
			if len(*r.calls) != 1 {
				t.Fatalf("run called %d times, want 1", len(*r.calls))
			}
			got := (*r.calls)[0]
			if got.backend != tc.wantBackend || got.model != tc.wantModel {
				t.Fatalf("run got backend %q model %q, want %q %q", got.backend, got.model, tc.wantBackend, tc.wantModel)
			}
			if !strings.Contains(got.text, "do things") || !strings.Contains(got.text, "bad") {
				t.Fatalf("run text = %q, want the task spec and the verification finding", got.text)
			}
		})
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForSkipsAVerificationLLMThatIsNotInClassifyMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "gen-llm"
	r := newScopeBreadthRig(t, cfg, inference.VerificationModeGenerate, ScopeBreadthResult{TooBroad: true})
	tb, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	if tb || !strings.Contains(note, "classify mode") || len(*r.calls) != 0 {
		t.Fatalf("tb=%v note=%q calls=%d, want no read and a note naming classify mode", tb, note, len(*r.calls))
	}
	if infra := r.decisions(t, "scope_breadth_infra"); len(infra) != 1 || !strings.Contains(infra[0].Note, "classify mode") {
		t.Fatalf("infra decisions = %+v, want one naming classify mode", infra)
	}
	if len(r.decisions(t, "scope_breadth")) != 0 {
		t.Fatal("a skipped read must not record an answer")
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForWithoutAResolvedBackendIsNotRead(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = ""
	r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{TooBroad: true})
	tb, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	if tb || !strings.Contains(note, "no backend") || len(*r.calls) != 0 {
		t.Fatalf("tb=%v note=%q calls=%d, want no read and a note naming the missing backend", tb, note, len(*r.calls))
	}
	if infra := r.decisions(t, "scope_breadth_infra"); len(infra) != 1 || !strings.Contains(infra[0].Note, "no backend") {
		t.Fatalf("infra decisions = %+v, want one naming the missing backend", infra)
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForRecordsEachFinishedReadInTheDecisionLog(t *testing.T) {
	for _, tooBroad := range []bool{true, false} {
		want := "too_broad=false"
		if tooBroad {
			want = "too_broad=true"
		}
		t.Run(want, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.VerificationBackend = "cls"
			r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{TooBroad: tooBroad})
			got, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
			if got != tooBroad || note != "" {
				t.Fatalf("got %v note %q, want %v and no note", got, note, tooBroad)
			}
			decs := r.decisions(t, "scope_breadth")
			if len(decs) != 1 || decs[0].Actor != "autonomous" || !strings.Contains(decs[0].Note, "unit=t1") || !strings.Contains(decs[0].Note, want) {
				t.Fatalf("decisions = %+v, want one autonomous scope_breadth entry naming t1 and %s", decs, want)
			}
			if len(r.decisions(t, "scope_breadth_infra")) != 0 {
				t.Fatal("a finished read must not leave an infra decision")
			}
		})
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForSavesTheDecisionToDisk(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "cls"
	r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{TooBroad: true})
	r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	reloaded, err := NewStore(r.dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	p, ok := reloaded.GetPRD(r.prd.ID)
	if !ok {
		t.Fatal("the Automaton is not on disk")
	}
	found := false
	for _, d := range p.Decisions {
		found = found || d.Kind == "scope_breadth"
	}
	if !found {
		t.Fatalf("decisions on disk = %+v, want a scope_breadth entry", p.Decisions)
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForAppendsUnderTheStoreLock(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "cls"
	for _, tc := range []struct {
		name string
		res  ScopeBreadthResult
	}{
		{"finished read", ScopeBreadthResult{TooBroad: true}},
		{"unfinished read", ScopeBreadthResult{InfraNote: "scope-breadth: read failed: boom"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, tc.res)
			held := make(chan struct{})
			check := make(chan struct{})
			checked := make(chan struct{})
			release := make(chan struct{})
			var before, during int
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				r.m.store.WithLock(func() {
					before = len(r.prd.Decisions)
					close(held)
					<-check
					during = len(r.prd.Decisions)
					close(checked)
					<-release
				})
			}()
			<-held
			done := make(chan struct{})
			go func() {
				r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
				close(done)
			}()
			<-time.After(150 * time.Millisecond)
			close(check)
			<-checked
			close(release)
			wg.Wait()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("scopeBreadthFor did not finish after the store lock was released")
			}
			if during != before {
				t.Fatalf("a decision was appended while the store lock was held: %d before, %d during", before, during)
			}
			if got := len(r.prd.Decisions); got != before+1 {
				t.Fatalf("decisions after release = %d, want %d", got, before+1)
			}
		})
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForReadsThroughTheAutomationsVerificationLLM(t *testing.T) {
	r := newScopeBreadthRig(t, DefaultConfig(), inference.VerificationModeClassify, ScopeBreadthResult{})
	if _, err := r.m.CreateAutomation(AutomationInput{
		Name:                "group",
		Members:             []AutomationMember{{PRDID: r.prd.ID}},
		VerificationBackend: "auto-llm",
		VerificationModel:   "auto-model",
	}, "operator"); err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	if len(*r.calls) != 1 || (*r.calls)[0].backend != "auto-llm" || (*r.calls)[0].model != "auto-model" {
		t.Fatalf("calls = %+v, want one read on auto-llm/auto-model", *r.calls)
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForRefusesAnUnknownVerificationMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "cls"
	r := newScopeBreadthRig(t, cfg, inference.VerificationMode("bogus"), ScopeBreadthResult{TooBroad: true})
	tb, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	if tb || !strings.Contains(note, "bogus") || len(*r.calls) != 0 {
		t.Fatalf("tb=%v note=%q calls=%d, want no read and a note naming the bad mode", tb, note, len(*r.calls))
	}
	if len(r.decisions(t, "scope_breadth_infra")) != 1 {
		t.Fatal("the refusal should leave one infra decision")
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestScopeBreadthForWithoutAModeLookupIsNotRead(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VerificationBackend = "cls"
	r := newScopeBreadthRig(t, cfg, inference.VerificationModeClassify, ScopeBreadthResult{TooBroad: true})
	r.m.SetGuardrailClassify(nil, nil)
	tb, note := r.m.scopeBreadthFor(context.Background(), r.prd, r.task, scopeContentFailure)
	if tb || !strings.Contains(note, "classify mode") || len(*r.calls) != 0 {
		t.Fatalf("tb=%v note=%q calls=%d, want no read and a note naming classify mode", tb, note, len(*r.calls))
	}
}
