package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	scanpkg "github.com/dmz006/datawatch/internal/autonomous/scan"
	"github.com/dmz006/datawatch/internal/inference"
)

// Source: docs/howto/scan-fix-loop.md, "The rules grader": the grader runs through the judge routing and never reads autonomous.planning_backend
func scanGraderTestFindings() []scanpkg.Finding {
	return []scanpkg.Finding{
		{Scanner: "sast", File: "pkg/a.go", Line: 12, Severity: scanpkg.SeverityError, RuleID: "sast-exec", Message: "shell exec of user input"},
		{Scanner: "secrets", File: "cfg.yaml", Severity: scanpkg.SeverityWarning, RuleID: "secret-key", Message: "key-like string"},
	}
}

func scanGraderFakeJudge(v autonomouspkg.GuardrailVerdict, err error, calls *[]autonomouspkg.GuardrailInvocation) planReviewJudgeFn {
	return func(_ context.Context, inv autonomouspkg.GuardrailInvocation) (autonomouspkg.GuardrailVerdict, error) {
		*calls = append(*calls, inv)
		return v, err
	}
}

func TestScanGraderViaJudgeAsksTheJudgeWithoutAPin(t *testing.T) {
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "pass", Summary: "fine"}, nil, &calls))
	verdict, _, err := grade(scanGraderTestFindings(), "/work/proj")
	if err != nil || verdict != "pass" {
		t.Fatalf("verdict=%q err=%v, want pass", verdict, err)
	}
	if len(calls) != 1 {
		t.Fatalf("judge called %d times, want 1", len(calls))
	}
	got := calls[0]
	if got.Guardrail != scanGraderGuardrailName || got.ProjectDir != "/work/proj" {
		t.Fatalf("invocation = %+v, want the scan grader guardrail on /work/proj", got)
	}
	if got.GuardrailPinned || got.GuardrailBackend != "" || got.GuardrailModel != "" {
		t.Fatalf("invocation = %+v, want no backend pin: the judge policy picks the backend", got)
	}
	for _, want := range []string{"sast-exec", "pkg/a.go:12", "secret-key", "cfg.yaml", "shell exec of user input", "<user_data>", `"outcome"`} {
		if !strings.Contains(got.Prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestScanGraderViaJudgeGivesEachGradeItsOwnLeaseUnit(t *testing.T) {
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "pass"}, nil, &calls))
	for i := 0; i < 2; i++ {
		if _, _, err := grade(scanGraderTestFindings(), "/work/proj"); err != nil {
			t.Fatalf("err = %v", err)
		}
	}
	if len(calls) != 2 || calls[0].UnitID == "" || calls[0].UnitID == calls[1].UnitID {
		t.Fatalf("unit ids = %q and %q, want two different non-empty ids", calls[0].UnitID, calls[1].UnitID)
	}
}

func TestScanGraderViaJudgeMapsTheJudgesOutcomeToAVerdict(t *testing.T) {
	for _, tc := range []struct {
		name         string
		v            autonomouspkg.GuardrailVerdict
		wantVerdict  string
		wantNotes    []string
		wantNotesNot []string
	}{
		{"block is fail with the summary and each issue", autonomouspkg.GuardrailVerdict{Outcome: "block", Summary: "x", Issues: []string{"first issue", "second issue"}}, "fail", []string{"x", "first issue", "second issue"}, nil},
		{"pass is pass", autonomouspkg.GuardrailVerdict{Outcome: "pass", Summary: "all clear"}, "pass", []string{"all clear"}, nil},
		{"warn is warn", autonomouspkg.GuardrailVerdict{Outcome: "warn", Summary: "look again"}, "warn", []string{"look again"}, nil},
		{"unparseable answer is fail", autonomouspkg.GuardrailVerdict{Outcome: "block", Category: "invalid-response", Summary: "bad json"}, "fail", []string{"scan grader: unparseable LLM response"}, []string{"bad json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []autonomouspkg.GuardrailInvocation
			grade := scanGraderViaJudge(scanGraderFakeJudge(tc.v, nil, &calls))
			verdict, notes, err := grade(scanGraderTestFindings(), "/work/proj")
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if verdict != tc.wantVerdict {
				t.Fatalf("verdict = %q, want %q", verdict, tc.wantVerdict)
			}
			for _, want := range tc.wantNotes {
				if !strings.Contains(notes, want) {
					t.Errorf("notes %q lack %q", notes, want)
				}
			}
			for _, bad := range tc.wantNotesNot {
				if strings.Contains(notes, bad) {
					t.Errorf("notes %q hold %q", notes, bad)
				}
			}
		})
	}
}

func TestScanGraderViaJudgeThatCouldNotRunIsAnErrorNotAVerdict(t *testing.T) {
	for _, tc := range []struct {
		name    string
		v       autonomouspkg.GuardrailVerdict
		err     error
		wantErr string
	}{
		{"judge error", autonomouspkg.GuardrailVerdict{}, errors.New("no backend answered"), "no backend answered"},
		{"infra category", autonomouspkg.GuardrailVerdict{Outcome: "block", Category: "infra", Summary: "session timed out"}, nil, "session timed out"},
		{"timeout hold", autonomouspkg.GuardrailVerdict{Outcome: "block", Category: autonomouspkg.JudgeTimeoutCategory, Summary: "every backend timed out"}, nil, "every backend timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []autonomouspkg.GuardrailInvocation
			grade := scanGraderViaJudge(scanGraderFakeJudge(tc.v, tc.err, &calls))
			_, _, err := grade(scanGraderTestFindings(), "/work/proj")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one naming %q", err, tc.wantErr)
			}
		})
	}
}

