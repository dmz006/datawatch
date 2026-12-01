package evals

import (
	"strings"
	"testing"
	"time"
)

// cutOffRun builds and persists a run that was saved in-flight (a restart
// hit before the last case was graded): status running, N cases already
// saved, and a sentinel on the saved result so any re-grade is detectable.
func cutOffRun(t *testing.T, r *Runner, id, suiteName string, fp string, progress int, saved []CaseResult) {
	t.Helper()
	cut := &Run{
		ID:          id,
		Suite:       suiteName,
		Mode:        ModeCapability,
		StartedAt:   time.Now().UTC(),
		Threshold:   0.5,
		Fingerprint: fp,
		Status:      StatusRunning,
		Progress:    progress,
		Results:     saved,
	}
	if err := r.persistRun(cut); err != nil {
		t.Fatalf("persist cut-off run: %v", err)
	}
}

func TestAnEvalRunCutOffByARestartContinuesWithoutGradingACaseTwice(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(dir)
	suite := &Suite{
		Name: "restart-smoke", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			{Name: "a", Input: "hello world", Expected: "hello", Grader: Grader{Type: GraderStringMatch}},
			{Name: "b", Input: "result: 7", Grader: Grader{Type: GraderRegexMatch, Pattern: `result:\s*\d+`}},
			{Name: "c", Input: "abc", Expected: "abc", Grader: Grader{Type: GraderStringMatch, Strict: true}},
		},
	}
	cutOffRun(t, r, "cut-off-run", suite.Name, suiteFingerprint(suite), 1,
		[]CaseResult{{Name: "a", Pass: true, Score: 1.0, Feedback: "sentinel: graded before restart", Actual: "hello world"}})

	run, err := r.Execute(suite)
	if err != nil {
		t.Fatalf("execute resume: %v", err)
	}
	if run.ID != "cut-off-run" {
		t.Errorf("should resume the same run, got id %q", run.ID)
	}
	if run.Status != StatusFinished {
		t.Errorf("status: %q", run.Status)
	}
	if len(run.Results) != 3 {
		t.Fatalf("results: %d (want 3)", len(run.Results))
	}
	// The saved case must not have been re-graded.
	if got := run.Results[0].Feedback; got != "sentinel: graded before restart" {
		t.Errorf("first case was re-graded: %q", got)
	}
	if !run.Results[1].Pass || !run.Results[2].Pass {
		t.Errorf("remaining cases not graded: %+v", run.Results[1:])
	}
	if run.PassRate != 1.0 {
		t.Errorf("pass_rate: %v (want 1.0)", run.PassRate)
	}
}

func TestAnEvalRunCutOffThenSuiteChangedRunsAgain(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(dir)
	// The in-flight run was saved for a DIFFERENT suite shape than the one
	// now being run, so it cannot continue.
	cutOffRun(t, r, "old", "s", "stale-fingerprint", 0, []CaseResult{})

	changed := &Suite{
		Name: "s", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			{Name: "a", Input: "hello world", Expected: "hello", Grader: Grader{Type: GraderStringMatch}},
			{Name: "b", Input: "x2", Expected: "x2", Grader: Grader{Type: GraderStringMatch, Strict: true}},
		},
	}
	run, err := r.Execute(changed)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if run.ID == "old" {
		t.Errorf("started a fresh run but kept the old id")
	}
	if !run.RanAgain {
		t.Errorf("should record that it was run again: %+v", run)
	}
	if len(run.Results) != 2 {
		t.Errorf("results: %d (want 2)", len(run.Results))
	}
	// The superseded in-flight run must no longer look in flight.
	prior, err := r.LoadRun("old")
	if err != nil {
		t.Fatalf("load superseded: %v", err)
	}
	if prior.Status != StatusFinished {
		t.Errorf("superseded run status: %q", prior.Status)
	}
}

func TestAnEvalRunCutOffBeforeACommandCasePausesInsteadOfRepeating(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(dir)
	suite := &Suite{
		Name: "cmd", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			{Name: "a", Input: "ok", Expected: "ok", Grader: Grader{Type: GraderStringMatch, Strict: true}},
			{Name: "run", Grader: Grader{Type: GraderBinaryTest, Command: "true"}},
		},
	}
	// Cut off after the pure case, before the command case was saved: the
	// command may or may not have already run before the restart.
	cutOffRun(t, r, "cmd-cut", suite.Name, suiteFingerprint(suite), 1,
		[]CaseResult{{Name: "a", Pass: true, Score: 1.0, Feedback: "saved"}})

	run, err := r.Execute(suite)
	if err == nil {
		t.Fatalf("expected a paused resume, got run %+v", run)
	}
	if !strings.Contains(err.Error(), "twice") {
		t.Errorf("error should say repeating could act twice: %v", err)
	}
	if run.Status != StatusRunning {
		t.Errorf("paused run should stay in flight, got %q", run.Status)
	}
	if len(run.Results) != 1 {
		t.Errorf("command case must not have been (re)graded: %+v", run.Results)
	}
}
