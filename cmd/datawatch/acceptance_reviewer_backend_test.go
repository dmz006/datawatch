package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/acceptance"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// standInStarter is the stand-in for the one-shot Claude session: it records
// each start and answers from the test.
type standInStarter struct {
	starts []reviewerStart
	reply  string
	id     string
	err    error
}

func (s *standInStarter) start(_ context.Context, r reviewerStart) (string, string, error) {
	s.starts = append(s.starts, r)
	return s.reply, s.id, s.err
}

func reviewerTestBackend(t *testing.T, st *standInStarter, model string, answered []string) (*reviewerBackend, *config.Config, *autonomouspkg.Backoff) {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.Acceptance.ReviewerModel = model
	bo := autonomouspkg.NewBackoff()
	return newReviewerBackend(reviewerBackendDeps{
		cfg: cfg, registry: useTestRegistry(t), start: st.start, backoff: bo,
		answered: func(string) []string { return answered },
	}), cfg, bo
}

func TestTheReviewerBackendStartsAFreshRunAndSaysWhichModelAnswered(t *testing.T) {
	st := &standInStarter{reply: `{"items":[]}`, id: "ab12"}
	b, cfg, _ := reviewerTestBackend(t, st, "sonnet", []string{"claude-sonnet-5-5"})
	ask := acceptance.ModelRequest{Model: "sonnet", Purpose: "review", Prompt: "JUDGE THIS", Doers: []string{"doer-1"}}

	a, err := b.Run(context.Background(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.starts) != 1 {
		t.Fatalf("starts: %d", len(st.starts))
	}
	s := st.starts[0]
	if s.Backend != "claude-code" || s.Model != "sonnet" || !strings.Contains(s.Task, "JUDGE THIS") {
		t.Fatalf("start: %+v", s)
	}
	if !strings.HasPrefix(s.Dir, cfg.DataDir) || s.Dir == cfg.DataDir || !strings.HasPrefix(s.OutputFile, s.Dir) {
		t.Fatalf("the run is not in a folder of its own: %+v", s)
	}
	if a.RunID == "" || a.SessionID != "ab12" || a.ParentSessionID != "" || a.Text != `{"items":[]}` || a.InputCut {
		t.Fatalf("answer: %+v", a)
	}
	if a.Model != "claude-sonnet-5-5" {
		t.Fatalf("model that answered: %q", a.Model)
	}

	again, err := b.Run(context.Background(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if again.RunID == a.RunID || st.starts[1].Dir == s.Dir || st.starts[1].Name == s.Name {
		t.Fatalf("a second request reused the first run: %+v %+v", st.starts[0], st.starts[1])
	}
}

func TestTheReviewerBackendNamesTheModelThatAnsweredNotTheOneAskedFor(t *testing.T) {
	for _, c := range []struct {
		name     string
		answered []string
		want     string
	}{
		{"opus answered", []string{"claude-opus-5-5"}, "claude-opus-5-5"},
		{"two models answered", []string{"claude-sonnet-5-5", "claude-opus-5-5"}, ""},
		{"nothing says who answered", nil, ""},
	} {
		st := &standInStarter{reply: `{"items":[]}`, id: "ab12"}
		b, cfg, _ := reviewerTestBackend(t, st, "sonnet", c.answered)
		a, err := b.Run(context.Background(), acceptance.ModelRequest{Model: "sonnet", Purpose: "review", Prompt: "p"})
		if err != nil || a.Model != c.want {
			t.Fatalf("%s: model %q err %v", c.name, a.Model, err)
		}
		r := acceptance.NewModelReviewer(b, func() string { return cfg.Acceptance.ReviewerModel })
		if _, err := r.ReviewItems(context.Background(), acceptance.JudgeRequest{RequestID: "r"}); err == nil {
			t.Fatalf("%s: the reviewer took the answer", c.name)
		}
	}
}

func TestTheReviewerBackendStartsNothingForAModelItMayNotUse(t *testing.T) {
	for _, model := range []string{"", "claude-opus-5-5"} {
		st := &standInStarter{id: "ab12"}
		b, _, _ := reviewerTestBackend(t, st, model, []string{"claude-sonnet-5-5"})
		if _, err := b.Run(context.Background(), acceptance.ModelRequest{Model: model, Purpose: "review", Prompt: "p"}); err == nil {
			t.Fatalf("model %q ran", model)
		}
		if len(st.starts) != 0 {
			t.Fatalf("model %q started a session", model)
		}
	}
}

func TestTheReviewerBackendFailsWhenTheRunFails(t *testing.T) {
	st := &standInStarter{id: "ab12", err: errors.New("no output")}
	b, _, _ := reviewerTestBackend(t, st, "haiku", []string{"claude-haiku-5-5"})
	a, err := b.Run(context.Background(), acceptance.ModelRequest{Model: "haiku", Purpose: "review", Prompt: "p"})
	if err == nil || a.SessionID != "ab12" {
		t.Fatalf("answer %+v err %v", a, err)
	}
}

func TestNoReviewerRunStartsDuringAUsageHold(t *testing.T) {
	st := &standInStarter{reply: `{"items":[]}`, id: "ab12"}
	b, cfg, bo := reviewerTestBackend(t, st, "sonnet", []string{"claude-sonnet-5-5"})
	r := acceptance.NewModelReviewer(b, func() string { return cfg.Acceptance.ReviewerModel })
	ask := acceptance.ModelRequest{Model: "sonnet", Purpose: "review", Prompt: "p"}

	if _, _, held := b.Held(); held {
		t.Fatal("held with nothing set")
	}

	until := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	bo.Set("claude-code", until, "usage limit", autonomouspkg.BackoffSourceOperator)
	reason, gotUntil, held := b.Held()
	if !held || reason == "" || !gotUntil.Equal(until) {
		t.Fatalf("held=%v reason=%q until=%v", held, reason, gotUntil)
	}
	if _, _, held := r.Held(); !held {
		t.Fatal("the reviewer does not report the hold")
	}
	if _, err := b.Run(context.Background(), ask); err == nil {
		t.Fatal("a run was made during a usage hold")
	}
	if _, err := r.ReviewItems(context.Background(), acceptance.JudgeRequest{RequestID: "r"}); err == nil {
		t.Fatal("the reviewer ran during a usage hold")
	}
	if len(st.starts) != 0 {
		t.Fatalf("%d sessions started during a usage hold", len(st.starts))
	}

	bo.Clear("claude-code")
	if _, err := b.Run(context.Background(), ask); err != nil || len(st.starts) != 1 {
		t.Fatalf("after the hold: err %v starts %d", err, len(st.starts))
	}
}

func TestTheReviewerHoldFollowsTheModelAndTheBudget(t *testing.T) {
	st := &standInStarter{reply: `{"items":[]}`, id: "ab12"}
	b, _, bo := reviewerTestBackend(t, st, "sonnet", []string{"claude-sonnet-5-5"})

	bo.SetWithModels("claude-code", time.Now().Add(time.Hour), "limit", autonomouspkg.BackoffSourceOperator, true, "", []string{"haiku"})
	if _, _, held := b.Held(); held {
		t.Fatal("a back-off on Haiku held a Sonnet reviewer")
	}
	bo.SetWithModels("claude-code", time.Now().Add(time.Hour), "limit", autonomouspkg.BackoffSourceOperator, true, "", []string{"sonnet"})
	if _, _, held := b.Held(); !held {
		t.Fatal("a back-off on Sonnet did not hold a Sonnet reviewer")
	}
	bo.Clear("claude-code")

	b.budgetBlocked = func(llm string) (bool, string) { return llm == "claude-code", "budget window full" }
	if reason, _, held := b.Held(); !held || !strings.Contains(reason, "budget") {
		t.Fatalf("budget: held=%v reason=%q", held, reason)
	}
	if _, err := b.Run(context.Background(), acceptance.ModelRequest{Model: "sonnet", Purpose: "review", Prompt: "p"}); err == nil || len(st.starts) != 0 {
		t.Fatalf("a run was made with the budget spent: err %v starts %d", err, len(st.starts))
	}
}

func TestTheReviewerAnswersFromTheTranscriptOfItsOwnRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","message":{"model":"claude-sonnet-5-5","content":[]}}`,
		`{"type":"assistant","message":{"model":"<synthetic>","content":[]}}`,
		`{"type":"assistant","message":{"model":"claude-sonnet-5-5","content":[]}}`,
		`not json`,
	}, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := transcriptModels(path)
	if len(got) != 1 || got[0] != "claude-sonnet-5-5" {
		t.Fatalf("%v", got)
	}
	if got := transcriptModels(filepath.Join(dir, "missing.jsonl")); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}