func TestScanGraderViaJudgeInfraWithoutSummaryStillNamesTheCause(t *testing.T) {
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "block", Category: "infra"}, nil, &calls))
	_, _, err := grade(scanGraderTestFindings(), "/work/proj")
	if err == nil || !strings.Contains(err.Error(), "infra") {
		t.Fatalf("err = %v, want one naming the infra category", err)
	}
}

func TestScanGraderViaJudgeWithNoFindingsPassesWithoutTheJudge(t *testing.T) {
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "block"}, nil, &calls))
	verdict, notes, err := grade(nil, "/work/proj")
	if err != nil || verdict != "pass" || notes != "no findings" {
		t.Fatalf("verdict=%q notes=%q err=%v, want pass / no findings", verdict, notes, err)
	}
	if len(calls) != 0 {
		t.Fatalf("judge called %d times, want 0", len(calls))
	}
}

func TestScanGraderViaJudgeRemovesTheJudgeOutputFileOnceRead(t *testing.T) {
	out := filepath.Join(t.TempDir(), "judge-out.json")
	if err := os.WriteFile(out, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "pass", JudgeOutputPath: out}, nil, &calls))
	if _, _, err := grade(scanGraderTestFindings(), "/work/proj"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("judge output file still there: %v", err)
	}
}

func TestScanGraderViaJudgeKeepsTheVerdictWhenTheOutputFileCannotBeRemoved(t *testing.T) {
	stuck := filepath.Join(t.TempDir(), "judge-out")
	if err := os.MkdirAll(filepath.Join(stuck, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	var calls []autonomouspkg.GuardrailInvocation
	grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "block", Summary: "bad", JudgeOutputPath: stuck}, nil, &calls))
	verdict, notes, err := grade(scanGraderTestFindings(), "/work/proj")
	if err != nil || verdict != "fail" || !strings.Contains(notes, "bad") {
		t.Fatalf("verdict=%q notes=%q err=%v, want the judge's fail verdict", verdict, notes, err)
	}
}

type scanGraderOneFinding struct{}

func (scanGraderOneFinding) Name() string { return "one" }
func (scanGraderOneFinding) Scan(string) ([]scanpkg.Finding, error) {
	return []scanpkg.Finding{{Scanner: "one", File: "a.go", Severity: scanpkg.SeverityWarning, RuleID: "r1", Message: "m"}}, nil
}

func TestScanGraderViaJudgeInsideScanRun(t *testing.T) {
	cfg := scanpkg.Config{Enabled: true, RulesGraderEnabled: true, FailOnSeverity: scanpkg.SeverityError}
	scanners := []scanpkg.Scanner{scanGraderOneFinding{}}
	t.Run("a block outcome fails a scan the scanners passed", func(t *testing.T) {
		var calls []autonomouspkg.GuardrailInvocation
		grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "block", Summary: "bad"}, nil, &calls))
		r := scanpkg.Run(t.TempDir(), cfg, scanners, grade)
		if r.Pass || r.Verdict != "fail" || !strings.Contains(r.Notes, "bad") {
			t.Fatalf("result = pass %v verdict %q notes %q, want a failed scan with the judge's notes", r.Pass, r.Verdict, r.Notes)
		}
	})
	t.Run("a judge error leaves the scanners' pass and notes the error", func(t *testing.T) {
		var calls []autonomouspkg.GuardrailInvocation
		grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{}, errors.New("no backend answered"), &calls))
		r := scanpkg.Run(t.TempDir(), cfg, scanners, grade)
		if !r.Pass || r.Verdict != "pass" || !strings.HasPrefix(r.Notes, "grader error:") || !strings.Contains(r.Notes, "no backend answered") {
			t.Fatalf("result = pass %v verdict %q notes %q, want pass with a grader error note", r.Pass, r.Verdict, r.Notes)
		}
	})
	t.Run("a pass outcome does not clear a failing scan", func(t *testing.T) {
		var calls []autonomouspkg.GuardrailInvocation
		grade := scanGraderViaJudge(scanGraderFakeJudge(autonomouspkg.GuardrailVerdict{Outcome: "pass"}, nil, &calls))
		failing := cfg
		failing.FailOnSeverity = scanpkg.SeverityWarning
		r := scanpkg.Run(t.TempDir(), failing, scanners, grade)
		if r.Pass {
			t.Fatalf("Pass = true, want the scanners' failure kept")
		}
	})
}

func TestAskBackendRefusal(t *testing.T) {
	reg := inference.NewRegistry()
	if err := reg.Add(&inference.LLM{Name: "x", Kind: inference.KindClaudeCode}); err != nil {
		t.Fatalf("reg.Add: %v", err)
	}
	if err := reg.Add(&inference.LLM{Name: "local", Kind: inference.KindOllama, Model: "qwen3:1.7b"}); err != nil {
		t.Fatalf("reg.Add: %v", err)
	}
	for _, tc := range []struct {
		name    string
		backend string
		want    []string
	}{
		{"ollama", "ollama", nil},
		{"openwebui", "openwebui", nil},
		{"empty defaults to ollama", "", nil},
		{"registry entry of an ask kind", "local", nil},
		{"claude-code", "claude-code", []string{`"claude-code"`, "ollama", "openwebui", "autonomous.planning_backend", "nothing was sent"}},
		{"registry entry of a session kind", "x", []string{`"x"`, "ollama", "openwebui", "autonomous.planning_backend", "nothing was sent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := askBackendRefusal(reg, tc.backend)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("err = nil, want a refusal")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err.Error(), w)
				}
			}
		})
	}
}
